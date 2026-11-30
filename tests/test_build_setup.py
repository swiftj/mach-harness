"""Tests for the build station's setup command, its naming of a checkout that is not set up, the merge's setup after a change of
dependencies, and the requirement IDs of revision tasks (add-task, edit-task).

Every scenario runs real Git in a temporary project, as test_build does. The setup command is a small Python script outside the
project that writes the folder it ran in to a log, so a test can tell where, and how often, it ran.
"""

import io
import json
import shlex
import sys
import types
import unittest
from contextlib import redirect_stderr, redirect_stdout
from pathlib import Path
from unittest import mock

ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT / "skills" / "build" / "scripts"))
sys.path.insert(0, str(ROOT / "skills" / "intent" / "scripts"))
sys.path.insert(0, str(ROOT / "skills" / "merge" / "scripts"))
sys.path.insert(0, str(ROOT / "tests"))
import build  # noqa: E402
import merge  # noqa: E402
import test_build  # noqa: E402
import test_build_lanes  # noqa: E402
from test_build import IMPL, RED_TEST, TEST_CMD, git  # noqa: E402

TICKET = "LOCAL-001"
SETUP_SCRIPT = ("import os, sys\n"
                "with open(sys.argv[1], 'a') as log:\n"
                "    log.write(os.getcwd() + '\\n')\n"
                "if len(sys.argv) > 2:\n"
                "    print('setup could not reach the package index')\n"
                "    sys.exit(int(sys.argv[2]))\n")


class SetupMixin:
    def setup_tools(self):
        folder = Path(self.tmp.name).resolve() / "tools"
        folder.mkdir(exist_ok=True)
        (folder / "setup_step.py").write_text(SETUP_SCRIPT)
        self.setup_log = folder / "setup.log"
        self.setup_log.write_text("")
        self.setup_script = folder / "setup_step.py"

    def setup_cmd(self, exit_code=None):
        command = f"{shlex.quote(sys.executable)} {shlex.quote(str(self.setup_script))} {shlex.quote(str(self.setup_log))}"
        return command + (f" {exit_code}" if exit_code is not None else "")

    def ran_in(self):
        return [line for line in self.setup_log.read_text().splitlines() if line]

    def audit_due(self):
        return (self.project / ".factory" / "audit-due.json").exists()

    def codes(self):
        path = self.cellroot / "lifecycle.jsonl"
        records = [json.loads(line) for line in path.read_text().splitlines()] if path.is_file() else []
        return [r["data"]["reason_code"] for r in records if r["type"] == "gate.evaluated" and r["data"]["outcome"] == "refuse"]


