"""0.32.0 (log #33): a test that fails outside the ticket's files at the merge's recheck no longer costs the ticket a round.

The merge station reruns the suite once by itself when every failing test is outside the files the ticket changed; a pass
merges and records them as suspected flaky. A second failure stops for a person, whose "Try the merge again" (retry-merge)
runs the merge step again, or whose "Send it back to the builder" (send-to-builder) does what the station did before. A
failure in the ticket's own files, or one whose tests cannot be named, goes back to the build station exactly as before.
The suite's runs are stand-ins here (merge.run_suite), so each case is exact; the git work is real."""

import json
import sys
import unittest
from datetime import datetime, timezone
from pathlib import Path
from unittest import mock

ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT / "skills" / "merge" / "scripts"))
sys.path.insert(0, str(ROOT / "skills" / "run" / "scripts"))
sys.path.insert(0, str(ROOT / "tests"))
import act  # noqa: E402
import decide  # noqa: E402
import merge  # noqa: E402
import run  # noqa: E402
from test_build import git  # noqa: E402
from test_merge import Base  # noqa: E402

TICKET = "LOCAL-001"
NOW = datetime(2026, 11, 30, 12, 0, tzinfo=timezone.utc)
OUTSIDE = "F\n======\nFAIL: test_clock (test_clock.C.test_clock)\n----\nAssertionError: the clock ticked late\n\nFAILED (failures=1)\n"
INSIDE = "F\n======\nFAIL: test_invite (test_invite.T.test_invite)\n----\nAssertionError: 'held' != 'sent'\n\nFAILED (failures=1)\n"


def suite(passed, output=""):
    return {"command": "python3 -m unittest", "passed": passed, "exit_code": 0 if passed else 1, "output_tail": output}


class Runs:
    """Stand-in suite runs, answered in order; counts them."""

    def __init__(self, *answers):
        self.answers = list(answers)
        self.count = 0

    def __call__(self, cell):
        self.count += 1
        return self.answers.pop(0)


