//go:build unix

package proc

import (
	"os/exec"
	"syscall"
)

// ownGroup starts the child in its own process group, so it and everything it starts can be ended together.
func ownGroup(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} }

// askGroup asks every process in the group to end.
func askGroup(pid int) error { return syscall.Kill(-pid, syscall.SIGTERM) }

// killGroup kills every process in the group; quiet when the group is gone.
func killGroup(pid int) { syscall.Kill(-pid, syscall.SIGKILL) }

// groupAlive reports whether any process is left in the group. A group's ID is not given to another process while
// the group has a member.
func groupAlive(pid int) bool {
	err := syscall.Kill(-pid, 0)
	return err == nil || err == syscall.EPERM
}

func signalOf(exit *exec.ExitError) int {
	if status, ok := exit.Sys().(syscall.WaitStatus); ok && status.Signaled() {
		return int(status.Signal())
	}
	return 0
}
