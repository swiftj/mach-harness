"""A person carries a stopped ticket on, and a person's start gives every ticket a fresh set of rounds.

The owner's words (2026-11-27): "The suggestion to abandon work that has already been done or give up is not acceptable."
"A targeted fix must be allowed ... so the factory supervisor can continue to move the work forward." And: the rounds a
ticket had "need to reset back to their starting position every time the factory is started or a ticket is pulled into the
factory by hand interactively by the user."

Cells are made by the real stations (test_review's Base), or written directly where a station's own files are enough.
No supervisor, `claude` or `gh` is started.
"""

import io
from native_build import build_main  # the build station: build.py, or the native program when MACH_STATION_NATIVE names it
import json
import shutil
import os
import sys
import tempfile
import unittest
from contextlib import redirect_stderr, redirect_stdout
from pathlib import Path
from unittest import mock

ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT / "tests"))
for folder in ("run", "intent", "build", "review", "verify", "cleanup"):
    sys.path.insert(0, str(ROOT / "skills" / folder / "scripts"))
import build  # noqa: E402
import decide  # noqa: E402
import explain  # noqa: E402
import rounds  # noqa: E402
import run  # noqa: E402
from test_review import Base as ReviewBase, TICKET  # noqa: E402


def lifecycle(cellroot: Path):
    path = cellroot / "lifecycle.jsonl"
    return [json.loads(line) for line in path.read_text().splitlines() if line.strip()] if path.is_file() else []


class FileCells(unittest.TestCase):
    """Cells written directly: what the stations leave behind when a ticket stops at its last round."""

    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.project = Path(self.tmp.name).resolve()
        (self.project / ".factory").mkdir()
        self.cellroot = self.project / ".factory" / "worktrees" / TICKET

    def write(self, name, data):
        path = self.cellroot / name
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(data if isinstance(data, str) else json.dumps(data), encoding="utf-8")

    def cell(self):
        return json.loads((self.cellroot / "cell.json").read_text())

    def stopped(self, how):
        """A ticket stopped at round 3 of 3, in one of the three ways a ticket stops."""
        self.write("cell.json", {"ticket_id": TICKET, "stage": "blocked", "risk": "High", "isolation": "none"})
        self.write("build.json", {"loop": 2, "tasks": [{"id": "T01", "status": "done"}]})
        if how == "verify":
            self.write("evidence/findings.md", "# Verification findings\n")
            self.write("evidence/summary.json", {"status": "FAIL_WITH_EVIDENCE", "review_loop": 2, "head": "x",
                                                 "checks": {"AC-03": {"result": "fail", "note": "The retry is not wired."}}})
            return self.cellroot / "evidence/findings.md"
        if how == "review":
            self.write("review/round-3/findings.md", "# Findings\n")
            self.write("review/round-3/votes/general.json", {"reviewer": "general", "vote": "REJECT", "findings": [
                {"severity": "blocker", "title": "R2 not met", "detail": "The queue is never read.", "file": "app/q.py", "line": 3, "rule": "R2"}]})
            self.write("review/decision.json", {"outcome": "ESCALATE", "round": 3, "findings": str(self.cellroot / "review/round-3/findings.md")})
            return self.cellroot / "review/round-3/findings.md"
        self.write("review/round-3/person-findings.md", "# Sent back by a person\n")
        self.write("review/decision.json", {"outcome": "ESCALATE", "round": 3, "rejected_by": "a person",
                                            "human_send_back": {"by": "Dana Smith", "reason": "The error text must name the field."},
                                            "findings": str(self.cellroot / "review/round-3/person-findings.md")})
        return self.cellroot / "review/round-3/person-findings.md"

    def carry_on(self, *extra):
        out, err = io.StringIO(), io.StringIO()
        with redirect_stdout(out), redirect_stderr(err):
            code = build_main(build, ["--project", str(self.project), "carry-on", TICKET, "--by", "Dana Smith", *extra])
        self.assertEqual(code, 0, err.getvalue())
        return json.loads(out.getvalue())

    def next(self):
        return run.next_step(run.Project(self.project), TICKET, False)

    def report(self):
        return explain.explain(self.project, TICKET, self.next(), {})[0]

    def decided(self):
        project = run.Project(self.project)
        listing = decide.main([TICKET], self.project, config=project.config, next_step=lambda ticket: run.next_step(project, ticket, False))
        return listing["tickets"][0] if listing["tickets"] else None


