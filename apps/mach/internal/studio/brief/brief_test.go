package brief

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mach/internal/cli"
	"mach/internal/slice"
	"mach/internal/studio/product"
	"mach/internal/studio/shape/handoff"
	"mach/internal/studio/shape/tracker"
	"mach/internal/testkit"
	"mach/internal/work"
)

// studio is a scratch project with the brief side's commands. Its GitHub is an empty Fake unless one is given: no
// repository, so the hand-off uses the ready folder and gh is never started.
func studio(t *testing.T, n Needs) *testkit.Project {
	t.Helper()
	p := testkit.New(t)
	if n.GitHub == nil {
		n.GitHub = tracker.NewFake("", "pm")
	}
	p.Root = &cli.Command{Name: "mach", Sub: Commands(n)}
	return p
}

type obj = map[string]any

func answer(t *testing.T, r *testkit.Ran) obj {
	t.Helper()
	var v obj
	r.OK().Into(&v)
	return v
}

func path(v any, keys ...string) any {
	for _, k := range keys {
		m, ok := v.(obj)
		if !ok {
			return nil
		}
		v = m[k]
	}
	return v
}

func specText(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "slice", "testdata", "SLICE-001-invite-teammate.md"))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

const why = `# Intent: Invite a teammate by email

- **Slice:** SLICE-001
- **Status:** Draft

## Why

Admins wait a day for support to add a colleague.

## Goal ancestry

- **Goal:** Teams grow without asking support.

## Constraints

- None.

## Risk

- **Tier:** Medium
- **Reason:** It touches who can see a workspace.

## Deferred work

- None.
`

// defined is a project with one epic.
func defined(t *testing.T, p *testkit.Project) {
	t.Helper()
	p.Mach("project", "init", "--name", "Team Space", "--vision", "Teams work in one place.", "--outcome", "Admins add colleagues themselves.").OK()
	p.Mach("epic", "add", "--title", "Members", "--criterion", "An admin can add and remove members.").OK()
}

