package shape

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"mach/internal/issues/rules"
	"mach/internal/store"
	"mach/internal/studio/shape/handoff"
	"mach/internal/studio/shape/tracker"
)

func readyProject(t *testing.T, gh *tracker.Fake) *studioProject {
	p := newStudio(t, gh)
	p.mem.project()
	p.mem.epic("EPIC-001", "Sign in")
	p.mem.slice("SLICE-001", "EPIC-001", "Sign in with a code", true)
	return p
}

func issuesWith(gh *tracker.Fake, label string) []*tracker.FakeIssue {
	var out []*tracker.FakeIssue
	for n := 1; n < gh.NextIssue; n++ {
		if i := gh.Issues[n]; i != nil && i.HasLabel(label) {
			out = append(out, i)
		}
	}
	return out
}

func TestASliceMarkedReadyIsSavedToGitHubOnce(t *testing.T) {
	t.Parallel()
	gh := tracker.NewFake("acme/app", "pm-one")
	p := readyProject(t, gh)
	out := p.answer("slice", "ready", "SLICE-001")
	if out["saved_to"] != "github" || out["ready"] != true || out["approved_by"] != "pm-one" {
		t.Fatalf("answer: %v", out)
	}
	if got := p.mem.status("SLICE-001"); got != handoff.Approved {
		t.Fatalf("status %s", got)
	}
	projects, epics, slicesOn := issuesWith(gh, "mach:project"), issuesWith(gh, "mach:epic"), issuesWith(gh, "mach:slice")
	if len(projects) != 1 || len(epics) != 1 || len(slicesOn) != 1 {
		t.Fatalf("issues: %d projects, %d epics, %d slices", len(projects), len(epics), len(slicesOn))
	}
	slice := slicesOn[0]
	if !slice.HasLabel("mach:ready") {
		t.Fatalf("labels %v", slice.Labels)
	}
	marker := rules.ParseSliceBody(slice.Body)
	if marker == nil || marker.SliceID != "SLICE-001" || marker.Revision != 1 || marker.Epic != epics[0].Number || !marker.Intact {
		t.Fatalf("marker %+v", marker)
	}
	if got := rules.Approvals(slice.Comments[0].Body); len(got) != 1 || got[0].By != "pm-one" || got[0].SpecSHA256 != marker.SpecSHA256 {
		t.Fatalf("approval %+v", got)
	}
	if !projects[0].Pinned || !slices.Contains(epics[0].Children, slice.Number) {
		t.Fatalf("pinned %v, sub-issues %v", projects[0].Pinned, epics[0].Children)
	}
	l := handoff.LoadLedger(p.Path(".factory", "studio"))
	e := l.Slices["SLICE-001"]
	if deref(e.Saved) != "github" || deref(e.Number) != slice.Number || e.Run != nil || e.Base == nil || e.Base.Revision != 1 {
		t.Fatalf("ledger entry %+v", e)
	}

	// Marking it ready again changes nothing on GitHub: the same issue, no second comment.
	writes := len(gh.Writes)
	again := p.answer("slice", "ready", "SLICE-001")
	if again["issue"] != out["issue"] || len(slice.Comments) != 1 {
		t.Fatalf("again: %v, comments %d", again, len(slice.Comments))
	}
	for _, w := range gh.Writes[writes:] {
		if strings.HasPrefix(w, "create") || strings.HasPrefix(w, "comment") {
			t.Fatalf("a second write: %s", w)
		}
	}
}

func TestWithoutGitHubTheSliceGoesToTheReadyFolder(t *testing.T) {
	t.Parallel()
	p := readyProject(t, nil)
	out := p.answer("slice", "ready", "SLICE-001")
	if out["saved_to"] != "folder" || !strings.Contains(out["why_folder"].(string), "not installed") {
		t.Fatalf("answer %v", out)
	}
	var record handoff.FolderSlice
	if err := store.Read(p.Path(".factory", "studio", "draft", "product", "ready", "SLICE-001", "slice.json"), &record); err != nil {
		t.Fatal(err)
	}
	spec := p.Read(".factory/studio/draft/product/ready/SLICE-001/spec.md")
	if record.Revision != 1 || record.Epic.EpicID != "EPIC-001" || record.SpecSHA256 != rules.SHA256Hex(spec) {
		t.Fatalf("slice.json %+v", record)
	}
	if p.mem.status("SLICE-001") != handoff.Approved {
		t.Fatal("not approved")
	}
	// The same text again keeps its revision.
	again := p.answer("slice", "ready", "SLICE-001")
	if again["revision"].(float64) != 1 {
		t.Fatalf("revision %v", again["revision"])
	}
}

