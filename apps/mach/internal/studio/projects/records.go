package projects

import (
	"bufio"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"mach/internal/slice"
	"mach/internal/store"
)

// The record of each project brought in here, .factory/studio/imports/<id>.json (<id> the first 16 hex characters
// of the archive's SHA-256), or <id>.set-aside-<UTC time>.json once a person set an unfinished import aside. Written
// before anything is placed, kept when the import finishes: it is what `project imports` answers from, what every
// allocator skips while the import stands unfinished, and the authority for every Not assessed row in the project.

// RecordVersion is the import record's schema_version.
const RecordVersion = 1

var (
	recordNameRE = regexp.MustCompile(`^[0-9a-f]{16}(?:\.set-aside-[0-9]{8}T[0-9]{6}Z)?\.json$`)
	numberRE     = regexp.MustCompile(`^[0-9]+$`)
)

// ImportRecord is one import's record.
type ImportRecord struct {
	SchemaVersion      int                  `json:"schema_version"`
	ArchiveSHA256      string               `json:"archive_sha256"`
	Archive            RecordArchive        `json:"archive"`
	Mode               string               `json:"mode"`
	FromProject        string               `json:"from_project"`
	FromProjectName    string               `json:"from_project_name"`
	IntoProject        string               `json:"into_project"`
	StartedAt          string               `json:"started_at"`
	Day                string               `json:"day"`
	FinishedAt         *string              `json:"finished_at"`
	SetAsideAt         *string              `json:"set_aside_at,omitzero"`
	Map                map[string]string    `json:"map"`
	WhyNumbered        []string             `json:"why_numbered"`
	Targets            map[string]string    `json:"targets"`
	PrinciplesMatched  map[string]Matched   `json:"principles_matched"`
	HerePrinciples     []HerePrinciple      `json:"here_principles"`
	WasReady           map[string]bool      `json:"was_ready"`
	HeldBack           []string             `json:"held_back"`
	ShippedThere       []string             `json:"shipped_there"`
	NotAssessed        []NotAssessedRow     `json:"principles_not_assessed"`
	Merges             Merges               `json:"merges"`
	Order              map[string][]string  `json:"order"`
	Notes              map[string]string    `json:"notes"`
	Facts              RecordFacts          `json:"facts"`
	StructuralErrors   []string             `json:"structural_errors,omitzero"`
	Placed             map[string]string    `json:"placed,omitzero"`
	KeptYours          []string             `json:"kept_yours,omitzero"`
	DependenciesAdded  []DependencyAdded    `json:"dependencies_added,omitzero"`
	RenumberedOnResume []RenumberedOnResume `json:"renumbered_on_resume,omitzero"`
	RenumberedHere     []RenumberedHere     `json:"renumbered_here,omitzero"`
	Rest               store.Rest           `json:"-"`
	unreadable         bool                 // a record this MACH cannot read: unfinished, reserving nothing
	path               string               // where it is
}

// RecordArchive is the archive an import came from.
type RecordArchive struct {
	File        string     `json:"file"`
	Path        string     `json:"path"`
	ExportedAt  *string    `json:"exported_at"`
	MachVersion *string    `json:"mach_version"`
	Rest        store.Rest `json:"-"`
}

// Matched is an incoming principle that says the same as one here.
type Matched struct {
	Here string     `json:"here"`
	How  string     `json:"how"`
	Rest store.Rest `json:"-"`
}

// HerePrinciple is one of this project's active principles as it stood when the import started.
type HerePrinciple struct {
	ID        string     `json:"id"`
	Revision  int        `json:"revision"`
	Statement string     `json:"statement"`
	Rest      store.Rest `json:"-"`
}

// NotAssessedRow is a Not assessed row an import vouches for. Virtual: the slice was marked ready before the
// import; the row is written when it is reopened.
type NotAssessedRow struct {
	Slice     string     `json:"slice"`
	Principle string     `json:"principle"`
	File      string     `json:"file"`
	How       string     `json:"how"` // "slice_came" or "principle_came"
	Project   string     `json:"project"`
	Day       string     `json:"day"`
	Virtual   bool       `json:"virtual,omitzero"`
	Rest      store.Rest `json:"-"`
}

