package intake

// 0.53.0: Product Studio shares slices before they are ready, as proposals (mach:slice and mach:proposed, no approval),
// for the team to see and refine. The Factory never builds one: it is not taken in, dispatched, claimed or written to,
// and never among the slices not accepted. It is said only where it helps: what a ready slice waits for, and, in
// `mach progress`, what is coming. The team tests' stand-in for GitHub, so these do not run in parallel.

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"mach/internal/factory/intake/specs"
	"mach/internal/issues/rules"
)

// propose shares a slice as Product Studio does before it is ready: a new issue under the epic, labelled mach:slice and
// mach:proposed, with its draft and no approval, assigned to whoever refines it.
func (w *team) propose(slice string, depends []int, assignees ...string) int64 {
	w.t.Helper()
	why := strings.ReplaceAll(w.why, "SLICE-001", slice)
	spec := strings.ReplaceAll(w.spec, "SLICE-001", slice)
	body, err := rules.SliceIssueBody(rules.SliceBodyFields{SliceID: slice, Revision: 1, Epic: int(w.epic), Depends: depends, Why: why, Spec: spec})
	if err != nil {
		w.t.Fatal(err)
	}
	var number int64
	w.github(func(g *teamGH) {
		number = int64(len(g.Issues) + 1)
		g.Issues[fmt.Sprint(number)] = &teamIssue{Number: number, Author: "ada-pm", State: "open", Title: slice + ": Export the team list",
			Body: body, Labels: []string{"mach:proposed", "mach:slice"}, UpdatedAt: g.tick(), Assignees: assignees}
		epic := g.Issues[fmt.Sprint(w.epic)]
		epic.SubIssues = append(epic.SubIssues, number)
	})
	return number
}

// markReady is product marking a proposal ready in Product Studio: mach:proposed comes off, the approval and mach:ready
// go on, on the same issue.
func (w *team) markReady(n int64, slice string, depends []int) {
	w.t.Helper()
	w.unlabel(n, "mach:proposed", "ada-pm")
	w.ready(slice, 1, n, depends, "")
}

// callsOn are the gh calls from the from-th on that name issue n, as an argument or in an API path.
func (w *team) callsOn(from int, n int64) [][]string {
	var found [][]string
	for _, c := range w.load().Calls[from:] {
		for i, a := range c {
			if a == fmt.Sprint(n) && i > 0 && c[0] == "issue" || strings.Contains(a, fmt.Sprintf("/issues/%d/", n)) || strings.HasSuffix(a, fmt.Sprintf("/issues/%d", n)) {
				found = append(found, c)
				break
			}
		}
	}
	return found
}

// A proposal is left alone: not taken in, not among the slices not accepted, never claimed, labelled or commented on,
// and not in the plan; the ledger records nothing about it while nothing depends on it.
func TestAProposalIsNeverTakenInJudgedOrWrittenTo(t *testing.T) {
	w := newTeam(t)
	ready := w.ready("SLICE-001", 1, 0, nil, "")
	proposal := w.propose("SLICE-002", nil, "ben-pm")
	calls := len(w.load().Calls)
	rep := intake(t, w.eng)
	if len(rep.Created) != 1 || rep.Created[0].SliceID != "SLICE-001" {
		t.Fatalf("%+v", rep.Created)
	}
	if len(rep.NotAccepted) != 0 || len(rep.Withdrawn) != 0 {
		t.Fatalf("a proposal was judged: %+v %+v", rep.NotAccepted, rep.Withdrawn)
	}
	dispatch(t, w.eng, "--ready")
	pullOf(t, w.eng)
	if w.hasCell(w.eng, proposal) {
		t.Fatal("a proposal was dispatched")
	}
	if !w.hasCell(w.eng, ready) {
		t.Fatal("the ready slice was not dispatched")
	}
	for _, c := range w.callsOn(calls, proposal) {
		if c[0] == "issue" && c[1] != "list" || slices.Contains(c, "PATCH") {
			t.Fatalf("the Factory wrote to or read a proposal one by one: %v", c)
		}
		if strings.HasSuffix(c[len(c)-1], "/comments") || slices.ContainsFunc(c, func(a string) bool { return strings.Contains(a, "/events") || strings.Contains(a, "/comments") }) {
			t.Fatalf("a proposal was judged: %v", c)
		}
	}
	issue := w.issue(proposal)
	if len(issue.Comments) != 0 || !slices.Equal(issue.Labels, []string{"mach:proposed", "mach:slice"}) {
		t.Fatalf("the proposal's issue changed: %+v", issue)
	}
	led := ledgerOf(t, w.eng)
	if led.Slices["SLICE-002"] != nil || led.Checked[fmt.Sprint(proposal)] != nil || led.Proposed != nil {
		t.Fatalf("the ledger holds the proposal: %+v %+v %+v", led.Slices["SLICE-002"], led.Checked, led.Proposed)
	}
	if strings.Contains(w.eng.Read(".factory/intake/events.jsonl"), "SLICE-002") {
		t.Fatal("an event names the proposal")
	}
	if planOf(t, w.eng).Row("SLICE-002") != nil {
		t.Fatal("the plan has a row for the proposal")
	}
	// A person naming it is told there is no approved slice by that name, and what makes it one.
	res := dispatch(t, w.eng, fmt.Sprint(proposal), "--by-person")
	if len(res.Dispatched) != 0 || len(res.Refused) != 1 || !strings.Contains(strings.Join(res.Refused[0].Why, " "), "marked ready in Product Studio") {
		t.Fatalf("%+v", res)
	}
}

