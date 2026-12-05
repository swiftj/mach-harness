package slice

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mach/internal/cli"
	"mach/internal/store"
	"mach/internal/testkit"
)

// beforeReady are the stages a ticket's spec may still be drafted in; from spec-ready on, it was checked with --ready.
var beforeReady = map[string]bool{"": true, "draft": true, "grooming": true, "open": true}

// fixtureSpecs are the slice specs a 0.38.1 fixture holds, in the project's own folder and in every working copy under
// .factory/worktrees (lanes included), each with whether its ticket was past spec-ready.
func fixtureSpecs(t *testing.T, p *testkit.Project) map[string]bool {
	t.Helper()
	specs := map[string]bool{}
	err := filepath.WalkDir(p.Dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && d.Name() == ".git" {
			return filepath.SkipDir
		}
		if d.IsDir() || filepath.Base(filepath.Dir(path)) != "slices" || filepath.Base(filepath.Dir(filepath.Dir(path))) != "specs" ||
			!strings.HasPrefix(d.Name(), "SLICE-") || !strings.HasSuffix(d.Name(), ".md") {
			return nil
		}
		rel, _ := filepath.Rel(p.Dir, path)
		parts := strings.Split(filepath.ToSlash(rel), "/")
		ready := true // the project's own folder holds only specs that were merged
		if len(parts) > 3 && parts[0] == ".factory" && parts[1] == "worktrees" {
			var cell struct {
				Stage string     `json:"stage"`
				Rest  store.Rest `json:"-"`
			}
			if err := store.Read(store.In(p.Dir).Ticket(parts[2], "cell.json"), &cell); err != nil {
				t.Fatalf("%s: %v", rel, err)
			}
			ready = !beforeReady[cell.Stage]
		}
		specs[path] = ready
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return specs
}

// Every spec 0.38.1 committed in a fixture passes this validator, as it passed 0.38.1's.
func TestFixtureSpecsPass(t *testing.T) {
	t.Parallel()
	read := map[string]bool{}
	for _, name := range testkit.Fixtures() {
		p := testkit.Fixture(t, name)
		mainSpecs := p.Path("specs", "slices")
		for path, ready := range fixtureSpecs(t, p) {
			text, err := readText(path)
			if err != nil {
				t.Fatal(err)
			}
			findings, m := Analyze(text, filepath.Base(path), Options{Ready: ready, Others: SiblingSpecs(path, []string{mainSpecs})})
			rel, _ := filepath.Rel(p.Dir, path)
			if Errors(findings) != 0 {
				t.Errorf("%s: %s: %v", name, rel, findings)
			}
			if m.SliceID == "" || m.DecisionMatrix == nil {
				t.Errorf("%s: %s was not read whole: %+v", name, rel, m)
			}
			read[name+"/"+filepath.ToSlash(rel)] = true
		}
	}
	for _, want := range []string{
		"small-change/.factory/worktrees/LOCAL-001/repo/specs/slices/SLICE-001-expired-invitation-message.md",
		"factory-enabled/.factory/worktrees/2/repo/specs/slices/SLICE-001-invite-a-teammate-by-email.md",
		"factory-enabled/.factory/worktrees/3/repo/specs/slices/SLICE-002-invite-a-teammate-by-email.md",
		"factory-enabled/.factory/worktrees/4/repo/specs/slices/SLICE-003-invite-a-teammate-by-email.md",
		"merged/specs/slices/SLICE-001-invite-teammate.md",
	} {
		if !read[want] {
			t.Errorf("%s was not read", want)
		}
	}
}

// `mach slice check` on a spec in a 0.38.1 ticket's working copy, run from inside that working copy.
func TestCheckCommandOnFixture(t *testing.T) {
	t.Parallel()
	p := testkit.Fixture(t, "small-change")
	p.Root = &cli.Command{Name: "mach", Sub: Commands()}
	repo := store.In(p.Dir).Ticket("LOCAL-001", "repo")
	spec := filepath.Join("specs", "slices", "SLICE-001-expired-invitation-message.md")
	if _, err := os.Stat(filepath.Join(repo, spec)); err != nil {
		t.Fatal(err)
	}
	var check Check
	p.MachIn(repo, "slice", "check", spec, "--ready", "--export", "--registry", p.Path("specs", "slices")).OK().Into(&check)
	if check.Status != "ready" || check.Errors != 0 || check.Model == nil || check.Model.SliceID != "SLICE-001" {
		t.Errorf("%+v", check)
	}
}
