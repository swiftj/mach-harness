// Package checks is the build station's lint and format checks, and the commands that change a task's files without a
// shell: lint, format, remove and install.
//
// The lint command runs at the start (lint_at_start: how it did before any change), at every green step after the suite
// passes, and at the finish; the lint command changes nothing at any time; format runs the recorded format command on
// the open task's files. A project whose lint already failed when the build started is never held for it. With every
// task done and only lint or the format check failing, the finish opens a fix task (L-Tnn) itself: no revision round,
// recorded as a deviation.
//
// install adds, for the open task, exactly the packages the plan's '## Dependencies' section declares for it, pinned,
// with the package manager the working copy's lockfile shows. Its manifest and lockfile changes stay uncommitted for the
// task's own step, which commits them without a reason (they are recorded on the task); the run counts as the working
// copy's setup for the dependency files it leaves.
//
// Each command's logic is a function returning a typed answer; the build package makes the commands. A command run in a
// lane is given the lane's view (the build package routes it). Nothing here prints or exits.
package checks

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"mach/internal/refusal"
	"mach/internal/station/build/core"
	"mach/internal/station/build/report"
	"mach/internal/station/build/suite"
	"mach/internal/store"
)

const (
	// LintTimeout is how long one lint or format run may take.
	LintTimeout = 300 * time.Second
	// FixAddedBy is the added_by of the finish's style fix task (L-Tnn).
	FixAddedBy = "finish-lint"
	// RepairAddedBy is the added_by of the finish's repair task (R-Tnn): opened when every task is done and the whole
	// suite fails.
	RepairAddedBy = "finish-suite"
	// RepairTaskText is the repair task's text.
	RepairTaskText = "Make the whole suite pass: the smallest change that fixes the tests that fail with every task done, in whatever file it belongs"
	// MaxRepairs is how many repair tasks one round opens by itself; a person's word opens another.
	MaxRepairs = 3
	// FixTaskText is the style fix task's text.
	FixTaskText = "Make the lint command and the format check pass: style, lint and type fixes only, with no change in behaviour"
	// LintFailingAtStart is what is said of a lint failure the build started with.
	LintFailingAtStart = "The lint command was already failing when this build started, so no step is held for it; the reviewers see its result."
)

// ticket is the ticket's own build (a lane's or a checkout's parent).
func ticket(b *core.Build) *core.Build {
	if b.Parent != nil {
		return b.Parent
	}
	return b
}

