package joined_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"mach/internal/testkit"
)

// The schedule, as `mach schedule <tickets...>` answers it and as pull's plan takes it, on the factory-enabled fixture
// (three slices 0.38.1 took in, tickets 2, 3 and 4, in the intake ledger), with each ticket planned here: its plan names
// the files it touches, its record the risk tier.

// f1Planned makes a ticket of the factory-enabled fixture planned: stage planned, the risk tier given (nil: not known
// yet), and a plan whose tasks touch the files given.
func f1Planned(t *testing.T, p *testkit.Project, ticket string, risk any, files ...string) {
	t.Helper()
	cell := jsonOf(t, p.Path(".factory/worktrees", ticket, "cell.json"))
	cell["stage"], cell["risk"] = "planned", risk
	p.Record(".factory/worktrees/"+ticket+"/cell.json", cell)
	var tasks, touch strings.Builder
	for i, name := range files {
		fmt.Fprintf(&tasks, "- [ ] T%02d [impl] Change `%s` (FR-01)\n", i+1, name)
		fmt.Fprintf(&touch, "| `%s` | modify | T%02d |\n", name, i+1)
	}
	p.Write(".factory/worktrees/"+ticket+"/plan.md", "# Plan: ticket "+ticket+"\n\n- **App type:** library\n- **Risk tier:** Medium\n"+
		"- **Contracts:** None.\n- **ADRs:** None.\n\n## Contracts\n\n- None.\n\n## Tasks\n\n"+tasks.String()+
		"\n## File touch map\n\n| File | Change | Tasks |\n|------|--------|-------|\n"+touch.String()+"\n## Engineering decisions\n\n- None.\n")
}

type f1Schedule struct {
	Ceiling struct {
		InForce int `json:"in_force"`
		High    int `json:"high"`
	} `json:"ceiling"`
	Start []struct {
		TicketID string  `json:"ticket_id"`
		Until    *string `json:"until"`
	} `json:"start"`
	Held []struct {
		TicketID string   `json:"ticket_id"`
		Rule     string   `json:"rule"`
		Why      string   `json:"why"`
		After    []string `json:"after"`
	} `json:"held"`
	Batches     [][]string `json:"batches"`
	NeverStarts []string   `json:"never_starts"`
}

func (s f1Schedule) started() []string {
	var out []string
	for _, x := range s.Start {
		out = append(out, x.TicketID)
	}
	return out
}

// held is each held ticket as "<ticket> <rule> <after...>".
func (s f1Schedule) held() []string {
	var out []string
	for _, h := range s.Held {
		out = append(out, strings.TrimSpace(h.TicketID+" "+h.Rule+" "+strings.Join(h.After, ",")))
	}
	return out
}

