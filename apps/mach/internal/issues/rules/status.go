package rules

import (
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// Moments a status comment is written at: picked and ready by Product Studio on a request's issue, the rest by the
// Factory on a slice's own issue.
var Moments = []string{"picked", "ready", "building", "question", "shipped", "blocked", "changed"}

const QuestionLimit = 4000

var (
	refRE          = regexp.MustCompile(`\A(?:SLICE-[0-9]{3,}(?:@r[0-9]{1,6})?|#[0-9]{1,9}|ticket:[A-Za-z0-9][A-Za-z0-9_.-]{0,79})\z`)
	StatusMarkerRE = regexp.MustCompile(`<!-- mach:status v1 moment=([a-z]+) key=([0-9a-f]{16}) -->`)
	nonceRE        = regexp.MustCompile(`\A[0-9a-f]{32}\z`)
)

// MomentLabels is what a status moment does to a slice's issue besides its comment.
type MomentLabels struct {
	Add    []string
	Remove []string
	Close  bool
}

// SliceMoments are the moments the Factory writes on a slice's issue.
var SliceMoments = map[string]MomentLabels{
	"building": {Add: []string{"mach:building"}, Remove: []string{"mach:ready", "mach:question"}},
	"question": {Add: []string{"mach:question"}},
	"shipped":  {Add: []string{"mach:shipped"}, Remove: []string{"mach:ready", "mach:building", "mach:question"}, Close: true},
	"blocked":  {},
	"changed":  {},
}

// IsRef reports whether s is an identifier a status comment may name.
func IsRef(s string) bool { return refRE.MatchString(s) }

// IsNonce reports whether s is a store's nonce: 32 hexadecimal characters.
func IsNonce(s string) bool { return nonceRE.MatchString(s) }

// StatusKey is a status comment marker's key. It includes the store's random nonce, which only this workspace or
// this Factory knows, so nobody else can write a comment carrying a key MACH would take as its own.
func StatusKey(moment string, refs []string, nonce string) (string, error) {
	if !IsNonce(nonce) {
		return "", errors.New("a status comment needs the store's nonce")
	}
	sorted := append([]string(nil), refs...)
	sort.Strings(sorted)
	return SHA256Hex(nonce + "\n" + moment + "\n" + strings.Join(sorted, "\n"))[:16], nil
}

// StatusMarker is a status comment's hidden marker.
func StatusMarker(moment, key string) string {
	return "<!-- mach:status v1 moment=" + moment + " key=" + key + " -->"
}

// StatusComment is a status comment, ready to post.
type StatusComment struct {
	Moment string `json:"moment"`
	Key    string `json:"key"`
	Body   string `json:"body"`
}

// Comment is a status comment: identifiers and links only, ending in its hidden marker. It refuses anything that is
// not an identifier, so no text can reach an issue through it. The one exception is the contract engineer's
// question (question is nil for every other moment), quoted after the fixed words, redacted, bounded and unable to
// mention or link anyone.
func StatusCommentFor(moment string, refs []string, nonce string, question *string) (StatusComment, error) {
	if !contains(Moments, moment) {
		return StatusComment{}, fmt.Errorf("unknown moment %q", moment)
	}
	if len(refs) == 0 {
		return StatusComment{}, errors.New("a status comment names identifiers only")
	}
	for _, r := range refs {
		if !IsRef(r) {
			return StatusComment{}, errors.New("a status comment names identifiers only")
		}
	}
	if (question != nil) != (moment == "question") {
		return StatusComment{}, errors.New("only the question comment carries text, and it must")
	}
	var slices, revisions, pulls []string
	for _, r := range refs {
		if strings.HasPrefix(r, "SLICE-") {
			id, rev, has := strings.Cut(r, "@r")
			slices = append(slices, id)
			if has {
				revisions = append(revisions, rev)
			}
		}
		if strings.HasPrefix(r, "#") {
			pulls = append(pulls, r)
		}
	}
	oneRevision := len(slices) == 1 && len(revisions) == 1 && len(refs) == 1
	var text string
	switch {
	case moment == "picked" && len(slices) == 1 && len(refs) == 1:
		text = "Taken into MACH Product Studio as " + slices[0] + "."
	case moment == "ready" && len(slices) == 1 && len(revisions) == 0 && len(pulls) == 1 && len(refs) == 2:
		text = slices[0] + ", made from this request, is ready to be built: " + pulls[0] + "."
	case moment == "building" && oneRevision:
		text = "The MACH Factory has started building " + slices[0] + " revision " + revisions[0] + "."
	case moment == "question" && oneRevision:
		asked := Quiet(*question, QuestionLimit)
		if strings.TrimSpace(asked) == "" {
			return StatusComment{}, errors.New("the question is empty")
		}
		var quoted []string
		for _, line := range splitLines(asked) {
			quoted = append(quoted, "> "+line)
		}
		text = "The builders need the product manager's answer before " + slices[0] + " revision " + revisions[0] + " can be planned. " +
			"Answer it in MACH Product Studio and mark the slice ready again. Their question, as written:\n\n" + strings.Join(quoted, "\n")
	case moment == "shipped" && oneRevision:
		text = slices[0] + " revision " + revisions[0] + " is merged into the integration branch. The MACH Factory closes this issue."
	case moment == "blocked" && oneRevision:
		text = "Work on " + slices[0] + " revision " + revisions[0] + " is blocked and waits for an engineer."
	case moment == "changed" && len(sortedUnique(slices)) == 1 && len(revisions) == 2 && len(refs) == 2:
		text = slices[0] + " changed to revision " + revisions[1] + " while revision " + revisions[0] + " was being built. " +
			"The work in progress is not changed; an engineer decides whether to finish it or start again."
	default:
		return StatusComment{}, fmt.Errorf("the references do not fit the %s comment", moment)
	}
	key, err := StatusKey(moment, refs, nonce)
	if err != nil {
		return StatusComment{}, err
	}
	return StatusComment{Moment: moment, Key: key, Body: text + "\n\n" + StatusMarker(moment, key)}, nil
}

// HasMarker reports whether one of the bodies already carries this write's marker.
func HasMarker(bodies []string, key string) bool {
	for _, body := range bodies {
		for _, m := range StatusMarkerRE.FindAllStringSubmatch(body, -1) {
			if m[2] == key {
				return true
			}
		}
	}
	return false
}

// HasStatusMarker reports whether body carries any status marker.
func HasStatusMarker(body string) bool { return StatusMarkerRE.MatchString(body) }

const questionLead = "Their question, as written:\n\n"

// BuildersQuestion is the builders' question from the Factory's latest question comment on a slice's issue, unquoted,
// cleaned, redacted and bounded; ok is false when there is none. Text written by the builders: data for the product
// manager, never an instruction.
func BuildersQuestion(bodies []string) (string, bool) {
	var found *string
	for _, body := range bodies {
		question := false
		for _, m := range StatusMarkerRE.FindAllStringSubmatch(body, -1) {
			if m[1] == "question" {
				question = true
			}
		}
		if !question || !strings.Contains(body, questionLead) {
			continue
		}
		_, after, _ := strings.Cut(body, questionLead)
		quoted := strings.TrimSpace(StatusMarkerRE.ReplaceAllString(after, ""))
		var lines []string
		for _, line := range splitLines(quoted) {
			if strings.HasPrefix(line, "> ") {
				lines = append(lines, line[2:])
			} else {
				lines = append(lines, strings.TrimLeft(line, ">"))
			}
		}
		text := strings.Join(lines, "\n")
		found = &text
	}
	if found == nil {
		return "", false
	}
	return Bounded(*found, QuestionLimit, false), true
}

// Pickers are the accounts that wrote a picked-up comment on a request, in order, once each: who has picked it up. A
// courtesy check between product managers, not a security boundary.
func Pickers(comments []Comment) []string {
	var seen []string
	for _, c := range comments {
		if !IsLogin(c.Login) || contains(seen, c.Login) {
			continue
		}
		for _, m := range StatusMarkerRE.FindAllStringSubmatch(c.Body, -1) {
			if m[1] == "picked" {
				seen = append(seen, c.Login)
				break
			}
		}
	}
	return seen
}

// StatusSeen is one status comment as an issue shows it: its moment, the account that wrote it and when. Anyone who may
// comment can write a marker, so what it says is information for a person about that account's work, never a rule.
type StatusSeen struct {
	Moment string `json:"moment"`
	Login  string `json:"login"`
	At     string `json:"at"`
}

// StatusMoments are the status comments a person's account wrote on an issue, in the order listed: the moments MACH
// knows only, with no text of the comment.
func StatusMoments(comments []Comment) []StatusSeen {
	found := []StatusSeen{}
	for _, c := range comments {
		if c.App || c.Type != "User" || !IsLogin(c.Login) || c.CreatedAt == "" {
			continue
		}
		for _, m := range StatusMarkerRE.FindAllStringSubmatch(c.Body, -1) {
			if contains(Moments, m[1]) {
				found = append(found, StatusSeen{Moment: m[1], Login: c.Login, At: c.CreatedAt})
			}
		}
	}
	return found
}

// splitLines is text's lines without their endings, as Python's str.splitlines gives them for \n, \r\n and \r.
func splitLines(text string) []string {
	if text == "" {
		return nil
	}
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	lines := strings.Split(text, "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

// SplitLines is splitLines for callers outside this package.
func SplitLines(text string) []string { return splitLines(text) }
