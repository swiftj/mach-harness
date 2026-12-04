package cleanup

import (
	"encoding/json/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

var recordKeys = []string{"ticket_id", "slice_id", "title", "risk", "app_type", "mode", "outcome", "abandon_reason", "rounds", "first_pass", "verify_failures",
	"review_rejections", "escalated", "human_approval", "sent_back_by_person", "deviations", "blockers", "verify_findings", "tests_seen_failing_first",
	"tests_passing_on_first_run", "created_at", "closed_at", "archive", "notes", "record_version", "integration", "product", "raised_to_person", "archive_kept"}

func sameKeys(t *testing.T, record answer) {
	t.Helper()
	got := keys(map[string]any(record))
	slices.Sort(got)
	want := slices.Clone(recordKeys)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("the run record's shape: %v", got)
	}
}

func TestThePlanChangesNothing(t *testing.T) {
	t.Parallel()
	s := newScene(t)
	s.mergedAndApproved()
	before := s.Git("status", "--porcelain") + s.branches() + s.Git("worktree", "list")
	p := s.ok("plan", "LOCAL-001", "--keep-archive")
	if s.Git("status", "--porcelain")+s.branches()+s.Git("worktree", "list") != before || s.Exists(".factory/archive") {
		t.Fatal("plan changed something")
	}
	if p.get("allowed") != true || len(p.list("refusals")) != 0 || p.str("outcome") != "merged" || p.get("merged") != true || p.str("default_branch") != "main" ||
		p.str("stage") != "approved" {
		t.Fatalf("%v", p)
	}
	if p.str("would.archive") != ".factory/archive/LOCAL-001.tar.gz" || p.str("would.remove_worktree") != ".factory/worktrees/LOCAL-001/repo" ||
		p.str("would.remove_folder") != ".factory/worktrees/LOCAL-001" || p.str("would.delete_branch") != "git branch -d "+branch {
		t.Fatalf("%v", p.get("would"))
	}
	members := strs(p.get("would.archive_members"))
	if !has(members, "LOCAL-001/cell.json") || slices.ContainsFunc(members, func(m string) bool { return strings.HasPrefix(m, "LOCAL-001/repo") }) {
		t.Fatal(members)
	}
}

func TestThePlanSaysItsRefusalsWithoutFailing(t *testing.T) {
	t.Parallel()
	s := newScene(t)
	s.worked()
	p := s.ok("plan", "LOCAL-001")
	if p.get("allowed") != false || !strings.Contains(p.list("refusals")[0].(string), "is not merged into main") {
		t.Fatal(p)
	}
	p = s.ok("plan", "LOCAL-001", "--abandon", "The feature was cancelled by product.")
	if p.get("allowed") != true || p.str("outcome") != "abandoned" || p.str("would.delete_branch") != "git branch -D "+branch {
		t.Fatal(p)
	}
	if msg := s.refused("no-cell", "plan", "LOCAL-404"); !strings.Contains(msg, "MACH has no work on this machine for LOCAL-404") {
		t.Fatal(msg)
	}
}

func (s *scene) untouched() {
	s.t.Helper()
	if !s.Exists(".factory/worktrees/LOCAL-001/repo/app/invite.py") || !s.Exists(".factory/worktrees/LOCAL-001/cell.json") ||
		!strings.Contains(s.branches(), branch) || s.Exists(".factory/archive/runs.jsonl") {
		s.t.Fatal("something was touched")
	}
}

