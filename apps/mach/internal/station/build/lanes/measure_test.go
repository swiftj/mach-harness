package lanes

import (
	"archive/tar"
	"compress/gzip"
	"encoding/json/v2"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"mach/internal/cli"
	"mach/internal/testkit"
)

// Written from tests/test_lanes.py: the arithmetic of 11.2, predict, and measure, which reads past builds from live
// ticket folders and cleanup archives and writes nothing.

func chain(n int) []Step {
	out := make([]Step, n)
	for i := range out {
		out[i] = Step{4, 2}
	}
	return out
}

func TestTheDesignTable(t *testing.T) {
	// 30 tasks, t = 6 (m = 4, s = 2), G = 5, W = 1, S = 3, landing 0. Sequential: 185.
	total := func(before int, lengths []int, after int, shared bool) float64 {
		var lanes [][]Step
		for _, n := range lengths {
			lanes = append(lanes, chain(n))
		}
		fixed := 5 + float64(before+after)*6
		return EstimateOf(fixed, lanes, len(lengths), shared, 5, 1, 0, 3).Seconds
	}
	cases := []struct {
		before  int
		lengths []int
		after   int
		alone   float64
		shared  float64
	}{{4, []int{12, 12}, 2, 122, 146}, {2, []int{6, 6, 6, 6}, 4, 86, 122}, {2, []int{16, 4, 4}, 4, 146, 162}, {0, []int{8, 8, 8, 6}, 0, 62, 106}}
	for _, c := range cases {
		if got := total(c.before, c.lengths, c.after, false); math.Abs(got-c.alone) > 1e-6 {
			t.Errorf("%v alone: %v, want %v", c.lengths, got, c.alone)
		}
		if got := total(c.before, c.lengths, c.after, true); math.Abs(got-c.shared) > 1e-6 {
			t.Errorf("%v shared: %v, want %v", c.lengths, got, c.shared)
		}
	}
}

func TestWall(t *testing.T) {
	same(t, "alone", Wall([][]Step{chain(3), chain(1)}, false), 18.0)
	// c = 2 for the first task of each, then the long lane alone: 4 + 2*2, then two tasks at 6.
	same(t, "shared", Wall([][]Step{chain(3), chain(1)}, true), 20.0)
	same(t, "none", Wall(nil, true), 0.0)
	same(t, "zero first", Wall([][]Step{{{0, 0}, {5, 0}}}, false), 5.0)
}

func TestBatchesWhenFewerRunAtOnceThanThereAreLanes(t *testing.T) {
	var lanes [][]Step
	for _, n := range []int{2, 4, 1, 3, 2} {
		lanes = append(lanes, chain(n))
	}
	got := EstimateOf(10, lanes, 2, false, 5, 1, 2, 3)
	same(t, "estimate", got, Estimate{Seconds: 10 + 54 + 3*(1+5) + 2 + 3, Batches: 3, LanesWallSeconds: (4 + 3 + 2) * 6})
}

func twoPairPlan() string {
	return makePlan([]string{"- [ ] T01 [test] A — `tests/test_a.py` (FR-01)", "- [ ] T02 [impl] A — `app/a.py` (FR-01)",
		"- [ ] T03 [test] B — `tests/test_b.py` (FR-02)", "- [ ] T04 [impl] B — `app/b.py` (FR-02)"})
}

func oneLanePlan() string {
	return makePlan([]string{"- [ ] T01 [test] Matrix — `tests/test_invite.py` (FR-01, FR-02)", "- [ ] T02 [impl] Service — `app/invite.py`, `app/models.py` (FR-01)",
		"- [ ] T03 [impl] Expiry — `app/invite.py`, `app/models.py` (FR-02)", "- [ ] T04 [docs] Notes — `app/invite.py`"})
}

type step struct {
	task, kind, scope string
	test, since       *float64
	loop              int
}

func f(v float64) *float64 { return &v }