func TestADependencyNotReadyStopsMarkingReady(t *testing.T) {
	t.Parallel()
	p := readyProject(t, nil)
	p.mem.slice("SLICE-002", "EPIC-001", "Remember the device", true, "SLICE-001")
	_, next := p.Mach("studio", "slice", "ready", "SLICE-002").Refused("mark-ready")
	if !strings.Contains(next, "SLICE-001") {
		t.Fatalf("next %q", next)
	}
	p.Mach("studio", "slice", "ready", "SLICE-001").OK()
	p.Mach("studio", "slice", "ready", "SLICE-002").OK()
}

func TestASliceWithOpenQuestionsIsNotMarkedReady(t *testing.T) {
	t.Parallel()
	p := newStudio(t, nil)
	p.mem.project()
	p.mem.epic("EPIC-001", "Sign in")
	p.mem.slice("SLICE-001", "EPIC-001", "Sign in", false)
	msg, _ := p.Mach("studio", "slice", "ready", "SLICE-001").Refused("not-ready")
	if !strings.Contains(msg, "Which provider?") {
		t.Fatalf("message %q", msg)
	}
}

func TestAnInterruptedRunFinishesWithoutMakingAnythingTwice(t *testing.T) {
	t.Parallel()
	gh := tracker.NewFake("acme/app", "pm-one")
	gh.Fail["Comment"] = []*tracker.Failure{{Kind: "network", Reason: "dial tcp: i/o timeout"}}
	p := readyProject(t, gh)
	msg, next := p.Mach("studio", "slice", "ready", "SLICE-001").Refused("finish-ready")
	if !strings.Contains(msg, "stopped part way") || !strings.Contains(next, "nothing will be made twice") {
		t.Fatalf("%q / %q", msg, next)
	}
	if l := handoff.LoadLedger(p.Path(".factory", "studio")); l.Slices["SLICE-001"].Run == nil {
		t.Fatal("the run was not kept")
	}
	p.Mach("studio", "slice", "ready", "SLICE-001").OK()
	if n := len(issuesWith(gh, "mach:slice")); n != 1 {
		t.Fatalf("%d slice issues", n)
	}
	if c := issuesWith(gh, "mach:slice")[0].Comments; len(c) != 1 {
		t.Fatalf("%d comments", len(c))
	}
}

func TestSomeoneElsesSliceWithTheSameNumberGivesYoursTheNextNumber(t *testing.T) {
	t.Parallel()
	gh := tracker.NewFake("acme/app", "pm-one")
	p := readyProject(t, gh)
	body, err := rules.SliceIssueBody(rules.SliceBodyFields{SliceID: "SLICE-001", Revision: 1, Epic: 99, Why: "w\n", Spec: "s\n"})
	if err != nil {
		t.Fatal(err)
	}
	gh.Add("Someone else's", body, "open", "mach:slice")
	out := p.answer("slice", "ready", "SLICE-001")
	renumbered := out["renumbered"].([]any)[0].(map[string]any)
	if renumbered["from"] != "SLICE-001" || renumbered["to"] != "SLICE-002" || !strings.Contains(out["note"].(string), "SLICE-001 is now SLICE-002") {
		t.Fatalf("answer %v", out)
	}
	if p.mem.status("SLICE-002") != handoff.Approved {
		t.Fatal("SLICE-002 is not approved")
	}
}

