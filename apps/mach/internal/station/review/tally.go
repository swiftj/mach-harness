package review

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"mach/internal/refusal"
	"mach/internal/store"
	"mach/internal/work"
)

// Tallied is the answer of tally.
type Tallied struct {
	Outcome         string            `json:"outcome"`
	Round           int               `json:"round"`
	Risk            string            `json:"risk"`
	Approvals       int               `json:"approvals"`
	ApprovalsNeeded int               `json:"approvals_needed"`
	Votes           map[string]string `json:"votes"`
	Blockers        int               `json:"blockers"`
	Overruled       []string          `json:"overruled_blockers_from"`
	Findings        string            `json:"findings"`
	// The project's own seats (0.52.0): how each did, and how many advisory findings there are.
	ExtraSeats       []ExtraSeatOutcome `json:"extra_seats,omitzero"`
	AdvisoryFindings int                `json:"advisory_findings,omitzero"`
	Next             string             `json:"next"`
}

func (t *Tallied) Words() string { return t.Outcome + ". " + t.Next }

// stageOf is where each outcome leaves the ticket.
var stageOf = map[string]work.Stage{"APPROVED": work.Approved, "AWAITING_HUMAN": work.AwaitingHuman, "REJECTED": work.Built, "ESCALATE": work.Blocked,
	NotesToFix: work.Built}

// securityVetoOn is review.security_veto.
func (r *round) securityVetoOn() bool { return r.cfg.Review.SecurityVeto }

// vetoingRefs are the finding references whose blockers veto the round: a security-class blocker of high or critical
// impact, and, while review.security_veto is on, any blocker of the security seat.
func vetoingRefs(lbl string, votes []castVote, seatVeto bool) []string {
	refs := []string{}
	for _, v := range votes {
		for i, f := range v.vote.Findings {
			if f.Vetoes() || (seatVeto && v.role == "security" && f.Blocker()) {
				refs = append(refs, fmt.Sprintf("%s/%s/%d", lbl, v.role, i+1))
			}
		}
	}
	return refs
}

// blockersBySeat are each rejecting seat's blockers as finding references, split into those that vetoed and the rest.
func blockersBySeat(votes []castVote, lbl string, vetoing []string) map[string]SeatRefs {
	out := map[string]SeatRefs{}
	for _, v := range votes {
		refs := SeatRefs{Vetoing: []string{}, Other: []string{}}
		any := false
		for i, f := range v.vote.Findings {
			if !f.Blocker() {
				continue
			}
			any = true
			ref := fmt.Sprintf("%s/%s/%d", lbl, v.role, i+1)
			if slices.Contains(vetoing, ref) {
				refs.Vetoing = append(refs.Vetoing, ref)
			} else {
				refs.Other = append(refs.Other, ref)
			}
		}
		if any {
			out[v.role] = refs
		}
	}
	return out
}

// Recount is the count with some findings excepted. Votes and findings are never rewritten: a seat whose every blocker
// is an excepted vetoing blocker counts as approving.
type Recount struct {
	Approvals         int                 `json:"approvals"`
	Needed            int                 `json:"needed"`
	Cleared           []string            `json:"cleared"`
	StillBlocking     map[string][]string `json:"still_blocking"`
	UnexceptedVetoing []string            `json:"unexcepted_vetoing"`
	Passes            bool                `json:"passes"`
}

func recount(d *Decision, bySeat map[string]SeatRefs, excepted []string) Recount {
	out := Recount{Needed: d.ApprovalsNeeded, Cleared: []string{}, StillBlocking: map[string][]string{}, UnexceptedVetoing: []string{}}
	for role, refs := range bySeat {
		if len(refs.Other) == 0 && len(refs.Vetoing) > 0 && !slices.ContainsFunc(refs.Vetoing, func(ref string) bool { return !slices.Contains(excepted, ref) }) {
			out.Cleared = append(out.Cleared, role)
		}
	}
	sort.Strings(out.Cleared)
	for _, v := range d.Votes {
		if v == "APPROVE" {
			out.Approvals++
		}
	}
	out.Approvals += len(out.Cleared)
	roles := make([]string, 0, len(bySeat))
	for role := range bySeat {
		roles = append(roles, role)
	}
	sort.Strings(roles)
	for _, role := range roles {
		refs := bySeat[role]
		var left []string
		for _, ref := range refs.Vetoing {
			if !slices.Contains(excepted, ref) {
				out.UnexceptedVetoing = append(out.UnexceptedVetoing, ref)
				left = append(left, ref)
			}
		}
		if !slices.Contains(out.Cleared, role) {
			out.StillBlocking[role] = append(append([]string{}, refs.Other...), left...)
		}
	}
	// 0.38.1 listed the unexcepted vetoing refs in vote order; keep the seats' own order within each.
	out.Passes = out.Approvals >= out.Needed && len(out.UnexceptedVetoing) == 0
	return out
}

