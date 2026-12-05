package joined_test

import (
	"encoding/json/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"mach/internal/testkit"
	"mach/internal/work"
)

// setCell changes fields of cell.json as 0.38.1's tests did (tests/test_review.py edit_json): there is no command that
// makes a groomed ticket High risk after the fact.
func (b *belt) setCell(changes map[string]any) {
	b.t.Helper()
	m := b.json("cell.json")
	for k, v := range changes {
		m[k] = v
	}
	b.Record(".factory/worktrees/LOCAL-001/cell.json", m)
}

// merged lands the approved ticket by a person's merge and checks it is on main.
func (b *belt) merged() map[string]any {
	b.t.Helper()
	done := b.ok("merge", "run", ticketID, "--by-person")
	if done["status"] != "MERGED" || b.cellRecord().Stage != work.Merged {
		b.t.Fatalf("merge run: %v (stage %s)", done, b.cellRecord().Stage)
	}
	m := b.json("cell.json")["merged"].(map[string]any)
	if m["commit"] != strings.TrimSpace(b.Git("rev-parse", "main")) {
		b.t.Fatalf("merged %v is not main", m)
	}
	b.Git("merge-base", "--is-ancestor", m["landed_commit"].(string), "main")
	return done
}

// A High-risk ticket: the panel's three approvals stop it for a person (awaiting-human); the merge refuses until a
// person approves through review approve-human; then it merges. From tests/test_lifecycle.py WholeBeltTest (the
// human-approval part) and tests/test_review.py HumanApprovalTest (sign-off).
func TestAHighRiskTicketWaitsForAPersonThenMerges(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	b := onBelt(t, "planned")
	b.audit()
	b.setCell(map[string]any{"risk": "High"})
	b.ok("build", "start", ticketID)
	b.build("T01", "T05")
	b.ok("build", "finish", ticketID)
	if v := b.verify(); v["status"] != "PASS" {
		t.Fatalf("verify: %v", v)
	}
	b.Mach("review", "approve-human", ticketID, "--by", "Dana Smith").Refused("not-awaiting-human")

	decided := b.review()
	if decided["outcome"] != "AWAITING_HUMAN" || b.cellRecord().Stage != work.AwaitingHuman {
		t.Fatalf("tally: %v (stage %s)", decided, b.cellRecord().Stage)
	}
	// The same state 0.38.1 left in its awaiting-human fixture.
	if want := cellOf(t, testkit.Fixture(t, "awaiting-human"), ticketID); want.Stage != b.cellRecord().Stage {
		t.Errorf("stage %s, the awaiting-human fixture's %s", b.cellRecord().Stage, want.Stage)
	}
	plan := b.ok("merge", "plan", ticketID, "--by-person")
	if plan["allowed"] != false || !strings.Contains(flat(plan["refusals"]), "approv") {
		t.Fatalf("merge plan before a person's approval: %v", plan)
	}
	b.Mach("merge", "run", ticketID, "--by-person").Refused("merge-refused")
	if b.cellRecord().Stage != work.AwaitingHuman {
		t.Fatal("a refused merge changed the stage")
	}

	b.Mach("review", "approve-human", ticketID, "--by", " D ").Refused("by-missing")
	signed := b.ok("review", "approve-human", ticketID, "--by", "Dana Smith", "--note", "Checked the billing path.")
	if signed["outcome"] != "APPROVED" || signed["approved_by"] != "Dana Smith" || b.cellRecord().Stage != work.Approved {
		t.Fatalf("approve-human: %v (stage %s)", signed, b.cellRecord().Stage)
	}
	approval, _ := b.json("review/decision.json")["human_approval"].(map[string]any)
	if approval["by"] != "Dana Smith" {
		t.Fatalf("review/decision.json human_approval: %v", approval)
	}
	b.merged()
	if !strings.Contains(b.Git("show", "main:docs/changes/LOCAL-001.md"), "Dana Smith") {
		t.Error("the change record does not name the person who approved")
	}
	var kinds []string
	for _, e := range b.events() {
		if e["type"] == "human.approval_recorded" {
			kinds = append(kinds, flat(e["data"]))
		}
	}
	if len(kinds) != 1 || !strings.Contains(kinds[0], `"APPROVED"`) || strings.Contains(kinds[0], "billing") {
		t.Errorf("human.approval_recorded: %v", kinds)
	}
	wantExits := [][2]string{{"review#1", "AWAITING_HUMAN"}, {"human-approval#1", "approved"}, {"merge#1", "merged"}}
	if got := b.exits(); !slices.Equal(tail(got, len(wantExits)), wantExits) {
		t.Errorf("the lifecycle's station exits: %v", got)
	}
	b.ok("cleanup", "run", ticketID)
	runs := strings.Split(strings.TrimSpace(b.Read(".factory/archive/runs.jsonl")), "\n")
	if !strings.Contains(runs[len(runs)-1], `"human_approval":true`) {
		t.Errorf("the run log's line: %s", runs[len(runs)-1])
	}
}

