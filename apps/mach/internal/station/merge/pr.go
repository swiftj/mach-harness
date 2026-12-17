package merge

import (
	"encoding/json/v2"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"mach/internal/issues/rules"
	"mach/internal/proc"
	"mach/internal/station/merge/record"
	"mach/internal/work"
)

const (
	ghLimit           = 60 * time.Second
	maxPostAttempts   = 3
	maxPostedFindings = 60
	detailLimit       = 600
	titleLimit        = 200
	ruleLimit         = 120
)

var (
	seatRE        = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,39}$`)
	pathSegmentRE = regexp.MustCompile(`^[A-Za-z0-9._+-]{1,255}$`)
	hunkRE        = regexp.MustCompile(`^@@ -[0-9]+(?:,([0-9]+))? \+([0-9]+)(?:,([0-9]+))? @@`)
	remoteRE      = regexp.MustCompile(`^(?:[A-Za-z][A-Za-z0-9+.-]*://(?:[^@/\s]+@)?[^/\s]+/|[^@/\s:]+@[^:/\s]+:)([^/\s]+/[^/\s]+?)(?:\.git)?/?$`)
	prURLRE       = regexp.MustCompile(`^https://[A-Za-z0-9.-]+(?::[0-9]{1,5})?/([A-Za-z0-9._-]+/[A-Za-z0-9._-]+)/pull/([0-9]{1,9})$`)
	foundPRRE     = regexp.MustCompile(`https?://\S+/pull/\d+`)
	impacts       = []string{"critical", "high", "medium", "low"}
)

// gh runs gh in the project's own folder, with a time limit. A hung or missing gh comes back as a failed result.
func (j *job) gh(stdin *string, args ...string) proc.Result {
	return ghIn(j.c, j.t.Project, stdin, args...)
}

// inert is one line of text from the ticket made safe for a pull request: printable, bounded, linking no issue.
func inert(v any, limit int) string {
	s := ""
	switch x := v.(type) {
	case string:
		s = x
	case record.V:
		s = x.Text()
	case nil:
	default:
		s = record.Of(v).Text()
	}
	r := []rune(s)
	r = r[:min(len(r), limit*4)]
	for i, c := range r {
		if !unicode.IsPrint(c) {
			r[i] = ' '
		}
	}
	s = strings.Join(strings.Fields(string(r)), " ")
	if rs := []rune(s); len(rs) > limit {
		s = strings.TrimRight(string(rs[:limit-1]), " ") + "…"
	}
	return record.Unlink(s)
}

// plainPath reports whether a path is a plain relative path inside the repository.
func plainPath(v string) bool {
	if v == "" || len(v) > 400 {
		return false
	}
	parts := strings.Split(v, "/")
	for _, p := range parts {
		if p == "" || p == "." || p == ".." || !pathSegmentRE.MatchString(p) {
			return false
		}
	}
	return parts[0] != ".git"
}

// originRepository is owner/name of the origin remote as configured, or "".
func (j *job) originRepository() string {
	m := remoteRE.FindStringSubmatch(out(j.c, j.t.Project, "config", "--get", "remote.origin.url"))
	if m == nil || !rules.IsRepository(m[1]) {
		return ""
	}
	return m[1]
}

// refsLine is "Refs #<n>" for a slice whose issue is in this repository, "Refs owner/name#<n>" otherwise; "" when
// the ticket names no valid slice issue. Never a closing keyword: the Factory closes a slice's issue itself once the
// merge is seen on the integration branch.
func (j *job) refsLine() string {
	issue := j.info.Get("product").Get("issue")
	repository, okR := issue.Get("repository").Str()
	n, okN := issue.Get("number").Any().(float64)
	if !okR || !okN || n != float64(int64(n)) || !rules.IsRepository(repository) || !rules.IsIssueNumber(int64(n)) {
		return ""
	}
	if here := j.originRepository(); here != "" && strings.EqualFold(here, repository) {
		return fmt.Sprintf("Refs #%d", int64(n))
	}
	return fmt.Sprintf("Refs %s#%d", repository, int64(n))
}

func (j *job) prTitle() string {
	small := ""
	if record.SmallChangeWords(j.info) == "a small change" {
		small = " (small change)"
	}
	what := j.info.Get("title")
	if !what.Truthy() {
		what = j.info.Get("slice_id")
	}
	name := what.Text()
	if !what.Truthy() {
		name = "change"
	}
	title := inert(fmt.Sprintf("%s%s: %s%s", j.t.ID, small, name, j.againWords()), 240)
	if j.jira != "" {
		return j.jira + " " + title
	}
	return title
}

