"""0.32.1: a verification that fails for a reason outside the build no longer costs the ticket its rounds.

A failed verdict stands for the build it judged, so a revision that changed no code is verified next, never revised again.
The verifier records an app that cannot be driven here as unproven, not failed (verify.py cannot-drive), which stops the ticket
for a person with no round used; the person has the same build verified again (verify.py again, run.py decide do ... verify-again)."""

import json
import os
import sys
from datetime import datetime, timezone
from pathlib import Path
from unittest import mock

ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT / "skills" / "verify" / "scripts"))
sys.path.insert(0, str(ROOT / "skills" / "run" / "scripts"))
sys.path.insert(0, str(ROOT / "tests"))
import act  # noqa: E402
import decide  # noqa: E402
import run  # noqa: E402
from test_after_release import Unproven  # noqa: E402
from test_verify import TARGETS  # noqa: E402

TICKET = "LOCAL-001"
NOW = datetime(2026, 12, 1, 12, 0, tzinfo=timezone.utc)
WHY = "No company sign-in is set up for the app here, so every address answers 503."
TRIED = ("--tried", "Read evidence/app-run.log: it says the sign-in settings are missing.",
         "--tried", "Asked /auth/login directly: it answered 503 with no redirect.")


class Again(Unproven):
    def next(self):
        return run.next_step(run.Project(self.project), TICKET, False)

    def report_json(self, **changes):
        path = self.cellroot / "build-report.json"
        report = json.loads(path.read_text())
        report.update(changes)
        path.write_text(json.dumps(report))
        return report

    def report(self, ticket):
        project = run.Project(self.project)
        return decide.main([ticket], self.project, config=project.config, next_step=lambda t: run.next_step(project, t, False), now=NOW)

    def do(self, key, **kwargs):
        station = act.station_runner(self.project, lambda name: ROOT / "skills" / name)
        return act.main(TICKET, key, self.project, report=self.report, station=station, line=lambda: None,
                        carry_on=lambda: {"supervisor": "none", "pid": None, "why_not": "No Factory supervisor runs here."}, now=NOW, **kwargs)


class RoutingTest(Again):
    def test_a_failed_verdict_sends_the_build_it_judged_back_and_no_later_one(self):
        code, done = self.stop_for(unproven=(), failed=("R2",))
        self.assertEqual(done["status"], "FAIL_WITH_EVIDENCE")
        self.assertEqual(self.next()["action"], "revise")
        # The revision found no fault in the code and changed none: it finished at a newer review loop on the same commit.
        loop = json.loads((self.evidence / "summary.json").read_text())["review_loop"]
        self.report_json(review_loop=loop + 1)
        step = self.next()
        self.assertEqual((step["action"], step["reason"]), ("verify", "Built; not yet verified."))

    def test_a_person_sets_a_failed_verdict_aside_and_the_same_build_is_verified_again(self):
        self.stop_for(unproven=(), failed=("R2",))
        self.assertIn("--by must name the person", self.v_refused("again", TICKET))
        with mock.patch.dict(os.environ, {"MACH_EXECUTION_ID": "x0123456789ab"}):
            self.assertIn("a person's decision", self.v_refused("again", TICKET, "--by", "Dana Smith"))
        done = self.v_ok("again", TICKET, "--by", "Dana Smith")
        self.assertEqual((done["status"], done["was"]), ("SET_ASIDE", "FAIL_WITH_EVIDENCE"))
        self.assertEqual(self.next()["action"], "verify")
        self.assertIn("has no verdict to set aside", self.v_refused("again", TICKET, "--by", "Dana Smith"))
        self.v_ok("start", TICKET)  # the earlier evidence is kept beside the new
        self.assertTrue((self.evidence / "previous-1" / "summary.json").is_file())


