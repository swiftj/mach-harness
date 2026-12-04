package decide

import (
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"mach/internal/cli"
	"mach/internal/factory/decide/explain"
	"mach/internal/refusal"
)

// Written from 0.38.1 tests/test_mach_decide_do.py: one person's decision on one waiting ticket, carried out only if
// decide offers it now, through the station that owns it (a stand-in here that records each command).

func (f *fx) awaiting(round int) {
	f.cell(ticket, map[string]any{"stage": "awaiting-human"})
	findings(f, round)
}

func (f *fx) refusedDo(code string, args ...string) string {
	f.t.Helper()
	return f.refusedCode(code, append([]string{"decide", "do"}, args...)...)
}

func TestOnlyAnOptionOnOfferNowIsCarriedOut(t *testing.T) {
	f := newFx(t)
	f.awaiting(1)
	msg := f.refusedDo("not-on-offer", ticket, "merge", "--by", "Dana Smith")
	for _, want := range []string{`"merge" is not on offer for LOCAL-001 now`, "approve (Approve the change)", "send-back (Send it back)", "decide LOCAL-001 shows each one"} {
		if !strings.Contains(msg, want) {
			t.Errorf("missing %q in %q", want, msg)
		}
	}
	if len(f.calls) != 0 {
		t.Error(f.calls)
	}
	f.cell(ticket, map[string]any{"stage": "verified"})
	if msg := f.refusedDo("not-waiting", ticket, "approve", "--by", "Dana Smith"); !strings.Contains(msg, "LOCAL-001 is not waiting for a person") ||
		!strings.Contains(msg, "Nothing was recorded") {
		t.Error(msg)
	}
}

func TestTheSecondOfTwoDecidersIsToldWhatTheFirstDecided(t *testing.T) {
	f := newFx(t)
	f.config(map[string]any{"merge": map[string]any{"mode": "manual"}})
	f.awaiting(1)
	f.do(ticket, "approve", "--by", "Dana Smith", "--via", "floor")
	f.cell(ticket, map[string]any{"stage": "approved"}) // the review station moved it, as approve-human does
	f.calls = nil
	r := f.do(ticket, "approve", "--by", "Lee Park", "--via", "floor")
	if r.Done || !r.AlreadyDecided || explain.Val(r.State) != "merge" || !r.Same || r.Decided.Option != "approve" || r.Decided.Via != "floor" {
		t.Fatalf("%+v", r)
	}
	if !strings.HasPrefix(r.Now, "Approved by Dana Smith in the Factory Floor at 09:00 UTC. It is now waiting for the merge. On offer now: merge (Merge it now); park (Park it).") {
		t.Error(r.Now)
	}
	if len(f.calls) != 0 {
		t.Errorf("the second decision records nothing: %v", f.calls)
	}
	// A second decision still on offer is carried out.
	r = f.do(ticket, "merge", "--by", "Lee Park")
	if !r.Done || !slices.Equal(f.calls[0], []string{"merge", "run", ticket, "--by-person"}) {
		t.Errorf("%+v %v", r, f.calls)
	}
}

func TestTheFirstDecisionTookItOffTheList(t *testing.T) {
	f := newFx(t)
	f.awaiting(1)
	f.do(ticket, "send-back", "--by", "Dana Smith", "--reason", "The copy is wrong.")
	f.cell(ticket, map[string]any{"stage": "building"}) // the builder revises: nothing waits on a person
	r := f.do(ticket, "approve", "--by", "Lee Park")
	if r.Done || !strings.HasPrefix(r.Now, "Sent back by Dana Smith at ") || !strings.Contains(r.Now, "LOCAL-001 is not waiting for a person") || len(r.OnOffer) != 0 {
		t.Errorf("%+v", r)
	}
}

