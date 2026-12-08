package build

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"mach/internal/cli"
	"mach/internal/refusal"
	"mach/internal/station/build/core"
	"mach/internal/station/build/plan"
	"mach/internal/station/build/suite"
	"mach/internal/work"
)

// StepAnswer is what red, green and done answer once a task is done.
type StepAnswer struct {
	Status    string  `json:"status"` // "DONE"
	Task      string  `json:"task"`
	Commit    *string `json:"commit"` // the task's commit, shortened; null when the task needed none
	Recovered bool    `json:"recovered,omitzero"`
	Note      string  `json:"note"`
	Suite     string  `json:"suite"`
	Next      string  `json:"next"`
}

func (a *StepAnswer) Words() string {
	commit := "no commit"
	if a.Commit != nil {
		commit = "commit " + *a.Commit
	}
	head := fmt.Sprintf("%s is done (%s).", a.Task, commit)
	if a.Recovered {
		head = fmt.Sprintf("%s was already committed by a step that stopped before recording it (%s); it is recorded now.", a.Task, commit)
	}
	return lines(head, a.Note, "The suite is "+a.Suite+".", "Next: "+a.Next)
}

func (s *station) runRed(c *cli.Call, o *Options) (any, error) {
	b, err := s.open(c, o.Ticket)
	if err != nil {
		return nil, err
	}
	return s.Red(b, o)
}

func (s *station) runGreen(c *cli.Call, o *Options) (any, error) {
	b, err := s.open(c, o.Ticket)
	if err != nil {
		return nil, err
	}
	return s.withAttempts(b, o, "green", s.greenStep)
}

func (s *station) runDone(c *cli.Call, o *Options) (any, error) {
	b, err := s.open(c, o.Ticket)
	if err != nil {
		return nil, err
	}
	return s.withAttempts(b, o, "done", s.doneStep)
}

