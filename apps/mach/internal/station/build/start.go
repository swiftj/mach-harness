package build

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"mach/internal/adr"
	"mach/internal/cli"
	"mach/internal/commandenv"
	"mach/internal/proc"
	"mach/internal/refusal"
	"mach/internal/station/build/checks"
	"mach/internal/station/build/core"
	"mach/internal/station/build/mainline"
	"mach/internal/station/build/plan"
	"mach/internal/station/build/suite"
	"mach/internal/store"
	"mach/internal/work"
	"mach/internal/workspace"
)

// HardeningLabel is the label of a ticket that hardens the repository: it may be built on a Bronze audit, and may
// start from a failing or missing suite.
const HardeningLabel = "repo-hardening"

// excludeLine keeps the tickets' folders out of the project's Git status.
const excludeLine = ".factory/worktrees/"

// AuditGate is the audit's word on a build, as build.json's audit keeps it.
type AuditGate = core.Audit

// StartAnswer is what start answers.
type StartAnswer struct {
	Status           string                       `json:"status"` // "STARTED"
	TicketID         string                       `json:"ticket_id"`
	Workdir          string                       `json:"workdir"`
	Branch           *string                      `json:"branch"`
	Where            string                       `json:"where"`
	Tasks            int                          `json:"tasks"`
	TestCmd          *string                      `json:"test_cmd"`
	LintCmd          *string                      `json:"lint_cmd"`
	Audit            *core.Audit                  `json:"audit"`
	NewTestsRunAlone any                          `json:"new_tests_run_alone"`
	SuiteMode        string                       `json:"suite_mode"`
	ADRs             any                          `json:"adrs"`
	Brief            string                       `json:"brief,omitzero"`
	SyncedWithMain   *string                      `json:"synced_with_main"`
	MainNote         string                       `json:"main_note,omitzero"`
	Next             string                       `json:"next"`
	Setup            *StartSetup                  `json:"setup,omitzero"`
	Focused          map[string]suite.RunnerCheck `json:"focused,omitzero"`
	TestsAtEachStep  string                       `json:"tests_at_each_step,omitzero"`
	TimeLimit        *suite.LimitSaid             `json:"time_limit,omitzero"`
	Estimate         string                       `json:"estimate,omitzero"`
	Lanes            *StartLanes                  `json:"lanes,omitzero"`
	FormatCmd        *string                      `json:"format_cmd,omitzero"`
	LintAtStart      *checks.StartSaid            `json:"lint_at_start,omitzero"`
	Caches           []string                     `json:"caches,omitzero"`
	CheckoutNumber   map[string]int               `json:"checkout_number"`
}

// StartSetup is what the start's setup command did.
type StartSetup struct {
	Command         string   `json:"command"`
	Ran             bool     `json:"ran"`
	Why             string   `json:"why,omitzero"`
	Seconds         *float64 `json:"seconds,omitzero"`
	DependencyFiles *int     `json:"dependency_files,omitzero"`
}

// StartLanes is the lane plan as the start says it.
type StartLanes struct {
	Count  int         `json:"count"`
	Lanes  []StartLane `json:"lanes"`
	Before []string    `json:"before"`
	After  []string    `json:"after"`
	Note   string      `json:"note"`
}

// StartLane is one lane and its tasks.
type StartLane struct {
	Lane  string   `json:"lane"`
	Tasks []string `json:"tasks"`
}

func (a *StartAnswer) Words() string {
	out := []string{fmt.Sprintf("Building %s started: %d tasks.", a.TicketID, a.Tasks), a.Where}
	if a.SyncedWithMain != nil {
		out = append(out, *a.SyncedWithMain)
	}
	out = append(out, a.MainNote, a.TestsAtEachStep, a.Estimate)
	if a.Setup != nil && a.Setup.Ran {
		out = append(out, "The setup command ran: "+a.Setup.Command)
	}
	if a.Lanes != nil {
		out = append(out, fmt.Sprintf("The plan has %d lanes. %s", a.Lanes.Count, a.Lanes.Note))
	}
	out = append(out, "Next: "+a.Next)
	return lines(out...)
}

func (s *station) runStart(c *cli.Call, o *Options) (any, error) {
	b, err := s.open(c, o.Ticket)
	if err != nil {
		return nil, err
	}
	return s.Start(b, o)
}