func stillBlockingText(rc Recount) string {
	parts := []string{fmt.Sprintf("%d approvals of the %d needed", rc.Approvals, rc.Needed)}
	roles := make([]string, 0, len(rc.StillBlocking))
	for role := range rc.StillBlocking {
		roles = append(roles, role)
	}
	sort.Strings(roles)
	for _, role := range roles {
		if refs := rc.StillBlocking[role]; len(refs) > 0 {
			parts = append(parts, fmt.Sprintf("the %s seat still rejects on %s", role, strings.Join(refs, ", ")))
		}
	}
	if len(rc.UnexceptedVetoing) > 0 {
		parts = append(parts, "vetoing blockers without an exception: "+strings.Join(rc.UnexceptedVetoing, ", "))
	}
	return strings.Join(parts, "; ")
}

// Tally counts the votes and decides.
func (s *Station) Tally(ctx context.Context, t *work.Ticket) (*Tallied, error) {
	r, err := load(t)
	if err != nil {
		return nil, err
	}
	if err := r.requireStarted(ctx); err != nil {
		return nil, err
	}
	var earlier Decision
	if found, _ := store.ReadOr(filepath.Join(r.folder, "decision.json"), &earlier); found {
		return nil, refusal.Newf("already-tallied", "This round was already tallied: %s. A decision is not recounted; a new round follows a new build.", earlier.Outcome)
	}
	all := r.votes()
	// Every seat that counts must vote first, a project's counting seat as MACH's own; an advisory seat that gave
	// nothing is recorded as having given no findings, and the round is tallied without it.
	var absent []string
	for _, seat := range r.packet.Panel {
		if !seat.Counting() {
			continue
		}
		if v := voteOf(all, seat.Role); v == nil {
			absent = append(absent, seat.Role)
		} else if !v.Voted() {
			absent = append(absent, seat.Role+" (it gave only plain words)")
		}
	}
	if len(absent) > 0 {
		return nil, refusal.Newf("votes-missing", "No vote yet from: %s. Every seat must submit findings before the tally.", strings.Join(absent, ", "))
	}
	votes := counting(all)
	p := r.packet
	approvals, blockers, securityBlockers := 0, 0, 0
	for _, v := range votes {
		if v.vote.Vote == "APPROVE" {
			approvals++
		}
		for _, f := range v.vote.Findings {
			if f.Blocker() {
				blockers++
			}
			if f.Vetoes() {
				securityBlockers++
			}
		}
	}
	// A blocker from the security seat is not a matter of opinion to be outvoted (unless the project switched
	// review.security_veto off); a high or critical security blocker from any seat stands the same way, whatever the
	// settings. A fix and a new round clear it, or a person's recorded exception for this commit.
	seatVeto := false
	if sec := voteOf(votes, "security"); sec != nil && r.securityVetoOn() {
		seatVeto = slices.ContainsFunc(sec.Findings, func(f Finding) bool { return f.Blocker() })
	}
	vetoed := seatVeto || securityBlockers > 0
	lbl := label(r.folder)
	// Which blockers vetoed, recorded now, so a setting changed later cannot change what this round's veto was.
	vetoing := vetoingRefs(lbl, votes, seatVeto)
	var outcome string
	switch {
	case approvals >= p.ApprovalsNeeded && !vetoed && p.HumanApprovalRequired:
		outcome = "AWAITING_HUMAN"
	case approvals >= p.ApprovalsNeeded && !vetoed:
		outcome = "APPROVED"
	case r.counted(p.Round) >= r.limit():
		outcome = "ESCALATE"
	default:
		outcome = "REJECTED"
	}
	findingsPath := filepath.Join(r.folder, "findings.md")
	byRole := map[string]string{}
	for _, v := range votes {
		byRole[v.role] = v.vote.Vote
	}
	d := &Decision{TicketID: t.ID, Round: p.Round, Risk: p.Risk, Outcome: outcome, Approvals: approvals, ApprovalsNeeded: p.ApprovalsNeeded,
		Votes: byRole, Blockers: blockers, SecurityVeto: vetoed && approvals >= p.ApprovalsNeeded, SecurityBlockers: securityBlockers, Vetoing: vetoing,
		HumanApprovalRequired: p.HumanApprovalRequired, HumanApprovalReasons: orEmpty(p.HumanApprovalReasons), Head: p.Head, Findings: str(findingsPath),
		DecidedAt: r.stamp()}
	// What a person's exception would need to decide (M12): each rejecting seat's blockers, vetoing or not.
	d.BlockersBySeat = blockersBySeat(votes, lbl, vetoing)
	exceptable := len(vetoing) > 0 && (outcome == "REJECTED" || outcome == "ESCALATE") && !p.Tuning && recount(d, d.BlockersBySeat, vetoing).Passes
	d.Exceptable = &exceptable
	d.SecurityScan = r.scanDecision(votes)
	d.ExtraSeats, d.AdvisoryFindings = extraOutcomes(p, all)
	d.ExtraSeatsSaid = p.ExtraSeatsSaid
	// The notes pass (0.54.0): an approved round holding notes at the level review.fix_notes asks for goes back to the
	// builder once; its approval is recorded (approved_as), not yet in force. The round reviewing that fix says how the
	// earlier notes were answered, and its own notes stay notes.
	notesPath := ""
	if outcome == "APPROVED" || outcome == "AWAITING_HUMAN" {
		if level, notes := r.notesPassFor(all); level != "" {
			if notesPath, err = r.beginNotesPass(d, outcome, level, "", notes, all); err != nil {
				return nil, err
			}
			outcome, d.Outcome = NotesToFix, NotesToFix
		}
	}
	if pn := p.NotesPass; pn != nil {
		e := &EarlierNotes{Round: pn.Round, Notes: len(pn.Notes), NewNotes: notesLeft(all)}
		for _, a := range pn.Answers {
			if a.Changed {
				e.Changed++
			} else {
				e.Reasoned++
			}
		}
		d.EarlierNotes = e
	}
	if err := store.WriteFile(findingsPath, []byte(r.findingsMarkdown(all, outcome, d)), 0o644); err != nil {
		return nil, err
	}
	if err := r.writeDecision(r.folder, d); err != nil {
		return nil, err
	}
	if err := r.stageTo(stageOf[outcome], outcome); err != nil {
		return nil, err
	}
	if p.NotesPass != nil {
		if _, err := t.Update(func(c *work.Cell) error {
			if c.NotesPass != nil && c.NotesPass.Label == p.NotesPass.Round {
				c.NotesPass.ReviewedIn = label(r.folder)
			}
			return nil
		}); err != nil {
			return nil, err
		}
	}
	log := t.Log()
	if d.SecurityScan != nil {
		data := map[string]any{"round": d.Round, "enabled": d.SecurityScan.Enabled, "flagged": d.SecurityScan.Flagged, "panel_raised": len(d.SecurityScan.PanelChange) > 0}
		if c := d.SecurityScan.Counts; c != nil {
			for k, v := range map[string]int{"secret_candidates": c.SecretCandidates, "real": c.Real, "not_a_secret": c.NotASecret,
				"overridden_by_builder": c.OverriddenByBuilder, "dependencies": c.Dependencies, "dependencies_added": c.DependenciesAdded,
				"acceptable": c.Acceptable, "concerns": c.Concerns, "lockfile_only": c.LockfileOnly} {
				data[k] = v
			}
		}
		log.Record("review.scan_recorded", "review", data)
	}
	votesData := map[string]any{}
	for k, v := range byRole {
		votesData[k] = v
	}
	decided := map[string]any{"round": d.Round, "decision": outcome, "approvals": approvals, "needed": p.ApprovalsNeeded,
		"votes": votesData, "blockers": blockers, "security_veto": d.SecurityVeto, "human_approval_required": d.HumanApprovalRequired}
	advisoryVotes := map[string]any{}
	for _, v := range all {
		if v.advisory {
			advisoryVotes[v.role] = v.vote.Vote
		}
	}
	if len(advisoryVotes) > 0 || d.AdvisoryFindings > 0 {
		decided["advisory_votes"], decided["advisory_findings"] = advisoryVotes, d.AdvisoryFindings
	}
	log.Record("review.decided", "review", decided)
	log.Exit("review", map[string]any{"outcome": outcome, "stage": stageOf[outcome], "round": d.Round})
	if outcome == "AWAITING_HUMAN" {
		log.Record(work.Entered, "human-approval", map[string]any{"stage": "awaiting-human", "round": d.Round})
	}
	overruled := []string{}
	if approvals >= p.ApprovalsNeeded && !vetoed {
		for _, v := range votes {
			if v.vote.Vote == "REJECT" {
				overruled = append(overruled, v.role)
			}
		}
	}
	branch := work.Val(r.cell.Branch)
	var next string
	switch outcome {
	case "APPROVED":
		next = fmt.Sprintf("Approved. The branch %s may be merged.", branch)
	case "AWAITING_HUMAN":
		why := strings.Join(p.HumanApprovalReasons, " and ")
		if why == "" {
			why = "the project requires it"
		}
		amended := ""
		if p.Amendments != nil {
			amended = ", with the spec's amendments they list,"
		}
		next = "The panel approved, but a person must approve before merge because " + why + ". Show them the findings" + amended +
			" and wait; record their decision with mach review approve-human."
	case "REJECTED":
		next = fmt.Sprintf("Post the findings on the ticket, then return it to the build station: build revise %s --findings %s", t.ID, findingsPath)
	case NotesToFix:
		next = notesNext(t, d, notesPath)
	case "ESCALATE":
		next = fmt.Sprintf("The review panel rejected round %d, and the ticket has no rounds left, so it stops here for a person. "+
			"A person carries it on with a fix: mach decide %s carry-on, with what the builder should do differently, or the "+
			"same from the Factory Floor; the builder then gets one more round on this branch. Do not send it to the build station until then. "+
			"Label the ticket 'blocked-requires-sme', set its state to blocked, and give the person the findings.", r.counted(p.Round), t.ID)
	}
	if e := d.EarlierNotes; e != nil {
		next += fmt.Sprintf(" Of the %d notes from round %s, the builder changed the code for %d and answered %d with its reason; this round left %d "+
			"new notes as notes.", e.Notes, e.Round, e.Changed, e.Reasoned, e.NewNotes)
	}
	next += extraWords(d.ExtraSeats, d.AdvisoryFindings)
	return &Tallied{Outcome: outcome, Round: d.Round, Risk: d.Risk, Approvals: approvals, ApprovalsNeeded: p.ApprovalsNeeded, Votes: byRole,
		Blockers: blockers, Overruled: overruled, Findings: findingsPath, ExtraSeats: d.ExtraSeats, AdvisoryFindings: d.AdvisoryFindings, Next: next}, nil
}

