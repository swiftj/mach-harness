"""Tests for MACH 0.50.0's heavy tier in the build station: build.heavy_tests lists the project's slowest tests, a checkpoint's whole
run leaves them out unless a task touched what they guard, and the finish, the join, verification, the merge's re-test and release
qualification run everything.

Every build here is a real one: a temporary project with real Git and a real Python suite, driven through the station's commands.
The heavy test writes a line to a log outside the project each time it runs, so a test counts its runs. Where another runner is
needed (pytest, vitest, jest, Gradle), a stand-in program plays it (runner_standin): it runs the suite's files with Python's unittest,
honours the runner's own options for leaving files out and for its report, and logs the arguments it was given.
"""

import io
import json
import os
import stat
import sys
import tempfile
import unittest
from contextlib import redirect_stderr, redirect_stdout
from datetime import datetime, timedelta, timezone
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT / "tests"))
sys.path.insert(0, str(ROOT / "skills" / "run" / "scripts"))
sys.path.insert(0, str(ROOT / "skills" / "verify" / "scripts"))
sys.path.insert(0, str(ROOT / "skills" / "merge" / "scripts"))
import test_build  # noqa: E402
import test_build_lanes  # noqa: E402
from test_build import IMPL, IMPL2, PLAN, RED_TEST, SCENARIO_TEST, TEST_CMD, git  # noqa: E402
from test_release_qualify import Base as QualifyBase  # noqa: E402
import timing  # noqa: E402
import verify  # noqa: E402
import merge  # noqa: E402

build = test_build.build
HEAVY = "tests/test_tooling.py"
GUARDED = {"tests": [HEAVY], "guards": ["Makefile", "scripts/**"]}
PY = sys.executable
# A plan whose last task changes the Makefile, which the heavy test guards.
PLAN_MAKEFILE = (PLAN.replace("- [ ] T05 [docs] Describe invitations in the README (FR-01)",
                              "- [ ] T05 [docs] Describe invitations in the Makefile's help (FR-01) — `Makefile`")
                 .replace("| `README.md` | modify | T05 |", "| `Makefile` | modify | T05 |"))
# A plan whose first implementation task also changes the Makefile.
PLAN_EARLY_MAKEFILE = PLAN.replace("| `app/invite.py` | create | T02, T04 |", "| `app/invite.py` | create | T02, T04 |\n| `Makefile` | modify | T02 |")
README_DONE = "# Sample\n\nAdmins can invite teammates.\n"
MAKEFILE_DONE = "check:\n\t@true\n\nhelp:\n\t@echo invite a teammate\n"
# A test command MACH cannot read (a script of the project's own), and its lighter form.
WRAPPER = ("import subprocess, sys\nfrom pathlib import Path\n"
           "files = sorted(str(p) for p in Path('tests').glob('test*.py') if not ('--light' in sys.argv and p.name == 'test_tooling.py'))\n"
           "sys.exit(subprocess.run([sys.executable, '-m', 'unittest', *files]).returncode)\n")


def heavy_test(log):
    """The heavy test: it takes a moment and writes one line to `log` each time it runs."""
    return ("import time\nimport unittest\n\nclass Tooling(unittest.TestCase):\n    def test_the_tooling(self):\n        time.sleep(0.3)\n"
            f"        with open({str(log)!r}, 'a') as handle:\n            handle.write('ran\\n')\n")


