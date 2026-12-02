"""Tests for MACH 0.36.0's fast builds in the build station: focused runs and checkpoints, the runners for Gradle, Maven,
JavaScript and TypeScript, Go and Rust, the time limit for one whole-suite run, `build.py try`, the struggling-task record,
and the start's estimate.

No real Gradle, Maven, npm, Go or Cargo runs here: a runner's command is checked as text, and where one must run, a stand-in
program on a temporary PATH plays it.
"""

import io
import json
import os
import subprocess
import sys
import tempfile
import unittest
from contextlib import redirect_stderr, redirect_stdout
from datetime import datetime, timedelta, timezone
from pathlib import Path
from unittest import mock

ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT / "tests"))
import test_build  # noqa: E402
import test_build_lanes  # noqa: E402
from test_build import IMPL, IMPL2, RED_TEST, SCENARIO_TEST, git  # noqa: E402

build = test_build.build

# The sample project's own test reads app/invite.py: a change there that says BROKEN fails a test outside the ticket's tests.
GUARD_TEST = ("import pathlib\nimport unittest\n\nclass B(unittest.TestCase):\n    def test_ok(self):\n"
              "        path = pathlib.Path(__file__).resolve().parent.parent / 'app' / 'invite.py'\n"
              "        self.assertNotIn('BROKEN', path.read_text() if path.exists() else '')\n")
SLEEP = f"{sys.executable} -c 'import time; time.sleep(5)'"


def ago(seconds):
    return (datetime.now(timezone.utc) - timedelta(seconds=seconds)).isoformat(timespec="seconds")


class FastBase(test_build.Base):
    def sample_project(self):
        super().sample_project()
        self.put(self.project, {"tests/test_base.py": GUARD_TEST})
        self.commit_main()

    def config(self, **sections):
        path = self.project / ".factory/config.json"
        config = json.loads(path.read_text()) if path.is_file() else {}
        for name, values in sections.items():
            config.setdefault(name, {}).update(values)
        self.put(self.project, {".factory/config.json": json.dumps(config)})

    def edit_state(self, change):
        state = self.state()
        change(state)
        (self.cellroot / "build.json").write_text(json.dumps(state))

    def slow_suite(self, seconds=100.0, since=0):
        """Make the last whole run look as if it took `seconds`, `since` seconds ago: a suite the checkpoints are for."""
        def change(state):
            state["whole_suite"].update({"last_seconds": seconds, "last_at": ago(since), "last_passed": True})
        self.edit_state(change)

    def scope(self, task_id):
        return next(t for t in self.state()["tasks"] if t["id"] == task_id)["test_run"]["scope"]

    def lifecycle(self):
        return [json.loads(line) for line in (self.cellroot / "lifecycle.jsonl").read_text().splitlines()]

    def gates(self, gate):
        return [r["data"] for r in self.lifecycle() if r["type"] == "gate.evaluated" and r["data"].get("gate") == gate]


