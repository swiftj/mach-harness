"""0.34.0, the stations joined: the person running the Factory answers the contract engineer's question, and that answer is enough.

One slice from a GitHub issue goes the whole way with every station's own code: the question, "Answer it here" (recommended), the
plan step's prompt, the contract engineer's amendment of the spec, the one gate at planning, the comment on the slice's issue and on
the slice the requirement moved to, what review and the change record show, and what release qualification lists. No station is
stood in for; only the contract engineer's edit of the spec file is done by the test.
"""

import json
import subprocess
import sys
import types
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT / "tests"))
for station in ("run", "review", "merge", "intent", "ticket"):
    sys.path.insert(0, str(ROOT / "skills" / station / "scripts"))
import change_record  # noqa: E402
import review  # noqa: E402
import run  # noqa: E402
from test_cell import PLAN  # noqa: E402
import issue_rules  # noqa: E402
from test_mach_product_intake import Base as IntakeBase, StatusTest  # noqa: E402
from test_release_qualify import Base as ReleaseBase  # noqa: E402

CELL = str(ROOT / "skills/intent/scripts/cell.py")
QUESTION = "FR-09 shows the seat count, which SLICE-002 builds. Should it move there?"
ANSWER = "Yes, move FR-09 into SLICE-002; this slice only invites."
FR09 = "- **FR-09:** [Ubiquitous] The system SHALL show the number of seats in use on the Members page.\n"
PLAN_AMENDED = PLAN.replace("FR-08, FR-09, INV-03", "FR-08, INV-03")


def cell_command(project, *argv):
    return subprocess.run([sys.executable, CELL, "--project", str(project), *argv], capture_output=True, text=True)


def amend(case, project, ticket_id, to="SLICE-002"):
    """The contract engineer's part: FR-09 leaves the spec file in the ticket's checkout, then spec-amend records it."""
    info = json.loads((project / ".factory/worktrees" / ticket_id / "cell.json").read_text())
    spec = project / ".factory/worktrees" / ticket_id / "repo" / info["spec_path"]
    text = spec.read_text(encoding="utf-8")
    case.assertIn(FR09, text)
    spec.write_text(text.replace(FR09, "").replace("- **Covers:** FR-01, FR-02, FR-09", "- **Covers:** FR-01, FR-02"), encoding="utf-8")
    done = cell_command(project, "spec-amend", ticket_id, "--summary", f"FR-09 moved to {to}.", "--moved", f"FR-09={to}")
    case.assertEqual(done.returncode, 0, done.stdout + done.stderr)
    return json.loads(done.stdout[done.stdout.index("{"):])


