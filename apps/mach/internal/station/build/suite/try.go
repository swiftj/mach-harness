package suite

import (
	"fmt"
	"os"

	"mach/internal/refusal"
	"mach/internal/station/build/core"
)

// Try: the builder's own focused run. It runs the focused command for the open task's changed test files (or the
// ticket's tests when it changed none) and says what it printed and how long it took. It records nothing, judges
// nothing, and never runs the whole suite.

// TryAnswer is what try says.
type TryAnswer struct {
	Task     *string  `json:"task"`
	Scope    string   `json:"scope"`
	Files    []string `json:"files"`
	Status   string   `json:"status"` // "NOT_RUN", "PASSED", "FAILED", "STOPPED"
	Why      string   `json:"why,omitzero"`
	Command  string   `json:"command,omitzero"`
	Seconds  *float64 `json:"seconds,omitzero"`
	ExitCode *int     `json:"exit_code,omitzero"`
	Output   string   `json:"output,omitzero"`
	Next     string   `json:"next"`
}

// Succeeded reports whether a program should hear success: the run passed, or nothing ran. A try that ran nothing or failed ends with exit code 1 for a program.
func (a *TryAnswer) Succeeded() bool { return a.Status == "PASSED" || a.Status == "NOT_RUN" }

// TryWhere is the build a try runs in: the ticket's, or a lane's when lane is named or the task is one of an open
// lane's. Refused under lanes-not-open (a lane named while the lanes are not open), lane-not-open (a lane with no
// working copy yet) and lanes-open (the ticket's own working copy while lanes are open). 0.38.1: build.py cmd_try.
func TryWhere(b *core.Build, lane, task string) (*core.Build, error) {
	if err := b.RequireStarted(); err != nil {
		return nil, err
	}
	lanes := b.Record.Lanes
	open := lanes != nil && lanes.State == "open"
	if lane == "" && task != "" && open {
		for _, e := range lanes.Lanes {
			for _, id := range e.Tasks {
				if id == task {
					lane = e.Lane
				}
			}
		}
	}
	if lane == "" {
		if open {
			return nil, refusal.Newf("lanes-open", "The lanes of %s are open (%s), so nothing is built in the ticket's own working copy until they are joined.",
				b.ID, joinNames(lanes.Names())).Then(fmt.Sprintf("In a lane: %s try %s <task> (or --lane <L>).", b.Command(), b.ID))
		}
		return b, nil
	}
	if !open {
		return nil, refusal.Newf("lanes-not-open", "The lanes of %s are not open, so there is no lane %s to try in.", b.ID, lane).
			Then(fmt.Sprintf("Run: %s try %s", b.Command(), b.ID))
	}
	view, err := b.Lane(lane)
	if err != nil {
		return nil, err
	}
	if info, err := os.Stat(view.Work()); len(view.Record.Tasks) == 0 || err != nil || !info.IsDir() {
		return nil, refusal.Newf("lane-not-open", "Lane %s of %s has no working copy yet.", lane, b.ID)
	}
	return view, nil
}

func joinNames(names []string) string {
	out := ""
	for i, n := range names {
		if i > 0 {
			out += ", "
		}
		out += n
	}
	return out
}

// Try runs the open task's changed test files on their own (or the ticket's tests when it changed none) in the build
// TryWhere gave, and says what it printed and how long it took. taskID "" is the next task. Nothing is recorded.
// 0.38.1: build.py cmd_try.
func (s *Suite) Try(taskID string) (*TryAnswer, error) {
	b := s.B
	var task *core.Task
	if taskID != "" {
		t, err := b.Task(taskID)
		if err != nil {
			return nil, err
		}
		task = t
	} else {
		task = b.Record.NextTask()
	}
	if _, err := s.EnsureSetup(SetupOptions{NoSave: true}); err != nil {
		return nil, err
	}
	var changed []string
	for _, name := range b.ChangedFiles() {
		if s.TestKind(name, true) != "" {
			changed = append(changed, name)
		}
	}
	answer := &TryAnswer{Scope: ScopeNew, Files: changed}
	if len(changed) == 0 {
		answer.Scope, answer.Files = ScopeTicket, s.TicketTestFiles(nil)
	}
	if task != nil {
		id := task.ID
		answer.Task = &id
	}
	plan, why, err := s.FocusedPlan(answer.Files, false)
	if err != nil {
		return nil, err
	}
	if plan == nil {
		answer.Status, answer.Why = "NOT_RUN", why
		answer.Next = "Nothing ran. The step itself (red, green or done) runs the tests it needs; do not run the project's whole test command yourself."
		return answer, nil
	}
	run, err := s.RunFocused(plan, false)
	if err != nil {
		return nil, err
	}
	answer.Status = "FAILED"
	switch {
	case run.TimedOut():
		answer.Status = "STOPPED"
		answer.Why = s.LimitWords(run, "try again", "the run")
	case run.Passed:
		answer.Status = "PASSED"
	}
	took, code := run.Seconds, run.ExitCode
	answer.Command, answer.Seconds, answer.ExitCode, answer.Output = run.Command, &took, &code, run.OutputTail
	answer.Next = "Nothing was recorded or judged. When the work is ready, complete the task with its step."
	return answer, nil
}