// The awaiting-human fixture 0.38.1 wrote: a person approves it and it merges.
func TestTheAwaitingHumanFixtureIsApprovedAndMerged(t *testing.T) {
	t.Parallel()
	b := onBelt(t, "awaiting-human")
	b.ok("review", "approve-human", ticketID, "--by", "Dana Smith", "--via", "floor")
	approval, _ := b.json("review/decision.json")["human_approval"].(map[string]any)
	if approval["by"] != "Dana Smith" || approval["recorded_by"] != "a person, in the Factory Floor" {
		t.Fatalf("%v", approval)
	}
	b.merged()
}

// A rejected review sends the ticket back: build revise with the round's findings, a revision task done, finished,
// verified again, and the second round approves; then it merges. From tests/test_lifecycle.py WholeBeltTest (the
// rejected round) and the 0.38.1 revising and approved fixtures.
func TestARejectedReviewIsRevisedAndApprovedInRoundTwo(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	b := onBelt(t, "planned")
	b.audit()
	b.ok("build", "start", ticketID)
	b.build("T01", "T05")
	b.ok("build", "finish", ticketID)
	b.verify()

	decided := b.review("architecture", "product")
	if decided["outcome"] != "REJECTED" || b.cellRecord().Stage != work.Built {
		t.Fatalf("round 1: %v (stage %s)", decided, b.cellRecord().Stage)
	}
	if got := b.json("cell.json")["review"]; got != "REJECTED" {
		t.Errorf("cell.json review: %v", got)
	}
	b.Mach("merge", "run", ticketID, "--by-person").Refused("merge-refused")
	findings := filepath.Join(b.cell, "review", "round-1", "findings.md")
	if text, err := os.ReadFile(findings); err != nil || !strings.Contains(string(text), "Email is never validated") {
		t.Fatalf("round 1's findings: %v %s", err, text)
	}

	revised := b.ok("build", "revise", ticketID, "--findings", findings)
	if b.cellRecord().Stage != work.Building {
		t.Fatalf("build revise: %v (stage %s)", revised, b.cellRecord().Stage)
	}
	added := b.ok("build", "add-task", ticketID, "--kind", "docs", "--text", "Explain round 1 (FR-01)", "--file", "README.md")
	if !strings.Contains(flat(added), "R1-T01") {
		t.Fatalf("add-task: %v", added)
	}
	// The same state 0.38.1 left in its revising fixture.
	if w := cellOf(t, testkit.Fixture(t, "revising"), ticketID); w.Stage != b.cellRecord().Stage {
		t.Errorf("stage %s, the revising fixture's %s", b.cellRecord().Stage, w.Stage)
	}
	if _, err := os.Stat(filepath.Join(b.cell, "review-findings-1.md")); err != nil {
		t.Errorf("the findings were not copied into the ticket's folder as 0.38.1 did: %v", err)
	}
	b.put(map[string]string{"README.md": "# Sample\n\nRound 1.\n"})
	b.ok("build", "done", ticketID, "R1-T01")
	b.ok("build", "finish", ticketID)
	if v := b.verify(); v["status"] != "PASS" {
		t.Fatalf("verify again: %v", v)
	}
	if _, err := os.Stat(filepath.Join(b.cell, "evidence", "previous-1", "summary.json")); err != nil {
		t.Errorf("the first verification's evidence was not kept under previous-1: %v", err)
	}
	decided = b.review()
	if decided["outcome"] != "APPROVED" || b.cellRecord().Stage != work.Approved {
		t.Fatalf("round 2: %v (stage %s)", decided, b.cellRecord().Stage)
	}
	if d := b.json("review/decision.json"); d["round"] != float64(2) {
		t.Errorf("review/decision.json round: %v", d["round"])
	}
	// The same records as 0.38.1's approved fixture: both rounds, each with its votes and decision.
	approvedFx := testkit.Fixture(t, "approved")
	for _, name := range []string{"review/round-1/decision.json", "review/round-2/decision.json", "review/round-2/packet.json",
		"review/round-2/votes/product.json", "evidence/previous-1/summary.json", "review-findings-1.md"} {
		if _, err := os.Stat(filepath.Join(b.cell, filepath.FromSlash(name))); err != nil {
			t.Errorf("no %s", name)
		}
		if !approvedFx.Exists(filepath.Join(".factory/worktrees/LOCAL-001", name)) {
			t.Errorf("the approved fixture has no %s", name)
		}
	}
	if w := cellOf(t, approvedFx, ticketID); w.Stage != b.cellRecord().Stage {
		t.Errorf("stage %s, the approved fixture's %s", b.cellRecord().Stage, w.Stage)
	}
	b.merged()
	wantExits := [][2]string{{"build#1", "built"}, {"verify#1", "PASS"}, {"review#1", "REJECTED"}, {"build#2", "built"}, {"verify#2", "PASS"},
		{"review#2", "APPROVED"}, {"merge#1", "merged"}}
	if got := b.exits(); !slices.Equal(tail(got, len(wantExits)), wantExits) {
		t.Errorf("the lifecycle's station exits: %v", got)
	}
	var completed []string
	for _, e := range b.events() {
		if e["type"] == "build.task_completed" {
			completed = append(completed, e["data"].(map[string]any)["task"].(string))
		}
	}
	if !slices.Equal(completed, []string{"T01", "T02", "T03", "T04", "T05", "R1-T01"}) {
		t.Errorf("tasks completed: %v", completed)
	}
	b.ok("cleanup", "run", ticketID)
	runs := strings.Split(strings.TrimSpace(b.Read(".factory/archive/runs.jsonl")), "\n")
	run := map[string]any{}
	if err := json.Unmarshal([]byte(runs[len(runs)-1]), &run); err != nil {
		t.Fatal(err)
	}
	if run["rounds"] != float64(2) || run["review_rejections"] != float64(1) || run["first_pass"] != false {
		t.Errorf("the run log's line: %v", run)
	}
}

