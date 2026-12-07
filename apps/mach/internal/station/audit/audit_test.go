package audit

import (
	"context"
	"encoding/json/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"mach/internal/cli"
	"mach/internal/config"
	"mach/internal/store"
	"mach/internal/testkit"
	"mach/internal/work"
)

const (
	passingTest = "import unittest\n\nclass T(unittest.TestCase):\n    def test_ok(self):\n        self.assertEqual(1 + 1, 2)\n"
	failingTest = "import unittest\n\nclass T(unittest.TestCase):\n    def test_ok(self):\n        self.assertEqual(1 + 1, 3)\n"
)

var readme = "# Sample\n\n" + strings.Repeat("This project exists to exercise the readiness audit. ", 6) + "\n"

func hardened() map[string]string {
	return map[string]string{
		"README.md": readme, "CLAUDE.md": "rules\n", "AGENTS.md": "agents\n", "REVIEW.md": "review\n",
		".gitignore": "__pycache__/\n.factory/\n", "Makefile": "lint:\n\t@true\n", "mypy.ini": "[mypy]\n", ".editorconfig": "root = true\n",
		".pre-commit-config.yaml": "repos:\n  - repo: https://github.com/gitleaks/gitleaks\n", "proto/app/v1/app.proto": "syntax = \"proto3\";\n",
		"app/__init__.py": "", "app/core.py": "def add(a, b):\n    return a + b\n", "tests/test_core.py": passingTest,
	}
}

func needPython(t *testing.T) {
	t.Helper()
	testkit.NeedsPython(t)
}

func project(t *testing.T, files map[string]string, changes ...string) *testkit.Project {
	t.Helper()
	p := testkit.New(t)
	p.Root = &cli.Command{Name: "mach", Sub: Commands()}
	for name, text := range files {
		p.Write(name, text)
	}
	for i := 0; i+1 < len(changes); i += 2 {
		p.Write(changes[i], changes[i+1])
	}
	p.Commit("work")
	return p
}

type got struct {
	*Report
	code    int
	refusal string
	byCheck map[string]Check
}

func audit(t *testing.T, p *testkit.Project, args ...string) got {
	t.Helper()
	ran := p.Mach(append([]string{"audit", "run"}, args...)...)
	if ran.Code > 1 {
		t.Fatalf("audit ended with %d: %s %s", ran.Code, ran.Stdout, ran.Stderr)
	}
	var r Report
	if err := store.Read(ReportFile(p.Dir), &r); err != nil {
		t.Fatal(err)
	}
	g := got{Report: &r, code: ran.Code, byCheck: map[string]Check{}}
	if ran.Code == 1 {
		var refused struct {
			Refused struct {
				Code string `json:"code"`
			} `json:"refused"`
		}
		ran.Into(&refused)
		g.refusal = refused.Refused.Code
	}
	for _, c := range r.Checks {
		g.byCheck[c.Check] = c
	}
	return g
}

func TestAHardenedRepositoryIsGold(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	needPython(t)
	p := project(t, hardened())
	r := audit(t, p)
	if r.ReadinessScore != 98 || r.ReadinessTier != "Gold" || r.PipelineStatus != "APPROVED" || r.code != 0 {
		t.Fatalf("got %d %s %s %d; checks %+v", r.ReadinessScore, r.ReadinessTier, r.PipelineStatus, r.code, r.Checks)
	}
	if !slices.Equal(r.Unverified, []string{"Main branch protected"}) || len(r.Blockers) != 0 {
		t.Fatalf("unverified %v blockers %v", r.Unverified, r.Blockers)
	}
	want := map[string][2]int{"environment": {25, 25}, "test_health": {25, 25}, "linting_security": {20, 20}, "contracts": {15, 15}, "git_hygiene": {13, 15}}
	for k, v := range want {
		if got := r.Pillars[k]; got.Score != v[0] || got.Max != v[1] {
			t.Errorf("%s: %+v", k, got)
		}
	}
	if *r.Commands["test"].Source != "python" || *r.Commands["lint"].Command != "make lint" {
		t.Errorf("commands %+v", r.Commands)
	}
	if out := p.Git("status", "--porcelain"); out != "" {
		t.Errorf("the audit must leave the tree clean: %q", out)
	}
}

