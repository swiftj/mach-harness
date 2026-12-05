package suite

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mach/internal/proc"
	"mach/internal/testkit"
)

// The setup command: a small script outside the project that writes the folder it ran in to a log, and fails with an
// exit code when given one.
const setupScript = "import os, sys\nwith open(sys.argv[1], 'a') as log:\n    log.write(os.getcwd() + '\\n')\n" +
	"if len(sys.argv) > 2:\n    print('setup could not reach the package index')\n    sys.exit(int(sys.argv[2]))\n"

type setupTool struct{ script, log string }

func newSetupTool(t *testing.T) setupTool {
	dir := t.TempDir()
	tool := setupTool{filepath.Join(dir, "setup_step.py"), filepath.Join(dir, "setup.log")}
	put(t, dir, map[string]string{"setup_step.py": setupScript, "setup.log": ""})
	return tool
}

func (s setupTool) command(exit ...int) string {
	c := "python3 " + proc.Quote(s.script) + " " + proc.Quote(s.log)
	if len(exit) > 0 {
		c += fmt.Sprintf(" %d", exit[0])
	}
	return c
}

func (s setupTool) ranIn(t *testing.T) []string {
	data, _ := os.ReadFile(s.log)
	return strings.Fields(string(data))
}

// 0.38.1: test_build_setup.py SetupAtStartTest.
func TestSetupRunsOnceWhileTheDependencyFilesAreUnchanged(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	p, s := building(t)
	tool := newSetupTool(t)
	if ran, err := s.EnsureSetup(SetupOptions{}); ran != nil || err != nil {
		t.Fatalf("no setup command, nothing runs: %v %v", ran, err)
	}
	if s.B.Record.SetupRuns != nil {
		t.Error("a build without a setup command records nothing new")
	}
	s.B.Record.SetupCmd = ptr(tool.command())
	ran, err := s.EnsureSetup(SetupOptions{})
	if err != nil || ran == nil || ran.Command != tool.command() {
		t.Fatalf("%+v %v", ran, err)
	}
	real, _ := filepath.EvalSymlinks(work(p))
	if got := tool.ranIn(t); len(got) != 1 || got[0] != real {
		t.Fatalf("ran in %v, want the ticket's working copy", got)
	}
	runs := SetupRuns(disk(t, p))
	if runs[work(p)].Command != tool.command() || runs[work(p)].Checkout == nil {
		t.Fatalf("setup_runs on disk: %+v", runs)
	}
	s = open(t, p)
	if ran, _ := s.EnsureSetup(SetupOptions{}); ran != nil {
		t.Fatal("nothing it depends on changed, so it runs once")
	}
	put(t, work(p), map[string]string{"requirements.txt": "requests==2.0\n"})
	ran, _ = open(t, p).EnsureSetup(SetupOptions{})
	if ran == nil || len(ran.Files) != 1 || ran.Files[0] != "requirements.txt" || len(tool.ranIn(t)) != 2 {
		t.Fatalf("a new dependency file sets the working copy up again: %+v", ran)
	}
	if ran, _ := open(t, p).EnsureSetup(SetupOptions{}); ran != nil {
		t.Error("and the record remembers it")
	}
	if ran, _ := open(t, p).EnsureSetup(SetupOptions{Force: true}); ran == nil {
		t.Error("forced, it runs")
	}

	// The join's working copy is new each time: set up each time, and nothing recorded for it.
	view := New(open(t, p).B.InCheckout(work(p)), s.Hooks)
	for range 2 {
		if ran, err := view.EnsureSetup(SetupOptions{}); ran == nil || err != nil {
			t.Fatalf("the join's working copy: %v %v", ran, err)
		}
	}
}

func TestAFailingSetupIsSaidAsTheSetup(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	p, s := building(t)
	tool := newSetupTool(t)
	s.B.Record.SetupCmd = ptr(tool.command(3))
	_, err := s.EnsureSetup(SetupOptions{AtStart: true})
	words := refused(t, err, "setup-failed")
	contains(t, words, fmt.Sprintf("The setup command (%s) did not finish in the ticket's working copy", tool.command(3)), "it ended with exit code 3",
		"this says nothing about the tests or the plan", "setup could not reach the package index", "mach build start LOCAL-001 --setup-cmd")
	if strings.Contains(words, "—") {
		t.Error("an em dash")
	}
	if disk(t, p).SetupRuns != nil {
		t.Error("a failed setup records no run")
	}
	_, err = s.EnsureSetup(SetupOptions{})
	contains(t, refused(t, err, "setup-failed"), "mach build set-commands LOCAL-001 --setup-cmd")

	s.B.Record.SetupCmd = ptr("no-such-setup-xyz")
	_, err = s.EnsureSetup(SetupOptions{})
	contains(t, refused(t, err, "setup-failed"), "'no-such-setup-xyz' is not installed")

	config(t, p, `{"build": {"timeouts": {"setup": 1}}}`)
	s = open(t, p)
	s.B.Record.SetupCmd = ptr(sleepCmd)
	_, err = s.EnsureSetup(SetupOptions{})
	contains(t, refused(t, err, "setup-failed"), "still running after 1 seconds")

	// A test run runs the setup first: the step is refused as the setup, never as the tests.
	s.B.Record.SetupCmd = ptr(tool.command(4))
	_, err = s.RunTests(nil)
	refused(t, err, "setup-failed")
}