class StartTest(FastBase):
    def test_the_start_records_the_shapes_and_says_how_tests_run(self):
        self.ready()
        started = self.ok("start", "LOCAL-001")
        state = self.state()
        self.assertEqual(state["suite_mode"], "checkpoints")
        self.assertTrue(state["focused"]["python"]["trusted"])
        self.assertIn("{files}", state["focused"]["python"]["command"])
        self.assertEqual(state["focused"]["python"]["checked_with"], "tests/test_base.py")
        whole = state["whole_suite"]
        self.assertEqual((whole["runs"], whole["limit_seconds"]), (1, 300), "the baseline counted; no limit set: three times it, at least 300")
        self.assertIsInstance(whole["last_seconds"], (int, float))
        self.assertEqual(state["test_time"], {"focused_runs": 0, "focused_seconds": 0.0})
        estimate = state["estimate"]
        self.assertEqual(set(estimate), {"at", "tasks", "whole_suite_seconds", "expected_whole_runs", "expected_test_seconds", "old_way_seconds", "says"})
        self.assertEqual(estimate["tasks"], 5)
        self.assertIn("5 tasks; one whole run of the tests takes", estimate["says"])
        self.assertEqual(started["estimate"], estimate["says"])
        self.assertEqual(started["time_limit"]["limit_seconds"], 300)
        self.assertNotIn("warning", started["time_limit"])
        self.assertIn("under 5 seconds, so every green and done step runs the whole suite", started["tests_at_each_step"])
        self.assertNotIn("—", json.dumps(started, ensure_ascii=False).replace("— `", ""), "no em dash in what the start says")

    def test_a_baseline_near_a_set_limit_is_warned_about(self):
        self.ready()
        self.config(audit={"timeouts": {"test": 2}}, build={"commands": {"test": f"{sys.executable} -c 'import time; time.sleep(1.5)'"}})
        started = self.ok("start", "LOCAL-001")
        self.assertEqual(started["time_limit"]["limit_seconds"], 2)
        self.assertIn("of the 2-second limit for one whole run", started["time_limit"]["warning"])
        self.assertIn("audit.timeouts.test", started["time_limit"]["warning"])

    def test_a_baseline_stopped_by_the_limit_is_not_a_failing_suite(self):
        self.ready()
        self.config(audit={"timeouts": {"test": 1}}, build={"commands": {"test": SLEEP}})
        refusal = self.refused("start", "LOCAL-001")
        self.assertIn("stopped at 1 seconds by the time limit", refusal)
        self.assertIn("not a test failure", refusal)
        self.assertIn("audit.timeouts.test", refusal)
        self.assertNotIn("already fail", refusal)
        self.assertEqual(self.gates("build.start")[-1]["reason_code"], "suite-time-limit")
        self.assertEqual(json.loads((self.cellroot / "cell.json").read_text())["stage"], "planned", "nothing recorded")

    def test_a_project_with_no_trusted_focused_run_is_told_once_with_the_setting(self):
        self.ready()
        self.config(build={"commands": {"test_file": f"{sys.executable} -c 'import sys; sys.exit(3)' {{files}}"}})
        started = self.ok("start", "LOCAL-001")
        self.assertFalse(self.state()["focused"]["python"]["trusted"])
        self.assertIn("so a step that changes them runs the whole suite", started["tests_at_each_step"])
        self.assertIn("build.commands.test_file", started["tests_at_each_step"])


