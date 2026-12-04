#!/usr/bin/env python3
"""Which model each tier uses on this machine, and what MACH does when a model cannot be used.

This is the one place for the tiers, their default models and the order MACH steps down in. Everything else asks here:
run.py (each step's `model`, review seats), the doctor (which models this account can use), the supervisor (a run that
died because its model was refused) and a conversation that started a sub-agent on another model (`run.py model-used`).

The project's choice stays in .factory/config.json under `models` and is never rewritten. What this machine has found
out is kept beside it, machine-local, in .factory/local/models.json:

    {"checked": {"at": <time>, "models": {"fable": {"usable": false, "code": "limit", "why": "..."}, ...}},
     "unusable": {"fable": {"code": "limit", "why": "...", "since": <time>, "until": <time>, "found_by": "..."}},
     "changes": [{"at": <time>, "tier": "planning", "asked": "fable", "used": "opus", "why": "...", "where": "..."}]}

A model in `unusable` is skipped until its `until` passes, so later runs do not rediscover it; after that it is tried
again. Each entry says what found it out: the doctor's check, an execution, or a conversation. Nothing here is guessed:
a model is marked only when it was asked and refused, and `changes` lists only substitutions that were made.

Standard library only; Python 3.8.
"""

import json
import os
import re
import subprocess
from concurrent.futures import ThreadPoolExecutor
from datetime import datetime, timedelta, timezone
from pathlib import Path
from typing import Any, Callable, Dict, List, Optional, Sequence, Tuple

TIERS = ("planning", "contracts", "build", "utility")
DEFAULTS = {"planning": "fable", "contracts": "opus", "build": "opus", "utility": "haiku"}
# The builder and its lane builders read `models.build` (Opus since 0.38.0). The verifier, the readiness audit and the Low and
# Medium review seats read it too before 0.38.0; they keep their own model, set with models.verify, models.audit and
# models.review, so moving the builder to Opus changes no other agent.
ROLE_DEFAULTS = {"verify": "sonnet", "audit": "sonnet", "review": "sonnet"}
# What the doctor says when a project still sets models.build to Sonnet (an existing .factory/config.json is never rewritten).
EARLIER_BUILD_DEFAULT = "sonnet"
# Strongest first. A model that cannot be used gives way to the next one down that can.
LADDER = ("fable", "opus", "sonnet", "haiku")
STATE = Path(".factory") / "local" / "models.json"
CHANGES_KEPT = 50
# How long a refusal is remembered before the model is tried again. Credits and limits come back; a model this account
# cannot use at all does not soon; an overloaded model usually answers again within the hour.
REMEMBER_HOURS = {"limit": 6, "not-found": 24 * 7, "overloaded": 1}
# How long the doctor's check counts as known before it asks the models again by itself.
CHECK_DAYS = 7
PROBE_PROMPT = "Reply with the single word OK."
PROBE_TIMEOUT = 60

# Words in Claude Code's or the API's error that say why a model could not be used. Searched case-insensitively; only the
# reason code and a fixed sentence are kept, never the error text itself.
REFUSALS = (
    ("not-found", re.compile(r"not_found_error|model[^\n]{0,80}?(not found|does not exist|is not available|not available|unavailable|not supported)"
                             r"|invalid model|unknown model|do(es)? not have access to (this |the )?model|no access to (this |the )?model", re.I)),
    ("limit", re.compile(r"\b429\b|rate[_ ]limit|credit balance|out of credits|insufficient (credits|balance|funds)|usage limit|quota|billing", re.I)),
    ("overloaded", re.compile(r"\b529\b|overloaded", re.I)),
)
WHY = {
    "limit": "this account's credits or usage limit for it ran out (the API answered 429 or said so)",
    "not-found": "this account cannot use it (the API said the model was not found or is not available)",
    "overloaded": "it stayed overloaded after Claude Code's own retries",
}


def now() -> datetime:
    return datetime.now(timezone.utc)


def stamp(moment: Optional[datetime] = None) -> str:
    return (moment or now()).strftime("%Y-%m-%dT%H:%M:%SZ")


def parse(value: Any) -> Optional[datetime]:
    try:
        return datetime.strptime(str(value), "%Y-%m-%dT%H:%M:%SZ").replace(tzinfo=timezone.utc)
    except ValueError:
        return None


# ---- names ----


