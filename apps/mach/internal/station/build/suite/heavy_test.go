package suite

import (
	settingsfile "mach/internal/config"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"mach/internal/station/build/core"
	"mach/internal/testkit"
)

const (
	heavyFile = "tests/test_tooling.py"
	guarded   = `{"tests": ["tests/test_tooling.py"], "guards": ["Makefile", "scripts/**"]}`
	// A test command MACH cannot read: a script of the project's own that runs the suite.
	wrapper = "import subprocess, sys\nfrom pathlib import Path\n" +
		"files = sorted(str(p) for p in Path('tests').glob('test*.py') if not ('--light' in sys.argv and p.name == 'test_tooling.py'))\n" +
		"sys.exit(subprocess.run([sys.executable, '-m', 'unittest', *files]).returncode)\n"
)

// heavyBuild is the fixture with a heavy test that logs each run, a Makefile it guards, and a script that runs the
// suite. The settings are written after the build is opened: config.Config cannot hold build.heavy_tests' objects yet,
// and this package reads the setting from the file itself.
func heavyBuild(t *testing.T) (*testkit.Project, *Suite, func() int) {
	t.Helper()
	p, s := building(t)
	log := filepath.Join(t.TempDir(), "heavy.log")
	put(t, work(p), map[string]string{heavyFile: "import unittest\n\nclass Tooling(unittest.TestCase):\n    def test_the_tooling(self):\n" +
		"        with open(" + quotePy(log) + ", 'a') as handle:\n            handle.write('ran\\n')\n",
		"Makefile": "check:\n\t@true\n", "run_suite.py": wrapper})
	runs := func() int {
		data, _ := os.ReadFile(log)
		return strings.Count(string(data), "ran")
	}
	// The last whole run took 100 seconds over an hour ago: a checkpoint is due at the next green or done.
	w := s.B.Record.WholeSuite
	w.LastSeconds, w.LastAt, w.LastPassed = ptr(100.0), "2026-12-04T08:00:00+00:00", ptr(true)
	return p, s, runs
}

func quotePy(s string) string { return "'" + strings.ReplaceAll(s, "'", `\'`) + "'" }

// 0.38.1: test_heavy_tests.py CheckpointTest.
func TestACheckpointLeavesTheHeavyTestsOutUnlessATaskTouchedWhatTheyGuard(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	p, s, runs := heavyBuild(t)
	configure(t, p, s, `{"build": {"heavy_tests": [`+guarded+`]}}`)
	task := s.B.Record.Task("T04")
	run, err := s.JudgeStep("green", task, []string{"app/invite.py"})
	if err != nil {
		t.Fatal(err)
	}
	if !run.Passed || run.Scope != ScopeWhole || runs() != 0 || strings.Contains(run.Command, heavyFile) || !strings.Contains(run.Command, "tests/test_invite.py") {
		t.Fatalf("the checkpoint left the heavy test out: %+v, ran %d", run, runs())
	}
	if !reflect.DeepEqual(run.Heavy, &HeavyUse{LeftOut: []string{heavyFile}, Included: []string{}}) {
		t.Errorf("heavy: %+v", run.Heavy)
	}
	h := HeavyOf(s.B.Record.WholeSuite)
	if h.LeftOutRuns != 1 || h.RanAtCheckpoints != 0 || len(h.Checkpoints) != 1 || h.Checkpoints[0].Task != "T04" ||
		!reflect.DeepEqual(h.Settled, []string{"T01", "T02", "T04"}) || h.LightSeconds == nil {
		t.Fatalf("whole_suite.heavy: %+v", h)
	}

	// A task that changes the Makefile runs the heavy test at its checkpoint.
	s.B.Record.WholeSuite.LastAt = "2026-12-04T08:00:00+00:00"
	run, err = s.JudgeStep("done", s.B.Record.Task("T05"), []string{"Makefile"})
	if err != nil {
		t.Fatal(err)
	}
	if runs() != 1 || run.Command != "python3 -m unittest discover -s tests" || !reflect.DeepEqual(run.Heavy.Included, []string{heavyFile}) {
		t.Fatalf("%+v", run)
	}
	h = HeavyOf(s.B.Record.WholeSuite)
	if h.RanAtCheckpoints != 1 || h.LeftOutRuns != 1 {
		t.Errorf("%+v", h)
	}

	// The full run outside a checkpoint (the finish) runs everything.
	if run, _ := s.RunSuiteToPass("finish", nil, nil); !run.Passed || runs() != 2 {
		t.Error("the finish runs the heavy test")
	}
}