var twoPairSteps = []step{{"T01", "test", "new tests only", f(20), f(400), 0}, {"T02", "impl", "whole suite", f(100), f(300), 0},
	{"T03", "test", "new tests only", f(20), f(200), 0}, {"T04", "impl", "whole suite", f(100), f(300), 0}}

// reportFor is a build-report.json as 0.38.1's finish writes its timing.
func reportFor(steps []step, elapsed *float64) map[string]any {
	measured, runs := 0.0, 2
	var list []any
	for _, s := range steps {
		if s.test != nil {
			measured += *s.test
			runs++
		}
		list = append(list, map[string]any{"task": s.task, "kind": s.kind, "loop": s.loop, "tests": s.scope, "test_seconds": s.test, "seconds_since_previous_step": s.since})
	}
	return map[string]any{"ticket_id": "T-1", "status": "BUILT", "timing": map[string]any{
		"started_at": "2026-11-01T10:00:00Z", "finished_at": "2026-11-01T10:21:40Z", "elapsed_seconds": elapsed,
		"test_seconds_total": math.Round((measured+60+100)*10) / 10, "test_runs": runs, "baseline_test_seconds": 60.0, "final_test_seconds": 100.0, "steps": list}}
}

func report(t *testing.T, v map[string]any) *Report {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return ReadReport(data)
}

func TestPredictHandComputed(t *testing.T) {
	// Recorded: elapsed 1300; tasks 400, 300, 200, 300 (sum 1200); test runs 20, 100, 20, 100; baseline run 60.
	// S = 100. G = 400 - 60 - median(300, 200, 300) = 40. Fixed = 100. Tests alone: 1000; tests shared: 1020.
	got := Predict(lanesOf(twoPairPlan()), report(t, reportFor(twoPairSteps, f(1300))), Costs{})
	same(t, "label", got.Label, Prediction)
	same(t, "one lane", got.OneLane, false)
	same(t, "ground, suite", []float64{*got.Inputs.GroundSeconds, *got.Inputs.SuiteSeconds}, []float64{40, 100})
	same(t, "base", *got.Recorded.BaseSeconds, 1300.0)
	same(t, "share", *got.Recorded.TestShare, math.Round(400.0/1300*1000)/1000)
	var ks []int
	for _, e := range got.Estimates {
		ks = append(ks, e.LanesAtOnce)
		same(t, "estimate", []float64{e.SecondsTestsAlone, e.SecondsTestsShared}, []float64{1000, 1020})
		same(t, "used", e.LanesUsed, 2)
	}
	same(t, "at once", ks, []int{2, 3, 4})
	same(t, "saving", got.Estimates[0].SavingSecondsTestsAlone, 300.0)
	same(t, "not recorded", got.NotRecorded, []string{})
}

func TestPredictWithGivenCosts(t *testing.T) {
	got := Predict(lanesOf(twoPairPlan()), report(t, reportFor(twoPairSteps, f(1300))), Costs{WorktreeSeconds: f(0), LandingSeconds: f(0)})
	same(t, "alone", got.Estimates[0].SecondsTestsAlone, 940.0)
	same(t, "from", got.Inputs.WorktreeFrom, "given")
}

