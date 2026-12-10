package joined_test

import (
	"encoding/json/v2"
	"mach/internal/testkit"
	"slices"
	"strings"
	"testing"
	"time"

	"mach/internal/work"
)

// The whole belt, driven as its two callers drive it: the run skill in a conversation (`mach next <ticket> --holder`,
// skills/run/references/one-ticket.md "One ticket") and the belt workflow (workflows/belt.js, with the mach command lines of
// internal/factory/CALLERS.md section 2). Nothing is stood in for but the agents: a stand-in plays the builder, the
// verifier and each review seat by running the station commands the step's prompt names, and the merge and cleanup
// skills by running their stations; the project's test command is python3 on the sample project's own tests.

// f1StepClaim is the claim a work step carries in the conversation's answer.
type f1StepClaim struct {
	Claim *struct {
		Step   string `json:"step"`
		Holder string `json:"holder"`
	} `json:"claim"`
}

// The run skill takes the planned ticket from build to cleanup: each `next` names one station, claims it for the
// conversation's holder, and the worker's prompt carries that holder; the stations come in the belt's order, and at the
// end the ticket is merged, cleaned up and needs nothing.
func TestWholeBeltAsTheRunSkillDrivesIt(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	p, m, notices := f1Fixture(t, "planned")
	w := f1OnBelt(t, p)
	w.audit()

	holder := "new"
	var stations []string
	var last f1Step
	for i := 0; ; i++ {
		if i > 8 {
			t.Fatalf("not finished after %d steps: %v", i, stations)
		}
		ran := p.Mach("next", ticketID, "--holder", holder).OK()
		var s f1Step
		var claim f1StepClaim
		ran.Into(&s).Into(&claim)
		if s.Digest == nil || s.TicketID != ticketID {
			t.Fatalf("not the conversation's answer: %s", ran.Stdout)
		}
		if holder == "new" {
			if !work.ValidHolder(s.Holder) {
				t.Fatalf("--holder new made no holder: %s", ran.Stdout)
			}
			holder = s.Holder
		} else if s.Holder != "" && s.Holder != holder {
			t.Fatalf("a later next gave another holder %s, not %s", s.Holder, holder)
		}
		last = s
		if s.Stop {
			break
		}
		// The step is claimed for this conversation's holder, and the worker is told to pass it on.
		if claim.Claim == nil || claim.Claim.Holder != holder || claim.Claim.Step != s.Action {
			t.Fatalf("the %s step is not claimed for %s: %s", s.Action, holder, ran.Stdout)
		}
		if s.Prompt != nil && f1PromptHolder(t, *s.Prompt) != holder {
			t.Fatalf("the %s prompt names another holder:\n%s", s.Action, *s.Prompt)
		}
		if len(stations) > 0 && stations[len(stations)-1] == s.Action {
			t.Fatalf("the %s station came twice in a row (rule 7: the worker is not getting through)", s.Action)
		}
		stations = append(stations, s.Action)
		switch s.Action {
		case "build":
			if f1Deref(s.AgentType) != "mach-builder" || s.Prompt == nil {
				t.Fatalf("build: %s", ran.Stdout)
			}
			w.builder(*s.Prompt)
		case "verify":
			if f1Deref(s.AgentType) != "mach-verifier" || s.Prompt == nil {
				t.Fatalf("verify: %s", ran.Stdout)
			}
			w.verifier(*s.Prompt)
		case "review":
			// The conversation chairs: review-start names the seats, each starts on its prompt, then review-tally.
			var started struct {
				Round int      `json:"round"`
				Seats []f1Seat `json:"seats"`
			}
			p.Mach("review-start", ticketID).OK().Into(&started)
			if started.Round != 1 {
				t.Fatalf("review-start: %+v", started)
			}
			w.panel(started.Seats)
		case "merge", "cleanup":
			w.skill(s.Action, f1Deref(s.Prompt))
		default:
			t.Fatalf("an unexpected step %q: %s", s.Action, ran.Stdout)
		}
	}
	if want := []string{"build", "verify", "review", "merge", "cleanup"}; !slices.Equal(stations, want) {
		t.Errorf("stations %v, want %v", stations, want)
	}
	if last.Action != "stop" || f1Deref(last.Needs) != "nothing" || !strings.Contains(last.Reason, "finished") {
		t.Errorf("the last next: %+v", last)
	}
	f1Finished(t, w, "T01 red", "T02 green", "T03 red", "T04 green", "T05 done")
	if notices.sent() != 0 || len(m.launched) != 0 {
		t.Errorf("%d notices sent, %v launched, for a ticket that never waited for a person", notices.sent(), m.launched)
	}
}