// extraOutcomes are how each of the project's own seats did, and how many advisory findings the round has (an advisory
// seat's, and any seat's plain words).
func extraOutcomes(p *Packet, all []castVote) ([]ExtraSeatOutcome, int) {
	advisory := 0
	for _, v := range all {
		for _, f := range v.vote.Findings {
			if f.Advisory {
				advisory++
			}
		}
	}
	var out []ExtraSeatOutcome
	for _, seat := range p.Panel {
		if !seat.Extra {
			continue
		}
		o := ExtraSeatOutcome{Seat: seat.Role, Skill: seat.Skill, Counts: !seat.Advisory, Advisory: seat.Advisory, Gave: "no findings"}
		if v := voteOf(all, seat.Role); v != nil {
			o.Vote, o.Findings, o.Gave = v.Vote, len(v.Findings), "findings"
			if !v.Voted() {
				o.Gave = "free text"
			}
		}
		out = append(out, o)
	}
	return out, advisory
}

// extraWords is what the outcome sentence adds for the project's own seats: how many advisory findings there are and
// that they did not change the result, and each advisory seat that gave nothing.
func extraWords(seats []ExtraSeatOutcome, advisory int) string {
	out := ""
	if advisory == 1 {
		out += " 1 advisory finding is listed in the findings with the others; it did not change the result."
	} else if advisory > 1 {
		out += fmt.Sprintf(" %d advisory findings are listed in the findings with the others; they did not change the result.", advisory)
	}
	for _, s := range seats {
		if s.Advisory && s.Gave == "no findings" {
			out += fmt.Sprintf(" The advisory %s seat gave no findings, so the round was tallied without it.", s.Seat)
		}
	}
	return out
}

