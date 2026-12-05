package cleanup

import (
	"encoding/json/v2"
	"mach/internal/testkit"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"mach/internal/cli"
	"mach/internal/station/build"
)

// The tests of 0.38.1's tests/test_readers_lanes.py CleanupTest and CleanupWithoutLanesTest: cleanup of a ticket built in lanes,
// from the 0.38.1 lanes-open fixture (L1 done; L2 with T03 done and T04 open), with the build station's commands beside
// cleanup's to carry it on.

// lanesFixture is the lanes-open fixture with the build station's commands and cleanup's, its clock a little after the
// fixture's records were written.
func lanesFixture(t *testing.T) *scene {
	t.Helper()
	s := fixture(t, "lanes-open")
	s.Root = &cli.Command{Name: "mach", Sub: append(Commands(), build.Commands(build.Needs{})...)}
	at := time.Date(2026, 12, 4, 13, 30, 0, 0, time.UTC)
	s.Now = func() time.Time { at = at.Add(time.Second); return at }
	return s
}

func (s *scene) lane(name string) string { return filepath.Join(s.root, "lanes", name, "repo") }

func (s *scene) put(dir string, files map[string]string) {
	s.t.Helper()
	for name, text := range files {
		full := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			s.t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(text), 0o644); err != nil {
			s.t.Fatal(err)
		}
	}
}

// finishedInTwoLanes carries the fixture on to built: L2's last task, the join, T05 and the finish.
func (s *scene) finishedInTwoLanes() {
	s.t.Helper()
	s.put(s.lane("L2"), map[string]string{"app/release.py": "def release():\n    return 'released'\n"})
	s.Mach("build", "green", "LOCAL-001", "T04").OK()
	s.Mach("build", "join", "LOCAL-001").OK()
	s.put(s.work, map[string]string{"README.md": "# Sample\n\nAdmins can invite teammates.\n"})
	s.Mach("build", "done", "LOCAL-001", "T05").OK()
	s.Mach("build", "finish", "LOCAL-001").OK()
}

// laneCommitsOf are the lane commits build.json records for a lane's tasks.
func (s *scene) laneCommitsOf(lane string) []string {
	s.t.Helper()
	var rec struct {
		Tasks []struct {
			Lane       string `json:"lane"`
			LaneCommit string `json:"lane_commit"`
		} `json:"tasks"`
	}
	data := s.Read(".factory/worktrees/LOCAL-001/build.json")
	if err := json.Unmarshal([]byte(data), &rec); err != nil {
		s.t.Fatal(err)
	}
	var out []string
	for _, task := range rec.Tasks {
		if task.Lane == lane {
			out = append(out, task.LaneCommit)
		}
	}
	return out
}

// mergedWithALaneLeft is the ticket built in lanes and merged, with what a join that could not remove everything
// leaves behind: lane L1's working copy and branch, at its last lane commit.
func (s *scene) mergedWithALaneLeft() {
	s.t.Helper()
	s.finishedInTwoLanes()
	commits := s.laneCommitsOf("L1")
	s.Git("worktree", "add", "-q", "-b", "mach-lane/LOCAL-001/L1", s.lane("L1"), commits[len(commits)-1])
	s.merge()
	s.cell(map[string]any{"stage": "approved"})
}

// shellWords splits a command line as a shell would its words, for the quoting the answers' commands use.
func shellWords(line string) []string {
	var words []string
	var word strings.Builder
	in, quote := false, rune(0)
	for _, r := range line {
		switch {
		case quote != 0 && r == quote:
			quote = 0
		case quote != 0:
			word.WriteRune(r)
		case r == '"' || r == '\'':
			quote, in = r, true
		case r == ' ':
			if in {
				words = append(words, word.String())
				word.Reset()
				in = false
			}
		default:
			word.WriteRune(r)
			in = true
		}
	}
	if in {
		words = append(words, word.String())
	}
	return words
}

// assertClean: only the project's own folder is left in Git's records, no lane branch, no ticket folder.
func (s *scene) assertClean() {
	s.t.Helper()
	if got := s.Git("worktree", "list", "--porcelain"); strings.Count(got, "worktree ") != 1 {
		s.t.Errorf("worktrees left: %s", got)
	}
	if got := s.Git("branch", "--list", "mach-lane/*"); strings.TrimSpace(got) != "" {
		s.t.Errorf("lane branches left: %s", got)
	}
	if s.Exists(".factory/worktrees/LOCAL-001") {
		s.t.Error("the ticket's folder is left")
	}
}

func (s *scene) noCheckoutArchived(names []string) {
	s.t.Helper()
	for _, n := range names {
		parts := strings.Split(n, "/")
		if isLaneTree(parts[1:]) || strings.HasPrefix(n, "LOCAL-001/repo") {
			s.t.Errorf("a checked-out tree is archived: %s", n)
		}
	}
}

