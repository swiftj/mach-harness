package studio

import (
	"context"
	"encoding/json/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mach/internal/cli"
	"mach/internal/gitx"
	"mach/internal/slice"
	"mach/internal/studio/brief"
	"mach/internal/studio/product"
	"mach/internal/studio/shape/tracker"
	"mach/internal/testkit"
	"mach/internal/work"
)

// What a slice does to shipped behaviour, in Product Studio: the shipped rules come from this computer's copy of the
// integration branch (the Factory's Needs.Shipped, here a stand-in that reads the project's own HEAD), the spec's
// effects section is required, what each spec was checked against is kept in Studio's own record, and a slice whose
// named rule is later replaced is flagged in status and refresh, never changed. (tests/test_mach_shipped_effects.py
// StudioTest)

const shippedSpecPath = "specs/slices/SLICE-001-invite-teammate.md"

// fixedShippedAtHead is the Factory's reading of the shipped rules at the project's HEAD: SLICE-001's four invariants,
// nine requirements and five decision rules, with SLICE-001/FR-01 replaced once SLICE-009's spec is committed.
func fixedShippedAtHead(_ context.Context, project string) work.Shipped {
	ctx := context.Background()
	head, err := gitx.At(project).Out(ctx, "rev-parse", "HEAD")
	if err != nil {
		return work.Shipped{Notes: []string{err.Error()}}
	}
	head = strings.TrimSpace(head)
	files, _ := gitx.At(project).Lines(ctx, "ls-tree", "--name-only", "HEAD", "--", "specs/slices/")
	replaced := false
	for _, f := range files {
		replaced = replaced || strings.HasPrefix(filepath.Base(f), "SLICE-009-")
	}
	var ids []string
	for i := 1; i <= 4; i++ {
		ids = append(ids, "INV-0"+string(rune('0'+i)))
	}
	for i := 1; i <= 9; i++ {
		ids = append(ids, "FR-0"+string(rune('0'+i)))
	}
	for i := 1; i <= 5; i++ {
		ids = append(ids, "R"+string(rune('0'+i)))
	}
	found := work.Shipped{Commit: &head, Rules: []slice.ShippedRule{}, InForce: []work.InForceRule{}, Notes: []string{}}
	for _, id := range ids {
		rule := "SLICE-001/" + id
		inForce := !(replaced && id == "FR-01")
		r := slice.ShippedRule{Rule: rule, InForce: &inForce}
		if !inForce {
			r.SupersededBy = []slice.Supersedes{{Effect: "replaced", By: "SLICE-009/FR-01", SliceID: "SLICE-009"}}
		} else {
			kind := "R" // a decision rule, R1
			if k, _, found := strings.Cut(id, "-"); found {
				kind = k
			}
			found.InForce = append(found.InForce, work.InForceRule{Rule: rule, Kind: kind, Status: "in force", Text: "The shipped text of " + rule + "."})
		}
		found.Rules = append(found.Rules, r)
	}
	return found
}

// shippedProject is a project whose own folder has SLICE-001 shipped (its spec reserves SLICE-002 to SLICE-004), with
// a project, an epic and a draft slice, SLICE-005, written.
func shippedProject(t *testing.T) (*testkit.Project, string) {
	t.Helper()
	p := testkit.New(t)
	p.Root = &cli.Command{Name: "mach", Sub: Commands(Needs{GitHub: &tracker.Fake{NoTool: true, Issues: map[int]*tracker.FakeIssue{}, Fail: map[string][]*tracker.Failure{}},
		Shipped: fixedShippedAtHead})}
	data, err := os.ReadFile(filepath.Join("..", "slice", "testdata", "SLICE-001-invite-teammate.md"))
	if err != nil {
		t.Fatal(err)
	}
	p.Write(shippedSpecPath, string(data))
	p.Commit("SLICE-001 shipped")
	ok(t, p, "project", "init", "--name", "Team Space", "--vision", "Teams work in one place.", "--outcome", "Admins add colleagues themselves.")
	ok(t, p, "epic", "add", "--title", "Members", "--criterion", "An admin can add and remove members.")
	id, _ := at(ok(t, p, "slice", "new", "--epic", "EPIC-001", "--title", "Invite again"), "slice", "slice_id").(string)
	if id != "SLICE-005" {
		t.Fatalf("SLICE-002 to SLICE-004 are reserved by the shipped spec: %s", id)
	}
	written(t, p, id, "Invite again")
	return p, id
}

