package merge

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mach/internal/station/merge/record"
)

// A project's advisory seat (0.52.0): its findings are posted and written in the change record marked advisory, its
// blocker is not one the record counts, and the pull request names its vote apart from the panel's.
func TestTheProjectsAdvisorySeatIsShownMarked(t *testing.T) {
	f, _, gh := prFixture(t)
	vote := map[string]any{"reviewer": "team-panel", "vote": "REJECT", "advisory": true, "skill": "our-review-skill", "findings": []map[string]any{
		{"severity": "blocker", "advisory": true, "title": "Our house rule on retries", "detail": "The retry loop has no limit, which our skill forbids.",
			"file": "app/invite.py", "rule": "house rule 3"}}}
	data, _ := json.Marshal(vote)
	os.WriteFile(f.cellDir("review", "round-2", "votes", "team-panel.json"), data, 0o644)
	for _, path := range []string{f.cellDir("review", "decision.json"), f.cellDir("review", "round-2", "decision.json")} {
		d := f.json(path)
		d["extra_seats"] = []any{map[string]any{"seat": "team-panel", "skill": "our-review-skill", "counts": false, "advisory": true, "vote": "REJECT",
			"gave": "findings", "findings": 1}}
		d["advisory_findings"] = 1
		data, _ := json.Marshal(d)
		os.WriteFile(path, data, 0o644)
	}
	done := f.result("run", id)
	if done.Status != "MERGED" {
		t.Fatalf("%+v", done)
	}
	calls := strings.Join(ghCalls(gh), "\n")
	if !strings.Contains(calls, "team-panel REJECT (advisory)") {
		t.Errorf("the pull request does not name the advisory seat apart:\n%s", calls)
	}
	var review reviewPayload
	json.Unmarshal([]byte(ghPosts(gh)[0]), &review)
	if !strings.Contains(review.Body, "**team-panel** · blocker · advisory, did not change the outcome") {
		t.Errorf("posted without its mark:\n%s", review.Body)
	}
	text := f.GitIn(f.work(), "show", "HEAD:docs/changes/LOCAL-001.md")
	for _, want := range []string{"- team-panel: REJECT (advisory: the project's own seat, whose vote does not change the outcome)",
		"- team-panel, blocker, advisory: **Our house rule on retries**"} {
		if !strings.Contains(text, want) {
			t.Errorf("the change record lacks %q", want)
		}
	}
	facts := record.ReadFacts(text)
	for _, b := range facts["blockers"].([]any) {
		if strings.Contains(filepath.ToSlash(b.(map[string]any)["title"].(string)), "house rule") {
			t.Fatal("an advisory blocker is counted among the record's blockers")
		}
	}
}