class SetupAtStartTest(SetupMixin, test_build.Base):
    def setUp(self):
        super().setUp()
        self.setup_tools()

    def test_start_runs_the_setup_command_in_the_ticket_checkout_before_the_baseline(self):
        self.ready()
        started = self.ok("start", TICKET, "--setup-cmd", self.setup_cmd())
        self.assertEqual(self.ran_in(), [str(self.work)])
        self.assertEqual((started["setup"]["command"], started["setup"]["ran"]), (self.setup_cmd(), True))
        state = self.state()
        self.assertEqual(state["setup_cmd"], self.setup_cmd())
        self.assertEqual(state["setup_runs"][str(self.work)]["command"], self.setup_cmd())
        self.assertEqual(state["suite"], "green")

    def test_the_command_comes_from_the_config_and_runs_once_while_the_dependency_files_are_unchanged(self):
        self.put(self.project, {".factory/config.json": json.dumps({"build": {"commands": {"setup": self.setup_cmd()}}})})
        self.ready()
        self.ok("start", TICKET)
        self.put(self.work, {"tests/test_invite.py": RED_TEST})
        self.ok("red", TICKET, "T01")
        self.put(self.work, {"app/invite.py": IMPL})
        self.ok("green", TICKET, "T02")
        self.assertEqual(self.ran_in(), [str(self.work)], "nothing it depends on changed, so it ran once")
        cell = build.Cell(self.project, TICKET)
        self.assertIsNone(build.ensure_setup(cell))
        self.put(self.work, {"requirements.txt": "requests==2.0\n"})
        again = build.ensure_setup(build.Cell(self.project, TICKET))
        self.assertEqual(again["files"], ["requirements.txt"])
        self.assertEqual(self.ran_in(), [str(self.work)] * 2, "a new dependency file sets the checkout up again")
        self.assertIsNone(build.ensure_setup(build.Cell(self.project, TICKET)), "and the build state remembers it")

    def test_a_build_without_a_setup_command_records_nothing_new(self):
        self.ready()
        started = self.ok("start", TICKET)
        self.assertNotIn("setup", started)
        self.assertFalse({"setup_cmd", "setup_runs"} & set(self.state()))

    def test_a_failing_setup_is_said_as_the_setup_and_not_as_the_tests(self):
        self.ready()
        refusal = self.refused("start", TICKET, "--setup-cmd", self.setup_cmd(3))
        self.assertIn(f"The setup command ({self.setup_cmd(3)}) did not finish in the ticket's checkout", refusal)
        self.assertIn("it ended with exit code 3", refusal)
        self.assertIn("this says nothing about the tests or the plan", refusal)
        self.assertIn("setup could not reach the package index", refusal)
        self.assertIn(f"build.py start {TICKET} --setup-cmd", refusal)
        self.assertNotIn("—", refusal)
        self.assertEqual(self.codes(), ["setup-failed"])
        self.assertFalse(self.audit_due())
        self.assertEqual(json.loads((self.cellroot / "cell.json").read_text())["stage"], "planned")
        self.ok("start", TICKET, "--setup-cmd", self.setup_cmd())  # run again with a command that works: the build starts

    def test_a_setup_that_runs_too_long_is_stopped_and_named(self):
        self.put(self.project, {".factory/config.json": json.dumps({"build": {"timeouts": {"setup": 1}}})})
        self.ready()
        slow = f"{shlex.quote(sys.executable)} -c 'import time; time.sleep(5)'"
        refusal = self.refused("start", TICKET, "--setup-cmd", slow)
        self.assertIn("still running after 1 seconds", refusal)
        self.assertEqual(self.codes(), ["setup-failed"])


class NotSetUpTest(SetupMixin, test_build.Base):
    def setUp(self):
        super().setUp()
        self.setup_tools()

    def check_not_set_up(self, refusal, evidence):
        self.assertIn("so the checkout is not set up", refusal)
        self.assertIn("That is not a failing test or a wrong plan", refusal)
        self.assertIn("the readiness audit was not marked due", refusal)
        self.assertIn(evidence, refusal)
        self.assertIn("--setup-cmd", refusal)
        self.assertNotIn("—", refusal)
        self.assertEqual(self.codes(), ["checkout-not-set-up"])
        self.assertFalse(self.audit_due())
        self.assertEqual(json.loads((self.cellroot / "cell.json").read_text())["stage"], "planned")

    def test_a_runner_the_shell_cannot_find(self):
        self.ready()
        refusal = self.refused("start", TICKET, "--test-cmd", "sh -c 'no-such-runner-xyz run'")
        self.check_not_set_up(refusal, "no-such-runner-xyz")
        self.assertIn("No setup command is recorded", refusal)

    def test_a_test_command_that_is_not_installed(self):
        self.ready()
        self.check_not_set_up(self.refused("start", TICKET, "--test-cmd", "no-such-tool-xyz test"), "'no-such-tool-xyz' is not installed")

    def test_a_dependency_the_tests_import_is_missing(self):
        self.put(self.project, {"tests/test_needs.py": "import unittest\nimport no_such_dependency_xyz\n\nclass N(unittest.TestCase):\n"
                                                       "    def test_n(self):\n        pass\n"})
        self.commit_main()
        self.ready()
        refusal = self.refused("start", TICKET, "--setup-cmd", self.setup_cmd())
        self.check_not_set_up(refusal, "No module named 'no_such_dependency_xyz'")
        self.assertIn("ran first and finished, so it does not install everything the tests need", refusal)

    def test_a_failing_test_is_still_a_failing_suite(self):
        self.put(self.project, {"tests/test_broken.py": "import unittest\n\nclass N(unittest.TestCase):\n    def test_n(self):\n"
                                                        "        open('missing-file.txt')\n"})
        self.commit_main()
        self.ready()
        refusal = self.refused("start", TICKET)
        self.assertIn("The tests already fail on the ticket's branch before any change", refusal)
        self.assertEqual(self.codes(), ["baseline-red"])
        self.assertTrue(self.audit_due(), "a failing suite still marks the audit due")

    def test_what_counts_as_a_missing_tool_or_dependency(self):
        faults = ["/bin/sh: vitest: command not found", "sh: 1: vitest: not found", "env: node: No such file or directory",
                  "make: vitest: No such file or directory", "make: *** [test] Error 127", "Error: Cannot find module 'vitest'",
                  "code: 'ERR_MODULE_NOT_FOUND'", "ModuleNotFoundError: No module named 'requests'",
                  "E   ModuleNotFoundError: No module named 'requests'", "zsh:1: command not found: pytest"]
        for line in faults:
            self.assertTrue(build.environment_fault({"passed": False, "exit_code": 1, "output": "x\n" + line + "\ny"}), line)
        ordinary = ["FileNotFoundError: [Errno 2] No such file or directory: 'missing-file.txt'", "AssertionError: 1 != 2",
                    "FAILED tests/test_a.py::test_b - KeyError: 'module'", "Expected module to be found"]
        for line in ordinary:
            self.assertIsNone(build.environment_fault({"passed": False, "exit_code": 1, "output": line}), line)
        self.assertTrue(build.environment_fault({"passed": False, "exit_code": 127, "output": ""}))
        self.assertIsNone(build.environment_fault({"passed": True, "exit_code": 0, "output": "command not found"}))


