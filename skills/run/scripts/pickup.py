#!/usr/bin/env python3
"""Picking work up again after an agent ends on something that is not about the work (MACH 0.36.0).

A builder, verifier or reviewer agent can end because the API or the network could not be reached, because the API answered
that it was rate-limited, overloaded or failing, or because the agent was cut off. Nothing in the ticket's work is wrong then,
and its records still say where it was. So the same step is started again, without asking a person and without counting
against the ticket's attempts or rounds: up to TRIES times, after WAITS seconds (1, 5 and 15 minutes). After the last try the
ticket stops and says plainly that it stopped, why, when, and that it waits for a person; "Carry on" lifts the stop.

Three places start agents, and each sees something different, so each recognises such an ending its own way:

    the supervisor   the run's own stream and error output (executor.outcome): classify() on the API error words, and how
                     the process ended ("killed" or "interrupted" by something outside MACH is a cut-off). It keeps its count in
                     the intake ledger beside the attempt count, and parks the ticket after the last try.
    the belt         agent() answers null when its agent died on an API error after the runtime's own retries (or was skipped):
                     that is all a workflow script can see, so a worker that ends with no answer is such an ending ("no-answer").
    the conversation the error the Agent tool reported, which the run skill sorts into one of CODES.

The belt and the conversation record each ending here, with `run.py interrupted`, and wait with `run.py interrupted --wait`.
This module writes one file per ticket, .factory/local/interrupted/<ticket>.json, which only it writes. Each try is recorded
as it happened, with its time, its code and who saw it; nothing is recorded that did not happen.

Standard library only.
"""

import json
import os
import re
import time
from datetime import datetime, timedelta, timezone
from pathlib import Path
from typing import Any, Callable, Dict, List, Optional

TRIES = 3
WAITS = (60, 300, 900)  # before the first, second and third start again
WAIT_AT_MOST = 110  # one `--wait` call waits no longer than this, inside a shell command's usual limit
FOLDER = Path(".factory") / "local" / "interrupted"
TICKET_RE = re.compile(r"^[A-Za-z0-9][A-Za-z0-9_-]*(?:\.[A-Za-z0-9_-]+)*$")
STEP_RE = re.compile(r"^[a-z][a-z-]{1,30}$")
BY = ("conversation", "belt", "factory")

# What each ending was, as the end of the sentence "the <step> step ended because ...".
CODES = {
    "network": "the API or the network could not be reached",
    "rate-limit": "the API answered that too many requests were being made (a rate limit)",
    "overloaded": "the API answered that it was overloaded",
    "server-error": "the API answered with a server error",
    "cut-off": "its agent was cut off before it finished",
    "no-answer": "its agent ended without an answer, which is how an agent that could not reach the API ends in the belt",
}

# Words in Claude Code's or the API's error output, searched case-insensitively. Credits, billing and quota are about the
# account, not a passing failure, so they are never counted here (models.py steps a model down for those).
PATTERNS = (
    ("network", re.compile(r"ENOTFOUND|EAI_AGAIN|ECONNREFUSED|ECONNRESET|ETIMEDOUT|EHOSTUNREACH|ENETUNREACH|EPIPE|getaddrinfo|socket hang up"
                           r"|fetch failed|connection error|network error|unable to connect|could not connect|request timed out|connect timeout", re.I)),
    ("overloaded", re.compile(r"\b529\b|overloaded", re.I)),
    ("rate-limit", re.compile(r"\b429\b|rate[_ ]limit|too many requests", re.I)),
    ("server-error", re.compile(r"API Error: 5\d\d|\bapi_error\b|internal server error|service unavailable|bad gateway|gateway timeout", re.I)),
)
ACCOUNT = re.compile(r"credit balance|out of credits|insufficient (credits|balance|funds)|usage limit|quota|billing", re.I)


def classify(text: Any) -> Optional[str]:
    """The code for an error's words when they say the ending was not about the work; None otherwise."""
    words = str(text or "")
    if not words.strip() or ACCOUNT.search(words):
        return None
    for code, pattern in PATTERNS:
        if pattern.search(words):
            return code
    return None


def now() -> datetime:
    return datetime.now(timezone.utc)


