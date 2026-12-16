package rules

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"regexp"
	"strconv"
	"strings"
)

// The product model as issues. A project, its epics and its slices live as issues carrying MACH's labels. Each body
// is written from a fixed template that opens with a hidden marker; a slice's marker carries the SHA-256 of the why
// and the spec it holds, and an approval comment from a fixed template repeats them.

// LabelSpec is how MACH creates one of its labels.
type LabelSpec struct {
	Color       string `json:"color"`
	Description string `json:"description"`
}

// ProductLabels are MACH's own labels on product issues.
var ProductLabels = map[string]LabelSpec{
	"mach:project":  {"5319E7", "MACH: the product's vision and outcomes"},
	"mach:epic":     {"0052CC", "MACH: an epic; its slices are listed under it"},
	"mach:slice":    {"C5DEF5", "MACH: one slice of product work, written by Product Studio"},
	"mach:proposed": {"D4C5F9", "MACH: shared before it is ready, for the team to see and refine; the builders leave it alone"},
	"mach:ready":    {"1D76DB", "MACH: approved by product; the builders may take it"},
	"mach:building": {"FBCA04", "MACH: the builders have taken it"},
	"mach:question": {"D93F0B", "MACH: the builders need the product manager's answer"},
	"mach:shipped":  {"0E8A16", "MACH: built and merged"},
}

const (
	ReadyLabel = "mach:ready"
	// ProposedLabel marks a slice shared before it is ready (0.53.0): teammates' Product Studio takes it in at a
	// refresh, and the Factory never builds it. Product Studio sets it, and removes it when the slice is marked ready.
	ProposedLabel = "mach:proposed"
	BuildingLabel = "mach:building"
	SliceLabel    = "mach:slice"
	EpicLabel     = "mach:epic"
	ProjectLabel  = "mach:project"
	// StudioStateLabel is the one state label Product Studio sets and removes; the others belong to the Factory.
	StudioStateLabel = "mach:ready"
	// IssueBodyLimit is the longest issue body GitHub takes, in characters.
	IssueBodyLimit = 65536
	WhyHeading     = "## Why\n"
	SpecHeading    = "\n## Specification\n"
)

var SliceStateLabels = []string{"mach:ready", "mach:building", "mach:question", "mach:shipped"}

var (
	EpicTaskLabelRE = regexp.MustCompile(`\Amach:epic-([0-9]{1,9})\z`)
	SliceIDRE       = regexp.MustCompile(`\ASLICE-[0-9]{3,}\z`)
	EpicIDRE        = regexp.MustCompile(`\AEPIC-[0-9]{3,}\z`)
	ProjectIDRE     = regexp.MustCompile(`\A[a-z][a-z0-9-]{1,63}\z`)
	Hex64RE         = regexp.MustCompile(`\A[0-9a-f]{64}\z`)
	// JiraKeyRE is a Jira issue key in Jira's form. Identifiers only: MACH never calls Jira from a slice.
	JiraKeyRE = regexp.MustCompile(`\A[A-Z][A-Z0-9_]{1,31}-[1-9][0-9]{0,8}\z`)
)

const jiraKeyLimit = 42

// IsJiraKey reports whether s is a Jira issue key such as ABC-123.
func IsJiraKey(s string) bool { return len(s) <= jiraKeyLimit && JiraKeyRE.MatchString(s) }

// A small change's kind travels beside the approved text, never inside its SHA-256.
const (
	smallShippedRulePattern = `SLICE-[0-9]{3,}/(?:(?:INV|FR)-[0-9]{2,}|R[0-9]+)`
	smallWidenedRulePattern = `[a-z][a-z-]{0,39}`
	smallAtPattern          = `[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(?:\.[0-9]{1,6})?(?:Z|[+-][0-9]{2}:[0-9]{2})`
	SmallAsked              = "asked"
	// stagePattern is the marker's last field (0.53.0): absent for a slice marked ready, "proposed" for a slice shared
	// before it is ready, "adopted" for a slice written before Product Studio that has shipped. A reader that does not
	// know the field (MACH before 0.53.0) finds no marker at all, so it never takes either for a ready slice.
	stagePattern = `(?: stage=(proposed|adopted))?`
	smallPattern = `(?: kind=small change=(fix|adjustment)(?: rule=(` + smallShippedRulePattern + `))?` +
		`(?: widened=(` + smallWidenedRulePattern + `)@(` + smallAtPattern + `))?)?`
)

