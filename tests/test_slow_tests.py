"""Tests for MACH 0.50.0's record of slow test files: each whole run the build station makes keeps how long each test file took, read
from the runner's own report (never from another run), the ticket's time lines and `/mach doctor` name the files that take most of a
whole run, the doctor suggests build.heavy_tests (and never sets it), the cleanup station carries the record into runs.jsonl, and the
observe station proposes a ticket to make the same slow files cheaper when they recur across finished tickets.

The builds are real ones (test_heavy_tests.HeavyBase); pytest, vitest, jest, Gradle and Maven are played by its stand-in runner, and Go
is the real `go test` where it is installed.
"""

import io
import json
import os
import re
import shutil
import sys
import tempfile
import time
import unittest
from contextlib import redirect_stderr, redirect_stdout
from pathlib import Path
from unittest import mock

ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT / "tests"))
sys.path.insert(0, str(ROOT / "skills" / "run" / "scripts"))
sys.path.insert(0, str(ROOT / "skills" / "observe" / "scripts"))
sys.path.insert(0, str(ROOT / "skills" / "cleanup" / "scripts"))
from test_heavy_tests import HEAVY, PY, HeavyBase, runner_calls, runner_standin  # noqa: E402
from test_cleanup import Base as CleanupBase  # noqa: E402
from test_build import TEST_CMD, git  # noqa: E402
import doctor  # noqa: E402
import observe  # noqa: E402
import cleanup  # noqa: E402
import timing  # noqa: E402

TEST_FILES = {"tests/test_base.py", "tests/test_invite.py", "tests/test_scenarios.py", HEAVY}
SHARE_RE = re.compile(r"`tests/test_tooling\.py`: [0-9.]+ s of [0-9.]+ s")