// A ready slice that depends on a proposal waits for it, and its reason says so plainly, naming it: not unknown, not
// missing. Once product marks it ready, it is taken in on the same issue like any other, and the wait is an ordinary one.
func TestAReadySliceSaysItWaitsForAProposal(t *testing.T) {
	w := newTeam(t)
	proposal := w.propose("SLICE-003", nil)
	w.ready("SLICE-002", 1, 0, []int{int(proposal)}, "")
	intake(t, w.eng)
	row := planOf(t, w.eng).Row("SLICE-002")
	if row == nil || row.State != "blocked" || row.Dispatchable || len(row.DependsOn) != 1 {
		t.Fatalf("%+v", row)
	}
	dep := row.DependsOn[0]
	if !dep.Proposed || dep.Unknown || dep.Integrated || deref(dep.SliceID) != "SLICE-003" || dep.Name != fmt.Sprintf("#%d (SLICE-003)", proposal) ||
		dep.State != proposedState {
		t.Fatalf("%+v", dep)
	}
	said := strings.Join(row.Reasons, " ")
	if !strings.Contains(said, fmt.Sprintf("waits for #%d (SLICE-003)", proposal)) || !strings.Contains(said, "not marked ready yet") ||
		strings.Contains(said, "not taken in") || strings.Contains(said, "not known") {
		t.Fatalf("%q", said)
	}
	if led := ledgerOf(t, w.eng); led.Proposed[fmt.Sprint(proposal)] == nil || deref(led.Proposed[fmt.Sprint(proposal)].SliceID) != "SLICE-003" {
		t.Fatalf("%+v", led.Proposed)
	}
	res := dispatch(t, w.eng, "--ready")
	if len(res.Dispatched) != 0 {
		t.Fatalf("a slice waiting for a proposal was dispatched: %+v", res)
	}

	w.markReady(proposal, "SLICE-003", nil)
	rep := intake(t, w.eng)
	if len(rep.Created) != 1 || rep.Created[0].SliceID != "SLICE-003" || deref(rep.Created[0].Issue) != int(proposal) {
		t.Fatalf("%+v", rep.Created)
	}
	if led := ledgerOf(t, w.eng); led.Proposed != nil {
		t.Fatalf("a proposal that is ready now is still recorded: %+v", led.Proposed)
	}
	row = planOf(t, w.eng).Row("SLICE-002")
	if row == nil || row.State != "blocked" || row.DependsOn[0].Proposed || deref(row.DependsOn[0].SliceID) != "SLICE-003" {
		t.Fatalf("%+v", row)
	}
	if first := planOf(t, w.eng).Row("SLICE-003"); first == nil || first.State != "ready" {
		t.Fatalf("%+v", first)
	}
}

