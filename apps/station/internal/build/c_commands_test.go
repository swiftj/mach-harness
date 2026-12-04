package build

// The whole-command check for part C's commands (lint, format, remove, install, revise, carry-on, status, set-commands):
// a ticket is brought to the state a scenario needs by build.py's own commands (prepared in Python, with the fixtures of
// tests/test_build.py), then the command runs once with build.py and once with the Go station, each on an identical copy
// of the project at the same path, and stdout, stderr, the exit code and every file are compared.

import (
	"bytes"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"mach/station/internal/pyjson"
)

// commandRun is what one run of a command left: its output, exit code and the project's files.
type commandRun struct {
	stdout, stderr string
	code           int
	files          map[string]string
}

// pyPrepare runs the Python that brings the project to its state: `b` is a tests/test_build.py Base whose project is
// <dir>/project with the sample project committed, `tools` is <dir>/tools, and `prep` is the scenario's own Python.
func pyPrepare(t *testing.T, dir, prep string) {
	t.Helper()
	root := repoRootDir()
	code := `import sys, os, json
os.environ.pop("MACH_STATION_NATIVE", None)
sys.argv = ["prepare"]
sys.path.insert(0, ` + pyjson.Dumps(filepath.Join(root, "tests")) + `)
import test_build
from test_build import *
from pathlib import Path
b = test_build.Base("run")
b.project = Path(` + pyjson.Dumps(filepath.Join(dir, "project")) + `)
b.cellroot = b.project / ".factory/worktrees/LOCAL-001"
b.work = b.cellroot / "repo"
tools = Path(` + pyjson.Dumps(filepath.Join(dir, "tools")) + `)
tools.mkdir(exist_ok=True)
b.sample_project()
` + prep + "\n"
	cmd := exec.Command("python3", "-B", "-c", code)
	cmd.Dir = dir
	cmd.Env = commandEnv(dir)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("preparing in Python: %v\n%s", err, out)
	}
}

// commandEnv is the environment both runs get: this one, with the scenario's tools first on PATH.
func commandEnv(dir string) []string {
	env := []string{}
	for _, item := range os.Environ() {
		if strings.HasPrefix(item, "MACH_STATION_NATIVE=") || strings.HasPrefix(item, "PATH=") || strings.HasPrefix(item, "GIT_") {
			continue
		}
		env = append(env, item)
	}
	// The dates of commits fixed, so a commit either run makes has the same hash.
	return append(env, "PATH="+filepath.Join(dir, "tools")+":"+os.Getenv("PATH"), "PYTHONDONTWRITEBYTECODE=1",
		"GIT_AUTHOR_DATE=2026-01-01T00:00:00Z", "GIT_COMMITTER_DATE=2026-01-01T00:00:00Z")
}

