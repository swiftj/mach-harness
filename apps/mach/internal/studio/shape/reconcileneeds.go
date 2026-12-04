package shape

import (
	"encoding/json/v2"

	"mach/internal/issues/rules"
	"mach/internal/refusal"
	"mach/internal/studio/product"
	"mach/internal/studio/shape/handoff"
)

// reconcileNeeds is `reconcile needs`: someone else published a newer version of the technical needs on GitHub; keep
// mine (my next publish replaces theirs) or take theirs, whole. 0.38.1: needs.py reconcile and take.
func (s *Studio) reconcileNeeds(h *handoff.Handoff, take string) (Answer, error) {
	l := h.Load()
	view := handoff.Needs.View(l)
	items, revision, _, none, by, ok := handoff.Needs.SeenItems(l)
	if !view.NewerElsewhere || !ok {
		return nil, refusal.New("nothing-to-choose", "There is no newer version of the technical needs on GitHub to choose from.").
			Then("Refresh first if someone has just published one.")
	}
	note := "Your technical needs stay as they are. Publishing them replaces the version on GitHub."
	if take == "theirs" {
		var theirs []rules.Need
		if err := json.Unmarshal(items, &theirs); err != nil {
			return nil, err
		}
		m, err := s.memory()
		if err != nil {
			return nil, err
		}
		needs := make([]product.Need, 0, len(theirs))
		for _, n := range theirs {
			needs = append(needs, product.NeedFromRules(n))
		}
		if err := m.Commit("Taking the technical needs from GitHub", func(tx *product.Tx) error { return tx.PutNeeds(needs, none) }); err != nil {
			return nil, err
		}
		if err := h.TakeSet(handoff.Needs, revision, handoff.Needs.SHA256(items), items, none, by); err != nil {
			return nil, err
		}
		note = "Your technical needs now are the version from GitHub."
	} else if err := h.KeepMine(handoff.Needs, revision); err != nil {
		return nil, err
	}
	return Answer{"reconciled": "needs", "took": take, "github_version": revision, "note": note, "factory_authorized": false}, nil
}
