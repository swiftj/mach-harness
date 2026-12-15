package joined_test

import (
	"encoding/json/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"mach/internal/store"
	"mach/internal/testkit"
	"mach/internal/work"
)

// These drive one ticket through every station of the one command tree, as the skills order the commands: build
// (start, each task test-first, finish), verify (start, every check recorded, finish), review (start, the panel's votes,
// tally), a person's approval where the risk asks for it, merge and cleanup. Only programs outside MACH are stood in
// for: the project's test command is the real python3 on the sample project's own unittest suite, as 0.38.1's tests ran
// it; nothing here needs gh or claude (the fixtures have no remote, and review's seats are the test's findings files).

const ticketID = "LOCAL-001"

// The 0.38.1 sample project's tests and code, as tests/test_build.py writes them.
const (
	redTest      = "import unittest\nfrom app.invite import invite\n\n# Proves FR-01 FR-02 FR-03 FR-04 FR-05 FR-07 INV-01 INV-02 INV-04\nclass T(unittest.TestCase):\n    def test_invite(self):\n        self.assertEqual(invite('a@example.com'), 'sent')\n"
	impl         = "def invite(email):\n    return 'sent'\n"
	scenarioTest = "import unittest\nfrom app.invite import invite, release\n\n# AC-01 AC-02 AC-03 FR-06 FR-08 FR-09 INV-03\nclass S(unittest.TestCase):\n    def test_release(self):\n        self.assertEqual(release(), 'released')\n"
	impl2        = impl + "\n\ndef release():\n    return 'released'\n"
	readme       = "# Sample\n\nAdmins can invite teammates.\n"
	testCmd      = "python3 -m unittest discover -s tests"

	verifyNote  = "Called invite() as a consumer and observed the expected outcome and unchanged seat count."
	reviewNote  = "Read the whole diff against the spec and the evidence, and checked every rule in the review guide."
	blockerText = "The function ignores its argument; validate the address before sending anything."
)

// The spec's checks the verifier proves (tests/test_review.py TARGETS).
var checks = []string{"AC-01", "AC-02", "AC-03", "R1", "R2", "R3", "R4", "R5"}

// The plan's tasks done honestly, in order (tests/test_build.py build_through).
var tasks = []struct {
	task, step string
	files      map[string]string
}{
	{"T01", "red", map[string]string{"tests/test_invite.py": redTest}},
	{"T02", "green", map[string]string{"app/invite.py": impl}},
	{"T03", "red", map[string]string{"tests/test_scenarios.py": scenarioTest}},
	{"T04", "green", map[string]string{"app/invite.py": impl2}},
	{"T05", "done", map[string]string{"README.md": readme}},
}

// belt is a 0.38.1 fixture project driven through the whole command tree.
type belt struct {
	*testkit.Project
	t     *testing.T
	cell  string // the ticket's folder
	work  string // its working copy
	votes int
}

func onBelt(t *testing.T, name string) *belt {
	t.Helper()
	p := fixture(t, name)
	b := &belt{Project: p, t: t, cell: p.Path(".factory", "worktrees", ticketID)}
	b.work = filepath.Join(b.cell, "repo")
	return b
}

// audit writes a fresh Gold readiness audit at the project's HEAD naming the test command, as /mach audit leaves it,
// so the build's start gate passes (tests/test_build.py audit_report).
func (b *belt) audit() {
	b.t.Helper()
	head := strings.TrimSpace(b.Git("rev-parse", "HEAD"))
	b.Record(".factory/audit-report.json", map[string]any{"timestamp": store.Stamp(b.Now()), "head": head, "readiness_tier": "Gold",
		"blockers": []string{}, "commands": map[string]any{"test": map[string]any{"command": testCmd}, "lint": map[string]any{"command": nil}}})
}

// put writes files in the ticket's working copy, as the builder does.
func (b *belt) put(files map[string]string) {
	b.t.Helper()
	for name, text := range files {
		path := filepath.Join(b.work, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			b.t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			b.t.Fatal(err)
		}
	}
}

func (b *belt) ok(args ...string) map[string]any { b.t.Helper(); return answerOf(b.Mach(args...)) }

func (b *belt) cellRecord() *work.Cell { b.t.Helper(); return cellOf(b.t, b.Project, ticketID) }

