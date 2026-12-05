package build

import (
	"mach/internal/testkit"
	"strings"
	"testing"

	"mach/internal/station/build/report"
	"mach/internal/work"
)

// A ticket 0.38.1 planned is carried on to built by this station's commands: start, then each task's step, then finish.
func TestFixturePlannedIsBuiltByTheseCommands(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	f := newFixture(t, "planned")
	var started StartAnswer
	f.Mach("build", "start", ticket).OK().Into(&started)
	if started.Status != "STARTED" || started.Tasks != 5 || started.Next != "T01 [test]" {
		t.Fatalf("start answered %+v", started)
	}
	if f.cell().Stage != work.Building {
		t.Fatalf("stage is %s after the start", f.cell().Stage)
	}
	rec := f.build().Record
	if rec.Suite != "green" || rec.Baseline == "" || len(rec.Tasks) != 5 || rec.TestCmd == nil {
		t.Fatalf("build.json after the start: suite %q, baseline %q, %d tasks", rec.Suite, rec.Baseline, len(rec.Tasks))
	}
	if f.gate("build.start")["outcome"] != "pass" {
		t.Fatalf("no build.start gate: %v", f.gate("build.start"))
	}
	carryFromBuilding(t, f, true)
}

// A ticket 0.38.1 left building (T01 and T02 done) is carried on by these commands to built.
func TestFixtureBuildingIsCarriedOnToBuilt(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	f := newFixture(t, "building")
	carryFromBuilding(t, f, false)
}

// carryFromBuilding does T01 and T02 (when asked), T03 to T05, and the finish.
func carryFromBuilding(t *testing.T, f *fixture, first bool) {
	t.Helper()
	var next NextAnswer
	if first {
		f.Mach("build", "next", ticket).OK().Into(&next)
		if next.Task != "T01" || next.CompleteWith != "red" || next.Spec == nil {
			t.Fatalf("next answered %+v", next)
		}
		f.put(map[string]string{"tests/test_invite.py": redTest})
		var red StepAnswer
		f.Mach("build", "red", ticket, "T01").OK().Into(&red)
		if red.Status != "DONE" || red.Suite != "red" || red.Commit == nil {
			t.Fatalf("red answered %+v", red)
		}
		f.put(map[string]string{"app/invite.py": impl})
		var green StepAnswer
		f.Mach("build", "green", ticket, "T02").OK().Into(&green)
		if green.Suite != "green" || green.Next != "T03 [test]" {
			t.Fatalf("green answered %+v", green)
		}
	}
	f.Mach("build", "next", ticket).OK().Into(&next)
	if next.Task != "T03" {
		t.Fatalf("next answered %+v", next)
	}
	f.put(map[string]string{"tests/test_scenarios.py": scenarioTest})
	f.Mach("build", "red", ticket, "T03").OK()
	f.put(map[string]string{"app/invite.py": f.ReadIn("app/invite.py") + "\n\ndef release():\n    return 'released'\n"})
	f.Mach("build", "green", ticket, "T04").OK()
	f.put(map[string]string{"README.md": readme})
	var done StepAnswer
	f.Mach("build", "done", ticket, "T05").OK().Into(&done)
	if !strings.Contains(done.Next, "finish") {
		t.Fatalf("done answered %+v", done)
	}
	var built BuiltAnswer
	f.Mach("build", "finish", ticket).OK().Into(&built)
	if built.Status != "BUILT" || built.Tasks != 5 {
		t.Fatalf("finish answered %+v", built)
	}
	if f.cell().Stage != work.Built {
		t.Fatalf("stage is %s after the finish", f.cell().Stage)
	}
	r, found, err := report.Read(f.build().Root())
	if err != nil || !found {
		t.Fatalf("no build report: %v", err)
	}
	if r.Status != "BUILT" || len(r.Tasks) != 5 || r.Head != strings.TrimSpace(f.GitIn(f.work, "rev-parse", "HEAD")) || !r.Tests.Passed {
		t.Fatalf("the report: %+v", r)
	}
	if len(f.events("build.task_completed")) < 3 {
		t.Fatalf("task_completed events: %v", f.events("build.task_completed"))
	}
}