func readJSON(t *testing.T, path string) obj {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var v obj
	if err := json.Unmarshal(data, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

// TestFullSession: a project, an epic, a slice interviewed, its spec and why written, checked ready for approval.
func TestFullSession(t *testing.T) {
	t.Parallel()
	p := studio(t, Needs{})
	made := answer(t, p.Mach("project", "init", "--name", "Team Space", "--vision", "Teams work in one place.", "--outcome", "Admins add colleagues themselves."))
	if got := path(made, "project", "project_id"); got != "team-space" {
		t.Fatalf("project ID made from the name: %v", got)
	}
	p.Mach("project", "init", "--name", "Again", "--vision", "v", "--outcome", "o").Refused(CodeProjectDefined)
	epic := answer(t, p.Mach("epic", "add", "--title", "Members", "--criterion", "An admin can add members."))
	if path(epic, "epic", "epic_id") != "EPIC-001" || path(epic, "epic", "status") != "open" {
		t.Fatalf("epic: %v", epic)
	}
	started := answer(t, p.Mach("slice", "new", "--epic", "EPIC-001", "--title", "Invite a teammate"))
	if path(started, "slice", "slice_id") != "SLICE-001" || path(started, "slice", "status") != "draft" {
		t.Fatalf("slice: %v", started)
	}
	if next := path(started, "ids", "next").([]any); next[0] != "SLICE-002" || len(next) != 6 {
		t.Fatalf("the next free IDs: %v", next)
	}
	resumed := answer(t, p.Mach("slice", "resume"))
	if path(resumed, "slice", "status") != "interviewing" || path(resumed, "check") != nil {
		t.Fatalf("resume takes the current slice and opens the interview: %v", resumed)
	}
	p.Write(".factory/studio/draft/specs/slices/SLICE-001-invite-teammate.md", specText(t))
	p.Write(".factory/studio/draft/product/intents/SLICE-001.md", why)
	checked := answer(t, p.Mach("slice", "check", "SLICE-001"))
	if checked["ready"] != true || checked["status"] != "ready_for_approval" || path(checked, "counts", "functional_requirements") != 9.0 {
		t.Fatalf("check: %v", checked)
	}
	if _, judged := checked["small_change"]; judged {
		t.Fatalf("a full slice is never judged for size: %v", checked)
	}
	work := readJSON(t, p.Path(".factory/studio/draft/product/slices/SLICE-001.json"))
	if _, has := work["kind"]; has {
		t.Fatalf("no kind on a full slice: %v", work)
	}
	if work["status"] != "ready_for_approval" || work["spec_path"] != "specs/slices/SLICE-001-invite-teammate.md" || work["revision"] != 1.0 {
		t.Fatalf("the check's bookkeeping, with no new revision: %v", work)
	}
	// 0.38.1's byte form: keys sorted, two-space indent.
	raw := p.Read(".factory/studio/draft/product/slices/SLICE-001.json")
	if !strings.HasPrefix(raw, "{\n  \"dependencies\": [],\n  \"epic_id\": \"EPIC-001\",") {
		t.Fatalf("the work order's bytes:\n%s", raw)
	}
	shown := answer(t, p.Mach("slice", "show", "SLICE-001"))
	if shown["editable"] != true || path(shown, "why", "exists") != true || path(shown, "spec", "name") != "SLICE-001-invite-teammate.md" {
		t.Fatalf("show: %v", shown)
	}
	paused := answer(t, p.Mach("slice", "pause", "SLICE-001", "--note", "Ask about reminders next."))
	if paused["resume_with"] != "mach studio slice resume SLICE-001" {
		t.Fatalf("pause: %v", paused)
	}
	if note := path(answer(t, p.Mach("slice", "resume", "SLICE-001")), "resume_note"); note != "Ask about reminders next." {
		t.Fatalf("the note saved at pause: %v", note)
	}
	valid := answer(t, p.Mach("validate"))
	if valid["valid"] != true || path(valid, "counts", "slices") != 1.0 {
		t.Fatalf("validate: %v", valid)
	}
}

// TestACheckThatFindsProblemsAnswersAndRecords: a spec with errors is recorded as interviewing and answered with every
// problem, not ready.
func TestACheckThatFindsProblemsAnswersAndRecords(t *testing.T) {
	t.Parallel()
	p := studio(t, Needs{})
	defined(t, p)
	p.Mach("slice", "new", "--epic", "EPIC-001", "--title", "Invite a teammate").OK()
	var first map[string]any
	p.Mach("slice", "check", "SLICE-001").OK().Into(&first)
	if first["ready"] != false {
		t.Fatalf("no spec, yet ready: %v", first)
	}
	p.Write(".factory/studio/draft/specs/slices/SLICE-001-invite-teammate.md", strings.Replace(specText(t), "## Invariants", "## Invariantz", 1))
	var checked map[string]any
	p.Mach("slice", "check", "SLICE-001").OK().Into(&checked)
	if problems := fmt.Sprint(checked["intent_problems"]); checked["ready"] != false || !strings.Contains(problems, "SLICE-001.md is missing") {
		t.Fatalf("the why's problem is named: %v", checked)
	}
	if work := readJSON(t, p.Path(".factory/studio/draft/product/slices/SLICE-001.json")); work["status"] != "interviewing" {
		t.Fatalf("recorded: %v", work)
	}
}

// TestSliceIDs: the allocator past every slice the project knows; --id only for a reserved ID.
func TestSliceIDs(t *testing.T) {
	t.Parallel()
	p := studio(t, Needs{})
	defined(t, p)
	p.Write("specs/slices/SLICE-001-invite-teammate.md", specText(t)) // a shipped spec that reserves SLICE-002 to SLICE-004
	started := answer(t, p.Mach("slice", "new", "--epic", "EPIC-001", "--title", "Bulk invite", "--id", "SLICE-002"))
	if path(started, "slice", "slice_id") != "SLICE-002" {
		t.Fatalf("a reserved ID is taken: %v", started)
	}
	p.Mach("slice", "new", "--epic", "EPIC-001", "--title", "Again", "--id", "SLICE-002").Refused(CodeSliceID)
	p.Mach("slice", "new", "--epic", "EPIC-001", "--title", "Not reserved", "--id", "SLICE-009").Refused(CodeSliceID)
	next := answer(t, p.Mach("slice", "new", "--epic", "EPIC-001", "--title", "Next"))
	if path(next, "slice", "slice_id") != "SLICE-005" {
		t.Fatalf("past every number taken or reserved: %v", next)
	}
	p.Mach("slice", "new", "--epic", "EPIC-009", "--title", "No epic").Refused(product.CodeNoEpic)
	taken := studio(t, Needs{})
	defined(t, taken)
	m, err := product.Open(taken.Dir)
	if err != nil {
		t.Fatal(err)
	}
	m.Taken = func(prefix string) []int {
		if prefix == "SLICE" {
			return []int{41}
		}
		return nil
	}
	if got := m.NextSliceID(); got != "SLICE-042" {
		t.Fatalf("numbers GitHub holds are skipped: %s", got)
	}
}

// TestASliceMarkedReadyIsNotChanged: a slice approved for engineering is reopened before it is changed.
func TestASliceMarkedReadyIsNotChanged(t *testing.T) {
	t.Parallel()
	p := studio(t, Needs{})
	defined(t, p)
	p.Mach("slice", "new", "--epic", "EPIC-001", "--title", "Invite").OK()
	file := ".factory/studio/draft/product/slices/SLICE-001.json"
	p.Write(file, strings.Replace(p.Read(file), `"status": "draft"`, `"status": "approved_for_engineering"`, 1))
	p.Mach("slice", "set", "SLICE-001", "--title", "Changed").Refused(product.CodeReopenSlice)
	p.Mach("slice", "pause", "SLICE-001", "--note", "x").Refused(product.CodeReopenSlice)
	p.Mach("slice", "link", "SLICE-001", "--jira", "ABC-1").Refused(product.CodeReopenSlice)
	shown := answer(t, p.Mach("slice", "show", "SLICE-001"))
	if shown["editable"] != false || !strings.Contains(shown["edit_refusal"].(string), "reopen") {
		t.Fatalf("show says how to change it: %v", shown)
	}
}

// TestWorkspace: the draft is kept out of git status, and a linked folder is refused.
func TestWorkspace(t *testing.T) {
	t.Parallel()
	p := studio(t, Needs{})
	where := answer(t, p.Mach("where"))
	if where["is_git_repository"] != true || !strings.HasSuffix(where["workspace"].(string), filepath.Join(".factory", "studio", "draft")) {
		t.Fatalf("where: %v", where)
	}
	defined(t, p)
	if status := p.Git("status", "--porcelain", "--untracked-files=all"); strings.Contains(status, ".factory/studio") {
		t.Fatalf("drafts dirty the project's own folder:\n%s", status)
	}
	linked := studio(t, Needs{})
	if err := os.MkdirAll(linked.Path(".factory"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), linked.Path(".factory", "studio")); err != nil {
		t.Fatal(err)
	}
	linked.Mach("status").Refused(product.CodeFolderLink)
}

// TestEpicsAndJira: epic set and link; a slice carries its epic's key when it has none of its own.
func TestEpicsAndJira(t *testing.T) {
	t.Parallel()
	p := studio(t, Needs{})
	defined(t, p)
	set := answer(t, p.Mach("epic", "set", "EPIC-001", "--status", "deferred", "--criterion", "One.", "--criterion", "Two."))
	if path(set, "epic", "status") != "deferred" || path(set, "epic", "revision") != 2.0 {
		t.Fatalf("epic set: %v", set)
	}
	if bad := p.Mach("epic", "set", "EPIC-001", "--status", "closed"); bad.Code != 2 { // argparse's choices: a usage error
		t.Fatalf("epic set --status closed ended with %d: %s%s", bad.Code, bad.Stdout, bad.Stderr)
	}
	if bad := p.Mach("project", "set", "--status", "bogus"); bad.Code != 2 {
		t.Fatalf("project set --status bogus ended with %d: %s%s", bad.Code, bad.Stdout, bad.Stderr)
	}
	p.Mach("epic", "link", "EPIC-001", "--jira", "not a key").Refused(CodeJiraKey)
	answer(t, p.Mach("epic", "link", "EPIC-001", "--jira", "ABC-12"))
	p.Mach("slice", "new", "--epic", "EPIC-001", "--title", "Invite").OK()
	linked := answer(t, p.Mach("slice", "link", "SLICE-001", "--no-jira"))
	if linked["jira"] != "ABC-12" {
		t.Fatalf("the epic's key: %v", linked)
	}
	linked = answer(t, p.Mach("slice", "link", "SLICE-001", "--jira", "XYZ-3"))
	if linked["jira"] != "XYZ-3" || path(linked, "slice", "tracking", "jira") != "XYZ-3" {
		t.Fatalf("its own key: %v", linked)
	}
}

// TestPrinciples: add, wording refused, set makes a new revision, retire, list; publishing through the hand-off.
func TestPrinciples(t *testing.T) {
	t.Parallel()
	p := studio(t, Needs{})
	p.Mach("principle", "add", "--title", "t", "--statement", "s", "--reason", "r").Refused(product.CodeNoProject)
	defined(t, p)
	p.Mach("principle", "add", "--title", "Kept", "--statement", "A published version should not change.", "--reason", "Trust.").Refused(CodeWording)
	added := answer(t, p.Mach("principle", "add", "--title", "Kept", "--statement", "A published version MUST NOT be edited in place.", "--reason", "People rely on it."))
	if path(added, "principle", "id") != "PP-01" || added["published"] != false {
		t.Fatalf("add: %v", added)
	}
	set := answer(t, p.Mach("principle", "set", "PP-01", "--statement", "A published version MUST NOT be changed in place."))
	if path(set, "principle", "revision") != 2.0 {
		t.Fatalf("a changed statement is a new revision: %v", set)
	}
	same := answer(t, p.Mach("principle", "set", "PP-01", "--title", "Unchanged statement"))
	if path(same, "principle", "revision") != 2.0 {
		t.Fatalf("a title is not a new revision: %v", same)
	}
	listed := answer(t, p.Mach("principle", "list"))
	if listed["unpublished_changes"] != true || len(listed["active"].([]any)) != 1 {
		t.Fatalf("list: %v", listed)
	}
	out := answer(t, p.Mach("principle", "publish"))
	if out["saved_to"] != "folder" || !strings.Contains(p.Read(".factory/studio/draft/product/ready/PRINCIPLES/principles.json"), "PP-01") {
		t.Fatalf("publish: %v", out)
	}
	if folder := handoff.ReadyPath(p.Dir, "PRINCIPLES"); out["folder"] != folder {
		t.Fatalf("the folder: %v", out["folder"])
	}
	p.Mach("principle", "retire", "PP-01").OK()
	p.Mach("principle", "retire", "PP-01").Refused(CodeRetired)
	p.Mach("principle", "set", "PP-01", "--title", "x").Refused(CodeRetired)
	again := answer(t, p.Mach("principle", "add", "--title", "Second", "--statement", "Every change MUST be undoable for a day.", "--reason", "Mistakes."))
	if path(again, "principle", "id") != "PP-02" {
		t.Fatalf("an ID is never reused: %v", again)
	}
}

// TestTechnicalNeeds: add, a given says who and when, nothing to say, technology refused, list and revisions.
func TestTechnicalNeeds(t *testing.T) {
	t.Parallel()
	p := studio(t, Needs{})
	defined(t, p)
	added := answer(t, p.Mach("need", "add", "--kind", "people", "--statement", "About three hundred staff use it, busiest on Monday mornings.", "--why", "It sets how large it must be."))
	if path(added, "need", "need_id") != "TN-01" {
		t.Fatalf("add: %v", added)
	}
	p.Mach("need", "add", "--kind", "data", "--statement", "It keeps records in PostgreSQL.", "--why", "x").Refused(CodeWording)
	p.Mach("need", "add", "--kind", "given", "--statement", "It runs on PostgreSQL.", "--why", "x").Refused(CodeNeedKind)
	p.Mach("need", "add", "--kind", "given", "--statement", "It runs on PostgreSQL.", "--why", "Ops know it.", "--said-by", "Ops lead", "--said-on", "2999-01-01").Refused(CodeNeedKind)
	given := answer(t, p.Mach("need", "add", "--kind", "given", "--statement", "It runs on PostgreSQL.", "--why", "Ops know it.", "--said-by", "Ops lead", "--said-on", "2026-11-21"))
	if path(given, "need", "said_by") != "Ops lead" {
		t.Fatalf("a given names technology, with who said it: %v", given)
	}
	p.Mach("need", "none", "--kind", "people").Refused(CodeNeedKind)
	none := answer(t, p.Mach("need", "none", "--kind", "never"))
	if none["changed"] != true {
		t.Fatalf("none: %v", none)
	}
	listed := answer(t, p.Mach("need", "list"))
	unanswered := listed["unanswered"].([]any)
	if len(unanswered) != 3 || listed["unpublished_changes"] != true {
		t.Fatalf("data, connections and priority are left: %v", listed)
	}
	set := answer(t, p.Mach("need", "set", "TN-01", "--statement", "About four hundred staff use it, busiest on Monday mornings."))
	if path(set, "need", "revision") != 2.0 {
		t.Fatalf("a changed statement is a new revision: %v", set)
	}
	p.Mach("need", "set", "TN-01", "--said-by", "x").Refused(CodeNeedKind)
	p.Mach("need", "retire", "TN-01").OK()
	p.Mach("need", "set", "TN-01", "--why", "x").Refused(CodeRetired)
	if published := answer(t, p.Mach("need", "publish")); published["saved_to"] != "folder" || published["issue"] != nil {
		t.Fatalf("published to the folder: %v", published)
	}
	file := readJSON(t, p.Path(".factory/studio/draft/product/needs.json"))
	if len(file["needs"].([]any)) != 2 || file["none"].([]any)[0] != "never" {
		t.Fatalf("needs.json: %v", file)
	}
	if v := answer(t, p.Mach("validate")); v["valid"] != true {
		t.Fatalf("needs.json is in the form the validator reads: %v", v)
	}
}

const prdText = `# Team Space PRD

Teams need one place.

## Inviting

Admins invite colleagues by email.
An invitation expires after a week.

## Removing

Admins remove members.

## Pricing

Seats cost money.
`

// TestPRD: import, map, settle, apply, draft and confirm answers, and what the check asks of a slice made from a PRD.
func TestPRD(t *testing.T) {
	t.Parallel()
	p := studio(t, Needs{})
	defined(t, p)
	p.Write("notes.pdf", "x")
	p.Mach("prd", "import", p.Path("notes.pdf")).Refused(CodeDocument)
	p.Write("prd.md", prdText)
	imported := answer(t, p.Mach("prd", "import", p.Path("prd.md")))
	if path(imported, "prd", "prd_id") != "PRD-01" || len(imported["sections"].([]any)) != 4 {
		t.Fatalf("import: %v", imported)
	}
	if again := answer(t, p.Mach("prd", "import", p.Path("prd.md"))); again["already_imported"] != true {
		t.Fatalf("the same document again: %v", again)
	}
	shown := answer(t, p.Mach("prd", "show", "PRD-01", "--lines", "5-7"))
	if !strings.Contains(shown["fenced"].(string), "<<<PRD-DATA id=PRD-01") || !strings.Contains(shown["fenced"].(string), "    7| Admins invite colleagues") {
		t.Fatalf("show: %v", shown)
	}
	p.Write("bad-map.json", `{"slices": [{"key": "SLICE-1", "title": "x", "scope": "y", "epic": "EPIC-001", "cites": ["99"]}]}`)
	message, _ := p.Mach("prd", "map", "PRD-01", "--from", p.Path("bad-map.json")).Refused(CodeMap)
	if !strings.Contains(message, "not an ID") || !strings.Contains(message, "lines 99 do not exist") && !strings.Contains(message, "not an ID") {
		t.Fatalf("every problem is listed: %s", message)
	}
	p.Write("map.json", `{"epics": [{"key": "E1", "title": "Removing members", "criteria": ["Admins remove members."]}],
		"slices": [{"key": "M1", "title": "Invite by email", "scope": "One invitation by email.", "epic": "EPIC-001", "cites": ["5-8"]},
		           {"key": "M2", "title": "Remove a member", "scope": "Remove one member.", "epic": "E1", "depends_on": ["M1"], "cites": ["10-12"]}]}`)
	mapped := answer(t, p.Mach("prd", "map", "PRD-01", "--from", p.Path("map.json")))
	if mapped["recorded"] != true || mapped["can_apply"] != false {
		t.Fatalf("map: %v", mapped)
	}
	p.Mach("prd", "apply", "PRD-01").Refused(CodeMap)
	p.Mach("prd", "settle", "PRD-01", "--section", "2", "--as", "later").Refused(CodeMap) // cited already
	p.Mach("prd", "settle", "PRD-01", "--section", "1", "--as", "out-of-scope", "--reason", "Background only.").OK()
	p.Mach("prd", "settle", "PRD-01", "--section", "4", "--as", "slice:M9").Refused(CodeMap)
	p.Mach("prd", "settle", "PRD-01", "--section", "4", "--as", "later").OK()
	applied := answer(t, p.Mach("prd", "apply", "PRD-01"))
	made := path(applied, "made").(obj)
	if len(made["epics"].([]any)) != 1 || len(made["slices"].([]any)) != 2 {
		t.Fatalf("apply: %v", applied)
	}
	if again := answer(t, p.Mach("prd", "apply", "PRD-01")); len(path(again, "made", "slices").([]any)) != 0 {
		t.Fatalf("nothing is made twice: %v", again)
	}
	work := readJSON(t, p.Path(".factory/studio/draft/product/slices/SLICE-002.json"))
	if path(work, "source", "map_slice") != "M2" || work["epic_id"] != "EPIC-002" || work["dependencies"].([]any)[0] != "SLICE-001" {
		t.Fatalf("a slice made from the map: %v", work)
	}
	p.Write("answers.json", `{"answers": [{"question": "How long is an invitation good for?", "answer": "A week.", "cites": ["8"]},
		{"question": "Who pays?", "kind": "not_settled"}]}`)
	drafted := answer(t, p.Mach("prd", "draft", "SLICE-001", "--from", p.Path("answers.json")))
	if len(drafted["pending"].([]any)) != 1 || len(drafted["discuss"].([]any)) != 1 {
		t.Fatalf("draft: %v", drafted)
	}
	p.Mach("prd", "confirm", "SLICE-001", "--accept", "2").Refused(CodeMap)
	resumed := answer(t, p.Mach("slice", "resume", "SLICE-001"))
	if !strings.HasPrefix(path(resumed, "prd", "why_line").(string), "- **PRD:** PRD-01 (sha256 ") {
		t.Fatalf("resume carries the PRD: %v", resumed["prd"])
	}
	p.Write(".factory/studio/draft/specs/slices/SLICE-001-invite-teammate.md", specText(t))
	p.Write(".factory/studio/draft/product/intents/SLICE-001.md", why)
	// What a PRD asks of the slice keeps it from being ready, without failing the check (0.38.1's exit code 0).
	if checked := answer(t, p.Mach("slice", "check", "SLICE-001")); checked["ready"] != false || checked["status"] != "interviewing" {
		t.Fatalf("check: %v", checked)
	}
	shown = answer(t, p.Mach("slice", "show", "SLICE-001"))
	problems := path(shown, "check", "prd_problems").([]any)
	if len(problems) != 2 || !strings.Contains(problems[0].(string), "neither accepted nor set aside") {
		t.Fatalf("a pending answer and a why without the PRD's line: %v", problems)
	}
	confirmed := answer(t, p.Mach("prd", "confirm", "SLICE-001", "--accept", "all"))
	if len(confirmed["accepted"].([]any)) != 1 {
		t.Fatalf("confirm: %v", confirmed)
	}
	status := answer(t, p.Mach("prd", "status", "PRD-01"))
	if path(status, "map", "applied") != true || len(status["not_covered"].([]any)) != 0 {
		t.Fatalf("status: %v", status)
	}
}

const designText = `# Architecture

We keep everything in one database.

## Hosting

It runs in one region.
`

// TestDesign: import, map against the required topics, settle a conflict, publish once.
func TestDesign(t *testing.T) {
	t.Parallel()
	p := studio(t, Needs{})
	defined(t, p)
	p.Mach("principle", "add", "--title", "Kept", "--statement", "A published version MUST NOT be edited in place.", "--reason", "People rely on it.").OK()
	p.Write("design.md", designText)
	answer(t, p.Mach("design", "import", p.Path("design.md")))
	shown := answer(t, p.Mach("design", "show", "DES-01"))
	var topics []string
	for _, row := range shown["topics_to_map"].([]any) {
		topics = append(topics, row.(obj)["topic"].(string))
	}
	if len(topics) == 0 {
		t.Fatal("the project's required topics are listed")
	}
	p.Write("short.json", `{"topics": {}}`)
	p.Mach("design", "map", "DES-01", "--from", p.Path("short.json")).Refused(CodeMap)
	entries := []string{}
	for i, topic := range topics {
		if i == 0 {
			entries = append(entries, `"`+topic+`": {"state": "decided", "lines": ["3"], "summary": "One database."}`)
		} else {
			entries = append(entries, `"`+topic+`": {"state": "silent"}`)
		}
	}
	p.Write("map.json", `{"topics": {`+strings.Join(entries, ", ")+`}, "conflicts": [{"lines": ["7"], "against": "PP-01", "note": "One region only."}]}`)
	mapped := answer(t, p.Mach("design", "map", "DES-01", "--from", p.Path("map.json")))
	if len(path(mapped, "map", "unsettled").([]any)) != 1 {
		t.Fatalf("map: %v", mapped)
	}
	p.Mach("design", "publish", "DES-01").Refused(CodeMap)
	settled := answer(t, p.Mach("design", "settle", "DES-01", "--conflict", "1", "--as", "ask-engineer", "--reason", "Not mine to say."))
	if path(settled, "settled", "by") != "the product manager" {
		t.Fatalf("settle: %v", settled)
	}
	published := answer(t, p.Mach("design", "publish", "DES-01"))
	if published["changed"] != true || !p.Exists(".factory/studio/draft/product/ready/DESIGN/DES-01/design.json") {
		t.Fatalf("publish: %v", published)
	}
	if again := answer(t, p.Mach("design", "publish", "DES-01")); again["changed"] != false {
		t.Fatalf("publishing again changes nothing: %v", again)
	}
	if row := answer(t, p.Mach("status"))["designs"].([]any)[0].(obj); row["published"] != true || row["unpublished_changes"] != false {
		t.Fatalf("status shows the design: %v", row)
	}
	remapped := answer(t, p.Mach("design", "map", "DES-01", "--from", p.Path("map.json")))
	if len(remapped["settlements_kept"].([]any)) != 1 {
		t.Fatalf("the same conflict keeps its settlement: %v", remapped)
	}
}

func picture(t *testing.T, path string, side int) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, side, side))
	img.Set(0, 0, color.RGBA{255, 0, 0, 255})
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestMocks: a picture attached to a scenario, refused when it is not one, listed, removed.
func TestMocks(t *testing.T) {
	t.Parallel()
	p := studio(t, Needs{})
	defined(t, p)
	p.Mach("slice", "new", "--epic", "EPIC-001", "--title", "Invite").OK()
	p.Write(".factory/studio/draft/specs/slices/SLICE-001-invite-teammate.md", specText(t))
	shot := filepath.Join(t.TempDir(), "invite.png")
	picture(t, shot, 4)
	p.Write("not-a-picture.png", "hello")
	p.Mach("slice", "mock", "add", "SLICE-001", p.Path("not-a-picture.png")).Refused(CodeMock)
	p.Mach("slice", "mock", "add", "SLICE-001", shot, "--binding").Refused(CodeMock)
	p.Mach("slice", "mock", "add", "SLICE-001", shot, "--for", "AC-09").Refused(CodeMock)
	added := answer(t, p.Mach("slice", "mock", "add", "SLICE-001", shot, "--for", "AC-01", "--binding", "--note", "The invite form."))
	sha := path(added, "mock", "sha256").(string)
	if path(added, "mock", "format") != "png" || path(added, "mock", "width") != 4.0 {
		t.Fatalf("add: %v", added)
	}
	if !p.Exists(".factory/studio/draft/product/mocks/SLICE-001/" + sha + ".png") {
		t.Fatal("the picture is copied into the draft")
	}
	listed := answer(t, p.Mach("slice", "mock", "list", "SLICE-001"))
	if row := listed["mocks"].([]any)[0].(obj); row["problem"] != nil {
		t.Fatalf("a sound mock: %v", row)
	}
	p.Mach("slice", "mock", "remove", "SLICE-001", "abc").Refused(CodeMock)
	p.Mach("slice", "mock", "remove", "SLICE-001", sha[:10]).OK()
	if p.Exists(".factory/studio/draft/product/mocks/SLICE-001") {
		t.Fatal("the picture goes with it")
	}
	if work := readJSON(t, p.Path(".factory/studio/draft/product/slices/SLICE-001.json")); work["mocks"] != nil {
		t.Fatalf("no mocks field once none are left: %v", work)
	}
}

