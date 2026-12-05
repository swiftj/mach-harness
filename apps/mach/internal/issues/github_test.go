package issues

import (
	"slices"
	"strings"
	"testing"

	"mach/internal/issues/rules"
	"mach/internal/testkit"
)

const (
	repo   = "acme/app"
	nonce  = "0123456789abcdef0123456789abcdef"
	tokenA = "0123456789abcdef"
	tokenB = "fedcba9876543210"
	sliceW = "Teammates join without an admin.\n"
	sliceS = "# SLICE-001\n\nInvite a teammate by email.\n"
)

func mustText(s string, err error) string {
	if err != nil {
		panic(err)
	}
	return s
}

// githubWorld is a project whose origin is acme/app on GitHub, with an epic (#41) and one slice issue (#57) a product
// manager (ada-pm) approved and marked ready. This Factory runs as erin-eng.
func githubWorld(t *testing.T) (*testkit.Project, *fake) {
	t.Helper()
	p, _ := setup(t, "github")
	p.Git("remote", "add", "origin", "git@github.com:acme/app.git")
	f := newFake(t, p, "gh")
	body := mustText(rules.SliceIssueBody(rules.SliceBodyFields{SliceID: "SLICE-001", Revision: 1, Epic: 41, Why: sliceW, Spec: sliceS}))
	approval := mustText(rules.ApprovalComment(rules.ApprovalFields{SliceID: "SLICE-001", Revision: 1, Login: "ada-pm",
		SpecSHA256: rules.SHA256Hex(sliceS), WhySHA256: rules.SHA256Hex(sliceW)}))
	epic := mustText(rules.EpicIssueBody("EPIC-001", []string{"Teams work together"}, nil, false))
	f.github(func(g *fakeGitHub) {
		g.Repo, g.Me = repo, "erin-eng"
		g.Accounts = map[string]fakeAccount{"ada-pm": {ID: 1, Role: "write"}, "erin-eng": {ID: 2, Role: "write"}, "sam-dev": {ID: 3, Role: "write"},
			"rita-reader": {ID: 4, Role: "read"}}
		g.Labels = []string{"mach:project", "mach:epic", "mach:slice", "mach:ready", "mach:question", "mach:shipped"} // mach:building is made when first needed
		g.Issues["41"] = &fakeIssue{Number: 41, State: "open", Title: "Teams", Body: epic, Labels: []string{"mach:epic"}, SubIssues: []int64{57}, UpdatedAt: "2026-12-01T00:00:00Z"}
		g.Issues["57"] = &fakeIssue{Number: 57, State: "open", Title: "Invite a teammate", Body: body, Labels: []string{"mach:slice", "mach:ready"},
			UpdatedAt: "2026-12-02T00:00:00Z", Events: []fakeEvent{{Event: "labeled", Label: "mach:ready", Login: "ada-pm", At: "2026-12-02T00:00:00Z"}}}
		g.comment(g.Issues["57"], "ada-pm", approval)
	})
	return p, f
}

func writes(calls [][]string) [][]string {
	var found [][]string
	for _, c := range calls {
		joined := strings.Join(c, " ")
		if strings.Contains(joined, "issue edit") || strings.Contains(joined, "issue comment") || strings.Contains(joined, "issue create") ||
			strings.Contains(joined, "issue close") || strings.Contains(joined, "--method") || strings.Contains(joined, "label create") {
			found = append(found, c)
		}
	}
	return found
}

// tests/test_mach_product_intake.py::AcceptanceTest, as far as the ticket station's check goes.
func TestSliceCheckAcceptsAnApprovedSliceAndReadsOnly(t *testing.T) {
	p, f := githubWorld(t)
	got := ok(t, p, "slice-check", "57")
	d := obj(got["decision"])
	eq(t, str(d["state"]), "accepted", "state")
	eq(t, str(d["why"]), sliceW, "why, verbatim")
	eq(t, str(d["spec"]), sliceS, "spec, verbatim")
	eq(t, str(d["approved_by"]), "ada-pm", "approved by")
	eq(t, str(obj(d["marker"])["slice_id"]), "SLICE-001", "marker")
	epic := obj(got["epic"])
	eq(t, str(epic["epic_id"]), "EPIC-001", "epic")
	eq(t, str(epic["form"]), "sub_issues", "form")
	eq(t, num(epic["order"].([]any)[0]), 57, "order")
	eq(t, got["building"], any(false), "building")
	if w := writes(f.calls()); len(w) > 0 {
		t.Errorf("a read wrote: %v", w)
	}
}

