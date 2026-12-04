package build

// PART B's parity harness: Python and Go run on identical folders at the same path (worktree links and answers hold
// absolute paths), with fixed Git identities and dates so commits are identical, and everything they print, return and
// write is compared, with only the clock's readings set aside.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"

	"mach/station/internal/pyjson"
)

// fixedGit makes every commit either side makes the same: one identity, one date, no global or system settings.
func fixedGit(t *testing.T) {
	t.Helper()
	for k, v := range map[string]string{
		"GIT_AUTHOR_NAME": "t", "GIT_AUTHOR_EMAIL": "t@example.com", "GIT_COMMITTER_NAME": "t", "GIT_COMMITTER_EMAIL": "t@example.com",
		"GIT_AUTHOR_DATE": "2026-12-01T10:00:00+00:00", "GIT_COMMITTER_DATE": "2026-12-01T10:00:00+00:00",
		"GIT_CONFIG_GLOBAL": "/dev/null", "GIT_CONFIG_NOSYSTEM": "1", "MACH_STATION_NATIVE": "", "PYTHONDONTWRITEBYTECODE": "1",
	} {
		t.Setenv(k, v)
	}
}

func needPython(t *testing.T) string {
	t.Helper()
	path, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 is not here")
	}
	return path
}

// gitT runs git in dir and fails the test when it fails.
func gitT(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	var out, errs bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errs
	if err := cmd.Run(); err != nil {
		t.Fatalf("git %v in %s: %v\n%s", args, dir, err, errs.String())
	}
	return strings.TrimSpace(out.String())
}

// putFiles writes files (relative to root), making folders.
func putFiles(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, text := range files {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// pyCall runs code with build.py importable as `build` (python3 -I, build.py's own folder and the intent scripts on the
// path), `data` read from the JSON input on stdin, and the value of `result` (set by the code) printed as JSON; whatever the
// code prints itself is kept apart. The answer is {"result", "stdout", "stderr", "refusal": null | {"code", "message"}}.
func pyCall(t *testing.T, code string, input any) map[string]any {
	t.Helper()
	python := needPython(t)
	in := []byte(pyjson.Dumps(toPy(input))) // as Python's json writes it: 1.0 stays a float
	root := repoRoot(t)
	prelude := "import sys, json, io, contextlib\nsys.argv = ['build.py']\n" +
		"sys.path.insert(0, " + quote(filepath.Join(root, "skills", "build", "scripts")) + ")\n" +
		"import build\nfrom pathlib import Path\ndata = json.loads(sys.stdin.read())\nresult = None\nrefusal = None\n" +
		"_out, _err = io.StringIO(), io.StringIO()\n" +
		"try:\n    with contextlib.redirect_stdout(_out), contextlib.redirect_stderr(_err):\n" + indent(code, "        ") +
		"except build.BuildError as exc:\n    refusal = {'code': exc.code, 'message': str(exc)}\n" +
		"sys.stdout.write(json.dumps({'result': result, 'stdout': _out.getvalue(), 'stderr': _err.getvalue(), 'refusal': refusal}) + '\\n')\n"
	cmd := exec.Command(python, "-I", "-B", "-c", prelude)
	cmd.Stdin = bytes.NewReader(in)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("python: %v\n%s\n%s", err, stderr.String(), code)
	}
	lines := strings.Split(strings.TrimRight(stdout.String(), "\n"), "\n")
	var answer map[string]any
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &answer); err != nil {
		t.Fatalf("python's answer: %v\n%s", err, stdout.String())
	}
	return answer
}

// toPy turns a test's Go literal (maps, slices of any kind, ints) into pyjson's values.
func toPy(v any) any {
	switch x := v.(type) {
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		m := pyjson.NewMap()
		for _, k := range keys {
			m.Set(k, toPy(x[k]))
		}
		return m
	case int:
		return int64(x)
	case string, *pyjson.Map, nil:
		return v
	}
	if r := reflect.ValueOf(v); r.Kind() == reflect.Slice || r.Kind() == reflect.Array {
		out := make([]any, r.Len())
		for i := range out {
			out[i] = toPy(r.Index(i).Interface())
		}
		return out
	}
	return v
}

func indent(code, by string) string {
	var out strings.Builder
	for _, line := range strings.Split(strings.TrimRight(code, "\n"), "\n") {
		out.WriteString(by + line + "\n")
	}
	return out.String()
}

// goCall runs f with Stdout and Stderr captured, as pyCall runs Python: the result as JSON (through pyjson, so key order and
// number types are what Python's json would print), and the refusal f returned.
func goCall(t *testing.T, f func() (any, error)) map[string]any {
	t.Helper()
	var result any
	var err error
	stdout, stderr := capture(func() { err = Catch(func() error { var e error; result, e = f(); return e }) })
	answer := map[string]any{"stdout": stdout, "stderr": stderr, "refusal": nil}
	if err != nil {
		refusal, ok := AsBuildError(err)
		if !ok {
			t.Fatalf("go raised: %v", err)
		}
		if refusal.Code == "not-ported" {
			t.Skipf("needs %s (another part's, not joined yet)", refusal.Message)
		}
		answer["refusal"] = map[string]any{"code": refusal.Code, "message": refusal.Message}
	}
	var decoded any
	if err := json.Unmarshal([]byte(pyjson.Dumps(result)), &decoded); err != nil {
		t.Fatal(err)
	}
	answer["result"] = decoded
	return answer
}

