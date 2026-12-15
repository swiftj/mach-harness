package rules

import (
	"errors"
	"regexp"
	"strconv"
	"strings"
)

var (
	productMarkerRE = regexp.MustCompile(`\A<!-- mach:(project|epic) id=([A-Za-z0-9-]{1,64}) -->\n`)
	epicTaskRE      = regexp.MustCompile(`\A- \[[ xX]\] #([0-9]{1,9}) SLICE-[0-9]{3,}\z`)
	ReleaseIDRE     = regexp.MustCompile(`\A[A-Za-z0-9][A-Za-z0-9._-]{0,79}\z`)
	CommitRE        = regexp.MustCompile(`\A[0-9a-f]{40}\z`)
	acceptanceRE    = regexp.MustCompile(`<!-- mach:acceptance epic=(EPIC-[0-9]{3,}) release=([A-Za-z0-9][A-Za-z0-9._-]{0,79}) commit=([0-9a-f]{40}) ` +
		`decision=(accepted|rejected) by=(` + LoginPattern + `) readiness-sha256=([0-9a-f]{64}) -->`)
	epicViewMarkerRE = regexp.MustCompile(`\A<!-- mach:epic-view v1 epic=(EPIC-[0-9]{3,}) commit=([0-9a-f]{40}) sha256=([0-9a-f]{64}) -->\n`)
)

// EpicTask is one slice in an epic's task list, where sub-issues are not available.
type EpicTask struct {
	Number  int
	SliceID string
	Shipped bool
}

// EpicIssueBody is an epic's body. tasks is given (withTasks) only where sub-issues are not available: the slices as a
// task list, in the product manager's order.
func EpicIssueBody(epicID string, criteria []string, tasks []EpicTask, withTasks bool) (string, error) {
	return EpicIssueBodyWith(epicID, criteria, "", "", tasks, withTasks)
}

// The headings of an epic's two optional answers (0.52.0), each followed by one line in the product manager's words.
const (
	EpicForHeading  = "## Who sees a difference"
	EpicDemoHeading = "## What will be demonstrated"
	epicAnswerLimit = 1000
)

// EpicIssueBodyWith is an epic's body with who sees a difference when it is done (forWho) and what will be
// demonstrated then (demo), each under its own heading after the criteria; "" leaves a heading out, so an epic
// without them is written exactly as before.
func EpicIssueBodyWith(epicID string, criteria []string, forWho, demo string, tasks []EpicTask, withTasks bool) (string, error) {
	if !EpicIDRE.MatchString(epicID) {
		return "", errors.New("not an epic ID")
	}
	lines := []string{"<!-- mach:epic id=" + epicID + " -->", "## Done when"}
	for _, c := range criteria {
		lines = append(lines, "- "+OneLine(c))
	}
	if text := OneLine(forWho); text != "" {
		lines = append(lines, "", EpicForHeading, text)
	}
	if text := OneLine(demo); text != "" {
		lines = append(lines, "", EpicDemoHeading, text)
	}
	if withTasks {
		lines = append(lines, "", "## Slices")
		for _, t := range tasks {
			if !IsIssueNumber(int64(t.Number)) || !SliceIDRE.MatchString(t.SliceID) {
				return "", errors.New("a task names an issue and a slice ID")
			}
			box := " "
			if t.Shipped {
				box = "x"
			}
			lines = append(lines, "- ["+box+"] #"+itoa(t.Number)+" "+t.SliceID)
		}
	}
	return strings.Join(lines, "\n") + "\n\nWritten by MACH Product Studio.\n", nil
}

// EpicAnswers are who sees a difference and what will be demonstrated, as an epic issue Product Studio wrote holds
// them, bounded; "" for one it does not hold.
func EpicAnswers(body string) (forWho, demo string) {
	if _, _, ok := ProductMarker(body); !ok {
		return "", ""
	}
	lines := strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n")
	for i := 0; i+1 < len(lines); i++ {
		switch lines[i] {
		case EpicForHeading:
			forWho = Bounded(lines[i+1], epicAnswerLimit, true)
		case EpicDemoHeading:
			demo = Bounded(lines[i+1], epicAnswerLimit, true)
		case "## Slices":
			return forWho, demo
		}
	}
	return forWho, demo
}

// ProductMarker is ("project", id) or ("epic", id) for a body Product Studio wrote; ok is false otherwise.
func ProductMarker(body string) (kind, id string, ok bool) {
	m := productMarkerRE.FindStringSubmatch(strings.ReplaceAll(body, "\r\n", "\n"))
	if m == nil {
		return "", "", false
	}
	return m[1], m[2], true
}

// EpicTasks are the slice issues an epic lists as its task list, in order.
func EpicTasks(body string) []int {
	text := strings.ReplaceAll(body, "\r\n", "\n")
	at := strings.Index(text, "\n## Slices\n")
	if at < 0 {
		return nil
	}
	var found []int
	for _, line := range strings.Split(text[at+len("\n## Slices\n"):], "\n") {
		m := epicTaskRE.FindStringSubmatch(line)
		if m == nil {
			break
		}
		n, _ := strconv.Atoi(m[1])
		if !containsInt(found, n) {
			found = append(found, n)
		}
	}
	return found
}

func containsInt(list []int, n int) bool {
	for _, item := range list {
		if item == n {
			return true
		}
	}
	return false
}

// EpicCriteria are the acceptance criteria an epic issue Product Studio wrote lists under "Done when", bounded.
func EpicCriteria(body string) []string {
	if _, _, ok := ProductMarker(body); !ok {
		return nil
	}
	lines := strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n")
	start := -1
	for i, line := range lines {
		if line == "## Done when" {
			start = i
			break
		}
	}
	if start < 0 {
		return nil
	}
	var found []string
	for _, line := range lines[start+1:] {
		if !strings.HasPrefix(line, "- ") {
			break
		}
		if text := Bounded(line[2:], TitleLimit, true); text != "" {
			found = append(found, text)
		}
	}
	return found
}

