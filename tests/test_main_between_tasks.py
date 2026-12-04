"""Tests for 0.38.0: the build station brings main into a ticket between tasks, and uses the freshest main.

`build.py next` brings the ticket's branch up to date with main before it gives the next task, with the same merge and record
as at the start (`main_merges`, `when: "between tasks"`), unless a task's changes are uncommitted, the suite is red (never
inside a red-to-green pair), the lanes are open or main has not moved; the whole suite is then due at the next green or done.
`build.py update` does the same on request and refuses, with what to do, where `next` would quietly not. A conflict is recorded
for the routing sheet's `resolve-main`. "Main" is the project's own folder's HEAD, or its upstream's commit, fetched from the
remote, when local main is behind it. Real git repositories in temporary folders, with a local bare repository as the remote."""

import json
import sys
import unittest
from datetime import datetime, timedelta, timezone
from pathlib import Path

from test_build import IMPL, IMPL2, ROOT, SCENARIO_TEST, TEST_CMD, build, git
from test_build_on_main import MainBase, TICKET

sys.path.insert(0, str(ROOT / "skills" / "run" / "scripts"))
import decide  # noqa: E402
import run  # noqa: E402

HELPER = "def helper():\n    return 'from ticket 13'\n"
SCENARIO_WITH_HELPER = SCENARIO_TEST.replace("from app.invite import invite, release\n",
                                             "from app.invite import invite, release\nfrom app.helper import helper\n")
WHOLE_AFTER_MAIN = "main was brought into the branch since the last whole run"


def ago(minutes):
    return (datetime.now(timezone.utc) - timedelta(minutes=minutes)).isoformat(timespec="seconds")


class BetweenBase(MainBase):
    def with_remote(self):
        """The project's main tracks origin/main on a bare repository; another clone stands for GitHub, where other tickets merge."""
        root = Path(self.tmp.name)
        self.remote = root / "remote.git"
        git(root, "init", "-q", "--bare", "-b", "main", str(self.remote))
        git(self.project, "remote", "add", "origin", str(self.remote))
        self.assertEqual(git(self.project, "push", "-q", "-u", "origin", "main").returncode, 0)
        self.other = root / "other"
        git(root, "clone", "-q", str(self.remote), str(self.other))

    def land_on_remote(self, files, message="ticket 13 merged on GitHub"):
        """A commit lands on origin's main (a pull request merged there); the project's own folder is not told."""
        git(self.other, "pull", "-q", "origin", "main")
        self.put(self.other, files)
        git(self.other, "add", "-A")
        git(self.other, "commit", "-q", "-m", message)
        self.assertEqual(git(self.other, "push", "-q", "origin", "HEAD:main").returncode, 0)
        return git(self.other, "rev-parse", "HEAD").stdout.strip()

    def local_main(self):
        return git(self.project, "rev-parse", "main").stdout.strip()

    def backdate_fetch(self, minutes):
        state = self.state()
        state["main_fetch"]["at"] = ago(minutes)
        (self.cellroot / "build.json").write_text(json.dumps(state))

    def started_at_t02(self):
        """A build started from today's main, with T01 (red) and T02 (green) done: the suite is green and the next task is T03."""
        self.ready()
        self.ok("start", TICKET)
        self.build_through("T02")

    def merges(self):
        return [line for line in self.log() if line.startswith("Merge ")]

    def config_with(self, **sections):
        self.put(self.project, {".factory/config.json": json.dumps(sections)})

    def cell_object(self):
        return build.Cell(self.project, TICKET)


