package belt_test

import (
	"encoding/json/v2"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"mach/internal/cli"
	"mach/internal/factory/belt"
	"mach/internal/testkit"
)

// From 0.38.1's tests/test_amended_dependency.py (AmendedDependencyTest, MergedOnTheRemoteOnlyTest): a slice a person's
// amendment says is built first holds the ticket's build at its start until it is merged, quietly, and the ticket carries
// on by itself afterwards. Where the slice stands is intake's (Line.DependencyStanding); here a stand-in answers as it
// does, and records what it was asked.

// standings is the stand-in for intake's DependencyStanding.
type standings struct {
	mu    sync.Mutex
	local map[string]belt.Standing // as the local main shows it
	// onRef answers for a ref other than the local main (the remote's newer main); nil: as local.
	onRef func(ref string) map[string]belt.Standing
	asked []string // the refs asked, "" for the local main
}

func (s *standings) need(c *cli.Call, ids []string, ref string) (map[string]belt.Standing, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.asked = append(s.asked, ref)
	from := s.local
	if ref != "" && s.onRef != nil {
		from = s.onRef(ref)
	}
	out := map[string]belt.Standing{}
	for _, id := range ids {
		out[id] = from[id] // a slice the ledger does not know is the zero Standing: Known false
	}
	return out, nil
}

func ptrTo(s string) *string { return &s }

// setCell changes fields of LOCAL-001's cell.json.
func setCell(t *testing.T, p *testkit.Project, change func(m map[string]any)) {
	t.Helper()
	path := ".factory/worktrees/" + ticketID + "/cell.json"
	m := map[string]any{}
	if err := json.Unmarshal([]byte(p.Read(path)), &m); err != nil {
		t.Fatal(err)
	}
	change(m)
	p.Record(path, m)
}

// amended is LOCAL-001 planned, as slice SLICE-005 revision 1, with amendment 1 by Erin Eng adding depends (none: no
// amendment), a Gold audit, and the stand-in for where slices stand.
func amended(t *testing.T, s *standings, depends ...string) *testkit.Project {
	t.Helper()
	n := needs()
	n.DependencyStanding = s.need
	p := on(t, testkit.Fixture(t, "planned"), n)
	audit(p)
	setCell(t, p, func(m map[string]any) {
		m["slice_id"] = "SLICE-005"
		m["product"] = map[string]any{"slice_id": "SLICE-005", "revision": 1, "depends_on": []string{"SLICE-003"}}
		if len(depends) > 0 {
			m["amendments"] = []any{map[string]any{"n": 1, "by": "Erin Eng", "at": "2026-12-04T09:30:00+00:00", "decided_at": "2026-12-04T09:00:00+00:00",
				"words": "Build the dependency first, don't stall.", "summary": "SLICE-005 is built after SLICE-004.", "drafted_by": "the contract engineer",
				"base_revision": 1, "recorded_by": "terminal", "question": nil, "depends_added": depends, "from_sha256": strings.Repeat("a", 64),
				"to_sha256": strings.Repeat("b", 64), "commit": nil, "diff": "", "ids_removed": []string{}, "ids_added": []string{}, "moved": []any{},
				"effects_added": []string{}, "told": nil, "undone": nil}}
		}
	})
	return p
}

func building(ticket string) belt.Standing {
	return belt.Standing{Known: true, Status: "active", Stage: "building", TicketID: ptrTo(ticket)}
}

func TestThePlanStepTellsTheContractEngineerToPassDependsOn(t *testing.T) {
	t.Parallel()
	p := fixture(t, "groomed")
	setCell(t, p, func(m map[string]any) {
		m["amendment_open"] = map[string]any{"by": "Erin Eng", "at": "2026-12-04T09:00:00+00:00", "words": "Build the dependency first, don't stall.",
			"recorded_by": "terminal", "question": nil}
	})
	got := answer(p.Mach("next", ticketID))
	if s(got, "action") != "plan" || !strings.Contains(s(got, "prompt"), "--depends-on SLICE-NNN") || !strings.Contains(s(got, "prompt"), "never the spec's prose") {
		t.Fatalf("%v", got)
	}
}

func TestTheBuildWaitsQuietlyForADependencyAndCarriesOnOnceItIsMerged(t *testing.T) {
	t.Parallel()
	st := &standings{local: map[string]belt.Standing{"SLICE-004": building("13")}}
	p := amended(t, st, "SLICE-004")
	waiting := answer(p.Mach("next", ticketID))
	if s(waiting, "action") != "stop" || s(waiting, "needs") != "dependency" {
		t.Fatalf("%v", waiting)
	}
	for _, part := range []string{"SLICE-004 (#13) is being built", "added by amendment 1, decided by Erin Eng", ticketID + " carries on by itself once it is merged"} {
		if !strings.Contains(s(waiting, "reason"), part) {
			t.Errorf("the reason lacks %q: %s", part, s(waiting, "reason"))
		}
	}
	waits, _ := waiting["waits_for"].([]any)
	if len(waits) != 1 || waits[0].(map[string]any)["slice_id"] != "SLICE-004" || waits[0].(map[string]any)["state"] != "building" {
		t.Fatalf("%v", waiting["waits_for"])
	}
	if w := belt.NeedsWords("dependency", ticketID, ""); !strings.HasPrefix(w, "Nothing: its build starts by itself") {
		t.Error(w) // and no message is sent for it: decide TestADependencyWaitOffersBuildAnywayAndParkNeitherRecommendedAndIsQuiet
	}

	// SLICE-004 is merged: the ticket carries on by itself.
	st.local["SLICE-004"] = belt.Standing{Known: true, Integrated: true, Status: "integrated", TicketID: ptrTo("13")}
	if got := answer(p.Mach("next", ticketID)); got["stop"] != false || s(got, "action") != "build" {
		t.Fatalf("%v", got)
	}
}

