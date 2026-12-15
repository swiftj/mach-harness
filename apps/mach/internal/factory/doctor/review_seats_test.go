package doctor

import (
	"strings"
	"testing"
)

func TestTheProjectsOwnReviewSeatsAreChecked(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.healthy(nil)
	w.p.Env["HOME"] = t.TempDir()
	_, rows, _ := w.doctor("--quick")
	if _, ok := rows["review.extra_seats"]; ok {
		t.Fatal("a row for a project with no seats of its own")
	}
	w.p.Write(".claude/skills/our-review/SKILL.md", "---\nname: our-review\n---\n")
	w.config(map[string]any{"review": map[string]any{"extra_seats": []any{map[string]any{"name": "team-panel", "skill": "our-review", "counts": true}}}})
	_, rows, _ = w.doctor("--quick")
	if got := rows["review.extra_seats"]; got.Status != OK || !strings.Contains(got.Detail, "team-panel (counting, skill our-review in the project)") {
		t.Errorf("%+v", got)
	}
	w.config(map[string]any{"review": map[string]any{"extra_seats": []any{map[string]any{"name": "team-panel", "skill": "our-review"},
		map[string]any{"name": "missing", "skill": "nowhere"}, map[string]any{"name": "acme", "skill": "acme:review"}}}})
	_, rows, _ = w.doctor("--quick")
	got := rows["review.extra_seats"]
	if got.Status != Warn || !strings.Contains(got.Detail, "The seat 'missing' names the skill 'nowhere', which is not installed") ||
		!strings.Contains(got.Detail, "so acme is not seated there") || !strings.Contains(got.Fix, "review.extra_seats in .factory/config.json") {
		t.Errorf("%+v", got)
	}
}
