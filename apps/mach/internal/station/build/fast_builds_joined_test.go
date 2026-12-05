package build

import (
	"encoding/json/v2"
	"mach/internal/testkit"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mach/internal/factory/decide/timing"
	"mach/internal/station/audit"
	"mach/internal/station/build/core"
	"mach/internal/station/build/report"
	"mach/internal/store"
)

// 0.38.1's tests/test_fast_builds_joined.py: the shape of the project that was slow, a Makefile whose test target runs Gradle
// with --rerun and then the Python tests. Gradle is a stand-in that writes one line each time it is called, so the
// test counts how often the whole suite really ran.

const (
	gradlew      = "#!/bin/sh\necho \"$@\" >> \"$(dirname \"$0\")/gradle-calls.log\"\n"
	slowMakefile = "test:\n\t./gradlew :mock-range-service:test --rerun\n\tpython3 -m unittest discover -s tests\n"
)

// slowGradleProject is the planned fixture with that Makefile on main and "make test" as the test command.
func slowGradleProject(t *testing.T, build map[string]any) *fixture {
	t.Helper()
	f := newFixture(t, "planned")
	f.Write("Makefile", slowMakefile)
	f.Write("gradlew", gradlew)
	f.Write("settings.gradle", "")
	f.Write(".gitignore", ".factory/\n__pycache__/\ngradle-calls.log\n")
	if err := os.Chmod(f.Path("gradlew"), 0o755); err != nil {
		t.Fatal(err)
	}
	f.Commit("a Makefile that runs Gradle")
	f.audit()
	f.config(map[string]any{"build": build})
	return f
}

// wholeRuns is how many times the whole suite (Gradle) ran in the ticket's working copy.
func (f *fixture) wholeRuns() int {
	data, err := os.ReadFile(filepath.Join(f.work, "gradle-calls.log"))
	if err != nil {
		return 0
	}
	return len(strings.Split(strings.TrimSpace(string(data)), "\n"))
}

// slowSuite makes the last whole run look as if it took seconds, a moment ago: a suite the checkpoints are for.
func (f *fixture) slowSuite(seconds float64) {
	f.edit(func(r *core.Record) {
		w := r.Whole()
		yes := true
		w.LastSeconds, w.LastAt, w.LastPassed = &seconds, store.Stamp(f.Now()), &yes
	})
}

func (f *fixture) scopeOf(task string) string {
	for _, t := range f.build().Record.Tasks {
		if t.ID == task && t.TestRun != nil {
			return t.TestRun.Scope
		}
	}
	return ""
}

func TestASlowSuiteRunsAtTheCheckpointsAndThePersonIsToldWhereTheTimeWent(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	f := slowGradleProject(t, map[string]any{"commands": map[string]string{"test": "make test"}})

	// The audit and the doctor say what makes every run slow, and what to write.
	found := audit.Findings("make test", f.Dir)
	if len(found) != 1 || found[0].Flag != "--rerun" || found[0].Tool != "Gradle" {
		t.Fatalf("findings %+v", found)
	}

	var started StartAnswer
	f.Mach("build", "start", ticket).OK().Into(&started)
	rec := f.build().Record
	var focused struct {
		Python struct {
			Trusted bool `json:"trusted"`
		} `json:"python"`
	}
	_ = json.Unmarshal(rec.Focused, &focused)
	if rec.SuiteMode != "checkpoints" || !focused.Python.Trusted || rec.Estimate == nil || started.Tasks != 5 {
		t.Fatalf("suite_mode %q focused %s estimate %v tasks %d", rec.SuiteMode, rec.Focused, rec.Estimate, started.Tasks)
	}
	atStart := f.wholeRuns()
	if atStart < 1 {
		t.Fatal("the baseline is the whole suite")
	}

	// A suite as slow as theirs (4 minutes), last run a moment ago: the five tasks are judged by the ticket's own tests.
	f.slowSuite(240)
	f.through("T01", "T05")
	if f.wholeRuns() != atStart {
		t.Fatalf("a task paid for the whole suite: %d runs, %d at the start", f.wholeRuns(), atStart)
	}
	var scopes []string
	for _, task := range []string{"T01", "T02", "T03", "T04", "T05"} {
		scopes = append(scopes, f.scopeOf(task))
	}
	if strings.Join(scopes, ",") != "new tests only,the ticket's tests,new tests only,the ticket's tests,the ticket's tests" {
		t.Fatalf("scopes %v", scopes)
	}

	// The finish is a checkpoint: the whole suite, once.
	f.Mach("build", "finish", ticket).OK()
	if f.wholeRuns() != atStart+1 {
		t.Fatalf("the finish ran the whole suite %d times", f.wholeRuns()-atStart)
	}
	b := f.build()
	r, _, err := report.Read(b.Root())
	if err != nil {
		t.Fatal(err)
	}
	if r.Timing.WholeSuiteRuns != b.Record.WholeSuite.Runs || r.Timing.FocusedRuns < 5 {
		t.Fatalf("timing: whole %d (build.json %d), focused %d", r.Timing.WholeSuiteRuns, b.Record.WholeSuite.Runs, r.Timing.FocusedRuns)
	}

	// The run side reads the same files and says where the time went.
	facts := timing.Of(b.Root())
	said, _ := json.Marshal(facts)
	if facts.Tests == nil || !strings.Contains(string(said), "whole") || strings.Contains(string(said), "—") {
		t.Fatalf("facts %s", said)
	}
}

func TestTheOldWayIsStillThereForAProjectThatAsksForIt(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	f := slowGradleProject(t, map[string]any{"commands": map[string]string{"test": "make test"}, "suite": "every-task"})
	f.Mach("build", "start", ticket).OK()
	atStart := f.wholeRuns()
	f.slowSuite(240)
	f.through("T01", "T05")
	if f.wholeRuns() < atStart+3 {
		t.Fatalf("every green and done runs the whole suite: %d runs, %d at the start", f.wholeRuns(), atStart)
	}
}
