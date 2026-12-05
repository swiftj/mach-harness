package build

import (
	"mach/internal/testkit"
	"os"
	"strings"
	"testing"
	"time"

	"mach/internal/station/build/core"
	"mach/internal/station/build/suite"
	"mach/internal/store"
	"mach/internal/work"
)

// tests/test_build.py StartTest

func TestStartRecordsThePlanAndTheBaseline(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	f := newFixture(t, "planned")
	var a StartAnswer
	f.Mach("build", "start", ticket).OK().Into(&a)
	if a.Status != "STARTED" || a.Tasks != 5 || a.Next != "T01 [test]" || work.Val(a.TestCmd) != testCmd {
		t.Fatalf("start answered %+v", a)
	}
	rec := f.build().Record
	if rec.Suite != "green" || rec.Loop != 0 || strings.Join(rec.Tasks[0].Files, ",") != "tests/test_invite.py" ||
		strings.Join(rec.Tasks[1].Files, ",") != "app/invite.py" {
		t.Fatalf("build.json: suite %q loop %d tasks %+v", rec.Suite, rec.Loop, rec.Tasks[:2])
	}
	if f.cell().Stage != work.Building {
		t.Fatalf("stage %s", f.cell().Stage)
	}
	if !strings.Contains(f.refused("already-started", "build", "start", ticket), "already started") {
		t.Fatal("a second start is not refused as already started")
	}
}

func TestStartDoesNotTrustASingleFileCommandThatFailsItsCheck(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	f := newFixture(t, "planned")
	f.config(map[string]any{"build": map[string]any{"commands": map[string]any{"test_file": "python3 -c 'import sys; sys.exit(3)' {files}"}}})
	var a struct {
		Alone suite.FileCheck `json:"new_tests_run_alone"`
	}
	f.Mach("build", "start", ticket).OK().Into(&a)
	if a.Alone.Trusted || !strings.Contains(a.Alone.Why, "not when run on its own") {
		t.Fatalf("the check: %+v", a.Alone)
	}
	if f.build().Record.TestFileCmd != nil {
		t.Fatal("an untrusted single-file command was recorded")
	}
}

func TestNextGivesTheTaskAndItsSpecText(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	f := started(t)
	var a struct {
		Task         string   `json:"task"`
		CompleteWith string   `json:"complete_with"`
		Progress     string   `json:"progress"`
		Files        []string `json:"files"`
		Spec         struct {
			Requirements []struct {
				ID string `json:"id"`
			} `json:"requirements"`
			Matrix struct {
				Rules []string `json:"rules"`
				Cases int      `json:"cases"`
			} `json:"matrix"`
		} `json:"spec"`
	}
	f.Mach("build", "next", ticket).OK().Into(&a)
	if a.Task != "T01" || a.CompleteWith != "red" || a.Progress != "0 of 5 done" || strings.Join(a.Files, ",") != "tests/test_invite.py" {
		t.Fatalf("next: %+v", a)
	}
	if strings.Join(a.Spec.Matrix.Rules, ",") != "R1,R2,R3,R4,R5" || a.Spec.Matrix.Cases != 16 {
		t.Fatalf("the matrix: %+v", a.Spec.Matrix)
	}
	found := false
	for _, r := range a.Spec.Requirements {
		found = found || r.ID == "FR-03"
	}
	if !found {
		t.Fatal("FR-03 is not in the spec excerpt")
	}
}

func TestStartGates(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	f := newFixture(t, "planned")
	auditAt := func(tier string, ago time.Duration, head string) {
		if head == "" {
			head = strings.TrimSpace(f.Git("rev-parse", "HEAD"))
		}
		blockers := []string{}
		if tier == "Bronze" {
			blockers = []string{"The baseline tests do not pass."}
		}
		f.Record(".factory/audit-report.json", map[string]any{"timestamp": store.Stamp(f.Now().Add(-ago)), "head": head, "readiness_tier": tier,
			"blockers": blockers, "commands": map[string]any{"test": map[string]any{"command": testCmd}}})
	}
	if err := os.Remove(f.Path(".factory", "audit-report.json")); err != nil {
		t.Fatal(err)
	}
	f.refused("audit-missing", "build", "start", ticket)
	auditAt("Gold", 31*24*time.Hour, "")
	if !strings.Contains(f.refused("audit-stale", "build", "start", ticket), "31 days ago") {
		t.Fatal("a 31-day-old audit is not called stale")
	}
	auditAt("Bronze", 0, strings.Repeat("0", 40))
	f.refused("audit-stale", "build", "start", ticket)
	auditAt("Bronze", 0, "")
	f.refused("audit-bronze", "build", "start", ticket)
	auditAt("Silver", 0, "")
	f.put(map[string]string{"stray.txt": "x"})
	words := f.refused("uncommitted-changes", "build", "start", ticket)
	if !strings.Contains(words, "A person commits them on feature/LOCAL-001") || !strings.Contains(words, "stash push --include-untracked") {
		t.Fatalf("the refusal: %s", words)
	}
	if err := os.Remove(f.work + "/stray.txt"); err != nil {
		t.Fatal(err)
	}
	var a StartAnswer
	f.Mach("build", "start", ticket).OK().Into(&a)
	if !a.Audit.HumanReviewRequired || !humanReview(f.build()) {
		t.Fatal("a Silver repository's build does not need a person's review")
	}
}

