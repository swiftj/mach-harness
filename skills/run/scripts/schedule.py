#!/usr/bin/env python3
"""MACH schedule: which of several tickets may start now, and why the others wait.

Reached as `run.py schedule <ticket>... [--running <ticket>...] [--limit n] [--sequential] [--by-person] [--dry-run] [--holder H]`.
It reads; it starts nothing and writes nothing. The rule is one pure function, `decide`, used by three callers:
this command, the belt workflow (through its relay) and the supervisor (imported directly).

Facts per ticket, all read from what the stations and the intake ledger recorded:
    stage       the cell's cell.json; no cell means the ticket has not been groomed
    risk        cell.json; unknown counts as High once the ticket is in the line
    files       the plan's file touch map, read with the build station's own parse_plan (loaded, never copied);
                unknown means the ticket runs on its own among tickets in the line
    waits_for   tickets of the slices this ticket's slice depends on that are not integrated (Factory.plan, read
                only); a project with no intake ledger has no known dependencies
    phase       "prepare" before the plan exists (no cell, interview, spec-open, spec-ready), otherwise "line"

A ticket in "prepare" may start, under the ceiling, only as far as the build station (until "build"), and is
then scheduled again with its plan known.

A person's schedule (run.py schedule --named: the tickets a person named, never inside a supervised execution) never holds a
ticket because someone else has it: a ticket another worker has a fresh claim on, or whose lanes another worker's
builders are at work in, starts, with a sentence in its "warnings" (its own `next` takes the step over), and so does
a ticket whose dependencies are not integrated yet, unless the dependency is itself in this run. The ceiling,
dependency (within the run), High-risk and file-overlap rules still order the person's tickets within the run: a
ticket they hold starts as soon as one before it finishes.

A ticket a person parked (0.37.0, parking.py) never starts on the Factory's own choice and takes no place: it is held with the
rule "parked", and a parked ticket in `running` (a step that was already under way finishes) counts against no ceiling. A ticket
that waits for a parked one says so ("waits for #N, parked"). A person's own schedule (`person`) names the ticket, which unparks it
(run.py's fresh_rounds), so a parked ticket is never held there.

Rules, applied in the order the tickets were given:
    0. a ticket a person parked is held ("parked"), whatever else holds
    1. a ticket already running is skipped; for the Factory's own choice (a pull, the supervisor, a supervised
       execution), one another worker has a fresh claim on is held ("claimed", run.py schedule --holder H: a claim
       by another holder than H; without --holder, any fresh claim), and so is one whose lanes another worker's
       builders are at work in, whatever claim.json says (lanes_held, the rule run.py next uses)
    2. ceiling: running plus started never exceeds the ceiling in force
    3. dependency: a ticket waits while a ticket it depends on is not integrated
    4. High risk: among tickets in the line, at most the High-risk ceiling run at once
    5. file overlap: a ticket in the line does not start while a running or just-started ticket in the line
       has a file in common with it

The same inputs always give the same answer. Standard library only.
"""

import importlib.util
import json
import re
import sys
from pathlib import Path
from typing import Any, Callable, Dict, List, Optional, Sequence

PREPARE_STAGES = (None, "interview", "spec-open", "spec-ready")
RISKS = ("Low", "Medium", "High")
DEFAULT_MAX_PARALLEL = 4  # intake.py's default, when the settings name none
DEFAULT_MAX_PARALLEL_HIGH = 3
MAX_BY_PERSON = 8  # the most a person may raise the ceiling to for one run; also the belt's own fixed maximum
FILES_NAMED = 5
SAFE_NAME_RE = re.compile(r"^[A-Za-z0-9][A-Za-z0-9_-]*(?:\.[A-Za-z0-9_-]+)*$")  # a ticket ID, as run.py checks it
_PARSERS: Dict[str, Any] = {}  # the build station's script, loaded once per script


class ScheduleError(Exception):
    """A problem the caller can fix; run.py prints it as a refusal."""


def load_json(path: Path) -> Any:
    try:
        return json.loads(path.read_text(encoding="utf-8"))
    except (OSError, ValueError):
        return None


# ---------------------------------------------------------------- the rule

def is_line(facts: Dict[str, Any]) -> bool:
    return facts.get("phase") == "line"


def is_high(facts: Dict[str, Any]) -> bool:
    return facts.get("risk") not in ("Low", "Medium")  # High, or not known: treated as High in the line


def listed(names: Sequence[str], most: int = FILES_NAMED) -> str:
    shown = ", ".join(names[:most])
    return shown + (f" and {len(names) - most} more" if len(names) > most else "")