class TheOperatorDecidesTest(IntakeBase):
    decide, decide_do = StatusTest.decide, StatusTest.decide_do

    def test_one_answer_carries_the_slice_from_the_question_to_the_change_record(self):
        epic = self.epic()
        number = self.ready("SLICE-001", epic)
        target = self.ready("SLICE-002", epic, title="Show seats in use")
        self.product("intake")
        self.product("dispatch", "SLICE-001")
        ticket = str(number)
        asked = cell_command(self.eng, "spec-question", ticket, "--question", QUESTION)
        self.assertEqual(asked.returncode, 0, asked.stderr)

        # The person is asked, and answering here is the recommended way.
        item = self.decide(number)
        self.assertEqual([(o["key"], o["recommended"]) for o in item["options"]][:2], [("answer", True), ("ask", False)])
        done = self.decide_do(number, "answer", "--reason=" + ANSWER)
        self.assertIn("Erin Eng", done["now"])
        self.assertEqual(self.cell(ticket)["amendment_open"]["words"], ANSWER)

        # The plan step tells the contract engineer to write the decision into the spec first.
        step = run.next_step(run.Project(self.eng), ticket, True)
        self.assertEqual(step["action"], "plan")
        self.assertIn("spec-amend", step["prompt"])
        self.assertIn(ANSWER, step["prompt"])

        result = amend(self, self.eng, ticket)
        self.assertEqual((result["status"], result["label"], result["ids_removed"]), ("AMENDED", "SLICE-001 r1 + amendment 1", ["FR-09"]))
        export = json.loads((self.eng / ".factory/worktrees" / ticket / "spec.json").read_text())
        self.assertNotIn("FR-09", [row["id"] for row in export["functional_requirements"]])

        # One gate: the plan that leaves FR-09 out is accepted, because the amended spec no longer holds it; the build's finish
        # reads the same spec.json, so it has nothing to refuse later.
        root = self.eng / ".factory/worktrees" / ticket
        contract = root / "repo/proto/openapi/members.yaml"
        contract.parent.mkdir(parents=True, exist_ok=True)
        contract.write_text("openapi: 3.1.0\n")
        (root / "plan.md").write_text(PLAN_AMENDED, encoding="utf-8")
        planned = cell_command(self.eng, "check-plan", ticket)
        self.assertEqual(planned.returncode, 0, planned.stdout + planned.stderr)
        self.assertEqual(self.cell(ticket)["stage"], "planned")

        # The product manager is told, not asked: one comment on the slice's issue, no question label, and the target slice hears.
        before = len(self.comments_on(number))
        self.product("intake")
        said = self.comments_on(number)[before:]
        self.assertEqual(len(said), 1)
        for part in ("SLICE-001 r1 + amendment 1", "Decided by Erin Eng", "> " + ANSWER, "FR-09 to SLICE-002", "Nothing waits for you."):
            self.assertIn(part, said[0])
        self.assertNotIn("mach:question", self.labels_of(number))
        self.assertIn("moved requirements from SLICE-001 to SLICE-002", self.comments_on(target)[-1])
        self.product("intake")
        self.assertEqual(len(self.comments_on(number)), before + 1)

        # Review and the change record name the amended spec and whose decision it was.
        info = self.cell(ticket)
        block = review.packet_amendments(types.SimpleNamespace(info=info))
        self.assertEqual(block["spec"], "SLICE-001 r1 + amendment 1")
        self.assertIn("Erin Eng", json.dumps(block))
        self.assertEqual(change_record.spec_label(info), "SLICE-001 r1 + amendment 1")
        section = "\n".join(change_record.amendments_section(change_record.Text(issue_rules), info))
        self.assertIn("Moved to SLICE-002: FR-09", section)
        self.assertIn("Decided by: Erin Eng", section)

    def test_a_plan_that_gives_a_requirement_to_no_test_stops_at_planning(self):
        number = self.ready("SLICE-001", self.epic())
        self.product("intake")
        self.product("dispatch", "SLICE-001")
        ticket = str(number)
        root = self.eng / ".factory/worktrees" / ticket
        contract = root / "repo/proto/openapi/members.yaml"
        contract.parent.mkdir(parents=True, exist_ok=True)
        contract.write_text("openapi: 3.1.0\n")
        (root / "plan.md").write_text(PLAN_AMENDED, encoding="utf-8")
        refused = cell_command(self.eng, "check-plan", ticket)
        self.assertNotEqual(refused.returncode, 0)
        said = refused.stdout + refused.stderr
        self.assertIn("FR-09", said)
        self.assertIn("question", said)
        self.assertEqual(self.cell(ticket)["stage"], "spec-ready")


class QualifiedAsAmendedTest(ReleaseBase):
    def test_release_qualification_still_lists_the_product_managers_approval_of_the_revision_that_was_amended(self):
        self.first()
        self.product("intake")
        self.product("dispatch", "SLICE-001")
        asked = cell_command(self.eng, "spec-question", "LOCAL-001", "--question", QUESTION)
        self.assertEqual(asked.returncode, 0, asked.stderr)
        answered = cell_command(self.eng, "spec-answer", "LOCAL-001", "--by", "Erin Eng", "--answer", ANSWER)
        self.assertEqual(answered.returncode, 0, answered.stdout + answered.stderr)
        amend(self, self.eng, "LOCAL-001")
        commit = self.finish()
        # A slice from a ready folder names no approver; one from an issue does. The ledger is given one, as an issue's intake leaves it.
        ledger = self.ledger()
        ledger["slices"]["SLICE-001"]["approved_by"] = "ada-pm"
        (self.eng / ".factory/intake/ledger.json").write_text(json.dumps(ledger))
        self.configure(integration_command=f"{sys.executable} check.py")
        self.scan(commit)
        self.release("qualify", "SLICE-001", "--release", "r1")
        data = self.readiness("r1")
        self.assertEqual(data["slices"][0]["change_record"] is not None, True)
        approvals = [item for item in data["human_approvals"] if item["kind"] == "product.slice_approval"]
        self.assertEqual(len(approvals), 1, data["human_approvals"])
        self.assertEqual(approvals[0]["by"], "ada-pm")
        self.assertEqual(approvals[0]["subject"], "SLICE-001 revision 1, amended since in the factory by a person's decision")
