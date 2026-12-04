package suite

import (
	"encoding/json/jsontext"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"mach/internal/station/build/core"
	"mach/internal/store"
	"mach/internal/testkit"
)

const junit = "package com.example.invite;\n\nimport org.junit.jupiter.api.Test;\n\nclass InviteServiceTest {\n    @Test\n    void sends() {}\n}\n"

// commandsOf are a runner's commands, which never defeat a build's own caches.
func commandsOf(t *testing.T, s *Suite, kind string, files ...string) [][2]string {
	t.Helper()
	commands, why := s.RunnerCommands(kind, files)
	if commands == nil {
		t.Fatalf("%s: %s", kind, why)
	}
	var out [][2]string
	for _, c := range commands {
		for _, word := range []string{"--rerun", "--rerun-tasks", "clean", "--no-build-cache"} {
			if slices.Contains(strings.Fields(c.Command), word) {
				t.Errorf("MACH never defeats a build's own caches: %s", c.Command)
			}
		}
		out = append(out, [2]string{c.Command, c.Folder})
	}
	return out
}

// 0.38.1: test_fast_builds.py RunnerTest.
func TestRunnerCommands(t *testing.T) {
	t.Parallel()
	t.Run("gradle", func(t *testing.T) {
		dir := t.TempDir()
		name := "service/src/test/java/com/example/invite/InviteServiceTest.java"
		helper := "service/src/test/java/com/example/invite/Fixtures.java"
		put(t, dir, map[string]string{"settings.gradle.kts": "include(\"service\")\n", "gradlew": "#!/bin/sh\n", "service/build.gradle.kts": "",
			name: junit, helper: "package com.example.invite;\n\nclass Fixtures {}\n"})
		s := fakeIn(t, dir, &core.Record{})
		if s.TestKind(name, true) != "gradle" || s.TestKind(helper, true) != "" {
			t.Error("kinds")
		}
		if got := commandsOf(t, s, "gradle", name); !reflect.DeepEqual(got, [][2]string{{"./gradlew :service:test --tests com.example.invite.InviteServiceTest", ""}}) {
			t.Errorf("%v", got)
		}
		os.Remove(filepath.Join(dir, "gradlew"))
		if got := commandsOf(t, s, "gradle", name); !strings.HasPrefix(got[0][0], "gradle ") {
			t.Errorf("%v", got)
		}
	})
	t.Run("maven", func(t *testing.T) {
		dir := t.TempDir()
		name := "api/src/test/java/com/example/invite/InviteServiceTest.java"
		put(t, dir, map[string]string{"pom.xml": "<project/>", "api/pom.xml": "<project/>", name: junit})
		s := fakeIn(t, dir, &core.Record{})
		if s.TestKind(name, true) != "maven" {
			t.Error("kind")
		}
		want := [][2]string{{"mvn -q -pl api -Dtest=InviteServiceTest -DfailIfNoTests=false -Dsurefire.failIfNoSpecifiedTests=false test", ""}}
		if got := commandsOf(t, s, "maven", name); !reflect.DeepEqual(got, want) {
			t.Errorf("%v", got)
		}
	})
	t.Run("javascript", func(t *testing.T) {
		dir := t.TempDir()
		put(t, dir, map[string]string{"web/package.json": `{"devDependencies": {"vitest": "1.6.0"}}`, "web/pnpm-lock.yaml": "", "web/src/a.test.ts": "",
			"app/package.json": `{"devDependencies": {"jest": "29.0.0"}}`, "app/__tests__/b.js": "",
			"e2e/package.json": `{"devDependencies": {"@playwright/test": "1.0.0"}}`, "e2e/login.spec.ts": "import { test } from '@playwright/test';\n"})
		s := fakeIn(t, dir, &core.Record{})
		if s.TestKind("web/src/a.test.ts", true) != "javascript" || s.TestKind("e2e/login.spec.ts", true) != "unknown" {
			t.Error("a Playwright test is not run by vitest or jest")
		}
		want := [][2]string{{"npx jest __tests__/b.js", "app"}, {"pnpm exec vitest run src/a.test.ts", "web"}}
		if got := commandsOf(t, s, "javascript", "web/src/a.test.ts", "app/__tests__/b.js"); !reflect.DeepEqual(got, want) {
			t.Errorf("%v", got)
		}
		if commands, why := s.RunnerCommands("javascript", []string{"e2e/login.spec.ts"}); commands != nil || !strings.Contains(why, "neither vitest nor jest") {
			t.Errorf("%v %s", commands, why)
		}
	})
	t.Run("go and rust", func(t *testing.T) {
		dir := t.TempDir()
		put(t, dir, map[string]string{"go.mod": "module example.com/m\n", "a_test.go": "", "pkg/b_test.go": "", "pkg/c_test.go": "",
			"crate/Cargo.toml": "", "crate/tests/api.rs": "", "crate/src/lib.rs": ""})
		s := fakeIn(t, dir, &core.Record{})
		if got := commandsOf(t, s, "go", "pkg/b_test.go", "pkg/c_test.go", "a_test.go"); !reflect.DeepEqual(got, [][2]string{{"go test . ./pkg", ""}}) {
			t.Errorf("%v", got)
		}
		if s.TestKind("crate/tests/api.rs", true) != "rust" || s.TestKind("crate/src/lib.rs", true) != "" {
			t.Error("unit tests in src/ have no run of their own")
		}
		if got := commandsOf(t, s, "rust", "crate/tests/api.rs"); !reflect.DeepEqual(got, [][2]string{{"cargo test --test api", "crate"}}) {
			t.Errorf("%v", got)
		}
	})
	t.Run("the project's own command", func(t *testing.T) {
		dir := t.TempDir()
		put(t, dir, map[string]string{"go.mod": "module m\n", "pkg/b_test.go": "", "spec/invite_spec.rb": ""})
		s := fakeIn(t, dir, &core.Record{})
		if s.TestKind("spec/invite_spec.rb", true) != "unknown" {
			t.Error("without the setting no runner knows it")
		}
		s.B.Config.Build.Commands = map[string]string{"test_file": "make test-files FILES='{files}'"}
		s.B.Config.Build.Rest = store.Rest{"test_file_pattern": jsontext.Value(`"_spec\\.rb$"`)}
		if s.TestKind("spec/invite_spec.rb", true) != "other" {
			t.Error("the pattern names it")
		}
		if got := commandsOf(t, s, "go", "pkg/b_test.go"); !reflect.DeepEqual(got, [][2]string{{"make test-files FILES='pkg/b_test.go'", ""}}) {
			t.Errorf("%v", got)
		}
	})
}

