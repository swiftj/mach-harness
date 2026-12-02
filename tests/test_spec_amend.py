"""Tests for 0.34.0's amendments in cell.py: a person's decision about a Product Studio slice amends its spec (spec-answer,
amend-open, spec-amend, amend-undo), and check-plan refuses what the build's finish would refuse."""

import hashlib
import json
import os
import sys
import unittest
from pathlib import Path
from unittest import mock

sys.path.insert(0, str(Path(__file__).resolve().parent))
from test_cell import PLAN, SPEC, SPEC_NAME, Base, git, run  # noqa: E402
import cell  # noqa: E402

TICKET = "LOCAL-001"
QUESTION = "FR-09 shows the seat count, which SLICE-005 builds. Should it move there?"
ANSWER = "Yes, move FR-09 into SLICE-005; this slice only invites."
AMENDED = SPEC.replace("- **FR-09:** [Ubiquitous] The system SHALL show the number of seats in use on the Members page.\n", "").replace(
    "- **Covers:** FR-01, FR-02, FR-09", "- **Covers:** FR-01, FR-02")
PLAN_AMENDED = PLAN.replace("FR-08, FR-09, INV-03", "FR-08, INV-03")


def sha(text):
    return hashlib.sha256(text.encode("utf-8")).hexdigest()


class AmendBase(Base):
    def setUp(self):
        super().setUp()
        self.info = self.groom()
        code, out, _ = run("finalize", TICKET, "--spec", f"specs/slices/{SPEC_NAME}", project=self.project)
        self.assertEqual(code, 0, out)
        self.update(product={"slice_id": "SLICE-001", "revision": 1})
        self.spec = Path(self.info["specs_dir"]) / SPEC_NAME
        self.root = Path(self.info["cell_dir"])
        self.work = Path(self.info["workdir"])

    def state(self):
        return json.loads((self.root / "cell.json").read_text())

    def update(self, **values):
        path = self.project / ".factory/worktrees" / TICKET / "cell.json"
        data = json.loads(path.read_text())
        data.update(values)
        path.write_text(json.dumps(data))

    def config(self, value):
        (self.project / ".factory" / "config.json").write_text(json.dumps({"product": {"operator_decisions": value}}))

    def answered(self, answer=ANSWER):
        code, out, err = run("spec-question", TICKET, "--question", QUESTION, project=self.project)
        self.assertEqual(code, 0, out + err)
        code, out, err = run("spec-answer", TICKET, "--by", "Dana Smith", "--answer", answer, project=self.project)
        self.assertEqual(code, 0, out + err)
        return json.loads(out)

    def amend(self, *extra, text=AMENDED, summary="FR-09 moved to SLICE-005."):
        self.spec.write_text(text, encoding="utf-8")
        return run("spec-amend", TICKET, "--summary", summary, *extra, project=self.project)

    def plan(self, plan=PLAN_AMENDED):
        contract = self.work / "proto/openapi/members.yaml"
        contract.parent.mkdir(parents=True, exist_ok=True)
        contract.write_text("openapi: 3.1.0\n")
        (self.root / "plan.md").write_text(plan, encoding="utf-8")
        return run("check-plan", TICKET, project=self.project)

    def refusals(self):
        path = self.root / "lifecycle.jsonl"
        events = [json.loads(line) for line in path.read_text().splitlines()] if path.is_file() else []
        return [(e["data"].get("gate"), e["data"].get("reason_code")) for e in events
                if e["type"] == "gate.evaluated" and e["data"].get("outcome") == "refuse"]

    def assert_finalized_like(self, text):
        """The spec file, the ticket folder's copy (spec.md) and spec_sha256 agree, exactly as finalize leaves them."""
        self.assertEqual(self.spec.read_text(encoding="utf-8"), text)
        self.assertEqual((self.root / "spec.md").read_text(encoding="utf-8"), text)
        self.assertEqual(self.state()["spec_sha256"], sha(text))


