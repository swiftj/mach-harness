package product

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"mach/internal/work"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"mach/internal/gitx"
	"mach/internal/refusal"
	"mach/internal/store"
)

// Refusal codes of the product memory.
const (
	CodeFolderLink   = "studio-folder-link"   // a folder of the memory is a symbolic link
	CodeNoProject    = "define-project"       // the project is not defined yet (0.38.1's hint define_project)
	CodeNoEpic       = "no-epic"              // no such epic
	CodeNoSlice      = "no-slice"             // no such slice
	CodeIDInvalid    = "studio-id-invalid"    // not an ID of that kind
	CodeUnreadable   = "studio-unreadable"    // a record cannot be read
	CodeInconsistent = "studio-inconsistent"  // a change would leave the records inconsistent; nothing was changed
	CodeNotEditable  = "slice-not-editable"   // a slice neither being written nor approved (superseded) is not changed
	CodeReopenSlice  = "reopen-slice"         // an approved slice is reopened before it is changed (0.38.1's hint reopen_slice)
	CodeSeveralSpecs = "studio-several-specs" // a slice has more than one spec file
)

// IgnoreLine is the line that keeps the memory out of `git status`.
const IgnoreLine = ".factory/studio/"

// Memory is one project's product memory.
type Memory struct {
	Project string // the project's own folder, absolute
	Home    string // .factory/studio
	Draft   string // .factory/studio/draft

	// Taken is the numbers of one kind ("SLICE", "EPIC", "PP", "TN", "PRD", "DES", "IDEA") other parts of Product Studio
	// hold, so an allocator never gives one out twice: the IDs GitHub's issues hold as the handoff last read them, and
	// the numbers an unfinished import holds. Set by whoever opens the memory for a command (internal/joined); nil
	// holds none.
	Taken func(prefix string) []int
}

// Open is the product memory of a project. It refuses a memory whose folders are symbolic links: a link could point
// outside the repository. Nothing is created; Prepare does that.
func Open(project string) (*Memory, error) {
	abs, err := filepath.Abs(project)
	if err != nil {
		return nil, err
	}
	m := &Memory{Project: abs, Home: filepath.Join(abs, ".factory", "studio")}
	m.Draft = filepath.Join(m.Home, "draft")
	for _, folder := range []string{filepath.Join(abs, ".factory"), m.Home, m.Draft} {
		if isLink(folder) {
			return nil, refusal.Newf(CodeFolderLink, "%s is a symbolic link. Product Studio only works in a real folder inside the project.", folder).
				Then("Replace the link with a real folder.")
		}
	}
	return m, nil
}

func isLink(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode()&os.ModeSymlink != 0
}

// IsLink reports whether path is a symbolic link.
func IsLink(path string) bool { return isLink(path) }

// IsFile reports whether path is a plain file (not a link).
func IsFile(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode().IsRegular()
}

// Paths.

func (m *Memory) Product(name ...string) string {
	return filepath.Join(append([]string{m.Draft, "product"}, name...)...)
}
func (m *Memory) ProjectPath() string         { return m.Product("project.json") }
func (m *Memory) PrinciplesPath() string      { return m.Product("principles.json") }
func (m *Memory) NeedsPath() string           { return m.Product("needs.json") }
func (m *Memory) SpecsDir() string            { return filepath.Join(m.Draft, "specs", "slices") }
func (m *Memory) SessionPath() string         { return filepath.Join(m.Home, "session.json") }
func (m *Memory) ShippedPath() string         { return filepath.Join(m.Home, "shipped.json") }
func (m *Memory) IntentPath(id string) string { return m.Product("intents", id+".md") }
func (m *Memory) MocksDir(id string) string   { return m.Product("mocks", id) }

// BriefPath and CasePath are an idea's brief and case (Shape, M16).
func (m *Memory) BriefPath(idea string) string { return m.Product("briefs", idea+".md") }
func (m *Memory) CasePath(idea string) string  { return m.Product("briefs", idea+".case.md") }

// Relative is a path inside the draft as the records name it ("specs/slices/SLICE-001-x.md").
func (m *Memory) Relative(path string) string {
	rel, err := filepath.Rel(m.Draft, path)
	if err != nil {
		return path
	}
	return filepath.ToSlash(rel)
}

