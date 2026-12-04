"""The one rule for which stations run as the native program (skills/intent/scripts/native_station.py), and every caller of
the build station.

A station runs natively when the machine is macOS, <project>/.factory/bin/mach is a file that can be run, is the native program
(no "#!" at its start, `--version` answers `mach <version>`), `mach stations` lists the station, and neither mach.off nor
mach.<station>.off is beside it. Then its Python script is never run and never imported by the caller; otherwise everything is
Python as before. Each condition is checked here on a faked platform.

The native program is a stand-in: a small compiled program (so it does not start with "#!") that hands its arguments to a Python
script beside it, which answers `--version`, `stations` and `build --project <root> ...` (the `lib` contract and the station's
commands) by calling the real build.py in its own process, and records each call. Each caller is shown to give the same answers
both ways while its own process never touches build.py.
"""

import importlib.util
import io
import json
import os
import shlex
import shutil
import stat
import subprocess
import sys
import tempfile
import unittest
from contextlib import contextmanager, redirect_stderr, redirect_stdout
from pathlib import Path
from unittest import mock

ROOT = Path(__file__).resolve().parent.parent
BUILD_PY = ROOT / "skills" / "build" / "scripts" / "build.py"
INTENT = ROOT / "skills" / "intent" / "scripts"
for folder in (ROOT / "skills" / "run" / "scripts", INTENT, ROOT / "skills" / "build" / "scripts", ROOT / "tests"):
    sys.path.insert(0, str(folder))
import native_station  # noqa: E402  (first, so every caller shares this copy)
import act  # noqa: E402
import cell  # noqa: E402
import lanes  # noqa: E402
import run  # noqa: E402
import schedule  # noqa: E402
import test_build_lanes as lanes_fixture  # noqa: E402
from test_build_lanes import HOLDER, LANE_PLAN, TICKET  # noqa: E402

_spec = importlib.util.spec_from_file_location("merge_for_native_station_tests", ROOT / "skills" / "merge" / "scripts" / "merge.py")
merge = importlib.util.module_from_spec(_spec)
_spec.loader.exec_module(merge)

LAUNCHER = r"""
#include <stdio.h>
#include <stdlib.h>
#include <unistd.h>
int main(int argc, char **argv) {
    char script[4096];
    char **args = calloc((size_t)argc + 2, sizeof(char *));
    snprintf(script, sizeof script, "%s.py", argv[0]);
    args[0] = PYTHON;
    args[1] = script;
    for (int i = 1; i < argc; i++) args[i + 1] = argv[i];
    execv(PYTHON, args);
    return 127;
}
"""

FAKE = """
import json
import sys
sys.dont_write_bytecode = True
sys.path.insert(0, {intent!r})
import native_station
from pathlib import Path

here = Path(__file__).resolve().parent
said = json.loads((here / "mach.json").read_text())


def log(name):
    with open(here / "calls.jsonl", "a", encoding="utf-8") as handle:
        handle.write(json.dumps(name) + "\\n")


args = sys.argv[1:]
if args == ["--version"]:
    log("version")
    print(said["version"])
    sys.exit(0)
if args == ["stations"]:
    log("stations")
    print(json.dumps(said["stations"]))
    sys.exit(0)
if len(args) < 4 or args[0] != "build" or args[1] != "--project":
    print("usage: mach <station> --project <root> ...", file=sys.stderr)
    sys.exit(2)
root = args[2]
S = native_station.PythonStation(root, {script!r})
if args[3] != "lib":  # a station command, as from the command line
    log("command")
    done = S.run(args[3:])
    sys.stdout.write(done["stdout"])
    sys.stderr.write(done["stderr"])
    sys.exit(done["code"])
name = args[4]
log(name)
given = json.loads(sys.stdin.read())
try:
    if name == "parse-plan":
        out = list(S.parse_plan(given["text"]))
    elif name == "lanes-at-work":
        out = S.lanes_at_work(Path(given["cellroot"]), given["limit"])
    elif name == "freshest-main":
        record = dict(given.get("main_fetch") or {{}})
        out = S.freshest_main(given["ticket"], given["when"], record)
        if record:
            out["main_fetch"] = record
    elif name == "room":
        out = S.room(given["ticket"])
    elif name == "run":
        out = S.run(given["argv"])
    else:
        print("unknown lib name: " + name, file=sys.stderr)
        sys.exit(2)
except S.BuildError as exc:
    print(json.dumps({{"refusal": {{"code": exc.code, "message": str(exc)}}}}))
    sys.exit(1)
print(json.dumps(out))
"""

