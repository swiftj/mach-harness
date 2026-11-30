"""A ticket's checkout as a plain local clone, where Git refuses a worktree (skills/intent/scripts/workspace.py).

A strict Claude Code sandbox that protects the project's Git folders refuses Git its own admin folders (`.git/worktrees/`)
and its settings (`.git/config`), so `git worktree add` fails; committing, fetching into the project and merging still
work. These tests simulate that refusal for real: the project's `.git/worktrees` is a read-only folder (chmod 555), or a
`config.lock` file stands in `.git/` so `git config` cannot write. `auto` falls back to a clone, says so once and
remembers it; the clone leaves out `.claude/` and `.mcp.json`; and a ticket goes the whole way on a clone (build, main
merged in, verify, merge, cleanup and abandon, lanes), by running existing classes of the other stations' tests with the
sandbox simulated, so every station's own checks are made on a clone.

What they cannot prove: that the real sandbox refuses exactly these writes and allows the rest (fetching into the
project's `.git`, a clone's own `.git` under .factory/worktrees).
"""

import json
import os
import shutil
import sys
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT / "skills" / "intent" / "scripts"))
sys.path.insert(0, str(ROOT / "tests"))
import workspace  # noqa: E402
import test_cell  # noqa: E402
import test_cell_workspace  # noqa: E402
import test_build_lanes  # noqa: E402
import test_cell_lanes  # noqa: E402
import test_cleanup  # noqa: E402
import test_cleanup_archive  # noqa: E402
from test_cell_workspace import git, put  # noqa: E402


def protect(project):
    """The sandbox's refusal: Git cannot make or remove a worktree's admin folder in the project's .git/worktrees."""
    folder = Path(project) / ".git" / "worktrees"
    folder.mkdir(exist_ok=True)
    os.chmod(folder, 0o555)


def unprotect(project):
    folder = Path(project) / ".git" / "worktrees"
    if folder.is_dir():
        os.chmod(folder, 0o755)


def admin_folders(project):
    folder = Path(project) / ".git" / "worktrees"
    return sorted(os.listdir(folder)) if folder.is_dir() else []


class Sandboxed:
    """For a class of another station's tests: the project's .git/worktrees is read-only, so every ticket is a clone."""

    def sample_project(self):
        super().sample_project()
        protect(self.project)

    def setUp(self):
        if hasattr(os, "geteuid") and os.geteuid() == 0:
            self.skipTest("as root, a read-only folder refuses nothing")
        super().setUp()
        self.addCleanup(unprotect, self.project)

    def tearDown(self):
        cell = self.project / ".factory" / "worktrees" / "LOCAL-001" / "cell.json"
        if cell.is_file():
            self.assertEqual(json.loads(cell.read_text()).get("checkout"), "clone", "the ticket was made a clone")
        self.assertEqual(admin_folders(self.project), [], "nothing was made in the project's .git/worktrees")
        super().tearDown()

    def worktrees(self):  # the lanes' worktrees are in the clone's own Git
        repo = self.project / ".factory" / "worktrees" / "LOCAL-001" / "repo"
        home = workspace.git_home(self.project, repo) if repo.is_dir() else self.project
        return [line for line in git(home, "worktree", "list", "--porcelain").stdout.splitlines() if line.startswith("worktree ") and "/lanes/" in line]


# The whole way on a clone: the other stations' own tests, with the sandbox simulated.

class CloneBuildTest(Sandboxed, test_cell_workspace.BuildTest):
    """Build: main moves and the start merges it in; the tasks' commits; the report."""


class CloneMergeTest(Sandboxed, test_cell_workspace.MergeTest):
    """Verify, the merge station's re-validation on a main that moved, landing on main, then cleanup."""


class CloneAbandonTest(Sandboxed, test_cell_workspace.AbandonTest):
    """Abandon: the branch is bundled, the clone deleted, no stale branch."""


class CloneTwoLanesTest(Sandboxed, test_build_lanes.TwoLanesTest):
    """Lanes on a clone: opened, built, joined (landed), removed."""


class CloneSharedFileTest(Sandboxed, test_build_lanes.SharedFileTest):
    """A lane set aside on a clone: its tip kept under refs/mach/, which the project then holds."""