// EpicPath and SlicePath are an epic's and a slice's record; an ID that is not one is refused.
func (m *Memory) EpicPath(id string) (string, error) {
	if !EpicRE.MatchString(id) {
		return "", refusal.Newf(CodeIDInvalid, "'%s' is not a usable epic ID, such as EPIC-001.", work.Cut(id, 40))
	}
	return m.Product("epics", id+".json"), nil
}

func (m *Memory) SlicePath(id string) (string, error) {
	if !SliceRE.MatchString(id) {
		return "", refusal.Newf(CodeIDInvalid, "'%s' is not a usable slice ID, such as SLICE-001.", work.Cut(id, 40))
	}
	return m.Product("slices", id+".json"), nil
}

// Prepare makes the memory's folders and keeps them out of `git status`, so drafts never dirty the project's own
// folder.
func (m *Memory) Prepare(ctx context.Context) error {
	for _, folder := range []string{m.SpecsDir(), m.Product("intents")} {
		if err := os.MkdirAll(folder, 0o755); err != nil {
			return fmt.Errorf("making the product memory's folder %s: %w", folder, err)
		}
	}
	m.ensureIgnored(ctx)
	return nil
}

// ensureIgnored adds IgnoreLine to the repository's info/exclude unless Git already ignores the memory. Not a Git
// repository, or Git not there: nothing to do.
func (m *Memory) ensureIgnored(ctx context.Context) {
	repo := gitx.At(m.Project)
	if !repo.Has(ctx, "rev-parse", "--is-inside-work-tree") || repo.Has(ctx, "check-ignore", "-q", ".factory/studio/probe") {
		return
	}
	common, err := repo.Common(ctx)
	if err != nil || common == "" {
		return
	}
	exclude := filepath.Join(common, "info", "exclude")
	existing, _ := os.ReadFile(exclude)
	for _, line := range strings.Split(string(existing), "\n") {
		if strings.TrimRight(line, "\r") == IgnoreLine {
			return
		}
	}
	text := string(existing)
	if text != "" && !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	_ = os.MkdirAll(filepath.Dir(exclude), 0o755)
	_ = os.WriteFile(exclude, []byte(text+IgnoreLine+"\n"), 0o644)
}

// IsGitRepository reports whether the project is inside a Git working tree.
func (m *Memory) IsGitRepository(ctx context.Context) bool {
	return gitx.At(m.Project).Has(ctx, "rev-parse", "--is-inside-work-tree")
}

// ---- reading ----

func readRecord(path string, v any) (bool, error) {
	if isLink(path) {
		return false, refusal.Newf(CodeUnreadable, "%s is a symbolic link, so it was not read.", path)
	}
	found, err := store.ReadOr(path, v)
	if err != nil {
		return found, refusal.Newf(CodeUnreadable, "%s cannot be read: %v", path, err).Then("Put the file back as Product Studio wrote it, or remove it.")
	}
	return found, nil
}

// HasProject reports whether the project is defined.
func (m *Memory) HasProject() bool { return IsFile(m.ProjectPath()) }

// ReadProject is the project; refused (define-project) when it is not defined yet.
func (m *Memory) ReadProject() (*Project, error) {
	var p Project
	found, err := readRecord(m.ProjectPath(), &p)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, refusal.New(CodeNoProject, "No project yet.").Then("Define the project first (mach studio project init).")
	}
	return &p, nil
}

// ProjectID is the project's ID; refused while the project is not defined.
func (m *Memory) ProjectID() (string, error) {
	p, err := m.ReadProject()
	if err != nil {
		return "", err
	}
	return p.ProjectID, nil
}

// ReadEpic is one epic; refused (no-epic) when there is none.
func (m *Memory) ReadEpic(id string) (*Epic, error) {
	path, err := m.EpicPath(id)
	if err != nil {
		return nil, err
	}
	var e Epic
	found, err := readRecord(path, &e)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, refusal.Newf(CodeNoEpic, "No epic %s.", id).Then("See the epics with mach studio status.")
	}
	return &e, nil
}

// ReadSlice is one slice's work order; refused (no-slice) when there is none.
func (m *Memory) ReadSlice(id string) (*Slice, error) {
	path, err := m.SlicePath(id)
	if err != nil {
		return nil, err
	}
	var s Slice
	found, err := readRecord(path, &s)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, refusal.Newf(CodeNoSlice, "No slice %s.", id).Then("See the slices with mach studio status.")
	}
	return &s, nil
}

