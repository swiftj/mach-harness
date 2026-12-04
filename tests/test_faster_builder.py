"""Tests for MACH 0.38.0, a faster builder: the build brief (build-brief.md, `brief` and `adrs_for_task` in `next`), the default
for factory.max_builders and the `lanes.waiting` record with its sentence, and the builder's model (Opus by default, the
verifier and the review seats unchanged, the doctor's advisory row)."""

import io
import json
import re
import sys
import unittest
from contextlib import redirect_stderr, redirect_stdout
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT / "skills" / "build" / "scripts"))
sys.path.insert(0, str(ROOT / "skills" / "intent" / "scripts"))
sys.path.insert(0, str(ROOT / "skills" / "run" / "scripts"))
sys.path.insert(0, str(ROOT / "tests"))
import build  # noqa: E402
import doctor  # noqa: E402
import explain  # noqa: E402
import models  # noqa: E402
import run  # noqa: E402
import timing  # noqa: E402
import test_build  # noqa: E402
import test_build_lanes as lanes_fixture  # noqa: E402
import test_run  # noqa: E402
from test_build import IMPL, PLAN, RED_TEST, git  # noqa: E402
from test_build_lanes import HOLDER, L1, THREE_LANES, TICKET  # noqa: E402


def adr_text(title, applies, decision, consequences="Nothing else changes."):
    return "\n".join(["---", "status: accepted", "date: 2026-12-01", "applies-to:", *[f"  - {item}" for item in applies], "---", "",
                      f"# {title}", "", "## Context and Problem Statement", "", "CONTEXT-MARKER: why this was needed, at length.", "",
                      "## Considered Options", "", "- OPTIONS-MARKER one", "- the other", "",
                      "## Decision Outcome", "", decision, "", "### Consequences", "", "CONSEQUENCE-MARKER " + consequences, ""])


LONG_DECISION = "\n".join(f"Line {n} of the services decision: every service lives in app/ and takes its clock as an argument." for n in range(1, 41))
ADRS = {
    "docs/adr/0001-services-in-app.md": adr_text("Services live in app/", ["path:app/**"], LONG_DECISION),
    "docs/adr/0002-docs-in-markdown.md": adr_text("Documentation is Markdown under docs/", ["path:docs/**"], "Write every document in Markdown under docs/."),
    "docs/adr/0003-no-network-in-tests.md": adr_text("Tests never reach the network", ["all"], "No test opens a network connection; fake every outside service."),
}
BRIEF_PLAN = (PLAN.replace("- **Contracts:** None. This sample changes no boundary.", "- **Contracts:** `contracts/invite.json`")
              .replace("- **ADRs:** None.", "- **ADRs:** ADR-0001, ADR-0002, ADR-0003")
              .replace("## Contracts\n\n- None.", "## Contracts\n\n- `contracts/invite.json`: new. The invitation request and its answer (FR-01, FR-02)")
              .replace("## Engineering decisions\n\n- None.", "## Engineering decisions\n\n- Keep invitations in memory: the slice stores nothing.\n"
                                                                "- Send no e-mail in tests: the sender is passed in."))