class RunnerReportTest(HeavyBase):
    def started_with(self, name, command, heavy=False):
        """Started with the stand-in as the test command. With `heavy`, the checkpoints leave the heavy test out, so the finish runs the
        whole suite itself rather than reuse the last task's run."""
        runner_standin(self.bin, name)
        self.config(build={"commands": {"test": command}, **({"heavy_tests": [HEAVY]} if heavy else {})})
        self.ready()
        self.ok("start", "LOCAL-001")
        return self.state()["whole_suite"].get("slowest")

    def finished(self):
        self.build_all()
        self.ok("finish", "LOCAL-001")
        return self.report()["tests"]

    def assert_slowest_first(self, slowest, runner, heavy=HEAVY):
        self.assertEqual(slowest["runner"], runner)
        self.assertEqual(slowest["files"][0]["file"], heavy, "the heavy test sleeps: it is the slowest file")
        self.assertGreaterEqual(slowest["files"][0]["seconds"], 0.3)
        self.assertGreater(slowest["seconds"], 0)
        self.assertLessEqual(len(slowest["files"]), 10)

    def test_unittest_gives_nothing_per_file_so_nothing_is_recorded_or_said(self):
        self.ready()
        self.ok("start", "LOCAL-001")
        self.assertNotIn("slowest", self.state()["whole_suite"])
        tests = self.finished()
        self.assertNotIn("slowest", tests)
        self.assertNotIn("slowest", self.state()["whole_suite"])
        self.assertFalse([line for line in timing.facts(self.cellroot)["lines"] if "Slowest" in line])
        self.assertEqual(doctor.check_slow_tests(self.project, {}), [], "no row when nothing was recorded")

    def test_pytest_s_junit_report_names_each_file_s_time(self):
        command = f"{self.bin / 'pytest'} -q"
        self.assert_slowest_first(self.started_with("pytest", command, heavy=True), "pytest")
        self.assertEqual(self.state()["baseline_run"]["command"], command, "the report option is not part of the recorded command")
        tests = self.finished()
        self.assertEqual(tests["command"], command)
        self.assert_slowest_first(tests["slowest"], "pytest")
        self.assertEqual({item["file"] for item in tests["slowest"]["files"]}, TEST_FILES, "each test file's time in the last whole run")
        report = self.cellroot / "suite-report.xml"
        whole = [call for call in runner_calls(self.bin) if f"--junitxml={report}" in call]
        self.assertTrue(whole, "the report is written to the ticket's own folder")
        log = (self.cellroot / "build-suite.log").read_text()
        self.assertNotIn("generated xml file", log, "what the run printed is what it printed without the report")
        self.assertIn("Ran 1 test", log)
        line = next(line for line in timing.facts(self.cellroot)["lines"] if line.startswith("Slowest test files in the last whole run: "))
        self.assertRegex(line, SHARE_RE)
        self.assertNotIn("—", line)

    def test_vitest_s_json_report_names_each_file_s_time(self):
        command = f"{self.bin / 'vitest'} run"
        self.assert_slowest_first(self.started_with("vitest", command, heavy=True), "vitest")
        tests = self.finished()
        self.assertEqual(tests["command"], command)
        self.assertEqual({item["file"] for item in tests["slowest"]["files"]}, TEST_FILES)
        self.assertIn(["vitest", "run", "--reporter=default", "--reporter=json", f"--outputFile.json={self.cellroot / 'suite-report.json'}"],
                      runner_calls(self.bin))
        self.assertNotIn("JSON report written to", (self.cellroot / "build-suite.log").read_text())

    def test_vitest_with_its_own_reporters_is_left_as_it_is(self):
        runner_standin(self.bin, "vitest")
        self.put(self.project, {"vitest.config.ts": "export default { test: { reporters: ['verbose'] } };\n"})
        self.commit_main()
        self.config(build={"commands": {"test": f"{self.bin / 'vitest'} run"}})
        self.ready()
        self.ok("start", "LOCAL-001")
        self.assertNotIn("slowest", self.state()["whole_suite"])
        self.assertTrue(all(not any(arg.startswith("--reporter") for arg in call) for call in runner_calls(self.bin)))

    def test_jest_s_json_report_names_each_file_s_time(self):
        command = str(self.bin / "jest")
        self.assert_slowest_first(self.started_with("jest", command, heavy=True), "jest")
        tests = self.finished()
        self.assertEqual(tests["command"], command)
        self.assertIn(["jest", "--json", f"--outputFile={self.cellroot / 'suite-report.json'}"], runner_calls(self.bin))
        self.assertNotIn("Test results written to", (self.cellroot / "build-suite.log").read_text())

    def test_a_report_that_cannot_be_read_is_skipped_and_the_run_counts(self):
        (self.bin).mkdir(parents=True, exist_ok=True)
        (self.bin / "broken-report").write_text("")
        self.assertIsNone(self.started_with("jest", str(self.bin / "jest")))
        self.assertTrue(self.state()["baseline_run"]["passed"])
        self.assertEqual(self.state()["whole_suite"]["runs"], 1)

    def test_gradle_s_own_xml_reports_written_in_this_run(self):
        self.put(self.project, {"src/test/java/com/example/TestTooling.java": "package com.example;\n\nclass TestTooling {}\n"})
        self.commit_main()
        runner_standin(self.bin, "gradle")
        self.config(build={"commands": {"test": f"{self.bin / 'gradle'} test"}})
        self.ready()
        stale = self.work / "build/test-results/test/TEST-com.example.Stale.xml"
        stale.parent.mkdir(parents=True, exist_ok=True)
        stale.write_text('<testsuite name="com.example.Stale" time="99.0"></testsuite>')
        os.utime(stale, (time.time() - 86400, time.time() - 86400))
        self.ok("start", "LOCAL-001")
        slowest = self.state()["whole_suite"]["slowest"]
        self.assert_slowest_first(slowest, "gradle", heavy="src/test/java/com/example/TestTooling.java")
        names = {item["file"] for item in slowest["files"]}
        self.assertIn("com.example.TestBase", names, "a class with no source file here is named by its class")
        self.assertNotIn("com.example.Stale", names, "a report from before this run is not read")
        self.assertEqual(self.state()["baseline_run"]["command"], f"{self.bin / 'gradle'} test", "nothing is added to Gradle's command")

    def test_maven_s_surefire_reports(self):
        slowest = self.started_with("mvn", f"{self.bin / 'mvn'} -q test")
        self.assertEqual(slowest["runner"], "maven")
        self.assertEqual(slowest["files"][0]["file"], "com.example.TestTooling")

    @unittest.skipUnless(shutil.which("go"), "go is not installed here")
    def test_go_test_s_own_lines_give_each_package_s_time(self):
        self.put(self.project, {"go.mod": "module example.com/sample\n\ngo 1.18\n",
                                "store/store_test.go": 'package store\n\nimport (\n\t"testing"\n\t"time"\n)\n\nfunc TestSlow(t *testing.T) { time.Sleep(300 * time.Millisecond) }\n',
                                "quick/quick_test.go": 'package quick\n\nimport "testing"\n\nfunc TestQuick(t *testing.T) {}\n'})
        self.commit_main()
        self.config(build={"commands": {"test": "go test ./..."}})
        self.ready()
        self.ok("start", "LOCAL-001")
        slowest = self.state()["whole_suite"]["slowest"]
        self.assertEqual((slowest["runner"], slowest["files"][0]["file"]), ("go", "store"))
        self.assertGreaterEqual(slowest["files"][0]["seconds"], 0.3)
        self.assertIn("quick", {item["file"] for item in slowest["files"]})

    def test_the_heavy_tier_s_time_where_it_ran_comes_from_the_report(self):
        runner_standin(self.bin, "pytest")
        self.config(build={"heavy_tests": [HEAVY], "commands": {"test": f"{self.bin / 'pytest'} -q"}})
        self.ready()
        self.ok("start", "LOCAL-001")
        self.finished()
        heavy = self.heavy()
        self.assertGreaterEqual(heavy["last_seconds"], 0.3)
        self.assertGreater(heavy["last_run_seconds"], heavy["last_seconds"])
        line = next(line for line in timing.facts(self.cellroot)["lines"] if line.startswith("Heavy tests"))
        self.assertIn("3 checkpoint runs left them out; where they ran, they took", line)


