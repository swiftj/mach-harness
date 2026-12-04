package shape

import (
	"bytes"
	"context"
	"encoding/csv"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"mach/internal/issues/rules"
	"mach/internal/refusal"
	"mach/internal/store"
)

// A CSV file a person imports into Jira, and the Jira keys back (M13 part E). MACH never calls Jira and holds no
// Jira credentials. Spec and why text leaves the workspace only redacted, bounded and converted to Jira's wiki markup;
// every cell is neutralised against spreadsheet formulas. The same workspace gives the same bytes.
//
// 0.38.1: skills/studio/scripts/jira_export.py.

const (
	summaryLimit     = 250
	epicNameLimit    = 100
	whyLimit         = 8000
	scenariosLimit   = 18000
	criteriaLimit    = 6000
	descriptionLimit = 30000
	epicRowBase      = 1_000_000
	sliceRowBase     = 2_000_000
	keysMaxBytes     = 8 * 1024 * 1024
	keysMaxRows      = 5000
	keysMaxColumns   = 500
	reportLimit      = 200
)

var (
	jiraSliceRE  = regexp.MustCompile(`^SLICE-[0-9]{3,6}$`)
	jiraEpicRE   = regexp.MustCompile(`^EPIC-[0-9]{3,6}$`)
	machIDRE     = regexp.MustCompile(`^(?:SLICE|EPIC)-[0-9]{3,6}$`)
	labelRE      = regexp.MustCompile(`[^A-Za-z0-9_.-]+`)
	markedReady  = []string{"approved", "ready_to_build", "being_built", "question", "shipped"}
	keyHeaders   = []string{"issue key", "work item key", "key"}
	idHeaders    = []string{"mach id", "custom field (mach id)"}
	labelHeaders = []string{"labels", "label"}
	jiraColumns  = map[string]map[string]string{
		"cloud": {"id": "Work item ID", "type": "Work type", "summary": "Summary", "parent": "Parent", "description": "Description",
			"label": "Labels", "mach": "MACH ID", "github": "GitHub issue", "blocks": "Blocks"},
		"data-center": {"id": "Issue Id", "type": "Issue Type", "summary": "Summary", "epic_name": "Epic Name", "epic_link": "Epic Link",
			"description": "Description", "label": "Labels", "mach": "MACH ID", "github": "GitHub issue", "blocks": "Blocks"},
	}
)

// Neutral is a cell that no spreadsheet program reads as a formula: a single quote before a cell that starts with
// = + - @, tab, carriage return or line feed, or their full-width forms. A leading + or - is left alone when nothing
// after it could call a function or reach another sheet (no = ( ) | ! @). Leading spaces are looked through.
func Neutral(value string) string {
	stripped := strings.TrimLeft(value, " ")
	if stripped == "" {
		return value
	}
	first, size := utf8.DecodeRuneInString(stripped)
	if strings.ContainsRune("=@\t\r\n＝＠", first) || (strings.ContainsRune("+-＋－", first) && strings.ContainsAny(stripped[size:], "=()|!@＝（）｜！＠")) {
		return "'" + value
	}
	return value
}

// Unneutral is a cell read back, with the quote Neutral adds taken off.
func Unneutral(value string) string {
	value = strings.TrimSpace(value)
	if strings.HasPrefix(value, "'") {
		return strings.TrimSpace(value[1:])
	}
	return value
}

// ---- Markdown to Jira wiki markup ----

var (
	codeRE         = regexp.MustCompile("`([^`\n]+)`")
	boldRE         = regexp.MustCompile(`\*\*(.+?)\*\*`)
	linkRE         = regexp.MustCompile(`\[([^\]\n]+)\]\(([^)\s]+)\)`)
	headingRE      = regexp.MustCompile(`^(#{1,6})[ \t]+(.*?)[ \t]*#*[ \t]*$`)
	bulletRE       = regexp.MustCompile(`^([ \t]*)[-*+][ \t]+(.*)$`)
	numberedRE     = regexp.MustCompile(`^([ \t]*)[0-9]{1,4}[.)][ \t]+(.*)$`)
	tableSepRE     = regexp.MustCompile(`^\|?[ \t:|-]+\|?$`)
	wikiSpecialRE  = regexp.MustCompile(`([\\{}\[\]|])`)
	wikiLineHeadRE = regexp.MustCompile(`^(h[1-6]\.|bq\.|----)`)
)

