//go:build unix

package commandenv

import (
	"os"
	"syscall"
)

// readable is os.access(path, os.R_OK).
func readable(path string) bool { return syscall.Access(path, 4) == nil }

// lockFile is fcntl.flock(LOCK_EX) on the open file; the returned function unlocks it.
func lockFile(f *os.File) (func(), error) {
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		return nil, err
	}
	return func() { _ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN) }, nil
}

func getuid() int { return os.Getuid() }