func TestTheGates(t *testing.T) {
	t.Parallel()
	t.Run("not merged", func(t *testing.T) {
		s := newScene(t)
		s.worked()
		s.cell(map[string]any{"stage": "approved"})
		msg := s.refused("cleanup-refused", "run", "LOCAL-001")
		if !strings.Contains(msg, "The branch "+branch+" is not merged into main") || !strings.Contains(msg, "does not merge") {
			t.Fatal(msg)
		}
		s.untouched()
		if s.Exists(".factory/archive") {
			t.Fatal("a refused run archives nothing")
		}
		events := s.Read(".factory/worktrees/LOCAL-001/lifecycle.jsonl")
		if !strings.Contains(events, `"reason_code":"cleanup-refused"`) {
			t.Fatal("the refusal is recorded in the lifecycle log:", events)
		}
	})
	t.Run("merged but not approved", func(t *testing.T) {
		s := newScene(t)
		s.worked()
		s.merge()
		s.cell(map[string]any{"stage": "verified"})
		msg := s.refused("cleanup-refused", "run", "LOCAL-001")
		if !strings.Contains(msg, "review has not approved this ticket (the ticket's stage is 'verified')") || !strings.Contains(msg, "--abandon is not the fix") {
			t.Fatal(msg)
		}
		s.untouched()
		s.cell(map[string]any{"stage": "merged"})
		if s.ok("run", "LOCAL-001").str("status") != "CLEANED" {
			t.Fatal("not cleaned")
		}
	})
	t.Run("uncommitted changes, and every refusal listed", func(t *testing.T) {
		s := newScene(t)
		s.mergedAndApproved()
		s.inWork("notes.txt", "half an idea\n")
		if msg := s.refused("cleanup-refused", "run", "LOCAL-001"); !strings.Contains(msg, "uncommitted changes (notes.txt)") {
			t.Fatal(msg)
		}
		s.untouched()
		s2 := newScene(t)
		s2.worked()
		s2.inWork("notes.txt", "x\n")
		msg := s2.refused("cleanup-refused", "run", "LOCAL-001")
		if !strings.Contains(msg, "- The branch") || !strings.Contains(msg, "- The ticket's checkout has uncommitted changes") {
			t.Fatal(msg)
		}
	})
	t.Run("a failed archive deletes nothing", func(t *testing.T) {
		s := newScene(t)
		s.mergedAndApproved()
		s.Write(".factory/archive", "a file where the archive folder should be")
		if msg := s.refused("archive-failed", "run", "LOCAL-001", "--keep-archive"); !strings.Contains(msg, "Archiving failed, so nothing was deleted") {
			t.Fatal(msg)
		}
		if !s.Exists(".factory/worktrees/LOCAL-001/repo/app/invite.py") || !strings.Contains(s.branches(), branch) {
			t.Fatal("something was deleted")
		}
		left, _ := os.ReadDir(s.Path(".factory/tmp"))
		if len(left) != 0 {
			t.Fatal("a partial archive was left behind", left)
		}
	})
}

func TestObserveIsDueAndReviewerNotesAreRecorded(t *testing.T) {
	t.Parallel()
	s := newScene(t)
	s.mergedAndApproved()
	s.Write(".factory/worktrees/LOCAL-001/review/round-1/votes/product.json", `{"reviewer": "product", "vote": "APPROVE", "summary": "ok", "findings": [
		{"severity": "note", "title": "Refusal box touches the button", "detail": "No gap.", "file": "index.html", "line": 3, "rule": null}]}`)
	var lines string
	for n := 1; n <= 4; n++ {
		lines += `{"ticket_id": "T-` + string(rune('0'+n)) + `"}` + "\n"
	}
	s.Write(".factory/archive/runs.jsonl", lines)
	done := s.ok("run", "LOCAL-001", "--keep-archive")
	if done.get("observe_due") != true || done.get("finished_since_last_observe_pass") != 5.0 || !strings.Contains(done.str("next"), "run the observe skill with --auto") {
		t.Fatal(done)
	}
	notes, _ := json.Marshal(done.get("record.notes"), json.Deterministic(true))
	if string(notes) != `[{"file":"index.html","reviewer":"product","round":1,"title":"Refusal box touches the button"}]` {
		t.Fatal(string(notes))
	}
}

