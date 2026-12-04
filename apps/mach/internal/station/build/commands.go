// Package build is the build station's commands, `mach build <verb>`, and what the rest of MACH calls of the build
// station: a ticket's plan read into tasks, the lane plan, the lanes at work, main as the station sees it, and the
// Factory's in-process lanes-open and join.
//
// The work is done by the packages beside this one (core, plan, suite, mainline, lanes, landing, brief, checks, report,
// lanework); this package holds the commands themselves (start, next, red, green, done, finish, revise, set-commands
// and the rest) and the wiring every command shares: --holder, the take-over stop, the working copy kept in line when it
// is a clone, and a refusal recorded in the ticket's lifecycle log.
package build

import (
	"errors"
	"flag"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"mach/internal/cli"
	"mach/internal/refusal"
	"mach/internal/station/build/lanes"
	"mach/internal/station/build/suite"
	"mach/internal/work"
	"mach/internal/workspace"
)

// Commands is the build station's commands, `mach build <verb>`.
func Commands(n Needs) []*cli.Command {
	s := &station{n: n}
	var out []*cli.Command
	for _, v := range s.verbs() {
		out = append(out, s.command(v))
	}
	out = append(out, lanes.Commands()...) // lanes-show and lanes-measure read files only: no ticket, no holder
	slices.SortFunc(out, func(a, b *cli.Command) int { return strings.Compare(a.Name, b.Name) })
	return []*cli.Command{{Name: "build", Summary: "a ticket's build: its tasks, test-first, each committed, then the build report", Sub: out}}
}

// station is the build station with what it needs from elsewhere.
type station struct{ n Needs }

// verb is one build command: its name, whether it changes the ticket (a holderless call is refused while a take-over
// stands; 0.38.1 READS are the ones that do not), whether a refusal is recorded as gate.evaluated build.<verb>, and what
// it does.
type verb struct {
	name, summary, args string
	reads               bool     // status, next, lint, try: change nothing
	unlogged            bool     // next, status, lanes: a refusal is not a gate
	ownGate             []string // the refusal codes the command records itself, with more to say (finish's not-finished)
	flags               func(fs *flag.FlagSet, o *Options)
	minArgs             int
	run                 func(c *cli.Call, o *Options) (any, error)
}

// Options are every flag a build command takes; each command declares its own. A string flag that is "" was not given,
// except where its *Set says it was (set-commands: an empty command is refused, not ignored).
type Options struct {
	Ticket string // the first argument
	Task   string // the second argument, for the commands that take one
	Rest   []string

	Holder string

	TestCmd, LintCmd, FormatCmd, SetupCmd Opt
	NoBaseline                            string

	AllowExtra, AmendTest, NotASecret       string
	Covered, UnrelatedFailure, WrittenEarly string
	AlreadyDone                             string

	Lane        string
	Kind, Text  string
	Files       cli.List
	Findings    string
	By          Opt
	Via         string
	Guidance    string
	Reason      Opt
	EntryPoints string

	Done, Abort, Again, PersonResolved bool
	Cannot                             string

	Grant       *int
	TakeOver    bool
	CarryOnFrom cli.List
	Manager     string
}

// Opt is a string flag that remembers whether it was given at all.
type Opt struct {
	Value string
	Set   bool
}

type optValue struct{ o *Opt }

func (v optValue) String() string {
	if v.o == nil {
		return ""
	}
	return v.o.Value
}
func (v optValue) Set(s string) error { v.o.Value, v.o.Set = s, true; return nil }

func optFlag(fs *flag.FlagSet, o *Opt, name, usage string) { fs.Var(optValue{o}, name, usage) }

// Given is the value when given, else nil.
func (o Opt) Given() *string {
	if !o.Set {
		return nil
	}
	v := o.Value
	return &v
}