func TestAFailedSuiteNamesWhatFailedAndTheUncommittedFilesItSaw(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	needPython(t)
	p := project(t, hardened(), "tests/test_core.py", failingTest)
	p.Write("design/waiting-for-a-ticket.txt", "not committed\n")
	r := audit(t, p)
	if !slices.Equal(r.Blockers, []string{"The baseline tests do not pass."}) || len(r.Commands["test"].Failing) == 0 {
		t.Fatalf("%v %+v", r.Blockers, r.Commands["test"])
	}
	notes := strings.Join(r.Notes, "\n")
	for _, said := range []string{"The test command (", "name a failure", "design/", "A ticket is built from a checkout of what is committed"} {
		if !strings.Contains(notes, said) {
			t.Errorf("the notes do not say %q:\n%s", said, notes)
		}
	}
}

func TestFailingTestsBlockWhateverTheScore(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	needPython(t)
	r := audit(t, project(t, hardened(), "tests/test_core.py", failingTest))
	if r.ReadinessTier != "Bronze" || r.PipelineStatus != "BLOCKED" || r.code != 1 || r.refusal != CodeBronze || r.ReadinessScore < 80 {
		t.Fatalf("%s %s %d %s %d", r.ReadinessTier, r.PipelineStatus, r.code, r.refusal, r.ReadinessScore)
	}
	if !slices.Equal(r.Blockers, []string{"The baseline tests do not pass."}) {
		t.Fatal(r.Blockers)
	}
	if n := r.byCheck["Suite finishes in under 5 minutes"].Note; n != "Not counted: the suite did not pass." {
		t.Fatal(n)
	}
}

func TestNoTestsAndABrokenBuildAreBlockers(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	needPython(t)
	files := hardened()
	delete(files, "tests/test_core.py")
	r := audit(t, project(t, files))
	if !slices.Equal(r.Blockers, []string{"There is no runnable test suite."}) || r.ReadinessTier != "Bronze" {
		t.Fatal(r.Blockers)
	}
	r = audit(t, project(t, hardened(), "app/broken.py", "def oops(:\n"))
	if !slices.Contains(r.Blockers, "The build fails.") || !strings.Contains(r.Commands["build"].OutputTail, "app/broken.py:1") {
		t.Fatalf("%v %+v", r.Blockers, r.Commands["build"])
	}
}

func TestSilverNeedsAPersonAndStrictRefusesIt(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	needPython(t)
	files := hardened()
	for _, k := range []string{"Makefile", "mypy.ini", ".pre-commit-config.yaml", "proto/app/v1/app.proto"} {
		delete(files, k)
	}
	p := project(t, files)
	r := audit(t, p)
	if r.ReadinessScore != 71 || r.ReadinessTier != "Silver" || !r.HumanReviewRequired || r.code != 0 {
		t.Fatalf("%d %s %v %d", r.ReadinessScore, r.ReadinessTier, r.HumanReviewRequired, r.code)
	}
	if !strings.HasSuffix(r.Recommendations[0], "(+6)") {
		t.Fatal(r.Recommendations[0])
	}
	if s := audit(t, p, "--strict"); s.code != 1 || s.refusal != CodeNotGold {
		t.Fatalf("%d %s", s.code, s.refusal)
	}
}

func TestThresholdsComeFromTheSettings(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	needPython(t)
	p := project(t, hardened())
	p.Write(".factory/config.json", `{"audit": {"gold": 99}}`)
	if r := audit(t, p); r.ReadinessTier != "Silver" {
		t.Fatal(r.ReadinessTier)
	}
}

func TestADirtyTreeConflictMarkersAndAThinReadme(t *testing.T) {
	t.Parallel()
	needPython(t)
	p := project(t, hardened(), "README.md", "# x\n")
	p.Write(".factory/tickets/LOCAL-001.md", "ticket\n")
	p.Write(".claude/settings.json", "{}\n")
	p.Write("scratch.txt", "junk\n")
	p.Write("app/core.py", "<<<<<<< HEAD\na = 1\n=======\na = 2\n>>>>>>> other\n")
	r := audit(t, p)
	if c := r.byCheck["Clean working tree"]; c.Score != 0 || !strings.Contains(c.Note, "2 uncommitted") {
		t.Errorf("%+v", c)
	}
	if !strings.Contains(r.byCheck["No merge conflict markers"].Note, "app/core.py") || !strings.Contains(r.byCheck["README present"].Note, "nearly empty") {
		t.Errorf("%+v", r.Checks)
	}
	if !slices.Contains(r.Blockers, "The build fails.") {
		t.Error(r.Blockers)
	}
}

