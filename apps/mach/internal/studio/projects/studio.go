// Package projects is moving and sharing a Product Studio project: writing the whole project to one archive file
// (project export), bringing one in from another repository (project import, project imports), and taking the
// project as GitHub holds it into this workspace when another person, or this person on another machine, starts
// here (project join). 0.38.1: skills/studio/scripts/project_export.py, project_import.py, project_archive.py
// (now the archive sub-package) and join.py, and studio.py's verbs on these topics.
//
// The product memory itself (the draft workspace's records, their shapes and the one-writer rule, the reference
// rewriter: internal/studio/product), the hand-off record and GitHub (shape/handoff, shape/tracker) belong to the
// parts below this one, which it calls directly; another part's whole command (`slice ready`, `slice take`, a
// refresh, publishing) it runs through Needs. What it owns and writes: the archive file, the import records under .factory/studio/imports/,
// and the files an import places in the draft workspace, each placed once, recorded first.
package projects

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"mach/internal/adr"
	"mach/internal/cli"
	"mach/internal/gitx"
	"mach/internal/refusal"
	"mach/internal/store"
	"mach/internal/studio/product"
	"mach/internal/studio/projects/archive"
	"mach/internal/studio/shape/handoff"
	"mach/internal/studio/shape/tracker"
)

// Refusal codes this package answers under.
const (
	// Refused is Product Studio's one refusal code: 0.38.1 printed every refusal of studio.py as "refused: <sentence>"
	// with no code, so the sentence is what a reader goes by and the code only says it was Product Studio's.
	Refused = "studio-refused"
	// Unattended: a product manager's act asked for inside a supervised Factory execution.
	Unattended = "unattended"
)

// nothingChanged ends every refusal of export and import that does not already say it (M21 section 7).
const nothingChanged = "Nothing was changed."

// Studio is one run of a command in a project: where the product memory is, the clock, and whether the words are
// for the local web app (0.38.1's --app: no terminal commands, no Git words).
type Studio struct {
	Project string
	Home    string // .factory/studio: Studio's own records
	Draft   string // .factory/studio/draft: the product memory
	App     bool
	Now     func() time.Time
	Env     func(string) string
	call    *cli.Call
	github  tracker.GitHub
	handoff *handoff.Handoff
	mem     *product.Memory
}

// newStudio is one command's run; gh is Product Studio's GitHub (nil: the real one, through gh).
func newStudio(c *cli.Call, app bool, gh tracker.GitHub) (*Studio, error) {
	home := filepath.Join(c.Project, ".factory", "studio")
	s := &Studio{Project: c.Project, Home: home, Draft: filepath.Join(home, "draft"), App: app, Now: c.Now, Env: c.Env, call: c, github: gh}
	for _, folder := range []string{filepath.Join(c.Project, ".factory"), s.Home, s.Draft} {
		if info, err := os.Lstat(folder); err == nil && info.Mode()&os.ModeSymlink != 0 {
			return nil, refuse(folder + " is a symbolic link. Product Studio only works in a real folder inside the project.")
		}
	}
	return s, nil
}

// say is the terminal's words or the app's.
func (s *Studio) say(terminal, app string) string {
	if s.App {
		return app
	}
	return terminal
}

// stamp is a time as Product Studio's records hold it: UTC, to the second, with a Z (studio.now).
func (s *Studio) stamp() string { return s.Now().UTC().Format("2006-01-02T15:04:05Z") }

func (s *Studio) unattended() bool { return adr.IsUnattended(s.Env) }

func (s *Studio) rel(path string) string {
	r, err := filepath.Rel(s.Draft, path)
	if err != nil {
		return path
	}
	return filepath.ToSlash(r)
}

func (s *Studio) projectRel(path string) string {
	r, err := filepath.Rel(s.Project, path)
	if err != nil {
		return path
	}
	return filepath.ToSlash(r)
}

func (s *Studio) draftPath(rel string) string { return filepath.Join(s.Draft, filepath.FromSlash(rel)) }

func (s *Studio) importsFolder() string { return filepath.Join(s.Home, "imports") }

// refuse is a Product Studio refusal with its sentence.
func refuse(sentence string) *refusal.Refusal { return refusal.New(Refused, sentence) }

