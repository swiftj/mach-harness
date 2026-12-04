// Package detach starts a process that outlives the one that started it, and looks at or signals one by its process
// ID. It is the one place the Factory starts mach again as its own process, which is the point there: a supervisor run
// in the background (`mach factory serve`) and the wrapper of one execution (`mach factory exec`), each in its own
// session, so neither ends with the conversation or the terminal that started it. Every other program MACH runs goes
// through proc.
package detach

import (
	"context"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"mach/internal/proc"
)

// Start runs argv in dir, detached in its own session and process group, with standard input closed and both output
// streams appended to log (created 0600 if needed). It returns the new process's ID and does not wait for it.
func Start(argv []string, dir string, env []string, log string) (int, error) {
	out, err := os.OpenFile(log, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return 0, err
	}
	defer out.Close()
	_ = os.Chmod(log, 0o600)
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir, cmd.Env, cmd.Stdout, cmd.Stderr = dir, env, out, out
	ownSession(cmd)
	if err := cmd.Start(); err != nil {
		return 0, err
	}
	pid := cmd.Process.Pid
	go func() { _ = cmd.Wait() }() // reaps it should it end while this process still runs
	return pid, nil
}

// CommandOf is a process's whole command line, from ps; "" when it cannot be read.
func CommandOf(ctx context.Context, pid int) string {
	if pid <= 0 {
		return ""
	}
	res, err := proc.Run(ctx, proc.Cmd{Argv: []string{"ps", "-p", strconv.Itoa(pid), "-o", "command="}, Timeout: 10 * time.Second})
	if err != nil || !res.OK() {
		return ""
	}
	return strings.TrimSpace(res.Stdout)
}

// ParentOf is a process's parent and its program's name, from ps; ok false when it cannot be read.
func ParentOf(ctx context.Context, pid int) (parent int, name string, ok bool) {
	res, err := proc.Run(ctx, proc.Cmd{Argv: []string{"ps", "-o", "ppid=,comm=", "-p", strconv.Itoa(pid)}, Timeout: 10 * time.Second})
	if err != nil || !res.OK() {
		return 0, "", false
	}
	fields := strings.Fields(strings.TrimSpace(res.Stdout))
	if len(fields) == 0 {
		return 0, "", false
	}
	parent, err = strconv.Atoi(fields[0])
	if err != nil {
		return 0, "", false
	}
	return parent, strings.Join(fields[1:], " "), true
}
