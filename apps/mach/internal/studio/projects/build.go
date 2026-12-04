package projects

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"mach/internal/cli"
	"mach/internal/policies"
	"mach/internal/slice"
	"mach/internal/studio/product"
	"mach/internal/work"
)

// The numbers (M21 section 4.3) and the rewrite (section 5): every ID the archive holds gets the next free number in
// this project (joining) or keeps its own (a new project, unless that kind clashes); every file the import writes is
// rewritten in memory, through the reference rewriter, before anything is placed.

var pointerLineRE = regexp.MustCompile(`^\s*[-*+]\s+(.*?)\s*\(Deferred to (SLICE-[0-9]{3,})\)\.?\s*$`)

var nouns = map[string]string{"SLICE": "slice", "EPIC": "epic", "IDEA": "idea", "PP": "principle", "TN": "technical need", "PRD": "PRD", "DES": "design"}

// incomingIDs is every ID of the seven kinds the archive holds, and every slice ID a spec reserves with a (Deferred
// to SLICE-NNN) pointer.
func incomingIDs(in *incoming) map[string][]string {
	sliceIDs := map[string]bool{}
	for id := range in.slices {
		sliceIDs[id] = true
	}
	for _, spec := range in.specs {
		for _, line := range lines(spec[1]) {
			if m := pointerLineRE.FindStringSubmatch(line); m != nil {
				sliceIDs[m[2]] = true
			}
		}
	}
	ids := map[string][]string{"SLICE": keys(sliceIDs), "EPIC": keys(in.epics), "IDEA": keys(in.ideas)}
	for _, item := range list(in.principles, "principles") {
		if p, ok := item.(map[string]any); ok {
			ids["PP"] = append(ids["PP"], str(p, "id"))
		}
	}
	for _, item := range list(in.needs, "needs") {
		if p, ok := item.(map[string]any); ok {
			ids["TN"] = append(ids["TN"], str(p, "need_id"))
		}
	}
	sort.Strings(ids["PP"])
	sort.Strings(ids["TN"])
	for _, id := range keys(in.documents) {
		ids[prefix(id)] = append(ids[prefix(id)], id)
	}
	return ids
}

// counted is every number in use here, by kind, from everything today's allocators count and from GitHub read now.
func (s *Studio) counted(c *cli.Call, needs Needs) (map[string]map[int]bool, map[string]map[string]any, GitHubNumbers, error) {
	used := map[string]map[int]bool{}
	how := map[string]map[string]any{}
	for _, kind := range kinds {
		used[kind] = map[int]bool{}
		how[kind] = map[string]any{}
	}
	numbers, err := s.githubNumbers(c)
	if err != nil {
		return nil, nil, GitHubNumbers{}, err
	}
	inUse, pointers := work.SliceIDs(s.Project)
	for n := range inUse {
		used["SLICE"][n] = true
	}
	for n := range pointers {
		used["SLICE"][n] = true
	}
	for _, n := range numbers.Slices {
		used["SLICE"][n] = true
	}
	shared, notes, originRead := sharedSliceIDs(c, needs)
	for _, n := range shared {
		used["SLICE"][n] = true
	}
	if notes == nil {
		notes = []string{}
	}
	how["SLICE"] = map[string]any{"github_read": numbers.Checked, "origin_main_read": originRead, "notes": notes}

	for _, n := range numbers.Epics {
		used["EPIC"][n] = true
	}
	for _, root := range []string{s.Project, s.Draft} {
		for _, path := range listFiles(filepath.Join(root, "product", "epics"), func(name string) bool {
			return epicIDRE.MatchString(strings.TrimSuffix(name, ".json")) && strings.HasSuffix(name, ".json")
		}) {
			used["EPIC"][number(strings.TrimSuffix(filepath.Base(path), ".json"))] = true
		}
	}
	how["EPIC"] = map[string]any{"github_read": numbers.Checked}

	for _, set := range []struct{ kind, rel, list, key string }{{"PP", principlesRel, "principles", "id"}, {"TN", needsRel, "needs", "need_id"}} {
		if o, ok := readObj(s.draftPath(set.rel)); ok {
			for _, item := range list(o, set.list) {
				if p, ok := item.(map[string]any); ok && regexp.MustCompile(`^`+set.kind+`-[0-9]+$`).MatchString(str(p, set.key)) {
					used[set.kind][number(str(p, set.key))] = true
				}
			}
		}
		how[set.kind] = map[string]any{"github_read": numbers.SectionsRead}
	}
	for _, n := range numbers.Principles {
		used["PP"][n] = true
	}
	for _, n := range numbers.Needs {
		used["TN"][n] = true
	}

	for _, id := range s.ideaIDs() {
		used["IDEA"][number(id)] = true
	}
	for _, n := range numbers.Ideas {
		used["IDEA"][n] = true
	}
	how["IDEA"] = map[string]any{"github_read": numbers.IdeasListed}

	for _, d := range [][2]string{{"PRD", "prds"}, {"DES", "designs"}} {
		for _, id := range s.documentIDs(d[1], d[0]) {
			used[d[0]][number(id)] = true
		}
		how[d[0]] = map[string]any{"github_read": nil}
	}
	for _, kind := range kinds {
		reserved := ReservedNumbers(s.Project, kind)
		for _, n := range reserved {
			used[kind][n] = true
		}
		if reserved == nil {
			reserved = []int{}
		}
		how[kind]["reserved_by_unfinished_import"] = reserved
		how[kind]["highest_used"] = highest(used[kind])
	}
	return used, how, numbers, nil
}

