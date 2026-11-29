package synth_test

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mach/observer/internal/artifact"
	"mach/observer/internal/ingest"
	"mach/observer/internal/store"
	"mach/observer/internal/testkit/synth"
)

// Approvals: with Approvals on, the generated project holds a ticket a person approved and one a
// person sent back; the observer indexes every line with nothing unrecognised, no event carries the
// name, and the decision files name the person.
func TestApprovalTicketsAreInTheTestData(t *testing.T) {
	dir := t.TempDir()
	sum, err := synth.Generate(synth.Options{Out: dir, Cells: 12, Events: 5000, Seed: 7, Hours: 30, AgentsPerExecution: 24, Approvals: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"approved_ticket", "sent_back_ticket", "approved_after_send_back_ticket", "just_sent_back_ticket"} {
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
	decisions := map[string][]string{}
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
			if strings.Contains(string(e.Raw), synth.SynthApprover) || strings.Contains(string(e.Raw), synth.SynthApprover2) {
				t.Fatalf("an event names the person: %s", e.Raw)
			}
			var v struct {
				Type string `json:"type"`
				IDs  struct {
					Ticket string `json:"ticket_id"`
				} `json:"ids"`
				Data map[string]any `json:"data"`
			}
			_ = json.Unmarshal(e.Raw, &v)
			if v.Type == "human.approval_recorded" {
				d, _ := v.Data["decision"].(string)
				decisions[v.IDs.Ticket] = append(decisions[v.IDs.Ticket], d)
			}
		}
	}
	if strings.Join(decisions["SYN-APPROVE1"], ",") != "APPROVED" || strings.Join(decisions["SYN-SENDBACK1"], ",") != "SENT_BACK" || strings.Join(decisions["SYN-APPROVE2"], ",") != "SENT_BACK,APPROVED" || strings.Join(decisions["SYN-SENDBACK2"], ",") != "SENT_BACK" {
		t.Fatalf("the person's answers: %v", decisions)
	}
	a := artifact.ReadApprovals(dir, "SYN-APPROVE1", true)
	if len(a) != 1 || a[0].By == nil || *a[0].By != synth.SynthApprover || a[0].Note == nil || a[0].Decision != "approved" {
		t.Fatalf("the approval as recorded: %+v", a)
	}
	b := artifact.ReadApprovals(dir, "SYN-SENDBACK1", true)
	if len(b) != 1 || b[0].Decision != "sent-back" || b[0].By == nil || *b[0].By != synth.SynthApprover || b[0].Round != 1 {
		t.Fatalf("the send-back as recorded: %+v", b)
	}
	// Sent back by one person in round 1, approved by another in round 2 with no note.
	c := artifact.ReadApprovals(dir, "SYN-APPROVE2", true)
	if len(c) != 2 || c[0].Decision != "sent-back" || c[0].Round != 1 || c[1].Decision != "approved" || c[1].Round != 2 || c[1].By == nil || *c[1].By != synth.SynthApprover2 || c[1].Note != nil {
		t.Fatalf("the late approval as recorded: %+v", c)
	}
}
