package joined_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/v2"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"mach/internal/testkit"
	"mach/internal/work"
)

// Every option a person has, from the Factory Floor: for each situation that waits for a person, `decide --json` lists
// the options 0.38.1 lists (skills/run/scripts/decide.py, as the owner amended it: abandon is never offered), and
// `decide do <ticket> <option> --via=floor` carries each one out through the real station, as the Floor runs it
// (apps/observer/internal/act Decision.Argv). After each, the ticket's records hold what the station records.

// f2Plan is the 0.38.1 sample plan (tests/test_build.py PLAN) for a High-risk ticket that proposes its own decision
// record, ADR-0001, beside the baseline.
const f2Plan = "# Plan: SLICE-001: Invite a teammate by email\n\n- **App type:** library\n- **Risk tier:** High\n" +
	"- **Contracts:** None. This sample changes no boundary.\n- **ADRs:** ADR-0000, ADR-0001\n\n## Contracts\n\n- None.\n\n## Tasks\n\n" +
	"- [ ] T01 [test] Table-driven test of rules R1 to R5 — `tests/test_invite.py` (FR-01, FR-02, FR-03, FR-04, FR-05, FR-07, INV-01, INV-02, INV-04)\n" +
	"- [ ] T02 [impl] Invitation service — `app/invite.py` (FR-01, FR-02)\n" +
	"- [ ] T03 [test] Scenarios (AC-01, AC-02, AC-03, FR-06, FR-08, FR-09, INV-03)\n" +
	"- [ ] T04 [impl] Failure handling (FR-06, FR-08)\n" +
	"- [ ] T05 [docs] Describe invitations in the README (FR-01)\n\n" +
	"## File touch map\n\n| File | Change | Tasks |\n|------|--------|-------|\n| `tests/test_invite.py` | create | T01 |\n" +
	"| `app/invite.py` | create | T02, T04 |\n| `tests/test_scenarios.py` | create | T03 |\n| `README.md` | modify | T05 |\n\n" +
	"## Engineering decisions\n\n- None.\n"

// f2Listed checks the options decide lists for a ticket: exactly want, in order, abandon never among them, and each
// option complete for the Floor (a label of one to five words, a sentence, needs and takes never null).
func f2Listed(t *testing.T, item f2Item, state string, want ...string) {
	t.Helper()
	if item.State != state || !slices.Equal(f2Keys(item), want) {
		t.Fatalf("decide lists %s %v; want %s %v", item.State, f2Keys(item), state, want)
	}
	for _, o := range item.Options {
		if n := len(strings.Fields(o.Label)); n < 1 || n > 5 || !strings.HasSuffix(o.Does, ".") || o.Needs == nil || o.Takes == nil {
			t.Errorf("%s: %+v", state, o)
		}
	}
	if item.DecideCommand != "/mach decide "+ticketID || item.Warnings == nil || item.ShowFirst == nil {
		t.Errorf("%s: %+v", state, item)
	}
}

// f2NotWaiting: decide no longer lists the ticket as waiting for a person.
func f2NotWaiting(t *testing.T, p *testkit.Project) {
	t.Helper()
	var l f2Listing
	p.Mach("decide").OK().Into(&l)
	for _, item := range append(l.Tickets, l.Parked...) {
		if item.TicketID == ticketID {
			t.Errorf("%s still waits for a person: %s %v", ticketID, item.State, f2Keys(item))
		}
	}
}

func f2Cell(t *testing.T, p *testkit.Project) map[string]any {
	t.Helper()
	return f2JSON(t, p, ".factory/worktrees/"+ticketID+"/cell.json")
}

// f2SetCell changes fields of cell.json as 0.38.1's tests did (no command makes a ticket High risk after the fact).
func f2SetCell(t *testing.T, p *testkit.Project, changes map[string]any) {
	t.Helper()
	m := f2Cell(t, p)
	for k, v := range changes {
		m[k] = v
	}
	p.Record(".factory/worktrees/"+ticketID+"/cell.json", m)
}

// f2Config writes .factory/config.json with changes merged into what the fixture has.
func f2Config(t *testing.T, p *testkit.Project, section string, changes map[string]any) {
	t.Helper()
	m := map[string]any{}
	if p.Exists(".factory/config.json") {
		m = f2JSON(t, p, ".factory/config.json")
	}
	s, _ := m[section].(map[string]any)
	if s == nil {
		s = map[string]any{}
	}
	for k, v := range changes {
		s[k] = v
	}
	m[section] = s
	p.Record(".factory/config.json", m)
}

