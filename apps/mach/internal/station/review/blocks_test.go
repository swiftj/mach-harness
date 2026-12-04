package review

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mach/internal/testkit"
)

// unit is a round over a bare ticket folder, for the packet's blocks and the citation rules alone.
func unit(t *testing.T, spec map[string]any) (*round, *rig) {
	t.Helper()
	r := verified(t)
	r.writeJSON(filepath.Join(r.cell, "spec.json"), spec)
	rd, err := load(mustTicket(t, r))
	if err != nil {
		t.Fatal(err)
	}
	rd.packet = &Packet{Round: 1}
	return rd, r
}

func cites(t *testing.T, rd *round, check func(context.Context, string, string) error, rule, code, want string) {
	t.Helper()
	err := check(context.Background(), "Finding 1", rule)
	if code == "" {
		if err != nil {
			t.Fatalf("%s: %v", rule, err)
		}
		return
	}
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("%s: wanted %q, got %v", rule, want, err)
	}
}

func TestPrincipleCitations(t *testing.T) {
	t.Parallel()
	rows := []any{
		map[string]any{"id": "PP-01", "revision": 1, "statement": "A MUST b.", "answer": "applies", "upheld_by": []any{"INV-02"}, "reason": nil},
		map[string]any{"id": "PP-02", "revision": 1, "statement": "C MUST d.", "answer": "exception", "upheld_by": []any{}, "reason": "Agreed with legal."},
		map[string]any{"id": "PP-03", "revision": 1, "statement": "x MUST y.", "answer": "does_not_apply", "upheld_by": []any{}, "reason": "Not here."},
	}
	rd, r := unit(t, map[string]any{"principles": rows})
	cites(t, rd, rd.checkPrincipleCitation, "PP-01", "", "")
	cites(t, rd, rd.checkPrincipleCitation, "PP-03 plainly applies", "", "")
	cites(t, rd, rd.checkPrincipleCitation, "FR-04", "", "")
	cites(t, rd, rd.checkPrincipleCitation, "PP-09", "principle-citation", "does not list")
	cites(t, rd, rd.checkPrincipleCitation, "PP-02", "principle-citation", "not the panel's to reopen")
	block := rd.packetPrinciples()
	eq(t, len(block.Applies), 1, "applies")
	eq(t, block.Exceptions[0].DecidedBy, "the product manager", "decided by")
	eq(t, string(block.Exceptions[0].Reason), `"Agreed with legal."`, "reason")
	if block.NotAssessed != nil {
		t.Fatal("no not-assessed lines")
	}
	why := "PP-04 came with the project lending, brought in here on 2026-11-20, after this slice was written."
	r.writeJSON(filepath.Join(r.cell, "spec.json"), map[string]any{"principles": rows, "principles_not_assessed": []any{
		map[string]any{"id": "PP-04", "revision": 2, "statement": "A loan MUST NOT be changed after signing.", "reason": why}}})
	block = rd.packetPrinciples()
	eq(t, block.NotAssessed[0], `PP-04 (revision 2) "A loan MUST NOT be changed after signing.": not assessed. `+why, "the line")
	has(t, block.NotAssessedNote, "not a finding by itself")
	cites(t, rd, rd.checkPrincipleCitation, "PP-04", "", "")
	r.writeJSON(filepath.Join(r.cell, "spec.json"), map[string]any{"slice_id": "SLICE-001"})
	if rd.packetPrinciples() != nil {
		t.Fatal("a spec without the section gets no block")
	}
	cites(t, rd, rd.checkPrincipleCitation, "PP-01", "principle-citation", "does not list")
}

const owner = "Data protection officer (@acme/privacy)"

func packText() string {
	return "---\nid: POL-privacy\ntitle: Privacy\nowner: " + owner + "\nstatus: active\napplies-to:\n  - topic:privacy\n---\n\n# Privacy\n\n" +
		"- **POL-privacy-01:** An invitation email MUST name the workspace that sent it.\n" +
		"- **POL-privacy-02:** Personal data MUST NOT be sent to a service outside the EU region.\n"
}

