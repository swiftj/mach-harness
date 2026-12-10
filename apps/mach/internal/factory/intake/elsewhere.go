package intake

import (
	"fmt"

	"mach/internal/issues/rules"
)

// Elsewhere is what a person who names a ticket is told when another engineer's Factory has claimed the ticket's slice,
// or moved it, since this copy last moved; or, with Unknown set, why that could not be looked up. Words is the sentence
// to say first. Information only: nothing is held back for it.
type Elsewhere struct {
	SliceID string `json:"slice_id"`
	Issue   *int   `json:"issue"`
	// By is the account whose claim holds the slice's issue now; At when it claimed; ActiveAt its last activity on the
	// issue; Stage where its copy stands, as far as the issue says; TakeOver whether it claimed on a person's word.
	By       string `json:"by,omitzero"`
	At       string `json:"at,omitzero"`
	ActiveAt string `json:"active_at,omitzero"`
	Stage    string `json:"stage,omitzero"`
	TakeOver bool   `json:"take_over,omitzero"`
	// MovedHere is when this machine's copy last moved.
	MovedHere string `json:"moved_here,omitzero"`
	// Unknown is why the issue could not be read: the kind of GitHub's failure.
	Unknown string `json:"unknown,omitzero"`
	Words   string `json:"words"`
}

// TakenElsewhere is, for a ticket a person named, whether its slice's issue now carries another Factory's claim that is
// newer than this copy's last move: who, when, and where their copy stands as far as the issue says. nil when the
// ticket came from no slice, when this Factory's claim holds, or when nothing moved elsewhere since this copy did. It
// reads the issue's comments once and writes nothing; a read that fails is said in Words and stops nothing.
func (l *Line) TakenElsewhere(ticket string) *Elsewhere {
	if ticket == "" {
		return nil
	}
	led := l.Read()
	var e *Entry
	for _, k := range sortedKeys(led.Slices) {
		if deref(led.Slices[k].TicketID) == ticket {
			e = led.Slices[k]
			break
		}
	}
	out := &Elsewhere{}
	repository, revision := "", 0
	switch c := l.readCell(ticket); {
	case e != nil:
		out.SliceID, out.Issue, repository, revision = e.SliceID, e.Issue, deref(e.Repository), e.Revision
		if e.Source != "github" {
			out.Issue = nil
		}
	case c != nil && c.Product != nil && c.Product.SliceID != "":
		out.SliceID = c.Product.SliceID
		if c.Product.Issue != nil {
			out.Issue, repository = c.Product.Issue.Number, c.Product.Issue.Repository
		}
	default:
		return nil // not a slice's ticket: there is no issue that could say anything
	}
	if out.Issue == nil || repository == "" {
		return nil // the slice has no issue: nothing could say, and a line on every run of a local project's ticket is noise
	}
	unread := func(kind string) *Elsewhere {
		out.Unknown = kind
		out.Words = fmt.Sprintf("MACH could not read issue #%d on GitHub (%s), so it cannot say whether a teammate's Factory has taken %s over "+
			"since this copy last moved. It carries this copy on as you asked.", *out.Issue, kind, out.SliceID)
		return out
	}
	t, err := l.tracker("github")
	if err != nil {
		return unread("other")
	}
	standing := t.SliceStanding(int64(*out.Issue), repository, out.SliceID)
	if standing.Failure != nil {
		return unread(standing.Failure.KindOf())
	}
	var listed []rules.Claim
	for _, c := range standing.Claims {
		listed = append(listed, claimOf(c))
	}
	holder := claimHolding(listed, out.SliceID, revision, true)
	if holder == nil || holder.Token == l.claimToken(out.SliceID, false) {
		return nil
	}
	out.By, out.At, out.ActiveAt, out.TakeOver, out.Stage = holder.Login, holder.At, max(holder.At, holder.ActiveAt), holder.Takeover, "building"
	for _, m := range standing.Moments {
		if m.Login != holder.Login || m.At < holder.At {
			continue
		}
		if words, ok := momentWords[m.Moment]; ok {
			out.Stage, out.ActiveAt = words[0], max(out.ActiveAt, m.At)
		}
	}
	if e != nil {
		w := l.Work(ticket, "", e.EarlierRuns, false)
		out.MovedHere = max(zOf(w.CellUpdatedAt), l.movedAt(e, w), zOf(deref(e.DispatchedAt)))
	} else if c := l.readCell(ticket); c != nil {
		out.MovedHere = zOf(c.UpdatedAt)
	}
	if out.MovedHere != "" && out.ActiveAt <= out.MovedHere {
		return nil // said when it happened; this copy has moved since, and the other has not
	}
	did := "claimed " + out.SliceID
	if out.TakeOver {
		did = "took " + out.SliceID + " over"
	}
	here := ""
	if out.MovedHere != "" {
		here = " This copy last moved at " + rules.ClaimTime(out.MovedHere) + "."
	}
	out.Words = fmt.Sprintf("@%s's Factory %s at %s (issue #%d) and was last active on it at %s; the issue says their copy is at: %s.%s "+
		"MACH carries this copy on as you asked: both copies can be pushed, and they meet at the merge, which lands only what this copy still changes. "+
		"To set this copy aside and leave the slice to them, say /mach park %s \"taken over by @%s\".",
		out.By, did, rules.ClaimTime(out.At), *out.Issue, rules.ClaimTime(out.ActiveAt), out.Stage, here, ticket, out.By)
	return out
}