// prBody is the pull request's description. Every section is bounded; should the whole still pass bodyLimit, the
// reviewer's guide drops its file lists.
func (j *job) prBody() string {
	body := j.prBodyWith(false)
	if len(body) > bodyLimit {
		body = j.prBodyWith(true)
	}
	return body
}

func (j *job) prBodyWith(briefGuide bool) string {
	checks := j.summary.Get("checks")
	passed := 0
	for _, k := range checks.Keys() {
		if checks.Get(k).Get("result").S() == "pass" {
			passed++
		}
	}
	evidence := len(j.summary.Get("evidence_files").Objects())
	ticket := "**Ticket:** " + inert(j.t.ID, 200)
	if small := record.SmallChangeWords(j.info); small != "" {
		ticket += ", " + inert(small, 300)
	}
	risk := "**Risk tier:** " + inert(j.info.Get("risk"), 200)
	if j.jira != "" {
		risk += "  \n**Jira:** " + j.jiraText()
	}
	status := j.summary.Get("status")
	statusText := "unknown"
	if !status.Null() {
		statusText = inert(status, 200)
	}
	votes := j.decision.Get("votes")
	var vs []string
	for _, seat := range sortedKeys(votes) {
		vs = append(vs, inert(seat, 40)+" "+inert(votes.Get(seat), 20))
	}
	// The project's advisory seats (0.52.0) are not among the votes: shown after them, marked.
	for _, extra := range j.decision.Get("extra_seats").Objects() {
		if !extra.Get("advisory").Truthy() {
			continue
		}
		vote := extra.Get("vote").S()
		if vote == "" || vote == "NONE" {
			vote = "no vote"
		}
		vs = append(vs, inert(extra.Get("seat"), 40)+" "+inert(vote, 20)+" (advisory)")
	}
	blockers := j.decision.Get("blockers")
	blockersText := "0"
	if !blockers.Null() {
		blockersText = inert(blockers, 200)
	}
	human := "No person's approval was required for this ticket."
	if h := j.decision.Get("human_approval"); h.Truthy() {
		by := h.Get("by")
		if !h.Obj() {
			by = h
		}
		human = "Approved by a person: " + inert(by, 200) + "."
	}
	lines := []string{ticket + "  ",
		fmt.Sprintf("**Slice:** %s (`%s`)  ", inert(j.info.Get("slice_id"), 200), inert(j.info.Get("spec_path"), 200)),
		risk, ""}
	lines = append(lines, j.againSection()...)
	lines = append(lines, j.guideSection(briefGuide)...)
	lines = append(lines, "## Verification",
		fmt.Sprintf("%s: %d of %d checks passed, run by an independent verifier against the built slice.", statusText, passed, checks.Len()),
		"", "## Review",
		fmt.Sprintf("Round %s: %s. Blockers: %s.", inert(j.decision.Get("round"), 200), strings.Join(vs, ", "), blockersText), human, "")
	lines = append(lines, j.exceptionsSection()...)
	lines = append(lines, j.scanSection()...)
	seen := j.build.Get("tests_seen_failing_first")
	seenText := "0"
	if !seen.Null() {
		seenText = inert(seen, 200)
	}
	lines = append(lines, "## Build",
		fmt.Sprintf("%s. Tests seen failing before their code was written: %s. Gate overrides recorded: %d.", inert(j.build.Get("diff"), 400), seenText,
			len(j.build.Get("deviations").List())), "",
		fmt.Sprintf("Approved commit: `%s`. Evidence (%d files) and the reviewers' findings are kept with the ticket until cleanup, which keeps them in "+
			"an archive when the project does (cleanup.archive).", inert(j.decision.Get("head"), 64), evidence), "")
	lines = append(lines, j.recordSection()...)
	lines = append(lines, "Opened by the MACH merge station.")
	if refs := j.refsLine(); refs != "" {
		lines = append(lines, "", refs)
	}
	return strings.Join(lines, "\n")
}

func sortedKeys(v record.V) []string { return v.Keys() }

