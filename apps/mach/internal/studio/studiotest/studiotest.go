// Package studiotest puts product memories that MACH 0.38.1 really wrote into a test's project. It is used only by
// tests.
//
// The memories are in internal/studio/testdata/memories/<name>/ (its README says which scenario and moment each came
// from and what it holds): the .factory/studio tree, the specs the project's own folder held (specs/, committed), and
// the stand-in GitHub's issues (github.json).
package studiotest

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"testing"

	"mach/internal/studio/product"
	"mach/internal/studio/shape/tracker"
	"mach/internal/testkit"
)

// Root is the folder holding the memories, found from this file so a test of any package can use it.
func Root() string {
	_, file, _, _ := runtime.Caller(0)
	return filepath.Join(filepath.Dir(file), "..", "testdata", "memories")
}

// Dir is one memory's folder.
func Dir(name string) string { return filepath.Join(Root(), name) }

// Names are the memories, in name order.
func Names() []string {
	entries, _ := os.ReadDir(Root())
	var names []string
	for _, e := range entries {
		if e.IsDir() {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	return names
}

// Remote is the GitHub address of the repository the memories were made in (the stand-in's acme/team-space).
const Remote = "https://github.com/acme/team-space.git"

// Memory copies the named memory into the project: .factory/studio as it was (kept out of `git status`, as 0.38.1
// keeps it), and specs/ in the project's own folder, committed, as the engineers' merges had committed it. The project
// gets the memory's GitHub address as its origin, so the memory's repository is this project's. Nothing else is
// committed: 0.38.1 commits nothing of the memory.
//
// shipped.json names the commits the specs were checked against in the repository the memory was made in; they are not
// this project's commits, so a check of shipped rules here sees them as moved on.
func Memory(p *testkit.Project, name string) {
	p.T.Helper()
	source := Dir(name)
	if _, err := os.Stat(source); err != nil {
		p.T.Fatalf("no product memory named %q in %s", name, Root())
	}
	m, err := product.Open(p.Dir)
	if err != nil {
		p.T.Fatal(err)
	}
	if err := m.Prepare(context.Background()); err != nil {
		p.T.Fatal(err)
	}
	copyTree(p.T, filepath.Join(source, ".factory", "studio"), m.Home)
	if _, err := os.Stat(filepath.Join(source, "specs")); err == nil {
		copyTree(p.T, filepath.Join(source, "specs"), p.Path("specs"))
		p.Commit("The shipped specs of product memory " + name)
	}
	if _, err := os.Stat(filepath.Join(source, "github.json")); err == nil {
		if remotes := p.Git("remote"); remotes == "" {
			p.Git("remote", "add", "origin", Remote)
		} else {
			p.Git("remote", "set-url", "origin", Remote)
		}
	}
}

// GitHub is the in-memory GitHub holding the named memory's issues, labels and signed-in account.
func GitHub(t testing.TB, name string) *tracker.Fake {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(Dir(name), "github.json"))
	if err != nil {
		t.Fatalf("product memory %q has no GitHub: %v", name, err)
	}
	f, err := tracker.LoadStandIn(data)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func copyTree(t testing.TB, from, to string) {
	t.Helper()
	err := filepath.WalkDir(from, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(from, path)
		target := filepath.Join(to, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o644)
	})
	if err != nil {
		t.Fatalf("copying %s: %v", from, err)
	}
}