class CheckpointTest(FastBase):
    def setUp(self):
        super().setUp()
        self.ready()
        self.ok("start", "LOCAL-001")

    def test_green_and_done_run_the_ticket_s_tests_and_the_whole_suite_when_it_is_due(self):
        self.slow_suite()
        self.put(self.work, {"tests/test_invite.py": RED_TEST})
        self.ok("red", "LOCAL-001", "T01")
        self.assertEqual(self.scope("T01"), "new tests only")
        self.put(self.work, {"app/invite.py": IMPL})
        done = self.ok("green", "LOCAL-001", "T02")
        self.assertEqual(self.scope("T02"), "the ticket's tests")
        self.assertIn("The ticket's tests pass", done["note"])
        runs_before = self.state()["whole_suite"]["runs"]
        self.slow_suite(since=2000)  # ten times 100 seconds have passed: the whole suite is due
        self.put(self.work, {"tests/test_scenarios.py": SCENARIO_TEST})
        self.ok("red", "LOCAL-001", "T03")
        self.put(self.work, {"app/invite.py": IMPL2})
        self.ok("green", "LOCAL-001", "T04")
        self.assertEqual(self.scope("T04"), "whole suite")
        state = self.state()
        self.assertEqual(state["whole_suite"]["runs"], runs_before + 1)
        self.assertGreaterEqual(state["test_time"]["focused_runs"], 2)
        self.slow_suite()
        self.put(self.work, {"README.md": "# Sample\n\nAdmins can invite teammates.\n"})
        self.assertIn("The ticket's tests still pass", self.ok("done", "LOCAL-001", "T05")["note"])
        self.assertEqual(self.scope("T05"), "the ticket's tests")
        self.ok("finish", "LOCAL-001")
        report = json.loads((self.cellroot / "build-report.json").read_text())
        self.assertNotIn("reused_from", report["tests"], "the last step ran only the ticket's tests, so the finish runs the whole suite")
        timing = report["timing"]
        self.assertEqual(timing["whole_suite_runs"], self.state()["whole_suite"]["runs"])
        self.assertEqual(timing["whole_suite_seconds"], self.state()["whole_suite"]["seconds_total"])
        self.assertEqual(timing["focused_runs"], self.state()["test_time"]["focused_runs"])
        self.assertIsInstance(timing["focused_seconds"], float)
        self.assertEqual(timing["struggling"], [])

    def test_a_failing_checkpoint_names_the_tasks_that_ran_only_the_ticket_s_tests(self):
        self.slow_suite()
        self.put(self.work, {"tests/test_invite.py": RED_TEST})
        self.ok("red", "LOCAL-001", "T01")
        self.put(self.work, {"app/invite.py": IMPL})
        self.ok("green", "LOCAL-001", "T02")
        self.put(self.work, {"tests/test_scenarios.py": SCENARIO_TEST})
        self.ok("red", "LOCAL-001", "T03")
        self.slow_suite(since=2000)
        self.put(self.work, {"app/invite.py": IMPL2 + "BROKEN = 1\n"})
        refusal = self.refused("green", "LOCAL-001", "T04")
        self.assertIn("the suite does not pass yet, so nothing was committed", refusal)
        self.assertIn("Since the last whole run, T02 ran only the ticket's tests", refusal)
        self.assertEqual(self.gates("build.green")[-1]["reason_code"], "suite-red")

    def test_a_break_outside_the_ticket_s_tests_is_caught_at_the_finish(self):
        self.slow_suite()
        self.put(self.work, {"tests/test_invite.py": RED_TEST})
        self.ok("red", "LOCAL-001", "T01")
        self.put(self.work, {"app/invite.py": IMPL + "BROKEN = 1\n"})
        self.ok("green", "LOCAL-001", "T02")  # the ticket's tests pass; the guard test outside them is not run here
        code, out, _ = self.run_build("finish", "LOCAL-001")
        self.assertEqual(code, 1)
        self.assertIn("The test suite does not pass", out)
        self.assertIn("Since the last whole run, T02 ran only the ticket's tests", out)

    def test_every_task_runs_the_whole_suite_at_every_green_and_done(self):
        self.config(build={"suite": "every-task"})
        self.slow_suite()
        self.put(self.work, {"tests/test_invite.py": RED_TEST})
        self.ok("red", "LOCAL-001", "T01")
        self.put(self.work, {"app/invite.py": IMPL})
        self.assertEqual(self.ok("green", "LOCAL-001", "T02")["note"], "Suite green.")
        self.assertEqual(self.scope("T02"), "whole suite")

    def test_a_suite_that_last_failed_runs_whole_again(self):
        self.slow_suite()
        self.edit_state(lambda state: state["whole_suite"].update({"last_passed": False}))
        self.put(self.work, {"tests/test_invite.py": RED_TEST})
        self.ok("red", "LOCAL-001", "T01")
        self.put(self.work, {"app/invite.py": IMPL})
        self.ok("green", "LOCAL-001", "T02")
        self.assertEqual(self.scope("T02"), "whole suite")

    def test_a_red_needs_the_new_test_to_take_part_as_before(self):
        self.slow_suite()
        self.put(self.work, {"tests/test_invite.py": "import unittest\n\n# FR-01 FR-02 FR-03 FR-04 FR-05 FR-07 INV-01 INV-02 INV-04\n"
                                                    "class T(unittest.TestCase):\n    def test_nothing(self):\n        pass\n"})
        self.assertIn("never seen failing", self.refused("red", "LOCAL-001", "T01"))


