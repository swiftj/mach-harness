package build

import (
	"mach/internal/testkit"
	"strings"
	"testing"

	"mach/internal/store"
)

// tests/test_audit_state.py BuildStartTest: the start reads the audit through the one rule.

func TestASilverAuditLetsTheBuildStartAfterMainMoves(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	f := newFixture(t, "planned")
	f.Record(".factory/audit-report.json", map[string]any{"timestamp": store.Stamp(f.Now()), "head": strings.TrimSpace(f.Git("rev-parse", "HEAD")),
		"readiness_tier": "Silver", "blockers": []string{}, "commands": map[string]any{"test": map[string]any{"command": testCmd}}})
	f.Write("app/later.py", "VALUE = 1\n")
	f.Commit("main moves on")
	var a StartAnswer
	f.Mach("build", "start", ticket).OK().Into(&a)
	if a.Status != "STARTED" || !a.Audit.HumanReviewRequired {
		t.Fatalf("start answered %+v", a)
	}
}

func TestAFailedBaselineMakesTheAuditDueUnlessTheGateIsOff(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	f := newFixture(t, "planned")
	f.config(map[string]any{"build": map[string]any{"commands": map[string]any{"test": "python3 -c 'raise SystemExit(3)'"}}})
	if !strings.Contains(f.refused("baseline-red", "build", "start", ticket), "the readiness audit is marked due") {
		t.Fatal("the refusal")
	}
	if !isFile(f.Path(".factory", "audit-due.json")) {
		t.Fatal("the audit is not marked due")
	}
	if !strings.Contains(f.refused("audit-stale", "build", "start", ticket), "a build's tests failed before any change") {
		t.Fatal("the audit is not stale after a failed baseline")
	}
	g := newFixture(t, "planned")
	g.config(map[string]any{"build": map[string]any{"require_audit": false, "commands": map[string]any{"test": "python3 -c 'raise SystemExit(3)'"}}})
	g.refused("baseline-red", "build", "start", ticket)
	if isFile(g.Path(".factory", "audit-due.json")) {
		t.Fatal("the audit was marked due with the gate off")
	}
}

// tests/test_cell_workspace.py BuildTest: a task never writes Claude Code's configuration, and no override allows it.
func TestATaskThatWritesClaudeConfigurationIsRefused(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	f := started(t)
	before := f.log()[0]
	f.put(map[string]string{"tests/test_invite.py": redTest, ".claude/agents/extra.md": "{}\n"})
	words := f.refused("claude-config", "build", "red", ticket, "T01", "--allow-extra", "it is needed")
	if !strings.Contains(words, "T01 writes Claude Code configuration (.claude/agents/extra.md), which a ticket's workspace never holds.") {
		t.Fatalf("the refusal: %s", words)
	}
	if f.log()[0] != before {
		t.Fatal("something was committed")
	}
}

// tests/test_mach_claim.py StationsIgnoreTheClaimTest: another holder's claim is no gate on the station itself.

func TestTheBuildRunsTheSameWithAClaimInTheTicket(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	f := newFixture(t, "planned")
	f.Record(".factory/worktrees/LOCAL-001/claim.json", map[string]any{"holder": "bbbbbbbbbbbbbbbb", "stage": "planned", "step": "build",
		"at": store.Stamp(f.Now())})
	f.Mach("build", "start", ticket).OK()
	f.through("T01", "T01")
	if !strings.Contains(f.read("claim.json"), "bbbbbbbbbbbbbbbb") {
		t.Fatal("a station touched the claim")
	}
}
