package build

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"mach/station/internal/pyjson"
)

// Committing a task, its scope and secrets gates, taking a task, recovering an interrupted step and counting refused tries,
// on a real cell, against build.py: Python first, then Go on the same project put back as it was.

const commitPlan = "# Plan\n\n## Tasks\n\n- [ ] T01 [test] Table test (FR-01) — `tests/test_a.py`\n- [ ] T02 [impl] Service (FR-01, after T01) — `app/a.py`\n" +
	"- [ ] T03 [docs] Docs (FR-02)\n"

const commitState = `{"loop": 1, "suite": "red", "test_cmd": "true", "test_files": ["tests/test_old.py"], "tasks": [
 {"id": "T01", "kind": "test", "text": "Table test (FR-01)", "files": ["tests/test_a.py"], "status": "pending"},
 {"id": "T02", "kind": "impl", "text": "Service (FR-01, after T01)", "files": ["app/a.py"], "status": "pending", "installs": [{"changed": ["package.json"]}]},
 {"id": "T03", "kind": "docs", "text": "Docs (FR-02)", "files": [], "status": "pending"}],
 "whole_suite": {"runs": 1}, "test_time": {"focused_runs": 2}, "started_at": "2026-12-04T09:00:00+00:00"}`

func commitProject(t *testing.T) string {
	dir := folderWith(t, map[string]string{
		".gitignore": ".factory/\n", "tests/test_old.py": "x = 1\n", "app/__init__.py": "", "README.md": "# r\n", "package.json": "{}\n",
		"docs/adr/0001-x.md": "# ADR\n", "bin.dat": "a\x00b",
		".factory/config.json":             `{"adr": {"dir": "docs/adr"}}`,
		".factory/worktrees/T-1/cell.json": `{"ticket_id": "T-1", "slice_id": "SLICE-1", "stage": "building"}`,
		".factory/worktrees/T-1/plan.md":   commitPlan, ".factory/worktrees/T-1/build.json": commitState,
	})
	gitInit(t, dir)
	return dir
}

