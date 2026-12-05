package intake

import (
	"encoding/json/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"mach/internal/cli"
	"mach/internal/factory/intake/specs"
	"mach/internal/store"
	"mach/internal/testkit"
)

// sliceFiles is a ready folder's three files as Product Studio writes them.
func sliceFiles(t *testing.T, slice, title string, deps []string) map[string]string {
	t.Helper()
	why := strings.ReplaceAll(fixtureText(t, "SLICE-001", "why.md"), "SLICE-001", slice)
	spec := strings.ReplaceAll(fixtureText(t, "SLICE-001", "spec.md"), "SLICE-001", slice)
	record, err := json.Marshal(map[string]any{"schema_version": 1, "slice_id": slice, "title": title, "revision": 1,
		"epic": map[string]string{"epic_id": "EPIC-001", "title": "Team membership"}, "dependencies": deps,
		"spec_sha256": specs.TextSHA(spec), "why_sha256": specs.TextSHA(why)}, json.Deterministic(true))
	if err != nil {
		t.Fatal(err)
	}
	return map[string]string{"slice.json": string(record) + "\n", "spec.md": spec, "why.md": why}
}

// putFolder writes a slice's folder at dir (absolute).
func putFolder(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, text := range files {
		if err := store.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// factoryProject is a project whose execution state is kept out of Git, as in a real install.
func factoryProject(t *testing.T, config map[string]any) *testkit.Project {
	t.Helper()
	p := testkit.New(t)
	p.Write(".gitignore", ".factory/\n")
	if config != nil {
		p.Record(".factory/config.json", config)
	}
	p.Commit("Ignore execution state")
	return p
}

func intakeReport(p *testkit.Project) Report {
	var rep Report
	p.Mach("product", "intake").OK().Into(&rep)
	return rep
}

func createdIDs(rep Report) []string {
	ids := []string{}
	for _, c := range rep.Created {
		ids = append(ids, c.SliceID)
	}
	return ids
}

// 0.38.1's tests/test_product_log_fixes.py::FolderHereTest: Product Studio on this computer, not using GitHub for the hand-off,
// keeps a ready slice in its own ready folder; the next intake takes it in, once. The same folder committed to the
// integration branch later is the slice already taken in, never "not accepted" (log #8).
func TestAFolderStudioKeptHereIsTakenInAndCommittingItLaterChangesNothing(t *testing.T) {
	t.Parallel()
	p := factoryProject(t, map[string]any{"studio": map[string]any{"handoff": "folder"}})
	files := sliceFiles(t, "SLICE-001", "Invite a teammate", []string{})
	putFolder(t, p.Path(".factory/studio/draft/product/ready/SLICE-001"), files)
	p.Root = tree(standIns())
	rep := intakeReport(p)
	if !slices.Equal(createdIDs(rep), []string{"SLICE-001"}) {
		t.Fatalf("%+v", rep)
	}
	l := open(t, p, standIns())
	if got := l.Read().Slices["SLICE-001"].Source; got != "import" {
		t.Fatalf("source %q", got)
	}
	again := intakeReport(p)
	if len(again.Created) != 0 || !slices.Equal(again.Unchanged, []string{"SLICE-001"}) || len(again.NotAccepted) != 0 {
		t.Fatalf("%+v", again)
	}
	putFolder(t, p.Path("product/ready/SLICE-001"), files)
	p.Commit("Ready by hand")
	committed := intakeReport(p)
	if len(committed.Created) != 0 || len(committed.NotAccepted) != 0 || !slices.Equal(committed.Unchanged, []string{"SLICE-001"}) {
		t.Fatalf("%+v", committed)
	}
	if n := len(localTickets(t, p)); n != 1 {
		t.Fatalf("%d tickets", n)
	}
}

// 0.38.1's tests/test_product_log_fixes.py::ImportedThenCommittedTest: a folder an engineer imported, then committed to the
// integration branch as it was, is the slice already taken in.
func TestAnImportedFolderCommittedLaterIsNotRefused(t *testing.T) {
	t.Parallel()
	p := factoryProject(t, nil)
	files := sliceFiles(t, "SLICE-001", "Invite a teammate", []string{})
	outside := filepath.Join(filepath.Dir(p.Dir), "handed", "SLICE-001")
	putFolder(t, outside, files)
	p.Root = tree(standIns())
	var imported Report
	p.Mach("product", "import", outside).OK().Into(&imported)
	if !slices.Equal(createdIDs(imported), []string{"SLICE-001"}) {
		t.Fatalf("%+v", imported)
	}
	putFolder(t, p.Path("product/ready/SLICE-001"), files)
	p.Commit("Ready")
	rep := intakeReport(p)
	if len(rep.Created) != 0 || len(rep.NotAccepted) != 0 || !slices.Equal(rep.Unchanged, []string{"SLICE-001"}) {
		t.Fatalf("%+v", rep)
	}
}

// threeReady is three slices taken in with one place in the line; the second depends on the first when asked.
func threeReady(t *testing.T, n *Needs, dependsSecond bool) *testkit.Project {
	t.Helper()
	p := factoryProject(t, map[string]any{"factory": map[string]any{"max_parallel": 1}})
	second := []string{}
	if dependsSecond {
		second = []string{"SLICE-001"}
	}
	putFolder(t, p.Path("product/ready/SLICE-001"), sliceFiles(t, "SLICE-001", "One", []string{}))
	putFolder(t, p.Path("product/ready/SLICE-002"), sliceFiles(t, "SLICE-002", "Two", second))
	putFolder(t, p.Path("product/ready/SLICE-003"), sliceFiles(t, "SLICE-003", "Three", []string{}))
	p.Commit("Ready three slices")
	p.Root = tree(n)
	if rep := intakeReport(p); len(rep.Created) != 3 {
		t.Fatalf("%+v", rep)
	}
	return p
}

func logPlanOf(p *testkit.Project, args ...string) Plan {
	var plan Plan
	p.Mach(append([]string{"product", "plan"}, args...)...).OK().Into(&plan)
	return plan
}

// 0.38.1's tests/test_product_log_fixes.py::PutFirstTest: --first puts named slices ahead of the other ready ones for one
// command, never stored; a dependency still holds one back, and the answer says so; a name not taken in is said.
func TestASlicePutFirstGoesAheadForOneLookOnly(t *testing.T) {
	t.Parallel()
	p := threeReady(t, standIns(), false)
	plain := logPlanOf(p)
	if !slices.Equal(plain.Order, []string{"SLICE-001", "SLICE-002", "SLICE-003"}) || plain.PutFirst != nil {
		t.Fatalf("%+v", plain)
	}
	plan := logPlanOf(p, "--first", "SLICE-003")
	if !slices.Equal(plan.Order, []string{"SLICE-003", "SLICE-001", "SLICE-002"}) || !slices.Equal(plan.Dispatchable, []string{"SLICE-003"}) {
		t.Fatalf("%+v", plan)
	}
	if len(plan.PutFirst) != 1 || plan.PutFirst[0] != (PutFirst{SliceID: "SLICE-003", State: "ready", First: true, Words: plan.PutFirst[0].Words}) ||
		!strings.Contains(plan.PutFirst[0].Words, "goes ahead of the other ready slices") {
		t.Fatalf("%+v", plan.PutFirst)
	}
	if both := logPlanOf(p, "--first", "SLICE-003", "--first", "SLICE-002"); !slices.Equal(both.Order, []string{"SLICE-003", "SLICE-002", "SLICE-001"}) {
		t.Fatalf("%v", both.Order)
	}
	if again := logPlanOf(p); !slices.Equal(again.Order, []string{"SLICE-001", "SLICE-002", "SLICE-003"}) {
		t.Fatalf("the order was stored: %v", again.Order)
	}
	unknown := logPlanOf(p, "--first", "SLICE-099")
	if !slices.Equal(unknown.Order, []string{"SLICE-001", "SLICE-002", "SLICE-003"}) || len(unknown.PutFirst) != 1 ||
		unknown.PutFirst[0].First || !strings.Contains(unknown.PutFirst[0].Words, "is not a slice this Factory has taken in") {
		t.Fatalf("%+v", unknown)
	}
}

func TestADependencyStillHoldsASlicePutFirst(t *testing.T) {
	t.Parallel()
	p := threeReady(t, standIns(), true)
	plan := logPlanOf(p, "--first", "SLICE-002")
	if !slices.Equal(plan.Dispatchable, []string{"SLICE-001"}) || len(plan.PutFirst) != 1 {
		t.Fatalf("%+v", plan)
	}
	said := plan.PutFirst[0]
	if said.State != "blocked" || said.First || !strings.Contains(said.Words, "still waits") || !strings.Contains(said.Words, "SLICE-001") {
		t.Fatalf("%+v", said)
	}
}

func TestPullPutsASliceFirst(t *testing.T) {
	t.Parallel()
	p := threeReady(t, standIns(), false)
	var rep PullReport
	p.Mach("pull", "--dry-run", "--first", "SLICE-003").OK().Into(&rep)
	if len(rep.StartNow) != 1 || deref(rep.StartNow[0].SliceID) != "SLICE-003" {
		t.Fatalf("%+v", rep.StartNow)
	}
	if !slices.Contains(rep.InWords, "Put first: SLICE-003 goes ahead of the other ready slices.") {
		t.Fatalf("%v", rep.InWords)
	}
}

// openStandIns are the intent station's open and finalize, as dispatch calls them: the ticket's folder and cell, and
// the cell moved to spec-ready.
func openStandIns(p *testkit.Project, n *Needs) *Needs {
	n.OpenTicket = func(c *cli.Call, ticket, title, branch string) (string, string, error) {
		dir := store.In(c.Project).Ticket(ticket)
		if !isFile(filepath.Join(dir, "cell.json")) {
			if err := store.Write(filepath.Join(dir, "cell.json"), map[string]any{"ticket_id": ticket, "title": title, "mode": "interactive",
				"stage": "interview", "isolation": "worktree", "branch": "feature/" + ticket, "slice_id": nil, "spec_path": nil, "risk": "Medium",
				"app_type": nil, "contracts": []string{}, "created_at": "2026-12-04T09:00:00+00:00"}); err != nil {
				return "", "", err
			}
		}
		return filepath.Join(dir, "repo"), filepath.Join(dir, "intent.md"), nil
	}
	n.Finalize = func(c *cli.Call, ticket, spec, from string) error {
		path := store.In(c.Project).Ticket(ticket, "cell.json")
		var cell map[string]any
		if err := store.Read(path, &cell); err != nil {
			return err
		}
		cell["stage"] = "spec-ready"
		return store.Write(path, cell)
	}
	return n
}

func TestDispatchOfEveryReadySlicePutsOneFirst(t *testing.T) {
	t.Parallel()
	n := standIns()
	p := threeReady(t, n, false)
	openStandIns(p, n)
	var res DispatchResult
	p.Mach("product", "dispatch", "--ready", "--first", "SLICE-003").OK().Into(&res)
	if len(res.Dispatched) != 1 || res.Dispatched[0].SliceID != "SLICE-003" {
		t.Fatalf("%+v", res)
	}
	if _, err := os.Stat(p.Path(".factory", "worktrees")); err != nil {
		t.Fatal("no ticket was opened")
	}
}