func TestATaskWithATestNoRunnerKnowsRunsTheWholeSuite(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	put(t, dir, map[string]string{"spec/invite_spec.rb": "", "tests/test_x.py": ""})
	rec := &core.Record{TestFileCmd: ptr("python -m unittest {files}"), Focused: core.Raw(map[string]RunnerCheck{"python": {Trusted: true}})}
	if err := rec.SetExtra("baseline_run", BaselineRecord{Passed: true}); err != nil {
		t.Fatal(err)
	}
	s := fakeIn(t, dir, rec)
	plan, why, _ := s.FocusedPlan([]string{"spec/invite_spec.rb", "tests/test_x.py"}, false)
	if plan != nil || !strings.Contains(why, "build.commands.test_file") {
		t.Fatalf("%v %s", plan, why)
	}
	plan, _, _ = s.FocusedPlan([]string{"tests/test_x.py", "tests/helpers.py"}, false)
	if len(plan) != 1 || plan[0].Command != "python -m unittest tests/test_x.py" {
		t.Fatalf("%v", plan)
	}
	put(t, dir, map[string]string{"tests/helpers.py": ""})
	if plan, _, _ := s.FocusedPlan([]string{"tests/test_x.py", "tests/helpers.py"}, true); plan != nil {
		t.Error("red runs alone only when every changed file is a test file")
	}
	rec.Hardening = true
	if _, why, _ := s.FocusedPlan([]string{"tests/test_x.py"}, false); !strings.Contains(why, "no passing baseline") {
		t.Errorf("a hardening ticket never runs focused: %s", why)
	}
}