class CloneResumeTest(Sandboxed, test_build_lanes.ResumeTest):
    """A lane's worktree made again on a clone. Where the original test removes or makes a lane's worktree by hand with the
    project's Git, the same is done here with the clone's, which holds a clone's lanes."""

    def home(self):
        return workspace.git_home(self.project, self.work)

    def test_a_missing_worktree_is_made_again_on_its_committed_work(self):
        L1, TICKET = test_build_lanes.L1, test_build_lanes.TICKET
        self.ready_lanes()
        self.ok("start", TICKET)
        self.open_lanes()
        self.build_lane("L1", L1[:1])
        git(self.home(), "worktree", "remove", "--force", str(self.lane_work("L1")))
        self.assertIn("has no worktree", self.refused("next", TICKET, "--lane", "L1"))
        self.open_lanes()
        self.assertTrue((self.lane_work("L1") / "tests/test_invite.py").is_file())
        self.assertEqual(self.ok("next", TICKET, "--lane", "L1")["task"], "T02")

    def test_a_lost_branch_is_put_back_at_the_lanes_last_commit(self):
        L1, L2, TICKET = test_build_lanes.L1, test_build_lanes.L2, test_build_lanes.TICKET
        self.ready_lanes()
        self.ok("start", TICKET)
        self.open_lanes()
        self.build_lane("L1", L1[:1])
        git(self.home(), "worktree", "remove", "--force", str(self.lane_work("L1")))
        git(self.home(), "branch", "-D", "mach-lane/LOCAL-001/L1")
        self.open_lanes()
        self.assertTrue((self.lane_work("L1") / "tests/test_invite.py").is_file(), "no committed work is lost")
        self.build_lane("L1", L1[1:])
        self.build_lane("L2", L2)
        self.assertEqual(self.ok("join", TICKET)["landed"], 4)
        self.assertEqual(git(self.project, "branch", "--list", "mach-lane/*").stdout.strip(), "", "the project keeps no lane branch after the join")

    def test_a_folder_that_is_not_the_lanes_worktree_is_left_for_a_person(self):
        TICKET, HOLDER = test_build_lanes.TICKET, test_build_lanes.HOLDER
        self.ready_lanes()
        self.ok("start", TICKET)
        self.open_lanes()
        git(self.home(), "worktree", "remove", "--force", str(self.lane_work("L2")))
        self.put(self.lane_work("L2"), {"notes.txt": "mine\n"})
        self.assertIn("is not this lane's worktree", self.refused("lanes-open", TICKET, "--holder", HOLDER))
        self.assertEqual((self.lane_work("L2") / "notes.txt").read_text(), "mine\n")

    def test_a_join_stopped_while_landing_starts_again_from_the_fork_point(self):
        L1, L2, TICKET = test_build_lanes.L1, test_build_lanes.L2, test_build_lanes.TICKET
        self.ready_lanes()
        self.ok("start", TICKET)
        self.open_lanes()
        self.build_lane("L1", L1)
        self.build_lane("L2", L2)
        fork = self.state()["lanes"]["fork"]
        join_repo = self.cellroot / "lanes/join/repo"
        workspace.create(self.home(), join_repo, "mach-lane/LOCAL-001/join", start=fork)
        for sha in [t["commit"] for t in self.lane_state("L1")["tasks"]]:
            git(join_repo, "cherry-pick", sha)
        joined = self.ok("join", TICKET)
        self.assertEqual((joined["status"], joined["landed"]), ("JOINED", 4))
        self.assertEqual(int(git(self.work, "rev-list", "--count", f"{fork}..HEAD").stdout), 4)
        self.assertEqual((self.branches(), self.worktrees()), ([], []))


class ByHand:
    """The cleanup tests commit in the ticket's checkout with Git itself (`worked`), where a station's step would have; a clone's
    commit reaches the project when a station step ends (workspace.settle), so it is done here as that step would."""

    def worked(self):
        super().worked()
        workspace.settle(self.project, "LOCAL-001", False)

    def merge(self):  # a person's merge in the project; the next station step's settle brings the new main into the clone
        super().merge()
        workspace.settle(self.project, "LOCAL-001", True)


class CloneCleanupRunTest(Sandboxed, ByHand, test_cleanup.RunTest):
    """Cleanup of a merged ticket on a clone: the archive, the clone's folder deleted, the branch deleted."""