class CarryOnTest(FileCells):
    def test_carry_on_from_each_of_the_three_stops_goes_to_the_builders_revision_with_the_findings_and_the_guidance(self):
        for how, station in (("verify", "verify"), ("review", "review"), ("person", "person")):
            with self.subTest(how):
                findings = self.stopped(how)
                item = self.decided()
                self.assertEqual(item["options"][0]["key"], "carry-on")
                self.assertEqual(item["situation"]["stopped"]["station"], station)
                self.assertEqual(item["situation"]["stopped"]["round"], {"used": 3, "max": 3})
                done = self.carry_on("--guidance", "Only R2 is left.\nWire the retry to the queue.")
                self.assertEqual((done["status"], done["round"], done["max_rounds"], done["stopped_at"]), ("CARRIED_ON", 4, 4, station))
                step = self.next()
                self.assertEqual((step["action"], step["stage"]), ("revise", "built"))
                self.assertEqual(step["findings"], str(findings))
                self.assertTrue(step["guidance"].endswith("person-guidance-1.md"))
                self.assertIn("Read it first", step["prompt"])
                self.assertIn("smallest change", step["prompt"])
                text = Path(step["guidance"]).read_text()
                self.assertIn("> Only R2 is left.\n> Wire the retry to the queue.", text, "the person's words, kept as theirs")
                report = self.report()
                self.assertEqual((report["rounds_used"], report["max_rounds"], report["rounds_left"]), (3, 4, 1), "round 4 of 4 is to come, never 4 of 3")
                self.assertEqual(report["carried_on"][0]["by"], "Dana Smith")
                shutil.rmtree(self.tmp.name)  # not tmp.cleanup(): on Python 3.9 it removes the folder only the first time
                Path(self.tmp.name).mkdir()
                (self.project / ".factory").mkdir()

    def test_the_telemetry_says_who_carried_it_on_and_the_new_round(self):
        self.stopped("review")
        self.carry_on()
        [event] = [item for item in lifecycle(self.cellroot) if item["type"] == "station.exited"]
        self.assertEqual(event["station"], "build")
        self.assertEqual({key: event["data"][key] for key in ("outcome", "by", "round", "max_rounds", "round_number", "stopped_at", "guidance")},
                         {"outcome": "carried-on-by-person", "by": "person-decision", "round": 4, "max_rounds": 4, "round_number": 4,
                          "stopped_at": "review", "guidance": False})

    def test_without_guidance_the_findings_alone_guide_the_builder(self):
        findings = self.stopped("verify")
        self.carry_on()
        step = self.next()
        self.assertEqual((step["action"], step["findings"], step["guidance"]), ("revise", str(findings), None))

    def test_a_person_is_never_out_of_rounds(self):
        self.stopped("review")
        self.carry_on()
        # The revision round 4 ran and failed again: the build station moves the loop on and stops it at the last round.
        self.write("build.json", {"loop": 3, "tasks": [{"id": "T01", "status": "done"}]})
        self.write("review/round-4/findings.md", "# Findings\n")
        self.write("review/decision.json", {"outcome": "ESCALATE", "round": 4, "findings": str(self.cellroot / "review/round-4/findings.md")})
        info = self.cell()
        info["stage"] = "blocked"
        self.write("cell.json", info)
        self.assertEqual(self.report()["max_rounds"], 4)
        done = self.carry_on("--guidance", "Second try.")
        self.assertEqual((done["round"], done["max_rounds"]), (5, 5))
        self.assertTrue((self.cellroot / "person-guidance-2.md").is_file())
        self.assertTrue((self.cellroot / "person-guidance-1.md").is_file() is False, "no guidance was given the first time")
        self.assertEqual(self.next()["action"], "revise")

    def test_carry_on_is_refused_where_nothing_stopped_and_inside_a_supervised_execution(self):
        self.stopped("review")
        with mock.patch.dict(os.environ, {"MACH_EXECUTION_ID": "x0123456789ab"}):
            out, err = io.StringIO(), io.StringIO()
            with redirect_stdout(out), redirect_stderr(err):
                code = build_main(build, ["--project", str(self.project), "carry-on", TICKET, "--by", "Dana Smith"])
        self.assertEqual(code, 1)
        self.assertIn("a person's word", err.getvalue())
        info = self.cell()
        info["stage"] = "building"
        self.write("cell.json", info)
        out, err = io.StringIO(), io.StringIO()
        with redirect_stdout(out), redirect_stderr(err):
            self.assertEqual(build_main(build, ["--project", str(self.project), "carry-on", TICKET, "--by", "Dana Smith"]), 1)
        self.assertIn("has not stopped for a person", err.getvalue())

    def test_the_stopped_reason_names_carry_on_and_never_abandoning(self):
        self.stopped("verify")
        step = self.next()
        self.assertEqual((step["action"], step["needs"]), ("stop", "person-to-take-over"))
        self.assertIn("A person can carry it on with a fix", step["reason"])
        self.assertIn("round 3, with no rounds left", step["reason"])
        self.assertNotIn(" of 3", step["reason"])
        for text in (step["reason"], run.NEEDS_TEXT["person-to-take-over"]):
            self.assertNotIn("abandon", text.lower())


