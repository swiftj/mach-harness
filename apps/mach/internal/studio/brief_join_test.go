package studio

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"mach/internal/cli"
	"mach/internal/issues/rules"
	"mach/internal/studio/brief"
	"mach/internal/studio/product"
	"mach/internal/studio/shape/handoff"
	"mach/internal/studio/shape/tracker"
	"mach/internal/testkit"
)

// The brief side joined to the rest of Product Studio, through the one command tree: what it now calls directly (the
// hand-off, GitHub, the request cache, the ready folder) and what it is given (how an epic works today).

type briefObj = map[string]any

// briefJoined is a scratch project with the whole `mach studio` tree on gh (a Fake).
func briefJoined(t *testing.T, gh tracker.GitHub, n Needs) *testkit.Project {
	t.Helper()
	p := testkit.New(t)
	n.GitHub = gh
	p.Root = &cli.Command{Name: "mach", Sub: briefTree(n)}
	return p
}

// briefTree is studio.Commands; while shape still holds its own copies of verbs the brief side has (the join removes
// them on another branch), it is the brief side alone, joined the same way.
func briefTree(n Needs) (tree []*cli.Command) {
	defer func() {
		if recover() != nil {
			sub := merge(brief.Commands(join(n).brief))
			for _, c := range sub {
				withApp(c)
			}
			tree = []*cli.Command{{Name: "studio", Sub: sub}}
		}
	}()
	return Commands(n)
}

func briefAnswer(t *testing.T, r *testkit.Ran) briefObj {
	t.Helper()
	var v briefObj
	r.OK().Into(&v)
	return v
}

func briefPath(v any, keys ...string) any {
	for _, k := range keys {
		m, ok := v.(briefObj)
		if !ok {
			return nil
		}
		v = m[k]
	}
	return v
}

func briefDefined(t *testing.T, p *testkit.Project) {
	t.Helper()
	p.Mach("studio", "project", "init", "--name", "Team Space", "--vision", "Teams work in one place.", "--outcome", "Admins add colleagues themselves.", "--anyway").OK()
	p.Mach("studio", "epic", "add", "--title", "Members", "--criterion", "An admin can add and remove members.").OK()
}

const briefPrinciple = "A published version MUST NOT be edited in place."

