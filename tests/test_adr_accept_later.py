"""A ticket's own proposed ADR is accepted on its branch at any stage before the merge (issue 15).

Before, `cell.py adr-accept` took a proposal only while the ticket was `planned`. A Medium-risk ticket goes on to be built
with its proposal, so once it was built nobody could accept the proposal on its branch; the only way was to accept it on
the main branch after the merge. Now it is accepted from a checked plan until the merge, and the later stations stay
honest: an acceptance after the build is verified again, after a review the approval is void and it is reviewed again,
and each review packet shows the acceptance as it stood when that review began.
"""

import json
import sys
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT / "tests"))
from test_adr import PLAN_ADR, UNATTENDED, Project  # noqa: E402
from test_build import git  # noqa: E402
from test_review import NOTE, TARGETS, TICKET  # noqa: E402

PROPOSING = PLAN_ADR.replace("ADR-0001", "ADR-0001, ADR-0002")
ADR_FILE = "docs/adr/0002-store-invitations-in-sqlite.md"


class AcceptLaterTest(Project):
    def proposing(self):
        """A Medium-risk ticket planned with its own proposal, ADR-0002, and not accepted: it goes on to be built."""
        self.spec_ready()
        self.draft()
        code, out, err = self.check(PROPOSING)
        self.assertEqual(code, 0, err + out)
        self.audit_report()

    def build_it(self):
        self.ok("start", TICKET)
        self.build_through("T05")
        self.ok("finish", TICKET)

    def verify_it(self):
        self.run_verify("start", TICKET)
        (self.evidence / "consumer-run.log").write_text("AC-01 ok\n")
        for target in TARGETS:
            self.run_verify("record", TICKET, target, "--result", "pass", "--evidence", "consumer-run.log", "--note", NOTE)
        self.assertEqual(self.run_verify("finish", TICKET)["status"], "PASS")

    def accept(self, env=None):
        return self.cell_run("adr-accept", TICKET, "--adr", "ADR-0002", "--by", "Dana Smith", env=env)

    def accepted(self):
        code, out, err = self.accept()
        self.assertEqual(code, 0, err + out)
        return json.loads(out)

    def head(self):
        return git(self.work, "rev-parse", "HEAD").stdout.strip()

    def build_report(self):
        return json.loads((self.cellroot / "build-report.json").read_text())

    def packet_proposal(self, packet_path):
        return json.loads(Path(packet_path).read_text())["adrs"]["proposed"]

    def assert_only_the_status_changed(self, before, after):
        self.assertEqual(git(self.work, "diff", "--name-only", f"{before}..{after}").stdout.split(), [ADR_FILE])
        self.assertIn("status: accepted", git(self.work, "show", f"{after}:{ADR_FILE}").stdout)

    def test_while_it_is_built_the_build_carries_the_acceptance(self):
        self.proposing()
        self.ok("start", TICKET)
        self.build_through("T02")
        done = self.accepted()
        self.assertEqual((done["stage"], done["accepted"]), ("building", ["ADR-0002"]))
        self.assertNotIn("after_build", done)
        self.assertEqual(self.cell_json()["adr_acceptances"][0]["stage"], "building")
        self.build_through_rest()
        self.ok("finish", TICKET)
        self.assertEqual(self.build_report()["head"], self.head())
        self.assertIn("status: accepted", git(self.work, "show", f"HEAD:{ADR_FILE}").stdout)
        self.verify_it()

    def build_through_rest(self):
        from test_build import IMPL2, SCENARIO_TEST
        for task, step, files in [("T03", "red", {"tests/test_scenarios.py": SCENARIO_TEST}), ("T04", "green", {"app/invite.py": IMPL2}),
                                  ("T05", "done", {"README.md": "# Sample\n\nAdmins can invite teammates.\n"})]:
            self.put(self.work, files)
            self.ok(step, TICKET, task)

    def test_once_built_it_is_verified_again_on_top_of_the_acceptance(self):
        self.proposing()
        self.build_it()
        built = self.head()
        done = self.accepted()
        after = self.head()
        self.assert_only_the_status_changed(built, after)
        self.assertEqual(done["after_build"], {"sent_back": "verify", "branch_before": built, "acceptance_commit": after, "build_record_moved": True})
        self.assertIn("verified again on top of it", done["next"])
        self.assertEqual(self.build_report()["head"], after, "the build record names the acceptance commit, so verification can run")
        self.assertEqual(self.cell_json()["stage"], "built")
        self.assertEqual(self.cell_json()["adr_acceptances"][0]["commit"], after)
        self.verify_it()

    def test_during_review_the_open_round_keeps_what_it_saw_and_the_next_one_shows_the_acceptance(self):
        self.proposing()
        self.build_it()
        self.verify_it()
        started = self.r_ok("start", TICKET)
        first_packet = started.get("packet") or str(self.round / "packet.json")
        self.assertEqual([item["accepted_by"] for item in self.packet_proposal(first_packet)], [None])
        done = self.accepted()
        self.assertEqual((done["stage"], done["after_build"]["sent_back"]), ("built", "verify"))
        self.assertIsNone(self.cell_json()["verification"])
        self.assertEqual([item["accepted_by"] for item in self.packet_proposal(first_packet)], [None], "the packet keeps the acceptance as it was at review time")
        self.assertIn("Review has not started for this build", self.bad(role="architecture"), "a vote on the earlier commit is refused")
        self.verify_it()
        self.r_ok("start", TICKET)
        self.assertEqual([item["accepted_by"] for item in self.packet_proposal(self.round / "packet.json")], ["Dana Smith"])

    def test_after_approval_the_approval_is_void_and_it_is_reviewed_again(self):
        self.proposing()
        self.build_it()
        self.verify_it()
        self.r_ok("start", TICKET)
        self.cast()
        self.assertEqual(self.tally()[1]["outcome"], "APPROVED")
        approved = self.head()
        done = self.accepted()
        after = self.head()
        self.assert_only_the_status_changed(approved, after)
        self.assertEqual(done["after_build"]["sent_back"], "verify and review")
        self.assertIn("that approval no longer holds", done["next"])
        cell = self.cell_json()
        self.assertEqual((cell["stage"], cell["review"], cell["verification"]), ("built", "VOID", None))
        decision = json.loads((self.cellroot / "review" / "decision.json").read_text())
        self.assertEqual(decision["outcome"], "VOID")
        self.assertIn("A person accepted ADR-0002 on the branch after the review", decision["void"]["reason"])
        self.assertEqual(decision["void"]["approved_commit"], approved)
        kept = json.loads((self.cellroot / "review" / "round-1" / "decision.json").read_text())
        self.assertEqual((kept["outcome"], kept["outcome_before_void"]), ("VOID", "APPROVED"))
        self.assertEqual([item["accepted_by"] for item in self.packet_proposal(self.cellroot / "review" / "round-1" / "packet.json")], [None])
        self.assertEqual(self.build_report()["head"], after)
        self.verify_it()
        again = self.r_ok("start", TICKET)
        packets = sorted((self.cellroot / "review").glob("round-*/packet.json"))
        self.assertEqual(len(packets), 2, again)
        newest = max(packets, key=lambda path: path.stat().st_mtime)
        self.assertEqual(json.loads(newest.read_text())["head"], after)
        self.assertEqual([item["accepted_by"] for item in self.packet_proposal(newest)], ["Dana Smith"])

    def test_refusals_say_what_can_be_done(self):
        self.proposing()
        self.build_it()
        built = self.head()
        code, _, err = self.accept(env=UNATTENDED)
        self.assertEqual(code, 2)
        self.assertIn("Inside a supervised Factory execution nobody is here to decide", err)
        self.assertEqual(self.head(), built, "nothing is committed unattended")
        self.edit_json("cell.json", stage="blocked")
        code, _, err = self.accept()
        self.assertEqual(code, 2)
        self.assertIn("Record that decision first (run.py decide LOCAL-001); then ADR-0002 can be accepted on its branch.", err)
        self.edit_json("cell.json", stage="merged")
        code, _, err = self.accept()
        self.assertEqual(code, 2)
        self.assertIn("ADR-0002 is on the main branch as proposed. Accept it there: run.py adr accept ADR-0002 --by", err)
        self.assertEqual(self.head(), built)
        self.assertNotIn("adr_acceptances", self.cell_json())

    def test_before_the_plan_is_checked_it_is_refused(self):
        self.spec_ready()
        self.draft()
        code, _, err = self.accept()
        self.assertEqual(code, 2)
        self.assertIn("accepted once its plan is checked; LOCAL-001 is 'spec-ready'. Check the plan first (cell.py check-plan LOCAL-001)", err)


if __name__ == "__main__":
    unittest.main()