class DoctorTest(HeavyBase):
    def test_the_doctor_lists_the_slowest_files_from_real_builds_and_suggests_the_heavy_tier(self):
        runner_standin(self.bin, "pytest")
        self.config(build={"commands": {"test": f"{self.bin / 'pytest'} -q"}})
        self.ready()
        self.ok("start", "LOCAL-001")
        config = json.loads((self.project / ".factory/config.json").read_text())
        rows = doctor.check_slow_tests(self.project, config)
        self.assertEqual([row["id"] for row in rows], ["tests.slow"])
        self.assertRegex(rows[0]["detail"], SHARE_RE)
        self.assertIn("From the last whole run of 1 ticket", rows[0]["detail"])
        if rows[0]["status"] == "warn":
            self.assertIn('"heavy_tests": ["tests/test_tooling.py"', rows[0]["fix"])


class DoctorRecordsTest(unittest.TestCase):
    """The doctor reads build.json, build-report.json and runs.jsonl as the stations wrote them."""

    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.project = Path(tmp.name).resolve() / "project"
        self.project.mkdir()

    def write(self, name, data):
        path = self.project / name
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(data if isinstance(data, str) else json.dumps(data))

    def records(self):
        slow = {"seconds": 61, "files": [{"file": "scripts/working-copy.test.ts", "seconds": 14}, {"file": "scripts/lint.test.ts", "seconds": 12},
                                         {"file": "scripts/format.test.ts", "seconds": 8}, {"file": "src/a.test.ts", "seconds": 1}]}
        self.write(".factory/worktrees/LOCAL-002/build.json", {"whole_suite": {"slowest": {"at": "2026-12-02T10:00:00+00:00", **slow}}})
        self.write(".factory/worktrees/LOCAL-003/build-report.json", {"finished_at": "2026-12-03T10:00:00+00:00", "tests": {"slowest": slow}})
        self.write(".factory/archive/runs.jsonl", json.dumps({"ticket_id": "LOCAL-001", "closed_at": "2026-12-01T10:00:00+00:00", "slow_tests": slow}) + "\n")

    def test_the_slowest_files_and_their_share_and_the_exact_setting_to_write(self):
        self.records()
        config = {"build": {"suite": "checkpoints"}}
        before = json.dumps(config)
        rows = doctor.check_slow_tests(self.project, config)
        self.assertEqual(len(rows), 1)
        row = rows[0]
        self.assertEqual(row["status"], "warn")
        self.assertIn("From the last whole run of 3 tickets", row["detail"])
        self.assertIn("`scripts/working-copy.test.ts`: 14 s of 61 s (23%, in 3 of 3 runs)", row["detail"])
        self.assertIn('{"build": {"heavy_tests": ["scripts/working-copy.test.ts", "scripts/lint.test.ts", "scripts/format.test.ts"]}}', row["fix"])
        self.assertIn("MACH never changes this setting itself.", row["fix"])
        self.assertEqual(json.dumps(config), before)
        self.assertNotIn("—", row["detail"] + row["fix"])

    def test_files_already_listed_are_not_suggested_again(self):
        self.records()
        rows = doctor.check_slow_tests(self.project, {"build": {"heavy_tests": ["scripts/*.test.ts"]}})
        self.assertEqual(rows[0]["status"], "ok")
        self.assertIn("`scripts/working-copy.test.ts`: 14 s of 61 s", rows[0]["detail"])

    def test_the_doctor_never_writes_the_setting_even_with_fix(self):
        self.records()
        self.write(".factory/config.json", json.dumps({"build": {"suite": "checkpoints"}}))
        before = (self.project / ".factory/config.json").read_bytes()
        git(self.project, "init", "-q")
        only_git = self.project.parent / "bin"
        only_git.mkdir()
        (only_git / "git").symlink_to(shutil.which("git"))
        with mock.patch.dict(os.environ, {"PATH": str(only_git), "HOME": str(self.project), "GIT_CONFIG_NOSYSTEM": "1"}):
            with redirect_stdout(io.StringIO()) as out, redirect_stderr(io.StringIO()):
                doctor.main(["--fix", "--json", "--no-models"], project=self.project)
        shown = json.loads(out.getvalue())
        self.assertEqual([row["status"] for row in shown["checks"] if row["id"] == "tests.slow"], ["warn"])
        self.assertEqual((self.project / ".factory/config.json").read_bytes(), before)


