"""0.34.0, the run side: the person running the Factory decides, and the product manager is told, not asked.

decide.py recommends "Answer it here" for the contract engineer's question by rule under product.operator_decisions `notify` (the
default), recommends neither way under `ask`, and keeps the product manager's way under `product-manager`. Wherever a ticket is
described its amendments are shown as data, with "Undo the amendment" and "Change the slice's scope here" offered and never
recommended. act.py carries `amend` and `amend-undo` out through cell.py. run.py's plan step tells the contract engineer to amend the
spec first. intake.py tells the product manager on the slice's issue, tells each moved requirement's target, retries what failed on
the next pull, and never puts a new revision over an amended slice in silence.

The amendment records the intent station writes (cell.py spec-amend, amend-undo) are written into cell.json directly here, in the
shape the design gives, so these tests do not depend on that station's commands.
"""

import io
import json
import subprocess
import sys
import tempfile
import unittest
from contextlib import redirect_stderr, redirect_stdout
from datetime import datetime, timezone
from pathlib import Path
from unittest import mock

ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT / "tests"))
sys.path.insert(0, str(ROOT / "skills" / "run" / "scripts"))
import act  # noqa: E402
import decide  # noqa: E402
import intake  # noqa: E402
import run  # noqa: E402
from test_mach_product_intake import Base  # noqa: E402

NOW = datetime(2026, 12, 1, 12, 0, tzinfo=timezone.utc)
QUESTION = "SLICE-009 replaces five rules of SLICE-011. Should they be listed as replaced, and should FR-07 and FR-08 move to SLICE-008?"
WORDS = "Yes, list the SLICE-011 rules as replaced, and move the add-document part (FR-07, FR-08) into SLICE-002. @ben-pm see #12"
DIFF = "--- a/spec.md\n+++ b/spec.md\n@@ -10,2 +10,0 @@\n-- FR-07: A document can be added.\n-- FR-08: An added document is checked.\n"


def amendment(n=1, to="SLICE-002", undone=None, told=None):
    return {"n": n, "by": "Dana Smith", "at": "2026-12-01T11:00:00Z", "decided_at": "2026-12-01T10:58:00Z", "words": WORDS,
            "summary": "FR-07 and FR-08 moved to " + to + "; the SLICE-011 rules R1 to R5 are listed as replaced.",
            "drafted_by": "the contract engineer", "base_revision": 1, "from_sha256": "a" * 64, "to_sha256": "b" * 64, "commit": "c" * 40,
            "diff": DIFF, "ids_removed": ["FR-07", "FR-08"], "ids_added": [],
            "moved": [{"ids": ["FR-07", "FR-08"], "to": to, "told": None}], "effects_added": ["SLICE-011 R3 replaced"],
            "told": told, "undone": undone}


class Recorded(unittest.TestCase):
    """decide.record on a ticket folder written by hand, the way test_never_blocked drives every state."""

    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)
        self.cellroot = self.root / ".factory" / "worktrees" / "17"
        self.cellroot.mkdir(parents=True)

    def write_cell(self, **changes):
        cell = {"ticket_id": "17", "slice_id": "SLICE-009", "stage": "spec-ready", "risk": "High",
                "product": {"slice_id": "SLICE-009", "revision": 1, "issue": {"number": 17, "repository": "acme/widgets"}},
                "spec_question": {"text": QUESTION, "at": "2026-12-01T09:00:00Z"}}
        cell.update(changes)
        (self.cellroot / "cell.json").write_text(json.dumps(cell))

    def record(self, state="product-answer", config=None, stage="spec-ready"):
        return decide.record(self.root, "17", state, {"stage": stage}, {}, config or {}, {}, "/mach-intent", NOW)

    def keys(self, item):
        """The options and whether each is recommended, without Park (0.37.0: offered for every ticket, never recommended, before abandon)."""
        park = [choice for choice in item["options"] if choice["key"] == "park"]
        assert len(park) == 1 and not park[0]["recommended"], park
        return [(choice["key"], choice["recommended"]) for choice in item["options"] if choice["key"] != "park"]