class SetCommandsSetupTest(SetupMixin, test_build.Base):
    def setUp(self):
        super().setUp()
        self.setup_tools()
        self.ready()
        self.ok("start", TICKET)

    def test_set_commands_records_and_runs_the_setup_command(self):
        done = self.ok("set-commands", TICKET, "--setup-cmd", self.setup_cmd(), "--reason", "the project installs with a script")
        self.assertEqual((done["status"], done["setup"]["ran"], done["setup"]["passed"]), ("COMMANDS_SET", True, True))
        self.assertEqual(self.ran_in(), [str(self.work)])
        deviation = [d for d in self.state()["deviations"] if d["type"] == "setup-command-set"][0]
        self.assertEqual((deviation["old"], deviation["new"], deviation["command"]), (None, self.setup_cmd(), "setup"))
        again = self.ok("set-commands", TICKET, "--setup-cmd", self.setup_cmd(), "--reason", "run it again")
        self.assertEqual(again["status"], "UNCHANGED")
        self.assertEqual(len(self.ran_in()), 2, "the same command given again runs it again")
        self.assertEqual(len([d for d in self.state()["deviations"] if d["type"] == "setup-command-set"]), 1)

    def test_a_failing_setup_is_recorded_said_and_the_build_carries_on(self):
        code, out, _ = self.run_build("set-commands", TICKET, "--setup-cmd", self.setup_cmd(4), "--reason", "try it")
        self.assertEqual(code, 1)
        answer = json.loads(out)
        self.assertEqual((answer["status"], answer["setup"]["passed"]), ("SETUP_FAILED", False))
        self.assertIn("setup could not reach the package index", answer["setup"]["output"])
        self.assertIn(f"build.py set-commands {TICKET} --setup-cmd", answer["setup"]["next"])
        self.assertEqual(self.state()["setup_cmd"], self.setup_cmd(4))
        self.put(self.work, {"tests/test_invite.py": RED_TEST})
        refusal = self.refused("red", TICKET, "T01")
        self.assertIn("The setup command", refusal)
        self.assertIn("this says nothing about the tests or the plan", refusal)
        self.ok("set-commands", TICKET, "--setup-cmd", self.setup_cmd(), "--reason", "the command that works")
        self.ok("red", TICKET, "T01")

    def test_with_a_test_command_both_are_set(self):
        done = self.ok("set-commands", TICKET, "--setup-cmd", self.setup_cmd(), "--test-cmd", TEST_CMD + " -p 'test_*.py'", "--reason", "both")
        self.assertEqual([item["command"] for item in done["changed"]], ["test"])
        self.assertTrue(done["setup"]["passed"])
        self.assertEqual(self.state()["test_cmd"], TEST_CMD + " -p 'test_*.py'")
        self.assertIn("--setup-cmd", self.refused("set-commands", TICKET, "--reason", "nothing"))


