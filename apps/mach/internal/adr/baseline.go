package adr

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"mach/internal/config"
	"mach/internal/gitx"
	"mach/internal/store"
)

// IsUnattended reports whether this runs inside a supervised Factory execution, where a person's acts are refused.
func IsUnattended(env func(string) string) bool { return env(ExecutionEnv) != "" }

// The required baseline: no ticket is planned or built until, for every topic in adr.required_topics (the six below
// unless a project says otherwise), an ADR is accepted, committed on the main branch and names topic:<name>. An ADR
// may decide that a topic does not apply; that covers it too. An empty list is a project's explicit choice to require
// nothing. factory-tuning tickets change only rule files and are never held by it.

// DefaultTopics are the default required topics, in order, each with the one line every place shows for it.
var DefaultTopics = []struct{ Name, Description string }{
	{"language", "Language and runtime: the programming languages the code is written in, and the runtime versions it runs on."},
	{"framework", "Framework and application type: the frameworks the code is built on, and what the application is: a website, a service, a library or a command-line tool."},
	{"storage", "Data storage: where and how the application keeps its data, or that it keeps none."},
	{"testing", "Testing approach: the test runner, which tests are written (unit, integration, end to end), and where they live."},
	{"deployment", "Deployment environment: where the application runs, and how a change gets there."},
	{"coding-standards", "Coding standards: the linter, formatter, type checking and conventions the code follows."},
}

const (
	AddedTopic          = "A topic this project added to adr.required_topics in .factory/config.json."
	BaselineExemptLabel = "factory-tuning"
	// BaselineCommand drafts the baseline.
	BaselineCommand = "/mach adr baseline"
)

// RenumberCommand is the command that gives an ADR file the next free number.
func RenumberCommand(name string) string { return "/mach adr renumber " + name }

// DescribeTopic is a topic's one line.
func DescribeTopic(topic string) string {
	for _, t := range DefaultTopics {
		if t.Name == topic {
			return t.Description
		}
	}
	return AddedTopic
}

// TopicLabel is a few words for a topic: the start of its description, or "added by this project".
func TopicLabel(topic string) string {
	for _, t := range DefaultTopics {
		if t.Name == topic {
			head, _, _ := strings.Cut(t.Description, ":")
			return strings.ToLower(head)
		}
	}
	return "added by this project"
}

// RequiredTopics is the topics a project requires, and the problems with its setting. An entry that is not a topic
// word stays required (no ADR can cover it) until it is fixed.
func RequiredTopics(c config.ADR) ([]string, []string) {
	topics := []string{}
	var problems []string
	for _, item := range c.RequiredTopics {
		name := cut(item, 40)
		if !topicRE.MatchString(item) {
			problems = append(problems, fmt.Sprintf("adr.required_topics names %q, which is not a topic (one lowercase word, or words joined by '-'); "+
				"no ADR can cover it until the setting is fixed.", name))
		}
		if !slices.Contains(topics, name) {
			topics = append(topics, name)
		}
	}
	return topics, problems
}

// TopicCoverage is one required topic and the ADRs that cover it.
type TopicCoverage struct {
	Topic       string   `json:"topic"`
	Description string   `json:"description"`
	CoveredBy   []string `json:"covered_by"`
	Files       []string `json:"files"`
}

// Coverage is which required topics an accepted ADR committed on the main branch covers, and which are missing.
type Coverage struct {
	Required    []string        `json:"required"`
	Topics      []TopicCoverage `json:"topics"`
	Missing     []string        `json:"missing"`
	Covered     bool            `json:"covered"`
	Commit      *string         `json:"commit"`
	Dir         string          `json:"dir"`
	Problems    []string        `json:"problems"`
	ADRProblems []string        `json:"adr_problems"`
}