// A person parks a ticket mid-build and unparks it; the build goes on where it was, through to the finish. Parking
// moves nothing. From the planned fixture through the commands, and from 0.38.1's own parked fixture.
func TestAParkedBuildIsUnparkedAndBuiltOn(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	t.Run("parked here", func(t *testing.T) {
		t.Parallel()
		b := onBelt(t, "planned")
		b.audit()
		b.ok("build", "start", ticketID)
		b.build("T01", "T02")
		head := b.GitIn(b.work, "rev-parse", "HEAD")
		parked := b.ok("intent", "park", ticketID, "--by", "Dana Smith", "--why", "It needs the production identity service.")
		if parked["status"] != "PARKED" || !b.cellRecord().IsParked() || b.cellRecord().Stage != work.Building {
			t.Fatalf("park: %v", parked)
		}
		status := b.ok("intent", "status", ticketID)
		if !strings.HasPrefix(str(status, "parked_words"), "Parked by Dana Smith") {
			t.Errorf("intent status while parked: %v", status["parked_words"])
		}
		b.ok("build", "status", ticketID)
		if b.GitIn(b.work, "rev-parse", "HEAD") != head {
			t.Fatal("parking moved the branch")
		}
		b.ok("intent", "unpark", ticketID, "--by", "Dana Smith")
		if b.cellRecord().IsParked() {
			t.Fatal("still parked")
		}
		b.build("T03", "T05")
		b.ok("build", "finish", ticketID)
		if b.cellRecord().Stage != work.Built {
			t.Fatalf("stage %s", b.cellRecord().Stage)
		}
		var types []string
		for _, e := range b.events() {
			if e["type"] == "ticket.parked" || e["type"] == "ticket.unparked" {
				types = append(types, e["type"].(string))
			}
		}
		if !slices.Equal(types, []string{"ticket.parked", "ticket.unparked"}) {
			t.Errorf("parking in the lifecycle: %v", types)
		}
	})
	t.Run("the parked fixture", func(t *testing.T) {
		t.Parallel()
		b := onBelt(t, "parked")
		b.ok("intent", "unpark", ticketID, "--by", "Dana Smith")
		cell := b.cellRecord()
		if cell.IsParked() || cell.Stage != work.Building {
			t.Fatalf("after unpark: parked %v, stage %s", cell.IsParked(), cell.Stage)
		}
		b.build("T03", "T05")
		b.ok("build", "finish", ticketID)
		if v := b.verify(); v["status"] != "PASS" {
			t.Fatalf("verify: %v", v)
		}
	})
}

