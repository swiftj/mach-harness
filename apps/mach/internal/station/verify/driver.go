package verify

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"mach/internal/proc"
	"mach/internal/store"
)

// A driver is a shell script the verifier writes (evidence/checks/<ID>/driver.sh), run with sh. It drives the app by
// calling this program's helper commands, `mach verify do ...` (do.go), so `mach` must be found on the driver's PATH.

// driverShell is the program that runs a driver. On Windows it comes with Git for Windows.
const driverShell = "sh"

// oldDriverFile is a check's driver as MACH 0.38.1 wrote it: Python, which this program never runs.
const oldDriverFile = "driver.py"

// machDir is the folder to put first on a driver's PATH so that `mach` there is this program: the program's own folder
// when it is named mach (.factory/bin in an install), otherwise a folder in the project's cache holding a two-line
// mach that hands everything to it.
func machDir(project string, sys System) (string, error) {
	self, err := sys.self()
	if err != nil {
		return "", fmt.Errorf("finding this program for the drivers: %w", err)
	}
	if strings.TrimSuffix(strings.ToLower(filepath.Base(self)), ".exe") == "mach" {
		return filepath.Dir(self), nil
	}
	dir := store.In(project).Cache("mach-verify", "bin")
	text := "#!/bin/sh\nexec " + shellQuote(filepath.ToSlash(self)) + " \"$@\"\n"
	path := filepath.Join(dir, "mach")
	if old, err := os.ReadFile(path); err == nil && string(old) == text {
		return dir, nil
	}
	if err := store.WriteFile(path, []byte(text), 0o755); err != nil {
		return "", fmt.Errorf("writing mach for the drivers: %w", err)
	}
	return dir, nil
}

// shellQuote is one word for sh, in single quotes.
func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// withPath is env with dir first on its PATH (whatever its case, as Windows keeps it).
func withPath(env []string, dir string) []string {
	out := env[:0:0]
	name, current := "PATH", ""
	for _, kv := range env {
		k, v, _ := strings.Cut(kv, "=")
		if strings.EqualFold(k, "PATH") {
			name, current = k, v
			continue
		}
		out = append(out, kv)
	}
	if current != "" {
		dir += string(os.PathListSeparator) + current
	}
	return append(out, name+"="+dir)
}

// driverRun is how one driver ended.
type driverRun struct {
	Code    int
	Stdout  string
	Stderr  string
	Seconds float64
}

// driverGrace is how long a driver's process group has to end once asked, at the time limit, when the verification
// is stopped, and when the driver itself has exited (0.38.1 end_group: SIGTERM, 3 seconds, SIGKILL).
const driverGrace = 3 * time.Second

// noShell is what a driver's run says when sh is not installed.
const noShell = "Could not run it: sh was not found on PATH. Drivers are shell scripts; on Windows, install Git for Windows, " +
	"which provides sh, and put its usr\\bin folder on PATH."

// runDriver runs one driver in its own process group, and ends the whole group when it finishes, at the time limit,
// and when the verification is stopped, so nothing a driver started is left running.
func runDriver(ctx context.Context, argv []string, dir string, env []string, timeout time.Duration, stdin string) (driverRun, error) {
	cmd := proc.Cmd{Argv: argv, Dir: dir, Env: env, Timeout: timeout, Grace: driverGrace, EndGroup: true}
	if stdin != "" {
		in, err := os.Open(stdin)
		if err != nil {
			return driverRun{}, err
		}
		defer in.Close()
		cmd.Stdin = in
	}
	res, err := proc.Run(ctx, cmd)
	run := driverRun{Code: res.Code, Stdout: res.Stdout, Stderr: res.Stderr, Seconds: seconds(res.Took)}
	var missing *proc.NotFound
	switch {
	case err != nil && ctx.Err() != nil:
		run.Code = 143 // the verification was stopped
	case errors.As(err, &missing) && missing.Program == driverShell:
		return driverRun{Code: 127, Stderr: noShell}, nil
	case err != nil:
		return driverRun{Code: 127, Stderr: fmt.Sprintf("Could not run it: %v", err)}, nil
	case res.TimedOut:
		run.Stderr = fmt.Sprintf("Still running after %d seconds; stopped.", int(timeout.Seconds()))
	}
	return run, nil
}
