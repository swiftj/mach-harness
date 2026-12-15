package studio

import (
	"slices"
	"strings"
	"testing"

	"mach/internal/config"
	"mach/internal/issues/rules"
	"mach/internal/studio/shape/tracker"
	"mach/internal/testkit"
)

// Tighter epics (0.52.0): who sees a difference and what will be demonstrated, kept with the epic and written to its
// issue; scope notes for an epic that names a bare capability and for a slice that keeps growing; and moving a slice
// to another epic, or splitting an epic, in any state, here and on GitHub.

func notes(v any) []string {
	var out []string
	for _, n := range list(v) {
		out = append(out, n.(string))
	}
	return out
}

func epicRow(t *testing.T, p *testkit.Project, id string) obj {
	t.Helper()
	for _, r := range list(ok(t, p, "status")["epics"]) {
		if at(r, "epic_id") == id {
			return r.(obj)
		}
	}
	t.Fatalf("no status row for %s", id)
	return nil
}

func epicIssue(t *testing.T, gh *tracker.Fake, id string) *tracker.FakeIssue {
	t.Helper()
	for _, i := range issuesLabelled(gh, "mach:epic") {
		if _, got, _ := rules.ProductMarker(i.Body); got == id {
			return i
		}
	}
	t.Fatalf("no issue for %s", id)
	return nil
}

// TestAnEpicKeepsWhoItIsForAndWhatWillBeShown: --for and --demo are kept in the PM's words, shown in status, cleared
// with "", and written to the epic's issue under its criteria; a change reaches the issue the next time a slice of it
// is marked ready, as a changed criterion does.
func TestAnEpicKeepsWhoItIsForAndWhatWillBeShown(t *testing.T) {
	t.Parallel()
	gh := hub()
	a := pmOn(t, gh)
	ok(t, a, "project", "init", "--id", "team-space", "--name", "Team Space", "--vision", "Teams work together.", "--outcome", "Teams can work together")
	added := ok(t, a, "epic", "add", "--title", "Invite teammates to a team space", "--criterion", "Only invited people can join",
		"--for", "Team admins", "--demo", "  An admin invites a teammate who then joins  ")
	if at(added, "epic", "for") != "Team admins" || at(added, "epic", "demo") != "An admin invites a teammate who then joins" || len(notes(added["scope_notes"])) != 0 {
		t.Fatalf("epic add: %v", added)
	}
	row := epicRow(t, a, "EPIC-001")
	if row["for"] != "Team admins" || row["demo"] != "An admin invites a teammate who then joins" || len(notes(row["scope_notes"])) != 0 {
		t.Fatalf("status row: %v", row)
	}
	id := drafted(t, a, "Invite a teammate")
	readyAs(t, a, id)
	issue := epicIssue(t, gh, "EPIC-001")
	if forWho, demo := rules.EpicAnswers(issue.Body); forWho != "Team admins" || demo != "An admin invites a teammate who then joins" {
		t.Fatalf("epic issue: %q", issue.Body)
	}
	if got := rules.EpicCriteria(issue.Body); !is(got, "Only invited people can join") {
		t.Fatalf("criteria: %v", got)
	}
	set := ok(t, a, "epic", "set", "EPIC-001", "--for", "", "--demo", "An admin invites two teammates")
	if _, has := at(set, "epic").(obj)["for"]; has || at(set, "epic", "demo") != "An admin invites two teammates" {
		t.Fatalf("epic set: %v", set)
	}
	if epicRow(t, a, "EPIC-001")["for"] != nil {
		t.Fatal("a cleared answer is still shown")
	}
	second := drafted(t, a, "Remove a teammate")
	readyAs(t, a, second)
	if forWho, demo := rules.EpicAnswers(epicIssue(t, gh, "EPIC-001").Body); forWho != "" || demo != "An admin invites two teammates" {
		t.Fatalf("epic issue after the change: %q", epicIssue(t, gh, "EPIC-001").Body)
	}
	ok(t, a, "refresh")
	if row := epicRow(t, a, "EPIC-001"); row["changed_elsewhere"] != nil {
		t.Fatalf("the epic's own change reads as someone else's: %v", row)
	}
	ok(t, a, "validate")
}