// clockRe matches what a clock writes: an ISO moment, and a duration in seconds after a "seconds" key or line.
var clockRe = []struct {
	re   *regexp.Regexp
	with string
}{
	{regexp.MustCompile(`\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:[+-]\d{2}:\d{2}|Z)?`), "<moment>"},
	{regexp.MustCompile(`("[a-z_]*seconds[a-z_]*": )-?[0-9.]+(?:e[-+]?\d+)?`), "${1}<n>"},
	{regexp.MustCompile(`(?m)^(seconds: )[0-9.]+$`), "${1}<n>"},
}

func unclocked(text string) string {
	for _, r := range clockRe {
		text = r.re.ReplaceAllString(text, r.with)
	}
	return text
}

// sameJSON compares two decoded JSON values after setting the clock aside.
func sameJSON(t *testing.T, what string, python, golang any) bool {
	t.Helper()
	p, _ := json.MarshalIndent(python, "", " ")
	g, _ := json.MarshalIndent(golang, "", " ")
	if unclocked(string(p)) != unclocked(string(g)) {
		t.Errorf("%s differs:\npython: %s\ngo:     %s", what, p, g)
		return false
	}
	return true
}

// snapshot is everything under root a station could have written (Git's own folders left out, their state read through
// git), with the clock set aside.
func snapshot(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	var repos []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		if d.IsDir() && d.Name() == ".git" {
			repos = append(repos, filepath.Dir(path))
			return filepath.SkipDir
		}
		if d.IsDir() && strings.HasSuffix(d.Name(), ".git") { // a bare repository
			repos = append(repos, path)
			return filepath.SkipDir
		}
		if d.IsDir() && (d.Name() == "__pycache__") {
			return filepath.SkipDir
		}
		if d.Name() == ".git" { // a worktree's link to its repository
			repos = append(repos, filepath.Dir(path))
		}
		if d.Type()&fs.ModeSymlink != 0 {
			link, _ := os.Readlink(path)
			out[rel] = "-> " + link
			return nil
		}
		if d.IsDir() {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		out[rel] = unclocked(string(data))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, repo := range repos {
		rel, _ := filepath.Rel(root, repo)
		var state strings.Builder
		for _, args := range [][]string{{"for-each-ref", "--format=%(refname) %(objectname)"}, {"status", "--porcelain=v1", "--untracked-files=all"},
			{"rev-parse", "-q", "--verify", "MERGE_HEAD"}, {"rev-parse", "HEAD"}, {"stash", "list"}, {"log", "--all", "--format=%H %P %s"}} {
			cmd := exec.Command("git", args...)
			cmd.Dir = repo
			got, _ := cmd.CombinedOutput()
			state.WriteString("$ git " + strings.Join(args, " ") + "\n" + string(got))
		}
		out["<git "+rel+">"] = state.String()
	}
	return out
}

// sameTree compares two snapshots.
func sameTree(t *testing.T, what string, python, golang map[string]string) bool {
	t.Helper()
	names := map[string]bool{}
	for k := range python {
		names[k] = true
	}
	for k := range golang {
		names[k] = true
	}
	var sorted []string
	for k := range names {
		sorted = append(sorted, k)
	}
	sort.Strings(sorted)
	same := true
	for _, name := range sorted {
		p, inP := python[name]
		g, inG := golang[name]
		switch {
		case !inP:
			t.Errorf("%s: only Go wrote %s:\n%s", what, name, g)
			same = false
		case !inG:
			t.Errorf("%s: only Python wrote %s:\n%s", what, name, p)
			same = false
		case p != g:
			t.Errorf("%s: %s differs:\npython:\n%s\ngo:\n%s", what, name, p, g)
			same = false
		}
	}
	return same
}

// copyTree is cp -a from to (to must not exist), then each Git checkout's index refreshed, as a copied index's stat data
// is stale.
func copyTree(t *testing.T, from, to string) {
	t.Helper()
	if out, err := exec.Command("cp", "-a", from, to).CombinedOutput(); err != nil {
		t.Fatalf("cp: %v %s", err, out)
	}
	_ = filepath.WalkDir(to, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.Name() == ".git" {
			cmd := exec.Command("git", "update-index", "-q", "--refresh")
			cmd.Dir = filepath.Dir(path)
			_ = cmd.Run()
			if d.IsDir() {
				return filepath.SkipDir
			}
		}
		return nil
	})
}

