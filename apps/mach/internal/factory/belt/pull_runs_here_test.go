package belt_test

import (
	"encoding/json/v2"
	"slices"
	"strings"
	"testing"

	"mach/internal/factory/belt"
	"mach/internal/factory/supervise/executor"
	"mach/internal/testkit"
)

// From 0.38.1's tests/test_pull_runs_here.py StatusSaysItRunsHereTest: the status says once that the work runs here when no
// Factory execution can start, naming the open tickets the Factory gave back. The record is the executor's; the need
// stands in as the program joins it (executor.ReadCannotStart).

func TestTheStatusSaysTheWorkRunsHereAndNamesWhatCameBack(t *testing.T) {
	t.Parallel()
	n := needs()
	n.CannotStart = func(project string) *belt.CannotStart {
		found := executor.ReadCannotStart(project)
		if found == nil {
			return nil
		}
		return &belt.CannotStart{Why: found.Why, At: found.At, GivenBack: found.GivenBack}
	}
	p := on(t, testkit.Fixture(t, "planned"), n)
	if got := answer(p.Mach("status")); got["runs_here"] != nil {
		t.Fatalf("nothing recorded, nothing said: %v", got["runs_here"])
	}
	executor.RecordCannotStart(p.Dir, "plugin-dir-off", "The organization's settings switch off --plugin-dir.", "execution", p.Now(),
		func(c *executor.CannotStart) { c.GivenBack = []string{ticketID, "99"} })
	got := answer(p.Mach("status"))
	said, _ := got["runs_here"].(map[string]any)
	if said == nil {
		t.Fatalf("said: %v", got)
	}
	var back []string
	raw, _ := json.Marshal(said["given_back"])
	_ = json.Unmarshal(raw, &back)
	if !slices.Equal(back, []string{ticketID}) {
		t.Errorf("a ticket that is no longer open is not named: %v", back)
	}
	words := s(said, "in_words")
	if !strings.Contains(words, "the work runs here, in this conversation") || !strings.Contains(words, "It gave back "+ticketID+", which is carried on here.") ||
		strings.Contains(words, "/mach") {
		t.Errorf("in words: %q", words)
	}
	if s(said, "why") != "The organization's settings switch off --plugin-dir." || s(said, "since") == "" {
		t.Errorf("why and since: %v", said)
	}
	// A supervised execution is told nothing of it.
	execution := "x0000000000ab"
	p.Record(".factory/intake/ledger.json", map[string]any{"schema_version": 2, "slices": map[string]any{},
		"supervisor": map[string]any{"executions": map[string]any{execution: map[string]any{"execution_id": execution, "ticket_id": ticketID, "state": "started"}}}})
	p.Env["MACH_EXECUTION_ID"] = execution
	if got := answer(p.Mach("status")); got["runs_here"] != nil {
		t.Errorf("inside an execution: %v", got["runs_here"])
	}
}
