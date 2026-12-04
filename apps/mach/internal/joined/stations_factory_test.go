package joined_test

import (
	"context"
	"slices"
	"testing"

	"mach/internal/factory/intake/baseline"
	"mach/internal/factory/intake/specs"
	"mach/internal/joined"
)

// The stations' needs that are the Factory's, joined: before, each was nil (refused under not-joined, or left out).

// intent shipped reads the Factory's current-behaviour view: the slice merged on main is shipped there.
func TestIntentShippedReadsTheCurrentBehaviour(t *testing.T) {
	t.Parallel()
	p := fixture(t, "merged")
	shipped := answerOf(p.Mach("intent", "shipped"))
	if shipped["commit"] != p.Git("rev-parse", "main") {
		t.Fatalf("%v", shipped)
	}
}

// The verify station chooses neighbouring scenarios from the specs shipped on the integration branch.
func TestVerifyReadsTheShippedSpecs(t *testing.T) {
	t.Parallel()
	p := fixture(t, "merged")
	view, err := joined.Verify().ShippedSpecs(context.Background(), p.Dir)
	if err != nil || view.Branch != "main" || view.Commit != p.Git("rev-parse", "main") {
		t.Fatalf("%+v %v", view, err)
	}
	if spec, ok := view.Specs["SLICE-001"]; !ok || spec.Text == "" {
		t.Fatalf("SLICE-001 is not among the shipped specs: %+v", view.Specs)
	}
}

// The merge station asks intake whether a slice revision already landed, by the digest intake takes of its spec.
func TestMergeAsksIntakeWhetherASliceLanded(t *testing.T) {
	t.Parallel()
	p := fixture(t, "merged")
	n := joined.Merge(joined.Tickets())
	if n.AlreadyLanded == nil || n.SpecSHA256 == nil {
		t.Fatal("not joined")
	}
	path := p.Git("ls-tree", "--name-only", "main", "--", "specs/slices/")
	text := p.Git("show", "main:"+path)
	sha := n.SpecSHA256(text + "\n")
	if sha != specs.SpecSHA256(text+"\n") {
		t.Fatal("the merge station's digest is not intake's")
	}
	landed, err := n.AlreadyLanded(context.Background(), p.Dir, "SLICE-001", specs.SpecSHA256(p.Read(path)), []string{"refs/heads/main"})
	if err != nil || landed == nil || landed.Path != path || landed.Commit == "" {
		t.Fatalf("%+v %v", landed, err)
	}
	if other, _ := n.AlreadyLanded(context.Background(), p.Dir, "SLICE-001", specs.SpecSHA256("another revision"), []string{"refs/heads/main"}); other != nil {
		t.Fatalf("another revision is new work: %+v", other)
	}
}

// The ticket station's risk rule reads the Factory baseline's migration folders.
func TestTicketsReadTheBaselinesMigrationFolders(t *testing.T) {
	t.Parallel()
	if got := joined.Tickets().Needs.MigrationDirs; !slices.Equal(got, baseline.MigrationDirs) {
		t.Fatalf("%v", got)
	}
}
