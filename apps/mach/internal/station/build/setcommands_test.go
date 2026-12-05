package build

import (
	"encoding/json/v2"
	"mach/internal/testkit"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"mach/internal/station/build/core"
	"mach/internal/station/build/report"
	"mach/internal/work"
)

const newCmd = "python3 -m unittest discover -s tests -p 'test_*.py'"

// commandDeviations are the deviations a command's change recorded, with the fields set-commands adds.
func (f *fixture) commandDeviations(kind string) []map[string]any {
	var out []map[string]any
	for _, d := range f.build().Record.Deviations {
		if d.Type != kind {
			continue
		}
		var m map[string]any
		_ = json.Unmarshal(core.Raw(d), &m)
		out = append(out, m)
	}
	return out
}

// tests/test_build.py SetCommandsTest

func TestChangingTheCommandMidBuildUndoesNothing(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	f := started(t)
	f.through("T01", "T02")
	commits := f.log()
	var a CommandsAnswer
	f.Mach("build", "set-commands", ticket, "--test-cmd", newCmd, "--lint-cmd", "python3 -c 'pass'", "--reason", "the project names its test files test_*.py").OK().Into(&a)
	if len(a.Changed) != 2 || a.Changed[0].Command != "test" || a.Changed[1].Command != "lint" || a.Suite == nil || !*a.Suite.Passed || a.Suite.Command != newCmd {
		t.Fatalf("set-commands answered %+v", a)
	}
	if !slices.Equal(f.log(), commits) {
		t.Fatal("something was committed or undone")
	}
	rec := f.build().Record
	if rec.Suite != "green" || work.Val(rec.TestCmd) != newCmd || rec.Tasks[2].Done() || !rec.Tasks[1].Done() {
		t.Fatalf("build.json after set-commands: %q %v", rec.Suite, rec.TestCmd)
	}
	f.through("T03", "T05")
	if last := f.build().Record.Tasks[4]; last.TestRun.Command == nil || *last.TestRun.Command != newCmd {
		t.Fatalf("the next whole-suite run is not the new command's: %+v", last.TestRun)
	}
	f.Mach("build", "set-commands", ticket, "--test-cmd", newCmd, "--reason", "same again").OK().Into(&a)
	if a.Status != "UNCHANGED" || len(f.commandDeviations("test-command-set")) != 1 {
		t.Fatalf("an unchanged command: %+v", a)
	}
	f.Mach("build", "set-commands", ticket, "--test-cmd", testCmd, "--reason", "back to the audit's command", "--by=Dana Smith", "--via=floor").OK()
	changes := f.commandDeviations("test-command-set")
	if changes[1]["by"] != "Dana Smith" || changes[1]["recorded_by"] != "a person, in the Factory Floor" || changes[0]["by"] != nil {
		t.Fatalf("deviations %v", changes)
	}
	f.Mach("build", "finish", ticket).OK()
	r, _, _ := report.Read(f.build().Root())
	if r.Tests.ReusedFrom != "" || r.Tests.Command != testCmd || r.Lint.Status != "pass" {
		t.Fatalf("the report's tests %+v lint %+v", r.Tests, r.Lint)
	}
	if g := f.gate("build.set-commands"); g["outcome"] != "pass" || g["reason_code"] != "commands-set" {
		t.Fatalf("the gate %v", g)
	}
}

func TestSetCommandsInARevisionRound(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	f := started(t)
	f.through("T01", "T05")
	f.Mach("build", "finish", ticket).OK()
	head := strings.TrimSpace(f.GitIn(f.work, "rev-parse", "HEAD"))
	f.Record(".factory/worktrees/LOCAL-001/evidence/results.json", map[string]any{"head": head})
	words := f.refused("wrong-stage", "build", "set-commands", ticket, "--test-cmd", newCmd, "--reason", "x")
	if !strings.Contains(words, "is built and verification has already judged this build") || !strings.Contains(words, "mach build revise") {
		t.Fatalf("the refusal: %s", words)
	}
	f.Mach("build", "revise", ticket).OK()
	f.Mach("build", "set-commands", ticket, "--test-cmd", newCmd, "--reason", "review found the suite skipped files").OK()
	d := f.commandDeviations("test-command-set")
	if d[0]["during"] != "revision round 1" || d[0]["loop"] != float64(1) {
		t.Fatalf("the deviation %v", d)
	}
	f.Mach("build", "add-task", ticket, "--kind", "docs", "--text", "Explain (FR-01)", "--file", "README.md").OK()
	f.put(map[string]string{"README.md": "# Sample\n\nRound 1.\n"})
	f.Mach("build", "done", ticket, "R1-T01").OK()
	f.Mach("build", "finish", ticket).OK()
}

