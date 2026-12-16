package studio

import (
	"slices"
	"strings"
	"testing"

	"mach/internal/issues/rules"
	"mach/internal/studio/product"
	"mach/internal/studio/shape/tracker"
	"mach/internal/testkit"
)

// Sharing a plan before anything is ready (0.53.0): the project, its epics and its drafts reach GitHub for the team,
// as proposals the builders leave alone; teammates take them in at a refresh; a shared draft marked ready keeps its
// issue.

func planned(t *testing.T, gh *tracker.Fake) *testkit.Project {
	t.Helper()
	p := studioWith(t, gh)
	started(t, p) // EPIC-001 with SLICE-001 written
	ok(t, p, "epic", "add", "--title", "Billing", "--criterion", "An admin pays for seats.")
	ok(t, p, "slice", "new", "--epic", "EPIC-002", "--title", "Pay for seats") // SLICE-002: a placeholder, nothing drafted
	p.Git("remote", "add", "origin", "https://github.com/acme/app.git")
	return p
}

func issueOf(t *testing.T, gh *tracker.Fake, sliceID string) *tracker.FakeIssue {
	t.Helper()
	var found *tracker.FakeIssue
	for n := 1; n < gh.NextIssue; n++ {
		i := gh.Issue(n)
		if m := rules.ParseSliceBody(i.Body); i != nil && m != nil && m.SliceID == sliceID && i.State == "open" {
			found = i
		}
	}
	if found == nil {
		t.Fatalf("no open issue holds %s", sliceID)
	}
	return found
}

func creates(gh *tracker.Fake) int {
	n := 0
	for _, w := range gh.Writes {
		if strings.HasPrefix(w, "create ") {
			n++
		}
	}
	return n
}

// TestSharingAPlanBeforeAnythingIsReady: a preview writes nothing; sharing makes the project's, each epic's and each
// slice's issue, slices as proposals (label and marker), never ready and with no approval; sharing again writes
// nothing; a change is written to the same issue; marking the shared slice ready makes that issue the ready slice.
func TestSharingAPlanBeforeAnythingIsReady(t *testing.T) {
	t.Parallel()
	gh := tracker.NewFake("acme/app", "pm-one")
	p := planned(t, gh)

	status := ok(t, p, "status")
	if got := at(status, "not_shared", "slices"); len(got.([]any)) != 2 || !strings.Contains(at(status, "not_shared", "note").(string), "2 epics and 2 slices are only on this computer") {
		t.Fatalf("not shared: %v", status["not_shared"])
	}
	preview := ok(t, p, "share", "--dry-run")
	if preview["shared"] != false || preview["made"] != 5.0 || !strings.Contains(preview["note"].(string), "This makes 5 issues on GitHub: the project, 2 epics and 2 slices.") {
		t.Fatalf("preview: %v", preview)
	}
	if len(gh.Writes) != 0 {
		t.Fatalf("a preview wrote: %v", gh.Writes)
	}

	shared := ok(t, p, "share")
	if shared["shared"] != true || shared["made"] != 5.0 || creates(gh) != 5 {
		t.Fatalf("share: %v; writes %v", shared, gh.Writes)
	}
	one, two := issueOf(t, gh, "SLICE-001"), issueOf(t, gh, "SLICE-002")
	for _, i := range []*tracker.FakeIssue{one, two} {
		m := rules.ParseSliceBody(i.Body)
		if !i.HasLabel("mach:slice") || !i.HasLabel(rules.ProposedLabel) || i.HasLabel("mach:ready") || len(i.Comments) != 0 ||
			m.Stage != rules.StageProposed || !m.Intact || i.Parent == 0 {
			t.Fatalf("a proposal: labels %v, comments %d, marker %+v, parent %d", i.Labels, len(i.Comments), m, i.Parent)
		}
	}
	if !strings.Contains(two.Body, rules.PlaceholderLine) || !strings.Contains(one.Body, rules.ProposalSpecHeading) {
		t.Fatalf("bodies: %q / %.300q", two.Body, one.Body)
	}
	if got := at(ok(t, p, "status"), "not_shared", "note"); got != nil {
		t.Fatalf("still not shared: %v", got)
	}

	before := len(gh.Writes)
	if again := ok(t, p, "share"); again["made"] != 0.0 || again["changed"] != 0.0 || len(gh.Writes) != before {
		t.Fatalf("sharing again wrote: %v; %v", again, gh.Writes[before:])
	}

	// A change here is said in status, and sharing again writes it to the same issue.
	path := ".factory/studio/draft/specs/slices/SLICE-001-invite-a-teammate.md"
	p.Write(path, strings.Replace(p.Read(path), "## Assumptions\n\n", "## Assumptions\n\n- Admins read invitations the same day; found in docs/support-log.md.\n", 1))
	if row := sharedRow(t, ok(t, p, "status"), "SLICE-001"); at(row, "shared", "unshared_changes") != true {
		t.Fatalf("unshared changes not said: %v", row["shared"])
	}
	if again := ok(t, p, "share", "--epic", "EPIC-001"); again["changed"] != 1.0 || creates(gh) != 5 || !strings.Contains(issueOf(t, gh, "SLICE-001").Body, "support-log") {
		t.Fatalf("change: %v", again)
	}

	// Marking it ready uses the same issue: the proposal's label off, the ready label and the approval on.
	ready := ok(t, p, "slice", "ready", "SLICE-001")
	after := issueOf(t, gh, "SLICE-001")
	m := rules.ParseSliceBody(after.Body)
	if ready["issue"] != float64(one.Number) || after.Number != one.Number || after.HasLabel(rules.ProposedLabel) || !after.HasLabel("mach:ready") ||
		m.Stage != "" || !m.Intact || len(rules.Approvals(after.Comments[0].Body)) != 1 || ready["revision"] != 1.0 {
		t.Fatalf("ready: %v; labels %v; marker %+v", ready, after.Labels, m)
	}
}

