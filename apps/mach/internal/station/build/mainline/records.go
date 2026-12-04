package mainline

import (
	"encoding/json/jsontext"

	"mach/internal/station/build/core"
	"mach/internal/store"
	"mach/internal/work"
)

// cell.json's three fields this package owns. main_conflict is also written by the merge station (during "renumber",
// "meeting", "revalidate"); every one of its sources writes the same shape, and fields this type does not name survive.
const (
	conflictKey   = "main_conflict"
	resolutionKey = "main_resolution"
	resolvedKey   = "main_resolved"
)

// Conflict is cell.json's main_conflict: a conflict with main found by one of its sources, which the builder resolves
// with resolve-main (or a person, on the ticket's branch).
type Conflict struct {
	During     string `json:"during"` // "start", "revise", "between tasks", "renumber", "meeting", "revalidate"
	Main       string `json:"main"`
	MainCommit string `json:"main_commit"` // the project's own folder's HEAD when it was found
	// MergeWith is the commit to merge when it is not MainCommit (the remote's, or the commit another copy landed as),
	// and Source the remote-tracking name it came from.
	MergeWith    string     `json:"merge_with,omitzero"`
	Source       string     `json:"source,omitzero"`
	BranchCommit string     `json:"branch_commit"`
	Behind       *int       `json:"behind"`
	Files        []string   `json:"files"`
	Folder       string     `json:"folder"`
	Findings     *string    `json:"findings"`
	Loop         *int       `json:"loop,omitzero"`
	At           string     `json:"at"`
	Resolving    *Resolving `json:"resolving,omitzero"`
	// BuilderStopped is the builder's word that it cannot be resolved without changing what the spec asks; AskedAgain a
	// person's word to let it try again.
	BuilderStopped *Stopped   `json:"builder_stopped,omitzero"`
	AskedAgain     *Asked     `json:"asked_again,omitzero"`
	Rest           store.Rest `json:"-"`
}

// Resolving is the builder's resolution under way.
type Resolving struct {
	By           string     `json:"by"`
	StartedAt    string     `json:"started_at"`
	MainCommit   string     `json:"main_commit"`
	BranchCommit string     `json:"branch_commit"`
	Files        []string   `json:"files"`
	Rest         store.Rest `json:"-"`
}

// Stopped is why the builder said it cannot resolve the conflict.
type Stopped struct {
	Reason string     `json:"reason"`
	At     string     `json:"at"`
	Rest   store.Rest `json:"-"`
}

// Asked is a person letting the builder try again.
type Asked struct {
	By       string     `json:"by"`
	Via      *string    `json:"via"`
	At       string     `json:"at"`
	After    string     `json:"after,omitzero"`    // the builder's earlier reason
	Guidance string     `json:"guidance,omitzero"` // the file in the ticket's folder holding the person's words
	Rest     store.Rest `json:"-"`
}

// Resolution is cell.json's main_resolution: the last conflict with main resolved, for the routing sheet and the
// Factory Floor.
type Resolution struct {
	When         string      `json:"when"`
	By           string      `json:"by"`
	Name         string      `json:"name,omitzero"`
	Main         string      `json:"main"`
	MainCommit   *string     `json:"main_commit"`
	BranchCommit *string     `json:"branch_commit"`
	MergeCommit  string      `json:"merge_commit"`
	Files        []string    `json:"files"`
	ExtraFiles   []string    `json:"extra_files,omitzero"`
	TestsAfter   *TestsAfter `json:"tests_after,omitzero"`
	At           string      `json:"at"`
	Rest         store.Rest  `json:"-"`
}

// TestsAfter is the test run on a merge of main: by resolve-main --done, and by a revision after its merge.
type TestsAfter struct {
	Passed   bool       `json:"passed"`
	ExitCode int        `json:"exit_code"`
	Seconds  float64    `json:"seconds"`
	Command  string     `json:"command"`
	Rest     store.Rest `json:"-"`
}

// The fields of a main_merges entry core.MainMerge does not name, which this package writes into its Rest: the
// conflicted files, the files a resolution changed that neither side had, the tests run on it, when the builder started,
// the person's name and where they decided, whether update asked for it, and (in main_resolved) the revision's findings.
const (
	mergeFiles      = "files"
	mergeExtraFiles = "extra_files"
	mergeTestsAfter = "tests_after"
	mergeStartedAt  = "started_at"
	mergeName       = "name"
	mergeVia        = "via"
	mergeAsked      = "asked"
	mergeFindings   = "findings"
)

// ConflictOf is cell.json's main_conflict, or nil when none is recorded (or it is not an object).
func ConflictOf(c *work.Cell) *Conflict {
	var conflict Conflict
	if ok, err := c.Extra(conflictKey, &conflict); !ok || err != nil {
		return nil
	}
	return &conflict
}

// ResolutionOf is cell.json's main_resolution, or nil.
func ResolutionOf(c *work.Cell) *Resolution {
	var r Resolution
	if ok, err := c.Extra(resolutionKey, &r); !ok || err != nil {
		return nil
	}
	return &r
}

// resolvedOf is cell.json's main_resolved: a resolution the start or revision that found the conflict takes as its own.
func resolvedOf(c *work.Cell) *core.MainMerge {
	var m core.MainMerge
	if ok, err := c.Extra(resolvedKey, &m); !ok || err != nil {
		return nil
	}
	return &m
}

// setConflict writes main_conflict (nil removes it) through the work package.
func setConflict(b *core.Build, conflict *Conflict) error {
	return b.UpdateInfo(func(c *work.Cell) error {
		if conflict == nil {
			return c.SetExtra(conflictKey, nil)
		}
		return setRecord(c, conflictKey, conflict)
	})
}

// setRecord sets a station field of cell.json to a record, keeping the fields of its Rest (work.Cell.SetExtra marshals
// with encoding/json, which leaves Rest out).
func setRecord(c *work.Cell, key string, v any) error {
	data, err := raw(v)
	if err != nil {
		return err
	}
	return c.SetExtra(key, data)
}

// raw is a record as a JSON value, its Rest included.
func raw(v any) (jsontext.Value, error) {
	data, err := store.Marshal(v)
	if err != nil {
		return nil, err
	}
	value := jsontext.Value(data)
	if err := value.Compact(); err != nil {
		return nil, err
	}
	return value, nil
}

// setRest sets a field of a merge record core.MainMerge does not name.
func setRest(m *core.MainMerge, key string, v any) {
	if m.Rest == nil {
		m.Rest = store.Rest{}
	}
	if data, err := raw(v); err == nil {
		m.Rest[key] = data
	}
}

// restStrings reads a list of names from a merge record's Rest.
func restStrings(m *core.MainMerge, key string) []string {
	var out []string
	core.Decode(m.Rest[key], &out)
	return out
}

// restValue is a merge record's field from its Rest, as written.
func restValue(m *core.MainMerge, key string) jsontext.Value { return m.Rest[key] }