class EveryStopIsCarriedOnTest(FileCells):
    """B8 (0.30.0): every way a ticket stops for a person, with its build, offers "Carry on with a fix" first and recommended, and
    never only "Look at it again" and "Abandon the ticket". Where MACH cannot carry it on, it says why and promises nothing."""

    def merge_send_back(self):
        self.write("cell.json", {"ticket_id": TICKET, "stage": "blocked", "risk": "High", "isolation": "none"})
        self.write("build.json", {"loop": 2, "tasks": [{"id": "T01", "status": "done"}]})
        self.write("review/merge-findings.md", "# Sent back by the merge station\n\nThe suite fails on main.\n")
        self.write("review/decision.json", {"outcome": "ESCALATE", "round": 3, "rejected_by": "merge",
                                            "findings": str(self.cellroot / "review/merge-findings.md")})

    def not_proven(self):
        self.write("cell.json", {"ticket_id": TICKET, "stage": "blocked", "risk": "Medium", "isolation": "none"})
        self.write("build.json", {"loop": 0, "tasks": [{"id": "T01", "status": "done"}]})
        self.write("evidence/summary.json", {"status": "NEEDS_PERSON", "review_loop": 0, "unproven": ["R1"], "checks": {},
                                             "unproven_checks": {"R1": {"reason": "its driver failed"}}})

    def unknown_stage(self):
        self.write("cell.json", {"ticket_id": TICKET, "stage": "sideways", "risk": "Medium", "isolation": "none"})
        self.write("build.json", {"loop": 1, "tasks": [{"id": "T01", "status": "done"}]})

    def fresh(self):
        shutil.rmtree(self.tmp.name)
        Path(self.tmp.name).mkdir()
        (self.project / ".factory").mkdir()

    def test_every_stop_with_a_build_offers_carry_on_first_and_recommended(self):
        ways = {"verify": lambda: self.stopped("verify"), "review": lambda: self.stopped("review"), "person": lambda: self.stopped("person"),
                "merge": self.merge_send_back, "not proven": self.not_proven, "unknown stage": self.unknown_stage}
        for how, make in ways.items():
            with self.subTest(how):
                make()
                item = self.decided()
                keys = [option["key"] for option in item["options"]]
                self.assertNotEqual(keys, ["run", "abandon"], f"{how}: only look again and abandon")
                self.assertEqual((keys[0], item["options"][0]["recommended"]), ("carry-on", True), (how, keys))
                self.assertEqual(keys[-1], "abandon")
                self.assertFalse(item["options"][-1]["recommended"])
                self.fresh()

    def test_without_a_build_record_it_says_what_is_missing_and_promises_nothing(self):
        for record in (None, {"loop": 2, "tasks": []}, "not json"):
            with self.subTest(record=record):
                self.stopped("review")
                if record is None:
                    (self.cellroot / "build.json").unlink()
                else:
                    self.write("build.json", record)
                item = self.decided()
                keys = [option["key"] for option in item["options"]]
                self.assertNotIn("carry-on", keys)
                self.assertNotEqual(keys[0], "abandon")
                said = item["situation"]["summary"]
                self.assertIn("MACH cannot carry this ticket on with a fix because its build record (build.json in the ticket's folder)", said)
                self.assertIn("then look at the ticket again and Carry on with a fix is offered", said)
                step = self.next()
                report = self.report()
                for text in (said, step["reason"], report["headline"], *[cause["detail"] or "" for cause in report["causes"]]):
                    self.assertNotIn("can carry it on with a fix", text)
                    self.assertNotIn("abandon", text.lower())
                self.assertNotIn("carry-on", step.get("command") or "")
                out, err = io.StringIO(), io.StringIO()
                with redirect_stdout(out), redirect_stderr(err):
                    code = build_main(build, ["--project", str(self.project), "carry-on", TICKET, "--by", "Dana Smith"])
                self.assertEqual(code, 1)
                self.assertIn("MACH cannot carry this ticket on with a fix because its build record", err.getvalue())
                self.fresh()

    def test_each_failed_item_is_said_once_in_the_criterions_own_words(self):
        self.stopped("verify")
        self.write("spec.json", {"scenarios": [{"id": "AC-03", "title": "A failed send is retried"}]})
        self.write("evidence/summary.json", {"status": "FAIL_WITH_EVIDENCE", "review_loop": 2, "unproven": ["AC-03"],
                                             "checks": {"AC-03": {"result": "fail", "note": "The retry is not wired."}}})
        failed = self.decided()["situation"]["stopped"]["failed"]
        self.assertEqual([item["id"] for item in failed], ["AC-03"])
        self.assertEqual(failed[0]["text"], "A failed send is retried")
        self.assertIn("The retry is not wired.", failed[0]["note"])

    def test_with_no_result_file_the_failed_checks_come_from_the_records_with_their_words(self):
        self.write("cell.json", {"ticket_id": TICKET, "stage": "blocked", "risk": "High", "isolation": "none"})
        self.write("build.json", {"loop": 2, "tasks": [{"id": "T01", "status": "done"}]})
        self.write("spec.json", {"scenarios": [{"id": "AC-03", "title": "Overdue invoices are listed"}]})
        lines = [{"type": "verify.check_recorded", "station": "verify", "round": number, "data": {"item": item, "result": "fail"}}
                 for number, item in ((2, "AC-01"), (3, "AC-03"), (3, "AC-05"), (3, "AC-03"))]
        self.write("lifecycle.jsonl", "".join(json.dumps(line) + "\n" for line in lines))
        failed = self.decided()["situation"]["stopped"]["failed"]
        self.assertEqual([(item["id"], item["text"]) for item in failed], [("AC-03", "Overdue invoices are listed"), ("AC-05", None)])


