package executor

import (
	"os"
	"path"
	"strings"
	"testing"
)

// covers reports whether a file-tool rule's path pattern covers p, as Claude Code reads its permission rules (gitignore
// patterns): `*` within one segment, `**` for any number of segments, and a pattern that covers a folder covering
// everything in it.
func covers(pattern, p string) bool {
	ps := strings.Split(strings.Trim(pattern, "/"), "/")
	xs := strings.Split(strings.Trim(p, "/"), "/")
	for n := 1; n <= len(xs); n++ {
		if segments(ps, xs[:n]) {
			return true
		}
	}
	return false
}

func segments(ps, xs []string) bool {
	switch {
	case len(ps) == 0:
		return len(xs) == 0
	case ps[0] == "**":
		for i := 0; i <= len(xs); i++ {
			if segments(ps[1:], xs[i:]) {
				return true
			}
		}
		return false
	case len(xs) == 0:
		return false
	}
	ok, _ := path.Match(ps[0], xs[0])
	return ok && segments(ps[1:], xs[1:])
}

// denied is the rule of Protected that covers p, or "".
func denied(rules []string, p string) string {
	for _, r := range rules {
		pattern, ok := strings.CutPrefix(r, "Edit(/")
		if ok && covers(strings.TrimSuffix(pattern, ")"), p) {
			return r
		}
	}
	return ""
}

const shop = "/work/shop"

var ticketDir = shop + "/.factory/worktrees/LOCAL-001/"

// What an agent is told to write with the file tools (the package comment's left-hand column): never denied.
func TestEveryFileAnAgentIsToldToWriteStaysWritable(t *testing.T) {
	rules := Protected(shop, shop+"/.factory/local/claude-plugin")
	for _, rel := range []string{
		"repo/src/app.go", "repo/docs/specs/SLICE-001-sign-in.md", "repo/docs/adr/0007-use-postgres.md", "repo/contracts/api.yaml",
		"repo/package-lock.json", "repo/yarn.lock", "repo/Cargo.lock", "repo/.gitignore", "repo/.github/workflows/ci.yml",
		"lanes/L1/repo/src/a.go", "lanes/L2/repo/go.sum",
		"intent.md", "plan.md", "entry-points-draft.md", "verify-records.json",
		"evidence/checks/AC-01/driver.sh", "evidence/checks/AC-01/run.json", "evidence/checks/AC-01/flow.spec.ts", "evidence/seed.py",
		"review/round-1/findings-security.json", "review/round-2.1/findings-architecture.json",
	} {
		if r := denied(rules, ticketDir+rel); r != "" {
			t.Errorf("%s is an agent's to write, and %s denies it", rel, r)
		}
	}
	for _, p := range []string{shop + "/src/app.go", shop + "/docs/adr/0001-x.md", shop + "/.factory/observations/draft.md"} {
		if r := denied(rules, p); r != "" {
			t.Errorf("%s: %s", p, r)
		}
	}
}

// What only mach writes (the right-hand column), and Git's folders: each denied, so an execution cannot write the
// approval the merge station takes, a vote, a verdict, a build record, its own ledger entry or a Git hook.
func TestMACHsRecordsAndGitsFoldersAreDeniedToTheFileTools(t *testing.T) {
	rules := Protected(shop, shop+"/.factory/local/claude-plugin")
	for _, rel := range []string{
		"cell.json", "cell.json.lock", "lifecycle.jsonl", "rounds.json", "rounds.lock", "claim.json", "displaced.json", "takeover.json", "takeovers.jsonl",
		"spec.json", "spec.md", "principles.json", "policies/privacy.md", "adrs/ADR-0007.md", "amendments/1/after.md", "plan-brief.md",
		"plan-history/1/plan.md", "build.json", "build-report.json", "build-brief.md", "build-suite.log", "entry-points.md",
		"resolve-main-guidance.md", "person-guidance-2.md", "review-findings-1.md",
		"lanes/L1/lane.json", "lanes/.lock", "lanes/join/repo/src/a.go",
		"verify-start.json", "evidence/results.json", "evidence/summary.json", "evidence/findings.md", "evidence/test-suite.log",
		"evidence/contract-check.log", "evidence/app-run.log", "evidence/previous-1/summary.json", "evidence/mocks/home.png",
		"evidence/checks/AC-01/run.log", "evidence/checks/AC-01/app.log", "evidence/checks/AC-01/tests.log",
		"evidence/checks/AC-01/observed.txt", "evidence/checks/AC-01/exit-codes.json",
		"review/decision.json", "review/decision.json.lock", "review/merge-findings.md", "review/round-1/packet.json", "review/round-1/diff.patch",
		"review/round-2.1/delta.patch", "review/round-1/votes/security.json", "review/round-1/decision.json", "review/round-1/findings.md",
		"review/round-1/ratings.json", "review/round-1/person-findings.md",
		"repo/.git", "repo/.git/hooks/pre-commit", "lanes/L1/repo/.git", "lanes/L1/repo/.git/config",
	} {
		if denied(rules, ticketDir+rel) == "" {
			t.Errorf("%s is mach's record, and the file tools may write it", rel)
		}
	}
	for _, rel := range []string{".git/config", ".git/hooks/post-checkout", ".git/worktrees/LOCAL-001/HEAD", ".git", ".factory/config.json", ".factory/intake/ledger.json",
		".factory/audit-report.json", ".factory/audit-due.json", ".factory/inbox/14.json", ".factory/tickets/LOCAL-001.md",
		".factory/local/runner.json", ".factory/bin/mach", ".claude/skills/mach/SKILL.md"} {
		if denied(rules, shop+"/"+rel) == "" {
			t.Errorf("%s may be written by the file tools", rel)
		}
	}
}

// The package comment's table and the rules are one list: every record the rules deny is named in the table.
func TestTheTableInThePackageCommentIsTheRules(t *testing.T) {
	data, err := os.ReadFile("boundary.go")
	if err != nil {
		t.Fatal(err)
	}
	comment := string(data[:strings.Index(string(data), "package executor")])
	for _, rec := range append(append([]string{}, ticketRecords...), projectRecords...) {
		name := strings.TrimSuffix(strings.TrimPrefix(rec, ".factory/"), "/**")
		name = strings.NewReplacer("lanes/*/", "lanes/<L>/", "evidence/checks/*/", "", "review/*/", "", "review/", "", "evidence/", "", "-*.md", "-").Replace(name)
		if !strings.Contains(comment, name) {
			t.Errorf("%s is denied but not in the package comment's table (looked for %q)", rec, name)
		}
	}
}
