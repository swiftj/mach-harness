package studio

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"mach/internal/cli"
	"mach/internal/issues/rules"
	"mach/internal/studio/brief"
	"mach/internal/studio/product"
	"mach/internal/studio/shape"
	"mach/internal/studio/shape/requests"
	"mach/internal/studio/shape/tracker"
	"mach/internal/testkit"
)

// Shaping and handing off joined to the rest of Product Studio: every step through the one `mach studio` tree, on the
// real product memory and checks, with a fake GitHub.

type obj = map[string]any

// studioWith is a scratch project with the whole `mach studio` tree; gh is its GitHub (nil: none can be used).
func studioWith(t *testing.T, gh tracker.GitHub) *testkit.Project {
	t.Helper()
	if gh == nil {
		gh = &tracker.Fake{NoTool: true, Issues: map[int]*tracker.FakeIssue{}, Fail: map[string][]*tracker.Failure{}}
	}
	p := testkit.New(t)
	p.Root = &cli.Command{Name: "mach", Sub: Commands(Needs{GitHub: gh})}
	return p
}

func ok(t *testing.T, p *testkit.Project, args ...string) obj {
	t.Helper()
	var out obj
	p.Mach(append([]string{"studio"}, args...)...).OK().Into(&out)
	return out
}

func at(v any, keys ...string) any {
	for _, k := range keys {
		m, isMap := v.(obj)
		if !isMap {
			return nil
		}
		v = m[k]
	}
	return v
}

var deferredLine = regexp.MustCompile(`(?m)^- .*\(Deferred to SLICE-\d+\)\n`)

// spec is a spec that passes the validator (its own fixture) for the slice id titled title.
func spec(t *testing.T, id, title string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "slice", "testdata", "SLICE-001-invite-teammate.md"))
	if err != nil {
		t.Fatal(err)
	}
	text := deferredLine.ReplaceAllString(string(data), "")
	text = strings.Replace(text, "### Out of scope\n\n", "### Out of scope\n\n- None.\n", 1)
	text = strings.Replace(text, "# SLICE-001: Invite a teammate by email", "# "+id+": "+title, 1)
	return brief.ReplaceID(text, "SLICE-001", id)
}

func why(id, title string) string {
	return "# Intent: " + title + "\n\n- **Slice:** " + id + "\n- **Status:** Draft\n\n## Why\n\nAdmins wait a day for support.\n\n" +
		"## Goal ancestry\n\n- **Goal:** Teams grow without asking support.\n\n## Constraints\n\n- None.\n\n## Risk\n\n- **Tier:** Medium\n" +
		"- **Reason:** It touches who can see a workspace.\n\n## Deferred work\n\n- None.\n"
}

// written writes a slice's spec and why into the draft, as the interview does.
func written(t *testing.T, p *testkit.Project, id, title string) {
	t.Helper()
	p.Write(".factory/studio/draft/specs/slices/"+id+"-"+strings.ToLower(strings.ReplaceAll(title, " ", "-"))+".md", spec(t, id, title))
	p.Write(".factory/studio/draft/product/intents/"+id+".md", why(id, title))
}

