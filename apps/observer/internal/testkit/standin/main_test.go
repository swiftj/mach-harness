package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"mach/observer/internal/act"
	"mach/observer/internal/testkit/synth"
)

// TestMain: run through a link named mach, this test binary is the stand-in itself.
func TestMain(m *testing.M) {
	if filepath.Base(os.Args[0]) == act.ProgramName() {
		os.Exit(run(os.Args[1:], os.Stdout, os.Stderr, time.Now))
	}
	os.Exit(m.Run())
}

// The stand-in, as the observer runs it (internal/act, the program at .factory/bin/mach), on a
// synthetic project with stopped tickets: the list offers carry-on and park, never abandon; a
// carry-on, a park and an unpark are recorded; factory status and stop answer; anything else is
// refused as mach refuses.
func TestTheObserverRunsTheStandIn(t *testing.T) {
	dir, _ := filepath.EvalSymlinks(t.TempDir())
	project := filepath.Join(dir, "project")
	if _, err := synth.Generate(synth.Options{Out: project, Cells: 6, Events: 3000, Seed: 3, Hours: 6, Stopped: true, Approvals: true}); err != nil {
		t.Fatal(err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	program := filepath.Join(project, ".factory", "bin", act.ProgramName())
	os.MkdirAll(filepath.Dir(program), 0o755)
	if err := os.Symlink(self, program); err != nil {
		t.Skip("no symbolic link to the test binary:", err)
	}
	scratch := filepath.Join(project, ".factory", "local", "observer")
	os.MkdirAll(scratch, 0o700)
	found, err := act.LocateProgram("", "", project)
	if err != nil {
		t.Fatal(err)
	}
	r, err := act.New(act.Config{Mach: found.Program, Project: project, Scratch: scratch})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	var list struct {
		Tickets []struct {
			TicketID  string `json:"ticket_id"`
			State     string `json:"state"`
			Situation struct {
				Stopped *struct {
					Failed []map[string]any `json:"failed"`
				} `json:"stopped"`
			} `json:"situation"`
			Options []struct {
				Key   string   `json:"key"`
				Takes []string `json:"takes"`
			} `json:"options"`
		} `json:"tickets"`
		Parked []struct {
			TicketID string `json:"ticket_id"`
		} `json:"parked"`
	}
	read := func() {
		t.Helper()
		reply := r.Needs(ctx)
		if !reply.OK() {
			t.Fatalf("%+v", reply)
		}
		list.Tickets, list.Parked = nil, nil
		json.Unmarshal(reply.Data, &list)
	}
	read()
	stopped := ""
	for _, item := range list.Tickets {
		var keys []string
		for _, o := range item.Options {
			keys = append(keys, o.Key)
		}
		if slices.Contains(keys, "abandon") {
			t.Errorf("%s offers abandon: %v", item.TicketID, keys)
		}
		if item.State == "escalated" && stopped == "" {
			stopped = item.TicketID
			if !slices.Equal(keys, []string{"carry-on", "park"}) || !slices.Equal(item.Options[0].Takes, []string{"guidance"}) || item.Situation.Stopped == nil {
				t.Errorf("a stopped ticket: %+v", item)
			}
		}
	}
	if stopped == "" {
		t.Fatalf("no stopped ticket listed: %+v", list)
	}

	if reply := r.Decide(ctx, act.Decision{Ticket: stopped, Option: "carry-on", Body: act.Body{Guidance: ptr("Keep it small.")}}, nil); !reply.OK() {
		t.Fatalf("carry-on: %+v", reply)
	} else if d := act.ParseDecided(reply.Data); !d.Done || d.Now == nil || !strings.Contains(*d.Now, "with your words") {
		t.Fatalf("carry-on: %+v", d)
	}
	b, _ := os.ReadFile(filepath.Join(project, ".factory", "worktrees", stopped, "lifecycle.jsonl"))
	if !strings.Contains(string(b), `"carried-on-by-person"`) {
		t.Fatal("no carried-on-by-person record")
	}
	// Carried on, it no longer waits; asked again, mach refuses, said as mach said it.
	if reply := r.Decide(ctx, act.Decision{Ticket: stopped, Option: "carry-on"}, nil); reply.Kind != act.KindRefused || !strings.Contains(reply.Message, "is not stopped") {
		t.Fatalf("again: %+v", reply)
	}

	if reply := r.Decide(ctx, act.Decision{Ticket: stopped, Option: "park", Body: act.Body{By: ptr("Dana Smith"), Reason: ptr("Not this week.")}}, nil); !reply.OK() {
		t.Fatalf("park: %+v", reply)
	}
	isParked := func() bool {
		read()
		return slices.ContainsFunc(list.Parked, func(p struct {
			TicketID string `json:"ticket_id"`
		}) bool {
			return p.TicketID == stopped
		})
	}
	if !isParked() {
		t.Fatalf("not parked: %+v", list.Parked)
	}
	if reply := r.Decide(ctx, act.Decision{Ticket: stopped, Option: "unpark"}, nil); !reply.OK() {
		t.Fatalf("unpark: %+v", reply)
	}
	if isParked() {
		t.Fatalf("still parked: %+v", list.Parked)
	}

	if reply := r.Status(ctx); !reply.OK() {
		t.Fatalf("status: %+v", reply)
	} else if s := act.ParseStatus(reply.Data, time.Now()); !s.Known || *s.Running {
		t.Fatalf("status: %+v", s)
	}
	if reply := r.Stop(ctx); !reply.OK() {
		t.Fatalf("stop: %+v", reply)
	} else if s := act.ParseStop(reply.Data); s.Stopped == nil || *s.Stopped != 0 || s.Note == nil {
		t.Fatalf("stop: %+v", s)
	}
	if reply := r.Decide(ctx, act.Decision{Ticket: stopped, Option: "merge"}, nil); reply.Kind != act.KindRefused || !strings.Contains(reply.Message, "only carry-on, park and unpark") {
		t.Fatalf("merge: %+v", reply)
	}
}

func ptr(s string) *string { return &s }
