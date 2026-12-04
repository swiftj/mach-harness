package build

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"mach/station/internal/pyjson"
)

// Part A's functions that run the project's commands, against build.py: the same steps on the same checkout, Python first,
// then Go after the checkout is put back as it was. Time is fixed in both (time.monotonic, now()).

const runsTestBase = "import unittest\n\nclass B(unittest.TestCase):\n    def test_ok(self):\n        self.assertTrue(True)\n"

// runsProject is a Git checkout with a passing Python test, a Go module, stand-in runners in bin/ (go, pytest, flaky), and a
// counter folder outside it for the flaky suite.
func runsProject(t *testing.T) (dir, bin, counter string) {
	root := folderWith(t, map[string]string{
		"repo/tests/test_base.py": runsTestBase, "repo/tests/test_other.py": runsTestBase, "repo/go.mod": "module example.com/m\n",
		"repo/pkg/a_test.go": "package pkg\n", "repo/package.json": "{}\n", "repo/.gitignore": ".installed\n__pycache__/\n*.xml\n",
		"bin/go": "#!/bin/sh\necho \"ok  example.com/m/pkg 0.01s\"\n",
		"bin/pytest": "#!/bin/sh\nfor a in \"$@\"; do case \"$a\" in --junitxml=*) f=\"${a#--junitxml=}\"; " +
			"printf '<testsuites><testsuite><testcase classname=\"tests.test_base.B\" time=\"0.25\"/><testcase classname=\"tests.test_other.B\" time=\"1.5\" file=\"tests/test_other.py\"/></testsuite></testsuites>' > \"$f\"; " +
			"echo \"- generated xml file: $f -\";; esac; done\necho '2 passed'\n",
		"bin/flaky": "#!/bin/sh\nc=\"$COUNTER/n\"\nif [ -f \"$c\" ]; then echo 'Ran 2 tests'; echo OK; exit 0; fi\ntouch \"$c\"\n" +
			"echo 'FAILED tests/test_other.py::B::test_ok - boom'\nexit 1\n",
		"bin/ownfail":   "#!/bin/sh\necho 'FAILED tests/test_base.py::B::test_ok - mine'\nexit 1\n",
		"bin/notfound":  "#!/bin/sh\necho 'sh: 1: vitest: not found'\nexit 127\n",
		"counter/.keep": "",
	})
	for _, name := range []string{"go", "pytest", "flaky", "ownfail", "notfound"} {
		if err := os.Chmod(filepath.Join(root, "bin", name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	dir = filepath.Join(root, "repo")
	gitInit(t, dir)
	return dir, filepath.Join(root, "bin"), filepath.Join(root, "counter")
}

// resetRuns puts the checkout and the counter back as runsProject made them.
func resetRuns(t *testing.T, dir, counter string) {
	t.Helper()
	for _, args := range [][]string{{"checkout", "-q", "--", "."}, {"clean", "-qfdx"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	_ = os.Remove(filepath.Join(counter, "n"))
	for _, name := range []string{"build.json", "lifecycle.jsonl", "suite-report.xml"} {
		_ = os.Remove(filepath.Join(dir, name))
	}
}

// refusalOf is a step's outcome as the tests compare it: the value, or ["refused", code, message].
func refusalOf(value any, err error) any {
	if err != nil {
		if b, ok := AsBuildError(err); ok {
			return []any{"refused", b.Code, b.Message}
		}
		return []any{"error", err.Error()}
	}
	if m, ok := value.(*pyjson.Map); ok && m == nil {
		return nil
	}
	return value
}

const pyRefusal = `
def outcome(run):
    try:
        return run()
    except build.BuildError as exc:
        return ["refused", exc.code, str(exc)]
`

func TestRunsArePythons(t *testing.T) {
	fixedNow(t)
	savedClock := Monotonic
	Monotonic = func() float64 { return 0 }
	defer func() { Monotonic = savedClock }()
	dir, bin, counter := runsProject(t)
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	t.Setenv("COUNTER", counter)
	inode, _ := statIno(filepath.Join(dir, ".git"))

	py := pyAnswer(t, pyFixedNow+pyRefusal+`
import time
time.monotonic = lambda: 0.0
res = []
d = data["dir"]
base = {"baseline_run": {"passed": True}}
# the setup command
cell = FakeCell(d, {}, {"setup_cmd": "sh -c 'echo installed > .installed'"})
res += [build.ensure_setup(cell), build.ensure_setup(cell), outcome(lambda: build.ensure_setup(cell, force=True))]
cell.state["setup_cmd"] = "sh -c 'echo nope; exit 3'"
res += [outcome(lambda: build.ensure_setup(cell)), outcome(lambda: build.ensure_setup(cell, at_start=True))]
cell.state["setup_cmd"] = "no-such-tool x"
res += [outcome(lambda: build.ensure_setup(cell)), cell.state]
# the Python runner: calibration, one test at a time, this task's tests
cell = FakeCell(d, {}, dict(base, test_cmd="python3 -m unittest discover -s tests"))
res += [build.calibrate_kind(cell, "python"), cell.state]
Path(d, "tests/test_base.py").write_text(data["changed"])
res += [build.tests_of_this_task(cell, ["tests/test_base.py"]), build.run_this_tasks_tests(cell, ["tests/test_base.py"]),
        build.tests_of_this_task(cell, ["tests/test_base.py", "app.py"]), build.one_test_command(cell, "tests/test_base.py", "B.test_ok")]
# another runner: go, through a stand-in
cell = FakeCell(d, {}, dict(base, test_file_cmd="python3 -m unittest {files}"))
res += [build.runner_check(cell, "go"), build.focused_plan(cell, ["pkg/a_test.go", "tests/test_base.py", "README.md"], strict=False)]
plan, _ = build.focused_plan(cell, ["pkg/a_test.go", "tests/test_base.py"], strict=False)
res += [build.run_focused(cell, plan), build.focused_plan(cell, ["pkg/a_test.go", "go.mod"], strict=True), cell.state]
# the whole suite: a flaky failure outside the ticket, one in its own file, a checkout not set up, the time limit
cell = FakeCell(d, {}, {"test_cmd": "flaky", "test_files": ["tests/test_base.py"], "loop": 2})
res += [outcome(lambda: build.run_suite_to_pass(cell, "green", {"id": "T02"})), cell.state]
cell = FakeCell(d, {}, {"test_cmd": "ownfail", "test_files": ["tests/test_base.py"]})
res.append(outcome(lambda: build.run_suite_to_pass(cell, "done", {"id": "T03"})))
for command in ("notfound", "no-such-runner -q"):
    cell = FakeCell(d, {}, {"test_cmd": command})
    res.append(outcome(lambda: build.baseline_run(cell)))
cell = FakeCell(d, {"audit": {"timeouts": {"test": 1}}}, {"test_cmd": "sleep 3"})
res.append(outcome(lambda: build.baseline_run(cell)))
cell = FakeCell(d, {}, {"tasks": [{"id": "T1"}]})
res.append(outcome(lambda: build.run_tests(cell)))
# a run with the runner's own report, and a checkpoint with the heavy tier
cell = FakeCell(d, {"build": {"heavy_tests": ["tests/test_other.py"]}}, {"test_cmd": "pytest -q"})
res += [build.run_tests(cell), cell.state]
cell = FakeCell(d, {"build": {"heavy_tests": ["tests/test_other.py"], "suite": "every-task"}},
                dict(base, test_cmd="pytest -q", tasks=[{"id": "T01", "status": "pending", "files": ["app.py"]}]))
res += [outcome(lambda: build.judge_step(cell, "green", cell.state["tasks"][0], ["app.py"])), cell.state]
cell = FakeCell(d, {}, dict(base, test_cmd="pytest -q", test_file_cmd="python3 -m unittest {files}", focused={"python": {"trusted": True}},
                whole_suite={"last_seconds": 100, "last_passed": True, "last_at": "2026-12-04T10:29:00+00:00"},
                tasks=[{"id": "T01", "status": "pending"}], test_files=["tests/test_base.py"]))
res += [outcome(lambda: build.judge_step(cell, "green", cell.state["tasks"][0], [])), cell.state]
# the start's runners, and the whole suite due after main
cell = FakeCell(d, {}, dict(base, test_cmd="python3 -m unittest discover -s tests"))
res += [build.runners_at_start(cell, [{"files": ["pkg/a_test.go", "tests/test_base.py", "spec/x_spec.rb"]}, {"files": None}]), cell.state]
cell = FakeCell(d, {}, dict(base, test_cmd="python3 -m unittest discover -s tests"))
res.append(build.runners_at_start(cell, [{"files": ["pkg/a_test.go"]}]))
cell = FakeCell(d, {}, {"whole_suite": {"x": 1}, "tasks": [{"id": "T1", "status": "done"}, {"id": "T2"}]})
build.mark_whole_suite_due(cell, {"merge_commit": ""})
build.mark_whole_suite_due(FakeCell(d, {}, {}), {"merge_commit": "abc"})
res += [cell.state, build.is_lane_last_step(cell, {"id": "T2"})]
cell.lane = "A"
res.append(build.is_lane_last_step(cell, {"id": "T2"}))
out(res)
`, map[string]any{"dir": dir, "changed": runsTestBase + "    def test_new(self):\n        pass\n\ndef test_free():\n    pass\n"})
	resetRuns(t, dir, counter)
	if ino, _ := statIno(filepath.Join(dir, ".git")); ino != inode {
		t.Fatal("the checkout changed")
	}

	var got []any
	base := func() *pyjson.Map { return pyjson.M("baseline_run", pyjson.M("passed", true)) }
	// the setup command
	cell := fakeCell(dir, nil, pyjson.M("setup_cmd", "sh -c 'echo installed > .installed'"))
	r1, e1 := EnsureSetup(cell, true, false, false)
	r2, e2 := EnsureSetup(cell, true, false, false)
	r3, e3 := EnsureSetup(cell, true, true, false)
	got = append(got, refusalOf(r1, e1), refusalOf(r2, e2), refusalOf(r3, e3))
	cell.State.Set("setup_cmd", "sh -c 'echo nope; exit 3'")
	r4, e4 := EnsureSetup(cell, true, false, false)
	r5, e5 := EnsureSetup(cell, true, false, true)
	cell.State.Set("setup_cmd", "no-such-tool x")
	r6, e6 := EnsureSetup(cell, true, false, false)
	got = append(got, refusalOf(r4, e4), refusalOf(r5, e5), refusalOf(r6, e6), cell.State)
	// the Python runner
	cell = fakeCell(dir, nil, base().Set("test_cmd", "python3 -m unittest discover -s tests"))
	entry, err := CalibrateKind(cell, "python")
	got = append(got, refusalOf(entry, err), cell.State)
	if err := os.WriteFile(filepath.Join(dir, "tests/test_base.py"), []byte(runsTestBase+"    def test_new(self):\n        pass\n\ndef test_free():\n    pass\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	pairs := func(list []FileTest) any {
		if list == nil {
			return nil
		}
		out := []any{}
		for _, item := range list {
			out = append(out, []any{item.File, item.Test})
		}
		return out
	}
	mine, _ := TestsOfThisTask(cell, []string{"tests/test_base.py"})
	ran, err := RunThisTasksTests(cell, []string{"tests/test_base.py"})
	other, _ := TestsOfThisTask(cell, []string{"tests/test_base.py", "app.py"})
	got = append(got, pairs(mine), refusalOf(ran, err), pairs(other), OneTestCommand(cell, "tests/test_base.py", "B.test_ok"))
	// go, through a stand-in
	cell = fakeCell(dir, nil, base().Set("test_file_cmd", "python3 -m unittest {files}"))
	check, err := RunnerCheck(cell, "go")
	got = append(got, refusalOf(check, err))
	planOf := func(plan []*pyjson.Map, why string, err error) any {
		if err != nil {
			return refusalOf(nil, err)
		}
		if plan == nil {
			return []any{nil, why}
		}
		list := []any{}
		for _, item := range plan {
			list = append(list, item)
		}
		return []any{list, why}
	}
	got = append(got, planOf(FocusedPlan(cell, []string{"pkg/a_test.go", "tests/test_base.py", "README.md"}, false)))
	plan, _, _ := FocusedPlan(cell, []string{"pkg/a_test.go", "tests/test_base.py"}, false)
	focused, err := RunFocused(cell, plan, true)
	got = append(got, refusalOf(focused, err), planOf(FocusedPlan(cell, []string{"pkg/a_test.go", "go.mod"}, true)), cell.State)
	// the whole suite
	cell = fakeCell(dir, nil, mapOf(t, `{"test_cmd": "flaky", "test_files": ["tests/test_base.py"], "loop": 2}`))
	flaky, err := RunSuiteToPass(cell, "green", pyjson.M("id", "T02"), nil)
	got = append(got, refusalOf(flaky, err), cell.State)
	cell = fakeCell(dir, nil, mapOf(t, `{"test_cmd": "ownfail", "test_files": ["tests/test_base.py"]}`))
	own, err := RunSuiteToPass(cell, "done", pyjson.M("id", "T03"), nil)
	got = append(got, refusalOf(own, err))
	for _, command := range []string{"notfound", "no-such-runner -q"} {
		cell = fakeCell(dir, nil, pyjson.M("test_cmd", command))
		got = append(got, refusalOf(BaselineRun(cell)))
	}
	cell = fakeCell(dir, mapOf(t, `{"audit": {"timeouts": {"test": 1}}}`), pyjson.M("test_cmd", "sleep 3"))
	got = append(got, refusalOf(BaselineRun(cell)))
	cell = fakeCell(dir, nil, mapOf(t, `{"tasks": [{"id": "T1"}]}`))
	got = append(got, refusalOf(RunTests(cell, nil)))
	// the runner's own report, and the heavy tier at a checkpoint
	cell = fakeCell(dir, mapOf(t, `{"build": {"heavy_tests": ["tests/test_other.py"]}}`), pyjson.M("test_cmd", "pytest -q"))
	whole, err := RunTests(cell, nil)
	got = append(got, refusalOf(whole, err), cell.State)
	cell = fakeCell(dir, mapOf(t, `{"build": {"heavy_tests": ["tests/test_other.py"], "suite": "every-task"}}`),
		base().Set("test_cmd", "pytest -q").Set("tasks", mustLoads(t, `[{"id": "T01", "status": "pending", "files": ["app.py"]}]`)))
	judged, err := JudgeStep(cell, "green", pyjson.Dict(pyList(cell.State.Get("tasks"))[0]), []string{"app.py"})
	got = append(got, refusalOf(judged, err), cell.State)
	cell = fakeCell(dir, nil, base().Update(mapOf(t, `{"test_cmd": "pytest -q", "test_file_cmd": "python3 -m unittest {files}", "focused": {"python": {"trusted": true}},
		"whole_suite": {"last_seconds": 100, "last_passed": true, "last_at": "2026-12-04T10:29:00+00:00"}, "tasks": [{"id": "T01", "status": "pending"}],
		"test_files": ["tests/test_base.py"]}`)))
	judged, err = JudgeStep(cell, "green", pyjson.Dict(pyList(cell.State.Get("tasks"))[0]), nil)
	got = append(got, refusalOf(judged, err), cell.State)
	// the start's runners, and the whole suite due after main
	cell = fakeCell(dir, nil, base().Set("test_cmd", "python3 -m unittest discover -s tests"))
	runners, err := RunnersAtStart(cell, []*pyjson.Map{mapOf(t, `{"files": ["pkg/a_test.go", "tests/test_base.py", "spec/x_spec.rb"]}`), mapOf(t, `{"files": null}`)})
	got = append(got, refusalOf(runners, err), cell.State)
	cell = fakeCell(dir, nil, base().Set("test_cmd", "python3 -m unittest discover -s tests"))
	runners, err = RunnersAtStart(cell, []*pyjson.Map{mapOf(t, `{"files": ["pkg/a_test.go"]}`)})
	got = append(got, refusalOf(runners, err))
	cell = fakeCell(dir, nil, mapOf(t, `{"whole_suite": {"x": 1}, "tasks": [{"id": "T1", "status": "done"}, {"id": "T2"}]}`))
	MarkWholeSuiteDue(cell, pyjson.M("merge_commit", ""))
	MarkWholeSuiteDue(fakeCell(dir, nil, nil), pyjson.M("merge_commit", "abc"))
	got = append(got, cell.State, IsLaneLastStep(cell, pyjson.M("id", "T2")))
	lane := "A"
	cell.Lane = &lane
	got = append(got, IsLaneLastStep(cell, pyjson.M("id", "T2")))
	same(t, "the runs", got, py)
	for _, want := range []string{`"suspected_flaky"`, `"slowest"`, `"one_test_at_a_time": true`, `"checkout-not-set-up"`, `"suite-time-limit"`,
		`"setup-failed"`, `"go test ./pkg"`, `"left_out_runs"`, `"the ticket's tests"`, `[["tests/test_base.py", "B.test_new"]`} {
		if !strings.Contains(py, want) {
			t.Errorf("the runs never reached %s:\n%s", want, py)
		}
	}
}
