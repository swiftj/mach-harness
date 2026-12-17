package doctor

import (
	"context"
	"fmt"
	"os"
	"time"

	"mach/internal/config"
	"mach/internal/fault"
	"mach/internal/store"
)

// Options say how much the doctor does.
type Options struct {
	// Fix creates the installer's standard folders that are missing, when .factory exists. Nothing else.
	Fix bool
	// Models is "ask" (ask each model now), "skip" (ask none) or "" (ask only when this machine has no recent check).
	Models string
	// Quick leaves out everything slow or with a side effect: no network, no model, no throwaway checkout, no
	// browser, no prune. Those rows say "not_checked". For status, which shows the rows often.
	Quick bool
}

// Input is where and as whom the doctor runs: a command's Call gives every part.
type Input struct {
	Project string
	Env     func(string) string // the command's environment, for names
	Environ []string            // the whole environment, for the programs the doctor asks
	Now     func() time.Time
}

// ExecutionEnv is set inside a supervised Factory execution.
const ExecutionEnv = "MACH_EXECUTION_ID"

// session is one run of the doctor: what every check reads, read once.
type session struct {
	project string
	env     func(string) string
	environ []string
	now     func() time.Time
	needs   Needs
	opts    Options

	factory    bool           // .factory is a folder
	cfg        *config.Config // the settings, or the defaults when the file cannot be used
	cfgOK      bool           // the settings file is there and reads as a JSON object
	rawTickets string         // tickets.provider as the file gives it, "" when it does not
	manifest   *Manifest      // nil when there is none or it cannot be read
	created    []string

	ghProgram string // gh's path on PATH, "" when it is not there
	ghAuth    *ran   // `gh auth status` for github.com, asked at most once
	ghRepo    string // OWNER/REPO when origin is on github.com
	ghRepoOK  bool   // ghRepo was worked out
}

func (s *session) layout() store.Layout { return store.In(s.project) }

// Diagnose runs every check and returns the rows. It never stops for a check that cannot be made.
func Diagnose(ctx context.Context, in Input, n Needs, opts Options) *Report {
	s := &session{project: in.Project, env: in.Env, environ: in.Environ, now: in.Now, needs: n, opts: opts}
	if s.env == nil {
		s.env = func(string) string { return "" }
	}
	if s.now == nil {
		s.now = time.Now
	}
	s.factory = isDir(s.layout().Factory())
	s.readConfig()
	s.readManifest()
	s.ghProgram = s.which("gh")

	var rows []Row
	add := func(name, title string, check func() []Row) {
		rows = append(rows, guarded(name, title, check)...)
	}
	add("git", "Git", s.checkGit)
	add("workspace", "Ticket workspaces", s.checkWorkspace)
	add("workspace.sandbox_paths", "Paths the sandbox protects", s.checkSandboxPaths)
	add("workspace.count", "Worktrees Git lists", s.checkWorktreeCount)
	add("mach", "MACH's program", s.checkMach)
	add("shell", "Shell", s.checkShell)
	add("claude", "Claude Code", s.checkClaude)
	add("session", "This Claude Code session", func() []Row { return s.checkSession(ctx) })
	add("managed_settings", "Organization settings", s.checkManagedSettings)
	add("workflows", "Workflows", s.checkWorkflows)
	add("factory_tools", "Factory tools", func() []Row { return s.checkFactoryTools(ctx) })
	add("factory_executions", "Factory executions", s.checkExecutionsStart)
	install := guarded("install", "MACH install", s.checkInstall)
	add("tracker", "Ticket tracker", s.checkTracker)
	add("gh", "GitHub CLI", s.checkGH)
	rows = append(rows, install...)
	add("rules", "Project rules", s.checkRules)
	add("adr.baseline", "Architecture decision baseline", func() []Row { return s.checkADR(ctx) })
	add("audit", "Readiness audit", s.checkAudit)
	add("commands.test", "The project's test command", s.checkTestCommand)
	add("caches", "Package caches", s.checkCaches)
	add("commands.caches", "Project commands and caches", s.checkSlowCommands)
	add("tests.slow", "Slow test files", s.checkSlowTests)
	add("screen", "Screenshots in verification", func() []Row { return s.checkScreen(ctx) })
	add("verify.sign_in", "Signing in for verification", s.checkSignIn)
	add("hosts", "MACH's apps", s.checkHosts)
	add("remote", "Git remote", s.checkRemote)
	add("requests", "Requests", s.checkRequests)
	add("merge.protection", "Merge protection", s.checkMergeProtection)
	add("merge.method", "Merge method for a team", s.checkMergeMethod)
	add("merge.unpushed", "Merged tickets only on this computer", s.checkUnpushed)
	add("ci", "Latest CI", s.checkCI)
	add("models", "Models this account can use", func() []Row { return s.checkModels(ctx) })
	add("models.build", "The builder's model", s.checkBuilderModel)
	add("review.extra_seats", "The project's own review seats", s.checkExtraSeats)
	add("review.strategy", "Review strategy", s.checkReviewStrategy)

	r := &Report{Project: s.project, Checks: rows, Created: s.created}
	if r.Created == nil {
		r.Created = []string{}
	}
	s.addFaults(r)
	r.count()
	return r
}