func TestAnOptionThatNeedsAConversationChangesNothingAndNamesTheCommand(t *testing.T) {
	f := newFx(t)
	f.cell(ticket, map[string]any{"stage": "spec-open"})
	before := snapshot(t, f.p.Dir)
	r := f.do(ticket, "interview", "--by", "Dana Smith")
	if r.Done || !r.InConversation || r.Command != "/mach decide LOCAL-001" ||
		r.Why != "The interview continues in a conversation, one question at a time. Nothing was changed; run /mach decide LOCAL-001 in Claude Code." {
		t.Errorf("%+v", r)
	}
	if !mapsEqual(before, snapshot(t, f.p.Dir)) || len(f.calls) != 0 {
		t.Error("a conversation's option changed something")
	}
}

func TestNoNameAndAMissingReasonAreRefused(t *testing.T) {
	f := newFx(t)
	f.awaiting(1)
	if msg := f.refusedDo("no-name", ticket, "approve"); !strings.Contains(msg, "git config user.name is not set here") || !strings.Contains(msg, `--by "<name>"`) {
		t.Error(msg)
	}
	if msg := f.refusedDo("needs-reason", ticket, "send-back", "--by", "Dana Smith"); !strings.Contains(msg, `"Send it back" needs the person's reason, in their own words`) {
		t.Error(msg)
	}
	f.refusedDo("needs-reason", ticket, "abandon", "--by", "Dana Smith")
	f.refusedDo("takes-no-test-command", ticket, "approve", "--by", "Dana Smith", "--test-cmd", "make test")
	f.refusedDo("takes-no-guidance", ticket, "approve", "--by", "Dana Smith", "--guidance", "x")
	if ran := f.p.Mach("decide", "do", ticket); ran.Code != 2 {
		t.Errorf("exit %d", ran.Code)
	}
}

func TestApproveRunsTheReviewStationWithThePersonsNameAndWhereTheyDecided(t *testing.T) {
	f := newFx(t)
	f.awaiting(1)
	f.answers["review approve-human"] = map[string]any{"status": "OK"}
	pid := 4242
	f.going = &Going{Supervisor: "woken", Pid: &pid, Lifetime: explain.Ptr("background")}
	r := f.do(ticket, "approve", "--by", "Dana Smith", "--via", "floor", "--reason", "Looks right to me.")
	if !slices.Equal(f.calls[0], []string{"review", "approve-human", ticket, "--by=Dana Smith", "--via=floor", "--note=Looks right to me."}) {
		t.Fatal(f.calls)
	}
	if !r.Done || r.Option != "approve" || explain.Val(r.By) != "Dana Smith" || r.Via != "floor" || r.Station.Name != "review" || r.Station.Command != "approve-human" ||
		r.Supervisor != "woken" || *r.Pid != 4242 {
		t.Errorf("%+v", r)
	}
	if r.Now != "Dana Smith's approval of LOCAL-001 is recorded. The Factory carries it on in the background: it merges or waits, as the project's merge settings say." {
		t.Error(r.Now)
	}
}

func TestSendBack(t *testing.T) {
	f := newFx(t)
	f.awaiting(1)
	reason := "  The error text must name the field --not the form.  "
	f.do(ticket, "send-back", "--by", "Dana Smith", "--reason="+reason)
	if !slices.Equal(f.calls[0], []string{"review", "send-back", ticket, "--by=Dana Smith", "--reason=" + reason, "--via=terminal"}) {
		t.Errorf("the reason is passed exactly as given: %v", f.calls[0])
	}
	f.calls = nil
	f.answers["review send-back"] = map[string]any{"outcome": "ESCALATE"}
	r := f.do(ticket, "send-back", "--by", "Dana Smith", "--reason", "Still wrong.")
	if !slices.Equal(f.calls[len(f.calls)-1], []string{"ticket", "update", ticket, "--state=blocked", "--label=blocked-requires-sme"}) || r.Supervisor != "none" ||
		!strings.Contains(r.Now, "It had no rounds left, so it stops for a person: /mach decide do LOCAL-001 carry-on gives the builder one more round") {
		t.Errorf("%v %+v", f.calls, r)
	}
	f.answers["review send-back"] = map[string]any{"outcome": "REJECTED", "carried_on": map[string]any{"round": 4, "max_rounds": 4}}
	r = f.do(ticket, "send-back", "--by", "Dana Smith", "--reason", "Still wrong.")
	if !strings.Contains(r.Now, "It had no rounds left, so the builder gets one more, round 4, with that reason as the finding.") {
		t.Error(r.Now)
	}
}

