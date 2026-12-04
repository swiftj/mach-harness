package rules

import (
	"encoding/json/jsontext"
	"regexp"
	"strconv"
	"strings"
)

// A technical need is what the product requires of whatever is built, said without technology. Published the same
// way as the principles. The kinds answered "nothing to say" travel with the needs; they are a note about the
// interview, outside the hash, which binds the needs themselves.

type Need struct {
	NeedID    string  `json:"need_id"`
	Kind      string  `json:"kind"`
	Statement string  `json:"statement"`
	Why       string  `json:"why"`
	Status    string  `json:"status"`
	Revision  int     `json:"revision"`
	SaidBy    *string `json:"said_by,omitempty"` // a given only: who said it
	SaidOn    *string `json:"said_on,omitempty"` // a given only: when, as a date
}

var NeedKinds = []string{"people", "data", "connections", "never", "priority", "given"}

const (
	NeedsLimit  = 60
	saidByLimit = 100
)

var (
	needIDRE        = regexp.MustCompile(`\ATN-[0-9]{2,}\z`)
	saidOnRE        = regexp.MustCompile(`\A[0-9]{4}-(?:0[1-9]|1[0-2])-(?:0[1-9]|[12][0-9]|3[01])\z`)
	needHeadRE      = regexp.MustCompile(`\A- \*\*(TN-[0-9]{2,})\*\* \(([a-z]+), revision ([0-9]{1,6}), (active|retired)\)\z`)
	needStatementRE = regexp.MustCompile(`\A  - Statement: (\S.*)\z`)
	needWhyRE       = regexp.MustCompile(`\A  - Why: (\S.*)\z`)
	needSaidRE      = regexp.MustCompile(`\A  - Said by: (\S.*), on ([0-9]{4}-[0-9]{2}-[0-9]{2})\z`)
	needsNoneRE     = regexp.MustCompile(`\ANothing to say: ([a-z]+(?:, [a-z]+)*)\.\z`)
	markMarks       = []string{"<<<", ">>>", "<!--", "-->"}
)

func hasMark(s string) bool {
	for _, m := range markMarks {
		if strings.Contains(s, m) {
			return true
		}
	}
	return false
}

// NeedProblems says why a list of technical needs is not in the shape Product Studio writes.
func NeedProblems(items []Need) []string {
	var problems []string
	if len(items) > NeedsLimit {
		problems = append(problems, "there are more than "+itoa(NeedsLimit)+" needs")
	}
	seen := map[string]bool{}
	for at, n := range items {
		given := n.Kind == "given"
		if given != (n.SaidBy != nil) || given != (n.SaidOn != nil) {
			fields := "need_id, kind, statement, why, status, revision"
			if given {
				fields += ", said_by, said_on"
			}
			problems = append(problems, "need "+itoa(at+1)+" does not have exactly the fields "+fields)
			continue
		}
		if !needIDRE.MatchString(n.NeedID) || seen[n.NeedID] {
			problems = append(problems, "need "+itoa(at+1)+" has no usable ID, or one used twice")
			continue
		}
		seen[n.NeedID] = true
		if !contains(NeedKinds, n.Kind) {
			problems = append(problems, n.NeedID+"'s kind must be one of "+strings.Join(NeedKinds, ", "))
		}
		if (n.Status != "active" && n.Status != "retired") || n.Revision < 1 || n.Revision >= 1_000_000 {
			problems = append(problems, n.NeedID+" needs a status (active or retired) and a revision of 1 or more")
		}
		if !oneLineText(n.Statement, 400) {
			problems = append(problems, n.NeedID+"'s statement must be one line of text, at most 400 characters")
		}
		if !oneLineText(n.Why, 300) {
			problems = append(problems, n.NeedID+"'s why must be one line of text, at most 300 characters")
		}
		if given {
			if !oneLineText(*n.SaidBy, saidByLimit) {
				problems = append(problems, n.NeedID+"'s said_by must be one line of text, at most "+itoa(saidByLimit)+" characters")
			}
			if !saidOnRE.MatchString(*n.SaidOn) {
				problems = append(problems, n.NeedID+"'s said_on must be a date, such as 2026-11-21")
			}
		}
		if hasMark(n.Statement) || hasMark(n.Why) || n.SaidBy != nil && hasMark(*n.SaidBy) {
			problems = append(problems, n.NeedID+"'s text must not contain markers")
		}
	}
	return problems
}

