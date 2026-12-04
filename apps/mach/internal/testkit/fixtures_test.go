package testkit

import (
	"context"
	"encoding/json/jsontext"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"mach/internal/gitx"
	"mach/internal/store"
)

var commitLike = regexp.MustCompile(`\b[0-9a-f]{40}\b`)

// Every fixture loads; every record in it reads; every commit ID a record names is in the rebuilt repository; each
// working copy is on the commit and branch 0.38.1 left it on, with its tracked files as committed; and no placeholder
// is left behind.
func TestEveryFixtureLoads(t *testing.T) {
	t.Parallel()
	names := Fixtures()
	if len(names) < 10 {
		t.Fatalf("only %d fixtures: %v", len(names), names)
	}
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			p := Fixture(t, name)
			ctx := context.Background()
			if !p.Exists(".factory") {
				t.Fatal("no .factory folder")
			}
			objects := map[string]bool{}
			for _, line := range strings.Split(p.Git("cat-file", "--batch-all-objects", "--batch-check=%(objectname)"), "\n") {
				objects[line] = true
			}
			if commits := FixtureCommits(t, p); len(commits) == 0 {
				t.Fatal("the repository has no commits")
			}
			records, logs := 0, 0
			err := filepath.WalkDir(p.Dir, func(path string, d fs.DirEntry, err error) error {
				if err != nil {
					return err
				}
				if d.Name() == ".git" {
					if d.IsDir() {
						return filepath.SkipDir
					}
					return nil
				}
				if d.IsDir() {
					return nil
				}
				rel, _ := filepath.Rel(p.Dir, path)
				data, err := os.ReadFile(path)
				if err != nil {
					return err
				}
				if strings.Contains(string(data), "@@PROJECT@@") || strings.Contains(string(data), "@@SCRATCH@@") {
					t.Errorf("%s: a placeholder was left", rel)
				}
				switch {
				case strings.HasSuffix(path, ".jsonl"):
					events, torn, err := store.Events[jsontext.Value](path)
					if err != nil || torn != 0 || len(events) == 0 {
						t.Errorf("%s: %d events, %d torn lines, %v", rel, len(events), torn, err)
					}
					logs++
				case strings.HasSuffix(path, ".json"):
					var v jsontext.Value
					if err := store.Read(path, &v); err != nil {
						t.Error(err)
					}
					records++
				default:
					return nil
				}
				for _, id := range commitLike.FindAllString(string(data), -1) {
					if !objects[id] {
						t.Errorf("%s names %s, which the rebuilt repository does not hold", rel, id)
					}
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			if records == 0 {
				t.Error("no JSON records")
			}

			var record fixtureGit
			data, _ := fixtureFiles.ReadFile("fixtures/" + name + "/git.json")
			if err := store.Unmarshal(data, &record); err != nil {
				t.Fatal(err)
			}
			if changed := p.Git("status", "--porcelain", "--untracked-files=no"); changed != "" {
				t.Errorf("the project's own folder has changes to tracked files:\n%s", changed)
			}
			for _, w := range record.Worktrees {
				repo := gitx.At(p.Path(filepath.FromSlash(w.Path)))
				if changed := p.GitIn(repo.Dir, "status", "--porcelain", "--untracked-files=no"); changed != "" {
					t.Errorf("%s has changes to tracked files:\n%s", w.Path, changed)
				}
				if head := repo.Head(ctx); head != w.Head {
					t.Errorf("%s: at %s, not %s", w.Path, head, w.Head)
				}
				if branch := strings.TrimPrefix(w.Branch, "refs/heads/"); branch != "" && repo.Branch(ctx) != branch {
					t.Errorf("%s: on %q, not %q", w.Path, repo.Branch(ctx), branch)
				}
				// The working copy belongs to this project's repository, and the repository knows it here.
				if common := p.GitIn(repo.Dir, "rev-parse", "--path-format=absolute", "--git-common-dir"); common != p.Path(".git") {
					t.Errorf("%s: its repository is %s, not this project's", w.Path, common)
				}
			}
			listed := p.Git("worktree", "list", "--porcelain")
			if strings.Contains(listed, "prunable") || strings.Count(listed, "worktree "+p.Dir) != len(record.Worktrees)+1 {
				t.Errorf("the repository's working copies are not this project's:\n%s", listed)
			}
			for ref, id := range record.Refs {
				if got := p.Git("rev-parse", ref); got != id {
					t.Errorf("%s is %s, not %s", ref, got, id)
				}
			}
			t.Logf("%s: %d records, %d logs, %d working copies", name, records, logs, len(record.Worktrees))
		})
	}
}

func TestFixturesAreSorted(t *testing.T) {
	t.Parallel()
	if names := Fixtures(); !slices.IsSorted(names) || slices.Contains(names, "") {
		t.Fatal(names)
	}
}