class BriefTest(test_build.Base):
    """Design part 1: one brief, read once."""

    def sample_project(self):
        super().sample_project()
        self.put(self.project, ADRS)
        self.commit_main()

    def groom_with_exception(self):
        info = json.loads(self.cell_cmd("open", TICKET))
        work = Path(info["workdir"])
        self.put(work, {f"specs/slices/{test_build.SPEC_NAME}": test_build.SPEC, "contracts/invite.json": '{"request": "email"}\n'})
        self.put(self.cellroot, {"intent.md": test_build.INTENT})
        self.cell_cmd("finalize", TICKET, "--spec", f"specs/slices/{test_build.SPEC_NAME}")
        self.cell_cmd("adr-exception", TICKET, "--adr", "ADR-0003", "--by", "Dana Smith",
                      "--reason", "The invite sender test may call the local mail catcher on this machine.")
        self.put(self.cellroot, {"plan.md": BRIEF_PLAN})
        self.cell_cmd("check-plan", TICKET)
        self.audit_report("Gold")

    def brief(self):
        return (self.cellroot / build.BRIEF).read_text(encoding="utf-8")

    def test_the_brief_holds_each_decision_bounded_and_no_whole_adr(self):
        self.groom_with_exception()
        started = self.ok("start", TICKET)
        self.assertEqual(started["brief"], str(self.cellroot / build.BRIEF))
        text = self.brief()
        for ident in ("ADR-0001", "ADR-0002", "ADR-0003"):
            self.assertIn(f"### {ident}:", text)
        self.assertIn("Line 1 of the services decision", text)
        self.assertNotIn("Line 40 of the services decision", text, "a long decision is cut")
        self.assertIn("[cut here; read adrs/ADR-0001.md for the rest]", text)
        for marker in ("CONTEXT-MARKER", "OPTIONS-MARKER", "CONSEQUENCE-MARKER", "status: accepted"):
            self.assertNotIn(marker, text, "the decision only, never the whole ADR")
        self.assertRegex(text, r"```text\nNo test opens a network connection; fake every outside service\.\n```", "fenced as data")
        self.assertIn('Exception to ADR-0003 for this ticket, recorded by Dana Smith. Their reason: "The invite sender test may call the local mail catcher', text)
        self.assertIn("Keep invitations in memory: the slice stores nothing.", text)
        self.assertIn("- `contracts/invite.json`: new. The invitation request and its answer (FR-01, FR-02)", text)
        self.assertIn(f"`{test_build.TEST_CMD}`", text)
        self.assertIn(f"build.py try {TICKET} <task>", text)
        self.assertIn("It is not the authority", text.splitlines()[2])
        self.assertLess(len(text.splitlines()), 150)
        self.assertNotIn("—", text, "no em dash in what a person or a builder reads")
        record = self.state()["brief"]
        self.assertEqual(record["path"], build.BRIEF)
        self.assertTrue({"ADR-0001", "ADR-0002", "ADR-0003"} <= set(record["adrs"]))
        self.assertEqual(record["sha256"], build.hashlib.sha256(text.encode("utf-8")).hexdigest())

    def test_adrs_for_task_follow_the_path_globs(self):
        self.groom_with_exception()
        self.ok("start", TICKET)
        first = self.ok("next", TICKET)
        self.assertEqual(first["brief"], str(self.cellroot / build.BRIEF))
        ids = [item["id"] for item in first["adrs_for_task"]]  # T01: tests/test_invite.py
        self.assertNotIn("ADR-0001", ids, "tests/ is outside app/**")
        self.assertNotIn("ADR-0002", ids, "tests/ is outside docs/**")
        self.assertIn("ADR-0003", ids, "an ADR for all applies to every task")
        self.put(self.work, {"tests/test_invite.py": RED_TEST})
        self.ok("red", TICKET, "T01")
        second = self.ok("next", TICKET)  # T02: app/invite.py
        by_id = {item["id"]: item for item in second["adrs_for_task"]}
        self.assertIn("ADR-0001", by_id, "app/invite.py falls under path:app/**")
        self.assertNotIn("ADR-0002", by_id, "an ADR in the brief that no file of the task falls under is left out")
        self.assertEqual(set(by_id["ADR-0001"]), {"id", "title", "decision"})
        self.assertLessEqual(len(by_id["ADR-0001"]["decision"].splitlines()), build.BRIEF_TASK_LINES + 1)
        self.assertIn("read adrs/ADR-0001.md for the rest", by_id["ADR-0001"]["decision"])

    def test_written_once_and_again_when_the_adrs_or_the_plan_change(self):
        self.groom_with_exception()
        self.ok("start", TICKET)
        first = self.state()["brief"]
        self.ok("next", TICKET)
        self.put(self.work, {"tests/test_invite.py": RED_TEST})
        self.ok("red", TICKET, "T01")  # ticks plan.md: the brief says nothing of the tasks
        self.ok("next", TICKET)
        self.assertEqual(self.state()["brief"], first, "the same inputs: not written again")
        # An ADR's copy changes (as an acceptance on the branch adds or changes one): the next step writes the brief again.
        copy = self.cellroot / "adrs" / "ADR-0003.md"
        copy.write_text(copy.read_text().replace("fake every outside service.", "fake every outside service, the clock included."))
        self.ok("next", TICKET)
        second = self.state()["brief"]
        self.assertNotEqual(second["sha256"], first["sha256"])
        self.assertIn("the clock included", self.brief())
        # The plan's engineering decisions change.
        plan = self.cellroot / "plan.md"
        plan.write_text(plan.read_text().replace("Keep invitations in memory", "Keep invitations in a dict"))
        self.ok("next", TICKET)
        self.assertNotEqual(self.state()["brief"]["sha256"], second["sha256"])
        self.assertIn("Keep invitations in a dict", self.brief())
        # A new test command is written into it too.
        self.ok("set-commands", TICKET, "--test-cmd", test_build.TEST_CMD + " -v", "--reason", "Show each test's name in the output.")
        self.assertIn(f"`{test_build.TEST_CMD} -v`", self.brief())

    def test_a_revision_writes_the_brief_again_when_it_changed(self):
        self.groom_with_exception()
        self.ok("start", TICKET)
        self.build_through("T05")
        self.ok("finish", TICKET)
        (self.cellroot / build.BRIEF).unlink()
        findings = Path(self.tmp.name) / "findings.md"
        findings.write_text("1. Say who may invite.\n")
        revised = self.ok("revise", TICKET, "--findings", str(findings))
        self.assertEqual(revised["brief"], str(self.cellroot / build.BRIEF))
        self.assertTrue((self.cellroot / build.BRIEF).is_file())