// refuseUnchanged is a refusal of export or import: every one ends with "Nothing was changed." unless it says so.
func refuseUnchanged(sentence string) *refusal.Refusal {
	sentence = strings.TrimRight(sentence, " ")
	if !strings.Contains(sentence, nothingChanged) {
		sentence += " " + nothingChanged
	}
	return refuse(sentence)
}

// fromArchive is an archive refusal as Product Studio says it.
func fromArchive(err error) error {
	var bad *archive.Error
	if errors.As(err, &bad) {
		return refuseUnchanged(bad.Sentence)
	}
	return err
}

// ---- records in transit ----
//
// The records an export and an import carry (epics, slices, ideas, maps, ...) are the product memory's, written by
// other packages; here they are moved whole, a few fields taken out or rewritten. So they are held as decoded JSON
// objects (obj) rather than typed structs: every field another version wrote survives, and nothing here claims to
// know a record's full shape. The records this package owns (import records, the archive's facts) are typed.

type obj = map[string]any

// decode reads a JSON object; anything else is an error.
func decode(data []byte) (obj, error) {
	var o obj
	if err := json.Unmarshal(data, &o); err != nil {
		return nil, err
	}
	if o == nil {
		return nil, errors.New("not a JSON object")
	}
	return o, nil
}

// canonical is a record's bytes as Product Studio writes every artifact (studio.canonical).
func canonical(v any) []byte {
	data, err := archive.Canonical(v)
	if err != nil {
		panic(fmt.Sprintf("a record that cannot be written as JSON: %v", err)) // only values decoded from JSON reach here
	}
	return data
}

func clone(o obj) obj {
	if o == nil {
		return nil
	}
	out, err := decode(canonical(o))
	if err != nil {
		panic(err)
	}
	return out
}

func toValue(v any) jsontext.Value { return jsontext.Value(canonical(v)) }

func fromValue(v jsontext.Value) (obj, error) { return decode(v) }

func str(o obj, key string) string {
	s, _ := o[key].(string)
	return s
}

func child(o obj, key string) obj {
	c, _ := o[key].(map[string]any)
	return c
}

func list(o obj, key string) []any {
	l, _ := o[key].([]any)
	return l
}

func strs(v any) []string {
	items, _ := v.([]any)
	var out []string
	for _, item := range items {
		if s, ok := item.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// whole is a JSON number that is a whole number, as Python's `type(x) is int` reads it.
func whole(v any) (int, bool) {
	f, ok := v.(float64)
	if !ok || f != float64(int64(f)) {
		return 0, false
	}
	return int(f), true
}

func isTrue(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case string:
		return x != ""
	case float64:
		return x != 0
	case []any:
		return len(x) > 0
	case map[string]any:
		return len(x) > 0
	}
	return true
}

// readObj reads a JSON object from a file; found is false when there is none or it is not an object.
func readObj(path string) (obj, bool) {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return nil, false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, false
	}
	o, err := decode(data)
	return o, err == nil
}

// writeWhole replaces the file at path with data, whole or not at all, making its folder.
func writeWhole(path string, data []byte) error { return store.WriteFile(path, data, 0o644) }

func isFile(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode().IsRegular()
}

func isLink(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode()&os.ModeSymlink != 0
}

func isDir(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.IsDir()
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func sha(data []byte) string { return archive.SHA256(data) }

func fileSHA(path string) (string, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", false
	}
	return sha(data), true
}

// ---- IDs ----

var (
	idRE        = regexp.MustCompile(`^(SLICE|EPIC|IDEA|PP|TN|PRD|DES)-([0-9]+)$`)
	sliceIDRE   = regexp.MustCompile(`^SLICE-[0-9]{3,}$`)
	epicIDRE    = regexp.MustCompile(`^EPIC-[0-9]{3,}$`)
	projectIDRE = regexp.MustCompile(`^[a-z][a-z0-9-]{1,63}$`)
	specNameRE  = regexp.MustCompile(`^(SLICE-[0-9]{3,})-([a-z0-9]+(?:-[a-z0-9]+)*)\.md$`)
	jiraRE      = regexp.MustCompile(`^[A-Z][A-Z0-9_]{1,31}-[1-9][0-9]{0,8}$`)
	timestampRE = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(?:\.[0-9]+)?(?:Z|[+-][0-9]{2}:[0-9]{2})$`)
	dayRE       = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}$`)
)

