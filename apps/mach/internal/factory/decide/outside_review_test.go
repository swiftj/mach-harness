package decide

import (
	"slices"
	"strings"
	"testing"

	"mach/internal/factory/decide/explain"
	"mach/internal/refusal"
)

// 0.51.0: a person reviewed the pull request on the platform. People asking for changes is a stop for a person, with
// the review as the recommended way back to the builder, or a merge over it.

func (f *fx) changesRequested() {
	f.cell(ticket, map[string]any{"stage": "pr-open", "pull_request": "https://github.com/acme/app/pull/7",
		"pull_request_review": map[string]any{"pull_request": "https://github.com/acme/app/pull/7", "decision": "CHANGES_REQUESTED",
			"by": []string{"rivera"}, "head": "abc", "at": "2026-12-14T10:00:00Z"}})
}

func TestChangesRequestedWaitsForAPersonWithTheReviewRecommended(t *testing.T) {
	f := newFx(t)
	f.changesRequested()
	l := f.decide()
	if len(l.Tickets) != 1 || l.Tickets[0].State != "changes-requested" {
		t.Fatalf("it is listed as waiting for a person: %+v", l)
	}
	item := l.Tickets[0]
	if !slices.Equal(keys(item), []string{"send-back", "merge-anyway"}) || !item.Options[0].Recommended {
		t.Fatalf("%v", keys(item))
	}
	if item.Options[0].Label != "Send back with the review" || !item.Options[0].Do || item.Options[0].NeedsReason {
		t.Errorf("%+v", item.Options[0])
	}
	if o := optionOf(item, "merge-anyway"); o.Label != "Merge anyway" || !o.Do || !o.Confirm {
		t.Errorf("%+v", o)
	}
	if !slices.Equal(item.Situation.ReviewBy, []string{"rivera"}) || explain.Val(item.Situation.PullRequest) != "https://github.com/acme/app/pull/7" {
		t.Errorf("%+v", item.Situation)
	}

	r := f.do(ticket, "send-back", "--by", "Dana Smith")
	if !r.Done || !slices.Equal(f.calls[0], []string{"review", "send-back", ticket, "--by=Dana Smith", "--from-pr", "--via=terminal"}) {
		t.Fatalf("%+v %v", r, f.calls)
	}
}

func TestMergingAnywayAsksTheMergeStationToRecordTheReview(t *testing.T) {
	f := newFx(t)
	f.changesRequested()
	r := f.do(ticket, "merge-anyway", "--by", "Dana Smith")
	if !r.Done || !slices.Equal(f.calls[0], []string{"merge", "run", ticket, "--by-person", "--despite-review"}) {
		t.Fatalf("%+v %v", r, f.calls)
	}
	if !strings.Contains(r.Now, "over the review that asked for changes") {
		t.Error(r.Now)
	}
}

func TestAnOpenPullRequestCanBeSentBackWithItsReview(t *testing.T) {
	f := newFx(t)
	f.config(map[string]any{"merge": map[string]any{"mode": "manual"}})
	f.cell(ticket, map[string]any{"stage": "pr-open", "pull_request": "https://github.com/acme/app/pull/7"})
	msg := f.refusedDo("needs-reason", ticket, "send-back", "--by", "Dana Smith")
	if !strings.Contains(msg, "--from-pr") {
		t.Error(msg)
	}
	f.answers["review send-back"] = map[string]any{"outcome": "REJECTED", "from": "pr-open"}
	r := f.do(ticket, "send-back", "--by", "Dana Smith", "--from-pr", "https://github.com/acme/app/pull/9")
	if !r.Done || !slices.Equal(f.calls[0], []string{"review", "send-back", ticket, "--by=Dana Smith", "--from-pr=https://github.com/acme/app/pull/9", "--via=terminal"}) {
		t.Fatalf("%+v %v", r, f.calls)
	}
	if !strings.Contains(r.Now, "while its pull request is open") {
		t.Error(r.Now)
	}
}

func TestFromPRIsRefusedWhereNoPullRequestIsReviewed(t *testing.T) {
	f := newFx(t)
	f.awaiting(1)
	if msg := f.refusedDo("takes-no-pull-request", ticket, "send-back", "--by", "Dana Smith", "--from-pr"); !strings.Contains(msg, "leave --from-pr out") {
		t.Error(msg)
	}
	if len(f.calls) != 0 {
		t.Error(f.calls)
	}
}

// A landed ticket is never listed as waiting, and a person who names it may send it back with a review.
func TestALandedTicketIsReachedOnlyByNamingIt(t *testing.T) {
	f := newFx(t)
	f.cell(ticket, map[string]any{"stage": "merged", "pull_request": "https://github.com/acme/app/pull/7", "merged": map[string]any{"landed_commit": "abc"}})
	f.steps[ticket] = explain.Step{Stage: explain.Ptr("merged"), Action: "cleanup", Reason: "Merged."}
	if l := f.decide(); len(l.Tickets) != 0 || !l.NothingWaiting {
		t.Fatalf("a merged ticket is listed as waiting: %+v", l)
	}
	item := f.one(ticket)
	if item.State != "landed" || !slices.Equal(keys(item), []string{"send-back"}) || slices.ContainsFunc(item.Options, func(o Option) bool { return o.Key == "park" }) {
		t.Fatalf("%s %v", item.State, keys(item))
	}
	if o := item.Options[0]; o.Label != "Send back with a review" || !strings.Contains(o.Does, "lands as a follow-on") || !slices.Equal(o.Takes, []string{"from_pr"}) {
		t.Errorf("%+v", o)
	}
	if item.abandon != nil {
		t.Error("abandoning is kept for a landed ticket")
	}
	f.answers["review send-back"] = map[string]any{"outcome": "REJECTED", "from": "merged"}
	r := f.do(ticket, "send-back", "--by", "Dana Smith", "--from-pr")
	if !r.Done || len(f.calls) != 2 || !slices.Equal(f.calls[0], []string{"review", "send-back", ticket, "--by=Dana Smith", "--from-pr", "--via=terminal"}) ||
		!slices.Equal(f.calls[1], []string{"ticket", "update", ticket, "--state=in_progress"}) {
		t.Fatalf("%+v %v", r, f.calls)
	}
	if !strings.Contains(r.Now, "after it landed") {
		t.Error(r.Now)
	}
}

