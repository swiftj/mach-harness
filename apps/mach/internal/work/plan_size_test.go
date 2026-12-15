package work

import (
	"os"
	"slices"
	"strings"
	"testing"

	"mach/internal/config"
	"mach/internal/testkit"
)

// plannedAt plans the groomed fixture with spec (nil: its own) from the plan skeleton, filled in as an engineer would,
// under settings (nil: the defaults), and returns check-plan's answer.
func plannedAt(t *testing.T, spec map[string]any, settings map[string]any) (*testkit.Project, *Ticket, map[string]any) {
	t.Helper()
	p, tk := groomedFor(t, spec, nil)
	if settings != nil {
		p.Record(".factory/config.json", settings)
	}
	return p, tk, replanned(t, p, tk)
}

// replanned writes the plan again from the skeleton and checks it.
func replanned(t *testing.T, p *testkit.Project, tk *Ticket) map[string]any {
	t.Helper()
	p.Mach("intent", "plan-brief", "LOCAL-001").OK()
	var kept []string
	for _, line := range strings.Split(p.Read(".factory/worktrees/LOCAL-001/plan.md"), "\n") {
		if !strings.HasPrefix(line, "### ") { // the stand-ins carry no lane planner
			kept = append(kept, line)
		}
	}
	if err := os.WriteFile(tk.Path("plan.md"), []byte(filled(strings.Join(kept, "\n"))), 0o644); err != nil {
		t.Fatal(err)
	}
	got := answerOf(p.Mach("intent", "check-plan", "LOCAL-001", "--no-commit"))
	if got["status"] != "PLANNED" {
		t.Fatalf("%v", got)
	}
	return got
}

func sizeSize(t *testing.T, tk *Ticket) *PlanSize {
	t.Helper()
	z := cellOf(t, tk).PlanSize
	if z == nil {
		t.Fatal("no plan_size in cell.json")
	}
	return z
}

// check-plan measures every plan it passes: tasks, files split by the build station's rule for test files, requirements,
// scenarios and matrix cases. A plan within the project's size says nothing more.
func TestCheckPlanRecordsThePlansSize(t *testing.T) {
	t.Parallel()
	_, tk, got := plannedAt(t, sized(2, 1, 2, 2, nil), nil)
	z := sizeSize(t, tk)
	if z.Tasks != int(got["tasks"].(float64)) || z.FunctionalRequirements != 2 || z.Invariants != 1 || z.Requirements != 3 || z.Scenarios != 2 ||
		z.MatrixCases != 4 || z.At == "" {
		t.Fatalf("%+v", z)
	}
	if z.TestFiles == 0 || z.ProductFiles == 0 || z.TestFiles+z.ProductFiles != z.Files {
		t.Fatalf("files: %+v", z)
	}
	if len(z.Large) != 0 || z.Split != nil || got["size"] != nil {
		t.Fatalf("a plan within the size is said to be large: %+v %v", z, got["size"])
	}
}

// A plan past a limit says so in one sentence with its numbers, lists what it passed, proposes a split by the
// requirements its tasks serve, and says its build waits for a person.
func TestALargePlanIsSaidWithItsNumbersAndASplitIsProposed(t *testing.T) {
	t.Parallel()
	_, tk, got := plannedAt(t, sized(12, 12, 12, 3, nil), nil)
	z := sizeSize(t, tk)
	if z.Tasks != 27 || z.Requirements != 24 {
		t.Fatalf("%+v", z)
	}
	var measures []string
	for _, p := range z.Large {
		measures = append(measures, p.Measure)
	}
	if !slices.Equal(measures, []string{"tasks", "requirements"}) || z.Large[0].Limit != 15 || z.Large[1].Limit != 20 {
		t.Fatalf("large: %+v", z.Large)
	}
	said, _ := got["size"].(string)
	if !strings.HasPrefix(said, "This plan touches ") || !strings.Contains(said, " in 27 tasks for 24 requirements, past this project's size for "+
		"one review (15 tasks, 20 requirements). A slice this size makes a pull request a person cannot review well.") ||
		!strings.Contains(said, "Its build waits for a person once: build it as planned, or split the slice (mach decide LOCAL-001).") {
		t.Fatalf("%q", said)
	}
	if strings.ContainsAny(said, "—–") {
		t.Errorf("a dash: %q", said)
	}
	// No limit is passed twice over (27 tasks of 15, 24 requirements of 20): two parts, every functional requirement in
	// one, every task in one.
	if len(z.Split) != 2 {
		t.Fatalf("split: %+v", z.Split)
	}
	var reqs, tasks []string
	for _, part := range z.Split {
		if len(part.Requirements) == 0 || len(part.Tasks) == 0 {
			t.Errorf("an empty part: %+v", part)
		}
		reqs, tasks = append(reqs, part.Requirements...), append(tasks, part.Tasks...)
	}
	if len(reqs) != 12 || len(tasks) != 27 || len(slices.Compact(slices.Sorted(slices.Values(tasks)))) != 27 {
		t.Fatalf("%v %v", reqs, tasks)
	}
}

