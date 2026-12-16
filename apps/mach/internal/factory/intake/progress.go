package intake

import (
	"encoding/json/v2"
	"fmt"
	"slices"
	"strings"

	"mach/internal/cli"
	"mach/internal/factory/intake/specs"
	"mach/internal/issues"
	"mach/internal/issues/rules"
	"mach/internal/store"
	"mach/internal/work"
)

// `mach progress`: where every slice of every epic stands, on this machine and on the others'. It is the plan
// (`product plan`) and what the sources offer (`product status`), read the same way and joined: this Factory's ledger
// and tickets say what is here; a slice's issue on GitHub says who else has claimed it, the last status comment that
// account wrote and when it last showed activity; the ready folders in Git say what is ready where no issue is used.
// It names slices, tickets, accounts, stages and times only: nothing of a spec, a why, a diff or evidence. Reads only:
// no ledger, lock, cache or issue is written.

// SliceProgress is where one slice stands.
type SliceProgress struct {
	SliceID  string  `json:"slice_id"` // "" for an epic's issue this Factory has not read
	Title    *string `json:"title"`
	Issue    *int    `json:"issue"`
	Revision int     `json:"revision,omitzero"`
	TicketID *string `json:"ticket_id"`
	// State is not_started, ready, in_progress, waiting_for_person, blocked, shipped or proposed (0.53.0: shared by
	// product to refine, not marked ready, and never built until it is).
	State string `json:"state"`
	// RefinedBy is who is refining a proposal: the GitHub accounts its issue is assigned to; empty when none is.
	RefinedBy []string `json:"refined_by,omitzero"`
	// Who has it: "this machine", "@login" (the account whose claim holds the slice's issue) or "another machine"; ""
	// when nobody has.
	Who  string `json:"who"`
	Here bool   `json:"here"`
	// Stage in plain words; TicketStage is the ticket's own stage where the ticket is on this machine.
	Stage        string   `json:"stage"`
	TicketStage  string   `json:"ticket_stage,omitzero"`
	LastActivity string   `json:"last_activity"`
	Stale        bool     `json:"stale"`
	QuietDays    int      `json:"quiet_days,omitzero"`
	WaitingFor   string   `json:"waiting_for,omitzero"`
	WaitsOn      []string `json:"waits_on"`
	HoldsUp      []string `json:"holds_up"`
	// AlsoHeldBy is the account whose claim holds the slice's issue while this machine has a ticket for it too.
	AlsoHeldBy string `json:"also_held_by,omitzero"`
	Note       string `json:"note,omitzero"`
}

// EpicProgress is one epic's slices, in the product manager's order where it is known.
type EpicProgress struct {
	EpicID *string `json:"epic_id"`
	Title  *string `json:"title"`
	Issue  *int    `json:"issue"`
	// Counts are its slices by state; a proposal counts under "proposed" only.
	Counts map[string]int `json:"counts"`
	// Proposed is how many of its slices are proposals; they are listed after the others.
	Proposed int             `json:"proposed"`
	Slices   []SliceProgress `json:"slices"`
}

// TicketProgress is a ticket on this machine that belongs to no slice.
type TicketProgress struct {
	TicketID     string `json:"ticket_id"`
	Title        string `json:"title"`
	State        string `json:"state"`
	Stage        string `json:"stage"`
	TicketStage  string `json:"ticket_stage,omitzero"`
	LastActivity string `json:"last_activity"`
	Stale        bool   `json:"stale"`
	WaitingFor   string `json:"waiting_for,omitzero"`
}

// Holding is a slice others wait for that is not moving.
type Holding struct {
	SliceID string   `json:"slice_id"`
	State   string   `json:"state"`
	HoldsUp []string `json:"holds_up"`
	Words   string   `json:"words"`
}

