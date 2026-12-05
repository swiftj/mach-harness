package observe

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"mach/internal/refusal"
	"mach/internal/store"
)

const (
	// TuningLabel is the label of the ticket that carries a report's rule proposals.
	TuningLabel  = "factory-tuning"
	maxProposals = 5
	slowPrefix   = "slow tests"
	// slowTicketKey: in filed.json, a report's name with this after it holds its slow-tests ticket.
	slowTicketKey = " slow tests"
)

var (
	requiredHeadings = []string{"Analyzed data", "Patterns", "Proposed changes", "Not proposed"}
	requiredFields   = []string{"Target", "Evidence", "Change"}
	ruleFiles        = []string{"REVIEW.md", "CLAUDE.md", "CLAUDE.local.md", "AGENTS.md"}
	referenceRE      = regexp.MustCompile(`(^|/)skills/[^/]+/references/[^/]`)
	fieldRE          = regexp.MustCompile(`^- \*\*([A-Za-z][A-Za-z ]*):\*\*\s*(.*)$`)
	fenceRE          = regexp.MustCompile("^\\s*(```|~~~)")
	quotedRE         = regexp.MustCompile("`([^`]+)`")
	// The secrets and dependency scan is never tuned by the observe station: a proposal that mentions it is refused.
	scanRE = regexp.MustCompile(`(?i)security\.scan|security_scan|scan_answers|not[-_ ]a[-_ ]secret|secrets?[- ](?:gate|scan(?:ner)?)|` +
		`dependenc(?:y|ies)[- ]scan|\bscan\.py\b|secret candidates?`)
)

type numbered struct {
	at   int
	line string
}

// outsideFences is the lines not inside a fenced code block, with their positions: quoted rule text is not structure.
func outsideFences(lines []string) []numbered {
	var kept []numbered
	fence := ""
	for i, line := range lines {
		m := fenceRE.FindStringSubmatch(line)
		switch {
		case m != nil && fence == "":
			fence = m[1]
		case m != nil && m[1] == fence:
			fence = ""
		case fence == "":
			kept = append(kept, numbered{i, line})
		}
	}
	return kept
}

type section struct {
	title string
	body  []string
}

// split cuts lines into sections at headings of exactly this level, ignoring fenced code.
func split(lines []string, level int) []section {
	heading := regexp.MustCompile(fmt.Sprintf(`^#{%d}\s+(.+?)\s*#*\s*$`, level))
	type start struct {
		at    int
		title string
	}
	var starts []start
	for _, n := range outsideFences(lines) {
		if m := heading.FindStringSubmatch(n.line); m != nil {
			starts = append(starts, start{n.at, m[1]})
		}
	}
	out := make([]section, len(starts))
	for i, s := range starts {
		end := len(lines)
		if i+1 < len(starts) {
			end = starts[i+1].at
		}
		out[i] = section{s.title, append([]string(nil), lines[s.at+1:end]...)}
	}
	return out
}

// sections is the level-2 sections by lower-case title; a title given twice runs on.
func sections(lines []string) map[string][]string {
	out := map[string][]string{}
	for _, s := range split(lines, 2) {
		k := strings.ToLower(s.title)
		out[k] = append(out[k], s.body...)
	}
	return out
}

// fields is the "- **Name:** value" lines of one proposal; a value runs on until the next field.
func fields(body []string) map[string]string {
	type mark struct {
		at          int
		name, value string
	}
	var marks []mark
	for _, n := range outsideFences(body) {
		if m := fieldRE.FindStringSubmatch(n.line); m != nil {
			marks = append(marks, mark{n.at, strings.ToLower(strings.TrimSpace(m[1])), m[2]})
		}
	}
	found := map[string]string{}
	for i, m := range marks {
		end := len(body)
		if i+1 < len(marks) {
			end = marks[i+1].at
		}
		if _, ok := found[m.name]; !ok {
			found[m.name] = strings.TrimSpace(strings.Join(append([]string{m.value}, body[m.at+1:end]...), "\n"))
		}
	}
	return found
}

// TargetPath is the file a Target line names: the first quoted name, else the first word.
func TargetPath(value string) string {
	name := ""
	if m := quotedRE.FindStringSubmatch(value); m != nil {
		name = m[1]
	} else if f := strings.Fields(value); len(f) > 0 {
		name = strings.TrimRight(f[0], ".,;:")
	}
	name = strings.TrimSpace(name)
	return strings.TrimPrefix(name, "./")
}