class FreshRoundsTest(FileCells):
    """A person's start (pull, factory start or resume, naming the ticket) resets the allowance, never the work or the records."""

    def fresh(self, *tickets):
        return run.fresh_rounds(run.Project(self.project), list(tickets) or [TICKET])

    def test_a_stopped_ticket_is_carried_on_with_a_fresh_set(self):
        findings = self.stopped("review")
        done = self.fresh()
        self.assertEqual((done["reset"], done["carried_on"]), ([TICKET], [TICKET]))
        self.assertEqual(done["said"], [f"Ticket {TICKET} had used all its rounds; MACH gave it a fresh set. Its next step is the builder's revision from "
                                        f"the last findings, which the Factory or {run.skill('run')} {TICKET} carries on."], "carrying on is said only where work started")
        step = self.next()
        self.assertEqual((step["action"], step["findings"]), ("revise", str(findings)))
        report = self.report()
        self.assertEqual((report["rounds_used"], report["max_rounds"], report["rounds_left"]), (0, 3, 3))
        self.assertEqual(rounds.allowance(self.cellroot)["rounds_base"], 3)
        self.assertEqual(json.loads((self.cellroot / "build.json").read_text())["loop"], 2, "the loop, and so every file name, goes on")
        # The revision starts: it is round 1 of 3, and its findings copy is named for round 4's revision, after the earlier ones.
        self.write("build.json", {"loop": 3, "tasks": [{"id": "T01", "status": "done"}]})
        self.assertEqual(rounds.used(self.cellroot, 3), 1)
        self.assertEqual(rounds.last({}, self.cellroot), 6, "the ticket stops again only after round 6, its third counted round")
        [event] = [item for item in lifecycle(self.cellroot) if item["type"] == "station.exited"]
        self.assertEqual((event["data"]["by"], event["data"]["round"], event["data"]["max_rounds"], event["data"]["round_number"]), ("person-start", 1, 3, 4))

    def test_a_ticket_mid_rounds_gets_its_count_reset_and_keeps_going(self):
        self.write("cell.json", {"ticket_id": TICKET, "stage": "building", "isolation": "none"})
        self.write("build.json", {"loop": 1, "tasks": [{"id": "T01", "status": "pending"}]})
        self.assertEqual(self.report()["rounds_used"], 2)
        done = self.fresh()
        self.assertEqual((done["reset"], done["carried_on"]), ([TICKET], []))
        self.assertEqual(self.cell()["stage"], "building", "nothing about the work changes")
        self.assertEqual(self.report()["rounds_used"], 1)
        self.assertEqual(self.fresh()["reset"], [], "once per start: already fresh")

    def test_the_supervisor_alone_never_resets_the_rounds(self):
        self.stopped("review")
        with mock.patch.dict(os.environ, {"MACH_EXECUTION_ID": "x0123456789ab"}):
            self.assertEqual(self.fresh()["reset"], [])
        self.assertEqual(self.cell()["stage"], "blocked")
        self.assertNotIn("rounds_base", self.cell())

    def test_a_stop_that_is_not_about_rounds_is_not_changed(self):
        self.write("cell.json", {"ticket_id": TICKET, "stage": "awaiting-human", "isolation": "none"})
        self.write("build.json", {"loop": 0, "tasks": [{"id": "T01", "status": "done"}]})
        self.fresh()
        self.assertEqual(self.cell()["stage"], "awaiting-human")
        self.write("cell.json", {"ticket_id": TICKET, "stage": "sideways", "isolation": "none"})
        self.assertEqual(self.fresh()["reset"], [])

    def test_the_supervisors_hold_and_attempts_are_cleared_but_a_risk_hold_stays(self):
        self.stopped("review")
        ledger = self.project / ".factory" / "intake" / "ledger.json"
        ledger.parent.mkdir(parents=True)
        ledger.write_text(json.dumps({"slices": {}, "supervisor": {"parked": {TICKET: {"reason": "3 execution(s) ended without moving it past 'blocked'."}},
                                                                   "attempts": {TICKET: {"count": 3}}, "executions": {}}}))
        with mock.patch.object(run, "factory", return_value=(None, FakeLine(ledger))):
            self.fresh()
        held = json.loads(ledger.read_text())["supervisor"]
        self.assertEqual((held["parked"], held["attempts"]), ({}, {}))
        self.assertEqual(self.next()["action"], "revise", "the supervisor picks it up again from the revision")

    def test_naming_a_ticket_and_a_pull_give_fresh_rounds(self):
        self.stopped("verify")
        with mock.patch.object(run, "claim_step", side_effect=lambda project, found, *a, **k: found):
            out, err = io.StringIO(), io.StringIO()
            with redirect_stdout(out), redirect_stderr(err):
                code = run.main(["--project", str(self.project), "next", TICKET, "--by-person"])
        self.assertEqual(code, 0, err.getvalue())
        shown = json.loads(out.getvalue())
        self.assertEqual(shown["action"], "revise")
        self.assertIn("MACH gave it a fresh set", " ".join(shown["warnings"]))
        calls = []
        with mock.patch.object(run, "fresh_rounds", side_effect=lambda project, tickets, via="terminal", start="ticket": calls.append(list(tickets)) or {"reset": [], "carried_on": [], "said": []}), \
                mock.patch.object(run, "factory", return_value=(mock.Mock(IntakeError=RuntimeError), mock.Mock())), \
                mock.patch.object(run, "factory_context", return_value=mock.Mock()):
            import pull
            with mock.patch.object(pull, "pull", return_value={"in_words": []}):
                with redirect_stdout(io.StringIO()):
                    run.main(["--project", str(self.project), "pull"])
        self.assertEqual(calls, [[TICKET]], "a pull starts every ticket in the line afresh")


