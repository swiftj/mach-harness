package landing

// The parity harness. Each scenario builds the same Git project twice, at the same path, with fixed author, committer and
// dates so every commit has the same ID: once the real landing.py (skills/build/scripts) acts on it, once the Go port. The
// two must give the same value (as json.dumps writes it), run the same Git commands (argv, folder and GIT_INDEX_FILE, logged
// by a `git` placed first on PATH), and leave the same refs, worktrees, files and statuses behind.

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"

	"mach/station/internal/pyjson"
	"mach/station/internal/workspace"
)

const (
	ticket     = "LOCAL-001"
	joinBranch = "mach-lane/" + ticket + "/join"
)

func repoRoot(t *testing.T) string {
	t.Helper()
	_, file, _, _ := runtime.Caller(0)
	dir, err := filepath.Abs(filepath.Join(filepath.Dir(file), "..", "..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

// The Python side. A is the scenario's arguments; op names the call.
const harness = `import sys, json, subprocess
sys.dont_write_bytecode = True
sys.path.insert(0, sys.argv[1])
import landing
from pathlib import Path
A = json.loads(sys.argv[2])
P, C, J = Path(A["project"]), Path(A["cell"]), Path(A["join"])

def suite(folder):
    mode = A.get("suite", "pass")
    if mode == "raise":
        raise landing.LandingError("The suite could not run.", code="suite-broke")
    if mode == "move":
        subprocess.run(["git", "checkout", "-q", "--detach", "HEAD~1"], cwd=str(folder), capture_output=True)
    out = A.get("suite_output", "Ran 3 tests\n\nOK\n")
    failed = mode == "fail"
    return {"command": "python3 -m unittest", "exit_code": 1 if failed else 0, "passed": not failed, "seconds": 2.5,
            "output_tail": out[-40:], "output": out}

ticks = [0]
def clock():
    ticks[0] += 1
    return ticks[0] * 1.05

def runner(args, cwd, env=None, input=None):
    kind = A.get("runner")
    if kind == "fail-cherry" and args[0] == "cherry-pick" and args[-1] == A["bad"]:
        return subprocess.CompletedProcess(args, 1, "", "error: could not apply")
    done = landing.run_git(args, cwd, env=env, input=input)
    if kind == "amend" and args[0] == "cherry-pick" and args[-1] == A["bad"]:
        (Path(cwd) / "app" / "smuggled.py").write_text("TOKEN = 'x'\n")
        landing.run_git(["add", "-A"], cwd)
        landing.run_git(["commit", "-q", "--amend", "--no-edit"], cwd)
    return done

class Crash(BaseException):
    pass

def crashing(when):
    counts = {}
    def crash(args, cwd, env=None, input=None):
        key = " ".join(args[:2]) if args[0] == "worktree" else args[0]
        counts[key] = counts.get(key, 0) + 1
        moment = when(list(args), counts[key])
        if moment == "before":
            raise Crash()
        done = landing.run_git(args, cwd, env=env, input=input)
        if moment == "after":
            raise Crash()
        return done
    return crash

keep_ref = {"mach": lambda lane: f"refs/mach/lanes-set-aside/LOCAL-001/{lane}/1", "other": lambda lane: f"refs/heads/kept-{lane}",
            "none": None}[A.get("keep", "mach")]

def join(git):
    return landing.join_lanes(P, C, J, A["join_branch"], A["fork"], A["tasks"], A["test_files"], suite,
                              lane_folders={k: Path(v) for k, v in A["folders"].items()}, lane_branches=A["branches"],
                              move_on_red=A.get("move_on_red", False), keep_ref=keep_ref, git=git, clock=clock)

op = A["op"]
try:
    if op == "join":
        out = join(runner)
    elif op == "crash":
        try:
            join(crashing(eval(A["when"])))
        except Crash:
            pass
        out = None
    elif op == "land":
        out = landing.land(P, J, A["join_branch"], A["fork"], A["commits"], git=runner)
    elif op == "remove":
        out = landing.remove(P, [Path(x) for x in A["remove_folders"]], A["remove_branches"], landed_on=A.get("landed_on"))
    elif op == "set_aside":
        out = landing.set_aside_files(Path(A["repo"]), A["paths"], A["ref"], A["message"])
    elif op == "fast_forward":
        out = landing.fast_forward(Path(A["repo"]), A["tip"])
    elif op == "overlaps":
        out = landing.overlaps(P, A["fork"], A["lanes"], A["test_files"])
    elif op == "already_landed":
        out = landing.already_landed(C, A["fork"], A["commits"])
    elif op == "trailing":
        out = landing.trailing_copies(C, A["commits"])
except landing.LandingError as exc:
    out = {"error": {"message": str(exc), "code": exc.code, "commit": exc.commit, "left": exc.left}}
sys.stdout.write(json.dumps(out))
`

// ---- the Go side, the same calls

func goSide(A *pyjson.Map) (any, error) {
	op := str(A.Get("op"))
	kind, _ := A.Get("runner").(string)
	bad, _ := A.Get("bad").(string)
	Git = func(args []string, cwd string, env []string, input *string) Result {
		if kind == "fail-cherry" && args[0] == "cherry-pick" && args[len(args)-1] == bad {
			return Result{Args: append([]string{"git"}, args...), ReturnCode: 1, Stderr: "error: could not apply"}
		}
		done := RunGit(args, cwd, env, input)
		if kind == "amend" && args[0] == "cherry-pick" && args[len(args)-1] == bad {
			_ = os.WriteFile(join(cwd, "app", "smuggled.py"), []byte("TOKEN = 'x'\n"), 0o644)
			RunGit([]string{"add", "-A"}, cwd, nil, nil)
			RunGit([]string{"commit", "-q", "--amend", "--no-edit"}, cwd, nil, nil)
		}
		return done
	}
	defer func() { Git = RunGit }()
	P, C, J := str(A.Get("project")), str(A.Get("cell")), str(A.Get("join"))
	ticks := 0
	clock := func() float64 { ticks++; return float64(ticks) * 1.05 }
	var keep func(string) string
	switch A.Get("keep") {
	case nil, "mach":
		keep = func(lane string) string { return "refs/mach/lanes-set-aside/LOCAL-001/" + lane + "/1" }
	case "other":
		keep = func(lane string) string { return "refs/heads/kept-" + lane }
	}
	mapOf := func(v any) map[string]string {
		out := map[string]string{}
		m := pyjson.Dict(v)
		for _, k := range m.Keys() {
			out[k] = str(m.Get(k))
		}
		return out
	}
	listsOf := func(v any) map[string][]string {
		out := map[string][]string{}
		m := pyjson.Dict(v)
		for _, k := range m.Keys() {
			out[k] = stringsOf(m.Get(k))
		}
		return out
	}
	suite := func(folder string) (*pyjson.Map, error) {
		mode, _ := A.Get("suite").(string)
		if mode == "raise" {
			return nil, NewLandingError("The suite could not run.", "suite-broke", "", nil)
		}
		if mode == "move" {
			cmd := exec.Command("git", "checkout", "-q", "--detach", "HEAD~1")
			cmd.Dir = folder
			_ = cmd.Run()
		}
		out := "Ran 3 tests\n\nOK\n"
		if s, ok := A.Get("suite_output").(string); ok {
			out = s
		}
		failed := mode == "fail"
		code := 0
		if failed {
			code = 1
		}
		return pyjson.M("command", "python3 -m unittest", "exit_code", code, "passed", !failed, "seconds", 2.5,
			"output_tail", tail(out, 40), "output", out), nil
	}
	switch op {
	case "join":
		var tasks []*pyjson.Map
		for _, item := range pyjson.List(A.Get("tasks")) {
			tasks = append(tasks, pyjson.Dict(item))
		}
		return JoinLanes(P, C, J, str(A.Get("join_branch")), str(A.Get("fork")), tasks, listsOf(A.Get("test_files")), suite,
			JoinOpts{LaneFolders: mapOf(A.Get("folders")), LaneBranches: mapOf(A.Get("branches")), MoveOnRed: pyjson.Truthy(A.Get("move_on_red")),
				KeepRef: keep, Clock: clock})
	case "land":
		return Land(P, J, str(A.Get("join_branch")), str(A.Get("fork")), stringsOf(A.Get("commits")))
	case "remove":
		landedOn, _ := A.Get("landed_on").(string)
		left, err := Remove(P, stringsOf(A.Get("remove_folders")), stringsOf(A.Get("remove_branches")), landedOn)
		return toAny(left), err
	case "set_aside":
		return SetAsideFiles(str(A.Get("repo")), stringsOf(A.Get("paths")), str(A.Get("ref")), str(A.Get("message")))
	case "fast_forward":
		return nil, FastForward(str(A.Get("repo")), str(A.Get("tip")))
	case "overlaps":
		lanes := pyjson.Dict(A.Get("lanes"))
		found, err := Overlaps(P, str(A.Get("fork")), lanes.Keys(), listsOf(lanes), listsOf(A.Get("test_files")))
		out := []any{}
		for _, m := range found {
			out = append(out, m)
		}
		return out, err
	case "already_landed":
		found, err := AlreadyLanded(C, str(A.Get("fork")), stringsOf(A.Get("commits")))
		if found == nil {
			return nil, err
		}
		return found, err
	case "trailing":
		n, err := TrailingCopies(C, stringsOf(A.Get("commits")))
		return n, err
	}
	return nil, fmt.Errorf("no op %s", op)
}

func goAnswer(A *pyjson.Map) string {
	v, err := goSide(A)
	if err != nil {
		if exc := asLanding(err); exc != nil {
			return pyjson.Dumps(pyjson.M("error", pyjson.M("message", exc.Message, "code", exc.Code, "commit", orNone(exc.Commit), "left", toAny(exc.Left))))
		}
		return "Go error: " + err.Error()
	}
	return pyjson.Dumps(v)
}

// ---- the fixture

var realGit string

type fixture struct {
	t                                       *testing.T
	root                                    string
	project, cellroot, cell, joinRepo, fork string
	folders, branches                       *pyjson.Map
	A                                       *pyjson.Map
}

type task struct {
	id, lane, kind, what string
	files                [][2]string
}

func fileOf(pairs ...string) [][2]string {
	var out [][2]string
	for i := 0; i+1 < len(pairs); i += 2 {
		out = append(out, [2]string{pairs[i], pairs[i+1]})
	}
	return out
}

func testOf(name, module, value string) string {
	return fmt.Sprintf("import unittest\nfrom app.%s import %s\n\n# FR-01\nclass T(unittest.TestCase):\n    def test_%s(self):\n        self.assertEqual(%s(), '%s')\n",
		module, module, name, module, value)
}

func implOf(module, value string) string {
	return fmt.Sprintf("def %s():\n    return '%s'\n", module, value)
}

var two = []task{
	{"T01", "L1", "test", "Alpha rules", fileOf("tests/test_alpha.py", testOf("alpha", "alpha", "a"))},
	{"T02", "L2", "test", "Beta rules", fileOf("tests/test_beta.py", testOf("beta", "beta", "b"))},
	{"T03", "L1", "impl", "Alpha", fileOf("app/alpha.py", implOf("alpha", "a"))},
	{"T04", "L2", "impl", "Beta", fileOf("app/beta.py", implOf("beta", "b"))},
}

var three = append(append([]task{}, two...),
	task{"T05", "L3", "test", "Gamma rules", fileOf("tests/test_gamma.py", testOf("gamma", "gamma", "c"))},
	task{"T06", "L1", "docs", "Describe alpha", fileOf("docs/alpha.md", "# Alpha\n")},
	task{"T07", "L3", "impl", "Gamma", fileOf("app/gamma.py", implOf("gamma", "c"))},
)

func (f *fixture) git(dir string, args ...string) (string, int) {
	cmd := exec.Command(realGit, args...)
	cmd.Dir = dir
	var out, errOut strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err := cmd.Run()
	code := 0
	if err != nil {
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			f.t.Fatal(err)
		}
		code = exit.ExitCode()
	}
	return out.String(), code
}

func (f *fixture) must(dir string, args ...string) string {
	out, code := f.git(dir, args...)
	if code != 0 {
		f.t.Fatalf("git %v in %s failed", args, dir)
	}
	return out
}

func (f *fixture) head(dir string) string { return strings.TrimSpace(f.must(dir, "rev-parse", "HEAD")) }

func (f *fixture) put(dir string, files [][2]string) {
	for _, pair := range files {
		path := filepath.Join(dir, pair[0])
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			f.t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(pair[1]), 0o644); err != nil {
			f.t.Fatal(err)
		}
	}
}

func newFixture(t *testing.T, root string) *fixture {
	f := &fixture{t: t, root: root, folders: pyjson.NewMap(), branches: pyjson.NewMap()}
	f.project = filepath.Join(root, "project")
	f.put(f.project, fileOf(".gitignore", ".factory/\n__pycache__/\n", "README.md", "# Sample\n", "app/__init__.py", "",
		"app/plugins/__init__.py", "", "tests/__init__.py", "",
		"tests/test_base.py", "import unittest\n\nclass B(unittest.TestCase):\n    def test_ok(self):\n        self.assertTrue(True)\n",
		".claude/settings.json", "{}\n"))
	f.must(f.project, "init", "-q", "-b", "main")
	f.must(f.project, "add", "-A")
	f.must(f.project, "commit", "-q", "-m", "work")
	f.cellroot = filepath.Join(f.project, ".factory", "worktrees", ticket)
	f.cell = filepath.Join(f.cellroot, "repo")
	if err := workspace.Create(f.project, f.cell, "feature/"+ticket, ""); err != nil {
		t.Fatal(err)
	}
	f.fork = f.head(f.cell)
	f.joinRepo = filepath.Join(f.cellroot, "lanes", "join", "repo")
	f.A = pyjson.M("project", f.project, "cell", f.cell, "join", f.joinRepo, "join_branch", joinBranch, "fork", f.fork)
	return f
}

func (f *fixture) openLane(lane string) string {
	if !f.folders.Has(lane) {
		branch := "mach-lane/" + ticket + "/" + lane
		folder := filepath.Join(f.cellroot, "lanes", lane, "repo")
		f.must(f.project, "branch", branch, f.fork)
		if err := workspace.Create(f.project, folder, branch, ""); err != nil {
			f.t.Fatal(err)
		}
		f.folders.Set(lane, folder)
		f.branches.Set(lane, branch)
	}
	return str(f.folders.Get(lane))
}

func (f *fixture) commitTask(folder string, tk task) string {
	prefix := map[string]string{"test": "test", "impl": "feat", "docs": "docs"}[tk.kind]
	f.put(folder, tk.files)
	f.must(folder, "add", "-A")
	f.must(folder, "commit", "-q", "-m", fmt.Sprintf("%s(SLICE-001): %s %s [%s]", prefix, tk.id, tk.what, ticket))
	return f.head(folder)
}

// buildLanes builds each lane's tasks in its own worktree (lanes in finishOrder) and returns the tasks as the station gives them.
func (f *fixture) buildLanes(plan []task, finishOrder []string, skip ...string) []any {
	var lanes []string
	for _, tk := range plan {
		if !contains(lanes, tk.lane) {
			lanes = append(lanes, tk.lane)
		}
	}
	if finishOrder == nil {
		finishOrder = lanes
	}
	commits := map[string]string{}
	for _, lane := range finishOrder {
		folder := f.openLane(lane)
		for _, tk := range plan {
			if tk.lane == lane && !contains(skip, tk.id) {
				commits[tk.id] = f.commitTask(folder, tk)
			}
		}
	}
	for _, lane := range lanes {
		f.openLane(lane)
	}
	var out []any
	for _, tk := range plan {
		out = append(out, pyjson.M("task", tk.id, "lane", tk.lane, "lane_commit", orNone(commits[tk.id])))
	}
	return out
}

func laneTests(plan []task) *pyjson.Map {
	found := pyjson.NewMap()
	for _, tk := range plan {
		found.SetDefault(tk.lane, []any{})
		if tk.kind == "test" {
			var names []string
			for _, pair := range tk.files {
				names = append(names, pair[0])
			}
			sort.Strings(names)
			found.Set(tk.lane, append(pyjson.List(found.Get(tk.lane)), toAny(names)...))
		}
	}
	return found
}

func (f *fixture) join(tasks []any, testFiles *pyjson.Map) {
	f.A.Update(pyjson.M("op", "join", "tasks", tasks, "test_files", testFiles, "folders", f.folders, "branches", f.branches))
}

// python runs the harness with A (as setup, or as the Python side).
func (f *fixture) python() string {
	cmd := exec.Command("python3", "-I", "-c", harness, filepath.Join(repoRoot(f.t), "skills", "build", "scripts"), pyjson.Dumps(f.A))
	out, err := cmd.Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			f.t.Fatalf("python failed: %v\n%s", err, exit.Stderr)
		}
		f.t.Fatal(err)
	}
	return string(out)
}

