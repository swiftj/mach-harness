package handoff

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"

	"mach/internal/issues/rules"
)

// The project's and epics' own text (M20), and the digests a slice's base is compared by. The digests are the very
// ones 0.38.1 stored in issues.json, so a workspace it left carries on: json.dumps of a list, ensure_ascii=False.

func oneLine(text string) string { return strings.Join(strings.Fields(text), " ") }

func anyList(items []string) []any {
	out := make([]any, len(items))
	for i, s := range items {
		out[i] = s
	}
	return out
}

// ProjectSHA is the project's own text (title, vision, outcomes) as its issue writes it; the principles and needs
// are not part of it.
func ProjectSHA(title, vision string, outcomes []string) string {
	lines := make([]string, len(outcomes))
	for i, o := range outcomes {
		lines[i] = oneLine(o)
	}
	return rules.PyListDigest("project", title, oneLine(vision), anyList(lines))
}

// EpicSHA is an epic's own text (title, acceptance criteria, and since 0.52.0 who sees a difference and what will be
// demonstrated); its task list is not part of it. The two answers enter only when one is given, so the digest of an
// epic without them is the one 0.38.1 stored.
func EpicSHA(title string, criteria []string, forWho, demo string) string {
	lines := make([]string, len(criteria))
	for i, c := range criteria {
		lines[i] = oneLine(c)
	}
	if oneLine(forWho) == "" && oneLine(demo) == "" {
		return rules.PyListDigest("epic", title, anyList(lines))
	}
	return rules.PyListDigest("epic", title, anyList(lines), oneLine(forWho), oneLine(demo))
}

// EpicTextSHA is EpicSHA of an epic's text as GitHub holds it.
func EpicTextSHA(t *Text) string { return EpicSHA(t.Title, t.AcceptanceCriteria, t.For, t.Demo) }

// BodyDigest is the SHA-256 of an issue's body as listed (line endings made one); nil when it has none.
func BodyDigest(body *string) *string {
	if body == nil {
		return nil
	}
	sum := sha256.Sum256([]byte(strings.ReplaceAll(*body, "\r\n", "\n")))
	s := hex.EncodeToString(sum[:])
	return &s
}

// RawSHA is the issue's title and body as read, for text not in MACH's form.
func RawSHA(title, body string) string {
	return "raw:" + rules.PyListDigest(title, strings.ReplaceAll(body, "\r\n", "\n"))
}

func bodyLines(body string) []string {
	return strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n")
}

// ParseProjectText is the project's name, vision and outcomes from its issue; nil when the text is not in the form
// MACH writes.
func ParseProjectText(title, body string) *Text {
	lines := bodyLines(body)
	if len(lines) < 6 || !strings.HasPrefix(lines[0], "<!-- mach:project id=") || lines[1] != "## Vision" || lines[3] != "" || lines[4] != "## Outcomes" {
		return nil
	}
	var outcomes []string
	for _, line := range lines[5:] {
		if !strings.HasPrefix(line, "- ") {
			break
		}
		outcomes = append(outcomes, line[2:])
	}
	if len(outcomes) == 0 {
		return nil
	}
	return &Text{Name: title, Vision: lines[2], Outcomes: outcomes}
}

// ParseEpicText is an epic's title and acceptance criteria from its issue; nil when not in the form MACH writes.
func ParseEpicText(title, body string) *Text {
	lines := bodyLines(body)
	if len(lines) < 2 || !strings.HasPrefix(lines[0], "<!-- mach:epic id=") || lines[1] != "## Done when" {
		return nil
	}
	criteria := []string{}
	for _, line := range lines[2:] {
		if !strings.HasPrefix(line, "- ") {
			break
		}
		criteria = append(criteria, line[2:])
	}
	forWho, demo := rules.EpicAnswers(body)
	return &Text{Title: title, AcceptanceCriteria: criteria, For: forWho, Demo: demo}
}

// textPlan is what to do with text on GitHub. same: GitHub already holds this workspace's text. take: GitHub's
// changed and nothing here waits to be written (or this workspace never saw it), so GitHub's is taken. write: only
// this workspace's changed, so it may replace GitHub's. changed: both changed, or GitHub's is not in MACH's form:
// nothing is written and the product manager chooses (reconcile).
func textPlan(seen *string, mine string, theirs *string, raw string) string {
	switch {
	case theirs != nil && *theirs == mine:
		return "same"
	case theirs != nil && (seen == nil || *seen == mine):
		return "take"
	case seen != nil && ((theirs != nil && *seen == *theirs) || *seen == raw):
		return "write"
	}
	return "changed"
}

// AgreedBase is a slice's base (RecordVersion): what this workspace and GitHub last agreed on. github defaults to the
// marker of an intact, approved version of exactly that text.
func AgreedBase(revision int, spec, why, mocks *string, github string) *Base {
	if github == "" {
		m := "-"
		if mocks != nil && *mocks != "" {
			m = *mocks
		}
		github = fmt.Sprintf("%d:%s:%s:%s:intact", revision, deref(spec), deref(why), m)
	}
	return &Base{Revision: revision, Spec: spec, Why: why, Mocks: mocks, GitHub: github}
}

