"""A product manager's log on an older release, read against this code (NEXT 2.0):

- #5   A GitHub tool that is installed but refused (GraphQL turned off, a permission refused, a sandbox in the way) is treated as
       no GitHub tool: Product Studio uses the ready folder and says what GitHub said; studio.handoff "folder" forces it; and this
       computer's Factory takes such a folder in by itself.
- #34  `--first` puts named slices ahead of the other ready ones, for one command; a dependency still holds one back.
- #16  git.keep_records commits Product Studio's drafts, the local tickets and the intake ledger as they change.
- #8   A folder brought in by hand and later committed is the slice already taken in, never "not accepted".
- #27  A spec that names another slice it does not depend on is warned about, where the dependencies are known.
"""

import io
import json
import os
import subprocess
import sys
import tempfile
import unittest
from contextlib import redirect_stderr, redirect_stdout
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT / "tests"))
sys.path.insert(0, str(ROOT / "skills" / "intent" / "scripts"))
sys.path.insert(0, str(ROOT / "skills" / "ticket" / "scripts"))
import keep_records  # noqa: E402
import validate_slice  # noqa: E402
from test_mach_product_intake import Base as IntakeBase  # noqa: E402
from test_mach_product_issues import NETWORK_DOWN, IssuesBase, git, spec_for  # noqa: E402

GRAPHQL_REFUSED = "GraphQL: Resource not accessible by integration (repository)"
SANDBOXED = 'Post "https://api.github.com/graphql": dial tcp 140.82.112.6:443: connect: operation not permitted'


class RefusedGitHubTest(IssuesBase):
    def test_graphql_refused_sends_the_slice_to_the_folder_with_githubs_words(self):
        self.project_and_epic()
        self.drafted()
        self.gh_fails("repo view", GRAPHQL_REFUSED, once=False)
        result = self.ready()
        self.assertEqual(result["saved_to"], "folder")
        self.assertIn("GitHub refused the calls Product Studio needs on this computer", result["why_folder"])
        self.assertIn("Resource not accessible by integration", result["why_folder"])
        self.assertTrue(self.draft(self.a, "product/ready/SLICE-001/slice.json").is_file())
        self.assertEqual(self.writes(), [])

    def test_a_sandbox_that_stops_gh_sends_the_slice_to_the_folder(self):
        self.project_and_epic()
        self.drafted()
        self.gh_fails("repo view", SANDBOXED, once=False)
        result = self.ready()
        self.assertEqual(result["saved_to"], "folder")
        self.assertIn("stopped the GitHub tool from reaching GitHub", result["why_folder"])
        self.assertIn("operation not permitted", result["why_folder"])

    def test_out_of_reach_before_anything_was_saved_to_github_uses_the_folder(self):
        self.project_and_epic()
        self.drafted()
        self.gh_fails("repo view", NETWORK_DOWN, once=False)
        result = self.ready()
        self.assertEqual(result["saved_to"], "folder")
        self.assertIn("could not be reached", result["why_folder"])

    def test_out_of_reach_in_a_workspace_on_github_waits_rather_than_split_it(self):
        self.project_and_epic()
        self.drafted()
        self.ready()
        second = self.drafted(title="Remove a teammate")
        self.gh_fails("repo view", NETWORK_DOWN, once=False)
        refused = self.refused(self.a, "slice", "ready", second)
        self.assertIn("Try again in a moment", refused)
        self.assertFalse(self.draft(self.a, "product/ready").exists())

    def test_a_slice_on_github_is_never_moved_to_the_folder_when_github_refuses(self):
        self.project_and_epic()
        self.drafted()
        self.ready()
        self.ok(self.a, "slice", "reopen", "SLICE-001")
        self.write_slice(self.a, "SLICE-001", extra="\nMore.\n")
        self.gh_fails("repo view", GRAPHQL_REFUSED, once=False)
        refused = self.refused(self.a, "slice", "ready", "SLICE-001")
        self.assertIn("already saved on GitHub", refused)
        self.assertIn("Resource not accessible", refused)
        self.assertFalse(self.draft(self.a, "product/ready").exists())

    def test_the_setting_sends_the_hand_off_to_the_folder_without_asking_github(self):
        (self.a / ".factory").mkdir(exist_ok=True)
        (self.a / ".factory/config.json").write_text(json.dumps({"studio": {"handoff": "folder"}}))
        self.project_and_epic()
        self.drafted()
        calls = len(self.gh()["calls"])
        result = self.ready()
        self.assertEqual(result["saved_to"], "folder")
        self.assertIn('studio.handoff is "folder"', result["why_folder"])
        self.assertEqual(self.gh()["calls"][calls:], [])


