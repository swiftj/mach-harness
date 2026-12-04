package build

// build.py's "lint and format checks": the lint command at the start, at green and at the finish, the format check, the
// finish's style fix task, and the commands lint, format and remove.

import (
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"
	"syscall"

	"mach/station/internal/pyjson"
)

// LintTimeout is LINT_TIMEOUT: how long one lint or format run may take, in seconds.
const LintTimeout = 300

// FixAddedBy is FIX_ADDED_BY: the added_by of the finish's style fix task (L-Tnn).
const FixAddedBy = "finish-lint"

// FixTaskText is FIX_TASK_TEXT.
const FixTaskText = "Make the lint command and the format check pass: style, lint and type fixes only, with no change in behaviour"

// LintFailingAtStart is LINT_FAILING_AT_START.
const LintFailingAtStart = "The lint command was already failing when this build started, so no step is held for it; " +
	"the reviewers see its result."

// Recorded is recorded(cell, key): a value of the build's state. A lane reads what its own state lacks (the format
// command, lint_at_start) from build.json. A Checkout has no `cell` attribute in Python, so only a Lane falls back.
func Recorded(cell *Cell, key string) any {
	if cell.State.Has(key) {
		return cell.State.Get(key)
	}
	if cell.Lane != nil && cell.Parent != nil {
		return cell.Parent.State.Get(key)
	}
	return nil
}

// LintStartState is lint_start_state(cell): "pass", "fail", or "unknown" (not run then, could not run, or the command
// has changed since).
func LintStartState(cell *Cell) string {
	record := pyjson.Dict(Recorded(cell, "lint_at_start"))
	command := Recorded(cell, "lint_cmd")
	if record == nil || !pyjson.Truthy(command) || !pyjson.Equal(record.Get("command"), command) {
		return "unknown"
	}
	if status := record.Get("status"); pyjson.Equal(status, "pass") || pyjson.Equal(status, "fail") {
		return status.(string)
	}
	return "unknown"
}

// LintToolsMissingRe is LINT_TOOLS_MISSING_RE without its \b's and the [^\n]* either side:
// `[^\n]*\b(?:(?:is|are) not installed|run (?:npm|pnpm|yarn|bun) (?:install|ci)|run pip install)\b[^\n]*` (IGNORECASE).
// Python's \b is Unicode's (a letter such as é is a word character), Go's is ASCII's, so LintToolsMissing checks the
// boundaries by hand. Each alternative is its own pattern so that every one is tried at every place, as Python's
// backtracking does. Python's IGNORECASE matches i with İ and ı too (ciI); Go's (?i) already folds s with ſ.
var lintToolsMissingRes = func() []*regexp.Regexp {
	var phrases []string
	for _, who := range []string{"is", "are"} {
		phrases = append(phrases, who+" not installed")
	}
	for _, manager := range []string{"npm", "pnpm", "yarn", "bun"} {
		for _, verb := range []string{"install", "ci"} {
			phrases = append(phrases, "run "+manager+" "+verb)
		}
	}
	phrases = append(phrases, "run pip install")
	out := make([]*regexp.Regexp, len(phrases))
	for i, phrase := range phrases {
		pattern := strings.ReplaceAll(phrase, "i", "\x00")
		pattern = strings.ReplaceAll(pattern, "\x00", ciI)
		out[i] = regexp.MustCompile(`(?i)\A` + pattern)
	}
	return out
}()

// lintToolsLine is whether one line (no "\n" in it) holds a match of LINT_TOOLS_MISSING_RE's middle with a Unicode word
// boundary before and after it.
func lintToolsLine(line string) bool {
	var prev rune = -1
	for offset, r := range line {
		if prev == -1 || !pyjson.IsWord(prev) { // every alternative starts with a word character
			rest := line[offset:]
			for _, re := range lintToolsMissingRes {
				if m := re.FindStringIndex(rest); m != nil {
					after := rest[m[1]:]
					if after == "" {
						return true
					}
					next := []rune(after)[0]
					if !pyjson.IsWord(next) {
						return true
					}
				}
			}
		}
		prev = r
	}
	return false
}

