package joined_test

import (
	"mach/internal/testkit"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mach/internal/work"
)

// Where the merge station hands a ticket back to the others because main moved after the approval. From 0.38.1's
// approved fixture. From tests/test_merge.py RevalidationTest.

// Main moved cleanly: the merge brings main into the branch, runs the project's suite on the result and lands it with
// the change record on top of the brought-up-to-date commit.
func TestMainMovedCleanlyIsBroughtInRetestedAndMerged(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	b := onBelt(t, "approved")
	approved := strings.TrimSpace(b.GitIn(b.work, "rev-parse", "HEAD"))
	b.Write("app/later.py", "VALUE = 1\n")
	b.Commit("Later work on main")
	if plan := b.ok("merge", "plan", ticketID, "--by-person"); plan["behind_main"] != true || plan["allowed"] != true {
		t.Fatalf("merge plan: %v", plan)
	}
	done := b.merged()
	landed, _ := done["landed_commit"].(string)
	if landed == "" || landed == approved {
		t.Fatalf("merge run: %v", done)
	}
	revalidated, _ := done["revalidated"].(map[string]any)
	if parent := strings.TrimSpace(b.Git("rev-parse", landed+"^")); revalidated == nil || parent != revalidated["head"] {
		t.Errorf("the change record does not sit on the revalidated commit: %v, parent %s", revalidated, parent)
	}
	if !b.Exists("app/invite.py") || !b.Exists("app/later.py") {
		t.Error("main lacks the ticket's code or main's own later work")
	}
}

// Main moved with a conflict: the approval is void, the builder resolves it with build resolve-main (no round used),
// and the ticket is verified and reviewed again on the resolved merge before it lands.
func TestAConflictWithMainIsResolvedByTheBuilderThenVerifiedReviewedAndMerged(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	b := onBelt(t, "approved")
	approved := strings.TrimSpace(b.GitIn(b.work, "rev-parse", "HEAD"))
	b.Write("README.md", "# Sample\n\nmain rewrote this\n")
	mainHead := strings.TrimSpace(b.Commit("Main rewrites the README"))
	loop := b.json("build.json")["loop"]

	msg, _ := b.Mach("merge", "run", ticketID, "--by-person").Refused("revalidation-conflict")
	if !strings.Contains(msg, "README.md") || !strings.Contains(msg, "mach build resolve-main") {
		t.Errorf("the refusal does not name the file and the command this program runs: %s", msg)
	}
	cell := b.json("cell.json")
	conflict, _ := cell["main_conflict"].(map[string]any)
	if cell["stage"] != "built" || cell["review"] != "VOID" || conflict["during"] != "revalidate" {
		t.Fatalf("after the conflict: stage %v, review %v, main_conflict %v", cell["stage"], cell["review"], conflict)
	}
	if d := b.json("review/decision.json"); d["outcome"] != "VOID" {
		t.Errorf("review/decision.json: %v", d["outcome"])
	}
	if strings.TrimSpace(b.GitIn(b.work, "rev-parse", "HEAD")) != approved || strings.TrimSpace(b.GitIn(b.work, "status", "--porcelain")) != "" {
		t.Fatal("the refused merge left the branch changed")
	}

	b.ok("build", "resolve-main", ticketID)
	b.put(map[string]string{"README.md": "# Sample\n\nRound 1.\n\nmain rewrote this\n"})
	resolved := b.ok("build", "resolve-main", ticketID, "--done")
	if resolved["status"] != "RESOLVED" || !strings.Contains(str(resolved, "next"), "verified and reviewed again") {
		t.Fatalf("resolve-main --done: %v", resolved)
	}
	head := strings.TrimSpace(b.GitIn(b.work, "rev-parse", "HEAD"))
	if parents := strings.Fields(b.GitIn(b.work, "log", "-1", "--format=%P")); len(parents) != 2 || parents[0] != approved || parents[1] != mainHead {
		t.Errorf("the resolution is not a merge of main into the approved commit: %v", parents)
	}
	if got := b.json("build.json")["loop"]; got != loop {
		t.Errorf("resolving main used a round: loop %v, was %v", got, loop)
	}
	if report := b.json("build-report.json"); report["head"] != head {
		t.Errorf("build-report.json's head %v is not the resolved merge %s", report["head"], head)
	}
	if _, ok := b.json("cell.json")["main_conflict"]; ok {
		t.Error("main_conflict is still in cell.json")
	}

	if v := b.verify(); v["status"] != "PASS" {
		t.Fatalf("verify on the resolved merge: %v", v)
	}
	if d := b.review(); d["outcome"] != "APPROVED" {
		t.Fatalf("review again: %v", d)
	}
	b.merged()
	if text, err := os.ReadFile(b.Path("README.md")); err != nil || !strings.Contains(string(text), "main rewrote this") || !strings.Contains(string(text), "Round 1.") {
		t.Errorf("main's README after the merge: %s", text)
	}
}

// Main moved and a test outside the ticket's files now fails: nothing is merged and no round is used; a person sends it
// back to the builder (merge send-back), whose revision takes the merge's findings.
func TestATestFailingOutsideTheTicketIsSentBackToTheBuilder(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	b := onBelt(t, "approved")
	b.Write("tests/test_clash.py", "import unittest\n\nclass C(unittest.TestCase):\n    def test_clash(self):\n        import app.invite\n        self.fail('main now disagrees with this ticket')\n")
	mainBefore := strings.TrimSpace(b.Commit("Main adds a test that disagrees"))

	r := b.Mach("merge", "run", ticketID, "--by-person")
	out := map[string]any{}
	r.Into(&out)
	if out["status"] != "TESTS_FAILED_OUTSIDE" {
		t.Fatalf("merge run ended with %d: %v", r.Code, out)
	}
	if strings.TrimSpace(b.Git("rev-parse", "main")) != mainBefore || b.cellRecord().Stage == work.Merged {
		t.Fatal("something was merged")
	}
	b.Mach("merge", "send-back", ticketID).Refused("not-a-person")
	sent := b.ok("merge", "send-back", ticketID, "--by-person")
	if sent["status"] != "SENT_BACK" {
		t.Fatalf("merge send-back: %v", sent)
	}
	if d := b.json("review/decision.json"); d["outcome"] != "REJECTED" || d["rejected_by"] != "merge station" {
		t.Errorf("review/decision.json: %v %v", d["outcome"], d["rejected_by"])
	}
	findings := filepath.Join(b.cell, "review", "merge-findings.md")
	if text, err := os.ReadFile(findings); err != nil || !strings.Contains(string(text), "main now disagrees") {
		t.Fatalf("merge-findings.md: %v %s", err, text)
	}
	if revised := b.ok("build", "revise", ticketID, "--findings", findings); revised["status"] != "REVISING" {
		t.Fatalf("build revise: %v", revised)
	}
	if b.cellRecord().Stage != work.Building {
		t.Fatalf("stage %s", b.cellRecord().Stage)
	}
}