class ReportedCaseTest(BetweenBase):
    def test_a_ticket_merged_on_github_after_this_build_started_is_brought_in_at_the_next_task(self):
        # Ticket 14 starts from local main; ticket 13 then merges on GitHub, and nobody pulls: local main is behind origin/main.
        self.ready()
        self.with_remote()
        self.ok("start", TICKET)
        self.build_through("T02")
        before_local = self.local_main()
        landed = self.land_on_remote({"app/helper.py": HELPER})
        self.assertFalse((self.work / "app/helper.py").exists())
        self.backdate_fetch(11)  # the next step between tasks fetches again at most once every 10 minutes
        given = self.ok("next", TICKET)
        self.assertEqual(given["task"], "T03")
        self.assertIn("1 commit from origin/main", given["main"]["brought_in"])
        self.assertIn("the whole suite runs at the next green or done step", given["main"]["brought_in"])
        self.assertEqual(given["main"]["note"], "Your local main is 1 commit behind origin/main; the ticket was brought up to date with origin/main.")
        self.assertEqual((self.work / "app/helper.py").read_text(), HELPER, "ticket 13's code is in the ticket's checkout")
        # The person's own main and checkout are not changed: only the remote-tracking ref moved.
        self.assertEqual(self.local_main(), before_local)
        self.assertFalse((self.project / "app/helper.py").exists())
        self.assertEqual(git(self.project, "rev-parse", "origin/main").stdout.strip(), landed)
        merge = self.state()["main_merges"][-1]
        self.assertEqual((merge["when"], merge["by"], merge["main_commit"], merge["source"], merge["local_main"], merge["local_behind"], merge["behind"]),
                         ("between tasks", "build station", landed, "origin/main", before_local, 1, 1))
        self.assertEqual(self.log()[0], f"Merge origin/main into feature/{TICKET} between tasks [{TICKET}]")
        self.assertEqual(self.state()["whole_suite"]["after_main"], merge["merge_commit"])
        # The task uses ticket 13's code, and the build goes to the end; what main brought is not this ticket's.
        self.put(self.work, {"tests/test_scenarios.py": SCENARIO_WITH_HELPER})
        self.ok("red", TICKET, "T03")
        self.put(self.work, {"app/invite.py": IMPL2})
        self.ok("green", TICKET, "T04")
        self.assertNotIn("after_main", self.state()["whole_suite"], "the whole run after the merge was made")
        self.put(self.work, {"README.md": "# Sample\n\nAdmins can invite teammates.\n"})
        self.ok("done", TICKET, "T05")
        self.assertEqual(self.ok("finish", TICKET)["status"], "BUILT")
        report = self.report()
        self.assertNotIn("app/helper.py", report["files_changed"])
        self.assertEqual(sorted(report["files_changed"]), ["README.md", "app/invite.py", "tests/test_invite.py", "tests/test_scenarios.py"])
        self.assertEqual([m["when"] for m in report["main_merges"]["merges"]], ["between tasks"])
        self.assertEqual(self.next_step()["action"], "verify")


class NothingMovedTest(BetweenBase):
    def test_nothing_happens_when_main_has_not_moved(self):
        self.started_at_t02()
        given = self.ok("next", TICKET)
        self.assertEqual(given["task"], "T03")
        self.assertNotIn("main", given)
        self.assertEqual((self.merges(), self.state()["main_merges"]), ([], []))
        # Once seen, checking again costs the two rev-parse calls the step makes to read main's tips, and nothing more.
        cell = self.cell_object()
        calls = []
        real = build.git
        build.git = lambda cwd, *args: calls.append(args) or real(cwd, *args)
        try:
            self.assertIsNone(build.update_between_tasks(cell))
        finally:
            build.git = real
        self.assertLessEqual(len(calls), 2, calls)
        self.assertTrue(all(args[0] == "rev-parse" for args in calls), calls)

    def test_nothing_happens_with_a_remote_that_has_not_moved(self):
        self.ready()
        self.with_remote()
        self.ok("start", TICKET)
        self.build_through("T02")
        self.backdate_fetch(11)
        given = self.ok("next", TICKET)
        self.assertNotIn("main", given)
        self.assertEqual(self.merges(), [])
        self.assertTrue(self.state()["main_fetch"]["ok"])