// 0.38.1: test_fast_builds.py CalibrationTest. A runner is trusted only after a committed test file passes, and runs
// tests, when run alone: checked once, when first needed.
func TestCalibratingARunner(t *testing.T) {
	p := testkit.New(t)
	put(t, p.Dir, map[string]string{"go.mod": "module example.com/m\n", "pkg/a_test.go": "package pkg\n"})
	p.Commit("go")
	calibrate := func(body string) (RunnerCheck, *Suite) {
		p.Program("go", body)
		rec := &core.Record{}
		if err := rec.SetExtra("baseline_run", BaselineRecord{Passed: true}); err != nil {
			t.Fatal(err)
		}
		s := fakeIn(t, p.Dir, rec)
		check, err := s.RunnerCheck("go")
		if err != nil {
			t.Fatal(err)
		}
		return check, s
	}
	check, s := calibrate(`echo "ok  example.com/m/pkg 0.01s"`)
	if !check.Trusted || check.CheckedWith != "pkg/a_test.go" || !strings.Contains(check.Command, "go test ./pkg") {
		t.Fatalf("%+v", check)
	}
	if kept := Focused(s.B.Record)["go"]; kept.Command != check.Command {
		t.Errorf("kept in focused: %+v", kept)
	}
	if again, _ := s.RunnerCheck("go"); again.Command != check.Command {
		t.Error("checked once")
	}
	check, _ = calibrate("echo FAIL\nexit 1")
	if check.Trusted || !strings.Contains(check.Why, "passes in the whole suite but not when run on its own") || !strings.Contains(check.Why, "build.commands.test_file") {
		t.Fatalf("%+v", check)
	}
	check, _ = calibrate(`echo '?   example.com/m/pkg [no test files]'`)
	if check.Trusted {
		t.Error("a run that ran no test proves nothing")
	}
}

// The start's check of the Python runner: trusted with the fixture's unittest, one test at a time known.
func TestCalibrateTestFile(t *testing.T) {
	t.Parallel()
	_, s := building(t)
	s.B.Record.TestFileCmd, s.B.Record.TestOne = nil, nil
	if got := s.TestFileTemplate(); got != "python3 -m unittest {files}" {
		t.Errorf("template %q", got)
	}
	check, err := s.CalibrateTestFile()
	if err != nil {
		t.Fatal(err)
	}
	if !check.Trusted || check.CheckedWith != "tests/test_base.py" || check.OneTestAtATime == nil || !*check.OneTestAtATime ||
		str(s.B.Record.TestOne) != "unittest" || str(s.B.Record.TestFileCmd) != "python3 -m unittest {files}" {
		t.Fatalf("%+v, test_one %v", check, s.B.Record.TestOne)
	}
	if got := s.OneTestCommand("tests/test_x.py", "T.test_a"); got != "python3 -m unittest tests/test_x.py -k '*.T.test_a'" {
		t.Errorf("one test: %q", got)
	}
	if s.OneTestCommand("tests/test_x.py", "test_a") != "" {
		t.Error("unittest does not collect a test function outside a class")
	}
	s.B.Record.TestOne = ptr("pytest")
	if got := s.OneTestCommand("tests/test_x.py", "T.test_a"); got != "python3 -m unittest tests/test_x.py::T::test_a" {
		t.Errorf("pytest's form: %q", got)
	}

	for command, want := range map[string]string{"pytest -q": "pytest {files}", "A=1 python3.12 -m pytest -x": "A=1 python3.12 -m pytest {files}",
		"make test": "", `sh -c "x"`: ""} {
		s.B.Record.TestCmd = &command
		if got := s.TestFileTemplate(); got != want {
			t.Errorf("%s: %q, want %q", command, got, want)
		}
	}
	s.B.Config.Build.Commands = map[string]string{"test_file": " ./run {files} "}
	if got := s.TestFileTemplate(); got != "./run {files}" {
		t.Errorf("the setting wins: %q", got)
	}

	s.B.Config.Build.Commands = map[string]string{"test_file": `python3 -c "import sys; sys.exit(3)" {files}`}
	check, _ = s.CalibrateTestFile()
	if check.Trusted || !strings.Contains(check.Why, "passes in the whole suite but not when run on its own") {
		t.Errorf("%+v", check)
	}
}

// red's question, asked of this task's own tests: which it added or changed, each run on its own.
func TestRunThisTasksTests(t *testing.T) {
	t.Parallel()
	p, s := building(t)
	put(t, work(p), map[string]string{"tests/test_scenarios.py": redScenarios + "\n    def test_passes(self):\n        pass\n"})
	mine := s.TestsOfThisTask([]string{"tests/test_scenarios.py"})
	if len(mine) != 2 {
		t.Fatalf("%v", mine)
	}
	got, err := s.RunThisTasksTests([]string{"tests/test_scenarios.py"})
	if err != nil || got == nil {
		t.Fatal(got, err)
	}
	if !reflect.DeepEqual(got.Failed, []string{"S.test_fails_politely"}) || !reflect.DeepEqual(got.Passed, []string{"S.test_passes"}) {
		t.Errorf("%+v", got)
	}
	if s.TestsOfThisTask([]string{"app/invite.py"}) != nil {
		t.Error("a task that changed code is judged the old way")
	}
}

