package studio

import (
	"os"
	"strings"
	"testing"
)

// The product manager and the Factory on one computer, and Product Studio in a folder that is not a repository
// (0.38.1: tests/test_mach_product_studio.py HandOffOnOneComputerTest, WithoutGitTest).

// factoryName is the name the Factory's intake gives its copy of SLICE-001.
const factoryName = "SLICE-001-invite-a-teammate-by-email.md"

// factoryCopy puts the Factory's copy of SLICE-001 in where, with the header intake adds.
func factoryCopy(t *testing.T, text string, p interface{ Write(string, string) }, where string) {
	t.Helper()
	first, rest, _ := strings.Cut(text, "\n")
	p.Write(where+"/"+factoryName, first+"\n\n> Epic: Team membership (EPIC-001, issue #1). Slice issue: #6.\n"+rest)
}

func duplicates(result obj) []string {
	var found []string
	for _, e := range list(result["errors"]) {
		if s, _ := e.(string); strings.Contains(s, "duplicate-slice-id") {
			found = append(found, s)
		}
	}
	return found
}

// TestTheFactorysCopyOfASliceHandedOverIsTheSameSlice: once the Factory has its copy of a slice marked ready (in a
// ticket's working copy or in the project's own folder), the reopened draft of that slice is the same slice, never a
// duplicate of it; a slice never handed over still meets an engineer's own slice of the same number.
func TestTheFactorysCopyOfASliceHandedOverIsTheSameSlice(t *testing.T) {
	t.Parallel()
	for _, where := range []string{".factory/worktrees/6/repo/specs/slices", "specs/slices"} {
		t.Run(where, func(t *testing.T) {
			t.Parallel()
			p := studioWith(t, nil)
			started(t, p)
			if ready := ok(t, p, "slice", "ready", "SLICE-001"); ready["saved_to"] != "folder" {
				t.Fatalf("ready: %v", ready)
			}
			factoryCopy(t, spec(t, "SLICE-001", "Invite a teammate"), p, where)
			ok(t, p, "slice", "reopen", "SLICE-001") // the folder is taken back; the record that it was handed over stays
			if d := duplicates(ok(t, p, "slice", "check", "SLICE-001", "--ready")); len(d) != 0 {
				t.Fatalf("a duplicate of itself: %v", d)
			}
			if got := at(ok(t, p, "slice", "ready", "SLICE-001"), "slice", "status"); got != "approved_for_engineering" {
				t.Fatalf("ready again: %v", got)
			}
		})
	}
	t.Run("never handed over", func(t *testing.T) {
		t.Parallel()
		p := studioWith(t, nil)
		started(t, p)                                                                                                  // SLICE-001 is a draft here, never marked ready
		factoryCopy(t, spec(t, "SLICE-001", "Invite a teammate"), p, ".factory/worktrees/LOCAL-002/repo/specs/slices") // an engineer's own slice
		msg, _ := p.Mach("studio", "slice", "check", "SLICE-001").Refused("slice-not-ready")
		if strings.Count(msg, "[duplicate-slice-id]") != 1 || !strings.Contains(msg, "is already used by "+factoryName) {
			t.Fatalf("check: %s", msg)
		}
	})
}

// TestProductStudioWorksInAFolderThatIsNotARepository: the hand-off goes to the ready folder, and where says so.
func TestProductStudioWorksInAFolderThatIsNotARepository(t *testing.T) {
	t.Parallel()
	p := studioWith(t, nil)
	if err := os.RemoveAll(p.Path(".git")); err != nil {
		t.Fatal(err)
	}
	started(t, p)
	if ready := ok(t, p, "slice", "ready", "SLICE-001"); ready["saved_to"] != "folder" {
		t.Fatalf("ready: %v", ready)
	}
	if where := ok(t, p, "where"); where["is_git_repository"] != false {
		t.Fatalf("where: %v", where)
	}
}

// TestASpecNamingASliceItDoesNotDependOnIsWarned: slice check gives the validator the slice's dependencies, so a spec that
// names another slice it does not depend on is warned about; once it depends on it, nothing is said (0.38.1:
// tests/test_product_log_fixes.py SliceMentionTest, through the command).
func TestASpecNamingASliceItDoesNotDependOnIsWarned(t *testing.T) {
	t.Parallel()
	p := studioWith(t, nil)
	started(t, p)
	second := at(ok(t, p, "slice", "new", "--epic", "EPIC-001", "--title", "Remove a teammate"), "slice", "slice_id").(string)
	path := specPath(t, p, "SLICE-001")
	p.Write(path, strings.Replace(p.Read(path), "## Assumptions\n\n", "## Assumptions\n\n- The invitation uses the team list from "+second+".\n", 1))
	mentions := func() []string {
		var found []string
		for _, w := range list(ok(t, p, "slice", "check", "SLICE-001")["warnings"]) {
			if s, _ := w.(string); strings.Contains(s, "undeclared-slice-dependency") {
				found = append(found, s)
			}
		}
		return found
	}
	if got := mentions(); len(got) != 1 || !strings.Contains(got[0], "names "+second+", which SLICE-001 does not depend on") {
		t.Fatalf("warnings: %v", got)
	}
	ok(t, p, "slice", "set", "SLICE-001", "--depends-on", second)
	if got := mentions(); len(got) != 0 {
		t.Fatalf("a declared dependency is named freely: %v", got)
	}
}