class TimeLinesTest(unittest.TestCase):
    def test_the_few_files_that_take_most_of_a_whole_run_in_the_request_s_form(self):
        with tempfile.TemporaryDirectory() as folder:
            root = Path(folder)
            slow = {"seconds": 61, "runner": "vitest", "files": [{"file": "scripts/working-copy.test.ts", "seconds": 14},
                                                                  {"file": "scripts/lint.test.ts", "seconds": 12},
                                                                  {"file": "scripts/format.test.ts", "seconds": 8},
                                                                  {"file": "src/a.test.ts", "seconds": 1}]}
            (root / "build.json").write_text(json.dumps({"whole_suite": {"runs": 2, "seconds_total": 100, "slowest": slow}}))
            lines = timing.facts(root)["lines"]
        self.assertIn("Slowest test files in the last whole run: `scripts/working-copy.test.ts`: 14 s of 61 s; `scripts/lint.test.ts`: 12 s of "
                      "61 s; `scripts/format.test.ts`: 8 s of 61 s.", lines)


class CleanupRecordTest(HeavyBase, CleanupBase):
    def test_the_run_record_carries_the_last_whole_run_s_slowest_files(self):
        runner_standin(self.bin, "pytest")
        self.config(build={"commands": {"test": f"{self.bin / 'pytest'} -q"}})
        self.ready()
        self.ok("start", "LOCAL-001")
        self.build_all()
        self.ok("finish", "LOCAL-001")
        self.merge()
        self.set_cell(stage="approved")
        self.c_ok("run", "LOCAL-001")
        record = self.records()[-1]
        self.assertEqual(record["slow_tests"]["files"][0]["file"], HEAVY)
        self.assertEqual({item["file"] for item in record["slow_tests"]["files"]}, TEST_FILES)


def run_record(ticket, day, slow=None):
    record = {"ticket_id": ticket, "outcome": "merged", "rounds": 1, "first_pass": True, "deviations": [], "blockers": [], "verify_findings": [],
              "tests_seen_failing_first": 0, "tests_passing_on_first_run": 0, "closed_at": f"2026-11-{day:02d}T12:00:00+00:00", "archive": None}
    if slow:
        record["slow_tests"] = slow
    return record


SLOW = {"seconds": 61, "files": [{"file": "scripts/working-copy.test.ts", "seconds": 14}, {"file": "src/a.test.ts", "seconds": 2}]}
SLOW_PROPOSAL = ("### slow tests: the working-copy check\n- **Target:** `scripts/working-copy.test.ts`\n"
                 "- **Evidence:** T-1, T-2 and T-3 each spent about 14 s of 61 s in it.\n"
                 "- **Change:** Run the three project commands once for the file, not once in each test.\n"
                 "- **Expected effect:** a whole run takes about 10 s less.")
RULE_PROPOSAL = ("### Deadline on every handler\n- **Target:** `REVIEW.md`\n- **Evidence:** T-1 and T-2 were both blocked for it.\n"
                 "- **Change:** Add under Blockers:\n  ```\n  Every handler sets a deadline.\n  ```\n- **Expected effect:** first_pass_rate should rise.")