func TestAStationRefusalIsSaidInItsOwnWordsAndNothingElseHappens(t *testing.T) {
	f := newFx(t)
	f.awaiting(1)
	f.refuse["review approve-human"] = refusal.New("code-changed", "The ticket's code changed after the panel voted. Review it again.")
	msg := f.refusedDo("code-changed", ticket, "approve", "--by", "Dana Smith")
	if !strings.Contains(msg, "The review station refused, and nothing was recorded: The ticket's code changed after the panel voted.") {
		t.Error(msg)
	}
	if f.p.Exists(".factory/local/decided.json") || len(f.released) != 0 {
		t.Error("a refused decision is not remembered and lifts no hold")
	}
}

func TestMergeAnswers(t *testing.T) {
	f := newFx(t)
	f.config(map[string]any{"merge": map[string]any{"mode": "manual"}})
	f.cell(ticket, map[string]any{"stage": "approved"})
	if r := f.do(ticket, "merge", "--by", "Dana Smith"); !strings.HasPrefix(r.Now, "LOCAL-001 is merged.") {
		t.Error(r.Now)
	}
	for status, want := range map[string]string{
		"PR_OPEN":         "https://example.test/pull/7",
		"ALREADY_ON_MAIN": "Everything in LOCAL-001 is already on the main branch",
		"RECHECK":         "Another copy of this slice landed first",
		"RENUMBERED":      "LOCAL-001 is not merged yet. It was renumbered.",
	} {
		f.answers["merge run"] = map[string]any{"status": status, "pull_request": "https://example.test/pull/7", "reason": "It was renumbered."}
		if r := f.do(ticket, "merge", "--by", "Dana Smith"); !r.Done || !strings.Contains(r.Now, want) {
			t.Errorf("%s: %s", status, r.Now)
		}
	}
	f.answers["merge run"] = map[string]any{"status": "TESTS_FAILED_OUTSIDE", "reason": "Tests outside failed twice."}
	if r := f.do(ticket, "merge", "--by", "Dana Smith"); r.Supervisor != "none" || !strings.Contains(r.Now, "LOCAL-001 is not merged: Tests outside failed twice.") {
		t.Error(r.Now)
	}
	delete(f.answers, "merge run")
	f.refuse["merge run"] = refusal.New("sent-back", "The merged result fails its tests; the builder revises it.")
	if r := f.do(ticket, "merge", "--by", "Dana Smith"); !r.Done || !strings.Contains(r.Now, "LOCAL-001 is not merged yet: The merged result fails its tests") {
		t.Error(r.Now)
	}
}

func TestReplanAndSetTestCommand(t *testing.T) {
	f := newFx(t)
	f.cell(ticket, map[string]any{"stage": "building"})
	f.write(ticket, "build.json", map[string]any{"tasks": []any{map[string]any{"id": "T01", "status": "pending"}}, "loop": 0})
	f.lifecycle(ticket, map[string]any{"type": "gate.evaluated", "station": "build", "data": map[string]any{"gate": "build.next", "outcome": "refuse", "reason_code": "no-test-command"}})
	var l Listing
	f.p.Mach("decide", ticket).OK().Into(&l)
	var offered []string
	for _, o := range l.Tickets[0].Options {
		offered = append(offered, o.Key)
	}
	if !slices.Equal(offered, []string{"set-test-command", "run", "replan", "park"}) {
		t.Fatal(offered)
	}
	f.refusedDo("needs-test-command", ticket, "set-test-command", "--by", "Dana Smith", "--reason", "The project runs unittest.")
	f.do(ticket, "set-test-command", "--by", "Dana Smith", "--test-cmd", "python3 -m unittest", "--reason", "The project runs unittest.", "--via", "floor")
	if !slices.Equal(f.calls[len(f.calls)-1], []string{"build", "set-commands", ticket, "--test-cmd=python3 -m unittest", "--reason=The project runs unittest.",
		"--by=Dana Smith", "--via=floor"}) {
		t.Error(f.calls)
	}
	f.do(ticket, "replan", "--by", "Dana Smith", "--reason", "The plan splits the wrong way.", "--via", "floor")
	if !slices.Equal(f.calls[len(f.calls)-1], []string{"intent", "replan", ticket, "--reason=The plan splits the wrong way.", "--by=Dana Smith", "--via=floor"}) {
		t.Error(f.calls)
	}
}

