package joined_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mach/internal/adr"
	"mach/internal/config"
	"mach/internal/issues"
	"mach/internal/issues/rules"
	"mach/internal/joined"
	"mach/internal/store"
	"mach/internal/testkit"
	"mach/internal/tree"
	"mach/internal/work"
)

// These run real commands through the whole command tree on 0.38.1's records: every need of the intent station is
// joined to its real package, as the program runs it.

func cellOf(t *testing.T, p *testkit.Project, id string) *work.Cell {
	t.Helper()
	tk, err := work.At(p.Dir, id, work.Env{Now: p.Now, Getenv: func(string) string { return "" }})
	if err != nil {
		t.Fatal(err)
	}
	c, err := tk.Cell()
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func answerOf(r *testkit.Ran) map[string]any {
	r.T.Helper()
	m := map[string]any{}
	r.OK().Into(&m)
	return m
}

const groomedPlan = "# Plan: SLICE-001\n\n- **App type:** cli\n- **Risk tier:** Medium\n- **Contracts:** None. This slice changes no boundary.\n" +
	"- **ADRs:** ADR-0000\n\n## Contracts\n\n- None.\n\n## Tasks\n\n- [ ] T01 [test] Invitation tests `tests/test_invite.py` (FR-01)\n" +
	"- [ ] T02 [impl] Invitation service `app/invite.py` (FR-01)\n\n## File touch map\n\n| File | Change | Tasks |\n|---|---|---|\n" +
	"| `app/invite.py` | create | T02 |\n\n## Engineering decisions\n\n- None.\n"

// From the groomed fixture, the spec check and the decision-record commands work end to end; the plan gate gets past
// the readiness of the spec and the baseline, and stops where the build station's plan reader is needed.
func TestGroomedTicketThroughTheIntentStation(t *testing.T) {
	t.Parallel()
	p := fixture(t, "groomed")

	v := answerOf(p.Mach("intent", "validate", "LOCAL-001", "--ready"))
	if v["status"] != "READY" || v["errors"] != float64(0) {
		t.Fatalf("the 0.38.1 spec does not pass the real validator: %v", v)
	}

	adrs := answerOf(p.Mach("intent", "adrs", "LOCAL-001"))
	index := adrs["index"].([]any)
	if len(index) != 1 || index[0].(map[string]any)["id"] != "ADR-0000" || index[0].(map[string]any)["binding"] != true {
		t.Fatalf("the baseline decision record is not read as binding: %v", adrs["index"])
	}

	drafted := answerOf(p.Mach("intent", "adr-draft", "LOCAL-001", "--title", "Keep invitations in a JSON file", "--applies-to", "path:app/**"))
	if drafted["id"] != "ADR-0001" {
		t.Fatalf("the next free number after the baseline: %v", drafted)
	}
	text := p.Read(filepath.Join(".factory/worktrees/LOCAL-001/repo", drafted["file"].(string)))
	if !strings.Contains(text, "status: proposed") || !strings.Contains(text, "  - path:app/**") {
		t.Fatalf("the draft:\n%s", text)
	}
	p.Mach("intent", "adr-draft", "LOCAL-001", "--title", "Keep invitations somewhere", "--applies-to", "path:").Refused("applies-to-invalid")

	stopped := answerOf(p.Mach("intent", "adr-conflict", "LOCAL-001", "--adr", "ADR-0000", "--reason", "The slice needs a small database to keep invitations between runs."))
	if stopped["status"] != "STOPPED" || cellOf(t, p, "LOCAL-001").ADRConflict == nil {
		t.Fatalf("%v", stopped)
	}
	p.Mach("intent", "adr-conflict", "LOCAL-001", "--adr", "ADR-0009", "--reason", "No such record exists on the main branch at all.").Refused("adr-missing")

	recorded := answerOf(p.Mach("intent", "adr-exception", "LOCAL-001", "--adr", "ADR-0000", "--by", "Dana Smith", "--reason", "A file is enough for this slice."))
	if recorded["conflict_cleared"] != true {
		t.Fatalf("%v", recorded)
	}
	cell := cellOf(t, p, "LOCAL-001")
	if cell.ADRConflict != nil || len(cell.ADRExceptions) != 1 || cell.ADRExceptions[0].ADR != "ADR-0000" || cell.ADRExceptions[0].Digest == "" {
		t.Fatalf("the exception in cell.json: %+v", cell.ADRExceptions)
	}

	claimed := answerOf(p.Mach("intent", "claim", "LOCAL-001", "plan"))
	if claimed["holder"] == nil || claimed["holder"] == "" {
		t.Fatalf("%v", claimed)
	}

	p.Mach("intent", "check-plan", "LOCAL-001").Refused("plan-missing")
	p.Write(".factory/worktrees/LOCAL-001/plan.md", groomedPlan)
	// The build station's real plan reader reads the plan: this one leaves most of the spec's IDs to no test task.
	msg, _ := p.Mach("intent", "check-plan", "LOCAL-001").Refused("plan-invalid")
	if !strings.Contains(msg, "given to no [test] task") {
		t.Fatalf("the plan was not read by the build station's reader: %s", msg)
	}
	p.Mach("intent", "shipped").OK() // the Factory's current-behaviour view

	// The spec on the ticket's branch changed after it was finalized: the plan gate says so before anything else.
	p.Write(".factory/worktrees/LOCAL-001/repo/specs/slices/SLICE-001-invite-teammate.md", "# changed\n")
	p.Mach("intent", "check-plan", "LOCAL-001").Refused("spec-changed")
}

// A project whose required decisions are not recorded never gets a plan checked: the real baseline rule stops it.
func TestThePlanGateNeedsTheBaseline(t *testing.T) {
	t.Parallel()
	p := fixture(t, "groomed")
	p.Git("rm", "-q", "docs/adr/0000-test-project-baseline.md")
	p.Commit("Remove the baseline")
	p.Write(".factory/worktrees/LOCAL-001/plan.md", groomedPlan)
	msg, _ := p.Mach("intent", "check-plan", "LOCAL-001").Refused("adr-baseline-missing")
	if !strings.Contains(msg, "language") {
		t.Fatalf("%s", msg)
	}
}

// From the stopped fixture (review escalated after its last round), a person's carry-on gives one more round and the
// ticket is built again; the intent station then shows it so.
func TestStoppedTicketCarriesOn(t *testing.T) {
	t.Parallel()
	p := fixture(t, "stopped")
	if got := cellOf(t, p, "LOCAL-001").Stage; got != work.Blocked {
		t.Fatalf("the fixture's stage: %s", got)
	}
	cfg, err := config.Load(p.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if work.MaxLoops(cfg) != 2 {
		t.Fatalf("review.max_loops from the fixture's settings: %d", work.MaxLoops(cfg))
	}
	tk, err := work.At(p.Dir, "LOCAL-001", work.Env{Now: p.Now, Getenv: func(string) string { return "" }})
	if err != nil {
		t.Fatal(err)
	}
	done, err := tk.CarryOn(cfg, work.CarryOnArgs{By: "Dana Smith", Guidance: "Keep the queue in R2 as the reviewers asked."})
	if err != nil {
		t.Fatal(err)
	}
	if done.Status != "CARRIED_ON" || done.MaxRounds != 3 {
		t.Fatalf("%+v", done)
	}
	status := answerOf(p.Mach("intent", "status", "LOCAL-001"))
	if status["stage"] != string(work.Built) {
		t.Fatalf("after the carry-on: %v", status["stage"])
	}
	// A second carry-on finds nothing stopped.
	if _, err := tk.CarryOn(cfg, work.CarryOnArgs{By: "Dana Smith"}); err == nil {
		t.Fatal("a ticket that is not stopped was carried on")
	}
}

// From the parked fixture, a person unparks the ticket through the intent station and it is back where it was.
func TestParkedTicketUnparks(t *testing.T) {
	t.Parallel()
	p := fixture(t, "parked")
	if !cellOf(t, p, "LOCAL-001").IsParked() {
		t.Fatal("the fixture's ticket is not parked")
	}
	if r := p.Mach("intent", "unpark", "LOCAL-001"); r.Code != 2 { // --by is required
		t.Fatalf("unpark without --by ended with %d", r.Code)
	}
	back := answerOf(p.Mach("intent", "unpark", "LOCAL-001", "--by", "Dana Smith"))
	if back["ticket_id"] != "LOCAL-001" {
		t.Fatalf("%v", back)
	}
	cell := cellOf(t, p, "LOCAL-001")
	if cell.IsParked() || cell.Stage != work.Building || len(cell.Parkings) == 0 || cell.Parkings[len(cell.Parkings)-1].Unparked == nil {
		t.Fatalf("after unpark: parked %v, stage %s, parkings %+v", cell.IsParked(), cell.Stage, cell.Parkings)
	}
	if again := answerOf(p.Mach("intent", "unpark", "LOCAL-001", "--by", "Dana Smith")); again["status"] != "NOT_PARKED" {
		t.Fatalf("a second unpark: %v", again)
	}
}

// The intent station's ticket command files through the ticket station: the next local number counts the 0.38.1
// ticket's folder and branch, and `mach ticket` reads and changes what it made.
func TestALocalTicketMadeByTheIntentStation(t *testing.T) {
	t.Parallel()
	p := fixture(t, "groomed")
	made := answerOf(p.Mach("intent", "ticket-new", "--title", "Clearer   expired invitation message", "--body", "Say when it expired.", "--label", "ux"))
	if made["ticket_id"] != "LOCAL-002" || made["provider"] != "local" {
		t.Fatalf("LOCAL-001 is taken by the ticket in flight: %v", made)
	}
	if path := made["path"].(string); path != issues.LocalPath(p.Dir, "LOCAL-002") {
		t.Fatalf("%s", path)
	}

	var viewed issues.Ticket
	p.Mach("ticket", "view", "LOCAL-002").OK().Into(&viewed)
	if viewed.Title != "Clearer expired invitation message" || !strings.Contains(viewed.Body, "Say when it expired.") ||
		len(viewed.Labels) != 1 || viewed.Labels[0] != "ux" || viewed.State != "open" {
		t.Fatalf("%+v", viewed)
	}

	p.Mach("ticket", "update", "LOCAL-002", "--state", "in_progress").OK()
	noted := answerOf(p.Mach("intent", "ticket-note", "LOCAL-002", "--label", "small", "--remove-label", "ux", "--comment", "Picked up."))
	if len(noted["changes"].([]any)) == 0 {
		t.Fatalf("%v", noted)
	}
	text := p.Read(".factory/tickets/LOCAL-002.md")
	for _, want := range []string{"state: in_progress", `labels: ["small"]`, "Picked up.", "## Activity Log"} {
		if !strings.Contains(text, want) {
			t.Errorf("the ticket lacks %q:\n%s", want, text)
		}
	}
	p.Mach("intent", "ticket-note", "LOCAL-002").Refused("nothing-to-record")
	p.Mach("intent", "ticket-note", "LOCAL-404", "--comment", "x").Refused("ticket-missing")

	again := answerOf(p.Mach("intent", "ticket-new", "--title", "Another"))
	if again["ticket_id"] != "LOCAL-003" {
		t.Fatalf("numbers are never reused: %v", again)
	}
}

// `mach slice check` reads a spec 0.38.1 wrote.
func TestSliceCheckOnAFixtureSpec(t *testing.T) {
	t.Parallel()
	p := fixture(t, "groomed")
	spec := p.Path(".factory/worktrees/LOCAL-001/repo/specs/slices/SLICE-001-invite-teammate.md")
	var check struct {
		Status string `json:"status"`
		Errors int    `json:"errors"`
		Model  struct {
			SliceID string `json:"slice_id"`
		} `json:"model"`
	}
	p.Mach("slice", "check", spec, "--ready", "--export").OK().Into(&check)
	if check.Status != "ready" || check.Errors != 0 || check.Model.SliceID != "SLICE-001" {
		t.Fatalf("%+v", check)
	}
	broken := p.Path("broken", "SLICE-009-broken.md")
	if err := os.MkdirAll(filepath.Dir(broken), 0o755); err != nil {
		t.Fatal(err)
	}
	p.Write("broken/SLICE-009-broken.md", "# SLICE-009: Broken\n")
	p.Mach("slice", "check", broken).Refused("slice-invalid")
}

// cell.json's decision-record parts are the adr package's types: a 0.38.1 planned ticket's are read whole, the plan's
// own proposals waiting for nobody.
func TestTheCellHoldsTheADRPackagesRecords(t *testing.T) {
	t.Parallel()
	p := testkit.Fixture(t, "planned")
	p.Root = tree.Root("test")
	cell := cellOf(t, p, "LOCAL-001")
	if cell.ADRs == nil || len(cell.ADRs.PlannedUnder) != 1 || cell.ADRs.PlannedUnder[0].ID != "ADR-0000" {
		t.Fatalf("%+v", cell.ADRs)
	}
	if got := adr.PendingAcceptance(*cell.ADRs, cell.ADRAcceptances); len(got) != 0 || len(cell.PendingAcceptance()) != 0 {
		t.Fatalf("%v", got)
	}
	var raw map[string]any
	if err := store.Read(p.Path(".factory/worktrees/LOCAL-001/cell.json"), &raw); err != nil || raw["adrs"] == nil {
		t.Fatal(err, raw)
	}
}

// The ticket station's secret scan is the build station's: a token in a finding's text is found by scan's shapes.
func TestTheTicketStationScansForSecretsWithScan(t *testing.T) {
	t.Parallel()
	found := issues.New().Needs.SecretsInLine("settings.py", `GITHUB = "ghp_`+strings.Repeat("A1b2", 9)+`"`)
	if len(found) == 0 || found[0].Kind == "" {
		t.Fatalf("no secret found: %+v", found)
	}
}

// An engineer's ticket opened through the intent station gets its real sparse working copy, and reads the product
// principles committed in the ready folder when GitHub has none; a folder whose digest does not match is not read.
// From tests/test_mach_product_principles.py EngineerPathTest (the folder and the none-readable cases).
func TestPrinciplesFromTheCommittedFolder(t *testing.T) {
	t.Parallel()
	p := testkit.New(t)
	p.Root = tree.Root("test")
	p.Env["ISSUE_PROVIDER"] = ""
	p.Env["MACH_EXECUTION_ID"] = ""
	opened := answerOf(p.Mach("intent", "open", "LOCAL-001", "--title", "Invite a teammate"))
	if opened["checkout"] != "worktree" || !p.Exists(".factory/worktrees/LOCAL-001/repo/README.md") {
		t.Fatalf("the working copy: %v", opened)
	}

	none := answerOf(p.Mach("intent", "principles", "LOCAL-001"))
	if none["principles"] != nil || !strings.Contains(none["note"].(string), "no Principles section") {
		t.Fatalf("%v", none)
	}

	items := []rules.Principle{{ID: "PP-01", Title: "Versions stay as published", Statement: "A published version MUST NOT be edited in place.",
		Reason: "Readers rely on what they saw.", Status: "active", Revision: 1}}
	p.Record(joined.FolderPrinciples, map[string]any{"schema_version": 1, "revision": 1, "sha256": rules.PrinciplesSHA256(items), "principles": items})
	p.Commit("Principles")
	read := answerOf(p.Mach("intent", "principles", "LOCAL-001"))
	shown := read["principles"].(map[string]any)
	if shown["source"] != "folder" || shown["revision"] != float64(1) || len(shown["active"].([]any)) != 1 {
		t.Fatalf("%v", read)
	}
	var kept struct {
		Source string `json:"source"`
		SHA256 string `json:"sha256"`
	}
	if err := store.Read(p.Path(".factory/worktrees/LOCAL-001/principles.json"), &kept); err != nil || kept.Source != "folder" || kept.SHA256 != rules.PrinciplesSHA256(items) {
		t.Fatalf("%+v %v", kept, err)
	}

	items[0].Statement = "A published version MAY be edited in place."
	p.Record(joined.FolderPrinciples, map[string]any{"schema_version": 1, "revision": 1, "sha256": rules.PrinciplesSHA256(items[:0]), "principles": items})
	p.Commit("Tampered")
	tampered := answerOf(p.Mach("intent", "principles", "LOCAL-001"))
	if tampered["principles"] != nil || !strings.Contains(fmt.Sprint(tampered["tried"]), "Folder: ") {
		t.Fatalf("%v", tampered)
	}
}
