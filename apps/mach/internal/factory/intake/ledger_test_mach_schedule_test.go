package intake

import (
	"crypto/sha256"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"mach/internal/cli"
	"mach/internal/factory/intake/schedule"
	"mach/internal/store"
	"mach/internal/testkit"
)

// The `schedule` command, from 0.38.1 tests/test_mach_schedule.py CommandTest: which of several tickets may start now
// and why the others wait, on small projects made of cells and plans. It reads only.

func schedulePlan(files ...string) string {
	var rows []string
	for _, name := range files {
		rows = append(rows, fmt.Sprintf("| `%s` | modify | T01 |", name))
	}
	return "# Plan\n\n## Tasks\n\n- [ ] T01 [test] A test for the change (FR-01)\n\n" +
		"## File touch map\n\n| File | Change | Tasks |\n|------|--------|-------|\n" + strings.Join(rows, "\n") + "\n"
}

func scheduleProject(t *testing.T, maxParallel int) *testkit.Project {
	t.Helper()
	p := testkit.New(t)
	p.Record(".factory/config.json", map[string]any{"tickets": map[string]any{"provider": "local"}, "factory": map[string]any{"max_parallel": maxParallel}})
	p.Root = tree(standIns())
	return p
}

// scheduleCell writes a ticket's cell and, when files are given, its plan.
func scheduleCell(p *testkit.Project, ticket, stage, risk string, files ...string) {
	p.Record(".factory/worktrees/"+ticket+"/cell.json", map[string]any{"ticket_id": ticket, "stage": stage, "risk": risk, "isolation": "none"})
	if len(files) > 0 {
		p.Write(".factory/worktrees/"+ticket+"/plan.md", schedulePlan(files...))
	}
}

func scheduleOf(t *testing.T, p *testkit.Project, args ...string) schedule.Report {
	t.Helper()
	var rep schedule.Report
	p.Mach(append([]string{"schedule"}, args...)...).OK().Into(&rep)
	return rep
}

func startedIDs(rep schedule.Report) []string {
	var out []string
	for _, s := range rep.Start {
		out = append(out, s.TicketID)
	}
	return out
}

// runArgs is the workflow's arguments without what differs on every machine.
func runArgs(args map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range args {
		if !slices.Contains([]string{"run_script", "project", "python", "holder"}, k) {
			out[k] = v
		}
	}
	return out
}

func TestTheScheduleReportAndWhatToHandTheBelt(t *testing.T) {
	t.Parallel()
	p := scheduleProject(t, 3)
	scheduleCell(p, "LOCAL-001", "planned", "Medium", "app/x.py")
	scheduleCell(p, "LOCAL-002", "planned", "Medium", "app/x.py", "app/y.py")
	scheduleCell(p, "LOCAL-003", "spec-ready", "Medium")
	rep := scheduleOf(t, p, "LOCAL-001", "LOCAL-002", "LOCAL-003", "LOCAL-004")
	if got := startedIDs(rep); !slices.Equal(got, []string{"LOCAL-001", "LOCAL-003", "LOCAL-004"}) {
		t.Fatalf("started %v", got)
	}
	until := map[string]string{}
	for _, s := range rep.Start {
		until[s.TicketID] = deref(s.Until)
	}
	if until["LOCAL-001"] != "" || until["LOCAL-003"] != "build" || until["LOCAL-004"] != "build" {
		t.Fatalf("a ticket with a plan runs on; one being prepared goes as far as the build: %v", until)
	}
	if len(rep.Held) != 1 || rep.Held[0].TicketID != "LOCAL-002" || rep.Held[0].Rule != "overlap" || !slices.Equal(rep.Held[0].After, []string{"LOCAL-001"}) ||
		!strings.Contains(rep.Held[0].Why, "app/x.py") {
		t.Fatalf("held %+v", rep.Held)
	}
	c := rep.Ceiling
	if c.Settings != 3 || c.High != 3 || c.HighSettings != 3 || c.InForce != 3 || c.RaisedByPerson || c.ClampedFrom != nil || c.Note != nil {
		t.Fatalf("ceiling %+v", c)
	}
	if len(rep.Batches) != 2 || !slices.Equal(rep.Batches[0], []string{"LOCAL-001", "LOCAL-003", "LOCAL-004"}) || !slices.Equal(rep.Batches[1], []string{"LOCAL-002"}) {
		t.Fatalf("batches %v", rep.Batches)
	}
	if rep.Started || rep.Workflow != "mach:belt" || rep.DependenciesKnown {
		t.Fatalf("%+v", rep)
	}
	if got := runArgs(rep.WorkflowArgs); fmt.Sprint(got) != fmt.Sprint(map[string]any{"tickets": []any{"LOCAL-001", "LOCAL-002", "LOCAL-003", "LOCAL-004"}}) {
		t.Fatalf("workflow args %v", got)
	}
	phases := map[string]schedule.Facts{}
	for _, f := range rep.Tickets {
		phases[f.TicketID] = f
	}
	if f := phases["LOCAL-002"]; f.Phase != "line" || !slices.Equal(f.Files, []string{"app/x.py", "app/y.py"}) {
		t.Fatalf("%+v", f)
	}
	if f := phases["LOCAL-004"]; f.Phase != "prepare" || f.Files != nil {
		t.Fatalf("a ticket with no cell yet is being prepared: %+v", f)
	}
}