func TestAParkedDependencySaysTheWaitDoesNotEndByItself(t *testing.T) {
	t.Parallel()
	parked := building("13")
	parked.Parked = true
	p := amended(t, &standings{local: map[string]belt.Standing{"SLICE-004": parked}}, "SLICE-004")
	got := answer(p.Mach("next", ticketID))
	if s(got, "needs") != "dependency" || !strings.Contains(s(got, "reason"), "SLICE-004 (#13) is parked") ||
		!strings.Contains(s(got, "reason"), "does not end by itself") || got["waits_for"].([]any)[0].(map[string]any)["state"] != "parked" {
		t.Fatalf("%v", got)
	}
}

func TestASliceTheLedgerDoesNotKnowHoldsNothing(t *testing.T) {
	t.Parallel()
	p := amended(t, &standings{local: map[string]belt.Standing{}}, "SLICE-099")
	if got := answer(p.Mach("next", ticketID)); s(got, "needs") == "dependency" || s(got, "action") != "build" {
		t.Fatalf("%v", got)
	}
}

func TestAPersonsWordToBuildAnywayEndsTheWait(t *testing.T) {
	t.Parallel()
	p := amended(t, &standings{local: map[string]belt.Standing{"SLICE-004": building("13")}}, "SLICE-004")
	setCell(t, p, func(m map[string]any) {
		m["dependency_waived"] = map[string]any{"slice": "SLICE-004", "slices": []string{"SLICE-004"}, "by": "Erin Eng", "at": "2026-12-04T10:00:00+00:00",
			"why": "The seat count is behind a flag; build it now.", "via": "terminal"}
	})
	if got := answer(p.Mach("next", ticketID)); got["stop"] != false || s(got, "action") != "build" {
		t.Fatalf("%v", got)
	}
}

func TestNothingChangesForATicketWithNoAmendment(t *testing.T) {
	t.Parallel()
	st := &standings{}
	p := amended(t, st)
	got := answer(p.Mach("next", ticketID))
	if got["stop"] != false || got["waits_for"] != nil || len(st.asked) != 0 {
		t.Fatalf("%v, the ledger was asked %d times", got, len(st.asked))
	}
}

// remoteAhead gives the project an origin whose main has one more commit than the local main, as a pull request merged
// there leaves it, and returns that commit.
func remoteAhead(t *testing.T, p *testkit.Project) string {
	t.Helper()
	bare := filepath.Join(t.TempDir(), "origin.git")
	p.Git("init", "-q", "--bare", "--initial-branch=main", bare)
	p.Git("remote", "add", "origin", bare)
	p.Git("push", "-q", "-u", "origin", "main")
	other := filepath.Join(filepath.Dir(bare), "other")
	p.GitIn(filepath.Dir(bare), "clone", "-q", bare, other)
	p.GitIn(other, "config", "user.name", "Other")
	p.GitIn(other, "config", "user.email", "other@example.com")
	os.WriteFile(filepath.Join(other, "seats.txt"), []byte("SLICE-004\n"), 0o644)
	p.GitIn(other, "add", "-A")
	p.GitIn(other, "commit", "-q", "-m", "Merge SLICE-004")
	p.GitIn(other, "push", "-q", "origin", "HEAD:main")
	return strings.TrimSpace(p.GitIn(other, "rev-parse", "HEAD"))
}

func TestADependencyMergedOnTheRemoteEndsTheWaitBeforeAnyonePulls(t *testing.T) {
	t.Parallel()
	st := &standings{local: map[string]belt.Standing{"SLICE-004": building("13")}}
	p := amended(t, st, "SLICE-004")
	merged := remoteAhead(t, p)
	st.onRef = func(ref string) map[string]belt.Standing {
		if ref == merged {
			return map[string]belt.Standing{"SLICE-004": {Known: true, Integrated: true, Status: "integrated", TicketID: ptrTo("13")}}
		}
		return st.local
	}
	before := strings.TrimSpace(p.Git("rev-parse", "HEAD"))
	got := answer(p.Mach("next", ticketID))
	if s(got, "needs") == "dependency" || s(got, "action") != "build" {
		t.Fatalf("%v (asked %v)", got, st.asked)
	}
	if strings.TrimSpace(p.Git("rev-parse", "HEAD")) != before {
		t.Error("the person's own main was moved")
	}
}

func TestWithTheFetchTurnedOffOnlyTheLocalMainIsRead(t *testing.T) {
	t.Parallel()
	st := &standings{local: map[string]belt.Standing{"SLICE-004": building("13")}}
	p := amended(t, st, "SLICE-004")
	merged := remoteAhead(t, p)
	st.onRef = func(ref string) map[string]belt.Standing {
		if ref == merged {
			return map[string]belt.Standing{"SLICE-004": {Known: true, Integrated: true, Status: "integrated", TicketID: ptrTo("13")}}
		}
		return st.local
	}
	p.Record(".factory/config.json", map[string]any{"build": map[string]any{"fetch_main": false}})
	if got := answer(p.Mach("next", ticketID)); s(got, "needs") != "dependency" {
		t.Fatalf("%v (asked %v)", got, st.asked)
	}
}
