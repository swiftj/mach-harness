package intake

import (
	"encoding/json/v2"
	"path/filepath"
	"strings"
	"testing"

	"mach/internal/cli"
	"mach/internal/factory/intake/specs"
	"mach/internal/store"
	"mach/internal/testkit"
)

func TestDispatchOpensTheTicketAtSpecReadyAndSaysWorkScheduled(t *testing.T) {
	t.Parallel()
	p := testkit.New(t)
	readyFolder(t, p, "SLICE-001", []string{})
	p.Commit("Ready")
	n := standIns()
	var finalized []string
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
		finalized = append(finalized, spec)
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
	var res DispatchResult
	p.Mach("product", "dispatch", "SLICE-001").OK().Into(&res)
	if len(res.Dispatched) != 1 || res.Dispatched[0].Stage != "spec-ready" || len(finalized) != 1 {
		t.Fatalf("%+v", res)
	}
	spec := p.Read(".factory/worktrees/" + ticket + "/repo/" + finalized[0])
	if !strings.Contains(spec, "> Epic: Team membership (EPIC-001). Slice issue: none.") ||
		specs.SpecSHA256(spec) != specs.TextSHA(fixtureText(t, "SLICE-001", "spec.md")) {
		t.Fatalf("%s", spec)
	}
	if !strings.Contains(p.Read(".factory/worktrees/"+ticket+"/intent.md"), "- **Ticket:** "+ticket+" (local)") {
		t.Fatal("intent.md")
	}
	var cell map[string]any
	_ = json.Unmarshal([]byte(p.Read(".factory/worktrees/"+ticket+"/cell.json")), &cell)
	product, _ := cell["product"].(map[string]any)
	if product["slice_id"] != "SLICE-001" || product["source"] != "folder" {
		t.Fatalf("%v", cell["product"])
	}
	if !strings.Contains(p.Read(".factory/intake/events.jsonl"), `"type":"work.scheduled"`) {
		t.Fatal("no work.scheduled event")
	}
	var again DispatchResult
	p.Mach("product", "dispatch", "SLICE-001").OK().Into(&again)
	if len(again.Dispatched) != 1 || !again.Dispatched[0].AlreadyDispatched {
		t.Fatalf("%+v", again)
	}
}