class TimeLimitTest(FastBase):
    def setUp(self):
        super().setUp()
        self.ready()
        self.ok("start", "LOCAL-001")

    def stop_suite(self):
        self.config(audit={"timeouts": {"test": 1}})
        self.edit_state(lambda state: state.update({"test_cmd": SLEEP}))

    def test_green_stopped_by_the_limit_is_not_a_failure_and_not_a_try(self):
        self.put(self.work, {"tests/test_invite.py": RED_TEST})
        self.ok("red", "LOCAL-001", "T01")
        self.stop_suite()
        self.put(self.work, {"app/invite.py": IMPL})
        refusal = self.refused("green", "LOCAL-001", "T02")
        self.assertIn("The whole suite was stopped at 1 seconds by the time limit", refusal)
        self.assertIn("The last full run of the whole suite took", refusal)
        self.assertIn("set audit.timeouts.test in .factory/config.json", refusal)
        self.assertNotIn("does not pass", refusal)
        self.assertEqual(self.gates("build.green")[-1]["reason_code"], "suite-time-limit")
        self.assertNotIn("attempts", self.state()["tasks"][1], "a stopped run is not one of the task's tries")
        self.assertEqual(self.state()["whole_suite"]["runs"], 2, "the stopped run is counted as a run, kept on refusal")

    def test_red_stopped_by_the_limit(self):
        self.config(audit={"timeouts": {"test": 1}})
        self.edit_state(lambda state: (state.pop("test_one", None), state.update({"test_file_cmd": SLEEP + " {files}"}),
                                       state["focused"]["python"].update({"command": SLEEP + " {files}"})))
        self.put(self.work, {"tests/test_invite.py": RED_TEST})
        refusal = self.refused("red", "LOCAL-001", "T01")
        self.assertIn("The run of the new tests was stopped at 1 seconds by the time limit", refusal)
        self.assertEqual(self.gates("build.red")[-1]["reason_code"], "suite-time-limit")

    def test_the_finish_says_the_suite_was_stopped_with_its_own_reason(self):
        self.build_through("T05")
        (self.work / "NOTES.txt").write_text("a commit that no task made\n")
        git(self.work, "add", "NOTES.txt")
        git(self.work, "commit", "-q", "-m", "stray")
        self.stop_suite()
        code, out, _ = self.run_build("finish", "LOCAL-001")
        self.assertEqual(code, 1)
        self.assertIn("The whole suite was stopped at 1 seconds by the time limit", out)
        self.assertIn("reason: suite-time-limit", out)
        self.assertNotIn("The test suite does not pass", out)
        self.assertEqual(self.gates("build.finish")[-1]["reason_code"], "suite-time-limit")


class JoinTimeLimitTest(test_build_lanes.LaneBase):
    def test_a_join_stopped_by_the_limit_lands_nothing_and_says_so(self):
        self.ready_lanes()
        self.ok("start", test_build_lanes.TICKET)
        self.open_lanes()
        self.build_lane("L1", test_build_lanes.L1)
        self.build_lane("L2", test_build_lanes.L2)
        self.put(self.project, {".factory/config.json": json.dumps({"audit": {"timeouts": {"test": 1}}})})
        state = self.state()
        state["test_cmd"] = SLEEP
        (self.cellroot / "build.json").write_text(json.dumps(state))
        head = git(self.work, "rev-parse", "HEAD").stdout
        code, out, _ = self.run_build("join", test_build_lanes.TICKET)
        self.assertEqual(code, 1)
        answer = json.loads(out)
        self.assertEqual((answer["status"], answer["refused"]["code"]), ("REFUSED", "suite-time-limit"))
        self.assertIn("stopped at 1 seconds by the time limit", answer["refused"]["reason"])
        self.assertIn("run build.py join LOCAL-001 again", answer["refused"]["reason"])
        self.assertEqual(git(self.work, "rev-parse", "HEAD").stdout, head, "nothing landed")
        self.assertNotIn("J-T01", [t["id"] for t in self.state()["tasks"]], "no fix task for a run that was stopped")


