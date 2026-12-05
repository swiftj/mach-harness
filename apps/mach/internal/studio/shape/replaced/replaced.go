// Package replaced keeps the versions a product manager's act replaced, so a person can get them back. Nobody is
// ever blocked by another person's work: when a product manager marks their text ready over a newer version someone
// else saved, publishes their principles or technical needs over a newer set, opens a slice over other text in the
// workspace, or brings in a project over a file they changed, the other version is written here first, whole, and
// never overwritten:
//
//	.factory/studio/replaced/<what>-<UTC time>[-n]/   the files as they were, and kept.json saying what they are
//
// Putting one back (the shape package's restore) keeps what is there now first in the same way.
//
// 0.38.1: skills/studio/scripts/replaced.py.
package replaced

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"mach/internal/store"
	"mach/internal/studio/product"
)

// Folder is the folder under .factory/studio that holds the kept versions.
const Folder = "replaced"

// Restorable are the kinds of kept version MACH can put back by itself.
var Restorable = []string{"slice", "principles", "needs", "files"}

var nameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,150}$`)

// Meta is what a kept version is: kept.json's own fields beside the name, the files and the time. Rest keeps what
// another version wrote.
type Meta struct {
	What      string               `json:"what"`
	From      string               `json:"from,omitempty"`       // "yours": the product manager's own text, kept by a restore
	ProjectID string               `json:"project_id,omitempty"` // a project record kept (joining took the repository's over it)
	SliceID   string               `json:"slice_id,omitempty"`
	Issue     int                  `json:"issue,omitzero"`
	Revision  int                  `json:"revision,omitzero"`
	By        product.Kept[string] `json:"by,omitzero"` // who saved it, null when not known; no key for your own
	At        product.Kept[string] `json:"at,omitzero"`
	About     string               `json:"about,omitempty"`
	To        map[string]string    `json:"to,omitempty"` // "files": each file's place in the draft workspace
}

// Record is kept.json: Meta's fields, the name, the files and the time.
type Record struct {
	SchemaVersion int                  `json:"schema_version"`
	Name          string               `json:"name"`
	What          string               `json:"what"`
	From          string               `json:"from,omitempty"`
	ProjectID     string               `json:"project_id,omitempty"`
	SliceID       string               `json:"slice_id,omitempty"`
	Issue         int                  `json:"issue,omitzero"`
	Revision      int                  `json:"revision,omitzero"`
	By            product.Kept[string] `json:"by,omitzero"`
	At            product.Kept[string] `json:"at,omitzero"`
	About         string               `json:"about,omitempty"`
	To            map[string]string    `json:"to,omitempty"`
	Files         []string             `json:"files"`
	KeptAt        string               `json:"kept_at"`
	Rest          store.Rest           `json:"-"`
}

// Row is one kept version as listed.
type Row struct {
	Record
	Where      string `json:"where"` // relative to the project, ending in "/"
	Restorable bool   `json:"restorable"`
	Words      string `json:"words,omitempty"`
}

func stamp(now time.Time) string {
	now = now.UTC()
	return now.Format("20060102T150405") + fmt.Sprintf("%06dZ", now.Nanosecond()/1000)
}

// Keep writes files into a new folder under home/replaced, named for what they are and when, with a counter if that
// name is taken. An existing folder is never written to. It returns the folder.
func Keep(home string, now time.Time, name string, files map[string]string, meta Meta) (string, error) {
	base := filepath.Join(home, Folder)
	target := filepath.Join(base, name+"-"+stamp(now))
	for count := 2; exists(target); count++ {
		target = filepath.Join(base, fmt.Sprintf("%s-%s-%d", name, stamp(now), count))
	}
	names := make([]string, 0, len(files))
	for file, text := range files {
		if err := store.WriteFile(filepath.Join(target, file), []byte(text), 0o644); err != nil {
			return "", fmt.Errorf("keeping %s: %w", file, err)
		}
		names = append(names, file)
	}
	sort.Strings(names)
	record := Record{SchemaVersion: 1, Name: filepath.Base(target), What: meta.What, From: meta.From, ProjectID: meta.ProjectID, SliceID: meta.SliceID, Issue: meta.Issue,
		Revision: meta.Revision, By: meta.By, At: meta.At, About: meta.About, To: meta.To, Files: names, KeptAt: now.UTC().Format("2006-01-02T15:04:05Z")} // 0.38.1: replaced.py keep, kept_at
	if record.What == "" {
		record.What = "unknown"
	}
	if err := store.Write(filepath.Join(target, "kept.json"), &record); err != nil {
		return "", err
	}
	return target, nil
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// List is every kept version, newest first, with where it is.
func List(home, project string) []Row {
	base := filepath.Join(home, Folder)
	if fi, err := os.Lstat(base); err != nil || !fi.IsDir() {
		return []Row{}
	}
	entries, _ := os.ReadDir(base)
	rows := []Row{}
	for _, e := range entries {
		folder := filepath.Join(base, e.Name())
		if fi, err := os.Lstat(folder); err != nil || !fi.IsDir() {
			continue
		}
		var record Record
		if err := store.Read(filepath.Join(folder, "kept.json"), &record); err != nil {
			record = Record{What: "unknown"}
		}
		record.Name = e.Name()
		rel, _ := filepath.Rel(project, folder)
		rows = append(rows, Row{Record: record, Where: filepath.ToSlash(rel) + "/", Restorable: contains(Restorable, record.What)})
	}
	sort.SliceStable(rows, func(a, b int) bool { return rows[a].KeptAt > rows[b].KeptAt })
	return rows
}

// Find is one kept version by its name, or the first whose name starts with it. ok is false for none.
func Find(home, project, name string) (Row, bool) {
	rows := List(home, project)
	for _, row := range rows {
		if row.Name == name {
			return row, true
		}
	}
	if nameRE.MatchString(name) {
		for _, row := range rows {
			if strings.HasPrefix(row.Name, name) {
				return row, true
			}
		}
	}
	return Row{}, false
}

// Words is one line a person reads about a kept version.
func Words(row Row) string {
	who, version, issue := "", "", ""
	if row.By.Value() != "" {
		who = "@" + row.By.Value() + "'s "
	}
	if row.Revision != 0 {
		version = fmt.Sprintf("version %d of ", row.Revision)
	}
	if row.Issue != 0 {
		issue = fmt.Sprintf(" (#%d)", row.Issue)
	}
	var subject string
	switch row.What {
	case "slice":
		subject = who + version + row.SliceID + issue
		if row.From == "yours" {
			subject = "your draft of " + row.SliceID
		}
	case "principles":
		subject = who + version + "the principles" + issue
	case "needs":
		subject = who + version + "the technical needs" + issue
	case "project_issue":
		subject = "the project's issue text" + issue + ", not in the form MACH writes"
	case "files":
		subject = row.About
		if subject == "" {
			subject = "files from your workspace"
		}
	default:
		subject = "a kept version"
	}
	at := row.KeptAt
	if len(at) > 16 {
		at = at[:16]
	}
	return strings.ToUpper(subject[:1]) + subject[1:] + ", kept " + strings.Replace(at, "T", " ", 1) + " UTC at " + row.Where
}

// ReadFiles is the named files of a kept folder that are there, as text.
func ReadFiles(folder string, names []string) map[string]string {
	found := map[string]string{}
	for _, name := range names {
		path := filepath.Join(folder, name)
		if fi, err := os.Lstat(path); err != nil || !fi.Mode().IsRegular() {
			continue
		}
		if data, err := os.ReadFile(path); err == nil {
			found[name] = strings.ToValidUTF8(string(data), "�")
		}
	}
	return found
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
