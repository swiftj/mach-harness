#!/usr/bin/env python3
"""Which stations of a project run as the native program, and how to ask them. The one place that knows the rule.

MACH's ported stations exist twice: their Python scripts (for the build station, `skills/build/scripts/build.py`), and one
native program, `mach`, installed at `<project>/.factory/bin/mach`, which takes the station as its first argument and then
that station's own arguments exactly as the Python script takes them (`mach build --project <root> start 14`). Where a station
runs natively, its Python script is not used in any way: never run, never imported. Otherwise everything is Python as before.

The rule, decided here and nowhere else. A station runs natively when all of these hold:
    - the machine is macOS (sys.platform is "darwin");
    - <project>/.factory/bin/mach is a file that can be run;
    - that file is the native program: it does not start with "#!" (an older install keeps a Python installer script at that
      same path, which is never run to find out), and it answers `--version` with `mach <version>` on its first line;
    - `mach stations` (a JSON list on stdout) lists the station;
    - no <project>/.factory/bin/mach.off (every station back to Python) and no <project>/.factory/bin/mach.<station>.off;
    - the environment variable MACH_STATION_PYTHON does not name the station: a comma-separated list of station names, or `*`
      for every station, kept in Python for this process and its children (unset or empty: no effect). The Factory's executor
      sets it for an unattended execution whose allowed tools lack a native station's rule (see `allow_rule`), so a builder in
      that execution is handed the Python command, which its tools allow, and never a command that would be refused.
The answers to `--version` and `stations` are remembered in .factory/local/native-stations.json, by the file's path, size and
modification time in nanoseconds, and asked again only when those change; the platform, the first two bytes and the .off files
are checked on every call. Nothing is written when .factory/local cannot be written.

    native(project_root, station)                  the program when the station runs natively, else None
    command(project_root, station, script)         the argument list that starts it: [program, station], or [python, -B, script]
    shell_command(project_root, station, script)   the same, as one line for a shell, for a worker's prompt
    native_stations(project_root)                  the stations that run natively here, leaving MACH_STATION_PYTHON aside
    allow_rule(project_root, station)              the one allowed-tool rule that lets an unattended execution run the station
                                                   natively: Bash(<program> <station> *), the program written as shell_command
                                                   writes it; never a rule for the program as a whole
    not_allowed(project_root, tools)               the stations native here whose command those allowed tools do not let run
    station(project_root, build_script)            the build station: what the other stations take from build.py, the same
                                                   names and answers either way (see BUILD_LIB)

Standard library only; Python 3.8.
"""

import importlib.util
import io
import json
import os
import re
import shlex
import subprocess
import sys
from contextlib import redirect_stderr, redirect_stdout
from pathlib import Path
from typing import Any, Callable, Dict, List, Optional, Sequence, Tuple, Union

PathLike = Union[str, Path]
BIN = Path(".factory") / "bin"
PROGRAM = BIN / "mach"
ALL_OFF = BIN / "mach.off"
REMEMBERED = Path(".factory") / "local" / "native-stations.json"
VERSION_RE = re.compile(r"^mach \S+")
ASK_SECONDS = 10
STATION_RE = re.compile(r"[a-z][a-z0-9-]*")
PYTHON_ENV = "MACH_STATION_PYTHON"  # stations kept in Python for this process and its children: names, comma-separated, or *


# ---------------------------------------------------------------- the rule

def native(project_root: Optional[PathLike], station: str) -> Optional[Path]:
    """The native program when `station` runs natively in this project, else None (the station runs in Python)."""
    if kept_in_python(station):
        return None
    return installed(project_root, station)


def kept_in_python(station: str, environ: Optional[Dict[str, str]] = None) -> bool:
    """Whether MACH_STATION_PYTHON (in `environ`, else this process's environment) keeps the station in Python."""
    said = (os.environ if environ is None else environ).get(PYTHON_ENV) or ""
    names = {name.strip() for name in said.split(",") if name.strip()}
    return "*" in names or station in names


def installed(project_root: Optional[PathLike], station: str) -> Optional[Path]:
    """The rule without MACH_STATION_PYTHON: the native program when it would run the station in this project, else None."""
    if project_root is None or not STATION_RE.fullmatch(station or ""):
        return None
    if os.path.lexists(os.path.join(os.path.abspath(str(project_root)), str(BIN), f"mach.{station}.off")):
        return None  # switched off for this station: the program is not asked
    found = program_here(project_root)
    if found is None or station not in found[2]["stations"]:
        return None
    return found[1]