# A runner played by Python: it runs each test file it is given (or every tests/test*.py) with unittest, one at a time, and honours
# vitest's --exclude and JSON report, jest's --testPathIgnorePatterns and --json --outputFile, pytest's --ignore and --junitxml, and
# writes Gradle's and Maven's XML reports. Each call's arguments go to runner.log beside it. A file named broken-report beside it makes
# the report it writes unreadable.
STANDIN = r'''
import json, os, re, subprocess, sys, time
from pathlib import Path
me = Path(__file__)
name, args = me.name, sys.argv[1:]
with open(me.parent / "runner.log", "a") as handle:
    handle.write(json.dumps([name] + args) + "\n")
here = Path.cwd()
ignored, report, junit, patterns, files = set(), None, None, [], []
index = 0
while index < len(args):
    arg = args[index]
    if arg == "--exclude":
        ignored.add(args[index + 1]); index += 2; continue
    if arg.startswith("--ignore="): ignored.add(arg.split("=", 1)[1])
    elif arg.startswith(("--outputFile.json=", "--outputFile=")): report = arg.split("=", 1)[1]
    elif arg.startswith("--junitxml="): junit = arg.split("=", 1)[1]
    elif arg.startswith("--testPathIgnorePatterns="): patterns.append(arg.split("=", 1)[1])
    elif arg.split("::")[0].endswith(".py"): files.append(arg.split("::")[0])
    index += 1
if not files:
    files = sorted(str(path.relative_to(here)) for path in (here / "tests").glob("test*.py"))
files = [f for f in files if f not in ignored and not any(re.search(p, str(here / f)) for p in patterns)]
results, code = [], 0
for f in files:
    began = time.time()
    done = subprocess.run([sys.executable, "-m", "unittest", f], capture_output=True, text=True)
    results.append((f, began, time.time()))
    sys.stdout.write(done.stdout + done.stderr)
    code = code or done.returncode
broken = (me.parent / "broken-report").exists()
if report and (name == "vitest" or "--json" in args):
    Path(report).write_text("{not json" if broken else json.dumps({"testResults": [
        {"name": str(here / f), "startTime": began * 1000, "endTime": ended * 1000} for f, began, ended in results]}))
    if name == "jest":
        sys.stderr.write("Test results written to: " + os.path.relpath(report) + "\n")
    else:
        print("JSON report written to " + report)
if junit:
    cases = "".join('<testcase classname="%s.Case" name="test" time="%.3f"/>' % (f[:-3].replace("/", "."), ended - began) for f, began, ended in results)
    Path(junit).write_text("<testsuites" if broken else '<?xml version="1.0"?><testsuites><testsuite name="pytest">' + cases + "</testsuite></testsuites>")
    print("- generated xml file: " + junit + " -")
if name in ("gradle", "mvn"):
    folder = here / ("build/test-results/test" if name == "gradle" else "target/surefire-reports")
    folder.mkdir(parents=True, exist_ok=True)
    for f, began, ended in results:
        found = "com.example." + "".join(part.capitalize() for part in Path(f).stem.split("_"))
        (folder / ("TEST-" + found + ".xml")).write_text('<testsuite name="%s" tests="1" time="%.3f"></testsuite>' % (found, ended - began))
sys.exit(code)
'''


def runner_standin(folder, name):
    """The stand-in runner, as `folder`/`name`, and its path."""
    folder.mkdir(parents=True, exist_ok=True)
    path = folder / name
    path.write_text(f"#!{PY}\n" + STANDIN)
    path.chmod(path.stat().st_mode | stat.S_IXUSR | stat.S_IXGRP | stat.S_IXOTH)
    return path


def runner_calls(folder):
    path = folder / "runner.log"
    return [json.loads(line) for line in path.read_text().splitlines()] if path.is_file() else []


def ago(seconds):
    return (datetime.now(timezone.utc) - timedelta(seconds=seconds)).isoformat(timespec="seconds")