// A slice taken back to a proposal after it was taken in, before it was dispatched, is not ready any more, and the
// reason says what happened. Its issue is never claimed.
func TestASliceTakenBackToAProposalIsNotBuilt(t *testing.T) {
	w := newTeam(t)
	n := w.ready("SLICE-001", 1, 0, nil, "")
	intake(t, w.eng)
	w.unlabel(n, "mach:ready", "ada-pm")
	w.github(func(g *teamGH) {
		g.Issues[fmt.Sprint(n)].Labels = append(g.Issues[fmt.Sprint(n)].Labels, "mach:proposed")
	})
	rep := intake(t, w.eng)
	if len(rep.Withdrawn) != 1 || !strings.Contains(rep.Withdrawn[0].Reason, "is a proposal again") {
		t.Fatalf("%+v", rep.Withdrawn)
	}
	calls := len(w.load().Calls)
	res := dispatch(t, w.eng, "--ready")
	if len(res.Dispatched) != 0 || w.hasCell(w.eng, n) || len(w.writesSince(calls)) != 0 {
		t.Fatalf("%+v", res)
	}
}

// An issue caught part-way through being marked ready carries both labels: its approval decides, as for any ready
// slice, and the stray label is noted once.
func TestAnIssueWithBothLabelsIsJudgedByItsApprovalAndNotedOnce(t *testing.T) {
	w := newTeam(t)
	n := w.ready("SLICE-001", 1, 0, nil, "")
	w.github(func(g *teamGH) {
		g.Issues[fmt.Sprint(n)].Labels = append(g.Issues[fmt.Sprint(n)].Labels, "mach:proposed")
	})
	rep := intake(t, w.eng)
	if len(rep.Created) != 1 || rep.Created[0].SliceID != "SLICE-001" {
		t.Fatalf("%+v", rep)
	}
	noted := 0
	for _, note := range rep.Notes {
		if strings.Contains(note, fmt.Sprintf("Issue #%d carries mach:proposed", n)) {
			noted++
		}
	}
	if noted != 1 {
		t.Fatalf("%q", rep.Notes)
	}
	// Without an approval it is not accepted, as any ready slice without one is.
	other := w.propose("SLICE-002", nil)
	w.github(func(g *teamGH) {
		g.Issues[fmt.Sprint(other)].Labels = append(g.Issues[fmt.Sprint(other)].Labels, "mach:ready")
	})
	rep = intake(t, w.eng)
	if len(rep.NotAccepted) != 1 || deref(rep.NotAccepted[0].Issue) != int(other) {
		t.Fatalf("%+v", rep.NotAccepted)
	}
}

// `mach progress` shows what is coming: each proposal under its epic, after the slices that are ready or further, as
// proposed, with who is refining it, and one line per epic saying how many. A proposal is never waiting, stale or
// holding anything up. A closed proposal is nothing.
func TestProgressShowsProposalsUnderTheirEpics(t *testing.T) {
	w := newTeam(t)
	refined := w.propose("SLICE-003", nil, "ben-pm")
	w.ready("SLICE-001", 1, 0, nil, "")
	w.ready("SLICE-002", 1, 0, []int{int(refined)}, "")
	quiet := w.propose("SLICE-004", nil)
	closed := w.propose("SLICE-005", nil)
	w.github(func(g *teamGH) {
		g.Issues[fmt.Sprint(closed)].State = "closed"
		// Another epic whose only slice is a proposal: it is read once, for its ID and title.
		epic, _ := rules.EpicIssueBody("EPIC-002", []string{"Teams can leave"}, nil, false)
		g.Issues["40"] = &teamIssue{Number: 40, Author: "ada-pm", State: "open", Title: "Leaving a team", Body: epic, Labels: []string{"mach:epic"},
			SubIssues: []int64{41}}
		body, _ := rules.SliceIssueBody(rules.SliceBodyFields{SliceID: "SLICE-006", Revision: 1, Epic: 40, Why: "why", Spec: "spec"})
		g.Issues["41"] = &teamIssue{Number: 41, Author: "ada-pm", State: "open", Title: "SLICE-006: Leave a team", Body: body,
			Labels: []string{"mach:proposed", "mach:slice"}, Assignees: []string{"ada-pm", "not a login"}}
	})
	intake(t, w.eng)
	w.quietDays(w.eng, 3)
	w.later(30)
	got := progressOf(t, w.eng)
	if len(got.Epics) != 2 || got.Proposed != 3 {
		t.Fatalf("%d %+v", got.Proposed, got.Epics)
	}
	first := got.Epics[0]
	var order []string
	for _, s := range first.Slices {
		order = append(order, s.SliceID)
	}
	if !slices.Equal(order, []string{"SLICE-001", "SLICE-002", "SLICE-003", "SLICE-004"}) {
		t.Fatalf("%v", order)
	}
	if first.Proposed != 2 || first.Counts["proposed"] != 2 || first.Counts["not_started"] != 0 {
		t.Fatalf("%+v", first)
	}
	if s := got.slice("SLICE-003"); s == nil || s.State != "proposed" || !slices.Equal(s.RefinedBy, []string{"ben-pm"}) || s.Stale || s.Who != "" ||
		deref(s.Issue) != int(refined) {
		t.Fatalf("%+v", s)
	}
	if s := got.slice("SLICE-004"); s == nil || s.State != "proposed" || len(s.RefinedBy) != 0 || deref(s.Issue) != int(quiet) {
		t.Fatalf("%+v", s)
	}
	if s := got.slice("SLICE-002"); s == nil || s.State != "blocked" || !slices.Equal(s.WaitsOn, []string{"SLICE-003"}) {
		t.Fatalf("%+v", s)
	}
	if s := got.slice("SLICE-005"); s != nil {
		t.Fatalf("a closed proposal is shown: %+v", s)
	}
	second := got.Epics[1]
	if deref(second.EpicID) != "EPIC-002" || deref(second.Title) != "Leaving a team" || second.Proposed != 1 ||
		!slices.Equal(second.Slices[0].RefinedBy, []string{"ada-pm"}) {
		t.Fatalf("%+v", second)
	}
	for _, name := range append(append(got.WaitingForAPerson, got.Stale...), "") {
		if strings.HasPrefix(name, "SLICE-00") && name >= "SLICE-003" {
			t.Fatalf("a proposal is waiting or stale: %v %v", got.WaitingForAPerson, got.Stale)
		}
	}
	for _, h := range got.HoldingUp {
		if h.SliceID == "SLICE-003" {
			t.Fatalf("a proposal is said to hold work up: %+v", h)
		}
	}
	words := got.Words()
	for _, want := range []string{"SLICE-003", "proposed, refined by @ben-pm", "2 proposed: shared by product to refine", "1 proposed:",
		"EPIC-002 Leaving a team (#40): nothing marked ready yet"} {
		if !strings.Contains(words, want) {
			t.Fatalf("no %q in:\n%s", want, words)
		}
	}
	if strings.Contains(words, "—") || strings.Contains(words, "–") {
		t.Fatalf("a dash in:\n%s", words)
	}
}

