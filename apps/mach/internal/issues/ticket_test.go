package issues

import (
	"encoding/json/v2"
	"os"
	"regexp"
	"strings"
	"testing"

	"mach/internal/issues/rules"
	"mach/internal/testkit"
)

var ghIssue = map[string]any{
	"number": 42, "title": "Invite  teammates", "state": "OPEN", "url": "https://github.com/acme/app/issues/42",
	"body":   "Admins cannot add people.\n\n## Acceptance criteria\n- An admin can invite by email\n- A full workspace is refused\n\n## Notes\n- not a criterion",
	"labels": []any{map[string]any{"name": "feature"}, map[string]any{"name": "mach:blocked"}}, "comments": []any{map[string]any{"body": "x"}},
}

func jsonText(v any) string { data, _ := json.Marshal(v); return string(data) }

func withIssue(change map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range ghIssue {
		out[k] = v
	}
	for k, v := range change {
		out[k] = v
	}
	return out
}

// tests/test_ticket.py::LocalTest

func TestLocalCreateViewAndInbox(t *testing.T) {
	t.Parallel()
	p, _ := setup(t, "local")
	made := ok(t, p, "create", "--title", "Invite teammates", "--label", "feature", "--body",
		"Admins cannot add people.\n\n- [ ] An admin can invite by email\n- [x] A full workspace is refused")
	eq(t, str(made["ticket_id"]), "LOCAL-001", "id")
	seen := ok(t, p, "view", "LOCAL-001")
	eq(t, str(seen["title"]), "Invite teammates", "title")
	eq(t, str(seen["state"]), "open", "state")
	eq(t, str(seen["provider"]), "local", "provider")
	eqStrs(t, strs(seen["labels"]), []string{"feature"}, "labels")
	eq(t, str(seen["summary"]), "Admins cannot add people.", "summary")
	eqStrs(t, strs(seen["acceptance_criteria"]), []string{"An admin can invite by email", "A full workspace is refused"}, "criteria")
	if strings.Contains(str(seen["body"]), "Activity Log") {
		t.Error("the activity log is not the body")
	}
	inbox := readJSON(t, p, ".factory/inbox/LOCAL-001.json")
	eq(t, str(inbox["raw_payload_path"]), ".factory/inbox/LOCAL-001.raw", "raw path")
	if !p.Exists(".factory/inbox/LOCAL-001.raw") {
		t.Error("the raw ticket is kept")
	}
}

func TestLocalUpdateCommentAndList(t *testing.T) {
	t.Parallel()
	p, _ := setup(t, "local")
	ok(t, p, "create", "--title", "One")
	ok(t, p, "create", "--title", "Two", "--label", "bug")
	changed := ok(t, p, "update", "LOCAL-001", "--state", "blocked", "--label", "blocked-requires-sme", "--comment", "Needs Finance.\nSee Q3.")
	eqStrs(t, strs(changed["changes"]), []string{"State set to blocked.", "Label added: blocked-requires-sme.", "Comment added."}, "changes")
	ok(t, p, "comment", "LOCAL-001", "--body", "From the person.")
	ok(t, p, "update", "LOCAL-001", "--remove-label", "blocked-requires-sme", "--state", "closed")
	text := p.Read(".factory/tickets/LOCAL-001.md")
	for _, want := range []string{"state: closed", "labels: []", "Needs Finance.\n  See Q3.", "From the person."} {
		if !strings.Contains(text, want) {
			t.Errorf("the ticket lacks %q:\n%s", want, text)
		}
	}
	list := okList(t, p, "list")
	if len(list) != 1 || str(obj(list[0])["ticket_id"]) != "LOCAL-002" {
		t.Errorf("open tickets: %v", list)
	}
	eq(t, len(okList(t, p, "list", "--all")), 2, "all")
	eq(t, len(okList(t, p, "list", "--label", "feature")), 0, "by label")
	again := ok(t, p, "update", "LOCAL-002", "--state", "open")
	if !strings.Contains(strs(again["changes"])[0], "Nothing changed") {
		t.Errorf("changes: %v", again["changes"])
	}
}