// f2Parked checks the ticket is parked by Dana Smith from the Floor, with the reason, its stage kept.
func f2Parked(t *testing.T, p *testkit.Project, stage work.Stage) {
	t.Helper()
	c := cellOf(t, p, ticketID)
	if !c.IsParked() || c.Stage != stage {
		t.Fatalf("not parked: stage %s", c.Stage)
	}
	parked, _ := f2Cell(t, p)["parked"].(map[string]any)
	if parked["by"] != "Dana Smith" || parked["why"] != "Not this week." || parked["via"] != "floor" {
		t.Errorf("cell.json parked: %v", parked)
	}
	if item := f2Decide(t, p, ticketID); item.State != "parked" || !slices.Equal(f2Keys(item), []string{"unpark"}) {
		t.Errorf("a parked ticket: %s %v", item.State, f2Keys(item))
	}
}

// f2Abandoned: abandon is never offered, yet a person who asks for it in their own words has it carried out through
// cleanup (the run skill's `abandon <ticket> "<why>"` row): the ticket's work is deleted from this machine.
func f2Abandoned(t *testing.T, p *testkit.Project) {
	t.Helper()
	d := f2Do(t, p, ticketID, "abandon", "--reason=The team dropped this slice.")
	if d.Station == nil || d.Station.Name != "cleanup" || d.Station.Answer["status"] == nil {
		t.Fatalf("%+v", d)
	}
	if p.Exists(".factory/worktrees/" + ticketID) {
		t.Error("the ticket's folder is still there")
	}
	if branches := p.Git("branch", "--list", "feature/"+ticketID); strings.TrimSpace(branches) != "" {
		t.Errorf("its branch is still there: %s", branches)
	}
	f2NotWaiting(t, p)
}

// A High-risk ticket the panel approved waits for a person's approval: approve, send back or park it.
func TestF2AwaitingHumanEveryOption(t *testing.T) {
	t.Parallel()
	listed := func(t *testing.T) *testkit.Project {
		p, _ := f2Project(t, "awaiting-human")
		item := f2Decide(t, p, ticketID)
		f2Listed(t, item, "approval", "approve", "send-back", "amend", "park")
		if o := f2OptionOf(t, item, "approve"); !o.Do || !o.Confirm || o.NeedsReason {
			t.Errorf("approve: %+v", o)
		}
		if o := f2OptionOf(t, item, "send-back"); !o.Do || !o.NeedsReason {
			t.Errorf("send-back: %+v", o)
		}
		if !slices.Equal(item.ShowFirst, []string{".factory/worktrees/LOCAL-001/review/round-1/findings.md"}) {
			t.Errorf("show first: %v", item.ShowFirst)
		}
		return p
	}
	t.Run("approve", func(t *testing.T) {
		t.Parallel()
		p := listed(t)
		d := f2Do(t, p, ticketID, "approve")
		if d.Station == nil || d.Station.Name != "review" || d.Station.Answer["outcome"] != "APPROVED" {
			t.Fatalf("%+v", d)
		}
		approval, _ := f2JSON(t, p, ".factory/worktrees/LOCAL-001/review/decision.json")["human_approval"].(map[string]any)
		if approval["by"] != "Dana Smith" || approval["recorded_by"] != "a person, in the Factory Floor" || cellOf(t, p, ticketID).Stage != work.Approved {
			t.Errorf("human_approval %v, stage %s", approval, cellOf(t, p, ticketID).Stage)
		}
	})
	t.Run("send-back", func(t *testing.T) {
		t.Parallel()
		p := listed(t)
		p.Mach("decide", "do", ticketID, "send-back", "--by=Dana Smith", "--via=floor").Refused("needs-reason")
		d := f2Do(t, p, ticketID, "send-back", "--reason=Check the seat count again.")
		if d.Station == nil || d.Station.Name != "review" {
			t.Fatalf("%+v", d)
		}
		sent, _ := f2JSON(t, p, ".factory/worktrees/LOCAL-001/review/decision.json")["human_send_back"].(map[string]any)
		if sent["by"] != "Dana Smith" || !strings.Contains(flat(sent), "Check the seat count again.") {
			t.Errorf("human_send_back: %v", sent)
		}
		if stage := cellOf(t, p, ticketID).Stage; stage == work.AwaitingHuman || stage == work.Approved {
			t.Errorf("stage %s", stage)
		}
		f2NotWaiting(t, p)
	})
	t.Run("park", func(t *testing.T) {
		t.Parallel()
		p := listed(t)
		f2Do(t, p, ticketID, "park", "--reason=Not this week.")
		f2Parked(t, p, work.AwaitingHuman)
	})
	t.Run("abandon, never offered", func(t *testing.T) {
		t.Parallel()
		f2Abandoned(t, listed(t))
	})
}

