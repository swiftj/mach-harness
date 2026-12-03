"""0.37.1: a ticket driven in the conversation still tells its slice's issue.

Where no Factory can run (an organization's settings switch off --plugin-dir), a person drives each ticket by hand. The slice's
issue was then told it shipped only by a later pull or a supervisor's pass, so Product Studio kept showing it as building. The
step a person drives, and the status a person asks for, now bring the issue level; a supervised execution never does."""

import io
import json
import os
import sys
import unittest
from contextlib import redirect_stderr, redirect_stdout
from pathlib import Path
from unittest import mock

ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT / "tests"))
sys.path.insert(0, str(ROOT / "skills" / "run" / "scripts"))
import run  # noqa: E402
from test_mach_product_intake import Base  # noqa: E402


class ByHandTest(Base):
    def run_main(self, *argv):
        out, err = io.StringIO(), io.StringIO()
        with redirect_stdout(out), redirect_stderr(err):
            code = run.main(["--project", str(self.eng), *argv])
        return code, out.getvalue(), err.getvalue()

    def merged_by_hand(self):
        """SLICE-001 from its issue, dispatched, then driven to merged with no pull, intake or supervisor after the dispatch."""
        number = self.ready("SLICE-001")
        self.product("intake")
        self.product("dispatch", "SLICE-001")
        self.integrate(str(number))
        self.set_cell(str(number), stage="merged")
        self.assertEqual(self.gh()["issues"][str(number)]["state"], "OPEN", "nothing has told the issue yet")
        return number

    def assert_shipped_once(self, number):
        issue = self.gh()["issues"][str(number)]
        self.assertEqual((issue["state"], self.labels_of(number)), ("CLOSED", ["mach:shipped", "mach:slice"]))
        said = [body for body in self.comments_on(number) if body.startswith("SLICE-001 revision 1 is merged into the integration branch.")]
        self.assertEqual(len(said), 1)

    def test_the_next_step_a_person_drives_tells_the_issue_it_shipped(self):
        number = self.merged_by_hand()
        code, out, err = self.run_main("next", str(number))
        self.assertEqual(code, 0, err + out)
        self.assert_shipped_once(number)
        self.run_main("next", str(number))
        self.run_main("status")
        self.assert_shipped_once(number)

    def test_after_cleanup_the_status_still_tells_it(self):
        number = self.merged_by_hand()
        self.clean_up(str(number))  # the cleanup station ran before anything looked
        self.assertFalse((self.eng / ".factory/worktrees" / str(number)).exists())
        code, out, err = self.run_main("status")
        self.assertEqual(code, 0, err + out)
        self.assert_shipped_once(number)

    def test_a_supervised_execution_leaves_it_to_its_supervisor(self):
        number = self.merged_by_hand()
        with mock.patch.dict(os.environ, {run.EXECUTION_ENV: "exec-1"}):
            run.slice_status_now(run.Project(self.eng))
        self.assertEqual(self.gh()["issues"][str(number)]["state"], "OPEN")

    def test_a_slice_that_is_not_on_the_main_branch_is_looked_at_once_per_stage(self):
        number = self.ready("SLICE-001")
        self.product("intake")
        self.product("dispatch", "SLICE-001")
        self.set_cell(str(number), stage="merged")  # its stage says merged, but the main branch does not hold it
        line = run.factory(run.Project(self.eng))[1]
        self.assertTrue(line.sync_status()["synced"])
        self.assertEqual(line.ledger()["status_synced"], {str(number): "merged"})
        self.assertEqual(line.sync_status(), {"synced": False}, "not looked at again until its stage changes")
        self.assertEqual(self.gh()["issues"][str(number)]["state"], "OPEN")

    def test_an_ordinary_step_reads_the_ledger_and_nothing_else(self):
        number = self.ready("SLICE-001")
        self.product("intake")
        self.product("dispatch", "SLICE-001")
        line = run.factory(run.Project(self.eng))[1]
        calls = len(self.gh_calls())
        with mock.patch.object(type(line), "plan", side_effect=AssertionError("no plan for a ticket that is still being built")):
            self.assertEqual(line.sync_status(), {"synced": False})
        self.assertEqual(len(self.gh_calls()), calls)


if __name__ == "__main__":
    unittest.main()