// LintToolsMissing is lint_tools_missing(result): the line in which a failed lint run says its own tools are not
// installed (its whitespace runs made one space, at most 300 characters), or "" (None). The pattern's [^\n]* either side
// makes the match the whole of the first line that holds one.
func LintToolsMissing(result *pyjson.Map) string {
	output := result.Get("output")
	text := ""
	if pyjson.Truthy(output) {
		text = pyjson.PyStr(output)
	}
	for _, line := range strings.Split(text, "\n") {
		if lintToolsLine(line) {
			return pyjson.Slice(strings.Join(pyjson.Split(line), " "), 0, 300)
		}
	}
	return ""
}

// LintNotSetUpWords is lint_not_set_up_words(cell, lint, evidence, tail): the start's refusal when the lint command
// cannot run in the ticket's checkout for want of its tools.
func LintNotSetUpWords(cell *Cell, lint, evidence, tail string) string {
	command := needSetupCommand(cell)
	had := "No setup command is recorded. Give the build one that installs what the project needs (npm ci or make setup, say), and the " +
		"start runs it in the checkout first: build.py start " + cell.TicketID + ` --setup-cmd "<command>", or set build.commands.setup ` +
		"in .factory/config.json."
	if command != "" {
		had = "The setup command (" + command + ") ran first and finished, so it does not install what the linter needs. Change it: start again " +
			"with build.py start " + cell.TicketID + ` --setup-cmd "<command>", or set build.commands.setup in .factory/config.json.`
	}
	return pyjson.RStrip("The lint command (" + lint + ") could not run in the ticket's checkout at " + cell.Work() + ": " + evidence + ". Its tools are not installed " +
		"there, so the checkout is not set up. That is not a lint finding or a wrong plan, and nothing was recorded for this build. " +
		had + ` If the lint command itself is wrong, start again with --lint-cmd "<command>".` + "\n" + tail)
}

// commandText is a recorded command as run_command takes it: the string, or (for a value that is not one) its str().
func commandText(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return pyjson.PyStr(v)
}

// RecordChecksAtStart is record_checks_at_start(cell, args): at the start, beside the baseline, the format command, and
// how the lint command does before any change.
func RecordChecksAtStart(cell *Cell, args *Args) (*pyjson.Map, error) {
	command := FindCommand(cell, "format", Str(args.FormatCmd))
	var shown any
	if command != "" {
		cell.State.Set("format_cmd", command)
		shown = command
	}
	lintValue := cell.State.Get("lint_cmd")
	if !pyjson.Truthy(lintValue) {
		return pyjson.M("format_cmd", shown), nil
	}
	lint := commandText(lintValue)
	var record *pyjson.Map
	err := func() error {
		ran, err := RunCommand(cell, lint, LintTimeout, "")
		if err != nil {
			return err
		}
		missing := ""
		if !pyjson.Truthy(ran.Get("passed")) {
			if missing = needEnvironmentFault(ran); missing == "" {
				missing = LintToolsMissing(ran)
			}
		}
		if missing != "" {
			return Refuse(LintNotSetUpWords(cell, lint, missing, pyjson.PyStr(Key(ran, "output_tail"))), "checkout-not-set-up")
		}
		status := "fail"
		if pyjson.Truthy(ran.Get("passed")) {
			status = "pass"
		}
		record = pyjson.M("command", lintValue, "status", status, "exit_code", Key(ran, "exit_code"), "seconds", Key(ran, "seconds"), "at", NowISO())
		return nil
	}()
	if err != nil {
		exc, ok := AsBuildError(err)
		if !ok {
			return nil, err
		}
		if exc.Code == "checkout-not-set-up" {
			return nil, exc
		}
		if exc.Code == "command-missing" {
			return nil, Refuse(LintNotSetUpWords(cell, lint, strings.TrimRight(exc.Message, "."), ""), "checkout-not-set-up")
		}
		record = pyjson.M("command", lintValue, "status", "unverified", "note", exc.Message, "at", NowISO())
	}
	cell.State.Set("lint_at_start", record)
	words := map[string]string{"pass": "The lint command passes before any change, so every green step runs it and holds the task until it passes.",
		"fail":       "The lint command already fails before any change, so no step is held for it.",
		"unverified": "The lint command could not run at the start, so no step is held for it; the finish runs it."}
	status := record.Get("status").(string)
	return pyjson.M("format_cmd", shown, "lint_at_start", pyjson.M("status", status, "note", words[status])), nil
}