var (
	SmallChanges       = []string{"fix", "adjustment"}
	smallShippedRuleRE = regexp.MustCompile(`\A` + smallShippedRulePattern + `\z`)
	smallWidenedRuleRE = regexp.MustCompile(`\A` + smallWidenedRulePattern + `\z`)
	smallAtRE          = regexp.MustCompile(`\A` + smallAtPattern + `\z`)
	sliceMarkerRE      = regexp.MustCompile(`\A<!-- mach:slice id=(SLICE-[0-9]{3,}) revision=([0-9]{1,6}) epic=#([0-9]{1,9}) depends=(none|#[0-9]{1,9}(?:,#[0-9]{1,9})*)\n` +
		`     spec-sha256=([0-9a-f]{64}) why-sha256=([0-9a-f]{64})(?: jira=(\S+))?(?: mocks=([0-9a-f]{64}))?` + smallPattern + stagePattern + ` -->\n`)
	followsRE  = regexp.MustCompile(`\AChanges #([0-9]{1,9}), which has shipped\.\n`)
	approvalRE = regexp.MustCompile(`<!-- mach:approval id=(SLICE-[0-9]{3,}) revision=([0-9]{1,6}) by=(` + LoginPattern + `) ` +
		`spec-sha256=([0-9a-f]{64}) why-sha256=([0-9a-f]{64})(?: jira=([A-Z][A-Z0-9_]{1,31}-[1-9][0-9]{0,8}))?(?: mocks=([0-9a-f]{64}))?` + smallPattern + ` -->`)
)

// Small is a small change's record as the handoff carries it, identifiers only.
type Small struct {
	Kind        string   `json:"kind"`         // "small"
	Change      string   `json:"change"`       // "fix" or "adjustment"
	ShippedRule *string  `json:"shipped_rule"` // a fix's shipped rule; nil for an adjustment
	Widened     *Widened `json:"widened"`      // nil while it is on the light path
}

// Widened is when a small change left the light path, and by which rule (nil: on the product manager's word).
type Widened struct {
	Rule *string `json:"rule"`
	At   string  `json:"at"`
}

// Equal reports whether two small-change records are the same (both nil included).
func (s *Small) Equal(o *Small) bool {
	if s == nil || o == nil {
		return s == nil && o == nil
	}
	if s.Kind != o.Kind || s.Change != o.Change || !samePtr(s.ShippedRule, o.ShippedRule) {
		return false
	}
	if s.Widened == nil || o.Widened == nil {
		return s.Widened == nil && o.Widened == nil
	}
	return s.Widened.At == o.Widened.At && samePtr(s.Widened.Rule, o.Widened.Rule)
}

func samePtr(a, b *string) bool { return a == nil && b == nil || a != nil && b != nil && *a == *b }

// IsSmallRecord reports whether s is a small change's record in its form.
func IsSmallRecord(s *Small) bool {
	if s == nil || s.Kind != "small" || !contains(SmallChanges, s.Change) {
		return false
	}
	if (s.Change == "fix") != (s.ShippedRule != nil) || s.ShippedRule != nil && !smallShippedRuleRE.MatchString(*s.ShippedRule) {
		return false
	}
	if s.Widened == nil {
		return true
	}
	w := s.Widened
	return smallAtRE.MatchString(w.At) && (w.Rule == nil || *w.Rule != SmallAsked && smallWidenedRuleRE.MatchString(*w.Rule))
}

