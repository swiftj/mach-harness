package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// 0.38.0: a lane that waits for a free builder place says why. The build station writes build.json
// lanes.waiting when lanes-open hands out fewer lanes than could start, and sets it to null when no
// lane waits; the record is written here by hand, as the station writes it.

const waitingWhy = "Lane L3 waits for a free builder place: 5 of 5 are in use, by tickets 12 and 14 and by lanes L1 and L2 of this ticket (factory.max_builders)."

// withWaiting rewrites T-3's build.json with lanes.waiting set to w (nil writes null).
func withWaiting(t *testing.T, root string, w any) {
	t.Helper()
	path := filepath.Join(root, ".factory/worktrees/T-3/build.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var b map[string]any
	if err := json.Unmarshal(data, &b); err != nil {
		t.Fatal(err)
	}
	b["lanes"].(map[string]any)["waiting"] = w
	writeJSONFile(t, path, b)
}

func TestALaneThatWaitsForABuilderPlaceSaysWhy(t *testing.T) {
	h := start(t, config{events: laneEvents()})
	openLanesCell(t, h.root)
	withWaiting(t, h.root, map[string]any{
		"at": "2026-11-24T10:05:00+00:00", "lanes": []any{"L3", "L9", "lane three", "L3"}, "granted": 2, "max_builders": 5, "used_by_others": 3,
		"other_tickets": []any{"12", "14", "../etc", 7, prose}, "why": waitingWhy, "detail": prose,
	})
	d, body := cellWith(t, h, "T-3")
	noProse(t, body)
	l := lanesOfReply(t, d)
	w, ok := l["waiting"].(map[string]any)
	if !ok {
		t.Fatalf("no waiting record: %v", l["waiting"])
	}
	want := map[string]any{"at": "2026-11-24T10:05:00Z", "lanes": []any{"L3"}, "granted": float64(2), "max_builders": float64(5), "used_by_others": float64(3),
		"other_tickets": []any{"12", "14"}, "why": waitingWhy}
	if !reflect.DeepEqual(w, want) {
		t.Fatalf("waiting:\n got %v\nwant %v", w, want)
	}
	// The lane itself still says it waits for a free place, as before; the others are at work.
	if l3 := laneByName(t, l, "L3"); l3["waiting"] != "free-place" || l3["status"] != "planned" {
		t.Errorf("L3: %v", l3)
	}
	if l1 := laneByName(t, l, "L1"); l1["waiting"] != nil {
		t.Errorf("L1 is at work: %v", l1)
	}
}

func TestNoWaitingRecordLeavesALaneNotStartedAsBefore(t *testing.T) {
	h := start(t, config{events: laneEvents()})
	openLanesCell(t, h.root)
	_, before := cellWith(t, h, "T-3")
	l := lanesOfReply(t, func() map[string]any { d, _ := cellWith(t, h, "T-3"); return d }())
	if l["waiting"] != nil {
		t.Fatalf("a waiting record from nowhere: %v", l["waiting"])
	}
	// The station sets it to null when no lane waits: the reply is the same as with no record at all.
	withWaiting(t, h.root, nil)
	if _, after := cellWith(t, h, "T-3"); string(before) != string(after) {
		t.Fatalf("a null waiting record changed the reply:\n%s\n%s", before, after)
	}
	// A record that names no lane of this build says nothing; so does one whose sentence is not text.
	withWaiting(t, h.root, map[string]any{"lanes": []any{"L9"}, "why": waitingWhy})
	if l := lanesOfReply(t, func() map[string]any { d, _ := cellWith(t, h, "T-3"); return d }()); l["waiting"] != nil {
		t.Errorf("a record naming no lane of the build: %v", l["waiting"])
	}
	withWaiting(t, h.root, map[string]any{"lanes": []any{"L3"}, "why": 42})
	l = lanesOfReply(t, func() map[string]any { d, _ := cellWith(t, h, "T-3"); return d }())
	if w := l["waiting"].(map[string]any); w["why"] != nil || !reflect.DeepEqual(w["lanes"], []any{"L3"}) || w["granted"] != nil || !reflect.DeepEqual(w["other_tickets"], []any{}) {
		t.Errorf("a record without its sentence: %v", w)
	}
	if l3 := laneByName(t, l, "L3"); l3["waiting"] != "free-place" {
		t.Errorf("L3, not started, waits as before: %v", l3)
	}
}

func TestAWaitingRecordIsNotServedOnceTheLanesAreJoined(t *testing.T) {
	h := start(t, config{events: laneEvents(laneGate(30000, "build.join", "passed", nil, nil))})
	joinedCell(t, h.root, false, false)
	withWaiting(t, h.root, map[string]any{"lanes": []any{"L2"}, "why": waitingWhy})
	d, _ := cellWith(t, h, "T-3")
	if l := lanesOfReply(t, d); l["waiting"] != nil {
		t.Fatalf("a waiting record after the join: %v", l["waiting"])
	}
}
