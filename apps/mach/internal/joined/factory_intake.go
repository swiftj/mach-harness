package joined

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"os"
	"time"

	"mach/internal/cli"
	"mach/internal/factory/belt"
	"mach/internal/factory/decide"
	"mach/internal/factory/doctor/apps"
	"mach/internal/factory/intake"
	"mach/internal/factory/intake/baseline"
	"mach/internal/issues"
	"mach/internal/work"
)

// intakeNeeds is intake's needs, joined: the belt's next step and its answers about who drives, the intent station's
// check, open and finalize, the supervisor's hand-over, decide's list, and the doctor's app replacement.
func (f *Factory) intakeNeeds() *intake.Needs {
	return &intake.Needs{
		Tickets: f.tickets,
		NextStep: func(ctx context.Context, project, ticket string, headless bool) intake.Step {
			s, err := f.Belt.Next(callAt(ctx, project), ticket, headless)
			if err != nil || s == nil {
				return intake.Step{}
			}
			return intake.Step{Action: s.Action, Stop: s.Stop, Needs: s.NeedsOf(), Reason: s.Reason, Stage: s.StageOf()}
		},
		CheckIntent: work.CheckIntent,
		OpenTicket:  f.openTicket,
		Finalize: func(c *cli.Call, ticket, specRelative, fromStudio string) error {
			_, err := f.intent(c, "finalize", ticket, "--spec", specRelative, "--from-studio", fromStudio)
			return err
		},
		HandOver: f.handOver,
		NeedsYou: f.needsYou,
		FreshRounds: func(c *cli.Call, tickets []string, start string) intake.Fresh {
			done, err := f.Belt.StartAfresh(c, tickets, "terminal", start)
			if err != nil {
				return intake.Fresh{}
			}
			return intake.Fresh{Said: done.Said, Reset: done.Reset, CarriedOn: done.CarriedOn,
				Words: func(carrying map[string]string) []string { return belt.FreshWords(done, carrying) }}
		},
		ExecutionScope: f.Belt.Scope,
		StoppedHolders: f.Belt.StoppedHolders,
		BeltPlace:      f.Belt.Place,
		PersonDriving:  f.Belt.PersonDriving,
		OutdatedApps:   f.outdatedApps,
		Workflow:       "mach:belt",
		RunSkill:       belt.Skill("run"),
	}
}

// baselineNeeds is the ADR baseline's needs, joined: the tickets the belt holds at the baseline stop.
func (f *Factory) baselineNeeds() *baseline.Needs {
	return &baseline.Needs{
		// 0.38.1: run.py tickets_waiting_for_baseline: every ticket with a cell whose next step, for a person, waits for
		// the ADR baseline.
		WaitingForBaseline: func(c *cli.Call) []string {
			out := []string{}
			for _, ticket := range intake.LineTickets(c.Project) {
				if s, err := f.Belt.Next(c, ticket, false); err == nil && s != nil && s.NeedsOf() == "adr-baseline" {
					out = append(out, ticket)
				}
			}
			return out
		},
	}
}

// intent runs one command of the intent station, `mach intent <verb> <args>`, in this process, as 0.38.1's intake ran
// cell.py: the real station, joined as the command tree joins it.
func (f *Factory) intent(c *cli.Call, verb string, args ...string) (any, error) {
	return runIntent(f.tickets, c, verb, args...)
}

// runIntent is one intent command run in this process, the station joined to the ticket station tickets.
func runIntent(tickets *issues.Station, c *cli.Call, verb string, args ...string) (any, error) {
	run := decide.InTree(func() *cli.Command { return &cli.Command{Name: "mach", Sub: work.Commands(Intent(tickets))} })
	return run(c, append([]string{"intent", verb}, args...)...)
}

// openTicket is the intent station's open: the ticket's folder and working copy, made or found. Its answer names the
// working copy's folder and the ticket's intent.md.
func (f *Factory) openTicket(c *cli.Call, ticket, title, branch string) (string, string, error) {
	args := []string{ticket}
	if title != "" {
		args = append(args, "--title", title)
	}
	if branch != "" {
		args = append(args, "--branch", branch)
	}
	out, err := f.intent(c, "open", args...)
	if err != nil {
		return "", "", err
	}
	var described struct {
		Workdir    string `json:"workdir"`
		IntentPath string `json:"intent_path"`
	}
	data, err := json.Marshal(out)
	if err == nil {
		err = json.Unmarshal(data, &described)
	}
	if err != nil || described.Workdir == "" || described.IntentPath == "" {
		return "", "", fmt.Errorf("the intent station's open of %s did not name the ticket's working folder", ticket)
	}
	return described.Workdir, described.IntentPath, nil
}

// needsYou is decide's list of every ticket waiting for a person, each as `decide --json` gives it (0.38.1 run.py
// needs_you). A list decide cannot make is an empty one: pull goes on.
func (f *Factory) needsYou(c *cli.Call) []jsontext.Value {
	out := []jsontext.Value{}
	listing, err := decide.List(c, &f.Decide, nil, "")
	if err != nil || listing == nil {
		return out
	}
	for _, t := range listing.Tickets {
		if data, err := json.Marshal(t); err == nil {
			out = append(out, data)
		}
	}
	return out
}

// outdatedApps is a person's start replacing this project's browser apps that run an older release (0.38.1 run.py
// outdated_apps). It never fails the command that asked.
func (f *Factory) outdatedApps(c *cli.Call) []string {
	return apps.ReplaceOutdated(c, c.Project, c.Env, f.Doctor.Apps)
}

// callAt is the command a need asked with a context and a project runs in: the *cli.Call the part passed as its
// context (every part passes its command's call), for this project. A bare context, which no command passes, gets this
// process's environment and clock.
func callAt(ctx context.Context, project string) *cli.Call {
	if c, ok := ctx.(*cli.Call); ok && c != nil {
		if c.Project == project {
			return c
		}
		again := *c
		again.Project = project
		return &again
	}
	return &cli.Call{Context: ctx, Project: project, Env: os.Getenv, Environ: os.Environ(), Now: time.Now, Dir: project}
}