class SpecAnswerTest(AmendBase):
    def test_an_answer_opens_a_decision_that_may_amend_the_spec(self):
        result = self.answered()
        self.assertTrue(result["amendment_open"])
        decision = self.state()["amendment_open"]
        self.assertEqual((decision["by"], decision["words"], decision["question"]), ("Dana Smith", ANSWER, QUESTION))
        self.assertEqual(decision["recorded_by"], cell.RECORDED_VIA["terminal"])
        self.assertEqual(len(self.state()["spec_answers"]), 1)

    def test_the_product_manager_setting_keeps_the_answer_beside_the_spec(self):
        self.config("product-manager")
        result = self.answered()
        self.assertFalse(result["amendment_open"])
        self.assertNotIn("amendment_open", self.state())
        code, out, _ = run("amend-open", TICKET, "--by", "Dana Smith", "--words", "Drop FR-09 from this slice.", project=self.project)
        self.assertEqual(code, 2)

    def test_ask_still_opens_the_decision(self):
        self.config("ask")
        self.assertTrue(self.answered()["amendment_open"])


class SpecAmendTest(AmendBase):
    def test_a_decision_amends_the_spec_on_the_record(self):
        self.answered()
        code, out, err = self.amend("--moved", "FR-09=SLICE-005")
        self.assertEqual(code, 0, out + err)
        result = json.loads(out[out.index("{"):])
        self.assertEqual((result["status"], result["amendment"], result["label"]), ("AMENDED", 1, "SLICE-001 r1 + amendment 1"))
        self.assertEqual((result["ids_removed"], result["moved"]), (["FR-09"], [{"ids": ["FR-09"], "to": "SLICE-005"}]))
        state = self.state()
        self.assertNotIn("amendment_open", state)
        entry = state["amendments"][0]
        self.assertEqual((entry["n"], entry["by"], entry["words"], entry["base_revision"], entry["drafted_by"]),
                         (1, "Dana Smith", ANSWER, 1, "the contract engineer"))
        self.assertEqual((entry["told"], entry["undone"], entry["moved"]), (None, None, [{"ids": ["FR-09"], "to": "SLICE-005", "told": None}]))
        self.assertEqual(entry["from_sha256"], sha(SPEC))
        self.assertIn("-- **FR-09:**", entry["diff"])
        text = self.spec.read_text(encoding="utf-8")
        self.assertTrue(text.startswith(AMENDED.rstrip("\n")))
        self.assertIn("## Amendments", text)
        self.assertEqual(entry["to_sha256"], sha(text))
        self.assert_finalized_like(text)
        export = json.loads((self.root / "spec.json").read_text())
        self.assertNotIn("FR-09", [item["id"] for item in export["functional_requirements"]])
        self.assertEqual(export["amendments"], [{"n": 1, "by": "Dana Smith", "at": entry["at"], "summary": "FR-09 moved to SLICE-005.",
                                                 "moved": [{"ids": ["FR-09"], "to": "SLICE-005"}]}])
        subject = git(self.work, "log", "-1", "--format=%s").stdout.strip()
        self.assertEqual(subject, "SLICE-001 r1 + amendment 1: FR-09 moved to SLICE-005.")
        self.assertEqual((entry["commit"], state["spec_commit"]), (git(self.work, "rev-parse", "HEAD").stdout.strip(),) * 2)
        self.assertTrue(cell.is_spec_commit(state, subject))
        self.assertEqual((self.root / "amendments/1/before.md").read_text(), SPEC)
        code, out, _ = run("validate", TICKET, "--ready", project=self.project)
        self.assertEqual(code, 0, out)
        self.assertNotIn("Amendments", out, "MACH's own section is neither extra nor read as requirements")
        code, out, _ = run("status", TICKET, project=self.project)
        self.assertEqual(json.loads(out)["spec_label"], "SLICE-001 r1 + amendment 1")
        code, out, _ = self.plan()
        self.assertEqual(code, 0, out)

    def test_only_a_persons_decision_amends(self):
        code, out, err = self.amend()
        self.assertEqual(code, 2)
        self.assertIn("Only a person's decision amends a spec", err)
        self.assertEqual(self.refusals()[-1], ("plan.spec", "no-decision"))
        self.assertNotIn("amendments", self.state())

    def test_an_edit_finalize_would_refuse_records_nothing(self):
        self.answered()
        broken = AMENDED.replace("SHALL reserve", "shall reserve")
        before = self.state()
        code, out, _ = self.amend(text=broken)
        self.assertEqual(code, 1)
        self.assertIn("[rfc2119-case]", out)
        self.assertIn("Nothing was recorded", out)
        self.assertEqual(self.spec.read_text(), broken, "the engineer's edit is left as it was")
        after = self.state()
        self.assertEqual((after["spec_sha256"], after.get("amendments"), after["amendment_open"]), (before["spec_sha256"], None, before["amendment_open"]))
        self.assertEqual((self.root / "spec.md").read_text(), SPEC)
        self.assertEqual(self.refusals()[-1], ("plan.spec", "amendment-invalid"))

    def test_a_moved_id_must_leave_the_spec_and_go_to_another_slice(self):
        self.answered()
        code, out, _ = self.amend("--moved", "FR-08=SLICE-005")
        self.assertEqual(code, 1)
        self.assertIn("the amended spec still has it", out)
        code, out, _ = self.amend("--moved", "FR-77=SLICE-005")
        self.assertEqual(code, 1)
        self.assertIn("did not have before", out)
        for bad in ("FR-09=SLICE-001", "FR-09=elsewhere", "FR-09"):
            with self.subTest(bad=bad):
                code, _, err = self.amend("--moved", bad)
                self.assertEqual(code, 2, err)
        self.assertNotIn("amendments", self.state())

    def test_an_unchanged_spec_is_not_an_amendment(self):
        self.answered()
        code, _, err = self.amend(text=SPEC)
        self.assertEqual(code, 2)
        self.assertIn("plan without amending", err)

    def test_the_persons_words_cannot_break_the_table(self):
        self.answered(answer="Move it | all of it\nto SLICE-005 <now> TODO `x` " + "long " * 400)
        code, out, err = self.amend()
        self.assertEqual(code, 0, out + err)
        rows = [line for line in self.spec.read_text().splitlines() if line.startswith("| 1 ")]
        self.assertEqual(len(rows), 1)
        self.assertEqual(rows[0].count("|"), 6)
        self.assertNotIn("<now>", rows[0])
        self.assertLess(len(rows[0]), 1300)
        code, out, _ = run("validate", TICKET, "--ready", project=self.project)
        self.assertEqual(code, 0, out)

    def test_a_replan_keeps_the_amendment(self):
        self.answered()
        self.assertEqual(self.amend("--moved", "FR-09=SLICE-005")[0], 0)
        amended = self.spec.read_text()
        self.assertEqual(self.plan()[0], 0)
        code, out, err = run("replan", TICKET, "--reason", "the plan is wrong", project=self.project)
        self.assertEqual(code, 0, out + err)
        self.assert_finalized_like(amended)