// recordSection links the change record at the commit that added it when the repository is on GitHub, else names it.
func (j *job) recordSection() []string {
	e := j.cell.ChangeRecord
	if !j.records.Enabled || e == nil || !record.PathRE.MatchString(e.Path) {
		return nil
	}
	where := "`" + e.Path + "`"
	if repo := j.originRepository(); repo != "" && e.Commit != nil && commitRE.MatchString(*e.Commit) {
		where = fmt.Sprintf("[`%s`](https://github.com/%s/blob/%s/%s)", e.Path, repo, *e.Commit, e.Path)
	}
	return []string{"Change record: " + where + ", added to this branch by the merge station. It lists every verification check and review round, " +
		"with the SHA-256 of each evidence file.", ""}
}

func (j *job) exceptionsSection() []string {
	items := j.decision.Get("exceptions").Objects()
	if len(items) == 0 {
		return nil
	}
	lines := []string{"## Security exceptions", "The review panel's security veto was excepted by a person for the approved commit. The finding stands: it was accepted, not fixed."}
	before, ok1 := j.decision.Get("approvals_before_exception").Int()
	after, ok2 := j.decision.Get("approvals_after_exception").Int()
	if ok1 && ok2 && before != after {
		var cleared []string
		for _, s := range first(j.decision.Get("rejects_cleared_by_exception").List(), 3) {
			cleared = append(cleared, inert(s, 40))
		}
		line := fmt.Sprintf("Reject votes that rested only on excepted findings were counted as approvals: %d approvals before the exception, %d after", before, after)
		if len(cleared) > 0 {
			line += fmt.Sprintf(" (%s seat).", strings.Join(cleared, ", "))
		} else {
			line += "."
		}
		lines = append(lines, line)
	}
	for _, e := range first(items, 20) {
		impact := e.Get("impact").S()
		if !slices.Contains(impacts, impact) {
			impact = "unstated"
		}
		seat := inert(e.Get("seat"), 40)
		line := fmt.Sprintf("- %s/%s/%s (%s seat, %s impact): **%s**, breaks %s. Accepted by %s", inert(e.Get("round"), 10), seat, inert(e.Get("index"), 10),
			seat, impact, inert(e.Get("title"), titleLimit), inert(e.Get("rule"), ruleLimit), inert(e.Get("by"), 80))
		if e.Get("expires").Truthy() {
			line += ", until " + inert(e.Get("expires"), 10)
		}
		line += fmt.Sprintf(": \"%s\"", inert(rules.Redact(e.Get("reason").S()), detailLimit))
		if !e.Get("renews").Null() {
			line += " (renews an expired one)"
		}
		lines = append(lines, line)
	}
	return append(lines, "")
}

func (j *job) scanSection() []string {
	s := j.decision.Get("security_scan")
	if !s.Obj() {
		return nil
	}
	if s.Get("enabled").False() {
		return []string{"## Security scan", "The security scan was switched off for this review (security.scan.enabled is false): no secret candidate " +
			"or new dependency was checked.", ""}
	}
	secrets, deps := s.Get("secrets").Objects(), s.Get("dependencies").Objects()
	if len(secrets) == 0 && len(deps) == 0 {
		return nil
	}
	lines := []string{"## Security scan"}
	for _, item := range first(secrets, 20) {
		line := fmt.Sprintf("- Possible secret (%s) at `%s:%s`", inert(item.Get("kind"), 40), inert(item.Get("file"), 200), inert(item.Get("line"), 10))
		if item.Get("overridden_by_builder").Truthy() {
			line += ", recorded by the builder as not a secret"
		}
		lines = append(lines, line+fmt.Sprintf(": answered %s by the security seat.", inert(item.Get("answer"), 20)))
	}
	for _, item := range first(deps, 30) {
		dev := ""
		if item.Get("dev").Truthy() {
			dev = ", development only"
		}
		lines = append(lines, fmt.Sprintf("- %s `%s` %s (%s%s): answered %s.", inert(item.Get("ecosystem"), 20), inert(item.Get("name"), 120),
			inert(item.Get("version"), 60), inert(item.Get("change"), 10), dev, inert(item.Get("answer"), 20)))
	}
	if len(deps) > 0 {
		lines = append(lines, "Dependencies were not checked against a vulnerability database: a model's knowledge ends at its training date.")
	}
	return append(lines, "")
}

// ---- the approving round's findings on the pull request ----

// PostedFindings is cell.json's "pull_request_findings": what was posted on the pull request, once.
type PostedFindings = work.PostedFindings