// Red is a [test] task's new test, seen failing (0.38.1 cmd_red).
func (s *station) Red(ticket *core.Build, o *Options) (any, error) {
	b, err := s.route(ticket, o.Task, o.Holder, "red")
	if err != nil {
		return nil, err
	}
	if done, err := s.reachedByRecovery(b, o.Task, "red"); err != nil || done != nil {
		return recoveredAnswer(b, done), err
	}
	task, err := s.take(b, o.Task, "red")
	if err != nil {
		return nil, err
	}
	files, _ := writtenAhead(b, task, b.ChangedFiles())
	if o.WrittenEarly != "" {
		// An earlier task committed this task's test along with its own. Nothing is left to write; the reviewers are told.
		if len(files) > 0 {
			return nil, refusal.Newf("written-early-has-changes", "--written-early is for a test that is already committed, but %s has uncommitted changes: %s.",
				task.ID, strings.Join(files, ", "))
		}
		if len(b.Record.TestFiles) == 0 {
			return nil, refusal.New("written-early-no-test", "--written-early needs an earlier committed test; none has been committed yet.")
		}
		b.Deviation(task.ID, "test-written-early", o.WrittenEarly)
		s.doneWithoutCommit(b, task, "not-run", "No change: its test was committed by an earlier task. "+o.WrittenEarly)
		return s.finishWithoutCommit(b, task, "red", "not-run")
	}
	if err := s.checkScope(b, task, files, o); err != nil {
		return nil, err
	}
	if len(task.IDs) > 0 && !b.Record.Hardening {
		// The finish needs every spec ID named by a test. Checked here too, while this test can still be edited.
		missing, respelled := unnamedIDs(b, task.IDs, append(slices.Clone(b.Record.TestFiles), files...))
		if len(missing) > 0 {
			also := ""
			if len(respelled) > 0 {
				also = " (found in another spelling: " + strings.Join(respelled, ", ") + ")"
			}
			return nil, refusal.Newf("red-ids-not-named", "%s: the plan gives this test %s, but no test names %s%s. %s Add it to the test you just "+
				"wrote, then run this step again.", task.ID, strings.Join(task.IDs, ", "), strings.Join(missing, ", "), also, IDSpelling)
		}
	}
	tests := s.suite(b)
	// A test task asks one thing: does the new test fail? Where each new test can be run on its own, each is.
	mine, err := tests.RunThisTasksTests(files)
	if err != nil {
		return nil, err
	}
	if mine != nil {
		return s.redOneByOne(b, task, files, mine, o)
	}
	// Every runner whose single-file run this build trusts runs only the new test files. A pass there, or no trusted
	// run, falls back to the whole suite, judged as before.
	alone, _, err := tests.FocusedPlan(files, true)
	if err != nil {
		return nil, err
	}
	var result *suite.Run
	if len(alone) > 0 {
		if result, err = tests.RunFocused(alone, true); err != nil {
			return nil, err
		}
		result.Scope = suite.ScopeNew
		if result.TimedOut() {
			return nil, refusal.New(suite.LimitCode, task.ID+": "+tests.LimitWords(result, "run this step again", "the run of the new tests"))
		}
		if result.Passed {
			result = nil
		}
	}
	if result == nil {
		if result, err = tests.RunTests(nil); err != nil {
			return nil, err
		}
		result.Scope = suite.ScopeWhole
		if result.TimedOut() {
			return nil, refusal.New(suite.LimitCode, task.ID+": "+tests.LimitWords(result, "run this step again", "the whole suite"))
		}
	}
	note := "Seen failing before the implementation."
	if result.Passed {
		if o.Covered == "" {
			return nil, refusal.New("red-before-green", task.ID+": the suite passes with the new test, so the test was never seen failing. Either "+
				"it does not exercise new behavior (check that it runs and asserts what the task says), or earlier work already satisfies it. If "+
				"earlier work satisfies it, rerun with --covered \"<which task and why>\"; the reviewers are told.")
		}
		b.Deviation(task.ID, "test-passed-first-run", o.Covered)
		note = "Passed on its first run: " + o.Covered
	} else {
		// A red only counts if the new test took part in it.
		var named []string
		for _, name := range files {
			if stem := stemOf(name); filepath.Ext(name) != "" && stem != "__init__" && stem != "conftest" {
				named = append(named, stem)
			}
		}
		named = sortedSet(named)
		mentioned := false
		for _, stem := range named {
			if strings.Contains(result.Output, stem) {
				mentioned = true
				break
			}
		}
		if len(named) > 0 && !mentioned {
			if o.UnrelatedFailure == "" {
				return nil, refusal.New("red-attribution", task.ID+": the suite fails, but its output never mentions the test you wrote ("+
					strings.Join(named, ", ")+"), so it may be failing before it reaches that test: a wrong test command, a folder the runner cannot "+
					"load, or an unrelated error. Read the output below. If the test command is wrong, give the right one and run this step again ("+
					core.SetCommandsHint(b.ID)+"); the test you wrote is kept. If the project's layout is wrong, that is a plan defect to report. "+
					"If the failure really is your test's, rerun with --unrelated-failure \"<how you know>\"; the reviewers are told.\n"+result.OutputTail)
			}
			b.Deviation(task.ID, "red-not-attributed", o.UnrelatedFailure)
		}
		b.Record.Suite = "red"
	}
	b.Record.TestFiles = sortedSet(append(b.Record.TestFiles, files...))
	if result.Passed {
		task.FirstRun, task.FailureTail = "pass", ""
	} else {
		task.FirstRun, task.FailureTail = "fail", failureExcerpt(result.Output, stems(files))
	}
	return s.complete(b, task, files, result, note)
}