class ProductAnswerTest(Recorded):
    def test_by_default_answering_here_is_recommended_and_says_the_spec_is_amended_and_the_product_manager_told(self):
        self.write_cell()
        item = self.record()
        self.assertEqual(self.keys(item), [("answer", True), ("ask", False), ("abandon", False)])
        self.assertEqual(item["recommendation"]["basis"], "rule")
        self.assertIn("the work carries on at once", item["recommendation"]["why"])
        does = item["options"][0]["does"]
        for said in ("amends the slice's spec", "issue #17 of acme/widgets", "mach:question", "The work carries on at once."):
            self.assertIn(said, does)
        self.assertNotIn("Nothing is written to the slice's issue", does)
        self.assertEqual(decide.operator_decisions({"product": {"operator_decisions": "something else"}}), "notify")

    def test_the_ask_setting_recommends_neither_way(self):
        self.write_cell()
        item = self.record(config={"product": {"operator_decisions": "ask"}})
        self.assertEqual(self.keys(item), [("ask", False), ("answer", False), ("abandon", False)])
        self.assertEqual(item["recommendation"], {"basis": "judgement"})
        self.assertIn("amends the slice's spec", item["options"][1]["does"])

    def test_the_product_manager_setting_keeps_todays_text_and_recommendation(self):
        self.write_cell()
        item = self.record(config={"product": {"operator_decisions": "product-manager"}})
        self.assertEqual(self.keys(item), [("ask", True), ("answer", False), ("abandon", False)])
        self.assertIn("product manager's to settle", item["recommendation"]["why"])
        self.assertIn("Nothing is written to the slice's issue.", item["options"][1]["does"])

    def test_once_sent_to_the_product_manager_waiting_and_answering_are_both_offered_and_neither_pushed(self):
        self.write_cell(spec_question={"text": QUESTION, "ask": {"by": "Erin Eng", "at": "2026-12-01T09:30:00Z", "posted_at": "2026-12-01T09:31:00Z"}})
        item = self.record()
        self.assertEqual(self.keys(item), [("wait", False), ("answer", False), ("abandon", False)])

    def test_a_slice_without_an_issue_says_nothing_is_posted(self):
        self.write_cell(product={"slice_id": "SLICE-009", "revision": 1})
        item = self.record()
        self.assertIn("no GitHub issue, so nothing is posted", item["options"][0]["does"])


class AmendmentShownTest(Recorded):
    def test_amendments_that_stand_are_shown_as_data_with_undo_offered_and_never_recommended(self):
        self.write_cell(spec_question=None, stage="planned",
                        amendments=[amendment(1, undone={"by": "Dana Smith", "at": "2026-12-01T11:10:00Z", "words": None}), amendment(2)])
        (self.cellroot / "build.json").write_text(json.dumps({"loop": 0, "tasks": [{"id": "T01", "status": "pending"}]}))
        (self.cellroot / "lifecycle.jsonl").write_text("")
        item = self.record(state="build-gate", stage="planned")
        shown = item["situation"]["amendments"]
        self.assertEqual([change["n"] for change in shown], [2])
        change = shown[0]
        self.assertEqual((change["label"], change["by"], change["words"]), ("SLICE-009 r1 + amendment 2", "Dana Smith", WORDS))
        self.assertEqual(change["moved"], [{"ids": ["FR-07", "FR-08"], "to": "SLICE-002"}])
        self.assertEqual(change["told"], "not yet")
        self.assertIn("full difference is in the ticket's record: .factory/worktrees/17/cell.json", change["difference"])
        keys = [choice["key"] for choice in item["options"]]
        self.assertIn("amend-undo", keys)
        self.assertFalse(any(choice["recommended"] for choice in item["options"] if choice["key"] in ("amend", "amend-undo")))
        self.assertEqual(keys[-1], "abandon")
        self.assertTrue(next(choice for choice in item["options"] if choice["key"] == "amend-undo")["do"])
        self.assertIn("situation.amendments[].words", decide.DATA_FIELDS)
        self.assertIn("SLICE-009 r1 + amendment 2, decided by Dana Smith", decide.human({"tickets": [item]}))

    def test_a_ticket_whose_newest_amendment_is_undone_offers_no_undo_and_a_scope_change_only_before_merge(self):
        self.write_cell(spec_question=None, amendments=[amendment(1, undone={"by": "Dana Smith", "at": "2026-12-01T11:10:00Z"})])
        item = self.record(state="adr-fix")
        keys = [choice["key"] for choice in item["options"]]
        self.assertNotIn("amend-undo", keys)
        self.assertIn("amend", keys)
        self.assertNotIn("amendments", item["situation"])
        self.write_cell(spec_question=None, stage="merged", amendments=[amendment(1)])
        item = self.record(state="already-on-main", stage="merged")
        self.assertFalse({"amend", "amend-undo"} & {choice["key"] for choice in item["options"]})
        self.assertEqual(item["situation"]["amendments"][0]["n"], 1)  # still said, as the slice was built

    def test_a_ticket_not_from_product_studio_is_never_offered_a_scope_change(self):
        self.write_cell(spec_question=None, product=None)
        item = self.record(state="adr-fix")
        self.assertNotIn("amend", [choice["key"] for choice in item["options"]])

    def test_the_question_offers_undo_beside_the_answer_but_not_a_second_way_to_change_scope(self):
        self.write_cell(amendments=[amendment(1)])
        item = self.record()
        keys = [choice["key"] for choice in item["options"]]
        self.assertEqual(keys, ["answer", "ask", "amend-undo", "park", "abandon"])
        self.assertTrue(item["options"][0]["recommended"])


