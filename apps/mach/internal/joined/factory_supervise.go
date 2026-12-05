package joined

import (
	"context"
	"time"

	"mach/internal/cli"
	"mach/internal/config"
	"mach/internal/factory/belt"
	"mach/internal/factory/intake"
	"mach/internal/factory/intake/schedule"
	"mach/internal/factory/pickup"
	"mach/internal/factory/supervise"
	"mach/internal/factory/supervise/executor"
	"mach/internal/station/observe"
)

// superviseNeeds is the supervisor's needs, joined: the intake line it works through, the belt's next step, the
// schedule's rule beside running work, the cleanup station's observe count, decide's message channel, the managed
// settings, the pick-up rules, who holds a ticket's step, and what a person's start does to the line.
func (f *Factory) superviseNeeds() supervise.Needs {
	return supervise.Needs{
		Line: func(c *cli.Call) (supervise.Line, error) {
			l, err := f.line(c)
			if err != nil {
				return nil, err
			}
			return superviseLine{l}, nil
		},
		NextStep: func(ctx context.Context, project, ticket string) (supervise.Step, error) {
			s, err := f.Belt.Next(callAt(ctx, project), ticket, true)
			if err != nil || s == nil {
				return supervise.Step{}, err
			}
			return supervise.Step{Stage: s.StageOf(), Action: s.Action, Reason: s.Reason, Stop: s.Stop, Needs: s.NeedsOf(), Model: lineDeref(s.Model),
				ModelTier: s.ModelTier, ModelAsked: s.ModelAsked, ModelWhy: s.ModelWhy}, nil
		},
		HeldBeside: schedule.HeldBeside,
		ObserveDue: func(_ context.Context, project string) supervise.ObserveDue {
			cfg, err := config.Load(project)
			if err != nil {
				cfg = config.Default()
			}
			d := observe.Due(project, cfg)
			return supervise.ObserveDue{Due: d.Due, FinishedSinceLastPass: d.FinishedSinceLastPass, Every: d.Every}
		},
		Notifier: func(c *cli.Call) supervise.Notifier { return notifier{c: c, f: f} },
		SideloadSwitchedOff: func(getenv func(string) string) (string, string) {
			path, _ := executor.SideloadSwitchedOff(getenv, f.System.ManagedSettings)
			return path, executor.SideloadKey
		},
		NotTheWork: pickup.Classify,
		PickupWhy:  pickup.Because,
		SaidStopped: func(ticket, step, code, at string, now time.Time) string {
			return pickup.SaidStopped(ticket, step, code, at, belt.Skill("run"), now)
		},
		HeldByWorker: func(ctx context.Context, project, ticket string) string {
			return f.Belt.HeldByWorker(callAt(ctx, project), ticket)
		},
		AfterStart: f.afterStart,
		Tracker:    f.tickets.OpenCall,
	}
}

// afterStart is what a person's start or resume does to the line once it really happened (0.38.1 run.py cmd_factory):
// every ticket's rounds count from zero again, and one stopped for its rounds carries on (said to be carried on by the
// Factory only while a supervisor runs); the browser apps from an older release are replaced.
func (f *Factory) afterStart(c *cli.Call, running bool) (first, last []string, fields map[string]any) {
	fields = map[string]any{}
	if done, err := f.Belt.StartAfresh(c, intake.LineTickets(c.Project), "terminal", "factory"); err == nil && len(done.Reset) > 0 {
		carrying := map[string]string{}
		if running {
			for _, t := range done.CarriedOn {
				carrying[t] = "factory"
			}
		}
		first = belt.FreshWords(done, carrying)
		fields["fresh_rounds"] = map[string][]string{"reset": done.Reset, "carried_on": lineStrings(done.CarriedOn), "said": lineStrings(first)}
	}
	if replaced := f.outdatedApps(c); len(replaced) > 0 {
		last = replaced
		fields["apps_replaced"] = replaced
	}
	return first, last, fields
}

// notifier is decide's message channel for the project (decide/notify's Notifier), as the supervisor tells it a ticket
// waits. A stage the supervisor does not know ("") is none, as 0.38.1 sent None.
type notifier struct {
	c *cli.Call
	f *Factory
}

func (n notifier) Parked(ticket, stage, code string) {
	n.f.Decide.Notifier(n.c.Project).Parked(n.c, ticket, lineStr(stage), code)
}

func (n notifier) Wait(ticket, stage, needs string) {
	n.f.Decide.Notifier(n.c.Project).Wait(n.c, ticket, lineStr(stage), needs)
}

func (n notifier) Retry(stillWaiting func(ticket, stage string) bool) {
	n.f.Decide.Notifier(n.c.Project).Retry(n.c, func(ticket string, stage *string) bool { return stillWaiting(ticket, lineDeref(stage)) })
}