// json is a record of the ticket's folder, read as JSON.
func (b *belt) json(name string) map[string]any {
	b.t.Helper()
	m := map[string]any{}
	data, err := os.ReadFile(filepath.Join(b.cell, filepath.FromSlash(name)))
	if err != nil {
		b.t.Fatal(err)
	}
	if err := json.Unmarshal(data, &m); err != nil {
		b.t.Fatalf("%s: %v", name, err)
	}
	return m
}

// events is the ticket's lifecycle log, as the Factory Floor reads it.
func (b *belt) events() []map[string]any {
	b.t.Helper()
	data, err := os.ReadFile(filepath.Join(b.cell, "lifecycle.jsonl"))
	if err != nil {
		b.t.Fatal(err)
	}
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		m := map[string]any{}
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			b.t.Fatalf("a lifecycle line is not JSON: %v\n%s", err, line)
		}
		out = append(out, m)
	}
	return out
}

// exits is each station visit's outcome, in order, from the lifecycle log.
func (b *belt) exits() [][2]string {
	var out [][2]string
	for _, e := range b.events() {
		if e["type"] == "station.exited" {
			data, _ := e["data"].(map[string]any)
			outcome, _ := data["outcome"].(string)
			visit, _ := e["visit"].(string)
			out = append(out, [2]string{visit, outcome})
		}
	}
	return out
}

// build takes the started ticket through the plan's tasks from first to last, test-first, as the build skill says:
// next names the task, the builder writes its files, and red, green or done completes it.
func (b *belt) build(first, last string) {
	b.t.Helper()
	on := false
	for _, s := range tasks {
		on = on || s.task == first
		if !on {
			continue
		}
		next := b.ok("build", "next", ticketID)
		if !strings.Contains(flat(next), s.task) {
			b.t.Fatalf("build next does not name %s: %v", s.task, next)
		}
		b.put(s.files)
		b.ok("build", s.step, ticketID, s.task)
		if s.task == last {
			return
		}
	}
}

// verify proves every check as the verify skill says for a library proven from outside: start, the evidence
// captured in the evidence folder, each check recorded with it, finish. failing are recorded as failed.
func (b *belt) verify(failing ...string) map[string]any {
	b.t.Helper()
	b.ok("verify", "start", ticketID)
	if err := store.WriteFile(filepath.Join(b.cell, "evidence", "consumer-run.log"), []byte("AC-01 ok\n"), 0o644); err != nil {
		b.t.Fatal(err)
	}
	for _, check := range checks {
		result := "pass"
		if slices.Contains(failing, check) {
			result = "fail"
		}
		b.ok("verify", "record", ticketID, check, "--result", result, "--evidence", "consumer-run.log", "--note", verifyNote)
	}
	r := b.Mach("verify", "finish", ticketID)
	m := map[string]any{}
	r.Into(&m)
	return m
}

// review starts a round and has each seat of the panel submit; the seats in rejecting find one blocker.
func (b *belt) review(rejecting ...string) map[string]any {
	b.t.Helper()
	started := b.ok("review", "start", ticketID)
	seats := []string{"architecture", "security", "product"}
	if panel, ok := started["panel"].([]any); ok && len(panel) > 0 {
		seats = seats[:0]
		for _, s := range panel {
			if name, ok := s.(string); ok {
				seats = append(seats, name)
			} else if m, ok := s.(map[string]any); ok {
				seats = append(seats, m["role"].(string))
			}
		}
	}
	for _, seat := range seats {
		findings := []any{}
		if slices.Contains(rejecting, seat) {
			findings = append(findings, map[string]any{"severity": "blocker", "title": "Email is never validated", "detail": blockerText,
				"file": "app/invite.py", "line": 2, "rule": "FR-01"})
		}
		b.votes++
		path := filepath.Join(filepath.Dir(b.Dir), "findings-"+seat+"-"+string(rune('0'+b.votes))+".json")
		data, _ := json.Marshal(map[string]any{"summary": reviewNote, "findings": findings})
		if err := os.WriteFile(path, data, 0o644); err != nil {
			b.t.Fatal(err)
		}
		b.ok("review", "submit", ticketID, "--reviewer", seat, "--findings", path)
	}
	r := b.Mach("review", "tally", ticketID)
	m := map[string]any{}
	r.Into(&m)
	return m
}

// flat is an answer as one string, for looking for a word in it.
// flat is v as JSON with its objects' keys in order, so two runs give the same text: a map's own order is random.
func flat(v any) string { data, _ := json.Marshal(v, json.Deterministic(true)); return string(data) }

