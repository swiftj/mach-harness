package work

import (
	"encoding/json/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"mach/internal/issues/rules"
)

// next-id also counts the specs on the shared main as last fetched: an engineer whose checkout has fetched another's
// merged ticket, without pulling it, takes the next number. Not fetched, nothing on this computer says it is taken. From
// 0.38.1's tests/test_team_ids.py EngineerSliceIdTest.
func TestTheNextSliceIDCountsTheSharedMainAsLastFetched(t *testing.T) {
	t.Parallel()
	p := project(t)
	origin := filepath.Join(t.TempDir(), "origin.git")
	p.GitIn(filepath.Dir(origin), "init", "-q", "--bare", "-b", "main", origin)
	p.Git("remote", "add", "origin", origin)
	p.Git("push", "-q", "origin", "HEAD:main")
	other := filepath.Join(filepath.Dir(origin), "other")
	p.GitIn(filepath.Dir(origin), "clone", "-q", origin, other)
	for _, kv := range [][2]string{{"user.name", "other"}, {"user.email", "other@example.com"}, {"commit.gpgsign", "false"}} {
		p.GitIn(other, "config", kv[0], kv[1])
	}
	first := firstFree(t, p.Mach("intent", "next-id", "--count", "1").OK().Stdout)
	if err := os.MkdirAll(filepath.Join(other, "specs", "slices"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(other, "specs", "slices", first+"-invite-a-teammate.md"), []byte(strings.ReplaceAll(testSpec, "SLICE-001", first)), 0o644); err != nil {
		t.Fatal(err)
	}
	p.GitIn(other, "add", "-A")
	p.GitIn(other, "commit", "-q", "-m", "the other engineer's ticket merged")
	p.GitIn(other, "push", "-q", "origin", "HEAD:main")

	if got := firstFree(t, p.Mach("intent", "next-id", "--count", "1").OK().Stdout); got != first {
		t.Fatalf("not fetched yet: %s, want %s", got, first)
	}
	p.Git("fetch", "-q", "origin")
	if got := firstFree(t, p.Mach("intent", "next-id", "--count", "1").OK().Stdout); got == first {
		t.Fatalf("fetched: %s is taken on the shared main", got)
	}
}

func firstFree(t *testing.T, out string) string {
	t.Helper()
	var got struct {
		Next []string `json:"next"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil || len(got.Next) == 0 {
		t.Fatalf("next-id: %v %s", err, out)
	}
	return got.Next[0]
}

// On GitHub, next-id also counts every slice issue's ID, read through the ticket station; GitHub out of reach is said
// plainly and the number is given from what this computer sees. From 0.38.1's tests/test_team_ids.py GitHubSliceIdTest.
func TestASliceIssueOnGitHubHoldsItsNumber(t *testing.T) {
	p := project(t)
	p.Git("remote", "add", "origin", "git@github.com:acme/app.git")
	body, err := rules.SliceIssueBody(rules.SliceBodyFields{SliceID: "SLICE-001", Revision: 1, Epic: 1, Why: "Teammates join without an admin.\n", Spec: testSpec})
	if err != nil {
		t.Fatal(err)
	}
	list, _ := json.Marshal([]map[string]any{{"number": 2, "body": body}})
	listed := filepath.Join(t.TempDir(), "issues.json")
	if err := os.WriteFile(listed, list, 0o644); err != nil {
		t.Fatal(err)
	}
	failing := filepath.Join(filepath.Dir(listed), "failing")
	p.Program("gh", `case "$1 $2" in
"repo view") echo '{"nameWithOwner": "acme/app"}' ;;
"issue list") if [ -e '`+failing+`' ]; then echo "error connecting to api.github.com" >&2; exit 1; fi; cat '`+listed+`' ;;
*) exit 1 ;;
esac`)
	nextID := func(provider string) map[string]any {
		p.Env["ISSUE_PROVIDER"] = provider
		return answerOf(p.Mach("intent", "next-id"))
	}
	if got := nextID("local"); got["next"].([]any)[0] != "SLICE-001" {
		t.Fatalf("nothing on this computer holds it: %v", got)
	}
	got := nextID("github")
	if got["next"].([]any)[0] != "SLICE-002" || got["not_counted"] != nil {
		t.Fatalf("on GitHub: %v", got)
	}
	var existing []string
	for _, e := range got["existing"].([]any) {
		m := e.(map[string]any)
		existing = append(existing, m["id"].(string)+" "+m["file"].(string))
	}
	if !slices.Contains(existing, "SLICE-001 a slice issue on GitHub (SLICE-001)") {
		t.Fatalf("existing: %v", existing)
	}

	if err := os.WriteFile(failing, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	got = nextID("github")
	notes, _ := got["not_counted"].([]any)
	if got["next"].([]any)[0] != "SLICE-001" || len(notes) != 1 || !strings.Contains(notes[0].(string), "GitHub could not be read") ||
		!strings.Contains(notes[0].(string), "slice IDs held only by issues on GitHub were not counted") {
		t.Fatalf("GitHub out of reach: %v", got)
	}
}