func TestRunningTicketsAreSkippedAndCountAgainstTheCeiling(t *testing.T) {
	t.Parallel()
	p := scheduleProject(t, 3)
	for _, ticket := range []string{"LOCAL-001", "LOCAL-002", "LOCAL-003"} {
		scheduleCell(p, ticket, "planned", "Medium", ticket)
	}
	rep := scheduleOf(t, p, "LOCAL-001", "LOCAL-002", "LOCAL-003", "--running", "LOCAL-001", "--limit", "2")
	if !slices.Equal(startedIDs(rep), []string{"LOCAL-002"}) || !slices.Equal(rep.Running, []string{"LOCAL-001"}) || !slices.Equal(rep.SkippedAsRunning, []string{"LOCAL-001"}) {
		t.Fatalf("%+v", rep)
	}
	if rep.Held[0].Rule != "ceiling" {
		t.Fatalf("%+v", rep.Held)
	}
	if got := runArgs(rep.WorkflowArgs); fmt.Sprint(got) != fmt.Sprint(map[string]any{"tickets": []any{"LOCAL-002", "LOCAL-003"}, "limit": float64(2)}) {
		t.Fatalf("workflow args %v", got)
	}
}

func TestAHighLimitIsClampedAndSequentialIsOne(t *testing.T) {
	t.Parallel()
	p := scheduleProject(t, 3)
	for _, ticket := range []string{"LOCAL-001", "LOCAL-002", "LOCAL-003", "LOCAL-004"} {
		scheduleCell(p, ticket, "planned", "Medium", ticket)
	}
	rep := scheduleOf(t, p, "LOCAL-001", "LOCAL-002", "LOCAL-003", "LOCAL-004", "--limit", "6")
	if rep.Ceiling.InForce != 3 || rep.Ceiling.ClampedFrom == nil || *rep.Ceiling.ClampedFrom != 6 || len(rep.Start) != 3 || rep.Ceiling.Note == nil {
		t.Fatalf("%+v", rep.Ceiling)
	}
	rep = scheduleOf(t, p, "LOCAL-001", "LOCAL-002", "--sequential")
	if !slices.Equal(startedIDs(rep), []string{"LOCAL-001"}) || rep.WorkflowArgs["sequential"] != true {
		t.Fatalf("%+v", rep)
	}
	if r := p.Mach("schedule", "LOCAL-001", "--limit", "0"); r.Code != 1 {
		t.Fatalf("--limit 0 is refused: %d %s", r.Code, r.Stderr)
	}
}

func TestAPersonMayRaiseTheLimitForOneRunUpToEight(t *testing.T) {
	t.Parallel()
	p := scheduleProject(t, 3)
	var names []string
	for n := 1; n <= 10; n++ {
		names = append(names, fmt.Sprintf("LOCAL-%03d", n))
		scheduleCell(p, names[n-1], "planned", "Medium", names[n-1])
	}
	rep := scheduleOf(t, p, append(slices.Clone(names), "--limit", "5", "--by-person")...)
	if rep.Ceiling.InForce != 5 || !rep.Ceiling.RaisedByPerson || len(rep.Start) != 5 || rep.WorkflowArgs["by_person"] != true || rep.WorkflowArgs["limit"] != float64(5) {
		t.Fatalf("%+v %v", rep.Ceiling, rep.WorkflowArgs)
	}
	rep = scheduleOf(t, p, append(slices.Clone(names), "--limit", "20", "--by-person")...)
	if rep.Ceiling.InForce != 8 || rep.Ceiling.ClampedFrom == nil || *rep.Ceiling.ClampedFrom != 20 || len(rep.Start) != 8 {
		t.Fatalf("%+v", rep.Ceiling)
	}
	if r := p.Mach("schedule", "LOCAL-001", "--by-person"); r.Code != 1 {
		t.Fatalf("--by-person without --limit is refused: %d", r.Code)
	}
}

