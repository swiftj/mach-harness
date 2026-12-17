package config

import (
	"fmt"
	"strings"
)

// review.fix_notes (0.54.0): whether a round the panel approved with notes goes back to the builder once, to have them
// fixed, before the ticket goes on. A tier's own fix_notes (review.high.fix_notes, ...) overrides the project's.
const (
	FixNotesNone      = "none"      // notes are recorded and never hold a ticket
	FixNotesImportant = "important" // notes of weight important (and a note without a weight) are fixed
	FixNotesAll       = "all"       // every note, nits included, is fixed
)

// FixNotesValues are the values review.fix_notes may take, in order.
var FixNotesValues = []string{FixNotesNone, FixNotesImportant, FixNotesAll}

// Tiers are the risk tiers, as the settings name them.
var Tiers = []string{"high", "medium", "low"}

func knownFixNotes(v string) bool {
	return v == FixNotesNone || v == FixNotesImportant || v == FixNotesAll
}

// fixNotes is a value as it reads: an unknown one reads as none.
func fixNotes(v string) string {
	if knownFixNotes(v) {
		return v
	}
	return FixNotesNone
}

// FixNotesFor is the review.fix_notes in force for a risk tier ("High", "medium", ...): the tier's own when it sets one,
// else the project's. A value that is not none, important or all reads as none.
func (r Review) FixNotesFor(risk string) string {
	if own := strings.TrimSpace(r.Level(risk).FixNotes); own != "" {
		return fixNotes(own)
	}
	return fixNotes(strings.TrimSpace(r.FixNotes))
}

// FixNotesSaid is one sentence for each review.fix_notes value that is not one MACH knows, with what to do: each reads
// as none until it is put right. Never a refusal.
func (r Review) FixNotesSaid() []string {
	var out []string
	say := func(setting, v string) {
		out = append(out, fmt.Sprintf("%s in .factory/config.json is %q, which is not \"none\", \"important\" or \"all\", so it reads as \"none\". "+
			"Set it to one of those.", setting, cut(v, 40)))
	}
	if v := strings.TrimSpace(r.FixNotes); v != "" && !knownFixNotes(v) {
		say("review.fix_notes", r.FixNotes)
	}
	for _, tier := range Tiers {
		if v := strings.TrimSpace(r.Level(tier).FixNotes); v != "" && !knownFixNotes(v) {
			say("review."+tier+".fix_notes", r.Level(tier).FixNotes)
		}
	}
	return out
}

// FixNotesMeaning is what a value of review.fix_notes does, in one sentence.
func FixNotesMeaning(v string) string {
	switch fixNotes(v) {
	case FixNotesImportant:
		return "Important notes are fixed before a ticket goes on, once per ticket."
	case FixNotesAll:
		return "Every note, nits included, is fixed before a ticket goes on, once per ticket."
	}
	return "Notes are recorded and never hold a ticket."
}

// ReviewStrategy is the project's review as its settings make it (0.54.0): what the doctor's "Review strategy" row and
// mach install say, and the values they carry in JSON.
type ReviewStrategy struct {
	// FixNotes is review.fix_notes as it reads (none, important or all); FixNotesByTier is the value in force for each
	// tier, the tier's own or the project's.
	FixNotes       string            `json:"fix_notes"`
	FixNotesByTier map[string]string `json:"fix_notes_by_tier"`
	MaxLoops       int               `json:"max_loops"`
	// HumanApproval is, by tier, whether a person approves before merge.
	HumanApproval map[string]bool `json:"human_approval"`
	MergeMethod   string          `json:"merge_method"`
	// WaitForReview is merge.pr.wait_for_review: with merge.method "pr", the Factory merges a pull request only once a
	// person approved it on the platform.
	WaitForReview bool           `json:"wait_for_review"`
	ExtraSeats    []StrategySeat `json:"extra_seats"`
	// Problems are the review.fix_notes values that read as none, each with what to do.
	Problems []string `json:"problems,omitzero"`
}

// StrategySeat is one of the project's own review seats, as the strategy names it.
type StrategySeat struct {
	Name   string `json:"name"`
	Counts bool   `json:"counts"`
}

// Strategy is the project's review strategy from its settings.
func (c *Config) Strategy() ReviewStrategy {
	r := c.Review
	s := ReviewStrategy{FixNotes: fixNotes(strings.TrimSpace(r.FixNotes)), FixNotesByTier: map[string]string{}, MaxLoops: r.MaxLoops,
		HumanApproval: map[string]bool{}, MergeMethod: c.Merge.Method, WaitForReview: c.Merge.PR.WaitForReview, ExtraSeats: []StrategySeat{},
		Problems: r.FixNotesSaid()}
	if s.MaxLoops <= 0 {
		s.MaxLoops = 3
	}
	for _, tier := range Tiers {
		s.FixNotesByTier[tier] = r.FixNotesFor(tier)
		s.HumanApproval[tier] = r.Level(tier).HumanApproval
	}
	seats, _ := r.Seats()
	for _, seat := range seats {
		s.ExtraSeats = append(s.ExtraSeats, StrategySeat{Name: seat.Name, Counts: seat.Counts})
	}
	return s
}