class WhenNotTest(BetweenBase):
    def test_no_merge_inside_a_red_to_green_pair(self):
        self.ready()
        self.ok("start", TICKET)
        self.build_through("T01")
        main_head = self.main_commit({"app/later.py": "VALUE = 1\n"})
        given = self.ok("next", TICKET)
        self.assertEqual((given["task"], given["suite"]), ("T02", "red"))
        self.assertNotIn("main", given)
        self.assertEqual(self.merges(), [])
        refusal = self.refused("update", TICKET)
        self.assertIn("would split the red-to-green pair", refusal)
        self.assertIn("Do T02 [impl] first, then run build.py update", refusal)
        self.put(self.work, {"app/invite.py": IMPL})
        self.ok("green", TICKET, "T02")
        given = self.ok("next", TICKET)
        self.assertEqual(given["task"], "T03")
        self.assertIn("1 commit from main", given["main"]["brought_in"])
        self.assertEqual(self.state()["main_merges"][-1]["main_commit"], main_head)
        self.assertTrue((self.work / "app/later.py").is_file())

    def test_no_merge_with_uncommitted_changes(self):
        self.started_at_t02()
        self.put(self.work, {"tests/test_scenarios.py": SCENARIO_TEST})
        self.main_commit({"app/later.py": "VALUE = 1\n"})
        given = self.ok("next", TICKET)
        self.assertNotIn("main", given)
        self.assertEqual(self.merges(), [])
        refusal = self.refused("update", TICKET)
        self.assertIn("A task's changes are not committed yet (tests/test_scenarios.py)", refusal)
        self.assertIn(f"build.py red {TICKET} T03", refusal)
        self.assertEqual(self.merges(), [])
        self.ok("red", TICKET, "T03")
        self.assertEqual(self.merges(), [], "the red step leaves the suite red, so the pair is not split")
        self.put(self.work, {"app/invite.py": IMPL2})
        self.ok("green", TICKET, "T04")
        self.assertIn("main", self.ok("next", TICKET))

    def test_no_merge_while_the_lanes_are_open(self):
        self.started_at_t02()
        self.main_commit({"app/later.py": "VALUE = 1\n"})
        state = self.state()
        state["lanes"] = {"state": "open", "lanes": []}
        (self.cellroot / "build.json").write_text(json.dumps(state))
        self.assertIsNone(build.update_between_tasks(self.cell_object()))
        refusal = self.refused("update", TICKET)
        self.assertIn("The ticket's lanes are open", refusal)
        self.assertIn(f"build.py next {TICKET} brings main in", refusal)
        self.assertEqual(self.merges(), [])

    def test_the_setting_switches_it_off(self):
        self.started_at_t02()
        self.config(update_from_main=False)
        self.main_commit({"app/later.py": "VALUE = 1\n"})
        self.assertNotIn("main", self.ok("next", TICKET))
        self.assertEqual(self.merges(), [])
        self.assertIn("build.update_from_main is false", self.refused("update", TICKET))


class WholeSuiteTest(BetweenBase):
    def test_the_whole_suite_is_due_at_the_next_judged_step(self):
        self.ready()
        self.ok("start", TICKET)
        self.build_through("T04")
        cell = self.cell_object()
        task = cell.next_task()
        self.assertNotEqual(build.whole_suite_due(cell, task), WHOLE_AFTER_MAIN)
        self.main_commit({"app/later.py": "VALUE = 1\n"})
        self.assertIn("main", self.ok("next", TICKET))
        cell = self.cell_object()
        self.assertEqual(build.whole_suite_due(cell, cell.next_task()), WHOLE_AFTER_MAIN)
        self.put(self.work, {"README.md": "# Sample\n\nAdmins can invite teammates.\n"})
        self.ok("done", TICKET, "T05")
        self.assertEqual(self.state()["tasks"][-1]["test_run"]["scope"], "whole suite")
        self.assertNotIn("after_main", self.state()["whole_suite"])


