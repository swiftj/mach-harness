//go:build unix

package proc

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// waitFor reports whether the file appears within the time given.
func waitFor(path string, within time.Duration) bool {
	for end := time.Now().Add(within); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if _, err := os.Stat(path); err == nil {
			return true
		}
	}
	return false
}

// trapper writes a file when it is asked to end, then ends. "sleep & wait" so the shell runs its trap at once.
func trapper(mark string) []string {
	return []string{"sh", "-c", "trap 'echo asked > " + mark + "; exit 0' TERM; sleep 30 & wait; sleep 30 & wait"}
}

// With a grace period the program is asked to end first, and may tidy up; without one it is killed and cannot.
func TestAGracePeriodAsksBeforeKilling(t *testing.T) {
	t.Parallel()
	for _, grace := range []time.Duration{0, 5 * time.Second} {
		mark := filepath.Join(t.TempDir(), "asked")
		began := time.Now()
		res, err := Run(context.Background(), Cmd{Argv: trapper(mark), Timeout: 300 * time.Millisecond, Grace: grace})
		if err != nil || !res.TimedOut || res.Code != 124 {
			t.Fatal(grace, res, err)
		}
		if time.Since(began) > 4*time.Second {
			t.Fatalf("grace %v: the run was not cut short once the program ended", grace)
		}
		if _, err := os.Stat(mark); (err == nil) != (grace > 0) {
			t.Fatalf("grace %v: the program wrote its mark: %v", grace, err == nil)
		}
	}
}

// The context ending stops the program the same way, and Run says the context ended.
func TestAnEndedContextAsksTooWithAGracePeriod(t *testing.T) {
	t.Parallel()
	mark := filepath.Join(t.TempDir(), "asked")
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(300*time.Millisecond, cancel)
	res, err := Run(ctx, Cmd{Argv: trapper(mark), Grace: 5 * time.Second})
	if err != context.Canceled || res.Code != 143 {
		t.Fatal(res, err)
	}
	if _, err := os.Stat(mark); err != nil {
		t.Fatal("the program was not asked to end")
	}
}

// A program that ignores being asked is killed when the grace has passed.
func TestAProgramThatIgnoresBeingAskedIsKilled(t *testing.T) {
	t.Parallel()
	began := time.Now()
	res, err := Run(context.Background(), Cmd{Argv: []string{"sh", "-c", "trap '' TERM; sleep 30 & wait; sleep 30 & wait"},
		Timeout: 200 * time.Millisecond, Grace: 500 * time.Millisecond})
	if err != nil || !res.TimedOut {
		t.Fatal(res, err)
	}
	if took := time.Since(began); took < 700*time.Millisecond || took > 5*time.Second {
		t.Fatalf("took %v", took)
	}
}

// With EndGroup, what the program left running in the background ends when it exits; without, it lives on.
func TestEndGroupEndsWhatTheLeaderLeft(t *testing.T) {
	t.Parallel()
	for _, end := range []bool{true, false} {
		mark := filepath.Join(t.TempDir(), "still-alive")
		res, err := Run(context.Background(), Cmd{Argv: []string{"sh", "-c", "(sleep 1; touch " + mark + ") & exit 0"},
			EndGroup: end, Grace: 3 * time.Second})
		if err != nil || res.Code != 0 {
			t.Fatal(res, err)
		}
		if waitFor(mark, 2*time.Second) == end {
			t.Fatalf("EndGroup %v: the leader's background child lived on: %v", end, !end)
		}
		// Not the grace, nor the wait for the pipes: the group was asked and ended. (Under load the sleep may be forked
		// just after the group was asked, and end on its own a second later.)
		if end && res.Took > 2*time.Second {
			t.Fatalf("Run waited %v for a child that was ended", res.Took)
		}
	}
}

// A file given as standard output is the program's own: written directly, kept open for what it leaves behind, and
// not captured.
func TestAFileIsHandedToTheProgram(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	log, err := os.Create(filepath.Join(dir, "app.log"))
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	began := time.Now()
	res, err := Run(context.Background(), Cmd{Argv: []string{"sh", "-c", "echo now; (sleep 1; echo later) & exit 0"}, Stdout: log, Stderr: log})
	if err != nil || res.Stdout != "" {
		t.Fatal(res, err)
	}
	if time.Since(began) > 900*time.Millisecond {
		t.Fatal("Run waited for the background child, which holds no pipe of Run's")
	}
	time.Sleep(1500 * time.Millisecond)
	data, _ := os.ReadFile(log.Name())
	if string(data) != "now\nlater\n" {
		t.Fatalf("%q", data)
	}
	StopGroup(res.Pid, 0) // quiet when nothing is left
}

// StopGroup ends a group whose leader has gone, asking first.
func TestStopGroupEndsAGroupLeftBehind(t *testing.T) {
	t.Parallel()
	mark := filepath.Join(t.TempDir(), "asked")
	res, err := Run(context.Background(), Cmd{Argv: []string{"sh", "-c", "sh -c \"trap 'echo asked > " + mark + "; exit 0' TERM; sleep 30 & wait\" >/dev/null 2>&1 & exit 0"}})
	if err != nil || res.Pid == 0 {
		t.Fatal(res, err)
	}
	time.Sleep(200 * time.Millisecond) // the child sets its trap
	if !groupAlive(res.Pid) {
		t.Fatal("the group is already gone")
	}
	StopGroup(res.Pid, 5*time.Second)
	if !waitFor(mark, 2*time.Second) {
		t.Fatal("the child was not asked to end")
	}
	for end := time.Now().Add(3 * time.Second); groupAlive(res.Pid); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the group lived on")
		}
	}
}
