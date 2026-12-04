package merge

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"mach/internal/scan"
	"mach/internal/station/merge/record"
	"mach/internal/work"
)

func landedSpec(sliceID string, rows ...string) string {
	effects := "None."
	if len(rows) > 0 {
		effects = "| Shipped rule | Effect | In this slice | Note |\n|---|---|---|---|\n" + strings.Join(rows, "\n")
	}
	return "# " + sliceID + ": Something else\n\n## Summary\n\nOther work.\n\n## Effects on shipped behaviour\n\n" + effects + "\n"
}

func (f *fx) assertSentBack(approved string) map[string]any {
	f.t.Helper()
	cell := f.cell()
	if cell["stage"] != "built" || cell["review"] != "VOID" || cell["revalidated"] != nil || cell["change_record"] != nil {
		f.t.Fatalf("cell %v %v", cell["stage"], cell["review"])
	}
	if f.mainLog()[0] != "landed" {
		f.t.Fatal("something landed")
	}
	parents := strings.Fields(f.GitIn(f.work(), "rev-list", "--parents", "-n", "1", "HEAD"))
	if parents[1] != approved {
		f.t.Fatal("the merge of main is not on top of the approved commit")
	}
	d := f.decision()
	void := d["void"].(map[string]any)
	if d["outcome"] != "VOID" || void["approved_commit"] != approved || void["branch_commit"] != f.head() {
		f.t.Fatalf("decision %v", d)
	}
	if _, err := os.Stat(void["findings_path"].(string)); err != nil {
		f.t.Fatal(err)
	}
	return void
}

func TestAFileThisTicketAlsoChangedVoidsTheApproval(t *testing.T) {
	t.Parallel()
	f := fixture(t, "approved")
	approved := f.head()
	f.commitMain(map[string]string{"README.md": readme(f)}) // the same edit: clean, the suite passes
	msg := f.refused("landed-overlap", "run", id)
	if !strings.Contains(msg, "changed files this ticket also changed: README.md") || !strings.Contains(msg, "Nothing was merged") {
		t.Fatal(msg)
	}
	void := f.assertSentBack(approved)
	if !reflect.DeepEqual(void["landed_files"], []any{"README.md"}) {
		t.Fatal(void)
	}
	g := f.gates("merge.landed_overlap")
	if len(g) != 1 || g[0]["outcome"] != "refuse" || g[0]["reason_code"] != "landed-overlap" || g[0]["files"] != float64(1) || g[0]["landed_commits"] != float64(1) {
		t.Fatalf("%v", g)
	}
}

func TestALandedSliceChangingARuleThisSpecListsVoidsTheApproval(t *testing.T) {
	t.Parallel()
	f := fixture(t, "approved")
	approved := f.head()
	spec := f.cellDir("spec.md")
	text, _ := os.ReadFile(spec)
	own := strings.Replace(string(text), "## Effects on shipped behaviour\n\nNone.\n", "", 1) +
		"\n## Effects on shipped behaviour\n\n| Shipped rule | Effect | In this slice | Note |\n|---|---|---|---|\n| SLICE-003/FR-02 | kept | AC-01 | Still holds. |\n"
	os.WriteFile(spec, []byte(own), 0o644)
	f.commitMain(map[string]string{"specs/slices/SLICE-004-late-returns.md": landedSpec("SLICE-004", "| SLICE-003/FR-02 | replaced | FR-01 | |"),
		"app/returns.py": "RETURNS = True\n"})
	msg := f.refused("landed-overlap", "run", id)
	if !strings.Contains(msg, "SLICE-004 landed on main (specs/slices/SLICE-004-late-returns.md): it replaced SLICE-003/FR-02, and this ticket's spec lists it.") ||
		strings.Contains(msg, "changed files this ticket also changed") {
		t.Fatal(msg)
	}
	if void := f.assertSentBack(approved); !reflect.DeepEqual(void["landed_slices"], []any{"SLICE-004"}) {
		t.Fatal(void)
	}
}

