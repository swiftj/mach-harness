package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mach/internal/store"
)

func TestTheProjectsOwnSeatsAreCheckedAndABadOneIsNotSeated(t *testing.T) {
	r := Review{ExtraSeats: []ExtraSeat{
		{Name: "team-panel", Skill: "our-review-skill", Counts: true, Tiers: []string{"medium", "HIGH"}},
		{Name: "Team Panel", Skill: "x"},
		{Name: "security", Skill: "x"},
		{Name: "team-panel", Skill: "other"},
		{Name: "pathy", Skill: "../skills/evil"},
		{Name: "machy", Skill: "mach-review"},
		{Name: "tiered", Skill: "x", Tiers: []string{"urgent"}},
		{Name: "modelled", Skill: "x", Model: "opus 4"},
		{Name: "plugged", Skill: "acme:review", Model: "opus"},
	}}
	ok, said := r.Seats()
	if len(ok) != 2 || ok[0].Name != "team-panel" || ok[1].Name != "plugged" {
		t.Fatalf("seated: %+v", ok)
	}
	if got := strings.Join(ok[0].Tiers, ","); got != "Medium,High" || !ok[0].Sits("High") || ok[0].Sits("Low") {
		t.Fatalf("tiers: %s", got)
	}
	if !ok[1].Sits("Low") || !ok[1].PluginSkill() {
		t.Fatal("no tiers means every tier; a colon names a plugin's skill")
	}
	wants := []string{"'Team Panel' has no usable name", "'security' takes the name of one of MACH's own seats", "'team-panel' is named twice",
		"'pathy' names the skill '../skills/evil', which is not a skill's name", "'machy' names 'mach-review', which is one of MACH's own skills",
		"'tiered' lists the tier 'urgent'", "'modelled' names the model 'opus 4'"}
	if len(said) != len(wants) {
		t.Fatalf("said: %q", said)
	}
	for i, want := range wants {
		if !strings.Contains(said[i], want) || !strings.Contains(said[i], ".factory/config.json") || strings.ContainsAny(said[i], "\u2014\u2013") {
			t.Errorf("sentence %d: %q, want %q and what to do", i, said[i], want)
		}
	}
}

func TestASeatsSkillIsFoundInTheProjectOrThePersonsFolder(t *testing.T) {
	project, home := t.TempDir(), t.TempDir()
	write := func(base, skill string) {
		path := filepath.Join(base, ".claude", "skills", skill, "SKILL.md")
		os.MkdirAll(filepath.Dir(path), 0o755)
		os.WriteFile(path, []byte("---\nname: "+skill+"\n---\n"), 0o644)
	}
	write(project, "ours")
	write(home, "mine")
	for _, c := range []struct {
		skill string
		found bool
	}{{"ours", true}, {"mine", true}, {"nobodys", false}, {"acme:review", true}} {
		where, found := FindSkill(project, home, ExtraSeat{Name: "x", Skill: c.skill})
		if found != c.found {
			t.Errorf("%s: found %v (%s)", c.skill, found, where)
		}
	}
	if _, found := FindSkill(project, "", ExtraSeat{Skill: "mine"}); found {
		t.Error("without a home folder only the project is looked in")
	}
}

func TestExtraSeatsAreReadFromTheSettingsFile(t *testing.T) {
	project := t.TempDir()
	store.WriteFile(store.In(project).Config(), []byte(`{"review": {"extra_seats": [{"name": "team-panel", "skill": "our-review-skill", "counts": true, "tiers": ["high"], "model": "opus"}]}}`), 0o644)
	c, problems, err := Read(project)
	if err != nil || len(problems) > 0 {
		t.Fatal(err, problems)
	}
	if len(c.Review.ExtraSeats) != 1 || !c.Review.ExtraSeats[0].Counts || c.Review.ExtraSeats[0].Model != "opus" || c.Review.MaxLoops != 3 {
		t.Fatalf("%+v", c.Review)
	}
	store.WriteFile(store.In(project).Config(), []byte(`{"review": {"extra_seats": [{"name": "team-panel", "counts": "yes"}]}}`), 0o644)
	c, problems, _ = Read(project)
	if len(c.Review.ExtraSeats) != 0 || len(problems) != 1 || problems[0].Setting != "review.extra_seats" {
		t.Fatalf("a wrong type keeps the default and is said: %+v %v", c.Review.ExtraSeats, problems)
	}
}
