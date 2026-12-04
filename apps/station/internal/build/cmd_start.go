package build

// build.py's start: no_test_command_at_start, start_setup, where_words and cmd_start.

import (
	"strconv"
	"strings"

	"mach/station/internal/adr"
	"mach/station/internal/commandenv"
	"mach/station/internal/pyjson"
)

// NoTestCommandAtStart is no_test_command_at_start(cell): where the start looked for a test command, and both ways forward.
func NoTestCommandAtStart(cell *Cell) string {
	report := pyjson.Dict(LoadJSON(pyjson.Join(cell.Project, ".factory", "audit-report.json"), nil))
	var named any
	if report != nil {
		named = OrEmpty(OrEmpty(report.Get("commands")).Get("test")).Get("command")
	}
	audit := "no test command in .factory/audit-report.json"
	if report == nil {
		audit = "no .factory/audit-report.json"
	} else if s, ok := named.(string); ok && strings.HasPrefix(s, "builtin:") {
		audit = "only the audit's own check (" + s + "), which the build cannot run"
	}
	return "No test command is known for " + cell.TicketID + ", so building cannot start: every step after the start runs the tests. Nothing was " +
		"recorded and the ticket stays planned. The start looked at --test-cmd (not given), build.commands.test and audit.commands.test in " +
		".factory/config.json (neither set), and found " + audit + ". Either pass one to the start: build.py start " + cell.TicketID + " --test-cmd " +
		"\"<command>\", or set build.commands.test in .factory/config.json and start again. Use the command the plan or the project documents, " +
		"or choose one. For a hardening ticket that installs the test tool itself, name the command it will use once installed: it need " +
		"not run yet. It can be changed later while the build carries on: " + SetCommandsHint(cell.TicketID)
}

// StartSetup is start_setup(cell, args, earlier): the start's setup command recorded and run in the ticket's checkout before
// the baseline, unless it already ran there on these dependency files. nil (None) for a build without one.
func StartSetup(cell *Cell, args *Args, earlier any) (*pyjson.Map, error) {
	command := pyjson.Strip(FindCommand(cell, "setup", Str(args.SetupCmd)))
	if command == "" {
		return nil, nil
	}
	if _, err := pyjson.ShlexSplit(command); err != nil {
		return nil, Refuse("The setup command cannot be read as a command ("+err.Error()+"): check its quotes. Nothing was recorded.", "command-unparsable")
	}
	cell.State.Set("setup_cmd", command)
	if pyjson.Dict(earlier) != nil {
		cell.State.Set("setup_runs", earlier)
	}
	ran, err := EnsureSetup(cell, false, false, true)
	if err != nil {
		return nil, err
	}
	if ran != nil { // kept at once, so a start refused below (a failing baseline, say) does not set the checkout up again
		kept := LoadJSON(cell.StatePath, pyjson.NewMap())
		if !pyjson.Truthy(kept) {
			kept = pyjson.NewMap()
		}
		keptMap := pyjson.Dict(kept)
		if keptMap == nil {
			Raise(&ValueError{Msg: "TypeError: build.json is not a dict"})
		}
		keptMap.Set("setup_runs", Key(cell.State, "setup_runs"))
		if err := needWriteJSON(cell.StatePath, keptMap); err != nil {
			return nil, err
		}
	}
	if ran == nil {
		return pyjson.M("command", command, "ran", false, "why", "It already ran in this checkout, and its dependency files have not changed since."), nil
	}
	return pyjson.M("command", command, "ran", true, "seconds", Key(ran, "seconds"), "dependency_files", len(pyList(Key(ran, "files")))), nil
}

// WhereWords is where_words(cell): one sentence on where this ticket is built.
func WhereWords(cell *Cell) string {
	branch := cell.Info.Get("branch")
	if !pyjson.Truthy(branch) {
		return "Building in the ticket's own folder (" + cell.Work() + "). This ticket has no branch of its own."
	}
	return "Building on the branch " + pyjson.PyStr(branch) + ", in the ticket's own folder (" + cell.Work() + "). Every task is committed there, and nothing " +
		"touches the main branch until the merge station merges the approved ticket."
}