func TestPredictWhatIsNotRecorded(t *testing.T) {
	t.Run("one lane is no estimate", func(t *testing.T) {
		text := makePlan([]string{"- [ ] T01 [test] A — `tests/test_a.py` (FR-01)", "- [ ] T02 [impl] A — `app/a.py` (FR-01)"})
		got := Predict(lanesOf(text), report(t, reportFor(twoPairSteps[:2], f(800))), Costs{})
		same(t, "one lane", got.OneLane, true)
		same(t, "estimates", got.Estimates, []AtOnceIs{})
		same(t, "elapsed", *got.Recorded.ElapsedSeconds, 800.0)
	})
	t.Run("no timing", func(t *testing.T) {
		got := Predict(lanesOf(twoPairPlan()), report(t, map[string]any{"status": "BUILT"}), Costs{})
		same(t, "estimates", got.Estimates, []AtOnceIs{})
		if !strings.Contains(got.NotRecorded[0], "not recorded") {
			t.Error(got.NotRecorded)
		}
	})
	t.Run("a task without its time is not guessed", func(t *testing.T) {
		steps := slices.Clone(twoPairSteps)
		steps[2].since = nil
		got := Predict(lanesOf(twoPairPlan()), report(t, reportFor(steps, f(1300))), Costs{})
		same(t, "estimates", got.Estimates, []AtOnceIs{})
		if !slices.ContainsFunc(got.NotRecorded, func(s string) bool { return strings.Contains(s, "not recorded for T03") }) {
			t.Error(got.NotRecorded)
		}
	})
	t.Run("a test run without its seconds is not guessed", func(t *testing.T) {
		steps := slices.Clone(twoPairSteps)
		steps[1].test = nil
		same(t, "estimates", Predict(lanesOf(twoPairPlan()), report(t, reportFor(steps, f(1300))), Costs{}).Estimates, []AtOnceIs{})
	})
	t.Run("no elapsed time", func(t *testing.T) {
		got := Predict(lanesOf(twoPairPlan()), report(t, reportFor(twoPairSteps, nil)), Costs{})
		same(t, "estimates", got.Estimates, []AtOnceIs{})
		if !slices.Contains(got.NotRecorded, "The build's elapsed time is not recorded.") {
			t.Error(got.NotRecorded)
		}
	})
	t.Run("revision rounds are left out", func(t *testing.T) {
		steps := append(slices.Clone(twoPairSteps), step{"R1-T01", "impl", "whole suite", f(100), f(90000), 1})
		got := Predict(lanesOf(twoPairPlan()), report(t, reportFor(steps, f(95000))), Costs{})
		same(t, "base", []any{got.Recorded.BaseIs, *got.Recorded.BaseSeconds}, []any{"first round", 1200.0})
		// The first round has no finish of its own, so fixed is 0 and each estimate is 100 less than above.
		same(t, "alone", got.Estimates[0].SecondsTestsAlone, 900.0)
	})
}

// ---------------------------------------------------------------- measure

type member struct {
	name, data string
	kind       byte
	link       string
}

func writeArchive(t *testing.T, path, ticket string, files map[string]string, extra ...member) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	out, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	zw := gzip.NewWriter(out)
	tw := tar.NewWriter(zw)
	add := func(m member) {
		kind := m.kind
		if kind == 0 {
			kind = tar.TypeReg
		}
		h := &tar.Header{Name: m.name, Typeflag: kind, Linkname: m.link, Mode: 0o644}
		if kind == tar.TypeReg {
			h.Size = int64(len(m.data))
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if kind == tar.TypeReg {
			if _, err := tw.Write([]byte(m.data)); err != nil {
				t.Fatal(err)
			}
		}
	}
	add(member{name: ticket + "/cell.json", data: `{"ticket_id": "` + ticket + `"}`})
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		add(member{name: ticket + "/" + name, data: files[name]})
	}
	for _, m := range extra {
		add(m)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
}

