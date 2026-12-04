"""The Factory's unattended runs and MACH's native program: a person's stored consent is never widened without them.

- policy.default_tools(<project>) adds one narrow rule per station the native program runs there now,
  `Bash(<project>/.factory/bin/mach <station> *)`, and none for the program as a whole; without a project, or where no station
  runs natively (another platform, no program, mach.off, mach.<station>.off), it is the list as before. What a person enables is
  stored with the rules that hold at that moment, and enabling again works them out afresh.
- An execution whose stored list lacks a native station's rule runs that station in Python: the executor names it in the spec
  (`station_python`) and the wrapper sets MACH_STATION_PYTHON for the run, so the builder is handed the Python command.
- /mach doctor (`native.factory`) and factory status (`native_in_python`) say so, with what changes it, and change nothing.

The native program is the stand-in tests/test_native_station.py builds (skipped where no C compiler is at hand). No Claude Code,
supervisor or real native program is started; the wrapper runs a small Python stand-in in place of `claude -p`.
"""

import json
import os
import shlex
import signal
import sys
import tempfile
import unittest
from pathlib import Path
from types import SimpleNamespace
from unittest import mock

ROOT = Path(__file__).resolve().parent.parent
for folder in (ROOT / "skills" / "run" / "scripts", ROOT / "skills" / "intent" / "scripts", ROOT / "tests"):
    sys.path.insert(0, str(folder))
import native_station  # noqa: E402  (first, so policy, executor, doctor and run share this copy)
import activation  # noqa: E402
import doctor  # noqa: E402
import executor  # noqa: E402
import policy  # noqa: E402
from test_native_station import answers, install_fake  # noqa: E402

BUILD_PY = ROOT / "skills" / "build" / "scripts" / "build.py"


class NativeBase(unittest.TestCase):
    folder_name = "proj"

    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name).resolve() / self.folder_name
        (self.root / ".factory" / "local").mkdir(parents=True)
        self.program = install_fake(self.root)
        self.bin = self.program.parent
        darwin = mock.patch.object(sys, "platform", "darwin")
        darwin.start()
        self.addCleanup(darwin.stop)
        clean = mock.patch.dict(os.environ, {})
        clean.start()
        self.addCleanup(clean.stop)
        os.environ.pop(native_station.PYTHON_ENV, None)

    def rule(self, station: str = "build") -> str:
        return f"Bash({shlex.quote(str(self.program))} {station} *)"

    def enable(self, **request) -> dict:
        pol = policy.build(self.root, {"autonomy": "supervised", **request}, "a person", "claude", "main")
        policy.save(self.root, pol)
        return policy.read(self.root)


