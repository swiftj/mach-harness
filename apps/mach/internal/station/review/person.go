package review

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"mach/internal/refusal"
	"mach/internal/store"
	"mach/internal/work"
)

// RecordedVia is where a person's decision was made, as the record says it: in conversation an agent records it on
// their word; in the Factory Floor they record it themselves.
var RecordedVia = map[string]string{"terminal": "an agent, on the person's instruction in conversation", "floor": "a person, in the Factory Floor"}

const recordedBy = "an agent, on the person's instruction in conversation"

func viaOf(where string) (string, error) {
	if where == "" {
		where = "terminal"
	}
	if _, ok := RecordedVia[where]; !ok {
		return "", refusal.Newf("via-unknown", "--via is terminal or floor, not '%s'.", where)
	}
	return where, nil
}

// Approved is the answer of approve-human.
type Approved struct {
	Outcome    string `json:"outcome"`
	ApprovedBy string `json:"approved_by"`
	Next       string `json:"next"`
}

func (a *Approved) Words() string { return a.Next }

// awaiting is the round's decision while it waits for a person, with the branch still the commit the panel voted on.
func (r *round) awaiting(ctx context.Context, what string) (*Decision, error) {
	var d Decision
	found, _ := store.ReadOr(filepath.Join(r.folder, "decision.json"), &d)
	if !found || d.Outcome != "AWAITING_HUMAN" || r.cell.Stage != work.AwaitingHuman {
		return nil, refusal.New("not-awaiting-human", "This ticket is not waiting for a person's approval. A person "+what+" only after the panel has approved.")
	}
	if d.Head != r.head(ctx) {
		return nil, refusal.New("code-changed", "The ticket's code changed after the panel voted. Review it again.")
	}
	return &d, nil
}

// ApproveHuman records a person's sign-off after the panel approved. Only on that person's explicit word.
func (s *Station) ApproveHuman(ctx context.Context, t *work.Ticket, by, note, via string) (*Approved, error) {
	r, err := load(t)
	if err != nil {
		return nil, err
	}
	where, err := viaOf(via)
	if err != nil {
		return nil, err
	}
	d, err := r.awaiting(ctx, "signs off")
	if err != nil {
		return nil, err
	}
	if lapsed := expiredExceptions(d, r.today()); len(lapsed) > 0 {
		var refs []string
		for _, e := range lapsed {
			refs = append(refs, e.Ref())
		}
		return nil, refusal.Newf("exception-expired", "The security exception for %s expired on %s, so the security veto stands again. A person records a new "+
			"exception (mach review except), or carries it on so the builder fixes the finding (mach decide %s carry-on); it is not approved over it.",
			strings.Join(refs, ", "), val(lapsed[0].Expires), t.ID)
	}
	name := words(by)
	if len([]rune(name)) < 2 {
		return nil, refusal.New("by-missing", "--by must name the person who approved.")
	}
	d.HumanApproval = &HumanApproval{By: name, Note: nonEmpty(strings.TrimSpace(note)), RecordedAt: r.stamp(), RecordedBy: RecordedVia[where]}
	d.Outcome = "APPROVED"
	if err := r.writeDecision(r.folder, d); err != nil {
		return nil, err
	}
	if err := r.stageTo(work.Approved, "APPROVED"); err != nil {
		return nil, err
	}
	t.Log().Record("human.approval_recorded", "human-approval", map[string]any{"round": d.Round, "decision": "APPROVED", "note_given": strings.TrimSpace(note) != ""})
	t.Log().Exit("human-approval", map[string]any{"outcome": "approved", "stage": "approved"})
	return &Approved{Outcome: "APPROVED", ApprovedBy: name, Next: fmt.Sprintf("Approved. The branch %s may be merged.", work.Val(r.cell.Branch))}, nil
}

// SentBack is the answer of send-back.
type SentBack struct {
	Outcome   string       `json:"outcome"`
	Round     int          `json:"round"`
	SentBack  string       `json:"sent_back_by"`
	Findings  string       `json:"findings"`
	CarriedOn *SentCarried `json:"carried_on,omitzero"`
	Next      string       `json:"next"`
}

