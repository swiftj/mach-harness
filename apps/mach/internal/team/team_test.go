package team

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"mach/internal/config"
	"mach/internal/testkit"
)

// land merges a ticket's branch onto main as the merge station does for merge.method "local".
func land(p *testkit.Project, ticket, message string) {
	p.Git("checkout", "--quiet", "-B", "t-"+ticket)
	p.Write("work-"+ticket+".txt", message+"\n")
	p.Commit("Work on " + ticket)
	p.Git("checkout", "--quiet", "main")
	p.Git("merge", "--quiet", "--no-ff", "-m", message, "t-"+ticket)
}

func local() *config.Config { return config.Default() }

func TestMergedTicketsOnMainHereAndNotOnOriginAreCountedFromMACHsMergeCommits(t *testing.T) {
	t.Parallel()
	p := testkit.New(t)
	p.Git("remote", "add", "origin", "git@github.com:acme/widgets.git")
	p.Git("update-ref", "refs/remotes/origin/main", "HEAD")
	land(p, "13", "Merge 13: Sign-in")
	land(p, "16", "SHOP-4 Merge 16: Basket")
	land(p, "13x", "Merge main into t-13x before landing [13x]") // not a landing
	land(p, "13", "Merge 13 again: Sign-in, a fix after Dana's review")
	land(p, "23", "Merge 23: Checkout")
	p.Write("plain.txt", "x\n")
	p.Commit("A commit of a person's own")

	u, ok := ReadUnpushed(context.Background(), p.Dir, local())
	if !ok || u == nil {
		t.Fatalf("nothing read: %v %v", u, ok)
	}
	if !slices.Equal(u.Tickets, []string{"13", "16", "23"}) || u.Branch != "main" || !u.GitHub {
		t.Fatalf("%+v", u)
	}
	// 5 landings, each a merge and the branch's one commit, and the person's own commit.
	if u.Commits != 11 {
		t.Fatalf("commits: %d", u.Commits)
	}
	if u.Said != "3 merged tickets (13, 16, 23) are on main on this computer and not on GitHub." {
		t.Fatalf("said: %q", u.Said)
	}
	if !strings.Contains(u.Then, `Push main, or open a pull request for it`) || !strings.Contains(u.Then, `merge.method "pr"`) {
		t.Fatalf("then: %q", u.Then)
	}
	if strings.ContainsAny(u.InWords, "—–") || strings.Contains(u.InWords, "cell") {
		t.Fatalf("words: %q", u.InWords)
	}

	// Once pushed (origin's main caught up, as a fetch after a push leaves it), nothing waits.
	p.Git("update-ref", "refs/remotes/origin/main", "HEAD")
	if u, ok := ReadUnpushed(context.Background(), p.Dir, local()); !ok || u != nil {
		t.Fatalf("after the push: %+v %v", u, ok)
	}
}

func TestItSaysNothingWhereItDoesNotApply(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		setup func(p *testkit.Project) *config.Config
	}{
		{"no origin", func(p *testkit.Project) *config.Config { return local() }},
		{"origin never fetched", func(p *testkit.Project) *config.Config {
			p.Git("remote", "add", "origin", "https://gitlab.example/acme/widgets.git")
			return local()
		}},
		{"merge.method pr", func(p *testkit.Project) *config.Config {
			p.Git("remote", "add", "origin", "git@github.com:acme/widgets.git")
			p.Git("update-ref", "refs/remotes/origin/main", "HEAD")
			cfg := local()
			cfg.Merge.Method = "pr"
			return cfg
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			p := testkit.New(t)
			cfg := c.setup(p)
			land(p, "13", "Merge 13: Sign-in")
			if u, ok := ReadUnpushed(context.Background(), p.Dir, cfg); ok || u != nil {
				t.Fatalf("%+v %v", u, ok)
			}
		})
	}
}

func TestOneTicketElsewhereThanGitHubOnTheBranchMergeIntoNames(t *testing.T) {
	t.Parallel()
	p := testkit.New(t)
	p.Git("remote", "add", "origin", "https://gitlab.example/acme/widgets.git")
	p.Git("branch", "develop")
	p.Git("update-ref", "refs/remotes/origin/develop", "HEAD")
	p.Git("checkout", "--quiet", "develop")
	p.Git("checkout", "--quiet", "-b", "t-7")
	p.Write("seven.txt", "7\n")
	p.Commit("Seven")
	p.Git("checkout", "--quiet", "develop")
	p.Git("merge", "--quiet", "--no-ff", "-m", "Merge 7: Seven", "t-7")
	cfg := local()
	cfg.Merge.Into = "develop"
	u, ok := ReadUnpushed(context.Background(), p.Dir, cfg)
	if !ok || u == nil || u.Said != "1 merged ticket (7) is on develop on this computer and not on origin." || !strings.HasPrefix(u.Then, "Push develop,") {
		t.Fatalf("%+v %v", u, ok)
	}
}

func TestManyTicketsAreNamedUpToTen(t *testing.T) {
	u := &Unpushed{Branch: "main", GitHub: true}
	for i := range 12 {
		u.Tickets = append(u.Tickets, string(rune('a'+i)))
	}
	said, _ := u.words()
	if !strings.HasPrefix(said, "12 merged tickets (a, b, c, d, e, f, g, h, i, j and 2 more) are on main") {
		t.Fatal(said)
	}
}

// gh is a stand-in GitHub CLI in a folder of its own, for a test that may run beside others.
func gh(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "gh")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestPushersAsksGitHubOnceAndAFailureIsAnError(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	log := filepath.Join(dir, "asked")
	n, err := Pushers(context.Background(), gh(t, `echo "$@" > `+log+`; echo 3`), dir, os.Environ(), "acme/widgets")
	if err != nil || n != 3 {
		t.Fatalf("%d %v", n, err)
	}
	asked, _ := os.ReadFile(log)
	if !strings.Contains(string(asked), "api repos/acme/widgets/collaborators?per_page=100 --jq") {
		t.Fatalf("asked: %s", asked)
	}
	for _, body := range []string{"echo 'error connecting to api.github.com' >&2; exit 1", "echo 'not a number'", "exit 4"} {
		if _, err := Pushers(context.Background(), gh(t, body), dir, os.Environ(), "acme/widgets"); err == nil {
			t.Errorf("%s: no error", body)
		}
	}
	if _, err := Pushers(context.Background(), "", dir, os.Environ(), "acme/widgets"); err == nil {
		t.Error("no gh: no error")
	}
}