// The belt workflow runs the same ticket headless: where, preflight (the audit missing, so it is run once), schedule,
// then next --headless --belt --seat --holder until it stops, each step done as belt.js does it. One builder ends with
// no answer: interrupted records it, --wait says when to start again, and the same step is asked for again.
func TestWholeBeltAsTheBeltWorkflowDrivesIt(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	p, m, notices := f1Fixture(t, "planned")
	w := f1OnBelt(t, p)

	var where struct {
		Project       string `json:"project"`
		Mach          string `json:"mach"`
		Holder        string `json:"holder"`
		IsMachProject bool   `json:"is_mach_project"`
	}
	p.Mach("where").OK().Into(&where)
	if where.Project != p.Dir || where.Mach == "" || !work.ValidHolder(where.Holder) || !where.IsMachProject {
		t.Fatalf("where: %+v", where)
	}
	holder := where.Holder
	type preflight struct {
		IsMachProject      bool     `json:"is_mach_project"`
		Project            string   `json:"project"`
		AuditState         string   `json:"audit_state"`
		ObserveDue         bool     `json:"observe_due"`
		FactoryTuningReady []string `json:"factory_tuning_ready"`
	}
	var check preflight
	p.Mach("preflight").OK().Into(&check)
	if !check.IsMachProject || check.Project != p.Dir || check.AuditState != "missing" {
		t.Fatalf("preflight: %+v", check)
	}
	w.audit() // the audit skill, run once before any ticket starts
	p.Mach("preflight").OK().Into(&check)
	if check.AuditState == "missing" || check.AuditState == "stale" {
		t.Fatalf("preflight after the audit: %+v", check)
	}

	var plan struct {
		Ceiling struct {
			InForce int `json:"in_force"`
		} `json:"ceiling"`
		Start []struct {
			TicketID string  `json:"ticket_id"`
			Until    *string `json:"until"`
		} `json:"start"`
		Held []any `json:"held"`
	}
	p.Mach("schedule", ticketID, "--holder", holder).OK().Into(&plan)
	if len(plan.Start) != 1 || plan.Start[0].TicketID != ticketID || plan.Start[0].Until != nil || len(plan.Held) != 0 || plan.Ceiling.InForce < 1 {
		t.Fatalf("schedule: %+v", plan)
	}

	stations := f1Headless(t, w, holder, true)
	if want := []string{"build", "verify", "review", "merge", "cleanup"}; !slices.Equal(stations, want) {
		t.Errorf("stations %v, want %v", stations, want)
	}
	// Learn: no observe pass is due after one ticket, and no tuning ticket is ready.
	p.Mach("preflight").OK().Into(&check)
	if check.ObserveDue || len(check.FactoryTuningReady) != 0 {
		t.Errorf("preflight after the run: %+v", check)
	}
	f1Finished(t, w, "T01 red", "T02 green", "T03 red", "T04 green", "T05 done")
	if notices.sent() != 0 || len(m.launched) != 0 {
		t.Errorf("%d notices sent, %v launched, for a ticket that never waited for a person", notices.sent(), m.launched)
	}
}

// The belt workflow carries on a ticket building in lanes (0.38.1's lanes-open: lane L1 built, L2 part way, both held
// by another driver): while that driver's lanes are fresh, a routine lanes-start never takes them and waits; once its
// claim has lapsed, lanes-start hands L2 to this run, its builder finishes it, the lanes are joined, and the ticket goes
// on through the cell's last task, verify, review, merge and cleanup.
func TestWholeBeltBuildsInLanesAsTheBeltWorkflowDoes(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	p, m, notices := f1Fixture(t, "lanes-open")
	tick := time.Date(2026, 12, 4, 13, 30, 0, 0, time.UTC) // three minutes after the other driver's last lane step
	p.Now = func() time.Time { tick = tick.Add(time.Second); return tick }
	w := f1OnBelt(t, p)
	w.files["T03"] = map[string]string{"tests/test_release.py": "import unittest\nfrom app.release import release\n\n# AC-01 AC-02 AC-03 FR-06 FR-08 FR-09 INV-03\n" +
		"class S(unittest.TestCase):\n    def test_release(self):\n        self.assertEqual(release(), 'released')\n"}
	w.files["T04"] = map[string]string{"app/release.py": "def release():\n    return 'released'\n"}

	var where struct {
		Holder string `json:"holder"`
	}
	p.Mach("where").OK().Into(&where)
	var s f1Step
	p.Mach("next", ticketID, "--headless", "--belt", "--seat", "--holder", where.Holder).OK().Into(&s)
	if !s.Stop || f1Deref(s.Needs) != "worker-in-cell" {
		t.Fatalf("next beside another driver's fresh lanes: %+v (needs %s)", s, f1Deref(s.Needs))
	}
	var waiting struct {
		Status string   `json:"status"`
		Needs  *string  `json:"needs"`
		Then   string   `json:"then"`
		Lanes  []f1Lane `json:"lanes"`
	}
	p.Mach("lanes-start", ticketID, "--holder", where.Holder).OK().Into(&waiting)
	if waiting.Status != "WAIT" || f1Deref(waiting.Needs) != "worker-in-cell" || waiting.Then != "wait" || len(waiting.Lanes) != 0 {
		t.Fatalf("a routine lanes-start beside another driver's fresh lanes: %+v", waiting)
	}

	f1Later(p, 3*time.Hour) // the other driver's claim lapses
	stations := f1Headless(t, w, where.Holder, false)
	if want := []string{"build-lanes", "build", "verify", "review", "merge", "cleanup"}; !slices.Equal(stations, want) {
		t.Errorf("stations %v, want %v", stations, want)
	}
	f1Finished(t, w, "T04 green", "T05 done")
	if !w.Exists("app/release.py") {
		t.Error("main lacks lane L2's work")
	}
	if notices.sent() != 0 || len(m.launched) != 0 {
		t.Errorf("%d notices sent, %v launched", notices.sent(), m.launched)
	}
}