func TestPolicyCitationsAndThePacketsPacks(t *testing.T) {
	t.Parallel()
	rows := []any{map[string]any{"pack": "POL-privacy", "sha256": "abc", "answer": "concerns", "concerns": []any{map[string]any{
		"statement_id": "POL-privacy-02", "statement": "Personal data MUST NOT be sent to a service outside the EU region.", "why": "Outside the EU.",
		"owner": owner, "resolution": "accepted", "by": "Data protection officer", "on": "2026-11-20", "words": "For the pilot."}}}}
	rd, r := unit(t, map[string]any{"policies": rows})
	r.Write(".factory/worktrees/LOCAL-001/policies/POL-privacy.md", packText())
	rd.cell.Policies = []byte(`{"packs": [{"id": "POL-privacy", "copy": "policies/POL-privacy.md", "title": "Privacy", "owner": "` + owner + `"}]}`)
	rd.packet.Policies = rd.packetPolicies(context.Background())
	pack := rd.packet.Policies.Packs[0]
	eq(t, pack.ID+" "+strings.Join(pack.Seats, ",")+" "+strings.Join(pack.Statements, ","), "POL-privacy security POL-privacy-01,POL-privacy-02", "pack")
	eq(t, string(pack.AcceptedByOwner[0].Words), `"For the pilot."`, "the owner's words")
	has(t, pack.AcceptedByOwner[0].Note, "Not the panel's to reopen")
	cites(t, rd, rd.checkPolicyCitation, "POL-privacy-01", "", "")
	cites(t, rd, rd.checkPolicyCitation, "POL-privacy", "", "")
	cites(t, rd, rd.checkPolicyCitation, "FR-04", "", "")
	cites(t, rd, rd.checkPolicyCitation, "POL-brand-01", "policy-citation", "does not list POL-brand")
	cites(t, rd, rd.checkPolicyCitation, "POL-privacy-07", "policy-citation", "is not a statement of POL-privacy")
	cites(t, rd, rd.checkPolicyCitation, "POL-privacy-02", "policy-citation", "accepted by its owner")
	r.writeJSON(filepath.Join(r.cell, "spec.json"), map[string]any{"slice_id": "SLICE-001"})
	if rd.packetPolicies(context.Background()) != nil {
		t.Fatal("a spec without the section gets no block")
	}
}

func amendment(n int, undone bool) map[string]any {
	words := fmt.Sprintf("Decision number %d.", n)
	var moved []any
	removed := []any{}
	if n == 1 {
		words = "Leave the reminder emails out of this slice; SLICE-008 will carry them."
		moved = []any{map[string]any{"ids": []any{"FR-31", "FR-32"}, "to": "SLICE-008", "told": nil}}
		removed = []any{"FR-31", "FR-32"}
	}
	row := map[string]any{"n": n, "by": "Dana Smith", "at": fmt.Sprintf("2026-11-2%dT10:00:00+00:00", n), "decided_at": fmt.Sprintf("2026-11-2%dT09:00:00+00:00", n),
		"words": words, "summary": fmt.Sprintf("Summary of amendment %d.", n), "drafted_by": "the contract engineer", "base_revision": 1,
		"from_sha256": strings.Repeat("a", 64), "to_sha256": strings.Repeat("b", 64), "commit": strings.Repeat("c", 40), "diff": "--- a\n+++ b\n",
		"ids_removed": removed, "ids_added": []any{}, "moved": orEmpty(moved), "effects_added": []any{}, "told": nil, "undone": nil}
	if undone {
		row["undone"] = map[string]any{"by": "Lee Park", "at": "2026-11-29T10:00:00+00:00", "words": "Put it back.", "recorded_by": "x", "commit": nil}
	}
	return row
}

func TestTheReviewShowsTheSpecsAmendments(t *testing.T) {
	t.Parallel()
	product := map[string]any{"slice_id": "SLICE-009", "revision": 1}
	r := verified(t)
	r.edit("cell.json", map[string]any{"product": product, "amendments": []any{amendment(1, false), amendment(2, true), amendment(3, false)}})
	r.start()
	block := r.packet()["amendments"].(map[string]any)
	eq(t, block["spec"].(string), "SLICE-009 r1 + amendment 3", "label")
	rows := block["amendments"].([]any)
	eq(t, len(rows), 2, "an undone amendment is not shown")
	first := rows[0].(map[string]any)
	eq(t, first["decided_at"].(string), "2026-11-21T09:00:00+00:00", "decided at")
	eq(t, first["moved"].([]any)[0].(map[string]any)["to"].(string), "SLICE-008", "moved")
	has(t, block["note"].(string), "not the panel's to reopen")
	has(t, r.bad("amendment-citation", "architecture", findings(blocker(map[string]any{"rule": "FR-31: reminders are not sent"}))), "amendment 1 moved to SLICE-008")
	r.vote("architecture", blocker(map[string]any{"rule": "FR-01"}))

	r = verified(t)
	r.edit("cell.json", map[string]any{"product": product, "amendments": []any{amendment(1, false)}, "risk": "High"})
	r.start()
	r.cast()
	done := r.tally()
	has(t, done["next"].(string), "with the spec's amendments")
	text, _ := os.ReadFile(filepath.Join(r.round, "findings.md"))
	for _, want := range []string{"## The spec's amendments", "The spec reviewed is SLICE-009 r1 + amendment 1.",
		"Amendment 1, decided by Dana Smith on 2026-11-21T09:00:00+00:00: Summary of amendment 1.",
		`Their words: "Leave the reminder emails out of this slice; SLICE-008 will carry them."`, "Moved to SLICE-008: FR-31, FR-32."} {
		has(t, string(text), want)
	}

	r = verified(t)
	r.edit("cell.json", map[string]any{"product": product, "amendments": []any{amendment(1, true)}})
	r.start()
	if _, ok := r.packet()["amendments"]; ok {
		t.Fatal("only undone amendments: nothing to show")
	}
}

