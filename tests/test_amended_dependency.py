"""0.38.0: a person's amendment can add a dependency, and the scheduler reads it.

The reported case: SLICE-005 listed only SLICE-003, though it builds on SLICE-004. Three slices went into the line together; the
contract engineer asked; the person running the Factory answered "build the dependency first, don't stall"; the contract engineer
amended the spec with `cell.py spec-amend --depends-on SLICE-004`. From then on intake's plan and `run.py next` hold SLICE-005's
build until SLICE-004 is merged, and it carries on by itself. Every station's own command is used; only the contract engineer's
plan and the merge of SLICE-004's branch are done by the test, as in test_operator_decision_joined.
"""

import json
import subprocess
import sys
from pathlib import Path
from unittest import mock

ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT / "tests"))
for station in ("run", "intent"):
    sys.path.insert(0, str(ROOT / "skills" / station / "scripts"))
import notify  # noqa: E402
import run  # noqa: E402
import test_mach_product_intake as intake_tests  # noqa: E402  (its classes are not bound here, so their tests do not run twice)
from test_cell import PLAN  # noqa: E402

CELL = str(ROOT / "skills/intent/scripts/cell.py")
QUESTION = "SLICE-005's FR-02 shows the seats SLICE-004 counts, but SLICE-005 depends only on SLICE-003. Should it wait for SLICE-004?"
ANSWER = "Build the dependency first, don't stall."


def cell_command(project, *argv):
    return subprocess.run([sys.executable, CELL, "--project", str(project), *argv], capture_output=True, text=True)


def answer_json(case, done):
    case.assertEqual(done.returncode, 0, done.stdout + done.stderr)
    return json.loads(done.stdout[done.stdout.index("{"):])


