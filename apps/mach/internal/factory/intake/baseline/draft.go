package baseline

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"mach/internal/adr"
	"mach/internal/config"
	"mach/internal/issues/rules"
	"mach/internal/refusal"
)

// Drafted is what `adr new --baseline <topic>` or `--document-decision <n>` takes from the baseline: evidence lines for
// the ADR, its open points, and, for another decision of the documents, what it applies to.
type Drafted struct {
	Evidence   []string
	OpenPoints []string
	AppliesTo  []string
}

// Draft is the evidence, the open points and the applies-to of a draft of a required topic (topic) or of another
// decision the engineer's technical documents make (decision; 0 for none). A topic must be required, not yet covered,
// without an ADR and gathered by `adr baseline`; documents named must be mapped as they are now. Refused, writing
// nothing, otherwise. 0.38.1: run.py baseline_evidence with documents_draft.
func Draft(ctx context.Context, project string, cfg *config.Config, topic string, decision int) (*Drafted, error) {
	out := &Drafted{Evidence: []string{}, OpenPoints: []string{}}
	if topic != "" {
		evidence, err := topicEvidence(ctx, project, cfg, topic)
		if err != nil {
			return nil, err
		}
		out.Evidence = evidence
	}
	docs, err := documentsDraft(ctx, project, cfg, topic, decision)
	if err != nil || docs == nil {
		return out, err
	}
	out.Evidence = append(out.Evidence, docs.Evidence...)
	out.OpenPoints = docs.OpenPoints
	out.AppliesTo = docs.AppliesTo
	return out, nil
}

// topicEvidence is the evidence `adr baseline` recorded for a topic still to draft, as lines for the ADR, with what the
// published needs and designs say of it (read again, never recorded).
func topicEvidence(ctx context.Context, project string, cfg *config.Config, topic string) ([]string, error) {
	cov, err := adr.CoverageAt(ctx, project, cfg.ADR, "")
	if err != nil {
		return nil, err
	}
	if !slices.Contains(cov.Required, topic) {
		required := strings.Join(cov.Required, ", ")
		if required == "" {
			required = "none"
		}
		return nil, refusal.Newf("adr-baseline", "'%s' is not one of the required topics (%s).", topic, required).
			Then("Give one of the required topics to --baseline.")
	}
	if !slices.Contains(cov.Missing, topic) {
		return nil, refusal.Newf("adr-baseline", "'%s' is already covered by an accepted ADR on the main branch; nothing was written.", topic)
	}
	listing, err := adr.FullListing(ctx, project, cfg.ADR)
	if err != nil {
		return nil, err
	}
	var existing []string
	for _, rec := range listing.ADRs {
		if slices.Contains(rec.AppliesTo, "topic:"+topic) {
			existing = append(existing, rec.IDText())
		}
	}
	if len(existing) > 0 {
		return nil, refusal.Newf("adr-baseline", "'%s' already has an ADR (%s): an engineer corrects and accepts it; nothing was written.", topic,
			strings.Join(existing, ", "))
	}
	entry := LoadRecord(project).Topics[topic]
	if entry == nil {
		return nil, refusal.Newf("adr-baseline", "No evidence is recorded for '%s' yet: run adr baseline first.", topic).
			Then("Run /mach adr baseline, then draft the topic again.")
	}
	head := adr.Head(ctx, project)
	lines := []string{}
	for _, it := range entry.Evidence {
		line := deref(it.File)
		if line == "" {
			line = "repository"
		}
		line += ": " + it.Found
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

// documentsDraft is what a draft takes from the engineer's technical documents: evidence lines (each document's place,
// SHA-256 and lines) and open points (what is missing, each conflict); nil when no document is named. Refused while the
// documents are named but not mapped as they are now, or for a decision not in the map or drafted already.
func documentsDraft(ctx context.Context, project string, cfg *config.Config, topic string, decision int) (*Drafted, error) {
	d := LoadRecord(project).Block()
	if len(d.Items) == 0 {
		if decision != 0 {
			return nil, refusal.New("adr-documents", "No technical document is named for this baseline, so there is no decision of theirs to draft; nothing was written.").
				Then("Name the documents with /mach adr baseline --from <file>, map them, then draft.")
		}
		return nil, nil
	}
	topics, _ := adr.RequiredTopics(cfg.ADR)
	fresh, why := MapFresh(d, topics)
	var moved []string
	for _, it := range d.Items {
		if stateOf(it) != "ready" {
			moved = append(moved, it.ID)
		}
	}
	if len(moved) > 0 {
		return nil, refusal.Newf("adr-documents", "The technical documents %s changed or are gone since they were named: name them again (or forget "+
			"them) and map them again before drafting; nothing was written.", strings.Join(moved, ", "))
	}
	if !fresh {
		return nil, refusal.Newf("adr-documents", "%s Read each technical document and record the map (adr baseline --show, --map) before drafting; "+
			"nothing was written.", why)
	}
	needs, _ := PublishedIDs(ctx, project, adr.Head(ctx, project))
	if decision == 0 {
		evidence, points := DraftParts(d, topic, nil, needs)
		return &Drafted{Evidence: evidence, OpenPoints: points}, nil
	}
	chosen := chosenDecision(d, decision)
	if chosen == nil {
		return nil, refusal.Newf("adr-documents", "The map of the technical documents has no other decision %d (it has 1 to %d); nothing was written.",
			decision, len(d.Map.Other))
	}
	if id := chosen.Drafted["id"]; id != "" {
		listing, err := adr.FullListing(ctx, project, cfg.ADR)
		if err != nil {
			return nil, err
		}
		for _, rec := range listing.ADRs {
			if rec.ID != nil && *rec.ID == id {
				return nil, refusal.Newf("adr-documents", "Decision %d of the technical documents is drafted already as %s (%s); nothing was written.",
					decision, id, chosen.Drafted["file"])
			}
		}
	}
	evidence, points := DraftParts(d, "", chosen, needs)
	return &Drafted{Evidence: evidence, OpenPoints: points, AppliesTo: chosen.AppliesTo}, nil
}

func chosenDecision(d *Documents, n int) *MapDecision {
	for i := range d.Map.Other {
		if d.Map.Other[i].N == n {
			return &d.Map.Other[i]
		}
	}
	return nil
}

// RecordDraft records that the ADR id was drafted as file: for a required topic, in the topic's entry; and, when the
// engineer's documents are named, which documents (and their SHA-256) it was drafted from, and the decision it drafts.
// 0.38.1: run.py record_baseline_draft and record_documents_draft.
func RecordDraft(project, topic string, decision int, id, file string, now time.Time) error {
	if topic != "" {
		if err := DraftADR(project, topic, id, file, now); err != nil {
			return err
		}
	}
	r := LoadRecord(project)
	d := r.Block()
	if len(d.Items) == 0 || d.Map == nil {
		return nil
	}
	var cites []Cite
	if decision == 0 {
		cites = d.Map.Topics[topic].Cites
	} else if chosen := chosenDecision(d, decision); chosen != nil {
		cites = chosen.Cites
	}
	NoteDraft(r, id, file, cites, decision, now)
	return SaveRecord(project, r)
}
