package adr

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"mach/internal/config"
)

// shared is a bare repository and two engineers' clones of it, as 0.38.1's tests/test_team_ids.py SharedRepository makes them.
type shared struct {
	t        *testing.T
	origin   string
	one, two string
}

func sharedRepository(t *testing.T) *shared {
	t.Helper()
	root := t.TempDir()
	s := &shared{t: t, origin: filepath.Join(root, "origin.git")}
	s.git(root, nil, "init", "-q", "--bare", "-b", "main", s.origin)
	s.one, s.two = s.clone(root, "one"), ""
	s.write(s.one, "README.md", "# App\n")
	s.git(s.one, nil, "add", "-A")
	s.git(s.one, nil, "commit", "-q", "-m", "start")
	s.git(s.one, nil, "push", "-q", "origin", "HEAD:main")
	s.two = s.clone(root, "two")
	return s
}

func (s *shared) git(dir string, env []string, args ...string) string {
	s.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		s.t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return string(out)
}

func (s *shared) clone(root, name string) string {
	folder := filepath.Join(root, name)
	s.git(root, nil, "clone", "-q", s.origin, folder)
	for _, kv := range [][2]string{{"user.name", name}, {"user.email", name + "@example.com"}, {"commit.gpgsign", "false"}} {
		s.git(folder, nil, "config", kv[0], kv[1])
	}
	return folder
}

func (s *shared) write(dir, name, text string) {
	s.t.Helper()
	path := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		s.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		s.t.Fatal(err)
	}
}

// commitAndPush commits everything, merges what another engineer pushed first, and pushes; at is the commit's time.
func (s *shared) commitAndPush(dir, message, at string) {
	s.t.Helper()
	var env []string
	if at != "" {
		env = []string{"GIT_COMMITTER_DATE=" + at, "GIT_AUTHOR_DATE=" + at}
	}
	s.git(dir, nil, "add", "-A")
	s.git(dir, env, "commit", "-q", "-m", message)
	s.git(dir, nil, "pull", "-q", "--no-rebase", "--no-edit", "origin", "main")
	s.git(dir, nil, "push", "-q", "origin", "HEAD:main")
}

func (s *shared) next(dir string) int {
	s.t.Helper()
	n, err := NextNumber(context.Background(), dir, config.Default().ADR)
	if err != nil {
		s.t.Fatal(err)
	}
	return n
}

// The next ADR number counts an ADR merged on the shared main once this clone has fetched it, before it pulls, and one
// proposed on another engineer's branch pushed for a pull request, also where only the pull request's ref was fetched.
// From 0.38.1's tests/test_team_ids.py AdrNumberTest.
func TestTheNextADRNumberCountsTheSharedRepositoryAsLastFetched(t *testing.T) {
	t.Parallel()
	s := sharedRepository(t)
	s.write(s.one, "docs/adr/0001-use-postgresql.md", adrText("Use PostgreSQL", "accepted", nil, ""))
	s.commitAndPush(s.one, "one's ADR", "")
	if n := s.next(s.two); n != 1 {
		t.Fatalf("not fetched yet: %d", n)
	}
	s.git(s.two, nil, "fetch", "-q", "origin")
	if n := s.next(s.two); n != 2 {
		t.Fatalf("fetched: %d", n)
	}

	s.write(s.one, "docs/adr/0002-add-a-cache.md", adrText("Add a cache", "proposed", nil, ""))
	s.git(s.one, nil, "checkout", "-q", "-b", "adr-cache")
	s.git(s.one, nil, "add", "-A")
	s.git(s.one, nil, "commit", "-q", "-m", "propose")
	s.git(s.one, nil, "push", "-q", "origin", "adr-cache")
	s.git(s.two, nil, "fetch", "-q", "origin")
	if n := s.next(s.two); n != 3 {
		t.Fatalf("a pushed branch: %d", n)
	}
	s.git(s.two, nil, "update-ref", "refs/pull/7/head", "refs/remotes/origin/adr-cache") // a pull request's ref, where it was fetched
	s.git(s.two, nil, "update-ref", "-d", "refs/remotes/origin/adr-cache")
	if n := s.next(s.two); n != 3 {
		t.Fatalf("a pull request's ref: %d", n)
	}
}

