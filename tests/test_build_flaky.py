"""Tests for suspected flaky tests in the build station: a whole-suite run that must pass and fails only in tests outside the
ticket's changes is run once more; a pass then is recorded as suspected flaky, a second failure is a real one, and a failure in
the ticket's own tests is never run again.

The flaky test is committed on main before the ticket is groomed, so it is not the ticket's. It fails while a flag file exists
(removing the flag as it fails, so it passes on the next run, or keeping it, so it fails every time), and counts every run.
"""

import json
import sys
import types
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT / "skills" / "build" / "scripts"))
sys.path.insert(0, str(ROOT / "skills" / "intent" / "scripts"))
sys.path.insert(0, str(ROOT / "tests"))
import build  # noqa: E402
import test_build  # noqa: E402
from test_build import IMPL, RED_TEST, git  # noqa: E402

TICKET = "LOCAL-001"
FLAKY = """import os
import unittest

ONCE, ALWAYS, COUNT = {once!r}, {always!r}, {count!r}


class F(unittest.TestCase):
    def test_sometimes(self):
        with open(COUNT, "a") as handle:
            handle.write("x")
        if os.path.exists(ALWAYS):
            self.fail("the clock moved")
        if os.path.exists(ONCE):
            os.remove(ONCE)
            self.fail("the clock moved")
"""


class FlakyTest(test_build.Base):
    def setUp(self):
        super().setUp()
        flags = Path(self.tmp.name).resolve() / "flags"
        flags.mkdir()
        self.once, self.always, self.count = flags / "once", flags / "always", flags / "count"
        self.put(self.project, {"tests/test_flaky.py": FLAKY.format(once=str(self.once), always=str(self.always), count=str(self.count))})
        self.commit_main()
        self.ready()
        self.ok("start", TICKET)
        self.put(self.work, {"tests/test_invite.py": RED_TEST})
        self.ok("red", TICKET, "T01")
        self.count.write_text("")

    def runs(self):
        return len(self.count.read_text())

    def test_a_failure_outside_the_ticket_that_passes_when_run_again_is_recorded_as_suspected_flaky(self):
        self.once.write_text("")
        self.put(self.work, {"app/invite.py": IMPL})
        done = self.ok("green", TICKET, "T02")
        self.assertEqual(done["status"], "DONE")
        self.assertIn("recorded as suspected flaky", done["note"])
        self.assertIn("test_flaky", done["note"])
        self.assertEqual(self.runs(), 2)
        entry = self.state()["suspected_flaky"][0]
        self.assertEqual((entry["step"], entry["task"], entry["first_run"]["passed"], entry["second_run"]["passed"]), ("green", "T02", False, True))
        self.assertEqual([item["file"] for item in entry["tests"]], ["tests/test_flaky.py"])
        self.assertIn("test_sometimes", entry["tests"][0]["name"])
        self.assertIn("the clock moved", entry["first_run"]["output_tail"])
        self.assertEqual(entry["command"], test_build.TEST_CMD)
        self.assertNotIn("—", done["note"])

    def test_the_build_report_carries_it_for_the_reviewers_and_the_merge_station(self):
        self.once.write_text("")
        self.put(self.work, {"app/invite.py": IMPL})
        self.ok("green", TICKET, "T02")
        self.put(self.work, {"tests/test_scenarios.py": test_build.SCENARIO_TEST})
        self.ok("red", TICKET, "T03")
        self.put(self.work, {"app/invite.py": test_build.IMPL2})
        self.ok("green", TICKET, "T04")
        self.put(self.work, {"README.md": "# Sample\n\nAdmins can invite teammates.\n"})
        self.ok("done", TICKET, "T05")
        built = self.ok("finish", TICKET)
        self.assertEqual(len(built["suspected_flaky"]), 1)
        report = json.loads((self.cellroot / "build-report.json").read_text())
        self.assertEqual([(entry["step"], entry["task"]) for entry in report["suspected_flaky"]], [("green", "T02")])
        self.assertEqual(report["suspected_flaky"][0]["tests"][0]["file"], "tests/test_flaky.py")

    def test_a_second_failure_is_a_real_failure(self):
        self.always.write_text("")
        self.put(self.work, {"app/invite.py": IMPL})
        refusal = self.refused("green", TICKET, "T02")
        self.assertIn("the suite does not pass yet", refusal)
        self.assertIn("was run once more; it failed again, so it is a real failure", refusal)
        self.assertEqual(self.runs(), 2)
        self.assertNotIn("suspected_flaky", self.state())

    def test_a_failure_in_the_tickets_own_tests_is_never_run_again(self):
        self.once.write_text("")
        self.put(self.work, {"app/invite.py": "def invite(email):\n    return 'not sent'\n"})
        refusal = self.refused("green", TICKET, "T02")
        self.assertIn("the suite does not pass yet", refusal)
        self.assertEqual(self.runs(), 1, "the ticket's own test failed too, so the suite ran once")
        self.assertNotIn("run once more", refusal)
        self.assertNotIn("suspected_flaky", self.state())

    def test_a_flaky_test_file_the_ticket_changed_is_its_own(self):
        cell = build.Cell(self.project, TICKET)
        self.assertTrue(build.outside_ticket(cell, [{"name": "x", "file": "tests/test_flaky.py"}]))
        self.assertFalse(build.outside_ticket(cell, [{"name": "x", "file": "tests/test_invite.py"}]), "a test file this ticket committed")
        self.put(self.work, {"tests/test_flaky.py": "# changed\n"})
        self.assertFalse(build.outside_ticket(cell, [{"name": "x", "file": "tests/test_flaky.py"}]), "a file this ticket changed, uncommitted")
        self.put(self.work, {"app/invite.py": IMPL})
        self.assertFalse(build.outside_ticket(cell, [{"name": "example.com/mod/app", "folder": "app"}]), "a Go package folder it changed a file in")
        self.assertTrue(build.outside_ticket(cell, [{"name": "example.com/mod/clock", "folder": "clock"}]))


