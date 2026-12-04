package verify

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"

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
	dir := filepath.Join(store.In(project).Factory(), "cache", "mach-verify")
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

// runDriver runs one driver in its own process group, and ends the whole group when it finishes, at the time limit,
// and when the verification is stopped, so nothing a driver started is left running. Its output goes to files, not
// pipes, so a child it left behind cannot hold the station waiting.
func runDriver(ctx context.Context, argv []string, dir string, env []string, timeout time.Duration, stdin string) (driverRun, error) {
	out, err := os.CreateTemp("", "mach-driver-out-*")
	if err != nil {
		return driverRun{}, err
	}
	defer os.Remove(out.Name())
	defer out.Close()
	errs, err := os.CreateTemp("", "mach-driver-err-*")
	if err != nil {
		return driverRun{}, err
	}
	defer os.Remove(errs.Name())
	defer errs.Close()
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir, cmd.Env, cmd.Stdout, cmd.Stderr = dir, env, out, errs
	if stdin != "" {
		in, err := os.Open(stdin)
		if err != nil {
			return driverRun{}, err
		}
		defer in.Close()
		cmd.Stdin = in
	}
	ownGroup(cmd)
	began := time.Now()
	if err := cmd.Start(); err != nil {
		return driverRun{Code: 127, Stderr: fmt.Sprintf("Could not run it: %v", err)}, nil
	}
	exited := make(chan struct{})
	var waitErr error
	go func() { waitErr = cmd.Wait(); close(exited) }()
	timedOut := false
	select {
	case <-exited:
	case <-time.After(timeout):
		timedOut = true
	case <-ctx.Done():
	}
	endGroup(cmd.Process.Pid, exited)
	<-exited
	run := driverRun{Seconds: seconds(time.Since(began))}
	run.Stdout, run.Stderr = readAll(out), readAll(errs)
	switch {
	case timedOut:
		run.Code, run.Stderr = 124, fmt.Sprintf("Still running after %d seconds; stopped.", int(timeout.Seconds()))
	case ctx.Err() != nil:
		run.Code = 143
	default:
		var exit *exec.ExitError
		if errors.As(waitErr, &exit) {
			run.Code = exit.ExitCode()
			if run.Code < 0 {
				run.Code = 137
			}
		}
	}
	return run, nil
}

func readAll(f *os.File) string {
	f.Seek(0, io.SeekStart)
	data, _ := io.ReadAll(f)
	return string(data)
}