func TestNewTicketNumbersNeverReuseAFinishedOrGroomedTicketOrABranch(t *testing.T) {
	t.Parallel()
	p, _ := setup(t, "local")
	p.Write(".factory/archive/runs.jsonl", `{"ticket_id": "LOCAL-004"}`+"\nnot json\n")
	if err := os.MkdirAll(p.Path(".factory/worktrees/LOCAL-006"), 0o755); err != nil {
		t.Fatal(err)
	}
	eq(t, str(ok(t, p, "create", "--title", "Next")["ticket_id"]), "LOCAL-007", "after a folder")
	// On a fresh clone the local records are gone, but earlier tickets' branches are still on the remote.
	p.Git("branch", "feature/LOCAL-003")
	p.Git("update-ref", "refs/remotes/origin/feature/LOCAL-009", "HEAD")
	p.Git("update-ref", "refs/remotes/origin/feature/OTHER-040", "HEAD")
	eq(t, str(ok(t, p, "create", "--title", "Next")["ticket_id"]), "LOCAL-010", "after a branch")
}

func TestFrontMatterExtrasAndTitleWithQuotes(t *testing.T) {
	t.Parallel()
	p, _ := setup(t, "local")
	ok(t, p, "create", "--title", `Fix "pause" button`)
	path := ".factory/tickets/LOCAL-001.md"
	p.Write(path, strings.Replace(p.Read(path), "state: open", "state: open\nepic: Self-service billing", 1))
	seen := ok(t, p, "view", "LOCAL-001")
	eq(t, str(seen["title"]), `Fix "pause" button`, "title")
	eq(t, str(seen["epic"]), "Self-service billing", "epic")
}

func TestWorksWithTicketsTheIntentStationWrote(t *testing.T) {
	t.Parallel()
	p, _ := setup(t, "local")
	// The form the intent station's ticket-new writes.
	p.Write(".factory/tickets/LOCAL-001.md", "---\nid: LOCAL-001\ntitle: \"From intent\"\nstate: open\nlabels: [\"a\"]\ncreated: 2026-12-04T09:00:00+00:00\n---\n\n"+
		"# From intent\n\nWords.\n\n## Activity Log\n\n- 2026-12-04T09:00:00+00:00 Created.\n")
	eq(t, str(ok(t, p, "view", "LOCAL-001")["summary"]), "Words.", "summary")
	ok(t, p, "update", "LOCAL-001", "--label", "b", "--remove-label", "a")
	eqStrs(t, strs(ok(t, p, "view", "LOCAL-001")["labels"]), []string{"b"}, "labels")
}

func TestTicketErrors(t *testing.T) {
	p, _ := setup(t, "local")
	onlyStandIns(t, p)
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"view", "LOCAL-404"}, "No local ticket LOCAL-404"},
		{[]string{"view", "../x"}, "not a usable ticket ID"},
		{[]string{"update", "LOCAL-404"}, "Nothing to change"},
		{[]string{"view", "1", "--provider", "github"}, "'gh' is not installed"},
	} {
		if got := refused(t, p, c.args...); !strings.Contains(got, c.want) {
			t.Errorf("%v: %s", c.args, got)
		}
	}
	p.Env["ISSUE_PROVIDER"] = "bugzilla"
	if got := refused(t, p, "list"); !strings.Contains(got, "Unknown ticket provider 'bugzilla'") {
		t.Errorf("environment: %s", got)
	}
}

// tests/test_ticket.py::GitHubTest

func githubProject(t *testing.T) (*testkit.Project, *fake) {
	p, _ := setup(t, "github")
	return p, newFake(t, p, "gh")
}

func TestGitHubViewNormalizes(t *testing.T) {
	p, f := githubProject(t)
	f.respond(r(jsonText(ghIssue), 0, "issue", "view", "42"))
	seen := ok(t, p, "view", "#42")
	eq(t, str(seen["ticket_id"]), "42", "id")
	eq(t, str(seen["title"]), "Invite teammates", "title")
	eq(t, str(seen["state"]), "blocked", "state from its label")
	eqStrs(t, strs(seen["labels"]), []string{"feature"}, "labels")
	eqStrs(t, strs(seen["acceptance_criteria"]), []string{"An admin can invite by email", "A full workspace is refused"}, "criteria")
	eq(t, str(seen["url"]), "https://github.com/acme/app/issues/42", "url")
	eq(t, num(seen["comments"]), 1, "comments")
	if !strings.Contains(p.Read(".factory/inbox/42.raw"), `"number":42`) {
		t.Error("gh's output is kept unedited")
	}
}