// IsSmallJSON reports whether a small change's record as JSON (a ready folder's slice.json) is in its form: exactly the
// four fields, a widening of exactly its two, and IsSmallRecord of what they hold. 0.38.1: issue_rules.is_small_record,
// which compares the key sets, so a record missing "widened" or carrying another field is not in the form.
func IsSmallJSON(raw jsontext.Value) bool {
	var fields map[string]jsontext.Value
	if json.Unmarshal(raw, &fields) != nil || !sameKeys(fields, "kind", "change", "shipped_rule", "widened") {
		return false
	}
	if w := fields["widened"]; w.Kind() != 'n' {
		var widened map[string]jsontext.Value
		if json.Unmarshal(w, &widened) != nil || !sameKeys(widened, "rule", "at") {
			return false
		}
	}
	var s Small
	return json.Unmarshal(raw, &s) == nil && IsSmallRecord(&s)
}

func sameKeys(m map[string]jsontext.Value, keys ...string) bool {
	if len(m) != len(keys) {
		return false
	}
	for _, k := range keys {
		if _, ok := m[k]; !ok {
			return false
		}
	}
	return true
}

// SmallSuffix is what a small change adds to its marker and its approval; "" for a slice that is not small.
func SmallSuffix(s *Small) (string, error) {
	if s == nil {
		return "", nil
	}
	if !IsSmallRecord(s) {
		return "", errors.New("a small change carries its kind, fix or adjustment, a fix's shipped rule and when it was widened, as identifiers")
	}
	out := " kind=small change=" + s.Change
	if s.ShippedRule != nil {
		out += " rule=" + *s.ShippedRule
	}
	if s.Widened != nil {
		rule := SmallAsked
		if s.Widened.Rule != nil {
			rule = *s.Widened.Rule
		}
		out += " widened=" + rule + "@" + s.Widened.At
	}
	return out, nil
}

// smallFrom is the record a marker's small-change identifiers name; nil when there are none. It may be malformed;
// the caller checks it with IsSmallRecord.
func smallFrom(change, rule, widenedRule, at string) *Small {
	if change == "" {
		return nil
	}
	s := &Small{Kind: "small", Change: change}
	if rule != "" {
		s.ShippedRule = &rule
	}
	if widenedRule != "" {
		w := &Widened{At: at}
		if widenedRule != SmallAsked {
			w.Rule = &widenedRule
		}
		s.Widened = w
	}
	return s
}

// SmallLine is the approval comment's visible line for a small change.
func SmallLine(s *Small) string {
	what := "an adjustment"
	if s.Change == "fix" && s.ShippedRule != nil {
		what = "a fix to " + *s.ShippedRule
	}
	line := "- Small change: " + what
	if s.Widened != nil {
		line += ", now a full slice"
	}
	return line + "\n"
}

// EpicTaskLabel is the label a slice carries when its repository has no sub-issues: its epic's issue number.
func EpicTaskLabel(number int) (string, error) {
	if !IsIssueNumber(int64(number)) {
		return "", errors.New("not an issue number")
	}
	return "mach:epic-" + itoa(number), nil
}

// The stages a slice marker names besides ready (0.53.0).
const (
	StageProposed = "proposed"
	StageAdopted  = "adopted"
)

// SliceMarkerFields are what a slice's hidden marker carries.
type SliceMarkerFields struct {
	SliceID     string
	Revision    int
	Epic        int
	Depends     []int
	SpecSHA256  string
	WhySHA256   string
	Jira        string // "" for none
	MocksSHA256 string // "" for none
	Small       *Small
	Stage       string // "" for a slice marked ready; StageProposed or StageAdopted
}

