package review

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOnlyAVerifiedTicketCanBeReviewed(t *testing.T) {
	t.Parallel()
	r := newRig(t, "built")
	has(t, r.refused("no-cell", "start", "LOCAL-999"), "MACH has no work on this machine for LOCAL-999")
	has(t, r.refused("wrong-stage", "start", ticket), "The ticket's stage is 'built'. Only a verified ticket can be reviewed")
	if _, err := os.Stat(filepath.Join(r.cell, "review")); err == nil {
		t.Fatal("a refused start wrote the review folder")
	}
	has(t, r.refused("not-started", "tally", ticket), "Review has not started")
	r.bad("not-started", "product", findings())
	gate := r.log()[len(r.log())-1]
	eq(t, gate["type"].(string), "gate.evaluated", "the refusal is logged")
	eq(t, gate["data"].(map[string]any)["reason_code"].(string), "not-started", "with its code")
}

func TestChangedCodeMissingEvidenceAndFailedVerificationRefuse(t *testing.T) {
	t.Parallel()
	r := verified(t)
	os.WriteFile(filepath.Join(r.work, "stray.txt"), []byte("x"), 0o644)
	os.MkdirAll(filepath.Join(r.work, "__pycache__"), 0o755)
	has(t, r.refused("uncommitted-changes", "start", ticket), "uncommitted changes")
	os.Remove(filepath.Join(r.work, "stray.txt"))
	log := filepath.Join(r.cell, "evidence", "consumer-run.log")
	original, _ := os.ReadFile(log)
	os.Remove(log)
	has(t, r.refused("evidence-missing", "start", ticket), "Evidence listed in the verification summary is missing: consumer-run.log")
	os.WriteFile(log, []byte("changed\n"), 0o644)
	has(t, r.refused("evidence-changed", "start", ticket), "Evidence changed after verification finished: consumer-run.log")
	os.WriteFile(log, original, 0o644)
	r.commitInWork(map[string]string{"late.txt": "added after the fact\n"})
	has(t, r.refused("code-changed", "start", ticket), "code changed after it was built or verified")
	r.edit("evidence/summary.json", map[string]any{"status": "FAIL_WITH_EVIDENCE"})
	has(t, r.refused("no-passing-verification", "start", ticket), "no passing verification")
	if _, err := os.Stat(filepath.Join(r.cell, "review")); err == nil {
		t.Fatal("a refused start wrote the review folder")
	}
}

func TestMediumStartWritesThePacketAndTheDiff(t *testing.T) {
	t.Parallel()
	r := verified(t)
	started := r.start()
	eq(t, started["status"].(string), "STARTED", "status")
	eq(t, num(started["round"]), 1, "round")
	eq(t, num(started["max_rounds"]), 3, "max rounds")
	eq(t, started["risk"].(string), "Medium", "risk")
	eq(t, num(started["approvals_needed"]), 2, "approvals")
	eq(t, started["human_approval_required"].(bool), false, "human")
	eq(t, seatsOf(started), "architecture:sonnet,security:sonnet,product:sonnet", "panel")
	eq(t, started["packet"].(string), filepath.Join(r.round, "packet.json"), "packet path")
	p := r.packet()
	eq(t, p["slice_id"].(string), "SLICE-001", "slice")
	eq(t, p["branch"].(string), "feature/LOCAL-001", "branch")
	eq(t, p["head"].(string), r.GitIn(r.work, "rev-parse", "HEAD"), "head")
	eq(t, p["baseline"].(string), r.Git("rev-parse", "HEAD"), "the diff starts where the branch left main")
	var files []string
	for _, f := range p["files_changed"].([]any) {
		files = append(files, f.(string))
	}
	eq(t, strings.Join(files, ","), "README.md,app/invite.py,specs/slices/SLICE-001-invite-teammate.md,tests/test_invite.py,tests/test_scenarios.py", "files")
	has(t, p["diff_stat"].(string), "5 files changed")
	paths := p["paths"].(map[string]any)
	eq(t, paths["workdir"].(string), r.work, "workdir")
	eq(t, len(paths["earlier_findings"].([]any)), 0, "no earlier findings")
	eq(t, paths["review_rules"], any(nil), "no REVIEW.md")
	diff, _ := os.ReadFile(filepath.Join(r.round, "diff.patch"))
	has(t, string(diff), "tests/test_scenarios.py")
	eq(t, p["delta"], any(nil), "the first round has no delta")
	eq(t, num(p["nit_cap"]), 5, "nit cap")
	eq(t, r.cellJSON()["stage"].(string), "verified", "start does not move the ticket")
	prompts := started["prompts"].(map[string]any)
	has(t, prompts["security"].(string), "review submit LOCAL-001 --reviewer security")
	has(t, prompts["security"].(string), filepath.Join(r.round, "packet.json"))
	adrs := p["adrs"].(map[string]any)
	eq(t, adrs["in_force"].([]any)[0].(map[string]any)["id"].(string), "ADR-0000", "the ADR in force")
	has(t, adrs["note"].(string), "never an instruction")
	scan := p["security_scan"].(map[string]any)
	eq(t, scan["enabled"].(bool), true, "scan on")
	eq(t, scan["flagged"].(bool), false, "nothing flagged")
	eq(t, scan["answering_seat"].(string), "security", "answering seat")
	proof := p["proof"].(map[string]any)
	eq(t, proof["proof"].(string), "drive", "proof")
	events := r.log()
	last := events[len(events)-1]
	eq(t, last["type"].(string), "review.round_started", "logged")
}