// 0.38.1: test_fast_builds.py EstimateTest.
func TestTheEstimateAgainstTheWholeSuiteAtEveryTask(t *testing.T) {
	t.Parallel()
	rec := &core.Record{WholeSuite: &core.WholeSuite{LastSeconds: ptr(231.4)},
		Focused: core.Raw(map[string]RunnerCheck{"gradle": {Trusted: true, Seconds: ptr(20.0)}})}
	for i := 1; i <= 21; i++ {
		kind := "impl"
		if i%2 == 1 {
			kind = "test"
		}
		rec.Tasks = append(rec.Tasks, core.Task{ID: fmt.Sprintf("T%02d", i), Kind: kind})
	}
	s := fakeIn(t, t.TempDir(), rec)
	e := s.EstimateAtStart(true)
	if e.Tasks != 21 || e.ExpectedTestSeconds >= e.OldWaySeconds/2 || e.ExpectedWholeRuns < 2 {
		t.Fatalf("%+v", e)
	}
	contains(t, e.Says, "21 tasks; one whole run of the tests takes 4 minutes", "where running the whole suite at every task would cost about")
	slow := s.EstimateAtStart(false)
	if slow.ExpectedTestSeconds != slow.OldWaySeconds {
		t.Error("with no trusted focused run, the old way is the way")
	}
	rec.WholeSuite = nil
	if s.EstimateAtStart(true) != nil {
		t.Error("no whole run, no estimate")
	}
}

// 0.38.1: test_fast_builds.py StartTest (a project with no trusted focused run is told once, with the setting).
func TestRunnersAtStart(t *testing.T) {
	t.Parallel()
	_, s := building(t)
	said, err := s.RunnersAtStart(s.B.Record.Tasks)
	if err != nil {
		t.Fatal(err)
	}
	if !said.Fast || said.Note != "" || !reflect.DeepEqual(said.Needed, []string{"python"}) || !said.Runners["python"].Trusted {
		t.Fatalf("%+v", said)
	}
	s.B.Record.Focused = core.Raw(map[string]RunnerCheck{"python": {Why: "not checked"}})
	said, _ = s.RunnersAtStart(s.B.Record.Tasks)
	if said.Fast {
		t.Error("not fast")
	}
	contains(t, said.Note, "so a step that changes them runs the whole suite", "build.commands.test_file")
}

// 0.38.1: test_fast_builds.py TryTest.
func TestTryRunsTheTasksTestsAndRecordsNothing(t *testing.T) {
	t.Parallel()
	p, s := building(t)
	put(t, work(p), map[string]string{"tests/test_scenarios.py": redScenarios})
	before, _ := os.ReadFile(p.Path(".factory", "worktrees", ticket, "build.json"))
	where, err := TryWhere(s.B, "", "T03")
	if err != nil || where != s.B {
		t.Fatal(err)
	}
	answer, err := s.Try("T03")
	if err != nil {
		t.Fatal(err)
	}
	if answer.Status != "FAILED" || answer.Scope != ScopeNew || !reflect.DeepEqual(answer.Files, []string{"tests/test_scenarios.py"}) ||
		!strings.Contains(answer.Command, "-m unittest") || answer.Succeeded() {
		t.Fatalf("%+v", answer)
	}
	contains(t, answer.Output, "AssertionError")
	if after, _ := os.ReadFile(p.Path(".factory", "worktrees", ticket, "build.json")); string(after) != string(before) {
		t.Error("try records nothing")
	}
	os.Remove(filepath.Join(work(p), "tests", "test_scenarios.py"))
	answer, _ = open(t, p).Try("")
	if answer.Status != "PASSED" || *answer.Task != "T03" || answer.Scope != ScopeTicket || !reflect.DeepEqual(answer.Files, []string{"tests/test_invite.py"}) {
		t.Fatalf("%+v", answer)
	}

	s = open(t, p)
	s.B.Record.Focused = core.Raw(map[string]RunnerCheck{"python": {Why: "not checked"}})
	answer, _ = s.Try("T03")
	if answer.Status != "NOT_RUN" || !answer.Succeeded() {
		t.Fatalf("%+v", answer)
	}
	contains(t, answer.Next, "do not run the project's whole test command yourself")

	_, err = TryWhere(s.B, "L1", "")
	refused(t, err, "lanes-not-open")
	_, err = s.Try("T99")
	refused(t, err, "unknown-task")
}
