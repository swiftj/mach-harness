package joined

import (
	"context"
	"time"

	"mach/internal/config"
	"mach/internal/factory/doctor"
	"mach/internal/factory/doctor/apps"
	"mach/internal/factory/doctor/qualify"
	"mach/internal/factory/intake"
	"mach/internal/factory/intake/specs"
	"mach/internal/factory/models"
	"mach/internal/factory/supervise/executor"
	"mach/internal/issues"
	"mach/internal/station/audit"
	"mach/internal/station/verify"
	"mach/internal/store"
)

// doctorNeeds is the doctor's needs, joined: the organization's managed settings, the executor's record and the
// session as the supervisor reads them (on f.System, so a test's stand-in machine is the one asked), the models check
// of internal/factory/models, the verify station's browser check, release qualification's intake, ticket and audit
// readings, and the apps' program and checkout.
func (f *Factory) doctorNeeds() doctor.Needs {
	checkout := apps.CheckoutOf(f.opts.Self)
	return doctor.Needs{
		Version: f.opts.Version,
		Self:    f.opts.Self,
		Sideload: func(env func(string) string) (string, []string) {
			return executor.SideloadSwitchedOff(env, f.System.ManagedSettings)
		},
		CannotStart: func(project string, env func(string) string, now time.Time) *doctor.CannotStart {
			path, _ := executor.SideloadSwitchedOff(env, f.System.ManagedSettings)
			found := executor.CannotStartHere(project, executor.ManagedRefusal(path, executor.SideloadKey), now)
			if found == nil {
				return nil
			}
			return &doctor.CannotStart{Code: found.Code, Why: found.Why, SeenIn: found.SeenIn, At: found.At}
		},
		Session: func(ctx context.Context, env func(string) string) doctor.SessionFound {
			if f.System.Procs == nil {
				return doctor.SessionFound{} // a stand-in machine without a process list
			}
			found := f.System.Procs(env).SessionLookup(ctx)
			return doctor.SessionFound{By: found.By, PSRead: found.PSRead}
		},
		Models: func(ctx context.Context, ask doctor.ModelsAsk) (doctor.ModelsFound, error) {
			environment := executor.Environment(ask.Environ)
			return models.Check(ask.Project, ask.Config, ask.Mode, ask.Automatic, ask.Claude, ask.Now, func(names []string) map[string]models.Answer {
				return models.ProbeAll(names, func(name string) models.Answer {
					return models.Probe(ctx, ask.Claude, name, ask.Project, environment)
				})
			})
		},
		Browser: func(ctx context.Context, project, appType string, environ []string, timeout time.Duration) (bool, string, error) {
			found := verify.CheckScreen(ctx, verify.System{}, appType, project, environ, "", timeout)
			return found.CanCapture, found.Words, nil
		},
		Qualify: f.qualifyNeeds(),
		Apps: apps.Needs{
			Version:  f.opts.Version,
			Mach:     f.opts.Self,
			Checkout: checkout,
			// MACH used as a plugin: a checkout is one (it carries .claude-plugin). Where mach lives in an installed
			// plugin is the setup area's (step 5: mach install), which says so here when it is written.
			Plugin: func(string) bool { return apps.PluginForm(checkout) },
			// Programs is the setup area's `mach programs` (step 5), not written yet: left nil, an app says it could
			// not fetch its program and uses the one in the project.
		},
	}
}

// qualifyNeeds is release qualification's needs: intake's integration branch, ledger and work, the ticket station's
// epic check and the audit station's test command.
func (f *Factory) qualifyNeeds() qualify.Needs {
	return qualify.Needs{
		Integration: func(ctx context.Context, project string, cfg *config.Config) (qualify.Integration, error) {
			source := specs.ReadIntegration(ctx, project, specs.NamedBranch(cfg)) // intake's Line.Integration
			return qualify.Integration{Branch: source.Branch, Commit: source.Commit, Problems: source.Problems}, nil
		},
		Ledger: func(project string) (map[string]qualify.Slice, error) {
			line, err := f.readLine(context.Background(), project)
			if err != nil {
				return nil, err
			}
			// The ledger's entries, handed over in the ledger's own field names (qualify.Slice reads the ones it needs).
			out := map[string]qualify.Slice{}
			for id, e := range line.Read().Slices {
				data, err := store.Marshal(e)
				if err != nil {
					return nil, err
				}
				var s qualify.Slice
				if err := store.Unmarshal(data, &s); err != nil {
					return nil, err
				}
				out[id] = s
			}
			return out, nil
		},
		WorkStatus: func(ctx context.Context, project, ticket, commit string, earlierRuns int) string {
			line, err := f.readLine(ctx, project)
			if err != nil {
				return ""
			}
			return line.Work(ticket, commit, earlierRuns, false).Status
		},
		EpicCheck: func(ctx context.Context, project string, env func(string) string, now time.Time, number int64, release, commit string) *issues.EpicCheck {
			tracker, err := f.tickets.Open(ctx, project, env, func() time.Time { return now }, "")
			if err != nil {
				return nil
			}
			found := tracker.EpicCheck(number, release, commit)
			return &found
		},
		DetectTest: func(ctx context.Context, folder string, cfg *config.Config) (string, string) {
			return audit.DetectCommand(ctx, folder, cfg, "test")
		},
	}
}

// readLine is the project's intake line for reading only: its ledger and where a ticket's work stands, which ask
// neither the clock nor the environment.
func (f *Factory) readLine(ctx context.Context, project string) (*intake.Line, error) {
	return intake.Open(ctx, project, nil, nil, f.Intake)
}
