package intake

// `mach progress`: where every slice of every epic stands, on this machine and on the others', from the slices' issues
// on GitHub or the ready folders in Git, with this machine's own tickets. The team tests' stand-in for GitHub serves
// two engineers' Factories here too, so these tests do not run in parallel either.

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"mach/internal/issues/rules"
	"mach/internal/testkit"
)

func progressOf(t *testing.T, p *testkit.Project) *Progress {
	t.Helper()
	var got Progress
	p.Mach("progress").OK().Into(&got)
	return &got
}

// progressWords is the progress as a person reads it.
func progressWords(t *testing.T, l *Line) string {
	t.Helper()
	got, err := l.Progress()
	if err != nil {
		t.Fatal(err)
	}
	return got.Words()
}

func (p *Progress) slice(id string) *SliceProgress {
	for _, e := range p.Epics {
		for i := range e.Slices {
			if e.Slices[i].SliceID == id {
				return &e.Slices[i]
			}
		}
	}
	return nil
}

// A slice another engineer's Factory is building is shown with who has it, the stage its issue gives, and when it last
// moved, on a machine that has taken nothing in. The look writes nothing: not to GitHub, and no ledger here.
func TestProgressSaysWhoIsBuildingASliceOnAnotherMachine(t *testing.T) {
	w := newTeam(t)
	n := w.ready("SLICE-001", 1, 0, nil, "")
	intake(t, w.eng)
	dispatch(t, w.eng, "SLICE-001")
	calls := len(w.load().Calls)
	got := progressOf(t, w.eng2)
	if len(got.Epics) != 1 || deref(got.Epics[0].EpicID) != "EPIC-001" || deref(got.Epics[0].Title) != "Team membership" {
		t.Fatalf("%+v", got.Epics)
	}
	s := got.slice("SLICE-001")
	if s == nil || s.State != "in_progress" || s.Who != "@erin-eng" || s.Here || s.Stage != "building" || s.LastActivity == "" || s.Stale ||
		deref(s.Issue) != int(n) {
		t.Fatalf("%+v", s)
	}
	if got.Epics[0].Counts["in_progress"] != 1 {
		t.Fatalf("%+v", got.Epics[0].Counts)
	}
	if writes := w.writesSince(calls); len(writes) != 0 {
		t.Fatalf("a look wrote to GitHub: %v", writes)
	}
	if w.eng2.Exists(".factory/intake/ledger.json") {
		t.Fatal("a look wrote the ledger")
	}
	words := progressWords(t, w.line(w.eng2))
	for _, want := range []string{"EPIC-001", "SLICE-001", "@erin-eng", "building"} {
		if !strings.Contains(words, want) {
			t.Fatalf("no %s in:\n%s", want, words)
		}
	}
}

// The machine that builds the slice sees its own ticket: here, at the ticket's stage, and waiting for a person when its
// next step is a stop for one.
func TestProgressShowsThisMachinesOwnTicketAndWhatItWaitsFor(t *testing.T) {
	w := newTeam(t)
	n := w.ready("SLICE-001", 1, 0, nil, "")
	intake(t, w.eng)
	dispatch(t, w.eng, "SLICE-001")
	s := progressOf(t, w.eng).slice("SLICE-001")
	if s == nil || s.State != "in_progress" || !s.Here || s.Who != "this machine" || s.Stage != "planning" || deref(s.TicketID) != fmt.Sprint(n) {
		t.Fatalf("%+v", s)
	}
	needs := w.needs()
	needs.NextStep = func(context.Context, string, string, bool) Step {
		return Step{Action: "stop", Stop: true, Needs: "person", Stage: "awaiting-human", Reason: "A person approves."}
	}
	w.eng.Root = tree(needs)
	path := fmt.Sprintf(".factory/worktrees/%d/cell.json", n)
	w.eng.Write(path, strings.Replace(w.eng.Read(path), `"spec-ready"`, `"awaiting-human"`, 1))
	got := progressOf(t, w.eng)
	s = got.slice("SLICE-001")
	if s.State != "waiting_for_person" || s.Stage != "awaiting approval" || s.WaitingFor != "person" {
		t.Fatalf("%+v", s)
	}
	if !slices.Contains(got.WaitingForAPerson, "SLICE-001") {
		t.Fatalf("%+v", got.WaitingForAPerson)
	}
}

