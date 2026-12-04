package fault

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"mach/internal/store"
)

// read is the record at path, or false when it is a link, cannot be read, or is not a fault record.
func read(path string) (Record, bool) {
	var r Record
	if isLink(path) || store.Read(path, &r) != nil || !idRE.MatchString(r.ID) || !fingerprintRE.MatchString(r.Fingerprint) {
		return Record{}, false
	}
	return r, true
}

// prune keeps at most MaxRecords: the reported ones go first, then the least recently seen. keep is never removed.
func prune(where, keep string) {
	names := recordNames(where)
	if len(names) <= MaxRecords {
		return
	}
	type dated struct {
		unreported bool
		lastSeen   string
		path       string
	}
	var all []dated
	for _, name := range names {
		p := filepath.Join(where, name)
		r, _ := read(p)
		all = append(all, dated{r.Reported == nil, r.LastSeen, p})
	}
	sort.Slice(all, func(i, j int) bool {
		a, b := all[i], all[j]
		if a.unreported != b.unreported {
			return !a.unreported
		}
		if a.lastSeen != b.lastSeen {
			return a.lastSeen < b.lastSeen
		}
		return a.path < b.path
	})
	for _, item := range all[:len(all)-MaxRecords] {
		if item.path != keep {
			_ = os.Remove(item.path)
		}
	}
}

// recordNames is the names of the record files in where, sorted.
func recordNames(where string) []string {
	entries, err := os.ReadDir(where)
	if err != nil {
		return nil
	}
	var names []string
	for _, e := range entries {
		if id, ok := strings.CutSuffix(e.Name(), ".json"); ok && idRE.MatchString(id) {
			names = append(names, e.Name())
		}
	}
	return names
}

// Records is every readable fault record of the project, most recently seen first. It reads only; it never creates
// the folder.
func Records(project string) []Record {
	where := Folder(project)
	if isLink(where) || !isDir(where) {
		return nil
	}
	names := recordNames(where)
	if len(names) > MaxRecords*4 {
		names = names[:MaxRecords*4]
	}
	var found []Record
	for _, name := range names {
		if r, ok := read(filepath.Join(where, name)); ok && r.ID+".json" == name {
			found = append(found, r)
		}
	}
	sort.SliceStable(found, func(i, j int) bool { return found[i].LastSeen > found[j].LastSeen })
	return found
}

var missingAttribute = regexp.MustCompile(`^module '([\w.]+)' has no attribute `)

// outdatedMix is a record 0.38.x wrote when MACH's Python files in a project came from different versions, and MACH has
// been installed again since (the record names another version): not a defect, so it is not offered for a report.
func outdatedMix(r Record, version string) bool {
	if r.Exception != "AttributeError" || r.Message == nil || !missingAttribute.MatchString(*r.Message) {
		return false
	}
	return r.Mach.Version != nil && *r.Mach.Version != "" && version != "" && *r.Mach.Version != version
}

// Unreported is the records a person has not reported yet, most recently seen first. version is mach's own version.
func Unreported(project, version string) []Record {
	var out []Record
	for _, r := range Records(project) {
		if r.Reported == nil && !outdatedMix(r, version) {
			out = append(out, r)
		}
	}
	return out
}

// Load is one record by its id; false when there is none.
func Load(project, id string) (Record, bool) {
	if !idRE.MatchString(id) {
		return Record{}, false
	}
	r, ok := read(filepath.Join(Folder(project), id+".json"))
	return r, ok && r.ID == id
}

// MarkReported records, after a person filed a fault, the address of the issue it was filed as or added to ("as" is
// how: "new" or "comment"), and when.
func MarkReported(project, id, url, as string, now time.Time) error {
	if !idRE.MatchString(id) {
		return fmt.Errorf("%q is not a fault's id", id)
	}
	where := Folder(project)
	unlock, err := store.Lock(filepath.Join(where, ".lock"))
	if err != nil {
		return err
	}
	defer unlock()
	p := filepath.Join(where, id+".json")
	r, ok := read(p)
	if !ok {
		return nil
	}
	r.Reported = &Reported{At: stamp(now), URL: url, As: as, Count: r.Count}
	return writePrivate(p, r)
}

// Offer is the one line status, next and doctor add while unreported faults exist.
func Offer(count int, reportCommand string) string {
	errors := "internal errors"
	if count == 1 {
		errors = "internal error"
	}
	return fmt.Sprintf("MACH hit %d %s on this machine. %s shows what would be sent.", count, errors, reportCommand)
}

// Summary is one fault in a few identifiers: its id, kind, program, command and count.
func (r Record) Summary() string {
	script := r.Script
	if script == "" {
		script = "?"
	}
	words := strings.Join(append([]string{path.Base(script)}, r.Command...), " ")
	times := "times"
	if r.Count == 1 {
		times = "time"
	}
	return fmt.Sprintf("%s (%s in %s, %d %s)", r.ID, r.Exception, words, r.Count, times)
}