// Progress is `mach progress`.
type Progress struct {
	// Store is where the slices are kept: github (issues), git (ready folders), both or none.
	Store             string           `json:"store"`
	Repository        *string          `json:"repository"`
	GitHubRead        bool             `json:"github_read"`
	AsOf              string           `json:"as_of"`
	StaleAfterDays    int              `json:"stale_after_days"`
	Epics             []EpicProgress   `json:"epics"`
	Tickets           []TicketProgress `json:"tickets"`
	HoldingUp         []Holding        `json:"holding_up"`
	WaitingForAPerson []string         `json:"waiting_for_a_person"`
	Stale             []string         `json:"stale"`
	// Proposed is how many proposals there are across the epics: what is coming. None is ever waiting, stale or
	// holding anything up.
	Proposed int      `json:"proposed"`
	Notes    []string `json:"notes"`
}

// stageWords is a ticket's stage as a person says it.
var stageWords = map[string]string{
	"interview": "writing the spec", "spec-open": "writing the spec", "spec-ready": "planning", "planned": "planned, the build is next",
	"building": "building", "built": "verifying", "verified": "in review", "awaiting-human": "awaiting approval", "approved": "approved, the merge is next",
	"pr-open": "pull request open", "merged": "merged", "blocked": "blocked",
}

// momentWords is the last status comment a holder wrote on a slice's issue, as a stage and a state.
var momentWords = map[string][2]string{
	"building": {"building", "in_progress"},
	"question": {"question for the product manager", "waiting_for_person"},
	"blocked":  {"blocked", "blocked"},
	"changed":  {"the slice changed while it was being built", "waiting_for_person"},
	"shipped":  {"merged", "shipped"},
}

var stateWords = map[string]string{"not_started": "not started", "ready": "ready", "in_progress": "in progress", "waiting_for_person": "waiting for a person",
	"blocked": "blocked", "shipped": "shipped", "proposed": "proposed"}

var stateOrder = []string{"in_progress", "waiting_for_person", "blocked", "ready", "not_started", "shipped"}

func progressCommand(n *Needs) *cli.Command {
	return &cli.Command{Name: "progress", Summary: "where every slice of every epic stands, here and on other machines: who has it, its stage, " +
		"its last activity, what waits for a person or looks stale; reads only",
		Run: func(c *cli.Call) (any, error) {
			l, err := New(c, n)
			if err != nil {
				return nil, err
			}
			return l.Progress()
		}}
}

// zOf is a record's time as intake holds times, "" when it is none.
func zOf(stamp string) string {
	if t, ok := store.Time(stamp); ok {
		return zstamp(t)
	}
	return ""
}

type progressItem struct {
	SliceProgress
	epic  EpicRef
	order []int // the epic's slices in the product manager's order, where the issue's check gave it
}

