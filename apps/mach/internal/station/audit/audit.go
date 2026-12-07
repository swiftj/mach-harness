// Package audit is the readiness audit: is this repository fit for autonomous agents to work in? It inspects the
// repository across five pillars, runs its build, tests and linter, scores it out of 100, gives it a tier and writes
// .factory/audit-report.json, which the build's start and the routing sheet judge with work.Audit. It also reads the
// project's commands for flags that make every run start from nothing (slow commands), which the doctor shows too.
//
//	Gold   90-100  full autonomy
//	Silver 70-89   autonomous build, a person must review before merge
//	Bronze  <70    blocked until the repository is hardened
//
// A build or test suite that fails, is missing, or could not be run makes the tier Bronze whatever the score, because
// agents cannot tell their own breakage from breakage that was already there. The audit runs the project's own
// commands, which execute the project's code.
package audit

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"mach/internal/commandenv"
	"mach/internal/config"
	"mach/internal/gitx"
	"mach/internal/store"
	"mach/internal/work"
)

var pipelineStatus = map[string]string{"Gold": "APPROVED", "Silver": "APPROVED_WITH_HUMAN_REVIEW", "Bronze": "BLOCKED"}

// Options are what a person may ask of one audit.
type Options struct {
	Fix   bool              // create a missing .gitignore first
	NoRun bool              // inspect only: the build, tests and linter are not run, and their checks are unknown
	Clean bool              // run the commands in a clean checkout of what is committed, not in the project's own folder
	Given map[string]string // a command by kind ("build", "test", "lint") to use instead of the one found
}

// TierFor is the tier of a score: Bronze whenever there is a blocker, else by the project's thresholds.
func TierFor(score int, blockers []string, cfg *config.Config) string {
	switch {
	case len(blockers) > 0:
		return "Bronze"
	case score >= cfg.Audit.Gold:
		return "Gold"
	case score >= cfg.Audit.Silver:
		return "Silver"
	}
	return "Bronze"
}

// Run audits the project and writes its report. environ is the person's environment for the project's commands;
// env is the clock and environment the lifecycle records are made with.
func Run(ctx context.Context, project string, cfg *config.Config, opts Options, environ []string, env work.Env) (*Report, error) {
	r := inspect(ctx, project, cfg)
	var fixed []string
	if opts.Fix {
		made, err := r.fixGitignore()
		if err != nil {
			return nil, err
		}
		if made != "" {
			fixed = append(fixed, made)
			r = inspect(ctx, project, cfg)
		}
	}
	var dirty []string
	if r.isGit {
		// The factory's own working files (tickets, reports, installed skills) change as stations run; they are not project work.
		lines, _ := gitx.At(project).Lines(ctx, "-c", "core.quotepath=off", "status", "--porcelain")
		for _, line := range lines {
			if len(line) < 4 {
				continue
			}
			name := strings.Trim(strings.TrimSpace(line[3:]), `"`)
			if !strings.HasPrefix(name, ".factory/") && !strings.HasPrefix(name, ".claude/") {
				dirty = append(dirty, name)
			}
		}
	}
	limits := commandLimits(cfg)
	commandEnv := commandenv.New(project, environ, env.Now)
	found := r.detect(opts.Given)
	// The commands run in the project's own folder as it is, unless the person asked for a clean checkout: only what
	// is committed, made for this run and removed after it.
	runIn, cleanNote := r, ""
	if opts.Clean && !opts.NoRun {
		dir, remove, err := cleanCheckout(ctx, project, headOf(r))
		if err != nil {
			cleanNote = fmt.Sprintf("A clean checkout could not be made (%v), so the commands ran in the project's own folder.", err)
		} else {
			defer remove()
			in := *r
			in.project = dir
			runIn = &in
			cleanNote = fmt.Sprintf("As asked (--clean-checkout), the build, test and lint commands ran in a clean checkout of commit %s: only what is "+
				"committed, with nothing that is installed or left in the project's own folder.", cut(headOf(r), 12))
			if setup := strings.TrimSpace(auditCommands(cfg)["setup"]); setup != "" {
				if ran := execute(ctx, runIn, commandEnv, "setup", setupCommand(setup), 1800, false); ran.Status != "pass" {
					cleanNote += fmt.Sprintf(" The setup command (%s) did not pass there (%s), so what the commands need may be missing: %s", setup, ran.Status,
						strings.Join(strings.Fields(tail(ran.OutputTail, 300)), " "))
				}
			} else {
				cleanNote += " No setup command is set (audit.commands.setup in .factory/config.json), so a project whose tests need installed " +
					"packages will fail there for want of them."
			}
		}
	}
	runs := map[string]CommandRun{}
	for _, kind := range Kinds {
		runs[kind] = execute(ctx, runIn, commandEnv, kind, found[kind], limits[kind], opts.NoRun)
	}
	c := r.score(ctx, runs, dirty, r.isGit)

	report := &Report{Timestamp: store.Stamp(env.Now()), Repository: filepath.Base(project), Head: r.head, Stacks: r.stacks, Blockers: c.blockers,
		Pillars: map[string]Pillar{}, Checks: c.checks, Commands: runs, Fixed: fixed}
	for _, p := range Pillars {
		pillar := Pillar{Max: p.Weight}
		var failing []string
		for _, check := range c.checks {
			if check.Pillar == p.Key {
				pillar.Score += check.Score
				if check.Status != "pass" {
					failing = append(failing, check.Check)
				}
			}
		}
		switch {
		case pillar.Score == p.Weight:
			pillar.Status = "pass"
		case float64(pillar.Score) >= float64(p.Weight)*0.6:
			pillar.Status = "warning"
		default:
			pillar.Status = "fail"
		}
		pillar.Note = strings.Join(failing, "; ")
		report.Pillars[p.Key] = pillar
		report.ReadinessScore += pillar.Score
	}
	report.ReadinessTier = TierFor(report.ReadinessScore, report.Blockers, cfg)
	report.PipelineStatus = pipelineStatus[report.ReadinessTier]
	report.HumanReviewRequired = report.ReadinessTier == "Silver"
	for _, check := range c.checks {
		if check.Status == "unknown" {
			report.Unverified = append(report.Unverified, check.Check)
		}
	}
	ordered := slices.Clone(c.checks)
	slices.SortStableFunc(ordered, func(a, b Check) int { return (a.Score - a.Max) - (b.Score - b.Max) })
	for _, check := range ordered {
		if check.Fix != "" {
			report.Recommendations = append(report.Recommendations, fmt.Sprintf("%s (+%d)", check.Fix, check.Max-check.Score))
		}
	}

	report.Notes = adrNotes(ctx, project, cfg)
	if ports := r.fixedPorts(); len(ports) > 0 {
		report.FixedPorts = ports
		report.Notes = append(report.Notes, portNote(ports))
	}
	commands := map[string]string{}
	for kind, f := range found {
		commands[kind] = f.command
	}
	for _, s := range ForProject(project, commands) { // advice only: never a check, so neither the score nor the tier moves
		report.SlowCommands = append(report.SlowCommands, SlowEntry{Kind: s.Kind, Command: s.Command, Flag: s.Flag, Tool: s.Tool, Line: s.Line,
			Where: s.Where, Instead: s.Instead})
		report.Notes = append(report.Notes, s.Says+" This note does not change the score.")
	}
	// A package cache MACH pointed elsewhere, and a refused network: said once, first in the notes.
	report.Caches = commandEnv.Moved()
	first := commandEnv.Notices()
	for _, kind := range Kinds {
		if runs[kind].Hint != "" {
			first = append(first, runs[kind].Hint)
		}
	}
	if cleanNote != "" {
		first = append(first, cleanNote)
	}
	report.Notes = append(append(first, failureNotes(runs, dirty, opts.Clean)...), report.Notes...)
	for _, list := range []*[]string{&report.Stacks, &report.Blockers, &report.Unverified, &report.Recommendations, &report.Fixed, &report.Notes} {
		if *list == nil {
			*list = []string{}
		}
	}
	if err := store.Write(ReportFile(project), report); err != nil {
		return nil, fmt.Errorf("writing the audit report: %w", err)
	}
	recordInTickets(project, report, env)
	return report, nil
}