class MaxBuildersTest(unittest.TestCase):
    """Design part 2: the default, computed in one place."""

    def test_the_default_is_max_parallel_plus_max_lanes_less_one(self):
        self.assertEqual(build.max_builders({}), 6)
        self.assertEqual(build.max_builders({"factory": {"max_parallel": 2}, "build": {"max_lanes": 4}}), 5)
        self.assertEqual(build.max_builders({"build": {"max_lanes": 1}}), 4, "one lane per ticket: no room added")

    def test_a_value_the_project_set_is_kept(self):
        self.assertEqual(build.max_builders({"factory": {"max_builders": 2, "max_parallel": 9}}), 2)
        self.assertEqual(build.max_builders({"factory": {"max_builders": 0}}), 6, "only a whole number of at least 1 is taken as given")

    def test_lanes_start_uses_the_same_limit(self):
        source = (ROOT / "skills/run/scripts/run.py").read_text()
        self.assertNotIn("max_parallel", source[source.index("def cmd_lanes_start"):source.index("def lanes_opened")],
                         "lanes-start asks build.py max_builders, never its own rule")


class WaitingLanesTest(lanes_fixture.LaneBase):
    """Design part 2: a ticket granted fewer lanes than it has says why, and the record clears when the lane starts."""

    other_building = lanes_fixture.CapTest.other_building

    def test_a_lane_that_waits_says_why_until_it_starts(self):
        self.ready_lanes(plan=THREE_LANES, settings={"factory": {"max_builders": 3}})
        self.other_building("OTHER-1")
        self.ok("start", TICKET)
        opened = self.open_lanes()
        self.assertEqual([lane["lane"] for lane in opened["lanes"]], ["L1", "L2"])
        waiting = self.state()["lanes"]["waiting"]
        self.assertEqual({key: waiting[key] for key in ("lanes", "granted", "max_builders", "used_by_others", "other_tickets")},
                         {"lanes": ["L3"], "granted": 2, "max_builders": 3, "used_by_others": 1, "other_tickets": ["OTHER-1"]})
        said = ("Lane L3 waits for a free builder place: 3 of 3 are in use, by ticket OTHER-1 and by lanes L1 and L2 of this ticket "
                "(factory.max_builders).")
        self.assertEqual(waiting["why"], said)
        self.assertRegex(waiting["at"], r"^\d{4}-\d\d-\d\dT")
        # Every reader shows the same sentence: the time lines (/mach decide, run.py status and next), explain and status's row.
        self.assertEqual(timing.facts(self.cellroot)["lines"][0], said)
        self.assertEqual(timing.facts(self.cellroot)["lanes_waiting"], said)
        self.assertEqual(explain.lanes_facts(self.cellroot)["waiting"], said)
        out, err = io.StringIO(), io.StringIO()
        with redirect_stdout(out), redirect_stderr(err):
            code = run.main(["--project", str(self.project), "status"])
        self.assertEqual(code, 0, err.getvalue())
        status = json.loads(out.getvalue())
        row = next(item for item in status["tickets"] if item["ticket_id"] == TICKET)
        self.assertEqual(row["lanes_waiting"], said)
        self.assertEqual(row["time"][0], said)
        self.assertEqual(status["digest"]["lanes_waiting"], [f"{TICKET}: {said}"])
        self.assertNotIn("—", said)
        # L1 finishes: its place is free, and the sentence says so.
        self.build_lane("L1", L1)
        again = self.state()["lanes"]["waiting"]
        self.assertEqual(again["lanes"], ["L3"])
        self.assertEqual(again["why"], "Lane L3 waits to be started: a builder place is free again (2 of 3 in use, factory.max_builders), and the "
                                       "line starts it at its next lanes-start.")
        # The line starts L3: nothing waits, and every reader says nothing of it.
        self.assertIn("L3", [lane["lane"] for lane in self.open_lanes()["lanes"]])  # (L2 is this holder's own, handed again)
        self.assertIsNone(self.state()["lanes"]["waiting"])
        self.assertIsNone(timing.facts(self.cellroot)["lanes_waiting"])
        self.assertNotIn("waiting", explain.lanes_facts(self.cellroot))

    def test_every_lane_started_records_none_waiting(self):
        self.ready_lanes(plan=THREE_LANES)
        self.ok("start", TICKET)
        self.assertEqual(len(self.open_lanes()["lanes"]), 3)
        self.assertIn("waiting", self.state()["lanes"])
        self.assertIsNone(self.state()["lanes"]["waiting"])

    def test_the_lane_limit_of_one_ticket_is_named(self):
        self.ready_lanes(plan=THREE_LANES, settings={"build": {"max_lanes": 2}})
        self.ok("start", TICKET)
        self.assertEqual([lane["lane"] for lane in self.open_lanes()["lanes"]], ["L1", "L2"])
        self.assertEqual(self.state()["lanes"]["waiting"]["why"],
                         "Lane L3 waits for one of this ticket's lanes to finish: build.max_lanes lets 2 lanes of one ticket run at once, "
                         "and L1 and L2 are at work.")

    def test_a_hand_back_says_it_again(self):
        self.ready_lanes(plan=THREE_LANES, settings={"factory": {"max_builders": 3}})
        self.other_building("OTHER-1")
        self.ok("start", TICKET)
        self.open_lanes()
        self.ok("hand-back", TICKET, "--lane", "L2", "--reason", "It needs app/invite.py, which lane L1 owns.")
        self.assertIn("a builder place is free again", self.state()["lanes"]["waiting"]["why"])