def decide(tickets: Sequence[Dict[str, Any]], running: Sequence[Dict[str, Any]], ceiling: int, ceiling_high: int) -> Dict[str, Any]:
    """Which tickets start now and which wait, with the reason and the tickets each waits for.

    `tickets` and `running` are fact records (ticket_id, phase, risk, files, waits_for). Pure: it reads nothing,
    and the same inputs always give the same answer."""
    ceiling = max(1, int(ceiling))
    ceiling_high = max(1, min(int(ceiling_high), ceiling))
    running_ids = [str(item["ticket_id"]) for item in running]
    busy: List[Dict[str, Any]] = [item for item in running if not item.get("parked")]  # a parked ticket takes no place (0.37.0)
    start: List[Dict[str, Any]] = []
    held: List[Dict[str, Any]] = []
    seen = set()

    def hold(ticket_id: str, rule: str, why: str, after: Sequence[str]) -> None:
        held.append({"ticket_id": ticket_id, "rule": rule, "why": why, "after": list(after)})

    for facts in tickets:
        ticket_id = str(facts["ticket_id"])
        if ticket_id in running_ids or ticket_id in seen:
            continue  # rule 1, and a ticket named twice is decided once
        seen.add(ticket_id)
        if facts.get("parked"):  # a person parked it: never started on the Factory's own choice, and it takes no place
            hold(ticket_id, "parked", parked_words(facts["parked"], ticket_id), [])
            continue
        claimed = facts.get("claimed")
        if claimed:  # another worker is on it now: checked before the ceiling, so the reason given is the true one
            if claimed.get("lanes"):
                hold(ticket_id, "claimed", f"another worker is building its lane(s) {', '.join(claimed['lanes'])}, since {claimed.get('at')}; they count "
                     f"as at work until {claimed.get('lapses_at')}, or until their lanes are done", [])
            else:
                hold(ticket_id, "claimed", f"another worker was handed its {claimed.get('step')} step at {claimed.get('at')}; "
                     f"the claim lapses at {claimed.get('lapses_at')}, or when the ticket moves to a new stage; naming the ticket "
                     f"(/mach {ticket_id}) takes it over", [])
            continue
        if len(busy) >= ceiling:
            hold(ticket_id, "ceiling", f"all {ceiling} place(s) are in use", [str(item["ticket_id"]) for item in busy])
            continue
        waits = [str(name) for name in facts.get("waits_for") or []]
        if waits:
            idle = [name for name in waits if name in (facts.get("waits_parked") or [])]
            moving = [name for name in waits if name not in idle]
            why = "; ".join(filter(None, (f"it waits for {', '.join(waiting_parked(name) for name in idle)}" if idle else "",
                                          f"it waits for {listed(moving)} to be integrated" if moving else "")))
            hold(ticket_id, "dependency", why, waits)
            continue
        if is_line(facts):
            line = [item for item in busy if is_line(item)]
            if is_high(facts):
                high = [str(item["ticket_id"]) for item in line if is_high(item)]
                if len(high) >= ceiling_high:
                    known = "High" if facts.get("risk") == "High" else "not known, so it counts as High"
                    hold(ticket_id, "high-risk", f"its risk tier is {known}, and {listed(high)} already take(s) the {ceiling_high} place(s) for High-risk work", high)
                    continue
            overlap = overlapping(facts, line)
            if overlap:
                hold(ticket_id, "overlap", overlap[0], overlap[1])
                continue
        start.append({"ticket_id": ticket_id, "until": None if is_line(facts) else "build"})
        busy.append(facts)
    return {"start": start, "held": held, "running": running_ids}


def number(ticket_id: str) -> str:
    """A ticket as a person names it in a sentence: #17 for a numbered one, its ID otherwise."""
    return f"#{ticket_id}" if str(ticket_id).isdigit() else str(ticket_id)


def waiting_parked(ticket_id: str) -> str:
    return f"{number(ticket_id)}, parked"


def parked_words(record: Dict[str, Any], ticket_id: str) -> str:
    """Why a parked ticket is held, in one sentence: who parked it, when and why, and how it comes back."""
    by = " ".join(str(record.get("by") or "a person").split())[:80]
    when = str(record.get("at") or "")[:10]
    why = " ".join(str(record.get("why") or "").split())[:300]
    return (f"{by} parked it" + (f" on {when}" if when else "") + (f" ({why})" if why else "")
            + f"; it takes no place and starts only once a person names it (/mach {ticket_id}) or unparks it")


