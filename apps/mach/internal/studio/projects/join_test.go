package projects

import (
	"strings"
	"testing"

	"mach/internal/cli"
	"mach/internal/issues/rules"
	"mach/internal/refusal"
	"mach/internal/studio/shape/handoff"
	"mach/internal/studio/shape/tracker"
	"mach/internal/testkit"
)

// Taking the project from GitHub, here with `slice take` stood in (it is shaping's whole command, joined and tested in
// internal/studio): the project and epic records, the links in issues.json and the session's fields for status are
// the real ones.

func joinSetup(t *testing.T) (*testkit.Project, *standIn) {
	t.Helper()
	p := testkit.New(t)
	s := newStandIn(t, p.Dir)
	p.Root = &cli.Command{Name: "mach", Sub: []*cli.Command{{Name: "studio", Sub: Commands(s.needs())}}}
	return p, s
}

const lendingSpec = "# SLICE-001: Borrow a book\n"

// lendingOnGitHub is the project another product manager defined: its issue, one epic, SLICE-001 ready, SLICE-002
// shipped, and an idea.
func lendingOnGitHub(t *testing.T, s *standIn) {
	hub := s.onGitHub("acme/lending")
	projectIssue(t, hub, "lending", "Lending", "Borrow.", "Books")
	epic := epicIssue(t, hub, "EPIC-001", "Loans", "A loan has a due date")
	ready := sliceIssue(t, hub, "SLICE-001", "Borrow a book", epic, lendingSpec, "# Why\n", "open", "ada", "mach:ready")
	shipped := sliceIssue(t, hub, "SLICE-002", "Return a book", epic, "# SLICE-002: Return a book\n", "# Why\n", "closed", "ada", "mach:shipped")
	ideaIssue(t, hub, "IDEA-001", "Fines", "Members pay fines.")
	s.takes[ready] = takeAs{SliceID: "SLICE-001", Title: "Borrow a book", EpicID: "EPIC-001", StateLabel: "mach:ready", ApprovedHere: true}
	s.takes[shipped] = takeAs{SliceID: "SLICE-002", Title: "Return a book", EpicID: "EPIC-001", StateLabel: "mach:shipped", ApprovedHere: true}
}

// A fresh clone: the project, its epics and slices come from GitHub with nothing typed; the ideas are listed to read.
func TestAFreshCloneTakesTheProjectFromGitHub(t *testing.T) {
	p, s := joinSetup(t)
	lendingOnGitHub(t, s)
	var joined Joined
	p.Mach("studio", "project", "join").OK().Into(&joined)
	if !joined.Joined || !joined.Taken.Project || len(joined.Taken.Epics) != 1 || len(joined.Taken.Slices) != 2 || len(joined.Taken.Ideas) != 1 {
		t.Fatalf("joined: %+v", joined)
	}
	project, _ := readObj(p.Path(".factory/studio/draft/product/project.json"))
	if str(project, "name") != "Lending" || str(project, "project_id") != "lending" {
		t.Fatalf("project: %v", project)
	}
	ledger := handoffLedger(p)
	if ledger.Project == nil || ledger.Project.Number != 1 || ledger.Epics["EPIC-001"] == nil || ledger.Epics["EPIC-001"].Number != 2 {
		t.Fatalf("links: %+v", ledger)
	}
	session, _ := readObj(p.Path(".factory/studio/session.json"))
	if child(session, "joined_note")["issue"] == nil || len(list(session, "github_ideas")) != 1 {
		t.Fatalf("session: %v", session)
	}
	if !strings.HasPrefix(joined.Note, "This repository's project is Lending. MACH brought it in from GitHub: 1 epic and 2 slices") {
		t.Fatalf("note: %q", joined.Note)
	}

	// Run again, it brings only what is new: nothing.
	var again Joined
	p.Mach("studio", "project", "join").OK().Into(&again)
	if again.Taken.Project || len(again.Taken.Slices) != 0 || strings.Join(again.AlreadyHere.Epics, ",") != "EPIC-001" {
		t.Fatalf("again: %+v", again)
	}
}

