package suite

import (
	"context"
	"encoding/json/v2"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"mach/internal/station/build/core"
	"mach/internal/testkit"
)

// A lane of the 0.38.1 fixture with its lanes open: L2, T03 done and T04 its last task.
func laneL2(t *testing.T) (*testkit.Project, *Suite) {
	t.Helper()
	p := testkit.Fixture(t, "lanes-open")
	b, err := core.OpenIn(context.Background(), p.Dir, ticket, core.Options{Now: p.Now})
	if err != nil {
		t.Fatal(err)
	}
	lane, err := b.Lane("L2")
	if err != nil {
		t.Fatal(err)
	}
	return p, New(lane, Hooks{TestsIn: testsIn})
}

// 0.38.1: test_fast_builds.py LaneCheckpointTest and test_build_setup.py LaneSetupTest, on the functions a lane's step
// calls.
func TestALanesLastStepRunsTheWholeSuiteAndItsSetupIsItsOwn(t *testing.T) {
	t.Parallel()
	p, s := laneL2(t)
	task := s.B.Record.Task("T04")
	s.B.Record.WholeSuite.LastSeconds, s.B.Record.WholeSuite.LastAt = ptr(100.0), s.B.Stamp()
	if why := s.WholeSuiteDue(task); why != "the last step of the lane" {
		t.Errorf("why: %q", why)
	}
	if _, plan := s.ReportFlags("pytest"); plan.Path != filepath.Join(s.B.Root(), "suite-report-L2.xml") {
		t.Errorf("a lane's report is its own: %s", plan.Path)
	}

	tool := newSetupTool(t)
	s.B.Parent.Record.SetupCmd = ptr(tool.command()) // set-commands writes it in build.json; the lane reads it there
	ran, err := s.EnsureSetup(SetupOptions{NoSave: true})
	if err != nil || ran == nil {
		t.Fatal(ran, err)
	}
	lane, _ := core.ReadRecord(p.Path(".factory", "worktrees", ticket, "lanes", "L2", "lane.json"))
	if _, ok := SetupRuns(lane)[s.B.Work()]; !ok {
		t.Errorf("a lane always saves its setup run: %s", lane.Rest["setup_runs"])
	}

	// A suspected flaky run in a lane is kept on the task too, which the join copies.
	s.recordFlaky(FlakyEntry{Step: "green", Task: ptr("T04"), Tests: []FailingTest{{Name: "n", File: "f"}}, Lane: "L2"}, task)
	var onTask []FlakyEntry
	if !core.Decode(task.SuspectFlaky, &onTask) || len(onTask) != 1 {
		t.Errorf("on the task: %s", task.SuspectFlaky)
	}
	if g := gates(t, p, "build.green"); len(g) == 0 || g[len(g)-1]["lane"] != "L2" {
		t.Errorf("gate: %v", g)
	}

	// The limit's words read the ticket's last full run when the lane has finished none.
	s.B.Record.WholeSuite.LastSeconds = nil
	s.B.Parent.Record.Whole().LastSeconds = ptr(42.0)
	contains(t, s.LimitWords(&Run{LimitSeconds: 300}, "run this step again", ""), "took 42 seconds")
}

// The records this package types keep every field 0.38.1 wrote.
func TestTheRunnersRecordsOf0381RoundTrip(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"building", "lanes-open", "built"} {
		p := testkit.Fixture(t, name)
		rec := disk(t, p)
		var was, now map[string]any
		_ = json.Unmarshal(rec.Focused, &was)
		_ = json.Unmarshal(core.Raw(Focused(rec)), &now)
		if !reflect.DeepEqual(was, now) {
			t.Errorf("%s focused: %v, now %v", name, was, now)
		}
		check, ok := TestFileCheck(rec)
		var a, b map[string]any
		_ = json.Unmarshal(rec.TestFileCheck, &a)
		_ = json.Unmarshal(core.Raw(check), &b)
		if !ok || !reflect.DeepEqual(a, b) {
			t.Errorf("%s test_file_check: %v, now %v", name, a, b)
		}
		var base BaselineRecord
		if found, err := rec.Extra("baseline_run", &base); !found || err != nil || !base.Passed || !strings.Contains(base.Command, "unittest") {
			t.Errorf("%s baseline_run: %+v %v", name, base, err)
		}
	}
}