func highest(set map[int]bool) int {
	top := 0
	for n := range set {
		top = max(top, n)
	}
	return top
}

// numbering is the map and, for a new project, why a kind was numbered after all. fixed: incoming IDs that take
// an ID already here (a principle that says the same as one of this project's), given no number of their own.
func numbering(mode string, incoming map[string][]string, used map[string]map[int]bool, fixed map[string]string) (map[string]string, []string, error) {
	rest := map[string][]string{}
	for kind, ids := range incoming {
		for _, id := range ids {
			if _, ok := fixed[id]; !ok {
				rest[kind] = append(rest[kind], id)
			}
		}
	}
	firstFree := map[string]*int{}
	var why []string
	for _, kind := range kinds {
		if len(rest[kind]) == 0 {
			continue
		}
		free := highest(used[kind]) + 1
		if mode == "join" {
			firstFree[kind] = &free
			continue
		}
		var clash []string
		for _, id := range rest[kind] {
			if used[kind][number(id)] {
				clash = append(clash, id)
			}
		}
		clash = byNumber(clash)
		if len(clash) == 0 {
			firstFree[kind] = nil
			continue
		}
		firstFree[kind] = &free
		others := ""
		if len(clash) > 5 {
			others = " and others"
		}
		verb := "are"
		if len(clash) == 1 {
			verb = "is"
		}
		why = append(why, listing(first(clash, 5))+others+" "+verb+" already used in this repository, so every "+nouns[kind]+
			" that comes in takes the next free number, from "+formatID(kind, free)+".")
	}
	mapping, err := product.Numbering(rest, firstFree)
	if err != nil {
		return nil, nil, err
	}
	for old, now := range fixed {
		mapping[old] = now
	}
	return mapping, why, nil
}

// byKind is the map as the result lists it: {SLICE: [[old, new], ...], ...}.
func byKind(mapping map[string]string) map[string][][2]string {
	out := map[string][][2]string{}
	for _, kind := range kindOrder {
		out[kind] = [][2]string{}
	}
	olds := keys(mapping)
	sort.SliceStable(olds, func(i, j int) bool {
		if prefix(olds[i]) != prefix(olds[j]) {
			return prefix(olds[i]) < prefix(olds[j])
		}
		if number(olds[i]) != number(olds[j]) {
			return number(olds[i]) < number(olds[j])
		}
		return olds[i] < olds[j]
	})
	for _, old := range olds {
		out[prefix(old)] = append(out[prefix(old)], [2]string{old, mapping[old]})
	}
	return out
}

// joined is what joining keeps of this project's principles: the incoming ones that say the same as one here, this
// project's as they stood when the import started, and that day. From the record when resuming, so the same import
// always writes the same bytes.
type joined struct {
	matched map[string]Matched
	here    []HerePrinciple
	day     string
}

// built is everything the import writes, rewritten, with the notes for a person, all in memory.
type built struct {
	steps                []step
	files                map[string][]byte
	owners               map[string]string // draft-relative path -> the new ID it belongs to
	principles           []obj
	needs                []obj
	needsNone            []any
	needsNoneSet         bool
	order                map[string][]string
	notes                map[string]string
	checkByHand          []Note
	notInArchive         []Note
	shippedRules         []ShippedRuleRow
	acceptedConcerns     []Concern
	policyRows           []string
	verdictsStale        []string
	sliceOrder           []string
	linksDropped         []LinkDropped
	noneLeftBehind       []string
	notAssessed          []RowWritten
	aligned              []Aligned
	dependenciesAdded    []DependencyRow
	notAssessedUnvouched []Unvouched
}

type step struct {
	name string
	rels []string
}

// Note is an ID the rewriter left as written, for a person to see.
type Note struct {
	File  string `json:"file"`
	Line  *int   `json:"line"`
	ID    string `json:"id"`
	Field string `json:"field,omitzero"`
	Why   string `json:"why"`
	Here  string `json:"here,omitzero"`
}

// ShippedRuleRow is a place that names a rule that had shipped in the old repository.
type ShippedRuleRow struct {
	File        string `json:"file"`
	Line        *int   `json:"line"`
	Of          string `json:"of"`
	Rule        string `json:"rule"`
	Where       string `json:"where"`
	InForceHere *bool  `json:"in_force_here"`
	CameWith    bool   `json:"came_with_the_project"`
}

// Concern is an accepted policy concern inside a spec that came.
type Concern struct {
	Slice      string `json:"slice"`
	File       string `json:"file"`
	Line       int    `json:"line"`
	Policy     string `json:"policy"`
	Resolution string `json:"resolution"`
	Words      string `json:"words"`
}

// LinkDropped is a link to something that did not come with the project, taken out.
type LinkDropped struct {
	File  string `json:"file"`
	Field string `json:"field"`
	ID    string `json:"id"`
	How   string `json:"how"`
	Words string `json:"words"`
}

// Aligned is a row that now quotes a principle as it is here.
type Aligned struct {
	Slice     string `json:"slice"`
	File      string `json:"file"`
	Principle string `json:"principle"`
	Line      int    `json:"line"`
	Words     string `json:"words"`
}

// DependencyRow is a slice that names a rule of one that came with it.
type DependencyRow struct {
	Slice string `json:"slice"`
	On    string `json:"on"`
	Rule  string `json:"rule"`
	Added bool   `json:"added"`
	Words string `json:"words"`
}

