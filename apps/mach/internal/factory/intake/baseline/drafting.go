package baseline

import (
	"context"
	"fmt"
	"mach/internal/work"
	"slices"
	"strings"
	"time"

	"mach/internal/adr"
	"mach/internal/config"
	"mach/internal/issues/rules"
	"mach/internal/refusal"
)

// What `adr new --baseline <topic>` and `adr new --document-decision <n>` take from the baseline, and what they record
// after the ADR is written; and the published technical needs as `adr new --serves`, `adr list` and `adr overview` read
// them. These are the functions the decision commands' Needs.Baseline (factory/belt) is joined to.

// Drafted is what a draft lists: evidence lines for the ADR, open points, and the applies-to the map of the technical
// documents gives another decision.
type Drafted struct {
	Evidence   []string
	OpenPoints []string
	AppliesTo  []string
}

// Draft is the evidence and open points for a draft of a required topic (topic) or of another decision the technical
// documents make (decision; 0 for none). Refused, writing nothing, for a topic that is not required, is covered,
// already has an ADR or has no evidence recorded yet; and while technical documents are named but changed, gone or not
// mapped as they are now. 0.38.1: run.py baseline_evidence and documents_draft.
func Draft(ctx context.Context, project string, c config.ADR, topic string, decision int) (*Drafted, error) {
	out := &Drafted{Evidence: []string{}, OpenPoints: []string{}, AppliesTo: []string{}}
	head := adr.Head(ctx, project)
	if topic != "" {
		lines, err := topicEvidence(ctx, project, c, topic, head)
		if err != nil {
			return nil, err
		}
		out.Evidence = append(out.Evidence, lines...)
	}
	record := LoadRecord(project)
	docs := record.Block()
	if len(docs.Items) == 0 {
		if decision != 0 {
			return nil, refusal.New("adr-baseline-draft", "No technical document is named for this baseline, so there is no decision of theirs to draft; nothing was written.")
		}
		return out, nil
	}
	topics, _ := adr.RequiredTopics(c)
	var moved []string
	for _, it := range docs.Items {
		if stateOf(it) != "ready" {
			moved = append(moved, it.ID)
		}
	}
	if len(moved) > 0 {
		return nil, refusal.Newf("adr-baseline-draft", "The technical documents %s changed or are gone since they were named: name them again (or forget them) "+
			"and map them again before drafting; nothing was written.", strings.Join(moved, ", "))
	}
	if fresh, why := MapFresh(docs, topics); !fresh {
		return nil, refusal.New("adr-baseline-draft", why+" Read each technical document and record the map (adr baseline --show, --map) before drafting; nothing was written.")
	}
	needs, _ := PublishedIDs(ctx, project, head)
	if decision == 0 {
		evidence, points := DraftParts(docs, topic, nil, needs)
		out.Evidence, out.OpenPoints = append(out.Evidence, evidence...), points
		return out, nil
	}
	chosen := chosenDecision(docs, decision)
	if chosen == nil {
		return nil, refusal.Newf("adr-baseline-draft", "The map of the technical documents has no other decision %d (it has 1 to %d); nothing was written.",
			decision, len(docs.Map.Other))
	}
	if id := chosen.Drafted["id"]; id != "" {
		listing, err := adr.FullListing(ctx, project, c)
		if err != nil {
			return nil, err
		}
		if slices.ContainsFunc(listing.ADRs, func(r *adr.Record) bool { return r.IDText() == id }) {
			return nil, refusal.Newf("adr-baseline-draft", "Decision %d of the technical documents is drafted already as %s (%s); nothing was written.",
				decision, id, chosen.Drafted["file"])
		}
	}
	evidence, points := DraftParts(docs, "", chosen, needs)
	out.Evidence, out.OpenPoints, out.AppliesTo = evidence, points, append([]string{}, chosen.AppliesTo...)
	return out, nil
}

func chosenDecision(d *Documents, n int) *MapDecision {
	if d.Map == nil {
		return nil
	}
	for i := range d.Map.Other {
		if d.Map.Other[i].N == n {
			return &d.Map.Other[i]
		}
	}
	return nil
}

