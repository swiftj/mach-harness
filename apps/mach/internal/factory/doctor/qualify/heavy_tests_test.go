package qualify

import (
	"slices"
	"testing"
)

// 0.38.1's tests/test_heavy_tests.py QualifyTest: release qualification runs the whole suite and the release's commands with
// build.heavy_tests and a lighter checkpoint command set; no lighter command takes their place.
func TestQualificationRunsTheWholeSuiteWithHeavyTestsSet(t *testing.T) {
	w := newWorld(t)
	w.land(land{})
	w.p.Git("rm", "-q", "ok.txt")
	w.p.Git("commit", "-q", "-m", "break the suite")
	w.p.Record(".factory/config.json", map[string]any{
		"audit":   map[string]any{"commands": map[string]string{"test": "sh -c 'test -f ok.txt'"}},
		"release": map[string]string{"integration_command": "sh -c 'test -f ok.txt'"},
		"build":   map[string]any{"heavy_tests": []string{"ok.txt"}, "commands": map[string]string{"test_checkpoint": "true"}},
	})
	w.scan(w.head(), nil, nil, nil)
	result := w.qualify("SLICE-001")
	eq(t, result.Outcome, Blocked, "outcome: the heavy check ran and failed")
	if !slices.Contains(result.UnresolvedBlockers, "suite") {
		t.Errorf("blockers: %v", result.UnresolvedBlockers)
	}
}