func TestGitHubStateChangeSwapsStateLabels(t *testing.T) {
	p, f := githubProject(t)
	f.respond(r(jsonText(ghIssue), 0, "issue", "view", "42"))
	ok(t, p, "update", "42", "--state", "in_progress", "--comment", "Started.")
	for _, want := range [][]string{{"gh", "issue", "edit", "42", "--remove-label", "mach:blocked"}, {"gh", "issue", "edit", "42", "--add-label", "mach:in_progress"},
		{"gh", "issue", "comment", "42", "--body", "Started."}} {
		if !f.called(want...) {
			t.Errorf("not called: %v\n%v", want, f.calls())
		}
	}
	for _, c := range f.calls() {
		if len(c) > 2 && (c[2] == "close" || c[2] == "reopen") {
			t.Errorf("an open issue is neither closed nor reopened: %v", c)
		}
	}
}

func TestGitHubCloseAndReopen(t *testing.T) {
	p, f := githubProject(t)
	f.respond(r(jsonText(ghIssue), 0, "issue", "view", "42"))
	ok(t, p, "update", "42", "--state", "closed")
	if !f.called("gh", "issue", "close", "42") || !f.called("gh", "issue", "edit", "42", "--remove-label", "mach:blocked") {
		t.Errorf("calls: %v", f.calls())
	}
	f.clear()
	f.respond(r(jsonText(withIssue(map[string]any{"state": "CLOSED", "labels": []any{}})), 0, "issue", "view", "42"))
	ok(t, p, "update", "42", "--state", "open")
	if !f.called("gh", "issue", "reopen", "42") {
		t.Errorf("calls: %v", f.calls())
	}
}

func TestGitHubMissingLabelIsCreatedThenAdded(t *testing.T) {
	p, f := githubProject(t)
	f.respond(r("", 1, "issue", "edit", "42", "--add-label"), r("", 0, "label", "create"))
	refused(t, p, "update", "42", "--label", "groomed") // the stand-in keeps refusing, so the retry fails too
	if !f.called("gh", "label", "create", "groomed", "--force") {
		t.Errorf("calls: %v", f.calls())
	}
}

func TestGitHubCreateReadsTheIssueNumber(t *testing.T) {
	p, f := githubProject(t)
	f.respond(r("https://github.com/acme/app/issues/77\n", 0, "issue", "create"))
	made := ok(t, p, "create", "--title", "New", "--body", "Text", "--label", "bug")
	eq(t, str(made["ticket_id"]), "77", "id")
	eq(t, str(made["tracker_id"]), "77", "tracker id")
	eq(t, str(made["url"]), "https://github.com/acme/app/issues/77", "url")
	calls := f.calls()
	eqStrs(t, calls[len(calls)-1], []string{"gh", "issue", "create", "--title", "New", "--body", "Text", "--label", "bug"}, "create")
}

func TestGitHubList(t *testing.T) {
	p, f := githubProject(t)
	f.respond(r(`[{"number": 1, "title": "A", "state": "OPEN", "labels": [{"name": "mach:needs_review"}, {"name": "ui"}]}]`, 0, "issue", "list"))
	list := okList(t, p, "list", "--label", "ui")
	one := obj(list[0])
	eq(t, str(one["ticket_id"]), "1", "id")
	eq(t, str(one["state"]), "needs_review", "state")
	eqStrs(t, strs(one["labels"]), []string{"ui"}, "labels")
	calls := f.calls()
	eqStrs(t, calls[len(calls)-1][len(calls[len(calls)-1])-2:], []string{"--label", "ui"}, "filter")
}

func TestGitHubTrackerFailureIsReported(t *testing.T) {
	p, f := githubProject(t)
	f.respond(r("", 1, "issue", "view"))
	if got := refused(t, p, "view", "9"); !strings.Contains(got, "failed") {
		t.Error(got)
	}
}

// tests/test_ticket.py::KeptHereTest

func keptHereProject(t *testing.T) *testkit.Project {
	p, _ := setup(t, "github")
	onlyStandIns(t, p)
	return p
}