class ConflictTest(BetweenBase):
    def test_a_conflict_between_tasks_is_the_builders_to_resolve(self):
        self.started_at_t02()
        before = self.head()
        main_head = self.main_commit({"app/invite.py": "def invite(email):\n    return 'queued'\n"})
        refusal = self.refused("next", TICKET)
        self.assertIn("bringing the branch up to date conflicts in app/invite.py", refusal)
        self.assertIn(f"then the build carries on from build.py next {TICKET}", refusal)
        self.assertEqual((self.head(), git(self.work, "status", "--porcelain").stdout), (before, ""))
        conflict = self.cell()["main_conflict"]
        self.assertEqual((conflict["during"], conflict["main_commit"], conflict["branch_commit"], conflict["files"]),
                         ("between tasks", main_head, before, ["app/invite.py"]))
        self.assertEqual(self.cell()["stage"], "building")
        # Asked again, next refuses the same way and changes nothing; the routing sheet names the builder's own step.
        self.assertIn(f"build.py resolve-main {TICKET}", self.refused("next", TICKET))
        step = self.next_step()
        self.assertEqual((step["action"], step["stop"], step["files"]), ("resolve-main", False, ["app/invite.py"]))
        started = self.ok("resolve-main", TICKET)
        self.assertEqual((started["status"], started["during"]), ("RESOLVING", "between tasks"))
        self.put(self.work, {"app/invite.py": IMPL})
        done = self.ok("resolve-main", TICKET, "--done")
        self.assertEqual(done["status"], "RESOLVED")
        self.assertIn("build.py next gives the next task", done["next"])
        self.assertEqual(self.log()[0], f"Merge main into feature/{TICKET} between tasks [{TICKET}]")
        self.assertNotIn("main_conflict", self.cell())
        merge = self.state()["main_merges"][-1]
        self.assertEqual((merge["when"], merge["by"], merge["main_commit"]), ("between tasks", "builder", main_head))
        self.assertEqual(self.next_step()["action"], "build")
        given = self.ok("next", TICKET)
        self.assertEqual(given["task"], "T03")
        self.assertNotIn("main", given, "the resolution is the merge: nothing more to bring in")

    def test_a_builder_who_cannot_resolve_it_stops_for_a_person_and_the_build_carries_on_after(self):
        self.started_at_t02()
        self.main_commit({"app/invite.py": "def invite(email):\n    return 'queued'\n"})
        self.refused("next", TICKET)
        self.ok("resolve-main", TICKET, "--cannot", "FR-01 needs 'sent' and main now returns 'queued'.")
        step = self.next_step()
        self.assertEqual((step["action"], step["needs"]), ("stop", "main-conflict"))
        walked = decide.main([TICKET], self.project, config={}, next_step=lambda ticket: self.next_step())
        [entry] = walked["tickets"]
        [first] = [item for item in entry["options"] if item["key"] == "resolve-main"]
        self.assertIn("The build then carries on from the merge.", first["does"])

    def test_a_conflict_is_tried_again_when_main_moves_on(self):
        self.started_at_t02()
        self.main_commit({"app/invite.py": "def invite(email):\n    return 'queued'\n"})
        self.refused("next", TICKET)
        self.put(self.project, {"app/invite.py": IMPL})  # main puts the ticket's own version back
        self.main_commit({})
        self.assertEqual(self.next_step()["action"], "build")
        given = self.ok("next", TICKET)
        self.assertEqual(given["task"], "T03")
        self.assertIn("main", given)
        self.assertNotIn("main_conflict", self.cell())



class SpecGuardTest(BetweenBase):
    commit_first = False

    def test_a_merge_that_would_change_the_spec_is_refused(self):
        # A project groomed before it had history: the spec is committed on main, so main can change it without a conflict.
        self.groom()
        self.put(self.project, {".factory/config.json": json.dumps({"build": {"require_audit": False}})})
        self.commit_main()
        self.ok("start", TICKET, "--test-cmd", TEST_CMD)
        self.build_through("T02")
        spec = self.cell()["spec_path"]
        before = self.head()
        self.main_commit({spec: (self.project / spec).read_text() + "\nA later line.\n"})
        refusal = self.refused("next", TICKET)
        self.assertIn("would change its slice spec, so nothing was changed", refusal)
        self.assertEqual((self.head(), git(self.work, "status", "--porcelain").stdout), (before, ""))


class UpdateTest(BetweenBase):
    def test_update_merges_or_says_it_is_up_to_date(self):
        self.started_at_t02()
        answered = self.ok("update", TICKET)
        self.assertEqual(answered["status"], "UP_TO_DATE")
        self.assertIn("already holds main", answered["next"])
        main_head = self.main_commit({"app/later.py": "VALUE = 1\n"})
        answered = self.ok("update", TICKET)
        self.assertEqual(answered["status"], "MERGED")
        self.assertIn("1 commit from main", answered["brought_in"])
        self.assertEqual((answered["record"]["when"], answered["record"]["main_commit"], answered["record"]["asked"]),
                         ("between tasks", main_head, True))
        self.assertEqual(self.state()["main_merges"][-1]["merge_commit"], self.head())
        self.assertEqual(self.state()["whole_suite"]["after_main"], self.head())
        self.assertNotIn("main", self.ok("next", TICKET), "next finds nothing more to bring in")

    def test_update_is_refused_outside_a_build(self):
        self.ready()
        self.assertIn("Building has not started", self.refused("update", TICKET))
        self.ok("start", TICKET)
        self.build_through("T05")
        self.ok("finish", TICKET)
        refusal = self.refused("update", TICKET)
        self.assertIn("is not being built now (its stage is 'built')", refusal)
        self.assertIn("build.py revise", refusal)


