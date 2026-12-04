package product

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// The ID rewriter a project moved between repositories goes through (M21 piece B): given a map from an archive's IDs to
// the destination's, it rewrites every place an ID appears. Pure: no file, Git or network.
//
// The token rule (M21 5.2): a token is a prefix (SLICE, EPIC or IDEA with three or more digits; PP, TN, PRD or DES with
// two or more), not preceded by a letter or digit of any script or "-", and not followed by a letter or digit of any
// script. An underscore next to an ID is Markdown emphasis or a word joiner, so it counts as a boundary. One pass
// replaces every token at once, so no replacement is looked at again. Tokens inside fenced code blocks and inline code
// spans are left as written and noted (in_code); a token the map does not hold is left and noted (not_in_archive). An ID
// glued to further letters or digits (SLICE-001a) is a different token and left alone, but when the ID it starts with
// is one the map changes it is noted (near_miss). 0.38.1: project_ids.py.

// IDWidths are the seven kinds an archive numbers, each with its width. A number that outgrows its width is written
// in full.
var IDWidths = map[string]int{"SLICE": 3, "EPIC": 3, "IDEA": 3, "PP": 2, "TN": 2, "PRD": 2, "DES": 2}

// RecordKinds are the records RewriteRecord knows.
var RecordKinds = []string{"project", "epic", "slice", "principles", "needs", "idea", "lookups", "idea_map", "prd_map", "prd_answers",
	"prd_meta", "design_meta", "design_map"}

var (
	idRE = regexp.MustCompile(`^(SLICE|EPIC|IDEA|PP|TN|PRD|DES)-([0-9]+)$`)
	// The spec validator's fence and inline-code patterns, so a token reads as code exactly where the validator reads it.
	fenceRE      = regexp.MustCompile("^\\s*(```|~~~)")
	inlineCodeRE = regexp.MustCompile("`[^`]*`")
	kinds        = []string{"SLICE", "EPIC", "IDEA", "PRD", "DES", "PP", "TN"}
)

// splitID is (prefix, digits) of an ID of one of the seven kinds with at least its kind's width of digits.
func splitID(ident string) (string, string, bool) {
	m := idRE.FindStringSubmatch(ident)
	if m == nil || len(m[2]) < IDWidths[m[1]] {
		return "", "", false
	}
	return m[1], m[2], true
}

// CheckMapping refuses a map that is not old ID to new ID of the same kind, one to one: a caller's mistake.
func CheckMapping(mapping map[string]string) error {
	seen := map[string]string{}
	olds := make([]string, 0, len(mapping))
	for old := range mapping {
		olds = append(olds, old)
	}
	sort.Strings(olds)
	for _, old := range olds {
		newID := mapping[old]
		ok, okNew := false, false
		var kindOld, kindNew string
		kindOld, _, ok = splitID(old)
		kindNew, _, okNew = splitID(newID)
		if !ok || !okNew || kindOld != kindNew {
			return fmt.Errorf("the map takes an ID to an ID of the same kind: %q -> %q", old, newID)
		}
		if was, dup := seen[newID]; dup {
			return fmt.Errorf("the map gives %s to both %s and %s", newID, was, old)
		}
		seen[newID] = old
	}
	return nil
}

func formatID(kind string, number int) string {
	return fmt.Sprintf("%s-%0*d", kind, IDWidths[kind], number)
}