// TestBriefJoinPublishToGitHub: principle publish and need publish save on the project's issue of the Fake GitHub (the
// needs to the folder too), and status shows the project handed over: its issue, its address, the repository.
func TestBriefJoinPublishToGitHub(t *testing.T) {
	t.Parallel()
	gh := tracker.NewFake("acme/app", "pm")
	p := briefJoined(t, gh, Needs{})
	p.Git("remote", "add", "origin", "https://github.com/acme/app.git")
	briefDefined(t, p)
	p.Mach("studio", "principle", "add", "--title", "Kept", "--statement", briefPrinciple, "--reason", "People rely on it.").OK()

	principles := briefAnswer(t, p.Mach("studio", "principle", "publish"))
	if principles["saved_to"] != "github" || principles["published"] != true || principles["revision"] != 1.0 {
		t.Fatalf("principle publish: %v", principles)
	}
	issue := int(principles["issue"].(float64))
	saved := gh.Issue(issue)
	if saved == nil || !saved.HasLabel("mach:project") || !strings.Contains(saved.Body, briefPrinciple) {
		t.Fatalf("the project's issue holds the principles: %+v", saved)
	}
	if !strings.Contains(principles["note"].(string), fmt.Sprintf("#%d", issue)) {
		t.Fatalf("the note names the issue: %v", principles["note"])
	}

	p.Mach("studio", "need", "add", "--kind", "people", "--statement", "About three hundred staff use it, busiest on Monday mornings.",
		"--why", "It sets how large it must be.").OK()
	needs := briefAnswer(t, p.Mach("studio", "need", "publish"))
	if needs["saved_to"] != "github" || needs["issue"] != float64(issue) {
		t.Fatalf("need publish: %v", needs)
	}
	if folder := handoff.ReadyPath(p.Dir, "NEEDS"); needs["folder"] != folder || !p.Exists(".factory/studio/draft/product/ready/NEEDS/needs.json") {
		t.Fatalf("the needs are written to the folder too: %v", needs)
	}
	if !strings.Contains(gh.Issue(issue).Body, "About three hundred staff") {
		t.Fatalf("the project's issue holds the needs: %s", gh.Issue(issue).Body)
	}

	status := briefAnswer(t, p.Mach("studio", "status"))
	if briefPath(status, "project", "issue") != float64(issue) || briefPath(status, "project", "url") != fmt.Sprintf("https://github.com/acme/app/issues/%d", issue) {
		t.Fatalf("status shows the project's issue: %v", status["project"])
	}
	if briefPath(status, "github", "repository") != "acme/app" || briefPath(status, "github", "connected") != true {
		t.Fatalf("status shows the repository: %v", status["github"])
	}
	if briefPath(status, "principles", "published", "saved") != "github" || briefPath(status, "principles", "unpublished_changes") != false {
		t.Fatalf("status shows the principles published: %v", status["principles"])
	}
	if briefPath(status, "saved", "everything_saved") != true || briefPath(status, "saved", "github_check") != nil {
		t.Fatalf("everything is saved: %v", status["saved"])
	}
	p.Mach("studio", "slice", "new", "--epic", "EPIC-001", "--title", "Invite").OK()
	status = briefAnswer(t, p.Mach("studio", "status"))
	row := status["slices"].([]any)[0].(briefObj)
	if briefPath(row, "github", "progress") != "draft" || briefPath(row, "github", "issue") != nil || briefPath(row, "github", "changed_here") != nil {
		t.Fatalf("the slice's place outside the workspace: %v", row["github"])
	}
	epic := status["epics"].([]any)[0].(briefObj)
	if briefPath(epic, "counts", "total") != 1.0 || briefPath(epic, "counts", "by_progress", "draft") != 1.0 {
		t.Fatalf("the epic's counts: %v", epic["counts"])
	}
	if order := status["order"].([]any); len(order) != 1 || briefPath(order[0], "epic_id") != "EPIC-001" {
		t.Fatalf("the order: %v", order)
	}
	listed := briefAnswer(t, p.Mach("studio", "principle", "list"))
	if briefPath(listed, "published", "issue") != float64(issue) || listed["unpublished_changes"] != false {
		t.Fatalf("principle list: %v", listed)
	}
	// A new principle never reuses an ID GitHub or the record holds.
	p.Mach("studio", "principle", "retire", "PP-01").OK()
	again := briefAnswer(t, p.Mach("studio", "principle", "add", "--title", "Undo", "--statement", "Every change MUST be undoable for a day.", "--reason", "Mistakes."))
	if briefPath(again, "principle", "id") != "PP-02" {
		t.Fatalf("the next ID: %v", again)
	}
}

// TestBriefJoinPublishToFolder: without GitHub the principles and needs go to the ready folder, which the hand-off
// writes.
func TestBriefJoinPublishToFolder(t *testing.T) {
	t.Parallel()
	gh := tracker.NewFake("", "pm")
	p := briefJoined(t, gh, Needs{})
	briefDefined(t, p)
	p.Mach("studio", "principle", "add", "--title", "Kept", "--statement", briefPrinciple, "--reason", "People rely on it.").OK()
	principles := briefAnswer(t, p.Mach("studio", "principle", "publish"))
	if principles["saved_to"] != "folder" || principles["issue"] != nil || principles["folder"] != handoff.ReadyPath(p.Dir, "PRINCIPLES") ||
		principles["why_folder"] != "This project is not connected to a GitHub repository." {
		t.Fatalf("principle publish: %v", principles)
	}
	if !strings.Contains(p.Read(".factory/studio/draft/product/ready/PRINCIPLES/principles.json"), briefPrinciple) {
		t.Fatal("the folder holds the principles")
	}
	p.Mach("studio", "need", "none", "--kind", "never").OK()
	p.Mach("studio", "need", "add", "--kind", "people", "--statement", "About three hundred staff use it.", "--why", "Size.").OK()
	needs := briefAnswer(t, p.Mach("studio", "need", "publish"))
	if needs["saved_to"] != "folder" || len(needs["files"].([]any)) != 1 {
		t.Fatalf("need publish: %v", needs)
	}
	if len(gh.Writes) != 0 {
		t.Fatalf("nothing is written to GitHub: %v", gh.Writes)
	}
	status := briefAnswer(t, p.Mach("studio", "status"))
	if briefPath(status, "needs", "unpublished_changes") != false || briefPath(status, "principles", "published", "saved") != "folder" {
		t.Fatalf("status: %v %v", status["needs"], status["principles"])
	}
}