// A closed ticket, its folder removed by cleanup, is opened again by cleanup first; a refusal there is passed on.
func TestAClosedTicketIsOpenedAgainBeforeItIsSentBack(t *testing.T) {
	f := newFx(t)
	f.p.Write(".factory/archive/runs.jsonl", `{"ticket_id": "`+ticket+`", "outcome": "merged", "closed_at": "2026-12-14T09:00:00Z"}`+"\n")
	if l := f.decide(); len(l.Tickets) != 0 {
		t.Fatalf("a closed ticket is listed as waiting: %+v", l)
	}
	item := f.one(ticket)
	if item.State != "landed" || !strings.HasPrefix(item.Options[0].Does, "Cleanup opens the closed ticket again") {
		t.Fatalf("%s %+v", item.State, item.Options)
	}
	f.refuse["cleanup reopen"] = refusal.New("branch-gone", "The ticket's branch is gone.").Then("Fetch the branch, then decide again.")
	if msg := f.refusedDo("branch-gone", ticket, "send-back", "--by", "Dana Smith", "--reason", "The totals are rounded wrongly."); msg != "The ticket's branch is gone. Fetch the branch, then decide again." {
		t.Errorf("the refusal is passed on as it is: %q", msg)
	}
	delete(f.refuse, "cleanup reopen")
	f.calls = nil
	r := f.do(ticket, "send-back", "--by", "Dana Smith", "--reason", "The totals are rounded wrongly.")
	if !r.Done || len(f.calls) < 3 || !slices.Equal(f.calls[0], []string{"cleanup", "reopen", ticket}) || f.calls[1][1] != "send-back" ||
		!slices.Equal(f.calls[2], []string{"ticket", "update", ticket, "--state=in_progress"}) {
		t.Fatalf("%+v %v", r, f.calls)
	}
}

// decide --json lists the tickets that landed apart, for the Factory Floor's inspector: never as waiting, never in the
// words, each with the landed state's one option. A closed ticket is listed only when cleanup kept a way back for it.
func TestLandedTicketsAreListedApart(t *testing.T) {
	f := newFx(t)
	f.cell(ticket, map[string]any{"stage": "merged", "pull_request": "https://github.com/acme/app/pull/7",
		"merged": map[string]any{"landed_commit": "abc", "at": "2026-12-14T10:00:00Z"}})
	f.steps[ticket] = explain.Step{Stage: explain.Ptr("merged"), Action: "cleanup", Reason: "Merged."}
	f.n.Landed = func(project string, limit int) []LandedTicket {
		if limit != maxLanded {
			t.Errorf("limit %d", limit)
		}
		return []LandedTicket{{TicketID: "LOCAL-090", At: "2026-12-15T09:00:00Z"}, {TicketID: ticket, At: "2026-12-01T09:00:00Z"}}
	}
	f.rebuild()
	l := f.decide()
	if len(l.Tickets) != 0 || !l.NothingWaiting || len(l.Order) != 0 {
		t.Fatalf("a landed ticket is listed as waiting: %+v", l)
	}
	var ids []string
	for _, item := range l.Landed {
		ids = append(ids, item.TicketID)
		if item.State != "landed" || len(item.Options) != 1 || item.Options[0].Key != "send-back" || !slices.Equal(item.Options[0].Takes, []string{"from_pr"}) {
			t.Errorf("%s %s %+v", item.TicketID, item.State, item.Options)
		}
	}
	if !slices.Equal(ids, []string{"LOCAL-090", ticket}) {
		t.Fatalf("newest first, each once: %v", ids)
	}
	if !strings.HasPrefix(l.Landed[0].Options[0].Does, "Cleanup opens the closed ticket again") || strings.HasPrefix(l.Landed[1].Options[0].Does, "Cleanup") {
		t.Errorf("a closed ticket is opened again first, a merged one is not: %q %q", l.Landed[0].Options[0].Does, l.Landed[1].Options[0].Does)
	}
	words := l.Words()
	if strings.Contains(words, "LOCAL-090") || strings.Contains(words, ticket) {
		t.Errorf("the words list a landed ticket: %s", words)
	}
	if named := f.decide(ticket); len(named.Landed) != 0 || len(named.Tickets) != 1 {
		t.Errorf("a named ticket is walked as before: %+v", named)
	}
}

// From the Factory Floor, the review on the pull request is the finding: no reason is asked for.
func TestChangesRequestedIsSentBackFromTheFloorWithoutAReason(t *testing.T) {
	f := newFx(t)
	f.changesRequested()
	r := f.do(ticket, "send-back", "--by", "Dana Smith", "--via=floor")
	if !r.Done || !slices.Equal(f.calls[0], []string{"review", "send-back", ticket, "--by=Dana Smith", "--from-pr", "--via=floor"}) {
		t.Fatalf("%+v %v", r, f.calls)
	}
}
