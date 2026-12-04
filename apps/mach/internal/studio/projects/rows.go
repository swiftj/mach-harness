package projects

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Principles when a project is brought in: the same principle is one principle, and one a slice predates is
// "Not assessed", written into '## Principles' with one of two fixed reasons (M21, "Moving a project as it was").

var (
	// The two forms of a row of '## Principles', as the spec validator reads them (validate_slice.PRINCIPLE_ROW_RE,
	// NOT_ASSESSED_ROW_RE).
	principleRowRE   = regexp.MustCompile(`^[-*+]\s+\*\*(PP-[0-9]{2,})\*\*\s+\(revision ([0-9]{1,6})\):\s+"(.*)"\s+\*\*(Applies|Does not apply|Exception):\*\*\s*(.*)$`)
	notAssessedRowRE = regexp.MustCompile(`^[-*+]\s+\*\*(PP-[0-9]{2,})\*\*\s+\(revision ([0-9]{1,6})\):\s+"(.*)"\s+\*\*Not assessed:\*\*\s*(.*)$`)
	bulletRE         = regexp.MustCompile(`^[-*+]\s+(.*)$`)
	fenceRE          = regexp.MustCompile(`^\s*(` + "```" + `|~~~)`)
	headingRE        = regexp.MustCompile(`^(#{1,6})\s+(.+?)\s*$`)
	spaceRE          = regexp.MustCompile(`\s+`)
)

// afterPrinciples is where the template puts '## Principles': before the first of these sections.
var afterPrinciples = map[string]bool{"policies": true, "dependencies and permissions": true, "assumptions": true,
	"accepted defaults": true, "open questions": true}

// plain is a statement compared as a person reads it: spacing and capitals do not count.
func plain(text string) string {
	return strings.ToLower(strings.TrimSpace(spaceRE.ReplaceAllString(text, " ")))
}

type heading struct {
	index, level int
	title        string
}

// principleSection is the index of the '## Principles' heading (-1 when none), the index where its section ends,
// and every heading outside code.
func principleSection(ls []string) (int, int, []heading) {
	var heads []heading
	fence := false
	for i, line := range ls {
		if fenceRE.MatchString(line) {
			fence = !fence
			continue
		}
		if fence {
			continue
		}
		if m := headingRE.FindStringSubmatch(line); m != nil {
			heads = append(heads, heading{i, len(m[1]), strings.ToLower(strings.TrimSpace(m[2]))})
		}
	}
	start := -1
	for _, h := range heads {
		if h.level == 2 && h.title == "principles" {
			start = h.index
			break
		}
	}
	end := len(ls)
	if start >= 0 {
		for _, h := range heads {
			if h.index > start && h.level <= 2 {
				end = h.index
				break
			}
		}
	}
	return start, end, heads
}

// principleRow is one row of '## Principles'.
type principleRow struct {
	index     int
	revision  string
	statement string
	answer    string // the answer's word, or "Not assessed"
	rest      string // what follows the answer
	reason    string // a Not assessed row's reason
}

// principleRows is the rows of '## Principles' by principle, both forms of row; the first row of each counts.
func principleRows(text string) map[string]principleRow {
	ls := lines(text)
	start, end, _ := principleSection(ls)
	found := map[string]principleRow{}
	if start < 0 {
		return found
	}
	for i := start + 1; i < end; i++ {
		line := strings.TrimSpace(ls[i])
		if m := principleRowRE.FindStringSubmatch(line); m != nil {
			if _, ok := found[m[1]]; !ok {
				found[m[1]] = principleRow{index: i, revision: m[2], statement: m[3], answer: m[4], rest: m[5]}
			}
			continue
		}
		if m := notAssessedRowRE.FindStringSubmatch(line); m != nil {
			if _, ok := found[m[1]]; !ok {
				found[m[1]] = principleRow{index: i, revision: m[2], statement: m[3], answer: "Not assessed", reason: strings.TrimSpace(m[4])}
			}
		}
	}
	return found
}