def native_stations(project_root: Optional[PathLike]) -> List[str]:
    """Every station the native program runs in this project by the rule, leaving MACH_STATION_PYTHON aside, in its own order."""
    found = program_here(project_root)
    if found is None:
        return []
    return [name for name in dict.fromkeys(found[2]["stations"])
            if STATION_RE.fullmatch(name) and not os.path.lexists(str(found[0] / BIN / f"mach.{name}.off"))]


def program_here(project_root: Optional[PathLike]) -> Optional[Tuple[Path, Path, Dict[str, Any]]]:
    """(project folder, program, its answers) when the native program is installed and in use in this project, else None."""
    if project_root is None or sys.platform != "darwin":
        return None
    root = Path(os.path.abspath(str(project_root)))
    program = root / PROGRAM
    if os.path.lexists(str(root / ALL_OFF)):
        return None
    try:
        if not program.is_file() or not os.access(str(program), os.X_OK):
            return None
        with program.open("rb") as handle:
            if handle.read(2) == b"#!":
                return None  # a script, such as an older install's Python installer: never the native program, never run
        facts = program.stat()
    except OSError:
        return None
    answer = remembered(root, program, facts)
    if answer is None:
        answer = ask(program)
        if answer is None:
            return None
        remember(root, program, facts, answer)
    if not VERSION_RE.match(answer["version"]):
        return None
    return root, program, answer


def remembered(root: Path, program: Path, facts: os.stat_result) -> Optional[Dict[str, Any]]:
    """What the program answered before, while the file is the same (path, size, modification time); None when not known."""
    try:
        kept = json.loads((root / REMEMBERED).read_text(encoding="utf-8"))
    except (OSError, ValueError):
        return None
    entry = kept.get(str(program)) if isinstance(kept, dict) else None
    if (not isinstance(entry, dict) or entry.get("size") != facts.st_size or entry.get("mtime_ns") != facts.st_mtime_ns
            or not isinstance(entry.get("version"), str) or not isinstance(entry.get("stations"), list)):
        return None
    return {"version": entry["version"], "stations": [str(item) for item in entry["stations"]]}


def ask(program: Path) -> Optional[Dict[str, Any]]:
    """The program's first line to --version and its list of stations; None when it gave no usable answer."""
    try:
        version = subprocess.run([str(program), "--version"], capture_output=True, text=True, errors="replace",
                                 stdin=subprocess.DEVNULL, timeout=ASK_SECONDS)
        if version.returncode != 0:
            return None
        first = (version.stdout.splitlines() or [""])[0].strip()
        if not VERSION_RE.match(first):
            return {"version": first[:200], "stations": []}  # an answer, and not the native program's
        listed = subprocess.run([str(program), "stations"], capture_output=True, text=True, errors="replace",
                                stdin=subprocess.DEVNULL, timeout=ASK_SECONDS)
        stations = json.loads(listed.stdout) if listed.returncode == 0 else None
    except (OSError, subprocess.SubprocessError, ValueError):
        return None
    if not isinstance(stations, list):
        return None
    return {"version": first, "stations": [str(item) for item in stations]}


def remember(root: Path, program: Path, facts: os.stat_result, answer: Dict[str, Any]) -> None:
    """Keep the answer for this file, only where .factory/local can be written (and is not a link)."""
    path = root / REMEMBERED
    try:
        if path.parent.is_symlink() or (root / ".factory").is_symlink() or not path.parent.is_dir() or not os.access(str(path.parent), os.W_OK):
            return
        try:
            kept = json.loads(path.read_text(encoding="utf-8"))
        except (OSError, ValueError):
            kept = {}
        if not isinstance(kept, dict):
            kept = {}
        kept[str(program)] = {"size": facts.st_size, "mtime_ns": facts.st_mtime_ns, **answer}
        temporary = path.with_name(path.name + f".{os.getpid()}.tmp")
        temporary.write_text(json.dumps(kept, indent=2) + "\n", encoding="utf-8")
        os.replace(str(temporary), str(path))
    except OSError:
        return


