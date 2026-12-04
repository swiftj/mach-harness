package mainline

import (
	"encoding/json/jsontext"

	"mach/internal/station/build/core"
	"mach/internal/store"
	"mach/internal/work"
)

// cell.json's three fields this package owns, typed in the work package (work.StationFields). main_conflict is also
// written by the merge station (during "renumber", "meeting", "revalidate"); every one of its sources writes the same
// shape, and fields this type does not name survive.
type (
	// Conflict is cell.json's main_conflict: a conflict with main found by one of its sources, which the builder
	// resolves with resolve-main (or a person, on the ticket's branch).
	Conflict = work.MainConflict
	// Resolving is the builder's resolution under way.
	Resolving = work.ConflictResolving
	// Stopped is why the builder said it cannot resolve the conflict.
	Stopped = work.ConflictStopped
	// Asked is a person letting the builder try again.
	Asked = work.ConflictAsked
	// Resolution is cell.json's main_resolution: the last conflict with main resolved, for the routing sheet and the
	// Factory Floor.
	Resolution = work.MainResolution
	// TestsAfter is the test run on a merge of main: by resolve-main --done, and by a revision after its merge.
	TestsAfter = work.TestsAfter
)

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

// ConflictOf is cell.json's main_conflict, or nil when none is recorded: a copy, changed and saved with setConflict.
func ConflictOf(c *work.Cell) *Conflict {
	if c.MainConflict == nil {
		return nil
	}
	conflict := *c.MainConflict
	return &conflict
}

// ResolutionOf is cell.json's main_resolution, or nil.
func ResolutionOf(c *work.Cell) *Resolution {
	if c.MainResolution == nil {
		return nil
	}
	r := *c.MainResolution
	return &r
}

// resolvedOf is cell.json's main_resolved: a resolution the start or revision that found the conflict takes as its own.
func resolvedOf(c *work.Cell) *core.MainMerge {
	if c.MainResolved == nil {
		return nil
	}
	m := *c.MainResolved
	return &m
}

// setConflict writes main_conflict (nil removes it) through the work package.
func setConflict(b *core.Build, conflict *Conflict) error {
	return b.UpdateInfo(func(c *work.Cell) error {
		c.MainConflict = conflict
		return nil
	})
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
