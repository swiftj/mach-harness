package core

import (
	"encoding/json/v2"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"mach/internal/station/build/plan"
	"mach/internal/store"
	"mach/internal/testkit"
)

// Every build.json, lane.json and build-report.json 0.38.1 wrote is read and written back with nothing lost or added.
func TestRecordsOf0381RoundTrip(t *testing.T) {
	t.Parallel()
	for _, name := range testkit.Fixtures() {
		t.Run(name, func(t *testing.T) {
			p := testkit.Fixture(t, name)
			paths, _ := filepath.Glob(p.Path(".factory", "worktrees", "*", "build.json"))
			lanes, _ := filepath.Glob(p.Path(".factory", "worktrees", "*", "lanes", "*", "lane.json"))
			for _, path := range append(paths, lanes...) {
				data, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				var r Record
				if err := store.Unmarshal(data, &r); err != nil {
					t.Fatalf("%s: %v", path, err)
				}
				out, err := store.Marshal(&r)
				if err != nil {
					t.Fatal(err)
				}
				var was, now any
				_ = json.Unmarshal(data, &was)
				_ = json.Unmarshal(out, &now)
				if d := diff("", was, now); d != "" {
					t.Errorf("%s changed on a read and write: %s", filepath.Base(path), d)
				}
			}
		})
	}
}

func TestParsePlan(t *testing.T) {
	t.Parallel()
	text := "# Plan\n\n## Tasks\n\n- [ ] T01 [test] Table test — `tests/test_a.py` (FR-01, INV-02)\n" +
		"- [x] T02 [impl] Service `x@y` — `app/a.py` (FR-01)\n\n## File touch map\n\n| File | Why | Tasks |\n|---|---|---|\n" +
		"| `app/b.py` | x | T02 |\n"
	tasks, touch := plan.Parse(text)
	if len(tasks) != 2 || tasks[0].ID != "T01" || tasks[1].Status != "done" {
		t.Fatalf("tasks: %+v", tasks)
	}
	if !reflect.DeepEqual(tasks[1].Files, []string{"app/a.py", "app/b.py"}) || !reflect.DeepEqual(tasks[0].IDs, []string{"FR-01", "INV-02"}) {
		t.Fatalf("tasks: %+v", tasks)
	}
	if !reflect.DeepEqual(touch["app/b.py"], []string{"T02"}) {
		t.Fatalf("touch: %v", touch)
	}
	if got := plan.Tick(text, "T01"); got == text || plan.Tick(got, "T01") != got {
		t.Fatal("tick")
	}
}

func TestExcerptKeepsErrorsAndEnds(t *testing.T) {
	t.Parallel()
	var lines string
	for i := 0; i < 500; i++ {
		if i == 250 {
			lines += "AssertionError: boom\n"
			continue
		}
		lines += "ok line padding padding padding padding\n"
	}
	got := Excerpt(lines, ExcerptLimit)
	if len([]rune(got)) > ExcerptLimit || !contains(got, "AssertionError: boom") || !contains(got, "line(s) left out") {
		t.Fatalf("excerpt:\n%s", got)
	}
}

// diff names the first place two JSON values differ, "" when they are the same.
func diff(at string, a, b any) string {
	am, aok := a.(map[string]any)
	bm, bok := b.(map[string]any)
	if aok && bok {
		for k := range am {
			if _, ok := bm[k]; !ok {
				return at + "." + k + " was lost"
			}
		}
		for k := range bm {
			if _, ok := am[k]; !ok {
				return at + "." + k + " was added"
			}
			if d := diff(at+"."+k, am[k], bm[k]); d != "" {
				return d
			}
		}
		return ""
	}
	al, aok := a.([]any)
	bl, bok := b.([]any)
	if aok && bok && len(al) == len(bl) {
		for i := range al {
			if d := diff(at+"["+string(rune('0'+i%10))+"]", al[i], bl[i]); d != "" {
				return d
			}
		}
		return ""
	}
	if !reflect.DeepEqual(a, b) {
		return at + " differs"
	}
	return ""
}

func contains(s, sub string) bool {
	return len(s) >= len(sub) && (s == sub || len(sub) == 0 || indexOf(s, sub) >= 0)
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}

// The station's own fields of build.json, in every shape 0.38.1 writes them, are read and written back as they were,
// and a record without them is written without them.
func TestStationFieldsRoundTrip(t *testing.T) {
	t.Parallel()
	records := []string{
		`{"loop":1,"hardening":false,"test_cmd":null,"lint_cmd":null,"tasks":[],"test_files":[],"deviations":[]}`,
		`{"loop":1,"hardening":true,"test_cmd":"t","lint_cmd":"l","tasks":[],"test_files":[],"deviations":[],` +
			`"baseline_run":{"command":"t","exit_code":1,"passed":false,"seconds":0.5,"scope":"whole suite","note":"Hardening ticket: x","failing_at_start":"FAIL"},` +
			`"estimate":{"at":"a","tasks":2,"whole_suite_seconds":1.5,"expected_whole_runs":2,"expected_test_seconds":3,"old_way_seconds":3,"says":"s","later":1},` +
			`"setup_runs":{"/w":{"command":"c","fingerprint":"f","files":[],"checkout":null,"at":"a","seconds":2,"by":"mach install for T01"}},` +
			`"lint_at_start":{"command":"l","status":"unverified","note":"n","at":"a"},` +
			`"suspected_flaky":[{"step":"green","task":null,"loop":1,"at":"a","command":"c","ran_on":null,"tests":[{"name":"n"}],` +
			`"first_run":{"passed":false,"exit_code":1,"seconds":1,"output_tail":"o"},"second_run":{"passed":true,"exit_code":0,"seconds":1}}]}`,
		`{"loop":0,"hardening":true,"test_cmd":null,"lint_cmd":null,"tasks":[],"test_files":[],"deviations":[],` +
			`"baseline_run":{"skipped":"Hardening ticket with no test command yet."},"setup_runs":{},"suspected_flaky":[]}`,
	}
	for _, data := range records {
		var r Record
		if err := store.Unmarshal([]byte(data), &r); err != nil {
			t.Fatalf("%s: %v", data, err)
		}
		out, err := store.Marshal(&r)
		if err != nil {
			t.Fatal(err)
		}
		var was, now any
		_ = json.Unmarshal([]byte(data), &was)
		_ = json.Unmarshal(out, &now)
		if d := diff("", was, now); d != "" {
			t.Errorf("%s changed on a read and write: %s\n%s", data, d, out)
		}
	}
}

// A lane's record merged with disk's keeps both sides' setup runs; this command's own run of a working copy wins.
func TestMergeLaneKeepsBothSetupRuns(t *testing.T) {
	t.Parallel()
	mine := &Record{MadeAt: "m", SetupRuns: map[string]SetupRun{"/a": {Command: "mine"}}}
	disk := &Record{MadeAt: "m", SetupRuns: map[string]SetupRun{"/a": {Command: "disk"}, "/b": {Command: "disk"}}}
	merged := MergeLane(mine, disk)
	if len(merged.SetupRuns) != 2 || merged.SetupRuns["/a"].Command != "mine" || merged.SetupRuns["/b"].Command != "disk" {
		t.Fatalf("setup_runs: %+v", merged.SetupRuns)
	}
	if disk.SetupRuns["/a"].Command != "disk" || len(mine.SetupRuns) != 1 {
		t.Fatal("the merge changed the records it read")
	}
	if got := MergeLane(mine, &Record{MadeAt: "m"}); got.SetupRuns["/a"].Command != "mine" {
		t.Fatalf("disk without setup_runs: %+v", got.SetupRuns)
	}
}