// prefixes is every kind of ID an archive numbers, with its width (project_ids.PREFIXES).
var prefixes = map[string]int{"SLICE": 3, "EPIC": 3, "IDEA": 3, "PP": 2, "TN": 2, "PRD": 2, "DES": 2}

// kindOrder is the order kinds are listed in a result.
var kindOrder = []string{"EPIC", "SLICE", "PP", "TN", "IDEA", "PRD", "DES"}

// kinds is every kind, in the order 0.38.1 counts them.
var kinds = []string{"SLICE", "EPIC", "IDEA", "PP", "TN", "PRD", "DES"}

func number(id string) int {
	i := strings.LastIndex(id, "-")
	n, _ := strconv.Atoi(id[i+1:])
	return n
}

func prefix(id string) string {
	i := strings.LastIndex(id, "-")
	if i < 0 {
		return id
	}
	return id[:i]
}

// splitID is an ID's kind, or false when the text is not an ID of one of the seven kinds.
func splitID(id string) (string, bool) {
	m := idRE.FindStringSubmatch(id)
	if m == nil {
		return "", false
	}
	return m[1], true
}

func formatID(kind string, n int) string {
	return fmt.Sprintf("%s-%0*d", kind, prefixes[kind], n)
}

func byNumber(ids []string) []string {
	out := append([]string(nil), ids...)
	sort.SliceStable(out, func(i, j int) bool {
		if number(out[i]) != number(out[j]) {
			return number(out[i]) < number(out[j])
		}
		return out[i] < out[j]
	})
	return out
}

func byKindAndNumber(ids []string) []string {
	out := append([]string(nil), ids...)
	sort.SliceStable(out, func(i, j int) bool {
		if prefix(out[i]) != prefix(out[j]) {
			return prefix(out[i]) < prefix(out[j])
		}
		return number(out[i]) < number(out[j])
	})
	return out
}

// ---- words ----

func plural(n int, one string, many ...string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, one)
	}
	if len(many) > 0 {
		return fmt.Sprintf("%d %s", n, many[0])
	}
	return fmt.Sprintf("%d %ss", n, one)
}

// listing is "a, b and c".
func listing(items []string) string {
	switch len(items) {
	case 0:
		return ""
	case 1:
		return items[0]
	}
	return strings.Join(items[:len(items)-1], ", ") + " and " + items[len(items)-1]
}

func first[T any](items []T, n int) []T {
	if len(items) <= n {
		return items
	}
	return items[:n]
}

func keys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func lowerFirst(text string) string {
	if text == "" {
		return text
	}
	return strings.ToLower(text[:1]) + text[1:]
}

func upperFirst(text string) string {
	if text == "" {
		return text
	}
	return strings.ToUpper(text[:1]) + text[1:]
}

// listFiles is the regular files in a folder whose names match, sorted; none when the folder is not there.
func listFiles(folder string, match func(string) bool) []string {
	entries, err := os.ReadDir(folder)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if e.Type().IsRegular() && match(e.Name()) {
			out = append(out, filepath.Join(folder, e.Name()))
		}
	}
	sort.Strings(out)
	return out
}

// specOf is a slice's spec in the draft workspace (Studio.spec_of): specs/slices/SLICE-NNN-<name>.md, never a
// link. More than one is a refusal.
func (s *Studio) specOf(sliceID string) (string, error) {
	var found []string
	for _, path := range listFiles(s.draftPath("specs/slices"), func(name string) bool {
		m := specNameRE.FindStringSubmatch(name)
		return m != nil && m[1] == sliceID
	}) {
		found = append(found, path)
	}
	if len(found) > 1 {
		var names []string
		for _, p := range found {
			names = append(names, filepath.Base(p))
		}
		return "", refuse(fmt.Sprintf("%s has more than one spec file: %s. Keep one.", sliceID, strings.Join(names, ", ")))
	}
	if len(found) == 0 {
		return "", nil
	}
	return found[0], nil
}

func (s *Studio) intentPath(sliceID string) string {
	return s.draftPath("product/intents/" + sliceID + ".md")
}