func TestALandedSliceRetiringARuleOfADependencyVoidsTheApproval(t *testing.T) {
	t.Parallel()
	f := fixture(t, "approved")
	approved := f.head()
	f.edit(f.cellDir("cell.json"), func(m map[string]any) {
		m["product"] = map[string]any{"slice_id": "SLICE-001", "revision": 1, "depends_on": []any{"SLICE-003"}}
	})
	f.commitMain(map[string]string{"specs/slices/SLICE-004-late-returns.md": landedSpec("SLICE-004", "| SLICE-003/INV-01 | retired | | The reason. |")})
	if msg := f.refused("landed-overlap", "run", id); !strings.Contains(msg, "it retired SLICE-003/INV-01, and this ticket's slice depends on SLICE-003") {
		t.Fatal(msg)
	}
	f.assertSentBack(approved)
}

func TestUnrelatedWorkLandsAndTheTicketMerges(t *testing.T) {
	t.Parallel()
	f := fixture(t, "approved")
	approved := f.head()
	f.commitMain(map[string]string{"app/later.py": "VALUE = 1\n", "specs/slices/SLICE-005-quiet.md": landedSpec("SLICE-005"),
		"docs/changes/LOCAL-009.md": "another ticket's change record\n"})
	if done := f.result("run", id); done.Status != "MERGED" {
		t.Fatal(done.Status)
	}
	if !f.has(approved, "main") {
		t.Fatal("not landed")
	}
	if g := f.gates("merge.landed_overlap"); len(g) != 1 || g[0]["outcome"] != "pass" || g[0]["files"] != float64(0) {
		t.Fatalf("%v", g)
	}
}

func TestMainNotMovedMakesNoCheckAndTheSettingTurnsItOff(t *testing.T) {
	t.Parallel()
	f := fixture(t, "approved")
	if f.result("run", id).Status != "MERGED" || len(f.gates("merge.landed_overlap")) != 0 {
		t.Fatal("checked")
	}
	g := fixture(t, "approved")
	g.config(`{"merge": {"revalidate_overlap": false}}`)
	g.commitMain(map[string]string{"README.md": readme(g)})
	if strings.Contains(strings.Join(g.plan().Would, " "), "check what landed") {
		t.Fatal("the plan still checks")
	}
	if g.result("run", id).Status != "MERGED" || len(g.gates("merge.landed_overlap")) != 0 {
		t.Fatal("checked")
	}
}

// ---- the pull request method ----

func prFixture(t *testing.T) (*fx, string, string) {
	f := fixture(t, "approved")
	bare := f.origin()
	f.config(`{"merge": {"mode": "auto", "method": "pr"}}`)
	return f, bare, f.gh()
}

func TestAPullRequestIsOpenedAndMergedAtTheApprovedCommitWithItsRecord(t *testing.T) {
	f, bare, gh := prFixture(t)
	approved := f.head()
	done := f.result("run", id)
	if done.Status != "MERGED" || done.PullRequest != "https://github.com/acme/app/pull/12" || *done.MergeCommit != strings.Repeat("f", 40) {
		t.Fatalf("%+v", done)
	}
	tip := f.head()
	entry := f.cell()["change_record"].(map[string]any)
	if entry["commit"] != tip || entry["parent"] != approved {
		t.Fatal(entry)
	}
	if !strings.HasPrefix(f.GitIn(filepath.Dir(bare), "ls-remote", bare, "refs/heads/feature/LOCAL-001"), tip) {
		t.Fatal("the branch was not pushed at the record commit")
	}
	calls := strings.Join(ghCalls(gh), "\n")
	for _, want := range []string{"--title LOCAL-001: Invite a teammate by email", "**Risk tier:** Medium", "PASS: 8 of 8 checks passed", "architecture APPROVE",
		"No person's approval was required", "Approved commit: `" + approved + "`", "Change record: `docs/changes/LOCAL-001.md`",
		"pr merge https://github.com/acme/app/pull/12 --merge --match-head-commit " + tip} {
		if !strings.Contains(calls, want) {
			t.Errorf("gh was not given %q", want)
		}
	}
	if f.cell()["stage"] != "merged" || f.mainLog()[0] == "Merge LOCAL-001: Invite a teammate by email" {
		t.Fatal("a pull request merges nothing into the project's own folder")
	}
}

