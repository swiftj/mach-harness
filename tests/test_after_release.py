"""0.32.0: a check only the live platform can show (log #23), and the browser route verify start names (log #22).

A person marks unproven checks proven after release, check by check, with their name and reason (verify.py after-release,
reached through run.py decide do ... after-release); the setting verify.merge_with_unproven (off by default) lets them
through without that decision. Either way the check is deferred: not failed, not passed, shown to every review seat and
listed in the merge record. A failed check is never let through by either route."""

import io
import json
import os
import sys
import unittest
from contextlib import redirect_stderr, redirect_stdout
from datetime import datetime, timezone
from pathlib import Path
from unittest import mock

ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT / "skills" / "verify" / "scripts"))
sys.path.insert(0, str(ROOT / "skills" / "run" / "scripts"))
sys.path.insert(0, str(ROOT / "tests"))
import act  # noqa: E402
import browser  # noqa: E402
import decide  # noqa: E402
import run  # noqa: E402
import verify  # noqa: E402
from test_build import git  # noqa: E402
from test_verify import Base, TARGETS, fake_start, fake_tools  # noqa: E402

TICKET = "LOCAL-001"
NOW = datetime(2026, 11, 30, 12, 0, tzinfo=timezone.utc)
REASON = "Only the live payment provider shows the receipt; it is checked on the first real order."


class Unproven(Base):
    """A verification that stops for a person: every check proven but the ones MACH could not prove."""

    def setUp(self):
        super().setUp()
        self.built()
        self.v_ok("start", TICKET)

    def stop_for(self, unproven=("R1",), failed=(), config=None):
        if config is not None:
            self.put(self.project, {".factory/config.json": json.dumps({"verify": config})})
        for target in TARGETS:
            if target in failed:
                self.record(target, result="fail", note="The receipt page showed the wrong total for the order.")
            elif target not in unproven:
                self.record(target)
        results = json.loads((self.evidence / "results.json").read_text())
        results["unproven"] = {key: {"tries": 3, "failed_tries": 3, "last_output": f"checks/{key}/run.log", "reason": "its driver reached no verdict"}
                               for key in list(unproven) + list(failed)}
        (self.evidence / "results.json").write_text(json.dumps(results))
        code, out, err = self.run_verify("finish", TICKET)
        return code, json.loads(out) if out.strip().startswith("{") else {"out": out, "err": err}

    def summary(self):
        return json.loads((self.evidence / "summary.json").read_text())


