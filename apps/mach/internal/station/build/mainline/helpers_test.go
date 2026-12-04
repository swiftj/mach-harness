package mainline

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mach/internal/gitx"
	"mach/internal/refusal"
	"mach/internal/station/build/core"
	"mach/internal/store"
	"mach/internal/testkit"
	"mach/internal/work"
)

const ticket = "LOCAL-001"

// fixture is a 0.38.1 fixture project and the ticket's working copy in it.
type fixture struct {
	*testkit.Project
	work string
}

func newFixture(t *testing.T, name string) *fixture {
	t.Helper()
	p := testkit.Fixture(t, name)
	return &fixture{Project: p, work: p.Path(".factory", "worktrees", ticket, "repo")}
}

func (f *fixture) open() *core.Build {
	f.T.Helper()
	b, err := core.OpenIn(context.Background(), f.Dir, ticket, core.Options{Now: f.Now})
	if err != nil {
		f.T.Fatal(err)
	}
	return b
}

// onMain commits files on the project's own main branch (the person's main moving on) and returns the commit.
func (f *fixture) onMain(message string, files map[string]string) string {
	f.T.Helper()
	for name, text := range files {
		f.Write(name, text)
	}
	return f.Commit(message)
}

// onBranch commits files on the ticket's branch, in its working copy.
func (f *fixture) onBranch(message string, files map[string]string) string {
	f.T.Helper()
	f.put(files)
	f.GitIn(f.work, "add", "-A")
	f.GitIn(f.work, "commit", "-q", "-m", message)
	return f.head()
}

// put writes files in the ticket's working copy.
func (f *fixture) put(files map[string]string) {
	f.T.Helper()
	for name, text := range files {
		if err := store.WriteFile(filepath.Join(f.work, filepath.FromSlash(name)), []byte(text), 0o644); err != nil {
			f.T.Fatal(err)
		}
	}
}

func (f *fixture) read(name string) string {
	f.T.Helper()
	data, err := os.ReadFile(filepath.Join(f.work, filepath.FromSlash(name)))
	if err != nil {
		f.T.Fatal(err)
	}
	return string(data)
}

func (f *fixture) exists(name string) bool {
	_, err := os.Stat(filepath.Join(f.work, filepath.FromSlash(name)))
	return err == nil
}

// try runs Git in the working copy, whatever it ends with.
func (f *fixture) try(args ...string) {
	gitx.At(f.work).Run(context.Background(), args...)
}

func (f *fixture) head() string { return f.GitIn(f.work, "rev-parse", "HEAD") }

func (f *fixture) status() string { return f.GitIn(f.work, "status", "--porcelain") }

func (f *fixture) merging() bool {
	_, err := os.Stat(filepath.Join(f.gitDir(), "MERGE_HEAD"))
	return err == nil
}

func (f *fixture) gitDir() string {
	dir := f.GitIn(f.work, "rev-parse", "--absolute-git-dir")
	return dir
}

// lastSubject is the subject of the working copy's last commit.
func (f *fixture) lastSubject() string { return f.GitIn(f.work, "log", "-1", "--format=%s") }

// cell is cell.json as on disk.
func (f *fixture) cell() *work.Cell {
	f.T.Helper()
	b := f.open()
	return b.Info
}

// config writes .factory/config.json's build section.
func (f *fixture) config(build string) {
	f.Write(".factory/config.json", `{"build": `+build+`}`)
}

// withRemote gives the project's main an upstream, origin/main, on a bare repository beside it, and a second clone,
// other, standing for GitHub where other tickets merge.
func (f *fixture) withRemote() (remote, other string) {
	f.T.Helper()
	root := filepath.Dir(f.Dir)
	remote, other = filepath.Join(root, "remote.git"), filepath.Join(root, "other")
	f.GitIn(root, "init", "-q", "--bare", "-b", "main", remote)
	f.Git("remote", "add", "origin", remote)
	f.Git("push", "-q", "-u", "origin", "main")
	f.GitIn(root, "clone", "-q", remote, other)
	return remote, other
}

// landOnRemote commits files on origin's main from the other clone (a pull request merged there); the project's own
// folder is not told.
func (f *fixture) landOnRemote(other string, files map[string]string) string {
	f.T.Helper()
	f.GitIn(other, "pull", "-q", "origin", "main")
	for name, text := range files {
		if err := store.WriteFile(filepath.Join(other, name), []byte(text), 0o644); err != nil {
			f.T.Fatal(err)
		}
	}
	f.GitIn(other, "add", "-A")
	f.GitIn(other, "commit", "-q", "-m", "ticket 13 merged on GitHub")
	f.GitIn(other, "push", "-q", "origin", "HEAD:main")
	return f.GitIn(other, "rev-parse", "HEAD")
}

// backdateFetch moves build.json's last fetch of main's upstream back by minutes, in b and on disk.
func backdateFetch(t *testing.T, b *core.Build, minutes int) {
	t.Helper()
	if b.Record.MainFetch == nil {
		b.Record.MainFetch = &core.MainFetch{}
	}
	b.Record.MainFetch.At = store.Stamp(b.Now().Add(-1 * time.Duration(minutes) * time.Minute))
	if err := b.Save(); err != nil {
		t.Fatal(err)
	}
}

func refused(t *testing.T, err error, code string) string {
	t.Helper()
	r, ok := refusal.As(err)
	if !ok || r.Code != code {
		t.Fatalf("want a refusal under %s, got %v", code, err)
	}
	return r.Error()
}

func contains(t *testing.T, text, want string) {
	t.Helper()
	if !strings.Contains(text, want) {
		t.Errorf("%q\ndoes not hold %q", text, want)
	}
}

func eq[T comparable](t *testing.T, got, want T, what string) {
	t.Helper()
	if got != want {
		t.Errorf("%s: got %v, want %v", what, got, want)
	}
}
