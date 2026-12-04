package belt_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mach/internal/config"
	"mach/internal/factory/belt"
	"mach/internal/factory/models"
	"mach/internal/factory/pickup"
	"mach/internal/testkit"
)

// The ladder: a model is placed by family, steps down to the nearest usable one, and a refusal remembered for a while
// moves a tier's step to it, said with what was asked and why. From tests/test_models.py LadderTest and StepModelTest.
func TestAModelThatCannotBeUsedStepsDown(t *testing.T) {
	t.Parallel()
	if models.Family("claude-fable-5") != "fable" || models.Family("Opus") != "opus" || models.Family("gpt") != "" {
		t.Fatal("families")
	}
	if models.StepDown("fable", []string{"opus"}, nil) != "sonnet" || models.StepDown("haiku", nil, nil) != "sonnet" || models.StepDown("x", nil, nil) != "" {
		t.Fatal("step down")
	}
	if code, _, ok := models.Classify("API Error: 429 rate_limit_error"); !ok || code != "limit" {
		t.Fatal("classify 429")
	}
	if _, _, ok := models.Classify("the tests failed"); ok {
		t.Fatal("a failure that is not the model's is not a refusal")
	}
	cfg := config.Default()
	if models.Configured(cfg, "planning") != "fable" || models.ForRole(cfg, "verify") != "sonnet" {
		t.Fatal("defaults")
	}

	p := fixture(t, "groomed")
	got := answer(p.Mach("model-used", "--asked", "opus", "--used", "sonnet", "--why", "API Error: 429 credit balance is too low", "--tier", "contracts"))
	if s(got, "remembered_until") == "" || !strings.Contains(s(got, "said"), "sonnet ran instead of opus") {
		t.Fatalf("model-used: %v", got)
	}
	step := answer(p.Mach("next", ticketID))
	if s(step, "action") != "plan" || s(step, "model") != "sonnet" || s(step, "model_asked") != "opus" || s(step, "model_tier") != "contracts" ||
		!strings.Contains(s(step, "model_why"), "credits") {
		t.Fatalf("the plan step after opus was refused: %v", step)
	}
	if st := answer(p.Mach("status")); !strings.Contains(s(st["digest"].(map[string]any), "models"), "contracts runs on sonnet instead of opus") {
		t.Fatalf("status says nothing of it: %v", st["digest"])
	}
	p.Mach("model-used", "--asked", "opus", "--used", "opus", "--why", "x").Refused("model-unchanged")
}

// model-used records the change and where it happened, remembers a refused model on the ladder, and refuses what is not
// a change. From tests/test_models.py StepModelTest.
func TestModelUsedRecordsTheChangeAndRefusesWhatIsNotOne(t *testing.T) {
	t.Parallel()
	p := fixture(t, "groomed")
	got := answer(p.Mach("model-used", "--asked", "fable", "--used", "opus", "--why", "API Error: 429", "--tier", "planning", "--ticket", "14"))
	recorded, _ := got["recorded"].(map[string]any)
	if s(got, "remembered_until") == "" || s(recorded, "asked") != "fable" || s(recorded, "tier") != "planning" || !strings.Contains(s(got, "said"), "opus ran instead of fable") {
		t.Fatalf("%v", got)
	}
	if changes := models.Load(p.Dir).Changes; len(changes) != 1 || changes[0].Where != "a conversation, ticket 14" {
		t.Errorf("%+v", changes)
	}
	other := answer(p.Mach("model-used", "--asked", "gpt-5", "--used", "opus", "--why", "the model is not available"))
	if other["remembered_until"] != nil || !strings.Contains(s(other, "said"), "not one of MACH's tiers' models") {
		t.Errorf("a model not on the ladder is not remembered: %v", other)
	}
	p.Mach("model-used", "--asked", "op us;", "--used", "opus", "--why", "x").Refused("model-name")
}