func TestWithoutGitAndFixMakesAGitignore(t *testing.T) {
	t.Parallel()
	needPython(t)
	p := testkit.New(t)
	p.Root = &cli.Command{Name: "mach", Sub: Commands()}
	if err := os.RemoveAll(p.Path(".git")); err != nil {
		t.Fatal(err)
	}
	files := hardened()
	delete(files, ".gitignore")
	for name, text := range files {
		p.Write(name, text)
	}
	r := audit(t, p, "--fix")
	if !slices.Equal(r.Fixed, []string{"Created .gitignore for: python."}) || !strings.Contains(p.Read(".gitignore"), "__pycache__/") {
		t.Fatal(r.Fixed)
	}
	if r.byCheck["Git repository with history"].Note != "Not a git repository." || r.byCheck["A .gitignore is present"].Status != "pass" {
		t.Errorf("%+v", r.Checks)
	}
	if again := audit(t, p, "--fix"); len(again.Fixed) != 0 {
		t.Error(again.Fixed)
	}
}

func TestNoRunMarksTheChecksUnknown(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	needPython(t)
	r := audit(t, project(t, hardened()), "--no-run")
	if r.Commands["test"].Status != "skipped" || r.byCheck["Every test passes"].Status != "unknown" || r.byCheck["Build runs cleanly"].Status != "pass" {
		t.Fatalf("%+v", r.Commands)
	}
	if r.ReadinessScore != 77 || r.ReadinessTier != "Bronze" || !slices.Equal(r.Blockers, []string{"The tests could not be verified here."}) {
		t.Fatalf("%d %s %v", r.ReadinessScore, r.ReadinessTier, r.Blockers)
	}
}

func TestCommandsGivenAndToolsMissing(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	needPython(t)
	p := project(t, hardened())
	p.Write(".factory/config.json", `{"audit": {"commands": {"lint": "no-such-linter-xyz ."}}}`)
	r := audit(t, p, "--test-cmd", `MACH_PROBE=1 python3 -c 'import os, sys; sys.exit(0 if os.environ.get("MACH_PROBE") else 9)'`)
	if *r.Commands["test"].Source != "argument" || r.Commands["test"].Status != "pass" {
		t.Errorf("%+v", r.Commands["test"])
	}
	if *r.Commands["lint"].Source != "config" || r.Commands["lint"].Status != "unavailable" || r.byCheck["Linter passes"].Status != "unknown" ||
		!slices.Contains(r.Unverified, "Linter passes") {
		t.Errorf("%+v", r.Commands["lint"])
	}
}

func TestATestTimeoutIsABlocker(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	needPython(t)
	p := project(t, hardened())
	p.Write(".factory/config.json", `{"audit": {"timeouts": {"test": 1}}}`)
	r := audit(t, p, "--test-cmd", `python3 -c 'import time; time.sleep(10)'`)
	if r.Commands["test"].Status != "timeout" || !slices.Equal(r.Blockers, []string{"The baseline tests do not pass."}) {
		t.Fatalf("%+v %v", r.Commands["test"], r.Blockers)
	}
}

func TestUnreadableSettingsAreRefused(t *testing.T) {
	t.Parallel()
	p := project(t, hardened())
	p.Write(".factory/config.json", "{nope")
	p.Mach("audit", "run").Refused(CodeBadSettings)
}

func commandsOf(t *testing.T, files map[string]string) (map[string]string, got) {
	t.Helper()
	p := testkit.New(t)
	p.Root = &cli.Command{Name: "mach", Sub: Commands()}
	for name, text := range files {
		p.Write(name, text)
	}
	r := audit(t, p, "--no-run")
	out := map[string]string{}
	for _, kind := range Kinds {
		if c := r.Commands[kind].Command; c != nil {
			out[kind] = *c
		}
	}
	return out, r
}