// Posted is what posting the findings did, for the merge's answer.
type Posted struct {
	Posted       bool   `json:"posted"`
	How          string `json:"how,omitzero"`
	Inline       *int   `json:"inline,omitzero"`
	Summary      *int   `json:"summary,omitzero"`
	NotShown     *int   `json:"not_shown,omitzero"`
	ReviewFailed string `json:"review_failed,omitzero"`
	Reason       string `json:"reason,omitzero"`
}

type finding struct {
	label, title, detail, rule, path string
	hadFile                          bool
	line                             int
}

func intp(n int) *int { return &n }

// diffLines is, for each file, the right-side lines inside the pull request's diff (three lines of context).
func (j *job) diffLines() map[string]map[int]bool {
	mainHead, _ := j.mainTip(intoBranch(j.c, j.t.Project, j.cfg))
	base := ""
	if mainHead != "" {
		base = out(j.c, j.work, "merge-base", mainHead, "HEAD")
	}
	if !commitRE.MatchString(base) {
		return nil
	}
	text, ok := run(j.c, j.work, "-c", "core.quotePath=true", "diff", "--no-color", "--no-ext-diff", "--no-textconv", "--unified=3", "-M",
		"--src-prefix=a/", "--dst-prefix=b/", base, "HEAD")
	if !ok {
		return nil
	}
	lines := map[string]map[int]bool{}
	current := ""
	oldLeft, newLeft := 0, 0
	for _, line := range strings.Split(text, "\n") {
		if oldLeft > 0 || newLeft > 0 {
			switch tag := firstByte(line); tag {
			case '\\':
			case ' ', 0:
				oldLeft, newLeft = oldLeft-1, newLeft-1
			case '-':
				oldLeft--
			case '+':
				newLeft--
			}
			continue
		}
		switch {
		case strings.HasPrefix(line, "diff --git "):
			current = ""
		case strings.HasPrefix(line, "+++ "):
			current = ""
			if name, ok := strings.CutPrefix(line[4:], "b/"); ok {
				current = name
			}
		case strings.HasPrefix(line, "@@"):
			m := hunkRE.FindStringSubmatch(line)
			if m == nil {
				continue
			}
			oldLeft = 1
			if m[1] != "" {
				oldLeft, _ = strconv.Atoi(m[1])
			}
			start, _ := strconv.Atoi(m[2])
			count := 1
			if m[3] != "" {
				count, _ = strconv.Atoi(m[3])
			}
			newLeft = count
			if current != "" && count > 0 {
				if lines[current] == nil {
					lines[current] = map[int]bool{}
				}
				for n := start; n < start+count; n++ {
					lines[current][n] = true
				}
			}
		}
	}
	return lines
}

func firstByte(s string) byte {
	if s == "" {
		return 0
	}
	return s[0]
}

// approvingFindings is the approving round's findings by seat: blockers first, then important notes, then nits.
func (j *job) approvingFindings() (int, []finding) {
	number, ok := j.decision.Get("round").Int()
	if !ok || number < 1 {
		return 0, nil
	}
	type pair struct {
		seat string
		f    record.V
	}
	var found []pair
	names, _ := filepath.Glob(filepath.Join(j.approvingFolder(number), "votes", "*.json"))
	sort.Strings(names)
	for _, name := range names {
		seat := strings.TrimSuffix(filepath.Base(name), ".json")
		vote := loadV(name)
		if !seatRE.MatchString(seat) || !vote.Obj() {
			continue
		}
		if _, isList := vote.Get("findings").Any().([]any); !isList {
			continue
		}
		for _, f := range vote.Get("findings").Objects() {
			found = append(found, pair{seat, f})
		}
	}
	rank := func(f record.V) int {
		if f.Get("severity").S() == "blocker" && !f.Get("advisory").Truthy() {
			return 0 // an advisory seat's blocker counts as an important note (0.52.0)
		}
		if f.Get("weight").S() == "nit" {
			return 2
		}
		return 1
	}
	sort.SliceStable(found, func(a, b int) bool { return rank(found[a].f) < rank(found[b].f) })
	out := make([]finding, len(found))
	for i, p := range found {
		out[i] = findingText(p.seat, p.f)
	}
	return number, out
}

// approvingFolder is the folder of the round that approved: the one its findings are in, which for a repeat of a round
// (round-N.1, such as the review of a notes pass's fix) is not round-N.
func (j *job) approvingFolder(number int) string {
	folder := j.t.Path("review", fmt.Sprintf("round-%d", number))
	if f := j.decision.Get("findings").S(); filepath.Base(f) == "findings.md" && strings.HasPrefix(f, j.t.Path("review")+string(filepath.Separator)) {
		if dir := filepath.Dir(f); strings.HasPrefix(filepath.Base(dir), fmt.Sprintf("round-%d", number)) {
			folder = dir
		}
	}
	return folder
}

