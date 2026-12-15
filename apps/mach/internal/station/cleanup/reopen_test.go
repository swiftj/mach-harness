package cleanup

import (
	"encoding/json/v2"
	"os"
	"slices"
	"strings"
	"testing"

	"mach/internal/workspace"
)

const keptName = ".factory/archive/kept/LOCAL-001.tar.gz"

func (s *scene) stage() string {
	s.t.Helper()
	var c map[string]any
	if err := json.Unmarshal([]byte(s.Read(".factory/worktrees/LOCAL-001/cell.json")), &c); err != nil {
		s.t.Fatal(err)
	}
	stage, _ := c["stage"].(string)
	return stage
}

// sentBackAndLandedAgain is a reopened ticket a person sent back after its landing, fixed on the same branch and merged again.
func (s *scene) sentBackAndLandedAgain(firstTip string) {
	s.t.Helper()
	s.cell(map[string]any{"stage": "built", "landed_before": []any{map[string]any{"head": firstTip, "sent_back_by": "Ana", "sent_back_at": "2026-12-05T10:00:00+00:00"}}})
	s.inWork("app/invite.py", "def invite(email):\n    return 'sent to ' + email\n")
	s.GitIn(s.work, "add", "-A")
	s.GitIn(s.work, "commit", "-q", "-m", "the fix a person's review asked for")
	s.Git("merge", "--no-ff", "-q", "-m", "Merge LOCAL-001 again", branch)
	s.cell(map[string]any{"stage": "merged", "merged": map[string]any{"commit": s.Git("rev-parse", "main"), "at": "2026-12-06T10:00:00+00:00", "method": "local",
		"landed_commit": s.Git("rev-parse", branch)}})
}

func TestAMergedTicketKeepsAWayBackAndOpensAgain(t *testing.T) {
	t.Parallel()
	s := newScene(t)
	s.mergedByTheLine()
	tip := s.Git("rev-parse", branch)
	p := s.ok("plan", "LOCAL-001")
	if p.str("way_back.folder") != keptName || p.str("way_back.ref") != "refs/mach/landed/LOCAL-001" || p.str("way_back.commit") != tip ||
		!strings.Contains(p.str("way_back.why"), "a review that arrives later can be sent back to this ticket") {
		t.Fatal(p.get("way_back"))
	}
	done := s.ok("run", "LOCAL-001")
	s.noArchive(done) // the kept copy is not an archive: nothing in .factory/archive/*.tar.gz, the record's archive null
	if done.str("way_back.folder") != keptName || s.Exists(".factory/worktrees/LOCAL-001") || strings.Contains(s.branches(), branch) ||
		s.Git("rev-parse", "refs/mach/landed/LOCAL-001") != tip {
		t.Fatal(done)
	}
	m, err := ArchiveMembers(s.Path(keptName))
	if err != nil || !has(m, "LOCAL-001/cell.json") || !has(m, "LOCAL-001/intent.md") || slices.ContainsFunc(m, func(n string) bool { return strings.HasPrefix(n, "LOCAL-001/repo") }) {
		t.Fatal(m, err)
	}

	again := s.ok("reopen", "LOCAL-001")
	if again.str("status") != "REOPENED" || again.get("reopened") != true || again.str("branch") != branch || again.str("tip") != tip || again.str("from") != keptName ||
		again.get("checkout_made") != true || again.str("checkout") != "worktree" {
		t.Fatal(again)
	}
	if s.stage() != "merged" || s.Git("rev-parse", branch) != tip || s.GitIn(s.work, "rev-parse", "HEAD") != tip || !s.Exists(".factory/worktrees/LOCAL-001/intent.md") ||
		!strings.Contains(s.Read(".factory/worktrees/LOCAL-001/lifecycle.jsonl"), `"gate":"cleanup.reopen"`) || !s.Exists(keptName) {
		t.Fatal("not opened again as it was")
	}
	// Opened again, it is neither broken nor finished to orphans, and forget leaves it alone.
	var orphans answer
	s.Mach("cleanup", "orphans", "--prune").OK().Into(&orphans)
	if len(orphans.list("orphans")) != 0 || !s.Exists(".factory/worktrees/LOCAL-001/repo") {
		t.Fatal(orphans)
	}
	s.refused("ticket-open", "forget", "LOCAL-001")

	// A second reopen has nothing to do, but makes a checkout that went missing.
	if a := s.ok("reopen", "LOCAL-001"); a.str("status") != "NOTHING_TO_DO" || a.get("reopened") != false || a.get("checkout_made") != false {
		t.Fatal(a)
	}
	s.Git("worktree", "remove", "--force", s.work)
	if a := s.ok("reopen", "LOCAL-001"); a.str("status") != "NOTHING_TO_DO" || a.get("checkout_made") != true || !s.Exists(".factory/worktrees/LOCAL-001/repo") {
		t.Fatal(a)
	}
}