func TestOnABuiltTicketAPassingCommandLeavesTheFinishStanding(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	f := started(t)
	f.through("T01", "T05")
	f.Mach("build", "finish", ticket).OK()
	commits := f.log()
	var a CommandsAnswer
	f.Mach("build", "set-commands", ticket, "--test-cmd", newCmd, "--reason", "the project names its test files test_*.py").OK().Into(&a)
	if a.Status != "COMMANDS_SET" || a.Stage != work.Built || a.Build != BuiltStands || !*a.Suite.Passed || !strings.Contains(a.Next, "verify start LOCAL-001") {
		t.Fatalf("set-commands answered %+v", a)
	}
	if !slices.Equal(f.log(), commits) || f.cell().Stage != work.Built {
		t.Fatal("the build moved")
	}
	r, _, _ := report.Read(f.build().Root())
	head := strings.TrimSpace(f.GitIn(f.work, "rev-parse", "HEAD"))
	if r.Status != "BUILT" || r.Head != head || r.Tests.Command != newCmd || !r.Tests.Passed || r.Tests.RanOn != head {
		t.Fatalf("the report %+v", r.Tests)
	}
	if len(r.CommandsChangedAfterFinish) != 1 || !strings.Contains(string(r.CommandsChangedAfterFinish[0]), "the finish stands") {
		t.Fatalf("commands_changed_after_finish %s", r.CommandsChangedAfterFinish)
	}
}

func TestOnABuiltTicketAFailingCommandReopensTheBuild(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	f := started(t)
	f.through("T01", "T05")
	f.Mach("build", "finish", ticket).OK()
	commits := f.log()
	var a CommandsAnswer
	f.Mach("build", "set-commands", ticket, "--test-cmd", "python3 -c 'import sys; sys.exit(1)'", "--reason", "the suite should run the slow checks").OK().Into(&a)
	if a.Stage != work.Building || a.Build != BuiltReopened || *a.Suite.Passed || a.TaskAdded != "C-T01" || !strings.Contains(a.Next, "--already-done") {
		t.Fatalf("set-commands answered %+v", a)
	}
	if !slices.Equal(f.log(), commits) {
		t.Fatal("a commit was lost")
	}
	r, _, _ := report.Read(f.build().Root())
	if r.Status != "REOPENED" {
		t.Fatalf("the report's status %s", r.Status)
	}
	rec := f.build().Record
	if len(rec.Tasks) != 6 || rec.Tasks[5].Done() || rec.Suite != "red" {
		t.Fatalf("the tasks %+v", rec.Tasks)
	}
	if !strings.Contains(f.read("plan.md"), "- [ ] C-T01 [impl] Make the whole suite pass with the new test command") {
		t.Fatal("plan.md")
	}
	f.refused("suite-red", "build", "green", ticket, "C-T01", "--already-done", "x")
	f.Mach("build", "set-commands", ticket, "--test-cmd", testCmd, "--reason", "the slow checks are not part of this project's suite").OK()
	f.Mach("build", "green", ticket, "C-T01", "--already-done", "the suite passes with the project's command").OK()
	f.Mach("build", "finish", ticket).OK()
	r, _, _ = report.Read(f.build().Root())
	if r.Status != "BUILT" || r.Tests.Command != testCmd {
		t.Fatalf("the report %+v", r.Tests)
	}
	entered := f.events("station.entered")
	found := false
	for _, e := range entered {
		found = found || e.Data["reopened"] == "commands-changed"
	}
	if !found {
		t.Fatal("no station.entered reopened")
	}
}

func TestOnABuiltTicketUncommittedFilesAreSetAsideByAPersonFirst(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	f := started(t)
	f.through("T01", "T05")
	f.Mach("build", "finish", ticket).OK()
	f.put(map[string]string{"scratch.txt": "x\n"})
	words := f.refused("uncommitted-changes", "build", "set-commands", ticket, "--test-cmd", newCmd, "--reason", "x")
	if !strings.Contains(words, "uncommitted changes (scratch.txt)") || !strings.Contains(words, "stash push --include-untracked") {
		t.Fatalf("the refusal: %s", words)
	}
}

func TestSetCommandsRefusalsSayWhatToDo(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	f := started(t)
	f.refused("no-reason", "build", "set-commands", ticket, "--test-cmd", newCmd, "--reason", "  ")
	f.refused("nothing-to-set", "build", "set-commands", ticket, "--reason", "x")
	f.refused("command-unparsable", "build", "set-commands", ticket, "--test-cmd", "pytest 'open", "--reason", "x")
	f.refused("command-empty", "build", "set-commands", ticket, "--test-cmd", " ", "--reason", "x")
	if work.Val(f.build().Record.TestCmd) != testCmd {
		t.Fatal("a refusal changed the command")
	}
	g := newFixture(t, "planned")
	g.refused("not-started", "build", "set-commands", ticket, "--test-cmd", newCmd, "--reason", "x")
}