// Merges is the principles and needs an import added to the project's sets.
type Merges struct {
	Principles []string   `json:"principles"`
	Needs      []string   `json:"needs"`
	Rest       store.Rest `json:"-"`
}

// RecordFacts is what the source knew, kept by new ID.
type RecordFacts struct {
	LastReadGitHubAt *string                   `json:"last_read_github_at"`
	Slices           map[string]RecordSlice    `json:"slices"`
	Jira             map[string]string         `json:"jira"`
	EpicJira         map[string]string         `json:"epic_jira"`
	Requests         map[string]int            `json:"requests"`
	IdeaSources      map[string]map[string]any `json:"idea_sources"`
	VerdictsFrom     *string                   `json:"verdicts_from"`
	LookupsRemoved   map[string]int            `json:"lookups_removed"`
	Project          *IncomingProject          `json:"project"`
	Rest             store.Rest                `json:"-"`
}

// RecordSlice is what a slice was in the old repository.
type RecordSlice struct {
	Was      *string    `json:"was,omitzero"`
	Revision *int       `json:"revision,omitzero"`
	Rest     store.Rest `json:"-"`
}

// IncomingProject is the incoming project's own words, kept when joining.
type IncomingProject struct {
	Name     string     `json:"name"`
	Vision   string     `json:"vision"`
	Outcomes []string   `json:"outcomes"`
	Rest     store.Rest `json:"-"`
}

// DependencyAdded is a slice that now depends on one that came with it, because it names that one's rule.
type DependencyAdded struct {
	Slice string     `json:"slice"`
	On    string     `json:"on"`
	Rule  string     `json:"rule"`
	Added bool       `json:"added"`
	Rest  store.Rest `json:"-"`
}

// RenumberedOnResume is a slice number taken meanwhile by the engineers, given again when the import was finished.
type RenumberedOnResume struct {
	ID      string     `json:"id"`
	WasToBe string     `json:"was_to_be"`
	Now     string     `json:"now"`
	TakenBy string     `json:"taken_by"`
	Words   string     `json:"words"`
	Rest    store.Rest `json:"-"`
}

// RenumberedHere is a slice or epic of the import renumbered here afterwards.
type RenumberedHere struct {
	From string     `json:"from"`
	To   string     `json:"to"`
	At   string     `json:"at"`
	Rest store.Rest `json:"-"`
}

// PlanRecord is the map a plan gave, kept so the import that follows can say if the numbers moved.
type PlanRecord struct {
	SchemaVersion int               `json:"schema_version"`
	ArchiveSHA256 string            `json:"archive_sha256"`
	PlannedAt     string            `json:"planned_at"`
	Map           map[string]string `json:"map"`
	Rest          store.Rest        `json:"-"`
}

func (r *ImportRecord) open() bool {
	return (r.FinishedAt == nil || *r.FinishedAt == "") && (r.SetAsideAt == nil || *r.SetAsideAt == "")
}

func (r *ImportRecord) finished() bool { return r.FinishedAt != nil && *r.FinishedAt != "" }

func (r *ImportRecord) fileName() string {
	if r.Archive.File != "" {
		return r.Archive.File
	}
	return "the archive"
}

func (r *ImportRecord) fromName() string {
	if r.FromProjectName != "" {
		return r.FromProjectName
	}
	return r.FromProject
}

