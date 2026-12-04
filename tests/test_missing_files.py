"""0.37.1: committed files that are simply missing from a ticket's checkout (reported after a build in lanes: three files in a
folder no task touched showed as deleted, with nothing staged, and cleanup refused over them).

A missing committed file is not unsaved work: the branch's last commit holds every byte. Cleanup says which files they are and goes
on. A real uncommitted change still stops it. The doctor names committed paths that Claude Code's sandbox will not let Git write."""

import json
import shutil
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path
from unittest import mock

ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT / "tests"))
sys.path.insert(0, str(ROOT / "skills" / "run" / "scripts"))
import doctor  # noqa: E402
import test_cleanup  # noqa: E402
from test_cleanup import Base, git  # noqa: E402

cleanup = test_cleanup.cleanup

EDITOR = {".vscode/settings.json": "{}\n", ".vscode/launch.json": "{}\n", ".vscode/extensions.json": "{}\n"}


class CleanupTest(Base):
    def sample_project(self):
        super().sample_project()
        self.put(self.project, EDITOR)
        self.commit_main()

    def lose(self):
        """What a checkout looks like when something outside a task took committed files away, or could never write them."""
        for name in EDITOR:
            (self.work / name).unlink()
        (self.work / ".vscode").rmdir()

    def test_cleanup_goes_on_and_says_which_files_were_missing(self):
        self.merged_and_approved()
        self.lose()
        self.assertEqual(sorted(line[:2] for line in git(self.work, "status", "--porcelain").stdout.splitlines()), [" D", " D", " D"])
        plan = self.c_ok("plan", "LOCAL-001")
        self.assertEqual((plan["allowed"], plan["uncommitted"]), (True, []))
        self.assertEqual(plan["missing_files"], sorted(EDITOR))
        for said in ("3 committed file(s) are not in the ticket's checkout", ".vscode/settings.json", "removing the checkout loses nothing",
                     "No task of the ticket removed them"):  # no earlier cleanup was refused here
            self.assertIn(said, plan["missing_note"])
        done = self.c_ok("run", "LOCAL-001")
        self.assertEqual((done["status"], done["missing_files"]), ("CLEANED", sorted(EDITOR)))
        self.assertFalse(self.work.exists())
        self.assertEqual(git(self.project, "show", "HEAD:.vscode/settings.json").stdout, "{}\n", "the files are where they always were: in the commit")

    def test_a_real_change_still_stops_it_and_a_missing_file_beside_it_is_not_what_is_named(self):
        self.merged_and_approved()
        self.lose()
        self.put(self.work, {"app/invite.py": "def invite(email):\n    return 'changed and not committed'\n"})
        refusal = self.c_refused("run", "LOCAL-001")
        self.assertIn("uncommitted changes (app/invite.py)", refusal)
        self.assertNotIn(".vscode", refusal)

    def test_a_staged_deletion_is_a_persons_change_and_still_stops_it(self):
        self.merged_and_approved()
        git(self.work, "rm", "-q", ".vscode/launch.json")
        self.assertIn(".vscode/launch.json", self.c_refused("run", "LOCAL-001"))

    def test_a_checkout_with_nothing_missing_says_nothing(self):
        self.merged_and_approved()
        plan = self.c_ok("plan", "LOCAL-001")
        self.assertEqual((plan["missing_files"], plan["missing_note"]), ([], None))