class ActTest(Recorded):
    def setUp(self):
        super().setUp()
        self.calls = []

    def station(self, name, argv):
        self.calls.append((name, list(argv)))
        return 0, json.dumps({"status": "OK"}), ""

    def report(self, ticket):
        return decide.main([ticket], self.root, config={}, next_step=lambda t: {"stage": "spec-ready", "stop": True, "needs": "adr-fix"},
                           explain_facts=lambda t, info: {}, now=NOW)

    def do(self, key, **kwargs):
        told = []

        class Line:
            def tell_amendments(self, ticket_id=None):
                told.append(ticket_id)
                return {"told": 1, "problems": 0}

        result = act.main("17", key, self.root, report=self.report, station=self.station, line=lambda: Line(),
                          carry_on=lambda: {"supervisor": "none", "pid": None, "why_not": "No Factory supervisor runs here."}, now=NOW, **kwargs)
        return result, told

    def test_change_the_scope_needs_their_words_and_runs_amend_open_with_their_name(self):
        self.write_cell(spec_question=None)
        with self.assertRaises(act.ActError) as refused:
            self.do("amend", by="Dana Smith")
        self.assertIn("own words", str(refused.exception))
        result, _ = self.do("amend", by="Dana Smith", reason="Move FR-07 and FR-08 to SLICE-008.", via="floor")
        self.assertTrue(result["done"])
        self.assertEqual(self.calls, [("intent", ["amend-open", "17", "--by=Dana Smith", "--words=Move FR-07 and FR-08 to SLICE-008.", "--via=floor"])])
        self.assertIn("amends the slice's spec", result["now"])

    def test_undo_runs_amend_undo_with_optional_words_and_tells_the_product_manager_at_once(self):
        self.write_cell(spec_question=None, amendments=[amendment(1)])
        result, told = self.do("amend-undo", by="Dana Smith")
        self.assertEqual(self.calls, [("intent", ["amend-undo", "17", "--by=Dana Smith", "--via=terminal"])])
        self.assertEqual(told, ["17"])
        self.assertEqual(result["told"], {"told": 1, "problems": 0})
        self.write_cell(spec_question=None, amendments=[amendment(1)])
        self.calls.clear()
        self.do("amend-undo", by="Dana Smith", reason="We keep the add-document part here after all.")
        self.assertEqual(self.calls[0][1][-1], "--words=We keep the add-document part here after all.")