// topicEvidence is the evidence `adr baseline` recorded for a topic still to draft, as lines for the ADR, with the
// published needs and designs read again (they are never recorded).
func topicEvidence(ctx context.Context, project string, c config.ADR, topic, head string) ([]string, error) {
	found, err := adr.CoverageAt(ctx, project, c, "")
	if err != nil {
		return nil, err
	}
	if !slices.Contains(found.Required, topic) {
		return nil, refusal.Newf("adr-baseline-draft", "'%s' is not one of the required topics (%s).", work.Cut(topic, 40), orDefault(strings.Join(found.Required, ", "), "none"))
	}
	if !slices.Contains(found.Missing, topic) {
		return nil, refusal.Newf("adr-baseline-draft", "'%s' is already covered by an accepted ADR on the main branch; nothing was written.", topic)
	}
	listing, err := adr.FullListing(ctx, project, c)
	if err != nil {
		return nil, err
	}
	var existing []string
	for _, r := range listing.ADRs {
		if slices.Contains(r.AppliesTo, "topic:"+topic) {
			existing = append(existing, r.IDText())
		}
	}
	if len(existing) > 0 {
		return nil, refusal.Newf("adr-baseline-draft", "'%s' already has an ADR (%s): an engineer corrects and accepts it; nothing was written.", topic, strings.Join(existing, ", "))
	}
	entry := LoadRecord(project).Topics[topic]
	if entry == nil {
		return nil, refusal.Newf("adr-baseline-draft", "No evidence is recorded for '%s' yet: run adr baseline first.", topic)
	}
	lines := []string{}
	for _, it := range entry.Evidence {
		line := orDefault(deref(it.File), "repository") + ": " + it.Found
		if it.Excerpt != "" {
			line += " (" + it.Excerpt + ")"
		}
		lines = append(lines, line)
	}
	for _, it := range NeedItems(PublishedNeeds(ctx, project, head, rules.Redact), topic) {
		lines = append(lines, fmt.Sprintf("%s, %s: %s", it.Source, it.Found, it.Excerpt))
	}
	for _, it := range DesignItems(PublishedDesigns(ctx, project, head, rules.Redact), topic) {
		line := fmt.Sprintf("%s, %s: %s", it.Source, it.Found, it.Excerpt)
		if it.Missing != "" {
			line += " Missing: " + it.Missing
		}
		lines = append(lines, line)
	}
	return lines, nil
}

// Recorded is what a draft records once its ADR is written as id in file: the topic's ADR, and which technical
// documents (and their SHA-256) it was drafted from and the decision it drafts. 0.38.1: run.py record_baseline_draft
// and record_documents_draft.
func Recorded(project, topic string, decision int, id, file string, now time.Time) error {
	if topic != "" {
		if err := DraftADR(project, topic, id, file, now); err != nil {
			return err
		}
	}
	record := LoadRecord(project)
	docs := record.Block()
	if len(docs.Items) == 0 || docs.Map == nil {
		return nil
	}
	var cites []Cite
	if decision != 0 {
		if chosen := chosenDecision(docs, decision); chosen != nil {
			cites = chosen.Cites
		}
	} else {
		cites = docs.Map.Topics[topic].Cites
	}
	NoteDraft(record, id, file, cites, decision, now)
	return SaveRecord(project, record)
}

// NeedsForADRs is every technical need committed at commit, as the ADR rules read them (status included), and the
// problem reading them ("" for none). A project with no needs published has none and no problem.
func NeedsForADRs(ctx context.Context, project, commit string) ([]adr.Need, string) {
	p := PublishedNeeds(ctx, project, commit, nil)
	if p.Problem != nil {
		return nil, *p.Problem
	}
	out := []adr.Need{}
	for _, n := range p.Needs {
		out = append(out, adr.Need{NeedID: n.NeedID, Revision: n.Revision, Status: n.Status})
	}
	return out, ""
}

// OverviewFacts is what the overview's read form shows it is built from, of the product manager's work committed at
// commit: the active needs (redacted), the needs file read and its problem, the designs and theirs. 0.38.1: run.py
// overview_view.
func OverviewFacts(ctx context.Context, project, commit string) map[string]any {
	p := PublishedNeeds(ctx, project, commit, rules.Redact)
	d := PublishedDesigns(ctx, project, commit, rules.Redact)
	var read *NeedsAt
	if p.Present && p.Problem == nil {
		read = &NeedsAt{File: NeedsFile, Revision: deref(p.Revision), SHA256: deref(p.SHA256)}
	}
	return map[string]any{"needs": ActiveNeeds(p), "needs_published": read, "needs_problem": p.Problem, "designs": d.Designs, "designs_problems": d.Problems}
}

// OverviewNeeds is the active needs committed at commit, redacted, as the architecture overview lists them; none when
// they cannot be read.
func OverviewNeeds(ctx context.Context, project, commit string) []adr.OverviewNeed {
	p := PublishedNeeds(ctx, project, commit, rules.Redact)
	if p.Problem != nil {
		return nil
	}
	var out []adr.OverviewNeed
	for _, n := range ActiveNeeds(p) {
		out = append(out, adr.OverviewNeed{NeedID: n.NeedID, Kind: n.Kind, Revision: n.Revision, Statement: n.Statement, SaidBy: n.SaidBy, SaidOn: n.SaidOn})
	}
	return out
}
