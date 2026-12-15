package intake

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	"mach/internal/issues/rules"
)

// TestASliceMovedToAnotherEpicFollowsWithoutBeingTakenAgain (0.52.0): Product Studio moves a ready slice to another
// epic by rewriting its issue's marker and its sub-issue parent. The next intake lists it under the new epic, at the
// same revision and ticket: nothing is created, updated or reissued, and no event is written.
func TestASliceMovedToAnotherEpicFollowsWithoutBeingTakenAgain(t *testing.T) {
	w := newPIWorld(t)
	first := w.epic()
	var second int
	w.gh(func(g *piGH) {
		second = int(g.newIssue("Invite teammates by email", piMust(rules.EpicIssueBody("EPIC-002", []string{"An invited teammate joins"}, nil, false)), "mach:epic").Number)
	})
	number := w.ready("SLICE-001", piReady{epic: first})
	w.intake()
	ticket, events := w.entry("SLICE-001")["ticket_id"], len(w.events())
	w.change(number, func(i *piIssue) {
		i.Body = strings.Replace(i.Body, "epic=#"+strconv.Itoa(first)+" ", "epic=#"+strconv.Itoa(second)+" ", 1)
	})
	w.gh(func(g *piGH) {
		old, made := g.Issues[strconv.Itoa(first)], g.Issues[strconv.Itoa(second)]
		old.SubIssues = slices.DeleteFunc(old.SubIssues, func(n int64) bool { return n == int64(number) })
		made.SubIssues = append(made.SubIssues, int64(number))
	})
	again := w.intake()
	if len(again.Created) != 0 || len(again.Updated) != 0 || len(again.NotAccepted) != 0 || !slices.Equal(again.EpicMoved, []string{"SLICE-001"}) {
		t.Fatalf("%+v", again)
	}
	e := w.entry("SLICE-001")
	if ep := e["epic"].(map[string]any); ep["epic_id"] != "EPIC-002" || ep["issue"] != float64(second) || ep["title"] != "Invite teammates by email" {
		t.Fatalf("%v", ep)
	}
	if e["ticket_id"] != ticket || e["revision"] != float64(1) {
		t.Fatalf("taken again: %v", e)
	}
	if len(w.events()) != events {
		t.Fatalf("events written: %v", w.eventTypes()[events:])
	}
	if still := w.intake(); len(still.EpicMoved) != 0 {
		t.Fatalf("moved twice: %+v", still)
	}
	listed := ""
	for _, ep := range progressOf(t, w.p).Epics {
		for _, s := range ep.Slices {
			if s.SliceID == "SLICE-001" {
				listed = deref(ep.EpicID)
			}
		}
	}
	if listed != "EPIC-002" {
		t.Fatalf("progress lists it under %q", listed)
	}
}