func TestCarryingOnFailsSoftlyAfterTheDecisionIsRecorded(t *testing.T) {
	f := newFx(t)
	f.awaiting(1)
	f.n.CarryOn = func(*cli.Call, string, bool) (*Going, error) {
		return nil, errorString("Claude Code is not on the PATH.")
	}
	f.rebuild()
	r := f.do(ticket, "approve", "--by", "Dana Smith")
	if !r.Done || r.Supervisor != "none" || explain.Val(r.WhyNot) != "Claude Code is not on the PATH." ||
		r.Now != "Dana Smith's approval of LOCAL-001 is recorded. Claude Code is not on the PATH. /mach LOCAL-001 in Claude Code carries it on: it merges or waits, as the project's merge settings say." {
		t.Errorf("%+v", r)
	}
}

type errorString string

func (e errorString) Error() string { return string(e) }

func (f *fx) escalated() {
	f.cell(ticket, map[string]any{"stage": "blocked"})
	f.write(ticket, "build.json", map[string]any{"loop": 2, "tasks": []any{map[string]any{"id": "T01", "status": "done", "commit": "abc"}}})
	f.write(ticket, "review/decision.json", map[string]any{"outcome": "ESCALATE", "round": 3})
}

func TestCarryOnWithGuidanceRunsTheBuildStationAndHandsItToTheFactory(t *testing.T) {
	f := newFx(t)
	f.escalated()
	f.answers["build carry-on"] = map[string]any{"round": 4}
	f.going = &Going{Supervisor: "started", Lifetime: explain.Ptr("session")}
	r := f.do(ticket, "carry-on", "--by", "Dana Smith", "--guidance", "Name the field in the error.")
	if !slices.Equal(f.calls[0], []string{"build", "carry-on", ticket, "--by=Dana Smith", "--via=terminal", "--guidance=Name the field in the error."}) ||
		!slices.Equal(f.calls[1], []string{"ticket", "update", ticket, "--state=in_progress", "--remove-label=blocked-requires-sme"}) {
		t.Fatal(f.calls)
	}
	if r.Now != "Dana Smith carried LOCAL-001 on: round 4, on the same branch, with the last findings and their guidance. The Factory carries it on while Claude Code is open: the builder revises it, then verification and review run again." {
		t.Error(r.Now)
	}
	long := strings.Repeat("x", 4001)
	f.refusedDo("guidance-too-long", ticket, "carry-on", "--by", "Dana Smith", "--guidance", long)
}

