package intake

// An engineer comes back to a ticket whose slice a teammate's Factory took over meanwhile. Two scratch projects and the
// team tests' stand-in for GitHub, so these do not run in parallel.

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"mach/internal/issues/rules"
	"mach/internal/testkit"
)

// takenOver is SLICE-001 dispatched by the first engineer and then taken over, by name, by a teammate signed in as
// ada-pm on the second machine.
func takenOver(t *testing.T) (*team, int64) {
	t.Helper()
	w := newTeam(t)
	n := w.ready("SLICE-001", 1, 0, nil, "")
	intake(t, w.eng)
	dispatch(t, w.eng, "SLICE-001")
	intake(t, w.eng2)
	w.later(1)
	w.signedIn("ada-pm")
	dispatch(t, w.eng2, "SLICE-001", "--by-person")
	w.signedIn("erin-eng")
	return w, n
}

func TestTheFirstEngineerIsToldWhoTookTheirSliceOverWithOneRead(t *testing.T) {
	w, n := takenOver(t)
	ticket := fmt.Sprint(n)
	calls := len(w.load().Calls)
	got := w.line(w.eng).TakenElsewhere(ticket)
	if got == nil || got.By != "ada-pm" || got.SliceID != "SLICE-001" || deref(got.Issue) != int(n) || !got.TakeOver || got.At == "" || got.Unknown != "" {
		t.Fatalf("%+v", got)
	}
	for _, want := range []string{"@ada-pm", "SLICE-001", fmt.Sprintf("#%d", n), "/mach park " + ticket, "meet at the merge"} {
		if !strings.Contains(got.Words, want) {
			t.Fatalf("no %q in %q", want, got.Words)
		}
	}
	if strings.Contains(strings.ToLower(got.Words), "abandon") || strings.Contains(got.Words, "—") {
		t.Fatalf("%q", got.Words)
	}
	made := w.load().Calls[calls:]
	// One read of the issue's comments, and one of the role of each account that claimed (here the teammate's and this
	// machine's own): a stranger's comment must not count.
	reads := 0
	for _, call := range made {
		if slices.ContainsFunc(call, func(a string) bool { return strings.Contains(a, fmt.Sprintf("/issues/%d/comments", n)) }) {
			reads++
		}
	}
	if reads != 1 || len(made) > 3 {
		t.Fatalf("one read of the issue's comments, and a role for each claimant: %v", made)
	}
	if len(w.writesSince(calls)) != 0 {
		t.Fatal("the look wrote to the issue")
	}
	// The teammate's own Factory holds the slice: nothing to say there.
	if got := w.line(w.eng2).TakenElsewhere(ticket); got != nil {
		t.Fatalf("the holder was warned about itself: %+v", got)
	}
}

// Where the other copy stands is said as far as the issue says: the last status comment its account wrote.
func TestTheWarningSaysWhereTheOtherCopyStands(t *testing.T) {
	w, n := takenOver(t)
	blocked, err := rules.StatusCommentFor("blocked", []string{"SLICE-001@r1"}, strings.Repeat("ab", 16), nil)
	if err != nil {
		t.Fatal(err)
	}
	w.github(func(g *teamGH) { g.comment(g.Issues[fmt.Sprint(n)], "ada-pm", blocked.Body) })
	got := w.line(w.eng).TakenElsewhere(fmt.Sprint(n))
	if got == nil || got.Stage != "blocked" || !strings.Contains(got.Words, "blocked") {
		t.Fatalf("%+v", got)
	}
}

// Nobody else has it: nothing is said. And once this copy has moved after the other's last activity, nothing is said
// again until the other moves.
func TestNothingIsSaidWhenNobodyElseHasItOrThisCopyMovedSince(t *testing.T) {
	w := newTeam(t)
	n := w.ready("SLICE-001", 1, 0, nil, "")
	intake(t, w.eng)
	dispatch(t, w.eng, "SLICE-001")
	if got := w.line(w.eng).TakenElsewhere(fmt.Sprint(n)); got != nil {
		t.Fatalf("%+v", got)
	}
	w, n = takenOver(t)
	w.later(3)
	w.workMoves(n, 2) // the first engineer carried on: a commit on their copy a day after the take-over
	if got := w.line(w.eng).TakenElsewhere(fmt.Sprint(n)); got != nil {
		t.Fatalf("warned again though nothing moved elsewhere: %+v", got)
	}
}

// GitHub out of reach: a line saying it could not be checked, never a failure.
func TestGitHubOutOfReachIsSaidAndStopsNothing(t *testing.T) {
	w, n := takenOver(t)
	w.fail(false, false, "")
	got := w.line(w.eng).TakenElsewhere(fmt.Sprint(n))
	if got == nil || got.Unknown != "network" || got.By != "" || !strings.Contains(got.Words, "could not read issue") {
		t.Fatalf("%+v", got)
	}
}

// A slice kept as a ready folder has no issue to read, and a ticket that came from no slice has none either: nothing is said.
func TestASliceWithNoIssueSaysItCannotBeSeen(t *testing.T) {
	t.Parallel()
	p := testkit.New(t)
	readyFolder(t, p, "SLICE-001", []string{})
	p.Commit("Ready a slice")
	p.Root = tree(standIns())
	var rep Report
	p.Mach("product", "intake").OK().Into(&rep)
	ticket := *rep.Created[0].TicketID
	l := open(t, p, standIns())
	got := l.TakenElsewhere(ticket)
	if got != nil { // a slice with no issue says nothing: a line on every run of a local project's ticket would be noise
		t.Fatalf("%+v", got)
	}
	if got := l.TakenElsewhere("LOCAL-777"); got != nil {
		t.Fatalf("%+v", got)
	}
}

// Anyone may comment on a public issue. An account with no role that posts MACH's own claim and status templates is not
// a teammate: the person is told nothing about it.
func TestAStrangersClaimOnTheIssueIsNotATakeOver(t *testing.T) {
	w := newTeam(t)
	n := w.ready("SLICE-001", 1, 0, nil, "")
	intake(t, w.eng)
	dispatch(t, w.eng, "SLICE-001")
	w.later(1)
	body, _ := rules.ClaimComment("SLICE-001", 1, "deadbeefdeadbeef", true)
	shipped, _ := rules.StatusCommentFor("shipped", []string{"SLICE-001@r1"}, strings.Repeat("cd", 16), nil)
	w.github(func(g *teamGH) {
		g.Accounts["mallory"] = teamAccount{ID: 9999, Role: ""}
		g.comment(g.Issues[fmt.Sprint(n)], "mallory", body)
		g.comment(g.Issues[fmt.Sprint(n)], "mallory", shipped.Body)
	})
	if got := w.line(w.eng).TakenElsewhere(fmt.Sprint(n)); got != nil {
		t.Fatalf("a stranger's comment was taken for a take-over: %+v", got)
	}
}

// A claim that went stale, which this machine then took the slice from, is not someone else still holding it.
func TestProgressDoesNotNameAStaleClaimThisMachineTookFrom(t *testing.T) {
	w := newTeam(t)
	n := w.ready("SLICE-001", 1, 0, nil, "")
	w.postClaim(n, "ben-pm", "0123456789abcdef")
	w.quietDays(w.eng, 3)
	w.later(10)
	intake(t, w.eng)
	dispatch(t, w.eng, "SLICE-001")
	if got := progressOf(t, w.eng).slice("SLICE-001"); got == nil || got.AlsoHeldBy != "" {
		t.Fatalf("%+v", got)
	}
}