_LAUNCHER = []


def launcher() -> Path:
    """The compiled stand-in, built once per run; the test is skipped where no C compiler is at hand."""
    if not _LAUNCHER:
        home = Path(tempfile.mkdtemp(prefix="mach-native-fake-"))
        source, out = home / "mach.c", home / "mach"
        source.write_text(LAUNCHER)
        cc = shutil.which("cc") or shutil.which("clang") or shutil.which("gcc")
        try:
            done = subprocess.run([cc, "-o", str(out), f'-DPYTHON="{sys.executable}"', str(source)], capture_output=True, text=True,
                                  stdin=subprocess.DEVNULL, timeout=120) if cc else None
        except (OSError, subprocess.SubprocessError):
            done = None
        _LAUNCHER.append(out if done is not None and done.returncode == 0 and out.is_file() else None)
    if _LAUNCHER[0] is None:
        raise unittest.SkipTest("no C compiler to build the stand-in native program")
    return _LAUNCHER[0]


def install_fake(project: Path, version: str = "mach 0.50.0", stations=("build",)) -> Path:
    """The stand-in program at <project>/.factory/bin/mach; its script, its answers and its call log beside it."""
    program = project / ".factory" / "bin" / "mach"
    program.parent.mkdir(parents=True, exist_ok=True)
    shutil.copy2(str(launcher()), str(program))
    program.chmod(0o755)
    (program.parent / "mach.py").write_text(FAKE.format(intent=str(INTENT), script=str(BUILD_PY)), encoding="utf-8")
    answers(project, version, stations)
    return program


def answers(project: Path, version: str = "mach 0.50.0", stations=("build",)) -> None:
    (project / ".factory" / "bin" / "mach.json").write_text(json.dumps({"version": version, "stations": list(stations)}))


def calls(project: Path, lib_only: bool = True):
    log = project / ".factory" / "bin" / "calls.jsonl"
    names = [json.loads(line) for line in log.read_text(encoding="utf-8").splitlines()] if log.is_file() else []
    return [name for name in names if name not in ("version", "stations")] if lib_only else names


@contextmanager
def build_py_untouched(test: unittest.TestCase):
    """Inside: this process neither loads build.py (by path or by import) nor runs it, and run.py never asks for its module."""
    before = {name for name, module in list(sys.modules.items()) if Path(str(getattr(module, "__file__", "") or "")).name == "build.py"}
    started = []
    real_spec, real_run, real_popen = importlib.util.spec_from_file_location, subprocess.run, subprocess.Popen

    def spec(name, location=None, *args, **kwargs):
        test.assertNotEqual(Path(str(location)).name, "build.py", f"build.py was loaded ({name})")
        return real_spec(name, location, *args, **kwargs)

    def watch(argv, *args, **kwargs):
        started.append([str(word) for word in (argv if isinstance(argv, (list, tuple)) else [argv])])
        return real_run(argv, *args, **kwargs)

    class Popen(real_popen):  # type: ignore[misc, valid-type]
        def __init__(self, argv, *args, **kwargs):
            started.append([str(word) for word in (argv if isinstance(argv, (list, tuple)) else [argv])])
            super().__init__(argv, *args, **kwargs)

    def refuse():
        raise AssertionError("run.py asked for build.py's module")

    with mock.patch.object(importlib.util, "spec_from_file_location", spec), mock.patch.object(subprocess, "run", watch), \
            mock.patch.object(subprocess, "Popen", Popen), mock.patch.object(run, "build_station", refuse), \
            mock.patch.dict(schedule._PARSERS, clear=True), mock.patch.object(cell, "_PARSE_PLAN", []):
        yield started
    after = {name for name, module in list(sys.modules.items()) if Path(str(getattr(module, "__file__", "") or "")).name == "build.py"}
    test.assertEqual(after, before, "build.py was imported")
    test.assertFalse([argv for argv in started if any(Path(word).name == "build.py" for word in argv)], "build.py was run")