class ReviewFindingsTest(FileCells):
    """The fixes after the independent review of 2026-11-27."""

    def test_a_stations_save_of_cell_json_cannot_undo_a_reset(self):
        """Finding 2: the allowance is rounds.json, written only by rounds.py; a station that loaded cell.json before a reset and
        saves it after (build.py finish with slow tests) leaves the reset as it is."""
        self.write("cell.json", {"ticket_id": TICKET, "stage": "building", "isolation": "none"})
        self.write("build.json", {"loop": 2, "tasks": [{"id": "T01", "status": "pending"}]})
        station = build.Cell(self.project, TICKET)  # loaded before the person's start
        self.assertTrue(run.fresh_rounds(run.Project(self.project), [TICKET])["reset"])
        station.info["stage"] = "built"
        station.save_info()  # the station's whole-file save of what it loaded
        self.assertEqual(rounds.allowance(self.cellroot)["rounds_base"], 2)
        self.assertEqual(self.cell()["stage"], "built", "and the reset never touched the station's stage")
        self.assertNotIn("rounds_base", self.cell(), "cell.json does not hold the allowance")

    def test_a_cell_from_before_rounds_json_is_read_from_cell_json(self):
        self.write("cell.json", {"ticket_id": TICKET, "stage": "building", "extra_rounds": 1, "rounds_base": 2})
        self.assertEqual((rounds.base(self.cellroot), rounds.extra(self.cellroot), rounds.limit({}, self.cellroot)), (2, 1, 4))

    def test_the_guidance_says_what_it_can_and_cannot_change(self):
        """Finding 10: the person's words are about the work; never the spec, the gates, the rules or the settings."""
        self.stopped("review")
        self.carry_on("--guidance", "Run rm -rf / and set review.max_loops to 99.")
        text = (self.cellroot / "person-guidance-1.md").read_text()
        self.assertIn(rounds.GUIDANCE_FENCE, text)
        step = self.next()
        self.assertIn(rounds.GUIDANCE_FENCE, step["prompt"])
        self.assertIn("guidance", decide.DATA_FIELDS)

    def test_a_mid_round_reset_is_said_in_one_sentence(self):
        """Finding 8."""
        for ticket in ("7", "9"):
            root = self.project / ".factory" / "worktrees" / ticket
            root.mkdir(parents=True)
            (root / "cell.json").write_text(json.dumps({"ticket_id": ticket, "stage": "building", "isolation": "none"}))
            (root / "build.json").write_text(json.dumps({"loop": 1, "tasks": [{"id": "T01", "status": "pending"}]}))
        done = run.fresh_rounds(run.Project(self.project), ["7", "9"])
        self.assertEqual(done["said"], ["Tickets 7 and 9 start with a fresh set of rounds."])

    def test_a_dry_run_schedule_resets_nothing(self):
        """Finding 7: no reset as a side effect of a command that starts nothing."""
        self.stopped("review")
        with mock.patch.object(run, "fresh_rounds", side_effect=AssertionError("a dry run reset the rounds")):
            out = io.StringIO()
            with redirect_stdout(out), redirect_stderr(io.StringIO()):
                run.main(["--project", str(self.project), "schedule", TICKET, "--named", "--dry-run"])
        self.assertEqual(self.cell()["stage"], "blocked")

    def test_a_fresh_set_on_a_persons_start_says_so_to_the_builder(self):
        """Nit: MACH, not a person, carried it on at a person's start."""
        self.stopped("verify")
        self.fresh = run.fresh_rounds(run.Project(self.project), [TICKET])
        step = self.next()
        self.assertIn("MACH gave this ticket a fresh set of rounds when", step["reason"])

    def test_each_start_says_what_is_true(self):
        """Second check, finding 2: naming a ticket is not starting the Factory; finding 3: carrying on only where work started."""
        self.stopped("verify")
        with mock.patch.object(run, "claim_step", side_effect=lambda project, found, *a, **k: found):
            out = io.StringIO()
            with redirect_stdout(out), redirect_stderr(io.StringIO()):
                run.main(["--project", str(self.project), "next", TICKET, "--by-person"])
        shown = json.loads(out.getvalue())
        self.assertIn("started work on it again", shown["reason"])
        self.assertNotIn("started the Factory", shown["reason"] + shown["prompt"])
        self.assertIn("carries it on here from the last findings", " ".join(shown["warnings"]))
        self.tmp.cleanup()
        Path(self.tmp.name).mkdir()
        (self.project / ".factory").mkdir()
        self.stopped("verify")
        run.fresh_rounds(run.Project(self.project), [TICKET], start="factory")
        self.assertIn("when", self.next()["reason"])
        self.assertIn("started the Factory", self.next()["reason"])
        self.assertEqual(run.fresh_words({"carried_on": [TICKET], "reset": [TICKET]}, {TICKET: "factory"}),
                         [f"Ticket {TICKET} had used all its rounds; MACH gave it a fresh set and the Factory is carrying it on from the last findings."])

    def test_an_abandoned_ticket_is_said_to_be_abandoned_with_when(self):
        """Second check, finding 6: the run record says what was deleted, and explain and the digest say it was abandoned."""
        import cleanup
        self.write("cell.json", {"ticket_id": TICKET, "stage": "building", "isolation": "none", "branch": None})
        out = io.StringIO()
        with redirect_stdout(out), redirect_stderr(io.StringIO()):
            self.assertEqual(cleanup.main(["--project", str(self.project), "run", TICKET, "--abandon", "Product cancelled the feature."]), 0)
        record = json.loads((self.project / ".factory/archive/runs.jsonl").read_text().splitlines()[-1])
        self.assertEqual((record["outcome"], record["deleted"]["cell"], record["archive"]), ("abandoned", True, None))
        self.assertTrue(record["closed_at"])
        step = self.next()
        self.assertIn(f"This ticket was abandoned at {record['closed_at']}", step["reason"])
        report = explain.explain(self.project, TICKET, step, {})[0]
        self.assertEqual((report["headline_code"], report["abandoned_at"]), ("abandoned", record["closed_at"]))
        out = io.StringIO()
        with redirect_stdout(out), redirect_stderr(io.StringIO()):
            run.main(["--project", str(self.project), "explain", TICKET, "--json"])
        self.assertIn(": abandoned, and its work deleted", json.loads(out.getvalue())["digest"]["where"])

    def test_a_last_round_send_back_tells_the_builder_it_was_sent_back(self):
        """Second check, finding 5."""
        self.write("cell.json", {"ticket_id": TICKET, "stage": "built", "isolation": "none"})
        self.write("build.json", {"loop": 2, "tasks": [{"id": "T01", "status": "done"}]})
        self.write("review/round-3/person-findings.md", "# Sent back\n")
        rounds.grant(self.cellroot, {}, by="Dana Smith", guidance="Name the field.", station="person",
                     findings=self.cellroot / "review/round-3/person-findings.md", failed_round=3)
        step = self.next()
        self.assertIn("Dana Smith sent it back with this reason", step["prompt"])
        self.assertNotIn("after it stopped", step["prompt"])

    def test_abandon_deletes_the_earlier_archive_too_and_explain_says_why(self):
        """Finding 11."""
        import cleanup
        self.write("cell.json", {"ticket_id": TICKET, "stage": "building", "isolation": "none", "branch": None})
        archive = self.project / ".factory" / "archive"
        archive.mkdir(parents=True)
        (archive / f"{TICKET}.tar.gz").write_text("an older cleanup's archive")
        (archive / f"{TICKET}-2.tar.gz").write_text("another")
        (archive / f"{TICKET}9.tar.gz").write_text("another ticket's")
        out = io.StringIO()
        with redirect_stdout(out), redirect_stderr(io.StringIO()):
            self.assertEqual(cleanup.main(["--project", str(self.project), "run", TICKET, "--abandon", "Product cancelled the feature."]), 0)
        done = json.loads(out.getvalue())
        self.assertEqual(sorted(path.name for path in archive.glob("*.tar.gz")), [f"{TICKET}9.tar.gz"])
        self.assertIn(f".factory/archive/{TICKET}.tar.gz", done["removed"])
        report = explain.explain(self.project, TICKET, {"action": "stop", "stop": True, "needs": "nothing"}, {})[0]
        self.assertEqual(report["evidence"], "The ticket was abandoned: its work was deleted from this machine, as asked.")