class DefaultToolsTest(NativeBase):
    def test_one_narrow_rule_per_native_station(self):
        base = policy.default_tools()
        self.assertEqual(policy.default_tools(self.root), [*base, self.rule("build")])
        if " " not in str(self.root):
            self.assertEqual(self.rule("build"), f"Bash({self.program} build *)")
        answers(self.root, stations=["build", "verify"])
        (self.root / ".factory" / "local" / "native-stations.json").unlink()
        self.assertEqual(policy.default_tools(self.root), [*base, self.rule("build"), self.rule("verify")])
        self.assertFalse([tool for tool in policy.default_tools(self.root) if tool.strip() in (f"Bash({self.program} *)", f"Bash({self.program})")],
                         "never a rule for the program as a whole")

    def test_no_rule_where_no_station_runs_natively(self):
        base = policy.default_tools()
        (self.bin / "mach.build.off").write_text("")
        self.assertEqual(policy.default_tools(self.root), base, "switched off for the station")
        (self.bin / "mach.build.off").unlink()
        (self.bin / "mach.off").write_text("")
        self.assertEqual(policy.default_tools(self.root), base, "switched off as a whole")
        (self.bin / "mach.off").unlink()
        with mock.patch.object(sys, "platform", "linux"):
            self.assertEqual(policy.default_tools(self.root), base, "not macOS")
        self.program.unlink()
        self.assertEqual(policy.default_tools(self.root), base, "no program")

    def test_the_environment_does_not_change_what_is_stored(self):
        with mock.patch.dict(os.environ, {native_station.PYTHON_ENV: "*"}):
            self.assertIn(self.rule(), policy.default_tools(self.root))

    def test_enabling_stores_the_rules_that_hold_then_and_they_are_valid(self):
        pol = self.enable()
        self.assertEqual(pol["source"], "local-file", pol.get("problems"))
        self.assertEqual(pol["allowed_tools"], policy.default_tools(self.root))
        self.assertIn(self.rule(), pol["allowed_tools"])
        self.assertEqual(policy.execution_risk(pol["allowed_tools"])["unrestricted_tools"], policy.execution_risk(policy.default_tools())["unrestricted_tools"])

    def test_enabling_again_works_the_native_rules_out_afresh(self):
        stale = f"Bash({shlex.quote(str(self.program))} verify *)"
        self.assertTrue(policy.is_native_tool(self.root, stale))
        self.assertTrue(policy.is_native_tool(self.root, self.rule()))
        self.assertFalse(policy.is_native_tool(self.root, f"Bash({self.program} *)"))
        self.assertFalse(policy.is_native_tool(self.root, "Bash(git push *)"))
        self.assertFalse(policy.is_native_tool(self.root, "Bash(/elsewhere/.factory/bin/mach build *)"))


class SpacedFolderTest(DefaultToolsTest):
    folder_name = "my project"

    def test_the_rule_is_the_command_as_a_shell_is_given_it(self):
        command = native_station.shell_command(self.root, "build", BUILD_PY)
        rule = native_station.allow_rule(self.root, "build")
        self.assertEqual(rule, f"Bash({command} *)")
        self.assertTrue(native_station.rule_allows(rule, f"{command} next T"))
        self.assertFalse(native_station.not_allowed(self.root, policy.default_tools(self.root)))


class ExecutionTest(NativeBase):
    def spec(self, tools) -> dict:
        argv = [sys.executable, "-c", "pass", "--allowedTools", *tools]
        home = executor.prepare(self.root, "x0123456789ab", argv, 5)
        return json.loads((home / "spec.json").read_text())

    def test_a_list_with_the_rule_keeps_nothing_in_python(self):
        self.assertEqual(self.spec(policy.default_tools(self.root))["station_python"], [])

    def test_a_list_without_the_rule_keeps_the_station_in_python(self):
        self.assertEqual(self.spec(policy.default_tools())["station_python"], ["build"])
        self.assertEqual(executor.station_python(self.root, [*policy.default_tools(), f"Bash({self.program} verify *)"]), ["build"])
        self.assertEqual(executor.station_python(self.root, [*policy.default_tools(), f"Bash({self.program} build *)"]), [])

    def test_nothing_native_keeps_nothing_in_python(self):
        (self.bin / "mach.off").write_text("")
        self.assertEqual(self.spec(policy.default_tools())["station_python"], [])

    def run_wrapper(self, tools, older_spec=False):
        """The wrapper, with a stand-in for `claude -p` that writes the environment it was given and the build station's command
        as run.py's native_station hands it to a builder there."""
        seen = self.root / "seen.json"
        code = ("import json, os, sys; sys.path.insert(0, %r); import native_station; "
                "json.dump({'env': os.environ.get('MACH_STATION_PYTHON'), 'command': native_station.shell_command(%r, 'build', %r)}, open(%r, 'w'))"
                % (str(ROOT / "skills" / "intent" / "scripts"), str(self.root), str(BUILD_PY), str(seen)))
        argv = [sys.executable, "-c", code, "--allowedTools", *tools]
        execution = "x" + ("%012x" % (abs(hash(tuple(tools))) % (16 ** 12)))
        executor.prepare(self.root, execution, argv, 5)
        if older_spec:  # written before station_python was: the wrapper works it out from the command
            spec_path = executor.folder(self.root, execution) / "spec.json"
            spec = json.loads(spec_path.read_text())
            del spec["station_python"]
            spec_path.write_text(json.dumps(spec))
        handlers = {number: signal.getsignal(number) for number in (signal.SIGTERM, signal.SIGINT)}
        try:
            with mock.patch.dict(os.environ, {native_station.PYTHON_ENV: "*", "HOME": os.environ.get("HOME", "/tmp"), "PATH": os.environ.get("PATH", "")}):
                self.assertEqual(executor.wrapper(self.root, execution), 0)
        finally:
            for number, handler in handlers.items():
                signal.signal(number, handler)
        return json.loads(seen.read_text())

    def test_the_run_is_given_the_python_command_when_its_list_lacks_the_rule(self):
        seen = self.run_wrapper(policy.default_tools())
        self.assertEqual(seen["env"], "build")
        self.assertTrue(seen["command"].startswith("python3 "), seen)

    def test_the_run_is_given_the_native_command_when_its_list_has_the_rule(self):
        if sys.platform != "darwin":  # the stand-in run is a child process: the platform cannot be faked there
            self.skipTest("the native program runs only on macOS")
        seen = self.run_wrapper(policy.default_tools(self.root))
        self.assertIsNone(seen["env"], "the supervisor's own environment never reaches the run")
        self.assertEqual(shlex.split(seen["command"]), [str(self.program), "build"])

    def test_a_spec_from_before_is_worked_out_from_its_command(self):
        seen = self.run_wrapper(policy.default_tools(), older_spec=True)
        self.assertEqual(seen["env"], "build")