func text(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func ptr[T any](v T) *T { return &v }

// LintCmd is the lint command recorded for this build; a lane without one of its own reads build.json's. "" for none.
// 0.38.1: build.py recorded(cell, "lint_cmd").
func LintCmd(b *core.Build) string {
	if b.Record.LintCmd != nil {
		return *b.Record.LintCmd
	}
	return text(ticket(b).Record.LintCmd)
}

// FormatCmd is the format command recorded for this build, read as LintCmd is. "" for none.
func FormatCmd(b *core.Build) string {
	if b.Record.FormatCmd != nil {
		return *b.Record.FormatCmd
	}
	return text(ticket(b).Record.FormatCmd)
}

// LintAtStart is build.json's lint_at_start (a lane reads the ticket's), or nil when the start did not record one.
func LintAtStart(b *core.Build) *report.LintAtStart {
	for _, rec := range []*core.Record{b.Record, ticket(b).Record} {
		if rec.LintAtStart != nil {
			return rec.LintAtStart
		}
	}
	return nil
}

// LintStartState is how the lint command recorded now did when the build started: "pass", "fail", or "unknown" (not run
// then, could not run, or the command has changed since). 0.38.1: build.py lint_start_state.
func LintStartState(b *core.Build) string {
	record, command := LintAtStart(b), LintCmd(b)
	if record == nil || command == "" || record.Command != command {
		return "unknown"
	}
	if record.Status == "pass" || record.Status == "fail" {
		return record.Status
	}
	return "unknown"
}

var lintToolsMissingRE = regexp.MustCompile(`(?i)[^\n]*\b(?:(?:is|are) not installed|run (?:npm|pnpm|yarn|bun) (?:install|ci)|run pip install)\b[^\n]*`)

// LintToolsMissing is the line in which a failed lint run says its own tools are not installed, or "". 0.38.1:
// build.py lint_tools_missing.
func LintToolsMissing(ran *core.Result) string {
	found := lintToolsMissingRE.FindString(ran.Output)
	if found == "" {
		return ""
	}
	return cutRunes(strings.Join(strings.Fields(found), " "), 300)
}

// LintNotSetUpWords is the start's refusal when the lint command cannot run in the ticket's working copy for want of its
// tools: said at the start, while nothing is built, so it is never first found at the finish. 0.38.1: build.py
// lint_not_set_up_words.
func LintNotSetUpWords(b *core.Build, lint, evidence, tail string) string {
	had := fmt.Sprintf("No setup command is recorded. Give the build one that installs what the project needs (npm ci or make setup, say), and the "+
		`start runs it in the working copy first: %s start %s --setup-cmd "<command>", or set build.commands.setup in .factory/config.json.`, b.Command(), b.ID)
	if command := suite.New(b, suite.Hooks{}).SetupCommand(); command != "" {
		had = fmt.Sprintf("The setup command (%s) ran first and finished, so it does not install what the linter needs. Change it: start again "+
			`with %s start %s --setup-cmd "<command>", or set build.commands.setup in .factory/config.json.`, command, b.Command(), b.ID)
	}
	return strings.TrimRight(fmt.Sprintf("The lint command (%s) could not run in the ticket's working copy at %s: %s. Its tools are not installed "+
		"there, so the working copy is not set up. That is not a lint finding or a wrong plan, and nothing was recorded for this build. "+
		"%s If the lint command itself is wrong, start again with --lint-cmd \"<command>\".\n%s", lint, b.Work(), evidence, had, tail), " \t\n")
}

// AtStart is what the start says of the checks: the format command, and how lint did before any change.
type AtStart struct {
	FormatCmd   *string    `json:"format_cmd"`
	LintAtStart *StartSaid `json:"lint_at_start,omitzero"`
}

// StartSaid is lint's state at the start, in a sentence.
type StartSaid struct {
	Status string `json:"status"`
	Note   string `json:"note"`
}

var startWords = map[string]string{
	"pass":       "The lint command passes before any change, so every green step runs it and holds the task until it passes.",
	"fail":       "The lint command already fails before any change, so no step is held for it.",
	"unverified": "The lint command could not run at the start, so no step is held for it; the finish runs it.",
}

// said is a refusal's words (or an error's) as a note.
func said(err error) string {
	if r, ok := refusal.As(err); ok {
		return r.Message
	}
	return err.Error()
}

// RecordChecksAtStart records, at the start beside the baseline, the format command (given, else the settings') and how
// the lint command does before any change (build.json's lint_at_start; the caller saves). A lint command whose tools are
// not installed in the working copy refuses the start under checkout-not-set-up, so it is never first found at the
// finish. 0.38.1: build.py record_checks_at_start.
func RecordChecksAtStart(b *core.Build, givenFormat string) (AtStart, error) {
	var out AtStart
	if command := b.FindCommand("format", givenFormat); command != "" {
		b.Record.FormatCmd = ptr(command)
		out.FormatCmd = ptr(command)
	}
	lint := text(b.Record.LintCmd)
	if lint == "" {
		return out, nil
	}
	record := report.LintAtStart{Command: lint, At: b.Stamp()}
	ran, err := b.RunCommand(lint, LintTimeout, "")
	switch {
	case refusal.Is(err, "command-missing"): // the linter cannot run here at all: say so now, not after every task is done
		return out, refusal.New("checkout-not-set-up", LintNotSetUpWords(b, lint, strings.TrimRight(said(err), "."), ""))
	case err != nil:
		if _, ok := refusal.As(err); !ok {
			return out, err
		}
		record.Status, record.Note = "unverified", said(err)
	default:
		if !ran.Passed {
			missing := suite.EnvironmentFault(&suite.Run{Passed: false, Output: ran.Output, OutputTail: ran.OutputTail})
			if missing == "" {
				missing = LintToolsMissing(ran)
			}
			if missing != "" {
				return out, refusal.New("checkout-not-set-up", LintNotSetUpWords(b, lint, missing, ran.OutputTail))
			}
		}
		record.Status = "fail"
		if ran.Passed {
			record.Status = "pass"
		}
		record.ExitCode, record.Seconds = ptr(ran.ExitCode), ptr(ran.Seconds)
	}
	b.Record.LintAtStart = &record
	out.LintAtStart = &StartSaid{Status: record.Status, Note: startWords[record.Status]}
	return out, nil
}

// ChecksAtGreen runs, after the suite passes at green and before anything is committed, the lint command when one is
// recorded and it passed at the start (for the finish's fix task, whenever it did not already fail at the start); its
// failure refuses the step under lint-red. A fix task also needs the format check to pass (format-red). Returns what
// the answer's note adds, a sentence each. 0.38.1: build.py checks_at_green.
func ChecksAtGreen(b *core.Build, task *core.Task) (string, error) {
	lint, start := LintCmd(b), LintStartState(b)
	fixTask := task.AddedBy == FixAddedBy
	var notes []string
	switch {
	case lint != "" && (start == "pass" || fixTask && start != "fail"):
		ran, err := b.RunCommand(lint, LintTimeout, "")
		if err != nil {
			if _, ok := refusal.As(err); !ok {
				return "", err
			}
			notes = append(notes, fmt.Sprintf(" The lint command could not run (%s), so it did not hold the task.", said(err)))
		} else if !ran.Passed {
			return "", refusal.New("lint-red", LintRedWords(b, task, start)+"\n"+ran.OutputTail)
		} else {
			notes = append(notes, " Lint passed.")
		}
	case lint != "" && start == "fail":
		notes = append(notes, " The lint command was already failing when this build started, so green does not hold the task for it.")
	case lint != "":
		notes = append(notes, " The lint command was not checked when this build started, so green does not hold the task for it; the finish runs it.")
	}
	if fixTask && FormatCmd(b) != "" {
		checked, err := FormatCheck(b)
		if err != nil {
			return "", err
		}
		if checked.Status == "fail" {
			return "", refusal.New("format-red", fmt.Sprintf("%s: the whole suite passes, but the format check does not, so nothing was committed. %s Run %s format %s %s, then this step again.",
				task.ID, FormatProblem(checked), b.Command(), b.ID, task.ID))
		}
		if checked.Status == "pass" {
			notes = append(notes, " The format check passed.")
		}
	}
	return strings.Join(notes, ""), nil
}

// LintRedWords is why green refused for lint, and what to do next. 0.38.1: build.py lint_red_words.
func LintRedWords(b *core.Build, task *core.Task, start string) string {
	since := ""
	if start == "pass" {
		since = " It passed when this build started, so what it reports comes from this build's changes."
	}
	formatting := ""
	if FormatCmd(b) != "" {
		formatting = fmt.Sprintf(" %s format %s %s runs the format command on this task's files.", b.Command(), b.ID, task.ID)
	}
	return fmt.Sprintf("%s: the whole suite passes, but the lint command (%s) does not, so nothing was committed.%s Fix what it reports below, "+
		"then run this step again.%s %s lint %s runs the check again at any time and changes nothing. A committed test changes only with "+
		`--amend-test "<what the linter asked>", and a file this task was not given only with --allow-extra "<why>"; both are recorded for the reviewers.`,
		task.ID, LintCmd(b), since, formatting, b.Command(), b.ID)
}

// TicketFiles are the files this ticket's build has changed so far, committed or not, that exist now, with what main
// brought left out and by-products too. It is suite.Hooks.TicketFiles. 0.38.1: build.py ticket_files.
func TicketFiles(b *core.Build) ([]string, error) {
	changes := report.OwnChanges(b)
	names := map[string]bool{}
	if changes.Paths != nil {
		for _, n := range changes.Paths {
			names[n] = true
		}
	} else {
		for _, n := range strings.Split(b.Git(b.Work(), "diff", "--name-only", changes.Base+"..HEAD").Stdout, "\n") {
			if strings.TrimSpace(n) != "" {
				names[n] = true
			}
		}
	}
	for _, n := range b.ChangedFiles() {
		names[n] = true
	}
	var out []string
	for n := range names {
		if !core.IsByproduct(n) && isFile(filepath.Join(b.Work(), n)) {
			out = append(out, n)
		}
	}
	slices.Sort(out)
	return out, nil
}

// Formatted is one run of the format command.
type Formatted struct {
	Skipped  string       // why it did not run ({files} named no file)
	Result   *core.Result // the run; nil when skipped
	Changed  []string     // the files it changed
	Restored []string     // those put back as they were
}

// content is a file's bytes, or that it is not there.
type content struct {
	data    []byte
	present bool
}

func read(path string) (content, error) {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return content{}, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return content{}, err
	}
	return content{data, true}, nil
}