func TestHighRiskAlwaysNeedsAPerson(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	f := newFixture(t, "planned")
	b := f.build()
	if err := b.UpdateInfo(func(c *work.Cell) error { high := "High"; c.Risk = &high; return nil }); err != nil {
		t.Fatal(err)
	}
	f.Mach("build", "start", ticket).OK()
	if required := f.cell().HumanReviewRequired; required == nil || !*required {
		t.Fatal("a High-risk ticket's build does not need a person's review")
	}
}

func TestStartBringsTheBranchUpToDateWithMain(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	f := newFixture(t, "planned")
	f.Write("app/later.py", "VALUE = 1\n")
	f.Commit("later work on main")
	f.audit()
	var a StartAnswer
	f.Mach("build", "start", ticket).OK().Into(&a)
	if a.SyncedWithMain == nil || !strings.Contains(*a.SyncedWithMain, "brought up to date") {
		t.Fatalf("synced_with_main: %v", a.SyncedWithMain)
	}
	if !isFile(f.work + "/app/later.py") {
		t.Fatal("main's file is not in the working copy")
	}
	if !strings.HasPrefix(f.log()[0], "Merge main into feature/LOCAL-001 before building") {
		t.Fatalf("the branch's last commit: %s", f.log()[0])
	}
	if f.build().Record.Baseline != strings.TrimSpace(f.GitIn(f.work, "rev-parse", "HEAD")) {
		t.Fatal("the build's diff does not start after the merge")
	}
}

func TestStartWithAConflictIsTheBuildersToResolve(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "planned")
	f.put(map[string]string{"README.md": "# Sample\n\nticket side\n"})
	f.GitIn(f.work, "commit", "-qam", "ticket edit")
	f.Write("README.md", "# Sample\n\nmain side\n")
	f.Commit("main edit")
	f.audit()
	words := f.refused("main-conflict", "build", "start", ticket)
	if !strings.Contains(words, "README.md") || !strings.Contains(words, "resolve-main") {
		t.Fatalf("the refusal: %s", words)
	}
	if strings.TrimSpace(f.GitIn(f.work, "status", "--porcelain")) != "" {
		t.Fatal("a failed merge was not undone")
	}
}

const hardeningTicket = "---\nid: LOCAL-001\ntitle: \"Harden\"\nstate: open\nlabels: [\"repo-hardening\"]\n---\n"

func TestBronzeAllowsOnlyHardeningTickets(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	f := newFixture(t, "planned")
	f.Record(".factory/audit-report.json", map[string]any{"timestamp": store.Stamp(f.Now()), "head": strings.TrimSpace(f.Git("rev-parse", "HEAD")),
		"readiness_tier": "Bronze", "blockers": []string{"x"}, "commands": map[string]any{"test": map[string]any{"command": testCmd}}})
	f.Write(".factory/tickets/LOCAL-001.md", hardeningTicket)
	var a StartAnswer
	f.Mach("build", "start", ticket).OK().Into(&a)
	if !a.Audit.HumanReviewRequired {
		t.Fatal("a hardening ticket on Bronze does not need a person's review")
	}
	baseline := f.build().Record.BaselineRun
	if f.build().Record.Suite != "green" || baseline == nil || baseline.Note != "Hardening ticket: started from a passing suite." ||
		baseline.FailingAtStart == nil || *baseline.FailingAtStart != "" {
		t.Fatalf("baseline_run: %+v", baseline)
	}
}