func resetCommit(t *testing.T, dir, head string) {
	t.Helper()
	for _, args := range [][]string{{"reset", "-q", "--hard", head}, {"clean", "-qfdx", "-e", ".factory"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	root := filepath.Join(dir, ".factory/worktrees/T-1")
	_ = os.WriteFile(filepath.Join(root, "plan.md"), []byte(commitPlan), 0o644)
	_ = os.WriteFile(filepath.Join(root, "build.json"), []byte(commitState), 0o644)
	_ = os.Remove(filepath.Join(root, "lifecycle.jsonl"))
}

// lifecycleRecords is each lifecycle record's type and data (the moments differ between two runs).
func lifecycleRecords(t *testing.T, dir string) []any {
	text, _ := os.ReadFile(filepath.Join(dir, ".factory/worktrees/T-1/lifecycle.jsonl"))
	out := []any{}
	for _, line := range strings.Split(strings.TrimSpace(string(text)), "\n") {
		if line == "" {
			continue
		}
		record := mapOf(t, line)
		out = append(out, []any{record.Get("type"), record.Get("data")})
	}
	return out
}

func gitOut(t *testing.T, dir string, args ...string) string {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, _ := cmd.Output()
	return string(out)
}

func TestCommittingATaskIsPythons(t *testing.T) {
	fixedNow(t)
	for k, v := range map[string]string{"GIT_AUTHOR_DATE": "2026-12-04T10:30:00Z", "GIT_COMMITTER_DATE": "2026-12-04T10:30:00Z", "GIT_AUTHOR_NAME": "t",
		"GIT_AUTHOR_EMAIL": "t@example.com", "GIT_COMMITTER_NAME": "t", "GIT_COMMITTER_EMAIL": "t@example.com"} {
		t.Setenv(k, v)
	}
	dir := commitProject(t)
	head := strings.TrimSpace(gitOut(t, dir, "rev-parse", "HEAD"))
	secret := "AKIA" + "Q3XZ7RLM2PWT9KDV"
	input := map[string]any{"dir": dir, "secret": secret}
	py := pyAnswer(t, pyFixedNow+pyRefusal+`
import argparse, io, contextlib, subprocess
d = Path(data["dir"])
def args(**given):
    return argparse.Namespace(**{k: given.get(k) for k in ("amend_test", "allow_extra", "not_a_secret")})
def put(name, text):
    (d / name).parent.mkdir(parents=True, exist_ok=True)
    (d / name).write_text(text)
def cell():
    return build.Cell(d, "T-1")
res = []
c = cell()
t1, t2, t3 = c.state["tasks"]
scopes = [(t1, [], args()), (t1, [".claude/settings.json"], args()), (t1, ["docs/adr/0001-x.md"], args()), (t2, ["tests/test_old.py", "app/a.py"], args()),
          (t2, ["tests/test_old.py", "app/a.py"], args(amend_test="the test was wrong")), (t2, ["app/a.py", "README.md", "package.json"], args()),
          (t2, ["app/a.py", "README.md"], args(allow_extra="needed")), (t3, ["README.md", "x.md"], args())]
for task, files, given in scopes:
    res.append(outcome(lambda: build.check_scope(c, task, files, given)))
put("app/a.py", "def a():\n    return 1\n")
put("app/key.py", "KEY = '" + data["secret"] + "'\n")
put("README.md", "# r\nmore\n")
os.symlink("README.md", d / "link.md")
res.append(build.pending_diff(c, ["app/a.py", "app/key.py", "README.md", "bin.dat", "link.md", "gone.py"]))
res.append(outcome(lambda: build.check_secrets(c, t2, ["app/a.py", "app/key.py"], args())))
res.append(outcome(lambda: build.check_secrets(c, t2, ["app/a.py", "app/key.py"], args(not_a_secret="key " + data["secret"]))))
res.append(outcome(lambda: build.check_secrets(c, t2, ["app/a.py", "app/key.py"], args(not_a_secret="a fake key for a test"))))
res.append(c.state["deviations"])
os.remove(d / "app/key.py"); os.remove(d / "link.md")
c = cell()
res += [outcome(lambda: build.take(c, "T02", "green")), outcome(lambda: build.take(c, "T01", "green")), outcome(lambda: build.take(c, "T09", "red")),
        outcome(lambda: build.take(c, "T01", "red")["id"])]
put("tests/test_a.py", "def test_a():\n    pass\n")
c = cell()
with contextlib.redirect_stdout(io.StringIO()) as printed:
    build.complete(c, c.state["tasks"][0], ["tests/test_a.py"], {"exit_code": 1, "seconds": 0.5, "scope": "new tests only", "command": "x"}, "Seen failing.")
res += [printed.getvalue(), build.task_message(c, c.state["tasks"][1])]
# a step that stopped after its commit: T02 committed by hand with the station's own message
c = cell()
put("app/a.py", "def a():\n    return 2\n")
subprocess.run(["git", "add", "app/a.py"], cwd=d); subprocess.run(["git", "commit", "-q", "-m", build.task_message(c, c.state["tasks"][1])], cwd=d)
res += [build.reached_by_recovery(c, "T03", "green"), build.reached_by_recovery(cell(), "T02", "green"), build.recover_interrupted(cell())]
c = cell()
with contextlib.redirect_stdout(io.StringIO()) as printed:
    build.recovered_answer(c, c.state["tasks"][1])
res.append(printed.getvalue())
# refused tries
c = cell()
task = c.state["tasks"][2]
for code in ("tests-failed", "suite-time-limit", "tests-failed", "tests-failed", "tests-failed"):
    exc = build.refused_attempt(c, task, build.BuildError("T03: the tests failed.\nthe output", code=code))
    res.append([exc.code, str(exc)])
res += [json.loads((c.root / "build.json").read_text()), (c.root / "plan.md").read_text(),
        subprocess.run(["git", "log", "--format=%H %s"], cwd=d, capture_output=True, text=True).stdout]
res.append([[r["type"], r["data"]] for r in map(json.loads, (c.root / "lifecycle.jsonl").read_text().splitlines())])
out(res)
`, input)
	resetCommit(t, dir, head)

	argsWith := func(amend, extra, secret string) *Args {
		a := &Args{}
		if amend != "" {
			a.AmendTest = &amend
		}
		if extra != "" {
			a.AllowExtra = &extra
		}
		if secret != "" {
			a.NotASecret = &secret
		}
		return a
	}
	put := func(name, text string) {
		_ = os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755)
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cellNow := func() *Cell {
		c, err := NewCell(dir, "T-1")
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	var got []any
	c := cellNow()
	tasks := c.Tasks()
	t1, t2, t3 := tasks[0], tasks[1], tasks[2]
	type scope struct {
		task  *pyjson.Map
		files []string
		args  *Args
	}
	for _, s := range []scope{{t1, []string{}, argsWith("", "", "")}, {t1, []string{".claude/settings.json"}, argsWith("", "", "")},
		{t1, []string{"docs/adr/0001-x.md"}, argsWith("", "", "")}, {t2, []string{"tests/test_old.py", "app/a.py"}, argsWith("", "", "")},
		{t2, []string{"tests/test_old.py", "app/a.py"}, argsWith("the test was wrong", "", "")}, {t2, []string{"app/a.py", "README.md", "package.json"}, argsWith("", "", "")},
		{t2, []string{"app/a.py", "README.md"}, argsWith("", "needed", "")}, {t3, []string{"README.md", "x.md"}, argsWith("", "", "")}} {
		got = append(got, refusalOf(nil, CheckScope(c, s.task, s.files, s.args)))
	}
	put("app/a.py", "def a():\n    return 1\n")
	put("app/key.py", "KEY = '"+secret+"'\n")
	put("README.md", "# r\nmore\n")
	if err := os.Symlink("README.md", filepath.Join(dir, "link.md")); err != nil {
		t.Fatal(err)
	}
	got = append(got, PendingDiff(c, []string{"app/a.py", "app/key.py", "README.md", "bin.dat", "link.md", "gone.py"}))
	got = append(got, refusalOf(nil, CheckSecrets(c, t2, []string{"app/a.py", "app/key.py"}, argsWith("", "", ""))))
	got = append(got, refusalOf(nil, CheckSecrets(c, t2, []string{"app/a.py", "app/key.py"}, argsWith("", "", "key "+secret))))
	got = append(got, refusalOf(nil, CheckSecrets(c, t2, []string{"app/a.py", "app/key.py"}, argsWith("", "", "a fake key for a test"))))
	got = append(got, c.State.Get("deviations"))
	_ = os.Remove(filepath.Join(dir, "app/key.py"))
	_ = os.Remove(filepath.Join(dir, "link.md"))
	c = cellNow()
	for _, call := range [][2]string{{"T02", "green"}, {"T01", "green"}, {"T09", "red"}} {
		task, err := Take(c, call[0], call[1])
		got = append(got, refusalOf(task, err))
	}
	task, err := Take(c, "T01", "red")
	if err != nil {
		t.Fatal(err)
	}
	got = append(got, task.Get("id"))
	put("tests/test_a.py", "def test_a():\n    pass\n")
	c = cellNow()
	var completeErr error
	printed, _ := capture(func() {
		completeErr = Complete(c, c.Tasks()[0], []string{"tests/test_a.py"}, mapOf(t, `{"exit_code": 1, "seconds": 0.5, "scope": "new tests only", "command": "x"}`), "Seen failing.")
	})
	if completeErr != nil {
		t.Fatal(completeErr)
	}
	got = append(got, printed, TaskMessage(c, c.Tasks()[1]))
	c = cellNow()
	put("app/a.py", "def a():\n    return 2\n")
	gitOut(t, dir, "add", "app/a.py")
	gitOut(t, dir, "commit", "-q", "-m", TaskMessage(c, c.Tasks()[1]))
	r1, _ := ReachedByRecovery(c, "T03", "green")
	r2, _ := ReachedByRecovery(cellNow(), "T02", "green")
	r3, _ := RecoverInterrupted(cellNow(), "next")
	got = append(got, mapOrNil(r1), mapOrNil(r2), mapOrNil(r3))
	c = cellNow()
	printed, _ = capture(func() { RecoveredAnswer(c, c.Tasks()[1]) })
	got = append(got, printed)
	c = cellNow()
	task = c.Tasks()[2]
	for _, code := range []string{"tests-failed", "suite-time-limit", "tests-failed", "tests-failed", "tests-failed"} {
		exc := RefusedAttempt(c, task, &BuildError{Message: "T03: the tests failed.\nthe output", Code: code}).(*BuildError)
		got = append(got, []any{exc.Code, exc.Message})
	}
	disk := mustLoads(t, string(must(os.ReadFile(filepath.Join(c.Root, "build.json")))))
	got = append(got, disk, string(must(os.ReadFile(filepath.Join(c.Root, "plan.md")))), gitOut(t, dir, "log", "--format=%H %s"), lifecycleRecords(t, dir))
	same(t, "check_scope, pending_diff, check_secrets, take, complete, recovery, refused_attempt", got, py)
	for _, want := range []string{"secret-candidate", "secret-in-reason", "not-a-secret", "step-recovered", "has now been refused 3 times", "frozen-tests"} {
		if !strings.Contains(py, want) {
			t.Errorf("never reached %s", want)
		}
	}
}

func must(b []byte, err error) []byte {
	if err != nil {
		panic(err)
	}
	return b
}
