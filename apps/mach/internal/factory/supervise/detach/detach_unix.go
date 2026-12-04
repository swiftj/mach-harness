//go:build unix

package detach

import (
	"errors"
	"os/exec"
	"syscall"
)

func ownSession(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} }

// Alive reports whether a process with this ID exists (one this user may not signal counts).
func Alive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

// Terminate asks a process to end (SIGTERM).
func Terminate(pid int) error {
	if pid <= 0 {
		return errors.New("no process")
	}
	return syscall.Kill(pid, syscall.SIGTERM)
}