func TestSliceCheckRefusals(t *testing.T) {
	p, f := githubWorld(t)
	f.github(func(g *fakeGitHub) {
		g.Issues["57"].Body = strings.Replace(g.Issues["57"].Body, "by email", "by phone", 1)
	})
	d := obj(ok(t, p, "slice-check", "57")["decision"])
	eq(t, str(d["reason"]), rules.SliceNotAccepted["edited"], "edited")
	if d["why"] != nil || d["spec"] != nil {
		t.Error("nothing is given from a slice that does not count")
	}

	p, f = githubWorld(t)
	f.github(func(g *fakeGitHub) { g.Issues["57"].Events[0].Login = "rita-reader" })
	eq(t, str(obj(ok(t, p, "slice-check", "57")["decision"])["reason"]), rules.SliceNotAccepted["no_role"], "a reader marked it ready")

	p, f = githubWorld(t)
	f.github(func(g *fakeGitHub) { g.Issues["41"].Body = "Not written by Studio." })
	d = obj(ok(t, p, "slice-check", "57")["decision"])
	eq(t, str(d["reason"]), "Not accepted: its epic issue #41 is not an epic written by MACH Product Studio.", "epic")

	p, f = githubWorld(t)
	f.github(func(g *fakeGitHub) { g.Fail = map[string]string{"/events": "dial tcp: i/o timeout"} })
	got := ok(t, p, "slice-check", "57")
	eq(t, got["transient"], any(true), "a network failure is transient")
	if !strings.Contains(str(obj(got["decision"])["reason"]), "(network)") {
		t.Error(got["decision"])
	}
	if strings.Contains(jsonText(got), "dial tcp") {
		t.Error("gh's own words are never relayed")
	}
	refused(t, p, "slice-check", "0")
}

func TestSliceListAndIDs(t *testing.T) {
	p, f := githubWorld(t)
	f.github(func(g *fakeGitHub) {
		taken := *g.Issues["57"]
		taken.Number, taken.Labels = 58, []string{"mach:slice", "mach:building"}
		g.Issues["58"] = &taken
		g.Issues["59"] = &fakeIssue{Number: 59, State: "open", Labels: []string{"mach:ready"}, Body: "not a slice"}
	})
	list := ok(t, p, "slice-list")
	issues := list["issues"].([]any)
	eq(t, len(issues), 2, "slices only")
	eq(t, num(obj(issues[0])["number"]), 57, "ready")
	eq(t, obj(issues[1])["taken"], any(true), "taken")
	ids := ok(t, p, "slice-ids")
	eqStrs(t, strs(ids["slice_ids"]), []string{"SLICE-001"}, "ids")
}

func TestSliceStatusBuildingThenAgain(t *testing.T) {
	p, f := githubWorld(t)
	got := ok(t, p, "slice-status", "57", "--repository", repo, "--moment", "building", "--ref", "SLICE-001@r1", "--nonce", nonce)
	eq(t, str(got["status"]), "done", "status")
	eq(t, str(got["comment"]), "posted", "comment")
	eqStrs(t, strs(got["labels_added"]), []string{"mach:building"}, "added")
	eqStrs(t, strs(got["labels_removed"]), []string{"mach:ready", "mach:question"}, "removed")
	if !slices.ContainsFunc(f.calls(), func(c []string) bool {
		return len(c) > 2 && c[1] == "label" && c[2] == "create" && !slices.Contains(c, "--force")
	}) {
		t.Error("a missing MACH label is created, never with --force")
	}
	issue := f.gh().Issues["57"]
	if !slices.Contains(issue.Labels, "mach:building") || slices.Contains(issue.Labels, "mach:ready") {
		t.Errorf("labels %v", issue.Labels)
	}
	last := issue.Comments[len(issue.Comments)-1].Body
	if !strings.HasPrefix(last, "The MACH Factory has started building SLICE-001 revision 1.") {
		t.Error(last)
	}
	again := ok(t, p, "slice-status", "57", "--repository", repo, "--moment", "building", "--ref", "SLICE-001@r1", "--nonce", nonce)
	eq(t, str(again["status"]), "already_done", "the marker says it was written")
	eq(t, len(f.gh().Issues["57"].Comments), 2, "never posted twice")
}

