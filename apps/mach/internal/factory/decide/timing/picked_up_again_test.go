package timing

import (
	"slices"
	"strings"
	"testing"
)

// buildingTimed is 0.38.1 tests/test_picked_up_again.py TimeShownTest.building: a building ticket's time on tests, its
// estimate, two struggling tasks, and a log with two gaps of six hours or more.
func buildingTimed(t *testing.T, dir string) {
	t.Helper()
	write(t, dir, "build.json", `{"loop": 0, "whole_suite": {"last_seconds": 231.4, "runs": 4, "seconds_total": 902.1, "limit_seconds": 700},
		"test_time": {"focused_runs": 31, "focused_seconds": 412.0},
		"estimate": {"says": "About 6 whole-suite runs of 4 min each, 35 min on tests in all, against 2 h 41 min the old way."},
		"tasks": [{"id": "T12", "status": "done", "attempts": {"green_failed": 4, "seconds": 3060.0}},
			{"id": "T21", "status": "pending", "attempts": {"green_failed": 3, "seconds": 8100.0}},
			{"id": "T22", "status": "pending", "attempts": {"green_failed": 1, "seconds": 60.0}}]}`)
	write(t, dir, "lifecycle.jsonl", `{"at": "2026-12-01T08:00:00Z", "type": "station.entered"}
{"at": "2026-12-01T08:05:00Z", "type": "build.task_completed"}
{"at": "2026-12-01T14:05:00Z", "type": "build.task_completed"}
{"at": "2026-12-01T14:09:00Z", "type": "build.task_completed"}
{"at": "2026-12-01T20:59:00Z", "type": "gate.evaluated"}
`)
}

// From 0.38.1 TimeShownTest.test_the_facts.
func TestTheFactsOfWhereABuildingTicketsTimeWent(t *testing.T) {
	dir := t.TempDir()
	buildingTimed(t, dir)
	f := Of(dir)
	var names []string
	for _, s := range f.Struggling {
		names = append(names, s.Task)
	}
	if !slices.Equal(names, []string{"T12", "T21"}) {
		t.Errorf("struggling %v", names)
	}
	if f.ElapsedSeconds == nil || *f.ElapsedSeconds != 12*3600+59*60 || f.WaitingSeconds == nil || *f.WaitingSeconds != 6*3600+6*3600+50*60 {
		t.Errorf("elapsed %v waiting %v", f.ElapsedSeconds, f.WaitingSeconds)
	}
	// The facts each line carries, in order; the wording is free.
	want := [][]string{
		{"4 whole-suite runs", "15 min", "31 focused runs", "6 min 52 s"},
		{"About 6 whole-suite runs of 4 min each, 35 min on tests in all, against 2 h 41 min the old way."},
		{"T12, 4 refused tries over 51 min", "T21, 3 refused tries over 2 h 15 min", "replan"},
		{"12 h 59 min", "12 h 50 min", "2 gaps"},
	}
	if len(f.Lines) != len(want) {
		t.Fatalf("lines %q", f.Lines)
	}
	for i, facts := range want {
		for _, fact := range facts {
			if !strings.Contains(f.Lines[i], fact) {
				t.Errorf("line %d %q lacks %q", i, f.Lines[i], fact)
			}
		}
	}
}
