package studiotest

import (
	"context"
	"strings"
	"testing"

	"mach/internal/studio/product"
	"mach/internal/studio/shape/tracker"
	"mach/internal/testkit"
)

// TestMemory: a memory lands where 0.38.1 keeps it, its shipped specs are committed, the memory itself is kept out of
// `git status`, and the project's origin is the memory's repository.
func TestMemory(t *testing.T) {
	t.Parallel()
	p := testkit.New(t)
	Memory(p, "shipped")
	m, err := product.Open(p.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if project, err := m.ReadProject(); err != nil || project.ProjectID != "team-space" {
		t.Fatalf("the project: %+v %v", project, err)
	}
	if len(m.Slices()) == 0 || len(m.Epics()) == 0 {
		t.Fatal("the memory's slices and epics are not there")
	}
	if !p.Exists("specs/slices/SLICE-001-invite.md") || !strings.Contains(p.Git("log", "--format=%s"), "shipped specs") {
		t.Fatal("the shipped specs are not committed")
	}
	if status := p.Git("status", "--porcelain"); status != "" {
		t.Fatalf("the memory shows in git status:\n%s", status)
	}
	if origin := p.Git("remote", "get-url", "origin"); strings.TrimSpace(origin) != Remote {
		t.Fatalf("origin: %q", origin)
	}
}

// TestGitHub: the stand-in's issues, labels, sub-issues and account, in both stand-ins' shapes.
func TestGitHub(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := GitHub(t, "full")
	if login, failure := f.SignedIn(ctx); failure != nil || login != "ada-pm" {
		t.Fatalf("signed in: %q %v", login, failure)
	}
	epics, _, failure := f.List(ctx, "acme/team-space", "mach:epic", 100)
	if failure != nil || len(epics) == 0 {
		t.Fatalf("epics: %v %v", epics, failure)
	}
	kids, failure := f.SubIssues(ctx, "acme/team-space", epics[len(epics)-1].Number)
	if failure != nil || len(kids) == 0 {
		t.Fatalf("the first epic's slices: %v %v", kids, failure)
	}
	if labels, _ := f.Labels(ctx, "acme/team-space"); !strings.Contains(strings.Join(labels, " "), "mach:slice") {
		t.Fatalf("labels: %v", labels)
	}
	if _, failure := GitHub(t, "folder").SignedIn(ctx); failure == nil {
		t.Fatal("the folder memory's GitHub was signed out")
	}
	requests := GitHub(t, "request")
	if login, _ := requests.SignedIn(ctx); login != "ada-pm" {
		t.Fatalf("the requests stand-in's account: %q", login)
	}
	events, _ := requests.LabelEvents(ctx, "acme/team-space", 42)
	var labelled []tracker.LabelEvent
	for _, e := range events {
		if e.Event == "labeled" {
			labelled = append(labelled, e)
		}
	}
	if len(labelled) != 1 || labelled[0].Label != "mach:request" || labelled[0].Login != "erin-eng" || labelled[0].ID == nil {
		t.Fatalf("request 42's label events: %+v", labelled)
	}
}

// TestNames: every memory has the studio tree and a GitHub.
func TestNames(t *testing.T) {
	t.Parallel()
	names := Names()
	if len(names) < 20 {
		t.Fatalf("memories: %v", names)
	}
	for _, name := range names {
		p := testkit.New(t)
		Memory(p, name)
		if !p.Exists(".factory/studio") {
			t.Errorf("%s: no .factory/studio", name)
		}
		_ = GitHub(t, name)
	}
}