// TestAnEpicThatNamesACapabilityGetsOneSuggestion: a bare capability title, or criteria that name nothing particular,
// get a note that says what is missing with a pattern; anything that names a kind, or an answer to either question,
// says nothing; nothing is refused and the title stands.
func TestAnEpicThatNamesACapabilityGetsOneSuggestion(t *testing.T) {
	t.Parallel()
	a := studioWith(t, nil)
	ok(t, a, "project", "init", "--id", "team-space", "--name", "Team Space", "--vision", "Teams work together.", "--outcome", "Teams can work together")
	cases := []struct {
		title    string
		criteria []string
		extra    []string
		want     []string
	}{
		{"Define a Rule", []string{"Refund policies are checked before a payout"}, nil,
			[]string{"This epic names a capability, not an outcome. Say whose rules, or which kind, it covers first, such as 'Define <which rules> as rules', so it can be demonstrated and accepted."}},
		{"Manage users", []string{"A user can be added", "Users can be edited"}, nil,
			[]string{"names a capability, not an outcome. Say whose users", "Its criteria say the capability works, but none names a particular kind of data, user or situation."}},
		{"Reporting", []string{"Finance sees overdue invoices by region"}, nil, []string{"Say who it is for, or which kind, it covers first, such as 'Reporting for <whom>'"}},
		{"Define Refund Policies as Rules", []string{"A rule can be defined"}, nil, nil},
		{"Manage users", []string{"A user can be added"}, []string{"--for", "Team admins"}, nil},
		{"Manage users", nil, []string{"--demo", "An admin adds a member"}, nil},
	}
	for _, c := range cases {
		args := []string{"epic", "add", "--title", c.title}
		for _, cr := range c.criteria {
			args = append(args, "--criterion", cr)
		}
		got := ok(t, a, append(args, c.extra...)...)
		said := notes(got["scope_notes"])
		if at(got, "epic", "title") != c.title || len(said) != len(c.want) {
			t.Fatalf("%s %v: %v", c.title, c.extra, said)
		}
		for i, w := range c.want {
			contains(t, c.title, said[i], w)
			if strings.ContainsAny(said[i], "–—") {
				t.Fatalf("a dash in %q", said[i])
			}
		}
		row := epicRow(t, a, at(got, "epic", "epic_id").(string))
		if !slices.Equal(notes(row["scope_notes"]), said) {
			t.Fatalf("status says otherwise: %v", row["scope_notes"])
		}
	}
	// A deferred epic is not nudged, and changing the title to name its kind clears the note.
	ok(t, a, "epic", "set", "EPIC-001", "--status", "deferred")
	if len(notes(epicRow(t, a, "EPIC-001")["scope_notes"])) != 0 {
		t.Fatal("a deferred epic was nudged")
	}
	set := ok(t, a, "epic", "set", "EPIC-002", "--title", "Manage club members", "--criterion", "A club secretary can add a member")
	if len(notes(set["scope_notes"])) != 0 {
		t.Fatalf("a narrower epic was nudged: %v", set["scope_notes"])
	}
}

