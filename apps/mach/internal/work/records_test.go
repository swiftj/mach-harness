package work

import (
	"bytes"
	"encoding/json/v2"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"mach/internal/config"
	"mach/internal/store"
	"mach/internal/testkit"
)

// lost is what in a is not in b, value for value: a key missing, or a value that differs.
func lost(t *testing.T, path string, a, b any) {
	t.Helper()
	switch x := a.(type) {
	case map[string]any:
		y, ok := b.(map[string]any)
		if !ok {
			t.Errorf("%s: was an object, now %v", path, b)
			return
		}
		for k, v := range x {
			w, ok := y[k]
			if !ok {
				t.Errorf("%s.%s was lost", path, k)
				continue
			}
			lost(t, path+"."+k, v, w)
		}
	case []any:
		y, ok := b.([]any)
		if !ok || len(x) != len(y) {
			t.Errorf("%s: was %v, now %v", path, a, b)
			return
		}
		for i := range x {
			lost(t, path, x[i], y[i])
		}
	default:
		if !reflect.DeepEqual(a, b) {
			t.Errorf("%s: was %v, now %v", path, a, b)
		}
	}
}

func asAny(t *testing.T, data []byte) any {
	t.Helper()
	var v any
	if err := json.Unmarshal(data, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

// Every record this package owns, as 0.38.1 wrote it at each point of a ticket's life, is read with its types and
// written back with nothing lost.
func TestFixtureRecordsSurviveARoundTrip(t *testing.T) {
	t.Parallel()
	for _, name := range testkit.Fixtures() {
		t.Run(name, func(t *testing.T) {
			p := testkit.Fixture(t, name)
			tickets, err := List(p.Dir, Env{})
			if err != nil {
				t.Fatal(err)
			}
			for _, tk := range tickets {
				raw, err := os.ReadFile(tk.Path("cell.json"))
				if err != nil {
					t.Fatal(err)
				}
				cell, err := tk.Cell()
				if err != nil {
					t.Fatalf("%s: %v", tk.ID, err)
				}
				written, err := store.Marshal(cell)
				if err != nil {
					t.Fatal(err)
				}
				lost(t, tk.ID+"/cell.json", asAny(t, raw), asAny(t, written))

				// The lifecycle log: every line read as an Event and written back says the same.
				log, _ := os.ReadFile(tk.Path(LogFile))
				lines := bytes.Split(bytes.TrimSpace(log), []byte("\n"))
				events := tk.Log().Events()
				if len(log) > 0 && len(events) != len(lines) {
					t.Errorf("%s: %d lines, %d events read", tk.ID, len(lines), len(events))
				}
				for i, e := range events {
					back, err := json.Marshal(e)
					if err != nil {
						t.Fatal(err)
					}
					lost(t, tk.ID+"/lifecycle", asAny(t, lines[i]), asAny(t, back))
				}
				for _, other := range []string{"rounds.json", "claim.json"} {
					if raw, err := os.ReadFile(tk.Path(other)); err == nil {
						var a Allowance
						var c Claim
						var v any = &a
						if other == "claim.json" {
							v = &c
						}
						if err := store.Unmarshal(raw, v); err != nil {
							t.Fatal(err)
						}
						back, _ := store.Marshal(v)
						lost(t, tk.ID+"/"+other, asAny(t, raw), asAny(t, back))
					}
				}
			}
		})
	}
}

// A ticket 0.38.1 stopped at its last round (stopped, ESCALATE) is carried on by a person: one more round, back at built.
func TestCarryOnFromTheStoppedFixture(t *testing.T) {
	t.Parallel()
	p := testkit.Fixture(t, "stopped")
	tk := ticket(t, p, "LOCAL-001")
	cfg, err := config.Load(p.Dir)
	if err != nil {
		t.Fatal(err)
	}
	before := cellOf(t, tk)
	if before.Stage != Blocked {
		t.Fatalf("the fixture is at %s", before.Stage)
	}
	b, _ := tk.Build()
	done, err := tk.CarryOn(cfg, CarryOnArgs{By: "Dana Smith", Guidance: "Read the queue in R2."})
	if err != nil {
		t.Fatal(err)
	}
	if done.Status != "CARRIED_ON" || done.RoundNumber != b.Loop+2 || done.Granted != 1 {
		t.Errorf("carried on: %+v (loop %d)", done, b.Loop)
	}
	if cellOf(t, tk).Stage != Built {
		t.Error("the ticket is not back at built")
	}
	a := tk.Allowance()
	if a.ExtraRounds != 1 || len(a.CarriedOn) != 1 || a.CarriedOn[0].StoppedAt == nil || *a.CarriedOn[0].StoppedAt != "review" {
		t.Errorf("rounds.json: %+v", a)
	}
	guidance, err := os.ReadFile(tk.Path("person-guidance-1.md"))
	if err != nil || !strings.Contains(string(guidance), "> Read the queue in R2.") || !strings.Contains(string(guidance), GuidanceFence) {
		t.Errorf("guidance: %s %v", guidance, err)
	}
	last := events(t, tk)[len(events(t, tk))-1]
	if last.Type != Exited || last.Station != "build" || last.Data["outcome"] != "carried-on-by-person" {
		t.Errorf("last record: %+v", last)
	}
	// A second carry-on before the builder has started on the first is refused, nothing changed.
	if _, err := tk.CarryOn(cfg, CarryOnArgs{By: "Dana Smith"}); err == nil || !strings.Contains(err.Error(), "has already been carried on") {
		t.Errorf("a second carry-on: %v", err)
	}
}

// The parked fixture is unparked and parked again with this package; the record 0.38.1 wrote moves to parkings whole.
func TestParkedFixtureIsUnparked(t *testing.T) {
	t.Parallel()
	p := fixture(t, "parked")
	tk := ticket(t, p, "LOCAL-001")
	was := cellOf(t, tk).Parked
	if was == nil {
		t.Fatal("the fixture is not parked")
	}
	got := answerOf(p.Mach("intent", "unpark", "LOCAL-001", "--by", "Lee Park", "--how", "decide", "--via", "floor"))
	if got["status"] != "UNPARKED" {
		t.Fatalf("%v", got)
	}
	cell := cellOf(t, tk)
	if cell.IsParked() || len(cell.Parkings) != 1 || cell.Parkings[0].Why != was.Why || cell.Parkings[0].Unparked.How != "decide" {
		t.Errorf("after unpark: %+v", cell)
	}
	if cell.Stage != Building {
		t.Errorf("stage %s", cell.Stage)
	}
}

func TestCellKeepsFieldsItDoesNotName(t *testing.T) {
	t.Parallel()
	p := project(t)
	tk := ticket(t, p, "LOCAL-009")
	p.Write(".factory/worktrees/LOCAL-009/cell.json", `{"ticket_id": "LOCAL-009", "stage": "built", "contracts": [], "later": {"status": "PASS"}, "from_the_future": null, "verification": "PASS"}`)
	if _, err := tk.Update(func(c *Cell) error { c.Stage = Verified; return nil }); err != nil {
		t.Fatal(err)
	}
	m := map[string]any{}
	if err := store.Read(tk.Path("cell.json"), &m); err != nil {
		t.Fatal(err)
	}
	if v, _ := m["later"].(map[string]any); v["status"] != "PASS" || m["verification"] != "PASS" {
		t.Errorf("a field lost: %v", m)
	}
	if _, ok := m["from_the_future"]; !ok || m["stage"] != "verified" || m["updated_at"] == "" {
		t.Errorf("%v", m)
	}
	var verification struct {
		Status string `json:"status"`
	}
	cell := cellOf(t, tk)
	if found, err := cell.Extra("later", &verification); !found || err != nil || verification.Status != "PASS" || cell.Verification.Value != "PASS" {
		t.Errorf("Extra: %v %v %+v", found, err, verification)
	}
	if _, ok := m["parked"]; ok {
		t.Error("an unset field is written")
	}
	_ = filepath.Join
}

func TestStagesFollowTheLine(t *testing.T) {
	t.Parallel()
	cases := []struct {
		from, to Stage
		ok       bool
	}{
		{SpecReady, Planned, true}, {Planned, Building, true}, {Building, Built, true}, {Built, Verified, true},
		{Verified, Approved, true}, {Approved, Merged, true}, {Blocked, Built, true}, {Interview, Built, false},
		{Merged, Building, false}, {Merged, Built, true}, {Closed, Merged, true}, {Closed, Built, false}, {Planned, SpecReady, true}, {Stage("odd"), Built, true}, {Built, Abandoned, true},
	}
	for _, c := range cases {
		if CanMove(c.from, c.to) != c.ok {
			t.Errorf("%s -> %s: want %v", c.from, c.to, c.ok)
		}
	}
	p := project(t)
	tk := ticket(t, p, "LOCAL-002")
	p.Write(".factory/worktrees/LOCAL-002/cell.json", `{"ticket_id": "LOCAL-002", "stage": "planned"}`)
	if _, err := tk.Move(Built, Verified); err == nil {
		t.Error("a move from a stage the ticket is not at")
	}
	if _, err := tk.Move(Planned, Merged); err == nil {
		t.Error("a move the line does not make")
	}
	if c, err := tk.Move(Planned, Building); err != nil || c.Stage != Building {
		t.Error(err)
	}
}
