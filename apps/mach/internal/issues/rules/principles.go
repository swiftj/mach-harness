package rules

import (
	"encoding/json/jsontext"
	"errors"
	"regexp"
	"strconv"
	"strings"
)

// A product principle is one sentence that must hold in every slice.

type Principle struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Statement string `json:"statement"`
	Reason    string `json:"reason"`
	Status    string `json:"status"` // "active" or "retired"
	Revision  int    `json:"revision"`
}

const PrinciplesLimit = 60 // principles in one project, retired ones included

var (
	principleIDRE        = regexp.MustCompile(`\APP-[0-9]{2,}\z`)
	principleHeadRE      = regexp.MustCompile(`\A- \*\*(PP-[0-9]{2,}): (\S.*)\*\* \(revision ([0-9]{1,6}), (active|retired)\)\z`)
	principleStatementRE = regexp.MustCompile(`\A  - Statement: (\S.*)\z`)
	principleReasonRE    = regexp.MustCompile(`\A  - Why: (\S.*)\z`)
	principleLimits      = []struct {
		name  string
		get   func(Principle) string
		limit int
	}{{"title", func(p Principle) string { return p.Title }, 100}, {"statement", func(p Principle) string { return p.Statement }, 300},
		{"reason", func(p Principle) string { return p.Reason }, 300}}
)

// PrinciplesNotAccepted says why the principles do not count, by the problem's name.
var PrinciplesNotAccepted = map[string]string{
	"none":            "No product principles are published on the project's issue.",
	"no_project":      "The project's issue was not found: no open issue carries mach:project and a project marker.",
	"several":         "More than one open issue carries mach:project and a project marker, so it is not clear which holds the principles.",
	"edited":          "Not accepted: the principles on the project's issue were changed after they were approved.",
	"no_approval":     "Not accepted: there is no approval comment for this revision of the principles by the account it names.",
	"approval_edited": "Not accepted: the approval comment was edited after it was written.",
	"no_role":         "Not accepted: the approval was written by an account without the triage, write, maintain or admin role on this repository.",
	"unconfirmed":     "Not accepted: the role of the account that approved the principles could not be confirmed.",
}

// PrincipleProblems says why a list of principles is not in the shape Product Studio writes.
func PrincipleProblems(items []Principle) []string {
	var problems []string
	if len(items) > PrinciplesLimit {
		problems = append(problems, "there are more than "+itoa(PrinciplesLimit)+" principles")
	}
	seen := map[string]bool{}
	for at, p := range items {
		if !principleIDRE.MatchString(p.ID) || seen[p.ID] {
			problems = append(problems, "principle "+itoa(at+1)+" has no usable ID, or one used twice")
			continue
		}
		seen[p.ID] = true
		if (p.Status != "active" && p.Status != "retired") || p.Revision < 1 || p.Revision >= 1_000_000 {
			problems = append(problems, p.ID+" needs a status (active or retired) and a revision of 1 or more")
		}
		for _, l := range principleLimits {
			if !oneLineText(l.get(p), l.limit) {
				problems = append(problems, p.ID+"'s "+l.name+" must be one line of text, at most "+itoa(l.limit)+" characters")
			}
		}
		if strings.ContainsAny(p.Statement, "\"“”") || strings.Contains(p.Statement, "<<<") || strings.Contains(p.Statement, ">>>") || strings.Contains(p.Statement, "<!--") {
			problems = append(problems, p.ID+"'s statement must not contain double quotation marks or markers")
		}
		if strings.Contains(p.Title, "**") || strings.Contains(p.Title, "<<<") || strings.Contains(p.Title, ">>>") || strings.Contains(p.Title, "<!--") {
			problems = append(problems, p.ID+"'s title must not contain ** or markers")
		}
	}
	return problems
}

func principleObj(p Principle) obj {
	return obj{"id": p.ID, "title": p.Title, "statement": p.Statement, "reason": p.Reason, "status": p.Status, "revision": p.Revision}
}