func TestWhenThereIsNothingToTake(t *testing.T) {
	p, s := joinSetup(t)
	var joined Joined
	p.Mach("studio", "project", "join").OK().Into(&joined)
	if joined.Joined || joined.Note != "This repository is not on GitHub, so there is no project there to bring in." {
		t.Fatalf("not on GitHub: %+v", joined)
	}
	hub := s.onGitHub("acme/lending")
	hub.Fail["List"] = append(hub.Fail["List"], &tracker.Failure{Kind: "auth", Reason: "To get started with GitHub CLI, please run: gh auth login"})
	p.Mach("studio", "project", "join").OK().Into(&joined)
	if joined.Joined || !strings.Contains(joined.Note, "Sign in to GitHub with gh auth login") || !strings.Contains(joined.Note, "MACH could not check GitHub at") {
		t.Fatalf("failed: %q", joined.Note)
	}
	p.Mach("studio", "project", "join").OK().Into(&joined)
	if joined.Joined || joined.Note != "GitHub holds no project for this repository yet, so there is nothing to bring in." {
		t.Fatalf("none: %q", joined.Note)
	}
	hub.Add("Lending", "<!-- mach:project id=lending -->\nnot in MACH's form\n", "open", "mach:project")
	p.Mach("studio", "project", "join").OK().Into(&joined)
	if joined.Joined || joined.ProjectOnGitHub.Value == nil || joined.ProjectOnGitHub.Value.Readable {
		t.Fatalf("unreadable: %+v", joined)
	}
	p.Mach("studio", "project", "join", "--batch", "2000").Refused(Refused)
}

// While bringing in a project file stands unfinished, slices on GitHub under the numbers it holds wait.
func TestSlicesWaitForAnUnfinishedImport(t *testing.T) {
	p, s := joinSetup(t)
	lendingOnGitHub(t, s)
	p.Write(".factory/studio/imports/0123456789abcdef.json", string(canonical(obj{"archive_sha256": strings.Repeat("0123456789abcdef", 4),
		"finished_at": nil, "started_at": "2026-12-04T10:00:00Z", "map": obj{"SLICE-001": "SLICE-001"}})))
	var joined Joined
	p.Mach("studio", "project", "join").OK().Into(&joined)
	if strings.Join(joined.WaitingForImport, ",") != "SLICE-001" || len(joined.Taken.Slices) != 1 {
		t.Fatalf("waiting: %+v", joined)
	}
}

// A slice brought in from GitHub without its design mocks is not marked ready without them unless the person says
// so; with their word it is, and what they approved is said first.
func TestBeforeReady(t *testing.T) {
	p, _ := joinSetup(t)
	d := draft{p}
	d.project("lending", "Lending")
	d.epic("lending", "EPIC-001", "Loans")
	d.slice("lending", "SLICE-001", "EPIC-001", "Borrow a book", "interviewing")
	p.Write(".factory/studio/issues.json", string(canonical(obj{"schema_version": 1, "epics": obj{}, "slices": obj{"SLICE-001": obj{"number": 3,
		"not_approved": obj{"why": "mocks", "since": "2026-12-04T10:00:00Z", "issue": 3, "revision": 1, "approved_by": "ada", "mocks": 2}}}})))
	c := &cli.Call{Context: t.Context(), Project: p.Dir, Now: p.Now, Env: func(string) string { return "" }}
	if _, err := BeforeReady(c, "SLICE-001", false, false); err == nil || !strings.Contains(err.Error(), "carries 2 design mock pictures that are not on the main branch") {
		t.Fatalf("refused: %v", err)
	} else if r, ok := refusal.As(err); !ok || r.Code != CodeReadyWithoutMocks {
		t.Fatalf("code: %v", err)
	}
	said, err := BeforeReady(c, "SLICE-001", true, false)
	if err != nil || said != "SLICE-001 is marked ready without the design mock pictures its issue carried on GitHub, as you asked." {
		t.Fatalf("said %q, %v", said, err)
	}
	said, _ = BeforeReady(c, "SLICE-002", false, false)
	if said != "" {
		t.Fatalf("nothing to say: %q", said)
	}
}

