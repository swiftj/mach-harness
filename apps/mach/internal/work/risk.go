package work

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"mach/internal/cli"
	"mach/internal/refusal"
	"mach/internal/risk"
	"mach/internal/scan"
)

// A ticket's risk tier (0.50.0). Grooming sets it from intent.md, the plan may raise it, a security scan's label holds
// it up to a floor, and only a person lowers it (mach intent risk), with a reason on the record. cell.json's risk_reason
// says why the tier is what it is, with a stable code; risk_by_person keeps every person's decision. What a tier asks
// of review, of the build and of a small change does not change here.

// groomingRules are the codes intent.md's '- **Rule:**' line may name for a High tier: the rules of the risk package
// that a change, not a file, shows.
var groomingRules = []string{risk.CodeServerAuth, risk.CodeMoney, risk.CodeDatabaseSchema, risk.CodeContract, risk.CodeDataDeletion,
	risk.CodeClientToken, risk.CodeOAuthClient, risk.CodeSecurityHeaders, risk.CodeProjectPoint}

func groomingRule(code string) bool { return slices.Contains(groomingRules, code) }

// intentRisk is intent.md's '## Risk' reason and rule ("" for none given).
func intentRisk(path string) (reason, rule string) {
	text, err := readText(path)
	if err != nil {
		return "", ""
	}
	f := fields(markdownSections(text)["Risk"])
	return f["Reason"], strings.Trim(f["Rule"], "` ")
}

// settleRisk sets the tier grooming gave (tier) on the ticket, then a person's tier in force over it, else the security
// scan's floor; and records why in risk_reason. Changes cell in memory; the caller writes it. Returns the floor raise,
// as holdRiskFloor does, or nil.
func (s *station) settleRisk(t *Ticket, cell *Cell, tier string) *RiskFloor {
	cell.Risk = Str(tier)
	reason, rule := intentRisk(t.Path("intent.md"))
	code := risk.CodeGroomed
	if tier == risk.High && groomingRule(rule) {
		code = rule
	}
	why := &RiskReason{Tier: tier, Code: code, Reason: reason, SetBy: "grooming", At: t.Env.stamp()}
	if p := cell.PersonTier(); p != nil {
		if risk.Higher(tier, p.From) {
			// Grooming found more than the person saw when they decided: their tier gives way, and stays on record.
			cell.RiskByPerson[len(cell.RiskByPerson)-1].Lapsed = fmt.Sprintf("grooming set %s at %s, above the %s the person lowered", tier, t.Env.stamp(), p.From)
		} else {
			cell.Risk = Str(p.To)
			if cell.RiskFloor != nil && slices.Contains(slices.Collect(maps.Values(scan.FloorWhy)), cell.RiskFloor.Why) {
				cell.RiskFloor = nil // the person's word holds over the scan's floor
			}
			cell.RiskReason = personReason(p)
			return nil
		}
	}
	floored := s.holdRiskFloor(t, cell)
	if floored != nil {
		why = &RiskReason{Tier: floored.To, Code: risk.CodeScanFloor, Reason: floored.Why, SetBy: "scan-floor", At: t.Env.stamp()}
	}
	cell.RiskReason = why
	return floored
}

func personReason(p *PersonRisk) *RiskReason {
	return &RiskReason{Tier: p.To, Code: risk.CodePersonLower, Reason: fmt.Sprintf("%s set the tier from %s to %s: %s", p.By, p.From, p.To, p.Why),
		SetBy: "person", At: p.At}
}

// riskRule is the risk rule for this ticket's project: its facts, its settings, and the ticket's app type.
func (t *Ticket) riskRule(c cliContext, cell *Cell) (*risk.Project, error) {
	cfg, err := t.Config()
	if err != nil {
		return nil, err
	}
	return risk.For(c, t.Project, Val(cell.AppType), cfg), nil
}

