package report

import (
	"encoding/json/v2"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"mach/internal/testkit"
)

// Every build-report.json 0.38.1 wrote reads into Report and writes back with nothing lost or added, and the typed
// fields hold what was written (not only Rest).
func TestReportsOf0381RoundTrip(t *testing.T) {
	t.Parallel()
	seen := 0
	for _, name := range testkit.Fixtures() {
		t.Run(name, func(t *testing.T) {
			p := testkit.Fixture(t, name)
			root := p.Path(".factory", "worktrees", "LOCAL-001")
			data, err := os.ReadFile(filepath.Join(root, File))
			if os.IsNotExist(err) {
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			seen++
			r, found, err := Read(root)
			if err != nil || !found {
				t.Fatalf("read: %v %v", found, err)
			}
			if len(r.Rest) != 0 {
				t.Errorf("fields the type does not name: %v", keys(r.Rest))
			}
			if len(r.Timing.Rest) != 0 || len(r.Tests.Rest) != 0 || len(r.Lint.Rest) != 0 || len(r.ADRs.Rest) != 0 {
				t.Errorf("untyped fields: timing %v tests %v lint %v adrs %v", keys(r.Timing.Rest), keys(r.Tests.Rest), keys(r.Lint.Rest), keys(r.ADRs.Rest))
			}
			if r.Status == "" || r.Head == "" || len(r.Tasks) == 0 || len(r.Timing.Steps) == 0 || r.Tests.Command == "" {
				t.Errorf("typed fields not read: %+v", r)
			}
			if err := Write(root, r); err != nil {
				t.Fatal(err)
			}
			out, err := os.ReadFile(filepath.Join(root, File))
			if err != nil {
				t.Fatal(err)
			}
			var was, now any
			_ = json.Unmarshal(data, &was)
			_ = json.Unmarshal(out, &now)
			if d := diff("", was, now); d != "" {
				t.Errorf("changed on a read and write: %s", d)
			}
		})
	}
	if seen == 0 {
		t.Fatal("no fixture holds a build-report.json")
	}
}

// A report with every field a later step writes (lanes, installs, format, a reopening) keeps them all.
func TestReportKeepsEveryOptionalField(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	text := `{"ticket_id":"T-1","slice_id":null,"status":"REOPENED","finished_at":"2026-12-04T10:00:00+00:00","branch":null,"baseline":"a","head":"b",
"review_loop":1,"risk":null,"human_review_required":true,"tests":{"command":"x","exit_code":0,"passed":true,"seconds":1.5,"limit_seconds":300,"slowest":{"files":[]}},
"lint":{"command":"l","status":"pass","exit_code":0,"passed":true,"seconds":0.2},"tasks":[{"id":"T01","kind":"test","status":"done","commit":"c","note":null,
"first_run":"fail","loop":0,"lane":"L1","lane_commit":"d","ran_on":"e","set_aside":false,"handed_back":false}],"tests_seen_failing_first":1,
"new_tests_first_run":{"seen_failing":1,"already_passing":{"T03":["t"]},"tasks_checked_test_by_test":["T01"]},"tests_passing_on_first_run":[],
"tests_written_early":[],"impls_already_done":["T02"],"deviations":[{"task":null,"type":"lint-fix-task","detail":"d","loop":0,"at":"x","opened_task":"L-T01",
"lint_failed":true,"format_failed":false,"by":"build station"}],"files_changed":[],"diff":"","compared_with":"a","main_merges":{"enabled":false,"merges":[],"note":"n"},
"test_files":[],"styling_findings":[],"timing":{"started_at":null,"finished_at":"f","elapsed_seconds":null,"test_seconds_total":0,"test_runs":0,"whole_suite_runs":0,
"new_tests_only_runs":0,"baseline_test_seconds":null,"final_test_seconds":null,"final_run_reused_from":null,"new_tests_run_alone":{"trusted":false},"note":"n",
"steps":[],"lanes":{"wall_seconds":3},"whole_suite_seconds":null,"focused_runs":0,"focused_seconds":0,"struggling":[],"suite_mode":"checkpoints"},
"adrs":{"in_force":[{"id":"ADR-1","title":"t","digest":"d","origin":null}],"exceptions":[],"proposed":[],"accepted_on_branch":[]},
"secret_scan":{"enabled":true,"not_a_secret":[{"task":"T02","reason":"r","candidates":[{"file":"a","line":2}]}]},"test_file_command":"x {files}",
"format":{"command":"f","status":"fail","exit_code":0,"seconds":0.1,"would_change":["a.py"]},"lint_at_start":{"command":"l","status":"pass","exit_code":0,"seconds":0.1,"at":"x"},
"entry_points":"entry-points.md","command_changes":[{"kind":"test"}],"installs":[{"task":"T02","packages":[{"name":"zod","version":"3.23.8","dev":false}],
"manager":"npm","folder":".","command":"npm install","exit_code":0,"seconds":1,"changed":["package.json"],"at":"x","loop":0}],
"suspected_flaky":[],"lanes":{"state":"joined"},"commands_changed_after_finish":[{"at":"x"}],"reopened":{"at":"y"},"later_field":{"kept":true}}`
	if err := os.WriteFile(filepath.Join(dir, File), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	r, _, err := Read(dir)
	if err != nil {
		t.Fatal(err)
	}
	if r.Format == nil || r.LintAtStart == nil || len(r.Installs) != 1 || r.Installs[0].Packages[0].Name != "zod" || r.EntryPoints == "" {
		t.Fatalf("optional fields not typed: %+v", r)
	}
	if err := Write(dir, r); err != nil {
		t.Fatal(err)
	}
	out, _ := os.ReadFile(filepath.Join(dir, File))
	var was, now any
	_ = json.Unmarshal([]byte(text), &was)
	_ = json.Unmarshal(out, &now)
	if d := diff("", was, now); d != "" {
		t.Errorf("changed on a read and write: %s", d)
	}
}

func keys[V any](m map[string]V) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

// diff says where two JSON values differ, or "".
func diff(path string, a, b any) string {
	switch x := a.(type) {
	case map[string]any:
		y, ok := b.(map[string]any)
		if !ok {
			return fmt.Sprintf("%s: %v became %v", path, a, b)
		}
		for k, v := range x {
			w, ok := y[k]
			if !ok {
				return fmt.Sprintf("%s.%s: lost", path, k)
			}
			if d := diff(path+"."+k, v, w); d != "" {
				return d
			}
		}
		for k := range y {
			if _, ok := x[k]; !ok {
				return fmt.Sprintf("%s.%s: added", path, k)
			}
		}
		return ""
	case []any:
		y, ok := b.([]any)
		if !ok || len(x) != len(y) {
			return fmt.Sprintf("%s: %v became %v", path, a, b)
		}
		for i := range x {
			if d := diff(fmt.Sprintf("%s[%d]", path, i), x[i], y[i]); d != "" {
				return d
			}
		}
		return ""
	}
	if !reflect.DeepEqual(a, b) {
		return fmt.Sprintf("%s: %v became %v", path, a, b)
	}
	return ""
}