class PersonDecidesTest(Unproven):
    def test_a_person_marks_the_named_checks_and_verification_counts_them_as_deferred(self):
        code, done = self.stop_for(unproven=("R1", "R2"))
        self.assertEqual((code, done["status"]), (1, "NEEDS_PERSON"))
        self.assertIn("after-release", done["next"])
        # One check at a time: R2 still could not be proven, so the ticket still waits.
        first = self.v_ok("after-release", TICKET, "--check", "R1", "--by", "Dana Smith", "--reason", REASON)
        self.assertEqual((first["status"], first["deferred"], first["left"]), ("NEEDS_PERSON", ["R1"], ["R2"]))
        self.assertEqual(self.cell_json()["stage"], "blocked")
        second = self.v_ok("after-release", TICKET, "--check", "R2", "--by", "Dana Smith", "--reason", REASON, "--via", "floor")
        self.assertEqual((second["status"], second["left"]), ("PASS", []))
        summary = self.summary()
        self.assertEqual((summary["status"], summary["owed_after_release"]), ("PASS", ["R1", "R2"]))
        self.assertEqual({key: (entry["route"], entry["by"], entry["reason"]) for key, entry in summary["deferred"].items()},
                         {"R1": ("person", "Dana Smith", REASON), "R2": ("person", "Dana Smith", REASON)})
        self.assertNotIn("R1", summary["checks"], "a deferred check is not recorded as passed")
        self.assertFalse([line for line in summary["failures"] if line.startswith(("R1 (", "R2 ("))], "nor as failed")
        self.assertEqual((self.cell_json()["stage"], self.cell_json()["verification"]), ("verified", "PASS"))
        self.assertEqual(self.cell_json()["proven_after_release"]["R2"]["via"], "floor")
        self.assertIn("R1 is owed after release: Dana Smith marked it proven after release", second["owed_after_release"][0])

    def test_a_failed_check_or_one_that_is_not_unproven_is_never_let_through(self):
        code, done = self.stop_for(unproven=("R1",))
        self.assertEqual(done["status"], "NEEDS_PERSON")
        self.assertIn("not among the checks that could not be proven", self.v_refused("after-release", TICKET, "--check", "AC-01", "--by", "Dana", "--reason", REASON))
        self.assertIn("--reason must give the person's reason", self.v_refused("after-release", TICKET, "--check", "R1", "--by", "Dana", "--reason", " "))
        self.assertIn("--by must name the person", self.v_refused("after-release", TICKET, "--check", "R1", "--reason", REASON))
        with mock.patch.dict(os.environ, {"MACH_EXECUTION_ID": "x0123456789ab"}):
            self.assertIn("a person's decision", self.v_refused("after-release", TICKET, "--check", "R1", "--by", "Dana", "--reason", REASON))
        self.assertEqual(self.summary()["status"], "NEEDS_PERSON", "nothing was recorded")
        self.assertNotIn("proven_after_release", self.cell_json())

    def test_a_failure_beside_it_is_a_failure_and_nothing_is_offered_to_defer(self):
        code, done = self.stop_for(unproven=("R1",), failed=("R2",))
        self.assertEqual(done["status"], "FAIL_WITH_EVIDENCE")
        self.assertIn("is not stopped for checks that could not be proven",
                      self.v_refused("after-release", TICKET, "--check", "R2", "--by", "Dana", "--reason", REASON))

    def test_a_later_verification_keeps_the_persons_decision(self):
        self.stop_for(unproven=("R1",))
        self.v_ok("after-release", TICKET, "--check", "R1", "--by", "Dana Smith", "--reason", REASON)
        self.set_cell(stage="built")
        self.v_ok("start", TICKET)
        code, done = self.stop_for(unproven=("R1",))
        self.assertEqual((code, done["status"], done["owed_after_release"][0][:30]), (0, "PASS", "R1 is owed after release: Dana"))

    def set_cell(self, **changes):
        cell = self.cell_json()
        cell.update(changes)
        (self.cellroot / "cell.json").write_text(json.dumps(cell))


class SettingTest(Unproven):
    def test_off_by_default_and_on_it_lets_unproven_checks_through_never_failed_ones(self):
        code, done = self.stop_for(unproven=("R1",), config={})
        self.assertEqual(done["status"], "NEEDS_PERSON", "off by default: as before")

    def test_on_it_lets_unproven_checks_through_marked_as_the_setting(self):
        code, done = self.stop_for(unproven=("R1",), config={"merge_with_unproven": True})
        self.assertEqual((code, done["status"]), (0, "PASS"))
        self.assertEqual(self.summary()["deferred"]["R1"]["route"], "setting")
        self.assertIn("verify.merge_with_unproven let it through", done["owed_after_release"][0])

    def test_on_a_failed_check_still_fails(self):
        code, done = self.stop_for(unproven=("R1",), failed=("R2",), config={"merge_with_unproven": True})
        self.assertEqual(done["status"], "FAIL_WITH_EVIDENCE")
        self.assertNotIn("R2", self.summary().get("deferred") or {})


