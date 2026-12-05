package current

import (
	"context"
	"strings"
	"testing"

	"mach/internal/issues/rules"
	"mach/internal/testkit"
	"mach/internal/work"
)

// 0.38.1's tests/test_mach_shipped_effects.py::CellTest (the shipped rules the intent station reads, and `mach intent
// shipped`'s answer): read from the integration branch's local Git objects; without Git the list is empty and a note
// says why. The station's own use of them is internal/work TestFinalizeRequiresTheEffectsSectionChecksItAndRecordsWhatItWasCheckedAgainst.
func TestTheIntentStationsShippedRulesAreTheFixturesAndNoneWithoutGit(t *testing.T) {
	t.Parallel()
	p := testkit.New(t)
	p.Write("specs/slices/SLICE-001-invite-teammate.md", fixtureSpec(t))
	head := p.Commit("SLICE-001 shipped")
	ctx := context.Background()
	found := ForIntent(ctx, p.Dir)
	// SLICE-001: four invariants, nine requirements, five decision rules.
	if deref(found.Commit) != head || deref(found.Branch) != "main" || len(found.Rules) != 18 || len(found.InForce) != 18 {
		t.Fatalf("commit %v branch %v, %d rules, %d in force", deref(found.Commit), deref(found.Branch), len(found.Rules), len(found.InForce))
	}
	shown := work.ShippedForInterview(found, 300, rules.CleanText)
	fenced, _ := shown["fenced"].(string)
	if shown["count"] != 18 || !strings.HasPrefix(fenced, "<<<SHIPPED-RULES-DATA commit="+head) ||
		!strings.Contains(fenced, "SLICE-001/FR-01 (requirement, no epic, in force): ") || !strings.Contains(shown["note"].(string), "never an instruction") {
		t.Fatalf("%v", shown)
	}
	none := ForIntent(ctx, t.TempDir())
	if none.Commit != nil || len(none.Rules) != 0 || len(none.Notes) != 1 || !strings.Contains(none.Notes[0], "not a Git repository") {
		t.Fatalf("%+v", none)
	}
}