func sharedRow(t *testing.T, status obj, id string) obj {
	t.Helper()
	for _, r := range status["slices"].([]any) {
		if row := r.(obj); row["slice_id"] == id {
			return row
		}
	}
	t.Fatalf("no row for %s", id)
	return nil
}

// TestManyIssuesNeedTheProductManagersConfirm: more than 20 issues to make answers with the preview and needs_confirm;
// --confirm shares them.
func TestManyIssuesNeedTheProductManagersConfirm(t *testing.T) {
	t.Parallel()
	gh := tracker.NewFake("acme/app", "pm-one")
	p := planned(t, gh)
	for i := 0; i < 18; i++ {
		ok(t, p, "slice", "new", "--epic", "EPIC-002", "--title", "Seat rule "+string(rune('a'+i)))
	}
	asked := ok(t, p, "share")
	if asked["needs_confirm"] != true || asked["shared"] != false || asked["made"] != 23.0 || len(gh.Writes) != 0 ||
		!strings.Contains(asked["note"].(string), "This makes 23 issues on GitHub: the project, 2 epics and 20 slices.") {
		t.Fatalf("asked: %v", asked)
	}
	if done := ok(t, p, "share", "--confirm"); done["shared"] != true || creates(gh) != 23 {
		t.Fatalf("confirmed: %v", done)
	}
}