// 0.38.1: test_build_setup.py NotSetUpTest.
func TestABaselineThatCannotRunIsAWorkingCopyNotSetUp(t *testing.T) {
	t.Parallel()
	_, s := building(t)
	for command, evidence := range map[string]string{
		"sh -c 'no-such-runner-xyz run'": "no-such-runner-xyz",
		"no-such-tool-xyz test":          "'no-such-tool-xyz' is not installed",
	} {
		s.B.Record.TestCmd = ptr(command)
		_, err := s.BaselineRun()
		contains(t, refused(t, err, "checkout-not-set-up"), "so the working copy is not set up", "That is not a failing test or a wrong plan",
			"the readiness audit was not marked due", evidence, "--setup-cmd", "No setup command is recorded")
	}
}

func TestAMissingDependencyAfterASetupIsNamed(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	p, s := building(t)
	tool := newSetupTool(t)
	put(t, work(p), map[string]string{"tests/test_needs.py": "import unittest\nimport no_such_dependency_xyz\n\nclass N(unittest.TestCase):\n" +
		"    def test_n(self):\n        pass\n"})
	s.B.Record.SetupCmd = ptr(tool.command())
	_, err := s.BaselineRun()
	contains(t, refused(t, err, "checkout-not-set-up"), "No module named 'no_such_dependency_xyz'",
		"ran first and finished, so it does not install everything the tests need")
}

func TestAFailingTestIsStillAFailingSuite(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	p, s := building(t)
	put(t, work(p), map[string]string{"tests/test_broken.py": "import unittest\n\nclass N(unittest.TestCase):\n    def test_n(self):\n" +
		"        open('missing-file.txt')\n"})
	run, err := s.BaselineRun()
	if err != nil || run.Passed {
		t.Fatalf("a failing suite is a run that failed, for the start to say: %+v %v", run, err)
	}
}

func TestWhatCountsAsAMissingToolOrDependency(t *testing.T) {
	t.Parallel()
	for _, line := range []string{"/bin/sh: vitest: command not found", "sh: 1: vitest: not found", "env: node: No such file or directory",
		"make: vitest: No such file or directory", "make: *** [test] Error 127", "Error: Cannot find module 'vitest'",
		"code: 'ERR_MODULE_NOT_FOUND'", "ModuleNotFoundError: No module named 'requests'",
		"E   ModuleNotFoundError: No module named 'requests'", "zsh:1: command not found: pytest"} {
		if EnvironmentFault(&Run{ExitCode: 1, Output: "x\n" + line + "\ny"}) == "" {
			t.Errorf("%q is a missing tool or dependency", line)
		}
	}
	for _, line := range []string{"FileNotFoundError: [Errno 2] No such file or directory: 'missing-file.txt'", "AssertionError: 1 != 2",
		"FAILED tests/test_a.py::test_b - KeyError: 'module'", "Expected module to be found"} {
		if got := EnvironmentFault(&Run{ExitCode: 1, Output: line}); got != "" {
			t.Errorf("%q is an ordinary failure: %q", line, got)
		}
	}
	if EnvironmentFault(&Run{ExitCode: 127}) == "" {
		t.Error("exit code 127")
	}
	if EnvironmentFault(&Run{Passed: true, Output: "command not found"}) != "" {
		t.Error("a passing run")
	}
	if got := EnvironmentFault(&Run{ExitCode: 1, Output: "a\n  zsh:1:   command not found: pytest  \nb"}); got != "zsh:1: command not found: pytest" {
		t.Errorf("the line, its spaces made one: %q", got)
	}
}

func TestDependencyFiles(t *testing.T) {
	t.Parallel()
	for name, want := range map[string]bool{"package.json": true, "web/package.json": true, "requirements-dev.txt": true, "go.sum": true,
		"node_modules/x/package.json": false, "vendor/a/go.mod": false, "README.md": false, "requirements.md": false} {
		if IsDependencyFile(name) != want {
			t.Errorf("%s: want %v", name, want)
		}
	}
	p := testkit.New(t)
	s := fakeIn(t, p.Dir, nil)
	before := DependencyFingerprint(s.B, p.Dir)
	put(t, p.Dir, map[string]string{"go.mod": "module x\n"})
	if DependencyFingerprint(s.B, p.Dir) == before || len(DependencyFiles(s.B, p.Dir)) != 1 {
		t.Error("a new manifest changes the fingerprint")
	}
}
