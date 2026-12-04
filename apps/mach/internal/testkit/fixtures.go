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
	"testing"
	"time"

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
func Fixture(t testing.TB, name string) *Project {
	t.Helper()
	var record fixtureGit
	data, err := fixtureFiles.ReadFile(path.Join("fixtures", name, "git.json"))
	if err != nil {
		t.Fatalf("testkit: no fixture %q (have %v)", name, Fixtures())
	}
	if err := json.Unmarshal(data, &record); err != nil {
		t.Fatalf("testkit: fixture %s: git.json: %v", name, err)
	}

	scratch, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// As New, but without New's first commit: the repository is the fixture's.
	p := &Project{T: t, Dir: filepath.Join(scratch, "project"), Env: map[string]string{}, bin: filepath.Join(scratch, "bin"),
		tick: time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)}
	p.Now = func() time.Time { p.tick = p.tick.Add(time.Second); return p.tick }
	for _, d := range []string{p.Dir, p.bin} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for k, v := range map[string]string{"GIT_CONFIG_GLOBAL": os.DevNull, "GIT_CONFIG_SYSTEM": os.DevNull,
		"GIT_AUTHOR_NAME": "Dana Test", "GIT_AUTHOR_EMAIL": "dana@example.test", "GIT_COMMITTER_NAME": "Dana Test",
		"GIT_COMMITTER_EMAIL": "dana@example.test", "PATH": p.bin + string(os.PathListSeparator) + os.Getenv("PATH")} {
		t.Setenv(k, v)
	}

	p.Git("init", "--quiet", "--initial-branch=main")
	for key, value := range record.Config {
		p.Git("config", key, value)
	}
	for id, object := range record.Objects {
		if err := writeObject(p.Path(".git", "objects"), id, object); err != nil {
			t.Fatalf("testkit: fixture %s: %v", name, err)
		}
	}
	for _, ref := range slices.Sorted(maps.Keys(record.Refs)) {
		p.Git("update-ref", ref, record.Refs[ref])
	}
	if strings.HasPrefix(record.Head, "refs/") {
		p.Git("symbolic-ref", "HEAD", record.Head)
	} else {
		p.Git("update-ref", "--no-deref", "HEAD", record.Head)
	}
	p.Git("reset", "--quiet", "--hard")
	for _, w := range record.Worktrees {
		dir := p.Path(filepath.FromSlash(w.Path))
		if branch, ok := strings.CutPrefix(w.Branch, "refs/heads/"); ok {
			p.Git("worktree", "add", "--quiet", dir, branch)
		} else {
			p.Git("worktree", "add", "--quiet", "--detach", dir, w.Head)
		}
		if len(w.Sparse) > 0 {
			p.GitIn(dir, append([]string{"sparse-checkout", "set", "--no-cone"}, w.Sparse...)...)
		}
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