func TestReopenTakesTheReadyLabelOff(t *testing.T) {
	t.Parallel()
	gh := tracker.NewFake("acme/app", "pm-one")
	p := readyProject(t, gh)
	p.Mach("studio", "slice", "ready", "SLICE-001").OK()
	out := p.answer("slice", "reopen", "SLICE-001")
	slice := issuesWith(gh, "mach:slice")[0]
	if slice.HasLabel("mach:ready") || p.mem.status("SLICE-001") != "interviewing" || !strings.Contains(out["note"].(string), "no longer marked ready") {
		t.Fatalf("labels %v, note %v", slice.Labels, out["note"])
	}
	if e := handoff.LoadLedger(p.Path(".factory", "studio")).Slices["SLICE-001"]; deref(e.Saved) != "withdrawn" {
		t.Fatalf("saved %v", e.Saved)
	}
	p.Mach("studio", "slice", "reopen", "SLICE-001").Refused("not-approved")
}

func TestTakeOpensAnotherProductManagersSliceApproved(t *testing.T) {
	t.Parallel()
	gh := tracker.NewFake("acme/app", "pm-one")
	author := readyProject(t, gh)
	author.Mach("studio", "slice", "ready", "SLICE-001").OK()
	number := issuesWith(gh, "mach:slice")[0].Number

	reader := newStudio(t, gh)
	reader.mem.project()
	out := reader.answer("slice", "take", "SLICE-001")
	if out["approved_here"] != true || out["linked"] != true || int(out["issue"].(float64)) != number {
		t.Fatalf("answer %v", out)
	}
	if reader.mem.status("SLICE-001") != handoff.Approved {
		t.Fatal("not approved here")
	}
	if _, err := os.Stat(reader.Path(".factory", "studio", "draft", "product", "epics", "EPIC-001.json")); err != nil {
		t.Fatal("the epic was not opened here")
	}
	again := reader.answer("slice", "take", "SLICE-001")
	if again["already_in_workspace"] != true {
		t.Fatalf("again %v", again)
	}
}

func TestPrinciplesArePublishedOnTheProjectIssue(t *testing.T) {
	t.Parallel()
	gh := tracker.NewFake("acme/app", "pm-one")
	p := readyProject(t, gh)
	items := []rules.Principle{{ID: "PP-01", Title: "Privacy", Statement: "Personal data MUST NOT leave the region.", Reason: "The law.", Status: "active", Revision: 1}}
	if err := p.mem.needs().SavePrinciples(p.Dir, items, "test"); err != nil {
		t.Fatal(err)
	}
	out := p.answer("principle", "publish")
	if out["saved_to"] != "github" || out["revision"].(float64) != 1 {
		t.Fatalf("answer %v", out)
	}
	project := issuesWith(gh, "mach:project")[0]
	parsed := rules.ParsePrinciplesSection(project.Body)
	if parsed == nil || !parsed.Intact || len(parsed.Principles) != 1 {
		t.Fatalf("section %+v", parsed)
	}
	if a := rules.Principles.Approvals(project.Comments[0].Body); len(a) != 1 || a[0].By != "pm-one" {
		t.Fatalf("approval %+v", a)
	}
	// Marking a slice ready afterwards keeps the principles' section on the project issue.
	p.Mach("studio", "slice", "ready", "SLICE-001").OK()
	if rules.ParsePrinciplesSection(project.Body) == nil {
		t.Fatal("the principles' section was lost")
	}
}

func TestAcceptanceIsRecordedOnceOnTheEpicsIssue(t *testing.T) {
	t.Parallel()
	gh := tracker.NewFake("acme/app", "pm-one")
	p := readyProject(t, gh)
	p.Mach("studio", "slice", "ready", "SLICE-001").OK()
	commit := strings.Repeat("a", 40)
	snapshot := filepath.Join(t.TempDir(), "readiness.json")
	os.WriteFile(snapshot, []byte(`{"release":{"release_id":"r1","commit":"`+commit+`"},"scope":{"epic":{"epic_id":"EPIC-001"}},"outcome":"qualified"}`), 0o644)
	out := p.answer("acceptance", "record", "EPIC-001", "--release", "r1", "--commit", commit, "--decision", "accepted", "--readiness", snapshot)
	if out["already_recorded"] != false {
		t.Fatalf("answer %v", out)
	}
	again := p.answer("acceptance", "record", "EPIC-001", "--release", "r1", "--commit", commit, "--decision", "accepted", "--readiness", snapshot)
	if again["already_recorded"] != true || len(issuesWith(gh, "mach:epic")[0].Comments) != 1 {
		t.Fatalf("again %v", again)
	}
	os.WriteFile(snapshot, []byte(`{"release":{"release_id":"r1","commit":"`+commit+`"},"scope":{"epic":{"epic_id":"EPIC-001"}},"outcome":"not_qualified"}`), 0o644)
	p.Mach("studio", "acceptance", "record", "EPIC-001", "--release", "r1", "--commit", commit, "--decision", "accepted", "--readiness", snapshot).Refused("not-qualified")
}