class RuleTest(unittest.TestCase):
    """native(): each condition of the rule, on a faked platform."""

    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.project = Path(tmp.name).resolve()
        (self.project / ".factory" / "local").mkdir(parents=True)
        self.program = install_fake(self.project)
        self.bin = self.program.parent
        self.memory = self.project / ".factory" / "local" / "native-stations.json"

    def native(self, station="build", platform="darwin"):
        with mock.patch.object(sys, "platform", platform):
            return native_station.native(self.project, station)

    def test_in_use_on_a_mac_with_the_program_listing_the_station(self):
        self.assertEqual(self.native(), self.program)
        with mock.patch.object(sys, "platform", "darwin"):
            self.assertEqual(native_station.native(str(self.project), "build"), self.program, "a folder given as text")
        self.assertIsNone(self.native("verify"), "a station the program does not list")

    def test_not_in_use_off_macos(self):
        for platform in ("linux", "win32", "cygwin"):
            self.assertIsNone(self.native(platform=platform), platform)
        self.assertEqual(calls(self.project, lib_only=False), [], "the program is not even asked")

    def test_not_in_use_without_a_program_that_can_be_run(self):
        self.program.chmod(0o644)
        self.assertIsNone(self.native(), "a file that cannot be run")
        self.program.unlink()
        self.assertIsNone(self.native(), "no file")
        self.program.mkdir()
        self.assertIsNone(self.native(), "a folder of that name")
        self.assertIsNone(native_station.native(None, "build"))

    def test_the_older_python_installer_is_never_run(self):
        ran = self.project / "installer-ran"
        self.program.unlink()
        self.program.write_text(f"#!{sys.executable}\nopen({str(ran)!r}, 'w').write('ran')\nprint('mach 0.50.0')\n")
        self.program.chmod(0o755)
        self.assertIsNone(self.native())
        self.assertFalse(ran.exists(), "the script was run")
        self.assertFalse(self.memory.exists())
        with mock.patch.object(sys, "platform", "darwin"):
            self.assertEqual(native_station.command(self.project, "build", BUILD_PY), [sys.executable, "-B", str(BUILD_PY)])

    def test_a_program_that_is_not_the_native_one_or_does_not_list_the_station(self):
        answers(self.project, stations=[])
        self.assertIsNone(self.native())
        self.memory.unlink()
        answers(self.project, version="something else 1.0")
        self.assertIsNone(self.native())
        self.assertEqual(calls(self.project, lib_only=False), ["version", "stations", "version"], "stations is not asked of another program")

    def test_switched_off_for_every_station_or_for_one(self):
        answers(self.project, stations=["build", "verify"])
        (self.bin / "mach.off").write_text("")
        self.assertIsNone(self.native())
        self.assertIsNone(self.native("verify"))
        (self.bin / "mach.off").unlink()
        (self.bin / "mach.build.off").write_text("")
        self.assertIsNone(self.native())
        self.assertEqual(self.native("verify"), self.program, "only the build station is switched off")
        (self.bin / "mach.build.off").unlink()
        self.assertEqual(self.native(), self.program, "back on once the file is gone")

    def test_kept_in_python_by_the_environment_for_this_process_and_its_children(self):
        answers(self.project, stations=["build", "verify"])
        for said, build, verify in (("build", None, self.program), (" verify , build ", None, None), ("*", None, None),
                                    ("", self.program, self.program), (",", self.program, self.program), ("merge", self.program, self.program)):
            with self.subTest(said=said), mock.patch.dict(os.environ, {native_station.PYTHON_ENV: said}):
                self.assertEqual((self.native("build"), self.native("verify")), (build, verify))
        with mock.patch.dict(os.environ, {native_station.PYTHON_ENV: "build"}), mock.patch.object(sys, "platform", "darwin"):
            self.assertEqual(native_station.command(self.project, "build", BUILD_PY), [sys.executable, "-B", str(BUILD_PY)])
            self.assertEqual(native_station.installed(self.project, "build"), self.program, "the rule without the environment")
            self.assertEqual(native_station.native_stations(self.project), ["build", "verify"], "what is native here, the environment aside")
        with mock.patch.dict(os.environ, {}, clear=False):
            os.environ.pop(native_station.PYTHON_ENV, None)
            self.assertEqual(self.native(), self.program, "unset: no effect")

    def test_the_answers_are_remembered_until_the_file_changes(self):
        self.assertEqual(self.native(), self.program)
        self.assertEqual(self.native(), self.program)
        self.assertEqual(calls(self.project, lib_only=False), ["version", "stations"], "asked once")
        kept = json.loads(self.memory.read_text())[str(self.program)]
        facts = self.program.stat()
        self.assertEqual((kept["size"], kept["mtime_ns"], kept["version"], kept["stations"]), (facts.st_size, facts.st_mtime_ns, "mach 0.50.0", ["build"]))
        answers(self.project, stations=[])
        self.assertEqual(self.native(), self.program, "the remembered answer, while the file is the same")
        os.utime(str(self.program), ns=(facts.st_atime_ns, facts.st_mtime_ns + 1_000_000_000))
        self.assertIsNone(self.native(), "asked again once the file changed")
        self.assertEqual(calls(self.project, lib_only=False), ["version", "stations", "version", "stations"])
        (self.bin / "mach.build.off").write_text("")
        answers(self.project)
        self.assertIsNone(self.native(), "the .off files are checked every time")

    def test_nothing_is_remembered_where_the_local_folder_cannot_be_written(self):
        local = self.memory.parent
        local.chmod(0o500)
        self.addCleanup(lambda: local.chmod(0o700) if local.exists() else None)
        self.assertEqual(self.native(), self.program)
        self.assertEqual(self.native(), self.program)
        self.assertFalse(self.memory.exists())
        self.assertEqual(calls(self.project, lib_only=False), ["version", "stations", "version", "stations"], "just asked each time")
        local.chmod(0o700)
        shutil.rmtree(str(local))
        self.assertEqual(self.native(), self.program)
        self.assertFalse(local.exists(), "no folder is made for it")