// readRecords is every import record of a project, oldest first; one that is not a record is skipped, one this
// MACH cannot read is kept, unreadable. Never fails.
func readRecords(project string) []*ImportRecord {
	folder := filepath.Join(project, ".factory", "studio", "imports")
	if !isDir(folder) {
		return nil
	}
	var found []*ImportRecord
	for _, path := range listFiles(folder, recordNameRE.MatchString) {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var head map[string]jsontext.Value
		if json.Unmarshal(data, &head) != nil {
			continue
		}
		var digest string
		if json.Unmarshal(head["archive_sha256"], &digest) != nil {
			continue
		}
		if _, ok := head["finished_at"]; !ok {
			continue
		}
		record := &ImportRecord{}
		if err := store.Unmarshal(data, record); err != nil {
			// A record this MACH cannot read still counts as unfinished, reserving nothing.
			record = &ImportRecord{ArchiveSHA256: digest, unreadable: true}
			var finished, setAside string
			if json.Unmarshal(head["finished_at"], &finished) == nil && finished != "" {
				record.FinishedAt = &finished
			}
			if json.Unmarshal(head["set_aside_at"], &setAside) == nil && setAside != "" {
				record.SetAsideAt = &setAside
			}
		}
		if record.Map == nil {
			record.Map = map[string]string{}
		}
		record.path = path
		found = append(found, record)
	}
	sort.SliceStable(found, func(i, j int) bool {
		if found[i].StartedAt != found[j].StartedAt {
			return found[i].StartedAt < found[j].StartedAt
		}
		return filepath.Base(found[i].path) < filepath.Base(found[j].path)
	})
	return found
}

func unfinishedRecord(project string) *ImportRecord {
	for _, r := range readRecords(project) {
		if r.open() {
			return r
		}
	}
	return nil
}

// Unfinished is the import that stopped part way in a project, for status's "not saved" row and the refusals of
// export and another import (project_import.unfinished).
type Unfinished struct {
	File          string  `json:"file"`
	ArchiveSHA256 string  `json:"archive_sha256"`
	StartedAt     *string `json:"started_at"`
	Text          string  `json:"text"`
}

// UnfinishedImport is the import that stopped part way here, or nil.
func UnfinishedImport(project string) *Unfinished {
	r := unfinishedRecord(project)
	if r == nil {
		return nil
	}
	var started *string
	if r.StartedAt != "" {
		started = &r.StartedAt
	}
	return &Unfinished{File: r.fileName(), ArchiveSHA256: r.ArchiveSHA256, StartedAt: started,
		Text: "Bringing in the project from " + r.fileName() + " stopped part way. Run it again with the same file to finish, or set it aside."}
}

// ReservedNumbers is the numbers of one kind (SLICE, EPIC, IDEA, PP, TN, PRD or DES) an unfinished import gives
// out, so every allocator skips them until it finishes (project_import.reserved_numbers). Never fails: a record that
// cannot be read reserves nothing.
func ReservedNumbers(project, kind string) []int {
	if _, ok := prefixes[kind]; !ok {
		return nil
	}
	found := map[int]bool{}
	for _, r := range readRecords(project) {
		if !r.open() {
			continue
		}
		for _, id := range r.Map {
			if prefix(id) == kind && numberRE.MatchString(id[len(kind)+1:]) {
				found[number(id)] = true
			}
		}
	}
	var out []int // nil when nothing is held
	for n := range found {
		out = append(out, n)
	}
	sort.Ints(out)
	return out
}

// VouchedRows is every Not assessed row an import here vouches for, exactly (project_import.vouched_rows).
func VouchedRows(project string) []NotAssessedRow {
	var found []NotAssessedRow
	for _, r := range readRecords(project) {
		for _, row := range r.NotAssessed {
			if row.Slice != "" && row.Principle != "" && row.How != "" && row.Project != "" && row.Day != "" {
				found = append(found, row)
			}
		}
	}
	return found
}

// RowToCheck is a Not assessed row of a spec, as the validator read it.
type RowToCheck struct {
	ID, How, Project, Day string
}

// NotAssessedProblems is each Not assessed row of a spec against the imports here (project_import.
// not_assessed_problems): it stands only when an import's record lists exactly that slice, principle, side that
// came, project and day. A row copied onto another slice, or with words of its own, is refused.
func NotAssessedProblems(project, sliceID string, rows []RowToCheck) []string {
	listed := map[[5]string]bool{}
	for _, row := range VouchedRows(project) {
		listed[[5]string{row.Slice, row.Principle, row.How, row.Project, row.Day}] = true
	}
	var problems []string
	for _, row := range rows {
		if !listed[[5]string{sliceID, row.ID, row.How, row.Project, row.Day}] {
			problems = append(problems, row.ID+"'s row says 'Not assessed', which only bringing in a project writes, and no project brought in here wrote it for "+
				sliceID+". Answer "+row.ID+": does it apply, not apply, or is this slice an exception?")
		}
	}
	return problems
}

