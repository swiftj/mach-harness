package brief

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"mach/internal/slice"
	"mach/internal/studio/product"
	"mach/internal/studio/shape/handoff"
)

// Scope notes (0.52.0): a suggestion, never a refusal, when an epic looks like a bare capability or a slice keeps
// growing. An epic is what is demonstrated, accepted and released, and its slices inherit its breadth, so a broad epic
// makes broad slices. The rules are few, fixed and deterministic, and they err on the side of saying nothing:
//
// An epic gets no note at all when it is deferred, or when the product manager said who sees a difference (for) or
// what they would demonstrate (demo): either answer scopes it in their own words. Otherwise:
//
//  1. Capability title. Its title, without "a", "an" and "the", is one word that is a general noun or names an
//     activity (ends in -ing, -ment, -tion or -sion), such as "Reporting"; or two or three words, the first a common
//     capability verb (capabilityVerbs) and every other a general noun (generalNouns), such as "Define a rule" or
//     "Manage user accounts". Any other word (a kind, an owner, a situation) is a qualifier, and there is no note.
//  2. Plain criteria. It has criteria, and every word of its title and of every criterion is a general word
//     (capabilityVerbs, generalNouns, plainWords): none names a particular kind of data, user or situation.
//
// A slice gets one note when it has been reopened (taken back from the builders), or widened from a small change, two
// times or more together, or when its spec holds more requirements (functional requirements plus invariants) than the
// project's plan.size.requirements, the size past which the builders' plan is too big for one review.
//
// Each note says what is missing and gives a pattern built from the product manager's own words; it never invents
// their content.

var capabilityVerbs = words("add administer build configure create define edit handle maintain manage record report review run " +
	"schedule search send set setup share submit support track update upload view")

var generalNouns = words("account accounts activity activities admin administration analytics billing configuration content data " +
	"document documents entries entry event events feature features file files information integration integrations item items " +
	"management message messages notification notifications object objects page pages permission permissions process processes " +
	"profile profiles record records report reporting reports resource resources role roles rule rules search setting settings " +
	"system systems task tasks thing things user users workflow workflows")

var plainWords = words("a all an and any are as be been by can could does each every existing for from has have in is it its may " +
	"must new not of on one or other people person saved should someone that the their them they this to when where which who " +
	"will with work works added change changed created defined delete deleted edit edited find list listed managed open read removed save see seen show " +
	"shown stored updated use used viewed")

func words(list string) map[string]bool {
	out := map[string]bool{}
	for _, w := range strings.Fields(list) {
		out[w] = true
	}
	return out
}