// command makes a *cli.Command of a verb. Every build command takes --holder: the holder its step was claimed for (and
// in a lane, the holder the lane was handed to). A holder a person's take-over displaced is refused before anything is
// done; a call that goes through says once what was committed outside the stations since the take-over, runs with the
// ticket's clone kept in line with the project, and records the commit it ends on as a station's.
func (s *station) command(v verb) *cli.Command {
	return &cli.Command{Name: v.name, Summary: v.summary, Args: v.args,
		Flags: func(fs *flag.FlagSet) any {
			o := &Options{}
			fs.StringVar(&o.Holder, "holder", "", "the holder this step was claimed for (in a lane: the holder the lane was handed to)")
			if v.flags != nil {
				v.flags(fs, o)
			}
			return o
		},
		Run: func(c *cli.Call) (any, error) {
			o := c.Flags.(*Options)
			if len(c.Args) < max(1, v.minArgs) {
				return nil, cli.Usagef("usage: %s %s %s", "mach build", v.name, v.args)
			}
			o.Ticket = c.Args[0]
			if len(c.Args) > 1 {
				o.Task = c.Args[1]
				o.Rest = c.Args[2:]
			}
			return s.guarded(c, v, o)
		}}
}

// guarded is 0.38.1 main and guarded: the take-over stop, the working copy kept in line around the step, the commit it
// ends on recorded as a station's, and a refusal recorded as gate.evaluated build.<verb>.
func (s *station) guarded(c *cli.Call, v verb, o *Options) (any, error) {
	if err := work.CheckID(o.Ticket); err != nil {
		return nil, refusal.Newf("bad-ticket-id", "'%s' is not a usable ticket ID.", o.Ticket)
	}
	t, err := work.At(c.Project, o.Ticket, work.EnvOf(c))
	if err != nil {
		return nil, err
	}
	if cfg, err := t.Config(); err == nil {
		if stop := t.StationStop(o.Holder, !v.reads, work.ClaimMinutes(cfg)); stop != "" {
			return nil, refusal.New("taken-over", stop)
		}
	}
	watched := ""
	if t.Started() {
		watched = t.Watch(c)
		if watched != "" {
			c.Out.Note("warning: %s", watched)
		}
	}
	var value any
	step := func() error {
		var err error
		value, err = v.run(c, o)
		return err
	}
	if cell, cerr := t.Cell(); cerr == nil && t.Started() {
		err = workspace.Around(c, c.Project, workspaceTicket(t, cell), true, c.Now(), func(s string) { c.Out.Note("%s", s) }, step)
		err = syncRefusal(err)
	} else {
		err = step()
	}
	if err == nil {
		t.AfterStation(c)
	}
	if r, ok := refusal.As(err); ok && !v.unlogged && !slices.Contains(v.ownGate, r.Code) && t.Started() {
		var task any
		if o.Task != "" {
			task = o.Task
		}
		code := r.Code
		t.Log().Gate("build", "build."+v.name, "refuse", &code, false, map[string]any{"task": task})
	}
	return value, err
}

// workspaceTicket is what the workspace package needs of a ticket to keep its clone in line.
func workspaceTicket(t *work.Ticket, cell *work.Cell) workspace.Ticket {
	return workspace.Ticket{ID: t.ID, Branch: work.Val(cell.Branch), Checkout: workspace.CheckoutOf(cell.Isolation, cell.Checkout),
		Merged: cell.Stage == work.Merged,
		Recheckout: func(checkout string) error {
			_, err := t.Update(func(fresh *work.Cell) error { fresh.Checkout = checkout; return nil })
			return err
		}}
}

func syncRefusal(err error) error {
	var e *workspace.Error
	if errors.As(err, &e) {
		return refusal.New(workspace.SyncFailed, e.Message)
	}
	return err
}

// The flags commands share.

func laneOverrides(fs *flag.FlagSet, o *Options) {
	fs.StringVar(&o.AllowExtra, "allow-extra", "", "accept changes to files the plan did not give this task; recorded for review")
	fs.StringVar(&o.AmendTest, "amend-test", "", "accept a change to an already committed test; recorded for review")
	fs.StringVar(&o.NotASecret, "not-a-secret", "", "accept what the secrets gate found because it is not a secret (never for a real credential); "+
		"recorded for review with the places, never the value")
}

func laneFlag(fs *flag.FlagSet, o *Options) {
	fs.StringVar(&o.Lane, "lane", "", "in this lane's working copy")
}

func viaFlag(fs *flag.FlagSet, o *Options) {
	fs.StringVar(&o.Via, "via", "terminal", "where the person decided: terminal (in conversation, the default) or floor (the Factory Floor)")
}