// The limits are the project's settings: 0 turns one off; with the stop off a large plan is said and nothing waits.
func TestTheSizeLimitsAreSettings(t *testing.T) {
	t.Parallel()
	_, tk, got := plannedAt(t, sized(12, 12, 12, 3, nil), map[string]any{"plan": map[string]any{"size": map[string]any{"tasks": 0, "requirements": 0}}})
	if z := sizeSize(t, tk); len(z.Large) != 0 || got["size"] != nil {
		t.Fatalf("limits turned off: %+v %v", z.Large, got["size"])
	}
	_, tk, got = plannedAt(t, sized(12, 12, 12, 3, nil), map[string]any{"plan": map[string]any{"size": map[string]any{"stop": false}}})
	said, _ := got["size"].(string)
	if len(sizeSize(t, tk).Large) != 2 || !strings.HasPrefix(said, "This plan touches") || strings.Contains(said, "waits for a person") {
		t.Fatalf("%q", said)
	}
}

// A person's word that a large plan is built as planned is recorded with their name, and holds over a re-plan; a
// supervised execution cannot give it.
func TestBuildingALargePlanAsPlannedIsAPersonsWordThatHoldsOverAReplan(t *testing.T) {
	t.Parallel()
	p, tk, _ := plannedAt(t, sized(12, 12, 12, 3, nil), nil)
	cfg := config.Default()
	if passed, _ := tk.SizeStop(cellOf(t, tk), cfg); len(passed) != 2 {
		t.Fatalf("it does not wait: %v", passed)
	}
	p.Env["MACH_EXECUTION_ID"] = "x0123456789ab"
	p.Mach("intent", "size-accept", "LOCAL-001", "--by", "Dana Smith").Refused("person-only")
	delete(p.Env, "MACH_EXECUTION_ID")
	got := answerOf(p.Mach("intent", "size-accept", "LOCAL-001", "--by", "Dana Smith", "--via", "floor"))
	if !strings.HasPrefix(got["now"].(string), "Dana Smith's word is recorded: LOCAL-001 is built as planned") {
		t.Fatalf("%v", got)
	}
	a := sizeSize(t, tk).Accepted
	if a == nil || a.By != "Dana Smith" || a.Via != "floor" || a.At == "" || a.Tasks != 27 || a.Requirements != 24 {
		t.Fatalf("%+v", a)
	}
	if _, z := tk.SizeStop(cellOf(t, tk), cfg); z != nil {
		t.Fatal("it still waits after a person accepted it")
	}
	p.Mach("intent", "replan", "LOCAL-001", "--reason", "The plan should name the email service's retry.", "--by", "Dana Smith").OK()
	again := replanned(t, p, tk)
	if a := sizeSize(t, tk).Accepted; a == nil || a.By != "Dana Smith" {
		t.Fatalf("the word is lost by a re-plan: %+v", a)
	}
	if _, z := tk.SizeStop(cellOf(t, tk), cfg); z != nil || strings.Contains(again["size"].(string), "waits for a person") {
		t.Fatalf("a re-plan of the same size stops again: %v", again["size"])
	}
}