func TestRefreshSeesANewerVersionSomeoneElseSaved(t *testing.T) {
	t.Parallel()
	gh := tracker.NewFake("acme/app", "pm-one")
	p := readyProject(t, gh)
	p.Mach("studio", "slice", "ready", "SLICE-001").OK()
	slice := issuesWith(gh, "mach:slice")[0]
	// Another product manager saves version 2 on the same issue, with their approval.
	why, spec := "# Intent\n\nOther why\n", "# SLICE-001: Sign in\n\nOther spec\n"
	body, _ := rules.SliceIssueBody(rules.SliceBodyFields{SliceID: "SLICE-001", Revision: 2, Epic: issuesWith(gh, "mach:epic")[0].Number, Why: why, Spec: spec})
	slice.Body = body
	comment, _ := rules.ApprovalComment(rules.ApprovalFields{SliceID: "SLICE-001", Revision: 2, Login: "pm-two", SpecSHA256: rules.SHA256Hex(spec), WhySHA256: rules.SHA256Hex(why)})
	gh.AddComment(slice.Number, "pm-two", comment)
	out := p.answer("refresh")
	if out["refreshed"] != true {
		t.Fatalf("refresh %v", out)
	}
	l := handoff.LoadLedger(p.Path(".factory", "studio"))
	work := handoff.LocalSlice{EpicID: "EPIC-001", Status: handoff.Approved}
	if v := l.SliceView("SLICE-001", &work); !v.NewerElsewhere || deref(v.Progress) != "ready_to_build" {
		t.Fatalf("view %+v", v)
	}
}

func TestWithoutSubIssuesTheEpicListsItsSlicesAsATaskList(t *testing.T) {
	t.Parallel()
	gh := tracker.NewFake("acme/app", "pm-one")
	gh.SubIssuesOff = true
	p := readyProject(t, gh)
	p.Mach("studio", "slice", "ready", "SLICE-001").OK()
	epic := issuesWith(gh, "mach:epic")[0]
	slice := issuesWith(gh, "mach:slice")[0]
	if tasks := rules.EpicTasks(epic.Body); len(tasks) != 1 || tasks[0] != slice.Number {
		t.Fatalf("tasks %v in %q", tasks, epic.Body)
	}
	label, _ := rules.EpicTaskLabel(epic.Number)
	if !slice.HasLabel(label) {
		t.Fatalf("labels %v", slice.Labels)
	}
	if l := handoff.LoadLedger(p.Path(".factory", "studio")); deref(l.Form) != "task_list" {
		t.Fatalf("form %v", l.Form)
	}
}

func TestMovePutsTheOrderInPlace(t *testing.T) {
	t.Parallel()
	gh := tracker.NewFake("acme/app", "pm-one")
	p := readyProject(t, gh)
	p.mem.slice("SLICE-002", "EPIC-001", "Remember the device", true)
	p.Mach("studio", "slice", "ready", "SLICE-001").OK()
	p.Mach("studio", "slice", "ready", "SLICE-002").OK()
	epic := issuesWith(gh, "mach:epic")[0]
	first := epic.Children[0]
	out := p.answer("slice", "move", "SLICE-002", "--first")
	if out["github"] != "in_place" || out["position"].(float64) != 1 {
		t.Fatalf("answer %v", out)
	}
	if epic.Children[1] != first {
		t.Fatalf("children %v", epic.Children)
	}
	p.Mach("studio", "slice", "move", "SLICE-002", "--before", "SLICE-002").Refused("same-slice")
}
