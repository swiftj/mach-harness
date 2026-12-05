package review

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mach/internal/testkit"
)

const reason = "We accept the verbose log line for this internal build; it is rotated hourly and fixed in the next slice."

// The test clock's day: testkit's clock starts at 2026-12-04 09:00 UTC.
const today, tomorrow, yesterday, later = "2026-12-04", "2026-12-05", "2026-12-03", "2027-01-03"

type vetoed struct {
	risk                            string
	config                          map[string]any
	architecture, security, product []map[string]any
	productSet                      bool
}

// veto is a round the security veto rejected; by default Medium, two of three seats approving and the product seat
// holding one high security blocker.
func veto(t *testing.T, v vetoed) (*rig, map[string]any) {
	t.Helper()
	r := begin(t, v.risk, v.config)
	r.vote("architecture", v.architecture...)
	r.vote("security", v.security...)
	product := v.product
	if !v.productSet {
		product = []map[string]any{security("high", nil)}
	}
	r.vote("product", product...)
	return r, r.tally()
}

func (r *rig) except(refs []string, args ...string) *testkit.Ran {
	argv := []string{"except", ticket}
	for _, ref := range refs {
		argv = append(argv, "--finding", ref)
	}
	argv = append(argv, args...)
	return r.mach(argv...)
}

func (r *rig) excepted(refs []string, args ...string) map[string]any {
	r.t.Helper()
	if len(args) == 0 {
		args = []string{"--by", "Dana Smith", "--reason", reason}
	}
	var out map[string]any
	r.except(refs, args...).OK().Into(&out)
	return out
}

func (r *rig) exceptRefused(code string, refs []string, args ...string) string {
	r.t.Helper()
	if len(args) == 0 {
		args = []string{"--by", "Dana Smith", "--reason", reason}
	}
	m, n := r.except(refs, args...).Refused(code)
	return m + " " + n
}

func (r *rig) expire() {
	for _, path := range []string{filepath.Join(r.round, "decision.json"), filepath.Join(r.cell, "review", "decision.json")} {
		d := r.readJSON(path)
		for _, item := range d["exceptions"].([]any) {
			item.(map[string]any)["expires"] = yesterday
		}
		r.writeJSON(path, d)
	}
}

func p1() []string { return []string{"1/product/1"} }

func TestALoneVetoingBlockerIsExceptedAndTheRoundTakesTheCount(t *testing.T) {
	t.Parallel()
	r, done := veto(t, vetoed{})
	eq(t, done["outcome"].(string)+"/"+itoa(num(done["approvals"])), "REJECTED/2", "vetoed")
	eq(t, r.roundDecision()["vetoing"].([]any)[0].(string), "1/product/1", "the tally records which blockers vetoed")
	votes, _ := os.ReadFile(filepath.Join(r.round, "votes", "product.json"))
	md, _ := os.ReadFile(filepath.Join(r.round, "findings.md"))
	head := r.GitIn(r.work, "rev-parse", "HEAD")
	result := r.excepted(p1(), "--by", "Dana Smith", "--reason", reason, "--expires", later)
	eq(t, result["outcome"].(string)+"/"+result["stage"].(string), "APPROVED/approved", "outcome")
	eq(t, len(result["remaining"].([]any)), 0, "nothing remains")
	d := r.roundDecision()
	eq(t, d["outcome_before_exception"].(string), "REJECTED", "before")
	eq(t, d["security_veto"].(bool), true, "the veto is still on record")
	item := d["exceptions"].([]any)[0].(map[string]any)
	for k, want := range map[string]any{"by": "Dana Smith", "round": "1", "seat": "product", "index": 1.0, "title": "Email is never validated",
		"rule": "REVIEW.md: no secrets in logs", "file": "app/invite.py", "class": "security", "impact": "high", "head": head, "reason": reason, "expires": later} {
		if item[k] != want {
			t.Fatalf("%s: got %v, want %v", k, item[k], want)
		}
	}
	eq(t, r.decision()["outcome"].(string), "APPROVED", "the latest decision agrees")
	after, _ := os.ReadFile(filepath.Join(r.round, "votes", "product.json"))
	eq(t, string(after), string(votes), "no vote is edited")
	mdAfter, _ := os.ReadFile(filepath.Join(r.round, "findings.md"))
	eq(t, string(mdAfter), string(md), "no finding is edited")
}