// redOneByOne judges a red by each of the task's new tests run on its own.
func (s *station) redOneByOne(b *core.Build, task *core.Task, files []string, mine *suite.TaskTests, o *Options) (any, error) {
	s.suite(b).CountFocused(mine.Seconds)
	task.TestsFirstRun = core.Raw(map[string][]string{"failed": nonNil(mine.Failed), "passed": nonNil(mine.Passed)})
	result := &suite.Run{ExitCode: 0, Seconds: mine.Seconds, Passed: len(mine.Failed) == 0, Output: mine.Output,
		OutputTail: core.Excerpt(mine.Output, core.ExcerptLimit), Scope: suite.ScopeNew}
	if len(mine.Failed) > 0 {
		result.ExitCode = 1
	}
	note := "Seen failing before the implementation."
	if len(mine.Passed) > 0 {
		names := strings.Join(mine.Passed[:min(8, len(mine.Passed))], ", ")
		if len(mine.Passed) > 8 {
			names += fmt.Sprintf(" and %d more", len(mine.Passed)-8)
		}
		if o.Covered == "" {
			return nil, refusal.Newf("red-before-green", "%s: %d of this task's %d new test(s) already pass before any code is written (%s), so they "+
				"were never seen failing. Either they do not exercise new behavior, or earlier work already satisfies them. If earlier work "+
				"satisfies them, rerun with --covered \"<which task and why>\"; the reviewers are told.", task.ID, len(mine.Passed),
				len(mine.Passed)+len(mine.Failed), names)
		}
		b.Deviation(task.ID, "test-passed-first-run", o.Covered+" (passing on first run: "+names+")")
		if len(mine.Failed) == 0 {
			note = "Passed on its first run: " + o.Covered
		} else {
			note = fmt.Sprintf("%d seen failing; %d passed on first run: %s", len(mine.Failed), len(mine.Passed), o.Covered)
		}
	} else if o.Covered != "" {
		note += " (--covered was given but not needed: every new test fails, so nothing was recorded for it.)"
	}
	if len(mine.Failed) > 0 {
		b.Record.Suite = "red"
	}
	b.Record.TestFiles = sortedSet(append(b.Record.TestFiles, files...))
	if len(mine.Failed) > 0 {
		task.FirstRun, task.FailureTail = "fail", failureExcerpt(mine.Output, stems(files))
	} else {
		task.FirstRun, task.FailureTail = "pass", ""
	}
	return s.complete(b, task, files, result, note)
}

// withAttempts is green's and done's shared shape: route, recovery, take, then the step; a refusal is counted on the
// task (0.38.1 refused_attempt).
func (s *station) withAttempts(ticket *core.Build, o *Options, step string, run func(b *core.Build, task *core.Task, o *Options) (any, error)) (any, error) {
	b, err := s.route(ticket, o.Task, o.Holder, step)
	if err != nil {
		return nil, err
	}
	if done, err := s.reachedByRecovery(b, o.Task, step); err != nil || done != nil {
		return recoveredAnswer(b, done), err
	}
	task, err := s.take(b, o.Task, step)
	if err != nil {
		return nil, err
	}
	value, err := run(b, task, o)
	if err != nil {
		return nil, s.suite(b).RefusedAttempt(task, err)
	}
	return value, nil
}

func (s *station) greenStep(b *core.Build, task *core.Task, o *Options) (any, error) {
	files, _ := writtenAhead(b, task, b.ChangedFiles())
	if o.AlreadyDone != "" {
		return s.greenAlreadyDone(b, task, files, o.AlreadyDone)
	}
	if err := s.checkScope(b, task, files, o); err != nil {
		return nil, err
	}
	result, err := s.suite(b).JudgeStep("green", task, files)
	if err != nil {
		return nil, err
	}
	// Tests first: failing tests whose code is still to come do not hold this task; its own must pass.
	expected, stillRed := "", false
	if !result.Passed {
		if expected, stillRed = s.redAsExpected(b, task, result); !stillRed {
			return nil, refusal.New("suite-red", task.ID+": "+suite.JudgedWords(result, "the suite does not pass yet", "the ticket's tests do not pass yet")+
				", so nothing was committed."+spaced(result.RanTwice)+result.SinceWords+"\n"+result.OutputTail)
		}
	}
	checked, err := s.checksAtGreen(b, task) // the lint command (and, for a fix task, the format check); refuses before any commit
	if err != nil {
		return nil, err
	}
	b.Record.Suite = "green"
	note := suite.JudgedWords(result, "Suite green.", "The ticket's tests pass; the whole suite runs at the next checkpoint.") +
		suite.FlakyWords(result) + result.HeavyWords + checked
	if stillRed {
		b.Record.Suite = "red"
		note = strings.TrimSpace(expected) + checked
	}
	return s.complete(b, task, files, result, note)
}

