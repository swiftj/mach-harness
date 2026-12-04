package verify

import (
	"context"
	_ "embed"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"mach/internal/proc"
	"mach/internal/store"
)

// helperText is mach_verify, the module every driver imports (0.38.1 skills/verify/scripts/mach_verify.py). Drivers
// are Python files the verifier writes, so their helper stays Python; it is carried here as text and written beside
// the project's cache when a driver runs.
//
//go:embed mach_verify.py.txt
var helperText []byte

// helperPath writes the helper into the project's cache (only when its text changed) and returns its path. Its folder
// holds it alone, so nothing else becomes importable through it.
func helperPath(project string) (string, error) {
	dir := store.In(project).Cache("mach-verify")
	path := filepath.Join(dir, "mach_verify.py")
	if old, err := os.ReadFile(path); err == nil && string(old) == string(helperText) {
		return path, nil
	}
	if err := store.WriteFile(path, helperText, 0o644); err != nil {
		return "", fmt.Errorf("writing the drivers' helper module: %w", err)
	}
	return path, nil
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
	switch {
	case err != nil && ctx.Err() != nil:
		run.Code = 143 // the verification was stopped
	case err != nil:
		return driverRun{Code: 127, Stderr: fmt.Sprintf("Could not run it: %v", err)}, nil
	case res.TimedOut:
		run.Stderr = fmt.Sprintf("Still running after %d seconds; stopped.", int(timeout.Seconds()))
	}
	return run, nil
}
