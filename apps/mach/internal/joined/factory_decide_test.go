package joined_test

import (
	"strings"
	"testing"

	"mach/internal/config"
	"mach/internal/work"
)

// decide's needs joined to the real parts: the belt's next step, its ticket resolution and take-over, the supervisor's
// carry-on. Each command below refused under not-joined (or cannot-take-over) before.

// From the stopped fixture, the Factory Floor's carry-on (decide do <ticket> carry-on --via=floor) is carried out: the
// belt's next step is read, the take-over is the belt's, the build station records the carry-on.
func TestTheFloorsCarryOnIsCarriedOut(t *testing.T) {
	t.Parallel()
	p := fixture(t, "stopped")
	var done struct {
		Done    bool   `json:"done"`
		Via     string `json:"via"`
		Now     string `json:"now"`
		Station struct {
			Answer struct {
				Status string `json:"status"`
			} `json:"answer"`
		} `json:"station"`
		Supervisor string `json:"supervisor"`
	}
	p.Mach("decide", "do", "LOCAL-001", "carry-on", "--via=floor", "--by", "Dana Smith").OK().Into(&done)
	if !done.Done || done.Via != "floor" || done.Station.Answer.Status != "CARRIED_ON" || !strings.Contains(done.Now, "Dana Smith carried LOCAL-001 on") {
		t.Fatalf("%+v", done)
	}
	// From the Floor nothing is started: the supervisor is not running here, and the answer says so.
	if done.Supervisor != "none" {
		t.Fatalf("supervisor %q", done.Supervisor)
	}
}

// A bare number a person types is the ticket whose number it is (run.py resolve_ticket over the known tickets).
func TestDecideResolvesATicketsNumber(t *testing.T) {
	t.Parallel()
	p := fixture(t, "stopped")
	listing := answerOf(p.Mach("decide", "1"))
	if from, _ := listing["resolved_from"].(map[string]any); from["LOCAL-001"] != "1" {
		t.Fatalf("%v", listing["resolved_from"])
	}
	p.Mach("decide", "7").Refused("ticket-unknown")
}

// Another worker holds a building ticket's step: decide names who holds it (held_by_worker) and a person takes it over
// from the Floor (decide_take_over): the other worker is displaced and the step is left free.
func TestAPersonTakesABuildingTicketOverFromTheFloor(t *testing.T) {
	t.Parallel()
	p := fixture(t, "building")
	tk, err := work.At(p.Dir, "LOCAL-001", work.Env{Now: p.Now, Getenv: func(string) string { return "" }})
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(p.Dir)
	if err != nil {
		t.Fatal(err)
	}
	other := work.NewHolder()
	if taken, err := tk.Take("build", other, work.ClaimMinutes(cfg), false); err != nil || taken.Refused != nil {
		t.Fatalf("%v %+v", err, taken)
	}

	var done struct {
		Done bool   `json:"done"`
		Now  string `json:"now"`
	}
	p.Mach("decide", "do", "LOCAL-001", "take-over", "--via=floor", "--by", "Dana Smith").OK().Into(&done)
	if !done.Done || !strings.Contains(done.Now, "Another worker had been handed the build step") {
		t.Fatalf("%+v", done)
	}
	if tk.Displaced(other) == nil {
		t.Fatal("the other worker was not displaced")
	}
	if c := tk.ReadClaim(); c != nil {
		t.Fatalf("the person's own claim was kept: %+v", c)
	}
}
