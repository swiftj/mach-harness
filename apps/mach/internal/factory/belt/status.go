package belt

import (
	"os"
	"path/filepath"
	"slices"
	"strings"

	"mach/internal/cli"
	"mach/internal/station/observe"
	"mach/internal/store"
	"mach/internal/team"
	"mach/internal/work"
)

// Row is one ticket in the status.
type Row struct {
	TicketID     string      `json:"ticket_id"`
	Stage        *string     `json:"stage"`
	Action       string      `json:"action"`
	Needs        *string     `json:"needs"`
	Reason       string      `json:"reason"`
	Parked       *ParkedRow  `json:"parked,omitzero"`
	ParkedWords  string      `json:"parked_words,omitzero"`
	Claim        *OtherClaim `json:"claim,omitzero"`
	ADRs         string      `json:"adrs,omitzero"`
	RulesChanged []string    `json:"rules_changed,omitzero"`
	Time         []string    `json:"time,omitzero"`
	LanesWaiting string      `json:"lanes_waiting,omitzero"`
}

// ParkedRow is who parked a ticket, when and why, and where it stood.
type ParkedRow struct {
	By    string  `json:"by"`
	At    string  `json:"at"`
	Why   string  `json:"why"`
	Via   string  `json:"via"`
	Stage *string `json:"stage"`
	Needs *string `json:"needs"`
}

// Status is the next step for every open ticket, and who is working on one now.
type Status struct {
	Digest             *StatusDigest   `json:"digest"`
	Audit              work.AuditState `json:"audit"`
	ObserveDue         bool            `json:"observe_due"`
	ControlBands       *string         `json:"control_bands"`
	RunsHere           *RunsHere       `json:"runs_here,omitzero"`
	FactoryTuningReady []string        `json:"factory_tuning_ready"`
	ScopedTo           *string         `json:"scoped_to"`
	Tickets            []Row           `json:"tickets"`
	ReadyToRun         []string        `json:"ready_to_run"`
	BeingWorkedOn      []string        `json:"being_worked_on"`
	WaitingOnAPerson   []string        `json:"waiting_on_a_person"`
	Parked             []string        `json:"parked"`
	// Unpushed is the merged tickets main holds on this computer and origin does not (merge.method "local" with a
	// remote): said once, never a stop.
	Unpushed *team.Unpushed `json:"unpushed,omitzero"`
}

// RunsHere is 0.37.0's word that no Factory execution can start on this machine, so the work runs in the conversation.
type RunsHere struct {
	Why       string   `json:"why"`
	Since     string   `json:"since"`
	GivenBack []string `json:"given_back"`
	InWords   string   `json:"in_words"`
}

func (s *Status) Words() string {
	lines := []string{s.Digest.Where, "A person must decide: " + s.Digest.NeedsPerson}
	for _, row := range s.Tickets {
		lines = append(lines, "  "+row.TicketID+": "+row.Reason)
	}
	if s.Unpushed != nil {
		lines = append(lines, s.Unpushed.InWords)
	}
	return strings.Join(lines, "\n")
}

// openTickets is every ticket with a ticket folder, and every local ticket not closed, in order.
func (r *run) openTickets() []string {
	var ids []string
	entries, _ := os.ReadDir(store.In(r.project).Tickets())
	for _, e := range entries {
		if e.IsDir() && isFile(filepath.Join(store.In(r.project).Tickets(), e.Name(), "cell.json")) && work.CheckID(e.Name()) == nil {
			ids = append(ids, e.Name())
		}
	}
	matches, _ := filepath.Glob(filepath.Join(store.In(r.project).Factory(), "tickets", "*.md"))
	slices.Sort(matches)
	for _, m := range matches {
		id := strings.TrimSuffix(filepath.Base(m), ".md")
		if slices.Contains(ids, id) || work.CheckID(id) != nil {
			continue
		}
		if front, ok := localFront(r.project, id); ok {
			if state, found := frontValue(front, "state"); found && strings.Fields(state + " ")[0] == "closed" {
				continue
			}
		}
		ids = append(ids, id)
	}
	return ids
}

