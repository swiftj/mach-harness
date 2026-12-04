package work

import (
	"testing"

	"mach/internal/store"
)

// The cell fields intake writes and the Factory reads are typed, and a cell as 0.38.1 writes them is read and written
// back with nothing lost: a null digest stays null.
func TestFactoryCellFieldsAreTyped(t *testing.T) {
	t.Parallel()
	raw := []byte(`{"ticket_id": "7", "title": "t", "mode": "interactive", "stage": "planned", "isolation": "worktree", "branch": "feature/7",
		"slice_id": "SLICE-7", "spec_path": null, "risk": "Low", "app_type": null, "contracts": [], "created_at": "2026-01-01T00:00:00Z",
		"started_before": ["SLICE-1", "SLICE-2"],
		"product": {"slice_id": "SLICE-7", "revision": 2, "digest": null, "spec_sha256": "abc", "source": "github",
			"issue": {"repository": "acme/space", "number": 7}, "depends_on": ["SLICE-1"], "jira": null},
		"spec_question": {"text": "Which?", "at": "2026-01-02T00:00:00Z", "revision": 2,
			"ask": {"by": "Dana", "at": "2026-01-02T00:00:00Z", "recorded_by": "in conversation", "posted_at": "2026-01-02T00:01:00Z"}},
		"amendments": [{"n": 1, "by": "Dana", "at": "x", "decided_at": "x", "words": "w", "summary": "s", "drafted_by": "d", "base_revision": 1,
			"recorded_by": "r", "question": null, "from_sha256": "a", "to_sha256": "b", "commit": null, "diff": "", "ids_removed": [],
			"ids_added": [], "moved": [{"ids": ["R1"], "to": "SLICE-9", "told": null, "undone_told": {"problem": "p", "attempts": 1, "at": "x"}}],
			"effects_added": [], "told": null,
			"undone": {"by": "Dana", "at": "y", "words": null, "recorded_by": "r", "commit": null, "told": {"skipped": "why"}}}],
		"main_resolved": {"when": "revise", "loop": 1, "main_commit": "m", "branch_commit": "b", "findings": "/tmp/findings.md"}}`)
	var c Cell
	if err := store.Unmarshal(raw, &c); err != nil {
		t.Fatal(err)
	}
	if len(c.StartedBefore) != 2 || c.Product.Digest != nil || Val(c.Product.SpecSHA256) != "abc" || c.Product.Issue == nil ||
		c.Product.Issue.Repository != "acme/space" || *c.Product.Issue.Number != 7 {
		t.Errorf("product: %+v %+v", c.Product, c.StartedBefore)
	}
	if c.SpecQuestion.Ask.PostedAt != "2026-01-02T00:01:00Z" || c.SpecQuestion.Ask.Problem != "" {
		t.Errorf("ask: %+v", c.SpecQuestion.Ask)
	}
	a := c.Amendments[0]
	if string(a.Undone.Told) != `{"skipped": "why"}` || len(a.Moved[0].UndoneTold) == 0 || Val(c.MainResolved.Findings) != "/tmp/findings.md" {
		t.Errorf("amendment: %s %s %+v", a.Undone.Told, a.Moved[0].UndoneTold, c.MainResolved)
	}
	for _, field := range []string{"started_before", "digest", "spec_sha256", "issue", "posted_at", "undone_told", "findings"} {
		if _, kept := c.Rest[field]; kept {
			t.Errorf("%s is still in Rest", field)
		}
	}
	written, err := store.Marshal(&c)
	if err != nil {
		t.Fatal(err)
	}
	lost(t, "cell.json", asAny(t, raw), asAny(t, written))
}