class RemovalRefusedTest(Base):
    """What the report turned out to be: Git began removing the checkout, was refused part of the way, and the files it had already
    removed then looked like someone's uncommitted deletions to the next cleanup."""

    def sample_project(self):
        super().sample_project()
        self.put(self.project, {"product-doc/deck.pptx": "slides\n", "product-doc/MEMORY.md": "m\n", "product-doc/notes.md": "n\n"})
        self.commit_main()

    def refuse_part_way(self):
        """Stand in for Git inside the sandbox: it removes one folder of the checkout, then is refused at a protected one."""
        real = cleanup.git

        def fake(cwd, *argv):
            if argv[:2] == ("worktree", "remove"):
                shutil.rmtree(str(self.work / "product-doc"))
                return subprocess.CompletedProcess(argv, 128, "", f"error: failed to delete '{self.work}': Operation not permitted")
            return real(cwd, *argv)
        return mock.patch.object(cleanup, "git", fake)

    def test_a_refused_removal_says_what_happened_and_the_next_run_is_not_stopped_by_it(self):
        self.merged_and_approved()
        (self.work / ".claude").mkdir()
        (self.work / ".claude" / "settings.local.json").write_text("{}\n")
        with self.refuse_part_way():
            code, out, err = self.run_cleanup("run", "LOCAL-001")
        self.assertEqual(code, 1, out)
        for said in ("Git began removing the ticket's checkout", "was refused part of the way", "Operation not permitted",
                     "The checkout holds .claude", "never lets a command write or delete", "Nothing is lost",
                     "show as deleted in that checkout", "worktree remove --force", "Then run cleanup again"):
            self.assertIn(said, err)
        record = json.loads((self.cellroot / "cell.json").read_text())["cleanup_removal"]
        self.assertEqual(record["sandbox_names"], [".claude"])
        self.assertIn("Operation not permitted", record["git_said"])
        # The next look is not taken in by the files that removal had already taken.
        plan = self.c_ok("plan", "LOCAL-001")
        self.assertTrue(plan["allowed"], plan["refusals"])
        self.assertEqual(plan["missing_files"], ["product-doc/MEMORY.md", "product-doc/deck.pptx", "product-doc/notes.md"])
        self.assertIn("An earlier cleanup began removing this checkout and Git was refused part of the way", plan["missing_note"])
        self.assertEqual(plan["removal_refused_before"]["sandbox_names"], [".claude"])
        # Once the person has removed the checkout, cleanup finishes from there.
        shutil.rmtree(str(self.work / ".claude"))
        self.assertEqual(self.c_ok("run", "LOCAL-001")["status"], "CLEANED")
        self.assertFalse(self.work.exists())

    def test_a_checkout_a_shell_worked_in_is_explained_when_nothing_protected_is_in_it(self):
        """As reported: no .claude folder in the checkout, yet Git was refused, because the session's shell had been inside it."""
        self.merged_and_approved()
        with self.refuse_part_way():
            code, out, err = self.run_cleanup("run", "LOCAL-001")
        self.assertEqual(code, 1, out)
        for said in ("Operation not permitted", "a folder a shell in this session has worked in", "Nothing is wrong with the ticket",
                     "from a terminal outside Claude Code", "never `cd` into a ticket's checkout"):
            self.assertIn(said, err)
        self.assertNotIn("The checkout holds", err)

    def test_agents_are_told_to_stay_out_of_a_tickets_checkout(self):
        block = (ROOT / "templates" / "claude-block.md").read_text()
        skill = (ROOT / "skills" / "run" / "SKILL.md").read_text()
        for text in (block, skill):
            self.assertIn("Never `cd` into a ticket's cell or its checkout", text)
            self.assertIn("git -C <path>", text)
        self.assertIn("change back to the project's folder", skill)

    def test_the_names_the_sandbox_protects_are_found_at_the_top_and_one_folder_down(self):
        self.merged_and_approved()
        self.put(self.work, {".vscode/settings.json": "{}", "web/.idea/workspace.xml": "<x/>", "a/b/.claude/x": "", "docs/vscode.md": ""})
        self.assertEqual(cleanup.sandbox_names_in(self.work), [".vscode", "web/.idea"])


class DoctorTest(unittest.TestCase):
    def project(self, files):
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        root = Path(folder.name)
        subprocess.run(["git", "init", "-q", "-b", "main"], cwd=str(root), check=True)
        for name, text in files.items():
            (root / name).parent.mkdir(parents=True, exist_ok=True)
            (root / name).write_text(text)
        subprocess.run(["git", "add", "-A"], cwd=str(root), check=True)
        return root

    def test_it_names_the_committed_paths_the_sandbox_protects(self):
        root = self.project({**EDITOR, "services/api/.idea/workspace.xml": "<x/>\n", ".gitmodules": "", "src/app.py": "", "docs/vscode.md": ""})
        rows = doctor.check_sandbox_paths(root)
        self.assertEqual([(row["id"], row["status"]) for row in rows], [("workspace.sandbox_paths", "warn")])
        for said in (".vscode/", "services/api/.idea/", ".gitmodules", "show in that checkout as deleted", "cleanup does not stop for them"):
            self.assertIn(said, rows[0]["detail"])
        self.assertNotIn("docs/vscode.md", rows[0]["detail"])
        self.assertNotIn("—", rows[0]["detail"] + rows[0]["fix"])

    def test_no_row_when_the_project_commits_none(self):
        self.assertEqual(doctor.check_sandbox_paths(self.project({"src/app.py": "", ".claude/settings.json": "{}"})), [])


if __name__ == "__main__":
    unittest.main()
