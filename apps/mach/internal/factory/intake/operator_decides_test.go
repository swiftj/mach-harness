package intake

import (
	"encoding/json/v2"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"

	"mach/internal/cli"
	"mach/internal/factory/intake/specs"
	"mach/internal/store"
	"mach/internal/testkit"
)

// Written from 0.38.1 tests/test_operator_decides.py TellTest: the product manager is told, not asked. Intake tells the
// slice's issue once of each amendment a person's decision made, takes the mach:question label off, tells the slice each
// requirement moved to (or files a follow-up ticket that keeps them), tries what failed again on the next pull, says on
// the issue when an amendment is undone, and never puts a new revision over an amended slice in silence.
//
// The 0.38.1 fixture waiting-on-dependency has SLICE-001 from GitHub issue #2 (ticket 2, spec-ready) and SLICE-002 from
// issue #3. GitHub is a stand-in gh that records each call and answers nothing, or fails while "down" is there.

const (
	tellWords = "Yes, list the SLICE-011 rules as replaced, and move the add-document part (FR-07, FR-08) into SLICE-002. @ben-pm see #12"
	tellDiff  = "--- a/spec.md\n+++ b/spec.md\n@@ -10,2 +10,0 @@\n-- FR-07: A document can be added.\n-- FR-08: An added document is checked.\n"
)

func tellAmendment(n int, to string, undone any) map[string]any {
	return map[string]any{"n": n, "by": "Dana Smith", "at": "2026-12-01T11:00:00Z", "decided_at": "2026-12-01T10:58:00Z", "words": tellWords,
		"summary": "FR-07 and FR-08 moved to " + to + "; the SLICE-011 rules R1 to R5 are listed as replaced.", "drafted_by": "the contract engineer",
		"base_revision": 1, "from_sha256": strings.Repeat("a", 64), "to_sha256": strings.Repeat("b", 64), "commit": strings.Repeat("c", 40),
		"diff": tellDiff, "ids_removed": []string{"FR-07", "FR-08"}, "ids_added": []string{},
		"moved": []any{map[string]any{"ids": []string{"FR-07", "FR-08"}, "to": to, "told": nil}}, "effects_added": []string{"SLICE-011 R3 replaced"},
		"told": nil, "undone": undone}
}

// gh is the stand-in GitHub: every call's arguments, in order.
type gh struct {
	t   *testing.T
	log string
}

func standInGH(t *testing.T, p *testkit.Project) *gh {
	t.Helper()
	log := filepath.Join(filepath.Dir(p.Dir), "gh-calls")
	if err := os.MkdirAll(log, 0o755); err != nil {
		t.Fatal(err)
	}
	p.Program("gh", fmt.Sprintf(`log='%s'
if [ -f "$log.down" ]; then echo "error: GitHub could not be reached." >&2; exit 1; fi
n=$(ls "$log" | wc -l | tr -d ' ')
for a in "$@"; do printf '%%s\0' "$a"; done > "$log/$(printf %%05d $((n+1)))"`, log))
	return &gh{t, log}
}

func (g *gh) down(on bool) {
	if on {
		_ = os.WriteFile(g.log+".down", nil, 0o644)
	} else {
		_ = os.Remove(g.log + ".down")
	}
}

func (g *gh) calls() [][]string {
	names, _ := os.ReadDir(g.log)
	var files []string
	for _, n := range names {
		files = append(files, n.Name())
	}
	sort.Strings(files)
	var out [][]string
	for _, name := range files {
		data, _ := os.ReadFile(filepath.Join(g.log, name))
		out = append(out, strings.Split(strings.TrimSuffix(string(data), "\x00"), "\x00"))
	}
	return out
}

// comments is every comment posted on the issue, in order.
func (g *gh) comments(issue int) []string {
	var out []string
	for _, c := range g.calls() {
		if len(c) >= 5 && c[0] == "issue" && c[1] == "comment" && c[2] == fmt.Sprint(issue) && c[3] == "--body" {
			out = append(out, c[4])
		}
	}
	return out
}

