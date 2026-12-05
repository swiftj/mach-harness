package executor

import (
	"slices"
	"testing"
)

// A run may run .factory/bin/mach, so its file tools must not be able to write there: otherwise a run could replace
// the program and then run its replacement.
func TestARunsFileToolsAreKeptOutOfTheProgramsFolder(t *testing.T) {
	rules := Protected("/work/shop", "/tmp/plugin")
	for _, want := range []string{"Edit(//work/shop/.factory/bin/**)", "Edit(//work/shop/.factory/local/**)", "Edit(//work/shop/.claude/**)", "Edit(//tmp/plugin/**)"} {
		if !slices.Contains(rules, want) {
			t.Errorf("%s is not among the protected edits: %v", want, rules)
		}
	}
}