class CloneCleanupAbandonTest(Sandboxed, ByHand, test_cleanup.AbandonTest):
    """Abandon on a clone, with the work a person committed in the clone straight away (the project takes it first)."""


class CloneLaneRefsTest(Sandboxed, ByHand, test_cleanup.LaneRefsTest):
    """Cleanup of a ticket built in lanes on a clone: what only the lanes hold is kept, in the project's Git. The fixture also
    writes another ticket's ref from this ticket's checkout, which MACH never does; on a clone it is written in the project."""

    def set_aside(self):
        tip = super().set_aside()
        workspace.settle(self.project, "LOCAL-001", False)
        self.assertEqual(git(self.project, "update-ref", self.OTHER, tip).returncode, 0)
        return tip

    def keep_lane_refs(self):
        tip = super().keep_lane_refs()
        workspace.settle(self.project, "LOCAL-001", False)
        git(self.project, "update-ref", "-d", self.REF)  # the fixture's deletion, made where the project holds the ref
        return tip


class CloneKeptInGitTest(Sandboxed, ByHand, test_cleanup_archive.KeptInGitTest):
    """With no archive: what MACH kept for the ticket under refs/mach/ stays in the project's Git after its clone is gone. The
    refs are written in the clone, where the stations write them, and reach the project when the step ends."""

    def test_a_replanned_build_s_refs_and_set_aside_lanes_stay_in_git(self):
        self.worked()
        self.configure(archive="none")
        before = git(self.work, "rev-parse", "HEAD").stdout.strip()
        self.put(self.work, {"app/old_plan.py": "OLD = 1\n"})
        git(self.work, "add", "-A")
        git(self.work, "commit", "-q", "-m", "the old plan's work")
        old = git(self.work, "rev-parse", "HEAD").stdout.strip()
        refs = ["refs/mach/replan/LOCAL-001/1", "refs/mach/lanes-set-aside/LOCAL-001/L2/1", "refs/mach/lane-files/LOCAL-001/L1/1"]
        for ref in refs:
            git(self.work, "update-ref", ref, old)
        git(self.work, "reset", "-q", "--hard", before)
        workspace.settle(self.project, "LOCAL-001", False)
        self.merge()
        self.set_cell(stage="merged", merged={"commit": git(self.project, "rev-parse", "main").stdout.strip(), "at": "x", "method": "local", "landed_commit": before})
        done = self.c_ok("run", "LOCAL-001")
        self.assert_no_archive(done)
        self.assertFalse(self.cellroot.exists())
        self.assertEqual(sorted(self.refs()), sorted(refs), "every ref MACH kept stays, in the project")
        listed = {item["name"]: item for item in done["kept_in_git"]}
        for ref in refs:
            self.assertIn("the old plan's work", self.check(listed[ref]))


class CloneReplanWithLanesTest(Sandboxed, test_cell_lanes.ReplanWithLanesTest):
    """A re-plan of a build in lanes on a clone: each lane's work kept under refs/mach/replan/, the lanes removed."""