class LaneCheckpointTest(test_build_lanes.LaneBase):
    def test_a_lane_s_last_step_runs_the_whole_suite_and_the_join_counts_the_lanes_runs(self):
        self.ready_lanes()
        self.ok("start", test_build_lanes.TICKET)
        state = self.state()
        state["whole_suite"].update({"last_seconds": 100.0, "last_at": ago(0)})
        (self.cellroot / "build.json").write_text(json.dumps(state))
        self.open_lanes()
        lane = self.lane_state("L1")
        self.assertEqual((lane["whole_suite"]["runs"], lane["whole_suite"]["last_seconds"]), (0, 100.0))
        self.assertEqual(lane["suite_mode"], "checkpoints")
        self.build_lane("L1", test_build_lanes.L1)
        self.build_lane("L2", test_build_lanes.L2)
        for name in ("L1", "L2"):
            last = self.lane_state(name)["tasks"][-1]
            self.assertEqual(last["test_run"]["scope"], "whole suite", f"{name}'s last step")
        self.ok("join", test_build_lanes.TICKET)
        whole = self.state()["whole_suite"]
        lanes = sum(self.lane_state(name)["whole_suite"]["runs"] for name in ("L1", "L2"))
        self.assertEqual(whole["runs"], 1 + lanes + 1, "the baseline, every lane's runs, the join")


class StrugglingTest(FastBase):
    def test_a_task_refused_three_times_is_said_to_be_struggling_once(self):
        self.ready()
        self.ok("start", "LOCAL-001")
        self.put(self.work, {"tests/test_invite.py": RED_TEST})
        self.ok("red", "LOCAL-001", "T01")
        self.put(self.work, {"app/invite.py": "def invite(email):\n    return 'not yet'\n"})
        first = self.refused("green", "LOCAL-001", "T02")
        self.assertNotIn("has now been refused", first)
        self.refused("green", "LOCAL-001", "T02")
        third = self.refused("green", "LOCAL-001", "T02")
        self.assertIn("T02 has now been refused 3 times, over", third)
        self.assertIn("cell.py replan LOCAL-001", third)
        self.assertIn("or a person can look at it", third)
        self.assertIn("refused 4 times", self.refused("green", "LOCAL-001", "T02"))
        attempts = self.state()["tasks"][1]["attempts"]
        self.assertEqual(set(attempts), {"green_failed", "seconds", "first_at", "last_at"})
        self.assertEqual(attempts["green_failed"], 4)
        struggling = [g for g in self.gates("build.task") if g["reason_code"] == "struggling"]
        self.assertEqual(len(struggling), 1, "said once per task")
        self.assertEqual((struggling[0]["task"], struggling[0]["outcome"]), ("T02", "pass"), "nothing is blocked")
        self.put(self.work, {"app/invite.py": IMPL})
        self.ok("green", "LOCAL-001", "T02")
        self.assertEqual(self.state()["tasks"][1]["attempts"]["green_failed"], 4, "kept once the task is done")
        self.put(self.work, {"tests/test_scenarios.py": SCENARIO_TEST})
        self.ok("red", "LOCAL-001", "T03")
        self.put(self.work, {"app/invite.py": IMPL2})
        self.ok("green", "LOCAL-001", "T04")
        self.put(self.work, {"README.md": "# Sample\n\nAdmins can invite teammates.\n"})
        self.ok("done", "LOCAL-001", "T05")
        self.ok("finish", "LOCAL-001")
        self.assertEqual(json.loads((self.cellroot / "build-report.json").read_text())["timing"]["struggling"], ["T02"])


