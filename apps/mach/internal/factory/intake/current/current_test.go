package current

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mach/internal/factory/intake/specs"
	"mach/internal/testkit"
)

func fixtureSpec(t *testing.T) string {
	t.Helper()
	matches, _ := filepath.Glob("../../../testkit/fixtures/waiting-on-dependency/.factory/intake/received/SLICE-001/*/spec.md")
	if len(matches) == 0 {
		t.Fatal("the fixture spec is missing")
	}
	data, err := os.ReadFile(matches[0])
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func shippedProject(t *testing.T) (*testkit.Project, string) {
	p := testkit.New(t)
	first := fixtureSpec(t)
	second := strings.Replace(first, "# SLICE-001:", "# SLICE-002:", 1)
	second = strings.Replace(second, "## Effects on shipped behaviour\n\nNone.",
		"## Effects on shipped behaviour\n\n| Shipped rule | Effect | In this slice | Note |\n|---|---|---|---|\n| SLICE-001/FR-09 | changed | FR-09 | The count moves. |", 1)
	h1, _ := specs.WithHeader(first, specs.Header(specs.Epic{ID: "EPIC-001", Title: "Team membership", Issue: 1}, 2, nil))
	h2, _ := specs.WithHeader(second, specs.Header(specs.Epic{ID: "EPIC-001", Title: "Team membership", Issue: 1}, 3, nil))
	p.Write("specs/slices/SLICE-001-invite-a-teammate-by-email.md", h1)
	p.Write("specs/slices/SLICE-002-invite-a-teammate-by-email.md", h2)
	p.Write("specs/slices/notes.md", "not a spec")
	return p, p.Commit("Ship two slices")
}

func TestALaterSliceChangesARuleAcrossTheView(t *testing.T) {
	t.Parallel()
	p, commit := shippedProject(t)
	ctx := context.Background()
	found, notes := ReadSpecs(ctx, p.Dir, commit)
	if len(found) != 2 || len(notes) != 1 || found["SLICE-002"].Issue == nil || *found["SLICE-002"].Issue != 3 {
		t.Fatalf("%d specs, notes %v", len(found), notes)
	}
	view := Compile(found)
	if len(view.Epics) != 1 || view.Epics[0].Issue == nil || *view.Epics[0].Issue != 1 {
		t.Fatalf("%+v", view.Epics)
	}
	var gone *GoneEntry
	for i := range view.Epics[0].NoLongerInForce {
		if view.Epics[0].NoLongerInForce[i].Rule == "SLICE-001/FR-09" {
			gone = &view.Epics[0].NoLongerInForce[i]
		}
	}
	if gone == nil || gone.SupersededBy[0].Effect != "changed" || deref(gone.SupersededBy[0].By) != "SLICE-002/FR-09" {
		t.Fatalf("FR-09 is not replaced: %+v", view.Epics[0].NoLongerInForce)
	}
	for _, r := range view.Rules {
		if r.Rule == "SLICE-001/R5" && !strings.Contains(deref(ptr(r.Kind)), "decision rule") {
			t.Fatalf("%+v", r)
		}
	}
	report := BuildReport(ctx, p.Dir, commit, Options{Branch: "main", Epic: "1", OnBranch: true})
	if report.Selection != "epic" || len(report.FullEpics()) != 1 || !strings.Contains(Human(report), "changed by SLICE-002/FR-09") {
		t.Fatalf("%s", Human(report))
	}
	md := EpicMarkdown(report.FullEpics()[0], commit, 600)
	if len([]rune(md)) > 600 || !strings.Contains(md, "was cut to fit") {
		t.Fatalf("%d %s", len(md), md)
	}
	index := BuildReport(ctx, p.Dir, commit, Options{OnBranch: false})
	if sums, ok := index.Epics.([]Summary); !ok || sums[0].NoLongerInForce != 1 || !strings.Contains(strings.Join(index.Notes, " "), "not on the integration branch") {
		t.Fatalf("%+v", index)
	}
}

func TestTheShippedViewsForTheStations(t *testing.T) {
	t.Parallel()
	p, commit := shippedProject(t)
	ctx := context.Background()
	intent := ForIntent(ctx, p.Dir)
	if deref(intent.Commit) != commit || len(intent.Rules) == 0 || len(intent.InForce) == 0 {
		t.Fatalf("%+v", intent)
	}
	verifyView, _ := ForVerify(ctx, p.Dir)
	if verifyView.Commit != commit || len(verifyView.Specs) != 2 || len(verifyView.NotInForce["SLICE-001"]) != 1 || verifyView.NotInForce["SLICE-001"][0] != "FR-09" {
		t.Fatalf("%+v", verifyView.NotInForce)
	}
	if strings.HasPrefix(verifyView.Specs["SLICE-001"].Text, "> Epic") || strings.Contains(verifyView.Specs["SLICE-001"].Text, "> Epic:") {
		t.Fatal("the header must be off")
	}
	c, rules := ForStudio(ctx, p.Dir)
	if c != commit || rules[0].Path == "" {
		t.Fatalf("%v", rules)
	}
	empty := Read(ctx, t.TempDir())
	if empty.Commit != nil || len(empty.Notes) != 1 {
		t.Fatalf("%+v", empty)
	}
}