func TestAChangeToAGuardedFileIsCarriedToTheNextCheckpoint(t *testing.T) {
	t.Parallel()
	p, s, _ := heavyBuild(t)
	configure(t, p, s, `{"build": {"heavy_tests": [`+guarded+`]}}`)
	s.B.Record.Task("T02").FilesChanged = append(s.B.Record.Task("T02").FilesChanged, "Makefile")
	light := s.CheckpointLight(s.B.Record.Task("T04"), []string{"app/invite.py"})
	if light.Command != nil || !reflect.DeepEqual(light.Included, []string{heavyFile}) {
		t.Fatalf("T02 changed the Makefile since the last passing whole run: %+v", light)
	}
	h := s.heavy()
	h.Settled = []string{"T01", "T02"}
	s.saveHeavy(h)
	if light := s.CheckpointLight(s.B.Record.Task("T04"), []string{"app/invite.py"}); light.Command == nil {
		t.Error("after a passing run that included it, the heavy test is left out again")
	}

	configure(t, p, s, `{"build": {"heavy_tests": ["tests/test_tooling.py"]}}`)
	s.saveHeavy(&HeavyRecord{})
	if light := s.CheckpointLight(s.B.Record.Task("T05"), []string{"Makefile"}); light.Command == nil {
		t.Error("the Makefile is not what a string entry guards")
	}
}

// 0.38.1: test_heavy_tests.py AbsentTest and SettingTest.
func TestTheHeavySetting(t *testing.T) {
	t.Parallel()
	p, s, _ := heavyBuild(t)
	task := s.B.Record.Task("T04")
	for _, settings := range []string{`{}`, `{"build": {"heavy_tests": []}}`} {
		configure(t, p, s, settings)
		if s.CheckpointLight(task, nil) != nil {
			t.Errorf("%s: nothing changes", settings)
		}
	}
	if HeavyOf(s.B.Record.WholeSuite) != nil {
		t.Error("nothing written with the setting absent")
	}

	configure(t, p, s, `{"build": {"heavy_tests": [5, {"tests": []}, {"tests": ["tests/test_tooling.py"], "guards": "Makefile"}, `+guarded+`]}}`)
	light := s.CheckpointLight(task, []string{"app/invite.py"})
	contains(t, light.Words, "3 of the 4 entries in build.heavy_tests could not be read, so they leave nothing out", "correct it in .factory/config.json")
	if light.Command == nil {
		t.Error("the entry that can be read still leaves the heavy test out")
	}
	if again := s.CheckpointLight(task, nil); again.Words != "" {
		t.Error("said once")
	}

	configure(t, p, s, `{"build": {"heavy_tests": "tests/test_tooling.py"}}`)
	s.saveHeavy(&HeavyRecord{})
	if light = s.CheckpointLight(task, nil); light != nil {
		t.Errorf("nothing is left out: %+v", light)
	}
	// A setting that is not a list keeps its default, none, and the settings say so (config.Read, a note on every command).
	if _, problems, _ := settingsfile.Read(p.Dir); len(problems) != 1 || problems[0].Setting != "build.heavy_tests" {
		t.Errorf("%+v", problems)
	}

	// A test command MACH cannot read runs the whole suite, and build.json says why once.
	configure(t, p, s, `{"build": {"heavy_tests": [`+guarded+`]}}`)
	s.saveHeavy(&HeavyRecord{})
	s.B.Record.TestCmd = ptr("python3 run_suite.py")
	light = s.CheckpointLight(task, nil)
	if light.Command != nil || !reflect.DeepEqual(light.Included, []string{heavyFile}) {
		t.Fatalf("%+v", light)
	}
	contains(t, s.heavy().NotLeftOut, "MACH cannot tell which test runner the test command", "set build.commands.test_checkpoint in .factory/config.json")

	// The project's lighter command runs at checkpoints, but not when a task touched what the heavy tests guard.
	configure(t, p, s, `{"build": {"heavy_tests": [`+guarded+`], "commands": {"test_checkpoint": "python3 run_suite.py --light"}}}`)
	s.B.Config.Build.Commands = map[string]string{"test_checkpoint": "python3 run_suite.py --light"}
	light = s.CheckpointLight(task, nil)
	if light.Command == nil || *light.Command != "python3 run_suite.py --light" {
		t.Fatalf("%+v", light)
	}
	if light := s.CheckpointLight(s.B.Record.Task("T05"), []string{"Makefile"}); light.Command != nil {
		t.Error("the lighter command cannot run only some of the heavy tests")
	}
}