class TryTest(FastBase):
    def setUp(self):
        super().setUp()
        self.ready()
        self.ok("start", "LOCAL-001")

    def test_try_runs_the_task_s_tests_and_records_nothing(self):
        self.put(self.work, {"tests/test_invite.py": RED_TEST})
        before = (self.cellroot / "build.json").read_bytes()
        code, out, err = self.run_build("try", "LOCAL-001", "T01")
        self.assertEqual(code, 1, err)
        answer = json.loads(out)
        self.assertEqual((answer["status"], answer["scope"], answer["files"]), ("FAILED", "new tests only", ["tests/test_invite.py"]))
        self.assertIn("-m unittest", answer["command"])
        self.assertIsInstance(answer["seconds"], float)
        self.assertIn("app.invite", answer["output"])
        self.assertEqual((self.cellroot / "build.json").read_bytes(), before, "try records nothing")
        self.ok("red", "LOCAL-001", "T01")
        self.put(self.work, {"app/invite.py": IMPL})
        passed = self.ok("try", "LOCAL-001")
        self.assertEqual((passed["status"], passed["task"], passed["scope"]), ("PASSED", "T02", "the ticket's tests"))
        self.assertEqual(passed["files"], ["tests/test_invite.py"])

    def test_try_never_runs_the_whole_suite(self):
        self.edit_state(lambda state: state["focused"]["python"].update({"trusted": False, "why": "not checked"}))
        self.put(self.work, {"tests/test_invite.py": RED_TEST})
        answer = self.ok("try", "LOCAL-001", "T01")
        self.assertEqual(answer["status"], "NOT_RUN")
        self.assertIn("do not run the project's whole test command yourself", answer["next"])


# ---------------------------------------------------------------- runners, without running anything

class FakeCell:
    """Enough of a Cell for the runner functions: a checkout folder, the settings, and a state."""
    lane = None

    def __init__(self, work, config=None, state=None):
        self.work = self.project = self.root = Path(work)
        self.config = config or {}
        self.state = state if state is not None else {}

    def section(self, name):
        value = self.config.get(name)
        return value if isinstance(value, dict) else {}


JUNIT = "package com.example.invite;\n\nimport org.junit.jupiter.api.Test;\n\nclass InviteServiceTest {\n    @Test\n    void sends() {}\n}\n"


