package report

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"mach/internal/station/build/core"
	"mach/internal/station/build/suite"
	"mach/internal/store"
	"mach/internal/testkit"
)

const ticketID = "LOCAL-001"

func open(t *testing.T, p *testkit.Project) *core.Build {
	t.Helper()
	b, err := core.OpenIn(context.Background(), p.Dir, ticketID, core.Options{Now: p.Now})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func commitIn(t *testing.T, p *testkit.Project, dir string, files map[string]string, message string) string {
	t.Helper()
	for name, text := range files {
		full := filepath.Join(dir, name)
		_ = os.MkdirAll(filepath.Dir(full), 0o755)
		if err := os.WriteFile(full, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	p.GitIn(dir, "add", "-A")
	p.GitIn(dir, "commit", "-q", "-m", message)
	return p.GitIn(dir, "rev-parse", "HEAD")
}

// own_changes: with no merge of main, baseline..HEAD; once main is merged in, only the branch's own commits' files,
// compared with the main commit it was brought up to date with.
func TestOwnChangesLeaveOutWhatMainBrought(t *testing.T) {
	t.Parallel()
	p := testkit.Fixture(t, "building")
	b := open(t, p)
	work := b.Work()
	c := OwnChanges(b)
	if c.Base != b.Record.Baseline || c.Paths != nil || c.Note != "" {
		t.Fatalf("%+v", c)
	}
	if got := DiffArgs(c); !slices.Equal(got, []string{c.Base + "..HEAD"}) {
		t.Errorf("%v", got)
	}
	mainCommit := commitIn(t, p, p.Dir, map[string]string{"other/ticket.py": "x = 1\n"}, "another ticket's work")
	p.GitIn(work, "merge", "-q", "--no-edit", "main")
	commitIn(t, p, work, map[string]string{"tests/test_scenarios.py": "y = 2\n"}, "T03")
	c = OwnChanges(b)
	if c.Base != mainCommit {
		t.Errorf("base %s, want %s", c.Base, mainCommit)
	}
	if !slices.Equal(c.Paths, []string{"app/invite.py", "tests/test_invite.py", "tests/test_scenarios.py"}) {
		t.Errorf("paths %v", c.Paths)
	}
	contains(t, c.Note, "Main was merged into the branch during the build", mainCommit[:10])
	if got := DiffArgs(c); got[1] != "--" || len(got) != 5 {
		t.Errorf("%v", got)
	}
	if got := DiffArgs(Changes{Base: "abc", Paths: []string{}}); !slices.Equal(got, []string{"abc..abc"}) {
		t.Errorf("%v", got)
	}
	// A newer main the records name (the upstream's commit brought in) is the base when the branch holds it.
	newer := commitIn(t, p, p.Dir, map[string]string{"other/more.py": "z = 3\n"}, "more of main")
	p.GitIn(work, "merge", "-q", "--no-edit", newer)
	p.GitIn(p.Dir, "reset", "-q", "--hard", mainCommit)
	b.Record.MainMerges = append(b.Record.MainMerges, core.MainMerge{When: "update", MainCommit: &newer})
	if c = OwnChanges(b); c.Base != newer || slices.Contains(c.Paths, "other/more.py") {
		t.Errorf("%+v", c)
	}
}

func TestUIFindings(t *testing.T) {
	t.Parallel()
	p := testkit.Fixture(t, "building")
	b := open(t, p)
	commitIn(t, p, b.Work(), map[string]string{
		"web/App.tsx":  "<div style={{color: 'red'}}>x</div>\nconst c = '#ff0000';\nconst e = '&#123;';\nconst ok = theme.red;\n",
		"web/app.py":   "COLOR = '#fff'\n",
		"web/page.vue": "<p class=\"x\">#abc</p>\n",
	}, "ui")
	got := UIFindings(b, OwnChanges(b))
	want := []string{"web/App.tsx: inline style: <div style={{color: 'red'}}>x</div>", "web/App.tsx: hard-coded color: const c = '#ff0000';",
		"web/page.vue: hard-coded color: <p class=\"x\">#abc</p>"}
	if !slices.Equal(got, want) {
		t.Errorf("%q", got)
	}
}

// reusable_suite_run: the last step's whole-suite run on exactly the code committed now is reused; anything else runs
// the suite again.
func TestReusableSuiteRun(t *testing.T) {
	t.Parallel()
	p := testkit.Fixture(t, "built")
	b := open(t, p)
	run := ReusableSuiteRun(b)
	if run == nil || run.ReusedFrom != "T05" || !run.Passed || run.Scope != suite.ScopeWhole || run.Command != *b.Record.TestCmd {
		t.Fatalf("%+v", run)
	}
	contains(t, run.Note, "when T05 was completed")
	other := "python3 -m unittest -v"
	b.Record.TestCmd = &other
	if ReusableSuiteRun(b) != nil {
		t.Error("a run under another test command was reused")
	}
	b = open(t, p)
	b.Record.Tasks[len(b.Record.Tasks)-1].RanOn = "0000000"
	if ReusableSuiteRun(b) != nil {
		t.Error("a run on another tree (a lane's) was reused")
	}
	b = open(t, p)
	commitIn(t, p, b.Work(), map[string]string{"x.txt": "x"}, "after")
	if ReusableSuiteRun(b) != nil {
		t.Error("a run on an older commit was reused")
	}
	// After a join, the join's own run on the landed tip is reused.
	head := b.Head()
	b.Record.Lanes = &core.Lanes{State: "joined", Join: core.Raw(map[string]any{"finished_at": "x",
		"suite": map[string]any{"passed": true, "command": *b.Record.TestCmd, "ran_on": head, "seconds": 2.5}})}
	if run := ReusableSuiteRun(b); run == nil || run.ReusedFrom != "join" || *run.ReusedRunSeconds != 2.5 {
		t.Errorf("%+v", run)
	}
}

// timing: each step, the totals and the counts as the runs recorded them; the same shape 0.38.1 wrote.
func TestTimingOfABuild(t *testing.T) {
	t.Parallel()
	p := testkit.Fixture(t, "built")
	b := open(t, p)
	was, _, err := Read(b.Root())
	if err != nil {
		t.Fatal(err)
	}
	final := *ReusableSuiteRun(b)
	tm := TimingOf(b, final, nil)
	if len(tm.Steps) != 5 || tm.Steps[0].Task != "T01" || *tm.Steps[0].Tests != suite.ScopeNew || tm.Steps[4].SinceStep == nil {
		t.Fatalf("%+v", tm.Steps)
	}
	if tm.TestRuns != was.Timing.TestRuns || tm.WholeSuiteRuns != was.Timing.WholeSuiteRuns || tm.NewTestsOnlyRuns != was.Timing.NewTestsOnlyRuns ||
		tm.FocusedRuns != was.Timing.FocusedRuns || tm.SuiteMode != was.Timing.SuiteMode || *tm.FinalReusedFrom != "T05" || tm.FinalSeconds != nil {
		t.Errorf("%+v\nwas %+v", tm, was.Timing)
	}
	if tm.Note != TimingNote || tm.StartedAt == nil || tm.ElapsedSeconds == nil || string(tm.NewTestsRunAlone) == "" || tm.Lanes != nil {
		t.Errorf("%+v", tm)
	}
	// With lanes joined, a lane's step is timed from when its lane was handed out, the rest from the join on.
	b.Record.Tasks[2].Lane, b.Record.Tasks[3].Lane = "L1", "L1"
	b.Record.Lanes = &core.Lanes{State: "joined", Lanes: []core.LaneEntry{{Lane: "L1", Rest: store.Rest{}}},
		Join: core.Raw(map[string]any{"finished_at": b.Record.Tasks[3].At, "suite": map[string]any{"passed": true, "seconds": 1.0}})}
	b.Record.Lanes.Lanes[0].Rest["handed_at"] = core.Raw(b.Record.Tasks[1].At)
	lanes := core.Raw(map[string]any{"wall_seconds": 1})
	tm = TimingOf(b, final, lanes)
	if tm.Steps[2].Lane != "L1" || tm.Steps[4].Lane != "" || string(tm.Lanes) != string(lanes) {
		t.Errorf("%+v", tm.Steps)
	}
	if tm.TestRuns != was.Timing.TestRuns+1 {
		t.Errorf("the joined suite run is counted: %d", tm.TestRuns)
	}
}

func TestADRsReport(t *testing.T) {
	t.Parallel()
	b := open(t, testkit.Fixture(t, "built"))
	a := ADRsReport(b)
	if len(a.InForce) != 0 || a.Exceptions == nil || a.AcceptedOnBranch == nil {
		t.Errorf("%+v", a)
	}
	b.Info.ADRs.Applied = []string{"ADR-0000"}
	if a = ADRsReport(b); len(a.InForce) != 1 || a.InForce[0].ID != "ADR-0000" || *a.InForce[0].Origin != "main" || a.InForce[0].Digest == "" {
		t.Errorf("%+v", a)
	}
}

func TestTestsOfASuiteRun(t *testing.T) {
	t.Parallel()
	limit := 300
	got, err := TestsOf(&suite.Run{Command: "x", ExitCode: 1, Seconds: 2, OutputTail: "tail", Output: "all", LimitSeconds: limit, Scope: suite.ScopeWhole})
	if err != nil || got.Command != "x" || got.Scope != suite.ScopeWhole || got.Rest["output_tail"] != nil || string(got.Rest["limit_seconds"]) != "300" {
		t.Errorf("%+v %v", got, err)
	}
	lint := Check{Command: &got.Command, Status: "fail", OutputTail: "x"}
	if lint.Reported().OutputTail != "" || lint.OutputTail == "" {
		t.Error("Reported")
	}
}

func contains(t *testing.T, text string, parts ...string) {
	t.Helper()
	for _, part := range parts {
		if !strings.Contains(text, part) {
			t.Errorf("%q is not in:\n%s", part, text)
		}
	}
}
