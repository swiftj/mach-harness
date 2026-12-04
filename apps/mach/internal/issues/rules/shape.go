package rules

import (
	"errors"
	"regexp"
	"strconv"
	"strings"
)

// Shape: an idea as an issue. One issue per idea Product Studio shapes. Its body is a hidden marker, one fixed
// sentence and the brief exactly as the product manager wrote it; a verdict is a comment from a fixed template
// carrying the brief's SHA-256 and the login. The Factory reads none of this.

const ShapeIdeaLabel = "mach:idea"

var ShapeStateLabels = map[string]string{"new": "mach:idea-new", "exploring": "mach:idea-exploring", "brief": "mach:idea-brief",
	"go": "mach:idea-go", "not-now": "mach:idea-not-now", "no": "mach:idea-no", "shaped": "mach:idea-shaped"}

var ShapeLabels = map[string]LabelSpec{
	"mach:idea":           {"BFD4F2", "MACH: an idea being shaped in Product Studio; the body is its brief"},
	"mach:idea-new":       {"EDEDED", "MACH: a new idea"},
	"mach:idea-exploring": {"C2E0C6", "MACH: the idea is being explored"},
	"mach:idea-brief":     {"FEF2C0", "MACH: the brief is written; no verdict for it yet"},
	"mach:idea-go":        {"0E8A16", "MACH: verdict Go for this brief"},
	"mach:idea-not-now":   {"FBCA04", "MACH: verdict Not now for this brief"},
	"mach:idea-no":        {"B60205", "MACH: verdict No, kept with its reason"},
	"mach:idea-shaped":    {"5319E7", "MACH: shaped into epics and slices"},
}

var (
	ShapeIdeaIDRE = regexp.MustCompile(`\AIDEA-[0-9]{3,}\z`)
	shapeFaultRE  = regexp.MustCompile(`\AAUTO-[0-9]{8}T[0-9]{6}Z(?:-[0-9]{1,4})?\z`)
	shapeRuleRE   = regexp.MustCompile(`\ASLICE-[0-9]{3,}/(?:INV-[0-9]{2,}|FR-[0-9]{2,}|R[0-9]+)\z`)
	shapeMarkerRE = regexp.MustCompile(`\A<!-- mach:shape idea=(IDEA-[0-9]{3,}) revision=([0-9]{1,6}) brief-sha256=(none|[0-9a-f]{64})` +
		`(?: from=(?:(request|idea):#([0-9]{1,9})|fault:(AUTO-[0-9]{8}T[0-9]{6}Z(?:-[0-9]{1,4})?)` +
		`|rule:(SLICE-[0-9]{3,}/(?:INV-[0-9]{2,}|FR-[0-9]{2,}|R[0-9]+))))? -->\n`)
	shapeVerdictRE = regexp.MustCompile(`<!-- mach:idea-verdict id=(IDEA-[0-9]{3,}) revision=([0-9]{1,6}) decision=(go|not-now|no) by=(` + LoginPattern +
		`) brief-sha256=(none|[0-9a-f]{64}) -->`)
	lookbackItemRE = regexp.MustCompile(`\A(?:O|A)-[1-9][0-9]{0,3}\z`)
	lookbackRE     = regexp.MustCompile(`<!-- mach:idea-lookback id=(IDEA-[0-9]{3,}) item=((?:O|A)-[1-9][0-9]{0,3}) ` +
		`result=(met|not-met|too-early|confirmed|wrong|unknown) by=(` + LoginPattern + `) note-sha256=([0-9a-f]{64}) -->`)
)

var (
	ShapeVerdicts     = []string{"go", "not-now", "no"}
	shapeVerdictWords = map[string]string{"go": "Go", "not-now": "Not now", "no": "No"}
)

const (
	ShapeReasonLimit = 500
	ShapeLead        = "Shaped in MACH Product Studio. The brief below is the product manager's; a verdict, when there is one, " +
		"is a comment from Product Studio.\n\n"
	ShapeNoBrief = "_No brief has been written yet._\n"
)

// ShapeSource is where an idea came from: a request or another idea's issue, a fault ticket, one shipped rule, or
// typed by the product manager.
type ShapeSource struct {
	Kind   string `json:"kind"` // "request", "idea", "fault", "change" or "typed"
	Number int    `json:"number,omitempty"`
	Ticket string `json:"ticket,omitempty"`
	Rule   string `json:"rule,omitempty"`
}