func TestASecondCleanupOfTheSameTicketWorksAsTheFirst(t *testing.T) {
	t.Parallel()
	t.Run("no archive: the kept copy and the commit are replaced", func(t *testing.T) {
		s := newScene(t)
		s.mergedByTheLine()
		first := s.Git("rev-parse", branch)
		s.ok("run", "LOCAL-001")
		s.ok("reopen", "LOCAL-001")
		s.sentBackAndLandedAgain(first)
		second := s.Git("rev-parse", branch)
		done := s.ok("run", "LOCAL-001")
		records := s.records()
		if len(records) != 2 || records[0].get("follow_on") != nil || records[1].get("follow_on") != 1.0 || done.get("record.follow_on") != 1.0 {
			t.Fatal(records)
		}
		if s.Git("rev-parse", "refs/mach/landed/LOCAL-001") != second || s.Exists(".factory/worktrees/LOCAL-001") {
			t.Fatal("the commit kept is not the latest")
		}
		cell, err := ReadMember(s.Path(keptName), "LOCAL-001/cell.json")
		if err != nil || !strings.Contains(string(cell), "landed_before") {
			t.Fatal("the kept copy is not the latest", string(cell), err)
		}
		if a := s.ok("reopen", "LOCAL-001"); a.str("tip") != second {
			t.Fatal(a)
		}
	})
	t.Run("archives kept: a second archive, read back by reopen", func(t *testing.T) {
		s := newScene(t)
		s.mergedByTheLine()
		first := s.Git("rev-parse", branch)
		s.ok("run", "LOCAL-001") // no archive yet: a kept copy
		s.ok("reopen", "LOCAL-001")
		s.configure(`{"cleanup": {"archive": "all"}}`)
		s.Write(".factory/archive/LOCAL-001.tar.gz", "an archive from before")
		s.sentBackAndLandedAgain(first)
		done := s.ok("run", "LOCAL-001")
		if done.str("archive") != ".factory/archive/LOCAL-001-2.tar.gz" || done.str("way_back.folder") != ".factory/archive/LOCAL-001-2.tar.gz" || s.Exists(keptName) {
			t.Fatal(done)
		}
		if a := s.ok("reopen", "LOCAL-001"); a.str("from") != ".factory/archive/LOCAL-001-2.tar.gz" || s.stage() != "merged" {
			t.Fatal(a)
		}
	})
}

func TestReopenOnAClone(t *testing.T) {
	t.Parallel()
	s := newScene(t)
	s.mergedByTheLine()
	s.ok("run", "LOCAL-001")
	s.configure(`{"workspace": {"isolation": "clone"}}`)
	a := s.ok("reopen", "LOCAL-001")
	if a.str("checkout") != "clone" || !workspace.IsClone(s.work) || !strings.Contains(s.Read(".factory/worktrees/LOCAL-001/cell.json"), `"checkout": "clone"`) {
		t.Fatal(a)
	}
}