def family(model: Any) -> Optional[str]:
    """The ladder name a configured model belongs to: 'fable' for 'fable', 'claude-fable-5' or 'Fable'; None when it names
    none of them (a model MACH does not know the place of)."""
    text = str(model or "").lower()
    for name in LADDER:
        if re.search(rf"(^|[^a-z]){name}([^a-z]|$)", text):
            return name
    return None


def configured(config: Any, tier: str) -> str:
    """The project's model for a tier: .factory/config.json's `models`, else the default."""
    models = config.get("models") if isinstance(config, dict) else None
    value = models.get(tier) if isinstance(models, dict) else None
    return value if isinstance(value, str) and value.strip() else DEFAULTS[tier]


def for_role(config: Any, role: str) -> str:
    """The model of an agent that is not a tier's (ROLE_DEFAULTS): .factory/config.json's `models.<role>`, else its own default."""
    models = config.get("models") if isinstance(config, dict) else None
    value = models.get(role) if isinstance(models, dict) else None
    return value if isinstance(value, str) and value.strip() else ROLE_DEFAULTS[role]


def named_in(text: str) -> Optional[str]:
    """The one ladder model an error names, or None when it names none or several."""
    found = {name for name in LADDER if re.search(rf"(^|[^a-z]){name}([^a-z]|$)", text.lower())}
    return found.pop() if len(found) == 1 else None


def classify(text: Any) -> Optional[Tuple[str, str]]:
    """(code, why) when the text says a model was refused or is not available; None otherwise."""
    words = str(text or "")
    for code, pattern in REFUSALS:
        if pattern.search(words):
            return code, WHY[code]
    return None


# ---- this machine's record ----


def load(root: Path) -> Dict[str, Any]:
    try:
        data = json.loads((Path(root) / STATE).read_text(encoding="utf-8"))
    except (OSError, ValueError):
        data = {}
    data = data if isinstance(data, dict) else {}
    for key, empty in (("unusable", {}), ("changes", [])):
        if not isinstance(data.get(key), type(empty)):
            data[key] = empty
    return data


def save(root: Path, data: Dict[str, Any]) -> None:
    path = Path(root) / STATE
    path.parent.mkdir(parents=True, exist_ok=True)
    data["changes"] = list(data.get("changes") or [])[-CHANGES_KEPT:]
    temporary = path.with_name(f"{path.name}.{os.getpid()}.tmp")
    temporary.write_text(json.dumps(data, indent=2, sort_keys=True) + "\n", encoding="utf-8")
    os.replace(str(temporary), str(path))


def unusable(root: Path, moment: Optional[datetime] = None, data: Optional[Dict[str, Any]] = None) -> Dict[str, Dict[str, Any]]:
    """The models this machine has found it cannot use and has not yet tried again, by ladder name."""
    moment = moment or now()
    found = {}
    for name, entry in (data or load(root))["unusable"].items():
        until = parse((entry or {}).get("until")) if isinstance(entry, dict) else None
        if name in LADDER and until is not None and until > moment:
            found[name] = entry
    return found


def remember(root: Path, model: str, code: str, why: str, found_by: str, data: Optional[Dict[str, Any]] = None,
             hours: Optional[float] = None) -> Optional[Dict[str, Any]]:
    """Mark a model as not usable here for a bounded time. Returns the entry, or None for a model not on the ladder.
    With `data` it is changed in place and not saved."""
    name = family(model)
    if name is None:
        return None
    own = data is None
    data = load(root) if own else data
    moment = now()
    entry = {"code": code, "why": why, "since": stamp(moment), "until": stamp(moment + timedelta(hours=hours or REMEMBER_HOURS.get(code, 6))),
             "found_by": found_by}
    data["unusable"][name] = entry
    if own:
        save(root, data)
    return entry


def forget(root: Path, model: str, data: Optional[Dict[str, Any]] = None) -> bool:
    name = family(model)
    own = data is None
    data = load(root) if own else data
    if name not in data["unusable"]:
        return False
    data["unusable"].pop(name)
    if own:
        save(root, data)
    return True


def record_change(root: Path, tier: Optional[str], asked: str, used: str, why: str, where: str, data: Optional[Dict[str, Any]] = None) -> Dict[str, Any]:
    """Append one substitution that was made. Never called for one that was not."""
    own = data is None
    data = load(root) if own else data
    change = {"at": stamp(), "tier": tier, "asked": asked, "used": used, "why": why, "where": where}
    data["changes"].append(change)
    if own:
        save(root, data)
    return change