// RunFormatter runs the format command: with {files} in it, on exactly those of files that exist; otherwise as written.
// Every file it changed that is not in keep is put back as it was before the run. A command that cannot run is refused
// as RunCommand refuses it. 0.38.1: build.py run_formatter.
func RunFormatter(b *core.Build, command string, files, keep []string) (*Formatted, error) {
	work := b.Work()
	if strings.Contains(command, "{files}") {
		var quoted []string
		for _, n := range files {
			if isFile(filepath.Join(work, n)) {
				quoted = append(quoted, shellQuote(n))
			}
		}
		if len(quoted) == 0 {
			return &Formatted{Skipped: "There is no changed file to format.", Changed: []string{}, Restored: []string{}}, nil
		}
		command = strings.ReplaceAll(command, "{files}", strings.Join(quoted, " "))
	}
	snapshot := map[string]content{}
	for _, n := range union(b.ChangedFiles(), files) {
		c, err := read(filepath.Join(work, n))
		if err != nil {
			return nil, fmt.Errorf("reading %s before formatting: %w", n, err)
		}
		snapshot[n] = c
	}
	ran, err := b.RunCommand(command, LintTimeout, "")
	if err != nil {
		return nil, err
	}
	done := &Formatted{Result: ran, Changed: []string{}, Restored: []string{}}
	var before []string
	for n := range snapshot {
		before = append(before, n)
	}
	for _, n := range union(before, b.ChangedFiles()) {
		was, known := snapshot[n]
		now, err := read(filepath.Join(work, n))
		if err != nil {
			return nil, fmt.Errorf("reading %s after formatting: %w", n, err)
		}
		if !known || now.present != was.present || !bytes.Equal(now.data, was.data) {
			done.Changed = append(done.Changed, n)
		}
	}
	for _, n := range done.Changed {
		if slices.Contains(keep, n) {
			continue
		}
		path := filepath.Join(work, n)
		was, known := snapshot[n]
		switch {
		case known && !was.present:
			if isFile(path) {
				_ = os.Remove(path)
			}
		case known:
			if err := os.WriteFile(path, was.data, 0o644); err != nil {
				return nil, fmt.Errorf("putting %s back: %w", n, err)
			}
		case b.GitOK(work, "ls-files", "--error-unmatch", "--", n):
			b.Git(work, "checkout", "--", n)
		case isFile(path):
			_ = os.Remove(path)
		}
		done.Restored = append(done.Restored, n)
	}
	return done, nil
}