class LaneSetupTest(SetupMixin, test_build_lanes.LaneBase):
    def setUp(self):
        super().setUp()
        self.setup_tools()

    def test_each_lane_and_the_join_are_set_up(self):
        self.ready_lanes(settings={"build": {"commands": {"setup": self.setup_cmd()}}})
        self.ok("start", TICKET)
        self.open_lanes()
        self.ok("next", TICKET, "--lane", "L1")
        self.assertIn(str(self.lane_work("L1")), self.ran_in())
        self.build_lane("L1", test_build_lanes.L1)
        self.build_lane("L2", test_build_lanes.L2)
        ran = self.ran_in()
        self.assertEqual([ran.count(str(self.lane_work(name))) for name in ("L1", "L2")], [1, 1], "once in each lane")
        self.assertIn(str(self.lane_work("L1")), self.lane_state("L1")["setup_runs"])
        self.assertEqual(self.ok("join", TICKET)["status"], "JOINED")
        self.assertIn(str(self.cellroot / "lanes" / "join" / "repo"), self.ran_in(), "the join's worktree is set up before its suite")


class RevisionTaskIdsTest(test_build.Base):
    def setUp(self):
        super().setUp()
        self.ready()
        self.ok("start", TICKET)
        self.build_through("T05")
        self.ok("finish", TICKET)
        findings = Path(self.tmp.name) / "findings.md"
        findings.write_text("1. invite() ignores the email.\n")
        self.ok("revise", TICKET, "--findings", str(findings))

    def test_add_task_refuses_an_id_the_spec_does_not_have(self):
        refusal = self.refused("add-task", TICKET, "--kind", "docs", "--text", "Explain (FR-99, FR-01)", "--file", "README.md")
        self.assertIn("names FR-99, which the ticket's spec does not have", refusal)
        self.assertIn("The spec's IDs are: AC-01, AC-02, AC-03, FR-01", refusal)
        self.assertIn(f"build.py add-task {TICKET}", refusal)
        self.assertNotIn("R1-T01", [t["id"] for t in self.state()["tasks"]])
        self.assertEqual(self.ok("add-task", TICKET, "--kind", "docs", "--text", "Explain (FR-01)", "--file", "README.md")["task"], "R1-T01")

    def test_edit_task_corrects_a_pending_revision_task(self):
        self.ok("add-task", TICKET, "--kind", "docs", "--text", "Explain (FR-01)", "--file", "README.md")
        self.assertIn("names FR-77", self.refused("edit-task", TICKET, "R1-T01", "--text", "Explain who may invite (FR-77)"))
        edited = self.ok("edit-task", TICKET, "R1-T01", "--text", "Explain who may invite (FR-02)", "--file", "README.md", "--file", "docs/invite.md")
        self.assertEqual((edited["status"], edited["ids"], edited["files"]), ("EDITED", ["FR-02"], ["README.md", "docs/invite.md"]))
        task = [t for t in self.state()["tasks"] if t["id"] == "R1-T01"][0]
        self.assertEqual((task["text"], task["ids"], task["kind"]), ("Explain who may invite (FR-02)", ["FR-02"], "docs"))
        plan = (self.cellroot / "plan.md").read_text()
        self.assertIn("- [ ] R1-T01 [docs] Explain who may invite (FR-02) — `README.md`, `docs/invite.md`", plan)
        self.assertNotIn("Explain (FR-01)", plan)
        self.assertIn("task-edited", [d["type"] for d in self.state()["deviations"]])
        kept = self.ok("edit-task", TICKET, "R1-T01", "--text", "Explain who may invite (FR-02, FR-03)")
        self.assertEqual(kept["files"], ["README.md", "docs/invite.md"], "with no --file the task keeps its files")
        self.put(self.work, {"README.md": "# Sample\n\nAdmins invite.\n"})
        self.ok("done", TICKET, "R1-T01")
        refusal = self.refused("edit-task", TICKET, "R1-T01", "--text", "Something else (FR-02)")
        self.assertIn("has been worked on already", refusal)
        self.assertIn(f"build.py add-task {TICKET}", refusal)

    def test_edit_task_is_only_for_revision_tasks(self):
        self.assertIn("not one added in a revision round", self.refused("edit-task", TICKET, "T05", "--text", "x (FR-01)"))
        self.assertIn("is not a task in this plan", self.refused("edit-task", TICKET, "R1-T09", "--text", "x (FR-01)"))


