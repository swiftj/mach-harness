package ingest

import (
	"path/filepath"
	"testing"

	"mach/observer/internal/normalize"
	"mach/observer/internal/redact"
	"mach/observer/internal/testkit"
)

// 0.52.0: a project's own review seat votes in votes/<seat>.json with its name as the reviewer.
// The people scan never learns it as a person's name (it would be scrubbed from every text served),
// and still learns a person named anywhere else in the round's records.
func TestThePeopleScanNeverLearnsAnExtraSeat(t *testing.T) {
	root := testkit.Project(t)
	dir := testkit.CellDir(root, "T-7")
	testkit.WriteFile(t, filepath.Join(dir, "review", "round-1", "votes", "team-panel.json"),
		mustJSON(map[string]any{"reviewer": "team-panel", "vote": "APPROVE", "skill": "team-panel"}))
	testkit.WriteFile(t, filepath.Join(dir, "review", "round-1", "votes", "docs-check.json"),
		mustJSON(map[string]any{"reviewer": "docs-check", "vote": "NONE", "advisory": true, "text": true}))
	testkit.WriteFile(t, filepath.Join(dir, "review", "round-1", "decision.json"),
		mustJSON(map[string]any{"outcome": "APPROVED", "human_approval": map[string]any{"by": "Margaret Hamilton"}}))
	p := newPeopleScan(root)
	p.cell("T-7", normalize.DirFiles{Dir: dir}, 1)
	people := redact.PeopleFor(root)
	for _, seat := range []string{"team-panel", "docs-check"} {
		if people.Is(seat) {
			t.Errorf("%s was learned as a person", seat)
		}
	}
	if !people.Is("margaret hamilton") {
		t.Fatal("the approver was not learned")
	}
}