// Abandon is never offered; a person who asks for it in their own words still has it carried out, where 0.38.1
// offered it, through cleanup's plan and run.
func TestAbandonShowsCleanupsPlanRunsItAndClosesTheTicket(t *testing.T) {
	f := newFx(t)
	f.escalated()
	if item := f.one(); slices.Contains(keys(item), "abandon") {
		t.Fatalf("abandon is offered: %v", keys(item))
	}
	f.answers["cleanup plan"] = map[string]any{"allowed": true, "would": []string{"remove the folder"}}
	f.answers["cleanup run"] = map[string]any{"status": "ABANDONED"}
	r := f.do(ticket, "abandon", "--by", "Dana Smith", "--reason", "Not needed.")
	if !slices.Equal(f.calls[0], []string{"cleanup", "plan", ticket, "--abandon=Not needed."}) || !slices.Equal(f.calls[1], []string{"cleanup", "run", ticket, "--abandon=Not needed."}) ||
		!slices.Equal(f.calls[2], []string{"ticket", "update", ticket, "--state=closed", "--label=abandoned", "--comment=Not needed."}) {
		t.Fatal(f.calls)
	}
	if r.Now != "LOCAL-001 is abandoned: its work is deleted from this machine." || r.Supervisor != "none" {
		t.Errorf("%+v", r)
	}
	f.answers["cleanup plan"] = map[string]any{"allowed": false, "refusals": []string{"Its branch has unpushed work"}}
	if msg := f.refusedDo("abandon-refused", ticket, "abandon", "--by", "Dana Smith", "--reason", "x"); !strings.Contains(msg, "will not abandon LOCAL-001 now") {
		t.Error(msg)
	}
	// A slice from Product Studio stays open on its issue.
	f.cell(ticket, map[string]any{"stage": "blocked", "product": map[string]any{"slice_id": "SLICE-001", "issue": map[string]any{"number": 7}}})
	f.answers["cleanup plan"] = map[string]any{"allowed": true}
	f.calls = nil
	if r := f.do(ticket, "abandon", "--by", "Dana Smith", "--reason", "x"); r.Ticket == nil || r.Ticket.Updated || len(f.calls) != 2 {
		t.Errorf("%+v %v", r.Ticket, f.calls)
	}
	// Where 0.38.1 did not offer it either (a copy whose work is already on main is closed out), it is not on offer.
	g := newFx(t)
	g.cell(ticket, map[string]any{"stage": "merged", "merged": map[string]any{"already_on_main": true}})
	g.steps[ticket] = explain.Step{Stage: explain.Ptr("merged"), Action: "cleanup"}
	g.refusedDo("not-on-offer", ticket, "abandon", "--by", "Dana Smith", "--reason", "x")
	if len(g.calls) != 0 {
		t.Errorf("a station ran: %v", g.calls)
	}
}

func TestADecisionThatMovesAStoppedTicketLiftsTheFactorysHold(t *testing.T) {
	f := newFx(t)
	f.cell(ticket, map[string]any{"stage": "building"})
	f.p.Record(".factory/intake/ledger.json", map[string]any{"supervisor": map[string]any{"parked": map[string]any{ticket: map[string]any{"reason": "No progress."}}}})
	r := f.do(ticket, "retry", "--by", "Dana Smith")
	if !r.Unparked || !slices.Equal(f.released, []string{ticket}) || !strings.HasPrefix(r.Now, "LOCAL-001 is released to run again.") {
		t.Errorf("%+v", r)
	}
	f.n.ReleaseHold = nil
	f.rebuild()
	if r := f.do(ticket, "retry", "--by", "Dana Smith"); r.Unparked || !strings.Contains(r.Note, "factory resume --retry LOCAL-001") {
		t.Errorf("a hold that could not be lifted is said, with how: %+v", r)
	}
}

func TestParkAndUnparkGoThroughTheIntentStation(t *testing.T) {
	f := newFx(t)
	f.awaiting(1)
	r := f.do(ticket, "park", "--by", "Dana Smith", "--reason", "Not this week.", "--via", "floor")
	if !slices.Equal(f.calls[0], []string{"intent", "park", ticket, "--by=Dana Smith", "--why=Not this week.", "--via=floor", "--needs=human-approval"}) ||
		r.Supervisor != "none" || !strings.Contains(r.Now, "Dana Smith parked LOCAL-001.") {
		t.Fatalf("%v %+v", f.calls, r)
	}
	f.cell(ticket, map[string]any{"stage": "awaiting-human", "parked": map[string]any{"by": "Dana Smith", "at": "2026-12-04T09:00:00+00:00", "why": "x", "needs": "human-approval"}})
	f.answers["intent unpark"] = map[string]any{"status": "UNPARKED", "was": map[string]any{"needs": "human-approval"}}
	r = f.do(ticket, "unpark", "--by", "Dana Smith")
	if !slices.Equal(f.calls[1], []string{"intent", "unpark", ticket, "--by=Dana Smith", "--via=terminal", "--how=decide"}) ||
		!strings.Contains(r.Now, "It had stopped for a person, so it waits for one again") {
		t.Errorf("%v %s", f.calls, r.Now)
	}
}

