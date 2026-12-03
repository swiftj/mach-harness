"""0.37.1: a project folder that does not exist is said in plain words by every station's script, never met later as an
operating-system error (reported as an internal FileNotFoundError in `ticket.py update`)."""

import os
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path
from unittest import mock

ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT / "skills" / "ticket" / "scripts"))
import ticket  # noqa: E402

COMMANDS = {
    "ticket/scripts/ticket.py": ["--provider", "github", "update", "5", "--comment", "hello"],
    "intent/scripts/cell.py": ["status", "5"],
    "build/scripts/build.py": ["start", "5"],
    "verify/scripts/verify.py": ["start", "5"],
    "review/scripts/review.py": ["start", "5"],
    "merge/scripts/merge.py": ["plan", "5"],
    "cleanup/scripts/cleanup.py": ["plan", "5"],
    "audit/scripts/audit.py": ["run"],
    "observe/scripts/observe.py": ["status"],
    "run/scripts/run.py": ["status"],
}


class MissingFolderTest(unittest.TestCase):
    def run_script(self, script, argv, cwd=None):
        env = dict(os.environ, PYTHONDONTWRITEBYTECODE="1", HOME=self.home)
        return subprocess.run([sys.executable, str(ROOT / "skills" / script), *argv], capture_output=True, text=True, cwd=cwd or str(ROOT), env=env)

    def setUp(self):
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        self.home = folder.name  # an internal error, if one were recorded, would land here and not in the person's own folder

    def test_every_station_says_so_and_none_fails_with_a_traceback(self):
        gone = str(Path(self.home) / "worktrees" / "5" / "repo")
        for script, argv in COMMANDS.items():
            with self.subTest(script=script):
                done = self.run_script(script, ["--project", gone, *argv])
                self.assertEqual(done.returncode, 2, done.stderr + done.stdout)
                self.assertIn("is not a folder that exists", done.stderr)
                self.assertIn("Run this from the project's own folder", done.stderr)
                self.assertNotIn("Traceback", done.stderr)

    def test_a_repository_name_given_as_the_folder_is_named_as_the_mistake(self):
        """As reported: `ticket.py --provider github --project owner/repo update ...`, the tracker's repository in the folder's place."""
        done = self.run_script("ticket/scripts/ticket.py", ["--provider", "github", "--project", "acme/widgets", "update", "5", "--comment", "hello"])
        self.assertEqual(done.returncode, 2, done.stderr)
        for said in ("is not a folder that exists", "'acme/widgets' reads like a repository's name", "leave --project out"):
            self.assertIn(said, done.stderr)
        self.assertNotIn("Traceback", done.stderr)

    def test_a_folder_removed_under_the_person_is_said_too(self):
        with tempfile.TemporaryDirectory() as folder:
            here = Path(folder) / "repo"
            here.mkdir()
            script = ("import os, sys; os.chdir(sys.argv[1]); os.rmdir(sys.argv[1]); sys.argv = [sys.argv[2], 'list']; "
                      "import runpy; runpy.run_path(sys.argv[0], run_name='__main__')")
            done = subprocess.run([sys.executable, "-c", script, str(here), str(ROOT / "skills/ticket/scripts/ticket.py")], capture_output=True, text=True,
                                  env=dict(os.environ, PYTHONDONTWRITEBYTECODE="1", HOME=self.home))
        self.assertEqual(done.returncode, 2, done.stderr)
        self.assertIn("the folder this was run from no longer exists", done.stderr)
        self.assertNotIn("Traceback", done.stderr)

    def test_a_tracker_command_that_cannot_be_started_is_a_refusal(self):
        with mock.patch.object(ticket.shutil, "which", lambda name: "/usr/bin/" + name), \
                mock.patch.object(ticket.subprocess, "run", side_effect=FileNotFoundError(2, "No such file or directory")):
            with self.assertRaises(ticket.TrackerFailed) as caught:
                ticket.run(["gh", "issue", "view", "5"], Path("/no/such/folder"))
        self.assertIn("could not be run from /no/such/folder", str(caught.exception))


if __name__ == "__main__":
    unittest.main()