// NeedsNoneProblems says why the kinds answered "nothing to say" are not in the shape Product Studio writes: distinct
// kinds in the fixed order, none of them holding an active need.
func NeedsNoneProblems(items []Need, none []string) []string {
	var ordered []string
	for _, k := range NeedKinds {
		if contains(none, k) {
			ordered = append(ordered, k)
		}
	}
	if len(ordered) != len(none) {
		return []string{"the kinds with nothing to say must be distinct kinds, in the order " + strings.Join(NeedKinds, ", ")}
	}
	for i := range none {
		if none[i] != ordered[i] {
			return []string{"the kinds with nothing to say must be distinct kinds, in the order " + strings.Join(NeedKinds, ", ")}
		}
	}
	var problems []string
	for _, kind := range none {
		for _, n := range items {
			if n.Kind == kind && n.Status == "active" {
				problems = append(problems, kind+" has an active need, so it is not 'nothing to say'")
				break
			}
		}
	}
	return problems
}

func needObj(n Need) obj {
	o := obj{"need_id": n.NeedID, "kind": n.Kind, "statement": n.Statement, "why": n.Why, "status": n.Status, "revision": n.Revision}
	if n.SaidBy != nil {
		o["said_by"] = *n.SaidBy
	}
	if n.SaidOn != nil {
		o["said_on"] = *n.SaidOn
	}
	return o
}

// NeedsCanonical is the needs as one canonical JSON text, sorted by ID: what their SHA-256 is taken over.
func NeedsCanonical(items []Need) string {
	sorted := sortByID(items, func(n Need) string { return n.NeedID })
	list := make([]any, len(sorted))
	for i, n := range sorted {
		list[i] = needObj(n)
	}
	return compactJSON(list)
}

func decodeNeeds(v jsontext.Value) ([]Need, bool) {
	arr := Array(v)
	if arr == nil && Kind(v) != '[' {
		return nil, false
	}
	items := []Need{}
	for _, item := range arr {
		keys := []string{"need_id", "kind", "statement", "why", "status", "revision"}
		if r := Object(item); r != nil && r.S("kind") == "given" {
			keys = append(keys, "said_by", "said_on")
		}
		r, ok := exactKeys(item, keys...)
		if !ok {
			return nil, false
		}
		n := Need{}
		var oks [6]bool
		n.NeedID, oks[0] = r.Str("need_id")
		n.Kind, oks[1] = r.Str("kind")
		n.Statement, oks[2] = r.Str("statement")
		n.Why, oks[3] = r.Str("why")
		n.Status, oks[4] = r.Str("status")
		rev, rok := r.Int("revision")
		n.Revision, oks[5] = int(rev), rok
		for _, ok := range oks {
			if !ok {
				return nil, false
			}
		}
		if n.Kind == "given" {
			by, bok := r.Str("said_by")
			on, ook := r.Str("said_on")
			if !bok || !ook {
				return nil, false
			}
			n.SaidBy, n.SaidOn = &by, &on
		}
		items = append(items, n)
	}
	return items, true
}