func TestASuccessfulRunAfterTheMerge(t *testing.T) {
	t.Parallel()
	s := newScene(t)
	s.worked()
	files := map[string]string{
		"build-report.json": `{"review_loop": 1, "deviations": [{"task": "T02", "type": "test-amended", "detail": "The expected word was wrong.", "loop": 0}],
			"tests_passing_on_first_run": ["T03"], "tests_seen_failing_first": 2, "tests": {"slowest": {"seconds": 4.5, "files": [{"file": "tests/test_a.py", "seconds": 3.0}]}}}`,
		"evidence/previous-1/summary.json": `{"status": "FAIL_WITH_EVIDENCE", "failures": ["R4 (matrix rule): accepted, expected refusal."]}`,
		"evidence/previous-1/run.log":      "old run\n",
		"evidence/summary.json":            `{"status": "PASS", "failures": []}`,
		"review/round-1/votes/security.json": `{"reviewer": "security", "vote": "REJECT", "findings": [{"severity": "blocker", "title": "Email is not validated",
			"file": "app/invite.py", "rule": "SEC-2"}, {"severity": "note", "title": "Naming", "file": null}]}`,
		"review/round-1/decision.json": `{"outcome": "REJECTED", "human_approval": null, "round": 1}`,
		"review/round-2/decision.json": `{"outcome": "APPROVED", "human_approval": {"by": "sam"}, "round": 2, "head": "abc"}`,
		"review/decision.json":         `{"outcome": "APPROVED", "human_approval": {"by": "sam"}, "round": 2}`,
	}
	for name, text := range files {
		s.Write(".factory/worktrees/LOCAL-001/"+name, text)
	}
	s.merge()
	s.cell(map[string]any{"stage": "approved"})
	mainHead := s.Git("rev-parse", "main")
	done := s.ok("run", "LOCAL-001", "--keep-archive")
	if done.str("status") != "CLEANED" || done.str("outcome") != "merged" || done.str("archive") != ".factory/archive/LOCAL-001.tar.gz" || done.get("branch_deleted") != true {
		t.Fatal(done)
	}
	if !slices.Equal(strs(done.get("removed")), []string{".factory/worktrees/LOCAL-001/repo", ".factory/worktrees/LOCAL-001"}) || !strings.Contains(done.str("next"), "closed") {
		t.Fatal(done.get("removed"))
	}
	names := s.members("LOCAL-001.tar.gz")
	for _, m := range []string{"cell.json", "intent.md", "build-report.json", "review/round-1/votes/security.json", "review/round-2/decision.json",
		"evidence/summary.json", "evidence/previous-1/run.log"} {
		if !has(names, "LOCAL-001/"+m) {
			t.Error("not archived:", m)
		}
	}
	if slices.ContainsFunc(names, func(n string) bool { return strings.HasPrefix(n, "LOCAL-001/repo") }) {
		t.Error("the checkout is archived")
	}
	if s.Exists(".factory/worktrees/LOCAL-001") || strings.Contains(s.branches(), branch) || s.Git("rev-parse", "main") != mainHead ||
		s.Git("status", "--porcelain") != "" || !s.Exists("app/invite.py") {
		t.Fatal("the project after cleanup")
	}
	records := s.records()
	if len(records) != 1 {
		t.Fatal(records)
	}
	r := records[0]
	sameKeysPlus(t, r, "slow_tests")
	if r.get("record_version") != 2.0 || r.get("product") != nil || r.str("integration.branch") != branch || r.str("integration.into") != "main" ||
		r.str("integration.method") != "manual" || r.str("integration.approved_commit") != "abc" {
		t.Fatal(r.get("integration"))
	}
	if landed := r.str("integration.landed_commit"); len(landed) != 40 || !s.Project.T.(*testing.T).Failed() && s.Git("merge-base", "--is-ancestor", landed, "main") != "" {
		t.Fatal(landed)
	}
	for k, v := range map[string]any{"ticket_id": "LOCAL-001", "slice_id": "SLICE-001", "title": "Invite a teammate by email", "risk": "Medium", "app_type": "library",
		"mode": "interactive", "outcome": "merged", "abandon_reason": nil, "archive": ".factory/archive/LOCAL-001.tar.gz", "rounds": 2.0, "first_pass": false,
		"verify_failures": 1.0, "review_rejections": 1.0, "escalated": false, "human_approval": true, "tests_seen_failing_first": 2.0, "tests_passing_on_first_run": 1.0} {
		if r.get(k) != v {
			t.Errorf("%s: %v", k, r.get(k))
		}
	}
	for path, want := range map[string]string{
		"deviations":      `[{"detail":"The expected word was wrong.","task":"T02","type":"test-amended"}]`,
		"blockers":        `[{"file":"app/invite.py","reviewer":"security","round":1,"rule":"SEC-2","title":"Email is not validated"}]`,
		"verify_findings": `["R4 (matrix rule): accepted, expected refusal."]`,
		"slow_tests":      `{"files":[{"file":"tests/test_a.py","seconds":3},"seconds":4.5}`,
	} {
		got, _ := json.Marshal(r.get(path), json.Deterministic(true))
		if path == "slow_tests" {
			want = `{"files":[{"file":"tests/test_a.py","seconds":3}],"seconds":4.5}`
		}
		if string(got) != want {
			t.Errorf("%s: %s", path, got)
		}
	}
	s.refused("no-cell", "run", "LOCAL-001")
}

func sameKeysPlus(t *testing.T, record answer, extra ...string) {
	t.Helper()
	trimmed := answer{}
	for k, v := range record {
		if !has(extra, k) {
			trimmed[k] = v
		}
	}
	sameKeys(t, trimmed)
}

func TestEscalationIsRecordedAndMissingRecordsCountAsZero(t *testing.T) {
	t.Parallel()
	s := newScene(t)
	s.mergedAndApproved()
	s.Write(".factory/worktrees/LOCAL-001/review/round-1/decision.json", `{"outcome": "ESCALATE", "human_approval": null, "round": 1}`)
	s.Write(".factory/worktrees/LOCAL-001/evidence/summary.json", "not json")
	r := answer(s.ok("run", "LOCAL-001").get("record").(map[string]any))
	for k, v := range map[string]any{"rounds": 0.0, "first_pass": false, "verify_failures": 0.0, "review_rejections": 1.0, "escalated": true, "human_approval": false,
		"tests_seen_failing_first": 0.0, "tests_passing_on_first_run": 0.0} {
		if r.get(k) != v {
			t.Errorf("%s: %v", k, r.get(k))
		}
	}
	if len(r.list("deviations"))+len(r.list("blockers"))+len(r.list("verify_findings")) != 0 {
		t.Error(r)
	}
	sameKeys(t, r)
}

