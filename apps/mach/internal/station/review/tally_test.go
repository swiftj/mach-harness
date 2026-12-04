package review

import (
	"os"
	"path/filepath"
	"testing"
)

func begin(t *testing.T, risk string, config map[string]any) *rig {
	t.Helper()
	r := verified(t)
	if config != nil {
		r.config(config)
	}
	if risk != "" {
		r.edit("cell.json", map[string]any{"risk": risk})
	}
	r.start()
	return r
}

func TestEverySeatMustVoteFirst(t *testing.T) {
	t.Parallel()
	r := begin(t, "", nil)
	has(t, r.refused("votes-missing", "tally", ticket), "No vote yet from: architecture, security, product")
	r.vote("architecture")
	r.vote("product")
	has(t, r.refused("votes-missing", "tally", ticket), "No vote yet from: security. Every seat must submit")
	eq(t, r.cellJSON()["stage"].(string), "verified", "stage")
	if _, err := os.Stat(filepath.Join(r.round, "decision.json")); err == nil {
		t.Fatal("a refused tally wrote a decision")
	}
}

func TestAMediumMajorityApprovesAndNamesTheOverruledSeat(t *testing.T) {
	t.Parallel()
	r := begin(t, "", nil)
	r.vote("architecture", note(nil))
	r.vote("product", blocker(nil))
	r.vote("security")
	done := r.tally()
	eq(t, done["outcome"].(string), "APPROVED", "outcome")
	eq(t, num(done["approvals"]), 2, "approvals")
	eq(t, num(done["blockers"]), 1, "blockers")
	eq(t, done["overruled_blockers_from"].([]any)[0].(string), "product", "overruled")
	has(t, done["next"].(string), "feature/LOCAL-001 may be merged")
	cell := r.cellJSON()
	eq(t, cell["stage"].(string)+"/"+cell["review"].(string), "approved/APPROVED", "the ticket")
	text, _ := os.ReadFile(filepath.Join(r.round, "findings.md"))
	has(t, string(text), "# Review findings for LOCAL-001, round 1\n")
	has(t, string(text), "Outcome: APPROVED. architecture: APPROVE, security: APPROVE, product: REJECT.")
	has(t, string(text), "## Blockers: each must be fixed")
	has(t, string(text), "1. **Email is never validated** (product; `app/invite.py:2`). Breaks: FR-01. "+detail)
	has(t, string(text), "1. **README could say more** (architecture; no file).")
	d := r.decision()
	eq(t, d["outcome"].(string), "APPROVED", "decision")
	eq(t, d["human_approval"], any(nil), "no person")
	eq(t, r.roundDecision()["decided_at"].(string), d["decided_at"].(string), "the round's and the latest decision agree")
	eq(t, d["security_scan"].(map[string]any)["counts"].(map[string]any)["secret_candidates"].(float64), 0, "scan counts")
}

func TestAMediumRejectionReturnsTheTicketToTheBuildStation(t *testing.T) {
	t.Parallel()
	r := begin(t, "", nil)
	r.cast("architecture", "security")
	done := r.tally()
	eq(t, done["outcome"].(string), "REJECTED", "outcome")
	eq(t, len(done["overruled_blockers_from"].([]any)), 0, "nobody overruled")
	has(t, done["next"].(string), "build revise LOCAL-001 --findings "+filepath.Join(r.round, "findings.md"))
	cell := r.cellJSON()
	eq(t, cell["stage"].(string)+"/"+cell["review"].(string), "built/REJECTED", "the ticket")
	r.refused("wrong-stage", "start", ticket)
	has(t, r.refused("already-tallied", "tally", ticket), "already tallied")
}

func TestHighRisk(t *testing.T) {
	t.Parallel()
	t.Run("waits for a person after three approvals", func(t *testing.T) {
		t.Parallel()
		r := begin(t, "High", nil)
		r.cast()
		done := r.tally()
		eq(t, done["outcome"].(string), "AWAITING_HUMAN", "outcome")
		has(t, done["next"].(string), "a person must approve before merge")
		eq(t, r.cellJSON()["stage"].(string), "awaiting-human", "stage")
		events := r.log()
		eq(t, events[len(events)-1]["station"].(string), "human-approval", "the person's station is entered")
	})
	t.Run("needs every seat", func(t *testing.T) {
		t.Parallel()
		r := begin(t, "High", nil)
		r.cast("product")
		eq(t, r.tally()["outcome"].(string), "REJECTED", "outcome")
	})
}