def observation(*proposals):
    parts = {"Analyzed data": "6 tickets, T-1 to T-6.", "Patterns": "### slow tests: scripts/working-copy.test.ts\nIn T-1, T-2 and T-3.",
             "Proposed changes": "\n\n".join(proposals) if proposals else "- None.", "Not proposed": "- None."}
    return "# MACH observation report\n\n" + "\n\n".join(f"## {name}\n{body}" for name, body in parts.items()) + "\n"


class ObserveTest(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.project = Path(tmp.name).resolve() / "sample"
        (self.project / ".factory/archive").mkdir(parents=True)
        records = [run_record(f"T-{n}", n, SLOW if n <= 3 else None) for n in range(1, 7)]
        (self.project / observe.RUNS).write_text("\n".join(json.dumps(record) for record in records) + "\n")

    def call(self, *argv):
        out, err = io.StringIO(), io.StringIO()
        with redirect_stdout(out), redirect_stderr(err):
            code = observe.main(["--project", str(self.project), *argv])
        return code, out.getvalue(), err.getvalue()

    def file_report(self, text):
        path = self.project / observe.OBSERVATIONS / "draft.md"
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(text)
        return self.call("report", "--file", str(path))

    def test_the_same_slow_file_across_finished_tickets_is_evidence(self):
        code, out, err = self.call("collect")
        self.assertEqual(code, 0, err)
        slow = json.loads(out)["slow_tests"]
        self.assertEqual(slow, [{"file": "scripts/working-copy.test.ts", "tickets": ["T-1", "T-2", "T-3"], "average_seconds": 14.0,
                                 "average_share": 0.23, "share_of_tickets": 0.5,
                                 "examples": ["T-1: 14 s of 61 s", "T-2: 14 s of 61 s", "T-3: 14 s of 61 s"]}])

    def test_a_slow_tests_proposal_is_filed_as_its_own_ticket_without_the_tuning_label(self):
        self.call("collect")
        code, out, err = self.file_report(observation(RULE_PROPOSAL, SLOW_PROPOSAL))
        self.assertEqual(code, 0, err)
        code, out, err = self.call("file-ticket")
        self.assertEqual(code, 0, err)
        filed = json.loads(out)
        self.assertEqual((filed["status"], filed["label"], filed["targets"]), ("FILED", "factory-tuning", ["REVIEW.md"]))
        slow_ticket = filed["slow_tests"]["ticket_id"]
        self.assertEqual(filed["slow_tests"]["files"], ["scripts/working-copy.test.ts"])
        text = (self.project / ".factory/tickets" / f"{slow_ticket}.md").read_text()
        self.assertNotIn("factory-tuning", text)
        self.assertIn("Make the test files below cheaper to run.", text)
        self.assertIn("T-1, T-2 and T-3 each spent about 14 s of 61 s in it.", text)
        self.assertIn("Do not delete a test, skip it, or weaken what it checks.", text)
        self.assertNotIn("—", text)
        again = json.loads(self.call("file-ticket")[1])
        self.assertEqual(again["status"], "ALREADY_FILED")
        self.assertEqual(len(list((self.project / ".factory/tickets").glob("*.md"))), 2)

    def test_a_report_with_only_a_slow_tests_proposal_files_one_ticket(self):
        self.call("collect")
        self.assertEqual(self.file_report(observation(SLOW_PROPOSAL))[0], 0)
        filed = json.loads(self.call("file-ticket")[1])
        self.assertEqual((filed["status"], filed["label"], filed["changes"]), ("FILED", None, 1))
        self.assertEqual(len(list((self.project / ".factory/tickets").glob("*.md"))), 1)

    def test_a_slow_tests_proposal_must_name_a_listed_file_and_its_tickets(self):
        self.call("collect")
        code, _, err = self.file_report(observation(SLOW_PROPOSAL.replace("scripts/working-copy.test.ts", "src/a.test.ts")))
        self.assertEqual(code, 1)
        self.assertIn("which is not a test file listed under slow_tests", err)
        code, _, err = self.file_report(observation(SLOW_PROPOSAL.replace("T-1, T-2 and T-3", "T-4 and T-5")))
        self.assertEqual(code, 1)
        self.assertIn("needs at least 2 of the tickets slow_tests lists", err)


if __name__ == "__main__":
    unittest.main()
