package lanework

import (
	"fmt"
	"slices"
	"strings"

	"mach/internal/station/build/core"
	"mach/internal/station/build/plan"
)

// RecordedCommits are the commits a working copy's chain is recorded at: every commit a task, a merge of main or the
// join recorded, and the starting point; and, for a lane, the one its chain ends at now (its last task's commit, or its
// fork point). 0.38.1: build.py recorded_commits.
func RecordedCommits(b *core.Build) (map[string]bool, string) {
	r := b.Record
	found := map[string]bool{r.Baseline: true, r.Fork: true}
	last := ""
	if b.Kind == core.LaneBuild {
		last = r.Fork
	}
	for _, t := range r.Tasks {
		if t.Commit != nil {
			found[*t.Commit] = true
		}
		found[t.LaneCommit] = true
		if b.Kind == core.LaneBuild && t.Done() && t.Commit != nil && *t.Commit != "" {
			last = *t.Commit
		}
	}
	for _, m := range r.MainMerges {
		found[m.MergeCommit] = true
	}
	if r.Lanes != nil {
		if j := joinOf(r.Lanes); j != nil {
			found[j.Fork] = true
			if j.Tip != nil {
				found[*j.Tip] = true
			}
			if j.Base != nil {
				found[*j.Base] = true
			}
		}
	}
	delete(found, "")
	return found, last
}

// RecoverInterrupted records a task a step committed and then stopped before recording (killed, or its process died):
// it left the commit on the branch and the task pending, so no gate could go on (the task changed no files) and the
// join would find a commit no task recorded. When the working copy's HEAD is exactly one commit past the recorded chain,
// and that commit is this station's own commit for the next task (its message is the one the station gives it, and
// every file it changed is that task's, and none another lane's), the task is recorded as done at that commit, with a
// deviation saying so. Anything else is left as it is. The caller holds the lanes' lock for a lane. Returns the task
// recovered, or nil. 0.38.1: build.py recover_interrupted.
func RecoverInterrupted(b *core.Build, step string) (*core.Task, error) {
	if len(b.Record.Tasks) == 0 || !isDir(b.Work()) {
		return nil, nil
	}
	task := b.Record.NextTask()
	if task == nil {
		return nil, nil
	}
	head := b.Head()
	known, last := RecordedCommits(b)
	if head == "" || known[head] {
		return nil, nil
	}
	parents := strings.Fields(b.GitOut(b.Work(), "rev-list", "--parents", "-n", "1", head))
	if len(parents) != 2 {
		return nil, nil
	}
	if parent := parents[1]; b.Kind == core.LaneBuild && parent != last || b.Kind != core.LaneBuild && !known[parent] {
		return nil, nil
	}
	if b.GitOut(b.Work(), "log", "-1", "--format=%B", head) != b.TaskMessage(task) {
		return nil, nil
	}
	var files []string
	for _, name := range strings.Split(b.GitOut(b.Work(), "diff-tree", "--no-commit-id", "--name-only", "-r", "--no-renames", head), "\n") {
		if name != "" {
			files = append(files, name)
		}
	}
	slices.Sort(files)
	if len(files) == 0 {
		return nil, nil
	}
	foreign := b.ForeignFiles()
	for _, f := range files {
		if len(task.Files) > 0 && !slices.Contains(task.Files, f) || slices.Contains(foreign, f) {
			return nil, nil
		}
	}
	at := b.Stamp()
	loop := b.Record.Loop
	task.Status, task.Commit, task.FilesChanged, task.At, task.TaskLoop = "done", &head, files, at, &loop
	task.Note = "Recovered: the step committed this task's work and stopped before recording it; recorded at that commit."
	task.Recovered = core.Raw(map[string]string{"at": at, "commit": head})
	if b.Kind == core.LaneBuild {
		task.Lane, task.LaneCommit, task.RanOn = b.LaneName, head, head
	}
	switch task.Kind {
	case "test":
		all := append(append([]string{}, b.Record.TestFiles...), files...)
		slices.Sort(all)
		b.Record.TestFiles = slices.Compact(all)
		b.Record.Suite = "red"
	case "impl":
		b.Record.Suite = "green"
	}
	d := b.Deviation(task.ID, "step-recovered", fmt.Sprintf("%s was committed (%s) by a step that stopped before it recorded the task; the station "+
		"found its own commit, one past the recorded chain, with this task's message and only this task's files, and recorded the task as "+
		"done at it. Its test run was not recorded.", task.ID, short(head, 10)))
	d.Commit, d.By = head, "build station"
	if b.Kind == core.LaneBuild {
		d.Lane = b.LaneName
	}
	if err := b.Tick(task.ID); err != nil {
		return nil, err
	}
	if err := b.Save(); err != nil {
		return nil, err
	}
	more := map[string]any{"task": task.ID}
	if b.Kind == core.LaneBuild {
		more["lane"] = b.LaneName
	}
	b.Gate("build."+step, "pass", "step-recovered", false, more)
	completed := map[string]any{"task": task.ID, "kind": task.Kind, "step": plan.StepFor[task.Kind], "first_run": nil,
		"suite": b.Record.Suite, "commit": short(head, 12)}
	if b.Kind == core.LaneBuild {
		completed["lane"] = b.LaneName
	}
	b.Log().Record("build.task_completed", "build", completed)
	// Save may have merged the record with the disk: give back the task as it is now.
	if t := b.Record.Task(task.ID); t != nil {
		return t, nil
	}
	return task, nil
}