// TestADraftMovesToAnotherEpicHereAlone: a draft moves at once, last in its new epic or before one of its slices,
// keeping its ID; GitHub is never asked; the old order no longer lists it.
func TestADraftMovesToAnotherEpicHereAlone(t *testing.T) {
	t.Parallel()
	gh := hub()
	a := pmOn(t, gh)
	first, second, _ := three(t, a)
	ok(t, a, "epic", "add", "--title", "Billing for team spaces", "--criterion", "Invoices are sent")
	other := draftedIn(t, a, "EPIC-002", "Send an invoice")
	asked := untouched(t, gh)
	moved := ok(t, a, "slice", "move", second, "--to-epic", "EPIC-002", "--before", other)
	if moved["moved"] != second || moved["from_epic"] != "EPIC-001" || moved["epic_id"] != "EPIC-002" || moved["position"] != 1.0 ||
		moved["github"] != "not_needed" || len(list(moved["warned"])) != 0 || moved["jira"] != nil || moved["factory_authorized"] != false {
		t.Fatalf("move: %v", moved)
	}
	contains(t, "note", moved["note"].(string), second+" is now in EPIC-002, at place 1 of 2. "+second+" keeps its ID")
	contains(t, "note", moved["note"].(string), "It reaches GitHub under EPIC-002 when it is marked ready.")
	if workOrder(t, a, second).EpicID != "EPIC-002" {
		t.Fatal("the work order did not move")
	}
	var ids []string
	for _, s := range list(at(moved, "from_order", "slices")) {
		ids = append(ids, at(s, "slice_id").(string))
	}
	if slices.Contains(ids, second) || !slices.Contains(ids, first) {
		t.Fatalf("old epic's order: %v", ids)
	}
	ok(t, a, "slice", "move", first, "--to-epic", "EPIC-002")
	if row := statusRow(t, a, first); row["epic_id"] != "EPIC-002" || row["move_warning"] != nil {
		t.Fatalf("status row: %v", row)
	}
	asked()
	_, words := refusedAny(t, a, "slice", "move", first, "--to-epic", "EPIC-002")
	contains(t, "same epic", words, first+" is already in EPIC-002. Nothing was changed.")
	_, words = refusedAny(t, a, "slice", "move", first, "--to-epic", "EPIC-009")
	contains(t, "no epic", words, "No epic EPIC-009 is in this workspace")
	_, words = refusedAny(t, a, "slice", "move", first, "--to-epic", "EPIC-001", "--after", other)
	contains(t, "anchor elsewhere", words, other+" is not among the slices of EPIC-001")
	ok(t, a, "validate")
}

// TestAReadySliceMovesOnGitHubAndKeepsItsApproval: its issue names the new epic and sits under the new epic's issue
// (made for it), its approval still holds, and the answer warns, never refuses.
func TestAReadySliceMovesOnGitHubAndKeepsItsApproval(t *testing.T) {
	t.Parallel()
	gh := hub()
	a := pmOn(t, gh)
	first, second, third := three(t, a)
	for _, id := range []string{first, second, third} {
		readyAs(t, a, id)
	}
	ok(t, a, "epic", "add", "--title", "Invite teammates by email", "--criterion", "An invited teammate joins")
	warning := statusRow(t, a, second)["move_warning"]
	contains(t, "move warning", warning.(string), second+" is marked ready, so the builders may already have taken it in under EPIC-001.")
	issue := sliceIssues(gh, second)[0]
	before := issue.Body
	moved := ok(t, a, "slice", "move", second, "--to-epic", "EPIC-002")
	if moved["github"] != "in_place" || !slices.Equal(notes(moved["warned"]), []string{warning.(string)}) {
		t.Fatalf("move: %v", moved)
	}
	newEpic := epicIssue(t, gh, "EPIC-002")
	marker := rules.ParseSliceBody(issue.Body)
	if marker == nil || marker.Epic != newEpic.Number || !marker.Intact || marker.Revision != rules.ParseSliceBody(before).Revision {
		t.Fatalf("the issue's marker: %q", issue.Body)
	}
	if strings.Replace(before, "epic=#"+itoa(rules.ParseSliceBody(before).Epic), "epic=#"+itoa(newEpic.Number), 1) != issue.Body {
		t.Fatal("more than the epic in the issue's body changed")
	}
	if issue.Parent != newEpic.Number || slices.Contains(epicIssue(t, gh, "EPIC-001").Children, issue.Number) {
		t.Fatalf("parent: %d", issue.Parent)
	}
	contains(t, "note", moved["note"].(string), "On GitHub its issue is now under EPIC-002's issue (#"+itoa(newEpic.Number)+")")
	refreshed := ok(t, a, "refresh")
	if refreshed["epic_moves"] != nil {
		t.Fatalf("nothing waited, yet: %v", refreshed["epic_moves"])
	}
	row := statusRow(t, a, second)
	if row["epic_id"] != "EPIC-002" || at(row, "github", "changed_on_github") != false || at(row, "github", "progress") != "ready_to_build" {
		t.Fatalf("status row after refresh: %v", row)
	}
	ok(t, a, "validate")
}

