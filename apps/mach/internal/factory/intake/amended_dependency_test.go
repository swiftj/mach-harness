package intake

import (
	"context"
	"encoding/json/v2"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"mach/internal/cli"
	"mach/internal/store"
	"mach/internal/testkit"
)

// From 0.38.1's tests/test_amended_dependency.py (AmendedDependencyTest, MergedOnTheRemoteOnlyTest) and
// 0.38.1's tests/test_merge_overlap.py IntakeDependsTest: intake's plan reads the dependencies a person's amendment added from the
// ticket's cell, says where each came from, and holds the slice for it without asking a person; where a slice stands is
// read on the local main or on a newer commit the routing sheet gives; and dispatch records what the slice depends on.

// lineNeeds are the intent station's open and finalize as stand-ins (as in dispatch_test.go), and the routing sheet's
// next step: a ticket in steps stops as given, any other builds.
func lineNeeds(p *testkit.Project, steps map[string]Step) *Needs {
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
	n.NextStep = func(_ context.Context, _, ticket string, _ bool) Step {
		if s, ok := steps[ticket]; ok {
			return s
		}
		return Step{Action: "build", Stage: "planned"}
	}
	return n
}

// taken is a project whose ready slices were taken in, and those named dispatched: the ticket of each slice.
func amdTaken(t *testing.T, steps map[string]Step, ready map[string][]string, dispatch ...string) (*testkit.Project, *Needs, map[string]string) {
	t.Helper()
	p := testkit.New(t)
	for slice, deps := range ready {
		readyFolder(t, p, slice, deps)
	}
	p.Commit("Ready")
	n := lineNeeds(p, steps)
	p.Root = tree(n)
	var rep Report
	p.Mach("product", "intake").OK().Into(&rep)
	tickets := map[string]string{}
	for _, c := range rep.Created {
		tickets[c.SliceID] = *c.TicketID
	}
	if len(dispatch) > 0 {
		var res DispatchResult
		p.Mach(append([]string{"product", "dispatch"}, dispatch...)...).OK().Into(&res)
		if len(res.Dispatched) != len(dispatch) {
			t.Fatalf("%+v", res)
		}
	}
	return p, n, tickets
}

// editCell changes fields of a ticket's cell.json.
func editCell(t *testing.T, p *testkit.Project, ticket string, change func(m map[string]any)) {
	t.Helper()
	path := ".factory/worktrees/" + ticket + "/cell.json"
	m := map[string]any{}
	if p.Exists(path) {
		if err := json.Unmarshal([]byte(p.Read(path)), &m); err != nil {
			t.Fatal(err)
		}
	}
	change(m)
	p.Record(path, m)
}

// amend records amendment 1 by who on the slice's ticket, adding depends.
func amend(t *testing.T, p *testkit.Project, ticket, slice, who string, depends ...string) {
	t.Helper()
	editCell(t, p, ticket, func(m map[string]any) {
		product, _ := m["product"].(map[string]any)
		if product == nil {
			product = map[string]any{"slice_id": slice, "revision": 1}
			m["product"] = product
		}
		m["amendments"] = []any{map[string]any{"n": 1, "by": who, "at": "2026-12-04T09:30:00+00:00", "decided_at": "2026-12-04T09:00:00+00:00",
			"words": "Build the dependency first, don't stall.", "summary": "Built after another slice.", "drafted_by": "the contract engineer",
			"base_revision": product["revision"], "recorded_by": "terminal", "question": nil, "depends_added": depends, "from_sha256": "", "to_sha256": "",
			"commit": nil, "diff": "", "ids_removed": []string{}, "ids_added": []string{}, "moved": []any{}, "effects_added": []string{}, "told": nil, "undone": nil}}
	})
}

func depOn(r *Row, slice string) *DepState {
	for i, d := range r.DependsOn {
		if deref(d.SliceID) == slice {
			return &r.DependsOn[i]
		}
	}
	return nil
}

func amdPlanOf(t *testing.T, p *testkit.Project, n *Needs) *Plan {
	t.Helper()
	plan, err := open(t, p, n).Plan(nil)
	if err != nil {
		t.Fatal(err)
	}
	return plan
}

