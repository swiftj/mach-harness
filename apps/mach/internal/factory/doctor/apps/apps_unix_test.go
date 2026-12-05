//go:build !windows

package apps

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"syscall"
	"testing"
	"time"
)

func TestTheLockProbeSeesAHeldLockAndNeverCreatesOne(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "lock")
	if lockHeld(path) {
		t.Fatal("a missing lock is held")
	}
	if _, err := os.Stat(path); err == nil {
		t.Fatal("the probe created the lock file")
	}
	write(t, path, "")
	if lockHeld(path) {
		t.Fatal("a lock nobody holds is held")
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	if !lockHeld(path) {
		t.Fatal("a held lock is not seen")
	}
	// Let go by name, not by closing: a program another test starts at this moment holds a copy of the open file until
	// it has started, and closing ours would leave the lock with that copy.
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_UN); err != nil {
		t.Fatal(err)
	}
	f.Close()
	if lockHeld(path) {
		t.Fatal("a lock let go is still held")
	}
}

func TestTheLockHolderIsFound(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("lsof"); err != nil && !isFile("/usr/sbin/lsof") {
		if _, err := os.Stat("/proc"); err != nil {
			t.Skip("this computer has neither lsof nor /proc")
		}
	}
	path := filepath.Join(t.TempDir(), "lock")
	write(t, path, "")
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	holder := exec.Command("sleep", "30")
	holder.Stdin = f
	if err := holder.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = holder.Process.Kill(); _ = holder.Wait() })
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if found := lockHolders(ctx, path); !slices.Contains(found, holder.Process.Pid) {
		t.Fatal(found, holder.Process.Pid)
	}
}