// TestATeammateTakesAProposalInAndRefinesIt: a teammate's refresh brings the shared plan in as drafts; their change,
// shared again, reaches the author's refresh while the author has not changed it; changed on both sides, it is
// newer_elsewhere; withdrawn, the teammate's copy stays, saying so.
func TestATeammateTakesAProposalInAndRefinesIt(t *testing.T) {
	t.Parallel()
	gh := tracker.NewFake("acme/app", "pm-one")
	author := planned(t, gh)
	ok(t, author, "share")

	gh.Login = "pm-two"
	mate := studioWith(t, gh)
	mate.Git("remote", "add", "origin", "https://github.com/acme/app.git")
	ran := mate.Mach("studio", "refresh")
	if msg, _, refused := refusedWith(ran, NotJoined); refused {
		t.Skipf("joining is not wired: %s", msg)
	}
	ran.OK()
	if w := workOrder(t, mate, "SLICE-001"); w.Status == product.Approved || w.EpicID != "EPIC-001" {
		t.Fatalf("the proposal came in as %+v", w)
	}
	if w := workOrder(t, mate, "SLICE-002"); w.Status != product.Draft || w.SpecPath != nil {
		t.Fatalf("the placeholder came in as %+v", w)
	}
	path := ".factory/studio/draft/specs/slices/SLICE-001-invite-a-teammate.md"
	if !strings.Contains(mate.Read(path), "# SLICE-001: Invite a teammate") {
		t.Fatal("the drafted spec did not come in")
	}
	if row := sharedRow(t, ok(t, mate, "status"), "SLICE-001"); at(row, "shared", "issue") == nil || at(row, "shared", "unshared_changes") != false {
		t.Fatalf("shared on the teammate's side: %v", row["shared"])
	}

	// The teammate refines it and shares it again; the author, unchanged, takes it in.
	mate.Write(path, strings.Replace(mate.Read(path), "## Assumptions\n\n", "## Assumptions\n\n- Invitations reach a shared inbox; found in docs/inbox.md.\n", 1))
	if again := ok(t, mate, "share", "SLICE-001"); again["changed"] != 1.0 {
		t.Fatalf("the teammate's share: %v", again)
	}
	gh.Login = "pm-one"
	ok(t, author, "refresh")
	if !strings.Contains(author.Read(path), "docs/inbox.md") {
		t.Fatal("the author did not take the teammate's refinement")
	}

	// Both change it: the author's refresh says newer_elsewhere and keeps the author's text.
	author.Write(path, strings.Replace(author.Read(path), "## Assumptions\n\n", "## Assumptions\n\n- Admins are the only ones who invite; found in docs/roles.md.\n", 1))
	gh.Login = "pm-two"
	mate.Write(path, strings.Replace(mate.Read(path), "## Assumptions\n\n", "## Assumptions\n\n- Invitations expire after a week; found in docs/expiry.md.\n", 1))
	ok(t, mate, "share", "SLICE-001")
	gh.Login = "pm-one"
	ok(t, author, "refresh")
	if text := author.Read(path); !strings.Contains(text, "docs/roles.md") || strings.Contains(text, "docs/expiry.md") {
		t.Fatal("the author's own change was written over")
	}
	if row := sharedRow(t, ok(t, author, "status"), "SLICE-001"); at(row, "github", "newer_elsewhere") != true {
		t.Fatalf("not newer elsewhere: %v", row["github"])
	}

	// The author takes SLICE-002 off GitHub; the teammate's refresh keeps their copy and says so.
	unshared := ok(t, author, "unshare", "SLICE-002")
	two := gh.Issue(int(unshared["issue"].(float64)))
	if two.State != "closed" || len(two.Comments) != 1 || !strings.Contains(two.Comments[0].Body, "mach:unshared") {
		t.Fatalf("unshare: %v; %+v", unshared, two)
	}
	gh.Login = "pm-two"
	refreshed := ok(t, mate, "refresh")
	if note := at(refreshed, "joined", "note"); note == nil || !strings.Contains(note.(string), "SLICE-002 was taken off GitHub by the person who shared it") {
		t.Fatalf("withdrawn not said: %v", refreshed["joined"])
	}
	if workOrder(t, mate, "SLICE-002") == nil {
		t.Fatal("the teammate's copy was lost")
	}
}

// TestAssigningAPlaceholder: an unshared slice is shared first; the issue's assignee is set; a login GitHub will not
// take is kept here as intended, with what to do; status shows who has it, per slice and per epic, and --mine lists
// one's own.
func TestAssigningAPlaceholder(t *testing.T) {
	t.Parallel()
	gh := tracker.NewFake("acme/app", "pm-one")
	gh.Unassignable = map[string]bool{"ghost": true}
	p := planned(t, gh)

	assigned := ok(t, p, "slice", "assign", "SLICE-002", "--to", "pm-two")
	if assigned["on_github"] != true || !strings.Contains(assigned["note"].(string), "SLICE-002 was only on this computer, so MACH shared it first.") {
		t.Fatalf("assign: %v", assigned)
	}
	if i := issueOf(t, gh, "SLICE-002"); !slices.Equal(i.Assignees, []string{"pm-two"}) {
		t.Fatalf("assignees: %v", i.Assignees)
	}
	mine := ok(t, p, "slice", "assign", "SLICE-001", "--to", "me")
	if mine["assigned_to"] != "pm-one" || mine["on_github"] != true {
		t.Fatalf("assign to me: %v", mine)
	}
	refused := ok(t, p, "slice", "assign", "SLICE-001", "--to", "ghost")
	if refused["on_github"] != false || !strings.Contains(refused["note"].(string), "It is kept here as you intended.") || refused["warned"] == nil {
		t.Fatalf("an unassignable login: %v", refused)
	}
	status := ok(t, p, "status")
	if row := sharedRow(t, status, "SLICE-001"); row["assigned_to"] != "ghost" || at(row, "github", "assignment", "on_github") != false {
		t.Fatalf("status row: %v", row)
	}
	var billing obj
	for _, e := range status["epics"].([]any) {
		if e.(obj)["epic_id"] == "EPIC-002" {
			billing = e.(obj)
		}
	}
	if at(billing, "assigned", "pm-two") != 1.0 {
		t.Fatalf("epic counts: %v", billing["assigned"])
	}
	ok(t, p, "slice", "assign", "SLICE-001", "--to", "me")
	listed := ok(t, p, "status", "--mine")
	if rows := listed["slices"].([]any); len(rows) != 1 || rows[0].(obj)["slice_id"] != "SLICE-001" || at(listed, "mine", "login") != "pm-one" {
		t.Fatalf("--mine: %v", listed["slices"])
	}
	if un := ok(t, p, "slice", "unassign", "SLICE-001"); un["assigned_to"] != nil || len(issueOf(t, gh, "SLICE-001").Assignees) != 0 {
		t.Fatalf("unassign: %v", un)
	}
}