func TestSliceStatusShippedClosesAndCommentsCanBeOff(t *testing.T) {
	p, f := githubWorld(t)
	configure(p, map[string]any{"tickets": map[string]any{"provider": "github", "github": map[string]any{"status_comments": false}}})
	got := ok(t, p, "slice-status", "57", "--repository", repo, "--moment", "shipped", "--ref", "SLICE-001@r1", "--nonce", nonce)
	eq(t, str(got["comment"]), "off", "comment")
	eq(t, got["closed"], any(true), "closed")
	eq(t, f.gh().Issues["57"].State, "closed", "state")
	eq(t, len(f.gh().Issues["57"].Comments), 1, "no comment")
}

func TestSliceStatusQuestionIsQuotedAndQuiet(t *testing.T) {
	p, f := githubWorld(t)
	question := payload(t, p, "q.md", "Should @someone see #3? token ghp_"+strings.Repeat("a", 36))
	ok(t, p, "slice-status", "57", "--repository", repo, "--moment", "question", "--ref", "SLICE-001@r1", "--nonce", nonce, "--question-file", question)
	comments := f.gh().Issues["57"].Comments
	body := comments[len(comments)-1].Body
	if strings.Contains(body, "@someone") || strings.Contains(body, "ghp_") || !strings.Contains(body, "Their question, as written:") {
		t.Error(body)
	}
}

func TestSliceStatusIsWrittenOnlyOnTheOriginsOwnIssue(t *testing.T) {
	p, f := githubWorld(t)
	if got := refused(t, p, "slice-status", "57", "--repository", "other/app", "--moment", "building", "--ref", "SLICE-001@r1", "--nonce", nonce); !strings.Contains(got, "not this project's origin") {
		t.Error(got)
	}
	refused(t, p, "slice-status", "57", "--repository", repo, "--moment", "building", "--ref", "SLICE-001@r1", "--nonce", "short")
	refused(t, p, "slice-status", "57", "--repository", repo, "--moment", "building", "--ref", "not an id", "--nonce", nonce)
	f.github(func(g *fakeGitHub) { g.Issues["57"].Repo = "acme/elsewhere" })
	got := ok(t, p, "slice-status", "57", "--repository", repo, "--moment", "building", "--ref", "SLICE-001@r1", "--nonce", nonce)
	eq(t, str(got["status"]), "pending", "status")
	eq(t, str(got["kind"]), "moved", "an issue that moved is never written to")
	if w := writes(f.calls()); len(w) > 0 {
		t.Errorf("wrote %v", w)
	}
	f.github(func(g *fakeGitHub) {
		g.Issues["57"].Repo = ""
		g.Fail = map[string]string{"issue view": "HTTP 401: Bad credentials"}
	})
	eq(t, str(ok(t, p, "slice-status", "57", "--repository", repo, "--moment", "building", "--ref", "SLICE-001@r1", "--nonce", nonce)["kind"]), "auth", "kind")
}