class MergeRetryTest(Base):
    def behind(self, **config):
        """An approved ticket whose main moved on, so the merge brings main in and reruns the suite."""
        head = self.approved(mode="auto", **config)
        self.put(self.project, {"app/later.py": "VALUE = 1\n"})
        self.commit_main()
        return head

    def run_with(self, runs, *argv):
        with mock.patch.object(merge, "run_suite", runs):
            return self.m("run", TICKET, *argv)

    def test_a_failure_outside_the_ticket_that_passes_again_merges_and_is_recorded_as_suspected_flaky(self):
        self.behind()
        build = json.loads((self.cellroot / "build.json").read_text())
        build["suspected_flaky"] = [{"test": "test_clock"}]
        (self.cellroot / "build.json").write_text(json.dumps(build))
        runs = Runs(suite(False, OUTSIDE), suite(True))
        code, out, err = self.run_with(runs)
        self.assertEqual(code, 0, err)
        done = json.loads(out)
        self.assertEqual((done["status"], runs.count), ("MERGED", 2))
        self.assertEqual(done["suspected_flaky"]["tests"], ["test_clock.C.test_clock"])
        self.assertEqual(done["suspected_flaky"]["also_suspected_by_build"], ["test_clock.C.test_clock"], "the build's record is a hint")
        self.assertEqual(self.cell_json()["revalidated"]["suspected_flaky"]["tests"], ["test_clock.C.test_clock"])
        records = [json.loads(line) for line in (self.cellroot / "lifecycle.jsonl").read_text().splitlines() if line.strip()]
        rerun = [item["data"] for item in records if item["type"] == "gate.evaluated" and item["data"].get("gate") == "merge.rerun"]
        self.assertEqual([(item["outcome"], item["reason_code"]) for item in rerun], [("pass", "suspected-flaky")])

    def test_a_failure_in_the_tickets_own_files_goes_back_to_build_as_before(self):
        self.behind()
        runs = Runs(suite(False, INSIDE))
        code, _, err = self.run_with(runs)
        self.assertEqual((code, runs.count), (1, 1), "run once: no rerun for a test in the ticket's own files")
        self.assertIn("the test suite fails, so nothing was merged", err)
        self.assertEqual(json.loads((self.cellroot / "review/decision.json").read_text())["rejected_by"], "merge station")
        self.assertEqual(self.next()["action"], "revise")

    def test_a_failure_whose_tests_cannot_be_named_goes_back_to_build_as_before(self):
        self.behind()
        runs = Runs(suite(False, "Segmentation fault\n"))
        code, _, err = self.run_with(runs)
        self.assertEqual((code, runs.count), (1, 1))
        self.assertIn("goes back to the build station", err)

    def stopped(self):
        self.behind()
        runs = Runs(suite(False, OUTSIDE), suite(False, OUTSIDE))
        code, out, err = self.run_with(runs)
        self.assertEqual((code, runs.count), (3, 2), err)
        return json.loads(out)

    def test_a_second_failure_outside_stops_for_a_person_with_no_round_used(self):
        done = self.stopped()
        approved = json.loads((self.cellroot / "review/decision.json").read_text())["head"]
        self.assertEqual(done["status"], "TESTS_FAILED_OUTSIDE")
        self.assertIn("retry-merge", done["next"])
        cell = self.cell_json()
        self.assertEqual((cell["stage"], cell["merge_retry"]["tests"], cell["merge_retry"]["approved"]), ("approved", ["test_clock.C.test_clock"], approved))
        decision = json.loads((self.cellroot / "review/decision.json").read_text())
        self.assertEqual((decision["outcome"], decision.get("rejected_by")), ("APPROVED", None), "not sent back")
        self.assertFalse((self.cellroot / "review/merge-findings.md").exists())
        self.assertEqual(self.next_round_marks(), [], "no round used: no revision is started")
        self.assertIn("test_clock.C.test_clock", (self.cellroot / "review/merge-retry.md").read_text())
        step = self.next()
        self.assertEqual((step["action"], step["needs"]), ("stop", "merge-retry"), "the Factory does not try again by itself")
        # Nobody but a person runs it again: the Factory's own merge is refused, and so is --retry without a person.
        code, _, err = self.run_with(Runs(suite(True)))
        self.assertEqual(code, 1)
        self.assertIn("It waits for a person", err)
        self.assertIn("--retry is a person's decision", self.m_refused("run", TICKET, "--retry"))
        self.assertTrue(self.m_ok("plan", TICKET, "--by-person", "--retry")["allowed"])

    def next_round_marks(self):
        return [line for line in (self.cellroot / "lifecycle.jsonl").read_text().splitlines() if '"build.revise"' in line]

    def test_try_the_merge_again_runs_the_tests_again_and_merges(self):
        self.stopped()
        runs = Runs(suite(True))
        code, out, err = self.run_with(runs, "--by-person", "--retry")
        self.assertEqual(code, 0, err)
        self.assertEqual((json.loads(out)["status"], runs.count), ("MERGED", 1), "the tests ran again although main had not moved")
        self.assertNotIn("merge_retry", self.cell_json())
        self.assertEqual(self.cell_json()["stage"], "merged")

    def test_tried_again_and_failing_outside_again_still_uses_no_round(self):
        self.stopped()
        code, out, _ = self.run_with(Runs(suite(False, OUTSIDE), suite(False, OUTSIDE)), "--by-person", "--retry")
        self.assertEqual((code, json.loads(out)["status"]), (3, "TESTS_FAILED_OUTSIDE"))
        self.assertEqual(self.cell_json()["merge_retry"]["stops"], 2)
        self.assertEqual(self.cell_json()["stage"], "approved")

    def test_send_it_back_to_the_builder_does_what_the_station_did_before(self):
        self.stopped()
        self.assertIn("a person's decision", self.m_refused("send-back", TICKET))
        sent = self.m_ok("send-back", TICKET, "--by-person")
        self.assertEqual(sent["status"], "SENT_BACK")
        self.assertIn("the clock ticked late", (self.cellroot / "review/merge-findings.md").read_text())
        self.assertNotIn("merge_retry", self.cell_json())
        self.assertEqual(self.next()["action"], "revise")

    def test_a_commit_added_after_the_stop_voids_the_approval_as_before(self):
        self.stopped()
        self.put(self.work, {"app/extra.py": "LATER = True\n"})
        git(self.work, "add", "-A")
        git(self.work, "commit", "-q", "-m", "added after the stop")
        self.assertIn("something was added after review", self.m_refused("run", TICKET))
        self.assertEqual(self.cell_json()["stage"], "built")

    # ---- the decision, as decide lists it and decide do carries it out ----

    def report(self, ticket):
        project = run.Project(self.project)
        return decide.main([ticket], self.project, config=project.config, next_step=lambda t: run.next_step(project, t, False), now=NOW)

    def test_decide_offers_try_the_merge_again_first_and_decide_do_runs_the_merge_for_a_person(self):
        self.stopped()
        item = self.report(TICKET)["tickets"][0]
        self.assertEqual(item["state"], "merge-stopped")
        self.assertEqual([choice["key"] for choice in item["options"]], ["retry-merge", "send-to-builder", "park", "abandon"])
        first = item["options"][0]
        self.assertEqual((first["label"], first["recommended"], first["do"], first["confirm"]), ("Try the merge again", True, True, True))
        self.assertEqual(item["situation"]["merge_retry"]["tests"], ["test_clock.C.test_clock"])
        self.assertIn("no round was used", item["situation"]["summary"])
        self.assertTrue(item["show_first"][0].endswith("review/merge-retry.md"))
        calls = []

        def station(name, argv):
            calls.append((name, list(argv)))
            if argv[0] == "run":
                return 3, json.dumps({"status": "TESTS_FAILED_OUTSIDE", "reason": "With the current main merged in, the tests failed twice."}), ""
            return 0, json.dumps({"status": "SENT_BACK"}), ""

        def do(key):
            return act.main(TICKET, key, self.project, report=self.report, by="Dana Smith", station=station, line=lambda: None,
                            carry_on=lambda: {"supervisor": "none", "pid": None, "why_not": "No Factory supervisor runs here."}, now=NOW)

        again = do("retry-merge")
        self.assertEqual(calls[-1], ("merge", ["run", TICKET, "--by-person", "--retry"]))
        self.assertFalse(again.get("busy"))
        self.assertIn("is not merged", again["now"])
        self.assertEqual(again["supervisor"], "none", "it waits for a person again; nothing is handed on")
        sent = do("send-to-builder")
        self.assertEqual(calls[-1], ("merge", ["send-back", TICKET, "--by-person"]))
        self.assertIn("uses one of its rounds", sent["now"])

    def test_the_words_are_plain(self):
        self.stopped()
        item = self.report(TICKET)["tickets"][0]
        words = " ".join([item["situation"]["summary"]] + [choice["label"] + " " + choice["does"] for choice in item["options"][:2]]
                         + [run.NEEDS_TEXT["merge-retry"]])
        self.assertNotIn("—", words)
        for bad in ("engine", "light path", " kind", " cell"):
            self.assertNotIn(bad, words.lower())