func TestAnExistingArchiveIsNeverOverwrittenAndTheRecordIsAppended(t *testing.T) {
	t.Parallel()
	s := newScene(t)
	s.mergedAndApproved()
	s.Write(".factory/archive/LOCAL-001.tar.gz", "an earlier archive")
	s.Write(".factory/archive/LOCAL-001-2.tar.gz", "another")
	s.Write(".factory/archive/runs.jsonl", `{"ticket_id": "OLD-1"}`+"\n")
	done := s.ok("run", "LOCAL-001", "--keep-archive")
	if done.str("archive") != ".factory/archive/LOCAL-001-3.tar.gz" || s.Read(".factory/archive/LOCAL-001.tar.gz") != "an earlier archive" ||
		!has(s.members("LOCAL-001-3.tar.gz"), "LOCAL-001/cell.json") {
		t.Fatal(done)
	}
	rs := s.records()
	if len(rs) != 2 || rs[0].str("ticket_id") != "OLD-1" || rs[1].str("archive") != ".factory/archive/LOCAL-001-3.tar.gz" {
		t.Fatal(rs)
	}
}

func TestATicketWithoutACheckout(t *testing.T) {
	t.Parallel()
	s := newScene(t)
	root := s.handmade("LOCAL-009", map[string]any{"stage": "built"})
	s.Write(".factory/worktrees/LOCAL-009/build-report.json", `{"review_loop": 0, "tests_seen_failing_first": 3, "tests_passing_on_first_run": []}`)
	s.Write(".factory/worktrees/LOCAL-009/lifecycle.jsonl", "")
	if msg := s.refused("cleanup-refused", "run", "LOCAL-009"); !strings.Contains(msg, "Review has not approved this ticket") {
		t.Fatal(msg)
	}
	s.Record(".factory/worktrees/LOCAL-009/cell.json", map[string]any{"ticket_id": "LOCAL-009", "title": "Handmade", "mode": "headless", "stage": "approved",
		"isolation": "none", "branch": nil, "slice_id": nil, "risk": "Low", "app_type": "cli", "created_at": "2026-01-01T00:00:00+00:00"})
	before := s.Git("status", "--porcelain") + s.branches()
	p := s.ok("plan", "LOCAL-009")
	if p.get("allowed") != true || p.get("merged") != nil || p.get("would.remove_worktree") != nil || p.get("would.delete_branch") != nil {
		t.Fatal(p)
	}
	done := s.ok("run", "LOCAL-009", "--keep-archive")
	if !slices.Equal(strs(done.get("removed")), []string{".factory/worktrees/LOCAL-009"}) || done.get("branch_deleted") != false || s.Exists(".factory/worktrees/LOCAL-009") {
		t.Fatal(done)
	}
	if s.Git("status", "--porcelain")+s.branches() != before {
		t.Fatal("the project changed")
	}
	_ = root
	m := s.members("LOCAL-009.tar.gz")
	slices.Sort(m)
	if !slices.Equal(m, []string{"LOCAL-009/build-report.json", "LOCAL-009/cell.json", "LOCAL-009/intent.md", "LOCAL-009/lifecycle.jsonl"}) {
		t.Fatal(m)
	}
	var history []string
	for _, line := range strings.Split(strings.TrimSpace(s.member("LOCAL-009.tar.gz", "LOCAL-009/lifecycle.jsonl")), "\n") {
		var e answer
		_ = json.Unmarshal([]byte(line), &e)
		history = append(history, e.str("type")+":"+e.str("data.outcome"))
	}
	if !slices.Equal(history, []string{"gate.evaluated:refuse", "gate.evaluated:pass", "station.entered:", "cleanup.completed:merged", "station.exited:merged"}) {
		t.Fatal(history)
	}
	r := s.records()[0]
	sameKeys(t, r)
	if r.get("rounds") != 1.0 || r.get("first_pass") != true || r.get("slice_id") != nil || r.str("risk") != "Low" || r.str("mode") != "headless" ||
		r.get("tests_seen_failing_first") != 3.0 {
		t.Fatal(r)
	}
}

func TestACheckoutAlreadyGone(t *testing.T) {
	t.Parallel()
	s := newScene(t)
	s.mergedAndApproved()
	if err := os.RemoveAll(s.work); err != nil {
		t.Fatal(err)
	}
	done := s.ok("run", "LOCAL-001")
	if !slices.Equal(strs(done.get("removed")), []string{".factory/worktrees/LOCAL-001"}) || done.get("branch_deleted") != true ||
		strings.Contains(s.Git("worktree", "list"), "LOCAL-001") {
		t.Fatal(done)
	}
}