class FallbackTest(test_cell.Base):
    def setUp(self):
        if hasattr(os, "geteuid") and os.geteuid() == 0:
            self.skipTest("as root, a read-only folder refuses nothing")
        super().setUp()
        self.addCleanup(unprotect, self.project)

    def open_json(self, ticket):
        code, out, err = test_cell.run("open", ticket, project=self.project)
        self.assertEqual(code, 0, err)
        return json.loads(out)

    def cell(self, ticket):
        return json.loads((self.project / ".factory/worktrees" / ticket / "cell.json").read_text())

    def setting(self, value):
        put(self.project, {".factory/config.json": json.dumps({"workspace": {"isolation": value}})})

    def test_auto_falls_back_to_a_clone_says_so_once_and_remembers(self):
        protect(self.project)
        first = self.open_json("LOCAL-001")
        repo = self.project / ".factory/worktrees/LOCAL-001/repo"
        self.assertTrue(workspace.is_clone(repo))
        self.assertEqual((first["isolation"], first["checkout"]), ("worktree", "clone"))
        said = first["checkout_notice"]
        self.assertTrue(said.startswith("Git could not make a worktree here ("), said)
        self.assertIn("Permission denied", said)
        self.assertTrue(said.endswith("which is what a sandbox protecting the repository's Git folders produces, so MACH keeps each ticket's work in "
                                      "its own clone under .factory/worktrees instead. Nothing else changes. To choose yourself, set "
                                      "workspace.isolation in .factory/config.json."), said)
        self.assertNotIn("—", said)
        remembered = workspace.remembered(self.project)
        self.assertEqual(remembered["checkout"], "clone")
        self.assertIn("Permission denied", remembered["git_said"])
        self.assertTrue(str(workspace._remembered_path(self.project)).endswith(".factory/local/workspace.json"))  # noqa: SLF001
        self.assertFalse((self.project / ".factory/config.json").exists(), "the shared settings are not written")
        # The project holds the ticket's branch, as it does for a worktree; nothing is in its .git/worktrees.
        self.assertEqual(git(self.project, "rev-parse", "feature/LOCAL-001").stdout, git(repo, "rev-parse", "HEAD").stdout)
        self.assertEqual(admin_folders(self.project), [])
        # The second ticket goes straight to a clone, and nothing is said again. Even with Git able to make worktrees again.
        unprotect(self.project)
        second = self.open_json("LOCAL-002")
        self.assertEqual(second["checkout"], "clone")
        self.assertNotIn("checkout_notice", second)
        self.assertEqual(admin_folders(self.project), [])

    def test_a_locked_config_falls_back_to_a_clone(self):
        """Git cannot turn on extensions.worktreeConfig: the repository's settings are protected."""
        lock = self.project / ".git" / "config.lock"
        lock.write_text("")
        self.addCleanup(lambda: lock.exists() and lock.unlink())
        info = self.open_json("LOCAL-001")
        self.assertEqual(info["checkout"], "clone")
        self.assertIn("could not lock config file", info["checkout_notice"])
        self.assertFalse(workspace.setting_on(self.project))

    def test_the_clone_leaves_out_claude_config_and_the_branch_keeps_it(self):
        put(self.project, test_cell_workspace.CLAUDE_FILES)
        git(self.project, "add", "-A")
        git(self.project, "commit", "-q", "-m", "config")
        protect(self.project)
        self.open_json("LOCAL-001")
        repo = self.project / ".factory/worktrees/LOCAL-001/repo"
        found = [str(path.relative_to(repo)) for path in repo.rglob("*") if ".git" not in path.relative_to(repo).parts
                 and (".claude" in path.parts or path.name == ".mcp.json")]
        self.assertEqual(found, [])
        self.assertEqual(git(repo, "status", "--porcelain", "--untracked-files=all").stdout, "")
        self.assertEqual(git(repo, "show", "HEAD:.mcp.json").stdout, test_cell_workspace.CLAUDE_FILES[".mcp.json"])
        config = (repo / ".git" / "config").read_text()
        self.assertNotIn("hooksPath", config)
        self.assertNotIn("credential", config)
        self.assertEqual(sorted(p.name for p in (repo / ".git" / "hooks").glob("*") if not p.name.endswith(".sample")), [])

    def test_the_clone_has_origin_as_the_project_does(self):
        git(self.project, "remote", "add", "origin", "https://example.invalid/team/app.git")
        self.setting("clone")
        self.open_json("LOCAL-001")
        repo = self.project / ".factory/worktrees/LOCAL-001/repo"
        self.assertEqual(git(repo, "remote", "get-url", "origin").stdout.strip(), "https://example.invalid/team/app.git")
        self.assertEqual(Path(git(repo, "remote", "get-url", workspace.PROJECT_REMOTE).stdout.strip()).resolve(), self.project.resolve())

    def test_the_branch_is_pushed_from_the_project_with_the_projects_own_settings(self):
        """A pull request's push from a clone goes through the project: a project-only url.<base>.insteadOf rewrite (as a
        credential helper, a proxy or an SSH command would be) applies, and the clone never needed it."""
        sys.path.insert(0, str(ROOT / "skills" / "merge" / "scripts"))
        import merge  # noqa: E402
        remote = Path(self.tmp.name) / "remote.git"
        self.assertEqual(git(self.project.parent, "init", "-q", "--bare", str(remote)).returncode, 0)
        git(self.project, "remote", "add", "origin", "mach-test://team/app.git")
        git(self.project, "config", f"url.{remote.as_uri()}.insteadOf", "mach-test://team/app.git")
        self.assertEqual(git(self.project, "push", "-q", "origin", "main").returncode, 0, "the rewrite is what makes the remote reachable")
        protect(self.project)
        self.open_json("LOCAL-001")
        repo = self.project / ".factory/worktrees/LOCAL-001/repo"
        self.assertEqual(git(repo, "config", "--get-regexp", r"^url\.").stdout, "", "the clone holds no transport settings")
        self.assertNotEqual(git(repo, "push", "-q", "origin", "feature/LOCAL-001").returncode, 0, "from the clone itself the remote is unknown")
        put(repo, {"app.py": "x = 1\n"})
        git(repo, "add", "-A")
        git(repo, "commit", "-q", "-m", "work")
        pushed = merge.push_branch(merge.Cell(self.project, "LOCAL-001"))
        self.assertEqual(pushed.returncode, 0, pushed.stderr)
        self.assertEqual(git(remote, "rev-parse", "feature/LOCAL-001").stdout, git(repo, "rev-parse", "HEAD").stdout)
        self.assertEqual(git(self.project, "config", "--get", "branch.feature/LOCAL-001.remote").stdout, "", "no upstream is written in the project")

    def test_an_origin_with_a_password_in_it_is_not_copied(self):
        git(self.project, "remote", "add", "origin", "https://someone:s3cret@example.invalid/team/app.git")
        self.setting("clone")
        self.open_json("LOCAL-001")
        repo = self.project / ".factory/worktrees/LOCAL-001/repo"
        self.assertNotIn("s3cret", (repo / ".git" / "config").read_text())
        self.assertEqual(git(repo, "remote").stdout.split(), [workspace.PROJECT_REMOTE])

    def test_worktree_forced_keeps_the_error_and_names_the_setting(self):
        self.setting("worktree")
        protect(self.project)
        code, out, err = test_cell.run("open", "LOCAL-001", project=self.project)
        self.assertEqual((code, out), (2, ""))
        self.assertIn("LOCAL-001 was not opened, and no work happens in the project root instead.", err)
        self.assertIn("git worktree add said:", err)
        self.assertTrue(err.strip().endswith(workspace.CLONE_HINT), err)
        self.assertFalse((self.project / ".factory/worktrees/LOCAL-001").exists())
        self.assertIsNone(workspace.remembered(self.project))

    def test_clone_forced_makes_a_clone_where_a_worktree_would_work(self):
        self.setting("clone")
        info = self.open_json("LOCAL-001")
        self.assertEqual(info["checkout"], "clone")
        self.assertNotIn("checkout_notice", info)
        self.assertIsNone(workspace.remembered(self.project), "chosen, not learned")
        self.assertTrue(workspace.is_clone(self.project / ".factory/worktrees/LOCAL-001/repo"))

    def test_an_unknown_setting_is_auto(self):
        self.setting("both")
        self.assertEqual(workspace.isolation_setting(self.project), "auto")
        self.assertEqual(self.open_json("LOCAL-001")["checkout"], "worktree")

    def test_the_listing_finds_both_kinds_and_removing_leaves_nothing(self):
        self.assertEqual(self.open_json("LOCAL-001")["checkout"], "worktree")
        protect(self.project)
        self.assertEqual(self.open_json("LOCAL-002")["checkout"], "clone")
        listed = {Path(item["path"]).parent.name if item["checkout"] != "main" else "main": (item["checkout"], item["branch"])
                  for item in workspace.list_checkouts(self.project)}
        self.assertEqual(listed, {"main": ("main", "main"), "LOCAL-001": ("worktree", "feature/LOCAL-001"), "LOCAL-002": ("clone", "feature/LOCAL-002")})
        self.assertIsNone(workspace.remove_checkout(self.project, self.project / ".factory/worktrees/LOCAL-002/repo"))
        self.assertFalse((self.project / ".factory/worktrees/LOCAL-002/repo").exists())
        unprotect(self.project)
        self.assertIsNone(workspace.remove_checkout(self.project, self.project / ".factory/worktrees/LOCAL-001/repo"))
        self.assertEqual(admin_folders(self.project), [])

    def test_a_ticket_opened_before_has_no_checkout_field_and_is_a_worktree(self):
        self.open_json("LOCAL-001")
        info = self.cell("LOCAL-001")
        info.pop("checkout")
        (self.project / ".factory/worktrees/LOCAL-001/cell.json").write_text(json.dumps(info))
        self.assertEqual(workspace.checkout_of(info), "worktree")
        workspace.settle(self.project, "LOCAL-001", True)  # nothing to do for a worktree
        self.assertIsNone(workspace.checkout_of({"isolation": "none"}))

    def test_sync_moves_the_branch_out_and_main_in(self):
        protect(self.project)
        self.open_json("LOCAL-001")
        repo = self.project / ".factory/worktrees/LOCAL-001/repo"
        put(repo, {"app.py": "x = 1\n"})
        git(repo, "add", "-A")
        git(repo, "commit", "-q", "-m", "work")
        git(repo, "update-ref", "refs/mach/cell-files/LOCAL-001/1", "HEAD")
        put(self.project, {"main.txt": "moved\n"})
        git(self.project, "add", "-A")
        git(self.project, "commit", "-q", "-m", "main moved")
        workspace.settle(self.project, "LOCAL-001", True)
        self.assertEqual(git(self.project, "rev-parse", "feature/LOCAL-001").stdout, git(repo, "rev-parse", "HEAD").stdout)
        self.assertEqual(git(self.project, "rev-parse", "refs/mach/cell-files/LOCAL-001/1").stdout, git(repo, "rev-parse", "HEAD").stdout)
        self.assertEqual(git(repo, "rev-parse", "main").stdout, git(self.project, "rev-parse", "main").stdout)
        self.assertEqual(git(repo, "symbolic-ref", "--short", "HEAD").stdout.strip(), "feature/LOCAL-001", "the clone's own branch is never moved")

    def test_a_failed_sync_is_said_plainly(self):
        protect(self.project)
        self.open_json("LOCAL-001")
        repo = self.project / ".factory/worktrees/LOCAL-001/repo"
        moved = self.project.parent / "elsewhere"
        shutil.move(str(self.project / ".git"), str(moved))
        try:
            with self.assertRaises(workspace.WorkspaceError) as caught:
                workspace.sync_in(self.project, repo)
        finally:
            shutil.move(str(moved), str(self.project / ".git"))
        self.assertIn("MACH could not bring the project's main branch and MACH's refs into the ticket's clone: Git said:", str(caught.exception))