// guarded runs a check that must never stop the doctor: a panic in it reads as not checked.
func guarded(id, title string, check func() []Row) (rows []Row) {
	defer func() {
		if v := recover(); v != nil {
			rows = []Row{row(id, title, NotChecked, fmt.Sprintf("It could not be checked (%v).", v), "")}
		}
	}()
	return check()
}

// readConfig reads .factory/config.json once. A file that cannot be used leaves the defaults for every other check;
// the install rows say what is wrong with it.
func (s *session) readConfig() {
	s.cfg = config.Default()
	if !s.factory || !isFile(s.layout().Config()) {
		return
	}
	cfg, _, err := config.Read(s.project)
	if err != nil {
		return
	}
	s.cfg, s.cfgOK = cfg, true
	var raw struct {
		Tickets struct {
			Provider any        `json:"provider"`
			Rest     store.Rest `json:"-"`
		} `json:"tickets"`
		Rest store.Rest `json:"-"`
	}
	if store.Read(s.layout().Config(), &raw) == nil {
		if p, ok := raw.Tickets.Provider.(string); ok {
			s.rawTickets = p
		}
	}
}

// addFaults is the row and the one line for MACH's own internal errors on this machine that nobody has reported. Not
// inside a supervised execution, and not when report.enabled is false.
func (s *session) addFaults(r *Report) {
	if !s.factory || s.env(ExecutionEnv) != "" || !s.cfg.Report.Enabled {
		return
	}
	found := fault.Unreported(s.project, s.needs.Version)
	if len(found) == 0 {
		r.Checks = append(r.Checks, row("faults", "Internal errors", OK, "No unreported internal error is recorded on this machine.", ""))
		return
	}
	var names []string
	for _, f := range found {
		names = append(names, f.Summary())
	}
	shown := listed(names, 10)
	r.Checks = append(r.Checks, row("faults", "Internal errors", Warn, "Unreported on this machine: "+shown+".",
		"Run /mach report to see what would be sent; nothing is sent without your yes."))
	r.Notes = append(r.Notes, fault.Offer(len(found), "/mach report"))
}

// readJSON reads a record into v, saying what is wrong as the end of a sentence that starts with the file's name.
func readJSON(path string, v any) (problem string) {
	if err := store.Read(path, v); err != nil {
		if store.Missing(err) {
			return "is missing"
		}
		if _, statErr := os.Stat(path); statErr != nil {
			return "cannot be read"
		}
		return "is not valid JSON of the expected shape"
	}
	return ""
}
