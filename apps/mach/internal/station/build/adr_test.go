package build

import (
	"mach/internal/testkit"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 0.38.1's tests/test_adr.py BuildTest: the builder never changes an architecture decision record, and is shown the ones in
// force, which the build report lists (that part is in internal/factory/belt,
// where the plan names an ADR through the real check-plan).

const adrLBaseline = "docs/adr/0000-test-project-baseline.md"

// No task changes an ADR, and no override allows it.
func TestNoTaskChangesAnADRAndNoOverrideAllowsIt(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	f := started(t)
	f.put(map[string]string{"tests/test_invite.py": redTest, adrLBaseline: "changed"})
	words := f.refused("adr-files", "build", "red", ticket, "T01", "--allow-extra", "it seemed needed")
	for _, want := range []string{"changes architecture decision records (" + adrLBaseline + ")", "no override allows it"} {
		if !strings.Contains(words, want) {
			t.Errorf("want %q in %s", want, words)
		}
	}
}

// A revision task may not name an ADR file.
func TestARevisionTaskMayNotNameAnADRFile(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	f := started(t)
	f.through("T01", "T05")
	f.Mach("build", "finish", ticket).OK()
	findings := filepath.Join(t.TempDir(), "findings.md")
	if err := os.WriteFile(findings, []byte("1. The decision is out of date.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	f.Mach("build", "revise", ticket, "--findings", findings).OK()
	words := f.refused("adr-files", "build", "add-task", ticket, "--kind", "docs", "--text", "Update the decision (FR-01)", "--file", adrLBaseline)
	if !strings.Contains(words, "A task may not change architecture decision records") {
		t.Error(words)
	}
}
