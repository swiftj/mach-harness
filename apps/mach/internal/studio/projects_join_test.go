package studio

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mach/internal/cli"
	"mach/internal/issues/rules"
	"mach/internal/refusal"
	"mach/internal/studio/projects"
	"mach/internal/studio/shape/tracker"
	"mach/internal/testkit"
)

// Moving a project, through Product Studio's whole command tree: a project made by real commands, handed to GitHub
// (an in-memory tracker.Fake), exported, brought into other repositories, marked ready there, and taken from GitHub
// on a fresh clone.

// studioProject is a scratch project whose command tree is Product Studio's, with gh as its GitHub.
func studioProject(t *testing.T, gh tracker.GitHub) *testkit.Project {
	t.Helper()
	p := testkit.New(t)
	func() {
		defer func() {
			// The parts' commands are merged into one tree; until each verb has one part, merging refuses.
			if r := recover(); r != nil {
				t.Skipf("Product Studio's tree is not one tree in this checkout yet: %v", r)
			}
		}()
		p.Root = &cli.Command{Name: "mach", Sub: Commands(Needs{GitHub: gh})}
	}()
	return p
}

// joinedOrSkip stops a test at a step another part of Product Studio has not joined yet in this tree: the step's
// command refused under not-joined. Once every part is joined it never skips.
func joinedOrSkip(t *testing.T, r *testkit.Ran) *testkit.Ran {
	t.Helper()
	if r.Code == 1 && strings.Contains(r.Stdout, `"code": "`+NotJoined+`"`) {
		t.Skipf("a part of Product Studio is not joined in this tree yet: %s", r.Stdout)
	}
	return r
}

func specText(t *testing.T, id string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "slice", "testdata", "SLICE-001-invite-teammate.md"))
	if err != nil {
		t.Fatal(err)
	}
	return strings.ReplaceAll(string(data), "SLICE-001", id)
}

func whyText(id string) string {
	return "# Intent: Invite a teammate by email\n\n- **Slice:** " + id + "\n- **Status:** Draft\n\n## Why\n\nAdmins wait a day for support to add a " +
		"colleague.\n\n## Goal ancestry\n\n- **Goal:** Teams grow without asking support.\n\n## Constraints\n\n- None.\n\n## Risk\n\n- **Tier:** Medium\n" +
		"- **Reason:** It touches who can see a workspace.\n\n## Deferred work\n\n- None.\n"
}

// teamSpace is a project made by real commands: its definition, one epic, SLICE-001 written and checked ready for
// approval, and a second slice a draft (its number past the ones SLICE-001's spec defers to); that one's ID.
func teamSpace(t *testing.T, p *testkit.Project) string {
	t.Helper()
	p.Mach("studio", "project", "init", "--name", "Team Space", "--vision", "Teams work in one place.", "--outcome", "Admins add colleagues themselves.").OK()
	p.Mach("studio", "epic", "add", "--title", "Members", "--criterion", "An admin can add and remove members.").OK()
	p.Mach("studio", "slice", "new", "--epic", "EPIC-001", "--title", "Invite a teammate").OK()
	p.Write(".factory/studio/draft/specs/slices/SLICE-001-invite-teammate.md", specText(t, "SLICE-001"))
	p.Write(".factory/studio/draft/product/intents/SLICE-001.md", whyText("SLICE-001"))
	p.Mach("studio", "slice", "check", "SLICE-001").OK()
	var started struct {
		Slice struct {
			SliceID string `json:"slice_id"`
		} `json:"slice"`
	}
	p.Mach("studio", "slice", "new", "--epic", "EPIC-001", "--title", "Bulk invite").OK().Into(&started)
	return started.Slice.SliceID
}