// f1Headless is belt.js runTicket: next --headless --belt (--seat unless review has just run) --holder, each step
// carried out as the workflow carries it out, until the ticket stops; the stations done, in order. With interrupt, the
// first builder ends with no answer: the pick-up records it, --wait says when to start again (the clock is moved on, so
// nothing sleeps), and the same step is asked for again, which is not a repeat.
func f1Headless(t *testing.T, w *f1Worker, holder string, interrupt bool) []string {
	t.Helper()
	var stations []string
	lastKey, interrupted := "", !interrupt
	for i := 0; ; i++ {
		if i > 10 {
			t.Fatalf("not finished after %d steps: %v", i, stations)
		}
		argv := []string{"next", ticketID, "--headless", "--belt"}
		if !strings.HasPrefix(lastKey, "review@") {
			argv = append(argv, "--seat")
		}
		ran := w.Mach(append(argv, "--holder", holder)...).OK()
		var s f1Step
		ran.Into(&s)
		if s.Digest != nil {
			t.Fatalf("--belt gave the conversation's answer: %s", ran.Stdout)
		}
		if s.Stop || s.Action == "stop" {
			if f1Deref(s.Needs) != "nothing" {
				t.Fatalf("the belt stopped for %q: %s", f1Deref(s.Needs), s.Reason)
			}
			break
		}
		key := s.Action + "@" + f1Deref(s.Stage)
		if key == lastKey {
			t.Fatalf("the same step twice: %s", key)
		}
		if s.Prompt != nil && *s.Prompt != "" && f1PromptHolder(t, *s.Prompt) != holder {
			t.Fatalf("the %s prompt names another holder than the run's:\n%s", s.Action, *s.Prompt)
		}
		switch s.Action {
		case "build":
			if f1Deref(s.AgentType) != "mach-builder" || f1Deref(s.Model) == "" {
				t.Fatalf("build: %s", ran.Stdout)
			}
			if !interrupted {
				// Its agent ended with no answer: recorded, waited for, and the same step asked for again (no repeat).
				interrupted = true
				var ended struct {
					Retry       bool   `json:"retry"`
					Stopped     bool   `json:"stopped"`
					Said        string `json:"said"`
					WaitSeconds int    `json:"wait_seconds"`
				}
				w.Mach("interrupted", ticketID, "--step", "build", "--why", "no-answer", "--by", "belt").OK().Into(&ended)
				if !ended.Retry || ended.Stopped || ended.Said == "" || ended.WaitSeconds < 1 {
					t.Fatalf("interrupted: %+v", ended)
				}
				// Recorded where only the pick-up writes (0.38.1 pickup.py: .factory/local/interrupted/<ticket>.json).
				if tries := w.Read(".factory/local/interrupted/" + ticketID + ".json"); !strings.Contains(tries, "no-answer") {
					t.Fatalf("the interruption's record: %s", tries)
				}
				f1Later(w.Project, time.Duration(ended.WaitSeconds+1)*time.Second)
				var waited struct {
					Ready bool `json:"ready"`
				}
				w.Mach("interrupted", ticketID, "--wait").OK().Into(&waited)
				if !waited.Ready {
					t.Fatalf("after the wait: %+v", waited)
				}
				continue
			}
			w.builder(*s.Prompt)
		case "verify":
			if f1Deref(s.AgentType) != "mach-verifier" {
				t.Fatalf("verify: %s", ran.Stdout)
			}
			w.verifier(*s.Prompt)
		case "review":
			// --seat: the round is started with the step and its seats come with it; no relay asks review-start.
			if s.SeatRefused != "" || len(s.Seats) == 0 {
				t.Fatalf("review: %s", ran.Stdout)
			}
			if !w.Exists(".factory/worktrees/" + ticketID + "/review/round-1/packet.json") {
				t.Fatal("--seat did not start the round")
			}
			w.panel(s.Seats)
		case "build-lanes":
			w.lanes(holder)
		case "merge", "cleanup":
			w.skill(s.Action, f1Deref(s.Prompt))
		default:
			t.Fatalf("an unexpected step %q: %s", s.Action, ran.Stdout)
		}
		stations = append(stations, s.Action)
		lastKey = key
	}
	return stations
}