// EditableSlice is a slice that may be changed: one marked ready is refused (reopen-slice) until it is reopened.
func (m *Memory) EditableSlice(id string) (*Slice, error) {
	s, err := m.ReadSlice(id)
	if err != nil {
		return nil, err
	}
	if !s.Editable() {
		return nil, NotEditable(id, s.Status)
	}
	return s, nil
}

// NotEditable is the refusal for changing a slice that is not being written: reopen-slice for an approved one (the
// app offers to reopen it), slice-not-editable for any other.
func NotEditable(id, status string) *refusal.Refusal {
	code := CodeNotEditable
	if status == Approved {
		code = CodeReopenSlice
	}
	return refusal.Newf(code, "%s is %s.", id, StateWords(status)).
		Then(fmt.Sprintf("To change an approved slice, reopen it first: mach studio slice reopen %s", id))
}

// stateWords are a record's status in a person's words (0.38.1: studio.py STATE_WORDS).
var stateWords = map[string]string{"draft": "a draft", "interviewing": "being defined", "ready_for_approval": "ready for approval",
	"approved_for_engineering": "approved", "superseded": "replaced", "open": "open", "deferred": "set aside", "active": "active",
	"archived": "archived"}

// StateWords is a status as a person reads it: "approved", not "approved_for_engineering".
func StateWords(status string) string {
	if w, ok := stateWords[status]; ok {
		return w
	}
	return "in an unknown state"
}

var epicFileRE = regexp.MustCompile(`^EPIC-[0-9]{3,}\.json$`)
var sliceFileRE = regexp.MustCompile(`^SLICE-[0-9]{3,}\.json$`)

// Epics is every epic in ID order. One that cannot be read is listed with only its ID, as 0.38.1 listed it ({}).
func (m *Memory) Epics() []*Epic {
	var out []*Epic
	for _, id := range idsIn(m.Product("epics"), epicFileRE) {
		e := &Epic{}
		if path, _ := m.EpicPath(id); path != "" {
			if found, err := readRecord(path, e); err != nil || !found {
				e = &Epic{}
			}
		}
		if e.EpicID == "" {
			e.EpicID = id
		}
		out = append(out, e)
	}
	return out
}

// Slices is every slice's work order in ID order. One that cannot be read is listed with only its ID.
func (m *Memory) Slices() []*Slice {
	var out []*Slice
	for _, id := range idsIn(m.Product("slices"), sliceFileRE) {
		s := &Slice{}
		if path, _ := m.SlicePath(id); path != "" {
			if found, err := readRecord(path, s); err != nil || !found {
				s = &Slice{}
			}
		}
		if s.SliceID == "" {
			s.SliceID = id
		}
		out = append(out, s)
	}
	return out
}

// SliceMap is every slice by ID.
func (m *Memory) SliceMap() map[string]*Slice {
	out := map[string]*Slice{}
	for _, s := range m.Slices() {
		out[s.SliceID] = s
	}
	return out
}

// EpicMap is every epic by ID.
func (m *Memory) EpicMap() map[string]*Epic {
	out := map[string]*Epic{}
	for _, e := range m.Epics() {
		out[e.EpicID] = e
	}
	return out
}

func idsIn(folder string, re *regexp.Regexp) []string {
	entries, err := os.ReadDir(folder)
	if err != nil {
		return nil
	}
	var ids []string
	for _, e := range entries {
		if re.MatchString(e.Name()) {
			ids = append(ids, strings.TrimSuffix(e.Name(), ".json"))
		}
	}
	sort.Strings(ids)
	return ids
}

// SpecOf is the slice's spec in the draft, "" when it has none yet; refused when it has more than one.
func (m *Memory) SpecOf(id string) (string, error) {
	names, _ := filepath.Glob(filepath.Join(m.SpecsDir(), id+"-*.md"))
	sort.Strings(names)
	var found []string
	for _, name := range names {
		if match := SpecNameRE.FindStringSubmatch(filepath.Base(name)); match != nil && match[1] == id && !isLink(name) {
			found = append(found, name)
		}
	}
	switch len(found) {
	case 0:
		return "", nil
	case 1:
		return found[0], nil
	}
	var bases []string
	for _, f := range found {
		bases = append(bases, filepath.Base(f))
	}
	return "", refusal.Newf(CodeSeveralSpecs, "%s has more than one spec file: %s.", id, strings.Join(bases, ", ")).Then("Keep one.")
}