class RunnerTest(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.work = Path(self.tmp.name)

    def put(self, files):
        for name, text in files.items():
            path = self.work / name
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text(text)

    def commands(self, kind, files, config=None):
        commands, why = build.runner_commands(FakeCell(self.work, config), kind, files)
        self.assertIsNotNone(commands, why)
        for item in commands:
            for word in ("--rerun", "--rerun-tasks", "clean", "--no-build-cache"):
                self.assertNotIn(word, item["command"].split(), "MACH never defeats a build's own caches")
        return [(item["command"], item["folder"]) for item in commands]

    def test_gradle_runs_each_class_in_its_project_with_the_wrapper(self):
        name = "service/src/test/java/com/example/invite/InviteServiceTest.java"
        self.put({"settings.gradle.kts": "include(\"service\")\n", "gradlew": "#!/bin/sh\n", "service/build.gradle.kts": "", name: JUNIT,
                  "service/src/test/java/com/example/invite/Fixtures.java": "package com.example.invite;\n\nclass Fixtures {}\n"})
        cell = FakeCell(self.work)
        self.assertEqual(build.test_kind(cell, name), "gradle")
        self.assertIsNone(build.test_kind(cell, "service/src/test/java/com/example/invite/Fixtures.java"), "a helper has nothing to run alone")
        self.assertEqual(self.commands("gradle", [name]), [("./gradlew :service:test --tests com.example.invite.InviteServiceTest", "")])
        (self.work / "gradlew").unlink()
        self.assertEqual(self.commands("gradle", [name])[0][0].split()[0], "gradle")

    def test_maven_runs_the_module_s_classes(self):
        name = "api/src/test/java/com/example/invite/InviteServiceTest.java"
        self.put({"pom.xml": "<project/>", "api/pom.xml": "<project/>", name: JUNIT})
        self.assertEqual(build.test_kind(FakeCell(self.work), name), "maven")
        self.assertEqual(self.commands("maven", [name]), [("mvn -q -pl api -Dtest=InviteServiceTest -DfailIfNoTests=false "
                                                           "-Dsurefire.failIfNoSpecifiedTests=false test", "")])

    def test_vitest_and_jest_with_the_project_s_package_manager(self):
        self.put({"web/package.json": json.dumps({"devDependencies": {"vitest": "1.6.0"}}), "web/pnpm-lock.yaml": "", "web/src/a.test.ts": "",
                  "app/package.json": json.dumps({"devDependencies": {"jest": "29.0.0"}}), "app/__tests__/b.js": "",
                  "e2e/package.json": json.dumps({"devDependencies": {"@playwright/test": "1.0.0"}}),
                  "e2e/login.spec.ts": "import { test } from '@playwright/test';\n"})
        cell = FakeCell(self.work)
        self.assertEqual(build.test_kind(cell, "web/src/a.test.ts"), "javascript")
        self.assertEqual(build.test_kind(cell, "e2e/login.spec.ts"), "unknown", "a Playwright test is not run by vitest or jest")
        self.assertEqual(self.commands("javascript", ["web/src/a.test.ts", "app/__tests__/b.js"]),
                         [("npx jest __tests__/b.js", "app"), ("pnpm exec vitest run src/a.test.ts", "web")])
        commands, why = build.runner_commands(cell, "javascript", ["e2e/login.spec.ts"])
        self.assertIsNone(commands)
        self.assertIn("neither vitest nor jest", why)

    def test_go_runs_each_package_once_and_rust_each_integration_test(self):
        self.put({"go.mod": "module example.com/m\n", "a_test.go": "", "pkg/b_test.go": "", "pkg/c_test.go": "",
                  "crate/Cargo.toml": "", "crate/tests/api.rs": "", "crate/src/lib.rs": ""})
        cell = FakeCell(self.work)
        self.assertEqual(self.commands("go", ["pkg/b_test.go", "pkg/c_test.go", "a_test.go"]), [("go test . ./pkg", "")])
        self.assertEqual(build.test_kind(cell, "crate/tests/api.rs"), "rust")
        self.assertIsNone(build.test_kind(cell, "crate/src/lib.rs"), "unit tests in src/ have no run of their own")
        self.assertEqual(self.commands("rust", ["crate/tests/api.rs"]), [("cargo test --test api", "crate")])

    def test_the_project_s_own_command_wins_for_every_kind_and_names_its_own_files(self):
        config = {"build": {"commands": {"test_file": "make test-files FILES='{files}'"}, "test_file_pattern": r"_spec\.rb$"}}
        self.put({"go.mod": "module m\n", "pkg/b_test.go": "", "spec/invite_spec.rb": ""})
        cell = FakeCell(self.work, config)
        self.assertEqual(build.test_kind(cell, "spec/invite_spec.rb"), "other")
        self.assertEqual(build.test_kind(FakeCell(self.work), "spec/invite_spec.rb"), "unknown", "without the setting no runner knows it")
        self.assertEqual(self.commands("go", ["pkg/b_test.go"], config), [("make test-files FILES='pkg/b_test.go'", "")])

    def test_a_task_with_a_test_no_runner_knows_runs_the_whole_suite(self):
        self.put({"spec/invite_spec.rb": "", "tests/test_x.py": ""})
        cell = FakeCell(self.work, state={"baseline_run": {"passed": True}, "focused": {"python": {"trusted": True}}, "test_file_cmd": "python -m unittest {files}"})
        plan, why = build.focused_plan(cell, ["spec/invite_spec.rb", "tests/test_x.py"], strict=False)
        self.assertIsNone(plan)
        self.assertIn("build.commands.test_file", why)
        plan, _ = build.focused_plan(cell, ["tests/test_x.py", "tests/helpers.py"], strict=False)
        self.assertEqual([item["command"] for item in plan], ["python -m unittest tests/test_x.py"])
        self.put({"tests/helpers.py": ""})
        plan, why = build.focused_plan(cell, ["tests/test_x.py", "tests/helpers.py"], strict=True)
        self.assertIsNone(plan, "red runs alone only when every changed file is a test file")


class CalibrationTest(unittest.TestCase):
    """A runner is trusted only after a committed test file passes, and runs tests, when run alone: checked once, when first needed."""

    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.work = Path(self.tmp.name) / "repo"
        self.bin = Path(self.tmp.name) / "bin"
        self.bin.mkdir()
        self.work.mkdir()
        (self.work / "go.mod").write_text("module example.com/m\n")
        (self.work / "pkg").mkdir()
        (self.work / "pkg/a_test.go").write_text("package pkg\n")
        for args in (["init", "-q"], ["add", "-A"], ["-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "-m", "x"]):
            subprocess.run(["git", *args], cwd=str(self.work), capture_output=True)

    def stand_in(self, body):
        path = self.bin / "go"
        path.write_text("#!/bin/sh\n" + body)
        path.chmod(0o755)

    def calibrate(self):
        cell = FakeCell(self.work, state={"baseline_run": {"passed": True}})
        with mock.patch.dict(os.environ, {"PATH": f"{self.bin}{os.pathsep}{os.environ.get('PATH', '')}"}):
            return build.runner_check(cell, "go"), cell

    def test_a_runner_that_passes_alone_is_trusted_and_kept(self):
        self.stand_in("echo \"ok  example.com/m/pkg 0.01s\"\n")
        check, cell = self.calibrate()
        self.assertEqual((check["trusted"], check["checked_with"]), (True, "pkg/a_test.go"))
        self.assertIn("go test ./pkg", check["command"])
        self.assertEqual(cell.state["focused"]["go"], check)

    def test_a_runner_that_fails_or_runs_nothing_is_not_trusted_and_says_why(self):
        self.stand_in("echo 'FAIL'\nexit 1\n")
        check, _ = self.calibrate()
        self.assertFalse(check["trusted"])
        self.assertIn("passes in the whole suite but not when run on its own", check["why"])
        self.assertIn("build.commands.test_file", check["why"])
        self.stand_in("echo '?   example.com/m/pkg [no test files]'\n")
        check, _ = self.calibrate()
        self.assertFalse(check["trusted"], "a run that ran no test proves nothing")


class EstimateTest(unittest.TestCase):
    def test_the_estimate_against_the_whole_suite_at_every_task(self):
        tasks = [{"id": f"T{i:02d}", "kind": "test" if i % 2 else "impl"} for i in range(1, 22)]
        cell = FakeCell("/nowhere", state={"tasks": tasks, "whole_suite": {"last_seconds": 231.4},
                                           "focused": {"gradle": {"trusted": True, "seconds": 20.0}}})
        estimate = build.estimate_at_start(cell, fast=True)
        self.assertEqual(estimate["tasks"], 21)
        self.assertLess(estimate["expected_test_seconds"], estimate["old_way_seconds"] / 2)
        self.assertGreaterEqual(estimate["expected_whole_runs"], 2)
        self.assertIn("21 tasks; one whole run of the tests takes 4 minutes", estimate["says"])
        self.assertIn("where running the whole suite at every task would cost about", estimate["says"])
        slow = build.estimate_at_start(FakeCell("/nowhere", state=cell.state), fast=False)
        self.assertEqual(slow["expected_test_seconds"], slow["old_way_seconds"], "with no trusted focused run, the old way is the way")


if __name__ == "__main__":
    unittest.main()