// supervisedLedger writes the supervisor's executions into the intake ledger, as a supervised execution finds them.
// The execution's ticket is read as 0.38.1 run.py execution_scope reads it: the ledger's execution under MACH_EXECUTION_ID.
func supervised(p *testkit.Project, executions map[string]map[string]string) {
	p.Record(".factory/intake/ledger.json", map[string]any{"supervisor": map[string]any{"executions": executions}})
	p.Env["MACH_EXECUTION_ID"] = "x0123456789ab"
	n := standIns()
	n.ExecutionScope = func(c *cli.Call) (string, error) {
		var led struct {
			Supervisor struct {
				Executions map[string]struct {
					TicketID string `json:"ticket_id"`
				} `json:"executions"`
			} `json:"supervisor"`
		}
		_ = store.Read(store.In(c.Project).Factory()+"/intake/ledger.json", &led)
		return led.Supervisor.Executions[c.Env("MACH_EXECUTION_ID")].TicketID, nil
	}
	p.Root = tree(n)
}

func driving(p *testkit.Project) {
	delete(p.Env, "MACH_EXECUTION_ID")
	p.Root = tree(standIns())
}

func TestByPersonAndOtherTicketsAreRefusedInsideASupervisedExecution(t *testing.T) {
	t.Parallel()
	p := scheduleProject(t, 3)
	scheduleCell(p, "LOCAL-001", "planned", "Medium", "a")
	supervised(p, map[string]map[string]string{"x0123456789ab": {"ticket_id": "LOCAL-001"}})
	p.Mach("schedule", "LOCAL-001", "--limit", "4", "--by-person").Refused("by-person-supervised")
	p.Mach("schedule", "LOCAL-001", "LOCAL-002").Refused("out-of-scope")
}

func TestInsideASupervisedExecutionTheSupervisorsOtherExecutionsCount(t *testing.T) {
	t.Parallel()
	p := scheduleProject(t, 3)
	mine := map[string]string{"ticket_id": "LOCAL-001", "state": "started"}
	scheduleCell(p, "LOCAL-001", "planned", "Medium", "src/a.py", "src/shared.py")
	scheduleCell(p, "LOCAL-002", "planned", "Medium", "src/shared.py")
	supervised(p, map[string]map[string]string{"x0123456789ab": mine, "y0123456789ab": {"ticket_id": "LOCAL-002", "state": "started"}})
	rep := scheduleOf(t, p, "LOCAL-001")
	if len(rep.Start) != 0 || !slices.Equal(rep.Beside, []string{"LOCAL-002"}) || len(rep.Running) != 0 {
		t.Fatalf("%+v", rep)
	}
	if len(rep.Held) != 1 || rep.Held[0].Rule != "overlap" || !slices.Equal(rep.Held[0].After, []string{"LOCAL-002"}) || !strings.Contains(rep.Held[0].Why, "src/shared.py") {
		t.Fatalf("%+v", rep.Held)
	}
	// An execution that has ended runs beside nothing.
	supervised(p, map[string]map[string]string{"x0123456789ab": mine, "y0123456789ab": {"ticket_id": "LOCAL-002", "state": "finished"}})
	if got := startedIDs(scheduleOf(t, p, "LOCAL-001")); !slices.Equal(got, []string{"LOCAL-001"}) {
		t.Fatalf("%v", got)
	}
	// No file in common: it takes no place from this run's ceiling either.
	scheduleCell(p, "LOCAL-002", "planned", "Medium", "src/b.py")
	p.Record(".factory/config.json", map[string]any{"tickets": map[string]any{"provider": "local"}, "factory": map[string]any{"max_parallel": 1}})
	supervised(p, map[string]map[string]string{"x0123456789ab": mine, "y0123456789ab": {"ticket_id": "LOCAL-002", "state": "started"}})
	if got := startedIDs(scheduleOf(t, p, "LOCAL-001")); !slices.Equal(got, []string{"LOCAL-001"}) {
		t.Fatalf("%v", got)
	}
}

