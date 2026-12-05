package review

import (
	"context"
	"encoding/json/jsontext"
	"fmt"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	issuerules "mach/internal/issues/rules"
	"mach/internal/refusal"
	"mach/internal/store"
	"mach/internal/work"
)

// A person's exception to a vetoing security blocker (M12): on their explicit word, for exactly the commit reviewed,
// with their reason. The round is recounted: a seat whose every blocker is an excepted vetoing blocker counts as
// approving (its vote file is never rewritten). Accepted only when the recount passes with no vetoing blocker left
// without one; otherwise nothing is written. An exception is not a person's approval.

const reasonLimit = 2000

func (r *round) today() string { return r.now().Format(time.DateOnly) }

// currentExceptions is the exception in force for each finding: the latest recorded for it.
func currentExceptions(d *Decision) map[string]*Exception {
	out := map[string]*Exception{}
	for i := range d.Exceptions {
		out[d.Exceptions[i].Ref()] = &d.Exceptions[i]
	}
	return out
}

// expired: an exception with an expiry holds through that day (UTC) and no longer; one that cannot be read is not
// trusted to be in the future. One without an expiry never expires; it is still bound to the commit reviewed.
func expired(e *Exception, today string) bool {
	if e.Expires == nil || *e.Expires == "" {
		return false
	}
	day, err := time.Parse(time.DateOnly, *e.Expires)
	if err != nil {
		return true
	}
	return day.Format(time.DateOnly) < today
}

func expiredExceptions(d *Decision, today string) []*Exception {
	var out []*Exception
	current := currentExceptions(d)
	refs := make([]string, 0, len(current))
	for ref := range current {
		refs = append(refs, ref)
	}
	sort.Strings(refs)
	for _, ref := range refs {
		if expired(current[ref], today) {
			out = append(out, current[ref])
		}
	}
	return out
}

// ExceptionOffer is whether a person's exception can be recorded now, and for which findings: "new" for a round the
// veto rejected, "renew" for an approval whose exception expired.
type ExceptionOffer struct {
	Mode     string              `json:"mode"`
	Label    string              `json:"round"`
	Vetoing  []string            `json:"vetoing"`
	Open     []string            `json:"open"`
	BySeat   map[string]SeatRefs `json:"blockers_by_seat,omitzero"`
	Decision *Decision           `json:"-"`
	votes    []castVote
}

// ExceptionState says whether Except would accept an exception on this ticket now, and for which findings; a refusal
// says why not. It only reads. The run station's walkthrough offers an exception exactly where this says it may.
func (s *Station) ExceptionState(ctx context.Context, t *work.Ticket) (*ExceptionOffer, error) {
	r, err := load(t)
	if err != nil {
		return nil, err
	}
	return s.exceptionState(ctx, r)
}