class HeavyBase(test_build.Base):
    """The sample project with a heavy test (tests/test_tooling.py) that guards the Makefile, a script of the project's own that runs
    the suite, and the folders the runners write ignored."""

    @property
    def heavy_log(self):
        return Path(self.tmp.name).resolve() / "heavy.log"

    @property
    def bin(self):
        return Path(self.tmp.name).resolve() / "bin"

    def sample_project(self):
        super().sample_project()
        self.put(self.project, {HEAVY: heavy_test(self.heavy_log), "Makefile": "check:\n\t@true\n", "run_suite.py": WRAPPER,
                                ".gitignore": ".factory/\n__pycache__/\nbuild/\ntarget/\n"})
        self.commit_main()

    def heavy_runs(self):
        return len(self.heavy_log.read_text().splitlines()) if self.heavy_log.is_file() else 0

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

    def task(self, task_id):
        return next(t for t in self.state()["tasks"] if t["id"] == task_id)

    def heavy(self):
        return self.state()["whole_suite"].get("heavy")

    def report(self):
        return json.loads((self.cellroot / "build-report.json").read_text())

    def steps(self, last_file="README.md", last_text=README_DONE):
        return [("T01", "red", {"tests/test_invite.py": RED_TEST}), ("T02", "green", {"app/invite.py": IMPL}),
                ("T03", "red", {"tests/test_scenarios.py": SCENARIO_TEST}), ("T04", "green", {"app/invite.py": IMPL2}),
                ("T05", "done", {last_file: last_text})]

    def build_all(self, steps=None, after=None):
        """Every task, honestly, in order; `after(task, answer)` is called after each step."""
        for task, step, files in steps or self.steps():
            self.put(self.work, files)
            answer = self.ok(step, "LOCAL-001", task)
            if after:
                after(task, answer)

    def time_lines(self):
        return timing.facts(self.cellroot)["lines"]