func TestASupervisedPeerWithNoPlanYetHoldsATicketInTheLine(t *testing.T) {
	t.Parallel()
	p := scheduleProject(t, 3)
	scheduleCell(p, "LOCAL-001", "planned", "Medium", "src/a.py")
	scheduleCell(p, "LOCAL-002", "spec-ready", "Medium")
	executions := map[string]map[string]string{"x0123456789ab": {"ticket_id": "LOCAL-001", "state": "started"}, "y0123456789ab": {"ticket_id": "LOCAL-002", "state": "claimed"}}
	supervised(p, executions)
	rep := scheduleOf(t, p, "LOCAL-001")
	if len(rep.Start) != 0 || rep.Held[0].Rule != "overlap" || !slices.Equal(rep.Held[0].After, []string{"LOCAL-002"}) {
		t.Fatalf("%+v", rep)
	}
	// Being prepared itself, it writes no code yet, so it goes as far as the build.
	scheduleCell(p, "LOCAL-001", "spec-ready", "Medium")
	rep = scheduleOf(t, p, "LOCAL-001")
	if len(rep.Start) != 1 || deref(rep.Start[0].Until) != "build" {
		t.Fatalf("%+v", rep)
	}
	driving(p) // a person driving: no execution counts
	if rep := scheduleOf(t, p, "LOCAL-001"); len(rep.Beside) != 0 {
		t.Fatalf("%+v", rep.Beside)
	}
}

func TestBareNumbersResolveAndAnAmbiguousOneIsRefused(t *testing.T) {
	t.Parallel()
	p := scheduleProject(t, 3)
	scheduleCell(p, "LOCAL-001", "planned", "Medium", "a")
	scheduleCell(p, "LOCAL-002", "planned", "Medium", "b")
	rep := scheduleOf(t, p, "1", "LOCAL-002", "--running", "2")
	if len(rep.Start) != 1 || rep.Start[0].TicketID != "LOCAL-001" || rep.Start[0].Given != "1" || !slices.Equal(rep.Running, []string{"LOCAL-002"}) ||
		rep.ResolvedFrom["LOCAL-001"] != "1" || rep.ResolvedFrom["LOCAL-002"] != "2" {
		t.Fatalf("%+v", rep)
	}
	scheduleCell(p, "JIRA-1", "planned", "Medium", "c")
	msg, _ := p.Mach("schedule", "1", "LOCAL-002").Refused("ambiguous-ticket")
	if !strings.Contains(msg, "JIRA-1, LOCAL-001") {
		t.Fatalf("%s", msg)
	}
}

// digestTree is every file and folder under root with a digest of its content: what a command must leave as it was.
func digestTree(t *testing.T, root string) map[string]string {
	t.Helper()
	found := map[string]string{}
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		if d.IsDir() {
			found[rel+"/"] = ""
			return nil
		}
		data, _ := os.ReadFile(path)
		found[rel] = fmt.Sprintf("%x", sha256.Sum256(data))
		return nil
	})
	return found
}

func TestTheScheduleWritesNothing(t *testing.T) {
	t.Parallel()
	p := scheduleProject(t, 3)
	scheduleCell(p, "LOCAL-001", "planned", "Medium", "a")
	scheduleCell(p, "LOCAL-002", "spec-ready", "Medium")
	before := digestTree(t, p.Path(".factory"))
	scheduleOf(t, p, "LOCAL-001", "LOCAL-002", "LOCAL-003", "--limit", "9", "--dry-run")
	scheduleOf(t, p, "1", "--sequential")
	if after := digestTree(t, p.Path(".factory")); fmt.Sprint(after) != fmt.Sprint(before) {
		t.Fatalf("the schedule changed the records:\n%v\n%v", before, after)
	}
	if p.Exists(".factory/intake") {
		t.Fatal("no intake ledger is created")
	}
}

func TestATicketNamedTwiceIsScheduledOnce(t *testing.T) {
	t.Parallel()
	p := scheduleProject(t, 3)
	scheduleCell(p, "LOCAL-001", "planned", "Medium", "a")
	rep := scheduleOf(t, p, "LOCAL-001", "1", "LOCAL-001")
	if !slices.Equal(startedIDs(rep), []string{"LOCAL-001"}) || len(rep.Held) != 0 || fmt.Sprint(rep.WorkflowArgs["tickets"]) != "[LOCAL-001]" {
		t.Fatalf("%+v", rep)
	}
}
