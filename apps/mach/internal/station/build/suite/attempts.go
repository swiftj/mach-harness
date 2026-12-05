package suite

import (
	"fmt"
	"slices"
	"strings"

	"mach/internal/refusal"
	"mach/internal/station/build/core"
	"mach/internal/store"
)

// A task that needs many tries. A refused green or done is counted on the task (attempts); once it has been refused
// StrugglingTries times, the refusal says so in one more sentence, once to the lifecycle log. Nothing is blocked.

// NotAnAttempt are the refusals that say nothing about the builder's work: the run could not judge it.
var NotAnAttempt = []string{LimitCode, "checkout-not-set-up", "command-missing", "command-unparsable", "no-test-command", "setup-failed",
	"lane-taken-over", "taken-over", "command-env-missing"}

// taskOpenSince is when the task became the open one: the last done task's moment, or the start (a lane's first step)
// when none is done.
func (s *Suite) taskOpenSince() string {
	last := ""
	for _, t := range s.B.Record.Tasks {
		if t.Done() && t.At > last {
			last = t.At
		}
	}
	if last != "" {
		return last
	}
	for _, at := range []string{s.B.Record.HandedAt, s.B.Record.StartedAt, s.B.Record.OpenedAt} {
		if at != "" {
			return at
		}
	}
	return ""
}

// RefusedAttempt counts a refused green or done step on the task (attempts), keeps it on disk with this working copy's
// test-time records (KeepTestRecords), and, once the task has been refused StrugglingTries times, says so in one more
// sentence. It returns the refusal to give. A refusal that is not an attempt (NotAnAttempt), or an error that is not a
// refusal, only keeps the test-time records. 0.38.1: build.py refused_attempt.
func (s *Suite) RefusedAttempt(task *core.Task, err error) error {
	r, ok := refusal.As(err)
	if !ok || slices.Contains(NotAnAttempt, r.Code) {
		s.KeepTestRecords(task)
		return err
	}
	at := s.B.Stamp()
	a := task.Attempts
	if a == nil {
		a = &core.Attempts{FirstAt: at}
	}
	a.GreenFailed++
	if a.FirstAt == "" {
		a.FirstAt = at
	}
	a.LastAt = at
	since := s.taskOpenSince()
	if since == "" {
		since = a.FirstAt
	}
	a.Seconds, _ = SecondsBetween(since, at)
	task.Attempts = a
	s.KeepTestRecords(task)
	tries := a.GreenFailed
	if tries < StrugglingTries {
		return err
	}
	if tries == StrugglingTries {
		more := map[string]any{"task": task.ID, "tries": tries}
		if s.B.Kind == core.LaneBuild {
			more["lane"] = s.B.LaneName
		}
		s.B.Gate("build.task", "pass", "struggling", false, more)
	}
	words := fmt.Sprintf(" %s has now been refused %d times, over %s. If the plan asks for something that does not fit, it can be sent back "+
		`for a new plan (mach intent replan %s --reason "<why>"), or a person can look at it; otherwise fix what the output shows and run `+
		"this step again.", task.ID, tries, DurationWords(a.Seconds), s.B.ID)
	first, tail, cut := strings.Cut(r.Message, "\n")
	message := first + words
	if cut {
		message += "\n" + tail
	}
	return &refusal.Refusal{Code: r.Code, Message: message, Next: r.Next}
}

// KeepTestRecords writes, on a refused step, what the step learned about test time (whole_suite, test_time, focused and
// the single-file calibration) and the task's attempts to the record as it is on disk, and nothing else the refused
// step changed. It never stands in the way of the refusal. 0.38.1: build.py keep_test_records.
func (s *Suite) KeepTestRecords(task *core.Task) {
	b := s.B
	disk, err := core.ReadRecord(b.Path)
	if err != nil || len(disk.Tasks) == 0 {
		return
	}
	mine := b.Record
	if mine.WholeSuite != nil {
		disk.WholeSuite = mine.WholeSuite
	}
	if mine.TestTime != nil {
		disk.TestTime = mine.TestTime
	}
	if mine.Focused != nil {
		disk.Focused = mine.Focused
	}
	if mine.TestFileCmd != nil {
		disk.TestFileCmd = mine.TestFileCmd
	}
	if mine.TestOne != nil {
		disk.TestOne = mine.TestOne
	}
	if mine.TestFileCheck != nil {
		disk.TestFileCheck = mine.TestFileCheck
	}
	if task != nil && task.Attempts != nil {
		if t := disk.Task(task.ID); t != nil {
			t.Attempts = task.Attempts
		}
	}
	if b.Kind == core.LaneBuild {
		b.Record = disk
		_ = b.Save()
		return
	}
	disk.UpdatedAt = b.Stamp()
	_ = store.Write(b.Path, disk)
}

// StrugglingTasks are the tasks refused at least StrugglingTries times. 0.38.1: build.py struggling_tasks.
func StrugglingTasks(rec *core.Record) []string {
	out := []string{}
	for _, t := range rec.Tasks {
		if t.Attempts != nil && t.Attempts.GreenFailed >= StrugglingTries {
			out = append(out, t.ID)
		}
	}
	return out
}