// OpenTickets is every open ticket on this machine, as the status lists them: for intake's `mach progress`. Reads only.
func (b *Belt) OpenTickets(c *cli.Call) []string {
	r, err := b.open(c)
	if err != nil {
		return nil
	}
	return r.openTickets()
}

// Status is the next step for every open ticket (inside a supervised execution, its own ticket only), who is working on
// one now, the audit's state, and whether an observe pass is due. For work a person drove here, the slices' issues are
// brought level first.
func (b *Belt) Status(c *cli.Call, headless bool) (*Status, error) {
	r, err := b.open(c)
	if err != nil {
		return nil, err
	}
	scope, err := r.scope()
	if err != nil {
		return nil, err
	}
	if scope == "" && b.n.SyncStatus != nil && !r.supervised() {
		b.n.SyncStatus(c)
	}
	ids := r.openTickets()
	if scope != "" {
		ids = slices.DeleteFunc(ids, func(id string) bool { return id != scope }) // a supervised execution sees only its own ticket
	}
	limit := work.ClaimMinutes(r.cfg)
	cache := map[string]any{} // the packs, the shipped rules and the principles, read once for every ticket
	rows := []Row{}
	for _, id := range ids {
		info, err := b.next(r, id, headless, false)
		if err != nil {
			return nil, err
		}
		row := Row{TicketID: id, Stage: info.Stage, Action: info.Action, Needs: info.Needs, Reason: info.Reason}
		t, _ := r.ticket(id)
		if info.NeedsOf() == "parked" && info.Parked != nil {
			// 0.37.0: parked by a person, with who, when and why. Its working copy is not looked at.
			p := info.Parked
			row.Parked = &ParkedRow{By: p.By, At: p.At, Why: p.Why, Via: p.Via, Stage: p.Stage, Needs: p.Needs}
			c := work.Cell{Parked: p}
			row.ParkedWords = c.ParkedWords()
			rows = append(rows, row)
			continue
		}
		if held := t.CurrentClaim(limit); held != nil {
			v := held.Public(limit) // someone is working on it: the step and since when, never the holder
			row.Claim = &OtherClaim{Step: v.Step, Stage: v.Stage, At: v.At, RenewedAt: v.RenewedAt, LapsesAt: v.LapsesAt}
		} else if working := LanesHeld(t, "", limit, r.now(), nil); working != nil {
			row.Claim = working // lane builders at work, whatever claim.json says
		}
		row.ADRs = r.adrNote(t) // decided after it was planned: flagged, never restarted or blocked
		if b.n.RulesChanged != nil {
			if cell, err := t.Cell(); err == nil && cell.TicketID == id {
				row.RulesChanged = b.n.RulesChanged(c, t, cell, cache)
			}
		}
		row.Time = b.timeLines(t, info.StageOf())
		if info.StageOf() == "building" && b.n.LanesWaiting != nil {
			row.LanesWaiting = b.n.LanesWaiting(t.Dir)
		}
		rows = append(rows, row)
	}
	due := observe.Due(r.project, r.cfg)
	s := &Status{Digest: b.statusDigest(r, rows), Audit: work.Audit(c, r.project, r.cfg, r.now()), ObserveDue: due.Due, ControlBands: due.Bands,
		FactoryTuningReady: []string{}, Tickets: rows, ReadyToRun: []string{}, BeingWorkedOn: []string{}, WaitingOnAPerson: []string{}, Parked: []string{}}
	if u, ok := team.ReadUnpushed(c, r.project, r.cfg); ok && u != nil && scope == "" {
		s.Unpushed = u
	}
	if scope != "" {
		s.ScopedTo = &scope
		// The observe pass and any tuning ticket it files are separate work: the supervisor, which alone dispatches, reports them.
		s.ObserveDue, s.ControlBands = false, nil
	} else {
		for _, row := range rows {
			if row.Action != "stop" && row.Claim == nil && contains(r.labels(row.TicketID), "factory-tuning") {
				s.FactoryTuningReady = append(s.FactoryTuningReady, row.TicketID)
			}
		}
		s.RunsHere = b.runsHere(r, rows)
	}
	for _, row := range rows {
		needs := deref(row.Needs, "")
		switch {
		case row.Claim != nil:
			s.BeingWorkedOn = append(s.BeingWorkedOn, row.TicketID)
		case row.Action != "stop":
			s.ReadyToRun = append(s.ReadyToRun, row.TicketID)
		}
		if row.Action == "stop" && needs != "parked" {
			s.WaitingOnAPerson = append(s.WaitingOnAPerson, row.TicketID)
		}
		if needs == "parked" {
			s.Parked = append(s.Parked, row.TicketID)
		}
	}
	return s, nil
}

