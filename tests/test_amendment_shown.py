"""0.34.0: what the later stations show of a spec a person's decision amended.

The review packet lists each amendment that stands (not the undone ones) for every seat, a blocker may not cite an ID an
amendment moved out of the slice, and findings.md, which a person reads before approving a High-risk change, lists the
amendments. The change record names the spec as `<SLICE-ID> r<revision> + amendment <n>`, lists each amendment with its
moved groups, and keeps reading the effects on shipped behaviour from the amended spec.json. The fixtures write the
cell.json shapes the shared design fixes directly; nothing here runs the amendment commands.
"""

import json
import sys
import tempfile
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT / "skills" / "merge" / "scripts"))
sys.path.insert(0, str(ROOT / "tests"))
import change_record  # noqa: E402
import merge  # noqa: E402
from test_review import Base as ReviewBase, TICKET  # noqa: E402

WORDS = "Leave the reminder emails out of this slice; SLICE-008 will carry them."


def amendment(n, undone=None, **changes):
    row = {"n": n, "by": "Dana Smith", "at": f"2026-11-2{n}T10:00:00+00:00", "decided_at": f"2026-11-2{n}T09:00:00+00:00",
           "words": WORDS if n == 1 else f"Decision number {n}.", "summary": f"Summary of amendment {n}.", "drafted_by": "the contract engineer",
           "base_revision": 1, "from_sha256": "a" * 64, "to_sha256": "b" * 64, "commit": "c" * 40, "diff": "--- a\n+++ b\n",
           "ids_removed": ["FR-31", "FR-32"] if n == 1 else [], "ids_added": [],
           "moved": [{"ids": ["FR-31", "FR-32"], "to": "SLICE-008", "told": None}] if n == 1 else [],
           "effects_added": [], "told": None, "undone": undone}
    row.update(changes)
    return row


UNDONE = {"by": "Lee Park", "at": "2026-11-29T10:00:00+00:00", "words": "Put it back."}


class ReviewShowsAmendments(ReviewBase):
    def begin(self, risk=None, amendments=None):
        self.verified()
        changes = {"product": {"slice_id": "SLICE-009", "revision": 1}}
        if amendments is not None:
            changes["amendments"] = amendments
        if risk:
            changes["risk"] = risk
        self.edit_json("cell.json", **changes)
        return self.r_ok("start", TICKET)

    def packet(self):
        return json.loads((self.round / "packet.json").read_text())

    def test_each_seat_is_shown_the_amendments_that_stand(self):
        self.begin(amendments=[amendment(1), amendment(2, undone=UNDONE), amendment(3)])
        block = self.packet()["amendments"]
        self.assertEqual(block["spec"], "SLICE-009 r1 + amendment 3")
        self.assertEqual([row["n"] for row in block["amendments"]], [1, 3], "an undone amendment is not shown")
        first = block["amendments"][0]
        self.assertEqual((first["by"], first["decided_at"], first["words"], first["summary"]),
                         ("Dana Smith", "2026-11-21T09:00:00+00:00", WORDS, "Summary of amendment 1."))
        self.assertEqual(first["moved"], [{"ids": ["FR-31", "FR-32"], "to": "SLICE-008"}])
        self.assertIn("not the panel's to reopen", block["note"])
        self.assertIn("does not match the amended spec is a finding", block["note"])
        brief = (ROOT / "skills" / "review" / "references" / "reviewer-brief.md").read_text()
        self.assertIn("`amendments`", brief)
        self.assertIn("Do not reopen it", brief)

    def test_a_packet_without_amendments_is_as_before(self):
        self.begin()
        self.assertNotIn("amendments", self.packet())
        self.r_ok("start", TICKET)
        self.edit_json("cell.json", amendments=[amendment(1, undone=UNDONE)])
        self.r_ok("start", TICKET)
        self.assertNotIn("amendments", self.packet(), "only undone amendments: nothing to show")

    def test_a_blocker_may_not_cite_a_moved_id(self):
        self.begin(amendments=[amendment(1)])
        err = self.bad(self.blocker(rule="FR-31: reminders are not sent"))
        self.assertIn("amendment 1 moved to SLICE-008", err)
        self.assertIn("a person's decision", err)
        self.vote("architecture", self.blocker(rule="FR-01"))  # an ID the amended spec holds is cited as before

    def test_a_person_approving_a_high_risk_change_reads_the_amendments(self):
        self.begin("High", amendments=[amendment(1)])
        self.cast()
        code, done = self.tally()
        self.assertEqual((code, done["outcome"]), (0, "AWAITING_HUMAN"))
        self.assertIn("with the spec's amendments", done["next"])
        text = (self.round / "findings.md").read_text()
        self.assertIn("## The spec's amendments", text)
        self.assertIn("The spec reviewed is SLICE-009 r1 + amendment 1.", text)
        self.assertIn("Amendment 1, decided by Dana Smith on 2026-11-21T09:00:00+00:00: Summary of amendment 1.", text)
        self.assertIn(f"Their words: \"{WORDS}\"", text)
        self.assertIn("Moved to SLICE-008: FR-31, FR-32.", text)

    def test_findings_without_amendments_are_as_before(self):
        self.begin("High")
        self.cast()
        self.tally()
        self.assertNotIn("amendments", (self.round / "findings.md").read_text())