if __name__ == "__main__":
    unittest.main()


# A ticket whose checkout folder is gone (a sandbox that stopped Git part-way leaves the record without the folder).

def run_next(project, ticket):
    import subprocess
    return subprocess.run([sys.executable, str(ROOT / "skills" / "run" / "scripts" / "run.py"), "--project", str(project), "next", ticket],
                          capture_output=True, text=True)


class MissingCheckoutTest(test_cell_workspace.MainBase, test_cell_workspace.Sandbox):
    """The record says the ticket has a checkout and the folder is not there: MACH makes it again on the ticket's branch at
    its last commit and carries on; it never fails inside Git."""

    def lose_checkout(self):
        self.ready()
        self.ok("start", test_cell_workspace.TICKET)
        self.build_through("T01")
        head = self.head()
        shutil.rmtree(self.work)
        return head

    def carry_on(self):
        """The next task is built on the checkout that came back."""
        import test_build
        self.put(self.work, {"app/invite.py": test_build.IMPL})
        self.ok("green", test_cell_workspace.TICKET, "T02")

    def test_next_makes_the_checkout_again_and_the_build_carries_on(self):
        head = self.lose_checkout()
        done = run_next(self.project, test_cell_workspace.TICKET)
        self.assertEqual(done.returncode, 0, done.stderr)
        self.assertNotIn("Traceback", done.stderr)
        self.assertEqual(json.loads(done.stdout)["action"], "build")
        self.assertEqual(self.head(), head, "the checkout is back on the branch's last commit")
        self.carry_on()

    def test_a_station_step_makes_it_again_too(self):
        head = self.lose_checkout()
        self.assertEqual(workspace.restore(self.project, test_cell_workspace.TICKET)["checkout"], "worktree")
        self.assertEqual(self.head(), head)
        self.assertIsNone(workspace.restore(self.project, test_cell_workspace.TICKET), "nothing to do when the folder is there")

    def test_under_the_sandbox_it_comes_back_as_a_clone_and_the_record_says_so(self):
        if hasattr(os, "geteuid") and os.geteuid() == 0:
            self.skipTest("as root, a read-only folder refuses nothing")
        head = self.lose_checkout()
        protect(self.project)  # Git can neither drop its stale record of the old worktree nor make a new one
        self.addCleanup(unprotect, self.project)
        done = run_next(self.project, test_cell_workspace.TICKET)
        self.assertEqual(done.returncode, 0, done.stderr)
        self.assertEqual(json.loads(done.stdout)["action"], "build")
        cell = json.loads((self.project / ".factory" / "worktrees" / test_cell_workspace.TICKET / "cell.json").read_text())
        self.assertEqual(cell["checkout"], "clone")
        self.assertTrue(workspace.is_clone(self.work))
        self.assertEqual(self.head(), head)
        self.carry_on()

    def test_without_the_branch_it_stops_in_plain_words(self):
        self.lose_checkout()
        git(self.project, "worktree", "prune")
        git(self.project, "branch", "-D", json.loads((self.project / ".factory" / "worktrees" / test_cell_workspace.TICKET / "cell.json").read_text())["branch"])
        done = run_next(self.project, test_cell_workspace.TICKET)
        self.assertEqual(done.returncode, 0, done.stderr)
        said = json.loads(done.stdout)
        self.assertEqual((said["action"], said["needs"]), ("stop", "checkout"))
        self.assertIn("checkout folder", said["reason"])