// recordInTickets records the audit in each ticket waiting on it (stage planned): the audit is repository-wide, so its
// lifecycle records go to every ticket it decides for. Never fails.
func recordInTickets(project string, report *Report, env work.Env) {
	tickets, err := work.List(project, env)
	if err != nil {
		return
	}
	tier := strings.ToLower(report.ReadinessTier)
	outcome := "refuse"
	if report.ReadinessTier == "Gold" || report.ReadinessTier == "Silver" {
		outcome = "pass"
	}
	for _, t := range tickets {
		cell, err := t.Cell()
		if err != nil || cell.Stage != work.Planned {
			continue
		}
		head := any(nil)
		if report.Head != nil {
			head = work.Short(*report.Head)
		}
		log := t.Log()
		log.Enter("audit", map[string]any{"stage": "planned", "head": head})
		log.Gate("audit", "audit.readiness", outcome, &tier, false, map[string]any{"score": report.ReadinessScore, "blockers": len(report.Blockers)})
		log.Exit("audit", map[string]any{"outcome": tier, "stage": "planned"})
	}
}

// Words is the scorecard, for a person.
func (r *Report) Words() string {
	var b strings.Builder
	fmt.Fprintf(&b, "MACH readiness: %d/100  %s  (%s)   %s\n", r.ReadinessScore, r.ReadinessTier, r.PipelineStatus, r.Repository)
	marks := map[string]string{"pass": "ok  ", "warning": "part", "fail": "FAIL", "unknown": "??  "}
	for _, p := range Pillars {
		fmt.Fprintf(&b, "\n  %s: %d/%d\n", p.Title, r.Pillars[p.Key].Score, p.Weight)
		for _, c := range r.Checks {
			if c.Pillar == p.Key {
				fmt.Fprintf(&b, "    %s %2d/%-2d %s: %s\n", marks[c.Status], c.Score, c.Max, c.Check, c.Note)
			}
		}
	}
	for _, blocker := range r.Blockers {
		fmt.Fprintf(&b, "\n  BLOCKER: %s The tier is Bronze until this is fixed, whatever the score.\n", blocker)
	}
	if len(r.Recommendations) > 0 {
		b.WriteString("\n  To improve, most valuable first:\n")
		for _, line := range r.Recommendations[:min(8, len(r.Recommendations))] {
			fmt.Fprintf(&b, "    - %s\n", line)
		}
	}
	for _, line := range r.Fixed {
		fmt.Fprintf(&b, "\n  Fixed: %s\n", line)
	}
	for _, line := range r.Notes {
		fmt.Fprintf(&b, "\n  Note: %s\n", line)
	}
	b.WriteString("\n  Report: .factory/audit-report.json")
	return b.String()
}