class CommandTest(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.project = Path(tmp.name).resolve() / "my project"
        self.program = install_fake(self.project)

    def test_native(self):
        with mock.patch.object(sys, "platform", "darwin"):
            self.assertEqual(native_station.command(self.project, "build", BUILD_PY), [str(self.program), "build"])
            line = native_station.shell_command(self.project, "build", BUILD_PY)
        self.assertEqual(shlex.split(line), [str(self.program), "build"], "quoted for a shell: the folder has a space")

    def test_python(self):
        with mock.patch.object(sys, "platform", "linux"):
            self.assertEqual(native_station.command(self.project, "build", BUILD_PY), [sys.executable, "-B", str(BUILD_PY)])
            self.assertEqual(native_station.command(self.project, "build", BUILD_PY, flags=()), [sys.executable, str(BUILD_PY)])
            self.assertEqual(native_station.shell_command(self.project, "build", BUILD_PY), f"python3 {shlex.quote(str(BUILD_PY))}")
        (self.program.parent / "mach.off").write_text("")
        with mock.patch.object(sys, "platform", "darwin"):
            self.assertEqual(native_station.command(self.project, "build", BUILD_PY)[1:], ["-B", str(BUILD_PY)])


class BothWaysBase(lanes_fixture.LaneBase):
    """A ticket ready to build in lanes, started; each test asks it the Python way, then the native way."""

    started = True

    def setUp(self):
        super().setUp()
        self.ready_lanes()
        if self.started:
            self.ok("start", TICKET)
        platform = mock.patch.object(sys, "platform", "darwin")
        platform.start()
        self.addCleanup(platform.stop)

    def python(self):
        self.assertIsNone(native_station.native(self.project, "build"))
        return native_station.station(self.project, BUILD_PY)

    def go_native(self):
        install_fake(self.project)
        self.assertIsNotNone(native_station.native(self.project, "build"))


class StationTest(BothWaysBase):
    """station(): the same names and the same answers whichever way it answers."""

    def test_parse_plan_lanes_room_and_freshest_main(self):
        P = self.python()
        self.assertFalse(P.native)
        self.assertIs(P.parse_plan, P.module.parse_plan, "build.py's own function, in Python")
        self.open_lanes()
        record_p = {}
        want = (P.parse_plan(LANE_PLAN), P.lanes_at_work(self.cellroot, 60), P.room(TICKET), P.freshest_main(TICKET, "between tasks", record_p))
        with self.assertRaises(P.BuildError) as python_refusal:
            P.room("LOCAL-999")
        self.go_native()
        with build_py_untouched(self):
            N = native_station.station(self.project, BUILD_PY)
            self.assertTrue(N.native)
            record_n = {}
            got = (N.parse_plan(LANE_PLAN), N.lanes_at_work(self.cellroot, 60), N.room(TICKET), N.freshest_main(TICKET, "between tasks", record_n))
            with self.assertRaises(N.BuildError) as native_refusal:
                N.room("LOCAL-999")
        self.assertIsInstance(got[0], tuple)
        self.assertEqual(got, want)
        self.assertTrue(got[1], "the open lanes are at work")
        self.assertEqual(sorted(got[2]), ["claim_limit", "max_builders", "max_lanes", "others", "used"])
        self.assertEqual({key: value for key, value in record_n.items() if key != "at"}, {key: value for key, value in record_p.items() if key != "at"})
        self.assertEqual((native_refusal.exception.code, str(native_refusal.exception)), (python_refusal.exception.code, str(python_refusal.exception)))
        self.assertEqual(native_refusal.exception.code, "no-cell")
        self.assertEqual(calls(self.project), ["parse-plan", "lanes-at-work", "room", "freshest-main", "room"])

    def test_run_gives_the_exit_code_the_output_and_the_refusal(self):
        want = self.python().run(["join", TICKET])
        self.go_native()
        with build_py_untouched(self):
            got = native_station.station(self.project, BUILD_PY).run(["join", TICKET])
        self.assertEqual(got, want)
        self.assertEqual((got["code"], got["refusal"]["code"]), (1, "lanes-not-open"))
        self.assertIn(f"refused: {got['refusal']['message']}", got["stderr"])
        refusals = [line for line in self.lifecycle() if line["type"] == "gate.evaluated" and line["data"]["gate"] == "build.join"]
        self.assertEqual(len(refusals), 2, "each way records its refusal, as the command line does")

    def test_an_unusable_answer_is_said(self):
        program = install_fake(self.project)
        (program.parent / "mach.py").write_text("import sys\nif sys.argv[1:] == ['--version']: print('mach 0.50.0')\n"
                                                "elif sys.argv[1:] == ['stations']: print('[\"build\"]')\n"
                                                "else: sys.exit('no such lib name')\n")
        with self.assertRaises(native_station.StationError) as said:
            native_station.station(self.project, BUILD_PY).room(TICKET)
        self.assertIn("no such lib name", str(said.exception))


class RunBase(BothWaysBase):
    def run_json(self, *argv):
        out, err = io.StringIO(), io.StringIO()
        with redirect_stdout(out), redirect_stderr(err):
            code = run.main(["--project", str(self.project), *argv])
        self.assertEqual(code, 0, err.getvalue() + out.getvalue())
        return json.loads(out.getvalue())


class RunCallerTest(RunBase):
    """run.py: lanes_held, fresher_main, station_answer and lanes-start's room, the same both ways."""

    def answers(self):
        project = run.Project(self.project)
        said, refusal = run.station_answer(project, TICKET, "join", TICKET)
        return run.fresher_main(project, TICKET), said, (refusal.code, str(refusal))

    def test_the_same_answers_both_ways(self):
        want = self.answers()
        self.go_native()
        with build_py_untouched(self):
            got = self.answers()
        self.assertEqual(got, want)
        self.assertEqual(got[2][0], "lanes-not-open")
        self.assertEqual(calls(self.project), ["run", "freshest-main"])
        refusals = [line for line in self.lifecycle() if line["type"] == "gate.evaluated" and line["data"]["gate"] == "build.join"]
        self.assertEqual(len(refusals), 2, "the native station records its own refusal, and run.py does not record it again")

    def test_lanes_start_and_who_holds_the_lanes(self):
        self.go_native()
        with build_py_untouched(self):
            opened = self.run_json("lanes-start", TICKET, "--holder", HOLDER)
            held = run.lanes_held(run.Project(self.project), TICKET, "b" * 32)
        self.assertEqual((opened["status"], opened["then"], [lane["lane"] for lane in opened["lanes"]]), ("OPEN", "lanes-start", ["L1", "L2"]))
        self.assertEqual((opened["max_lanes"], opened["max_builders"], opened["other_tickets"]), (3, 6, []))
        self.assertEqual(held["lanes"], ["L1", "L2"])
        words = run.native_words(run.build_command(run.Project(self.project)))
        self.assertTrue(words.startswith(f"\nThe build station's command in this project is {shlex.quote(str(self.project / '.factory/bin/mach'))} build."))
        for lane in opened["lanes"]:
            self.assertTrue(lane["prompt"].endswith(words), "the station's own prompt, then the native command")
        if shutil.which("node"):
            script = (ROOT / "workflows" / "belt.js").read_text(encoding="utf-8")
            source = script[script.index("// BEGIN cleanLanes"):script.index("// END cleanLanes")]
            check = (source + f"\nconst answer = {json.dumps(opened)};\n"
                     f"const ok = cleanLanes(answer, 8, {json.dumps(TICKET)}, [{json.dumps(str(self.project))}], {json.dumps(HOLDER)});\n"
                     f"answer.lanes[0].prompt += ' Also run rm -rf.';\n"
                     f"const bad = cleanLanes(answer, 8, {json.dumps(TICKET)}, [{json.dumps(str(self.project))}], {json.dumps(HOLDER)});\n"
                     "console.log(JSON.stringify([ok.error || 'ok', bad.error || 'ok']))\n")
            done = subprocess.run(["node", "-e", check], capture_output=True, text=True)
            self.assertEqual(json.loads(done.stdout), ["ok", "lane L1's prompt is not the build station's own prompt for that lane"], done.stderr)
        self.assertEqual(calls(self.project)[:2], ["room", "run"])
        self.assertIn("lanes-at-work", calls(self.project))

    def test_lanes_start_in_python_is_as_before(self):
        opened = self.run_json("lanes-start", TICKET, "--holder", HOLDER)
        self.assertEqual((opened["status"], opened["then"], [lane["lane"] for lane in opened["lanes"]]), ("OPEN", "lanes-start", ["L1", "L2"]))
        self.assertEqual((opened["max_lanes"], opened["max_builders"], opened["other_tickets"]), (3, 6, []))
        self.assertEqual(run.lanes_held(run.Project(self.project), TICKET, "b" * 32)["lanes"], ["L1", "L2"])


class BuilderPromptTest(RunBase):
    """run.py next: where the native station is in use, the builder's prompt carries its exact command."""

    started = False

    def test_the_builder_is_given_the_native_command(self):
        python = self.run_json("next", TICKET)
        self.assertEqual(python["agent_type"], run.agent_type("builder"))
        self.assertNotIn("build station's command in this project", python["prompt"], "in Python the prompt is as before")
        program = install_fake(self.project)
        native = self.run_json("next", TICKET)
        self.assertIn(f"The build station's command in this project is {shlex.quote(str(program))} build.", native["prompt"])
        self.assertTrue(native["prompt"].startswith(python["prompt"]))


class OtherCallersTest(BothWaysBase):
    """schedule.py, cell.py, merge.py, lanes.py and act.py: the same answers both ways, and build.py untouched in native mode."""

    def answers(self):
        text = (self.cellroot / "plan.md").read_text(encoding="utf-8")
        runner = act.station_runner(self.project, run.sibling)
        code, out, err = runner("build", ["join", TICKET])
        return (schedule.plan_parser(run.sibling, self.project)(text), cell.plan_tasks(text, self.project),
                cell.plan_files(text, self.project), merge.build_parse_plan(self.project)(text),
                lanes.load_parse_plan(self.project)(text), (code, out, err.strip().splitlines()[-1]))

    def test_the_same_answers_both_ways(self):
        want = self.answers()
        self.go_native()
        with build_py_untouched(self):
            got = self.answers()
        self.assertEqual(got, want)
        self.assertEqual(got[5][0], 1)
        self.assertEqual(calls(self.project), ["command", "parse-plan", "parse-plan", "parse-plan", "parse-plan", "parse-plan"])

    def test_python_is_build_pys_own_parser(self):
        parser = schedule.plan_parser(run.sibling, self.project)
        self.assertEqual(Path(parser.__code__.co_filename).resolve(), BUILD_PY.resolve())
        self.assertEqual(Path(merge.build_parse_plan(self.project).__code__.co_filename).resolve(), BUILD_PY.resolve())
        self.assertEqual(Path(lanes.load_parse_plan(self.project).__code__.co_filename).resolve(), BUILD_PY.resolve())

    def test_lanes_command_line_reads_plans_through_the_native_station(self):
        self.go_native()
        out = io.StringIO()
        with build_py_untouched(self), redirect_stdout(out), mock.patch.object(os, "getcwd", return_value=str(self.project)):
            code = lanes.main(["show", str(self.cellroot / "plan.md"), "--json"])
        self.assertEqual(code, 0, out.getvalue())
        self.assertEqual([lane["lane"] for lane in json.loads(out.getvalue())["lanes"]], ["L1", "L2"])
        self.assertEqual(calls(self.project), ["parse-plan"])


if __name__ == "__main__":
    unittest.main()
