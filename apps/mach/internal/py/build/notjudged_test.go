package build

// What the Python tests listed in tests/native_build_not_judged.txt check by reaching into build.py in-process (a mock that
// kills a save, stops the join or fails a fetch; an exception caught in the test's own process), checked here on the Go
// side instead: the interrupted state is made by build.py itself, with the same mock, and the command that comes after it
// is run by build.py and by Main from that state, and everything is compared (lanes_harness_test.go).

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// killLaneSave is the prep code of NoDeadEndTest: build.py's lane killed after T02's commit, before lane.json is written.
const killLaneSave = `
from unittest import mock
class Killed(BaseException):
    pass
real = build.Lane.save
def dying(lane_self):
    if any(t.get("id") == "T02" and t.get("status") == "done" for t in lane_self.state.get("tasks") or []):
        raise Killed("killed after the commit, before lane.json")
    return real(lane_self)
p.ready_lanes()
p.ok("start", TICKET)
p.open_lanes()
p.build_lane("L1", L1[:1])
p.put(p.lane_work("L1"), L1[1][2])
with mock.patch.object(build.Lane, "save", dying):
    try:
        p.run_build("green", TICKET, "T02")
    except Killed:
        pass
`

func TestWhatComesAfterAnInterruptedStepIsBuildPys(t *testing.T) {
	h := newHarness(t)
	h.prep(`p.sample_project()`)
	h.snapshot("sample")

	t.Run("a lane killed between its commit and its record", func(t *testing.T) {
		h.t = t
		h.restore("sample")
		h.prep(killLaneSave)
		h.snapshot("lane-killed")
		expect(t, h.parity("lane-killed", []string{"green", testTicket, "T02"}), 0, `"recovered": true`)
		h.parity("lane-killed", []string{"lanes-open", testTicket, "--holder", testHolder})
		h.parity("lane-killed", []string{"next", testTicket, "--lane", "L1"})
	})

	t.Run("a build one task at a time killed between its commit and its record", func(t *testing.T) {
		h.t = t
		h.restore("sample")
		h.prep(`
from unittest import mock
class Killed(BaseException):
    pass
p.ready(plan=PLAN)
p.ok("start", TICKET)
p.put(p.work, {"tests/test_invite.py": RED_TEST})
p.ok("red", TICKET, "T01")
p.put(p.work, {"app/invite.py": IMPL})
real = build.Cell.save
def dying(cell_self):
    if any(t.get("id") == "T02" and t.get("status") == "done" for t in cell_self.state.get("tasks") or []):
        raise Killed("killed")
    return real(cell_self)
with mock.patch.object(build.Cell, "save", dying):
    try:
        p.run_build("green", TICKET, "T02")
    except Killed:
        pass
`)
		h.snapshot("cell-killed")
		h.parity("cell-killed", []string{"next", testTicket})
		h.parity("cell-killed", []string{"green", testTicket, "T02"})
	})

	t.Run("a join stopped before the branch moved, and one that never finished", func(t *testing.T) {
		h.t = t
		h.restore("sample")
		h.prep(`p.ready_lanes()
p.ok("start", TICKET)
p.open_lanes()
p.build_lane("L1", L1)
p.build_lane("L2", L2)`)
		h.snapshot("built")
		h.prep(`
from unittest import mock
with mock.patch.object(landing(), "fast_forward", side_effect=landing().LandingError("stopped", code="branch-not-moved")):
    p.run_build("join", TICKET)
`)
		h.snapshot("join-refused")
		expect(t, h.parity("join-refused", []string{"join", testTicket}, "seconds", "join_seconds", "landing_seconds"), 0, `"status": "JOINED"`)
		h.restore("built")
		h.prep(`
from unittest import mock
with mock.patch.object(landing(), "join_lanes", side_effect=RuntimeError("the process was stopped")):
    try:
        p.run_build("join", TICKET)
    except RuntimeError:
        pass
`)
		h.snapshot("join-stopped")
		expect(t, h.parity("join-stopped", []string{"join", testTicket}, "seconds", "join_seconds", "landing_seconds", "pid"), 0, `"status": "JOINED"`)
	})
}

// TestAnArgumentAStepDoesNotTakeIsRefusedAsPythonsArgparse: AlreadyDoneTest.test_not_available_to_other_steps catches
// argparse's SystemExit in its own process; here the exit code and the error line are compared with build.py's.
func TestAnArgumentAStepDoesNotTakeIsRefusedAsPythonsArgparse(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not here")
	}
	project := cellFixture(t, 0)
	script := filepath.Join(repoRootDir(), "skills", "build", "scripts", "build.py")
	for _, argv := range [][]string{{"red", "T-1", "T01", "--already-done", "x"}, {"done", "T-1", "T05", "--already-done", "x"}} {
		full := append([]string{"--project", project}, argv...)
		cmd := exec.Command("python3", append([]string{"-B", script}, full...)...)
		out, _ := cmd.CombinedOutput()
		var code int
		_, stderr := capture(func() { code = Main(full) })
		if code != 2 || cmd.ProcessState.ExitCode() != 2 {
			t.Fatalf("%v: Go %d, Python %d", argv, code, cmd.ProcessState.ExitCode())
		}
		lastLine := func(s string) string {
			lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
			return lines[len(lines)-1]
		}
		if lastLine(stderr) != lastLine(string(out)) {
			t.Errorf("%v:\nGo:     %s\nPython: %s", argv, lastLine(stderr), lastLine(string(out)))
		}
	}
}

// TestLanesOpenCountsPlacesInsideTheBuildersLock: NoDeadEndTest.test_counting_places_and_recording_the_grant_are_one_step
// watches build.others_using in its own process. Here another process holds the project's builders' lock: lanes-open
// must wait for it before it counts the places and records its grant, and then answer as build.py does.
func TestLanesOpenCountsPlacesInsideTheBuildersLock(t *testing.T) {
	if _, err := exec.LookPath("perl"); err != nil {
		t.Skip("perl is not here to hold the lock")
	}
	h := newHarness(t)
	h.prep(`p.sample_project()
p.ready_lanes()
p.ok("start", TICKET)`)
	h.snapshot("started")
	lock := filepath.Join(h.project, ".factory", "worktrees", ".builders.lock")
	holder := exec.Command("perl", "-e", `use Fcntl ":flock"; open(my $f, ">>", $ARGV[0]) or die; flock($f, LOCK_EX) or die; print "held\n"; $| = 1; sleep 2;`, lock)
	out, err := holder.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := holder.Start(); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 5)
	if _, err := out.Read(buf); err != nil || string(buf) != "held\n" {
		t.Fatalf("the lock was not taken: %v %q", err, buf)
	}
	started := time.Now()
	code, stdout, _ := h.goMain([]string{"--project", h.project, "lanes-open", testTicket, "--holder", testHolder})
	waited := time.Since(started)
	_ = holder.Wait()
	if code != 0 || !strings.Contains(stdout, `"status": "OPEN"`) || waited < 1500*time.Millisecond {
		t.Fatalf("lanes-open: %d after %v\n%s", code, waited, stdout)
	}
	expect(t, h.parity("started", []string{"lanes-open", testTicket, "--holder", testHolder}), 0, `"status": "OPEN"`)
}
