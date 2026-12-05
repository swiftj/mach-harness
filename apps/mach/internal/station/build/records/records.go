// Package records is the few changes to the build station's records (a ticket's build.json and build-report.json) that
// other parts of MACH make: commits made outside the stations noted as a deviation after a take-over (the work
// package's Watch), and the build report's head moved to the commit to be verified next (the merge station voiding
// an approval or sending a ticket back, and the intent station accepting a decision record on a built branch).
//
// It is the build station's, and the only place outside the build station's own packages that writes those records.
// It is a leaf (it imports only store) so that work, which every station imports and which build imports, can call it
// without a cycle; handing work a function value instead would have to reach every station's take-over watch through
// each station's needs, for one small write. Every change is made under the record's lock (store.Update).
package records

import (
	"encoding/json/jsontext"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"mach/internal/store"
)

const (
	// Build is a ticket's build: tasks, runs and deviations.
	Build = "build.json"
	// Report is the finish's report, the record verify, review and merge read.
	Report = "build-report.json"
)

// unchanged stops store.Update writing anything.
var unchanged = errors.New("unchanged")

// NoteCommitsOutside records commits made on the branch outside MACH's stations since a take-over (said is the sentence
// the station said) as a deviation in build.json and build-report.json, each that exists, for the reviewers. The
// entry's loop is the record's loop (build.json) or review_loop (the report). Never fails: what cannot be written is
// left as it was. 0.38.1: claim.py watch.
func NoteCommitsOutside(ticketDir, said string, commits []string, at string) {
	for _, name := range []string{Build, Report} {
		path := filepath.Join(ticketDir, name)
		if !isFile(path) {
			continue
		}
		var record withDeviations
		_ = store.Update(path, &record, func(r *withDeviations) error {
			loop := 0
			if r.Loop != nil {
				loop = *r.Loop
			} else if r.ReviewLoop != nil {
				loop = *r.ReviewLoop
			}
			entry, err := store.Marshal(map[string]any{"task": nil, "type": "commits-outside-stations", "detail": said, "commits": commits,
				"by": "MACH", "at": at, "loop": loop})
			if err != nil {
				return err
			}
			r.Deviations = append(r.Deviations, jsontext.Value(strings.TrimSpace(string(entry))))
			return nil
		})
	}
}

// withDeviations is the part of build.json and build-report.json a deviation changes.
type withDeviations struct {
	Loop       *int             `json:"loop,omitzero"`
	ReviewLoop *int             `json:"review_loop,omitzero"`
	Deviations []jsontext.Value `json:"deviations"`
	Rest       store.Rest       `json:"-"`
}

// reportHead is the part of build-report.json a moved head changes.
type reportHead struct {
	Head string     `json:"head"`
	Rest store.Rest `json:"-"`
}

// MoveHead sets build-report.json's head to the commit that is verified next, the rest of the report as it was. A
// ticket with no report gets one holding the head alone, as 0.38.1's merge station wrote it. 0.38.1: merge.py
// void_approval and send_back.
func MoveHead(ticketDir, head string) error {
	var r reportHead
	return store.Update(filepath.Join(ticketDir, Report), &r, func(r *reportHead) error { r.Head = head; return nil })
}

// MoveHeadFrom moves build-report.json's head from before to after, and only when the report is there and still at
// before: a commit added on top of what was built. Reports whether it moved. 0.38.1: cell.py adr-accept.
func MoveHeadFrom(ticketDir, before, after string) (bool, error) {
	path := filepath.Join(ticketDir, Report)
	if !isFile(path) {
		return false, nil
	}
	var r reportHead
	err := store.Update(path, &r, func(r *reportHead) error {
		if r.Head != before {
			return unchanged
		}
		r.Head = after
		return nil
	})
	if errors.Is(err, unchanged) {
		return false, nil
	}
	return err == nil, err
}

func isFile(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode().IsRegular()
}
