//go:build unix

package verify

import (
	"os/exec"
	"syscall"
	"time"
)

// ownGroup starts the driver in its own process group.
func ownGroup(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} }

// endGroup ends a driver's whole process group: what it started too. proc.Run ends a group only when its context
// ends, never after the leader exits on its own, and a driver's children must not outlive it (0.38.1 end_group).
// Quiet when the group is already gone.
func endGroup(pid int, exited <-chan struct{}) {
	if syscall.Kill(-pid, syscall.SIGTERM) != nil {
		return
	}
	select {
	case <-exited:
	case <-time.After(3 * time.Second):
	}
	syscall.Kill(-pid, syscall.SIGKILL)
}
