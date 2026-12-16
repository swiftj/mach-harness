package studio

import (
	"context"
	"strings"
	"testing"

	"mach/internal/cli"
	"mach/internal/issues/rules"
	"mach/internal/studio/product"
	"mach/internal/studio/shape/tracker"
	"mach/internal/testkit"
	"mach/internal/work"
)

// Slices written before Product Studio, and reserved IDs made real (0.53.0).

// beforeStudio is a project whose integration branch holds SLICE-011's spec (shipped) and whose own folder holds
// SLICE-012's (not shipped), with the whole `mach studio` tree.
func beforeStudio(t *testing.T, gh tracker.GitHub) *testkit.Project {
	t.Helper()
	p := testkit.New(t)
	var commit string
	shipped := func(ctx context.Context, project string) work.Shipped {
		c := commit
		return work.Shipped{Commit: &c}
	}
	p.Root = &cli.Command{Name: "mach", Sub: Commands(Needs{GitHub: gh, Shipped: shipped})}
	started(t, p)
	p.Write("specs/slices/SLICE-011-old-invites.md", spec(t, "SLICE-011", "Old invites"))
	p.Git("add", "specs")
	p.Git("commit", "-q", "-m", "a slice shipped before Product Studio")
	commit = strings.TrimSpace(p.Git("rev-parse", "HEAD"))
	p.Write("specs/slices/SLICE-012-newer-invites.md", spec(t, "SLICE-012", "Newer invites"))
	ok(t, p, "epic", "add", "--title", "Billing", "--criterion", "An admin pays for seats.")
	return p
}

// TestASliceWrittenBeforeProductStudioIsBroughtIn: adopt makes its work order at the state the repository shows
// (shipped and read only from the integration branch; a draft from the project's own folder); move and split bring
// one in by themselves; sharing a shipped one gives it a closed issue marked shipped, never ready.
func TestASliceWrittenBeforeProductStudioIsBroughtIn(t *testing.T) {
	t.Parallel()
	gh := tracker.NewFake("acme/app", "pm-one")
	p := beforeStudio(t, gh)

	adopted := ok(t, p, "slice", "adopt", "SLICE-011", "--epic", "EPIC-001")
	w := workOrder(t, p, "SLICE-011")
	if adopted["shipped"] != true || w.Status != product.Approved || w.Adopted == nil || !w.Adopted.Shipped || w.Adopted.From != "integration_branch" ||
		w.Title != "Old invites" || !strings.Contains(adopted["note"].(string), "the builders never build it again") {
		t.Fatalf("adopt: %v; %+v", adopted, w)
	}
	p.Mach("studio", "slice", "adopt", "SLICE-011", "--epic", "EPIC-002").Refused("already-here")
	p.Mach("studio", "slice", "adopt", "SLICE-099", "--epic", "EPIC-002").Refused("no-spec")
	if row := sharedRow(t, ok(t, p, "status"), "SLICE-011"); at(row, "github", "progress") != "shipped" {
		t.Fatalf("status: %v", row["github"])
	}

	// slice move brings one in by itself, where it refused before; from the project's own folder it is a draft.
	moved := ok(t, p, "slice", "move", "SLICE-012", "--to-epic", "EPIC-002")
	if w := workOrder(t, p, "SLICE-012"); w.EpicID != "EPIC-002" || w.Status == product.Approved || w.Adopted == nil || w.Adopted.Shipped ||
		!strings.Contains(moved["note"].(string), "written before Product Studio") {
		t.Fatalf("move: %v; %+v", moved, w)
	}

	// A slice that depends on the shipped one is marked ready without waiting for it.
	ok(t, p, "slice", "set", "SLICE-001", "--depends-on", "SLICE-011")
	p.Git("remote", "add", "origin", "https://github.com/acme/app.git")
	ready := ok(t, p, "slice", "ready", "SLICE-001")
	if m := rules.ParseSliceBody(gh.Issue(int(ready["issue"].(float64))).Body); m == nil || len(m.Depends) != 0 {
		t.Fatalf("the shipped dependency is waited for: %+v", m)
	}

	// Sharing gives the shipped one an issue in the state it is in: closed, marked shipped, never ready.
	ok(t, p, "share", "--epic", "EPIC-001")
	var issue *tracker.FakeIssue
	for n := 1; n < gh.NextIssue; n++ {
		if m := rules.ParseSliceBody(gh.Issue(n).Body); m != nil && m.SliceID == "SLICE-011" {
			issue = gh.Issue(n)
		}
	}
	if issue == nil || issue.State != "closed" || !issue.HasLabel("mach:shipped") || issue.HasLabel("mach:ready") || issue.HasLabel(rules.ProposedLabel) ||
		rules.ParseSliceBody(issue.Body).Stage != rules.StageAdopted {
		t.Fatalf("the shipped slice's issue: %+v", issue)
	}
}