// scanDecision is what the scan flagged and how each item was answered (this round, or carried from an earlier one).
// Counts, identifiers and the answering seat's reasons; never a secret's value. Nil for a packet from before the scan.
func (r *round) scanDecision(votes []castVote) *ScanDecision {
	found := r.packet.SecurityScan
	if found == nil {
		return nil
	}
	if !found.Enabled {
		return &ScanDecision{Enabled: false, Flagged: false, Note: scanOff}
	}
	given := map[string]ScanAnswer{}
	if v := voteOf(votes, found.AnsweringSeat); v != nil && v.ScanAnswers != nil {
		for _, a := range append(append([]ScanAnswer{}, v.ScanAnswers.Secrets...), v.ScanAnswers.Dependencies...) {
			given[a.ID] = a
		}
	}
	answered := func(id string, carried *Carried) (*string, *string, *int) {
		if carried != nil {
			n := carried.Round
			return str(carried.Answer), str(carried.Reason), &n
		}
		n := r.packet.Round
		if a, ok := given[id]; ok {
			return str(a.Answer), str(a.Reason), &n
		}
		return nil, nil, &n
	}
	d := &ScanDecision{Enabled: true, Flagged: found.Flagged, PanelChange: orEmpty(found.PanelChange), AnsweringSeat: found.AnsweringSeat,
		Secrets: []SecretAnswered{}, Dependencies: []DepAnswered{}, LockfileOnly: orEmpty(found.LockfileOnly), ScannerReports: orEmpty(found.ScannerReports),
		Counts: &ScanCounts{LockfileOnly: len(found.LockfileOnly)}}
	if found.VulnerabilityNote != "" {
		d.VulnerabilityNote = str(found.VulnerabilityNote)
	}
	for _, s := range found.Secrets {
		item := SecretAnswered{ID: s.ID, File: s.File, Line: s.Line, Kind: s.Kind, Preview: s.Preview, OverriddenByBuilder: s.OverriddenByBuilder != ""}
		item.Answer, item.Reason, item.Round = answered(s.ID, s.Carried)
		d.Secrets = append(d.Secrets, item)
		d.Counts.SecretCandidates++
		switch val(item.Answer) {
		case "real":
			d.Counts.Real++
		case "not_a_secret":
			d.Counts.NotASecret++
		}
		if item.OverriddenByBuilder {
			d.Counts.OverriddenByBuilder++
		}
	}
	for _, dep := range found.Dependencies {
		item := DepAnswered{ID: dep.ID, Manifest: dep.Manifest, Ecosystem: dep.Ecosystem, Name: dep.Name, Version: dep.Version, Change: dep.Change,
			OldVersion: dep.OldVersion, Dev: dep.Dev}
		item.Answer, item.Reason, item.Round = answered(dep.ID, dep.Carried)
		d.Dependencies = append(d.Dependencies, item)
		d.Counts.Dependencies++
		if dep.Change == "added" {
			d.Counts.DependenciesAdded++
		}
		switch val(item.Answer) {
		case "acceptable":
			d.Counts.Acceptable++
		case "concern":
			d.Counts.Concerns++
		}
	}
	return d
}