// A ticket stopped after its last round: carry it on with a fix (recommended, first) or park it.
func TestF2StoppedEveryOption(t *testing.T) {
	t.Parallel()
	listed := func(t *testing.T) *testkit.Project {
		p, _ := f2Project(t, "stopped")
		item := f2Decide(t, p, ticketID)
		f2Listed(t, item, "escalated", "carry-on", "amend", "park")
		if o := f2OptionOf(t, item, "carry-on"); !o.Do || !o.Recommended || !slices.Equal(o.Takes, []string{"guidance"}) || o.NeedsReason {
			t.Errorf("carry-on: %+v", o)
		}
		return p
	}
	t.Run("carry-on", func(t *testing.T) {
		t.Parallel()
		p := listed(t)
		d := f2Do(t, p, ticketID, "carry-on", "--guidance=Keep the queue in R2 as the reviewers asked.")
		if d.Station == nil || d.Station.Name != "build" || d.Station.Answer["status"] != "CARRIED_ON" {
			t.Fatalf("%+v", d)
		}
		c := cellOf(t, p, ticketID)
		if c.Stage != work.Built {
			t.Errorf("stage %s", c.Stage)
		}
		f2CarriedOn(t, p, "floor", "Keep the queue in R2 as the reviewers asked.")
		f2NotWaiting(t, p)
	})
	t.Run("park", func(t *testing.T) {
		t.Parallel()
		p := listed(t)
		f2Do(t, p, ticketID, "park", "--reason=Not this week.")
		f2Parked(t, p, work.Blocked)
	})
	t.Run("abandon, never offered", func(t *testing.T) {
		t.Parallel()
		f2Abandoned(t, listed(t))
	})
}

// f2CarriedOn: rounds.json records the person's carry-on, from where it was made, with their guidance in its own file.
func f2CarriedOn(t *testing.T, p *testkit.Project, via, guidance string) {
	t.Helper()
	var rounds work.Allowance
	if err := json.Unmarshal([]byte(p.Read(".factory/worktrees/LOCAL-001/rounds.json")), &rounds); err != nil {
		t.Fatal(err)
	}
	if len(rounds.CarriedOn) == 0 {
		t.Fatal("rounds.json records no carry-on")
	}
	last := rounds.CarriedOn[len(rounds.CarriedOn)-1]
	if last.By != "Dana Smith" || last.Via != via || last.Why != "person-decision" {
		t.Errorf("rounds.json carried_on: %+v", last)
	}
	switch {
	case guidance == "" && last.Guidance != nil:
		t.Errorf("guidance recorded: %v", *last.Guidance)
	case guidance != "" && (last.Guidance == nil || !strings.Contains(p.Read(filepath.Join(".factory/worktrees/LOCAL-001", *last.Guidance)), guidance)):
		t.Errorf("the guidance is not recorded: %+v", last)
	}
}

// A parked ticket is listed apart and offers only Unpark; unparked, it is back building where it was.
func TestF2ParkedUnparks(t *testing.T) {
	t.Parallel()
	p, _ := f2Project(t, "parked")
	item := f2Decide(t, p, ticketID)
	f2Listed(t, item, "parked", "unpark")
	d := f2Do(t, p, ticketID, "unpark")
	if d.Station == nil || d.Station.Name != "intent" {
		t.Fatalf("%+v", d)
	}
	c := cellOf(t, p, ticketID)
	if c.IsParked() || c.Stage != work.Building || len(c.Parkings) == 0 || c.Parkings[len(c.Parkings)-1].Unparked == nil {
		t.Fatalf("after unpark: parked %v, stage %s", c.IsParked(), c.Stage)
	}
	f2NotWaiting(t, p)
}