// FormatCheck is whether the recorded format command would change any file this ticket changed. Nothing is left changed:
// every file it touches is put back. A project's other files are not this ticket's, so they never fail it. 0.38.1:
// build.py format_check.
func FormatCheck(b *core.Build) (report.Check, error) {
	command := FormatCmd(b)
	if command == "" {
		return report.Check{Status: "none configured"}, nil
	}
	files, err := TicketFiles(b)
	if err != nil {
		return report.Check{}, err
	}
	done, err := RunFormatter(b, command, files, nil)
	if err != nil {
		if _, ok := refusal.As(err); ok {
			return report.Check{Command: ptr(command), Status: "unverified", Note: said(err)}, nil
		}
		return report.Check{}, err
	}
	if done.Skipped != "" {
		return report.Check{Command: ptr(command), Status: "pass", Note: done.Skipped}, nil
	}
	ran := done.Result
	var would []string
	for _, n := range done.Changed {
		if slices.Contains(files, n) {
			would = append(would, n)
		}
	}
	slices.Sort(would)
	answer := report.Check{Command: ptr(command), Status: "fail", ExitCode: ptr(ran.ExitCode), Seconds: ptr(ran.Seconds), WouldChange: would}
	if ran.Passed && len(would) == 0 {
		answer.Status = "pass"
	}
	if !ran.Passed {
		answer.OutputTail = ran.OutputTail
	}
	return answer, nil
}