func TestThePlanHoldsASliceForADependencyItsAmendmentAddedAndSaysWhereItCameFrom(t *testing.T) {
	t.Parallel()
	steps := map[string]Step{}
	p, n, tickets := amdTaken(t, steps, map[string][]string{"SLICE-004": {}, "SLICE-005": {}, "SLICE-006": {}}, "SLICE-004", "SLICE-005", "SLICE-006")
	fifth := tickets["SLICE-005"]
	amend(t, p, fifth, "SLICE-005", "Erin Eng", "SLICE-004")
	steps[fifth] = Step{Action: "stop", Stop: true, Needs: "dependency", Stage: "planned",
		Reason: "SLICE-005 depends on SLICE-004, which is not merged yet: SLICE-004 is being built (added by amendment 1, decided by Erin Eng)."}

	plan := amdPlanOf(t, p, n)
	row := plan.Row("SLICE-005")
	added := depOn(row, "SLICE-004")
	if added == nil || added.From != "added by amendment 1, decided by Erin Eng" || added.Integrated {
		t.Fatalf("%+v", row.DependsOn)
	}
	if row.NeedsPerson || !row.WaitsForDependency || slices.Contains(plan.NeedsPerson, "SLICE-005") {
		t.Fatalf("%+v", row)
	}
	for _, r := range plan.Runnable {
		if deref(r.TicketID) == fifth {
			t.Fatal("the waiting ticket is runnable")
		}
	}
	sixth := plan.Row("SLICE-006")
	if len(sixth.Warnings) != 0 {
		t.Error(sixth.Warnings)
	}
	for _, d := range sixth.DependsOn {
		if d.From != "" {
			t.Errorf("a ticket with no amendment has a dependency from one: %+v", d)
		}
	}

	// SLICE-004 parked: the row says so.
	editCell(t, p, tickets["SLICE-004"], func(m map[string]any) {
		m["parked"] = map[string]any{"by": "Erin Eng", "at": "2026-12-04T10:00:00+00:00", "why": "Waits for the billing team.", "via": "terminal",
			"stage": m["stage"], "needs": nil}
	})
	if d := depOn(amdPlanOf(t, p, n).Row("SLICE-005"), "SLICE-004"); d.State != "parked" {
		t.Fatalf("%+v", d)
	}
	if st := open(t, p, n).DependencyStanding([]string{"SLICE-004"}, "")["SLICE-004"]; st.Parked == nil || st.Integrated || !st.Known {
		t.Fatalf("%+v", st)
	}

	// SLICE-004 merged: the dependency is integrated.
	head := strings.TrimSpace(p.Git("rev-parse", "HEAD"))
	editCell(t, p, tickets["SLICE-004"], func(m map[string]any) {
		delete(m, "parked")
		m["stage"] = "merged"
		m["merged"] = map[string]any{"commit": head, "at": "2026-12-04T11:00:00+00:00", "method": "merge", "landed_commit": head}
	})
	if d := depOn(amdPlanOf(t, p, n).Row("SLICE-005"), "SLICE-004"); !d.Integrated {
		t.Fatalf("%+v", d)
	}
	if st := open(t, p, n).DependencyStanding([]string{"SLICE-004"}, "")["SLICE-004"]; !st.Integrated {
		t.Fatalf("%+v", st)
	}
}

func TestASliceTheLedgerDoesNotKnowIsAWarningOnTheRowNeverADeadEnd(t *testing.T) {
	t.Parallel()
	p, n, tickets := amdTaken(t, map[string]Step{}, map[string][]string{"SLICE-004": {}, "SLICE-005": {}}, "SLICE-004", "SLICE-005")
	amend(t, p, tickets["SLICE-005"], "SLICE-005", "Erin Eng", "SLICE-099")
	row := amdPlanOf(t, p, n).Row("SLICE-005")
	d := depOn(row, "SLICE-099")
	if d == nil || !d.Unknown || len(row.Warnings) == 0 ||
		!strings.Contains(row.Warnings[0], "SLICE-099, added by amendment 1, decided by Erin Eng, is a slice this Factory has not taken in") {
		t.Fatalf("%+v %v", d, row.Warnings)
	}
	if st := open(t, p, n).DependencyStanding([]string{"SLICE-099"}, "")["SLICE-099"]; st.Known {
		t.Fatalf("%+v", st)
	}
}