// Unvouched is a carried Not assessed row the archive's facts do not vouch for.
type Unvouched struct {
	Slice     string `json:"slice"`
	Principle string `json:"principle"`
	File      string `json:"file"`
	Line      int    `json:"line"`
	Words     string `json:"words"`
}

func (b *built) add(name, rel string, data []byte, owner string) {
	if _, ok := b.files[rel]; ok {
		panic(rel + " would be written twice") // two IDs mapped to one path: the map is built so this cannot happen
	}
	b.files[rel] = data
	b.owners[rel] = owner
	for i := range b.steps {
		if b.steps[i].name == name {
			b.steps[i].rels = append(b.steps[i].rels, rel)
			return
		}
	}
	b.steps = append(b.steps, step{name, []string{rel}})
}

// links: links to IDs the archive does not hold. When numbers are given out again (joining, or a kind numbered on
// in a new project), such an ID names another item here, or will, so a link that records what was made loses the
// entry, a single link field is cleared where the record's shape allows it, and each is listed.
type links struct {
	in         *incoming
	known      map[string]bool
	renumbered map[string]bool
	out        *built
}

func (l *links) gone(v any) bool {
	id, ok := v.(string)
	if !ok {
		return false
	}
	kind, isID := splitID(id)
	return isID && !l.known[id] && l.renumbered[kind]
}

func (l *links) ruleGone(v any) bool {
	rule, ok := v.(string)
	head, _, has := strings.Cut(rule, "/")
	return ok && has && l.gone(head)
}

func (l *links) note(file, field, id, how string) {
	words := id + " did not come with the project; here that number is, or will be, another item, so it was taken out of " + field + "."
	if how == "cleared" {
		words = id + " did not come with the project; here that number is, or will be, another item, so " + field + " was cleared."
	}
	l.out.linksDropped = append(l.out.linksDropped, LinkDropped{File: file, Field: field, ID: id, How: how, Words: words})
}

// cut is the record with links to IDs not in the archive taken out; nil when the whole record goes (drafted answers
// for a slice that did not come).
func (l *links) cut(kind, owner string, record obj, file string) obj {
	if len(l.renumbered) == 0 {
		return record
	}
	data := clone(record)
	if kind == "epic" || kind == "slice" {
		if serves := child(data, "serves"); serves != nil && l.gone(serves["idea"]) {
			delete(data, "serves")
			l.note(file, "serves", str(serves, "idea"), "cleared")
		}
	}
	if kind == "slice" {
		if source := child(data, "source"); source != nil && l.gone(source["prd_id"]) {
			delete(data, "source")
			l.note(file, "source", str(source, "prd_id"), "cleared")
		}
	}
	if kind == "idea" {
		if made := child(data, "made"); made != nil {
			for _, group := range []string{"epics", "slices"} {
				items, ok := made[group].([]any)
				if !ok {
					continue
				}
				kept := []any{}
				for _, item := range items {
					if l.gone(item) {
						l.note(file, "made."+group, item.(string), "dropped")
						continue
					}
					kept = append(kept, item)
				}
				made[group] = kept
			}
		}
		if source := child(data, "source"); source != nil && str(source, "kind") == "change" && l.ruleGone(source["rule"]) {
			l.in.ideaSources[owner] = map[string]any{"kind": "change", "rule": str(source, "rule")}
			data["source"] = obj{"kind": "moved"}
			head, _, _ := strings.Cut(str(source, "rule"), "/")
			l.note(file, "source", head, "cleared")
		}
	}
	if kind == "lookups" {
		for _, g := range [][2]string{{"shipped_rules", "rule"}, {"similar", "idea"}, {"principles", "id"}} {
			items, ok := data[g[0]].([]any)
			if !ok {
				continue
			}
			kept := []any{}
			for _, entry := range items {
				item, _ := entry.(map[string]any)
				value := item[g[1]]
				if (g[1] == "rule" && l.ruleGone(value)) || (g[1] != "rule" && l.gone(value)) {
					head, _, _ := strings.Cut(value.(string), "/")
					l.note(file, g[0], head, "dropped")
					continue
				}
				if g[0] == "shipped_rules" && l.gone(item["epic_id"]) {
					l.note(file, "shipped_rules epic_id", str(item, "epic_id"), "cleared")
					item = clone(item)
					item["epic_id"] = nil
				}
				kept = append(kept, item)
			}
			data[g[0]] = kept
		}
	}
	if kind == "idea_map" || kind == "prd_map" {
		if applied := child(data, "applied"); applied != nil {
			for _, group := range []string{"epics", "slices"} {
				made := child(applied, group)
				for _, key := range keys(made) {
					if l.gone(made[key]) {
						l.note(file, "applied."+group, made[key].(string), "dropped")
						delete(made, key)
					}
				}
			}
		}
		for _, entry := range list(data, "slices") {
			item, _ := entry.(map[string]any)
			depends, ok := item["depends_on"].([]any)
			if !ok {
				continue
			}
			kept := []any{}
			for _, d := range depends {
				if l.gone(d) {
					l.note(file, "slice "+str(item, "key")+"'s depends_on", d.(string), "dropped")
					continue
				}
				kept = append(kept, d)
			}
			item["depends_on"] = kept
		}
	}
	if kind == "prd_answers" && l.gone(data["slice_id"]) {
		l.note(file, "the drafted answers", str(data, "slice_id"), "dropped")
		return nil
	}
	return data
}