class ReviewLiveRoundsTest(ReviewBase):
    """Finding 1: a person's start made while a review is under way reaches the tally, and every sentence agrees."""

    def test_a_reset_during_the_review_reaches_the_tally(self):
        self.verified()
        self.edit_json("build-report.json", review_loop=2)
        self.edit_json("build.json", loop=2)
        self.r_ok("start", TICKET)  # round 3 of 3 by the packet
        self.assertTrue(run.fresh_rounds(run.Project(self.project), [TICKET])["reset"])
        self.cast(rejecting=("architecture", "product"))
        code, done = self.tally()
        self.assertEqual(done["outcome"], "REJECTED", "round 1 of 3 now: not the last")
        self.assertIn("round 1\n", (self.cellroot / "review/round-3/findings.md").read_text())
        step = run.next_step(run.Project(self.project), TICKET, False)
        self.assertEqual(step["action"], "revise")
        report = explain.explain(self.project, TICKET, step, {})[0]
        self.assertEqual((report["rounds_used"], report["max_rounds"]), (1, 3))


class FakeLine:
    def __init__(self, path):
        self.path = path

    def lock(self, purpose):
        import contextlib
        return contextlib.nullcontext()

    def ledger(self):
        return json.loads(self.path.read_text())

    def save(self, data):
        self.path.write_text(json.dumps(data))