def overlapping(facts: Dict[str, Any], line: Sequence[Dict[str, Any]]):
    """Why this line ticket may not run beside the line tickets already busy, and which ones; or None."""
    if not line:
        return None
    others = [str(item["ticket_id"]) for item in line]
    if facts.get("files") is None:
        return f"its plan has no file touch map that could be read, so it runs on its own; {listed(others)} is in the line", others
    mine = set(facts["files"])
    for item in line:
        if item.get("files") is None:
            return f"{item['ticket_id']} has no file touch map that could be read, so it runs on its own", [str(item["ticket_id"])]
        common = sorted(mine & set(item["files"]))
        if common:
            return f"it shares files with {item['ticket_id']}: {listed(common)}", [str(item["ticket_id"])]
    return None


def simulate(tickets: Sequence[Dict[str, Any]], running: Sequence[Dict[str, Any]], ceiling: int, ceiling_high: int) -> Dict[str, Any]:
    """The order the tickets would start in, assuming every batch finishes (and is integrated) before the next.
    Advisory: a prepared ticket is scheduled again once its plan is known, and real work stops for people."""
    pending = [dict(item) for item in tickets]
    busy = list(running)
    batches: List[List[str]] = []
    while pending:
        decided = decide(pending, busy, ceiling, ceiling_high)
        names = [item["ticket_id"] for item in decided["start"]]
        if not names and not busy:
            break
        if names:
            batches.append(names)
        done = set(names) | {str(item["ticket_id"]) for item in busy}  # this batch, and whatever was running, finish
        pending = [dict(item, waits_for=[name for name in item.get("waits_for") or [] if name not in done]) for item in pending if item["ticket_id"] not in names]
        busy = []
    return {"batches": batches, "never": [item["ticket_id"] for item in pending]}


# ---------------------------------------------------------------- ceilings

def whole(value: Any, least: int) -> Optional[int]:
    return value if type(value) is int and value >= least else None


def ceilings(factory: Dict[str, Any], limit: Optional[int] = None, sequential: bool = False, by_person: bool = False) -> Dict[str, Any]:
    """The ceiling in force for one run. A lower --limit is taken; a higher one is clamped to the settings
    ceiling, unless a person raised it for this run (--by-person), and never above MAX_BY_PERSON."""
    factory = factory if isinstance(factory, dict) else {}
    settings = whole(factory.get("max_parallel"), 1) or DEFAULT_MAX_PARALLEL
    high = whole(factory.get("max_parallel_high"), 1) or DEFAULT_MAX_PARALLEL_HIGH
    if limit is not None and (type(limit) is not int or limit < 1):
        raise ScheduleError(f"--limit must be a whole number of at least 1, not {limit}.")
    if by_person and limit is None:
        raise ScheduleError("--by-person raises the limit given with --limit for this run; pass --limit too.")
    in_force, clamped_from, raised, note = settings, None, False, None
    if sequential:
        in_force = 1
        note = "--sequential: one ticket at a time."
    elif limit is not None and by_person:
        in_force = min(limit, MAX_BY_PERSON)
        raised = in_force > settings
        if limit > MAX_BY_PERSON:
            clamped_from = limit
            note = f"--limit {limit} is above the most a person may set for one run ({MAX_BY_PERSON}); {MAX_BY_PERSON} is in force."
        elif raised:
            note = f"A person raised the limit to {in_force} for this run, above the settings ceiling of {settings}."
    elif limit is not None:
        in_force = min(limit, settings)
        if limit > settings:
            clamped_from = limit
            note = f"--limit {limit} is above the settings ceiling of {settings}; {settings} is in force. Only a person can raise it, for one run."
    return {"settings": settings, "high": min(high, in_force), "high_settings": high, "in_force": in_force,
            "raised_by_person": raised, "clamped_from": clamped_from, "note": note}


# ---------------------------------------------------------------- facts

def build_station(sibling: Optional[Callable[[str], Path]], project: Optional[Path] = None) -> Any:
    """The build station, whichever way MACH is installed; None if absent. With the project, it is the intent station's
    native_station.station: the native program where the build station runs natively (build.py is then never loaded), else
    build.py's own functions. Without one (a caller that knows no project), build.py loaded as a module."""
    if sibling is None:
        return None
    try:
        script = sibling("build") / "scripts" / "build.py"
        rule = sibling("intent") / "scripts" / "native_station.py"
    except Exception:
        return None
    helper = native_rule(rule) if project is not None and rule.is_file() else None
    if helper is not None and helper.native(project, "build") is not None:
        return helper.station(project, script)  # the native program: build.py is not loaded
    if not script.is_file():
        return None
    key = str(script.resolve())
    if key not in _PARSERS:
        spec = importlib.util.spec_from_file_location("mach_build_station", script)
        module = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(module)
        _PARSERS[key] = module
    module = _PARSERS[key]
    return helper.station(project, script, load=lambda: module) if helper is not None else module