func TestDetection(t *testing.T) {
	t.Parallel()
	t.Run("node", func(t *testing.T) {
		pkg := `{"scripts": {"build": "tsc", "test": "vitest run", "lint": "eslint ."}, "dependencies": {"left-pad": "1.0.0"}}`
		found, r := commandsOf(t, map[string]string{"package.json": pkg, "tsconfig.json": "{}", "src/a.test.ts": "", "pnpm-workspace.yaml": ""})
		if found["build"] != "npm run build" || found["test"] != "npm test" || found["lint"] != "npm run lint" || !slices.Equal(r.Stacks, []string{"node"}) {
			t.Fatal(found, r.Stacks)
		}
		if !strings.Contains(r.byCheck["Dependencies are locked"].Note, "node") || r.byCheck["Type checking in place"].Note != "tsconfig.json" {
			t.Error(r.Checks)
		}
	})
	t.Run("node stub test and lockfile", func(t *testing.T) {
		found, r := commandsOf(t, map[string]string{"package.json": `{"scripts": {"test": "echo \"Error: no test specified\" && exit 1"}, "devDependencies": {"x": "1"}}`,
			"pnpm-lock.yaml": ""})
		if found["build"] != "builtin:no-build-step" || found["test"] != "" || found["lint"] != "" || r.byCheck["Dependencies are locked"].Status != "pass" {
			t.Fatal(found)
		}
	})
	t.Run("bazel", func(t *testing.T) {
		found, r := commandsOf(t, map[string]string{"MODULE.bazel": "module(name = 'x')\n", "package.json": "{}", "BUILD.bazel": ""})
		if found["build"] != "bazel build //..." || found["test"] != "bazel test //..." || found["lint"] != "" ||
			!strings.Contains(r.byCheck["Build definition present"].Note, "MODULE.bazel") {
			t.Fatal(found)
		}
	})
	t.Run("go", func(t *testing.T) {
		found, r := commandsOf(t, map[string]string{"go.mod": "module x\n\ngo 1.22\n", "x_test.go": "package x\n", ".golangci.yml": ""})
		if found["build"] != "go build ./..." || found["test"] != "go test ./..." || found["lint"] != "golangci-lint run" ||
			r.byCheck["Type checking in place"].Note != "statically typed language" {
			t.Fatal(found)
		}
	})
	t.Run("rust", func(t *testing.T) {
		found, r := commandsOf(t, map[string]string{"Cargo.toml": "[package]\nname = 'x'\n"})
		if found["test"] != "cargo test --quiet" || r.byCheck["Dependencies are locked"].Status != "fail" {
			t.Fatal(found)
		}
	})
	t.Run("python", func(t *testing.T) {
		needPython(t)
		found, r := commandsOf(t, map[string]string{"pyproject.toml": "[tool.pytest.ini_options]\n[tool.ruff]\n[tool.mypy]\n", "requirements.txt": "requests>=2\n", "tests/test_a.py": ""})
		if found["build"] != "builtin:python-syntax" || found["test"] != "python3 -m pytest -q" || found["lint"] != "ruff check ." ||
			r.byCheck["Dependencies are locked"].Status != "fail" || r.byCheck["Formatter configured"].Status != "pass" {
			t.Fatal(found)
		}
	})
	t.Run("make targets, included files too", func(t *testing.T) {
		found, _ := commandsOf(t, map[string]string{"Makefile": "include extra.mk\nbuild:\n\t@true\n", "extra.mk": "test:\n\t@true\n", "go.mod": "module x\n"})
		if found["build"] != "make build" || found["test"] != "make test" || found["lint"] != "go vet ./..." {
			t.Fatal(found)
		}
	})
	t.Run("MACH's own files are not the project's code", func(t *testing.T) {
		_, r := commandsOf(t, map[string]string{".claude/skills/mach-intent/scripts/cell.py": "x = 1\n", ".factory/bin/mach": "x\n", ".claude/skills/x/tests/test_a.py": "",
			"README.md": ""})
		if len(r.Stacks) != 0 || r.byCheck["Tests exist"].Status != "fail" {
			t.Fatal(r.Stacks)
		}
	})
}

func TestAnEmptyFolder(t *testing.T) {
	t.Parallel()
	p := testkit.New(t)
	p.Root = &cli.Command{Name: "mach", Sub: Commands()}
	if err := os.RemoveAll(p.Path(".git")); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(p.Path("README.md"))
	r := audit(t, p, "--no-run")
	if r.ReadinessScore != 3 || r.ReadinessTier != "Bronze" || !slices.Equal(r.Blockers, []string{"There is no build command.", "There is no runnable test suite."}) {
		t.Fatalf("%d %s %v", r.ReadinessScore, r.ReadinessTier, r.Blockers)
	}
}

func TestTheGateFollowsTheReport(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	needPython(t)
	p := project(t, hardened())
	p.Mach("audit", "gate").Refused(CodeMissing)
	audit(t, p)
	var g GateResult
	p.Mach("audit", "gate").OK().Into(&g)
	if !g.Allowed || *g.Tier != "Gold" || g.HumanReviewRequired {
		t.Fatalf("%+v", g)
	}
	if msg, _ := p.Mach("audit", "gate", "--max-age-days", "0").Refused(CodeStale); !strings.Contains(msg, "more than audit.max_age_days (0) allows") {
		t.Fatal(msg)
	}
	p.Write("app/more.py", "x = 1\n")
	p.Commit("change")
	p.Mach("audit", "gate").OK().Into(&g)
	if !g.Allowed || !strings.Contains(g.Note, "the main branch has moved since") {
		t.Fatalf("a Gold audit stays good when the main branch moves: %+v", g)
	}
}

