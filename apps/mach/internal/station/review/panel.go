package review

import (
	"encoding/json/jsontext"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"mach/internal/config"
	"mach/internal/scan"
	"mach/internal/store"
)

// Roles are the seats a panel can have, and what each one looks at.
var Roles = map[string]string{
	"architecture": "Architecture: layering, contracts, dead code, size and shape of the change.",
	"security":     "Security and performance: input handling, secrets, permissions, resource use, failure behavior.",
	"product":      "Product: the spec's requirements, messages and side effects, checked against the evidence.",
	"general":      "General: one reviewer covering architecture, security and product for a low-risk change.",
}

var threeSeats = []string{"architecture", "security", "product"}

// panelRule is what a risk tier asks of review.
type panelRule struct {
	reviewers, approvals int
	human                bool
}

// The tiers' own rules, before a project's settings change them.
var tiers = map[string]panelRule{
	"High":   {reviewers: 3, approvals: 3, human: true},
	"Medium": {reviewers: 3, approvals: 2},
	"Low":    {reviewers: 1, approvals: 1},
}

// tierOrder is lowest first, for the security-scan floor.
var tierOrder = []string{"Low", "Medium", "High"}

const (
	// TuningLabel marks a ticket that tunes the factory's own rules: a unanimous panel on the strongest model decides it,
	// with no person, provided it changes only the rule files.
	TuningLabel = "factory-tuning"
	// MaxLoops is how many judging rounds a ticket has unless review.max_loops says otherwise (work.MaxLoops reads it).
	MaxLoops = 3
)

// What a ticket that tunes the factory's own rules may change without a person: the rule files, and its own spec and
// tests.
var tuningFiles = regexp.MustCompile(`^(REVIEW|CLAUDE|AGENTS)\.md$|(^|/)SKILL\.md$|(^|/)skills/[^/]+/references/[^/]+$|^specs/slices/[^/]+\.md$` +
	`|(^|/)(tests?|__tests__|spec)/|(^|/)(test_[^/]+|[^/]+_test\.[A-Za-z]+|[^/]+\.(test|spec)\.[A-Za-z]+)$`)

// TuningFile reports whether a factory-tuning ticket may change this file without a person.
func TuningFile(name string) bool { return tuningFiles.MatchString(name) }

// Files that running a build or test suite leaves behind: never part of a change, so the gates ignore them even when
// the project forgot to ignore them.
var byproduct = regexp.MustCompile(`(^|/)(__pycache__|\.pytest_cache|\.mypy_cache|\.ruff_cache|\.tox|\.nox|htmlcov|\.hypothesis|node_modules|\.gradle|\.next|\.turbo|coverage)(/|$)` +
	`|\.py[co]$|(^|/)\.coverage(\..*)?$|(^|/)\.DS_Store$|\.egg-info(/|$)|\.tsbuildinfo$`)

// rules is the panel a round seats, and what it takes to pass.
type rules struct {
	reviewers, approvals int
	human                bool
	panel                []Seat
}

func seats(roles []string, model string) []Seat {
	out := make([]Seat, 0, len(roles))
	for _, role := range roles {
		out = append(out, Seat{Role: role, Focus: Roles[role], Model: model})
	}
	return out
}

// strongModel is models.contracts, the strongest tier's model.
func strongModel(cfg *config.Config) string {
	if m := strings.TrimSpace(cfg.Models.Contracts); m != "" {
		return cfg.Models.Contracts
	}
	return config.Default().Models.Contracts
}

// seatModel is a Low or Medium seat's model: models.review, else Sonnet. Never models.build, which is the builder's
// (0.38.0 moved the builder to Opus and the seats stayed where they were).
func seatModel(cfg *config.Config) string {
	if model := strings.TrimSpace(cfg.Models.Review); model != "" {
		return model
	}
	return config.Default().Models.Review
}

// panelFor is the panel a tier seats, with the project's settings (review.<tier>) applied.
func panelFor(cfg *config.Config, risk string, tuning bool) rules {
	if tuning {
		return rules{reviewers: 3, approvals: 3, panel: seats(threeSeats, strongModel(cfg))}
	}
	base := tiers[risk]
	level := cfg.Review.Level(risk)
	if level.Reviewers > 0 {
		base.reviewers = level.Reviewers
	}
	if level.Approvals > 0 {
		base.approvals = level.Approvals
	}
	base.human = level.HumanApproval
	r := rules{reviewers: 1, approvals: base.approvals, human: base.human}
	if base.reviewers >= 2 {
		r.reviewers = 3 // a panel is three seats or one
	}
	r.approvals = min(r.approvals, r.reviewers)
	model := seatModel(cfg)
	if risk == "High" {
		model = strongModel(cfg)
	}
	if r.reviewers == 3 {
		r.panel = seats(threeSeats, model)
	} else {
		r.panel = seats([]string{"general"}, model)
	}
	return r
}

