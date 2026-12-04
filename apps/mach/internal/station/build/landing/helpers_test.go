package landing

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"mach/internal/proc"
	"mach/internal/station/build/core"
	"mach/internal/testkit"
	"mach/internal/workspace"
)

// The scene of tests/test_landing.py: a project with real Git, the ticket's sparse working copy on feature/LOCAL-001,
// and one sparse working copy per lane on mach-lane/LOCAL-001/<lane>, each lane committing one commit per task with
// the station's message shape. The joined history is compared with a sequential build of the same plan made in
// another working copy: one commit per task, in plan order, with the same messages and the same trees.

const (
	ticket     = "LOCAL-001"
	joinBranch = "mach-lane/" + ticket + "/join"
	keptPrefix = "refs/mach/lanes-set-aside/" + ticket
)

var prefix = map[string]string{"test": "test", "impl": "feat", "docs": "docs"}

type planned struct {
	task, lane, kind, what string
	files                  map[string]string
}

func testOf(name, module, value string) string {
	return fmt.Sprintf("import unittest\nfrom app.%s import %s\n\n# FR-01\nclass T(unittest.TestCase):\n    def test_%s(self):\n        self.assertEqual(%s(), '%s')\n",
		module, module, name, module, value)
}

func implOf(module, value string) string {
	return fmt.Sprintf("def %s():\n    return '%s'\n", module, value)
}

// two independent pairs, interleaved in plan order: lane L1 is T01 and T03, lane L2 is T02 and T04.
var two = []planned{
	{"T01", "L1", "test", "Alpha rules", map[string]string{"tests/test_alpha.py": testOf("alpha", "alpha", "a")}},
	{"T02", "L2", "test", "Beta rules", map[string]string{"tests/test_beta.py": testOf("beta", "beta", "b")}},
	{"T03", "L1", "impl", "Alpha", map[string]string{"app/alpha.py": implOf("alpha", "a")}},
	{"T04", "L2", "impl", "Beta", map[string]string{"app/beta.py": implOf("beta", "b")}},
}

var three = append(slices.Clone(two),
	planned{"T05", "L3", "test", "Gamma rules", map[string]string{"tests/test_gamma.py": testOf("gamma", "gamma", "c")}},
	planned{"T06", "L1", "docs", "Describe alpha", map[string]string{"docs/alpha.md": "# Alpha\n"}},
	planned{"T07", "L3", "impl", "Gamma", map[string]string{"app/gamma.py": implOf("gamma", "c")}},
)

// crash is the process dying at a chosen Git call: nothing below it runs, nothing catches it.
type crash struct{ what string }

// crashing is a Runner that dies before or after the call when picks ("before", "after" or ""), given the call and
// how many calls of that Git command (or of that `git worktree` subcommand) so far, this one included.
func crashing(when func(args []string, n int) string) Runner {
	counts := map[string]int{}
	return func(ctx context.Context, dir string, env []string, input *string, args ...string) proc.Result {
		key := args[0]
		if key == "worktree" {
			key = strings.Join(args[:2], " ")
		}
		counts[key]++
		moment := when(args, counts[key])
		if moment == "before" {
			panic(crash{strings.Join(args, " ")})
		}
		done := RunGit(ctx, dir, env, input, args...)
		if moment == "after" {
			panic(crash{strings.Join(args, " ")})
		}
		return done
	}
}

// crashes runs f and reports whether it died with a crash.
func crashes(f func()) (died bool) {
	defer func() {
		if r := recover(); r != nil {
			if _, ok := r.(crash); !ok {
				panic(r)
			}
			died = true
		}
	}()
	f()
	return false
}

type scene struct {
	t        *testing.T
	p        *testkit.Project
	ctx      context.Context
	cellRoot string
	cell     string
	fork     string
	joinRepo string
	folders  map[string]string
	branches map[string]string
}

func newScene(t *testing.T) *scene {
	t.Helper()
	p := testkit.New(t)
	s := &scene{t: t, p: p, ctx: context.Background(), folders: map[string]string{}, branches: map[string]string{}}
	for name, body := range map[string]string{".gitignore": ".factory/\n__pycache__/\n", "app/__init__.py": "", "app/plugins/__init__.py": "",
		"tests/__init__.py": "", "tests/test_base.py": "import unittest\n\nclass B(unittest.TestCase):\n    def test_ok(self):\n        self.assertTrue(True)\n",
		".claude/settings.json": "{}\n"} {
		p.Write(name, body)
	}
	p.Commit("work")
	s.cellRoot = p.Path(".factory", "worktrees", ticket)
	s.cell = filepath.Join(s.cellRoot, "repo")
	if err := workspace.Create(s.ctx, p.Dir, s.cell, "feature/"+ticket, ""); err != nil {
		t.Fatal(err)
	}
	s.fork = s.head(s.cell, "HEAD")
	s.joinRepo = filepath.Join(s.cellRoot, "lanes", "join", "repo")
	return s
}