func TestTheDefaultBranchComesFromOriginHead(t *testing.T) {
	t.Parallel()
	s := newScene(t)
	s.mergedAndApproved()
	s.Git("checkout", "-q", "-b", "scratch", "main~1")
	if s.ok("plan", "LOCAL-001").get("merged") != false {
		t.Fatal("without origin/HEAD the checked-out branch is the default")
	}
	s.Git("update-ref", "refs/remotes/origin/main", "main")
	s.Git("symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	p := s.ok("plan", "LOCAL-001")
	if p.str("default_branch") != "main" || p.get("merged") != true || p.get("allowed") != true {
		t.Fatal(p)
	}
	done := s.ok("run", "LOCAL-001")
	if done.get("branch_deleted") != false || !strings.Contains(done.str("branch_note"), "git kept the branch "+branch) || !strings.Contains(s.branches(), branch) {
		t.Fatal("git branch -d refuses because the checked-out branch lacks the merge; -D is never used", done)
	}
}

const why = "Product cancelled the feature on 2026-11-01."

func TestAbandonNeedsAReason(t *testing.T) {
	t.Parallel()
	s := newScene(t)
	s.worked()
	for _, reason := range []string{"  no   ", ""} {
		if msg := s.refused("cleanup-refused", "run", "LOCAL-001", "--abandon", reason); !strings.Contains(msg, "at least 10 characters") {
			t.Fatal(msg)
		}
	}
	if !s.Exists(".factory/worktrees/LOCAL-001/repo") || !strings.Contains(s.branches(), branch) {
		t.Fatal("touched")
	}
}

func TestAbandonWithKeepArchiveSavesTheWorkAndItComesBack(t *testing.T) {
	t.Parallel()
	s := newScene(t)
	s.worked()
	s.inWork("app/invite.py", "def invite(email):\n    return 'half done'\n")
	s.inWork("scratch/idea.txt", "untracked idea\n")
	tip := s.Git("rev-parse", branch)
	p := s.ok("plan", "LOCAL-001", "--abandon", why, "--keep-archive")
	if p.get("would.bundle_branch") != true || p.get("unmerged_commits") != 1.0 {
		t.Fatal(p)
	}
	done := s.ok("run", "LOCAL-001", "--abandon", why, "--keep-archive")
	if done.str("outcome") != "abandoned" || done.get("branch_deleted") != true || done.str("bundle") != "LOCAL-001/branch.bundle" ||
		!strings.Contains(done.str("restore"), "git fetch LOCAL-001/branch.bundle "+branch+":"+branch) {
		t.Fatal(done)
	}
	if !strings.Contains(s.member("LOCAL-001.tar.gz", "LOCAL-001/uncommitted.patch"), "+    return 'half done'") ||
		s.member("LOCAL-001.tar.gz", "LOCAL-001/untracked/scratch/idea.txt") != "untracked idea\n" {
		t.Fatal("the uncommitted work is not in the archive")
	}
	if s.Exists(".factory/worktrees/LOCAL-001") || strings.Contains(s.branches(), branch) || s.Exists("app/invite.py") {
		t.Fatal("after abandoning")
	}
	r := s.records()[0]
	sameKeys(t, r)
	if r.str("outcome") != "abandoned" || r.str("abandon_reason") != why || r.get("first_pass") != false || r.get("integration") != nil {
		t.Fatal(r)
	}
	// The bundle brings the branch back in a fresh clone.
	bundle := filepath.Join(t.TempDir(), "branch.bundle")
	if err := os.WriteFile(bundle, []byte(s.member("LOCAL-001.tar.gz", "LOCAL-001/branch.bundle")), 0o644); err != nil {
		t.Fatal(err)
	}
	clone := filepath.Join(t.TempDir(), "clone")
	s.Git("clone", "-q", "--no-local", s.Dir, clone)
	s.GitIn(clone, "fetch", "-q", bundle, branch+":"+branch)
	if s.GitIn(clone, "rev-parse", branch) != tip || !strings.Contains(s.GitIn(clone, "show", branch+":app/invite.py"), "return 'sent'") {
		t.Fatal("not restored")
	}
}

func TestABlockedTicketIsAbandonedAsEscalated(t *testing.T) {
	t.Parallel()
	s := newScene(t)
	s.worked()
	s.cell(map[string]any{"stage": "blocked"})
	s.refused("cleanup-refused", "run", "LOCAL-001")
	if s.ok("run", "LOCAL-001", "--abandon", why).get("record.escalated") != true {
		t.Fatal("not escalated")
	}
}

func TestAbandoningAMergedBranchNeedsNoBundle(t *testing.T) {
	t.Parallel()
	s := newScene(t)
	s.worked()
	s.merge()
	done := s.ok("run", "LOCAL-001", "--abandon", why, "--keep-archive")
	if done.get("bundle") != nil || done.get("restore") != nil || has(s.members("LOCAL-001.tar.gz"), "LOCAL-001/branch.bundle") {
		t.Fatal(done)
	}
}

func TestASquashMergeIsCleanedWithMergedAs(t *testing.T) {
	t.Parallel()
	s := newScene(t)
	s.worked()
	base := s.Git("rev-parse", "main")
	tip := s.Git("rev-parse", branch)
	s.Git("merge", "--squash", "-q", branch)
	s.Git("commit", "-q", "-m", "Invite a teammate (squashed)")
	landed := s.Git("rev-parse", "main")
	s.cell(map[string]any{"stage": "approved"})
	msg := s.refused("cleanup-refused", "run", "LOCAL-001")
	if !strings.Contains(msg, "is not merged into main") || !strings.Contains(msg, "--merged-as <the commit it landed as>") {
		t.Fatal(msg)
	}
	p := s.ok("plan", "LOCAL-001", "--merged-as", "main")
	if p.get("allowed") != true || p.get("merged") != false || p.str("merged_as") != landed || p.str("would.delete_branch") != "git branch -D "+branch ||
		!strings.Contains(p.str("next"), "--merged-as "+landed) {
		t.Fatal(p)
	}
	// The claims are checked.
	s.Git("branch", "side", base)
	for value, said := range map[string]string{"0123456789abcdef0123456789abcdef01234567": "is not a commit in this repository", "--all": "is not a commit in this repository",
		tip: "is not on the default branch", base: "is not newer than the point where"} {
		if msg := s.refused("cleanup-refused", "run", "LOCAL-001", "--merged-as="+value); !strings.Contains(msg, said) {
			t.Errorf("%s: %s", value, msg)
		}
	}
	if msg := s.refused("cleanup-refused", "run", "LOCAL-001", "--merged-as", landed, "--abandon", "Changed our minds about it."); !strings.Contains(msg, "contradict each other") {
		t.Error(msg)
	}
	done := s.ok("run", "LOCAL-001", "--merged-as", landed[:10], "--keep-archive")
	if done.str("merged_as") != landed || done.get("branch_deleted") != true || strings.Contains(s.branches(), branch) {
		t.Fatal(done)
	}
	r := s.records()[0]
	sameKeys(t, r)
	if r.str("integration.method") != "squash-or-rebase" || r.str("integration.landed_commit") != landed || r.str("integration.into") != "main" {
		t.Fatal(r.get("integration"))
	}
	var archived answer
	_ = json.Unmarshal([]byte(s.member("LOCAL-001.tar.gz", "LOCAL-001/cell.json")), &archived)
	if archived.str("merged_as") != landed {
		t.Fatal("the archived cell.json says what it merged as")
	}
}

func TestMergedAsIsRefusedWhenNotApprovedOrWithoutABranch(t *testing.T) {
	t.Parallel()
	s := newScene(t)
	s.worked()
	s.Git("merge", "--squash", "-q", branch)
	s.Git("commit", "-q", "-m", "squashed")
	s.cell(map[string]any{"stage": "verified"})
	if msg := s.refused("cleanup-refused", "run", "LOCAL-001", "--merged-as", "main"); !strings.Contains(msg, "review has not approved this ticket") {
		t.Fatal(msg)
	}
	if msg := s.refused("cleanup-refused", "run", "LOCAL-001"); strings.Contains(msg, "--merged-as <") {
		t.Fatal("the hint is only for an approved ticket")
	}
	s.handmade("LOCAL-009", nil)
	if msg := s.refused("cleanup-refused", "run", "LOCAL-009", "--merged-as", "main"); !strings.Contains(msg, "applies only to a ticket with its own branch") {
		t.Fatal(msg)
	}
}

func TestTestRunLeftoversAreNotWork(t *testing.T) {
	t.Parallel()
	leftovers := map[string]string{"src/__pycache__/x.pyc": "x", "mod.pyc": "x", ".pytest_cache/v/cache/lastfailed": "{}", ".pytest_cache/README.md": "x",
		".coverage": "x", "node_modules/pkg/index.js": "x"}
	s := newScene(t)
	s.mergedAndApproved()
	for name, text := range leftovers {
		s.inWork(name, text)
	}
	if p := s.ok("plan", "LOCAL-001"); p.get("allowed") != true || len(p.list("uncommitted")) != 0 {
		t.Fatal(p)
	}
	s.ok("run", "LOCAL-001")
	s2 := newScene(t)
	s2.worked()
	for name, text := range leftovers {
		s2.inWork(name, text)
	}
	s2.inWork("scratch/idea.txt", "keep me\n")
	if u := strs(s2.ok("plan", "LOCAL-001", "--abandon", "Product cancelled the feature.").get("uncommitted")); !slices.Equal(u, []string{"scratch/idea.txt"}) {
		t.Fatal(u)
	}
	s2.ok("run", "LOCAL-001", "--abandon", "Product cancelled the feature.", "--keep-archive")
	var untracked []string
	for _, m := range s2.members("LOCAL-001.tar.gz") {
		if strings.HasPrefix(m, "LOCAL-001/untracked/") {
			untracked = append(untracked, m)
		}
	}
	if !slices.Equal(untracked, []string{"LOCAL-001/untracked/scratch/idea.txt"}) {
		t.Fatal(untracked)
	}
}

func TestPathLocks(t *testing.T) {
	t.Parallel()
	t.Run("bad ticket IDs", func(t *testing.T) {
		s := newScene(t)
		s.handmade("LOCAL-009", nil)
		for _, id := range []string{"../LOCAL-009", "LOCAL-009/../LOCAL-009", ".", "..", "LOCAL-009/", "/tmp/x"} {
			s.Mach("cleanup", "run", id).Refused("bad-ticket-id")
		}
		if checkID("-rf") == nil {
			t.Fatal("-rf is not a ticket")
		}
		if !s.Exists(".factory/worktrees/LOCAL-009/cell.json") {
			t.Fatal("removed")
		}
	})
	t.Run("a linked ticket folder", func(t *testing.T) {
		s := newScene(t)
		outside := filepath.Join(t.TempDir(), "precious")
		_ = os.MkdirAll(outside, 0o755)
		_ = os.WriteFile(filepath.Join(outside, "cell.json"), []byte(`{"ticket_id": "LOCAL-777", "stage": "approved", "isolation": "none"}`), 0o644)
		_ = os.WriteFile(filepath.Join(outside, "thesis.txt"), []byte("irreplaceable\n"), 0o644)
		if err := os.Symlink(outside, s.Path(".factory/worktrees/LOCAL-777")); err != nil {
			t.Skip(err)
		}
		for _, args := range [][]string{{"plan", "LOCAL-777"}, {"run", "LOCAL-777"}, {"run", "LOCAL-777", "--abandon", "Trying to get around the gate."}} {
			if msg := s.refused("cell-folder-symlink", args...); !strings.Contains(msg, "is a symbolic link") {
				t.Fatal(msg)
			}
		}
		if data, _ := os.ReadFile(filepath.Join(outside, "thesis.txt")); string(data) != "irreplaceable\n" || s.Exists(".factory/archive") {
			t.Fatal("touched")
		}
		var orphans answer
		s.Mach("cleanup", "orphans").OK().Into(&orphans)
		found := false
		for _, o := range orphans.list("orphans") {
			found = found || strings.Contains(strings.Join(strs(o.(map[string]any)["reasons"]), " "), "symbolic link")
		}
		if !found {
			t.Fatal(orphans)
		}
	})
	t.Run("a linked checkout, and a linked folder of tickets", func(t *testing.T) {
		s := newScene(t)
		s.mergedAndApproved()
		other := s.handmade("LOCAL-010", map[string]any{"isolation": "worktree", "branch": "feature/LOCAL-010"})
		_ = os.Symlink(s.work, filepath.Join(other, "repo"))
		if msg := s.refused("cell-worktree-symlink", "run", "LOCAL-010", "--abandon", "Trying to remove another ticket."); !strings.Contains(msg, "repo is a symbolic link") {
			t.Fatal(msg)
		}
		if !s.Exists(".factory/worktrees/LOCAL-001/repo/app/invite.py") {
			t.Fatal("removed another ticket's work")
		}
		moved := filepath.Join(t.TempDir(), "elsewhere")
		_ = os.MkdirAll(filepath.Join(moved, "worktrees", "LOCAL-020"), 0o755)
		_ = os.WriteFile(filepath.Join(moved, "worktrees", "LOCAL-020", "cell.json"), []byte(`{"ticket_id": "LOCAL-020", "stage": "approved", "isolation": "none"}`), 0o644)
		_ = os.Rename(s.Path(".factory/worktrees"), s.Path(".factory/worktrees.real"))
		_ = os.Symlink(filepath.Join(moved, "worktrees"), s.Path(".factory/worktrees"))
		if msg := s.refused("cell-folder-outside", "run", "LOCAL-020"); !strings.Contains(msg, "does not resolve to a folder inside") {
			t.Fatal(msg)
		}
		if _, err := os.Stat(filepath.Join(moved, "worktrees", "LOCAL-020", "cell.json")); err != nil {
			t.Fatal("removed")
		}
	})
	t.Run("only the ticket's own branch", func(t *testing.T) {
		s := newScene(t)
		s.worked()
		s.cell(map[string]any{"branch": "main"})
		if msg := s.refused("cleanup-refused", "run", "LOCAL-001", "--abandon", "Trying to delete the main branch."); !strings.Contains(msg, "names the branch 'main', not 'feature/LOCAL-001'") {
			t.Fatal(msg)
		}
		if !strings.Contains(s.branches(), "main") || !s.Exists(".factory/worktrees/LOCAL-001/repo") {
			t.Fatal("touched")
		}
	})
	t.Run("a folder with no cell.json", func(t *testing.T) {
		s := newScene(t)
		s.Write(".factory/worktrees/STRAY-1/notes.md", "someone's notes\n")
		if msg := s.refused("cell-json-unreadable", "run", "STRAY-1", "--abandon", "It looks like a leftover."); !strings.Contains(msg, "no readable cell.json") {
			t.Fatal(msg)
		}
		if !s.Exists(".factory/worktrees/STRAY-1/notes.md") {
			t.Fatal("removed")
		}
	})
}

func TestOrphansListAndPruneOnlyDropsGitsRecords(t *testing.T) {
	t.Parallel()
	s := newScene(t)
	s.worked()
	s.Write(".factory/worktrees/STRAY-1/notes.md", "x\n")
	byID := func() map[string]answer {
		var a answer
		s.Mach("cleanup", "orphans").OK().Into(&a)
		out := map[string]answer{}
		for _, o := range a.list("orphans") {
			out[o.(map[string]any)["ticket_id"].(string)] = o.(map[string]any)
		}
		return out
	}
	found := byID()
	if len(found) != 1 || !strings.Contains(strs(found["STRAY-1"].get("reasons"))[0], "No readable cell.json") {
		t.Fatal(found)
	}
	s.merge()
	early := byID()["LOCAL-001"]
	if !strings.Contains(strs(early.get("reasons"))[0], "merged before approval") || early.get("suggest") != nil {
		t.Fatal(early)
	}
	s.cell(map[string]any{"stage": "approved"})
	ready := byID()["LOCAL-001"]
	if strs(ready.get("reasons"))[0] != "The branch "+branch+" is merged into main." || ready.str("suggest") != "mach cleanup plan LOCAL-001" {
		t.Fatal(ready)
	}
	_ = os.RemoveAll(s.work)
	before := s.Git("worktree", "list") + s.branches()
	var all answer
	s.Mach("cleanup", "orphans").OK().Into(&all)
	if !strings.Contains(strs(byID()["LOCAL-001"].get("reasons"))[0], "repo/ is missing") || len(all.list("prunable_worktrees")) != 1 ||
		s.Git("worktree", "list")+s.branches() != before {
		t.Fatal(all)
	}
	var pruned answer
	s.Mach("cleanup", "orphans", "--prune").OK().Into(&pruned)
	if pruned.get("pruned") != true || len(pruned.list("prunable_worktrees_left")) != 0 && pruned.get("prunable_worktrees_left") != nil ||
		strings.Contains(s.Git("worktree", "list"), "LOCAL-001") || !s.Exists(".factory/worktrees/LOCAL-001/cell.json") || !strings.Contains(s.branches(), branch) {
		t.Fatal(pruned)
	}
}

func TestStatusListsEveryTicket(t *testing.T) {
	t.Parallel()
	s := newScene(t)
	if err := os.RemoveAll(s.root); err != nil {
		t.Fatal(err)
	}
	var empty answer
	s.Mach("cleanup", "status").OK().Into(&empty)
	if empty.str("default_branch") != "main" || len(empty.list("cells")) != 0 {
		t.Fatal(empty)
	}
	s = newScene(t)
	s.worked()
	s.handmade("LOCAL-009", nil)
	s.Write(".factory/worktrees/STRAY-1/notes.md", "x\n")
	get := func() map[string]answer {
		var a answer
		s.Mach("cleanup", "status").OK().Into(&a)
		out := map[string]answer{}
		for _, c := range a.list("cells") {
			out[c.(map[string]any)["ticket_id"].(string)] = c.(map[string]any)
		}
		return out
	}
	cells := get()
	if len(cells) != 3 || cells["LOCAL-001"].str("stage") != "planned" || cells["LOCAL-001"].get("merged") != false || cells["LOCAL-001"].str("isolation") != "worktree" ||
		cells["LOCAL-009"].str("stage") != "approved" || cells["LOCAL-009"].get("merged") != nil || cells["STRAY-1"].str("problem") != "no readable cell.json" {
		t.Fatal(cells)
	}
	s.merge()
	if get()["LOCAL-001"].get("merged") != true {
		t.Fatal("merged")
	}
}

func TestRepeatedRoundsAreListedWithTheirRoundInOrder(t *testing.T) {
	t.Parallel()
	review := t.TempDir()
	for _, name := range []string{"round-2.1", "round-1", "round-2", "round-10", "round-2.x", "previous-3"} {
		_ = os.Mkdir(filepath.Join(review, name), 0o755)
	}
	var got []string
	for _, r := range numbered(review, "round-") {
		got = append(got, filepath.Base(r.Path)+":"+string(rune('0'+r.N%10)))
	}
	if !slices.Equal(got, []string{"round-1:1", "round-2:2", "round-2.1:2", "round-10:0"}) {
		t.Fatal(got)
	}
}