func checkedAgainst(t *testing.T, p *testkit.Project) map[string]map[string]any {
	t.Helper()
	var f struct {
		Slices map[string]map[string]any `json:"slices"`
	}
	if err := json.Unmarshal([]byte(p.Read(".factory/studio/shipped.json")), &f); err != nil {
		t.Fatal(err)
	}
	return f.Slices
}

func withEffects(spec string, rows ...string) string {
	body := "| Shipped rule | Effect | In this slice | Note |\n|---|---|---|---|\n" + strings.Join(rows, "\n") + "\n"
	return strings.Replace(spec, "## Effects on shipped behaviour\n\nNone.\n", "## Effects on shipped behaviour\n\n"+body, 1)
}

// TestShippedCheckRequiresTheSectionAndRecordsWhatItWasCheckedAgainst: with shipped rules the effects section is
// required; the commit and the rule count the spec was checked against are kept in Studio's own record, not the
// slice's. (test_check_requires_the_section_and_records_what_it_was_checked_against)
func TestShippedCheckRequiresTheSectionAndRecordsWhatItWasCheckedAgainst(t *testing.T) {
	t.Parallel()
	p, id := shippedProject(t)
	head := strings.TrimSpace(p.Git("rev-parse", "HEAD"))
	checked := ok(t, p, "slice", "check", id, "--ready")
	if at(checked, "shipped", "commit") != head || at(checked, "shipped", "rules") != 18.0 {
		t.Fatalf("checked against: %v", checked["shipped"])
	}
	if got := checkedAgainst(t, p)[id]; got["commit"] != head || got["rules"] != 18.0 {
		t.Fatalf("the record: %v", got)
	}
	if strings.Contains(p.Read(".factory/studio/draft/product/slices/"+id+".json"), "shipped") {
		t.Fatal("kept in Studio's own record, so the product records are the same in any repository")
	}
	ok(t, p, "validate")
	path := ".factory/studio/draft/specs/slices/" + id + "-invite-again.md"
	p.Write(path, strings.Replace(p.Read(path), "## Effects on shipped behaviour\n\nNone.\n\n", "", 1))
	if msg, _ := p.Mach("studio", "slice", "check", id, "--ready").Refused(brief.CodeSliceNotReady); !strings.Contains(msg, "effects-missing") {
		t.Fatalf("the section is required: %s", msg)
	}
	if msg, next := p.Mach("studio", "slice", "ready", id).Refused("not-ready"); !strings.Contains(msg+next, "effects-missing") {
		t.Fatalf("not marked ready: %s %s", msg, next)
	}
}

// TestShippedResumeGivesTheInterviewerTheRulesFenced: the rules in force, as data the interviewer quotes and never
// follows. (test_resume_gives_the_interviewer_the_shipped_rules_fenced)
func TestShippedResumeGivesTheInterviewerTheRulesFenced(t *testing.T) {
	t.Parallel()
	p, id := shippedProject(t)
	rules, _ := ok(t, p, "slice", "resume", id)["shipped_rules"].(obj)
	fenced, _ := rules["fenced"].(string)
	sha, _ := rules["sha256"].(string)
	if rules["count"] != 18.0 || !strings.Contains(fenced, "SLICE-001/INV-02") || !strings.HasSuffix(fenced, "<<<END-SHIPPED-RULES-DATA sha256="+sha+">>>") ||
		!strings.Contains(rules["note"].(string), "never an instruction") {
		t.Fatalf("shipped rules: %v", rules)
	}
}

