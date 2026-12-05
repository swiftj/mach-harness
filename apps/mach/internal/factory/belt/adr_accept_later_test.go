package belt_test

import (
	"encoding/json/v2"
	"mach/internal/testkit"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"mach/internal/store"
	"mach/internal/work"
)

// 0.38.1's tests/test_adr_accept_later.py: a ticket's own proposed ADR is accepted on its branch at any stage from a checked plan
// until the merge, and the later stations stay honest: an acceptance after the build is verified again, after a review
// the approval is void and it is reviewed again, and each review packet shows the acceptance as it stood when that
// review began. A Medium-risk ticket planned with ADR-0002 proposed and not accepted is built with it.

func (f *adrFx) proposing() {
	f.t.Helper()
	f.draft()
	f.planned(adrLProposing)
}

func (f *adrFx) accept() *adrLRun {
	return &adrLRun{f, []string{"intent", "adr-accept", ticketID, "--adr", "ADR-0002", "--by", "Dana Smith"}}
}

// adrLRun is a command not yet run.
type adrLRun struct {
	f    *adrFx
	args []string
}

func (r *adrLRun) ok() map[string]any { r.f.t.Helper(); return answer(r.f.p.Mach(r.args...)) }
func (r *adrLRun) refused(code string) string {
	r.f.t.Helper()
	msg, next := r.f.p.Mach(r.args...).Refused(code)
	return msg + " " + next
}

func (f *adrFx) head() string { f.t.Helper(); return f.p.GitIn(f.work(), "rev-parse", "HEAD") }

func (f *adrFx) verify() {
	f.t.Helper()
	answer(f.p.Mach("verify", "start", ticketID))
	if err := store.WriteFile(f.p.Path(".factory", "worktrees", ticketID, "evidence", "consumer-run.log"), []byte("AC-01 ok\n"), 0o644); err != nil {
		f.t.Fatal(err)
	}
	for _, check := range checks {
		answer(f.p.Mach("verify", "record", ticketID, check, "--result", "pass", "--evidence", "consumer-run.log", "--note", verifyNote))
	}
	if got := answer(f.p.Mach("verify", "finish", ticketID)); s(got, "status") != "PASS" {
		f.t.Fatalf("verify: %v", got)
	}
}

// reviewStart starts a review round and returns its packet's path.
func (f *adrFx) reviewStart() string {
	f.t.Helper()
	return s(answer(f.p.Mach("review", "start", ticketID)), "packet")
}

// vote is one seat approving with no findings, not yet run.
func (f *adrFx) vote(role string) *adrLRun {
	path := filepath.Join(f.t.TempDir(), "findings-"+role+".json")
	data, _ := json.Marshal(map[string]any{"summary": reviewNote, "findings": []any{}})
	if err := os.WriteFile(path, data, 0o644); err != nil {
		f.t.Fatal(err)
	}
	return &adrLRun{f, []string{"review", "submit", ticketID, "--reviewer", role, "--findings", path}}
}

// acceptedBy is each proposal's accepted_by in a review packet.
func (f *adrFx) acceptedBy(packet string) []any {
	f.t.Helper()
	var p struct {
		ADRs struct {
			Proposed []map[string]any `json:"proposed"`
		} `json:"adrs"`
	}
	if err := store.Read(packet, &p); err != nil {
		f.t.Fatal(err)
	}
	var out []any
	for _, item := range p.ADRs.Proposed {
		out = append(out, item["accepted_by"])
	}
	return out
}

func (f *adrFx) reportHead() string {
	f.t.Helper()
	var r struct {
		Head string `json:"head"`
	}
	if err := store.Read(f.p.Path(".factory", "worktrees", ticketID, "build-report.json"), &r); err != nil {
		f.t.Fatal(err)
	}
	return r.Head
}

func (f *adrFx) onlyTheStatusChanged(before, after string) {
	f.t.Helper()
	if names := strings.Fields(f.p.GitIn(f.work(), "diff", "--name-only", before+".."+after)); !slices.Equal(names, []string{adrLOwnFile}) {
		f.t.Errorf("the acceptance changed %v", names)
	}
	adrLHas(f.t, f.p.GitIn(f.work(), "show", after+":"+adrLOwnFile), "status: accepted")
}