// Numbering is old ID -> new ID for every incoming ID. For each kind, the incoming IDs sorted by number get
// firstFree[kind], firstFree[kind]+1, ... (gaps between them are closed); a kind whose first free number is nil keeps
// its IDs. A kind with incoming IDs and no entry in firstFree is refused, never guessed.
func Numbering(incoming map[string][]string, firstFree map[string]*int) (map[string]string, error) {
	out := map[string]string{}
	var kindsIn []string
	for k := range incoming {
		kindsIn = append(kindsIn, k)
	}
	sort.Strings(kindsIn)
	for _, kind := range kindsIn {
		if _, ok := IDWidths[kind]; !ok {
			return nil, fmt.Errorf("%q is not a kind an archive numbers", kind)
		}
		type entry struct {
			id string
			n  int
		}
		var found []entry
		seen := map[string]bool{}
		for _, ident := range incoming[kind] {
			k, digits, ok := splitID(ident)
			if !ok || k != kind {
				return nil, fmt.Errorf("%q is not a %s ID", ident, kind)
			}
			if seen[ident] {
				continue
			}
			seen[ident] = true
			n, _ := strconv.Atoi(digits)
			found = append(found, entry{ident, n})
		}
		if len(found) == 0 {
			continue
		}
		sort.Slice(found, func(i, j int) bool {
			a, b := found[i], found[j]
			if a.n != b.n {
				return a.n < b.n
			}
			if len(a.id) != len(b.id) {
				return len(a.id) < len(b.id)
			}
			return a.id < b.id
		})
		first, ok := firstFree[kind]
		if !ok {
			return nil, fmt.Errorf("no first free number given for %s", kind)
		}
		if first == nil {
			for _, e := range found {
				out[e.id] = e.id
			}
			continue
		}
		if *first < 1 {
			return nil, fmt.Errorf("the first free number for %s is a positive integer, not %d", kind, *first)
		}
		for i, e := range found {
			out[e.id] = formatID(kind, *first+i)
		}
	}
	return out, nil
}

// ---- text ----

// splitLines is the text as (content, line ending) pairs, split where Python's str.splitlines splits; joined back they
// are the text, character for character.
func splitLines(text string) [][2]string {
	var out [][2]string
	start := 0
	for i := 0; i < len(text); {
		r, size := utf8.DecodeRuneInString(text[i:])
		end := -1
		switch r {
		case '\r':
			end = i + 1
			if i+1 < len(text) && text[i+1] == '\n' {
				end = i + 2
			}
		case '\n', '\v', '\f', 0x1c, 0x1d, 0x1e, 0x85, 0x2028, 0x2029:
			end = i + size
		}
		if end >= 0 {
			out = append(out, [2]string{text[start:i], text[i:end]})
			start, i = end, end
			continue
		}
		i += size
	}
	if start < len(text) {
		out = append(out, [2]string{text[start:], ""})
	}
	return out
}

// alnum is a letter or digit of any script (Python's [^\W_]).
func alnum(r rune) bool { return unicode.IsLetter(r) || unicode.IsNumber(r) }

type tokenMatch struct {
	start, end int // in the line, bytes
	kind, id   string
	near       bool // an ID glued to a following letter or digit of another script
}

// tokens finds the ID-shaped runs of one line, as the token rule and the near-miss rule read them.
func tokens(line string) []tokenMatch {
	var out []tokenMatch
	for i := 0; i < len(line); {
		matched := false
		for _, kind := range kinds {
			if !strings.HasPrefix(line[i:], kind+"-") {
				continue
			}
			if i > 0 {
				before, _ := utf8.DecodeLastRuneInString(line[:i])
				if alnum(before) || before == '-' {
					continue
				}
			}
			j := i + len(kind) + 1
			k := j
			for k < len(line) && line[k] >= '0' && line[k] <= '9' {
				k++
			}
			if k == j {
				continue
			}
			after, _ := utf8.DecodeRuneInString(line[k:])
			glued := k < len(line) && alnum(after)
			out = append(out, tokenMatch{start: i, end: k, kind: kind, id: line[i:k], near: glued})
			if len(line[j:k]) < IDWidths[kind] {
				out[len(out)-1].kind = "" // shorter than its kind's width: not an ID
			}
			i, matched = k, true
			break
		}
		if !matched {
			_, size := utf8.DecodeRuneInString(line[i:])
			i += size
		}
	}
	return out
}

