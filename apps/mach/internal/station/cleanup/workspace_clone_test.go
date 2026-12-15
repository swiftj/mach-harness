package cleanup

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"

	"mach/internal/workspace"
)

// 0.38.1's tests/test_workspace_clone.py::CloneKeptInGitTest: test_cleanup_archive.py KeptInGitTest on a ticket whose checkout is
// a plain clone, under a sandbox that refuses Git the project's .git/worktrees. The refs are written in the clone, where
// the stations write them, and reach the project when the step ends (workspace.SyncOut, as workspace.Settle does after
// a step); with no archive they stay in the project's Git after the clone is gone.

// cloneScene is newScene with the ticket's checkout made a clone, and the project's .git/worktrees read-only.
func cloneScene(t *testing.T) *scene {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("as root, a read-only folder refuses nothing")
	}
	s := newScene(t)
	s.Git("worktree", "remove", "--force", s.work)
	s.Git("branch", "-D", branch)
	folder := s.Path(".git", "worktrees")
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.Chmod(folder, 0o555)
	t.Cleanup(func() {
		_ = os.Chmod(folder, 0o755)
		if entries, _ := os.ReadDir(folder); len(entries) != 0 {
			t.Errorf("something was made in the project's .git/worktrees: %v", entries)
		}
	})
	made, err := workspace.CreateCheckout(context.Background(), s.Dir, s.work, branch, "", s.Now())
	if err != nil || made.Checkout != workspace.Clone {
		t.Fatalf("made %+v: %v", made, err)
	}
	s.cell(map[string]any{"checkout": "clone"})
	return s
}

// settle is what a station step's end does for a clone: the project takes the ticket's branch and its refs.
func (s *scene) settle() {
	s.t.Helper()
	if err := workspace.SyncOut(context.Background(), s.Dir, s.work, branch); err != nil {
		s.t.Fatal(err)
	}
}

func TestOnACloneARePlansRefsStayInTheProjectsGitWithNoArchive(t *testing.T) {
	t.Parallel()
	s := cloneScene(t)
	s.worked()
	s.settle()
	s.configure(`{"cleanup": {"archive": "none"}}`)
	before := s.GitIn(s.work, "rev-parse", "HEAD")
	s.inWork("app/old_plan.py", "OLD = 1\n")
	s.GitIn(s.work, "add", "-A")
	s.GitIn(s.work, "commit", "-q", "-m", "the old plan's work")
	old := s.GitIn(s.work, "rev-parse", "HEAD")
	refs := []string{"refs/mach/replan/LOCAL-001/1", "refs/mach/lanes-set-aside/LOCAL-001/L2/1", "refs/mach/lane-files/LOCAL-001/L1/1"}
	for _, ref := range refs {
		s.GitIn(s.work, "update-ref", ref, old) // in the clone, where the stations write them
	}
	s.GitIn(s.work, "reset", "-q", "--hard", before)
	s.settle()
	s.merge()
	s.cell(map[string]any{"stage": "merged", "merged": map[string]any{"commit": s.Git("rev-parse", "main"), "at": "x", "method": "local", "landed_commit": before}})

	done := s.ok("run", "LOCAL-001")
	s.noArchive(done)
	if s.Exists(".factory/worktrees/LOCAL-001") {
		t.Error("the ticket's folder, its clone with it, is gone")
	}
	got := s.setAsideRefs()
	slices.Sort(got)
	want := slices.Clone(refs)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("every ref MACH kept stays, in the project: %v", got)
	}
	listed := map[string]answer{}
	for _, item := range done.list("kept_in_git") {
		listed[item.(map[string]any)["name"].(string)] = item.(map[string]any)
	}
	for _, ref := range refs {
		shown := s.shell(listed[ref].str("show"))
		if !shown.OK() || !strings.Contains(shown.Stdout, "the old plan's work") {
			t.Errorf("%s: %s", ref, shown.Stderr)
		}
		if brought := s.shell(listed[ref].str("bring_back")); !brought.OK() {
			t.Errorf("%s: %s", ref, brought.Stderr)
		}
	}
}