// CoverageOf judges coverage from a listing (MainListing): a malformed ADR covers nothing; neither does a file only in
// the working tree, except in a project with no commit yet, where the working tree stands in for the main branch.
func CoverageOf(c config.ADR, l Listing) Coverage {
	topics, problems := RequiredTopics(c)
	cov := Coverage{Required: topics, Topics: []TopicCoverage{}, Missing: []string{}, Commit: l.Commit, Dir: l.Dir,
		Problems: orEmpty(problems), ADRProblems: orEmpty(l.Problems)}
	for _, topic := range topics {
		row := TopicCoverage{Topic: topic, Description: DescribeTopic(topic), CoveredBy: []string{}, Files: []string{}}
		for _, r := range l.ADRs {
			if r.Binding && slices.Contains(r.AppliesTo, "topic:"+topic) {
				row.CoveredBy = append(row.CoveredBy, r.IDText())
				row.Files = append(row.Files, r.File)
			}
		}
		if len(row.CoveredBy) == 0 {
			cov.Missing = append(cov.Missing, topic)
		}
		cov.Topics = append(cov.Topics, row)
	}
	cov.Covered = len(cov.Missing) == 0
	return cov
}

// CoverageAt reads the main branch (at commit, or HEAD) and judges coverage.
func CoverageAt(ctx context.Context, project string, c config.ADR, commit string) (Coverage, error) {
	l, err := MainListing(ctx, project, c, commit)
	if err != nil {
		return Coverage{}, err
	}
	return CoverageOf(c, l), nil
}

// Stop is why no ticket may be planned yet.
type Stop struct {
	Missing  []string `json:"missing"`
	Reason   string   `json:"reason"`
	Command  string   `json:"command"`
	Problems []string `json:"problems"`
}

// BaselineStop is why no ticket with these labels may be planned yet; nil when the baseline is covered or the ticket
// is a factory-tuning one.
func BaselineStop(ctx context.Context, project string, c config.ADR, labels []string) (*Stop, error) {
	if slices.Contains(labels, BaselineExemptLabel) {
		return nil, nil
	}
	found, err := CoverageAt(ctx, project, c, "")
	if err != nil || found.Covered {
		return nil, err
	}
	var named []string
	for _, topic := range found.Missing {
		named = append(named, fmt.Sprintf("%s (%s)", topic, TopicLabel(topic)))
	}
	reason := fmt.Sprintf("The project's basic technical decisions are not all written down as accepted ADRs on the main branch. Missing: %s. "+
		"No ticket is planned or built until they are, so the factory never guesses the stack. "+
		"Draft them with %s: MACH reads the repository and any technical documents the engineer already has, then an "+
		"engineer corrects, accepts and commits them by pull request.", strings.Join(named, "; "), BaselineCommand)
	return &Stop{Missing: found.Missing, Reason: reason, Command: BaselineCommand, Problems: found.Problems}, nil
}