// Progress is where every slice of every epic stands, and this machine's other tickets. Reads only.
func (l *Line) Progress() (*Progress, error) {
	led := l.Read()
	found := l.Discover(led, true)
	plan, err := l.PlanFor(led, false, nil)
	if err != nil {
		return nil, err
	}
	inGit := specs.MergedInGit(l.Ctx, l.Project, l.Integration().Ref)
	fresh := map[string]*row{}
	byIssue := map[int]string{}
	for _, r := range found.rows {
		fresh[r.SliceID] = r
		if r.Issue != nil {
			byIssue[*r.Issue] = r.SliceID
		}
	}
	for id, e := range led.Slices {
		if e.Issue != nil {
			byIssue[*e.Issue] = id
		}
	}
	for _, pr := range found.proposed {
		if _, known := byIssue[int(pr.Number)]; !known && pr.SliceID != "" {
			byIssue[int(pr.Number)] = pr.SliceID
		}
	}
	p := &Progress{Repository: found.githubRepository, GitHubRead: found.githubRead, AsOf: l.now(), StaleAfterDays: l.cfgStale, Epics: []EpicProgress{},
		Tickets: []TicketProgress{}, HoldingUp: []Holding{}, WaitingForAPerson: []string{}, Stale: []string{}, Notes: []string{}}
	github, git := found.githubRead, false
	var items []*progressItem
	tickets := map[string]bool{}

	for _, r := range plan.Slices {
		e := led.Slices[r.SliceID]
		github, git = github || e.Source == "github", git || e.Source != "github"
		it := &progressItem{SliceProgress: SliceProgress{SliceID: r.SliceID, Title: r.Title, Issue: r.Issue, Revision: r.Revision, TicketID: r.TicketID,
			WaitsOn: []string{}, HoldsUp: []string{}}, epic: r.Epic}
		if t := e.Ticket(); t != "" {
			tickets[t] = true
		}
		checked := led.Checked[fmt.Sprint(deref(e.Issue))]
		if f := fresh[r.SliceID]; f != nil && f.checked != nil {
			checked = f.checked
		}
		if f := fresh[r.SliceID]; f != nil && epicMoved(it.epic, f.Epic) {
			it.epic = f.Epic // moved to another epic since it was taken in: shown where it is now
		}
		it.order = epicOrder(checked)
		for _, d := range r.DependsOn {
			if !d.Integrated {
				it.WaitsOn = append(it.WaitsOn, orDefault(deref(d.SliceID), d.Name))
			}
		}
		switch {
		case r.State == "completed":
			it.State, it.Here, it.Stage, it.WaitsOn = "shipped", !r.Elsewhere, "merged", []string{}
		case r.State == "active":
			l.ownProgress(&it.SliceProgress, e, r)
			own := l.claimToken(e.SliceID, false)
			other, _ := rules.ClaimHolder(checkedClaims(checked, e.SliceID), e.SliceID, e.Revision, true, func(string) (bool, error) { return true, nil },
				l.staleBefore(), l.branchActiveAt(deref(e.Issue)), own)
			if other != nil && other.Token != own {
				it.AlsoHeldBy = "@" + other.Login
			}
		default:
			held := e.HeldBy
			if f := fresh[r.SliceID]; f != nil {
				held = f.HeldBy // what the issue says now, not what the last intake recorded
			}
			if e.DispatchedAt != nil {
				held = nil
			}
			switch {
			case held != nil:
				l.heldProgress(&it.SliceProgress, held, checked)
			case r.NeedsPerson:
				it.State, it.WaitingFor = "waiting_for_person", "a decision"
				it.Note = firstReason(r.Reasons)
			case r.State == "ready":
				it.State = "ready"
			default:
				it.State = "blocked"
				if len(it.WaitsOn) == 0 {
					it.Note = firstReason(r.Reasons)
				}
			}
		}
		items = append(items, it)
	}

	for _, r := range found.rows {
		if led.Slices[r.SliceID] != nil {
			continue
		}
		github, git = github || r.Source == "github", git || r.Source != "github"
		it := &progressItem{SliceProgress: SliceProgress{SliceID: r.SliceID, Title: r.Title, Issue: r.Issue, Revision: r.Revision, WaitsOn: []string{},
			HoldsUp: []string{}}, epic: r.Epic, order: epicOrder(r.checked)}
		for _, d := range r.Depends {
			name, done := "", false
			if d.SliceID != nil {
				name, done = *d.SliceID, inGit.Slices[*d.SliceID]
			} else if d.Issue != nil {
				name, done = byIssue[*d.Issue], inGit.Issues[*d.Issue]
				if name == "" {
					name = fmt.Sprintf("#%d", *d.Issue)
				}
			}
			if row := plan.Row(name); row != nil && row.State == "completed" {
				done = true
			}
			if name != "" && !done {
				it.WaitsOn = append(it.WaitsOn, name)
			}
		}
		switch {
		case r.HeldBy != nil:
			l.heldProgress(&it.SliceProgress, r.HeldBy, r.checked)
		case len(it.WaitsOn) > 0:
			it.State = "blocked"
		default:
			it.State = "ready"
		}
		items = append(items, it)
	}

	// The epic's other slices, by the order its issue gives: merged where a spec for that issue is on the integration
	// branch, otherwise not started (not marked ready, or marked ready and not accepted). Proposals first, each as what
	// it is: proposed, with who is refining it.
	shown, notAccepted := map[int]bool{}, map[int]bool{}
	for _, it := range items {
		if it.Issue != nil {
			shown[*it.Issue] = true
		}
	}
	items = append(items, l.proposalItems(found.proposed, items, shown, inGit)...)
	if found.githubRead && found.proposed == nil {
		p.Notes = append(p.Notes, fmt.Sprintf("The slices product has shared as proposals could not be read (%s); they are not shown this time.",
			orDefault(found.proposedFailed, "other")))
	}
	for _, na := range found.NotAccepted {
		if na.Issue != nil {
			notAccepted[*na.Issue] = true
		}
	}
	for _, it := range slices.Clone(items) {
		for _, n := range it.order {
			if shown[n] {
				continue
			}
			shown[n] = true
			extra := &progressItem{SliceProgress: SliceProgress{Issue: ptr(n), State: "not_started", Note: "Not marked ready yet.", WaitsOn: []string{},
				HoldsUp: []string{}}, epic: it.epic, order: it.order}
			switch {
			case inGit.Issues[n]:
				extra.State, extra.Stage, extra.Note = "shipped", "merged", "Its spec is on the integration branch."
			case notAccepted[n]:
				extra.Note = "Marked ready and not accepted; /mach product says why."
			}
			items = append(items, extra)
		}
	}

	// What holds up what.
	byID := map[string]*progressItem{}
	for _, it := range items {
		if it.SliceID != "" {
			byID[it.SliceID] = it
		}
	}
	for _, it := range items {
		for _, name := range it.WaitsOn {
			if dep := byID[name]; dep != nil && dep.State != "shipped" && it.SliceID != "" {
				dep.HoldsUp = append(dep.HoldsUp, it.SliceID)
			}
		}
	}

	// By epic, in the order the epics were first seen by slice number; within an epic, proposals after the rest.
	slices.SortStableFunc(items, func(a, b *progressItem) int {
		if pa, pb := a.State == "proposed", b.State == "proposed"; pa != pb {
			if pa {
				return 1
			}
			return -1
		}
		ia, ib := place(a), place(b)
		if ia != ib {
			return ia - ib
		}
		return naturalCompare(a.SliceID, b.SliceID)
	})
	index := map[string]int{}
	for _, it := range items {
		key := deref(it.epic.EpicID)
		at, ok := index[key]
		if !ok {
			at = len(p.Epics)
			index[key] = at
			p.Epics = append(p.Epics, EpicProgress{EpicID: it.epic.EpicID, Title: it.epic.Title, Issue: it.epic.Issue, Counts: map[string]int{}, Slices: []SliceProgress{}})
		}
		ep := &p.Epics[at]
		ep.Counts[it.State]++
		ep.Slices = append(ep.Slices, it.SliceProgress)
		if it.State == "proposed" {
			ep.Proposed++
			p.Proposed++
			continue // never waiting, stale or holding anything up: nobody is building it
		}
		name := orDefault(it.SliceID, fmt.Sprintf("#%d", deref(it.Issue)))
		if it.State == "waiting_for_person" {
			p.WaitingForAPerson = append(p.WaitingForAPerson, name)
		}
		if it.Stale {
			p.Stale = append(p.Stale, name)
		}
		if len(it.HoldsUp) > 0 && (it.Stale || it.State == "waiting_for_person" || it.State == "blocked" || it.State == "not_started") {
			p.HoldingUp = append(p.HoldingUp, Holding{SliceID: it.SliceID, State: it.State, HoldsUp: it.HoldsUp, Words: holdingWords(&it.SliceProgress)})
		}
	}
	slices.SortStableFunc(p.Epics, func(a, b EpicProgress) int {
		if (a.EpicID == nil) != (b.EpicID == nil) {
			if a.EpicID == nil {
				return 1 // slices with no epic last
			}
			return -1
		}
		return naturalCompare(deref(a.EpicID), deref(b.EpicID))
	})

	p.Tickets = l.otherTickets(tickets)
	switch {
	case github && git:
		p.Store = "both"
	case github:
		p.Store = "github"
	case git:
		p.Store = "git"
	default:
		p.Store = "none"
	}
	p.Notes = append(p.Notes, found.Notes...)
	p.Notes = append(p.Notes, found.Refused...)
	if n := len(found.NotAccepted); n > 0 {
		p.Notes = append(p.Notes, fmt.Sprintf("%d slice(s) marked ready are not accepted and are not built; /mach product says why.", n))
	}
	if p.Store == "git" {
		p.Notes = append(p.Notes, "This project keeps its slices as ready folders in Git, with no issues, so work on another machine shows here only once it is merged.")
	}
	if p.Store == "none" && len(p.Tickets) == 0 {
		p.Notes = append(p.Notes, "No slice is marked ready and no ticket is open on this machine.")
	}
	p.Notes = slices.Compact(p.Notes)
	return p, nil
}

