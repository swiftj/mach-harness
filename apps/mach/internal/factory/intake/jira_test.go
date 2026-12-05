package intake

import (
	"encoding/json/v2"
	"path/filepath"
	"strings"
	"testing"

	"mach/internal/cli"
	"mach/internal/store"
	"mach/internal/testkit"
)

// 0.38.1's tests/test_jira.py::IntakeTest: intake checks a slice's Jira key again and writes it to the ledger and the ticket.
// The GitHub path's refusals (a malformed, an oversized, a changed or an added key) are the acceptance rules'
// decisions: internal/issues/rules TestASliceIssuesJiraKeyIsCheckedAgainstItsApproval.

// jiraFolder is readyFolder with slice.json's "jira" set to key (nil: no field).
func jiraFolder(t *testing.T, p *testkit.Project, slice string, key any) {
	t.Helper()
	readyFolder(t, p, slice, []string{})
	if key == nil {
		return
	}
	var record map[string]any
	if err := json.Unmarshal([]byte(p.Read("product/ready/"+slice+"/slice.json")), &record); err != nil {
		t.Fatal(err)
	}
	record["jira"] = key
	p.Record("product/ready/"+slice+"/slice.json", record)
}

// jiraDispatchNeeds are stand-ins for the intent station's open and finalize, as in the dispatch test.
func jiraDispatchNeeds(p *testkit.Project) *Needs {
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

func ledgerJira(t *testing.T, p *testkit.Project, slice string) any {
	t.Helper()
	var led struct {
		Slices map[string]map[string]any `json:"slices"`
	}
	if err := json.Unmarshal([]byte(p.Read(".factory/intake/ledger.json")), &led); err != nil {
		t.Fatal(err)
	}
	value, ok := led.Slices[slice]["jira"]
	if !ok {
		t.Fatalf("the ledger's %s has no jira field: %v", slice, led.Slices[slice])
	}
	return value
}

func ticketJira(t *testing.T, p *testkit.Project, ticket string) any {
	t.Helper()
	var cell struct {
		Product map[string]any `json:"product"`
	}
	if err := json.Unmarshal([]byte(p.Read(".factory/worktrees/"+ticket+"/cell.json")), &cell); err != nil {
		t.Fatal(err)
	}
	value, ok := cell.Product["jira"]
	if !ok {
		t.Fatalf("the ticket's product record has no jira field: %v", cell.Product)
	}
	return value
}

func TestAFoldersJiraKeyReachesTheLedgerAndTheTicketAndABadOneIsRefused(t *testing.T) {
	t.Parallel()
	p := testkit.New(t)
	jiraFolder(t, p, "SLICE-001", "ABC-7")
	jiraFolder(t, p, "SLICE-002", "abc-7; rm")
	p.Commit("Ready two slices")
	p.Root = tree(jiraDispatchNeeds(p))
	var rep Report
	p.Mach("product", "intake").OK().Into(&rep)
	if len(rep.Created) != 1 || rep.Created[0].SliceID != "SLICE-001" || len(rep.NotAccepted) != 1 ||
		!strings.Contains(rep.NotAccepted[0].Reason, "is not in Jira's form") {
		t.Fatalf("%+v", rep)
	}
	if strings.Contains(p.Read(".factory/intake/ledger.json"), "abc-7") {
		t.Fatal("the refused key reached the ledger")
	}
	if got := ledgerJira(t, p, "SLICE-001"); got != "ABC-7" {
		t.Fatalf("ledger jira %v", got)
	}
	p.Mach("product", "dispatch", "SLICE-001").OK()
	if got := ticketJira(t, p, *rep.Created[0].TicketID); got != "ABC-7" {
		t.Fatalf("ticket jira %v", got)
	}
}

func TestNoJiraKeyIsNullInTheLedgerAndTheTicket(t *testing.T) {
	t.Parallel()
	p := testkit.New(t)
	jiraFolder(t, p, "SLICE-001", nil)
	p.Commit("Ready")
	p.Root = tree(jiraDispatchNeeds(p))
	var rep Report
	p.Mach("product", "intake").OK().Into(&rep)
	p.Mach("product", "dispatch", "SLICE-001").OK()
	if got := ledgerJira(t, p, "SLICE-001"); got != nil {
		t.Fatalf("ledger jira %v", got)
	}
	if got := ticketJira(t, p, *rep.Created[0].TicketID); got != nil {
		t.Fatalf("ticket jira %v", got)
	}
}

func TestTheTicketNeverTakesAnUncheckedJiraKeyFromTheLedger(t *testing.T) {
	t.Parallel()
	p := testkit.New(t)
	jiraFolder(t, p, "SLICE-001", "ABC-12")
	p.Commit("Ready")
	p.Root = tree(jiraDispatchNeeds(p))
	var rep Report
	p.Mach("product", "intake").OK().Into(&rep)
	// A ledger edited by hand.
	var led map[string]any
	if err := json.Unmarshal([]byte(p.Read(".factory/intake/ledger.json")), &led); err != nil {
		t.Fatal(err)
	}
	led["slices"].(map[string]any)["SLICE-001"].(map[string]any)["jira"] = "<script>"
	p.Record(".factory/intake/ledger.json", led)
	p.Mach("product", "dispatch", "SLICE-001").OK()
	if got := ticketJira(t, p, *rep.Created[0].TicketID); got != nil {
		t.Fatalf("ticket jira %v", got)
	}
}