def native_rule(path: Path) -> Any:
    """The intent station's native_station.py: one copy per process, shared under its own name."""
    found = sys.modules.get("native_station")
    if found is None:
        spec = importlib.util.spec_from_file_location("native_station", path)
        found = importlib.util.module_from_spec(spec)
        sys.modules["native_station"] = found
        try:
            spec.loader.exec_module(found)
        except BaseException:
            sys.modules.pop("native_station", None)
            raise
    return found


def plan_parser(sibling: Optional[Callable[[str], Path]], project: Optional[Path] = None) -> Optional[Callable[[str], Any]]:
    """The build station's own parse_plan, whichever way MACH is installed and whichever station the project uses; None if absent."""
    return getattr(build_station(sibling, project), "parse_plan", None)


def lanes_held(cell_dir: Path, holder: Optional[str], limit: int, station: Any, claims: Any, own: Sequence[str] = ()) -> Optional[Dict[str, Any]]:
    """The one rule for lanes another worker holds, shared by `run.py next` (its claim check) and this schedule: a lane whose builder is
    at work (open, and handed out or at a build station step less than factory.claim_minutes ago, by the build station's own rule) and
    whose holder is not `holder` (any holder, when none is given) nor one of `own` (holders known to be this driver's own, such as an
    earlier execution of the same supervisor that is known to have ended). None when no such lane; else what anyone may be shown: which
    lanes, since when, until when; never the holder."""
    if station is None or not (Path(cell_dir) / "lanes").is_dir():
        return None
    mine = set(own) | ({holder} if holder else set())
    working = [lane for lane in station.lanes_at_work(Path(cell_dir), limit) if not mine or lane.get("holder") not in mine]
    if not working:
        return None
    lapses = [claims.lapses_at({"at": lane["last_step_at"]}, limit) for lane in working]
    return {"step": "build-lanes", "stage": "building", "at": min(str(lane.get("handed_at") or lane["last_step_at"]) for lane in working),
            "renewed_at": max(str(lane["last_step_at"]) for lane in working), "lapses_at": max(str(item) for item in lapses),
            "lanes": [lane["lane"] for lane in working]}


def claimed_warning(ticket_id: str, claimed: Dict[str, Any], claims: Any) -> str:
    """What a person is told first about a ticket they named that another worker has: the run takes it over when it starts it."""
    clock = getattr(claims, "clock", lambda value: value)
    if claimed.get("lanes"):
        return (f"Another worker's builders are building lane(s) {', '.join(claimed['lanes'])} of {ticket_id}, last at "
                f"{clock(claimed.get('renewed_at') or claimed.get('at'))}. This run takes them over when it starts {ticket_id}; they stop at their next step.")
    return (f"Another worker was handed the {claimed.get('step')} step of {ticket_id} at {clock(claimed.get('at'))} and may still be at work. "
            f"This run takes it over when it starts {ticket_id}; that worker is stopped at its next step.")


def plan_files(cell_dir: Path, parse_plan: Optional[Callable[[str], Any]]) -> Optional[List[str]]:
    """Every file the plan says it touches, or None when there is no plan or it names no file."""
    if parse_plan is None:
        return None
    try:
        text = (cell_dir / "plan.md").read_text(encoding="utf-8")
    except (OSError, UnicodeError):
        return None
    try:
        tasks, touch = parse_plan(text)
    except Exception:
        return None
    names = set(touch) | {name for task in tasks for name in task.get("files") or []}
    names = {name[2:] if name.startswith("./") else name for name in names if isinstance(name, str) and name}
    return sorted(names) or None


def parked_record(cell: Dict[str, Any]) -> Optional[Dict[str, Any]]:
    """A person's parking of the ticket (cell.json `parked`, as parking.py reads it), or None."""
    found = cell.get("parked") if isinstance(cell, dict) else None
    return found if isinstance(found, dict) and found.get("at") else None