// snapshot is what a run leaves: refs, worktrees, each worktree's status, and every file under the root but Git's own folder.
func (f *fixture) snapshot() string {
	var b strings.Builder
	b.WriteString(f.must(f.project, "for-each-ref", "--format=%(refname) %(objectname)"))
	list := f.must(f.project, "worktree", "list", "--porcelain")
	b.WriteString(list)
	for _, line := range strings.Split(list, "\n") {
		if path, ok := strings.CutPrefix(line, "worktree "); ok {
			if _, err := os.Stat(path); err == nil {
				out, _ := f.git(path, "status", "--porcelain", "--untracked-files=all")
				b.WriteString("status " + path + ":\n" + out)
			}
		}
	}
	gitDir := filepath.Join(f.project, ".git")
	_ = filepath.WalkDir(f.root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			b.WriteString("error " + err.Error() + "\n")
			return nil
		}
		if path == gitDir || (d.IsDir() && d.Name() == ".git") {
			return filepath.SkipDir
		}
		info, _ := os.Lstat(path)
		fmt.Fprintf(&b, "%s %v", path, info.Mode().Type())
		if info.Mode().IsRegular() {
			data, _ := os.ReadFile(path)
			fmt.Fprintf(&b, " %q", data)
		}
		b.WriteString("\n")
		return nil
	})
	return b.String()
}