// PrinciplesCanonical is the principles as one canonical JSON text, sorted by ID: what their SHA-256 is taken over.
func PrinciplesCanonical(items []Principle) string {
	sorted := sortByID(items, func(p Principle) string { return p.ID })
	list := make([]any, len(sorted))
	for i, p := range sorted {
		list[i] = principleObj(p)
	}
	return compactJSON(list)
}

func decodePrinciples(v jsontext.Value) ([]Principle, bool) {
	arr := Array(v)
	if arr == nil && Kind(v) != '[' {
		return nil, false
	}
	items := []Principle{}
	for _, item := range arr {
		r, ok := exactKeys(item, "id", "title", "statement", "reason", "status", "revision")
		if !ok {
			return nil, false
		}
		p := Principle{}
		var oks [6]bool
		p.ID, oks[0] = r.Str("id")
		p.Title, oks[1] = r.Str("title")
		p.Statement, oks[2] = r.Str("statement")
		p.Reason, oks[3] = r.Str("reason")
		p.Status, oks[4] = r.Str("status")
		rev, rok := r.Int("revision")
		p.Revision, oks[5] = int(rev), rok
		for _, ok := range oks {
			if !ok {
				return nil, false
			}
		}
		items = append(items, p)
	}
	return items, true
}

// Principles is the published set of product principles.
var Principles = newSet(PublishedSet[Principle]{
	Name: "principles", Heading: "## Product principles", Words: "Product principles", Short: "Principles",
	problems:  PrincipleProblems,
	canonical: PrinciplesCanonical,
	sorted:    func(items []Principle) []Principle { return sortByID(items, func(p Principle) string { return p.ID }) },
	itemLines: func(p Principle) []string {
		return []string{"- **" + p.ID + ": " + p.Title + "** (revision " + itoa(p.Revision) + ", " + p.Status + ")",
			"  - Statement: " + p.Statement, "  - Why: " + p.Reason}
	},
	readItem: func(lines []string, i int) (Principle, int, bool) {
		if i+2 >= len(lines) {
			return Principle{}, 0, false
		}
		head, statement, reason := principleHeadRE.FindStringSubmatch(lines[i]), principleStatementRE.FindStringSubmatch(lines[i+1]), principleReasonRE.FindStringSubmatch(lines[i+2])
		if head == nil || statement == nil || reason == nil {
			return Principle{}, 0, false
		}
		rev, _ := strconv.Atoi(head[3])
		return Principle{ID: head[1], Title: head[2], Statement: statement[1], Reason: reason[1], Status: head[4], Revision: rev}, 3, true
	},
	decode: decodePrinciples,
})

// PrinciplesSHA256 is the digest of the principles.
func PrinciplesSHA256(items []Principle) string { return Principles.SHA256(items) }

// PrinciplesSection is the fixed section of the project's body that holds the published principles.
func PrinciplesSection(revision int, items []Principle) (string, error) {
	return Principles.Section(revision, items, nil)
}

// PrinciplesRead is the principles section of a project body read back.
type PrinciplesRead struct {
	Revision   int         `json:"revision"`
	SHA256     string      `json:"sha256"`
	Principles []Principle `json:"principles"`
	Intact     bool        `json:"intact"`
}

// ParsePrinciplesSection reads the principles section of a project body; nil when it has none.
func ParsePrinciplesSection(body string) *PrinciplesRead {
	p := Principles.Parse(body)
	if p == nil {
		return nil
	}
	return &PrinciplesRead{Revision: p.Revision, SHA256: p.SHA256, Principles: p.Items, Intact: p.Intact}
}

// PrinciplesApprovalComment is the comment that records a product manager's approval of one revision of the principles.
func PrinciplesApprovalComment(revision int, login, sha256 string) (string, error) {
	return Principles.ApprovalComment(revision, login, sha256)
}

// PrinciplesApprovers are the accounts whose role the Factory must ask.
func PrinciplesApprovers(body string, comments []Comment) []string {
	return Principles.Approvers(body, comments)
}

// PrinciplesDecision is whether the principles on a project's issue count for the Factory.
type PrinciplesDecision struct {
	State         string      `json:"state"` // "accepted", "not_accepted" or "none"
	Reason        string      `json:"reason"`
	Revision      *int        `json:"revision"`
	SHA256        *string     `json:"sha256"`
	ApprovedBy    string      `json:"approved_by"`
	Principles    []Principle `json:"principles,omitzero"` // only when they count
	ProjectIssues []int       `json:"project_issues,omitzero"`
}