class FolderHereTest(IntakeBase):
    """Product Studio and the Factory on one computer, and GitHub not used for the hand-off: the next intake takes the slice in."""

    def studio_here(self):
        config = json.loads((self.eng / ".factory/config.json").read_text())
        config["studio"] = {"handoff": "folder"}
        (self.eng / ".factory/config.json").write_text(json.dumps(config))
        self.project_and_epic(self.eng)
        slice_id = self.drafted(self.eng)
        self.assertEqual(self.ok(self.eng, "slice", "ready", slice_id)["saved_to"], "folder")
        return slice_id

    def test_a_slice_studio_put_in_its_ready_folder_here_is_taken_in(self):
        slice_id = self.studio_here()
        report = self.product("intake")
        self.assertEqual([item["slice_id"] for item in report["created"]], [slice_id])
        self.assertEqual(self.ledger()["slices"][slice_id]["source"], "import")
        again = self.product("intake")
        self.assertEqual((again["created"], again["unchanged"], again["not_accepted"]), ([], [slice_id], []))

    def test_the_same_folder_committed_later_is_the_slice_already_taken_in(self):
        """Log #8: a folder brought in by hand and then committed was 'Not accepted, never built' on every pull."""
        slice_id = self.studio_here()
        self.product("intake")
        target = self.eng / "product/ready" / slice_id
        target.mkdir(parents=True)
        for path in (self.eng / ".factory/studio/draft/product/ready" / slice_id).iterdir():
            (target / path.name).write_bytes(path.read_bytes())
        git(self.eng, "add", "product/ready")
        git(self.eng, "commit", "-q", "-m", "ready by hand")
        git(self.eng, "push", "-q", "origin", "main")
        git(self.eng, "fetch", "-q", "origin")
        report = self.product("intake")
        self.assertEqual((report["created"], report["not_accepted"], report["unchanged"]), ([], [], [slice_id]))


class ImportedThenCommittedTest(IntakeBase):
    def test_an_imported_folder_committed_later_is_not_refused(self):
        slice_id = self.slice(self.a, "Invite a teammate")
        outside = self.root / "handed" / slice_id
        outside.mkdir(parents=True)
        for name, text in self.folders[slice_id].items():
            (outside / name).write_text(text)
        self.product("import", str(outside))
        self.publish(self.a, slice_id)
        report = self.product("intake")
        self.assertEqual((report["created"], report["not_accepted"], report["unchanged"]), ([], [], [slice_id]))