// ChecksAtGreen is checks_at_green(cell, task): after the suite passes at green and before anything is committed, the
// lint command (and, for the finish's fix task, the format check); a failure refuses the step. Returns what the answer's
// note adds.
func ChecksAtGreen(cell *Cell, task *pyjson.Map) (string, error) {
	lint, start := Recorded(cell, "lint_cmd"), LintStartState(cell)
	fixTask := pyjson.Equal(task.Get("added_by"), FixAddedBy)
	var notes []string
	switch {
	case pyjson.Truthy(lint) && (start == "pass" || (fixTask && start != "fail")):
		ran, err := RunCommand(cell, commandText(lint), LintTimeout, "")
		if err != nil {
			exc, ok := AsBuildError(err)
			if !ok {
				return "", err
			}
			ran = nil
			notes = append(notes, " The lint command could not run ("+exc.Message+"), so it did not hold the task.")
		}
		if ran != nil && !pyjson.Truthy(Key(ran, "passed")) {
			return "", Refuse(LintRedWords(cell, task, start)+"\n"+pyjson.PyStr(Key(ran, "output_tail")), "lint-red")
		}
		if ran != nil {
			notes = append(notes, " Lint passed.")
		}
	case pyjson.Truthy(lint) && start == "fail":
		notes = append(notes, " The lint command was already failing when this build started, so green does not hold the task for it.")
	case pyjson.Truthy(lint):
		notes = append(notes, " The lint command was not checked when this build started, so green does not hold the task for it; the finish runs it.")
	}
	if fixTask && pyjson.Truthy(Recorded(cell, "format_cmd")) {
		checked, err := FormatCheck(cell)
		if err != nil {
			return "", err
		}
		if pyjson.Equal(checked.Get("status"), "fail") {
			id := pyjson.PyStr(Key(task, "id"))
			return "", Refuse(id+": the whole suite passes, but the format check does not, so nothing was committed. "+
				FormatProblem(checked)+" Run build.py format "+cell.TicketID+" "+id+", then this step again.", "format-red")
		}
		if pyjson.Equal(checked.Get("status"), "pass") {
			notes = append(notes, " The format check passed.")
		}
	}
	return strings.Join(notes, ""), nil
}

// LintRedWords is lint_red_words(cell, task, start): why green refused for lint, and what to do next.
func LintRedWords(cell *Cell, task *pyjson.Map, start string) string {
	id := pyjson.PyStr(Key(task, "id"))
	since := ""
	if start == "pass" {
		since = " It passed when this build started, so what it reports comes from this build's changes."
	}
	formatting := ""
	if pyjson.Truthy(Recorded(cell, "format_cmd")) {
		formatting = " build.py format " + cell.TicketID + " " + id + " runs the format command on this task's files."
	}
	return id + ": the whole suite passes, but the lint command (" + pyjson.PyStr(Recorded(cell, "lint_cmd")) + ") does not, so nothing was committed." + since +
		" Fix what it reports below, then run this step again." + formatting + " build.py lint " + cell.TicketID + " runs the check again at any time " +
		"and changes nothing. A committed test changes only with --amend-test \"<what the linter asked>\", and a file this task was not given " +
		"only with --allow-extra \"<why>\"; both are recorded for the reviewers."
}

// stringSet is a Python set of strings.
type stringSet map[string]bool

func setOf(items ...[]string) stringSet {
	out := stringSet{}
	for _, list := range items {
		for _, s := range list {
			out[s] = true
		}
	}
	return out
}