class RecordShowsAmendments(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.root = Path(self.tmp.name)
        (self.root / "intent.md").write_text("Invite people.\n")
        (self.root / "spec.json").write_text(json.dumps({"effects": [
            {"shipped_rule": "SLICE-003/FR-02", "slice_id": "SLICE-003", "rule_id": "FR-02", "effect": "changed", "in_slice": "FR-01", "note": ""}]}))

    def tearDown(self):
        self.tmp.cleanup()

    def render(self, info):
        base = {"title": "Invite", "spec_path": "specs/slices/SLICE-009-invite.md", "risk": "High", "app_type": "web",
                "product": {"slice_id": "SLICE-009", "revision": 1}}
        base.update(info)
        return change_record.render(self.root, base, "LOCAL-001", {"approved": "d" * 40, "base": "d" * 40}, merge.issue_rules())

    def test_the_record_names_the_amended_spec_and_lists_each_amendment(self):
        text = self.render({"amendments": [amendment(1), amendment(2, undone=UNDONE), amendment(3)]})
        self.assertIn("- Spec: specs/slices/SLICE-009-invite.md, as SLICE-009 r1 + amendment 3", text)
        self.assertIn("## Amendments", text)
        self.assertIn("### Amendment 1", text)
        self.assertIn("### Amendment 3", text)
        self.assertNotIn("### Amendment 2", text, "an undone amendment is not listed")
        self.assertIn("- Decided by: Dana Smith, at 2026-11-21T09:00:00+00:00", text)
        self.assertIn("- What changed: Summary of amendment 1.", text)
        self.assertIn("- Moved to SLICE-008: FR-31, FR-32", text)
        self.assertIn("> " + WORDS, text)
        # the effects still read from spec.json, which is the amended spec
        self.assertIn("## Effects on shipped behaviour", text)
        self.assertIn("- SLICE-003/FR-02: changed, by FR-01 in this slice.", text)
        self.assertLess(text.index("## Amendments"), text.index("## Effects on shipped behaviour"))
        self.assertEqual(text, self.render({"amendments": [amendment(1), amendment(2, undone=UNDONE), amendment(3)]}), "the same inputs give the same text")

    def test_a_persons_words_are_made_inert(self):
        text = self.render({"amendments": [amendment(1, words="Fixes #3 @octocat <script>x</script>")]})
        self.assertNotIn("@octocat", text)
        self.assertNotIn("<script>", text)
        self.assertNotIn("Fixes #3", text)

    def test_a_record_without_amendments_is_as_before(self):
        for info in ({}, {"amendments": [amendment(1, undone=UNDONE)]}):
            text = self.render(info)
            self.assertNotIn("Amendment", text)
            self.assertIn("- Spec: specs/slices/SLICE-009-invite.md\n", text)


class AgentRule(unittest.TestCase):
    def test_rule_two_names_the_one_way_a_spec_changes(self):
        text = (ROOT / "templates" / "claude-block.md").read_text()
        self.assertIn("Never edit the spec to match the code. The one way a spec in the line changes is a person's decision", text)


if __name__ == "__main__":
    unittest.main()
