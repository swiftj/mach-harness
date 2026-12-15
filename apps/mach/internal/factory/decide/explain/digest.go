package explain

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"mach/internal/adr"
	"mach/internal/config"
	"mach/internal/factory/decide/loose"
	"mach/internal/factory/decide/timing"
	"mach/internal/num"
	"mach/internal/store"
	"mach/internal/work"
)

// NeedsText is what a person must decide, by the next step's needs. <ticket> stands for the ticket's ID.
var NeedsText = map[string]string{
	"answers":        "Answer the spec's open questions in the grooming interview.",
	"policy-owner":   "A policy's owner accepts the flagged concern, or the spec changes so the policy is met.",
	"human-approval": "Approve the change, or not, after reading the review findings.",
	"merge":          "Merge the approved branch; the project's settings keep merging for a person.",
	"person-to-take-over": "It failed a round and has no rounds left. Carry it on with a fix: the builder gets one more round, with the findings " +
		"and your words.",
	"repository-hardening": "Harden the repository first: its readiness tier is Bronze.",
	"person":               "Dispatch this ticket on its own.",
	"worker-in-cell":       "Another worker is on this ticket's step, so the Factory left it alone. Name the ticket (/mach <ticket>) and MACH takes it over at once.",
	"taken-over":           "A person took this ticket over, so this worker's part stopped. Name the ticket (/mach <ticket>) to take it back.",
	"landed-elsewhere": "Another copy of this slice landed on main first. Name the ticket (/mach <ticket>, or merge <ticket>) and MACH lands what this " +
		"copy still changes.",
	"dispatch":       "Dispatch this slice (product dispatch), or let the Factory do it on an enabled machine.",
	"product-answer": "A person answers the contract engineer's question here, or has MACH post it on the slice's issue for the product manager.",
	"adr-decision": "Decide about an architecture decision the plan cannot follow: record an exception, or supersede the ADR and plan " +
		"again.",
	"adr-acceptance": "Accept the architecture decision this High-risk ticket proposes, or not: the build waits for it.",
	"adr-fix":        "Fix an architecture decision record the factory cannot read, by pull request.",
	"adr-baseline": "Write down the project's basic technical decisions as accepted ADRs (adr baseline drafts them); no ticket is planned " +
		"until then.",
	"security-exception-expired": "A person's exception to a security blocker has expired: record a new one, or let the builder fix the finding.",
	"main-conflict": "The builder could not resolve the conflict with the main branch without changing what the spec asks: plan it again, " +
		"or let the builder try again.",
	"merge-retry":       "Tests outside this ticket's files failed twice at the merge, and no round was used. Try the merge again.",
	"changes-requested": "People asked for changes on the pull request. Send it back to the builder with their review, or merge it anyway.",
	"large-slice": "The plan is past this project's size for one review. Build it as planned, or split the slice so each part makes a pull " +
		"request a person can review.",
	"interrupted": "Its agent kept ending on errors that were not about the work (the API or the network), and MACH had started the step " +
		"again three times. Carry on: the same step starts again from where the records are.",
	"parked": "Nothing: a person parked it. Name it (/mach <ticket>) or unpark it (/mach unpark <ticket>) when it should carry on.",
	"dependency": "Nothing: its build starts by itself once the slice it depends on is merged. A person can build it now anyway, or park " +
		"it (/mach decide <ticket>).",
}

// NeedsWords is what a person must decide, in NeedsText's words; for a stopped ticket MACH cannot carry on with a fix,
// the sentence that says what is missing instead, so no digest promises an option decide does not then offer.
func NeedsWords(t *work.Ticket, needs string) string {
	text, ok := NeedsText[needs]
	if !ok {
		text = fmt.Sprintf("A person is needed (%s).", needs)
	}
	if needs == "person-to-take-over" {
		if cannot := t.CannotCarryOn(); cannot != "" {
			text = cannot
		}
	}
	return strings.ReplaceAll(text, "<ticket>", t.ID)
}

// Elapsed is the seconds from the ticket's first record to its last: its lifecycle log, else cell.json's own times.
// nil when neither has two.
func Elapsed(t *work.Ticket) *float64 {
	moments := timing.Moments(t.Dir)
	if len(moments) < 2 {
		cell := loose.Read(t.Path("cell.json"))
		moments = nil
		for _, k := range []string{"created_at", "updated_at"} {
			if m, ok := store.Time(cell.S(k)); ok {
				moments = append(moments, m)
			}
		}
	}
	if len(moments) < 2 {
		return nil
	}
	lo, hi := moments[0], moments[0]
	for _, m := range moments {
		if m.Before(lo) {
			lo = m
		}
		if m.After(hi) {
			hi = m
		}
	}
	s := math.Max(hi.Sub(lo).Seconds(), 0)
	return &s
}