def command(project_root: Optional[PathLike], station: str, script: PathLike, python: Optional[str] = None,
            flags: Sequence[str] = ("-B",)) -> List[str]:
    """The argument list that starts the station: [program, station] when it runs natively, else [python, *flags, script].
    `python` is this interpreter unless given (a worker's prompt names `python3`, as the skills do)."""
    program = native(project_root, station)
    if program is not None:
        return [str(program), station]
    return [python or sys.executable, *flags, str(script)]


def shell_command(project_root: Optional[PathLike], station: str, script: PathLike) -> str:
    """The station's command as one line for a shell, for a worker's prompt."""
    return " ".join(shlex.quote(word) for word in command(project_root, station, script, python="python3", flags=()))


# ---------------------------------------------------------------- what an unattended execution may run
#
# An unattended execution may run only the commands its allowed tools match (`Bash(<prefix> *)`: the prefix alone, or followed by a
# space). A person's stored list carries one rule per station that ran natively when the Factory was enabled (policy.default_tools);
# an execution whose list lacks a station's rule runs that station in Python (MACH_STATION_PYTHON, set by the executor).

def allow_rule(project_root: PathLike, station: str) -> str:
    """The rule that lets the station's native command run: `Bash(<program> <station> *)`, the program's path written as
    shell_command writes it (quoted for a shell only when it needs to be), so the rule's prefix is exactly that command."""
    program = Path(os.path.abspath(str(project_root))) / PROGRAM
    return f"Bash({shlex.quote(str(program))} {station} *)"


def rule_allows(rule: str, command_line: str) -> bool:
    """Whether one `Bash(<prefix> *)` rule lets this command line run: the prefix alone, or followed by a space."""
    found = re.fullmatch(r"Bash\((.+) \*\)", rule.strip())
    return bool(found) and (command_line == found.group(1) or command_line.startswith(found.group(1) + " "))


def not_allowed(project_root: Optional[PathLike], tools: Sequence[str]) -> List[str]:
    """The stations that run natively in this project (MACH_STATION_PYTHON aside) whose native command no rule in `tools` lets
    run. An unattended execution with these tools runs them in Python."""
    if project_root is None:
        return []
    program = Path(os.path.abspath(str(project_root))) / PROGRAM
    return [name for name in native_stations(project_root)
            if not any(rule_allows(str(tool), f"{shlex.quote(str(program))} {name}") for tool in tools)]


# ---------------------------------------------------------------- the build station: build.py, loaded as before
#
# What the other stations take from build.py, the same names and answers either way:
#     parse_plan(text)                 -> (tasks, touch map)
#     lanes_at_work(cellroot, limit)   -> [{lane, holder, handed_at, last_step_at}]
#     freshest_main(ticket, when)      -> the freshest main, as build.py's freshest_main gives it
#     room(ticket)                     -> {claim_limit, used, others, max_builders, max_lanes}
#     run(argv)                        -> {code, stdout, stderr, refusal: None or {code, message}}
#     BuildError                       the class of the station's refusals (build.py's BuildError, or Refusal)
# Natively each is `mach build --project <root> lib <name>`, one JSON object on stdin and one JSON value on stdout.

class Refusal(Exception):
    """A refusal of the native build station: its code and its words, as build.py's BuildError carries them."""

    def __init__(self, message: str, code: str = "") -> None:
        super().__init__(message)
        self.code = code


class StationError(Exception):
    """The native program gave no answer that can be used (it could not be started, or printed nothing readable)."""


_MODULES: Dict[str, Any] = {}


def load_script(build_script: PathLike) -> Any:
    """build.py loaded as a module, once per script."""
    key = str(Path(build_script).resolve())
    if key not in _MODULES:
        spec = importlib.util.spec_from_file_location("mach_build_station", key)
        module = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(module)  # type: ignore[union-attr]
        _MODULES[key] = module
    return _MODULES[key]