// proposalItems are the proposals (0.53.0) not already shown, each under its epic: proposed, with who is refining it,
// or shipped where its spec is already on the integration branch (a slice written before Product Studio, shared since).
// Nothing of a proposal is waiting, stale or holding anything up. An epic no other slice names is read once, for its
// ID, title and order.
func (l *Line) proposalItems(proposed []issues.ProposedSlice, items []*progressItem, shown map[int]bool, inGit specs.InGit) []*progressItem {
	epics := map[int]*progressItem{}
	for _, it := range items {
		if it.epic.Issue != nil && epics[*it.epic.Issue] == nil {
			epics[*it.epic.Issue] = it
		}
	}
	read := map[int]*progressItem{}
	epicFor := func(n int) (EpicRef, []int) {
		if it := epics[n]; it != nil {
			return it.epic, it.order
		}
		if it, ok := read[n]; ok {
			if it == nil {
				return EpicRef{Issue: ptr(n)}, nil
			}
			return it.epic, it.order
		}
		read[n] = nil
		t, err := l.tracker("github")
		if err != nil {
			return EpicRef{Issue: ptr(n)}, nil
		}
		check := t.EpicCheck(int64(n), "", "")
		if check.Epic == nil || check.Epic.Problem != "" {
			return EpicRef{Issue: ptr(n)}, nil
		}
		it := &progressItem{epic: EpicRef{EpicID: check.Epic.EpicID, Issue: ptr(n), Title: check.Epic.Title}}
		for _, o := range check.Epic.Order {
			it.order = append(it.order, int(o))
		}
		read[n] = it
		return it.epic, it.order
	}
	var out []*progressItem
	for _, pr := range proposed {
		n := int(pr.Number)
		if shown[n] {
			continue
		}
		shown[n] = true
		it := &progressItem{SliceProgress: SliceProgress{SliceID: pr.SliceID, Title: ptr(pr.Title), Issue: ptr(n), State: "proposed",
			RefinedBy: pr.Assignees, WaitsOn: []string{}, HoldsUp: []string{}}}
		if pr.Epic != 0 {
			it.epic, it.order = epicFor(int(pr.Epic))
		}
		if inGit.Issues[n] || pr.SliceID != "" && inGit.Slices[pr.SliceID] {
			it.State, it.Stage, it.Note, it.RefinedBy = "shipped", "merged", "Its spec is on the integration branch.", nil
		}
		out = append(out, it)
	}
	return out
}