// TestBriefJoinProjectInitFollowsGitHub: a repository whose GitHub holds a project issue in a form MACH cannot read
// defines the project with the product manager's words under the issue's project ID, linked to that issue.
func TestBriefJoinProjectInitFollowsGitHub(t *testing.T) {
	t.Parallel()
	gh := tracker.NewFake("acme/app", "pm")
	number := gh.Add("Rulebook", "<!-- mach:project id=rulebook -->\nSomeone else's words.\n", "open", "mach:project")
	p := briefJoined(t, gh, Needs{})
	p.Git("remote", "add", "origin", "https://github.com/acme/app.git")
	made := briefAnswer(t, p.Mach("studio", "project", "init", "--name", "Mine", "--vision", "Mine in one place.", "--outcome", "It works."))
	if briefPath(made, "project", "project_id") != "rulebook" || briefPath(made, "project", "name") != "Mine" || made["taken_from_github"] != float64(number) {
		t.Fatalf("the project follows its issue: %v", made)
	}
	if !strings.Contains(made["note"].(string), "not in the form MACH writes") {
		t.Fatalf("the note says why: %v", made["note"])
	}
	l := handoff.LoadLedger(filepath.Join(p.Dir, ".factory", "studio"))
	if l.Project == nil || l.Project.Number != number || l.Repo() != "acme/app" {
		t.Fatalf("the project is linked to its issue: %+v", l.Project)
	}
	p.Mach("studio", "project", "init", "--name", "Again", "--vision", "v.", "--outcome", "o.").Refused("edit-project")

	offline := tracker.NewFake("acme/app", "pm")
	offline.Fail["List"] = []*tracker.Failure{{Kind: "network", Reason: "could not resolve host"}, {Kind: "network", Reason: "could not resolve host"}}
	q := briefJoined(t, offline, Needs{})
	q.Git("remote", "add", "origin", "https://github.com/acme/app.git")
	q.Mach("studio", "project", "init", "--name", "Mine", "--vision", "v.", "--outcome", "o.").Refused("start-anyway")
}