func TestAPullRequestThatCannotMergeYetIsLeftOpenAndOpenedOnce(t *testing.T) {
	f, _, gh := prFixture(t)
	os.WriteFile(filepath.Join(gh, "block"), nil, 0o644)
	done := f.result("run", id)
	if done.Status != "PR_OPEN" || !strings.Contains(done.Note, "required status checks are pending") || f.cell()["stage"] != "pr-open" {
		t.Fatalf("%+v", done)
	}
	p := f.plan()
	if p.ApprovalValid || !p.RecordCommit || !p.Allowed || strings.Contains(strings.Join(p.Would, " "), "change record") {
		t.Fatalf("the record commit keeps the approval: %+v", p)
	}
	os.Remove(filepath.Join(gh, "block"))
	again := f.result("run", id)
	if again.Status != "MERGED" || again.ChangeRecord.Written {
		t.Fatalf("%+v", again)
	}
	if n := strings.Count(strings.Join(ghCalls(gh), "\n"), "pr create"); n != 1 {
		t.Fatalf("opened %d times", n)
	}
}

func TestAnyOtherCommitAfterTheRecordVoidsTheApproval(t *testing.T) {
	f, _, gh := prFixture(t)
	os.WriteFile(filepath.Join(gh, "block"), nil, 0o644)
	f.result("run", id)
	f.commitWork("app/extra.py", "LATER = True\n")
	if !f.plan().ApprovalVoid {
		t.Fatal("not void")
	}
	f.refused("approval-void", "run", id)
}

func TestManualModeOpensNoPullRequest(t *testing.T) {
	f, _, gh := prFixture(t)
	f.config(`{"merge": {"mode": "manual", "method": "pr"}}`)
	f.refused("merge-refused", "run", id)
	if calls := ghCalls(gh); len(calls) != 1 || calls[0] != "" {
		t.Fatal(calls)
	}
}

func votes(f *fx, seat string, findings ...map[string]any) {
	data, _ := json.Marshal(map[string]any{"reviewer": seat, "vote": "APPROVE", "findings": findings})
	os.WriteFile(f.cellDir("review", "round-2", "votes", seat+".json"), data, 0o644)
}

func note(title, file string, line int) map[string]any {
	return map[string]any{"severity": "note", "title": title, "detail": "About " + title + ".", "file": file, "line": line, "rule": "FR-01"}
}

func TestFindingsArePostedOnceAsOneReview(t *testing.T) {
	f, _, gh := prFixture(t)
	votes(f, "architecture", note("On a changed line", "app/invite.py", 1))
	votes(f, "security", note("Outside", "../etc/passwd", 1), note("Hi @octocat Fixes #3", "", 0))
	os.WriteFile(filepath.Join(gh, "block"), nil, 0o644)
	first := f.result("run", id)
	posted := first.FindingsPosted
	if !posted.Posted || posted.How != "review" || *posted.Inline != 1 || *posted.Summary != 2 {
		t.Fatalf("%+v", posted)
	}
	posts := ghPosts(gh)
	if len(posts) != 1 {
		t.Fatal(posts)
	}
	var review reviewPayload
	json.Unmarshal([]byte(posts[0]), &review)
	if review.Event != "COMMENT" || review.CommitID != f.head() || len(review.Comments) != 1 || review.Comments[0].Path != "app/invite.py" {
		t.Fatalf("%+v", review)
	}
	for _, want := range []string{"the approved commit with its change record added", "file not shown: **Outside**", "@\u200boctocat", "#\u200b3"} {
		if !strings.Contains(review.Body, want) {
			t.Errorf("review body lacks %q:\n%s", want, review.Body)
		}
	}
	if strings.Contains(review.Body, "../etc/passwd") {
		t.Error("a path outside the repository was shown")
	}
	os.Remove(filepath.Join(gh, "block"))
	second := f.result("run", id)
	if second.Status != "MERGED" || second.FindingsPosted.Posted || !strings.Contains(second.FindingsPosted.Reason, "Already done") || len(ghPosts(gh)) != 1 {
		t.Fatalf("%+v", second.FindingsPosted)
	}
}