// sorted is sorted(set): Python compares strings by code point, which is UTF-8's byte order.
func (s stringSet) sorted() []string {
	out := make([]string, 0, len(s))
	for k := range s {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// TicketFiles is ticket_files(cell): the files this ticket's build has changed so far, committed or not, that exist now.
func TicketFiles(cell *Cell) []string {
	changes := needOwnChanges(cell)
	names := stringSet{}
	if paths := changes.Get("paths"); paths != nil {
		for _, name := range pyjson.List(paths) {
			names[pyjson.PyStr(name)] = true
		}
	} else {
		base := pyjson.PyStr(Key(changes, "base"))
		for _, name := range pyjson.Splitlines(Git(cell.Work(), "diff", "--name-only", base+"..HEAD").Stdout) {
			if pyjson.Strip(name) != "" {
				names[name] = true
			}
		}
	}
	for _, name := range needChangedFiles(cell) {
		names[name] = true
	}
	out := []string{}
	for _, name := range names.sorted() {
		if !IsByproduct(name) && pyjson.IsFile(pyjson.Join(cell.Work(), name)) {
			out = append(out, name)
		}
	}
	return out
}

// readBytes is path.read_bytes() if path.is_file() else None: nil for no file; an error reading a file is raised, as
// Python's is.
func readBytes(path string) []byte {
	if !pyjson.IsFile(path) {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		Raise(err)
	}
	if data == nil {
		data = []byte{}
	}
	return data
}

// RunFormatter is run_formatter(cell, command, files, keep): the format command run (with {files}, on exactly the files
// given that exist); every file it changed that is not in keep is put back as it was. Returns {"result", "changed",
// "restored"}, or {"skipped", "changed", "restored"} when {files} names no file.
func RunFormatter(cell *Cell, command string, files, keep []string) (*pyjson.Map, error) {
	work := cell.Work()
	if strings.Contains(command, "{files}") {
		var names []string
		for _, name := range files {
			if pyjson.IsFile(pyjson.Join(work, name)) {
				names = append(names, pyjson.ShlexQuote(name))
			}
		}
		if len(names) == 0 {
			return pyjson.M("skipped", "There is no changed file to format.", "changed", []any{}, "restored", []any{}), nil
		}
		command = strings.ReplaceAll(command, "{files}", strings.Join(names, " "))
	}
	snapshot := map[string][]byte{}
	for _, name := range setOf(needChangedFiles(cell), files).sorted() {
		snapshot[name] = readBytes(pyjson.Join(work, name))
	}
	ran, err := RunCommand(cell, command, LintTimeout, "")
	if err != nil {
		return nil, err
	}
	before := make([]string, 0, len(snapshot))
	for name := range snapshot {
		before = append(before, name)
	}
	changed := []string{}
	for _, name := range setOf(before, needChangedFiles(cell)).sorted() {
		old, had := snapshot[name]
		now := readBytes(pyjson.Join(work, name))
		if !had || (now == nil) != (old == nil) || string(now) != string(old) {
			changed = append(changed, name)
		}
	}
	kept := setOf(keep)
	restored := []string{}
	for _, name := range changed {
		if kept[name] {
			continue
		}
		path := pyjson.Join(work, name)
		if old, had := snapshot[name]; had {
			if old == nil {
				if pyjson.IsFile(path) {
					if err := os.Remove(path); err != nil {
						Raise(err)
					}
				}
			} else if err := os.WriteFile(path, old, 0o666); err != nil {
				Raise(err)
			}
		} else if Git(work, "ls-files", "--error-unmatch", "--", name).ReturnCode == 0 {
			Git(work, "checkout", "--", name)
		} else if pyjson.IsFile(path) {
			if err := os.Remove(path); err != nil {
				Raise(err)
			}
		}
		restored = append(restored, name)
	}
	return pyjson.M("result", ran, "changed", changed, "restored", restored), nil
}

// FormatCheck is format_check(cell): whether the recorded format command would change any file this ticket changed.
// Nothing is left changed. The error is one build.py does not catch there (not a refusal).
func FormatCheck(cell *Cell) (*pyjson.Map, error) {
	commandValue := Recorded(cell, "format_cmd")
	if !pyjson.Truthy(commandValue) {
		return pyjson.M("command", nil, "status", "none configured"), nil
	}
	files := TicketFiles(cell)
	done, err := RunFormatter(cell, commandText(commandValue), files, nil)
	if err != nil {
		if exc, ok := AsBuildError(err); ok {
			return pyjson.M("command", commandValue, "status", "unverified", "note", exc.Message), nil
		}
		return nil, err
	}
	if skipped := done.Get("skipped"); pyjson.Truthy(skipped) {
		return pyjson.M("command", commandValue, "status", "pass", "note", skipped), nil
	}
	ran := pyjson.Dict(Key(done, "result"))
	inFiles := setOf(files)
	would := stringSet{}
	for _, name := range pyjson.List(Key(done, "changed")) {
		if s := pyjson.PyStr(name); inFiles[s] {
			would[s] = true
		}
	}
	passed := pyjson.Truthy(Key(ran, "passed"))
	status := "fail"
	if passed && len(would) == 0 {
		status = "pass"
	}
	answer := pyjson.M("command", commandValue, "status", status, "exit_code", Key(ran, "exit_code"), "seconds", Key(ran, "seconds"))
	if len(would) > 0 {
		answer.Set("would_change", would.sorted())
	}
	if !passed {
		answer.Set("output_tail", Key(ran, "output_tail"))
	}
	return answer, nil
}

// FormatProblem is format_problem(checked): the format check's failure in words, with the excerpt when the command
// itself failed.
func FormatProblem(checked *pyjson.Map) string {
	var words string
	if would := checked.Get("would_change"); pyjson.Truthy(would) {
		list := pyjson.List(would)
		if len(list) > 20 {
			list = list[:20]
		}
		names := make([]string, len(list))
		for i, name := range list {
			names[i] = pyjson.PyStr(name)
		}
		words = "The format check would change files this ticket changed: " + strings.Join(names, ", ") + "."
	} else {
		words = "The format command (" + pyjson.PyStr(checked.Get("command")) + ") did not succeed."
	}
	if tail := checked.Get("output_tail"); pyjson.Truthy(tail) {
		words += "\n" + pyjson.PyStr(tail)
	}
	return words
}

// lastDeviation is cell.state["deviations"][-1], for its .update(...).
func lastDeviation(cell *Cell) *pyjson.Map {
	list := pyjson.List(cell.State.Get("deviations"))
	if len(list) == 0 {
		Raise(&ValueError{Msg: "IndexError: list index out of range"})
	}
	return pyjson.Dict(list[len(list)-1])
}

// appendTask is cell.state["tasks"].append(task).
func appendTask(cell *Cell, task *pyjson.Map) {
	list, ok := Key(cell.State, "tasks").([]any)
	if !ok {
		Raise(&ValueError{Msg: "AttributeError: tasks is not a list"})
	}
	cell.State.Set("tasks", append(list, task))
}

// addPlanLine puts one task line into plan.md: before "## File touch map" when there is one, else at the end. A plan
// that cannot be read or written is the exception Python raises there (not caught).
func addPlanLine(cell *Cell, line string) {
	plan := pyjson.Join(cell.Root, "plan.md")
	if !pyjson.IsFile(plan) {
		return
	}
	body, err := pyjson.ReadText(plan)
	if err != nil {
		Raise(err)
	}
	const marker = "\n## File touch map"
	if strings.Contains(body, marker) {
		body = strings.Replace(body, marker, line+"\n"+marker, 1)
	} else {
		body = strings.TrimRight(body, "\n") + "\n" + line + "\n"
	}
	if err := WriteText(plan, body); err != nil {
		Raise(err)
	}
}

// OpenStyleFixTask is open_style_fix_task(cell, lint_failed, format_failed): every task is done and only lint or the
// format check fails, so one fix task (L-Tnn [impl]) is opened, recorded as a deviation. Returns the words.
func OpenStyleFixTask(cell *Cell, lintFailed, formatFailed bool) string {
	var parts []string
	if lintFailed {
		parts = append(parts, "the lint command")
	}
	if formatFailed {
		parts = append(parts, "the format check")
	}
	what := strings.Join(parts, " and ")
	count := 0
	for _, task := range cell.Tasks() {
		if pyjson.Equal(task.Get("added_by"), FixAddedBy) {
			count++
		}
	}
	taskID := fmt.Sprintf("L-T%02d", count+1)
	appendTask(cell, pyjson.M("id", taskID, "kind", "impl", "text", FixTaskText, "ids", []any{}, "files", []any{}, "status", "pending",
		"added_by", FixAddedBy, "loop", cell.State.GetOr("loop", int64(0))))
	addPlanLine(cell, "- [ ] "+taskID+" [impl] "+FixTaskText)
	cell.Deviation(nil, "lint-fix-task", "The finish found "+what+" failing with every task done, so the station opened "+taskID+" for style, "+
		"lint and type fixes only. It is not a revision round and used no round.")
	lastDeviation(cell).Update(pyjson.M("opened_task", taskID, "lint_failed", lintFailed, "format_failed", formatFailed, "by", "build station"))
	formatting := ""
	if pyjson.Truthy(Recorded(cell, "format_cmd")) {
		formatting = " build.py format " + cell.TicketID + " " + taskID + " runs the format command on the files you change."
	}
	return "Every task is done and only " + what + " fails, so the station opened " + taskID + " [impl] for it. Fix only style, lint and type findings, " +
		"with no change in behaviour, then complete it with build.py green " + cell.TicketID + " " + taskID + " (the whole suite and the lint command " +
		"must pass) and run build.py finish " + cell.TicketID + " again." + formatting + " build.py lint " + cell.TicketID + " shows the findings at any time. " +
		"It may change any file; a committed test changes only with --amend-test \"<what the linter asked>\". No review round is used, and the " +
		"reviewers see the task."
}

// CmdLint is cmd_lint: the recorded lint command and the format check, run in the ticket's checkout (or a lane's),
// changing nothing.
func CmdLint(cell *Cell, args *Args) (int, error) {
	if err := cell.RequireStarted(); err != nil {
		return 0, err
	}
	if Given(args.Lane) {
		lane, err := needOpenLane(cell, *args.Lane, args.Holder, "lint")
		if err != nil {
			return 0, err
		}
		cell = lane
	}
	lint, command := Recorded(cell, "lint_cmd"), Recorded(cell, "format_cmd")
	if !pyjson.Truthy(lint) && !pyjson.Truthy(command) {
		Answer(pyjson.M("status", "NONE", "ticket_id", cell.TicketID,
			"note", "No lint or format command is recorded for this build, so there is nothing to run. Give it one with "+
				"build.py set-commands "+cell.TicketID+" --lint-cmd \"<command>\" --reason \"<why>\" (or --format-cmd), "+
				"then run this again."), true)
		return 0, nil
	}
	answer := pyjson.M("status", "PASS", "ticket_id", cell.TicketID, "workdir", cell.Work())
	failed := false
	if pyjson.Truthy(lint) {
		ran, err := RunCommand(cell, commandText(lint), LintTimeout, "")
		if err != nil {
			exc, ok := AsBuildError(err)
			if !ok {
				return 0, err
			}
			answer.Set("lint", pyjson.M("command", lint, "status", "unverified", "note", exc.Message))
		} else {
			passed := pyjson.Truthy(Key(ran, "passed"))
			status := "fail"
			if passed {
				status = "pass"
			}
			record := pyjson.M("command", lint, "status", status, "exit_code", Key(ran, "exit_code"), "seconds", Key(ran, "seconds"))
			answer.Set("lint", record)
			if !passed {
				failed = true
				record.Set("output_tail", Key(ran, "output_tail"))
				if LintStartState(cell) == "fail" {
					record.Set("note", LintFailingAtStart)
				}
			}
		}
	}
	if pyjson.Truthy(command) {
		checked, err := FormatCheck(cell)
		if err != nil {
			return 0, err
		}
		answer.Set("format", checked)
		failed = failed || pyjson.Equal(checked.Get("status"), "fail")
	}
	if failed {
		answer.Set("status", "FAIL")
	} else {
		answer.Set("status", "PASS")
	}
	answer.Set("changed", "Nothing: no file was changed and nothing was committed.")
	Answer(answer, false)
	if failed {
		return 1, nil
	}
	return 0, nil
}

// openTaskOf is the checks format, remove and install share: the cell routed to the task's lane, started, building, and
// the task the open one. step names the command in the refusals' words.
func openTaskOf(cell *Cell, args *Args, step, nothing, notOpen string, example func(first string) string) (*Cell, *pyjson.Map, error) {
	taskID := Str(args.Task)
	cell, err := needRoute(cell, taskID, args.Holder, step)
	if err != nil {
		return nil, nil, err
	}
	if err := cell.RequireStarted(); err != nil {
		return nil, nil, err
	}
	if stage := cell.Info.Get("stage"); !pyjson.Equal(stage, "building") {
		return nil, nil, Refuse(cell.TicketID+" is not building (stage: "+pyjson.PyStr(stage)+"), so it has no open task to "+nothing+". A revision round "+
			"opens tasks again: build.py revise "+cell.TicketID+" --findings <file>.", "wrong-stage")
	}
	task, err := cell.Task(taskID)
	if err != nil {
		return nil, nil, err
	}
	first := cell.NextTask()
	if pyjson.Equal(Key(task, "status"), "done") || (first != nil && first.Len() > 0 && !pyjson.Equal(Key(first, "id"), Key(task, "id"))) {
		openTask := "Every task is done: build.py finish " + cell.TicketID + "."
		if first != nil && first.Len() > 0 {
			openTask = "The open task is " + pyjson.PyStr(Key(first, "id")) + ": " + example(pyjson.PyStr(Key(first, "id")))
		}
		return nil, nil, Refuse(pyjson.PyStr(Key(task, "id"))+" is not the open task, so "+notOpen+". "+openTask, "plan-order")
	}
	return cell, task, nil
}

// stepFor is STEP_FOR[task['kind']]: the KeyError Python raises for a kind it does not know.
func stepFor(task *pyjson.Map) string {
	kind := Key(task, "kind")
	name, _ := kind.(string)
	step, ok := StepFor[name]
	if !ok {
		Raise(&ValueError{Msg: "KeyError: " + pyjson.PyRepr(kind)})
	}
	return step
}

// CmdFormat is cmd_format: the recorded format command run on the open task's changed files, left uncommitted for its
// step to commit.
func CmdFormat(cell *Cell, args *Args) (int, error) {
	cell, task, err := openTaskOf(cell, args, "format", "format", "there is nothing of it to format",
		func(first string) string { return "build.py format " + cell.TicketID + " " + first + "." })
	if err != nil {
		return 0, err
	}
	commandValue := Recorded(cell, "format_cmd")
	if !pyjson.Truthy(commandValue) {
		return 0, Refuse("No format command is recorded for this build. Give it one, and run this again: build.py set-commands "+cell.TicketID+" "+
			"--format-cmd \"<command>\" --reason \"<why>\". A command with {files} in it is run on exactly the task's changed files.",
			"no-format-command")
	}
	id := pyjson.PyStr(Key(task, "id"))
	files := needChangedFiles(cell)
	if len(files) == 0 {
		Answer(pyjson.M("status", "NOTHING_TO_FORMAT", "task", Key(task, "id"), "note", id+" has changed no file yet, so there is nothing to format."), true)
		return 0, nil
	}
	done, err := RunFormatter(cell, commandText(commandValue), files, files)
	if err != nil {
		return 0, err
	}
	ran := pyjson.Dict(done.Get("result"))
	status := "FORMAT_FAILED"
	if ran == nil || pyjson.Truthy(Key(ran, "passed")) {
		status = "FORMATTED"
	}
	inFiles := setOf(files)
	formatted := stringSet{}
	for _, name := range pyjson.List(Key(done, "changed")) {
		if s := pyjson.PyStr(name); inFiles[s] {
			formatted[s] = true
		}
	}
	answer := pyjson.M("status", status, "task", Key(task, "id"), "command", commandValue, "formatted", formatted.sorted(),
		"committed", "Nothing. The changes stay uncommitted, and build.py "+stepFor(task)+" "+cell.TicketID+" "+id+" "+
			"commits them with the task.")
	if restored := pyjson.List(Key(done, "restored")); len(restored) > 0 {
		answer.Set("restored", restored)
		shown := restored
		if len(shown) > 10 {
			shown = shown[:10]
		}
		names := make([]string, len(shown))
		for i, name := range shown {
			names[i] = pyjson.PyStr(name)
		}
		answer.Set("restored_note", "The format command also changed "+strings.Join(names, ", ")+", which had no change before and are not "+
			"this task's, so they were put back exactly as they were.")
	}
	if ran != nil && !pyjson.Truthy(Key(ran, "passed")) {
		answer.Set("output_tail", Key(ran, "output_tail"))
		answer.Set("next", "Read the output, fix what it names in this task's files, and run this again.")
	}
	Answer(answer, false)
	if status == "FORMATTED" {
		return 0, nil
	}
	return 1, nil
}

// CmdRemove is cmd_remove: files deleted in the ticket's checkout as part of the open task; nothing committed.
func CmdRemove(cell *Cell, args *Args) (int, error) {
	cell, task, err := openTaskOf(cell, args, "remove", "remove a file in", "no file is removed for it",
		func(first string) string { return "build.py remove " + cell.TicketID + " " + first + " <file>." })
	if err != nil {
		return 0, err
	}
	work := cell.Work()
	root, err := pyjson.Resolve(work)
	if err != nil {
		Raise(err)
	}
	type chosenFile struct{ name, path string }
	var chosen []chosenFile
	for _, given := range args.File {
		name := given
		if strings.HasPrefix(given, "./") {
			name = given[2:]
		}
		var path string
		if strings.HasPrefix(name, "/") {
			path, err = pyjson.Resolve(name)
		} else {
			path, err = pyjson.Resolve(pyjson.Join(work, name))
		}
		if err != nil {
			Raise(err)
		}
		inside, ok := RelativeTo(path, root)
		if !ok {
			return 0, Refuse(given+" is not inside the ticket's checkout at "+work+", so nothing was removed. Name the file by its path in the checkout and run this again.", "outside-checkout")
		}
		if inside == "." || strings.SplitN(inside, "/", 2)[0] == ".git" {
			return 0, Refuse(given+" is part of Git's records for the checkout, so nothing was removed. Name a file of the project and run this again.", "outside-checkout")
		}
		isLink := false
		if info, err := os.Lstat(path); err == nil && info.Mode()&os.ModeSymlink != 0 {
			isLink = true
		}
		if pyjson.IsDir(path) && !isLink {
			return 0, Refuse(given+" is a folder. Name each file to remove; a folder goes when its last file does.", "not-a-file")
		}
		if !pyjson.Exists(path) && !isLink {
			return 0, Refuse(given+" is not in the ticket's checkout, so there is nothing to remove. If it was already removed, carry on with the task.", "no-such-file")
		}
		chosen = append(chosen, chosenFile{inside, pyjson.Join(work, inside)})
	}
	for _, item := range chosen {
		if err := syscall.Unlink(item.path); err != nil { // Path.unlink(): never a folder
			Raise(&os.PathError{Op: "unlink", Path: item.path, Err: err})
		}
	}
	removed := make([]string, len(chosen))
	for i, item := range chosen {
		removed[i] = item.name
	}
	id := pyjson.PyStr(Key(task, "id"))
	Answer(pyjson.M("status", "REMOVED", "task", Key(task, "id"), "removed", removed,
		"committed", "Nothing. build.py "+stepFor(task)+" "+cell.TicketID+" "+id+" commits the removal with the task, under the same "+
			"checks as any change: a file outside the task's files needs a reason, and a committed test needs --amend-test."), false)
	return 0, nil
}