func isNone(text string) bool {
	return strings.ToLower(strings.TrimSpace(strings.TrimRight(text, "."))) == "none"
}

func newlineOf(text string) string {
	if strings.Contains(text, "\r\n") {
		return "\r\n"
	}
	return "\n"
}

// withRows is the spec with these rows added to '## Principles': in place of its '- None.', after its last line,
// or in a new section where the template puts it.
func withRows(text string, rows []string) string {
	if len(rows) == 0 {
		return text
	}
	nl := newlineOf(text)
	ls := strings.Split(text, nl)
	start, end, heads := principleSection(ls)
	if start >= 0 {
		nothing := -1
		last := start
		for i := start + 1; i < end; i++ {
			trimmed := strings.TrimSpace(ls[i])
			if m := bulletRE.FindStringSubmatch(trimmed); m != nil && isNone(m[1]) && nothing < 0 {
				nothing = i
			}
			if trimmed != "" {
				last = i
			}
		}
		if nothing >= 0 {
			ls = splice(ls, nothing, nothing+1, rows)
		} else {
			insert := rows
			if last == start {
				insert = append([]string{""}, rows...)
			}
			ls = splice(ls, last+1, last+1, insert)
		}
		return strings.Join(ls, nl)
	}
	before := -1
	for _, h := range heads {
		if h.level == 2 && afterPrinciples[h.title] {
			before = h.index
			break
		}
	}
	block := append(append([]string{"## Principles", ""}, rows...), "")
	if before < 0 {
		return strings.TrimRight(text, "\r\n") + nl + nl + strings.Join(block, nl)
	}
	return strings.Join(splice(ls, before, before, block), nl)
}

func splice(items []string, from, to int, insert []string) []string {
	out := append([]string(nil), items[:from]...)
	out = append(out, insert...)
	return append(out, items[to:]...)
}

// principleItem is a principle as a row quotes it.
type principleItem struct {
	ID        string
	Revision  int
	Statement string
	Status    string
}

func notAssessedRow(item principleItem, reason string) string {
	return "- **" + item.ID + "** (revision " + strconv.Itoa(item.Revision) + "): \"" + item.Statement + "\" **Not assessed:** " + reason
}

func sliceCameReason(project, day, id string) string {
	return "This slice came with the project " + project + ", brought in here on " + day + ", which did not have " + id + "."
}

func principleCameReason(id, project, day string) string {
	return id + " came with the project " + project + ", brought in here on " + day + ", after this slice was written."
}

// activeHere is this project's active principles as they stand.
func (s *Studio) activeHere() []HerePrinciple {
	o, ok := readObj(s.draftPath("product/principles.json"))
	if !ok {
		return nil
	}
	var out []HerePrinciple
	for _, item := range list(o, "principles") {
		p, _ := item.(map[string]any)
		if p == nil || str(p, "status") != "active" || str(p, "id") == "" {
			continue
		}
		statement, ok := p["statement"].(string)
		if !ok {
			continue
		}
		revision, _ := whole(p["revision"])
		out = append(out, HerePrinciple{ID: str(p, "id"), Revision: revision, Statement: statement})
	}
	return out
}

// RowWritten is a Not assessed row written, or to be written.
type RowWritten struct {
	Slice     string `json:"slice"`
	Principle string `json:"principle"`
	File      string `json:"file"`
	How       string `json:"how"`
	Project   string `json:"project"`
	Day       string `json:"day"`
	Carried   bool   `json:"carried,omitzero"`
	Words     string `json:"words"`
}

func (r RowWritten) record(virtual bool) NotAssessedRow {
	return NotAssessedRow{Slice: r.Slice, Principle: r.Principle, File: r.File, How: r.How, Project: r.Project, Day: r.Day, Virtual: virtual}
}