func TestHardeningTicketRecordsASuiteThatWasAlreadyFailing(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	f := newFixture(t, "planned")
	f.Write(".factory/tickets/LOCAL-001.md", hardeningTicket)
	f.config(map[string]any{"build": map[string]any{"commands": map[string]any{"test": `python3 -c 'print("FAIL: test_old"); raise SystemExit(1)'`}}})
	f.Mach("build", "start", ticket).OK()
	baseline := f.build().Record.BaselineRun
	if f.build().Record.Suite != "red" || baseline == nil || !strings.Contains(baseline.Note, "already failing at the start") ||
		baseline.FailingAtStart == nil || !strings.Contains(*baseline.FailingAtStart, "FAIL: test_old") {
		t.Fatalf("baseline_run: %+v", baseline)
	}
}

func TestAuditGateOffAndAFailingBaseline(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	f := newFixture(t, "planned")
	f.config(map[string]any{"build": map[string]any{"require_audit": false, "commands": map[string]any{"test": "python3 -c 'raise SystemExit(3)'"}}})
	if !strings.Contains(f.refused("baseline-red", "build", "start", ticket), "already fail on the ticket's branch") {
		t.Fatal("the failing baseline's refusal")
	}
	if err := os.Remove(f.Path(".factory", "audit-report.json")); err != nil {
		t.Fatal(err)
	}
	f.config(map[string]any{"build": map[string]any{"require_audit": false}})
	if !strings.Contains(f.refused("no-test-command", "build", "start", ticket), "No test command is known") {
		t.Fatal("no test command")
	}
	command := `MACH_PROBE=1 python3 -c 'import os, sys; sys.exit(0 if os.environ.get("MACH_PROBE") == "1" else 9)'`
	var a StartAnswer
	f.Mach("build", "start", ticket, "--test-cmd", command).OK().Into(&a)
	if work.Val(a.TestCmd) != command {
		t.Fatalf("test_cmd %v", a.TestCmd)
	}
}

func TestNoBaselineNeedsTheGateOffAndIsRecorded(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "planned")
	f.refused("no-baseline-not-allowed", "build", "start", ticket, "--no-baseline", "new project")
	f.config(map[string]any{"build": map[string]any{"require_audit": false}})
	f.Mach("build", "start", ticket, "--test-cmd", "python3 -c 'raise SystemExit(5)'", "--no-baseline", "new project, no tests yet").OK()
	rec := f.build().Record
	if rec.Suite != "unknown" || rec.Deviations[0].Type != "no-baseline" {
		t.Fatalf("suite %q deviations %+v", rec.Suite, rec.Deviations)
	}
}

func TestAChangedSpecOrAnUngroomedTicketRefuses(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "planned")
	f.refused("no-cell", "build", "start", "LOCAL-404")
	spec := work.Val(f.cell().SpecPath)
	f.put(map[string]string{spec: f.ReadIn(spec) + "\nA change after it was finalized.\n"})
	f.GitIn(f.work, "commit", "-qam", "edit spec")
	f.refused("spec-changed", "build", "start", ticket)
	g := newFixture(t, "groomed")
	if !strings.Contains(g.refused("wrong-stage", "build", "start", ticket), "not 'planned'") {
		t.Fatal("a groomed ticket's start")
	}
}

// tests/test_build.py LateIsolationTest: a ticket groomed before the repository had history gets its working copy at the
// start.
func TestATicketWithoutAWorkingCopyGetsOneAtTheStart(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	f := newFixture(t, "planned")
	spec := work.Val(f.cell().SpecPath)
	text := f.ReadIn(spec)
	f.Git("worktree", "remove", "--force", f.work)
	f.Git("branch", "-D", "feature/LOCAL-001")
	b := f.build()
	if err := b.UpdateInfo(func(c *work.Cell) error { c.Isolation, c.Branch, c.Checkout = "none", nil, ""; return nil }); err != nil {
		t.Fatal(err)
	}
	f.Write(spec, text)
	f.config(map[string]any{"build": map[string]any{"require_audit": false}})
	if !strings.Contains(f.refused("spec-uncommitted", "build", "start", ticket, "--test-cmd", testCmd), "Commit "+spec) {
		t.Fatal("an uncommitted spec")
	}
	f.Commit("the spec")
	var a StartAnswer
	f.Mach("build", "start", ticket, "--test-cmd", testCmd).OK().Into(&a)
	if work.Val(a.Branch) != "feature/LOCAL-001" || !isFile(f.work+"/"+spec) {
		t.Fatalf("start answered %+v", a)
	}
	if c := f.cell(); c.Isolation != "worktree" || work.Val(c.Branch) != "feature/LOCAL-001" {
		t.Fatalf("cell.json: %+v", c)
	}
}