func TestAFailedReviewFallsBackToACommentAndAFailureNeverStopsTheMerge(t *testing.T) {
	f, _, gh := prFixture(t)
	votes(f, "architecture", note("On a changed line", "app/invite.py", 1))
	os.WriteFile(filepath.Join(gh, "apifail"), nil, 0o644)
	done := f.result("run", id)
	if done.Status != "MERGED" || done.FindingsPosted.How != "comment" || done.FindingsPosted.ReviewFailed != "HTTP 422: Unprocessable Entity" {
		t.Fatalf("%+v", done.FindingsPosted)
	}
	g, _, gh2 := prFixture(t)
	votes(g, "architecture", note("On a changed line", "app/invite.py", 1))
	for _, name := range []string{"apifail", "commentfail"} {
		os.WriteFile(filepath.Join(gh2, name), nil, 0o644)
	}
	done = g.result("run", id)
	if done.Status != "MERGED" || done.FindingsPosted.Posted || !strings.Contains(done.FindingsPosted.Reason, "the merge went ahead") {
		t.Fatalf("%+v", done.FindingsPosted)
	}
}

func TestTheSettingOffPostsNothing(t *testing.T) {
	f, _, gh := prFixture(t)
	f.config(`{"merge": {"mode": "auto", "method": "pr", "pr": {"inline_findings": false}}}`)
	votes(f, "architecture", note("On a changed line", "app/invite.py", 1))
	done := f.result("run", id)
	if !strings.Contains(done.FindingsPosted.Reason, "inline_findings is false") || len(ghPosts(gh)) != 0 || f.cell()["pull_request_findings"] != nil {
		t.Fatalf("%+v", done.FindingsPosted)
	}
}

func TestThePullRequestRefersToTheSlicesIssueAndNeverClosesIt(t *testing.T) {
	f, bare, gh := prFixture(t)
	f.Git("config", "url."+bare+".insteadOf", "https://github.com/acme/app.git")
	f.Git("remote", "set-url", "origin", "https://github.com/acme/app.git")
	f.edit(f.cellDir("cell.json"), func(m map[string]any) {
		m["product"] = map[string]any{"slice_id": "SLICE-001", "issue": map[string]any{"repository": "acme/app", "number": 42}}
		m["title"] = "Fixes #3, closes acme/app#4"
	})
	f.result("run", id)
	calls := strings.Join(ghCalls(gh), "\n")
	if !strings.Contains(calls, "Refs #42") || strings.Contains(calls, "Fixes #3") || !strings.Contains(calls, "Fixes #\u200b3") {
		t.Fatal(calls)
	}
	if !strings.Contains(calls, "](https://github.com/acme/app/blob/") {
		t.Error("the record is linked at the commit that added it")
	}
}

func TestAnUnreachableRemoteMergesNothing(t *testing.T) {
	f, _, gh := prFixture(t)
	f.Git("remote", "set-url", "origin", filepath.Join(t.TempDir(), "gone.git"))
	if msg := f.refused("remote-unreachable", "run", id); !strings.Contains(msg, "could not reach the shared repository (origin)") {
		t.Fatal(msg)
	}
	if calls := ghCalls(gh); calls[0] != "" || f.cell()["stage"] != "approved" {
		t.Fatal(calls)
	}
}

func TestTheStationFetchesTheSharedMainAndTestsOnIt(t *testing.T) {
	f, bare, _ := prFixture(t)
	landed := f.anotherEngineerLands(bare, map[string]string{"app/elsewhere.py": "VALUE = 2\n"})
	if f.plan().ComparedWith != "origin/main" {
		t.Fatal("compared with")
	}
	done := f.result("run", id)
	if done.Status != "MERGED" || done.TestedOn != landed || done.Revalidated == nil || done.Revalidated.Onto != landed {
		t.Fatalf("%+v", done)
	}
}