// records is every record of one kind in the draft ("epics", "slices"), by ID; one that cannot be read is an
// empty object, as Studio.all reads them.
func (s *Studio) records(folder, prefix string, rule *regexp.Regexp) map[string]obj {
	found := map[string]obj{}
	for _, path := range listFiles(s.draftPath("product/"+folder), func(name string) bool {
		return strings.HasPrefix(name, prefix+"-") && strings.HasSuffix(name, ".json") && rule.MatchString(strings.TrimSuffix(name, ".json"))
	}) {
		id := strings.TrimSuffix(filepath.Base(path), ".json")
		o, ok := readObj(path)
		if !ok {
			o = obj{}
		}
		found[id] = o
	}
	return found
}

func (s *Studio) slices() map[string]obj { return s.records("slices", "SLICE", sliceIDRE) }

func (s *Studio) epics() map[string]obj { return s.records("epics", "EPIC", epicIDRE) }

func (s *Studio) projectRecord() (obj, bool) { return readObj(s.draftPath("product/project.json")) }

func (s *Studio) hasProject() bool { return isFile(s.draftPath("product/project.json")) }

// machVersion is MACH's version from the project's install record; nil when it cannot be read (said, not guessed).
func machVersion(project string) *string {
	var record struct {
		Version string `json:"version"`
	}
	if store.Read(filepath.Join(project, ".factory", ".mach-manifest.json"), &record) != nil {
		return nil
	}
	if record.Version == "" || len(record.Version) > 64 || !regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+`).MatchString(record.Version) {
		return nil
	}
	return &record.Version
}

// lines splits text as Python's str.splitlines reads a spec: \n, \r\n and \r end a line.
func lines(text string) []string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	out := strings.Split(text, "\n")
	if len(out) > 0 && out[len(out)-1] == "" {
		out = out[:len(out)-1]
	}
	return out
}

func sprintf(format string, args ...any) string { return fmt.Sprintf(format, args...) }

var ownerIDRE = regexp.MustCompile(`(SLICE|EPIC|IDEA|PP|TN|PRD|DES)-[0-9]+`)

type regexpT = regexp.Regexp

func regexpOf(pattern string) *regexp.Regexp { return regexp.MustCompile(pattern) }

func mkdirAll(path string) error { return os.MkdirAll(path, 0o755) }

// canonicalRecord is a record this package owns as Product Studio writes it: every field it does not know kept
// (store.Marshal), then keys sorted, two-space indent and a final newline.
func canonicalRecord(v any) ([]byte, error) {
	data, err := store.Marshal(v)
	if err != nil {
		return nil, err
	}
	value := jsontext.Value(bytes.TrimSpace(data))
	if err := value.Canonicalize(); err != nil {
		return nil, err
	}
	if err := value.Indent(jsontext.WithIndent("  ")); err != nil {
		return nil, err
	}
	return append([]byte(value), '\n'), nil
}

// compactSorted is a value as Python's json.dumps(sort_keys=True, ensure_ascii=False) writes it on one line: keys
// sorted, ", " and ": " between items. 0.38.1 logs each merged principle or need by the SHA-256 of this form, so a
// resume reads the log it wrote.
func compactSorted(v any) []byte {
	value := jsontext.Value(canonical(v))
	if err := value.Format(jsontext.SpaceAfterColon(true), jsontext.SpaceAfterComma(true)); err != nil {
		panic(err)
	}
	return []byte(value)
}

// ignoreLine keeps Product Studio's workspace out of `git status`.
const ignoreLine = ".factory/studio/"

// ensureIgnored adds .factory/studio/ to the repository's info/exclude unless Git already ignores it
// (Studio.ensure_ignored), so drafts never dirty the project's own folder.
func ensureIgnored(c *cli.Call, project string) error {
	repo := gitx.At(project)
	if !repo.Has(c, "rev-parse", "--is-inside-work-tree") || repo.Has(c, "check-ignore", "-q", ".factory/studio/probe") {
		return nil
	}
	common, err := repo.Common(c)
	if err != nil || common == "" {
		return nil
	}
	exclude := filepath.Join(common, "info", "exclude")
	existing, _ := os.ReadFile(exclude)
	for _, line := range strings.Split(string(existing), "\n") {
		if line == ignoreLine {
			return nil
		}
	}
	text := string(existing)
	if text != "" && !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	return writeWhole(exclude, []byte(text+ignoreLine+"\n"))
}

func jsonUnmarshal(data []byte, v any) error { return json.Unmarshal(data, v) }

var _ fs.FileMode
var _ = bytes.Equal