// The lanes-open fixture: lane L1 built through, lane L2 part way. Lane L2's last task, the lane done, the join landing
// every lane's commit on the ticket's branch in plan order with no lane worktree left, the task after the lanes, the
// finish, and the joined build verified. From tests/test_build_lanes.py TwoLanesTest.
func TestALaneBuildIsJoinedAndVerified(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	b := onBelt(t, "lanes-open")
	holder := strings.Repeat("a", 32)
	lane2 := filepath.Join(b.cell, "lanes", "L2", "repo")

	b.Mach("build", "next", ticketID).Refused("lanes-open")
	task := b.ok("build", "next", ticketID, "--lane", "L2", "--holder", holder)
	if task["task"] != "T04" || task["lane"] != "L2" {
		t.Fatalf("next in lane L2: %v", task)
	}
	if done := b.ok("build", "next", ticketID, "--lane", "L1", "--holder", holder); done["status"] != "LANE_DONE" {
		t.Fatalf("lane L1: %v", done)
	}
	b.Mach("build", "join", ticketID).Refused("lanes-not-done")
	if err := os.WriteFile(filepath.Join(lane2, "app", "release.py"), []byte("def release():\n    return 'released'\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	b.ok("build", "green", ticketID, "T04", "--holder", holder)
	if done := b.ok("build", "next", ticketID, "--lane", "L2", "--holder", holder); done["status"] != "LANE_DONE" {
		t.Fatalf("lane L2: %v", done)
	}

	joined := b.ok("build", "join", ticketID)
	suite, _ := joined["suite"].(map[string]any)
	if joined["status"] != "JOINED" || joined["landed"] != float64(4) || len(joined["set_aside"].([]any)) != 0 || suite["passed"] != true {
		t.Fatalf("join: %v", joined)
	}
	subjects := strings.Split(strings.TrimSpace(b.GitIn(b.work, "log", "-4", "--format=%s")), "\n")
	for i, id := range []string{"T04", "T03", "T02", "T01"} {
		if !strings.Contains(subjects[i], id) {
			t.Errorf("the branch's commits are not one per task in plan order: %v", subjects)
			break
		}
	}
	if strings.Contains(b.Git("worktree", "list"), "/lanes/") || strings.TrimSpace(b.Git("branch", "--list", "mach-lane/*")) != "" {
		t.Error("a lane's worktree or branch is left after the join")
	}
	if next := b.ok("build", "next", ticketID); next["task"] != "T05" {
		t.Fatalf("next after the join: %v", next)
	}
	b.put(map[string]string{"README.md": readme})
	b.ok("build", "done", ticketID, "T05")
	b.ok("build", "finish", ticketID)
	report := b.json("build-report.json")
	files := flat(report["files_changed"])
	for _, f := range []string{"README.md", "app/invite.py", "app/release.py", "tests/test_invite.py", "tests/test_release.py"} {
		if !strings.Contains(files, f) {
			t.Errorf("build-report.json files_changed lacks %s: %s", f, files)
		}
	}
	if lanes, _ := report["lanes"].(map[string]any); lanes["state"] != "joined" {
		t.Errorf("build-report.json lanes: %v", lanes)
	}
	if v := b.verify(); v["status"] != "PASS" || b.cellRecord().Stage != work.Verified {
		t.Fatalf("verify after the join: %v", v)
	}
}
