package studio

import (
	"context"
	"encoding/json/v2"
	"slices"
	"strings"
	"testing"

	"mach/internal/cli"
	"mach/internal/issues/rules"
	"mach/internal/studio/brief"
	"mach/internal/studio/shape/tracker"
	"mach/internal/testkit"
)

// A Jira key on a slice or an epic, carried from Product Studio to what it hands over: the slice's issue (its marker,
// one visible line, the approval) and the ready folder. Linking reaches neither GitHub nor Jira. (tests/test_jira.py
// StudioTest, TakeTest)

// noGitHub is a GitHub any call to which fails the test: what runs on it reaches no GitHub.
type noGitHub struct {
	tracker.GitHub
	t *testing.T
}

func (n noGitHub) Installed() bool {
	n.t.Error("GitHub was asked whether gh is installed")
	return false
}

func (n noGitHub) SignedIn(context.Context) (string, *tracker.Failure) {
	n.t.Error("GitHub was asked who is signed in")
	return "", &tracker.Failure{Kind: "auth"}
}

func (n noGitHub) Repository(context.Context) (string, *tracker.Failure) {
	n.t.Error("GitHub was asked for the repository")
	return "", &tracker.Failure{Kind: "auth"}
}

// on puts the project's command tree on gh.
func on(p *testkit.Project, gh tracker.GitHub) {
	p.Root = &cli.Command{Name: "mach", Sub: Commands(Needs{GitHub: gh})}
}

func issueBody(t *testing.T, gh *tracker.Fake, number any) (string, []string) {
	t.Helper()
	n, isNumber := number.(float64)
	if !isNumber {
		t.Fatalf("no issue number: %v", number)
	}
	issue := gh.Issue(int(n))
	var comments []string
	for _, c := range issue.Comments {
		comments = append(comments, c.Body)
	}
	return issue.Body, comments
}

// TestJiraSliceLinkChecksTheFormAndCallsNothing: slice link takes only a key in Jira's form, keeps it as the slice's
// tracking, and reaches neither GitHub nor Jira; --no-jira takes it off. (StudioTest)
func TestJiraSliceLinkChecksTheFormAndCallsNothing(t *testing.T) {
	t.Parallel()
	gh := tracker.NewFake("acme/app", "ada-pm")
	p := studioWith(t, gh)
	started(t, p)
	on(p, noGitHub{t: t})
	if msg, _ := p.Mach("studio", "slice", "link", "SLICE-001", "--jira", "team-42").Refused(brief.CodeJiraKey); !strings.Contains(msg, "not a Jira issue key") {
		t.Fatalf("refused: %s", msg)
	}
	linked := ok(t, p, "slice", "link", "SLICE-001", "--jira", "TEAM-42")
	if at(linked, "slice", "tracking", "jira") != "TEAM-42" || linked["jira"] != "TEAM-42" || linked["factory_authorized"] != false {
		t.Fatalf("linked: %v", linked)
	}
	if w := workOrder(t, p, "SLICE-001"); w.Tracking == nil || w.Tracking.Jira != "TEAM-42" {
		t.Fatalf("the work order: %+v", w.Tracking)
	}
	if v := ok(t, p, "validate"); v["valid"] != true {
		t.Fatalf("validate: %v", v)
	}
	unlinked := ok(t, p, "slice", "link", "SLICE-001", "--no-jira")
	if at(unlinked, "slice", "tracking") != nil {
		t.Fatalf("unlinked: %v", unlinked)
	}
	if len(gh.Writes) != 0 {
		t.Fatalf("GitHub was written: %v", gh.Writes)
	}
}