func assertKept(t *testing.T, p *testkit.Project, made map[string]any, kind, reason string) {
	t.Helper()
	eq(t, str(made["ticket_id"]), "LOCAL-001", "id")
	eq(t, str(made["provider"]), "local", "provider")
	kept := obj(made["kept_here"])
	eq(t, str(kept["wanted"]), "github", "wanted")
	eq(t, str(kept["kind"]), kind, "kind")
	eq(t, str(kept["reason"]), reason, "reason")
	eq(t, str(made["note"]), "Filed on this computer as LOCAL-001 in .factory/tickets/, not as a GitHub issue: "+reason+". MACH carries on with it here.", "note")
	if !p.Exists(".factory/tickets/LOCAL-001.md") {
		t.Error("the ticket is on this computer")
	}
}

func TestKeptHereWithoutGh(t *testing.T) {
	p := keptHereProject(t)
	made := ok(t, p, "create", "--title", "Harden repository for autonomous work", "--label", "repo-hardening", "--body", "- [ ] Tests pass")
	assertKept(t, p, made, "no_gh", "the GitHub CLI (gh) is not installed on this computer")
	if !strings.Contains(p.Read(".factory/tickets/LOCAL-001.md"), `"repo-hardening"`) {
		t.Error("the label is kept")
	}
}

func TestKeptHereWhenNotSignedIn(t *testing.T) {
	p := keptHereProject(t)
	f := newFake(t, p, "gh")
	f.respond(r("To get started with GitHub CLI, please run:  gh auth login\n", 4, "label", "create"))
	assertKept(t, p, ok(t, p, "create", "--title", "Harden", "--label", "repo-hardening"), "auth", "the GitHub CLI is not signed in to GitHub on this computer")
}

func TestKeptHereWhenTheCallFails(t *testing.T) {
	for _, c := range []struct{ output, kind, reason string }{
		{"error connecting to api.github.com\n", "network", "GitHub could not be reached"},
		{"HTTP 403: Resource not accessible by integration\n", "refused", "GitHub refused it (this account's permission, or a limit)"},
		{"something odd\n", "other", "GitHub did not accept it"},
	} {
		t.Run(c.kind, func(t *testing.T) {
			p := keptHereProject(t)
			f := newFake(t, p, "gh")
			f.respond(r(c.output, 1, "issue", "create"))
			assertKept(t, p, ok(t, p, "create", "--title", "Tune the factory's rules"), c.kind, c.reason)
			if seen := jsonText(ok(t, p, "view", "LOCAL-001")); strings.Contains(seen, strings.TrimSpace(c.output)) {
				t.Error("gh's own words are never relayed")
			}
		})
	}
}

func TestATicketKeptHereIsViewedAndUpdatedHere(t *testing.T) {
	p := keptHereProject(t)
	ok(t, p, "create", "--title", "Harden", "--label", "repo-hardening")
	f := newFake(t, p, "gh") // gh is back now: the ticket is still the one on this computer
	eq(t, str(ok(t, p, "update", "LOCAL-001", "--state", "in_progress", "--comment", "Started.")["provider"]), "local", "update")
	seen := ok(t, p, "view", "LOCAL-001")
	eq(t, str(seen["provider"]), "local", "view")
	eq(t, str(seen["state"]), "in_progress", "state")
	eq(t, len(f.calls()), 0, "gh is never asked about a ticket kept here")
	f.respond(r("https://github.com/acme/app/issues/5\n", 0, "issue", "create"))
	eq(t, str(ok(t, p, "create", "--title", "Next")["ticket_id"]), "5", "the next ticket goes to GitHub again")
}

func TestACreatedIssueWhoseNumberCannotBeReadIsNotFiledTwice(t *testing.T) {
	p := keptHereProject(t)
	f := newFake(t, p, "gh")
	f.respond(r("done\n", 0, "issue", "create"))
	if got := refused(t, p, "create", "--title", "x"); !strings.Contains(got, "could not be read") {
		t.Error(got)
	}
	if p.Exists(".factory/tickets") {
		t.Error("nothing is filed here")
	}
}

func TestAGitHubIssueCarriesItsLabelsInTheInbox(t *testing.T) {
	p := keptHereProject(t)
	f := newFake(t, p, "gh")
	f.respond(r("https://github.com/acme/app/issues/12\n", 0, "issue", "create"))
	ok(t, p, "create", "--title", "Harden", "--label", "repo-hardening", "--body", "## Acceptance criteria\n- Tests pass")
	record := readJSON(t, p, ".factory/inbox/12.json")
	eq(t, str(record["provider"]), "github", "provider")
	eqStrs(t, strs(record["labels"]), []string{"repo-hardening"}, "labels")
	eqStrs(t, strs(record["acceptance_criteria"]), []string{"Tests pass"}, "criteria")
}

