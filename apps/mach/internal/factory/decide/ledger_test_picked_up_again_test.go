package decide

import (
	"encoding/json/v2"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"mach/internal/cli"
	"mach/internal/factory/decide/explain"
	"mach/internal/factory/pickup"
)

// Written from 0.38.1 tests/test_picked_up_again.py DecideTest, SuiteTimeLimitTest and TimeShownTest: a ticket stopped
// after its agents kept ending on errors outside the work offers Carry on first; a suite stopped by its time limit is
// not a round and offers more time; where a building ticket's time went is shown as facts.

// pickedUp is the day of these tests, the project clock's own day, so a time is said as the time alone.
var pickedUp = time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)

// withPickup puts the pickup record in the belt's stand-in, as the belt's next step reads it (belt next.go: a stop for
// the interrupted, said with pickup.SaidStopped), and lifts the stop with pickup.CarryOn, as the joined program does.
func withPickup(f *fx) {
	f.n.NextStep = func(c *cli.Call, id string) (explain.Step, error) {
		if halted, _ := pickup.Stopped(c.Project, id); halted != nil {
			step := f.stepOf(c, id)
			needs := "interrupted"
			return explain.Step{TicketID: id, Stage: step.Stage, Action: "stop", Stop: true, Needs: &needs,
				Reason: pickup.SaidStopped(id, halted.Step, halted.Why, halted.At, "/mach", c.Now()), StoppedAt: halted.At, Why: halted.Why}, nil
		}
		return f.stepOf(c, id), nil
	}
	f.n.LiftInterrupted = func(c *cli.Call, id, by string) error {
		_, err := pickup.CarryOn(c.Project, id, by, c.Now())
		return err
	}
	f.rebuild()
}

func (f *fx) stepOf(c *cli.Call, id string) explain.Step {
	s, _ := f.nextStep(c, id)
	return s
}

func TestATicketStoppedAfterTheLastTryOffersCarryOnFirstAndRecommended(t *testing.T) {
	f := newFx(t)
	withPickup(f)
	f.cell(ticket, map[string]any{"stage": "building"})
	f.write(ticket, "build.json", map[string]any{"loop": 0, "tasks": []any{map[string]any{"id": "T01", "status": "pending"}}})
	for range 4 {
		if _, err := pickup.RecordEnding(f.p.Dir, ticket, "build", "network", "belt", "/mach", pickedUp); err != nil {
			t.Fatal(err)
		}
	}
	item := f.one(ticket)
	if item.State != "interrupted" {
		t.Fatalf("state %s", item.State)
	}
	var all []string
	for _, o := range item.Options {
		all = append(all, o.Key)
	}
	if !slices.Equal(all, []string{"resume", "park", "abandon"}) {
		t.Errorf("options %v", all)
	}
	if o := item.Options[0]; o.Label != "Carry on" || !o.Recommended || !o.Do {
		t.Errorf("first %+v", o)
	}
	if item.Recommendation.Basis != "rule" {
		t.Errorf("recommendation %+v", item.Recommendation)
	}
	for _, words := range []string{"stopped at ", "12:00 UTC", "the API or the network could not be reached", "waits for a person"} {
		if !strings.Contains(item.Situation.Summary, words) {
			t.Errorf("missing %q in %q", words, item.Situation.Summary)
		}
	}

	r := f.do(ticket, "resume", "--by", "Ada", "--via", "terminal")
	if !r.Done || !strings.Contains(r.Now, "no attempt or round is used") {
		t.Errorf("%+v", r)
	}
	if stop, _ := pickup.Stopped(f.p.Dir, ticket); stop != nil {
		t.Errorf("still stopped: %+v", stop)
	}
	if s, _ := f.n.NextStep(&cli.Call{Project: f.p.Dir, Now: f.p.Now}, ticket); s.Action != "build" {
		t.Errorf("the same step starts again: %+v", s)
	}
}

func TestATicketTheFactoryStoppedForTheSameReasonSaysSoAndCarriesOnFirst(t *testing.T) {
	f := newFx(t)
	f.cell(ticket, map[string]any{"stage": "verified"})
	at := "2026-12-04T11:58:00Z"
	said := pickup.SaidStopped(ticket, "verify", "network", at, "/mach", pickedUp)
	f.p.Record(".factory/intake/ledger.json", map[string]any{"supervisor": map[string]any{"parked": map[string]any{
		ticket: map[string]any{"reason": said, "at": at, "code": "not-the-work"}}}})
	item := f.one(ticket)
	if item.State != "stopped" { // 0.37.0: "parked" is only a person's decision
		t.Fatalf("state %s", item.State)
	}
	o := item.Options[0]
	if o.Key != "retry" || o.Label != "Carry on" || !o.Recommended || explain.Val(o.Route) != "factory resume --retry "+ticket {
		t.Errorf("first %+v", o)
	}
	if !strings.Contains(item.Situation.Summary, "stopped at 11:58 UTC") {
		t.Errorf("%q", item.Situation.Summary)
	}
}

// suiteRefused is a build whose join (or finish) was refused because the whole suite ran into audit.timeouts.test.
func suiteRefused(f *fx, gate string, last bool) {
	f.cell(ticket, map[string]any{"stage": "building"})
	whole := map[string]any{"last_at": "2026-12-04T10:00:00Z", "runs": 4, "seconds_total": 902.1, "limit_seconds": 300}
	if last {
		whole["last_seconds"] = 231.4
	}
	f.write(ticket, "build.json", map[string]any{"loop": 0, "tasks": []any{map[string]any{"id": "T01", "status": "done"}}, "whole_suite": whole})
	f.lifecycle(ticket, map[string]any{"station": "build", "type": "gate.evaluated",
		"data": map[string]any{"gate": gate, "outcome": "refuse", "reason_code": "suite-time-limit"}})
}

