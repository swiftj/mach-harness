package cleanup

import (
	"context"
	"encoding/json/v2"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"mach/internal/cli"
	"mach/internal/store"
	"mach/internal/testkit"
	"mach/internal/work"
)

const (
	replanRef = "refs/mach/replan/LOCAL-001/1"
	otherRef  = "refs/mach/replan/LOCAL-0011/1"
	laneRef   = "refs/mach/lanes-set-aside/LOCAL-001/L2/1"
	filesRef  = "refs/mach/lane-files/LOCAL-001/L1/1"
)

// restored fetches the archive's bundles into a fresh clone, as the answer's command says, and returns where ref is there.
func (s *scene) restored(done answer, ref string) string {
	s.t.Helper()
	if done.str("kept_refs.bundle") != "LOCAL-001/replans.bundle" || !strings.Contains(done.str("kept_refs.bring_back"), "git fetch LOCAL-001/replans.bundle 'refs/mach/*:refs/mach/*'") {
		s.t.Fatal(done.get("kept_refs"))
	}
	out := s.t.TempDir()
	for _, name := range []string{"replans.bundle", "branch.bundle"} {
		if data, err := ReadMember(s.archive("LOCAL-001.tar.gz"), "LOCAL-001/"+name); err == nil {
			_ = os.WriteFile(filepath.Join(out, name), data, 0o644)
		}
	}
	clone := filepath.Join(s.t.TempDir(), "clone")
	s.Git("clone", "-q", "--no-local", s.Dir, clone)
	if strings.Contains(done.str("kept_refs.bring_back"), "branch.bundle") { // the branch first, which the kept refs build on
		s.GitIn(clone, "fetch", "-q", filepath.Join(out, "branch.bundle"), branch+":"+branch)
	}
	s.GitIn(clone, "fetch", "-q", filepath.Join(out, "replans.bundle"), "refs/mach/*:refs/mach/*")
	return s.GitIn(clone, "rev-parse", ref)
}

func TestKeptRefs(t *testing.T) {
	t.Parallel()
	t.Run("the plan lists them and changes nothing", func(t *testing.T) {
		s := newScene(t)
		s.worked()
		s.setAside(replanRef, otherRef)
		s.merge()
		s.cell(map[string]any{"stage": "approved"})
		p := s.ok("plan", "LOCAL-001", "--keep-archive")
		if !slices.Equal(strs(p.get("replan_refs")), []string{replanRef}) || !slices.Equal(strs(p.get("would.delete_replan_refs")), []string{replanRef}) ||
			p.get("would.bundle_replans") != true || p.get("replan_commits_to_bundle") != 1.0 || len(s.refs()) != 2 {
			t.Fatal(p)
		}
	})
	t.Run("a merged ticket archives the set-aside commits, then deletes only its own refs", func(t *testing.T) {
		s := newScene(t)
		s.worked()
		tip := s.setAside(replanRef, otherRef)
		s.merge()
		s.cell(map[string]any{"stage": "approved"})
		done := s.ok("run", "LOCAL-001", "--keep-archive")
		if done.str("replans_bundle") != "LOCAL-001/replans.bundle" || !slices.Equal(strs(done.get("replan_refs_deleted")), []string{replanRef}) || done.get("replan_note") != nil {
			t.Fatal(done)
		}
		if !slices.Equal(s.setAsideRefs(), []string{otherRef}) {
			t.Fatal("another ticket's ref is never touched", s.refs())
		}
		if s.restored(done, replanRef) != tip {
			t.Fatal("not restored")
		}
	})
	t.Run("refs whose commits are on main need no bundle and are still deleted", func(t *testing.T) {
		s := newScene(t)
		s.mergedAndApproved()
		s.Git("update-ref", replanRef, "main")
		p := s.ok("plan", "LOCAL-001", "--keep-archive")
		if p.get("would.bundle_replans") != false {
			t.Fatal(p)
		}
		done := s.ok("run", "LOCAL-001", "--keep-archive")
		if done.get("replans_bundle") != nil || !slices.Equal(strs(done.get("replan_refs_deleted")), []string{replanRef}) || len(s.setAsideRefs()) != 0 ||
			has(s.members("LOCAL-001.tar.gz"), "LOCAL-001/replans.bundle") {
			t.Fatal(done)
		}
	})
	t.Run("abandoning bundles both the branch and the set-aside commits", func(t *testing.T) {
		s := newScene(t)
		s.worked()
		tip := s.setAside(replanRef, laneRef)
		done := s.ok("run", "LOCAL-001", "--abandon", why, "--keep-archive")
		m := s.members("LOCAL-001.tar.gz")
		if !has(m, "LOCAL-001/branch.bundle") || !has(m, "LOCAL-001/replans.bundle") || len(done.list("replan_refs_deleted")) != 2 {
			t.Fatal(m)
		}
		if s.restored(done, laneRef) != tip {
			t.Fatal("the lane's ref is not restored")
		}
	})
	t.Run("a merged ticket keeps the lane refs in the archive", func(t *testing.T) {
		s := newScene(t)
		s.worked()
		tip := s.setAside(laneRef, filesRef, otherRef)
		s.merge()
		s.cell(map[string]any{"stage": "approved"})
		p := s.ok("plan", "LOCAL-001")
		got := strs(p.get("replan_refs"))
		slices.Sort(got)
		if !slices.Equal(got, []string{filesRef, laneRef}) {
			t.Fatal(got)
		}
		done := s.ok("run", "LOCAL-001", "--keep-archive")
		if len(done.list("replan_refs_deleted")) != 2 || !slices.Equal(s.setAsideRefs(), []string{otherRef}) || s.restored(done, laneRef) != tip {
			t.Fatal(done)
		}
	})
	t.Run("another ticket's lane refs are never listed", func(t *testing.T) {
		s := newScene(t)
		s.worked()
		s.Git("update-ref", "refs/mach/lanes-set-aside/LOCAL-0011/L1/1", branch)
		if refs := names(keptRefs(context.Background(), s.Dir, "LOCAL-001")); len(refs) != 0 {
			t.Fatal(refs)
		}
	})
	t.Run("a ref that moved after the plan is kept", func(t *testing.T) {
		s := newScene(t)
		s.worked()
		s.setAside(replanRef)
		planned := map[string]string{replanRef: s.Git("rev-parse", replanRef)}
		s.Git("update-ref", replanRef, "main")
		if deleted := deleteKept(context.Background(), s.Dir, "LOCAL-001", []string{replanRef, otherRef}, planned); len(deleted) != 0 || len(s.refs()) != 1 {
			t.Fatal(deleted)
		}
	})
}