// SentCarried is the round a last-round send-back granted.
type SentCarried struct {
	Round     int    `json:"round"`
	MaxRounds int    `json:"max_rounds"`
	Guidance  string `json:"guidance"`
}

func (s *SentBack) Words() string { return s.Next }

// SendBack records a person sending the change back to the build station after the panel approved, with their reason.
// It counts as a judging round, like any rejection; in the last round it never stops the ticket: their reason is the
// guidance for one more round, granted in the same step.
func (s *Station) SendBack(ctx context.Context, t *work.Ticket, by, reason, via string) (*SentBack, error) {
	r, err := load(t)
	if err != nil {
		return nil, err
	}
	where, err := viaOf(via)
	if err != nil {
		return nil, err
	}
	d, err := r.awaiting(ctx, "sends a change back")
	if err != nil {
		return nil, err
	}
	name := words(by)
	if len([]rune(name)) < 2 {
		return nil, refusal.New("by-missing", "--by must name the person who sent it back.")
	}
	reason = strings.TrimSpace(reason)
	if len([]rune(reason)) < 10 {
		return nil, refusal.New("reason-missing", "--reason must say, in the person's own words, what has to change before they will approve.")
	}
	number := d.Round
	if number == 0 && r.packet != nil {
		number = r.packet.Round
	}
	shown := r.counted(number)
	last := shown >= r.limit()
	panelFindings := d.Findings
	path := filepath.Join(r.folder, "person-findings.md")
	body := fmt.Sprintf("# Sent back by a person: %s, round %d\n\nThe review panel approved this round, and %s sent it back before approving it.\n\n"+
		"1. **Sent back by a person.** %s\n\nThe panel's own findings for this round, none of them blocking, are in %s.\n", t.ID, shown, name, reason, plainPtr(panelFindings))
	if err := store.WriteFile(path, []byte(body), 0o644); err != nil {
		return nil, err
	}
	var granted *work.Carried
	if last {
		granted, err = t.Grant(r.cfg, name, where, reason, "person", path, number)
		if err != nil {
			return nil, err
		}
	}
	d.Outcome, d.Findings, d.PanelFindings, d.RejectedBy, d.HumanApproval = "REJECTED", str(path), panelFindings, str("a person"), nil
	d.HumanSendBack = &SendBackNote{By: name, Reason: reason, RecordedAt: r.stamp(), RecordedBy: RecordedVia[where]}
	if granted != nil {
		d.CarriedOn = &CarriedOnNote{Round: granted.Round, MaxRounds: granted.MaxRounds}
	}
	if err := r.writeDecision(r.folder, d); err != nil {
		return nil, err
	}
	if err := r.stageTo(work.Built, "REJECTED"); err != nil {
		return nil, err
	}
	t.Log().Record("human.approval_recorded", "human-approval", map[string]any{"round": number, "decision": "SENT_BACK", "note_given": true})
	t.Log().Exit("human-approval", map[string]any{"outcome": "sent-back", "stage": "built"})
	out := &SentBack{Outcome: "REJECTED", Round: number, SentBack: name, Findings: path,
		Next: fmt.Sprintf("Return it to the build station: build revise %s --findings %s", t.ID, path)}
	if granted != nil {
		out.CarriedOn = &SentCarried{Round: granted.Round, MaxRounds: granted.MaxRounds, Guidance: val(granted.Guidance)}
		out.Next = fmt.Sprintf("This was round %d and the ticket had no rounds left, so %s's send-back also gives the builder one more round, round %d, "+
			"with their reason as the finding and the guidance. Return it to the build station: build revise %s --findings %s", shown, name, granted.Round, t.ID, path)
	}
	return out, nil
}

// Rated is the answer of rate.
type Rated struct {
	Status  string `json:"status"` // "RATED"
	Finding string `json:"finding"`
	Rating  string `json:"rating"`
	By      string `json:"by"`
	File    string `json:"file"`
	Note    string `json:"note"`
}

func (r *Rated) Words() string { return fmt.Sprintf("%s is rated %s. %s", r.Finding, r.Rating, r.Note) }

var findingRef = regexp.MustCompile(`^(\d{1,3}(?:\.\d{1,3})?)/([a-z]+)/(\d{1,3})$`)

