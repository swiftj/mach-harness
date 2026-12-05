package intake

import (
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"mach/internal/cli"
	"mach/internal/factory/intake/schedule"
	"mach/internal/factory/intake/specs"
	"mach/internal/store"
	"mach/internal/testkit"
	"mach/internal/work"
)

// From 0.38.1's tests/test_never_blocked.py: work the Factory picks by itself leaves a claimed ticket alone and says how a
// person takes it; a person's schedule of tickets they named starts a claimed one with a warning.

// claimedBy writes claim.json for another worker's fresh claim on the ticket's step, at its stage now.
func claimedBy(t *testing.T, p *testkit.Project, ticket, step string) {
	t.Helper()
	var cell struct {
		Stage string `json:"stage"`
	}
	if err := store.Read(p.Path(".factory", "worktrees", ticket, "cell.json"), &cell); err != nil {
		t.Fatal(err)
	}
	at := store.Stamp(p.Now())
	p.Record(".factory/worktrees/"+ticket+"/claim.json", map[string]any{"step": step, "stage": cell.Stage, "holder": work.NewHolder(),
		"at": at, "renewed_at": at})
}

// OneTicketTest E4: without --named the schedule holds a claimed ticket; with it the run starts it and says it takes it
// over; inside a supervised execution --named is refused and the ticket stays held.
func TestAPersonsScheduleStartsAClaimedTicketAndTheFactorysHoldsIt(t *testing.T) {
	t.Parallel()
	p := testkit.Fixture(t, "planned")
	p.Root = tree(standIns())
	p.Env["MACH_EXECUTION_ID"] = ""
	claimedBy(t, p, "LOCAL-001", "build")
	mine := work.NewHolder()
	var held schedule.Report
	p.Mach("schedule", "LOCAL-001", "--holder", mine).OK().Into(&held)
	if len(held.Start) != 0 || len(held.Held) != 1 || held.Held[0].Rule != "claimed" || !strings.Contains(held.Held[0].Why, "naming the ticket (/mach LOCAL-001) takes it over") {
		t.Fatalf("without --named: %+v", held)
	}
	var named schedule.Report
	p.Mach("schedule", "LOCAL-001", "--holder", mine, "--named").OK().Into(&named)
	if len(named.Start) != 1 || named.Start[0].TicketID != "LOCAL-001" || len(named.Warnings) == 0 ||
		!strings.Contains(named.Warnings[0], "This run takes it over when it starts LOCAL-001") || named.WorkflowArgs["named"] != true {
		t.Fatalf("--named: %+v", named)
	}
	p.Env["MACH_EXECUTION_ID"] = "x0123456789ab"
	p.Mach("schedule", "LOCAL-001", "--holder", mine, "--named").Refused("supervised")
	var supervised schedule.Report
	p.Mach("schedule", "LOCAL-001", "--holder", mine).OK().Into(&supervised)
	if len(supervised.Held) != 1 || supervised.Held[0].Rule != "claimed" {
		t.Fatalf("supervised: %+v", supervised)
	}
}