// tokens are a text's words in lower case, letters and digits only.
func tokens(text string) []string {
	return strings.FieldsFunc(strings.ToLower(text), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
}

func withoutArticles(list []string) []string {
	return slices.DeleteFunc(slices.Clone(list), func(w string) bool { return w == "a" || w == "an" || w == "the" })
}

func activityWord(w string) bool {
	for _, end := range []string{"ing", "ment", "tion", "sion"} {
		if len(w) > len(end)+2 && strings.HasSuffix(w, end) {
			return true
		}
	}
	return false
}

// capabilityTitle reports rule 1, with the title's verb ("" for a one-word title) and its nouns.
func capabilityTitle(title string) (bool, string, []string) {
	list := withoutArticles(tokens(title))
	switch {
	case len(list) == 1:
		return generalNouns[list[0]] || activityWord(list[0]), "", list
	case len(list) == 2 || len(list) == 3:
		if !capabilityVerbs[list[0]] {
			return false, "", nil
		}
		for _, w := range list[1:] {
			if !generalNouns[w] {
				return false, "", nil
			}
		}
		return true, list[0], list[1:]
	}
	return false, "", nil
}

// general reports whether a word names nothing particular.
func general(w string) bool {
	return generalNouns[w] || plainWords[w] || capabilityVerbs[w] || generalNouns[w+"s"] || generalNouns[strings.TrimSuffix(w, "s")]
}

// plainCriteria reports rule 2.
func plainCriteria(title string, criteria []string) bool {
	if len(criteria) == 0 {
		return false
	}
	for _, text := range append([]string{title}, criteria...) {
		for _, w := range tokens(text) {
			if !general(w) {
				return false
			}
		}
	}
	return true
}

func pluralNoun(noun string) string {
	switch {
	case noun == "data" || noun == "content" || noun == "information" || noun == "analytics" || strings.HasSuffix(noun, "s"):
		return noun
	case strings.HasSuffix(noun, "y") && len(noun) > 1 && !strings.ContainsRune("aeiou", rune(noun[len(noun)-2])):
		return noun[:len(noun)-1] + "ies"
	}
	return noun + "s"
}

func capitalized(w string) string {
	if w == "" {
		return w
	}
	return strings.ToUpper(w[:1]) + w[1:]
}

// EpicScopeNotes are the suggestions for an epic that looks like a bare capability; empty when there is nothing to
// say. app words them for Product Studio's app (no commands).
func EpicScopeNotes(ep *product.Epic, app bool) []string {
	notes := []string{}
	if ep == nil || ep.Status == product.EpicDeferred || strings.TrimSpace(ep.For) != "" || strings.TrimSpace(ep.Demo) != "" {
		return notes
	}
	if ok, verb, nouns := capabilityTitle(ep.Title); ok {
		var pattern, whose string
		if verb == "" {
			whose = "who it is for"
			pattern = fmt.Sprintf("'%s for <whom>'", capitalized(nouns[0]))
		} else {
			kind := pluralNoun(nouns[len(nouns)-1])
			whose = "whose " + kind
			pattern = fmt.Sprintf("'%s <which %s>'", capitalized(verb), kind)
			if verb == "define" { // defining one thing as another: "Define <which rules> as rules"
				pattern = fmt.Sprintf("'%s <which %s> as %s'", capitalized(verb), kind, kind)
			}
		}
		notes = append(notes, fmt.Sprintf("This epic names a capability, not an outcome. Say %s, or which kind, it covers first, such as %s, "+
			"so it can be demonstrated and accepted.", whose, pattern))
	}
	if plainCriteria(ep.Title, ep.AcceptanceCriteria) {
		notes = append(notes, "Its criteria say the capability works, but none names a particular kind of data, user or situation. "+
			"Name one in a criterion, such as 'A <who> can <do what> with <which kind>', so the epic can be checked when it is done.")
	}
	return notes
}

// grownTimes is how many times a slice was taken back from the builders (reopened) or widened from a small change.
// Reopens are counted since 0.52.0; for a slice reopened before, the versions agreed with GitHub or the ready folder
// beyond the one it holds now stand in for them, whichever is more.
func grownTimes(s *product.Slice, entry *handoff.Entry) int {
	n := 0
	if entry != nil {
		versions := entry.BaseRevision
		if s.Status == product.Approved {
			versions-- // the version it is marked ready with now is not a return
		}
		n = max(entry.Reopened, versions, 0)
	}
	if s.Widened != nil {
		n++
	}
	return n
}

// requirementCount is the spec's functional requirements plus its invariants, what plan.size.requirements limits;
// -1 when it has no spec that can be read.
func (e *env) requirementCount(id string) int {
	spec, err := e.m.SpecOf(id)
	if err != nil || spec == "" {
		return -1
	}
	text := readMaybe(spec)
	if text == nil {
		return -1
	}
	_, model := slice.Analyze(strings.TrimPrefix(*text, "\ufeff"), filepath.Base(spec), slice.Options{Others: map[string]string{}})
	if model == nil {
		return -1
	}
	return len(model.FunctionalRequirement) + len(model.Invariants)
}

// SliceScopeNotes is the one suggestion for a slice that keeps growing; empty otherwise.
func (e *env) sliceScopeNotes(s *product.Slice, entry *handoff.Entry) []string {
	notes := []string{}
	if s.Status == product.Superseded {
		return notes
	}
	var grown string
	if times := grownTimes(s, entry); times >= 2 {
		grown = fmt.Sprintf("%s has grown: it was reopened or widened %d times.", s.SliceID, times)
	} else if limit := e.config().Plan.Size.Requirements; limit > 0 {
		if count := e.requirementCount(s.SliceID); count > limit {
			grown = fmt.Sprintf("%s has grown: its spec holds %d requirements, more than the %d the project takes in one plan.", s.SliceID, count, limit)
		}
	}
	if grown == "" {
		return notes
	}
	next := e.say(fmt.Sprintf(" A narrower epic, or a split of this slice, would let part of it ship sooner: move part of the work to a new epic "+
		"(epic split %s --title \"<the narrower outcome>\" --slice %s), or move this slice to an epic that fits it (slice move %s --to-epic <EPIC-ID>).",
		s.EpicID, s.SliceID, s.SliceID),
		" A narrower epic, or a split of this slice, would let part of it ship sooner: split its epic, or move this slice to an epic that fits it.")
	return append(notes, grown+next)
}

// MoveWarning is what moving a slice to another epic says when the builders may already have it under its epic now:
// "" for a slice not yet ready. progress is the slice's place (handoff.Progress).
func MoveWarning(sliceID, epicID string, progress *string) string {
	switch deref(progress) {
	case "ready_to_build":
		return fmt.Sprintf("%s is marked ready, so the builders may already have taken it in under %s. Records already written keep that name, "+
			"and nothing built is redone.", sliceID, epicID)
	case "being_built", "question":
		return fmt.Sprintf("%s is being built under %s's name in records already written. Those records stay as they are, and nothing built is redone.",
			sliceID, epicID)
	case "shipped":
		return fmt.Sprintf("%s has shipped under %s's name in records already written. Those records stay as they are, and nothing is built again.",
			sliceID, epicID)
	}
	return ""
}
