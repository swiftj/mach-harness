#!/usr/bin/env python3
"""MACH build station: keep one cell's construction honest.

The builder (a model) writes the code. This script decides everything a script can decide:
whether building may start, which task is next, that a test was seen failing before the code
that satisfies it was written, that committed tests are not quietly edited to pass, that each
change stays inside the files its task declared, and that the cell is complete before it is
handed to verification.

    build.py start <ticket>            check the gates, read plan.md, record the baseline
    build.py next <ticket>             show the next task with the spec text it must satisfy
    build.py red <ticket> <task>       a [test] task: the suite must fail; commits the tests
    build.py green <ticket> <task>     an [impl] task: the suite must pass; commits the code
                                       (--already-done "<why>": an earlier task already implemented it and
                                        committed tests name every ID it carries; no commit, recorded)
    build.py done <ticket> <task>      a [contract], [refactor] or [docs] task; commits it
    build.py add-task <ticket> ...     add a task during a revision round
    build.py edit-task <ticket> <task> --text "<text>" [--file F]
                                       rewrite a revision task no step has been taken on yet
    build.py finish <ticket>           final gate; writes build-report.json
    build.py revise <ticket>           start a revision after a failed round; failing the last round stops it for a person
    build.py carry-on <ticket> --by NAME [--via terminal|floor] [--guidance "<text>"]
                                       a person carries a stopped ticket on: one more round on the same branch, with the
                                       last findings and their guidance; reached through run.py decide do <ticket> carry-on
    build.py set-commands <ticket> --test-cmd "<command>" [--lint-cmd "<command>"] --reason "<why>"
                                       give a build in progress its test (or lint) command, or change it, at any time; recorded
                                       as a deviation; nothing done is undone and the build carries on from where it is
    build.py resolve-main <ticket> [--done | --abort | --cannot "<why>"]
                                       the builder resolves a conflict with main: start (or resume) the merge and leave the
                                       conflict in place; --done checks, tests and commits it; --abort backs it out exactly;
                                       --cannot stops for a person with why. Uses no round. (--again --by NAME: a person lets
                                       the builder try again, through run.py decide do <ticket> resolve-main)
    build.py update <ticket>           bring main into the ticket's branch now, between tasks, as next does on its own;
                                       refused while a task's changes are uncommitted, the suite is red or the lanes are open
    build.py try <ticket> [<task>]     run the open task's changed test files (or the ticket's tests) on their own and show the
                                       output and the seconds; records nothing, judges nothing, never the whole suite
    build.py status <ticket>
    build.py lint <ticket> [--lane L]  run the recorded lint command and the format check; changes nothing, at any time
    build.py format <ticket> <task>    run the recorded format command (--format-cmd) on the open task's changed files; the
                                       result stays uncommitted for the task's step. Green runs the lint command after the
                                       suite passes; with only lint or formatting failing at the finish, it opens a fix task
    build.py install <ticket> <task>   install exactly the packages the plan's '## Dependencies' declares for the open task, each at
                                       its pinned version, with the manager the checkout's lockfile shows; the manifest and lockfile
                                       stay uncommitted for the task's step, which commits them without a reason (recorded)

Suspected flaky tests: when a whole-suite run that must pass (green, done, the finish, the start's baseline, the join) fails
only in tests outside the files this ticket has changed, it is run once more. A pass then carries on, and the failed-then-
passed tests are recorded as suspected flaky in build.json and the build report (`suspected_flaky`). A failure of the
ticket's own tests is never run again.

Fast builds (0.36.0): a task is judged by the tests that can tell whether it works. red runs the task's new test files on
their own, green and done the ticket's tests (every test file it has added or changed), for each runner whose single-file run
this build has checked (Python, Gradle, Maven, vitest or jest, go test, cargo test, or build.commands.test_file). The whole
suite runs at the baseline, a lane's last step, the join, the finish, and at a green or done when it is due (10 times its
last run's duration has passed since it ran, it last failed, or it takes under 5 seconds). build.suite "every-task" runs it
at every green and done, as before. audit.timeouts.test limits one whole run (default: three times the baseline, at least
300 seconds); a run the limit stopped is refused as suite-time-limit, never as a failing test.

Lanes (M22): a plan whose author divided its tasks into parts (`### Before the lanes`, `### Lanes`, `### After the lanes`)
or marked a task `after Tnn` is built in lanes when build.max_lanes is above 1 (default 3): chains of tasks that share no
file and no requirement, each in its own sparse worktree under the cell, on its own branch, with its own state file and its
own builder, under the same gates. A plan without those additions is built one task at a time, exactly as before.

    build.py lanes <ticket>                              the lane plan and each lane's status; reads only
    build.py lanes-open <ticket> --holder H [--grant N] [--take-over]
                                                         make the lanes' worktrees and say which lanes to start now
    build.py next <ticket> --lane L                      a lane's next task, in the lane's own worktree
    build.py join <ticket>                               land every lane's commits on the ticket's branch, one per task in
                                                         plan order, and run the whole suite on the result
    build.py hand-back <ticket> --lane L --reason "<why>"
                                                         a lane that cannot finish: its finished tasks still land at the join,
                                                         its unfinished ones are built in the cell, one at a time, after it

Architecture decisions (adr.py, the intent station's shared helper): `start` lists the accepted ADRs the plan was made
under and refuses a High-risk ticket whose own proposed ADR no person has accepted; no step may change a file in the ADR
folder, and no override allows it; the build report lists the ADRs in force and every exception.

Secrets (scan.py, the intent station's shared helper): before each commit this station makes, the added lines of what is
about to be committed are scanned for credentials by their well-known shapes. A candidate refuses the step; red, green and
done accept --not-a-secret "<why>", recorded with the places it covered (file, line, kind; never the value) for the
reviewers. security.scan.enabled: false in .factory/config.json switches the gate off, and the build report says so.

Building on today's main (M13, 0.38.0): `start` and `revise` first bring the ticket's branch up to date with main (one merge
commit made by this station, recorded in build.json and the build report). Between tasks, `next` does the same before it gives
the next task (`when: "between tasks"`), when the checkout has no uncommitted changes, the suite is not red (never inside a
red-to-green pair), the lanes are not open, and main has commits the branch lacks; the whole suite then runs at the next green
or done step. `update` does it on request. "main" is the project's own folder's HEAD, or, when its branch has an upstream and
local main is behind it, the upstream's commit as just fetched (`git fetch <remote> <branch>`, 20 seconds at most; at start,
revise and update, and between tasks once every 10 minutes; a remote that cannot be reached is said once and not tried again
for 30 minutes). The person's own main and checkout are never changed. A conflict aborts the merge, changes nothing, records
`main_conflict` in cell.json for the routing sheet and refuses; the builder then resolves it with `resolve-main`, which uses no
round. The merge is not a task: the scope, frozen-test and secrets gates judge only what the builder changes after it, and the
report's files and diff leave out what main brought. build.update_from_main: false in .factory/config.json switches it off;
build.fetch_main: false turns the fetch off.

Standard library only. It runs the project's test and lint commands inside the cell.
"""

import argparse
import contextlib
import copy
import hashlib
import importlib.util
import io
import json
import os
import platform
import re
import shlex
import shutil
import subprocess
import sys
import tempfile
import time
from datetime import datetime, timedelta, timezone
from pathlib import Path
from typing import Any, Dict, List, Optional, Sequence, Tuple

TICKET_ID_RE = re.compile(r"^[A-Za-z0-9][A-Za-z0-9_-]*(?:\.[A-Za-z0-9_-]+)*$")
TASK_RE = re.compile(r"^\s*[-*+]\s+\[([ xX])\]\s+((?:R\d+-)?T\d+)\s+\[(test|impl|contract|refactor|docs)\]\s+(.*)$")
ID_RE = re.compile(r"\b(?:FR|INV|AC)-\d{2,}\b")
SUITE_LOG = "build-suite.log"  # in the cell folder: the finish's whole-suite run, which the verify station may reuse
PATH_RE = re.compile(r"`([^`\s()<>]+)`")
# The plan template puts a task's files after an em dash, in backticks, before its ID list:
#   - [ ] T02 [impl] <what> — `<file>`, `<file>` (<FR-NN>)
# Backticked words earlier on the line are prose (an example e-mail address, a host name, a value).
FILES_SEPARATOR = " \u2014 "
PATH_TOKEN_RE = re.compile(r"^[\w.+\-\[\]]+(?:/[\w.+\-\[\]]+)*$")
KINDS = ("test", "impl", "contract", "refactor", "docs")
COMMIT_PREFIX = {"test": "test", "impl": "feat", "contract": "chore", "refactor": "refactor", "docs": "docs"}
STEP_FOR = {"test": "red", "impl": "green", "contract": "done", "refactor": "done", "docs": "done"}
HARDENING_LABEL = "repo-hardening"
# set-commands --by: where the person who named the command decided (--via).
SET_BY_VIA = {"terminal": "an agent, on the person's instruction in conversation", "floor": "a person, in the Factory Floor"}
# Lifecycle log: the gate each recorded override passes.
OVERRIDDEN_GATE = {"test-amended": "frozen-tests", "files-outside-plan": "scope", "test-passed-first-run": "red-before-green",
                   "red-not-attributed": "red-attribution", "test-written-early": "red-before-green", "no-baseline": "baseline",
                   "impl-already-done": "changed-no-files", "not-a-secret": "secrets"}
UI_FILE_RE = re.compile(r"\.(tsx|jsx|vue|svelte|html|astro)$")
INLINE_STYLE_RE = re.compile(r"style\s*=\s*(\"|'|\{\{)")
HEX_COLOR_RE = re.compile(r"(?<![\w&])#(?:[0-9a-fA-F]{3}|[0-9a-fA-F]{6}|[0-9a-fA-F]{8})\b")
EXCLUDE_LINE = ".factory/worktrees/"
# build.max_lanes when the project's settings give no usable value. cell.py's DEFAULT_MAX_LANES is the same number (a test
# checks that the two stay equal): the plan stage and this station read the setting the same way.
DEFAULT_MAX_LANES = 3
DEFAULT_MAX_PARALLEL = 4  # factory.max_parallel when the settings name none (intake.py, schedule.py)
DEFAULT_CLAIM_MINUTES = 90  # factory.claim_minutes when the settings name none (claim.py)
DEFAULT_BUILD_MODEL = "opus"  # models.build when the settings name none: the run skill's models.py DEFAULTS["build"] (0.38.0)
HOLDER_RE = re.compile(r"^[A-Za-z0-9_-]{8,64}$")
JOIN_TASK = "J-T01"
LANES_NEXT = "Stop here and report. The line starts one builder per lane."
LANE_DONE_NEXT = "Report and stop. The line joins the lanes."


def set_commands_hint(ticket_id: str) -> str:
    """The command that gives a build in progress its test command, or changes it."""
    return f'build.py set-commands {ticket_id} --test-cmd "<command>" --reason "<why>"'


def set_aside_hint(work: Path, ticket_id: str, what: str) -> str:
    """How a person sets uncommitted files aside without losing them, and brings them back."""
    return (f'sets them aside with: git -C "{work}" stash push --include-untracked -m "{ticket_id} {what}" '
            f'(nothing is lost: git -C "{work}" stash list shows them, and git -C "{work}" stash apply brings them back)')

try:
    import fcntl  # the lanes' lock; where there is none, lanes-open and join run without it
except ImportError:  # pragma: no cover - not POSIX
    fcntl = None  # type: ignore[assignment]


# Files that running a build or test suite leaves behind. They are never part of a change, so the
# gates ignore them even when the project forgot to git-ignore them.
BYPRODUCT_RE = re.compile(
    r"(^|/)(__pycache__|\.pytest_cache|\.mypy_cache|\.ruff_cache|\.tox|\.nox|htmlcov|\.hypothesis|node_modules|\.gradle|\.next|\.turbo|coverage)(/|$)"
    r"|\.py[co]$|(^|/)\.coverage(\..*)?$|(^|/)\.DS_Store$|\.egg-info(/|$)|\.tsbuildinfo$"
)


def is_byproduct(name: str) -> bool:
    return bool(BYPRODUCT_RE.search(name))


class BuildError(Exception):
    """A gate refused. Printed without a traceback; exit code 1. `code` names the gate's reason for the lifecycle log."""

    def __init__(self, message: str = "", code: str = "not-recorded") -> None:
        super().__init__(message)
        self.code = code

# M6.1 station telemetry. The shared helper lives with the intent station. It is observational only: if it
# cannot be loaded, nothing is recorded and this station behaves exactly as before.
try:
    _SKILL = Path(__file__).resolve().parent.parent
    sys.path.append(str(_SKILL.parent / ("mach-intent" if _SKILL.name.startswith("mach-") else "intent") / "scripts"))
    import lifecycle  # noqa: E402
except Exception:  # noqa: BLE001
    lifecycle = None

# A person may take any ticket over (claim.py, with the intent station): a worker whose holder a take-over displaced is refused at its
# next call to this station. Every command takes --holder for that; without one, nothing is checked. If the helper cannot be
# loaded, nothing is checked and this station behaves exactly as before.
try:
    import claim as _claim  # noqa: E402
except Exception:  # noqa: BLE001
    _claim = None


def split_holder(parser: Any, argv: Optional[Sequence[str]]) -> Tuple[List[str], Optional[str]]:
    items = list(sys.argv[1:] if argv is None else argv)
    return _claim.station_argv(parser, items) if _claim is not None else (items, None)


READS = ('status', 'next', 'lint', 'try')  # commands that change nothing: a holderless call of one is never refused


def taken_over(project: Optional[Path], ticket_id: Any, holder: Optional[str], command: Optional[str] = None) -> Optional[str]:
    """The refusal for a displaced worker, or for a holderless call that changes something while a take-over stands; else None."""
    return _claim.station_stop(project, ticket_id, holder, command, READS) if _claim is not None else None


def guarded(project: Optional[Path], ticket_id: Any, holder: Optional[str], run: Any) -> Any:
    """After a take-over, every station call first says, once, which commits were made outside MACH's stations since (claim.watch;
    nothing is reset, and the reviewers see them), then records the commit it ends on as a station's (claim.record)."""
    if workspace is not None:  # a ticket whose checkout is a clone: the project and the clone take each other's refs before and after
        run = (lambda step: lambda: workspace.around(project, ticket_id, step, BuildError))(run)
    if _claim is None or project is None or not isinstance(ticket_id, str):
        return run()
    cell_dir = Path(project) / ".factory" / "worktrees" / ticket_id
    said = _claim.watch(cell_dir, ticket_id)
    if said:
        print(f"warning: {said}", file=sys.stderr)
    code = run()
    _claim.record(cell_dir)
    return code


def telemetry(*args: Any, **kwargs: Any) -> None:
    """Report what this station has just recorded to the cell's lifecycle log. Never raises."""
    if lifecycle is not None:
        lifecycle.record(*args, **kwargs)


# How many judging rounds a ticket has (review.max_loops plus the rounds a person granted it): the shared rule, with the intent
# station, so the build, review and run stations count the same way.
try:
    import rounds  # noqa: E402
except Exception:  # noqa: BLE001
    rounds = None


def rounds_rule() -> Any:
    """The shared rounds rule; its absence refuses, as the round limit is a gate."""
    if rounds is None:
        raise BuildError("The intent station's rounds.py could not be loaded, so the round limit cannot be checked. Install MACH again.", code="rounds-missing")
    return rounds


# Architecture decisions: the shared helper, also with the intent station. Its rules are gates, so a build without it refuses.
try:
    import adr  # noqa: E402
except Exception:  # noqa: BLE001
    adr = None


# Whether the readiness audit must run again: the one rule, shared with run.py. Its rule is a gate, so a build without it refuses.
try:
    import audit_state  # noqa: E402
except Exception:  # noqa: BLE001
    audit_state = None


# The secrets and dependency scan: a shared helper with the intent station too. Its rule is a gate, so a build without it refuses.
try:
    import scan  # noqa: E402
except Exception:  # noqa: BLE001
    scan = None

# A ticket's workspace (the cell's sparse worktree, which never holds .claude/ or .mcp.json): shared with the intent station.
try:
    import workspace  # noqa: E402
except Exception:  # noqa: BLE001
    workspace = None

# The environment of the project's commands (command_env.py): shared with the intent station, and with the audit, verify
# and merge stations, which run commands by the same rule.
try:
    import command_env  # noqa: E402
except Exception:  # noqa: BLE001
    command_env = None


def command_env_module() -> Any:
    if command_env is None:
        raise BuildError("The intent station's command_env.py is not installed beside this skill, so the project's commands cannot be run.",
                         code="command-env-missing")
    return command_env


# The dependencies a plan declares (its '## Dependencies' section), read as check-plan reads them: shared with the intent station.
try:
    import dependencies  # noqa: E402
except Exception:  # noqa: BLE001
    dependencies = None

SECRET_REMEDY = ("Never commit a credential. Read it at run time from the environment or a secret store; in a test, build a fake one at run time "
                 "(for example by joining two strings) so that no file holds it. If what was found is not a secret at all, rerun with "
                 "--not-a-secret \"<why>\"; the reason and the places (never the value) go to the reviewers. Never use it for a real credential.")


def scan_enabled(config: Dict[str, Any]) -> bool:
    """security.scan.enabled in .factory/config.json; anything but an explicit false is on."""
    section = config.get("security") if isinstance(config.get("security"), dict) else {}
    settings = section.get("scan") if isinstance(section.get("scan"), dict) else {}
    return settings.get("enabled") is not False


def adr_module() -> Any:
    if adr is None:
        raise BuildError("The intent station's adr.py is not installed beside this skill, so the architecture-decision rules cannot be checked.", code="adr-helper-missing")
    return adr


def adr_folder(cell: "Cell") -> str:
    return adr_module().folder_of(cell.config)[0]


def adrs_in_force(cell: "Cell") -> Dict[str, Any]:
    """What the builder is held to: the accepted ADRs the plan was made under that apply to it, each with the copy of its text
    kept in the cell, the exceptions a person recorded, and this ticket's own proposals. There is no override for them."""
    A = adr_module()
    record = A.planned_record(cell.info)
    applied = set(record.get("applied") or [])
    apply = [{"id": item.get("id"), "title": item.get("title"), "read": str(cell.root / str(item.get("copy") or "")) if item.get("copy") else None,
              "file": item.get("file"), "digest": item.get("digest")}
             for item in record.get("planned_under") or [] if isinstance(item, dict) and (item.get("id") in applied or item.get("origin") == "ticket")]
    return {"apply": apply, "exceptions": [{key: item.get(key) for key in ("adr", "by", "reason", "at")} for item in A.exceptions(cell.info)],
            "proposed": [{key: item.get(key) for key in ("id", "file", "title")} for item in record.get("proposed") or [] if isinstance(item, dict)],
            "note": A.DATA_NOTE + " No gate override covers an ADR, and no task changes an ADR file."}


# ---------------------------------------------------------------- the build brief (0.38.0)
#
# One short file per ticket, build-brief.md in the ticket's folder, that every builder of the ticket (the cell's, each lane's,
# each revision's) reads once instead of every ADR, the whole plan and every contract. It is written from the ticket's own files
# and never decides anything: the ADR copies in adrs/, plan.md, the contracts and spec.json stay the authority, and every gate is
# as it was. It holds no time of day, so the same inputs give the same file: it is written again only when what it says changes.

BRIEF = "build-brief.md"
BRIEF_ADR_LINES = 12  # lines of one ADR's decision in the brief, fewer when the ticket has many ADRs
BRIEF_ADR_CHARS = 1200
BRIEF_TASK_LINES = 4  # lines of one ADR's decision in `next`'s adrs_for_task
BRIEF_TASK_CHARS = 500
BRIEF_SECTION_LINES = 20  # the plan's Engineering decisions
BRIEF_CONTRACTS = 15
BRIEF_RULES = (
    "Test first: a [test] task writes only the test, and `build.py red` must see it fail before any code is written.",
    "Do one task's worth: never write a later task's tests or code early.",
    "A committed test is frozen: if it fails, the code is wrong.",
    "Change only the files `build.py next` names for the task.",
    "The station makes every commit: never commit, stage, stash or switch branches yourself.",
    "One plain `build.py` command per call; never run the project's whole test command yourself: `build.py try` runs a task's tests alone.",
    "Every ADR in this brief binds exactly as its file says, and no override covers one. Never change a file in the ADR folder.",
    "Never commit a credential: read a real one at run time, and build a fake one in a test at run time.",
    "The spec is the truth: assert its exact messages. If it or the plan cannot be followed, stop and report a spec or plan defect.",
)


def bounded_lines(text: str, lines: int, chars: int, rest: str) -> str:
    """At most `lines` lines and `chars` characters of `text`, with `rest` said where it was cut."""
    clean = adr_module().bounded(text, 10 ** 6).strip("\n")
    kept = clean.split("\n")
    cut = len(kept) > lines or len(clean) > chars
    shown = "\n".join(kept[:lines])[:chars].rstrip()
    return shown + (f"\n[cut here; {rest}]" if cut else "")


def data_fence(text: str) -> str:
    """A fence no run of backticks in `text` can close."""
    longest = max([len(run) for run in re.findall(r"`+", text)] or [0])
    return "`" * max(3, longest + 1)


def brief_adr_records(cell: "Cell") -> List[Dict[str, Any]]:
    """The ADRs the brief shows (those adrs_in_force applies), each read from the copy kept in the ticket's folder, with its
    decision as adr.py reads `## Decision Outcome` (decision_parts), its applies-to as adr.py parses it, and the copy's path."""
    A = adr_module()
    found = []
    for item in adrs_in_force(cell)["apply"]:
        copy_path = Path(item["read"]) if item.get("read") else None
        try:
            text = copy_path.read_text(encoding="utf-8") if copy_path is not None else ""
        except OSError:
            text = ""
        record = A.parse(text, str(item.get("file") or "")) if text else {"applies_to": ["all"]}
        try:
            parts = A.decision_parts(text) if text else None
        except Exception:  # noqa: BLE001 - an ADR without the section is shown by its file
            parts = None
        decision = None
        if parts is not None:
            decision = parts["decision"]
            if parts["settled"]:
                decision += "\n" + A.SETTLED_MARK + "\n" + "\n".join(f"- {point}" for point in parts["settled"])
        shown_copy = None
        if copy_path is not None:
            try:
                shown_copy = str(copy_path.relative_to(cell.root))
            except ValueError:
                shown_copy = str(copy_path)
        found.append({"id": item.get("id"), "title": A.bounded(item.get("title") or record.get("title") or "", 200), "file": item.get("file"),
                      "copy": shown_copy,
                      "applies_to": list(record.get("applies_to") or ["all"]), "binding": True, "decision": decision})
    return found


def plan_section(text: str, heading: str) -> str:
    match = re.search(rf"^##\s+{re.escape(heading)}\s*$(.*?)(?=^##\s|\Z)", text, re.MULTILINE | re.DOTALL | re.IGNORECASE)
    if not match:
        return ""
    return re.sub(r"<!--.*?-->", "", match.group(1), flags=re.DOTALL).strip()


def brief_contracts(cell: "Cell", plan: str) -> List[Tuple[str, str]]:
    """Each contract the plan lists, with its one line from the plan's '## Contracts' section."""
    lines = plan_section(plan, "Contracts").splitlines()
    out = []
    for name in [str(item) for item in cell.info.get("contracts") or [] if isinstance(item, str)][:BRIEF_CONTRACTS]:
        said = next((line for line in lines if f"`{name}`" in line), "")
        said = said.split(f"`{name}`", 1)[1].lstrip(" :").strip() if said else ""
        out.append((name, " ".join(said.split())[:200] or "(the plan gives no line for it)"))
    return out


def exception_words(ident: str, excepted: Dict[str, Any], A: Any) -> str:
    """A person's exception to one ADR for this ticket, with their reason in their words (as data)."""
    reason = " ".join(A.bounded(excepted.get("reason"), 300).split())
    return (f"Exception to {ident} for this ticket, recorded by {' '.join(A.bounded(excepted.get('by'), 80).split())}. Their reason: \"{reason}\" "
            "It allows a departure only as far as that reason says.")


def render_brief(cell: "Cell") -> Tuple[str, List[str]]:
    """The brief's text, and the IDs of the ADRs it shows."""
    A = adr_module()
    plan = (cell.root / "plan.md").read_text(encoding="utf-8") if (cell.root / "plan.md").is_file() else ""
    spec = load_json(cell.root / "spec.json", {}) or {}
    records = brief_adr_records(cell)
    exceptions = {item.get("adr"): item for item in A.exceptions(cell.info)}
    per = max(3, min(BRIEF_ADR_LINES, 72 // max(1, len(records))))
    title = " ".join(str(spec.get("title") or cell.info.get("slice_id") or "").split())[:120]
    out = [f"# Build brief: {cell.ticket_id}" + (f" ({title})" if title else ""), "",
           "MACH's build station wrote this from the ticket's own files, as a reading aid. It is not the authority: plan.md, spec.json, "
           "the contracts and the ADR copies in adrs/ are, and every gate holds as before. Every ADR below binds exactly as its file says. "
           "Read it once at the start; read a full ADR, a contract or a plan section only when the task in hand needs it.", ""]
    out += ["## Architecture decisions in force", ""]
    if not records:
        out += ["None: the plan was made under no ADR that applies to it.", ""]
    else:
        out += [A.DATA_NOTE + " Each decision below is fenced as data.", ""]
    for record in records:
        out.append(f"### {record['id']}: {record['title']}")
        out.append(f"Applies to: {', '.join(record['applies_to'])}. Full text: {record['copy'] or record['file']}.")
        if record["decision"]:
            shown = bounded_lines(record["decision"], per, BRIEF_ADR_CHARS, f"read {record['copy'] or record['file']} for the rest")
            fence = data_fence(shown)
            out += [fence + "text", shown, fence]
        else:
            out.append(f"Its decision could not be read as a '## Decision Outcome' section: read {record['copy'] or record['file']}.")
        excepted = exceptions.pop(record["id"], None)
        if excepted:
            out.append(exception_words(record["id"], excepted, A))
        out.append("")
    for ident, excepted in exceptions.items():
        out += [exception_words(str(ident), excepted, A), ""]
    decisions = plan_section(plan, "Engineering decisions")
    out += ["## The plan's engineering decisions", "",
            bounded_lines(decisions, BRIEF_SECTION_LINES, 3000, "read plan.md for the rest") if decisions else "None recorded in plan.md.", ""]
    contracts = brief_contracts(cell, plan)
    out += ["## Contracts", ""]
    out += [f"- `{name}`: {line}" for name, line in contracts] or ["None: the plan lists no contract."]
    more = len([item for item in cell.info.get("contracts") or [] if isinstance(item, str)]) - len(contracts)
    if more > 0:
        out.append(f"- and {more} more: see the plan's Contracts section.")
    out.append("")
    test_cmd, lint_cmd, format_cmd = cell.state.get("test_cmd"), cell.state.get("lint_cmd"), cell.state.get("format_cmd")
    out += ["## Commands", "",
            f"- Tests: `{test_cmd}` (the station runs it; never run it yourself)." if test_cmd else "- Tests: no test command is recorded yet.",
            f"- One task's tests alone: `build.py try {cell.ticket_id} <task>` (in a lane, add `--lane <L>`); it records nothing.",
            f"- Lint: `{lint_cmd}`." if lint_cmd else "- Lint: none recorded.",
            *([f"- Format: `{format_cmd}` (`build.py format {cell.ticket_id} <task>`)."] if format_cmd else []),
            f"- Each task: `build.py next {cell.ticket_id}` names it, its files and its spec text; complete it with the step it names.", ""]
    out += ["## Rules a builder most often needs", ""] + [f"- {rule}" for rule in BRIEF_RULES]
    return "\n".join(out).rstrip() + "\n", [str(record["id"]) for record in records]


def ensure_brief(cell: "Cell", previous: Optional[Dict[str, Any]] = None) -> Optional[Dict[str, Any]]:
    """Write build-brief.md when what it says has changed (or it is missing), and set build.json's `brief` record in cell.state
    (the caller saves). Unchanged inputs leave the file and the record as they were. A brief that cannot be written never stops
    a build: it is a reading aid, so None is returned and the builder reads the files themselves."""
    try:
        text, ids = render_brief(cell)
    except (BuildError, OSError, ValueError):
        return None
    digest = hashlib.sha256(text.encode("utf-8")).hexdigest()
    path = cell.root / BRIEF
    earlier = previous if isinstance(previous, dict) else cell.state.get("brief") if isinstance(cell.state.get("brief"), dict) else None
    try:
        on_disk = hashlib.sha256(path.read_bytes()).hexdigest() if path.is_file() else None
    except OSError:
        on_disk = None
    if earlier and earlier.get("sha256") == digest and on_disk == digest:
        cell.state["brief"] = earlier
        return earlier
    try:
        path.write_text(text, encoding="utf-8")
    except OSError:
        return None
    record = {"path": BRIEF, "sha256": digest, "at": now(), "adrs": ids}
    cell.state["brief"] = record
    return record


def refresh_brief(cell: "Cell") -> Optional[Dict[str, Any]]:
    """At `next` in the cell: write the brief again if what it says changed since (an ADR accepted on the branch mid-build, say)."""
    before = cell.state.get("brief")
    if lane_record(cell) is not None:
        with lanes_lock(cell):
            record = ensure_brief(cell)
            if record is not None and record != before:
                save_shared(cell)
        return record
    record = ensure_brief(cell)
    if record is not None and record != before:
        cell.save()
    return record


def brief_path(cell: "Cell") -> Optional[str]:
    path = cell.root / BRIEF
    return str(path) if path.is_file() else None


def adrs_for_task(cell: "Cell", task: Dict[str, Any]) -> List[Dict[str, Any]]:
    """The brief's ADRs this task falls under, by adr.py's own selection (adr.select): those whose path globs cover a file the task
    may change, and those that apply by topic, app type or to all. A task that names no file may change any, so every ADR applies.
    Each with its decision bounded to a few lines."""
    try:
        A = adr_module()
        records = brief_adr_records(cell)
    except (BuildError, OSError, ValueError):
        return []
    files = list(task.get("files") or [])
    if files:
        chosen = {item["id"] for item in A.select(records, files=files, app_type=cell.info.get("app_type") or None,
                                                   topics=A.cell_topics(cell.root), binding_only=False)}
        records = [record for record in records if record["id"] in chosen]
    out = []
    for record in records:
        decision = (bounded_lines(record["decision"], BRIEF_TASK_LINES, BRIEF_TASK_CHARS, f"read {record['copy'] or record['file']} for the rest")
                    if record["decision"] else f"Read {record['copy'] or record['file']}.")
        out.append({"id": record["id"], "title": record["title"], "decision": decision})
    return out



def now() -> str:
    return datetime.now(timezone.utc).isoformat(timespec="seconds")


def git(cwd: Path, *args: str) -> subprocess.CompletedProcess:
    return subprocess.run(["git", *args], cwd=str(cwd), capture_output=True, text=True)


def find_project(start: Path) -> Path:
    start = start.resolve()
    parts = start.parts
    for index in range(len(parts) - 2, 0, -1):
        if parts[index] == "worktrees" and parts[index - 1] == ".factory":
            return Path(*parts[:index - 1])
    for marker in (".factory", ".git"):
        for folder in [start, *start.parents]:
            if (folder / marker).exists():
                return folder
    return start


def load_json(path: Path, default: Any = None) -> Any:
    try:
        return json.loads(path.read_text(encoding="utf-8"))
    except (OSError, ValueError):
        return default


class Cell:
    def __init__(self, project: Path, ticket_id: str) -> None:
        if not TICKET_ID_RE.match(ticket_id):
            raise BuildError(f"'{ticket_id}' is not a usable ticket ID.", code="bad-ticket-id")
        self.project = project
        self.ticket_id = ticket_id
        self.root = project / ".factory" / "worktrees" / ticket_id
        self.info = load_json(self.root / "cell.json")
        if not isinstance(self.info, dict):
            raise BuildError(f"MACH has no work on this machine for {ticket_id}. Groom the ticket with the intent skill first.", code="no-cell")
        config = load_json(project / ".factory" / "config.json", {})
        self.config = config if isinstance(config, dict) else {}
        self.state_path = self.root / "build.json"
        self.state: Dict[str, Any] = load_json(self.state_path, {}) or {}

    @property
    def work(self) -> Path:
        return self.root / "repo" if self.info.get("isolation") == "worktree" else self.project

    @property
    def git_home(self) -> Path:
        """Where the Git that holds the ticket's branch, its lane branches and its lanes' worktrees runs: the ticket's clone when its
        checkout is a clone (workspace.git_home), else the project, whose refs a worktree shares."""
        if workspace is not None and self.info.get("isolation") == "worktree":
            return workspace.git_home(self.project, self.work)
        return self.project

    def section(self, name: str) -> Dict[str, Any]:
        value = self.config.get(name)
        return value if isinstance(value, dict) else {}

    def save_info(self) -> None:
        self.info["updated_at"] = now()
        (self.root / "cell.json").write_text(json.dumps(self.info, indent=2) + "\n", encoding="utf-8")

    def save(self) -> None:
        self.state["updated_at"] = now()
        self.state_path.write_text(json.dumps(self.state, indent=2, ensure_ascii=False) + "\n", encoding="utf-8")

    lane: Optional[str] = None  # the lane a Lane works in; None for the cell's own checkout
    recovered: Optional[Dict[str, Any]] = None  # a task an interrupted step committed, recorded when this lane was opened
    fresh_main: Optional[Dict[str, Any]] = None  # what the last bring_up_to_date took "main" to be (freshest_main)

    def tick(self, task_id: str) -> None:
        """Mark the task done in plan.md. A lane never writes plan.md: the join ticks its tasks once."""
        tick_plan(self, task_id)

    def all_done_hint(self) -> str:
        return "All tasks are done. Run: build.py finish " + self.ticket_id

    def require_started(self) -> None:
        if not self.state.get("tasks"):
            raise BuildError(f"Building has not started for {self.ticket_id}. Run: build.py start {self.ticket_id}", code="not-started")

    def task(self, task_id: str) -> Dict[str, Any]:
        for task in self.state["tasks"]:
            if task["id"] == task_id:
                return task
        raise BuildError(f"{task_id} is not a task in this plan. Tasks: {', '.join(t['id'] for t in self.state['tasks'])}.", code="unknown-task")

    def next_task(self) -> Optional[Dict[str, Any]]:
        return next((task for task in self.state["tasks"] if task["status"] != "done"), None)

    def deviation(self, task_id: Optional[str], kind: str, detail: str) -> None:
        self.state.setdefault("deviations", []).append({"task": task_id, "type": kind, "detail": detail, "loop": self.state.get("loop", 0), "at": now()})

    def report_overrides(self, task_id: Optional[str]) -> None:
        """Lifecycle: each gate this step passed by a recorded override, once build.json holds it. The reason text stays in build.json."""
        try:
            for item in [d for d in self.state.get("deviations") or [] if d.get("task") == task_id and d.get("loop") == self.state.get("loop", 0)]:
                telemetry(self.root, "gate.evaluated", "build", lambda item=item: {
                    "gate": OVERRIDDEN_GATE.get(item.get("type"), item.get("type")), "outcome": "override", "reason_code": item.get("type"),
                    "overridden_by_reason": True, "task": task_id})
        except Exception:  # noqa: BLE001 - telemetry only
            pass


# ---------------------------------------------------------------- plan

def is_path_token(token: str) -> bool:
    """A relative file path as a plan writes one: no address, URL, absolute path or parent step."""
    if not PATH_TOKEN_RE.match(token) or token.startswith("-") or len(token) > 255:
        return False
    return not any(part in (".", "..") for part in token.split("/"))


def task_line_files(body: str) -> List[str]:
    """The files a task line names: the backticked paths after its last em dash, and nothing from the prose before it."""
    if FILES_SEPARATOR not in body:
        return []
    return [token for token in PATH_RE.findall(body.rsplit(FILES_SEPARATOR, 1)[1]) if is_path_token(token)]


def parse_plan(text: str) -> Tuple[List[Dict[str, Any]], Dict[str, List[str]]]:
    """Tasks in order, and the file touch map as {file: [task ids]}."""
    tasks: List[Dict[str, Any]] = []
    touch: Dict[str, List[str]] = {}
    section = ""
    for line in text.splitlines():
        heading = re.match(r"^##\s+(.+?)\s*$", line)
        if heading:
            section = heading.group(1).lower()
            continue
        if section == "tasks":
            match = TASK_RE.match(line)
            if match:
                body = match.group(4)
                tasks.append({
                    "id": match.group(2), "kind": match.group(3), "text": body.strip(),
                    "ids": sorted(set(ID_RE.findall(body))),
                    "line_files": task_line_files(body),
                    "status": "done" if match.group(1).lower() == "x" else "pending",
                })
        elif section == "file touch map" and line.strip().startswith("|"):
            cells = [cell.strip() for cell in line.strip().strip("|").split("|")]
            if len(cells) >= 3 and "`" in cells[0]:
                name = cells[0].strip("`").strip()
                if is_path_token(name):
                    touch[name] = re.findall(r"(?:R\d+-)?T\d+", cells[-1])
    for task in tasks:
        mapped = [name for name, ids in touch.items() if task["id"] in ids]
        task["files"] = sorted(set(mapped) | set(task.pop("line_files")))
    return tasks, touch


def tick_plan(cell: Cell, task_id: str) -> None:
    path = cell.root / "plan.md"
    if not path.is_file():
        return
    pattern = re.compile(rf"^(\s*[-*+]\s+)\[ \](\s+{re.escape(task_id)}\s)", re.MULTILINE)
    text = path.read_text(encoding="utf-8")
    path.write_text(pattern.sub(r"\1[x]\2", text, count=1), encoding="utf-8")


# ---------------------------------------------------------------- gates and runs

def ticket_labels(cell: Cell) -> List[str]:
    inbox = load_json(cell.project / ".factory" / "inbox" / f"{cell.ticket_id}.json", {}) or {}
    labels = list(inbox.get("labels") or [])
    local = cell.project / ".factory" / "tickets" / f"{cell.ticket_id}.md"
    if local.is_file():
        front = re.match(r"^---\n(.*?)\n---", local.read_text(encoding="utf-8"), re.DOTALL)
        line = re.search(r"^labels:\s*(.*)$", front.group(1), re.MULTILINE) if front else None
        if line:
            labels += [a or b for a, b in re.findall(r'"([^"]*)"|([^\s,\[\]"]+)', line.group(1))]
    return labels


def audit_gate(cell: Cell) -> Dict[str, Any]:
    """Read the audit station's report through the shared rule (the intent station's audit_state.py, as run.py does).
    Bronze blocks everything except repository hardening."""
    if audit_state is None:
        raise BuildError("The intent station's audit_state.py is not installed beside this skill, so the audit gate cannot be read.", code="audit-helper-missing")
    judged = audit_state.state(cell.project, cell.config)
    if judged["state"] == "off":
        return {"tier": None, "human_review_required": False, "note": "The audit gate is switched off in .factory/config.json."}
    hardening = HARDENING_LABEL in ticket_labels(cell)
    if judged["state"] == "missing":
        raise BuildError("There is no audit report. Run the audit skill in the project's own folder first; building is gated on it.", code="audit-missing")
    if judged["state"] == "stale":
        raise BuildError(judged["reason"] + " Run the audit skill in the project's own folder, then start the build.", code="audit-stale")
    tier = judged.get("tier")
    if tier not in ("Gold", "Silver"):
        if not hardening:
            raise BuildError(
                "The repository's readiness tier is Bronze, so autonomous building is blocked: " + " ".join(judged.get("blockers") or [])
                + f" Only tickets labelled '{HARDENING_LABEL}' may be built until it is hardened.", code="audit-bronze"
            )
        return {"tier": tier, "human_review_required": True, "note": "Bronze repository: allowed because this is a hardening ticket. A person must review it."}
    return {"tier": tier, "human_review_required": tier == "Silver", "note": "Silver: a person must review before merge." if tier == "Silver" else "Gold."}


def mark_audit_due(cell: Cell, code: str) -> None:
    """The tests failed in the cell before any change: record that the audit is due again, so a main branch that broke
    since it ran is measured before the next build. Not for a hardening ticket, which may start from a failing suite."""
    if audit_state is not None and cell.section("build").get("require_audit") is not False:
        audit_state.mark_due(cell.project, code, cell.ticket_id, "A build's tests failed on its branch before any change.")


def find_command(cell: Cell, kind: str, given: Optional[str]) -> Optional[str]:
    if given:
        return given
    for section in ("build", "audit"):
        commands = cell.section(section).get("commands")
        if isinstance(commands, dict) and isinstance(commands.get(kind), str) and commands[kind].strip():
            return commands[kind]
    report = load_json(cell.project / ".factory" / "audit-report.json", {}) or {}
    command = ((report.get("commands") or {}).get(kind) or {}).get("command")
    return command if isinstance(command, str) and not command.startswith("builtin:") else None


def run_command(cell: Cell, command: str, timeout: int, folder: Optional[Path] = None) -> Dict[str, Any]:
    """Run one of the project's commands in the checkout (or in `folder`, a folder of it), with the stations' one environment."""
    where = folder if folder is not None else cell.work
    try:
        argv = shlex.split(command)
    except ValueError as exc:
        raise BuildError(f"Cannot parse the command '{command}': {exc}", code="command-unparsable")
    # One rule for every station's project commands (command_env.py): no Python byte code left in the checkout, a package
    # cache that cannot be written pointed into the project's .factory/cache/ (one for the cell and every lane), commands.env,
    # and a leading VAR=value of the command's own.
    env, argv = command_env_module().environment(cell.project, cell.work, argv)
    if not argv or (shutil.which(argv[0]) is None and not (where / argv[0]).is_file()):
        raise BuildError(f"'{argv[0] if argv else command}' is not installed or not on PATH, so '{command}' cannot run in the ticket's checkout.", code="command-missing")
    started = time.monotonic()
    try:
        done = subprocess.run(argv, cwd=str(where), capture_output=True, text=True, errors="replace", timeout=timeout, stdin=subprocess.DEVNULL, env=env)
        code, out = done.returncode, done.stdout + ("\n" + done.stderr if done.stderr else "")
    except subprocess.TimeoutExpired:
        code, out = 124, f"Still running after {timeout} seconds; stopped."
    hint = command_env_module().network_hint(out) if code not in (0, 124) else None
    # output_tail keeps its name (other stations read it) but holds output_excerpt's excerpt: the head, the tail and every line
    # that names an error between them. The network hint is added after it; no gate's outcome changes.
    tail = output_excerpt(out, EXCERPT_LIMIT - (len(hint) + 2 if hint else 0))
    if hint:
        tail = tail + "\n\n" + hint
    return {"command": command, "exit_code": code, "passed": code == 0, "seconds": round(time.monotonic() - started, 1), "output_tail": tail, "output": out}


# What a failing command's output shows the builder (output_excerpt). Every place that shows a failure uses it.
EXCERPT_LIMIT = 4000
EXCERPT_HEAD_LINES = 12
EXCERPT_TAIL_LINES = 40
EXCERPT_LINE_CHARS = 400
EXCERPT_MARK_RE = re.compile(r"error|warn|fail|not permitted|traceback|exception|panic|fatal|^\s*E\s{2,}", re.IGNORECASE)
# Known environment noise, dropped from the excerpt (never from the full output). Keep this list tiny.
EXCERPT_NOISE_RE = re.compile(r"couldn't create cache file .*xcrun_db|xcrun_db-\S*.*Operation not permitted", re.IGNORECASE)


def output_excerpt(output: str, limit: int = EXCERPT_LIMIT) -> str:
    """The part of a command's output a person needs to see: its first lines, its last lines, and between them every line that
    names an error, a warning, a failure, a refused permission or a traceback, each with a line either side. A plain marker
    says how many lines were left out at each gap. Known environment noise is dropped. The result is at most `limit` characters."""
    text = (output or "").strip()
    lines = [line.rstrip() for line in text.splitlines()]
    noise = sum(1 for line in lines if EXCERPT_NOISE_RE.search(line))
    if not noise and len(text) <= limit:
        return text
    lines = [line if len(line) <= EXCERPT_LINE_CHARS else line[:EXCERPT_LINE_CHARS] + " ..." for line in lines if not EXCERPT_NOISE_RE.search(line)]
    total = len(lines)
    note = f"[{noise} line(s) of known environment noise left out]" if noise else ""
    marked = [index for index, line in enumerate(lines) if EXCERPT_MARK_RE.search(line)]

    def render(head: int, tail: int, windows: Sequence[int]) -> str:
        keep = set(range(min(head, total))) | set(range(max(0, total - tail), total))
        for index in windows:
            keep |= {index - 1, index, index + 1} & set(range(total))
        out: List[str] = [note] if note else []
        previous = -1
        for index in sorted(keep):
            if index > previous + 1:
                out.append(f"[... {index - previous - 1} line(s) left out ...]")
            out.append(lines[index])
            previous = index
        if previous < total - 1:
            out.append(f"[... {total - previous - 1} line(s) left out ...]")
        return "\n".join(out)

    head, tail, windows = EXCERPT_HEAD_LINES, EXCERPT_TAIL_LINES, list(marked)
    shown = render(head, tail, windows)
    while len(shown) > limit and windows:  # the earliest errors are kept longest: the last ones are near the tail
        windows.pop()
        shown = render(head, tail, windows)
    while len(shown) > limit and (tail > 10 or head > 3):
        tail, head = max(10, tail - 10), max(3, head - 3)
        shown = render(head, tail, windows)
    if len(shown) > limit:  # still too long: keep its start and its end
        marker = "\n[... part left out ...]\n"
        keep = max(limit - len(marker), 0)
        shown = shown[:keep // 3] + marker + shown[len(shown) - (keep - keep // 3):]
    return shown


def run_tests(cell: Cell, light: Optional[Dict[str, Any]] = None) -> Dict[str, Any]:
    """One whole-suite run. `light` (0.50.0, checkpoint_light) is a checkpoint's plan for the heavy tier: its `command`, when it has
    one, is run instead of the test command. A run of the test command itself may carry the runner's report flags (report_flags);
    the result names the test command, and what the run printed is what it would have printed without them."""
    command = cell.state.get("test_cmd")
    if not command:
        if cell.state.get("tasks"):
            raise BuildError("No test command is known for this build, so no step that runs the tests can be judged yet. Give it one, and the "
                             "build carries on from where it is, with nothing done undone: " + set_commands_hint(cell.ticket_id), code="no-test-command")
        raise BuildError(f'No test command is known. Pass one to the start: build.py start {cell.ticket_id} --test-cmd "<command>", or set '
                         "build.commands.test in .factory/config.json.", code="no-test-command")
    ensure_setup(cell)
    timeout = suite_limit(cell)
    lighter = light.get("command") if isinstance(light, dict) and isinstance(light.get("command"), str) else None
    ran, report = (lighter, None) if lighter else report_flags(cell, command)
    started = time.time()
    result = run_command(cell, ran, timeout)
    result["command"] = lighter or command
    result["limit_seconds"] = timeout
    record_whole_run(cell, result)
    note_suite_run(cell, result, report, started, light)
    return result


# ---------------------------------------------------------------- the time limit for one whole-suite run
#
# audit.timeouts.test, when the project sets it, is used as written. When it does not, the limit for this build is three times
# what the baseline took, and never under 300 seconds (whole_suite.limit_seconds). Before the baseline has run, the audit's own
# measured run sets it the same way, and with nothing measured the first run may take 900 seconds. A run the limit stopped
# (exit code 124) is never called a failing test: every step that meets one says it was stopped, by what, and what to set.

DEFAULT_TEST_LIMIT = 300
FIRST_RUN_LIMIT = 900
LIMIT_WARNING_SHARE = 0.6
LIMIT_CODE = "suite-time-limit"


def set_test_limit(cell: Cell) -> Optional[int]:
    """audit.timeouts.test in .factory/config.json, when the project set it to a positive number of seconds."""
    timeouts = cell.section("audit").get("timeouts")
    value = timeouts.get("test") if isinstance(timeouts, dict) else None
    if isinstance(value, (int, float)) and not isinstance(value, bool) and value > 0:
        return int(value)
    return None


def whole_suite_record(cell: Cell) -> Dict[str, Any]:
    """This checkout's whole_suite record (build.json, or a lane's lane.json), made empty when there is none yet."""
    record = cell.state.get("whole_suite")
    if not isinstance(record, dict):
        record = {}
        cell.state["whole_suite"] = record
    return record


def suite_limit(cell: Cell) -> int:
    """How long one whole-suite run may take in this build, in seconds."""
    given = set_test_limit(cell)
    if given:
        return given
    recorded_limit = (cell.state.get("whole_suite") or {}).get("limit_seconds") if isinstance(cell.state.get("whole_suite"), dict) else None
    if isinstance(recorded_limit, (int, float)) and recorded_limit > 0:
        return int(recorded_limit)
    report = load_json(cell.project / ".factory" / "audit-report.json", {}) or {}
    audited = ((report.get("commands") or {}).get("test") or {}) if isinstance(report, dict) else {}
    seconds = audited.get("seconds") if isinstance(audited, dict) and audited.get("status") == "pass" else None
    if isinstance(seconds, (int, float)) and seconds > 0:
        return max(DEFAULT_TEST_LIMIT, int(round(3 * seconds + 0.5)))
    return FIRST_RUN_LIMIT


def limit_after_baseline(cell: Cell, seconds: Any) -> int:
    """The limit for the rest of this build, once the baseline has run: the project's setting, or three times the baseline."""
    given = set_test_limit(cell)
    if given:
        return given
    measured = seconds if isinstance(seconds, (int, float)) else 0
    return max(DEFAULT_TEST_LIMIT, int(round(3 * measured + 0.5)))


def record_whole_run(cell: Cell, result: Dict[str, Any]) -> None:
    """Count a whole-suite run in this checkout's whole_suite record. A run the limit stopped counts, but does not say how long
    a full run takes, nor move the moment of the last full run."""
    record = whole_suite_record(cell)
    record["runs"] = int(record.get("runs") or 0) + 1
    record["seconds_total"] = round(float(record.get("seconds_total") or 0) + float(result.get("seconds") or 0), 1)
    if result.get("exit_code") == 124:
        return
    record["last_at"] = now()
    record["last_seconds"] = result.get("seconds")
    record["last_passed"] = bool(result.get("passed"))
    record.pop("after_main", None)


def mark_whole_suite_due(cell: Cell, merge: Dict[str, Any]) -> None:
    """After main is brought into the branch between tasks, the next green or done step runs the whole suite (0.36.0's checkpoint
    record, whole_suite): the ticket's tests alone cannot say whether what main brought still fits."""
    whole_suite_record(cell)["after_main"] = merge.get("merge_commit") or True


def duration_words(seconds: Any) -> str:
    """A number of seconds as a person says it: 40 seconds, 4 minutes, 1 hour 5 minutes."""
    if not isinstance(seconds, (int, float)):
        return "an unknown time"
    if seconds < 1:
        return "under a second"
    seconds = int(round(seconds))
    if seconds < 90:
        return f"{seconds} second{'s' if seconds != 1 else ''}"
    minutes = int(round(seconds / 60.0))
    if minutes < 90:
        return f"{minutes} minutes"
    hours, rest = divmod(minutes, 60)
    return f"{hours} hour{'s' if hours != 1 else ''}" + (f" {rest} minute{'s' if rest != 1 else ''}" if rest else "")


def limit_words(cell: Cell, result: Dict[str, Any], again: str, what: str = "the whole suite") -> str:
    """What a step says when the time limit stopped its run: not a test failure, how long the last full run took, the setting."""
    limit = result.get("limit_seconds") if isinstance(result.get("limit_seconds"), (int, float)) else suite_limit(cell)
    last = (cell.state.get("whole_suite") or {}).get("last_seconds") if isinstance(cell.state.get("whole_suite"), dict) else None
    if not isinstance(last, (int, float)):
        parent = getattr(cell, "cell", None)
        last = ((parent.state.get("whole_suite") or {}).get("last_seconds")) if isinstance(parent, Cell) and isinstance(parent.state.get("whole_suite"), dict) else None
    took = (f"The last full run of the whole suite took {duration_words(last)}." if isinstance(last, (int, float))
            else "No full run of the whole suite has finished in this build yet.")
    suggest = more_time(limit, last)
    return (f"{what[0].upper() + what[1:]} was stopped at {int(limit)} seconds by the time limit for one run, so this is not a test failure and "
            f"nothing was judged or committed. {took} Give it more time: set audit.timeouts.test in .factory/config.json (to {suggest} seconds, "
            f"say), then {again}.")


# ---------------------------------------------------------------- suspected flaky tests
#
# A whole-suite run that must pass and fails only in tests outside the files this ticket has changed is run once more. A pass
# then carries on, and the tests that failed and then passed are recorded as suspected flaky: in build.json's suspected_flaky
# (in a lane, in lane.json and on the task, which the join copies) and in the build report's suspected_flaky, for the
# reviewers and the merge station. A failure that names a test of the ticket's own, or that cannot be read test by test, is
# never run again. The failing tests are read from the runners' own summary lines (FAILING_LINES); a run whose output names
# none of them is treated as a real failure, as before.

FAILING_LINES = (
    # pytest's short summary: FAILED tests/test_x.py::T::test_y - ...
    ("file", re.compile(r"^(?:FAILED|ERROR) ([^\s:]+\.py)(::\S+)?", re.MULTILINE)),
    # unittest: FAIL: test_y (tests.test_x.T) or (tests.test_x.T.test_y) on 3.11 and later
    ("module", re.compile(r"^(?:FAIL|ERROR): (\w+) \(([\w.]+)\)", re.MULTILINE)),
    # Jest and Vitest: FAIL  src/a.test.ts (> suite > test)
    ("file", re.compile(r"^\s*FAIL\s+([^\s>]+\.[cm]?[jt]sx?)\b(.*)$", re.MULTILINE)),
    # Playwright: 1) [chromium] › tests/a.spec.ts:10:5 › name
    ("file", re.compile(r"^\s*\d+\) \[[^\]]+\] › ([^\s:]+\.[cm]?[jt]sx?):\d+(?::\d+)? › (.+)$", re.MULTILINE)),
    # go test: FAIL<TAB>example.com/mod/pkg<TAB>0.01s
    ("package", re.compile(r"^FAIL\s+(\S+)\s+[\d.]+s\s*$", re.MULTILINE)),
)


def module_file(cell: Cell, dotted: str) -> Optional[str]:
    """The test file a unittest module path names (tests.test_x.T.test_y, or test_x.T when discovery starts in tests/), or None."""
    parts = dotted.split(".")
    if parts[:2] == ["unittest", "loader"]:
        return None
    listed = [name for name in git(cell.work, "ls-files", "-z", "--cached", "--others", "--exclude-standard").stdout.split("\0") if name.endswith(".py")]
    for size in range(len(parts), 0, -1):
        tail = "/".join(parts[:size]) + ".py"
        found = [name for name in listed if name == tail or name.endswith("/" + tail)]
        if len(found) == 1:
            return found[0]
        if found:
            return None
    return None


def go_folder(cell: Cell, package: str) -> Optional[str]:
    """The folder of the checkout a Go package's import path names, from go.mod's module line."""
    try:
        text = (cell.work / "go.mod").read_text(encoding="utf-8", errors="replace")
    except OSError:
        return None
    module = re.search(r"^module\s+(\S+)", text, re.MULTILINE)
    if not module or not (package == module.group(1) or package.startswith(module.group(1) + "/")):
        return None
    return package[len(module.group(1)):].lstrip("/") or "."


def failing_tests(cell: Cell, output: str) -> Optional[List[Dict[str, Any]]]:
    """The tests a failed run names, each with its file (or, for Go, its package's folder), or None when they cannot all be read."""
    found: List[Dict[str, Any]] = []
    for how, pattern in FAILING_LINES:
        for match in pattern.finditer(output or ""):
            if how == "file":
                rest = (match.group(2) or "").strip() if match.lastindex and match.lastindex >= 2 else ""
                found.append({"name": match.group(1) + (rest if rest.startswith("::") else (" > " + rest.lstrip("> ").strip() if rest else "")),
                              "file": match.group(1)})
            elif how == "module":
                test, dotted = match.group(1), match.group(2)
                where = module_file(cell, dotted if not dotted.endswith("." + test) else dotted[:-len(test) - 1])
                if where is None and dotted.startswith("unittest.loader"):
                    where = module_file(cell, test)  # a module that could not be loaded: its name is the test's
                found.append({"name": f"{dotted}.{test}" if not dotted.endswith("." + test) else dotted, "file": where})
            else:
                found.append({"name": match.group(1), "folder": go_folder(cell, match.group(1))})
    unique = list({json.dumps(item, sort_keys=True): item for item in found}.values())
    if not unique or any(item.get("file") is None and item.get("folder") is None for item in unique):
        return None
    return unique


def own_files(cell: Cell) -> set:
    """Every file this ticket has changed so far, committed or not, and every test file it committed."""
    try:
        names = set(ticket_files(cell))
    except Exception:  # noqa: BLE001 - before any change (the start's baseline) there is nothing of the ticket's
        names = set()
    names |= set(changed_files(cell)) | set(recorded(cell, "test_files") or [])
    return {name for name in names if name}


def outside_ticket(cell: Cell, failing: Sequence[Dict[str, Any]]) -> bool:
    """True when no failing test is in a file (or, for Go, a package folder) this ticket has changed."""
    mine = own_files(cell)
    for item in failing:
        if item.get("file") and item["file"] in mine:
            return False
        if item.get("folder") is not None:
            folder = "" if item["folder"] == "." else item["folder"].rstrip("/") + "/"
            if any(name.startswith(folder) and "/" not in name[len(folder):] for name in mine):
                return False
    return True


def more_time(limit: Any, last: Any) -> int:
    """The limit MACH proposes after a whole suite was stopped by its limit, or ran close to it: 3 times the last full run, rounded up
    to a whole minute, or 3 times the limit when no full run is known. `/mach decide` proposes the same number (decide.suite_time_facts)."""
    base = last if isinstance(last, (int, float)) and not isinstance(last, bool) and last > 0 else limit
    return int(-(-(float(base) * 3) // 60) * 60)


def run_suite_to_pass(cell: Cell, step: str, task: Optional[Dict[str, Any]] = None, light: Optional[Dict[str, Any]] = None) -> Dict[str, Any]:
    """The whole suite, for a step that needs it to pass. A failure only in tests outside the ticket's changes is run once more;
    a pass then is recorded as suspected flaky (record_flaky) and returned, with `suspected_flaky` on it. `light`: run_tests."""
    first = run_tests(cell, light)
    if first["passed"] or first["exit_code"] == 124 or environment_fault(first):
        return first
    failing = failing_tests(cell, first.get("output") or "")
    if failing is None or not outside_ticket(cell, failing):
        return first
    second = run_tests(cell, light)
    if not second["passed"]:
        second["ran_twice"] = ("The whole suite failed in tests outside this ticket's changes and was run once more; it failed again, so it "
                               "is a real failure.")
        return second
    entry = {"step": step, "task": task.get("id") if task else None, "loop": cell.state.get("loop", 0), "at": now(),
             "command": first["command"], "ran_on": git(cell.work, "rev-parse", "HEAD").stdout.strip() or None,
             "tests": [{key: item[key] for key in ("name", "file", "folder") if item.get(key) is not None} for item in failing],
             "first_run": {"passed": False, "exit_code": first["exit_code"], "seconds": first["seconds"], "output_tail": first["output_tail"][-1500:]},
             "second_run": {"passed": True, "exit_code": second["exit_code"], "seconds": second["seconds"]},
             **({"lane": cell.lane} if cell.lane else {})}
    record_flaky(cell, entry, task)
    second["suspected_flaky"] = entry
    return second


def record_flaky(cell: Cell, entry: Dict[str, Any], task: Optional[Dict[str, Any]]) -> None:
    """Keep a suspected flaky run in the build state; in a lane also on the task, which the join copies into build.json."""
    cell.state.setdefault("suspected_flaky", []).append(entry)
    if task is not None and cell.lane:
        task.setdefault("suspected_flaky", []).append(entry)
    telemetry(cell.root, "gate.evaluated", "build", lambda: {"gate": f"build.{entry['step']}", "outcome": "pass",
                                                             "reason_code": "suspected-flaky", "overridden_by_reason": False,
                                                             "task": entry.get("task"), "tests": len(entry["tests"]),
                                                             **({"lane": cell.lane} if cell.lane else {})})


def flaky_words(result: Dict[str, Any]) -> str:
    """One sentence for a step's answer when its suite passed only on the second run; empty otherwise."""
    entry = result.get("suspected_flaky")
    if not entry:
        return ""
    names = [item["name"] for item in entry["tests"]]
    shown = ", ".join(names[:5]) + (f" and {len(names) - 5} more" if len(names) > 5 else "")
    return (f" The whole suite first failed in tests outside this ticket's changes ({shown}) and passed when run once more: recorded as "
            "suspected flaky for the reviewers.")


def flaky_report(cell: Cell) -> List[Dict[str, Any]]:
    """Every suspected flaky run of this build: the cell's own (build.json), and those a lane recorded on its tasks."""
    found = [entry for entry in cell.state.get("suspected_flaky") or [] if isinstance(entry, dict)]
    seen = {json.dumps(entry, sort_keys=True) for entry in found}
    for task in cell.state.get("tasks") or []:
        for entry in task.get("suspected_flaky") or []:
            if isinstance(entry, dict) and json.dumps(entry, sort_keys=True) not in seen:
                found.append(entry)
                seen.add(json.dumps(entry, sort_keys=True))
    return found


# ---------------------------------------------------------------- the setup command
#
# A ticket's checkout (a Git worktree under .factory/) starts with nothing installed. The project may record a setup command
# (build.commands.setup, or --setup-cmd) that installs what its tests need. It runs in a checkout before its first test run
# there, and again whenever the checkout's dependency manifests or lockfiles differ from when it last ran there: the
# fingerprint of those files is kept in the build state (build.json for the ticket's checkout, lane.json for a lane's). The
# join's worktree is new each time, so it is set up each time. The names mirror the run station's baseline.py.

SETUP_MANIFESTS = ("package.json", "pyproject.toml", "setup.py", "setup.cfg", "Pipfile", "go.mod", "Cargo.toml", "Gemfile", "pom.xml",
                   "build.gradle", "build.gradle.kts", "composer.json", "mix.exs", "pubspec.yaml", "Package.swift", "pnpm-workspace.yaml")
SETUP_LOCKFILES = ("package-lock.json", "yarn.lock", "pnpm-lock.yaml", "bun.lockb", "poetry.lock", "Pipfile.lock", "uv.lock", "go.sum", "Cargo.lock",
                   "Gemfile.lock", "composer.lock", "mix.lock", "pubspec.lock")
REQUIREMENTS_RE = re.compile(r"^requirements(?:[-_.][\w.-]*)?\.(?:txt|in)$")
VENDORED_RE = re.compile(r"(?:^|/)(?:node_modules|vendor|\.venv|venv)/")
DEFAULT_SETUP_TIMEOUT = 1800


def is_dependency_file(name: str) -> bool:
    """A dependency manifest or lockfile, at any depth (a workspace's packages each have one), never one inside installed code."""
    base = name.rsplit("/", 1)[-1]
    return (base in SETUP_MANIFESTS or base in SETUP_LOCKFILES or bool(REQUIREMENTS_RE.match(base))) and not VENDORED_RE.search(name)


def dependency_files(work: Path) -> List[str]:
    """The checkout's dependency files, tracked or new but not ignored (a task may add one), or those at its top when it is not a
    Git checkout."""
    listed = git(work, "ls-files", "-z", "--cached", "--others", "--exclude-standard")
    names = [name for name in listed.stdout.split("\0") if name] if listed.returncode == 0 else \
        [path.name for path in work.iterdir() if path.is_file()] if work.is_dir() else []
    return sorted(name for name in names if is_dependency_file(name))


def dependency_fingerprint(work: Path) -> str:
    """One digest of the dependency files' names and contents as they are in the checkout now."""
    digest = hashlib.sha256()
    for name in dependency_files(work):
        try:
            content = (work / name).read_bytes()
        except OSError:
            content = b"(missing)"
        digest.update(name.encode("utf-8") + b"\0" + hashlib.sha256(content).hexdigest().encode("ascii") + b"\n")
    return digest.hexdigest()


def checkout_identity(work: Path) -> Optional[int]:
    """Which checkout this is at its path: a worktree made again at the same path (a lane made fresh, say) has a new .git entry,
    and is set up again though its files are the same."""
    try:
        return (work / ".git").stat().st_ino
    except OSError:
        return None


def setup_command(cell: Cell) -> Optional[str]:
    """The setup command recorded for this build: a lane reads it from build.json, where set-commands writes it."""
    owner = getattr(cell, "cell", None)
    state = owner.state if isinstance(owner, Cell) else cell.state
    command = state.get("setup_cmd")
    return command if isinstance(command, str) and command.strip() else None


def setup_timeout(cell: Cell) -> int:
    """build.timeouts.setup (or audit.timeouts.setup) in .factory/config.json, in seconds; installs are slow, so the default is generous."""
    for section in ("build", "audit"):
        timeouts = cell.section(section).get("timeouts")
        value = timeouts.get("setup") if isinstance(timeouts, dict) else None
        if isinstance(value, (int, float)) and not isinstance(value, bool) and value > 0:
            return int(value)
    return DEFAULT_SETUP_TIMEOUT


def setup_hint(ticket_id: str) -> str:
    return f'build.py set-commands {ticket_id} --setup-cmd "<command>" --reason "<why>"'


def setup_failed_words(cell: Cell, command: str, why: str, tail: str, at_start: bool) -> str:
    """The refusal when the setup command fails: it was the setup, not the tests or the plan, and both ways forward."""
    again = (f"run the start again (build.py start {cell.ticket_id}), which runs the setup command first" if at_start else
             "run the same step again, which runs the setup command first")
    change = (f'start with another one: build.py start {cell.ticket_id} --setup-cmd "<command>", or set build.commands.setup in .factory/config.json'
              if at_start else "change it: " + setup_hint(cell.ticket_id))
    return (f"The setup command ({command}) did not finish in the ticket's checkout at {cell.work}: {why}. The tests were not run, so this says "
            f"nothing about the tests or the plan. Nothing else was recorded. If it failed for a passing reason (a network error, say), {again}. "
            f"If the command is wrong, {change}.\n{tail}").rstrip()


def ensure_setup(cell: Cell, save: bool = True, force: bool = False, at_start: bool = False) -> Optional[Dict[str, Any]]:
    """Run the recorded setup command in this checkout when it has not run there yet with these dependency files (or `force`).
    Returns what ran, or None when nothing needed to. A failure refuses with its own code, setup-failed."""
    command = setup_command(cell)
    if command is None:
        return None
    work = cell.work
    fresh_checkout = isinstance(cell, Checkout)  # the join's worktree: made new for each join
    runs = cell.state.get("setup_runs") if isinstance(cell.state.get("setup_runs"), dict) else {}
    last = runs.get(str(work)) if isinstance(runs.get(str(work)), dict) else {}
    if (not force and not fresh_checkout and last.get("command") == command and last.get("checkout") == checkout_identity(work)
            and last.get("fingerprint") == dependency_fingerprint(work)):
        return None
    try:
        ran = run_command(cell, command, setup_timeout(cell))
    except BuildError as exc:
        raise BuildError(setup_failed_words(cell, command, str(exc).rstrip("."), "", at_start), code="setup-failed")
    if not ran["passed"]:
        why = (f"it was still running after {setup_timeout(cell)} seconds (build.timeouts.setup in .factory/config.json sets how long it may take)"
               if ran["exit_code"] == 124 else f"it ended with exit code {ran['exit_code']}")
        raise BuildError(setup_failed_words(cell, command, why, ran["output_tail"][-1500:], at_start), code="setup-failed")
    record = {"command": command, "fingerprint": dependency_fingerprint(work), "files": dependency_files(work), "checkout": checkout_identity(work),
              "at": now(), "seconds": ran["seconds"]}
    if fresh_checkout:
        return record
    runs[str(work)] = record
    cell.state["setup_runs"] = runs
    if isinstance(cell, Lane):
        cell.save()
    elif save:
        cell.save()
    return record


# What a test run prints when the checkout lacks a tool or a dependency, not when a test fails. Kept short: each is a runner or
# an import that cannot be found at all, said by the shell, make, Node or Python. Read only on the start's baseline, where
# nothing has changed yet, so a module that cannot be found is the checkout's, never a test written ahead of its code.
ENVIRONMENT_FAULT_RE = re.compile(
    r"command not found"
    r"|^(?:[\w./-]*sh|env|make(?:\[\d+\])?)(?::| \d+:| line \d+:)(?:[^\n]*?:)? (?:No such file or directory|not found)\s*$"
    r"|\bError 127\b"
    r"|Cannot find module ['\"]"
    r"|\bERR_MODULE_NOT_FOUND\b"
    r"|^(?:E\s+)?ModuleNotFoundError: No module named ",
    re.MULTILINE)


def environment_fault(result: Dict[str, Any]) -> Optional[str]:
    """The line that shows a failed test run could not find a tool or dependency, or None for an ordinary failure."""
    if result.get("passed"):
        return None
    text = str(result.get("output") or result.get("output_tail") or "")
    found = ENVIRONMENT_FAULT_RE.search(text)
    if found:
        start = text.rfind("\n", 0, found.start()) + 1
        end = text.find("\n", found.end())
        return " ".join(text[start:end if end != -1 else len(text)].split())[:300]
    if result.get("exit_code") == 127:
        return "the test command ended with exit code 127, which the shell gives for a command it cannot find"
    return None


def not_set_up_words(cell: Cell, evidence: str, tail: str) -> str:
    """The start's refusal when the baseline could not run for want of a tool or dependency in the ticket's checkout."""
    command = setup_command(cell)
    had = (f"The setup command ({command}) ran first and finished, so it does not install everything the tests need. Change it: start again "
           f'with build.py start {cell.ticket_id} --setup-cmd "<command>", or set build.commands.setup in .factory/config.json.' if command else
           "No setup command is recorded. Give the build one that installs what the project needs (make setup or pnpm install, say), and the "
           f'start runs it in the checkout before the tests: build.py start {cell.ticket_id} --setup-cmd "<command>", or set build.commands.setup '
           "in .factory/config.json.")
    return (f"The tests could not run in the ticket's checkout at {cell.work}: {evidence}. A tool or dependency the tests need is not installed "
            "there, so the checkout is not set up. That is not a failing test or a wrong plan. Nothing was recorded for this build, and the "
            f"readiness audit was not marked due. {had} If the test command itself is wrong ({cell.state.get('test_cmd')}), start again with "
            f"--test-cmd \"<command>\".\n{tail}").rstrip()


def baseline_run(cell: Cell) -> Dict[str, Any]:
    """The start's baseline run, with a checkout that is not set up named as such (code checkout-not-set-up), not as failing tests."""
    try:
        result = run_suite_to_pass(cell, "start")
    except BuildError as exc:
        if exc.code != "command-missing":
            raise
        raise BuildError(not_set_up_words(cell, str(exc).rstrip("."), ""), code="checkout-not-set-up")
    if result["exit_code"] == 124:
        raise BuildError(f"The baseline could not finish, so building cannot start. Nothing was recorded for this build. "
                         + limit_words(cell, result, f"start again (build.py start {cell.ticket_id})"), code=LIMIT_CODE)
    evidence = environment_fault(result)
    if evidence:
        raise BuildError(not_set_up_words(cell, evidence, result["output_tail"][-800:]), code="checkout-not-set-up")
    return result


TEST_FILE_RE = re.compile(r"(?:^|/)(?:test_[^/]*\.py|[^/]*_test\.py)$")


def test_file_template(cell: Cell) -> Optional[str]:
    """How this project runs only some Python test files: a command with a {files} place, or None when it cannot be known.

    The project's own setting wins (build.commands.test_file or audit.commands.test_file, which must contain
    {files}). Otherwise it is worked out for runners whose command line is known: Python's unittest and pytest.
    The other runners (Gradle, Maven, vitest or jest, go test, cargo test) are worked out by runner_commands."""
    for section in ("build", "audit"):
        commands = cell.section(section).get("commands")
        given = commands.get("test_file") if isinstance(commands, dict) else None
        if isinstance(given, str) and "{files}" in given:
            return given.strip()
    command = cell.state.get("test_cmd")
    try:
        argv = shlex.split(command) if isinstance(command, str) else []
    except ValueError:
        return None
    lead = []
    while argv and re.match(r"^[A-Za-z_][A-Za-z0-9_]*=", argv[0]):
        lead.append(argv.pop(0))
    if not argv:
        return None
    program = Path(argv[0]).name
    quoted = [shlex.quote(part) for part in lead]
    if re.fullmatch(r"python[0-9.]*", program) and "-m" in argv:
        at = argv.index("-m")
        module = argv[at + 1] if at + 1 < len(argv) else ""
        if module in ("unittest", "pytest"):
            return " ".join(quoted + [shlex.quote(part) for part in argv[:at + 2]] + ["{files}"])
    if program in ("pytest", "py.test"):
        return " ".join(quoted + [shlex.quote(argv[0]), "{files}"])
    return None


def calibrate_test_file(cell: Cell) -> Dict[str, Any]:
    """Decide once, at the start, whether running one test file on its own can be trusted in this project.

    It is trusted only if a test file that is already committed, and passes in the whole suite, also passes when
    run on its own. Otherwise a new test could fail on its own for a reason that is not the test (the runner cannot
    load it that way), and be counted as seen failing. With no such proof the whole suite is run for every step."""
    listed = git(cell.work, "ls-files").stdout.split("\n")
    known = sorted(name for name in listed if TEST_FILE_RE.search(name) and (cell.work / name).is_file())  # not one a sparse cell leaves out
    if not known:
        return {"trusted": False, "why": "no Python test file is committed yet to check a single-file run against"}
    # The project's own way first; then, for a test command of another shape (make test, a script), the two usual
    # ways to run a Python test file. Each is only a candidate: it is trusted only if it passes the check below.
    own = test_file_template(cell)
    candidates = [own] if own else [f"{shlex.quote(sys.executable)} -m unittest {{files}}", f"{shlex.quote(sys.executable)} -m pytest {{files}}"]
    timeout = min(120, suite_limit(cell))
    why = "no single-file command passed the check"
    for template in candidates:
        try:
            tried = run_command(cell, template.replace("{files}", shlex.quote(known[0])), timeout)
        except BuildError as exc:
            why = f"the single-file command could not run ({exc})"
            continue
        if tried["passed"]:
            cell.state["test_file_cmd"] = template
            check = {"trusted": True, "checked_with": known[0], "seconds": tried["seconds"], "command": template, "one_test_at_a_time": False}
            # Can one test be run on its own? Only for runners whose form is known, and only if a committed test passes that way.
            kind = "pytest" if re.search(r"(?:^|[\s/])(?:pytest|py\.test)(?:\s|$)", template) else "unittest" if "-m unittest" in template else None
            existing = tests_in((cell.work / known[0]).read_text(encoding="utf-8", errors="replace")) or {}
            first = next((test for test in sorted(existing) if kind == "pytest" or "." in test), None)
            if kind and first:
                cell.state["test_one"] = kind
                proof = run_one_test(cell, known[0], first, timeout)
                if proof is not None and proof["passed"]:
                    check["one_test_at_a_time"] = True
                else:
                    cell.state.pop("test_one", None)
            return check
        why = f"{known[0]} passes in the whole suite but not when run on its own, so single-file runs are not trusted here"
    return {"trusted": False, "why": why + "; set build.commands.test_file to name a command with {files}" if not own else why}


def tests_in(source: str) -> Optional[Dict[str, str]]:
    """Each test in a Python test file, as "Class.test_name" (or "test_name" at module level), with a fingerprint of its code."""
    import ast
    try:
        tree = ast.parse(source)
    except (SyntaxError, ValueError):
        return None
    found: Dict[str, str] = {}
    for node in tree.body:
        if isinstance(node, (ast.FunctionDef, ast.AsyncFunctionDef)) and node.name.startswith("test"):
            found[node.name] = ast.dump(node)
        elif isinstance(node, ast.ClassDef):
            for item in node.body:
                if isinstance(item, (ast.FunctionDef, ast.AsyncFunctionDef)) and item.name.startswith("test"):
                    found[f"{node.name}.{item.name}"] = ast.dump(item)
    return found


def tests_of_this_task(cell: Cell, files: Sequence[str]) -> Optional[List[Tuple[str, str]]]:
    """(file, test) for every test this task added or changed, or None when that cannot be read from the files.

    Several tasks often share one test file, and the suite may already be failing from an earlier task's tests. So the
    question "was this task's test seen failing?" is asked of this task's own tests, not of the file or the suite."""
    mine: List[Tuple[str, str]] = []
    for name in files:
        path = cell.work / name
        if not path.is_file():
            continue
        if not TEST_FILE_RE.search(name):
            return None  # the task changed something that is not a Python test file: judged the old way
        now_tests = tests_in(path.read_text(encoding="utf-8", errors="replace"))
        shown = git(cell.work, "show", f"HEAD:{name}")
        before = tests_in(shown.stdout) if shown.returncode == 0 else {}
        if now_tests is None or before is None:
            return None
        mine += [(name, test) for test, code in now_tests.items() if before.get(test) != code]
    return mine or None


def one_test_command(cell: Cell, name: str, test: str) -> Optional[str]:
    """The command that runs exactly one test, for the runners whose form is known; None otherwise."""
    template = cell.state.get("test_file_cmd")
    kind = cell.state.get("test_one")
    if not isinstance(template, str) or kind not in ("unittest", "pytest"):
        return None
    if kind == "pytest":
        return template.replace("{files}", shlex.quote(name + "::" + test.replace(".", "::")))
    if "." not in test:
        return None  # unittest does not collect a test function outside a class
    return template.replace("{files}", shlex.quote(name)) + " -k " + shlex.quote("*." + test)


NO_TESTS_RE = re.compile(r"\bRan 0 tests\b|NO TESTS RAN|no tests ran|collected 0 items", re.IGNORECASE)


def run_one_test(cell: Cell, name: str, test: str, timeout: int) -> Optional[Dict[str, Any]]:
    """One test run on its own: passed or failed, or None when the runner found no such test (so nothing is known)."""
    command = one_test_command(cell, name, test)
    if command is None:
        return None
    done = run_command(cell, command, timeout)
    if NO_TESTS_RE.search(done["output"]) or done["exit_code"] in (5, 124):
        return None
    return done


def run_this_tasks_tests(cell: Cell, files: Sequence[str]) -> Optional[Dict[str, Any]]:
    """Each of this task's tests run on its own: which fail and which already pass. None when that cannot be done."""
    mine = tests_of_this_task(cell, files)
    if not mine or len(mine) > 40 or cell.state.get("test_one") not in ("unittest", "pytest"):
        return None
    timeout = min(120, suite_limit(cell))
    failed, passed, seconds, output = [], [], 0.0, []
    for name, test in mine:
        done = run_one_test(cell, name, test, timeout)
        if done is None:
            return None
        seconds += done["seconds"]
        (passed if done["passed"] else failed).append(test)
        if not done["passed"]:
            output.append(done["output"])
    return {"failed": failed, "passed": passed, "seconds": round(seconds, 1), "output": "\n".join(output)}


# ---------------------------------------------------------------- focused runs and checkpoints (0.36.0)
#
# A task is judged by the tests that can tell whether it works, and the whole suite runs at checkpoints. `red` runs only the
# task's new or changed test files; `green` and `done` run the ticket's tests (every test file this ticket has added or changed
# so far). The whole suite runs at the baseline, the last step of each lane, the join, the finish, and at a green or done when
# it is due: when the time since the last whole run is at least CHECKPOINT_SHARE times what that run took, when it last
# failed, or when it takes under ALWAYS_WHOLE_SECONDS. build.suite "every-task" in .factory/config.json runs it at every
# green and done, as before 0.36.0. Where no focused run can be trusted for a task's files, the whole suite runs, as before.
#
# A runner recognises a test file by its path and gives the command that runs it alone. Each runner is checked once (it is
# trusted only if a committed test file, which passes in the whole suite, also passes when run alone) and only when the
# ticket first needs it; the result is kept in build.json's `focused`. build.commands.test_file with {files} wins for every
# runner. MACH never adds --rerun, --rerun-tasks, clean or --no-build-cache to a Gradle or Maven command.

SCOPE_NEW, SCOPE_TICKET, SCOPE_WHOLE = "new tests only", "the ticket's tests", "whole suite"
SUITE_MODES = ("checkpoints", "every-task")
CHECKPOINT_SHARE = 10
ALWAYS_WHOLE_SECONDS = 5.0
STRUGGLING_TRIES = 3
ASSUMED_TASK_SECONDS = 300  # for the start's estimate only: the builder's own work on one task, between its test runs
RUNNER_NAMES = {"python": "Python", "gradle": "Gradle", "maven": "Maven", "javascript": "JavaScript or TypeScript", "go": "Go", "rust": "Rust",
                "other": "build.test_file_pattern"}
FOCUSED_SETTING = "build.commands.test_file in .factory/config.json (a command with {files} that runs only the test files named)"
GRADLE_BUILD = ("build.gradle", "build.gradle.kts")
GRADLE_SETTINGS = ("settings.gradle", "settings.gradle.kts")
JVM_FILE_RE = re.compile(r"\.(?:java|kt|groovy)$")
JVM_NAME_RE = re.compile(r"(?:Tests?\.(?:java|kt|groovy)|IT\.(?:java|kt)|Spec\.groovy)$")
JVM_MARK_RE = re.compile(r"@(?:Test|ParameterizedTest|RepeatedTest|TestFactory|TestTemplate)\b|\bextends\s+(?:Specification|TestCase)\b"
                         r"|:\s*(?:StringSpec|FunSpec|DescribeSpec|BehaviorSpec|ShouldSpec|FreeSpec|WordSpec|FeatureSpec|ExpectSpec|AnnotationSpec)\s*\(")
JVM_ABSTRACT_RE = re.compile(r"\babstract\s+class\b")
JS_TEST_RE = re.compile(r"(?:^|/)(?:[^/]+\.(?:test|spec)\.[cm]?[jt]sx?|__tests__/(?:[^/]+/)*[^/]+\.[cm]?[jt]sx?)$")
JS_OTHER_RUNNER_RE = re.compile(r"""['"](?:@playwright/test|cypress)['"]""")
GO_TEST_RE = re.compile(r"(?:^|/)[^/]+_test\.go$")
RUST_TEST_RE = re.compile(r"(?:^|/)tests/[^/]+\.rs$")
# A file that looks like a test by its name, in a language no runner here can run alone: it keeps a task on the whole suite.
TEST_NAME_RE = re.compile(r"(?:^|/)(?:test_[^/]*|[^/]*(?:_test|_spec|\.test|\.spec|Test|Tests|Spec|IT))"
                          r"\.(?:py|rb|js|jsx|ts|tsx|mjs|cjs|java|kt|kts|groovy|scala|go|rs|swift|cs|php|exs?|dart|cpp|cc|c|m)$")
NOTHING_RAN_RE = re.compile(NO_TESTS_RE.pattern + r"|\bno test files\b|no tests to run|No tests found|No test files found|\brunning 0 tests\b",
                            re.IGNORECASE)


def suite_mode(cell: Cell) -> str:
    """build.suite in .factory/config.json, else what the start recorded, else "checkpoints"."""
    given = cell.section("build").get("suite")
    if given in SUITE_MODES:
        return str(given)
    stored = recorded(cell, "suite_mode")
    return str(stored) if stored in SUITE_MODES else "checkpoints"


def configured_template(cell: Cell) -> Optional[str]:
    """build.commands.test_file (or audit.commands.test_file) when it holds {files}."""
    for section in ("build", "audit"):
        commands = cell.section(section).get("commands")
        given = commands.get("test_file") if isinstance(commands, dict) else None
        if isinstance(given, str) and "{files}" in given:
            return given.strip()
    return None


def configured_pattern(cell: Cell) -> Optional[Any]:
    """build.test_file_pattern, a regular expression for test files of a kind no runner here knows; used only with the setting."""
    given = cell.section("build").get("test_file_pattern")
    if not isinstance(given, str) or not given.strip():
        return None
    try:
        return re.compile(given)
    except re.error:
        return None


def folder_of(cell: Cell, folder: str) -> Path:
    return cell.work / folder if folder else cell.work


def nearest_up(cell: Cell, name: str, markers: Sequence[str]) -> Optional[str]:
    """The nearest folder at or above `name`'s folder (relative to the checkout, "" for its root) that holds one of `markers`."""
    parts = Path(name).parts[:-1]
    for size in range(len(parts), -1, -1):
        folder = "/".join(parts[:size])
        if any((folder_of(cell, folder) / marker).is_file() for marker in markers):
            return folder
    return None


def within(inner: str, outer: str) -> bool:
    return outer == "" or inner == outer or inner.startswith(outer + "/")


def relative_to(inner: str, outer: str) -> str:
    return inner if outer == "" else inner[len(outer):].lstrip("/")


def read_text(cell: Cell, name: str) -> Optional[str]:
    try:
        return (cell.work / name).read_text(encoding="utf-8", errors="replace")
    except OSError:
        return None


def test_kind(cell: Cell, name: str, read: bool = True) -> Optional[str]:
    """Which runner runs this test file alone: "python", "gradle", "maven", "javascript", "go", "rust", "other" (it matches
    build.test_file_pattern), "unknown" (it looks like a test no runner here knows), or None (not a test file: a helper, a
    fixture, or code). `read` looks inside a file that exists (a JVM test class, a Playwright test)."""
    if TEST_FILE_RE.search(name):
        return "python"
    if JVM_FILE_RE.search(name) and (JVM_NAME_RE.search(name) or "/src/test/" in "/" + name):
        text = read_text(cell, name) if read else None
        if text is not None and (not JVM_MARK_RE.search(text) or JVM_ABSTRACT_RE.search(text)):
            return None  # a helper or an abstract base class: nothing to run on its own
        if nearest_up(cell, name, GRADLE_BUILD) is not None:
            return "gradle"
        if nearest_up(cell, name, ("pom.xml",)) is not None:
            return "maven"
        return "unknown"
    if JS_TEST_RE.search(name):
        text = read_text(cell, name) if read else None
        return "unknown" if text is not None and JS_OTHER_RUNNER_RE.search(text) else "javascript"
    if GO_TEST_RE.search(name):
        return "go"
    if RUST_TEST_RE.search(name):
        crate = str(Path(name).parent.parent).replace("\\", "/")
        return "rust" if (folder_of(cell, "" if crate == "." else crate) / "Cargo.toml").is_file() else "unknown"
    pattern = configured_pattern(cell) if configured_template(cell) else None
    if pattern is not None and pattern.search(name):
        return "other"
    if TEST_NAME_RE.search(name):
        return "unknown"
    return None


def jvm_class(cell: Cell, name: str) -> Optional[str]:
    """A JVM test file's fully qualified class name: its package line and its file name."""
    text = read_text(cell, name)
    if text is None:
        return None
    package = re.search(r"^\s*package\s+([\w.]+)", text, re.MULTILINE)
    stem = Path(name).stem
    return f"{package.group(1)}.{stem}" if package else stem


def package_json(cell: Cell, folder: str) -> Dict[str, Any]:
    data = load_json(folder_of(cell, folder) / "package.json", {})
    return data if isinstance(data, dict) else {}


def js_tool(cell: Cell, folder: str) -> Optional[str]:
    """vitest or jest, from the package.json of `folder` or of a folder above it (a workspace's root)."""
    parts = folder.split("/") if folder else []
    for size in range(len(parts), -1, -1):
        data = package_json(cell, "/".join(parts[:size]))
        deps: Dict[str, Any] = {}
        for key in ("dependencies", "devDependencies"):
            if isinstance(data.get(key), dict):
                deps.update(data[key])
        for tool in ("vitest", "jest"):
            if tool in deps:
                return tool
    return None


def js_exec(cell: Cell, folder: str) -> List[str]:
    """How to run a package's own tool: pnpm exec or yarn when a lockfile shows that manager, else npx."""
    parts = folder.split("/") if folder else []
    for size in range(len(parts), -1, -1):
        base = folder_of(cell, "/".join(parts[:size]))
        if (base / "pnpm-lock.yaml").is_file():
            return ["pnpm", "exec"]
        if (base / "yarn.lock").is_file():
            return ["yarn"]
        if (base / "package-lock.json").is_file():
            return ["npx"]
    return ["npx"]


def joined(parts: Sequence[str]) -> str:
    return " ".join(shlex.quote(part) for part in parts)


def runner_commands(cell: Cell, kind: str, files: Sequence[str]) -> Tuple[Optional[List[Dict[str, str]]], str]:
    """The commands that run exactly these test files of one runner, each with the folder it runs in; or None and why."""
    names = sorted(set(files))
    template = configured_template(cell)
    if template:
        return [{"kind": kind, "command": template.replace("{files}", joined(names)), "folder": ""}], ""
    if kind == "python":
        python = recorded(cell, "test_file_cmd")
        if not isinstance(python, str):
            return None, "no checked command runs one Python test file on its own"
        return [{"kind": kind, "command": python.replace("{files}", joined(names)), "folder": ""}], ""
    if kind == "gradle":
        roots: Dict[str, Dict[str, List[str]]] = {}
        for name in names:
            build_dir = nearest_up(cell, name, GRADLE_BUILD)
            settings = nearest_up(cell, name, GRADLE_SETTINGS)
            if build_dir is None:
                return None, f"no build.gradle is above {name}"
            root = settings if settings is not None and within(build_dir, settings) else build_dir
            found = jvm_class(cell, name)
            if not found:
                return None, f"the class in {name} cannot be read"
            project = relative_to(build_dir, root)
            roots.setdefault(root, {}).setdefault(":" + project.replace("/", ":") if project else "", []).append(found)
        commands = []
        for root, projects in sorted(roots.items()):
            parts = ["./gradlew" if (folder_of(cell, root) / "gradlew").is_file() else "gradle"]
            for project, classes in sorted(projects.items()):
                parts.append(f"{project}:test")
                for found in sorted(set(classes)):
                    parts += ["--tests", found]
            commands.append({"kind": kind, "command": joined(parts), "folder": root})
        return commands, ""
    if kind == "maven":
        roots_m: Dict[str, Dict[str, List[str]]] = {}
        for name in names:
            module = nearest_up(cell, name, ("pom.xml",))
            if module is None:
                return None, f"no pom.xml is above {name}"
            parts_up = module.split("/") if module else []
            root = next(("/".join(parts_up[:size]) for size in range(0, len(parts_up) + 1)
                         if (folder_of(cell, "/".join(parts_up[:size])) / "pom.xml").is_file()), module)
            roots_m.setdefault(root, {}).setdefault(relative_to(module, root), []).append(Path(name).stem)
        commands = []
        for root, modules in sorted(roots_m.items()):
            parts = ["./mvnw" if (folder_of(cell, root) / "mvnw").is_file() else "mvn", "-q"]
            if "" not in modules:
                parts += ["-pl", ",".join(sorted(modules))]
            classes = sorted({found for found_list in modules.values() for found in found_list})
            parts += [f"-Dtest={','.join(classes)}", "-DfailIfNoTests=false", "-Dsurefire.failIfNoSpecifiedTests=false", "test"]
            commands.append({"kind": kind, "command": joined(parts), "folder": root})
        return commands, ""
    if kind == "javascript":
        packages: Dict[str, List[str]] = {}
        for name in names:
            package = nearest_up(cell, name, ("package.json",))
            if package is None:
                return None, f"no package.json is above {name}"
            packages.setdefault(package, []).append(relative_to(name, package))
        commands = []
        for package, inside in sorted(packages.items()):
            tool = js_tool(cell, package)
            if tool is None:
                return None, f"neither vitest nor jest is a dependency in {package + '/' if package else ''}package.json"
            parts = js_exec(cell, package) + [tool] + (["run"] if tool == "vitest" else []) + sorted(inside)
            commands.append({"kind": kind, "command": joined(parts), "folder": package})
        return commands, ""
    if kind == "go":
        modules_g: Dict[str, set] = {}
        for name in names:
            module = nearest_up(cell, name, ("go.mod",))
            if module is None:
                return None, f"no go.mod is above {name}"
            parent = str(Path(name).parent).replace("\\", "/")
            folder = relative_to("" if parent == "." else parent, module)
            modules_g.setdefault(module, set()).add("./" + folder if folder else ".")
        return [{"kind": kind, "command": joined(["go", "test"] + sorted(dirs)), "folder": module} for module, dirs in sorted(modules_g.items())], ""
    if kind == "rust":
        crates: Dict[str, List[str]] = {}
        for name in names:
            crate = str(Path(name).parent.parent).replace("\\", "/")
            crates.setdefault("" if crate == "." else crate, []).append(Path(name).stem)
        commands = []
        for crate, stems in sorted(crates.items()):
            parts = ["cargo", "test"]
            for stem in sorted(set(stems)):
                parts += ["--test", stem]
            commands.append({"kind": kind, "command": joined(parts), "folder": crate})
        return commands, ""
    return None, f"no runner here can run {', '.join(names[:3])} on its own"


def focused_allowed(cell: Cell) -> bool:
    """A focused run is judged against a committed test file that passes in the whole suite: only after a passing baseline,
    and never for a hardening ticket, whose suite may be failing or missing."""
    if recorded(cell, "hardening"):
        return False
    baseline = recorded(cell, "baseline_run")
    return isinstance(baseline, dict) and baseline.get("passed") is True


def focused_record(cell: Cell) -> Dict[str, Any]:
    record = cell.state.get("focused")
    if not isinstance(record, dict):
        record = {}
        cell.state["focused"] = record
    return record


def remember_python_check(cell: Cell, check: Dict[str, Any]) -> None:
    """The Python runner's check (test_file_check, made at the start) in build.json's `focused`, beside the other runners."""
    entry = {"trusted": bool(check.get("trusted"))}
    if entry["trusted"]:
        entry.update({key: check.get(key) for key in ("command", "checked_with", "seconds")})
    else:
        entry["why"] = check.get("why") or "it was not checked"
    focused_record(cell)["python"] = entry


def committed_tests_of(cell: Cell, kind: str) -> List[str]:
    """Committed test files of one runner that this checkout holds, in name order."""
    listed = [name for name in git(cell.work, "ls-files").stdout.split("\n") if name]
    return [name for name in sorted(listed) if (cell.work / name).is_file() and test_kind(cell, name) == kind]


def calibrate_kind(cell: Cell, kind: str) -> Dict[str, Any]:
    """Check once whether one runner's single-file run can be trusted here: a committed test file of that runner, which passes
    in the whole suite, must pass and run tests when run alone. Kept in build.json's `focused`."""
    if kind == "python":
        check = calibrate_test_file(cell)
        cell.state["test_file_check"] = check
        remember_python_check(cell, check)
        return focused_record(cell)["python"]
    name = RUNNER_NAMES.get(kind, kind)
    if kind == "unknown":
        entry: Dict[str, Any] = {"trusted": False, "why": "no runner here can run such a test file on its own"}
    else:
        known = committed_tests_of(cell, kind)
        entry = {"trusted": False, "why": f"no {name} test file is committed yet to check a run of one file against"}
        if known:
            commands, why = runner_commands(cell, kind, [known[0]])
            if commands is None:
                entry = {"trusted": False, "why": why}
            else:
                try:
                    tried = run_focused(cell, commands, account=False)
                except BuildError as exc:
                    tried = None
                    entry = {"trusted": False, "why": f"the command that runs one {name} test file could not run ({exc})"}
                if tried is not None and tried["passed"] and not NOTHING_RAN_RE.search(tried["output"] or ""):
                    entry = {"trusted": True, "command": tried["command"], "checked_with": known[0], "seconds": tried["seconds"]}
                elif tried is not None:
                    entry = {"trusted": False, "why": f"{known[0]} passes in the whole suite but not when run on its own ({tried['command']})"}
    if not entry["trusted"]:
        entry["why"] = entry["why"] + "; set " + FOCUSED_SETTING
    focused_record(cell)[kind] = entry
    return entry


def runner_check(cell: Cell, kind: str) -> Dict[str, Any]:
    """This build's check of one runner, made now if the ticket has not needed that runner before."""
    known = focused_record(cell).get(kind)
    if isinstance(known, dict) and "trusted" in known:
        return known
    if kind == "python" and isinstance(recorded(cell, "test_file_check"), dict):
        remember_python_check(cell, recorded(cell, "test_file_check"))
        return focused_record(cell)["python"]
    return calibrate_kind(cell, kind)


def focused_plan(cell: Cell, files: Sequence[str], strict: bool) -> Tuple[Optional[List[Dict[str, str]]], str]:
    """The commands that run only these test files, one per runner (and per folder a runner runs from), or None and why.
    `strict` (red): every file must be a test file. Any file of a runner that cannot be trusted means no focused run."""
    if not focused_allowed(cell):
        return None, "no passing baseline to check a run of one test file against"
    groups: Dict[str, List[str]] = {}
    for name in sorted(set(files)):
        if not (cell.work / name).is_file():
            continue
        kind = test_kind(cell, name)
        if kind is None:
            if strict:
                return None, f"{name} is not a test file"
            continue
        if kind == "unknown":
            return None, f"{name} looks like a test file that no runner here can run on its own; set " + FOCUSED_SETTING
        groups.setdefault(kind, []).append(name)
    if not groups:
        return None, "no test file to run"
    plan: List[Dict[str, str]] = []
    for kind, names in sorted(groups.items()):
        check = runner_check(cell, kind)
        if not check.get("trusted"):
            return None, f"a run of one {RUNNER_NAMES.get(kind, kind)} test file cannot be trusted here: {check.get('why')}"
        commands, why = runner_commands(cell, kind, names)
        if commands is None:
            return None, why
        plan += commands
    return plan, ""


def run_focused(cell: Cell, plan: Sequence[Dict[str, str]], account: bool = True) -> Dict[str, Any]:
    """Run a focused plan's commands one after another, each in its folder; one result. `account` counts it in test_time."""
    timeout = suite_limit(cell)
    started = time.monotonic()
    outputs, ran, code = [], [], 0
    for item in plan:
        done = run_command(cell, item["command"], timeout, folder_of(cell, item.get("folder") or "") if item.get("folder") else None)
        ran.append((f"(in {item['folder']}) " if item.get("folder") else "") + item["command"])
        outputs.append(done["output"])
        if done["exit_code"] != 0 and code == 0:
            code = done["exit_code"]
        if done["exit_code"] == 124:
            break
    output = "\n".join(outputs)
    result = {"command": " && ".join(ran), "exit_code": code, "passed": code == 0, "seconds": round(time.monotonic() - started, 1),
              "output": output, "output_tail": output_excerpt(output), "limit_seconds": timeout}
    if account:
        count_focused(cell, result["seconds"])
    return result


def count_focused(cell: Cell, seconds: Any) -> None:
    """Count one focused run (a test file, or a test, run on its own) in this checkout's test_time."""
    record = cell.state.get("test_time") if isinstance(cell.state.get("test_time"), dict) else {}
    record["focused_runs"] = int(record.get("focused_runs") or 0) + 1
    record["focused_seconds"] = round(float(record.get("focused_seconds") or 0) + float(seconds or 0), 1)
    cell.state["test_time"] = record


def ticket_test_files(cell: Cell, files: Sequence[str]) -> List[str]:
    """The ticket's tests: every file its test tasks committed so far, and the open task's changed test files."""
    return sorted(set(recorded(cell, "test_files") or []) | {name for name in files if test_kind(cell, name) is not None})


def is_lane_last_step(cell: Cell, task: Dict[str, Any]) -> bool:
    if not cell.lane:
        return False
    pending = [t for t in cell.state.get("tasks") or [] if t.get("status") != "done"]
    return len(pending) == 1 and pending[0].get("id") == task.get("id")


def whole_suite_due(cell: Cell, task: Dict[str, Any]) -> Optional[str]:
    """Why a green or done step runs the whole suite now, or None when the ticket's tests judge it."""
    if suite_mode(cell) == "every-task":
        return "build.suite is every-task"
    if is_lane_last_step(cell, task):
        return "the last step of the lane"
    record = cell.state.get("whole_suite") if isinstance(cell.state.get("whole_suite"), dict) else {}
    last = record.get("last_seconds")
    if not isinstance(last, (int, float)):
        return "no whole run has finished in this build yet"
    if record.get("last_passed") is False:
        return "the last whole run failed"
    if record.get("after_main"):
        return "main was brought into the branch since the last whole run"
    if last < ALWAYS_WHOLE_SECONDS:
        return f"one whole run takes under {int(ALWAYS_WHOLE_SECONDS)} seconds"
    since = seconds_between(record.get("last_at") or recorded(cell, "started_at"), now())
    if since is None or since >= CHECKPOINT_SHARE * last:
        return (f"a checkpoint: {duration_words(since)} since the last whole run, which took {duration_words(last)}" if since is not None
                else "a checkpoint")
    return None


def focused_only_since(cell: Cell) -> List[str]:
    """The tasks that ran only the ticket's tests since the last whole run of this checkout."""
    record = cell.state.get("whole_suite") if isinstance(cell.state.get("whole_suite"), dict) else {}
    since = str(record.get("last_at") or "")
    return [t["id"] for t in cell.state.get("tasks") or [] if t.get("status") == "done" and (t.get("test_run") or {}).get("scope") == SCOPE_TICKET
            and str(t.get("at") or "") >= since]


def judge_step(cell: Cell, step: str, task: Dict[str, Any], files: Sequence[str]) -> Dict[str, Any]:
    """The run a green or done step is judged by: the ticket's tests, or the whole suite when it is due or nothing else can be
    trusted. A run the time limit stopped refuses with suite-time-limit, never as a failing test."""
    why = whole_suite_due(cell, task)
    plan = None
    if why is None:
        plan, not_focused = focused_plan(cell, ticket_test_files(cell, files), strict=False)
        if plan is None:
            why = "no focused run can be trusted: " + not_focused
    if plan is not None:
        result = run_focused(cell, plan)
        result["scope"] = SCOPE_TICKET
        if result["exit_code"] == 124:
            raise BuildError(f"{task['id']}: " + limit_words(cell, result, "run this step again", "the run of the ticket's tests"), code=LIMIT_CODE)
        return result
    earlier = focused_only_since(cell)
    light = checkpoint_light(cell, task, files)
    result = run_suite_to_pass(cell, step, task, light)
    result["scope"] = SCOPE_WHOLE
    result["why_whole"] = why
    note_checkpoint(cell, result, light, step, task)
    if result["exit_code"] == 124:
        raise BuildError(f"{task['id']}: " + limit_words(cell, result, "run this step again"), code=LIMIT_CODE)
    if not result["passed"] and earlier:
        result["since_words"] = (f" Since the last whole run, {', '.join(earlier)} ran only the ticket's tests, so a change there may be what "
                                 "broke a test outside them: look there first.")
    if not result["passed"] and heavy_words(result):
        result["since_words"] = (result.get("since_words") or "") + heavy_words(result)
    return result


def judged_words(result: Dict[str, Any], whole: str, ticket: str) -> str:
    return whole if result.get("scope") == SCOPE_WHOLE else ticket


# ---------------------------------------------------------------- the heavy tier and each test file's time (0.50.0)
#
# build.heavy_tests in .factory/config.json lists the project's slowest tests: each entry a test file glob, or {"tests": [globs],
# "guards": [globs]} where guards are the files those tests protect (a string entry guards only its own test files). A checkpoint's
# whole run (a green or done step's, judge_step: when due, at a lane's last step, at every step with build.suite every-task, or where no
# focused run can be trusted) leaves out every entry whose tests and guards no task touched since the last passing checkpoint (the plan's
# files and changed files of the tasks done since, whole_suite.heavy.settled naming those covered; the open task's plan files and changes). Everything else runs the test command as before: the
# baseline, red, the join, the finish, set-commands, and every other station (verify, merge, release qualification). Leaving files out
# is done on the runner's own command line (checkpoint_command); build.commands.test_checkpoint, when set, is the lighter command
# instead. Where neither can be done, the checkpoint runs the whole suite and build.json says why once (whole_suite.heavy.not_left_out).
# With the setting absent or an empty list nothing here writes anything, and every run is as before.
#
# Each whole run of the test command also keeps how long each test file took, read from the runner's own report and never from
# another run (suite_file_times): whole_suite.slowest (the ten slowest files and the run's seconds) and the run's result `slowest`
# (so the finish's run carries it into build-report.json's tests). Reading a report never fails a run: what cannot be read is skipped.

HEAVY_SETTING = "build.heavy_tests"
CHECKPOINT_SETTING = "build.commands.test_checkpoint"
SLOWEST_KEPT = 10
SUITE_REPORT = "suite-report"  # the runner's report of the last whole run, in the ticket's own folder (suite-report.json or .xml)
JS_CONFIGS = ("vitest.config", "vite.config", "vitest.workspace", "jest.config")
JS_CONFIG_ENDINGS = (".js", ".mjs", ".cjs", ".ts", ".mts", ".cts", ".json")
PYTEST_CONFIGS = ("pytest.ini", "pyproject.toml", "setup.cfg", "tox.ini")
RUNNER_CANNOT_LEAVE_OUT = {"gradle": "Gradle", "maven": "Maven", "go": "go test", "cargo": "cargo test"}
GO_PACKAGE_LINE_RE = re.compile(r"^(?:ok|FAIL)\s+(\S+)\s+([0-9.]+)s\b", re.MULTILINE)
SHELL_OPERATOR_RE = re.compile(r"[;&|<>`$()]")


def glob_regex(pattern: str) -> Any:
    """A test file glob over paths relative to the checkout: `*` and `?` within one folder, `**` across folders, `[...]` a set, and a
    trailing `/` for everything under a folder."""
    text = pattern.strip()
    text = text[2:] if text.startswith("./") else text
    text = text + "**" if text.endswith("/") else text
    out, index = [], 0
    while index < len(text):
        if text.startswith("**/", index):
            out.append("(?:.*/)?")
            index += 3
            continue
        if text.startswith("**", index):
            out.append(".*")
            index += 2
            continue
        char = text[index]
        close = text.find("]", index + 2) if char == "[" else -1
        if char == "*":
            out.append("[^/]*")
        elif char == "?":
            out.append("[^/]")
        elif close > 0:
            body = text[index + 1:close]
            negated = body.startswith("!")
            out.append("[" + ("^" if negated else "") + re.escape(body[1:] if negated else body).replace("\\-", "-") + "]")
            index = close + 1
            continue
        else:
            out.append(re.escape(char))
        index += 1
    return re.compile("^" + "".join(out) + "$")


def matches_any(name: str, globs: Sequence[str]) -> bool:
    return any(glob_regex(glob).match(name) for glob in globs)


def heavy_entries(cell: Cell) -> Tuple[List[Dict[str, Any]], Optional[str]]:
    """build.heavy_tests read: its usable entries ({"name", "tests", "guards"}) and one sentence when some of it could not be read."""
    given = cell.section("build").get("heavy_tests")
    if given is None or given == []:
        return [], None
    if not isinstance(given, list):
        return [], (f"{HEAVY_SETTING} in .factory/config.json is not a list, so no test is left out of a checkpoint run: write it as a list "
                    'of test file globs, or of {"tests": [<globs>], "guards": [<globs>]}.')
    entries: List[Dict[str, Any]] = []
    bad = 0
    for item in given:
        tests = [item] if isinstance(item, str) else item.get("tests") if isinstance(item, dict) else None
        guards = [] if isinstance(item, str) else item.get("guards", []) if isinstance(item, dict) else None
        if (not isinstance(tests, list) or not tests or not all(isinstance(glob, str) and glob.strip() for glob in tests)
                or not isinstance(guards, list) or not all(isinstance(glob, str) and glob.strip() for glob in guards)):
            bad += 1
            continue
        tests = [glob.strip() for glob in tests]
        entries.append({"name": ", ".join(tests), "tests": tests, "guards": [glob.strip() for glob in guards]})
    if not bad:
        return entries, None
    return entries, (f"{bad} of the {len(given)} entr{'y' if len(given) == 1 else 'ies'} in {HEAVY_SETTING} could not be read, so "
                     f"{'it leaves' if bad == 1 else 'they leave'} nothing out: each is a test file glob, or "
                     '{"tests": [<globs>], "guards": [<globs>]}; correct it in .factory/config.json.')


def heavy_record(cell: Cell) -> Dict[str, Any]:
    """whole_suite.heavy: what the heavy tier did in this checkout. Only made when build.heavy_tests is set."""
    whole = whole_suite_record(cell)
    record = whole.get("heavy")
    if not isinstance(record, dict):
        record = {}
        whole["heavy"] = record
    return record


def tracked_files(cell: Cell) -> List[str]:
    """Every file this checkout holds that Git does not ignore (committed, or new and not yet committed), in name order."""
    listed = git(cell.work, "ls-files", "--cached", "--others", "--exclude-standard").stdout.split("\n")
    return sorted({name for name in listed if name and (cell.work / name).is_file()})


def heavy_files(cell: Cell, entries: Sequence[Dict[str, Any]], listed: Optional[Sequence[str]] = None) -> Dict[str, List[str]]:
    """Each entry's test files in this checkout, by entry name."""
    names = tracked_files(cell) if listed is None else listed
    return {entry["name"]: [name for name in names if matches_any(name, entry["tests"])] for entry in entries}


def touched_since_passing(cell: Cell, task: Dict[str, Any], files: Sequence[str]) -> List[str]:
    """The files the work since the last passing checkpoint touched: the plan's files (and changed files) of each done task that no
    passing checkpoint has covered yet (whole_suite.heavy.settled), the open task's plan files, and the files it changed."""
    settled = set(heavy_record(cell).get("settled") or [])
    found = set(files) | set(task.get("files") or [])
    for item in cell.state.get("tasks") or []:
        if item.get("status") == "done" and item.get("id") not in settled:
            found |= set(item.get("files") or []) | set(item.get("files_changed") or [])
    return sorted(found)


def checkpoint_light(cell: Cell, task: Dict[str, Any], files: Sequence[str]) -> Optional[Dict[str, Any]]:
    """A checkpoint's plan for the heavy tier, or None when build.heavy_tests is not set: {"command": the lighter command, or None to run
    the whole suite; "left_out" and "included": entry names; "files": the test files left out; "words": a sentence to say once}."""
    entries, problem = heavy_entries(cell)
    if not entries and not problem:
        return None
    record = heavy_record(cell)
    words = ""
    if problem:
        record["problem"] = problem
        if not record.get("problem_said"):
            record["problem_said"] = True
            words = " " + problem
    if not entries:
        return {"command": None, "left_out": [], "included": [], "files": [], "words": words}
    touched = touched_since_passing(cell, task, files)
    owed = [entry for entry in entries if any(matches_any(name, entry["tests"] + entry["guards"]) for name in touched)]
    rest = [entry for entry in entries if entry not in owed]
    plan = {"command": None, "left_out": [], "included": [entry["name"] for entry in owed], "files": [], "words": words}
    if not rest:
        return plan
    listed = tracked_files(cell)
    keep = {name for names in heavy_files(cell, owed, listed).values() for name in names}
    leave_out = sorted({name for names in heavy_files(cell, rest, listed).values() for name in names} - keep)
    if not leave_out:
        return plan
    given = checkpoint_setting(cell)
    if given and owed:
        return plan  # the project's lighter command cannot run only some of the heavy tests: a task touched what one guards
    command, why = (given, "") if given else checkpoint_command(cell, leave_out)
    if command is None:
        if not record.get("not_left_out"):
            record["not_left_out"] = (f"the heavy tests were not left out of checkpoint runs, because {why}; to leave them out, set "
                                      f"{CHECKPOINT_SETTING} in .factory/config.json to a command that runs the suite without them")
        plan["included"] = [entry["name"] for entry in entries]
        return plan
    plan.update({"command": command, "left_out": [entry["name"] for entry in rest], "files": leave_out})
    return plan


def checkpoint_setting(cell: Cell) -> Optional[str]:
    """build.commands.test_checkpoint: the project's own lighter command for checkpoint runs, used only with build.heavy_tests."""
    commands = cell.section("build").get("commands")
    given = commands.get("test_checkpoint") if isinstance(commands, dict) else None
    return given.strip() if isinstance(given, str) and given.strip() else None


def suite_runner(cell: Cell, command: Any) -> Dict[str, Any]:
    """Which runner the whole-suite command runs, read from the command alone (and, for `npm test` and the like, the package.json script
    it names): {"runner": vitest, jest, pytest, unittest, gradle, maven, go, cargo or None for a wrapper such as make; "via": npm, pnpm
    or yarn when the command runs the runner through a package script; "args": the unittest arguments}."""
    try:
        argv = shlex.split(command) if isinstance(command, str) else []
    except ValueError:
        return {"runner": None}
    while argv and re.match(r"^[A-Za-z_][A-Za-z0-9_]*=", argv[0]):
        argv.pop(0)
    if not argv:
        return {"runner": None}
    program, rest = Path(argv[0]).name, argv[1:]
    if re.fullmatch(r"python[0-9.]*", program) and rest[:1] == ["-m"] and len(rest) > 1 and rest[1] in ("pytest", "unittest"):
        return {"runner": rest[1], "args": rest[2:]}
    if program in ("pytest", "py.test"):
        return {"runner": "pytest"}
    if program in ("vitest", "jest"):
        return {"runner": program}
    if program in ("npx", "bunx", "pnpm", "yarn"):
        for index, part in enumerate(rest[:3]):
            if Path(part).name in ("vitest", "jest") and all(word.startswith("-") or word == "exec" for word in rest[:index]):
                return {"runner": Path(part).name}
    if program in ("npm", "pnpm", "yarn") and (rest[:1] in (["test"], ["t"]) or rest[:2] == ["run", "test"]):
        scripts = package_json(cell, "").get("scripts")
        script = scripts.get("test") if isinstance(scripts, dict) else None
        try:
            words = shlex.split(script) if isinstance(script, str) and not SHELL_OPERATOR_RE.search(script) else []
        except ValueError:
            words = []
        if words and Path(words[0]).name in ("vitest", "jest"):
            return {"runner": Path(words[0]).name, "via": program}
        return {"runner": None}
    if program in ("gradle", "gradlew"):
        return {"runner": "gradle"}
    if program in ("mvn", "mvnw"):
        return {"runner": "maven"}
    if program == "go" and rest[:1] == ["test"]:
        return {"runner": "go"}
    if program == "cargo" and rest[:1] == ["test"]:
        return {"runner": "cargo"}
    return {"runner": None}


def appended(command: str, via: Optional[str], extra: Sequence[str]) -> str:
    """The command with more arguments for its runner. npm passes a script's arguments on only after `--`."""
    if not extra:
        return command
    try:
        has_marker = "--" in shlex.split(command)
    except ValueError:
        has_marker = False
    return command + (" --" if via == "npm" and not has_marker else "") + " " + joined(extra)


def js_regex(name: str) -> str:
    """A path as a JavaScript regular expression that matches exactly it."""
    return re.sub(r"([.^$*+?()\[\]{}|\\])", r"\\\1", name)


def js_config_texts(cell: Cell, stems: Sequence[str]) -> List[str]:
    """The text of each of the project's JavaScript test runner configs with one of these names, at the checkout's root."""
    found = []
    for stem in stems:
        for ending in JS_CONFIG_ENDINGS:
            text = read_text(cell, stem + ending) if (cell.work / (stem + ending)).is_file() else None
            if text is not None:
                found.append(text)
    return found


def unittest_files(cell: Cell, args: Sequence[str]) -> Optional[List[str]]:
    """The test files `python -m unittest` with these arguments discovers here, or None when the arguments are not a discovery that can
    be read (named modules, a -k filter)."""
    args = list(args)
    if args[:1] == ["discover"]:
        args = args[1:]
    elif args and not all(part.startswith("-") for part in args):
        return None
    start, pattern, positional = ".", "test*.py", []
    index = 0
    while index < len(args):
        part = args[index]
        if part in ("-s", "--start-directory", "-p", "--pattern", "-t", "--top-level-directory") and index + 1 < len(args):
            if part in ("-s", "--start-directory"):
                start = args[index + 1]
            elif part in ("-p", "--pattern"):
                pattern = args[index + 1]
            index += 2
            continue
        if part in ("-k",) or part.startswith("-k"):
            return None
        if not part.startswith("-"):
            positional.append(part)
        index += 1
    if positional:
        start = positional[0]
        pattern = positional[1] if len(positional) > 1 else pattern
    start = start.strip("/") if start not in (".", "./") else ""
    start = start[2:] if start.startswith("./") else start
    import fnmatch
    found = []
    for name in tracked_files(cell):
        if not within(name, start) or not fnmatch.fnmatchcase(Path(name).name, pattern) or not name.endswith(".py"):
            continue
        folders = Path(relative_to(name, start)).parts[:-1]
        if all((folder_of(cell, "/".join(filter(None, [start, *folders[:size + 1]]))) / "__init__.py").is_file() for size in range(len(folders))):
            found.append(name)
    return found


def checkpoint_command(cell: Cell, leave_out: Sequence[str]) -> Tuple[Optional[str], str]:
    """The test command with these test files left out, on the runner's own command line; or None and why that cannot be done here.
        vitest   --exclude <file>, once for each file (added to the project's own exclude)
        jest     --testPathIgnorePatterns, the project's own patterns (package.json's jest, else /node_modules/) and one for each file;
                 not when a jest.config file sets its own, which the command line would replace
        pytest   --ignore=<file>, once for each file
        unittest the checked command that runs some test files (test_file_cmd) with every file the discovery finds, less these
        Gradle, Maven, go test, cargo test, or a command MACH cannot read: not here (build.commands.test_checkpoint instead)"""
    command = cell.state.get("test_cmd")
    found = suite_runner(cell, command)
    runner = found.get("runner")
    if runner == "vitest":
        return appended(command, found.get("via"), [part for name in leave_out for part in ("--exclude", name)]), ""
    if runner == "jest":
        if any("testPathIgnorePatterns" in text for text in js_config_texts(cell, ("jest.config",))):
            return None, "the project's jest.config sets testPathIgnorePatterns, which jest's command line would replace"
        own = package_json(cell, "").get("jest")
        patterns = own.get("testPathIgnorePatterns") if isinstance(own, dict) else None
        patterns = [item for item in patterns if isinstance(item, str)] if isinstance(patterns, list) else ["/node_modules/"]
        return appended(command, found.get("via"), ["--testPathIgnorePatterns=" + item for item in patterns + ["/" + js_regex(name) + "$" for name in leave_out]]), ""
    if runner == "pytest":
        return appended(command, None, ["--ignore=" + name for name in leave_out]), ""
    if runner == "unittest":
        template = recorded(cell, "test_file_cmd")
        discovered = unittest_files(cell, found.get("args") or [])
        if not isinstance(template, str) or "-m unittest" not in template:
            return None, "no checked command runs some of the Python test files on their own here"
        if discovered is None:
            return None, f"MACH cannot tell which test files the test command ({command}) runs"
        kept = [name for name in discovered if name not in set(leave_out)]
        if not kept:
            return None, "every test file the suite runs is a heavy test"
        return template.replace("{files}", joined(kept)), ""
    if runner in RUNNER_CANNOT_LEAVE_OUT:
        return None, f"{RUNNER_CANNOT_LEAVE_OUT[runner]} cannot leave test files out by name on its command line"
    return None, f"MACH cannot tell which test runner the test command ({command}) runs"


def note_checkpoint(cell: Cell, result: Dict[str, Any], light: Optional[Dict[str, Any]], step: str, task: Dict[str, Any]) -> None:
    """What a checkpoint's whole run did with the heavy tier: on the result (`heavy`, and `heavy_words` to say once) and counted in
    whole_suite.heavy (left_out_runs, ran_at_checkpoints, checkpoints)."""
    if light is None:
        return
    if light.get("words"):
        result["heavy_words"] = light["words"]
    if result.get("passed") and (light.get("left_out") or light.get("included") or heavy_entries(cell)[0]):
        # Every task done so far, and this one, is covered: a later checkpoint asks only about the tasks after it.
        heavy_record(cell)["settled"] = sorted({str(t.get("id")) for t in cell.state.get("tasks") or [] if t.get("status") == "done"} | {str(task.get("id"))})
    if not light.get("left_out") and not light.get("included"):
        return
    result["heavy"] = {"left_out": list(light.get("left_out") or []), "included": list(light.get("included") or [])}
    if result.get("exit_code") == 124:
        return
    record = heavy_record(cell)
    if light.get("left_out"):
        record["left_out_runs"] = int(record.get("left_out_runs") or 0) + 1
    if light.get("included") and not record.get("not_left_out"):
        record["ran_at_checkpoints"] = int(record.get("ran_at_checkpoints") or 0) + 1
    record.setdefault("checkpoints", []).append({"task": task.get("id"), "step": step, "at": now(), "seconds": result.get("seconds"),
                                                 "left_out": result["heavy"]["left_out"], "included": result["heavy"]["included"],
                                                 **({"lane": cell.lane} if cell.lane else {})})


def fold_lane_heavy(whole: Dict[str, Any], own: Dict[str, Any]) -> None:
    """At the join: a lane's heavy tier (its whole_suite.heavy) added to build.json's: its counts, its checkpoints and why it could not
    leave the heavy tests out."""
    lane = own.get("heavy") if isinstance(own.get("heavy"), dict) else None
    if not lane:
        return
    record = whole.get("heavy") if isinstance(whole.get("heavy"), dict) else {}
    for key in ("left_out_runs", "ran_at_checkpoints"):
        if lane.get(key):
            record[key] = int(record.get(key) or 0) + int(lane.get(key) or 0)
    if lane.get("checkpoints"):
        record.setdefault("checkpoints", []).extend(lane["checkpoints"])
    for key in ("not_left_out", "light_seconds"):
        if lane.get(key) and not record.get(key):
            record[key] = lane[key]
    whole["heavy"] = record


def heavy_words(result: Dict[str, Any]) -> str:
    """The sentence a step says once about build.heavy_tests (an entry that could not be read); empty otherwise."""
    return str(result.get("heavy_words") or "")


def report_flags(cell: Cell, command: str) -> Tuple[str, Optional[Dict[str, Any]]]:
    """The test command with the runner's own report written to the ticket's own folder, when the runner can add it without changing
    what the run prints (beyond the line naming the file, which is taken out again) or its exit code; and where that report is.
        jest     --json --outputFile=<file>: the results go to the file, and jest prints what it printed before
        vitest   --reporter=default --reporter=json --outputFile.json=<file>: only when no vitest or vite config names its own reporters
        pytest   --junitxml=<file>: only when the project's pytest settings say nothing of junit
        Gradle, Maven: nothing added; the XML reports they write anyway are read. go test: its own lines. unittest: nothing per file."""
    found = suite_runner(cell, command)
    runner = found.get("runner")
    lane = getattr(cell, "lane", None)
    folder = cell.root / (f"{SUITE_REPORT}-{lane}" if lane else SUITE_REPORT)
    plan = {"runner": runner}
    try:
        words = shlex.split(command)
    except ValueError:
        return command, plan
    if runner == "jest" and not any(word.startswith(("--json", "--outputFile")) for word in words):
        path = Path(str(folder) + ".json")
        plan["path"] = str(path)
        return appended(command, found.get("via"), ["--json", "--outputFile=" + str(path)]), plan
    if runner == "vitest" and not any(word.startswith(("--reporter", "--outputFile")) for word in words) \
            and not any("reporters" in text or "outputFile" in text for text in js_config_texts(cell, JS_CONFIGS[:3])):
        path = Path(str(folder) + ".json")
        plan["path"] = str(path)
        return appended(command, found.get("via"), ["--reporter=default", "--reporter=json", "--outputFile.json=" + str(path)]), plan
    if runner == "pytest" and not any("junit" in word for word in words) \
            and not any("junit" in (read_text(cell, name) or "") for name in PYTEST_CONFIGS if (cell.work / name).is_file()):
        path = Path(str(folder) + ".xml")
        plan["path"] = str(path)
        return appended(command, None, ["--junitxml=" + str(path)]), plan
    return command, plan


def note_suite_run(cell: Cell, result: Dict[str, Any], report: Optional[Dict[str, Any]], started: float, light: Optional[Dict[str, Any]]) -> None:
    """After a whole run: the line naming the report file taken out of what it printed; each test file's time kept (the ten slowest,
    whole_suite.slowest, and the result's `slowest`) for a run of the test command; and, with build.heavy_tests set, the heavy tier's time
    (whole_suite.heavy). Never fails the run."""
    try:
        path = Path(report["path"]) if isinstance(report, dict) and report.get("path") else None
        if path is not None:
            for key in ("output", "output_tail"):
                if isinstance(result.get(key), str) and path.name in result[key]:
                    result[key] = "\n".join(line for line in result[key].split("\n") if path.name not in line)
        if result.get("exit_code") == 124:
            return
        lighter = isinstance(light, dict) and isinstance(light.get("command"), str)
        times = None if lighter or not isinstance(report, dict) else suite_file_times(cell, report, result.get("output") or "", started)
        if times:
            slowest = [{"file": name, "seconds": round(seconds, 1)} for name, seconds in sorted(times.items(), key=lambda pair: (-pair[1], pair[0]))[:SLOWEST_KEPT]]
            result["slowest"] = {"seconds": result.get("seconds"), "runner": report.get("runner"), "files": slowest}
            whole_suite_record(cell)["slowest"] = {"at": now(), **result["slowest"]}
        entries, _ = heavy_entries(cell)
        if not entries:
            return
        record = heavy_record(cell)
        if lighter:
            record["light_seconds"] = result.get("seconds")
            return
        record["full_seconds"] = result.get("seconds")
        if times:
            files = {name for names in heavy_files(cell, entries).values() for name in names}
            record["last_seconds"] = round(sum(seconds for name, seconds in times.items() if name in files), 1)
            record["last_run_seconds"] = result.get("seconds")
    except Exception:  # noqa: BLE001 - a record of time; never in the way of the run
        return


def suite_file_times(cell: Cell, report: Dict[str, Any], output: str, started: float) -> Optional[Dict[str, float]]:
    """How long each test file took in this run, by path in the checkout, from the runner's own report; None when it gives none."""
    runner = report.get("runner")
    path = Path(report["path"]) if report.get("path") else None
    try:
        if runner in ("jest", "vitest") and path is not None:
            return js_report_times(cell, json.loads(path.read_text(encoding="utf-8")))
        if runner == "pytest" and path is not None:
            return junit_times(cell, [path], by_case=True)
        if runner in ("gradle", "maven"):
            return junit_times(cell, written_reports(cell, runner, started), by_case=False)
        if runner == "go":
            return go_package_times(cell, output)
    except Exception:  # noqa: BLE001 - an unreadable report is skipped
        return None
    return None


def checkout_relative(cell: Cell, name: str) -> Optional[str]:
    """A path a runner printed (absolute, or relative to the checkout) as a path relative to the checkout; None outside it."""
    root = os.path.realpath(str(cell.work))
    full = os.path.realpath(name if os.path.isabs(name) else os.path.join(root, name))
    return os.path.relpath(full, root).replace("\\", "/") if full == root or full.startswith(root + os.sep) else None


def js_report_times(cell: Cell, data: Any) -> Optional[Dict[str, float]]:
    """jest's and vitest's JSON report: testResults[].name (the file) with its startTime and endTime in milliseconds."""
    times: Dict[str, float] = {}
    for item in data.get("testResults") or [] if isinstance(data, dict) else []:
        if not isinstance(item, dict) or not isinstance(item.get("name"), str):
            continue
        start, end = item.get("startTime"), item.get("endTime")
        if not all(isinstance(value, (int, float)) and not isinstance(value, bool) for value in (start, end)) or end < start:
            runtime = (item.get("perfStats") or {}).get("runtime") if isinstance(item.get("perfStats"), dict) else None
            if not isinstance(runtime, (int, float)):
                continue
            start, end = 0, runtime
        name = checkout_relative(cell, item["name"])
        if name:
            times[name] = times.get(name, 0.0) + (end - start) / 1000.0
    return times or None


def written_reports(cell: Cell, runner: str, started: float) -> List[Path]:
    """The XML reports Gradle (build/test-results/**/TEST-*.xml) or Maven (target/surefire-reports/TEST-*.xml) wrote during this run."""
    found = []
    for folder, dirs, files in os.walk(str(cell.work)):
        dirs[:] = [name for name in dirs if not name.startswith(".") and name != "node_modules"]
        parts = Path(folder).relative_to(cell.work).parts
        wanted = "test-results" in parts and "build" in parts if runner == "gradle" else parts[-2:] == ("target", "surefire-reports")
        if not wanted:
            continue
        for name in files:
            path = Path(folder) / name
            if name.startswith("TEST-") and name.endswith(".xml") and path.stat().st_mtime >= started - 1:
                found.append(path)
    return found


def file_of_name(listed: Sequence[str], dotted: str, endings: Sequence[str]) -> Optional[str]:
    """The committed file a dotted name comes from: a JVM class (com.x.FooTest, its inner classes too) or a pytest class name
    (tests.test_a.TestX): the longest leading part of the name that is a file's path, with one of these endings."""
    parts = dotted.split("$")[0].split(".")
    for size in range(len(parts), 0, -1):
        stem = "/".join(parts[:size])
        for name in listed:
            if any(name == stem + ending or name.endswith("/" + stem + ending) for ending in endings):
                return name
    return None


def junit_times(cell: Cell, paths: Sequence[Path], by_case: bool) -> Optional[Dict[str, float]]:
    """JUnit XML reports. pytest's (`by_case`): each testcase's time, by its file attribute or its class name; Gradle's and Maven's: each
    testsuite's time, by its class."""
    import xml.etree.ElementTree as ElementTree
    listed: Optional[List[str]] = None
    times: Dict[str, float] = {}
    for path in paths:
        try:
            root = ElementTree.parse(str(path)).getroot()
        except (ElementTree.ParseError, OSError):
            continue
        suites = [root] if root.tag == "testsuite" else list(root.iter("testsuite"))
        items = [case for suite in suites for case in suite.iter("testcase")] if by_case else suites
        for item in items:
            try:
                seconds = float(item.get("time") or "")
            except ValueError:
                continue
            name = checkout_relative(cell, item.get("file")) if by_case and item.get("file") else None
            if name is None:
                listed = tracked_files(cell) if listed is None else listed
                dotted = item.get("classname") if by_case else item.get("name")
                name = file_of_name(listed, dotted or "", (".py",) if by_case else (".java", ".kt", ".groovy", ".scala"))
                name = name or (None if by_case else dotted)
            if name:
                times[name] = times.get(name, 0.0) + seconds
    return times or None


def go_package_times(cell: Cell, output: str) -> Optional[Dict[str, float]]:
    """go test's own lines: `ok <package> 0.12s` (or `go test -json`'s package pass and fail events), each package as its folder in the
    checkout when its module is here, else as the package's import path."""
    found: Dict[str, float] = {}
    for line in output.splitlines():
        line = line.strip()
        if line.startswith("{"):
            try:
                event = json.loads(line)
            except ValueError:
                continue
            if isinstance(event, dict) and event.get("Action") in ("pass", "fail") and not event.get("Test") and isinstance(event.get("Elapsed"), (int, float)):
                found[str(event.get("Package"))] = float(event["Elapsed"])
    for package, seconds in GO_PACKAGE_LINE_RE.findall(output):
        found.setdefault(package, float(seconds))
    if not found:
        return None
    modules = {}
    for name in tracked_files(cell):
        if Path(name).name == "go.mod":
            text = read_text(cell, name) or ""
            declared = re.search(r"^module\s+(\S+)", text, re.MULTILINE)
            if declared:
                folder = str(Path(name).parent).replace("\\", "/")
                modules[declared.group(1)] = "" if folder == "." else folder
    times: Dict[str, float] = {}
    for package, seconds in found.items():
        module = max((m for m in modules if package == m or package.startswith(m + "/")), key=len, default=None)
        name = package if module is None else "/".join(part for part in (modules[module], package[len(module):].strip("/")) if part) or "."
        times[name] = seconds
    return times


# ---------------------------------------------------------------- a task that needs many tries

NOT_AN_ATTEMPT = {LIMIT_CODE, "checkout-not-set-up", "command-missing", "command-unparsable", "no-test-command", "setup-failed",
                  "lane-taken-over", "taken-over", "command-env-missing"}


def task_open_since(cell: Cell, task: Dict[str, Any]) -> Any:
    """When this task became the open one: the last done task's moment, or the start (a lane's first step) when none is done."""
    moments = [str(t.get("at")) for t in cell.state.get("tasks") or [] if t.get("status") == "done" and t.get("at")]
    if moments:
        return max(moments)
    return cell.state.get("handed_at") or cell.state.get("started_at") or cell.state.get("opened_at")


def refused_attempt(cell: Cell, task: Dict[str, Any], exc: BuildError) -> BuildError:
    """A refused green or done: counted on the task (attempts), kept on disk with this checkout's test-time records, and, once the
    task has been refused STRUGGLING_TRIES times, said in one more sentence. Nothing is blocked. Returns the refusal to raise."""
    if exc.code in NOT_AN_ATTEMPT:
        keep_test_records(cell, task)
        return exc
    at = now()
    attempts = task.get("attempts") if isinstance(task.get("attempts"), dict) else {}
    attempts["green_failed"] = int(attempts.get("green_failed") or 0) + 1
    attempts.setdefault("first_at", at)
    attempts["last_at"] = at
    since = task_open_since(cell, task) or attempts["first_at"]
    attempts["seconds"] = seconds_between(since, at) or 0.0
    task["attempts"] = attempts
    keep_test_records(cell, task)
    tries = attempts["green_failed"]
    if tries < STRUGGLING_TRIES:
        return exc
    if tries == STRUGGLING_TRIES:
        telemetry(cell.root, "gate.evaluated", "build", lambda: {"gate": "build.task", "outcome": "pass", "reason_code": "struggling",
                                                                 "overridden_by_reason": False, "task": task["id"], "tries": tries,
                                                                 **({"lane": cell.lane} if cell.lane else {})})
    message, _, tail = str(exc).partition("\n")
    words = (f" {task['id']} has now been refused {tries} times, over {duration_words(attempts['seconds'])}. If the plan asks for something "
             f"that does not fit, it can be sent back for a new plan (cell.py replan {cell.ticket_id} --reason \"<why>\"), or a person can look "
             "at it; otherwise fix what the output shows and run this step again.")
    return BuildError(message + words + ("\n" + tail if tail else ""), code=exc.code)


def keep_test_records(cell: Cell, task: Dict[str, Any]) -> None:
    """On a refused step: write what the step learned about test time (whole_suite, test_time, focused) and the task's attempts
    to the state file as it is on disk, and nothing else the refused step changed."""
    try:
        disk = load_json(cell.state_path, {}) or {}
        if not isinstance(disk, dict) or not disk.get("tasks"):
            return
        for key in ("whole_suite", "test_time", "focused", "test_file_cmd", "test_one", "test_file_check"):
            if key in cell.state:
                disk[key] = cell.state[key]
        for item in disk.get("tasks") or []:
            if isinstance(item, dict) and item.get("id") == task.get("id") and "attempts" in task:
                item["attempts"] = task["attempts"]
        if isinstance(cell, Lane):
            cell.state = disk
            cell.save()
        else:
            disk["updated_at"] = now()
            write_json(cell.state_path, disk)
    except Exception:  # noqa: BLE001 - a record of time; never in the way of the refusal itself
        pass


def struggling_tasks(cell: Cell) -> List[str]:
    return [t["id"] for t in cell.state.get("tasks") or [] if int(((t.get("attempts") or {}).get("green_failed")) or 0) >= STRUGGLING_TRIES]


# ---------------------------------------------------------------- the start: which runners, the limit, the estimate

def runners_at_start(cell: Cell, tasks: Sequence[Dict[str, Any]]) -> Dict[str, Any]:
    """Check, at the start, each runner the plan's test files need (Python is checked by calibrate_test_file). Returns what the
    start says: each runner's check, and one note when the whole suite will run at every step because nothing can be trusted."""
    needed = sorted({kind for task in tasks for name in task.get("files") or [] for kind in [test_kind(cell, name, read=False)] if kind})
    for kind in needed:
        runner_check(cell, kind)
    record = focused_record(cell)
    untrusted = [kind for kind in needed if not (record.get(kind) or {}).get("trusted")]
    trusted_any = any((entry or {}).get("trusted") for entry in record.values() if isinstance(entry, dict))
    note = None
    if untrusted:
        names = ", ".join(RUNNER_NAMES.get(kind, kind) for kind in untrusted)
        note = (f"No focused run can be trusted for this plan's {names} test files, so a step that changes them runs the whole suite, as "
                f"before 0.36.0. To make those steps fast, set {FOCUSED_SETTING}.")
    elif not trusted_any:
        note = ("No focused run can be trusted in this project, so every step runs the whole suite, as before 0.36.0. To make steps fast, "
                f"set {FOCUSED_SETTING}.")
    return {"runners": {kind: entry for kind, entry in record.items()}, "needed": needed, "note": note,
            "fast": not untrusted and trusted_any}


def estimate_at_start(cell: Cell, fast: bool) -> Optional[Dict[str, Any]]:
    """How long this build should spend on tests, and what the whole suite at every task would have cost: build.json's estimate."""
    record = cell.state.get("whole_suite") if isinstance(cell.state.get("whole_suite"), dict) else {}
    suite = record.get("last_seconds")
    tasks = cell.state.get("tasks") or []
    if not isinstance(suite, (int, float)) or not tasks:
        return None
    checks = [entry.get("seconds") for entry in focused_record(cell).values() if isinstance(entry, dict) and entry.get("trusted")
              and isinstance(entry.get("seconds"), (int, float))]
    one = max(checks) if checks else suite
    tests = sum(1 for task in tasks if task["kind"] == "test")
    code = len(tasks) - tests
    lanes = len((cell.state.get("lanes") or {}).get("lanes") or []) if isinstance(cell.state.get("lanes"), dict) else 0
    python_alone = bool((focused_record(cell).get("python") or {}).get("trusted"))
    fixed = 2 + (1 if lanes else 0)  # the baseline, the finish, the join
    old = suite * (fixed + code) + tests * (one if python_alone else suite)
    every = suite_mode(cell) == "every-task" or not fast or suite < ALWAYS_WHOLE_SECONDS
    if every:
        whole, expected = fixed + code, old
    else:
        working = len(tasks) * (ASSUMED_TASK_SECONDS + one)
        checkpoints = min(code, int(working // (CHECKPOINT_SHARE * suite))) if suite > 0 else code
        whole = fixed + checkpoints + lanes
        expected = whole * suite + (tests + code - checkpoints) * one
    old_runs = fixed + code + (0 if python_alone else tests)
    says = (f"{len(tasks)} tasks; one whole run of the tests takes {duration_words(suite)}, so this build should spend about "
            f"{duration_words(expected)} on tests ({whole} whole run{'s' if whole != 1 else ''}"
            + (", the rest on the ticket's own tests" if not every else ", one at every step") + f"), where running the whole suite at every "
            f"task would cost about {duration_words(old)} ({old_runs} whole runs).")
    return {"at": now(), "tasks": len(tasks), "whole_suite_seconds": suite, "expected_whole_runs": whole, "expected_test_seconds": round(expected, 1),
            "old_way_seconds": round(old, 1), "says": says}


def limit_at_start(cell: Cell, baseline: Dict[str, Any]) -> Dict[str, Any]:
    """The limit for one whole run from now on, recorded in whole_suite.limit_seconds, and the start's warning when the baseline
    came near it."""
    seconds = baseline.get("seconds")
    limit = limit_after_baseline(cell, seconds)
    whole_suite_record(cell)["limit_seconds"] = limit
    said: Dict[str, Any] = {"limit_seconds": limit, "set_by": "audit.timeouts.test" if set_test_limit(cell) else
                            "three times the baseline, and never under 300 seconds (audit.timeouts.test is not set)"}
    if isinstance(seconds, (int, float)) and seconds > LIMIT_WARNING_SHARE * limit:
        said["warning"] = (f"The baseline took {duration_words(seconds)}, {int(round(100 * seconds / limit))}% of the {limit}-second limit for one "
                           "whole run, so a slower run may be stopped by it: set audit.timeouts.test in .factory/config.json higher (to "
                           f"{more_time(limit, seconds)} seconds, say).")
    return said


# ---------------------------------------------------------------- try: the builder's own focused run

def cmd_try(cell: Cell, args: argparse.Namespace) -> int:
    """Run the focused command for the open task's changed test files (or the ticket's tests when it changed none), and say what
    it printed and how long it took. It records nothing, judges nothing, and never runs the whole suite."""
    cell.require_started()
    record = lane_record(cell)
    lanes_open = record is not None and record.get("state") == "open"
    name = getattr(args, "lane", None) or (lane_of(cell, args.task) if args.task and lanes_open else None)
    where: Cell = cell
    if name:
        if not lanes_open:
            raise BuildError(f"The lanes of {cell.ticket_id} are not open, so there is no lane {name} to try in. Run: build.py try {cell.ticket_id}",
                             code="lanes-not-open")
        lane = Lane(cell, name)
        if not lane.state.get("tasks") or not lane.work.is_dir():
            raise BuildError(f"Lane {name} of {cell.ticket_id} has no worktree yet.", code="lane-not-open")
        where = lane
    elif lanes_open:
        raise BuildError(lanes_open_refusal(cell, record or {}) + f" In a lane: build.py try {cell.ticket_id} <task> (or --lane <L>).", code="lanes-open")
    task = where.task(args.task) if args.task else where.next_task()
    ensure_setup(where, save=False)
    changed = [item for item in changed_files(where) if test_kind(where, item) is not None]
    scope = SCOPE_NEW if changed else SCOPE_TICKET
    files = changed if changed else ticket_test_files(where, [])
    plan, why = focused_plan(where, files, strict=False)
    answer: Dict[str, Any] = {"task": task["id"] if task else None, "scope": scope, "files": files}
    if plan is None:
        answer.update({"status": "NOT_RUN", "why": why,
                       "next": "Nothing ran. The step itself (red, green or done) runs the tests it needs; do not run the project's whole test "
                               "command yourself."})
        print(json.dumps(answer, indent=2))
        return 0
    result = run_focused(where, plan, account=False)
    status = "STOPPED" if result["exit_code"] == 124 else "PASSED" if result["passed"] else "FAILED"
    answer.update({"status": status, "command": result["command"], "seconds": result["seconds"], "exit_code": result["exit_code"],
                   "output": result["output_tail"],
                   "next": "Nothing was recorded or judged. When the work is ready, complete the task with its step."})
    if status == "STOPPED":
        answer["why"] = limit_words(where, result, "try again", "the run")
    print(json.dumps(answer, indent=2, ensure_ascii=False))
    return 0 if result["passed"] else 1


def changed_files(cell: Cell) -> List[str]:
    out = git(cell.work, "status", "--porcelain", "--untracked-files=all").stdout
    files = []
    for line in out.splitlines():
        name = line[3:]
        if " -> " in name:
            name = name.split(" -> ", 1)[1]
        files.append(name.strip().strip('"'))
    return sorted(name for name in set(files) if not is_byproduct(name))


def commit(cell: Cell, files: Sequence[str], message: str) -> str:
    if git(cell.work, "add", "-A", "--", *files).returncode != 0:
        raise BuildError("git could not stage the task's files.", code="git-stage-failed")
    done = git(cell.work, "commit", "-q", "-m", message)
    if done.returncode != 0:
        raise BuildError("git commit failed: " + (done.stderr.strip() or done.stdout.strip()), code="git-commit-failed")
    return git(cell.work, "rev-parse", "HEAD").stdout.strip()


def check_scope(cell: Cell, task: Dict[str, Any], files: Sequence[str], args: argparse.Namespace) -> None:
    """A task may change only the files the plan gave it, and never a committed test unless it says so. No task changes an
    architecture decision record, and no override allows it."""
    if not files:
        raise BuildError(f"{task['id']} changed no files. Do the task's work in {cell.work} first.", code="changed-no-files")
    config = [name for name in files if workspace is not None and workspace.protected(name)]
    if config:
        raise BuildError(f"{task['id']} writes Claude Code configuration ({', '.join(config[:3])}), which a ticket's workspace never holds. "
                         "Remove it; a person makes that change outside the factory. No override allows it.", code="claude-config")
    folder = adr_folder(cell)
    decisions = [name for name in files if adr_module().in_folder(name, folder)]
    if decisions:
        raise BuildError(f"{task['id']} changes architecture decision records ({', '.join(decisions[:3])}). Only people change an ADR, by pull request; "
                         "no override allows it. Undo those changes. If the code cannot follow an ADR, stop and report it.", code="adr-files")
    if cell.lane:
        foreign = sorted(set(files) & set(cell.foreign_files()))
        if foreign:
            raise BuildError(f"{task['id']} is in lane {cell.lane} but changes files the plan gives another lane: {', '.join(foreign[:5])}. "
                             "Lanes are built at the same time from the same starting point, so a lane never changes another lane's file, and "
                             "no override allows it (neither --allow-extra nor --amend-test). Undo those changes. If this lane cannot be built "
                             "without them, the plan's claim that its lanes are independent is wrong for it. Hand the lane's remaining tasks back "
                             f"to the ticket's builder, who builds them one at a time after the join and may change any file their plan gives them: "
                             f"build.py hand-back {cell.ticket_id} --lane {cell.lane} --reason \"<which file, and why>\". This lane's committed "
                             "work is kept and lands at the join. Report it too, naming the file, so the plan is put right.",
                             code="lane-scope")
    frozen =sorted(set(files) & set(cell.state.get("test_files", []))) if task["kind"] != "test" else []
    if frozen:
        if not args.amend_test:
            raise BuildError(
                f"{task['id']} is a [{task['kind']}] task but it changes tests that are already committed: {', '.join(frozen)}. "
                "Make the code satisfy the tests, not the reverse. If a test is genuinely wrong, rerun with --amend-test \"<why>\"; the reason goes to the reviewers.",
                code="frozen-tests"
            )
        cell.deviation(task["id"], "test-amended", f"{', '.join(frozen)}: {args.amend_test}")
    allowed = set(task.get("files") or [])
    installed = installed_files(task)  # what build.py install changed for this task needs no reason
    extra = [name for name in files if allowed and name not in allowed and name not in installed and name not in frozen]
    if extra:
        if not args.allow_extra:
            raise BuildError(
                f"{task['id']} changed files the plan did not give it: {', '.join(extra)}. Its files are: {', '.join(sorted(allowed))}. "
                "Undo the extra changes, or if they are truly needed rerun with --allow-extra \"<why>\"; the reason goes to the reviewers.",
                code="scope"
            )
        cell.deviation(task["id"], "files-outside-plan", f"{', '.join(extra)}: {args.allow_extra}")
    check_secrets(cell, task, files, args)


def pending_diff(cell: Cell, files: Sequence[str]) -> str:
    """What is about to be committed, as a diff against HEAD: tracked files from git, new files as wholly added."""
    parts = []
    tracked = set(git(cell.work, "ls-files", "--", *files).stdout.splitlines()) if files else set()
    for name in files:
        path = cell.work / name
        if name in tracked:
            parts.append(git(cell.work, "diff", "--unified=0", "--no-color", "--no-ext-diff", "HEAD", "--", name).stdout)
        elif path.is_file() and not path.is_symlink():
            try:
                data = path.read_bytes()[:4_000_000]
            except OSError:
                continue
            if b"\0" in data:
                continue
            lines = data.decode("utf-8", errors="replace").splitlines()
            parts.append(f"diff --git a/{name} b/{name}\nnew file mode 100644\n--- /dev/null\n+++ b/{name}\n@@ -0,0 +1,{len(lines)} @@\n"
                         + "".join(f"+{line}\n" for line in lines))
    return "".join(parts)


def check_secrets(cell: Cell, task: Dict[str, Any], files: Sequence[str], args: argparse.Namespace) -> None:
    """No secret enters the branch: the added lines of what is about to be committed are scanned, and a candidate refuses
    the step unless the builder records why it is not a secret (--not-a-secret). The value is never printed or stored."""
    if not files or not scan_enabled(cell.config):
        return
    if scan is None:
        raise BuildError("The intent station's scan.py is not installed beside this skill, so the secrets gate cannot run.", code="scan-helper-missing")
    found = scan.secrets(pending_diff(cell, files))
    candidates = found["candidates"]
    if not candidates:
        return
    places = "; ".join(f"{item['file']}:{item['line']} ({item['kind']})" for item in candidates[:10]) + (f"; and {found['total'] - 10} more" if found["total"] > 10 else "")
    reason = getattr(args, "not_a_secret", None)
    if not reason:
        raise BuildError(f"{task['id']}: what is about to be committed looks like it holds a secret: {places}. Nothing was committed. " + SECRET_REMEDY,
                         code="secret-candidate")
    if scan.secrets_in_text(reason):
        raise BuildError("--not-a-secret: the reason itself looks like it holds a secret. Say why in words; never quote the value.", code="secret-in-reason")
    cell.deviation(task["id"], "not-a-secret", f"{places}: {reason}")
    cell.state["deviations"][-1]["candidates"] = [{key: item[key] for key in ("file", "line", "kind")} for item in candidates]


def take(cell: Cell, task_id: str, step: str) -> Dict[str, Any]:
    cell.require_started()
    if cell.info.get("stage") == "built":
        raise BuildError("This ticket is already built. Start a revision round with 'revise' if review sent it back.", code="wrong-stage")
    task = cell.task(task_id)
    if task["status"] == "done":
        raise BuildError(f"{task_id} is already done.", code="task-already-done")
    first = cell.next_task()
    if first and first["id"] != task_id:
        raise BuildError(f"Tasks are done in plan order. The next task is {first['id']} [{first['kind']}], not {task_id}.", code="plan-order")
    if STEP_FOR[task["kind"]] != step:
        raise BuildError(f"{task_id} is a [{task['kind']}] task: complete it with '{STEP_FOR[task['kind']]}', not '{step}'.", code="wrong-step")
    ensure_setup(cell)  # the task may have changed a manifest or lockfile: the checkout is set up again before its tests run
    return task


def task_message(cell: Cell, task: Dict[str, Any]) -> str:
    """The commit message this station gives a task's commit."""
    # Drop the trailing ID list, with any `after Tnn` mark in it.
    summary = re.sub(r"\s*\((?:(?:(?:FR|INV|AC)-\d+|(?i:after)\s+(?:R\d+-)?T\d+)[,\s]*)+\)\s*$", "", task["text"].replace("`", ""))
    summary = " ".join(summary.split())[:64].rstrip(" —-,;:")
    scope = cell.info.get("slice_id") or cell.ticket_id
    return f"{COMMIT_PREFIX[task['kind']]}({scope}): {task['id']} {summary} [{cell.ticket_id}]"


def recorded_commits(cell: Cell) -> Tuple[set, Optional[str]]:
    """The commits this checkout's chain is recorded at: every commit a task, a merge of main or the join recorded, and the
    starting point; and, for a lane, the one its chain ends at now (its last task's commit, or its fork point)."""
    found = {cell.state.get("baseline"), cell.state.get("fork")}
    last = cell.state.get("fork") if cell.lane else None
    for task in cell.state.get("tasks") or []:
        for key in ("commit", "lane_commit"):
            if task.get(key):
                found.add(task[key])
        if cell.lane and task.get("status") == "done" and task.get("commit"):
            last = task["commit"]
    for item in cell.state.get("main_merges") or []:
        if isinstance(item, dict):
            found.add(item.get("merge_commit"))
    join = ((cell.state.get("lanes") or {}).get("join") or {}) if isinstance(cell.state.get("lanes"), dict) else {}
    found |= {join.get("tip"), join.get("base"), join.get("fork")}
    found.discard(None)
    return found, last


def recover_interrupted(cell: Cell, step: str = "next") -> Optional[Dict[str, Any]]:
    """A step killed after its commit and before its state was written left the commit on the branch and the task pending: no
    gate could then go on (the task changed no files) and the join would find a commit no task recorded. When the checkout's
    HEAD is exactly one commit past the chain recorded, and that commit is this station's own commit for the next task (its
    message is the one the station gives it, and every file it changed is that task's), the task is recorded as done at that
    commit, with a deviation saying it was recovered after an interrupted step. Anything else is left as it is. The caller
    holds the lanes' lock for a lane. Returns the task recovered, or None."""
    if not cell.state.get("tasks") or not cell.work.is_dir():
        return None
    task = cell.next_task()
    if task is None:
        return None
    head = git(cell.work, "rev-parse", "--verify", "-q", "HEAD").stdout.strip()
    known, last = recorded_commits(cell)
    if not head or head in known:
        return None
    parents = git(cell.work, "rev-list", "--parents", "-n", "1", head).stdout.split()[1:]
    if len(parents) != 1 or (parents[0] != last if cell.lane else parents[0] not in known):
        return None
    if git(cell.work, "log", "-1", "--format=%B", head).stdout.strip() != task_message(cell, task):
        return None
    files = sorted(name for name in git(cell.work, "diff-tree", "--no-commit-id", "--name-only", "-r", "--no-renames", head).stdout.splitlines() if name)
    allowed = set(task.get("files") or [])
    foreign = set(cell.foreign_files()) if cell.lane else set()
    if not files or (allowed and not set(files) <= allowed) or set(files) & foreign:
        return None
    at = now()
    task.update({"status": "done", "commit": head, "files_changed": files, "at": at, "loop": cell.state.get("loop", 0),
                 "note": "Recovered: the step committed this task's work and stopped before recording it; recorded at that commit.",
                 "recovered": {"at": at, "commit": head}})
    if cell.lane:
        task.update({"lane": cell.lane, "lane_commit": head, "ran_on": head})
    if task["kind"] == "test":
        cell.state["test_files"] = sorted(set(cell.state.get("test_files") or []) | set(files))
        cell.state["suite"] = "red"
    elif task["kind"] == "impl":
        cell.state["suite"] = "green"
    cell.deviation(task["id"], "step-recovered",
                   f"{task['id']} was committed ({head[:10]}) by a step that stopped before it recorded the task; the station found its own "
                   f"commit, one past the recorded chain, with this task's message and only this task's files, and recorded the task as "
                   f"done at it. Its test run was not recorded.")
    cell.state["deviations"][-1].update({"commit": head, "by": "build station", **({"lane": cell.lane} if cell.lane else {})})
    cell.tick(task["id"])
    cell.save()
    telemetry(cell.root, "gate.evaluated", "build", lambda: {"gate": f"build.{step}", "outcome": "pass", "reason_code": "step-recovered",
                                                             "overridden_by_reason": False, "task": task["id"],
                                                             **({"lane": cell.lane} if cell.lane else {})})
    telemetry(cell.root, "build.task_completed", "build", lambda: task_completed(cell, task, STEP_FOR[task["kind"]], None, lifecycle.short(head)))
    return task


def reached_by_recovery(cell: Cell, task_id: str, step: str) -> Optional[Dict[str, Any]]:
    """Before a step: recover an interrupted earlier step (a lane did so when it was opened for this command). The task, when it is
    the one this step was asked for; the step then has nothing left to do."""
    if isinstance(cell, Lane):
        found = cell.recovered
    else:
        found = recover_interrupted(cell, step) if cell.state.get("tasks") and cell.info.get("stage") == "building" else None
    return found if found is not None and found.get("id") == task_id else None


def recovered_answer(cell: Cell, task: Dict[str, Any]) -> int:
    """The answer to a step run again on a task its interrupted run had already committed: done, recovered."""
    following = cell.next_task()
    print(json.dumps({"status": "DONE", "task": task["id"], "commit": str(task.get("commit"))[:10], "recovered": True, "note": task.get("note"),
                      "suite": cell.state.get("suite"),
                      "next": f"{following['id']} [{following['kind']}]" if following else cell.all_done_hint()}, indent=2))
    return 0


def complete(cell: Cell, task: Dict[str, Any], files: Sequence[str], result: Optional[Dict[str, Any]], note: str) -> None:
    sha = commit(cell, files, task_message(cell, task))
    task.update({"status": "done", "commit": sha, "files_changed": list(files), "note": note, "at": now(), "loop": cell.state.get("loop", 0)})
    if result:
        task["test_run"] = {"exit_code": result["exit_code"], "seconds": result["seconds"], "scope": result.get("scope", "whole suite"),
                            "command": result.get("command") if result.get("scope", "whole suite") == "whole suite" else None}
    if cell.lane:
        # The lane commit is exactly the tree this task's test run saw: the station commits what it ran the tests on.
        task.update({"lane": cell.lane, "lane_commit": sha, "ran_on": sha})
    cell.tick(task["id"])
    cell.save()
    cell.report_overrides(task["id"])
    telemetry(cell.root, "build.task_completed", "build", lambda: task_completed(cell, task, STEP_FOR[task["kind"]], task.get("first_run"), lifecycle.short(sha)))
    following = cell.next_task()
    print(json.dumps({
        "status": "DONE", "task": task["id"], "commit": sha[:10], "note": note, "suite": cell.state["suite"],
        "next": f"{following['id']} [{following['kind']}]" if following else cell.all_done_hint(),
    }, indent=2))


def task_completed(cell: Cell, task: Dict[str, Any], step: str, first_run: Any, commit: Optional[str]) -> Dict[str, Any]:
    """The build.task_completed record. In a lane it also names the lane; its commit is the lane commit, made at that moment."""
    data = {"task": task["id"], "kind": task["kind"], "step": step, "first_run": first_run, "suite": cell.state.get("suite"), "commit": commit}
    if cell.lane:
        data["lane"] = cell.lane
    return data


# ---------------------------------------------------------------- commands

def ensure_isolated(cell: Cell) -> None:
    """A cell groomed before the repository had history gets its worktree now."""
    if cell.info.get("isolation") == "worktree":
        return
    if git(cell.project, "rev-parse", "--verify", "-q", "HEAD").returncode != 0:
        raise BuildError("The repository has no commits, so the ticket cannot have a checkout of its own. Commit the project, including specs/slices/ and any contracts, then start the build.", code="no-history")
    spec = cell.info.get("spec_path")
    tracked = bool(spec) and git(cell.project, "ls-files", "--error-unmatch", "--", str(spec)).returncode == 0
    if not tracked or git(cell.project, "status", "--porcelain", "--", str(spec)).stdout.strip():
        raise BuildError(f"This ticket was groomed before the repository had history. Commit {spec} and its contracts on the main branch, then start the build.", code="spec-uncommitted")
    if git(cell.project, "check-ignore", "-q", ".factory/worktrees/probe").returncode != 0:
        common = git(cell.project, "rev-parse", "--git-common-dir").stdout.strip()
        exclude = (cell.project / common).resolve() / "info" / "exclude"
        exclude.parent.mkdir(parents=True, exist_ok=True)
        with exclude.open("a", encoding="utf-8") as handle:
            handle.write("\n" + EXCLUDE_LINE + "\n")
    branch = cell.info.get("branch") or f"feature/{cell.ticket_id}"  # a taken-over slice's own branch (feature/<ticket>-<name>) is kept
    if workspace is None:
        raise BuildError("The intent station's workspace.py is not installed beside this skill, so the ticket's workspace cannot be made.", code="worktree-failed")
    try:  # the same sparse checkout cell.py open makes (a worktree, or a clone: workspace.isolation): it never holds .claude/ or .mcp.json
        made = workspace.create_checkout(cell.project, cell.root / "repo", branch)
    except workspace.WorkspaceError as exc:
        raise BuildError(f"The build did not start, and no work happens in the project root instead. {exc}", code="worktree-failed")
    if made.get("notice"):
        print(f"note: {made['notice']}", file=sys.stderr)
    cell.info.update({"isolation": "worktree", "branch": branch, "checkout": made["checkout"]})
    cell.info.pop("note", None)
    cell.save_info()


def update_from_main_enabled(cell: Cell) -> bool:
    """build.update_from_main in .factory/config.json; anything but an explicit false is on."""
    return cell.section("build").get("update_from_main") is not False


def main_name(cell: Cell) -> str:
    return git(cell.project, "branch", "--show-current").stdout.strip() or "main"


def is_ancestor(cell: Cell, older: str, newer: str = "HEAD") -> bool:
    return bool(older) and git(cell.work, "merge-base", "--is-ancestor", older, newer).returncode == 0


# ---------------------------------------------------------------- the freshest main (0.38.0)
#
# "main" is the HEAD of the project's own folder, a local branch. When that branch has an upstream on a remote, the station
# fetches that one branch first (it changes only the remote-tracking ref, never the person's main or their checkout) and brings
# the ticket up to date with the remote's commit when local main is behind it. At start, revise and update it fetches every time;
# between tasks at most once every 10 minutes. A fetch that fails is said once, the build uses local main, and it is not tried
# again for 30 minutes. build.fetch_main: false turns the fetch off.

FETCH_EVERY_SECONDS = 600
FETCH_RETRY_SECONDS = 1800
FETCH_LIMIT_SECONDS = 20


def fetch_main_enabled(cell: Cell) -> bool:
    """build.fetch_main in .factory/config.json; anything but an explicit false is on."""
    return cell.section("build").get("fetch_main") is not False


def upstream_of(cell: Cell, main: str) -> Optional[Tuple[str, str, str]]:
    """(remote, its branch, the remote-tracking name such as origin/main) when the project's main branch has an upstream on a
    remote; None when it has none, or tracks another local branch."""
    if not main or main.startswith("-"):
        return None
    found = git(cell.project, "rev-parse", "--abbrev-ref", f"{main}@{{upstream}}")
    name = found.stdout.strip() if found.returncode == 0 else ""
    if not name:
        return None
    remote = git(cell.project, "config", "--get", f"branch.{main}.remote").stdout.strip()
    merge = git(cell.project, "config", "--get", f"branch.{main}.merge").stdout.strip()
    if not remote or remote == "." or remote.startswith("-") or not merge.startswith("refs/heads/"):
        return None
    return remote, merge[len("refs/heads/"):], name


def fetch_due(cell: Cell, when: str) -> bool:
    """Whether the station fetches main's upstream now: always at start, revise and update; between tasks once every 10 minutes;
    and, after a fetch that failed, not again for 30 minutes (an update, which a person or a builder asks for, tries at once)."""
    record = cell.state.get("main_fetch") if isinstance(cell.state.get("main_fetch"), dict) else {}
    since = seconds_between(record.get("at"), now()) if record.get("at") else None
    if since is None:
        return True
    if record.get("ok") is False and when != "update":
        return since >= FETCH_RETRY_SECONDS
    if when == "between tasks":
        return since >= FETCH_EVERY_SECONDS
    return True


def fetch_upstream(cell: Cell, remote: str, branch: str) -> subprocess.CompletedProcess:
    """git fetch <remote> <branch> in the project's own folder: bounded in time, never waiting for a password prompt, and
    writing nothing but the remote-tracking ref."""
    argv = ["git", "fetch", "--quiet", "--no-tags", "--no-write-fetch-head", remote, branch]
    try:
        return subprocess.run(argv, cwd=str(cell.project), capture_output=True, text=True, errors="replace", timeout=FETCH_LIMIT_SECONDS,
                              stdin=subprocess.DEVNULL, env={**os.environ, "GIT_TERMINAL_PROMPT": "0"})
    except subprocess.TimeoutExpired:
        return subprocess.CompletedProcess(argv, 124, "", f"no answer within {FETCH_LIMIT_SECONDS} seconds")
    except OSError as exc:
        return subprocess.CompletedProcess(argv, 1, "", str(exc))


def freshest_main(cell: Cell, when: str) -> Dict[str, Any]:
    """What "main" is when the branch is brought up to date: {"main": the local branch's name, "local": its commit, "commit": the
    commit to bring in, "source": the remote-tracking name when that is the remote's commit (else None), "local_behind": how many
    commits local main lacks, "note": one sentence for the record when the remote's commit or a divergence decides it, "said": one
    sentence, said once, when the remote could not be reached}. The fetch is recorded in build.json (main_fetch)."""
    main = main_name(cell)
    local = git(cell.project, "rev-parse", "--verify", "-q", "HEAD").stdout.strip()
    fresh: Dict[str, Any] = {"main": main, "local": local, "commit": local, "source": None, "local_behind": 0, "note": None, "said": None}
    if not local or not fetch_main_enabled(cell):
        return fresh
    record = dict(cell.state.get("main_fetch")) if isinstance(cell.state.get("main_fetch"), dict) else {}
    due = fetch_due(cell, when)
    upstream = upstream_of(cell, main) if due or record.get("ok") is True else None
    if due:
        if upstream is None:  # nothing to fetch: looked again at the same pace, so a step between tasks stays two rev-parse calls
            record = {"at": now(), "ok": None, "upstream": None}
        else:
            remote, branch, name = upstream
            done = fetch_upstream(cell, remote, branch)
            if done.returncode == 0:
                record = {"at": now(), "ok": True, "remote": name}
            else:
                why = ((done.stderr or "").strip() or (done.stdout or "").strip() or "git fetch failed").splitlines()[-1][:300]
                if not record.get("said") or record.get("ok") is not False:
                    fresh["said"] = (f"MACH could not reach {remote} to see whether {name} has moved ({why}), so the build uses your local {main}; "
                                     "it tries again in 30 minutes.")
                record = {"at": now(), "ok": False, "remote": name, "why": why, "said": True}
        cell.state["main_fetch"] = record
        if cell.state_path.is_file():  # kept at once: a step refused after it (a conflict) still remembers the fetch
            kept = load_json(cell.state_path, {}) or {}
            kept["main_fetch"] = record
            write_json(cell.state_path, kept)
    if upstream is None or record.get("ok") is not True:
        return fresh
    name = upstream[2]
    tip = git(cell.project, "rev-parse", "--verify", "-q", f"{name}^{{commit}}").stdout.strip()
    if not tip or tip == local:
        return fresh
    if git(cell.project, "merge-base", "--is-ancestor", local, tip).returncode == 0:
        behind = int(git(cell.project, "rev-list", "--count", f"{local}..{tip}").stdout.strip() or 0)
        fresh.update({"commit": tip, "source": name, "local_behind": behind,
                      "note": (f"Your local {main} is {behind} commit{'s' if behind != 1 else ''} behind {name}; the ticket was brought up to "
                               f"date with {name}.")})
    elif git(cell.project, "merge-base", "--is-ancestor", tip, local).returncode != 0:
        fresh["note"] = f"Your local {main} and {name} have diverged, so the build uses your local {main}."
    return fresh


def spec_unchanged(cell: Cell) -> bool:
    spec = cell.work / str(cell.info.get("spec_path"))
    return spec.is_file() and hashlib.sha256(spec.read_text(encoding="utf-8-sig").encode("utf-8")).hexdigest() == cell.info.get("spec_sha256")


def bring_up_to_date(cell: Cell, when: str, loop: int, findings: Optional[str] = None, fetch_as: Optional[str] = None) -> Optional[Dict[str, Any]]:
    """Bring the ticket's branch up to date with main: at the start of a build, at the start of a revision, and between tasks
    (build.py next, outside a red-to-green pair, and build.py update). "main" is the project's own folder's HEAD, or its upstream's
    commit as just fetched when local main is behind it (freshest_main).

    Already up to date: nothing happens and None is returned (unless a person resolved an earlier conflict, which is
    recorded). A clean merge: one merge commit made by this station, returned as a record for build.json and the build
    report. A conflict, or a merge that would change the slice spec: the merge is aborted, the branch is left exactly as it
    was, and the step is refused for a person. The merge commit is not a task: its content came from main, so it is not
    judged by the scope, frozen-test or secrets gates, and later tasks are compared with the merged result."""
    if not update_from_main_enabled(cell) or cell.info.get("isolation") != "worktree":
        return None
    fresh = freshest_main(cell, fetch_as or when)
    cell.fresh_main = fresh
    if workspace is not None:  # a clone takes the project's own folder's HEAD first, so the same commit is merged as in a worktree
        try:  # and the remote-tracking ref when the remote's commit is the one brought in
            workspace.sync_in(cell.project, cell.work, refs=[f"refs/remotes/{fresh['source']}"] if fresh.get("source") else ())
        except workspace.WorkspaceError as exc:
            raise BuildError(f"{exc} The branch was not brought up to date with main, and nothing was changed.", code="checkout-sync-failed")
    main_head = fresh["commit"]
    head = git(cell.work, "rev-parse", "HEAD").stdout.strip()
    main = main_name(cell)
    source = fresh.get("source") or main
    branch = cell.info.get("branch") or f"feature/{cell.ticket_id}"
    waiting = cell.info.get("main_conflict") if isinstance(cell.info.get("main_conflict"), dict) else None
    resolved = cell.info.get("main_resolved") if isinstance(cell.info.get("main_resolved"), dict) else None
    if resolved is not None:
        # The builder resolved a conflict with main (resolve-main --done): its merge commit is this start's or revision's merge.
        cell.info.pop("main_resolved", None)
        cell.save_info()
        if is_ancestor(cell, str(resolved.get("merge_commit") or "")) and (not main_head or is_ancestor(cell, main_head)):
            return {**resolved, "when": when, "loop": loop}
    if not main_head or is_ancestor(cell, main_head):
        if waiting is None:
            return None
        if head == waiting.get("branch_commit") or not is_ancestor(cell, str(waiting.get("branch_commit") or "")):
            cell.info.pop("main_conflict", None)
            cell.save_info()
            return None
        # A person merged main into the branch and resolved the conflict; the revision or build starts from their commit, once it is
        # checked as the option "I resolved it: carry on" checks it.
        problem = person_resolution_problem(cell, waiting, str(waiting.get("merge_with") or waiting.get("main_commit") or main_head), main)
        if problem:
            raise BuildError(f"{problem} Nothing was changed. Let the builder resolve it: run.py decide do {cell.ticket_id} resolve-main.",
                             code="main-conflict")
        cell.info.pop("main_conflict", None)
        cell.save_info()
        return {"when": when, "loop": loop, "by": "person", "main": main, "main_commit": git(cell.work, "merge-base", "HEAD", main_head).stdout.strip() or None,
                "branch_commit": waiting.get("branch_commit"), "merge_commit": head, "behind": waiting.get("behind"), "at": now()}
    dirty = changed_files(cell)
    if dirty and isinstance(waiting, dict) and isinstance(waiting.get("resolving"), dict):
        raise BuildError(f"The builder's resolution of the conflict with {main} is under way in {cell.work}, so the branch is not brought up to "
                         f"date again here. The builder finishes it (build.py resolve-main {cell.ticket_id} --done) or backs it out "
                         f"(build.py resolve-main {cell.ticket_id} --abort).", code="main-conflict")
    if dirty:
        then = ("start the build again" if when == "start" else "start the revision again (build.py revise)" if when == "revise"
                else f"run build.py update {cell.ticket_id} again")
        raise BuildError(f"The ticket's checkout has uncommitted changes ({', '.join(dirty[:5])}), so it cannot be brought up to date with {source}. Nothing was "
                         f"changed. A person commits them on {branch} in {cell.work}, or " + set_aside_hint(cell.work, cell.ticket_id, f"before {when}")
                         + f"; then {then}.", code="uncommitted-changes")
    behind = int(git(cell.work, "rev-list", "--count", f"HEAD..{main_head}").stdout.strip() or 0)
    merged = git(cell.work, "merge", "--no-ff", "--no-commit", main_head)
    if merged.returncode != 0:
        conflicts = [name for name in git(cell.work, "diff", "--name-only", "--diff-filter=U").stdout.splitlines() if name.strip()]
        git(cell.work, "merge", "--abort")
        if not conflicts:
            raise BuildError(f"git could not merge {source} into {branch}, so nothing was changed: "
                             + (merged.stderr.strip() or merged.stdout.strip())[-600:], code="main-merge-failed")
        # main_commit is the project's own folder's HEAD, as the merge station records it; merge_with is the remote's commit when
        # that is the one brought in, and resolve-main merges it.
        cell.info["main_conflict"] = {"during": when, "main": main, "main_commit": fresh["local"] if fresh.get("source") else main_head,
                                      **({"merge_with": main_head, "source": fresh["source"]} if fresh.get("source") else {}),
                                      "branch_commit": head, "behind": behind,
                                      "files": conflicts[:50], "folder": str(cell.work), "findings": findings, "loop": loop, "at": now()}
        cell.save_info()
        then = ("then the build starts" if when == "start" else "then the revision starts" if when == "revise"
                else f"then the build carries on from build.py next {cell.ticket_id}")
        raise BuildError(
            (f"{fresh['note']} " if fresh.get("source") else "")
            + f"{source} has moved on since this ticket's branch was last brought up to date, and bringing the branch up to date conflicts in "
            f"{', '.join(conflicts[:10])}{f' and {len(conflicts) - 10} more' if len(conflicts) > 10 else ''}. Nothing was changed. "
            f"The builder resolves it next: build.py resolve-main {cell.ticket_id} merges {source} in and leaves the conflict for the builder, "
            f"who keeps both sides' changes and finishes with build.py resolve-main {cell.ticket_id} --done; {then}. Resolving it uses no round.",
            code="main-conflict")
    if not spec_unchanged(cell):
        git(cell.work, "merge", "--abort")
        raise BuildError(f"Bringing the ticket's branch up to date with {source} would change its slice spec, so nothing was changed. "
                         "Regroom the ticket with the intent skill before building.", code="spec-changed")
    purpose = "before building" if when == "start" else f"before revision {loop}" if when == "revise" else "between tasks"
    done = git(cell.work, "commit", "-q", "--no-edit", "-m", f"Merge {source} into {branch} {purpose} [{cell.ticket_id}]")
    if done.returncode != 0:
        git(cell.work, "merge", "--abort")
        raise BuildError(f"git could not commit the merge of {source}, so nothing was changed: " + (done.stderr.strip() or done.stdout.strip())[-600:],
                         code="main-merge-failed")
    if waiting is not None:
        cell.info.pop("main_conflict", None)
        cell.save_info()
    record = {"when": when, "loop": loop, "by": "build station", "main": main, "main_commit": main_head, "branch_commit": head,
              "merge_commit": git(cell.work, "rev-parse", "HEAD").stdout.strip(), "behind": behind, "at": now()}
    if fresh.get("source"):
        record.update({"source": fresh["source"], "local_main": fresh["local"], "local_behind": fresh["local_behind"]})
    if fresh.get("note"):
        record["note"] = fresh["note"]
    return record


def merge_note(record: Optional[Dict[str, Any]]) -> Optional[str]:
    if not record:
        return None
    if record.get("by") in ("person", "a person"):
        return f"A person brought the branch up to date with {record.get('main')} and resolved the conflict; work continues from {str(record.get('merge_commit'))[:10]}."
    if record.get("by") == "builder":
        return (f"The builder brought the branch up to date with {record.get('main')} and resolved the conflict in "
                f"{', '.join(str(name) for name in (record.get('files') or [])[:10]) or 'its files'}; the tests passed on the result, and work "
                f"continues from {str(record.get('merge_commit'))[:10]}.")
    return ((f"{record['note']} " if record.get("note") else "")
            + f"The branch was {record.get('behind')} commit(s) behind {record.get('source') or record.get('main')} and has been brought up to date "
            f"({str(record.get('main_commit'))[:10]}, merge commit {str(record.get('merge_commit'))[:10]}).")


# ---------------------------------------------------------------- resolving a conflict with main

# What each source of a conflict with main was doing, for the merge commit's message (the station's usual words for bringing
# main in) and for what happens next.
RESOLVE_PURPOSE = {"start": "before building", "renumber": "to renumber a spec main holds", "meeting": "after another copy of its slice landed first",
                   "revalidate": "before landing", "between tasks": "between tasks"}
RESOLVE_NEXT = {"start": "The build starts next, from this merge (build.py start).",
                "between tasks": "The build carries on from this merge: build.py next gives the next task.",
                "revise": "The revision starts next, from this merge, with the same findings (build.py revise).",
                "renumber": "The ticket is verified and reviewed again against main as it now is; then the merge station carries on.",
                "meeting": "The ticket is verified and reviewed again against main as it now is; then the merge station lands what it still changes.",
                "revalidate": "The ticket is verified and reviewed again against main as it now is; then the merge station carries on."}
MARKER_START_RE = re.compile(r"^<{7}(?: |$)")
MARKER_END_RE = re.compile(r"^>{7}(?: |$)")
MARKER_MID_RE = re.compile(r"^={7}$")
FAILED_TEST_RE = re.compile(r"^(?:FAIL|ERROR): .+|^FAILED (?!\().+|^--- FAIL: .+|^\s*✕ .+|^not ok .+", re.MULTILINE)


def merging_commit(cell: Cell) -> Optional[str]:
    """The commit an unfinished merge in the ticket's checkout is bringing in, or None when no merge is under way."""
    found = git(cell.work, "rev-parse", "-q", "--verify", "MERGE_HEAD")
    return found.stdout.strip() or None if found.returncode == 0 else None


def files_between(cell: Cell, older: str, newer: str) -> List[str]:
    return [name for name in git(cell.work, "diff", "--name-only", "--no-renames", older, newer).stdout.splitlines() if name.strip()]


def conflict_sides(cell: Cell, head: str, theirs: str) -> Dict[str, Any]:
    """For each side of the merge: the files it changed since the two met, and its commits."""
    base = git(cell.work, "merge-base", head, theirs).stdout.strip()
    return {"base": base, "ticket": files_between(cell, base, head) if base else [], "main": files_between(cell, base, theirs) if base else []}


def side_log(cell: Cell, base: str, tip: str, name: str) -> List[str]:
    out = git(cell.work, "log", "--oneline", "--no-decorate", "-n", "10", f"{base}..{tip}", "--", name).stdout
    return [line for line in out.splitlines() if line.strip()]


def marker_files(cell: Cell, names: Sequence[str]) -> List[str]:
    """The files that still hold conflict markers: a line starting <<<<<<<, then (inside it) ======= alone, or >>>>>>>."""
    held = []
    for name in names:
        path = cell.work / name
        try:
            text = path.read_text(encoding="utf-8", errors="replace") if path.is_file() else ""
        except OSError:
            continue
        inside = False
        for line in text.splitlines():
            if MARKER_START_RE.match(line):
                inside = True
                held.append(name)
                break
            if MARKER_END_RE.match(line) or (inside and MARKER_MID_RE.match(line)):
                held.append(name)
                break
    return held


def resolve_report(cell: Cell, conflict: Dict[str, Any], head: str, theirs: str) -> Dict[str, Any]:
    """What the builder reads: each conflicted file, what each side did to it, and how to finish or back out."""
    sides = conflict_sides(cell, head, theirs)
    unmerged = [name for name in git(cell.work, "diff", "--name-only", "--diff-filter=U").stdout.splitlines() if name.strip()]
    files = []
    for name in list(dict.fromkeys(list(conflict.get("files") or []) + unmerged))[:50]:
        files.append({"file": name, "still_unmerged": name in unmerged,
                      "main_changed": side_log(cell, sides["base"], theirs, name), "ticket_changed": side_log(cell, sides["base"], head, name)})
    return {"base": sides["base"], "files": files, "main_side_files": sides["main"][:100], "ticket_side_files": sides["ticket"][:100]}


def cmd_resolve_main(cell: Cell, args: argparse.Namespace) -> int:
    """The builder resolves a conflict with main (recorded in cell.json's main_conflict by any of its four sources): start or resume
    the merge and leave the conflict for the builder; --done checks and commits it; --abort backs it out exactly; --cannot says why
    it cannot be resolved without changing what the spec asks (a stop for a person); --again is a person's word to let the builder
    try again after that. It uses none of the ticket's rounds and works when the ticket has none left."""
    conflict = cell.info.get("main_conflict")
    if not isinstance(conflict, dict):
        if args.again:
            raise BuildError(f"No conflict with the main branch is recorded for {cell.ticket_id} now, so there is nothing for the builder to "
                             "resolve; the line carries the ticket on from where it is.", code="no-main-conflict")
        raise BuildError(f"No conflict with the main branch is recorded for {cell.ticket_id}, so there is nothing to resolve. The line names "
                         "the next step.", code="no-main-conflict")
    if cell.info.get("isolation") != "worktree":
        raise BuildError(f"{cell.ticket_id} has no checkout of its own, so the builder cannot resolve a conflict with main in it.", code="no-worktree")
    main = str(conflict.get("main") or main_name(cell))
    branch = cell.info.get("branch") or f"feature/{cell.ticket_id}"
    theirs = str(conflict.get("merge_with") or conflict.get("main_commit") or "")
    if not theirs or git(cell.work, "cat-file", "-e", f"{theirs}^{{commit}}").returncode != 0:
        raise BuildError(f"The {main} commit the conflict was found with ({theirs[:12] or 'none recorded'}) cannot be read in the ticket's "
                         "checkout. The line brings the branch up to date again at its next build or revision step.", code="main-commit-missing")
    if args.again:
        return resolve_again(cell, conflict, args)
    if args.person_resolved:
        return accept_person_resolution(cell, conflict, theirs, main, " ".join((args.by or "").split()) or None, args.via)
    if args.cannot:
        return resolve_cannot(cell, conflict, args.cannot, main)
    if args.abort:
        return resolve_abort(cell, conflict, main, branch)
    if args.done:
        return resolve_done(cell, conflict, main, branch, theirs)
    return resolve_start(cell, conflict, main, branch, theirs)


def resolve_start(cell: Cell, conflict: Dict[str, Any], main: str, branch: str, theirs: str) -> int:
    under_way = merging_commit(cell)
    resolving = conflict.get("resolving") if isinstance(conflict.get("resolving"), dict) else None
    head = git(cell.work, "rev-parse", "HEAD").stdout.strip()
    if under_way and under_way != theirs:
        raise BuildError(f"Another merge is under way in {cell.work} (of {under_way[:12]}), not the {main} commit the conflict was found with "
                         f"({theirs[:12]}). Nothing was changed. Back it out first: build.py resolve-main {cell.ticket_id} --abort.", code="other-merge")
    resumed = bool(under_way and resolving)
    if not under_way:
        if is_ancestor(cell, theirs):
            # A person already merged main in and resolved it: their commit is checked and recorded, and the ticket goes on.
            return accept_person_resolution(cell, conflict, theirs, main, None, None)
        dirty = changed_files(cell)
        if dirty:
            raise BuildError(f"The ticket's checkout has uncommitted changes ({', '.join(dirty[:5])}), so the builder cannot start merging {main} "
                             f"into it. Nothing was changed. The builder commits them with the step they belong to, or backs them out, then "
                             f"runs build.py resolve-main {cell.ticket_id} again.", code="uncommitted-changes")
        merged = git(cell.work, "merge", "--no-commit", "--no-ff", theirs)
        if merging_commit(cell) is None:
            # A clean merge needs no resolving: it is committed the usual way, by the station that brings main in.
            git(cell.work, "merge", "--abort")
            if merged.returncode == 0 and not changed_files(cell):
                raise BuildError(f"Merging {main} ({theirs[:12]}) into {branch} changes nothing now, so there is nothing to resolve. The line "
                                 "carries the ticket on from where it is.", code="already-up-to-date")
            raise BuildError(f"git could not start merging {main} into {branch}, so nothing was changed: "
                             + (merged.stderr.strip() or merged.stdout.strip())[-600:], code="main-merge-failed")
        resolving = {"by": "builder", "started_at": now(), "main_commit": theirs, "branch_commit": head,
                     "files": [name for name in git(cell.work, "diff", "--name-only", "--diff-filter=U").stdout.splitlines() if name.strip()][:50]}
        conflict["resolving"] = resolving
        cell.info["main_conflict"] = conflict
        cell.save_info()
        telemetry(cell.root, "gate.evaluated", "build", lambda: {"gate": "build.resolve-main", "outcome": "pass", "reason_code": None,
                                                                 "overridden_by_reason": False, "started": True, "files": len(resolving["files"])})
    report = resolve_report(cell, conflict, head, theirs)
    print(json.dumps({
        "status": "RESOLVING", "resumed": resumed, "ticket_id": cell.ticket_id, "workdir": str(cell.work), "branch": branch, "main": main,
        "main_commit": theirs[:12], "branch_commit": head[:12], "during": conflict.get("during"), **report,
        "rules": ("Keep both sides' intent. Where the spec does not require otherwise, main's behaviour wins. Never delete the other side's work "
                  "to make the conflict go away. Never edit the slice spec. Run the tests. If it cannot be resolved without changing what the "
                  f"spec asks, stop: build.py resolve-main {cell.ticket_id} --cannot \"<why>\"."),
        "finish": f"build.py resolve-main {cell.ticket_id} --done",
        "back_out": f"build.py resolve-main {cell.ticket_id} --abort",
        "uses_a_round": False,
    }, indent=2, ensure_ascii=False))
    return 0


def resolve_abort(cell: Cell, conflict: Dict[str, Any], main: str, branch: str) -> int:
    resolving = conflict.get("resolving") if isinstance(conflict.get("resolving"), dict) else {}
    before = str(resolving.get("branch_commit") or conflict.get("branch_commit") or "")
    if merging_commit(cell) is not None:
        done = git(cell.work, "merge", "--abort")
        if done.returncode != 0:
            raise BuildError(f"git could not back out the merge of {main}: " + (done.stderr.strip() or done.stdout.strip())[-600:], code="abort-failed")
    head = git(cell.work, "rev-parse", "HEAD").stdout.strip()
    conflict.pop("resolving", None)
    cell.info["main_conflict"] = conflict
    cell.save_info()
    left = changed_files(cell)
    telemetry(cell.root, "gate.evaluated", "build", lambda: {"gate": "build.resolve-main", "outcome": "pass", "reason_code": "backed-out",
                                                             "overridden_by_reason": False, "backed_out": True})
    print(json.dumps({"status": "BACKED_OUT", "ticket_id": cell.ticket_id, "branch": branch, "head": head[:12],
                      "restored": not before or head == before, "left_over": left[:20],
                      "next": (f"The branch is as it was before the merge of {main} started. The conflict is still recorded: build.py resolve-main "
                               f"{cell.ticket_id} starts it again.")}, indent=2, ensure_ascii=False))
    return 0


def resolve_cannot(cell: Cell, conflict: Dict[str, Any], why: str, main: str) -> int:
    why = " ".join(str(why).split())[:2000]
    if not why:
        raise BuildError("Say why the conflict cannot be resolved without changing what the spec asks: --cannot \"<why>\".", code="reason-missing")
    if merging_commit(cell) is not None:
        git(cell.work, "merge", "--abort")
    conflict.pop("resolving", None)
    conflict["builder_stopped"] = {"reason": why, "at": now()}
    cell.info["main_conflict"] = conflict
    cell.save_info()
    telemetry(cell.root, "gate.evaluated", "build", lambda: {"gate": "build.resolve-main", "outcome": "refuse", "reason_code": "needs-the-spec-changed",
                                                             "overridden_by_reason": False, "builder_stopped": True})
    print(json.dumps({"status": "STOPPED", "ticket_id": cell.ticket_id, "reason": why,
                      "next": (f"The merge of {main} is backed out and the branch is as it was. The ticket stops for a person with this reason: they "
                               "can have it planned again, or let the builder try again.")}, indent=2, ensure_ascii=False))
    return 0


def resolve_again(cell: Cell, conflict: Dict[str, Any], args: argparse.Namespace) -> int:
    name = " ".join((args.by or "").split())
    if not name:
        raise BuildError("--again is a person's word: give their name with --by.", code="by-missing")
    words = (args.guidance or "").strip()
    if "\x00" in words or len(words) > 4000:
        raise BuildError("The guidance must be plain text of at most 4000 characters.", code="guidance-unusable")
    stopped = conflict.pop("builder_stopped", None)
    asked: Dict[str, Any] = {"by": name, "via": args.via, "at": now(), **({"after": stopped.get("reason")} if isinstance(stopped, dict) else {})}
    if words:
        # Kept as the person's words, in their own file, as carry-on keeps its guidance; the builder reads it with its own earlier reason.
        path = cell.root / "resolve-main-guidance.md"
        path.write_text(f"# What {name} said about resolving the conflict with main\n\n{words}\n", encoding="utf-8")
        asked["guidance"] = path.name
    conflict["asked_again"] = asked
    cell.info["main_conflict"] = conflict
    cell.save_info()
    print(json.dumps({"status": "ASKED", "ticket_id": cell.ticket_id, "by": name, "via": args.via, "guidance": asked.get("guidance"),
                      "next": f"The builder resolves the conflict with main next: build.py resolve-main {cell.ticket_id}. It uses none of the ticket's rounds."},
                     indent=2, ensure_ascii=False))
    return 0


def resolve_done(cell: Cell, conflict: Dict[str, Any], main: str, branch: str, theirs: str) -> int:
    resolving = conflict.get("resolving") if isinstance(conflict.get("resolving"), dict) else None
    under_way = merging_commit(cell)
    if resolving is None or under_way is None:
        raise BuildError(f"No resolution of the conflict with {main} is under way in {cell.work}. Start it with build.py resolve-main {cell.ticket_id}.",
                         code="not-resolving")
    if under_way != theirs:
        raise BuildError(f"The merge under way in {cell.work} is of {under_way[:12]}, not the {main} commit the conflict was found with ({theirs[:12]}). "
                         f"Nothing was committed. Back it out: build.py resolve-main {cell.ticket_id} --abort.", code="other-merge")
    head = git(cell.work, "rev-parse", "HEAD").stdout.strip()
    # Every file the merge touched, staged or not: none may still hold a conflict marker. Only then is the result staged (the
    # builder runs no git command), and nothing may be left unmerged.
    unmerged = [name for name in git(cell.work, "diff", "--name-only", "--diff-filter=U").stdout.splitlines() if name.strip()]
    touched = [name for name in git(cell.work, "diff", "--name-only", "--no-renames", "HEAD").stdout.splitlines() if name.strip()]
    untracked = [name for name in git(cell.work, "ls-files", "--others", "--exclude-standard").stdout.splitlines() if name.strip()]
    held = marker_files(cell, list(dict.fromkeys(list(resolving.get("files") or []) + unmerged + touched + untracked)))
    if held:
        raise BuildError(f"Conflict markers are still in {', '.join(held[:10])}. Resolve them, then run build.py resolve-main {cell.ticket_id} "
                         "--done again. Nothing was committed.", code="conflict-markers")
    git(cell.work, "add", "-A")
    unmerged = [name for name in git(cell.work, "diff", "--name-only", "--diff-filter=U").stdout.splitlines() if name.strip()]
    if unmerged:
        raise BuildError(f"{len(unmerged)} file(s) are still unresolved: {', '.join(unmerged[:10])}. Resolve each one, then run "
                         f"build.py resolve-main {cell.ticket_id} --done again. Nothing was committed.", code="still-unmerged")
    if not spec_unchanged(cell):
        raise BuildError(f"The merge as it stands changes the slice spec ({cell.info.get('spec_path')}), and the builder never edits the spec. "
                         f"Put the spec back as it is on {branch}, or, if the conflict cannot be resolved without changing what the spec asks, stop: "
                         f"build.py resolve-main {cell.ticket_id} --cannot \"<why>\". Nothing was committed.", code="spec-changed")
    sides = conflict_sides(cell, head, theirs)
    allowed = set(sides["ticket"]) | set(sides["main"])
    base = sides["base"]
    result = [name for name in git(cell.work, "diff", "--cached", "--name-only", "--no-renames", base).stdout.splitlines() if name.strip()] if base else []
    # Fitting the two sides together may need a file neither changed: allowed, recorded and named for the verifier and the reviewers.
    extra = sorted(name for name in result if name not in allowed)
    command = cell.state.get("test_cmd") or find_command(cell, "test", None)
    if not command:
        raise BuildError(f"No test command is known for {cell.ticket_id}, so the resolved merge cannot be tested and is not committed. "
                         + set_commands_hint(cell.ticket_id), code="no-test-command")
    ran = run_command(cell, command, suite_limit(cell))
    tests = {"passed": ran["passed"], "exit_code": ran["exit_code"], "seconds": ran["seconds"], "command": ran["command"]}
    if not ran["passed"]:
        failed = FAILED_TEST_RE.findall(ran["output_tail"])
        telemetry(cell.root, "gate.evaluated", "build", lambda: {"gate": "build.resolve-main", "outcome": "refuse", "reason_code": "tests-fail",
                                                                 "overridden_by_reason": False, "tests_passed": False})
        raise BuildError(f"The tests fail on the resolved merge ({command}), so it is not committed"
                         + (f". Failing: {'; '.join(line.strip() for line in failed[:10])}" if failed else "")
                         + f". Fix the resolution so both sides' tests pass, then run build.py resolve-main {cell.ticket_id} --done again.\n"
                         + ran["output_tail"], code="tests-fail")
    during = str(conflict.get("during") or "start")
    loop = conflict.get("loop") if isinstance(conflict.get("loop"), int) else int(cell.state.get("loop") or 0)
    purpose = f"before revision {loop}" if during == "revise" else RESOLVE_PURPOSE.get(during, "before building")
    done = git(cell.work, "commit", "-q", "--no-edit", "-m", f"Merge {main} into {branch} {purpose} [{cell.ticket_id}]")
    if done.returncode != 0:
        raise BuildError(f"git could not commit the resolved merge of {main}; nothing was committed: " + (done.stderr.strip() or done.stdout.strip())[-600:],
                         code="main-merge-failed")
    merge_commit = git(cell.work, "rev-parse", "HEAD").stdout.strip()
    files = list(resolving.get("files") or conflict.get("files") or [])[:50]
    record = {"when": during, "loop": loop, "by": "builder", "main": main, "main_commit": theirs, "branch_commit": head, "merge_commit": merge_commit,
              "behind": conflict.get("behind"), "files": files, "extra_files": extra[:50], "tests_after": tests,
              "started_at": resolving.get("started_at"), "at": now()}
    record_resolution(cell, conflict, record)
    telemetry(cell.root, "gate.evaluated", "build", lambda: {"gate": "build.resolve-main", "outcome": "pass", "reason_code": None, "overridden_by_reason": False,
                                                             "resolved_by_builder": True, "synced_with_main": True, "files": len(files),
                                                             "extra_files": len(extra), "tests_passed": True})
    print(json.dumps({"status": "RESOLVED", "ticket_id": cell.ticket_id, "merge_commit": merge_commit[:12], "files": files, "extra_files": extra[:50],
                      **({"extra_files_note": (f"Besides the conflicted files, the resolution changed {', '.join(extra[:10])}, which neither {main} nor "
                                               "this ticket had changed. They are named in the build report for the verifier and the reviewers.")}
                         if extra else {}),
                      "tests": tests, "uses_a_round": False, "next": RESOLVE_NEXT.get(during, "The line names the next step.")}, indent=2, ensure_ascii=False))
    return 0


def record_resolution(cell: Cell, conflict: Dict[str, Any], record: Dict[str, Any]) -> None:
    """A conflict with main resolved (by the builder, or by a person): recorded in build.json and cell.json, and the ticket goes on
    as after any merge of main. A start or revision that found it takes it as its own merge; for the merge station's conflicts the
    approval was voided, the build report's head moves to the merge, and the ticket is verified and reviewed again on it."""
    during = record["when"]
    cell.state.setdefault("main_merges", []).append(record)
    cell.save()
    cell.info.pop("main_conflict", None)
    cell.info["main_resolution"] = {k: record.get(k) for k in ("when", "by", "name", "main", "main_commit", "branch_commit", "merge_commit", "files",
                                                               "extra_files", "tests_after", "at") if k in record}
    if during in ("start", "revise"):
        # The start or the revision that found the conflict runs next and takes this merge as its own (bring_up_to_date).
        cell.info["main_resolved"] = {**record, "findings": conflict.get("findings")}
    elif during == "between tasks":
        # The build carries on from the merge. The builder's --done ran the whole suite on it; a person's merge was not tested by
        # the station, so the whole suite runs at the next green or done step.
        if record.get("by") != "builder":
            mark_whole_suite_due(cell, record)
            cell.save()
    elif cell.info.get("stage") == "built":
        report = load_json(cell.root / "build-report.json", {}) or {}
        if isinstance(report, dict) and report:
            report["head"] = record["merge_commit"]
            if isinstance(report.get("main_merges"), dict):
                report["main_merges"].setdefault("merges", []).append(record)
            (cell.root / "build-report.json").write_text(json.dumps(report, indent=2, ensure_ascii=False) + "\n", encoding="utf-8")
    cell.save_info()


def person_resolution_problem(cell: Cell, conflict: Dict[str, Any], theirs: str, main: str) -> Optional[str]:
    """Why a person's own resolution of the conflict cannot be taken yet, in one plain sentence; None when it can."""
    if merging_commit(cell) is not None:
        return f"A merge of {main} is still under way in the ticket's checkout, so it is not resolved yet."
    if not is_ancestor(cell, theirs):
        return f"The ticket's branch does not hold {main} ({theirs[:12]}) yet, so the conflict is not resolved there."
    dirty = changed_files(cell)
    if dirty:
        return f"The ticket's checkout has uncommitted changes ({', '.join(dirty[:5])}), so the resolution is not committed yet."
    before = str(conflict.get("branch_commit") or "")
    changed = files_between(cell, before, "HEAD") if before and is_ancestor(cell, before) else []
    held = marker_files(cell, changed)
    if held:
        return f"Conflict markers are still in {', '.join(held[:10])} on the ticket's branch."
    if not spec_unchanged(cell):
        return f"The resolution on the ticket's branch changes the slice spec ({cell.info.get('spec_path')}), which only planning changes."
    return None


def accept_person_resolution(cell: Cell, conflict: Dict[str, Any], theirs: str, main: str, name: Optional[str], via: Optional[str]) -> int:
    """A person resolved the conflict themself (the option "I resolved it: carry on", or a commit the builder's step finds already on
    the branch): checked, then recorded as a person's resolution. Not resolved yet is said in one sentence, never refused: the builder
    can still resolve it."""
    problem = person_resolution_problem(cell, conflict, theirs, main)
    if problem:
        print(json.dumps({"status": "NOT_RESOLVED", "ticket_id": cell.ticket_id, "reason": problem,
                          "next": f"Nothing was recorded. Let the builder resolve it: run.py decide do {cell.ticket_id} resolve-main."},
                         indent=2, ensure_ascii=False))
        return 0
    head = git(cell.work, "rev-parse", "HEAD").stdout.strip()
    during = str(conflict.get("during") or "start")
    loop = conflict.get("loop") if isinstance(conflict.get("loop"), int) else int(cell.state.get("loop") or 0)
    before = str(conflict.get("branch_commit") or "")
    record = {"when": during, "loop": loop, "by": "person", **({"name": name} if name else {}), **({"via": via} if name and via else {}),
              "main": main, "main_commit": theirs, "branch_commit": before or None, "merge_commit": head, "behind": conflict.get("behind"),
              "files": list(conflict.get("files") or [])[:50], "at": now()}
    record_resolution(cell, conflict, record)
    telemetry(cell.root, "gate.evaluated", "build", lambda: {"gate": "build.resolve-main", "outcome": "pass", "reason_code": None, "overridden_by_reason": False,
                                                             "resolved_by_person": True, "synced_with_main": True})
    print(json.dumps({"status": "RESOLVED", "ticket_id": cell.ticket_id, "by": "person", "name": name, "merge_commit": head[:12],
                      "uses_a_round": False, "next": RESOLVE_NEXT.get(during, "The line names the next step.")}, indent=2, ensure_ascii=False))
    return 0


def no_test_command_at_start(cell: Cell) -> str:
    """Where the start looked for a test command, and both ways forward."""
    report = load_json(cell.project / ".factory" / "audit-report.json")
    named = ((report.get("commands") or {}).get("test") or {}).get("command") if isinstance(report, dict) else None
    audit = ("no .factory/audit-report.json" if not isinstance(report, dict) else
             f"only the audit's own check ({named}), which the build cannot run" if isinstance(named, str) and named.startswith("builtin:") else
             "no test command in .factory/audit-report.json")
    return (f"No test command is known for {cell.ticket_id}, so building cannot start: every step after the start runs the tests. Nothing was "
            "recorded and the ticket stays planned. The start looked at --test-cmd (not given), build.commands.test and audit.commands.test in "
            f".factory/config.json (neither set), and found {audit}. Either pass one to the start: build.py start {cell.ticket_id} --test-cmd "
            "\"<command>\", or set build.commands.test in .factory/config.json and start again. Use the command the plan or the project documents, "
            "or choose one. For a hardening ticket that installs the test tool itself, name the command it will use once installed: it need "
            "not run yet. It can be changed later while the build carries on: " + set_commands_hint(cell.ticket_id))


def start_setup(cell: Cell, args: argparse.Namespace, earlier: Any) -> Optional[Dict[str, Any]]:
    """The start's setup: the setup command (--setup-cmd, build.commands.setup, audit.commands.setup or the audit report's) is
    recorded and run in the ticket's checkout before the baseline, unless it already ran there on these dependency files.
    Nothing is recorded for a build without one, so such a build is as before."""
    command = find_command(cell, "setup", getattr(args, "setup_cmd", None))
    if not isinstance(command, str) or not command.strip():
        return None
    command = command.strip()
    try:
        shlex.split(command)
    except ValueError as exc:
        raise BuildError(f"The setup command cannot be read as a command ({exc}): check its quotes. Nothing was recorded.", code="command-unparsable")
    cell.state["setup_cmd"] = command
    if isinstance(earlier, dict):
        cell.state["setup_runs"] = earlier
    ran = ensure_setup(cell, save=False, at_start=True)
    if ran is not None:  # kept at once, so a start refused below (a failing baseline, say) does not set the checkout up again
        kept = load_json(cell.state_path, {}) or {}
        kept["setup_runs"] = cell.state["setup_runs"]
        write_json(cell.state_path, kept)
    if ran is None:
        return {"command": command, "ran": False, "why": "It already ran in this checkout, and its dependency files have not changed since."}
    return {"command": command, "ran": True, "seconds": ran["seconds"], "dependency_files": len(ran["files"])}


def where_words(cell: Cell) -> str:
    """One sentence on where this ticket is built, for the person watching: its own branch, in its own folder, and that the main
    branch is not touched until the merge. A ticket with no branch of its own (a project that is not a Git repository) says so."""
    branch = cell.info.get("branch")
    if not branch:
        return f"Building in the ticket's own folder ({cell.work}). This ticket has no branch of its own."
    return (f"Building on the branch {branch}, in the ticket's own folder ({cell.work}). Every task is committed there, and nothing "
            "touches the main branch until the merge station merges the approved ticket.")


def cmd_start(cell: Cell, args: argparse.Namespace) -> int:
    stage = cell.info.get("stage")
    if cell.state.get("tasks") and stage in ("building", "built"):
        raise BuildError(f"Building already started for {cell.ticket_id} (stage: {stage}). Use 'next' to continue, or 'revise' after a rejected review. "
                         "To give the build its test command, or change it, while it carries on: " + set_commands_hint(cell.ticket_id), code="already-started")
    if stage != "planned":
        raise BuildError(f"The ticket's stage is '{stage}', not 'planned'. The intent skill must finish the spec, contracts and plan first.", code="wrong-stage")
    gate = audit_gate(cell)
    # The start never accepts a build it cannot carry on: every later step runs the tests. With no command known, nothing is
    # recorded and the cell stays planned.
    if not find_command(cell, "test", args.test_cmd):
        raise BuildError(no_test_command_at_start(cell), code="no-test-command")
    ensure_isolated(cell)
    spec = cell.work / str(cell.info.get("spec_path"))
    if not spec.is_file() or hashlib.sha256(spec.read_text(encoding="utf-8-sig").encode("utf-8")).hexdigest() != cell.info.get("spec_sha256"):
        raise BuildError("The slice spec changed after it was finalized. Regroom the ticket with the intent skill before building.", code="spec-changed")
    plan_path = cell.root / "plan.md"
    if not plan_path.is_file() or not (cell.root / "spec.json").is_file():
        raise BuildError("plan.md or spec.json is missing from the ticket's folder.", code="plan-missing")
    tasks, _ = parse_plan(plan_path.read_text(encoding="utf-8"))
    if not tasks:
        raise BuildError("plan.md has no tasks.", code="plan-empty")
    dirty = changed_files(cell)
    if dirty:
        raise BuildError(f"The ticket's checkout has uncommitted changes ({', '.join(dirty[:5])}), and building starts from a clean checkout. Nothing was recorded. "
                         f"A person commits them on {cell.info.get('branch') or 'its branch'} in {cell.work}, or "
                         + set_aside_hint(cell.work, cell.ticket_id, "before the build") + "; then start again.", code="uncommitted-changes")
    waiting = adr_module().pending_acceptance(cell.info) if cell.info.get("risk") == "High" else []
    if waiting:
        raise BuildError(f"This High-risk ticket's plan proposes {', '.join(waiting)}, and no engineer has accepted it yet. The build waits for that "
                         "acceptance (cell.py adr-accept, on a person's word).", code="adr-not-accepted")
    if isinstance(cell.info.get("adr_conflict"), dict):
        raise BuildError(f"The plan cannot follow {cell.info['adr_conflict'].get('adr')}, and an engineer has not decided yet.", code="adr-conflict")
    for task in tasks:
        task["status"] = "pending"
    # A start refused after an earlier merge (a failing suite) keeps that merge on the branch: carry its record forward.
    merges = [item for item in cell.state.get("main_merges") or [] if isinstance(item, dict) and item.get("when") == "start"
              and is_ancestor(cell, str(item.get("merge_commit") or ""))] if cell.info.get("isolation") == "worktree" else []
    synced = bring_up_to_date(cell, "start", 0)
    if synced and not any(item.get("merge_commit") == synced.get("merge_commit") for item in merges):
        merges.append(synced)
    if synced:
        cell.state["main_merges"] = merges
        cell.save()  # recorded at once: the merge stays on the branch even if the start is refused below
    earlier_setup = cell.state.get("setup_runs")  # a start refused after its setup ran: the checkout stays set up
    earlier_brief = cell.state.get("brief")
    earlier_fetch = cell.state.get("main_fetch")  # when main's upstream was last fetched, and whether it could be reached
    hardening = HARDENING_LABEL in ticket_labels(cell)
    cell.state = {
        "ticket_id": cell.ticket_id, "slice_id": cell.info.get("slice_id"), "loop": 0, "started_at": now(),
        "baseline": git(cell.work, "rev-parse", "HEAD").stdout.strip(), "audit": gate, "hardening": hardening,
        "test_cmd": find_command(cell, "test", args.test_cmd), "lint_cmd": find_command(cell, "lint", args.lint_cmd),
        "suite": "unknown", "tasks": tasks, "test_files": [], "deviations": [], "main_merges": merges,
        "update_from_main": update_from_main_enabled(cell),
        **({"main_fetch": earlier_fetch} if isinstance(earlier_fetch, dict) else {}),
    }
    setup = start_setup(cell, args, earlier_setup)
    baseline: Dict[str, Any] = {"skipped": "Hardening ticket with no test command yet."}
    if hardening and not args.no_baseline and cell.state.get("test_cmd"):
        # A hardening ticket may start from a failing or missing suite; record what it started from.
        try:
            baseline = run_tests(cell)
            cell.state["suite"] = "green" if baseline["passed"] else "red"
            baseline["note"] = ("Hardening ticket: started from a passing suite." if baseline["passed"] else
                                "Hardening ticket: " + limit_words(cell, baseline, "carry on") if baseline["exit_code"] == 124 else
                                "Hardening ticket: the suite was already failing at the start.")
            baseline["failing_at_start"] = "" if baseline["passed"] else baseline["output_tail"]
        except BuildError as exc:
            baseline = {"skipped": f"Hardening ticket: the test command could not run at the start ({exc})."}
    elif args.no_baseline:
        if not hardening and gate["tier"] is not None:
            raise BuildError("--no-baseline is only for a project that has no test suite yet; this repository passed its audit, so its tests must pass on the ticket's branch.", code="no-baseline-not-allowed")
        baseline = {"skipped": args.no_baseline}
        cell.deviation(None, "no-baseline", args.no_baseline)
    elif not hardening:
        baseline = baseline_run(cell)
        if not baseline["passed"]:
            # A reason to doubt the audit: the next ticket's route runs it again before another build (audit_state.py).
            mark_audit_due(cell, "baseline-red-after-main" if merges else "baseline-red")
        if not baseline["passed"] and merges:
            last = merges[-1]
            audited = (load_json(cell.project / ".factory" / "audit-report.json", {}) or {}).get("head") if gate.get("tier") else None
            raise BuildError(
                f"The tests fail on the ticket's branch now that {last.get('main')} ({str(last.get('main_commit'))[:10]}) is merged into the branch, so building cannot start. "
                "Nothing has been built for this ticket yet, so its own work is not the cause. "
                + ("The audit found the tests in the project's own folder passing at this commit, so the failure comes from what the branch held from grooming "
                   f"(its spec and contracts) together with the newer code on {last.get('main')}. "
                   if gate.get("tier") in ("Gold", "Silver") and audited and audited == last.get("main_commit") else
                   f"The audit found the tests in the project's own folder passing at {str(audited)[:10]}, and {last.get('main')} has moved since: either its newer "
                   "code fails its own tests, or what the branch held from grooming (its spec and contracts) does not fit it. The audit runs again "
                   "before the next build to tell. " if gate.get("tier") in ("Gold", "Silver") and audited else
                   f"Either {last.get('main')}'s own tests fail at this commit (run the audit), or what the branch held from grooming (its spec and "
                   f"contracts) does not fit the newer code on {last.get('main')}. ")
                + "Look at the output below. If the test command is wrong, start again with --test-cmd \"<command>\". If the contracts no longer "
                f"fit the newer code, a person has the ticket planned again, which keeps everything: cell.py replan {cell.ticket_id} --reason \"<why>\".\n"
                + baseline["output_tail"],
                code="baseline-red-after-main")
        if not baseline["passed"]:
            behind = cell.info.get("isolation") == "worktree" and not is_ancestor(cell, git(cell.project, "rev-parse", "HEAD").stdout.strip())
            where = ("The ticket's branch was not brought up to date with the project's own folder (build.update_from_main is off), so this is the branch's own state."
                     if behind else "The ticket's branch is up to date with the project's own folder, so the tests in the project's own folder fail too: run the audit, and harden the repository first.")
            raise BuildError("The tests already fail on the ticket's branch before any change, so building cannot start. Nothing was recorded for this build; "
                             "the readiness audit is marked due, so it runs again before the next build. " + where
                             + f" If the test command itself is wrong ({cell.state.get('test_cmd')}), start again with --test-cmd \"<command>\".\n"
                             + baseline["output_tail"], code="baseline-red")
        cell.state["suite"] = "green"
        cell.state["test_file_check"] = calibrate_test_file(cell)
        remember_python_check(cell, cell.state["test_file_check"])
    cell.state["suite_mode"] = suite_mode(cell)
    cell.state.setdefault("test_time", {"focused_runs": 0, "focused_seconds": 0.0})
    limit = limit_at_start(cell, baseline) if isinstance(baseline.get("seconds"), (int, float)) else None
    runners = runners_at_start(cell, tasks) if cell.state.get("test_file_check") is not None else None
    checks = record_checks_at_start(cell, args)  # the format command, and lint's state before any change, beside the baseline
    planned = plan_lanes_at_start(cell, plan_path.read_text(encoding="utf-8"), args)
    if planned is not None:
        cell.state["lanes"] = planned
    cell.state["baseline_run"] = {k: v for k, v in baseline.items() if k not in ("output_tail", "output", "limit_seconds")}
    estimate = estimate_at_start(cell, bool(runners and runners["fast"]))
    if estimate is not None:
        cell.state["estimate"] = estimate
    cell.info.update({"stage": "building", "human_review_required": bool(gate["human_review_required"]) or cell.info.get("risk") == "High"})
    brief = ensure_brief(cell, earlier_brief)  # written again only when the plan, the spec's ADRs or the commands changed what it says
    cell.save()
    cell.save_info()
    telemetry(cell.root, "gate.evaluated", "build", lambda: {"gate": "build.start", "outcome": "pass", "reason_code": None, "overridden_by_reason": False,
                                                             "audit_tier": gate.get("tier")})
    cell.report_overrides(None)
    telemetry(cell.root, "station.entered", "build", lambda: {"stage": "building", "tasks": len(tasks), "synced_with_main": bool(synced),
                                                             **({"resolved_by_builder": True} if synced and synced.get("by") == "builder" else {})})
    answer = {
        "status": "STARTED", "ticket_id": cell.ticket_id, "workdir": str(cell.work), "branch": cell.info.get("branch"),
        "where": where_words(cell),
        "tasks": len(tasks), "test_cmd": cell.state["test_cmd"], "lint_cmd": cell.state["lint_cmd"], "audit": gate,
        "new_tests_run_alone": cell.state.get("test_file_check") or {"trusted": False, "why": "no passing baseline run to check a single-file run against"},
        "suite_mode": cell.state["suite_mode"],
        "adrs": adrs_in_force(cell),
        **({"brief": str(cell.root / BRIEF)} if brief else {}),
        "synced_with_main": merge_note(synced),
        **main_words(cell, synced),
        "next": f"{tasks[0]['id']} [{tasks[0]['kind']}]",
    }
    if setup is not None:
        answer["setup"] = setup
    if runners is not None:
        answer["focused"] = {kind: entry for kind, entry in runners["runners"].items()}
        if suite_mode(cell) == "every-task":
            answer["tests_at_each_step"] = "build.suite is every-task: every green and done step runs the whole suite, as before 0.36.0."
        elif runners["note"]:
            answer["tests_at_each_step"] = runners["note"]
        elif (baseline.get("seconds") or 0) < ALWAYS_WHOLE_SECONDS:
            answer["tests_at_each_step"] = (f"One whole run of the tests takes under {int(ALWAYS_WHOLE_SECONDS)} seconds, so every green and done "
                                            "step runs the whole suite; red runs the task's new tests.")
        else:
            answer["tests_at_each_step"] = ("Each step runs the tests that can tell whether it works: red the task's new tests, green and done "
                                            "the ticket's tests. The whole suite runs at checkpoints: the last step of each lane, the join, the "
                                            f"finish, and whenever {CHECKPOINT_SHARE} times its last run has passed since it last ran.")
    if limit is not None:
        answer["time_limit"] = limit
    if estimate is not None:
        answer["estimate"] = estimate["says"]
    if planned is not None:
        answer["lanes"] = {"count": len(planned["lanes"]), "lanes": [{"lane": entry["lane"], "tasks": entry["tasks"]} for entry in planned["lanes"]],
                           "before": planned["plan"]["before"], "after": planned["plan"]["after"],
                           "note": "Do the tasks before the lanes here, in order. When 'next' answers LANES, stop and report: the line starts "
                                   "one builder per lane and joins them."}
    answer.update({key: value for key, value in checks.items() if value})
    if command_env is not None and command_env.notices(cell.project):  # said once, and only when a cache was pointed elsewhere
        answer["caches"] = command_env.notices(cell.project)
    if command_env is not None:  # the number every project command in this checkout gets, to build a port from
        number = command_env.checkout_number(cell.work)
        answer["checkout_number"] = {command_env.INDEX_VARIABLE: number, command_env.PORT_VARIABLE: command_env.port_base(number)}
    print(json.dumps(answer, indent=2))
    return 0


def spec_excerpt(cell: Cell, ids: Sequence[str]) -> Dict[str, Any]:
    spec = load_json(cell.root / "spec.json", {}) or {}
    wanted = set(ids)
    excerpt: Dict[str, Any] = {
        "requirements": [e for key in ("invariants", "functional_requirements") for e in spec.get(key) or [] if e.get("id") in wanted],
        "scenarios": [s for s in spec.get("scenarios") or [] if s.get("id") in wanted],
    }
    matrix = spec.get("decision_matrix") or {}
    rules = [rule for rule in matrix.get("rules") or [] if wanted & set(rule.get("covers") or [])]
    if rules:
        cases = [case for case in matrix.get("cases") or [] if case.get("rule") in {rule["id"] for rule in rules}]
        excerpt["matrix"] = {"rules": [rule["id"] for rule in rules], "cases": len(cases), "read": "decision_matrix.cases in spec.json"}
    return excerpt


def main_words(cell: Cell, synced: Optional[Dict[str, Any]]) -> Dict[str, str]:
    """What an answer says about main beyond the merge itself: that the remote could not be reached (said once), and that local main
    and its upstream have diverged. Empty when there is nothing to say."""
    fresh = cell.fresh_main or {}
    words = [fresh["said"]] if fresh.get("said") else []
    if fresh.get("note") and not fresh.get("source") and not (synced and synced.get("note")):
        words.append(fresh["note"])
    return {"main_note": " ".join(words)} if words else {}


def main_tips(cell: Cell) -> List[str]:
    """The project's own folder's HEAD and, when its branch has an upstream, that upstream's commit as last fetched: one git call
    when it has one, two when it has none."""
    both = git(cell.project, "rev-parse", "--verify", "-q", "HEAD", "HEAD@{upstream}")
    if both.returncode == 0 and len(both.stdout.split()) == 2:
        return both.stdout.split()
    return [git(cell.project, "rev-parse", "--verify", "-q", "HEAD").stdout.strip()]


def stale_conflict(cell: Cell, conflict: Dict[str, Any]) -> bool:
    """A conflict found between tasks that no resolution is under way for, while the project's own folder has moved on since: it is
    tried again, as a start's conflict is when main moves on (the routing sheet then names the build, not resolve-main), so a
    newer main may merge cleanly."""
    if isinstance(conflict.get("resolving"), dict):
        return False
    local = git(cell.project, "rev-parse", "--verify", "-q", "HEAD").stdout.strip()
    return bool(local) and local != conflict.get("main_commit")


def between_tasks_refusal(cell: Cell) -> Optional[str]:
    """Why main cannot be brought into the ticket's branch between tasks now, with what to do; None when it can."""
    record = lane_record(cell)
    if record is not None and record.get("state") == "open":
        return (f"The ticket's lanes are open, and each lane was forked from the ticket's branch, so main is not brought in now. The lanes "
                f"are joined first; then build.py next {cell.ticket_id} brings main in before the next task.")
    dirty = changed_files(cell)
    if dirty:
        task = cell.next_task()
        step = f"its step (build.py {STEP_FOR[task['kind']]} {cell.ticket_id} {task['id']})" if task else "its step"
        return (f"A task's changes are not committed yet ({', '.join(dirty[:5])}), so main is not brought in now. Finish the task with "
                f"{step} first, then run build.py update {cell.ticket_id}.")
    if cell.state.get("suite") == "red":
        task = cell.next_task()
        named = f"{task['id']} [{task['kind']}]" if task else "the next [impl] task"
        return (f"The last [test] task's new test is seen failing and {named} makes it pass, so main is not brought in now: a merge would "
                f"split the red-to-green pair. Do {named} first, then run build.py update {cell.ticket_id}.")
    return None


def update_between_tasks(cell: Cell, asked: bool = False) -> Optional[Dict[str, Any]]:
    """Bring main into the ticket's branch between tasks: the same merge, record and refusals as at the start. build.py next calls it
    before each task, and it does nothing (no error, no git call beyond reading main's two tips) when main has not moved, a task's
    changes are uncommitted, the suite is red, the lanes are open, or build.update_from_main is false. build.py update (asked)
    calls it after its own refusals. Returns the merge record, or None."""
    if not update_from_main_enabled(cell) or cell.info.get("isolation") != "worktree":
        return None
    conflict = cell.info.get("main_conflict") if isinstance(cell.info.get("main_conflict"), dict) else None
    if conflict is not None and not (conflict.get("during") == "between tasks" and stale_conflict(cell, conflict)):
        main = conflict.get("source") or conflict.get("main") or main_name(cell)
        raise BuildError(f"A conflict with {main} is recorded for this ticket ({', '.join(str(name) for name in (conflict.get('files') or [])[:10]) or 'some files'}), "
                         f"so no task is given until it is resolved. The builder resolves it: build.py resolve-main {cell.ticket_id} (it also takes a "
                         f"merge a person already made), then build.py next {cell.ticket_id}. It uses no round.", code="main-conflict")
    if not asked:
        if cell.state.get("suite") == "red":
            return None
        record = lane_record(cell)
        if record is not None and record.get("state") == "open":
            return None
        if conflict is None and not (fetch_main_enabled(cell) and fetch_due(cell, "between tasks")):
            seen = main_tips(cell)
            if seen == cell.state.get("main_seen"):
                return None
        if changed_files(cell):
            return None
    synced = bring_up_to_date(cell, "between tasks", int(cell.state.get("loop") or 0), fetch_as="update" if asked else None)
    cell.state["main_seen"] = main_tips(cell)
    if synced:
        if asked:
            synced["asked"] = True
        cell.state.setdefault("main_merges", []).append(synced)
        mark_whole_suite_due(cell, synced)
    cell.save()
    return synced


def brought_in_words(record: Dict[str, Any]) -> str:
    """One sentence on what a merge between tasks brought in: how many commits, from where."""
    count = record.get("behind")
    return (f"{count} commit{'s' if count != 1 else ''} from {record.get('source') or record.get('main')} "
            f"({str(record.get('main_commit'))[:10]}) {'were' if count != 1 else 'was'} brought into the ticket's branch before this task "
            f"(merge commit {str(record.get('merge_commit'))[:10]}), so the whole suite runs at the next green or done step.")


def cmd_next(cell: Cell, args: argparse.Namespace) -> int:
    cell.require_started()
    if getattr(args, "lane", None):
        return lane_next(cell, args.lane, getattr(args, "holder", None))
    record = lane_record(cell)
    if record is not None and record.get("state") == "open":
        raise BuildError(lanes_open_refusal(cell, record), code="lanes-open")
    if cell.info.get("stage") == "building":
        recover_interrupted(cell)
    synced = update_between_tasks(cell) if cell.info.get("stage") == "building" else None
    said: Dict[str, Any] = {}
    if synced:
        said["main"] = {"brought_in": brought_in_words(synced), **({"note": synced["note"]} if synced.get("note") else {}),
                        "merge_commit": synced["merge_commit"]}
    words = main_words(cell, synced)
    if words:
        said.setdefault("main", {})["note"] = " ".join(part for part in (said.get("main", {}).get("note"), words["main_note"]) if part)
    task = cell.next_task()
    if record is not None and record.get("state") == "planned" and task is not None and lane_of(cell, task["id"]):
        print(json.dumps({"status": "LANES", "lanes": [entry["lane"] for entry in record["lanes"]], **said, "next": LANES_NEXT}, indent=2))
        return 0
    if task is None:
        print(json.dumps({"status": "ALL_TASKS_DONE", **said, "next": f"build.py finish {cell.ticket_id}"}, indent=2))
        return 0
    done = sum(1 for t in cell.state["tasks"] if t["status"] == "done")
    brief = refresh_brief(cell)
    print(json.dumps({
        "task": task["id"], "kind": task["kind"], "complete_with": STEP_FOR[task["kind"]], "text": task["text"],
        "files": task["files"] or "The plan names no files for this task.", "progress": f"{done} of {len(cell.state['tasks'])} done",
        "suite": cell.state["suite"], "workdir": str(cell.work), **said, "spec": spec_excerpt(cell, task["ids"]),
        "brief": str(cell.root / BRIEF) if brief else brief_path(cell), "adrs_for_task": adrs_for_task(cell, task),
    }, indent=2, ensure_ascii=False))
    return 0


def cmd_update(cell: Cell, args: argparse.Namespace) -> int:
    """Bring main into the ticket's branch now, between tasks: for a builder or a person who knows main has what the ticket needs.
    The same merge, record and refusals as build.py next makes on its own; refused, with what to do, while a task's changes are
    uncommitted, the suite is red or the lanes are open."""
    cell.require_started()
    stage = cell.info.get("stage")
    if stage != "building":
        raise BuildError(f"{cell.ticket_id} is not being built now (its stage is '{stage}'), so main is not brought in here. A revision brings main in "
                         "when it starts (build.py revise), and the merge station brings it in before landing.", code="wrong-stage")
    if not update_from_main_enabled(cell):
        raise BuildError("build.update_from_main is false in .factory/config.json, so the station does not bring main into the ticket's branch. "
                         f"Set it to true (or remove it), then run build.py update {cell.ticket_id} again.", code="update-off")
    if cell.info.get("isolation") != "worktree":
        raise BuildError(f"{cell.ticket_id} has no branch of its own, so there is nothing to bring main into: it is built in the project's own folder.",
                         code="no-worktree")
    refusal = between_tasks_refusal(cell)
    if refusal:
        raise BuildError(refusal, code="not-between-tasks")
    synced = update_between_tasks(cell, asked=True)
    fresh = cell.fresh_main or {}
    source = fresh.get("source") or fresh.get("main") or main_name(cell)
    if not synced:
        answer: Dict[str, Any] = {
            "status": "UP_TO_DATE", "ticket_id": cell.ticket_id, "main": source, "main_commit": str(fresh.get("commit") or "")[:10],
            "next": (f"The ticket's branch already holds {source}. If the code a task needs is still not in {cell.work}, it is not on {source} "
                     f"yet: carry on with build.py next {cell.ticket_id}, and run this again once it is.")}
    else:
        answer = {"status": "MERGED", "ticket_id": cell.ticket_id, "brought_in": brought_in_words(synced).replace(" before this task", ""),
                  "record": synced, "next": f"Carry on with build.py next {cell.ticket_id}."}
        if synced.get("note"):
            answer["note"] = synced["note"]
    answer.update(main_words(cell, synced))
    print(json.dumps(answer, indent=2, ensure_ascii=False))
    return 0


def failure_excerpt(output: str, stems: Sequence[str]) -> str:
    """The part of a failing run that concerns the test just written, not whatever failed last."""
    positions = [output.find(stem) for stem in stems if stem and output.find(stem) >= 0]
    if not positions:
        return output.strip()[-600:]
    start = max(0, min(positions) - 200)
    return output[start:start + 800].strip()


def cmd_red(cell: Cell, args: argparse.Namespace) -> int:
    cell = route(cell, args.task, getattr(args, "holder", None), "red")
    recovered = reached_by_recovery(cell, args.task, "red")
    if recovered is not None:
        return recovered_answer(cell, recovered)
    task = take(cell, args.task, "red")
    files = changed_files(cell)
    if args.written_early:
        # An earlier task committed this task's test along with its own. Nothing is left to write;
        # record the slip for the reviewers rather than strand the ticket or pad a file.
        if files:
            raise BuildError(f"--written-early is for a test that is already committed, but {task['id']} has uncommitted changes: {', '.join(files)}.", code="written-early-has-changes")
        if not cell.state.get("test_files"):
            raise BuildError("--written-early needs an earlier committed test; none has been committed yet.", code="written-early-no-test")
        cell.deviation(task["id"], "test-written-early", args.written_early)
        task.update({"status": "done", "commit": None, "files_changed": [], "first_run": "not-run", "at": now(), "loop": cell.state.get("loop", 0),
                     "note": "No change: its test was committed by an earlier task. " + args.written_early})
        if cell.lane:
            task["lane"] = cell.lane
        cell.tick(task["id"])
        cell.save()
        cell.report_overrides(task["id"])
        telemetry(cell.root, "build.task_completed", "build", lambda: task_completed(cell, task, "red", "not-run", None))
        following = cell.next_task()
        print(json.dumps({"status": "DONE", "task": task["id"], "commit": None, "note": task["note"], "suite": cell.state["suite"],
                          "next": f"{following['id']} [{following['kind']}]" if following else cell.all_done_hint()}, indent=2))
        return 0
    check_scope(cell, task, files, args)
    if task.get("ids") and not cell.state.get("hardening"):
        # The finish check needs every spec ID named by a test. Checked here too, while this test can still be
        # edited: once it is committed it is frozen, and a missing ID would strand the ticket at the end.
        missing, respelled = unnamed_ids(cell, task["ids"], [*cell.state.get("test_files", []), *files])
        if missing:
            raise BuildError(f"{task['id']}: the plan gives this test {', '.join(task['ids'])}, but no test names {', '.join(missing)}"
                             + (f" (found in another spelling: {', '.join(respelled)})" if respelled else "") + ". " + ID_SPELLING
                             + " Add it to the test you just wrote, then run this step again.", code="red-ids-not-named")
    # A test task asks one thing: does the new test fail? Where this cell has checked that a test file can be run on
    # its own, only the new test files are run. If they pass on their own, the whole suite is run and the rules are
    # exactly as before.
    mine = run_this_tasks_tests(cell, files)
    if mine is not None:
        count_focused(cell, mine["seconds"])
        # This task's own tests were each run alone. What the rest of the file or the suite does says nothing about them.
        task["tests_first_run"] = {"failed": mine["failed"], "passed": mine["passed"]}
        result = {"exit_code": 1 if mine["failed"] else 0, "seconds": mine["seconds"], "passed": not mine["failed"], "output": mine["output"],
                  "output_tail": output_excerpt(mine["output"]), "scope": "new tests only", "one_at_a_time": True}
        note = "Seen failing before the implementation."
        if mine["passed"]:
            names = ", ".join(mine["passed"][:8]) + (f" and {len(mine['passed']) - 8} more" if len(mine["passed"]) > 8 else "")
            if not args.covered:
                raise BuildError(
                    f"{task['id']}: {len(mine['passed'])} of this task's {len(mine['passed']) + len(mine['failed'])} new test(s) already pass before any code is written "
                    f"({names}), so they were never seen failing. Either they do not exercise new behavior, or earlier work already satisfies them. If earlier "
                    "work satisfies them, rerun with --covered \"<which task and why>\"; the reviewers are told.", code="red-before-green")
            cell.deviation(task["id"], "test-passed-first-run", f"{args.covered} (passing on first run: {names})")
            note = ("Passed on its first run: " + args.covered) if not mine["failed"] else f"{len(mine['failed'])} seen failing; {len(mine['passed'])} passed on first run: {args.covered}"
        elif args.covered:
            note += " (--covered was given but not needed: every new test fails, so nothing was recorded for it.)"
        if mine["failed"]:
            cell.state["suite"] = "red"
        cell.state["test_files"] = sorted(set(cell.state.get("test_files", [])) | set(files))
        task["first_run"] = "fail" if mine["failed"] else "pass"
        task["failure_tail"] = failure_excerpt(result["output"], [Path(name).stem for name in files]) if mine["failed"] else ""
        complete(cell, task, files, result, note)
        return 0
    # Every runner whose single-file run this build trusts: only the new test files. A pass alone, or no trusted run, falls back
    # to the whole suite, judged exactly as before.
    alone, _ = focused_plan(cell, files, strict=True)
    result = None
    if alone:
        result = run_focused(cell, alone)
        result["scope"] = SCOPE_NEW
        if result["exit_code"] == 124:
            raise BuildError(f"{task['id']}: " + limit_words(cell, result, "run this step again", "the run of the new tests"), code=LIMIT_CODE)
        if result["passed"]:
            result = None
    if result is None:
        result = run_tests(cell)
        result["scope"] = SCOPE_WHOLE
        if result["exit_code"] == 124:
            raise BuildError(f"{task['id']}: " + limit_words(cell, result, "run this step again"), code=LIMIT_CODE)
    note = "Seen failing before the implementation."
    if result["passed"]:
        if not args.covered:
            raise BuildError(
                f"{task['id']}: the suite passes with the new test, so the test was never seen failing. Either it does not exercise new behavior "
                "(check that it runs and asserts what the task says), or earlier work already satisfies it. If earlier work satisfies it, "
                "rerun with --covered \"<which task and why>\"; the reviewers are told.", code="red-before-green"
            )
        cell.deviation(task["id"], "test-passed-first-run", args.covered)
        note = "Passed on its first run: " + args.covered
    else:
        # A red only counts if the new test took part in it. A suite that fails before reaching the test
        # (a broken command, a folder that cannot be loaded) says nothing about the behavior under test.
        stems = sorted({Path(name).stem for name in files if Path(name).suffix and Path(name).stem not in ("__init__", "conftest")})
        if stems and not any(stem in result["output"] for stem in stems):
            if not args.unrelated_failure:
                raise BuildError(
                    f"{task['id']}: the suite fails, but its output never mentions the test you wrote ({', '.join(stems)}), so it may be failing before it "
                    "reaches that test: a wrong test command, a folder the runner cannot load, or an unrelated error. Read the output below. If the test "
                    f"command is wrong, give the right one and run this step again ({set_commands_hint(cell.ticket_id)}); the test you wrote is kept. "
                    "If the project's layout is wrong, that is a plan defect to report. If the failure really is your test's, rerun with "
                    "--unrelated-failure \"<how you know>\"; the reviewers are told.\n" + result["output_tail"], code="red-attribution"
                )
            cell.deviation(task["id"], "red-not-attributed", args.unrelated_failure)
        cell.state["suite"] = "red"
    cell.state["test_files"] = sorted(set(cell.state.get("test_files", [])) | set(files))
    task["first_run"] = "pass" if result["passed"] else "fail"
    task["failure_tail"] = "" if result["passed"] else failure_excerpt(result["output"], [Path(name).stem for name in files])
    complete(cell, task, files, result, note)
    return 0


def unnamed_ids(cell: Cell, wanted: Sequence[str], names: Sequence[str]) -> Tuple[List[str], List[str]]:
    """The spec IDs among `wanted` that none of the given test files names exactly as the spec writes them,
    and, of those, the ones that do appear in another spelling (fr02, FR_02, ac01): the usual slip, because a
    function name cannot hold a hyphen."""
    text = "".join((cell.work / name).read_text(encoding="utf-8", errors="replace") for name in sorted(set(names)) if (cell.work / name).is_file())
    missing = [identifier for identifier in wanted if not re.search(rf"\b{re.escape(identifier)}\b", text)]
    respelled = [identifier for identifier in missing
                 if re.search(rf"(?<![A-Za-z0-9]){identifier.split('-')[0]}[-_ ]?{identifier.split('-')[1]}(?![0-9])", text, re.IGNORECASE)]
    return missing, respelled


ID_SPELLING = ("Write each ID exactly as the spec does, with its capitals and hyphen (FR-02, not fr02 or FR_02), in the test's docstring or a comment: "
               "a function name cannot hold a hyphen, so an ID in a name alone is not counted.")


def committed_text(cell: Cell, names: Sequence[str]) -> str:
    """The committed (HEAD) contents of the given files, joined; files missing at HEAD add nothing."""
    parts = []
    for name in names:
        shown = git(cell.work, "show", f"HEAD:{name}")
        if shown.returncode == 0:
            parts.append(shown.stdout)
    return "\n".join(parts)


def green_already_done(cell: Cell, task: Dict[str, Any], files: Sequence[str], reason: str) -> int:
    """An [impl] task whose code an earlier task already wrote. Nothing is left to change, so there is
    nothing to commit; accepted only when the task changed nothing, every spec ID the plan gives it is
    already named by a committed test, and the whole suite passes. Recorded for the reviewers."""
    if files:
        raise BuildError(f"--already-done is for an [impl] task that has nothing left to change, but {task['id']} has uncommitted changes: "
                         f"{', '.join(files)}. Complete it with 'green' without the flag.", code="already-done-has-changes")
    ids = list(task.get("ids") or [])
    if not ids and task.get("added_by") not in ("join", "set-commands"):
        raise BuildError(f"--already-done needs the plan to give {task['id']} the spec IDs it implements, so that their tests can be checked; "
                         "it gives none. Do the task's work, or report a plan defect.", code="already-done-no-ids")
    tests = committed_text(cell, cell.state.get("test_files", []))
    untested = [identifier for identifier in ids if not re.search(rf"\b{re.escape(identifier)}\b", tests)]
    if untested:
        raise BuildError(f"--already-done is accepted only when committed tests already name every ID {task['id']} carries; none names "
                         f"{', '.join(untested)}. The work is not proven done: do the task's work.", code="already-done-not-covered")
    result = judge_step(cell, "green", task, files)
    if not result["passed"]:
        raise BuildError(f"{task['id']}: {judged_words(result, 'the suite does not pass', 'the ticket' + chr(39) + 's tests do not pass')}, so the task is "
                         f"not already done.{result.get('since_words') or ''}\n{result['output_tail']}", code="suite-red")
    cell.state["suite"] = "green"
    cell.deviation(task["id"], "impl-already-done", reason)
    task.update({"status": "done", "commit": None, "files_changed": [], "at": now(), "loop": cell.state.get("loop", 0),
                 "test_run": {"exit_code": result["exit_code"], "seconds": result["seconds"], "scope": result["scope"]},
                 "note": "No change: an earlier task already implemented it; " + judged_words(result, "suite green. ", "the ticket's tests pass. ")
                         + reason + flaky_words(result) + heavy_words(result)})
    if cell.lane:
        task["lane"] = cell.lane
    cell.tick(task["id"])
    cell.save()
    cell.report_overrides(task["id"])
    telemetry(cell.root, "build.task_completed", "build", lambda: task_completed(cell, task, "green", None, None))
    following = cell.next_task()
    print(json.dumps({"status": "DONE", "task": task["id"], "commit": None, "note": task["note"], "suite": cell.state["suite"],
                      "next": f"{following['id']} [{following['kind']}]" if following else cell.all_done_hint()}, indent=2))
    return 0


def cmd_green(cell: Cell, args: argparse.Namespace) -> int:
    cell = route(cell, args.task, getattr(args, "holder", None), "green")
    recovered = reached_by_recovery(cell, args.task, "green")
    if recovered is not None:
        return recovered_answer(cell, recovered)
    task = take(cell, args.task, "green")
    try:
        return green_step(cell, task, args)
    except BuildError as exc:
        raise refused_attempt(cell, task, exc)


def green_step(cell: Cell, task: Dict[str, Any], args: argparse.Namespace) -> int:
    files = changed_files(cell)
    if args.already_done:
        return green_already_done(cell, task, files, args.already_done)
    check_scope(cell, task, files, args)
    result = judge_step(cell, "green", task, files)
    if not result["passed"]:
        raise BuildError(f"{task['id']}: {judged_words(result, 'the suite does not pass yet', 'the ticket' + chr(39) + 's tests do not pass yet')}, so "
                         "nothing was committed." + (" " + result["ran_twice"] if result.get("ran_twice") else "") + (result.get("since_words") or "")
                         + f"\n{result['output_tail']}", code="suite-red")
    checked = checks_at_green(cell, task)  # the lint command (and, for a fix task, the format check); refuses before any commit
    cell.state["suite"] = "green"
    complete(cell, task, files, result, judged_words(result, "Suite green.", "The ticket's tests pass; the whole suite runs at the next checkpoint.")
             + flaky_words(result) + heavy_words(result) + checked)
    return 0


def cmd_done(cell: Cell, args: argparse.Namespace) -> int:
    cell = route(cell, args.task, getattr(args, "holder", None), "done")
    recovered = reached_by_recovery(cell, args.task, "done")
    if recovered is not None:
        return recovered_answer(cell, recovered)
    task = take(cell, args.task, "done")
    try:
        return done_step(cell, task, args)
    except BuildError as exc:
        raise refused_attempt(cell, task, exc)


def done_step(cell: Cell, task: Dict[str, Any], args: argparse.Namespace) -> int:
    files = changed_files(cell)
    check_scope(cell, task, files, args)
    result = None
    note = "Committed while tests are still red for the next implementation task."
    if cell.state["suite"] == "green":
        result = judge_step(cell, "done", task, files)
        if not result["passed"]:
            raise BuildError(f"{task['id']}: " + judged_words(result, "the suite was green and this change broke it",
                                                              "the ticket's tests were passing and this change broke them")
                             + ", so nothing was committed." + (" " + result["ran_twice"] if result.get("ran_twice") else "")
                             + (result.get("since_words") or "") + f"\n{result['output_tail']}", code="suite-broken")
        note = (judged_words(result, "Suite still green.", "The ticket's tests still pass; the whole suite runs at the next checkpoint.") + flaky_words(result)
                + heavy_words(result))
    elif cell.state["suite"] == "unknown":
        note = "Committed before the suite exists."
    complete(cell, task, files, result, note)
    return 0


def cmd_add_task(cell: Cell, args: argparse.Namespace) -> int:
    cell.require_started()
    loop = cell.state.get("loop", 0)
    if loop == 0 or cell.info.get("stage") != "building":
        raise BuildError("Tasks are added only during a revision round. The plan comes from the intent skill; if it is wrong, report a plan defect instead.", code="not-revising")
    folder = adr_folder(cell)
    decisions = [name for name in args.file if adr_module().in_folder(name[2:] if name.startswith("./") else name, folder)]
    if decisions:
        raise BuildError(f"A task may not change architecture decision records ({', '.join(decisions[:3])}): only people change an ADR.", code="adr-files")
    count = sum(1 for task in cell.state["tasks"] if task["id"].startswith(f"R{loop}-"))
    task_id = f"R{loop}-T{count + 1:02d}"
    text = " ".join(args.text.split())
    check_task_ids(cell, task_id, text, f"build.py add-task {cell.ticket_id} --kind {args.kind} --text \"<text>\"")
    cell.state["tasks"].append({"id": task_id, "kind": args.kind, "text": text, "ids": sorted(set(ID_RE.findall(text))), "files": sorted(set(args.file)), "status": "pending"})
    plan = cell.root / "plan.md"
    if plan.is_file():
        body = plan.read_text(encoding="utf-8")
        line = f"- [ ] {task_id} [{args.kind}] {text}" + (" — " + ", ".join(f"`{name}`" for name in args.file) if args.file else "")
        marker = "\n## File touch map"
        body = body.replace(marker, f"{line}\n{marker}", 1) if marker in body else body.rstrip("\n") + "\n" + line + "\n"
        plan.write_text(body, encoding="utf-8")
    cell.save()
    print(json.dumps({"status": "ADDED", "task": task_id, "kind": args.kind}, indent=2))
    return 0


def spec_ids(cell: Cell) -> Optional[List[str]]:
    """The requirement IDs the ticket's spec holds (as the finish reads them from spec.json), or None when spec.json cannot be read."""
    spec = load_json(cell.root / "spec.json")
    if not isinstance(spec, dict):
        return None
    return sorted({str(e["id"]) for key in ("invariants", "functional_requirements", "scenarios") for e in spec.get(key) or []
                   if isinstance(e, dict) and e.get("id")})


def check_task_ids(cell: Cell, task_id: str, text: str, again: str) -> None:
    """A revision task names only requirement IDs the ticket's spec has: a mistyped one would leave the task tied to nothing."""
    named = sorted(set(ID_RE.findall(text)))
    known = spec_ids(cell)
    if not named or known is None:
        return
    unknown = [item for item in named if item not in known]
    if unknown:
        raise BuildError(f"The text of {task_id} names {', '.join(unknown)}, which the ticket's spec does not have, so nothing was changed. "
                         + (f"The spec's IDs are: {', '.join(known)}. " if known else "The spec has no requirement IDs, so the task names none. ")
                         + f"Write the text again with IDs from the spec: {again}.", code="unknown-requirement-id")


STARTED_TASK_KEYS = ("commit", "first_run", "tests_first_run", "test_run", "files_changed", "started_at")


def cmd_edit_task(cell: Cell, args: argparse.Namespace) -> int:
    """Rewrite a revision task that is still pending, before any step was taken on it: its text and, when given, its files, in
    build.json and plan.md, under the same checks as add-task. Its ID and kind stay."""
    cell.require_started()
    loop = cell.state.get("loop", 0)
    if loop == 0 or cell.info.get("stage") != "building":
        raise BuildError("Tasks are edited only during a revision round, as they are added. The plan comes from the intent skill; if it is wrong, "
                         "report a plan defect instead.", code="not-revising")
    task = cell.task(args.task)
    if not re.match(r"^R\d+-T\d+$", task["id"]):
        raise BuildError(f"{task['id']} is a task of the plan, not one added in a revision round, so it is not edited here. If it is wrong, "
                         "report a plan defect; in a revision round, build.py add-task adds the task it needs.", code="not-a-revision-task")
    if task.get("status") == "done" or any(task.get(key) for key in STARTED_TASK_KEYS):
        raise BuildError(f"{task['id']} has been worked on already ({'done' if task.get('status') == 'done' else 'a step ran on it'}), so its record "
                         f"stays as it is. Add a task for what is still needed: build.py add-task {cell.ticket_id} --kind {task['kind']} --text \"<text>\".",
                         code="task-started")
    files = sorted(set(args.file)) if args.file else list(task.get("files") or [])
    folder = adr_folder(cell)
    decisions = [name for name in files if adr_module().in_folder(name[2:] if name.startswith("./") else name, folder)]
    if decisions:
        raise BuildError(f"A task may not change architecture decision records ({', '.join(decisions[:3])}): only people change an ADR.", code="adr-files")
    text = " ".join(args.text.split())
    if not text:
        raise BuildError(f"--text is empty. Give {task['id']} the text it should have.", code="text-empty")
    check_task_ids(cell, task["id"], text, f"build.py edit-task {cell.ticket_id} {task['id']} --text \"<text>\"")
    before = {"text": task.get("text"), "files": list(task.get("files") or [])}
    task.update({"text": text, "ids": sorted(set(ID_RE.findall(text))), "files": files})
    plan = cell.root / "plan.md"
    if plan.is_file():
        line = f"- [ ] {task['id']} [{task['kind']}] {text}" + (" — " + ", ".join(f"`{name}`" for name in files) if files else "")
        pattern = re.compile(rf"^[ \t]*[-*+][ \t]+\[ \][ \t]+{re.escape(task['id'])}[ \t]+\[\w+\][^\n]*$", re.MULTILINE)
        body = plan.read_text(encoding="utf-8")
        plan.write_text(pattern.sub(lambda _: line, body, count=1), encoding="utf-8")
    cell.deviation(task["id"], "task-edited", f"{task['id']} was rewritten before any step on it: {json.dumps(before['text'])} -> {json.dumps(text)}"
                   + (f"; files {before['files']} -> {files}" if before["files"] != files else "") + ".")
    cell.save()
    print(json.dumps({"status": "EDITED", "task": task["id"], "kind": task["kind"], "text": text, "ids": task["ids"], "files": files}, indent=2,
                     ensure_ascii=False))
    return 0


def own_changes(cell: Cell) -> Dict[str, Any]:
    """What this ticket's build changed, without what came in from main.

    With no merge of main since the build started, that is simply baseline..HEAD, as it always was. Once main has been
    merged in (at a revision, or by a person resolving a conflict), baseline..HEAD would also show every other ticket's
    work that main brought. Then the files are those the branch's own commits touched (first parent, merges left out), and
    each is compared with the main commit the branch was last brought up to date with (its merge base with main)."""
    baseline = cell.state["baseline"]
    if not git(cell.work, "rev-list", "--first-parent", "--merges", f"{baseline}..HEAD").stdout.strip():
        return {"base": baseline, "paths": None, "note": None}
    main_head = git(cell.project, "rev-parse", "HEAD").stdout.strip()
    base = (git(cell.work, "merge-base", "HEAD", main_head).stdout.strip() if main_head else "") or baseline
    # The branch may hold a newer main than the project's own folder (its upstream's commit, brought in when local main was
    # behind it): the newest main commit the branch was brought up to date with is the base then.
    for item in reversed([item for item in cell.state.get("main_merges") or [] if isinstance(item, dict)]):
        newer = str(item.get("main_commit") or "")
        if newer and newer != base and is_ancestor(cell, newer) and is_ancestor(cell, base, newer):
            base = newer
            break
    touched = set()
    for sha in git(cell.work, "rev-list", "--first-parent", "--no-merges", f"{baseline}..HEAD").stdout.split():
        touched |= {name for name in git(cell.work, "diff-tree", "--no-commit-id", "--name-only", "-r", sha).stdout.splitlines() if name.strip()}
    paths = [name for name in git(cell.work, "diff", "--name-only", f"{base}..HEAD", "--", *sorted(touched)).stdout.splitlines() if name.strip()] if touched else []
    return {"base": base, "paths": paths,
            "note": f"Main was merged into the branch during the build, so this ticket's changes are its own commits' files compared with {base[:10]}."}


def diff_args(changes: Dict[str, Any]) -> List[str]:
    """git diff arguments for this ticket's own changes, from own_changes."""
    paths = changes.get("paths")
    if paths is None:
        return [f"{changes['base']}..HEAD"]
    return [f"{changes['base']}..HEAD", "--", *paths] if paths else [f"{changes['base']}..{changes['base']}"]


def ui_findings(cell: Cell, changes: Dict[str, Any]) -> List[str]:
    """Added lines in interface files that hard-code styling instead of using the design system."""
    diff = git(cell.work, "diff", "--unified=0", *diff_args(changes)).stdout
    findings: List[str] = []
    current = ""
    for line in diff.splitlines():
        if line.startswith("+++ b/"):
            current = line[6:]
        elif line.startswith("+") and not line.startswith("+++") and UI_FILE_RE.search(current):
            if INLINE_STYLE_RE.search(line):
                findings.append(f"{current}: inline style: {line[1:].strip()[:100]}")
            elif HEX_COLOR_RE.search(line):
                findings.append(f"{current}: hard-coded color: {line[1:].strip()[:100]}")
    return findings[:50]


def seconds_between(earlier: Any, later: Any) -> Optional[float]:
    try:
        a = datetime.fromisoformat(str(earlier).replace("Z", "+00:00"))
        b = datetime.fromisoformat(str(later).replace("Z", "+00:00"))
    except ValueError:
        return None
    return round(max((b - a).total_seconds(), 0.0), 1)


def timing(cell: Cell, final: Dict[str, Any]) -> Dict[str, Any]:
    """Where the build's time went, from what each step recorded. Test time is measured; the time since the previous
    step is the clock between two recorded moments, so it includes the builder's work and any time the build sat idle."""
    steps = []
    previous = cell.state.get("started_at")
    joined = joined_lanes(cell)
    chains: Dict[str, Any] = {}  # with lanes: the last recorded moment of each lane's own chain
    for task in cell.state["tasks"]:
        run = task.get("test_run") if isinstance(task.get("test_run"), dict) else {}
        if joined is None:
            steps.append({"task": task.get("id"), "kind": task.get("kind"), "loop": task.get("loop"), "tests": run.get("scope"), "test_seconds": run.get("seconds"),
                          "seconds_since_previous_step": seconds_between(previous, task.get("at")) if previous and task.get("at") else None})
            previous = task.get("at") or previous
            continue
        # With lanes, "since the previous step" is measured within each chain: a lane's from when it was handed to its builder,
        # the cell's own from its previous step, or from the join for the first step after it. Never across lanes.
        chain = task.get("lane") if task.get("lane") and not task.get("set_aside") and not task.get("handed_back") else None
        if chain:
            before = chains.get(chain) or lane_record_of(joined, chain).get("handed_at")
        else:
            before = previous
            join_at = (joined.get("join") or {}).get("finished_at")
            if join_at and task.get("at") and str(task.get("at")) >= str(join_at) and (not before or str(before) < str(join_at)):
                before = join_at
        step = {"task": task.get("id"), "kind": task.get("kind"), "loop": task.get("loop"), "tests": run.get("scope"), "test_seconds": run.get("seconds"),
                "seconds_since_previous_step": seconds_between(before, task.get("at")) if before and task.get("at") else None}
        if chain:
            step["lane"] = chain
            chains[chain] = task.get("at") or before
        else:
            previous = task.get("at") or previous
        steps.append(step)
    baseline = cell.state.get("baseline_run") if isinstance(cell.state.get("baseline_run"), dict) else {}
    measured = [step["test_seconds"] for step in steps if isinstance(step["test_seconds"], (int, float))]
    extra = [value for value in (baseline.get("seconds"), None if final.get("reused_from") else final.get("seconds")) if isinstance(value, (int, float))]
    measured_time = {
        "started_at": cell.state.get("started_at"), "finished_at": now(), "elapsed_seconds": seconds_between(cell.state.get("started_at"), now()),
        "test_seconds_total": round(sum(measured) + sum(extra), 1), "test_runs": len(measured) + len(extra),
        "whole_suite_runs": sum(1 for step in steps if step["tests"] == "whole suite") + len(extra),
        "new_tests_only_runs": sum(1 for step in steps if step["tests"] == "new tests only"),
        "baseline_test_seconds": baseline.get("seconds"), "final_test_seconds": None if final.get("reused_from") else final.get("seconds"),
        "final_run_reused_from": final.get("reused_from"),
        "new_tests_run_alone": cell.state.get("test_file_check") or {"trusted": False},
        "note": "Elapsed time is the clock from start to finish and includes any time the build sat idle or was resumed later.",
        "steps": steps,
    }
    if joined is not None:
        joined_run = ((joined.get("join") or {}).get("suite") or {}).get("seconds")
        if isinstance(joined_run, (int, float)):  # the joined suite run; a finish that reused it did not count it again
            measured_time["test_seconds_total"] = round(measured_time["test_seconds_total"] + joined_run, 1)
            measured_time["test_runs"] += 1
            measured_time["whole_suite_runs"] += 1
        measured_time["lanes"] = lanes_timing(joined)
    # 0.36.0: every whole-suite run and every focused run as it was counted when it ran (lanes' runs added at the join).
    whole = cell.state.get("whole_suite") if isinstance(cell.state.get("whole_suite"), dict) else {}
    focused = cell.state.get("test_time") if isinstance(cell.state.get("test_time"), dict) else {}
    if isinstance(whole.get("runs"), int):
        measured_time["whole_suite_runs"] = whole["runs"]
    measured_time["whole_suite_seconds"] = whole.get("seconds_total") if isinstance(whole.get("seconds_total"), (int, float)) else None
    measured_time["focused_runs"] = int(focused.get("focused_runs") or 0)
    measured_time["focused_seconds"] = round(float(focused.get("focused_seconds") or 0), 1)
    measured_time["struggling"] = struggling_tasks(cell)
    measured_time["suite_mode"] = suite_mode(cell)
    return measured_time


def reusable_suite_run(cell: Cell) -> Optional[Dict[str, Any]]:
    """The whole-suite run of the last step, when it is a run of exactly the code that is committed now.

    The last task's step ran the whole suite on its changes and then committed them. If that commit is still the
    branch's tip, the tree is clean and the test command is the same, running the suite again would run the same
    code and learn nothing. Anything else (a test task last, a different tip, a failed run) runs it again.

    A run is reused only if it ran on the commit that is the tip now (`ran_on`, where a task records it). A task built in a
    lane ran its suite on the lane's tree; after the join its landed commit is the tip, but that tree was never run as such.
    The join's own whole-suite run, on the landed tip, is reused instead when nothing came after it."""
    last = next((task for task in reversed(cell.state["tasks"]) if task.get("status") == "done" and task.get("commit")), None)
    run = last.get("test_run") if last else None
    if not isinstance(run, dict) or run.get("scope") != "whole suite" or run.get("exit_code") != 0 or run.get("command") != cell.state.get("test_cmd"):
        return joined_suite_run(cell)
    head = git(cell.work, "rev-parse", "HEAD").stdout.strip()
    if cell.state.get("suite") != "green" or cell.state["tasks"][-1] is not last or head != last["commit"]:
        return joined_suite_run(cell)
    if "ran_on" in last and last["ran_on"] != head:
        return joined_suite_run(cell)
    return {"command": run["command"], "exit_code": 0, "passed": True, "seconds": 0.0, "output_tail": "", "output": "",
            "scope": "whole suite", "reused_from": last["id"], "reused_run_seconds": run.get("seconds"),
            "note": f"Not run again: the whole suite passed on exactly this code when {last['id']} was completed."}


def cmd_finish(cell: Cell, args: argparse.Namespace) -> int:
    cell.require_started()
    if cell.info.get("stage") == "built":
        raise BuildError("This ticket is already built.", code="wrong-stage")
    record = lane_record(cell)
    if record is not None and record.get("state") == "open":
        raise BuildError(lanes_open_refusal(cell, record), code="lanes-open")
    problems: List[str] = []
    pending = [task["id"] for task in cell.state["tasks"] if task["status"] != "done"]
    if pending:
        problems.append(f"Tasks not done: {', '.join(pending)}.")
    dirty = changed_files(cell)
    if dirty:
        problems.append(f"Uncommitted changes in the ticket's checkout: {', '.join(dirty[:8])}. Every change belongs to a task, and every task is committed. If "
                        "a task needs them, its step was not run: run it. If the plan left them out, report a plan defect (in a revision round, "
                        "build.py add-task gives them a task). Otherwise a person " + set_aside_hint(cell.work, cell.ticket_id, "after the tasks") + ".")
    tests = reusable_suite_run(cell) if not dirty and not pending else None
    if tests is None:
        earlier = focused_only_since(cell)
        tests = run_suite_to_pass(cell, "finish")
        tests["scope"] = SCOPE_WHOLE
        if not tests["passed"] and tests["exit_code"] != 124 and earlier:
            tests["since_words"] = (f" Since the last whole run, {', '.join(earlier)} ran only the ticket's tests, so a change there may be what "
                                    "broke a test outside them: look there first.")
    stopped = tests["exit_code"] == 124
    if stopped:
        problems.append(limit_words(cell, tests, f"run build.py finish {cell.ticket_id} again"))
    elif not tests["passed"]:
        problems.append("The test suite does not pass:" + (" " + tests["ran_twice"] if tests.get("ran_twice") else "") + (tests.get("since_words") or "")
                        + "\n" + tests["output_tail"])
    style: List[str] = []  # lint and format check problems: with every other check passing, the finish opens a fix task for them
    lint: Dict[str, Any] = {"command": cell.state.get("lint_cmd"), "status": "none configured"}
    if cell.state.get("lint_cmd"):
        try:
            lint = run_command(cell, cell.state["lint_cmd"], LINT_TIMEOUT)
            lint["status"] = "pass" if lint["passed"] else "fail"
            if not lint["passed"] and lint_start_state(cell) == "fail":
                lint.update({"status": "failing-at-start", "note": LINT_FAILING_AT_START})
            elif not lint["passed"]:
                style.append("The linter reports problems:\n" + lint["output_tail"])
        except BuildError as exc:
            lint = {"command": cell.state["lint_cmd"], "status": "unverified", "note": str(exc)}
    formatting = format_check(cell)
    if formatting["status"] == "fail":
        style.append(format_problem(formatting))
    spec = load_json(cell.root / "spec.json", {}) or {}
    wanted = [e["id"] for key in ("invariants", "functional_requirements", "scenarios") for e in spec.get(key) or [] if e.get("id")]
    untraced, respelled = unnamed_ids(cell, wanted, cell.state.get("test_files", []))
    if untraced and not cell.state.get("hardening"):
        problems.append(f"No test names these spec IDs: {', '.join(untraced)}" + (f" (found in another spelling: {', '.join(respelled)})" if respelled else "") + ". " + ID_SPELLING)
    if style and not problems:
        style.append(open_style_fix_task(cell, lint.get("status") == "fail", formatting["status"] == "fail"))
    problems += style
    if problems:
        cell.save()
        telemetry(cell.root, "gate.evaluated", "build", lambda: {"gate": "build.finish", "outcome": "refuse",
                                                                 "reason_code": LIMIT_CODE if stopped else "not-finished",
                                                                 "overridden_by_reason": False, "problems": len(problems), "tasks_pending": len(pending)})
        print("NOT FINISHED:\n- " + "\n- ".join(problems) + (f"\nreason: {LIMIT_CODE}" if stopped else ""))
        return 1

    # The verify station reuses this run instead of running the suite again when nothing changed after it: it needs the
    # commit the suite ran on, and keeps the output beside the report (build-suite.log) so the reuse can show it.
    tests["ran_on"] = git(cell.work, "rev-parse", "HEAD").stdout.strip()
    if tests.get("output"):
        (cell.root / SUITE_LOG).write_text(f"$ {tests['command']}\n(in {cell.work}, at {now()})\n\n{tests['output'].rstrip()}\n\n"
                                           f"exit code: {tests['exit_code']}\nseconds: {tests['seconds']}\n", encoding="utf-8")
        tests["log"] = SUITE_LOG
    baseline = cell.state["baseline"]
    changes = own_changes(cell)
    stat = git(cell.work, "diff", "--shortstat", *diff_args(changes)).stdout.strip()
    files = [name for name in git(cell.work, "diff", "--name-only", *diff_args(changes)).stdout.splitlines() if name.strip()]
    styling = ui_findings(cell, changes)
    report = {
        "ticket_id": cell.ticket_id, "slice_id": cell.info.get("slice_id"), "status": "BUILT", "finished_at": now(),
        "branch": cell.info.get("branch"), "baseline": baseline, "head": git(cell.work, "rev-parse", "HEAD").stdout.strip(),
        "review_loop": cell.state.get("loop", 0), "risk": cell.info.get("risk"), "human_review_required": bool(cell.info.get("human_review_required")) or cell.info.get("risk") == "High",
        "tests": {k: v for k, v in tests.items() if k not in ("output_tail", "output")}, "lint": {k: v for k, v in lint.items() if k not in ("output_tail", "output")},
        "tasks": [{k: t.get(k) for k in ("id", "kind", "status", "commit", "note", "first_run", "loop")} for t in cell.state["tasks"]],
        "tests_seen_failing_first": sum(1 for t in cell.state["tasks"] if t.get("first_run") == "fail"),
        "new_tests_first_run": {"seen_failing": sum(len((t.get("tests_first_run") or {}).get("failed") or []) for t in cell.state["tasks"]),
                                "already_passing": {t["id"]: t["tests_first_run"]["passed"] for t in cell.state["tasks"] if (t.get("tests_first_run") or {}).get("passed")},
                                "tasks_checked_test_by_test": [t["id"] for t in cell.state["tasks"] if t.get("tests_first_run")]},
        "tests_passing_on_first_run": [t["id"] for t in cell.state["tasks"] if t.get("first_run") == "pass"],
        "tests_written_early": [t["id"] for t in cell.state["tasks"] if t.get("first_run") == "not-run"],
        "impls_already_done": sorted({d.get("task") for d in cell.state.get("deviations") or [] if d.get("type") == "impl-already-done" and d.get("task")}),
        "deviations": cell.state.get("deviations", []), "files_changed": files, "diff": stat, "compared_with": changes["base"],
        "main_merges": {"enabled": update_from_main_enabled(cell), "merges": cell.state.get("main_merges") or [],
                        "note": "Each merge brought the latest commit in the project's own folder into the branch at the start of the build or of a revision. "
                                "A merge is not a task: what it brought came from main, so it is not in files_changed or diff and was not "
                                "scanned for secrets as this ticket's added lines." + (" " + changes["note"] if changes["note"] else "")},
        "test_files": cell.state.get("test_files", []), "styling_findings": styling,
        "timing": timing(cell, tests),
        "adrs": adrs_report(cell),
        "secret_scan": {"enabled": scan_enabled(cell.config),
                        "not_a_secret": [{"task": d.get("task"), "reason": d.get("detail"), "candidates": d.get("candidates") or []}
                                         for d in cell.state.get("deviations") or [] if d.get("type") == "not-a-secret"]},
    }
    if isinstance(cell.state.get("test_file_cmd"), str):  # the checked way to run only some test files; verify runs the tests that name its checks
        report["test_file_command"] = cell.state["test_file_cmd"]
    if formatting.get("command"):  # only with a recorded format command, so a build without one reports as before
        report["format"] = {k: v for k, v in formatting.items() if k != "output_tail"}
    if isinstance(cell.state.get("lint_at_start"), dict):
        report["lint_at_start"] = cell.state["lint_at_start"]
    points = keep_entry_points(cell, getattr(args, "entry_points", None))
    if points:
        report["entry_points"] = points
    if cell.state.get("command_changes"):  # only when the commands changed while building, so a build without a change reports as before
        report["command_changes"] = cell.state["command_changes"]
    installs = installs_report(cell)
    if installs:  # only when build.py install ran, so a build without one reports as before
        report["installs"] = installs
    flaky = flaky_report(cell)
    if flaky:  # only when a run failed and then passed, so a build without one reports as before
        report["suspected_flaky"] = flaky
    if lane_record(cell) is not None:
        report_lanes(cell, report)
    (cell.root / "build-report.json").write_text(json.dumps(report, indent=2, ensure_ascii=False) + "\n", encoding="utf-8")
    cell.info["stage"] = "built"
    cell.save()
    cell.save_info()
    telemetry(cell.root, "gate.evaluated", "build", lambda: {"gate": "build.finish", "outcome": "pass", "reason_code": None, "overridden_by_reason": False})
    telemetry(cell.root, "station.exited", "build", lambda: {"outcome": "built", "stage": "built", "tasks": len(report["tasks"]), "head": lifecycle.short(report["head"]),
                                                             "deviations": len(report["deviations"]), "tests_seen_failing_first": report["tests_seen_failing_first"]})
    print(json.dumps({
        "status": "BUILT", "report": str(cell.root / "build-report.json"), "diff": stat, "tasks": len(report["tasks"]),
        "tests_seen_failing_first": report["tests_seen_failing_first"], "deviations": len(report["deviations"]),
        "styling_findings": len(styling), "lint": lint["status"], "human_review_required": report["human_review_required"],
        **({"format": formatting["status"]} if formatting.get("command") else {}),
        **({"installed": [f"{p['name']}@{p['version']}" for item in installs for p in item["packages"]]} if installs else {}),
        **({"suspected_flaky": sorted({t["name"] for entry in flaky for t in entry["tests"]})} if flaky else {}),
        "next": "Hand the ticket to the verify station. The builder does not verify or review its own work.",
    }, indent=2))
    return 0


# ---------------------------------------------------------------- lint and format checks
#
# The lint command runs at every green (after the suite passes) and at the finish; `lint` runs it, and the format check, at any
# time without changing anything; `format` runs the recorded format command on the open task's files. A project whose lint
# already failed when the build started (lint_at_start) is never held for it. With every task done and only lint or the format
# check failing, the finish opens a fix task (L-Tnn) itself: no revision round, no round counted, recorded as a deviation.

LINT_TIMEOUT = 300
FIX_ADDED_BY = "finish-lint"
FIX_TASK_TEXT = "Make the lint command and the format check pass: style, lint and type fixes only, with no change in behaviour"
LINT_FAILING_AT_START = ("The lint command was already failing when this build started, so no step is held for it; "
                         "the reviewers see its result.")


def recorded(cell: Cell, key: str) -> Any:
    """A value of the build's state. A lane reads what its own state lacks (the format command, lint_at_start) from build.json."""
    if key in cell.state:
        return cell.state.get(key)
    parent = getattr(cell, "cell", None)
    return parent.state.get(key) if isinstance(parent, Cell) else None


def lint_start_state(cell: Cell) -> str:
    """How the lint command recorded now did when the build started: 'pass', 'fail', or 'unknown' (not run then, could not run,
    or the command has changed since)."""
    record, command = recorded(cell, "lint_at_start"), recorded(cell, "lint_cmd")
    if not isinstance(record, dict) or not command or record.get("command") != command:
        return "unknown"
    return record["status"] if record.get("status") in ("pass", "fail") else "unknown"


LINT_TOOLS_MISSING_RE = re.compile(r"[^\n]*\b(?:(?:is|are) not installed|run (?:npm|pnpm|yarn|bun) (?:install|ci)|run pip install)\b[^\n]*", re.IGNORECASE)


def lint_tools_missing(result: Dict[str, Any]) -> Optional[str]:
    """The line in which a failed lint run says its own tools are not installed, or None."""
    found = LINT_TOOLS_MISSING_RE.search(str(result.get("output") or ""))
    return " ".join(found.group(0).split())[:300] if found else None


def lint_not_set_up_words(cell: Cell, lint: str, evidence: str, tail: str) -> str:
    """The start's refusal when the lint command cannot run in the ticket's checkout for want of its tools. Said at the start,
    while nothing is built, so it is never first found at the finish."""
    command = setup_command(cell)
    had = (f"The setup command ({command}) ran first and finished, so it does not install what the linter needs. Change it: start again "
           f'with build.py start {cell.ticket_id} --setup-cmd "<command>", or set build.commands.setup in .factory/config.json.' if command else
           "No setup command is recorded. Give the build one that installs what the project needs (npm ci or make setup, say), and the "
           f'start runs it in the checkout first: build.py start {cell.ticket_id} --setup-cmd "<command>", or set build.commands.setup '
           "in .factory/config.json.")
    return (f"The lint command ({lint}) could not run in the ticket's checkout at {cell.work}: {evidence}. Its tools are not installed "
            "there, so the checkout is not set up. That is not a lint finding or a wrong plan, and nothing was recorded for this build. "
            f"{had} If the lint command itself is wrong, start again with --lint-cmd \"<command>\".\n{tail}").rstrip()


def record_checks_at_start(cell: Cell, args: argparse.Namespace) -> Dict[str, Any]:
    """At the start, beside the baseline: the format command, and how the lint command does before any change."""
    command = find_command(cell, "format", getattr(args, "format_cmd", None))
    if command:
        cell.state["format_cmd"] = command
    lint = cell.state.get("lint_cmd")
    if not lint:
        return {"format_cmd": command}
    try:
        ran = run_command(cell, lint, LINT_TIMEOUT)
        missing = None if ran["passed"] else (environment_fault(ran) or lint_tools_missing(ran))
        if missing:
            raise BuildError(lint_not_set_up_words(cell, lint, missing, ran["output_tail"]), code="checkout-not-set-up")
        record = {"command": lint, "status": "pass" if ran["passed"] else "fail", "exit_code": ran["exit_code"], "seconds": ran["seconds"], "at": now()}
    except BuildError as exc:
        if exc.code in ("checkout-not-set-up", "command-missing"):  # the linter cannot run here at all: say so now, not after every task is done
            raise exc if exc.code == "checkout-not-set-up" else BuildError(lint_not_set_up_words(cell, lint, str(exc).rstrip("."), ""), code="checkout-not-set-up")
        record = {"command": lint, "status": "unverified", "note": str(exc), "at": now()}
    cell.state["lint_at_start"] = record
    words = {"pass": "The lint command passes before any change, so every green step runs it and holds the task until it passes.",
             "fail": "The lint command already fails before any change, so no step is held for it.",
             "unverified": "The lint command could not run at the start, so no step is held for it; the finish runs it."}
    return {"format_cmd": command, "lint_at_start": {"status": record["status"], "note": words[record["status"]]}}


def checks_at_green(cell: Cell, task: Dict[str, Any]) -> str:
    """After the suite passes at green and before anything is committed: the lint command, when one is recorded and it passed at the
    start (always for a finish's fix task, unless it already failed at the start); its failure refuses the step. A fix task also
    needs the format check to pass. Returns what the answer's note adds, in one sentence each."""
    lint, start = recorded(cell, "lint_cmd"), lint_start_state(cell)
    fix_task = task.get("added_by") == FIX_ADDED_BY
    notes: List[str] = []
    if lint and (start == "pass" or (fix_task and start != "fail")):
        try:
            ran: Optional[Dict[str, Any]] = run_command(cell, lint, LINT_TIMEOUT)
        except BuildError as exc:
            ran = None
            notes.append(f" The lint command could not run ({exc}), so it did not hold the task.")
        if ran is not None and not ran["passed"]:
            raise BuildError(lint_red_words(cell, task, start) + "\n" + ran["output_tail"], code="lint-red")
        if ran is not None:
            notes.append(" Lint passed.")
    elif lint and start == "fail":
        notes.append(" The lint command was already failing when this build started, so green does not hold the task for it.")
    elif lint:
        notes.append(" The lint command was not checked when this build started, so green does not hold the task for it; the finish runs it.")
    if fix_task and recorded(cell, "format_cmd"):
        checked = format_check(cell)
        if checked["status"] == "fail":
            raise BuildError(f"{task['id']}: the whole suite passes, but the format check does not, so nothing was committed. "
                             + format_problem(checked) + f" Run build.py format {cell.ticket_id} {task['id']}, then this step again.", code="format-red")
        if checked["status"] == "pass":
            notes.append(" The format check passed.")
    return "".join(notes)


def lint_red_words(cell: Cell, task: Dict[str, Any], start: str) -> str:
    """Why green refused for lint, and what to do next."""
    since = " It passed when this build started, so what it reports comes from this build's changes." if start == "pass" else ""
    formatting = f" build.py format {cell.ticket_id} {task['id']} runs the format command on this task's files." if recorded(cell, "format_cmd") else ""
    return (f"{task['id']}: the whole suite passes, but the lint command ({recorded(cell, 'lint_cmd')}) does not, so nothing was committed." + since
            + " Fix what it reports below, then run this step again." + formatting + f" build.py lint {cell.ticket_id} runs the check again at any time "
            "and changes nothing. A committed test changes only with --amend-test \"<what the linter asked>\", and a file this task was not given "
            "only with --allow-extra \"<why>\"; both are recorded for the reviewers.")


def ticket_files(cell: Cell) -> List[str]:
    """The files this ticket's build has changed so far, committed or not, that exist now (what main brought left out)."""
    changes = own_changes(cell)
    names = set(changes["paths"]) if changes["paths"] is not None else {
        name for name in git(cell.work, "diff", "--name-only", f"{changes['base']}..HEAD").stdout.splitlines() if name.strip()}
    names |= set(changed_files(cell))
    return sorted(name for name in names if not is_byproduct(name) and (cell.work / name).is_file())


def run_formatter(cell: Cell, command: str, files: Sequence[str], keep: Sequence[str]) -> Dict[str, Any]:
    """Run the format command: with {files}, on exactly `files`; otherwise as written. Every file it changed that is not in `keep`
    is put back as it was before the run. Returns the run, the files it changed, and those put back."""
    if "{files}" in command:
        names = [name for name in files if (cell.work / name).is_file()]
        if not names:
            return {"skipped": "There is no changed file to format.", "changed": [], "restored": []}
        command = command.replace("{files}", " ".join(shlex.quote(name) for name in names))
    snapshot: Dict[str, Optional[bytes]] = {}
    for name in sorted(set(changed_files(cell)) | set(files)):
        path = cell.work / name
        snapshot[name] = path.read_bytes() if path.is_file() else None
    ran = run_command(cell, command, LINT_TIMEOUT)
    changed = []
    for name in sorted(set(snapshot) | set(changed_files(cell))):
        path = cell.work / name
        if name not in snapshot or (path.read_bytes() if path.is_file() else None) != snapshot[name]:
            changed.append(name)
    restored = []
    for name in changed:
        if name in keep:
            continue
        path = cell.work / name
        if name in snapshot:
            if snapshot[name] is None:
                if path.is_file():
                    path.unlink()
            else:
                path.write_bytes(snapshot[name])  # type: ignore[arg-type]
        elif git(cell.work, "ls-files", "--error-unmatch", "--", name).returncode == 0:
            git(cell.work, "checkout", "--", name)
        elif path.is_file():
            path.unlink()
        restored.append(name)
    return {"result": ran, "changed": changed, "restored": restored}


def format_check(cell: Cell) -> Dict[str, Any]:
    """Whether the recorded format command would change any file this ticket changed. Nothing is left changed: every file it
    touches is put back. A project's other files are not this ticket's, so they never fail it."""
    command = recorded(cell, "format_cmd")
    if not command:
        return {"command": None, "status": "none configured"}
    files = ticket_files(cell)
    try:
        done = run_formatter(cell, command, files, keep=())
    except BuildError as exc:
        return {"command": command, "status": "unverified", "note": str(exc)}
    if done.get("skipped"):
        return {"command": command, "status": "pass", "note": done["skipped"]}
    ran = done["result"]
    would = sorted(set(done["changed"]) & set(files))
    answer: Dict[str, Any] = {"command": command, "status": "pass" if ran["passed"] and not would else "fail", "exit_code": ran["exit_code"],
                              "seconds": ran["seconds"]}
    if would:
        answer["would_change"] = would
    if not ran["passed"]:
        answer["output_tail"] = ran["output_tail"]
    return answer


def format_problem(checked: Dict[str, Any]) -> str:
    """The format check's failure in words, with the excerpt when the command itself failed."""
    words = ("The format check would change files this ticket changed: " + ", ".join(checked["would_change"][:20]) + "."
             if checked.get("would_change") else f"The format command ({checked.get('command')}) did not succeed.")
    return words + ("\n" + checked["output_tail"] if checked.get("output_tail") else "")


def open_style_fix_task(cell: Cell, lint_failed: bool, format_failed: bool) -> str:
    """Every task is done and only lint or the format check fails: open one fix task (L-Tnn [impl]) the builder completes with the
    normal green step, where the whole suite and the lint command must pass. It names no file, so it may change any; committed
    tests stay frozen. It is not a revision round and uses no round. Recorded as a deviation for the reviewers. Returns the words."""
    what = " and ".join(part for part, failed in (("the lint command", lint_failed), ("the format check", format_failed)) if failed)
    count = sum(1 for task in cell.state["tasks"] if task.get("added_by") == FIX_ADDED_BY)
    task_id = f"L-T{count + 1:02d}"
    cell.state["tasks"].append({"id": task_id, "kind": "impl", "text": FIX_TASK_TEXT, "ids": [], "files": [], "status": "pending",
                                "added_by": FIX_ADDED_BY, "loop": cell.state.get("loop", 0)})
    plan = cell.root / "plan.md"
    if plan.is_file():
        body = plan.read_text(encoding="utf-8")
        line = f"- [ ] {task_id} [impl] {FIX_TASK_TEXT}"
        marker = "\n## File touch map"
        body = body.replace(marker, f"{line}\n{marker}", 1) if marker in body else body.rstrip("\n") + "\n" + line + "\n"
        plan.write_text(body, encoding="utf-8")
    cell.deviation(None, "lint-fix-task", f"The finish found {what} failing with every task done, so the station opened {task_id} for style, "
                                          "lint and type fixes only. It is not a revision round and used no round.")
    cell.state["deviations"][-1].update({"opened_task": task_id, "lint_failed": lint_failed, "format_failed": format_failed, "by": "build station"})
    formatting = f" build.py format {cell.ticket_id} {task_id} runs the format command on the files you change." if recorded(cell, "format_cmd") else ""
    return (f"Every task is done and only {what} fails, so the station opened {task_id} [impl] for it. Fix only style, lint and type findings, "
            f"with no change in behaviour, then complete it with build.py green {cell.ticket_id} {task_id} (the whole suite and the lint command "
            f"must pass) and run build.py finish {cell.ticket_id} again.{formatting} build.py lint {cell.ticket_id} shows the findings at any time. "
            "It may change any file; a committed test changes only with --amend-test \"<what the linter asked>\". No review round is used, and the "
            "reviewers see the task.")


def cmd_lint(cell: Cell, args: argparse.Namespace) -> int:
    """Run the recorded lint command and the format check in the ticket's checkout (or a lane's), changing nothing."""
    cell.require_started()
    if getattr(args, "lane", None):
        cell = open_lane(cell, args.lane, getattr(args, "holder", None), "lint")
    lint, command = recorded(cell, "lint_cmd"), recorded(cell, "format_cmd")
    if not lint and not command:
        print(json.dumps({"status": "NONE", "ticket_id": cell.ticket_id,
                          "note": "No lint or format command is recorded for this build, so there is nothing to run. Give it one with "
                                  f"build.py set-commands {cell.ticket_id} --lint-cmd \"<command>\" --reason \"<why>\" (or --format-cmd), "
                                  "then run this again."}, indent=2))
        return 0
    answer: Dict[str, Any] = {"status": "PASS", "ticket_id": cell.ticket_id, "workdir": str(cell.work)}
    failed = False
    if lint:
        try:
            ran = run_command(cell, lint, LINT_TIMEOUT)
            answer["lint"] = {"command": lint, "status": "pass" if ran["passed"] else "fail", "exit_code": ran["exit_code"], "seconds": ran["seconds"]}
            if not ran["passed"]:
                failed = True
                answer["lint"]["output_tail"] = ran["output_tail"]
                if lint_start_state(cell) == "fail":
                    answer["lint"]["note"] = LINT_FAILING_AT_START
        except BuildError as exc:
            answer["lint"] = {"command": lint, "status": "unverified", "note": str(exc)}
    if command:
        answer["format"] = format_check(cell)
        failed = failed or answer["format"]["status"] == "fail"
    answer["status"] = "FAIL" if failed else "PASS"
    answer["changed"] = "Nothing: no file was changed and nothing was committed."
    print(json.dumps(answer, indent=2, ensure_ascii=False))
    return 1 if failed else 0


def cmd_format(cell: Cell, args: argparse.Namespace) -> int:
    """Run the recorded format command on the open task's changed files and leave the result uncommitted for its step to commit."""
    cell = route(cell, args.task, getattr(args, "holder", None), "format")
    cell.require_started()
    if cell.info.get("stage") != "building":
        raise BuildError(f"{cell.ticket_id} is not building (stage: {cell.info.get('stage')}), so it has no open task to format. A revision round "
                         f"opens tasks again: build.py revise {cell.ticket_id} --findings <file>.", code="wrong-stage")
    task = cell.task(args.task)
    first = cell.next_task()
    if task["status"] == "done" or (first and first["id"] != task["id"]):
        open_task = f"The open task is {first['id']}: build.py format {cell.ticket_id} {first['id']}." if first else f"Every task is done: build.py finish {cell.ticket_id}."
        raise BuildError(f"{task['id']} is not the open task, so there is nothing of it to format. {open_task}", code="plan-order")
    command = recorded(cell, "format_cmd")
    if not command:
        raise BuildError(f"No format command is recorded for this build. Give it one, and run this again: build.py set-commands {cell.ticket_id} "
                         "--format-cmd \"<command>\" --reason \"<why>\". A command with {files} in it is run on exactly the task's changed files.",
                         code="no-format-command")
    files = changed_files(cell)
    if not files:
        print(json.dumps({"status": "NOTHING_TO_FORMAT", "task": task["id"], "note": f"{task['id']} has changed no file yet, so there is nothing to format."}, indent=2))
        return 0
    done = run_formatter(cell, command, files, keep=files)
    ran = done.get("result")
    answer: Dict[str, Any] = {"status": "FORMATTED" if ran is None or ran["passed"] else "FORMAT_FAILED", "task": task["id"], "command": command,
                              "formatted": sorted(set(done["changed"]) & set(files)),
                              "committed": f"Nothing. The changes stay uncommitted, and build.py {STEP_FOR[task['kind']]} {cell.ticket_id} {task['id']} "
                                           "commits them with the task."}
    if done["restored"]:
        answer["restored"] = done["restored"]
        answer["restored_note"] = (f"The format command also changed {', '.join(done['restored'][:10])}, which had no change before and are not "
                                   "this task's, so they were put back exactly as they were.")
    if ran is not None and not ran["passed"]:
        answer["output_tail"] = ran["output_tail"]
        answer["next"] = "Read the output, fix what it names in this task's files, and run this again."
    print(json.dumps(answer, indent=2, ensure_ascii=False))
    return 0 if answer["status"] == "FORMATTED" else 1


def cmd_remove(cell: Cell, args: argparse.Namespace) -> int:
    """Delete files in the ticket's checkout as part of the open task (a file the task renames or retires), so a builder needs no
    shell command for it. Nothing is committed: the task's own step commits the removal, under the same gates as any change."""
    cell = route(cell, args.task, getattr(args, "holder", None), "remove")
    cell.require_started()
    if cell.info.get("stage") != "building":
        raise BuildError(f"{cell.ticket_id} is not building (stage: {cell.info.get('stage')}), so it has no open task to remove a file in. A revision "
                         f"round opens tasks again: build.py revise {cell.ticket_id} --findings <file>.", code="wrong-stage")
    task = cell.task(args.task)
    first = cell.next_task()
    if task["status"] == "done" or (first and first["id"] != task["id"]):
        open_task = f"The open task is {first['id']}: build.py remove {cell.ticket_id} {first['id']} <file>." if first else f"Every task is done: build.py finish {cell.ticket_id}."
        raise BuildError(f"{task['id']} is not the open task, so no file is removed for it. {open_task}", code="plan-order")
    root = cell.work.resolve()
    chosen = []
    for given in args.file:
        name = given[2:] if given.startswith("./") else given
        path = (cell.work / name).resolve() if not os.path.isabs(name) else Path(name).resolve()
        try:
            inside = path.relative_to(root)
        except ValueError:
            raise BuildError(f"{given} is not inside the ticket's checkout at {cell.work}, so nothing was removed. Name the file by its path in the checkout and run this again.", code="outside-checkout")
        if not inside.parts or inside.parts[0] == ".git":
            raise BuildError(f"{given} is part of Git's records for the checkout, so nothing was removed. Name a file of the project and run this again.", code="outside-checkout")
        if path.is_dir() and not path.is_symlink():
            raise BuildError(f"{given} is a folder. Name each file to remove; a folder goes when its last file does.", code="not-a-file")
        if not path.exists() and not path.is_symlink():
            raise BuildError(f"{given} is not in the ticket's checkout, so there is nothing to remove. If it was already removed, carry on with the task.", code="no-such-file")
        chosen.append((str(inside).replace(os.sep, "/"), cell.work / inside))
    for _, path in chosen:
        path.unlink()
    print(json.dumps({"status": "REMOVED", "task": task["id"], "removed": [name for name, _ in chosen],
                      "committed": f"Nothing. build.py {STEP_FOR[task['kind']]} {cell.ticket_id} {task['id']} commits the removal with the task, under the same "
                                   "checks as any change: a file outside the task's files needs a reason, and a committed test needs --amend-test."},
                     indent=2, ensure_ascii=False))
    return 0


# ---------------------------------------------------------------- dependencies the plan adds
#
# The plan's '## Dependencies' section (the intent station's dependencies.py, which check-plan holds the plan to) gives each
# package it adds to a task, pinned to one exact version. `install` adds exactly those for the open task with the package
# manager the checkout's lockfile shows, and nothing else: the person who owns MACH decided that a declared, pinned package is
# installed without a person, its install scripts included. The manifest and lockfile changes stay uncommitted for the task's
# own step, which commits them without a reason (they are recorded on the task), and the run counts as the checkout's setup for
# the dependency files it leaves, so the setup command does not install them again.

def installed_files(task: Dict[str, Any]) -> set:
    """The files `install` changed for this task, from its record."""
    return {name for item in task.get("installs") or [] if isinstance(item, dict) for name in item.get("changed") or []}


def dependencies_module() -> Any:
    if dependencies is None:
        raise BuildError("The intent station's dependencies.py is not installed beside this skill, so the plan's dependencies cannot be read. "
                         "Install MACH again.", code="dependencies-helper-missing")
    return dependencies


def file_digests(work: Path) -> Dict[str, Optional[str]]:
    """Each dependency file of the checkout, with a digest of what it holds now."""
    found: Dict[str, Optional[str]] = {}
    for name in dependency_files(work):
        try:
            found[name] = hashlib.sha256((work / name).read_bytes()).hexdigest()
        except OSError:
            found[name] = None
    return found


def choose_manager(cell: Cell, folder: str, named: Optional[str]) -> str:
    """The package manager for one folder of the checkout: the one the plan or --manager names, else the only one the folder's
    lockfile (or manifest) shows. Refuses, saying what can be done, when there is none or more than one."""
    D = dependencies_module()
    place = cell.work / folder
    if named:
        return named
    found = D.detect(place)
    where = "the top of the ticket's checkout" if folder in (".", "") else f"{folder} in the ticket's checkout"
    if not found:
        raise BuildError(f"No package manager MACH can run is in use at {where}: it has no lockfile or manifest of {', '.join(D.ORDER)}. Nothing "
                         "was installed. If the manifest is in a folder below, the plan says so with `in <folder>`, and if the project uses "
                         "another manager, add the package by hand in this task's files and the step commits it with them (a file the task "
                         "was not given needs --allow-extra \"<why>\").", code="no-package-manager")
    if len(found) > 1:
        raise BuildError(f"{where[0].upper() + where[1:]} holds the manifests of more than one package manager ({', '.join(found)}), so MACH cannot tell which one this "
                         f"package belongs to. Nothing was installed. Run this again naming one: build.py install {cell.ticket_id} <task> --manager "
                         f"{found[0]}.", code="package-manager-unclear")
    return found[0]


def cmd_install(cell: Cell, args: argparse.Namespace) -> int:
    """Install, in the open task, exactly the packages the plan declares for it, each at its pinned version."""
    cell = route(cell, args.task, getattr(args, "holder", None), "install")
    cell.require_started()
    if cell.info.get("stage") != "building":
        raise BuildError(f"{cell.ticket_id} is not building (stage: {cell.info.get('stage')}), so it has no open task to install a package for. A "
                         f"revision round opens tasks again: build.py revise {cell.ticket_id} --findings <file>.", code="wrong-stage")
    task = cell.task(args.task)
    first = cell.next_task()
    if task["status"] == "done" or (first and first["id"] != task["id"]):
        open_task = f"The open task is {first['id']}: build.py install {cell.ticket_id} {first['id']}." if first else f"Every task is done: build.py finish {cell.ticket_id}."
        raise BuildError(f"{task['id']} is not the open task, so nothing is installed for it. {open_task}", code="plan-order")
    D = dependencies_module()
    plan = cell.root / "plan.md"
    declared = D.declared(plan.read_text(encoding="utf-8"), task["id"]) if plan.is_file() else []
    if args.package:
        names = {item["name"] for item in declared}
        unknown = [name for name in args.package if split_name(name) not in names]
        if unknown:
            raise BuildError(f"The plan does not declare {', '.join(unknown)} for {task['id']}, so nothing was installed. MACH installs only what "
                             "the plan declares, pinned to an exact version" + (f"; for {task['id']} that is {', '.join(spec_words(item) for item in declared)}"
                                                                                  if declared else "") + ". "
                             + not_declared_next(cell, task), code="not-declared")
        declared = [item for item in declared if item["name"] in {split_name(name) for name in args.package}]
    if not declared:
        raise BuildError(f"The plan declares no package for {task['id']}, so nothing was installed. MACH installs only what the plan's "
                         "'## Dependencies' section gives a task, pinned to an exact version. " + not_declared_next(cell, task), code="not-declared")
    groups: Dict[Tuple[str, str, bool], List[Dict[str, Any]]] = {}
    for item in declared:
        manager = choose_manager(cell, item["folder"], item.get("manager") or args.manager)
        groups.setdefault((item["folder"], manager, bool(item["dev"])), []).append(item)
    for (folder, manager, dev), items in groups.items():
        if dev and D.MANAGERS[manager]["dev"] is None:
            raise BuildError(f"{manager} has no development dependencies, so {', '.join(spec_words(item) for item in items)} cannot be added as one. "
                             f"Nothing was installed. It is added as an ordinary dependency when the plan's line leaves out (dev); until then this "
                             f"task can add it by hand in its own files.", code="no-dev-dependencies")
    done: List[Dict[str, Any]] = []
    for (folder, manager, dev), items in groups.items():
        before = file_digests(cell.work)
        words = D.command(manager, items, dev)
        command = " ".join(shlex.quote(word) for word in words)
        ran = run_command(cell, command, setup_timeout(cell), cell.work / folder)
        after = file_digests(cell.work)
        changed = sorted(name for name in set(before) | set(after) if before.get(name) != after.get(name))
        record = {"packages": [{"name": item["name"], "version": item["version"], "dev": bool(item["dev"])} for item in items],
                  "manager": manager, "folder": folder, "command": command, "exit_code": ran["exit_code"], "seconds": ran["seconds"],
                  "changed": changed, "at": now(), "loop": cell.state.get("loop", 0), **({"lane": cell.lane} if cell.lane else {})}
        if not ran["passed"]:
            keep_installs(cell, task, done)
            raise BuildError(f"{manager} could not install {', '.join(spec_words(item) for item in items)} in the ticket's checkout"
                             + (f" ({folder})" if folder not in (".", "") else "") + f": it ended with exit code {ran['exit_code']}. "
                             + ("What it changed is left as it is, uncommitted. " if changed else "It changed no file. ")
                             + "If it failed for a passing reason (a network error, say), run this again. If the version does not exist, the "
                             "plan's pin is wrong: report it as a plan defect, naming the package and the version.\n" + ran["output_tail"],
                             code="install-failed")
        done.append(record)
    keep_installs(cell, task, done)
    note = [f"{item['manager']} records nothing in the project's files: add {', '.join(spec_words(p) for p in item['packages'])} to the "
            "requirements file in this task's files, so the step commits it." for item in done if D.MANAGERS[item["manager"]].get("records") is False]
    print(json.dumps({"status": "INSTALLED", "task": task["id"],
                      "installed": [spec_words(p) + (" (dev)" if p["dev"] else "") for item in done for p in item["packages"]],
                      "commands": [item["command"] for item in done], "changed": sorted({name for item in done for name in item["changed"]}),
                      "committed": f"Nothing. build.py {STEP_FOR[task['kind']]} {cell.ticket_id} {task['id']} commits the manifest and lockfile "
                                   "with the task, without a reason, and the reviewers see what was installed.",
                      **({"note": " ".join(note)} if note else {})}, indent=2, ensure_ascii=False))
    return 0


def split_name(given: str) -> str:
    """A package as the builder names it on the command line: its name, with any version written after it left off."""
    return dependencies_module().split_spec(given)[0] if ("@" in given[1:] or "==" in given) else given


def spec_words(item: Dict[str, Any]) -> str:
    return f"{item['name']}@{item['version']}"


def not_declared_next(cell: Cell, task: Dict[str, Any]) -> str:
    """What can be done when the plan does not declare a package the task needs."""
    if cell.state.get("loop", 0):
        return ("In a revision round, add the package by hand in this task's files and the step commits it with them (a manifest the task "
                "was not given needs --allow-extra \"<why>\"), so the reviewers see it.")
    return ("If this task needs another package, report it as a plan defect, naming the package and its exact version; or add it by hand "
            "in this task's files, which the step commits with them (a manifest the task was not given needs --allow-extra \"<why>\").")


def keep_installs(cell: Cell, task: Dict[str, Any], done: List[Dict[str, Any]]) -> None:
    """Record what was installed on the task, and count it as the checkout's setup for the dependency files it leaves."""
    if not done:
        return
    task.setdefault("installs", []).extend(done)
    command = setup_command(cell)
    if command is not None:
        runs = cell.state.get("setup_runs") if isinstance(cell.state.get("setup_runs"), dict) else {}
        runs[str(cell.work)] = {"command": command, "fingerprint": dependency_fingerprint(cell.work), "files": dependency_files(cell.work),
                                "checkout": checkout_identity(cell.work), "at": now(), "seconds": sum(item["seconds"] for item in done),
                                "by": f"build.py install for {task['id']}"}
        cell.state["setup_runs"] = runs
    cell.save()
    telemetry(cell.root, "gate.evaluated", "build", lambda: {"gate": "build.install", "outcome": "pass", "reason_code": None,
                                                             "overridden_by_reason": False, "task": task["id"],
                                                             "packages": sum(len(item["packages"]) for item in done),
                                                             **({"lane": cell.lane} if cell.lane else {})})


def installs_report(cell: Cell) -> List[Dict[str, Any]]:
    """Every install of this build, for the reviewers: the task, the packages at their versions, the command and the files it changed."""
    return [{"task": task.get("id"), **item} for task in cell.state.get("tasks") or [] for item in task.get("installs") or [] if isinstance(item, dict)]


ENTRY_POINTS = "entry-points.md"  # in the cell folder: the verifier's way in, without reading the code


def keep_entry_points(cell: Cell, source: Optional[Path]) -> Optional[str]:
    """The builder's entry points note (routes, commands, screens, how to sign in, test accounts), copied into the cell for the
    verify station. A note given again replaces the last one; none given keeps any earlier one. Never refuses the finish."""
    target = cell.root / ENTRY_POINTS
    if source is not None:
        path = source if source.is_absolute() else Path.cwd() / source
        if not path.is_file() and (cell.work / source).is_file():
            path = cell.work / source
        try:
            text = path.read_text(encoding="utf-8", errors="replace").strip()
        except OSError:
            text = ""
        if text:
            target.write_text(text[:20000] + "\n", encoding="utf-8")
    return ENTRY_POINTS if target.is_file() else None


def adrs_report(cell: Cell) -> Dict[str, Any]:
    """For verification and review: the ADRs in force for this build (id and digest of the text the plan was made under),
    every exception a person recorded, with their name and reason, and this ticket's own proposals."""
    A = adr_module()
    record = A.planned_record(cell.info)
    applied = set(record.get("applied") or [])
    return {"in_force": [{key: item.get(key) for key in ("id", "title", "digest", "origin")} for item in record.get("planned_under") or []
                         if isinstance(item, dict) and (item.get("id") in applied or item.get("origin") == "ticket")],
            "exceptions": [{key: item.get(key) for key in ("adr", "by", "reason", "at")} for item in A.exceptions(cell.info)],
            "proposed": [{key: item.get(key) for key in ("id", "file", "title")} for item in record.get("proposed") or [] if isinstance(item, dict)],
            "accepted_on_branch": [{key: item.get(key) for key in ("id", "by", "at")} for item in cell.info.get("adr_acceptances") or [] if isinstance(item, dict)]}


def cmd_revise(cell: Cell, args: argparse.Namespace) -> int:
    cell.require_started()
    if cell.info.get("stage") != "built":
        raise BuildError("A revision round starts from a built ticket that review or verification sent back.", code="wrong-stage")
    rule = rounds_rule()
    limit = rule.limit(cell.config, cell.root)
    loop = cell.state.get("loop", 0) + 1
    counted = loop - rule.base(cell.root)  # the round just failed, as it counts (rounds_base: rounds a person's start set aside)
    if loop >= rule.last(cell.config, cell.root):  # the build just sent back failed the last round it has
        cell.info["stage"] = "blocked"
        cell.save_info()
        telemetry(cell.root, "gate.evaluated", "build", lambda: {"gate": "round-limit", "outcome": "refuse", "reason_code": "round-limit",
                                                                 "overridden_by_reason": False, "rounds": limit})
        telemetry(cell.root, "station.entered", "build", lambda: {"stage": "blocked", "revision": loop})
        telemetry(cell.root, "station.exited", "build", lambda: {"outcome": "escalated", "stage": "blocked"})
        print(json.dumps({
            "status": "ESCALATE", "loops_used": counted,
            "action": (f"This ticket failed round {counted} and has no rounds left, so it stops here for a person. A person carries it on with a fix: "
                       f"run.py decide do {cell.ticket_id} carry-on, with what the builder should do differently, or the same from the Factory Floor. "
                       "The builder then gets one more round on this branch, with the findings and the person's words, and nothing already "
                       "built is redone. Do not build again until then. Label the ticket 'blocked-requires-sme', set its state to blocked, "
                       "and give the person the findings."),
        }, indent=2))
        return 1
    findings = None
    if args.findings and not Path(args.findings).is_file():
        raise BuildError(f"{Path(args.findings)}: findings file not found.", code="findings-missing")
    # Bring the branch up to date with main before any revision work, so the revision is built, verified and reviewed on
    # the code that is really there. A conflict refuses here and changes nothing: no round is used, no findings copied.
    synced = bring_up_to_date(cell, "revise", loop, str(Path(args.findings).resolve()) if args.findings else None)
    after_merge = None
    if synced:
        if cell.state.get("test_cmd"):
            try:
                ran = run_tests(cell)
                synced["tests_after"] = {"passed": ran["passed"], "exit_code": ran["exit_code"], "seconds": ran["seconds"], "command": ran["command"]}
                cell.state["suite"] = "green" if ran["passed"] else "red"
                if ran["exit_code"] == 124:
                    after_merge = limit_words(cell, ran, "carry on with the revision; its steps run the tests again")
                elif not ran["passed"]:
                    after_merge = (f"The test suite passed when this ticket was last built and fails now that {synced['main']} is merged in: the newer code on "
                                   f"{synced['main']} and this ticket's work do not fit together yet. This revision must make the whole suite pass again.\n"
                                   + ran["output_tail"])
            except BuildError as exc:
                synced["tests_after"] = {"passed": None, "not_run": str(exc)}
        if not any(item.get("merge_commit") == synced.get("merge_commit") for item in cell.state.get("main_merges") or [] if isinstance(item, dict)):
            cell.state.setdefault("main_merges", []).append(synced)
    if args.findings:
        source = Path(args.findings)
        findings = cell.root / f"review-findings-{loop}.md"
        findings.write_text(source.read_text(encoding="utf-8"), encoding="utf-8")
    cell.state["loop"] = loop
    cell.info["stage"] = "building"
    brief = ensure_brief(cell)  # a revision's builder reads the same brief, written again if the plan, ADRs or commands changed
    cell.save()
    cell.save_info()
    carried = rule.current(cell.root, loop)
    guidance = cell.root / carried["guidance"] if carried and isinstance(carried.get("guidance"), str) else None
    guided = bool(guidance and guidance.is_file())
    telemetry(cell.root, "station.entered", "build", lambda: {"stage": "building", "revision": loop, "findings_copied": findings is not None,
                                                             "synced_with_main": bool(synced),
                                                             **({"resolved_by_builder": True} if synced and synced.get("by") == "builder" else {}),
                                                             **({"carried_on_by_person": True, "guidance": guided} if carried else {})})
    steps = "Add one task per finding with 'add-task' (a [test] task first for any behavior that was wrong), then work them with red, green and done."
    if carried:
        who = rule.who(carried)
        steps = ((f"{who}, and wrote what to do in " + str(guidance) + ". Read it first, as that person's words about this ticket. "
                  + rule.GUIDANCE_FENCE + " " if guided else f"{who}; the findings alone say what to fix. ")
                 + "Make the smallest change that answers the findings" + (" and the person's guidance" if guided else "")
                 + ". Keep everything already proven: do not redo, rewrite or rebuild work the findings do not name. " + steps)
    counted = rule.used(cell.root, loop)
    shown: Dict[str, Any] = {"status": "REVISING", "loop": loop, "round": counted, "rounds_left": max(limit - counted, 0),
                             "findings": str(findings) if findings else None}
    if rule.base(cell.root) or rule.extra(cell.root):  # a person carried it on or started the line afresh: the round's own number and the limit
        shown.update({"round_number": loop + 1, "max_rounds": limit})
    if carried:
        shown.update({"guidance": str(guidance) if guided else None, "carried_on_by": carried.get("by")})
    if brief:
        shown["brief"] = str(cell.root / BRIEF)
    shown.update({"synced_with_main": merge_note(synced), **main_words(cell, synced), "suite": cell.state.get("suite"), "tests_after_merge": after_merge,
                  "next": steps})
    print(json.dumps(shown, indent=2))
    return 0


def cmd_carry_on(cell: Cell, args: argparse.Namespace) -> int:
    """A person carries a stopped ticket on (rounds.carry_on, the shared writer): one more round on the same branch, with the last
    findings and their guidance kept as their words; the ticket goes back to 'built' and the line's next step is the revision."""
    rule = rounds_rule()
    try:
        done = rule.carry_on(cell.root, cell.config, by=args.by, via=args.via, guidance=args.guidance)
    except rule.RoundsError as exc:
        raise BuildError(str(exc), code=exc.code)
    findings = done.get("findings")
    print(json.dumps({**done, "next": (f"The builder revises it in round {done['round']}: build.py revise {cell.ticket_id}"
                                       + (f" --findings {findings}" if findings else "")
                                       + ". Take the label 'blocked-requires-sme' off the ticket and set its state to in_progress, with the ticket skill.")},
                     indent=2, ensure_ascii=False))
    return 0


def cmd_status(cell: Cell, args: argparse.Namespace) -> int:
    tasks = cell.state.get("tasks") or []
    answer = {
        "ticket_id": cell.ticket_id, "stage": cell.info.get("stage"), "loop": cell.state.get("loop", 0), "suite": cell.state.get("suite"),
        "done": sum(1 for t in tasks if t["status"] == "done"), "tasks": len(tasks), "deviations": len(cell.state.get("deviations") or []),
        "next": (cell.next_task() or {}).get("id") if tasks else None, "workdir": str(cell.work),
        "adrs": adrs_in_force(cell) if adr is not None else None, "brief": brief_path(cell),
    }
    record = lane_record(cell)
    if record is not None:
        answer["lanes"] = {"state": record.get("state"), "lanes": [{"lane": entry["lane"], "status": lane_status(cell, entry)} for entry in record["lanes"]]}
        if isinstance(record.get("waiting"), dict):
            answer["lanes"]["waiting"] = record["waiting"].get("why")
    print(json.dumps(answer, indent=2, ensure_ascii=False))
    return 0


# The keys a change of test command makes stale: how one test file, and one test, are run. They are worked out again.
TEST_RUN_KEYS = ("test_file_cmd", "test_one", "test_file_check", "focused")
COMMAND_KEYS = ("test_cmd", "lint_cmd", "format_cmd") + TEST_RUN_KEYS


def cmd_set_commands(cell: Cell, args: argparse.Namespace) -> int:
    """Give a build in progress its test command (or lint command), or change it, at any time while it is building: in its
    first build or a revision round, before, during or after its lanes. The builder chooses the command freely and says why;
    the change is recorded as a deviation (old, new, reason, when) for the reviewers and the change record. Nothing is
    restarted: done tasks stay done and the build carries on from where it is. A new test command is calibrated again (how a
    single test file runs) and, unless lanes are open, the whole suite is run once with it so the suite's state is the new
    command's. A suite run recorded under the old command is never reused at the finish (reusable_suite_run compares it).

    Open lanes: build.json is written under the lanes' lock and no lane's state file is touched (a lane's builder may be
    writing it). Each lane takes the commands from build.json whenever one of its commands runs (Lane.__init__), so every
    lane's next step uses the new command; a step already running finishes with the old one, and its run records which."""
    if not cell.state.get("tasks"):
        raise BuildError(f"Building has not started for {cell.ticket_id}, so there is no build to give a command to. Pass it to the start: "
                         f"build.py start {cell.ticket_id} --test-cmd \"<command>\"", code="not-started")
    reason = " ".join((args.reason or "").split())
    if not reason:
        raise BuildError("--reason is required: say truly why the build needs this command (where it comes from, or why the one recorded is wrong). "
                         "It goes to the reviewers.", code="no-reason")
    # A person may name the command (run.py decide do, or the run skill on their word): their name and where they decided are
    # recorded with it. Without --by it is the builder's own choice, recorded as before.
    person = " ".join((getattr(args, "by", None) or "").split())
    if getattr(args, "by", None) is not None and len(person) < 2:
        raise BuildError("--by must name the person who gave the command.", code="person-missing")
    decided = {"by": person, "recorded_by": SET_BY_VIA[getattr(args, "via", None) or "terminal"]} if person else {}
    given = {kind: value for kind, value in (("test", args.test_cmd), ("lint", args.lint_cmd), ("format", getattr(args, "format_cmd", None)))
             if value is not None}
    if not given:
        raise BuildError(f"Name the command to set: --test-cmd \"<command>\", --lint-cmd \"<command>\", --format-cmd \"<command>\", or more than one. "
                         f"{set_commands_hint(cell.ticket_id)}",
                         code="nothing-to-set")
    for kind, value in given.items():
        if not value.strip():
            raise BuildError(f"--{kind}-cmd is empty. Name the command the build runs.", code="command-empty")
        try:
            shlex.split(value)
        except ValueError as exc:
            raise BuildError(f"--{kind}-cmd cannot be read as a command ({exc}): check its quotes. Nothing was changed.", code="command-unparsable")
    stage = cell.info.get("stage")
    built = stage == "built"
    if stage != "building" and not built:
        raise BuildError(f"{cell.ticket_id} is not building (stage: {stage}), so there is no build in progress to change.", code="wrong-stage")
    if built:
        judged = judged_since_built(cell)
        if judged:
            raise BuildError(f"{cell.ticket_id} is built and {judged} has already judged this build under the commands its report names, so "
                             "changing them now would leave that judgement standing on a command it never ran. Its commands change while it is "
                             "building, which it is again in a revision round (build.py revise), when a round's findings send it back.",
                             code="wrong-stage")
        dirty = changed_files(cell)
        if dirty:
            raise BuildError(f"{cell.ticket_id} is built, and its checkout has uncommitted changes ({', '.join(dirty[:5])}), so the suite cannot be "
                             "run on exactly the code that was built. Nothing was changed. A person "
                             + set_aside_hint(cell.work, cell.ticket_id, "after the build") + f"; then run build.py set-commands {cell.ticket_id} again.",
                             code="uncommitted-changes")
    record = lane_record(cell)
    with (lanes_lock(cell) if record is not None else contextlib.ExitStack()):
        record = lane_record(cell)
        lanes_open = record is not None and record.get("state") == "open"
        at, changed, unchanged = now(), [], []
        for kind, value in given.items():
            key, new = f"{kind}_cmd", value.strip()
            old = cell.state.get(key)
            if old == new:
                unchanged.append(kind)
                continue
            cell.state[key] = new
            during = ("built, before verification" if built else f"revision round {cell.state.get('loop')}" if cell.state.get("loop")
                      else (f"lanes {record.get('state')}" if record else "first build"))
            cell.deviation(None, f"{kind}-command-set",
                           f"The {kind} command was {'set' if not old else 'changed'} while building ({during}): "
                           f"{json.dumps(old)} -> {json.dumps(new)}. Reason: {reason}")
            cell.state["deviations"][-1].update({"command": kind, "old": old, "new": new, "reason": reason, "during": during, "at": at, **decided})
            changed.append({"command": kind, "old": old, "new": new})
        calibration = suite = None
        if any(item["command"] == "test" for item in changed):
            for key in TEST_RUN_KEYS:
                cell.state.pop(key, None)
            calibration = calibrate_test_file(cell)
            cell.state["test_file_check"] = calibration
            remember_python_check(cell, calibration)
            if lanes_open:
                suite = {"not_run": "The lanes are open: each lane's next step runs its tests with the new command, in its own worktree."}
            else:
                try:
                    ran = run_tests(cell)
                    cell.state["suite"] = "green" if ran["passed"] else "red"
                    suite = {"passed": ran["passed"], "exit_code": ran["exit_code"], "seconds": ran["seconds"], "command": ran["command"],
                             "scope": "whole suite, on the checkout as it is now, uncommitted files included"}
                    if ran["exit_code"] == 124:
                        suite["stopped"] = limit_words(cell, ran, "carry on; the next step runs it again")
                    elif not ran["passed"]:
                        suite["output_tail"] = ran["output_tail"]
                except BuildError as exc:
                    cell.state["suite"] = "unknown"
                    suite = {"not_run": f"The new command cannot run yet ({exc}). That is fine for a build that installs its own test tool: each "
                                        "step that needs the tests runs them, and says so if they still cannot run."}
        lint = None
        if built and any(item["command"] == "lint" for item in changed) and cell.state.get("lint_cmd"):
            try:
                ran = run_command(cell, cell.state["lint_cmd"], 300)
                lint = {"status": "pass" if ran["passed"] else "fail", "command": ran.get("command"), "exit_code": ran.get("exit_code"),
                        "seconds": ran.get("seconds")}
                if not ran["passed"]:
                    lint["output_tail"] = ran["output_tail"]
            except BuildError as exc:
                lint = {"status": "unverified", "command": cell.state["lint_cmd"], "note": str(exc)}
        fix_task = outcome = None
        if changed:
            cell.state.setdefault("command_changes", []).append({"at": at, "changed": changed, "reason": reason, "loop": cell.state.get("loop", 0), **decided})
            tests_pass = suite is None or suite.get("passed") is True
            if built:
                outcome = finish_with_new_commands(cell, changed, reason, at, suite, lint) if tests_pass and (lint or {}).get("status") != "fail" \
                    else reopen_for_commands(cell, suite, lint)
            lint_failed = (lint or {}).get("status") == "fail"
            if not lanes_open and (lint_failed or (cell.state.get("suite") in ("red", "unknown") and any(item["command"] == "test" for item in changed))):
                fix_task = add_command_task(cell, lint_failed)
            ensure_brief(cell)  # the brief names the commands
            if record is not None:
                save_shared(cell)
            else:
                cell.save()
            if outcome == "reopened":
                cell.save_info()
    if changed:
        telemetry(cell.root, "gate.evaluated", "build", lambda: {"gate": "build.set-commands", "outcome": "pass", "reason_code": "commands-set",
                                                                 "overridden_by_reason": True, "commands": [item["command"] for item in changed]})
    if outcome == "reopened":
        telemetry(cell.root, "station.entered", "build", lambda: {"stage": "building", "reopened": "commands-changed", "tasks": len(cell.state["tasks"])})
    if fix_task:
        what = "the linter does not pass with the new lint command" if cell.state.get("suite") == "green" else "the whole suite does not pass with the new command"
        nxt = (f"Now {what}, and every task of the plan is done, so {fix_task} was added: make it pass, then complete it with build.py green "
               f"{cell.ticket_id} {fix_task} (it may change any file; committed tests "
               f"are frozen as always, and --amend-test \"<why>\" records a test that is truly wrong). If nothing needs to change once the command can "
               f"run, complete it with build.py green {cell.ticket_id} {fix_task} --already-done \"<why>\". Then build.py finish {cell.ticket_id}.")
    elif outcome == "stands":
        nxt = f"The build's finish stands. Hand the ticket to the verify station, which runs the new command: verify.py start {cell.ticket_id}."
    else:
        nxt = (f"Carry on where the build is: each lane's builder from build.py next {cell.ticket_id} --lane <L>; the next step in every lane runs "
               "the tests with the new command." if lanes_open else
               f"Carry on from where the build is: build.py next {cell.ticket_id}. Nothing done is undone, and the next whole-suite run uses the new command.")
    answer = {
        "status": "COMMANDS_SET" if changed else "UNCHANGED", "ticket_id": cell.ticket_id,
        "test_cmd": cell.state.get("test_cmd"), "lint_cmd": cell.state.get("lint_cmd"), **({"format_cmd": cell.state["format_cmd"]} if cell.state.get("format_cmd") else {}),
        "changed": changed, "unchanged": unchanged,
        "recorded": "A deviation for the reviewers and the change record, with the old and the new command, the reason and when." if changed else
                    "Nothing was recorded: the command is already the one given.",
        "new_tests_run_alone": calibration, "suite": suite if changed else None, "next": nxt,
    }
    if built and changed:
        answer["build"] = (BUILT_STANDS if outcome == "stands" else BUILT_REOPENED)
        answer["stage"] = cell.info.get("stage")
        if lint is not None:
            answer["lint"] = lint
    if fix_task:
        answer["task_added"] = fix_task
    print(json.dumps(answer, indent=2, ensure_ascii=False))
    return 0


def cmd_set_commands_with_setup(cell: Cell, args: argparse.Namespace) -> int:
    """set-commands with --setup-cmd: the setup command is recorded (a deviation, like the others) and run at once in the ticket's
    checkout, also when it is the one already recorded, which is how it is run again. While lanes are open it runs in each lane's
    checkout at that lane's next step instead. It changes no judgement of the tests: a build that is built stays built. Any test,
    lint or other command given with it is set by cmd_set_commands, and its answer carries this one's under "setup"."""
    given = getattr(args, "setup_cmd", None)
    others = [name for name in ("test_cmd", "lint_cmd", "format_cmd") if getattr(args, name, None) is not None]
    if given is None and not others and cell.state.get("tasks"):
        flags = ", ".join(f"--{name.replace('_', '-')} \"<command>\"" for name in ("test_cmd", "lint_cmd", "format_cmd", "setup_cmd") if hasattr(args, name))
        raise BuildError(f"Name the command to set: {flags}, or more than one. {set_commands_hint(cell.ticket_id)}", code="nothing-to-set")
    if given is None:
        return cmd_set_commands(cell, args)
    if not cell.state.get("tasks"):
        raise BuildError(f"Building has not started for {cell.ticket_id}, so there is no build to give a command to. Pass it to the start: "
                         f"build.py start {cell.ticket_id} --setup-cmd \"<command>\"", code="not-started")
    reason = " ".join((args.reason or "").split())
    if not reason:
        raise BuildError("--reason is required: say truly why the build needs this command (where it comes from, or why the one recorded is wrong). "
                         "It goes to the reviewers.", code="no-reason")
    person = " ".join((getattr(args, "by", None) or "").split())
    if getattr(args, "by", None) is not None and len(person) < 2:
        raise BuildError("--by must name the person who gave the command.", code="person-missing")
    new = given.strip()
    if not new:
        raise BuildError("--setup-cmd is empty. Name the command that installs what the project needs.", code="command-empty")
    try:
        shlex.split(new)
    except ValueError as exc:
        raise BuildError(f"--setup-cmd cannot be read as a command ({exc}): check its quotes. Nothing was changed.", code="command-unparsable")
    if cell.info.get("stage") not in ("building", "built"):
        raise BuildError(f"{cell.ticket_id} is not building (stage: {cell.info.get('stage')}), so there is no build in progress to change.", code="wrong-stage")
    answer: Dict[str, Any] = {}
    if others:
        out = io.StringIO()
        with contextlib.redirect_stdout(out):
            cmd_set_commands(cell, args)
        answer = json.loads(out.getvalue())
        cell.state = load_json(cell.state_path, {}) or cell.state  # as cmd_set_commands left it
    with (lanes_lock(cell) if lane_record(cell) is not None else contextlib.ExitStack()):
        record = lane_record(cell)
        lanes_open = record is not None and record.get("state") == "open"
        old = cell.state.get("setup_cmd")
        changed = old != new
        if changed:
            at = now()
            cell.state["setup_cmd"] = new
            decided = {"by": person, "recorded_by": SET_BY_VIA[getattr(args, "via", None) or "terminal"]} if person else {}
            cell.deviation(None, "setup-command-set", f"The setup command was {'set' if not old else 'changed'} while building: "
                           f"{json.dumps(old)} -> {json.dumps(new)}. Reason: {reason}")
            cell.state["deviations"][-1].update({"command": "setup", "old": old, "new": new, "reason": reason, "at": at, **decided})
            cell.state.setdefault("command_changes", []).append({"at": at, "changed": [{"command": "setup", "old": old, "new": new}], "reason": reason,
                                                                 "loop": cell.state.get("loop", 0), **decided})
            save_shared(cell)
    setup: Dict[str, Any] = {"command": new, "changed": changed}
    failed = None
    if lanes_open:
        setup["ran"] = False
        setup["note"] = "The lanes are open: each lane's checkout is set up with it at the lane's next step."
    else:
        try:
            ran = ensure_setup(cell, force=True)
            setup.update({"ran": True, "passed": True, "seconds": (ran or {}).get("seconds")})
        except BuildError as exc:
            failed = str(exc)
            setup.update({"ran": True, "passed": False, "output": failed[-1500:]})
    if failed:
        setup["next"] = (f"The setup command is recorded{'' if changed else ' (it was already)'}, but it did not finish. Run it again with the same "
                         f"call once what stopped it is put right (a network error, say), or change it: {setup_hint(cell.ticket_id)}. The build "
                         "carries on from where it is, and every step that runs the tests sets the checkout up first.")
    if not answer:
        answer = {"status": "COMMANDS_SET" if changed else "UNCHANGED", "ticket_id": cell.ticket_id,
                  "recorded": "A deviation for the reviewers and the change record, with the old and the new command, the reason and when." if changed else
                              "Nothing was recorded: the command is already the one given. It was run again.",
                  "next": f"Carry on from where the build is: build.py next {cell.ticket_id}."}
    answer["setup_cmd"] = new
    answer["setup"] = setup
    if failed:
        answer["status"] = "SETUP_FAILED"
    print(json.dumps(answer, indent=2, ensure_ascii=False))
    return 1 if failed else 0


BUILT_STANDS = ("The build's finish stands: the whole suite passed with the new command on exactly the code that was built. Its report now "
                "names the new command and the change, so verification runs the new command and review sees why it changed.")
BUILT_REOPENED = ("The build's finish no longer stands: the new command does not pass on the code that was built, so the ticket is back to building "
                  "with the suite red (or not known, if the command cannot run yet), and its build report is marked reopened so nothing trusts "
                  "it. Nothing is lost: every task and commit stays as it was. The builder carries on from build.py next, makes the whole suite "
                  "pass with the new command, and finishes again. No review round is used.")


def judged_since_built(cell: Cell) -> Optional[str]:
    """Which later station has already judged this build (its report's head), or None: verification started on it (evidence/results.json)
    or reached a verdict (evidence/summary.json). Review needs a passing verification, so it is covered by these."""
    head = (load_json(cell.root / "build-report.json", {}) or {}).get("head")
    for name, who in (("summary.json", "verification"), ("results.json", "verification")):
        record = load_json(cell.root / "evidence" / name, {}) or {}
        if isinstance(record, dict) and head and record.get("head") == head:
            return who
    return None


def finish_with_new_commands(cell: Cell, changed: List[Dict[str, Any]], reason: str, at: str, suite: Optional[Dict[str, Any]],
                             lint: Optional[Dict[str, Any]]) -> str:
    """A built cell whose new commands pass on exactly the code that was built: the finish stands, and build-report.json is brought up to
    date (tests, lint, deviations, command changes), so verification runs the new command and no claim made under the old one remains."""
    path = cell.root / "build-report.json"
    report = load_json(path, {}) or {}
    if suite is not None and suite.get("passed"):
        report["tests"] = {"command": suite.get("command"), "exit_code": suite.get("exit_code"), "passed": True, "seconds": suite.get("seconds"),
                           "scope": "whole suite", "ran_on": git(cell.work, "rev-parse", "HEAD").stdout.strip(),
                           "note": "Run when the command was changed after the tasks were done, on exactly the code that was built."}
    if lint is not None:
        report["lint"] = {key: value for key, value in lint.items() if key != "output_tail"}
    report["deviations"] = cell.state.get("deviations", [])
    report["command_changes"] = cell.state.get("command_changes") or []
    report.setdefault("commands_changed_after_finish", []).append({"at": at, "changed": changed, "reason": reason, "outcome": "the finish stands"})
    path.write_text(json.dumps(report, indent=2, ensure_ascii=False) + "\n", encoding="utf-8")
    return "stands"


def reopen_for_commands(cell: Cell, suite: Optional[Dict[str, Any]], lint: Optional[Dict[str, Any]]) -> str:
    """A built cell whose new commands do not pass: back to building. The report is marked reopened (verification accepts only a BUILT
    report, and the stage is building), so the old finish is never trusted; the next finish writes it anew."""
    path = cell.root / "build-report.json"
    report = load_json(path, {}) or {}
    if report:
        report["status"] = "REOPENED"
        report["reopened"] = {"at": now(), "why": "The test or lint command was changed after the tasks were done, and the new one does not pass "
                                                  "on the code that was built.",
                              "tests_passed": (suite or {}).get("passed"), "lint": (lint or {}).get("status")}
        path.write_text(json.dumps(report, indent=2, ensure_ascii=False) + "\n", encoding="utf-8")
    cell.info["stage"] = "building"
    return "reopened"


COMMAND_TASK_TEXT = "Make the whole suite pass with the new test command"
LINT_TASK_TEXT = "Make the linter pass with the new lint command"


def add_command_task(cell: Cell, lint_failed: bool = False) -> Optional[str]:
    """When the new test command leaves the suite red (or not runnable) and every task is done, an [impl] task so the builder can make it
    pass and commit that work: without one, nothing it changed could be committed and the finish would refuse the uncommitted files. It
    names no file, so the scope gate leaves it free; committed tests stay frozen. Like the join's J-T01, it uses no review round."""
    if cell.next_task() is not None:
        return None  # a task is still to do: its own gates run the new command
    count = sum(1 for task in cell.state["tasks"] if task.get("added_by") == "set-commands")
    task_id = f"C-T{count + 1:02d}"
    text = COMMAND_TASK_TEXT if cell.state.get("suite") != "green" else LINT_TASK_TEXT
    cell.state["tasks"].append({"id": task_id, "kind": "impl", "text": text, "ids": [], "files": [], "status": "pending",
                                "added_by": "set-commands", "loop": cell.state.get("loop", 0)})
    plan = cell.root / "plan.md"
    if plan.is_file():
        body = plan.read_text(encoding="utf-8")
        line = f"- [ ] {task_id} [impl] {text}"
        marker = "\n## File touch map"
        body = body.replace(marker, f"{line}\n{marker}", 1) if marker in body else body.rstrip("\n") + "\n" + line + "\n"
        plan.write_text(body, encoding="utf-8")
    return task_id


# ---------------------------------------------------------------- lanes (M22)
#
# Where state lives. build.json holds the lane plan and each lane's status under "lanes"; only lanes-open and join write
# it, whole and atomically, under the lock file lanes/.lock. Each lane has its own folder, lanes/<L>/, holding its sparse
# worktree (repo/, on the branch mach-lane/<ticket>/<L>, made from the fork point) and its own state file, lane.json, which
# only the commands run in that lane write. No lane writes build.json, cell.json or plan.md, so two lanes never share a
# checkout or a state file. Lifecycle records from every lane go to the cell's one lifecycle.jsonl (concurrent appends are
# safe there).

AGENT_TYPE = "mach-builder" if Path(__file__).resolve().parent.parent.name.startswith("mach-") else "mach:builder"
_SIBLINGS: Dict[str, Any] = {}


def sibling(name: str) -> Any:
    """lanes.py or landing.py, the scripts beside this one, loaded when first needed so that this script loads without
    them (a project's parse_plan readers never need either). A module already loaded under that name is used."""
    if name in sys.modules:
        return sys.modules[name]
    if name not in _SIBLINGS:
        script = Path(__file__).resolve().parent / f"{name}.py"
        if not script.is_file():
            raise BuildError(f"{script.name} is not installed beside build.py, so lanes cannot be {'joined' if name == 'landing' else 'planned'}.",
                             code=f"{name}-missing")
        previous = sys.dont_write_bytecode
        sys.dont_write_bytecode = True
        try:
            spec = importlib.util.spec_from_file_location(f"mach_build_{name}", script)
            module = importlib.util.module_from_spec(spec)
            spec.loader.exec_module(module)  # type: ignore[union-attr]
        finally:
            sys.dont_write_bytecode = previous
        _SIBLINGS[name] = module
    return _SIBLINGS[name]


def whole(value: Any) -> Optional[int]:
    return value if type(value) is int and value >= 1 else None


def max_lanes(config: Dict[str, Any]) -> int:
    """build.max_lanes: how many lanes one ticket may run at once. Only a whole number of at least 1 is taken as given (1 builds
    one task at a time, as before lanes); absent or anything else reads as DEFAULT_MAX_LANES."""
    section = config.get("build") if isinstance(config.get("build"), dict) else {}
    return whole(section.get("max_lanes")) or DEFAULT_MAX_LANES


def max_builders(config: Dict[str, Any]) -> int:
    """factory.max_builders: builders on this machine across tickets, the one place it is worked out (lanes-open, run.py
    lanes-start and every reader ask here). A whole number the project set is used as written. Otherwise (0.38.0)
    factory.max_parallel + build.max_lanes - 1, so one ticket can open all its lanes while the others build: 5 with the defaults."""
    section = config.get("factory") if isinstance(config.get("factory"), dict) else {}
    given = whole(section.get("max_builders"))
    if given:
        return given
    return (whole(section.get("max_parallel")) or DEFAULT_MAX_PARALLEL) + max_lanes(config) - 1


def claim_limit(config: Dict[str, Any]) -> int:
    section = config.get("factory") if isinstance(config.get("factory"), dict) else {}
    return whole(section.get("claim_minutes")) or DEFAULT_CLAIM_MINUTES


def moment(value: Any) -> Optional[datetime]:
    try:
        when = datetime.fromisoformat(str(value).replace("Z", "+00:00"))
    except ValueError:
        return None
    return when if when.tzinfo else when.replace(tzinfo=timezone.utc)


def fresh(value: Any, minutes: int) -> bool:
    """Whether a recorded moment is less than `minutes` ago (and not believably in the future)."""
    when = moment(value) if value else None
    current = datetime.now(timezone.utc)
    return when is not None and when <= current + timedelta(minutes=5) and current - when < timedelta(minutes=minutes)


def write_json(path: Path, data: Any) -> None:
    """Write a state file whole and atomically: a reader sees the old file or the new one, never part of one."""
    handle, temp = tempfile.mkstemp(prefix=f".{path.name}.", suffix=".tmp", dir=str(path.parent))
    try:
        with os.fdopen(handle, "w", encoding="utf-8") as out:
            out.write(json.dumps(data, indent=2, ensure_ascii=False) + "\n")
        os.replace(temp, str(path))
    except BaseException:
        with contextlib.suppress(OSError):
            os.unlink(temp)
        raise


_HELD: Dict[str, int] = {}  # the lock files this process holds now, and how deep: a lock taken again inside itself is not taken twice


@contextlib.contextmanager
def file_lock(path: Path) -> Any:
    """An exclusive lock on one lock file, for this process's whole stay inside; re-entered freely by the same process."""
    key = str(path)
    if _HELD.get(key):
        _HELD[key] += 1
        try:
            yield
        finally:
            _HELD[key] -= 1
        return
    path.parent.mkdir(parents=True, exist_ok=True)
    with open(key, "a", encoding="utf-8") as handle:
        if fcntl is not None:
            fcntl.flock(handle.fileno(), fcntl.LOCK_EX)
        _HELD[key] = 1
        try:
            yield
        finally:
            _HELD.pop(key, None)
            if fcntl is not None:
                fcntl.flock(handle.fileno(), fcntl.LOCK_UN)


def lanes_lock_path(root: Path) -> Path:
    return root / "lanes" / ".lock"


@contextlib.contextmanager
def lanes_lock(cell: Cell) -> Any:
    """The lanes' lock. Every write of build.json while lanes exist and every write of a lane's lane.json happens under it, each
    after reading the file again: lanes-open, join, hand-back and set-commands read build.json again on taking it."""
    path = lanes_lock_path(cell.root)
    outermost = not _HELD.get(str(path))
    with file_lock(path):
        if outermost:
            cell.state = load_json(cell.state_path, {}) or {}
        yield


@contextlib.contextmanager
def builders_lock(project: Path) -> Any:
    """One lock for the whole project, across tickets: counting the builders' places other tickets use and recording this
    ticket's grant (its lanes handed out) are one step under it, so two tickets opening lanes at once never both take the
    last place."""
    with file_lock(project / ".factory" / "worktrees" / ".builders.lock"):
        yield


# What only lanes-open writes in a lane's state file (the handing out); a lane's own command keeps what is on disk for these.
HANDOUT_KEYS = ("holder", "handed_at", "earlier_holders", "branch", "worktree_seconds", "restarted", "remade", "opened_at", "build", "made_at")


def merge_lane_state(mine: Dict[str, Any], disk: Dict[str, Any]) -> Dict[str, Any]:
    """What a lane command writes, merged with what is on disk now: another command may have written the file since this one
    read it (lanes-open handing the lane to another holder, or a second step of the lane). The handing out is disk's; a task
    done on either side stays done; deviations and test files are the union; nothing another command recorded is dropped.
    A lane made fresh since (another `made_at`) keeps disk's state whole: this command's is of an earlier lane."""
    if not disk:
        return mine
    if disk.get("made_at") != mine.get("made_at"):
        return disk
    merged = dict(mine)
    for key in HANDOUT_KEYS:
        if key in disk:
            merged[key] = disk[key]
        else:
            merged.pop(key, None)
    theirs = {task.get("id"): task for task in disk.get("tasks") or [] if isinstance(task, dict)}
    tasks = []
    for task in mine.get("tasks") or []:
        other = theirs.get(task.get("id")) or {}
        tasks.append(other if other.get("status") == "done" and task.get("status") != "done" else task)
    merged["tasks"] = tasks
    seen = {json.dumps(item, sort_keys=True) for item in mine.get("deviations") or []}
    merged["deviations"] = list(mine.get("deviations") or []) + [item for item in disk.get("deviations") or []
                                                                 if json.dumps(item, sort_keys=True) not in seen]
    merged["test_files"] = sorted(set(mine.get("test_files") or []) | set(disk.get("test_files") or []))
    if isinstance(disk.get("setup_runs"), dict):  # where the setup command last ran in the lane's checkout; this command's own run wins
        merged["setup_runs"] = {**disk["setup_runs"], **(mine.get("setup_runs") if isinstance(mine.get("setup_runs"), dict) else {})}
    for key in ("last_step_at", "started_at"):
        values = [value for value in (mine.get(key), disk.get(key)) if value]
        if values:
            merged[key] = max(values) if key == "last_step_at" else min(values)
    return merged


def save_shared(cell: Cell) -> None:
    cell.state["updated_at"] = now()
    write_json(cell.state_path, cell.state)


def lane_record(cell: Cell) -> Optional[Dict[str, Any]]:
    """build.json's lane record, or None for a build without lanes (every build of a plan written without the parts)."""
    record = cell.state.get("lanes")
    return record if isinstance(record, dict) and isinstance(record.get("lanes"), list) else None


def joined_lanes(cell: Cell) -> Optional[Dict[str, Any]]:
    record = lane_record(cell)
    return record if record is not None and record.get("state") == "joined" else None


def lane_record_of(record: Dict[str, Any], name: str) -> Dict[str, Any]:
    return next((entry for entry in record.get("lanes") or [] if entry.get("lane") == name), {})


def lane_of(cell: Cell, task_id: str) -> Optional[str]:
    """The lane a task is built in, from build.json's lane plan; None for a task before or after the lanes, or no lanes."""
    record = lane_record(cell)
    if record is None or record.get("state") in ("sequential",):
        return None
    return next((entry["lane"] for entry in record["lanes"] if task_id in (entry.get("tasks") or [])), None)


def lanes_open_refusal(cell: Cell, record: Dict[str, Any]) -> str:
    names = ", ".join(entry["lane"] for entry in record["lanes"])
    return (f"The lanes of {cell.ticket_id} are open ({names}), so nothing is built in the ticket's own checkout until they are joined. "
            f"A lane's builder runs: build.py next {cell.ticket_id} --lane <L>. A lane that cannot finish is handed back to the ticket's builder: build.py "
            f"hand-back {cell.ticket_id} --lane <L> --reason \"<why>\". When every lane is done or handed back, the line runs: build.py join {cell.ticket_id}.")


class Lane(Cell):
    """One lane of a build (design 7.2): the cell with three things changed. `work` is the lane's own worktree, the state is
    lane.json, and saving writes only lane.json. Tasks are taken in the lane's own order; plan.md is not ticked (the join
    ticks it once) and cell.json is never written."""

    def __init__(self, cell: Cell, name: str) -> None:  # noqa: D107 - shares the cell's settings; never reads build.json again
        self.project, self.ticket_id, self.root, self.info, self.config = cell.project, cell.ticket_id, cell.root, cell.info, cell.config
        self.cell = cell
        self.lane = name
        self.folder = cell.root / "lanes" / name
        self.state_path = self.folder / "lane.json"
        self.state = load_json(self.state_path, {}) or {}
        if self.state and cell.state.get("command_changes"):
            # build.json holds the commands (set-commands writes only it, under the lanes' lock): a lane takes them from there each
            # time one of its commands runs, so a change reaches every lane without anyone else writing a lane's state file.
            for key in COMMAND_KEYS:
                if key in cell.state:
                    self.state[key] = cell.state[key]
                else:
                    self.state.pop(key, None)

    @property
    def work(self) -> Path:
        return self.folder / "repo"

    def save(self) -> None:
        """Write lane.json under the lanes' lock, merged with what is on disk now (merge_lane_state), so a command that started
        before a take-over, or finished a task while lanes-open was writing, never puts back what another command changed."""
        with file_lock(lanes_lock_path(self.root)):
            self.state = merge_lane_state(self.state, load_json(self.state_path, {}) or {})
            self.state["updated_at"] = now()
            tasks = self.state.get("tasks") or []
            finished = False
            if self.state.get("status") == "open" and tasks and all(task.get("status") == "done" for task in tasks):
                self.state["status"] = "done"
                self.state["finished_at"] = now()
                # The lane's own suite as its last step left it, recorded: what the join may say about the lanes' own suites.
                self.state["final_suite"] = self.state.get("suite")
                finished = True
            write_json(self.state_path, self.state)
            if finished:  # its place is free now: a lane of this ticket that waits says so (build.json's lanes.waiting)
                refresh_waiting_on_disk(self)

    def save_info(self) -> None:
        raise BuildError("A lane never writes cell.json.", code="lane-state")

    def tick(self, task_id: str) -> None:
        return None

    def all_done_hint(self) -> str:
        return f"Lane {self.lane} is done. {LANE_DONE_NEXT}"

    def foreign_files(self) -> List[str]:
        """Every file the lane plan gives another lane."""
        record = lane_record(self.cell) or {}
        return sorted({name for entry in record.get("lanes") or [] if entry.get("lane") != self.lane for name in entry.get("files") or []})

    def touch(self) -> None:
        """Every build.py call in a lane records that the lane is alive."""
        self.state["last_step_at"] = now()
        if not self.state.get("started_at"):
            self.state["started_at"] = self.state["last_step_at"]
        self.save()


class Checkout(Cell):
    """The cell's settings and state with another checkout: the join's worktree, where the joined suite runs."""

    def __init__(self, cell: Cell, work: Path) -> None:  # noqa: D107
        self.project, self.ticket_id, self.root, self.info, self.config, self.state = cell.project, cell.ticket_id, cell.root, cell.info, cell.config, cell.state
        self.state_path = cell.state_path
        self._work = work

    @property
    def work(self) -> Path:
        return self._work


def check_holder(cell: Cell, lane: "Lane", holder: Optional[str]) -> None:
    """A lane's command given --holder runs only for the holder the lane is handed to now. Without --holder nothing is checked."""
    current = lane.state.get("holder")
    if holder and current and holder != current:
        raise BuildError(f"Lane {lane.lane} of {cell.ticket_id} has been taken over: it was handed to another holder at "
                         f"{lane.state.get('handed_at') or 'a later time'}, so this builder's work on it stops here. Stop and report, and leave the "
                         "lane's files as they are. Nothing is lost: every task this lane completed is committed on its branch and recorded, and "
                         f"the new holder's builder carries on from build.py next {cell.ticket_id} --lane {lane.lane}.", code="lane-taken-over")


def open_lane(cell: Cell, name: str, holder: Optional[str] = None, step: str = "next") -> Lane:
    """The lane a builder works in, refused unless it is open and handed out (to `holder`, when the call names one); records the call."""
    record = lane_record(cell)
    if record is None:
        raise BuildError(f"{cell.ticket_id} is not built in lanes; there is no lane {name}. Run: build.py next {cell.ticket_id}", code="no-lanes")
    entry = lane_record_of(record, name)
    if not entry:
        raise BuildError(f"{cell.ticket_id} has no lane {name}. Its lanes: {', '.join(e['lane'] for e in record['lanes'])}.", code="unknown-lane")
    if record.get("state") == "joined" or entry.get("status") in ("joined", "set-aside"):
        raise BuildError(f"Lane {name} of {cell.ticket_id} has been joined; nothing more is built in it. Run: build.py next {cell.ticket_id}", code="lane-joined")
    if entry.get("status") == "handed-back":
        why = (entry.get("handed_back") or {}).get("reason") or "it could not finish"
        raise BuildError(f"Lane {name} of {cell.ticket_id} was handed back to the ticket's builder ({why}), so nothing more is built in it. Stop and report. "
                         "Its finished tasks land at the join, and its other tasks are built on the ticket's branch, one at a time, after it.", code="lane-handed-back")
    if record.get("state") != "open" or entry.get("status") == "planned":
        raise BuildError(f"Lane {name} of {cell.ticket_id} is not open yet; the line opens it (build.py lanes-open).", code="lane-not-open")
    lane = Lane(cell, name)
    if not lane.state.get("tasks") or not lane.work.is_dir():
        raise BuildError(f"Lane {name} of {cell.ticket_id} has no worktree; the line makes it again with build.py lanes-open.", code="lane-not-open")
    check_holder(cell, lane, holder)
    with file_lock(lanes_lock_path(cell.root)):
        lane.state = merge_lane_state(lane.state, load_json(lane.state_path, {}) or {})
        lane.recovered = recover_interrupted(lane, step)
        lane.touch()
    ensure_setup(lane)  # a lane's worktree is a new checkout: set up at its first step, and again when its dependency files change
    return lane


def route(cell: Cell, task_id: str, holder: Optional[str] = None, step: str = "next") -> Cell:
    """Where red, green and done work on a task: its lane's worktree and lane.json while the lanes are open, else the cell.
    A builder cannot work a task in the wrong lane, nor any task in the cell's checkout while lanes are open."""
    if isinstance(cell, Lane):
        return cell
    record = lane_record(cell)
    if record is None:
        return cell
    name = lane_of(cell, task_id)
    if record.get("state") == "open":
        if name is None:
            if not any(task["id"] == task_id for task in cell.state.get("tasks") or []):
                return cell  # an unknown task is refused as before
            raise BuildError(lanes_open_refusal(cell, record), code="lanes-open")
        return open_lane(cell, name, holder, step)
    if record.get("state") == "planned" and name is not None:
        first = cell.next_task()
        if first is not None and first["id"] == task_id:
            raise BuildError(f"{task_id} is built in lane {name}, and the lanes are not open yet. {LANES_NEXT}", code="lanes-not-open")
    return cell


def lane_next(cell: Cell, name: str, holder: Optional[str] = None) -> int:
    lane = open_lane(cell, name, holder)
    task = lane.next_task()
    if task is None:
        print(json.dumps({"status": "LANE_DONE", "lane": name, "next": LANE_DONE_NEXT}, indent=2))
        return 0
    done = sum(1 for t in lane.state["tasks"] if t["status"] == "done")
    print(json.dumps({
        "task": task["id"], "kind": task["kind"], "complete_with": STEP_FOR[task["kind"]], "text": task["text"],
        "files": task["files"] or "The plan names no files for this task.", "progress": f"{done} of {len(lane.state['tasks'])} done in lane {name}",
        "suite": lane.state["suite"], "workdir": str(lane.work), "lane": name, "spec": spec_excerpt(cell, task["ids"]),
        "brief": brief_path(cell), "adrs_for_task": adrs_for_task(cell, task),  # the ticket's one brief: a lane writes none of its own
    }, indent=2, ensure_ascii=False))
    return 0


def plan_lanes_at_start(cell: Cell, text: str, args: argparse.Namespace) -> Optional[Dict[str, Any]]:
    """The lane plan `start` records, or None: then nothing about lanes is written and the build is as before (design 7.1).

    Lanes apply only when all hold: the plan's author used the parts or `after` marks (a plan without them is built one
    task at a time whatever the lane rule would compute: its independence was never claimed); build.max_lanes is above 1;
    the plan gives two lanes or more; the ticket is not a hardening ticket; and it started from a passing suite."""
    setting = max_lanes(cell.config)
    if setting < 2 or cell.state.get("hardening") or args.no_baseline or cell.state.get("suite") != "green":
        return None
    if cell.info.get("kind") == "small" and not cell.info.get("widened"):
        return None  # a small change is built one task at a time: lanes and a join cost more than they save on so little work
    try:
        L = sibling("lanes")
    except BuildError:
        return None
    if not L.uses_additions(text):
        return None
    tasks, touch = parse_plan(text)
    if L.problems(text, copy.deepcopy(tasks), copy.deepcopy(touch)):
        return None  # check-plan refuses such a plan; one that reaches the build anyway is built one task at a time
    lane_plan = L.plan(text, copy.deepcopy(tasks), copy.deepcopy(touch))
    if len(lane_plan["lanes"]) < 2:
        return None
    return {"state": "planned", "setting": setting, "planned_at": now(), "fork": None,
            "plan": {key: lane_plan.get(key) for key in ("before", "after", "joined_because", "single_reason")},
            "lanes": [{"lane": entry["lane"], "tasks": entry["tasks"], "files": entry["files"], "status": "planned",
                       "branch": f"mach-lane/{cell.ticket_id}/{entry['lane']}"} for entry in lane_plan["lanes"]]}


def lanes_at_work(cell_root: Path, minutes: int) -> List[Dict[str, Any]]:
    """The lanes of a cell whose builder is at work: not done, and handed out or at a station step less than `minutes` ago. Each with
    its holder and times. Reads only. The routing sheet and the schedule decide who holds a ticket from this (schedule.lanes_held)."""
    found = []
    for path in sorted((cell_root / "lanes").glob("L*/lane.json")):
        data = load_json(path, {}) or {}
        last = data.get("last_step_at") or data.get("handed_at") if isinstance(data, dict) else None
        if isinstance(data, dict) and data.get("status") == "open" and fresh(last, minutes):
            found.append({"lane": path.parent.name, "holder": data.get("holder"), "handed_at": data.get("handed_at"), "last_step_at": last})
    return found


def live_lanes(cell_root: Path, minutes: int) -> List[str]:
    """The lanes of a cell whose builder called the station less than `minutes` ago and that are not done."""
    return [lane["lane"] for lane in lanes_at_work(cell_root, minutes)]


def others_using(cell: Cell, minutes: int) -> Tuple[int, List[Dict[str, Any]]]:
    """Builders the other tickets on this machine use (design 7.5): each other cell that is building with a fresh claim or a
    live lane counts one place, or one per live lane."""
    total, detail = 0, []
    base = cell.project / ".factory" / "worktrees"
    for folder in sorted(base.iterdir()) if base.is_dir() else []:
        if folder.name == cell.ticket_id or not folder.is_dir() or folder.is_symlink():
            continue
        info = load_json(folder / "cell.json", {})
        if not isinstance(info, dict) or info.get("stage") != "building":
            continue
        claim = load_json(folder / "claim.json", {})
        claimed = isinstance(claim, dict) and claim.get("stage") == "building" and any(
            fresh(claim.get(key), minutes) for key in ("renewed_at", "at") if claim.get(key))
        live = live_lanes(folder, minutes)
        if claimed or live:
            total += max(1, len(live))
            detail.append({"ticket": folder.name, "builders": max(1, len(live))})
    return total, detail


def registered_worktree(cell: Cell, repo: Path, branch: str) -> bool:
    listed = git(cell.git_home, "worktree", "list", "--porcelain").stdout.splitlines()
    paths = {Path(line[len("worktree "):]).resolve() for line in listed if line.startswith("worktree ")}
    return repo.resolve() in paths and git(repo, "symbolic-ref", "-q", "--short", "HEAD").stdout.strip() == branch


def lane_prompt(cell: Cell, name: str, work: Path, holder: str) -> str:
    return (f"Build lane {name} of MACH ticket {cell.ticket_id}. Follow the build skill's section 'Building one lane': run "
            f"build.py next {cell.ticket_id} --lane {name} --holder {holder}, give the same --holder {holder} to red, green, done and "
            f"hand-back, work only in {work}, and stop when it answers LANE_DONE.")


def cmd_lanes(cell: Cell, args: argparse.Namespace) -> int:
    cell.require_started()
    record = lane_record(cell)
    if record is None:
        print(json.dumps({"ticket_id": cell.ticket_id, "state": "none", "lanes": [],
                          "why": "This build has no lanes: its plan is built one task at a time."}, indent=2))
        return 0
    minutes = claim_limit(cell.config)
    lanes = []
    for entry in record["lanes"]:
        lane = Lane(cell, entry["lane"])
        tasks = lane.state.get("tasks") or []
        lanes.append({"lane": entry["lane"], "tasks": entry["tasks"], "files": entry["files"], "status": lane_status(cell, entry),
                      "done": sum(1 for t in tasks if t.get("status") == "done"),
                      "workdir": str(lane.work) if lane.work.is_dir() else None, "branch": entry.get("branch"),
                      "live": lane.state.get("status") == "open" and fresh(lane.state.get("last_step_at") or lane.state.get("handed_at"), minutes),
                      "last_step_at": lane.state.get("last_step_at")})
    before_done = all(t["status"] == "done" for t in cell.state["tasks"] if t["id"] in (record["plan"].get("before") or []))
    state = record.get("state")
    if state == "planned":
        upcoming = f"build.py lanes-open {cell.ticket_id} --holder <holder>" if before_done else f"build.py next {cell.ticket_id}"
    elif state == "open":
        upcoming = (f"build.py join {cell.ticket_id}" if all(item["status"] in ("done", "handed-back") for item in lanes)
                    else f"build.py lanes-open {cell.ticket_id} --holder <holder>")
    else:
        upcoming = f"build.py next {cell.ticket_id}"
    print(json.dumps({"ticket_id": cell.ticket_id, "state": state, "setting": record.get("setting"), "fork": record.get("fork"),
                      "ready": state == "planned" and before_done, "before": record["plan"].get("before"), "after": record["plan"].get("after"),
                      "lanes": lanes, "why": record.get("why"), "next": upcoming}, indent=2))
    return 0


def lane_status(cell: Cell, entry: Dict[str, Any]) -> str:
    """A lane's status: build.json's, or, for an open lane, its own lane.json's (a lane marks itself done)."""
    if entry.get("status") in ("open",):
        own = (load_json(cell.root / "lanes" / entry["lane"] / "lane.json", {}) or {}).get("status")
        return own if own in ("open", "done") else "open"
    return str(entry.get("status"))


def next_ref(cell: Cell, prefix: str) -> str:
    """The next free numbered ref under `prefix` (no trailing slash): <prefix>/1, <prefix>/2, ..."""
    taken = git(cell.git_home, "for-each-ref", "--format=%(refname)", prefix + "/").stdout.split()
    number = len(taken) + 1
    while f"{prefix}/{number}" in taken:
        number += 1
    return f"{prefix}/{number}"


def set_aside_ref(cell: Cell, lane: str) -> str:
    """Where a set-aside lane's tip is kept: refs/mach/lanes-set-aside/<ticket>/<L>/<n>, a sibling of the lane-files refs."""
    return next_ref(cell, f"refs/mach/lanes-set-aside/{cell.ticket_id}/{lane}")


def bring_back_words(cell: Cell, ref: str, commits: Sequence[str]) -> str:
    """The exact commands that show what a kept ref holds and bring one of its commits back into the cell's checkout."""
    where = f'git -C "{cell.work}"'
    shown = ", ".join(str(sha)[:10] for sha in commits[:10]) + (f" and {len(commits) - 10} more" if len(commits) > 10 else "")
    return (f"{where} log {ref} shows them" + (f" ({shown})" if shown else "") + f"; {where} cherry-pick <commit> brings one back")


def not_this_build(cell: Cell, lane: "Lane", entry: Dict[str, Any], fork: str, branch: str) -> Optional[str]:
    """Why a lane's folder, branch or lane.json belongs to another build of this ticket (an earlier plan, or an earlier start),
    or None when it is this build's own (or there is nothing there)."""
    state = lane.state
    if state:
        if state.get("build") and state.get("build") != cell.state.get("started_at"):
            return f"its record was made for a build of {cell.ticket_id} started at {state.get('build')}, not this one ({cell.state.get('started_at')})"
        if state.get("fork") and state.get("fork") != fork:
            return f"its record starts from {str(state.get('fork'))[:10]}, not from this build's fork point {fork[:10]}"
        ids = [task.get("id") for task in state.get("tasks") or []]
        if ids and ids != list(entry.get("tasks") or []):
            return f"its record holds the tasks {', '.join(map(str, ids))}, not this build's {', '.join(entry.get('tasks') or [])}"
        planned = {task["id"]: task for task in cell.state.get("tasks") or []}
        for task in state.get("tasks") or []:
            mine = planned.get(task.get("id")) or {}
            if mine and (mine.get("text") != task.get("text") or sorted(mine.get("files") or []) != sorted(task.get("files") or [])):
                return f"its task {task.get('id')} is not the task of that name in this build's plan"
        return None
    tip = git(cell.git_home, "rev-parse", "--verify", "-q", f"refs/heads/{branch}").stdout.strip()
    if tip and tip != fork:
        return f"its branch {branch} is at {tip[:10]}, but this build has not handed the lane out yet and starts it from {fork[:10]}"
    return None


def make_lane_fresh(cell: Cell, landing: Any, lane: "Lane", entry: Dict[str, Any], branch: str, why: str) -> None:
    """A lane whose folder, branch or lane.json belongs to another build is never reused and never refused: what is there is set
    aside where it can be brought back, and the lane starts fresh for this build. Its uncommitted files go under a lane-files ref,
    its branch tip under refs/mach/lanes-set-aside/<ticket>/<L>/<n>, and its lane.json to lanes/<L>/set-aside/<n>/lane.json.
    Recorded on the lane's entry (`made_fresh`) and as a deviation, with the commands that bring it back."""
    name = entry["lane"]
    files_ref = None
    if lane.work.is_dir() and registered_worktree(cell, lane.work, branch):
        stray = changed_files(lane)
        if stray:
            saved = landing.set_aside_files(lane.work, stray, next_ref(cell, f"refs/mach/lane-files/{cell.ticket_id}/{name}"),
                                            f"Uncommitted files in lane {name}, set aside when the lane was made fresh [{cell.ticket_id}]")
            files_ref = saved["ref"]
    tip = git(cell.git_home, "rev-parse", "--verify", "-q", f"refs/heads/{branch}").stdout.strip()
    commits = git(cell.work, "rev-list", "--reverse", tip, "--not", "HEAD").stdout.split() if tip else []  # what the ticket's branch lacks
    ref = None
    if tip and commits:
        ref = set_aside_ref(cell, name)
        if git(cell.git_home, "update-ref", ref, tip).returncode != 0:
            raise BuildError(f"Lane {name}'s branch {branch} belongs to another build, and the station could not keep its tip {tip[:10]} under "
                             f"{ref}, so nothing was changed. Run build.py lanes-open {cell.ticket_id} again; if it fails the same way, the Git error "
                             "is in the project's repository.", code="lane-not-kept")
    # Only the lane's own registered worktree is removed; a folder Git does not know as it is left for lanes-open's refusal to name.
    ours = lane.work.exists() and registered_worktree(cell, lane.work, branch)
    left = landing.remove(cell.git_home, [lane.work] if ours else [], [branch] if tip else [])
    if left:
        raise BuildError(f"Lane {name} belongs to another build and could not be cleared for this one: {'; '.join(left)}. Its work is kept"
                         + (f" under {ref}" if ref else "") + f". Run build.py lanes-open {cell.ticket_id} again once that is put right.",
                         code="lane-not-cleared")
    state_file = None
    if lane.state_path.is_file():
        folder = lane.folder / "set-aside"
        number = 1
        while (folder / str(number)).exists():
            number += 1
        (folder / str(number)).mkdir(parents=True)
        target = folder / str(number) / "lane.json"
        os.replace(str(lane.state_path), str(target))
        state_file = str(target.relative_to(cell.root))
    lane.state = {}
    at = now()
    record = {"at": at, "why": "another-build", "detail": why, "ref": ref, "files_ref": files_ref, "state_file": state_file, "commits": commits}
    entry.setdefault("made_fresh", []).append(record)
    kept = []
    if ref:
        kept.append(f"its {len(commits)} commit(s) are kept under {ref}: {bring_back_words(cell, ref, commits)}")
    if files_ref:
        kept.append(f'its uncommitted files are kept under {files_ref}: git -C "{cell.work}" checkout {files_ref} -- <path> brings one back')
    if state_file:
        kept.append(f"its earlier record is kept at {state_file}")
    cell.deviation(None, "lane-made-fresh", f"Lane {name} was made fresh for this build, because {why}. Nothing was lost: "
                   + ("; ".join(kept) if kept else "there was nothing of its own to keep") + ".")
    cell.state["deviations"][-1].update({"lane": name, "ref": ref, "files_ref": files_ref, "state_file": state_file, "commits": commits,
                                         "by": "build station"})
    telemetry(cell.root, "gate.evaluated", "build", lambda: {"gate": "build.lanes-open", "outcome": "pass", "reason_code": "lane-made-fresh",
                                                             "overridden_by_reason": False, "lane": name})


def checked_out_elsewhere(cell: Cell, branch: str, repo: Path) -> Optional[str]:
    """The folder of another worktree that has `branch` checked out, or None."""
    path = None
    for line in git(cell.git_home, "worktree", "list", "--porcelain").stdout.splitlines():
        if line.startswith("worktree "):
            path = line[len("worktree "):]
        elif line == f"branch refs/heads/{branch}" and path and Path(path).resolve() != repo.resolve():
            return path
    return None


def remake_worktree(cell: Cell, lane: "Lane", entry: Dict[str, Any], branch: str, fork: str) -> Tuple[str, bool]:
    """Make a lane's missing worktree again (its folder deleted or moved by hand), at its last recorded commit. Git's record of
    the old folder is dropped first (`git worktree prune`), so the folder can be made again. A lane branch that is checked out
    in another worktree (a person's) is left to it: the lane goes on, on a new branch made at its last recorded commit, recorded
    as a deviation. Returns (the branch, whether this call made it)."""
    git(cell.git_home, "worktree", "prune")
    name = entry["lane"]
    committed = [t["commit"] for t in lane.state.get("tasks") or [] if t.get("status") == "done" and t.get("commit")]
    has_branch = git(cell.git_home, "show-ref", "--verify", "-q", f"refs/heads/{branch}").returncode == 0
    elsewhere = checked_out_elsewhere(cell, branch, lane.work) if has_branch else None
    if elsewhere:
        start = committed[-1] if committed else fork
        base, number = f"mach-lane/{cell.ticket_id}/{name}", 2
        while git(cell.git_home, "show-ref", "--verify", "-q", f"refs/heads/{base}-{number}").returncode == 0:
            number += 1
        old, branch = branch, f"{base}-{number}"
        if git(cell.git_home, "branch", branch, start).returncode != 0:
            raise BuildError(f"Lane {name}'s branch {old} is checked out in {elsewhere}, and Git could not make a new branch for the lane, so "
                             f"nothing was changed. Run build.py lanes-open {cell.ticket_id} again.", code="lane-branch-failed")
        entry["branch"] = branch
        lane.state["branch"] = branch
        lane.state.setdefault("remade", []).append({"at": now(), "branch": branch, "old_branch": old, "why": "checked-out-elsewhere"})
        cell.deviation(None, "lane-worktree-remade", f"Lane {name}'s worktree was missing and its branch {old} is checked out in {elsewhere}, which "
                       f"is left as it is. The lane goes on on a new branch, {branch}, made at its last recorded commit {start[:10]}; anything "
                       f"committed on {old} since is kept there.")
        cell.state["deviations"][-1].update({"lane": name, "branch": branch, "old_branch": old, "by": "build station"})
        return branch, True
    if committed and not has_branch:
        # The branch is gone but the lane recorded its commits: put the branch back at the last one, so no work is lost.
        if git(cell.git_home, "cat-file", "-e", f"{committed[-1]}^{{commit}}").returncode == 0 \
                and git(cell.git_home, "branch", branch, committed[-1]).returncode == 0:
            has_branch = True
        else:  # the commits themselves are gone: the lane starts again from the fork point, and says so
            lane.state["restarted"] = {"at": now(), "why": f"its branch {branch} and its commits were gone"}
            for task in lane.state.get("tasks") or []:
                for key in [k for k in task if k not in ("id", "kind", "text", "ids", "files")]:
                    task.pop(key)
                task["status"] = "pending"
            lane.state.update({"status": "open", "deviations": [], "test_files": list(cell.state.get("test_files") or []), "suite": "green"})
    return branch, not has_branch


def cmd_lanes_open(cell: Cell, args: argparse.Namespace) -> int:
    """Make any missing lane worktree and say which lanes to start now (design 6.2, 7.1, 7.5)."""
    cell.require_started()
    landing = None
    with lanes_lock(cell):
        record = lane_record(cell)
        if record is None:
            print(json.dumps({"status": "NONE_LEFT", "lanes": [], "why": "This build has no lanes: its plan is built one task at a time.",
                              "next": f"build.py next {cell.ticket_id}"}, indent=2))
            return 0
        if record.get("state") == "sequential":
            print(json.dumps({"status": "SEQUENTIAL", "lanes": [], "why": record.get("why"), "next": f"build.py next {cell.ticket_id}"}, indent=2))
            return 0
        if record.get("state") == "joined":
            print(json.dumps({"status": "NONE_LEFT", "lanes": [], "why": "The lanes are joined.", "next": f"build.py next {cell.ticket_id}"}, indent=2))
            return 0
        if not HOLDER_RE.match(str(args.holder or "")):
            raise BuildError("--holder must be the driver's holder token: 8 to 64 letters, digits, '-' or '_'.", code="bad-holder")
        if cell.info.get("stage") != "building" or cell.state.get("loop", 0):
            raise BuildError("Lanes open only in a ticket's first build, never in a revision round.", code="wrong-stage")
        before = [t["id"] for t in cell.state["tasks"] if t["id"] in (record["plan"].get("before") or []) and t["status"] != "done"]
        if before:
            raise BuildError(f"The tasks before the lanes are not done yet ({', '.join(before)}). The ticket's builder does them first: "
                             f"build.py next {cell.ticket_id}", code="lanes-not-ready")
        if args.grant is not None and args.grant < 0:
            raise BuildError("--grant must be a whole number, 0 or more.", code="bad-grant")
        first = record.get("state") == "planned"
        if first:
            recover_interrupted(cell, "lanes-open")  # a task before the lanes whose step stopped before it was recorded
            suite = cell.state.get("suite")
            if suite != "green":
                # Not a stop for a person: a builder can make a suite pass. Lanes need a passing fork point, so the plan is built one task
                # at a time in the cell instead, where the next step's gates see the suite as it is. Recorded for the reviewers.
                why = (f"The ticket's test suite is {suite} where the lanes would open, so no lane could start from a passing suite. The plan is "
                       f"built one task at a time on the ticket's branch instead, as without lanes, and the ticket's builder makes the suite pass on the way: "
                       f"build.py next {cell.ticket_id} names the step."
                       + (f" If the suite is not known because the test command is missing or wrong: {set_commands_hint(cell.ticket_id)}."
                          if suite != "red" else ""))
                return go_sequential(cell, record, why, 0, {"suite": suite, "cause": "suite-not-green"})
            dirty = changed_files(cell)
            if dirty:
                raise BuildError(f"The ticket's checkout has uncommitted changes ({', '.join(dirty[:5])}), so the lanes cannot start from its last commit. Nothing "
                                 "was opened. Every change belongs to a task: if a task before the lanes needs them, run its step "
                                 f"(build.py next {cell.ticket_id}); otherwise a person " + set_aside_hint(cell.work, cell.ticket_id, "before the lanes")
                                 + ".", code="uncommitted-changes")
        fork = record.get("fork") or git(cell.work, "rev-parse", "HEAD").stdout.strip()
        minutes = claim_limit(cell.config)
        held, candidates, done, made_fresh = [], [], [], []
        for entry in record["lanes"]:
            if entry.get("status") in ("joined", "set-aside", "handed-back"):
                continue
            lane = Lane(cell, entry["lane"])
            branch = entry.get("branch") or f"mach-lane/{cell.ticket_id}/{entry['lane']}"
            stale = not_this_build(cell, lane, entry, fork, branch)
            if stale:
                landing = landing or sibling("landing")
                make_lane_fresh(cell, landing, lane, entry, branch, stale)
                made_fresh.append(entry["lane"])
            elif lane.state.get("tasks") and lane.work.is_dir():
                with file_lock(lanes_lock_path(cell.root)):
                    recover_interrupted(lane, "lanes-open")
            if lane.state.get("status") == "done":
                done.append(entry["lane"])
            elif (lane.state and lane.state.get("holder") != args.holder and not args.take_over
                  and lane.state.get("holder") not in (getattr(args, "carry_on_from", None) or [])
                  and fresh(lane.state.get("last_step_at") or lane.state.get("handed_at"), minutes)):
                held.append(entry["lane"])
            else:
                candidates.append(entry)
        if not candidates:
            if isinstance(record.get("waiting"), dict):
                record["waiting"] = None  # no lane is left that could start
                save_shared(cell)
            if held:
                raise BuildError(f"Every lane left ({', '.join(held)}) is being built by another holder, whose builder called the station less "
                                 f"than factory.claim_minutes ({minutes}) ago. This caller is not a person, so it starts no builder in them; a person who names "
                                 "the ticket takes them over at once (run.py lanes-start, which passes --take-over for a person).",
                                 code="lane-held")
            save_shared(cell)
            print(json.dumps({"status": "NONE_LEFT", "lanes": [], "why": f"Every lane is done ({', '.join(done)}).",
                              "next": f"build.py join {cell.ticket_id}"}, indent=2))
            return 0
        # Counting the places other tickets use and recording this ticket's grant (its lanes handed out, which is what other tickets
        # count) are one step under one lock for the whole project, so two tickets opening lanes at once never exceed the cap.
        with builders_lock(cell.project):
            used, others = others_using(cell, minutes)
            free = max_builders(cell.config) - used
            limits = [max_lanes(cell.config), free] + ([args.grant] if args.grant is not None else [])
            room = min(limits) - len(held)
            limited_by = (f"build.max_lanes {max_lanes(cell.config)}; factory.max_builders {max_builders(cell.config)}, of which other tickets use {used}"
                          + (f"; the line granted {args.grant}" if args.grant is not None else "")
                          + (f"; {len(held)} of this ticket's lanes are at work for another holder" if held else ""))
            # The ticket's own place: a ticket whose lanes are open always keeps one builder at work, though other tickets hold every place
            # under factory.max_builders. So the machine runs at most one builder more than the cap, and only this ticket's own one.
            own_place = room < 1 and not held
            if own_place:
                room = 1
            if first and min(room, len(candidates)) < 2:
                why = (f"Only {max(room, 0)} builder(s) may run for this ticket now ({limited_by}), so its plan is built one task at a time on the "
                       "ticket's branch, as without lanes.")
                return go_sequential(cell, record, why, max(room, 0), {"free_places": free, "others": others, "cause": "no-free-places"})
            if room < 1:
                record["waiting"] = waiting_record(cell, record, [entry["lane"] for entry in candidates], 0, (used, others))
                save_shared(cell)
                raise BuildError(f"Every lane left that may start now waits for a place, and this ticket already has builders at work: lane(s) "
                                 f"{', '.join(held)}, for another holder ({limited_by}). Nothing is lost. Ask again when one is done or a place is free.",
                                 code="no-free-place")
            chosen = candidates[:room]
            made: List[Tuple[Lane, str, bool]] = []
            handed = []
            for entry in chosen:
                lane = Lane(cell, entry["lane"])
                branch = entry.get("branch") or f"mach-lane/{cell.ticket_id}/{entry['lane']}"
                seconds = None
                if lane.work.exists():
                    if not registered_worktree(cell, lane.work, branch):
                        raise BuildError(f"{lane.work} exists but is not this lane's worktree on {branch}. Nothing was changed. Move that folder aside "
                                         f"(nothing in it is touched by the station), then run build.py lanes-open {cell.ticket_id} again: the lane's "
                                         "worktree is made again on its committed work.",
                                         code="lane-folder-unknown")
                else:
                    if workspace is None:
                        raise BuildError("The intent station's workspace.py is not installed beside this skill, so a lane's worktree cannot be made.",
                                         code="worktree-failed")
                    branch, new_branch = remake_worktree(cell, lane, entry, branch, fork)
                    lane.folder.mkdir(parents=True, exist_ok=True)
                    started = time.monotonic()
                    try:  # sparse like the cell's own: never .claude/ or .mcp.json
                        workspace.create(cell.git_home, lane.work, branch, start=fork)
                    except workspace.WorkspaceError as exc:
                        for other, other_branch, new in made:  # only what this call made
                            workspace._undo(cell.git_home, other.work, other_branch, new)  # noqa: SLF001
                        raise BuildError(f"Lane {entry['lane']}'s worktree could not be made, so no lane was opened. {exc}", code="worktree-failed")
                    seconds = round(time.monotonic() - started, 1)
                    made.append((lane, branch, new_branch))
                    if lane.state.get("tasks"):
                        with file_lock(lanes_lock_path(cell.root)):
                            recover_interrupted(lane, "lanes-open")  # its branch may hold a step's commit its record lacks
                handed.append((entry, lane, branch, seconds))
            at = now()
            for entry, lane, branch, seconds in handed:
                if not lane.state.get("tasks"):
                    wanted = set(entry["tasks"])
                    lane.state = {
                        "ticket_id": cell.ticket_id, "lane": entry["lane"], "branch": branch, "fork": fork, "status": "open",
                        "opened_at": at, "made_at": at, "build": cell.state.get("started_at"), "loop": 0, "hardening": False, "baseline": fork,
                        "test_cmd": cell.state.get("test_cmd"), "lint_cmd": cell.state.get("lint_cmd"),
                        **{key: copy.deepcopy(cell.state[key]) for key in ("test_file_cmd", "test_one", "test_file_check", "focused", "suite_mode")
                           if key in cell.state},
                        "whole_suite": lane_whole_suite(cell), "test_time": {"focused_runs": 0, "focused_seconds": 0.0},
                        "suite": "green", "test_files": list(cell.state.get("test_files") or []), "deviations": [],
                        "tasks": [copy.deepcopy(t) for t in cell.state["tasks"] if t["id"] in wanted],
                        "worktree_seconds": seconds, "started_at": None, "last_step_at": None,
                    }
                elif seconds is not None:
                    lane.state["worktree_seconds"] = round((lane.state.get("worktree_seconds") or 0) + seconds, 1)
                if lane.state.get("holder") and lane.state.get("holder") != args.holder:
                    # Taken over: the earlier holder's builder is refused from now on when it names its holder (check_holder).
                    earlier = {"holder": lane.state.get("holder"), "until": at}
                    if lane.state.get("holder") in (getattr(args, "carry_on_from", None) or []):
                        earlier["why"] = "carried on from a run known to have ended"
                    lane.state.setdefault("earlier_holders", []).append(earlier)
                lane.state.update({"holder": args.holder, "handed_at": at, "branch": branch,
                                   "status": "done" if lane.state.get("status") == "done" else "open"})
                # Under the lanes' lock, held here: a lane command saving now waits, and merges onto this (merge_lane_state).
                write_json(lane.state_path, lane.state)
                entry["status"] = "open"
                entry["branch"] = branch
            if first:
                record.update({"state": "open", "fork": fork, "opened_at": at})
            record.setdefault("batches", []).append({"at": at, "lanes": [entry["lane"] for entry, _, _, _ in handed], "granted": room,
                                                     "free_places": free, "others": others})
            # Fewer lanes handed out than could start now: the ones left wait, and build.json says why in one sentence (cleared when none waits).
            record["waiting"] = waiting_record(cell, record, [entry["lane"] for entry in candidates[len(handed):]], len(handed), (used, others))
            save_shared(cell)
    telemetry(cell.root, "gate.evaluated", "build", lambda: {"gate": "build.lanes-open", "outcome": "pass", "reason_code": None, "overridden_by_reason": False,
                                                             "lanes": [entry["lane"] for entry, _, _, _ in handed], "granted": room, "first": first})
    model = cell.section("models").get("build") if isinstance(cell.section("models").get("build"), str) and cell.section("models").get("build") else DEFAULT_BUILD_MODEL
    print(json.dumps({
        "status": "OPEN",
        "lanes": [{"lane": entry["lane"], "tasks": entry["tasks"], "workdir": str(lane.work), "branch": branch, "agent_type": AGENT_TYPE,
                   "model": model, "prompt": lane_prompt(cell, entry["lane"], lane.work, args.holder)} for entry, lane, branch, _ in handed],
        "why": f"{len(handed)} lane(s) to start now, at once; " + (f"{len(candidates) - len(handed)} more after them. " if len(candidates) > len(handed) else "")
               + (fewer_words(len(handed), len(candidates), limited_by, own_place) if len(candidates) > len(handed) else "")
               + f"Each builder stops at LANE_DONE. When every lane is done: build.py join {cell.ticket_id}.",
        "fork": fork,
        **({"made_fresh": made_fresh} if made_fresh else {}),
    }, indent=2))
    return 0


def lane_whole_suite(cell: Cell) -> Dict[str, Any]:
    """A new lane's whole_suite record: the build's last whole run and its limit, with no run counted yet (the join adds the lane's
    own runs to build.json's)."""
    record = dict(cell.state.get("whole_suite") or {}) if isinstance(cell.state.get("whole_suite"), dict) else {}
    record.update({"runs": 0, "seconds_total": 0.0})
    record.pop("heavy", None)  # 0.50.0: a lane counts its own heavy tier from nothing; the join adds it (fold_lane_heavy)
    return record


def fold_lane_test_time(cell: Cell, views: Dict[str, "Lane"]) -> None:
    """At the join: every lane's whole-suite runs and focused runs, added to build.json's, once (lanes_folded)."""
    whole = whole_suite_record(cell)
    focused = cell.state.get("test_time") if isinstance(cell.state.get("test_time"), dict) else {}
    for name, lane in sorted(views.items()):
        if name in (cell.state.get("lanes_folded") or []):
            continue
        own = lane.state.get("whole_suite") if isinstance(lane.state.get("whole_suite"), dict) else {}
        whole["runs"] = int(whole.get("runs") or 0) + int(own.get("runs") or 0)
        whole["seconds_total"] = round(float(whole.get("seconds_total") or 0) + float(own.get("seconds_total") or 0), 1)
        fold_lane_heavy(whole, own)
        spent = lane.state.get("test_time") if isinstance(lane.state.get("test_time"), dict) else {}
        focused["focused_runs"] = int(focused.get("focused_runs") or 0) + int(spent.get("focused_runs") or 0)
        focused["focused_seconds"] = round(float(focused.get("focused_seconds") or 0) + float(spent.get("focused_seconds") or 0), 1)
        cell.state.setdefault("lanes_folded", []).append(name)
    cell.state["test_time"] = focused


def _names(items: Sequence[str]) -> str:
    items = list(items)
    return items[0] if len(items) == 1 else ", ".join(items[:-1]) + " and " + items[-1] if items else ""


def own_lanes_at_work(cell: Cell, record: Dict[str, Any]) -> List[str]:
    """This ticket's lanes handed out and not finished: each holds one builder's place."""
    return [entry["lane"] for entry in record.get("lanes") or [] if entry.get("status") == "open" and lane_status(cell, entry) == "open"]


def waiting_words(lanes: Sequence[str], own: Sequence[str], used: int, others: Sequence[str], cap: int, setting: int) -> str:
    """The one sentence a person reads for lanes that wait: which lanes, the limit, and who uses the places."""
    who = ("Lanes " if len(lanes) > 1 else "Lane ") + _names(lanes)
    verb = "wait" if len(lanes) > 1 else "waits"
    mine = (("lanes " if len(own) > 1 else "lane ") + _names(own) + " of this ticket") if own else ""
    theirs = (("tickets " if len(others) > 1 else "ticket ") + _names(others)) if others else ""
    if own and len(own) >= setting:
        return (f"{who} {verb} for one of this ticket's lanes to finish: build.max_lanes lets {setting} lane{'s' if setting != 1 else ''} of one "
                f"ticket run at once, and {_names(own)} {'are' if len(own) > 1 else 'is'} at work.")
    if used + len(own) < cap:
        return (f"{who} {verb} to be started: a builder place is free again ({used + len(own)} of {cap} in use, factory.max_builders), and the "
                "line starts it at its next lanes-start.")
    if used >= cap and own:
        return (f"{who} {verb} for a free builder place: all {cap} are in use" + (f" by {theirs}" if theirs else "")
                + f", and this ticket keeps one place of its own for {mine.replace(' of this ticket', '')} (factory.max_builders).")
    by = " and by ".join(part for part in (theirs, mine) if part)
    return f"{who} {verb} for a free builder place: {used + len(own)} of {cap} are in use" + (f", by {by}" if by else "") + " (factory.max_builders)."


def waiting_record(cell: Cell, record: Dict[str, Any], lanes: Sequence[str], granted: int,
                   counted: Optional[Tuple[int, List[Dict[str, Any]]]] = None) -> Optional[Dict[str, Any]]:
    """build.json's `lanes.waiting`: the lanes that could start but wait, with the limit and who uses the places, or None when
    none waits. The Factory Floor, run.py next and status, /mach decide and explain show its `why`."""
    if not lanes:
        return None
    used, others = counted if counted is not None else others_using(cell, claim_limit(cell.config))
    names = [str(item.get("ticket")) for item in others if isinstance(item, dict) and item.get("ticket")]
    own = own_lanes_at_work(cell, record)
    cap = max_builders(cell.config)
    return {"at": now(), "lanes": list(lanes), "granted": granted, "max_builders": cap, "used_by_others": used, "other_tickets": names,
            "why": waiting_words(lanes, own, used, names, cap, max_lanes(cell.config))}


def still_waiting(cell: Cell, record: Dict[str, Any]) -> List[str]:
    """The lanes of the recorded wait that still wait: not handed out since, not finished and not handed back."""
    earlier = record.get("waiting") if isinstance(record.get("waiting"), dict) else {}
    at_work = set(own_lanes_at_work(cell, record))
    left = []
    for name in earlier.get("lanes") or []:
        entry = lane_record_of(record, name)
        if entry and entry.get("status") in ("planned", "open") and name not in at_work and lane_status(cell, entry) != "done":
            left.append(name)
    return left


def refresh_waiting(cell: Cell, record: Dict[str, Any]) -> bool:
    """A lane finished or was handed back: say again why the lanes that wait still wait (the places in use changed), or clear the
    record when none does. Changes `record` in place; True when it changed. The caller holds the lanes' lock and writes build.json."""
    earlier = record.get("waiting")
    if not isinstance(earlier, dict):
        return False
    if record.get("state") != "open":
        record["waiting"] = None
        return True
    fresh_record = waiting_record(cell, record, still_waiting(cell, record), int(earlier.get("granted") or 0))
    if fresh_record is not None and earlier.get("why") == fresh_record["why"] and earlier.get("lanes") == fresh_record["lanes"]:
        return False
    record["waiting"] = fresh_record
    return True


def refresh_waiting_on_disk(cell: Cell) -> None:
    """refresh_waiting for a lane's own command (it holds the lanes' lock, never build.json in memory): build.json is read again
    and written only when the wait changed. Never stops the lane's step."""
    try:
        path = cell.root / "build.json"  # a Lane's own state_path is its lane.json
        state = load_json(path, {}) or {}
        record = state.get("lanes") if isinstance(state.get("lanes"), dict) else None
        if record is None or not isinstance(record.get("waiting"), dict):
            return
        if refresh_waiting(cell, record):
            state["updated_at"] = now()
            write_json(path, state)
    except (OSError, ValueError, BuildError):
        return


def fewer_words(started: int, left: int, limited_by: str, own_place: bool) -> str:
    """Why fewer lanes were started now than are left to build."""
    if own_place:
        return (f"Only {started} started because every builder's place on this machine is in use ({limited_by}): this ticket keeps its own "
                "place, so one lane runs now and the others follow as places come free. ")
    return f"Only {started} of the {left} started now, because of the limits in force ({limited_by}); the others follow as places come free. "


def go_sequential(cell: Cell, record: Dict[str, Any], why: str, granted: int, extra: Dict[str, Any]) -> int:
    """The lanes are not opened: the plan is built one task at a time in the cell, as without lanes (design 7.1). Recorded under the
    lanes' record and as a deviation for the reviewers; build.json is written under the lanes' lock (the caller holds it)."""
    record.update({"state": "sequential", "why": why, "decided_at": now(), **extra})
    if "waiting" in record:
        record["waiting"] = None  # no lane waits: the plan is built one task at a time
    for entry in record["lanes"]:
        entry["status"] = "sequential"
    cell.deviation(None, "lanes-sequential", why)
    cell.state["deviations"][-1].update({"by": "build station", "lanes": len(record["lanes"]), "granted": granted, "cause": extra.get("cause")})
    save_shared(cell)
    telemetry(cell.root, "gate.evaluated", "build", lambda: {"gate": "build.lanes-open", "outcome": "refuse", "reason_code": "sequential",
                                                             "overridden_by_reason": False, "lanes": len(record["lanes"]), "granted": granted})
    print(json.dumps({"status": "SEQUENTIAL", "lanes": [], "why": why, "recorded": "A deviation for the reviewers, with this reason.",
                      "next": f"build.py next {cell.ticket_id}"}, indent=2))
    return 0


def cmd_hand_back(cell: Cell, args: argparse.Namespace) -> int:
    """A lane that cannot finish (it truly needs a file another lane owns, or anything else its builder or the driver says)
    hands its remaining tasks back to the cell. Nothing is lost and nothing is undone: the lane's finished tasks still land
    at the join, and its unfinished ones become pending in the cell, built one at a time after the join under the cell's
    gates, where every landed file is in reach. Recorded as a deviation with the reason. Only build.json is written, under
    the lanes' lock; from then on the lane's own commands refuse and say so."""
    cell.require_started()
    reason = " ".join((args.reason or "").split())
    if not reason:
        raise BuildError("--reason is required: say why this lane cannot finish (for example, the file of another lane it needs). It goes to the "
                         "reviewers.", code="no-reason")
    name = args.lane
    if lane_record(cell) is None:
        raise BuildError(f"{cell.ticket_id} is not built in lanes; there is no lane to hand back. Its tasks are built on the ticket's branch: "
                         f"build.py next {cell.ticket_id}", code="no-lanes")
    with lanes_lock(cell):
        record = lane_record(cell)
        if record is None:
            raise BuildError(f"{cell.ticket_id} is not built in lanes; there is no lane to hand back. Its tasks are built on the ticket's branch: "
                             f"build.py next {cell.ticket_id}", code="no-lanes")
        entry = lane_record_of(record, name)
        if not entry:
            raise BuildError(f"{cell.ticket_id} has no lane {name}. Its lanes: {', '.join(e['lane'] for e in record['lanes'])}.", code="unknown-lane")
        state = record.get("state")
        if state == "joined":
            raise BuildError(f"The lanes of {cell.ticket_id} are already joined, so every task left is built on the ticket's branch: build.py next {cell.ticket_id}",
                             code="already-joined")
        if state == "sequential":
            raise BuildError(f"The plan of {cell.ticket_id} is built one task at a time on the ticket's branch already; there is no lane to hand back. "
                             f"build.py next {cell.ticket_id}", code="no-lanes")
        if state != "open":
            raise BuildError(f"The lanes of {cell.ticket_id} are not open yet, so nothing has been built in lane {name}. To build the whole plan one "
                             f"task at a time on the ticket's branch instead, the line opens the lanes with a grant of one: build.py lanes-open {cell.ticket_id} "
                             "--holder <holder> --grant 1.", code="lanes-not-open")
        if entry.get("status") in ("handed-back", "joined", "set-aside"):
            raise BuildError(f"Lane {name} of {cell.ticket_id} was already handed back ({(entry.get('handed_back') or {}).get('reason')}). When every "
                             f"other lane is done: build.py join {cell.ticket_id}", code="already-handed-back")
        lane = Lane(cell, name)
        check_holder(cell, lane, args.holder)
        tasks = lane.state.get("tasks") or [{"id": task_id, "status": "pending"} for task_id in entry.get("tasks") or []]
        finished = [task["id"] for task in tasks if task.get("status") == "done"]
        unfinished = [task["id"] for task in tasks if task.get("status") != "done"]
        if not unfinished:
            raise BuildError(f"Lane {name} of {cell.ticket_id} is done: every one of its tasks is built, so nothing is left to hand back. When every "
                             f"lane is done: build.py join {cell.ticket_id}", code="lane-done")
        at = now()
        entry["status"] = "handed-back"
        entry["handed_back"] = {"at": at, "reason": reason, "holder": args.holder, "finished_then": finished, "unfinished_then": unfinished,
                                "suite_then": lane.state.get("suite")}  # the lane's own suite when it was handed back, as its last step left it
        cell.deviation(None, "lane-handed-back", f"Lane {name} handed its remaining tasks ({', '.join(unfinished)}) back to the ticket's builder, to be built one "
                       f"at a time after the join: {reason}" + (f". Its finished tasks ({', '.join(finished)}) land at the join." if finished else "."))
        cell.state["deviations"][-1].update({"lane": name, "tasks": unfinished, "finished": finished, "reason": reason, "holder": args.holder})
        refresh_waiting(cell, record)  # its place is free now: a lane that waits says so again
        save_shared(cell)
        ready = all(other.get("status") == "handed-back" or Lane(cell, other["lane"]).state.get("status") == "done" for other in record["lanes"])
    telemetry(cell.root, "gate.evaluated", "build", lambda: {"gate": "build.hand-back", "outcome": "pass", "reason_code": "lane-handed-back",
                                                             "overridden_by_reason": True, "lane": name})
    print(json.dumps({
        "status": "HANDED_BACK", "lane": name, "finished": finished, "handed_back": unfinished,
        "recorded": "A deviation for the reviewers, with the reason.",
        "next": (f"Every lane is done or handed back: build.py join {cell.ticket_id}. The handed-back tasks are then built on the ticket's branch: build.py next "
                 f"{cell.ticket_id}" if ready else
                 f"A lane builder stops here and reports. The other lanes carry on; when every lane is done or handed back: build.py join {cell.ticket_id}."),
    }, indent=2))
    return 0


# ---------------------------------------------------------------- the join (design 8)

def cmd_join(cell: Cell, args: argparse.Namespace) -> int:
    """Land every lane's commits on the ticket's branch, one per task in plan order, and run the whole suite on the result.
    The landing itself is landing.join_lanes (piece C2); this station turns the facts it returns into state, the report and
    the build.join gate event. Run again after any interruption: landing starts over or finishes what an earlier run did."""
    cell.require_started()
    landing = sibling("landing")
    with lanes_lock(cell):
        record = lane_record(cell)
        if record is None or record.get("state") != "open":
            state = (record or {}).get("state", "none")
            if state == "joined":
                raise BuildError(f"The lanes of {cell.ticket_id} are already joined. The build continues on the ticket's branch: build.py next {cell.ticket_id}",
                                 code="already-joined")
            raise BuildError(f"There are no open lanes to join for {cell.ticket_id} (lanes: {state}). The build continues on the ticket's branch: "
                             f"build.py next {cell.ticket_id}", code="lanes-not-open")
        views = {entry["lane"]: Lane(cell, entry["lane"]) for entry in record["lanes"]}
        handed_back = {entry["lane"] for entry in record["lanes"] if entry.get("status") == "handed-back"}
        unfinished = [name for name, lane in views.items() if lane.state.get("status") != "done" and name not in handed_back]
        if unfinished:
            raise BuildError(f"Not every lane is done ({', '.join(unfinished)} still open), so the lanes cannot be joined yet. The line starts "
                             f"a builder for each again: build.py lanes-open {cell.ticket_id} --holder <holder>. A lane that cannot finish is handed "
                             f"back to the ticket's builder instead: build.py hand-back {cell.ticket_id} --lane <L> --reason \"<why>\".", code="lanes-not-done")
        edited = [name for name in git(cell.work, "diff", "--name-only", "HEAD").stdout.splitlines() if name.strip() and not is_byproduct(name)]
        if edited:
            raise BuildError(f"The ticket's own checkout has uncommitted changes to tracked files ({', '.join(edited[:5])}), so the ticket's branch "
                             "cannot be moved to the landed work. Nothing was landed, and every lane's work is kept. A person either commits them "
                             f"on {cell.info.get('branch') or 'its branch'} in {cell.work} (the join then lands the lanes on top of that commit, "
                             "and sets aside any lane that changed the same file) or " + set_aside_hint(cell.work, cell.ticket_id, "before the join")
                             + f"; then run build.py join {cell.ticket_id} again.", code="cell-dirty")
        # The join starts here: every lane is done or handed back. The moment is recorded first, then said (design 13.2), so a reader can tell
        # a join under way from one that is stuck. join_running names the process doing it; it is removed when the join has its result.
        started_at = now()
        record["join_started_at"] = started_at
        record["join_running"] = {"since": started_at, "pid": os.getpid(), "host": platform.node()}
        save_shared(cell)
        telemetry(cell.root, "gate.evaluated", "build", lambda: {"gate": "build.join", "outcome": "pass", "reason_code": "join-started",
                                                                 "overridden_by_reason": False, "lanes": len(views)})
        stray_saved: List[Dict[str, Any]] = []
        try:
            for name, lane in views.items():
                stray = changed_files(lane) if lane.work.is_dir() else []
                if stray:
                    stray_saved.append(set_aside_lane_files(cell, landing, name, lane, stray))
        except BuildError as exc:
            return join_refused(cell, record, {"status": "REFUSED", "refused": {"code": exc.code, "reason": str(exc)}, "left": []})
        own = {t["id"]: t for lane in views.values() for t in lane.state.get("tasks") or []}
        # Every task of the lanes part, in plan order. A handed-back lane's unfinished task lands nothing (no commit): it is built
        # in the cell after the join. Its lane stays in the order, so a lane with nothing finished is still joined as a lane.
        tasks = [{"task": task["id"], "lane": lane_of(cell, task["id"]),
                  "lane_commit": (own.get(task["id"]) or {}).get("commit") if (own.get(task["id"]) or {}).get("status") == "done" else None}
                 for task in cell.state["tasks"] if lane_of(cell, task["id"])]
        join_repo = cell.root / "lanes" / "join" / "repo"
        join_repo.parent.mkdir(parents=True, exist_ok=True)

        def run_suite(folder: Path) -> Dict[str, Any]:
            # The join's worktree is set up before its suite (run_tests). A setup that fails, or a command that cannot run, stops
            # the join as landing stops it: nothing landed, the join's worktree removed, every lane kept.
            try:
                ran = run_suite_to_pass(cell if Path(folder) == Path(cell.work) else Checkout(cell, Path(folder)), "join")
            except BuildError as exc:
                raise landing.LandingError(str(exc), code=exc.code)
            if ran["exit_code"] == 124:  # stopped by the time limit: no test failed, so it is no interaction of the lanes
                raise landing.LandingError(limit_words(cell, ran, f"run build.py join {cell.ticket_id} again"), code=LIMIT_CODE)
            return ran

        result = landing.join_lanes(
            cell.git_home, cell.work, join_repo, f"mach-lane/{cell.ticket_id}/join", str(record.get("fork") or ""), tasks,
            {name: list(lane.state.get("test_files") or []) for name, lane in views.items()}, run_suite,
            lane_folders={name: lane.work for name, lane in views.items()},
            lane_branches={entry["lane"]: entry.get("branch") or f"mach-lane/{cell.ticket_id}/{entry['lane']}" for entry in record["lanes"]},
            move_on_red=True, keep_ref=lambda name: set_aside_ref(cell, name))
        if result.get("status") == "REFUSED":
            return join_refused(cell, record, result, stray_saved)
        return join_record(cell, record, views, result, started_at, stray_saved)


def set_aside_lane_files(cell: Cell, landing: Any, name: str, lane: "Lane", stray: List[str]) -> Dict[str, Any]:
    """A lane's uncommitted files that no task holds, saved by the station itself at the join and kept under a ref, never landed: the join lands
    only what the lane's tasks committed. Recorded as a deviation with the ref and the exact command that brings a file back."""
    prefix = f"refs/mach/lane-files/{cell.ticket_id}/{name}"
    taken = git(lane.work, "for-each-ref", "--format=%(refname)", prefix + "/").stdout.split()
    ref = f"{prefix}/{len(taken) + 1}"
    try:
        saved = landing.set_aside_files(lane.work, stray, ref, f"Uncommitted files in lane {name}, set aside at the join [{cell.ticket_id}]")
    except landing.LandingError as exc:
        raise BuildError(f"Lane {name} has uncommitted files no task holds ({', '.join(stray[:5])}), and the station could not save them, so the "
                         f"join did not go on and nothing was changed: {exc}. Run build.py join {cell.ticket_id} again; if it fails the same way, "
                         "the Git error is in the lane's checkout at " + str(lane.work) + ".", code="lane-files-not-saved")
    where = f'git -C "{cell.work}"'
    item = {"lane": name, "ref": saved["ref"], "commit": saved["commit"], "paths": saved["paths"],
            "bring_back": f"{where} checkout {saved['ref']} -- <path>", "see": f"{where} show --stat {saved['ref']}"}
    cell.deviation(None, "lane-files-set-aside",
                   f"Lane {name} had uncommitted files that no task held ({', '.join(saved['paths'][:10])}"
                   + (f" and {len(saved['paths']) - 10} more" if len(saved["paths"]) > 10 else "") + "). The station saved them under "
                   f"{saved['ref']} (commit {saved['commit'][:10]}) and the join went on without them: they are not part of what landed. "
                   f"To bring one back in the ticket's checkout: {item['bring_back']}.")
    cell.state["deviations"][-1].update({**item, "by": "build station"})
    return item


def join_refused(cell: Cell, record: Dict[str, Any], result: Dict[str, Any], stray_saved: Optional[List[Dict[str, Any]]] = None) -> int:
    refused = result.get("refused") or {}
    code = str(refused.get("code") or "landing-failed")
    record.setdefault("join_refusals", []).append({"at": now(), "reason": code, "why": refused.get("reason"), "commit": refused.get("commit"),
                                                   "left": result.get("left") or []})
    record.pop("join_running", None)
    save_shared(cell)
    telemetry(cell.root, "gate.evaluated", "build", lambda: {"gate": "build.join", "outcome": "refuse", "reason_code": code, "overridden_by_reason": False})
    print(json.dumps({"status": "REFUSED", "landed": 0, "set_aside": [], "suite": result.get("suite"), "refused": refused, "left": result.get("left") or [],
                      "files_set_aside": stray_saved or [],
                      "next": f"Nothing was landed: the ticket's branch is where it was, and every lane and its work is kept. Put right what the "
                              f"reason names, then run build.py join {cell.ticket_id} again; the join starts over from the fork point."}, indent=2))
    return 1


def join_record(cell: Cell, record: Dict[str, Any], views: Dict[str, "Lane"], result: Dict[str, Any], started_at: str,
                stray_saved: Optional[List[Dict[str, Any]]] = None) -> int:
    """Design 8.1 step 5, from what landing returned: the tasks take their landed commits (keeping the lane commit), lane
    deviations are copied in with their lane, plan.md is ticked, the lanes are joined. A set-aside lane's tasks are pending
    again, to be built in the cell one at a time; on a joined suite that fails, J-T01 is added (design 8.2, 8.3)."""
    aside = {item["lane"]: item for item in result.get("set_aside") or []}
    landed = {item["task"]: item for item in result.get("landed") or []}
    own = {t["id"]: t for lane in views.values() for t in lane.state.get("tasks") or []}
    test_files = set(cell.state.get("test_files") or [])
    handed: Dict[str, List[str]] = {}
    for task in cell.state["tasks"]:
        name = lane_of(cell, task["id"])
        if name is None:
            continue
        if name in aside:
            task.update({"lane": name, "set_aside": True})
            continue
        built = own.get(task["id"]) or {}
        if lane_record_of(record, name).get("status") == "handed-back" and built.get("status") != "done":
            # Handed back unfinished: built in the cell after the join, one at a time, under the cell's gates.
            task.update({"lane": name, "handed_back": True, "status": "pending"})
            handed.setdefault(name, []).append(task["id"])
            continue
        task.update({key: value for key, value in built.items() if key != "commit"})
        task["lane"] = name
        if built.get("commit"):
            task["lane_commit"] = built["commit"]
            task["commit"] = (landed.get(task["id"]) or {}).get("commit")
        else:
            task["commit"] = None
        cell.tick(task["id"])
    for entry in record["lanes"]:
        name = entry["lane"]
        state = views[name].state
        if name not in aside:
            for item in state.get("deviations") or []:
                cell.state.setdefault("deviations", []).append({**item, "lane": name})
            test_files |= set(state.get("test_files") or [])
        runs = [t.get("test_run", {}).get("seconds") for t in state.get("tasks") or [] if isinstance(t.get("test_run"), dict)]
        status = "set-aside" if name in aside else "handed-back" if entry.get("status") == "handed-back" else "joined"
        entry.update({"status": status, "handed_at": state.get("handed_at"), "opened_at": state.get("opened_at"),
                      "started_at": state.get("started_at"), "finished_at": state.get("finished_at"), "worktree_seconds": state.get("worktree_seconds"),
                      "test_seconds": round(sum(r for r in runs if isinstance(r, (int, float))), 1),
                      "files_changed": sorted({f for t in state.get("tasks") or [] for f in t.get("files_changed") or []}),
                      "commits": [{"task": t["id"], "lane_commit": t.get("commit"), "files": t.get("files_changed") or []} for t in state.get("tasks") or []]})
    for name, item in aside.items():
        because = item.get("because") or []
        words = "; ".join(dict.fromkeys(aside_words(b) for b in because)) or "it could not land as it was"
        commits = list(item.get("lane_commits") or [])
        if item.get("kept_as"):
            kept = (f"Nothing is lost: its work is kept under {item['kept_as']} (at {str(item.get('tip'))[:10]}); "
                    + bring_back_words(cell, item["kept_as"], commits or [item.get("tip")]) + ".")
            item["bring_back"] = f'git -C "{cell.work}" cherry-pick <commit>'
        elif item.get("tip"):
            kept = f"Nothing is lost: its branch {lane_record_of(record, name).get('branch')} is kept as it is, at {str(item.get('tip'))[:10]}."
        else:
            kept = "It had no commits to keep."
        cell.deviation(None, "lane-set-aside", f"Lane {name} was set aside: {words}. Its tasks ({', '.join(item.get('tasks') or [])}) are built "
                       f"again on the ticket's branch, one at a time, on top of what landed, where every gate sees it. {kept}")
        cell.state["deviations"][-1].update({"lane": name, "because": because, "kept_as": item.get("kept_as"), "tip": item.get("tip"),
                                             "lane_commits": commits, "by": "build station"})
    moved = result.get("moved_branch") if isinstance(result.get("moved_branch"), dict) else None
    if moved:
        hit = sorted(name for name, item in aside.items() if any(b.get("why") == "branch-moved" for b in item.get("because") or []))
        shas = list(moved.get("commits") or [])
        cell.deviation(None, "lanes-landed-on-moved-branch",
                       f"The ticket's branch moved while the lanes were open: {len(shas)} commit(s) were made on it ({', '.join(s[:10] for s in shas[:10])}"
                       + (f" and {len(shas) - 10} more" if len(shas) > 10 else "") + "), changing "
                       + (", ".join(list(moved.get("files") or [])[:10]) or "no file") + ". They are kept as they are, and the lanes landed on top "
                       "of them, on " + str(moved.get("to"))[:10] + "; the whole suite ran on the result."
                       + (f" Lane(s) {', '.join(hit)} changed a file those commits changed, so they were set aside and their tasks are built "
                          "again on the ticket's branch, on top of those commits." if hit else " No lane changed a file those commits changed."))
        cell.state["deviations"][-1].update({"commits": shas, "files": list(moved.get("files") or []), "from": moved.get("from"),
                                             "to": moved.get("to"), "lanes_set_aside": hit, "by": "build station"})
    for name, ids in handed.items():
        entry = lane_record_of(record, name)
        entry.setdefault("handed_back", {})["built_in_cell"] = ids
        cell.deviation(None, "lane-handed-back-joined", f"Lane {name} was handed back: its finished tasks landed at the join, and "
                       f"{', '.join(ids)} are built on the ticket's branch, one at a time, after it.")
        cell.state["deviations"][-1].update({"lane": name, "tasks": ids, "by": "build station"})
    cell.state["test_files"] = sorted(test_files)
    fold_lane_test_time(cell, views)
    suite = dict(result.get("suite") or {})
    interaction = result.get("interaction")
    if result.get("status") == "JOINED":
        cell.state["suite"] = "green"
    else:
        cell.state["suite"] = "red"
        named = interaction.get("lanes_named") or [] if isinstance(interaction, dict) else []
        involved = [item.get("lane") for item in named] or list((interaction or {}).get("lanes") or [])
        files = list((interaction or {}).get("fix_files") or [])
        add_join_task(cell, record, files)
        failing = list((interaction or {}).get("failing") or [])
        waiting = [task_id for ids in handed.values() for task_id in ids]
        landed_lanes = [entry["lane"] for entry in record["lanes"] if entry["lane"] not in aside]
        alone = lanes_passed_alone(views, record, landed_lanes)
        opening = ("Every landed lane's own suite was passing at its end, but the whole suite fails on the joined result" if alone and not waiting
                   else "The lanes' finished work landed, but the whole suite fails on the joined result")
        cell.deviation(JOIN_TASK, "lanes-interaction", opening
                       + (f": {', '.join(failing[:10])}" if failing else "") + f". Lanes involved: {', '.join(involved) or 'not named by the output'}. "
                       + (f"Tasks handed back to the ticket's builder ({', '.join(waiting)}) come before {JOIN_TASK} and may be what is missing; if {JOIN_TASK} has "
                          f"nothing left to change when it is reached, complete it with build.py green {cell.ticket_id} {JOIN_TASK} --already-done "
                          "\"<which task made the suite pass>\". " if waiting else "")
                       + f"{JOIN_TASK} makes them pass together; every test is committed and frozen.")
        cell.state["deviations"][-1].update({"failing": failing, "lanes": involved, "lanes_named": named, "lanes_passed_alone": alone,
                                             "output_tail": str((interaction or {}).get("output_tail") or ""), "by": "build station"})
    record["join"] = {"state": "joined", "started_at": started_at, "finished_at": now(), "status": result.get("status"), "fork": result.get("fork"),
                      "base": result.get("base"), "moved_branch": result.get("moved_branch"),
                      "tip": result.get("tip"), "branch_moved": result.get("branch_moved"), "resumed": result.get("resumed"),
                      "order": [item["task"] for item in result.get("landed") or []], "landed": result.get("landed") or [],
                      "tasks_without_commit": [t for t in result.get("tasks_without_commit") or [] if t not in {i for ids in handed.values() for i in ids}],
                      "set_aside": result.get("set_aside") or [], "handed_back": handed,
                      "suite": suite, "interaction": interaction, "removed": result.get("removed") or [], "left": result.get("left") or [],
                      "seconds": result.get("seconds") or {},
                      "landing_seconds": (result.get("seconds") or {}).get("land")}
    if stray_saved:
        record["join"]["files_set_aside"] = [{key: item[key] for key in ("lane", "ref", "commit", "paths")} for item in stray_saved]
    record["state"] = "joined"
    if "waiting" in record:
        record["waiting"] = None  # joined: no lane waits
    record.pop("join_running", None)
    save_shared(cell)
    for name, item in aside.items():
        telemetry(cell.root, "gate.evaluated", "build", lambda name=name, item=item: {
            "gate": "build.join", "outcome": "refuse", "reason_code": "lane-set-aside", "overridden_by_reason": False, "lane": name,
            "why": ((item.get("because") or [{}])[0]).get("why")})
    if moved:
        telemetry(cell.root, "gate.evaluated", "build", lambda: {"gate": "build.join", "outcome": "pass", "reason_code": "landed-on-moved-branch",
                                                                 "overridden_by_reason": False, "commits": len(moved.get("commits") or [])})
    passed = result.get("status") == "JOINED"
    telemetry(cell.root, "gate.evaluated", "build", lambda: {"gate": "build.join", "outcome": "pass" if passed else "refuse",
                                                             "reason_code": None if passed else "lanes-interaction", "overridden_by_reason": False,
                                                             "landed": len(result.get("landed") or []), "set_aside": len(aside)})
    following = cell.next_task()
    print(json.dumps({
        "status": "JOINED" if passed else "INTERACTION", "landed": len(result.get("landed") or []),
        "set_aside": [{"lane": name, "tasks": item.get("tasks"), "because": item.get("because"),
                       **({"kept_as": item["kept_as"], "lane_commits": item.get("lane_commits") or [], "tip": item.get("tip"),
                           "bring_back": item.get("bring_back")} if item.get("kept_as") else {})} for name, item in aside.items()],
        **({"moved_branch": moved} if moved else {}),
        "handed_back": [{"lane": name, "tasks": ids} for name, ids in handed.items()],
        "suite": {key: suite.get(key) for key in ("passed", "exit_code", "seconds", "command", "ran_on")},
        "interaction": ({"failing": (interaction or {}).get("failing"), "lanes_named": (interaction or {}).get("lanes_named"), "task": JOIN_TASK,
                         "files": (interaction or {}).get("fix_files"), "output_tail": str((interaction or {}).get("output_tail") or "")}
                        if not passed else None),
        "left": result.get("left") or [],
        "files_set_aside": stray_saved or [],
        "next": (f"The ticket's build continues on its branch: build.py next {cell.ticket_id}" if following else f"build.py finish {cell.ticket_id}"),
    }, indent=2))
    return 0


def aside_words(because: Dict[str, Any]) -> str:
    """Why a lane was set aside, in words, from one of landing's reasons."""
    why, other, name = because.get("why"), because.get("other"), because.get("file")
    if why == "same-file":
        return f"it and lane {other} both changed {name}, so the plan's claim that they are independent was false"
    if why == "frozen-test":
        return f"it and lane {other} both touched {name}, a test file one of them holds, so the plan's claim that they are independent was false"
    if why == "case-clash":
        return f"its file {name} and a file of lane {other} differ only by letter case, which one checkout cannot hold"
    if why == "file-folder":
        return f"{name} is a file in one of it and lane {other} and a folder in the other, which one checkout cannot hold"
    if why == "branch-moved":
        commits = because.get("commits") or []
        return (f"a commit made on the ticket's branch while the lanes were open ({', '.join(str(c)[:10] for c in commits[:5])}) also changed "
                f"{name}, and that commit is kept")
    if why == "did-not-apply":
        return f"its commit {str(because.get('commit'))[:10]} did not apply on the landed work as exactly itself"
    if why == "unrecorded-commits":
        return f"its branch held commits no task recorded ({', '.join(str(c)[:10] for c in (because.get('commits') or [])[:5])})"
    if why == "lane-history":
        return f"its recorded commits were not one chain from the fork point ({because.get('detail')})"
    return str(because.get("detail") or why or "it could not land as it was")


def lanes_passed_alone(views: Dict[str, "Lane"], record: Dict[str, Any], landed_lanes: Sequence[str]) -> Optional[bool]:
    """Whether each landed lane's own suite was recorded passing at its end (lane.json final_suite, or the suite when it was handed
    back): True when every one was, False when one was not, None when that was not recorded for every lane."""
    states = []
    for name in landed_lanes:
        entry = lane_record_of(record, name)
        own = views[name].state if name in views else {}
        state = (entry.get("handed_back") or {}).get("suite_then") if entry.get("status") == "handed-back" else own.get("final_suite")
        states.append(state)
    if any(state is None for state in states):
        return None
    return all(state == "green" for state in states)


def add_join_task(cell: Cell, record: Dict[str, Any], files: List[str]) -> None:
    """J-T01 [impl], after the last task of the lanes part and before the tasks after the lanes (design 8.3)."""
    if any(task["id"] == JOIN_TASK for task in cell.state["tasks"]):
        return
    lane_ids = {task_id for entry in record["lanes"] for task_id in entry.get("tasks") or []}
    last = max((index for index, task in enumerate(cell.state["tasks"]) if task["id"] in lane_ids), default=len(cell.state["tasks"]) - 1)
    text = "Make the lanes pass together" + (" — " + ", ".join(f"`{name}`" for name in files) if files else "")
    cell.state["tasks"].insert(last + 1, {"id": JOIN_TASK, "kind": "impl", "text": text, "ids": [], "files": files, "status": "pending", "added_by": "join"})
    plan = cell.root / "plan.md"
    if plan.is_file():
        lines = plan.read_text(encoding="utf-8").split("\n")
        previous = cell.state["tasks"][last]["id"]
        at = next((index for index, line in enumerate(lines) if TASK_RE.match(line) and TASK_RE.match(line).group(2) == previous), None)
        line = f"- [ ] {JOIN_TASK} [impl] {text}"
        if at is None:
            lines.append(line)
        else:
            lines.insert(at + 1, line)
        plan.write_text("\n".join(lines), encoding="utf-8")


def joined_suite_run(cell: Cell) -> Optional[Dict[str, Any]]:
    """The join's whole-suite run, when it ran on exactly the code that is the tip now and passed."""
    record = joined_lanes(cell)
    suite = ((record or {}).get("join") or {}).get("suite") or {}
    if not suite.get("passed") or suite.get("command") != cell.state.get("test_cmd") or cell.state.get("suite") != "green":
        return None
    if suite.get("ran_on") != git(cell.work, "rev-parse", "HEAD").stdout.strip():
        return None
    return {"command": suite["command"], "exit_code": 0, "passed": True, "seconds": 0.0, "output_tail": "", "output": "",
            "scope": "whole suite", "reused_from": "join", "reused_run_seconds": suite.get("seconds"),
            "note": "Not run again: the whole suite passed on exactly this code when the lanes were joined."}


def lanes_timing(record: Dict[str, Any]) -> Dict[str, Any]:
    """design 13.1: the lanes part's wall time against the sum of its lanes' times, and the fixed costs, each measured."""
    per_lane = []
    for entry in record["lanes"]:
        start = entry.get("started_at") or entry.get("handed_at")
        per_lane.append({"lane": entry["lane"], "status": entry.get("status"), "started_at": start, "finished_at": entry.get("finished_at"),
                         "elapsed_seconds": seconds_between(start, entry.get("finished_at")) if start and entry.get("finished_at") else None,
                         "test_seconds": entry.get("test_seconds"), "worktree_seconds": entry.get("worktree_seconds")})
    ends = [item["finished_at"] for item in per_lane if item["finished_at"]]
    wall = seconds_between(record.get("opened_at"), max(ends)) if record.get("opened_at") and ends else None
    summed = round(sum(item["elapsed_seconds"] for item in per_lane if isinstance(item["elapsed_seconds"], (int, float))), 1)
    join = record.get("join") or {}
    return {"wall_seconds": wall, "summed_lane_seconds": summed, "ratio": round(summed / wall, 2) if wall else None,
            "worktree_seconds": round(sum(item["worktree_seconds"] or 0 for item in per_lane), 1),
            "landing_seconds": join.get("landing_seconds"), "joined_suite_seconds": (join.get("suite") or {}).get("seconds"),
            "lanes": per_lane,
            "note": "Wall time is from opening the lanes to the last lane done; the summed time adds each lane's own time, first to last "
                    "station call. The summed time is not what a build one task at a time would have taken, which was not run (it would "
                    "have read the ground once and run its tests alone). The measured facts are this ratio for the lanes part and the "
                    "build's elapsed time; nothing is claimed beyond them."}


def report_lanes(cell: Cell, report: Dict[str, Any]) -> None:
    """design 13.1: only when lanes were planned. Each task built in a lane gains its lane, lane commit and the commit its
    tests ran on; the report gains the lane plan, each lane, and the join."""
    record = lane_record(cell) or {}
    if record.get("state") != "joined":
        report["lanes"] = {"state": record.get("state"), "setting": record.get("setting"), "why": record.get("why"),
                           "note": "Lanes were planned but did not run: the plan was built one task at a time on the ticket's branch."}
        return
    by_id = {t["id"]: t for t in cell.state["tasks"]}
    for item in report["tasks"]:
        task = by_id.get(item["id"]) or {}
        if task.get("lane"):
            item.update({"lane": task.get("lane"), "lane_commit": task.get("lane_commit"), "ran_on": task.get("ran_on"),
                         "set_aside": bool(task.get("set_aside")), "handed_back": bool(task.get("handed_back"))})
    join = dict(record.get("join") or {})
    report["lanes"] = {
        "state": "joined", "setting": record.get("setting"), "granted": [batch.get("granted") for batch in record.get("batches") or []],
        "fork": record.get("fork"), "opened_at": record.get("opened_at"), "batches": record.get("batches") or [],
        "plan": {"before": record["plan"].get("before"), "after": record["plan"].get("after"), "joined_because": record["plan"].get("joined_because"),
                 "lanes": [{"lane": e["lane"], "tasks": e["tasks"], "files": e["files"]} for e in record["lanes"]]},
        "lanes": [{key: entry.get(key) for key in ("lane", "branch", "status", "tasks", "handed_at", "started_at", "finished_at", "test_seconds",
                                                   "worktree_seconds", "files_changed", "commits", "handed_back") if key in entry or key != "handed_back"}
                  for entry in record["lanes"]],
        "join": join,
        "reds": [{"task": t["id"], "lane": t.get("lane"), "seen_failing_on": t.get("ran_on"), "first_run": t.get("first_run")}
                 for t in cell.state["tasks"] if t.get("kind") == "test" and t.get("lane") and not t.get("set_aside") and not t.get("handed_back")],
        "note": "Each lane's tests ran in its own worktree: the fork point plus that lane's earlier tasks. Each red was seen on the lane commit "
                "named. The joined tip was run as a whole at the join; the commits between the fork point and the tip, landed in plan order "
                "across lanes, were never run as such.",
    }


def build_parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(description="MACH build station gates.")
    parser.add_argument("--project", type=Path, help="project root (default: nearest folder with .factory/ or .git)")
    sub = parser.add_subparsers(dest="command", required=True)

    p = sub.add_parser("start", help="check the gates, read the plan, record the baseline")
    p.add_argument("ticket_id")
    p.add_argument("--test-cmd", help="the test command, if the project has none configured yet")
    p.add_argument("--lint-cmd")
    p.add_argument("--format-cmd", help="the format command; with {files} in it, it is run on exactly the files in question")
    p.add_argument("--no-baseline", metavar="WHY", help="start without a passing baseline, for a project with no test suite yet; recorded for review")
    p.add_argument("--setup-cmd", help="the command that installs what the tests need, run in the ticket's checkout before the baseline "
                   "(default: build.commands.setup in .factory/config.json)")
    p.set_defaults(func=cmd_start)

    for name, func, text in (("red", cmd_red, "complete a [test] task: the suite must fail"), ("green", cmd_green, "complete an [impl] task: the suite must pass"),
                             ("done", cmd_done, "complete a [contract], [refactor] or [docs] task")):
        p = sub.add_parser(name, help=text)
        p.add_argument("ticket_id")
        p.add_argument("task")
        p.add_argument("--allow-extra", metavar="WHY", help="accept changes to files the plan did not give this task; recorded for review")
        p.add_argument("--amend-test", metavar="WHY", help="accept a change to an already committed test; recorded for review")
        p.add_argument("--not-a-secret", metavar="WHY", help="accept what the secrets gate found because it is not a secret (never for a real credential); "
                       "recorded for review with the places, never the value")
        if name == "red":
            p.add_argument("--covered", metavar="WHY", help="accept a test that passes on its first run because earlier work satisfies it; recorded for review")
            p.add_argument("--unrelated-failure", metavar="WHY", help="accept a red whose output does not name the new test; recorded for review")
            p.add_argument("--written-early", metavar="WHY", help="complete a test task whose test an earlier task already committed; recorded for review")
        if name == "green":
            p.add_argument("--already-done", metavar="WHY", help="complete an [impl] task an earlier task already implemented: no change, committed tests "
                           "name its IDs, suite green; recorded for review")
        p.add_argument("--holder", metavar="H", help="in a lane: the holder the lane was handed to (the lane prompt names it); refused once another holder has taken the lane over")
        p.set_defaults(func=func)

    p = sub.add_parser("try", help="run the open task's changed test files (or the ticket's tests) alone, to see where the work stands; "
                       "records nothing, judges nothing, never runs the whole suite")
    p.add_argument("ticket_id")
    p.add_argument("task", nargs="?", help="the task (default: the next one)")
    p.add_argument("--lane", metavar="L", help="in this lane's worktree")
    p.add_argument("--holder", metavar="H", help="in a lane: the holder the lane was handed to")
    p.set_defaults(func=cmd_try)

    p = sub.add_parser("add-task", help="add a task during a revision round")
    p.add_argument("ticket_id")
    p.add_argument("--kind", choices=KINDS, required=True)
    p.add_argument("--text", required=True)
    p.add_argument("--file", action="append", default=[], help="a file the task may change (repeatable)")
    p.set_defaults(func=cmd_add_task)

    p = sub.add_parser("edit-task", help="rewrite a revision task no step has been taken on yet: its text and, when given, its files")
    p.add_argument("ticket_id")
    p.add_argument("task")
    p.add_argument("--text", required=True)
    p.add_argument("--file", action="append", default=[], help="a file the task may change (repeatable); when none is given the task keeps its files")
    p.set_defaults(func=cmd_edit_task)

    p = sub.add_parser("revise", help="start a revision round after a rejected review")
    p.add_argument("ticket_id")
    p.add_argument("--findings", help="file holding the reviewers' findings; copied into the ticket's folder")
    p.set_defaults(func=cmd_revise)

    p = sub.add_parser("carry-on", help="a person carries a stopped ticket on: one more round on the same branch, with the findings and their guidance")
    p.add_argument("ticket_id")
    p.add_argument("--by", required=True, help="the person who carries it on")
    p.add_argument("--via", choices=sorted(SET_BY_VIA), default="terminal", help="where the person decided: in conversation (default) or in the Factory Floor")
    p.add_argument("--guidance", help="what the builder should do differently, in the person's words (optional; kept in the ticket's folder as their words)")
    p.set_defaults(func=cmd_carry_on)

    for name, func, text in (("next", cmd_next, "show the next task and the spec text it must satisfy"), ("finish", cmd_finish, "final gate; writes build-report.json"),
                             ("status", cmd_status, "show progress"), ("lanes", cmd_lanes, "the lane plan and each lane's status; reads only"),
                             ("join", cmd_join, "land every lane's commits on the ticket's branch and run the whole suite on the result")):
        p = sub.add_parser(name, help=text)
        p.add_argument("ticket_id")
        if name == "next":
            p.add_argument("--lane", metavar="L", help="the next task of this lane, in the lane's own worktree")
            p.add_argument("--holder", metavar="H", help="in a lane: the holder the lane was handed to (the lane prompt names it); refused once another holder has taken the lane over")
        if name == "finish":
            p.add_argument("--entry-points", metavar="FILE", type=Path,
                           help="a short note for the verifier: routes, commands, screens, how to sign in, test accounts (synthetic only); kept in the ticket's folder")
        p.set_defaults(func=func)

    p = sub.add_parser("update", help="bring main into the ticket's branch now, between tasks (as build.py next does on its own); refused while a "
                       "task's changes are uncommitted, the suite is red or the lanes are open")
    p.add_argument("ticket_id")
    p.set_defaults(func=cmd_update)

    p = sub.add_parser("resolve-main", help="the builder resolves a conflict with the main branch: start (or resume) the merge and leave the "
                       "conflict in place; --done checks, tests and commits it; --abort backs it out exactly. Uses no round")
    p.add_argument("ticket_id")
    how = p.add_mutually_exclusive_group()
    how.add_argument("--done", action="store_true", help="finish: no unresolved file or conflict marker, the spec unchanged, no file outside "
                     "what the two sides changed, the tests passing; then commit the merge")
    how.add_argument("--abort", action="store_true", help="back the merge out and leave the branch exactly as it was")
    how.add_argument("--cannot", metavar="WHY", help="it cannot be resolved without changing what the spec asks: back out and stop for a person, with why")
    how.add_argument("--again", action="store_true", help="a person lets the builder try again after it stopped (with --by, optional --guidance)")
    how.add_argument("--person-resolved", action="store_true", help="a person says they resolved it themself: checked, then recorded as theirs")
    p.add_argument("--by", help="with --again or --person-resolved: the person's name")
    p.add_argument("--via", choices=sorted(SET_BY_VIA), default="terminal", help="with --again or --person-resolved: where the person decided")
    p.add_argument("--guidance", help="with --again: what the builder should do differently, in the person's words (kept as their words)")
    p.set_defaults(func=cmd_resolve_main)

    p = sub.add_parser("set-commands", help="give a build in progress its test or lint command, or change it; recorded for review, nothing undone")
    p.add_argument("ticket_id")
    p.add_argument("--test-cmd", help="the test command the build runs from now on (free text)")
    p.add_argument("--lint-cmd", help="the lint command every green step and the finish run from now on (free text)")
    p.add_argument("--format-cmd", help="the format command build.py format and the format check run from now on; {files} is replaced by the files in question")
    p.add_argument("--reason", required=True, metavar="WHY", help="why: where the command comes from, or why the one recorded is wrong; recorded for review")
    p.add_argument("--by", help="the person who gave the command, when a person did (recorded with it)")
    p.add_argument("--via", choices=sorted(SET_BY_VIA), default="terminal", help="with --by: where the person decided, in conversation (default) or in the Factory Floor")
    p.add_argument("--setup-cmd", help="the command that installs what the tests need in a ticket's checkout; run at once (also when unchanged, "
                   "which runs it again) and again whenever a checkout's dependency files change")
    p.set_defaults(func=cmd_set_commands_with_setup)

    p = sub.add_parser("lint", help="run the recorded lint command and the format check in the ticket's checkout; changes nothing")
    p.add_argument("ticket_id")
    p.add_argument("--lane", metavar="L", help="run them in this lane's worktree")
    p.add_argument("--holder", metavar="H", help="in a lane: the holder the lane was handed to")
    p.set_defaults(func=cmd_lint)

    p = sub.add_parser("format", help="run the recorded format command on the open task's changed files; leaves the result uncommitted")
    p.add_argument("ticket_id")
    p.add_argument("task")
    p.add_argument("--holder", metavar="H", help="in a lane: the holder the lane was handed to")
    p.set_defaults(func=cmd_format)

    p = sub.add_parser("remove", help="delete files in the ticket's checkout as part of the open task; the task's own step commits the removal")
    p.add_argument("ticket_id")
    p.add_argument("task")
    p.add_argument("file", nargs="+")
    p.add_argument("--holder", metavar="H", help="in a lane: the holder the lane was handed to")
    p.set_defaults(func=cmd_remove)

    p = sub.add_parser("install", help="install, in the open task, exactly the packages the plan declares for it, each at its pinned version; "
                       "the manifest and lockfile stay uncommitted for the task's step")
    p.add_argument("ticket_id")
    p.add_argument("task")
    p.add_argument("package", nargs="*", help="only these of the task's declared packages (default: all of them)")
    p.add_argument("--manager", choices=("pnpm", "yarn", "bun", "npm", "uv", "poetry", "pip", "go", "cargo"),
                   help="the package manager, when the folder holds the manifests of more than one and the plan's line names none")
    p.add_argument("--holder", metavar="H", help="in a lane: the holder the lane was handed to")
    p.set_defaults(func=cmd_install)

    p = sub.add_parser("hand-back", help="a lane that cannot finish hands its remaining tasks back to the ticket's builder, built one at a time after the join")
    p.add_argument("ticket_id")
    p.add_argument("--lane", required=True, metavar="L")
    p.add_argument("--reason", required=True, metavar="WHY", help="why the lane cannot finish; recorded for review")
    p.add_argument("--holder", metavar="H", help="in a lane: the holder the lane was handed to (the lane prompt names it); refused once another holder has taken the lane over")
    p.set_defaults(func=cmd_hand_back)

    p = sub.add_parser("lanes-open", help="make the lanes' worktrees and say which lanes to start now")
    p.add_argument("ticket_id")
    p.add_argument("--holder", required=True, help="the driver's holder token (the ticket's claim); a lane is handed only to the holder that opened it")
    p.add_argument("--grant", type=int, help="at most this many lanes at once (the line's count of free places)")
    p.add_argument("--take-over", action="store_true", help="hand over lanes another holder still holds (a person's decision)")
    p.add_argument("--carry-on-from", action="append", metavar="H", help="a holder whose run is known to have ended (an earlier supervised "
                   "execution of this ticket): its lanes are handed to --holder at once, each from where it stopped (repeatable)")
    p.set_defaults(func=cmd_lanes_open)
    return parser


def project_folder(given: Optional[Path]) -> Path:
    """The project's folder: the one named with --project, or found from where this was run. A folder that does not exist (a
    ticket's checkout that was removed, a mistyped path) is said in plain words, never met later as an operating-system error."""
    try:
        project = given.resolve() if given else find_project(Path.cwd())
    except OSError:
        print("error: the folder this was run from no longer exists (it may be a ticket's checkout that was removed when the ticket was "
              "cleaned up). Change to the project's own folder and run it again.", file=sys.stderr)
        raise SystemExit(2)
    if not project.is_dir():
        slug = given is not None and re.fullmatch(r"[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+", str(given)) is not None
        print(f"error: {project} is not a folder that exists, so MACH cannot work there"
              + (f". --project takes the project's folder on this computer, and '{given}' reads like a repository's name: leave --project "
                 "out to use the folder you are in." if slug else
                 " (it may be a ticket's checkout that was removed when the ticket was cleaned up). Run this from the project's own "
                 "folder, or pass --project with that folder."), file=sys.stderr)
        raise SystemExit(2)
    return project


def main(argv: Optional[Sequence[str]] = None) -> int:
    parser = build_parser()
    argv, holder = split_holder(parser, argv)
    args = parser.parse_args(argv)
    for name in ("allow_extra", "amend_test", "covered", "no_baseline", "written_early", "unrelated_failure", "already_done", "not_a_secret"):
        if not hasattr(args, name):
            setattr(args, name, None)
    project = None
    try:
        project = project_folder(args.project)
        stop = taken_over(project, args.ticket_id, holder, args.command)
        if stop:
            raise BuildError(stop, code="taken-over")
        return guarded(project, args.ticket_id, holder or getattr(args, "holder", None), lambda: args.func(Cell(project, args.ticket_id), args))
    except BuildError as exc:
        print(f"refused: {exc}", file=sys.stderr)
        if project is not None and args.command not in ("next", "status", "lanes"):
            telemetry(project / ".factory" / "worktrees" / args.ticket_id, "gate.evaluated", "build", lambda: {
                "gate": f"build.{args.command}", "outcome": "refuse", "reason_code": exc.code, "overridden_by_reason": False, "task": getattr(args, "task", None)})
        return 1


if __name__ == "__main__":
    import contextlib as _c, os as _o, runpy as _r  # MACH records an internal error for /mach report (skills/intent/scripts/faults.py)
    with _c.suppress(Exception): _r.run_path(next(p for p in (_o.path.join(_o.path.abspath(__file__).rsplit(_o.sep, 3)[0], d, "scripts", "faults.py") for d in ("intent", "mach-intent")) if _o.path.isfile(p)))["install"](__file__)
    sys.exit(main())