func adrText(title, status string) string {
	return "---\nstatus: " + status + "\ndate: 2026-11-01\napplies-to: [all]\n---\n\n# " + title + "\n\n## Context\n\nWhy.\n\n## Decision\n\nWhat.\n\n## Consequences\n\nThen.\n"
}

func TestABlockerMayCiteOnlyAnADRInForce(t *testing.T) {
	t.Parallel()
	r := started(t)
	r.vote("product", blocker(map[string]any{"rule": "ADR-0000"}))
	r.Write("docs/adr/0002-maybe.md", adrText("Maybe Rust", "proposed"))
	r.Write("docs/adr/0003-later.md", adrText("Accepted later", "accepted"))
	r.Commit("decisions")
	has(t, r.bad("adr-citation", "architecture", findings(blocker(map[string]any{"rule": "ADR-0042"}))), "ADR-0042, which does not exist")
	has(t, r.bad("adr-citation", "architecture", findings(blocker(map[string]any{"rule": "REVIEW.md layering; ADR-0002"}))), "ADR-0002 is proposed, not accepted")
	has(t, r.bad("adr-citation", "architecture", findings(blocker(map[string]any{"rule": "ADR-0003"}))), "ADR-0003 was accepted or changed after this ticket was planned")
	r.vote("architecture", note(map[string]any{"rule": "ADR-0002"})) // a note may mention anything
}

func TestHeadlessEvidenceIsSaidAndOtherwiseThePacketIsAsBefore(t *testing.T) {
	t.Parallel()
	r := verified(t)
	r.edit("evidence/summary.json", map[string]any{"evidence_mode": map[string]any{"mode": "headless", "reason": "browser-refused",
		"why": "The sandbox refused to start a browser.", "said": "No browser could start here."}})
	r.start()
	mode := r.packet()["evidence_mode"].(map[string]any)
	eq(t, mode["mode"].(string), "headless", "mode")
	has(t, mode["note"].(string), "Do not reject it for lacking screenshots")
	has(t, mode["why"].(string), "refused to start a browser")
	s := verified(t)
	s.start()
	if _, ok := s.packet()["evidence_mode"]; ok {
		t.Fatal("a packet with screenshots is as before")
	}
}

func TestChecksOwedAfterReleaseAreShownToEverySeat(t *testing.T) {
	t.Parallel()
	r := verified(t)
	r.edit("evidence/summary.json", map[string]any{"deferred": map[string]any{
		"AC-02": map[string]any{"route": "person", "by": "Dana Smith", "at": "2026-12-01", "reason": "The mail service is down in staging."},
		"R3":    map[string]any{"route": "setting", "reason": ""}}})
	s := r.start()
	said := s["owed_after_release"].([]any)
	eq(t, said[0].(string), "AC-02 is proven after release: Dana Smith decided it, because: The mail service is down in staging.", "a person's")
	has(t, said[1].(string), "verify.merge_with_unproven")
	eq(t, r.packet()["owed_after_release"].(map[string]any)["for_seat"].(string), "every", "every seat")
}

// The build may have brought a newer main into the branch than the project's own folder holds: the panel's diff
// starts from that newer main.
func TestTheBaseIsTheNewestMainTheBuildBroughtIn(t *testing.T) {
	t.Parallel()
	p := testkit.New(t)
	local := p.Git("rev-parse", "HEAD")
	p.Git("checkout", "-q", "-b", "upstream")
	p.Write("filters.py", "FILTERS = 1\n")
	newer := p.Commit("ticket 13, merged on the remote")
	p.Git("checkout", "-q", "-b", "feature/14", local)
	p.Git("merge", "-q", "--no-ff", "-m", "Merge main", newer)
	p.Write("search.py", "SEARCH = 1\n")
	head := p.Commit("ticket 14's own work")
	rd := &round{work: p.Dir}
	rd.build.MainMerges.Merges = append(rd.build.MainMerges.Merges, struct {
		MainCommit   string `json:"main_commit"`
		MergeCommit  string `json:"merge_commit"`
		BranchCommit string `json:"branch_commit"`
	}{MainCommit: newer})
	ctx := context.Background()
	eq(t, rd.ownBase(ctx, local, head), newer, "the newer main")
	eq(t, p.Git("diff", "--name-only", newer+".."+head), "search.py", "only this ticket's work")
	eq(t, (&round{work: p.Dir}).ownBase(ctx, local, head), local, "nothing recorded")
	rd.build.MainMerges.Merges[0].MainCommit = strings.Repeat("0", 40)
	eq(t, rd.ownBase(ctx, local, head), local, "a commit not on the branch")
}
