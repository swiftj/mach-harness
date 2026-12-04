package belt

import (
	"fmt"
	"strings"
	"time"

	"mach/internal/adr"
	"mach/internal/factory/models"
	"mach/internal/fault"
	"mach/internal/store"
	"mach/internal/work"
)

// Digest is three lines for the top of a ticket's next step: where it is, what a person must decide, time and cost, and
// the flags that are advice only (decision records or rules that changed after it was planned, its lanes).
type Digest struct {
	Where          string   `json:"where"`
	NeedsPerson    string   `json:"needs_person"`
	TimeAndCost    string   `json:"time_and_cost"`
	ElapsedSeconds *float64 `json:"elapsed_seconds"`
	WaitingSeconds *float64 `json:"waiting_seconds"`
	CostUSD        *float64 `json:"cost_usd"`
	Time           []string `json:"time,omitzero"`
	ADRs           string   `json:"adrs,omitzero"`
	RulesChanged   []string `json:"rules_changed,omitzero"`
	Lanes          string   `json:"lanes,omitzero"`
	Faults         string   `json:"faults,omitzero"`
}

// timedStages are the stages whose time (planning, tests, waiting) is shown.
var timedStages = []string{"planned", "building", "built"}

func (b *Belt) digest(r *run, s *Step) *Digest {
	id, stage := s.TicketID, s.StageOf()
	place := "not started yet"
	switch {
	case stage != "":
		place = "stage " + stage
	case strings.HasPrefix(s.Reason, "This ticket was abandoned"):
		place = "abandoned, and its work deleted"
	case s.NeedsOf() == "nothing":
		place = "finished"
	}
	where := fmt.Sprintf("%s: %s; next: %s. %s", id, place, s.Action, s.Reason)
	if s.Stop {
		where = fmt.Sprintf("%s: %s; stopped: %s", id, place, s.Reason)
	}
	decide := "Nothing"
	switch needs := s.NeedsOf(); {
	case s.Stop && needs != "" && needs != "nothing":
		decide = b.needsWords(r, id, needs, "")
	case s.Interactive:
		decide = "Answer the grooming interview, one question at a time."
	}
	d := &Digest{Where: where, NeedsPerson: decide}
	t, err := r.ticket(id)
	usable := err == nil
	if usable {
		d.ElapsedSeconds = elapsed(t)
	}
	cost, costText := r.recordedCost([]string{id})
	d.CostUSD = cost
	waits := ""
	if usable && d.ElapsedSeconds != nil && b.n.Waiting != nil {
		if seconds, words, ok := b.n.Waiting(t.Dir); ok && seconds > 0 {
			d.WaitingSeconds = &seconds
			waits = "; " + words + " of the time was waiting (gaps of more than 10 minutes with nothing recorded)"
		}
	}
	d.TimeAndCost = durationText(d.ElapsedSeconds) + "; cost " + costText + waits
	if !usable {
		return d
	}
	d.Time = b.timeLines(t, stage)
	d.ADRs = r.adrNote(t)
	if b.n.RulesChanged != nil {
		if cell, err := t.Cell(); err == nil && cell.TicketID == id {
			d.RulesChanged = b.n.RulesChanged(r.c, t, cell, nil)
		}
	}
	if b.n.LanesLine != nil {
		d.Lanes = b.n.LanesLine(t.Dir) // M22: one sentence about the build's lanes, only for a build that has them
	}
	return d
}

// needsWords is what a person must decide, in a person's words; for a stopped ticket MACH cannot carry on with a fix,
// the sentence that says what is missing instead, so no digest promises an option decide does not then offer.
func (b *Belt) needsWords(r *run, id, needs, unknown string) string {
	text := NeedsWords(needs, id, unknown)
	if needs == "person-to-take-over" {
		if t, err := r.ticket(id); err == nil {
			if cannot := t.CannotCarryOn(); cannot != "" {
				text = cannot
			}
		}
	}
	return text
}

