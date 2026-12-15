package doctor

import (
	"fmt"
	"strings"

	"mach/internal/config"
)

// checkExtraSeats: each of the project's own review seats (review.extra_seats, 0.52.0) names a skill MACH can find.
// No row when the project has none. Never a failure: a seat that cannot be seated is left out of a round, which goes
// ahead without it.
func (s *session) checkExtraSeats() []Row {
	const id, title = "review.extra_seats", "The project's own review seats"
	if !s.factory || !s.cfgOK {
		return nil
	}
	var typeProblems []string
	if _, problems, err := config.Read(s.project); err == nil {
		for _, p := range problems {
			if p.Setting == "review.extra_seats" || strings.HasPrefix(p.Setting, "review.extra_seats.") {
				typeProblems = append(typeProblems, p.Sentence())
			}
		}
	}
	if len(s.cfg.Review.ExtraSeats) == 0 && len(typeProblems) == 0 {
		return nil
	}
	seats, said := s.cfg.Review.Seats()
	said = append(typeProblems, said...)
	var found []string
	unattended := []string{}
	for _, seat := range seats {
		kind := "advisory"
		if seat.Counts {
			kind = "counting"
		}
		where, ok := config.FindSkill(s.project, s.env("HOME"), seat)
		switch {
		case !ok:
			said = append(said, fmt.Sprintf("The seat '%s' names the skill '%s', which is not installed in this project's .claude/skills or in your "+
				"own ~/.claude/skills, so it is not seated.", seat.Name, seat.Skill))
			continue
		case seat.PluginSkill():
			found = append(found, fmt.Sprintf("%s (%s, the plugin skill %s, taken as named)", seat.Name, kind, seat.Skill))
		case config.InProject(s.project, where):
			found = append(found, fmt.Sprintf("%s (%s, skill %s in the project)", seat.Name, kind, seat.Skill))
			continue
		default:
			found = append(found, fmt.Sprintf("%s (%s, skill %s in your own folder)", seat.Name, kind, seat.Skill))
		}
		unattended = append(unattended, seat.Name)
	}
	detail := "Seated: none."
	if len(found) > 0 {
		detail = "Seated: " + strings.Join(found, "; ") + "."
	}
	if len(unattended) > 0 {
		detail += fmt.Sprintf(" A supervised Factory run loads only skills in the project's own .claude/skills, so %s %s not seated there.",
			strings.Join(unattended, ", "), plural(len(unattended), "is", "are"))
	}
	if len(said) == 0 {
		return []Row{row(id, title, OK, detail, "")}
	}
	return []Row{row(id, title, Warn, strings.Join(said, " ")+" "+detail,
		"Install each missing skill in the project's .claude/skills, or correct the seat under review.extra_seats in .factory/config.json.")}
}