// Needs is the published set of technical needs.
var Needs = newSet(PublishedSet[Need]{
	Name: "needs", Heading: "## Technical needs", Words: "Technical needs", Short: "Needs",
	problems:  NeedProblems,
	canonical: NeedsCanonical,
	sorted:    func(items []Need) []Need { return sortByID(items, func(n Need) string { return n.NeedID }) },
	itemLines: func(n Need) []string {
		lines := []string{"- **" + n.NeedID + "** (" + n.Kind + ", revision " + itoa(n.Revision) + ", " + n.Status + ")",
			"  - Statement: " + n.Statement, "  - Why: " + n.Why}
		if n.Kind == "given" && n.SaidBy != nil && n.SaidOn != nil {
			lines = append(lines, "  - Said by: "+*n.SaidBy+", on "+*n.SaidOn)
		}
		return lines
	},
	readItem: func(lines []string, i int) (Need, int, bool) {
		if i+2 >= len(lines) {
			return Need{}, 0, false
		}
		head, statement, why := needHeadRE.FindStringSubmatch(lines[i]), needStatementRE.FindStringSubmatch(lines[i+1]), needWhyRE.FindStringSubmatch(lines[i+2])
		if head == nil || statement == nil || why == nil {
			return Need{}, 0, false
		}
		rev, _ := strconv.Atoi(head[3])
		n := Need{NeedID: head[1], Kind: head[2], Statement: statement[1], Why: why[1], Status: head[4], Revision: rev}
		if i+3 < len(lines) && n.Kind == "given" {
			if said := needSaidRE.FindStringSubmatch(lines[i+3]); said != nil {
				n.SaidBy, n.SaidOn = &said[1], &said[2]
				return n, 4, true
			}
		}
		return n, 3, true
	},
	decode: decodeNeeds,
	extraLines: func(none []string) []string {
		if len(none) == 0 {
			return nil
		}
		return []string{"Nothing to say: " + strings.Join(none, ", ") + ".", ""}
	},
	readExtra: func(lines []string, i int) ([]string, int) {
		if i >= len(lines) {
			return []string{}, i
		}
		m := needsNoneRE.FindStringSubmatch(lines[i])
		if m == nil {
			return []string{}, i
		}
		if i+1 < len(lines) && lines[i+1] == "" {
			return strings.Split(m[1], ", "), i + 2
		}
		return strings.Split(m[1], ", "), i + 1
	},
	extraProblems: NeedsNoneProblems,
})

func NeedsSHA256(items []Need) string { return Needs.SHA256(items) }

// NeedsSection is the fixed section of the project's body that holds the published technical needs.
func NeedsSection(revision int, items []Need, none []string) (string, error) {
	if none == nil {
		none = []string{}
	}
	return Needs.Section(revision, items, none)
}

// NeedsRead is the needs section of a project body read back.
type NeedsRead struct {
	Revision int      `json:"revision"`
	SHA256   string   `json:"sha256"`
	Needs    []Need   `json:"needs"`
	None     []string `json:"none"`
	Intact   bool     `json:"intact"`
}

func ParseNeedsSection(body string) *NeedsRead {
	p := Needs.Parse(body)
	if p == nil {
		return nil
	}
	return &NeedsRead{Revision: p.Revision, SHA256: p.SHA256, Needs: p.Items, None: p.Extra, Intact: p.Intact}
}

func NeedsApprovalComment(revision int, login, sha256 string) (string, error) {
	return Needs.ApprovalComment(revision, login, sha256)
}

// NeedsFolder is the folder form of the needs checked.
type NeedsFolder struct {
	State    string   `json:"state"`
	Reason   string   `json:"reason"`
	Revision *int     `json:"revision"`
	SHA256   *string  `json:"sha256"`
	Needs    []Need   `json:"needs"`
	None     []string `json:"none"`
}

// NeedsFolderCheck checks product/ready/NEEDS/needs.json.
func NeedsFolderCheck(record jsontext.Value) NeedsFolder {
	r := Needs.FolderCheck(record, "needs", "none")
	return NeedsFolder{State: r.State, Reason: r.Reason, Revision: r.Revision, SHA256: r.SHA256, Needs: r.Items, None: r.Extra}
}