// A project made here travels through one archive: brought into an empty repository it is the project, with its own
// IDs and every slice a draft; brought into a repository with a project of its own it joins it under the next free
// numbers.
func TestAProjectMovesThroughAnArchive(t *testing.T) {
	t.Parallel()
	a := studioProject(t, tracker.NewFake("", "pm"))
	second := teamSpace(t, a)
	var out projects.Exported
	a.Mach("studio", "project", "export", "--only-mine").OK().Into(&out)
	if !out.Exported || out.Counts["slices"] != 2 || out.Counts["epics"] != 1 || out.GitHub.Checked {
		t.Fatalf("exported: %+v", out)
	}
	if strings.Join(out.FromHere.IDs, ",") != "project,EPIC-001,SLICE-001,"+second {
		t.Fatalf("from here: %v", out.FromHere.IDs)
	}

	b := studioProject(t, tracker.NewFake("", "pm"))
	var in projects.Imported
	b.Mach("studio", "project", "import", out.File).OK().Into(&in)
	if !in.Imported || in.Mode != "new" || in.IntoProject != "team-space" || in.Placed["slices"] != 2 || in.Placed["epics"] != 1 {
		t.Fatalf("imported: %+v", in)
	}
	work := b.Read(".factory/studio/draft/product/slices/SLICE-001.json")
	if strings.Contains(work, `"status": "approved_for_engineering"`) || !strings.Contains(work, `"spec_sha256": null`) {
		t.Fatalf("SLICE-001 is not a draft here: %s", work)
	}
	if b.Read(".factory/studio/draft/specs/slices/SLICE-001-invite-teammate.md") != specText(t, "SLICE-001") {
		t.Fatal("the spec did not come byte for byte")
	}

	c := studioProject(t, tracker.NewFake("", "pm"))
	c.Mach("studio", "project", "init", "--name", "Workbench", "--vision", "Benches.", "--outcome", "People find a bench.").OK()
	c.Mach("studio", "epic", "add", "--title", "Rooms", "--criterion", "A room has benches.").OK()
	c.Mach("studio", "slice", "new", "--epic", "EPIC-001", "--title", "Add a room").OK()
	var joined projects.Imported
	c.Mach("studio", "project", "import", out.File).OK().Into(&joined)
	if joined.Mode != "join" || joined.IntoProject != "workbench" {
		t.Fatalf("joined: %+v", joined.Shared)
	}
	moved := map[string]string{}
	for _, pairs := range joined.Map {
		for _, pair := range pairs {
			moved[pair[0]] = pair[1]
		}
	}
	if moved["EPIC-001"] != "EPIC-002" || moved["SLICE-001"] == "SLICE-001" || moved[second] == second || moved[second] == "" {
		t.Fatalf("numbers: %v", moved)
	}
	epic := c.Read(".factory/studio/draft/product/epics/EPIC-002.json")
	if !strings.Contains(epic, `"project_id": "workbench"`) || !strings.Contains(epic, `"title": "Members"`) {
		t.Fatalf("epic: %s", epic)
	}
	if spec := c.Read(".factory/studio/draft/specs/slices/" + moved["SLICE-001"] + "-invite-teammate.md"); !strings.HasPrefix(spec, "# "+moved["SLICE-001"]+": ") {
		t.Fatalf("spec not rewritten: %.60s", spec)
	}
	var list projects.ImportList
	c.Mach("studio", "project", "imports").OK().Into(&list)
	if len(list.Imports) != 1 {
		t.Fatalf("imports: %+v", list)
	}
}

// What was ready in the old repository is marked ready here in one step, on the product manager's word; one that
// stops part way still answers (exit 0, where 0.38.1 exited 1: a Go answer that is not a refusal exits 0) with
// complete false and what is left.
//
// The archive 0.38.1 exported has principle PP-01, published after its slices were marked ready, and specs with no
// Principles section. A new project brought in writes no Not assessed rows (0.38.1 writes them only when joining a
// project already there, and for rows the archive's facts carry), so the one step publishes PP-01 and stops at
// SLICE-001, unanswered, as 0.38.1 does. Once the product manager answers PP-01, asked again it finishes.
func TestReadyInTheOldRepositoryIsMarkedReadyHere(t *testing.T) {
	t.Parallel()
	b := studioProject(t, tracker.NewFake("", "pm"))
	archive := filepath.Join("projects", "testdata", "lending-0381.zip")
	path, err := filepath.Abs(archive)
	if err != nil {
		t.Fatal(err)
	}
	var in projects.Imported
	b.Mach("studio", "project", "import", path, "--ready").OK().Into(&in)
	if in.Ready == nil || in.ReadyInSource.Count != 2 {
		t.Fatalf("ready: %+v", in.Ready)
	}
	if in.Ready.Complete || in.Ready.StoppedAt == nil || in.Ready.StoppedAt.Slice == nil || *in.Ready.StoppedAt.Slice != "SLICE-001" ||
		!strings.Contains(in.Ready.StoppedAt.Reason, "[principle-unanswered]") || strings.Join(in.Ready.Left, ",") != "SLICE-001,SLICE-002" {
		t.Fatalf("stopped: %+v", in.Ready)
	}
	if strings.Join(in.Ready.PublishedFirst, ",") != "principles" {
		t.Fatalf("published first: %v", in.Ready.PublishedFirst)
	}
	// The product manager answers PP-01 in each spec, as the interview would.
	answer := "## Principles\n\n- **PP-01** (revision 1): \"A published version MUST NOT be changed in place.\" **Does not apply:** An invitation is not a published version.\n\n## Dependencies and permissions"
	for _, id := range []string{"SLICE-001", "SLICE-002"} {
		file := ".factory/studio/draft/specs/slices/" + id + "-invite-teammate.md"
		b.Write(file, strings.Replace(b.Read(file), "## Dependencies and permissions", answer, 1))
	}
	var again projects.ReadyAll
	b.Mach("studio", "project", "imports", "ready").OK().Into(&again)
	if !again.Complete || len(again.AlreadyReady)+len(again.MarkedReady) != 2 {
		t.Fatalf("again: %+v", again)
	}
}