// place is where a slice comes in its epic: by the product manager's order where its issue is in it, then the rest.
func place(it *progressItem) int {
	if it.Issue != nil {
		if i := slices.Index(it.order, *it.Issue); i >= 0 {
			return i
		}
	}
	return 1 << 20
}

func epicOrder(checked *Checked) []int {
	if checked == nil {
		return nil
	}
	var epic struct {
		Order []int `json:"order"`
	}
	_ = json.Unmarshal(checked.Epic, &epic)
	return epic.Order
}

func firstReason(reasons []string) string {
	for _, r := range reasons {
		if !strings.Contains(r, "waiting for a free place") {
			return work.Cut(r, 300)
		}
	}
	return ""
}

// ownProgress is a slice whose ticket is on this machine.
func (l *Line) ownProgress(s *SliceProgress, e *Entry, r *Row) {
	w := l.Work(e.Ticket(), "", e.EarlierRuns, false)
	s.Here, s.Who = true, "this machine"
	s.TicketStage = deref(r.Stage)
	s.Stage = orDefault(stageWords[s.TicketStage], s.TicketStage)
	s.LastActivity = max(zOf(w.CellUpdatedAt), l.movedAt(e, w), zOf(deref(e.DispatchedAt)))
	switch {
	case r.Parked != nil:
		s.State, s.WaitingFor = "waiting_for_person", "parked"
	case s.TicketStage == "blocked":
		s.State, s.WaitingFor = "blocked", r.WaitingFor
	case r.NeedsPerson:
		s.State, s.WaitingFor = "waiting_for_person", orDefault(r.WaitingFor, "a decision")
	default:
		s.State = "in_progress"
	}
	l.judgeStale(&s.Stale, &s.QuietDays, s.LastActivity)
}

