package tree

import (
	"strings"
	"testing"
)

// A skill that is a router is read in full on every command, so it stays short: what every input needs, and no more.
// An input's own steps belong in a file of the skill's references folder. The limit is words, with room above today's
// size for a rule or two; a skill that passes it has taken in steps that belong in a reference.
func TestTheTextsRoutersStayShort(t *testing.T) {
	for skill, limit := range map[string]int{"run": 5500, "studio": 4000} {
		if words := len(strings.Fields(readText(t, "skills/"+skill+"/SKILL.md"))); words > limit {
			t.Errorf("skills/%s/SKILL.md is %d words, over its %d: move an input's steps into skills/%s/references/", skill, words, limit, skill)
		}
	}
}
