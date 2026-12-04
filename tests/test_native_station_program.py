"""The real native program through native_station.station(...): every name of the build station's lib bridge (parse-plan,
lanes-at-work, freshest-main with and without the caller's pace, room, run) answered by apps/station/bin/mach, against Python
mode (build.py loaded in this process) on the same prepared ticket.

test_native_station.py checks the rule and every caller with a stand-in program; this checks the program itself. Each case
prepares a ticket with the Python station, keeps a copy of the project, asks Python mode, puts the copy back at the same path,
installs the real program and asks again: the answers must be equal, and build.py must be neither loaded nor run the second
time. Skipped where the program is not built (sh apps/station/build.sh) or does not list the build station.
"""

import json
import shutil
import subprocess
import sys
import tempfile
import unittest
from datetime import datetime, timezone
from pathlib import Path

import test_native_station as T
from test_build import git
from test_build_lanes import HOLDER, LANE_PLAN, TICKET

native_station = T.native_station
PROGRAM = T.ROOT / "apps" / "station" / "bin" / "mach"


def program_lists_build() -> bool:
    if sys.platform != "darwin" or not PROGRAM.is_file():
        return False
    try:
        done = subprocess.run([str(PROGRAM), "stations"], capture_output=True, text=True, stdin=subprocess.DEVNULL, timeout=10)
        return "build" in json.loads(done.stdout)
    except (OSError, ValueError, subprocess.SubprocessError):
        return False


class RealProgramBase(T.BothWaysBase):
    """A started ticket in lanes; `both(ask)` asks Python mode, then the real program, from the same state."""

    def setUp(self):
        if not program_lists_build():
            self.skipTest(f"the native program at {PROGRAM} is not built, or does not list the build station")
        super().setUp()

    def install_program(self):
        program = self.project / ".factory" / "bin" / "mach"
        program.parent.mkdir(parents=True, exist_ok=True)
        shutil.copy2(str(PROGRAM), str(program))
        program.chmod(0o755)
        self.assertEqual(native_station.native(self.project, "build"), program)

    def both(self, ask):
        kept = Path(tempfile.mkdtemp(prefix="mach-native-kept-")) / "project"
        self.addCleanup(shutil.rmtree, str(kept.parent), True)
        shutil.copytree(str(self.project), str(kept), symlinks=True)
        P = self.python()
        self.assertFalse(P.native)
        want = ask(P)
        shutil.rmtree(str(self.project))
        shutil.copytree(str(kept), str(self.project), symlinks=True)
        self.install_program()
        with T.build_py_untouched(self):
            N = native_station.station(self.project, T.BUILD_PY)
            self.assertTrue(N.native)
            got = ask(N)
        return want, got


def refusal_of(S, call):
    try:
        call()
    except S.BuildError as exc:
        return {"code": exc.code, "message": str(exc)}
    return None


class LibBridgeTest(RealProgramBase):
    def test_parse_plan_lanes_at_work_and_room(self):
        self.open_lanes()
        plan = (self.cellroot / "plan.md").read_text(encoding="utf-8")

        def ask(S):
            return {"plans": [S.parse_plan(text) for text in (LANE_PLAN, plan, "", "# Plan\n\n## Tasks\n- [ ] T01 [impl] x\n")],
                    "at_work": [S.lanes_at_work(self.cellroot, minutes) for minutes in (60, 0, 1.5)],
                    "room": S.room(TICKET), "no_cell": refusal_of(S, lambda: S.room("LOCAL-999"))}
        want, got = self.both(ask)
        self.assertEqual(got, want)
        self.assertTrue(got["at_work"][0], "the open lanes are at work")
        self.assertEqual(got["no_cell"]["code"], "no-cell")

    def test_run_gives_the_exit_code_the_output_and_the_refusal(self):
        commands = [["join", TICKET], ["status", TICKET], ["lanes", TICKET], ["next", TICKET], ["lanes-open", TICKET, "--holder", HOLDER],
                    ["next", TICKET, "--lane", "L1", "--holder", HOLDER], ["nonsense", TICKET]]

        def ask(S):
            return [S.run(argv) for argv in commands]
        want, got = self.both(ask)
        for argv, w, g in zip(commands[:-1], want, got):
            self.assertEqual(g, w, argv)
        # argparse's own refusal: in Python mode its usage line names this process's program, not build.py; the exit code and
        # the error line are the same
        self.assertEqual((got[-1]["code"], got[-1]["refusal"], got[-1]["stderr"].splitlines()[-1].split(": ", 1)[1]),
                         (want[-1]["code"], want[-1]["refusal"], want[-1]["stderr"].splitlines()[-1].split(": ", 1)[1]))
        self.assertEqual((got[0]["code"], got[0]["refusal"]["code"]), (1, "lanes-not-open"))


