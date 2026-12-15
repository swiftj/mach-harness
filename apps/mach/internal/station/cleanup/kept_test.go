package cleanup

import (
	"encoding/json/v2"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"mach/internal/store"
)

func (s *scene) noArchive(done answer) {
	s.t.Helper()
	if done.get("archive") != nil || len(s.tarballs()) != 0 || done.get("record.archive") != nil || done.get("record.archive_kept.kept") != false {
		s.t.Fatalf("an archive was kept: %v", done)
	}
	if rs := s.records(); rs[len(rs)-1].get("archive") != nil {
		s.t.Fatal("runs.jsonl is appended to whatever the setting")
	}
}

func TestTheDefaultKeepsNoArchiveForATicketNoPersonDecidedOn(t *testing.T) {
	t.Parallel()
	s := newScene(t)
	s.mergedByTheLine()
	p := s.ok("plan", "LOCAL-001")
	if len(p.get("raised_to_person").(map[string]any)) != 0 || p.get("archive_decision.kept") != false || p.str("archive_decision.setting") != "none" || p.get("would.archive") != nil {
		t.Fatal(p)
	}
	done := s.ok("run", "LOCAL-001")
	s.noArchive(done)
	got, _ := json.Marshal(done.get("record.archive_kept"), json.Deterministic(true))
	if string(got) != `{"chosen_by":"setting","kept":false,"published":null,"reason":"The evidence files were not kept after cleanup: the project keeps no archives (cleanup.archive is \"none\").","setting":"none"}` {
		t.Fatal(string(got))
	}
	sameKeys(t, answer(done.get("record").(map[string]any)))
	if done.get("branch_deleted") != true || s.Exists(".factory/worktrees/LOCAL-001") || len(done.list("kept_in_git")) != 0 {
		t.Fatal(done)
	}
}

func TestTheSettingAndTheFlag(t *testing.T) {
	t.Parallel()
	t.Run("all keeps every archive", func(t *testing.T) {
		s := newScene(t)
		s.mergedByTheLine()
		s.configure(`{"cleanup": {"archive": "all"}}`)
		done := s.ok("run", "LOCAL-001")
		if done.str("archive") != ".factory/archive/LOCAL-001.tar.gz" || done.get("record.archive_kept.kept") != true || !has(s.members("LOCAL-001.tar.gz"), "LOCAL-001/cell.json") {
			t.Fatal(done)
		}
	})
	t.Run("none keeps nothing even when a person decided", func(t *testing.T) {
		s := newScene(t)
		s.mergedAndApproved() // merged by hand: a person took the merge
		s.configure(`{"cleanup": {"archive": "none"}}`)
		done := s.ok("run", "LOCAL-001")
		s.noArchive(done)
		if !slices.Equal(strs(done.get("record.raised_to_person")), []string{"merged-by-person"}) {
			t.Fatal(done.get("record.raised_to_person"))
		}
	})
	t.Run("an unusable value reads as the default", func(t *testing.T) {
		s := newScene(t)
		s.mergedByTheLine()
		// A value of the wrong type is said by config, as a note on every command, rather than by the station.
		for value, noted := range map[string]bool{`"sometimes"`: true, `null`: false, `3`: false, `["all"]`: false} {
			s.configure(`{"cleanup": {"archive": ` + value + `}}`)
			p := s.ok("plan", "LOCAL-001")
			if p.str("archive_decision.setting") != "none" || p.get("archive_decision.kept") != false || (p.get("archive_decision.setting_note") != nil) != noted {
				t.Error(value, p.get("archive_decision"))
			}
		}
		s.configure(`{"cleanup": {"archive": "ALL"}}`)
		if !strings.Contains(s.ok("run", "LOCAL-001").str("setting_note"), "reads as the default") {
			t.Fatal("no note")
		}
	})
	t.Run("the flag says otherwise for one cleanup", func(t *testing.T) {
		s := newScene(t)
		s.mergedByTheLine()
		s.configure(`{"cleanup": {"archive": "none"}}`)
		if !strings.Contains(s.ok("plan", "LOCAL-001", "--keep-archive").str("next"), "--keep-archive") {
			t.Fatal("the next step keeps the flag")
		}
		done := s.ok("run", "LOCAL-001", "--keep-archive")
		if done.get("record.archive_kept.kept") != true || done.str("record.archive_kept.chosen_by") != "flag" || !slices.Equal(s.tarballs(), []string{"LOCAL-001.tar.gz"}) {
			t.Fatal(done)
		}
	})
	t.Run("--no-archive wins over all and a person's part", func(t *testing.T) {
		s := newScene(t)
		s.mergedAndApproved()
		s.configure(`{"cleanup": {"archive": "all"}}`)
		done := s.ok("run", "LOCAL-001", "--no-archive")
		s.noArchive(done)
		if done.str("record.archive_kept.chosen_by") != "flag" || !strings.Contains(done.str("record.archive_kept.reason"), "--no-archive") {
			t.Fatal(done)
		}
	})
	t.Run("both flags are not understood", func(t *testing.T) {
		s := newScene(t)
		s.mergedByTheLine()
		if code := s.Mach("cleanup", "run", "LOCAL-001", "--keep-archive", "--no-archive").Code; code != 2 || !s.Exists(".factory/worktrees/LOCAL-001") {
			t.Fatal(code)
		}
	})
}