// An approved ticket whose settings keep the merge for a person: merge it, or park it.
func TestF2ApprovedWithAManualMerge(t *testing.T) {
	t.Parallel()
	p, _ := f2Project(t, "approved")
	f2Config(t, p, "merge", map[string]any{"mode": "manual"})
	item := f2Decide(t, p, ticketID)
	f2Listed(t, item, "merge", "merge", "park")
	if o := f2OptionOf(t, item, "merge"); !o.Do || !o.Confirm {
		t.Errorf("merge: %+v", o)
	}
	d := f2Do(t, p, ticketID, "merge")
	if d.Station == nil || d.Station.Name != "merge" || d.Station.Answer["status"] != "MERGED" {
		t.Fatalf("%+v", d)
	}
	if c := cellOf(t, p, ticketID); c.Stage != work.Merged {
		t.Fatalf("stage %s", c.Stage)
	}
	merged, _ := f2Cell(t, p)["merged"].(map[string]any)
	if merged["commit"] != strings.TrimSpace(p.Git("rev-parse", "main")) {
		t.Errorf("merged %v is not main", merged)
	}
	f2NotWaiting(t, p)
}

// Review round 1 with a single round allowed: the rejecting votes are tallied and the ticket stops for a person, who
// carries it on with a fix.
func TestF2ARejectingTallyWithNoRoundsLeft(t *testing.T) {
	t.Parallel()
	p, _ := f2Project(t, "review-round-1")
	f2Config(t, p, "review", map[string]any{"max_loops": 1})
	// The fixture's votes, submitted through the review station: architecture and product reject, each with a blocker.
	// A vote is never revised (already-voted).
	p.Mach("review", "submit", ticketID, "--reviewer", "security", "--findings", "/dev/null").Refused("already-voted")
	tally := answerOf(p.Mach("review", "tally", ticketID))
	if tally["outcome"] != "ESCALATE" {
		t.Fatalf("tally: %v", tally)
	}
	item := f2Decide(t, p, ticketID)
	f2Listed(t, item, "escalated", "carry-on", "amend", "park")
	d := f2Do(t, p, ticketID, "carry-on")
	if d.Station == nil || d.Station.Answer["status"] != "CARRIED_ON" {
		t.Fatalf("%+v", d)
	}
	if c := cellOf(t, p, ticketID); c.Stage != work.Built {
		t.Errorf("stage %s", c.Stage)
	}
	f2CarriedOn(t, p, "floor", "")
	f2NotWaiting(t, p)
}