func orEmpty[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

// ---------------------------------------------------------------- writing a new ADR

// Draft is what a new ADR says. Empty sections carry a template comment, which the plan check refuses.
type Draft struct {
	Title        string
	AppliesTo    []string
	Context      string
	Options      []string
	Decision     string
	Consequences []string
	Date         time.Time // the day it is written
	// Evidence and OpenPoints are what an ADR drafted from the repository was read from, and what it did not show.
	Evidence   []string
	OpenPoints []string
	// Diagram is Mermaid source the caller has checked (DiagramProblems); it is drawn under the decision.
	Diagram string
	// Serves are the technical needs it serves, each as TN-NN@revision, checked by the caller.
	Serves []string
}

// OpenPointsMark leads the list of a draft's open points.
const OpenPointsMark = "Open points (not evidenced in the repository"

// Render is a MADR file with status proposed.
func Render(d Draft) string {
	header := []string{"---", "status: proposed", "date: " + d.Date.UTC().Format("2006-01-02")}
	if len(d.AppliesTo) > 0 {
		header = append(header, "applies-to:")
		for _, item := range d.AppliesTo {
			header = append(header, "  - "+item)
		}
	}
	if len(d.Serves) > 0 {
		header = append(header, "serves: "+strings.Join(d.Serves, ", "))
	}
	header = append(header, "---")
	block := func(text, hint string) string {
		if text = strings.TrimSpace(text); text != "" {
			return text
		}
		return "<!-- " + hint + " -->"
	}
	items := func(values []string, hint string) string {
		var out []string
		for _, v := range values {
			if v = strings.Join(strings.Fields(v), " "); v != "" {
				out = append(out, "- "+v)
			}
		}
		if len(out) == 0 {
			return "<!-- " + hint + " -->"
		}
		return strings.Join(out, "\n")
	}
	body := []string{"# " + strings.Join(strings.Fields(d.Title), " "), "",
		"## Context and Problem Statement", "", block(d.Context, "What needs deciding, and why now. Two or three sentences."), "",
		"## Considered Options", "", items(d.Options, "One line per option, the chosen one included."), "",
		"## Decision Outcome", "", block(d.Decision, "Chosen option, and why it was chosen over the others."), ""}
	if strings.TrimSpace(d.Diagram) != "" {
		body = append(body, "```mermaid", strings.Trim(d.Diagram, "\n"), "```", "")
	}
	body = append(body, "### Consequences", "", items(d.Consequences, "Good, because ... / Bad, because ..."), "")
	if len(d.Evidence) > 0 || len(d.OpenPoints) > 0 {
		body = append(body, "## More Information", "")
		if len(d.Evidence) > 0 {
			body = append(body, "Evidence in the repository, read when this was drafted:", "", items(d.Evidence, ""), "")
		}
		if len(d.OpenPoints) > 0 {
			body = append(body, OpenPointsMark+"; an engineer settles each before accepting):", "", items(d.OpenPoints, ""), "")
		}
	}
	return strings.Join(header, "\n") + "\n\n" + strings.Join(body, "\n")
}

// Slug is a title as the words of a file name.
func Slug(title string) string {
	text := strings.Trim(nonSlugRE.ReplaceAllString(strings.ToLower(title), "-"), "-")
	text = strings.TrimRight(cut(text, 60), "-")
	if text == "" {
		return "decision"
	}
	return text
}

var (
	nonSlugRE  = regexp.MustCompile(`[^a-z0-9]+`)
	leadingNum = regexp.MustCompile(`^(\d+)`)
)

// sharedNames are the ADR file names on the shared repository as this checkout last fetched it: origin's branches and
// any pull-request refs fetched. It reads refs only and never fetches, so it is as fresh as the last fetch.
func sharedNames(ctx context.Context, project, folder string) []string {
	repo := gitx.At(project)
	refs, err := repo.Lines(ctx, "for-each-ref", "--format=%(refname)", "refs/remotes/origin", "refs/pull")
	if err != nil {
		return nil
	}
	var names []string
	for _, ref := range refs {
		if strings.HasSuffix(ref, "/HEAD") {
			continue
		}
		res, err := repo.Run(ctx, "ls-tree", "-z", "--name-only", ref+":"+folder)
		if err != nil || !res.OK() {
			continue
		}
		for _, base := range strings.Split(res.Stdout, "\x00") {
			if strings.HasSuffix(base, ".md") {
				names = append(names, folder+"/"+base)
			}
		}
	}
	return names
}

// NextNumber is the next free ADR number: above every number on the main branch, in the project's own folder, on
// every ticket's working copy, and on the shared repository as last fetched, so two proposals on one machine never
// take one number, and two engineers rarely do.
func NextNumber(ctx context.Context, project string, c config.ADR) (int, error) {
	folder, _ := FolderOf(c)
	main, err := MainListing(ctx, project, c, "")
	if err != nil {
		return 0, err
	}
	var names []string
	for name := range main.Files {
		names = append(names, name)
	}
	for name := range FilesOnDisk(project, folder) {
		names = append(names, name)
	}
	names = append(names, sharedNames(ctx, project, folder)...)
	tickets := store.In(project).Tickets()
	if entries, err := os.ReadDir(tickets); err == nil {
		for _, e := range entries {
			work := filepath.Join(tickets, e.Name(), "repo")
			if info, err := os.Stat(work); err == nil && info.IsDir() {
				for name := range FilesOnDisk(work, folder) {
					names = append(names, name)
				}
			}
		}
	}
	most := 0
	for _, name := range names {
		if m := leadingNum.FindString(name[strings.LastIndex(name, "/")+1:]); m != "" {
			if n, err := strconv.Atoi(m); err == nil && n > most {
				most = n
			}
		}
	}
	return most + 1, nil
}

// Renumbered is what Renumber changed.
type Renumbered struct {
	From              Named    `json:"from"`
	To                Named    `json:"to"`
	ReferencesChanged []string `json:"references_changed"`
	CheckByHand       []string `json:"check_by_hand"`
}

// Named is an ADR by its ID and file.
type Named struct {
	ID   string `json:"id"`
	File string `json:"file"`
}

// Renumber gives the ADR file name (in the project's own folder) the next free number: the file is renamed, its own
// ADR-NNNN mentions changed, and every reference to it in the other ADRs and the overview. It writes files only and
// never commits.
//
// A reference by file name always means this file and is changed. A bare ADR-NNNN in another file is changed only
// when no other ADR in the folder has that number; when one does, the reference cannot be told apart, so it is left
// and listed. In the overview, the table row with this ADR's title and the marker entry with its digest are changed.
func Renumber(ctx context.Context, project string, c config.ADR, name string) (Renumbered, error) {
	folder, setting := FolderOf(c)
	if setting != "" {
		return Renumbered{}, fail("adr-setting", setting)
	}
	name = strings.TrimPrefix(strings.TrimSpace(name), "./")
	if !strings.Contains(name, "/") {
		name = folder + "/" + name
	}
	base := name[strings.LastIndex(name, "/")+1:]
	m := fileRE.FindStringSubmatch(base)
	if m == nil || !directlyIn(name, folder) {
		return Renumbered{}, fail("adr-not-in-folder", fmt.Sprintf("%s is not an ADR file directly in %s (NNNN-title.md). Nothing was changed.", name, folder))
	}
	path := filepath.Join(project, filepath.FromSlash(name))
	if info, err := os.Lstat(path); err != nil || !info.Mode().IsRegular() {
		return Renumbered{}, fail("adr-not-here", fmt.Sprintf("%s is not in this checkout. Pull the main branch, or switch to the branch that has it, "+
			"then run this again. Nothing was changed.", name))
	}
	disk := FilesOnDisk(project, folder)
	number, err := NextNumber(ctx, project, c)
	if err != nil {
		return Renumbered{}, err
	}
	old, _ := strconv.Atoi(m[1])
	oldID, newID := fmt.Sprintf("ADR-%04d", old), fmt.Sprintf("ADR-%04d", number)
	newBase := fmt.Sprintf("%04d-%s.md", number, m[2])
	newName := folder + "/" + newBase
	if _, err := os.Lstat(filepath.Join(project, filepath.FromSlash(newName))); err == nil {
		return Renumbered{}, fail("adr-exists", newName+" already exists. Nothing was changed.")
	}
	shared := false
	for other := range disk {
		if om := fileRE.FindStringSubmatch(other[strings.LastIndex(other, "/")+1:]); other != name && om != nil && om[1] == m[1] {
			shared = true
		}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return Renumbered{}, err
	}
	text := string(data)
	record := Parse(text, name)
	bare := regexp.MustCompile(`\b` + regexp.QuoteMeta(oldID) + `\b`)
	others := map[string]string{}
	for other, content := range disk {
		if other != name {
			others[other] = content
		}
	}
	overviewName, _ := OverviewOf(c)
	overviewPath := filepath.Join(project, filepath.FromSlash(overviewName))
	if info, err := os.Lstat(overviewPath); err == nil && info.Mode().IsRegular() {
		if data, err := os.ReadFile(overviewPath); err == nil {
			others[overviewName] = strings.ToValidUTF8(string(data), "�")
		}
	}
	writes := map[string]string{}
	done := Renumbered{From: Named{oldID, name}, To: Named{newID, newName}, ReferencesChanged: []string{}, CheckByHand: []string{}}
	for _, other := range sortedKeys(others) {
		content := others[other]
		updated := replaceFileRef(content, base, newBase)
		if other == overviewName {
			updated = strings.ReplaceAll(updated, " "+oldID+"@"+record.Digest[:16], " "+newID+"@"+record.Digest[:16])
			if record.Title != nil {
				row := regexp.MustCompile(`(\| )` + regexp.QuoteMeta(oldID) + `( \| ` + regexp.QuoteMeta(tableCell(*record.Title, 160)) + ` \|)`)
				updated = row.ReplaceAllString(updated, "${1}"+newID+"${2}")
			}
		}
		if !shared {
			updated = bare.ReplaceAllLiteralString(updated, newID)
		} else if bare.MatchString(updated) {
			done.CheckByHand = append(done.CheckByHand, other)
		}
		if updated != content {
			writes[other] = updated
		}
	}
	if err := store.WriteFile(filepath.Join(project, filepath.FromSlash(newName)), []byte(bare.ReplaceAllLiteralString(replaceFileRef(text, base, newBase), newID)), 0o644); err != nil {
		return Renumbered{}, err
	}
	if err := os.Remove(path); err != nil {
		return Renumbered{}, err
	}
	for _, other := range sortedKeys(writes) {
		if err := store.WriteFile(filepath.Join(project, filepath.FromSlash(other)), []byte(writes[other]), 0o644); err != nil {
			return Renumbered{}, err
		}
		done.ReferencesChanged = append(done.ReferencesChanged, other)
	}
	return done, nil
}

// replaceFileRef replaces every mention of the file name base that is not part of a longer name.
func replaceFileRef(text, base, with string) string {
	isNameChar := func(r rune) bool {
		return r == '_' || r == '.' || r == '-' || r < 128 && (unicode.IsLetter(r) || unicode.IsDigit(r))
	}
	var b strings.Builder
	for {
		i := strings.Index(text, base)
		if i < 0 {
			b.WriteString(text)
			return b.String()
		}
		before, after := rune(0), rune(0)
		if i > 0 {
			before = []rune(text[:i])[len([]rune(text[:i]))-1]
		}
		if rest := text[i+len(base):]; rest != "" {
			after = []rune(rest)[0]
		}
		b.WriteString(text[:i])
		if (i == 0 || !isNameChar(before)) && (after == 0 || !isNameChar(after)) {
			b.WriteString(with)
		} else {
			b.WriteString(base)
		}
		text = text[i+len(base):]
	}
}

// ---------------------------------------------------------------- accepting, and settling a draft's open points

// AcceptText is an ADR's text accepted by a person: its status set to accepted and, when the header names no
// decision-makers, the person added as one. Refused for a file that is not ready to accept.
func AcceptText(text, by string) (string, error) {
	r := Parse(text, "docs/adr/0000-x.md")
	if problems := readProblems(r); len(problems) > 0 {
		return "", fail("adr-unreadable", "it cannot be read: "+strings.Join(first(problems, 3), "; "))
	}
	if r.StatusText() != "proposed" {
		return "", fail("adr-not-proposed", fmt.Sprintf("it is %s, not proposed; only a proposed ADR is accepted here", r.StatusText()))
	}
	if strings.Contains(text, OpenPointsMark) {
		return "", fail("adr-open-points", fmt.Sprintf("it still lists %d open point(s): settle each one first (adr settle, or the baseline interview)", len(OpenPoints(text))))
	}
	if strings.Contains(text, "<!--") {
		return "", fail("adr-template-comment", "it still holds a template comment: fill in that section, or remove it, first")
	}
	if strings.Contains(text, "## Decision Outcome") {
		if parts, err := DecisionPartsOf(text); err == nil && parts.Decision == "" {
			return "", fail("adr-decision-empty", "its decision is empty: a required topic is never covered by points left undecided alone; state what is decided first")
		}
	}
	accepted, err := SetStatus(text, "accepted")
	if err != nil {
		return "", err
	}
	fields, _, _ := FrontMatter(accepted)
	if _, ok := fields["decision-makers"]; !ok {
		name := strings.Join(strings.Fields(strings.Map(func(r rune) rune {
			if unicode.IsPrint(r) {
				return r
			}
			return -1
		}, by)), " ")
		name = strings.TrimLeft(cut(name, 80), "[-'\"# ")
		if name == "" {
			return "", fail("adr-by-missing", "--by must name the person who accepts it")
		}
		all := strings.Split(accepted, "\n")
		for i := 1; i < len(all); i++ {
			if strings.HasPrefix(all[i], "status:") {
				all = slices.Insert(all, i+1, "decision-makers: "+name)
				break
			}
		}
		accepted = strings.Join(all, "\n")
	}
	return accepted, nil
}

// readProblems are a record's problems other than its file name (a text checked before it has one).
func readProblems(r *Record) []string {
	var out []string
	for _, p := range r.Problems {
		if !strings.HasPrefix(p, "the file name") {
			out = append(out, p)
		}
	}
	return out
}

func first(s []string, n int) []string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

const (
	SettledMark    = "Settled with the engineer:"
	NotDecidedMark = "Not decided here (the engineer chose to leave these open; a plan that needs one proposes its own decision):"
	AnswerLimit    = 1000
)

func oneLine(text string, limit int) string {
	clean := strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) || r == '\t' || r == '\n' {
			return r
		}
		return -1
	}, text)
	return cut(strings.Join(strings.Fields(clean), " "), limit)
}

