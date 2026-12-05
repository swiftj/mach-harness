package joined_test

import (
	"encoding/json/v2"
	"strings"
	"testing"

	"mach/internal/factory/supervise/executor"
)

// The belt's needs joined to the real parts: each command below refused under not-joined, or left the field out, before.

// adr new --baseline drafts a required topic from the evidence adr baseline recorded, and the record says which ADR
// drafted it (baseline.py baseline_evidence and record_baseline_draft).
func TestADRNewBaselineDraftsFromTheRecordedEvidence(t *testing.T) {
	t.Parallel()
	p := fixture(t, "groomed")
	// The fixture's baseline ADR covers the default topics; the project requires one more, which nothing covers yet.
	p.Record(".factory/config.json", map[string]any{"adr": map[string]any{
		"required_topics": []string{"language", "framework", "storage", "testing", "deployment", "coding-standards", "observability"}}})
	draft := []string{"adr", "new", "--baseline", "observability", "--title", "Keep invitations in SQLite", "--context",
		"Invitations must survive a restart of the service.", "--decision", "SQLite in one file, because one process writes."}

	// Before the baseline is gathered there is no evidence: refused under the baseline's own code, never not-joined.
	if msg, _ := p.Mach(draft...).Refused("adr-baseline-draft"); !strings.Contains(msg, "adr baseline first") {
		t.Fatalf("%s", msg)
	}
	p.Mach("adr", "baseline").OK()
	written := answerOf(p.Mach(draft...))
	if written["status"] != "WRITTEN" || written["baseline_topic"] != "observability" {
		t.Fatalf("%v", written)
	}
	var record struct {
		Topics map[string]struct {
			ADR map[string]string `json:"adr"`
		} `json:"topics"`
	}
	if err := json.Unmarshal([]byte(p.Read(".factory/adr-baseline.json")), &record); err != nil {
		t.Fatal(err)
	}
	if got := record.Topics["observability"].ADR; got["id"] != written["id"] || got["file"] != written["file"] {
		t.Fatalf("the record says %v for %v", got, written)
	}
	// Not a required topic: refused, nothing written.
	p.Mach("adr", "new", "--baseline", "weather", "--title", "Keep invitations in SQLite", "--context", "Invitations must survive a restart.",
		"--decision", "SQLite in one file, because one process writes.").Refused("adr-baseline-draft")
}

// adr list reads the published technical needs, so it carries the serves flags; adr new --serves asks them too.
func TestADRListAndServesReadThePublishedNeeds(t *testing.T) {
	t.Parallel()
	p := fixture(t, "groomed")
	listed := answerOf(p.Mach("adr", "list"))
	if _, ok := listed["serves_flags"]; !ok {
		t.Fatalf("adr list has no serves_flags: %v", listed)
	}
	p.Mach("adr", "new", "--serves", "TN-01", "--option", "SQLite", "--option", "Postgres", "--title", "Keep invitations in SQLite",
		"--context", "Invitations must survive a restart.", "--decision", "SQLite in one file, because one process writes.").Refused("adr-serves")
}

// status says when no Factory execution can start on this machine, with the tickets it gave back (executor
// read_cannot_start).
func TestStatusSaysTheFactoryCannotStartHere(t *testing.T) {
	t.Parallel()
	p := fixture(t, "building")
	executor.RecordCannotStart(p.Dir, "managed-settings", "The organization's settings switch --plugin-dir off.", "probe", p.Now(),
		func(r *executor.CannotStart) { r.GivenBack = []string{"LOCAL-001"} })
	var status struct {
		RunsHere *struct {
			Why       string   `json:"why"`
			GivenBack []string `json:"given_back"`
		} `json:"runs_here"`
	}
	p.Mach("status").OK().Into(&status)
	if status.RunsHere == nil || !strings.Contains(status.RunsHere.Why, "plugin-dir") || len(status.RunsHere.GivenBack) != 1 {
		t.Fatalf("%+v", status.RunsHere)
	}
}

// next's digest says where a building ticket's time went (timing.facts), and for a build in lanes one sentence about
// them (explain.lanes_line).
func TestNextDigestSaysWhereTheTimeWentAndHowTheLanesStand(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		fixture string
		check   func(d map[string]any) bool
	}{
		{"building", func(d map[string]any) bool { lines, _ := d["time"].([]any); return len(lines) > 0 }},
		{"lanes-open", func(d map[string]any) bool { s, _ := d["lanes"].(string); return s != "" }},
	} {
		t.Run(c.fixture, func(t *testing.T) {
			t.Parallel()
			p := fixture(t, c.fixture)
			next := answerOf(p.Mach("next", "LOCAL-001"))
			d, _ := next["digest"].(map[string]any)
			if !c.check(d) {
				t.Fatalf("%v", d)
			}
		})
	}
}
