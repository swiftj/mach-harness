package build

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"mach/station/internal/pyjson"
)

func loads(t *testing.T, text string) any {
	t.Helper()
	value, err := pyjson.Loads([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	return value
}

func TestLaneSettingsArePythons(t *testing.T) {
	configs := []string{`{}`, `{"build": {"max_lanes": 1}}`, `{"build": {"max_lanes": 5}}`, `{"build": {"max_lanes": 0}}`, `{"build": {"max_lanes": -2}}`,
		`{"build": {"max_lanes": 2.0}}`, `{"build": {"max_lanes": true}}`, `{"build": {"max_lanes": "4"}}`, `{"build": []}`, `{"build": null}`,
		`{"factory": {"max_builders": 7}}`, `{"factory": {"max_builders": 0, "max_parallel": 2}}`, `{"factory": {"max_parallel": 1}, "build": {"max_lanes": 1}}`,
		`{"factory": {"max_parallel": 6, "claim_minutes": 30}, "build": {"max_lanes": 4}}`, `{"factory": {"claim_minutes": 0}}`,
		`{"factory": {"claim_minutes": 1.5}}`, `{"factory": "x"}`, `{"factory": {"max_builders": false, "max_parallel": 12345678901}}`}
	var want [][3]int
	python(t, `print(json.dumps([[build.max_lanes(c), build.max_builders(c), build.claim_limit(c)] for c in data]))`, rawList(t, configs), &want)
	for i, text := range configs {
		config := pyjson.Dict(loads(t, text))
		got := [3]int{MaxLanes(config), MaxBuilders(config), ClaimLimit(config)}
		if got != want[i] {
			t.Errorf("%s: %v, Python %v", text, got, want[i])
		}
	}
}

func rawList(t *testing.T, texts []string) []json.RawMessage {
	out := make([]json.RawMessage, len(texts))
	for i, text := range texts {
		out[i] = json.RawMessage(text)
	}
	return out
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// Prepared ticket folders: lanes fresh and stale, done and open, odd moments and files; other tickets with claims and
// lanes. lanes_at_work, live_lanes and others_using against build.py on the same folders (with the real clock: every
// moment is minutes away from any limit).
func TestLanesAtWorkAndOthersUsingArePythons(t *testing.T) {
	project, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	at := func(minutes int) string {
		return now.Add(time.Duration(minutes)*time.Minute).Format("2006-01-02T15:04:05") + "+00:00"
	}
	base := filepath.Join(project, ".factory", "worktrees")
	cell := func(name, stage string) string {
		root := filepath.Join(base, name)
		write(t, filepath.Join(root, "cell.json"), `{"ticket_id": "`+name+`", "stage": "`+stage+`"}`)
		return root
	}
	lane := func(root, name, text string) { write(t, filepath.Join(root, "lanes", name, "lane.json"), text) }
	mine := cell("T-1", "building")
	lane(mine, "L1", `{"status": "open", "holder": "h", "handed_at": "`+at(-200)+`", "last_step_at": "`+at(-10)+`"}`)
	lane(mine, "L2", `{"status": "open", "handed_at": "`+at(-20)+`"}`)
	lane(mine, "L3", `{"status": "done", "last_step_at": "`+at(-1)+`"}`)
	lane(mine, "L4", `{"status": "open", "last_step_at": "`+at(-100)+`"}`)
	lane(mine, "L5", `{"status": "open", "last_step_at": "`+at(30)+`"}`)
	lane(mine, "L6", `{"status": "open", "last_step_at": "`+now.Add(-time.Minute).Format("2006-01-02T15:04:05Z")+`"}`)
	lane(mine, "L7", `{"status": "open", "last_step_at": "`+now.Add(-time.Minute).Format("2006-01-02T15:04:05")+`"}`)
	lane(mine, "L8", `{"status": "open", "last_step_at": "yesterday"}`)
	lane(mine, "L9", `[1]`)
	lane(mine, "L10", `not json`)
	lane(mine, "L1-x", `{"status": "open", "last_step_at": "`+at(-2)+`", "handed_at": 5}`)
	lane(mine, "x1", `{"status": "open", "last_step_at": "`+at(-2)+`"}`)
	write(t, filepath.Join(mine, "lanes", "Lfile"), "")
	other := cell("T-2", "building")
	write(t, filepath.Join(other, "claim.json"), `{"stage": "building", "renewed_at": "`+at(-5)+`"}`)
	busy := cell("T-3", "building")
	lane(busy, "L1", `{"status": "open", "last_step_at": "`+at(-3)+`"}`)
	lane(busy, "L2", `{"status": "open", "last_step_at": "`+at(-4)+`"}`)
	stale := cell("T-4", "building")
	write(t, filepath.Join(stale, "claim.json"), `{"stage": "building", "at": "`+at(-300)+`", "renewed_at": ""}`)
	verifying := cell("T-5", "verifying")
	write(t, filepath.Join(verifying, "claim.json"), `{"stage": "building", "at": "`+at(-1)+`"}`)
	claimed := cell("T-6", "building")
	write(t, filepath.Join(claimed, "claim.json"), `{"stage": "review", "at": "`+at(-1)+`"}`)
	odd := cell("T-7", "building")
	write(t, filepath.Join(odd, "claim.json"), `{"stage": "building", "renewed_at": "`+at(-200)+`", "at": "`+at(-1)+`"}`)
	write(t, filepath.Join(base, "T-8", "cell.json"), `[]`)
	if err := os.Symlink(other, filepath.Join(base, "T-9")); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(base, ".builders.lock"), "")

	var want []json.RawMessage
	names := []string{"T-1", "T-2", "T-3", "T-4"}
	python(t, `from pathlib import Path
roots = [Path(data["base"]) / name for name in data["names"]]
cell = build.Cell(Path(data["project"]), "T-1")
print(json.dumps([build.lanes_at_work(root, 90) for root in roots] + [build.live_lanes(root, 15) for root in roots]
                 + [list(build.others_using(cell, m)) for m in (90, 15, 400)]))`,
		map[string]any{"base": base, "project": project, "names": names}, &want)
	var got []any
	for _, name := range names {
		got = append(got, mapsToAny(LanesAtWork(filepath.Join(base, name), 90)))
	}
	for _, name := range names {
		got = append(got, toAnyList(LiveLanes(filepath.Join(base, name), 15)))
	}
	c, err := NewCell(project, "T-1")
	if err != nil {
		t.Fatal(err)
	}
	for _, minutes := range []int{90, 15, 400} {
		used, others := OthersUsing(c, minutes)
		got = append(got, []any{used, mapsToAny(others)})
	}
	if len(got) != len(want) {
		t.Fatalf("%d answers, Python %d", len(got), len(want))
	}
	for i := range got {
		if a, b := pyjson.Dumps(got[i]), pyjson.Dumps(loads(t, string(want[i]))); a != b {
			t.Errorf("%d:\n%s\nPython:\n%s", i, a, b)
		}
	}
}

func TestWaitingAndFewerWordsArePythons(t *testing.T) {
	type input struct {
		Lanes, Own, Others []string
		Used, Cap, Setting int
	}
	var cases []input
	laneSets := [][]string{{"L2"}, {"L2", "L3"}, {"L2", "L3", "L4"}}
	ownSets := [][]string{{}, {"L1"}, {"L1", "L5"}, {"L1", "L5", "L6"}}
	otherSets := [][]string{{}, {"T-2"}, {"T-2", "T-3"}}
	for _, lanes := range laneSets {
		for _, own := range ownSets {
			for _, others := range otherSets {
				for _, used := range []int{0, 2, 5} {
					for _, setting := range []int{1, 2, 3} {
						cases = append(cases, input{lanes, own, others, used, 5, setting})
					}
				}
			}
		}
	}
	var want []string
	python(t, `print(json.dumps([build.waiting_words(c["Lanes"], c["Own"], c["Used"], c["Others"], c["Cap"], c["Setting"]) for c in data]
    + [build.fewer_words(s, l, "the limits", o) for s in (1, 2) for l in (3, 4) for o in (True, False)]
    + [build._names(x) for x in ([], ["a"], ["a", "b"], ["a", "b", "c"])]))`, cases, &want)
	var got []string
	for _, c := range cases {
		got = append(got, WaitingWords(c.Lanes, c.Own, c.Used, c.Others, c.Cap, c.Setting))
	}
	for _, s := range []int{1, 2} {
		for _, l := range []int{3, 4} {
			for _, o := range []bool{true, false} {
				got = append(got, FewerWords(s, l, "the limits", o))
			}
		}
	}
	for _, x := range [][]string{{}, {"a"}, {"a", "b"}, {"a", "b", "c"}} {
		got = append(got, names(x))
	}
	if len(got) != len(want) {
		t.Fatalf("%d answers, Python %d", len(got), len(want))
	}
	for i := range got {
		if got[i] != want[i] {
			t.Errorf("%d: %q\nPython %q", i, got[i], want[i])
		}
	}
}

func TestMergeLaneStateIsPythons(t *testing.T) {
	cases := [][2]string{
		{`{"a": 1}`, `{}`},
		{`{"made_at": "x", "tasks": []}`, `{"made_at": "y", "status": "open"}`},
		{`{"made_at": "x", "holder": "me", "branch": "b", "z": 1, "tasks": [{"id": "T01", "status": "pending"}, {"id": "T02", "status": "done", "commit": "c2"}],
		   "deviations": [{"b": 1, "a": 2}], "test_files": ["b.py", "a.py"], "setup_runs": {"x": 1, "y": 2}, "last_step_at": "2026-01-02", "started_at": "2026-01-02"}`,
			`{"made_at": "x", "holder": "you", "earlier_holders": [1], "tasks": [{"id": "T01", "status": "done", "commit": "c1"}, "junk", {"id": "T02", "status": "pending"}],
		   "deviations": [{"a": 2, "b": 1}, {"c": 3}], "test_files": ["a.py", "c.py"], "setup_runs": {"y": 9, "w": 0}, "last_step_at": "2026-01-03", "started_at": "2026-01-01"}`},
		{`{"tasks": [{"id": 1, "status": "x"}], "last_step_at": "", "started_at": null}`, `{"tasks": [{"id": 1.0, "status": "done"}], "setup_runs": [], "last_step_at": "2026"}`},
		{`{"setup_runs": {"a": 1}}`, `{"x": 1}`},
	}
	var want []json.RawMessage
	input := make([][2]json.RawMessage, len(cases))
	for i, c := range cases {
		input[i] = [2]json.RawMessage{json.RawMessage(c[0]), json.RawMessage(c[1])}
	}
	python(t, `print(json.dumps([build.merge_lane_state(a, b) for a, b in data]))`, input, &want)
	for i, c := range cases {
		got := MergeLaneState(pyjson.Dict(loads(t, c[0])), pyjson.Dict(loads(t, c[1])))
		if a, b := pyjson.Dumps(got), pyjson.Dumps(loads(t, string(want[i]))); a != b {
			t.Errorf("%d:\n%s\nPython:\n%s", i, a, b)
		}
	}
}

func TestAsideWordsArePythons(t *testing.T) {
	cases := []string{`{"why": "same-file", "other": "L1", "file": "a.py"}`, `{"why": "frozen-test", "other": "L2", "file": "t.py"}`,
		`{"why": "case-clash", "other": "L1", "file": "A.py"}`, `{"why": "file-folder", "other": "L3", "file": "x"}`,
		`{"why": "branch-moved", "file": "a", "commits": ["0123456789abcdef", "fedcba9876543210", "1", "2", "3", "4"]}`,
		`{"why": "did-not-apply", "commit": "0123456789abcdef"}`, `{"why": "did-not-apply"}`, `{"why": "unrecorded-commits", "commits": []}`,
		`{"why": "lane-history", "detail": "broken"}`, `{"why": "other", "detail": "said"}`, `{"why": "other"}`, `{}`, `{"detail": 5}`}
	var want []string
	python(t, `print(json.dumps([build.aside_words(b) for b in data]))`, rawList(t, cases), &want)
	for i, c := range cases {
		if got := AsideWords(pyjson.Dict(loads(t, c))); got != want[i] {
			t.Errorf("%s: %q, Python %q", c, got, want[i])
		}
	}
}

func TestReportPiecesArePythons(t *testing.T) {
	// lanes_passed_alone, lanes_timing (seconds_between bridged to build.py's own) and report_lanes on recorded lanes.
	record := `{"state": "joined", "setting": 3, "opened_at": "2026-12-01T10:00:00+00:00", "fork": "f", "plan": {"before": [], "after": ["T05"], "joined_because": null},
	  "batches": [{"granted": 2}, {"granted": 1}],
	  "lanes": [{"lane": "L1", "tasks": ["T01"], "files": ["a"], "status": "joined", "started_at": "2026-12-01T10:01:00+00:00", "finished_at": "2026-12-01T10:09:30+00:00",
	             "test_seconds": 2.5, "worktree_seconds": 0.3, "branch": "b1"},
	            {"lane": "L2", "tasks": ["T02"], "files": ["b"], "status": "handed-back", "handed_at": "2026-12-01T10:02:00+00:00", "finished_at": null,
	             "worktree_seconds": null, "handed_back": {"suite_then": "green"}}],
	  "join": {"landing_seconds": 1.2, "suite": {"seconds": 4.0}}}`
	state := `{"tasks": [{"id": "T01", "kind": "test", "lane": "L1", "lane_commit": "c", "ran_on": "c", "first_run": "fail"},
	  {"id": "T02", "kind": "impl", "lane": "L2", "handed_back": true}, {"id": "T05", "kind": "docs"}], "lanes": ` + record + `}`
	report := `{"tasks": [{"id": "T01"}, {"id": "T02"}, {"id": "T05"}]}`
	var want []json.RawMessage
	python(t, `from types import SimpleNamespace
rec = data["record"]
views = {"L1": SimpleNamespace(state={"final_suite": "green"}), "L2": SimpleNamespace(state={})}
cell = SimpleNamespace(state=data["state"])
report = data["report"]
build.report_lanes(cell, report)
empty = {"tasks": []}
build.report_lanes(SimpleNamespace(state={"lanes": {"state": "sequential", "lanes": [], "why": "w"}}), empty)
print(json.dumps([build.lanes_passed_alone(views, rec, ["L1", "L2"]), build.lanes_passed_alone(views, rec, ["L1", "L3"]),
                  build.lanes_timing(rec), report, empty, build.lanes_timing({"lanes": []})]))`,
		map[string]json.RawMessage{"record": json.RawMessage(record), "state": json.RawMessage(state), "report": json.RawMessage(report)}, &want)
	needSecondsBetween = func(earlier, later any) any {
		a, okA := Moment(earlier)
		b, okB := Moment(later)
		if !okA || !okB {
			return nil
		}
		return pyjson.Round(max(b.Sub(a).Seconds(), 0), 1)
	}
	defer func() { needSecondsBetween = nil }()
	rec := pyjson.Dict(loads(t, record))
	views := map[string]*Cell{"L1": {State: pyjson.M("final_suite", "green")}, "L2": {State: pyjson.NewMap()}}
	cell := &Cell{State: pyjson.Dict(loads(t, state))}
	rep := pyjson.Dict(loads(t, report))
	ReportLanes(cell, rep)
	empty := pyjson.M("tasks", []any{})
	ReportLanes(&Cell{State: pyjson.Dict(loads(t, `{"lanes": {"state": "sequential", "lanes": [], "why": "w"}}`))}, empty)
	got := []any{LanesPassedAlone(views, rec, []string{"L1", "L2"}), LanesPassedAlone(views, rec, []string{"L1", "L3"}), LanesTiming(rec), rep, empty,
		LanesTiming(pyjson.M("lanes", []any{}))}
	for i := range got {
		if a, b := pyjson.Dumps(got[i]), pyjson.Dumps(loads(t, string(want[i]))); a != b {
			t.Errorf("%d:\n%s\nPython:\n%s", i, a, b)
		}
	}
}

func TestLaneWholeSuiteIsPythons(t *testing.T) {
	states := []string{`{}`, `{"whole_suite": []}`, `{"whole_suite": {"last_seconds": 3.5, "runs": 4, "heavy": {"left_out_runs": 2}, "limit": 600}}`}
	var want []json.RawMessage
	python(t, `from types import SimpleNamespace
print(json.dumps([build.lane_whole_suite(SimpleNamespace(state=s)) for s in data]))`, rawList(t, states), &want)
	for i, text := range states {
		got := LaneWholeSuite(&Cell{State: pyjson.Dict(loads(t, text))})
		if a, b := pyjson.Dumps(got), pyjson.Dumps(loads(t, string(want[i]))); a != b {
			t.Errorf("%s: %s, Python %s", text, a, b)
		}
	}
}
