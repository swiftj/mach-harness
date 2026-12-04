package adr

import (
	"context"
	"encoding/json/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"mach/internal/config"
	"mach/internal/store"
	"mach/internal/testkit"
)

// A project whose main branch has one accepted ADR covering app/**.
func adrProject(t *testing.T) *testkit.Project {
	p := testkit.New(t)
	p.Write("docs/adr/0001-use-python.md", pythonADR)
	p.Write("docs/adr/README.md", "# Decisions\n")
	p.Commit("ADRs")
	return p
}

func TestTheMainListingReadsTheCommitNotTheWorkingTree(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	p := adrProject(t)
	c := config.Default().ADR
	p.Write("docs/adr/0002-utc.md", adrText("Store every time in UTC", "accepted", nil, ""))
	p.Write("docs/adr/0001-use-python.md", pythonADR+"\nEdited.\n")
	main, err := MainListing(ctx, p.Dir, c, "")
	if err != nil || main.Source != "commit" || len(main.ADRs) != 1 || main.ADRs[0].Digest != Digest(pythonADR) || main.ADRs[0].Origin != "main" {
		t.Fatalf("%+v %v", main, err)
	}
	full, err := FullListing(ctx, p.Dir, c)
	if err != nil || !slices.Equal(full.Uncommitted, []string{"docs/adr/0001-use-python.md", "docs/adr/0002-utc.md"}) || len(full.ADRs) != 2 || *full.ADRs[0].Committed {
		t.Fatalf("%+v %v", full, err)
	}
	p.Git("rm", "--quiet", "--cached", "docs/adr/README.md")
	if err := os.Remove(p.Path("docs/adr/README.md")); err != nil {
		t.Fatal(err)
	}
	full, _ = FullListing(ctx, p.Dir, c)
	if !slices.Equal(full.DeletedNotCommitted, []string{"docs/adr/README.md"}) {
		t.Fatal(full.DeletedNotCommitted)
	}
}

func TestATicketsOwnADRAndItsChangesToTheMainBranchs(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	p := adrProject(t)
	c := config.Default().ADR
	folder := store.In(p.Dir).Ticket("LOCAL-14")
	work := filepath.Join(folder, "repo")
	p.Git("worktree", "add", "--quiet", "-b", "ticket/LOCAL-14", work)
	proposal := Render(Draft{Title: "Store invitations in SQLite", AppliesTo: []string{"path:app/**"}, Context: "Why now.", Decision: "Chosen.", Date: day})
	p.Write(".factory/worktrees/LOCAL-14/repo/docs/adr/0002-sqlite.md", proposal)
	p.Write(".factory/worktrees/LOCAL-14/repo/docs/adr/0001-use-python.md", pythonADR+"\nChanged on the branch.\n")
	ticket := Ticket{Folder: folder, Isolation: "worktree"}
	v, err := TicketView(ctx, p.Dir, c, ticket, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Own) != 1 || v.Own[0].Origin != "ticket" || v.Own[0].Binding || len(v.ADRs) != 2 {
		t.Fatalf("%+v", v)
	}
	if len(v.Changed) != 1 || v.Changed[0] != (Change{"docs/adr/0001-use-python.md", "changed"}) || !hasProblem(v.Problems.Ticket, "only people change an ADR") {
		t.Fatalf("%+v", v.Problems)
	}
	// Written as accepted, it binds only when a person accepted exactly that text.
	accepted, _ := SetStatus(proposal, "accepted")
	p.Write(".factory/worktrees/LOCAL-14/repo/docs/adr/0002-sqlite.md", accepted)
	v, _ = TicketView(ctx, p.Dir, c, ticket, "")
	if v.Own[0].Binding || !hasProblem(v.Own[0].Problems, "no person accepted this text") {
		t.Fatalf("%+v", v.Own[0])
	}
	ticket.Acceptances = []Acceptance{{ID: "ADR-0002", Digest: Digest(accepted)}}
	v, _ = TicketView(ctx, p.Dir, c, ticket, "")
	if !v.Own[0].Binding {
		t.Fatalf("%+v", v.Own[0])
	}
	if n, err := NextNumber(ctx, p.Dir, c); err != nil || n != 3 {
		t.Fatal("a ticket's proposal takes its number", n, err)
	}
	data, _ := json.Marshal(v)
	if !strings.Contains(string(data), `"cell":[`) {
		t.Fatalf("the problems keep 0.38.1's names: %s", data)
	}
}

