package belt_test

import (
	"encoding/json/jsontext"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mach/internal/testkit"
	"mach/internal/work"
)

// From 0.38.1's tests/test_small_change_factory.py::AfterThePlanTest, the routing sheet's part (run.py next_step): a small change a
// plan showed is not small goes back to the interview with a person, and a Product Studio slice stops for the product
// manager's answer. The ticket is brought there by the intent station's own commands on the program's whole tree.

const smallSpecName = "SLICE-001-expired-invitation-message.md"

const smallIntent = "# Intent: Clearer expired invitation message\n\n- **Ticket:** LOCAL-001 (local)\n" +
	"- **Slice:** SLICE-001 at specs/slices/SLICE-001-expired-invitation-message.md\n- **Mode:** Interactive\n- **Status:** Ready for contracts\n\n" +
	"## Why\n\n- **Problem:** An invitee with an expired link does not know who to ask.\n- **Who it is for:** An invitee.\n" +
	"- **Success looks like:** The invitee asks the right person for a new invitation.\n\n## Goal ancestry\n\n- **Goal:** Not stated.\n" +
	"- **Epic:** Not stated.\n- **Ticket:** LOCAL-001: Clearer expired invitation message\n- **Slice:** SLICE-001: An expired link says who to ask.\n\n" +
	"## Constraints\n\n- None.\n\n## Risk\n\n- **Tier:** Low\n- **Reason:** It changes one message.\n\n## Deferred work\n\n- None.\n"

const highRiskPlan = "# Plan: SLICE-001: Clearer expired invitation message\n\n- **App type:** web\n- **Risk tier:** Low\n" +
	"- **Contracts:** None. This slice changes no boundary.\n- **ADRs:** None.\n\n## Contracts\n\n- None.\n\n## Tasks\n\n" +
	"- [ ] T01 [test] The expired link says who to ask — `tests/test_expired.py` (FR-01, INV-01, AC-01)\n" +
	"- [ ] T02 [impl] The message — `src/auth/login.py` (FR-01, INV-01)\n\n## File touch map\n\n| File | Change | Tasks |\n|------|--------|-------|\n" +
	"| `src/auth/login.py` | change | T02 |\n\n## Engineering decisions\n\n- None.\n"

// plannedHighRisk is LOCAL-001 groomed as a small change (from Product Studio when product), finalized, and planned to
// touch a file in a high-risk area, the plan not yet checked.
func plannedHighRisk(t *testing.T, product bool) *testkit.Project {
	t.Helper()
	p := on(t, testkit.New(t), needs())
	fixture := "../../testkit/fixtures/small-change/"
	baseline, err := os.ReadFile(fixture + "docs/adr/0000-test-project-baseline.md") // planning needs the baseline decisions on main
	if err != nil {
		t.Fatal(err)
	}
	p.Write("docs/adr/0000-test-project-baseline.md", string(baseline))
	p.Commit("The baseline decisions")
	spec, err := os.ReadFile(fixture + ".factory/worktrees/LOCAL-001/repo/specs/slices/" + smallSpecName)
	if err != nil {
		t.Fatal(err)
	}
	flags := []string{"intent", "open", "LOCAL-001"}
	if !product {
		flags = append(flags, "--small")
	}
	info := answer(p.Mach(flags...))
	p.Write(strings.TrimPrefix(filepath.Join(s(info, "specs_dir"), smallSpecName), p.Dir+string(filepath.Separator)), string(spec))
	p.Write(".factory/worktrees/LOCAL-001/intent.md", smallIntent)
	tk, err := work.At(p.Dir, "LOCAL-001", work.Env{Now: p.Now, Getenv: func(string) string { return "" }})
	if err != nil {
		t.Fatal(err)
	}
	update := func(change func(c *work.Cell)) {
		if _, err := tk.Update(func(c *work.Cell) error { change(c); return nil }); err != nil {
			t.Fatal(err)
		}
	}
	if product { // as intake leaves a slice from Product Studio: its kind before finalize, its product record after
		update(func(c *work.Cell) {
			c.Kind, c.Small = work.KindSmall, &work.Small{From: "product-studio", Change: "adjustment"}
		})
	}
	if got := answer(p.Mach("intent", "finalize", "LOCAL-001", "--spec", "specs/slices/"+smallSpecName, "--allow-open")); s(got, "status") != "READY" {
		t.Fatalf("%v", got)
	}
	if product {
		update(func(c *work.Cell) {
			c.Product = &work.Product{SliceID: "SLICE-001", Revision: jsontext.Value("1"), EpicID: work.Str("EPIC-001"), DependsOn: []string{}}
		})
	}
	p.Write(".factory/worktrees/LOCAL-001/plan.md", highRiskPlan)
	return p
}

func TestASmallChangeThePlanWidenedGoesBackToTheInterview(t *testing.T) {
	t.Parallel()
	p := plannedHighRisk(t, false)
	if got := answer(p.Mach("intent", "check-plan", "LOCAL-001")); s(got, "status") != "WIDENED" {
		t.Fatalf("%v", got)
	}
	if got := answer(p.Mach("next", "LOCAL-001")); s(got, "action") != "groom" {
		t.Fatalf("the interview does not carry on with a person: %v", got)
	}
	if got := answer(p.Mach("next", "LOCAL-001", "--headless")); s(got, "action") != "stop" || s(got, "needs") != "answers" {
		t.Fatalf("headless: %v", got)
	}
}

func TestASmallProductStudioSliceThePlanWidenedWaitsForTheProductManager(t *testing.T) {
	t.Parallel()
	p := plannedHighRisk(t, true)
	if got := answer(p.Mach("intent", "check-plan", "LOCAL-001")); s(got, "status") != "STOPPED" {
		t.Fatalf("%v", got)
	}
	if got := answer(p.Mach("next", "LOCAL-001", "--headless")); s(got, "action") != "stop" || s(got, "needs") != "product-answer" {
		t.Fatalf("%v", got)
	}
}
