package belt_test

import (
	"strings"
	"testing"
	"time"

	"mach/internal/factory/belt"
	"mach/internal/factory/decide/timing"
	"mach/internal/testkit"
)

// Written from 0.38.1 tests/test_picked_up_again.py TimeShownTest (status and next show where a building ticket's time
// went; a ticket not building shows no test lines) and BeltTest (what the belt workflow reads from `interrupted` as it
// starts a builder that ended with no answer again, then stops for a person).

// timed is the belt's needs with the timing part joined, as internal/joined is to join it (0.38.1 run.py time_lines and
// timing.waiting).
func timed() belt.Needs {
	n := needs()
	n.TimeLines = func(dir string) ([]string, error) { return timing.Of(dir).Lines, nil }
	n.Waiting = func(dir string) (float64, string, bool) {
		w := timing.Waiting(dir)
		if w.Waiting == nil {
			return 0, "", false
		}
		return *w.Waiting, timing.Span(w.Waiting), true
	}
	return n
}

// buildingTimed writes TimeShownTest.building's records into the ticket's folder.
func buildingTimed(p *testkit.Project) {
	p.Write(".factory/worktrees/"+ticketID+"/build.json", `{"loop": 0, "whole_suite": {"last_seconds": 231.4, "runs": 4, "seconds_total": 902.1, "limit_seconds": 700},
		"test_time": {"focused_runs": 31, "focused_seconds": 412.0},
		"estimate": {"says": "About 6 whole-suite runs of 4 min each, 35 min on tests in all, against 2 h 41 min the old way."},
		"tasks": [{"id": "T12", "status": "done", "attempts": {"green_failed": 4, "seconds": 3060.0}},
			{"id": "T21", "status": "pending", "attempts": {"green_failed": 3, "seconds": 8100.0}},
			{"id": "T22", "status": "pending", "attempts": {"green_failed": 1, "seconds": 60.0}}]}`)
	p.Write(".factory/worktrees/"+ticketID+"/lifecycle.jsonl", `{"at": "2026-12-01T08:00:00Z", "type": "station.entered"}
{"at": "2026-12-01T08:05:00Z", "type": "build.task_completed"}
{"at": "2026-12-01T14:05:00Z", "type": "build.task_completed"}
{"at": "2026-12-01T14:09:00Z", "type": "build.task_completed"}
{"at": "2026-12-01T20:59:00Z", "type": "gate.evaluated"}
`)
}

func statusRow(t *testing.T, p *testkit.Project) map[string]any {
	t.Helper()
	got := answer(p.Mach("status"))
	rows, _ := got["tickets"].([]any)
	for _, r := range rows {
		if row, ok := r.(map[string]any); ok && s(row, "ticket_id") == ticketID {
			return row
		}
	}
	t.Fatalf("no row for %s: %v", ticketID, got)
	return nil
}

func TestStatusAndNextShowWhereABuildingTicketsTimeWent(t *testing.T) {
	t.Parallel()
	p := on(t, testkit.Fixture(t, "building"), timed())
	buildingTimed(p)
	if lines, _ := statusRow(t, p)["time"].([]any); len(lines) != 4 {
		t.Errorf("status time lines: %v", lines)
	}
	step := answer(p.Mach("next", ticketID))
	digest, _ := step["digest"].(map[string]any)
	said := s(digest, "time_and_cost")
	if !strings.HasPrefix(said, "12 h 59 min recorded; cost not recorded") || !strings.Contains(said, "12 h 50 min of the time was waiting") {
		t.Errorf("time_and_cost %q", said)
	}
}

func TestATicketNotBuildingShowsNoTestLines(t *testing.T) {
	t.Parallel()
	p := on(t, testkit.Fixture(t, "verified"), timed())
	buildingTimed(p) // the same records: the stage alone decides
	if lines, ok := statusRow(t, p)["time"]; ok && len(lines.([]any)) != 0 {
		t.Errorf("a verified ticket shows test lines: %v", lines)
	}
	digest, _ := answer(p.Mach("next", ticketID))["digest"].(map[string]any)
	if lines, ok := digest["time"]; ok && len(lines.([]any)) != 0 {
		t.Errorf("a verified ticket's digest shows test lines: %v", lines)
	}
}

// The belt workflow relays `interrupted <ticket> --step build --why no-answer --by belt` when a builder ends with no
// answer, starts it again when the answer says retry (after `interrupted <ticket> --wait` says ready), and stops the
// ticket for a person when it says stopped: never more than three starts again. The workflow's own JavaScript is step
// 5's; this is the contract it reads.
func TestTheBeltStartsABuilderThatEndedWithNoAnswerAgainThenStopsForAPerson(t *testing.T) {
	t.Parallel()
	p := fixture(t, "building")
	base := p.Now
	shift := time.Duration(0)
	p.Now = func() time.Time { return base().Add(shift) }
	for try := 1; try <= 3; try++ {
		got := answer(p.Mach("interrupted", ticketID, "--step", "build", "--why", "no-answer", "--by", "belt"))
		if got["retry"] != true || got["stopped"] == true || strings.TrimSpace(s(got, "said")) == "" || got["try"] != float64(try) || got["of"] != float64(3) {
			t.Fatalf("start %d: %v", try, got)
		}
		wait := time.Duration(got["wait_seconds"].(float64)) * time.Second
		shift += wait // the wait has passed: nothing sleeps
		if waited := answer(p.Mach("interrupted", ticketID, "--wait")); waited["ready"] != true {
			t.Fatalf("wait %d: %v", try, waited)
		}
		if step := answer(p.Mach("next", ticketID)); s(step, "action") != "build" {
			t.Fatalf("after start %d the same step starts again: %v", try, step)
		}
	}
	last := answer(p.Mach("interrupted", ticketID, "--step", "build", "--why", "no-answer", "--by", "belt"))
	if last["retry"] == true || last["stopped"] != true || !strings.Contains(s(last, "said"), "waits for a person") {
		t.Fatalf("after three starts again: %v", last)
	}
	step := answer(p.Mach("next", ticketID))
	if s(step, "action") != "stop" || s(step, "needs") != "interrupted" || !strings.Contains(s(step, "reason"), "waits for a person") {
		t.Fatalf("next after the stop: %v", step)
	}
}