func TestLocalMergeWithASharedMainAheadIsRefusedUntilPulled(t *testing.T) {
	t.Parallel()
	f := fixture(t, "approved")
	bare := f.origin()
	f.anotherEngineerLands(bare, map[string]string{"app/one.py": "VALUE = 1\n"})
	f.anotherEngineerLands(bare, map[string]string{"app/two.py": "VALUE = 2\n"})
	if msg := f.refused("merge-refused", "run", id); !strings.Contains(msg, "The shared main (origin/main) has 2 commits this checkout's main does not have yet.") {
		t.Fatal(msg)
	}
	f.Git("pull", "-q", "--no-rebase", "origin", "main")
	done := f.result("run", id)
	if done.Status != "MERGED" || !strings.Contains(done.Note, "Push main to origin") {
		t.Fatalf("%+v", done)
	}
}

// ---- a slice shipped once, and a slice number taken once (M20) ----

func TestACopyWhoseSliceLandedElsewhereIsRefusedAndAPersonsMergeRechecksIt(t *testing.T) {
	t.Parallel()
	f := fixture(t, "approved")
	landed := f.commitMain(map[string]string{"app/elsewhere.py": "VALUE = 3\n"})
	f.edit(f.cellDir("cell.json"), func(m map[string]any) {
		m["product"] = map[string]any{"slice_id": "SLICE-001", "spec_sha256": strings.Repeat("a", 64), "revision": 1}
	})
	f.stand.landed = &Landed{Ref: "refs/heads/main", Path: "specs/slices/SLICE-001-x.md", Commit: landed}
	msg := f.refused("landed-elsewhere", "run", id)
	if !strings.Contains(msg, "SLICE-001 was already shipped from another Factory (merged as "+landed[:12]+")") || !strings.Contains(msg, "Nothing was pushed or merged.") ||
		strings.Contains(msg, "abandon") {
		t.Fatal(msg)
	}
	if p := f.plan(); p.Allowed {
		t.Fatal("the plan says it too")
	}
	done := f.result("run", id, "--by-person")
	if done.Status != "RECHECK" || f.cell()["stage"] != "built" || f.cell()["landed_first"].(map[string]any)["rechecked"] != landed {
		t.Fatalf("%+v", done)
	}
}

func TestACopyHoldingNothingMoreThanMainIsClosedOutAsAlreadyOnMain(t *testing.T) {
	t.Parallel()
	f := fixture(t, "approved")
	f.Git("merge", "-q", "--no-edit", "feature/LOCAL-001")
	f.commitMain(map[string]string{"app/elsewhere.py": "VALUE = 3\n"})
	main := strings.TrimSpace(f.Git("rev-parse", "HEAD"))
	f.Git("reset", "-q", "--hard", main)
	f.edit(f.cellDir("cell.json"), func(m map[string]any) {
		m["product"] = map[string]any{"slice_id": "SLICE-001", "spec_sha256": strings.Repeat("a", 64)}
	})
	// The other copy's landing holds everything this copy changes; this copy's own commit is not on main.
	f.GitIn(f.work(), "commit", "-q", "--allow-empty", "-m", "an empty commit only this copy has")
	f.edit(f.cellDir("review", "decision.json"), func(m map[string]any) { m["head"] = f.head() })
	f.stand.landed = &Landed{Ref: "refs/heads/main", Path: "specs/slices/SLICE-001-invite-teammate.md", Commit: main}
	done := f.result("run", id, "--by-person")
	if done.Status != "ALREADY_ON_MAIN" || f.cell()["stage"] != "merged" || f.cell()["merged"].(map[string]any)["already_on_main"] != main {
		t.Fatalf("%+v", done)
	}
}