// heldProgress is a slice another Factory holds, as far as its issue says: the account whose claim holds it, the last
// status comment that account wrote since, and its last activity (the claim, a status comment, a sign of life, or a
// commit on the slice's branch as last fetched).
func (l *Line) heldProgress(s *SliceProgress, held *Holder, checked *Checked) {
	s.State, s.Who, s.Stage = "in_progress", "another machine", "claimed"
	if held.Login != nil {
		s.Who = "@" + *held.Login
	}
	if checked == nil || checked.Building {
		s.Stage = "building"
	}
	last := max(deref(held.ActiveAt), l.branchActiveAt(deref(held.Issue)))
	if checked != nil && held.Login != nil {
		for _, m := range checked.Moments {
			if m.Login != *held.Login || m.At < deref(held.Since) {
				continue // another account's comment says nothing of the holder's work
			}
			if words, ok := momentWords[m.Moment]; ok {
				s.Stage, s.State = words[0], words[1]
				last = max(last, m.At)
			}
		}
	}
	if s.State == "waiting_for_person" {
		s.WaitingFor = s.Stage
	}
	s.LastActivity = last
	if s.State != "shipped" {
		l.judgeStale(&s.Stale, &s.QuietDays, last)
	}
}

// judgeStale flags work whose last activity is older than intake.claim_stale_days, the rule a claim goes stale by.
func (l *Line) judgeStale(stale *bool, days *int, last string) {
	if last == "" || last >= l.staleBefore() {
		return
	}
	*stale = true
	if t, ok := store.Time(last); ok {
		*days = int(l.Now().Sub(t).Hours() / 24)
	}
}

func holdingWords(s *SliceProgress) string {
	said := fmt.Sprintf("%s holds up %s: it is %s", s.SliceID, strings.Join(s.HoldsUp, ", "), stateWords[s.State])
	if s.Who != "" {
		said += ", with " + s.Who
	}
	if s.WaitingFor != "" {
		said += " (" + s.WaitingFor + ")"
	}
	if s.Stale {
		said += fmt.Sprintf(", no activity for %d days", s.QuietDays)
	}
	return said + "."
}

// otherTickets are this machine's open tickets that belong to no slice of the ledger.
func (l *Line) otherTickets(known map[string]bool) []TicketProgress {
	ids := LineTickets(l.Project)
	if l.n.OpenTickets != nil && l.call != nil {
		ids = l.n.OpenTickets(l.call)
	}
	out := []TicketProgress{}
	for _, id := range ids {
		if known[id] {
			continue
		}
		t := TicketProgress{TicketID: id, State: "not_started", Stage: "not started"}
		if c := l.readCell(id); c != nil {
			stage := string(c.Stage)
			if stage == "merged" || stage == "closed" || stage == "abandoned" {
				continue
			}
			t.Title, t.TicketStage, t.Stage, t.State = rules.Bounded(c.Title, rules.TitleLimit, true), stage, orDefault(stageWords[stage], stage), "in_progress"
			t.LastActivity = zOf(c.UpdatedAt)
			step := l.n.nextStep(l.Ctx, l.Project, id, true)
			switch {
			case c.IsParked():
				t.State, t.WaitingFor = "waiting_for_person", "parked"
			case stage == "blocked":
				t.State, t.WaitingFor = "blocked", step.Needs
			case step.Stop && step.Needs != "" && step.Needs != "nothing" && step.Needs != "dependency":
				t.State, t.WaitingFor = "waiting_for_person", step.Needs
			}
			var days int
			l.judgeStale(&t.Stale, &days, t.LastActivity)
		}
		out = append(out, t)
	}
	return out
}

func clock(at string) string {
	if at == "" {
		return "no activity recorded"
	}
	return "last activity " + rules.ClaimTime(at)
}

