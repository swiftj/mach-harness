package build

import (
	"mach/internal/testkit"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mach/internal/station/build/lanework"
	"mach/internal/station/build/report"
	"mach/internal/work"
)

const laneHolder = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

// A ticket 0.38.1 left with its lanes open (L1 done, L2 at T04) is carried on to built: the lane's last step, the
// join, the task after the lanes, and the finish.
func TestFixtureLanesOpenIsCarriedOnToBuilt(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	f := newFixture(t, "lanes-open")
	f.refused("lanes-open", "build", "next", ticket)
	var next lanework.LaneNextAnswer
	f.Mach("build", "next", ticket, "--lane", "L2", "--holder", laneHolder).OK().Into(&next)
	if next.Task != "T04" {
		t.Fatalf("next --lane answered %+v", next)
	}
	lane := filepath.Join(f.build().Root(), "lanes", "L2", "repo", "app", "release.py")
	if err := os.WriteFile(lane, []byte("def release():\n    return 'released'\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var green StepAnswer
	f.Mach("build", "green", ticket, "T04", "--holder", laneHolder).OK().Into(&green)
	if green.Status != "DONE" || !strings.Contains(green.Next, "Lane L2 is done") {
		t.Fatalf("green in the lane answered %+v", green)
	}
	var lanes any
	f.Mach("build", "lanes", ticket).OK().Into(&lanes)
	var joined lanework.JoinAnswer
	f.Mach("build", "join", ticket).OK().Into(&joined)
	if joined.Status != "JOINED" {
		t.Fatalf("join answered %+v", joined)
	}
	f.Mach("build", "next", ticket).OK().Into(&next)
	f.put(map[string]string{"README.md": readme})
	f.Mach("build", "done", ticket, "T05").OK()
	f.Mach("build", "finish", ticket).OK()
	r, _, err := report.Read(f.build().Root())
	if err != nil || r.Status != "BUILT" || len(r.Lanes) == 0 {
		t.Fatalf("the report: %v %v", r, err)
	}
	if f.cell().Stage != work.Built {
		t.Fatal("not built")
	}
}

// The commands whose work is another part's go through the same wiring.
func TestTheThinCommandsAnswer(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "building")
	var status StatusAnswer
	f.Mach("build", "status", ticket).OK().Into(&status)
	if status.Done != 2 || status.Tasks != 5 || work.Val(status.Next) != "T03" || status.Stage != work.Building {
		t.Fatalf("status answered %+v", status)
	}
	f.Mach("build", "try", ticket).OK()
	f.Mach("build", "lint", ticket).OK()
	var update struct {
		Status string `json:"status"`
	}
	f.Mach("build", "update", ticket).OK().Into(&update)
	if update.Status != "UP_TO_DATE" {
		t.Fatalf("update answered %+v", update)
	}
	f.refused("no-main-conflict", "build", "resolve-main", ticket)
	f.Mach("build", "lanes", ticket).OK()
	f.Mach("build", "lanes-open", ticket, "--holder", laneHolder).OK()
	f.refused("no-lanes", "build", "hand-back", ticket, "--lane", "L1", "--reason", "x")
	f.put(map[string]string{"tests/test_scenarios.py": "import os\n"})
	f.Mach("build", "remove", ticket, "T03", "tests/test_scenarios.py").OK()
	if isFile(f.work + "/tests/test_scenarios.py") {
		t.Fatal("remove left the file")
	}
	if f.Mach("build", "resolve-main", ticket, "--done", "--abort").Code != 2 {
		t.Fatal("two resolve-main modes at once")
	}
	if f.Mach("build", "lanes-open", ticket).Code != 2 {
		t.Fatal("lanes-open without a holder")
	}
}

// A refused finish other than not-finished is recorded by the wiring, as any refusal.
func TestAFinishRefusedForItsStageIsLogged(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "built")
	f.refused("wrong-stage", "build", "finish", ticket)
	if g := f.gate("build.finish"); g["outcome"] != "refuse" || g["reason_code"] != "wrong-stage" {
		t.Fatalf("the gate %v", g)
	}
}