// TestSmallChange: started small, a fix's rule must be in force, widened by the check or on the product manager's word.
func TestSmallChange(t *testing.T) {
	t.Parallel()
	inForce := true
	n := Needs{Shipped: func(_ context.Context, _ string) work.Shipped {
		return work.Shipped{Rules: []slice.ShippedRule{{Rule: "SLICE-001/FR-02", InForce: &inForce}},
			InForce: []work.InForceRule{{Rule: "SLICE-001/FR-02", Kind: "FR", Status: "in force", Text: "The system SHALL send it."}}}
	}}
	p := studio(t, n)
	defined(t, p)
	p.Mach("slice", "new", "--epic", "EPIC-001", "--title", "Fix", "--change", "fix").Refused(CodeSmallChange)
	p.Mach("slice", "new", "--epic", "EPIC-001", "--title", "Fix", "--small", "--change", "fix", "--rule", "SLICE-001/FR-09").Refused(CodeSmallChange)
	fix := answer(t, p.Mach("slice", "new", "--epic", "EPIC-001", "--title", "Fix", "--small", "--change", "fix", "--rule", "SLICE-001/FR-02"))
	if path(fix, "slice", "kind") != "small" || path(fix, "slice", "small", "shipped_rule") != "SLICE-001/FR-02" {
		t.Fatalf("a fix: %v", fix)
	}
	resumed := answer(t, p.Mach("slice", "resume", "SLICE-001"))
	if path(resumed, "small_change", "light_path") != true || path(resumed, "small_change", "limits", "Questions") == nil && path(resumed, "small_change", "rules") == nil {
		t.Fatalf("the short interview: %v", resumed["small_change"])
	}
	// The invitation spec has nine functional requirements: the check widens it, with the rule's sentence.
	p.Write(".factory/studio/draft/specs/slices/SLICE-001-invite-teammate.md", specText(t))
	p.Write(".factory/studio/draft/product/intents/SLICE-001.md", why)
	checked := answer(t, p.Mach("slice", "check", "SLICE-001"))
	if path(checked, "small_change", "widened_now") != true || !strings.Contains(path(checked, "small_change", "widened", "reason").(string), "functional requirements") {
		t.Fatalf("widened by the check: %v", checked["small_change"])
	}
	p.Mach("slice", "widen", "SLICE-001", "--why", "x").Refused(CodeWidened)
	adjust := answer(t, p.Mach("slice", "new", "--epic", "EPIC-001", "--title", "Wording", "--small", "--change", "adjustment"))
	id := path(adjust, "slice", "slice_id").(string)
	p.Mach("slice", "widen", id, "--by-rule", "nonsense").Refused(CodeSmallChange)
	widened := answer(t, p.Mach("slice", "widen", id, "--why", "It grew   in the interview."))
	if path(widened, "slice", "widened", "reason") != "It grew in the interview." {
		t.Fatalf("widened on the product manager's word: %v", widened)
	}
	full := answer(t, p.Mach("slice", "new", "--epic", "EPIC-001", "--title", "Full"))
	p.Mach("slice", "widen", path(full, "slice", "slice_id").(string), "--why", "x").Refused(CodeNotSmall)
	if v := answer(t, p.Mach("validate")); v["valid"] != true {
		t.Fatalf("small records are in the form the validator reads: %v", v)
	}
}