// SliceMarker is a slice issue body's hidden marker.
func SliceMarker(f SliceMarkerFields) (string, error) {
	if !SliceIDRE.MatchString(f.SliceID) || f.Revision < 1 || f.Revision >= 1_000_000 || !IsIssueNumber(int64(f.Epic)) {
		return "", errors.New("a slice marker names a slice ID, a revision and its epic's issue")
	}
	for _, n := range f.Depends {
		if !IsIssueNumber(int64(n)) {
			return "", errors.New("a slice marker carries issue numbers and SHA-256 digests only")
		}
	}
	if !Hex64RE.MatchString(f.SpecSHA256) || !Hex64RE.MatchString(f.WhySHA256) {
		return "", errors.New("a slice marker carries issue numbers and SHA-256 digests only")
	}
	if f.Jira != "" && !IsJiraKey(f.Jira) {
		return "", errors.New("a Jira key is in Jira's form, such as ABC-123")
	}
	if f.MocksSHA256 != "" && !Hex64RE.MatchString(f.MocksSHA256) {
		return "", errors.New("design mocks are named by a SHA-256 digest")
	}
	small, err := SmallSuffix(f.Small)
	if err != nil {
		return "", err
	}
	if f.Stage != "" && f.Stage != StageProposed && f.Stage != StageAdopted {
		return "", errors.New("a slice marker's stage is proposed or adopted")
	}
	if f.Stage != "" {
		small += " stage=" + f.Stage
	}
	listed := "none"
	if len(f.Depends) > 0 {
		var parts []string
		for _, n := range f.Depends {
			parts = append(parts, "#"+itoa(n))
		}
		listed = strings.Join(parts, ",")
	}
	out := "<!-- mach:slice id=" + f.SliceID + " revision=" + itoa(f.Revision) + " epic=#" + itoa(f.Epic) + " depends=" + listed + "\n" +
		"     spec-sha256=" + f.SpecSHA256 + " why-sha256=" + f.WhySHA256
	if f.Jira != "" {
		out += " jira=" + f.Jira
	}
	if f.MocksSHA256 != "" {
		out += " mocks=" + f.MocksSHA256
	}
	return out + small + " -->\n", nil
}

// SliceBodyFields are what a slice's issue body holds.
type SliceBodyFields struct {
	SliceID  string
	Revision int
	Epic     int
	Depends  []int
	Why      string
	Spec     string
	Follows  int // the shipped slice issue this one changes; 0 for none
	Jira     string
	Mocks    []Mock
	Small    *Small
}

// SliceIssueBody is a slice's issue body: the marker, then the why and the spec exactly as approved. A slice with a
// Jira key carries it in the marker and in one line before the why; design mocks are listed by SHA-256; a small
// change carries its kind in the marker only.
func SliceIssueBody(f SliceBodyFields) (string, error) {
	mocks := ""
	if len(f.Mocks) > 0 {
		if len(MockProblems(f.Mocks)) > 0 {
			return "", errors.New("design mocks are in the form Product Studio writes")
		}
		mocks = MocksSHA256(f.Mocks)
	}
	head, err := SliceMarker(SliceMarkerFields{SliceID: f.SliceID, Revision: f.Revision, Epic: f.Epic, Depends: f.Depends,
		SpecSHA256: SHA256Hex(f.Spec), WhySHA256: SHA256Hex(f.Why), Jira: f.Jira, MocksSHA256: mocks, Small: f.Small})
	if err != nil {
		return "", err
	}
	if f.Follows != 0 {
		if !IsIssueNumber(int64(f.Follows)) {
			return "", errors.New("not an issue number")
		}
		head += "Changes #" + itoa(f.Follows) + ", which has shipped.\n"
	}
	if f.Jira != "" {
		head += "Jira: " + f.Jira + "\n"
	}
	if len(f.Mocks) > 0 {
		head += MocksBlock(f.SliceID, f.Mocks)
	}
	return head + WhyHeading + f.Why + SpecHeading + f.Spec, nil
}

// SliceMarkerInfo is what a slice issue's marker says.
type SliceMarkerInfo struct {
	SliceID     string  `json:"slice_id"`
	Revision    int     `json:"revision"`
	Epic        int     `json:"epic"`
	Depends     []int   `json:"depends"`
	SpecSHA256  string  `json:"spec_sha256"`
	WhySHA256   string  `json:"why_sha256"`
	Follows     *int    `json:"follows"`
	Jira        *string `json:"jira"`
	MocksSHA256 string  `json:"mocks_sha256,omitempty"` // only a slice with design mocks
	Mocks       []Mock  `json:"mocks,omitempty"`
	Small       *Small  `json:"small,omitempty"` // only a small change
	Stage       string  `json:"stage,omitempty"` // 0.53.0: "proposed" or "adopted"; none for a slice marked ready
}