class MergeSetupTest(SetupMixin, test_build.Base):
    """The merge station's setup in the project's checkout, after a merge that changed dependency files."""

    def setUp(self):
        super().setUp()
        self.setup_tools()
        (self.cellroot).mkdir(parents=True, exist_ok=True)
        self.before = git(self.project, "rev-parse", "HEAD").stdout.strip()
        self.cell = types.SimpleNamespace(project=self.project, root=self.cellroot)

    def change(self, files):
        self.put(self.project, files)
        self.commit_main()

    def test_no_dependency_change_says_nothing(self):
        self.change({"README.md": "# Changed\n"})
        self.put(self.cellroot, {"build.json": json.dumps({"setup_cmd": self.setup_cmd()})})
        self.assertIsNone(merge.setup_after_merge(self.cell, self.before))
        self.assertEqual(self.ran_in(), [])

    def test_a_changed_lockfile_runs_the_recorded_setup_in_the_project(self):
        self.change({"web/package.json": "{}\n", "web/pnpm-lock.yaml": "lockfileVersion: 9\n", "README.md": "# Changed\n"})
        self.put(self.cellroot, {"build.json": json.dumps({"setup_cmd": self.setup_cmd()})})
        done = merge.setup_after_merge(self.cell, self.before)
        self.assertEqual((done["files"], done["passed"]), (["web/package.json", "web/pnpm-lock.yaml"], True))
        self.assertEqual(self.ran_in(), [str(self.project)])

    def test_a_failing_setup_is_one_sentence_and_never_raises(self):
        self.change({"requirements.txt": "requests\n"})
        self.put(self.project, {".factory/config.json": json.dumps({"build": {"commands": {"setup": self.setup_cmd(2)}}})})
        done = merge.setup_after_merge(self.cell, self.before)
        self.assertFalse(done["passed"])
        self.assertTrue(done["note"].startswith("Dependencies changed; the setup command did not finish: it ended with exit code 2."), done["note"])
        self.assertIn("setup could not reach the package index", done["output_tail"])
        self.assertNotIn("—", done["note"])
        missing = merge.setup_after_merge(types.SimpleNamespace(project=self.project, root=self.cellroot / "none"), self.before)
        self.assertTrue(missing["passed"] is False)
        with mock.patch.object(merge, "dependency_files_changed", side_effect=RuntimeError("disk gone")):
            self.assertIn("the setup command did not finish", merge.setup_after_merge(self.cell, self.before)["note"])

    def test_without_a_setup_command_the_change_is_said(self):
        self.change({"go.mod": "module x\n"})
        done = merge.setup_after_merge(self.cell, self.before)
        self.assertEqual((done["files"], done["ran"]), (["go.mod"], False))
        self.assertIn("no setup command is recorded", done["note"])


class MergeRunSetupTest(SetupMixin, __import__("test_merge").Base):
    def test_a_merge_that_changed_dependencies_sets_the_main_checkout_up(self):
        self.approved(mode="auto")
        self.setup_tools()
        build_state = json.loads((self.cellroot / "build.json").read_text())
        build_state["setup_cmd"] = self.setup_cmd(5)
        (self.cellroot / "build.json").write_text(json.dumps(build_state))
        with mock.patch.object(merge, "dependency_files_changed", return_value=["package.json"]):
            done = self.m_ok("run", TICKET)
        self.assertEqual(done["status"], "MERGED", "a setup that fails never fails the merge")
        self.assertEqual(self.ran_in(), [str(self.project)])
        self.assertTrue(done["dependencies"]["note"].startswith("Dependencies changed; the setup command did not finish"))
        self.assertEqual(self.cell_json()["stage"], "merged")


if __name__ == "__main__":
    unittest.main()
