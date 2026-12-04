package intake

import (
	"context"
	"encoding/json/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"mach/internal/cli"
	"mach/internal/factory/intake/specs"
	"mach/internal/store"
	"mach/internal/testkit"
)

func standIns() *Needs {
	return &Needs{CheckIntent: func(string, []string) []string { return nil }}
}

func tree(n *Needs) *cli.Command { return &cli.Command{Name: "mach", Sub: Commands(n)} }

func open(t *testing.T, p *testkit.Project, n *Needs) *Line {
	t.Helper()
	l, err := Open(context.Background(), p.Dir, p.Now, os.Getenv, n)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func fixtureText(t *testing.T, slice, name string) string {
	t.Helper()
	matches, _ := filepath.Glob("../../testkit/fixtures/waiting-on-dependency/.factory/intake/received/" + slice + "/*/" + name)
	data, err := os.ReadFile(matches[0])
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// readyFolder commits product/ready/<slice>/ on main, as Product Studio writes it.
func readyFolder(t *testing.T, p *testkit.Project, slice string, deps []string) {
	t.Helper()
	why := strings.ReplaceAll(fixtureText(t, "SLICE-001", "why.md"), "SLICE-001", slice)
	spec := strings.ReplaceAll(fixtureText(t, "SLICE-001", "spec.md"), "SLICE-001", slice)
	record := map[string]any{"schema_version": 1, "slice_id": slice, "title": "Invite a teammate", "revision": 1,
		"epic": map[string]string{"epic_id": "EPIC-001", "title": "Team membership"}, "dependencies": deps,
		"spec_sha256": specs.TextSHA(spec), "why_sha256": specs.TextSHA(why)}
	p.Record("product/ready/"+slice+"/slice.json", record)
	p.Write("product/ready/"+slice+"/spec.md", spec)
	p.Write("product/ready/"+slice+"/why.md", why)
}

func TestA0381LedgerIsReadAndWrittenBackWhole(t *testing.T) {
	t.Parallel()
	p := testkit.Fixture(t, "waiting-on-dependency")
	before := p.Read(".factory/intake/ledger.json")
	l := open(t, p, standIns())
	led := l.Read()
	if led.Slices["SLICE-002"].Depends[0].Issue == nil || *led.Slices["SLICE-001"].Claim.CommentID != 70001 {
		t.Fatalf("%+v", led.Slices["SLICE-002"])
	}
	if err := store.Write(l.LedgerPath(), led); err != nil {
		t.Fatal(err)
	}
	var a, b any
	_ = json.Unmarshal([]byte(before), &a)
	_ = json.Unmarshal([]byte(p.Read(".factory/intake/ledger.json")), &b)
	x, _ := json.Marshal(a, json.Deterministic(true))
	y, _ := json.Marshal(b, json.Deterministic(true))
	if string(x) != string(y) {
		t.Fatalf("the ledger changed on a read and a write:\n%s\n%s", x, y)
	}
}

func TestTheFixturesPlanHoldsTheDependentSlice(t *testing.T) {
	t.Parallel()
	p := testkit.Fixture(t, "waiting-on-dependency")
	l := open(t, p, standIns())
	plan, err := l.Plan(nil)
	if err != nil {
		t.Fatal(err)
	}
	row := plan.Row("SLICE-002")
	if row.State != "blocked" || !strings.Contains(strings.Join(row.Reasons, " "), "#2 (SLICE-001) to be merged") {
		t.Fatalf("%+v", row)
	}
	if plan.Row("SLICE-001").State != "active" {
		t.Fatalf("%+v", plan.Row("SLICE-001"))
	}
	waits, known, _ := l.Waits()
	if !known || !slices.Equal(waits["3"], []string{"2"}) {
		t.Fatalf("%v", waits)
	}
	st := l.DependencyStanding([]string{"SLICE-001", "SLICE-099"}, "")
	if st["SLICE-001"].Integrated || !st["SLICE-001"].Known || st["SLICE-099"].Known {
		t.Fatalf("%+v", st)
	}
}

func TestAReadyFolderIsTakenInWithALocalTicketAndPlanned(t *testing.T) {
	t.Parallel()
	p := testkit.New(t)
	readyFolder(t, p, "SLICE-001", []string{})
	readyFolder(t, p, "SLICE-002", []string{"SLICE-001"})
	p.Commit("Ready two slices")
	p.Root = tree(standIns())
	var dry PullReport
	p.Mach("pull", "--dry-run").OK().Into(&dry)
	if len(dry.TakenIn.Created) != 2 || len(dry.StartNow) != 1 || dry.StartNow[0].How != "would be dispatched" || dry.StartNow[0].TicketID != nil {
		t.Fatalf("%+v", dry)
	}
	if p.Exists(".factory/intake/ledger.json") {
		t.Fatal("a dry run wrote the ledger")
	}
	var rep Report
	p.Mach("product", "intake").OK().Into(&rep)
	if len(rep.Created) != 2 || rep.Created[0].TicketID == nil {
		t.Fatalf("%+v", rep)
	}
	ticket := *rep.Created[0].TicketID
	if !p.Exists(".factory/tickets/" + ticket + ".md") {
		t.Fatalf("no local ticket %s", ticket)
	}
	events := p.Read(".factory/intake/events.jsonl")
	for _, kind := range []string{"intake.validated", "slice.materialized", "dependency.resolved", "dependency.blocked"} {
		if !strings.Contains(events, `"type":"`+kind+`"`) {
			t.Fatalf("no %s event:\n%s", kind, events)
		}
	}
	var plan Plan
	p.Mach("product", "plan").OK().Into(&plan)
	if !slices.Equal(plan.Dispatchable, []string{"SLICE-001"}) || plan.Row("SLICE-002").State != "blocked" {
		t.Fatalf("%+v", plan)
	}
	// Again: nothing is taken in twice.
	var again Report
	p.Mach("product", "intake").OK().Into(&again)
	if len(again.Created) != 0 || len(again.Unchanged) != 2 {
		t.Fatalf("%+v", again)
	}
}

func TestAFolderThatChangedAfterApprovalIsNotAccepted(t *testing.T) {
	t.Parallel()
	p := testkit.New(t)
	readyFolder(t, p, "SLICE-001", []string{})
	p.Write("product/ready/SLICE-001/spec.md", p.Read("product/ready/SLICE-001/spec.md")+"\nEdited.\n")
	p.Commit("Edited")
	p.Root = tree(standIns())
	var rep Report
	p.Mach("product", "intake").OK().Into(&rep)
	if len(rep.Created) != 0 || len(rep.NotAccepted) != 1 || !strings.Contains(rep.NotAccepted[0].Reason, "SHA-256 does not match") {
		t.Fatalf("%+v", rep)
	}
	if !strings.Contains(p.Read(".factory/intake/events.jsonl"), "intake.refused") {
		t.Fatal("no refusal event")
	}
}

func TestPullIsAPersonsCommandAndRunsHereWithoutAFactory(t *testing.T) {
	t.Parallel()
	p := testkit.New(t)
	p.Root = tree(standIns())
	p.Env["MACH_EXECUTION_ID"] = "x0123456789ab"
	p.Mach("pull").Refused("supervised")
	delete(p.Env, "MACH_EXECUTION_ID")
	var rep PullReport
	p.Mach("pull").OK().Into(&rep)
	if !rep.NothingToRun || rep.Factory["handed_over"] != false || !strings.Contains(strings.Join(rep.InWords, " "), "Nothing is ready") {
		t.Fatalf("%+v", rep)
	}
}

func TestCyclesAndTheProductManagersOrder(t *testing.T) {
	t.Parallel()
	cycles := findCycles(map[string][]string{"SLICE-003": {"SLICE-001"}, "SLICE-001": {"SLICE-002"}, "SLICE-002": {"SLICE-003"}, "SLICE-004": {}})
	if len(cycles) != 1 || !slices.Equal(cycles[0], []string{"SLICE-001", "SLICE-002", "SLICE-003"}) {
		t.Fatalf("%v", cycles)
	}
	entries := map[string]*Entry{
		"SLICE-001": {Definition: Definition{ReadyAt: "2026-01-02", Order: ptr(1), Epic: EpicRef{EpicID: ptr("EPIC-001")}}},
		"SLICE-002": {Definition: Definition{ReadyAt: "2026-01-01", Order: ptr(0), Epic: EpicRef{EpicID: ptr("EPIC-002")}}},
		"SLICE-003": {Definition: Definition{ReadyAt: "2026-01-03", Order: ptr(0), Epic: EpicRef{EpicID: ptr("EPIC-001")}}},
	}
	got := Order([]string{"SLICE-001", "SLICE-002", "SLICE-003"}, entries, nil)
	if !slices.Equal(got, []string{"SLICE-002", "SLICE-003", "SLICE-001"}) {
		t.Fatalf("%v", got)
	}
	if got := Order([]string{"SLICE-001", "SLICE-002", "SLICE-003"}, entries, []string{"SLICE-001"}); got[0] != "SLICE-001" {
		t.Fatalf("%v", got)
	}
}

func TestTheTicketsIntentKeepsTheRiskFloor(t *testing.T) {
	t.Parallel()
	why := "# Intent: X\n\n- **Slice:** SLICE-001 at specs\n- **Status:** Ready for approval\n\n## Risk\n\n- **Tier:** Low\n- **Reason:** Small.\n"
	got := cellIntent(why, "7", "SLICE-001: X", "Ada <ada@example.com>", "github")
	for _, want := range []string{"- **Ticket:** 7 (github)", "- **Mode:** Interactive (Product Studio, approved by Ada)", "- **Status:** Ready for contracts",
		"- **Tier:** Medium", "(Product proposed Low; product-sourced work is reviewed at Medium or above.)"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in\n%s", want, got)
		}
	}
}

func TestTheLockRefusesASecondWriterAndTakesOverAStaleOne(t *testing.T) {
	t.Parallel()
	p := testkit.New(t)
	l := open(t, p, standIns())
	host, _ := os.Hostname()
	holder, _ := json.Marshal(lockHolder{PID: os.Getpid(), Host: host, At: zstamp(p.Now()), Purpose: "dispatch"})
	p.Write(".factory/intake/lock", string(holder))
	if err := l.Locked("intake", func() error { return nil }); err == nil || !strings.Contains(err.Error(), "Another dispatch is running") {
		t.Fatalf("%v", err)
	}
	old, _ := json.Marshal(lockHolder{PID: os.Getpid(), Host: host, At: zstamp(p.Now().Add(-time.Hour)), Purpose: "dispatch"})
	p.Write(".factory/intake/lock", string(old))
	if err := l.Locked("intake", func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	if p.Exists(".factory/intake/lock") {
		t.Fatal("the lock was left behind")
	}
}