// 0.38.1's tests/test_readers_lanes.py CleanupTest.test_a_merged_ticket_built_in_lanes: the plan names the lane's working copy
// and branch; the run removes them, archives every lane's state and a bundle of the lanes, never a checked-out tree.
func TestAMergedTicketBuiltInLanesIsCleanedUp(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	s := lanesFixture(t)
	s.mergedWithALaneLeft()
	plan := s.ok("plan", "LOCAL-001", "--keep-archive")
	if got := strs(plan.get("would.remove_lane_worktrees")); !slices.Equal(got, []string{".factory/worktrees/LOCAL-001/lanes/L1/repo"}) {
		t.Errorf("remove_lane_worktrees: %v", got)
	}
	if got := strs(plan.get("would.delete_lane_branches")); !slices.Equal(got, []string{"mach-lane/LOCAL-001/L1"}) {
		t.Errorf("delete_lane_branches: %v", got)
	}
	for _, m := range plan.list("would.archive_members") {
		if strings.Contains(m.(string), "/lanes/L1/repo") {
			t.Errorf("the plan archives a lane's checkout: %s", m)
		}
	}
	done := s.ok("run", "LOCAL-001", "--keep-archive")
	s.assertClean()
	names := s.members("LOCAL-001.tar.gz")
	for _, want := range []string{"LOCAL-001/lanes/L1/lane.json", "LOCAL-001/lanes/L2/lane.json", "LOCAL-001/build.json", "LOCAL-001/lanes.bundle"} {
		if !slices.Contains(names, want) {
			t.Errorf("%s is not archived", want)
		}
	}
	s.noCheckoutArchived(names)
	if !slices.Equal(strs(done.get("lanes.branches_deleted")), []string{"mach-lane/LOCAL-001/L1"}) || len(done.list("lanes.left")) != 0 ||
		done.str("record.outcome") != "merged" {
		t.Errorf("done: %v", done)
	}
}

// 0.38.1's tests/test_readers_lanes.py CleanupTest.test_a_ticket_abandoned_with_lanes_open_and_its_archive_kept_loses_nothing:
// the lanes' commits are bundled, a lane's uncommitted work saved as a patch and its new files kept, and the commands
// the answer gives bring every lane back in a fresh clone.
func TestALanesWorkAbandonedWithItsArchiveKeptComesBack(t *testing.T) {
	t.Parallel()
	s := lanesFixture(t)
	tips := map[string]string{}
	for _, name := range []string{"L1", "L2"} {
		tips[name] = strings.TrimSpace(s.GitIn(s.lane(name), "rev-parse", "HEAD"))
	}
	s.put(s.lane("L2"), map[string]string{"app/release.py": "def release():\n    return 'half done'\n", "README.md": "# Sample, changed in L2\n"})
	plan := s.ok("plan", "LOCAL-001", "--abandon", why, "--keep-archive")
	if plan.get("allowed") != true || !slices.Equal(strs(plan.get("would.save_lane_uncommitted")), []string{"L2"}) || plan.get("would.bundle_lanes") != true {
		t.Fatalf("plan: %v", plan)
	}
	done := s.ok("run", "LOCAL-001", "--abandon", why, "--keep-archive")
	s.assertClean()
	names := s.members("LOCAL-001.tar.gz")
	for _, want := range []string{"LOCAL-001/lanes/L1/lane.json", "LOCAL-001/lanes/L2/lane.json", "LOCAL-001/lanes.bundle",
		"LOCAL-001/lanes-saved/L2/uncommitted.patch", "LOCAL-001/lanes-saved/L2/untracked/app/release.py"} {
		if !slices.Contains(names, want) {
			t.Errorf("%s is not archived", want)
		}
	}
	s.noCheckoutArchived(names)
	deleted := strs(done.get("lanes.branches_deleted"))
	slices.Sort(deleted)
	restore := done.list("lanes.restore")
	if done.str("lanes.bundle") != "LOCAL-001/lanes.bundle" || !slices.Equal(deleted, []string{"mach-lane/LOCAL-001/L1", "mach-lane/LOCAL-001/L2"}) || len(restore) != 2 {
		t.Fatalf("lanes: %v", done.get("lanes"))
	}
	if r := restore[0].(string); !strings.HasPrefix(r, "The lane branches' ") ||
		!strings.Contains(r, "git fetch LOCAL-001/lanes.bundle 'refs/heads/mach-lane/LOCAL-001/*:refs/heads/mach-lane/LOCAL-001/*'") {
		t.Errorf("restore: %s", r)
	}
	if !strings.Contains(restore[1].(string), "made against commit "+tips["L2"]) {
		t.Errorf("restore: %s", restore[1])
	}

	// Getting it back, as the answer says, in a fresh clone that never had the lanes' commits.
	out := t.TempDir()
	for _, name := range []string{"LOCAL-001/lanes.bundle", "LOCAL-001/lanes-saved/L2/uncommitted.patch", "LOCAL-001/lanes-saved/L2/untracked/app/release.py"} {
		s.put(out, map[string]string{name: s.member("LOCAL-001.tar.gz", name)})
	}
	clone := filepath.Join(t.TempDir(), "clone")
	s.Git("clone", "-q", "--no-local", s.Dir, clone)
	if exec.Command("git", "-C", clone, "cat-file", "-e", tips["L1"]).Run() == nil {
		t.Fatal("the clone already has the lanes' commits")
	}
	s.GitIn(clone, "fetch", "-q", filepath.Join(out, "LOCAL-001", "lanes.bundle"), "refs/heads/mach-lane/LOCAL-001/*:refs/heads/mach-lane/LOCAL-001/*")
	for name, tip := range tips {
		if got := strings.TrimSpace(s.GitIn(clone, "rev-parse", "mach-lane/LOCAL-001/"+name)); got != tip {
			t.Errorf("%s came back at %s, not %s", name, got, tip)
		}
	}
	lane := filepath.Join(t.TempDir(), "lane-L2")
	s.GitIn(clone, "worktree", "add", "-q", lane, tips["L2"])
	s.GitIn(lane, "apply", filepath.Join(out, "LOCAL-001", "lanes-saved", "L2", "uncommitted.patch"))
	if data, _ := os.ReadFile(filepath.Join(lane, "README.md")); string(data) != "# Sample, changed in L2\n" {
		t.Errorf("README.md after the patch: %q", data)
	}
	if got := s.member("LOCAL-001.tar.gz", "LOCAL-001/lanes-saved/L2/untracked/app/release.py"); got != "def release():\n    return 'half done'\n" {
		t.Errorf("the untracked file: %q", got)
	}
	if !strings.Contains(s.member("LOCAL-001.tar.gz", "LOCAL-001/lanes/L2/lane.json"), "T04") {
		t.Error("the lane's state is kept")
	}
}

