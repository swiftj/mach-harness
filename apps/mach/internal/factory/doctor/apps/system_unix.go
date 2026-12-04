//go:build !windows

package apps

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"mach/internal/proc"
)

func browserOpener() string {
	switch runtime.GOOS {
	case "darwin":
		return "open"
	case "linux":
		return "xdg-open"
	}
	return ""
}

// startDetached starts a program in its own session and process group, detached from this command so it keeps
// running when mach exits, its output appended to log.
func startDetached(noStart bool, argv []string, dir, log string) (int, error) {
	if noStart {
		return 0, errors.New("starting MACH's apps is switched off in this environment (" + NoStartEnv + " is set)")
	}
	out, err := os.OpenFile(log, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return 0, err
	}
	defer out.Close()
	_ = os.Chmod(log, 0o600)
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir, cmd.Stdout, cmd.Stderr = dir, out, out
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return 0, err
	}
	// Reaped when it ends while mach still runs, so a program that stopped as it started is not taken for a live one.
	go func() { _ = cmd.Wait() }()
	return cmd.Process.Pid, nil
}

func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

func ps(ctx context.Context, args ...string) (string, bool) {
	r, err := proc.Run(ctx, proc.Cmd{Argv: append([]string{"ps"}, args...), Timeout: 10 * time.Second})
	if err != nil || !r.OK() {
		return "", false
	}
	return r.Stdout, true
}

func commandLine(ctx context.Context, pid int) string {
	out, _ := ps(ctx, "-ww", "-o", "command=", "-p", strconv.Itoa(pid))
	return strings.TrimSpace(out)
}

func allProcesses(ctx context.Context) []Process {
	out, _ := ps(ctx, "-ww", "-axo", "pid=,command=")
	var found []Process
	for _, line := range strings.Split(out, "\n") {
		pidText, command, ok := strings.Cut(strings.TrimSpace(line), " ")
		pid, err := strconv.Atoi(pidText)
		if ok && err == nil {
			found = append(found, Process{pid, strings.TrimSpace(command)})
		}
	}
	return found
}

func programName(ctx context.Context, pid int) string {
	name, _ := ps(ctx, "-o", "comm=", "-p", strconv.Itoa(pid))
	name = strings.TrimSpace(name)
	if name == "" {
		name = firstWordBase(commandLine(ctx, pid))
	}
	if name == "" {
		return ""
	}
	return filepath.Base(name)
}

// lockHolders is the processes that have path open: lsof where this computer has it, and on Linux a look through
// /proc for the same file.
func lockHolders(ctx context.Context, path string) []int {
	var found []int
	lsof, err := exec.LookPath("lsof")
	if err != nil {
		for _, p := range []string{"/usr/sbin/lsof", "/usr/bin/lsof"} {
			if isFile(p) {
				lsof = p
				break
			}
		}
	}
	if lsof != "" {
		if r, err := proc.Run(ctx, proc.Cmd{Argv: []string{lsof, "-t", "--", path}, Timeout: 10 * time.Second}); err == nil {
			for _, word := range strings.Fields(r.Stdout) {
				if pid, err := strconv.Atoi(word); err == nil {
					found = append(found, pid)
				}
			}
		}
	}
	if len(found) == 0 && runtime.GOOS == "linux" {
		found = procHolders(path)
	}
	self := os.Getpid()
	out := found[:0]
	for _, pid := range found {
		if pid != self {
			out = append(out, pid)
		}
	}
	return out
}

func procHolders(path string) []int {
	want, err := os.Stat(path)
	if err != nil {
		return nil
	}
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	var found []int
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		fds, err := os.ReadDir(filepath.Join("/proc", e.Name(), "fd"))
		if err != nil {
			continue
		}
		for _, fd := range fds {
			if info, err := os.Stat(filepath.Join("/proc", e.Name(), "fd", fd.Name())); err == nil && os.SameFile(info, want) {
				found = append(found, pid)
				break
			}
		}
	}
	return found
}

func signalProcess(noStart bool, pid int, kill bool) error {
	if noStart {
		return errors.New("stopping MACH's apps is switched off in this environment (" + NoStartEnv + " is set)")
	}
	sig := syscall.SIGTERM
	if kill {
		sig = syscall.SIGKILL
	}
	return syscall.Kill(pid, sig)
}

// lockHeld reports whether a running program holds its exclusive lock on path. The file is opened without being
// created or followed, and the probe lets go at once.
func lockHeld(path string) bool {
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if err != nil {
		return false
	}
	defer syscall.Close(fd)
	if err := syscall.Flock(fd, syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) || errors.Is(err, syscall.EACCES)
	}
	_ = syscall.Flock(fd, syscall.LOCK_UN)
	return false
}