func TestASliceNumberAnotherSliceHoldsOnMainIsRefusedAndRenumberedOnAPersonsWord(t *testing.T) {
	t.Parallel()
	f := fixture(t, "approved")
	f.commitMain(map[string]string{"specs/slices/SLICE-001-another-slice.md": landedSpec("SLICE-001")})
	msg := f.refused("slice-id-taken", "run", id)
	if !strings.Contains(msg, "SLICE-001 is already on main as specs/slices/SLICE-001-another-slice.md, which is another slice than this ticket's "+
		"specs/slices/SLICE-001-invite-teammate.md: two engineers took one slice number.") {
		t.Fatal(msg)
	}
	done := f.result("run", id, "--by-person")
	cell := f.cell()
	newID, _ := cell["slice_id"].(string)
	if done.Status != "RENUMBERED" || newID == "SLICE-001" || !strings.Contains(done.Reason, "it is "+newID+" now") {
		t.Fatalf("%+v", done)
	}
	if cell["spec_path"] != "specs/slices/"+newID+"-invite-teammate.md" || cell["stage"] != "built" {
		t.Fatalf("%v %v", cell["spec_path"], cell["slice_id"])
	}
	if !strings.Contains(f.Read(".factory/worktrees/LOCAL-001/repo/specs/slices/"+newID+"-invite-teammate.md"), newID) {
		t.Fatal("not renamed inside")
	}
}

// ---- voiding for another station ----

func TestVoidApprovalSendsAReviewedTicketBackForAnAcceptedADR(t *testing.T) {
	t.Parallel()
	f := fixture(t, "approved")
	if err := VoidApproval(context.Background(), f.Dir, id, "A person accepted ADR-0001 on the branch after the review.", []string{"ADR-0001"}); err != nil {
		t.Fatal(err)
	}
	void := f.decision()["void"].(map[string]any)
	if f.cell()["stage"] != "built" || void["reason"] != "A person accepted ADR-0001 on the branch after the review." || !reflect.DeepEqual(void["adr_acceptance"], []any{"ADR-0001"}) {
		t.Fatal(void)
	}
	var _ work.Needs = work.Needs{VoidApproval: VoidApproval} // the need it supplies
}

// ---- the change record ----

func TestRecordsSettingsAndPaths(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ records, adr, problem string }{
		{`{"dir": "../outside"}`, `{}`, "is not a folder inside the repository"},
		{`{"dir": ".factory/changes"}`, `{}`, "is not a folder inside the repository"},
		{`{"dir": "/abs"}`, `{}`, "is not a folder inside the repository"},
		{`{"dir": "docs/ch anges"}`, `{}`, "is not a folder inside the repository"},
		{`{"dir": "docs/adr/changes"}`, `{}`, "overlap"},
		{`{"dir": "decisions"}`, `{"dir": "decisions/adr"}`, "overlap"},
		{`{}`, `{"dir": "docs/changes"}`, "overlap"},
		{`{"enabled": false, "dir": "../outside"}`, `{}`, ""},
		{`{"dir": "history/changes/"}`, `{}`, ""},
	} {
		f := fixture(t, "approved")
		f.config(`{"records": ` + c.records + `, "adr": ` + c.adr + `}`)
		if c.problem != "" {
			if msg := f.refused("merge-refused", "run", id); !strings.Contains(msg, c.problem) {
				t.Errorf("%s: %s", c.records, msg)
			}
			continue
		}
		done := f.result("run", id)
		if c.records == `{"dir": "history/changes/"}` && done.ChangeRecord.Path != "history/changes/LOCAL-001.md" {
			t.Error(done.ChangeRecord)
		}
		if strings.Contains(c.records, "false") && (done.ChangeRecord.Written || f.cell()["change_record"] != nil) {
			t.Error("a record was written with records off")
		}
	}
	taken := func(p string) bool { return p == "docs/changes/T-1.md" }
	if p, _ := record.PathFor("docs/changes", "T-1", taken, ""); p != "docs/changes/T-1-2.md" {
		t.Error(p)
	}
	if p, _ := record.PathFor("docs/changes", "T-1", taken, "docs/changes/T-1-5.md"); p != "docs/changes/T-1-5.md" {
		t.Error(p)
	}
}