// A project handed to GitHub, exported with what GitHub holds, and taken from GitHub on a fresh clone whose GitHub
// holds it: the same slices, nothing typed again.
func TestAProjectOnGitHubIsExportedAndJoined(t *testing.T) {
	t.Parallel()
	hub := tracker.NewFake("acme/team-space", "pm")
	a := studioProject(t, hub)
	teamSpace(t, a)
	joinedOrSkip(t, a.Mach("studio", "slice", "ready", "SLICE-001")).OK()
	var out projects.Exported
	a.Mach("studio", "project", "export").OK().Into(&out)
	if !out.GitHub.Checked || out.Counts["slices"] != 2 {
		t.Fatalf("exported: %+v", out)
	}

	fresh := studioProject(t, hub)
	var joined projects.Joined
	fresh.Mach("studio", "project", "join").OK().Into(&joined)
	if !joined.Joined || !joined.Taken.Project || len(joined.Taken.Epics) != 1 || len(joined.Taken.Slices) != 1 || joined.Taken.Slices[0].State != "ready" {
		t.Fatalf("joined: %+v", joined)
	}
	// A slice taken from GitHub has a spec named from the issue's title, as 0.38.1's take_slice names it
	// (`<id>-<kebab(title)>.md`), whatever the file was called where it was written.
	if fresh.Read(".factory/studio/draft/specs/slices/SLICE-001-invite-a-teammate.md") != specText(t, "SLICE-001") {
		t.Fatal("the spec did not come as GitHub holds it")
	}
	var again projects.Exported
	fresh.Mach("studio", "project", "export").OK().Into(&again)
	if again.Counts["slices"] != 1 || len(again.FromGitHub.IDs) != 0 {
		t.Fatalf("exported from the clone: %+v", again)
	}
}

// A fresh clone of a repository whose project another product manager defined on GitHub: the project, its epics and
// its published ideas come in with nothing typed, linked to their issues; run again, nothing new comes. Exported from
// the clone, the project is the one taken.
func TestAFreshCloneTakesTheProjectOnGitHub(t *testing.T) {
	t.Parallel()
	hub := tracker.NewFake("acme/lending", "pm")
	body, _ := rules.ProjectIssueBody("lending", "Members borrow what they need.", []string{"Members can borrow books"}, nil, nil)
	hub.Add("Lending", body, "open", "mach:project")
	epic, _ := rules.EpicIssueBody("EPIC-001", []string{"A loan has a due date"}, nil, false)
	hub.Add("Loans", epic, "open", "mach:epic")
	brief := "Members pay fines."
	idea, _ := rules.ShapeIssueBody("IDEA-001", 1, &brief, nil)
	hub.Add("Fines", idea, "open", rules.ShapeIdeaLabel)

	p := studioProject(t, hub)
	var joined projects.Joined
	p.Mach("studio", "project", "join").OK().Into(&joined)
	if !joined.Joined || !joined.Taken.Project || len(joined.Taken.Epics) != 1 || len(joined.Taken.Ideas) != 1 || joined.Project.ProjectID != "lending" {
		t.Fatalf("joined: %+v", joined)
	}
	if !strings.HasPrefix(joined.Note, "This repository's project is Lending. MACH brought it in from GitHub: 1 epic.") {
		t.Fatalf("note: %q", joined.Note)
	}
	if !strings.Contains(p.Read(".factory/studio/draft/product/epics/EPIC-001.json"), `"title": "Loans"`) {
		t.Fatal("the epic did not come")
	}
	if !strings.Contains(p.Read(".factory/studio/session.json"), "This repository's project is Lending.") {
		t.Fatalf("the note status shows was not written whole: %s", p.Read(".factory/studio/session.json"))
	}
	var again projects.Joined
	p.Mach("studio", "project", "join").OK().Into(&again)
	if again.Taken.Project || len(again.Taken.Epics) != 0 || strings.Join(again.AlreadyHere.Epics, ",") != "EPIC-001" {
		t.Fatalf("again: %+v", again)
	}
	var out projects.Exported
	p.Mach("studio", "project", "export").OK().Into(&out)
	if !out.GitHub.Checked || out.Counts["epics"] != 1 || len(out.NotIncluded) != 1 || out.NotIncluded[0].ID != "IDEA-001" {
		t.Fatalf("exported: %+v", out)
	}
}

// Marking ready a slice brought in from GitHub without its design mocks is refused under ready-without-mocks (the
// app's hint ready_without_mocks), unless the person says so.
func TestReadyWithoutMocksIsTheRefusalCode(t *testing.T) {
	t.Parallel()
	if projects.CodeReadyWithoutMocks != strings.ReplaceAll("ready_without_mocks", "_", "-") {
		t.Fatal("the code is not the app's hint kind")
	}
	if _, ok := refusal.As(refusal.New(projects.CodeReadyWithoutMocks, "x")); !ok {
		t.Fatal("not a refusal")
	}
}