func TestDriftIsFlaggedAndNeverBlocks(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	p := adrProject(t)
	c := config.Default().ADR
	folder := store.In(p.Dir).Ticket("LOCAL-14")
	main, _ := MainListing(ctx, p.Dir, c, "")
	ticket := Ticket{Folder: folder, Stage: "planned", Planned: Planned{PlannedAt: "2026-12-04T09:00:00+00:00", Files: []string{"app/invite.py"},
		Applied:      []string{"ADR-0001"},
		PlannedUnder: []PlannedADR{{ID: "ADR-0001", Digest: main.ADRs[0].Digest, Origin: "main"}}}}
	if flags, _ := Drift(ctx, p.Dir, c, ticket); len(flags) != 0 {
		t.Fatal("nothing changed", flags)
	}
	p.Write("docs/adr/0002-utc.md", adrText("Store every time in UTC", "accepted", nil, ""))
	p.Write("docs/adr/0001-use-python.md", strings.Replace(pythonADR, "Plain text.", "Python 3.12 or later.", 1))
	p.Commit("later")
	flags, err := Drift(ctx, p.Dir, c, ticket)
	if err != nil || len(flags) != 2 || flags[0].Change != "changed after planning" || flags[1].ID != "ADR-0002" || flags[1].Change != "accepted after planning" {
		t.Fatalf("%+v %v", flags, err)
	}
	if !strings.Contains(DriftText(flags), "ADR-0001 changed after planning; ADR-0002 accepted after planning") {
		t.Fatal(DriftText(flags))
	}
	p.Write("docs/adr/0001-use-python.md", strings.Replace(pythonADR, "status: accepted", "status: deprecated", 1))
	p.Commit("deprecated")
	flags, _ = Drift(ctx, p.Dir, c, ticket)
	if !slices.ContainsFunc(flags, func(d Drifted) bool { return d.ID == "ADR-0001" && d.Change == "no longer accepted" }) {
		t.Fatalf("%+v", flags)
	}
	ticket.Stage = "spec-ready"
	if flags, _ := Drift(ctx, p.Dir, c, ticket); flags != nil {
		t.Fatal("a ticket not yet planned has no drift")
	}
	if got := PendingAcceptance(Planned{Proposed: []PlannedADR{{ID: "ADR-0003"}, {ID: "ADR-0004"}}}, []Acceptance{{ID: "ADR-0003"}}); !slices.Equal(got, []string{"ADR-0004"}) {
		t.Fatal(got)
	}
}