func TestOnlyAVetoingBlockerIsExcepted(t *testing.T) {
	t.Parallel()
	r, _ := veto(t, vetoed{product: []map[string]any{security("high", nil), blocker(map[string]any{"rule": "FR-02", "title": "A plain defect"})},
		productSet: true, security: []map[string]any{note(nil)}})
	// Two seats approve, so the count passes with the veto excepted; the ordinary blocker itself is never excepted.
	has(t, r.exceptRefused("not-vetoing", []string{"1/product/2"}), "an ordinary blocker is outvoted or fixed, never excepted")

	r, _ = veto(t, vetoed{product: []map[string]any{security("high", nil), security("critical", map[string]any{"title": "SQL built by concatenation", "line": 1})},
		productSet: true, security: []map[string]any{note(nil)}})
	has(t, r.exceptRefused("not-a-blocker", []string{"1/security/1"}), "is a note")
	has(t, r.exceptRefused("no-such-finding", []string{"1/product/9"}), "has no finding 9")
	has(t, r.exceptRefused("not-a-seat", []string{"1/general/1"}), "is not a seat on this round's panel")
	has(t, r.exceptRefused("ref-unreadable", []string{"product-1"}), "<round>/<seat>/<n>")
	has(t, r.exceptRefused("wrong-round", []string{"2/product/1"}), "only round 1")
	err := r.exceptRefused("still-rejected", []string{"1/product/1"})
	has(t, err, "would still be rejected")
	has(t, err, "1/product/2")
	has(t, r.exceptRefused("no-such-finding", []string{"1/product/1", "1/product/3"}), "has no finding 3")
	eq(t, r.cellJSON()["stage"].(string), "built", "a refusal changes nothing")
	if _, ok := r.roundDecision()["exceptions"]; ok {
		t.Fatal("a refusal wrote an exception")
	}
	both := r.excepted([]string{"1/product/1", "1/product/2"})
	eq(t, both["outcome"].(string), "APPROVED", "all at once")
}

func TestASecuritySeatBlockerStaysVetoingIfTheSettingChanges(t *testing.T) {
	t.Parallel()
	r, done := veto(t, vetoed{productSet: true, security: []map[string]any{blocker(map[string]any{"rule": "FR-03", "title": "No rate limit"})}})
	eq(t, done["outcome"].(string), "REJECTED", "vetoed")
	eq(t, r.roundDecision()["vetoing"].([]any)[0].(string), "1/security/1", "vetoing")
	r.config(map[string]any{"review": map[string]any{"security_veto": false}}) // the round's record decides, not today's file
	eq(t, r.excepted([]string{"1/security/1"})["outcome"].(string), "APPROVED", "outcome")
}

func TestARoundWithoutAStandingVetoHasNothingToExcept(t *testing.T) {
	t.Parallel()
	r, _ := veto(t, vetoed{architecture: []map[string]any{blocker(nil)}, product: []map[string]any{security("high", nil), blocker(map[string]any{"rule": "FR-02", "title": "Another"})}, productSet: true})
	d := r.roundDecision()
	eq(t, d["exceptable"].(bool), false, "the tally says no exception would pass the count")
	err := r.exceptRefused("count-failed", p1())
	has(t, err, "would still fail with every vetoing blocker excepted")
	has(t, err, "the architecture seat still rejects on 1/architecture/1")

	r, _ = veto(t, vetoed{product: []map[string]any{blocker(nil)}, productSet: true, architecture: []map[string]any{blocker(nil)}})
	eq(t, len(r.roundDecision()["vetoing"].([]any)), 0, "no vetoing")
	has(t, r.exceptRefused("count-failed", p1()), "rejected by ordinary blockers")

	r = started(t)
	r.vote("architecture")
	has(t, r.exceptRefused("not-decided", p1()), "has not been decided")
	r.vote("security")
	r.vote("product")
	r.tally()
	has(t, r.exceptRefused("not-vetoed", p1()), "was not rejected by a security veto")
}

