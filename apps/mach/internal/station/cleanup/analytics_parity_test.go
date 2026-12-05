package cleanup

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"

	"mach/internal/store"
	"mach/internal/testkit"
)

// Written from 0.38.1 tests/test_mach_analytics_parity.py RunRecordShapeTest: the analytics fixtures the observe
// station and the Factory Floor's observer are checked against (internal/station/observe/testdata/analytics/medium/runs.jsonl, made by
// the observer's generator) have the shape of the run record cleanup writes: the same fields, and the same fields in
// each nested record. Key order and spacing are free (CONVENTIONS.md).

func keysOf(t *testing.T, raw jsontext.Value) []string {
	t.Helper()
	var m map[string]jsontext.Value
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	return slices.Sorted(maps.Keys(m))
}

func TestTheAnalyticsFixturesHaveTheShapeOfCleanupsRunRecord(t *testing.T) {
	t.Parallel()
	p := testkit.New(t)
	root := ".factory/worktrees/SYN-001/"
	p.Record(root+"cell.json", map[string]any{"ticket_id": "SYN-001", "stage": "approved", "risk": "Medium", "app_type": "cli", "mode": "headless",
		"branch": "feature/SYN-001", "created_at": "2026-11-01T10:00:00+00:00",
		"merged":  map[string]any{"method": "local", "commit": "abc1234", "at": "2026-11-01T11:00:00+00:00"},
		"product": map[string]any{"slice_id": "SLICE-001", "revision": 1, "epic_id": "EPIC-001", "source": "github"}})
	p.Record(root+"build-report.json", map[string]any{"review_loop": 0, "tests_seen_failing_first": 1, "tests_passing_on_first_run": []any{},
		"deviations": []any{map[string]any{"type": "scope", "task": "T2", "detail": "x"}}})
	p.Record(root+"review/round-1/decision.json", map[string]any{"outcome": "APPROVED", "head": "abc1234", "human_approval": nil})
	p.Record(root+"review/round-1/votes/security.json", map[string]any{"reviewer": "security", "findings": []any{
		map[string]any{"severity": "blocker", "rule": "FR-01", "title": "t", "file": "f"}, map[string]any{"severity": "note", "title": "n", "file": "f"}}})
	if err := os.MkdirAll(p.Path(root+"evidence"), 0o755); err != nil {
		t.Fatal(err)
	}
	c, err := openCell(p.Dir, "SYN-001")
	if err != nil {
		t.Fatal(err)
	}
	main := "main"
	record := runRecord(c, &Plan{Outcome: "merged", DefaultBranch: &main}, "2026-11-01T12:00:00+00:00", ".factory/archive/SYN-001.tar.gz")
	data, err := store.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	var reference map[string]jsontext.Value
	if err := json.Unmarshal(data, &reference); err != nil {
		t.Fatal(err)
	}
	// The run adds what was raised to a person and whether the archive was kept once it has decided them (0.38.1:
	// cleanup.py run, after run_record); the generator writes the record as run_record gives it.
	delete(reference, "raised_to_person")
	delete(reference, "archive_kept")
	first := func(key string) jsontext.Value {
		var items []jsontext.Value
		if err := json.Unmarshal(reference[key], &items); err != nil || len(items) == 0 {
			t.Fatalf("the reference record has no %s: %s", key, reference[key])
		}
		return items[0]
	}
	nested := map[string][]string{"integration": keysOf(t, reference["integration"]), "product": keysOf(t, reference["product"]),
		"deviations": keysOf(t, first("deviations")), "blockers": keysOf(t, first("blockers")), "notes": keysOf(t, first("notes"))}

	text, err := os.ReadFile("../observe/testdata/analytics/medium/runs.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(text)), "\n")
	if len(lines) <= 40 {
		t.Fatalf("%d lines", len(lines))
	}
	seen := map[string]bool{}
	for _, line := range lines {
		var r map[string]jsontext.Value
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			t.Fatal(err)
		}
		id := string(r["ticket_id"])
		if got, want := keysOf(t, jsontext.Value(line)), slices.Sorted(maps.Keys(reference)); !slices.Equal(got, want) {
			t.Fatalf("%s: fields %v, cleanup writes %v", id, got, want)
		}
		for key, want := range nested {
			var items []jsontext.Value
			if json.Unmarshal(r[key], &items) != nil {
				if string(r[key]) != "null" {
					items = []jsontext.Value{r[key]}
				}
			}
			for _, item := range items {
				if got := keysOf(t, item); !slices.Equal(got, want) {
					t.Errorf("%s %s: %v, cleanup writes %v", id, key, got, want)
				}
				seen[key] = true
			}
		}
		var outcome string
		var rounds int
		var firstPass bool
		_ = json.Unmarshal(r["outcome"], &outcome)
		_ = json.Unmarshal(r["rounds"], &rounds)
		_ = json.Unmarshal(r["first_pass"], &firstPass)
		if outcome != "merged" && outcome != "abandoned" || firstPass != (outcome == "merged" && rounds == 1) {
			t.Errorf("%s: outcome %q, rounds %d, first pass %v", id, outcome, rounds, firstPass)
		}
	}
	if len(seen) != len(nested) {
		t.Errorf("every nested shape occurs in the fixture: %v", seen)
	}
}