// TestJiraTheIssueAndApprovalCarryTheSlicesKeyElseTheEpics: a slice with no key of its own is handed over with its
// epic's; a changed key needs the slice reopened and marked ready again, a new revision on the same issue; a slice with
// no key at all is handed over as before; epic link names the slices already ready with the old key. (StudioTest)
func TestJiraTheIssueAndApprovalCarryTheSlicesKeyElseTheEpics(t *testing.T) {
	t.Parallel()
	gh := tracker.NewFake("acme/app", "ada-pm")
	p := studioWith(t, gh)
	p.Git("remote", "add", "origin", "https://github.com/acme/app.git")
	ok(t, p, "project", "init", "--name", "Team Space", "--vision", "Teams work in one place.", "--outcome", "Admins add colleagues themselves.")
	ok(t, p, "epic", "add", "--title", "Members", "--criterion", "An admin can add and remove members.")
	ok(t, p, "epic", "link", "EPIC-001", "--jira", "TEAM-1")
	ok(t, p, "slice", "new", "--epic", "EPIC-001", "--title", "Invite a teammate")
	written(t, p, "SLICE-001", "Invite a teammate")
	ready := ok(t, p, "slice", "ready", "SLICE-001")
	body, comments := issueBody(t, gh, ready["issue"])
	if !strings.Contains(body, "\nJira: TEAM-1\n## Why\n") || *rules.ParseSliceBody(body).Jira != "TEAM-1" {
		t.Fatalf("the issue carries the epic's key:\n%s", body)
	}
	if got := rules.Approvals(comments[len(comments)-1]); len(got) != 1 || got[0].Jira != "TEAM-1" {
		t.Fatalf("the approval carries it: %v", comments)
	}

	if msg, next := p.Mach("studio", "slice", "link", "SLICE-001", "--jira", "TEAM-2").Refused(brief.CodeReopenSlice); !strings.Contains(msg+next, "reopen") {
		t.Fatalf("a slice marked ready is reopened first: %s %s", msg, next)
	}
	ok(t, p, "slice", "reopen", "SLICE-001")
	ok(t, p, "slice", "link", "SLICE-001", "--jira", "TEAM-2")
	again := ok(t, p, "slice", "ready", "SLICE-001")
	if again["issue"] != ready["issue"] || again["revision"] != 2.0 {
		t.Fatalf("a new revision on the same issue: %v", again)
	}
	body, comments = issueBody(t, gh, again["issue"])
	if *rules.ParseSliceBody(body).Jira != "TEAM-2" {
		t.Fatalf("the new key: %s", body)
	}
	var keys []string
	for _, a := range rules.Approvals(comments...) {
		keys = append(keys, a.Jira)
	}
	if !slices.Equal(keys, []string{"TEAM-1", "TEAM-2"}) {
		t.Fatalf("each approval approves its own key: %v", keys)
	}

	// A slice with a key of its own does not take its epic's.
	if linked := ok(t, p, "epic", "link", "EPIC-001", "--jira", "TEAM-3"); len(stringsOf(linked["already_ready"])) != 0 {
		t.Fatalf("epic link: %v", linked)
	}

	// Without a key anywhere the issue and the approval are as before.
	plain := tracker.NewFake("acme/app", "ada-pm")
	q := studioWith(t, plain)
	q.Git("remote", "add", "origin", "https://github.com/acme/app.git")
	started(t, q)
	body, comments = issueBody(t, plain, ok(t, q, "slice", "ready", "SLICE-001")["issue"])
	if strings.Contains(body, "Jira") || strings.Contains(comments[len(comments)-1], "jira") {
		t.Fatalf("a slice with no key:\n%s\n%s", body, comments[len(comments)-1])
	}
	// Linking its epic then names the slices already marked ready without the key.
	linked := ok(t, q, "epic", "link", "EPIC-001", "--jira", "TEAM-1")
	if at(linked, "epic", "tracking", "jira") != "TEAM-1" || !slices.Equal(stringsOf(linked["already_ready"]), []string{"SLICE-001"}) ||
		!strings.Contains(linked["note"].(string), "reopen and mark each ready again") {
		t.Fatalf("epic link: %v", linked)
	}
}

func stringsOf(v any) []string {
	list, _ := v.([]any)
	out := []string{}
	for _, x := range list {
		s, _ := x.(string)
		out = append(out, s)
	}
	return out
}

// TestJiraTheReadyFolderCarriesTheKey: without GitHub the ready folder's slice.json carries the key; marked ready again
// without one, it carries none. (StudioTest)
func TestJiraTheReadyFolderCarriesTheKey(t *testing.T) {
	t.Parallel()
	p := studioWith(t, nil)
	started(t, p)
	ok(t, p, "slice", "link", "SLICE-001", "--jira", "TEAM-42")
	if ready := ok(t, p, "slice", "ready", "SLICE-001"); ready["saved_to"] != "folder" {
		t.Fatalf("ready: %v", ready)
	}
	type record struct {
		Jira     *string `json:"jira"`
		Revision int     `json:"revision"`
	}
	read := func() record {
		var r record
		if err := json.Unmarshal([]byte(p.Read(".factory/studio/draft/product/ready/SLICE-001/slice.json")), &r); err != nil {
			t.Fatal(err)
		}
		return r
	}
	if r := read(); r.Jira == nil || *r.Jira != "TEAM-42" || r.Revision != 1 {
		t.Fatalf("the folder: %+v", r)
	}
	ok(t, p, "slice", "reopen", "SLICE-001")
	ok(t, p, "slice", "link", "SLICE-001", "--no-jira")
	ok(t, p, "slice", "ready", "SLICE-001")
	if r := read(); r.Jira != nil || r.Revision != 2 {
		t.Fatalf("marked ready again without a key: %+v", r)
	}
	if strings.Contains(p.Read(".factory/studio/draft/product/ready/SLICE-001/slice.json"), "jira") {
		t.Fatal("a slice with no key writes no jira field")
	}
}

// TestJiraAnotherProductManagersSliceKeepsItsKey: a project started in a repository whose GitHub holds it brings its
// slices in with their keys. (TakeTest)
func TestJiraAnotherProductManagersSliceKeepsItsKey(t *testing.T) {
	t.Parallel()
	gh := tracker.NewFake("acme/app", "ada-pm")
	ada := studioWith(t, gh)
	ada.Git("remote", "add", "origin", "https://github.com/acme/app.git")
	started(t, ada)
	ok(t, ada, "slice", "link", "SLICE-001", "--jira", "TEAM-42")
	number := ok(t, ada, "slice", "ready", "SLICE-001")["issue"]

	gh.Login = "ben-pm"
	ben := studioWith(t, gh)
	ben.Git("remote", "add", "origin", "https://github.com/acme/app.git")
	joined := ben.Mach("studio", "project", "init", "--name", "Team Space", "--vision", "Teams work in one place.", "--outcome", "Admins add colleagues themselves.")
	if msg, _, refused := refusedWith(joined, NotJoined); refused {
		t.Skipf("taking the project in from GitHub is not joined: %s", msg)
	}
	var made obj
	joined.OK().Into(&made)
	rows, _ := at(made, "taken", "slices").([]any)
	if len(rows) != 1 || at(rows[0], "slice_id") != "SLICE-001" || at(rows[0], "issue") != number {
		t.Fatalf("the slice comes in: %v", made["taken"])
	}
	if w := workOrder(t, ben, "SLICE-001"); w.Tracking == nil || w.Tracking.Jira != "TEAM-42" {
		t.Fatalf("with its key: %+v", w.Tracking)
	}
}