// timeLines are, for a building or built ticket, where its time went (timing.py). Data for a person; never a
// recommendation, never a reason to stop.
func (b *Belt) timeLines(t *work.Ticket, stage string) []string {
	if !contains(timedStages, stage) || b.n.TimeLines == nil {
		return nil
	}
	lines, err := b.n.TimeLines(t.Dir)
	if err != nil {
		return []string{"How this ticket's time was spent could not be read (" + cutRunes(err.Error(), 120) + ")."}
	}
	return lines
}

// adrNote is the flag for decision records accepted or changed on the main branch after this ticket was planned: flagged,
// never acted on.
func (r *run) adrNote(t *work.Ticket) string {
	cell, err := t.Cell()
	if err != nil || cell.ADRs == nil {
		return ""
	}
	at := adr.Ticket{Folder: t.Dir, Isolation: cell.Isolation, Stage: string(cell.Stage), AppType: work.Val(cell.AppType),
		Acceptances: cell.ADRAcceptances, Planned: *cell.ADRs}
	flags, err := adr.Drift(r.c, r.project, r.cfg.ADR, at)
	if err != nil {
		return "Whether architecture decisions changed since this ticket was planned could not be checked (" + cutRunes(err.Error(), 120) + ")."
	}
	return adr.DriftText(flags)
}

// elapsed is the seconds from a ticket's first record to its last: the lifecycle log, else cell.json's own times. nil
// when neither has two.
func elapsed(t *work.Ticket) *float64 {
	type event struct {
		At string `json:"at"`
	}
	var moments []time.Time
	events, _, _ := store.Events[event](t.Path(work.LogFile))
	for _, e := range events {
		if at, ok := store.Time(e.At); ok {
			moments = append(moments, at)
		}
	}
	if len(moments) < 2 {
		moments = nil
		var cell struct {
			CreatedAt string `json:"created_at"`
			UpdatedAt string `json:"updated_at"`
		}
		if store.Read(t.Path("cell.json"), &cell) == nil {
			for _, s := range []string{cell.CreatedAt, cell.UpdatedAt} {
				if at, ok := store.Time(s); ok {
					moments = append(moments, at)
				}
			}
		}
	}
	if len(moments) < 2 {
		return nil
	}
	first, last := moments[0], moments[0]
	for _, m := range moments {
		if m.Before(first) {
			first = m
		}
		if m.After(last) {
			last = m
		}
	}
	seconds := max(last.Sub(first).Seconds(), 0)
	return &seconds
}

func durationText(seconds *float64) string {
	if seconds == nil {
		return "time not recorded"
	}
	minutes := int(*seconds / 60)
	if minutes < 1 {
		return "under a minute recorded"
	}
	hours, minutes := minutes/60, minutes%60
	days, hours := hours/24, hours%24
	var parts []string
	if days > 0 {
		parts = append(parts, fmt.Sprintf("%d d", days))
	}
	if hours > 0 {
		parts = append(parts, fmt.Sprintf("%d h", hours))
	}
	if minutes > 0 {
		parts = append(parts, fmt.Sprintf("%d min", minutes))
	}
	return strings.Join(parts, " ") + " recorded"
}

// recordedCost is the cost exactly as recorded for these tickets: the supervised executions in the intake ledger that
// report one. Work a person drove has none. Never estimated.
func (r *run) recordedCost(tickets []string) (*float64, string) {
	total, counted, without := 0.0, 0, 0
	for _, x := range r.intake().Executions {
		if !contains(tickets, x.TicketID) {
			continue
		}
		if x.Cost != nil {
			total, counted = total+*x.Cost, counted+1
		} else {
			without++
		}
	}
	if counted == 0 {
		return nil, "not recorded"
	}
	text := fmt.Sprintf("$%.2f recorded over %d execution%s", total, counted, plural(counted))
	if without > 0 {
		text += fmt.Sprintf(" (%d more with no cost recorded)", without)
	}
	return &total, text
}

