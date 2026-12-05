package decide

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"

	"encoding/json/jsontext"
	"mach/internal/cli"
	"mach/internal/factory/decide/explain"
	"mach/internal/factory/intake"

	"mach/internal/issues"
	"mach/internal/slice"
	"mach/internal/station/audit"
	"mach/internal/station/merge/record"
	"mach/internal/testkit"
	"mach/internal/work"
)

// Written from 0.38.1 tests/test_operator_decision_joined.py TheOperatorDecidesTest: the person running the Factory
// answers the contract engineer's question, and that answer is enough. Ticket 2 of the 0.38.1 fixture
// waiting-on-dependency (SLICE-001 from GitHub issue #2; SLICE-002 is issue #3) goes from the question to the told
// issue through the real intent station and intake's TellAmendments; the belt's stops are a stand-in naming the stop
// 0.38.1's next_step names, GitHub a stand-in gh, and the contract engineer's edit of the spec file is done by the test.
// The plan prompt is internal/factory/belt's test; check-plan, review and the change record are the stations' own.

const (
	joinedQuestion = "FR-09 shows the seat count, which SLICE-002 builds. Should it move there?"
	joinedAnswer   = "Yes, move FR-09 into SLICE-002; this slice only invites."
	fr09           = "- **FR-09:** [Ubiquitous] The system SHALL show the number of seats in use on the Members page.\n"
)

// ghCalls puts a stand-in gh on PATH that records each call's arguments, and returns a reader of the comments posted on
// an issue.
func ghCalls(t *testing.T, p *testkit.Project) func(issue int) []string {
	t.Helper()
	log := filepath.Join(filepath.Dir(p.Dir), "gh-calls")
	if err := os.MkdirAll(log, 0o755); err != nil {
		t.Fatal(err)
	}
	p.Program("gh", fmt.Sprintf(`log='%s'
n=$(ls "$log" | wc -l | tr -d ' ')
for a in "$@"; do printf '%%s\0' "$a"; done > "$log/$(printf %%05d $((n+1)))"`, log))
	return func(issue int) []string {
		names, _ := os.ReadDir(log)
		var files []string
		for _, n := range names {
			files = append(files, n.Name())
		}
		sort.Strings(files)
		var out []string
		for _, name := range files {
			data, _ := os.ReadFile(filepath.Join(log, name))
			c := strings.Split(strings.TrimSuffix(string(data), "\x00"), "\x00")
			if len(c) >= 5 && c[0] == "issue" && c[1] == "comment" && c[2] == fmt.Sprint(issue) && c[3] == "--body" {
				out = append(out, c[4])
			}
		}
		return out
	}
}