class CheckpointTest(HeavyBase):
    def test_a_ticket_that_touches_only_its_code_runs_the_heavy_tests_at_the_finish_and_never_at_a_checkpoint(self):
        self.config(build={"heavy_tests": [GUARDED]})
        self.ready()
        self.ok("start", "LOCAL-001")
        self.assertEqual(self.heavy_runs(), 1, "the baseline runs everything: it is what the build starts from")
        seen = []

        def after(task, answer):
            seen.append((task, self.heavy_runs()))

        self.build_all(after=after)
        self.assertEqual(seen, [(task, 1) for task in ("T01", "T02", "T03", "T04", "T05")], "no checkpoint ran the heavy test")
        for task_id in ("T02", "T04", "T05"):
            run = self.task(task_id)["test_run"]
            self.assertEqual(run["scope"], "whole suite", f"{task_id}'s step was a checkpoint")
            self.assertNotEqual(run["command"], TEST_CMD, f"{task_id}'s checkpoint left the heavy test out")
            self.assertNotIn(HEAVY, run["command"])
            self.assertIn("tests/test_invite.py", run["command"])
        self.ok("finish", "LOCAL-001")
        self.assertEqual(self.heavy_runs(), 2, "the finish runs the heavy test")
        tests = self.report()["tests"]
        self.assertEqual((tests["command"], tests["passed"]), (TEST_CMD, True))
        self.assertNotIn("reused_from", tests, "a checkpoint that left tests out is never reused as the finish")
        heavy = self.heavy()
        self.assertEqual(heavy["left_out_runs"], 3)
        self.assertNotIn("ran_at_checkpoints", heavy)
        self.assertEqual([(c["task"], c["left_out"], c["included"]) for c in heavy["checkpoints"]],
                         [(task_id, [HEAVY], []) for task_id in ("T02", "T04", "T05")])
        lines = self.time_lines()
        said = [line for line in lines if line.startswith("Heavy tests (build.heavy_tests)")]
        self.assertEqual(len(said), 1, lines)
        self.assertIn("3 checkpoint runs left them out", said[0])
        self.assertIn("a checkpoint run without them took", said[0])
        self.assertNotIn("—", json.dumps(lines, ensure_ascii=False))

    def test_a_task_that_changes_the_makefile_runs_the_heavy_tests_at_its_checkpoint(self):
        self.config(build={"heavy_tests": [GUARDED]})
        self.ready(plan=PLAN_MAKEFILE)
        self.ok("start", "LOCAL-001")
        seen = {}
        self.build_all(self.steps("Makefile", MAKEFILE_DONE), after=lambda task, answer: seen.__setitem__(task, self.heavy_runs()))
        self.assertEqual(seen, {"T01": 1, "T02": 1, "T03": 1, "T04": 1, "T05": 2}, "the Makefile's task ran the heavy test at its checkpoint")
        self.assertEqual(self.task("T05")["test_run"]["command"], TEST_CMD)
        self.assertEqual(self.heavy()["ran_at_checkpoints"], 1)
        self.assertEqual(self.heavy()["checkpoints"][-1]["included"], [HEAVY])
        self.ok("finish", "LOCAL-001")
        self.assertEqual(self.report()["tests"].get("reused_from"), "T05", "the whole suite passed on exactly this code at T05's checkpoint")
        self.assertEqual(self.heavy_runs(), 2)
        self.assertIn("1 checkpoint run ran some of them because a task changed what they guard", " ".join(self.time_lines()))

    def test_a_change_to_a_guarded_file_is_carried_to_the_next_checkpoint(self):
        self.config(build={"heavy_tests": [GUARDED]})
        self.ready(plan=PLAN_EARLY_MAKEFILE)
        self.ok("start", "LOCAL-001")
        # The last whole run looks as if it took 100 seconds a moment ago: no checkpoint is due at T02.
        self.edit_state(lambda state: state["whole_suite"].update({"last_seconds": 100.0, "last_at": ago(0), "last_passed": True}))
        self.put(self.work, {"tests/test_invite.py": RED_TEST})
        self.ok("red", "LOCAL-001", "T01")
        self.put(self.work, {"app/invite.py": IMPL, "Makefile": MAKEFILE_DONE})
        self.ok("green", "LOCAL-001", "T02")
        self.assertEqual(self.task("T02")["test_run"]["scope"], "the ticket's tests")
        self.assertEqual(self.heavy_runs(), 1)
        self.edit_state(lambda state: state["whole_suite"].update({"last_at": ago(2000)}))  # now one is due
        self.put(self.work, {"tests/test_scenarios.py": SCENARIO_TEST})
        self.ok("red", "LOCAL-001", "T03")
        self.put(self.work, {"app/invite.py": IMPL2})
        self.ok("green", "LOCAL-001", "T04")
        self.assertEqual((self.task("T04")["test_run"]["scope"], self.task("T04")["test_run"]["command"]), ("whole suite", TEST_CMD))
        self.assertEqual(self.heavy_runs(), 2, "T02 changed the Makefile since the last passing whole run: T04's checkpoint runs the heavy test")
        self.put(self.work, {"README.md": README_DONE})
        self.ok("done", "LOCAL-001", "T05")
        self.assertEqual(self.heavy_runs(), 2, "after a passing run that included it, the heavy test is left out again")
        self.assertNotEqual(self.task("T05")["test_run"]["command"], TEST_CMD)

    def test_a_string_entry_guards_only_its_own_test_files(self):
        self.config(build={"heavy_tests": [HEAVY]})
        self.ready(plan=PLAN_MAKEFILE)
        self.ok("start", "LOCAL-001")
        self.build_all(self.steps("Makefile", MAKEFILE_DONE))
        self.assertEqual(self.heavy_runs(), 1, "the Makefile is not what a string entry guards: every checkpoint left the heavy test out")
        self.assertEqual(self.heavy()["left_out_runs"], 3)


