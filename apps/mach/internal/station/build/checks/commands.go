package checks

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"mach/internal/refusal"
	"mach/internal/station/build/core"
	"mach/internal/station/build/plan"
	"mach/internal/station/build/report"
	"mach/internal/work"
)

// LintAnswer is the lint command's answer: the lint command and the format check, run without changing anything.
type LintAnswer struct {
	Status   string        `json:"status"` // "PASS", "FAIL", or "NONE" when nothing is recorded to run
	TicketID string        `json:"ticket_id"`
	Workdir  string        `json:"workdir,omitzero"`
	Lint     *report.Check `json:"lint,omitzero"`
	Format   *report.Check `json:"format,omitzero"`
	Changed  string        `json:"changed,omitzero"`
	Note     string        `json:"note,omitzero"`
}

// Failed reports whether a check failed: the command ends refused (exit 1) with this answer.
func (a *LintAnswer) Failed() bool { return a.Status == "FAIL" }

// Words says the answer to a person.
func (a *LintAnswer) Words() string {
	if a.Status == "NONE" {
		return a.Note
	}
	var out []string
	for _, c := range []struct {
		name  string
		check *report.Check
	}{{"Lint", a.Lint}, {"Format check", a.Format}} {
		if c.check == nil {
			continue
		}
		line := fmt.Sprintf("%s (%s): %s.", c.name, text(c.check.Command), c.check.Status)
		if len(c.check.WouldChange) > 0 {
			line += " It would change " + strings.Join(c.check.WouldChange, ", ") + "."
		}
		if c.check.Note != "" {
			line += " " + c.check.Note
		}
		if c.check.OutputTail != "" {
			line += "\n" + c.check.OutputTail
		}
		out = append(out, line)
	}
	return strings.Join(append(out, a.Changed), "\n")
}

// Lint runs the recorded lint command and the format check in the build's working copy (a lane's when b is the lane's
// view), changing nothing. 0.38.1: build.py cmd_lint.
func Lint(b *core.Build) (*LintAnswer, error) {
	if err := b.RequireStarted(); err != nil {
		return nil, err
	}
	lint, command := LintCmd(b), FormatCmd(b)
	if lint == "" && command == "" {
		return &LintAnswer{Status: "NONE", TicketID: b.ID, Note: fmt.Sprintf("No lint or format command is recorded for this build, so there is "+
			`nothing to run. Give it one with %s set-commands %s --lint-cmd "<command>" --reason "<why>" (or --format-cmd), then run this again.`, b.Command(), b.ID)}, nil
	}
	answer := &LintAnswer{Status: "PASS", TicketID: b.ID, Workdir: b.Work()}
	failed := false
	if lint != "" {
		ran, err := b.RunCommand(lint, LintTimeout, "")
		switch {
		case err != nil:
			if _, ok := refusal.As(err); !ok {
				return nil, err
			}
			answer.Lint = &report.Check{Command: ptr(lint), Status: "unverified", Note: said(err)}
		default:
			answer.Lint = &report.Check{Command: ptr(lint), Status: "pass", ExitCode: ptr(ran.ExitCode), Seconds: ptr(ran.Seconds)}
			if !ran.Passed {
				failed = true
				answer.Lint.Status, answer.Lint.OutputTail = "fail", ran.OutputTail
				if LintStartState(b) == "fail" {
					answer.Lint.Note = LintFailingAtStart
				}
			}
		}
	}
	if command != "" {
		checked, err := FormatCheck(b)
		if err != nil {
			return nil, err
		}
		answer.Format = &checked
		failed = failed || checked.Status == "fail"
	}
	if failed {
		answer.Status = "FAIL"
	}
	answer.Changed = "Nothing: no file was changed and nothing was committed."
	return answer, nil
}

