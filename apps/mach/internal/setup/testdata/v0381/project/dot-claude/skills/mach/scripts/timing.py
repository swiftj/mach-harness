#!/usr/bin/env python3
"""Where a ticket's time went, from its own records (MACH 0.36.0): what `/mach decide` and `run.py status` show for a ticket that
is building or built.

    facts(cellroot) -> {"tests": {...} | None, "estimate": str | None, "struggling": [...], "elapsed_seconds", "waiting_seconds",
                        "lanes_waiting": str | None, "lines": [a few plain sentences]}

`lanes_waiting` (0.38.0) is the build station's sentence on lanes that wait for a builder's place (build.json's lanes.waiting).

The tests' time comes from build.json (`whole_suite`, `test_time`, `estimate`, each task's `attempts`), else from build-report.json's
`timing`. Waiting is every gap of more than GAP_SECONDS between two records in the ticket's lifecycle.jsonl: nothing was recorded
then, so a person does not read a long elapsed time as that much building. It is data: nothing here recommends anything.

Standard library only.
"""

import json
from datetime import datetime, timezone
from pathlib import Path
from typing import Any, Dict, List, Optional

GAP_SECONDS = 600
STRUGGLING_AT = 3  # refused green or done tries of one task (the build station's own threshold)
MAX_STRUGGLING = 5


def load(path: Path) -> Dict[str, Any]:
    try:
        data = json.loads(path.read_text(encoding="utf-8"))
    except (OSError, ValueError):
        return {}
    return data if isinstance(data, dict) else {}


def number(value: Any) -> Optional[float]:
    return float(value) if isinstance(value, (int, float)) and not isinstance(value, bool) and value >= 0 else None


def span(seconds: Optional[float]) -> str:
    """A length of time as a person reads it: 45 s, 6 min 52 s, 2 h 15 min, 1 d 3 h."""
    if seconds is None:
        return "not recorded"
    whole = int(round(seconds))
    if whole < 60:
        return f"{whole} s"
    minutes, secs = divmod(whole, 60)
    if minutes < 60:
        return f"{minutes} min" + (f" {secs} s" if secs and minutes < 10 else "")
    hours, minutes = divmod(minutes, 60)
    if hours < 24:
        return f"{hours} h" + (f" {minutes} min" if minutes else "")
    days, hours = divmod(hours, 24)
    return f"{days} d" + (f" {hours} h" if hours else "")


def parse(value: Any) -> Optional[datetime]:
    if not isinstance(value, str) or not value:
        return None
    try:
        moment = datetime.fromisoformat(value.replace("Z", "+00:00"))
    except ValueError:
        return None
    return moment if moment.tzinfo else moment.replace(tzinfo=timezone.utc)


def moments(cellroot: Path) -> List[datetime]:
    found = []
    try:
        lines = (Path(cellroot) / "lifecycle.jsonl").read_text(encoding="utf-8", errors="replace").splitlines()
    except OSError:
        return []
    for line in lines:
        try:
            record = json.loads(line)
        except ValueError:
            continue
        moment = parse(record.get("at")) if isinstance(record, dict) else None
        if moment:
            found.append(moment)
    return sorted(found)


def waiting(cellroot: Path) -> Dict[str, Any]:
    """Elapsed time from the first record to the last, and how much of it was gaps of more than GAP_SECONDS with no record."""
    found = moments(cellroot)
    if len(found) < 2:
        return {"elapsed_seconds": None, "waiting_seconds": None, "gaps": 0}
    gaps = [(later - earlier).total_seconds() for earlier, later in zip(found, found[1:])]
    long = [gap for gap in gaps if gap > GAP_SECONDS]
    return {"elapsed_seconds": (found[-1] - found[0]).total_seconds(), "waiting_seconds": sum(long), "gaps": len(long)}


def waiting_words(found: Dict[str, Any]) -> Optional[str]:
    if found.get("elapsed_seconds") is None:
        return None
    if not found.get("waiting_seconds"):
        return f"Elapsed {span(found['elapsed_seconds'])}, with no gap of more than 10 minutes between records."
    return (f"Elapsed {span(found['elapsed_seconds'])}, of which {span(found['waiting_seconds'])} was waiting: "
            f"{found['gaps']} gap{'s' if found['gaps'] != 1 else ''} of more than 10 minutes with nothing recorded.")