class AbsentTest(HeavyBase):
    def recorded(self):
        """Everything the build recorded and said, with what differs between two identical builds a moment apart masked."""
        outputs = []
        self.ready()
        outputs.append(self.ok("start", "LOCAL-001"))
        self.build_all(after=lambda task, answer: outputs.append(answer))
        outputs.append(self.ok("finish", "LOCAL-001"))
        state, report = self.state(), self.report()
        for record in (state, report):
            record.pop("estimate", None)
        report.get("timing", {}).pop("steps", None)
        outputs[0].pop("estimate", None)
        def without_number(value):  # each checkout of the machine gets its own number and ports
            if isinstance(value, dict):
                return {key: without_number(item) for key, item in value.items() if key != "checkout_number"}
            return [without_number(item) for item in value] if isinstance(value, list) else value
        return test_build_lanes.mask(without_number([state, report, outputs]), self.project)

    def test_with_the_setting_absent_or_empty_nothing_changes(self):
        first = self.recorded()
        runs = self.heavy_runs()
        self.assertEqual(runs, 4, "the baseline and every checkpoint ran the whole suite, heavy test included; the finish reused T05's run")
        for task_id in ("T02", "T04", "T05"):
            self.assertEqual(self.task(task_id)["test_run"]["command"], TEST_CMD)
        self.assertNotIn("heavy", self.state()["whole_suite"])
        self.assertFalse([line for line in self.time_lines() if "eavy" in line])
        # The same build again with build.heavy_tests set to an empty list: everything it recorded and said is the same.
        self.project = Path(self.tmp.name).resolve() / "another"  # as long as "project": what the runner prints lines up the same
        self.cellroot = self.project / ".factory/worktrees/LOCAL-001"
        self.work = self.cellroot / "repo"
        self.sample_project()
        self.put(self.project, {".factory/config.json": json.dumps({"build": {"heavy_tests": []}})})
        self.maxDiff = None
        self.assertEqual(self.recorded(), first)
        self.assertEqual(self.heavy_runs(), 2 * runs)


class SettingTest(HeavyBase):
    def test_entries_that_cannot_be_read_are_said_once_and_the_rest_still_apply(self):
        self.config(build={"heavy_tests": [5, {"tests": []}, {"tests": [HEAVY], "guards": "Makefile"}, GUARDED]})
        self.ready()
        self.ok("start", "LOCAL-001")
        notes = {}
        self.build_all(after=lambda task, answer: notes.__setitem__(task, answer.get("note") or ""))
        said = "3 of the 4 entries in build.heavy_tests could not be read, so they leave nothing out"
        self.assertIn(said, notes["T02"])
        self.assertIn("correct it in .factory/config.json", notes["T02"])
        self.assertNotIn(said, notes["T04"] + notes["T05"], "said once")
        self.assertEqual(self.heavy_runs(), 1, "the entry that can be read still leaves the heavy test out")
        self.assertIn(said, " ".join(self.time_lines()))

    def test_a_setting_that_is_not_a_list_leaves_nothing_out_and_says_so(self):
        self.config(build={"heavy_tests": HEAVY})
        self.ready()
        self.ok("start", "LOCAL-001")
        self.put(self.work, {"tests/test_invite.py": RED_TEST})
        self.ok("red", "LOCAL-001", "T01")
        self.put(self.work, {"app/invite.py": IMPL})
        note = self.ok("green", "LOCAL-001", "T02")["note"]
        self.assertIn("build.heavy_tests in .factory/config.json is not a list, so no test is left out of a checkpoint run", note)
        self.assertEqual(self.heavy_runs(), 2)
        self.assertEqual(self.task("T02")["test_run"]["command"], TEST_CMD)

    def test_a_test_command_mach_cannot_read_runs_the_whole_suite_and_the_time_lines_say_why_once(self):
        self.config(build={"heavy_tests": [GUARDED], "commands": {"test": f"{PY} run_suite.py"}})
        self.ready()
        self.ok("start", "LOCAL-001")
        self.build_all()
        self.assertEqual(self.heavy_runs(), 4, "every checkpoint ran the whole suite, as before")
        self.assertIn("MACH cannot tell which test runner the test command", self.heavy()["not_left_out"])
        why = [line for line in self.time_lines() if line.startswith("The heavy tests were not left out of checkpoint runs")]
        self.assertEqual(len(why), 1)
        self.assertIn("set build.commands.test_checkpoint in .factory/config.json", why[0])

    def test_the_project_s_lighter_command_runs_at_checkpoints(self):
        light = f"{PY} run_suite.py --light"
        self.config(build={"heavy_tests": [GUARDED], "commands": {"test": f"{PY} run_suite.py", "test_checkpoint": light}})
        self.ready()
        self.ok("start", "LOCAL-001")
        self.build_all()
        self.assertEqual([self.task(t)["test_run"]["command"] for t in ("T02", "T04", "T05")], [light] * 3)
        self.assertEqual(self.heavy_runs(), 1)
        self.ok("finish", "LOCAL-001")
        self.assertEqual((self.heavy_runs(), self.report()["tests"]["command"]), (2, f"{PY} run_suite.py"))
        self.assertNotIn("not_left_out", self.heavy())

    def test_the_lighter_command_is_not_used_when_a_task_touched_what_the_heavy_tests_guard(self):
        self.config(build={"heavy_tests": [GUARDED], "commands": {"test": f"{PY} run_suite.py", "test_checkpoint": f"{PY} run_suite.py --light"}})
        self.ready(plan=PLAN_MAKEFILE)
        self.ok("start", "LOCAL-001")
        self.build_all(self.steps("Makefile", MAKEFILE_DONE))
        self.assertEqual(self.task("T05")["test_run"]["command"], f"{PY} run_suite.py")
        self.assertEqual(self.heavy_runs(), 2)