// RiskWords is a ticket's tier and why, in one line for a person ("" when no tier is set yet).
func (c *Cell) RiskWords() string {
	tier := Val(c.Risk)
	if tier == "" {
		return ""
	}
	if c.RiskReason == nil || c.RiskReason.Tier != tier {
		return tier + " risk."
	}
	line := tier + " risk (" + c.RiskReason.Code + ")"
	if c.RiskReason.Reason != "" {
		line += ": " + c.RiskReason.Reason
	}
	if !strings.HasSuffix(line, ".") {
		line += "."
	}
	return line
}

const unattendedRisk = "A ticket's risk tier is set by a person only, never inside a supervised Factory execution: the Factory's own " +
	"agents may raise a tier and never lower it. A person decides it with /mach risk in conversation."

func (s *station) riskSet() verb {
	return verb{name: "risk", args: "<ticket> <High|Medium|Low>", ticket: true, quiet: true,
		summary: "a person sets the ticket's risk tier, lower than grooming or the plan set it if they judge so, with the reason on the record",
		flags:   viaFlags("by", "the name of the person who decided", "why", "why, in their own words"),
		run:     s.runRiskSet}
}

func (s *station) runRiskSet(c *cli.Call) (any, error) {
	if err := required(c, "by", "why"); err != nil {
		return nil, err
	}
	f := fl(c)
	t, err := At(c.Project, c.Arg(0), EnvOf(c))
	if err != nil {
		return nil, err
	}
	name, err := person(t.Env, f.str("by"), unattendedRisk)
	if err != nil {
		return nil, err
	}
	where, err := via(f.str("via"))
	if err != nil {
		return nil, err
	}
	tier := tierWord(c.Arg(1))
	if tier == "" {
		return nil, cli.Usagef("name the tier: mach intent risk %s <High|Medium|Low> --by \"<name>\" --why \"<reason>\"", t.ID)
	}
	why := words(f.str("why"))
	if len([]rune(why)) < 3 {
		return nil, refusal.New("why-missing", "--why must say, in the person's own words, why the tier is right. Nothing was recorded.")
	}
	if !t.Started() {
		return nil, noCell(t.ID)
	}
	var from string
	cell, err := t.Update(func(cell *Cell) error {
		from = Val(cell.Risk)
		switch {
		case from == "":
			return refusal.Newf("no-risk", "%s has no risk tier yet: grooming sets one when the spec is finalized. Nothing was recorded.", t.ID).
				Then("Finalize the spec first, then set the tier.")
		case cell.Stage.In(Finished...):
			return refusal.Newf("wrong-stage", "%s is '%s': nothing is left to review, so its tier changes nothing. Nothing was recorded.", t.ID, cell.Stage)
		case from == tier:
			return refusal.Newf("risk-unchanged", "%s is already %s risk. Nothing was recorded.", t.ID, tier)
		}
		p := PersonRisk{From: from, To: tier, By: cut(name, 80), At: t.Env.stamp(), Why: cut(why, amendmentWordsMax), Via: where}
		cell.RiskByPerson = append(cell.RiskByPerson, p)
		cell.Risk = Str(tier)
		cell.RiskReason = personReason(&p)
		if cell.RiskFloor != nil && slices.Contains(slices.Collect(maps.Values(scan.FloorWhy)), cell.RiskFloor.Why) {
			cell.RiskFloor = nil
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	now := fmt.Sprintf("%s's word is recorded: %s is %s risk now (it was %s). Review asks what %s risk asks from its next round.", cell.PersonTier().By, t.ID, tier, from, tier)
	if cell.Stage.In(AwaitingHuman, Approved, PROpen) {
		now += " A review round already decided keeps the tier it was decided at."
	}
	return answer(map[string]any{"status": "RECORDED", "ticket_id": t.ID, "risk": tier, "from": from, "risk_reason": cell.RiskReason,
		"risk_by_person": cell.RiskByPerson, "now": now}), nil
}

// planLowerProblem is the plan check's problem with a plan that sets a tier below the ticket's.
func planLowerProblem(cell *Cell, planned string) string {
	if p := cell.PersonTier(); p != nil {
		return fmt.Sprintf("'Risk tier' is %s but %s set the tier to %s (%s); a plan may raise the tier, never lower it", planned, p.By, p.To, p.Why)
	}
	return fmt.Sprintf("'Risk tier' is %s but intent.md says %s; a plan may raise the tier, never lower it. Only a person lowers it (mach intent risk)",
		planned, Val(cell.Risk))
}

// planTier is the tier a checked plan leaves on the ticket: the plan's, unless a person's tier is in force and the plan
// asks for no more than the tier the person lowered it from, which they have already judged.
func planTier(cell *Cell, planned string) string {
	if p := cell.PersonTier(); p != nil && !risk.Higher(planned, p.From) {
		return p.To
	}
	return planned
}

// riskContract reports whether a contract the plan lists counts for risk: a contract others build against by the risk
// rule (a .d.ts only when its package publishes it).
func (t *Ticket) riskContract(c cliContext, cell *Cell, item string) bool {
	rule, err := t.riskRule(c, cell)
	if err != nil {
		return true // settings that cannot be read leave the stricter answer
	}
	return risk.Contract(item, rule.Facts.PublishedTypes)
}

// highFiles is each file the plan touches that the risk rule makes High, with its code and why.
func (t *Ticket) highFiles(c cliContext, appType string, files []string) []HighRiskFile {
	cfg, err := t.Config()
	if err != nil {
		return nil
	}
	rule := risk.For(c, t.Project, appType, cfg)
	return JudgeFiles(files, rule.File)
}

// JudgeFiles is each file that the judge (the risk rule) makes High, once each, with its code and why.
func JudgeFiles(files []string, judge func(file string) risk.Judgement) []HighRiskFile {
	var high []HighRiskFile
	seen := map[string]bool{}
	for _, name := range files {
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		if j := judge(name); j.Tier == risk.High {
			high = append(high, HighRiskFile{File: name, Why: j.Reason, Code: j.Code})
		}
	}
	return high
}

// recordPlanRisk sets the tier a checked plan leaves (tier, from planTier; planned is what plan.md says) on fresh, and
// why: a person's tier that held, else the first High file of the plan where the tier is High and no rule named one
// yet, else the plan's own raise. A plan that raises above what a person lowered the tier from lapses their decision.
func (t *Ticket) recordPlanRisk(fresh *Cell, planned, tier string, high []HighRiskFile) {
	before := Val(fresh.Risk)
	fresh.Risk = Str(tier)
	if p := fresh.PersonTier(); p != nil {
		if tier == p.To {
			fresh.RiskReason = personReason(p)
			return
		}
		fresh.RiskByPerson[len(fresh.RiskByPerson)-1].Lapsed = fmt.Sprintf("the plan set %s at %s, above the %s the person lowered", planned, t.Env.stamp(), p.From)
	}
	vague := fresh.RiskReason == nil || fresh.RiskReason.Tier != tier || fresh.RiskReason.Code == risk.CodeGroomed || fresh.RiskReason.Code == risk.CodePlanned
	switch {
	case tier == risk.High && vague && len(high) > 0:
		fresh.RiskReason = &RiskReason{Tier: tier, Code: high[0].Code, Reason: high[0].Why, SetBy: "plan", File: high[0].File, At: t.Env.stamp()}
	case tier != before:
		fresh.RiskReason = &RiskReason{Tier: tier, Code: risk.CodePlanned, Reason: fmt.Sprintf("The plan set the tier to %s, above the %s grooming gave.", tier, before),
			SetBy: "plan", At: t.Env.stamp()}
	}
}

// tierWord is a tier as a person may type it (high, HIGH, High), or "" for none.
func tierWord(s string) string {
	for _, tier := range risk.Tiers {
		if strings.EqualFold(strings.TrimSpace(s), tier) {
			return tier
		}
	}
	return ""
}
