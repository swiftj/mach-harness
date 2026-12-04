"""/mach doctor and mach-build, the build station as a native program (doctor.check_native_build).

Only on macOS on Apple silicon, and only when .factory/bin/mach-build exists: the program must answer `--version` with
`mach-build <the installed MACH version>`. A problem is a warning; with --fix it writes .factory/bin/mach-build.off (one
plain sentence: what was found and when), so the build station runs in Python. A program that answers correctly again
is switched back on with --fix. Nothing is said anywhere else. The platform is faked; the programs are small scripts."""
import contextlib
import io
import json
import os
import sys
import tempfile
import unittest
from pathlib import Path
from unittest import mock

ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT / "skills" / "run" / "scripts"))
import doctor  # noqa: E402

RELEASE = "0.39.0"
INSTALLED_RELEASE = doctor.installed_release  # the real one, before the tests replace it


class NativeDoctorTest(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.project = Path(tmp.name).resolve() / "project"
        (self.project / ".factory" / "bin").mkdir(parents=True)
        self.program = self.project / doctor.NATIVE_DEST
        self.off = self.project / doctor.NATIVE_OFF
        for name, value in (("system", "Darwin"), ("machine", "arm64")):
            patcher = mock.patch.object(doctor.platform, name, lambda value=value: value)
            patcher.start()
            self.addCleanup(patcher.stop)
        patcher = mock.patch.object(doctor, "installed_release", lambda project: RELEASE)
        patcher.start()
        self.addCleanup(patcher.stop)

    def answers(self, body):
        self.program.write_text("#!/bin/sh\n" + body + "\n")
        self.program.chmod(0o755)

    def row(self, fix=False):
        rows = doctor.check_native_build(self.project, fix)
        self.assertLessEqual(len(rows), 1)
        return rows[0] if rows else None

    def test_a_program_that_answers_as_the_installed_release_is_in_use(self):
        self.answers(f'echo "mach-build {RELEASE}"')
        row = self.row()
        self.assertEqual(row["status"], "ok")
        self.assertEqual(row["detail"], f"The build station runs natively here (.factory/bin/mach-build, MACH {RELEASE}).")
        self.assertFalse(self.off.exists())

    def test_nothing_is_said_on_other_machines_or_without_the_program(self):
        self.assertIsNone(self.row())  # not installed
        self.answers("exit 3")
        for system, machine in (("Linux", "x86_64"), ("Linux", "aarch64"), ("Darwin", "x86_64")):
            with mock.patch.object(doctor.platform, "system", lambda: system), mock.patch.object(doctor.platform, "machine", lambda: machine):
                self.assertIsNone(self.row(fix=True), (system, machine))
        self.assertFalse(self.off.exists())

    def problems(self):
        return (("exit 3", "exited with status 3 when asked for its version"),
                ('echo "mach-build 0.38.1"', f"is the program for MACH 0.38.1, not for MACH {RELEASE}"),
                ('echo "hello"', f"did not answer as mach-build {RELEASE} when asked for its version"),
                ("kill -9 $$", "was stopped by the system (SIGKILL) when asked for its version"))

    def test_each_problem_is_a_warning_with_the_fix_offered(self):
        for body, said in self.problems():
            self.answers(body)
            row = self.row()
            self.assertEqual(row["status"], "warn", body)
            self.assertEqual(row["detail"], f".factory/bin/mach-build {said}, so the build station may fail here.")
            self.assertTrue(row["fix"].startswith("Run this check again with --fix to switch it off, so the build station runs in Python here."))
            self.assertFalse(self.off.exists(), "nothing is written without --fix")

    def test_a_program_that_cannot_run_or_does_not_answer(self):
        self.program.write_bytes(b"\xcf\xfa\xed\xfe not a program")
        self.program.chmod(0o755)
        self.assertIn("could not be run", self.row()["detail"])
        self.answers("sleep 5")
        with mock.patch.object(doctor, "NATIVE_TIMEOUT", 0.5):
            self.assertIn("did not answer within 0.5 seconds", self.row()["detail"])

    def test_fix_switches_a_problem_off_with_one_plain_sentence(self):
        self.answers('echo "mach-build 0.38.1"')
        row = self.row(fix=True)
        self.assertEqual(row["status"], "warn")
        self.assertIn("It is switched off now (.factory/bin/mach-build.off), so the build station runs in Python here.", row["detail"])
        self.assertIn("then run this check again with --fix to switch it back on", row["fix"])
        text = self.off.read_text()
        self.assertRegex(text, r"^On \d{4}-\d\d-\d\d at \d\d:\d\d UTC, /mach doctor found that \.factory/bin/mach-build is the program for "
                               r"MACH 0\.38\.1, not for MACH 0\.39\.0, so it switched the native program off\.\n$")
        self.assertEqual(len(text.strip().splitlines()), 1)

    def test_switched_off_says_why_and_how_to_switch_it_back_on(self):
        self.answers('echo "mach-build 0.38.1"')
        self.row(fix=True)
        row = self.row()
        self.assertEqual(row["status"], "warn")
        self.assertTrue(row["detail"].startswith("The build station runs in Python here because the native program is switched off. "
                                                 "On "), row["detail"])
        self.assertIn("found that .factory/bin/mach-build is the program for MACH 0.38.1", row["detail"])
        self.assertIn("still is the program for MACH 0.38.1", row["detail"])
        self.assertIn("--fix to switch it back on", row["fix"])
        self.assertTrue(self.off.exists())
        self.row(fix=True)  # still wrong: stays off
        self.assertTrue(self.off.exists())

    def test_a_program_that_answers_again_is_offered_and_with_fix_switched_back_on(self):
        self.off.write_text("")
        self.answers(f'echo "mach-build {RELEASE}"')
        row = self.row()
        self.assertEqual(row["status"], "warn")
        self.assertIn(".factory/bin/mach-build.off gives no reason.", row["detail"])
        self.assertIn(f"now answers as MACH {RELEASE}", row["detail"])
        self.assertEqual(row["fix"], "Run this check again with --fix to switch the native program back on.")
        self.assertTrue(self.off.exists())
        row = self.row(fix=True)
        self.assertEqual(row["status"], "ok")
        self.assertIn("switched back on (.factory/bin/mach-build.off was removed) and the build station runs natively here", row["detail"])
        self.assertFalse(self.off.exists())

    def test_a_build_from_a_mach_checkout_answers_dev(self):
        self.answers('echo "mach-build dev"')
        self.assertEqual(self.row()["status"], "warn", "a dev build the record does not account for is a problem")
        (self.project / doctor.MANIFEST).write_text(json.dumps(
            {"version": RELEASE, "programs": {doctor.NATIVE_DEST: {"version": RELEASE, "source": doctor.NATIVE_LOCAL}}}))
        self.assertEqual(self.row()["status"], "ok")

    def test_an_unknown_release_is_not_checked(self):
        self.answers(f'echo "mach-build {RELEASE}"')
        with mock.patch.object(doctor, "installed_release", lambda project: None):
            row = self.row(fix=True)
        self.assertEqual(row["status"], "not_checked")
        self.assertFalse(self.off.exists())

    def test_installed_release_reads_the_plugin_or_the_record(self):
        here = json.loads((ROOT / ".claude-plugin" / "plugin.json").read_text())["version"]
        self.assertEqual(INSTALLED_RELEASE(self.project), here)  # in this checkout, as app.installed_version reads it
        import app
        self.assertEqual(INSTALLED_RELEASE(self.project), app.installed_version(app.mach_root(), self.project))

    def test_the_doctor_shows_the_row_and_fix_writes_the_file(self):
        self.answers("exit 1")
        out = io.StringIO()
        with contextlib.redirect_stdout(out), mock.patch.dict(os.environ, {"MACH_MODEL_CHECK": "skip"}):
            doctor.main(["--json", "--no-models", "--fix"], project=self.project)
        rows = {c["id"]: c for c in json.loads(out.getvalue())["checks"]}
        self.assertEqual(rows["native_build"]["status"], "warn")
        self.assertTrue(self.off.exists())

    def test_the_installer_and_the_doctor_name_the_same_files(self):
        import ast
        tree = ast.parse((ROOT / "bin" / "mach").read_text(encoding="utf-8"))
        values = {t.id: node.value for node in tree.body if isinstance(node, ast.Assign) for t in node.targets if hasattr(t, "id")}
        self.assertEqual(ast.literal_eval(values["BUILD_DEST"]), doctor.NATIVE_DEST)
        self.assertTrue(doctor.NATIVE_DEST.startswith(doctor.OWN_PREFIXES))


if __name__ == "__main__":
    unittest.main()