// openTask is what format, remove and install check first: building has started, the ticket is building, and the task
// named is the open one. verb names the command in the refusals; how is what follows the task in its example.
func openTask(b *core.Build, taskID, verb, nothing, how string) (*core.Task, error) {
	if err := b.RequireStarted(); err != nil {
		return nil, err
	}
	if b.Info.Stage != work.Building {
		return nil, refusal.Newf("wrong-stage", "%s is not building (stage: %s), so it has no open task to %s.", b.ID, b.Info.Stage, nothing).
			Then(fmt.Sprintf("A revision round opens tasks again: %s revise %s --findings <file>.", b.Command(), b.ID))
	}
	task, err := b.Task(taskID)
	if err != nil {
		return nil, err
	}
	first := b.Record.NextTask()
	if task.Done() || first != nil && first.ID != task.ID {
		next := fmt.Sprintf("Every task is done: %s finish %s.", b.Command(), b.ID)
		if first != nil {
			next = fmt.Sprintf("The open task is %s: %s %s %s %s%s.", first.ID, core.Cmd, verb, b.ID, first.ID, how)
		}
		return nil, refusal.Newf("plan-order", "%s is not the open task, so %s.", task.ID, notOpen[verb]).Then(next)
	}
	return task, nil
}

var notOpen = map[string]string{"format": "there is nothing of it to format", "remove": "no file is removed for it",
	"install": "nothing is installed for it"}

// FormatAnswer is the format command's answer.
type FormatAnswer struct {
	Status       string   `json:"status"` // "FORMATTED", "FORMAT_FAILED", "NOTHING_TO_FORMAT"
	Task         string   `json:"task"`
	Command      string   `json:"command,omitzero"`
	Formatted    []string `json:"formatted,omitzero"`
	Committed    string   `json:"committed,omitzero"`
	Restored     []string `json:"restored,omitzero"`
	RestoredNote string   `json:"restored_note,omitzero"`
	OutputTail   string   `json:"output_tail,omitzero"`
	Next         string   `json:"next,omitzero"`
	Note         string   `json:"note,omitzero"`
}

// Failed reports whether the format command failed: the command ends refused (exit 1) with this answer.
func (a *FormatAnswer) Failed() bool { return a.Status == "FORMAT_FAILED" }

// Words says the answer to a person.
func (a *FormatAnswer) Words() string {
	if a.Status == "NOTHING_TO_FORMAT" {
		return a.Note
	}
	out := []string{fmt.Sprintf("%s: formatted %s.", a.Task, listOr(a.Formatted, "no file"))}
	if a.RestoredNote != "" {
		out = append(out, a.RestoredNote)
	}
	if a.OutputTail != "" {
		out = append(out, a.OutputTail, a.Next)
	}
	return strings.Join(append(out, a.Committed), "\n")
}

// Format runs the recorded format command on the open task's changed files and leaves the result uncommitted for its
// step to commit; any other file it changed is put back. 0.38.1: build.py cmd_format.
func Format(b *core.Build, taskID string) (*FormatAnswer, error) {
	task, err := openTask(b, taskID, "format", "format", "")
	if err != nil {
		return nil, err
	}
	command := FormatCmd(b)
	if command == "" {
		return nil, refusal.New("no-format-command", "No format command is recorded for this build.").
			Then(fmt.Sprintf(`Give it one, and run this again: %s set-commands %s --format-cmd "<command>" --reason "<why>". A command with {files} `+
				"in it is run on exactly the task's changed files.", b.Command(), b.ID))
	}
	files := b.ChangedFiles()
	if len(files) == 0 {
		return &FormatAnswer{Status: "NOTHING_TO_FORMAT", Task: task.ID, Note: task.ID + " has changed no file yet, so there is nothing to format."}, nil
	}
	done, err := RunFormatter(b, command, files, files)
	if err != nil {
		return nil, err
	}
	answer := &FormatAnswer{Status: "FORMATTED", Task: task.ID, Command: command, Formatted: []string{},
		Committed: fmt.Sprintf("Nothing. The changes stay uncommitted, and %s %s %s %s commits them with the task.", core.Cmd, plan.StepFor[task.Kind], b.ID, task.ID)}
	for _, n := range done.Changed {
		if slices.Contains(files, n) {
			answer.Formatted = append(answer.Formatted, n)
		}
	}
	if len(done.Restored) > 0 {
		answer.Restored = done.Restored
		answer.RestoredNote = fmt.Sprintf("The format command also changed %s, which had no change before and are not this task's, so they were put "+
			"back exactly as they were.", strings.Join(done.Restored[:min(len(done.Restored), 10)], ", "))
	}
	if done.Result != nil && !done.Result.Passed {
		answer.Status, answer.OutputTail = "FORMAT_FAILED", done.Result.OutputTail
		answer.Next = "Read the output, fix what it names in this task's files, and run this again."
	}
	return answer, nil
}