// TestStatus: what to do next, from nothing to a slice being defined; principles shown once there are any.
func TestStatus(t *testing.T) {
	t.Parallel()
	p := studio(t, Needs{})
	kinds := func() []string {
		var out []string
		for _, a := range answer(t, p.Mach("status"))["next_actions"].([]any) {
			out = append(out, a.(obj)["kind"].(string))
		}
		return out
	}
	if got := kinds(); strings.Join(got, ",") != "define_project" {
		t.Fatalf("nothing yet: %v", got)
	}
	p.Mach("project", "init", "--name", "Team Space", "--vision", "v.", "--outcome", "o.").OK()
	if got := kinds(); strings.Join(got, ",") != "add_epic" {
		t.Fatalf("a project: %v", got)
	}
	p.Mach("epic", "add", "--title", "Members").OK()
	if got := kinds(); strings.Join(got, ",") != "start_slice" {
		t.Fatalf("an epic: %v", got)
	}
	p.Mach("slice", "new", "--epic", "EPIC-001", "--title", "Invite").OK()
	if got := kinds(); strings.Join(got, ",") != "continue_interview" {
		t.Fatalf("a draft: %v", got)
	}
	p.Mach("principle", "add", "--title", "Kept", "--statement", "A published version MUST NOT be edited in place.", "--reason", "Trust.").OK()
	status := answer(t, p.Mach("status"))
	if path(status, "principles", "unpublished_changes") != true || path(status, "saved", "everything_saved") != false || status["structurally_valid"] != true {
		t.Fatalf("status: %v", status)
	}
	joinable := studio(t, Needs{})
	joinable.Git("remote", "add", "origin", "https://github.com/acme/app.git")
	var next []any
	next = answer(t, joinable.Mach("status"))["next_actions"].([]any)
	if next[0].(obj)["kind"] != "join_project" {
		t.Fatalf("a project on GitHub is brought in, never defined again: %v", next)
	}
}