class PutFirstTest(IntakeBase):
    def three(self, depends_second=False):
        config = json.loads((self.eng / ".factory/config.json").read_text())
        config["factory"] = {"max_parallel": 1}
        (self.eng / ".factory/config.json").write_text(json.dumps(config))
        ids = [self.slice(self.a, "One"), None, None]
        ids[1] = self.slice(self.a, "Two", depends=[ids[0]] if depends_second else [])
        ids[2] = self.slice(self.a, "Three")
        self.publish(self.a, *ids)
        self.product("intake")
        return ids

    def test_a_slice_put_first_goes_ahead_and_nothing_else_moves(self):
        one, two, three = self.three()
        plain = self.product("plan")
        self.assertEqual(plain["order"], [one, two, three])
        self.assertNotIn("put_first", plain)
        plan = self.product("plan", "--first", three)
        self.assertEqual((plan["order"], plan["dispatchable"]), ([three, one, two], [three]))
        (said,) = plan["put_first"]
        self.assertEqual((said["slice_id"], said["state"], said["first"]), (three, "ready", True))
        self.assertIn("goes ahead of the other ready slices", said["words"])
        both = self.product("plan", "--first", three, "--first", two)
        self.assertEqual(both["order"], [three, two, one])
        self.assertEqual(self.product("plan")["order"], [one, two, three])  # never stored

    def test_a_dependency_still_holds_a_slice_put_first_and_the_answer_says_so(self):
        one, two, three = self.three(depends_second=True)
        plan = self.product("plan", "--first", two)
        self.assertEqual(plan["dispatchable"], [one])
        (said,) = plan["put_first"]
        self.assertEqual((said["state"], said["first"]), ("blocked", False))
        self.assertIn("still waits", said["words"])
        self.assertIn(one, said["words"])

    def test_a_name_that_is_not_taken_in_is_said_and_the_rest_keeps_its_order(self):
        one, two, three = self.three()
        plan = self.product("plan", "--first", "SLICE-099")
        self.assertEqual(plan["order"], [one, two, three])
        self.assertIn("is not a slice this Factory has taken in", plan["put_first"][0]["words"])

    def test_pull_puts_it_first(self):
        one, two, three = self.three()
        out, err = io.StringIO(), io.StringIO()
        sys.path.insert(0, str(ROOT / "skills" / "run" / "scripts"))
        import run
        with redirect_stdout(out), redirect_stderr(err):
            code = run.main(["--project", str(self.eng), "pull", "--dry-run", "--json", "--first", three])
        self.assertEqual(code, 0, err.getvalue() + out.getvalue())
        report = json.loads(out.getvalue())
        self.assertEqual([item["slice_id"] for item in report["start_now"]], [three])
        self.assertIn(f"Put first: {three} goes ahead of the other ready slices.", report["in_words"])

    def test_dispatch_of_every_ready_slice_puts_it_first(self):
        one, two, three = self.three()
        result = self.product("dispatch", "--ready", "--first", three)
        self.assertEqual([item["slice_id"] for item in result["dispatched"]], [three])


class SliceMentionTest(unittest.TestCase):
    def analyze(self, extra, dependencies):
        text = spec_for("SLICE-002").replace("## Assumptions\n", "## Assumptions\n\n" + extra + "\n", 1)
        findings, _ = validate_slice.analyze(text, "SLICE-002-invite-teammate.md", dependencies=dependencies)
        return [f for f in findings if f.rule == "undeclared-slice-dependency"]

    def test_naming_a_slice_it_does_not_depend_on_is_a_warning(self):
        (found,) = self.analyze("- The invitation uses the team list from SLICE-001 and SLICE-001's roles.", [])
        self.assertEqual(found.severity, "warning")
        self.assertIn("names SLICE-001, which SLICE-002 does not depend on", found.message)

    def test_a_declared_dependency_or_no_list_says_nothing(self):
        self.assertEqual(self.analyze("- The invitation uses the team list from SLICE-001.", ["SLICE-001"]), [])
        self.assertEqual(self.analyze("- The invitation uses the team list from SLICE-001.", None), [])

    def test_deferred_items_and_code_are_not_read(self):
        self.assertEqual(self.analyze("- Uses `SLICE-007` only as an example name.", []), [])
        text = spec_for("SLICE-002", deferred="SLICE-009")
        findings, _ = validate_slice.analyze(text, "SLICE-002-invite-teammate.md", dependencies=[])
        self.assertEqual([f for f in findings if f.rule == "undeclared-slice-dependency"], [])


def git_in(folder, *args):
    return subprocess.run(["git", *args], cwd=str(folder), capture_output=True, text=True)


