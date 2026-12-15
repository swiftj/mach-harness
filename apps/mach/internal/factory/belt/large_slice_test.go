package belt_test

import (
	"strings"
	"testing"
)

// largePlan is a planned ticket whose plan check measured 58 product files in 19 tasks.
func largePlan(t *testing.T, accepted map[string]any) map[string]any {
	t.Helper()
	size := map[string]any{"tasks": 19, "files": 70, "product_files": 58, "test_files": 12, "requirements": 9, "at": "2026-12-04T09:00:00+00:00",
		"large": []any{map[string]any{"measure": "files", "count": 58, "limit": 40}, map[string]any{"measure": "tasks", "count": 19, "limit": 15}}}
	if accepted != nil {
		size["accepted"] = accepted
	}
	return size
}

// 0.52.0: a plan past the project's size for one review stops once before the build, for a person, with its numbers and
// what to do next; a person's word, a hardening label or the setting lets it build.
func TestALargePlanWaitsForAPersonOnceBeforeItsBuild(t *testing.T) {
	t.Parallel()
	p := fixture(t, "planned")
	audit(p)
	edit(t, p, "cell.json", map[string]any{"plan_size": largePlan(t, nil)})
	got := answer(p.Mach("next", ticketID))
	if s(got, "action") != "stop" || s(got, "needs") != "large-slice" || !strings.HasSuffix(s(got, "command"), "decide "+ticketID) {
		t.Fatalf("%v", got)
	}
	want := "This plan touches 58 product files in 19 tasks, past this project's size for one review (40 files, 15 tasks). A slice this size " +
		"makes a pull request a person cannot review well. A person decides before the build starts: build it as planned, or split the slice"
	if !strings.HasPrefix(s(got, "reason"), want) {
		t.Fatalf("%q", s(got, "reason"))
	}
	if digest, _ := got["digest"].(map[string]any); !strings.Contains(s(digest, "needs_person"), "split the slice") {
		t.Fatalf("digest: %v", digest)
	}

	// A person built it as planned: never stopped for its size again, unless a later plan grows by half again.
	edit(t, p, "cell.json", map[string]any{"plan_size": largePlan(t, map[string]any{"by": "Dana Smith", "at": "2026-12-04T10:00:00+00:00",
		"via": "terminal", "product_files": 58, "tasks": 19, "requirements": 9})})
	if got := answer(p.Mach("next", ticketID)); s(got, "action") != "build" {
		t.Fatalf("accepted: %v", got)
	}
	edit(t, p, "cell.json", map[string]any{"plan_size": largePlan(t, map[string]any{"by": "Dana Smith", "at": "2026-12-04T10:00:00+00:00",
		"via": "terminal", "product_files": 38, "tasks": 19, "requirements": 9})})
	if got := answer(p.Mach("next", ticketID)); s(got, "needs") != "large-slice" {
		t.Fatalf("grown by half again since it was accepted: %v", got)
	}

	// The setting off: it is only said, never a stop.
	p.Record(".factory/config.json", map[string]any{"plan": map[string]any{"size": map[string]any{"stop": false}}})
	if got := answer(p.Mach("next", ticketID)); s(got, "action") != "build" {
		t.Fatalf("plan.size.stop false: %v", got)
	}
	p.Record(".factory/config.json", map[string]any{})

	// A hardening ticket is never stopped for its size.
	p.Record(".factory/inbox/"+ticketID+".json", map[string]any{"ticket_id": ticketID, "labels": []string{"repo-hardening"}})
	if got := answer(p.Mach("next", ticketID)); s(got, "action") != "build" {
		t.Fatalf("hardening: %v", got)
	}
}