def is_parked(root: Path, ticket_id: str) -> bool:
    cell = load_json(root / ".factory" / "worktrees" / ticket_id / "cell.json")
    return parked_record(cell if isinstance(cell, dict) else {}) is not None


def ticket_facts(root: Path, ticket_id: str, parse_plan: Optional[Callable[[str], Any]], waits_for: Sequence[str] = ()) -> Dict[str, Any]:
    cell_dir = root / ".factory" / "worktrees" / ticket_id
    cell = load_json(cell_dir / "cell.json")
    cell = cell if isinstance(cell, dict) else {}
    stage = cell.get("stage") if isinstance(cell.get("stage"), str) else None
    phase = "prepare" if stage in PREPARE_STAGES else "line"
    parked = parked_record(cell)
    facts = {"ticket_id": ticket_id, "stage": stage, "risk": cell.get("risk") if cell.get("risk") in RISKS else None,
             "files": plan_files(cell_dir, parse_plan) if phase == "line" and not parked else None, "waits_for": list(waits_for), "phase": phase}
    if parked:
        facts["parked"] = {key: parked.get(key) for key in ("by", "at", "why")}
    parked_deps = [str(name) for name in waits_for if isinstance(name, str) and SAFE_NAME_RE.match(name) and is_parked(root, name)]
    if parked_deps:
        facts["waits_parked"] = parked_deps
    return facts


def dependencies(root: Path, factory: Optional[Callable[[], Any]]) -> Dict[str, List[str]]:
    """For each ticket the intake ledger knows: the tickets (or, with no ticket yet, the slices) it waits for.
    Read with Factory.plan, which reads only; with no ledger there is nothing to read and nothing is created."""
    if factory is None or not (root / ".factory" / "intake" / "ledger.json").is_file():
        return {}
    plan = factory().plan(record=False)
    ticket_of = {row["slice_id"]: row.get("ticket_id") for row in plan["slices"]}
    waits: Dict[str, List[str]] = {}
    for row in plan["slices"]:
        if row.get("state") in ("superseded", "completed") or not row.get("ticket_id"):
            continue
        waits[row["ticket_id"]] = [ticket_of.get(dep.get("slice_id")) or dep.get("slice_id") or dep.get("name") for dep in row.get("depends_on") or []
                                   if not dep.get("integrated")]
    return waits


# ---------------------------------------------------------------- the command

