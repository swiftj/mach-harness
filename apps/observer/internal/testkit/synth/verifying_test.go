package synth_test

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"mach/observer/internal/ingest"
	"mach/observer/internal/store"
	"mach/observer/internal/testkit/synth"
)

// Verifying: with Verifying on, the generated project holds a ticket the verify station is at work
// on when the history ends and one just sent back to build; the observer indexes every line with
// nothing unrecognised, and the last station each ticket entered is the one still open.
func TestVerifyingTicketsAreInTheTestData(t *testing.T) {
	dir := t.TempDir()
	sum, err := synth.Generate(synth.Options{Out: dir, Cells: 12, Events: 5000, Seed: 7, Hours: 30, AgentsPerExecution: 24, Verifying: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"verifying_ticket", "back_to_build_ticket"} {
		if sum.Features[f] == nil {
			t.Errorf("feature %s missing", f)
		}
	}
	st, err := store.Open(filepath.Join(t.TempDir(), "index"), store.DefaultMaxMemory)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	clock := time.Now()
	o := ingest.New(ingest.Options{Root: dir, Store: st, NoSettle: true, Now: func() time.Time { return clock }})
	for idle := 0; idle < 3; {
		clock = clock.Add(200 * time.Millisecond)
		n, err := o.Tick()
		if err != nil {
			t.Fatal(err)
		}
		if n == 0 {
			idle++
		} else {
			idle = 0
		}
	}
	if u := o.Stats().Unrecognised; len(u) > 0 {
		t.Fatalf("unrecognised records: %v", u)
	}
	last := map[string]string{}
	open := map[string]int{}
	var pos uint64
	for {
		batch, err := st.After(pos, 10000)
		if err != nil {
			t.Fatal(err)
		}
		if len(batch) == 0 {
			break
		}
		for _, e := range batch {
			pos = e.Event.Pos
			var v struct {
				Type string `json:"type"`
				IDs  struct {
					Ticket string `json:"ticket_id"`
				} `json:"ids"`
				Data map[string]any `json:"data"`
			}
			_ = json.Unmarshal(e.Raw, &v)
			if v.IDs.Ticket != "SYN-VERIFY1" && v.IDs.Ticket != "SYN-BACK1" {
				continue
			}
			station, _ := v.Data["station"].(string)
			switch v.Type {
			case "station.entered":
				last[v.IDs.Ticket] = station
				open[v.IDs.Ticket]++
			case "station.exited":
				open[v.IDs.Ticket]--
			}
		}
	}
	if last["SYN-VERIFY1"] != "verify" || open["SYN-VERIFY1"] != 1 {
		t.Errorf("SYN-VERIFY1: last station %q, %d open; want verify, 1", last["SYN-VERIFY1"], open["SYN-VERIFY1"])
	}
	if last["SYN-BACK1"] != "build" || open["SYN-BACK1"] != 1 {
		t.Errorf("SYN-BACK1: last station %q, %d open; want build, 1", last["SYN-BACK1"], open["SYN-BACK1"])
	}
}