func TestTelemetryIsKeptHereToo(t *testing.T) {
	p := keptHereProject(t)
	made := ok(t, p, "ingest-telemetry", "sentry", payload(t, p, "s.json", sentry))
	id := str(made["ticket_id"])
	eq(t, str(readJSON(t, p, ".factory/inbox/"+id+".json")["tracker_provider"]), "local", "tracker provider")
	eq(t, str(obj(obj(made["tracker"])["kept_here"])["kind"]), "no_gh", "kind")
	if !p.Exists(".factory/tickets/" + id + ".md") {
		t.Error("kept here")
	}
}

// tests/test_ticket.py::GenericProviderTest

func TestGenericViewHandsRawOutputToTheCallerThenSaveValidates(t *testing.T) {
	p, s := setup(t, "gitea-cli")
	f := newFake(t, p, "gt")
	f.respond(r("\x1b[1m#7 Slow export\x1b[0m\nState: open\n\nExports take minutes.\n", 0, "issue", "view", "7"))
	raw := ok(t, p, "view", "7")
	eq(t, str(raw["status"]), "RAW", "status")
	data, _ := os.ReadFile(str(raw["raw_path"]))
	eq(t, string(data), "#7 Slow export\nState: open\n\nExports take minutes.\n", "raw output without colour codes")
	tr, err := s.Open(t.Context(), p.Dir, func(string) string { return "" }, p.Now, "")
	if err != nil {
		t.Fatal(err)
	}
	saved, err := tr.Save("7", []byte(jsonText(map[string]any{"title": "Slow export", "body": "Exports take minutes.\n\n- [ ] Under 10 seconds",
		"labels": []string{"perf"}, "state": "open", "epic": "Reporting"})))
	if err != nil {
		t.Fatal(err)
	}
	eq(t, saved.Provider, "gitea-cli", "provider")
	eqStrs(t, saved.AcceptanceCriteria, []string{"Under 10 seconds"}, "criteria")
	eq(t, saved.Epic, "Reporting", "epic")
	eq(t, *saved.RawPayloadPath, ".factory/inbox/7.raw", "raw path")
	for _, c := range []struct{ input, want string }{{"not json", "Expected one JSON object"}, {`{"title": ""}`, "non-empty string 'title'"},
		{`{"title": "x", "state": "done"}`, "'state' must be one of"}} {
		if _, err := tr.Save("7", []byte(c.input)); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", c.input, err)
		}
	}
}

func TestGenericUpdateMapsStates(t *testing.T) {
	p, _ := setup(t, "gitea-cli")
	f := newFake(t, p, "gt")
	ok(t, p, "update", "7", "--state", "closed")
	calls := f.calls()
	eqStrs(t, calls[len(calls)-1], []string{"gt", "issue", "edit", "7", "--state", "closed"}, "closed")
	ok(t, p, "update", "7", "--state", "needs_review")
	calls = f.calls()
	eqStrs(t, calls[len(calls)-2], []string{"gt", "issue", "edit", "7", "--state", "open"}, "state")
	eqStrs(t, calls[len(calls)-1], []string{"gt", "issue", "label", "add", "7", "mach:needs_review"}, "label")
}

func TestCommandsAndStateNamesCanBeReplacedInSettings(t *testing.T) {
	p, _ := setup(t, "gitea-cli")
	f := newFake(t, p, "tea", "jira")
	configure(p, map[string]any{"tickets": map[string]any{"provider": "gitea-cli", "commands": map[string]any{"comment": []string{"tea", "comment", "{id}", "{body}"}}}})
	ok(t, p, "comment", "7", "--body", "Hello {id}")
	calls := f.calls()
	eqStrs(t, calls[len(calls)-1], []string{"tea", "comment", "7", "Hello {id}"}, "a value is never filled again")
	configure(p, map[string]any{"tickets": map[string]any{"provider": "jira", "state_names": map[string]any{"closed": "Shipped"}}})
	ok(t, p, "update", "APP-3", "--state", "closed")
	calls = f.calls()
	eqStrs(t, calls[len(calls)-1], []string{"jira", "issue", "move", "APP-3", "Shipped"}, "jira")
}