// tests/test_team_factory.py::ClaimTest, as far as one Factory's claim goes.
func TestSliceClaimWonThenLostByAnother(t *testing.T) {
	p, f := githubWorld(t)
	got := ok(t, p, "slice-claim", "57", "--repository", repo, "--slice", "SLICE-001", "--revision", "1", "--token", tokenA)
	eq(t, str(got["status"]), "won", "won")
	eq(t, str(obj(got["holder"])["login"]), "erin-eng", "holder")
	again := ok(t, p, "slice-claim", "57", "--repository", repo, "--slice", "SLICE-001", "--revision", "1", "--token", tokenA)
	eq(t, str(again["status"]), "won", "its own claim counts")
	eq(t, len(f.gh().Issues["57"].Comments), 2, "nothing is posted twice")

	// A second Factory, signed in as sam-dev, finds the slice held and posts nothing.
	f.github(func(g *fakeGitHub) { g.Me = "sam-dev" })
	lost := ok(t, p, "slice-claim", "57", "--repository", repo, "--slice", "SLICE-001", "--revision", "1", "--token", tokenB)
	eq(t, str(lost["status"]), "lost", "lost")
	eq(t, str(obj(lost["holder"])["login"]), "erin-eng", "holder named")
	eq(t, len(f.gh().Issues["57"].Comments), 2, "nothing posted by the loser")

	// A person's word: it takes the slice over.
	over := ok(t, p, "slice-claim", "57", "--repository", repo, "--slice", "SLICE-001", "--revision", "1", "--token", tokenB, "--take-over")
	eq(t, str(over["status"]), "won", "taken over")
	eq(t, str(obj(over["taken_over_from"])["login"]), "erin-eng", "from")

	// The first Factory withdraws its claim.
	f.github(func(g *fakeGitHub) { g.Me = "erin-eng" })
	id := f.gh().Issues["57"].Comments[1].ID
	w := ok(t, p, "slice-claim", "57", "--repository", repo, "--slice", "SLICE-001", "--revision", "1", "--token", tokenA, "--withdraw", "stopped", "--comment-id", itoa64(id))
	eq(t, str(w["status"]), "done", "withdrawn")
	if !strings.HasPrefix(f.gh().Issues["57"].Comments[1].Body, "Withdrawn:") {
		t.Error(f.gh().Issues["57"].Comments[1].Body)
	}
	eq(t, str(ok(t, p, "slice-claim", "57", "--repository", repo, "--slice", "SLICE-001", "--revision", "1", "--token", tokenA, "--withdraw", "stopped", "--comment-id", itoa64(id))["status"]),
		"already_done", "again")
}

func TestASlowClaimGoesStaleAndANewFactoryTakesIt(t *testing.T) {
	p, f := githubWorld(t)
	f.github(func(g *fakeGitHub) { g.Me = "sam-dev" })
	ok(t, p, "slice-claim", "57", "--repository", repo, "--slice", "SLICE-001", "--revision", "1", "--token", tokenB)
	f.github(func(g *fakeGitHub) { g.Me = "erin-eng" })
	got := ok(t, p, "slice-claim", "57", "--repository", repo, "--slice", "SLICE-001", "--revision", "1", "--token", tokenA, "--stale-before", "2027-01-01T00:00:00Z")
	eq(t, str(got["status"]), "won", "a stale claim holds nothing")
	eq(t, str(obj(got["stale_holder"])["login"]), "sam-dev", "the stale holder is named")
}

func TestSliceClaimRefusedWhenTheIssueChanged(t *testing.T) {
	p, f := githubWorld(t)
	got := ok(t, p, "slice-claim", "57", "--repository", repo, "--slice", "SLICE-001", "--revision", "2", "--token", tokenA)
	eq(t, str(got["status"]), "refused", "refused")
	eq(t, str(got["kind"]), "changed", "kind")
	f.github(func(g *fakeGitHub) { g.Issues["57"].State = "closed" })
	eq(t, str(ok(t, p, "slice-claim", "57", "--repository", repo, "--slice", "SLICE-001", "--revision", "1", "--token", tokenA)["kind"]), "not_open", "closed")
}

// tests/test_team_factory.py::SignOfLifeTest, as far as the ticket station's write goes.
func TestSliceAlive(t *testing.T) {
	p, f := githubWorld(t)
	ok(t, p, "slice-claim", "57", "--repository", repo, "--slice", "SLICE-001", "--revision", "1", "--token", tokenA)
	alive := func(moved, due string) map[string]any {
		return ok(t, p, "slice-alive", "57", "--repository", repo, "--slice", "SLICE-001", "--revision", "1", "--token", tokenA, "--moved-at", moved, "--due-before", due)
	}
	eq(t, str(alive("2026-12-04T12:00:00Z", "2026-12-04T09:00:00Z")["kind"]), "not_due", "the claim is recent")
	eq(t, str(alive("2026-12-04T09:00:00Z", "2026-12-05T00:00:00Z")["kind"]), "no_progress", "the work has not moved")
	done := alive("2026-12-04T12:00:00Z", "2026-12-05T00:00:00Z")
	eq(t, str(done["status"]), "done", "posted")
	comments := f.gh().Issues["57"].Comments
	if !strings.Contains(comments[len(comments)-1].Body, "<!-- mach:alive v1 slice=SLICE-001 revision=1 factory="+tokenA+" moved=2026-12-04T12:00:00Z -->") {
		t.Error(comments[len(comments)-1].Body)
	}
	if str(alive("2026-12-04T13:00:00Z", "2026-12-04T09:00:00Z")["alive_posted_at"]) == "" {
		t.Error("the sign of life is read back")
	}
	other := ok(t, p, "slice-alive", "57", "--repository", repo, "--slice", "SLICE-001", "--revision", "1", "--token", tokenB, "--moved-at", "2026-12-04T12:00:00Z", "--due-before", "2026-12-05T00:00:00Z")
	eq(t, str(other["kind"]), "not_held", "another token's claim is not revived")
	refused(t, p, "slice-alive", "57", "--repository", repo, "--slice", "SLICE-001", "--revision", "1", "--token", tokenA, "--moved-at", "yesterday", "--due-before", "2026-12-05T00:00:00Z")
}