func TestAnEarlierLifeOfTheTicketKeepsItsRecord(t *testing.T) {
	t.Parallel()
	f := fixture(t, "approved")
	f.commitMain(map[string]string{"docs/changes/LOCAL-001.md": "# An earlier record\n"})
	f.config(`{"merge": {"revalidate_overlap": false}}`)
	done := f.result("run", id)
	if done.ChangeRecord.Path != "docs/changes/LOCAL-001-2.md" || f.Read("docs/changes/LOCAL-001.md") != "# An earlier record\n" {
		t.Fatalf("%+v", done.ChangeRecord)
	}
}

const token = "ghp_A1b2A1b2A1b2A1b2A1b2A1b2A1b2A1b2A1b2"

func TestFreeTextInTheRecordIsRedactedInertAndCannotForgeTheFacts(t *testing.T) {
	t.Parallel()
	f := fixture(t, "approved")
	hostile := "Fixes #3, closes acme/app#4 @octocat <script>alert(1)</script> ![x](https://evil.example/p.png) token=" + token
	forged := record.FactsMark + "\n```json\n{\"version\": 2}\n```\n"
	f.edit(f.cellDir("cell.json"), func(m map[string]any) { m["title"] = hostile })
	os.WriteFile(f.cellDir("intent.md"), []byte("# Intent\n\nWhy: "+hostile+"\n"+forged), 0o644)
	f.result("run", id, "--by-person")
	text := f.Read("docs/changes/LOCAL-001.md")
	for _, gone := range []string{token, "@octocat", "<script>", "](https://evil", "acme/app#4"} {
		if strings.Contains(text, gone) {
			t.Errorf("%q reached the record", gone)
		}
	}
	if !strings.Contains(text, "@\u200boctocat") || !strings.Contains(text, "Fixes") || strings.Count(text, "\n"+record.FactsMark+"\n") != 1 {
		t.Error("the words are not kept readable, or the facts were forged")
	}
	facts := record.ReadFacts(text)
	if facts == nil || facts["ticket_id"] != id {
		t.Fatal("facts unreadable")
	}
	for _, other := range []string{regexp.MustCompile(`"version":\s*2`).ReplaceAllString(text, `"version": 3`), text + "\nA line added after the facts.\n",
		text + text[strings.Index(text, record.FactsMark):], "# Change record: LOCAL-001\n"} {
		if record.ReadFacts(other) != nil {
			t.Error("read facts from a record that has none")
		}
	}
}

func TestASecretTheMaskingCannotRemoveRefusesTheRecord(t *testing.T) {
	t.Parallel()
	stubborn := func(path, line string) []scan.Found {
		if strings.HasPrefix(line, "# Change record") {
			return []scan.Found{{Kind: "jwt"}}
		}
		return nil
	}
	if _, err := record.Mask("# Change record: X\nrest\n", "docs/changes/X.md", stubborn); err == nil || !strings.Contains(err.Error(), "shaped like a secret") {
		t.Fatal(err)
	}
	masked, err := record.Mask("token "+token+"\n", "docs/changes/X.md", record.ScanLine)
	if err != nil || strings.Contains(masked, token) {
		t.Fatal(masked, err)
	}
}

func TestTheSameInputsGiveTheSameText(t *testing.T) {
	t.Parallel()
	f := fixture(t, "approved")
	in := record.Input{Root: f.cellDir(), Ticket: id, Cell: record.Load(f.cellDir("cell.json")), Commits: record.Commits{Approved: f.head(), Base: f.head()}}
	first := record.Render(in)
	f.edit(f.cellDir("cell.json"), func(m map[string]any) { m["updated_at"] = "2030-01-01T00:00:00+00:00" })
	in.Cell = record.Load(f.cellDir("cell.json"))
	if record.Render(in) != first || strings.Contains(first, "2030-01-01") {
		t.Fatal("not deterministic")
	}
}