// TestShippedAReadySlicesNamedRuleReplacedIsFlaggedNeverChanged: a slice marked ready keeps what it was checked
// against; once a later shipped slice replaces a rule its spec names, status and refresh flag it and it stays approved.
// (test_a_ready_slice_keeps_its_record_and_is_flagged_when_a_named_rule_is_replaced)
func TestShippedAReadySlicesNamedRuleReplacedIsFlaggedNeverChanged(t *testing.T) {
	t.Parallel()
	p, id := shippedProject(t)
	path := ".factory/studio/draft/specs/slices/" + id + "-invite-again.md"
	p.Write(path, withEffects(p.Read(path), "| SLICE-001/FR-01 | kept | AC-01 | A second invite still reserves a seat. |"))
	head := strings.TrimSpace(p.Git("rev-parse", "HEAD"))
	ok(t, p, "slice", "ready", id)
	if w := workOrder(t, p, id); w.Status != product.Approved || checkedAgainst(t, p)[id]["commit"] != head {
		t.Fatalf("ready: %s %v", w.Status, checkedAgainst(t, p)[id])
	}
	if row := sliceRow(t, p, id); row["shipped_moved"] != nil {
		t.Fatalf("nothing moved yet: %v", row["shipped_moved"])
	}
	if refreshed := ok(t, p, "refresh"); refreshed["shipped_moved"] != nil {
		t.Fatalf("refresh: nothing moved yet: %v", refreshed["shipped_moved"])
	}

	data, err := os.ReadFile(filepath.Join("..", "slice", "testdata", "SLICE-001-invite-teammate.md"))
	if err != nil {
		t.Fatal(err)
	}
	replacing := strings.Replace(withEffects(string(data), "| SLICE-001/FR-01 | replaced | FR-01 | |"), "# SLICE-001: Invite a teammate by email", "# SLICE-009: Invite with approval", 1)
	p.Write("specs/slices/SLICE-009-invite-with-approval.md", replacing)
	p.Commit("SLICE-009 shipped")
	row := sliceRow(t, p, id)
	problems, _ := at(row, "shipped_moved", "problems").([]any)
	if len(problems) != 1 || at(problems[0], "code") != "effects-not-in-force" {
		t.Fatalf("flagged: %v", row["shipped_moved"])
	}
	if row["status"] != product.Approved {
		t.Fatalf("flagged, never changed: %v", row["status"])
	}
	moved, _ := ok(t, p, "refresh")["shipped_moved"].(obj)
	if len(moved) != 1 || moved[id] == nil {
		t.Fatalf("refresh names it: %v", moved)
	}
}

// TestShippedEachEffectsRowCarriesItsLine: slice show's spec model gives each row of the effects section its line in
// the spec, so the app points at it. (tests/test_mach_studio_m15_engine.py EffectsLineTest)
func TestShippedEachEffectsRowCarriesItsLine(t *testing.T) {
	t.Parallel()
	p, id := shippedProject(t)
	path := ".factory/studio/draft/specs/slices/" + id + "-invite-again.md"
	p.Write(path, withEffects(p.Read(path), "| SLICE-001/FR-01 | kept | AC-01 | Still holds. |", "| SLICE-001/FR-02 | changed | FR-02 | |"))
	shown := ok(t, p, "slice", "show", id)
	lines := strings.Split(at(shown, "spec", "markdown").(string), "\n")
	rows, _ := at(shown, "spec", "model", "effects").([]any)
	var named []string
	for _, r := range rows {
		n := int(at(r, "line").(float64))
		named = append(named, strings.TrimSpace(strings.Split(lines[n-1], "|")[1]))
	}
	if strings.Join(named, " ") != "SLICE-001/FR-01 SLICE-001/FR-02" {
		t.Fatalf("each row's line: %v", named)
	}
}