// ShapeSourceMarker is the " from=..." part of an idea's marker: identifiers only; nothing for a typed idea.
func ShapeSourceMarker(source *ShapeSource) (string, error) {
	if source == nil || source.Kind == "" || source.Kind == "typed" {
		return "", nil
	}
	switch {
	case (source.Kind == "request" || source.Kind == "idea") && IsIssueNumber(int64(source.Number)):
		return " from=" + source.Kind + ":#" + itoa(source.Number), nil
	case source.Kind == "fault" && shapeFaultRE.MatchString(source.Ticket):
		return " from=fault:" + source.Ticket, nil
	case source.Kind == "change" && shapeRuleRE.MatchString(source.Rule):
		return " from=rule:" + source.Rule, nil
	}
	return "", errors.New("an idea's source is identifiers only")
}

// ShapeIssueBody is the idea's issue body: the marker, the fixed sentence, then the brief exactly as written (nil:
// the fixed line saying there is none).
func ShapeIssueBody(ideaID string, revision int, brief *string, source *ShapeSource) (string, error) {
	if !ShapeIdeaIDRE.MatchString(ideaID) || revision < 0 || revision >= 1_000_000 {
		return "", errors.New("an idea's marker names its ID and its brief's revision")
	}
	if brief != nil && (strings.TrimSpace(*brief) == "" || strings.Contains(*brief, "<!-- mach:")) {
		return "", errors.New("a brief is text with no MACH marker in it")
	}
	from, err := ShapeSourceMarker(source)
	if err != nil {
		return "", err
	}
	digest, text := "none", ShapeNoBrief
	if brief != nil {
		digest, text = SHA256Hex(*brief), *brief
	}
	return "<!-- mach:shape idea=" + ideaID + " revision=" + itoa(revision) + " brief-sha256=" + digest + from + " -->\n" + ShapeLead + text, nil
}

// ShapeBody is an idea's issue body read back. Brief is given only when its SHA-256 matches (Intact).
type ShapeBody struct {
	IdeaID      string      `json:"idea_id"`
	Revision    int         `json:"revision"`
	BriefSHA256 *string     `json:"brief_sha256"`
	Source      ShapeSource `json:"source"`
	Brief       *string     `json:"brief"`
	Intact      bool        `json:"intact"`
}

// ParseShapeBody reads an idea's issue body; nil for any other body. GitHub may drop a final newline; the brief is
// still the one written.
func ParseShapeBody(body string) *ShapeBody {
	if Runes(body) > IssueBodyLimit {
		return nil
	}
	text := strings.ReplaceAll(body, "\r\n", "\n")
	m := shapeMarkerRE.FindStringSubmatch(text)
	if m == nil {
		return nil
	}
	rev, _ := strconv.Atoi(m[2])
	s := &ShapeBody{IdeaID: m[1], Revision: rev, Source: ShapeSource{Kind: "typed"}}
	switch {
	case m[4] != "":
		n, _ := strconv.Atoi(m[5])
		s.Source = ShapeSource{Kind: m[4], Number: n}
	case m[6] != "":
		s.Source = ShapeSource{Kind: "fault", Ticket: m[6]}
	case m[7] != "":
		s.Source = ShapeSource{Kind: "change", Rule: m[7]}
	}
	if m[3] != "none" {
		digest := m[3]
		s.BriefSHA256 = &digest
	}
	rest := text[len(m[0]):]
	if strings.HasPrefix(rest, ShapeLead) {
		rest = rest[len(ShapeLead):]
		if s.BriefSHA256 == nil {
			s.Intact = rest == ShapeNoBrief || rest == strings.TrimRight(ShapeNoBrief, "\n")
		} else {
			for _, candidate := range []string{rest, rest + "\n"} {
				if SHA256Hex(candidate) == *s.BriefSHA256 {
					c := candidate
					s.Brief, s.Intact = &c, true
					break
				}
			}
		}
	}
	return s
}

func personWords(text string) string {
	said := OneLine(Quiet(text, ShapeReasonLimit))
	return strings.ReplaceAll(strings.ReplaceAll(said, "<!--", "‹!--"), "-->", "--›")
}

// ShapeVerdictComment is the comment that records one person's verdict on one revision of an idea's brief. Their
// reason is quoted cleaned, redacted and bounded, with mentions and issue references broken, and can hold no marker.
func ShapeVerdictComment(ideaID string, revision int, decision, login string, briefSHA256 *string, reason string) (string, error) {
	if !ShapeIdeaIDRE.MatchString(ideaID) || revision < 0 || revision >= 1_000_000 {
		return "", errors.New("a verdict names an idea and its brief's revision")
	}
	if !contains(ShapeVerdicts, decision) || !IsLogin(login) || briefSHA256 != nil && !Hex64RE.MatchString(*briefSHA256) {
		return "", errors.New("a verdict is go, not-now or no, by a GitHub account, on a brief named by its SHA-256")
	}
	said := personWords(reason)
	if said == "" {
		return "", errors.New("a verdict carries the person's reason")
	}
	digest := "none"
	if briefSHA256 != nil {
		digest = *briefSHA256
	}
	return "Verdict recorded in MACH Product Studio by " + login + ": " + ideaID + ", brief revision " + itoa(revision) + ": " + shapeVerdictWords[decision] + ".\n\n" +
		"Their reason: " + said + "\n\n- Brief SHA-256: `" + digest + "`\n\n" +
		"<!-- mach:idea-verdict id=" + ideaID + " revision=" + itoa(revision) + " decision=" + decision + " by=" + login + " brief-sha256=" + digest + " -->", nil
}