func TestAnAbandonedTicketsWorkIsDeletedWhateverTheSettingUnlessAPersonKeepsIt(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		setting string
		flag    []string
		kept    bool
	}{{"all", nil, false}, {"raised", nil, false}, {"none", nil, false}, {"none", []string{"--keep-archive"}, true}} {
		s := newScene(t)
		s.worked()
		s.configure(`{"cleanup": {"archive": "` + c.setting + `"}}`)
		done := s.ok(append([]string{"run", "LOCAL-001", "--abandon", why}, c.flag...)...)
		if done.get("record.archive_kept.kept") != c.kept || !slices.Equal(strs(done.get("record.raised_to_person")), []string{"abandoned-by-person"}) ||
			(len(s.tarballs()) > 0) != c.kept || strings.Contains(s.branches(), branch) {
			t.Error(c.setting, c.flag, done)
		}
	}
}

func TestEachWayAPersonDecidedKeepsTheArchiveUnderRaised(t *testing.T) {
	t.Parallel()
	decision := func(fields string) func(s *scene) {
		return func(s *scene) {
			d := map[string]any{"round": 1, "outcome": "APPROVED", "human_approval": nil}
			var more map[string]any
			_ = json.Unmarshal([]byte("{"+strings.TrimPrefix(fields, ",")+"}"), &more)
			for k, v := range more {
				d[k] = v
			}
			s.Record(".factory/worktrees/LOCAL-001/review/round-1/decision.json", d)
		}
	}
	cases := []struct {
		code  string
		setup func(s *scene)
	}{
		{"human-approval", decision(`, "human_approval": {"by": "sam"}`)},
		{"human-approval-required", func(s *scene) {
			s.Write(".factory/worktrees/LOCAL-001/review/round-1/packet.json", `{"human_approval_required": true}`)
		}},
		{"sent-back-by-person", decision(`, "outcome": "REJECTED", "rejected_by": "a person"`)},
		{"security-exception", decision(`, "exceptions": [{"round": "1", "seat": "security", "index": 1, "title": "x"}]`)},
		{"adr-exception", func(s *scene) {
			s.cell(map[string]any{"adr_exceptions": []any{map[string]any{"adr": "ADR-0001", "by": "Lead", "reason": "for now"}}})
		}},
		{"escalated", decision(`, "outcome": "ESCALATE"`)},
		{"blocked", func(s *scene) {
			s.Write(".factory/tickets/LOCAL-001.md", "---\nid: LOCAL-001\ntitle: Invite\nstate: open\nlabels: [mach, blocked-requires-sme]\n---\nbody\n")
		}},
		{"needs-person", func(s *scene) {
			s.Write(".factory/intake/events.jsonl", `{"type": "human.required", "ticket_id": "LOCAL-001"}`+"\n")
		}},
		{"merged-by-person", func(s *scene) {
			var info answer
			_ = json.Unmarshal([]byte(s.Read(".factory/worktrees/LOCAL-001/cell.json")), &info)
			m := info.get("merged").(map[string]any)
			m["by_person"] = true
			s.cell(map[string]any{"merged": m})
		}},
		{"taken-over-by-person", func(s *scene) {
			s.Write(".factory/worktrees/LOCAL-001/takeovers.jsonl", `{"step": "build", "at": "2026-11-20T10:00:00+00:00"}`+"\n")
		}},
		{"replanned-by-person", func(s *scene) {
			s.Write(".factory/worktrees/LOCAL-001/plan-history/1/replan.json", `{"replan": 1, "by": "a person", "reason": "wrong plan"}`)
		}},
		{"taken-over-by-person", func(s *scene) {
			s.Write(".factory/worktrees/LOCAL-001/lanes/L1/lane.json", `{"earlier_holders": [{"holder": "`+strings.Repeat("a", 32)+`", "until": "x"}]}`)
		}},
		{"taken-over-by-person", func(s *scene) {
			s.Write(".factory/intake/ledger.json", `{"slices": {"SLICE-001": {"ticket_id": "LOCAL-001", "claim": {"notes": ["Taken over from @sam, whose claim dated from 2026-11-19."]}}}}`)
		}},
		{"merged-by-person", func(s *scene) {
			s.Write(".factory/worktrees/LOCAL-001/lifecycle.jsonl", `{"type": "gate.evaluated", "station": "merge", "data": {"gate": "merge.run", "outcome": "pass", "by_person": true}}`+"\n")
		}},
		{"replanned-by-person", func(s *scene) {
			s.cell(map[string]any{"adr_replans": []any{map[string]any{"adr": "ADR-0002", "reason": "superseded"}}})
		}},
	}
	for _, c := range cases {
		t.Run(c.code, func(t *testing.T) {
			t.Parallel()
			s := newScene(t)
			s.mergedByTheLine()
			s.configure(`{"cleanup": {"archive": "raised"}}`)
			c.setup(s)
			done := s.ok("run", "LOCAL-001")
			if !has(strs(done.get("record.raised_to_person")), c.code) || done.get("record.archive_kept.kept") != true ||
				!strings.Contains(done.str("record.archive_kept.reason"), c.code) || !slices.Equal(s.tarballs(), []string{"LOCAL-001.tar.gz"}) {
				t.Errorf("%s: %v", c.code, done.get("record"))
			}
		})
	}
}

