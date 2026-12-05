package supervise

import (
	"os"
	"path/filepath"
	"testing"

	"mach/internal/factory/supervise/executor"
)

// From 0.38.1's tests/test_never_blocked.py SupervisorStopTest: the supervisor's own stop for one execution, for a take-over:
// not parked, no attempt counted, and the slice moves to the engineer so the supervisor does not start it again.

func TestATakenOverExecutionIsNotParkedAndItsSliceMovesToTheEngineer(t *testing.T) {
	w := newWorld(t)
	w.enable(nil)
	w.ticket("2", "SLICE-001", Supervisor, "planned", "build", "Low")
	id := w.pass().Started[0].ExecutionID
	stopped, err := w.factory().StopExecutions(id, true)
	if err != nil || len(stopped) != 1 || stopped[0].ExecutionID != id || !stopped[0].Signalled {
		t.Fatalf("%+v %v", stopped, err)
	}
	if executor.PausedHow(w.p.Dir, id) != executor.TakenOver || !executor.Paused[executor.TakenOver] {
		t.Fatal("its folder does not say a person took it over, or its end is not a pause")
	}
	if owner := w.line.read().Slices["SLICE-001"].Owner; owner != "engineer" {
		t.Fatalf("the slice is still the %s's", owner)
	}
	if w.state().Parked["2"] != nil {
		t.Fatal("parked")
	}
	w.pass()
	if rec := w.state().Executions[id]; rec.How != executor.TakenOver || w.state().Parked["2"] != nil || w.state().Attempts["2"] != nil {
		t.Fatalf("after the next pass: %+v, parked %v, attempts %v", rec, w.state().Parked["2"], w.state().Attempts["2"])
	}
}

// The mark left in the execution's folder says how it ended.
func TestTheTakenOverMarkSaysHowItEnded(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	home, err := executor.Folder(dir, "x0123456789ab")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, executor.TakenOverMark), []byte("now\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if executor.PausedHow(dir, "x0123456789ab") != executor.TakenOver {
		t.Fatal("the mark is not read")
	}
}