func TestASuiteStoppedByItsTimeLimitUsesNoRound(t *testing.T) {
	f := newFx(t)
	suiteRefused(f, "build.join", true)
	r := f.explain(ticket)
	if r.RoundsUsed != 1 || r.MaxRounds != 3 {
		t.Errorf("the round being built, not one used up: %d of %d", r.RoundsUsed, r.MaxRounds)
	}
	text := explain.RoundText(&r.RoundsUsed, &r.MaxRounds)
	if text != "in round 1 of 3" || strings.Contains(text, "used") {
		t.Errorf("%q", text)
	}
	if !strings.Contains(r.Words(), "Rounds: in round 1 of 3.") {
		t.Errorf("%s", r.Words())
	}
}

func TestDecideSaysTheSuiteLimitAndTheLastRunAndOffersMoreTimeFirst(t *testing.T) {
	f := newFx(t)
	suiteRefused(f, "build.join", true)
	item := f.one(ticket)
	if item.State != "build-gate" {
		t.Fatalf("state %s", item.State)
	}
	for _, words := range []string{"stopped at the join", "stopped at 300 seconds by its time limit", "not a test failure", "used no round",
		"The last full run took 3 min 51 s"} {
		if !strings.Contains(item.Situation.Summary, words) {
			t.Errorf("missing %q in %q", words, item.Situation.Summary)
		}
	}
	if item.Situation.Round.Text != "in round 1 of 3" {
		t.Errorf("%q", item.Situation.Round.Text)
	}
	if o := item.Options[0]; o.Key != "suite-time" || o.Label != "Give the suite more time" || !o.Recommended || !o.Do {
		t.Errorf("first %+v", o)
	}
	if got := item.Situation.SuiteTime.ProposedSeconds; got != 720 {
		t.Errorf("3 x 231.4 s = 694.2 s, rounded up to a minute: %d", got)
	}

	f.p.Write(".factory/config.json", `{"audit": {"min_tier": "silver"}, "build": {"suite": "checkpoints"}}`)
	r := f.do(ticket, "suite-time", "--by", "Ada", "--via", "terminal")
	if !r.Done || !strings.Contains(r.Now, "720 seconds") {
		t.Errorf("%+v", r)
	}
	var settings, want map[string]any
	if err := json.Unmarshal([]byte(f.read(".factory/config.json")), &settings); err != nil {
		t.Fatal(err)
	}
	_ = json.Unmarshal([]byte(`{"audit": {"min_tier": "silver", "timeouts": {"test": 720}}, "build": {"suite": "checkpoints"}}`), &want)
	if !reflect.DeepEqual(settings, want) {
		t.Errorf("only the limit changes: %v", settings)
	}
}

func TestWithoutARecordedFullRunDecideSaysSoAndProposesThreeTimesTheLimit(t *testing.T) {
	f := newFx(t)
	suiteRefused(f, "build.finish", false)
	item := f.one(ticket)
	for _, words := range []string{"stopped at the finish", "No full run of the suite is recorded yet."} {
		if !strings.Contains(item.Situation.Summary, words) {
			t.Errorf("missing %q in %q", words, item.Situation.Summary)
		}
	}
	if got := item.Situation.SuiteTime.ProposedSeconds; got != 900 {
		t.Errorf("proposed %d", got)
	}
}

func TestDecideShowsWhereABuildingTicketsTimeWentAndRecommendsNothingFromIt(t *testing.T) {
	f := newFx(t)
	f.cell(ticket, map[string]any{"stage": "building"})
	f.write(ticket, "build.json", map[string]any{
		"loop": 0, "whole_suite": map[string]any{"last_seconds": 231.4, "runs": 4, "seconds_total": 902.1, "limit_seconds": 700},
		"test_time": map[string]any{"focused_runs": 31, "focused_seconds": 412.0},
		"tasks": []any{map[string]any{"id": "T12", "status": "done", "attempts": map[string]any{"green_failed": 4, "seconds": 3060.0}},
			map[string]any{"id": "T21", "status": "pending", "attempts": map[string]any{"green_failed": 3, "seconds": 8100.0}},
			map[string]any{"id": "T22", "status": "pending", "attempts": map[string]any{"green_failed": 1, "seconds": 60.0}}}})
	f.write(ticket, "lifecycle.jsonl", `{"at": "2026-12-01T08:00:00Z", "type": "station.entered"}
{"at": "2026-12-01T20:59:00Z", "station": "build", "type": "gate.evaluated", "data": {"gate": "build.green", "outcome": "refuse", "reason_code": "suite-red", "task": "T21"}}
`)
	item := f.one(ticket)
	if item.State != "build-gate" {
		t.Fatalf("state %s", item.State)
	}
	if item.Situation.Time == nil || len(item.Situation.Time.Struggling) < 2 {
		t.Fatalf("time %+v", item.Situation.Time)
	}
	got := item.Situation.Time.Struggling[1]
	if got.Task != "T21" || got.Tries == nil || *got.Tries != 3 || got.Seconds == nil || *got.Seconds != 8100 {
		t.Errorf("%+v", got)
	}
	for _, o := range item.Options {
		if o.Recommended && o.Key == "replan" {
			t.Error("facts never recommend")
		}
	}
}