// 0.38.1's tests/test_readers_lanes.py CleanupTest.test_with_no_archive_the_lanes_work_stays_in_git_for_a_merged_ticket: with
// no archive, a lane commit the join never took is kept under MACH's own refs with a command that brings it back.
func TestWithNoArchiveALanesUnjoinedCommitStaysInGit(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	s := lanesFixture(t)
	s.finishedInTwoLanes()
	commits := s.laneCommitsOf("L1")
	s.Git("worktree", "add", "-q", "-b", "mach-lane/LOCAL-001/L1", s.lane("L1"), commits[len(commits)-1])
	s.GitIn(s.lane("L1"), "commit", "-q", "--allow-empty", "-m", "a lane commit the join never took")
	tip := strings.TrimSpace(s.GitIn(s.lane("L1"), "rev-parse", "HEAD"))
	s.merge()
	s.cell(map[string]any{"stage": "approved"})
	done := s.ok("run", "LOCAL-001")
	if done.get("archive") != nil || len(s.tarballs()) != 0 {
		t.Errorf("an archive was written: %v", done.get("archive"))
	}
	s.assertClean()
	const ref = "refs/mach/lanes-set-aside/LOCAL-001/L1/1"
	var bring string
	for _, item := range done.list("kept_in_git") {
		if m := item.(map[string]any); m["name"] == ref {
			if m["commit"] != tip {
				t.Errorf("%s holds %v, not %s", ref, m["commit"], tip)
			}
			bring, _ = m["bring_back"].(string)
		}
	}
	if bring == "" {
		t.Fatalf("kept in git: %v", done.get("kept_in_git"))
	}
	fields := shellWords(bring)
	if len(fields) == 0 || fields[0] != "git" {
		t.Fatalf("bring back: %s", bring)
	}
	cmd := exec.Command("git", fields[1:]...)
	cmd.Dir = s.Dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Errorf("%s: %v %s", bring, err, out)
	}
	if !strings.Contains(done.str("lanes.note"), "kept in Git under refs/mach/") {
		t.Errorf("note: %s", done.str("lanes.note"))
	}
}