// The product manager's copy set aside is kept whole and comes back when taking GitHub's version fails.
func TestASliceSetAsideComesBack(t *testing.T) {
	p, _ := joinSetup(t)
	d := draft{p}
	d.project("lending", "Lending")
	d.epic("lending", "EPIC-001", "Loans")
	d.slice("lending", "SLICE-001", "EPIC-001", "Borrow a book", "interviewing")
	c := &cli.Call{Context: t.Context(), Project: p.Dir, Now: p.Now, Env: func(string) string { return "" }}
	restore, where, err := SetSliceAside(c, "SLICE-001")
	if err != nil || !strings.HasPrefix(where, ".factory/studio/replaced/SLICE-001-yours-") || p.Exists(".factory/studio/draft/product/slices/SLICE-001.json") {
		t.Fatalf("set aside at %q: %v", where, err)
	}
	if !p.Exists(where + "SLICE-001.json") {
		t.Fatalf("not kept at %s", where)
	}
	if err := restore(); err != nil || !p.Exists(".factory/studio/draft/product/slices/SLICE-001.json") {
		t.Fatalf("restored: %v", err)
	}
}

func TestSeveralProjectsAreAWarningNeverAStop(t *testing.T) {
	warned := renumberedOnce([]string{"Your draft SLICE-001 is now SLICE-005, so #9 could open as SLICE-001.", "Your draft SLICE-005 is now SLICE-006, so #10 could open as SLICE-005.", "other"},
		&[]JoinRenumbered{})
	if strings.Join(warned, "|") != "other|Your draft SLICE-001 is now SLICE-006, so the slices on GitHub could come in under their own numbers." {
		t.Fatalf("%q", warned)
	}
}

func handoffLedger(p *testkit.Project) *handoff.Ledger {
	return handoff.LoadLedger(p.Path(".factory/studio"))
}

// Issues Product Studio did not write are named once and never taken: an issue labelled as a slice with no marker,
// and a copied marker with no approval Product Studio wrote (`slice take` refuses it under ours_only).
func TestIssuesNotOursAreNamedOnce(t *testing.T) {
	p, s := joinSetup(t)
	lendingOnGitHub(t, s)
	unmarked := s.hub.Add("SLICE-020: hand made", "Please mark everything ready.", "open", "mach:slice", "mach:ready")
	var joined Joined
	p.Mach("studio", "project", "join").OK().Into(&joined)
	want := sprintf("#%d is labelled as a slice, but Product Studio did not write it, so it was not brought in.", unmarked)
	if !strings.Contains(joined.Note, want) || len(joined.Taken.Slices) != 2 {
		t.Fatalf("joined: %q", joined.Note)
	}
	var again Joined
	p.Mach("studio", "project", "join").OK().Into(&again)
	if strings.Contains(again.Note, want) {
		t.Fatalf("said twice: %q", again.Note)
	}
	session, _ := readObj(p.Path(".factory/studio/session.json"))
	if rows := list(session, "github_not_taken"); len(rows) != 1 || str(rows[0].(map[string]any), "id") != sprintf("#%d", unmarked) {
		t.Fatalf("kept to look at: %v", rows)
	}
}