func (s *Station) exceptionState(ctx context.Context, r *round) (*ExceptionOffer, error) {
	lbl := label(r.folder)
	var d Decision
	if found, _ := store.ReadOr(filepath.Join(r.folder, "decision.json"), &d); !found {
		return nil, refusal.Newf("not-decided", "Round %s has not been decided yet. An exception is recorded only after the tally, for a round the security veto rejected.", lbl)
	}
	if r.packet != nil && r.packet.Tuning {
		return nil, refusal.New("tuning", "This is a factory-tuning ticket: its panel decides unanimously and no person signs it off, so a security blocker on it is never "+
			"excepted. The builder fixes it in a new round.")
	}
	var top Decision
	_, _ = store.ReadOr(r.t.Path("review", "decision.json"), &top)
	sender := val(d.RejectedBy)
	if sender == "" {
		sender = val(top.RejectedBy)
	}
	if sender != "" || top.Outcome != d.Outcome || top.Head != d.Head {
		why := ""
		if sender != "" {
			why = ": the " + sender + " sent the build back"
		}
		return nil, refusal.Newf("not-latest", "Round %s's panel decision is not the latest decision on this ticket%s. There is no security veto standing to except.", lbl, why)
	}
	stage, head := r.cell.Stage, r.head(ctx)
	votes := r.votes()
	switch {
	case d.Outcome == "REJECTED" || d.Outcome == "ESCALATE":
		vetoing := d.Vetoing
		if vetoing == nil { // a round decided before the tally recorded it: the same rule, with today's setting
			vetoing = vetoingRefs(lbl, votes, r.securityVetoOn())
		}
		if len(vetoing) == 0 {
			return nil, refusal.Newf("count-failed", "Round %s was rejected by ordinary blockers (%d approvals of the %d needed), not by a security veto. "+
				"An ordinary blocker is outvoted or fixed, never excepted. The build station answers the findings.", lbl, d.Approvals, d.ApprovalsNeeded)
		}
		bySeat := d.BlockersBySeat
		if bySeat == nil {
			bySeat = blockersBySeat(votes, lbl, vetoing)
		}
		if best := recount(&d, bySeat, vetoing); !best.Passes {
			return nil, refusal.Newf("count-failed", "Round %s would still fail with every vetoing blocker excepted: %s. An exception clears a "+
				"security veto and the reject votes that rest on it alone, never an ordinary blocker. The build station answers the findings.", lbl, stillBlockingText(best))
		}
		build, _ := r.t.Build()
		number := d.Round
		if number == 0 {
			number = 1
		}
		allowed := []work.Stage{work.Built}
		if d.Outcome == "ESCALATE" {
			allowed = []work.Stage{work.Blocked, work.Built}
		}
		if build.Loop >= number || !slices.Contains(allowed, stage) {
			return nil, refusal.Newf("revision-started", "A revision has started since round %s was rejected (the ticket is at '%s'): the builder is answering the findings. "+
				"An exception is recorded before a revision starts, never after.", lbl, stage)
		}
		if head != d.Head {
			return nil, refusal.Newf("code-changed", "The branch is no longer the commit the panel reviewed (%s). An exception is bound to that commit.", cut(d.Head, 12))
		}
		done := currentExceptions(&d)
		open := []string{}
		for _, ref := range vetoing {
			if done[ref] == nil {
				open = append(open, ref)
			}
		}
		return &ExceptionOffer{Mode: "new", Label: lbl, Vetoing: vetoing, Open: open, BySeat: bySeat, Decision: &d, votes: votes}, nil
	case (d.Outcome == "APPROVED" || d.Outcome == "AWAITING_HUMAN") && len(d.Exceptions) > 0:
		revalidated := ""
		if r.cell.Revalidated != nil {
			revalidated = r.cell.Revalidated.Head
		}
		held := head == d.Head || (revalidated != "" && head == revalidated)
		if !held && s.n.ChangeRecordHolds != nil {
			var record jsontext.Value
			if r.cell.ChangeRecord != nil {
				record, _ = store.Marshal(r.cell.ChangeRecord) // the need reads the record as written
			}
			held = s.n.ChangeRecordHolds(ctx, r.work, record, head, []string{d.Head, revalidated})
		}
		if !slices.Contains([]work.Stage{work.Approved, work.AwaitingHuman}, stage) || !held {
			return nil, refusal.Newf("code-changed", "The branch is no longer the commit the panel reviewed (%s). An exception is bound to that commit.", cut(d.Head, 12))
		}
		lapsed := expiredExceptions(&d, r.today())
		if len(lapsed) == 0 {
			return nil, refusal.Newf("in-force", "Every exception on round %s is still in force. A finding gets a new exception only once its last one has expired.", lbl)
		}
		var open, all []string
		for _, e := range lapsed {
			open = append(open, e.Ref())
		}
		for ref := range currentExceptions(&d) {
			all = append(all, ref)
		}
		sort.Strings(all)
		return &ExceptionOffer{Mode: "renew", Label: lbl, Vetoing: all, Open: open, Decision: &d, votes: votes}, nil
	}
	return nil, refusal.Newf("not-vetoed", "Round %s was not rejected by a security veto (its outcome is %s). Only a vetoing security blocker is ever excepted.", lbl, d.Outcome)
}

