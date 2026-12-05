package testkit

import (
	"bytes"
	"compress/zlib"
	"context"
	"crypto/sha1"
	"embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json/v2"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"mach/internal/gitx"
	"mach/internal/store"
)

// The trees MACH 0.38.1 wrote, one folder per point in a ticket's life; fixtures/README.md says what each holds and
// how they were made.
//
//go:embed all:fixtures
var fixtureFiles embed.FS

// The placeholders the generator wrote in place of absolute paths, and what Fixture puts back.
const (
	placeholderProject = "@@PROJECT@@" // the project's own folder
	placeholderScratch = "@@SCRATCH@@" // the folder the project sat in (files a 0.38.1 test wrote beside it)
	placeholderMach    = "@@MACH@@"    // where the 0.38.1 scripts ran from; no such folder exists here
	placeholderPython  = "@@PYTHON@@"  // the Python that ran the project's test commands; becomes "python3"
)

// fixtureGit is a fixture's git.json: every object of the repository 0.38.1 left (so each commit a record names is
// there under the same ID), its refs, which branch the project's own folder had out, and its working copies.
type fixtureGit struct {
	Objects   map[string]fixtureObject `json:"objects"`
	Refs      map[string]string        `json:"refs"`
	Head      string                   `json:"head"` // a ref such as refs/heads/main, or a commit when detached
	Config    map[string]string        `json:"config"`
	Worktrees []fixtureWorktree        `json:"worktrees"`
	About     string                   `json:"about"`
}

type fixtureObject struct {
	Type   string `json:"type"`
	Text   string `json:"text,omitempty"`
	Base64 string `json:"base64,omitempty"`
}

type fixtureWorktree struct {
	Path   string   `json:"path"` // inside the project, with forward slashes
	Head   string   `json:"head"`
	Branch string   `json:"branch,omitempty"` // a full ref; none when the working copy was detached
	Sparse []string `json:"sparse,omitempty"` // its sparse-checkout patterns (--no-cone), as 0.38.1 set them
}

// Fixtures is the name of every fixture, sorted.
func Fixtures() []string {
	entries, err := fixtureFiles.ReadDir("fixtures")
	if err != nil {
		panic(err) // the embedded folder is part of the program
	}
	var names []string
	for _, e := range entries {
		if _, err := fs.Stat(fixtureFiles, path.Join("fixtures", e.Name(), "git.json")); e.IsDir() && err == nil {
			names = append(names, e.Name())
		}
	}
	return names
}

// Fixture makes a scratch project from the fixture name: a real Git repository holding the very commits, branches and
// working copies 0.38.1 left, with the fixture's files (.factory and the rest) laid over it and its placeholders
// replaced by this project's paths. The clock and PATH are as New sets them.
//
// The repository is built once per fixture, in a cache folder named by the fixture's content (fixtureRepository), and
// each project is a copy of it whose working copies are joined to it again with git worktree repair.
func Fixture(t testing.TB, name string) *Project {
	t.Helper()
	data, err := fixtureFiles.ReadFile(path.Join("fixtures", name, "git.json"))
	if err != nil {
		t.Fatalf("testkit: no fixture %q (have %v)", name, Fixtures())
	}
	var record fixtureGit
	if err := json.Unmarshal(data, &record); err != nil {
		t.Fatalf("testkit: fixture %s: git.json: %v", name, err)
	}
	built, err := fixtureRepository(name, data, record)
	if err != nil {
		t.Fatalf("testkit: fixture %s: %v", name, err)
	}

	p := bare(t) // as New, but without New's first commit: the repository is the fixture's
	scratch := filepath.Dir(p.Dir)
	if err := copyTree(built, p.Dir); err != nil {
		t.Fatalf("testkit: fixture %s: %v", name, err)
	}
	if len(record.Worktrees) > 0 {
		args := []string{"worktree", "repair"}
		for _, w := range record.Worktrees {
			args = append(args, p.Path(filepath.FromSlash(w.Path)))
		}
		p.Git(args...)
	}

	swaps := map[string]string{placeholderProject: p.Dir, placeholderScratch: scratch,
		placeholderMach: filepath.Join(scratch, "mach-0.38.1"), placeholderPython: "python3"}
	root := path.Join("fixtures", name)
	err = fs.WalkDir(fixtureFiles, root, func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || name == path.Join(root, "git.json") {
			return err
		}
		data, err := fixtureFiles.ReadFile(name)
		if err != nil {
			return err
		}
		data = replacePlaceholders(data, swaps, strings.HasSuffix(name, ".json") || strings.HasSuffix(name, ".jsonl"))
		return store.WriteFile(p.Path(filepath.FromSlash(strings.TrimPrefix(name, root+"/"))), data, 0o644)
	})
	if err != nil {
		t.Fatalf("testkit: fixture %s: %v", name, err)
	}
	return p
}

// built is the fixtures this test process has made or found, by name.
var built sync.Map // name -> *builtFixture

type builtFixture struct {
	once sync.Once
	dir  string
	err  error
}