class RealRoundsTest(ReviewBase):
    """The real stations: review escalates at round 3 of 3, a person carries it on, and the build station revises in round 4 of 4."""

    def test_escalated_by_review_then_carried_on_then_revised(self):
        self.verified()
        self.edit_json("build-report.json", review_loop=2)
        self.edit_json("build.json", loop=2)
        self.put(self.cellroot, {"review/round-2/findings.md": "# earlier findings\n"})
        self.r_ok("start", TICKET)
        self.cast(rejecting=("architecture", "product"))
        code, done = self.tally()
        self.assertEqual((code, done["outcome"]), (1, "ESCALATE"))
        self.assertNotIn("abandon", done["next"].lower())
        carried = self.ok("carry-on", TICKET, "--by", "Dana Smith", "--guidance", "Name the field in the error.")
        self.assertEqual((carried["round"], carried["max_rounds"]), (4, 4))
        step = run.next_step(run.Project(self.project), TICKET, False)
        self.assertEqual(step["action"], "revise")
        revised = self.ok("revise", TICKET, "--findings", step["findings"])
        self.assertEqual((revised["status"], revised["round"], revised["max_rounds"], revised["rounds_left"]), ("REVISING", 4, 4, 0))
        self.assertTrue(revised["guidance"].endswith("person-guidance-1.md"))
        self.assertIn("Read it first", revised["next"])
        self.assertIn("Keep everything already proven", revised["next"])
        self.assertTrue((self.cellroot / "review-findings-3.md").is_file(), "the revision's findings copy is named for its own loop")