// An agent that ended on something not about the work: the same step starts again after 1, 5 and 15 minutes, then the
// ticket stops for a person, and a person's start lifts the stop. From tests/test_picked_up_again.py RecognisingTest,
// RecordTest and DecideTest.
func TestAnInterruptedStepIsStartedAgainThenStops(t *testing.T) {
	t.Parallel()
	if pickup.Classify("Error: getaddrinfo ENOTFOUND api.anthropic.com") != "network" || pickup.Classify("credit balance is too low") != "" ||
		pickup.Classify("529 overloaded") != "overloaded" {
		t.Fatal("classify")
	}
	p := fixture(t, "built")
	for i, wait := range []float64{60, 300, 900} {
		got := answer(p.Mach("interrupted", ticketID, "--step", "verify", "--why", "no-answer", "--by", "belt"))
		if got["retry"] != true || got["wait_seconds"] != wait || got["try"] != float64(i+1) {
			t.Fatalf("try %d: %v", i+1, got)
		}
	}
	// A wait whose time has come returns at once (the test's clock is past the retry time; nothing sleeps).
	later := p.Now
	p.Now = func() time.Time { return later().Add(time.Hour) }
	if waited := answer(p.Mach("interrupted", ticketID, "--wait")); waited["ready"] != true {
		t.Fatalf("wait: %v", waited)
	}
	p.Now = later
	last := answer(p.Mach("interrupted", ticketID, "--step", "verify", "--why", "no-answer", "--by", "belt"))
	if last["stopped"] != true || !strings.Contains(s(last, "said"), "It waits for a person") {
		t.Fatalf("the last try: %v", last)
	}
	step := answer(p.Mach("next", ticketID))
	if s(step, "needs") != "interrupted" || s(step, "why") != "no-answer" {
		t.Fatalf("next after the stop: %v", step)
	}
	if got := answer(p.Mach("next", ticketID, "--by-person")); s(got, "action") != "verify" {
		t.Fatalf("a person's naming carries it on: %v", got)
	}
	p.Mach("interrupted", ticketID, "--step", "verify", "--why", "bad").Refused("interrupted-invalid")
}

// A build in lanes: next names build-lanes with each lane's state, lanes-start hands out what is left to build through
// the build station, and a ticket that is not building has no lanes. From tests/test_run_lanes.py RoutingTest,
// LanesStartTest and StationRefusalTest.
func TestLanesAreStartedThroughTheBuildStation(t *testing.T) {
	t.Parallel()
	p := fixture(t, "lanes-open")
	step := answer(p.Mach("next", ticketID))
	lanes, _ := step["lanes"].([]any)
	if s(step, "action") != "build-lanes" || len(lanes) != 2 || !strings.Contains(s(step, "reason"), "1 of 2 lanes are built; L2 still to build") {
		t.Fatalf("next: %v", step)
	}
	got := answer(p.Mach("lanes-start", ticketID, "--holder", "new"))
	if s(got, "holder") == "" || got["grant"] == nil {
		t.Fatalf("lanes-start: %v", got)
	}
	switch s(got, "status") {
	case "OPEN":
		opened := got["lanes"].([]any)
		if len(opened) != 1 || s(opened[0].(map[string]any), "lane") != "L2" || s(got, "then") != "lanes-start" {
			t.Fatalf("OPEN: %v", got)
		}
	case "WAIT", "REFUSED":
		if s(got, "then") == "" || s(got, "next") == "" {
			t.Fatalf("%s with nothing to do next: %v", s(got, "status"), got)
		}
	default:
		t.Fatalf("lanes-start: %v", got)
	}
	q := fixture(t, "built")
	for _, args := range [][]string{{"lanes-start", ticketID, "--holder", "new"}, {"lanes-join", ticketID}} {
		got := answer(q.Mach(args...))
		if s(got, "status") != "REFUSED" || s(got, "code") != "wrong-stage" || s(got, "then") != "next" {
			t.Fatalf("%s on a built ticket: %v", args[0], got)
		}
	}
}

// What a person can type after /mach, as words and as data; a word narrows it. From tests/test_mach_help.py HelpTest.
func TestHelpListsWhatAPersonCanType(t *testing.T) {
	t.Parallel()
	words := belt.NewHelp("").Words()
	for _, g := range belt.Groups {
		if !strings.Contains(words, g.Title) {
			t.Errorf("no %s", g.Title)
		}
		for _, c := range g.Commands {
			if !strings.Contains(words, c.Command) || !strings.HasSuffix(c.Does, ".") || len(c.Does) > 100 {
				t.Errorf("%s: %s", c.Command, c.Does)
			}
			if strings.Contains(strings.ToLower(c.Does), "abandon") || strings.Contains(c.Does, "—") {
				t.Errorf("%s: %s", c.Command, c.Does)
			}
		}
	}
	if !strings.HasSuffix(words, belt.Closing) || !strings.Contains(words, "Other MACH commands") || !strings.Contains(words, "/mach-intent") {
		t.Fatal("the end of the list")
	}
	narrow := belt.NewHelp("adr").Words()
	if !strings.Contains(narrow, "/mach adr baseline") || strings.Contains(narrow, "/mach pull") || strings.Contains(narrow, "Other MACH commands") {
		t.Errorf("a word narrows the list:\n%s", narrow)
	}
	if belt.NewHelp("nothing-like-this").Words() != words {
		t.Error("a word nothing holds shows the whole list")
	}
	p := testkit.New(t)
	on(t, p, belt.Needs{})
	got := answer(p.Mach("help"))
	if len(got["groups"].([]any)) != len(belt.Groups) {
		t.Fatalf("help --json: %v", got)
	}
	// It reads nothing, so it answers outside any project too.
	outside := map[string]any{}
	p.MachIn(t.TempDir(), "help").OK().Into(&outside)
	if len(outside["groups"].([]any)) != len(belt.Groups) {
		t.Fatalf("help outside a project: %v", outside)
	}
}