class OtherRunnersTest(HeavyBase):
    """The runner's own command line leaves the heavy files out: pytest, vitest and jest, played by the stand-in."""

    def build_with(self, name, command):
        runner_standin(self.bin, name)
        self.config(build={"heavy_tests": [GUARDED], "commands": {"test": command}})
        self.ready()
        self.ok("start", "LOCAL-001")
        self.build_all()
        self.ok("finish", "LOCAL-001")
        self.assertEqual(self.heavy_runs(), 2, "the baseline and the finish; no checkpoint")
        self.assertEqual(self.heavy()["left_out_runs"], 3)
        def focused(call):
            return any(arg.split("::")[0].endswith(".py") and not arg.startswith("-") and call[index] != "--exclude" for index, arg in enumerate(call[1:]))
        return [call for call in runner_calls(self.bin) if not focused(call)]

    def test_pytest_ignores_each_heavy_file_at_a_checkpoint(self):
        command = f"{self.bin / 'pytest'} -q"
        whole = self.build_with("pytest", command)
        light = [call for call in whole if f"--ignore={HEAVY}" in call]
        self.assertEqual(len(light), 3)
        self.assertEqual(self.task("T02")["test_run"]["command"], f"{command} --ignore={HEAVY}")
        self.assertTrue(all(not any(arg.startswith("--junitxml") for arg in call) for call in light), "no report at a checkpoint")

    def test_vitest_excludes_each_heavy_file_at_a_checkpoint(self):
        command = f"{self.bin / 'vitest'} run"
        whole = self.build_with("vitest", command)
        self.assertEqual(sum(1 for call in whole if call[-2:] == ["--exclude", HEAVY]), 3)
        self.assertEqual(self.task("T04")["test_run"]["command"], f"{command} --exclude {HEAVY}")

    def test_jest_ignores_each_heavy_file_by_pattern_and_keeps_its_default(self):
        command = str(self.bin / "jest")
        self.build_with("jest", command)
        self.assertEqual(self.task("T05")["test_run"]["command"],
                         f"{command} --testPathIgnorePatterns=/node_modules/ '--testPathIgnorePatterns=/tests/test_tooling\\.py$'")

    def test_gradle_cannot_leave_files_out_so_the_checkpoints_run_everything(self):
        runner_standin(self.bin, "gradle")
        self.config(build={"heavy_tests": [GUARDED], "commands": {"test": f"{self.bin / 'gradle'} test"}})
        self.ready()
        self.ok("start", "LOCAL-001")
        self.build_all()
        self.assertEqual(self.heavy_runs(), 4)
        self.assertIn("Gradle cannot leave test files out by name on its command line", self.heavy()["not_left_out"])


