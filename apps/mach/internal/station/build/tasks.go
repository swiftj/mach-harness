package build

import (
	"encoding/json/v2"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"

	"mach/internal/cli"
	"mach/internal/refusal"
	"mach/internal/station/build/core"
	"mach/internal/station/build/plan"
	"mach/internal/store"
	"mach/internal/work"
)

// TaskAnswer is what add-task and edit-task answer.
type TaskAnswer struct {
	Status string   `json:"status"` // "ADDED" or "EDITED"
	Task   string   `json:"task"`
	Kind   string   `json:"kind"`
	Text   string   `json:"text,omitzero"`
	IDs    []string `json:"ids,omitzero"`
	Files  []string `json:"files,omitzero"`
}

func (a *TaskAnswer) Words() string {
	verb := "added"
	if a.Status == "EDITED" {
		verb = "rewritten"
	}
	return lines(fmt.Sprintf("%s [%s] was %s.", a.Task, a.Kind, verb), a.Text)
}

// revising reports whether a revision round is under way: the only time tasks are added or edited.
func revising(b *core.Build) bool {
	return (b.Record.Loop != 0 || b.Record.NotesOpen()) && b.Info.Stage == work.Building
}

func (s *station) runAddTask(c *cli.Call, o *Options) (any, error) {
	b, err := s.open(c, o.Ticket)
	if err != nil {
		return nil, err
	}
	return s.AddTask(b, o.Kind, o.Text, o.Files)
}

// AddTask adds a task during a revision round (0.38.1 cmd_add_task): R<loop>-T<nn>, at the end of the tasks and of the
// plan's task list.
func (s *station) AddTask(b *core.Build, kind, text string, files []string) (any, error) {
	if !slices.Contains(plan.Kinds, kind) {
		return nil, cli.Usagef("--kind is one of %s", strings.Join(plan.Kinds, ", "))
	}
	if strings.TrimSpace(text) == "" {
		return nil, cli.Usagef("--text is required")
	}
	if err := b.RequireStarted(); err != nil {
		return nil, err
	}
	if !revising(b) {
		return nil, refusal.New("not-revising", "Tasks are added only during a revision round. The plan comes from the intent skill; if it is wrong, "+
			"report a plan defect instead.")
	}
	if decisions := adrFiles(b, files); len(decisions) > 0 {
		return nil, refusal.Newf("adr-files", "A task may not change architecture decision records (%s): only people change an ADR.",
			strings.Join(head(decisions, 3), ", "))
	}
	prefix := fmt.Sprintf("R%d-", b.Record.Loop)
	count := 0
	for _, t := range b.Record.Tasks {
		if strings.HasPrefix(t.ID, prefix) {
			count++
		}
	}
	id := fmt.Sprintf("%sT%02d", prefix, count+1)
	text = strings.Join(strings.Fields(text), " ")
	if err := checkTaskIDs(b, id, text, fmt.Sprintf(`%s add-task %s --kind %s --text "<text>"`, b.Command(), b.ID, kind)); err != nil {
		return nil, err
	}
	b.Record.Tasks = append(b.Record.Tasks, core.Task{ID: id, Kind: kind, Text: text, IDs: plan.IDs(text), Files: sortedSet(files), Status: "pending"})
	line := "- [ ] " + id + " [" + kind + "] " + text
	if len(files) > 0 {
		line += plan.FilesSeparator + fileList(files)
	}
	if err := addPlanLine(b, line); err != nil {
		return nil, err
	}
	if err := b.Save(); err != nil {
		return nil, err
	}
	return &TaskAnswer{Status: "ADDED", Task: id, Kind: kind}, nil
}

// addPlanLine puts a task line at the end of plan.md's tasks, before its file touch map; a ticket with no plan.md is
// left as it is.
func addPlanLine(b *core.Build, line string) error {
	path := b.File("plan.md")
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	body := string(data)
	const marker = "\n## File touch map"
	if strings.Contains(body, marker) {
		body = strings.Replace(body, marker, line+"\n"+marker, 1)
	} else {
		body = strings.TrimRight(body, "\n") + "\n" + line + "\n"
	}
	return store.WriteFile(path, []byte(body), 0o644)
}

func fileList(files []string) string {
	quoted := make([]string, len(files))
	for i, name := range files {
		quoted[i] = "`" + name + "`"
	}
	return strings.Join(quoted, ", ")
}

// specIDs are the requirement IDs the ticket's spec holds; false when spec.json cannot be read.
func specIDs(b *core.Build) ([]string, bool) {
	type entry struct {
		ID string `json:"id"`
	}
	var spec struct {
		Invariants []entry    `json:"invariants"`
		Functional []entry    `json:"functional_requirements"`
		Scenarios  []entry    `json:"scenarios"`
		Rest       store.Rest `json:"-"`
	}
	if err := store.Read(b.File("spec.json"), &spec); err != nil {
		return nil, false
	}
	var ids []string
	for _, group := range [][]entry{spec.Invariants, spec.Functional, spec.Scenarios} {
		for _, e := range group {
			if e.ID != "" {
				ids = append(ids, e.ID)
			}
		}
	}
	return sortedSet(ids), true
}