class OutsideRuleTest(unittest.TestCase):
    """Which failing tests are the ticket's: by the file, the dotted module (from inside its folder too), or the Go package."""

    def test_places_and_touches(self):
        output = ("FAILED tests/test_a.py::test_one - assert 1 == 2\nFAIL: test_b (pkg.test_b.T.test_b)\n FAIL  src/c.test.ts > adds\n"
                  "--- FAIL: TestD (0.00s)\nFAIL\texample.com/app/internal/d\t0.01s\n")
        self.assertEqual(merge.failing_places(output), ["tests/test_a.py", "pkg.test_b.T.test_b", "src/c.test.ts", "example.com/app/internal/d"])
        own = {"tests/test_a.py", "pkg/test_b.py", "src/c.test.ts", "internal/d/d.go"}
        for place in merge.failing_places(output):
            self.assertTrue(merge.touches(place, own), place)
        self.assertTrue(merge.touches("test_b.T.test_b", {"pkg/test_b.py"}), "a module run from inside its folder")
        self.assertFalse(merge.touches("test_clock.C.test_clock", {"tests/test_invite.py", "app/invite.py"}))
        self.assertFalse(merge.touches("example.com/app/internal/e", {"internal/d/d.go"}))
        self.assertEqual(merge.failing_places("Segmentation fault"), [])


if __name__ == "__main__":
    unittest.main()