// linksThatCannotGo: a link to an ID the archive does not hold, in a field the record cannot do without, refuses
// the import in either mode and before GitHub is read: a small change's shipped rule, a map slice's epic and a
// design conflict's principle or need.
func linksThatCannotGo(in *incoming, incoming map[string][]string) error {
	known := map[string]bool{}
	for _, ids := range incoming {
		for _, id := range ids {
			known[id] = true
		}
	}
	stop := func(what string) error {
		return refuseUnchanged(in.label + " cannot be brought in as it is: " + what + " Export it again from the old repository with that item in the project.")
	}
	for _, id := range keys(in.slices) {
		rule := str(child(in.slices[id], "small"), "shipped_rule")
		head, _, _ := strings.Cut(rule, "/")
		if rule != "" && !known[head] {
			return stop(id + " is a small change to " + rule + ", and " + head + " did not come with the project, so that rule would be another slice's here.")
		}
	}
	maps := map[string]obj{}
	for id, m := range in.ideaMaps {
		maps[id] = m
	}
	for id, d := range in.documents {
		if prefix(id) == "PRD" && d.mapping != nil {
			maps[id] = d.mapping
		}
	}
	for _, id := range keys(maps) {
		for _, entry := range list(maps[id], "slices") {
			item, _ := entry.(map[string]any)
			epic := str(item, "epic")
			if epicIDRE.MatchString(epic) && !known[epic] {
				return stop("the map of " + id + " puts its slice " + str(item, "key") + " under " + epic + ", which did not come with the project.")
			}
		}
	}
	for _, id := range keys(in.documents) {
		d := in.documents[id]
		if prefix(id) != "DES" || d.mapping == nil {
			continue
		}
		for _, entry := range list(d.mapping, "conflicts") {
			item, _ := entry.(map[string]any)
			against := str(item, "against")
			if (prefix(against) == "PP" || prefix(against) == "TN") && !known[against] {
				n, _ := whole(item["n"])
				return stop(sprintf("conflict %d of %s is against %s, which did not come with the project.", n, id, against))
			}
		}
	}
	return nil
}