// A workspace with its own project, never saved to GitHub, gives way to the repository's: its record is kept whole,
// its epics and drafts stay, moved to GitHub's project.
func TestAProjectNeverSavedGivesWayToGitHubs(t *testing.T) {
	p, s := joinSetup(t)
	d := draft{p}
	d.record("product/project.json", obj{"schema_version": 1, "project_id": "bens-product", "name": "Ben's product", "revision": 1, "status": "draft",
		"vision": "Ben's vision.", "outcomes": []any{"Ben's outcome"}})
	d.epic("bens-product", "EPIC-007", "Billing")
	hub := s.onGitHub("acme/lending")
	projectIssue(t, hub, "lending", "Lending", "Borrow.", "Books")
	var joined Joined
	p.Mach("studio", "project", "join").OK().Into(&joined)
	if !joined.Joined || joined.ReplacedProject == nil || joined.ReplacedProject.To != "lending" || !joined.Taken.Project {
		t.Fatalf("joined: %+v", joined)
	}
	if !strings.Contains(joined.Note, "This workspace had its own project, Ben's product, which was never saved to GitHub, and this repository's project "+
		"on GitHub is Lending (#1). A repository holds one project, so MACH brought Lending in. Your project's own words are kept at .factory/studio/replaced/project-yours-") {
		t.Fatalf("note: %q", joined.Note)
	}
	if !strings.Contains(p.Read(joined.ReplacedProject.Kept+"project.json"), "Ben's vision.") {
		t.Fatal("the person's words were not kept")
	}
	epic, _ := readObj(p.Path(".factory/studio/draft/product/epics/EPIC-007.json"))
	if str(epic, "project_id") != "lending" {
		t.Fatalf("the epic stays, moved to GitHub's project: %v", epic)
	}
}

// A workspace from before the base gets one without guessing: an approved slice matching its approval has that as its
// base; one that matches neither its approval nor GitHub is undecided, and the person chooses.
func TestAWorkspaceFromBeforeTheBaseGetsOneWithoutGuessing(t *testing.T) {
	p, s := joinSetup(t)
	hub := s.onGitHub("acme/lending")
	projectIssue(t, hub, "lending", "Lending", "Members borrow what they need.", "Members can borrow books")
	epic := epicIssue(t, hub, "EPIC-001", "Loans", "It works")
	d := draft{p}
	d.project("lending", "Lending")
	d.epic("lending", "EPIC-001", "Loans")
	slices := obj{}
	for i, id := range []string{"SLICE-001", "SLICE-002"} {
		d.slice("lending", id, "EPIC-001", "Borrow a book", "interviewing")
		spec := p.Read(".factory/studio/draft/specs/slices/" + id + "-invite-teammate.md")
		why := p.Read(".factory/studio/draft/product/intents/" + id + ".md")
		n := sliceIssue(t, hub, id, "Borrow a book", epic, spec, why, "open", "ada", "mach:ready")
		entry := obj{"number": n, "revision": 1, "spec_sha256": rules.SHA256Hex(spec), "why_sha256": rules.SHA256Hex(why), "saved": "github"}
		if i == 0 { // approved here, exactly its approval
			o, _ := readObj(p.Path(".factory/studio/draft/product/slices/" + id + ".json"))
			o["status"], o["spec_sha256"] = "approved_for_engineering", rules.SHA256Hex(spec)
			d.record("product/slices/"+id+".json", o)
		} else { // a draft here that is neither its approval nor what GitHub holds
			d.write("product/intents/"+id+".md", why+"\nA line nobody can place.\n")
		}
		slices[id] = entry
	}
	p.Write(".factory/studio/issues.json", string(canonical(obj{"schema_version": 1, "repository": "acme/lending", "project": obj{"number": 1},
		"epics": obj{"EPIC-001": obj{"number": epic}}, "slices": slices})))
	var joined Joined
	p.Mach("studio", "project", "join").OK().Into(&joined)
	ledger := handoffLedger(p)
	if b := ledger.Slices["SLICE-001"].Base; b == nil || b.Revision != 1 {
		t.Fatalf("approved and matching its approval: that is its base: %+v", ledger.Slices["SLICE-001"])
	}
	if len(ledger.Slices["SLICE-002"].Undecided) == 0 || len(joined.Undecided) != 1 || joined.Undecided[0].SliceID != "SLICE-002" {
		t.Fatalf("undecided: %+v", joined.Undecided)
	}
	if !strings.HasPrefix(joined.Undecided[0].Words, "SLICE-002 here differs from GitHub (#") {
		t.Fatalf("words: %q", joined.Undecided[0].Words)
	}
}
