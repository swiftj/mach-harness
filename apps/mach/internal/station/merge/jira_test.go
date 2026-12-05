package merge

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
)

// 0.38.1's tests/test_jira.py::MergeTest: the slice's Jira key, checked again, goes at the start of the pull request's title
// and of the local merge commit's message, and into the change record; the key adds no call to anything.

// withJira is the approved fixture with the ticket's product record holding key, merged automatically.
func withJira(t *testing.T, key string, browseURL any, method string) *fx {
	f := fixture(t, "approved")
	f.edit(f.cellDir("cell.json"), func(m map[string]any) {
		m["product"] = map[string]any{"slice_id": "SLICE-001", "revision": 1, "jira": key}
	})
	settings := map[string]any{"merge": map[string]any{"mode": "auto", "method": method}}
	if browseURL != nil {
		settings["tickets"] = map[string]any{"jira": map[string]any{"browse_url": browseURL}}
	}
	data, _ := json.Marshal(settings)
	f.config(string(data))
	return f
}

// recordOnBranch is the change record as committed on the ticket's branch.
func recordOnBranch(f *fx) string {
	f.t.Helper()
	data, err := os.ReadFile(f.work("docs", "changes", id+".md"))
	if err != nil {
		f.t.Fatal(err)
	}
	return string(data)
}

// ghCommands is each gh call's first two words, leaving out the lines of a multi-line --body.
func ghCommands(dir string) []string {
	var out []string
	for _, line := range ghCalls(dir) {
		words := strings.Fields(line)
		if len(words) >= 2 && slices.Contains([]string{"pr", "api", "issue", "repo", "auth"}, words[0]) {
			out = append(out, words[0]+" "+words[1])
		}
	}
	return out
}

func TestALocalMergePutsTheJiraKeyInTheMergeCommitAndTheRecord(t *testing.T) {
	t.Parallel()
	f := withJira(t, "TEAM-42", nil, "local")
	done := f.result("run", id)
	if done.Status != "MERGED" || done.Jira == nil || *done.Jira != "TEAM-42" {
		t.Fatalf("%+v", done)
	}
	if got := f.mainLog()[0]; got != "TEAM-42 Merge LOCAL-001: Invite a teammate by email" {
		t.Fatalf("merge commit %q", got)
	}
	if !strings.Contains(recordOnBranch(f), "\n- Jira: TEAM-42\n") {
		t.Fatal(recordOnBranch(f))
	}
}

func TestThePullRequestTitleStartsWithTheJiraKeyAndTheBodyLinksIt(t *testing.T) {
	f := withJira(t, "TEAM-42", "https://example.atlassian.net/browse/", "pr")
	f.origin()
	gh := f.gh()
	f.result("run", id)
	calls := strings.Join(ghCalls(gh), "\n")
	for _, want := range []string{"--title TEAM-42 LOCAL-001: Invite a teammate by email ", "**Jira:** [TEAM-42](https://example.atlassian.net/browse/TEAM-42)"} {
		if !strings.Contains(calls, want) {
			t.Errorf("gh was not given %q:\n%s", want, calls)
		}
	}
	if !strings.Contains(recordOnBranch(f), "\n- Jira: [TEAM-42](https://example.atlassian.net/browse/TEAM-42)\n") {
		t.Error(recordOnBranch(f))
	}
	// The key adds no call: no Jira, no other gh command than a pull request without one makes.
	plain := fixture(t, "approved")
	plain.config(`{"merge": {"mode": "auto", "method": "pr"}}`)
	plain.origin()
	plainGh := plain.gh()
	plain.result("run", id)
	if got, want := ghCommands(gh), ghCommands(plainGh); !slices.Equal(got, want) || !slices.Contains(got, "pr create") {
		t.Fatalf("calls with a key %v, without %v", got, want)
	}
	for _, line := range ghCalls(plainGh) {
		if strings.Contains(line, "Jira") {
			t.Errorf("no key, no Jira: %q", line)
		}
	}
	if strings.Contains(recordOnBranch(plain), "Jira") {
		t.Error("no key, no Jira in the record")
	}
}

func TestAnUncheckedJiraKeyInTheTicketReachesNothing(t *testing.T) {
	t.Parallel()
	f := withJira(t, "TEAM-42 [x](https://evil.example/)", nil, "local")
	done := f.result("run", id)
	if done.Status != "MERGED" || done.Jira != nil {
		t.Fatalf("%+v", done)
	}
	if got := f.mainLog()[0]; got != "Merge LOCAL-001: Invite a teammate by email" {
		t.Fatalf("merge commit %q", got)
	}
	if strings.Contains(recordOnBranch(f), "evil") {
		t.Fatal("the unchecked key reached the record")
	}
}

func TestABrowseURLThatIsNotPlainHTTPSRefusesTheMerge(t *testing.T) {
	t.Parallel()
	f := withJira(t, "TEAM-42", nil, "local")
	// 0.38.1 refused a browse_url that is not text (7) too; internal/config reads a setting of the wrong type as its
	// default with a note, so that case merges without a link here.
	for _, url := range []any{"http://example.atlassian.net/browse/", "https://user:pw@example.atlassian.net/browse/", "https://example.atlassian.net/browse",
		"https://example.atlassian.net/browse/?q=1/", "javascript:alert(1)//", "https://" + strings.Repeat("a", 300) + ".net/"} {
		data, _ := json.Marshal(map[string]any{"merge": map[string]any{"mode": "auto"}, "tickets": map[string]any{"jira": map[string]any{"browse_url": url}}})
		f.config(string(data))
		if msg := f.refused("merge-refused", "run", id); !strings.Contains(msg, "tickets.jira.browse_url") {
			t.Errorf("%v: %s", url, msg)
		}
		if f.cell()["stage"] != "approved" {
			t.Fatalf("%v: stage %v", url, f.cell()["stage"])
		}
	}
}