// ExceptArgs is a person's exception: the findings (<round>/<seat>/<n>), who, why, and an optional last day.
type ExceptArgs struct {
	Findings []string
	By       string
	Reason   string
	Expires  string // YYYY-MM-DD, or ""
}

// Excepted is the answer of except.
type Excepted struct {
	Status          string   `json:"status"` // "RECORDED"
	TicketID        string   `json:"ticket_id"`
	Round           string   `json:"round"`
	Excepted        []string `json:"excepted"`
	By              string   `json:"by"`
	Expires         *string  `json:"expires"`
	Renewal         bool     `json:"renewal"`
	Outcome         string   `json:"outcome"`
	Stage           string   `json:"stage"`
	Remaining       []string `json:"remaining"`
	ApprovalsBefore *int     `json:"approvals_before_exception"`
	ApprovalsAfter  *int     `json:"approvals_after_exception"`
	RejectsCleared  []string `json:"rejects_cleared"`
	Next            string   `json:"next"`
}

func (e *Excepted) Words() string { return e.Next }

// owners is review.security_exception_by: who may grant one. Empty: any person. A guard against accident, not forgery.
func (r *round) owners() ([]string, error) {
	var out []string
	for _, name := range r.cfg.Review.SecurityExceptionBy {
		if strings.TrimSpace(name) == "" {
			return nil, refusal.New("owners-unreadable", "review.security_exception_by in .factory/config.json must be a list of names (or an empty list for any person). "+
				"Fix the setting; no exception is recorded until it can be read.")
		}
		out = append(out, words(name))
	}
	return out, nil
}