// Two engineers who pick a number neither having fetched the other's take one number. Once both are on the shared main,
// neither binds; the problem names both files, which one came later, and the command that renumbers it. The renumber
// writes (never commits) the new file, its own mentions and the overview's row and link, and leaves a bare ADR-0001
// that could be either for a person; then both bind again. From 0.38.1's tests/test_team_ids.py AdrNumberTest.
func TestTwoEngineersTakeOneADRNumberAndTheProblemSaysHowToRenumber(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	c := config.Default().ADR
	s := sharedRepository(t)
	first, second := s.next(s.one), s.next(s.two)
	if first != 1 || second != 1 {
		t.Fatalf("%d and %d", first, second)
	}
	s.write(s.one, "docs/adr/0001-use-sqlite.md", adrText("Use SQLite", "accepted", nil, ""))
	s.commitAndPush(s.one, "one's ADR", "2026-11-20T10:00:00")
	alone, err := MainListing(ctx, s.one, c, "")
	if err != nil || len(alone.ADRs) != 1 || !alone.ADRs[0].Binding {
		t.Fatalf("one ADR: %+v %v", alone, err)
	}
	later := "docs/adr/0001-add-a-cache.md"
	s.write(s.two, later, adrText("Add a cache", "accepted", nil, "\n\nSee ADR-0001 for the store."))
	s.write(s.two, "docs/architecture/overview.md", "| storage | ADR-0001 | Use SQLite | accepted | - |\n| cache | ADR-0001 | Add a cache | accepted | - |\n"+
		"Read [the cache](../adr/0001-add-a-cache.md).\n")
	s.commitAndPush(s.two, "two's ADR", "2026-11-20T11:00:00")

	both, err := MainListing(ctx, s.two, c, "")
	if err != nil || len(both.ADRs) != 2 || both.ADRs[0].Binding || both.ADRs[1].Binding {
		t.Fatalf("two with one number: %+v %v", both, err)
	}
	command := RenumberCommand(later) + ", then commit the change by pull request"
	var problems []string
	for _, r := range both.ADRs {
		problems = append(problems, r.Problems...)
	}
	problems = append(problems, both.Problems...)
	if !hasProblem(problems, "another file has the same number: "+later) || !hasProblem(problems, "Neither binds until the later one is renumbered: "+command) ||
		hasProblem(problems, RenumberCommand("docs/adr/0001-use-sqlite.md")) {
		t.Fatalf("problems: %v", problems)
	}

	head := s.git(s.two, nil, "rev-parse", "HEAD")
	done, err := Renumber(ctx, s.two, c, later)
	if err != nil {
		t.Fatal(err)
	}
	if done.From.ID != "ADR-0001" || done.To != (Named{"ADR-0002", "docs/adr/0002-add-a-cache.md"}) || !slices.Equal(done.CheckByHand, []string{"docs/architecture/overview.md"}) {
		t.Fatalf("renumbered: %+v", done)
	}
	if _, err := os.Stat(filepath.Join(s.two, later)); err == nil {
		t.Fatal("the old file is still there")
	}
	overview, _ := os.ReadFile(filepath.Join(s.two, "docs/architecture/overview.md"))
	for _, want := range []string{"| cache | ADR-0002 | Add a cache |", "| storage | ADR-0001 | Use SQLite |", "(../adr/0002-add-a-cache.md)"} {
		if !strings.Contains(string(overview), want) {
			t.Errorf("%q not in the overview:\n%s", want, overview)
		}
	}
	if own, _ := os.ReadFile(filepath.Join(s.two, "docs/adr/0002-add-a-cache.md")); !strings.Contains(string(own), "See ADR-0002 for the store.") {
		t.Errorf("its own mentions: %s", own)
	}
	if s.git(s.two, nil, "rev-parse", "HEAD") != head || strings.TrimSpace(s.git(s.two, nil, "status", "--porcelain")) == "" {
		t.Fatal("the renumber committed, or wrote nothing")
	}
	s.commitAndPush(s.two, "renumber", "")
	fixed, err := MainListing(ctx, s.two, c, "")
	if err != nil || len(fixed.ADRs) != 2 || !fixed.ADRs[0].Binding || !fixed.ADRs[1].Binding || fixed.ADRs[1].IDText() != "ADR-0002" {
		t.Fatalf("after the renumber: %+v %v", fixed, err)
	}
}

// A number nobody else has: every bare mention of it is changed, and nothing is left for a person. From
// 0.38.1's tests/test_team_ids.py AdrNumberTest.
func TestRenumberingANumberNobodySharesChangesEveryReference(t *testing.T) {
	t.Parallel()
	s := sharedRepository(t)
	s.write(s.one, "docs/adr/0001-use-sqlite.md", adrText("Use SQLite", "accepted", nil, ""))
	s.write(s.one, "docs/adr/0002-add-a-cache.md", adrText("Add a cache", "accepted", nil, "\n\nBuilt on ADR-0001."))
	done, err := Renumber(context.Background(), s.one, config.Default().ADR, "0001-use-sqlite.md")
	if err != nil {
		t.Fatal(err)
	}
	if done.To.File != "docs/adr/0003-use-sqlite.md" || len(done.CheckByHand) != 0 {
		t.Fatalf("%+v", done)
	}
	if text, _ := os.ReadFile(filepath.Join(s.one, "docs/adr/0002-add-a-cache.md")); !strings.Contains(string(text), "Built on ADR-0003.") {
		t.Fatalf("the reference: %s", text)
	}
}