func (g *gh) removed(issue int, label string) bool {
	return slices.ContainsFunc(g.calls(), func(c []string) bool {
		return slices.Equal(c, []string{"issue", "edit", fmt.Sprint(issue), "--remove-label", label})
	})
}

// amended is ticket 2 of the fixture with its question settled by a person here and these amendments recorded, not
// told yet: what spec-answer and spec-amend leave. The question had been sent to the product manager on the issue,
// with the mach:question label (the outbox's done "question" write).
func amended(t *testing.T, p *testkit.Project, l *Line, items ...map[string]any) {
	t.Helper()
	path := ".factory/worktrees/2/cell.json"
	var cell map[string]any
	if err := json.Unmarshal([]byte(p.Read(path)), &cell); err != nil {
		t.Fatal(err)
	}
	cell["spec_question"], cell["amendment_open"] = nil, nil
	list := []any{}
	for _, item := range items {
		list = append(list, item)
	}
	cell["amendments"] = list
	p.Record(path, cell)
	led := l.Read()
	if led.Status == nil {
		led.Status = map[string]*StatusWrite{}
	}
	slice := "SLICE-001"
	led.Status["question-2"] = &StatusWrite{Moment: "question", Repository: "acme/team-space", Issue: 2, Refs: []string{"SLICE-001@r1"}, SliceID: &slice,
		State: "done", QueuedAt: "2026-12-01T09:31:00Z", Attempts: 1}
	if err := l.Save(led); err != nil {
		t.Fatal(err)
	}
}

func cellAmendments(t *testing.T, p *testkit.Project) []map[string]any {
	t.Helper()
	var cell struct {
		Amendments []map[string]any `json:"amendments"`
	}
	if err := json.Unmarshal([]byte(p.Read(".factory/worktrees/2/cell.json")), &cell); err != nil {
		t.Fatal(err)
	}
	return cell.Amendments
}

func obj(v any) map[string]any { m, _ := v.(map[string]any); return m }

func tellLine(t *testing.T) (*testkit.Project, *Line, *gh) {
	p := testkit.Fixture(t, "waiting-on-dependency")
	g := standInGH(t, p)
	return p, open(t, p, standIns()), g
}

func TestTheSlicesIssueIsToldOnceAndTheMovedRequirementsReachTheirTarget(t *testing.T) {
	p, l, g := tellLine(t)
	amended(t, p, l, tellAmendment(1, "SLICE-002", nil), tellAmendment(2, "SLICE-099", nil))
	rep := &Report{}
	counts := l.TellAmendments(rep, "")
	if counts["told"] != 4 || counts["problems"] != 0 || rep.AmendmentsTold["told"] != 4 {
		t.Fatalf("%v %v", counts, rep.AmendmentsTold)
	}
	said := g.comments(2)
	if len(said) != 2 {
		t.Fatalf("one comment per amendment: %d", len(said))
	}
	first := said[0]
	for _, part := range []string{"SLICE-001 r1 + amendment 1", "Dana Smith", "2026-12-01T10:58:00Z", "> Yes, list the SLICE-011 rules as replaced",
		"> FR-07 and FR-08 moved to SLICE-002", "FR-07, FR-08 to SLICE-002 (told on its issue #3)", "SLICE-011 R3 replaced", "<details>",
		"-- FR-07: A document can be added.", "Nothing waits for you."} {
		if !strings.Contains(first, part) {
			t.Errorf("the comment does not say %q:\n%s", part, first)
		}
	}
	for _, leaked := range []string{"@ben-pm", "#12"} {
		if strings.Contains(first, leaked) {
			t.Errorf("a person's words mention or link %q", leaked)
		}
	}
	if !g.removed(2, "mach:question") {
		t.Error("the mach:question label stays on the issue")
	}
	target := g.comments(3)
	if len(target) != 1 || !strings.Contains(target[0], "moved requirements from SLICE-001 to SLICE-002") {
		t.Errorf("%v", target)
	}
	list := cellAmendments(t, p)
	told := obj(list[0]["told"])
	if told["issue"] != float64(2) || !strings.HasSuffix(fmt.Sprint(told["url"]), "/issues/2") {
		t.Errorf("%v", told)
	}
	if obj(obj(list[0]["moved"].([]any)[0])["told"])["issue"] != float64(3) {
		t.Errorf("%v", list[0]["moved"])
	}
	// SLICE-099 has no issue here: a follow-up ticket keeps what was moved to it, so nothing vanishes.
	follow := fmt.Sprint(obj(obj(list[1]["moved"].([]any)[0])["told"])["ticket"])
	if !p.Exists(".factory/tickets/"+follow+".md") || !strings.Contains(p.Read(".factory/tickets/"+follow+".md"), "SLICE-099: requirements moved from SLICE-001") {
		t.Errorf("follow-up ticket %q", follow)
	}
	if !strings.Contains(said[1], "a follow-up ticket") {
		t.Error(said[1])
	}
	// Told once: the next pull posts nothing more.
	before := len(g.calls())
	if again := l.TellAmendments(nil, ""); again["told"] != 0 || again["problems"] != 0 || len(g.calls()) != before {
		t.Errorf("told again: %v", again)
	}
}