// build is every file the import writes, rewritten in memory.
func (s *Studio) build(needs Needs, in *incoming, mapping map[string]string, mode, into string, j joined) (*built, error) {
	out := &built{files: map[string][]byte{}, owners: map[string]string{}, order: map[string][]string{}, notes: map[string]string{}}
	pid := "" // a new project keeps the archive's project ID; joining writes this project's
	if mode == "join" {
		pid = into
	}
	renumbered := map[string]bool{}
	for old, now := range mapping {
		if mode == "join" || old != now {
			renumbered[prefix(old)] = true
		}
	}
	if mode == "join" {
		for _, kind := range kinds {
			renumbered[kind] = true
		}
	}
	known := map[string]bool{}
	for id := range mapping {
		known[id] = true
	}
	l := &links{in: in, known: known, renumbered: renumbered, out: out}
	noted := func(file string, notes []idNote) {
		for _, n := range notes {
			row := Note{File: file, Line: n.Line, ID: n.ID, Field: n.Field}
			switch n.Why {
			case "in_code":
				row.Why = "inside code in the text; left as written"
				out.checkByHand = append(out.checkByHand, row)
			case "near_miss":
				row.Why = n.ID + " with more letters or digits after it; left as written, though " + n.ID + " is now " + mapping[n.ID]
				out.checkByHand = append(out.checkByHand, row)
			default:
				row.Why = "not in the archive; left as written"
				out.notInArchive = append(out.notInArchive, row)
			}
		}
	}
	var failed error
	record := func(kind string, data obj, file, owner string) obj {
		data = l.cut(kind, owner, data, file)
		if data == nil || failed != nil {
			return nil
		}
		value, notes, err := product.RewriteRecord(kind, toValue(data), mapping, pid)
		if err != nil {
			failed = err
			return nil
		}
		noted(file, recordNotes(notes))
		o, err := fromValue(value)
		if err != nil {
			failed = err
			return nil
		}
		return o
	}
	text := func(value, file string) string {
		now, notes, err := product.RewriteText(value, mapping)
		if err != nil {
			if failed == nil {
				failed = err
			}
			return value
		}
		noted(file, textNotes(notes))
		return now
	}

	// 1. PRD and design folders: the documents byte for byte, their records with IDs rewritten.
	for _, id := range byKindAndNumber(keys(in.documents)) {
		d := in.documents[id]
		kind, now := prefix(id), mapping[id]
		metaKind, mapKind, metaName := "design_meta", "design_map", "import.json"
		if kind == "PRD" {
			metaKind, mapKind, metaName = "prd_meta", "prd_map", "prd.json"
		}
		out.add("documents", relDocument(kind, now, d.name), d.raw, now)
		metaRel := relDocument(kind, now, metaName)
		out.add("documents", metaRel, canonical(record(metaKind, d.meta, metaRel, id)), now)
		if d.mapping != nil {
			mapRel := relDocument(kind, now, "map.json")
			out.add("documents", mapRel, canonical(record(mapKind, d.mapping, mapRel, id)), now)
		}
		for _, key := range keys(d.answers) {
			rel := relDocument(kind, now, "answers/"+key+".json")
			if kept := record("prd_answers", d.answers[key], rel, id); kept != nil {
				out.add("documents", rel, canonical(kept), now)
			}
		}
	}
	// 2. Design mocks, byte for byte, in the renamed slice's folder.
	for _, id := range keys(in.mocks) {
		for _, digest := range keys(in.mocks[id]) {
			m := in.mocks[id][digest]
			out.add("mocks", relMock(mapping[id], digest, m.ext), m.data, mapping[id])
		}
	}
	// 3. Ideas: records, lookups, maps, briefs and cases.
	for _, id := range byNumber(keys(in.ideas)) {
		now := mapping[id]
		ideaRel := relIdea(now, "idea")
		idea := record("idea", in.ideas[id], ideaRel, id)
		if failed != nil {
			return nil, failed
		}
		out.add("ideas", ideaRel, canonical(idea), now)
		var lookups obj
		if l, ok := in.lookups[id]; ok {
			rel := relIdea(now, "lookups")
			lookups = record("lookups", l, rel, id)
			out.add("ideas", rel, canonical(lookups), now)
		}
		if m, ok := in.ideaMaps[id]; ok {
			rel := relIdea(now, "idea_map")
			out.add("ideas", rel, canonical(record("idea_map", m, rel, id)), now)
		}
		if brief, ok := in.briefs[id]; ok {
			rel := relIdea(now, "brief")
			rewritten := text(brief, rel)
			out.add("ideas", rel, []byte(rewritten), now)
			if v := child(idea, "verdict"); rewritten != brief && v != nil && str(v, "brief_sha256") == sha([]byte(brief)) {
				out.verdictsStale = append(out.verdictsStale, now)
			}
			for n, line := range lines(rewritten) {
				if regexp.MustCompile(`^\s*[-*+]\s+Shipped rules:`).MatchString(line) {
					for _, rule := range regexp.MustCompile(`SLICE-[0-9]{3,}/(?:INV-[0-9]{2,}|FR-[0-9]{2,}|R[0-9]+)`).FindAllString(line, -1) {
						at := n + 1
						out.shippedRules = append(out.shippedRules, ShippedRuleRow{File: rel, Line: &at, Of: now, Rule: rule, Where: "brief"})
					}
				}
			}
		}
		if c, ok := in.cases[id]; ok {
			rel := relIdea(now, "case")
			out.add("ideas", rel, []byte(text(c, rel)), now)
		}
		if source := child(idea, "source"); str(source, "kind") == "change" {
			out.shippedRules = append(out.shippedRules, ShippedRuleRow{File: ideaRel, Of: now, Rule: str(source, "rule"), Where: "idea_source"})
		}
		for _, entry := range list(lookups, "shipped_rules") {
			if item, ok := entry.(map[string]any); ok && str(item, "rule") != "" {
				out.shippedRules = append(out.shippedRules, ShippedRuleRow{File: relIdea(now, "lookups"), Of: now, Rule: str(item, "rule"), Where: "lookups"})
			}
		}
	}
	// 4. The project, for a new project only (placed before the principles and needs, which name it).
	if mode == "new" {
		out.add("project", projectRel, canonical(record("project", in.project, projectRel, "")), in.projectID())
	}
	// 5. Principles and needs, merged by ID when placed.
	if in.principles != nil {
		matchedHere := map[string]bool{}
		for old := range j.matched {
			matchedHere[mapping[old]] = true
		}
		for _, item := range list(record("principles", in.principles, principlesRel, ""), "principles") {
			if p, ok := item.(map[string]any); ok && !matchedHere[str(p, "id")] {
				out.principles = append(out.principles, p)
			}
		}
	}
	if in.needs != nil {
		rewritten := record("needs", in.needs, needsRel, "")
		for _, item := range list(rewritten, "needs") {
			if p, ok := item.(map[string]any); ok {
				out.needs = append(out.needs, p)
			}
		}
		none, _ := rewritten["none"].([]any)
		if mode == "new" {
			out.needsNone, out.needsNoneSet = none, true
			if out.needsNone == nil {
				out.needsNone = []any{}
			}
		} else {
			out.noneLeftBehind = strs(rewritten["none"])
		}
	}
	if failed != nil {
		return nil, failed
	}
	// 6. Epics.
	for _, id := range byNumber(keys(in.epics)) {
		now := mapping[id]
		rel := relEpic(now)
		epic := record("epic", in.epics[id], rel, id)
		delete(epic, "tracking")
		out.add("epics", rel, canonical(epic), now)
	}
	// 7. Specs and whys.
	for _, id := range byNumber(keys(in.slices)) {
		now := mapping[id]
		if spec, ok := in.specs[id]; ok {
			rel := relSpec(now, spec[0])
			rewritten := text(spec[1], rel)
			if specHeading(rewritten) != now {
				panic(rel + ": its title no longer names " + now) // both come from the same map
			}
			superseded := str(in.slices[id], "status") == "superseded"
			if !superseded && (len(in.facts.notAssessed) > 0 || strings.Contains(rewritten, "**Not assessed:**")) {
				rewritten = carriedRows(out, rel, now, id, rewritten, mapping, in, j, needs)
			}
			if mode == "join" && !superseded {
				rewritten = principleRowsBroughtIn(out, rel, now, rewritten, mapping, j, in.name())
			}
			out.add("specs", rel, []byte(rewritten), now)
			specNotes(out, rel, now, rewritten)
		}
		if intent, ok := in.intents[id]; ok {
			rel := relIntent(now)
			out.add("specs", rel, []byte(text(intent, rel)), now)
		}
	}
	// 8. Work orders: every one a draft (a superseded one stays superseded), no approval's hash, nothing naming a
	// repository or a Jira issue; dependencies first, ties by new ID, so the workspace is consistent after each.
	works := map[string]obj{}
	for _, id := range byNumber(keys(in.slices)) {
		now := mapping[id]
		w := record("slice", in.slices[id], relSlice(now), id)
		if failed != nil {
			return nil, failed
		}
		if str(w, "status") != "superseded" {
			w["status"] = "draft"
		}
		w["spec_sha256"] = nil
		delete(w, "origin")
		delete(w, "tracking")
		works[now] = w
		if rule := str(child(w, "small"), "shipped_rule"); rule != "" {
			out.shippedRules = append(out.shippedRules, ShippedRuleRow{File: relSlice(now), Of: now, Rule: rule, Where: "small"})
		}
	}
	shipsFirst(out, in, mapping, works, needs)
	order, ok := topological(works)
	if !ok {
		panic("the slices' dependencies go round in a circle") // the content check refused this already
	}
	for _, now := range order {
		out.add("slices", relSlice(now), canonical(works[now]), now)
		out.sliceOrder = append(out.sliceOrder, now)
	}
	// 9 and 10: the order within each epic and the resume notes.
	for _, epicID := range keys(in.facts.order) {
		var mapped []string
		for _, id := range in.facts.order[epicID] {
			mapped = append(mapped, mapping[id])
		}
		if mapped == nil {
			mapped = []string{}
		}
		out.order[mapping[epicID]] = mapped
	}
	for _, id := range keys(in.facts.slices) {
		if note := in.facts.slices[id].note; note != nil && *note != "" {
			out.notes[mapping[id]] = text(*note, "the resume note of "+mapping[id])
		}
	}
	return out, failed
}