var editor = map[string]string{".vscode/settings.json": "{}\n", ".vscode/launch.json": "{}\n", ".vscode/extensions.json": "{}\n"}

func editorScene(t *testing.T) *scene {
	s := newScene(t)
	for name, text := range editor {
		s.Write(name, text)
	}
	s.Commit("editor settings")
	s.GitIn(s.work, "merge", "-q", "main")
	return s
}

func (s *scene) lose() {
	for name := range editor {
		_ = os.Remove(filepath.Join(s.work, name))
	}
	_ = os.Remove(filepath.Join(s.work, ".vscode"))
}

func TestMissingCommittedFilesAreNotWork(t *testing.T) {
	t.Parallel()
	t.Run("cleanup goes on and says which files were missing", func(t *testing.T) {
		s := editorScene(t)
		s.mergedAndApproved()
		s.lose()
		p := s.ok("plan", "LOCAL-001")
		if p.get("allowed") != true || len(p.list("uncommitted")) != 0 ||
			!slices.Equal(strs(p.get("missing_files")), []string{".vscode/extensions.json", ".vscode/launch.json", ".vscode/settings.json"}) {
			t.Fatal(p)
		}
		for _, said := range []string{"3 committed file(s) are not in the ticket's checkout", ".vscode/settings.json", "removing the checkout loses nothing", "No task of the ticket removed them"} {
			if !strings.Contains(p.str("missing_note"), said) {
				t.Error(said)
			}
		}
		done := s.ok("run", "LOCAL-001")
		if done.str("status") != "CLEANED" || len(done.list("missing_files")) != 3 || s.Exists(".factory/worktrees/LOCAL-001/repo") || s.Git("show", "HEAD:.vscode/settings.json") != "{}" {
			t.Fatal(done)
		}
	})
	t.Run("a real change still stops it", func(t *testing.T) {
		s := editorScene(t)
		s.mergedAndApproved()
		s.lose()
		s.inWork("app/invite.py", "def invite(email):\n    return 'changed and not committed'\n")
		msg := s.refused("cleanup-refused", "run", "LOCAL-001")
		if !strings.Contains(msg, "uncommitted changes (app/invite.py)") || strings.Contains(msg, ".vscode") {
			t.Fatal(msg)
		}
	})
	t.Run("a staged deletion is a person's change", func(t *testing.T) {
		s := editorScene(t)
		s.mergedAndApproved()
		s.GitIn(s.work, "rm", "-q", ".vscode/launch.json")
		if msg := s.refused("cleanup-refused", "run", "LOCAL-001"); !strings.Contains(msg, ".vscode/launch.json") {
			t.Fatal(msg)
		}
	})
	t.Run("nothing missing says nothing", func(t *testing.T) {
		s := newScene(t)
		s.mergedAndApproved()
		if p := s.ok("plan", "LOCAL-001"); len(p.list("missing_files")) != 0 || p.get("missing_note") != nil {
			t.Fatal(p)
		}
	})
}