// tests/test_epic_view.py::FactoryCommentTest and OthersUnaffectedTest, as far as the ticket station goes.
func TestEpicViewPostedThenReplacedNeverTwice(t *testing.T) {
	p, f := githubWorld(t)
	view := payload(t, p, "view.md", "How invites work.\n")
	commit := strings.Repeat("a", 40)
	got := ok(t, p, "epic-view", "41", "--repository", repo, "--epic-id", "EPIC-001", "--commit", commit, "--view-file", view)
	eq(t, str(got["comment"]), "posted", "posted")
	eq(t, str(ok(t, p, "epic-view", "41", "--repository", repo, "--epic-id", "EPIC-001", "--commit", commit, "--view-file", view)["status"]), "already_done", "the same view")
	later := payload(t, p, "view2.md", "How invites work now.\n")
	eq(t, str(ok(t, p, "epic-view", "41", "--repository", repo, "--epic-id", "EPIC-001", "--commit", strings.Repeat("b", 40), "--view-file", later)["comment"]), "replaced", "replaced")
	eq(t, len(f.gh().Issues["41"].Comments), 1, "one comment")
	eq(t, str(ok(t, p, "epic-view", "41", "--repository", repo, "--epic-id", "EPIC-002", "--commit", commit, "--view-file", view)["kind"]), "refused", "another epic's issue")
}

func TestEpicCheckAcceptances(t *testing.T) {
	p, f := githubWorld(t)
	commit := strings.Repeat("c", 40)
	f.github(func(g *fakeGitHub) {
		g.comment(g.Issues["41"], "ada-pm", mustText(rules.AcceptanceComment("EPIC-001", "r1", commit, "accepted", "ada-pm", strings.Repeat("d", 64))))
		g.comment(g.Issues["41"], "rita-reader", mustText(rules.AcceptanceComment("EPIC-001", "r1", commit, "rejected", "rita-reader", strings.Repeat("d", 64))))
		g.comment(g.Issues["41"], "sam-dev", mustText(rules.AcceptanceComment("EPIC-001", "r1", commit, "accepted", "ada-pm", strings.Repeat("d", 64))))
	})
	got := ok(t, p, "epic-check", "41", "--release", "r1", "--commit", commit)
	list := got["acceptances"].([]any)
	eq(t, len(list), 3, "all three")
	eq(t, str(obj(list[0])["problem"]), "", "ada-pm's counts")
	eq(t, str(obj(list[1])["problem"]), "it was written by an account without the triage, write, maintain or admin role", "a reader")
	eq(t, str(obj(list[2])["problem"]), "it was not written by the account it names", "forged")
	refused(t, p, "epic-check", "41", "--release", "r1")
}