func (s *scene) git(dir string, args ...string) proc.Result {
	return RunGit(s.ctx, dir, nil, nil, args...)
}

func (s *scene) head(dir, rev string) string {
	return strings.TrimSpace(s.git(dir, "rev-parse", rev).Stdout)
}

func put(t *testing.T, folder string, files map[string]string) {
	t.Helper()
	for name, body := range files {
		path := filepath.Join(folder, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func message(task, kind, what string) string {
	return fmt.Sprintf("%s(SLICE-001): %s %s [%s]", prefix[kind], task, what, ticket)
}

func (s *scene) openLane(lane string) string {
	s.t.Helper()
	if _, ok := s.folders[lane]; !ok {
		branch := "mach-lane/" + ticket + "/" + lane
		folder := filepath.Join(s.cellRoot, "lanes", lane, "repo")
		s.p.Git("branch", branch, s.fork)
		if err := workspace.Create(s.ctx, s.p.Dir, folder, branch, ""); err != nil {
			s.t.Fatal(err)
		}
		s.folders[lane], s.branches[lane] = folder, branch
	}
	return s.folders[lane]
}

func (s *scene) commitTask(folder, task, kind, what string, files map[string]string) string {
	s.t.Helper()
	put(s.t, folder, files)
	s.p.GitIn(folder, "add", "-A")
	s.p.GitIn(folder, "commit", "-q", "-m", message(task, kind, what))
	return s.head(folder, "HEAD")
}

// buildLanes builds each lane's tasks in its own working copy (lanes taken in finishOrder, a whole lane at a time), and
// returns the tasks in plan order as the station hands them to landing.
func (s *scene) buildLanes(plan []planned, finishOrder []string, skip ...string) []Task {
	s.t.Helper()
	var lanes []string
	for _, item := range plan {
		if !slices.Contains(lanes, item.lane) {
			lanes = append(lanes, item.lane)
		}
	}
	if finishOrder == nil {
		finishOrder = lanes
	}
	commits := map[string]string{}
	for _, lane := range finishOrder {
		folder := s.openLane(lane)
		for _, item := range plan {
			if item.lane == lane && !slices.Contains(skip, item.task) {
				commits[item.task] = s.commitTask(folder, item.task, item.kind, item.what, item.files)
			}
		}
	}
	for _, lane := range lanes {
		s.openLane(lane)
	}
	var tasks []Task
	for _, item := range plan {
		tasks = append(tasks, Task{Task: item.task, Lane: item.lane, LaneCommit: commits[item.task]})
	}
	return tasks
}

func laneTests(plan []planned) map[string][]string {
	found := map[string][]string{}
	for _, item := range plan {
		if _, ok := found[item.lane]; !ok {
			found[item.lane] = []string{}
		}
		if item.kind == "test" {
			var names []string
			for name := range item.files {
				names = append(names, name)
			}
			slices.Sort(names)
			found[item.lane] = append(found[item.lane], names...)
		}
	}
	return found
}

// suite is a stand-in for the project's test command, judging the files as the Python tests' unittest suite would:
// a test file of testOf fails without its module; a plugin test fails unless its plugin is the only one.
func suite(_ context.Context, folder string) (*core.Result, error) {
	var failing []string
	plugins, _ := filepath.Glob(filepath.Join(folder, "app", "plugins", "*.py"))
	var names []string
	for _, p := range plugins {
		if base := filepath.Base(p); base != "__init__.py" {
			names = append(names, base)
		}
	}
	tests, _ := filepath.Glob(filepath.Join(folder, "tests", "test_*.py"))
	for _, path := range tests {
		data, _ := os.ReadFile(path)
		text := string(data)
		module := strings.TrimSuffix(filepath.Base(path), ".py")
		for _, name := range []string{"alpha", "beta"} {
			if strings.Contains(text, "test_only_"+name) && !slices.Equal(names, []string{name + ".py"}) {
				failing = append(failing, fmt.Sprintf("FAIL: test_only_%s (tests.%s.T.test_only_%s)", name, module, name))
			}
		}
		if _, m, ok := strings.Cut(text, "from app."); ok {
			m, _, _ = strings.Cut(m, " ")
			if _, err := os.Stat(filepath.Join(folder, "app", m+".py")); err != nil {
				failing = append(failing, fmt.Sprintf("ERROR: test_%s (tests.%s.T.test_%s)", m, module, m))
			}
		}
	}
	out := "Ran some tests\n\nOK\n"
	code := 0
	if len(failing) > 0 {
		out, code = strings.Join(failing, "\n----\n")+"\n\nFAILED (failures="+fmt.Sprint(len(failing))+")\n", 1
	}
	return &core.Result{Command: "python -m unittest", ExitCode: code, Passed: code == 0, Seconds: 0.1, OutputTail: out, Output: out}, nil
}

type joinOptions struct {
	git       Runner
	make      func(ctx context.Context, project, repo, branch string) error
	runSuite  func(ctx context.Context, folder string) (*core.Result, error)
	moveOnRed bool
}

func (s *scene) join(tasks []Task, testFiles map[string][]string, o joinOptions) *Result {
	s.t.Helper()
	if o.runSuite == nil {
		o.runSuite = suite
	}
	l := &Lander{Git: o.git, MakeWorktree: o.make, Clock: s.p.Now}
	r, err := l.JoinLanes(s.ctx, Join{Project: s.p.Dir, Checkout: s.cell, JoinRepo: s.joinRepo, JoinBranch: joinBranch, Fork: s.fork,
		Tasks: tasks, TestFiles: testFiles, RunSuite: o.runSuite, LaneFolders: s.folders, LaneBranches: s.branches, MoveOnRed: o.moveOnRed,
		KeepRef: func(lane string) string { return keptPrefix + "/" + lane + "/1" }})
	if err != nil {
		s.t.Fatal(err)
	}
	return r
}

type entry struct {
	message string
	tree    string
	parents int
}

// history is each commit since the fork point (or since), oldest first.
func (s *scene) history(folder, since string) []entry {
	if since == "" {
		since = s.fork
	}
	var out []entry
	for _, sha := range strings.Fields(s.git(folder, "log", "--reverse", "--format=%H", since+"..HEAD").Stdout) {
		out = append(out, entry{strings.TrimSpace(s.git(folder, "log", "-1", "--format=%B", sha).Stdout), s.head(folder, sha+"^{tree}"),
			len(strings.Fields(s.git(folder, "rev-list", "--parents", "-n", "1", sha).Stdout)) - 1})
	}
	return out
}

// sequential is the same plan built one task after another, in plan order, from the fork point: what landing must equal.
func (s *scene) sequential(plan []planned, skip ...string) []entry {
	s.t.Helper()
	folder := filepath.Join(filepath.Dir(s.p.Dir), "sequential")
	s.p.Git("worktree", "add", "-q", "-b", "sequential", folder, s.fork)
	for _, item := range plan {
		if !slices.Contains(skip, item.task) {
			s.commitTask(folder, item.task, item.kind, item.what, item.files)
		}
	}
	found := s.history(folder, "")
	s.p.Git("worktree", "remove", "--force", folder)
	s.p.Git("branch", "-D", "sequential")
	return found
}

func (s *scene) worktrees() []string {
	var out []string
	for _, line := range strings.Split(s.git(s.p.Dir, "worktree", "list", "--porcelain").Stdout, "\n") {
		if path, ok := strings.CutPrefix(line, "worktree "); ok {
			out = append(out, path)
		}
	}
	slices.Sort(out)
	return out
}

func (s *scene) branchList() []string {
	out := strings.Fields(s.git(s.p.Dir, "for-each-ref", "--format=%(refname:short)", "refs/heads").Stdout)
	slices.Sort(out)
	return out
}

func sorted(items ...string) []string {
	out := slices.Clone(items)
	slices.Sort(out)
	return out
}

func (s *scene) assertClean() {
	s.t.Helper()
	same(s.t, "worktrees", s.worktrees(), sorted(s.p.Dir, s.cell))
	same(s.t, "branches", s.branchList(), []string{"feature/" + ticket, "main"})
	if exists(s.joinRepo) {
		s.t.Error("the join's working copy is still there")
	}
	for _, folder := range s.folders {
		if exists(folder) {
			s.t.Errorf("%s is still there", folder)
		}
	}
}

func (s *scene) assertUntouched() {
	s.t.Helper()
	same(s.t, "head", s.head(s.cell, "HEAD"), s.fork)
	same(s.t, "status", s.git(s.cell, "status", "--porcelain").Stdout, "")
}

func same(t *testing.T, what string, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s:\n got %#v\nwant %#v", what, got, want)
	}
}

func tasksOf(r *Result) []string {
	var out []string
	for _, item := range r.Landed {
		out = append(out, item.Task)
	}
	return out
}

func lanesOf(r *Result) []string {
	var out []string
	for _, item := range r.SetAside {
		out = append(out, item.Lane)
	}
	return out
}

func str(s *string) string {
	if s == nil {
		return "<nil>"
	}
	return *s
}