// A slice whose holder went quiet is flagged stale, and the slices that wait for it are named with it, so a stalled
// slice holding up an epic is visible.
func TestProgressFlagsAStaleSliceAndWhatItHoldsUp(t *testing.T) {
	w := newTeam(t)
	n := w.ready("SLICE-001", 1, 0, nil, "")
	w.ready("SLICE-002", 1, 0, []int{int(n)}, "")
	intake(t, w.eng)
	dispatch(t, w.eng, "SLICE-001")
	w.quietDays(w.eng2, 3)
	w.later(5)
	got := progressOf(t, w.eng2)
	first, second := got.slice("SLICE-001"), got.slice("SLICE-002")
	if first == nil || !first.Stale || first.State != "in_progress" || !slices.Equal(first.HoldsUp, []string{"SLICE-002"}) {
		t.Fatalf("%+v", first)
	}
	if second == nil || second.State != "blocked" || !slices.Equal(second.WaitsOn, []string{"SLICE-001"}) {
		t.Fatalf("%+v", second)
	}
	if len(got.HoldingUp) != 1 || got.HoldingUp[0].SliceID != "SLICE-001" || !slices.Equal(got.HoldingUp[0].HoldsUp, []string{"SLICE-002"}) ||
		!strings.Contains(got.HoldingUp[0].Words, "no activity for 5 days") {
		t.Fatalf("%+v", got.HoldingUp)
	}
	if got.StaleAfterDays != 3 {
		t.Fatalf("%d", got.StaleAfterDays)
	}
}

// What the issue says of the other copy is its stage: a question for the product manager is a wait for a person.
func TestProgressReadsTheStageTheOtherFactoryWroteOnTheIssue(t *testing.T) {
	w := newTeam(t)
	n := w.ready("SLICE-001", 1, 0, nil, "")
	intake(t, w.eng)
	dispatch(t, w.eng, "SLICE-001")
	question := "Which plan may invite?"
	asked, err := rules.StatusCommentFor("question", []string{"SLICE-001@r1"}, strings.Repeat("ab", 16), &question)
	if err != nil {
		t.Fatal(err)
	}
	w.github(func(g *teamGH) { g.comment(g.Issues[fmt.Sprint(n)], "erin-eng", asked.Body) })
	s := progressOf(t, w.eng2).slice("SLICE-001")
	if s == nil || s.State != "waiting_for_person" || s.Stage != "question for the product manager" || s.Who != "@erin-eng" {
		t.Fatalf("%+v", s)
	}
	// A status comment by an account that does not hold the slice says nothing of the holder's work.
	blocked, _ := rules.StatusCommentFor("blocked", []string{"SLICE-001@r1"}, strings.Repeat("cd", 16), nil)
	w.github(func(g *teamGH) { g.comment(g.Issues[fmt.Sprint(n)], "ben-pm", blocked.Body) })
	if s := progressOf(t, w.eng2).slice("SLICE-001"); s.State != "waiting_for_person" {
		t.Fatalf("another account's comment moved it: %+v", s)
	}
}

// Shipped work, ready work nobody has, and the epic's slices not yet marked ready, each said as what it is. Nothing of a
// spec or a why is in the answer.
func TestProgressCoversShippedReadyAndNotStartedAndCarriesNoSpecText(t *testing.T) {
	w := newTeam(t)
	n := w.ready("SLICE-001", 1, 0, nil, "")
	second := w.ready("SLICE-002", 1, 0, nil, "")
	w.github(func(g *teamGH) {
		g.Issues["9"] = &teamIssue{Number: 9, Author: "ada-pm", State: "open", Title: "SLICE-003: Remove a teammate", Labels: []string{"mach:slice"}}
		g.Issues["1"].SubIssues = append(g.Issues["1"].SubIssues, 9)
	})
	intake(t, w.eng)
	dispatch(t, w.eng, "SLICE-001")
	w.integrate(w.eng, n)
	got := progressOf(t, w.eng)
	if s := got.slice("SLICE-001"); s == nil || s.State != "shipped" {
		t.Fatalf("%+v", s)
	}
	if s := got.slice("SLICE-002"); s == nil || s.State != "ready" || s.Who != "" || deref(s.Issue) != int(second) {
		t.Fatalf("%+v", s)
	}
	var later *SliceProgress
	for i, s := range got.Epics[0].Slices {
		if deref(s.Issue) == 9 {
			later = &got.Epics[0].Slices[i]
		}
	}
	if later == nil || later.State != "not_started" {
		t.Fatalf("%+v", got.Epics[0].Slices)
	}
	out := w.eng.Mach("progress").OK().Stdout + progressWords(t, w.line(w.eng))
	for _, line := range strings.Split(w.spec+"\n"+w.why, "\n") {
		if line = strings.TrimSpace(line); len(line) > 40 && strings.Contains(out, line) {
			t.Fatalf("the answer carries the slice's text: %q", line)
		}
	}
}