// TierWords is each tier whose fix_notes differs from the project's, as "high-risk tickets use \"all\"", or "".
func (s ReviewStrategy) TierWords() string {
	var parts []string
	for _, tier := range Tiers {
		if v := s.FixNotesByTier[tier]; v != s.FixNotes {
			parts = append(parts, fmt.Sprintf("%s-risk tickets use %q", tier, v))
		}
	}
	return joinAnd(parts)
}

// Sentences are what the doctor's "Review strategy" row says: what the review does with notes, any tier that differs,
// the round limit, who approves before merge, whether the merge waits for a person's review, and the project's own
// seats.
func (s ReviewStrategy) Sentences() string {
	out := []string{fmt.Sprintf("review.fix_notes is %q: %s", s.FixNotes, FixNotesMeaning(s.FixNotes))}
	if t := s.TierWords(); t != "" {
		out = append(out, upper(t)+".")
	}
	if s.FixNotes != FixNotesNone || s.TierWords() != "" {
		out = append(out, "The notes pass uses no judging round, and the builder may answer a note with its reason instead of a change.")
	}
	out = append(out, fmt.Sprintf("A ticket has %d judging rounds (review.max_loops).", s.MaxLoops))
	var people []string
	for _, tier := range Tiers {
		if s.HumanApproval[tier] {
			people = append(people, tier+"-risk")
		}
	}
	switch len(people) {
	case 0:
		out = append(out, "No tier needs a person's approval before merge.")
	case len(Tiers):
		out = append(out, "A person approves every ticket before it merges.")
	default:
		out = append(out, "A person approves "+joinAnd(people)+" tickets before they merge.")
	}
	switch {
	case s.MergeMethod != "pr":
		out = append(out, "Tickets merge on this computer (merge.method \""+s.MergeMethod+"\"), so there is no pull request review to wait for.")
	case s.WaitForReview:
		out = append(out, "The Factory merges a pull request only once a person approved it there (merge.pr.wait_for_review).")
	default:
		out = append(out, "The Factory merges a pull request without waiting for a person's review on it (merge.pr.wait_for_review is false).")
	}
	if len(s.ExtraSeats) == 0 {
		out = append(out, "The project has no review seats of its own.")
	} else {
		var named []string
		for _, seat := range s.ExtraSeats {
			kind := "advisory"
			if seat.Counts {
				kind = "counting"
			}
			named = append(named, seat.Name+" ("+kind+")")
		}
		out = append(out, "The project's own review seats: "+strings.Join(named, ", ")+".")
	}
	return strings.Join(append(s.Problems, out...), " ")
}

// StrategyFix is where each part of the review strategy is changed.
const StrategyFix = "Change these in .factory/config.json: review.fix_notes (or review.high.fix_notes, review.medium.fix_notes and " +
	"review.low.fix_notes for one tier), review.max_loops, review.<tier>.human_approval, merge.pr.wait_for_review and review.extra_seats."

// InstallLine is mach install's line about review.fix_notes: its value, what it means and how to change it.
func (s ReviewStrategy) InstallLine() string {
	const lead = "review   "
	var line string
	switch s.FixNotes {
	case FixNotesImportant:
		line = lead + "review.fix_notes is \"important\": important notes are fixed before a ticket goes on, once per ticket; set it to \"all\" in " +
			".factory/config.json to have nits fixed too, or to \"none\" to only record notes"
	case FixNotesAll:
		line = lead + "review.fix_notes is \"all\": every note, nits included, is fixed before a ticket goes on, once per ticket; set it to " +
			"\"important\" in .factory/config.json to leave nits as notes"
	default:
		line = lead + "review.fix_notes is \"none\": notes are recorded and never hold a ticket; set it to \"important\" in .factory/config.json " +
			"to have important notes fixed before a ticket goes on"
	}
	if t := s.TierWords(); t != "" {
		line += " (" + t + ")"
	}
	if len(s.Problems) > 0 {
		line += ". " + strings.Join(s.Problems, " ")
	}
	return line
}

func joinAnd(parts []string) string {
	switch len(parts) {
	case 0:
		return ""
	case 1:
		return parts[0]
	}
	return strings.Join(parts[:len(parts)-1], ", ") + " and " + parts[len(parts)-1]
}

func upper(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}