func str(m map[string]any, key string) string { s, _ := m[key].(string); return s }

// From the planned fixture, one Medium-risk ticket through build, verify, review, merge and cleanup; before cleanup the
// project holds what 0.38.1's merged fixture holds, and cleanup leaves what 0.38.1's cleanup left.
func TestAPlannedTicketThroughEveryStation(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	b := onBelt(t, "planned")
	b.audit()

	started := b.ok("build", "start", ticketID)
	if started["status"] != "STARTED" || started["tasks"] != float64(5) || started["test_cmd"] != testCmd {
		t.Fatalf("build start: %v", started)
	}
	b.build("T01", "T05")
	finished := b.ok("build", "finish", ticketID)
	if b.cellRecord().Stage != work.Built {
		t.Fatalf("after build finish: %v (stage %s)", finished, b.cellRecord().Stage)
	}
	report := b.json("build-report.json")
	branchHead := strings.TrimSpace(b.GitIn(b.work, "rev-parse", "HEAD"))
	if report["head"] != branchHead {
		t.Fatalf("build-report.json's head %v is not the branch's %s", report["head"], branchHead)
	}

	verdict := b.verify()
	if verdict["status"] != "PASS" || b.cellRecord().Stage != work.Verified {
		t.Fatalf("verify finish: %v (stage %s)", verdict, b.cellRecord().Stage)
	}

	decided := b.review()
	if decided["outcome"] != "APPROVED" || b.cellRecord().Stage != work.Approved {
		t.Fatalf("review tally: %v (stage %s)", decided, b.cellRecord().Stage)
	}

	plan := b.ok("merge", "plan", ticketID, "--by-person")
	if plan["allowed"] != true {
		t.Fatalf("merge plan: %v", plan)
	}
	b.ok("merge", "run", ticketID, "--by-person")

	// What the merged fixture holds, compared by meaning.
	want := testkit.Fixture(t, "merged")
	wantCell := cellOf(t, want, ticketID)
	got := b.cellRecord()
	if got.Stage != work.Merged || got.Stage != wantCell.Stage {
		t.Fatalf("stage %s, the merged fixture's %s", got.Stage, wantCell.Stage)
	}
	gotRaw, wantRaw := b.json("cell.json"), jsonOf(t, want.Path(".factory/worktrees/LOCAL-001/cell.json"))
	for _, key := range []string{"verification", "review", "risk", "branch", "slice_id", "app_type", "human_review_required"} {
		if flat(gotRaw[key]) != flat(wantRaw[key]) {
			t.Errorf("cell.json %s: %v, the merged fixture holds %v", key, gotRaw[key], wantRaw[key])
		}
	}
	merged, _ := gotRaw["merged"].(map[string]any)
	wantMerged := wantRaw["merged"].(map[string]any)
	if !sameKeys(merged, wantMerged) || merged["method"] != "local" || merged["by_person"] != true {
		t.Errorf("cell.json merged: %v, the fixture's %v", merged, wantMerged)
	}
	record, _ := gotRaw["change_record"].(map[string]any)
	if !sameKeys(record, wantRaw["change_record"].(map[string]any)) || record["path"] != "docs/changes/LOCAL-001.md" {
		t.Errorf("cell.json change_record: %v", record)
	}
	// The branch landed on main: main is the merge, the landed commit (the approved one with the change record on top)
	// is in main, and the change record is committed there.
	mainHead := strings.TrimSpace(b.Git("rev-parse", "main"))
	landed, _ := merged["landed_commit"].(string)
	if merged["commit"] != mainHead || landed == "" {
		t.Fatalf("merged %v, main %s", merged, mainHead)
	}
	b.Git("merge-base", "--is-ancestor", landed, "main")
	approved := strings.TrimSpace(b.Git("rev-parse", landed+"^"))
	if approved != branchHead {
		t.Errorf("the landed commit's parent %s is not the approved commit %s", approved, branchHead)
	}
	if !b.Exists("app/invite.py") {
		t.Error("main lacks the ticket's code")
	}
	// The change record on main has the sections 0.38.1's has (its rounds differ: the fixture's ticket was reviewed twice),
	// and since 0.52.0 its Size.
	have := slices.DeleteFunc(sections(b.Git("show", "main:docs/changes/LOCAL-001.md")), func(s string) bool { return s == "## Size" })
	if want := sections(want.Read("docs/changes/LOCAL-001.md")); !slices.Equal(have, want) {
		t.Errorf("the change record's sections %v, the merged fixture's %v", have, want)
	}
	for _, name := range []string{"build-report.json", "evidence/summary.json", "review/decision.json", "review/round-1/packet.json",
		"review/round-1/votes/security.json", "spec.json", "plan.md"} {
		if _, err := os.Stat(filepath.Join(b.cell, filepath.FromSlash(name))); err != nil {
			t.Errorf("the merged ticket lacks %s, which the merged fixture holds", name)
		} else if _, err := os.Stat(want.Path(".factory/worktrees/LOCAL-001", filepath.FromSlash(name))); err != nil {
			t.Errorf("the merged fixture lacks %s", name)
		}
	}
	if d := b.json("review/decision.json"); d["outcome"] != "APPROVED" {
		t.Errorf("review/decision.json: %v", d)
	}
	wantExits := [][2]string{{"build#1", "built"}, {"verify#1", "PASS"}, {"review#1", "APPROVED"}, {"merge#1", "merged"}}
	if got := b.exits(); !slices.Equal(tail(got, len(wantExits)), wantExits) {
		t.Errorf("the lifecycle's station exits: %v", got)
	}

	// Cleanup: the plan first, then the run. With cleanup.archive at its default, nothing is archived: the folder, the
	// working copy and the local branch go, and one line is added to the run log.
	cplan := b.ok("cleanup", "plan", ticketID)
	if cplan["allowed"] != true {
		t.Fatalf("cleanup plan: %v", cplan)
	}
	done := b.ok("cleanup", "run", ticketID)
	if done["status"] != "CLEANED" || done["outcome"] != "merged" || done["branch_deleted"] != true {
		t.Fatalf("cleanup run: %v", done)
	}
	if b.Exists(".factory/worktrees/LOCAL-001") || strings.Contains(b.Git("branch", "--list"), "feature/LOCAL-001") {
		t.Error("the ticket's folder or branch is still there after cleanup")
	}
	if strings.TrimSpace(b.Git("rev-parse", "main")) != mainHead || strings.TrimSpace(b.Git("status", "--porcelain")) != "" {
		t.Error("cleanup changed the project's own folder")
	}
	runs := strings.Split(strings.TrimSpace(b.Read(".factory/archive/runs.jsonl")), "\n")
	run := map[string]any{}
	if err := json.Unmarshal([]byte(runs[len(runs)-1]), &run); err != nil {
		t.Fatal(err)
	}
	if run["ticket_id"] != ticketID || run["outcome"] != "merged" || run["rounds"] != float64(1) || run["first_pass"] != true ||
		run["review_rejections"] != float64(0) || run["human_approval"] != false {
		t.Errorf("the run log's line: %v", run)
	}
	b.Mach("cleanup", "run", ticketID).Refused("no-cell")
	// A finished ticket, which no fixture holds: what cleanup kept is listed, and every station's reading commands
	// answer or refuse.
	if kept := b.ok("cleanup", "forget", ticketID); kept["confirmed"] == true {
		t.Errorf("forget without --confirm: %v", kept)
	}
	for _, argv := range [][]string{{"intent", "status"}, {"intent", "status", ticketID}, {"build", "status", ticketID}, {"verify", "status", ticketID},
		{"review", "status", ticketID}, {"merge", "status", ticketID}, {"cleanup", "status"}, {"cleanup", "orphans"}, {"observe", "status"}, {"observe", "due"}} {
		if r := b.Mach(argv...); r.Code > 1 {
			t.Errorf("mach %s on a cleaned-up ticket ended with %d\n%s%s", strings.Join(argv, " "), r.Code, r.Stdout, r.Stderr)
		}
	}
}

// sections are a Markdown record's second-level headings.
func sections(text string) []string {
	var out []string
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(line, "## ") {
			out = append(out, line)
		}
	}
	return out
}

func jsonOf(t *testing.T, path string) map[string]any {
	t.Helper()
	m := map[string]any{}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func sameKeys(a, b map[string]any) bool {
	if a == nil || b == nil || len(a) != len(b) {
		return false
	}
	for k := range b {
		if _, ok := a[k]; !ok {
			return false
		}
	}
	return true
}

func tail[T any](s []T, n int) []T {
	if len(s) < n {
		return s
	}
	return s[len(s)-n:]
}