// A built ticket whose checks the verifier could not drive: verification's NEEDS_PERSON. Carry it on with a fix, mark
// the checks proven after release, verify again, or park it.
func TestF2AVerificationThatNeedsAPerson(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	listed := func(t *testing.T) *testkit.Project {
		p, _ := f2Project(t, "built")
		p.Mach("verify", "start", ticketID).OK()
		p.Mach("verify", "cannot-drive", ticketID, "--why", "The sign-in service was not set up here.", "--tried", "Started the app",
			"--tried", "Called the API").OK()
		if v := answerOf(p.Mach("verify", "finish", ticketID)); v["status"] != "NEEDS_PERSON" {
			t.Fatalf("verify finish: %v", v)
		}
		item := f2Decide(t, p, ticketID)
		f2Listed(t, item, "escalated", "carry-on", "after-release", "verify-again", "park")
		if o := f2OptionOf(t, item, "after-release"); !o.Do || !o.Confirm || !slices.Equal(o.Needs, []string{"checks"}) || !o.NeedsReason {
			t.Errorf("after-release: %+v", o)
		}
		return p
	}
	verdict := func(p *testkit.Project) string {
		s, _ := f2JSON(t, p, ".factory/worktrees/LOCAL-001/evidence/summary.json")["status"].(string)
		return s
	}
	t.Run("carry-on", func(t *testing.T) {
		t.Parallel()
		p := listed(t)
		d := f2Do(t, p, ticketID, "carry-on", "--guidance=Name each check in a test.")
		if d.Station == nil || d.Station.Answer["status"] != "CARRIED_ON" {
			t.Fatalf("%+v", d)
		}
		if c := cellOf(t, p, ticketID); c.Stage != work.Built {
			t.Errorf("stage %s", c.Stage)
		}
		f2CarriedOn(t, p, "floor", "Name each check in a test.")
		f2NotWaiting(t, p)
	})
	t.Run("after-release", func(t *testing.T) {
		t.Parallel()
		p := listed(t)
		args := []string{"--reason=Only the live sign-in service shows these."}
		for _, c := range checks {
			args = append(args, "--check="+c)
		}
		d := f2Do(t, p, ticketID, "after-release", args...)
		if d.Station == nil || d.Station.Name != "verify" || d.Station.Answer["status"] != "PASS" {
			t.Fatalf("%+v", d)
		}
		if verdict(p) != "PASS" || cellOf(t, p, ticketID).Stage != work.Verified {
			t.Errorf("verdict %s, stage %s", verdict(p), cellOf(t, p, ticketID).Stage)
		}
		if after := f2Cell(t, p)["proven_after_release"]; !strings.Contains(flat(after), "Dana Smith") || !strings.Contains(flat(after), "AC-01") {
			t.Errorf("cell.json proven_after_release: %v", after)
		}
		f2NotWaiting(t, p)
	})
	t.Run("verify-again", func(t *testing.T) {
		t.Parallel()
		p := listed(t)
		d := f2Do(t, p, ticketID, "verify-again")
		if d.Station == nil || d.Station.Name != "verify" {
			t.Fatalf("%+v", d)
		}
		if c := cellOf(t, p, ticketID); c.Stage != work.Built {
			t.Errorf("stage %s", c.Stage)
		}
		f2NotWaiting(t, p)
	})
}

// A High-risk ticket whose plan proposes its own decision record waits for a person to accept it: accept it, plan it
// again, or park it.
func TestF2AHighRiskTicketWaitingOnItsOwnADR(t *testing.T) {
	t.Parallel()
	listed := func(t *testing.T) *testkit.Project {
		p, _ := f2Project(t, "groomed")
		drafted := answerOf(p.Mach("intent", "adr-draft", ticketID, "--title", "Store invitations in SQLite", "--applies-to", "path:app/**"))
		path, _ := drafted["path"].(string)
		text, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		filled := regexp.MustCompile(`<!--[^>]*-->`).ReplaceAllString(string(text), "Filled in by the contract engineer.")
		if err := os.WriteFile(path, []byte(filled), 0o644); err != nil {
			t.Fatal(err)
		}
		f2SetCell(t, p, map[string]any{"risk": "High"})
		p.Write(".factory/worktrees/LOCAL-001/plan.md", f2Plan)
		p.Mach("intent", "check-plan", ticketID).OK()
		item := f2Decide(t, p, ticketID)
		f2Listed(t, item, "adr-acceptance", "accept", "replan", "amend", "park")
		if o := f2OptionOf(t, item, "accept"); !o.Do || o.NeedsReason {
			t.Errorf("accept: %+v", o)
		}
		return p
	}
	t.Run("accept", func(t *testing.T) {
		t.Parallel()
		p := listed(t)
		d := f2Do(t, p, ticketID, "accept")
		if d.Station == nil || d.Station.Name != "intent" || d.Station.Answer["status"] != "ACCEPTED" {
			t.Fatalf("%+v", d)
		}
		c := cellOf(t, p, ticketID)
		if len(c.ADRAcceptances) != 1 || c.ADRAcceptances[0].ID != "ADR-0001" || c.ADRAcceptances[0].By != "Dana Smith" {
			t.Errorf("cell.json adr_acceptances: %+v", c.ADRAcceptances)
		}
		file := filepath.Join(".factory/worktrees/LOCAL-001/repo", "docs/adr/0001-store-invitations-in-sqlite.md")
		if !strings.Contains(p.Read(file), "status: accepted") {
			t.Errorf("the ADR on the ticket's branch:\n%s", p.Read(file))
		}
		if log := p.GitIn(p.Path(".factory/worktrees/LOCAL-001/repo"), "log", "-1", "--format=%s"); !strings.Contains(log, "accepted by Dana Smith") {
			t.Errorf("the acceptance is not committed on the ticket's branch: %s", log)
		}
		f2NotWaiting(t, p)
	})
	t.Run("replan", func(t *testing.T) {
		t.Parallel()
		p := listed(t)
		d := f2Do(t, p, ticketID, "replan", "--reason=Plan it without a database.")
		if d.Station == nil || d.Station.Name != "intent" {
			t.Fatalf("%+v", d)
		}
		if c := cellOf(t, p, ticketID); c.Stage != work.SpecReady {
			t.Errorf("stage %s", c.Stage)
		}
	})
}