// tests/test_build.py NoTestCommandTest

func hardeningWithoutCommand(t *testing.T) *fixture {
	f := newFixture(t, "planned")
	f.Record(".factory/audit-report.json", map[string]any{"timestamp": store.Stamp(f.Now()), "head": strings.TrimSpace(f.Git("rev-parse", "HEAD")),
		"readiness_tier": "Bronze", "blockers": []string{"x"}, "commands": map[string]any{"test": map[string]any{"command": nil}}})
	f.Write(".factory/tickets/LOCAL-001.md", hardeningTicket)
	return f
}

func TestTheStartWithNoTestCommandRecordsNothingAndSaysBothWaysForward(t *testing.T) {
	t.Parallel()
	f := hardeningWithoutCommand(t)
	words := f.refused("no-test-command", "build", "start", ticket)
	for _, want := range []string{"No test command is known for LOCAL-001", "Nothing was recorded and the ticket stays planned", "--test-cmd (not given)",
		"no test command in .factory/audit-report.json", `mach build start LOCAL-001 --test-cmd "<command>"`, "it need not run yet",
		"mach build set-commands LOCAL-001"} {
		if !strings.Contains(words, want) {
			t.Fatalf("the refusal lacks %q: %s", want, words)
		}
	}
	if f.cell().Stage != work.Planned || f.build().Started() {
		t.Fatal("something was recorded")
	}
	var a StartAnswer
	f.Mach("build", "start", ticket, "--test-cmd", "mach-test-tool-not-installed-yet -q").OK().Into(&a)
	baseline := f.build().Record.BaselineRun
	if baseline == nil || !strings.Contains(baseline.Skipped, "could not run at the start") || baseline.Passed != nil || baseline.Command != nil {
		t.Fatalf("baseline_run: %+v", baseline)
	}
}

func TestACommandSetInTheSettingsIsEnough(t *testing.T) {
	t.Parallel()
	f := hardeningWithoutCommand(t)
	f.config(map[string]any{"build": map[string]any{"commands": map[string]any{"test": testCmd}}})
	var a StartAnswer
	f.Mach("build", "start", ticket).OK().Into(&a)
	if work.Val(a.TestCmd) != testCmd {
		t.Fatalf("test_cmd %v", a.TestCmd)
	}
}

func TestABuildWithNoTestCommandIsGivenOneAndFinishes(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	f := hardeningWithoutCommand(t)
	f.Mach("build", "start", ticket, "--test-cmd", testCmd).OK()
	f.edit(func(r *core.Record) { // what 0.22.0 recorded: building, with no test command
		r.TestCmd, r.TestFileCmd, r.TestOne, r.TestFileCheck, r.Suite = nil, nil, nil, nil, "unknown"
	})
	f.put(map[string]string{"tests/test_invite.py": redTest})
	words := f.refused("no-test-command", "build", "red", ticket, "T01")
	if !strings.Contains(words, "No test command is known for this build") || !strings.Contains(words, "set-commands LOCAL-001") {
		t.Fatalf("the refusal: %s", words)
	}
	f.refused("already-started", "build", "start", ticket)
	var set CommandsAnswer
	f.Mach("build", "set-commands", ticket, "--test-cmd", testCmd, "--reason", "the project runs unittest from tests/").OK().Into(&set)
	if set.Status != "COMMANDS_SET" || len(set.Changed) != 1 || set.Changed[0].Old != nil || set.Suite == nil || *set.Suite.Passed {
		t.Fatalf("set-commands answered %+v", set)
	}
	if set.NewTestsRunAlone == nil || !set.NewTestsRunAlone.Trusted {
		t.Fatal("the single-file check was not made again")
	}
	if f.ReadIn("tests/test_invite.py") != redTest {
		t.Fatal("the uncommitted file was touched")
	}
	d := f.build().Record.Deviations
	if d[len(d)-1].Type != "test-command-set" {
		t.Fatalf("deviations %+v", d)
	}
	f.Mach("build", "red", ticket, "T01").OK()
	f.through("T02", "T05")
	f.Mach("build", "finish", ticket).OK()
}