func TestTheGateRefusesBronzeAndFlagsSilver(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	needPython(t)
	p := project(t, hardened(), "tests/test_core.py", failingTest)
	audit(t, p)
	if msg, _ := p.Mach("audit", "gate").Refused(CodeBronze); !strings.Contains(msg, "The baseline tests do not pass.") {
		t.Fatal(msg)
	}
	p.Write("tests/test_core.py", passingTest)
	p.Write(".factory/config.json", `{"audit": {"gold": 99}}`)
	p.Commit("fix")
	audit(t, p)
	var g GateResult
	p.Mach("audit", "gate").OK().Into(&g)
	if *g.Tier != "Silver" || !g.HumanReviewRequired {
		t.Fatalf("%+v", g)
	}
}

func TestTheScorecard(t *testing.T) {
	t.Parallel()
	needPython(t)
	total := 0
	for _, p := range Pillars {
		total += p.Weight
	}
	if total != 100 {
		t.Fatal(total)
	}
	p := project(t, hardened(), "tests/test_core.py", failingTest)
	r := audit(t, p)
	words := r.Words()
	for _, said := range []string{"Bronze  (BLOCKED)", "BLOCKER: The baseline tests do not pass.", "FAIL  0/10 Every test passes", "??    0/2  Main branch protected"} {
		if !strings.Contains(words, said) {
			t.Errorf("%q not in\n%s", said, words)
		}
	}
	for _, pillar := range Pillars {
		sum := 0
		for _, c := range r.Checks {
			if c.Pillar == pillar.Key {
				sum += c.Max
			}
		}
		if sum != pillar.Weight {
			t.Errorf("%s: %d", pillar.Key, sum)
		}
	}
}

func TestASlowCommandIsANoteAndMovesNeitherScoreNorTier(t *testing.T) {
	t.Parallel()
	files := map[string]string{"README.md": "# Sample\n\n" + strings.Repeat("A sample project for the audit. ", 10) + "\n",
		"app/core.py": "def add(a, b):\n    return a + b\n", "tests/test_core.py": "import unittest\n"}
	needPython(t)
	plain := audit(t, project(t, files), "--no-run", "--test-cmd", "go test ./...")
	flagged := audit(t, project(t, files), "--no-run", "--test-cmd", "go test -count=1 ./...")
	if plain.SlowCommands != nil {
		t.Fatal(plain.SlowCommands)
	}
	if plain.ReadinessScore != flagged.ReadinessScore || plain.ReadinessTier != flagged.ReadinessTier || !slices.Equal(plain.Recommendations, flagged.Recommendations) {
		t.Fatal("a finding moved the score")
	}
	if len(flagged.SlowCommands) != 1 || flagged.SlowCommands[0] != (SlowEntry{Kind: "test", Command: "go test -count=1 ./...", Flag: "-count=1", Tool: "Go",
		Line: "go test -count=1 ./...", Instead: "go test ./..."}) {
		t.Fatalf("%+v", flagged.SlowCommands)
	}
	var notes []string
	for _, n := range flagged.Notes {
		if strings.Contains(n, "-count=1") {
			notes = append(notes, n)
		}
	}
	if len(notes) != 1 || !strings.HasSuffix(notes[0], "This note does not change the score.") {
		t.Fatal(notes)
	}
}

func TestASuiteOverAMinuteSaysWhatABuildDoesWithIt(t *testing.T) {
	t.Parallel()
	sec := func(f float64) *float64 { return &f }
	if SuiteTimeNote(sec(60)) != "" || SuiteTimeNote(nil) != "" {
		t.Fatal("no sentence at a minute or less")
	}
	says := SuiteTimeNote(sec(231.4))
	for _, s := range []string{"One run of the whole suite takes 231.4 seconds", "MACH runs it at checkpoints", "only the ticket's own tests in between"} {
		if !strings.Contains(says, s) {
			t.Error(s)
		}
	}
	p := project(t, map[string]string{"app/core.py": "x = 1\n", "tests/test_core.py": "import unittest\n"})
	r := inspect(context.Background(), p.Dir, config.Default())
	command := "x"
	for _, c := range []struct {
		seconds float64
		note    string
		score   int
	}{{12, "12.0 seconds.", 5}, {231.4, "231.4 seconds." + says, 5}, {400, "400.0 seconds." + SuiteTimeNote(sec(400)), 0}} {
		pass := func(s float64) CommandRun { return CommandRun{Command: &command, Status: "pass", Seconds: &s} }
		runs := map[string]CommandRun{"build": pass(1), "test": pass(c.seconds), "lint": pass(1)}
		for _, check := range r.score(context.Background(), runs, nil, true).checks {
			if check.Check == "Suite finishes in under 5 minutes" && (check.Note != c.note || check.Score != c.score) {
				t.Errorf("%v: %+v", c.seconds, check)
			}
		}
	}
}

