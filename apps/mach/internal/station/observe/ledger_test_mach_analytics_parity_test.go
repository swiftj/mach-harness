package observe

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"math"
	"os"
	"path/filepath"
	"testing"
)

// Written from 0.38.1 tests/test_mach_analytics_parity.py. The observe station's scorecard and the Factory Floor's
// observer (apps/observer, catalog metrics Q3, Q2, R5, R6, G1, G2) keep numerical parity over the same
// .factory/archive/runs.jsonl. Both sides are held to the files below: the generator's ground truth
// (tests/fixtures/analytics/medium/expected.json) and observe's golden values the observer is checked against
// (apps/observer/internal/metrics/testdata/parity/observe-golden.json).

const (
	analytics = "../../../../../tests/fixtures/analytics"
	parity    = "../../../../observer/internal/metrics/testdata/parity"
)

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// scorecardOf is observe's scorecard over a runs.jsonl's text: every record (depth 0) or the depth most recent.
func scorecardOf(t *testing.T, text []byte, depth int) (Scorecard, int, int) {
	t.Helper()
	project := t.TempDir()
	path := runsPath(project)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, text, 0o644); err != nil {
		t.Fatal(err)
	}
	runs, skipped := readRuns(project)
	if depth == 0 {
		depth = max(len(runs), 1)
	}
	selected := recent(runs, depth)
	return scorecard(selected), len(selected), skipped
}

var scorecardKeys = []string{"average_rounds", "first_pass_rate", "escalation_rate", "abandonment_rate", "tests_failing_first_share",
	"deviations_per_ticket"}

// sameAtObservesPrecision: a value given to three places equals the unrounded ratio rounded to three places, either
// way a tie at the fourth place is rounded (0.38.1 rounded half to even; Go rounds half away from zero, which
// CONVENTIONS.md leaves free).
func sameAtObservesPrecision(got float64, ratio float64) bool {
	p := ratio * 1000
	return got == math.Round(p)/1000 || got == math.RoundToEven(p)/1000
}

func TestTheScorecardOverTheMediumFixtureIsTheGeneratorsGroundTruth(t *testing.T) {
	t.Parallel()
	var expected struct {
		Card map[string]map[string]jsontext.Value `json:"observe_scorecard"`
	}
	if err := json.Unmarshal(readFile(t, analytics+"/medium/expected.json"), &expected); err != nil {
		t.Fatal(err)
	}
	runs := readFile(t, analytics+"/medium/runs.jsonl")
	for _, window := range []struct {
		name  string
		depth int
	}{{"all_finished", 0}, {"observe_default_depth_20", HistoryDepth}} {
		card, analysed, skipped := scorecardOf(t, runs, window.depth)
		truth := expected.Card[window.name]
		var tickets int
		_ = json.Unmarshal(truth["tickets"], &tickets)
		if skipped != 0 || analysed != tickets {
			t.Errorf("%s: %d analysed, %d skipped; want %d", window.name, analysed, skipped, tickets)
		}
		for _, key := range scorecardKeys {
			var want struct {
				Value *float64 `json:"value"`
			}
			_ = json.Unmarshal(truth[key], &want)
			got := card[key].Value
			if (got == nil) != (want.Value == nil) || got != nil && !sameAtObservesPrecision(*got, *want.Value) {
				t.Errorf("%s %s: %v, want %v", window.name, key, got, want.Value)
			}
		}
	}
}

func TestTheGoldenValuesTheObserverIsCheckedAgainstAreWhatObserveComputes(t *testing.T) {
	t.Parallel()
	type golden struct {
		TicketsAnalyzed int       `json:"tickets_analyzed"`
		Skipped         int       `json:"skipped_malformed_lines"`
		Scorecard       Scorecard `json:"scorecard"`
	}
	var goldens map[string]golden
	if err := json.Unmarshal(readFile(t, parity+"/observe-golden.json"), &goldens); err != nil {
		t.Fatal(err)
	}
	for name, source := range map[string]string{"medium": analytics + "/medium/runs.jsonl", "edge": analytics + "/edge-runs.jsonl",
		"ties": analytics + "/ties-runs.jsonl"} {
		text := readFile(t, source)
		if string(readFile(t, parity+"/"+name+"-runs.jsonl")) != string(text) {
			t.Errorf("%s: the observer's copy of the runs is not the fixture", name)
		}
		card, analysed, skipped := scorecardOf(t, text, 0)
		want := goldens[name]
		if analysed != want.TicketsAnalyzed || skipped != want.Skipped {
			t.Errorf("%s: %d analysed, %d skipped; want %d, %d", name, analysed, skipped, want.TicketsAnalyzed, want.Skipped)
		}
		for _, key := range scorecardKeys {
			got, w := card[key], want.Scorecard[key]
			if (got.Value == nil) != (w.Value == nil) || got.Value != nil && *got.Value != *w.Value && !(name == "ties" && halfUp(*got.Value, *w.Value)) {
				t.Errorf("%s %s: value %v, want %v", name, key, deref(got.Value), deref(w.Value))
			}
			if got.Basis != w.Basis || deref(got.Target) != deref(w.Target) || (got.Met == nil) != (w.Met == nil) ||
				got.Met != nil && *got.Met != *w.Met {
				t.Errorf("%s %s: %+v, want %+v", name, key, got, w)
			}
		}
	}
}

// halfUp: the ties fixture holds ratios exactly half way at the fourth place. 0.38.1 rounded them half to even (1.0625
// to 1.062); Go rounds half away from zero (1.063). CONVENTIONS.md leaves Python's rounding free; the observer returns
// the unrounded ratio, so its parity is unchanged.
func halfUp(got, golden float64) bool { return math.Abs(got-golden-0.001) < 1e-9 }

func deref[T any](p *T) any {
	if p == nil {
		return nil
	}
	return *p
}