class ModelTest(unittest.TestCase):
    """Design part 3: the builder on Opus; the verifier, the audit and the review seats where they were."""

    def test_the_builder_defaults(self):
        front = (ROOT / "agents/builder.md").read_text().split("---")[1]
        self.assertIn("\nmodel: opus\n", front)
        self.assertIn("\neffort: high\n", front)
        self.assertEqual(json.loads((ROOT / "templates/config.json").read_text())["models"]["build"], "opus")
        self.assertEqual(models.configured({}, "build"), "opus")
        self.assertEqual(build.DEFAULT_BUILD_MODEL, models.DEFAULTS["build"])
        for path in (ROOT / "agents/verifier.md", ROOT / "agents/reviewer.md"):
            self.assertIn("\nmodel: sonnet\n", path.read_text().split("---")[1], path.name)

    def test_the_verifier_audit_and_seats_do_not_read_models_build(self):
        for config in ({}, {"models": {"build": "opus"}}, {"models": {"build": "haiku"}}):
            self.assertEqual((models.for_role(config, "verify"), models.for_role(config, "audit"), models.for_role(config, "review")),
                             ("sonnet", "sonnet", "sonnet"), config)
        self.assertEqual(models.for_role({"models": {"verify": "opus"}}, "verify"), "opus")
        sys.path.insert(0, str(ROOT / "skills" / "review" / "scripts"))
        import review
        self.assertEqual(review.seat_model({"build": "opus"}), "sonnet")
        self.assertEqual(review.seat_model({"build": "opus", "review": "haiku"}), "haiku")