func TestLowRiskSingleReviewer(t *testing.T) {
	t.Parallel()
	r := begin(t, "Low", nil)
	has(t, r.bad("not-a-seat", "security", findings()), "Seats: general.")
	r.vote("general")
	done := r.tally()
	eq(t, done["outcome"].(string), "APPROVED", "outcome")
	eq(t, r.cellJSON()["stage"].(string), "approved", "stage")
}

func TestTheThirdFailedRoundEscalates(t *testing.T) {
	t.Parallel()
	r := verified(t)
	r.edit("build-report.json", map[string]any{"review_loop": 2})
	os.MkdirAll(filepath.Join(r.cell, "review", "round-2"), 0o755)
	earlier := filepath.Join(r.cell, "review", "round-2", "findings.md")
	os.WriteFile(earlier, []byte("# earlier findings\n"), 0o644)
	s := r.start()
	r.round = filepath.Join(r.cell, "review", "round-3")
	eq(t, num(s["round"]), 3, "round")
	eq(t, s["packet"].(string), filepath.Join(r.round, "packet.json"), "folder")
	eq(t, r.packet()["paths"].(map[string]any)["earlier_findings"].([]any)[0].(string), earlier, "earlier findings")
	r.cast("architecture", "product")
	done := r.tally()
	eq(t, done["outcome"].(string), "ESCALATE", "outcome")
	has(t, done["next"].(string), "blocked-requires-sme")
	has(t, done["next"].(string), "A person carries it on with a fix")
	eq(t, r.cellJSON()["stage"].(string), "blocked", "stage")
	text, _ := os.ReadFile(filepath.Join(r.round, "findings.md"))
	has(t, string(text), "round 3\n")
}

func TestALastRoundCanStillBeApprovedAndMaxLoopsIsASetting(t *testing.T) {
	t.Parallel()
	r := verified(t)
	r.edit("build-report.json", map[string]any{"review_loop": 1})
	r.config(map[string]any{"review": map[string]any{"max_loops": 2}})
	eq(t, num(r.start()["max_rounds"]), 2, "max rounds")
	r.round = filepath.Join(r.cell, "review", "round-2")
	r.cast("product")
	eq(t, r.tally()["outcome"].(string), "APPROVED", "the last round escalates only when it fails")
}

func TestSecurityVetoes(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name             string
		config           map[string]any
		risk             string
		votes            map[string][]map[string]any
		outcome          string
		veto             bool
		securityBlockers int
	}{
		{"a security seat blocker cannot be outvoted", nil, "", map[string][]map[string]any{"security": {blocker(nil)}}, "REJECTED", true, 0},
		{"a security note does not veto", nil, "", map[string][]map[string]any{"security": {note(nil)}, "product": {blocker(nil)}}, "APPROVED", false, 0},
		{"the seat's veto can be switched off", map[string]any{"review": map[string]any{"security_veto": false}}, "",
			map[string][]map[string]any{"security": {blocker(nil)}}, "APPROVED", false, 0},
		{"a high security blocker from another seat is not outvoted", nil, "", map[string][]map[string]any{"product": {security("high", nil)}}, "REJECTED", true, 1},
		{"a medium one is outvoted as before", nil, "", map[string][]map[string]any{"product": {security("medium", nil)}}, "APPROVED", false, 0},
		{"no setting switches it off", map[string]any{"review": map[string]any{"security_veto": false, "medium": map[string]any{"approvals": 1}}}, "",
			map[string][]map[string]any{"product": {security("critical", nil)}}, "REJECTED", true, 1},
		{"on a single seat panel", nil, "Low", map[string][]map[string]any{"general": {security("high", nil)}}, "REJECTED", false, 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r := begin(t, c.risk, c.config)
			seats := panel3
			if c.risk == "Low" {
				seats = []string{"general"}
			}
			for _, role := range seats {
				r.vote(role, c.votes[role]...)
			}
			done := r.tally()
			eq(t, done["outcome"].(string), c.outcome, "outcome")
			d := r.decision()
			eq(t, d["security_veto"].(bool), c.veto, "security_veto")
			eq(t, num(d["security_blockers"]), c.securityBlockers, "security blockers")
			if c.securityBlockers > 0 && c.risk == "" {
				text, _ := os.ReadFile(filepath.Join(r.round, "findings.md"))
				has(t, string(text), "impact: rejects the round whatever the count.")
				eq(t, len(done["overruled_blockers_from"].([]any)), 0, "nobody overruled")
			}
		})
	}
}