// A spec with open questions waits for the product owner's answers: the interview continues in a conversation (the
// Floor shows the command), or the answers are written; the answers file is recorded with its digest in the intake
// ledger, and the next grooming folds them in.
func TestF2OpenQuestionsAreAnswered(t *testing.T) {
	t.Parallel()
	p, _ := f2Project(t, "groomed")
	spec := p.Read(".factory/worktrees/LOCAL-001/spec.md")
	p.Write(".factory/worktrees/LOCAL-001/spec.md", spec+"\n## Open questions\n\n- Should an invitation expire sooner than 7 days?\n"+
		"- Does a suspended admin still see the Members page?\n")
	f2SetCell(t, p, map[string]any{"stage": "spec-open"})
	item := f2Decide(t, p, ticketID)
	f2Listed(t, item, "answers", "interview", "answers", "park")
	if o := f2OptionOf(t, item, "answers"); !o.Do || !slices.Equal(o.Needs, []string{"answers"}) {
		t.Errorf("answers: %+v", o)
	}
	if o := f2OptionOf(t, item, "interview"); o.Do {
		t.Errorf("interview: %+v", o)
	}
	if len(item.Questions) != 2 {
		t.Fatalf("questions: %v", item.Questions)
	}

	var talk f2Done
	p.Mach("decide", "do", ticketID, "interview", "--by=Dana Smith", "--via=floor").OK().Into(&talk)
	if talk.Done || !talk.InConversation || talk.Command != "/mach decide "+ticketID || talk.Why == "" {
		t.Errorf("interview: %+v", talk)
	}

	file := filepath.Join(t.TempDir(), "answers.json")
	data, _ := json.Marshal([]any{map[string]any{"n": 1, "answer": "No: 7 days, as the spec says."}, map[string]any{"n": 2, "leave_open": true}})
	if err := os.WriteFile(file, data, 0o644); err != nil {
		t.Fatal(err)
	}
	d := f2Do(t, p, ticketID, "answers", "--answers-file="+file)
	if d.AnswersFile == "" {
		t.Fatalf("%+v", d)
	}
	written, err := os.ReadFile(p.Path(d.AnswersFile))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(written), "No: 7 days, as the spec says.") || !strings.Contains(string(written), "Dana Smith") {
		t.Errorf("the answers file:\n%s", written)
	}
	sum := sha256.Sum256(written)
	ledger := f2JSON(t, p, ".factory/intake/ledger.json")
	entry, _ := ledger["decisions"].(map[string]any)["answers"].(map[string]any)[ticketID].(map[string]any)
	if entry["sha256"] != hex.EncodeToString(sum[:]) || entry["by"] != "Dana Smith" || entry["via"] != "floor" {
		t.Errorf("the intake ledger's entry: %v", entry)
	}
	f2NotWaiting(t, p)
	next := answerOf(p.Mach("next", ticketID))
	if !strings.Contains(flat(next), d.AnswersFile) {
		t.Errorf("the next grooming does not read the answers: %v", next)
	}
}