func TestUnsupportedActionNamesTheSetting(t *testing.T) {
	p, _ := setup(t, "fossil")
	newFake(t, p, "fossil")
	if got := refused(t, p, "update", "abc123", "--label", "x"); !strings.Contains(got, "tickets.commands.add_label") {
		t.Error(got)
	}
}

// tests/test_ticket.py::TelemetryTest

var sentry = map[string]any{
	"action": "triggered",
	"data": map[string]any{
		"issue": map[string]any{"title": "KeyError: 'plan'", "userCount": 12, "count": "340", "permalink": "https://sentry.example/issues/1"},
		"event": map[string]any{
			"release": "app@1.4.2", "environment": "production",
			"user":    map[string]any{"email": "jane.doe@example.com", "id": "u_991"},
			"request": map[string]any{"headers": []any{[]any{"Cookie", "session=abc"}}},
			"exception": map[string]any{"values": []any{map[string]any{
				"type": "KeyError", "value": "'plan' missing for jane.doe@example.com token=FAKEFAKE1234567890fakefake1234567890",
				"stacktrace": map[string]any{"frames": []any{
					map[string]any{"filename": "django/core/handlers/base.py", "lineno": 181, "function": "_get_response", "in_app": false},
					map[string]any{"filename": "billing/views.py", "lineno": 57, "function": "pause", "in_app": true},
					map[string]any{"filename": "billing/plans.py", "lineno": 23, "function": "lookup", "in_app": true},
					map[string]any{"filename": "lib/python3.12/collections/__init__.py", "lineno": 1100, "function": "__getitem__", "in_app": false},
				}},
			}}},
		},
	},
}

const pytestLog = "build\tRun tests\t2026-11-09T10:00:00Z ##[group]Run pytest -q\n" +
	"============================= test session starts ==============================\n" +
	"tests/test_pause.py F.                                                    [100%]\n" +
	"    def test_pause_twice():\n" +
	">       assert pause(sub) is None\n" +
	"E       AssertionError: assert 'paused' is None\n" +
	"tests/test_pause.py:14: AssertionError\n" +
	"FAILED tests/test_pause.py::test_pause_twice - AssertionError: assert 'paused' is None\n" +
	"##[error]Process completed with exit code 1.\n"

func TestSentryBecomesARedactedAutoTicket(t *testing.T) {
	t.Parallel()
	p, _ := setup(t, "local")
	made := ok(t, p, "ingest-telemetry", "sentry", payload(t, p, "sentry.json", sentry))
	id := str(made["ticket_id"])
	eq(t, str(made["status"]), "CREATED", "status")
	if !regexp.MustCompile(`^AUTO-\d{8}T\d{6}Z$`).MatchString(id) {
		t.Errorf("id %s", id)
	}
	title := str(made["title"])
	if !strings.HasPrefix(title, "[BUG/Telemetry] KeyError: 'plan' missing for <email>") || !strings.HasSuffix(title, " in billing/plans.py") {
		t.Errorf("title %q", title)
	}
	eqStrs(t, strs(made["labels"]), []string{"bug", "telemetry-auto-generated", "sentry", "severity-high"}, "labels")
	record := readJSON(t, p, ".factory/inbox/"+id+".json")
	tel := obj(record["telemetry"])
	eq(t, str(tel["culprit_file"]), "billing/plans.py", "culprit")
	eq(t, num(tel["line"]), 23, "line")
	eq(t, num(obj(tel["details"])["users_affected"]), 12, "users affected, as the payload gave it")
	seed := p.Read(".factory/inbox/" + id + "-intent.md")
	for _, want := range []string{"- **Culprit File**: `billing/plans.py:23`", "billing/views.py:57 in pause", "- **Users affected**: 12"} {
		if !strings.Contains(seed, want) {
			t.Errorf("the seed lacks %q", want)
		}
	}
	local := p.Read(".factory/tickets/" + id + ".md")
	for _, written := range []string{jsonText(record), seed, local} {
		for _, secret := range []string{"jane.doe", "FAKEFAKE", "u_991", "session=abc"} {
			if strings.Contains(written, secret) {
				t.Errorf("%q was written", secret)
			}
		}
	}
	if !strings.Contains(p.Read(".factory/inbox/"+id+".raw"), "jane.doe") {
		t.Error("the raw payload is kept unedited")
	}
	seen := ok(t, p, "view", id)
	eq(t, str(obj(seen["telemetry"])["source"]), "sentry", "telemetry kept on view")
	eq(t, len(strs(seen["acceptance_criteria"])), 3, "criteria")
}