def tests(build: Dict[str, Any], report: Dict[str, Any]) -> Optional[Dict[str, Any]]:
    whole = build.get("whole_suite") if isinstance(build.get("whole_suite"), dict) else {}
    focused = build.get("test_time") if isinstance(build.get("test_time"), dict) else {}
    timing = report.get("timing") if isinstance(report.get("timing"), dict) else {}
    found = {
        "whole_runs": whole.get("runs") if type(whole.get("runs")) is int else timing.get("whole_suite_runs") if type(timing.get("whole_suite_runs")) is int else None,
        "whole_seconds": number(whole.get("seconds_total")) if number(whole.get("seconds_total")) is not None else number(timing.get("whole_suite_seconds")),
        "focused_runs": focused.get("focused_runs") if type(focused.get("focused_runs")) is int else timing.get("focused_runs") if type(timing.get("focused_runs")) is int else None,
        "focused_seconds": number(focused.get("focused_seconds")) if number(focused.get("focused_seconds")) is not None else number(timing.get("focused_seconds")),
        "last_whole_seconds": number(whole.get("last_seconds")),
        "limit_seconds": number(whole.get("limit_seconds")),
    }
    return found if any(value is not None for value in found.values()) else None


def tests_words(found: Optional[Dict[str, Any]]) -> Optional[str]:
    if not found:
        return None
    parts = []
    if found.get("whole_runs") is not None or found.get("whole_seconds") is not None:
        runs = found.get("whole_runs")
        parts.append(f"{runs if runs is not None else 'some'} whole-suite run{'s' if runs != 1 else ''}, {span(found.get('whole_seconds'))}")
    if found.get("focused_runs") is not None or found.get("focused_seconds") is not None:
        runs = found.get("focused_runs")
        parts.append(f"{runs if runs is not None else 'some'} focused run{'s' if runs != 1 else ''}, {span(found.get('focused_seconds'))}")
    if not parts:
        return None
    return "Time on tests so far: " + "; ".join(parts) + "."


def struggling(build: Dict[str, Any], report: Dict[str, Any]) -> List[Dict[str, Any]]:
    found = []
    for task in build.get("tasks") if isinstance(build.get("tasks"), list) else []:
        attempts = task.get("attempts") if isinstance(task, dict) and isinstance(task.get("attempts"), dict) else None
        tries = attempts.get("green_failed") if attempts else None
        if type(tries) is int and tries >= STRUGGLING_AT and isinstance(task.get("id"), str):
            found.append({"task": task["id"][:20], "tries": tries, "seconds": number(attempts.get("seconds"))})
    if not found:
        named = (report.get("timing") or {}).get("struggling") if isinstance(report.get("timing"), dict) else None
        found = [{"task": str(item)[:20], "tries": None, "seconds": None} for item in named or [] if isinstance(item, str)]
    return found[:MAX_STRUGGLING]


def struggling_words(found: List[Dict[str, Any]]) -> Optional[str]:
    if not found:
        return None
    each = "; ".join(item["task"] + (f", {item['tries']} refused tries" if item.get("tries") is not None else "")
                     + (f" over {span(item['seconds'])}" if item.get("seconds") is not None else "") for item in found)
    return (f"Struggling: {each}. The plan can be sent back to be planned again (replan), or a person can look at "
            f"{'it' if len(found) == 1 else 'them'}.")


def lanes_waiting(build: Dict[str, Any]) -> Optional[str]:
    """The build station's one sentence on why a ticket's lanes wait (build.json's lanes.waiting), or None when none waits."""
    record = build.get("lanes") if isinstance(build.get("lanes"), dict) else {}
    waiting = record.get("waiting") if isinstance(record.get("waiting"), dict) and record.get("state") == "open" else None
    said = " ".join(str((waiting or {}).get("why") or "").split())[:400]
    return said or None


def facts(cellroot: Path) -> Dict[str, Any]:
    cellroot = Path(cellroot)
    build = load(cellroot / "build.json")
    report = load(cellroot / "build-report.json")
    tested = tests(build, report)
    estimate = build.get("estimate") if isinstance(build.get("estimate"), dict) else {}
    says = " ".join(str(estimate.get("says") or "").split())[:400] or None
    hard = struggling(build, report)
    gaps = waiting(cellroot)
    lanes = lanes_waiting(build)
    lines = [line for line in (lanes, tests_words(tested), says, struggling_words(hard), waiting_words(gaps)) if line]
    return {"tests": tested, "estimate": says, "struggling": hard, "elapsed_seconds": gaps["elapsed_seconds"],
            "waiting_seconds": gaps["waiting_seconds"], "lanes_waiting": lanes, "lines": lines}
