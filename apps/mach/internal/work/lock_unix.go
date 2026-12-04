//go:build unix

package work

import (
	"os"
	"syscall"
	"time"
)

// openLog opens a lifecycle log for appending, never through a symbolic link.
func openLog(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE|syscall.O_NOFOLLOW, 0o644)
}

// lockLog takes the advisory lock on the log itself (the lock 0.38.1's stations take, so both can share one log),
// trying for at most wait. False when it was not free in time: the record is then written without a seq.
func lockLog(f *os.File, wait time.Duration) bool {
	deadline := time.Now().Add(wait)
	for {
		if syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) == nil {
			return true
		}
		if !time.Now().Before(deadline) {
			return false
		}
		time.Sleep(5 * time.Millisecond)
	}
}