// Words is the progress as a person reads it.
func (p *Progress) Words() string {
	from := map[string]string{"github": "the slices' issues on GitHub", "git": "the ready folders in Git", "both": "the slices' issues on GitHub and the ready folders in Git",
		"none": "this machine's tickets"}[p.Store]
	if p.Repository != nil && p.Store != "git" && p.Store != "none" {
		from += " (" + *p.Repository + ")"
	}
	if p.Store != "none" {
		from += " and this machine's tickets"
	}
	lines := []string{fmt.Sprintf("Progress across %d epic(s), from %s, at %s.", len(p.Epics), from, rules.ClaimTime(p.AsOf))}
	for _, e := range p.Epics {
		head := "Slices with no epic"
		if e.EpicID != nil {
			head = *e.EpicID
			if e.Title != nil {
				head += " " + *e.Title
			}
			if e.Issue != nil {
				head += fmt.Sprintf(" (#%d)", *e.Issue)
			}
		}
		var counts []string
		if e.Proposed == len(e.Slices) {
			counts = append(counts, "nothing marked ready yet")
		}
		for _, state := range stateOrder {
			if n := e.Counts[state]; n > 0 {
				counts = append(counts, fmt.Sprintf("%d %s", n, stateWords[state]))
			}
		}
		lines = append(lines, "", head+": "+strings.Join(counts, ", "))
		for _, s := range e.Slices {
			name := s.SliceID
			if s.Issue != nil {
				name += fmt.Sprintf(" #%d", *s.Issue)
			}
			if s.Title != nil { // an issue's title often starts with the slice's ID, said already
				name += " " + strings.TrimSpace(strings.TrimPrefix(*s.Title, s.SliceID+":"))
			}
			parts := []string{stateWords[s.State]}
			if s.Who != "" {
				who := s.Who
				if s.TicketID != nil && s.Here {
					who += ", ticket " + *s.TicketID
				}
				parts = append(parts, who)
			}
			if len(s.RefinedBy) > 0 {
				parts = append(parts, "refined by @"+strings.Join(s.RefinedBy, ", @"))
			}
			if s.State == "in_progress" || s.State == "waiting_for_person" || s.State == "blocked" {
				if s.Stage != "" {
					parts = append(parts, s.Stage)
				}
				if s.Who != "" {
					parts = append(parts, clock(s.LastActivity))
				}
			}
			if s.WaitingFor != "" && s.WaitingFor != s.Stage {
				parts = append(parts, "waits for "+s.WaitingFor)
			}
			if s.Stale {
				parts = append(parts, fmt.Sprintf("STALE, no activity for %d days", s.QuietDays))
			}
			line := "  " + strings.TrimSpace(name) + ": " + strings.Join(parts, ", ")
			if s.AlsoHeldBy != "" {
				line += "; its issue is now claimed by " + s.AlsoHeldBy
			}
			if len(s.WaitsOn) > 0 {
				line += "; waits on " + strings.Join(s.WaitsOn, ", ")
			}
			if len(s.HoldsUp) > 0 {
				line += "; holds up " + strings.Join(s.HoldsUp, ", ")
			}
			if s.Note != "" {
				line += ". " + s.Note
			}
			lines = append(lines, line)
		}
		if e.Proposed > 0 {
			lines = append(lines, fmt.Sprintf("  %d proposed: shared by product to refine, and built only once product marks %s ready.", e.Proposed,
				map[bool]string{true: "it", false: "them"}[e.Proposed == 1]))
		}
	}
	if len(p.Tickets) > 0 {
		lines = append(lines, "", "Tickets on this machine that belong to no slice")
		for _, t := range p.Tickets {
			line := "  " + strings.TrimSpace(t.TicketID+" "+t.Title) + ": " + stateWords[t.State]
			if t.State != "not_started" {
				line += ", " + t.Stage + ", " + clock(t.LastActivity)
			}
			if t.WaitingFor != "" {
				line += ", waits for " + t.WaitingFor
			}
			if t.Stale {
				line += ", STALE"
			}
			lines = append(lines, line)
		}
	}
	if len(p.HoldingUp) > 0 {
		lines = append(lines, "", "Holding other slices up")
		for _, h := range p.HoldingUp {
			lines = append(lines, "  "+h.Words)
		}
	}
	if len(p.Notes) > 0 {
		lines = append(lines, "")
		lines = append(lines, p.Notes...)
	}
	return strings.Join(lines, "\n")
}