func TestACommandThatCannotRunYetIsAcceptedAndSaid(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	f := started(t)
	var a CommandsAnswer
	f.Mach("build", "set-commands", ticket, "--test-cmd", "mach-test-tool-not-installed-yet", "--reason", "the hardening ticket installs it in T02").OK().Into(&a)
	if !strings.Contains(a.Suite.NotRun, "cannot run yet") || f.build().Record.Suite != "unknown" {
		t.Fatalf("set-commands answered %+v", a.Suite)
	}
	f.put(map[string]string{"tests/test_invite.py": redTest})
	f.Mach("build", "red", ticket, "T01").OK()
	f.put(map[string]string{"app/invite.py": impl})
	if !strings.Contains(f.refused("command-missing", "build", "green", ticket, "T02"), "'mach-test-tool-not-installed-yet' is not installed or not on PATH") {
		t.Fatal("the missing tool")
	}
	f.Mach("build", "set-commands", ticket, "--test-cmd", testCmd, "--reason", "the tool is not part of this ticket after all").OK()
	f.Mach("build", "green", ticket, "T02").OK()
}

// tests/test_build_setup.py SetCommandsSetupTest

const setupScript = `import os, sys
log = sys.argv[1]
with open(log, "a") as out:
    out.write(os.getcwd() + "\n")
if len(sys.argv) > 2:
    print("setup could not reach the package index")
    sys.exit(int(sys.argv[2]))
`

type setupTools struct{ script, log string }

func newSetupTools(t *testing.T) setupTools {
	dir := t.TempDir()
	s := setupTools{script: filepath.Join(dir, "setup_step.py"), log: filepath.Join(dir, "setup.log")}
	if err := os.WriteFile(s.script, []byte(setupScript), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(s.log, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	return s
}

func (s setupTools) command(exit string) string {
	c := "python3 " + s.script + " " + s.log
	if exit != "" {
		c += " " + exit
	}
	return c
}

func (s setupTools) ranIn(t *testing.T) []string {
	data, err := os.ReadFile(s.log)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Fields(string(data))
}

func TestSetCommandsRecordsAndRunsTheSetupCommand(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	f := started(t)
	s := newSetupTools(t)
	var a CommandsAnswer
	f.Mach("build", "set-commands", ticket, "--setup-cmd", s.command(""), "--reason", "the project installs with a script").OK().Into(&a)
	if a.Status != "COMMANDS_SET" || !a.Setup.Ran || !*a.Setup.Passed {
		t.Fatalf("set-commands answered %+v %+v", a, a.Setup)
	}
	if ran := s.ranIn(t); len(ran) != 1 {
		t.Fatalf("ran in %v", ran)
	}
	d := f.commandDeviations("setup-command-set")
	if len(d) != 1 || d[0]["old"] != nil || d[0]["new"] != s.command("") || d[0]["command"] != "setup" {
		t.Fatalf("deviation %v", d)
	}
	f.Mach("build", "set-commands", ticket, "--setup-cmd", s.command(""), "--reason", "run it again").OK().Into(&a)
	if a.Status != "UNCHANGED" || len(s.ranIn(t)) != 2 || len(f.commandDeviations("setup-command-set")) != 1 {
		t.Fatalf("the same command again: %+v", a)
	}
}

func TestAFailingSetupIsRecordedSaidAndTheBuildCarriesOn(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	f := started(t)
	s := newSetupTools(t)
	var a CommandsAnswer
	f.Mach("build", "set-commands", ticket, "--setup-cmd", s.command("4"), "--reason", "try it").Into(&a)
	if a.Status != "SETUP_FAILED" || *a.Setup.Passed || !strings.Contains(a.Setup.Output, "setup could not reach the package index") ||
		!strings.Contains(a.Setup.Next, "set-commands LOCAL-001 --setup-cmd") {
		t.Fatalf("set-commands answered %+v %+v", a, a.Setup)
	}
	if work.Val(f.build().Record.SetupCmd) != s.command("4") {
		t.Fatal("the setup command is not recorded")
	}
	f.put(map[string]string{"tests/test_invite.py": redTest})
	words := f.refused("setup-failed", "build", "red", ticket, "T01")
	if !strings.Contains(words, "The setup command") {
		t.Fatalf("the refusal: %s", words)
	}
	f.Mach("build", "set-commands", ticket, "--setup-cmd", s.command(""), "--reason", "the command that works").OK()
	f.Mach("build", "red", ticket, "T01").OK()
}

func TestSetupWithATestCommandSetsBoth(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	f := started(t)
	s := newSetupTools(t)
	var a CommandsAnswer
	f.Mach("build", "set-commands", ticket, "--setup-cmd", s.command(""), "--test-cmd", testCmd+" -p 'test_*.py'", "--reason", "both").OK().Into(&a)
	if len(a.Changed) != 1 || a.Changed[0].Command != "test" || !*a.Setup.Passed || work.Val(f.build().Record.TestCmd) != testCmd+" -p 'test_*.py'" {
		t.Fatalf("set-commands answered %+v", a)
	}
	if !strings.Contains(f.refused("nothing-to-set", "build", "set-commands", ticket, "--reason", "nothing"), "--setup-cmd") {
		t.Fatal("nothing to set")
	}
}