class PythonStation:
    """The build station as build.py, loaded in this process. parse_plan and lanes_at_work are build.py's own functions."""

    native = False
    program = None

    def __init__(self, project_root: PathLike, build_script: PathLike, load: Optional[Callable[[], Any]] = None) -> None:
        self.root = Path(project_root)
        self.script = Path(build_script)
        self._load = load or (lambda: load_script(self.script))
        self._module: Any = None

    @property
    def module(self) -> Any:
        if self._module is None:
            self._module = self._load()
        return self._module

    @property
    def BuildError(self) -> Any:  # noqa: N802 - the station's own name for its refusals
        return self.module.BuildError

    @property
    def parse_plan(self) -> Callable[[str], Any]:
        return self.module.parse_plan

    @property
    def lanes_at_work(self) -> Callable[[Path, int], List[Dict[str, Any]]]:
        return self.module.lanes_at_work

    def freshest_main(self, ticket: str, when: str, main_fetch: Optional[Dict[str, Any]] = None) -> Dict[str, Any]:
        """build.py freshest_main for the ticket. `main_fetch`, when given, is the pace of the fetches kept by the caller: used when
        it has a time, and updated in place to the record the station keeps after this call."""
        B = self.module
        cell = B.Cell(self.root, ticket)
        if not isinstance(getattr(cell, "state", None), dict):
            cell.state = {}
        if isinstance(main_fetch, dict) and main_fetch.get("at"):
            cell.state["main_fetch"] = dict(main_fetch)
        fresh = B.freshest_main(cell, when)
        if isinstance(main_fetch, dict):
            record = cell.state.get("main_fetch")
            main_fetch.clear()
            if isinstance(record, dict):
                main_fetch.update(record)
        return fresh

    def room(self, ticket: str) -> Dict[str, Any]:
        """The places on this machine as lanes-open counts them, for the ticket (a refusal if the ticket has no work here)."""
        B = self.module
        cell = B.Cell(self.root, ticket)
        minutes = B.claim_limit(cell.config)
        used, others = B.others_using(cell, minutes)
        return {"claim_limit": minutes, "used": used, "others": others, "max_builders": B.max_builders(cell.config),
                "max_lanes": B.max_lanes(cell.config)}

    def run(self, argv: Sequence[str]) -> Dict[str, Any]:
        """One station command, as build.py's command line runs it (holder check, guard, telemetry), in this process: its exit
        code, what it printed, and its refusal's code and words (None when it was not refused)."""
        B = self.module
        out, err = io.StringIO(), io.StringIO()
        refusal: Optional[Dict[str, str]] = None
        with redirect_stdout(out), redirect_stderr(err):
            try:
                code, refused = self._main(B, ["--project", str(self.root), *argv])
                if refused is not None:
                    refusal = {"code": str(refused.code), "message": str(refused)}
            except SystemExit as exc:
                code = exc.code if isinstance(exc.code, int) else (0 if exc.code is None else 1)
        return {"code": code, "stdout": out.getvalue(), "stderr": err.getvalue(), "refusal": refusal}

    @staticmethod
    def _main(B: Any, argv: List[str]) -> Tuple[int, Any]:
        """build.py main, step for step, keeping the refusal it catches."""
        parser = B.build_parser()
        argv, holder = B.split_holder(parser, argv)
        args = parser.parse_args(argv)
        for name in ("allow_extra", "amend_test", "covered", "no_baseline", "written_early", "unrelated_failure", "already_done", "not_a_secret"):
            if not hasattr(args, name):
                setattr(args, name, None)
        project = None
        try:
            project = B.project_folder(args.project)
            stop = B.taken_over(project, args.ticket_id, holder, args.command)
            if stop:
                raise B.BuildError(stop, code="taken-over")
            return B.guarded(project, args.ticket_id, holder or getattr(args, "holder", None),
                             lambda: args.func(B.Cell(project, args.ticket_id), args)), None
        except B.BuildError as exc:
            print(f"refused: {exc}", file=sys.stderr)
            if project is not None and args.command not in ("next", "status", "lanes"):
                B.telemetry(project / ".factory" / "worktrees" / args.ticket_id, "gate.evaluated", "build", lambda: {
                    "gate": f"build.{args.command}", "outcome": "refuse", "reason_code": exc.code, "overridden_by_reason": False,
                    "task": getattr(args, "task", None)})
            return 1, exc


# ---------------------------------------------------------------- the build station, natively: mach build ... lib

