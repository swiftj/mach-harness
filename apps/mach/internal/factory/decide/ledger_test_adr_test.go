package decide

import (
	"slices"
	"strings"
	"testing"

	"mach/internal/adr"
	"mach/internal/cli"
	"mach/internal/factory/decide/explain"
	"mach/internal/testkit"
	"mach/internal/work"
)

// What decide offers and explain says when a ticket stops for an architecture decision, from tests/test_adr.py
// (CheckPlanTest, ProposalTest, ConflictTest, TimingTest). The belt's stops themselves are tested in
// internal/factory/belt; here the belt is the fx's stand-in step, and the records are 0.38.1's with the decision
// parts a station writes.

const adrLPython = "---\nstatus: accepted\ndate: 2026-11-01\napplies-to:\n  - path:app/**\n---\n\n# Write the service in Python\n\n" +
	"## Context and Problem Statement\n\nPlain text.\n"

// adrLFx is a 0.38.1 fixture with decide's commands, and ADR-0001 committed on its main branch.
func adrLFx(t *testing.T, fixture string) *fx {
	t.Helper()
	f := newFx(t)
	f.p = testkit.Fixture(t, fixture)
	f.p.Root = &cli.Command{Name: "mach", Sub: Commands(f.n)}
	f.adrLMain("0001-use-python.md", adrLPython)
	return f
}

func (f *fx) adrLMain(name, text string) {
	f.t.Helper()
	f.p.Write("docs/adr/"+name, text)
	f.p.Commit("adr: " + name)
}

// adrLStop is the belt's stop for needs, as the fx's stand-in step.
func (f *fx) adrLStop(needs, reason string) {
	f.steps[ticket] = explain.Step{Action: "stop", Stop: true, Needs: &needs, Reason: reason}
}

func (f *fx) adrLCell(change func(c *work.Cell)) {
	f.t.Helper()
	tk, err := work.At(f.p.Dir, ticket, work.Env{Now: f.p.Now, Getenv: func(string) string { return "" }})
	if err != nil {
		f.t.Fatal(err)
	}
	if _, err := tk.Update(func(c *work.Cell) error { change(c); return nil }); err != nil {
		f.t.Fatal(err)
	}
}

func adrLKeys(item *Ticket) []string {
	var out []string
	for _, o := range item.Options {
		out = append(out, o.Key)
	}
	return out
}

// An ADR on the main branch that cannot be read: decide offers to check again once it is fixed, park, or abandon.
func TestAnUnreadableADROnMainOffersCheckAgainParkOrAbandon(t *testing.T) {
	f := adrLFx(t, "groomed")
	f.adrLMain("0002-broken.md", "---\nstatus: acepted\n---\n\n# Broken\n")
	f.adrLStop("adr-fix", "An architecture decision record on the main branch cannot be read.")
	item := f.one()
	if item.State != "adr-fix" || !slices.Equal(adrLKeys(item), []string{"run", "park", "abandon"}) {
		t.Fatalf("%s %v", item.State, adrLKeys(item))
	}
	if facts := item.Situation.ADRProblems; len(facts) == 0 || !strings.Contains(facts[0], "status 'acepted' is not one of") {
		t.Errorf("problems %v", facts)
	}
}

// A High-risk ticket waiting for its proposal to be accepted: accepting it is offered first and never recommended by
// rule, and the proposal is shown first.
func TestAProposalWaitingForAcceptanceIsOfferedAndNeverRecommended(t *testing.T) {
	f := adrLFx(t, "planned")
	const file = "docs/adr/0002-store-invitations-in-sqlite.md"
	f.write(ticket, "repo/"+file, "---\nstatus: proposed\n---\n\n# Store invitations in SQLite\n")
	f.adrLCell(func(c *work.Cell) {
		c.Risk = work.Str("High")
		c.ADRs.Proposed = append(c.ADRs.Proposed, adr.PlannedADR{ID: "ADR-0002", Digest: "x", Title: "Store invitations in SQLite", File: file})
	})
	f.adrLStop("adr-acceptance", "This High-risk ticket's plan proposes a new architecture decision (ADR-0002).")
	item := f.one()
	if item.State != "adr-acceptance" || explain.Val(item.Options[0].Route) != "adr accept LOCAL-001 ADR-0002" {
		t.Fatalf("%s %+v", item.State, item.Options)
	}
	for _, o := range item.Options {
		if o.Recommended {
			t.Errorf("%s is recommended", o.Key)
		}
	}
	if !slices.Contains(item.ShowFirst, ".factory/worktrees/LOCAL-001/repo/"+file) {
		t.Errorf("show first %v", item.ShowFirst)
	}
}

