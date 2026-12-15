package review

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mach/internal/cli"
)

const prAddress = "https://github.com/acme/app/pull/7"

// standIn is the merge station's reading of a pull request's reviews, as a test gives it.
func standIn(review *OutsideReview, err error, asked *string) Needs {
	return Needs{PullRequestReviews: func(_ *cli.Call, _, address string) (*OutsideReview, error) {
		if asked != nil {
			*asked = address
		}
		return review, err
	}}
}

func changesRequested() *OutsideReview {
	return &OutsideReview{PullRequest: prAddress, Decision: "CHANGES_REQUESTED",
		Reviews: []OutsideVerdict{{By: "rivera", State: "CHANGES_REQUESTED", Body: "The error message leaks the account number.", At: "2026-12-14T10:00:00Z"},
			{By: "kim", State: "APPROVED", Body: ""}},
		Comments: []OutsideComment{{By: "rivera", Path: "app/billing.py", Line: 42, Body: "Mask this before logging it."}}}
}

// landed is the ticket approved by a person and then landed, as the merge station records it.
func landed(t *testing.T, cfg map[string]any, n Needs) (*rig, string) {
	t.Helper()
	r := awaiting(t, cfg)
	r.Root = &cli.Command{Name: "mach", Sub: Commands(n)}
	r.ok("approve-human", ticket, "--by", "Release Owner")
	head := r.GitIn(r.work, "rev-parse", "HEAD")
	r.edit("cell.json", map[string]any{"stage": "merged", "pull_request": prAddress,
		"merged":        map[string]any{"commit": "abc", "at": "2026-12-14T09:00:00Z", "method": "squash", "landed_commit": head},
		"change_record": map[string]any{"path": "docs/changes/LOCAL-001.md", "sha256": "x", "parent": head, "commit": nil}})
	return r, head
}

func TestALandedTicketIsSentBackWithTheReviewFromItsPullRequest(t *testing.T) {
	t.Parallel()
	var asked string
	r, head := landed(t, nil, standIn(changesRequested(), nil, &asked))
	approvedRound := r.roundDecision()
	done := r.ok("send-back", ticket, "--by", "Dana Smith", "--from-pr")
	eq(t, asked, prAddress, "the ticket's own pull request is read")
	eq(t, done["from"].(string), "merged", "from")
	eq(t, num(done["review_findings"]), 2, "a review body and a line comment")
	eq(t, num(done["landed_before"]), 1, "one earlier landing")
	eq(t, done["pull_request"].(string), prAddress, "review from")
	has(t, done["next"].(string), "build revise")

	cell := r.cellJSON()
	eq(t, cell["stage"].(string), "built", "stage")
	for _, gone := range []string{"merged", "pull_request", "change_record", "pull_request_review"} {
		if _, ok := cell[gone]; ok {
			t.Fatalf("%s is still on the ticket", gone)
		}
	}
	eq(t, cell["verification"], any(nil), "verification cleared")
	landing := cell["landed_before"].([]any)[0].(map[string]any)
	eq(t, landing["head"].(string), head, "the commit that landed")
	eq(t, landing["pull_request"].(string), prAddress, "the pull request of that landing")
	eq(t, landing["sent_back_by"].(string), "Dana Smith", "who")
	eq(t, landing["review_from"].(string), prAddress, "review from")
	eq(t, landing["merged"].(map[string]any)["landed_commit"].(string), head, "how it landed")
	eq(t, landing["change_record"].(map[string]any)["path"].(string), "docs/changes/LOCAL-001.md", "its change record")

	text, _ := os.ReadFile(done["findings"].(string))
	body := string(text)
	has(t, body, "Sent back after it landed")
	has(t, body, "people outside MACH")
	has(t, body, "1. **Review by rivera, asking for changes.**")
	has(t, body, "> The error message leaks the account number.")
	has(t, body, "2. **app/billing.py:42, comment by rivera.**")
	if strings.Contains(body, "Review by kim") {
		t.Fatal("a review with no text is not a finding")
	}
	eq(t, filepath.Join(r.cell, landing["findings"].(string)), done["findings"].(string), "the landing names the findings")

	d := r.decision()
	eq(t, d["outcome"].(string), "REJECTED", "the latest decision")
	eq(t, d["rejected_by"].(string), "a person", "by a person")
	eq(t, d["human_send_back"].(map[string]any)["after"].(string), "merged", "after it landed")
	eq(t, r.roundDecision()["outcome"].(string), approvedRound["outcome"].(string), "the round that approved what landed is kept")
	eq(t, mustTicket(t, r).LastFailure().Station, "person", "work reads it as a person's send-back")
}

func TestAPersonsReasonComesFirstAndAnAddressCanBeNamed(t *testing.T) {
	t.Parallel()
	var asked string
	r, _ := landed(t, nil, standIn(changesRequested(), nil, &asked))
	done := r.ok("send-back", ticket, "--by", "Dana Smith", "--reason", "Never log account numbers anywhere.", "--from-pr", "https://github.com/acme/app/pull/9")
	eq(t, asked, "https://github.com/acme/app/pull/9", "the pull request named")
	text, _ := os.ReadFile(done["findings"].(string))
	has(t, string(text), "1. **Sent back by a person.** Never log account numbers anywhere.")
	has(t, string(text), "2. **Review by rivera")
}