// GitHubSig is what a slice issue holds, in one string to compare with a base: its marker when its text is the
// marked one, else (text changed after its approval) the body itself.
func GitHubSig(marker *rules.SliceBody, bodySHA *string) string {
	stage := ""
	if marker.Stage != "" {
		stage = ":" + marker.Stage // 0.53.0: a proposal is never the same as the version marked ready with its text
	}
	if marker.Intact {
		m := marker.MocksSHA256
		if m == "" {
			m = "-"
		}
		return fmt.Sprintf("%d:%s:%s:%s:intact", marker.Revision, marker.SpecSHA256, marker.WhySHA256, m) + stage
	}
	return strconv.Itoa(marker.Revision) + ":edited:" + deref(bodySHA) + stage
}

// RecordVersion is the one write of a slice version this workspace and GitHub agree on: marked ready here (on
// GitHub or to the folder), taken from GitHub, or settled by reconcile. Every path that agrees on a version comes
// through here, so none can leave the base behind.
func RecordVersion(e *Entry, agreed *Base, set func(e *Entry)) {
	if set != nil {
		set(e)
	}
	e.Base = agreed
	delete(e.Rest, "taken") // the earlier record of the same idea, for slices taken before the base existed
	e.Undecided = nil       // agreed now
}

// ---- words ----

// SeveralProjects is the warning for more than one open project issue: never a stop. MACH carries on with chosen
// (the oldest by default) and offers to close the others on the product manager's word.
func SeveralProjects(numbers []int, chosen int, why string, app bool) string {
	named := issueList(numbers[:len(numbers)-1]) + fmt.Sprintf(" and #%d", numbers[len(numbers)-1])
	if chosen == 0 {
		chosen = numbers[0]
	}
	if why == "" {
		why = "the oldest"
	}
	var others []int
	for _, n := range numbers {
		if n != chosen {
			others = append(others, n)
		}
	}
	listed := issueList(others)
	var closing string
	switch {
	case app && len(others) == 1:
		closing = "MACH can close it for you."
	case app:
		closing = "MACH can close them for you, one at a time."
	case len(others) == 1:
		closing = fmt.Sprintf("MACH can close %s for you (project close-issue %d).", listed, others[0])
	default:
		closing = fmt.Sprintf("MACH can close them for you, one at a time (project close-issue %d).", others[0])
	}
	return fmt.Sprintf("This repository has more than one project issue on GitHub (%s). A repository holds one project, so MACH used #%d, %s. "+
		"Closing %s changes nothing in your work: it leaves one project issue, and its text stays in its history. %s", named, chosen, why, listed, closing)
}

// DifferentProject is the refusal when the repository's project on GitHub is another one.
func DifferentProject(id string, number int) string {
	return fmt.Sprintf("Nothing was saved. This repository's project on GitHub is a different one (%s, #%d), so what you save "+
		"here would be read as part of that project. Connect this project to its own GitHub repository, then try again.", id, number)
}

func sliceLostWords(sliceID string, number, holder int, by *string) string {
	who := "another product manager's"
	if by != nil && *by != "" {
		who = "@" + *by + "'s"
	}
	return fmt.Sprintf("%s was marked ready at the same moment by someone else: %s issue #%d was made first and keeps the number. "+
		"MACH closed yours, #%d, before it was marked ready, so nothing reached the builders twice.", sliceID, who, holder, number)
}

func epicLostWords(epicID string, number, holder int) string {
	return fmt.Sprintf("%s was saved at the same moment by someone else, for a different epic: their issue #%d was made first and keeps the number. "+
		"MACH closed yours, #%d.", epicID, holder, number)
}

// TooLarge is the refusal for a slice too large for one issue.
func TooLarge(sliceID string, length, limit int) string {
	return fmt.Sprintf("%s is too large to save: with its why it is %s characters, and GitHub takes at most %s in one issue. "+
		"A slice of intent that large is not thin; split it into smaller slices.", sliceID, thousands(length), thousands(limit))
}

func thousands(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

func clashNote(c Clash, app bool) string {
	others := issueList(c.Others)
	switch c.Kind {
	case "project":
		used := c.Others[0]
		if c.Used != nil {
			used = *c.Used
		}
		why := "the oldest"
		if used != c.Others[0] {
			why = "the one this workspace already follows"
		}
		return SeveralProjects(c.Others, used, why, app)
	case "epic":
		return fmt.Sprintf("%s is held by more than one open issue on GitHub: #%d was made first, then %s. MACH reads #%d, the oldest, as %s; "+
			"slices under %s stay as they are, and closing %s changes nothing in your work.", deref(c.ID), deref(c.Kept), others, deref(c.Kept), deref(c.ID), others, others)
	}
	yours := map[string]string{
		"kept":   fmt.Sprintf(" Yours is #%d, which keeps the number.", deref(c.Kept)),
		"closed": " Yours was made later, so MACH closed it: mark it ready again, and MACH gives it the next free number.",
		"taken_by_builders": " Yours was made later, and the builders have already started on it, so MACH left it open: both are built, " +
			"and the merge of the builders' work settles which one stays.",
		"not_closed": " Yours was made later; MACH could not close it yet and tries again at the next refresh.",
	}[deref(c.Yours)]
	return fmt.Sprintf("%s is held by more than one open issue on GitHub: #%d was made first, then %s.%s", deref(c.ID), deref(c.Kept), others, yours)
}

// IssueURLs is each issue's address by its number (a string, as JSON keys are); empty without a repository.
func IssueURLs(repository string, numbers []int) map[string]string {
	out := map[string]string{}
	for _, n := range numbers {
		if url := IssueURL(repository, n); url != "" {
			out[strconv.Itoa(n)] = url
		}
	}
	return out
}