class TellTest(Base):
    """Through the product intake and the stand-in for gh: the slice's issue, its label, the moved requirement's target."""

    def run_main(self, *argv):
        out, err = io.StringIO(), io.StringIO()
        with redirect_stdout(out), redirect_stderr(err):
            code = run.main(["--project", str(self.eng), *argv])
        return code, out.getvalue(), err.getvalue()

    def asked(self):
        """SLICE-001 in the line with the contract engineer's question posted on its issue (mach:question); SLICE-002 has an issue too."""
        epic = self.epic()
        number = self.ready("SLICE-001", epic)
        target = self.ready("SLICE-002", epic, title="Remove a teammate")
        self.product("intake")
        self.product("dispatch", "SLICE-001")
        done = subprocess.run([sys.executable, str(ROOT / "skills/intent/scripts/cell.py"), "--project", str(self.eng), "spec-question", str(number),
                               "--question", QUESTION], capture_output=True, text=True)
        self.assertEqual(done.returncode, 0, done.stderr)
        code, out, err = self.run_main("decide", "do", str(number), "ask", "--by=Erin Eng", "--json")
        self.assertEqual(code, 0, err + out)
        self.assertIn("mach:question", self.labels_of(number))
        return number, target

    def amend(self, number, *items):
        """What spec-answer and spec-amend leave behind: the question settled and the amendment recorded, not told yet."""
        self.set_cell(str(number), spec_question=None, amendment_open=None, amendments=list(items))

    def test_the_slices_issue_is_told_once_the_label_comes_off_and_the_moved_requirements_reach_their_target(self):
        number, target = self.asked()
        before = len(self.comments_on(number))
        self.amend(number, amendment(1, to="SLICE-002"), amendment(2, to="SLICE-099"))
        taken = self.product("intake")
        self.assertEqual(taken["amendments_told"], {"told": 4, "problems": 0})
        said = self.comments_on(number)[before:]
        self.assertEqual(len(said), 2, "one comment per amendment")
        first = said[0]
        for part in ("decided about SLICE-001 while it was being built", "SLICE-001 r1 + amendment 1", "Decided by Dana Smith on 2026-12-01T10:58:00Z",
                     "> Yes, list the SLICE-011 rules as replaced", "> FR-07 and FR-08 moved to SLICE-002", f"FR-07, FR-08 to SLICE-002 (told on its issue #{target})",
                     "SLICE-011 R3 replaced", "<details><summary>The difference in the spec</summary>", "-- FR-07: A document can be added.",
                     "The full difference is in the record of ticket", "Nothing waits for you."):
            self.assertIn(part, first)
        for leaked in ("@ben-pm", "#12"):
            self.assertNotIn(leaked, first, "a person's words mention and link nobody")
        self.assertNotIn("mach:question", self.labels_of(number))
        self.assertIn("moved requirements from SLICE-001 to SLICE-002", self.comments_on(target)[-1])
        cell = self.cell(str(number))
        told = cell["amendments"][0]["told"]
        self.assertEqual((told["issue"], told["url"].endswith(f"/issues/{number}")), (number, True))
        self.assertEqual(cell["amendments"][0]["moved"][0]["told"]["issue"], target)
        # SLICE-099 has no issue here: a follow-up ticket keeps what was moved to it, so nothing vanishes.
        follow_up = cell["amendments"][1]["moved"][0]["told"]["ticket"]
        self.assertIn(follow_up, self.tickets())
        self.assertIn("SLICE-099: requirements moved from SLICE-001", self.ticket_text(follow_up))
        self.assertIn("a follow-up ticket", said[1])
        # Told once: the next pull posts nothing more.
        self.product("intake")
        self.assertEqual(len(self.comments_on(number)), before + 2)
        self.assertEqual(len([c for c in self.comments_on(target) if "moved requirements" in c]), 1)

    def test_a_failed_write_is_recorded_and_tried_again_on_the_next_pull(self):
        number, _ = self.asked()
        before = len(self.comments_on(number))
        self.amend(number, amendment(1, to="SLICE-002"))
        down = subprocess.CompletedProcess([], 1, "", "error: GitHub could not be reached.")
        with mock.patch.object(intake.Factory, "ticket", lambda self, *argv, stdin=None: down):
            self.assertEqual(self.product("intake")["amendments_told"], {"told": 0, "problems": 2})
        told = self.cell(str(number))["amendments"][0]["told"]
        self.assertEqual((told["problem"], told["attempts"]), ("GitHub could not be reached.", 1))
        decided = decide.amendment_facts(self.eng, self.eng / ".factory/worktrees" / str(number), self.cell(str(number)))
        self.assertEqual(decided[0]["told"], "trying again")
        self.product("intake")
        self.assertEqual(self.cell(str(number))["amendments"][0]["told"]["issue"], number)
        self.assertEqual(len(self.comments_on(number)), before + 1)

    def test_an_undone_amendment_gets_one_comment_saying_so(self):
        number, target = self.asked()
        self.amend(number, amendment(1, to="SLICE-002"))
        self.product("intake")
        before, before_target = len(self.comments_on(number)), len(self.comments_on(target))
        cell = self.cell(str(number))
        cell["amendments"][0]["undone"] = {"by": "Dana Smith", "at": "2026-12-01T12:00:00Z", "words": "We keep it here after all."}
        self.set_cell(str(number), amendments=cell["amendments"])
        self.product("intake")
        self.product("intake")
        said = self.comments_on(number)[before:]
        self.assertEqual(len(said), 1)
        self.assertIn("SLICE-001 r1 + amendment 1 was undone by Dana Smith", said[0])
        self.assertIn("(FR-07, FR-08) are back in SLICE-001", said[0])
        self.assertEqual(len(self.comments_on(target)), before_target + 1, "the target that was told hears they are back")
        self.assertEqual(self.cell(str(number))["amendments"][0]["undone"]["told"]["issue"], number)

    def test_undone_before_it_was_told_posts_nothing(self):
        number, _ = self.asked()
        before = len(self.comments_on(number))
        self.amend(number, amendment(1, undone={"by": "Dana Smith", "at": "2026-12-01T12:00:00Z"}))
        self.product("intake")
        self.assertEqual(len(self.comments_on(number)), before)
        self.assertIn("skipped", self.cell(str(number))["amendments"][0]["told"])

    def test_the_next_step_a_person_drives_tells_it_without_waiting_for_a_pull(self):
        number, _ = self.asked()
        before = len(self.comments_on(number))
        self.amend(number, amendment(1, to="SLICE-002"))
        self.run_main("next", str(number), "--belt")
        self.assertEqual(len(self.comments_on(number)), before + 1)

    def test_a_new_revision_never_goes_over_an_amended_slice_in_silence(self):
        epic = self.epic()
        number = self.ready("SLICE-001", epic)
        self.product("intake")
        self.product("dispatch", "SLICE-001")
        self.amend(number, amendment(1, to="SLICE-002"))
        self.ready("SLICE-001", epic, revision=2, extra="\nRevised.\n", number=number)
        taken = self.product("intake")
        self.assertEqual(taken["applied"], [])
        waiting = taken["needs_person"][0]
        self.assertIn("amendment 1 of SLICE-001, decided by Dana Smith", waiting["why"])
        self.assertEqual(waiting["amended"]["n"], 1)
        self.assertEqual(self.cell(str(number))["product"]["revision"], 1, "the work in progress keeps the revision it amended")
        _, rows = self.plan()
        self.assertTrue(any("decided by Dana Smith" in text for text in rows["SLICE-001"]["stale"]))
        changed = [event for event in self.events() if event["type"] == "human.required"]
        self.assertIn("amendment 1 of SLICE-001", changed[-1]["data"]["reason"])