func (s *station) doneStep(b *core.Build, task *core.Task, o *Options) (any, error) {
	files, _ := writtenAhead(b, task, b.ChangedFiles())
	if err := s.checkScope(b, task, files, o); err != nil {
		return nil, err
	}
	var result *suite.Run
	note := "Committed while tests are still red for the next implementation task."
	switch b.Record.Suite {
	case "green":
		var err error
		if result, err = s.suite(b).JudgeStep("done", task, files); err != nil {
			return nil, err
		}
		if expected, stillRed := s.redAsExpected(b, task, result); !result.Passed && stillRed {
			note = strings.TrimSpace(expected)
			break
		}
		if !result.Passed {
			return nil, refusal.New("suite-broken", task.ID+": "+suite.JudgedWords(result, "the suite was green and this change broke it",
				"the ticket's tests were passing and this change broke them")+", so nothing was committed."+spaced(result.RanTwice)+
				result.SinceWords+"\n"+result.OutputTail)
		}
		note = suite.JudgedWords(result, "Suite still green.", "The ticket's tests still pass; the whole suite runs at the next checkpoint.") +
			suite.FlakyWords(result) + result.HeavyWords
	case "unknown":
		note = "Committed before the suite exists."
	}
	return s.complete(b, task, files, result, note)
}

// greenAlreadyDone is an [impl] task whose code an earlier task already wrote (0.38.1 green_already_done).
func (s *station) greenAlreadyDone(b *core.Build, task *core.Task, files []string, reason string) (any, error) {
	if len(files) > 0 {
		return nil, refusal.Newf("already-done-has-changes", "--already-done is for an [impl] task that has nothing left to change, but %s has "+
			"uncommitted changes: %s. Complete it with 'green' without the flag.", task.ID, strings.Join(files, ", "))
	}
	if len(task.IDs) == 0 && task.AddedBy != "join" && task.AddedBy != "set-commands" {
		return nil, refusal.Newf("already-done-no-ids", "--already-done needs the plan to give %s the spec IDs it implements, so that their tests "+
			"can be checked; it gives none. Do the task's work, or report a plan defect.", task.ID)
	}
	tests := committedText(b, b.Record.TestFiles)
	var untested []string
	for _, id := range task.IDs {
		if !wordSearch(tests, id) {
			untested = append(untested, id)
		}
	}
	if len(untested) > 0 {
		return nil, refusal.Newf("already-done-not-covered", "--already-done is accepted only when committed tests already name every ID %s "+
			"carries; none names %s. The work is not proven done: do the task's work.", task.ID, strings.Join(untested, ", "))
	}
	result, err := s.suite(b).JudgeStep("green", task, files)
	if err != nil {
		return nil, err
	}
	if !result.Passed {
		return nil, refusal.New("suite-red", task.ID+": "+suite.JudgedWords(result, "the suite does not pass", "the ticket's tests do not pass")+
			", so the task is not already done."+result.SinceWords+"\n"+result.OutputTail)
	}
	b.Record.Suite = "green"
	b.Deviation(task.ID, "impl-already-done", reason)
	task.TestRun = &core.TestRun{ExitCode: result.ExitCode, Seconds: result.Seconds, Scope: result.Scope}
	s.doneWithoutCommit(b, task, "", "No change: an earlier task already implemented it; "+
		suite.JudgedWords(result, "suite green. ", "the ticket's tests pass. ")+reason+suite.FlakyWords(result)+result.HeavyWords)
	return s.finishWithoutCommit(b, task, "green", "")
}

// doneWithoutCommit marks a task done with no commit.
func (s *station) doneWithoutCommit(b *core.Build, task *core.Task, firstRun, note string) {
	loop := b.Record.Loop
	task.Status, task.Commit, task.FilesChanged, task.At, task.TaskLoop, task.Note = "done", nil, []string{}, b.Stamp(), &loop, note
	if firstRun != "" {
		task.FirstRun = firstRun
	}
}