func TestAnswersAreWrittenForTheNextGroomingAndOnlyTheirRecordedDigestIsBelieved(t *testing.T) {
	f := newFx(t)
	f.cell(ticket, map[string]any{"stage": "spec-open", "spec_sha256": "abc"})
	f.write(ticket, "spec.md", "## Open questions\n- Which currency?\n- How many retries?\n")
	answers := f.p.Path("answers.json")
	if err := os.WriteFile(answers, []byte(`[{"n": 1, "answer": "Euro"}, {"n": 2, "leave_open": true}]`), 0o644); err != nil {
		t.Fatal(err)
	}
	f.refusedDo("takes-no-reason", ticket, "answers", "--by", "Dana Smith", "--reason", "because", "--answers-file", answers)
	r := f.do(ticket, "answers", "--by", "Dana Smith", "--answers-file", answers)
	if r.AnswersFile != ".factory/local/answers/LOCAL-001.json" || !strings.HasPrefix(r.Now, "Dana Smith's answers to 1 of 2 open questions on LOCAL-001 are recorded.") {
		t.Fatalf("%+v", r)
	}
	info, _ := os.Stat(f.p.Path(r.AnswersFile))
	if info.Mode().Perm() != 0o600 || len(f.ledger) != 1 {
		t.Errorf("private, and its digest recorded: %v %v", info.Mode(), f.ledger)
	}
	if trustedAnswers(f.p.Dir, ticket, "abc") == nil {
		t.Error("the answers written are believed")
	}
	// The answers now wait for grooming: nothing more to decide.
	if l := f.decide(); len(l.Tickets) != 0 {
		t.Error(l.Tickets)
	}
	// A file put there any other way is never believed.
	f.p.Write(r.AnswersFile, `{"spec_sha256": "abc", "answers": []}`)
	if trustedAnswers(f.p.Dir, ticket, "abc") != nil {
		t.Error("a changed file is believed")
	}
	for body, code := range map[string]string{`[{"n": 1, "answer": "Euro"}]`: "answers-missing", `[{"n": 1, "leave_open": true}, {"n": 2, "leave_open": true}]`: "answers-all-open",
		`[{"n": 3, "answer": "x"}]`: "answers-numbering", `{not json`: "answers-not-json"} {
		os.WriteFile(answers, []byte(body), 0o644)
		f.refusedDo(code, ticket, "answers", "--by", "Dana Smith", "--answers-file", answers)
	}
}

func TestADecisionWaitsForAnotherThenIsBusy(t *testing.T) {
	f := newFx(t)
	f.awaiting(1)
	os.MkdirAll(f.p.Path(".factory/local"), 0o700)
	wait := time.Duration(0)
	release, held, err := deciding(t.Context(), f.p.Dir, wait, nil)
	if err != nil || !held {
		t.Fatal(err)
	}
	defer release()
	told := 0
	c := &cli.Call{Context: t.Context(), Project: f.p.Dir, Now: f.p.Now, Env: func(string) string { return "" }}
	r, err := Do(c, &f.n, ticket, "approve", Args{By: "Dana Smith", Via: "floor", LockWait: &wait, OnWait: func() { told++ }})
	if err != nil || !r.Busy || r.Done || r.Now != "Recording after another decision finishes." || told != 1 || len(f.calls) != 0 {
		t.Errorf("%v %+v told %d", err, r, told)
	}
}

func TestTakeItOver(t *testing.T) {
	f := newFx(t)
	f.cell(ticket, map[string]any{"stage": "building"})
	f.write(ticket, "claim.json", map[string]any{"step": "build", "stage": "building", "holder": strings.Repeat("cd", 16), "at": "2026-12-04T08:58:00+00:00"})
	f.going = &Going{Supervisor: "woken"}
	r := f.do(ticket, "take-over", "--by", "Dana Smith", "--via", "floor")
	if !r.TookOver.Taken || r.Supervisor != "woken" || !strings.HasPrefix(r.Now, "Dana Smith took over LOCAL-001's build step. Another worker had been handed") {
		t.Errorf("from the floor the Factory carries it on: %+v", r)
	}
	r = f.do(ticket, "take-over", "--by", "Dana Smith")
	if r.Supervisor != "none" || !strings.Contains(r.Now, "/mach LOCAL-001 in Claude Code carries it on: it goes on from where the other worker left it.") {
		t.Errorf("from the terminal it is left for the person: %s", r.Now)
	}
	r = f.do(ticket, "wait", "--by", "Dana Smith")
	if r.Now != "Nothing changed: the other worker carries on with LOCAL-001." {
		t.Error(r.Now)
	}
	f.n.TakeOver = nil
	f.rebuild()
	f.refusedDo("cannot-take-over", ticket, "take-over", "--by", "Dana Smith")
}

