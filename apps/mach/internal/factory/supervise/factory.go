// Package supervise runs work in the background: the Factory Supervisor (its passes, its lease and wake note, its
// places and limits, stopping), one supervised execution per ticket (package executor), the machine-local
// authorization and a person's consent (package policy), the models this machine can use (models), what an execution
// was started with (provenance), how a supervisor is started and kept (service), and monitoring requests.
//
// Each pass of the supervisor does the same things in the same order:
//
//  1. read the machine-local policy; if the Factory is not enabled here, do nothing at all
//  2. confirm this process still owns the project (a lease with a heartbeat)
//  3. settle executions an earlier pass or an earlier supervisor left
//  4. reconcile: intake from the slices marked ready, the recorded plan, the status writes to slices' issues
//  5. in observe mode, or when paused, stop here
//  6. dispatch what the plan marks dispatchable, through intake's guarded dispatch, with an authorization that reads the
//     policy from disk at that moment
//  7. claim and start an execution for each runnable ticket this supervisor owns, within the limits: places, runs and
//     money per day, attempts, risk
//
// It decides nothing about order or eligibility: intake's plan says what is ready, the belt says what a ticket's next
// station is, and each station's own gates decide whether it passes. Its own state lives in the intake ledger, written
// under intake's lock and reported through intake's event log.
//
// This is where mach starts another process of itself: the supervisor is `mach factory serve` run detached, and an
// execution's wrapper is `mach factory exec` run detached, which runs `claude -p` whose allowed tools include
// `Bash(<project>/.factory/bin/mach *)`.
package supervise

import (
	"context"
	"os"
	"path/filepath"
	"time"

	"mach/internal/cli"
	"mach/internal/config"
	"mach/internal/factory/supervise/executor"
	"mach/internal/factory/supervise/policy"
	"mach/internal/factory/supervise/service"
	"mach/internal/store"
)

// System is what the Factory asks of this machine beyond the project's files: processes, the computer's name, and how
// it starts itself detached. A test gives its own.
type System struct {
	Exec   executor.Machine
	Policy policy.Machine
	Procs  func(getenv func(string) string) service.Processes
	// Program is mach itself, as a detached start runs it.
	Program func() (string, error)
	Home    func() string
	// Launch starts one execution's wrapper detached (executor.Launch).
	Launch func(project, id, program string, environ []string) (int, error)
	// StartSupervisor starts `factory serve` detached (service.StartDetached).
	StartSupervisor func(program, project, lifetime string, sessionPid int, startedBy string, getenv func(string) string, environ []string) (int, error)
	// ManagedSettings are the organization's managed settings files Claude Code reads here (executor.ManagedSettingsFiles);
	// a test leaves them out and names its own file in MACH_MANAGED_SETTINGS.
	ManagedSettings []string
}

// Machine is this computer.
func Machine() System {
	return System{
		Exec:            executor.System(),
		Policy:          policy.System(),
		Procs:           service.System,
		Program:         os.Executable,
		Home:            func() string { h, _ := os.UserHomeDir(); return h },
		Launch:          executor.Launch,
		StartSupervisor: service.StartDetached,
		ManagedSettings: executor.ManagedSettingsFiles(),
	}
}

// Factory is the Factory on this machine for one project, for one command: its settings, the intake line, the
// supervisor's lease, and what it needs from the rest of MACH.
type Factory struct {
	Project       string
	Config        *config.Config
	Line          Line   // nil when product intake is not available
	IntakeProblem string // why it is not
	Needs         Needs
	Sys           System
	Call          *cli.Call
	Lease         *Lease

	notifier Notifier
	outbox   []message
}

type message struct{ kind, ticket, stage, value string }

// Open is the Factory for this command. Product intake that cannot be made is said, not an error: status still works.
func Open(c *cli.Call, needs Needs, sys System) (*Factory, error) {
	cfg, err := config.Load(c.Project)
	if err != nil {
		return nil, err
	}
	f := &Factory{Project: c.Project, Config: cfg, Needs: needs, Sys: sys, Call: c}
	if needs.Line == nil {
		f.IntakeProblem = "Product intake is not part of this program yet."
	} else if line, err := needs.Line(c); err != nil {
		f.IntakeProblem = err.Error()
	} else {
		f.Line = line
	}
	if needs.Notifier != nil {
		f.notifier = needs.Notifier(c)
	}
	f.Lease = &Lease{f: f, Path: store.In(c.Project).Local("supervisor.json"), Instance: newInstance()}
	f.Lease.RunnerID = f.readPolicy().RunnerID
	return f, nil
}

func (f *Factory) ctx() context.Context { return f.Call }

func (f *Factory) now() time.Time {
	if f.Call != nil && f.Call.Now != nil {
		return f.Call.Now()
	}
	return time.Now()
}

func (f *Factory) host() string { return f.Sys.Policy.Host() }

func (f *Factory) getenv(name string) string {
	if f.Call != nil && f.Call.Env != nil {
		return f.Call.Env(name)
	}
	return ""
}

func (f *Factory) environ() []string {
	if f.Call != nil && f.Call.Environ != nil {
		return f.Call.Environ
	}
	return os.Environ()
}

func (f *Factory) procs() service.Processes { return f.Sys.Procs(f.getenv) }

func (f *Factory) local(name string) string { return store.In(f.Project).Local(name) }

// readPolicy is the policy on disk as written for this machine and folder.
func (f *Factory) readPolicy() policy.Policy { return policy.Read(f.ctx(), f.Sys.Policy, f.Project) }

// Policy is the policy in force right now, read from disk every time it is needed, after the project's own settings
// as they are on disk now.
func (f *Factory) Policy() policy.Policy {
	return policy.Effective(f.readPolicy(), f.settings())
}

// settings are the project's settings as they are on disk now, so a change made after the Factory started is seen;
// the settings it started with when the file cannot be read now.
func (f *Factory) settings() *config.Config {
	cfg, err := config.Load(f.Project)
	if err != nil || cfg == nil {
		return f.Config
	}
	return cfg
}

// requireLine is the intake line, or the refusal that says why there is none.
func (f *Factory) requireLine() (Line, error) {
	if f.Line != nil {
		return f.Line, nil
	}
	if f.Needs.Line == nil {
		return nil, notJoined("product intake (the Factory's intake line)")
	}
	return nil, refusalf("no-intake", "%s", f.IntakeProblem)
}

// workflowInstalled reports whether MACH's belt workflow is installed in the project.
func (f *Factory) workflowInstalled() bool {
	info, err := os.Stat(filepath.Join(f.Project, ".claude", "workflows", "mach-belt.js"))
	return err == nil && info.Mode().IsRegular()
}