// finishWithoutCommit is the end --written-early and --already-done share: the task done with no commit, ticked, saved,
// reported.
func (s *station) finishWithoutCommit(b *core.Build, task *core.Task, step, firstRun string) (any, error) {
	if b.Kind == core.LaneBuild {
		task.Lane = b.LaneName
	}
	if err := b.Tick(task.ID); err != nil {
		return nil, err
	}
	if err := b.Save(); err != nil {
		return nil, err
	}
	b.ReportOverrides(task.ID)
	b.Log().Record("build.task_completed", "build", taskCompleted(b, task, step, firstRun, ""))
	return &StepAnswer{Status: "DONE", Task: task.ID, Note: task.Note, Suite: b.Record.Suite, Next: nextWords(b)}, nil
}

// complete commits the task, records it done, and answers (0.38.1 complete). result may be nil.
func (s *station) complete(b *core.Build, task *core.Task, files []string, result *suite.Run, note string) (any, error) {
	sha, err := b.Commit(files, b.TaskMessage(task))
	if err != nil {
		return nil, err
	}
	loop := b.Record.Loop
	task.Status, task.Commit, task.FilesChanged, task.Note, task.At, task.TaskLoop = "done", &sha, files, note, b.Stamp(), &loop
	if result != nil {
		scope := result.Scope
		if scope == "" {
			scope = suite.ScopeWhole
		}
		var command *string
		if scope == suite.ScopeWhole {
			cmd := result.Command
			command = &cmd
		}
		task.TestRun = &core.TestRun{ExitCode: result.ExitCode, Seconds: result.Seconds, Scope: scope, Command: command}
	}
	if b.Kind == core.LaneBuild {
		// The lane commit is exactly the tree this task's test run saw: the station commits what it ran the tests on.
		task.Lane, task.LaneCommit, task.RanOn = b.LaneName, sha, sha
	}
	if err := b.Tick(task.ID); err != nil {
		return nil, err
	}
	if err := b.Save(); err != nil {
		return nil, err
	}
	b.ReportOverrides(task.ID)
	b.Log().Record("build.task_completed", "build", taskCompleted(b, task, plan.StepFor[task.Kind], task.FirstRun, sha))
	short := short10(sha)
	return &StepAnswer{Status: "DONE", Task: task.ID, Commit: &short, Note: note, Suite: b.Record.Suite, Next: nextWords(b)}, nil
}

// taskCompleted is the build.task_completed record.
func taskCompleted(b *core.Build, task *core.Task, step, firstRun, commit string) map[string]any {
	data := map[string]any{"task": task.ID, "kind": task.Kind, "step": step, "first_run": nilIfEmpty(firstRun), "suite": b.Record.Suite,
		"commit": nil}
	if commit != "" {
		data["commit"] = work.Short(commit)
	}
	return withLane(b, data)
}

// withLane adds the lane's name to a lifecycle record made in a lane.
func withLane(b *core.Build, data map[string]any) map[string]any {
	if b.Kind == core.LaneBuild {
		data["lane"] = b.LaneName
	}
	return data
}

// nextWords is the "next" of a step's answer: the next task, or what to do once all are done.
func nextWords(b *core.Build) string {
	if t := b.Record.NextTask(); t != nil {
		return t.ID + " [" + t.Kind + "]"
	}
	return b.AllDoneHint()
}

// recoveredAnswer is the answer to a step run again on a task its interrupted run had already committed.
func recoveredAnswer(b *core.Build, task *core.Task) any {
	if task == nil {
		return nil
	}
	var commit *string
	if task.Commit != nil {
		c := short10(*task.Commit)
		commit = &c
	}
	return &StepAnswer{Status: "DONE", Task: task.ID, Commit: commit, Recovered: true, Note: task.Note, Suite: b.Record.Suite, Next: nextWords(b)}
}