var (
	packRowRE = regexp.MustCompile(`^[-*+]\s+\*\*(POL-[A-Za-z0-9-]+)\*\*\s+\(sha256 ([0-9a-f]{12})\):\s+(Followed|Concerns)\.?\s*$`)
	concernRE = regexp.MustCompile(`^[-*+]\s+\*\*(POL-[A-Za-z0-9-]+)\*\*:\s+"(.*)"\s+\*\*Cannot be met:\*\*\s*(.*?)\s*\*\*Owner:\*\*\s*(.*?)\s*\*\*Resolution:\*\*\s*(.*?)\s*$`)
)

var _ = policies.Read

// specNotes is what rewriting cannot fix in one spec: rows naming shipped rules, policy rows and accepted concerns.
func specNotes(out *built, rel, now, spec string) {
	for _, row := range slice.ParseEffects(spec).Rows {
		at := row.Line
		out.shippedRules = append(out.shippedRules, ShippedRuleRow{File: rel, Line: &at, Of: now, Rule: row.ShippedRule, Where: "effects"})
	}
	for n, line := range lines(spec) {
		trimmed := strings.TrimSpace(line)
		if packRowRE.MatchString(trimmed) && !containsString(out.policyRows, now) {
			out.policyRows = append(out.policyRows, now)
		}
		if m := concernRE.FindStringSubmatch(trimmed); m != nil && strings.HasPrefix(m[5], "accepted by") {
			out.acceptedConcerns = append(out.acceptedConcerns, Concern{Slice: now, File: rel, Line: n + 1, Policy: m[1], Resolution: cut(m[5], 300),
				Words: "accepted in the old repository under its policy packs; check it against this organisation's"})
		}
	}
}

// topological is the slices, dependencies first, ties by number; false on a circle.
func topological(works map[string]obj) ([]string, bool) {
	var done []string
	placed := map[string]bool{}
	waiting := byNumber(keys(works))
	for len(waiting) > 0 {
		next := -1
		for i, id := range waiting {
			ready := true
			for _, d := range strs(works[id]["dependencies"]) {
				if _, ours := works[d]; ours && !placed[d] {
					ready = false
				}
			}
			if ready {
				next = i
				break
			}
		}
		if next < 0 {
			return nil, false
		}
		done = append(done, waiting[next])
		placed[waiting[next]] = true
		waiting = append(waiting[:next:next], waiting[next+1:]...)
	}
	return done, true
}

// matchedPrinciples: joining, each incoming active principle whose statement is the statement of one of this
// project's active principles, word for word or but for spacing and capitals. Each one here is matched once.
func matchedPrinciples(in *incoming, here []HerePrinciple) map[string]Matched {
	out := map[string]Matched{}
	taken := map[string]bool{}
	var incoming []map[string]any
	for _, item := range list(in.principles, "principles") {
		if p, ok := item.(map[string]any); ok && str(p, "status") == "active" {
			incoming = append(incoming, p)
		}
	}
	sort.SliceStable(incoming, func(i, j int) bool { return number(str(incoming[i], "id")) < number(str(incoming[j], "id")) })
	sortedHere := append([]HerePrinciple(nil), here...)
	sort.SliceStable(sortedHere, func(i, j int) bool { return number(sortedHere[i].ID) < number(sortedHere[j].ID) })
	for _, item := range incoming {
		statement := str(item, "statement")
		for _, other := range sortedHere {
			if taken[other.ID] {
				continue
			}
			how := ""
			switch {
			case statement == other.Statement:
				how = "word for word"
			case plain(statement) != "" && plain(statement) == plain(other.Statement):
				how = "but for spacing and capitals"
			default:
				continue
			}
			out[str(item, "id")] = Matched{Here: other.ID, How: how}
			taken[other.ID] = true
			break
		}
	}
	return out
}