// snapshot is every file of the project (Git's own folders left out, their state read with git instead).
func snapshot(t *testing.T, project string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(project, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name, _ := filepath.Rel(project, path)
		if d.IsDir() && (d.Name() == ".git" || d.Name() == "__pycache__") {
			return filepath.SkipDir
		}
		if d.Type()&fs.ModeSymlink != 0 {
			target, _ := os.Readlink(path)
			files[name] = "-> " + target
			return nil
		}
		if d.Type().IsRegular() {
			if d.Name() == ".git" || strings.HasSuffix(name, ".lock") {
				return nil
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			files[name] = string(data)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, where := range []string{project, filepath.Join(project, ".factory", "worktrees", "LOCAL-001", "repo")} {
		if !pyjson.IsDir(where) {
			continue
		}
		for _, argv := range [][]string{{"status", "--porcelain", "--untracked-files=all"}, {"log", "--format=%s", "--all"}} {
			cmd := exec.Command("git", argv...)
			cmd.Dir = where
			out, _ := cmd.CombinedOutput()
			files["git "+strings.Join(argv, " ")+" in "+where] = string(out)
		}
	}
	return files
}

var (
	isoTimeRe = regexp.MustCompile(`\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:\+00:00|Z)?`)
	secondsRe = regexp.MustCompile(`("[a-z_]*seconds[a-z_]*": )-?[0-9.e+-]+`)
	// checkout_identity is the inode of the checkout's .git entry: each copy of the project has its own.
	inodeRe = regexp.MustCompile(`("checkout": )[0-9]+`)
)

// normal is a text with what differs between two runs a moment apart, on two copies, taken out: times, measured
// durations and the checkout's inode.
func normal(text string) string {
	text = isoTimeRe.ReplaceAllString(text, "<time>")
	text = inodeRe.ReplaceAllString(text, "${1}<inode>")
	return secondsRe.ReplaceAllString(text, "${1}<seconds>")
}

// copyTree is cp -Rp: the folder as it is, Git's files included.
func copyTree(t *testing.T, from, to string) {
	t.Helper()
	if out, err := exec.Command("cp", "-Rp", from, to).CombinedOutput(); err != nil {
		t.Fatalf("cp: %v %s", err, out)
	}
}

// runPython runs `build.py --project <project> argv...` as a program, in the project's folder.
func runPython(t *testing.T, dir string, argv []string) commandRun {
	t.Helper()
	project := filepath.Join(dir, "project")
	script := filepath.Join(repoRootDir(), "skills", "build", "scripts", "build.py")
	cmd := exec.Command("python3", append([]string{"-B", script, "--project", project}, argv...)...)
	cmd.Dir = project
	cmd.Env = commandEnv(dir)
	cmd.Stdin = nil
	var out, errs bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errs
	code := 0
	if err := cmd.Run(); err != nil {
		exit, ok := err.(*exec.ExitError)
		if !ok {
			t.Fatal(err)
		}
		code = exit.ExitCode()
	}
	return commandRun{out.String(), errs.String(), code, snapshot(t, project)}
}

// runGo runs the Go station's Main in this process, in the project's folder, with part C's stand-ins.
func runGo(t *testing.T, dir string, argv []string) commandRun {
	t.Helper()
	project := filepath.Join(dir, "project")
	standIns(t)
	for _, item := range commandEnv(dir) {
		name, value, _ := strings.Cut(item, "=")
		t.Setenv(name, value)
	}
	saved, _ := os.Getwd()
	if err := os.Chdir(project); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(saved) }()
	var code int
	stdout, stderr := capture(func() {
		if err := Catch(func() error { code = Main(append([]string{"--project", project}, argv...)); return nil }); err != nil {
			t.Fatalf("the Go station raised: %v", err)
		}
	})
	return commandRun{stdout, stderr, code, snapshot(t, project)}
}

// checkCommand prepares a project with prep (Python), then runs argv with build.py and with the Go station on identical
// copies at the same path, and fails on any difference in stdout, stderr, the exit code or a file. It returns the Python
// run, for the scenario's own checks.
func checkCommand(t *testing.T, prep string, argv ...string) commandRun {
	t.Helper()
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not here")
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	pyPrepare(t, dir, prep)
	project, kept := filepath.Join(dir, "project"), filepath.Join(dir, "kept")
	copyTree(t, project, kept)
	want := runPython(t, dir, argv)
	if err := os.RemoveAll(project); err != nil {
		t.Fatal(err)
	}
	copyTree(t, kept, project)
	got := runGo(t, dir, argv)
	compareRuns(t, argv, want, got)
	t.Logf("%v: exit %d\n%s%s", argv, want.code, want.stdout, want.stderr)
	return want
}

func compareRuns(t *testing.T, argv []string, want, got commandRun) {
	t.Helper()
	if want.code != got.code {
		t.Errorf("%v: exit code: Python %d, Go %d", argv, want.code, got.code)
	}
	if normal(want.stdout) != normal(got.stdout) {
		t.Errorf("%v: stdout differs\n--- Python\n%s\n--- Go\n%s", argv, want.stdout, got.stdout)
	}
	if normal(want.stderr) != normal(got.stderr) {
		t.Errorf("%v: stderr differs\n--- Python\n%s\n--- Go\n%s", argv, want.stderr, got.stderr)
	}
	names := map[string]bool{}
	for name := range want.files {
		names[name] = true
	}
	for name := range got.files {
		names[name] = true
	}
	order := make([]string, 0, len(names))
	for name := range names {
		order = append(order, name)
	}
	sort.Strings(order)
	for _, name := range order {
		w, inWant := want.files[name]
		g, inGot := got.files[name]
		switch {
		case !inWant:
			t.Errorf("%v: only Go wrote %s", argv, name)
		case !inGot:
			t.Errorf("%v: only Python wrote %s", argv, name)
		case normal(w) != normal(g):
			t.Errorf("%v: %s differs\n%s", argv, name, lineDiff(normal(w), normal(g)))
		}
	}
}

// lineDiff shows where two texts part: the lines either side of the first difference, Python's then Go's.
func lineDiff(want, got string) string {
	w, g := strings.Split(want, "\n"), strings.Split(got, "\n")
	at := 0
	for at < len(w) && at < len(g) && w[at] == g[at] {
		at++
	}
	from := max(at-3, 0)
	window := func(lines []string) string { return strings.Join(lines[from:min(at+12, len(lines))], "\n") }
	return "--- Python (from line " + pyjson.PyStr(int64(from+1)) + ")\n" + window(w) + "\n--- Go\n" + window(g)
}