// AcceptanceComment is the comment that records product's decision on one release of one epic, bound to its commit
// and its readiness snapshot.
func AcceptanceComment(epicID, releaseID, commit, decision, login, readinessSHA256 string) (string, error) {
	if !EpicIDRE.MatchString(epicID) || !ReleaseIDRE.MatchString(releaseID) || !CommitRE.MatchString(commit) {
		return "", errors.New("an acceptance names an epic, a release and a full commit ID")
	}
	if decision != "accepted" && decision != "rejected" || !IsLogin(login) || !Hex64RE.MatchString(readinessSHA256) {
		return "", errors.New("an acceptance carries a decision, a GitHub account and the snapshot's SHA-256")
	}
	return "Product decision recorded in MACH Product Studio by " + login + ": release " + releaseID + " at commit " + commit[:12] + " is " + decision + " for " + epicID + ".\n\n" +
		"- Readiness snapshot SHA-256: `" + readinessSHA256 + "`\n\n" +
		"<!-- mach:acceptance epic=" + epicID + " release=" + releaseID + " commit=" + commit + " decision=" + decision + " by=" + login + " readiness-sha256=" + readinessSHA256 + " -->", nil
}

// ReleaseAcceptance is one acceptance comment for an epic's release, with why its author cannot count ("" when it
// may; the role is checked by the caller).
type ReleaseAcceptance struct {
	Decision        string `json:"decision"`
	By              string `json:"by"`
	ReadinessSHA256 string `json:"readiness_sha256"`
	At              string `json:"at"`
	Problem         string `json:"problem"`
}

// Acceptances is every acceptance comment for this epic, release and commit, in order.
func Acceptances(comments []Comment, epicID, releaseID, commit string) []ReleaseAcceptance {
	found := []ReleaseAcceptance{}
	for _, c := range comments {
		for _, m := range acceptanceRE.FindAllStringSubmatch(c.Body, -1) {
			if m[1] != epicID || m[2] != releaseID || m[3] != commit {
				continue
			}
			problem := ""
			if c.Login != m[5] || c.App || c.Type != "User" {
				problem = "it was not written by the account it names"
			} else if !Unedited(c) {
				problem = "it was edited after it was written"
			}
			found = append(found, ReleaseAcceptance{Decision: m[4], By: m[5], ReadinessSHA256: m[6], At: c.CreatedAt, Problem: problem})
		}
	}
	return found
}

// The epic's current view: one comment on an epic's issue, written by the Factory each time a slice of that epic
// ships. The Factory finds its own comment by this marker and the account it runs as, and edits it in place; it never
// touches another comment. Nothing reads it as a decision.

const (
	EpicViewHeading = "## How this epic works today"
	EpicViewLead    = "Compiled by the MACH Factory from the slices of this epic that have shipped. The slices are the authority; " +
		"this comment is replaced each time a slice of this epic ships."
	epicViewCut  = "_This view was cut to fit in one comment. Run `/mach current %s` for all of it._"
	epicViewRoom = 1024
)

// EpicViewLimit is how long the compiled view may be for the whole comment to fit GitHub's limit.
func EpicViewLimit() int { return IssueBodyLimit - epicViewRoom }

// EpicViewComment is the Factory's comment holding an epic's current view, at most limit characters. The view is
// cleaned again and made unable to open a hidden comment, mention anyone or link an issue; one too long is cut at a
// line with a plain note.
func EpicViewComment(epicID, commit, view string, limit int) (string, error) {
	if !EpicIDRE.MatchString(epicID) || !CommitRE.MatchString(commit) {
		return "", errors.New("an epic view names an EPIC-ID and a full commit")
	}
	text := strings.ReplaceAll(CleanText(view), "<", "&lt;")
	text = strings.Trim(Unlinked(text), "\n")
	head := EpicViewHeading + "\n\n" + EpicViewLead + "\n\n"
	markerLength := Runes("<!-- mach:epic-view v1 epic=" + epicID + " commit=" + commit + " sha256=" + strings.Repeat("0", 64) + " -->\n")
	note := "\n\n" + strings.Replace(epicViewCut, "%s", epicID, 1)
	room := limit - markerLength - Runes(head) - 1
	if Runes(text) > room {
		var kept []string
		used := 0
		for _, line := range strings.Split(text, "\n") {
			if used+Runes(line)+1+Runes(note) > room {
				break
			}
			kept = append(kept, line)
			used += Runes(line) + 1
		}
		text = strings.TrimRight(strings.Join(kept, "\n"), "\n") + note
	}
	body := head + text + "\n"
	return "<!-- mach:epic-view v1 epic=" + epicID + " commit=" + commit + " sha256=" + SHA256Hex(body) + " -->\n" + body, nil
}

// EpicViewMark is the marker of a comment holding an epic's current view.
type EpicViewMark struct {
	EpicID string `json:"epic_id"`
	Commit string `json:"commit"`
	SHA256 string `json:"sha256"`
	Intact bool   `json:"intact"`
}

// EpicViewMarker reads the marker of a comment holding an epic's current view; nil when it has none.
func EpicViewMarker(body string) *EpicViewMark {
	body = strings.ReplaceAll(body, "\r\n", "\n")
	m := epicViewMarkerRE.FindStringSubmatch(body)
	if m == nil {
		return nil
	}
	return &EpicViewMark{EpicID: m[1], Commit: m[2], SHA256: m[3], Intact: SHA256Hex(body[len(m[0]):]) == m[3]}
}