func TestWholeScheduleHonoursEveryRule(t *testing.T) {
	type ticket struct {
		risk  any
		files []string
	}
	disjoint := map[string]ticket{"2": {"Medium", []string{"app/a.py"}}, "3": {"Medium", []string{"app/b.py"}}, "4": {"Medium", []string{"app/c.py"}}}
	with := func(changes map[string]ticket) map[string]ticket {
		out := map[string]ticket{}
		for k, v := range disjoint {
			out[k] = v
		}
		for k, v := range changes {
			out[k] = v
		}
		return out
	}
	for _, c := range []struct {
		name        string
		parallel    int
		high        int
		tickets     map[string]ticket
		park        string
		dependsOn   bool // ticket 4 (SLICE-003) depends on ticket 3 (SLICE-002) in the intake ledger
		start, held []string
	}{
		{name: "max_parallel", parallel: 2, high: 2, tickets: disjoint, start: []string{"2", "3"}, held: []string{"4 ceiling 2,3"}},
		{name: "max_parallel_high", parallel: 3, high: 1, tickets: with(map[string]ticket{"2": {"High", []string{"app/a.py"}}, "3": {"High", []string{"app/b.py"}}}),
			start: []string{"2", "4"}, held: []string{"3 high-risk 2"}},
		// The owner's change from 0.38.1, which counted a tier not known yet as High and so held 3 and 4 here.
		{name: "an unknown tier takes an ordinary place", parallel: 3, high: 1,
			tickets: with(map[string]ticket{"2": {"High", []string{"app/a.py"}}, "3": {nil, []string{"app/b.py"}}, "4": {nil, []string{"app/c.py"}}}),
			start:   []string{"2", "3", "4"}},
		{name: "a parked ticket takes no place", parallel: 2, high: 2, tickets: disjoint, park: "2", start: []string{"3", "4"}, held: []string{"2 parked"}},
		{name: "a dependency", parallel: 3, high: 3, tickets: disjoint, dependsOn: true, start: []string{"2", "3"}, held: []string{"4 dependency 3"}},
		{name: "a file in common", parallel: 3, high: 3, tickets: with(map[string]ticket{"3": {"Medium", []string{"app/b.py", "app/a.py"}}}),
			start: []string{"2", "4"}, held: []string{"3 overlap 2"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			p, m, _ := f1Fixture(t, "factory-enabled")
			p.Record(".factory/config.json", map[string]any{"tickets": map[string]any{"provider": "local"}, "build": map[string]any{"require_audit": false},
				"factory": map[string]any{"max_parallel": c.parallel, "max_parallel_high": c.high}})
			for id, tk := range c.tickets {
				f1Planned(t, p, id, tk.risk, tk.files...)
			}
			if c.dependsOn {
				ledger := jsonOf(t, p.Path(".factory/intake/ledger.json"))
				ledger["slices"].(map[string]any)["SLICE-003"].(map[string]any)["depends"] = []any{map[string]any{"issue": 3}}
				p.Record(".factory/intake/ledger.json", ledger)
			}
			if c.park != "" {
				p.Mach("park", c.park, "Waiting for the identity service.", "--by", "Dana Smith").OK()
			}

			var s f1Schedule
			p.Mach("schedule", "2", "3", "4").OK().Into(&s)
			if s.Ceiling.InForce != c.parallel || s.Ceiling.High != c.high {
				t.Errorf("ceiling %+v, settings %d and %d", s.Ceiling, c.parallel, c.high)
			}
			if !slices.Equal(s.started(), c.start) || !slices.Equal(s.held(), c.held) {
				t.Fatalf("start %v held %v, want start %v held %v\n%+v", s.started(), s.held(), c.start, c.held, s.Held)
			}
			for _, x := range s.Start {
				if x.Until != nil {
					t.Errorf("%s is planned and starts only as far as %s", x.TicketID, *x.Until)
				}
			}
			if c.park != "" {
				// Never started, not even in the advisory order.
				for _, batch := range s.Batches {
					if slices.Contains(batch, c.park) {
						t.Errorf("the parked %s is in the batches %v", c.park, s.Batches)
					}
				}
			}

			// Pull's plan takes the same places: what starts now is what the schedule starts.
			var pulled struct {
				StartNow []struct {
					TicketID string `json:"ticket_id"`
				} `json:"start_now"`
				Parked []struct {
					TicketID string `json:"ticket_id"`
				} `json:"parked"`
				Waits []struct {
					TicketID string `json:"ticket_id"`
				} `json:"waits"`
			}
			p.Mach("pull", "--dry-run").OK().Into(&pulled)
			var now []string
			for _, x := range pulled.StartNow {
				now = append(now, x.TicketID)
			}
			if !slices.Equal(now, c.start) {
				t.Errorf("pull --dry-run starts %v, the schedule %v", now, c.start)
			}
			if c.park != "" && (len(pulled.Parked) != 1 || pulled.Parked[0].TicketID != c.park) {
				t.Errorf("pull's parked: %+v", pulled.Parked)
			}
			if c.dependsOn && (len(pulled.Waits) != 1 || pulled.Waits[0].TicketID != "4") {
				t.Errorf("pull's waits: %+v", pulled.Waits)
			}
			if len(m.launched) != 0 {
				t.Errorf("launched %v", m.launched)
			}
		})
	}
}

// f1Kept is what must not change on a parked ticket: its branch tip, its working copy's state, its record and its
// rounds.
type f1Kept struct{ tip, porcelain, cell, rounds string }

func f1KeptOf(t *testing.T, p *testkit.Project, ticket, branch string) f1Kept {
	t.Helper()
	dir := p.Path(".factory/worktrees", ticket)
	k := f1Kept{tip: strings.TrimSpace(p.Git("rev-parse", branch)), porcelain: p.GitIn(dir+"/repo", "status", "--porcelain"),
		cell: p.Read(".factory/worktrees/" + ticket + "/cell.json")}
	if p.Exists(".factory/worktrees/" + ticket + "/rounds.json") {
		k.rounds = p.Read(".factory/worktrees/" + ticket + "/rounds.json")
	}
	return k
}