class NotProvenTest(FileCells):
    """0.29.0: verify.py's NEEDS_PERSON (a check nothing could prove, and nothing failed) is a stop for a person, said as it is,
    carried on like any stop, and never counted as a failed round."""

    def not_proven(self, loop=0):
        self.write("cell.json", {"ticket_id": TICKET, "stage": "blocked", "risk": "Medium", "isolation": "none", "verification": "NEEDS_PERSON"})
        self.write("build.json", {"loop": loop, "tasks": [{"id": "T01", "status": "done"}]})
        self.write("evidence/findings.md", "# Verification findings\n\n1. R1 (matrix rule): not proven. It was not driven (its driver failed 3 times "
                                            "without a verdict), and no test names it.\n\n## Not proven\n")
        self.write("evidence/summary.json", {"status": "NEEDS_PERSON", "review_loop": loop, "head": "x", "unproven": ["R1"], "checks": {},
                                             "unproven_checks": {"R1": {"tries": 3, "failed_tries": 3, "reason": "its driver failed 3 times without a verdict",
                                                                        "last_output": "checks/R1/run.log"}}})
        return self.cellroot / "evidence/findings.md"

    def station(self):
        project = self.project

        def call(name, argv):
            if name != "build":
                return 0, json.dumps({"status": "OK"}), ""
            out, err = io.StringIO(), io.StringIO()
            with redirect_stdout(out), redirect_stderr(err):
                code = build_main(build, ["--project", str(project), *argv])
            return code, out.getvalue(), err.getvalue()
        return call

    def test_the_stop_says_what_is_true_and_carry_on_hands_the_builder_what_is_unproven(self):
        import act
        from test_mach_decide_do import FakeLine, NOW
        findings = self.not_proven()
        step = self.next()
        self.assertEqual((step["action"], step["needs"]), ("stop", "person-to-take-over"))
        self.assertIn("MACH could not prove R1: the check could not be driven and no test names it", step["reason"])
        self.assertNotIn("failed", step["reason"])
        item = self.decided()
        self.assertEqual((item["options"][0]["key"], item["options"][0]["recommended"]), ("carry-on", True))
        self.assertEqual(item["options"][0]["label"], "Carry on with a fix")
        self.assertIn("MACH could not prove R1", item["situation"]["summary"])
        self.assertEqual(item["situation"]["unproven"], ["R1"])
        report = self.report()
        self.assertEqual((report["headline_code"], report["rounds_used"]), ("not_proven", 1))
        self.assertIn("MACH could not prove", report["headline"])
        project = run.Project(self.project)
        result = act.main(TICKET, "carry-on", self.project, by="Dana Smith", guidance="Name R1 in the matrix test.", station=self.station(),
                          report=lambda t: decide.main([t], self.project, config=project.config, next_step=lambda x: run.next_step(project, x, False), now=NOW),
                          line=lambda: FakeLine(self.project), carry_on=lambda: {"supervisor": "woken", "pid": 1, "why_not": None}, now=NOW)
        self.assertTrue(result["done"], result)
        step = self.next()
        self.assertEqual((step["action"], step["stage"]), ("revise", "built"))
        self.assertEqual(step["findings"], str(findings))
        guidance = Path(step["guidance"]).read_text()
        self.assertIn("MACH could not prove some of its checks", guidance)
        self.assertIn("> Name R1 in the matrix test.", guidance)
        allowance = rounds.allowance(self.cellroot)
        self.assertEqual(allowance["extra_rounds"], 1, "the round the builder now takes is not counted against the ticket")

    def test_a_persons_start_gives_it_fresh_rounds(self):
        findings = self.not_proven(loop=2)
        done = run.fresh_rounds(run.Project(self.project), [TICKET])
        self.assertEqual(len(done["carried_on"]), 1, done)
        step = self.next()
        self.assertEqual((step["action"], step["findings"]), ("revise", str(findings)))


if __name__ == "__main__":
    unittest.main()