// PullTest E5: the pull's own choice leaves a ticket another worker has alone, and says how a person takes it: by naming it.
func TestThePullLeavesAClaimedTicketAndSaysHowToTakeIt(t *testing.T) {
	t.Parallel()
	p := testkit.New(t)
	readyFolder(t, p, "SLICE-001", []string{})
	p.Commit("Ready")
	n := standIns()
	n.OpenTicket = func(c *cli.Call, ticket, title, branch string) (string, string, error) {
		dir := store.In(c.Project).Ticket(ticket)
		if !isFile(filepath.Join(dir, "cell.json")) {
			p.Record(".factory/worktrees/"+ticket+"/cell.json", map[string]any{"ticket_id": ticket, "title": title, "mode": "interactive", "stage": "interview",
				"isolation": "worktree", "branch": "feature/" + ticket, "slice_id": nil, "spec_path": nil, "risk": "Medium", "app_type": nil,
				"contracts": []string{}, "created_at": "2026-12-04T09:00:00+00:00"})
		}
		return filepath.Join(dir, "repo"), filepath.Join(dir, "intent.md"), nil
	}
	n.Finalize = func(c *cli.Call, ticket, spec, from string) error {
		path := store.In(c.Project).Ticket(ticket, "cell.json")
		var cell map[string]any
		_ = store.Read(path, &cell)
		cell["stage"] = "spec-ready"
		return store.Write(path, cell)
	}
	p.Root = tree(n)
	var rep Report
	p.Mach("product", "intake").OK().Into(&rep)
	ticket := *rep.Created[0].TicketID
	p.Mach("product", "dispatch", "SLICE-001").OK()
	claimedBy(t, p, ticket, "plan")
	var pulled PullReport
	p.Mach("pull").OK().Into(&pulled)
	var wait *Wait
	for i := range pulled.Waits {
		if w := pulled.Waits[i]; w.SliceID != nil && *w.SliceID == "SLICE-001" {
			wait = &pulled.Waits[i]
		}
	}
	if wait == nil || wait.Rule != "claimed" || !strings.Contains(wait.Then, "say /mach ") || !strings.Contains(wait.Then, "and MACH takes it over") {
		t.Fatalf("%+v", pulled)
	}
	for _, s := range pulled.StartNow {
		if s.TicketID != nil && *s.TicketID == ticket {
			t.Fatalf("the pull took the claimed ticket: %+v", pulled.StartNow)
		}
	}
}

// MeetingPointTest E9: two specs under one number on main (a Studio slice landed beside another spec that carries its
// number): intake still finds the slice it follows by its own approved text.
func TestTwoSpecsUnderOneNumberOnMainAreFoundByTheirOwnText(t *testing.T) {
	t.Parallel()
	p := testkit.New(t)
	spec := fixtureText(t, "SLICE-001", "spec.md")
	p.Write("specs/slices/SLICE-001-something-else.md", "# SLICE-001: Something else\n\nAnother slice.\n")
	p.Write("specs/slices/SLICE-001-invite-a-teammate.md", spec)
	p.Commit("Two specs under one number")
	found, err := specs.AlreadyLanded(t.Context(), p.Dir, "SLICE-001", specs.TextSHA(spec), []string{"refs/heads/main"})
	if err != nil || found == nil || found.Path != "specs/slices/SLICE-001-invite-a-teammate.md" {
		t.Fatalf("%+v %v", found, err)
	}
}

// dispatchNeeds are the intent station's open and finalize, as stand-ins that write cell.json.
func dispatchNeeds(p *testkit.Project) *Needs {
	n := standIns()
	n.OpenTicket = func(c *cli.Call, ticket, title, branch string) (string, string, error) {
		dir := store.In(c.Project).Ticket(ticket)
		if !isFile(filepath.Join(dir, "cell.json")) {
			p.Record(".factory/worktrees/"+ticket+"/cell.json", map[string]any{"ticket_id": ticket, "title": title, "mode": "interactive", "stage": "interview",
				"isolation": "worktree", "branch": "feature/" + ticket, "slice_id": nil, "spec_path": nil, "risk": "Medium", "app_type": nil,
				"contracts": []string{}, "created_at": "2026-12-04T09:00:00+00:00"})
		}
		return filepath.Join(dir, "repo"), filepath.Join(dir, "intent.md"), nil
	}
	n.Finalize = func(c *cli.Call, ticket, spec, from string) error {
		path := store.In(c.Project).Ticket(ticket, "cell.json")
		var cell map[string]any
		_ = store.Read(path, &cell)
		cell["stage"] = "spec-ready"
		return store.Write(path, cell)
	}
	return n
}

