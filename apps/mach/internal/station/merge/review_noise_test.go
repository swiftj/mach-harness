package merge

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// From 0.38.1's tests/test_review_noise.py ShownTest: the pull request's review text and the change record show each note's
// weight, important notes before the kept nits, and the count of nits the review station did not keep.

func nitFinding(title string) map[string]any {
	return map[string]any{"severity": "note", "weight": "nit", "title": title, "detail": "A clearer variable name would read better in this function."}
}

// weighedVotes writes the approving round's votes as the review station keeps them under review.nit_cap 1: the
// architecture seat listed three nits and kept the first.
func weighedVotes(f *fx) {
	round := f.cellDir("review", "round-2", "votes")
	write := func(seat string, findings []map[string]any, dropped int) {
		v := map[string]any{"reviewer": seat, "vote": "APPROVE", "findings": findings}
		if dropped > 0 {
			v["nits_dropped"], v["nit_cap"] = dropped, 1
		}
		data, _ := json.Marshal(v)
		os.WriteFile(filepath.Join(round, seat+".json"), data, 0o644)
	}
	important := map[string]any{"severity": "note", "weight": "important", "title": "Weak test for FR-02", "detail": "The test would pass if the seat were never held."}
	write("architecture", []map[string]any{nitFinding("Nit number 1"), important}, 2)
	write("security", []map[string]any{}, 0)
	write("product", []map[string]any{{"severity": "note", "title": "README could say more", "detail": "Consider one more sentence."}}, 0)
}

func TestThePullRequestReviewAndTheRecordShowWeightsAndTheNitsNotKept(t *testing.T) {
	f, _, gh := prFixture(t)
	weighedVotes(f)
	done := f.result("run", id)
	if done.Status != "MERGED" || !done.FindingsPosted.Posted {
		t.Fatalf("%+v", done.FindingsPosted)
	}
	posts := ghPosts(gh)
	if len(posts) != 1 {
		t.Fatal(posts)
	}
	var review reviewPayload
	json.Unmarshal([]byte(posts[0]), &review)
	body := review.Body
	weak, readme, nit := strings.Index(body, "Weak test for FR-02"), strings.Index(body, "README could say more"), strings.Index(body, "Nit number 1")
	if weak < 0 || readme < weak || nit < readme {
		t.Errorf("important notes, then the kept nits:\n%s", body)
	}
	for _, want := range []string{"**architecture** · note · nit, no file: **Nit number 1**", "**architecture** · note · important, no file: **Weak test for FR-02**",
		"**product** · note, no file: **README could say more**", "2 more nits the reviewers listed were not kept"} {
		if !strings.Contains(body, want) {
			t.Errorf("review body lacks %q:\n%s", want, body)
		}
	}
	text := f.GitIn(f.work(), "show", "HEAD:docs/changes/LOCAL-001.md")
	for _, want := range []string{"- architecture, note, nit: **Nit number 1**", "- architecture, note, important: **Weak test for FR-02**",
		"- product, note: **README could say more**", "- 2 more nits from architecture not kept (review.nit_cap)."} {
		if !strings.Contains(text, want) {
			t.Errorf("the change record lacks %q", want)
		}
	}
}
