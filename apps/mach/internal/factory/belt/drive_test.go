package belt_test

import (
	"encoding/json/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"mach/internal/store"
	"mach/internal/testkit"
	"mach/internal/work"
)

// driver drives one ticket as the run skill says: it asks `mach next` with its holder, does the step the answer names the
// way that step's agent would (the builder's tasks test-first, the verifier's checks, the review panel's votes, the merge
// and cleanup skills), and asks again, until the ticket stops or is cleaned up.
type driver struct {
	t      *testing.T
	p      *testkit.Project
	holder string
	steps  []string
	votes  int
}

func (d *driver) next() map[string]any {
	d.t.Helper()
	args := []string{"next", ticketID, "--holder", d.holder}
	if d.holder == "" {
		args = []string{"next", ticketID, "--holder", "new"}
	}
	got := answer(d.p.Mach(args...))
	if h := s(got, "holder"); d.holder == "" && h != "" {
		d.holder = h
	}
	return got
}

func (d *driver) ok(args ...string) map[string]any {
	d.t.Helper()
	return answer(d.p.Mach(append(args, "--holder", d.holder)...))
}

func (d *driver) build() {
	d.t.Helper()
	d.ok("build", "start", ticketID)
	for _, task := range tasks {
		put(d.t, d.p, task.files)
		d.ok("build", task.step, ticketID, task.task)
	}
	d.ok("build", "finish", ticketID)
}

func (d *driver) verify() {
	d.t.Helper()
	d.ok("verify", "start", ticketID)
	cell := d.p.Path(".factory", "worktrees", ticketID)
	if err := store.WriteFile(filepath.Join(cell, "evidence", "consumer-run.log"), []byte("AC-01 ok\n"), 0o644); err != nil {
		d.t.Fatal(err)
	}
	for _, check := range checks {
		d.ok("verify", "record", ticketID, check, "--result", "pass", "--evidence", "consumer-run.log", "--note", verifyNote)
	}
	d.ok("verify", "finish", ticketID)
}

// review is the chair's work: the belt starts the round and names the seats, each seat votes, the belt tallies.
func (d *driver) review() map[string]any {
	d.t.Helper()
	panel := answer(d.p.Mach("review-start", ticketID))
	seats, _ := panel["seats"].([]any)
	if len(seats) == 0 {
		d.t.Fatalf("review-start named no seat: %v", panel)
	}
	for _, seat := range seats {
		role := s(seat.(map[string]any), "role")
		d.votes++
		path := filepath.Join(filepath.Dir(d.p.Dir), "findings-"+role+".json")
		data, _ := json.Marshal(map[string]any{"summary": reviewNote, "findings": []any{}})
		if err := os.WriteFile(path, data, 0o644); err != nil {
			d.t.Fatal(err)
		}
		d.ok("review", "submit", ticketID, "--reviewer", role, "--findings", path)
	}
	return answer(d.p.Mach("review-tally", ticketID))
}

// A planned 0.38.1 ticket driven to merged and cleaned up through the belt's own commands, each station's work done by
// a stand-in for its agent: build, verify, review, merge, cleanup, in that order, each step claimed for one holder. From
// tests/test_run.py BeltTest and tests/test_lifecycle.py WholeBeltTest.
func TestAPlannedTicketDrivenToMergedThroughTheBelt(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	p := fixture(t, "planned")
	audit(p)
	d := &driver{t: t, p: p}
	for i := 0; i < 10; i++ {
		step := d.next()
		action := s(step, "action")
		if action == "stop" {
			t.Fatalf("stopped: %v", step)
		}
		d.steps = append(d.steps, action)
		claim, _ := step["claim"].(map[string]any)
		if claim == nil || s(claim, "holder") != d.holder || s(claim, "step") != action {
			t.Fatalf("the %s step is not claimed for the driver: %v", action, step["claim"])
		}
		if !strings.Contains(s(step, "prompt"), "--holder "+d.holder) && action != "review" {
			t.Errorf("the %s step's prompt does not name the holder", action)
		}
		switch action {
		case "build":
			d.build()
		case "verify":
			d.verify()
		case "review":
			if tally := d.review(); s(tally, "outcome") != "APPROVED" {
				t.Fatalf("tally: %v", tally)
			}
		case "merge":
			if done := d.ok("merge", "run", ticketID); s(done, "status") != "MERGED" {
				t.Fatalf("merge: %v", done)
			}
		case "cleanup":
			d.ok("cleanup", "run", ticketID)
			if want := []string{"build", "verify", "review", "merge", "cleanup"}; !slices.Equal(d.steps, want) {
				t.Fatalf("steps %v, want %v", d.steps, want)
			}
			if p.Exists(".factory/worktrees/LOCAL-001/cell.json") {
				t.Fatal("cleanup left the ticket's folder")
			}
			got := answer(p.Mach("next", ticketID))
			if s(got, "needs") != "nothing" || !strings.Contains(s(got, "reason"), "merged and cleaned up") {
				t.Fatalf("after cleanup: %v", got)
			}
			return
		default:
			t.Fatalf("unexpected step %s: %v", action, step)
		}
	}
	t.Fatalf("not finished after %v", d.steps)
}