// FormatProblem is the format check's failure in words, with the excerpt when the command itself failed. 0.38.1:
// build.py format_problem.
func FormatProblem(c report.Check) string {
	words := fmt.Sprintf("The format command (%s) did not succeed.", text(c.Command))
	if len(c.WouldChange) > 0 {
		words = "The format check would change files this ticket changed: " + strings.Join(c.WouldChange[:min(len(c.WouldChange), 20)], ", ") + "."
	}
	if c.OutputTail != "" {
		words += "\n" + c.OutputTail
	}
	return words
}

// OpenStyleFixTask opens, when every task is done and only lint or the format check fails, one fix task (L-Tnn [impl])
// the builder completes with the ordinary green step, where the whole suite and the lint command must pass. It names
// no file, so it may change any; committed tests stay frozen. It is not a revision round and uses no round. It is
// added to the record and to plan.md, and recorded as a deviation (the caller saves). Returns the words. 0.38.1:
// build.py open_style_fix_task.
func OpenStyleFixTask(b *core.Build, lintFailed, formatFailed bool) (string, error) {
	var parts []string
	if lintFailed {
		parts = append(parts, "the lint command")
	}
	if formatFailed {
		parts = append(parts, "the format check")
	}
	what := strings.Join(parts, " and ")
	count := 0
	for _, t := range b.Record.Tasks {
		if t.AddedBy == FixAddedBy {
			count++
		}
	}
	id := fmt.Sprintf("L-T%02d", count+1)
	b.Record.Tasks = append(b.Record.Tasks, core.Task{ID: id, Kind: "impl", Text: FixTaskText, IDs: []string{}, Files: []string{}, Status: "pending",
		AddedBy: FixAddedBy, TaskLoop: ptr(b.Record.Loop)})
	if err := addPlanLine(b, fmt.Sprintf("- [ ] %s [impl] %s", id, FixTaskText)); err != nil {
		return "", err
	}
	d := b.Deviation("", "lint-fix-task", fmt.Sprintf("The finish found %s failing with every task done, so the station opened %s for style, "+
		"lint and type fixes only. It is not a revision round and used no round.", what, id))
	d.By = "build station"
	if d.Rest == nil {
		d.Rest = store.Rest{}
	}
	d.Rest["opened_task"] = core.Raw(id)
	d.Rest["lint_failed"] = core.Raw(lintFailed)
	d.Rest["format_failed"] = core.Raw(formatFailed)
	formatting := ""
	if FormatCmd(b) != "" {
		formatting = fmt.Sprintf(" %s format %s %s runs the format command on the files you change.", b.Command(), b.ID, id)
	}
	return fmt.Sprintf("Every task is done and only %s fails, so the station opened %s [impl] for it. Fix only style, lint and type findings, "+
		"with no change in behaviour, then complete it with %s green %s %s (the whole suite and the lint command must pass) and run %s finish %s "+
		"again.%s %s lint %s shows the findings at any time. It may change any file; a committed test changes only with --amend-test "+
		`"<what the linter asked>". No review round is used, and the reviewers see the task.`,
		what, id, b.Command(), b.ID, id, b.Command(), b.ID, formatting, b.Command(), b.ID), nil
}