class FreshestMainTest(BetweenBase):
    def test_the_remote_ahead_is_used_at_update(self):
        self.started_at_t02()
        self.with_remote()
        landed = self.land_on_remote({"app/helper.py": HELPER})
        answered = self.ok("update", TICKET)
        self.assertEqual(answered["status"], "MERGED")
        self.assertEqual(answered["note"], "Your local main is 1 commit behind origin/main; the ticket was brought up to date with origin/main.")
        self.assertEqual(answered["record"]["main_commit"], landed)
        self.assertTrue((self.work / "app/helper.py").is_file())
        self.assertFalse((self.project / "app/helper.py").exists())

    def test_local_main_ahead_is_used_as_before(self):
        self.started_at_t02()
        self.with_remote()
        local = self.main_commit({"app/later.py": "VALUE = 1\n"})  # committed here, not pushed
        answered = self.ok("update", TICKET)
        self.assertEqual(answered["record"]["main_commit"], local)
        self.assertNotIn("source", answered["record"])
        self.assertNotIn("note", answered)
        self.assertNotIn("main_note", answered)
        self.assertEqual(self.log()[0], f"Merge main into feature/{TICKET} between tasks [{TICKET}]")

    def test_diverged_mains_use_local_main_and_say_so(self):
        self.started_at_t02()
        self.with_remote()
        self.land_on_remote({"app/helper.py": HELPER})
        local = self.main_commit({"app/later.py": "VALUE = 1\n"})
        answered = self.ok("update", TICKET)
        self.assertEqual(answered["record"]["main_commit"], local)
        self.assertEqual(answered["note"], "Your local main and origin/main have diverged, so the build uses your local main.")
        self.assertFalse((self.work / "app/helper.py").exists())

    def test_an_unreachable_remote_is_said_once_and_not_tried_again_for_30_minutes(self):
        self.ready()
        self.with_remote()
        self.ok("start", TICKET)
        self.build_through("T02")
        self.remote.rename(self.remote.with_name("gone.git"))  # no network, a sandbox: the fetch fails
        local = self.main_commit({"app/later.py": "VALUE = 1\n"})
        self.backdate_fetch(11)
        given = self.ok("next", TICKET)
        self.assertIn("MACH could not reach origin to see whether origin/main has moved", given["main"]["note"])
        self.assertIn("so the build uses your local main; it tries again in 30 minutes", given["main"]["note"])
        self.assertEqual(self.state()["main_merges"][-1]["main_commit"], local)
        self.assertIs(self.state()["main_fetch"]["ok"], False)
        # Not tried again for 30 minutes, and not said again.
        tried = []
        real = build.fetch_upstream
        build.fetch_upstream = lambda *args: tried.append(args) or real(*args)
        try:
            self.backdate_fetch(29)
            self.main_commit({"app/later2.py": "VALUE = 2\n"})
            given = self.ok("next", TICKET)
            self.assertEqual(tried, [])
            self.assertNotIn("note", given["main"])
            self.backdate_fetch(31)
            self.main_commit({"app/later3.py": "VALUE = 3\n"})
            given = self.ok("next", TICKET)
            self.assertEqual(len(tried), 1)
            self.assertNotIn("note", given["main"], "still unreachable: said once only")
        finally:
            build.fetch_upstream = real

    def test_fetch_main_false_turns_the_fetch_off(self):
        self.started_at_t02()
        self.with_remote()
        self.land_on_remote({"app/helper.py": HELPER})
        before = git(self.project, "rev-parse", "origin/main").stdout.strip()
        self.config(fetch_main=False)
        answered = self.ok("update", TICKET)
        self.assertEqual(answered["status"], "UP_TO_DATE")
        self.assertEqual(git(self.project, "rev-parse", "origin/main").stdout.strip(), before, "nothing was fetched")
        self.assertFalse((self.work / "app/helper.py").exists())