// backtickSpans is code spans as CommonMark reads them on one line: a run of n backticks up to the next run of n.
func backtickSpans(line string) [][2]int {
	var spans [][2]int
	n := len(line)
	for i := 0; i < n; {
		if line[i] != '`' {
			i++
			continue
		}
		j := i
		for j < n && line[j] == '`' {
			j++
		}
		width, k, closed := j-i, j, -1
		for k < n {
			if line[k] != '`' {
				k++
				continue
			}
			m := k
			for m < n && line[m] == '`' {
				m++
			}
			if m-k == width {
				closed = m
				break
			}
			k = m
		}
		if closed < 0 {
			i = j
		} else {
			spans = append(spans, [2]int{i, closed})
			i = closed
		}
	}
	return spans
}

func codeSpans(line string) [][2]int {
	var spans [][2]int
	for _, m := range inlineCodeRE.FindAllStringIndex(line, -1) {
		spans = append(spans, [2]int{m[0], m[1]})
	}
	return append(spans, backtickSpans(line)...)
}

type scanned struct {
	line       int // index
	start, end int // in the whole text
	id         string
	inside     bool
}

func scan(text string) ([]scanned, [][2]any) {
	var found []scanned
	var near [][2]any
	offset, inFence := 0, false
	for index, pair := range splitLines(text) {
		content := pair[0]
		fenceLine := fenceRE.MatchString(strings.TrimRightFunc(content, unicode.IsSpace))
		codeLine := inFence || fenceLine
		if fenceLine {
			inFence = !inFence
		}
		var spans [][2]int
		if !codeLine {
			spans = codeSpans(content)
		}
		for _, t := range tokens(content) {
			if t.kind == "" {
				continue
			}
			if t.near {
				near = append(near, [2]any{index, t.id})
				continue
			}
			inside := codeLine
			for _, s := range spans {
				if s[0] < t.end && t.start < s[1] {
					inside = true
				}
			}
			found = append(found, scanned{line: index, start: offset + t.start, end: offset + t.end, id: t.id, inside: inside})
		}
		offset += len(content) + len(pair[1])
	}
	return found, near
}

// TextID is one ID-shaped token in a text: its line (from 1), the ID, and whether it is inside code.
type TextID struct {
	Line   int    `json:"line"`
	ID     string `json:"id"`
	InCode bool   `json:"in_code"`
}

// IDsInText is every ID-shaped token in the text, in order.
func IDsInText(text string) []TextID {
	found, _ := scan(text)
	out := []TextID{}
	for _, s := range found {
		out = append(out, TextID{Line: s.line + 1, ID: s.id, InCode: s.inside})
	}
	return out
}

// TextNote is a token left as written for a person to check: why is in_code, not_in_archive or near_miss.
type TextNote struct {
	Line int    `json:"line"`
	ID   string `json:"id"`
	Why  string `json:"why"`
}

func rewriteText(text string, mapping map[string]string) (string, []TextNote) {
	found, near := scan(text)
	notes := []TextNote{}
	var b strings.Builder
	last, changed := 0, false
	for _, s := range found {
		to, known := mapping[s.id]
		switch {
		case s.inside:
			if !known || to != s.id { // left as written; a person checks it unless the map keeps it as it is
				notes = append(notes, TextNote{Line: s.line + 1, ID: s.id, Why: "in_code"})
			}
		case !known:
			notes = append(notes, TextNote{Line: s.line + 1, ID: s.id, Why: "not_in_archive"})
		case to != s.id:
			b.WriteString(text[last:s.start])
			b.WriteString(to)
			last, changed = s.end, true
		}
	}
	for _, n := range near {
		id := n[1].(string)
		// the ID it starts with: the token's own text, which tokens() cut at the digits
		if to, ok := mapping[id]; ok && to != id {
			notes = append(notes, TextNote{Line: n[0].(int) + 1, ID: id, Why: "near_miss"})
		}
	}
	sort.SliceStable(notes, func(i, j int) bool { return notes[i].Line < notes[j].Line })
	if !changed {
		return text, notes
	}
	b.WriteString(text[last:])
	return b.String(), notes
}

