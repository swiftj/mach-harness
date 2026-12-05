package build

import (
	"mach/internal/testkit"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"mach/internal/station/build/core"
	"mach/internal/station/build/lanework"
	"mach/internal/station/build/report"
	"mach/internal/work"
)

// laneRecordOf is a lane's lane.json.
func (f *fixture) laneRecordOf(lane string) *core.Record {
	f.T.Helper()
	rec, err := core.ReadRecord(filepath.Join(f.build().Root(), "lanes", lane, "lane.json"))
	if err != nil {
		f.T.Fatal(err)
	}
	return rec
}

// greenT04InLaneL2 is lane L2's last step, as its builder does it.
func (f *fixture) greenT04InLaneL2() {
	f.T.Helper()
	if err := os.WriteFile(filepath.Join(f.build().Root(), "lanes", "L2", "repo", "app", "release.py"), []byte("def release():\n    return 'released'\n"), 0o644); err != nil {
		f.T.Fatal(err)
	}
	f.Mach("build", "green", ticket, "T04", "--holder", laneHolder).OK()
}

// finishAfterTheLanes does T05 on the ticket's branch and finishes; the report's tests command.
func (f *fixture) finishAfterTheLanes() *report.Report {
	f.T.Helper()
	f.put(map[string]string{"README.md": readme})
	f.Mach("build", "done", ticket, "T05").OK()
	f.Mach("build", "finish", ticket).OK()
	r, _, err := report.Read(f.build().Root())
	if err != nil || r == nil {
		f.T.Fatalf("the report: %v", err)
	}
	return r
}

func (f *fixture) during(kind string) []string {
	var out []string
	for _, d := range f.commandDeviations(kind) {
		s, _ := d["during"].(string)
		out = append(out, s)
	}
	return out
}

// 0.38.1's tests/test_build_lanes.py SetCommandsInLanesTest: with lanes open, set-commands writes no lane's state; each lane
// takes the new command from its next step, a step done before keeps its record, and the join and the finish run it.
// After the join it runs the whole suite on the ticket's branch at once.
func TestTheTestCommandSetWhileTheLanesAreOpenOrJoined(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	t.Run("lanes open", func(t *testing.T) {
		t.Parallel()
		f := newFixture(t, "lanes-open") // L1 done; L2 has T03 done and T04 open
		before := map[string]string{}
		for _, lane := range []string{"L1", "L2"} {
			before[lane] = f.Read(filepath.Join(".factory", "worktrees", ticket, "lanes", lane, "lane.json"))
		}
		var a CommandsAnswer
		f.Mach("build", "set-commands", ticket, "--test-cmd", newCmd, "--reason", "the project names its test files test_*.py").OK().Into(&a)
		if a.Suite == nil || !strings.Contains(a.Suite.NotRun, "lanes are open") || !strings.Contains(a.Next, "--lane <L>") {
			t.Fatalf("set-commands with the lanes open: %+v", a)
		}
		for lane, was := range before {
			if f.Read(filepath.Join(".factory", "worktrees", ticket, "lanes", lane, "lane.json")) != was {
				t.Errorf("lane %s's state file was written by someone other than its lane", lane)
			}
		}
		if got := f.during("test-command-set"); !slices.Equal(got, []string{"lanes open"}) {
			t.Errorf("during: %v", got)
		}
		f.greenT04InLaneL2()
		l2 := f.laneRecordOf("L2")
		if work.Val(l2.TestCmd) != newCmd || work.Val(l2.Task("T04").TestRun.Command) != newCmd {
			t.Errorf("L2's next step took the new command: %v %+v", work.Val(l2.TestCmd), l2.Task("T04").TestRun)
		}
		if l2.Task("T03").TestRun.Scope != "new tests only" {
			t.Errorf("T03 ran before the change and keeps its record: %+v", l2.Task("T03").TestRun)
		}
		var joined lanework.JoinAnswer
		f.Mach("build", "join", ticket).OK().Into(&joined)
		if joined.Status != "JOINED" || joined.Suite == nil || joined.Suite.Command != newCmd {
			t.Fatalf("join: %+v", joined)
		}
		r := f.finishAfterTheLanes()
		var kinds []string
		for _, d := range r.Deviations {
			kinds = append(kinds, d.Type)
		}
		if r.Tests.Command != newCmd || !slices.Contains(kinds, "test-command-set") {
			t.Errorf("the report: %s %v", r.Tests.Command, kinds)
		}
	})
	t.Run("after the join", func(t *testing.T) {
		t.Parallel()
		f := newFixture(t, "lanes-open")
		f.greenT04InLaneL2()
		f.Mach("build", "join", ticket).OK()
		var a CommandsAnswer
		f.Mach("build", "set-commands", ticket, "--test-cmd", newCmd, "--reason", "the joined suite should name test files").OK().Into(&a)
		if a.Suite == nil || a.Suite.Passed == nil || !*a.Suite.Passed || f.build().Record.Suite != "green" {
			t.Fatalf("set-commands after the join: %+v", a)
		}
		if got := f.during("test-command-set"); !slices.Equal(got, []string{"lanes joined"}) {
			t.Errorf("during: %v", got)
		}
		if r := f.finishAfterTheLanes(); r.Tests.Command != newCmd {
			t.Errorf("the report's command: %s", r.Tests.Command)
		}
	})
}