func TestASliceNotYetDispatchedWaitsForADependencyItsAmendmentsAdded(t *testing.T) {
	t.Parallel()
	p, n, tickets := amdTaken(t, map[string]Step{}, map[string][]string{"SLICE-004": {}, "SLICE-005": {}})
	// SLICE-005's ticket was opened, and its dispatch cut short, with an amendment that stands.
	editCell(t, p, tickets["SLICE-005"], func(m map[string]any) {
		m["ticket_id"], m["stage"], m["risk"] = tickets["SLICE-005"], "interview", "Medium"
	})
	amend(t, p, tickets["SLICE-005"], "SLICE-005", "Dana Smith", "SLICE-004")
	plan := amdPlanOf(t, p, n)
	row := plan.Row("SLICE-005")
	if !slices.Equal(plan.Dispatchable, []string{"SLICE-004"}) || row.State != "blocked" ||
		!slices.Contains(row.Reasons, "It waits for SLICE-004 to be merged (now queued). It was added by amendment 1, decided by Dana Smith.") {
		t.Fatalf("%v %s %v", plan.Dispatchable, row.State, row.Reasons)
	}
}

func TestWhereADependencyStandsIsReadOnTheCommitTheRoutingSheetGives(t *testing.T) {
	t.Parallel()
	p, n, tickets := amdTaken(t, map[string]Step{}, map[string][]string{"SLICE-004": {}}, "SLICE-004")
	// SLICE-004's merge landed on the remote's main only: the local main does not hold it.
	local := strings.TrimSpace(p.Git("rev-parse", "HEAD"))
	p.Git("checkout", "-q", "-b", "remote-main")
	p.Write("seats.txt", "SLICE-004\n")
	p.Git("add", "-A")
	p.Git("commit", "-q", "-m", "Merge SLICE-004")
	remote := strings.TrimSpace(p.Git("rev-parse", "HEAD"))
	p.Git("checkout", "-q", "main")
	editCell(t, p, tickets["SLICE-004"], func(m map[string]any) {
		m["stage"] = "merged"
		m["merged"] = map[string]any{"commit": remote, "at": "2026-12-04T11:00:00+00:00", "method": "pr", "landed_commit": remote}
	})
	l := open(t, p, n)
	if l.DependencyStanding([]string{"SLICE-004"}, "")["SLICE-004"].Integrated {
		t.Fatal("merged on the local main, which does not hold it")
	}
	if !l.DependencyStanding([]string{"SLICE-004"}, remote)["SLICE-004"].Integrated {
		t.Fatal("not merged on the newer commit that holds it")
	}
	if strings.TrimSpace(p.Git("rev-parse", "main")) != local {
		t.Fatal("main moved")
	}
}

// IntakeDependsTest: dispatch records, in the ticket's product, the slices this one depends on, an issue resolved to its
// slice.
func TestDispatchRecordsTheSlicesThisOneDependsOn(t *testing.T) {
	t.Parallel()
	p, _, tickets := amdTaken(t, map[string]Step{}, map[string][]string{"SLICE-001": {}, "SLICE-002": {"SLICE-001"}}, "SLICE-001")
	productOf := func(ticket string) []string {
		var cell struct {
			Product struct {
				DependsOn []string `json:"depends_on"`
			} `json:"product"`
		}
		if err := json.Unmarshal([]byte(p.Read(".factory/worktrees/"+ticket+"/cell.json")), &cell); err != nil {
			t.Fatal(err)
		}
		return cell.Product.DependsOn
	}
	if got := productOf(tickets["SLICE-001"]); got == nil || len(got) != 0 {
		t.Fatalf("%v", got)
	}
	head := strings.TrimSpace(p.Git("rev-parse", "HEAD"))
	editCell(t, p, tickets["SLICE-001"], func(m map[string]any) {
		m["stage"] = "merged"
		m["merged"] = map[string]any{"commit": head, "at": "2026-12-04T11:00:00+00:00", "method": "merge", "landed_commit": head}
	})
	var res DispatchResult
	p.Mach("product", "dispatch", "SLICE-002").OK().Into(&res)
	if got := productOf(tickets["SLICE-002"]); !slices.Equal(got, []string{"SLICE-001"}) {
		t.Fatalf("%v", got)
	}

	// A dependency named by its issue is recorded as its slice: in the 0.38.1 fixture SLICE-002 depends on issue 2.
	q := testkit.Fixture(t, "waiting-on-dependency")
	l := open(t, q, standIns())
	led := l.Read()
	if got := l.provenance(led, led.Slices["SLICE-002"])["depends_on"]; !slices.Equal(got.([]string), []string{"SLICE-001"}) {
		t.Fatalf("%v", got)
	}
}