// A slice written before Product Studio existed is already on the integration branch with no issue. When product
// adopts it and shares it, it gains an issue for the first time: whether that issue is a proposal, marked ready or
// neither, the Factory never dispatches it, reissues it or builds it again.
func TestAShippedSliceThatGainsAnIssueIsCompleted(t *testing.T) {
	for _, as := range []string{"ready", "proposed", "neither"} {
		t.Run(as, func(t *testing.T) {
			w := newTeam(t)
			spec := strings.ReplaceAll(w.spec, "SLICE-001", "SLICE-007")
			w.eng.Write(specs.SpecsDir+specs.SpecName("SLICE-007", spec), spec)
			w.eng.Commit("A slice built before Product Studio")
			var n int64
			switch as {
			case "ready":
				n = w.ready("SLICE-007", 1, 0, nil, "")
			case "proposed":
				n = w.propose("SLICE-007", nil)
			default:
				n = w.propose("SLICE-007", nil)
				w.unlabel(n, "mach:proposed", "ada-pm")
			}
			rep := intake(t, w.eng)
			if len(rep.NotAccepted) != 0 {
				t.Fatalf("%+v", rep.NotAccepted)
			}
			calls := len(w.load().Calls)
			res := dispatch(t, w.eng, "--ready")
			pullOf(t, w.eng)
			if len(res.Dispatched) != 0 || w.hasCell(w.eng, n) {
				t.Fatalf("a shipped slice was dispatched: %+v", res)
			}
			for _, c := range w.writesSince(calls) {
				if slices.Contains(c, fmt.Sprint(n)) {
					t.Fatalf("its issue was written to: %v", c)
				}
			}
			w.eng.Mach("product", "intake", "--reissue", "SLICE-007").Refused("intake-refused")
			row := planOf(t, w.eng).Row("SLICE-007")
			switch as {
			case "ready":
				if row == nil || row.State != "completed" || !row.Elsewhere {
					t.Fatalf("%+v", row)
				}
			default:
				if row != nil {
					t.Fatalf("%+v", row)
				}
			}
			if s := progressOf(t, w.eng).slice("SLICE-007"); as != "neither" && (s == nil || s.State != "shipped") {
				t.Fatalf("%+v", s)
			}
		})
	}
}