def step_down(model: str, skip: Sequence[str], known_good: Optional[Sequence[str]] = None) -> Optional[str]:
    """The best model to use instead of `model`: the nearest one below it on the ladder that is not in `skip`, else the nearest
    above it. With `known_good`, only those count. None when there is none, or `model` is not on the ladder."""
    name = family(model)
    if name is None:
        return None
    at = LADDER.index(name)
    order = list(LADDER[at + 1:]) + list(reversed(LADDER[:at]))
    for candidate in order:
        if candidate in skip:
            continue
        if known_good is not None and candidate not in known_good:
            continue
        return candidate
    return None


def effective(root: Path, model: str, moment: Optional[datetime] = None) -> Tuple[str, Optional[Dict[str, Any]]]:
    """The model to start a sub-agent on, and why it differs from `model` (None when it does not)."""
    gone = unusable(root, moment)
    name = family(model)
    if name is None or name not in gone:
        return model, None
    instead = step_down(model, list(gone))
    if instead is None:
        return model, None  # nothing better is known: ask for the model as set, and let it answer for itself
    return instead, {"asked": model, "used": instead, "why": gone[name].get("why") or "", "until": gone[name].get("until")}


def summary(root: Path, config: Any) -> Optional[str]:
    """One plain sentence for status when a tier runs on another model on this machine; None when none does."""
    parts = []
    for tier in TIERS:
        asked = configured(config, tier)
        used, change = effective(root, asked)
        if change:
            parts.append(f"{tier} runs on {used} instead of {asked} until {change['until']}, because {change['why']}")
    if not parts:
        return None
    return ("On this machine " + "; ".join(parts) + ". .factory/config.json is unchanged; run the doctor with --models to check again "
            "sooner.")


# ---- asking a model ----


def probe_command(claude: str, model: str) -> List[str]:
    """The smallest honest question: one short reply, no MCP server, nothing else asked of it."""
    return [claude, "-p", PROBE_PROMPT, "--model", model, "--output-format", "json", "--strict-mcp-config"]


def probe(claude: str, model: str, cwd: Path, env: Optional[Dict[str, str]] = None, timeout: int = PROBE_TIMEOUT,
          runner: Callable[..., Any] = subprocess.run) -> Dict[str, Any]:
    """Ask one model one short question. {"usable": True}, {"usable": False, "code", "why"}, or {"usable": None, "why"} when
    the answer says nothing about the model (not signed in, no network, an older Claude Code): that is "not checked"."""
    try:
        done = runner(probe_command(claude, model), cwd=str(cwd), capture_output=True, text=True, timeout=timeout,
                      stdin=subprocess.DEVNULL, env=env, check=False)
    except subprocess.TimeoutExpired:
        return {"usable": None, "why": f"it did not answer within {timeout} seconds"}
    except OSError as exc:
        return {"usable": None, "why": f"Claude Code could not be started ({exc.strerror or exc})"}
    out, err = done.stdout or "", done.stderr or ""
    result: Any = None
    for line in out.splitlines():
        try:
            event = json.loads(line)
        except ValueError:
            continue
        if isinstance(event, dict) and ("is_error" in event or event.get("type") == "result"):
            result = event
    if isinstance(result, dict) and done.returncode == 0 and not result.get("is_error"):
        return {"usable": True}
    if isinstance(result, dict) and str(result.get("subtype") or "").startswith("error_max_budget"):
        return {"usable": True}  # it answered; only the spending limit stopped it
    text = (json.dumps(result) if isinstance(result, dict) else "") + "\n" + out[-2000:] + "\n" + err[-2000:]
    found = classify(text)
    if found:
        return {"usable": False, "code": found[0], "why": found[1]}
    first = next((line.strip() for line in (err or out).splitlines() if line.strip()), "no answer")
    return {"usable": None, "why": f"its answer did not say whether the model can be used ({first[:120]})"}


def probe_all(claude: str, names: Sequence[str], cwd: Path, env: Optional[Dict[str, str]] = None,
              asker: Optional[Callable[[str], Dict[str, Any]]] = None) -> Dict[str, Dict[str, Any]]:
    """Ask several models at once; each has its own time limit."""
    ask = asker or (lambda name: probe(claude, name, cwd, env))
    names = list(dict.fromkeys(names))
    with ThreadPoolExecutor(max_workers=max(1, len(names))) as pool:
        return dict(zip(names, pool.map(ask, names)))