// GitHub out of reach: what this machine knows is still said, with one line saying what could not be read.
func TestProgressAnswersWhenGitHubCannotBeReached(t *testing.T) {
	w := newTeam(t)
	w.ready("SLICE-001", 1, 0, nil, "")
	intake(t, w.eng)
	dispatch(t, w.eng, "SLICE-001")
	w.fail(false, false, "")
	got := progressOf(t, w.eng)
	if s := got.slice("SLICE-001"); s == nil || !s.Here || s.State != "in_progress" {
		t.Fatalf("%+v", s)
	}
	if !slices.ContainsFunc(got.Notes, func(n string) bool { return strings.Contains(n, "GitHub could not be read") }) {
		t.Fatalf("%q", got.Notes)
	}
}

// A project that keeps its slices as ready folders in Git: the same view from the folders and this machine's tickets,
// with a line saying that work on other machines shows only once it is merged. Tickets that belong to no slice are
// listed apart.
func TestProgressWorksFromReadyFoldersInGit(t *testing.T) {
	t.Parallel()
	p := testkit.New(t)
	readyFolder(t, p, "SLICE-001", []string{})
	readyFolder(t, p, "SLICE-002", []string{"SLICE-001"})
	p.Commit("Ready two slices")
	p.Root = tree(standIns())
	before := progressOf(t, p)
	if s := before.slice("SLICE-001"); s == nil || s.State != "ready" {
		t.Fatalf("before intake: %+v", s)
	}
	if s := before.slice("SLICE-002"); s == nil || s.State != "blocked" || !slices.Equal(s.WaitsOn, []string{"SLICE-001"}) {
		t.Fatalf("before intake: %+v", s)
	}
	if p.Exists(".factory/intake/ledger.json") {
		t.Fatal("a look wrote the ledger")
	}
	p.Mach("product", "intake").OK()
	ledger := p.Read(".factory/intake/ledger.json")
	p.Record(".factory/worktrees/LOCAL-900/cell.json", map[string]any{"ticket_id": "LOCAL-900", "title": "Fix the footer", "stage": "building"})
	got := progressOf(t, p)
	if got.Store != "git" || len(got.Epics) != 1 || deref(got.Epics[0].EpicID) != "EPIC-001" {
		t.Fatalf("%+v", got)
	}
	if s := got.slice("SLICE-001"); s == nil || s.State != "ready" || s.TicketID == nil {
		t.Fatalf("%+v", s)
	}
	if s := got.slice("SLICE-002"); s == nil || s.State != "blocked" || !slices.Equal(s.WaitsOn, []string{"SLICE-001"}) {
		t.Fatalf("%+v", s)
	}
	if len(got.Tickets) != 1 || got.Tickets[0].TicketID != "LOCAL-900" || got.Tickets[0].Stage != "building" || got.Tickets[0].State != "in_progress" {
		t.Fatalf("%+v", got.Tickets)
	}
	if !slices.ContainsFunc(got.Notes, func(n string) bool { return strings.Contains(n, "only once it is merged") }) {
		t.Fatalf("%q", got.Notes)
	}
	if p.Read(".factory/intake/ledger.json") != ledger {
		t.Fatal("a look changed the ledger")
	}
	if _, err := os.Stat(p.Path(".factory", "intake", "ledger.lock")); err == nil {
		t.Fatal("a look took the intake lock")
	}
}