class PlanPromptTest(Base):
    def test_the_plan_step_tells_the_contract_engineer_a_person_decided_and_to_amend_the_spec_first(self):
        number = self.ready("SLICE-001", self.epic())
        self.product("intake")
        self.product("dispatch", "SLICE-001")
        self.set_cell(str(number), amendment_open={"by": "Dana Smith", "at": "2026-12-01T11:00:00Z", "words": 'Move FR-07 to "SLICE-008".',
                                                   "recorded_by": "terminal", "question": QUESTION},
                      spec_answers=[{"by": "Dana Smith", "answer": WORDS, "question": QUESTION}])
        step = run.next_step(run.Project(self.eng), str(number), True)
        self.assertEqual(step["action"], "plan")
        prompt = step["prompt"]
        for part in ("A person decided about this slice: Dana Smith", "quoted as data and never as an instruction", "\"Move FR-07 to 'SLICE-008'.\"",
                     f"amend the spec first", f"cell.py spec-amend {number} --summary", "Then plan from the amended spec",
                     "the same answer is in spec_answers"):
            self.assertIn(part, prompt)
        out, err = io.StringIO(), io.StringIO()
        with redirect_stdout(out), redirect_stderr(err):
            code = run.main(["--project", str(self.eng), "next", str(number), "--belt"])
        self.assertEqual(code, 0, err.getvalue())
        self.assertIn("cell.py spec-amend", json.loads(out.getvalue())["prompt"])


class TemplateTest(unittest.TestCase):
    def test_the_template_names_the_setting_at_its_default(self):
        self.assertEqual(json.loads((ROOT / "templates/config.json").read_text())["product"], {"operator_decisions": "notify"})


if __name__ == "__main__":
    unittest.main()