// take is the task a red, green or done step works on, refused out of order or with the wrong step; the working copy is
// set up again first when its dependency files changed (0.38.1 take).
func (s *station) take(b *core.Build, taskID, step string) (*core.Task, error) {
	if err := b.RequireStarted(); err != nil {
		return nil, err
	}
	if b.Info.Stage == work.Built {
		return nil, refusal.New("wrong-stage", "This ticket is already built. Start a revision round with 'revise' if review sent it back.")
	}
	task, err := b.Task(taskID)
	if err != nil {
		return nil, err
	}
	if task.Done() {
		return nil, refusal.Newf("task-already-done", "%s is already done.", taskID)
	}
	if first := b.Record.NextTask(); first != nil && first.ID != taskID {
		return nil, refusal.Newf("plan-order", "Tasks are done in plan order. The next task is %s [%s], not %s.", first.ID, first.Kind, taskID)
	}
	if want := plan.StepFor[task.Kind]; want != step {
		return nil, refusal.Newf("wrong-step", "%s is a [%s] task: complete it with '%s', not '%s'.", taskID, task.Kind, want, step)
	}
	if _, err := s.suite(b).EnsureSetup(suite.SetupOptions{}); err != nil { // the task may have changed a manifest or lockfile
		return nil, err
	}
	return task, nil
}

// failureExcerpt is the part of a failing run that concerns the test just written: from a little before the first place
// it names one of the files.
func failureExcerpt(output string, stems []string) string {
	runes := []rune(output)
	least := -1
	for _, stem := range stems {
		if stem == "" {
			continue
		}
		if i := strings.Index(output, stem); i >= 0 {
			at := len([]rune(output[:i]))
			if least < 0 || at < least {
				least = at
			}
		}
	}
	if least < 0 {
		trimmed := []rune(strings.TrimSpace(output))
		return string(trimmed[max(0, len(trimmed)-600):])
	}
	start := max(0, least-200)
	return strings.TrimSpace(string(runes[start:min(len(runes), start+800)]))
}

func stems(files []string) []string {
	out := make([]string, len(files))
	for i, name := range files {
		out[i] = stemOf(name)
	}
	return out
}

// stemOf is a file's name without its last extension.
func stemOf(name string) string {
	base := filepath.Base(name)
	if ext := filepath.Ext(base); ext != "" && ext != base {
		return strings.TrimSuffix(base, ext)
	}
	return base
}

// IDSpelling is how a test names a spec ID so the station finds it.
const IDSpelling = "Write each ID exactly as the spec does, with its capitals and hyphen (FR-02, not fr02 or FR_02), in the test's docstring or a " +
	"comment: a function name cannot hold a hyphen, so an ID in a name alone is not counted."

// unnamedIDs are the spec IDs among wanted that none of the given test files names exactly as the spec writes them, and,
// of those, the ones that appear in another spelling (fr02, FR_02, ac01). 0.38.1: build.py unnamed_ids.
func unnamedIDs(b *core.Build, wanted, names []string) (missing, respelled []string) {
	var text strings.Builder
	for _, name := range sortedSet(names) {
		data, err := os.ReadFile(filepath.Join(b.Work(), name))
		if err != nil {
			continue
		}
		text.WriteString(strings.ReplaceAll(strings.ToValidUTF8(string(data), "�"), "\r\n", "\n"))
	}
	all := text.String()
	missing, respelled = []string{}, []string{}
	for _, id := range wanted {
		if !wordSearch(all, id) {
			missing = append(missing, id)
		}
	}
	for _, id := range missing {
		prefix, number, ok := strings.Cut(id, "-")
		if !ok {
			continue
		}
		re := regexp.MustCompile(`(?i)(?:^|[^A-Za-z0-9])` + regexp.QuoteMeta(prefix) + `[-_ ]?` + regexp.QuoteMeta(number) + `(?:$|[^0-9])`)
		if re.MatchString(all) {
			respelled = append(respelled, id)
		}
	}
	return missing, respelled
}

// wordSearch reports whether literal stands in text as a whole word.
func wordSearch(text, literal string) bool {
	if literal == "" {
		return false
	}
	re := regexp.MustCompile(`(?:^|[^\pL\pN_])` + regexp.QuoteMeta(literal) + `(?:$|[^\pL\pN_])`)
	return re.MatchString(text)
}

// committedText is the committed (HEAD) contents of the given files, joined.
func committedText(b *core.Build, names []string) string {
	var parts []string
	for _, name := range names {
		if shown := b.Git(b.Work(), "show", "HEAD:"+name); shown.OK() {
			parts = append(parts, shown.Stdout)
		}
	}
	return strings.Join(parts, "\n")
}