class NativeStation:
    """The build station as the native program. build.py is never read here."""

    native = True
    module = None
    BuildError = Refusal

    def __init__(self, project_root: PathLike, program: Path) -> None:
        self.root = Path(project_root)
        self.program = program

    def lib(self, name: str, given: Dict[str, Any]) -> Any:
        """`mach build --project <root> lib <name>`: one JSON object in, one JSON value out. A refusal is raised as Refusal."""
        argv = [str(self.program), "build", "--project", str(self.root), "lib", name]
        try:
            done = subprocess.run(argv, input=json.dumps(given), cwd=str(self.root), capture_output=True, text=True, errors="replace")
        except OSError as exc:
            raise StationError(f"The build station ({self.program}) could not be started: {exc}.")
        try:
            answer = json.loads(done.stdout) if done.stdout.strip() else None
        except ValueError:
            answer = None
        if done.returncode == 1 and isinstance(answer, dict) and isinstance(answer.get("refusal"), dict):
            refusal = answer["refusal"]
            raise Refusal(str(refusal.get("message") or ""), code=str(refusal.get("code") or ""))
        if done.returncode != 0 or (answer is None and done.stdout.strip() != "null"):
            said = (done.stderr or "").strip().splitlines()
            raise StationError(f"The build station gave no answer to {name} (exit code {done.returncode}"
                               + (f": {said[-1][:300]}" if said else "") + ").")
        return answer

    def parse_plan(self, text: str) -> Tuple[List[Dict[str, Any]], Dict[str, List[str]]]:
        answer = self.lib("parse-plan", {"text": text})
        if not isinstance(answer, list) or len(answer) != 2:
            raise StationError("The build station's answer to parse-plan is not a list of tasks and a file touch map.")
        return answer[0], answer[1]

    def lanes_at_work(self, cell_root: PathLike, minutes: int) -> List[Dict[str, Any]]:
        answer = self.lib("lanes-at-work", {"cellroot": str(cell_root), "limit": minutes})
        return answer if isinstance(answer, list) else []

    def freshest_main(self, ticket: str, when: str, main_fetch: Optional[Dict[str, Any]] = None) -> Dict[str, Any]:
        """As PythonStation.freshest_main. The pace goes in as "main_fetch"; the program gives the record it keeps back under the
        same name beside freshest_main's own keys (when it does not, the caller's pace is left as it was)."""
        given: Dict[str, Any] = {"ticket": ticket, "when": when}
        if isinstance(main_fetch, dict) and main_fetch.get("at"):
            given["main_fetch"] = dict(main_fetch)
        answer = self.lib("freshest-main", given)
        if not isinstance(answer, dict):
            raise StationError("The build station's answer to freshest-main is not an object.")
        given_back = "main_fetch" in answer
        record = answer.pop("main_fetch", None)
        if isinstance(main_fetch, dict) and given_back:
            main_fetch.clear()  # as Python mode does: the caller's pace is the station's own afterwards, or nothing
            if isinstance(record, dict):
                main_fetch.update(record)
        return answer

    def room(self, ticket: str) -> Dict[str, Any]:
        answer = self.lib("room", {"ticket": ticket})
        if not isinstance(answer, dict):
            raise StationError("The build station's answer to room is not an object.")
        return answer

    def run(self, argv: Sequence[str]) -> Dict[str, Any]:
        answer = self.lib("run", {"argv": list(argv)})
        if not isinstance(answer, dict) or not isinstance(answer.get("code"), int):
            raise StationError("The build station's answer to run is not an object with an exit code.")
        refusal = answer.get("refusal") if isinstance(answer.get("refusal"), dict) else None
        return {"code": answer["code"], "stdout": str(answer.get("stdout") or ""), "stderr": str(answer.get("stderr") or ""),
                "refusal": ({"code": str(refusal.get("code") or ""), "message": str(refusal.get("message") or "")} if refusal else None)}


def station(project_root: PathLike, build_script: PathLike, load: Optional[Callable[[], Any]] = None) -> Any:
    """The build station for this project, by the rule: NativeStation when it runs natively, else PythonStation (with `load`, the
    caller's own loader of build.py, when it has one, so what it loaded is what answers)."""
    program = native(project_root, "build")
    if program is not None:
        return NativeStation(project_root, program)
    return PythonStation(project_root, build_script, load)


def find_project(*starts: Optional[PathLike]) -> Optional[Path]:
    """The project folder above the first of `starts` that is in one: the nearest folder holding `.factory`. None if none."""
    for start in starts:
        if start is None:
            continue
        try:
            here = Path(start).resolve()
        except OSError:
            continue
        for folder in (here, *here.parents):
            if (folder / ".factory").is_dir():
                return folder
    return None