// A parked ticket through a person's pull and factory start, and one supervisor pass run here: it is not started, gets
// no fresh rounds, and its branch, working copy, record and rounds are as they were. The same without the parking is
// the control: there the ticket is carried on. Then /mach <ticket> (next --by-person) unparks it, says so, and it
// carries on from where it stopped. Not parallel: factory start needs a stand-in claude on PATH for its probe.
func TestWholeParkedTicketIsLeftAlone(t *testing.T) {
	for _, c := range []struct {
		fixture, ticket, branch string
		park                    bool
		then                    string // the step it carries on with once a person names it
	}{
		// At its last round, stopped for a person: a person's start would give it a fresh set and carry it on.
		{"stopped", ticketID, "feature/" + ticketID, true, "revise"},
		{"stopped", ticketID, "feature/" + ticketID, false, ""},
		// In the intake line with two others: the supervisor would claim it and start an execution.
		{"factory-enabled", "3", "feature/3", true, "plan"},
		{"factory-enabled", "3", "feature/3", false, ""},
	} {
		t.Run(fmt.Sprintf("%s parked %v", c.fixture, c.park), func(t *testing.T) {
			p, m, _ := f1Fixture(t, c.fixture)
			f1Install(p)
			if c.park {
				p.Mach("park", c.ticket, "Waiting for the identity service.", "--by", "Dana Smith").OK()
			}
			before := f1KeptOf(t, p, c.ticket, c.branch)

			var pulled struct {
				StartNow []struct {
					TicketID string `json:"ticket_id"`
				} `json:"start_now"`
				Run    []string `json:"run"`
				Parked []struct {
					TicketID string `json:"ticket_id"`
					By       string `json:"by"`
				} `json:"parked"`
				FreshRounds map[string][]string `json:"fresh_rounds"`
			}
			p.Mach("pull").OK().Into(&pulled)
			var started struct {
				Enabled bool   `json:"enabled"`
				Factory string `json:"factory"`
			}
			p.Mach("factory", "start").OK().Into(&started)
			if !started.Enabled || started.Factory != "supervised" {
				t.Fatalf("factory start: %+v", started)
			}
			var pass struct {
				State string `json:"state"`
				Held  []struct {
					TicketID string `json:"ticket_id"`
				} `json:"held"`
				Started []struct {
					TicketID string `json:"ticket_id"`
				} `json:"started"`
			}
			p.Mach("factory", "tick").OK().Into(&pass)
			if pass.State != "supervised" {
				t.Fatalf("the pass: %+v", pass)
			}
			passed := map[string]bool{}
			for _, h := range pass.Held {
				passed[h.TicketID] = true
			}
			for _, s := range pass.Started {
				passed[s.TicketID] = true
			}
			pulledIt := slices.Contains(pulled.Run, c.ticket) || slices.Contains(pulled.FreshRounds["reset"], c.ticket)
			for _, s := range pulled.StartNow {
				pulledIt = pulledIt || s.TicketID == c.ticket
			}
			after := f1KeptOf(t, p, c.ticket, c.branch)

			if !c.park {
				// The control: the same start carries the ticket on (stopped: fresh rounds; in the line: claimed by the pass).
				if !pulledIt || c.fixture == "stopped" && after == before || c.fixture == "factory-enabled" && !passed[c.ticket] {
					t.Fatalf("the control: pulled %v, passed %v, changed %v; the parked case would prove nothing", pulledIt, passed[c.ticket], after != before)
				}
				return
			}
			if pulledIt || passed[c.ticket] {
				t.Errorf("the parked %s was started: pull %+v, pass %+v", c.ticket, pulled, pass)
			}
			if len(pulled.Parked) != 1 || pulled.Parked[0].TicketID != c.ticket || pulled.Parked[0].By != "Dana Smith" {
				t.Errorf("pull's parked: %+v", pulled.Parked)
			}
			if after != before {
				t.Errorf("the parked ticket changed:\nbefore %+v\nafter  %+v", before, after)
			}
			if c.fixture == "factory-enabled" && (len(m.launched) != 2 || len(passed) != 2) {
				t.Errorf("the other two tickets were not taken up: launched %v, pass %+v", m.launched, pass)
			}

			// /mach <ticket>: a person names it.
			var named f1Step
			p.Mach("next", c.ticket, "--by-person").OK().Into(&named)
			if len(named.Warnings) == 0 || !strings.HasPrefix(named.Warnings[0], "Ticket "+c.ticket+" was parked (") ||
				!strings.HasSuffix(named.Warnings[0], "You named it, so MACH unparked it and carries it on from where it stopped.") {
				t.Errorf("warnings: %q", named.Warnings)
			}
			if named.Stop || named.Action != c.then {
				t.Errorf("after unparking: %+v", named)
			}
			if cell := cellOf(t, p, c.ticket); cell.IsParked() {
				t.Error("still parked")
			}
			if tip := strings.TrimSpace(p.Git("rev-parse", c.branch)); tip != before.tip {
				t.Error("unparking moved the branch")
			}
		})
	}
}