// principleRowsBroughtIn: one spec that came, joining. A row of a principle that says the same as one here names it
// as it is here, when the row quoted that same statement; each active principle here the spec does not answer gets
// a Not assessed row. Nothing is answered for the person.
func principleRowsBroughtIn(out *built, rel, now, spec string, mapping map[string]string, j joined, project string) string {
	here := map[string]HerePrinciple{}
	for _, item := range j.here {
		here[item.ID] = item
	}
	same := map[string]bool{}
	for old := range j.matched {
		if n, ok := mapping[old]; ok {
			same[n] = true
		}
	}
	nl := newlineOf(spec)
	ls := strings.Split(spec, nl)
	rows := principleRows(strings.Join(ls, nl))
	for _, id := range keys(rows) {
		row := rows[id]
		mine, ok := here[id]
		if !same[id] || !ok || row.answer == "Not assessed" {
			continue
		}
		if plain(row.statement) != plain(mine.Statement) || (row.revision == strconv.Itoa(mine.Revision) && row.statement == mine.Statement) {
			continue
		}
		line := ls[row.index]
		indent := line[:len(line)-len(strings.TrimLeft(line, " \t"))]
		rest := strings.TrimSpace(row.rest)
		ls[row.index] = indent + "- **" + id + "** (revision " + strconv.Itoa(mine.Revision) + "): \"" + mine.Statement + "\" **" + row.answer + ":**"
		if rest != "" {
			ls[row.index] += " " + rest
		}
		out.aligned = append(out.aligned, Aligned{Slice: now, File: rel, Principle: id, Line: row.index + 1,
			Words: sprintf("%s's row for %s now quotes %s as it is here (revision %d); the statement is the same.", now, id, id, mine.Revision)})
	}
	spec = strings.Join(ls, nl)
	// A principle here that one of the project's own says the same as was the project's too: a row it lacks is the
	// draft's own gap, left for the interview as it was.
	sortedHere := append([]HerePrinciple(nil), j.here...)
	sort.SliceStable(sortedHere, func(i, k int) bool { return number(sortedHere[i].ID) < number(sortedHere[k].ID) })
	var added []string
	for _, item := range sortedHere {
		if _, answered := rows[item.ID]; answered || same[item.ID] {
			continue
		}
		reason := sliceCameReason(project, j.day, item.ID)
		added = append(added, notAssessedRow(principleItem{ID: item.ID, Revision: item.Revision, Statement: item.Statement}, reason))
		out.notAssessed = append(out.notAssessed, RowWritten{Slice: now, Principle: item.ID, File: rel, How: "slice_came", Project: project, Day: j.day,
			Words: now + ": " + item.ID + " is not assessed. " + reason})
	}
	return withRows(spec, added)
}

// carriedRows: a slice of a project that had itself been brought into the old repository. Each Not assessed row its
// spec carries stands here only when the archive's facts vouch for it; then this import's record lists it. One the
// facts do not vouch for is left as written, listed, and refused by the check like any row no import wrote. A row
// the old repository only knew of (its slice was marked ready there before the principle came) is written in.
func carriedRows(out *built, rel, now, old, spec string, mapping map[string]string, in *incoming, j joined, needs Needs) string {
	type key struct{ principle, how, project, day string }
	want := map[key]bool{}
	var entries []NotAssessedFact
	for _, e := range in.facts.notAssessed {
		if e.Slice == old {
			entries = append(entries, e)
			want[key{mapping[e.Principle], e.How, e.Project, e.Day}] = true
		}
	}
	info := map[string]principleItem{}
	for _, item := range list(in.principles, "principles") {
		p, _ := item.(map[string]any)
		id := str(p, "id")
		if n, ok := mapping[id]; ok {
			id = n
		}
		statement := rewritten(str(p, "statement"), mapping)
		revision, _ := whole(p["revision"])
		info[id] = principleItem{ID: id, Revision: revision, Statement: statement, Status: str(p, "status")}
	}
	for _, m := range j.matched {
		for _, h := range j.here {
			if h.ID == m.Here {
				info[m.Here] = principleItem{ID: h.ID, Revision: h.Revision, Statement: h.Statement, Status: "active"}
			}
		}
	}
	rows := principleRows(spec)
	for _, id := range keys(rows) {
		row := rows[id]
		if row.answer != "Not assessed" {
			continue
		}
		how, project, day, ok := slice.NotAssessedReason(id, row.reason)
		if ok && want[key{id, how, project, day}] {
			out.notAssessed = append(out.notAssessed, RowWritten{Slice: now, Principle: id, File: rel, How: how, Project: project, Day: day, Carried: true,
				Words: now + ": " + id + " is not assessed. " + row.reason})
		} else {
			out.notAssessedUnvouched = append(out.notAssessedUnvouched, Unvouched{Slice: now, Principle: id, File: rel, Line: row.index + 1,
				Words: now + "'s row for " + id + " says 'Not assessed', but the file does not say which import wrote it, so it is not trusted here: answer " + id + " in the interview."})
		}
	}
	var added []string
	for _, e := range entries {
		id, ok := mapping[e.Principle]
		item, known := info[id]
		if _, answered := rows[id]; !ok || answered || !known || item.Status != "active" {
			continue
		}
		reason := sliceCameReason(e.Project, e.Day, id)
		if e.How == "principle_came" {
			reason = principleCameReason(id, e.Project, e.Day)
		}
		added = append(added, notAssessedRow(item, reason))
		rows[id] = principleRow{answer: "Not assessed"}
		out.notAssessed = append(out.notAssessed, RowWritten{Slice: now, Principle: id, File: rel, How: e.How, Project: e.Project, Day: e.Day, Carried: true,
			Words: now + ": " + id + " is not assessed. " + reason})
	}
	return withRows(spec, added)
}