// The contract engineer's question about a Product Studio slice's spec waits for a person: answer it here (recommended,
// by default the answer amends the slice's spec), ask the product manager, or park it.
func TestF2TheContractEngineersQuestion(t *testing.T) {
	t.Parallel()
	const question = "FR-02 says the email goes out within 60 seconds, FR-06 that a slow service is an error: which wins?"
	listed := func(t *testing.T) *testkit.Project {
		p, _ := f2Project(t, "groomed")
		f2SetCell(t, p, map[string]any{"product": map[string]any{"slice_id": "SLICE-001", "revision": 1, "digest": nil, "spec_sha256": nil}})
		p.Mach("intent", "spec-question", ticketID, "--question", question).OK()
		item := f2Decide(t, p, ticketID)
		f2Listed(t, item, "product-answer", "answer", "ask", "park")
		if o := f2OptionOf(t, item, "answer"); !o.Do || !o.NeedsReason || !o.Recommended {
			t.Errorf("answer: %+v", o)
		}
		if o := f2OptionOf(t, item, "ask"); !o.Do || o.NeedsReason || o.Label != "Ask the product manager" {
			t.Errorf("ask: %+v", o)
		}
		return p
	}
	t.Run("answer", func(t *testing.T) {
		t.Parallel()
		p := listed(t)
		d := f2Do(t, p, ticketID, "answer", "--reason=FR-06 wins: say the invitation could not be sent.")
		if d.Station == nil || d.Station.Name != "intent" || d.Station.Answer["status"] != "RECORDED" {
			t.Fatalf("%+v", d)
		}
		c := cellOf(t, p, ticketID)
		if c.SpecQuestion != nil || len(c.SpecAnswers) != 1 || c.SpecAnswers[0].By != "Dana Smith" || c.SpecAnswers[0].Question != question ||
			c.SpecAnswers[0].Answer != "FR-06 wins: say the invitation could not be sent." {
			t.Errorf("cell.json spec_question %v, spec_answers %+v", c.SpecQuestion, c.SpecAnswers)
		}
		if open, _ := f2Cell(t, p)["amendment_open"].(map[string]any); open["by"] != "Dana Smith" {
			t.Errorf("the answer does not amend the slice's spec: %v", open)
		}
		f2NotWaiting(t, p)
	})
	t.Run("ask", func(t *testing.T) {
		t.Parallel()
		p := listed(t)
		f2Do(t, p, ticketID, "ask")
		c := cellOf(t, p, ticketID)
		if c.SpecQuestion == nil || c.SpecQuestion.Ask == nil || c.SpecQuestion.Ask.By != "Dana Smith" {
			t.Fatalf("cell.json spec_question: %+v", c.SpecQuestion)
		}
		// It waits for the product manager now; a person may still answer it here.
		f2Listed(t, f2Decide(t, p, ticketID), "product-answer", "wait", "answer", "park")
	})
}

// A ticket the Factory stopped after its attempts ran out: let the Factory retry it (its hold is lifted in the intake
// ledger), run it here in a conversation, or park it.
func TestF2ATicketTheFactoryStopped(t *testing.T) {
	t.Parallel()
	p, _ := f2Project(t, "building")
	p.Record(".factory/intake/ledger.json", map[string]any{"schema_version": 2, "supervisor": map[string]any{
		"parked":   map[string]any{ticketID: map[string]any{"reason": "It made no progress.", "at": "2026-12-04T08:00:00Z"}},
		"attempts": map[string]any{ticketID: map[string]any{"count": 3, "at": "building@build"}}}}) // as 0.38.1 supervisor.py writes them
	item := f2Decide(t, p, ticketID)
	f2Listed(t, item, "stopped", "retry", "run", "amend", "park")
	if o := f2OptionOf(t, item, "run"); o.Do {
		t.Errorf("run here is carried out in a conversation: %+v", o)
	}

	var talk f2Done
	p.Mach("decide", "do", ticketID, "run", "--by=Dana Smith", "--via=floor").OK().Into(&talk)
	if talk.Done || !talk.InConversation || talk.Command == "" {
		t.Errorf("run: %+v", talk)
	}

	d := f2Do(t, p, ticketID, "retry")
	if d.Unparked == nil || !*d.Unparked {
		t.Fatalf("the hold was not lifted: %+v", d)
	}
	sup, _ := f2JSON(t, p, ".factory/intake/ledger.json")["supervisor"].(map[string]any)
	if parked, _ := sup["parked"].(map[string]any); parked[ticketID] != nil {
		t.Errorf("the intake ledger still holds it: %v", sup)
	}
	if attempts, _ := sup["attempts"].(map[string]any); attempts[ticketID] != nil {
		t.Errorf("its attempts were kept: %v", sup)
	}
	resumed := false
	for _, e := range events(t, p) {
		resumed = resumed || (e.Type == "factory.resumed" && flat(e.Data["retrying"]) == `["LOCAL-001"]`) // as factory resume --retry writes it
	}
	if !resumed {
		t.Error("no factory.resumed event closes the hold")
	}
	f2NotWaiting(t, p)
}
