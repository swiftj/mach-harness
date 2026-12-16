package issues

import (
	"context"
	"os"
	"slices"
	"testing"
	"time"

	"mach/internal/issues/rules"
	"mach/internal/testkit"
)

// 0.53.0: slices shared before they are ready (mach:proposed). The Factory reads them in one list call, with who each
// is assigned to, and never writes to one.

// proposalWorld is githubWorld with a proposal (#60, SLICE-002) under the epic, assigned to sam-dev, and an issue
// carrying both labels (#61) that is no proposal.
func proposalWorld(t *testing.T) (*testkit.Project, *fake, *Tracker) {
	t.Helper()
	p, f := githubWorld(t)
	body := mustText(rules.SliceIssueBody(rules.SliceBodyFields{SliceID: "SLICE-002", Revision: 1, Epic: 41, Why: sliceW, Spec: sliceS}))
	f.github(func(g *fakeGitHub) {
		g.Labels = append(g.Labels, "mach:proposed")
		g.Issues["60"] = &fakeIssue{Number: 60, State: "open", Title: "Export the team list", Body: body, Labels: []string{"mach:slice", "mach:proposed"},
			Assignees: []string{"sam-dev", "Not A Login!", "sam-dev"}, UpdatedAt: "2026-12-03T00:00:00Z"}
		g.Issues["61"] = &fakeIssue{Number: 61, State: "open", Title: "Caught part-way", Body: body, Labels: []string{"mach:slice", "mach:proposed", "mach:ready"}}
		g.Issues["62"] = &fakeIssue{Number: 62, State: "closed", Title: "Dropped", Body: body, Labels: []string{"mach:slice", "mach:proposed"}}
		g.Issues["41"].SubIssues = append(g.Issues["41"].SubIssues, 60)
	})
	tr, err := testStation().Open(context.Background(), p.Dir, os.Getenv, func() time.Time { return time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC) }, "github")
	if err != nil {
		t.Fatal(err)
	}
	return p, f, tr
}

func TestProposalsAreListedWithTheirAssigneesInOneCall(t *testing.T) {
	_, f, tr := proposalWorld(t)
	f.clear()
	got := tr.ProposedIn(repo)
	if got.Failure != nil || len(got.Issues) != 1 {
		t.Fatalf("%+v", got)
	}
	pr := got.Issues[0]
	if pr.Number != 60 || pr.SliceID != "SLICE-002" || pr.Epic != 41 || pr.Title != "Export the team list" || !slices.Equal(pr.Assignees, []string{"sam-dev"}) {
		t.Fatalf("%+v", pr)
	}
	if calls := f.calls(); len(calls) != 1 || len(writes(calls)) != 0 {
		t.Fatalf("one read, no write: %v", calls)
	}
	// The ready list says which ready issue also carries the label.
	list := tr.SliceList()
	var both bool
	for _, item := range list.Issues {
		both = both || item.Number == 61 && item.Proposed
		if item.Number == 60 {
			t.Fatal("a proposal is listed as ready")
		}
	}
	if !both {
		t.Fatalf("%+v", list.Issues)
	}
	// The issue read gives the assignees, logins only.
	issue, failure := tr.readIssue(repo, 60)
	if failure != nil || !slices.Equal(issue.Assignees, []string{"sam-dev"}) || !issue.IsProposal() {
		t.Fatalf("%+v %v", issue, failure)
	}
	if ready, _ := tr.readIssue(repo, 61); ready.IsProposal() {
		t.Fatal("an issue marked ready is a proposal")
	}
}

func TestNothingIsClaimedStatusedOrSignedAliveOnAProposal(t *testing.T) {
	_, f, tr := proposalWorld(t)
	f.clear()
	claim, err := tr.SliceClaim(60, ClaimRequest{Repository: repo, SliceID: "SLICE-002", Revision: 1, Token: tokenA})
	if err != nil || claim.Status != "refused" || claim.Kind != "proposed" || claim.Reason == "" {
		t.Fatalf("%+v %v", claim, err)
	}
	status, err := tr.SliceStatus(60, repo, "building", []string{"SLICE-002@r1"}, nonce, nil)
	if err != nil || status.Status != "refused" || status.Kind != "proposed" {
		t.Fatalf("%+v %v", status, err)
	}
	alive, err := tr.SliceAlive(60, AliveRequest{Repository: repo, SliceID: "SLICE-002", Token: tokenA, Revision: 1, MovedAt: "2026-12-04T12:00:00Z",
		DueBefore: "2026-12-05T00:00:00Z"})
	if err != nil || alive.Status != "refused" || alive.Kind != "proposed" {
		t.Fatalf("%+v %v", alive, err)
	}
	if w := writes(f.calls()); len(w) > 0 {
		t.Fatalf("a proposal was written to: %v", w)
	}
	if issue := f.gh().Issues["60"]; len(issue.Comments) != 0 || len(issue.Labels) != 2 {
		t.Fatalf("%+v", issue)
	}
}

// A closed proposal is nothing: never one of its epic's slices.
func TestAClosedProposalIsNotInItsEpic(t *testing.T) {
	_, f, tr := proposalWorld(t)
	f.github(func(g *fakeGitHub) { g.Issues["41"].SubIssues = append(g.Issues["41"].SubIssues, 62) })
	epic := tr.readEpic(repo, 41)
	if !slices.Equal(epic.Order, []int64{57, 60}) {
		t.Fatalf("%v", epic.Order)
	}
}