func TestAFactoryTuningTicketIsNeverExcepted(t *testing.T) {
	t.Parallel()
	r := verified(t)
	r.Write(".factory/tickets/LOCAL-001.md", "---\nid: LOCAL-001\nlabels: [\"factory-tuning\"]\n---\n")
	r.start()
	r.vote("architecture")
	r.vote("security")
	r.vote("product", security("high", nil))
	r.tally()
	has(t, r.exceptRefused("tuning", p1()), "factory-tuning")
}

func TestTheRecount(t *testing.T) {
	t.Parallel()
	t.Run("High risk with the security seat's only blocker excepted awaits a person", func(t *testing.T) {
		t.Parallel()
		r, done := veto(t, vetoed{risk: "High", productSet: true, security: []map[string]any{security("high", nil)}})
		eq(t, done["outcome"].(string)+"/"+itoa(num(done["approvals"])), "REJECTED/2", "vetoed")
		d := r.roundDecision()
		eq(t, d["exceptable"].(bool), true, "exceptable")
		result := r.excepted([]string{"1/security/1"})
		eq(t, result["outcome"].(string)+"/"+result["stage"].(string), "AWAITING_HUMAN/awaiting-human", "outcome")
		eq(t, result["rejects_cleared"].([]any)[0].(string), "security", "cleared")
		has(t, result["next"].(string), "approve-human")
		d = r.roundDecision()
		eq(t, num(d["approvals_before_exception"])*10+num(d["approvals_after_exception"]), 23, "2 before, 3 after")
		eq(t, d["votes"].(map[string]any)["security"].(string), "REJECT", "the vote stands as cast")
		eq(t, d["human_approval"], any(nil), "an exception is not a person's approval")
		r.ok("approve-human", ticket, "--by", "Release Owner")
		eq(t, r.cellJSON()["stage"].(string), "approved", "approved")
	})
	t.Run("a seat with an excepted and an ordinary blocker still rejects", func(t *testing.T) {
		t.Parallel()
		r, _ := veto(t, vetoed{risk: "High", product: []map[string]any{security("high", nil), blocker(map[string]any{"rule": "FR-02", "title": "Plain"})}, productSet: true})
		has(t, r.exceptRefused("count-failed", p1()), "the product seat still rejects on 1/product/2")
		offer, err := New(Needs{}).ExceptionState(context.Background(), mustTicket(t, r))
		if offer != nil || err == nil {
			t.Fatal("the walkthrough would offer what except refuses")
		}
	})
	t.Run("Low risk one of one follows the recount", func(t *testing.T) {
		t.Parallel()
		r := begin(t, "Low", nil)
		r.vote("general", security("high", nil))
		done := r.tally()
		eq(t, done["outcome"].(string)+"/"+itoa(num(done["approvals"])), "REJECTED/0", "vetoed")
		eq(t, r.excepted([]string{"1/general/1"})["outcome"].(string), "APPROVED", "approved")
		eq(t, num(r.roundDecision()["approvals_after_exception"]), 1, "after")
	})
	t.Run("two vetoing blockers from two seats need both", func(t *testing.T) {
		t.Parallel()
		r, done := veto(t, vetoed{risk: "High", security: []map[string]any{security("high", map[string]any{"title": "Token in a log line", "line": 1})}})
		eq(t, num(done["approvals"]), 1, "one approval")
		r.exceptRefused("still-rejected", []string{"1/security/1"})
		r.exceptRefused("still-rejected", p1())
		result := r.excepted([]string{"1/security/1", "1/product/1"})
		eq(t, result["outcome"].(string), "AWAITING_HUMAN", "outcome")
		eq(t, num(r.roundDecision()["approvals_after_exception"]), 3, "after")
		offer := r.roundDecision()["exceptions"].([]any)
		eq(t, len(offer), 2, "both recorded")
	})
}