func TestWhatIsNotAPersonsPartKeepsNothing(t *testing.T) {
	t.Parallel()
	s := newScene(t)
	s.mergedByTheLine()
	s.Write(".factory/worktrees/LOCAL-001/lanes/L1/lane.json", `{"earlier_holders": [{"holder": "x", "until": "x", "why": "carried on from a run known to have ended"}]}`)
	s.Write(".factory/worktrees/LOCAL-001/review/round-1/decision.json", `{"round": 1, "outcome": "APPROVED", "human_approval": null, "human_approval_required": false}`)
	s.Write(".factory/worktrees/LOCAL-001/plan-history/1/replan.json", `{"replan": 1, "reason": "The spec was corrected."}`)
	s.Write(".factory/intake/events.jsonl", `{"type": "human.required", "ticket_id": "LOCAL-0011"}`+"\n")
	s.configure(`{"cleanup": {"archive": "raised"}}`)
	done := s.ok("run", "LOCAL-001")
	if len(done.list("record.raised_to_person")) != 0 {
		t.Fatal(done.get("record.raised_to_person"))
	}
	s.noArchive(done)
}

func TestThePlanSaysWhereEachSignalIsRecordedInOrder(t *testing.T) {
	t.Parallel()
	s := newScene(t)
	s.mergedAndApproved()
	s.Write(".factory/worktrees/LOCAL-001/review/round-1/decision.json", `{"outcome": "APPROVED", "human_approval": {"by": "sam"}}`)
	ran := s.Mach("cleanup", "plan", "LOCAL-001").OK()
	first := strings.Index(ran.Stdout, `"human-approval": ".factory/worktrees/LOCAL-001/review/round-1/decision.json human_approval"`)
	second := strings.Index(ran.Stdout, `"merged-by-person":`)
	if first < 0 || second < first {
		t.Fatal(ran.Stdout)
	}
}

// oldPlansWork is the branch as a re-plan leaves it: a commit kept under refs, the branch reset before it.
func (s *scene) setAside(refs ...string) string {
	s.t.Helper()
	before := s.GitIn(s.work, "rev-parse", "HEAD")
	s.inWork("app/old_plan.py", "OLD = 1\n")
	s.GitIn(s.work, "add", "-A")
	s.GitIn(s.work, "commit", "-q", "-m", "the old plan's work")
	tip := s.GitIn(s.work, "rev-parse", "HEAD")
	for _, ref := range refs {
		s.Git("update-ref", ref, tip)
	}
	s.GitIn(s.work, "reset", "-q", "--hard", before)
	return tip
}

