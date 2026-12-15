package shape

import (
	"context"

	"mach/internal/refusal"
	"mach/internal/studio/brief"
	"mach/internal/studio/product"
)

// CodeNumberSaved is the refusal of renumbering a draft already saved under its number (on GitHub or in the ready
// folder): its number cannot change.
const CodeNumberSaved = "number-saved"

// renumber gives the product manager's own draft (kind "slice" or "epic") the next free number: refused when it was
// ever saved under its number; the draft's records moved (brief); the hand-off's order follows a slice, and the number
// another epic's issue took is no longer the draft's; an import's records follow it. MACH does it itself, never as a
// stop, when the draft's number is taken on GitHub as it is marked ready, or holds the number of a slice opened here.
// 0.38.1: studio.py renumber.
func (s *Studio) renumber(ctx context.Context, kind, old string) (*brief.Renumbered, error) {
	h, err := s.Handoff()
	if err != nil {
		return nil, err
	}
	l := h.Load()
	saved := false
	switch kind {
	case "slice":
		if e := l.Slices[old]; e != nil {
			saved = (e.Number != nil && *e.Number != 0) || deref(e.Saved) == "folder"
		}
	case "epic":
		if e := l.Epics[old]; e != nil {
			saved = e.Number != 0
		}
	}
	if saved {
		return nil, refusal.Newf(CodeNumberSaved, "%s is already saved under that number, so its number cannot change.", old).Then("Keep its number.")
	}
	w, err := s.brief()
	if err != nil {
		return nil, err
	}
	mine := product.IsFile(w.Memory().Product(kind+"s", old+".json"))
	moved, err := w.Renumber(kind, old)
	if err != nil {
		return nil, err
	}
	if kind == "slice" {
		if err := h.RenameInOrder(old, moved.To); err != nil {
			return nil, err
		}
	} else if err := h.ForgetEpicLost(old); err != nil { // M20: the number another epic's issue took is no longer this draft's
		return nil, err
	} else if err := h.RenameEpicInMoves(old, moved.To); err != nil { // 0.52.0: a move waiting for GitHub follows the new number
		return nil, err
	}
	if mine && s.Needs.RenamedHere != nil { // M21: the records of projects brought in here follow the new number
		records, err := s.Needs.RenamedHere(s.Project, old, moved.To, s.utcNow())
		if err != nil {
			return nil, err
		}
		moved.Changed = append(moved.Changed, records...)
	}
	return moved, nil
}

// Renumber is `slice renumber` and `epic renumber`: an unpublished draft given the next free number, with every
// reference moved, and the product memory's structural state after it. 0.38.1: studio.py cmd_renumber.
func (s *Studio) Renumber(ctx context.Context, kind, old string) (Answer, error) {
	m, err := s.Memory()
	if err != nil {
		return nil, err
	}
	if err := m.Prepare(ctx); err != nil {
		return nil, err
	}
	moved, err := s.renumber(ctx, kind, old)
	if err != nil {
		return nil, err
	}
	report := product.Validate(m.Draft)
	return Answer{"renumbered": map[string]string{"from": moved.From, "to": moved.To}, "changed": sortedUnique(moved.Changed),
		"needs_approval_again": moved.NeedsApprovalAgain, "structurally_valid": report.Valid, "structural_errors": nonNil(report.Errors),
		"factory_authorized": false}, nil
}

func sortedUnique(list []string) []string {
	seen := map[string]bool{}
	for _, item := range list {
		seen[item] = true
	}
	return sortedKeys(seen)
}