func TestWhoAndWhy(t *testing.T) {
	t.Parallel()
	r, _ := veto(t, vetoed{})
	has(t, r.exceptRefused("by-missing", p1(), "--by", " D ", "--reason", reason), "--by must name the person")
	has(t, r.exceptRefused("reason-missing", p1(), "--by", "Dana Smith", "--reason", "ok"), "in the person's own words")
	has(t, r.exceptRefused("expires-unreadable", p1(), "--by", "Dana Smith", "--reason", reason, "--expires", "next week"), "YYYY-MM-DD")
	has(t, r.exceptRefused("expires-past", p1(), "--by", "Dana Smith", "--reason", reason, "--expires", yesterday), "in the past")
	secret := "ghp_" + strings.Repeat("a1B2c3D4e5", 4)
	result := r.excepted(p1(), "--by", "Dana Smith", "--reason", "Accepted for now, token "+secret+" is a test one. "+strings.Repeat("x", 5000), "--expires", today)
	eq(t, result["outcome"].(string), "APPROVED", "today is not in the past")
	stored := r.roundDecision()["exceptions"].([]any)[0].(map[string]any)["reason"].(string)
	if strings.Contains(stored, secret) || len([]rune(stored)) > reasonLimit {
		t.Fatalf("the reason is not redacted and bounded: %d", len(stored))
	}

	r, _ = veto(t, vetoed{config: map[string]any{"review": map[string]any{"security_exception_by": []any{"Security Lead", "Dana Smith"}}}})
	has(t, r.exceptRefused("not-an-owner", p1(), "--by", "Someone Else", "--reason", reason), "review.security_exception_by")
	eq(t, r.excepted(p1(), "--by", "  dana   smith ", "--reason", reason)["outcome"].(string), "APPROVED", "matched without regard to case or spacing")

	r, _ = veto(t, vetoed{config: map[string]any{"review": map[string]any{"security_exception_by": []any{"Dana Smith", " "}}}})
	has(t, r.exceptRefused("owners-unreadable", p1()), "must be a list of names")
	r.config(map[string]any{"review": map[string]any{"security_exception_by": []any{}}})
	eq(t, r.excepted(p1(), "--by", "Anyone At All", "--reason", reason)["outcome"].(string), "APPROVED", "any person")
}

func TestWhenAnExceptionMayBeRecorded(t *testing.T) {
	t.Parallel()
	t.Run("not once a revision started", func(t *testing.T) {
		t.Parallel()
		r, _ := veto(t, vetoed{})
		r.edit("build.json", map[string]any{"loop": 1})
		r.edit("cell.json", map[string]any{"stage": "building"})
		has(t, r.exceptRefused("revision-started", p1()), "revision has started")
	})
	t.Run("not when the branch moved", func(t *testing.T) {
		t.Parallel()
		r, _ := veto(t, vetoed{})
		r.commitInWork(map[string]string{"late.txt": "late\n"})
		has(t, r.exceptRefused("code-changed", p1()), "is no longer the commit the panel reviewed")
	})
	t.Run("not after the merge station sent it back", func(t *testing.T) {
		t.Parallel()
		r, _ := veto(t, vetoed{})
		r.edit("review/decision.json", map[string]any{"rejected_by": "merge station"})
		has(t, r.exceptRefused("not-latest", p1()), "not the latest decision")
	})
	t.Run("an escalated round, and the limit is unchanged", func(t *testing.T) {
		t.Parallel()
		r, done := veto(t, vetoed{config: map[string]any{"review": map[string]any{"max_loops": 1}}})
		eq(t, done["outcome"].(string), "ESCALATE", "escalated")
		eq(t, r.cellJSON()["stage"].(string), "blocked", "stopped")
		result := r.excepted(p1())
		eq(t, result["outcome"].(string)+"/"+result["stage"].(string), "APPROVED/approved", "outcome")
		has(t, result["next"].(string), "no longer stands escalated")
		eq(t, MaxLoops, 3, "the constant")
	})
	t.Run("never inside a supervised execution", func(t *testing.T) {
		t.Parallel()
		r, _ := veto(t, vetoed{})
		r.Env["MACH_EXECUTION_ID"] = "x0123456789ab"
		has(t, r.exceptRefused("unattended", p1()), "Inside a supervised Factory execution")
		eq(t, r.cellJSON()["stage"].(string), "built", "nothing changed")
	})
}