func TestWithNoArchiveARePlansRefsStayInGitWithCommandsThatBringThemBack(t *testing.T) {
	t.Parallel()
	s := newScene(t)
	s.worked()
	s.configure(`{"cleanup": {"archive": "none"}}`)
	refs := []string{"refs/mach/replan/LOCAL-001/1", "refs/mach/lanes-set-aside/LOCAL-001/L2/1", "refs/mach/lane-files/LOCAL-001/L1/1"}
	s.setAside(refs...)
	s.mergedByTheLine2()
	p := s.ok("plan", "LOCAL-001")
	if len(p.list("would.delete_replan_refs")) != 0 || p.get("would.bundle_replans") != false {
		t.Fatal(p.get("would"))
	}
	done := s.ok("run", "LOCAL-001")
	s.noArchive(done)
	got := s.setAsideRefs()
	slices.Sort(got)
	want := slices.Clone(refs)
	slices.Sort(want)
	if !slices.Equal(got, want) || len(done.list("replan_refs_deleted")) != 0 {
		t.Fatal("every ref MACH kept stays", got)
	}
	listed := map[string]answer{}
	for _, item := range done.list("kept_in_git") {
		listed[item.(map[string]any)["name"].(string)] = item.(map[string]any)
	}
	for _, ref := range refs {
		shown := s.shell(listed[ref].str("show"))
		if !shown.OK() || !strings.Contains(shown.Stdout, "the old plan's work") {
			t.Fatal(ref, shown.Stderr)
		}
		if brought := s.shell(listed[ref].str("bring_back")); !brought.OK() {
			t.Fatal(brought.Stderr)
		}
		if !strings.Contains(s.Git("show", strings.Replace(ref, "refs/mach/", "recovered/", 1)+":app/old_plan.py"), "OLD = 1") {
			t.Fatal("not brought back")
		}
	}
	if listed["refs/mach/lane-files/LOCAL-001/L1/1"].get("files_back") == nil || len(done.list("record.kept_in_git.refs")) != 3 {
		t.Fatal(done.get("record.kept_in_git"))
	}
}

func (s *scene) mergedByTheLine2() {
	s.t.Helper()
	s.merge()
	s.cell(map[string]any{"stage": "merged", "merged": map[string]any{"commit": s.Git("rev-parse", "main"), "at": "x", "method": "local", "landed_commit": s.Git("rev-parse", branch)}})
}

func (s *scene) abandonWithEverything() {
	s.t.Helper()
	s.worked()
	s.inWork("app/invite.py", "def invite(email):\n    return 'half done'\n")
	s.inWork("scratch/idea.txt", "untracked idea\n")
	for _, ref := range []string{"refs/mach/replan/LOCAL-001/1", "refs/mach/lane-files/LOCAL-001/L1/1", "refs/mach/cell-files/LOCAL-001/taken-over-1", "refs/mach/replan/LOCAL-0011/1"} {
		s.Git("update-ref", ref, branch)
	}
	s.Git("update-ref", "refs/remotes/origin/"+branch, branch)
}