// PrinciplesAcceptance is whether the principles on a project's issue count for the Factory. roles maps each login
// from PrinciplesApprovers to its collaborator permission answer, nil when it could not be read. They count only when
// the section is intact and an unedited approval for exactly this revision and SHA-256 was written by the account it
// names, a person with the triage role or above. The principles are returned only when they count.
func PrinciplesAcceptance(body string, comments []Comment, roles map[string]*Permission) PrinciplesDecision {
	d := PrinciplesDecision{State: "not_accepted"}
	parsed := Principles.Parse(body)
	if parsed == nil {
		d.State, d.Reason = "none", PrinciplesNotAccepted["none"]
		return d
	}
	d.Revision, d.SHA256 = &parsed.Revision, &parsed.SHA256
	if !parsed.Intact {
		d.Reason = PrinciplesNotAccepted["edited"]
		return d
	}
	var named []Comment
	for _, c := range comments {
		if Principles.approves(c, parsed) && !c.App && c.Type == "User" {
			named = append(named, c)
		}
	}
	if len(named) == 0 {
		d.Reason = PrinciplesNotAccepted["no_approval"]
		return d
	}
	unedited := false
	for _, c := range named {
		unedited = unedited || Unedited(c)
	}
	if !unedited {
		d.Reason = PrinciplesNotAccepted["approval_edited"]
		return d
	}
	problem := "unconfirmed"
	for _, login := range Principles.Approvers(body, comments) {
		answer := roles[login]
		if RoleCounts(answer) {
			d.State, d.ApprovedBy, d.Principles = "accepted", login, parsed.Items
			return d
		}
		if answer != nil {
			problem = "no_role"
		}
	}
	d.Reason = PrinciplesNotAccepted[problem]
	return d
}

// PrinciplesFolder is the folder form of the principles checked.
type PrinciplesFolder struct {
	State      string      `json:"state"`
	Reason     string      `json:"reason"`
	Revision   *int        `json:"revision"`
	SHA256     *string     `json:"sha256"`
	Principles []Principle `json:"principles"`
}

// PrinciplesFolderCheck checks product/ready/PRINCIPLES/principles.json.
func PrinciplesFolderCheck(record jsontext.Value) PrinciplesFolder {
	r := Principles.FolderCheck(record, "principles", "")
	return PrinciplesFolder{State: r.State, Reason: r.Reason, Revision: r.Revision, SHA256: r.SHA256, Principles: r.Items}
}

// PublishedPrinciples is the principles as published on the project's issue.
type PublishedPrinciples struct {
	Revision   int
	Principles []Principle
}

// PublishedNeeds is the technical needs as published on the project's issue.
type PublishedNeeds struct {
	Revision int
	Needs    []Need
	None     []string
}

// ProjectIssueBody is the project's body. The principles and the needs are each written in their fixed section after
// the outcomes, the principles first. Without them the body is exactly what it was before either existed.
func ProjectIssueBody(projectID, vision string, outcomes []string, principles *PublishedPrinciples, needs *PublishedNeeds) (string, error) {
	if !ProjectIDRE.MatchString(projectID) {
		return "", errors.New("not a project ID")
	}
	lines := []string{"<!-- mach:project id=" + projectID + " -->", "## Vision", OneLine(vision), "", "## Outcomes"}
	for _, o := range outcomes {
		lines = append(lines, "- "+OneLine(o))
	}
	section := ""
	if principles != nil {
		s, err := PrinciplesSection(principles.Revision, principles.Principles)
		if err != nil {
			return "", err
		}
		section = "\n\n" + strings.TrimRight(s, "\n")
	}
	if needs != nil {
		s, err := NeedsSection(needs.Revision, needs.Needs, needs.None)
		if err != nil {
			return "", err
		}
		section += "\n\n" + strings.TrimRight(s, "\n")
	}
	return strings.Join(lines, "\n") + section + "\n\nWritten by MACH Product Studio.\n", nil
}