// RewriteText is the text with every token outside code replaced by the map's, all at once, and the notes.
// Everything else, line endings included, is as it was.
func RewriteText(text string, mapping map[string]string) (string, []TextNote, error) {
	if err := CheckMapping(mapping); err != nil {
		return "", nil, err
	}
	out, notes := rewriteText(text, mapping)
	return out, notes, nil
}

// ---- records ----

// RecordNote is a note of one field of a record: line is nil for an ID field.
type RecordNote struct {
	Field string `json:"field"`
	Line  *int   `json:"line"`
	ID    string `json:"id"`
	Why   string `json:"why"`
}

type pass struct {
	mapping map[string]string
	notes   []RecordNote
}

type rewriter func(value any, field string) any

func (p *pass) ident(value any, kinds []string, field string) any {
	s, ok := value.(string)
	if !ok {
		return value
	}
	kind, _, ok := splitID(s)
	if !ok || !slices.Contains(kinds, kind) {
		return value
	}
	to, known := p.mapping[s]
	if !known {
		p.notes = append(p.notes, RecordNote{Field: field, ID: s, Why: "not_in_archive"})
		return value
	}
	return to
}

func (p *pass) ids(kinds ...string) rewriter {
	return func(v any, field string) any { return p.ident(v, kinds, field) }
}

// rule rewrites a shipped rule SLICE-NNN/FR-NN: the slice part, the rule part kept.
func (p *pass) rule(value any, field string) any {
	s, ok := value.(string)
	if !ok || !strings.Contains(s, "/") {
		return value
	}
	head, tail, _ := strings.Cut(s, "/")
	to := p.ident(head, []string{"SLICE"}, field)
	if to == any(head) {
		return value
	}
	return to.(string) + "/" + tail
}

func (p *pass) text(value any, field string) any {
	s, ok := value.(string)
	if !ok {
		return value
	}
	out, notes := rewriteText(s, p.mapping)
	for _, n := range notes {
		line := n.Line
		p.notes = append(p.notes, RecordNote{Field: field, Line: &line, ID: n.ID, Why: n.Why})
	}
	return out
}

func (p *pass) at(record any, key string, rw rewriter, field string) {
	r, ok := record.(map[string]any)
	if !ok {
		return
	}
	if v, ok := r[key]; ok {
		if field == "" {
			field = key
		}
		r[key] = rw(v, field)
	}
}

func (p *pass) each(record any, key string, rw rewriter, field string) {
	r, ok := record.(map[string]any)
	if !ok {
		return
	}
	items, ok := r[key].([]any)
	if !ok {
		return
	}
	if field == "" {
		field = key
	}
	for n, item := range items {
		items[n] = rw(item, fmt.Sprintf("%s[%d]", field, n))
	}
}

// anything rewrites every ID or shipped rule held as a whole string anywhere inside a value (an idea's route details).
func (p *pass) anything(value any, field string) any {
	switch v := value.(type) {
	case map[string]any:
		for _, k := range sortedKeys(v) {
			v[k] = p.anything(v[k], field+"."+k)
		}
		return v
	case []any:
		for n, item := range v {
			v[n] = p.anything(item, fmt.Sprintf("%s[%d]", field, n))
		}
		return v
	case string:
		if head, _, ok := strings.Cut(v, "/"); ok {
			if _, _, isID := splitID(head); isID {
				return p.rule(v, field)
			}
		}
		return p.ident(v, kinds, field)
	}
	return value
}