// SliceBody is a slice issue body read back.
type SliceBody struct {
	SliceMarkerInfo
	JiraInvalid bool `json:"jira_invalid"`
	// Intact is false when the body was changed after it was written; Why and Spec are given only when it is intact.
	Intact bool    `json:"intact"`
	Why    *string `json:"why"`
	Spec   *string `json:"spec"`
}

// ParseSliceBody is the marker of a slice issue's body, and the why and spec it holds when their SHA-256 match the
// marker. nil when the body does not open with a slice marker.
func ParseSliceBody(body string) *SliceBody {
	var result *SliceBody
	texts := []string{body}
	if normal := strings.ReplaceAll(body, "\r\n", "\n"); normal != body {
		texts = append(texts, normal)
	}
	for _, text := range texts {
		m := sliceMarkerRE.FindStringSubmatchIndex(text)
		if m == nil {
			continue
		}
		g := func(i int) string {
			if m[2*i] < 0 {
				return ""
			}
			return text[m[2*i]:m[2*i+1]]
		}
		rev, _ := strconv.Atoi(g(2))
		epic, _ := strconv.Atoi(g(3))
		depends := []int{}
		if g(4) != "none" {
			for _, part := range strings.Split(g(4), ",") {
				n, _ := strconv.Atoi(part[1:])
				depends = append(depends, n)
			}
		}
		info := SliceMarkerInfo{SliceID: g(1), Revision: rev, Epic: epic, Depends: depends, SpecSHA256: g(5), WhySHA256: g(6)}
		key := g(7)
		parsed := &SliceBody{SliceMarkerInfo: info}
		if key != "" && IsJiraKey(key) {
			parsed.Jira = &key
		}
		parsed.JiraInvalid = key != "" && !IsJiraKey(key)
		rest := text[m[1]:]
		parsed.Stage = g(13)
		if parsed.Stage != "" {
			// A proposal or an adopted slice: its own lead line, then its text (proposal.go).
			parsed.Why, parsed.Spec = stagedText(parsed.Stage, rest, parsed.WhySHA256, parsed.SpecSHA256)
			parsed.Intact = parsed.Why != nil
			result = parsed
			if parsed.Intact {
				break
			}
			continue
		}
		if small := smallFrom(g(9), g(10), g(11), g(12)); small != nil {
			parsed.Small = small
			if !IsSmallRecord(small) {
				rest = "(changed)"
			}
		}
		if f := followsRE.FindStringSubmatch(rest); f != nil {
			n, _ := strconv.Atoi(f[1])
			parsed.Follows = &n
			rest = rest[len(f[0]):]
		}
		if parsed.Jira != nil {
			line := "Jira: " + *parsed.Jira + "\n"
			if strings.HasPrefix(rest, line) {
				rest = rest[len(line):]
			} else {
				rest = "(changed)"
			}
		}
		if g(8) != "" {
			listed, after := readMocksBlock(parsed.SliceID, rest)
			parsed.MocksSHA256, parsed.Mocks, rest = g(8), listed, after
			if listed == nil || MocksSHA256(listed) != g(8) {
				rest = "(changed)"
			}
		}
		if strings.HasPrefix(rest, WhyHeading) {
			rest = rest[len(WhyHeading):]
			for at := strings.Index(rest, SpecHeading); at >= 0 && parsed.Why == nil; {
				why, spec := rest[:at], rest[at+len(SpecHeading):]
				// GitHub may drop a final newline; the spec is still the one approved.
				if SHA256Hex(why) == parsed.WhySHA256 && (SHA256Hex(spec) == parsed.SpecSHA256 || SHA256Hex(spec+"\n") == parsed.SpecSHA256) {
					if SHA256Hex(spec) != parsed.SpecSHA256 {
						spec += "\n"
					}
					parsed.Why, parsed.Spec = &why, &spec
					break
				}
				next := strings.Index(rest[at+1:], SpecHeading)
				if next < 0 {
					break
				}
				at += 1 + next
			}
		}
		parsed.Intact = parsed.Why != nil
		result = parsed
		if parsed.Intact {
			break
		}
	}
	return result
}

