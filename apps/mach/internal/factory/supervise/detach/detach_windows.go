//go:build windows

package detach

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

const detachedProcess = 0x00000008

func ownSession(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP | detachedProcess}
}

// Alive: Windows has no signal 0; a process that can be opened is taken as running.
func Alive(pid int) bool {
	if pid <= 0 {
		return false
	}
	h, err := syscall.OpenProcess(syscall.PROCESS_QUERY_INFORMATION, false, uint32(pid))
	if err != nil {
		return false
	}
	var code uint32
	err = syscall.GetExitCodeProcess(h, &code)
	syscall.CloseHandle(h)
	return err == nil && code == 259 // STILL_ACTIVE
}

// Terminate: there is no asking a program to end on Windows, so it is ended.
func Terminate(pid int) error {
	if pid <= 0 {
		return errors.New("no process")
	}
	p, err := os.FindProcess(pid)
	if err != nil {
		return err
	}
	return p.Kill()
}
