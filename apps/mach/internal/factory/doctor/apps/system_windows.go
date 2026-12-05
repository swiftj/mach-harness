//go:build windows

package apps

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"syscall"
)

// MACH's apps are released for macOS only and built for Linux; on Windows a program can be started, but who holds
// its lock and what runs cannot be read, so nothing is ever found running and nothing is signalled.

func browserOpener() string { return "" }

func startDetached(noStart bool, argv []string, dir, log string) (int, error) {
	if noStart {
		return 0, errors.New("starting MACH's apps is switched off in this environment (" + NoStartEnv + " is set)")
	}
	out, err := os.OpenFile(log, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return 0, err
	}
	defer out.Close()
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir, cmd.Stdout, cmd.Stderr = dir, out, out
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP | 0x00000008} // DETACHED_PROCESS
	if err := cmd.Start(); err != nil {
		return 0, err
	}
	go func() { _ = cmd.Wait() }()
	return cmd.Process.Pid, nil
}

func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	h, err := syscall.OpenProcess(0x1000, false, uint32(pid)) // PROCESS_QUERY_LIMITED_INFORMATION
	if err != nil {
		return false
	}
	defer syscall.CloseHandle(h)
	var code uint32
	return syscall.GetExitCodeProcess(h, &code) == nil && code == 259 // STILL_ACTIVE
}

func commandLine(context.Context, int) string   { return "" }
func allProcesses(context.Context) []Process    { return nil }
func programName(context.Context, int) string   { return "" }
func lockHolders(context.Context, string) []int { return nil }
func lockHeld(string) bool                      { return false }

func signalProcess(noStart bool, pid int, _ bool) error {
	if noStart {
		return errors.New("stopping MACH's apps is switched off in this environment (" + NoStartEnv + " is set)")
	}
	p, err := os.FindProcess(pid)
	if err != nil {
		return err
	}
	return p.Kill()
}