// samePath runs prepare once into a snapshot, then gives python and golang each a fresh copy of it at the same path.
func samePath(t *testing.T, prepare func(dir string), python, golang func(dir string)) {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// Prepared where both run (Git keeps absolute paths: a worktree's link, its gitdir), kept aside as a copy, and each side
	// gets a fresh copy of it back at that path.
	work, snap := filepath.Join(base, "w"), filepath.Join(base, "snap")
	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatal(err)
	}
	prepare(work)
	copyTree(t, work, snap)
	for _, run := range []func(string){python, golang} {
		if err := os.RemoveAll(work); err != nil {
			t.Fatal(err)
		}
		copyTree(t, snap, work)
		run(work)
	}
}

// ---- whole commands

// commandStep is one command of a parity sequence: files written (relative to the project) first, then build.py's argv
// (after --project).
type commandStep struct {
	files map[string]string
	argv  []string
}

type commandResult struct {
	code           int
	stdout, stderr string
	tree           map[string]string
}

// notPortedRe is the refusal of a command, or of a need, not ported yet.
var notPortedRe = regexp.MustCompile(`(\S+) is not ported to mach build yet\.`)

// runPythonStation runs build.py as MACH runs it, a script.
func runPythonStation(t *testing.T, project string, argv []string) (int, string, string) {
	t.Helper()
	cmd := exec.Command(needPython(t), append([]string{filepath.Join(repoRoot(t), "skills", "build", "scripts", "build.py"), "--project", project}, argv...)...)
	cmd.Dir = project
	cmd.Stdin = nil
	var out, errs bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errs
	err := cmd.Run()
	code := 0
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		code = exit.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	return code, out.String(), errs.String()
}

// runGoStation runs Main in this process. missing names the need or command not ported yet that it reached ("" when none).
func runGoStation(project string, argv []string) (code int, stdout, stderr, missing string, raised error) {
	stdout, stderr = capture(func() {
		raised = Catch(func() error {
			code = Main(append([]string{"--project", project}, argv...))
			return nil
		})
	})
	if raised != nil {
		if refusal, ok := AsBuildError(raised); ok && refusal.Code == "not-ported" {
			return code, stdout, stderr, refusal.Message, nil
		}
	}
	if m := notPortedRe.FindStringSubmatch(stderr); m != nil {
		missing = m[0]
	}
	return code, stdout, stderr, missing, raised
}

// prepPython is the Python that prepares a ticket with the Python stations, as tests/test_build.py does: `h` is a test
// helper (test_resolve_main.ResolveBase) whose project is <dir>/project, and the scenario's code runs with it.
const prepPython = `
import sys, os, json, types
from pathlib import Path
root, where, code = sys.argv[1], Path(sys.argv[2]), sys.argv[3]
sys.path.insert(0, os.path.join(root, "tests"))
os.environ.pop("MACH_STATION_NATIVE", None)
import test_build as tb
from test_resolve_main import ResolveBase
class H(ResolveBase):
    def runTest(self):
        pass
h = H()
h.tmp = types.SimpleNamespace(name=str(where))
h.project = where / "project"
h.cellroot = h.project / ".factory/worktrees/LOCAL-001"
h.work = h.cellroot / "repo"
h.sample_project()
exec(code)
`

// commandParity prepares a ticket with the Python stations (code run with h, see prepPython), then runs the steps with
// build.py on one copy and with Main on an identical copy at the same path, comparing stdout, stderr, the exit code,
// every file and the Git state after each step. A step that reaches a need not filled yet (another part's function, or a
// core stub) skips the rest, naming it, so the case starts running by itself once the parts are joined.
func commandParity(t *testing.T, prepare string, steps []commandStep) {
	t.Helper()
	fixedGit(t)
	python := needPython(t)
	var results []commandResult
	samePath(t, func(dir string) {
		cmd := exec.Command(python, "-B", "-c", prepPython, repoRoot(t), dir, prepare)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("preparing with Python: %v\n%s", err, out)
		}
	}, func(dir string) {
		project := filepath.Join(dir, "project")
		for _, step := range steps {
			putFiles(t, project, step.files)
			code, stdout, stderr := runPythonStation(t, project, step.argv)
			results = append(results, commandResult{code, stdout, stderr, snapshot(t, dir)})
		}
	}, func(dir string) {
		project := filepath.Join(dir, "project")
		for i, step := range steps {
			putFiles(t, project, step.files)
			code, stdout, stderr, missing, raised := runGoStation(project, step.argv)
			if missing != "" {
				t.Skipf("step %d (%v) needs %s: another part's, not joined yet", i+1, step.argv, missing)
			}
			if raised != nil {
				t.Fatalf("step %d (%v): Go raised %v\nstderr: %s", i+1, step.argv, raised, stderr)
			}
			want := results[i]
			what := fmt.Sprintf("step %d (%v)", i+1, step.argv)
			if code != want.code || unclocked(stdout) != unclocked(want.stdout) || unclocked(stderr) != unclocked(want.stderr) {
				t.Fatalf("%s:\npython: %d\n%s\n%s\ngo: %d\n%s\n%s", what, want.code, want.stdout, want.stderr, code, stdout, stderr)
			}
			if !sameTree(t, what, want.tree, snapshot(t, dir)) {
				t.FailNow()
			}
		}
	})
}