func TestOneAnswerCarriesTheSliceFromTheQuestionToTheToldIssue(t *testing.T) {
	parallel.Store(t, true) // a stand-in gh on PATH: this test is not run alongside others
	f := newFx(t)
	f.p = testkit.Fixture(t, "waiting-on-dependency")
	f.p.Env["ISSUE_PROVIDER"] = ""
	comments := ghCalls(t, f.p)
	// The ticket station and the intent station as internal/joined makes them (joined imports this package, so it cannot
	// be imported here): the ticket station with the audit station's rule for contracts, the intent station filing
	// through it.
	tickets := issues.New()
	tickets.Needs.IsContract = audit.IsContract
	var root *cli.Command
	f.n.Station = InTree(func() *cli.Command { return root })
	checkSpec := func(_ context.Context, in work.SpecInput) ([]work.Finding, jsontext.Value, error) { // joined.CheckSpec
		findings, model := slice.Analyze(in.Text, in.Name, slice.Options{Others: in.Others, Ready: in.Ready, Principles: in.Principles,
			Shipped: in.Shipped, Policies: in.Packs})
		data, err := json.Marshal(model, json.Deterministic(true))
		return findings, data, err
	}
	intent := work.Needs{Tracker: tickets.OpenCall, RiskFor: tickets.RiskFor, CheckSpec: checkSpec}
	root = &cli.Command{Name: "mach", Sub: append(append(Commands(f.n), work.Commands(intent)...), tickets.Commands()...)}
	f.p.Root = root
	const id = "2"
	f.p.Mach("intent", "spec-question", id, "--question", joinedQuestion).OK()
	f.steps[id] = explain.Step{Action: "stop", Stop: true, Needs: explain.Ptr("product-answer"), Stage: explain.Ptr("spec-ready"), Reason: "The contract engineer asked."}

	// The person is asked, and answering here is the recommended way.
	var l Listing
	f.p.Mach("decide", id).OK().Into(&l)
	if len(l.Tickets) != 1 || len(l.Tickets[0].Options) < 2 || l.Tickets[0].Options[0].Key != "answer" || !l.Tickets[0].Options[0].Recommended ||
		l.Tickets[0].Options[1].Key != "ask" || l.Tickets[0].Options[1].Recommended {
		t.Fatalf("%+v", l.Tickets)
	}
	done := f.do(id, "answer", "--by", "Erin Eng", "--reason", joinedAnswer)
	if !done.Done || !strings.Contains(done.Now, "Erin Eng") {
		t.Fatalf("%+v", done)
	}
	tk, err := work.At(f.p.Dir, id, work.Env{Now: f.p.Now, Getenv: func(string) string { return "" }})
	if err != nil {
		t.Fatal(err)
	}
	cell, err := tk.Cell()
	if err != nil || cell.AmendmentOpen == nil || cell.AmendmentOpen.Words != joinedAnswer || cell.AmendmentOpen.By != "Erin Eng" {
		t.Fatalf("amendment_open %+v %v", cell.AmendmentOpen, err)
	}

	// The contract engineer writes the decision into the spec, and the intent station records it as amendment 1.
	spec := tk.Path("repo", *cell.SpecPath)
	data, err := os.ReadFile(spec)
	if err != nil || !strings.Contains(string(data), fr09) {
		t.Fatalf("the fixture's spec has no FR-09: %v", err)
	}
	edited := strings.Replace(strings.Replace(string(data), fr09, "", 1), "- **Covers:** FR-01, FR-02, FR-09", "- **Covers:** FR-01, FR-02", 1)
	if err := os.WriteFile(spec, []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}
	var amended map[string]any
	f.p.Mach("intent", "spec-amend", id, "--summary", "FR-09 moved to SLICE-002.", "--moved", "FR-09=SLICE-002").OK().Into(&amended)
	if amended["status"] != "AMENDED" || amended["label"] != "SLICE-001 r1 + amendment 1" || fmt.Sprint(amended["ids_removed"]) != "[FR-09]" {
		t.Fatalf("%v", amended)
	}
	var export struct {
		FRs []struct {
			ID string `json:"id"`
		} `json:"functional_requirements"`
	}
	if err := json.Unmarshal([]byte(f.p.Read(".factory/worktrees/2/spec.json")), &export); err != nil || len(export.FRs) == 0 {
		t.Fatalf("spec.json: %v", err)
	}
	for _, fr := range export.FRs {
		if fr.ID == "FR-09" {
			t.Error("spec.json still holds FR-09 among the functional requirements")
		}
	}

	// decide shows it as data, not told yet, with undo offered.
	f.steps[id] = explain.Step{Action: "stop", Stop: true, Needs: explain.Ptr("adr-fix"), Stage: explain.Ptr("spec-ready"), Reason: "An ADR cannot be read."}
	shown := func() AmendmentFact {
		t.Helper()
		var l Listing
		f.p.Mach("decide", id).OK().Into(&l)
		a := l.Tickets[0].Situation.Amendments
		if len(a) != 1 || a[0].Label != "SLICE-001 r1 + amendment 1" || a[0].By != "Erin Eng" || a[0].Words != joinedAnswer ||
			optionOf(l.Tickets[0], "amend-undo") == nil {
			t.Fatalf("%+v %v", a, keys(l.Tickets[0]))
		}
		return a[0]
	}
	if told := shown().Told; told != "not yet" {
		t.Errorf("told %q", told)
	}

	// The product manager is told, not asked: one comment on the slice's issue, and the slice the requirement moved to hears.
	line, err := intake.Open(context.Background(), f.p.Dir, f.p.Now, func(string) string { return "" }, &intake.Needs{})
	if err != nil {
		t.Fatal(err)
	}
	if counts := line.TellAmendments(nil, id); counts["told"] != 2 || counts["problems"] != 0 {
		t.Fatalf("%v", counts)
	}
	said := comments(2)
	if len(said) != 1 {
		t.Fatalf("%d comments", len(said))
	}
	for _, part := range []string{"SLICE-001 r1 + amendment 1", "Erin Eng", "> " + joinedAnswer, "FR-09 to SLICE-002", "Nothing waits for you."} {
		if !strings.Contains(said[0], part) {
			t.Errorf("the comment does not say %q:\n%s", part, said[0])
		}
	}
	if target := comments(3); len(target) != 1 || !strings.Contains(target[0], "moved requirements from SLICE-001 to SLICE-002") {
		t.Errorf("%v", target)
	}
	line.TellAmendments(nil, id)
	if len(comments(2)) != 1 || len(comments(3)) != 1 {
		t.Error("told twice")
	}
	if a := shown(); a.Told != "told" || a.ToldURL == nil || !strings.HasSuffix(*a.ToldURL, "/issues/2") {
		t.Errorf("%+v", a)
	}
	if !slices.Contains(DataFields, "situation.amendments[].words") {
		t.Error("their words are not named as data")
	}

	// The change record names the amended spec and whose decision it was.
	text := record.Render(record.Input{Root: tk.Dir, Ticket: id, Cell: record.Load(tk.Path("cell.json"))})
	for _, part := range []string{"SLICE-001 r1 + amendment 1", "Moved to SLICE-002: FR-09", "Decided by: Erin Eng"} {
		if !strings.Contains(text, part) {
			t.Errorf("the change record does not say %q", part)
		}
	}
}