func sortedKeys(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func dicts(value any) []map[string]any {
	list, _ := value.([]any)
	var out []map[string]any
	for _, item := range list {
		if m, ok := item.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

func sub(r map[string]any, key string) map[string]any {
	m, _ := r[key].(map[string]any)
	return m
}

func setProject(r map[string]any, projectID string) {
	if _, ok := r["project_id"]; ok && projectID != "" {
		r["project_id"] = projectID
	}
}

var specPathRE = regexp.MustCompile(`^(specs/slices/)(SLICE-[0-9]{3,})(-[a-z0-9]+(?:-[a-z0-9]+)*\.md)$`)

func rewriteRecordKind(p *pass, kind string, r map[string]any, projectID string) {
	switch kind {
	case "project":
		setProject(r, projectID)
		p.at(r, "name", p.text, "")
		p.at(r, "vision", p.text, "")
		p.each(r, "outcomes", p.text, "")
	case "epic":
		p.at(r, "epic_id", p.ids("EPIC"), "")
		setProject(r, projectID)
		if s := sub(r, "serves"); s != nil {
			p.at(s, "idea", p.ids("IDEA"), "serves.idea")
		}
		p.at(r, "title", p.text, "")
		p.each(r, "acceptance_criteria", p.text, "")
	case "slice":
		p.at(r, "slice_id", p.ids("SLICE"), "")
		setProject(r, projectID)
		p.at(r, "epic_id", p.ids("EPIC"), "")
		p.each(r, "dependencies", p.ids("SLICE"), "")
		if spec, ok := r["spec_path"].(string); ok {
			if m := specPathRE.FindStringSubmatch(spec); m != nil {
				r["spec_path"] = m[1] + p.ident(m[2], []string{"SLICE"}, "spec_path").(string) + m[3]
			}
		}
		if s := sub(r, "source"); s != nil {
			p.at(s, "prd_id", p.ids("PRD"), "source.prd_id")
		}
		if s := sub(r, "serves"); s != nil {
			p.at(s, "idea", p.ids("IDEA"), "serves.idea")
		}
		if s := sub(r, "small"); s != nil {
			p.at(s, "shipped_rule", p.rule, "small.shipped_rule")
		}
		p.at(r, "title", p.text, "")
		p.each(r, "open_questions", p.text, "")
		if s := sub(r, "widened"); s != nil {
			p.at(s, "reason", p.text, "widened.reason")
		}
		for n, item := range dicts(r["mocks"]) {
			p.at(item, "note", p.text, fmt.Sprintf("mocks[%d].note", n))
		}
	case "principles":
		setProject(r, projectID)
		for n, item := range dicts(r["principles"]) {
			where := fmt.Sprintf("principles[%d]", n)
			p.at(item, "id", p.ids("PP"), where+".id")
			for _, key := range []string{"title", "statement", "reason"} {
				p.at(item, key, p.text, where+"."+key)
			}
		}
	case "needs":
		setProject(r, projectID)
		for n, item := range dicts(r["needs"]) {
			where := fmt.Sprintf("needs[%d]", n)
			p.at(item, "need_id", p.ids("TN"), where+".need_id")
			for _, key := range []string{"statement", "why"} {
				p.at(item, key, p.text, where+"."+key)
			}
		}
	case "idea":
		p.at(r, "idea_id", p.ids("IDEA"), "")
		if s := sub(r, "source"); s != nil && s["kind"] == "change" {
			p.at(s, "rule", p.rule, "source.rule")
		}
		if s := sub(r, "made"); s != nil {
			p.each(s, "epics", p.ids("EPIC"), "made.epics")
			p.each(s, "slices", p.ids("SLICE"), "made.slices")
		}
		if route := sub(r, "route"); route != nil {
			p.at(route, "details", p.anything, "route.details")
			if counted := sub(route, "counted"); counted != nil {
				p.at(counted, "high_risk_not_determined", p.anything, "route.counted.high_risk_not_determined")
			}
			p.at(route, "why", p.text, "route.why")
		}
		p.at(r, "title", p.text, "")
		if s := sub(r, "verdict"); s != nil {
			p.at(s, "reason", p.text, "verdict.reason")
		}
		if lookback := sub(r, "lookback"); lookback != nil {
			for _, group := range []string{"outcomes", "assumptions"} {
				entries := sub(lookback, group)
				for _, ident := range sortedKeys(entries) {
					if entry, ok := entries[ident].(map[string]any); ok {
						p.at(entry, "note", p.text, fmt.Sprintf("lookback.%s.%s.note", group, ident))
					}
				}
			}
		}
	case "lookups":
		p.at(r, "idea_id", p.ids("IDEA"), "")
		for n, item := range dicts(r["shipped_rules"]) {
			p.at(item, "rule", p.rule, fmt.Sprintf("shipped_rules[%d].rule", n))
			p.at(item, "epic_id", p.ids("EPIC"), fmt.Sprintf("shipped_rules[%d].epic_id", n))
		}
		for n, item := range dicts(r["similar"]) {
			p.at(item, "idea", p.ids("IDEA"), fmt.Sprintf("similar[%d].idea", n))
		}
		for n, item := range dicts(r["principles"]) {
			p.at(item, "id", p.ids("PP"), fmt.Sprintf("principles[%d].id", n))
		}
		for _, group := range []string{"shipped_rules", "similar", "principles", "policies"} {
			for n, item := range dicts(r[group]) {
				p.at(item, "note", p.text, fmt.Sprintf("%s[%d].note", group, n))
			}
		}
	case "prd_meta":
		p.at(r, "prd_id", p.ids("PRD"), "")
	case "design_meta":
		p.at(r, "design_id", p.ids("DES"), "")
	case "prd_answers":
		p.at(r, "slice_id", p.ids("SLICE"), "")
		p.at(r, "prd_id", p.ids("PRD"), "")
		for n, item := range dicts(r["answers"]) {
			for _, key := range []string{"question", "answer"} {
				p.at(item, key, p.text, fmt.Sprintf("answers[%d].%s", n, key))
			}
		}
	case "design_map":
		p.at(r, "design_id", p.ids("DES"), "")
		for n, item := range dicts(r["conflicts"]) {
			p.at(item, "against", p.ids("PP", "TN"), fmt.Sprintf("conflicts[%d].against", n))
			for _, key := range []string{"note", "reason"} {
				p.at(item, key, p.text, fmt.Sprintf("conflicts[%d].%s", n, key))
			}
		}
		topics := sub(r, "topics")
		for _, topic := range sortedKeys(topics) {
			if entry, ok := topics[topic].(map[string]any); ok {
				for _, key := range []string{"summary", "missing"} {
					p.at(entry, key, p.text, fmt.Sprintf("topics.%s.%s", topic, key))
				}
			}
		}
		for n, item := range dicts(r["other"]) {
			p.at(item, "summary", p.text, fmt.Sprintf("other[%d].summary", n))
		}
	}
}

// rewriteMap is an idea's map or a PRD's map: the owner's ID, each map slice's epic and dependencies where they are IDs
// (a map key is not an ID and stays), what apply made, and the people's words.
func rewriteMap(p *pass, r map[string]any, idKey, idKind string) {
	p.at(r, idKey, p.ids(idKind), "")
	for n, item := range dicts(r["epics"]) {
		p.at(item, "title", p.text, fmt.Sprintf("epics[%d].title", n))
		p.each(item, "criteria", p.text, fmt.Sprintf("epics[%d].criteria", n))
	}
	for n, item := range dicts(r["slices"]) {
		where := fmt.Sprintf("slices[%d]", n)
		p.at(item, "epic", p.ids("EPIC"), where+".epic")
		p.each(item, "depends_on", p.ids("SLICE"), where+".depends_on")
		p.at(item, "title", p.text, where+".title")
		p.at(item, "scope", p.text, where+".scope")
	}
	if applied := sub(r, "applied"); applied != nil {
		for _, g := range []struct{ group, kind string }{{"epics", "EPIC"}, {"slices", "SLICE"}} {
			made := sub(applied, g.group)
			for _, key := range sortedKeys(made) {
				made[key] = p.ident(made[key], []string{g.kind}, fmt.Sprintf("applied.%s.%s", g.group, key))
			}
		}
	}
	settled := sub(r, "settled")
	for _, key := range sortedKeys(settled) {
		if entry, ok := settled[key].(map[string]any); ok {
			p.at(entry, "reason", p.text, fmt.Sprintf("settled.%s.reason", key))
		}
	}
}

// RewriteRecord is a new record of kind with its ID fields rewritten by exact value and its people's text by the
// token rule, and the notes of every field. projectID, when not "", replaces the record's project_id (joining); ""
// keeps it. Every other field is left exactly as it was.
func RewriteRecord(kind string, record jsontext.Value, mapping map[string]string, projectID string) (jsontext.Value, []RecordNote, error) {
	if !slices.Contains(RecordKinds, kind) {
		return nil, nil, fmt.Errorf("%q is not a record kind; one of: %s", kind, strings.Join(RecordKinds, ", "))
	}
	if projectID != "" && !ProjectRE.MatchString(projectID) {
		return nil, nil, fmt.Errorf("%q is not a project ID", projectID)
	}
	if err := CheckMapping(mapping); err != nil {
		return nil, nil, err
	}
	var r map[string]any
	if record.Kind() != '{' || json.Unmarshal(record, &r) != nil {
		return nil, nil, fmt.Errorf("a record is a JSON object")
	}
	p := &pass{mapping: mapping}
	if kind == "idea_map" {
		rewriteMap(p, r, "idea_id", "IDEA")
	} else if kind == "prd_map" {
		rewriteMap(p, r, "prd_id", "PRD")
	} else {
		rewriteRecordKind(p, kind, r, projectID)
	}
	out, err := json.Marshal(r, json.Deterministic(true))
	if err != nil {
		return nil, nil, err
	}
	if p.notes == nil {
		p.notes = []RecordNote{}
	}
	return out, p.notes, nil
}

// ---- file and folder names ----

const mapKey = `[A-Za-z][A-Za-z0-9-]{0,31}`

var fixedPaths = []string{"product/project.json", "product/principles.json", "product/needs.json"}

var pathForms = []*regexp.Regexp{
	regexp.MustCompile(`^(specs/slices/)(SLICE-[0-9]{3,})(-[a-z0-9]+(?:-[a-z0-9]+)*\.md)$`),
	regexp.MustCompile(`^(product/intents/)(SLICE-[0-9]{3,})(\.md)$`),
	regexp.MustCompile(`^(product/slices/)(SLICE-[0-9]{3,})(\.json)$`),
	regexp.MustCompile(`^(product/epics/)(EPIC-[0-9]{3,})(\.json)$`),
	regexp.MustCompile(`^(product/mocks/)(SLICE-[0-9]{3,})(/?|/[0-9a-f]{64}\.(?:png|jpg))$`),
	regexp.MustCompile(`^(product/ideas/)(IDEA-[0-9]{3,})(\.json|\.lookups\.json|\.map\.json)$`),
	regexp.MustCompile(`^(product/briefs/)(IDEA-[0-9]{3,})(\.md|\.case\.md)$`),
	regexp.MustCompile(`^(product/prds/)(PRD-[0-9]{2,})(/?|/prd\.json|/document\.md|/document\.txt|/map\.json|/answers/?|/answers/` + mapKey + `\.json)$`),
	regexp.MustCompile(`^(product/designs/)(DES-[0-9]{2,})(/?|/import\.json|/design\.md|/design\.txt|/map\.json)$`),
}

// Rename is a draft-relative path (a file of a project's draft, or an ID's folder) with its ID part replaced by the
// map's. project.json, principles.json and needs.json come back as they are. Any other path, or an ID the map does not
// hold, is refused: a file is never placed under a name the map did not give.
func Rename(relative string, mapping map[string]string) (string, error) {
	if err := CheckMapping(mapping); err != nil {
		return "", err
	}
	if slices.Contains(fixedPaths, relative) {
		return relative, nil
	}
	for _, form := range pathForms {
		if m := form.FindStringSubmatch(relative); m != nil {
			to, ok := mapping[m[2]]
			if !ok {
				return "", fmt.Errorf("%s in %s is not in the map", m[2], relative)
			}
			return m[1] + to + m[3], nil
		}
	}
	return "", fmt.Errorf("%q is not a path of a project's draft", relative)
}