// rowsForSlicesHere: each principle that came with the project and is active, against this project's own slices
// still being written (or, with editable false, whatever their status) that do not answer it: a Not assessed row
// saying the principle came after the slice was written. write false only says which; true adds them, each spec
// once; a row already there, of either form, is never added again.
func (s *Studio) rowsForSlicesHere(incoming []principleItem, brought map[string]bool, project, day string, write bool, only map[string]bool, editable bool) []RowWritten {
	if len(incoming) == 0 {
		return nil
	}
	sorted := append([]principleItem(nil), incoming...)
	sort.SliceStable(sorted, func(i, j int) bool { return number(sorted[i].ID) < number(sorted[j].ID) })
	var found []RowWritten
	works := s.slices()
	for _, sliceID := range keys(works) {
		if brought[sliceID] || (only != nil && !only[sliceID]) {
			continue
		}
		if editable && !editableStatus(str(works[sliceID], "status")) {
			continue
		}
		spec, err := s.specOf(sliceID)
		if err != nil || spec == "" {
			continue
		}
		data, err := os.ReadFile(spec)
		if err != nil || !validText(data) {
			continue
		}
		text := string(data)
		answered := principleRows(text)
		var rows []string
		for _, item := range sorted {
			reason := principleCameReason(item.ID, project, day)
			if row, ok := answered[item.ID]; ok && row.reason != reason {
				continue
			}
			if _, ok := answered[item.ID]; !ok { // a row this import wrote on an earlier run is listed, never written twice
				rows = append(rows, notAssessedRow(item, reason))
			}
			found = append(found, RowWritten{Slice: sliceID, Principle: item.ID, File: s.rel(spec), How: "principle_came", Project: project, Day: day,
				Words: sliceID + ": " + item.ID + " is not assessed. " + reason})
		}
		if len(rows) > 0 && write {
			_ = writeWhole(spec, []byte(withRows(text, rows)))
		}
	}
	return found
}

func editableStatus(status string) bool {
	return status == "draft" || status == "interviewing" || status == "ready_for_approval"
}

// RowsOnReopen: a slice of this project marked ready before a project was brought in, reopened now. Each principle
// the import's record lists for it (the slice predates it) and that its spec does not answer gets its Not assessed
// row (project_import.rows_on_reopen). The rows written.
func RowsOnReopen(project, sliceID string) ([]RowWritten, error) {
	s := &Studio{Project: project, Home: projectHome(project), Draft: projectDraft(project)}
	spec, err := s.specOf(sliceID)
	if err != nil || spec == "" || isLink(spec) {
		return nil, err
	}
	current := map[string]HerePrinciple{}
	for _, item := range s.activeHere() {
		current[item.ID] = item
	}
	data, err := os.ReadFile(spec)
	if err != nil {
		return nil, err
	}
	text := string(data)
	answered := principleRows(text)
	var rows []string
	var found []RowWritten
	for _, entry := range VouchedRows(project) {
		item, ok := current[entry.Principle]
		if entry.Slice != sliceID || !entry.Virtual || !ok {
			continue
		}
		if _, done := answered[entry.Principle]; done {
			continue
		}
		reason := principleCameReason(entry.Principle, entry.Project, entry.Day)
		rows = append(rows, notAssessedRow(principleItem{ID: item.ID, Revision: item.Revision, Statement: item.Statement}, reason))
		answered[entry.Principle] = principleRow{}
		found = append(found, RowWritten{Slice: sliceID, Principle: entry.Principle, File: s.rel(spec), How: "principle_came",
			Project: entry.Project, Day: entry.Day, Words: sliceID + ": " + entry.Principle + " is not assessed. " + reason})
	}
	if len(rows) > 0 {
		if err := writeWhole(spec, []byte(withRows(text, rows))); err != nil {
			return nil, err
		}
	}
	return found, nil
}

func projectHome(project string) string { return filepath.Join(project, ".factory", "studio") }
func projectDraft(project string) string {
	return filepath.Join(project, ".factory", "studio", "draft")
}