class CloneWithoutHooksTest(unittest.TestCase):
    """A sandbox refuses writes to any .git/hooks folder, a new clone's too. Git copies its sample hooks there from its
    template folder when it clones; MACH's clone copies nothing from it. Simulated with a template folder whose hook
    cannot be read, which stops a plain `git clone` the same way ("cannot copy ... hooks/commit-msg.sample")."""

    def setUp(self):
        import tempfile
        if hasattr(os, "geteuid") and os.geteuid() == 0:
            self.skipTest("as root, an unreadable file refuses nothing")
        self.tmp = Path(tempfile.mkdtemp()).resolve()
        self.addCleanup(shutil.rmtree, str(self.tmp), True)
        self.project = self.tmp / "project"
        self.project.mkdir()
        git(self.project, "init", "-q", "-b", "main")
        git(self.project, "config", "user.name", "T")
        git(self.project, "config", "user.email", "t@example.com")
        put(self.project, {"README.md": "# p\n"})
        git(self.project, "add", "-A")
        git(self.project, "commit", "-q", "-m", "init")
        template = self.tmp / "template" / "hooks"
        template.mkdir(parents=True)
        (template / "commit-msg.sample").write_text("#!/bin/sh\n")
        os.chmod(template / "commit-msg.sample", 0)
        self.was = os.environ.get("GIT_TEMPLATE_DIR")
        os.environ["GIT_TEMPLATE_DIR"] = str(template.parent)
        self.addCleanup(lambda: os.environ.pop("GIT_TEMPLATE_DIR", None) if self.was is None else os.environ.__setitem__("GIT_TEMPLATE_DIR", self.was))

    def test_a_plain_clone_fails_on_the_hook_and_machs_clone_has_no_hooks_folder(self):
        plain = git(self.project, "clone", "-q", str(self.project), str(self.tmp / "plain"))
        self.assertNotEqual(plain.returncode, 0, "the simulation refuses what the sandbox refuses")
        self.assertIn("commit-msg.sample", plain.stderr)
        repo = self.project / ".factory" / "worktrees" / "LOCAL-001" / "repo"
        workspace.create_clone(self.project, repo, "mach/LOCAL-001")
        self.assertTrue(workspace.is_clone(repo))
        self.assertFalse((repo / ".git" / "hooks").exists())
        put(repo, {"a.txt": "a\n"})
        git(repo, "add", "-A")
        self.assertEqual(git(repo, "commit", "-q", "-m", "a").returncode, 0)
        workspace.sync_out(self.project, repo, "mach/LOCAL-001")
        self.assertEqual(git(self.project, "rev-parse", "mach/LOCAL-001").stdout, git(repo, "rev-parse", "HEAD").stdout)