func (j *job) nitsDropped(number int) int {
	names, _ := filepath.Glob(filepath.Join(j.approvingFolder(number), "votes", "*.json"))
	total := 0
	for _, name := range names {
		if n, ok := loadV(name).Get("nits_dropped").Int(); ok && n > 0 {
			total += n
		}
	}
	return total
}

// findingText is one finding as it may leave the machine: redacted, bounded, mentions and references broken.
func findingText(seat string, f record.V) finding {
	safe := func(v record.V, limit int, oneLine bool) string {
		text, _ := rules.BoundText(v.S(), limit, oneLine)
		return record.Unlink(text)
	}
	severity := f.Get("severity").S()
	if severity != "blocker" {
		severity = "note"
	}
	label := fmt.Sprintf("**%s** · %s", seat, severity)
	if w := f.Get("weight").S(); severity == "note" && (w == "important" || w == "nit") {
		label += " · " + w
	}
	if f.Get("class").S() == "security" {
		impact := f.Get("impact").S()
		if !slices.Contains(impacts, impact) {
			impact = "unstated"
		}
		label += fmt.Sprintf(" · security, %s impact", impact)
	}
	if f.Get("advisory").Truthy() {
		label += " · advisory, did not change the outcome"
	}
	out := finding{label: label, title: safe(f.Get("title"), titleLimit, true), detail: safe(f.Get("detail"), detailLimit, false),
		rule: safe(f.Get("rule"), ruleLimit, true), hadFile: f.Get("file").Truthy()}
	if out.title == "" {
		out.title = "(no title)"
	}
	if p := f.Get("file").S(); plainPath(p) {
		out.path = p
	}
	if n, ok := f.Get("line").Int(); ok && n > 0 && n < 10_000_000 {
		out.line = n
	}
	return out
}

func (f finding) comment() string {
	parts := []string{fmt.Sprintf("%s: **%s**", f.label, f.title)}
	if f.detail != "" {
		parts = append(parts, f.detail)
	}
	if f.rule != "" {
		parts = append(parts, "Cites: "+f.rule)
	}
	return strings.Join(parts, "\n\n")
}

func (f finding) summary() string {
	where := "no file"
	switch {
	case f.path != "" && f.line > 0:
		where = fmt.Sprintf("`%s:%d`", f.path, f.line)
	case f.path != "":
		where = "`" + f.path + "`"
	case f.hadFile:
		where = "file not shown"
	}
	out := fmt.Sprintf("- %s, %s: **%s**", f.label, where, f.title)
	if d := strings.Join(strings.Fields(f.detail), " "); d != "" {
		out += " " + d
	}
	if f.rule != "" {
		out += " Cites: " + f.rule + "."
	}
	return out
}

type reviewComment struct {
	Path string `json:"path"`
	Line int    `json:"line"`
	Side string `json:"side"`
	Body string `json:"body"`
}

type reviewPayload struct {
	CommitID string          `json:"commit_id"`
	Event    string          `json:"event"`
	Body     string          `json:"body"`
	Comments []reviewComment `json:"comments"`
}