// The planned fixture (0.38.1) carried on: the audit is recorded in the waiting ticket's lifecycle, and the build's start
// rule (work.Audit) then reads the report this package wrote.
func TestFixturePlannedTicketIsAuditedAndMayBuild(t *testing.T) {
	t.Parallel()
	needPython(t)
	p := testkit.Fixture(t, "planned")
	p.Root = &cli.Command{Name: "mach", Sub: Commands()}
	r := audit(t, p, "--lint-cmd", "true")
	if r.ReadinessTier == "" {
		t.Fatal("no tier")
	}
	data, err := os.ReadFile(p.Path(".factory/worktrees/LOCAL-001/lifecycle.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var audits []string
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		var e work.Event
		if json.Unmarshal([]byte(line), &e) == nil && e.Station == "audit" {
			audits = append(audits, e.Type)
		}
	}
	if !slices.Equal(audits, []string{work.Entered, work.GateEvaluated, work.Exited}) {
		t.Fatal(audits)
	}
	cfg := config.Default()
	state := work.Audit(context.Background(), p.Dir, cfg, time.Now())
	want := map[string]string{"Gold": "ok", "Silver": "ok", "Bronze": "bronze"}[r.ReadinessTier]
	if state.State != want {
		t.Fatalf("%s: %+v", r.ReadinessTier, state)
	}
}

// 0.38.1's report (building fixture) is read, and written back without losing a field.
func TestFixtureReportReadsAndWritesBack(t *testing.T) {
	t.Parallel()
	p := testkit.Fixture(t, "building")
	before := p.Read(".factory/audit-report.json")
	r := ReadReport(p.Dir)
	if r == nil || r.ReadinessTier != "Gold" || r.Head == nil {
		t.Fatalf("%+v", r)
	}
	if err := store.Write(ReportFile(p.Dir), r); err != nil {
		t.Fatal(err)
	}
	var a, b map[string]any
	_ = json.Unmarshal([]byte(before), &a)
	_ = json.Unmarshal([]byte(p.Read(".factory/audit-report.json")), &b)
	for k := range a {
		if _, ok := b[k]; !ok {
			t.Errorf("lost %s", k)
		}
	}
	if r := ProjectCommands(config.Default(), r); !strings.Contains(r["test"], "unittest") {
		t.Errorf("the report's test command is the project's: %v", r)
	}
	_ = filepath.Join
}

// The audit runs in the project's own folder as it is. When a file that is not committed fails it, the notes suggest
// a clean checkout, and the audit run that way passes on what is committed and leaves nothing behind.
func TestAFailedAuditSuggestsACleanCheckoutAndOneRunsOnWhatIsCommitted(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	needPython(t)
	p := project(t, hardened())
	p.Write("tests/test_not_committed.py", failingTest)
	r := audit(t, p)
	if r.Commands["test"].Status != "fail" || !strings.Contains(strings.Join(r.Notes, "\n"), "--clean-checkout") {
		t.Fatalf("%s\n%s", r.Commands["test"].Status, strings.Join(r.Notes, "\n"))
	}
	r = audit(t, p, "--clean-checkout")
	if r.Commands["test"].Status != "pass" || len(r.Blockers) != 0 {
		t.Fatalf("on what is committed the tests pass: %s %v\n%s", r.Commands["test"].Status, r.Blockers, strings.Join(r.Notes, "\n"))
	}
	if !strings.Contains(strings.Join(r.Notes, "\n"), "ran in a clean checkout of commit") {
		t.Errorf("the notes say where the commands ran:\n%s", strings.Join(r.Notes, "\n"))
	}
	if p.Exists(".factory/cache/audit-checkout") {
		t.Error("the clean checkout was left behind")
	}
}