func TestReleasingAClaimedTicketToTheFactoryTakesTheStepOver(t *testing.T) {
	f := newFx(t)
	f.escalated()
	f.write(ticket, "claim.json", map[string]any{"step": "revise", "stage": "blocked", "holder": strings.Repeat("ef", 16), "at": "2026-12-04T08:58:00+00:00"})
	r := f.do(ticket, "carry-on", "--by", "Dana Smith")
	if !slices.Equal(f.tookOff, []string{ticket}) || !strings.Contains(r.Now, "Dana Smith took over its build step.") || len(r.Warnings) != 1 {
		t.Errorf("%+v", r)
	}
}

func TestTheResultsShapeForTheFactoryFloor(t *testing.T) {
	f := newFx(t)
	f.awaiting(1)
	// A refusal is one JSON object with its code, exit 1.
	ran := f.p.Mach("decide", "do", ticket, "merge", "--by", "Dana Smith", "--via", "floor")
	if ran.Code != 1 || !strings.Contains(ran.Stdout, `"refused"`) || !strings.Contains(ran.Stdout, `"code": "not-on-offer"`) {
		t.Errorf("%d %s", ran.Code, ran.Stdout)
	}
	ran = f.p.Mach("decide", "do", ticket, "approve", "--by", "Dana Smith", "--via", "floor").OK()
	for _, field := range []string{`"ticket_id"`, `"option"`, `"done": true`, `"now"`, `"supervisor"`, `"why_not"`, `"unparked"`, `"warnings"`} {
		if !strings.Contains(ran.Stdout, field) {
			t.Errorf("missing %s in %s", field, ran.Stdout)
		}
	}
	// Bad arguments are a usage error, exit 2.
	if ran := f.p.Mach("decide", "do", ticket, "approve", "--via", "elsewhere", "--by", "Dana Smith"); ran.Code != 2 {
		t.Errorf("exit %d", ran.Code)
	}
	if ran := f.p.Mach("decide", "--by", "Dana Smith"); ran.Code != 2 {
		t.Errorf("--by is for decide do: exit %d", ran.Code)
	}
	f.p.Env["MACH_EXECUTION_ID"] = "ex-1"
	f.refusedDo("unattended", ticket, "approve", "--by", "Dana Smith")
}

func TestEveryOptionSaysWhetherItIsCarriedOutWhatItNeedsAndWhetherToConfirm(t *testing.T) {
	t.Parallel()
	options := []Option{{Key: "approve"}, {Key: "set-test-command", Route: explain.Ptr("build set-commands X")}, {Key: "set-test-command", Route: explain.Ptr("build start X")},
		{Key: "exception"}, {Key: "accept"}, {Key: "run"}, {Key: "after-release"}, {Key: "carry-on"}, {Key: "interview"}}
	mark(options, "stopped", true)
	want := []struct {
		do, confirm, takesOver bool
		needs                  []string
	}{{true, true, false, []string{}}, {true, false, true, []string{"test_cmd"}}, {false, false, false, []string{"test_cmd"}}, {false, false, false, []string{}},
		{false, false, false, []string{}}, {false, false, false, []string{}}, {true, true, false, []string{"checks"}}, {true, false, true, []string{}}, {false, false, false, []string{}}}
	for i, o := range options {
		w := want[i]
		if o.Do != w.do || o.Confirm != w.confirm || o.TakesOver != w.takesOver || !slices.Equal(o.Needs, w.needs) {
			t.Errorf("%s: %+v", o.Key, o)
		}
	}
}