class CloneTest(BetweenBase):
    def test_a_clone_takes_the_remotes_commit_too(self):
        self.config_with(workspace={"isolation": "clone"})
        self.ready()
        self.assertTrue((self.work / ".git").is_dir(), "the ticket's checkout is a clone")
        self.with_remote()
        self.ok("start", TICKET)
        self.build_through("T02")
        landed = self.land_on_remote({"app/helper.py": HELPER})
        self.backdate_fetch(11)
        given = self.ok("next", TICKET)
        self.assertIn("from origin/main", given["main"]["brought_in"])
        self.assertEqual(self.state()["main_merges"][-1]["main_commit"], landed)
        self.assertTrue((self.work / "app/helper.py").is_file())
        self.assertFalse((self.project / "app/helper.py").exists())

    def test_a_clone_takes_an_upstream_not_called_origin(self):
        self.config_with(workspace={"isolation": "clone"})
        self.ready()
        self.with_remote()
        git(self.project, "remote", "rename", "origin", "upstream")
        self.ok("start", TICKET)
        self.build_through("T02")
        landed = self.land_on_remote({"app/helper.py": HELPER})
        answered = self.ok("update", TICKET)
        self.assertEqual((answered["status"], answered["record"]["source"], answered["record"]["main_commit"]), ("MERGED", "upstream/main", landed))
        self.assertTrue((self.work / "app/helper.py").is_file())


if __name__ == "__main__":
    unittest.main()


class ReviewStartsFromTheNewerMainTest(unittest.TestCase):
    """0.38.0, the review station: when the build brought a newer main into the branch than the project's own folder holds, the
    panel's diff and the security scan start from that newer main, so another ticket's merged code is not shown as this one's."""

    def test_the_base_is_the_newest_main_the_build_brought_in(self):
        import subprocess
        import tempfile
        import types
        sys.path.insert(0, str(Path(__file__).resolve().parent.parent / "skills" / "review" / "scripts"))
        import review

        def run(*argv):
            return subprocess.run(["git", *argv], cwd=folder, capture_output=True, text=True, check=True).stdout.strip()

        with tempfile.TemporaryDirectory() as folder:
            run("init", "-q", "-b", "main")
            for key, value in (("user.name", "t"), ("user.email", "t@example.com"), ("commit.gpgsign", "false")):
                run("config", key, value)
            Path(folder, "a.txt").write_text("a\n")
            run("add", "-A"); run("commit", "-q", "-m", "start")
            local_main = run("rev-parse", "HEAD")
            run("checkout", "-q", "-b", "upstream")
            Path(folder, "filters.py").write_text("FILTERS = 1\n")
            run("add", "-A"); run("commit", "-q", "-m", "ticket 13, merged on the remote")
            newer = run("rev-parse", "HEAD")
            run("checkout", "-q", "-b", "feature/14", local_main)
            run("merge", "-q", "--no-ff", "-m", "Merge main", newer)
            Path(folder, "search.py").write_text("SEARCH = 1\n")
            run("add", "-A"); run("commit", "-q", "-m", "ticket 14's own work")
            head = run("rev-parse", "HEAD")
            cell = types.SimpleNamespace(work=Path(folder), build={"main_merges": {"merges": [{"main_commit": newer}]}})
            self.assertEqual(review.own_base(cell, local_main, head), newer)
            self.assertEqual(run("diff", "--name-only", f"{review.own_base(cell, local_main, head)}..{head}"), "search.py")
            # With nothing recorded, or a commit that is not on the branch, the base is where the branch meets local main, as before.
            self.assertEqual(review.own_base(types.SimpleNamespace(work=Path(folder), build={}), local_main, head), local_main)
            stray = types.SimpleNamespace(work=Path(folder), build={"main_merges": {"merges": [{"main_commit": "0" * 40}]}})
            self.assertEqual(review.own_base(stray, local_main, head), local_main)
