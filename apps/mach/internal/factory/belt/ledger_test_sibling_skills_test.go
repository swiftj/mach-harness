package belt_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mach/internal/proc"
)

// tests/test_sibling_skills.py::SiblingSkillsTest: a skill's files are looked up under the folder name MACH installs
// the skill with (.claude/skills/mach-<name>), never the repository's own skills/<name>. 0.38.1's stations loaded
// one another's scripts that way; the one program imports packages instead, and what it still reads from an installed
// skill is the brief and template it hands a worker. Each names the installed folder, and the file it names is one
// the skill has.
func TestTheContractEngineersBriefIsInTheInstalledIntentSkill(t *testing.T) {
	t.Parallel()
	p := fixture(t, "groomed")
	got := answer(p.Mach("next", ticketID))
	engineer, _ := got["engineer"].(map[string]any)
	if engineer == nil {
		t.Fatalf("no engineer in the plan step: %v", got)
	}
	// The engineer runs the project's own program by its path, as an unattended run's one rule for MACH allows it.
	if want := proc.Quote(p.Path(".factory", "bin", "mach")) + " intent"; s(engineer, "command") != want || s(engineer, "agent_type") != "mach-contract-engineer" {
		t.Errorf("the engineer's command and agent: %v", engineer)
	}
	installed := p.Path(".claude", "skills", "mach-intent")
	for _, key := range []string{"brief", "plan_template"} {
		path := s(engineer, key)
		rel, err := filepath.Rel(installed, path)
		if err != nil || strings.HasPrefix(rel, "..") {
			t.Errorf("%s %s is not in the installed skill's folder %s", key, path, installed)
			continue
		}
		// The repository's skill holds the same file the installer copies.
		if _, err := os.Stat(filepath.Join("..", "..", "..", "..", "..", "skills", "intent", rel)); err != nil {
			t.Errorf("%s: the intent skill has no %s", key, rel)
		}
	}
}