func TestAFailedWriteIsRecordedAndTriedAgainOnTheNextPull(t *testing.T) {
	p, l, g := tellLine(t)
	amended(t, p, l, tellAmendment(1, "SLICE-002", nil))
	g.down(true)
	if counts := l.TellAmendments(nil, ""); counts["told"] != 0 || counts["problems"] != 2 {
		t.Fatalf("%v", counts)
	}
	told := obj(cellAmendments(t, p)[0]["told"])
	if !strings.Contains(fmt.Sprint(told["problem"]), "GitHub could not be reached.") || told["attempts"] != float64(1) || told["issue"] != nil {
		t.Errorf("%v", told)
	}
	g.down(false)
	if counts := l.TellAmendments(nil, ""); counts["told"] != 2 {
		t.Fatalf("%v", counts)
	}
	if obj(cellAmendments(t, p)[0]["told"])["issue"] != float64(2) || len(g.comments(2)) != 1 {
		t.Errorf("%v %d", cellAmendments(t, p)[0]["told"], len(g.comments(2)))
	}
}

func TestAnUndoneAmendmentGetsOneCommentSayingSo(t *testing.T) {
	p, l, g := tellLine(t)
	amended(t, p, l, tellAmendment(1, "SLICE-002", nil))
	l.TellAmendments(nil, "")
	before, beforeTarget := len(g.comments(2)), len(g.comments(3))
	var cell map[string]any
	_ = json.Unmarshal([]byte(p.Read(".factory/worktrees/2/cell.json")), &cell)
	obj(cell["amendments"].([]any)[0])["undone"] = map[string]any{"by": "Dana Smith", "at": "2026-12-01T12:00:00Z", "words": "We keep it here after all."}
	p.Record(".factory/worktrees/2/cell.json", cell)
	l.TellAmendments(nil, "")
	l.TellAmendments(nil, "")
	said := g.comments(2)[before:]
	if len(said) != 1 || !strings.Contains(said[0], "SLICE-001 r1 + amendment 1 was undone by Dana Smith") || !strings.Contains(said[0], "(FR-07, FR-08) are back in SLICE-001") {
		t.Fatalf("%q", said)
	}
	if len(g.comments(3)) != beforeTarget+1 {
		t.Error("the target that was told does not hear they are back")
	}
	if obj(obj(cellAmendments(t, p)[0]["undone"])["told"])["issue"] != float64(2) {
		t.Errorf("%v", cellAmendments(t, p)[0]["undone"])
	}
}

func TestAnAmendmentUndoneBeforeItWasToldPostsNothing(t *testing.T) {
	p, l, g := tellLine(t)
	amended(t, p, l, tellAmendment(1, "SLICE-002", map[string]any{"by": "Dana Smith", "at": "2026-12-01T12:00:00Z"}))
	l.TellAmendments(nil, "")
	if len(g.calls()) != 0 {
		t.Errorf("%v", g.calls())
	}
	if _, ok := obj(cellAmendments(t, p)[0]["told"])["skipped"]; !ok {
		t.Errorf("%v", cellAmendments(t, p)[0]["told"])
	}
}