func TestAbandoningDeletesTheWorkForGoodAndSaysSoFirst(t *testing.T) {
	t.Parallel()
	s := newScene(t)
	s.abandonWithEverything()
	p := s.ok("plan", "LOCAL-001", "--abandon", why)
	if p.get("deletes_for_good") != true || !strings.Contains(p.str("next"), "deleted for good") || p.get("would.archive") != nil ||
		p.str("would.delete_branch") != "git branch -D "+branch || len(p.list("keep_in_git")) != 0 {
		t.Fatal(p)
	}
	deletes, _ := json.Marshal(p.get("deletes"), json.Deterministic(true))
	if string(deletes) != `{"branch":"feature/LOCAL-001","lane_commits":0,"refs":3,"uncommitted_files":2,"unmerged_commits":1}` {
		t.Fatal(string(deletes))
	}
	if p.str("in_words") != "Abandoning LOCAL-001 deletes its work from this machine for good: 1 unmerged commit and 2 uncommitted files go, with its folder, "+
		"its worktrees, its local branch "+branch+" and the 3 refs MACH kept for it. Nothing is archived or kept. Remote branches and GitHub are not touched. "+
		"To keep an archive instead, a person asks for it with --keep-archive." {
		t.Fatal(p.str("in_words"))
	}
	done := s.ok("run", "LOCAL-001", "--abandon", why)
	s.noArchive(done)
	if done.get("branch_deleted") != true || strings.Contains(s.branches(), branch) || !slices.Equal(s.refs(), []string{"refs/mach/replan/LOCAL-0011/1"}) {
		t.Fatal("every ref of this ticket goes; another ticket's stays", s.refs())
	}
	if s.Git("rev-parse", "--verify", "-q", "refs/remotes/origin/"+branch) == "" || s.Exists(".factory/worktrees/LOCAL-001") {
		t.Fatal("a remote branch is never touched")
	}
	if len(done.list("kept_in_git")) != 0 || done.get("restore") != nil || done.get("record.kept_in_git") != nil ||
		!strings.Contains(done.str("in_words"), "deleted its work from this machine for good") || done.str("record.archive_kept.chosen_by") != "abandon" {
		t.Fatal(done)
	}
	s2 := newScene(t)
	s2.abandonWithEverything()
	kept := s2.ok("run", "LOCAL-001", "--abandon", why, "--keep-archive")
	if !slices.Equal(s2.tarballs(), []string{"LOCAL-001.tar.gz"}) || !has(s2.members("LOCAL-001.tar.gz"), "LOCAL-001/branch.bundle") || !strings.Contains(kept.str("restore"), "git fetch") {
		t.Fatal(kept)
	}
}

