"""Tests for the number each checkout's commands receive (MACH_CELL_INDEX, MACH_PORT_BASE; command_env.checkout_number) and the
audit's note on a fixed port in the project's test or server setup."""

import json
import os
import sys
import tempfile
import types
import unittest
from pathlib import Path
from unittest import mock

ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT / "skills" / "intent" / "scripts"))
sys.path.insert(0, str(ROOT / "skills" / "build" / "scripts"))
sys.path.insert(0, str(ROOT / "skills" / "audit" / "scripts"))
import audit  # noqa: E402
import build  # noqa: E402
import command_env  # noqa: E402

SHOW = "import json, os; print(json.dumps({k: os.environ.get(k) for k in ('MACH_CELL_INDEX', 'MACH_PORT_BASE')}))"


class Base(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.top = Path(self.tmp.name).resolve()
        self.home = self.top / "home"
        self.home.mkdir()
        patcher = mock.patch.dict(os.environ, {"HOME": str(self.home), "XDG_CACHE_HOME": str(self.home / ".cache")})
        patcher.start()
        self.addCleanup(patcher.stop)
        command_env.reset()
        self.addCleanup(command_env.reset)

    def folder(self, name):
        path = self.top / name
        path.mkdir(parents=True, exist_ok=True)
        return path


class NumberTest(Base):
    def numbers_file(self):
        return command_env.number_places(dict(os.environ))[0] / command_env.NUMBERS_FILE

    def test_checkouts_that_exist_together_never_share_a_number_and_each_keeps_its_own(self):
        project, cell, lane = self.folder("project"), self.folder("project/.factory/worktrees/T-1/repo"), self.folder("project/.factory/worktrees/T-1/lanes/a/repo")
        numbers = [command_env.checkout_number(path) for path in (project, cell, lane)]
        self.assertEqual(numbers, [1, 2, 3])
        command_env.reset()  # another station run reads them from the file
        self.assertEqual([command_env.checkout_number(path) for path in (lane, project, cell)], [3, 1, 2])
        held = json.loads(self.numbers_file().read_text())["checkouts"]
        self.assertEqual(sorted(item["number"] for item in held.values()), [1, 2, 3])

    def test_a_checkout_that_is_gone_gives_its_number_back(self):
        first, second = self.folder("one"), self.folder("two")
        self.assertEqual([command_env.checkout_number(first), command_env.checkout_number(second)], [1, 2])
        first.rmdir()
        command_env.reset()
        self.assertEqual(command_env.checkout_number(self.folder("three")), 1)
        self.assertEqual(command_env.checkout_number(second), 2)

    def test_every_command_gets_the_number_and_a_port_base_and_the_setting_may_set_them(self):
        project = self.folder("project")
        env, _ = command_env.environment(project, project, ["true"])
        self.assertEqual((env["MACH_CELL_INDEX"], env["MACH_PORT_BASE"]), ("1", "20010"))
        cell = self.folder("project/cell")
        ran = build.run_command(types.SimpleNamespace(project=project, work=cell), f"{sys.executable} -c \"{SHOW}\"", 60)
        self.assertEqual(json.loads(ran["output"].strip().splitlines()[-1]), {"MACH_CELL_INDEX": "2", "MACH_PORT_BASE": "20020"})
        (project / ".factory").mkdir()
        (project / ".factory" / "config.json").write_text(json.dumps({"commands": {"env": {"MACH_PORT_BASE": "4000"}}}))
        command_env.reset()
        env, _ = command_env.environment(project, cell, ["true"])
        self.assertEqual((env["MACH_CELL_INDEX"], env["MACH_PORT_BASE"]), ("2", "4000"))

    def test_with_no_place_to_keep_them_the_number_is_made_from_the_path(self):
        here = self.folder("here")
        with mock.patch.object(command_env, "number_places", return_value=[self.top / "file" / "below"]):
            (self.top / "file").write_text("a file, not a folder")
            number = command_env.checkout_number(here)
            command_env.reset()
            self.assertEqual(command_env.checkout_number(here), number, "always the same for the same checkout")
        self.assertTrue(1 <= number <= command_env.LARGEST_NUMBER)
        self.assertLess(command_env.port_base(command_env.LARGEST_NUMBER) + command_env.PORTS_EACH, 65536)

    def test_an_unwritable_first_place_falls_back_to_the_second(self):
        if hasattr(os, "geteuid") and os.geteuid() == 0:
            self.skipTest("as root, a read-only folder refuses nothing")
        locked = self.folder("locked")
        os.chmod(str(locked), 0o555)
        self.addCleanup(lambda: os.chmod(str(locked), 0o755))
        second = self.top / "second"
        with mock.patch.object(command_env, "number_places", return_value=[locked / "mach", second]):
            self.assertEqual(command_env.checkout_number(self.folder("a")), 1)
        self.assertTrue((second / command_env.NUMBERS_FILE).is_file())


class FixedPortNoteTest(Base):
    def project(self, files):
        project = self.folder("project")
        for name, text in files.items():
            (project / name).parent.mkdir(parents=True, exist_ok=True)
            (project / name).write_text(text)
        return project

    def test_fixed_ports_in_the_test_and_server_setup_are_named_in_a_note(self):
        project = self.project({
            "package.json": json.dumps({"scripts": {"dev": "vite --port 5173", "test": "vitest run", "e2e": "PORT=3000 playwright test"}}),
            "playwright.config.ts": "export default {\n  use: { baseURL: 'http://localhost:3000' },\n  // url: 'http://localhost:9999'\n};\n",
            "docker-compose.yml": "services:\n  db:\n    ports:\n      - \"5432:5432\"\n",
            "vite.config.ts": "export default { server: { port: Number(process.env.MACH_PORT_BASE ?? 5173) } };\n",
        })
        found = audit.fixed_ports(audit.Repo(project))
        self.assertEqual(sorted((item["file"], item["where"], item["port"]) for item in found),
                         [("docker-compose.yml", "line 4", 5432), ("package.json", 'script "dev"', 5173), ("package.json", 'script "e2e"', 3000),
                          ("playwright.config.ts", "line 2", 3000)])
        note = audit.port_notes(found)[0]
        for words in ("MACH_CELL_INDEX", "MACH_PORT_BASE", "collide on the port", "This note does not change the score"):
            self.assertIn(words, note)
        self.assertNotIn("—", note)
        self.assertNotIn("cell", note.replace("MACH_CELL_INDEX", ""))

    def test_the_audit_report_carries_the_note_and_the_score_is_unchanged(self):
        project = self.project({"package.json": json.dumps({"scripts": {"test": "node --test"}}), "README.md": "# x\n"})
        args = types.SimpleNamespace(fix=False, json=True, no_run=True, strict=False, build_cmd=None, test_cmd=None, lint_cmd=None)
        with mock.patch("sys.stdout"):
            audit.cmd_run(project, args)
        before = json.loads((project / audit.REPORT).read_text())
        self.assertNotIn("fixed_ports", before)
        (project / "playwright.config.js").write_text("module.exports = { webServer: { port: 3000 } };\n")
        with mock.patch("sys.stdout"):
            audit.cmd_run(project, args)
        after = json.loads((project / audit.REPORT).read_text())
        self.assertEqual(after["fixed_ports"], [{"file": "playwright.config.js", "where": "line 1", "port": 3000}])
        self.assertTrue(any("names a fixed port" in note for note in after["notes"]))
        self.assertEqual(after["readiness_score"], before["readiness_score"])


if __name__ == "__main__":
    unittest.main()