// ShapeVerdict is one verdict marker.
type ShapeVerdict struct {
	IdeaID      string  `json:"idea_id"`
	Revision    int     `json:"revision"`
	Decision    string  `json:"decision"`
	By          string  `json:"by"`
	BriefSHA256 *string `json:"brief_sha256"`
}

// ShapeVerdicts is every verdict marker in the bodies, in order.
func ShapeVerdictsIn(bodies ...string) []ShapeVerdict {
	var found []ShapeVerdict
	for _, body := range bodies {
		for _, m := range shapeVerdictRE.FindAllStringSubmatch(body, -1) {
			rev, _ := strconv.Atoi(m[2])
			v := ShapeVerdict{IdeaID: m[1], Revision: rev, Decision: m[3], By: m[4]}
			if m[5] != "none" {
				d := m[5]
				v.BriefSHA256 = &d
			}
			found = append(found, v)
		}
	}
	return found
}

// ShapeStateLabel is the one state label an idea's issue carries: shaped, else the verdict while it holds for the
// brief, else where it stands.
func ShapeStateLabel(stage, decision string, verdictCurrent bool) string {
	switch {
	case stage == "shaped":
		return ShapeStateLabels["shaped"]
	case contains(ShapeVerdicts, decision) && verdictCurrent:
		return ShapeStateLabels[decision]
	case stage == "brief" || stage == "decided":
		return ShapeStateLabels["brief"]
	case stage == "exploring":
		return ShapeStateLabels["exploring"]
	}
	return ShapeStateLabels["new"]
}

// Looking back on an idea: per outcome of its brief, whether it was met, and per assumption, whether it held.

var (
	ShapeLookbackResults = map[string][]string{"outcome": {"met", "not-met", "too-early"}, "assumption": {"confirmed", "wrong", "unknown"}}
	shapeLookbackWords   = map[string]string{"met": "met", "not-met": "not met", "too-early": "too early to say", "confirmed": "confirmed",
		"wrong": "wrong", "unknown": "still unknown"}
)

// ShapeLookbackComment is one look-back result on one outcome (O-N) or assumption (A-N) of an idea's brief, in the
// product manager's words. The marker carries the SHA-256 of the note as recorded, so the same result in the same
// words is never posted twice.
func ShapeLookbackComment(ideaID, item, result, login, note string) (string, error) {
	if !ShapeIdeaIDRE.MatchString(ideaID) || !lookbackItemRE.MatchString(item) || !IsLogin(login) {
		return "", errors.New("a look-back names an idea, one outcome or assumption, and a GitHub account")
	}
	kind := "assumption"
	if strings.HasPrefix(item, "O-") {
		kind = "outcome"
	}
	if !contains(ShapeLookbackResults[kind], result) {
		return "", errors.New("an outcome is met, not-met or too-early; an assumption is confirmed, wrong or unknown")
	}
	said := personWords(note)
	if said == "" {
		return "", errors.New("a look-back carries the person's words")
	}
	return "Looked back in MACH Product Studio by " + login + ": " + ideaID + ", " + kind + " " + item + ": " + shapeLookbackWords[result] + ".\n\n" +
		"In their words: " + said + "\n\n" +
		"<!-- mach:idea-lookback id=" + ideaID + " item=" + item + " result=" + result + " by=" + login + " note-sha256=" + SHA256Hex(note) + " -->", nil
}

// ShapeLookback is one look-back marker.
type ShapeLookback struct {
	IdeaID     string `json:"idea_id"`
	Item       string `json:"item"`
	Result     string `json:"result"`
	By         string `json:"by"`
	NoteSHA256 string `json:"note_sha256"`
}

// ShapeLookbacks is every look-back marker in the bodies, in order.
func ShapeLookbacks(bodies ...string) []ShapeLookback {
	var found []ShapeLookback
	for _, body := range bodies {
		for _, m := range lookbackRE.FindAllStringSubmatch(body, -1) {
			found = append(found, ShapeLookback{IdeaID: m[1], Item: m[2], Result: m[3], By: m[4], NoteSHA256: m[5]})
		}
	}
	return found
}
