package merge

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mach/internal/store"
	"mach/internal/work"
)

// From 0.38.1's tests/test_never_blocked.py MeetingPointTest (E9): a person's merge of a second copy of a slice that already
// landed meets it on main; the Factory's own merge keeps its stop.

// landedElsewhere is the approved fixture with another copy of its slice landed on main as files.
func landedElsewhere(t *testing.T, files map[string]string) (*fx, string) {
	t.Helper()
	f := fixture(t, "approved")
	landed := f.commitMain(files)
	f.edit(f.cellDir("cell.json"), func(m map[string]any) {
		m["product"] = map[string]any{"slice_id": "SLICE-001", "spec_sha256": strings.Repeat("a", 64), "revision": 1}
	})
	f.stand.landed = &Landed{Ref: "refs/heads/main", Path: "specs/slices/SLICE-001-invite-teammate.md", Commit: landed}
	return f, landed
}

// reapprove stands in for verification and review passing again on the branch as it now is.
func (f *fx) reapprove() {
	f.t.Helper()
	head := f.head()
	f.edit(f.cellDir("review", "decision.json"), func(m map[string]any) {
		m["outcome"], m["head"] = "APPROVED", head
		delete(m, "void")
	})
	f.edit(f.cellDir("cell.json"), func(m map[string]any) { m["stage"], m["review"] = "approved", "APPROVED" })
}

// A copy that still changes something is reviewed against main once, then a person's merge lands it on top, its
// change record saying another copy landed first.
func TestACopyThatStillChangesSomethingIsRecheckedOnceThenLandsOnTop(t *testing.T) {
	t.Parallel()
	f, landed := landedElsewhere(t, map[string]string{"app/elsewhere.py": "VALUE = 3\n"})
	if msg := f.refused("landed-elsewhere", "run", id); !strings.Contains(msg, "Nothing was pushed or merged.") {
		t.Fatal(msg)
	}
	first := f.result("run", id, "--by-person")
	if first.Status != "RECHECK" || f.cell()["stage"] != "built" {
		t.Fatalf("%+v", first)
	}
	if _, err := gitRun(f.work(), "merge-base", "--is-ancestor", landed, "HEAD"); err != nil {
		t.Fatal("main is not merged into the copy")
	}
	f.reapprove()
	done := f.result("run", id, "--by-person")
	if done.Status != "MERGED" || done.ChangeRecord == nil {
		t.Fatalf("%+v", done)
	}
	record := f.Read(".factory/worktrees/" + id + "/repo/" + done.ChangeRecord.Path)
	if !strings.Contains(record, "## Another copy landed first") || !strings.Contains(record, landed[:12]) {
		t.Fatalf("%s", record)
	}
}

// A conflict at the meeting point is recorded as the main conflict of a person's merge (during "meeting"), so the
// routing sheet sends it to the builder to resolve; nothing is merged.
func TestAConflictAtTheMeetingPointIsRecordedForTheBuilder(t *testing.T) {
	t.Parallel()
	f, _ := landedElsewhere(t, map[string]string{"app/invite.py": "something else entirely\n"})
	before := f.mainLog()
	msg := f.refused("main-conflict", "run", id, "--by-person")
	if !strings.Contains(msg, "bringing main into this copy conflicts") {
		t.Fatal(msg)
	}
	cell := f.cell()
	conflict, _ := cell["main_conflict"].(map[string]any)
	if cell["stage"] != "built" || conflict["during"] != "meeting" {
		t.Fatalf("%v %v", cell["stage"], cell["main_conflict"])
	}
	if strings.Join(f.mainLog(), "\n") != strings.Join(before, "\n") {
		t.Fatal("something was merged")
	}
}

// Everything already on main closes this copy's own pull request, with a comment naming the commit, and is never
// called abandoning.
func TestAlreadyOnMainClosesThisCopysOwnPullRequest(t *testing.T) {
	f, _, gh := prFixture(t)
	os.WriteFile(filepath.Join(gh, "block"), nil, 0o644)
	if r := f.result("run", id); r.Status != "PR_OPEN" {
		t.Fatalf("%+v", r)
	}
	os.Remove(filepath.Join(gh, "block"))
	// Another copy landed everything this copy changes on the shared main, as a commit of its own (a squash).
	f.Git("merge", "-q", "--squash", "feature/LOCAL-001")
	f.Git("commit", "-q", "-m", "the other copy of SLICE-001")
	f.Git("push", "-q", "origin", "main")
	main := strings.TrimSpace(f.Git("rev-parse", "HEAD"))
	f.edit(f.cellDir("cell.json"), func(m map[string]any) {
		m["product"] = map[string]any{"slice_id": "SLICE-001", "spec_sha256": strings.Repeat("a", 64)}
	})
	f.stand.landed = &Landed{Ref: "refs/heads/main", Path: "specs/slices/SLICE-001-invite-teammate.md", Commit: main}
	done := f.result("run", id, "--by-person")
	if done.Status != "ALREADY_ON_MAIN" || !strings.Contains(done.Reason, "pull request (https://github.com/acme/app/pull/12) is closed, with a comment naming that commit") ||
		strings.Contains(strings.ToLower(done.Reason+done.Next), "abandon") {
		t.Fatalf("%+v", done)
	}
	if !strings.Contains(strings.Join(ghCalls(gh), "\n"), "pr close https://github.com/acme/app/pull/12") {
		t.Fatal(ghCalls(gh))
	}
}

// A person's merge is refused inside a supervised Factory execution, and while a take-over stands a holderless one is
// refused, as is the displaced worker's own holder; nothing moves.
func TestAMergeByPersonIsRefusedInsideAnExecutionAndWhileATakeOverStands(t *testing.T) {
	t.Parallel()
	f := fixture(t, "approved")
	f.Env["MACH_EXECUTION_ID"] = "x0123456789ab"
	if msg := f.refused("not-a-person", "run", id, "--by-person"); !strings.Contains(msg, "--by-person is a person's word, and this runs inside a supervised Factory execution") {
		t.Fatal(msg)
	}
	delete(f.Env, "MACH_EXECUTION_ID")
	f.Env["MACH_EXECUTION_ID"] = ""
	tk, err := work.At(f.Dir, id, work.Env{Now: f.Now, Getenv: func(string) string { return "" }})
	if err != nil {
		t.Fatal(err)
	}
	displaced, taker := strings.Repeat("b", 32), strings.Repeat("c", 32)
	if err := tk.Displace([]string{displaced}, "merge", "", "", taker); err != nil {
		t.Fatal(err)
	}
	now := store.Stamp(f.Now().Add(-time.Minute))
	f.Record(".factory/worktrees/"+id+"/claim.json", map[string]any{"step": "merge", "stage": "approved", "holder": taker, "at": now, "renewed_at": now})
	if msg := f.refused("taken-over", "run", id, "--by-person"); !strings.Contains(msg, "this call names no holder, so MACH cannot tell it from the worker taken over") {
		t.Fatal(msg)
	}
	f.refused("taken-over", "run", id, "--by-person", "--holder", displaced)
	if f.cell()["stage"] != "approved" {
		t.Fatal("the ticket moved")
	}
}