// Start begins a ticket's build (0.38.1 cmd_start): the audit's gate, a test command, the ticket's own working copy, the
// finalized spec, the plan's tasks, a clean working copy, accepted decisions; then main brought in, the setup command,
// the baseline run, the runners checked, the lane plan, and the brief.
func (s *station) Start(b *core.Build, o *Options) (any, error) {
	stage := b.Info.Stage
	if b.Started() && stage.In(work.Building, work.Built) {
		return nil, refusal.Newf("already-started", "Building already started for %s (stage: %s). Use 'next' to continue, or 'revise' after a "+
			"rejected review. To give the build its test command, or change it, while it carries on: %s", b.ID, stage, core.SetCommandsHint(b.ID))
	}
	if stage != work.Planned {
		return nil, refusal.Newf("wrong-stage", "The ticket's stage is '%s', not 'planned'. The intent skill must finish the spec, contracts and "+
			"plan first.", stage)
	}
	labels := ticketLabels(b)
	hardening := slices.Contains(labels, HardeningLabel)
	gate, err := auditGate(b, hardening)
	if err != nil {
		return nil, err
	}
	// The start never accepts a build it cannot carry on: every later step runs the tests. With no command known,
	// nothing is recorded and the ticket stays planned.
	if b.FindCommand("test", o.TestCmd.Value) == "" {
		return nil, refusal.New("no-test-command", noTestCommandAtStart(b))
	}
	if err := ensureIsolated(b); err != nil {
		return nil, err
	}
	if !mainline.SpecUnchanged(b) {
		return nil, refusal.New("spec-changed", "The slice spec changed after it was finalized. Regroom the ticket with the intent skill before building.")
	}
	planText, err := os.ReadFile(b.File("plan.md"))
	if err != nil || !isFile(b.File("spec.json")) {
		return nil, refusal.New("plan-missing", "plan.md or spec.json is missing from the ticket's folder.")
	}
	tasks, _ := plan.Parse(string(planText))
	if len(tasks) == 0 {
		return nil, refusal.New("plan-empty", "plan.md has no tasks.")
	}
	if dirty := b.ChangedFiles(); len(dirty) > 0 {
		branch := work.Val(b.Info.Branch)
		if branch == "" {
			branch = "its branch"
		}
		return nil, refusal.Newf("uncommitted-changes", "The ticket's working copy has uncommitted changes (%s), and building starts from a clean "+
			"working copy. Nothing was recorded. A person commits them on %s in %s, or %s; then start again.", strings.Join(head(dirty, 5), ", "),
			branch, b.Work(), core.SetAsideHint(b.Work(), b.ID, "before the build"))
	}
	if work.Val(b.Info.Risk) == "High" && b.Info.ADRs != nil {
		if waiting := adr.PendingAcceptance(*b.Info.ADRs, b.Info.ADRAcceptances); len(waiting) > 0 {
			return nil, refusal.Newf("adr-not-accepted", "This High-risk ticket's plan proposes %s, and no engineer has accepted it yet. The build "+
				"waits for that acceptance (mach intent adr-accept, on a person's word).", strings.Join(waiting, ", "))
		}
	}
	if b.Info.ADRConflict != nil {
		return nil, refusal.Newf("adr-conflict", "The plan cannot follow %s, and an engineer has not decided yet.", b.Info.ADRConflict.ADR)
	}
	// A start refused after an earlier merge (a failing suite) keeps that merge on the branch: its record is carried on.
	var merges []core.MainMerge
	if b.Info.Isolation == "worktree" {
		for _, m := range b.Record.MainMerges {
			if m.When == mainline.AtStart && b.IsAncestor(m.MergeCommit, "") {
				merges = append(merges, m)
			}
		}
	}
	synced, err := mainline.BringUpToDate(b, mainline.AtStart, 0, "", "")
	if err != nil {
		return nil, err
	}
	if synced != nil {
		if !slices.ContainsFunc(merges, func(m core.MainMerge) bool { return m.MergeCommit == synced.MergeCommit }) {
			merges = append(merges, *synced)
		}
		b.Record.MainMerges = merges
		if err := b.Save(); err != nil { // recorded at once: the merge stays on the branch even if the start is refused below
			return nil, err
		}
	}
	earlier := b.Record
	b.Record = freshRecord(b, earlier, tasks, merges, gate, hardening, o)
	setup, err := s.startSetup(b, o, earlier)
	if err != nil {
		return nil, err
	}
	tests := s.suite(b)
	baseline, err := s.baseline(b, tests, gate, hardening, merges, o)
	if err != nil {
		return nil, err
	}
	b.Record.SuiteMode = tests.SuiteMode()
	if b.Record.TestTime == nil {
		b.Record.TestTime = &core.TestTime{}
	}
	var limit *suite.LimitSaid
	if baseline.ran != nil {
		said := tests.LimitAtStart(baseline.ran)
		limit = &said
	}
	var runners *suite.RunnersSaid
	if len(b.Record.TestFileCheck) > 0 {
		said, err := tests.RunnersAtStart(b.Record.Tasks)
		if err != nil {
			return nil, err
		}
		runners = &said
	}
	said, err := s.recordChecksAtStart(b, o) // the format command, and lint's state before any change, beside the baseline
	if err != nil {
		return nil, err
	}
	planned := s.planLanesAtStart(b, string(planText), o)
	if planned != nil {
		b.Record.Lanes = planned
	}
	_ = b.Record.SetExtra("baseline_run", baseline.kept)
	if estimate := tests.EstimateAtStart(runners != nil && runners.Fast); estimate != nil {
		_ = b.Record.SetExtra("estimate", estimate)
	}
	review := gate.HumanReviewRequired || work.Val(b.Info.Risk) == "High"
	if err := b.UpdateInfo(func(c *work.Cell) error {
		c.Stage = work.Building
		return c.SetExtra("human_review_required", review)
	}); err != nil {
		return nil, err
	}
	briefWritten, err := s.ensureBrief(b, earlier.Brief) // written again only when what it says changed
	if err != nil {
		return nil, err
	}
	if err := b.Save(); err != nil {
		return nil, err
	}
	b.Gate("build.start", "pass", "", false, map[string]any{"audit_tier": gate.Tier})
	b.ReportOverrides("")
	entered := map[string]any{"stage": "building", "tasks": len(tasks), "synced_with_main": synced != nil}
	if synced != nil && synced.By == "builder" {
		entered["resolved_by_builder"] = true
	}
	b.Log().Enter("build", entered)
	return s.startAnswer(b, gate, synced, setup, runners, limit, planned, said, baseline, briefWritten)
}