// ApprovalFields are what an approval comment names.
type ApprovalFields struct {
	SliceID     string
	Revision    int
	Login       string
	SpecSHA256  string
	WhySHA256   string
	Jira        string
	MocksSHA256 string
	Small       *Small
}

// ApprovalComment is the comment that records a product manager's approval of one revision of a slice. A Jira key is
// one of the approved fields: a body whose key is not the approved one is not accepted.
func ApprovalComment(f ApprovalFields) (string, error) {
	if !IsLogin(f.Login) || !SliceIDRE.MatchString(f.SliceID) {
		return "", errors.New("an approval names a slice, a revision and a GitHub account")
	}
	if !Hex64RE.MatchString(f.SpecSHA256) || !Hex64RE.MatchString(f.WhySHA256) {
		return "", errors.New("an approval carries SHA-256 digests")
	}
	if f.Jira != "" && !IsJiraKey(f.Jira) {
		return "", errors.New("a Jira key is in Jira's form, such as ABC-123")
	}
	if f.MocksSHA256 != "" && !Hex64RE.MatchString(f.MocksSHA256) {
		return "", errors.New("design mocks are named by a SHA-256 digest")
	}
	small, err := SmallSuffix(f.Small)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString("Approved in MACH Product Studio by " + f.Login + ": " + f.SliceID + ", revision " + itoa(f.Revision) + ".\n\n")
	b.WriteString("- Specification SHA-256: `" + f.SpecSHA256 + "`\n- Why SHA-256: `" + f.WhySHA256 + "`\n")
	if f.Jira != "" {
		b.WriteString("- Jira: `" + f.Jira + "`\n")
	}
	if f.MocksSHA256 != "" {
		b.WriteString("- Design mocks SHA-256: `" + f.MocksSHA256 + "`\n")
	}
	if f.Small != nil {
		b.WriteString(SmallLine(f.Small))
	}
	b.WriteString("\n<!-- mach:approval id=" + f.SliceID + " revision=" + itoa(f.Revision) + " by=" + f.Login +
		" spec-sha256=" + f.SpecSHA256 + " why-sha256=" + f.WhySHA256)
	if f.Jira != "" {
		b.WriteString(" jira=" + f.Jira)
	}
	if f.MocksSHA256 != "" {
		b.WriteString(" mocks=" + f.MocksSHA256)
	}
	b.WriteString(small + " -->")
	return b.String(), nil
}

// Approval is one approval marker found in a comment.
type Approval struct {
	SliceID     string `json:"slice_id"`
	Revision    int    `json:"revision"`
	By          string `json:"by"`
	SpecSHA256  string `json:"spec_sha256"`
	WhySHA256   string `json:"why_sha256"`
	Jira        string `json:"jira,omitempty"`
	MocksSHA256 string `json:"mocks_sha256,omitempty"`
	Small       *Small `json:"small,omitempty"`
}

// Approvals is every approval marker found in the bodies, in order.
func Approvals(bodies ...string) []Approval {
	var found []Approval
	for _, body := range bodies {
		for _, m := range approvalRE.FindAllStringSubmatch(body, -1) {
			rev, _ := strconv.Atoi(m[2])
			found = append(found, Approval{SliceID: m[1], Revision: rev, By: m[3], SpecSHA256: m[4], WhySHA256: m[5], Jira: m[6],
				MocksSHA256: m[7], Small: smallFrom(m[8], m[9], m[10], m[11])})
		}
	}
	return found
}
