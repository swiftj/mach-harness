package merge

import (
	"strings"
	"testing"
)

// 0.38.1's tests/test_security_exception.py::MergeTest: an approval a person's security exception made binds the merge to the
// commit reviewed and to the exception's expiry. The exception is written as the review station's except writes it
// (review.Exception), on both the round's decision and the ticket's.

const exceptionReason = "We accept the verbose log line for this internal build; it is rotated hourly and fixed in the next slice."

// excepted records a person's exception to the product seat's high-impact security blocker of round 2, expiring on
// expires ("" for none), and any further entries (a renewal).
func (f *fx) excepted(expires string, more ...map[string]any) {
	f.t.Helper()
	item := map[string]any{"round": "2", "seat": "product", "index": 1, "title": "The token is written to the log", "rule": "REVIEW.md: no secrets in logs",
		"file": "app/invite.py", "line": 3, "class": "security", "impact": "high", "vetoed_as": "security-class", "head": f.head(), "by": "Dana Smith",
		"reason": exceptionReason, "at": "2026-12-04T13:28:00+00:00", "expires": nil, "renews": nil}
	if expires != "" {
		item["expires"] = expires
	}
	items := []any{item}
	for _, m := range more {
		items = append(items, m)
	}
	for _, path := range []string{f.cellDir("review", "decision.json"), f.cellDir("review", "round-2", "decision.json")} {
		f.edit(path, func(m map[string]any) {
			m["exceptions"] = items
			m["approvals_before_exception"], m["approvals_after_exception"] = 2, 3
			m["rejects_cleared_by_exception"] = []any{"product"}
		})
	}
}

func (f *fx) today() string { return f.Now().UTC().Format("2006-01-02") }
func (f *fx) dayOffset(days int) string {
	return f.Now().UTC().AddDate(0, 0, days).Format("2006-01-02")
}

func TestAnExceptedApprovalMergesByAPersonsWord(t *testing.T) {
	t.Parallel()
	local := fixture(t, "approved")
	local.excepted("")
	head := local.head()
	if done := local.result("run", id, "--by-person"); done.ApprovedCommit == nil || *done.ApprovedCommit != head || local.cell()["stage"] != "merged" {
		t.Fatalf("%+v", done)
	}
}

func TestAnExceptedApprovalMergesAndThePullRequestSaysSo(t *testing.T) {
	f, _, gh := prFixture(t)
	f.excepted("")
	approved := f.head()
	if done := f.result("run", id); done.Status != "MERGED" || done.ApprovedCommit == nil || *done.ApprovedCommit != approved {
		t.Fatalf("%+v", done)
	}
	calls := strings.Join(ghCalls(gh), "\n")
	for _, want := range []string{"Security exceptions", "Dana Smith", "rotated hourly", "product seat, high impact"} {
		if !strings.Contains(calls, want) {
			t.Errorf("the pull request does not say %q", want)
		}
	}
}

func TestANewCommitVoidsAnExceptedApprovalAsItVoidsAny(t *testing.T) {
	t.Parallel()
	f := fixture(t, "approved")
	f.excepted("")
	f.commitWork("app/extra.py", "SNEAKY = True\n")
	if msg := f.refused("approval-void", "run", id, "--by-person"); !strings.Contains(msg, "The approval no longer holds") {
		t.Fatal(msg)
	}
	if f.cell()["stage"] != "built" || f.decision()["outcome"] != "VOID" {
		t.Fatalf("stage %v, outcome %v", f.cell()["stage"], f.decision()["outcome"])
	}
	kept := f.json(f.cellDir("review", "round-2", "decision.json"))
	if items, _ := kept["exceptions"].([]any); kept["outcome"] != "VOID" || len(items) != 1 {
		t.Fatalf("the exception stays on record with the voided round: %v %v", kept["outcome"], kept["exceptions"])
	}
}

func TestAnExpiredExceptionStopsTheMergeForAPerson(t *testing.T) {
	t.Parallel()
	f := fixture(t, "approved")
	f.excepted(f.dayOffset(-1))
	if p := f.plan("--by-person"); p.Allowed || len(p.ExceptionExpiry) != 1 || p.ExceptionExpiry[0] != "2/product/1" {
		t.Fatalf("plan %+v", p)
	}
	msg := f.refused("exception-expired", "run", id, "--by-person")
	if !strings.Contains(msg, "security exception") || !strings.Contains(msg, "expired") {
		t.Fatal(msg)
	}
	if f.cell()["stage"] != "approved" {
		t.Error("nothing is changed: a person decides")
	}
	gates := f.events()
	var codes []any
	for _, e := range gates {
		if d, _ := e["data"].(map[string]any); e["type"] == "gate.evaluated" {
			codes = append(codes, d["reason_code"])
		}
	}
	if len(codes) == 0 || codes[len(codes)-1] != "exception-expired" {
		t.Errorf("the refusal is in the lifecycle log under its code: %v", codes)
	}

	// Expiring today still holds today.
	g := fixture(t, "approved")
	g.excepted(g.today())
	if p := g.plan("--by-person"); !p.Allowed {
		t.Fatalf("an exception holds through its last day: %+v", p.Refusals)
	}
}

func TestARenewedExceptionLetsTheMergeGoOn(t *testing.T) {
	t.Parallel()
	f := fixture(t, "approved")
	renewal := map[string]any{"round": "2", "seat": "product", "index": 1, "title": "The token is written to the log", "rule": "REVIEW.md: no secrets in logs",
		"class": "security", "impact": "high", "vetoed_as": "security-class", "head": f.head(), "by": "Lee Park", "reason": exceptionReason,
		"at": "2026-12-04T13:29:00+00:00", "expires": f.dayOffset(7), "renews": 0}
	f.excepted(f.dayOffset(-1), renewal)
	if p := f.plan("--by-person"); !p.Allowed || len(p.ExceptionExpiry) != 0 {
		t.Fatalf("the latest exception for a finding is the one that counts: %+v", p)
	}
}

func TestRevalidationKeepsTheExceptionAsItKeepsTheApproval(t *testing.T) {
	t.Parallel()
	f := fixture(t, "approved")
	f.excepted("")
	f.commitMain(map[string]string{"NEWS.md": "main moved\n"})
	done := f.result("run", id, "--by-person")
	if done.Revalidated == nil || done.LandedCommit == "" || done.ApprovedCommit == nil || done.LandedCommit == *done.ApprovedCommit {
		t.Fatalf("%+v", done)
	}
	if items, _ := f.decision()["exceptions"].([]any); len(items) != 1 {
		t.Error("the exception stays on the approval")
	}
}
