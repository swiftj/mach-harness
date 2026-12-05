package supervise

import (
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"

	"mach/internal/factory/supervise/executor"
	"mach/internal/factory/supervise/policy"
	"mach/internal/refusal"
)

// leaseAt is one supervisor's lease on path, on a machine where every process is alive, as two supervisors started on
// the same machine see each other.
func leaseAt(path string) *Lease {
	f := &Factory{Sys: System{Exec: executor.Machine{Alive: func(int) bool { return true }}, Policy: policy.Machine{Host: func() string { return "here" }}}}
	l := &Lease{f: f, Path: path, Instance: newInstance()}
	f.Lease = l
	return l
}

// Several supervisors starting at the same moment: exactly one takes the lease, every time; the others are refused as
// a supervisor already running.
func TestSupervisorsStartingTogetherLeaveExactlyOneOwner(t *testing.T) {
	t.Parallel()
	const tries, together = 200, 6
	for try := range tries {
		path := filepath.Join(t.TempDir(), "supervisor.json")
		leases := make([]*Lease, together)
		for i := range leases {
			leases[i] = leaseAt(path)
		}
		var won atomic.Int32
		var wg sync.WaitGroup
		start := make(chan struct{})
		for _, l := range leases {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				_, err := l.Acquire(LeaseSeconds)
				switch {
				case err == nil:
					won.Add(1)
				case !refusal.Is(err, "supervisor-running"):
					t.Errorf("try %d: %v", try, err)
				}
			}()
		}
		close(start)
		wg.Wait()
		if n := won.Load(); n != 1 {
			t.Fatalf("try %d: %d supervisors own the project", try, n)
		}
	}
}

// A supervisor giving the lease up never removes another's: the lease is read and removed under the same lock a new
// owner takes it under.
func TestReleaseNeverRemovesANewerOwnersLease(t *testing.T) {
	t.Parallel()
	for try := range 200 {
		path := filepath.Join(t.TempDir(), "supervisor.json")
		old, next := leaseAt(path), leaseAt(path)
		if _, err := old.Acquire(LeaseSeconds); err != nil {
			t.Fatal(err)
		}
		// The old owner's lease has expired, so the next takes it over while the old one gives it up.
		r := old.Read()
		r.ExpiresAt = "2020-01-01T00:00:00Z"
		if err := policy.WritePrivate(path, r); err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		wg.Add(2)
		go func() { defer wg.Done(); old.Release() }()
		var took error
		go func() { defer wg.Done(); _, took = next.Acquire(LeaseSeconds) }()
		wg.Wait()
		if took != nil {
			t.Fatalf("try %d: %v", try, took)
		}
		if !next.Owned() {
			t.Fatalf("try %d: the new owner's lease was removed", try)
		}
	}
}