class AmendUndoTest(AmendBase):
    def test_undo_puts_the_spec_back_with_a_new_commit(self):
        self.answered()
        self.assertEqual(self.amend("--moved", "FR-09=SLICE-005")[0], 0)
        amended_commit = self.state()["amendments"][0]["commit"]
        self.assertEqual(self.plan()[0], 0)
        code, out, err = run("amend-undo", TICKET, "--by", "Lee Park", "--words", "Keep FR-09 here after all.", project=self.project)
        self.assertEqual(code, 0, out + err)
        result = json.loads(out[out.index("{"):])
        self.assertEqual((result["status"], result["amendment"], result["label"], result["stage"]), ("UNDONE", 1, "SLICE-001 r1", "spec-ready"))
        self.assertIn("replanned", result)
        self.assert_finalized_like(SPEC)
        state = self.state()
        self.assertEqual((state["stage"], state["amendments"][0]["undone"]["by"]), ("spec-ready", "Lee Park"))
        export = json.loads((self.root / "spec.json").read_text())
        self.assertIn("FR-09", [item["id"] for item in export["functional_requirements"]])
        self.assertNotIn("amendments", export)
        self.assertEqual(git(self.work, "merge-base", "--is-ancestor", amended_commit, "HEAD").returncode, 0, "history is never rewritten")
        self.assertEqual(git(self.work, "log", "-1", "--format=%s").stdout.strip(), "SLICE-001 r1 + amendment 1 undone: by Lee Park")
        self.assertFalse((self.root / "plan.md").exists())
        code, _, _ = run("amend-undo", TICKET, "--by", "Lee Park", project=self.project)
        self.assertEqual(code, 2)

    def test_undo_is_a_persons_decision(self):
        self.answered()
        self.assertEqual(self.amend()[0], 0)
        with mock.patch.dict(os.environ, {"MACH_EXECUTION_ID": "exec-1"}):
            code, _, err = run("amend-undo", TICKET, "--by", "Lee Park", project=self.project)
        self.assertEqual(code, 2)
        self.assertIn("nobody is here to decide", err)
        self.assertEqual(self.refusals()[-1], ("plan.spec", "person-only"))