// lanes is belt.js buildLanes: lanes-start with the run's holder, every lane it opens built by its own builder, asked
// again until it says to join, then lanes-join.
func (w *f1Worker) lanes(holder string) {
	w.t.Helper()
	for range 6 {
		var asked struct {
			Status string   `json:"status"`
			Then   string   `json:"then"`
			Reason string   `json:"reason"`
			Lanes  []f1Lane `json:"lanes"`
		}
		w.Mach("lanes-start", ticketID, "--holder", holder).OK().Into(&asked)
		switch {
		case asked.Status == "OPEN":
			for _, l := range asked.Lanes {
				w.laneBuilder(l)
			}
		case asked.Then == "lanes-join":
			var joined struct {
				Status string `json:"status"`
				Then   string `json:"then"`
				Reason string `json:"reason"`
			}
			w.Mach("lanes-join", ticketID, "--holder", holder).OK().Into(&joined)
			if joined.Status != "JOINED" || joined.Then != "next" {
				w.t.Fatalf("lanes-join: %+v", joined)
			}
			return
		default:
			w.t.Fatalf("lanes-start: %+v", asked)
		}
	}
	w.t.Fatal("the lanes were never all built")
}

// f1Finished checks the records the belt left: what the lifecycle held before cleanup, the merge on main, the run log,
// and that the ticket's folder and branch are gone. built is the tasks the builders completed, in order.
func f1Finished(t *testing.T, w *f1Worker, built ...string) {
	t.Helper()
	if !slices.Equal(w.built, built) {
		t.Errorf("tasks built %v, want %v", w.built, built)
	}
	var exits [][2]string
	for _, e := range w.beforeCleanup {
		if e["type"] == "station.exited" {
			data, _ := e["data"].(map[string]any)
			outcome, _ := data["outcome"].(string)
			visit, _ := e["visit"].(string)
			exits = append(exits, [2]string{visit, outcome})
		}
	}
	want := [][2]string{{"build#1", "built"}, {"verify#1", "PASS"}, {"review#1", "APPROVED"}, {"merge#1", "merged"}}
	if !slices.Equal(tail(exits, len(want)), want) {
		t.Errorf("the lifecycle's station exits before cleanup: %v", exits)
	}
	if w.Exists(".factory/worktrees/"+ticketID) || strings.Contains(w.Git("branch", "--list"), "feature/"+ticketID) {
		t.Error("the ticket's folder or branch is still there after cleanup")
	}
	if !w.Exists("app/invite.py") || !strings.Contains(w.Git("show", "main:docs/changes/"+ticketID+".md"), ticketID) {
		t.Error("main lacks the ticket's code or its change record")
	}
	if strings.TrimSpace(w.Git("status", "--porcelain")) != "" {
		t.Errorf("the project's own folder is not clean: %s", w.Git("status", "--porcelain"))
	}
	runs := strings.Split(strings.TrimSpace(w.Read(".factory/archive/runs.jsonl")), "\n")
	run := map[string]any{}
	if err := json.Unmarshal([]byte(runs[len(runs)-1]), &run); err != nil {
		t.Fatal(err)
	}
	if run["ticket_id"] != ticketID || run["outcome"] != "merged" || run["rounds"] != float64(1) || run["first_pass"] != true ||
		run["review_rejections"] != float64(0) || run["human_approval"] != false {
		t.Errorf("the run log's line: %v", run)
	}
	// The status no longer lists it; next says it is finished.
	var status struct {
		Tickets []struct {
			TicketID string `json:"ticket_id"`
		} `json:"tickets"`
	}
	w.Mach("status").OK().Into(&status)
	for _, row := range status.Tickets {
		if row.TicketID == ticketID {
			t.Errorf("status still lists %s", ticketID)
		}
	}
	var after f1Step
	w.Mach("next", ticketID).OK().Into(&after)
	if !after.Stop || f1Deref(after.Needs) != "nothing" || strings.Contains(after.Reason, "()") {
		t.Errorf("next after cleanup: %+v", after)
	}
}