func scanMarkdown(d *ScanDecision) []string {
	if d == nil {
		return nil
	}
	if !d.Enabled {
		note := d.Note
		if note == "" {
			note = scanOff
		}
		return []string{"## Security scan", "", note, ""}
	}
	if len(d.Secrets) == 0 && len(d.Dependencies) == 0 && len(d.LockfileOnly) == 0 {
		return nil
	}
	lines := []string{"## Security scan", ""}
	for _, l := range d.PanelChange {
		lines = append(lines, "- "+l)
	}
	answerOf := func(a *string) string {
		if a == nil || *a == "" {
			return "none"
		}
		return *a
	}
	for _, s := range d.Secrets {
		line := fmt.Sprintf("- %s: possible secret (%s) at `%s:%d`", s.ID, s.Kind, s.File, s.Line)
		if s.OverriddenByBuilder {
			line += ", which the builder recorded as not a secret"
		}
		line += ". Answer: " + answerOf(s.Answer)
		if s.Round != nil {
			line += fmt.Sprintf(" (round %d)", *s.Round)
		}
		lines = append(lines, strings.TrimRight(line+". "+val(s.Reason), " "))
	}
	for _, dep := range d.Dependencies {
		version := "no version"
		if dep.Version != nil {
			version = *dep.Version
		}
		if dep.Change == "changed" {
			version = plainPtr(dep.OldVersion) + " to " + plainPtr(dep.Version)
		}
		dev := ""
		if dep.Dev != nil && *dep.Dev {
			dev = ", development only"
		}
		lines = append(lines, strings.TrimRight(fmt.Sprintf("- %s: %s dependency `%s` %s (%s%s) in `%s`. Answer: %s. %s", dep.ID, dep.Ecosystem, dep.Name,
			dep.Change, version, dev, dep.Manifest, answerOf(dep.Answer), val(dep.Reason)), " "))
	}
	for _, name := range d.LockfileOnly {
		lines = append(lines, "- Lock file changed with no manifest change: `"+name+"`.")
	}
	if len(d.Dependencies) > 0 {
		lines = append(lines, "- "+val(d.VulnerabilityNote))
	}
	return append(lines, "")
}