def stamp(moment: datetime) -> str:
    return moment.astimezone(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")


def parse(value: Any) -> Optional[datetime]:
    try:
        moment = datetime.fromisoformat(str(value).replace("Z", "+00:00"))
    except ValueError:
        return None
    return moment if moment.tzinfo else moment.replace(tzinfo=timezone.utc)


def clock(value: Any, moment: Optional[datetime] = None) -> str:
    """A recorded time as a person reads it: 14:02 UTC today, else with its date."""
    at = parse(value)
    if at is None:
        return "an unrecorded time"
    today = (moment or now()).astimezone(timezone.utc).date()
    return at.strftime("%H:%M UTC" if at.date() == today else "%Y-%m-%d %H:%M UTC")


def wait_words(seconds: int) -> str:
    minutes = max(int(round(seconds / 60.0)), 1)
    return f"{minutes} minute{'s' if minutes != 1 else ''}"


def path(root: Path, ticket: str) -> Path:
    return Path(root) / FOLDER / f"{ticket}.json"


def load(root: Path, ticket: str) -> Dict[str, Any]:
    try:
        data = json.loads(path(root, ticket).read_text(encoding="utf-8"))
    except (OSError, ValueError):
        return {}
    return data if isinstance(data, dict) else {}


def save(root: Path, ticket: str, data: Dict[str, Any]) -> None:
    target = path(root, ticket)
    target.parent.mkdir(parents=True, exist_ok=True)
    temporary = target.with_name(f"{target.name}.{os.getpid()}.tmp")
    temporary.write_text(json.dumps(data, indent=2, ensure_ascii=False) + "\n", encoding="utf-8")
    os.replace(str(temporary), str(target))


def where(root: Path, ticket: str) -> str:
    """Where the ticket's records say it is: its stage, how many build tasks are done, and its revision. A try counts against the
    same place only; once the work moves on (a task done, a new stage), the count starts again."""
    cellroot = Path(root) / ".factory" / "worktrees" / ticket
    try:
        cell = json.loads((cellroot / "cell.json").read_text(encoding="utf-8"))
    except (OSError, ValueError):
        cell = {}
    try:
        build = json.loads((cellroot / "build.json").read_text(encoding="utf-8"))
    except (OSError, ValueError):
        build = {}
    cell = cell if isinstance(cell, dict) else {}
    build = build if isinstance(build, dict) else {}
    tasks = build.get("tasks") if isinstance(build.get("tasks"), list) else []
    done = sum(1 for task in tasks if isinstance(task, dict) and task.get("status") == "done")
    loop = build.get("loop") if type(build.get("loop")) is int else 0
    return f"{cell.get('stage') or 'none'}|{done}|{loop}"


def said_stopped(ticket: str, step: str, why: str, at: Any, run_skill: str = "/mach", moment: Optional[datetime] = None) -> str:
    return (f"{ticket} stopped at {clock(at, moment)}: the {step} step ended because {CODES.get(why, CODES['no-answer'])}. That is not about "
            f"the work, and MACH had already started the same step again {TRIES} times, after 1, 5 and 15 minutes. Nothing done so far is "
            f"lost. It waits for a person: {run_skill} decide {ticket}, where Carry on starts the same step again.")


def record(root: Path, ticket: str, step: str, why: str, by: str = "conversation", moment: Optional[datetime] = None,
           run_skill: str = "/mach") -> Dict[str, Any]:
    """Record one ending that was not about the work, and say what happens now: start again after a wait, or stop for a person."""
    if not TICKET_RE.match(ticket or ""):
        raise ValueError(f"'{ticket}' is not a usable ticket ID.")
    if not STEP_RE.match(step or ""):
        raise ValueError(f"'{step}' is not a step name such as build or verify.")
    if why not in CODES:
        raise ValueError(f"--why is one of {', '.join(CODES)}.")
    if by not in BY:
        raise ValueError(f"--by is one of {', '.join(BY)}.")
    moment = moment or now()
    data = load(root, ticket)
    here = where(root, ticket)
    if data.get("where") != here or data.get("step") != step:
        data = {"ticket": ticket, "carried_on": data.get("carried_on") or []}  # the work moved on: the count starts again
    tries: List[Dict[str, Any]] = [item for item in data.get("tries") or [] if isinstance(item, dict)]
    tries.append({"at": stamp(moment), "why": why, "by": by})
    data.update({"ticket": ticket, "step": step, "where": here, "tries": tries})
    count = len(tries)
    if count <= TRIES:
        wait = WAITS[count - 1]
        data.update({"retry_at": stamp(moment + timedelta(seconds=wait)), "stopped": None})
        save(root, ticket, data)
        return {"ticket_id": ticket, "retry": True, "stopped": False, "try": count, "of": TRIES, "wait_seconds": wait,
                "retry_at": data["retry_at"], "why": why,
                "said": (f"The {step} step of {ticket} ended at {clock(stamp(moment), moment)} because {CODES[why]}. That is not about the work, "
                         f"so MACH starts the same step again in {wait_words(wait)} (start {count} of {TRIES}); nothing done so far is lost, "
                         "and no attempt or round is used.")}
    data.update({"retry_at": None, "stopped": {"at": stamp(moment), "why": why, "step": step}})
    save(root, ticket, data)
    return {"ticket_id": ticket, "retry": False, "stopped": True, "try": count, "of": TRIES, "why": why,
            "said": said_stopped(ticket, step, why, data["stopped"]["at"], run_skill, moment)}


def wait(root: Path, ticket: str, most: int = WAIT_AT_MOST, sleep: Callable[[float], None] = time.sleep,
         clock_now: Callable[[], datetime] = now) -> Dict[str, Any]:
    """Wait until the recorded time to start again, at most `most` seconds in one call. `ready` once the time has come."""
    data = load(root, ticket)
    due = parse(data.get("retry_at"))
    if due is None:
        return {"ticket_id": ticket, "ready": True, "seconds_left": 0}
    left = (due - clock_now()).total_seconds()
    if left > 0:
        sleep(min(left, float(most)))
        left = (due - clock_now()).total_seconds()
    return {"ticket_id": ticket, "ready": left <= 0, "seconds_left": max(int(left + 0.999), 0)}


def stopped(root: Path, ticket: str) -> Optional[Dict[str, Any]]:
    """The stop after the last try, while the ticket is still where it stopped; None otherwise."""
    data = load(root, ticket)
    stop = data.get("stopped")
    if not isinstance(stop, dict) or data.get("where") != where(root, ticket):
        return None
    return {**stop, "tries": len(data.get("tries") or [])}


def carry_on(root: Path, ticket: str, by: str, moment: Optional[datetime] = None) -> bool:
    """A person said to carry on: the stop is lifted and the count starts again. True when there was a stop or a count to clear."""
    data = load(root, ticket)
    if not data.get("tries") and not data.get("stopped"):
        return False
    moment = moment or now()
    carried = [item for item in data.get("carried_on") or [] if isinstance(item, dict)][-9:]
    carried.append({"by": " ".join(str(by or "a person").split())[:80], "at": stamp(moment), "after": data.get("stopped")})
    save(root, ticket, {"ticket": ticket, "carried_on": carried})
    return True
