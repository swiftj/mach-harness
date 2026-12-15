package belt_test

import (
	"context"
	"encoding/json/v2"
	"os"
	"strings"
	"testing"

	"mach/internal/testkit"
)

// edit changes fields of a JSON record in the ticket's folder, keeping the others.
func edit(t *testing.T, p *testkit.Project, name string, changes map[string]any) {
	t.Helper()
	path := p.Path(".factory", "worktrees", ticketID, name)
	m := map[string]any{}
	if data, err := os.ReadFile(path); err == nil {
		if err := json.Unmarshal(data, &m); err != nil {
			t.Fatal(err)
		}
	}
	for k, v := range changes {
		m[k] = v
	}
	p.Record(".factory/worktrees/"+ticketID+"/"+name, m)
}

// 0.51.0: people asked for changes on the pull request. The line stops for a person; it never tries the merge again.
func TestAPullRequestWithChangesRequestedStopsForAPerson(t *testing.T) {
	t.Parallel()
	p := fixture(t, "approved")
	edit(t, p, "cell.json", map[string]any{"stage": "pr-open", "pull_request": "https://github.com/acme/app/pull/7",
		"pull_request_review": map[string]any{"pull_request": "https://github.com/acme/app/pull/7", "decision": "CHANGES_REQUESTED",
			"by": []string{"rivera", "kim"}, "head": "abc", "at": "2026-12-14T10:00:00Z"}})
	got := answer(p.Mach("next", ticketID))
	if s(got, "action") != "stop" || s(got, "needs") != "changes-requested" {
		t.Fatalf("%v", got)
	}
	if !strings.Contains(s(got, "reason"), "asked for on the pull request by rivera, kim") || !strings.HasSuffix(s(got, "command"), "decide "+ticketID) {
		t.Fatalf("%v", got)
	}
	if digest, _ := got["digest"].(map[string]any); !strings.Contains(s(digest, "needs_person"), "merge it anyway") {
		t.Fatalf("digest: %v", digest)
	}
	// Approved on the platform: the merge station checks it again, as before.
	edit(t, p, "cell.json", map[string]any{"pull_request_review": nil})
	if got := answer(p.Mach("next", ticketID)); s(got, "action") != "merge" {
		t.Fatalf("%v", got)
	}
}

// A landed ticket a person sent back is a ticket at built like any other sent back: the builder revises it, and its own
// earlier landing on main is never taken for another copy's.
func TestALandedTicketSentBackIsRevisedNotLandedElsewhere(t *testing.T) {
	t.Parallel()
	n := needs()
	n.AlreadyLanded = func(context.Context, string, string, string, []string) string {
		return "SLICE-001 was already shipped from another Factory."
	}
	p := on(t, testkit.Fixture(t, "approved"), n)
	repo := p.Path(".factory", "worktrees", ticketID, "repo")
	head := strings.TrimSpace(p.GitIn(repo, "rev-parse", "HEAD"))
	findings := p.Path(".factory", "worktrees", ticketID, "review", "round-1", "person-findings.md")
	p.Write(".factory/worktrees/"+ticketID+"/review/round-1/person-findings.md", "# Sent back after it landed\n\n1. **Review by rivera.**\n")
	edit(t, p, "cell.json", map[string]any{"stage": "built", "review": "REJECTED",
		"product":       map[string]any{"slice_id": "SLICE-001", "digest": nil, "spec_sha256": "abc"},
		"landed_before": []any{map[string]any{"head": head, "sent_back_by": "Dana Smith", "sent_back_at": "2026-12-14T10:00:00Z"}}})
	edit(t, p, "review/decision.json", map[string]any{"outcome": "REJECTED", "rejected_by": "a person", "head": head, "findings": findings})
	got := answer(p.Mach("next", ticketID))
	if s(got, "action") != "revise" || !strings.Contains(s(got, "reason"), "A person sent this build back") || s(got, "findings") != findings {
		t.Fatalf("%v", got)
	}
	if strings.Contains(flat(got["warnings"]), "already shipped") {
		t.Fatalf("its own landing is taken for another copy's: %v", got["warnings"])
	}
	// Without the earlier landing on the record, the same ticket would be taken for a copy that landed elsewhere.
	edit(t, p, "cell.json", map[string]any{"landed_before": nil})
	p.GitIn(repo, "commit", "-q", "--allow-empty", "-m", "a fix")
	edit(t, p, "review/decision.json", map[string]any{"head": strings.TrimSpace(p.GitIn(repo, "rev-parse", "HEAD"))})
	if got := answer(p.Mach("next", ticketID)); !strings.Contains(flat(got["warnings"]), "already shipped") {
		t.Fatalf("the stand-in is not asked: %v", got)
	}
}