// NotAssessedReady is (slice, principle) for each slice of this project marked ready before an import that
// brought a principle it does not answer: not assessed, as for a slice still being written then; reopening it
// writes the row (project_import.not_assessed_ready).
func NotAssessedReady(project string) map[[2]string]bool {
	out := map[[2]string]bool{}
	for _, row := range VouchedRows(project) {
		if row.Virtual {
			out[[2]string{row.Slice, row.Principle}] = true
		}
	}
	return out
}

// PrinciplesBroughtIn is the principles that came into this project with a project brought in here.
func PrinciplesBroughtIn(project string) map[string]bool {
	out := map[string]bool{}
	for _, r := range readRecords(project) {
		for _, id := range r.Merges.Principles {
			out[id] = true
		}
	}
	return out
}

func slicesOf(r *ImportRecord) map[string]bool {
	out := map[string]bool{}
	for _, id := range r.Map {
		if prefix(id) == "SLICE" {
			out[id] = true
		}
	}
	return out
}

// reach is every slice start depends on, directly or through others.
func reach(dependencies map[string][]string, start string) map[string]bool {
	seen := map[string]bool{}
	stack := append([]string(nil), dependencies[start]...)
	for len(stack) > 0 {
		item := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if seen[item] {
			continue
		}
		seen[item] = true
		stack = append(stack, dependencies[item]...)
	}
	return seen
}

func dependenciesOf(works map[string]obj) map[string][]string {
	out := map[string][]string{}
	for id, w := range works {
		out[id] = strs(w["dependencies"])
	}
	return out
}

// WaitingOn is the slices that came into this project with sliceID (one import), that it depends on directly or
// through others, that are not replaced and have not shipped here (shipped: the shipped rules' slice IDs): it named
// their rules as shipped in the old repository, and here they ship first (project_import.waiting_on).
func WaitingOn(project, sliceID string, shipped []string) []string {
	mates := map[string]bool{}
	for _, r := range readRecords(project) {
		came := slicesOf(r)
		if came[sliceID] {
			for id := range came {
				if id != sliceID {
					mates[id] = true
				}
			}
		}
	}
	if len(mates) == 0 {
		return nil
	}
	s := &Studio{Project: project, Draft: filepath.Join(project, ".factory", "studio", "draft")}
	works := s.slices()
	gone := map[string]bool{}
	for _, rule := range shipped {
		head, _, _ := strings.Cut(rule, "/")
		gone[head] = true
	}
	reached := reach(dependenciesOf(works), sliceID)
	var out []string
	for id := range mates {
		w, ok := works[id]
		if ok && reached[id] && str(w, "status") != "superseded" && !gone[id] {
			out = append(out, id)
		}
	}
	sort.Strings(out)
	return out
}

// PendingRules is, for the spec check's `pending` (slice.Options.Pending), every rule (INV, FR, R) of each slice
// sliceID waits on (WaitingOn), from that slice's draft spec, as SLICE-NNN/ID. Empty for every slice that did not
// come with a project brought in here. Never fails (project_import.pending_rules).
func PendingRules(project, sliceID string, shipped []string) []string {
	s := &Studio{Project: project, Draft: projectDraft(project)}
	var found []string
	for _, other := range WaitingOn(project, sliceID, shipped) {
		spec, err := s.specOf(other)
		if err != nil || spec == "" {
			continue
		}
		data, err := os.ReadFile(spec)
		if err != nil {
			continue
		}
		_, model := slice.Analyze(strings.TrimPrefix(string(data), "\uFEFF"), filepath.Base(spec), slice.Options{})
		if model == nil {
			continue
		}
		var ids []string
		for _, item := range model.Invariants {
			ids = append(ids, item.ID)
		}
		for _, item := range model.FunctionalRequirement {
			ids = append(ids, item.ID)
		}
		if model.DecisionMatrix != nil {
			for _, rule := range model.DecisionMatrix.Rules {
				ids = append(ids, rule.ID)
			}
		}
		for _, id := range ids {
			if id != "" {
				found = append(found, other+"/"+id)
			}
		}
	}
	return found
}