// shipsFirst: a slice whose effects, or whose small change, name a rule of a slice that came with it named a rule
// that had shipped in the old repository; here that slice ships first. When the work order does not already reach
// it through its dependencies, the dependency is added (unless that would go round in a circle).
func shipsFirst(out *built, in *incoming, mapping map[string]string, works map[string]obj, needs Needs) {
	came := map[string]bool{}
	for id, w := range in.slices {
		if str(w, "status") != "superseded" {
			came[mapping[id]] = true
		}
	}
	back := map[string]string{}
	for old, now := range mapping {
		back[now] = old
	}
	for _, now := range byNumber(keys(works)) {
		if str(works[now], "status") == "superseded" {
			continue
		}
		var named [][2]string
		if spec, ok := in.specs[back[now]]; ok {
			for _, row := range slice.ParseEffects(rewritten(spec[1], mapping)).Rows {
				named = append(named, [2]string{row.SliceID, row.ShippedRule})
			}
		}
		if rule := str(child(works[now], "small"), "shipped_rule"); strings.Contains(rule, "/") {
			head, _, _ := strings.Cut(rule, "/")
			named = append(named, [2]string{head, rule})
		}
		for _, pair := range named {
			target, rule := pair[0], pair[1]
			if _, ok := works[target]; target == now || !came[target] || !ok {
				continue
			}
			deps := dependenciesOf(works)
			if reach(deps, now)[target] {
				continue
			}
			if reach(deps, target)[now] {
				out.dependenciesAdded = append(out.dependenciesAdded, DependencyRow{Slice: now, On: target, Rule: rule, Added: false,
					Words: now + " names " + rule + ", but " + target + " depends on " + now + ", so " + now + " cannot wait for it; answer that row again here."})
				continue
			}
			dependencies := list(works[now], "dependencies")
			works[now]["dependencies"] = append(append([]any{}, dependencies...), target)
			was := back[target]
			if was == "" {
				was = target
			}
			_, tail, _ := strings.Cut(rule, "/")
			out.dependenciesAdded = append(out.dependenciesAdded, DependencyRow{Slice: now, On: target, Rule: rule, Added: true,
				Words: now + " now depends on " + target + ": it names " + rule + ", which shipped in the old repository (as " + was + "/" + tail + ") and ships here first."})
		}
	}
}

// ---- slice numbers taken where the engineers number their own slices, after the import gave them out ----

// elsewhere is every slice ID a file outside the Product Studio draft holds, as the engineers' allocator reads them:
// the specs in the project's own folder and in every ticket's working copy, and the work orders committed here.
func (s *Studio) elsewhere() map[string][]string {
	found := map[string][]string{}
	folders := []string{filepath.Join(s.Project, "specs", "slices")}
	if entries, err := os.ReadDir(filepath.Join(s.Project, ".factory", "worktrees")); err == nil {
		for _, e := range entries {
			if e.IsDir() {
				folders = append(folders, filepath.Join(s.Project, ".factory", "worktrees", e.Name(), "repo", "specs", "slices"))
			}
		}
	}
	for _, folder := range folders {
		for _, path := range listFiles(folder, func(name string) bool { return specNameRE.MatchString(name) }) {
			id := specNameRE.FindStringSubmatch(filepath.Base(path))[1]
			found[id] = append(found[id], path)
		}
	}
	for _, path := range listFiles(filepath.Join(s.Project, "product", "slices"), func(name string) bool {
		return sliceIDRE.MatchString(strings.TrimSuffix(name, ".json")) && strings.HasSuffix(name, ".json")
	}) {
		id := strings.TrimSuffix(filepath.Base(path), ".json")
		found[id] = append(found[id], path)
	}
	return found
}

// whereWords is where another slice's file is, in a product manager's words.
func (s *Studio) whereWords(path string) string {
	worktrees := filepath.Join(s.Project, ".factory", "worktrees")
	if rel, err := filepath.Rel(worktrees, path); err == nil && !strings.HasPrefix(rel, "..") {
		ticket, _, _ := strings.Cut(filepath.ToSlash(rel), "/")
		return "the engineers' ticket " + ticket + " (its spec " + filepath.Base(path) + ")"
	}
	if rel, err := filepath.Rel(s.Project, path); err == nil && !strings.HasPrefix(rel, "..") {
		return filepath.ToSlash(rel) + " in this repository"
	}
	return filepath.Base(path)
}

// idNote is one note of the reference rewriter: an ID it left as written, and why ("in_code", "not_in_archive",
// "near_miss"), and the field of a record it was in.
type idNote struct {
	Line  *int
	ID    string
	Why   string
	Field string
}

func textNotes(notes []product.TextNote) []idNote {
	out := make([]idNote, 0, len(notes))
	for _, n := range notes {
		line := n.Line
		out = append(out, idNote{Line: &line, ID: n.ID, Why: n.Why})
	}
	return out
}

func recordNotes(notes []product.RecordNote) []idNote {
	out := make([]idNote, 0, len(notes))
	for _, n := range notes {
		out = append(out, idNote{Line: n.Line, ID: n.ID, Why: n.Why, Field: n.Field})
	}
	return out
}

// rewritten is text with every ID the map holds replaced, the notes left aside; text the rewriter cannot read stays
// as it is.
func rewritten(text string, mapping map[string]string) string {
	now, _, err := product.RewriteText(text, mapping)
	if err != nil {
		return text
	}
	return now
}