func TestTicketTopics(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := store.Write(filepath.Join(dir, "spec.json"), map[string]any{"title": "Invite a teammate",
		"functional_requirements": []map[string]string{{"text": "Send an email."}}, "scenarios": []map[string]string{{"title": "Expired link"}}}); err != nil {
		t.Fatal(err)
	}
	if err := store.WriteFile(filepath.Join(dir, "plan.md"), []byte("# Plan\n\n## Engineering decisions\n\nUse a database.\n\n## Tasks\n\nkubernetes\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	words := TicketTopics(dir)
	for _, w := range []string{"invite", "email", "expired", "database"} {
		if !slices.Contains(words, w) {
			t.Errorf("%s missing from %v", w, words)
		}
	}
	if slices.Contains(words, "kubernetes") {
		t.Error("only the engineering decisions of the plan count")
	}
}

func TestRenumber(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	p := adrProject(t)
	c := config.Default().ADR
	second := adrText("Use SQLite", "accepted", nil, "")
	p.Write("docs/adr/0001-use-sqlite.md", second)
	p.Write("docs/adr/0002-other.md", adrText("Other", "accepted", nil, " See 0001-use-sqlite.md and ADR-0001."))
	p.Commit("two with one number")
	main, _ := MainListing(ctx, p.Dir, c, "")
	if hasProblem(main.Problems, "renumber docs/adr/0001-use-python.md") || !hasProblem(main.Problems, "renumber docs/adr/0001-use-sqlite.md") {
		t.Fatalf("the later file is the one to renumber: %v", main.Problems)
	}
	done, err := Renumber(ctx, p.Dir, c, "0001-use-sqlite.md")
	if err != nil {
		t.Fatal(err)
	}
	if done.To != (Named{"ADR-0003", "docs/adr/0003-use-sqlite.md"}) || !slices.Equal(done.ReferencesChanged, []string{"docs/adr/0002-other.md"}) ||
		!slices.Equal(done.CheckByHand, []string{"docs/adr/0002-other.md"}) {
		t.Fatalf("%+v", done)
	}
	other := p.Read("docs/adr/0002-other.md")
	if !strings.Contains(other, "See 0003-use-sqlite.md and ADR-0001.") || p.Exists("docs/adr/0001-use-sqlite.md") || !p.Exists("docs/adr/0003-use-sqlite.md") {
		t.Fatal(other)
	}
	if _, err := Renumber(ctx, p.Dir, c, "README.md"); err == nil {
		t.Fatal("not an ADR file")
	}
	if _, err := Renumber(ctx, p.Dir, c, "0009-gone.md"); err == nil {
		t.Fatal("not here")
	}
}

func TestTheOverview(t *testing.T) {
	t.Parallel()
	records := []*Record{Parse(adrText("Use Postgres | SQL", "accepted", []string{"topic:storage"}, ""), "docs/adr/0002-pg.md"),
		Parse(pythonADR, "docs/adr/0001-use-python.md"), Parse(adrText("Old", "rejected", nil, ""), "docs/adr/0003-old.md")}
	mapped := OverviewRecords(records)
	if len(mapped) != 2 || mapped[0].IDText() != "ADR-0001" {
		t.Fatal(mapped)
	}
	text := RenderOverview(Overview{Folder: "docs/adr", Context: "A service.", Parts: "flowchart LR\n  A --> B", DataFlow: "sequenceDiagram\n  A->>B: x",
		Records: mapped, Topics: defaults, Needs: []OverviewNeed{{NeedID: "TN-01", Kind: "given", Revision: 2, Statement: "Keep  it\nsmall.", SaidBy: "Ana", SaidOn: "2026-11-01"}}})
	for _, want := range []string{"| storage | ADR-0002 | Use Postgres \\| SQL | accepted | - |", "| other | ADR-0001 |", "- **TN-01** (given, revision 2): Keep it small. (said by Ana on 2026-11-01)"} {
		if !strings.Contains(text, want) {
			t.Errorf("%q not in\n%s", want, text)
		}
	}
	if strings.Index(text, "| storage |") > strings.Index(text, "| other |") {
		t.Error("rows follow the topics' order, the unnamed last")
	}
	if b := OverviewBehind(text, true, mapped); b.Behind || b.Problem != nil {
		t.Fatalf("%+v", b)
	}
	if b := OverviewBehind(text, true, mapped[1:]); !b.Behind || b.Changes[0] != (OverviewChange{"ADR-0001", "gone"}) {
		t.Fatalf("%+v", b)
	}
	if b := OverviewBehind("# by hand\n", true, mapped); !b.Behind || b.Problem == nil {
		t.Fatalf("%+v", b)
	}
	if b := OverviewBehind("", false, mapped); b.Exists || b.Behind {
		t.Fatalf("%+v", b)
	}
	c := config.Default().ADR
	if where, problem := OverviewOf(c); where != DefaultOverview || problem != "" {
		t.Fatal(where, problem)
	}
	for _, given := range []string{"docs/adr/map.md", "/abs.md", "notes.txt", ""} {
		c.Overview = given
		if _, problem := OverviewOf(c); !strings.Contains(problem, "adr.overview") {
			t.Errorf("%s: %s", given, problem)
		}
	}
	c.Overview = "docs/map.md"
	if where, problem := OverviewOf(c); where != "docs/map.md" || problem != "" {
		t.Fatal(where, problem)
	}
}

func TestLanding(t *testing.T) {
	t.Parallel()
	if l := LandingOf(config.Default().ADR); l.How != "pull-request" || l.Problem != nil {
		t.Fatalf("%+v", l)
	}
	if l := LandingOf(config.ADR{Landing: "main"}); l.How != "main" {
		t.Fatalf("%+v", l)
	}
	if l := LandingOf(config.ADR{Landing: "push"}); l.How != "pull-request" || l.Problem == nil {
		t.Fatalf("%+v", l)
	}
}