// listAfter is the line of a list's lead-in sentence (-1 for none) and the lines of its '- ' items, after at most one
// blank line.
func listAfter(all []string, mark string, start, end int) (int, []int) {
	at := -1
	for i := start; i < end; i++ {
		if strings.HasPrefix(all[i], mark) {
			at = i
			break
		}
	}
	if at < 0 {
		return -1, nil
	}
	var items []int
	i := at + 1
	if i < end && strings.TrimSpace(all[i]) == "" {
		i++
	}
	for ; i < end && strings.HasPrefix(all[i], "- "); i++ {
		items = append(items, i)
	}
	return at, items
}

// OpenPoints are the open points a drafted ADR still lists, in order (point 1 first).
func OpenPoints(text string) []string {
	all := strings.Split(text, "\n")
	_, items := listAfter(all, OpenPointsMark, 0, len(all))
	points := []string{}
	for _, i := range items {
		points = append(points, strings.TrimSpace(all[i][2:]))
	}
	return points
}

// DecisionParts is '## Decision Outcome' read as the decision itself, the points settled with the engineer and those
// not decided; Start is the heading's line and End the line its text ends before (its first '### ').
type DecisionParts struct {
	Decision   string   `json:"decision"`
	Settled    []string `json:"settled"`
	NotDecided []string `json:"not_decided"`
	Start      int      `json:"start"`
	End        int      `json:"end"`
}