// faultOffer is the one line next, status and the doctor add while unreported internal errors exist: never inside a
// supervised execution, never when report.enabled is false.
func (b *Belt) faultOffer(r *run) string {
	if r.supervised() || !r.cfg.Report.Enabled {
		return ""
	}
	if found := fault.Unreported(r.project, b.n.Version); len(found) > 0 {
		return fault.Offer(len(found), Skill("run")+" report")
	}
	return ""
}

// StatusDigest is the digest at the top of the status: every open ticket at once.
type StatusDigest struct {
	Where          string   `json:"where"`
	NeedsPerson    string   `json:"needs_person"`
	TimeAndCost    string   `json:"time_and_cost"`
	ElapsedSeconds *float64 `json:"elapsed_seconds"`
	CostUSD        *float64 `json:"cost_usd"`
	Parked         []string `json:"parked,omitzero"`
	LanesWaiting   []string `json:"lanes_waiting,omitzero"`
	ADRBaseline    string   `json:"adr_baseline,omitzero"`
	ADRs           string   `json:"adrs,omitzero"`
	RulesChanged   string   `json:"rules_changed,omitzero"`
	Faults         string   `json:"faults,omitzero"`
	Models         string   `json:"models,omitzero"`
}

func (b *Belt) statusDigest(r *run, rows []Row) *StatusDigest {
	var ready, worked, waiting, parked int
	var decide, parkedWords, lanesWait, flagged, older, ids []string
	for _, row := range rows {
		ids = append(ids, row.TicketID)
		needs := deref(row.Needs, "")
		switch {
		case row.Claim != nil:
			worked++
		case row.Action != "stop":
			ready++
		}
		if row.Action == "stop" && needs != "" && needs != "nothing" && needs != "parked" {
			waiting++
			decide = append(decide, row.TicketID+": "+b.needsWords(r, row.TicketID, needs, needs))
		}
		if needs == "parked" {
			parked++
			w := row.ParkedWords
			if w == "" {
				w = "parked by a person."
			}
			parkedWords = append(parkedWords, row.TicketID+": "+w)
		}
		if row.LanesWaiting != "" {
			lanesWait = append(lanesWait, row.TicketID+": "+row.LanesWaiting)
		}
		if row.ADRs != "" {
			flagged = append(flagged, row.TicketID)
		}
		if len(row.RulesChanged) > 0 {
			older = append(older, row.TicketID)
		}
	}
	where := fmt.Sprintf("%d ticket%s: %d ready to run, %d waiting on a person", len(rows), plural(len(rows)), ready, waiting)
	if worked > 0 {
		where += fmt.Sprintf(", %d with a worker on it now", worked)
	}
	if parked > 0 {
		where += fmt.Sprintf(", %d parked", parked)
	}
	needs := strings.Join(decide, "; ")
	if needs == "" {
		needs = "Nothing"
	}
	cost, costText := r.recordedCost(ids)
	d := &StatusDigest{Where: where, NeedsPerson: needs, TimeAndCost: "time per ticket: see its next step; cost " + costText, CostUSD: cost,
		Parked: parkedWords, LanesWaiting: lanesWait}
	if coverage, err := adr.CoverageAt(r.c, r.project, r.cfg.ADR, ""); err == nil && len(coverage.Missing) > 0 {
		d.ADRBaseline = fmt.Sprintf("No ticket is planned until the required topics have accepted ADRs on the main branch; missing: %s. Draft them with %s adr baseline.",
			strings.Join(coverage.Missing, ", "), Skill("run"))
	}
	if len(flagged) > 0 {
		d.ADRs = fmt.Sprintf("Architecture decisions changed after %s %s planned: they go on as planned; see each ticket's note.", strings.Join(flagged, ", "), was(len(flagged)))
	}
	if len(older) > 0 {
		d.RulesChanged = fmt.Sprintf("Principles, policy packs or shipped rules changed after %s %s answered: they go on as answered; see each ticket's lines.",
			strings.Join(older, ", "), was(len(older)))
	}
	d.Faults = b.faultOffer(r)
	d.Models = models.Summary(r.project, r.cfg, r.now()) // a tier on another model on this machine, and why: said every time, never silent
	return d
}