// A new revision of a slice whose work carries a person's amendment waits for a person, who is told of the amendment;
// the work in progress keeps the revision it amended.
func TestANewRevisionNeverGoesOverAnAmendedSliceInSilence(t *testing.T) {
	p := testkit.New(t)
	t.Parallel()
	readyFolder(t, p, "SLICE-001", []string{})
	p.Commit("Ready")
	n := standIns()
	n.OpenTicket = func(c *cli.Call, ticket, title, branch string) (string, string, error) {
		dir := store.In(c.Project).Ticket(ticket)
		if !isFile(filepath.Join(dir, "cell.json")) {
			p.Record(".factory/worktrees/"+ticket+"/cell.json", map[string]any{"ticket_id": ticket, "title": title, "stage": "interview",
				"isolation": "worktree", "branch": "feature/" + ticket, "risk": "Medium", "created_at": "2026-12-04T09:00:00+00:00"})
		}
		return filepath.Join(dir, "repo"), filepath.Join(dir, "intent.md"), nil
	}
	n.Finalize = func(c *cli.Call, ticket, spec, from string) error {
		path := store.In(c.Project).Ticket(ticket, "cell.json")
		var cell map[string]any
		_ = store.Read(path, &cell)
		cell["stage"] = "spec-ready"
		return store.Write(path, cell)
	}
	p.Root = tree(n)
	var rep Report
	p.Mach("product", "intake").OK().Into(&rep)
	ticket := *rep.Created[0].TicketID
	p.Mach("product", "dispatch", "SLICE-001").OK()
	cellPath := ".factory/worktrees/" + ticket + "/cell.json"
	var cell map[string]any
	_ = json.Unmarshal([]byte(p.Read(cellPath)), &cell)
	cell["amendments"] = []any{tellAmendment(1, "SLICE-002", nil)}
	p.Record(cellPath, cell)

	// Revision 2 of the slice is made ready.
	var record map[string]any
	_ = json.Unmarshal([]byte(p.Read("product/ready/SLICE-001/slice.json")), &record)
	spec := p.Read("product/ready/SLICE-001/spec.md") + "\nRevised.\n"
	record["revision"], record["spec_sha256"] = 2, specs.TextSHA(spec)
	p.Write("product/ready/SLICE-001/spec.md", spec)
	p.Record("product/ready/SLICE-001/slice.json", record)
	p.Commit("Revision 2")

	var taken Report
	p.Mach("product", "intake").OK().Into(&taken)
	if len(taken.Applied) != 0 || len(taken.NeedsPerson) != 1 {
		t.Fatalf("%+v", taken)
	}
	waiting := taken.NeedsPerson[0]
	if !strings.Contains(waiting.Why, "amendment 1 of SLICE-001, decided by Dana Smith") || waiting.Amended == nil || waiting.Amended.N == nil || *waiting.Amended.N != 1 {
		t.Errorf("%+v", waiting)
	}
	var after struct {
		Product struct {
			Revision int `json:"revision"`
		} `json:"product"`
	}
	_ = json.Unmarshal([]byte(p.Read(cellPath)), &after)
	if after.Product.Revision != 1 {
		t.Errorf("the work in progress keeps the revision it amended: %d", after.Product.Revision)
	}
	var plan Plan
	p.Mach("product", "plan").OK().Into(&plan)
	if row := plan.Row("SLICE-001"); !strings.Contains(strings.Join(row.Stale, " "), "decided by Dana Smith") {
		t.Errorf("%+v", row)
	}
	var reason string
	for _, line := range strings.Split(strings.TrimSpace(p.Read(".factory/intake/events.jsonl")), "\n") {
		var e struct {
			Type string `json:"type"`
			Data struct {
				Reason string `json:"reason"`
			} `json:"data"`
		}
		if json.Unmarshal([]byte(line), &e) == nil && e.Type == "human.required" {
			reason = e.Data.Reason
		}
	}
	if !strings.Contains(reason, "amendment 1 of SLICE-001") {
		t.Errorf("human.required: %q", reason)
	}
}