func (s *station) verbs() []verb {
	return []verb{
		{name: "start", summary: "check the gates, read the plan, record the baseline", args: "<ticket>",
			flags: func(fs *flag.FlagSet, o *Options) {
				optFlag(fs, &o.TestCmd, "test-cmd", "the test command, if the project has none configured yet")
				optFlag(fs, &o.LintCmd, "lint-cmd", "the lint command")
				optFlag(fs, &o.FormatCmd, "format-cmd", "the format command; with {files} in it, it is run on exactly the files in question")
				fs.StringVar(&o.NoBaseline, "no-baseline", "", "start without a passing baseline, for a project with no test suite yet; recorded for review")
				optFlag(fs, &o.SetupCmd, "setup-cmd", "the command that installs what the tests need, run in the ticket's working copy before the baseline")
			}, run: s.runStart},
		{name: "red", summary: "complete a [test] task: its new test must fail", args: "<ticket> <task>", minArgs: 2,
			flags: func(fs *flag.FlagSet, o *Options) {
				laneOverrides(fs, o)
				fs.StringVar(&o.Covered, "covered", "", "accept a test that passes on its first run because earlier work satisfies it; recorded for review")
				fs.StringVar(&o.UnrelatedFailure, "unrelated-failure", "", "accept a red whose output does not name the new test; recorded for review")
				fs.StringVar(&o.WrittenEarly, "written-early", "", "complete a test task whose test an earlier task already committed; recorded for review")
			}, run: s.runRed},
		{name: "green", summary: "complete an [impl] task: the tests must pass", args: "<ticket> <task>", minArgs: 2,
			flags: func(fs *flag.FlagSet, o *Options) {
				laneOverrides(fs, o)
				fs.StringVar(&o.AlreadyDone, "already-done", "", "complete an [impl] task an earlier task already implemented: no change, committed tests "+
					"name its IDs, the tests pass; recorded for review")
			}, run: s.runGreen},
		{name: "done", summary: "complete a [contract], [refactor] or [docs] task", args: "<ticket> <task>", minArgs: 2,
			flags: laneOverrides, run: s.runDone},
		{name: "try", summary: "run the open task's changed test files (or the ticket's tests) alone; records nothing, judges nothing",
			args: "<ticket> [<task>]", reads: true, flags: laneFlag, run: s.runTry},
		{name: "add-task", summary: "add a task during a revision round", args: "<ticket>",
			flags: func(fs *flag.FlagSet, o *Options) {
				fs.StringVar(&o.Kind, "kind", "", "the task's kind: test, impl, contract, refactor or docs")
				fs.StringVar(&o.Text, "text", "", "the task's text")
				fs.Var(&o.Files, "file", "a file the task may change (repeatable)")
			}, run: s.runAddTask},
		{name: "edit-task", summary: "rewrite a revision task no step has been taken on yet", args: "<ticket> <task>", minArgs: 2,
			flags: func(fs *flag.FlagSet, o *Options) {
				fs.StringVar(&o.Text, "text", "", "the task's new text")
				fs.Var(&o.Files, "file", "a file the task may change (repeatable); when none is given the task keeps its files")
			}, run: s.runEditTask},
		{name: "revise", summary: "start a revision round after a rejected review", args: "<ticket>",
			flags: func(fs *flag.FlagSet, o *Options) {
				fs.StringVar(&o.Findings, "findings", "", "file holding the reviewers' findings; copied into the ticket's folder")
			}, run: s.runRevise},
		{name: "carry-on", summary: "a person carries a stopped ticket on: one more round on the same branch", args: "<ticket>",
			flags: func(fs *flag.FlagSet, o *Options) {
				optFlag(fs, &o.By, "by", "the person who carries it on")
				viaFlag(fs, o)
				fs.StringVar(&o.Guidance, "guidance", "", "what the builder should do differently, in the person's words")
			}, run: s.runCarryOn},
		{name: "next", summary: "the next task and the spec text it must satisfy", args: "<ticket>", reads: true, unlogged: true,
			flags: laneFlag, run: s.runNext},
		{name: "finish", summary: "the final gate; writes build-report.json", args: "<ticket>", ownGate: []string{NotFinished, suite.LimitCode},
			flags: func(fs *flag.FlagSet, o *Options) {
				fs.StringVar(&o.EntryPoints, "entry-points", "", "a short note for the verifier: routes, commands, screens, how to sign in (synthetic only)")
			}, run: s.runFinish},
		{name: "status", summary: "the build's progress", args: "<ticket>", reads: true, unlogged: true, run: s.runStatus},
		{name: "lanes", summary: "the lane plan and each lane's status; reads only", args: "<ticket>", unlogged: true, run: s.runLanes},
		{name: "join", summary: "land every lane's commits on the ticket's branch and run the whole suite on the result", args: "<ticket>", run: s.runJoin},
		{name: "update", summary: "bring main into the ticket's branch now, between tasks", args: "<ticket>", run: s.runUpdate},
		{name: "resolve-main", summary: "the builder resolves a conflict with the main branch; uses no round", args: "<ticket>",
			flags: func(fs *flag.FlagSet, o *Options) {
				fs.BoolVar(&o.Done, "done", false, "finish: check, test and commit the resolution")
				fs.BoolVar(&o.Abort, "abort", false, "back the merge out and leave the branch exactly as it was")
				fs.StringVar(&o.Cannot, "cannot", "", "it cannot be resolved without changing what the spec asks: back out and stop for a person, with why")
				fs.BoolVar(&o.Again, "again", false, "a person lets the builder try again after it stopped (with --by, optional --guidance)")
				fs.BoolVar(&o.PersonResolved, "person-resolved", false, "a person says they resolved it themself: checked, then recorded as theirs")
				optFlag(fs, &o.By, "by", "with --again or --person-resolved: the person's name")
				viaFlag(fs, o)
				fs.StringVar(&o.Guidance, "guidance", "", "with --again: what the builder should do differently, in the person's words")
			}, run: s.runResolveMain},
		{name: "set-commands", summary: "give a build in progress its test, lint, format or setup command, or change it; recorded for review",
			args: "<ticket>",
			flags: func(fs *flag.FlagSet, o *Options) {
				optFlag(fs, &o.TestCmd, "test-cmd", "the test command the build runs from now on")
				optFlag(fs, &o.LintCmd, "lint-cmd", "the lint command every green step and the finish run from now on")
				optFlag(fs, &o.FormatCmd, "format-cmd", "the format command; {files} is replaced by the files in question")
				optFlag(fs, &o.SetupCmd, "setup-cmd", "the command that installs what the tests need; run at once")
				optFlag(fs, &o.Reason, "reason", "why: where the command comes from, or why the one recorded is wrong; recorded for review")
				optFlag(fs, &o.By, "by", "the person who gave the command, when a person did")
				viaFlag(fs, o)
			}, run: s.runSetCommands},
		{name: "lint", summary: "run the recorded lint command and the format check; changes nothing", args: "<ticket>", reads: true,
			flags: laneFlag, run: s.runLint},
		{name: "format", summary: "run the recorded format command on the open task's changed files", args: "<ticket> <task>", minArgs: 2,
			run: s.runFormat},
		{name: "remove", summary: "delete files in the ticket's working copy as part of the open task", args: "<ticket> <task> <file>...", minArgs: 3,
			run: s.runRemove},
		{name: "install", summary: "install exactly the packages the plan declares for the open task, each at its pinned version",
			args: "<ticket> <task> [<package>...]", minArgs: 2,
			flags: func(fs *flag.FlagSet, o *Options) {
				fs.StringVar(&o.Manager, "manager", "", "the package manager: pnpm, yarn, bun, npm, uv, poetry, pip, go or cargo")
			}, run: s.runInstall},
		{name: "hand-back", summary: "a lane that cannot finish hands its remaining tasks back to the ticket's builder", args: "<ticket>",
			flags: func(fs *flag.FlagSet, o *Options) {
				laneFlag(fs, o)
				optFlag(fs, &o.Reason, "reason", "why the lane cannot finish; recorded for review")
			}, run: s.runHandBack},
		{name: "lanes-open", summary: "make the lanes' working copies and say which lanes to start now", args: "<ticket>",
			flags: func(fs *flag.FlagSet, o *Options) {
				fs.Func("grant", "at most this many lanes at once (the line's count of free places)", func(v string) error {
					n, err := strconv.Atoi(v)
					if err != nil {
						return fmt.Errorf("%q is not a whole number", v)
					}
					o.Grant = &n
					return nil
				})
				fs.BoolVar(&o.TakeOver, "take-over", false, "hand over lanes another holder still holds (a person's decision)")
				fs.Var(&o.CarryOnFrom, "carry-on-from", "a holder whose run is known to have ended: its lanes are handed to --holder (repeatable)")
			}, run: s.runLanesOpen},
	}
}