func setupEnv(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not here")
	}
	var err error
	if realGit, err = exec.LookPath("git"); err != nil {
		t.Skip("git is not here")
	}
	for k, v := range map[string]string{
		"GIT_CONFIG_GLOBAL": "/dev/null", "GIT_CONFIG_NOSYSTEM": "1", "GIT_AUTHOR_NAME": "t", "GIT_AUTHOR_EMAIL": "t@example.com",
		"GIT_COMMITTER_NAME": "t", "GIT_COMMITTER_EMAIL": "t@example.com", "GIT_AUTHOR_DATE": "2026-01-02T03:04:05+00:00",
		"GIT_COMMITTER_DATE": "2026-01-02T03:04:05+00:00", "MACH_GITLOG": "",
	} {
		t.Setenv(k, v)
	}
}

// parity runs one scenario on both sides and compares everything.
func parity(t *testing.T, setup func(f *fixture)) {
	t.Helper()
	setupEnv(t)
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	shim := filepath.Join(base, "shim")
	if err := os.MkdirAll(shim, 0o755); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\n{ printf '%s' \"$(pwd -P)\"; for a in \"$@\"; do printf ' [%s]' \"$a\"; done; printf ' index=%s\\n' \"${GIT_INDEX_FILE-}\"; } >> \"$MACH_GITLOG\"\nexec " +
		realGit + " \"$@\"\n"
	if err := os.WriteFile(filepath.Join(shim, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	path := os.Getenv("PATH")
	var answers, logs, snaps [2]string
	for side := 0; side < 2; side++ {
		root := filepath.Join(base, "w")
		_ = os.RemoveAll(root)
		if err := os.MkdirAll(root, 0o755); err != nil {
			t.Fatal(err)
		}
		f := newFixture(t, root)
		setup(f)
		logFile := filepath.Join(base, fmt.Sprintf("git-%d.log", side))
		os.Setenv("PATH", shim+":"+path)
		os.Setenv("MACH_GITLOG", logFile)
		if side == 0 {
			answers[0] = f.python()
		} else {
			answers[1] = goAnswer(f.A)
		}
		os.Setenv("PATH", path)
		os.Setenv("MACH_GITLOG", "")
		data, _ := os.ReadFile(logFile)
		logs[side] = string(data)
		snaps[side] = f.snapshot()
	}
	same(t, "answer", answers[0], answers[1])
	same(t, "git commands", logs[0], logs[1])
	same(t, "what was left", snaps[0], snaps[1])
	if testing.Verbose() {
		t.Logf("answer: %s", answers[0])
	}
}

func same(t *testing.T, what, want, got string) {
	t.Helper()
	if want == got {
		return
	}
	wl, gl := strings.Split(want, "\n"), strings.Split(got, "\n")
	for i := 0; i < max(len(wl), len(gl)); i++ {
		w, g := "", ""
		if i < len(wl) {
			w = wl[i]
		}
		if i < len(gl) {
			g = gl[i]
		}
		if w != g {
			t.Errorf("%s differs at line %d:\npython: %s\n    go: %s", what, i+1, w, g)
			return
		}
	}
}