// strengthenForScan: a change the security scan flagged (a secret candidate, an added or changed runtime dependency)
// always has a security seat on the contracts tier's model. A panel without one becomes the three-seat panel with
// Medium's threshold; a person's approval stays required wherever it already was. It only ever strengthens review.
// Returns what changed, in plain words.
func strengthenForScan(cfg *config.Config, r *rules, risk string) []string {
	changes := []string{}
	if !slices.ContainsFunc(r.panel, func(s Seat) bool { return s.Role == "security" }) {
		medium := panelFor(cfg, "Medium", false)
		mediumApprovals := 2
		if medium.reviewers == 3 {
			mediumApprovals = medium.approvals
		}
		approvals := min(3, max(2, r.approvals, mediumApprovals))
		model := seatModel(cfg)
		if len(r.panel) > 0 {
			model = r.panel[0].Model
		}
		r.reviewers, r.approvals, r.human = 3, approvals, r.human || medium.human
		r.panel = seats(threeSeats, model)
		changes = append(changes, fmt.Sprintf("The security scan flagged this change, so it is reviewed by three seats with %d approvals needed "+
			"instead of the %s-risk panel, which has no security seat.", approvals, risk))
	}
	strong := strongModel(cfg)
	for i := range r.panel {
		if r.panel[i].Role == "security" && r.panel[i].Model != strong {
			r.panel[i].Model = strong
			changes = append(changes, fmt.Sprintf("The security scan flagged this change, so the security seat runs on the contracts tier's model (%s).", strong))
		}
	}
	return changes
}

// seatExtras seats the project's own seats that sit on this tier (review.extra_seats, 0.52.0), after MACH's own, on
// MACH's seats' model unless a seat names its own. A counting seat raises the reviewers and the approvals needed by one
// each, so its reject is felt; an advisory seat changes neither. A seat that cannot be seated is said in one sentence
// with what to do, and the round goes ahead without it: never a refusal. home is the person's home folder, "" when not
// known.
// supervised: inside a supervised Factory run, which loads only skills in the project's own .claude/skills (copied into
// its plugin), so a seat whose skill is elsewhere is not seated there.
func seatExtras(cfg *config.Config, risk, project, home string, supervised bool, r *rules) []string {
	ok, said := cfg.Review.Seats()
	if _, problems, err := config.Read(project); err == nil {
		for _, p := range problems {
			if p.Setting == "review.extra_seats" || strings.HasPrefix(p.Setting, "review.extra_seats.") {
				said = append(said, "The project's own review seats are not seated: "+p.Sentence())
			}
		}
	}
	model := seatModel(cfg)
	if len(r.panel) > 0 {
		model = r.panel[0].Model
	}
	for _, s := range ok {
		if !s.Sits(risk) {
			continue
		}
		where, found := config.FindSkill(project, home, s)
		if !found {
			said = append(said, fmt.Sprintf("The project's review seat '%s' is not seated: its skill '%s' is not installed in this project's "+
				".claude/skills or in your own ~/.claude/skills. Install the skill, or correct its name under review.extra_seats in .factory/config.json.",
				s.Name, s.Skill))
			continue
		}
		if supervised && !config.InProject(project, where) {
			said = append(said, fmt.Sprintf("The project's review seat '%s' is not seated in this supervised Factory run: its skill '%s' is not in the "+
				"project's own .claude/skills, and a supervised run loads only those. Install the skill there to have the seat sit on unattended runs.",
				s.Name, s.Skill))
			continue
		}
		m := model
		if s.Model != "" {
			m = s.Model
		}
		r.panel = append(r.panel, Seat{Role: s.Name, Focus: "The project's own review, the way its skill " + s.Skill + " says.", Model: m,
			Skill: s.Skill, Extra: true, Advisory: !s.Counts})
		if s.Counts {
			r.reviewers++
			r.approvals++
		}
	}
	return said
}

// holdRiskFloor is the tier a security-scan ticket is reviewed at: never below the floor its labels set (grooming
// raised the ticket's tier already; this holds a tier groomed before the rule, or changed by hand). The floor that was
// applied, or nil.
func holdRiskFloor(labels []string, risk string) (string, *floorNote) {
	floor := scan.RiskFloor(labels)
	if floor == "" || slices.Index(tierOrder, risk) >= slices.Index(tierOrder, floor) {
		return risk, nil
	}
	return floor, &floorNote{From: risk, To: floor, Why: scan.FloorWhy[floor]}
}

type floorNote struct{ From, To, Why string }

var (
	frontMatter = regexp.MustCompile(`(?s)^---\n(.*?)\n---`)
	labelsLine  = regexp.MustCompile(`(?m)^labels:\s*(.*)$`)
	labelItem   = regexp.MustCompile(`"([^"]*)"|([^\s,\[\]"]+)`)
)

// ticketLabels are the ticket's labels: from the inbox record a tracker left, and from a local ticket's front matter.
func ticketLabels(project, id string) []string {
	var labels []string
	var inbox struct {
		Labels []jsontext.Value `json:"labels"`
	}
	if store.Read(filepath.Join(store.In(project).Factory(), "inbox", id+".json"), &inbox) == nil {
		for _, raw := range inbox.Labels {
			var s string
			if store.Unmarshal(raw, &s) == nil {
				labels = append(labels, s)
			}
		}
	}
	if data, err := os.ReadFile(filepath.Join(store.In(project).Factory(), "tickets", id+".md")); err == nil {
		if front := frontMatter.FindStringSubmatch(string(data)); front != nil {
			if line := labelsLine.FindStringSubmatch(front[1]); line != nil {
				for _, m := range labelItem.FindAllStringSubmatch(line[1], -1) {
					labels = append(labels, m[1]+m[2])
				}
			}
		}
	}
	return labels
}

func itoa(n int) string { return strconv.Itoa(n) }