class CommandShapeTest(unittest.TestCase):
    """How the station leaves files out for each form of test command, read from the command and the project's files."""

    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.work = Path(self.tmp.name)

    def light(self, command, files=None):
        for name, text in (files or {}).items():
            (self.work / name).parent.mkdir(parents=True, exist_ok=True)
            (self.work / name).write_text(text)
        cell = FakeCell(self.work, state={"test_cmd": command})
        return build.checkpoint_command(cell, ["scripts/a.test.ts"])

    def test_package_scripts_pass_the_options_on(self):
        vitest = {"package.json": json.dumps({"scripts": {"test": "vitest run"}})}
        self.assertEqual(self.light("npm test", vitest), ("npm test -- --exclude scripts/a.test.ts", ""))
        self.assertEqual(self.light("pnpm test", vitest), ("pnpm test --exclude scripts/a.test.ts", ""))
        self.assertEqual(self.light("yarn test", vitest), ("yarn test --exclude scripts/a.test.ts", ""))
        self.assertEqual(self.light("npx vitest run"), ("npx vitest run --exclude scripts/a.test.ts", ""))
        self.assertEqual(self.light("pnpm exec vitest run"), ("pnpm exec vitest run --exclude scripts/a.test.ts", ""))

    def test_a_package_script_mach_cannot_read_is_not_changed(self):
        command, why = self.light("npm test", {"package.json": json.dumps({"scripts": {"test": "tsc && vitest run"}})})
        self.assertIsNone(command)
        self.assertIn("MACH cannot tell which test runner the test command (npm test) runs", why)

    def test_jest_keeps_the_project_s_own_patterns_and_never_replaces_a_config_s(self):
        own = {"package.json": json.dumps({"scripts": {"test": "jest"}, "jest": {"testPathIgnorePatterns": ["/node_modules/", "/e2e/"]}})}
        self.assertEqual(self.light("npm test", own)[0], "npm test -- --testPathIgnorePatterns=/node_modules/ --testPathIgnorePatterns=/e2e/ "
                                                          "'--testPathIgnorePatterns=/scripts/a\\.test\\.ts$'")
        command, why = self.light("npx jest", {"jest.config.js": "module.exports = { testPathIgnorePatterns: ['/x/'] };\n"})
        self.assertIsNone(command)
        self.assertIn("jest.config sets testPathIgnorePatterns", why)

    def test_runners_that_cannot_leave_files_out_say_so(self):
        for command, runner in (("./gradlew test", "Gradle"), ("mvn -q test", "Maven"), ("go test ./...", "go test"), ("cargo test", "cargo test")):
            self.assertEqual(self.light(command), (None, f"{runner} cannot leave test files out by name on its command line"))

    def test_globs(self):
        cases = [("scripts/**/*.test.ts", "scripts/a.test.ts", True), ("scripts/**/*.test.ts", "scripts/x/y/a.test.ts", True),
                 ("scripts/*.test.ts", "scripts/x/a.test.ts", False), ("scripts/", "scripts/x/a.py", True), ("Makefile", "Makefile", True),
                 ("Makefile", "sub/Makefile", False), ("**/Makefile", "sub/Makefile", True), ("tests/test_[ab].py", "tests/test_b.py", True),
                 ("./tests/*.py", "tests/a.py", True)]
        for glob, name, expected in cases:
            self.assertEqual(build.matches_any(name, [glob]), expected, (glob, name))


class FakeCell:
    """Enough of a Cell to read a command's shape: a folder, the settings, and a state."""
    lane = None

    def __init__(self, work, config=None, state=None):
        self.work = self.project = self.root = Path(work)
        self.config = config or {}
        self.state = state if state is not None else {}

    def section(self, name):
        value = self.config.get(name)
        return value if isinstance(value, dict) else {}


