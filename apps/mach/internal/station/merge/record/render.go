// Package record is the change record (M13): the Markdown file the merge station adds to a ticket's branch as its
// last act before landing, <records.dir>/<ticket>.md, committed alone so it arrives with the change. It holds, as text
// only, how the change was specified, planned, built, verified and reviewed, and ends with a block of facts release
// qualification reads on a machine that did not build the ticket (Facts, ReadFacts).
//
// Every piece of free text taken from the ticket's folder is redacted and bounded by the ticket station's rules and
// made inert: no mention, no issue link, no HTML, no Markdown link or image. The whole text is then read with the
// security scan's shapes (Mask): a candidate is masked, and if any remains the record is refused. The same inputs give
// the same file: stable ordering, and no clock time other than the times the stations recorded.
//
// 0.38.1: skills/merge/scripts/change_record.py.
package record

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"mach/internal/changesize"
	"mach/internal/issues/rules"
)

// Commits are the commits the record names.
type Commits struct {
	Approved    string // the commit review approved
	Revalidated string // the commit brought up to date with main and tested again; "" when main had not moved
	Onto        string // the main commit it was brought up to date with
	Base        string // the commit the record is added on top of
}

// Input is what one record is written from.
type Input struct {
	Root    string // the ticket's folder
	Ticket  string
	Cell    V // cell.json
	Commits Commits
	JiraURL string // tickets.jira.browse_url, checked; "" for none
	// SpecSHA256 is the approved spec's SHA-256 as intake takes it (the text without MACH's header line); "" unknown.
	SpecSHA256 string
	// Size is what the change adds and deletes by kind of file, without this record; nil when it could not be measured.
	Size *changesize.Totals
}