// One worker per ticket, and a person's word wins: a second driver's look is told who has the step and writes nothing; a
// person who names the ticket takes it over with warnings; the driver taken over stops at its next call, and the
// stations refuse it. From tests/test_mach_claim.py NextWithHolderTest, TakeOverTest and tests/test_never_blocked.py.
func TestAPersonTakesTheStepOverAndTheOtherWorkerStops(t *testing.T) {
	t.Parallel()
	p := fixture(t, "planned")
	audit(p)
	first := answer(p.Mach("next", ticketID, "--holder", "new"))
	mine := s(first, "holder")
	if mine == "" || s(first["claim"].(map[string]any), "step") != "build" {
		t.Fatalf("first claim: %v", first)
	}
	again := answer(p.Mach("next", ticketID, "--holder", mine))
	if again["claim"].(map[string]any)["holder"] != mine {
		t.Fatalf("the holder's own claim is renewed: %v", again)
	}
	other := work.NewHolder()
	look := answer(p.Mach("next", ticketID, "--holder", other))
	if s(look, "needs") != "worker-in-cell" || !strings.Contains(s(look, "reason"), "Say /mach LOCAL-001") || strings.Contains(flat(look), mine) {
		t.Fatalf("a second driver's look: %v", look)
	}
	taken := answer(p.Mach("next", ticketID, "--holder", other, "--by-person"))
	warnings, _ := taken["warnings"].([]any)
	if s(taken, "action") != "build" || len(warnings) == 0 || taken["took_over"] == nil {
		t.Fatalf("a person's take-over: %v", taken)
	}
	stopped := answer(p.Mach("next", ticketID, "--holder", mine))
	if s(stopped, "needs") != "taken-over" || stopped["taken_over"] == nil {
		t.Fatalf("the driver taken over: %v", stopped)
	}
	p.Mach("build", "start", ticketID, "--holder", mine).Refused("taken-over")
	back := answer(p.Mach("next", ticketID, "--holder", mine, "--by-person"))
	if s(back, "action") != "build" || s(back["claim"].(map[string]any), "holder") != mine {
		t.Fatalf("named again, the work goes back to it: %v", back)
	}
}

// Inside a supervised execution the plain rule stands: another holder's fresh claim stops it, --by-person is refused,
// and an execution the ledger does not record may work on nothing. From tests/test_mach_claim.py SupervisedTest.
func TestASupervisedExecutionNeverTakesAStepOver(t *testing.T) {
	t.Parallel()
	p := fixture(t, "planned")
	audit(p)
	answer(p.Mach("next", ticketID, "--holder", "new"))
	p.Env["MACH_EXECUTION_ID"] = "x0123456789ab"
	p.Mach("next", ticketID).Refused("unknown-execution")
	p.Record(".factory/intake/ledger.json", map[string]any{"schema_version": 2, "slices": map[string]any{},
		"supervisor": map[string]any{"executions": map[string]any{"x0123456789ab": map[string]any{"ticket_id": ticketID, "state": "started"}}}})
	waits := answer(p.Mach("next", ticketID, "--holder", "new"))
	if s(waits, "needs") != "worker-in-cell" || !strings.Contains(s(waits, "reason"), "never takes a step over") {
		t.Fatalf("supervised: %v", waits)
	}
	p.Mach("next", ticketID, "--by-person").Refused("person-only")
	p.Mach("next", "LOCAL-002").Refused("out-of-scope")
}

// The status lists every open ticket with its next step, who is working on one (never the holder), and what waits for
// a person. From tests/test_run.py StatusTest and tests/test_mach_claim.py StatusTest.
func TestTheStatusOfEveryOpenTicket(t *testing.T) {
	t.Parallel()
	p := fixture(t, "awaiting-human")
	got := answer(p.Mach("status"))
	if !slices.Equal(toStrings(got["waiting_on_a_person"]), []string{ticketID}) || len(toStrings(got["ready_to_run"])) != 0 {
		t.Fatalf("status: %v", got)
	}
	digest := got["digest"].(map[string]any)
	if !strings.Contains(s(digest, "needs_person"), "LOCAL-001: Approve the change") {
		t.Errorf("digest: %v", digest)
	}
	q := fixture(t, "planned")
	audit(q)
	holder := s(answer(q.Mach("next", ticketID, "--holder", "new")), "holder")
	st := answer(q.Mach("status"))
	if !slices.Equal(toStrings(st["being_worked_on"]), []string{ticketID}) || strings.Contains(flat(st), holder) {
		t.Fatalf("a claim in the status: %v", st)
	}
	pf := answer(q.Mach("preflight"))
	if pf["is_mach_project"] != true || s(pf, "audit_state") != "ok" {
		t.Fatalf("preflight: %v", pf)
	}
	w := answer(q.Mach("where"))
	if s(w, "project") != q.Dir || !work.ValidHolder(s(w, "holder")) || s(w, "mach") != "/usr/local/bin/mach" {
		t.Fatalf("where: %v", w)
	}
}

func toStrings(v any) []string {
	var out []string
	for _, x := range v.([]any) {
		out = append(out, x.(string))
	}
	return out
}