// checkTaskIDs refuses a revision task that names a requirement ID the spec does not have.
func checkTaskIDs(b *core.Build, id, text, again string) error {
	named := plan.IDs(text)
	known, ok := specIDs(b)
	if len(named) == 0 || !ok {
		return nil
	}
	var unknown []string
	for _, item := range named {
		if !slices.Contains(known, item) {
			unknown = append(unknown, item)
		}
	}
	if len(unknown) == 0 {
		return nil
	}
	have := "The spec has no requirement IDs, so the task names none. "
	if len(known) > 0 {
		have = "The spec's IDs are: " + strings.Join(known, ", ") + ". "
	}
	return refusal.Newf("unknown-requirement-id", "The text of %s names %s, which the ticket's spec does not have, so nothing was changed. %sWrite "+
		"the text again with IDs from the spec: %s.", id, strings.Join(unknown, ", "), have, again)
}

var revisionTaskRE = regexp.MustCompile(`^R\d+-T\d+$`)

func (s *station) runEditTask(c *cli.Call, o *Options) (any, error) {
	b, err := s.open(c, o.Ticket)
	if err != nil {
		return nil, err
	}
	return s.EditTask(b, o.Task, o.Text, o.Files)
}

// EditTask rewrites a revision task no step has been taken on yet: its text and, when given, its files (0.38.1
// cmd_edit_task). The change is recorded for the reviewers.
func (s *station) EditTask(b *core.Build, taskID, text string, given []string) (any, error) {
	if err := b.RequireStarted(); err != nil {
		return nil, err
	}
	if !revising(b) {
		return nil, refusal.New("not-revising", "Tasks are edited only during a revision round, as they are added. The plan comes from the intent "+
			"skill; if it is wrong, report a plan defect instead.")
	}
	task, err := b.Task(taskID)
	if err != nil {
		return nil, err
	}
	if !revisionTaskRE.MatchString(task.ID) {
		return nil, refusal.Newf("not-a-revision-task", "%s is a task of the plan, not one added in a revision round, so it is not edited here. "+
			"If it is wrong, report a plan defect; in a revision round, %s add-task adds the task it needs.", task.ID, core.Cmd)
	}
	if task.Done() || taskStarted(task) {
		what := "a step ran on it"
		if task.Done() {
			what = "done"
		}
		return nil, refusal.Newf("task-started", "%s has been worked on already (%s), so its record stays as it is. Add a task for what is still "+
			"needed: %s add-task %s --kind %s --text \"<text>\".", task.ID, what, b.Command(), b.ID, task.Kind)
	}
	files := task.Files
	if len(given) > 0 {
		files = sortedSet(given)
	}
	if decisions := adrFiles(b, files); len(decisions) > 0 {
		return nil, refusal.Newf("adr-files", "A task may not change architecture decision records (%s): only people change an ADR.",
			strings.Join(head(decisions, 3), ", "))
	}
	text = strings.Join(strings.Fields(text), " ")
	if text == "" {
		return nil, refusal.Newf("text-empty", "--text is empty. Give %s the text it should have.", task.ID)
	}
	if err := checkTaskIDs(b, task.ID, text, fmt.Sprintf(`%s edit-task %s %s --text "<text>"`, b.Command(), b.ID, task.ID)); err != nil {
		return nil, err
	}
	beforeText, beforeFiles := task.Text, slices.Clone(task.Files)
	task.Text, task.IDs, task.Files = text, plan.IDs(text), nonNil(files)
	if err := rewritePlanLine(b, task); err != nil {
		return nil, err
	}
	detail := fmt.Sprintf("%s was rewritten before any step on it: %s -> %s", task.ID, quoted(beforeText), quoted(text))
	if !slices.Equal(beforeFiles, files) {
		detail += fmt.Sprintf("; files %s -> %s", quoted(nonNil(beforeFiles)), quoted(nonNil(files)))
	}
	b.Deviation(task.ID, "task-edited", detail+".")
	if err := b.Save(); err != nil {
		return nil, err
	}
	return &TaskAnswer{Status: "EDITED", Task: task.ID, Kind: task.Kind, Text: text, IDs: task.IDs, Files: task.Files}, nil
}

// taskStarted reports whether a step has run on a task: what a step records is there.
func taskStarted(t *core.Task) bool {
	if t.Commit != nil || t.FirstRun != "" || len(t.TestsFirstRun) > 0 || t.TestRun != nil || len(t.FilesChanged) > 0 {
		return true
	}
	_, ok := t.Rest["started_at"]
	return ok
}

// rewritePlanLine puts a task's line in plan.md as the task now is.
func rewritePlanLine(b *core.Build, task *core.Task) error {
	path := b.File("plan.md")
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	line := "- [ ] " + task.ID + " [" + task.Kind + "] " + task.Text
	if len(task.Files) > 0 {
		line += plan.FilesSeparator + fileList(task.Files)
	}
	pattern := regexp.MustCompile(`(?m)^[ \t]*[-*+][ \t]+\[ \][ \t]+` + regexp.QuoteMeta(task.ID) + `[ \t]+\[\w+\][^\n]*$`)
	body := string(data)
	if at := pattern.FindStringIndex(body); at != nil {
		body = body[:at[0]] + line + body[at[1]:]
	}
	return store.WriteFile(path, []byte(body), 0o644)
}

// quoted is a value as JSON writes it, for a record a person reads.
func quoted(v any) string {
	data, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	return string(data)
}
