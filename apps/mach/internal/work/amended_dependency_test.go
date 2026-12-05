package work

import (
	"os"
	"slices"
	"strings"
	"testing"

	"mach/internal/store"
	"mach/internal/testkit"
)

// From 0.38.1's tests/test_amended_dependency.py (AmendedDependencyTest): a person's decision that a slice is built after another
// is carried out with spec-amend --depends-on. MACH writes the dependency into the spec's External dependencies and the
// amendment, checks what it is given and records nothing on a refusal, and undoing the amendment takes it away. The
// scheduler's side (the wait before the build, the plan's rows, decide) is tested in the belt, intake and decide.

const dependsSpec = testSpec + `
## Dependencies and permissions

- **External dependencies:** None.
- **Required permissions:** None.
`

// amendable is LOCAL-001 as Product Studio handed it over (slice SLICE-001, revision 1, which depends on SLICE-003), with
// a person's decision open for its plan step.
func amendable(t *testing.T) (*testkit.Project, *Ticket) {
	t.Helper()
	p := project(t)
	info := answerOf(p.Mach("intent", "open", "LOCAL-001", "--title", "Invite teammates"))
	if err := store.WriteFile(info["specs_dir"].(string)+"/SLICE-001-invite-teammate.md", []byte(dependsSpec), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(info["intent_path"].(string), []byte(testIntent), 0o644); err != nil {
		t.Fatal(err)
	}
	answerOf(p.Mach("intent", "finalize", "LOCAL-001", "--spec", "specs/slices/SLICE-001-invite-teammate.md"))
	tk := ticket(t, p, "LOCAL-001")
	if _, err := tk.Update(func(c *Cell) error {
		c.Product = &Product{SliceID: "SLICE-001", Revision: []byte("1"), DependsOn: []string{"SLICE-003"}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	answerOf(p.Mach("intent", "amend-open", "LOCAL-001", "--by", "Erin Eng", "--words", "Build the dependency first, don't stall."))
	return p, tk
}

func amendDepends(p *testkit.Project, ids ...string) *testkit.Ran {
	args := []string{"intent", "spec-amend", "LOCAL-001", "--summary", "SLICE-001 is built after SLICE-004, by the person's decision."}
	for _, id := range ids {
		args = append(args, "--depends-on", id)
	}
	return p.Mach(args...)
}

func TestDependsOnIsCheckedAndNothingIsRecordedOnARefusal(t *testing.T) {
	t.Parallel()
	p, tk := amendable(t)
	for _, tc := range []struct{ given, code, said string }{
		{"SLICE-5", "depends-invalid", "is not a slice ID"},
		{"SLICE-001", "depends-invalid", "is this slice"},
		{"SLICE-003", "depends-already", "already depends on SLICE-003"},
	} {
		if msg, _ := amendDepends(p, tc.given).Refused(tc.code); !strings.Contains(msg, tc.said) {
			t.Errorf("%s: %s", tc.given, msg)
		}
		if len(cellOf(t, tk).Amendments) != 0 {
			t.Fatalf("%s: an amendment was recorded", tc.given)
		}
	}
	answerOf(amendDepends(p, "SLICE-004"))
	// A second decision of the person's own cannot add SLICE-004 again: it is a dependency of record now.
	answerOf(p.Mach("intent", "amend-open", "LOCAL-001", "--by", "Erin Eng", "--words", "Keep SLICE-001 after SLICE-004, and say so again."))
	if msg, _ := amendDepends(p, "SLICE-004").Refused("depends-already"); !strings.Contains(msg, "already depends on SLICE-004") {
		t.Error(msg)
	}
}

func TestTheAmendmentWritesTheDependencyIntoTheSpecAndUndoTakesItAway(t *testing.T) {
	t.Parallel()
	p, tk := amendable(t)
	got := answerOf(amendDepends(p, "SLICE-004"))
	if got["status"] != "AMENDED" || !slices.Equal(anyStrings(got["depends_added"]), []string{"SLICE-004"}) {
		t.Fatalf("%v", got)
	}
	cell := cellOf(t, tk)
	if last := cell.Amendments[len(cell.Amendments)-1]; !slices.Equal(last.DependsAdded, []string{"SLICE-004"}) {
		t.Errorf("%+v", last)
	}
	if deps := cell.DependenciesInForce(); len(deps) != 1 || deps[0].SliceID != "SLICE-004" || deps[0].Source() != "added by amendment 1, decided by Erin Eng" {
		t.Errorf("%+v", deps)
	}
	if !slices.Contains(cell.DependsOn(), "SLICE-004") || !slices.Contains(cell.DependsOn(), "SLICE-003") {
		t.Errorf("%v", cell.DependsOn())
	}
	spec, _ := os.ReadFile(tk.Path("spec.md"))
	if !strings.Contains(string(spec), "- **External dependencies:** SLICE-004 (built and merged first)") {
		t.Errorf("the spec does not name the dependency:\n%s", spec)
	}
	// spec.json's external_dependencies are the slice validator's reading of that line (internal/slice
	// TestDependencyOnAnotherSliceNamesNoFailure); the stand-in validator here does not read them.
	var exported struct {
		Amendments []struct {
			DependsAdded []string `json:"depends_added"`
		} `json:"amendments"`
	}
	if err := store.Read(tk.Path("spec.json"), &exported); err != nil {
		t.Fatal(err)
	}
	if len(exported.Amendments) != 1 || !slices.Equal(exported.Amendments[0].DependsAdded, []string{"SLICE-004"}) {
		t.Errorf("spec.json: %+v", exported)
	}

	undone := answerOf(p.Mach("intent", "amend-undo", "LOCAL-001", "--by", "Erin Eng", "--words", "It does not need SLICE-004 after all."))
	if !slices.Equal(anyStrings(undone["depends_removed"]), []string{"SLICE-004"}) {
		t.Errorf("%v", undone)
	}
	spec, _ = os.ReadFile(tk.Path("spec.md"))
	if strings.Contains(string(spec), "SLICE-004 (built and merged first)") {
		t.Error("the undone dependency is still in the spec")
	}
	if cell := cellOf(t, tk); len(cell.DependenciesInForce()) != 0 || slices.Contains(cell.DependsOn(), "SLICE-004") {
		t.Errorf("%+v", cell.DependenciesInForce())
	}
}

func anyStrings(v any) []string {
	var out []string
	list, _ := v.([]any)
	for _, x := range list {
		s, _ := x.(string)
		out = append(out, s)
	}
	return out
}