func TestAnExceptionIsNotAPersonsApproval(t *testing.T) {
	t.Parallel()
	high := map[string]any{"review": map[string]any{"high": map[string]any{"approvals": 2}}}
	r, done := veto(t, vetoed{risk: "High", config: high})
	eq(t, done["outcome"].(string), "REJECTED", "vetoed")
	result := r.excepted(p1())
	eq(t, result["outcome"].(string)+"/"+result["stage"].(string), "AWAITING_HUMAN/awaiting-human", "awaiting")
	r.ok("approve-human", ticket, "--by", "Release Owner")

	r = verified(t)
	r.edit("cell.json", map[string]any{"human_review_required": true})
	r.start()
	r.vote("architecture")
	r.vote("security")
	r.vote("product", security("high", nil))
	r.tally()
	eq(t, r.excepted(p1())["outcome"].(string), "AWAITING_HUMAN", "a marked ticket still needs a person")

	r, _ = veto(t, vetoed{risk: "High", config: high})
	r.excepted(p1(), "--by", "Dana Smith", "--reason", reason, "--expires", today)
	r.expire()
	has(t, r.refused("exception-expired", "approve-human", ticket, "--by", "Release Owner"), "expired")
}

func TestARenewalOnceAnExceptionExpired(t *testing.T) {
	t.Parallel()
	r, _ := veto(t, vetoed{})
	r.excepted(p1(), "--by", "Dana Smith", "--reason", reason, "--expires", today)
	has(t, r.exceptRefused("in-force", p1()), "still in force")
	r.expire()
	offer, err := New(Needs{}).ExceptionState(context.Background(), mustTicket(t, r))
	if err != nil || offer.Mode != "renew" || offer.Open[0] != "1/product/1" {
		t.Fatalf("the walkthrough's offer: %+v %v", offer, err)
	}
	renewed := r.excepted(p1(), "--by", "Lee Park", "--reason", reason, "--expires", tomorrow)
	eq(t, renewed["renewal"].(bool), true, "renewal")
	items := r.roundDecision()["exceptions"].([]any)
	eq(t, items[0].(map[string]any)["by"].(string)+"/"+items[1].(map[string]any)["by"].(string), "Dana Smith/Lee Park", "the expired one is kept")
	eq(t, num(items[1].(map[string]any)["renews"]), 0, "renews")
	has(t, r.exceptRefused("in-force", p1()), "still in force")
}

func TestTheLogRecordsCodesAndNeverTheReasonOrTheName(t *testing.T) {
	t.Parallel()
	r, _ := veto(t, vetoed{})
	r.excepted(p1(), "--by", "Dana Smith", "--reason", reason, "--expires", tomorrow)
	var found []map[string]any
	for _, e := range r.log() {
		if e["type"] == "review.exception_recorded" {
			found = append(found, e)
		}
	}
	eq(t, len(found), 1, "one record")
	data := found[0]["data"].(map[string]any)
	eq(t, data["outcome"].(string), "APPROVED", "outcome")
	eq(t, data["expires_given"].(bool), true, "expires given")
	f := data["findings"].([]any)[0].(map[string]any)
	eq(t, f["seat"].(string)+"/"+f["impact"].(string), "product/high", "finding")
	text, _ := os.ReadFile(filepath.Join(r.cell, "lifecycle.jsonl"))
	if strings.Contains(string(text), "rotated hourly") || strings.Contains(string(text), "Dana") {
		t.Fatal("the log holds the reason or the name")
	}
}