func TestASmallChangeIsSaidBesideTheTicket(t *testing.T) {
	t.Parallel()
	small := record.Of(map[string]any{"kind": "small"})
	if record.SmallChangeWords(small) != "a small change" {
		t.Fatal("small")
	}
	sentence := "This is not a small change: a small change is Low or Medium risk, and this one is High."
	widened := record.Of(map[string]any{"kind": "small", "widened": map[string]any{"rule": "risk", "reason": sentence}})
	if record.SmallChangeWords(widened) != "a full slice that began as a small change. "+sentence {
		t.Fatal(record.SmallChangeWords(widened))
	}
	person := record.Of(map[string]any{"kind": "small", "widened": map[string]any{"rule": nil, "reason": "It also changes the reminder email."}})
	if w := record.SmallChangeWords(person); strings.Contains(w, "reminder") {
		t.Fatal(w)
	}
	if record.SmallChangeWords(record.Of(map[string]any{})) != "" {
		t.Fatal("not small")
	}
}

func TestThePrinciplesPoliciesAndEffectsTheSpecAnsweredAreInTheRecord(t *testing.T) {
	t.Parallel()
	f := fixture(t, "approved")
	digest := "3f9a1c2b4d5e" + strings.Repeat("6f", 26)
	main := strings.Repeat("c", 40)
	f.edit(f.cellDir("spec.json"), func(m map[string]any) {
		m["principles"] = []any{
			map[string]any{"id": "PP-10", "revision": 1, "statement": "Never surprise an admin.", "answer": "does_not_apply", "reason": "No admin sees this."},
			map[string]any{"id": "PP-02", "revision": 3, "statement": "Every invite can be undone.", "answer": "applies", "upheld_by": []any{"INV-02", "AC-01"}}}
		m["policies"] = []any{map[string]any{"pack": "POL-privacy", "sha256": digest[:12], "answer": "concerns", "concerns": []any{
			map[string]any{"statement_id": "POL-privacy-2", "statement": "Kept 30 days.", "why": "Audit.", "owner": "DPO (@dana)", "resolution": "accepted",
				"by": "dana (checked against the pack's owner)", "on": "2026-11-18", "words": "Reviewed.", "owner_check": "checked against the pack's owner"}}}}
		m["effects"] = []any{map[string]any{"shipped_rule": "SLICE-003/FR-10", "effect": "retired", "note": "Nobody uses it."},
			map[string]any{"shipped_rule": "SLICE-003/FR-02", "effect": "changed", "in_slice": "FR-01"}}
	})
	f.edit(f.cellDir("cell.json"), func(m map[string]any) {
		m["principles"] = map[string]any{"revision": 4, "sha256": strings.Repeat("ab", 32)}
		m["policies"] = map[string]any{"commit": main, "packs": []any{map[string]any{"id": "POL-privacy", "matches_main": true, "digest": digest}}}
	})
	text := record.Render(record.Input{Root: f.cellDir(), Ticket: id, Cell: record.Load(f.cellDir("cell.json"))})
	for _, want := range []string{
		"Answered against the published principles, revision 4 (SHA-256 `" + strings.Repeat("ab", 32) + "`).",
		"- PP-02 (revision 3) \"Every invite can be undone.\": applies, upheld by AC-01, INV-02.",
		"- PP-10 (revision 1) \"Never surprise an admin.\": does not apply: No admin sees this.",
		"Packs read at commit `" + main + "`.",
		"- POL-privacy (digest `" + digest[:12] + "`, SHA-256 `" + digest + "`): concerns.",
		"Owner: DPO (@​dana). Accepted by dana (checked against the pack's owner) on 2026-11-18: \"Reviewed.\"",
		"- SLICE-003/FR-02: changed, by FR-01 in this slice.",
		"- SLICE-003/FR-10: retired. Note: \"Nobody uses it.\"",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the record lacks %q", want)
		}
	}
	if strings.Index(text, "- PP-02") > strings.Index(text, "- PP-10") || strings.Index(text, "## Why") > strings.Index(text, "## Product principles") ||
		strings.Index(text, "## Effects on shipped behaviour") > strings.Index(text, "## Plan") {
		t.Error("out of order")
	}
}

func readme(f *fx) string {
	text, err := gitRun(f.work(), "show", "HEAD:README.md")
	if err != nil {
		f.t.Fatal(err)
	}
	return text
}