// CmdStart is cmd_start: the start of a build.
func CmdStart(cell *Cell, args *Args) (int, error) {
	stage := cell.Info.Get("stage")
	if pyjson.Truthy(cell.State.Get("tasks")) && (pyjson.Equal(stage, "building") || pyjson.Equal(stage, "built")) {
		return 0, Refuse("Building already started for "+cell.TicketID+" (stage: "+pyjson.PyStr(stage)+"). Use 'next' to continue, or 'revise' after a rejected review. "+
			"To give the build its test command, or change it, while it carries on: "+SetCommandsHint(cell.TicketID), "already-started")
	}
	if !pyjson.Equal(stage, "planned") {
		return 0, Refuse("The ticket's stage is '"+pyjson.PyStr(stage)+"', not 'planned'. The intent skill must finish the spec, contracts and plan first.", "wrong-stage")
	}
	gate, err := AuditGate(cell)
	if err != nil {
		return 0, err
	}
	// The start never accepts a build it cannot carry on: every later step runs the tests.
	if FindCommand(cell, "test", Str(args.TestCmd)) == "" {
		return 0, Refuse(NoTestCommandAtStart(cell), "no-test-command")
	}
	if err := EnsureIsolated(cell); err != nil {
		return 0, err
	}
	spec := pyjson.Join(cell.Work(), pyjson.PyStr(cell.Info.Get("spec_path")))
	specOK := pyjson.IsFile(spec)
	if specOK {
		digest, err := specDigest(spec)
		if err != nil {
			return 0, err
		}
		specOK = pyjson.Equal(digest, cell.Info.Get("spec_sha256"))
	}
	if !specOK {
		return 0, Refuse("The slice spec changed after it was finalized. Regroom the ticket with the intent skill before building.", "spec-changed")
	}
	planPath := pyjson.Join(cell.Root, "plan.md")
	if !pyjson.IsFile(planPath) || !pyjson.IsFile(pyjson.Join(cell.Root, "spec.json")) {
		return 0, Refuse("plan.md or spec.json is missing from the ticket's folder.", "plan-missing")
	}
	planText, err := pyjson.ReadText(planPath)
	if err != nil {
		return 0, err
	}
	tasks, _ := ParsePlan(planText)
	if len(tasks) == 0 {
		return 0, Refuse("plan.md has no tasks.", "plan-empty")
	}
	if dirty := needChangedFiles(cell); len(dirty) > 0 {
		return 0, Refuse("The ticket's checkout has uncommitted changes ("+strings.Join(bHead(dirty, 5), ", ")+"), and building starts from a clean checkout. Nothing was recorded. "+
			"A person commits them on "+pyjson.PyStr(bFirstTruthy(cell.Info.Get("branch"), "its branch"))+" in "+cell.Work()+", or "+
			SetAsideHint(cell.Work(), cell.TicketID, "before the build")+"; then start again.", "uncommitted-changes")
	}
	waiting := []any{}
	if pyjson.Equal(cell.Info.Get("risk"), "High") {
		if waiting, err = adr.PendingAcceptance(cell.Info); err != nil {
			return 0, err
		}
	}
	if len(waiting) > 0 {
		names := make([]string, len(waiting))
		for i, item := range waiting {
			names[i] = pyjson.PyStr(item)
		}
		return 0, Refuse("This High-risk ticket's plan proposes "+strings.Join(names, ", ")+", and no engineer has accepted it yet. The build waits for that "+
			"acceptance (cell.py adr-accept, on a person's word).", "adr-not-accepted")
	}
	if conflict := pyjson.Dict(cell.Info.Get("adr_conflict")); conflict != nil {
		return 0, Refuse("The plan cannot follow "+pyjson.PyStr(conflict.Get("adr"))+", and an engineer has not decided yet.", "adr-conflict")
	}
	for _, task := range tasks {
		task.Set("status", "pending")
	}
	// A start refused after an earlier merge (a failing suite) keeps that merge on the branch: carry its record forward.
	merges := []any{}
	if pyjson.Equal(cell.Info.Get("isolation"), "worktree") {
		for _, raw := range pyList(cell.State.Get("main_merges")) {
			item := pyjson.Dict(raw)
			if item != nil && pyjson.Equal(item.Get("when"), "start") && isAncestor(cell, bStrOr(item.Get("merge_commit"))) {
				merges = append(merges, item)
			}
		}
	}
	synced, err := BringUpToDate(cell, "start", 0, nil, "")
	if err != nil {
		return 0, err
	}
	if synced != nil {
		seen := false
		for _, item := range merges {
			if pyjson.Equal(item.(*pyjson.Map).Get("merge_commit"), synced.Get("merge_commit")) {
				seen = true
				break
			}
		}
		if !seen {
			merges = append(merges, synced)
		}
		cell.State.Set("main_merges", merges)
		if err := cell.Save(); err != nil { // recorded at once: the merge stays on the branch even if the start is refused below
			return 0, err
		}
	}
	earlierSetup := cell.State.Get("setup_runs")
	earlierBrief := cell.State.Get("brief")
	earlierFetch := cell.State.Get("main_fetch")
	labels, err := TicketLabels(cell)
	if err != nil {
		return 0, err
	}
	hardening := containsValue(labels, HardeningLabel)
	cell.State = pyjson.M(
		"ticket_id", cell.TicketID, "slice_id", cell.Info.Get("slice_id"), "loop", 0, "started_at", NowISO(),
		"baseline", pyjson.Strip(Git(cell.Work(), "rev-parse", "HEAD").Stdout), "audit", gate, "hardening", hardening,
		"test_cmd", bNoneIfEmpty(FindCommand(cell, "test", Str(args.TestCmd))), "lint_cmd", bNoneIfEmpty(FindCommand(cell, "lint", Str(args.LintCmd))),
		"suite", "unknown", "tasks", bMapList(tasks), "test_files", []any{}, "deviations", []any{}, "main_merges", merges,
		"update_from_main", UpdateFromMainEnabled(cell))
	if pyjson.Dict(earlierFetch) != nil {
		cell.State.Set("main_fetch", earlierFetch)
	}
	setup, err := StartSetup(cell, args, earlierSetup)
	if err != nil {
		return 0, err
	}
	baseline := pyjson.M("skipped", "Hardening ticket with no test command yet.")
	switch {
	case hardening && !Given(args.NoBaseline) && pyjson.Truthy(cell.State.Get("test_cmd")):
		// A hardening ticket may start from a failing or missing suite; record what it started from.
		ran, err := RunTests(cell)
		if err != nil {
			refusal, ok := AsBuildError(err)
			if !ok {
				return 0, err
			}
			baseline = pyjson.M("skipped", "Hardening ticket: the test command could not run at the start ("+refusal.Message+").")
			break
		}
		baseline = ran
		passed := pyjson.Truthy(Key(baseline, "passed"))
		if passed {
			cell.State.Set("suite", "green")
			baseline.Set("note", "Hardening ticket: started from a passing suite.")
		} else {
			cell.State.Set("suite", "red")
			if pyjson.Equal(Key(baseline, "exit_code"), 124) {
				baseline.Set("note", "Hardening ticket: "+needLimitWords(cell, baseline, "carry on", "the whole suite"))
			} else {
				baseline.Set("note", "Hardening ticket: the suite was already failing at the start.")
			}
		}
		if passed {
			baseline.Set("failing_at_start", "")
		} else {
			baseline.Set("failing_at_start", Key(baseline, "output_tail"))
		}
	case Given(args.NoBaseline):
		if !hardening && Key(gate, "tier") != nil {
			return 0, Refuse("--no-baseline is only for a project that has no test suite yet; this repository passed its audit, so its tests must pass on the ticket's branch.", "no-baseline-not-allowed")
		}
		baseline = pyjson.M("skipped", *args.NoBaseline)
		cell.Deviation(nil, "no-baseline", *args.NoBaseline)
	case !hardening:
		if baseline, err = needBaselineRun(cell); err != nil {
			return 0, err
		}
		passed := pyjson.Truthy(Key(baseline, "passed"))
		if !passed {
			// A reason to doubt the audit: the next ticket's route runs it again before another build (audit_state.py).
			code := "baseline-red"
			if len(merges) > 0 {
				code = "baseline-red-after-main"
			}
			MarkAuditDue(cell, code)
		}
		if !passed && len(merges) > 0 {
			return 0, Refuse(baselineRedAfterMain(cell, gate, merges[len(merges)-1].(*pyjson.Map), pyjson.PyStr(Key(baseline, "output_tail"))), "baseline-red-after-main")
		}
		if !passed {
			behind := pyjson.Equal(cell.Info.Get("isolation"), "worktree") && !isAncestor(cell, pyjson.Strip(Git(cell.Project, "rev-parse", "HEAD").Stdout))
			where := "The ticket's branch is up to date with the project's own folder, so the tests in the project's own folder fail too: run the audit, and harden the repository first."
			if behind {
				where = "The ticket's branch was not brought up to date with the project's own folder (build.update_from_main is off), so this is the branch's own state."
			}
			return 0, Refuse("The tests already fail on the ticket's branch before any change, so building cannot start. Nothing was recorded for this build; "+
				"the readiness audit is marked due, so it runs again before the next build. "+where+
				" If the test command itself is wrong ("+pyjson.PyStr(cell.State.Get("test_cmd"))+"), start again with --test-cmd \"<command>\".\n"+
				pyjson.PyStr(Key(baseline, "output_tail")), "baseline-red")
		}
		cell.State.Set("suite", "green")
		check, err := needCalibrateTestFile(cell)
		if err != nil {
			return 0, err
		}
		cell.State.Set("test_file_check", check)
		needRememberPythonCheck(cell, check)
	}
	cell.State.Set("suite_mode", needSuiteMode(cell))
	cell.State.SetDefault("test_time", pyjson.M("focused_runs", 0, "focused_seconds", 0.0))
	var limit, runners *pyjson.Map
	if bIsNumber(baseline.Get("seconds")) {
		if limit, err = needLimitAtStart(cell, baseline); err != nil {
			return 0, err
		}
	}
	if cell.State.Get("test_file_check") != nil {
		if runners, err = needRunnersAtStart(cell, tasks); err != nil {
			return 0, err
		}
	}
	checks, err := needRecordChecksAtStart(cell, args) // the format command, and lint's state before any change, beside the baseline
	if err != nil {
		return 0, err
	}
	planned, err := needPlanLanesAtStart(cell, planText, args)
	if err != nil {
		return 0, err
	}
	if planned != nil {
		cell.State.Set("lanes", planned)
	}
	kept := pyjson.NewMap()
	for _, k := range baseline.Keys() {
		if k != "output_tail" && k != "output" && k != "limit_seconds" {
			kept.Set(k, baseline.Get(k))
		}
	}
	cell.State.Set("baseline_run", kept)
	estimate, err := needEstimateAtStart(cell, pyjson.Truthy(runners) && pyjson.Truthy(Key(runners, "fast")))
	if err != nil {
		return 0, err
	}
	if estimate != nil {
		cell.State.Set("estimate", estimate)
	}
	cell.Info.Update(pyjson.M("stage", "building", "human_review_required", pyjson.Truthy(Key(gate, "human_review_required")) || pyjson.Equal(cell.Info.Get("risk"), "High")))
	brief := EnsureBrief(cell, pyjson.Dict(earlierBrief)) // written again only when what it says changed
	if err := cell.Save(); err != nil {
		return 0, err
	}
	if err := cell.SaveInfo(); err != nil {
		return 0, err
	}
	Telemetry(cell.Root, "gate.evaluated", "build", func() any {
		return pyjson.M("gate", "build.start", "outcome", "pass", "reason_code", nil, "overridden_by_reason", false, "audit_tier", gate.Get("tier"))
	})
	cell.ReportOverrides(nil)
	taskCount := len(tasks)
	Telemetry(cell.Root, "station.entered", "build", func() any {
		data := pyjson.M("stage", "building", "tasks", taskCount, "synced_with_main", synced != nil)
		if synced != nil && pyjson.Equal(synced.Get("by"), "builder") {
			data.Set("resolved_by_builder", true)
		}
		return data
	})
	inForce, err := AdrsInForce(cell)
	if err != nil {
		return 0, err
	}
	alone := cell.State.Get("test_file_check")
	if !pyjson.Truthy(alone) {
		alone = pyjson.M("trusted", false, "why", "no passing baseline run to check a single-file run against")
	}
	answer := pyjson.M(
		"status", "STARTED", "ticket_id", cell.TicketID, "workdir", cell.Work(), "branch", cell.Info.Get("branch"),
		"where", WhereWords(cell),
		"tasks", taskCount, "test_cmd", Key(cell.State, "test_cmd"), "lint_cmd", Key(cell.State, "lint_cmd"), "audit", gate,
		"new_tests_run_alone", alone,
		"suite_mode", Key(cell.State, "suite_mode"),
		"adrs", inForce)
	if brief != nil {
		answer.Set("brief", pyjson.Join(cell.Root, Brief))
	}
	answer.Set("synced_with_main", MergeNote(synced))
	answer.Update(MainWords(cell, synced))
	answer.Set("next", pyjson.PyStr(Key(tasks[0], "id"))+" ["+pyjson.PyStr(Key(tasks[0], "kind"))+"]")
	if setup != nil {
		answer.Set("setup", setup)
	}
	if runners != nil {
		focused := pyjson.Dict(Key(runners, "runners"))
		answer.Set("focused", focused.Copy())
		if needSuiteMode(cell) == "every-task" {
			answer.Set("tests_at_each_step", "build.suite is every-task: every green and done step runs the whole suite, as before 0.36.0.")
		} else if note := Key(runners, "note"); pyjson.Truthy(note) {
			answer.Set("tests_at_each_step", note)
		} else if seconds := bFirstTruthy(baseline.Get("seconds"), int64(0)); bFloat(seconds) < needAlwaysWholeSeconds {
			answer.Set("tests_at_each_step", "One whole run of the tests takes under "+strconv.Itoa(int(needAlwaysWholeSeconds))+" seconds, so every green and done "+
				"step runs the whole suite; red runs the task's new tests.")
		} else {
			answer.Set("tests_at_each_step", "Each step runs the tests that can tell whether it works: red the task's new tests, green and done "+
				"the ticket's tests. The whole suite runs at checkpoints: the last step of each lane, the join, the "+
				"finish, and whenever "+strconv.Itoa(needCheckpointShare)+" times its last run has passed since it last ran.")
		}
	}
	if limit != nil {
		answer.Set("time_limit", limit)
	}
	if estimate != nil {
		answer.Set("estimate", Key(estimate, "says"))
	}
	if planned != nil {
		lanes := []any{}
		for _, raw := range pyList(Key(planned, "lanes")) {
			entry := pyjson.Dict(raw)
			lanes = append(lanes, pyjson.M("lane", Key(entry, "lane"), "tasks", Key(entry, "tasks")))
		}
		plan := pyjson.Dict(Key(planned, "plan"))
		answer.Set("lanes", pyjson.M("count", len(pyList(Key(planned, "lanes"))), "lanes", lanes,
			"before", Key(plan, "before"), "after", Key(plan, "after"),
			"note", "Do the tasks before the lanes here, in order. When 'next' answers LANES, stop and report: the line starts "+
				"one builder per lane and joins them."))
	}
	for _, k := range checks.Keys() {
		if v := checks.Get(k); pyjson.Truthy(v) {
			answer.Set(k, v)
		}
	}
	if notices := commandenv.Notices(cell.Project); len(notices) > 0 { // said once, and only when a cache was pointed elsewhere
		answer.Set("caches", bAnyList(notices))
	}
	number := commandenv.CheckoutNumber(cell.Work(), nil) // the number every project command in this checkout gets, to build a port from
	answer.Set("checkout_number", pyjson.M(commandenv.IndexVariable, number, commandenv.PortVariable, commandenv.PortBase(number)))
	Answer(answer, true)
	return 0, nil
}

