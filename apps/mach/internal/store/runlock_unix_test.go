//go:build unix

package store

import (
	"path/filepath"
	"testing"
	"time"
)

// Many runs share the lock; one that asks to run alone waits for them all and keeps a new one waiting.
func TestRunsShareTheLockAndOneRunsAlone(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "local", "suite.lock")
	first, err := RunLock(path, false)
	if err != nil {
		t.Fatal(err)
	}
	second, err := RunLock(path, false) // a second run shares it at once
	if err != nil {
		t.Fatal(err)
	}
	alone := make(chan func())
	go func() {
		unlock, _ := RunLock(path, true)
		alone <- unlock
	}()
	select {
	case <-alone:
		t.Fatal("a run had the machine to itself while two others were running")
	case <-time.After(150 * time.Millisecond):
	}
	first()
	second()
	unlock := <-alone
	shared := make(chan func())
	go func() {
		u, _ := RunLock(path, false)
		shared <- u
	}()
	select {
	case <-shared:
		t.Fatal("another run started while one had the machine to itself")
	case <-time.After(150 * time.Millisecond):
	}
	unlock()
	(<-shared)()
}