// TestProjectInitOnGitHub: a repository on GitHub takes its project from there; GitHub not read refuses unless anyway.
func TestProjectInitOnGitHub(t *testing.T) {
	t.Parallel()
	title, body := "Rulebook", "<!-- mach:project id=rulebook -->\n# Rulebook\n"
	if text := handoff.ParseProjectText(title, body); text != nil {
		t.Fatalf("a body not in MACH's form is kept as the product manager's words: %v", text)
	}
	n := Needs{
		ProjectOnGitHub: func(c *cli.Call, app bool) (*ProjectRead, error) {
			return &ProjectRead{Checked: true, Repository: "acme/app", Projects: []handoff.ProductItem{{Number: 9, ID: "rulebook", Kind: "project",
				Title: title, Body: body, State: "open"}}}, nil
		},
	}
	p := studio(t, n)
	p.Git("remote", "add", "origin", "https://github.com/acme/app.git")
	taken := answer(t, p.Mach("project", "init", "--name", "Mine", "--vision", "v.", "--outcome", "o."))
	if path(taken, "project", "name") != "Mine" || path(taken, "project", "project_id") != "rulebook" || taken["taken_from_github"] != 9.0 {
		t.Fatalf("GitHub's project issue is followed, with the product manager's words: %v", taken)
	}
	if l := handoff.LoadLedger(filepath.Join(p.Dir, ".factory", "studio")); l.Project == nil || l.Project.Number != 9 || l.Repo() != "acme/app" {
		t.Fatalf("the project is linked to its issue: %+v", l.Project)
	}
	offline := studio(t, Needs{ProjectOnGitHub: func(c *cli.Call, app bool) (*ProjectRead, error) {
		return &ProjectRead{Problem: "GitHub could not be reached."}, nil
	}})
	offline.Git("remote", "add", "origin", "git@github.com:acme/app.git")
	offline.Mach("project", "init", "--name", "Mine", "--vision", "v.", "--outcome", "o.").Refused(CodeGitHubUnread)
	anyway := answer(t, offline.Mach("project", "init", "--name", "Mine", "--vision", "v.", "--outcome", "o.", "--anyway"))
	if anyway["github_not_checked"] != "GitHub could not be reached." {
		t.Fatalf("anyway: %v", anyway)
	}
	unjoined := studio(t, Needs{})
	unjoined.Git("remote", "add", "origin", "https://github.com/acme/app.git")
	unjoined.Mach("project", "init", "--name", "Mine", "--vision", "v.", "--outcome", "o.").Refused(NotJoined)
}