// DurationText is an elapsed time on a digest's line: "2 h 5 min recorded".
func DurationText(seconds *float64) string {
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

// Cost is the cost recorded for some tickets.
type Cost struct {
	USD  *float64
	Text string
}

// RecordedCost is the cost exactly as recorded for these tickets: the supervised executions in the intake ledger that
// report one. Work a person drove has none. Never estimated, never derived from tokens.
func RecordedCost(project string, tickets []string) Cost {
	ledger := loose.Read(store.In(project).Factory() + "/intake/ledger.json")
	total, counted, without := 0.0, 0, 0
	for _, record := range ledger.Obj("supervisor").Obj("executions").Members() {
		mine := false
		for _, t := range tickets {
			mine = mine || record.S("ticket_id") == t
		}
		if !mine {
			continue
		}
		if cost, ok := record.Num("cost_usd"); ok && cost >= 0 {
			total, counted = total+cost, counted+1
		} else {
			without++
		}
	}
	if counted == 0 {
		return Cost{Text: "not recorded"}
	}
	text := fmt.Sprintf("$%.2f recorded over %d %s", total, counted, Plural(counted, "execution", "executions"))
	if without > 0 {
		text += fmt.Sprintf(" (%d more with no cost recorded)", without)
	}
	rounded := num.Round(total, 6)
	return Cost{USD: &rounded, Text: text}
}

// Digest is three lines for the top of a ticket's status: where it is, what a person must decide, time and cost.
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

// DigestInput is what a digest needs besides the ticket's records.
type DigestInput struct {
	Project string
	Step    Step
	Config  *config.Config
	Now     time.Time
	// RulesChanged is the intent station's lines on product principles, policy packs and shipped rules that changed
	// after this ticket's spec answered them (0.38.1 cell.py rules_changed); nil leaves the lines out.
	RulesChanged func(ticket string) []string
}

// TimedStages are the stages a ticket's time lines are shown for.
var TimedStages = []string{"planned", "building", "built"}

// TimeLines is a planned, building or built ticket's time lines; none for another stage.
func TimeLines(ticketDir, stage string) []string {
	if !slices.Contains(TimedStages, stage) {
		return nil
	}
	return timing.Of(ticketDir).Lines
}

// DigestOf is the three lines for the top of a ticket's status.
func DigestOf(ctx context.Context, in DigestInput) *Digest {
	s := in.Step
	id := s.TicketID
	place := "not started yet"
	switch {
	case s.Stage != nil:
		place = "stage " + *s.Stage
	case strings.HasPrefix(s.Reason, "This ticket was abandoned"):
		place = "abandoned, and its work deleted"
	case s.NeedsIs("nothing"):
		place = "finished"
	}
	where := id + ": " + place + "; "
	if s.Stop {
		where += "stopped: " + s.Reason
	} else {
		where += "next: " + s.Action + ". " + s.Reason
	}
	d := &Digest{Where: where, NeedsPerson: "Nothing"}
	t, err := work.At(in.Project, id, work.Env{Now: func() time.Time { return in.Now }})
	usable := err == nil
	if s.Stop && s.Needs != nil && *s.Needs != "nothing" {
		if usable {
			d.NeedsPerson = NeedsWords(t, *s.Needs)
		} else {
			d.NeedsPerson = strings.ReplaceAll(orWords(NeedsText[*s.Needs], "A person is needed ("+*s.Needs+")."), "<ticket>", id)
		}
	} else if s.Interactive {
		d.NeedsPerson = "Answer the grooming interview, one question at a time."
	}
	if usable {
		d.ElapsedSeconds = Elapsed(t)
	}
	cost := RecordedCost(in.Project, []string{id})
	d.CostUSD = cost.USD
	waits := ""
	if usable && d.ElapsedSeconds != nil {
		if w := timing.Waiting(t.Dir); w.Waiting != nil && *w.Waiting > 0 {
			d.WaitingSeconds = w.Waiting
			waits = "; " + timing.Span(w.Waiting) + " of the time was waiting (gaps of more than 10 minutes with nothing recorded)"
		}
	}
	d.TimeAndCost = DurationText(d.ElapsedSeconds) + "; cost " + cost.Text + waits
	if !usable {
		return d
	}
	d.Time = TimeLines(t.Dir, s.StageText())
	cell := loose.Read(t.Path("cell.json"))
	if cell.IsObj("adrs") && in.Config != nil {
		isolation, _ := cell.Str("isolation")
		flags, err := adr.Drift(ctx, in.Project, in.Config.ADR, adr.Ticket{Folder: t.Dir, Isolation: isolation, Stage: cell.S("stage"),
			AppType: cell.S("app_type"), Acceptances: Acceptances(cell), Planned: Planned(cell)})
		if err != nil {
			d.ADRs = fmt.Sprintf("Whether architecture decisions changed since this ticket was planned could not be checked (%s).", kindOf(err))
		} else {
			d.ADRs = adr.DriftText(flags)
		}
	}
	if in.RulesChanged != nil && cell.S("ticket_id") == id {
		d.RulesChanged = in.RulesChanged(id)
	}
	d.Lanes = LanesLine(t.Dir)
	return d
}