// Except records a person's exception to one or more vetoing security blockers of the round just decided. Only on
// their explicit word; refused inside a supervised execution. It never edits a vote or a finding.
func (s *Station) Except(ctx context.Context, t *work.Ticket, a ExceptArgs) (*Excepted, error) {
	if t.Env.Supervised() {
		return nil, refusal.New("unattended", "Inside a supervised Factory execution nobody is here to decide: an exception to a security blocker is a person's act, "+
			"on their explicit word in conversation.")
	}
	r, err := load(t)
	if err != nil {
		return nil, err
	}
	state, err := s.exceptionState(ctx, r)
	if err != nil {
		return nil, err
	}
	d, lbl := state.Decision, state.Label
	name := words(a.By)
	if len([]rune(name)) < 2 {
		return nil, refusal.New("by-missing", "--by must name the person who decided.")
	}
	owners, err := r.owners()
	if err != nil {
		return nil, err
	}
	if len(owners) > 0 && !slices.ContainsFunc(owners, func(o string) bool { return strings.EqualFold(o, name) }) {
		return nil, refusal.Newf("not-an-owner", "Only the people review.security_exception_by names may grant a security exception in this project, and '%s' is not one of them.", name)
	}
	reason := words(a.Reason)
	if len([]rune(reason)) < 10 {
		return nil, refusal.New("reason-missing", "--reason must say, in the person's own words, why this finding is accepted for this commit.")
	}
	reason = issuerules.Redact(reason)
	if len([]rune(reason)) > reasonLimit {
		reason = strings.TrimRight(cut(reason, reasonLimit-1), " ") + "…"
	}
	var expires *string
	if e := strings.TrimSpace(a.Expires); e != "" {
		day, err := time.Parse(time.DateOnly, e)
		if err != nil {
			return nil, refusal.Newf("expires-unreadable", "--expires must be a date written YYYY-MM-DD; '%s' is not one.", a.Expires)
		}
		if day.Format(time.DateOnly) < r.today() {
			return nil, refusal.Newf("expires-past", "--expires %s is in the past. Give today's date or a later one, or leave it out.", day.Format(time.DateOnly))
		}
		expires = str(day.Format(time.DateOnly))
	}
	panelSeats := []string{}
	if r.packet != nil {
		panelSeats = r.packet.Seats()
	}
	type chosen struct {
		ref, seat string
		index     int
		finding   Finding
	}
	var picked []chosen
	current := currentExceptions(d)
	seen := map[string]bool{}
	for _, given := range a.Findings {
		if seen[given] {
			continue
		}
		seen[given] = true
		m := findingRef.FindStringSubmatch(strings.TrimSpace(given))
		if m == nil {
			return nil, refusal.Newf("ref-unreadable", "'%s' is not a finding reference. Write it <round>/<seat>/<n>, such as %s/security/1: the round, the seat, and the "+
				"finding's place in that seat's findings.", given, lbl)
		}
		seat, index := m[2], atoi(m[3])
		ref := fmt.Sprintf("%s/%s/%d", m[1], seat, index)
		if m[1] != lbl {
			return nil, refusal.Newf("wrong-round", "%s names round %s; only round %s, the one just decided, can be excepted.", ref, m[1], lbl)
		}
		if !slices.Contains(panelSeats, seat) {
			sorted := append([]string{}, panelSeats...)
			sort.Strings(sorted)
			return nil, refusal.Newf("not-a-seat", "%s: '%s' is not a seat on this round's panel. Seats: %s.", ref, seat, strings.Join(sorted, ", "))
		}
		var findings []Finding
		if v := voteOf(state.votes, seat); v != nil {
			findings = v.Findings
		}
		if index < 1 || index > len(findings) {
			return nil, refusal.Newf("no-such-finding", "%s: the %s seat has no finding %d in round %s (it recorded %d).", ref, seat, index, lbl, len(findings))
		}
		f := findings[index-1]
		if !f.Blocker() {
			return nil, refusal.Newf("not-a-blocker", "%s is a note, not a blocker: it never held the round back, so there is nothing to except.", ref)
		}
		if !slices.Contains(state.Vetoing, ref) {
			return nil, refusal.Newf("not-vetoing", "%s is an ordinary blocker, not a security veto: an ordinary blocker is outvoted or fixed, never excepted.", ref)
		}
		if state.Mode == "new" && current[ref] != nil {
			return nil, refusal.Newf("already-recorded", "An exception for %s is already recorded on round %s.", ref, lbl)
		}
		if state.Mode == "renew" && !slices.Contains(state.Open, ref) {
			return nil, refusal.Newf("in-force", "The exception for %s is still in force; a finding gets a new exception only once its last one has expired.", ref)
		}
		picked = append(picked, chosen{ref, seat, index, f})
	}
	var after *Recount
	if state.Mode == "new" {
		// All or nothing: the round must pass on the recount with these and the exceptions already recorded.
		excepted := []string{}
		for ref := range current {
			excepted = append(excepted, ref)
		}
		var names []string
		for _, c := range picked {
			excepted = append(excepted, c.ref)
			names = append(names, c.ref)
		}
		rc := recount(d, state.BySeat, excepted)
		if !rc.Passes {
			return nil, refusal.Newf("still-rejected", "With %s excepted, round %s would still be rejected: %s. Nothing was recorded. Name every vetoing blocker the person "+
				"accepts in one call; an ordinary blocker is never excepted, so a seat that also has one still rejects.", strings.Join(names, ", "), lbl, stillBlockingText(rc))
		}
		after = &rc
	}
	stamp := r.stamp()
	for _, c := range picked {
		f := c.finding
		vetoedAs := "security-seat"
		if f.Vetoes() {
			vetoedAs = "security-class"
		}
		entry := Exception{Round: lbl, Seat: c.seat, Index: c.index, Title: f.Title, Rule: f.Rule, File: f.File, Line: f.Line, Class: nonEmpty(f.Class),
			Impact: nonEmpty(f.Impact), VetoedAs: vetoedAs, Head: d.Head, By: name, Reason: reason, Expires: expires, RecordedAt: stamp, RecordedBy: recordedBy}
		if state.Mode == "renew" {
			for i := len(d.Exceptions) - 1; i >= 0; i-- {
				if d.Exceptions[i].Ref() == c.ref {
					n := i
					entry.Renews = &n
					break
				}
			}
		}
		d.Exceptions = append(d.Exceptions, entry)
	}
	now := currentExceptions(d)
	remaining := []string{}
	for _, ref := range state.Vetoing {
		if now[ref] == nil {
			remaining = append(remaining, ref)
		}
	}
	before := d.Outcome
	beforeStage := r.cell.Stage
	if state.Mode == "new" && len(remaining) == 0 && after != nil {
		approvalsBefore, approvalsAfter := d.Approvals, after.Approvals
		d.OutcomeBeforeException, d.ApprovalsBeforeException, d.ApprovalsAfterException = &before, &approvalsBefore, &approvalsAfter
		d.RejectsClearedByException = after.Cleared
		d.Outcome = "APPROVED"
		if d.HumanApprovalRequired {
			d.Outcome = "AWAITING_HUMAN"
		}
	}
	outcome := d.Outcome
	if err := r.writeDecision(r.folder, d); err != nil {
		return nil, err
	}
	if outcome != before {
		if err := r.stageTo(stageOf[outcome], outcome); err != nil {
			return nil, err
		}
	}
	number := d.Round
	log := t.Log()
	log.Record(work.Entered, "review", map[string]any{"stage": beforeStage, "round": number})
	var items []any
	for _, c := range picked {
		items = append(items, map[string]any{"seat": c.seat, "index": c.index, "impact": nonEmpty(c.finding.Impact)})
	}
	log.Record("review.exception_recorded", "review", map[string]any{"round": number, "findings": items, "expires_given": expires != nil,
		"renewal": state.Mode == "renew", "outcome": outcome})
	exitOutcome := "exception-recorded"
	if outcome != before {
		exitOutcome = "excepted"
	}
	log.Exit("review", map[string]any{"outcome": exitOutcome, "stage": r.cell.Stage, "round": number})
	if outcome == "AWAITING_HUMAN" && before != outcome {
		log.Record(work.Entered, "human-approval", map[string]any{"stage": "awaiting-human", "round": number})
	}
	holds := "It holds only while the branch is commit " + cut(d.Head, 12)
	if expires != nil {
		holds += " and until the end of " + *expires + " (UTC)."
	} else {
		holds += "."
	}
	var next string
	switch {
	case len(remaining) > 0:
		next = fmt.Sprintf("Recorded. The round still stands rejected: %s also vetoed it. Record an exception for each of them only if the person "+
			"accepts them too; otherwise the build station answers the findings: build revise %s --findings %s", strings.Join(remaining, ", "), t.ID, val(d.Findings))
	case state.Mode == "renew":
		next = "Recorded again. " + holds + " The ticket goes on to its next step."
	case outcome == "AWAITING_HUMAN":
		why := strings.Join(d.HumanApprovalReasons, " and ")
		if why == "" {
			why = "the project requires it"
		}
		next = "The security veto is excepted, so the count decides: the panel approved, and a person must still approve before merge because " + why +
			". An exception is not that approval: record it with mach review approve-human. " + holds
	default:
		next = fmt.Sprintf("The security veto is excepted, so the count decides: approved. The branch %s may be merged. %s", work.Val(r.cell.Branch), holds)
	}
	if before == "ESCALATE" && len(remaining) == 0 {
		next += " The round no longer stands escalated: if the ticket was labelled 'blocked-requires-sme', take that label off."
	}
	out := &Excepted{Status: "RECORDED", TicketID: t.ID, Round: lbl, By: name, Expires: expires, Renewal: state.Mode == "renew", Outcome: outcome,
		Stage: string(r.cell.Stage), Remaining: remaining, RejectsCleared: []string{}, Next: next}
	for _, c := range picked {
		out.Excepted = append(out.Excepted, c.ref)
	}
	if after != nil {
		out.ApprovalsBefore, out.ApprovalsAfter, out.RejectsCleared = d.ApprovalsBeforeException, &after.Approvals, after.Cleared
		if d.ApprovalsBeforeException == nil {
			out.ApprovalsBefore = nil
		}
	}
	return out, nil
}