class AmendedDependencyTest(intake_tests.Base):
    decide, decide_do = intake_tests.StatusTest.decide, intake_tests.StatusTest.decide_do

    def line(self):
        """SLICE-003 shipped; SLICE-004, SLICE-005 (which Product Studio says needs only SLICE-003) and SLICE-006 in the line together."""
        epic = self.epic()
        third = self.ready("SLICE-003", epic, title="List teammates")
        self.product("intake")
        self.product("dispatch", "SLICE-003")
        self.integrate(str(third), cleanup=True)
        fourth = self.ready("SLICE-004", epic, title="Count seats")
        fifth = self.ready("SLICE-005", epic, depends=[third], title="Show seats in use")
        sixth = self.ready("SLICE-006", epic, title="Remove a teammate")
        self.product("intake")
        self.product("dispatch", "SLICE-004", "SLICE-005", "SLICE-006")
        return str(fourth), str(fifth), str(sixth)

    def step(self, ticket):
        return run.next_step(run.Project(self.eng), ticket, True)

    def amend(self, ticket, *depends, summary="SLICE-005 is built after SLICE-004, by the person's decision."):
        return cell_command(self.eng, "spec-amend", ticket, "--summary", summary, *[f"--depends-on={slice_id}" for slice_id in depends])

    def decided(self, ticket, words=ANSWER):
        """The contract engineer's question and the person's answer here: the decision is open for the plan step."""
        answer_json(self, cell_command(self.eng, "spec-question", ticket, "--question", QUESTION))
        done = self.decide_do(int(ticket), "answer", "--reason=" + words)
        self.assertIn("Erin Eng", done["now"])
        self.assertEqual(self.cell(ticket)["amendment_open"]["words"], words)

    def plan_it(self, ticket):
        """The contract engineer's plan, accepted by check-plan: the ticket is planned and its next step would be the build."""
        root = self.eng / ".factory/worktrees" / ticket
        contract = root / "repo/proto/openapi/members.yaml"
        contract.parent.mkdir(parents=True, exist_ok=True)
        contract.write_text("openapi: 3.1.0\n")
        (root / "plan.md").write_text(PLAN, encoding="utf-8")
        answer_json(self, cell_command(self.eng, "check-plan", ticket))
        self.assertEqual(self.cell(ticket)["stage"], "planned")

    def amended(self, depends=("SLICE-004",)):
        fourth, fifth, sixth = self.line()
        self.decided(fifth)
        result = answer_json(self, self.amend(fifth, *depends))
        self.plan_it(fifth)
        return fourth, fifth, sixth, result

    # ---- the reported case, end to end ----

    def test_the_reported_case_waits_for_its_dependency_and_then_carries_on_by_itself(self):
        fourth, fifth, sixth = self.line()
        self.decided(fifth)

        # The plan step tells the contract engineer to pass --depends-on: the scheduler reads that, not the spec's prose.
        step = self.step(fifth)
        self.assertEqual(step["action"], "plan")
        self.assertIn("--depends-on SLICE-NNN", step["prompt"])
        self.assertIn("never the spec's prose", step["prompt"])

        # The amendment: nothing else in the spec changes, and MACH writes the dependency into the spec's External dependencies.
        result = answer_json(self, self.amend(fifth, "SLICE-004"))
        self.assertEqual((result["status"], result["depends_added"]), ("AMENDED", ["SLICE-004"]))
        info = self.cell(fifth)
        self.assertEqual(info["amendments"][-1]["depends_added"], ["SLICE-004"])
        spec = (self.eng / ".factory/worktrees" / fifth / "spec.md").read_text()
        self.assertIn("(failure: FR-06); SLICE-004 (built and merged first)", spec)
        exported = json.loads((self.eng / ".factory/worktrees" / fifth / "spec.json").read_text())
        self.assertIn("SLICE-004 (built and merged first)", [row["name"] for row in exported["external_dependencies"]])
        self.assertEqual(exported["amendments"][-1]["depends_added"], ["SLICE-004"])
        C = run.intent_cell()
        self.assertEqual([item["slice_id"] for item in C.dependencies_in_force(info)], ["SLICE-004"])
        self.plan_it(fifth)

        # Ticket 14 waits at its build's start, quietly: nobody has to act, and nothing is sent.
        waiting = self.step(fifth)
        self.assertEqual((waiting["action"], waiting["needs"]), ("stop", "dependency"))
        for part in (f"SLICE-004 (#{fourth}) is being built", "added by amendment 1, decided by Erin Eng",
                     f"{fifth} carries on by itself once it is merged"):
            self.assertIn(part, waiting["reason"])
        self.assertEqual(waiting["waits_for"][0]["slice_id"], "SLICE-004")
        self.assertIn("dependency", notify.QUIET_NEEDS)
        self.assertIn("dependency", run.NEEDS_TEXT)

        # Intake's plan: the row says where the dependency came from, the ticket is not runnable and needs no person.
        plan, rows = self.plan()
        row = rows["SLICE-005"]
        added = [dep for dep in row["depends_on"] if dep.get("slice_id") == "SLICE-004"]
        self.assertEqual(added[0]["from"], "added by amendment 1, decided by Erin Eng")
        self.assertFalse(row["needs_person"])
        self.assertTrue(row["waits_for_dependency"])
        self.assertNotIn(fifth, [item["ticket_id"] for item in plan["runnable"]])
        self.assertNotIn("SLICE-005", plan["needs_person"])

        # decide lists it apart when nothing is named, and offers two choices when it is named, neither recommended.
        listing = self.decide_all()
        self.assertNotIn(fifth, listing["order"])
        self.assertIn(fifth, [item["ticket_id"] for item in listing["waiting_for_dependency"]])
        item = self.decide(int(fifth))
        self.assertEqual(item["state"], "dependency")
        self.assertEqual([(o["key"], o["recommended"]) for o in item["options"]], [("build-anyway", False), ("park", False)])
        self.assertEqual(item["recommendation"], {"basis": "judgement"})

        # Ticket 13 is merged: ticket 14 carries on by itself.
        self.integrate(fourth)
        self.assertNotEqual(self.step(fifth).get("needs"), "dependency")
        self.assertFalse(self.step(fifth)["stop"])
        self.assertTrue(next(dep for dep in self.plan()[1]["SLICE-005"]["depends_on"] if dep.get("slice_id") == "SLICE-004")["integrated"])

    def decide_all(self):
        import io
        from contextlib import redirect_stderr, redirect_stdout
        out = io.StringIO()
        with redirect_stdout(out), redirect_stderr(io.StringIO()):
            code = run.main(["--project", str(self.eng), "decide", "--json"])
        self.assertEqual(code, 0, out.getvalue())
        return json.loads(out.getvalue())

    # ---- the checks of --depends-on ----

    def test_depends_on_is_checked_and_nothing_is_recorded_on_a_refusal(self):
        fourth, fifth, sixth = self.line()
        self.decided(fifth)
        for given, said in (("SLICE-5", "is not a slice ID"), ("SLICE-005", "is this slice"), ("SLICE-003", "already depends on SLICE-003")):
            refused = self.amend(fifth, given)
            self.assertNotEqual(refused.returncode, 0, given)
            self.assertIn(said, refused.stderr)
            self.assertFalse(self.cell(fifth).get("amendments"))
        answer_json(self, self.amend(fifth, "SLICE-004"))
        self.plan_it(fifth)
        # A second decision of the person's own cannot add SLICE-004 again: it is a dependency of record now.
        answer_json(self, cell_command(self.eng, "amend-open", fifth, "--by", "Erin Eng", "--words", "Keep SLICE-005 after SLICE-004, and say so again."))
        refused = self.amend(fifth, "SLICE-004")
        self.assertIn("already depends on SLICE-004", refused.stderr)

    # ---- undo, the waiver, a parked dependency, an unknown slice ----

    def test_undoing_the_amendment_takes_the_dependency_away(self):
        fourth, fifth, sixth, _ = self.amended()
        self.assertEqual(self.step(fifth)["needs"], "dependency")
        undone = answer_json(self, cell_command(self.eng, "amend-undo", fifth, "--by", "Erin Eng", "--words", "It does not need SLICE-004 after all."))
        self.assertEqual(undone["depends_removed"], ["SLICE-004"])
        self.assertNotIn("SLICE-004 (built and merged first)", (self.eng / ".factory/worktrees" / fifth / "spec.md").read_text())
        self.assertEqual(run.intent_cell().dependencies_in_force(self.cell(fifth)), [])
        self.assertNotIn("SLICE-004", [dep.get("slice_id") for dep in self.plan()[1]["SLICE-005"]["depends_on"]])
        self.plan_it(fifth)
        self.assertNotEqual(self.step(fifth).get("needs"), "dependency")

    def test_build_it_now_anyway_is_the_persons_word_and_the_wait_is_not_raised_again(self):
        fourth, fifth, sixth, _ = self.amended()
        done = self.decide_do(int(fifth), "build-anyway", "--reason=The seat count is behind a flag; build it now.")
        self.assertIn("Erin Eng's word is recorded", done["now"])
        waived = self.cell(fifth)["dependency_waived"]
        self.assertEqual((waived["slice"], waived["by"], waived["why"]), ("SLICE-004", "Erin Eng", "The seat count is behind a flag; build it now."))
        self.assertTrue(waived["at"])
        self.assertNotEqual(self.step(fifth).get("needs"), "dependency")
        self.assertFalse(self.step(fifth)["stop"])

    def test_build_it_now_anyway_needs_the_persons_reason(self):
        fourth, fifth, sixth, _ = self.amended()
        import io
        from contextlib import redirect_stderr, redirect_stdout
        out, err = io.StringIO(), io.StringIO()
        with redirect_stdout(out), redirect_stderr(err):
            code = run.main(["--project", str(self.eng), "decide", "do", fifth, "build-anyway", "--by=Erin Eng", "--json"])
        self.assertNotEqual(code, 0)
        self.assertIn("reason", err.getvalue() + out.getvalue())
        self.assertNotIn("dependency_waived", self.cell(fifth))

    def test_a_parked_dependency_says_the_wait_does_not_end_by_itself(self):
        fourth, fifth, sixth, _ = self.amended()
        answer_json(self, cell_command(self.eng, "park", fourth, "--by", "Erin Eng", "--why", "Waits for the billing team."))
        waiting = self.step(fifth)
        self.assertEqual(waiting["needs"], "dependency")
        self.assertIn(f"SLICE-004 (#{fourth}) is parked", waiting["reason"])
        self.assertIn("does not end by itself", waiting["reason"])
        self.assertEqual(waiting["waits_for"][0]["state"], "parked")
        row = self.plan()[1]["SLICE-005"]  # in the line: its row says the wait as the ticket's next step says it
        self.assertIn(f"SLICE-004 (#{fourth}) is parked", " ".join(row["reasons"]))
        self.assertEqual(next(dep for dep in row["depends_on"] if dep.get("slice_id") == "SLICE-004")["state"], "parked")

    def test_a_slice_the_ledger_does_not_know_is_a_warning_on_the_row_never_a_dead_end(self):
        fourth, fifth, sixth, _ = self.amended(depends=("SLICE-099",))
        row = self.plan()[1]["SLICE-005"]
        dep = next(item for item in row["depends_on"] if item.get("slice_id") == "SLICE-099")
        self.assertTrue(dep["unknown"])
        self.assertIn("SLICE-099, added by amendment 1, decided by Erin Eng, is a slice this Factory has not taken in", row["warnings"][0])
        self.assertNotEqual(self.step(fifth).get("needs"), "dependency")

    # ---- a slice not yet dispatched, and a ticket with no amendment ----

    def test_a_slice_not_yet_dispatched_waits_for_a_dependency_its_amendments_added(self):
        epic = self.epic()
        self.ready("SLICE-004", epic, title="Count seats")
        self.ready("SLICE-005", epic, title="Show seats in use")
        self.product("intake")
        added = [{"slice_id": "SLICE-004", "amendment": 1, "by": "Dana Smith", "decided_at": None, "at": None}]
        factory = run.factory(run.Project(self.eng))[1]
        with mock.patch.object(type(factory), "added_dependencies", lambda self, key, entry: added if key == "SLICE-005" else []):
            plan = factory.plan()
        rows = {row["slice_id"]: row for row in plan["slices"]}
        self.assertEqual(plan["dispatchable"], ["SLICE-004"])
        self.assertEqual(rows["SLICE-005"]["state"], "blocked")
        self.assertIn("It waits for SLICE-004 to be merged (now queued). It was added by amendment 1, decided by Dana Smith.", rows["SLICE-005"]["reasons"])

    def test_nothing_changes_for_a_ticket_with_no_amendment(self):
        fourth, fifth, sixth = self.line()
        self.plan_it(sixth)
        with mock.patch.object(run, "factory", side_effect=AssertionError("the ledger is not read for a ticket with no amendment")):
            step = self.step(sixth)
        self.assertFalse(step["stop"])
        self.assertNotIn("waits_for", step)
        row = self.plan()[1]["SLICE-006"]
        self.assertNotIn("warnings", row)
        self.assertTrue(all("from" not in dep for dep in row["depends_on"]))