class VerifierModelTest(test_run.Base):
    def test_a_verifier_keeps_its_own_model(self):
        self.built()
        config = self.project / ".factory/config.json"
        settings = json.loads(config.read_text()) if config.is_file() else {}
        settings["models"] = {**(settings.get("models") or {}), "build": "opus"}
        config.write_text(json.dumps(settings))
        step = self.next()
        self.assertEqual((step["action"], step["agent_type"], step["model"]), ("verify", "mach:verifier", "sonnet"))


class DoctorRowTest(unittest.TestCase):
    def setUp(self):
        import tempfile
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.project = Path(self.tmp.name)
        (self.project / ".factory").mkdir()

    def test_sonnet_is_a_warning_with_the_line_to_change(self):
        rows = doctor.check_builder_model(self.project, {"models": {"build": "sonnet"}})
        self.assertEqual(len(rows), 1)
        row = rows[0]
        self.assertEqual((row["id"], row["status"]), ("models.build", "warn"))
        self.assertIn("now Opus", row["detail"])
        self.assertIn("about twice what Sonnet does per token", row["detail"])
        self.assertIn('"build": "opus"', row["fix"])
        self.assertNotIn("—", row["detail"] + row["fix"])

    def test_nothing_is_said_otherwise(self):
        for config in ({}, {"models": {"build": "opus"}}, {"models": {"build": "haiku"}}, {"models": "sonnet"}):
            self.assertEqual(doctor.check_builder_model(self.project, config), [], config)

    def test_the_row_is_never_a_failure_and_is_in_the_doctors_list(self):
        source = (ROOT / "skills/run/scripts/doctor.py").read_text()
        self.assertIn('guarded("models.build", "The builder\'s model", lambda: check_builder_model(project, config))', source)
        self.assertNotRegex(source[source.index("def check_builder_model"):source.index("WORKTREES_WARN =")], r'"fail"')


if __name__ == "__main__":
    unittest.main()


class WhereTest(unittest.TestCase):
    """0.38.0: what a person watching reads says the ticket is built on its own branch, and nothing calls a place "the main checkout"."""

    def test_the_start_says_the_branch_and_that_main_is_not_touched(self):
        import types
        cell = types.SimpleNamespace(info={"branch": "feature/17"}, work=Path("/p/.factory/worktrees/17/repo"))
        said = build.where_words(cell)
        for words in ("Building on the branch feature/17", "in the ticket's own folder", "nothing touches the main branch until the merge"):
            self.assertIn(words, said)
        self.assertIn("no branch of its own", build.where_words(types.SimpleNamespace(info={}, work=Path("/p/x"))))

    def test_nothing_a_person_or_an_agent_reads_says_main_checkout(self):
        root = Path(__file__).resolve().parent.parent
        places = (list(root.glob("skills/*/scripts/*.py")) + list(root.glob("skills/*/SKILL.md")) + list(root.glob("agents/*.md"))
                  + list(root.glob("templates/*")) + [root / "README.md", root / "docs/guides/ENGINEER_GUIDE.md"])
        found = [str(path.relative_to(root)) for path in places if path.is_file() and "main checkout" in path.read_text(encoding="utf-8", errors="replace")]
        self.assertEqual(found, [])
        guidance = (root / "templates" / "claude-block.md").read_text()
        self.assertIn("Every ticket is built on its own branch, never on `main`", guidance)