func TestForget(t *testing.T) {
	t.Parallel()
	finished := func(s *scene) string {
		s.mergedByTheLine()
		s.configure(`{"cleanup": {"archive": "none"}}`)
		tip := s.Git("rev-parse", branch)
		s.Git("update-ref", "refs/mach/replan/LOCAL-001/1", branch)
		s.Git("update-ref", "refs/mach/replan/LOCAL-0011/1", branch)
		s.ok("run", "LOCAL-001")
		s.Git("branch", branch, tip)
		// What an older cleanup kept: the ticket's branch, named in its run record.
		var lines []string
		for _, r := range s.records() {
			r["kept_in_git"] = map[string]any{"branch": map[string]any{"name": branch, "commit": tip}, "refs": []any{}}
			b, _ := json.Marshal(r)
			lines = append(lines, string(b))
		}
		s.Write(".factory/archive/runs.jsonl", strings.Join(lines, "\n")+"\n")
		return tip
	}
	t.Run("lists without --confirm and deletes with it", func(t *testing.T) {
		s := newScene(t)
		finished(s)
		s.Write(".factory/archive/LOCAL-001.tar.gz", "an archive from before")
		listed := s.ok("forget", "LOCAL-001")
		entry := answer(listed.list("tickets")[0].(map[string]any))
		if listed.str("status") != "LISTED" || entry.list("refs")[0].(map[string]any)["ref"] != "refs/mach/replan/LOCAL-001/1" || entry.str("branch.name") != branch ||
			!slices.Equal(strs(entry.get("archives")), []string{".factory/archive/LOCAL-001.tar.gz", ".factory/archive/kept/LOCAL-001.tar.gz"}) ||
			entry.list("refs")[1].(map[string]any)["ref"] != "refs/mach/landed/LOCAL-001" || !strings.Contains(listed.str("note"), "mach cleanup forget LOCAL-001 --confirm") {
			t.Fatal(listed)
		}
		if len(s.refs()) != 3 || !strings.Contains(s.branches(), branch) {
			t.Fatal("without --confirm nothing is deleted")
		}
		done := s.ok("forget", "LOCAL-001", "--confirm")
		deleted := strs(answer(done.list("tickets")[0].(map[string]any)).get("deleted"))
		slices.Sort(deleted)
		if done.str("status") != "FORGOTTEN" || !slices.Equal(deleted, []string{".factory/archive/LOCAL-001.tar.gz", ".factory/archive/kept/LOCAL-001.tar.gz", branch,
			"refs/mach/landed/LOCAL-001", "refs/mach/replan/LOCAL-001/1"}) {
			t.Fatal(done)
		}
		if !slices.Equal(s.refs(), []string{"refs/mach/replan/LOCAL-0011/1"}) || strings.Contains(s.branches(), branch) || len(s.tarballs()) != 0 || len(s.records()) != 1 {
			t.Fatal("after forget")
		}
		if !strings.Contains(s.ok("forget", "LOCAL-001").str("note"), "Nothing is kept for LOCAL-001") {
			t.Fatal("still kept")
		}
	})
	t.Run("a ticket still open is refused", func(t *testing.T) {
		s := newScene(t)
		s.worked()
		s.Git("update-ref", "refs/mach/replan/LOCAL-001/1", branch)
		if msg := s.refused("ticket-open", "forget", "LOCAL-001", "--confirm"); !strings.Contains(msg, "still open in the line") || len(s.refs()) != 1 {
			t.Fatal(msg)
		}
	})
	t.Run("a branch that moved since cleanup is not deleted", func(t *testing.T) {
		s := newScene(t)
		finished(s)
		s.Git("branch", "-f", branch, "main")
		entry := answer(s.ok("forget", "LOCAL-001", "--confirm").list("tickets")[0].(map[string]any))
		if entry.get("branch") != nil || !strings.Contains(entry.list("left")[0].(string), "moved after cleanup kept it") || !strings.Contains(s.branches(), branch) {
			t.Fatal(entry)
		}
	})
	t.Run("older than some days", func(t *testing.T) {
		s := newScene(t)
		finished(s)
		s.handmade("LOCAL-009", nil)
		s.ok("run", "LOCAL-009")
		var lines []string
		for i, r := range s.records() {
			if i == 0 {
				r["closed_at"] = store.Stamp(s.Now().Add(-40 * 24 * time.Hour))
			}
			b, _ := json.Marshal(r)
			lines = append(lines, string(b))
		}
		s.handmade("LOCAL-0011", nil) // open in the line again
		lines = append(lines, `{"ticket_id": "LOCAL-0011", "closed_at": "2020-01-01T00:00:00+00:00", "archive": null}`)
		s.Write(".factory/archive/runs.jsonl", strings.Join(lines, "\n")+"\n")
		listed := s.ok("forget", "--older-than", "30")
		var ids []string
		for _, e := range listed.list("tickets") {
			ids = append(ids, e.(map[string]any)["ticket_id"].(string))
		}
		skipped, _ := json.Marshal(listed.get("skipped"), json.Deterministic(true))
		if !slices.Equal(ids, []string{"LOCAL-001"}) || string(skipped) != `[{"ticket_id":"LOCAL-0011","why":"still open in the line: it has a folder again"}]` {
			t.Fatal(ids, string(skipped))
		}
		s.ok("forget", "--older-than", "30", "--confirm")
		if !slices.Equal(s.refs(), []string{"refs/mach/replan/LOCAL-0011/1"}) || strings.Contains(s.branches(), branch) {
			t.Fatal("not forgotten")
		}
	})
	t.Run("one ticket or days", func(t *testing.T) {
		s := newScene(t)
		s.refused("forget-what", "forget")
		s.refused("forget-what", "forget", "LOCAL-001", "--older-than", "3")
		s.refused("bad-ticket-id", "forget", "../x")
		s.refused("forget-days", "forget", "--older-than", "-1")
	})
}

const publisher = `archive="$1"; out="$2"
case "$out" in */fail) echo "upload refused: token=ghp_abcdefabcdefabcdefabcdefabcdefabcdef12" >&2; exit 4;; esac
mkdir -p "$out" && cp "$archive" "$out/"
`

func (s *scene) publisher(out, archive string) {
	s.t.Helper()
	s.Program("publish-archive", publisher)
	cfg := `{"records": {"publish_command": ["publish-archive", "{archive}", "` + out + `"]}`
	if archive != "" {
		cfg += `, "cleanup": {"archive": "` + archive + `"}`
	}
	s.configure(cfg + "}")
}