// postFindings posts the approving round's findings on the pull request once, as one review of type comment.
// It never fails the merge: what happened is recorded in cell.json and returned for the answer.
func (j *job) postFindings(url, head string) Posted {
	if !j.cfg.Merge.PR.InlineFindings {
		return Posted{Reason: "merge.pr.inline_findings is false in .factory/config.json."}
	}
	var earlier PostedFindings
	if j.cell.PullRequestFindings != nil {
		earlier = *j.cell.PullRequestFindings
	}
	known := j.cell.PullRequestFindings != nil && earlier.PullRequest == url
	if known && (earlier.How == "review" || earlier.How == "comment" || earlier.How == "nothing to post") {
		p := Posted{Reason: fmt.Sprintf("Already done for this pull request (%s, %s).", earlier.How, earlier.At)}
		if earlier.How != "nothing to post" {
			p.Inline, p.Summary = earlier.Inline, earlier.Summary
		}
		return p
	}
	attempts := 0
	if known {
		attempts = earlier.Attempts
	}
	if attempts >= maxPostAttempts {
		return Posted{Reason: fmt.Sprintf("Not tried again: posting failed %d times. The findings are kept with the ticket.", attempts)}
	}
	number, found := j.approvingFindings()
	keep := func(p PostedFindings) PostedFindings {
		p.PullRequest, p.Round, p.Head, p.At, p.Attempts = url, number, head, j.now(), attempts+1
		_ = j.update(func(c *work.Cell) error { c.PullRequestFindings = &p; return nil })
		return p
	}
	if len(found) == 0 {
		keep(PostedFindings{How: "nothing to post", Inline: intp(0), Summary: intp(0)})
		return Posted{Reason: "The approving round recorded no findings, so there was nothing to post."}
	}
	m := prURLRE.FindStringSubmatch(url)
	repo := j.originRepository()
	if repo == "" && m != nil && rules.IsRepository(m[1]) {
		repo = m[1]
	}
	if repo == "" || m == nil {
		keep(PostedFindings{How: "failed", Reason: "the pull request's repository and number could not be established"})
		return Posted{Reason: "The pull request's repository and number could not be established, so nothing was posted."}
	}
	pull := m[2]
	inDiff := j.diffLines()
	hidden := max(0, len(found)-maxPostedFindings)
	var inline, listed []finding
	for _, f := range first(found, maxPostedFindings) {
		if f.path != "" && f.line > 0 && inDiff[f.path][f.line] {
			inline = append(inline, f)
		} else {
			listed = append(listed, f)
		}
	}
	body := j.reviewBody(number, head, inline, listed, hidden)
	payload := reviewPayload{CommitID: head, Event: "COMMENT", Body: body, Comments: []reviewComment{}}
	for _, f := range inline {
		payload.Comments = append(payload.Comments, reviewComment{f.path, f.line, "RIGHT", f.comment()})
	}
	data, _ := json.Marshal(payload)
	input := string(data)
	made := j.gh(&input, "api", "--method", "POST", fmt.Sprintf("repos/%s/pulls/%s/reviews", repo, pull), "--input", "-")
	if made.OK() {
		keep(PostedFindings{How: "review", Inline: intp(len(inline)), Summary: intp(len(listed)), NotShown: intp(hidden)})
		return Posted{Posted: true, How: "review", Inline: intp(len(inline)), Summary: intp(len(listed)), NotShown: intp(hidden)}
	}
	why := ghSaid(made, "gh api failed")
	plain := body
	if len(inline) > 0 {
		var s []string
		for _, f := range inline {
			s = append(s, f.summary())
		}
		plain += "\n\n" + strings.Join(s, "\n")
	}
	said := j.gh(&plain, "pr", "comment", pull, "--repo", repo, "--body-file", "-")
	if said.OK() {
		n := len(inline) + len(listed)
		keep(PostedFindings{How: "comment", ReviewFailed: why, Inline: intp(0), Summary: intp(n), NotShown: intp(hidden)})
		return Posted{Posted: true, How: "comment", ReviewFailed: why, Inline: intp(0), Summary: intp(n), NotShown: intp(hidden)}
	}
	reason := fmt.Sprintf("The review could not be created (%s), nor a plain comment (%s).", why, ghSaid(said, "gh pr comment failed"))
	kept := keep(PostedFindings{How: "failed", Reason: reason})
	return Posted{Reason: reason + fmt.Sprintf(" Attempt %d of %d; the merge went ahead.", kept.Attempts, maxPostAttempts)}
}

func ghSaid(r proc.Result, fallback string) string {
	text := strings.TrimSpace(r.Stderr)
	if text == "" {
		text = strings.TrimSpace(r.Stdout)
	}
	if text == "" {
		return fallback
	}
	lines := strings.Split(text, "\n")
	line := strings.Join(strings.Fields(lines[len(lines)-1]), " ")
	if len(line) > 200 {
		line = line[:200]
	}
	return rules.Redact(line)
}