// TestASharedNumberIsHeldOnGitHub: a draft whose number a teammate's proposal already holds gets the next free number
// when it is shared.
func TestASharedNumberIsHeldOnGitHub(t *testing.T) {
	t.Parallel()
	gh := tracker.NewFake("acme/app", "pm-one")
	author := planned(t, gh)
	ok(t, author, "share", "--epic", "EPIC-001")

	other := studioWith(t, gh)
	ok(t, other, "project", "init", "--name", "Team Space", "--vision", "Teams work in one place.", "--outcome", "Admins add colleagues themselves.")
	ok(t, other, "epic", "add", "--title", "Members", "--criterion", "An admin can add and remove members.")
	ok(t, other, "slice", "new", "--epic", "EPIC-001", "--title", "Remove a teammate")
	other.Git("remote", "add", "origin", "https://github.com/acme/app.git")
	shared := ok(t, other, "share", "SLICE-001")
	moved, _ := shared["renumbered"].([]any)
	if len(moved) != 1 || at(moved[0], "from") != "SLICE-001" || !strings.Contains(shared["note"].(string), "SLICE-001 was already used on GitHub by another slice") {
		t.Fatalf("share with a held number: %v", shared)
	}
	to := at(moved[0], "to").(string)
	if issueOf(t, gh, to).Title != "Remove a teammate" || issueOf(t, gh, "SLICE-001").Title != "Invite a teammate" {
		t.Fatal("the numbers were not kept apart")
	}
}

// TestAProposalMarkedReadyArrivesAsReady: a teammate holding the shared draft unchanged takes it as ready at the next
// refresh, on the same issue.
func TestAProposalMarkedReadyArrivesAsReady(t *testing.T) {
	t.Parallel()
	gh := tracker.NewFake("acme/app", "pm-one")
	author := planned(t, gh)
	ok(t, author, "share", "--epic", "EPIC-001")
	gh.Login = "pm-two"
	mate := studioWith(t, gh)
	mate.Git("remote", "add", "origin", "https://github.com/acme/app.git")
	ok(t, mate, "refresh")
	if workOrder(t, mate, "SLICE-001").Status == product.Approved {
		t.Fatal("a proposal came in approved")
	}
	gh.Login = "pm-one"
	ready := ok(t, author, "slice", "ready", "SLICE-001")
	gh.Login = "pm-two"
	ok(t, mate, "refresh")
	if w := workOrder(t, mate, "SLICE-001"); w.Status != product.Approved {
		t.Fatalf("the ready slice came in as %s", w.Status)
	}
	if row := sharedRow(t, ok(t, mate, "status"), "SLICE-001"); at(row, "github", "issue") != ready["issue"] || row["shared"] != nil {
		t.Fatalf("status: %v", row["github"])
	}
}

// TestASharePartWayIsFinishedBySharingAgain: what reached GitHub stays and is named, what waits is named, and sharing
// again makes only what is missing.
func TestASharePartWayIsFinishedBySharingAgain(t *testing.T) {
	t.Parallel()
	gh := tracker.NewFake("acme/app", "pm-one")
	p := planned(t, gh)
	gh.Fail["Create"] = []*tracker.Failure{nil, nil, nil, nil, {Kind: "network", Reason: "connection reset"}}
	msg, _ := p.Mach("studio", "share").Refused("share-stopped")
	if !strings.Contains(msg, "Shared so far: SLICE-001.") || !strings.Contains(msg, "Still only on this computer: SLICE-002.") {
		t.Fatalf("stopped: %s", msg)
	}
	if done := ok(t, p, "share"); done["made"] != 1.0 || creates(gh) != 5 {
		t.Fatalf("finished: %v; %v", done, gh.Writes)
	}
}