// lookup is `project imports [<ID>]`: every import here, or what one ID was or became. Reads only.
func lookup(project, ident string) (any, error) {
	records := readRecords(project)
	if ident == "" {
		rows := []ImportRow{}
		for _, r := range records {
			counts := map[string]int{}
			for _, kind := range kindOrder {
				counts[kind] = 0
			}
			for _, id := range r.Map {
				if _, ok := counts[prefix(id)]; ok {
					counts[prefix(id)]++
				}
			}
			rows = append(rows, ImportRow{File: optional(r.Archive.File), ArchiveSHA256: r.ArchiveSHA256, Mode: optional(r.Mode),
				FromProject: optional(r.FromProject), FromProjectName: optional(r.FromProjectName), IntoProject: optional(r.IntoProject),
				StartedAt: optional(r.StartedAt), FinishedAt: r.FinishedAt, SetAsideAt: r.SetAsideAt, Counts: counts})
		}
		note := "No project has been brought in here."
		if len(rows) > 0 {
			note = plural(len(rows), "project was", "projects were") + " brought in here."
		}
		return &ImportList{Imports: rows, ReadsOnly: true, Note: note}, nil
	}
	if _, ok := splitID(ident); !ok {
		return nil, refuse("'" + ident + "' is not an ID such as SLICE-007, EPIC-002, PP-03, TN-01, IDEA-004, PRD-01 or DES-01.")
	}
	found := []LookupRow{}
	for _, r := range records {
		name := r.fromName()
		day := ""
		for _, at := range []*string{r.FinishedAt, r.SetAsideAt, optional(r.StartedAt)} {
			if at != nil && *at != "" {
				day = first10(*at)
				break
			}
		}
		when := "being brought in since " + day + "; not finished"
		if r.finished() {
			when = "brought in on " + day
		} else if r.SetAsideAt != nil && *r.SetAsideAt != "" {
			when = "set aside on " + day + " before it was finished"
		}
		row := func(old, now, words string) LookupRow {
			return LookupRow{From: old, To: now, FromProject: optional(r.FromProject), FromProjectName: optional(name), Finished: r.finished(), Words: words}
		}
		given := map[string]string{} // the number this import gave, for each number it now names after renumbering here
		for _, rename := range r.RenumberedHere {
			was, ok := given[rename.From]
			if ok {
				delete(given, rename.From)
			} else {
				was = rename.From
			}
			given[rename.To] = was
		}
		for _, rename := range r.RenumberedHere {
			if rename.From != ident {
				continue
			}
			now := rename.To
			for {
				next := ""
				for _, other := range r.RenumberedHere {
					if other.From == now {
						next = other.To
						break
					}
				}
				if next == "" {
					break
				}
				now = next
			}
			old := ""
			for o, n := range r.Map {
				if n == now {
					old = o
				}
			}
			words := ident + " here was given a new number, " + rename.To + ", on " + first10(rename.At)
			if now != rename.To {
				words += "; it is " + now + " now"
			}
			if old != "" {
				words += ", and was " + old + " of '" + name + "' (" + when + ")."
			} else {
				words += "."
			}
			found = append(found, row(old, now, words))
		}
		for _, old := range keys(r.Map) {
			now := r.Map[old]
			if old != ident && now != ident {
				continue
			}
			if was, ok := given[now]; ok && now == ident {
				found = append(found, row(old, now, now+" here was "+was+" when it was brought in, and before that "+old+" of '"+name+"' ("+when+")."))
				continue
			}
			var words string
			switch {
			case r.PrinciplesMatched[old].Here != "" && old == ident:
				words = old + " of '" + name + "' said the same as " + now + " here, so it was taken as " + now + " (" + when + ")."
			case r.PrinciplesMatched[old].Here != "":
				words = now + " here is also what " + old + " of '" + name + "' said, so that one was taken as " + now + " (" + when + ")."
			case old == now:
				words = old + " of '" + name + "' kept its number here (" + when + ")."
			case old == ident:
				words = old + " of '" + name + "' is " + now + " here (" + when + ")."
			default:
				words = now + " here was " + old + " of '" + name + "' (" + when + ")."
			}
			found = append(found, row(old, now, words))
		}
	}
	var said []string
	for _, f := range found {
		said = append(said, f.Words)
	}
	note := strings.Join(said, " ")
	if note == "" {
		note = ident + " did not come from a project brought in here."
	}
	return &Lookup{Identifier: ident, Found: found, ReadsOnly: true, Note: note}, nil
}