func TestFromPRIsRefusedWithAWayForwardWhenTheReviewCannotBeRead(t *testing.T) {
	t.Parallel()
	r, _ := landed(t, nil, Needs{})
	has(t, r.refused("reviews-unreadable", "send-back", ticket, "--by", "Dana Smith", "--from-pr"), "--reason")
	eq(t, r.cellJSON()["stage"].(string), "merged", "nothing changed")

	r.Root = &cli.Command{Name: "mach", Sub: Commands(standIn(nil, errors.New("the platform did not answer"), nil))}
	has(t, r.refused("reviews-unreadable", "send-back", ticket, "--by", "Dana Smith", "--from-pr"), "did not answer")

	r.Root = &cli.Command{Name: "mach", Sub: Commands(standIn(&OutsideReview{PullRequest: prAddress, Decision: "CHANGES_REQUESTED"}, nil, nil))}
	has(t, r.refused("reason-missing", "send-back", ticket, "--by", "Dana Smith", "--from-pr"), "own words")
	has(t, r.refused("reason-missing", "send-back", ticket, "--by", "Dana Smith", "--reason", "short"), "own words")
	eq(t, r.cellJSON()["stage"].(string), "merged", "nothing changed")
}

func TestSendingBackWhileThePullRequestIsOpenKeepsThePullRequest(t *testing.T) {
	t.Parallel()
	r, head := landed(t, nil, standIn(changesRequested(), nil, nil))
	r.edit("cell.json", map[string]any{"stage": "pr-open", "merged": nil,
		"pull_request_review": map[string]any{"pull_request": prAddress, "decision": "CHANGES_REQUESTED", "by": []string{"rivera"}, "head": head, "at": "x"}})
	done := r.ok("send-back", ticket, "--by", "Dana Smith", "--from-pr")
	eq(t, done["from"].(string), "pr-open", "from")
	cell := r.cellJSON()
	eq(t, cell["stage"].(string), "built", "stage")
	eq(t, cell["pull_request"].(string), prAddress, "the pull request stays")
	eq(t, cell["change_record"].(map[string]any)["path"].(string), "docs/changes/LOCAL-001.md", "the change record stays")
	for _, gone := range []string{"pull_request_review", "landed_before"} {
		if _, ok := cell[gone]; ok {
			t.Fatalf("%s is on the ticket", gone)
		}
	}
	d := r.decision()
	eq(t, d["outcome"].(string), "REJECTED", "the approval no longer holds")
	eq(t, d["head"].(string), head, "at the branch's commit now")
	text, _ := os.ReadFile(done["findings"].(string))
	has(t, string(text), "while its pull request was open")
}

func TestALandedTicketWithNoRoundsLeftGetsOneMore(t *testing.T) {
	t.Parallel()
	r, _ := landed(t, map[string]any{"review": map[string]any{"max_loops": 1}}, standIn(changesRequested(), nil, nil))
	done := r.ok("send-back", ticket, "--by", "Dana Smith", "--from-pr")
	carried := done["carried_on"].(map[string]any)
	eq(t, num(carried["round"]), 2, "round")
	eq(t, num(carried["max_rounds"]), 2, "max rounds")
	eq(t, r.cellJSON()["stage"].(string), "built", "never stopped")
}

func TestSendBackIsRefusedBeforeApprovalAndFromPRBeforeAPullRequest(t *testing.T) {
	t.Parallel()
	r := awaiting(t, nil)
	r.Root = &cli.Command{Name: "mach", Sub: Commands(standIn(changesRequested(), nil, nil))}
	has(t, r.refused("no-pull-request", "send-back", ticket, "--by", "Dana Smith", "--from-pr"), "--reason")
	r.edit("cell.json", map[string]any{"stage": "verified"})
	has(t, r.refused("not-awaiting-human", "send-back", ticket, "--by", "Dana Smith", "--reason", "The error text must name the field."), "not waiting for a person's approval")
}

// After the builder's fix, the panel reviews only the fix: the difference from what landed.
func TestTheFollowOnReviewSeesOnlyTheFix(t *testing.T) {
	t.Parallel()
	r, head := landed(t, nil, standIn(changesRequested(), nil, nil))
	done := r.ok("send-back", ticket, "--by", "Dana Smith", "--from-pr")
	r.commitInWork(map[string]string{"app/fix.txt": "masked\n"})
	r.edit("build-report.json", map[string]any{"review_loop": 1})
	r.reverify()
	r.round = filepath.Join(r.cell, "review", "round-2")
	r.start()
	p := r.packet()
	follow := p["follow_on"].(map[string]any)
	eq(t, follow["since_commit"].(string), head, "the diff starts at what landed")
	eq(t, follow["landed"].(string), head, "landed")
	eq(t, num(follow["landing"]), 1, "the first landing")
	eq(t, follow["sent_back_by"].(string), "Dana Smith", "who")
	eq(t, follow["findings"].(string), done["findings"].(string), "the findings it answers")
	has(t, follow["change_record"].(string), filepath.Join("docs", "changes", "LOCAL-001.md"))
	eq(t, p["baseline"].(string), head, "baseline")
	files := p["files_changed"].([]any)
	if len(files) != 1 || files[0].(string) != "app/fix.txt" {
		t.Fatalf("the panel reviews only the fix, got %v", files)
	}
	eq(t, p["delta"], any(nil), "no delta on the first round of the fix")
}