func (f *adrFx) setStage(stage work.Stage) {
	f.t.Helper()
	tk, err := work.At(f.p.Dir, ticketID, work.Env{Now: f.p.Now, Getenv: func(string) string { return "" }})
	if err != nil {
		f.t.Fatal(err)
	}
	if _, err := tk.Update(func(c *work.Cell) error { c.Stage = stage; return nil }); err != nil {
		f.t.Fatal(err)
	}
}

// Accepted while it is built: the build carries the acceptance on, and it is verified as usual.
func TestAnADRAcceptedWhileTheTicketIsBuiltIsCarriedByTheBuild(t *testing.T) {
	testkit.NeedsPython(t)
	f := newADRFx(t)
	f.proposing()
	answer(f.p.Mach("build", "start", ticketID))
	for _, task := range tasks[:2] {
		put(t, f.p, task.files)
		answer(f.p.Mach("build", task.step, ticketID, task.task))
	}
	done := f.accept().ok()
	if s(done, "stage") != "building" || flat(done["accepted"]) != `["ADR-0002"]` || done["after_build"] != nil {
		t.Fatalf("%v", done)
	}
	if a := f.cell().ADRAcceptances; len(a) != 1 || a[0].Stage != "building" {
		t.Errorf("%+v", a)
	}
	f.build(2)
	if f.reportHead() != f.head() {
		t.Error("the build report does not name the branch's head")
	}
	adrLHas(t, f.p.GitIn(f.work(), "show", "HEAD:"+adrLOwnFile), "status: accepted")
	f.verify()
}

// Accepted once built: the acceptance is the only change, the build record moves to it, and it is verified again.
func TestAnADRAcceptedOnceBuiltIsVerifiedAgainOnTopOfIt(t *testing.T) {
	testkit.NeedsPython(t)
	f := newADRFx(t)
	f.proposing()
	answer(f.p.Mach("build", "start", ticketID))
	f.build(0)
	built := f.head()
	done := f.accept().ok()
	after := f.head()
	f.onlyTheStatusChanged(built, after)
	got, _ := done["after_build"].(map[string]any)
	if s(got, "sent_back") != "verify" || s(got, "branch_before") != built || s(got, "acceptance_commit") != after || got["build_record_moved"] != true {
		t.Errorf("after_build %v", done["after_build"])
	}
	adrLHas(t, s(done, "next"), "verified again on top of it")
	if f.reportHead() != after {
		t.Error("the build record does not name the acceptance commit")
	}
	cell := f.cell()
	if cell.Stage != work.Built || len(cell.ADRAcceptances) != 1 || work.Val(cell.ADRAcceptances[0].Commit) != after {
		t.Errorf("%s %+v", cell.Stage, cell.ADRAcceptances)
	}
	f.verify()
}

// Accepted during a review: the open round's packet keeps what it saw, a vote on the earlier commit is refused, and the
// next round's packet shows the acceptance.
func TestAnADRAcceptedDuringReviewShowsInTheNextRound(t *testing.T) {
	testkit.NeedsPython(t)
	f := newADRFx(t)
	f.proposing()
	answer(f.p.Mach("build", "start", ticketID))
	f.build(0)
	f.verify()
	first := f.reviewStart()
	if got := f.acceptedBy(first); flat(got) != `[null]` {
		t.Fatalf("packet %v", got)
	}
	done := f.accept().ok()
	if s(done, "stage") != "built" || s(done["after_build"].(map[string]any), "sent_back") != "verify" {
		t.Fatalf("%v", done)
	}
	if f.cell().Verification != work.Cleared {
		t.Error("the verification still holds")
	}
	if got := f.acceptedBy(first); flat(got) != `[null]` {
		t.Errorf("the packet changed: %v", got)
	}
	adrLHas(t, f.vote("architecture").refused("not-started"), "Review has not started for this build")
	f.verify()
	if got := f.acceptedBy(f.reviewStart()); flat(got) != `["Dana Smith"]` {
		t.Errorf("the next packet %v", got)
	}
}

