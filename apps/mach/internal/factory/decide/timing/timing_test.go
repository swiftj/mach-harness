package timing

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func write(t *testing.T, dir, name, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// 0.50.0 test_slow_tests TimeLinesTest: the few files that take most of a whole run, in the request's form.
func TestTheFewFilesThatTakeMostOfAWholeRun(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "build.json", `{"whole_suite": {"runs": 2, "seconds_total": 100, "slowest": {"seconds": 61, "runner": "vitest", "files": [
		{"file": "scripts/working-copy.test.ts", "seconds": 14}, {"file": "scripts/lint.test.ts", "seconds": 12},
		{"file": "scripts/format.test.ts", "seconds": 8}, {"file": "src/a.test.ts", "seconds": 1}]}}}`)
	lines := Of(dir).Lines
	want := "Slowest test files in the last whole run: `scripts/working-copy.test.ts`: 14 s of 61 s; `scripts/lint.test.ts`: 12 s of 61 s; `scripts/format.test.ts`: 8 s of 61 s."
	if !slices.Contains(lines, want) || !slices.Contains(lines, "Time on tests so far: 2 whole-suite runs, 1 min 40 s.") {
		t.Errorf("%q", lines)
	}
}

func TestWaitingStrugglingHeavyAndLanes(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "build.json", `{"tasks": [{"id": "T02", "attempts": {"green_failed": 4, "seconds": 400}}], "estimate": {"says": "About an hour."},
		"whole_suite": {"heavy": {"left_out_runs": 3, "ran_at_checkpoints": 1, "last_seconds": 2.5, "last_run_seconds": 40}},
		"lanes": {"state": "open", "waiting": {"why": "Two lanes wait for a builder's place."}}}`)
	write(t, dir, "lifecycle.jsonl", `{"at": "2026-12-04T09:00:00Z"}
{"at": "2026-12-04T09:05:00Z"}
not json
{"at": "2026-12-04T10:05:00Z"}
`)
	f := Of(dir)
	for _, want := range []string{"Two lanes wait for a builder's place.", "About an hour.",
		"Struggling: T02, 4 refused tries over 6 min 40 s. The plan can be sent back to be planned again (replan), or a person can look at it.",
		"Elapsed 1 h 5 min, of which 1 h was waiting: 1 gap of more than 10 minutes with nothing recorded.",
		"Heavy tests (build.heavy_tests): 3 checkpoint runs left them out; 1 checkpoint run ran some of them because a task changed what they guard; where they ran, they took 2.5 s of a 40 s whole run."} {
		if !slices.Contains(f.Lines, want) {
			t.Errorf("missing %q in %q", want, f.Lines)
		}
	}
	if *f.WaitingSeconds != 3600 || *f.ElapsedSeconds != 3900 {
		t.Errorf("%v %v", *f.WaitingSeconds, *f.ElapsedSeconds)
	}
}

func TestSpan(t *testing.T) {
	for seconds, want := range map[float64]string{45: "45 s", 412: "6 min 52 s", 720: "12 min", 8100: "2 h 15 min", 97200: "1 d 3 h", 86400: "1 d"} {
		if got := SpanOf(seconds); got != want {
			t.Errorf("%v: %s", seconds, got)
		}
	}
	if Span(nil) != "not recorded" || Seconds(2.5) != "2.5 s" || Seconds(14.2) != "14 s" || Seconds(3) != "3 s" {
		t.Error("seconds")
	}
}