// ImportList is `project imports`.
type ImportList struct {
	Imports           []ImportRow `json:"imports"`
	ReadsOnly         bool        `json:"reads_only"`
	FactoryAuthorized bool        `json:"factory_authorized"`
	Note              string      `json:"note"`
}

func (l *ImportList) Words() string { return l.Note }

// ImportRow is one import in the list.
type ImportRow struct {
	File            *string        `json:"file"`
	ArchiveSHA256   string         `json:"archive_sha256"`
	Mode            *string        `json:"mode"`
	FromProject     *string        `json:"from_project"`
	FromProjectName *string        `json:"from_project_name"`
	IntoProject     *string        `json:"into_project"`
	StartedAt       *string        `json:"started_at"`
	FinishedAt      *string        `json:"finished_at"`
	SetAsideAt      *string        `json:"set_aside_at"`
	Counts          map[string]int `json:"counts"`
}

// Lookup is `project imports <ID>`.
type Lookup struct {
	Identifier        string      `json:"identifier"`
	Found             []LookupRow `json:"found"`
	ReadsOnly         bool        `json:"reads_only"`
	FactoryAuthorized bool        `json:"factory_authorized"`
	Note              string      `json:"note"`
}

func (l *Lookup) Words() string { return l.Note }

// LookupRow is what one ID was or became in one import.
type LookupRow struct {
	From            string  `json:"from"`
	To              string  `json:"to"`
	FromProject     *string `json:"from_project"`
	FromProjectName *string `json:"from_project_name"`
	Finished        bool    `json:"finished"`
	Words           string  `json:"words"`
}

func optional(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func first10(s string) string {
	if len(s) > 10 {
		return s[:10]
	}
	return s
}

// ---- what an import has placed: a log written as each file is placed, folded into the record when it ends ----

func (s *Studio) placedLogPath(digest string) string {
	return filepath.Join(s.importsFolder(), digest[:16]+".placed")
}

// placedSoFar is every file (draft-relative path) and merged item (`<path>#<ID>`) this import has placed, with the
// SHA-256 it placed.
func (s *Studio) placedSoFar(r *ImportRecord) map[string]string {
	found := map[string]string{}
	for k, v := range r.Placed {
		found[k] = v
	}
	if len(r.ArchiveSHA256) < 16 {
		return found
	}
	path := s.placedLogPath(r.ArchiveSHA256)
	if !isFile(path) {
		return found
	}
	f, err := os.Open(path)
	if err != nil {
		return found
	}
	defer f.Close()
	lines := bufio.NewScanner(f)
	lines.Buffer(make([]byte, 64*1024), 1024*1024)
	for lines.Scan() {
		var entry PlacedLine
		if json.Unmarshal(lines.Bytes(), &entry) != nil || entry.Placed == "" || entry.SHA256 == "" {
			continue // a line cut short by a stop: the file it names is checked by its bytes
		}
		found[entry.Placed] = entry.SHA256
	}
	return found
}

// notePlaced adds one line to the log, on disk before the next file is placed.
func (s *Studio) notePlaced(digest, key, sum string) error {
	return store.Append(s.placedLogPath(digest), PlacedLine{Placed: key, SHA256: sum})
}

// PlacedLine is one line of .factory/studio/imports/<id>.placed, the log an import writes as it places each file
// (draft-relative path) or merged item (`<path>#<ID>`), with the SHA-256 it placed. Only ever appended; read whole by
// placedSoFar. 0.38.1: project_import.py note_placed.
type PlacedLine struct {
	Placed string     `json:"placed"`
	SHA256 string     `json:"sha256"`
	Rest   store.Rest `json:"-"`
}