// baselineRedAfterMain is the start's refusal when the tests fail on the branch once main is merged into it.
func baselineRedAfterMain(cell *Cell, gate, last *pyjson.Map, tail string) string {
	var audited any
	if pyjson.Truthy(gate.Get("tier")) {
		audited = OrEmpty(LoadJSON(pyjson.Join(cell.Project, ".factory", "audit-report.json"), pyjson.NewMap())).Get("head")
	}
	main := pyjson.PyStr(last.Get("main"))
	goldOrSilver := pyjson.Equal(gate.Get("tier"), "Gold") || pyjson.Equal(gate.Get("tier"), "Silver")
	var why string
	switch {
	case goldOrSilver && pyjson.Truthy(audited) && pyjson.Equal(audited, last.Get("main_commit")):
		why = "The audit found the tests in the project's own folder passing at this commit, so the failure comes from what the branch held from grooming " +
			"(its spec and contracts) together with the newer code on " + main + ". "
	case goldOrSilver && pyjson.Truthy(audited):
		why = "The audit found the tests in the project's own folder passing at " + bFirst(pyjson.PyStr(audited), 10) + ", and " + main + " has moved since: either its newer " +
			"code fails its own tests, or what the branch held from grooming (its spec and contracts) does not fit it. The audit runs again " +
			"before the next build to tell. "
	default:
		why = "Either " + main + "'s own tests fail at this commit (run the audit), or what the branch held from grooming (its spec and " +
			"contracts) does not fit the newer code on " + main + ". "
	}
	return "The tests fail on the ticket's branch now that " + main + " (" + bFirst(pyjson.PyStr(last.Get("main_commit")), 10) + ") is merged into the branch, so building cannot start. " +
		"Nothing has been built for this ticket yet, so its own work is not the cause. " + why +
		"Look at the output below. If the test command is wrong, start again with --test-cmd \"<command>\". If the contracts no longer " +
		"fit the newer code, a person has the ticket planned again, which keeps everything: cell.py replan " + cell.TicketID + " --reason \"<why>\".\n" + tail
}