var levelOneTwo = regexp.MustCompile(`^#{1,2}\s`)

// DecisionPartsOf reads a decision's parts; refused when the text has no '## Decision Outcome'.
func DecisionPartsOf(text string) (DecisionParts, error) {
	all := strings.Split(text, "\n")
	start := slices.IndexFunc(all, func(l string) bool { return strings.TrimSpace(l) == "## Decision Outcome" })
	if start < 0 {
		return DecisionParts{}, fail("adr-unreadable", "it has no '## Decision Outcome' section")
	}
	end := len(all)
	for i := start + 1; i < len(all); i++ {
		if levelOneTwo.MatchString(all[i]) {
			end = i
			break
		}
	}
	for i := start + 1; i < end; i++ {
		if strings.HasPrefix(all[i], "### ") {
			end = i
			break
		}
	}
	settledAt, settled := listAfter(all, SettledMark, start, end)
	notAt, notDecided := listAfter(all, NotDecidedMark, start, end)
	stop := end
	for _, at := range []int{settledAt, notAt} {
		if at >= 0 && at < stop {
			stop = at
		}
	}
	p := DecisionParts{Decision: strings.TrimSpace(strings.Join(all[start+1:stop], "\n")), Settled: []string{}, NotDecided: []string{}, Start: start, End: end}
	for _, i := range settled {
		p.Settled = append(p.Settled, all[i][2:])
	}
	for _, i := range notDecided {
		p.NotDecided = append(p.NotDecided, all[i][2:])
	}
	return p, nil
}

