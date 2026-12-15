package config

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"mach/internal/store"
)

// ExtraSeat is one of the project's own review seats, review.extra_seats (0.52.0). It runs as MACH's reviewer agent,
// which loads the named skill and reviews the way it says, then submits findings in MACH's format.
type ExtraSeat struct {
	// Name is what the seat is known by in records: a short slug, never one of MACH's own seats.
	Name string `json:"name"`
	// Skill is a Claude Code skill installed for the project: a plain name, or a plugin's skill as "plugin:skill".
	Skill string `json:"skill"`
	// Counts: true makes the seat a voting member (the tier's reviewers and approvals needed each rise by one); false,
	// the default, makes it advisory: its findings are recorded and shown, and its vote never changes the outcome.
	Counts bool `json:"counts"`
	// Tiers are the risk tiers it sits on ("low", "medium", "high"); none given means every tier.
	Tiers []string `json:"tiers,omitzero"`
	// Model is the model its agent runs on; blank means the same as the panel's seats.
	Model string     `json:"model,omitzero"`
	Rest  store.Rest `json:"-"`
}

// MachSeats are MACH's own seat names, which a project's seat may not take.
var MachSeats = []string{"architecture", "security", "product", "general"}

var (
	seatName  = regexp.MustCompile(`^[a-z][a-z0-9-]{1,30}$`)
	skillName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
	modelName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:\[\]-]{0,79}$`)
)

// SeatName reports whether s has the form of a seat's name.
func SeatName(s string) bool { return seatName.MatchString(s) }

// Sits reports whether the seat sits on a change of this risk tier.
func (s ExtraSeat) Sits(risk string) bool {
	if len(s.Tiers) == 0 {
		return true
	}
	return slices.ContainsFunc(s.Tiers, func(t string) bool { return strings.EqualFold(t, risk) })
}

// PluginSkill reports whether the seat's skill is a plugin's, written "plugin:skill": accepted as named, never looked
// for on disk.
func (s ExtraSeat) PluginSkill() bool { return strings.Contains(s.Skill, ":") }

// Seats are the project's own seats whose setting can be used, in the order given, and one sentence for each that
// cannot, saying what to do. A seat that cannot be used is not seated; it never stops anything.
func (r Review) Seats() ([]ExtraSeat, []string) {
	var ok []ExtraSeat
	var said []string
	seen := map[string]bool{}
	fix := " This seat is not seated; correct it under review.extra_seats in .factory/config.json."
	for i, s := range r.ExtraSeats {
		name := strings.TrimSpace(s.Name)
		label := fmt.Sprintf("The project's review seat %d", i+1)
		if name != "" {
			label = fmt.Sprintf("The project's review seat '%s'", cut(name, 40))
		}
		switch {
		case !seatName.MatchString(name):
			said = append(said, label+" has no usable name: a name is 2 to 31 lowercase letters, digits and dashes, starting with a letter, "+
				"such as \"team-panel\"."+fix)
			continue
		case slices.Contains(MachSeats, name):
			said = append(said, fmt.Sprintf("%s takes the name of one of MACH's own seats (%s).%s", label, strings.Join(MachSeats, ", "), fix))
			continue
		case seen[name]:
			said = append(said, fmt.Sprintf("%s is named twice; only the first is seated. Give each seat its own name in .factory/config.json.", label))
			continue
		}
		seen[name] = true
		skill := strings.TrimSpace(s.Skill)
		if !validSkill(skill) {
			said = append(said, fmt.Sprintf("%s names the skill '%s', which is not a skill's name: give a plain name such as \"our-review-skill\", "+
				"or a plugin's skill as \"plugin:skill\", with no path.%s", label, cut(skill, 60), fix))
			continue
		}
		if machSkill(skill) {
			said = append(said, fmt.Sprintf("%s names '%s', which is one of MACH's own skills, not a review of the project's.%s", label, skill, fix))
			continue
		}
		var tiers []string
		bad := ""
		for _, t := range s.Tiers {
			switch strings.ToLower(strings.TrimSpace(t)) {
			case "low":
				tiers = append(tiers, "Low")
			case "medium":
				tiers = append(tiers, "Medium")
			case "high":
				tiers = append(tiers, "High")
			default:
				bad = t
			}
		}
		if bad != "" {
			said = append(said, fmt.Sprintf("%s lists the tier '%s'; a tier is \"low\", \"medium\" or \"high\".%s", label, cut(bad, 20), fix))
			continue
		}
		model := strings.TrimSpace(s.Model)
		if model != "" && !modelName.MatchString(model) {
			said = append(said, fmt.Sprintf("%s names the model '%s', which is not a model's name, such as \"sonnet\" or \"opus\".%s", label, cut(model, 40), fix))
			continue
		}
		ok = append(ok, ExtraSeat{Name: name, Skill: skill, Counts: s.Counts, Tiers: tiers, Model: model, Rest: s.Rest})
	}
	return ok, said
}

func validSkill(skill string) bool {
	plugin, name, colon := strings.Cut(skill, ":")
	if !colon {
		return skillName.MatchString(skill)
	}
	return skillName.MatchString(plugin) && skillName.MatchString(name)
}

// machSkill: a skill MACH installs (mach, mach-<station>, or mach:<station> in its plugin).
func machSkill(skill string) bool {
	return skill == "mach" || strings.HasPrefix(skill, "mach-") || strings.HasPrefix(skill, "mach:")
}

// FindSkill is where a seat's skill is installed: the project's .claude/skills/<skill>/SKILL.md, else the person's
// own ~/.claude/skills/<skill>/SKILL.md (home is their home folder, "" when not known). A plugin's skill is accepted
// as named, with where "". found is false when it is in neither place.
func FindSkill(project, home string, s ExtraSeat) (where string, found bool) {
	if s.PluginSkill() {
		return "", true
	}
	for _, base := range []string{project, home} {
		if base == "" {
			continue
		}
		path := filepath.Join(base, ".claude", "skills", s.Skill, "SKILL.md")
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
			return path, true
		}
	}
	return "", false
}

func cut(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

// InProject reports whether a skill FindSkill found is in the project's own .claude/skills: the only skills a
// supervised Factory run loads.
func InProject(project, where string) bool {
	if where == "" {
		return false
	}
	rel, err := filepath.Rel(filepath.Join(project, ".claude", "skills"), where)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