// TestPolicyAcceptIsAPersonsAct: refused inside a supervised execution; a slice without a spec has nothing to accept.
func TestPolicyAcceptIsAPersonsAct(t *testing.T) {
	t.Parallel()
	p := studio(t, Needs{})
	defined(t, p)
	p.Mach("slice", "new", "--epic", "EPIC-001", "--title", "Invite").OK()
	p.Mach("slice", "set", "SLICE-001", "--depends-on", "none").OK()
	p.Env = map[string]string{work.ExecutionEnv: "run-1"}
	p.Mach("policy", "accept", "SLICE-001", "POL-privacy-01", "--by", "Ann", "--reason", "Fine.").Refused(CodeUnattended)
	p.Env = nil
	p.Mach("policy", "accept", "SLICE-001", "POL-privacy-01", "--by", "Ann", "--reason", "Fine.").Refused("no-spec")
	listed := answer(t, p.Mach("policy", "list"))
	if listed["reads_only"] != true || len(listed["packs"].([]any)) != 0 {
		t.Fatalf("no packs: %v", listed)
	}
}

// TestAppWording: with --app, what a person reads names no command; the decisions are the same.
func TestAppWording(t *testing.T) {
	t.Parallel()
	p := studio(t, Needs{})
	defined(t, p)
	message, next := p.Mach("project", "init", "--name", "n", "--vision", "v", "--outcome", "o", "--app").Refused(CodeProjectDefined)
	// The next step in the app's words (studio.withApp puts it in the message for the app).
	if message != "This project is already defined." || next != "Change it instead." {
		t.Fatalf("the app's words: %q %q", message, next)
	}
	p.Mach("slice", "new", "--epic", "EPIC-001", "--title", "Invite").OK()
	paused := answer(t, p.Mach("slice", "pause", "SLICE-001", "--note", "n", "--app"))
	if paused["resume_with"] != nil {
		t.Fatalf("no command for the app: %v", paused)
	}
	added := answer(t, p.Mach("need", "add", "--kind", "people", "--statement", "Three hundred staff use it.", "--why", "Size.", "--app"))
	if strings.Contains(added["note"].(string), "need publish") {
		t.Fatalf("the app's note: %v", added["note"])
	}
	status := answer(t, p.Mach("status", "--app"))
	if next := path(status, "needs", "next").(string); strings.Contains(next, "(") {
		t.Fatalf("the app's next step: %s", next)
	}
}
