package audit

import (
	"context"
	"flag"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"mach/internal/cli"
	"mach/internal/config"
	"mach/internal/gitx"
	"mach/internal/refusal"
	"mach/internal/store"
	"mach/internal/work"
)

// Refusal codes of the audit station.
const (
	CodeBronze      = "audit-bronze"   // the repository is Bronze: autonomous work is blocked until it is hardened
	CodeNotGold     = "audit-not-gold" // --strict, and the tier is not Gold
	CodeMissing     = "audit-missing"  // there is no readable report
	CodeStale       = "audit-stale"    // the report must run again (the reason says why)
	CodeBadSettings = "settings-unreadable"
)

// GateResult is whether autonomous work may proceed, from the last report.
type GateResult struct {
	Allowed             bool    `json:"allowed"`
	Tier                *string `json:"tier"`
	Score               *int    `json:"score,omitzero"`
	HumanReviewRequired bool    `json:"human_review_required"`
	Reason              string  `json:"reason"`
	Note                string  `json:"note,omitzero"`
}

func (g *GateResult) Words() string {
	if g.Note != "" {
		return g.Reason + " " + g.Note
	}
	return g.Reason
}

// Gate says whether autonomous work may proceed, judged by the one rule the build's start and the routing sheet use
// (work.JudgeAudit). maxAge is the oldest report accepted, in days; nil for audit.max_age_days. It refuses when there
// is no report, when it must run again, and when the repository is Bronze; on Silver a person must review before merge.
func Gate(ctx context.Context, project string, cfg *config.Config, now time.Time, maxAge *float64) (*GateResult, error) {
	var raw work.AuditReport
	if err := store.Read(ReportFile(project), &raw); err != nil {
		return nil, refusal.New(CodeMissing, "There is no readable audit report.").Then("Run the audit first: mach audit run.")
	}
	var due *work.AuditDue
	var d work.AuditDue
	if store.Read(filepath.Join(store.In(project).Factory(), "audit-due.json"), &d) == nil {
		due = &d
	}
	limit := work.MaxAgeDays(cfg)
	if maxAge != nil {
		limit = *maxAge
	}
	head, _ := gitx.At(project).Out(ctx, "rev-parse", "HEAD")
	judged := work.JudgeAudit(&raw, head, due, limit, now)
	full := ReadReport(project)
	result := &GateResult{Tier: raw.ReadinessTier, HumanReviewRequired: work.Val(raw.ReadinessTier) == "Silver"}
	if full != nil {
		result.Score = &full.ReadinessScore
	}
	switch judged.State {
	case "stale", "missing":
		return nil, refusal.New(CodeStale, judged.Reason).Then("Run the audit again: mach audit run.")
	case "bronze":
		var blockers []string
		if full != nil {
			blockers = full.Blockers
		}
		return nil, refusal.New(CodeBronze, strings.TrimSpace("The repository is Bronze: autonomous work is blocked until it is hardened. "+strings.Join(blockers, " "))).
			Then("Harden the repository (the report's recommendations say how), then run the audit again: mach audit run.")
	}
	result.Allowed = true
	result.Reason = "Full autonomy."
	if work.Val(raw.ReadinessTier) != "Gold" {
		result.Reason = "Autonomous build is allowed, but a person must review before merge."
	}
	result.Note = judged.Note
	return result, nil
}

type runFlags struct {
	strict, fix, noRun *bool
	clean              *bool
	build, test, lint  *string
}

// Commands is the audit station's commands: `mach audit run` and `mach audit gate`.
func Commands() []*cli.Command {
	return []*cli.Command{{Name: "audit", Summary: "whether the repository is ready for autonomous agents", Sub: []*cli.Command{
		{Name: "run", Summary: "audit the repository and write .factory/audit-report.json",
			Flags: func(fs *flag.FlagSet) any {
				return &runFlags{strict: fs.Bool("strict", false, "refuse unless the tier is Gold"),
					fix:   fs.Bool("fix", false, "create a missing .gitignore before auditing"),
					noRun: fs.Bool("no-run", false, "inspect only; do not run the build, tests or linter (their checks score 0)"),
					clean: fs.Bool("clean-checkout", false, "run the build, tests and linter in a clean checkout of what is committed, not in the project's own folder"),
					build: fs.String("build-cmd", "", "the build command to use instead of the one found"),
					test:  fs.String("test-cmd", "", "the test command to use instead of the one found"),
					lint:  fs.String("lint-cmd", "", "the lint command to use instead of the one found")}
			},
			Run: runCommand},
		{Name: "gate", Summary: "say whether autonomous work may proceed, from the last report",
			Flags: func(fs *flag.FlagSet) any {
				return fs.Float64("max-age-days", -1, "the oldest report accepted (default: audit.max_age_days)")
			},
			Run: func(c *cli.Call) (any, error) {
				cfg, err := config.Load(c.Project)
				if err != nil {
					return nil, settingsRefusal(err)
				}
				var maxAge *float64
				if v := *c.Flags.(*float64); v >= 0 {
					maxAge = &v
				}
				return Gate(c, c.Project, cfg, c.Now(), maxAge)
			}},
	}}}
}

func settingsRefusal(err error) error {
	return refusal.New(CodeBadSettings, fmt.Sprintf("The project's settings cannot be read: %v.", err)).Then("Correct .factory/config.json, then run the audit again.")
}

func runCommand(c *cli.Call) (any, error) {
	f := c.Flags.(*runFlags)
	cfg, err := config.Load(c.Project)
	if err != nil {
		return nil, settingsRefusal(err)
	}
	opts := Options{Fix: *f.fix, NoRun: *f.noRun, Clean: *f.clean, Given: map[string]string{"build": *f.build, "test": *f.test, "lint": *f.lint}}
	report, err := Run(c, c.Project, cfg, opts, c.Environ, work.EnvOf(c))
	if err != nil {
		return nil, err
	}
	refuse := func(code, message string) (any, error) {
		if !c.Out.JSON {
			c.Out.Note("%s", report.Words()) // the scorecard, for the person, before the refusal
		}
		return nil, refusal.New(code, message).Then("The report is at .factory/audit-report.json; its recommendations say what to fix first.")
	}
	switch {
	case report.ReadinessTier == "Bronze":
		return refuse(CodeBronze, fmt.Sprintf("The repository is Bronze (%d of 100), so autonomous work is blocked until it is hardened. %s",
			report.ReadinessScore, strings.Join(report.Blockers, " ")))
	case *f.strict && report.ReadinessTier != "Gold":
		return refuse(CodeNotGold, fmt.Sprintf("The repository is %s (%d of 100), not Gold, and --strict asks for Gold.", report.ReadinessTier, report.ReadinessScore))
	}
	return report, nil
}
