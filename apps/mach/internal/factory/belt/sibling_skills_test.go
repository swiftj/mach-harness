package belt_test

import (
	"encoding/json/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mach/internal/proc"
)

// 0.38.1's tests/test_sibling_skills.py::SiblingSkillsTest: a skill's files are looked up under the folder name MACH installs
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
	// A Medium-risk ticket's engineer is the definition at medium effort.
	if want := proc.Quote(p.Path(".factory", "bin", "mach")) + " intent"; s(engineer, "command") != want || s(engineer, "agent_type") != "mach-contract-engineer-medium" ||
		s(engineer, "effort") != "medium" {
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

// A High-risk ticket's contract engineer runs at high effort; every other at medium (0.50.0).
func TestAHighRiskTicketsEngineerRunsAtHighEffort(t *testing.T) {
	t.Parallel()
	p := fixture(t, "groomed")
	cell := map[string]any{}
	if err := json.Unmarshal([]byte(p.Read(".factory/worktrees/LOCAL-001/cell.json")), &cell); err != nil {
		t.Fatal(err)
	}
	cell["risk"] = "High"
	p.Record(".factory/worktrees/LOCAL-001/cell.json", cell)
	engineer, _ := answer(p.Mach("next", ticketID))["engineer"].(map[string]any)
	if s(engineer, "agent_type") != "mach-contract-engineer" || s(engineer, "effort") != "high" {
		t.Errorf("%v", engineer)
	}
}

// The two contract engineer definitions differ only in their name and their effort, so a Medium-risk ticket is
// planned by the same instructions as a High-risk one.
func TestTheTwoContractEngineersDifferOnlyInEffort(t *testing.T) {
	t.Parallel()
	read := func(name string) []string {
		data, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "..", "agents", name))
		if err != nil {
			t.Fatal(err)
		}
		return strings.Split(string(data), "\n")
	}
	high, medium := read("contract-engineer.md"), read("contract-engineer-medium.md")
	if len(high) != len(medium) {
		t.Fatalf("%d lines and %d lines", len(high), len(medium))
	}
	var differ []string
	for i := range high {
		if high[i] != medium[i] {
			differ = append(differ, high[i]+" | "+medium[i])
		}
	}
	want := []string{"name: contract-engineer | name: contract-engineer-medium", "effort: high | effort: medium"}
	if strings.Join(differ, "\n") != strings.Join(want, "\n") {
		t.Errorf("they differ in:\n%s", strings.Join(differ, "\n"))
	}
}