// TestAMoveWaitsForGitHubAndIsFinishedAtTheNextRefresh: with GitHub out of reach the move stands here and its write
// waits; the next refresh puts it in place.
func TestAMoveWaitsForGitHubAndIsFinishedAtTheNextRefresh(t *testing.T) {
	t.Parallel()
	gh := hub()
	a := pmOn(t, gh)
	first, _, _ := three(t, a)
	readyAs(t, a, first)
	ok(t, a, "epic", "add", "--title", "Invite teammates by email", "--criterion", "An invited teammate joins")
	gh.NoTool = true
	moved := ok(t, a, "slice", "move", first, "--to-epic", "EPIC-002")
	if moved["github"] != "waiting" || workOrder(t, a, first).EpicID != "EPIC-002" {
		t.Fatalf("move: %v", moved)
	}
	contains(t, "note", moved["note"].(string), "GitHub could not be reached, so its issue moves under EPIC-002's issue at the next refresh, by itself.")
	if at(ledgerObj(t, a), "epic_moves", first, "to") != "EPIC-002" {
		t.Fatalf("ledger: %v", ledgerObj(t, a)["epic_moves"])
	}
	saved := at(ok(t, a, "status"), "saved").(obj)
	if saved["everything_saved"] != false || at(list(saved["not_saved"])[0], "kind") != "epic_move_waiting" {
		t.Fatalf("saved: %v", saved)
	}
	gh.NoTool = false
	refreshed := ok(t, a, "refresh")
	if !slices.Equal(notes(at(refreshed, "epic_moves", "done")), []string{first}) {
		t.Fatalf("refresh: %v", refreshed["epic_moves"])
	}
	if rules.ParseSliceBody(sliceIssues(gh, first)[0].Body).Epic != epicIssue(t, gh, "EPIC-002").Number {
		t.Fatal("the issue was not moved")
	}
	if ledgerObj(t, a)["epic_moves"] != nil {
		t.Fatal("the move still waits")
	}
}

// TestAnEpicIsSplitInOneAct: a new epic with the PM's words, and the named slices moved to it in their order; the
// answer has both epics.
func TestAnEpicIsSplitInOneAct(t *testing.T) {
	t.Parallel()
	gh := hub()
	a := pmOn(t, gh)
	first, second, third := three(t, a)
	readyAs(t, a, first)
	split := ok(t, a, "epic", "split", "EPIC-001", "--title", "Remove and rename teammates", "--criterion", "A removed teammate loses access",
		"--for", "Team admins", "--slice", third, "--slice", second)
	if at(split, "epic", "epic_id") != "EPIC-002" || at(split, "epic", "for") != "Team admins" || at(split, "from_epic", "epic_id") != "EPIC-001" ||
		!slices.Equal(notes(split["moved"]), []string{second, third}) || split["github"] != "not_needed" || len(list(split["orders"])) != 2 {
		t.Fatalf("split: %v", split)
	}
	contains(t, "note", split["note"].(string), "EPIC-002 is added, and "+second+" and "+third+" are moved to it from EPIC-001")
	for _, id := range []string{second, third} {
		if workOrder(t, a, id).EpicID != "EPIC-002" {
			t.Fatalf("%s did not move", id)
		}
	}
	if workOrder(t, a, first).EpicID != "EPIC-001" {
		t.Fatal("a slice not named moved")
	}
	_, words := refusedAny(t, a, "epic", "split", "EPIC-001", "--title", "Something", "--slice", second)
	contains(t, "not in epic", words, second+" is not a slice of EPIC-001 in your workspace. Nothing was changed.")
	if r := a.Mach("studio", "epic", "split", "EPIC-001", "--title", "Something"); r.Code != 2 {
		t.Fatalf("split without a slice: exit %d", r.Code)
	}
	ok(t, a, "validate")
}

// TestAMoveWithoutSubIssuesRewritesTheTaskLists: the issue's epic label and both epics' task lists follow it.
func TestAMoveWithoutSubIssuesRewritesTheTaskLists(t *testing.T) {
	t.Parallel()
	gh := hub()
	gh.SubIssuesOff = true
	a := pmOn(t, gh)
	first, second, _ := three(t, a)
	readyAs(t, a, first)
	readyAs(t, a, second)
	ok(t, a, "epic", "add", "--title", "Invite teammates by email", "--criterion", "An invited teammate joins")
	ok(t, a, "slice", "move", second, "--to-epic", "EPIC-002")
	old, made := epicIssue(t, gh, "EPIC-001"), epicIssue(t, gh, "EPIC-002")
	moved := sliceIssues(gh, second)[0]
	if !moved.HasLabel("mach:epic-"+itoa(made.Number)) || moved.HasLabel("mach:epic-"+itoa(old.Number)) {
		t.Fatalf("labels: %v", moved.Labels)
	}
	if got := rules.EpicTasks(made.Body); !slices.Equal(got, []int{moved.Number}) {
		t.Fatalf("new task list: %v", got)
	}
	if got := rules.EpicTasks(old.Body); slices.Contains(got, moved.Number) || len(got) != 1 {
		t.Fatalf("old task list: %v", got)
	}
}