// runsHere is, when no Factory execution can start on this machine, one word of it in the status, with the open tickets
// the Factory had taken and gave back: they are carried on in the conversation, and nothing is asked of the person.
func (b *Belt) runsHere(r *run, rows []Row) *RunsHere {
	if b.n.CannotStart == nil {
		return nil
	}
	record := b.n.CannotStart(r.project)
	if record == nil {
		return nil
	}
	open := map[string]bool{}
	for _, row := range rows {
		open[row.TicketID] = true
	}
	back := []string{}
	for _, id := range record.GivenBack {
		if open[id] {
			back = append(back, id)
		}
	}
	words := "The Factory cannot start an execution on this machine, so the work runs here, in this conversation."
	switch len(back) {
	case 0:
	case 1:
		words += " It gave back " + back[0] + ", which is carried on here."
	default:
		words += " It gave back " + strings.Join(back, ", ") + ", which are carried on here."
	}
	return &RunsHere{Why: record.Why, Since: record.At, GivenBack: back, InWords: words}
}

// Preflight is everything the belt asks before its first ticket, and again at its end: whether this is a MACH project,
// the audit's state, whether an observe pass is due and which tuning tickets are ready. Reads only.
type Preflight struct {
	IsMachProject      bool     `json:"is_mach_project"`
	Project            string   `json:"project"`
	AuditState         string   `json:"audit_state"`
	ObserveDue         bool     `json:"observe_due"`
	FactoryTuningReady []string `json:"factory_tuning_ready"`
}

func (b *Belt) preflight(c *cli.Call) (*Preflight, error) {
	p := &Preflight{IsMachProject: c.Project != "" && isDir(store.In(c.Project).Factory()), Project: c.Project, FactoryTuningReady: []string{}}
	if p.Project == "" {
		p.Project = c.Dir
	}
	if !p.IsMachProject {
		return p, nil
	}
	s, err := b.Status(c, true)
	if err != nil {
		return nil, err
	}
	p.AuditState = s.Audit.State
	p.ObserveDue, p.FactoryTuningReady = s.ObserveDue, s.FactoryTuningReady
	return p, nil
}

// Where is where the program and the project are, and the holder a belt run works under. The belt workflow starts with
// these and looks for nothing.
type Where struct {
	Project       string `json:"project"`
	Mach          string `json:"mach"`
	Holder        string `json:"holder"`
	IsMachProject bool   `json:"is_mach_project"`
}

func (b *Belt) where(c *cli.Call) (*Where, error) {
	program := b.n.Program
	if program == "" {
		program = "mach"
	}
	w := &Where{Project: c.Project, Mach: program, IsMachProject: c.Project != "" && isDir(store.In(c.Project).Factory())}
	if w.Project == "" {
		w.Project = c.Dir
	}
	if !w.IsMachProject {
		w.Holder = work.NewHolder()
	} else if r, err := b.open(c); err == nil {
		w.Holder = r.newHolder()
	} else {
		w.Holder = work.NewHolder()
	}
	return w, nil
}