// 0.38.1: test_heavy_tests.py CommandShapeTest.
func TestCheckpointCommandShapes(t *testing.T) {
	t.Parallel()
	light := func(command string, files map[string]string) (string, string) {
		dir := t.TempDir()
		put(t, dir, files)
		return fakeIn(t, dir, &core.Record{TestCmd: &command}).CheckpointCommand([]string{"scripts/a.test.ts"})
	}
	vitest := map[string]string{"package.json": `{"scripts": {"test": "vitest run"}}`}
	for command, want := range map[string]string{"npm test": "npm test -- --exclude scripts/a.test.ts", "pnpm test": "pnpm test --exclude scripts/a.test.ts",
		"yarn test": "yarn test --exclude scripts/a.test.ts", "npx vitest run": "npx vitest run --exclude scripts/a.test.ts",
		"pnpm exec vitest run": "pnpm exec vitest run --exclude scripts/a.test.ts"} {
		if got, why := light(command, vitest); got != want {
			t.Errorf("%s: %q (%s)", command, got, why)
		}
	}
	if got, why := light("npm test", map[string]string{"package.json": `{"scripts": {"test": "tsc && vitest run"}}`}); got != "" ||
		!strings.Contains(why, "MACH cannot tell which test runner the test command (npm test) runs") {
		t.Errorf("%q %s", got, why)
	}
	own := map[string]string{"package.json": `{"scripts": {"test": "jest"}, "jest": {"testPathIgnorePatterns": ["/node_modules/", "/e2e/"]}}`}
	if got, _ := light("npm test", own); got != `npm test -- --testPathIgnorePatterns=/node_modules/ --testPathIgnorePatterns=/e2e/ '--testPathIgnorePatterns=/scripts/a\.test\.ts$'` {
		t.Errorf("%q", got)
	}
	if got, why := light("npx jest", map[string]string{"jest.config.js": "module.exports = { testPathIgnorePatterns: ['/x/'] };\n"}); got != "" ||
		!strings.Contains(why, "jest.config sets testPathIgnorePatterns") {
		t.Errorf("%q %s", got, why)
	}
	if got, _ := light("python3 -m pytest -q", nil); got != "python3 -m pytest -q --ignore=scripts/a.test.ts" {
		t.Errorf("%q", got)
	}
	for command, runner := range map[string]string{"./gradlew test": "Gradle", "mvn -q test": "Maven", "go test ./...": "go test", "cargo test": "cargo test"} {
		if got, why := light(command, nil); got != "" || why != runner+" cannot leave test files out by name on its command line" {
			t.Errorf("%s: %q %s", command, got, why)
		}
	}
}

func TestGlobs(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		glob, name string
		want       bool
	}{{"scripts/**/*.test.ts", "scripts/a.test.ts", true}, {"scripts/**/*.test.ts", "scripts/x/y/a.test.ts", true},
		{"scripts/*.test.ts", "scripts/x/a.test.ts", false}, {"scripts/", "scripts/x/a.py", true}, {"Makefile", "Makefile", true},
		{"Makefile", "sub/Makefile", false}, {"**/Makefile", "sub/Makefile", true}, {"tests/test_[ab].py", "tests/test_b.py", true},
		{"tests/test_[!ab].py", "tests/test_b.py", false}, {"./tests/*.py", "tests/a.py", true}, {"a[b", "a[b", true}} {
		if got := MatchesAny(c.name, []string{c.glob}); got != c.want {
			t.Errorf("%s ~ %s: %v", c.glob, c.name, got)
		}
	}
}

// At the join, a lane's heavy tier is added to the ticket's.
func TestFoldLaneHeavy(t *testing.T) {
	t.Parallel()
	whole, lane := &core.WholeSuite{}, &core.WholeSuite{}
	FoldLaneHeavy(whole, lane)
	if HeavyOf(whole) != nil {
		t.Error("a lane without a heavy tier adds nothing")
	}
	setHeavy(lane, &HeavyRecord{LeftOutRuns: 1, Checkpoints: []Checkpoint{{Task: "T02", Lane: "L1"}}, NotLeftOut: "why"})
	setHeavy(whole, &HeavyRecord{LeftOutRuns: 2})
	FoldLaneHeavy(whole, lane)
	FoldLaneHeavy(whole, lane)
	h := HeavyOf(whole)
	if h.LeftOutRuns != 4 || len(h.Checkpoints) != 2 || h.NotLeftOut != "why" {
		t.Errorf("%+v", h)
	}
}
