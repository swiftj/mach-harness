package joined

import (
	"context"
	"path/filepath"

	"mach/internal/adr"
	"mach/internal/cli"
	"mach/internal/config"
	"mach/internal/factory/belt"
	"mach/internal/factory/decide"
	"mach/internal/factory/decide/explain"
	"mach/internal/factory/decide/loose"
	"mach/internal/factory/decide/timing"
	"mach/internal/factory/intake/baseline"
	"mach/internal/factory/intake/specs"
	"mach/internal/factory/supervise/executor"
	"mach/internal/issues/rules"
	"mach/internal/station/build"
	"mach/internal/station/review"
	"mach/internal/work"
)

// beltNeeds is the belt's needs, joined. Each calls the part that does the work when the belt asks, through f, so the
// parts made after the belt (intake, the supervisor, decide) are there by then.
func (f *Factory) beltNeeds() belt.Needs {
	return belt.Needs{
		Build:   build.New(Build()),
		Review:  review.New(Review()),
		Version: f.opts.Version,
		Program: f.opts.Self,

		AlreadyLanded: func(ctx context.Context, project, sliceID, specSHA256 string, refs []string) string {
			landed, err := specs.AlreadyLanded(ctx, project, sliceID, specSHA256, refs)
			if err != nil || landed == nil {
				return ""
			}
			return specs.LandedMessage(sliceID, landed)
		},
		DependencyStanding: func(c *cli.Call, slices []string, ref string) (map[string]belt.Standing, error) {
			line, err := f.line(c)
			if err != nil {
				return nil, err
			}
			out := map[string]belt.Standing{}
			for id, s := range line.DependencyStanding(slices, ref) {
				out[id] = belt.Standing{Known: s.Known, Integrated: s.Integrated, Parked: s.Parked != nil, Status: valueOf(s.Status),
					Stage: valueOf(s.Stage), TicketID: s.TicketID}
			}
			return out, nil
		},
		SyncStatus: func(c *cli.Call) {
			if line, err := f.line(c); err == nil {
				_, _, _ = line.SyncStatus() // a write that cannot be made now stays queued for the next step, status or pull
			}
		},
		TellAmendments: func(c *cli.Call, ticket string) {
			if line, err := f.line(c); err == nil {
				line.TellAmendments(nil, ticket)
			}
		},
		ReleaseHolds: func(c *cli.Call, tickets []string) {
			if s, err := f.supervisor(c); err == nil {
				_ = s.ReleaseHolds(tickets) // the rounds are fresh either way; a hold left is lifted by factory resume --retry
			}
		},
		TrustedAnswers: decide.TrustedAnswersPath,
		StopExecution: func(c *cli.Call, executionID, reason string) ([]string, error) {
			s, err := f.supervisor(c)
			if err != nil {
				return nil, err
			}
			stopped, err := s.StopExecutions(executionID, reason == "taken-over")
			ended := make([]string, 0, len(stopped))
			for _, x := range stopped {
				ended = append(ended, x.ExecutionID)
			}
			return ended, err
		},
		Wake: func(c *cli.Call, event string) {
			if s, err := f.supervisor(c); err == nil {
				s.Wake(event)
			}
		},
		Alive: func(ctx context.Context, pid *int, executionID string) bool {
			return executor.Alive(ctx, f.System.Exec, pid, executionID)
		},
		CannotStart: func(project string) *belt.CannotStart {
			r := executor.ReadCannotStart(project)
			if r == nil {
				return nil
			}
			return &belt.CannotStart{Why: r.Why, At: r.At, GivenBack: r.GivenBack}
		},
		TimeLines: func(ticketDir string) ([]string, error) { return timing.Of(ticketDir).Lines, nil },
		Waiting: func(ticketDir string) (float64, string, bool) {
			w := timing.Waiting(ticketDir)
			if w.Waiting == nil {
				return 0, "", false
			}
			return *w.Waiting, timing.Span(w.Waiting), true
		},
		LanesWaiting: func(ticketDir string) string {
			return timing.LanesWaiting(loose.Read(filepath.Join(ticketDir, "build.json")))
		},
		LanesLine: explain.LanesLine,
		NotifyWait: func(c *cli.Call, ticket, stage, needs string) {
			var at *string
			if stage != "" {
				at = &stage
			}
			f.Decide.Notifier(c.Project).Wait(c, ticket, at, needs)
		},
		RulesChanged: func(c *cli.Call, t *work.Ticket, cell *work.Cell, cache map[string]any) []string {
			return work.RulesChanged(c, Intent(f.tickets), t, cell, cache)
		},
		Baseline: &belt.BaselineNeeds{
			Draft: func(c *cli.Call, topic string, decision int) (*belt.Drafted, error) {
				cfg, err := config.Load(c.Project)
				if err != nil {
					return nil, err
				}
				d, err := baseline.Draft(c, c.Project, cfg, topic, decision)
				if err != nil {
					return nil, err
				}
				return &belt.Drafted{Evidence: d.Evidence, OpenPoints: d.OpenPoints, AppliesTo: d.AppliesTo}, nil
			},
			Recorded: func(c *cli.Call, topic string, decision int, id, file string, _ *belt.Drafted) error {
				return baseline.RecordDraft(c.Project, topic, decision, id, file, c.Now())
			},
			PublishedNeeds: func(ctx context.Context, project, commit string) ([]adr.Need, string) {
				p := baseline.PublishedNeeds(ctx, project, commit, nil)
				needs := make([]adr.Need, 0, len(p.Needs))
				for _, n := range p.Needs {
					needs = append(needs, adr.Need{NeedID: n.NeedID, Revision: n.Revision, Status: n.Status})
				}
				return needs, valueOf(p.Problem)
			},
			OverviewNeeds: func(ctx context.Context, project, commit string) []adr.OverviewNeed {
				var needs []adr.OverviewNeed
				for _, n := range baseline.ActiveNeeds(baseline.PublishedNeeds(ctx, project, commit, rules.Redact)) {
					needs = append(needs, adr.OverviewNeed{NeedID: n.NeedID, Kind: n.Kind, Revision: n.Revision, Statement: n.Statement,
						SaidBy: n.SaidBy, SaidOn: n.SaidOn})
				}
				return needs
			},
		},
	}
}

func valueOf[T any](p *T) T {
	var zero T
	if p == nil {
		return zero
	}
	return *p
}