func plainPtr(s *string) string {
	if s == nil {
		return "None"
	}
	return *s
}

// findingsMarkdown is the round's findings.md: the outcome, then blockers, notes and kept nits, each numbered, the scan
// and the spec's amendments.
func (r *round) findingsMarkdown(votes []castVote, outcome string, d *Decision) string {
	var tallies []string
	for _, v := range votes {
		shown := v.role + ": " + v.vote.Vote
		if !v.vote.Voted() {
			shown = v.role + ": plain words, no vote"
		}
		if v.advisory {
			shown += " (advisory)"
		}
		tallies = append(tallies, shown)
	}
	title := fmt.Sprintf("# Review findings for %s, round %d", r.t.ID, r.counted(r.packet.Round))
	if r.packet.NotesPass != nil {
		title += ", after the review's notes were fixed"
	}
	lines := []string{title, "", fmt.Sprintf("Outcome: %s. %s.", outcome, strings.Join(tallies, ", ")), ""}
	if outcome == NotesToFix && d.NotesPass != nil {
		lines = append(lines, fmt.Sprintf("The panel approved this round. This project asks to have its notes fixed before a ticket goes on "+
			"(review.fix_notes is %q), so %d of them go back to the builder once, listed in %s. This is not a rejection and uses no round.",
			d.NotesPass.Level, len(d.NotesPass.Notes), NotesFile), "")
	}
	lines = append(lines, earlierNotesMarkdown(r.packet.NotesPass, d.EarlierNotes)...)
	sections := []struct {
		heading string
		wanted  func(f *Finding) bool
		nits    bool
	}{
		{"Blockers: each must be fixed", (*Finding).Blocker, false},
		{"Notes: do not block", func(f *Finding) bool { return f.Severity == "note" && !f.Nit() && !f.Advisory }, false},
		{"Nits: do not block", func(f *Finding) bool { return f.Nit() && !f.Advisory }, true},
		{"Advisory: from the project's own seats, do not change the outcome", func(f *Finding) bool { return f.Advisory }, false},
	}
	for _, sec := range sections {
		type item struct {
			role string
			f    Finding
		}
		var items []item
		for _, v := range votes {
			for _, f := range v.vote.Findings {
				if sec.wanted(&f) {
					items = append(items, item{v.role, f})
				}
			}
		}
		var dropped []castVote
		if sec.nits {
			for _, v := range votes {
				if v.vote.NitsDropped > 0 {
					dropped = append(dropped, v)
				}
			}
		}
		if len(items) == 0 && len(dropped) == 0 {
			continue
		}
		lines = append(lines, "## "+sec.heading, "")
		for i, it := range items {
			where := "no file"
			if f := val(it.f.File); f != "" {
				where = "`" + f + "`"
				if it.f.Line != nil && *it.f.Line != 0 {
					where = fmt.Sprintf("`%s:%d`", f, *it.f.Line)
				}
			}
			rule := ""
			if val(it.f.Rule) != "" {
				rule = " Breaks: " + *it.f.Rule + "."
			}
			if it.f.Vetoes() {
				rule += " Security, " + it.f.Impact + " impact: rejects the round whatever the count."
				if it.f.NewInDelta {
					rule += " Newly found in this round."
				}
			}
			who := it.role
			if it.f.Advisory {
				who = it.role + ", advisory " + it.f.Severity
				if it.f.Weight != "" {
					who += ", " + it.f.Weight
				}
			}
			lines = append(lines, fmt.Sprintf("%d. **%s** (%s; %s).%s %s", i+1, it.f.Title, who, where, rule, it.f.Detail))
		}
		for _, v := range dropped {
			s := "s"
			if v.vote.NitsDropped == 1 {
				s = ""
			}
			limit := "None"
			if v.vote.NitCap != nil {
				limit = itoa(*v.vote.NitCap)
			}
			lines = append(lines, fmt.Sprintf("- %d more nit%s from the %s seat not listed: review.nit_cap keeps %s per seat.", v.vote.NitsDropped, s, v.role, limit))
		}
		lines = append(lines, "")
	}
	var quiet []string
	for _, seat := range r.packet.Panel {
		if seat.Extra && seat.Advisory && voteOf(votes, seat.Role) == nil {
			quiet = append(quiet, fmt.Sprintf("- The advisory %s seat gave no findings, so the round was tallied without it.", seat.Role))
		}
	}
	for _, said := range r.packet.ExtraSeatsSaid {
		quiet = append(quiet, "- "+said)
	}
	if len(quiet) > 0 {
		lines = append(append(append(lines, "## The project's own seats", ""), quiet...), "")
	}
	lines = append(lines, scanMarkdown(r.scanDecision(counting(votes)))...)
	amendments := r.packet.Amendments
	if amendments == nil {
		amendments = packetAmendments(r.cell)
	}
	lines = append(lines, amendmentsMarkdown(amendments)...)
	return strings.Join(lines, "\n")
}

func amendmentsMarkdown(a *Amendments) []string {
	if a == nil {
		return nil
	}
	lines := []string{"## The spec's amendments", "",
		"The spec reviewed is " + a.Spec + ". Each amendment is a person's decision, recorded in their words; the panel judged " +
			"the change against the amended spec.", ""}
	for _, row := range a.Amendments {
		by := row.By
		if by == "" {
			by = "a person"
		}
		on := row.DecidedAt
		if on == "" {
			on = row.RecordedAt
		}
		if on == "" {
			on = "an unrecorded date"
		}
		summary := row.Summary
		if summary == "" {
			summary = "no summary recorded"
		}
		lines = append(lines, fmt.Sprintf("- Amendment %d, decided by %s on %s: %s", row.N, by, on, summary))
		if w := words(row.Words); w != "" {
			lines = append(lines, "  Their words: \""+w+"\"")
		}
		for _, m := range row.Moved {
			to := m.To
			if to == "" {
				to = "another slice"
			}
			lines = append(lines, fmt.Sprintf("  Moved to %s: %s.", to, strings.Join(m.IDs, ", ")))
		}
	}
	return append(lines, "")
}