func safePath(name string) bool {
	if name == "" || strings.HasPrefix(name, "/") || strings.Contains(name, `\`) {
		return false
	}
	for _, p := range strings.Split(name, "/") {
		if p == "" || p == ".." {
			return false
		}
	}
	return true
}

// AllowedTarget reports whether a proposal may change a file: a rule file, a SKILL.md, or a file under a skill's
// references/.
func AllowedTarget(name string) bool {
	if !safePath(name) {
		return false
	}
	parts := strings.Split(name, "/")
	for _, f := range ruleFiles {
		if name == f {
			return true
		}
	}
	return parts[len(parts)-1] == "SKILL.md" || referenceRE.MatchString(name)
}

func idChar(c byte, dot bool) bool {
	return c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_' || c == '-' || dot && c == '.'
}

// cited is the tickets text names as whole IDs: "T-1" is not in "T-10", "XT-1", "T-1x" or "T-1.5", but is in "T-1.".
func cited(text string, tickets []string) []string {
	var found []string
	for _, t := range tickets {
		for from := 0; ; {
			i := strings.Index(text[from:], t)
			if i < 0 || t == "" {
				break
			}
			i += from
			end := i + len(t)
			before := i == 0 || !idChar(text[i-1], true)
			after := end == len(text) || !idChar(text[end], false) &&
				!(text[end] == '.' && end+1 < len(text) && (idChar(text[end+1], false) && text[end+1] != '_' && text[end+1] != '-'))
			if before && after {
				found = append(found, t)
				break
			}
			from = i + 1
		}
	}
	return found
}

// IsSlowProposal: a proposal titled "slow tests: <what>" asks for a ticket to make slow test files cheaper.
func IsSlowProposal(title string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(title)), slowPrefix+":")
}

// Proposal is one proposed change in a report.
type Proposal struct {
	Title  string `json:"title"`
	Target string `json:"target"`
	Body   string `json:"-"`
}

// CheckReport is every reason to refuse a report against the metrics, and the proposals found in it.
func CheckReport(text string, m *Metrics) (problems []string, proposals []Proposal) {
	lines := strings.Split(text, "\n")
	secs := sections(lines)
	for _, h := range requiredHeadings {
		if _, ok := secs[strings.ToLower(h)]; !ok {
			problems = append(problems, fmt.Sprintf("The report has no '## %s' heading.", h))
		}
	}
	tickets := append([]string(nil), m.Sample.TicketIDs...)
	sort.Strings(tickets)
	slow := map[string][]string{}
	for _, s := range m.SlowTests {
		slow[s.File] = s.Tickets
	}
	for _, s := range split(secs["proposed changes"], 3) {
		found := fields(s.body)
		for _, name := range requiredFields {
			if found[strings.ToLower(name)] == "" {
				problems = append(problems, fmt.Sprintf("Proposed change '%s' has no '- **%s:**' line, or the line is empty.", s.title, name))
			}
		}
		target := TargetPath(found["target"])
		p := Proposal{s.title, target, strings.TrimSpace(strings.Join(s.body, "\n"))}
		proposals = append(proposals, p)
		if IsSlowProposal(s.title) {
			listed, ok := slow[target]
			if found["target"] != "" && !ok {
				problems = append(problems, fmt.Sprintf("Proposed change '%s' is about slow tests but targets '%s', which is not a test file "+
					"listed under slow_tests in metrics.json. Target one of those files, or move the proposal under 'Not proposed'.", s.title, target))
			} else if found["evidence"] != "" && len(cited(found["evidence"], listed)) < 2 {
				problems = append(problems, fmt.Sprintf("Proposed change '%s' needs at least 2 of the tickets slow_tests lists for '%s' in its "+
					"Evidence line.", s.title, target))
			}
			continue
		}
		if found["target"] != "" && !AllowedTarget(target) {
			problems = append(problems, fmt.Sprintf("Proposed change '%s' targets '%s'. A proposal may only target REVIEW.md, CLAUDE.md, "+
				"AGENTS.md, a SKILL.md, or a file under a skill's references/; anything else is a person's decision and belongs under "+
				"'Not proposed'.", s.title, target))
		}
		if scanRE.MatchString(p.Body) {
			problems = append(problems, fmt.Sprintf("Proposed change '%s' concerns the security scan (the build station's secrets gate, "+
				"the review packet's security_scan, the security seat's scan answers or security.scan in the settings). Switching it off, "+
				"narrowing it or changing how it is answered is a person's decision; move it under 'Not proposed'.", s.title))
		}
		if found["evidence"] != "" {
			if n := len(cited(found["evidence"], tickets)); n < 2 {
				problems = append(problems, fmt.Sprintf("Proposed change '%s' cites %d ticket ID(s) from the analyzed sample in its Evidence "+
					"line; it needs at least 2. Only tickets listed in metrics.json under sample.ticket_ids count.", s.title, n))
			}
		}
	}
	if len(proposals) > maxProposals {
		problems = append(problems, fmt.Sprintf("The report proposes %d changes; the limit is %d. Keep the best supported and move the "+
			"rest under 'Not proposed'.", len(proposals), maxProposals))
	}
	if len(proposals) > 0 && !m.Sample.EnoughData {
		problems = append(problems, fmt.Sprintf("Only %d finished ticket(s) were analyzed (minimum %d): the report must propose nothing. "+
			"Write '- None.' under '## Proposed changes'.", m.Sample.TicketsAnalyzed, m.Sample.MinTickets))
	}
	return problems, proposals
}

// CurrentMetrics is the saved metrics and whether they still describe what runs.jsonl holds now. nil when there are none.
func CurrentMetrics(project string) (*Metrics, bool) {
	var m Metrics
	if err := store.Read(metricsPath(project), &m); err != nil || m.Sample.HistoryDepth < 1 {
		return nil, false
	}
	runs, _ := readRuns(project)
	return &m, digest(recent(runs, m.Sample.HistoryDepth)) == m.Sample.RunsSHA256
}

// Filed is what filing a report did.
type Filed struct {
	Status          string     `json:"status"` // FILED
	Report          string     `json:"report"`
	TicketsAnalyzed int        `json:"tickets_analyzed"`
	ProposedChanges int        `json:"proposed_changes"`
	ProposedTargets []string   `json:"proposed_targets"`
	Proposals       []Proposal `json:"proposals"`
	Next            string     `json:"next"`
}

func (f *Filed) Words() string { return "Filed " + f.Report + ".\n" + f.Next }

// LastPass is last-pass.json: when the last observe pass filed its report, and how many finished tickets were on record.
type LastPass struct {
	At              string     `json:"at"`
	RunsTotal       int        `json:"runs_total"`
	Report          string     `json:"report"`
	ProposedChanges int        `json:"proposed_changes"`
	Rest            store.Rest `json:"-"`
}

// FileReport checks the report at file against the current metrics and files it as observation-<date>.md, never over
// an earlier one. A draft.md in the observations folder is removed once filed: the filed copy is the record.
func FileReport(project, file string, now time.Time) (*Filed, error) {
	m, fresh := CurrentMetrics(project)
	if m == nil {
		return nil, refusal.New("no-metrics", "There are no readable metrics (.factory/observations/metrics.json).").
			Then("Run mach observe collect first.")
	}
	if !fresh {
		return nil, refusal.New("metrics-stale", "The metrics are out of date: a ticket finished since they were collected.").
			Then("Run mach observe collect again and check the report against the new numbers.")
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, usage("Cannot read the report file %s: %v", file, err)
	}
	text := string(data)
	problems, proposals := CheckReport(text, m)
	if len(problems) > 0 {
		return nil, refusal.New("report-refused", "The report was not filed.\n- "+strings.Join(problems, "\n- ")).
			Then("Fix the report and file it again. A proposal without the evidence moves under 'Not proposed'.")
	}
	if !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	dir := folder(project)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	var path string
	for n := 1; ; n++ {
		name := "observation-" + now.UTC().Format("20060102")
		if n > 1 {
			name += fmt.Sprintf("-%d", n)
		}
		path = filepath.Join(dir, name+".md")
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("filing the report: %w", err)
		}
		_, err = f.WriteString(text)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return nil, fmt.Errorf("filing the report: %w", err)
		}
		break
	}
	if err := store.Write(lastPassPath(project), &LastPass{At: store.Stamp(now), RunsTotal: nonEmptyLines(project),
		Report: filepath.Base(path), ProposedChanges: len(proposals)}); err != nil {
		return nil, err
	}
	if abs, err := filepath.Abs(file); err == nil && filepath.Base(abs) == "draft.md" && sameDir(filepath.Dir(abs), dir) {
		_ = os.Remove(abs)
	}
	out := &Filed{Status: "FILED", Report: path, TicketsAnalyzed: m.Sample.TicketsAnalyzed, ProposedChanges: len(proposals),
		ProposedTargets: []string{}, Proposals: []Proposal{}}
	for _, p := range proposals {
		out.ProposedTargets = append(out.ProposedTargets, p.Target)
		out.Proposals = append(out.Proposals, p)
	}
	out.Next = "Nothing was proposed, so there is nothing to file."
	if len(proposals) > 0 {
		out.Next = "Nothing has been changed. To put the proposals into the Factory, run mach observe file-ticket: it files one ticket " +
			"labelled '" + TuningLabel + "' that goes through the line like any other change."
	}
	return out, nil
}

func sameDir(a, b string) bool {
	ai, err1 := os.Stat(a)
	bi, err2 := os.Stat(b)
	return err1 == nil && err2 == nil && os.SameFile(ai, bi)
}

// Status is the latest metrics in short, whether they are up to date, and the reports filed so far.
type Status struct {
	Metrics *StatusMetrics `json:"metrics"`
	Reports []ReportFiled  `json:"reports"`
	Next    *string        `json:"next"`
}

type StatusMetrics struct {
	GeneratedAt  string                   `json:"generated_at"`
	UpToDate     bool                     `json:"up_to_date"`
	Sample       StatusSample             `json:"sample"`
	Scorecard    map[string]StatusMeasure `json:"scorecard"`
	Patterns     []StatusPattern          `json:"patterns"`
	BlockedCells []string                 `json:"blocked_cells"`
}

type StatusSample struct {
	TicketsAnalyzed       int        `json:"tickets_analyzed"`
	IDRange               *IDRange   `json:"id_range"`
	DateRange             *DateRange `json:"date_range"`
	SkippedMalformedLines int        `json:"skipped_malformed_lines"`
	EnoughData            bool       `json:"enough_data"`
}

type StatusMeasure struct {
	Value  *float64 `json:"value"`
	Target *string  `json:"target"`
	Met    *bool    `json:"met"`
}

type StatusPattern struct {
	Kind    string   `json:"kind"`
	Key     string   `json:"key"`
	Tickets []string `json:"tickets"`
}

type ReportFiled struct {
	File            string `json:"file"`
	ProposedChanges int    `json:"proposed_changes"`
}

func (s *Status) Words() string {
	var b strings.Builder
	if s.Metrics != nil {
		fmt.Fprintf(&b, "Metrics of %s: %d tickets analysed.\n", s.Metrics.GeneratedAt, s.Metrics.Sample.TicketsAnalyzed)
	}
	for _, r := range s.Reports {
		fmt.Fprintf(&b, "%s: %d proposed changes\n", r.File, r.ProposedChanges)
	}
	if s.Next != nil {
		b.WriteString(*s.Next)
	}
	return strings.TrimSpace(b.String())
}

// StatusOf reads the metrics and the filed reports; it changes nothing.
func StatusOf(project string) *Status {
	out := &Status{Reports: []ReportFiled{}}
	m, fresh := CurrentMetrics(project)
	if m != nil {
		sm := &StatusMetrics{GeneratedAt: m.GeneratedAt, UpToDate: fresh,
			Sample:    StatusSample{m.Sample.TicketsAnalyzed, m.Sample.IDRange, m.Sample.DateRange, m.Sample.SkippedMalformedLines, m.Sample.EnoughData},
			Scorecard: map[string]StatusMeasure{}, Patterns: []StatusPattern{}, BlockedCells: m.OpenCells.Blocked}
		if sm.BlockedCells == nil {
			sm.BlockedCells = []string{}
		}
		for name, e := range m.Scorecard {
			sm.Scorecard[name] = StatusMeasure{e.Value, e.Target, e.Met}
		}
		for _, p := range m.Patterns {
			sm.Patterns = append(sm.Patterns, StatusPattern{p.Kind, p.Key, p.Tickets})
		}
		out.Metrics = sm
	}
	paths, _ := filepath.Glob(filepath.Join(folder(project), "observation-*.md"))
	sort.Strings(paths)
	for _, p := range paths {
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		proposed := sections(strings.Split(string(data), "\n"))["proposed changes"]
		out.Reports = append(out.Reports, ReportFiled{p, len(split(proposed, 3))})
	}
	switch {
	case m == nil:
		next := "Run mach observe collect: there are no metrics yet."
		out.Next = &next
	case !fresh:
		next := "Run mach observe collect: the metrics are out of date."
		out.Next = &next
	}
	return out
}