// adr list, new, settle and accept, and policy list, in the project's own folder; nothing is committed, and an engineer's
// act is refused inside a supervised execution. From tests/test_adr.py, tests/test_adr_settle.py and
// tests/test_mach_policy_packs.py (the run.py commands).
func TestDecisionRecordsAndPolicyPacks(t *testing.T) {
	t.Parallel()
	p := fixture(t, "groomed")
	listed := answer(p.Mach("adr", "list"))
	if listed["reads_only"] != true || len(listed["adrs"].([]any)) == 0 || listed["accepted"] == float64(0) {
		t.Fatalf("adr list: %v", listed)
	}
	head := strings.TrimSpace(p.Git("rev-parse", "HEAD"))
	written := answer(p.Mach("adr", "new", "--title", "Use SQLite for local storage", "--context", "The tool needs to keep invitations between runs.",
		"--decision", "SQLite, because it needs no server.", "--option", "SQLite", "--option", "Flat files", "--applies-to", "path:app/**",
		"--open-point", "How backups are taken."))
	if s(written, "status") != "WRITTEN" || s(written, "id") != "ADR-0001" || written["committed"] != false {
		t.Fatalf("adr new: %v", written)
	}
	if strings.TrimSpace(p.Git("rev-parse", "HEAD")) != head || !p.Exists(s(written, "file")) {
		t.Fatal("adr new committed, or wrote nothing")
	}
	p.Mach("adr", "accept", "ADR-0001", "--by", "Dana Smith").Refused("adr-not-accepted") // an open point is left
	settled := answer(p.Mach("adr", "settle", "ADR-0001", "--point", "1", "--answer", "Nightly copies of the file."))
	if s(settled, "status") != "SETTLED" || settled["open_left"] != float64(0) {
		t.Fatalf("adr settle: %v", settled)
	}
	// A draft still holding the template's comments is not ready to accept (the adr package's rule): refused whole, the
	// file unchanged.
	before, _ := os.ReadFile(p.Path(s(written, "file")))
	p.Mach("adr", "accept", "ADR-0001", "--by", "Dana Smith").Refused("adr-not-accepted")
	after, _ := os.ReadFile(p.Path(s(written, "file")))
	if string(before) != string(after) {
		t.Fatal("a refused accept changed the file")
	}
	p.Env["MACH_EXECUTION_ID"] = "x0123456789ab"
	p.Mach("adr", "new", "--title", "Use SQLite for local storage", "--context", "The tool needs to keep invitations.", "--decision",
		"SQLite, because it needs no server.").Refused("person-only")
	delete(p.Env, "MACH_EXECUTION_ID")
	p.Env["MACH_EXECUTION_ID"] = ""
	packs := answer(p.Mach("policy", "list"))
	if packs["reads_only"] != true || packs["every_pack"] == nil {
		t.Fatalf("policy list: %v", packs)
	}
	overview := answer(p.Mach("adr", "overview"))
	if overview["reads_only"] != true || !strings.Contains(s(overview, "next"), "Offer to write the overview") {
		t.Fatalf("adr overview: %v", overview)
	}
}

// What the pickup record holds survives a read and a write by the program, and a person's carry-on clears the count.
func TestThePickupRecordAndACarryOn(t *testing.T) {
	t.Parallel()
	p := fixture(t, "building")
	now := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	if _, err := pickup.RecordEnding(p.Dir, ticketID, "build", "network", "conversation", "/mach", now); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(pickup.Path(p.Dir, ticketID))
	if err != nil || !strings.Contains(string(data), `"retry_at": "2026-12-04T10:01:00Z"`) {
		t.Fatalf("record: %s %v", data, err)
	}
	if cleared, err := pickup.CarryOn(p.Dir, ticketID, "Dana Smith", now); err != nil || !cleared {
		t.Fatal("carry on", err)
	}
	if stop, _ := pickup.Stopped(p.Dir, ticketID); stop != nil {
		t.Fatal("still stopped")
	}
	if _, err := os.Stat(filepath.Dir(pickup.Path(p.Dir, ticketID))); err != nil {
		t.Fatal(err)
	}
}