# Claude Code's real sandbox, as a probe run inside it found: the one write it refuses is a file named config inside a folder
# named .git, the project's or a new clone's. A clone can never be made there; a worktree can, once the setting is on.

class ConfigRefusedTest(test_cell.Base):
    """Simulated with a `git` that refuses `clone` in Git's own words, and a config.lock standing in the project's .git."""

    def setUp(self):
        import subprocess
        from unittest import mock
        super().setUp()
        (self.project / ".factory" / "worktrees").mkdir(parents=True, exist_ok=True)
        real = subprocess.run(["which", "git"], capture_output=True, text=True).stdout.strip()
        fake = Path(self.tmp.name) / "sandbox-bin"
        fake.mkdir()
        (fake / "git").write_text("#!/bin/sh\nfor a in \"$@\"; do if [ \"$a\" = clone ]; then "
                                  "echo \"error: could not lock config file x/.git/config: Operation not permitted\" >&2; exit 128; fi; done\n"
                                  f"exec {real} \"$@\"\n")
        os.chmod(fake / "git", 0o755)
        patched = mock.patch.dict(os.environ, {"PATH": f"{fake}{os.pathsep}{os.environ['PATH']}"})
        patched.start()
        self.addCleanup(patched.stop)
        self.repo = self.project / ".factory" / "worktrees" / "LOCAL-001" / "repo"

    def lock(self, on_first=True):
        git(self.project, "config", "extensions.worktreeConfig", "true" if on_first else "false")
        lock = self.project / ".git" / "config.lock"
        lock.write_text("")
        self.addCleanup(lambda: lock.unlink() if lock.exists() else None)

    def set_isolation(self, value):
        path = self.project / ".factory" / "config.json"
        config = json.loads(path.read_text()) if path.is_file() else {}
        config["workspace"] = {"isolation": value}
        path.write_text(json.dumps(config))

    def test_auto_makes_a_worktree_and_a_remembered_clone_gives_way_to_it(self):
        self.lock()
        self.assertEqual(workspace.create_checkout(self.project, self.repo, "mach/LOCAL-001")["checkout"], "worktree")
        workspace.remove_checkout(self.project, self.repo)
        workspace.remember(self.project, "it was refused before")
        made = workspace.create_checkout(self.project, self.repo, "mach/LOCAL-001")
        self.assertEqual(made["checkout"], "worktree")
        self.assertIsNone(workspace.remembered(self.project), "what the machine remembered no longer holds and is cleared")

    def test_set_to_clone_it_says_to_use_a_worktree(self):
        self.lock()
        self.set_isolation("clone")
        with self.assertRaises(workspace.WorkspaceError) as caught:
            workspace.create_checkout(self.project, self.repo, "mach/LOCAL-001")
        self.assertIn('Set workspace.isolation to "auto" or "worktree"', str(caught.exception))
        self.assertFalse(self.repo.exists())
        [found] = test_cell_workspace.doctor.check_workspace(self.project)
        self.assertEqual(found["status"], "fail")
        self.assertIn("A Git worktree works here.", found["detail"])
        self.assertIn('Set workspace.isolation to "auto" or "worktree"', found["fix"])
        self.set_isolation("auto")
        [found] = test_cell_workspace.doctor.check_workspace(self.project)
        self.assertEqual(found["status"], "ok", found)
        self.assertIn("as a Git worktree", found["detail"])

    def test_without_the_setting_neither_works_and_the_one_command_is_named(self):
        self.lock(on_first=False)
        git_config = (self.project / ".git" / "config").read_text()
        with self.assertRaises(workspace.WorkspaceError) as caught:
            workspace.create_checkout(self.project, self.repo, "mach/LOCAL-001")
        self.assertIn("git config extensions.worktreeConfig true", str(caught.exception))
        self.assertIn("outside Claude Code", str(caught.exception))
        [found] = test_cell_workspace.doctor.check_workspace(self.project)
        self.assertEqual(found["status"], "fail")
        self.assertIn("git config extensions.worktreeConfig true", found["fix"])
        self.assertEqual((self.project / ".git" / "config").read_text(), git_config)