func (j *job) reviewBody(number int, head string, inline, listed []finding, hidden int) string {
	approved := j.approved()
	if !commitRE.MatchString(approved) {
		approved = head
	}
	var e record.Entry
	if j.cell.ChangeRecord != nil {
		e = *j.cell.ChangeRecord
	}
	onRecord := e.Commit != nil && *e.Commit == head
	from := head
	if onRecord {
		from = e.Parent
	}
	var how []string
	if from != approved {
		how = append(how, "brought up to date with the main branch, with the tests rerun")
	}
	if onRecord {
		how = append(how, "with its change record added")
	}
	moved := ""
	if approved != head {
		h := strings.Join(how, ", and ")
		if h == "" {
			h = "as it was approved"
		}
		moved = fmt.Sprintf(" This pull request is at `%s`: the approved commit %s.", short(head, 12), h)
	}
	lines := []string{fmt.Sprintf("The MACH review panel approved commit `%s` in round %d.%s Its findings follow, as the reviewers wrote them, "+
		"with likely secrets masked and mentions broken. They are information for whoever reads this pull request; the merge does not wait on them.",
		short(approved, 12), number, moved)}
	if n := len(inline); n > 0 {
		lines = append(lines, fmt.Sprintf("%d finding%s attached to the lines %s.", n, plural(n, " is", "s are"), plural(n, "it concerns", "they concern")))
	}
	if len(listed) > 0 {
		lines = append(lines, "", "Findings not on a line of this diff:")
		for _, f := range listed {
			lines = append(lines, f.summary())
		}
	}
	if hidden > 0 {
		lines = append(lines, "", fmt.Sprintf("%d more finding%s not shown here; every finding is kept with the ticket.", hidden, plural(hidden, " is", "s are")))
	}
	if dropped := j.nitsDropped(number); dropped > 0 {
		lines = append(lines, "", fmt.Sprintf("%d more nit%s the reviewers listed %s not kept: the review station keeps a few per reviewer.",
			dropped, plural(dropped, "", "s"), plural(dropped, "was", "were")))
	}
	return strings.Join(append(lines, j.notesPassLines()...), "\n")
}

// notesPassLines are the ticket's notes pass for the pull request (0.54.0): which notes went back to the builder once,
// and how each was answered, the builder's reason quoted as it may leave the machine.
func (j *job) notesPassLines() []string {
	pass := j.cell.NotesPass
	if pass == nil {
		return nil
	}
	d := loadV(j.t.Path("review", "round-"+pass.Label, "decision.json")).Get("notes_pass")
	if !d.Obj() {
		return nil
	}
	notes := d.Get("notes").Objects()
	lines := []string{"", fmt.Sprintf("The review's notes pass: the panel approved round %s with %d note%s this project asks to have fixed once, "+
		"before the change went on. It was not a rejection.", pass.Label, len(notes), plural(len(notes), "", "s"))}
	if pass.Status == work.NotesSkipped {
		return append(lines, "A person let it go on without fixing them; the notes stayed notes.")
	}
	answers := map[int]record.V{}
	for _, a := range d.Get("answers").Objects() {
		if k, ok := a.Get("n").Int(); ok {
			answers[k] = a
		}
	}
	if len(answers) == 0 {
		return lines
	}
	for _, note := range first(notes, maxPostedFindings) {
		k, _ := note.Get("n").Int()
		title, _ := rules.BoundText(note.Get("title").S(), titleLimit, true)
		line := fmt.Sprintf("- %d. **%s** (%s): ", k, record.Unlink(title), note.Get("seat").S())
		switch a, ok := answers[k]; {
		case !ok:
			line += "no answer recorded."
		case a.Get("changed").True():
			line += "fixed in this change."
		default:
			reason, _ := rules.BoundText(a.Get("reason").S(), detailLimit, true)
			line += "left as it is, with the builder's reason: " + record.Unlink(reason)
		}
		lines = append(lines, line)
	}
	return lines
}

// ---- landing through a pull request ----

type prLanding struct {
	merged        bool
	url           string
	mergeCommit   *string
	checkoutLevel bool
	posted        Posted
	mainMoved     string
	note          string
	untested      string
	warning       string

	changesRequested []string // people whose review asks for changes: nothing was merged
	despite          []string // people who had asked for changes when a person merged anyway
	waiting          bool     // merge.pr.wait_for_review: no person's approving review yet
	reviewNote       string   // the reviews could not be read, and the merge went ahead
}

func (j *job) pushBranch() (string, bool) {
	if workspace_IsClone(j.work) {
		if err := j.syncOut(); err != nil {
			return err.Error(), false
		}
		return gitSaid(j.c, j.t.Project, "git push failed", "push", "origin", "refs/heads/"+j.branch+":refs/heads/"+j.branch)
	}
	return gitSaid(j.c, j.work, "git push failed", "push", "-u", "origin", j.branch)
}

type prView struct {
	State       string `json:"state"`
	MergeCommit *struct {
		OID string `json:"oid"`
	} `json:"mergeCommit"`
}