// Rate records a person's rating of one finding, useful or not, beside the round's votes. Rating again replaces that
// person's earlier rating of the same finding; a vote is never rewritten.
func (s *Station) Rate(_ context.Context, t *work.Ticket, ref string, useful bool, by string) (*Rated, error) {
	if t.Env.Supervised() {
		return nil, refusal.New("unattended", "Inside a supervised Factory execution nobody is here to rate a finding: a rating is a person's word, in conversation.")
	}
	r, err := load(t)
	if err != nil {
		return nil, err
	}
	ref = strings.TrimSpace(ref)
	m := findingRef.FindStringSubmatch(ref)
	if m == nil {
		return nil, refusal.New("finding-unknown", "--finding must be <round>/<seat>/<n>, such as 1/product/2: the round, the seat, and the finding's place in that seat's findings.")
	}
	lbl, seat, index := m[1], m[2], atoi(m[3])
	folder := t.Path("review", "round-"+lbl)
	var v Vote
	if found, err := store.ReadOr(filepath.Join(folder, "votes", seat+".json"), &v); !found || err != nil || index < 1 || index > len(v.Findings) {
		return nil, refusal.Newf("finding-unknown", "There is no finding %s for %s.", ref, t.ID)
	}
	f := v.Findings[index-1]
	name := cut(words(by), 80)
	if name == "" {
		name = "a person"
	}
	rating := "not-useful"
	if useful {
		rating = "useful"
	}
	var weight *string
	if !f.Blocker() {
		w := f.Weight
		if w == "" {
			w = "important"
		}
		weight = &w
	}
	entry := Rating{Finding: ref, Rating: rating, By: name, At: r.stamp(), RecordedBy: recordedBy, Seat: seat, Severity: f.Severity, Weight: weight,
		Rule: f.Rule, Title: cut(f.Title, 200)}
	path := filepath.Join(folder, "ratings.json")
	var record Ratings
	err = store.Update(path, &record, func(rec *Ratings) error {
		kept := []Rating{}
		for _, old := range rec.Ratings {
			if !(old.Finding == ref && old.By == name) {
				kept = append(kept, old)
			}
		}
		rec.TicketID, rec.Round, rec.Ratings = t.ID, lbl, append(kept, entry)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &Rated{Status: "RATED", Finding: ref, Rating: rating, By: name, File: path,
		Note: "Kept beside the round for the observe station; it changes no vote, outcome or round."}, nil
}

// Status is the answer of status: the panel and who has voted.
type Status struct {
	TicketID   string            `json:"ticket_id"`
	Stage      work.Stage        `json:"stage"`
	Review     *string           `json:"review"`
	Round      int               `json:"round"`
	Panel      []string          `json:"panel"`
	Voted      map[string]string `json:"voted"`
	WaitingFor []string          `json:"waiting_for"`
}

func (s *Status) Words() string {
	if len(s.Panel) == 0 {
		return fmt.Sprintf("%s is %s; review round %d has not started.", s.TicketID, s.Stage, s.Round)
	}
	return fmt.Sprintf("%s is %s, review round %d. Waiting for: %s.", s.TicketID, s.Stage, s.Round, strings.Join(s.WaitingFor, ", "))
}

// Status says the round's panel and who has voted. It changes nothing.
func (s *Station) Status(_ context.Context, t *work.Ticket) (*Status, error) {
	r, err := load(t)
	if err != nil {
		return nil, err
	}
	var outcome *string
	var o string
	if found, _ := r.cell.Extra("review", &o); found && o != "" {
		outcome = &o
	}
	out := &Status{TicketID: t.ID, Stage: r.cell.Stage, Review: outcome, Round: r.loop + 1, Panel: []string{}, Voted: map[string]string{}, WaitingFor: []string{}}
	votes := r.votes()
	if r.packet != nil {
		for _, role := range r.packet.Seats() {
			out.Panel = append(out.Panel, role)
			if v := voteOf(votes, role); v != nil {
				out.Voted[role] = v.Vote
			} else {
				out.WaitingFor = append(out.WaitingFor, role)
			}
		}
	}
	return out, nil
}

// ReadDecision is the latest review decision of a ticket (review/decision.json); false when there is none.
func ReadDecision(t *work.Ticket) (*Decision, bool, error) {
	var d Decision
	found, err := store.ReadOr(t.Path("review", "decision.json"), &d)
	if !found || err != nil {
		return nil, false, err
	}
	return &d, true, nil
}

// Void is the merge station voiding an approval: something was added after review, or what landed on main touches the
// same ground. The latest decision is marked VOID with how; the round's own record keeps who approved, which commit,
// and is marked voided too, so the re-review opens a new folder. No judging round is used. v.Reason and v.BranchCommit
// are given by the caller; when v.ApprovedCommit is "" the decision's head is taken. A ticket with no decision has
// nothing to void. 0.38.1: merge.py void_approval.
func Void(t *work.Ticket, v VoidRecord, now string) error {
	if !isFile(t.Path("review", "decision.json")) {
		return nil
	}
	var d Decision
	err := store.Update(t.Path("review", "decision.json"), &d, func(d *Decision) error {
		if v.ApprovedCommit == "" {
			v.ApprovedCommit = d.Head
		}
		if v.By == "" {
			v.By = "merge station"
		}
		v.VoidedAt = now
		d.Outcome, d.VoidReason, d.Void = "VOID", str(v.Reason), &v
		return nil
	})
	if err != nil {
		return err
	}
	folder := t.Path("review", "round-"+itoa(d.Round))
	if f := val(d.Findings); filepath.Base(f) == "findings.md" && strings.HasPrefix(f, t.Path("review")+string(filepath.Separator)) {
		folder = filepath.Dir(f)
	}
	kept := filepath.Join(folder, "decision.json")
	if !isFile(kept) {
		return nil
	}
	var round Decision
	err = store.Update(kept, &round, func(round *Decision) error {
		if round.Head != v.ApprovedCommit {
			return errUnchanged
		}
		before := round.Outcome
		round.Void, round.OutcomeBeforeVoid, round.Outcome = &v, &before, "VOID"
		return nil
	})
	if errors.Is(err, errUnchanged) {
		return nil
	}
	return err
}

// errUnchanged stops store.Update writing anything.
var errUnchanged = errors.New("unchanged")

// The merge station's notes in a ticket's review/ folder.
const (
	MergeFindingsNote = "merge-findings.md" // why the merge sent the ticket back to the builder
	MergeRetryNote    = "merge-retry.md"    // why the merge stopped for a person (tests outside the ticket failed twice)
	MergeRecheckNote  = "merge-recheck.md"  // why the ticket is verified and reviewed again after main moved on
)

// MergeNote writes one of the merge station's notes (MergeFindingsNote, MergeRetryNote, MergeRecheckNote) in the
// ticket's review/ folder and returns its path.
func MergeNote(t *work.Ticket, name, text string) (string, error) {
	switch name {
	case MergeFindingsNote, MergeRetryNote, MergeRecheckNote:
	default:
		return "", fmt.Errorf("%s is not one of the merge station's notes", name)
	}
	path := t.Path("review", name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", err
	}
	return path, store.WriteFile(path, []byte(text), 0o644)
}

// MergeSendBack is the merge station handing the branch back to the build station: the latest decision becomes a
// rejection by the merge station, with its findings, at the branch's commit now. 0.38.1: merge.py send_back.
func MergeSendBack(t *work.Ticket, head, findings string) error {
	var d Decision
	return store.Update(t.Path("review", "decision.json"), &d, func(d *Decision) error {
		d.Outcome, d.Head, d.Findings, d.RejectedBy = "REJECTED", head, str(findings), str("merge station")
		return nil
	})
}

// CopyFindings writes review-findings-<loop>.md, the copy of a round's findings the build station's revision works
// from, and returns its path.
func CopyFindings(t *work.Ticket, loop int, source string) (string, error) {
	data, err := os.ReadFile(source)
	if err != nil {
		return "", err
	}
	path := t.Path(fmt.Sprintf("review-findings-%d.md", loop))
	return path, store.WriteFile(path, data, 0o644)
}

func atoi(s string) int {
	n := 0
	for _, c := range s {
		n = n*10 + int(c-'0')
	}
	return n
}
