package brief

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/v2"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"mach/internal/adr"
	"mach/internal/station/build/core"
	"mach/internal/testkit"
	"mach/internal/work"
)

const ticketID = "LOCAL-001"

func adrText(title string, applies []string, decision string) string {
	var items []string
	for _, a := range applies {
		items = append(items, "  - "+a)
	}
	return strings.Join([]string{"---", "status: accepted", "date: 2026-12-01", "applies-to:", strings.Join(items, "\n"), "---", "",
		"# " + title, "", "## Context and Problem Statement", "", "CONTEXT-MARKER: why this was needed, at length.", "",
		"## Considered Options", "", "- OPTIONS-MARKER one", "- the other", "", "## Decision Outcome", "", decision, "",
		"### Consequences", "", "CONSEQUENCE-MARKER Nothing else changes.", ""}, "\n")
}

func longDecision() string {
	var lines []string
	for n := 1; n <= 40; n++ {
		lines = append(lines, fmt.Sprintf("Line %d of the services decision: every service lives in app/ and takes its clock as an argument.", n))
	}
	return strings.Join(lines, "\n")
}

// withADRs is the building fixture with three ADRs in force (their copies in adrs/), a person's exception to one, a
// contract, and engineering decisions in the plan: as tests/test_faster_builder.py's BriefTest grooms its ticket.
func withADRs(t *testing.T) *testkit.Project {
	t.Helper()
	p := testkit.Fixture(t, "building")
	root := p.Path(".factory", "worktrees", ticketID)
	copies := map[string]string{
		"ADR-0001": adrText("Services live in app/", []string{"path:app/**"}, longDecision()),
		"ADR-0002": adrText("Documentation is Markdown under docs/", []string{"path:docs/**"}, "Write every document in Markdown under docs/."),
		"ADR-0003": adrText("Tests never reach the network", []string{"all"}, "No test opens a network connection; fake every outside service."),
	}
	var under []adr.PlannedADR
	for _, id := range []string{"ADR-0001", "ADR-0002", "ADR-0003"} {
		write(t, root+"/adrs/"+id+".md", copies[id])
		under = append(under, adr.PlannedADR{ID: id, Digest: adr.Digest(copies[id]), File: "docs/adr/" + id + ".md", Origin: "main", Copy: "adrs/" + id + ".md"})
	}
	plan := read(t, root+"/plan.md")
	plan = strings.Replace(plan, "## Contracts\n\n- None.", "## Contracts\n\n- `contracts/invite.json`: new. The invitation request and its answer (FR-01, FR-02)", 1)
	plan = strings.Replace(plan, "## Engineering decisions\n\n- None.", "## Engineering decisions\n\n- Keep invitations in memory: the slice stores nothing.\n"+
		"<!-- a hint for the planner -->\n- Send no e-mail in tests: the sender is passed in.", 1)
	write(t, root+"/plan.md", plan)
	b := open(t, p)
	err := b.UpdateInfo(func(c *work.Cell) error {
		c.ADRs.PlannedUnder = under
		c.ADRs.Applied = []string{"ADR-0001", "ADR-0002", "ADR-0003"}
		c.ADRExceptions = []adr.Exception{{ADR: "ADR-0003", By: "Dana Smith", Reason: "The invite sender test may call the local mail catcher on this machine.", At: "x"}}
		c.Contracts = []string{"contracts/invite.json"}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func open(t *testing.T, p *testkit.Project) *core.Build {
	t.Helper()
	b, err := core.OpenIn(context.Background(), p.Dir, ticketID, core.Options{Now: p.Now})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func contains(t *testing.T, text string, parts ...string) {
	t.Helper()
	for _, part := range parts {
		if !strings.Contains(text, part) {
			t.Errorf("%q is not in:\n%s", part, text)
		}
	}
}

// From BriefTest.test_the_brief_holds_each_decision_bounded_and_no_whole_adr.
func TestTheBriefHoldsEachDecisionBoundedAndNoWholeADR(t *testing.T) {
	t.Parallel()
	p := withADRs(t)
	b := open(t, p)
	record := Ensure(b, nil)
	if record == nil {
		t.Fatal("no brief")
	}
	if Path(b) != b.File(File) {
		t.Errorf("path %q", Path(b))
	}
	text := read(t, b.File(File))
	for _, id := range []string{"ADR-0001", "ADR-0002", "ADR-0003"} {
		contains(t, text, "### "+id+":")
	}
	contains(t, text, "Line 1 of the services decision", "[cut here; read adrs/ADR-0001.md for the rest]",
		`Exception to ADR-0003 for this ticket, recorded by Dana Smith. Their reason: "The invite sender test may call the local mail catcher`,
		"Keep invitations in memory: the slice stores nothing.", "Send no e-mail in tests",
		"- `contracts/invite.json`: new. The invitation request and its answer (FR-01, FR-02)",
		"`python3 -m unittest discover -s tests`", "mach build try LOCAL-001 <task>", "Applies to: path:app/**. Full text: adrs/ADR-0001.md.")
	for _, marker := range []string{"Line 40 of the services decision", "CONTEXT-MARKER", "OPTIONS-MARKER", "CONSEQUENCE-MARKER", "status: accepted", "a hint for the planner", "build.py", "—"} {
		if strings.Contains(text, marker) {
			t.Errorf("%q is in the brief", marker)
		}
	}
	if !regexp.MustCompile("```text\nNo test opens a network connection; fake every outside service\\.\n```").MatchString(text) {
		t.Error("a decision is not fenced as data")
	}
	if lines := strings.Split(text, "\n"); !strings.Contains(lines[2], "It is not the authority") || len(lines) >= 150 {
		t.Errorf("%d lines; third %q", len(lines), lines[2])
	}
	sum := sha256.Sum256([]byte(text))
	if record.Path != File || record.SHA256 != hex.EncodeToString(sum[:]) || !slices.Equal(record.ADRs, []string{"ADR-0001", "ADR-0002", "ADR-0003"}) {
		t.Errorf("%+v", record)
	}
	if b.Record.Brief != record {
		t.Error("the record is not set")
	}
}

// From BriefTest.test_adrs_for_task_follow_the_path_globs.
func TestADRsForTaskFollowThePathGlobs(t *testing.T) {
	t.Parallel()
	b := open(t, withADRs(t))
	ids := func(found []TaskADR) []string {
		var out []string
		for _, a := range found {
			out = append(out, a.ID)
		}
		return out
	}
	if got := ids(ForTask(b, b.Record.Task("T03"))); !slices.Equal(got, []string{"ADR-0003"}) { // tests/test_scenarios.py
		t.Errorf("T03: %v", got)
	}
	t04 := ForTask(b, b.Record.Task("T04")) // app/invite.py
	if got := ids(t04); !slices.Equal(got, []string{"ADR-0001", "ADR-0003"}) {
		t.Errorf("T04: %v", got)
	}
	if lines := strings.Split(t04[0].Decision, "\n"); len(lines) > TaskLines+1 {
		t.Errorf("%d lines", len(lines))
	}
	contains(t, t04[0].Decision, "read adrs/ADR-0001.md for the rest")
	if got := ids(ForTask(b, &core.Task{ID: "X"})); len(got) != 3 {
		t.Errorf("a task naming no file falls under every ADR: %v", got)
	}
	data, _ := json.Marshal(t04[0])
	var keys map[string]any
	_ = json.Unmarshal(data, &keys)
	if len(keys) != 3 || keys["id"] == nil || keys["title"] == nil || keys["decision"] == nil {
		t.Errorf("%s", data)
	}
}

// From BriefTest.test_written_once_and_again_when_the_adrs_or_the_plan_change.
func TestWrittenOnceAndAgainWhenWhatItSaysChanges(t *testing.T) {
	t.Parallel()
	p := withADRs(t)
	b := open(t, p)
	first, err := Refresh(b)
	if err != nil || first == nil {
		t.Fatal(err)
	}
	b = open(t, p)
	if b.Record.Brief == nil || b.Record.Brief.SHA256 != first.SHA256 {
		t.Fatal("refresh did not save the record")
	}
	again, _ := Refresh(b)
	if again.SHA256 != first.SHA256 || again.At != first.At {
		t.Error("the same inputs wrote it again")
	}
	copyPath := b.File("adrs", "ADR-0003.md")
	write(t, copyPath, strings.Replace(read(t, copyPath), "fake every outside service.", "fake every outside service, the clock included.", 1))
	second, _ := Refresh(open(t, p))
	if second.SHA256 == first.SHA256 {
		t.Error("an ADR copy changed and the brief did not")
	}
	contains(t, read(t, b.File(File)), "the clock included")
	planPath := b.File("plan.md")
	write(t, planPath, strings.Replace(read(t, planPath), "Keep invitations in memory", "Keep invitations in a dict", 1))
	third, _ := Refresh(open(t, p))
	if third.SHA256 == second.SHA256 {
		t.Error("the plan changed and the brief did not")
	}
	contains(t, read(t, b.File(File)), "Keep invitations in a dict")
	b = open(t, p)
	cmd := "python3 -m unittest discover -s tests -v"
	b.Record.TestCmd, b.Record.FormatCmd = &cmd, &cmd
	Ensure(b, nil)
	contains(t, read(t, b.File(File)), "`"+cmd+"` (the station", "- Format: `"+cmd+"` (`"+b.Command()+" format LOCAL-001 <task>`)")
	// A brief removed is written again even when the record says it is the same (a revision).
	_ = os.Remove(b.File(File))
	if Path(b) != "" {
		t.Error("a path for a brief that is not there")
	}
	if Ensure(b, b.Record.Brief) == nil || Path(b) == "" {
		t.Error("not written again")
	}
}

// The fixture's own brief: no ADR in force (ADR-0000 is planned under but applied to nothing), nothing excepted.
func TestTheFixturesBriefHasNoADR(t *testing.T) {
	t.Parallel()
	b := open(t, testkit.Fixture(t, "building"))
	in := ADRsInForce(b)
	if len(in.Apply) != 0 || len(in.Exceptions) != 0 || len(in.Proposed) != 0 {
		t.Errorf("%+v", in)
	}
	text, ids, err := Render(b)
	if err != nil || len(ids) != 0 {
		t.Fatal(err)
	}
	contains(t, text, "# Build brief: LOCAL-001 (Invite a teammate by email)", "None: the plan was made under no ADR that applies to it.",
		"None: the plan lists no contract.", "- Lint: none recorded.")
}

func TestBoundedLinesAndDataFence(t *testing.T) {
	t.Parallel()
	if got := BoundedLines("\n\na\nb\nc\n", 2, 100, "more"); got != "a\nb\n[cut here; more]" {
		t.Errorf("%q", got)
	}
	if got := BoundedLines("abcdef", 5, 3, "more"); got != "abc\n[cut here; more]" {
		t.Errorf("%q", got)
	}
	if got := BoundedLines("short", 5, 100, "more"); got != "short" {
		t.Errorf("%q", got)
	}
	if DataFence("no ticks") != "```" || DataFence("a ````` b") != "``````" {
		t.Error("fence")
	}
}

func TestPlanSection(t *testing.T) {
	t.Parallel()
	plan := "# P\n\n## Contracts\n\n- `a`: one\n\n### sub\nkept\n<!-- x -->\n## engineering DECISIONS  \n\n- d\n##\tNext\nz\n"
	if got := PlanSection(plan, "Contracts"); got != "- `a`: one\n\n### sub\nkept" {
		t.Errorf("%q", got)
	}
	if got := PlanSection(plan, "Engineering decisions"); got != "- d" {
		t.Errorf("%q", got)
	}
	if PlanSection(plan, "Missing") != "" {
		t.Error("a missing section")
	}
}

func TestSpecExcerpt(t *testing.T) {
	t.Parallel()
	b := open(t, testkit.Fixture(t, "building"))
	e := SpecExcerpt(b, []string{"FR-01", "INV-01", "AC-01"})
	if len(e.Requirements) != 2 || len(e.Scenarios) != 1 {
		t.Fatalf("%d requirements, %d scenarios", len(e.Requirements), len(e.Scenarios))
	}
	var first struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(e.Requirements[0], &first)
	if first.ID != "INV-01" {
		t.Errorf("invariants come first: %s", first.ID)
	}
	if e.Matrix == nil || !slices.Equal(e.Matrix.Rules, []string{"R4", "R5"}) || e.Matrix.Cases != 2 {
		t.Errorf("%+v", e.Matrix)
	}
	if e := SpecExcerpt(b, []string{"FR-99"}); len(e.Requirements) != 0 || e.Matrix != nil {
		t.Errorf("%+v", e)
	}
}