func jsonText(t testing.TB, v any) string {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func measureProject(t *testing.T) *testkit.Project {
	p := testkit.New(t)
	p.Root = &cli.Command{Name: "mach", Sub: Commands()}
	return p
}

func ticketFolder(p *testkit.Project, ticket, planText string, rep map[string]any) string {
	p.Write(filepath.Join(".factory", "worktrees", ticket, "repo", ".keep"), "")
	p.Write(filepath.Join(".factory", "worktrees", ticket, "plan.md"), planText)
	if rep != nil {
		p.Write(filepath.Join(".factory", "worktrees", ticket, "build-report.json"), jsonText(p.T, rep))
	}
	return p.Path(".factory", "worktrees", ticket)
}

// snapshot is every path under a folder with its size and time: what measure must leave as it found it.
func snapshot(t *testing.T, folder string) []string {
	t.Helper()
	var out []string
	filepath.Walk(folder, func(path string, info os.FileInfo, err error) error {
		if err == nil {
			out = append(out, fmt.Sprint(path, " ", info.ModTime(), " ", info.Size()))
		}
		return nil
	})
	return out
}

func words(t *testing.T, p *testkit.Project, tickets ...string) string {
	t.Helper()
	return MeasureSources(Sources(p.Dir, tickets), true, Costs{}).Words()
}

func TestMeasureALiveTicketAndAnArchiveInOneGo(t *testing.T) {
	t.Parallel()
	p := measureProject(t)
	ticketFolder(p, "T-1", twoPairPlan(), reportFor(twoPairSteps, f(1300)))
	writeArchive(t, p.Path(".factory", "archive", "T-2.tar.gz"), "T-2",
		map[string]string{"plan.md": oneLanePlan(), "build-report.json": jsonText(t, reportFor(twoPairSteps, f(1500)))})
	before := snapshot(t, p.Dir)
	var answer MeasuredBuilds
	p.Mach("lanes-measure").OK().Into(&answer)
	same(t, "written", snapshot(t, p.Dir), before)
	same(t, "builds", len(answer.Builds), 2)
	out := words(t, p)
	for _, want := range []string{"T-1 (from the cell", "T-2 (from the archive",
		"2 lanes at once: about 16 min 40 s if test runs do not slow each other, about 17 min 00 s if they share the machine",
		"Lanes would not change this build: the plan as written is one lane.", "app/invite.py: 3 tasks (T02, T03, T04)", Prediction} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
	if strings.Index(out, "app/invite.py: 3 tasks") > strings.Index(out, "app/models.py: 2 tasks") {
		t.Error("ties out of order")
	}
	table := out[strings.Index(out, "ticket "):]
	for _, pattern := range []string{`T-1\s+4\s+2\s+2\s+21 min 40 s\s+31%\s+16 min 40 s - 17 min 00 s`, `T-2\s+4\s+1\s+4\s+25 min 00 s\s+\d+%\s+one lane: no change`} {
		if !regexp.MustCompile(pattern).MatchString(table) {
			t.Errorf("no %s in\n%s", pattern, table)
		}
	}
}

func TestMeasureNamedTicketsOnlyAndAMissingOne(t *testing.T) {
	t.Parallel()
	p := measureProject(t)
	ticketFolder(p, "T-1", twoPairPlan(), reportFor(twoPairSteps, f(1300)))
	ticketFolder(p, "T-3", oneLanePlan(), reportFor(twoPairSteps, f(1300)))
	out := words(t, p, "T-1", "T-9", "../etc")
	if !strings.Contains(out, "T-1 (from the cell") || strings.Contains(out, "T-3 (") {
		t.Error(out)
	}
	for _, want := range []string{"T-9                not read: no cell and no archive", "../etc             not read: not a ticket ID"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
}

func TestMeasureMissingTimingSaysNotRecorded(t *testing.T) {
	t.Parallel()
	p := measureProject(t)
	ticketFolder(p, "T-1", twoPairPlan(), map[string]any{"ticket_id": "T-1", "status": "BUILT"})
	ticketFolder(p, "T-2", twoPairPlan(), nil)
	out := words(t, p)
	for _, want := range []string{"Not recorded: The build report has no timing, so the build's time is not recorded.", "Not recorded: There is no build report"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
	if !regexp.MustCompile(`T-1\s+4\s+2\s+2\s+not recorded\s+-\s+not recorded`).MatchString(out) {
		t.Error(out)
	}
	if regexp.MustCompile(`T-1.*\d+ min.*at once`).MatchString(out) {
		t.Error(out)
	}
}

func sourcesOf(p *testkit.Project, tickets ...string) map[string]string {
	out := map[string]string{}
	for _, s := range Sources(p.Dir, tickets) {
		out[s.Ticket] = filepath.Base(s.Path)
	}
	return out
}

func TestTheNewestArchiveOfATicketAndALiveFolderBeforeAnArchive(t *testing.T) {
	t.Parallel()
	p := measureProject(t)
	archive := p.Path(".factory", "archive")
	writeArchive(t, filepath.Join(archive, "T-1.tar.gz"), "T-1", map[string]string{"plan.md": oneLanePlan()})
	writeArchive(t, filepath.Join(archive, "T-1-2.tar.gz"), "T-1", map[string]string{"plan.md": twoPairPlan()})
	writeArchive(t, filepath.Join(archive, "T-1-3.tar.gz"), "T-1-3", map[string]string{"plan.md": oneLanePlan()}) // another ticket, named like a repeat
	same(t, "sources", sourcesOf(p), map[string]string{"T-1": "T-1-2.tar.gz", "T-1-3": "T-1-3.tar.gz"})
	ticketFolder(p, "T-1", oneLanePlan(), nil)
	same(t, "sources", sourcesOf(p, "T-1"), map[string]string{"T-1": "T-1"})
}

func TestFinishedTicketsWithNoArchiveKeptAreCountedAndSaidWhy(t *testing.T) {
	t.Parallel()
	p := measureProject(t)
	ticketFolder(p, "T-1", twoPairPlan(), reportFor(twoPairSteps, f(1300)))
	writeArchive(t, p.Path(".factory", "archive", "T-2.tar.gz"), "T-2", map[string]string{"plan.md": oneLanePlan()})
	p.Write(".factory/archive/runs.jsonl", `{"ticket_id": "T-2", "archive": ".factory/archive/T-2.tar.gz"}`+"\n"+`{"ticket_id": "T-3", "archive": null}`+"\n"+
		`{"ticket_id": "T-5", "archive": null}`+"\n"+`{"ticket_id": "T-6"}`+"\n")
	out := words(t, p)
	for _, want := range []string{"T-1 (from the cell", "T-2 (from the archive", "2 finished ticket(s) could not be read: their archives were not kept after cleanup " +
		"(cleanup.archive). This covers the open tickets and the finished ones whose archive was kept."} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
	if !regexp.MustCompile(`T-3\s+not read: finished, and its archive was not kept after cleanup \(cleanup.archive\)`).MatchString(out) {
		t.Error(out)
	}
	if strings.Contains(out, "T-6") {
		t.Error("an old record that names no archive and has none is counted")
	}
	var answer MeasuredBuilds
	p.Mach("lanes-measure").OK().Into(&answer)
	var notRead []string
	for _, n := range answer.NotRead {
		notRead = append(notRead, n.Ticket)
	}
	same(t, "json", []any{answer.NotKept, notRead}, []any{2, []string{"T-3", "T-5"}})
	if !strings.Contains(words(t, p, "T-3"), "not read: finished, and its archive was not kept") {
		t.Error(words(t, p, "T-3"))
	}
}

func TestMeasurePathsGivenDirectly(t *testing.T) {
	t.Parallel()
	p := measureProject(t)
	folder := ticketFolder(p, "T-1", twoPairPlan(), reportFor(twoPairSteps, f(1300)))
	archive := filepath.Join(filepath.Dir(p.Dir), "T-2.tar.gz")
	writeArchive(t, archive, "T-2", map[string]string{"plan.md": twoPairPlan(), "build-report.json": jsonText(t, reportFor(twoPairSteps, f(1300)))})
	var answer MeasuredBuilds
	p.Mach("lanes-measure", "--file", folder, "--file", archive).OK().Into(&answer)
	same(t, "tickets", []string{answer.Builds[0].Ticket, answer.Builds[1].Ticket}, ids("T-1", "T-2"))
	same(t, "alone", answer.Builds[1].Prediction.Estimates[0].SecondsTestsAlone, 1000.0)
	same(t, "label", answer.Label, Prediction)
}

func TestHostileArchivesAreRefusedAndNothingIsExtracted(t *testing.T) {
	t.Parallel()
	p := measureProject(t)
	scratch := filepath.Dir(p.Dir)
	good := map[string]string{"plan.md": twoPairPlan(), "build-report.json": jsonText(t, reportFor(twoPairSteps, f(1300)))}
	cases := map[string]member{
		"escape":   {name: "T-1/../../escaped.txt", data: "x"},
		"absolute": {name: "/tmp/mach-lanes-absolute.txt", data: "x"},
		"symlink":  {name: "T-1/link", kind: tar.TypeSymlink, link: "/etc/passwd"},
		"hardlink": {name: "T-1/hard", kind: tar.TypeLink, link: "T-1/plan.md"},
		"device":   {name: "T-1/dev", kind: tar.TypeChar},
	}
	for name, extra := range cases {
		path := filepath.Join(scratch, "hostile", name+".tar.gz")
		writeArchive(t, path, "T-1", good, extra)
		if _, err := ReadArchive(path); err == nil {
			t.Errorf("%s: read", name)
		}
		out := MeasureSources([]Source{{Ticket: name, Path: path}}, false, Costs{}).Words()
		if !strings.Contains(out, "not read:") || strings.Contains(out, "Tasks:") {
			t.Errorf("%s:\n%s", name, out)
		}
	}
	if _, err := os.Stat(filepath.Join(scratch, "escaped.txt")); err == nil {
		t.Error("extracted")
	}
	entries, _ := os.ReadDir(filepath.Join(scratch, "hostile"))
	same(t, "files", len(entries), len(cases))
}

func TestAPlanThatIsALinkInALiveFolderIsNotFollowed(t *testing.T) {
	t.Parallel()
	p := measureProject(t)
	folder := ticketFolder(p, "T-1", twoPairPlan(), nil)
	elsewhere := filepath.Join(filepath.Dir(p.Dir), "elsewhere.md")
	if err := os.WriteFile(elsewhere, []byte(twoPairPlan()), 0o644); err != nil {
		t.Fatal(err)
	}
	os.Remove(filepath.Join(folder, "plan.md"))
	if err := os.Symlink(elsewhere, filepath.Join(folder, "plan.md")); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadFolder(folder); err == nil {
		t.Error("followed")
	}
}

func TestAFolderThatIsNotAProject(t *testing.T) {
	t.Parallel()
	p := measureProject(t)
	elsewhere := filepath.Join(filepath.Dir(p.Dir), "plain")
	if err := os.MkdirAll(elsewhere, 0o755); err != nil {
		t.Fatal(err)
	}
	p.Mach("lanes-measure", "--project", elsewhere).Refused("not-a-project")
}

func TestShowAndMeasureAsCommands(t *testing.T) {
	t.Parallel()
	p := measureProject(t)
	ticketFolder(p, "T-1", twoPairPlan(), reportFor(twoPairSteps, f(1300)))
	writeArchive(t, p.Path(".factory", "archive", "T-2.tar.gz"), "T-2", map[string]string{"plan.md": buildFixturePlan, "build-report.json": `{"ticket_id": "T-2"}`})
	before := snapshot(t, p.Dir)
	var shown struct {
		Lanes    []Lane   `json:"lanes"`
		Problems []string `json:"problems"`
	}
	p.Mach("lanes-show", ".factory/worktrees/T-1/plan.md").OK().Into(&shown)
	same(t, "lanes", [][]string{shown.Lanes[0].Tasks, shown.Lanes[1].Tasks}, g(ids("T01", "T02"), ids("T03", "T04")))
	same(t, "problems", shown.Problems, []string{})
	if !strings.Contains(words(t, p), "T02 and T04 share app/invite.py") {
		t.Error(words(t, p))
	}
	p.Mach("lanes-show", "nowhere.md").Refused("no-plan")
	same(t, "written", snapshot(t, p.Dir), before)
}
