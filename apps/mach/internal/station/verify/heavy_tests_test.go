package verify

import (
	"context"
	"encoding/json/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mach/internal/proc"
)

// 0.38.1's tests/test_heavy_tests.py WhereItCountsTest: verification runs the test command itself, heavy tests included; a
// lighter checkpoint command is the build station's alone. What it may reuse is the finish's run of the whole suite.
func TestVerificationRunsTheWholeSuiteWhateverTheHeavySetting(t *testing.T) {
	f := built(t)
	// The suite: a stand-in that counts its runs, as the heavy test it holds would.
	dir := t.TempDir()
	count := filepath.Join(dir, "runs")
	script := filepath.Join(dir, "suite.sh")
	f.write(script, "echo x >> "+proc.Quote(count)+"\necho 'Ran 3 tests'\n")
	runs := func() int { data, _ := os.ReadFile(count); return strings.Count(string(data), "x") }
	command := "sh " + proc.Quote(script)
	f.write(f.p.Path(".factory", "config.json"), map[string]any{"build": map[string]any{
		"heavy_tests": []string{"tests/test_tooling.py"}, "commands": map[string]string{"test": command, "test_checkpoint": "true"}}})

	// The build's finish ran the whole suite on this commit, passed, and kept its output.
	head := strings.TrimSpace(f.p.GitIn(f.work(), "rev-parse", "HEAD"))
	reportPath := f.cell("build-report.json")
	report := f.readJSON(reportPath)
	report["tests"] = map[string]any{"command": command, "exit_code": 0, "passed": true, "seconds": 2.5, "scope": "whole suite",
		"ran_on": head, "log": "build-test-output.log"}
	data, _ := json.Marshal(report)
	f.write(reportPath, string(data))
	f.write(f.cell("build-test-output.log"), "Ran 3 tests\nOK\n")

	v := newVT(t, f)
	if got := v.testCommand(); got != command {
		t.Fatalf("verification's test command is %q, not the build's %q", got, command)
	}
	reused := v.reusedSuite(command, head)
	if reused == nil || reused.Reused == nil || reused.Reused.From != "build finish" {
		t.Fatalf("what verification may reuse is the finish's run of the whole suite: %+v", reused)
	}
	if err := os.MkdirAll(f.ev(), 0o755); err != nil {
		t.Fatal(err)
	}
	ran := v.runLogged(context.Background(), command, f.ev(suiteLog), time.Minute)
	if ran.Command != command || !ran.Passed || runs() != 1 {
		t.Fatalf("ran %+v, %d runs", ran, runs())
	}
}