// A plan that cannot follow an accepted ADR: an exception (with the person's reason), park or abandon, never a re-plan
// while the ADR is unchanged; once it is superseded on the main branch, planning again is offered. explain names it.
func TestAConflictOffersAnExceptionAndAReplanOnlyOnceTheADRChanged(t *testing.T) {
	f := adrLFx(t, "groomed")
	f.adrLCell(func(c *work.Cell) {
		c.ADRConflict = &work.ADRConflict{ADR: "ADR-0001", Digest: adr.Digest(adrLPython), Title: "Write the service in Python", File: "docs/adr/0001-use-python.md",
			Reason: "The invitation worker must run inside the Go job runner.", At: "2026-12-04T09:00:00Z"}
	})
	f.adrLStop("adr-decision", "The plan cannot follow ADR-0001.")
	item := f.one()
	if item.State != "adr-conflict" || !slices.Equal(adrLKeys(item), []string{"exception", "park", "abandon"}) {
		t.Fatalf("%s %v", item.State, adrLKeys(item))
	}
	if o := item.Options[0]; explain.Val(o.Route) != `adr except LOCAL-001 ADR-0001 "<why>"` || !o.NeedsReason {
		t.Errorf("%+v", o)
	}
	if item.Recommendation.Basis != "judgement" {
		t.Errorf("recommendation %+v", item.Recommendation)
	}
	if !slices.Contains(item.ShowFirst, "docs/adr/0001-use-python.md") {
		t.Errorf("show first %v", item.ShowFirst)
	}
	if r := f.explain(ticket); r.ADRs == nil || r.ADRs.Conflict == nil || explain.Val(r.ADRs.Conflict.ADR) != "ADR-0001" {
		t.Errorf("explain %+v", r.ADRs)
	}

	f.adrLMain("0001-use-python.md", strings.Replace(adrLPython, "status: accepted", "status: superseded by ADR-0002", 1))
	f.adrLMain("0002-python-or-go.md", strings.Replace(adrLPython, "Write the service in Python", "Write services in Python or Go", 1))
	item = f.one()
	if !slices.Equal(adrLKeys(item), []string{"exception", "replan", "park", "abandon"}) || explain.Val(item.Options[1].Route) != `replan LOCAL-001 "<why>"` {
		t.Fatalf("%v %+v", adrLKeys(item), item.Options)
	}
}

// explain lists an ADR accepted on the main branch after the ticket was planned, with its title.
func TestExplainSaysWhichADRsChangedSinceThePlan(t *testing.T) {
	f := newFx(t)
	f.p = testkit.Fixture(t, "planned")
	f.p.Root = &cli.Command{Name: "mach", Sub: Commands(f.n)}
	f.adrLMain("0001-utc.md", strings.Replace(strings.Replace(adrLPython, "Write the service in Python", "Store every time in UTC", 1), "applies-to:\n  - path:app/**\n", "", 1))
	r := f.explain(ticket)
	if r.ADRs == nil || len(r.ADRs.ChangedSincePlan) == 0 {
		t.Fatalf("%+v", r.ADRs)
	}
	if d := r.ADRs.ChangedSincePlan[0]; d.ADR != "ADR-0001" || d.Change != "accepted after planning" || explain.Val(d.Title) != "Store every time in UTC" {
		t.Errorf("%+v", d)
	}
}