// OtherFactoryTest E6: for a person, an unmerged dependency and the project's ceiling are warnings, and the dependent
// ticket keeps that it was started early, so a failure later says so.
func TestAnUnmergedDependencyAndTheCeilingAreWarningsForAPerson(t *testing.T) {
	t.Parallel()
	p := testkit.New(t)
	p.Record(".factory/config.json", map[string]any{"factory": map[string]any{"max_parallel": 1}})
	readyFolder(t, p, "SLICE-001", []string{})
	readyFolder(t, p, "SLICE-002", []string{"SLICE-001"})
	p.Commit("Ready two slices")
	p.Root = tree(dispatchNeeds(p))
	p.Mach("product", "intake").OK()
	var plain DispatchResult
	p.Mach("product", "dispatch", "SLICE-002").OK().Into(&plain)
	if len(plain.Tickets) != 0 {
		t.Fatalf("the Factory's rule dispatched a blocked slice: %+v", plain)
	}
	var done DispatchResult
	p.Mach("product", "dispatch", "SLICE-001", "SLICE-002", "--by-person").OK().Into(&done)
	if len(done.Tickets) != 2 {
		t.Fatalf("%+v", done)
	}
	said := strings.Join(done.Warnings, " ")
	for _, want := range []string{"SLICE-002 depends on", "which is not merged yet: its build may fail", "SLICE-002 is one more than the 1 at once this project's settings allow."} {
		if !strings.Contains(said, want) {
			t.Errorf("no %q in %q", want, said)
		}
	}
	var dependent struct {
		StartedBefore []string `json:"started_before"`
	}
	if err := store.Read(p.Path(".factory", "worktrees", done.Tickets[1], "cell.json"), &dependent); err != nil || len(dependent.StartedBefore) != 1 {
		t.Fatalf("%+v %v", dependent, err)
	}
}

// OtherFactoryTest E6: a slice a person names that is not taken in yet is taken in first, and they are told.
func TestASliceNotTakenInYetIsTakenInFirst(t *testing.T) {
	t.Parallel()
	p := testkit.New(t)
	readyFolder(t, p, "SLICE-001", []string{})
	p.Commit("Ready")
	p.Root = tree(dispatchNeeds(p))
	p.Env["MACH_EXECUTION_ID"] = "x0123456789ab" // a supervised execution never takes a slice over
	p.Mach("product", "dispatch", "SLICE-001", "--by-person").Refused("supervised")
	p.Env["MACH_EXECUTION_ID"] = ""
	var done DispatchResult
	p.Mach("product", "dispatch", "SLICE-001", "--by-person").OK().Into(&done)
	if len(done.Tickets) != 1 || len(done.Warnings) == 0 || !strings.Contains(done.Warnings[0], "MACH took in what is marked ready first") {
		t.Fatalf("%+v", done)
	}
}

// OtherFactoryTest E6: the words for a slice another machine's Factory builds name how an engineer takes it, and say
// it was taken over without sending anyone to ask; a taken-over copy gets a branch of its own, another name when that
// branch is already on origin, and that branch's commits count as the slice's activity.
func TestASliceAnotherFactoryBuildsIsTakenOnItsOwnBranch(t *testing.T) {
	t.Parallel()
	issue := 7
	if got := takeItWords("SLICE-001", &issue); got != "An engineer who names it builds it here as well: /mach 7, or product dispatch SLICE-001 --by-person." {
		t.Fatal(got)
	}
	login, since := "erin-eng", "2026-12-04T09:00:00Z"
	warned := heldWarning("SLICE-001", &Holder{Login: &login, Since: &since})
	if !strings.HasPrefix(warned, "@erin-eng's Factory has been building SLICE-001 since") || strings.Contains(strings.ToLower(warned), "ask") {
		t.Fatal(warned)
	}
	p := testkit.New(t)
	l := open(t, p, standIns())
	ticket := "7"
	e := &Entry{SliceID: "SLICE-001", TicketID: &ticket, Claim: &Claim{Login: &login}}
	if got := l.ownBranch(e); got != "feature/7-erin-eng" {
		t.Fatal(got)
	}
	if l.branchActiveAt(7) != "" {
		t.Fatal("activity with no branch")
	}
	p.Git("update-ref", "refs/remotes/origin/feature/7-erin-eng", "HEAD")
	if !regexp.MustCompile(`^feature/7-erin-eng-f[0-9a-f]{6}$`).MatchString(l.ownBranch(e)) {
		t.Fatal(l.ownBranch(e))
	}
	if l.branchActiveAt(7) == "" {
		t.Fatal("the taken-over copy's branch does not count as activity")
	}
}