// Repairs is how many repair tasks the current round has opened.
func Repairs(b *core.Build) int {
	count := 0
	for _, t := range b.Record.Tasks {
		if t.AddedBy == RepairAddedBy && t.TaskLoop != nil && *t.TaskLoop == b.Record.Loop {
			count++
		}
	}
	return count
}

// OpenRepairTask opens, when every task is done and committed and the whole suite fails, one repair task (R-Tnn
// [impl]) the builder completes with the ordinary green step, where the whole suite must pass. The build carries on
// from where it is: nothing is set aside, no round is used, and no plan is written again. It names no file, so it may
// change any; a committed test that the ticket rightly outdates (a list of routes, a count, a line of the README)
// changes with --amend-test, recorded for the reviewers. It is added to the record and to plan.md and recorded as a
// deviation (the caller saves). byPerson says a person asked for it after MaxRepairs. Returns the words.
func OpenRepairTask(b *core.Build, byPerson bool) (string, error) {
	count := 0
	for _, t := range b.Record.Tasks {
		if t.AddedBy == RepairAddedBy {
			count++
		}
	}
	id := fmt.Sprintf("R-T%02d", count+1)
	b.Record.Tasks = append(b.Record.Tasks, core.Task{ID: id, Kind: "impl", Text: RepairTaskText, IDs: []string{}, Files: []string{}, Status: "pending",
		AddedBy: RepairAddedBy, TaskLoop: ptr(b.Record.Loop)})
	if err := addPlanLine(b, fmt.Sprintf("- [ ] %s [impl] %s", id, RepairTaskText)); err != nil {
		return "", err
	}
	d := b.Deviation("", "suite-repair-task", fmt.Sprintf("The finish found the whole suite failing with every task done, so the station opened %s "+
		"to repair it in place. Nothing built was set aside, and it is not a revision round and used no round.", id))
	d.By = "build station"
	if d.Rest == nil {
		d.Rest = store.Rest{}
	}
	d.Rest["opened_task"] = core.Raw(id)
	d.Rest["by_person"] = core.Raw(byPerson)
	return fmt.Sprintf("Every task is done and the whole suite fails, so the station opened %s [impl] to repair it in place: nothing built is set "+
		"aside and no plan is written again. Read the failures above and make the smallest change that fixes them, in whatever file it belongs. "+
		"Where a test from an earlier slice holds something this ticket rightly changes (a list of routes or files, a count, a line of the README), "+
		`bring that test up to date and pass --amend-test "<what changed and why>"; never weaken a test to hide a real fault in this ticket's code. `+
		"A test that only timed out under load needs no change: run the step again. Complete it with %s green %s %s (the whole suite must pass) and "+
		"run %s finish %s again. No review round is used, and the reviewers see the task and every reason you give.",
		id, b.Command(), b.ID, id, b.Command(), b.ID), nil
}

// addPlanLine puts a task line into plan.md: before its file touch map when it has one, else at its end.
func addPlanLine(b *core.Build, line string) error {
	path := b.File("plan.md")
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("reading plan.md: %w", err)
	}
	body := string(data)
	const marker = "\n## File touch map"
	if strings.Contains(body, marker) {
		body = strings.Replace(body, marker, line+"\n"+marker, 1)
	} else {
		body = strings.TrimRight(body, "\n") + "\n" + line + "\n"
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		return fmt.Errorf("writing plan.md: %w", err)
	}
	return nil
}

var shellSafeRE = regexp.MustCompile(`^[\w@%+=:,./-]+$`)

// shellQuote quotes a file name for a command line as a POSIX shell (and proc.Split) reads it.
func shellQuote(s string) string {
	if s == "" {
		return "''"
	}
	if shellSafeRE.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'"'"'`) + "'"
}

func union(a, b []string) []string {
	out := append(append([]string{}, a...), b...)
	slices.Sort(out)
	return slices.Compact(out)
}

func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

func cutRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}
