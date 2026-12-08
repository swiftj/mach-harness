package build

import (
	"fmt"
	"strings"

	"mach/internal/cli"
	"mach/internal/station/build/brief"
	"mach/internal/station/build/core"
	"mach/internal/station/build/lanework"
	"mach/internal/station/build/mainline"
	"mach/internal/station/build/plan"
	"mach/internal/work"
	"os"
)

// NextAnswer is what next answers: the next task with the spec text it must satisfy, or that the lanes come next
// (LANES), or that every task is done (ALL_TASKS_DONE).
type NextAnswer struct {
	Status       string             `json:"status,omitzero"` // "LANES", "ALL_TASKS_DONE", or "" for a task
	Lanes        []string           `json:"lanes,omitzero"`
	Task         string             `json:"task,omitzero"`
	Kind         string             `json:"kind,omitzero"`
	CompleteWith string             `json:"complete_with,omitzero"`
	Text         string             `json:"text,omitzero"`
	Files        any                `json:"files,omitzero"` // the task's files, or a sentence when the plan names none
	Progress     string             `json:"progress,omitzero"`
	Suite        string             `json:"suite,omitzero"`
	Workdir      string             `json:"workdir,omitzero"`
	Main         *mainline.NextMain `json:"main,omitzero"`
	Spec         *brief.Excerpt     `json:"spec,omitzero"`
	Brief        *string            `json:"brief,omitzero"`
	ADRsForTask  []brief.TaskADR    `json:"adrs_for_task,omitzero"`
	// MatrixCases is the decision matrix's cases as data (work.MatrixCasesFile), on the test task that tests the matrix:
	// the test's table is built from this file, not retyped from the spec.
	MatrixCases *string `json:"matrix_cases,omitzero"`
	Next        string  `json:"next,omitzero"`
}

func (a *NextAnswer) Words() string {
	var out []string
	if a.Main != nil {
		out = append(out, a.Main.BroughtIn, a.Main.Note)
	}
	switch a.Status {
	case "LANES":
		out = append(out, "The lanes come next: "+strings.Join(a.Lanes, ", ")+".", a.Next)
	case "TESTS":
		out = append(out, "The tests come next, all at the same time: "+strings.Join(a.Lanes, ", ")+".", a.Next)
	case "ALL_TASKS_DONE":
		out = append(out, "Every task is done.", "Next: "+a.Next)
	default:
		out = append(out, fmt.Sprintf("%s [%s] (%s; complete it with '%s')", a.Task, a.Kind, a.Progress, a.CompleteWith), a.Text,
			fmt.Sprintf("Files: %v", a.Files), "Work in "+a.Workdir+". The suite is "+a.Suite+".")
		if a.Brief != nil {
			out = append(out, "Brief: "+*a.Brief)
		}
		if a.MatrixCases != nil {
			out = append(out, "The matrix's cases, as data to build the test's table from: "+*a.MatrixCases)
		}
	}
	return lines(out...)
}

func (s *station) runNext(c *cli.Call, o *Options) (any, error) {
	b, err := s.open(c, o.Ticket)
	if err != nil {
		return nil, err
	}
	return s.Next(b, o.Lane, o.Holder)
}

// Next is the next task, after bringing main in when it moved (0.38.1 cmd_next). With a lane, the lane's next task.
func (s *station) Next(b *core.Build, lane, holder string) (any, error) {
	if err := b.RequireStarted(); err != nil {
		return nil, err
	}
	if lane != "" {
		return lanework.LaneNext(b, lane, holder, laneHooks())
	}
	record := lanework.Record(b)
	if record != nil && record.State == "open" {
		return nil, lanework.LanesOpenRefusal(b)
	}
	var synced *core.MainMerge
	if b.Info.Stage == work.Building {
		if _, err := lanework.RecoverInterrupted(b, "next"); err != nil {
			return nil, err
		}
		var err error
		if synced, err = mainline.BringInBetweenTasks(b, false); err != nil {
			return nil, err
		}
	}
	said := mainline.NextSays(b, synced)
	task := b.Record.NextTask()
	if record != nil && record.State == "planned" && task != nil && lanework.LaneOf(b, task.ID) != "" {
		return &NextAnswer{Status: "LANES", Lanes: record.Names(), Main: said, Next: lanework.LanesNext}, nil
	}
	if task == nil {
		return &NextAnswer{Status: "ALL_TASKS_DONE", Main: said, Next: fmt.Sprintf("%s finish %s", b.Command(), b.ID)}, nil
	}
	// Several test tasks in a row are written at the same time, each by its own agent, and a builder cannot start
	// agents: it stops here, and whoever drives the build hands them out (build tests) and starts a builder again.
	if stretch := testStretch(b); len(stretch) >= 2 && (b.Record.TestsAtOnce == nil || b.Record.TestsAtOnce.First != stretch[0].ID) {
		var ids []string
		for _, t := range stretch {
			ids = append(ids, t.ID)
		}
		return &NextAnswer{Status: "TESTS", Lanes: ids, Main: said, Next: fmt.Sprintf("Stop here and report that the tests come next: %s are "+
			"written at the same time, each by its own agent, and whoever started you hands them out with %s tests %s and then starts a builder "+
			"again. Write none of them yourself.", strings.Join(ids, ", "), b.Command(), b.ID)}, nil
	}
	written, err := brief.Refresh(b)
	if err != nil {
		return nil, err
	}
	var files any = task.Files
	if len(task.Files) == 0 {
		files = "The plan names no files for this task."
	}
	excerpt := brief.SpecExcerpt(b, task.IDs)
	a := &NextAnswer{Task: task.ID, Kind: task.Kind, CompleteWith: plan.StepFor[task.Kind], Text: task.Text, Files: files,
		Progress: fmt.Sprintf("%d of %d done", b.Record.DoneCount(), len(b.Record.Tasks)), Suite: b.Record.Suite, Workdir: b.Work(),
		Main: said, Spec: &excerpt, ADRsForTask: nonNil(brief.ForTask(b, task))}
	if cases := b.File(work.MatrixCasesFile); task.Kind == "test" && strings.Contains(strings.ToLower(task.Text), "decision matrix") {
		if _, err := os.Stat(cases); err == nil {
			a.MatrixCases = &cases
		}
	}
	if written != nil {
		path := b.File(brief.File)
		a.Brief = &path
	} else {
		a.Brief = strOrNil(brief.Path(b))
	}
	return a, nil
}

func (s *station) runUpdate(c *cli.Call, o *Options) (any, error) {
	b, err := s.open(c, o.Ticket)
	if err != nil {
		return nil, err
	}
	return mainline.Update(b)
}