// freshRecord is build.json as the start writes it, keeping what an earlier refused start learned about main's fetch.
func freshRecord(b *core.Build, earlier *core.Record, tasks []plan.Task, merges []core.MainMerge, gate *core.Audit, hardening bool, o *Options) *core.Record {
	rec := &core.Record{TicketID: b.ID, SliceID: b.Info.SliceID, Loop: 0, StartedAt: b.Stamp(), Baseline: b.Head(), Audit: gate,
		Hardening: hardening, TestCmd: strOrNil(b.FindCommand("test", o.TestCmd.Value)), LintCmd: strOrNil(b.FindCommand("lint", o.LintCmd.Value)),
		Suite: "unknown", TestFiles: []string{}, Deviations: []core.Deviation{}, MainMerges: merges, MainFetch: earlier.MainFetch}
	if rec.MainMerges == nil {
		rec.MainMerges = []core.MainMerge{}
	}
	enabled := mainline.Enabled(b)
	rec.UpdateFromMain = &enabled
	for _, t := range tasks {
		rec.Tasks = append(rec.Tasks, core.Task{ID: t.ID, Kind: t.Kind, Text: t.Text, IDs: nonNil(t.IDs), Status: "pending", Files: nonNil(t.Files)})
	}
	return rec
}

// startBaseline is what the start ran (or did not) before any change.
type startBaseline struct {
	ran  *suite.Run     // the run, when there was one
	kept map[string]any // build.json's baseline_run
}