// tests/test_mach_product_principles.py::TicketCheckTest
func TestPrinciplesCheck(t *testing.T) {
	p, f := githubWorld(t)
	items := []rules.Principle{{ID: "PP-01", Title: "Versions stay as published", Statement: "A published version MUST NOT be edited in place.", Reason: "Readers rely on it.", Status: "active", Revision: 1}}
	body := mustText(rules.ProjectIssueBody("team-space", "Teams work.", []string{"Teams can work"}, &rules.PublishedPrinciples{Revision: 1, Principles: items}, nil))
	f.github(func(g *fakeGitHub) {
		g.Issues["10"] = &fakeIssue{Number: 10, State: "open", Body: body, Labels: []string{"mach:project"}}
		g.comment(g.Issues["10"], "ada-pm", mustText(rules.PrinciplesApprovalComment(1, "ada-pm", rules.PrinciplesSHA256(items))))
	})
	got := ok(t, p, "principles-check")
	d := obj(got["decision"])
	eq(t, str(d["state"]), "accepted", "state")
	eq(t, str(d["approved_by"]), "ada-pm", "by")
	eq(t, num(got["number"]), 10, "the project's issue")
	eq(t, str(obj(d["principles"].([]any)[0])["statement"]), items[0].Statement, "statement")
	if w := writes(f.calls()); len(w) > 0 {
		t.Errorf("a read wrote: %v", w)
	}
	f.github(func(g *fakeGitHub) { g.Issues["10"].Body = strings.Replace(body, "in place", "in-place", 1) })
	eq(t, str(obj(ok(t, p, "principles-check", "10")["decision"])["reason"]), rules.PrinciplesNotAccepted["edited"], "edited")
	f.github(func(g *fakeGitHub) {
		g.Issues["10"].Body = body
		g.Accounts["ada-pm"] = fakeAccount{ID: 1, Role: "read"}
	})
	eq(t, str(obj(ok(t, p, "principles-check")["decision"])["reason"]), rules.PrinciplesNotAccepted["no_role"], "a reader")
	f.github(func(g *fakeGitHub) {
		g.Issues["10"].Body = mustText(rules.ProjectIssueBody("team-space", "Teams work.", []string{"Teams can work"}, nil, nil))
	})
	eq(t, str(obj(ok(t, p, "principles-check")["decision"])["state"]), "none", "none")
	f.github(func(g *fakeGitHub) {
		second := *g.Issues["10"]
		second.Number = 11
		g.Issues["11"] = &second
	})
	d = obj(ok(t, p, "principles-check")["decision"])
	eq(t, str(d["reason"]), rules.PrinciplesNotAccepted["several"], "several")
	eq(t, len(d["project_issues"].([]any)), 2, "named")
	if _, has := obj(ok(t, p, "principles-check", "10")["decision"])["project_issues"]; has {
		t.Error("an issue named by number is read as before")
	}
}

// tests/test_mach_monitoring.py::WhichIssuesTest, as far as the ticket station's check goes.
func TestRequestCheckMonitoringAccount(t *testing.T) {
	p, f := githubWorld(t)
	configure(p, map[string]any{"tickets": map[string]any{"provider": "github", "github": map[string]any{"monitor_accounts": []any{map[string]any{"login": "sentry-bot", "id": 77}}}}})
	f.github(func(g *fakeGitHub) {
		g.Accounts["sentry-bot"] = fakeAccount{ID: 77, Role: "write", Type: "Bot"}
		g.Issues["90"] = &fakeIssue{Number: 90, State: "open", Author: "sentry-bot", Title: "Crash in billing", Body: "mach-fault: 0123456789abcdef\n",
			Events: []fakeEvent{{Event: "labeled", Label: "mach:request", Login: "sentry-bot", At: "t1"}}}
		g.Issues["91"] = &fakeIssue{Number: 91, State: "open", Author: "ada-pm", Title: "Please add invites", Body: "x"}
	})
	got := ok(t, p, "request-check", "90")
	eq(t, str(obj(got["decision"])["state"]), "accepted", "a monitoring account's own request")
	eq(t, str(got["fault"]), "0123456789abcdef", "fault")
	eq(t, str(obj(ok(t, p, "request-check", "91")["decision"])["state"]), "not_monitoring", "a person's request")
	if w := writes(f.calls()); len(w) > 0 {
		t.Errorf("a read wrote: %v", w)
	}
	configure(p, map[string]any{"tickets": map[string]any{"provider": "local"}})
	refused(t, p, "request-check", "90")
}

func TestNoGitHubRemoteMeansNoGhCall(t *testing.T) {
	p, f := githubWorld(t)
	p.Git("remote", "set-url", "origin", "/some/where/else")
	got := ok(t, p, "slice-list")
	eq(t, str(obj(got["failure"])["kind"]), "no_github", "kind")
	eq(t, len(f.calls()), 0, "gh is not asked")
}
