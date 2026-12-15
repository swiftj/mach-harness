package executor

import (
	"strings"
	"testing"

	"mach/internal/testkit"
)

// The skill a project's own review seat names (0.52.0) goes into the run's plugin when it is installed in the project,
// so the seat's reviewer can load it unattended; a skill not named by a seat does not.
func TestTheProjectsReviewSkillIsInThePlugin(t *testing.T) {
	p := testkit.New(t)
	install(p)
	p.Write(".claude/skills/our-review/SKILL.md", "---\nname: our-review\n---\nReview it our way.\n")
	p.Write(".claude/skills/our-review/references/rules.md", "Rule 1.\n")
	p.Write(".claude/skills/unrelated/SKILL.md", "---\nname: unrelated\n---\n")
	p.Write(".factory/config.json", `{"review": {"extra_seats": [{"name": "team-panel", "skill": "our-review"}, {"name": "elsewhere", "skill": "not-here"}, {"name": "acme", "skill": "acme:review"}]}}`)
	files, err := ProjectFiles(p.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(files["skills/our-review/SKILL.md"]), "name: our-review") || string(files["skills/our-review/references/rules.md"]) != "Rule 1.\n" {
		t.Errorf("the seat's skill is copied whole: %v", files["skills/our-review/SKILL.md"])
	}
	for name := range files {
		if strings.HasPrefix(name, "skills/unrelated/") || strings.HasPrefix(name, "skills/not-here/") {
			t.Errorf("%s is not a seat's skill", name)
		}
	}
}