class FailingTestsTest(unittest.TestCase):
    """The failing tests read from each runner's own summary lines."""

    def setUp(self):
        import tempfile
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.work = Path(self.tmp.name)
        git(self.work, "init", "-q")
        for name in ("tests/test_x.py", "pkg/tests/test_y.py", "go.mod"):
            (self.work / name).parent.mkdir(parents=True, exist_ok=True)
            (self.work / name).write_text("module example.com/mod\n" if name == "go.mod" else "")
        self.cell = types.SimpleNamespace(work=self.work)

    def read(self, output):
        return build.failing_tests(self.cell, output)

    def test_each_runner(self):
        self.assertEqual(self.read("FAILED tests/test_x.py::T::test_a - AssertionError\nERROR tests/test_x.py\n"),
                         [{"name": "tests/test_x.py::T::test_a", "file": "tests/test_x.py"}, {"name": "tests/test_x.py", "file": "tests/test_x.py"}])
        self.assertEqual(self.read("FAIL: test_a (test_x.T)\n"), [{"name": "test_x.T.test_a", "file": "tests/test_x.py"}])
        self.assertEqual(self.read("ERROR: test_b (pkg.tests.test_y.T.test_b)\n"), [{"name": "pkg.tests.test_y.T.test_b", "file": "pkg/tests/test_y.py"}])
        self.assertEqual(self.read(" FAIL  src/clock.test.ts > clock > ticks\n"), [{"name": "src/clock.test.ts > clock > ticks", "file": "src/clock.test.ts"}])
        self.assertEqual(self.read("  1) [chromium] › e2e/login.spec.ts:12:5 › signs in\n"),
                         [{"name": "e2e/login.spec.ts > signs in", "file": "e2e/login.spec.ts"}])
        self.assertEqual(self.read("--- FAIL: TestTick (0.00s)\nFAIL\texample.com/mod/clock\t0.012s\n"),
                         [{"name": "example.com/mod/clock", "folder": "clock"}])

    def test_output_that_names_no_test_or_a_test_with_no_file_is_not_read(self):
        self.assertIsNone(self.read("Segmentation fault\n"))
        self.assertIsNone(self.read("FAIL: test_a (nowhere.T)\n"))
        self.assertIsNone(self.read("test clock::tick ... FAILED\n"))
        self.assertIsNone(self.read("FAIL\tgithub.com/other/thing\t0.01s\n"))


if __name__ == "__main__":
    unittest.main()