class DecideAndReviewTest(Unproven):
    """decide offers "Proven after release" beside the carry-on; decide do carries it out through the verify station; every
    review seat is shown each deferred check."""

    def report(self, ticket):
        project = run.Project(self.project)
        return decide.main([ticket], self.project, config=project.config, next_step=lambda t: run.next_step(project, t, False), now=NOW)

    def do(self, key, **kwargs):
        station = act.station_runner(self.project, lambda name: ROOT / "skills" / name)
        return act.main(TICKET, key, self.project, report=self.report, station=station, line=lambda: None,
                        carry_on=lambda: {"supervisor": "none", "pid": None, "why_not": "No Factory supervisor runs here."}, now=NOW, **kwargs)

    def test_offered_beside_the_carry_on_and_carried_out_check_by_check(self):
        self.stop_for(unproven=("R1", "R2"))
        item = self.report(TICKET)["tickets"][0]
        self.assertEqual(item["state"], "escalated")
        keys = [choice["key"] for choice in item["options"]]
        self.assertEqual(keys[:2], ["carry-on", "after-release"], "the fix first, then the person's decision")
        offered = next(choice for choice in item["options"] if choice["key"] == "after-release")
        self.assertEqual((offered["needs"], offered["needs_reason"], offered["confirm"], offered["do"]), (["checks"], True, True, True))
        self.assertEqual(item["situation"]["unproven"], ["R1", "R2"])
        with self.assertRaises(act.ActError) as caught:
            self.do("after-release", by="Dana Smith", reason=REASON)
        self.assertIn("needs the checks it is for", str(caught.exception))
        with self.assertRaises(act.ActError) as caught:
            self.do("after-release", by="Dana Smith", reason=REASON, checks=["AC-01"])
        self.assertIn("not among the checks MACH could not prove", str(caught.exception))
        with self.assertRaises(act.ActError) as caught:
            self.do("carry-on", by="Dana Smith", checks=["R1"])
        self.assertIn("takes no checks", str(caught.exception))
        partly = self.do("after-release", by="Dana Smith", reason=REASON, checks=["R1"])
        self.assertIn("R2 still could not be proven", partly["now"])
        again = self.report(TICKET)["tickets"][0]
        self.assertEqual(again["situation"]["unproven"], ["R2"], "only what is still unproven is offered")
        done = self.do("after-release", by="Dana Smith", reason=REASON, checks=["R2"])
        self.assertTrue(done["done"])
        self.assertIn("Verification counts them as deferred", done["now"])
        self.assertEqual(run.next_step(run.Project(self.project), TICKET, False)["action"], "review")
        # The review packet shows each one to every seat.
        sys.path.insert(0, str(ROOT / "skills" / "review" / "scripts"))
        import review
        packet = review.packet_after_release(review.Cell(self.project, TICKET))
        self.assertEqual(packet["for_seat"], "every")
        self.assertEqual([(item["check"], item["route"], item["by"]) for item in packet["checks"]], [("R1", "person", "Dana Smith"), ("R2", "person", "Dana Smith")])
        self.assertIn(REASON, packet["said"][0])

    def test_the_words_are_plain(self):
        option = decide.after_release_option(TICKET)
        for text in (option["label"], option["does"], verify.owed_words({"R1": {"route": "setting"}})[0]):
            self.assertNotIn("—", text)
            for word in ("engine", "light path", " kind", " cell"):
                self.assertNotIn(word, text.lower())


class BrowserRouteTest(Base):
    """verify start names the one browser route this project uses: the tool that really started here, and that no other is."""

    def setUp(self):
        super().setUp()
        self.built()
        cell = self.cell_json()
        cell["app_type"] = "web"
        (self.cellroot / "cell.json").write_text(json.dumps(cell))

    def test_start_names_the_route_that_started_and_says_no_other(self):
        started = self.v_ok("start", TICKET)
        route = started["browser_route"]
        self.assertEqual(route["tool"], "playwright")
        self.assertIn("mv.screenshot", route["use"])
        self.assertIn("no other Playwright (Python or a copy on PATH)", route["not"])
        code, out, _ = self.run_verify("start", TICKET)
        self.assertIn("Browser route: ", out)

    def test_the_projects_own_playwright_through_node(self):
        found = {"can_capture": True, "tried": [{"tool": "playwright (project-local)", "outcome": "started"}]}
        route = browser.route(found, Path("/work/repo"))
        self.assertIn('"NODE_PATH": "/work/repo/node_modules"', route["use"])
        self.assertIn("mv.run([\"node\"", route["use"])

    def test_with_nothing_that_starts_there_is_no_route(self):
        self.browser(fake_start(1, "Error: spawn EPERM: Operation not permitted\n"), fake_tools("node", "playwright"))
        started = self.v_ok("start", TICKET)
        self.assertIsNone(started["browser_route"]["tool"])
        self.assertIn("capture_instead", started["browser_route"]["use"])


if __name__ == "__main__":
    unittest.main()