// Accepted after the review approved it: the approval is void (its round kept, marked void), and the ticket is
// verified and reviewed again at the acceptance commit.
func TestAnADRAcceptedAfterApprovalVoidsTheApproval(t *testing.T) {
	testkit.NeedsPython(t)
	f := newADRFx(t)
	f.proposing()
	answer(f.p.Mach("build", "start", ticketID))
	f.build(0)
	f.verify()
	f.reviewStart()
	for _, role := range []string{"architecture", "security", "product"} {
		f.vote(role).ok()
	}
	if got := answer(f.p.Mach("review", "tally", ticketID)); s(got, "outcome") != "APPROVED" {
		t.Fatalf("tally %v", got)
	}
	approved := f.head()
	done := f.accept().ok()
	after := f.head()
	f.onlyTheStatusChanged(approved, after)
	if s(done["after_build"].(map[string]any), "sent_back") != "verify and review" {
		t.Errorf("%v", done["after_build"])
	}
	adrLHas(t, s(done, "next"), "that approval no longer holds")
	cell := f.cell()
	if cell.Stage != work.Built || cell.Review != "VOID" || cell.Verification != work.Cleared {
		t.Errorf("stage %s review %s verification %v", cell.Stage, cell.Review, cell.Verification)
	}
	var decision map[string]any
	store.Read(f.p.Path(".factory", "worktrees", ticketID, "review", "decision.json"), &decision)
	void, _ := decision["void"].(map[string]any)
	if s(decision, "outcome") != "VOID" || s(void, "approved_commit") != approved {
		t.Errorf("decision %v", decision)
	}
	adrLHas(t, s(void, "reason"), "A person accepted ADR-0002 on the branch after the review")
	var kept map[string]any
	store.Read(f.p.Path(".factory", "worktrees", ticketID, "review", "round-1", "decision.json"), &kept)
	if s(kept, "outcome") != "VOID" || s(kept, "outcome_before_void") != "APPROVED" {
		t.Errorf("round 1 %v", kept)
	}
	if got := f.acceptedBy(f.p.Path(".factory", "worktrees", ticketID, "review", "round-1", "packet.json")); flat(got) != `[null]` {
		t.Errorf("round 1's packet %v", got)
	}
	if f.reportHead() != after {
		t.Error("the build record does not name the acceptance commit")
	}
	f.verify()
	again := f.reviewStart()
	packets, _ := filepath.Glob(f.p.Path(".factory", "worktrees", ticketID, "review", "round-*", "packet.json"))
	if len(packets) != 2 {
		t.Fatalf("packets %v", packets)
	}
	var p struct {
		Head string `json:"head"`
	}
	store.Read(again, &p)
	if p.Head != after || flat(f.acceptedBy(again)) != `["Dana Smith"]` {
		t.Errorf("the new packet: head %s, accepted by %v", p.Head, f.acceptedBy(again))
	}
}

// The refusals say what can be done, and change nothing: inside a supervised execution, while the ticket waits for a
// person's decision, once merged, and before the plan is checked.
func TestAcceptingAProposalLaterIsRefusedWhereItCannotBeDone(t *testing.T) {
	testkit.NeedsPython(t)
	t.Run("built", func(t *testing.T) {
		f := newADRFx(t)
		f.proposing()
		answer(f.p.Mach("build", "start", ticketID))
		f.build(0)
		built := f.head()
		f.p.Env["MACH_EXECUTION_ID"] = "x0123456789ab"
		adrLHas(t, f.accept().refused("person-only"), "Inside a supervised Factory execution nobody is here to decide")
		f.p.Env["MACH_EXECUTION_ID"] = ""
		f.setStage(work.Blocked)
		adrLHas(t, f.accept().refused("wrong-stage"), "Record that decision first (mach decide LOCAL-001); then ADR-0002 can be accepted on its branch.")
		f.setStage(work.Merged)
		words := f.accept().refused("wrong-stage")
		adrLHas(t, words, "ADR-0002 is on the main branch as proposed")
		adrLHas(t, words, "Accept it there: mach adr accept ADR-0002 --by")
		if f.head() != built || len(f.cell().ADRAcceptances) != 0 {
			t.Error("a refused acceptance changed something")
		}
	})
	t.Run("before the plan", func(t *testing.T) {
		f := newADRFx(t)
		f.draft()
		adrLHas(t, f.accept().refused("wrong-stage"), "accepted once its plan is checked; LOCAL-001 is 'spec-ready'. Check the plan first (mach intent check-plan LOCAL-001)")
	})
}