// Digest is a record's SHA-256.
func Digest(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

// The record says what is true of the evidence whatever cleanup later decides about the archive.
const (
	evidenceWords = "Each evidence file is named here with its SHA-256. The files themselves are kept after cleanup, in the project's local archive " +
		"(`.factory/archive/`), only when the project keeps archives or a person decided something on this ticket; a file that was kept " +
		"can be checked against its hash here."
	keptText = "the ticket's archive holds the full text when one is kept"
)

// Render is the record's text. Deterministic for the same files and commits.
func Render(in Input) string {
	var t text
	info := in.Cell
	lines := []string{
		"# Change record: " + t.one(in.Ticket, 80), "",
		"Written by the MACH merge station when this change landed: how it was specified, planned, built, verified and reviewed. " +
			"It is text taken from the ticket's working files, with likely secrets masked, mentions and issue references broken, and long text cut. " +
			evidenceWords, "",
	}
	if f := info.Get("landed_first"); f.Obj() {
		commit := f.Get("commit").S()
		if commit == "" {
			commit = "unknown"
		}
		lines = append(lines, "## Another copy landed first", "",
			fmt.Sprintf("Another copy of %s landed on the main branch first, as commit %s. A person merged this copy after it: main was brought in, "+
				"and what lands here is only what this copy still changes on top of that one.", t.one(f.Get("slice_id"), 40), t.one(cut(commit, 12), 20)), "")
	}
	if o := info.Get("renumbered_other"); o.Obj() {
		lines = append(lines, "## Another spec renumbered", "",
			fmt.Sprintf("%s is the number Product Studio gave this slice, and the main branch held it in %s, an engineer's own spec. That spec was "+
				"renumbered to %s (%s) in this change, so the main branch holds one spec per number.",
				t.one(o.Get("slice_id"), 40), t.one(o.Get("spec"), 120), t.one(o.Get("to"), 40), t.one(o.Get("as"), 120)), "")
	}
	again := followsOf(info)
	lines = append(lines, followsSection(t, again)...)
	lines = append(lines, ticketSection(t, info, in.Ticket, in.JiraURL)...)
	lines = append(lines, "## Why", "")
	lines = append(lines, t.block(readText(filepath.Join(in.Root, "intent.md")), IntentLimit)...)
	lines = append(lines, "")
	lines = append(lines, amendmentsSection(t, info)...)
	spec := Load(filepath.Join(in.Root, "spec.json"))
	lines = append(lines, principlesSection(t, spec, info)...)
	lines = append(lines, policiesSection(t, spec, info)...)
	lines = append(lines, effectsSection(t, spec, info)...)
	lines = append(lines, planSection(t, in.Root, info)...)
	lines = append(lines, verificationSection(t, in.Root, again)...)
	lines = append(lines, reviewSection(t, in.Root, again)...)
	lines = append(lines, buildSection(t, in.Root)...)
	lines = append(lines, sizeSection(in.Size, again != nil)...)
	lines = append(lines, commitsSection(in.Commits)...)
	lines = append(lines, factsSection(Facts(in))...)
	return strings.TrimRight(strings.Join(lines, "\n"), " \t\n") + "\n"
}

func cut(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// SmallChangeWords is what cell.json records of a small change, for people: "a small change", or, once it became a
// full slice, that it began as one and the rule's fixed sentence (never a person's own words). "" for other tickets.
func SmallChangeWords(info V) string {
	if info.Get("kind").S() != "small" {
		return ""
	}
	w := info.Get("widened")
	if !w.Obj() {
		return "a small change"
	}
	rule, reason := w.Get("rule").S(), w.Get("reason").S()
	if regexp.MustCompile(`^[a-z][a-z-]{1,39}$`).MatchString(rule) && strings.HasPrefix(reason, "This is not a small change: ") &&
		!strings.Contains(reason, "\n") && len([]rune(reason)) <= 240 {
		return "a full slice that began as a small change. " + reason
	}
	return "a full slice that began as a small change, made a full slice on a person's word"
}

func ticketSection(t text, info V, ticket, jiraURL string) []string {
	product := info.Get("product")
	sliceID := product.Get("slice_id")
	if !sliceID.Truthy() {
		sliceID = info.Get("slice_id")
	}
	line := "- Ticket: " + t.one(ticket, 80)
	if small := SmallChangeWords(info); small != "" {
		line += ", " + t.one(small, 300)
	}
	sl := "- Slice: " + t.one(sliceID, 80)
	if rev := product.Get("revision"); !rev.Null() {
		sl += ", revision " + t.one(rev, 20)
	}
	lines := []string{"## Ticket", "", line, "- Title: " + t.one(info.Get("title"), TitleLimit), sl}
	if product.Get("epic_id").Truthy() {
		lines = append(lines, "- Epic: "+t.one(product.Get("epic_id"), 80))
	}
	if issue := product.Get("issue"); issue.Obj() {
		repo, okR := issue.Get("repository").Str()
		n, okN := issue.Get("number").Int()
		if okR && okN {
			lines = append(lines, fmt.Sprintf("- Slice issue: %s, issue number %d", t.one(repo, 140), n))
		}
	}
	if jira := product.Get("jira").S(); rules.IsJiraKey(jira) {
		if jiraURL != "" {
			lines = append(lines, fmt.Sprintf("- Jira: [%s](%s%s)", jira, jiraURL, jira))
		} else {
			lines = append(lines, "- Jira: "+jira)
		}
	}
	spec := "- Spec: " + t.one(info.Get("spec_path"), 200)
	if label := specLabel(info); label != "" {
		spec += ", as " + t.one(label, 80)
	}
	return append(lines, spec, "- Risk tier: "+t.one(info.Get("risk"), 20), "- App type: "+t.one(info.Get("app_type"), 20), "")
}

func activeAmendments(info V) []V {
	var out []V
	for _, row := range info.Get("amendments").Objects() {
		if _, ok := row.Get("n").Int(); ok && !row.Get("undone").Truthy() {
			out = append(out, row)
		}
	}
	return out
}

// specLabel is "SLICE-009 r1 + amendment 2" for a spec a person's decision amended; "" otherwise.
func specLabel(info V) string {
	rows := activeAmendments(info)
	if len(rows) == 0 {
		return ""
	}
	product := info.Get("product")
	id := product.Get("slice_id").S()
	if id == "" {
		id = info.Get("slice_id").S()
	}
	if id == "" {
		id = "the slice"
	}
	rev, ok := product.Get("revision").Int()
	if !ok {
		rev, ok = rows[len(rows)-1].Get("base_revision").Int()
	}
	if ok {
		id += fmt.Sprintf(" r%d", rev)
	}
	n, _ := rows[len(rows)-1].Get("n").Int()
	return fmt.Sprintf("%s + amendment %d", id, n)
}

func amendmentsSection(t text, info V) []string {
	rows := activeAmendments(info)
	if len(rows) == 0 {
		return nil
	}
	lines := []string{"## Amendments", "",
		fmt.Sprintf("The spec built, verified and reviewed is %s. Each amendment is a person's decision about this slice, made while it was in "+
			"the line and recorded in their words; MACH changed the spec to match it.", t.one(specLabel(info), 80)), ""}
	for _, row := range first(rows, MaxItems) {
		n, _ := row.Get("n").Int()
		when := row.Get("decided_at")
		if !when.Truthy() {
			when = row.Get("at")
		}
		lines = append(lines, fmt.Sprintf("### Amendment %d", n), "",
			fmt.Sprintf("- Decided by: %s, at %s", t.one(row.Get("by"), 80), t.one(when, 40)),
			"- What changed: "+t.one(row.Get("summary"), ReasonLimit))
		for _, group := range row.Get("moved").Objects() {
			ids := strings.Join(group.Get("ids").Strings(), ", ")
			lines = append(lines, fmt.Sprintf("- Moved to %s: %s", t.one(group.Get("to"), 40), t.one(ids, 400, "(no IDs recorded)")))
		}
		lines = append(lines, "- Their words:", "")
		lines = append(lines, t.block(row.Get("words"), IntentLimit)...)
		lines = append(lines, "")
	}
	lines = capped(lines, len(rows), MaxItems, "amendments")
	if len(rows) > MaxItems {
		lines = append(lines, "")
	}
	return lines
}

// rowsOf is spec.json's rows for one section, and whether the spec has that section at all.
func rowsOf(spec V, key string) ([]V, bool) {
	v := spec.Get(key)
	if _, ok := v.Any().([]any); !ok {
		return nil, false
	}
	return v.Objects(), true
}

func sortBy(rows []V, key string) []V {
	out := append([]V(nil), rows...)
	slices.SortStableFunc(out, func(a, b V) int {
		x, y := a.Get(key).Text(), b.Get(key).Text()
		if natural(x, y) {
			return -1
		}
		if natural(y, x) {
			return 1
		}
		return 0
	})
	return out
}

func principlesSection(t text, spec, info V) []string {
	rows, ok := rowsOf(spec, "principles")
	if !ok {
		return nil
	}
	lines := []string{"## Product principles", ""}
	read := info.Get("principles")
	if rev, ok := read.Get("revision").Int(); ok && IsSHA256(read.Get("sha256").S()) {
		lines = append(lines, fmt.Sprintf("Answered against the published principles, revision %d (SHA-256 %s).", rev, sha(read.Get("sha256"))), "")
	}
	var unassessed []V
	all, _ := rowsOf(spec, "principles_not_assessed")
	for _, row := range all {
		if _, ok := row.Get("id").Str(); ok {
			unassessed = append(unassessed, row)
		}
	}
	if len(rows) == 0 && len(unassessed) == 0 {
		return append(lines, "- None.", "")
	}
	var shown []string
	for _, row := range first(sortBy(rows, "id"), MaxItems) {
		head := fmt.Sprintf("- %s (revision %s) \"%s\": ", t.one(row.Get("id"), 20), t.one(row.Get("revision"), 10), t.one(row.Get("statement"), TitleLimit))
		switch row.Get("answer").S() {
		case "applies":
			var upheld []string
			for _, id := range sortNatural(row.Get("upheld_by").Strings()) {
				upheld = append(upheld, t.one(id, 20))
			}
			by := strings.Join(upheld, ", ")
			if by == "" {
				by = "(not recorded)"
			}
			shown = append(shown, head+"applies, upheld by "+by+".")
		case "does_not_apply":
			shown = append(shown, head+"does not apply: "+t.one(row.Get("reason"), ReasonLimit))
		case "exception":
			shown = append(shown, head+"an exception, the product manager's decision: \""+t.one(row.Get("reason"), ReasonLimit)+"\"")
		default:
			shown = append(shown, head+"(answer not recorded)")
		}
	}
	room := max(0, MaxItems-len(shown))
	for _, row := range first(sortBy(unassessed, "id"), room) {
		shown = append(shown, fmt.Sprintf("- %s (revision %s) \"%s\": not assessed: %s", t.one(row.Get("id"), 20), t.one(row.Get("revision"), 10),
			t.one(row.Get("statement"), TitleLimit), t.one(row.Get("reason"), ReasonLimit)))
	}
	return append(append(lines, capped(shown, len(rows)+len(unassessed), MaxItems, "principles")...), "")
}

var (
	shortDigestRE = regexp.MustCompile(`^[0-9a-f]{12}$`)
	ownerChecks   = []string{"checked against the pack's owner", "checked against the project's list", "not checked against the owner"}
)

func policiesSection(t text, spec, info V) []string {
	rows, ok := rowsOf(spec, "policies")
	if !ok {
		return nil
	}
	kept := info.Get("policies")
	full := map[string]string{}
	for _, item := range kept.Get("packs").Objects() {
		if item.Get("matches_main").True() && IsSHA256(item.Get("digest").S()) {
			full[item.Get("id").S()] = item.Get("digest").S()
		}
	}
	lines := []string{"## Policy packs", ""}
	if IsCommit(kept.Get("commit").S()) {
		lines = append(lines, fmt.Sprintf("Packs read at commit %s.", sha(kept.Get("commit"))), "")
	}
	accepted := false
	for _, row := range first(sortBy(rows, "pack"), MaxItems) {
		short := row.Get("sha256").S()
		digest := "digest (not recorded)"
		if shortDigestRE.MatchString(short) {
			digest = "digest `" + short + "`"
			if f := full[row.Get("pack").S()]; f != "" && strings.HasPrefix(f, short) {
				digest += ", SHA-256 " + sha(f)
			}
		}
		answer := map[string]string{"followed": "followed", "concerns": "concerns"}[row.Get("answer").S()]
		if answer == "" {
			answer = "(answer not recorded)"
		}
		lines = append(lines, fmt.Sprintf("- %s (%s): %s.", t.one(row.Get("pack"), 60), digest, answer))
		for _, c := range first(row.Get("concerns").Objects(), MaxItems) {
			entry := fmt.Sprintf("  - %s \"%s\" cannot be met: %s Owner: %s. ", t.one(c.Get("statement_id"), 60), t.one(c.Get("statement"), TitleLimit),
				t.one(c.Get("why"), NoteLimit), t.one(c.Get("owner"), 120))
			switch c.Get("resolution").S() {
			case "accepted":
				accepted = true
				check := c.Get("owner_check").S()
				if !slices.Contains(ownerChecks, check) {
					check = ""
				}
				by := c.Get("by").Text()
				if check != "" {
					by = strings.TrimSuffix(by, " ("+check+")")
				}
				how := check
				if how == "" {
					how = "how the name was checked is not recorded"
				}
				entry += fmt.Sprintf("Accepted by %s (%s) on %s: \"%s\"", t.one(by, 80), how, t.one(c.Get("on"), 12), t.one(c.Get("words"), ReasonLimit))
			case "spec_changed":
				entry += "Resolved by changing the spec."
			case "open":
				entry += "Still open."
			default:
				entry += "Resolution not recorded."
			}
			lines = append(lines, entry)
		}
	}
	if len(rows) == 0 {
		lines = append(lines, "- None.")
	}
	if accepted {
		lines = append(lines, "", "A name is checked against the owner the pack names, or the project's list, never against GitHub: "+
			"this guards against accident, not forgery.")
	}
	return append(lines, "")
}

func effectsSection(t text, spec, info V) []string {
	rows, ok := rowsOf(spec, "effects")
	if !ok {
		return nil
	}
	lines := []string{"## Effects on shipped behaviour", ""}
	if shipped := info.Get("shipped"); IsCommit(shipped.Get("commit").S()) {
		lines = append(lines, fmt.Sprintf("Shipped rules read at commit %s.", sha(shipped.Get("commit"))), "")
	}
	if len(rows) == 0 {
		return append(lines, "- None: this slice changes no shipped behaviour.", "")
	}
	var shown []string
	for _, row := range first(sortBy(rows, "shipped_rule"), MaxItems) {
		here := t.one(row.Get("in_slice"), 20)
		what := map[string]string{"kept": "kept, proven again by " + here, "changed": "changed, by " + here + " in this slice",
			"replaced": "replaced, by " + here + " in this slice", "retired": "retired"}[row.Get("effect").S()]
		if what == "" {
			what = "(effect not recorded)"
		}
		note := ""
		if n, ok := row.Get("note").Str(); ok && strings.TrimSpace(n) != "" {
			note = fmt.Sprintf(" Note: \"%s\"", t.one(n, NoteLimit))
		}
		shown = append(shown, fmt.Sprintf("- %s: %s.%s", t.one(row.Get("shipped_rule"), 60), what, note))
	}
	return append(append(lines, capped(shown, len(rows), MaxItems, "effects")...), "")
}

var (
	taskRE    = regexp.MustCompile(`^\s*[-*+]\s+\[([ xX])\]\s+((?:R\d+-)?T\d+)\s+\[(\w+)\]\s*(.*)$`)
	headingRE = regexp.MustCompile(`^##\s+(.+?)\s*$`)
)

func planSection(t text, root string, info V) []string {
	lines := []string{"## Plan", "", "Tasks, in the plan's order:", ""}
	var tasks []string
	inTasks := false
	plan, _ := readText(filepath.Join(root, "plan.md")).(string)
	for _, line := range strings.Split(strings.ReplaceAll(plan, "\r\n", "\n"), "\n") {
		if h := headingRE.FindStringSubmatch(line); h != nil {
			inTasks = strings.ToLower(strings.TrimSpace(h[1])) == "tasks"
			continue
		}
		if m := taskRE.FindStringSubmatch(line); inTasks && m != nil {
			entry := strings.TrimRight(fmt.Sprintf("- %s [%s] %s", t.one(m[2], 20), t.one(m[3], 20), t.one(m[4], TaskLimit, "")), " ")
			if strings.ToLower(m[1]) == "x" {
				entry += " (done)"
			}
			tasks = append(tasks, entry)
		}
	}
	if len(tasks) > 0 {
		lines = append(lines, capped(first(tasks, MaxTasks), len(tasks), MaxTasks, "tasks")...)
	} else {
		lines = append(lines, "- None recorded.")
	}
	adrs := info.Get("adrs")
	lines = append(lines, "", "Architecture decisions in force when it was planned:", "")
	under := adrLines(t, sortBy(adrs.Get("planned_under").Objects(), "id"))
	if len(under) == 0 {
		under = []string{"- None."}
	}
	lines = append(lines, under...)
	if proposed := adrLines(t, sortBy(adrs.Get("proposed").Objects(), "id")); len(proposed) > 0 {
		lines = append(append(lines, "", "Proposed by this ticket:", ""), proposed...)
	}
	lines = append(lines, "", "Exceptions to an architecture decision, recorded by a person:", "")
	var excepted []string
	for _, item := range first(info.Get("adr_exceptions").Objects(), MaxItems) {
		excepted = append(excepted, fmt.Sprintf("- %s (digest %s), by %s at %s: \"%s\"", t.one(item.Get("adr"), 40), sha(item.Get("digest")),
			t.one(item.Get("by"), 80), t.one(item.Get("at"), 40), t.one(item.Get("reason"), ReasonLimit)))
	}
	if len(excepted) == 0 {
		excepted = []string{"- None."}
	}
	return append(append(lines, excepted...), "")
}

func adrLines(t text, items []V) []string {
	var out []string
	for _, item := range first(items, MaxItems) {
		out = append(out, fmt.Sprintf("- %s: %s (digest %s)", t.one(item.Get("id"), 40), t.one(item.Get("title"), TitleLimit), sha(item.Get("digest"))))
	}
	return out
}

// sizeSection is what the change adds and deletes by kind of file, the numbers only. A second landing counts only the
// fix: from its earlier landing.
func sizeSection(size *changesize.Totals, again bool) []string {
	if size == nil {
		return nil
	}
	from := "from where its branch leaves the main branch"
	if again {
		from = "from the earlier landing, so only the fix"
	}
	lines := []string{"## Size", "", fmt.Sprintf("What this change adds and deletes, by kind of file, %s, to the commit this record is added on "+
		"top of; this record is not counted. %s", from, size.Sentence()), ""}
	for _, g := range changesize.Groups {
		c := size.Of(g)
		if c.Files == 0 {
			continue
		}
		name := changesize.GroupWords(g)
		lines = append(lines, fmt.Sprintf("- %s: %s in %s (%s added, %s deleted)", strings.ToUpper(name[:1])+name[1:], changesize.Lines(c.Lines),
			changesize.Files(c.Files), changesize.Thousands(c.Added), changesize.Thousands(c.Deleted)))
	}
	return append(lines, fmt.Sprintf("- In all: %s in %s (%s added, %s deleted)", changesize.Lines(size.Lines), changesize.Files(size.Files),
		changesize.Thousands(size.Added), changesize.Thousands(size.Deleted)), "")
}