class FreshestMainTest(RealProgramBase):
    """freshest_main with the caller's pace: no record, an empty one, a record with a time, a fetch that finds main moved."""

    def with_remote(self, moved: bool):
        def run(folder, *args):
            done = git(folder, *args)
            self.assertEqual(done.returncode, 0, (args, done.stderr))
        remote = self.project.parent / "remote.git"
        run(self.project.parent, "clone", "-q", "--bare", str(self.project), str(remote))
        run(self.project, "remote", "add", "origin", str(remote))
        run(self.project, "fetch", "-q", "origin")
        run(self.project, "branch", "-q", "-u", "origin/main", "main")
        if moved:
            other = self.project.parent / "other"
            run(self.project.parent, "clone", "-q", str(remote), str(other))
            for key, value in (("user.name", "t"), ("user.email", "t@example.com"), ("commit.gpgsign", "false")):
                run(other, "config", key, value)
            (other / "MOVED.md").write_text("moved\n")
            run(other, "add", "MOVED.md")
            run(other, "commit", "-q", "-m", "moved on the remote")
            run(other, "push", "-q", "origin", "main")
        state = json.loads((self.cellroot / "build.json").read_text())
        state.pop("main_fetch", None)  # start looked before there was a remote; look again now
        (self.cellroot / "build.json").write_text(json.dumps(state, indent=2) + "\n")

    def ask_paces(self, paces):
        def ask(S):
            out = []
            for pace in paces:
                record = None if pace is None else dict(pace)
                fresh = S.freshest_main(TICKET, "between tasks", record)
                out.append({"fresh": fresh, "record": None if record is None else {k: v for k, v in record.items() if k != "at"},
                            "timed": None if record is None else bool(record.get("at"))})
            return out
        return ask

    def test_without_a_remote(self):
        want, got = self.both(self.ask_paces([None, {}, {"at": "2026-01-01T00:00:00+00:00", "ok": None, "upstream": None}]))
        self.assertEqual(got, want)

    def test_main_moved_on_the_remote(self):
        self.with_remote(moved=True)
        want, got = self.both(self.ask_paces([{}, None]))
        self.assertEqual(got, want)
        self.assertEqual(got[0]["fresh"]["source"], "origin/main")
        self.assertEqual(got[0]["fresh"]["local_behind"], 1)

    def test_a_recent_pace_holds_the_fetch_back(self):
        self.with_remote(moved=False)
        now = datetime.now(timezone.utc).isoformat(timespec="seconds")  # the pace kept by the caller: fetched a moment ago
        want, got = self.both(self.ask_paces([{"at": now, "ok": True, "remote": "origin/main"}]))
        self.assertEqual(got, want)

    def test_fetching_switched_off(self):
        self.put(self.project, {".factory/config.json": json.dumps({"build": {"fetch_main": False}})})
        want, got = self.both(self.ask_paces([None, {}, {"at": "2026-01-01T00:00:00+00:00", "ok": True}]))
        self.assertEqual(got, want)

    @unittest.expectedFailure
    def test_a_pace_without_a_time_when_the_station_keeps_none(self):
        """The one known difference, in native_station.py: Python mode clears the caller's dict whenever the station keeps no
        record after the call; NativeStation.freshest_main leaves it as it was. Fixed by clearing it whenever the answer carries
        "main_fetch" (see the report); then this test passes and the decorator comes off."""
        self.put(self.project, {".factory/config.json": json.dumps({"build": {"fetch_main": False}})})
        state = json.loads((self.cellroot / "build.json").read_text())
        state.pop("main_fetch", None)  # the station keeps no record of a fetch
        (self.cellroot / "build.json").write_text(json.dumps(state, indent=2) + "\n")
        want, got = self.both(self.ask_paces([{"ok": False, "said": True}]))
        self.assertEqual(got, want)


if __name__ == "__main__":
    unittest.main()