// baseline is the start's baseline run (0.38.1 cmd_start): a hardening ticket records what it started from; --no-baseline
// is only for a project with no test suite; otherwise the tests must pass on the ticket's branch before any change.
func (s *station) baseline(b *core.Build, tests *suite.Suite, gate *core.Audit, hardening bool, merges []core.MainMerge, o *Options) (startBaseline, error) {
	switch {
	case hardening && o.NoBaseline == "" && b.Record.TestCmd != nil:
		// A hardening ticket may start from a failing or missing suite; what it started from is recorded.
		ran, err := tests.RunTests(nil)
		if err != nil {
			if r, ok := refusal.As(err); ok {
				return startBaseline{kept: map[string]any{"skipped": "Hardening ticket: the test command could not run at the start (" + r.Message + ")."}}, nil
			}
			return startBaseline{}, err
		}
		kept := runKept(ran)
		if ran.Passed {
			b.Record.Suite = "green"
			kept["note"] = "Hardening ticket: started from a passing suite."
			kept["failing_at_start"] = ""
		} else {
			b.Record.Suite = "red"
			kept["note"] = "Hardening ticket: the suite was already failing at the start."
			if ran.TimedOut() {
				kept["note"] = "Hardening ticket: " + tests.LimitWords(ran, "carry on", "the whole suite")
			}
			kept["failing_at_start"] = ran.OutputTail
		}
		return startBaseline{ran: ran, kept: kept}, nil
	case o.NoBaseline != "":
		if !hardening && gate.Tier != nil {
			return startBaseline{}, refusal.New("no-baseline-not-allowed", "--no-baseline is only for a project that has no test suite yet; this "+
				"repository passed its audit, so its tests must pass on the ticket's branch.")
		}
		b.Deviation("", "no-baseline", o.NoBaseline)
		return startBaseline{kept: map[string]any{"skipped": o.NoBaseline}}, nil
	case hardening:
		return startBaseline{kept: map[string]any{"skipped": "Hardening ticket with no test command yet."}}, nil
	}
	ran, err := tests.BaselineRun()
	if err != nil {
		return startBaseline{}, err
	}
	if !ran.Passed {
		// A reason to doubt the audit: the next ticket's route runs it again before another build.
		code := "baseline-red"
		if len(merges) > 0 {
			code = "baseline-red-after-main"
		}
		if b.Config.Build.RequireAudit {
			_ = work.MarkAuditDue(b.Project, code, b.ID, "A build's tests failed on its branch before any change.", b.Now())
		}
		if len(merges) > 0 {
			return startBaseline{}, refusal.New("baseline-red-after-main", baselineRedAfterMain(b, gate, merges[len(merges)-1], ran.OutputTail))
		}
		where := "The ticket's branch is up to date with the project's own folder, so the tests in the project's own folder fail too: run the " +
			"audit, and harden the repository first."
		if b.Info.Isolation == "worktree" && !b.IsAncestor(b.GitOut(b.Project, "rev-parse", "HEAD"), "") {
			where = "The ticket's branch was not brought up to date with the project's own folder (build.update_from_main is off), so this is " +
				"the branch's own state."
		}
		return startBaseline{}, refusal.Newf("baseline-red", "The tests already fail on the ticket's branch before any change, so building cannot "+
			"start. Nothing was recorded for this build; the readiness audit is marked due, so it runs again before the next build. %s If the "+
			"test command itself is wrong (%s), start again with --test-cmd \"<command>\".\n%s", where, work.Val(b.Record.TestCmd), ran.OutputTail)
	}
	b.Record.Suite = "green"
	check, err := tests.CalibrateTestFile()
	if err != nil {
		return startBaseline{}, err
	}
	b.Record.TestFileCheck = core.Raw(check)
	tests.RememberPythonCheck(check)
	return startBaseline{ran: ran, kept: runKept(ran)}, nil
}

// runKept is a run as build.json's baseline_run keeps it: without its output and its limit.
func runKept(run *suite.Run) map[string]any {
	var kept map[string]any
	if data, err := store.Marshal(run); err == nil {
		_ = store.Unmarshal(data, &kept)
	}
	if kept == nil {
		kept = map[string]any{}
	}
	delete(kept, "output_tail")
	delete(kept, "limit_seconds")
	return kept
}