func escapeWiki(text string) string {
	text = wikiSpecialRE.ReplaceAllString(text, `\$1`)
	if wikiLineHeadRE.MatchString(text) {
		return `\` + text
	}
	return text
}

func wikiPlain(text string) string {
	text = linkRE.ReplaceAllString(text, "$1 ($2)")
	var b strings.Builder
	last := 0
	for _, m := range boldRE.FindAllStringSubmatchIndex(text, -1) {
		b.WriteString(escapeWiki(text[last:m[0]]))
		b.WriteString("*" + strings.TrimLeft(escapeWiki(text[m[2]:m[3]]), `\`) + "*")
		last = m[1]
	}
	b.WriteString(escapeWiki(text[last:]))
	return b.String()
}

func wikiInline(text string) string {
	var b strings.Builder
	last := 0
	for _, m := range codeRE.FindAllStringSubmatchIndex(text, -1) {
		b.WriteString(wikiPlain(text[last:m[0]]))
		if code := text[m[2]:m[3]]; strings.TrimSpace(code) != "" {
			b.WriteString("{{" + strings.TrimLeft(escapeWiki(code), `\`) + "}}")
		}
		last = m[1]
	}
	b.WriteString(wikiPlain(text[last:]))
	return b.String()
}

func tableCells(line string) []string {
	inner := strings.TrimSpace(line)
	inner = strings.TrimPrefix(inner, "|")
	inner = strings.TrimSuffix(inner, "|")
	cells := strings.Split(inner, "|")
	for i := range cells {
		cells[i] = strings.TrimSpace(cells[i])
	}
	return cells
}

// ToWiki is Markdown in the wiki markup Jira's CSV importer stores in a description: headings, bullet and numbered
// lists, bold, inline code and tables. Anything else is plain, escaped text.
func ToWiki(markdown string, headingShift int) string {
	var out []string
	headerDone, inTable := false, false
	for _, raw := range strings.Split(strings.ReplaceAll(markdown, "\r\n", "\n"), "\n") {
		line := strings.TrimRight(raw, " \t\r")
		if strings.TrimSpace(line) == "" {
			out = append(out, "")
			inTable, headerDone = false, false
			continue
		}
		if m := headingRE.FindStringSubmatch(line); m != nil {
			out = append(out, fmt.Sprintf("h%d. %s", min(6, len(m[1])+headingShift), wikiInline(m[2])))
			inTable = false
			continue
		}
		if strings.HasPrefix(strings.TrimLeft(line, " \t"), "|") {
			if tableSepRE.MatchString(strings.TrimSpace(line)) {
				continue
			}
			var cells []string
			for _, c := range tableCells(line) {
				w := wikiInline(c)
				if w == "" {
					w = " "
				}
				cells = append(cells, w)
			}
			if !inTable && !headerDone {
				out = append(out, "||"+strings.Join(cells, "||")+"||")
				headerDone = true
			} else {
				out = append(out, "|"+strings.Join(cells, "|")+"|")
			}
			inTable = true
			continue
		}
		inTable = false
		bullet, numbered := bulletRE.FindStringSubmatch(line), numberedRE.FindStringSubmatch(line)
		if bullet != nil || numbered != nil {
			m, mark := bullet, "*"
			if bullet == nil {
				m, mark = numbered, "#"
			}
			depth := 1 + len(strings.ReplaceAll(m[1], "\t", "    "))/2
			out = append(out, strings.Repeat(mark, min(depth, 4))+" "+wikiInline(m[2]))
			continue
		}
		out = append(out, wikiInline(strings.TrimSpace(line)))
	}
	for len(out) > 0 && out[len(out)-1] == "" {
		out = out[:len(out)-1]
	}
	return strings.Join(out, "\n")
}

// sectionOf is the body of the first heading of this level with this title, up to the next heading of the same or a
// higher level.
func sectionOf(text, heading string, level int) (string, bool) {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	marker := strings.Repeat("#", level) + " "
	start := -1
	headRE := regexp.MustCompile(`^(#{1,6})\s`)
	for i, line := range lines {
		stripped := strings.TrimSpace(line)
		if start < 0 {
			if strings.HasPrefix(stripped, marker) && strings.EqualFold(strings.TrimSpace(stripped[len(marker):]), heading) {
				start = i + 1
			}
			continue
		}
		if m := headRE.FindStringSubmatch(stripped); m != nil && len(m[1]) <= level {
			return strings.Trim(strings.Join(lines[start:i], "\n"), "\n"), true
		}
	}
	if start < 0 {
		return "", false
	}
	return strings.Trim(strings.Join(lines[start:], "\n"), "\n"), true
}

func jiraLabel(value string) string {
	v := strings.Trim(labelRE.ReplaceAllString(value, "-"), "-")
	if len(v) > 255 {
		v = v[:255]
	}
	return v
}

func rowNumber(id string) int {
	base := sliceRowBase
	if strings.HasPrefix(id, "EPIC-") {
		base = epicRowBase
	}
	return base + idNumber(id)
}

func boundedText(text string, limit int) (string, bool) { return rules.BoundText(text, limit, false) }

// JiraExport writes one CSV file of epics and the slices beneath them, in the product manager's order, with a
// README.txt for the person who does the upload. Reads only the workspace and what the last refresh recorded.
func (s *Studio) JiraExport(epicFilter, state, out, flavour, dir string) (Answer, error) {
	if s.Needs.Epics == nil || s.Needs.Slices == nil || s.Needs.SpecPath == nil || s.Needs.IntentPath == nil {
		return nil, notJoined("the product memory (product.py)")
	}
	epics, err := s.Needs.Epics(s.Project)
	if err != nil {
		return nil, err
	}
	local, all, err := s.local()
	if err != nil {
		return nil, err
	}
	h, err := s.Handoff()
	if err != nil {
		return nil, err
	}
	l := h.Load()
	repository := l.Repo()
	if epicFilter != "" {
		epicFilter = strings.ToUpper(strings.TrimSpace(epicFilter))
		if _, ok := epics[epicFilter]; !jiraEpicRE.MatchString(epicFilter) || !ok {
			return nil, refusal.Newf("no-epic", "There is no epic %s in this workspace.", cut(epicFilter, 20)).Then("Name one of the workspace's epics.")
		}
	}
	wanted := sortedKeys(epics)
	if epicFilter != "" {
		wanted = []string{epicFilter}
	}
	type member struct {
		id, progress, url string
		work              Slice
	}
	type group struct {
		epicID, url string
		epic        Epic
		members     []member
	}
	var groups []group
	leftOut := []map[string]string{}
	for _, row := range l.OrderRows(local, wanted) {
		epic := epics[row.EpicID]
		var members []member
		for _, item := range row.Slices {
			work, here := all[item.SliceID]
			if !here {
				leftOut = append(leftOut, map[string]string{"id": item.SliceID, "reason": "it is on GitHub but not in this workspace, so its spec is not here"})
				continue
			}
			ls := local[item.SliceID]
			view := l.SliceView(item.SliceID, &ls)
			progress := deref(view.Progress)
			switch {
			case progress == "superseded" || work.Status == "superseded":
				leftOut = append(leftOut, map[string]string{"id": item.SliceID, "reason": "it was superseded"})
				continue
			case state == "ready" && !slices.Contains(markedReady, progress):
				leftOut = append(leftOut, map[string]string{"id": item.SliceID, "reason": s.say("it is not marked ready yet (export with --state all to include drafts)",
					"it is not marked ready yet (choose to include drafts to export it)")})
				continue
			case rules.IsJiraKey(work.Jira):
				leftOut = append(leftOut, map[string]string{"id": item.SliceID, "reason": "it is already in Jira as " + work.Jira, "jira": work.Jira})
				continue
			}
			if progress == "" {
				progress = "draft"
			}
			url := ""
			if view.Issue != nil {
				url = handoffURL(repository, *view.Issue)
			}
			members = append(members, member{item.SliceID, progress, url, work})
		}
		if len(members) == 0 && state == "ready" {
			leftOut = append(leftOut, map[string]string{"id": row.EpicID, "reason": "none of its slices is marked ready yet, or all of them are already in Jira"})
			continue
		}
		if rules.IsJiraKey(epic.Jira) {
			leftOut = append(leftOut, map[string]string{"id": row.EpicID, "reason": "it is already in Jira as " + epic.Jira + "; its slices below name it in their description", "jira": epic.Jira})
		}
		groups = append(groups, group{row.EpicID, handoffURL(repository, l.EpicNumber(row.EpicID)), epic, members})
	}
	// The rows, parents before children.
	exported := map[string]bool{}
	for _, g := range groups {
		for _, m := range g.members {
			exported[m.id] = true
		}
		if !rules.IsJiraKey(g.epic.Jira) {
			exported[g.epicID] = true
		}
	}
	blocks := map[string][]string{}
	for _, g := range groups {
		for _, m := range g.members {
			for _, dep := range m.work.Dependencies {
				if exported[dep] {
					blocks[dep] = append(blocks[dep], strconv.Itoa(rowNumber(m.id)))
				}
			}
		}
	}
	type record struct {
		fields map[string]string
		labels []string
		blocks []string
	}
	var records []record
	var cutIDs []string
	for _, g := range groups {
		title := rules.Bounded(firstNonEmpty(g.epic.Title, g.epicID), summaryLimit, true)
		epicLine := fmt.Sprintf("Epic: %s (%s), already in Jira as %s: set it as this item's parent there.", g.epicID, title, g.epic.Jira)
		inFile := !rules.IsJiraKey(g.epic.Jira)
		if inFile {
			lines := []string{fmt.Sprintf("MACH epic %s.", g.epicID)}
			if g.url != "" {
				lines = append(lines, "GitHub issue: ["+g.url+"]")
			}
			var criteria []string
			for _, c := range g.epic.AcceptanceCriteria {
				criteria = append(criteria, "- "+c)
			}
			text, cut := boundedText(strings.Join(criteria, "\n"), criteriaLimit)
			if text != "" {
				lines = append(lines, "", "h3. Acceptance criteria", ToWiki(text, 0))
			}
			if cut {
				lines = append(lines, "", "_(Cut to fit. The full text is in MACH Product Studio.)_")
				cutIDs = append(cutIDs, g.epicID)
			}
			records = append(records, record{map[string]string{"id": strconv.Itoa(rowNumber(g.epicID)), "type": "Epic", "summary": title, "parent": "",
				"description": strings.Join(lines, "\n"), "epic_name": rules.Bounded(g.epicID+" "+title, epicNameLimit, true), "epic_link": "",
				"mach": g.epicID, "github": g.url}, []string{"mach", g.epicID}, blocks[g.epicID]})
			epicLine = fmt.Sprintf("Epic: %s (%s).", g.epicID, title)
		}
		for _, m := range g.members {
			specPath, _ := s.Needs.SpecPath(s.Project, m.id)
			specText, _ := readFile(specPath)
			whyText, haveWhy := readFile(s.Needs.IntentPath(s.Project, m.id))
			var why, scenarios string
			if haveWhy {
				why, _ = sectionOf(strings.TrimPrefix(whyText, "\uFEFF"), "Why", 2)
			}
			scenarios, _ = sectionOf(strings.TrimPrefix(specText, "\uFEFF"), "Scenarios", 3)
			var depends []string
			for _, dep := range m.work.Dependencies {
				if !jiraSliceRE.MatchString(dep) {
					continue
				}
				if other, ok := all[dep]; ok && rules.IsJiraKey(other.Jira) {
					dep += " (Jira " + other.Jira + ")"
				}
				depends = append(depends, dep)
			}
			revision := max(m.work.Revision, 1)
			lines := []string{fmt.Sprintf("MACH slice %s, revision %d. %s", m.id, revision, epicLine)}
			if m.url != "" {
				lines = append(lines, "GitHub issue: ["+m.url+"]")
			}
			if len(depends) > 0 {
				lines = append(lines, "Depends on: "+strings.Join(depends, ", ")+".")
			}
			wasCut := false
			for _, part := range []struct {
				title, text string
				limit       int
			}{{"Why", why, whyLimit}, {"Scenarios", scenarios, scenariosLimit}} {
				if strings.TrimSpace(part.text) == "" {
					continue
				}
				body, c := boundedText(part.text, part.limit)
				wasCut = wasCut || c
				lines = append(lines, "", "h3. "+part.title, ToWiki(body, 0))
			}
			description := strings.Join(lines, "\n")
			if r := []rune(description); len(r) > descriptionLimit {
				description, wasCut = strings.TrimRight(string(r[:descriptionLimit-200]), " \n\t"), true
			}
			if wasCut {
				where := " in MACH Product Studio"
				if m.url != "" {
					where = " on the GitHub issue"
				}
				description += "\n\n_(Cut to fit. The full text is in the spec" + where + ".)_"
				cutIDs = append(cutIDs, m.id)
			}
			f := map[string]string{"id": strconv.Itoa(rowNumber(m.id)), "type": "Story", "summary": rules.Bounded(firstNonEmpty(m.work.Title, m.id), summaryLimit, true),
				"parent": "", "description": description, "epic_name": "", "epic_link": "", "mach": m.id, "github": m.url}
			if inFile {
				f["parent"] = strconv.Itoa(rowNumber(g.epicID))
				if flavour == "data-center" {
					f["epic_link"] = rules.Bounded(g.epicID+" "+title, epicNameLimit, true)
				}
			}
			records = append(records, record{f, []string{"mach", m.id, jiraLabel("mach-" + m.progress)}, blocks[m.id]})
		}
	}
	labelCount, blockCount := 1, 0
	for _, r := range records {
		labelCount, blockCount = max(labelCount, len(r.labels)), max(blockCount, len(r.blocks))
	}
	fields := []string{"id", "type", "summary", "parent"}
	if flavour == "data-center" {
		fields = []string{"id", "type", "summary", "epic_name", "epic_link"}
	}
	fields = append(fields, "description")
	columns := jiraColumns[flavour]
	var header []string
	for _, f := range fields {
		header = append(header, columns[f])
	}
	for range labelCount {
		header = append(header, columns["label"])
	}
	header = append(header, columns["mach"], columns["github"])
	for range blockCount {
		header = append(header, columns["blocks"])
	}
	var rows [][]string
	counts := map[string]int{"epics": 0, "stories": 0}
	var exportedIDs []string
	for _, r := range records {
		var row []string
		for _, f := range fields {
			row = append(row, r.fields[f])
		}
		row = append(row, r.labels...)
		for range labelCount - len(r.labels) {
			row = append(row, "")
		}
		row = append(row, r.fields["mach"], r.fields["github"])
		row = append(row, r.blocks...)
		for range blockCount - len(r.blocks) {
			row = append(row, "")
		}
		for i := range row {
			row[i] = Neutral(row[i])
		}
		rows = append(rows, row)
		if r.fields["type"] == "Epic" {
			counts["epics"]++
		} else {
			counts["stories"]++
		}
		exportedIDs = append(exportedIDs, r.fields["mach"])
	}
	for i := range header {
		header[i] = Neutral(header[i])
	}
	name := flavour
	if epicFilter != "" {
		name += "-" + epicFilter
	}
	if state == "all" {
		name += "-all"
	}
	folder, err := s.outputFolder(out, name, dir)
	if err != nil {
		return nil, err
	}
	csvName := "mach-jira.csv"
	if err := store.WriteFile(filepath.Join(folder, csvName), quoteAll(header, rows), 0o644); err != nil {
		return nil, err
	}
	if err := store.WriteFile(filepath.Join(folder, "README.txt"), []byte(jiraReadme(flavour, header, counts, leftOut, csvName)), 0o644); err != nil {
		return nil, err
	}
	which := "Cloud"
	if flavour != "cloud" {
		which = "Data Center"
	}
	note := fmt.Sprintf("Wrote %d epic(s) and %d story(ies) for Jira %s. ", counts["epics"], counts["stories"], which) +
		s.say("Nothing was sent anywhere: hand the folder to the person who imports it. README.txt says which screen to use and how to hand the keys back.",
			"Nothing was sent anywhere: download both files and hand them to the person who imports them. README.txt says which screen to use and how to hand the keys back.")
	if len(rows) == 0 {
		note = "Nothing to export: the workspace has no epics."
		if state == "ready" {
			note = "Nothing to export: " + s.say("no slice is marked ready yet (export with --state all to include drafts).", "no slice is marked ready yet. Choose to include drafts to export them.")
		}
	}
	return Answer{"folder": folder, "file": filepath.Join(folder, csvName), "readme": filepath.Join(folder, "README.txt"), "flavour": flavour, "state": state,
		"epic": nilIfEmpty(epicFilter), "counts": counts, "exported": nonNil(exportedIDs), "left_out": leftOut, "cut": nonNil(cutIDs),
		"factory_authorized": false, "note": note}, nil
}

// quoteAll is RFC 4180 with every field quoted, a quote written twice, lines ending CRLF and line breaks kept inside a
// field, as 0.38.1 wrote it (Go's csv writer quotes only where it must).
func quoteAll(header []string, rows [][]string) []byte {
	var b strings.Builder
	for _, row := range append([][]string{header}, rows...) {
		for i, cell := range row {
			if i > 0 {
				b.WriteByte(',')
			}
			b.WriteString(`"` + strings.ReplaceAll(cell, `"`, `""`) + `"`)
		}
		b.WriteString("\r\n")
	}
	return []byte(b.String())
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

// outputFolder is inside the git-ignored Studio workspace by default. A folder a person names must be in that
// workspace or outside the repository altogether: never in the repository's tracked tree.
func (s *Studio) outputFolder(given, name, dir string) (string, error) {
	folder := filepath.Join(s.Home, "jira", name)
	if given != "" {
		folder = given
		if strings.HasPrefix(folder, "~/") {
			if home, err := os.UserHomeDir(); err == nil {
				folder = filepath.Join(home, folder[2:])
			}
		}
		if !filepath.IsAbs(folder) {
			folder = filepath.Join(dir, folder)
		}
	}
	resolve := func(p string) string {
		if r, err := filepath.EvalSymlinks(p); err == nil {
			return r
		}
		parent := filepath.Dir(p)
		if r, err := filepath.EvalSymlinks(parent); err == nil {
			return filepath.Join(r, filepath.Base(p))
		}
		return filepath.Clean(p)
	}
	folder = resolve(folder)
	project, home := resolve(s.Project), resolve(s.Home)
	inside := func(root string) bool {
		rel, err := filepath.Rel(root, folder)
		return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
	}
	if inside(project) && !inside(home) {
		return "", refusal.Newf("inside-repository", "%s is inside the repository, where it could be committed.", folder).
			Then(s.say(fmt.Sprintf("Leave out --out to write into Product Studio's own folder (%s), or name a folder outside the repository.", filepath.Join(s.Home, "jira")),
				"Export to Product Studio's own folder instead."))
	}
	return folder, nil
}

func jiraReadme(flavour string, header []string, counts map[string]int, leftOut []map[string]string, csvName string) string {
	cloud := flavour == "cloud"
	kind := " Data Center"
	if cloud {
		kind = " Cloud"
	}
	lines := []string{"MACH export for Jira" + kind, "",
		fmt.Sprintf("%s holds %d epic(s) and %d story(ies) from MACH Product Studio. Each epic comes", csvName, counts["epics"], counts["stories"]),
		"before its stories. Import it once; MACH does not connect to Jira, so nothing else is sent.", "",
		"Before you start",
		"- Try it first with a test project or a copy of a few rows.",
		"- If you want the MACH ID and the GitHub issue kept in fields of their own, ask a Jira administrator to create two",
		"  custom fields first: \"MACH ID\" (a short text field) and \"GitHub issue\" (a URL field). The administrator's",
		"  import can also create them during the import. Without them, both are still in each description.", "",
		"Where to import"}
	if cloud {
		lines = append(lines,
			"- Jira administrators: Settings > System > External System Import > CSV (Atlassian: \"Import data from a CSV file\",",
			"  https://support.atlassian.com/jira-cloud-administration/docs/import-data-from-a-csv-file/).",
			"- Others may be able to use the space's own CSV import (\"Import work into an existing space in Jira using CSV\").",
			"  It keeps the hierarchy too, but may not offer every field below.")
	} else {
		lines = append(lines,
			"- A Jira administrator: the cog > System > External System Import > CSV (Atlassian: \"Importing data from CSV\",",
			"  https://confluence.atlassian.com/display/ADMINJIRASERVER/Importing+data+from+CSV).",
			"  Atlassian's article on importing epics with their stories names this import, not the per-project one.")
	}
	lines = append(lines, "", "Settings on the first screen",
		"- File encoding: UTF-8. Delimiter: comma. Leave the date format as it is: the file holds no dates.",
		"- Choose the Jira project (space) to import into on the import screen; the file does not name one.", "", "Map the columns")
	if cloud {
		lines = append(lines,
			"- Work item ID  -> Work item ID (the importer may call it Issue ID). Needed for the hierarchy.",
			"- Work type     -> Work type (Issue Type). Values are Epic and Story; if your project calls them something",
			"                   else, tick \"Map field value\" and choose yours.",
			"- Summary       -> Summary",
			"- Parent        -> Parent. Holds the epic's Work item ID from this file, so each story lands under its epic.")
	} else {
		lines = append(lines,
			"- Issue Id      -> Issue Id",
			"- Issue Type    -> Issue Type. Values are Epic and Story; tick \"Map field value\" if yours differ.",
			"- Summary       -> Summary",
			"- Epic Name     -> Epic Name (filled on epic rows only)",
			"- Epic Link     -> Epic Link. Holds the epic's Epic Name from this file, which is how Atlassian's article",
			"                   links stories to epics imported in the same file.")
	}
	lines = append(lines,
		"- Description   -> Description. Written in Jira's wiki markup (headings, lists, tables). Do NOT tick",
		"                   \"Map field value\" for it, or the formatting may be lost.",
		"- Labels        -> Labels (the column repeats; map each one). Every row has \"mach\" and its MACH ID.",
		"- MACH ID       -> your \"MACH ID\" field, or leave it unmapped (it is also a label).",
		"- GitHub issue  -> your \"GitHub issue\" URL field, or leave it unmapped (it is also in the description).")
	if slices.Contains(header, "Blocks") {
		lines = append(lines,
			"- Blocks        -> the \"Blocks\" link type. The row blocks the items whose ID is in this column (one slice",
			"                   depends on another). Atlassian documents this for Data Center; on Cloud, if the import screen",
			"                   does not offer it, leave it unmapped: each story's description names what it depends on.")
	}
	lines = append(lines, "",
		"Cells that start with a character a spreadsheet program could read as a formula begin with a single quote (').",
		"Jira keeps that quote; remove it by hand if one appears in a summary.", "")
	if len(leftOut) > 0 {
		lines = append(lines, "Not in this file")
		for i, item := range leftOut {
			if i == reportLimit {
				break
			}
			lines = append(lines, fmt.Sprintf("- %s: %s.", item["id"], item["reason"]))
		}
		lines = append(lines, "")
	}
	lines = append(lines, "After the import: hand the keys back",
		"1. In Jira, search for the imported items, for example:  labels = mach",
		"2. Export the results as CSV (all fields, or at least the key and the labels).",
		"3. Give that file to the product manager, who runs:  jira keys <file>",
		"   MACH then knows each item's Jira key, and its pull requests name it, so Jira's GitHub integration links them.", "")
	return strings.Join(lines, "\n")
}

// JiraKeys reads a CSV exported from Jira after the import and records each row's Jira key on its slice or epic,
// through the same path as slice link and epic link.
func (s *Studio) JiraKeys(ctx context.Context, file string, dryRun bool) (Answer, error) {
	if s.Needs.Epics == nil || s.Needs.Slices == nil || s.Needs.SetJira == nil {
		return nil, notJoined("the product memory (product.py)")
	}
	fi, err := os.Lstat(file)
	if err != nil || !fi.Mode().IsRegular() {
		return nil, refusal.Newf("no-file", "%s is not a file.", cut(file, 200)).Then("Give the file Jira exported.")
	}
	if fi.Size() > keysMaxBytes {
		return nil, refusal.Newf("too-large", "The file is %d bytes; the most read is %d.", fi.Size(), keysMaxBytes).Then("Export fewer columns or fewer rows from Jira.")
	}
	data, err := os.ReadFile(file)
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	if err != nil || !utf8.Valid(data) {
		return nil, refusal.New("not-utf8", "The file is not UTF-8 text.").Then("Export it from Jira again as CSV.")
	}
	r := csv.NewReader(bytes.NewReader(data))
	r.FieldsPerRecord, r.LazyQuotes = -1, true
	var all [][]string
	for {
		row, err := r.Read()
		if err != nil {
			if err == io.EOF {
				break
			}
			return nil, refusal.Newf("not-csv", "The file is not a CSV file MACH can read (%s).", cut(err.Error(), 100)).Then("Export it from Jira again as CSV.")
		}
		if len(row) > keysMaxColumns {
			return nil, refusal.Newf("too-wide", "A row has more than %d columns.", keysMaxColumns).Then("Export fewer columns from Jira.")
		}
		all = append(all, row)
		if len(all) > keysMaxRows+1 {
			return nil, refusal.Newf("too-long", "The file has more than %d rows.", keysMaxRows).Then("Export it from Jira in parts.")
		}
	}
	if len(all) == 0 {
		return nil, refusal.New("empty", "The file is empty.").Then("Export it from Jira again.")
	}
	header, rows := all[0], all[1:]
	keyCol, idCols, labelCols := -1, []int{}, []int{}
	for i, name := range header {
		n := strings.ToLower(Unneutral(name))
		switch {
		case slices.Contains(keyHeaders, n) && keyCol < 0:
			keyCol = i
		case slices.Contains(idHeaders, n):
			idCols = append(idCols, i)
		case slices.Contains(labelHeaders, n):
			labelCols = append(labelCols, i)
		}
	}
	if keyCol < 0 {
		return nil, refusal.New("no-key-column", "The file has no column of Jira keys (Issue key or Work item key).").Then("Export it from Jira with the key column.")
	}
	if len(idCols) == 0 && len(labelCols) == 0 {
		return nil, refusal.New("no-id-column", "The file has neither a MACH ID column nor a Labels column, so no row can be matched.").Then("Export it with the labels.")
	}
	cell := func(row []string, i int) string {
		if i < len(row) {
			return Unneutral(row[i])
		}
		return ""
	}
	unmatched, refused := []map[string]any{}, []map[string]any{}
	type want struct {
		keys map[string]bool
		rows []int
	}
	wanted := map[string]*want{}
	for i, row := range rows {
		number := i + 2 // row 1 is the header
		if strings.TrimSpace(strings.Join(row, "")) == "" {
			continue
		}
		key := cell(row, keyCol)
		ids := map[string]bool{}
		for _, c := range idCols {
			if v := strings.ToUpper(cell(row, c)); machIDRE.MatchString(v) {
				ids[v] = true
			}
		}
		if len(ids) == 0 {
			for _, c := range labelCols {
				for _, word := range strings.Fields(cell(row, c)) {
					if v := strings.ToUpper(word); machIDRE.MatchString(v) {
						ids[v] = true
					}
				}
			}
		}
		list := sortedKeys(ids)
		switch {
		case len(list) == 0:
			unmatched = append(unmatched, map[string]any{"row": number, "reason": "it names no MACH ID (no MACH ID column value and no SLICE- or EPIC- label)"})
			continue
		case len(list) > 1:
			unmatched = append(unmatched, map[string]any{"row": number, "reason": "it names more than one MACH item (" + strings.Join(first(list, 5), ", ") + ")"})
			continue
		case !rules.IsJiraKey(key):
			refused = append(refused, map[string]any{"row": number, "id": list[0], "reason": "its key is not in Jira's form (such as ABC-123)"})
			continue
		}
		w := wanted[list[0]]
		if w == nil {
			w = &want{keys: map[string]bool{}}
			wanted[list[0]] = w
		}
		w.keys[key] = true
		w.rows = append(w.rows, number)
	}
	byKey := map[string][]string{}
	for id, w := range wanted {
		for key := range w.keys {
			byKey[key] = append(byKey[key], id)
		}
	}
	epics, err := s.Needs.Epics(s.Project)
	if err != nil {
		return nil, err
	}
	_, all2, err := s.local()
	if err != nil {
		return nil, err
	}
	linked, already, reopen := []map[string]string{}, []map[string]string{}, []map[string]string{}
	epicReady := map[string][]string{}
	for _, id := range sortedKeys(wanted) {
		keys, where := sortedKeys(wanted[id].keys), wanted[id].rows
		if len(keys) > 1 {
			refused = append(refused, map[string]any{"id": id, "rows": where, "reason": "rows give it more than one key (" + strings.Join(keys, ", ") + ")"})
			continue
		}
		key := keys[0]
		if holders := byKey[key]; len(holders) > 1 {
			sort.Strings(holders)
			refused = append(refused, map[string]any{"id": id, "rows": where, "reason": key + " is given to more than one MACH item (" + strings.Join(holders, ", ") + ")"})
			continue
		}
		kind, current, editable, exists := "slice", "", true, false
		if strings.HasPrefix(id, "EPIC-") {
			kind = "epic"
			if e, ok := epics[id]; ok {
				current, exists = e.Jira, true
			}
		} else if sl, ok := all2[id]; ok {
			current, editable, exists = sl.Jira, sl.Editable, true
		}
		if !rules.IsJiraKey(current) {
			current = ""
		}
		switch {
		case !exists:
			unmatched = append(unmatched, map[string]any{"rows": where, "id": id, "reason": fmt.Sprintf("there is no %s %s in this workspace", kind, id)})
			continue
		case current == key:
			already = append(already, map[string]string{"id": id, "jira": key})
			continue
		case current != "":
			refused = append(refused, map[string]any{"id": id, "rows": where, "reason": s.say(fmt.Sprintf("it is already linked to %s; to change it, use %s link %s --jira %s", current, kind, id, key),
				fmt.Sprintf("it is already linked to %s; to change it, change its Jira key on the Jira page", current))})
			continue
		case kind == "slice" && !editable:
			reopen = append(reopen, map[string]string{"id": id, "jira": key, "reason": s.say(fmt.Sprintf("%s is marked ready; reopen it, then run jira keys again (or slice link %s --jira %s)", id, id, key),
				fmt.Sprintf("%s is marked ready; reopen it, then read the keys file again or give it %s on the Jira page", id, key))})
			continue
		}
		if !dryRun {
			ready, err := s.Needs.SetJira(ctx, s.Project, kind, id, key)
			if err != nil {
				return nil, err
			}
			if len(ready) > 0 {
				epicReady[id] = ready
			}
		}
		linked = append(linked, map[string]string{"id": id, "jira": key})
	}
	verb := "Linked "
	if dryRun {
		verb = "Would link "
	}
	note := fmt.Sprintf("%s%d item(s); %d already had that key; %d need reopening first; %d row(s) not matched; %d refused. Nothing was sent to Jira or GitHub.",
		verb, len(linked), len(already), len(reopen), len(unmatched), len(refused))
	if len(epicReady) > 0 {
		var parts []string
		for _, e := range sortedKeys(epicReady) {
			parts = append(parts, e+": "+strings.Join(epicReady[e], ", "))
		}
		note += " Slices already marked ready carry an epic's new key only once each is reopened and marked ready again: " + strings.Join(parts, "; ") + "."
	}
	return Answer{"dry_run": dryRun, "rows_read": len(rows), "linked": first2(linked), "already_linked": first2(already), "needs_reopening": first2(reopen),
		"unmatched": firstAny(unmatched), "refused": firstAny(refused), "epics_with_ready_slices": epicReady, "factory_authorized": false, "note": note}, nil
}

func first2(list []map[string]string) []map[string]string {
	if len(list) > reportLimit {
		return list[:reportLimit]
	}
	return list
}

func firstAny(list []map[string]any) []map[string]any {
	if len(list) > reportLimit {
		return list[:reportLimit]
	}
	return list
}