func (j *job) viewPR(url string) prView {
	var v prView
	_ = json.Unmarshal([]byte(j.gh(nil, "pr", "view", url, "--json", "state,mergeCommit,headRefOid").Stdout), &v)
	return v
}

// landByPR pushes, opens (once) and merges the pull request. Just before merging, origin's main is read again; if it
// moved, nothing is merged and mainMoved says where it is now, so the caller re-validates. GitHub's merge is bound to
// the head commit; after merging, the merge commit's first parent is compared with testedOn and a difference reported.
//
// Before merging, people's reviews on the pull request are read (heedReviews): a person's "changes requested" merges
// nothing unless a person merges anyway (--despite-review), and merge.pr.wait_for_review waits for an approving one.
func (j *job) landByPR(main string, byPerson bool, testedOn string) (prLanding, error) {
	mergeNow := j.auto || byPerson
	head := j.head()
	if said, ok := j.pushBranch(); !ok {
		return prLanding{}, fmt.Errorf("the branch could not be pushed: %s", said)
	}
	url := j.info.Get("pull_request").S()
	if url == "" {
		j.measure(testedOn) // with the change record: what the pull request shows
		made := j.gh(nil, "pr", "create", "--head", j.branch, "--base", main, "--title", j.prTitle(), "--body", j.prBody())
		url = foundPRRE.FindString(made.Stdout + made.Stderr)
		if url == "" {
			return prLanding{}, fmt.Errorf("the pull request could not be opened: %s", ghSaid(made, "gh pr create failed"))
		}
		if j.landedIn(url) {
			return prLanding{}, fmt.Errorf("gh answered with %s, the pull request this ticket landed through before a person sent it back, "+
				"so no new pull request was opened and nothing was merged. Run this again", url)
		}
		if err := j.update(func(c *work.Cell) error {
			c.Stage = work.PROpen
			c.PullRequest = url
			return nil
		}); err != nil {
			return prLanding{}, err
		}
	}
	l := prLanding{url: url, posted: j.postFindings(url, head)}
	view := j.viewPR(url)
	mergedHere := false
	if view.State != "MERGED" && mergeNow {
		if stop, err := j.heedReviews(url, head, byPerson, &l); stop || err != nil {
			return l, err
		}
		tip := j.remoteTip(main)
		if tip == "" {
			l.note = fmt.Sprintf("The pull request is open, but MACH could not read origin's %s once more just before merging, so it did not merge. Run this again.", main)
			return l, nil
		}
		if tip != testedOn {
			l.mainMoved = tip
			return l, nil
		}
		done := j.gh(nil, "pr", "merge", url, "--merge", "--match-head-commit", head)
		if !done.OK() {
			if tip := j.remoteTip(main); tip != "" && tip != testedOn {
				l.mainMoved = tip
				return l, nil
			}
			l.note = "The pull request is open but could not be merged yet: " + ghSaid(done, "gh pr merge failed")
			return l, nil
		}
		mergedHere = true
		view = j.viewPR(url)
	}
	if view.State != "MERGED" {
		l.note = "The pull request is open and waiting to be merged."
		return l, nil
	}
	run(j.c, j.t.Project, "fetch", "--quiet", "origin")
	l.merged = true
	if view.MergeCommit != nil {
		oid := view.MergeCommit.OID
		l.mergeCommit = &oid
		if mergedHere && commitRE.MatchString(oid) && has(j.c, j.t.Project, "cat-file", "-e", oid+"^{commit}") {
			parents := strings.Fields(out(j.c, j.t.Project, "rev-list", "--parents", "-n", "1", oid))
			if len(parents) > 1 && parents[1] != testedOn && parents[1] != head {
				l.untested = parents[1]
				l.warning = fmt.Sprintf("origin/%s moved in the moment between MACH's last check and GitHub's merge: GitHub merged onto %s, which this ticket "+
					"was not tested with (it was tested on %s). Run the test suite on %s now. Requiring branches to be up to date before merging, on "+
					"GitHub, closes this gap.", main, short(l.untested, 10), short(testedOn, 10), main)
			}
		}
	}
	// Keep the project's own folder level with the platform, so the next ticket starts from what just landed.
	if gitxBranch(j) == main && len(dirty(j.c, j.t.Project)) == 0 {
		_, l.checkoutLevel = run(j.c, j.t.Project, "merge", "--ff-only", "origin/"+main)
	}
	return l, nil
}