// A plan grown past what a person accepted by half again waits again; a small change, a factory-tuning and a hardening
// ticket never wait.
func TestWhatNeverWaitsForItsSize(t *testing.T) {
	t.Parallel()
	cfg := config.Default()
	p := project(t)
	tk := ticket(t, p, "LOCAL-001")
	large := func() *Cell {
		return &Cell{PlanSize: &PlanSize{Tasks: 20, ProductFiles: 10, Requirements: 5}}
	}
	if passed, _ := tk.SizeStop(large(), cfg); len(passed) != 1 || passed[0].Measure != "tasks" {
		t.Fatalf("%v", passed)
	}
	accepted := large()
	accepted.PlanSize.Accepted = &SizeAccepted{By: "Dana", Tasks: 20, ProductFiles: 10, Requirements: 5}
	if _, z := tk.SizeStop(accepted, cfg); z != nil {
		t.Fatal("accepted")
	}
	accepted.PlanSize.Tasks = 30 // half again: not past it
	if _, z := tk.SizeStop(accepted, cfg); z != nil {
		t.Fatal("half again is what was accepted")
	}
	accepted.PlanSize.Tasks = 31
	if _, z := tk.SizeStop(accepted, cfg); z == nil {
		t.Fatal("grown past half again, and not stopped")
	}
	small := large()
	small.Kind, small.Small = KindSmall, &Small{From: "engineer"}
	if _, z := tk.SizeStop(small, cfg); z != nil {
		t.Fatal("a small change")
	}
	for _, label := range []string{"factory-tuning", "repo-hardening"} {
		p.Record(".factory/inbox/LOCAL-001.json", map[string]any{"labels": []string{label}})
		if _, z := tk.SizeStop(large(), cfg); z != nil {
			t.Errorf("%s", label)
		}
	}
	off := config.Default()
	off.Plan.Size.Stop = false
	if _, z := tk.SizeStop(large(), off); z != nil {
		t.Fatal("plan.size.stop false")
	}
}

// The proposal keeps every task once; one that serves requirements of two parts stays in the first.
func TestTheProposedSplitGroupsTasksByTheirRequirements(t *testing.T) {
	t.Parallel()
	isTest := func(f string) bool { return strings.HasPrefix(f, "tests/") }
	tasks := []PlanTask{
		{ID: "T01", Kind: "contract", Files: []string{"app/api.py"}},
		{ID: "T02", Kind: "test", IDs: []string{"FR-01", "FR-02", "FR-03", "FR-04"}, Files: []string{"tests/test_matrix.py"}},
		{ID: "T03", Kind: "test", IDs: []string{"FR-01"}, Files: []string{"tests/test_a.py"}},
		{ID: "T04", Kind: "impl", IDs: []string{"FR-01", "FR-02"}, Files: []string{"app/a.py"}},
		{ID: "T05", Kind: "test", IDs: []string{"FR-03"}, Files: []string{"tests/test_c.py"}},
		{ID: "T06", Kind: "impl", IDs: []string{"FR-03", "FR-04"}, Files: []string{"app/c.py", "app/d.py"}},
	}
	got := proposeSplit(tasks, []string{"FR-01", "FR-02", "FR-03", "FR-04"}, isTest, 2)
	if len(got) != 2 || !slices.Equal(got[0].Requirements, []string{"FR-01", "FR-02"}) || !slices.Equal(got[1].Requirements, []string{"FR-03", "FR-04"}) {
		t.Fatalf("%+v", got)
	}
	if !slices.Equal(got[0].Tasks, []string{"T01", "T02", "T03", "T04"}) || !slices.Equal(got[1].Tasks, []string{"T05", "T06"}) {
		t.Fatalf("%+v", got)
	}
	if got[0].ProductFiles != 2 || got[1].ProductFiles != 2 {
		t.Fatalf("%+v", got)
	}
	if proposeSplit(tasks, []string{"FR-01"}, isTest, 2) != nil {
		t.Fatal("one requirement is split")
	}
}
