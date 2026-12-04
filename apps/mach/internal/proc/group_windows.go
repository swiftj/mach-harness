//go:build windows

package proc

import (
	"os/exec"
	"strconv"
	"syscall"
)

// ownGroup on Windows starts the child in a new process group and has a cancelled run end it and its children.
func ownGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(cmd.Process.Pid)).Run()
	}
}

func signalOf(*exec.ExitError) int { return 0 }