// A checkout Git cannot finish removing: a folder in it that cannot be emptied stands in for what the sandbox protects.
func TestARefusedRemovalSaysWhatHappenedAndTheNextRunIsNotStoppedByIt(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a folder that cannot be emptied")
	}
	s := newScene(t)
	s.Write("product-doc/deck.pptx", "slides\n")
	s.Commit("docs")
	s.GitIn(s.work, "merge", "-q", "main")
	s.mergedAndApproved()
	// A person's own Claude Code settings are ignored by Git, as Claude Code sets a machine up.
	common := strings.TrimSpace(s.GitIn(s.work, "rev-parse", "--path-format=absolute", "--git-common-dir"))
	_ = os.MkdirAll(filepath.Join(common, "info"), 0o755)
	_ = os.WriteFile(filepath.Join(common, "info", "exclude"), []byte(".claude/settings.local.json\n"), 0o644)
	claude := filepath.Join(s.work, ".claude")
	_ = os.MkdirAll(claude, 0o755)
	_ = os.WriteFile(filepath.Join(claude, "settings.local.json"), []byte("{}\n"), 0o644)
	_ = os.Chmod(claude, 0o555)
	t.Cleanup(func() { _ = os.Chmod(claude, 0o755) })
	msg := s.refused("cell-worktree-not-removed", "run", "LOCAL-001")
	for _, said := range []string{"Git began removing the ticket's checkout", "was refused part of the way", "The checkout holds .claude",
		"never lets a command write or delete", "Nothing is lost", "show as deleted in that checkout", "worktree remove --force", "Then run cleanup again"} {
		if !strings.Contains(msg, said) {
			t.Error(said, msg)
		}
	}
	var removal Removal
	var info struct {
		CleanupRemoval Removal `json:"cleanup_removal"`
	}
	if err := store.Read(s.Path(".factory/worktrees/LOCAL-001/cell.json"), &info); err != nil {
		t.Fatal(err)
	}
	removal = info.CleanupRemoval
	if !slices.Equal(removal.SandboxNames, []string{".claude"}) || removal.GitSaid == "" {
		t.Fatal(removal)
	}
	// The next look is not taken in by the files that removal had already taken.
	p := s.ok("plan", "LOCAL-001")
	if p.get("allowed") != true || p.get("removal_refused_before.sandbox_names") == nil {
		t.Fatal(p)
	}
	if len(p.list("missing_files")) > 0 && !strings.Contains(p.str("missing_note"), "An earlier cleanup began removing this checkout") {
		t.Fatal(p.str("missing_note"))
	}
	// Once the person has removed what was protected, cleanup finishes from there.
	_ = os.Chmod(claude, 0o755)
	_ = os.RemoveAll(claude)
	if s.ok("run", "LOCAL-001").str("status") != "CLEANED" || s.Exists(".factory/worktrees/LOCAL-001/repo") {
		t.Fatal("not finished")
	}
}

func TestTheNamesTheSandboxProtectsAreFoundAtTheTopAndOneFolderDown(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for _, name := range []string{".vscode/settings.json", "web/.idea/workspace.xml", "a/b/.claude/x", "docs/vscode.md"} {
		_ = os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755)
		_ = os.WriteFile(filepath.Join(dir, name), nil, 0o644)
	}
	if got := SandboxNamesIn(dir); !slices.Equal(got, []string{".vscode", "web/.idea"}) {
		t.Fatal(got)
	}
}

func fixture(t *testing.T, name string) *scene {
	t.Helper()
	p := testkit.Fixture(t, name)
	p.Root = &cli.Command{Name: "mach", Sub: Commands()}
	return &scene{Project: p, t: t, root: p.Path(".factory/worktrees/LOCAL-001"), work: p.Path(".factory/worktrees/LOCAL-001/repo")}
}