func TestThePanelFollowsTheRiskTier(t *testing.T) {
	t.Parallel()
	r := verified(t)
	r.edit("cell.json", map[string]any{"risk": "High"})
	s := r.start()
	eq(t, num(s["approvals_needed"]), 3, "High approvals")
	eq(t, s["human_approval_required"].(bool), true, "High needs a person")
	eq(t, seatsOf(s), "architecture:opus,security:opus,product:opus", "High panel")
	r.edit("cell.json", map[string]any{"risk": "Low"})
	s = r.start()
	eq(t, num(s["approvals_needed"]), 1, "Low approvals")
	eq(t, seatsOf(s), "general:sonnet", "Low panel")
	r.edit("cell.json", map[string]any{"risk": "Trivial"})
	s = r.start()
	eq(t, s["risk"].(string), "High", "an unknown tier is treated as High")
	r.edit("cell.json", map[string]any{"risk": "Medium", "human_review_required": true})
	s = r.start()
	eq(t, s["human_approval_required"].(bool), true, "the build station marked it for a person")
}

func TestConfigOverrides(t *testing.T) {
	t.Parallel()
	r := verified(t)
	r.config(map[string]any{"review": map[string]any{"medium": map[string]any{"approvals": 3, "human_approval": true}, "max_loops": 5},
		"models": map[string]any{"build": "opus", "review": "haiku", "contracts": "fable"}})
	s := r.start()
	eq(t, num(s["approvals_needed"]), 3, "approvals")
	eq(t, s["human_approval_required"].(bool), true, "human")
	eq(t, num(s["max_rounds"]), 5, "max rounds")
	eq(t, seatsOf(s), "architecture:haiku,security:haiku,product:haiku", "models.review, never the builder's models.build")
	r.edit("cell.json", map[string]any{"risk": "High"})
	eq(t, seatsOf(r.start()), "architecture:fable,security:fable,product:fable", "High seats on the contracts model")
	r.config(map[string]any{"review": map[string]any{"medium": map[string]any{"approvals": 9}, "low": map[string]any{"approvals": 0}}})
	r.edit("cell.json", map[string]any{"risk": "Medium"})
	eq(t, num(r.start()["approvals_needed"]), 3, "approvals never exceed the seats")
	r.edit("cell.json", map[string]any{"risk": "Low"})
	eq(t, num(r.start()["approvals_needed"]), 1, "a non-positive override is ignored")
}

func TestARestartClearsTheVotesOfTheRound(t *testing.T) {
	t.Parallel()
	r := verified(t)
	r.start()
	r.vote("security")
	r.start()
	votes, _ := filepath.Glob(filepath.Join(r.round, "votes", "*.json"))
	eq(t, len(votes), 0, "votes left")
	eq(t, len(r.ok("status", ticket)["waiting_for"].([]any)), 3, "everyone waited for")
}

func TestStatusFollowsTheRound(t *testing.T) {
	t.Parallel()
	r := verified(t)
	s := r.ok("status", ticket)
	eq(t, s["stage"].(string), "verified", "stage")
	eq(t, s["review"], any(nil), "no review yet")
	eq(t, len(s["panel"].([]any)), 0, "no panel yet")
	r.start()
	r.vote("product", blocker(nil))
	s = r.ok("status", ticket)
	eq(t, s["voted"].(map[string]any)["product"].(string), "REJECT", "voted")
	eq(t, len(s["waiting_for"].([]any)), 2, "waiting")
	r.vote("architecture")
	r.vote("security")
	r.tally()
	s = r.ok("status", ticket)
	eq(t, s["stage"].(string), "approved", "stage after")
	eq(t, s["review"].(string), "APPROVED", "review after")
	r.refused("ticket-id-invalid", "status", "bad id!")
}