// ReadPrinciples is the draft principles in ID order; nil when the project has none. A file not in the form
// Product Studio writes is refused.
func (m *Memory) ReadPrinciples() ([]Principle, error) {
	var file Principles
	found, err := readRecord(m.PrinciplesPath(), &file)
	if err != nil || !found {
		return nil, err
	}
	if problems := principleProblems(file.Principles); len(problems) > 0 {
		return nil, refusal.Newf(CodeUnreadable, "%s is not in the form Product Studio writes: %s", m.PrinciplesPath(), strings.Join(first(problems, 3), "; "))
	}
	sorted := append([]Principle(nil), file.Principles...)
	sort.SliceStable(sorted, func(i, j int) bool { return idNumber(sorted[i].ID) < idNumber(sorted[j].ID) })
	return sorted, nil
}

// ReadNeeds is the draft technical needs in ID order and the kinds answered "nothing to say"; nil, nil when the
// project has none.
func (m *Memory) ReadNeeds() ([]Need, []string, error) {
	var file Needs
	found, err := readRecord(m.NeedsPath(), &file)
	if err != nil || !found {
		return nil, nil, err
	}
	if problems := needProblems(file.Needs, file.None); len(problems) > 0 {
		return nil, nil, refusal.Newf(CodeUnreadable, "%s is not in the form Product Studio writes: %s", m.NeedsPath(), strings.Join(first(problems, 3), "; "))
	}
	sorted := append([]Need(nil), file.Needs...)
	sort.SliceStable(sorted, func(i, j int) bool { return idNumber(sorted[i].NeedID) < idNumber(sorted[j].NeedID) })
	return sorted, append([]string{}, file.None...), nil
}

func first(list []string, n int) []string {
	if len(list) > n {
		return list[:n]
	}
	return list
}

func idNumber(id string) int {
	_, digits, _ := strings.Cut(id, "-")
	n, _ := strconv.Atoi(digits)
	return n
}

// ReadSession is the session, with 0.38.1's defaults for what it does not hold. A session that cannot be read is
// a new one, as 0.38.1 read it.
func (m *Memory) ReadSession() *Session {
	var s Session
	if _, err := readRecord(m.SessionPath(), &s); err != nil {
		s = Session{}
	}
	defaults(&s)
	return &s
}

func defaults(s *Session) {
	if s.SchemaVersion == 0 {
		s.SchemaVersion = SchemaVersion
	}
	if s.Notes == nil {
		s.Notes = map[string]SessionNote{}
	}
	if len(s.Baseline) == 0 {
		s.Baseline = jsontext.Value("{}")
	}
	if len(s.Resolutions) == 0 {
		s.Resolutions = jsontext.Value("{}")
	}
}

// UpdateSession changes the session under its lock.
func (m *Memory) UpdateSession(change func(*Session) error) error {
	var s Session
	return store.Update(m.SessionPath(), &s, func(s *Session) error {
		defaults(s)
		return change(s)
	})
}

// ---- writing ----

// write writes a record whole when its bytes differ from the file's; it reports whether it wrote.
func write(path string, v any) (bool, error) {
	data, err := store.Marshal(v)
	if err != nil {
		return false, fmt.Errorf("%s cannot be written: %w", path, err)
	}
	if before, err := os.ReadFile(path); err == nil && bytes.Equal(before, data) {
		return false, nil
	}
	if isLink(path) {
		return false, refusal.Newf(CodeFolderLink, "%s is a symbolic link, so it was not written.", path)
	}
	return true, store.WriteFile(path, data, 0o644)
}

// WriteText writes a text file of the memory whole (a spec, a why, a brief).
func WriteText(path, text string) error {
	if isLink(path) {
		return refusal.Newf(CodeFolderLink, "%s is a symbolic link, so it was not written.", path)
	}
	return store.WriteFile(path, []byte(text), 0o644)
}

// WriteRecord writes a JSON record of the memory whole, in its one byte form, when it changed: for the records each
// part of Product Studio keeps beside the product files (a PRD's map, a design's map). It reports whether it wrote.
func WriteRecord(path string, v any) (bool, error) { return write(path, v) }

var errNoMemoryLock = errors.New("the product memory's lock could not be taken")

// lock takes the memory's lock: one change to the product records at a time, across processes.
func (m *Memory) lock() (func(), error) {
	if err := os.MkdirAll(m.Home, 0o755); err != nil {
		return nil, err
	}
	unlock, err := store.Lock(filepath.Join(m.Home, "draft.lock"))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", errNoMemoryLock, err)
	}
	return unlock, nil
}