class MergedOnTheRemoteOnlyTest(AmendedDependencyTest):
    """0.38.0, joined with the build station's fresh main: a pull request merges on the remote first, so the local main is behind.
    The wait must end when the dependency is merged there, without anyone pulling."""

    def test_a_dependency_merged_by_a_pull_request_ends_the_wait_before_anyone_pulls(self):
        fourth, fifth, _, _ = self.amended()
        self.assertEqual(self.step(fifth)["needs"], "dependency")
        # Ticket 13's merge lands on the remote's main only: the local main is put back to where it was.
        before = intake_tests.git(self.eng, "rev-parse", "HEAD").strip()
        self.integrate(fourth)
        intake_tests.git(self.eng, "push", "-q", "origin", "main")
        intake_tests.git(self.eng, "reset", "-q", "--hard", before)
        self.assertNotEqual(intake_tests.git(self.eng, "rev-parse", "origin/main").strip(), before)
        pace = self.eng / ".factory/intake/main-fetch.json"
        if pace.exists():
            pace.unlink()  # this step asks the remote now; an ordinary step asks at most once in ten minutes
        step = self.step(fifth)
        self.assertNotEqual(step.get("needs"), "dependency", step.get("reason"))
        self.assertEqual(intake_tests.git(self.eng, "rev-parse", "HEAD").strip(), before, "the person's own main is not moved")

    def test_with_the_fetch_turned_off_only_the_local_main_is_read(self):
        fourth, fifth, _, _ = self.amended()
        before = intake_tests.git(self.eng, "rev-parse", "HEAD").strip()
        self.integrate(fourth)
        intake_tests.git(self.eng, "push", "-q", "origin", "main")
        intake_tests.git(self.eng, "reset", "-q", "--hard", before)
        path = self.eng / ".factory/config.json"
        config = json.loads(path.read_text())
        config.setdefault("build", {})["fetch_main"] = False
        path.write_text(json.dumps(config))
        self.assertEqual(self.step(fifth)["needs"], "dependency")