// fixtureRepository is the folder holding fixture name's repository and working copies, as Fixture builds them, made
// once: in the system's temporary folder, under the digest of the fixture's git.json, so test processes share it and a
// changed fixture gets a new one. It is made beside its final place and renamed into it whole, so a process that finds
// it finds it finished.
func fixtureRepository(name string, data []byte, record fixtureGit) (string, error) {
	v, _ := built.LoadOrStore(name, &builtFixture{})
	b := v.(*builtFixture)
	b.once.Do(func() {
		sum := sha1.Sum(append(append([]byte(name), 0), data...))
		root := filepath.Join(os.TempDir(), "mach-testkit-fixtures")
		final := filepath.Join(root, name+"-"+hex.EncodeToString(sum[:8]))
		b.dir = filepath.Join(final, "project")
		if _, err := os.Stat(filepath.Join(final, "ready")); err == nil {
			return
		}
		if b.err = os.MkdirAll(root, 0o755); b.err != nil {
			return
		}
		fresh, err := os.MkdirTemp(root, name+"-making-")
		if err != nil {
			b.err = err
			return
		}
		defer os.RemoveAll(fresh) // left only when it could not be renamed into place
		if b.err = buildRepository(filepath.Join(fresh, "project"), record); b.err != nil {
			return
		}
		if b.err = os.WriteFile(filepath.Join(fresh, "ready"), nil, 0o644); b.err != nil {
			return
		}
		if err := os.Rename(fresh, final); err != nil {
			if _, statErr := os.Stat(filepath.Join(final, "ready")); statErr != nil {
				b.err = err // not made by another process either
			}
		}
	})
	return b.dir, b.err
}

// buildRepository makes the fixture's repository in dir: every object, its refs and HEAD, the project's own folder
// checked out, and its working copies with their sparse patterns.
func buildRepository(dir string, record fixtureGit) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	ctx := context.Background()
	git := func(in string, args ...string) error {
		_, err := gitx.At(in).Out(ctx, args...)
		return err
	}
	if err := git(dir, "init", "--quiet", "--initial-branch=main"); err != nil {
		return err
	}
	for _, key := range slices.Sorted(maps.Keys(record.Config)) {
		if err := git(dir, "config", key, record.Config[key]); err != nil {
			return err
		}
	}
	for id, object := range record.Objects {
		if err := writeObject(filepath.Join(dir, ".git", "objects"), id, object); err != nil {
			return err
		}
	}
	for _, ref := range slices.Sorted(maps.Keys(record.Refs)) {
		if err := git(dir, "update-ref", ref, record.Refs[ref]); err != nil {
			return err
		}
	}
	var err error
	if strings.HasPrefix(record.Head, "refs/") {
		err = git(dir, "symbolic-ref", "HEAD", record.Head)
	} else {
		err = git(dir, "update-ref", "--no-deref", "HEAD", record.Head)
	}
	if err == nil {
		err = git(dir, "reset", "--quiet", "--hard")
	}
	if err != nil {
		return err
	}
	for _, w := range record.Worktrees {
		where := filepath.Join(dir, filepath.FromSlash(w.Path))
		if branch, ok := strings.CutPrefix(w.Branch, "refs/heads/"); ok {
			err = git(dir, "worktree", "add", "--quiet", where, branch)
		} else {
			err = git(dir, "worktree", "add", "--quiet", "--detach", where, w.Head)
		}
		if err == nil && len(w.Sparse) > 0 {
			err = git(where, append([]string{"sparse-checkout", "set", "--no-cone"}, w.Sparse...)...)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// copyTree copies the folder from into to, which exists: files with their modes, links as links.
func copyTree(from, to string) error {
	return filepath.WalkDir(from, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(from, path)
		target := filepath.Join(to, rel)
		info, err := d.Info()
		if err != nil {
			return err
		}
		switch {
		case d.IsDir():
			return os.MkdirAll(target, info.Mode().Perm()|0o700)
		case d.Type()&fs.ModeSymlink != 0:
			link, err := os.Readlink(path)
			if err != nil {
				return err
			}
			return os.Symlink(link, target)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, info.Mode().Perm())
	})
}

// FixtureCommits is every commit ID the fixture's repository holds, for tests that check a record's commit is real.
func FixtureCommits(t testing.TB, p *Project) []string {
	t.Helper()
	lines, err := gitx.At(p.Dir).Lines(context.Background(), "cat-file", "--batch-all-objects", "--batch-check=%(objecttype) %(objectname)")
	if err != nil {
		t.Fatal(err)
	}
	var commits []string
	for _, line := range lines {
		if id, ok := strings.CutPrefix(line, "commit "); ok {
			commits = append(commits, id)
		}
	}
	return commits
}

// writeObject stores one Git object as a loose object, after checking that its content has the ID git.json gives it.
func writeObject(objects, id string, o fixtureObject) error {
	content := []byte(o.Text)
	if o.Base64 != "" {
		var err error
		if content, err = base64.StdEncoding.DecodeString(o.Base64); err != nil {
			return fmt.Errorf("object %s: %w", id, err)
		}
	}
	raw := append(fmt.Appendf(nil, "%s %d\x00", o.Type, len(content)), content...)
	sum := sha1.Sum(raw)
	if got := hex.EncodeToString(sum[:]); got != id {
		return fmt.Errorf("object %s holds content whose ID is %s", id, got)
	}
	var packed bytes.Buffer
	z := zlib.NewWriter(&packed)
	z.Write(raw)
	if err := z.Close(); err != nil {
		return err
	}
	return store.WriteFile(filepath.Join(objects, id[:2], id[2:]), packed.Bytes(), 0o444)
}

// replacePlaceholders puts paths in place of the placeholders. In JSON the path is written as a JSON string's inside,
// so a Windows path's backslashes stay valid.
func replacePlaceholders(data []byte, swaps map[string]string, inJSON bool) []byte {
	for placeholder, value := range swaps {
		if inJSON {
			quoted, _ := json.Marshal(value)
			value = string(quoted[1 : len(quoted)-1])
		}
		data = bytes.ReplaceAll(data, []byte(placeholder), []byte(value))
	}
	return data
}