class CannotDriveTest(Again):
    def test_open_driven_checks_become_unproven_and_the_ticket_stops_for_a_person_with_no_round_used(self):
        self.assertIn("--why must say", self.v_refused("cannot-drive", TICKET, "--why", "503"))
        self.assertIn("One failed capture does not show", self.v_refused("cannot-drive", TICKET, "--why", WHY))
        self.assertIn("One failed capture does not show", self.v_refused("cannot-drive", TICKET, "--why", WHY, *TRIED[:2]))
        done = self.v_ok("cannot-drive", TICKET, "--why", WHY, *TRIED)
        self.assertEqual(len(done["tried"]), 2)
        driven = done["unproven"]
        self.assertEqual(done["status"], "RECORDED")
        self.assertTrue(driven)
        for key in TARGETS:
            if key not in driven:
                self.record(key)
        code, out, err = self.run_verify("finish", TICKET)
        finished = json.loads(out)
        self.assertEqual((code, finished["status"]), (1, "NEEDS_PERSON"))
        self.assertIn("verify-again", finished["next"])
        self.assertEqual(self.cell_json()["stage"], "blocked")
        summary = json.loads((self.evidence / "summary.json").read_text())
        self.assertEqual(summary["cannot_drive"]["why"], WHY)
        self.assertIn("What stopped the app being driven", (self.evidence / "findings.md").read_text())
        item = self.report(TICKET)["tickets"][0]
        self.assertEqual(item["state"], "escalated")
        self.assertIn("verify-again", [choice["key"] for choice in item["options"]])
        self.assertEqual([choice["key"] for choice in item["options"]][0], "carry-on")
        self.assertIn(WHY, item["situation"]["summary"])
        self.assertIn("Its explanation, which MACH did not check", item["situation"]["summary"])
        self.assertIn("Asked /auth/login directly", item["situation"]["summary"])
        self.assertEqual(len(item["situation"]["cannot_drive_tried"]), 2)
        self.assertIn("The verifier's explanation, which MACH did not check", (self.evidence / "findings.md").read_text())
        self.assertIn("which MACH did not check", finished["next"])
        result = self.do("verify-again", by="Dana Smith")
        self.assertTrue(result["done"])
        self.assertIn("No round was used", result["station"]["answer"]["next"])
        self.assertEqual((self.cell_json()["stage"], self.next()["action"]), ("built", "verify"))

    def test_the_setting_that_lets_unproven_checks_merge_never_lets_these_through(self):
        self.put(self.project, {".factory/config.json": json.dumps({"verify": {"merge_with_unproven": True}})})
        done = self.v_ok("cannot-drive", TICKET, "--why", WHY, *TRIED)
        for key in TARGETS:
            if key not in done["unproven"]:
                self.record(key)
        code, out, err = self.run_verify("finish", TICKET)
        self.assertEqual((code, json.loads(out)["status"]), (1, "NEEDS_PERSON"))

    def test_mach_says_which_named_settings_are_set_where_it_starts_the_app_and_never_their_values(self):
        why = "MACH keeps EXPLORER_OIDC_CLIENT_SECRET from the app, so the sign-in gives no session cookie."
        tried = ("--tried", "Captured AC-01: the sign-in came back with no session cookie.",
                 "--tried", "Asked /load directly: 503. EXPLORER_OIDC_ISSUER may be missing too.")
        with mock.patch.dict(os.environ, {"EXPLORER_OIDC_CLIENT_SECRET": "placeholder-not-shown"}):
            os.environ.pop("EXPLORER_OIDC_ISSUER", None)
            done = self.v_ok("cannot-drive", TICKET, "--why", why, *tried)
        self.assertIn("Set where MACH starts the app: EXPLORER_OIDC_CLIENT_SECRET.", done["mach_saw"])
        self.assertIn("Not set there: EXPLORER_OIDC_ISSUER.", done["mach_saw"])
        self.assertIn("EXPLORER_OIDC_CLIENT_SECRET is set where MACH starts the app", done["check_your_words"])
        self.assertNotIn("placeholder-not-shown", json.dumps(done) + (self.evidence / "results.json").read_text())
        # A later sentence replaces the first.
        again = self.v_ok("cannot-drive", TICKET, "--why", WHY, *TRIED)
        self.assertNotIn("check_your_words", again)
        for key in TARGETS:
            if key not in again["unproven"]:
                self.record(key)
        self.run_verify("finish", TICKET)
        item = self.report(TICKET)["tickets"][0]
        self.assertIn(WHY, item["situation"]["summary"])
        self.assertNotIn("EXPLORER_OIDC_CLIENT_SECRET", item["situation"]["summary"])

    def test_a_check_recorded_as_failed_stays_failed(self):
        for key in TARGETS:
            self.record(key, result="fail", note="The receipt page showed the wrong total for the order.")
        self.assertIn("already has a result", self.v_refused("cannot-drive", TICKET, "--why", WHY, *TRIED))


if __name__ == "__main__":
    import unittest
    unittest.main()