// 0.38.1's tests/test_readers_lanes.py CleanupTest.test_a_ticket_abandoned_with_lanes_open_is_deleted_for_good (the owner's rule
// of 2026-11-27): every lane worktree and branch, the ticket's branch and every ref MACH kept for it go, said first.
func TestAnAbandonedTicketsLanesAreDeletedForGood(t *testing.T) {
	t.Parallel()
	s := lanesFixture(t)
	s.put(s.lane("L2"), map[string]string{"app/release.py": "def release():\n    return 'half done'\n", "README.md": "# Sample, changed in L2\n"})
	s.Git("update-ref", "refs/mach/lane-files/LOCAL-001/L1/1", "HEAD")
	plan := s.ok("plan", "LOCAL-001", "--abandon", why)
	if plan.get("deletes_for_good") != true || !strings.Contains(plan.str("in_words"), "Nothing is archived or kept") {
		t.Fatalf("plan: %v", plan)
	}
	if n, _ := plan.get("deletes.lane_commits").(float64); n <= 0 {
		t.Errorf("lane commits: %v", plan.get("deletes"))
	}
	if n, _ := plan.get("deletes.uncommitted_files").(float64); n <= 0 {
		t.Errorf("uncommitted files: %v", plan.get("deletes"))
	}
	done := s.ok("run", "LOCAL-001", "--abandon", why)
	if done.get("archive") != nil || len(s.tarballs()) != 0 {
		t.Error("an archive was written")
	}
	s.assertClean()
	if slices.Contains(strings.Fields(s.branches()), branch) || len(s.refs()) != 0 || len(done.list("kept_in_git")) != 0 {
		t.Errorf("kept: branches %s, refs %v, %v", s.branches(), s.refs(), done.get("kept_in_git"))
	}
	deleted := strs(done.get("lanes.branches_deleted"))
	slices.Sort(deleted)
	if !slices.Equal(deleted, []string{"mach-lane/LOCAL-001/L1", "mach-lane/LOCAL-001/L2"}) || done.get("lanes.restore") != nil ||
		!strings.Contains(done.str("lanes.note"), "deleted") {
		t.Errorf("lanes: %v", done.get("lanes"))
	}
}

// 0.38.1's tests/test_readers_lanes.py CleanupTest.test_a_half_made_join_is_removed_too.
func TestAHalfMadeJoinIsRemovedToo(t *testing.T) {
	t.Parallel()
	s := lanesFixture(t)
	fork := strings.TrimSpace(s.Git("merge-base", "mach-lane/LOCAL-001/L1", "mach-lane/LOCAL-001/L2"))
	s.Git("worktree", "add", "-q", "-b", "mach-lane/LOCAL-001/join", filepath.Join(s.root, "lanes", "join", "repo"), fork)
	done := s.ok("run", "LOCAL-001", "--abandon", why)
	s.assertClean()
	if !slices.Contains(strs(done.get("lanes.branches_deleted")), "mach-lane/LOCAL-001/join") {
		t.Errorf("lanes: %v", done.get("lanes"))
	}
}

// 0.38.1's tests/test_readers_lanes.py CleanupTest.test_a_folder_that_is_not_a_lane_worktree_is_left_for_a_person.
func TestAFolderUnderLanesThatIsNotAWorktreeIsLeftForAPerson(t *testing.T) {
	t.Parallel()
	s := lanesFixture(t)
	s.put(s.root, map[string]string{"lanes/L7/repo/notes.txt": "mine\n"})
	ran := s.Mach("cleanup", "run", "LOCAL-001", "--abandon", why)
	if ran.Code != 1 || !strings.Contains(ran.Stdout+ran.Stderr, "lanes/L7/repo is not a Git worktree, so nothing else holds what is in it. Nothing was touched. Move it out of") {
		t.Fatalf("run: %d %s %s", ran.Code, ran.Stdout, ran.Stderr)
	}
	if s.Read(".factory/worktrees/LOCAL-001/lanes/L7/repo/notes.txt") != "mine\n" {
		t.Error("the folder was touched")
	}
	if got := s.Git("worktree", "list"); strings.Count(got, "/lanes/") != 2 {
		t.Errorf("worktrees: %s", got)
	}
	if len(s.tarballs()) != 0 {
		t.Error("an archive was written")
	}
}

// 0.38.1's tests/test_readers_lanes.py CleanupWithoutLanesTest: a ticket without lanes is planned and cleaned as before, with
// nothing said of lanes.
func TestATicketWithoutLanesIsCleanedWithNothingOfLanes(t *testing.T) {
	t.Parallel()
	s := newScene(t)
	s.mergedAndApproved()
	plan := s.ok("plan", "LOCAL-001", "--keep-archive")
	if _, ok := plan["lanes"]; ok {
		t.Errorf("the plan says lanes: %v", plan["lanes"])
	}
	would, _ := plan.get("would").(map[string]any)
	for key := range would {
		if strings.Contains(key, "lane") {
			t.Errorf("the plan would %s", key)
		}
	}
	done := s.ok("run", "LOCAL-001", "--keep-archive")
	if _, ok := done["lanes"]; ok {
		t.Errorf("the run says lanes: %v", done["lanes"])
	}
	for _, n := range s.members("LOCAL-001.tar.gz") {
		if strings.Contains(n, "lanes") {
			t.Errorf("archived: %s", n)
		}
	}
}