func TestReopenRefusesWhatCannotBeOpenedAgain(t *testing.T) {
	t.Parallel()
	next := `/mach new "A small change to what LOCAL-001 landed: <the review, in your words>"`
	t.Run("cleaned up before a way back was kept", func(t *testing.T) {
		s := newScene(t)
		s.mergedByTheLine()
		s.ok("run", "LOCAL-001")
		s.Git("update-ref", "-d", "refs/mach/landed/LOCAL-001")
		if err := os.Remove(s.Path(keptName)); err != nil {
			t.Fatal(err)
		}
		msg := s.refused("nothing-kept", "reopen", "LOCAL-001")
		if !strings.Contains(msg, "were removed when it was cleaned up") || !strings.Contains(msg, next) || s.Exists(".factory/worktrees/LOCAL-001") {
			t.Fatal(msg)
		}
	})
	t.Run("abandoned", func(t *testing.T) {
		s := newScene(t)
		s.worked()
		s.ok("run", "LOCAL-001", "--abandon", "The customer withdrew the request.")
		if msg := s.refused("ticket-abandoned", "reopen", "LOCAL-001"); !strings.Contains(msg, "was abandoned") || !strings.Contains(msg, next) {
			t.Fatal(msg)
		}
	})
	t.Run("never cleaned up here", func(t *testing.T) {
		s := newScene(t)
		if err := os.RemoveAll(s.root); err != nil {
			t.Fatal(err)
		}
		if msg := s.refused("no-cell", "reopen", "LOCAL-001"); !strings.Contains(msg, next) {
			t.Fatal(msg)
		}
	})
	t.Run("abandoning a reopened ticket keeps nothing of its way back", func(t *testing.T) {
		s := newScene(t)
		s.mergedByTheLine()
		s.ok("run", "LOCAL-001")
		s.ok("reopen", "LOCAL-001")
		s.ok("run", "LOCAL-001", "--abandon", "The review asked for something else entirely.")
		if s.Exists(keptName) || len(s.refs()) != 0 {
			t.Fatal("the way back is still kept", s.refs())
		}
	})
}

// Landed is what the Factory Floor offers a review after landing for: a ticket closed out as merged with its folder
// kept, newest first; never one cleaned up without a way back, one abandoned, or one open again.
func TestLandedListsOnlyTicketsThatCanBeOpenedAgain(t *testing.T) {
	t.Parallel()
	s := newScene(t)
	s.mergedByTheLine()
	s.ok("run", "LOCAL-001")
	runs := s.Read(".factory/archive/runs.jsonl")
	s.Write(".factory/archive/runs.jsonl", runs+
		`{"ticket_id": "LOCAL-002", "outcome": "merged", "closed_at": "2026-11-01T09:00:00+00:00"}`+"\n"+ // before 0.51.0: nothing kept
		`{"ticket_id": "LOCAL-003", "outcome": "abandoned", "closed_at": "2026-12-01T09:00:00+00:00"}`+"\n"+
		`{"ticket_id": "LOCAL-004", "outcome": "merged", "closed_at": "2099-01-01T09:00:00+00:00", "archive": ".factory/archive/LOCAL-004.tar.gz"}`+"\n")
	s.Write(".factory/archive/LOCAL-004.tar.gz", "an archive")
	s.Write(".factory/archive/kept/LOCAL-003.tar.gz", "left behind")
	var ids []string
	for _, k := range Landed(s.Dir, 0) {
		ids = append(ids, k.TicketID)
	}
	if !slices.Equal(ids, []string{"LOCAL-004", "LOCAL-001"}) {
		t.Fatal(ids)
	}
	if got := Landed(s.Dir, 1); len(got) != 1 || got[0].TicketID != "LOCAL-004" {
		t.Fatal(got)
	}
	s.ok("reopen", "LOCAL-001")
	if got := Landed(s.Dir, 0); len(got) != 1 || got[0].TicketID != "LOCAL-004" {
		t.Fatal("a ticket open again is listed", got)
	}
}