// Settlement is one open point's answer.
type Settlement struct {
	Point      int    // 1 for the first open point
	Answer     string // the engineer's answer, or with NotDecided their reason
	Decision   string // when not "", replaces the decision's own text
	NotDecided bool   // record the point as not decided here, on the engineer's word
}

var (
	emptyMoreInfo = regexp.MustCompile(`\n## More Information\n`)
	manyBlank     = regexp.MustCompile(`\n{3,}`)
)

// Settle is a proposed ADR with one open point settled: the point leaves the open list, and "point: answer" joins the
// decision (or the not-decided list). It returns the new text and the point.
func Settle(text string, s Settlement) (string, string, error) {
	r := Parse(text, "docs/adr/0000-x.md")
	if problems := readProblems(r); len(problems) > 0 {
		return "", "", fail("adr-unreadable", "it cannot be read: "+strings.Join(first(problems, 3), "; "))
	}
	if r.StatusText() != "proposed" {
		return "", "", fail("adr-not-proposed", fmt.Sprintf("it is %s, not proposed; only a proposed ADR's open points are settled here", r.StatusText()))
	}
	answer := oneLine(s.Answer, AnswerLimit)
	if len([]rune(answer)) < 2 {
		return "", "", fail("adr-answer-missing", "--answer must give the engineer's answer (or, with --not-decided, their reason)")
	}
	all := strings.Split(text, "\n")
	mark, items := listAfter(all, OpenPointsMark, 0, len(all))
	if len(items) == 0 {
		return "", "", fail("adr-no-open-points", "it has no open points left")
	}
	if s.Point < 1 || s.Point > len(items) {
		return "", "", fail("adr-no-such-point", fmt.Sprintf("it has no open point %d; its open points are 1 to %d", s.Point, len(items)))
	}
	point := strings.TrimSpace(all[items[s.Point-1]][2:])
	// 1. The point leaves the open list; the list and its lead-in go once it is empty.
	drop := map[int]bool{items[s.Point-1]: true}
	if len(items) == 1 {
		drop[mark] = true
		if mark+1 < len(all) && strings.TrimSpace(all[mark+1]) == "" {
			drop[mark+1] = true
		}
	}
	var kept []string
	for i, line := range all {
		if !drop[i] {
			kept = append(kept, line)
		}
	}
	// 2. The answer joins the decision, which is written again as one block: the decision, then the two lists.
	parts, err := DecisionPartsOf(strings.Join(kept, "\n"))
	if err != nil {
		return "", "", err
	}
	own := parts.Decision
	if s.Decision != "" {
		if own = oneLine(s.Decision, AnswerLimit); len([]rune(own)) < 10 {
			return "", "", fail("adr-decision-short", "--decision must state the revised decision in a sentence")
		}
	}
	entry := oneLine(point, 300) + ": " + answer
	settled, undecided := parts.Settled, parts.NotDecided
	if s.NotDecided {
		undecided = append(undecided, entry)
	} else {
		settled = append(settled, entry)
	}
	block := []string{"", own, ""}
	if len(settled) > 0 {
		block = append(block, SettledMark, "")
		for _, item := range settled {
			block = append(block, "- "+item)
		}
		block = append(block, "")
	}
	if len(undecided) > 0 {
		block = append(block, NotDecidedMark, "")
		for _, item := range undecided {
			block = append(block, "- "+item)
		}
		block = append(block, "")
	}
	out := append(append(append([]string{}, kept[:parts.Start+1]...), block...), kept[parts.End:]...)
	// 3. A More Information section left with nothing in it goes too.
	text = dropEmptyMoreInfo(strings.Join(out, "\n"))
	text = strings.TrimRight(manyBlank.ReplaceAllString(text, "\n\n"), "\n") + "\n"
	return text, point, nil
}

// dropEmptyMoreInfo removes a '## More Information' heading followed only by blank space before the next '## '
// heading or the end.
func dropEmptyMoreInfo(text string) string {
	for from := 0; ; {
		loc := emptyMoreInfo.FindStringIndex(text[from:])
		if loc == nil {
			return text
		}
		start, j := from+loc[0], from+loc[1]
		k := j
		for k < len(text) && unicode.IsSpace(rune(text[k])) {
			k++
		}
		switch {
		case k == len(text):
			return text[:start] + "\n"
		case k-1 >= j && text[k-1] == '\n' && strings.HasPrefix(text[k:], "## "):
			text = text[:start] + "\n" + text[k-1:]
			from = start + 1
		default:
			from = j - 1
		}
	}
}