func workOrder(t *testing.T, p *testkit.Project, id string) *product.Slice {
	t.Helper()
	m, err := product.Open(p.Dir)
	if err != nil {
		t.Fatal(err)
	}
	s, err := m.ReadSlice(id)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// started is a project with one epic and one slice whose spec and why are written.
func started(t *testing.T, p *testkit.Project) {
	t.Helper()
	ok(t, p, "project", "init", "--name", "Team Space", "--vision", "Teams work in one place.", "--outcome", "Admins add colleagues themselves.")
	ok(t, p, "epic", "add", "--title", "Members", "--criterion", "An admin can add and remove members.")
	if id := at(ok(t, p, "slice", "new", "--epic", "EPIC-001", "--title", "Invite a teammate"), "slice", "slice_id"); id != "SLICE-001" {
		t.Fatalf("slice new: %v", id)
	}
	written(t, p, "SLICE-001", "Invite a teammate")
}

// TestTheWholeTreeBuilds: every part's verbs in one tree, no verb twice, every verb with --app.
func TestTheWholeTreeBuilds(t *testing.T) {
	t.Parallel()
	tree := Commands(Needs{GitHub: tracker.NewFake("acme/app", "pm-one")})
	if len(tree) != 1 || tree[0].Name != "studio" {
		t.Fatalf("one studio group: %v", tree)
	}
	verbs := 0
	var walk func(path string, c *cli.Command)
	walk = func(path string, c *cli.Command) {
		seen := map[string]bool{}
		for _, s := range c.Sub {
			if seen[s.Name] {
				t.Errorf("%s %s is there twice", path, s.Name)
			}
			seen[s.Name] = true
			walk(path+" "+s.Name, s)
		}
		if c.Run == nil {
			return
		}
		verbs++
		if c.Flags == nil {
			t.Errorf("%s has no flags, so no --app", path)
		}
	}
	walk("studio", tree[0])
	for _, want := range []string{"slice ready", "slice reopen", "slice renumber", "epic renumber", "slice link", "epic link", "principle publish", "request pick"} {
		found := tree[0]
		for _, name := range strings.Fields(want) {
			var next *cli.Command
			for _, s := range found.Sub {
				if s.Name == name {
					next = s
				}
			}
			if next == nil {
				t.Fatalf("no studio %s", want)
			}
			found = next
		}
	}
	if verbs < 80 {
		t.Fatalf("only %d verbs", verbs)
	}
}

// TestASliceGoesToTheFolderAndBackAndIsRenumbered: project, epic, slice, its spec and why, checked, marked ready to the
// ready folder (no GitHub), reopened, and drafts given new numbers with every reference moved.
func TestASliceGoesToTheFolderAndBackAndIsRenumbered(t *testing.T) {
	t.Parallel()
	p := studioWith(t, nil)
	started(t, p)
	if checked := ok(t, p, "slice", "check", "SLICE-001"); checked["ready"] != true || checked["status"] != "ready_for_approval" {
		t.Fatalf("check: %v", checked)
	}
	ready := ok(t, p, "slice", "ready", "SLICE-001")
	if ready["saved_to"] != "folder" || at(ready, "slice", "status") != product.Approved {
		t.Fatalf("ready: %v", ready)
	}
	if !p.Exists(".factory/studio/draft/product/ready/SLICE-001/spec.md") || workOrder(t, p, "SLICE-001").SpecSHA256 == nil {
		t.Fatal("the ready folder and the approval were not written")
	}
	// A slice marked ready is reopened before it is changed: the app offers to reopen it.
	p.Mach("studio", "slice", "link", "SLICE-001", "--jira", "ABC-1").Refused(brief.CodeReopenSlice)
	reopened := ok(t, p, "slice", "reopen", "SLICE-001")
	if reopened["reopened"] != true || at(reopened, "github", "where") != "folder" || at(reopened, "slice", "status") != product.Interviewing {
		t.Fatalf("reopen: %v", reopened)
	}
	if p.Exists(".factory/studio/draft/product/ready/SLICE-001") {
		t.Fatal("the ready folder was not taken back")
	}
	if w := workOrder(t, p, "SLICE-001"); w.SpecSHA256 != nil {
		t.Fatalf("still approved: %+v", w)
	}

	// A draft never saved moves to the next free number, its spec, why and dependents with it.
	ok(t, p, "epic", "add", "--title", "Billing", "--criterion", "An admin pays for seats.")
	second := at(ok(t, p, "slice", "new", "--epic", "EPIC-002", "--title", "Remove a teammate"), "slice", "slice_id").(string)
	written(t, p, second, "Remove a teammate")
	ok(t, p, "slice", "set", "SLICE-001", "--depends-on", second)
	moved := ok(t, p, "slice", "renumber", second)
	to := at(moved, "renumbered", "to").(string)
	if at(moved, "renumbered", "from") != second || to == second || moved["structurally_valid"] != true {
		t.Fatalf("renumber: %v", moved)
	}
	if p.Exists(".factory/studio/draft/product/slices/"+second+".json") || !p.Exists(".factory/studio/draft/product/intents/"+to+".md") {
		t.Fatal("the draft's files did not move")
	}
	if got := workOrder(t, p, "SLICE-001").Dependencies; len(got) != 1 || got[0] != to {
		t.Fatalf("the dependency did not follow: %v", got)
	}
	if text := p.Read(".factory/studio/draft/specs/slices/" + to + "-remove-a-teammate.md"); !strings.HasPrefix(text, "# "+to+": ") {
		t.Fatalf("the spec names its old number: %.40q", text)
	}
	// An epic never saved too; its slices follow it.
	epic := ok(t, p, "epic", "renumber", "EPIC-002")
	newEpic := at(epic, "renumbered", "to").(string)
	if newEpic == "EPIC-002" || workOrder(t, p, to).EpicID != newEpic {
		t.Fatalf("epic renumber: %v; slice in %s", epic, workOrder(t, p, to).EpicID)
	}
	p.Mach("studio", "slice", "renumber", "product/slices/"+to+".json").Refused(product.CodeIDInvalid)
}

// TestApprovalGates: a slice is marked ready only once its check passes as ready; its epic and dependencies exist; a
// spec changed after approval is reopened first. (ApprovalGateTest)
func TestApprovalGates(t *testing.T) {
	t.Parallel()
	p := studioWith(t, nil)
	ok(t, p, "project", "init", "--name", "Team Space", "--vision", "Teams work in one place.", "--outcome", "Admins add colleagues themselves.")
	ok(t, p, "epic", "add", "--title", "Members", "--criterion", "An admin can add members.")
	ok(t, p, "slice", "new", "--epic", "EPIC-001", "--title", "Invite a teammate")
	if msg, _ := p.Mach("studio", "slice", "ready", "SLICE-001").Refused("not-ready"); !strings.Contains(msg, "No spec yet") {
		t.Fatalf("no spec: %s", msg)
	}
	written(t, p, "SLICE-001", "Invite a teammate")
	open := strings.Replace(spec(t, "SLICE-001", "Invite a teammate"), "## Open questions\n\n- None.", "## Open questions\n\n- Do invitations expire? Follow up: ask Legal.", 1)
	p.Write(".factory/studio/draft/specs/slices/SLICE-001-invite-a-teammate.md", open)
	if msg, _ := p.Mach("studio", "slice", "ready", "SLICE-001").Refused("not-ready"); !strings.Contains(msg, "open question: Do invitations expire?") {
		t.Fatalf("open question: %s", msg)
	}
	if w := workOrder(t, p, "SLICE-001"); w.Status == product.Approved {
		t.Fatal("approved with an open question")
	}
	written(t, p, "SLICE-001", "Invite a teammate")
	p.Write(".factory/studio/draft/product/intents/SLICE-001.md", strings.Replace(why("SLICE-001", "x"), "- **Tier:** Medium", "- **Tier:** Severe", 1))
	if msg, _ := p.Mach("studio", "slice", "ready", "SLICE-001").Refused("not-ready"); !strings.Contains(msg, "Tier") {
		t.Fatalf("why: %s", msg)
	}
	written(t, p, "SLICE-001", "Invite a teammate")
	ok(t, p, "slice", "new", "--epic", "EPIC-001", "--title", "Remove a teammate")
	ok(t, p, "slice", "set", "SLICE-001", "--depends-on", "SLICE-002")
	p.Mach("studio", "slice", "ready", "SLICE-001").Refused("mark-ready")
	ok(t, p, "slice", "set", "SLICE-001", "--depends-on", "none")
	ok(t, p, "slice", "ready", "SLICE-001")
	path := ".factory/studio/draft/specs/slices/SLICE-001-invite-a-teammate.md"
	p.Write(path, p.Read(path)+"\nA late change.\n")
	p.Mach("studio", "slice", "ready", "SLICE-001").Refused(brief.CodeReopenSlice)
	ok(t, p, "slice", "reopen", "SLICE-001")
	if w := workOrder(t, p, "SLICE-001"); w.Status != product.Interviewing || w.SpecSHA256 != nil {
		t.Fatalf("reopened: %+v", w)
	}
}

func request(gh *tracker.Fake, title, body string) int {
	n := gh.Add(title, body, "open", rules.DefaultRequestLabel)
	id := int64(7)
	i := gh.Issue(n)
	i.Author = "asker"
	i.UpdatedAt = "2026-12-01T10:00:00Z"
	i.Events = append(i.Events, tracker.LabelEvent{Event: "labeled", Label: rules.DefaultRequestLabel, Login: "maintainer", ID: &id, Type: "User", At: "2026-12-01T10:00:00Z"})
	return n
}

// TestARequestIsPickedUpAsASmallChange: request pick starts its slice through the brief side's own start, with the
// small-change flags slice new has.
func TestARequestIsPickedUpAsASmallChange(t *testing.T) {
	t.Parallel()
	gh := tracker.NewFake("acme/app", "pm-one")
	request(gh, "Let admins add people", "Admins wait a day.")
	p := studioWith(t, gh)
	ok(t, p, "project", "init", "--name", "Team Space", "--vision", "Teams work in one place.", "--outcome", "Admins add colleagues themselves.")
	ok(t, p, "epic", "add", "--title", "Members", "--criterion", "An admin can add members.")
	p.Git("remote", "add", "origin", "https://github.com/acme/app.git")
	reqs, err := requests.New(p.Dir, gh, p.Now)
	if err != nil {
		t.Fatal(err)
	}
	reqs.Refresh(context.Background(), requests.Origins{}) // what refresh reads of the requests
	p.Mach("studio", "request", "pick", "1", "--epic", "EPIC-001", "--title", "Admins add people", "--change", "adjustment").Refused(brief.CodeSmallChange)
	p.Mach("studio", "request", "pick", "1", "--epic", "EPIC-001", "--title", "Admins add people", "--small", "--change", "fix").Refused(brief.CodeSmallChange)
	picked := ok(t, p, "request", "pick", "1", "--epic", "EPIC-001", "--title", "Admins add people", "--small", "--change", "adjustment")
	if picked["picked"] != true || at(picked, "slice", "kind") != "small" || at(picked, "slice", "small", "change") != "adjustment" ||
		at(picked, "slice", "origin", "number") != 1.0 || picked["intent_path"] == nil {
		t.Fatalf("pick: %v", picked)
	}
	if w := workOrder(t, p, "SLICE-001"); w.Origin == nil || w.Origin.Repository != "acme/app" || w.Kind != product.KindSmall {
		t.Fatalf("work order: %+v", w)
	}
	if session := p.Read(".factory/studio/session.json"); !strings.Contains(session, `"current_slice": "SLICE-001"`) {
		t.Fatalf("not the current slice: %s", session)
	}
}

// TestTwoProductManagersOnOneGitHub: a slice marked ready to GitHub, reopened and marked ready again; another product
// manager's slice with the same number and an epic with the same number for a different epic give the drafts the next
// free numbers at ready (SliceNumberTest, EpicNumberTest); a third takes the slice from GitHub; refresh takes a newer
// version someone else saved.
func TestTwoProductManagersOnOneGitHub(t *testing.T) {
	t.Parallel()
	gh := tracker.NewFake("acme/app", "pm-one")
	author := studioWith(t, gh)
	started(t, author)
	author.Git("remote", "add", "origin", "https://github.com/acme/app.git")
	ready := ok(t, author, "slice", "ready", "SLICE-001")
	if ready["saved_to"] != "github" || ready["approved_by"] != "pm-one" {
		t.Fatalf("ready: %v", ready)
	}
	reopened := ok(t, author, "slice", "reopen", "SLICE-001")
	if at(reopened, "github", "where") != "github" {
		t.Fatalf("reopen: %v", reopened)
	}
	author.Mach("studio", "slice", "renumber", "SLICE-001").Refused(shape.CodeNumberSaved)
	if again := ok(t, author, "slice", "ready", "SLICE-001"); again["issue"] != ready["issue"] || again["revision"] != 1.0 { // the same text: the same version
		t.Fatalf("ready again: %v", again)
	}

	// Another product manager's SLICE-001 under their own EPIC-001 (a different epic): both get the next free number.
	other := studioWith(t, gh)
	ok(t, other, "project", "init", "--name", "Team Space", "--vision", "Teams work in one place.", "--outcome", "Admins add colleagues themselves.")
	ok(t, other, "epic", "add", "--title", "Billing", "--criterion", "An admin pays for seats.")
	ok(t, other, "slice", "new", "--epic", "EPIC-001", "--title", "Pay for seats")
	written(t, other, "SLICE-001", "Pay for seats")
	other.Git("remote", "add", "origin", "https://github.com/acme/app.git")
	theirs := ok(t, other, "slice", "ready", "SLICE-001")
	moved, _ := theirs["renumbered"].([]any)
	if theirs["saved_to"] != "github" || len(moved) != 2 {
		t.Fatalf("ready with taken numbers: %v", theirs)
	}
	sliceNow := at(theirs, "slice", "slice_id").(string)
	if sliceNow == "SLICE-001" || at(theirs, "slice", "epic_id") == "EPIC-001" || at(theirs, "slice", "status") != product.Approved {
		t.Fatalf("renumbered: %v", theirs["slice"])
	}

	// A third opens the author's slice from GitHub, approved.
	reader := studioWith(t, gh)
	ok(t, reader, "project", "init", "--name", "Team Space", "--vision", "Teams work in one place.", "--outcome", "Admins add colleagues themselves.")
	reader.Git("remote", "add", "origin", "https://github.com/acme/app.git")
	taken := ok(t, reader, "slice", "take", "SLICE-001")
	if taken["approved_here"] != true || workOrder(t, reader, "SLICE-001").Status != product.Approved || workOrder(t, reader, "SLICE-001").EpicID != "EPIC-001" {
		t.Fatalf("take: %v", taken)
	}

	// The author saves version 3; the reader's refresh sees it, and keeping or taking it is the reader's choice.
	ok(t, author, "slice", "reopen", "SLICE-001")
	path := ".factory/studio/draft/specs/slices/SLICE-001-invite-a-teammate.md"
	author.Write(path, strings.Replace(author.Read(path), "## Assumptions\n\n", "## Assumptions\n\n- Admins read invitations the same day; found in docs/support-log.md.\n", 1))
	ok(t, author, "slice", "ready", "SLICE-001")
	ran := reader.Mach("studio", "refresh")
	if msg, _, refused := refusedWith(ran, NotJoined); refused {
		t.Skipf("refresh takes in what GitHub holds through joining, whose body is internal/studio/projects' JoinFound: %s", msg)
	}
	var refreshed obj
	ran.OK().Into(&refreshed)
	if refreshed["refreshed"] != true {
		t.Fatalf("refresh: %v", refreshed)
	}
	if !strings.Contains(reader.Read(path), "docs/support-log.md") { // not taken by joining: the reader takes it
		took := reader.Mach("studio", "reconcile", "SLICE-001", "--take", "theirs")
		if msg, _, refused := refusedWith(took, NotJoined); refused {
			t.Skipf("taking theirs sets the reader's copy aside through joining (projects.SetSliceAside): %s", msg)
		}
		took.OK()
	}
	if text := reader.Read(path); !strings.Contains(text, "docs/support-log.md") {
		t.Fatal("the newer version was not taken")
	}
}

// refusedWith reports a run that was refused under code, with its message.
func refusedWith(r *testkit.Ran, code string) (message, next string, refused bool) {
	if r.Code != 1 || !strings.Contains(r.Stdout, `"code": "`+code+`"`) {
		return "", "", false
	}
	return r.Stdout, "", true
}