// RemoveAnswer is the remove command's answer.
type RemoveAnswer struct {
	Status    string   `json:"status"` // "REMOVED"
	Task      string   `json:"task"`
	Removed   []string `json:"removed"`
	Committed string   `json:"committed"`
}

// Words says the answer to a person.
func (a *RemoveAnswer) Words() string {
	return fmt.Sprintf("%s: removed %s.\n%s", a.Task, strings.Join(a.Removed, ", "), a.Committed)
}

// Remove deletes files in the working copy as part of the open task (a file the task renames or retires), so a builder
// needs no shell command for it. Nothing is committed: the task's own step commits the removal, under the same gates as
// any change. Every file is checked before any is removed. 0.38.1: build.py cmd_remove.
func Remove(b *core.Build, taskID string, files []string) (*RemoveAnswer, error) {
	task, err := openTask(b, taskID, "remove", "remove a file in", " <file>")
	if err != nil {
		return nil, err
	}
	workDir := b.Work()
	root := resolve(workDir)
	type chosen struct{ name, path string }
	var picked []chosen
	for _, given := range files {
		name := strings.TrimPrefix(given, "./")
		path := name
		if !filepath.IsAbs(name) {
			path = filepath.Join(workDir, name)
		}
		path = resolve(path)
		inside, err := filepath.Rel(root, path)
		if err != nil || inside == ".." || strings.HasPrefix(inside, ".."+string(filepath.Separator)) {
			return nil, refusal.Newf("outside-checkout", "%s is not inside the ticket's working copy at %s, so nothing was removed.", given, workDir).
				Then("Name the file by its path in the working copy and run this again.")
		}
		if inside == "." || strings.Split(filepath.ToSlash(inside), "/")[0] == ".git" {
			return nil, refusal.Newf("outside-checkout", "%s is part of Git's records for the working copy, so nothing was removed.", given).
				Then("Name a file of the project and run this again.")
		}
		info, err := os.Lstat(path)
		if err == nil && info.IsDir() {
			return nil, refusal.Newf("not-a-file", "%s is a folder. Name each file to remove; a folder goes when its last file does.", given)
		}
		if errors.Is(err, os.ErrNotExist) {
			return nil, refusal.Newf("no-such-file", "%s is not in the ticket's working copy, so there is nothing to remove.", given).
				Then("If it was already removed, carry on with the task.")
		}
		if err != nil {
			return nil, fmt.Errorf("looking at %s: %w", given, err)
		}
		picked = append(picked, chosen{filepath.ToSlash(inside), filepath.Join(workDir, inside)})
	}
	answer := &RemoveAnswer{Status: "REMOVED", Task: task.ID, Removed: []string{},
		Committed: fmt.Sprintf("Nothing. %s %s %s %s commits the removal with the task, under the same checks as any change: a file outside the "+
			"task's files needs a reason, and a committed test needs --amend-test.", core.Cmd, plan.StepFor[task.Kind], b.ID, task.ID)}
	for _, c := range picked {
		if err := os.Remove(c.path); err != nil {
			return nil, fmt.Errorf("removing %s: %w", c.name, err)
		}
		answer.Removed = append(answer.Removed, c.name)
	}
	return answer, nil
}

// resolve is a path with every link in it followed, as far as the path exists (the rest kept as written).
func resolve(path string) string {
	path = filepath.Clean(path)
	if real, err := filepath.EvalSymlinks(path); err == nil {
		return real
	}
	parent := filepath.Dir(path)
	if parent == path {
		return path
	}
	return filepath.Join(resolve(parent), filepath.Base(path))
}

func listOr(items []string, none string) string {
	if len(items) == 0 {
		return none
	}
	return strings.Join(items, ", ")
}