func TestTheSameFaultIsNotTicketedTwice(t *testing.T) {
	t.Parallel()
	p, _ := setup(t, "local")
	path := payload(t, p, "sentry.json", sentry)
	first := ok(t, p, "ingest-telemetry", "sentry", path)
	again := ok(t, p, "ingest-telemetry", "sentry", path)
	eq(t, str(again["status"]), "DUPLICATE", "status")
	eq(t, str(again["ticket_id"]), str(first["ticket_id"]), "the open ticket")
	eq(t, num(again["occurrences_ingested"]), 2, "counted")
	ok(t, p, "update", str(first["ticket_id"]), "--state", "closed")
	ok(t, p, "view", str(first["ticket_id"]))
	eq(t, str(ok(t, p, "ingest-telemetry", "sentry", path)["status"]), "CREATED", "a closed fault that returns is a new ticket")
}

// A fault, a finding or a request 0.38.1 recorded is recognised: each digest is taken over the same text. The values
// were computed by Python's json.dumps and hashlib, as 0.38.1 computes them.
func TestDigestsAre0381s(t *testing.T) {
	t.Parallel()
	eq(t, rules.PyASCIISortedSHA1("sentry", "KeyError", "billing/plans.py", 23, nil, nil)[:16], "00298ceaa8df2423", "telemetry")
	eq(t, rules.PyASCIISortedSHA1("sentry", "Ключ", "x", nil, nil, "é\U0001F600")[:16], "9f09bd0c6f2d0225", "telemetry, not ASCII")
	eq(t, rules.PyListDigest("src", "r é", "a.py", "line:1")[:16], "0fb77c5ff0c324eb", "scan finding")
	eq(t, rules.TextSHA256("Title é", "Body\n\"q\"\t\x01"), "4714ac7b86e782960c32275a515225e5d5fd8e74ec8785de86fe705b7a82ce90", "request text")
}

func TestPosthog(t *testing.T) {
	t.Parallel()
	p, _ := setup(t, "local")
	event := map[string]any{"event": "$exception", "distinct_id": "user-77", "properties": map[string]any{
		"$exception_type": "TypeError", "$exception_message": "x is undefined",
		"$current_url": "https://app.example.com/billing?email=jo@example.com", "$browser": "Safari"}}
	made := ok(t, p, "ingest-telemetry", "posthog", payload(t, p, "ph.json", event), "--no-sync")
	eq(t, str(made["title"]), "[BUG/Telemetry] PostHog Error: TypeError on https://app.example.com/billing", "title")
	eq(t, str(made["tracker"]), "not synced", "tracker")
	if p.Exists(".factory/tickets") {
		t.Error("no ticket filed")
	}
	if strings.Contains(p.Read(".factory/inbox/"+str(made["ticket_id"])+".json"), "user-77") {
		t.Error("the user is not kept")
	}
}

func TestDatadog(t *testing.T) {
	t.Parallel()
	p, _ := setup(t, "local")
	alert := map[string]any{"alert_title": "p95 latency above 2s", "tags": "service:checkout,env:prod", "hostname": "web-3", "alert_metric": "http.latency.p95", "text_only_msg": "Latency is high."}
	made := ok(t, p, "ingest-telemetry", "datadog", payload(t, p, "dd.json", alert))
	eq(t, str(made["title"]), "[ALERT/Telemetry] Datadog: p95 latency above 2s (checkout)", "title")
	eqStrs(t, strs(made["labels"]), []string{"alert", "telemetry-auto-generated", "datadog"}, "labels")
}

func TestCILog(t *testing.T) {
	t.Parallel()
	p, _ := setup(t, "local")
	made := ok(t, p, "ingest-telemetry", "github-actions", payload(t, p, "run.log", pytestLog), "--commit", "abc1234")
	eq(t, str(made["title"]), "[CI/Failure] Build Failed in Run tests: tests/test_pause.py::test_pause_twice", "title")
	eqStrs(t, strs(made["labels"]), []string{"ci-failure", "telemetry-auto-generated", "automated-repair"}, "labels")
	data, _ := os.ReadFile(str(made["inbox_path"]))
	var record map[string]any
	_ = json.Unmarshal(data, &record)
	tel := obj(record["telemetry"])
	eq(t, str(tel["culprit_file"]), "tests/test_pause.py", "culprit")
	eq(t, num(tel["line"]), 14, "line")
	eq(t, str(obj(tel["details"])["commit"]), "abc1234", "commit")
}