def main(args: Any, project: Path, *, config: Dict[str, Any], sibling: Optional[Callable[[str], Path]] = None,
         factory: Optional[Callable[[], Any]] = None, workflow: str = "mach:belt", supervised: Optional[str] = None,
         resolved: Optional[Dict[str, str]] = None, beside: Sequence[str] = (), claims: Any = None,
         gone: Optional[Callable[[str], Sequence[str]]] = None, person: bool = False) -> Dict[str, Any]:
    """The schedule for the tickets in `args` (ticket_ids, running, limit, sequential, by_person, dry_run).

    run.py resolves bare numbers first and passes what was typed for each resolved ticket in `resolved`, and the
    supervised execution this runs inside, if any, in `supervised`. `beside` names the tickets of the supervisor's
    other live executions: they take no place here (the supervisor keeps its own ceiling), but the High-risk and
    file-overlap rules count them, and one whose plan is not written yet holds a ticket in the line, because its
    files are not known. `claims` is the shared claim helper (claim.py): a pending ticket with a fresh claim by a
    holder other than `args.holder` (any fresh claim, with no holder) is held, unless `gone(ticket)` names that holder:
    a Factory execution that is known to have stopped (its session ended, or its process is gone) holds nothing.
    `person`: a person named these tickets (run.py schedule with no supervised execution). Then a claimed ticket, and one waiting
    for a dependency, is not held: it starts, with the reason as a warning. Returns the report; prints and writes nothing."""
    if args.by_person and supervised:
        raise ScheduleError(f"--by-person is a person's word, and this runs inside a supervised Factory execution (for {supervised}); the settings ceiling applies.")
    factory_section = config.get("factory") if isinstance(config.get("factory"), dict) else {}
    ceiling = ceilings(factory_section, args.limit, args.sequential, args.by_person)
    tickets = list(dict.fromkeys(args.ticket_ids))
    running = list(dict.fromkeys(args.running or []))
    parse = plan_parser(sibling, project)
    waits = dependencies(project, factory)
    facts = [ticket_facts(project, name, parse, waits.get(name, [])) for name in tickets]
    if claims is not None:
        limit, mine = claims.minutes(config), getattr(args, "holder", None)
        station = build_station(sibling, project)
        for item in facts:
            if item["ticket_id"] in running:
                continue
            cell_dir = project / ".factory" / "worktrees" / item["ticket_id"]
            held = claims.current(cell_dir, limit)
            if held and gone is not None and held["holder"] in set(gone(item["ticket_id"])):
                held = None  # its holder was an execution that has stopped: nobody holds the ticket
            if held and held["holder"] != mine:
                item["claimed"] = claims.public(held, limit)
            else:
                # Live lanes count as held whatever claim.json says, exactly as run.py next decides it (the same rule, lanes_held).
                lanes = lanes_held(cell_dir, mine, limit, station, claims)
                if lanes:
                    item["claimed"] = lanes
            if item.get("claimed") and person:
                item.setdefault("warnings", []).append(claimed_warning(item["ticket_id"], item.pop("claimed"), claims))
    if person:
        # A person named these tickets, which unparks a parked one (run.py's fresh_rounds, before this): it is never held as parked here.
        for item in facts:
            record = item.pop("parked", None)
            if record:
                item.setdefault("warnings", []).append(f"{item['ticket_id']} is parked ({parked_words(record, item['ticket_id'])}); naming it in this "
                                                       "run unparks it.")
    if person:
        # A dependency in this same run orders the person's tickets (it starts first, and this one when it finishes); one that is not
        # in this run, or has finished in it without being merged, never holds the ticket: it starts, with a warning.
        here = set(tickets) | set(running)
        for item in facts:
            unmerged = [str(name) for name in item.get("waits_for") or []]
            outside = [name for name in unmerged if name not in here]
            if outside:
                shown = [waiting_parked(name) if name in (item.get("waits_parked") or []) else name for name in outside]
                item.setdefault("warnings", []).append(f"{item['ticket_id']} depends on {listed(shown)}, which {'is' if len(outside) == 1 else 'are'} "
                                                       "not merged yet: its build may fail or need that work until then.")
                item["waits_for"] = [name for name in unmerged if name in here]
    busy = [ticket_facts(project, name, parse, waits.get(name, [])) for name in running]
    peers = [dict(ticket_facts(project, name, parse), waits_for=[]) for name in dict.fromkeys(beside) if name not in tickets and name not in running]
    peers = [dict(item, phase="line", files=None) if item["phase"] == "prepare" else item for item in peers]  # no plan yet: files not known
    decided = decide(facts, busy + peers, ceiling["in_force"] + len([item for item in peers if not item.get("parked")]), ceiling["high"])
    decided["running"] = [name for name in decided["running"] if name in running]
    given = {ticket: typed for typed, ticket in (resolved or {}).items()}
    said = {item["ticket_id"]: item["warnings"] for item in facts if item.get("warnings")}
    for item in decided["start"] + decided["held"]:
        if item["ticket_id"] in given:
            item["given"] = given[item["ticket_id"]]
        if item["ticket_id"] in said:
            item["warnings"] = said[item["ticket_id"]]
    skipped = [name for name in tickets if name in running]
    # The advisory order leaves claims out: a claim lapses or ends with its stage, and the simulation assumes work finishes.
    simulated = simulate([dict(item, claimed=None) for item in facts if item["ticket_id"] not in running], busy, ceiling["in_force"], ceiling["high"])
    workflow_args: Dict[str, Any] = {"tickets": [name for name in tickets if name not in decided["running"]]}
    if person:
        workflow_args["named"] = True  # the belt's first next for each ticket says a person named it (--by-person)
    if args.sequential:
        workflow_args["sequential"] = True
    elif args.limit is not None:
        workflow_args["limit"] = args.limit
        if args.by_person:
            workflow_args["by_person"] = True
    return {
        **({"warnings": [line for lines in said.values() for line in lines]} if said else {}),
        "ceiling": ceiling,
        "tickets": [{key: item[key] for key in ("ticket_id", "stage", "phase", "risk", "files", "waits_for")} for item in facts],
        "start": decided["start"], "held": decided["held"], "running": decided["running"], "skipped_as_running": skipped,
        "batches": simulated["batches"], "never_starts": simulated["never"],
        "batches_note": "Advisory: the order if each batch finished and was integrated before the next. A prepared ticket is scheduled again once its plan is known.",
        "beside": [item["ticket_id"] for item in peers], "dependencies_known": (project / ".factory" / "intake" / "ledger.json").is_file(),
        "workflow": workflow, "workflow_args": workflow_args, "dry_run": bool(args.dry_run), "started": False,
    }