// TestEpicSplitBringsInASliceWrittenBeforeProductStudio: a slice only in the repository, named to split, comes in
// under the new epic.
func TestEpicSplitBringsInASliceWrittenBeforeProductStudio(t *testing.T) {
	t.Parallel()
	p := beforeStudio(t, nil)
	split := ok(t, p, "epic", "split", "EPIC-001", "--title", "Old invitations", "--slice", "SLICE-011", "--slice", "SLICE-001")
	newEpic := at(split, "epic", "epic_id").(string)
	if w := workOrder(t, p, "SLICE-011"); w.EpicID != newEpic || w.Adopted == nil {
		t.Fatalf("split: %v; %+v", split, w)
	}
	if workOrder(t, p, "SLICE-001").EpicID != newEpic {
		t.Fatal("the slice of the epic did not move")
	}
}

// TestReservedIDsBecomePlaceholders: the IDs specs reserve with no slice are listed, and on confirm each becomes a
// placeholder in the epic of the spec that reserved it.
func TestReservedIDsBecomePlaceholders(t *testing.T) {
	t.Parallel()
	p := studioWith(t, nil)
	started(t, p)
	path := ".factory/studio/draft/specs/slices/SLICE-001-invite-a-teammate.md"
	p.Write(path, strings.Replace(p.Read(path), "### Out of scope\n\n- None.\n", "### Out of scope\n\n- Inviting from a file (Deferred to SLICE-007)\n", 1))
	listed := ok(t, p, "slice", "placeholder", "--from-reserved")
	rows, _ := listed["placeholders"].([]any)
	if listed["needs_confirm"] != true || len(rows) != 1 || at(rows[0], "id") != "SLICE-007" || at(rows[0], "epic_id") != "EPIC-001" {
		t.Fatalf("listed: %v", listed)
	}
	if p.Exists(".factory/studio/draft/product/slices/SLICE-007.json") {
		t.Fatal("made before the product manager's word")
	}
	made := ok(t, p, "slice", "placeholder", "--from-reserved", "--confirm")
	if made["made"] != 1.0 || workOrder(t, p, "SLICE-007").EpicID != "EPIC-001" || workOrder(t, p, "SLICE-007").Title != "Inviting from a file" {
		t.Fatalf("made: %v", made)
	}
}

// TestSettingAnEpicAsideTakesItsSharedDraftsOff: their issues are closed with the note; the drafts stay here.
func TestSettingAnEpicAsideTakesItsSharedDraftsOff(t *testing.T) {
	t.Parallel()
	gh := tracker.NewFake("acme/app", "pm-one")
	p := planned(t, gh)
	ok(t, p, "share")
	number := issueOf(t, gh, "SLICE-002").Number
	set := ok(t, p, "epic", "set", "EPIC-002", "--status", "deferred")
	if got, _ := set["unshared"].([]any); len(got) != 1 || gh.Issue(number).State != "closed" || !strings.Contains(set["note"].(string), "SLICE-002") {
		t.Fatalf("set aside: %v", set)
	}
	if row := sharedRow(t, ok(t, p, "status"), "SLICE-002"); at(row, "shared", "withdrawn", "by_you") != true {
		t.Fatalf("status: %v", row["shared"])
	}
}
