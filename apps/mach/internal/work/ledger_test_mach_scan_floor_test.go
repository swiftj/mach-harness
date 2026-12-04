package work

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mach/internal/scan"
	"mach/internal/store"
)

// Written from 0.38.1 tests/test_mach_scan_floor.py GroomingTest: a security-scan ticket's risk floor, held when the
// intent station finalizes and when it checks the plan. The labels the ticket station files (tested with ingest-scan in
// internal/issues) are the source; here they are put in the ticket's inbox record as ingest-scan leaves them.

const scanSpec = "specs/slices/SLICE-001-invite-teammate.md"

func withTier(tier string) string {
	return strings.Replace(testIntent, "- **Tier:** Medium\n", "- **Tier:** "+tier+"\n", 1)
}

// finalizedAt grooms LOCAL-001 at tier with these labels and finalizes it; its answer.
func finalizedAt(t *testing.T, tier string, labels string) (map[string]any, *Ticket, func(string) map[string]any) {
	t.Helper()
	p := project(t)
	if labels != "" {
		p.Write(".factory/inbox/LOCAL-001.json", `{"id": "LOCAL-001", "labels": `+labels+`}`)
	}
	info := groom(t, p)
	intent := info["intent_path"].(string)
	again := func(tier string) map[string]any {
		t.Helper()
		if err := os.WriteFile(intent, []byte(withTier(tier)), 0o644); err != nil {
			t.Fatal(err)
		}
		return answerOf(p.Mach("intent", "finalize", "LOCAL-001", "--spec", scanSpec, "--no-commit"))
	}
	ready := again(tier)
	tk := ticket(t, p, "LOCAL-001")
	checkPlan := func(tier string) map[string]any {
		t.Helper()
		os.WriteFile(tk.Path("plan.md"), []byte(strings.Replace(testPlan, "**Risk tier:** Medium", "**Risk tier:** "+tier, 1)), 0o644)
		r := p.Mach("intent", "check-plan", "LOCAL-001")
		if r.Code != 0 {
			msg, _ := r.Refused("plan-invalid")
			return map[string]any{"refused": msg}
		}
		return answerOf(r)
	}
	return ready, tk, func(tier string) map[string]any {
		if strings.HasPrefix(tier, "plan:") {
			return checkPlan(strings.TrimPrefix(tier, "plan:"))
		}
		return again(tier)
	}
}

func floorOf(m map[string]any) map[string]any { f, _ := m["risk_floor"].(map[string]any); return f }

func TestAScanTicketGroomedLowIsRaisedToMediumAndAPlanCannotLowerIt(t *testing.T) {
	t.Parallel()
	ready, tk, then := finalizedAt(t, "Low", `["security-scan", "risk-medium"]`)
	floor := map[string]any{"from": "Low", "to": "Medium", "why": scan.FloorWhy["Medium"]}
	if ready["status"] != "READY" || ready["risk"] != "Medium" || !sameMap(floorOf(ready), floor) {
		t.Fatalf("%v", ready)
	}
	cell := cellOf(t, tk)
	if Val(cell.Risk) != "Medium" || cell.RiskFloor == nil || cell.RiskFloor.From != "Low" || cell.RiskFloor.To != "Medium" || cell.RiskFloor.Why != scan.FloorWhy["Medium"] {
		t.Fatalf("%v %+v", Val(cell.Risk), cell.RiskFloor)
	}
	var export struct {
		Risk string `json:"risk"`
	}
	if err := store.Read(tk.Path("spec.json"), &export); err != nil || export.Risk != "Medium" {
		t.Errorf("spec.json risk %q (%v)", export.Risk, err)
	}
	if msg, _ := then("plan:Low")["refused"].(string); !strings.Contains(msg, "never lower it") {
		t.Errorf("a plan may raise the tier, never lower it: %q", msg)
	}
	if got := then("plan:Medium"); got["status"] != "PLANNED" {
		t.Errorf("%v", got)
	}
}

func TestRiskHighHoldsAScanTicketAtHigh(t *testing.T) {
	t.Parallel()
	ready, tk, then := finalizedAt(t, "Medium", `["security-scan", "risk-high"]`)
	if ready["risk"] != "High" || cellOf(t, tk).RiskFloor == nil || cellOf(t, tk).RiskFloor.From != "Medium" {
		t.Fatalf("%v", ready)
	}
	if _, refused := then("plan:Medium")["refused"]; !refused {
		t.Error("a Medium plan is refused")
	}
}

func TestATierAtOrAboveTheFloorIsKeptAndAnOldRecordIsDropped(t *testing.T) {
	t.Parallel()
	_, tk, then := finalizedAt(t, "Low", `["security-scan", "risk-medium"]`)
	if cellOf(t, tk).RiskFloor == nil {
		t.Fatal("no floor recorded")
	}
	ready := then("High")
	if ready["risk"] != "High" || ready["risk_floor"] != nil || cellOf(t, tk).RiskFloor != nil {
		t.Fatalf("grooming may raise the tier, and the record goes once grooming reaches the floor: %v %+v", ready, cellOf(t, tk).RiskFloor)
	}
}

func TestOtherTicketsKeepTheirTier(t *testing.T) {
	t.Parallel()
	ready, tk, _ := finalizedAt(t, "Low", `["bug", "risk-high"]`)
	if ready["risk"] != "Low" || ready["risk_floor"] != nil || cellOf(t, tk).RiskFloor != nil {
		t.Fatalf("%v", ready)
	}
}

func TestAnotherFloorRecordIsLeftAlone(t *testing.T) {
	t.Parallel()
	_, tk, then := finalizedAt(t, "Medium", "")
	monitoring := RiskFloor{From: "Low", To: "Medium", Why: "monitoring requests are never reviewed below Medium"}
	if _, err := tk.Update(func(c *Cell) error { c.RiskFloor = &monitoring; return nil }); err != nil {
		t.Fatal(err)
	}
	if err := store.WriteFile(filepath.Join(store.In(tk.Project).Factory(), "inbox", "LOCAL-001.json"), []byte(`{"id": "LOCAL-001", "labels": ["security-scan"]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	then("Medium")
	if f := cellOf(t, tk).RiskFloor; f == nil || f.Why != monitoring.Why {
		t.Fatalf("%+v", f)
	}
}

func sameMap(a, b map[string]any) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}