// These use a stand-in program on PATH, so they do not run in parallel.
func TestThePublishCommand(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in is a shell script")
	}
	t.Run("an archive not kept is made, sent, then removed", func(t *testing.T) {
		s := newScene(t)
		s.mergedByTheLine()
		out := filepath.Join(t.TempDir(), "published")
		s.publisher(out, "")
		p := s.ok("plan", "LOCAL-001")
		if p.str("would.archive") != ".factory/archive/LOCAL-001.tar.gz" || !strings.Contains(p.str("archive_then"), "then removed from this machine") {
			t.Fatal(p)
		}
		done := s.ok("run", "LOCAL-001")
		if _, err := os.Stat(filepath.Join(out, "LOCAL-001.tar.gz")); err != nil {
			t.Fatal("the command did not get the archive")
		}
		s.noArchive(done)
		if done.get("record.archive_kept.published") != true || !strings.Contains(done.str("record.archive_kept.reason"), "sent by records.publish_command and is not kept here") ||
			done.get("published.ok") != true || done.get("published.exit_code") != 0.0 {
			t.Fatal(done)
		}
	})
	t.Run("a kept archive is sent and kept", func(t *testing.T) {
		s := newScene(t)
		s.mergedByTheLine()
		out := filepath.Join(t.TempDir(), "published")
		s.publisher(out, "all")
		done := s.ok("run", "LOCAL-001")
		if done.str("archive") != ".factory/archive/LOCAL-001.tar.gz" || done.get("record.archive_kept.published") != true || len(s.tarballs()) != 1 {
			t.Fatal(done)
		}
	})
	t.Run("a failed publish keeps the archive it could not send, redacted", func(t *testing.T) {
		s := newScene(t)
		s.mergedByTheLine()
		s.publisher(filepath.Join(t.TempDir(), "fail"), "")
		done := s.ok("run", "LOCAL-001")
		if done.get("published.ok") != false || done.get("published.exit_code") != 4.0 || done.str("archive") != ".factory/archive/LOCAL-001.tar.gz" ||
			done.get("record.archive_kept.kept") != true || done.get("record.archive_kept.published") != false ||
			!strings.Contains(done.str("record.archive_kept.reason"), "did not send the archive, so it is kept here") {
			t.Fatal(done)
		}
		if note := done.str("published.note"); !strings.Contains(note, "upload refused") || strings.Contains(note, "abcdefabcdef") {
			t.Fatal("the note is redacted:", note)
		}
		if s.Exists(".factory/worktrees/LOCAL-001") || s.records()[0].get("records_publish.exit_code") != 4.0 {
			t.Fatal("a failed publish never blocks cleanup")
		}
	})
	t.Run("a missing or malformed command is recorded, not fatal", func(t *testing.T) {
		s := newScene(t)
		s.mergedByTheLine()
		s.configure(`{"records": {"publish_command": ["no-such-publisher-tool"]}}`)
		if !strings.Contains(s.ok("run", "LOCAL-001").str("published.note"), "not installed") {
			t.Fatal("not said")
		}
		s2 := newScene(t)
		s2.mergedByTheLine()
		s2.configure(`{"records": {"publish_command": ["upload", ""]}}`)
		if !strings.Contains(s2.ok("run", "LOCAL-001").str("published.note"), "must be a list of strings") {
			t.Fatal("not said")
		}
	})
}

func TestArchivesFromBeforeAreUntouchedAndMentionedOnce(t *testing.T) {
	t.Parallel()
	s := newScene(t)
	s.Write(".factory/archive/OLD-1.tar.gz", "from before")
	s.Write(".factory/archive/OLD-2-2.tar.gz", "also")
	s.mergedByTheLine()
	first := s.ok("run", "LOCAL-001")
	if first.get("archives_from_before.count") != 2.0 || !strings.Contains(first.str("archives_from_before.note"), "mach cleanup forget --older-than <days> --confirm") {
		t.Fatal(first)
	}
	s.handmade("LOCAL-009", map[string]any{"stage": "merged", "merged": map[string]any{"commit": nil, "at": "2026-11-20T10:00:00+00:00", "method": "local", "landed_commit": nil}})
	if second := s.ok("run", "LOCAL-009"); second.get("archives_from_before") != nil {
		t.Fatal("said once per project")
	}
	if !slices.Equal(s.tarballs(), []string{"OLD-1.tar.gz", "OLD-2-2.tar.gz"}) || s.Read(".factory/archive/OLD-1.tar.gz") != "from before" {
		t.Fatal(s.tarballs())
	}
	s2 := newScene(t)
	s2.Write(".factory/archive/OLD-1.tar.gz", "from before")
	s2.mergedByTheLine()
	s2.configure(`{"cleanup": {"archive": "all"}}`)
	if s2.ok("run", "LOCAL-001").get("archives_from_before") != nil {
		t.Fatal("nothing is said when every archive is kept")
	}
}