class KeepRecordsTest(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.project = Path(self.tmp.name).resolve()
        for args in (("init", "-q", "-b", "main"), ("config", "user.name", "Erin"), ("config", "user.email", "e@example.com"),
                     ("config", "commit.gpgsign", "false")):
            git_in(self.project, *args)
        (self.project / ".gitignore").write_text(".factory/\n")
        (self.project / "app.py").write_text("print(1)\n")
        git_in(self.project, "add", "-A")
        git_in(self.project, "commit", "-q", "-m", "start")
        files = {".factory/tickets/LOCAL-001.md": "# A ticket\n", ".factory/studio/draft/product/slices/SLICE-001.json": "{}\n",
                 ".factory/studio/issues.json": "{}\n", ".factory/intake/ledger.json": "{}\n", ".factory/intake/received/a.md": "why\n",
                 ".factory/intake/lock": "{}", ".factory/intake/events.jsonl": "{}\n", ".factory/studio/session.json": "{}",
                 ".factory/studio/issues.json.lock": "", ".factory/cache/x": "x", ".factory/local/factory.json": "{}"}
        for name, text in files.items():
            (self.project / name).parent.mkdir(parents=True, exist_ok=True)
            (self.project / name).write_text(text)

    def setting(self, on):
        (self.project / ".factory/config.json").write_text(json.dumps({"git": {"keep_records": on}}))

    def committed(self):
        return sorted(git_in(self.project, "ls-tree", "-r", "--name-only", "HEAD").stdout.split())

    def test_off_by_default_nothing_is_committed(self):
        self.assertIsNone(keep_records.commit(self.project))
        self.setting(False)
        self.assertIsNone(keep_records.commit(self.project))
        self.assertEqual(self.committed(), [".gitignore", "app.py"])

    def test_on_it_commits_exactly_the_records_and_nothing_a_person_staged(self):
        self.setting(True)
        (self.project / "app.py").write_text("print(2)\n")
        git_in(self.project, "add", "app.py")  # a person's own staged change stays theirs
        self.assertIsNone(keep_records.commit(self.project))
        self.assertEqual(self.committed(), [".factory/intake/ledger.json", ".factory/intake/received/a.md",
                                            ".factory/studio/draft/product/slices/SLICE-001.json", ".factory/studio/issues.json",
                                            ".factory/tickets/LOCAL-001.md", ".gitignore", "app.py"])
        self.assertEqual(git_in(self.project, "show", "HEAD:app.py").stdout, "print(1)\n")
        self.assertEqual(git_in(self.project, "diff", "--cached", "--name-only").stdout.split(), ["app.py"])
        self.assertEqual(git_in(self.project, "log", "-1", "--format=%s").stdout.strip(), keep_records.MESSAGE)
        count = git_in(self.project, "rev-list", "--count", "HEAD").stdout.strip()
        self.assertIsNone(keep_records.commit(self.project))  # nothing changed: no second commit
        self.assertEqual(git_in(self.project, "rev-list", "--count", "HEAD").stdout.strip(), count)
        (self.project / ".factory/tickets/LOCAL-001.md").unlink()  # a record removed is committed as removed
        self.assertIsNone(keep_records.commit(self.project))
        self.assertNotIn(".factory/tickets/LOCAL-001.md", self.committed())

    def test_not_on_a_branch_it_says_why_and_commits_nothing(self):
        self.setting(True)
        git_in(self.project, "checkout", "-q", "--detach")
        self.assertIn("not on a branch", keep_records.commit(self.project))
        self.assertEqual(self.committed(), [".gitignore", "app.py"])

    def test_a_ticket_command_commits_the_local_ticket(self):
        self.setting(True)
        (self.project / ".factory/config.json").write_text(json.dumps({"git": {"keep_records": True}, "tickets": {"provider": "local"}}))
        done = subprocess.run([sys.executable, str(ROOT / "skills/ticket/scripts/ticket.py"), "--project", str(self.project), "create",
                               "--title", "Kept in Git"], capture_output=True, text=True)
        self.assertEqual(done.returncode, 0, done.stderr)
        self.assertTrue(any(name.startswith(".factory/tickets/") and name != ".factory/tickets/LOCAL-001.md" for name in self.committed()))


if __name__ == "__main__":
    unittest.main()