class AmendOpenTest(AmendBase):
    def test_a_decision_sets_a_plan_aside(self):
        self.assertEqual(self.plan(PLAN)[0], 0)
        self.assertEqual(self.state()["stage"], "planned")
        code, out, err = run("amend-open", TICKET, "--by", "Dana Smith", "--words", "FR-09 moves to SLICE-005.", "--via", "floor", project=self.project)
        self.assertEqual(code, 0, out + err)
        result = json.loads(out)
        self.assertEqual((result["status"], result["stage"]), ("RECORDED", "spec-ready"))
        self.assertIn("replanned", result)
        state = self.state()
        self.assertEqual((state["stage"], state["amendment_open"]["recorded_by"]), ("spec-ready", cell.RECORDED_VIA["floor"]))
        self.assertFalse((self.root / "plan.md").exists())
        self.assertEqual(self.amend("--moved", "FR-09=SLICE-005")[0], 0)

    def test_refusals_say_what_to_do(self):
        with mock.patch.dict(os.environ, {"MACH_EXECUTION_ID": "exec-1"}):
            code, _, err = run("amend-open", TICKET, "--by", "Dana", "--words", "Drop FR-09 from it.", project=self.project)
        self.assertEqual(code, 2)
        self.assertEqual(self.refusals()[-1], ("plan.spec", "person-only"))
        run("spec-question", TICKET, "--question", QUESTION, project=self.project)
        code, _, err = run("amend-open", TICKET, "--by", "Dana", "--words", "Drop FR-09 from it.", project=self.project)
        self.assertEqual(code, 2)
        self.assertIn("spec-answer", err)
        self.update(product=None)
        code, _, err = run("amend-open", TICKET, "--by", "Dana", "--words", "Drop FR-09 from it.", project=self.project)
        self.assertEqual(code, 2)
        self.assertIn("finalize", err)
        for _, reason in self.refusals():
            self.assertRegex(reason, r"^[a-z]+(?:-[a-z]+)*$")

    def test_a_judged_ticket_is_not_set_aside(self):
        self.assertEqual(self.plan(PLAN)[0], 0)
        (self.root / "review").mkdir()
        code, _, err = run("amend-open", TICKET, "--by", "Dana", "--words", "Drop FR-09 from it.", project=self.project)
        self.assertEqual(code, 2)
        self.assertIn("new ticket", err)
        self.assertNotIn("amendment_open", self.state())
        self.assertEqual(self.state()["stage"], "planned")


class CheckPlanGateTest(AmendBase):
    def test_every_id_is_given_to_a_test_task(self):
        only_impl = PLAN.replace("FR-08, FR-09, INV-03)", "FR-08, INV-03)").replace("(FR-06, FR-08)\n", "(FR-06, FR-08, FR-09)\n")
        code, out, _ = self.plan(only_impl)
        self.assertEqual(code, 1, out)
        self.assertIn("given to no [test] task: FR-09", out)
        self.assertIn("cell.py spec-question", out)

    def test_a_hardening_ticket_is_held_as_finish_holds_it(self):
        inbox = self.project / ".factory" / "inbox"
        inbox.mkdir(parents=True, exist_ok=True)
        (inbox / f"{TICKET}.json").write_text(json.dumps({"labels": [cell.HARDENING_LABEL]}))
        only_impl = PLAN.replace("FR-08, FR-09, INV-03)", "FR-08, INV-03)").replace("(FR-06, FR-08)\n", "(FR-06, FR-08, FR-09)\n")
        code, out, _ = self.plan(only_impl)
        self.assertEqual(code, 0, out)

    def test_an_unused_decision_is_cleared_when_the_plan_is_accepted(self):
        self.answered(answer="Keep FR-09 here; it is fine as written.")
        code, out, _ = self.plan(PLAN)
        self.assertEqual(code, 0, out)
        self.assertEqual(json.loads(out[out.index("{"):])["amendment_cleared"]["by"], "Dana Smith")
        self.assertNotIn("amendment_open", self.state())


if __name__ == "__main__":
    unittest.main()