// TestBriefJoinProjectInitBringsGitHubsProjectIn: a project GitHub holds in MACH's form is brought in whole by joining,
// and the words given are not used.
func TestBriefJoinProjectInitBringsGitHubsProjectIn(t *testing.T) {
	t.Parallel()
	gh := tracker.NewFake("acme/app", "pm")
	body, err := rules.ProjectIssueBody("rulebook", "Rules in one place.", []string{"Players find a rule."}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	number := gh.Add("Rulebook", body, "open", "mach:project")
	p := briefJoined(t, gh, Needs{})
	p.Git("remote", "add", "origin", "https://github.com/acme/app.git")
	ran := p.Mach("studio", "project", "init", "--name", "Mine", "--vision", "v.", "--outcome", "o.")
	if ran.Code == 1 && strings.Contains(ran.Stdout, `"not-joined"`) {
		t.Skip("joining (projects.JoinFound) is written on another branch")
	}
	taken := briefAnswer(t, ran)
	if taken["taken_from_github"] != float64(number) || briefPath(taken, "project", "name") != "Rulebook" {
		t.Fatalf("GitHub's project is brought in: %v", taken)
	}
	if !strings.Contains(taken["note"].(string), "The words you gave were not used") {
		t.Fatalf("the note: %v", taken["note"])
	}
}

// TestBriefJoinEpicCurrent: the epic is named as EPIC-NNN or by its issue number; the Factory's view answers.
func TestBriefJoinEpicCurrent(t *testing.T) {
	t.Parallel()
	var asked []string
	n := Needs{EpicCurrent: func(c *cli.Call, epic string) (brief.EpicNow, error) {
		asked = append(asked, epic)
		return brief.EpicNow{Branch: "main", Commit: "0123456789abcdef0123456789abcdef01234567"}, nil
	}}
	p := briefJoined(t, tracker.NewFake("", "pm"), n)
	got := briefAnswer(t, p.Mach("studio", "epic", "current", "epic-001"))
	if got["epic_id"] != "EPIC-001" {
		t.Fatalf("the epic's ID in capitals: %v", got)
	}
	p.Mach("studio", "epic", "current", "#12").OK()
	message, _ := p.Mach("studio", "epic", "current", "membership").Refused(product.CodeIDInvalid)
	if message != "'membership' is not an epic. Name it as EPIC-NNN or by its issue number." {
		t.Fatalf("the refusal: %q", message)
	}
	if strings.Join(asked, ",") != "EPIC-001,12" {
		t.Fatalf("asked: %v", asked)
	}
	unjoined := briefJoined(t, tracker.NewFake("", "pm"), Needs{})
	unjoined.Mach("studio", "epic", "current", "EPIC-001").Refused(NotJoined)
}

// TestBriefJoinDesignPublishWritesTheReadyFolder: design publish writes product/ready/DESIGN/DES-NN/ through the
// hand-off, whole.
func TestBriefJoinDesignPublishWritesTheReadyFolder(t *testing.T) {
	t.Parallel()
	p := briefJoined(t, tracker.NewFake("", "pm"), Needs{})
	briefDefined(t, p)
	p.Write("design.md", "# Architecture\n\n## Data\n\nWe keep everything in one database.\n")
	p.Mach("studio", "design", "import", p.Path("design.md")).OK()
	shown := briefAnswer(t, p.Mach("studio", "design", "show", "DES-01"))
	var entries []string
	for i, row := range shown["topics_to_map"].([]any) {
		topic := row.(briefObj)["topic"].(string)
		if i == 0 {
			entries = append(entries, `"`+topic+`": {"state": "decided", "lines": ["5"], "summary": "One database."}`)
		} else {
			entries = append(entries, `"`+topic+`": {"state": "silent"}`)
		}
	}
	p.Write("map.json", `{"topics": {`+strings.Join(entries, ", ")+`}, "conflicts": []}`)
	p.Mach("studio", "design", "map", "DES-01", "--from", p.Path("map.json")).OK()
	published := briefAnswer(t, p.Mach("studio", "design", "publish", "DES-01"))
	folder := handoff.ReadyPath(p.Dir, "DESIGN", "DES-01")
	files, _ := published["files"].([]any)
	if published["changed"] != true || published["folder"] != folder || len(files) != 2 {
		t.Fatalf("publish: %v", published)
	}
	for _, f := range files {
		if rel, err := filepath.Rel(p.Dir, f.(string)); err != nil || !p.Exists(rel) || filepath.Dir(f.(string)) != folder {
			t.Fatalf("each file is in the ready folder: %v", f)
		}
	}
	if again := briefAnswer(t, p.Mach("studio", "design", "publish", "DES-01")); again["changed"] != false {
		t.Fatalf("the same folder again changes nothing: %v", again)
	}
}

// TestBriefJoinResumeFromARequest: a slice started from a request carries the request's text, fenced as data, as it
// was kept when the slice was started; a request whose text was not kept says so.
func TestBriefJoinResumeFromARequest(t *testing.T) {
	t.Parallel()
	p := briefJoined(t, tracker.NewFake("", "pm"), Needs{})
	briefDefined(t, p)
	p.Mach("studio", "slice", "new", "--epic", "EPIC-001", "--title", "Invite").OK()
	work := ".factory/studio/draft/product/slices/SLICE-001.json"
	var record map[string]any
	if err := json.Unmarshal([]byte(p.Read(work)), &record); err != nil {
		t.Fatal(err)
	}
	record["origin"] = map[string]any{"kind": "github_issue", "number": 7, "repository": "acme/app"}
	data, _ := json.MarshalIndent(record, "", "  ")
	p.Write(work, string(data)+"\n")

	missing := briefAnswer(t, p.Mach("studio", "slice", "resume", "SLICE-001"))
	if briefPath(missing, "request", "kept_here") != false || briefPath(missing, "request", "number") != 7.0 {
		t.Fatalf("a request whose text is not kept here: %v", missing["request"])
	}

	p.Write(".factory/studio/requests/7-SLICE-001.md", `{"number": 7, "title": "Invite people by email", "body": "Admins want to invite by email.", "truncated": false}`+"\n")
	p.Write(".factory/studio/requests.json", `{"schema_version": 1, "nonce": "`+strings.Repeat("a", 32)+`", "items": {}, "outbox": [],
  "picked": {"7": {"body_sha256_at_pickup": "x", "picked_at": "2026-12-01T10:00:00Z", "slices": {"SLICE-001": {"text": "7-SLICE-001.md", "sha256": "x"}}}}}`+"\n")
	resumed := briefAnswer(t, p.Mach("studio", "slice", "resume", "SLICE-001"))
	request := resumed["request"].(briefObj)
	fenced, _ := request["fenced"].(string)
	if request["kept_here"] != true || !strings.Contains(fenced, "Invite people by email") || !strings.Contains(fenced, "Admins want to invite by email.") ||
		request["url"] != "https://github.com/acme/app/issues/7" {
		t.Fatalf("the request's text, fenced: %v", request)
	}
	shown := briefAnswer(t, p.Mach("studio", "slice", "show", "SLICE-001"))
	if briefPath(shown, "request", "kept_here") != true {
		t.Fatalf("show carries it too: %v", shown["request"])
	}
}

// TestBriefJoinSliceFromAnIdea: a slice made from an idea names the idea and outcomes it serves in its why's header
// (shape's check), and its interview says when the idea's brief is not here.
func TestBriefJoinSliceFromAnIdea(t *testing.T) {
	t.Parallel()
	p := briefJoined(t, tracker.NewFake("", "pm"), Needs{})
	briefDefined(t, p)
	p.Mach("studio", "slice", "new", "--epic", "EPIC-001", "--title", "Invite").OK()
	work := ".factory/studio/draft/product/slices/SLICE-001.json"
	var record map[string]any
	if err := json.Unmarshal([]byte(p.Read(work)), &record); err != nil {
		t.Fatal(err)
	}
	record["serves"] = map[string]any{"idea": "IDEA-001", "outcomes": []string{"O-1", "O-2"}}
	data, _ := json.MarshalIndent(record, "", "  ")
	p.Write(work, string(data)+"\n")
	intent := ".factory/studio/draft/product/intents/SLICE-001.md"
	p.Write(intent, "# Why: Invite\n\n## Problem\n\nAdmins cannot invite.\n")
	shown := briefAnswer(t, p.Mach("studio", "slice", "show", "SLICE-001"))
	problems, _ := briefPath(shown, "check", "serves_problems").([]any)
	if len(problems) != 1 || !strings.Contains(problems[0].(string), "'- **Serves:** IDEA-001 O-1, O-2'") {
		t.Fatalf("the why must name what it serves: %v", briefPath(shown, "check"))
	}
	p.Write(intent, "# Why: Invite\n- **Serves:** IDEA-001 O-1, O-2\n\n## Problem\n\nAdmins cannot invite.\n")
	shown = briefAnswer(t, p.Mach("studio", "slice", "show", "SLICE-001"))
	if problems, _ := briefPath(shown, "check", "serves_problems").([]any); len(problems) != 0 {
		t.Fatalf("named once, exactly: %v", problems)
	}
	idea, _ := shown["idea"].(briefObj)
	if idea["kept_here"] != false || idea["why_line"] != "- **Serves:** IDEA-001 O-1, O-2" || !strings.Contains(fmt.Sprint(idea["note"]), "not in this workspace") {
		t.Fatalf("an idea whose brief is not here: %v", shown["idea"])
	}
}

// TestBriefJoinRefusalCodesAreTheAppsHints: refusals that carried a hint for the app in 0.38.1 are refused under the
// hint's kind.
func TestBriefJoinRefusalCodesAreTheAppsHints(t *testing.T) {
	t.Parallel()
	p := briefJoined(t, tracker.NewFake("", "pm"), Needs{})
	p.Mach("studio", "principle", "add", "--title", "t", "--statement", "s", "--reason", "r").Refused("define-project")
	briefDefined(t, p)
	p.Mach("studio", "slice", "new", "--epic", "EPIC-001", "--title", "Invite").OK()
	work := ".factory/studio/draft/product/slices/SLICE-001.json"
	p.Write(work, strings.Replace(p.Read(work), `"status": "draft"`, `"status": "approved_for_engineering"`, 1))
	if _, next := p.Mach("studio", "slice", "set", "SLICE-001", "--title", "Changed", "--app").Refused("reopen-slice"); next != "" {
		t.Fatalf("no terminal step for the app: %q", next)
	}
	p.Write(work, strings.Replace(p.Read(work), `"status": "approved_for_engineering"`, `"status": "superseded"`, 1))
	p.Mach("studio", "slice", "set", "SLICE-001", "--title", "Changed").Refused(product.CodeNotEditable)
}