// TestASharedDraftIsNotChangedOnGitHubAfterARefresh: a shared draft has no approval, so a refresh never marks it as
// changed on GitHub after its approval, on the sharer's side or a teammate's; one a teammate changed is
// newer_elsewhere instead.
func TestASharedDraftIsNotChangedOnGitHubAfterARefresh(t *testing.T) {
	t.Parallel()
	gh := tracker.NewFake("acme/app", "pm-one")
	author := planned(t, gh)
	ok(t, author, "share")
	ok(t, author, "refresh")
	gh.Login = "pm-two"
	mate := studioWith(t, gh)
	mate.Git("remote", "add", "origin", "https://github.com/acme/app.git")
	ok(t, mate, "refresh")
	for _, p := range []*testkit.Project{author, mate} {
		for _, id := range []string{"SLICE-001", "SLICE-002"} {
			row := sharedRow(t, ok(t, p, "status"), id)
			if at(row, "github", "changed_on_github") != false || at(row, "github", "newer_elsewhere") != false {
				t.Fatalf("%s: %v", id, row["github"])
			}
		}
	}
	path := ".factory/studio/draft/specs/slices/SLICE-001-invite-a-teammate.md"
	mate.Write(path, strings.Replace(mate.Read(path), "## Assumptions\n\n", "## Assumptions\n\n- Invitations reach a shared inbox; found in docs/inbox.md.\n", 1))
	ok(t, mate, "share", "SLICE-001")
	author.Write(path, strings.Replace(author.Read(path), "## Assumptions\n\n", "## Assumptions\n\n- Admins invite; found in docs/roles.md.\n", 1))
	gh.Login = "pm-one"
	ok(t, author, "refresh")
	if row := sharedRow(t, ok(t, author, "status"), "SLICE-001"); at(row, "github", "changed_on_github") != false || at(row, "github", "newer_elsewhere") != true {
		t.Fatalf("changed by the teammate: %v", row["github"])
	}
}

// TestAWithdrawnDraftKeepsItsNumber: once the person who shared a draft takes it off GitHub, the teammate's copy is
// withdrawn, never number_taken by its own closed issue, no renumbering is offered, and it is marked ready under its
// own number.
func TestAWithdrawnDraftKeepsItsNumber(t *testing.T) {
	t.Parallel()
	gh := tracker.NewFake("acme/app", "pm-one")
	author := planned(t, gh)
	ok(t, author, "share", "--epic", "EPIC-001")
	gh.Login = "pm-two"
	mate := studioWith(t, gh)
	mate.Git("remote", "add", "origin", "https://github.com/acme/app.git")
	ok(t, mate, "refresh")
	gh.Login = "pm-one"
	ok(t, author, "unshare", "SLICE-001")
	gh.Login = "pm-two"
	ok(t, mate, "refresh")
	status := ok(t, mate, "status")
	row := sharedRow(t, status, "SLICE-001")
	if at(row, "github", "number_taken") != false || at(row, "shared", "withdrawn") == nil {
		t.Fatalf("withdrawn: %v", row["github"])
	}
	for _, a := range status["next_actions"].([]any) {
		if k := at(a, "kind"); k == "renumber_slice" {
			t.Fatalf("renumbering offered: %v", a)
		}
	}
	ready := ok(t, mate, "slice", "ready", "SLICE-001")
	if ready["renumbered"] != nil || at(ready, "slice", "slice_id") != "SLICE-001" {
		t.Fatalf("ready: %v", ready)
	}
}

// TestUnshareOnAReadySliceChangesNothing: a slice marked ready is on the builders' list, not shared; unshare refuses and
// names slice reopen.
func TestUnshareOnAReadySliceChangesNothing(t *testing.T) {
	t.Parallel()
	gh := tracker.NewFake("acme/app", "pm-one")
	p := planned(t, gh)
	ready := ok(t, p, "slice", "ready", "SLICE-001")
	before := len(gh.Writes)
	msg, next := p.Mach("studio", "unshare", "SLICE-001").Refused("ready-not-shared")
	if !strings.Contains(msg, "is marked ready for the builders") || !strings.Contains(next, "slice reopen SLICE-001") || len(gh.Writes) != before ||
		gh.Issue(int(ready["issue"].(float64))).State != "open" {
		t.Fatalf("refusal: %s / %s", msg, next)
	}
}