// The merged fixture (0.38.1, merged by a person, not cleaned up) carried on: cleanup finishes it, and the run record
// names the merge station's change record.
func TestFixtureMergedTicketIsCleanedUp(t *testing.T) {
	t.Parallel()
	s := fixture(t, "merged")
	var cell answer
	_ = json.Unmarshal([]byte(s.Read(".factory/worktrees/LOCAL-001/cell.json")), &cell)
	p := s.ok("plan", "LOCAL-001")
	if p.get("allowed") != true || p.get("merged") != true || !has(keys(p.get("raised_to_person")), "merged-by-person") {
		t.Fatal(p)
	}
	done := s.ok("run", "LOCAL-001", "--keep-archive")
	r := answer(done.get("record").(map[string]any))
	if r.str("change_record.path") != "docs/changes/LOCAL-001.md" || r.str("change_record.sha256") != cell.str("change_record.sha256") ||
		r.str("change_record.commit") != cell.str("change_record.commit") || r.str("integration.landed_commit") != cell.str("merged.landed_commit") ||
		r.str("integration.merge_commit") != cell.str("merged.commit") || r.get("rounds") != 2.0 || r.get("records_publish") != nil {
		t.Fatal(r)
	}
	if s.Exists(".factory/worktrees/LOCAL-001") || strings.Contains(s.branches(), branch) {
		t.Fatal("not removed")
	}
	// Everything the ticket's folder held is in the archive, cell.json as 0.38.1 wrote it.
	m := s.members("LOCAL-001.tar.gz")
	for _, name := range []string{"LOCAL-001/cell.json", "LOCAL-001/build-report.json", "LOCAL-001/review/round-2/votes/product.json", "LOCAL-001/spec.json"} {
		if !has(m, name) {
			t.Error(name)
		}
	}
	var archived answer
	_ = json.Unmarshal([]byte(s.member("LOCAL-001.tar.gz", "LOCAL-001/cell.json")), &archived)
	for k := range cell {
		if archived.get(k) == nil && cell.get(k) != nil {
			t.Error("lost", k)
		}
	}
	// The archived lifecycle log closes with cleanup's own records.
	log := s.member("LOCAL-001.tar.gz", "LOCAL-001/lifecycle.jsonl")
	if !strings.Contains(log, `"type":"cleanup.completed"`) {
		t.Fatal("no cleanup record")
	}
}

// The lanes-open fixture: a ticket abandoned with its lanes open. With --keep-archive every lane commit is in the
// archive and no lane's checkout is; without, everything goes.
func TestFixtureLanesOpenAbandoned(t *testing.T) {
	t.Parallel()
	s := fixture(t, "lanes-open")
	p := s.ok("plan", "LOCAL-001", "--abandon", why, "--keep-archive")
	if p.get("allowed") != true || p.get("lanes") == nil || len(p.list("would.remove_lane_worktrees")) != 2 || len(p.list("would.delete_lane_branches")) != 2 {
		t.Fatal(p)
	}
	done := s.ok("run", "LOCAL-001", "--abandon", why, "--keep-archive")
	m := s.members("LOCAL-001.tar.gz")
	if !has(m, "LOCAL-001/lanes/L1/lane.json") || !has(m, "LOCAL-001/lanes.bundle") || slices.ContainsFunc(m, func(n string) bool { return isLaneTree(strings.Split(n, "/")[1:]) }) {
		t.Fatal(m)
	}
	if strings.Contains(s.Git("branch", "--list", "mach-lane/*"), "mach-lane") || strings.Contains(s.Git("worktree", "list"), "lanes") || len(done.list("lanes.branches_deleted")) != 2 {
		t.Fatal(done.get("lanes"))
	}
	gone := fixture(t, "lanes-open")
	plan := gone.ok("plan", "LOCAL-001", "--abandon", why)
	if !strings.Contains(plan.str("in_words"), "only its lanes hold") {
		t.Fatal(plan.str("in_words"))
	}
	res := gone.ok("run", "LOCAL-001", "--abandon", why)
	if len(gone.tarballs()) != 0 || strings.Contains(gone.Git("branch", "--list", "mach-lane/*"), "mach-lane") || gone.Exists(".factory/worktrees/LOCAL-001") ||
		!strings.Contains(res.str("lanes.note"), "deleted from this machine") {
		t.Fatal(res)
	}
}

// The lanes-open fixture with its ticket's work landed: with no archive, the lanes' commits nothing else holds are kept
// in Git under refs/mach/lanes-set-aside/, with the commands that bring them back.
func TestFixtureLanesKeptInGitWithNoArchive(t *testing.T) {
	t.Parallel()
	s := fixture(t, "lanes-open")
	s.Git("merge", "--no-ff", "-q", "-m", "Merge LOCAL-001", branch)
	tk, _ := work.FindIn(s.Dir, "LOCAL-001", work.Env{Now: s.Now})
	if _, err := tk.Update(func(c *work.Cell) error { c.Stage = work.Approved; return nil }); err != nil {
		t.Fatal(err)
	}
	done := s.ok("run", "LOCAL-001")
	var laneRefs []string
	for _, k := range done.list("kept_in_git") {
		laneRefs = append(laneRefs, k.(map[string]any)["name"].(string))
	}
	if len(laneRefs) == 0 || !strings.HasPrefix(laneRefs[0], "refs/mach/lanes-set-aside/LOCAL-001/") || len(done.list("lanes.restore")) == 0 {
		t.Fatal(done)
	}
	if strings.Contains(s.Git("branch", "--list", "mach-lane/*"), "mach-lane") {
		t.Fatal("the lane branches are deleted once their commits are kept")
	}
}