// startSetup records the start's setup command and runs it in the ticket's working copy before the baseline, unless it
// already ran there on these dependency files (0.38.1 start_setup). nil for a build without one.
func (s *station) startSetup(b *core.Build, o *Options, earlier *core.Record) (*StartSetup, error) {
	command := strings.TrimSpace(b.FindCommand("setup", o.SetupCmd.Value))
	if command == "" {
		return nil, nil
	}
	if _, err := proc.Split(command); err != nil {
		return nil, refusal.Newf("command-unparsable", "The setup command cannot be read as a command (%v): check its quotes. Nothing was recorded.", err)
	}
	b.Record.SetupCmd = &command
	var runs map[string]suite.SetupRun
	if found, _ := earlier.Extra("setup_runs", &runs); found && runs != nil {
		_ = b.Record.SetExtra("setup_runs", runs)
	}
	ran, err := s.suite(b).EnsureSetup(suite.SetupOptions{NoSave: true, AtStart: true})
	if err != nil {
		return nil, err
	}
	if ran == nil {
		return &StartSetup{Command: command, Why: "It already ran in this working copy, and its dependency files have not changed since."}, nil
	}
	// Kept at once, so a start refused below (a failing baseline, say) does not set the working copy up again.
	kept, err := core.ReadRecord(b.Path)
	if err != nil {
		return nil, err
	}
	var now map[string]suite.SetupRun
	_, _ = b.Record.Extra("setup_runs", &now)
	_ = kept.SetExtra("setup_runs", now)
	if err := store.Write(b.Path, kept); err != nil {
		return nil, err
	}
	n := len(ran.Files)
	seconds := ran.Seconds
	return &StartSetup{Command: command, Ran: true, Seconds: &seconds, DependencyFiles: &n}, nil
}

func (s *station) startAnswer(b *core.Build, gate *core.Audit, synced *core.MainMerge, setup *StartSetup, runners *suite.RunnersSaid,
	limit *suite.LimitSaid, planned *core.Lanes, said checks.AtStart, baseline startBaseline, briefWritten bool) (any, error) {
	inForce, err := s.adrsInForce(b)
	if err != nil {
		return nil, err
	}
	var alone any = map[string]any{"trusted": false, "why": "no passing baseline run to check a single-file run against"}
	if len(b.Record.TestFileCheck) > 0 {
		alone = b.Record.TestFileCheck
	}
	first := b.Record.Tasks[0]
	a := &StartAnswer{Status: "STARTED", TicketID: b.ID, Workdir: b.Work(), Branch: b.Info.Branch, Where: whereWords(b), Tasks: len(b.Record.Tasks),
		TestCmd: b.Record.TestCmd, LintCmd: b.Record.LintCmd, Audit: gate, NewTestsRunAlone: alone, SuiteMode: b.Record.SuiteMode, ADRs: inForce,
		SyncedWithMain: strOrNil(mainline.MergeNote(synced)), MainNote: mainline.MainNote(b, synced), Next: first.ID + " [" + first.Kind + "]",
		Setup: setup, TimeLimit: limit, FormatCmd: said.FormatCmd, LintAtStart: said.LintAtStart}
	if briefWritten {
		a.Brief = s.briefFile(b)
	}
	if runners != nil {
		a.Focused = runners.Runners
		var seconds float64
		if baseline.ran != nil {
			seconds = baseline.ran.Seconds
		}
		switch {
		case b.Record.SuiteMode == "every-task":
			a.TestsAtEachStep = "build.suite is every-task: every green and done step runs the whole suite, as before 0.36.0."
		case runners.Note != "":
			a.TestsAtEachStep = runners.Note
		case seconds < suite.AlwaysWholeSeconds:
			a.TestsAtEachStep = fmt.Sprintf("One whole run of the tests takes under %d seconds, so every green and done step runs the whole suite; "+
				"red runs the task's new tests.", int(suite.AlwaysWholeSeconds))
		default:
			a.TestsAtEachStep = fmt.Sprintf("Each step runs the tests that can tell whether it works: red the task's new tests, green and done the "+
				"ticket's tests. The whole suite runs at checkpoints: the last step of each lane, the join, the finish, and whenever %d times "+
				"its last run has passed since it last ran.", suite.CheckpointShare)
		}
	}
	var estimate suite.Estimate
	if found, _ := b.Record.Extra("estimate", &estimate); found {
		a.Estimate = estimate.Says
	}
	if planned != nil {
		l := &StartLanes{Count: len(planned.Lanes), Before: nonNil(planned.Plan.Before), After: nonNil(planned.Plan.After),
			Note: "Do the tasks before the lanes here, in order. When 'next' answers LANES, stop and report: the line starts one builder per " +
				"lane and joins them."}
		for _, e := range planned.Lanes {
			l.Lanes = append(l.Lanes, StartLane{Lane: e.Lane, Tasks: e.Tasks})
		}
		a.Lanes = l
	}
	a.Caches = b.Env().Notices() // said once, and only when a cache was pointed elsewhere
	number := b.Env().CheckoutNumber(b.Work())
	a.CheckoutNumber = map[string]int{commandenv.IndexVariable: number, commandenv.PortVariable: commandenv.PortBase(number)}
	return a, nil
}