class LaneTest(test_build_lanes.LaneBase):
    settings = {"build": {"heavy_tests": [GUARDED]}}

    @property
    def heavy_log(self):
        return Path(self.tmp.name).resolve() / "heavy.log"

    def sample_project(self):
        super().sample_project()
        self.put(self.project, {HEAVY: heavy_test(self.heavy_log)})
        self.commit_main()

    def runs(self):
        return len(self.heavy_log.read_text().splitlines()) if self.heavy_log.is_file() else 0

    def test_a_lane_s_last_step_leaves_the_heavy_tests_out_and_the_join_runs_them(self):
        self.ready_lanes()
        self.ok("start", test_build_lanes.TICKET)
        self.assertEqual(self.runs(), 1)
        self.open_lanes()
        self.build_lane("L1", test_build_lanes.L1)
        self.build_lane("L2", test_build_lanes.L2)
        for name in ("L1", "L2"):
            last = self.lane_state(name)["tasks"][-1]
            self.assertEqual(last["test_run"]["scope"], "whole suite", f"{name}'s last step")
            checkpoints = self.lane_state(name)["whole_suite"]["heavy"]["checkpoints"]
            self.assertEqual([(c["lane"], c["left_out"], c["included"]) for c in checkpoints], [(name, [HEAVY], [])])
        self.assertEqual(self.runs(), 1, "no lane's checkpoint ran the heavy test")
        self.ok("join", test_build_lanes.TICKET)
        self.assertEqual(self.runs(), 2, "the join runs everything")
        heavy = self.state()["whole_suite"]["heavy"]
        self.assertEqual(heavy["left_out_runs"], 2, "each lane's checkpoint, added at the join")
        self.assertEqual(sorted(c["lane"] for c in heavy["checkpoints"]), ["L1", "L2"])


class WhereItCountsTest(HeavyBase):
    """Verification and the merge station's re-test run the test command itself, heavy tests included."""

    def test_verification_and_the_merge_re_test_run_the_whole_suite(self):
        self.config(build={"heavy_tests": [GUARDED]})
        self.ready()
        self.ok("start", "LOCAL-001")
        self.build_all()
        self.ok("finish", "LOCAL-001")
        self.assertEqual(self.heavy_runs(), 2)
        checked = verify.Cell(self.project, "LOCAL-001")
        command = verify.test_command(checked)
        self.assertEqual(command, TEST_CMD)
        head = git(self.work, "rev-parse", "HEAD").stdout.strip()
        self.assertEqual(verify.reused_suite(checked, command, head)["reused"]["from"], "build finish",
                         "what verification may reuse is the finish's run of the whole suite")
        checked.evidence.mkdir(parents=True, exist_ok=True)
        ran = verify.run_logged(checked, command, checked.evidence / "test-suite.log")
        self.assertEqual((ran["command"], ran["passed"], self.heavy_runs()), (TEST_CMD, True, 3))
        merged = merge.run_suite(merge.Cell(self.project, "LOCAL-001"))
        self.assertEqual((merged["command"], merged["passed"], self.heavy_runs()), (TEST_CMD, True, 4))


class QualifyTest(QualifyBase):
    def test_release_qualification_runs_the_whole_suite_with_heavy_tests_set(self):
        self.built()
        (self.eng / "ok.txt").unlink()
        git(self.eng, "commit", "-q", "-am", "break the suite")
        self.configure(integration_command=f"{sys.executable} check.py")
        config = json.loads((self.eng / ".factory/config.json").read_text())
        config["build"] = {"heavy_tests": ["check.py"], "commands": {"test_checkpoint": f"{sys.executable} -c 'pass'"}}
        (self.eng / ".factory/config.json").write_text(json.dumps(config))
        self.scan(self.head())
        result = self.release("qualify", "SLICE-001")
        self.assertEqual(result["outcome"], "blocked", "the heavy check ran and failed; no lighter command took its place")
        self.assertIn("suite", result["unresolved_blockers"])


if __name__ == "__main__":
    unittest.main()