// TestAMovedSliceSaysWhenItsJiraKeyChanges: a slice without a key of its own carries its epic's; the answer says
// which, and that a slice marked ready carries the new one only once marked ready again.
func TestAMovedSliceSaysWhenItsJiraKeyChanges(t *testing.T) {
	t.Parallel()
	gh := hub()
	a := pmOn(t, gh)
	first, second, _ := three(t, a)
	ok(t, a, "epic", "link", "EPIC-001", "--jira", "TEAM-1")
	ok(t, a, "epic", "add", "--title", "Invite teammates by email", "--criterion", "An invited teammate joins")
	ok(t, a, "epic", "link", "EPIC-002", "--jira", "TEAM-2")
	readyAs(t, a, first)
	moved := ok(t, a, "slice", "move", first, "--to-epic", "EPIC-002")
	if at(moved, "jira", "before") != "TEAM-1" || at(moved, "jira", "after") != "TEAM-2" {
		t.Fatalf("jira: %v", moved["jira"])
	}
	contains(t, "ready", at(moved, "jira", "note").(string), "It was marked ready with TEAM-1; under EPIC-002 it carries TEAM-2 from the next time it is marked ready.")
	draft := ok(t, a, "slice", "move", second, "--to-epic", "EPIC-002")
	contains(t, "draft", at(draft, "jira", "note").(string), "so it carries its epic's: TEAM-2 now, instead of TEAM-1.")
	ok(t, a, "slice", "link", second, "--jira", "OWN-7")
	if back := ok(t, a, "slice", "move", second, "--to-epic", "EPIC-001"); back["jira"] != nil {
		t.Fatalf("a slice with its own key: %v", back["jira"])
	}
}

// TestASliceThatKeepsGrowingSaysSo: reopened twice, or past plan.size.requirements, its status and resume carry one
// note with the two acts; a slice that has not grown carries none.
func TestASliceThatKeepsGrowingSaysSo(t *testing.T) {
	t.Parallel()
	gh := hub()
	a := pmOn(t, gh)
	first, second, _ := three(t, a)
	if len(notes(statusRow(t, a, first)["scope_notes"])) != 0 {
		t.Fatal("a new slice was nudged")
	}
	for range 2 {
		readyAs(t, a, first)
		ok(t, a, "slice", "reopen", first)
	}
	said := notes(statusRow(t, a, first)["scope_notes"])
	if len(said) != 1 {
		t.Fatalf("notes: %v", said)
	}
	contains(t, "grown", said[0], first+" has grown: it was reopened or widened 2 times. A narrower epic, or a split of this slice, would let part of it ship sooner")
	contains(t, "acts", said[0], "(epic split EPIC-001 --title \"<the narrower outcome>\" --slice "+first+")")
	contains(t, "acts", said[0], "(slice move "+first+" --to-epic <EPIC-ID>)")
	if got := notes(ok(t, a, "slice", "resume", first)["scope_notes"]); !slices.Equal(got, said) {
		t.Fatalf("resume: %v", got)
	}
	app := a.Mach("studio", "status", "--app")
	var out obj
	app.OK().Into(&out)
	for _, r := range list(out["slices"]) {
		if at(r, "slice_id") == first {
			for _, n := range notes(at(r, "scope_notes")) {
				if strings.Contains(n, "--") {
					t.Fatalf("a command in the app's words: %q", n)
				}
			}
		}
	}
	cfg := config.Default()
	cfg.Plan.Size.Requirements = 1
	if err := config.Save(a.Dir, cfg); err != nil {
		t.Fatal(err)
	}
	said = notes(statusRow(t, a, second)["scope_notes"])
	if len(said) != 1 {
		t.Fatalf("notes past the limit: %v", said)
	}
	contains(t, "requirements", said[0], "requirements, more than the 1 the project takes in one plan.")
}