// whereWords is one sentence on where this ticket is built.
func whereWords(b *core.Build) string {
	branch := work.Val(b.Info.Branch)
	if branch == "" {
		return fmt.Sprintf("Building in the ticket's own folder (%s). This ticket has no branch of its own.", b.Work())
	}
	return fmt.Sprintf("Building on the branch %s, in the ticket's own folder (%s). Every task is committed there, and nothing touches the main "+
		"branch until the merge station merges the approved ticket.", branch, b.Work())
}

// noTestCommandAtStart is where the start looked for a test command, and both ways forward.
func noTestCommandAtStart(b *core.Build) string {
	audit := "no test command in .factory/audit-report.json"
	path := filepath.Join(store.In(b.Project).Factory(), "audit-report.json")
	if !isFile(path) {
		audit = "no .factory/audit-report.json"
	} else if named := core.ReadAuditReport(b.Project).Commands["test"].Command; strings.HasPrefix(named, "builtin:") {
		audit = "only the audit's own check (" + named + "), which the build cannot run"
	}
	return fmt.Sprintf("No test command is known for %s, so building cannot start: every step after the start runs the tests. Nothing was "+
		"recorded and the ticket stays planned. The start looked at --test-cmd (not given), build.commands.test and audit.commands.test in "+
		".factory/config.json (neither set), and found %s. Either pass one to the start: %s start %s --test-cmd \"<command>\", or set "+
		"build.commands.test in .factory/config.json and start again. Use the command the plan or the project documents, or choose one. For a "+
		"hardening ticket that installs the test tool itself, name the command it will use once installed: it need not run yet. It can be "+
		"changed later while the build carries on: %s", b.ID, audit, core.Cmd, b.ID, core.SetCommandsHint(b.ID))
}

// baselineRedAfterMain is the start's refusal when the tests fail on the branch once main is merged into it.
func baselineRedAfterMain(b *core.Build, gate *core.Audit, last core.MainMerge, tail string) string {
	audited := ""
	if gate.Tier != nil {
		audited = core.ReadAuditReport(b.Project).Head
	}
	main := last.Main
	mainCommit := work.Val(last.MainCommit)
	tier := work.Val(gate.Tier)
	var why string
	switch {
	case (tier == "Gold" || tier == "Silver") && audited != "" && audited == mainCommit:
		why = "The audit found the tests in the project's own folder passing at this commit, so the failure comes from what the branch held from " +
			"grooming (its spec and contracts) together with the newer code on " + main + ". "
	case (tier == "Gold" || tier == "Silver") && audited != "":
		why = "The audit found the tests in the project's own folder passing at " + short10(audited) + ", and " + main + " has moved since: " +
			"either its newer code fails its own tests, or what the branch held from grooming (its spec and contracts) does not fit it. The " +
			"audit runs again before the next build to tell. "
	default:
		why = "Either " + main + "'s own tests fail at this commit (run the audit), or what the branch held from grooming (its spec and contracts) " +
			"does not fit the newer code on " + main + ". "
	}
	return "The tests fail on the ticket's branch now that " + main + " (" + short10(mainCommit) + ") is merged into the branch, so building " +
		"cannot start. Nothing has been built for this ticket yet, so its own work is not the cause. " + why + "Look at the output below. If " +
		"the test command is wrong, start again with --test-cmd \"<command>\". If the contracts no longer fit the newer code, a person has the " +
		"ticket planned again, which keeps everything: mach intent replan " + b.ID + " --reason \"<why>\".\n" + tail
}

var (
	frontMatterRE = regexp.MustCompile(`(?s)\A---\n(.*?)\n---`)
	labelsLineRE  = regexp.MustCompile(`(?m)^labels:[ \t]*(.*)$`)
	labelItemRE   = regexp.MustCompile(`"([^"]*)"|([^\s,\[\]"]+)`)
)

// ticketLabels are the ticket's labels: the inbox record's, then those of the local ticket file's front matter.
func ticketLabels(b *core.Build) []string {
	var inbox struct {
		Labels []string   `json:"labels"`
		Rest   store.Rest `json:"-"`
	}
	_, _ = store.ReadOr(filepath.Join(store.In(b.Project).Factory(), "inbox", b.ID+".json"), &inbox)
	labels := inbox.Labels
	data, err := os.ReadFile(filepath.Join(store.In(b.Project).Factory(), "tickets", b.ID+".md"))
	if err != nil {
		return labels
	}
	if front := frontMatterRE.FindStringSubmatch(string(data)); front != nil {
		if line := labelsLineRE.FindStringSubmatch(front[1]); line != nil {
			for _, m := range labelItemRE.FindAllStringSubmatch(line[1], -1) {
				labels = append(labels, m[1]+m[2])
			}
		}
	}
	return labels
}

