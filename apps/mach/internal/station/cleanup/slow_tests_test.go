package cleanup

import (
	"testing"
)

// 0.38.1's tests/test_slow_tests.py CleanupRecordTest: the run record carries the last whole run's slowest files: the finish's
// run (build-report.json's tests.slowest), else build.json's whole_suite.slowest. The build side writing them is
// suite's TestAWholeRunKeepsItsSlowestFiles.
func TestTheRunRecordCarriesTheLastWholeRunsSlowestFiles(t *testing.T) {
	for _, c := range []struct {
		name          string
		build, report string
		first         string
		files         int
		seconds       float64
	}{
		{"from build.json when the finish reused a run", `{"whole_suite": {"runs": 3, "slowest": {"seconds": 9.5, "at": "2026-12-04T09:00:00+00:00", ` +
			`"runner": "pytest", "files": [{"file": "tests/test_heavy.py", "seconds": 6.0}, {"file": "tests/test_base.py", "seconds": 2.0}, ` +
			`{"file": "tests/test_invite.py", "seconds": 0.3}]}}}`, `{"review_loop": 0, "tests": {"passed": true}}`, "tests/test_heavy.py", 3, 9.5},
		{"the finish's own run first", `{"whole_suite": {"slowest": {"seconds": 9.5, "files": [{"file": "tests/test_old.py", "seconds": 6.0}]}}}`,
			`{"review_loop": 0, "tests": {"passed": true, "slowest": {"seconds": 4.5, "files": [{"file": "tests/test_heavy.py", "seconds": 3.0}, ` +
				`{"file": "tests/test_base.py", "seconds": 1.0}]}}}`, "tests/test_heavy.py", 2, 4.5},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			s := newScene(t)
			s.worked()
			s.Write(".factory/worktrees/LOCAL-001/build.json", c.build)
			s.Write(".factory/worktrees/LOCAL-001/build-report.json", c.report)
			s.Write(".factory/worktrees/LOCAL-001/review/decision.json", `{"outcome": "APPROVED", "human_approval": {"by": "sam"}, "round": 1}`)
			s.merge()
			s.cell(map[string]any{"stage": "approved"})
			s.ok("run", "LOCAL-001")
			records := s.records()
			if len(records) == 0 {
				t.Fatal("no run record")
			}
			r := records[len(records)-1]
			files := r.list("slow_tests.files")
			if len(files) != c.files || r.get("slow_tests.seconds") != c.seconds {
				t.Fatalf("slow_tests %v", r.get("slow_tests"))
			}
			if first, _ := files[0].(map[string]any); first["file"] != c.first {
				t.Fatalf("the slowest file first: %v", files)
			}
		})
	}
}