func TestATuningTicket(t *testing.T) {
	t.Parallel()
	label := func(r *rig) {
		r.Write(".factory/tickets/LOCAL-001.md", "---\nid: LOCAL-001\ntitle: \"Tune\"\nstate: open\nlabels: [\"factory-tuning\"]\n---\n")
	}
	t.Run("changing other files still needs a person", func(t *testing.T) {
		t.Parallel()
		r := verified(t)
		label(r)
		s := r.start()
		eq(t, s["tuning"].(bool), true, "tuning")
		eq(t, num(s["approvals_needed"]), 3, "unanimous")
		eq(t, seatsOf(s), "architecture:opus,security:opus,product:opus", "the strongest model")
		eq(t, s["human_approval_required"].(bool), true, "a person")
		has(t, s["human_approval_reasons"].([]any)[0].(string), "changes files other than the factory's rules: README.md, app/invite.py")
	})
	t.Run("two of three is not enough, three are, even at High", func(t *testing.T) {
		t.Parallel()
		for _, rejecting := range [][]string{{"product"}, nil} {
			r := verified(t)
			label(r)
			r.edit("cell.json", map[string]any{"risk": "High", "human_review_required": true})
			r.start()
			p := r.packet()
			p["human_approval_required"], p["human_approval_reasons"] = false, []any{} // as if only rule files had changed
			r.writeJSON(filepath.Join(r.round, "packet.json"), p)
			r.cast(rejecting...)
			want := "APPROVED"
			if rejecting != nil {
				want = "REJECTED"
			}
			eq(t, r.tally()["outcome"].(string), want, "outcome")
		}
	})
	t.Run("a high security blocker still vetoes", func(t *testing.T) {
		t.Parallel()
		r := verified(t)
		label(r)
		r.start()
		r.vote("architecture", security("high", nil))
		r.vote("security")
		r.vote("product")
		eq(t, r.tally()["outcome"].(string), "REJECTED", "outcome")
	})
	for _, name := range []string{"REVIEW.md", "CLAUDE.md", "AGENTS.md", "skills/build/SKILL.md", ".claude/skills/mach-build/SKILL.md", "skills/review/references/product.md",
		"specs/slices/SLICE-009-tune.md", "tests/test_rules.py", "src/rules.test.js"} {
		if !TuningFile(name) {
			t.Errorf("%s is a rule file", name)
		}
	}
	for _, name := range []string{"skills/build/scripts/build.py", ".factory/config.json", "README.md", "app/invite.py", "templates/REVIEW.md.bak", "docs/REVIEW.md"} {
		if TuningFile(name) {
			t.Errorf("%s is not a rule file", name)
		}
	}
}

func TestATuningTicketTouchingADRsOrPacksAndAnEditedADRAreRefused(t *testing.T) {
	t.Parallel()
	r := verified(t)
	r.Write(".factory/tickets/LOCAL-001.md", "---\nid: LOCAL-001\nlabels: [\"factory-tuning\"]\n---\n")
	r.commitInWork(map[string]string{"docs/adr/0009-new.md": "---\nstatus: proposed\n---\n# New\n"})
	r.reverify()
	r.refused("tuning-touches-adrs", "start", ticket)
	os.Remove(r.Path(".factory", "tickets", "LOCAL-001.md"))
	r.start() // an added proposal is reviewed with the change
	r.commitInWork(map[string]string{"docs/adr/0000-test-project-baseline.md": "edited\n"})
	r.reverify()
	r.refused("adr-changed", "start", ticket)

	p := verified(t)
	p.Write(".factory/tickets/LOCAL-001.md", "---\nid: LOCAL-001\nlabels: [\"factory-tuning\"]\n---\n")
	p.commitInWork(map[string]string{"policies/privacy/policy.md": "# Privacy\n"})
	p.reverify()
	p.refused("tuning-touches-policies", "start", ticket)
}