// auditGate is the audit's judgement through the shared rule: Bronze blocks everything but repository hardening
// (0.38.1 audit_gate).
func auditGate(b *core.Build, hardening bool) (*core.Audit, error) {
	judged := work.Audit(b.Ctx, b.Project, b.Config, b.Now())
	switch judged.State {
	case "off":
		return &core.Audit{HumanReviewRequired: false, Note: "The audit gate is switched off in .factory/config.json."}, nil
	case "missing":
		return nil, refusal.New("audit-missing", "There is no audit report. Run the audit skill in the project's own folder first; building is gated on it.")
	case "stale":
		return nil, refusal.New("audit-stale", judged.Reason+" Run the audit skill in the project's own folder, then start the build.")
	}
	tier := work.Val(judged.Tier)
	if tier != "Gold" && tier != "Silver" {
		if !hardening {
			var blockers []string
			_ = store.Unmarshal(judged.Blockers, &blockers)
			return nil, refusal.Newf("audit-bronze", "The repository's readiness tier is Bronze, so autonomous building is blocked: %s Only tickets "+
				"labelled '%s' may be built until it is hardened.", strings.Join(blockers, " "), HardeningLabel)
		}
		return &core.Audit{Tier: judged.Tier, HumanReviewRequired: true, Note: "Bronze repository: allowed because this is a hardening ticket. A person must review it."}, nil
	}
	if tier == "Silver" {
		return &core.Audit{Tier: judged.Tier, HumanReviewRequired: true, Note: "Silver: a person must review before merge."}, nil
	}
	return &core.Audit{Tier: judged.Tier, Note: "Gold."}, nil
}

// ensureIsolated gives a ticket groomed before the repository had history its own working copy now (0.38.1
// ensure_isolated).
func ensureIsolated(b *core.Build) error {
	if b.Info.Isolation == "worktree" {
		return nil
	}
	if !b.GitOK(b.Project, "rev-parse", "--verify", "-q", "HEAD") {
		return refusal.New("no-history", "The repository has no commits, so the ticket cannot have a working copy of its own. Commit the project, "+
			"including specs/slices/ and any contracts, then start the build.")
	}
	spec := work.Val(b.Info.SpecPath)
	tracked := spec != "" && b.GitOK(b.Project, "ls-files", "--error-unmatch", "--", spec)
	if !tracked || b.GitOut(b.Project, "status", "--porcelain", "--", spec) != "" {
		return refusal.Newf("spec-uncommitted", "This ticket was groomed before the repository had history. Commit %s and its contracts on the "+
			"main branch, then start the build.", spec)
	}
	if !b.GitOK(b.Project, "check-ignore", "-q", ".factory/worktrees/probe") {
		common := b.GitOut(b.Project, "rev-parse", "--git-common-dir")
		if !filepath.IsAbs(common) {
			common = filepath.Join(b.Project, common)
		}
		exclude := filepath.Join(common, "info", "exclude")
		if err := os.MkdirAll(filepath.Dir(exclude), 0o755); err != nil {
			return err
		}
		f, err := os.OpenFile(exclude, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			return err
		}
		_, err = f.WriteString("\n" + excludeLine + "\n")
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return err
		}
	}
	branch := work.Val(b.Info.Branch)
	if branch == "" {
		branch = "feature/" + b.ID
	}
	made, err := workspace.CreateCheckout(b.Ctx, b.Project, b.File("repo"), branch, "", b.Now())
	if err != nil {
		var e *workspace.Error
		if errors.As(err, &e) {
			return refusal.New("worktree-failed", "The build did not start, and no work happens in the project root instead. "+e.Message)
		}
		return err
	}
	if made.Notice != "" {
		b.Warn("note: %s", made.Notice)
	}
	return b.UpdateInfo(func(c *work.Cell) error {
		c.Isolation, c.Branch, c.Checkout, c.Note = "worktree", &branch, made.Checkout, ""
		return nil
	})
}