func TestPythonTracebackLog(t *testing.T) {
	t.Parallel()
	p, _ := setup(t, "local")
	log := "Traceback (most recent call last):\n  File \"app/main.py\", line 10, in run\n    go()\n  File \"app/jobs.py\", line 44, in go\n    raise ValueError(\"bad plan\")\nValueError: bad plan\n"
	made := ok(t, p, "ingest-telemetry", "local-log", payload(t, p, "app.log", log))
	eq(t, str(made["title"]), "[BUG/Telemetry] ValueError: bad plan", "title")
	data, _ := os.ReadFile(str(made["seeded_intent"]))
	if !strings.Contains(string(data), "`app/jobs.py:44`") {
		t.Error(string(data))
	}
}

func TestSourceDefaultsFromSettingsAndBadPayloadsAreRefused(t *testing.T) {
	t.Parallel()
	p, _ := setup(t, "local")
	configure(p, map[string]any{"tickets": map[string]any{"provider": "local"}, "telemetry": map[string]any{"provider": "sentry"}})
	eq(t, str(ok(t, p, "ingest-telemetry", payload(t, p, "s.json", sentry))["status"]), "CREATED", "from the setting")
	for _, c := range []struct {
		source  string
		content any
		want    string
	}{
		{"sentry", "not json", "not valid JSON"},
		{"sentry", map[string]any{"hello": "world"}, "Nothing in the payload looks like a sentry error"},
		{"ci-log", "all 12 tests passed\n", "Nothing in the payload looks like a ci-log error"},
	} {
		if got := refused(t, p, "ingest-telemetry", c.source, payload(t, p, "bad", c.content)); !strings.Contains(got, c.want) {
			t.Errorf("%s: %s", c.source, got)
		}
	}
	names, _ := readDirSorted(p.Path(".factory/inbox"))
	count := 0
	for _, n := range names {
		if strings.HasPrefix(n, "AUTO-") && strings.HasSuffix(n, ".json") {
			count++
		}
	}
	eq(t, count, 1, "only the good payload was ticketed")
}

func TestRemoteTrackerIDIsRemembered(t *testing.T) {
	p, _ := setup(t, "github")
	f := newFake(t, p, "gh")
	f.respond(r("https://github.com/acme/app/issues/88\n", 0, "issue", "create"),
		r(jsonText(withIssue(map[string]any{"number": 88, "labels": []any{}})), 0, "issue", "view", "88"))
	made := ok(t, p, "ingest-telemetry", "sentry", payload(t, p, "s.json", sentry))
	eq(t, str(obj(made["tracker"])["tracker_id"]), "88", "tracker id")
	ok(t, p, "update", str(made["ticket_id"]), "--state", "blocked")
	if !f.called("gh", "issue", "edit", "88", "--add-label", "mach:blocked") {
		t.Errorf("calls %v", f.calls())
	}
	eq(t, str(obj(ok(t, p, "view", str(made["ticket_id"]))["telemetry"])["source"]), "sentry", "telemetry kept")
}

// tests/test_ticket.py::HelperTest

func TestRedactAndAcceptanceCriteria(t *testing.T) {
	t.Parallel()
	text := rules.Redact(`user bob@corp.io sent Authorization: Bearer abc.def password="hunter2" id 0123456789abcdef0123456789abcdef01 ok`)
	for _, secret := range []string{"bob@corp.io", "abc.def", "hunter2", "0123456789abcdef"} {
		if strings.Contains(text, secret) {
			t.Errorf("%q in %q", secret, text)
		}
	}
	eq(t, rules.Redact("KeyError in billing/plans.py line 23"), "KeyError in billing/plans.py line 23", "plain text")
	body := "Intro\n- loose bullet\n\n**Acceptance Criteria:**\n1. First\n2) Second\n\n### Other\n- no\n- [ ] boxed anywhere"
	eqStrs(t, AcceptanceCriteria(body), []string{"First", "Second", "boxed anywhere"}, "criteria")
}
