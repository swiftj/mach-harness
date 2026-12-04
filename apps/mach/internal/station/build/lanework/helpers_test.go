package lanework

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mach/internal/refusal"
	"mach/internal/station/build/core"
	"mach/internal/station/build/pysource"
	"mach/internal/station/build/suite"
	"mach/internal/store"
	"mach/internal/testkit"
)

const (
	ticket  = "LOCAL-001"
	holder  = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" // the fixture's holder
	another = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

// The sample project's code, as the 0.38.1 tests write it.
const (
	release     = "def release():\n    return 'released'\n"
	releaseTest = "import unittest\nfrom app.release import release\n\n# AC-01 AC-02 AC-03 FR-06 FR-08 FR-09 INV-03\nclass S(unittest.TestCase):\n" +
		"    def test_release(self):\n        self.assertEqual(release(), 'released')\n"
	invite     = "def invite(email):\n    return 'invited' if '@' in email else 'refused'\n"
	inviteTest = "import unittest\nfrom app.invite import invite\n\n# FR-01\nclass T(unittest.TestCase):\n    def test_invite(self):\n" +
		"        self.assertEqual(invite('a@b'), 'invited')\n"
)

var hooks = Hooks{Suite: suite.Hooks{TestsIn: func(source string) (map[string]string, bool) {
	tests := pysource.TestsIn(source)
	if tests == nil {
		return nil, false
	}
	return tests.Fingerprint, true
}}}

// fixture is the 0.38.1 fixture with two lanes open: L1 done (T01, T02), L2 part way (T03 done, T04 open). The clock
// is set a little after the fixture's records were written, so its lanes are live.
func fixture(t *testing.T) *testkit.Project {
	t.Helper()
	p := testkit.Fixture(t, "lanes-open")
	at := time.Date(2026, 12, 4, 13, 30, 0, 0, time.UTC)
	p.Now = func() time.Time { at = at.Add(time.Second); return at }
	return p
}

// later moves the project's clock on.
func later(p *testkit.Project, d time.Duration) {
	now := p.Now()
	at := now.Add(d)
	p.Now = func() time.Time { at = at.Add(time.Second); return at }
}

// open reads the ticket's build as a command would.
func open(t *testing.T, p *testkit.Project) *core.Build {
	t.Helper()
	b, err := core.OpenIn(context.Background(), p.Dir, ticket, core.Options{Now: p.Now})
	if err != nil {
		t.Fatal(err)
	}
	Wire(b)
	return b
}

func work(p *testkit.Project) string { return p.Path(".factory", "worktrees", ticket, "repo") }

func laneWork(p *testkit.Project, lane string) string {
	return p.Path(".factory", "worktrees", ticket, "lanes", lane, "repo")
}

func laneRecord(t *testing.T, p *testkit.Project, lane string) *core.Record {
	t.Helper()
	rec, err := core.ReadRecord(p.Path(".factory", "worktrees", ticket, "lanes", lane, "lane.json"))
	if err != nil {
		t.Fatal(err)
	}
	return rec
}

func disk(t *testing.T, p *testkit.Project) *core.Record {
	t.Helper()
	rec, err := core.ReadRecord(p.Path(".factory", "worktrees", ticket, "build.json"))
	if err != nil {
		t.Fatal(err)
	}
	return rec
}

func put(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, text := range files {
		full := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func settings(t *testing.T, p *testkit.Project, json string) {
	t.Helper()
	put(t, p.Path(".factory"), map[string]string{"config.json": json})
}

// refused fails unless err is a refusal under code, and gives its words.
func refused(t *testing.T, err error, code string) string {
	t.Helper()
	r, ok := refusal.As(err)
	if !ok || r.Code != code {
		t.Fatalf("want a refusal under %s, got %v", code, err)
	}
	return r.Message + " " + r.Next
}

func must[T any](t *testing.T) func(T, error) T {
	return func(v T, err error) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
}

// build writes a task's files in a lane, commits them with the station's message, and records the task done at that
// commit, as the lane's step would (red for a test, green otherwise).
func build(t *testing.T, p *testkit.Project, lane, task string, files map[string]string) string {
	t.Helper()
	b := open(t, p)
	view := must[*core.Build](t)(OpenLane(b, lane, "", "green", hooks))
	put(t, view.Work(), files)
	tk := view.Record.Task(task)
	var names []string
	for name := range files {
		names = append(names, name)
	}
	commit, err := view.Commit(names, view.TaskMessage(tk))
	if err != nil {
		t.Fatal(err)
	}
	tk = view.Record.Task(task)
	loop := 0
	tk.Status, tk.Commit, tk.FilesChanged, tk.At, tk.TaskLoop = "done", &commit, names, view.Stamp(), &loop
	tk.Lane, tk.LaneCommit, tk.RanOn = lane, commit, commit
	tk.TestRun = &core.TestRun{ExitCode: 0, Seconds: 0.5, Scope: "new tests only"}
	if tk.Kind == "test" {
		view.Record.TestFiles = append(view.Record.TestFiles, names...)
		view.Record.Suite = "red"
	} else {
		view.Record.Suite = "green"
	}
	if err := view.Save(); err != nil {
		t.Fatal(err)
	}
	return commit
}

// planned is the fixture taken back to where start left it: the lanes planned, nothing handed out, no lane working copy
// or branch. three splits L2 in two (L2: T03, L3: T04).
func planned(t *testing.T, three bool) *testkit.Project {
	t.Helper()
	p := fixture(t)
	for _, lane := range []string{"L1", "L2"} {
		p.Git("worktree", "remove", "--force", laneWork(p, lane))
		p.Git("branch", "-D", "mach-lane/"+ticket+"/"+lane)
		if err := os.RemoveAll(p.Path(".factory", "worktrees", ticket, "lanes", lane)); err != nil {
			t.Fatal(err)
		}
	}
	rec := disk(t, p)
	l := rec.Lanes
	l.State, l.Fork, l.OpenedAt, l.Batches, l.Waiting = "planned", nil, "", nil, nil
	for i := range l.Lanes {
		l.Lanes[i].Status = "planned"
	}
	if three {
		l.Lanes = []core.LaneEntry{l.Lanes[0],
			{Lane: "L2", Tasks: []string{"T03"}, Files: []string{"tests/test_release.py"}, Status: "planned", Branch: "mach-lane/" + ticket + "/L2"},
			{Lane: "L3", Tasks: []string{"T04"}, Files: []string{"app/release.py"}, Status: "planned", Branch: "mach-lane/" + ticket + "/L3"}}
	}
	if err := store.Write(p.Path(".factory", "worktrees", ticket, "build.json"), rec); err != nil {
		t.Fatal(err)
	}
	return p
}

// otherBuilding is another ticket on this machine building, its claim fresh: one builder's place.
func otherBuilding(t *testing.T, p *testkit.Project, id string) {
	t.Helper()
	at := store.Stamp(p.Now())
	put(t, p.Path(".factory", "worktrees", id), map[string]string{
		"cell.json":  `{"ticket_id": "` + id + `", "stage": "building"}`,
		"claim.json": `{"stage": "building", "at": "` + at + `", "renewed_at": "` + at + `"}`,
	})
}

func lanesOf(a *LanesOpenAnswer) []string {
	var out []string
	for _, l := range a.Lanes {
		out = append(out, l.Lane)
	}
	return out
}

func deviation(rec *core.Record, kind string) *core.Deviation {
	for i := range rec.Deviations {
		if rec.Deviations[i].Type == kind {
			return &rec.Deviations[i]
		}
	}
	return nil
}

func contains(t *testing.T, said, want string) {
	t.Helper()
	if !strings.Contains(said, want) {
		t.Errorf("%q does not say %q", said, want)
	}
}

func branchLog(p *testkit.Project) []string {
	return strings.Split(strings.TrimSpace(p.GitIn(work(p), "log", "--format=%s", "HEAD")), "\n")
}

func ptr[T any](v T) *T { return &v }
