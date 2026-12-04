//go:build windows

package proc

import (
	"errors"
	"os/exec"
	"strconv"
	"syscall"
)

// ownGroup on Windows starts the child in a new process group.
func ownGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP}
}

// askGroup: Windows has no signal that asks a console program to end, so a grace period kills at once instead.
func askGroup(int) error { return errors.New("there is no asking a program to end on Windows") }

// killGroup ends the process and every process it started that is still running under it.
func killGroup(pid int) {
	exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(pid)).Run()
}

// groupAlive: once a process has exited, Windows cannot find the children it started through it, so there is nothing
// left to end.
func groupAlive(int) bool { return false }

func signalOf(*exec.ExitError) int { return 0 }