class SayItTest(NativeBase):
    def status(self) -> dict:
        lease = SimpleNamespace(read=lambda: None, live=lambda found: False)
        ctx = activation.Context(self.root, {}, None, SimpleNamespace(lease=lease), None, None, ROOT / "skills" / "run" / "scripts" / "run.py", True, None)
        return activation.status(ctx)

    def test_enabled_with_the_rule_says_nothing(self):
        self.enable()
        self.assertIsNone(policy.native_in_python(self.root, policy.read(self.root)))
        self.assertEqual(doctor.check_native_factory(self.root), [])
        self.assertIsNone(self.status()["native_in_python"])

    def test_not_enabled_says_nothing(self):
        self.assertEqual(doctor.check_native_factory(self.root), [])
        self.assertIsNone(self.status()["native_in_python"])

    def test_enabled_before_the_station_was_native_is_said_with_what_changes_it(self):
        (self.bin / "mach.build.off").write_text("")
        pol = self.enable()
        self.assertNotIn(self.rule(), pol["allowed_tools"])
        (self.bin / "mach.build.off").unlink()
        before = (self.root / ".factory" / "local" / "runner.json").read_bytes()
        said = policy.native_in_python(self.root, policy.read(self.root))
        self.assertEqual(said["stations"], ["build"])
        words = said["in_words"]
        self.assertIn("The Factory's background runs use Python for the build station", words)
        self.assertIn("/mach factory start", words)
        for banned in ("—", "engine", "light path", "kind", "cell", "ask "):
            self.assertNotIn(banned, words)
        rows = doctor.check_native_factory(self.root)
        self.assertEqual([(row["id"], row["status"], row["detail"]) for row in rows], [("native.factory", "warn", words)])
        self.assertIn("/mach factory start", rows[0]["fix"])
        status = self.status()
        self.assertEqual(status["native_in_python"], said)
        self.assertEqual((self.root / ".factory" / "local" / "runner.json").read_bytes(), before, "nothing is changed for the person")
        self.assertNotIn(self.rule(), policy.read(self.root)["allowed_tools"])
        self.assertEqual(executor.station_python(self.root, policy.read(self.root)["allowed_tools"]), ["build"])

    def test_the_doctor_row_sits_beside_the_native_row(self):
        names = [line.split('"')[1] for line in Path(doctor.__file__).read_text().splitlines() if "checks += guarded(\"native" in line]
        self.assertEqual(names, ["native", "native.factory"])


if __name__ == "__main__":
    unittest.main()
