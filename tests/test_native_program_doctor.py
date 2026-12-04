"""/mach doctor and MACH's native program, `mach` (doctor.check_native).

Only on macOS on Apple silicon, and only when .factory/bin/mach exists. The program must answer `--version` with
`mach <the installed MACH version>` and `stations` with a JSON list of station names. A problem with the program as a
whole is a warning; with --fix it writes .factory/bin/mach.off (one plain sentence: what was found and when), so every
station runs in Python. A station switched off on its own (mach.<station>.off) is reported with its reason. A program that
answers correctly again is switched back on with --fix (mach.off and every mach.<station>.off removed). A station MACH
expects natively that the program does not list is said plainly. The installer from before 0.50.0, left at that path, is
never run. Nothing is said anywhere else. The platform is faked; the program's stand-ins are small shell scripts, which
the doctor is told to run (doctor.is_script is replaced) except where the old installer is the point."""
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

RELEASE = "0.50.0"
INSTALLED_RELEASE = doctor.installed_release  # the real ones, before the tests replace them
IS_SCRIPT = doctor.is_script


class NativeDoctorTest(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.project = Path(tmp.name).resolve() / "project"
        (self.project / ".factory" / "bin").mkdir(parents=True)
        self.program = self.project / doctor.NATIVE_DEST
        self.off = self.project / doctor.NATIVE_OFF
        self.build_off = self.project / ".factory/bin/mach.build.off"
        for target, name, value in ((doctor.platform, "system", lambda: "Darwin"), (doctor.platform, "machine", lambda: "arm64"),
                                    (doctor, "installed_release", lambda project: RELEASE), (doctor, "is_script", lambda path: False)):
            patcher = mock.patch.object(target, name, value)
            patcher.start()
            self.addCleanup(patcher.stop)

    def answers(self, version=f'echo "mach {RELEASE}"', stations="echo '[\"build\"]'"):
        self.program.write_text(f'#!/bin/sh\nif [ "$1" = --version ]; then\n{version}\nelif [ "$1" = stations ]; then\n{stations}\nfi\n')
        self.program.chmod(0o755)

    def rows(self, fix=False):
        return {row["id"]: row for row in doctor.check_native(self.project, fix)}

    def row(self, fix=False):
        rows = self.rows(fix)
        return rows.get("native")

    def test_a_program_that_answers_as_the_installed_release_is_in_use(self):
        self.answers()
        rows = self.rows()
        self.assertEqual(list(rows), ["native"])
        self.assertEqual(rows["native"]["status"], "ok")
        self.assertEqual(rows["native"]["detail"], f"The native program is in use here (.factory/bin/mach, MACH {RELEASE}): it runs the build "
                                                   "station; every other station runs in Python.")
        self.assertFalse(self.off.exists())

    def test_nothing_is_said_on_other_machines_or_without_the_program(self):
        self.assertEqual(self.rows(), {})  # not installed
        self.answers(version="exit 3")
        for system, machine in (("Linux", "x86_64"), ("Linux", "aarch64"), ("Darwin", "x86_64")):
            with mock.patch.object(doctor.platform, "system", lambda: system), mock.patch.object(doctor.platform, "machine", lambda: machine):
                self.assertEqual(self.rows(fix=True), {}, (system, machine))
        self.assertFalse(self.off.exists())

    def test_the_old_installer_at_that_path_is_never_run(self):
        doctor.is_script = IS_SCRIPT  # the real one (setUp's patch is undone at cleanup)
        marker = self.project / "ran"
        self.program.write_text(f'#!/usr/bin/env python3\nopen("{marker}", "w").write("ran")\n')
        self.program.chmod(0o755)
        row = self.row(fix=True)
        self.assertFalse(marker.exists())
        self.assertEqual(row["status"], "warn")
        self.assertEqual(row["detail"], ".factory/bin/mach is MACH's installer from before 0.50.0, not the native program, so every station runs in Python here.")
        self.assertIn("it is now .factory/bin/mach-installer", row["fix"])
        self.assertFalse(self.off.exists(), "nothing to switch off")

    def problems(self):
        return ((dict(version="exit 3"), "exited with status 3 when asked `--version`"),
                (dict(version='echo "mach 0.38.1"'), f"is the program for MACH 0.38.1, not for MACH {RELEASE}"),
                (dict(version='echo "hello"'), f"did not answer as mach {RELEASE} when asked `--version`"),
                (dict(version="kill -9 $$"), "was stopped by the system (SIGKILL) when asked `--version`"),
                (dict(stations="exit 2"), "exited with status 2 when asked `stations`"),
                (dict(stations="echo build"), "did not answer `stations` with a list of station names"),
                (dict(stations="echo '[1]'"), "did not answer `stations` with a list of station names"))

    def test_each_problem_is_a_warning_with_the_fix_offered(self):
        for how, said in self.problems():
            self.answers(**how)
            row = self.row()
            self.assertEqual(row["status"], "warn", how)
            self.assertEqual(row["detail"], f".factory/bin/mach {said}, so the stations it runs may fail here.")
            self.assertTrue(row["fix"].startswith("Run this check again with --fix to switch it off, so every station runs in Python here."))
            self.assertFalse(self.off.exists(), "nothing is written without --fix")

    def test_a_program_that_cannot_run_or_does_not_answer(self):
        self.program.write_bytes(b"\xcf\xfa\xed\xfe not a program")
        self.program.chmod(0o755)
        self.assertIn("could not be run", self.row()["detail"])
        self.answers(version="sleep 5")
        with mock.patch.object(doctor, "NATIVE_TIMEOUT", 0.5):
            self.assertIn("did not answer within 0.5 seconds when asked `--version`", self.row()["detail"])

    def test_fix_switches_a_problem_off_with_one_plain_sentence(self):
        self.answers(version='echo "mach 0.38.1"')
        row = self.row(fix=True)
        self.assertEqual(row["status"], "warn")
        self.assertIn("It is switched off now (.factory/bin/mach.off), so every station runs in Python here.", row["detail"])
        self.assertIn("then run this check again with --fix to switch it back on", row["fix"])
        text = self.off.read_text()
        self.assertRegex(text, r"^On \d{4}-\d\d-\d\d at \d\d:\d\d UTC, /mach doctor found that \.factory/bin/mach is the program for "
                               r"MACH 0\.38\.1, not for MACH 0\.50\.0, so it switched the native program off\.\n$")
        self.assertEqual(len(text.strip().splitlines()), 1)
        self.assertFalse(self.build_off.exists())

    def test_switched_off_says_why_and_how_to_switch_it_back_on(self):
        self.answers(version='echo "mach 0.38.1"')
        self.row(fix=True)
        row = self.row()
        self.assertEqual(row["status"], "warn")
        self.assertTrue(row["detail"].startswith("Every station runs in Python here because the native program is switched off. On "), row["detail"])
        self.assertIn("found that .factory/bin/mach is the program for MACH 0.38.1", row["detail"])
        self.assertIn("still is the program for MACH 0.38.1", row["detail"])
        self.assertIn("--fix to switch it back on", row["fix"])
        self.row(fix=True)  # still wrong: stays off
        self.assertTrue(self.off.exists())

    def test_a_program_that_answers_again_is_offered_and_with_fix_switched_back_on(self):
        self.off.write_text("")
        self.build_off.write_text("On 2026-12-01, /mach doctor switched the build station off.")
        self.answers()
        row = self.row()
        self.assertEqual(row["status"], "warn")
        self.assertIn(".factory/bin/mach.off gives no reason.", row["detail"])
        self.assertIn(f"now answers as MACH {RELEASE}", row["detail"])
        self.assertEqual(row["fix"], "Run this check again with --fix to switch the native program back on.")
        rows = self.rows(fix=True)
        self.assertEqual(rows["native"]["status"], "ok")
        self.assertTrue(rows["native"]["detail"].startswith(f".factory/bin/mach answers as MACH {RELEASE} again, so it is switched back on: "
                                                             "mach.off, mach.build.off were removed. The native program is in use here"), rows["native"]["detail"])
        self.assertEqual(list(rows), ["native"])
        self.assertFalse(self.off.exists() or self.build_off.exists())

    def test_a_station_switched_off_on_its_own_is_reported_with_its_reason(self):
        self.answers()
        self.build_off.write_text("On 2026-12-01, /mach doctor found that the build station failed here.\n")
        rows = self.rows()
        self.assertEqual(rows["native"]["status"], "ok")
        self.assertIn("it runs no station here; every station runs in Python", rows["native"]["detail"])
        self.assertEqual(rows["native.build"]["status"], "warn")
        self.assertEqual(rows["native.build"]["detail"], "The build station runs in Python here because it is switched off for the native program. "
                                                         "On 2026-12-01, /mach doctor found that the build station failed here.")
        self.assertIn("--fix to switch the build station back on", rows["native.build"]["fix"])
        rows = self.rows(fix=True)
        self.assertFalse(self.build_off.exists())
        self.assertIn("mach.build.off was removed", rows["native"]["detail"])
        self.assertEqual(list(rows), ["native"])

    def test_a_program_that_does_not_list_the_build_station_is_said_plainly(self):
        self.answers(stations="echo '[]'")
        rows = self.rows(fix=True)
        self.assertEqual(rows["native"]["status"], "ok")
        self.assertEqual(rows["native.build"]["status"], "warn")
        self.assertEqual(rows["native.build"]["detail"], ".factory/bin/mach does not list the build station, so the build station runs in "
                                                         "Python here; there is nothing to switch off.")
        self.assertFalse(self.off.exists() or self.build_off.exists())

    def test_a_build_from_a_mach_checkout_answers_dev(self):
        self.answers(version='echo "mach dev"')
        self.assertEqual(self.row()["status"], "warn", "a dev build the record does not account for is a problem")
        (self.project / doctor.MANIFEST).write_text(json.dumps(
            {"version": RELEASE, "programs": {doctor.NATIVE_DEST: {"version": RELEASE, "source": doctor.NATIVE_LOCAL}}}))
        self.assertEqual(self.row()["status"], "ok")

    def test_an_unknown_release_is_not_checked(self):
        self.answers()
        with mock.patch.object(doctor, "installed_release", lambda project: None):
            row = self.row(fix=True)
        self.assertEqual(row["status"], "not_checked")
        self.assertFalse(self.off.exists())

    def test_installed_release_reads_the_plugin_or_the_record(self):
        here = json.loads((ROOT / ".claude-plugin" / "plugin.json").read_text())["version"]
        self.assertEqual(INSTALLED_RELEASE(self.project), here)  # in this checkout, as app.installed_version reads it
        import app
        self.assertEqual(INSTALLED_RELEASE(self.project), app.installed_version(app.mach_root(), self.project))

    def test_is_script(self):
        self.program.write_text("#!/bin/sh\n")
        self.assertTrue(IS_SCRIPT(self.program))
        self.program.write_bytes(b"\xcf\xfa\xed\xfe")
        self.assertFalse(IS_SCRIPT(self.program))
        self.assertFalse(IS_SCRIPT(self.project / "absent"))

    def test_the_doctor_shows_the_row_and_fix_writes_the_file(self):
        self.answers(version="exit 1")
        out = io.StringIO()
        with contextlib.redirect_stdout(out), mock.patch.dict(os.environ, {"MACH_MODEL_CHECK": "skip"}):
            doctor.main(["--json", "--no-models", "--fix"], project=self.project)
        rows = {c["id"]: c for c in json.loads(out.getvalue())["checks"]}
        self.assertEqual(rows["native"]["status"], "warn")
        self.assertTrue(self.off.exists())

    def test_the_installer_and_the_doctor_name_the_same_files(self):
        import ast
        tree = ast.parse((ROOT / "bin" / "mach-installer").read_text(encoding="utf-8"))
        values = {t.id: node.value for node in tree.body if isinstance(node, ast.Assign) for t in node.targets if hasattr(t, "id")}
        self.assertEqual(ast.literal_eval(values["NATIVE_DEST"]), doctor.NATIVE_DEST)
        self.assertTrue(doctor.NATIVE_DEST.startswith(doctor.OWN_PREFIXES))


if __name__ == "__main__":
    unittest.main()
