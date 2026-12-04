#!/usr/bin/env python3
"""The MACH Factory Supervisor: on a machine whose engineer has enabled it, keeps approved work moving.

Each pass ("tick") does the same things in the same order:

    1. read the machine-local policy; if the Factory is not enabled here, do nothing at all
    2. confirm this process still owns the project (a lease with a heartbeat)
    3. settle executions an earlier pass or an earlier supervisor left: still running, finished
       while nobody watched, or ended with nobody knowing how
    4. reconcile: intake from the slice issues marked ready and the ready folders, the recorded plan,
       and the status writes to slices' issues (intake.Factory.reconcile)
    5. in observe mode, or when paused, stop here
    6. dispatch what the plan marks dispatchable, through M3's guarded dispatch, with an
       authorization that re-reads the policy at that moment
    7. claim and start an execution for each runnable ticket this supervisor owns, within the
       limits: places, runs and money per day, attempts, risk. Each run's spending limit is the
       per-run limit cut to what the day has left, counting what running executions may still spend

It decides nothing about order or eligibility. M3's scheduler says what is ready; run.py's state
machine says what a ticket's next station is; each station's own gates decide whether it passes.
The supervisor only starts the existing belt workflow for a ticket and reads the records afterwards.

Its own state (claims, executions, attempts) lives in the intake ledger, written under the same
lock and reported through the same event log, so there is one record and one order of events.
Nothing in a product file or in the project's tracked settings can enable it or widen its limits.

Standard library only. Imported by run.py; not a command of its own.
"""

import contextlib
import json
import math
import os
import platform
import secrets
import signal
import subprocess
import time
import uuid
from datetime import datetime, timedelta, timezone
from pathlib import Path
from typing import Any, Callable, Dict, List, Optional, Tuple

import executor
import policy as policy_module

try:  # recorded only: without it every execution starts exactly as before, with provenance null
    import provenance
except ImportError:
    provenance = None

RISKS = ("Low", "Medium", "High")
LIVE = ("claimed", "started")
MERGE_WAIT = "it is approved and waits for a person to merge it"
NEVER_RETRIED = ("merge", "cleanup")  # stations whose effects reach beyond the cell: an unknown outcome goes to a person
LEASE_SECONDS = 180
# The least an execution is started with: the lowest per-run limit a person can set (policy.LIMITS). When the
# day has less than this left, the daily budget is reported as reached.
MIN_RUN_BUDGET_USD = float(policy_module.LIMITS["max_budget_usd_per_run"][1])
SUPERVISOR = "supervisor"
UNSET = object()  # start() works out the run's spending limit itself
QUIET_NEEDS = (None, "nothing", "worker-in-cell", "taken-over")  # stops nobody has to act on: no message


class SupervisorError(Exception):
    """A problem the caller can fix; run.py prints it as a refusal."""


def now() -> datetime:
    return datetime.now(timezone.utc)


def stamp(moment: Optional[datetime] = None) -> str:
    return (moment or now()).strftime("%Y-%m-%dT%H:%M:%SZ")


def parse(value: Any) -> Optional[datetime]:
    try:
        return datetime.strptime(str(value), "%Y-%m-%dT%H:%M:%SZ").replace(tzinfo=timezone.utc)
    except ValueError:
        return None


def pid_alive(pid: Any) -> bool:
    if type(pid) is not int or pid <= 0:
        return False
    try:
        os.kill(pid, 0)
    except ProcessLookupError:
        return False
    except OSError:
        return True
    return True


def process_alive(pid: Any) -> bool:
    """Whether the Claude Code session's process still exists. Replaced in tests."""
    return pid_alive(pid)


def hand_back(ledger: Dict[str, Any], tickets: Optional[List[str]] = None) -> List[str]:
    """Give the supervisor's slices back to the engineer (owner "engineer"), as a person's take-over does: these tickets', or every
    one it holds that is in the line. The supervisor then starts none of them; a person carries them on. Returns the tickets given
    back. The caller holds the intake lock and saves the ledger."""
    given: List[str] = []
    for entry in ledger.get("slices", {}).values():
        if not isinstance(entry, dict) or entry.get("owner") != SUPERVISOR:
            continue
        ticket = entry.get("ticket_id")
        if tickets is not None and str(ticket) not in {str(item) for item in tickets}:
            continue
        if tickets is None and (not entry.get("dispatched_at") or entry.get("integrated")):
            continue
        entry["owner"] = "engineer"
        if ticket:
            given.append(str(ticket))
    return given


class Lease:
    """Ownership of one project by one supervisor process on this machine.

    The file names the runner, the process and when its claim runs out. A second supervisor is
    refused while the first is alive and its lease has not expired; a lease whose process is gone,
    or which has expired, is taken over. This coordinates processes on one machine. It does not,
    and cannot, coordinate two engineers' machines.
    """

    def __init__(self, root: Path, runner_id: Optional[str]):
        self.path = policy_module.local_dir(root) / "supervisor.json"
        self.runner_id = runner_id
        self.instance = uuid.uuid4().hex
        # M23 2.4: "session" (tied to the Claude Code process session_pid; ends with it) or "background" (runs until stopped);
        # None for a single pass (factory tick). started_by: "pull", "factory start", "resume", "decide", or another caller's word.
        self.lifetime: Optional[str] = None
        self.session_pid: Optional[int] = None
        self.started_by: Optional[str] = None

    def read(self) -> Optional[Dict[str, Any]]:
        try:
            if self.path.is_symlink():
                return None
            data = json.loads(self.path.read_text(encoding="utf-8"))
        except (OSError, ValueError):
            return None
        return data if isinstance(data, dict) else None

    @staticmethod
    def live(data: Optional[Dict[str, Any]]) -> bool:
        if not data:
            return False
        expires = parse(data.get("expires_at"))
        if not expires or now() > expires:
            return False
        return data.get("host") != platform.node() or pid_alive(data.get("pid"))

    def running(self) -> Optional[Dict[str, Any]]:
        """The live supervisor here, as `already_running` says it: {"lifetime", "since", "pid", "started_by"}; None when none is live."""
        data = self.read()
        if not self.live(data):
            return None
        if data.get("lifetime") == "session" and data.get("host") == platform.node() and not process_alive(data.get("session_pid")):
            return None  # its session has ended: it is stopping its work and exiting, and cannot take more
        return {"lifetime": data.get("lifetime") or "background", "since": data.get("started_at"), "pid": data.get("pid"),
                "started_by": data.get("started_by")}

    def holder(self) -> Optional[str]:
        """A description of another live owner, or None."""
        data = self.read()
        if self.live(data) and data.get("instance") != self.instance and (self.running() or data.get("host") != platform.node()):
            # A session supervisor whose session has ended holds nothing: a fresh one takes over while it winds down.
            return f"process {data.get('pid')} on {data.get('host')}, runner {data.get('runner_id')}, last heard from at {data.get('heartbeat_at')}"
        return None

    def acquire(self, seconds: int = LEASE_SECONDS) -> Optional[Dict[str, Any]]:
        """Take ownership. Returns the previous, dead owner's record if one was taken over."""
        other = self.holder()
        if other:
            raise SupervisorError(f"Another supervisor already owns this project: {other}.")
        previous = self.read()
        self.write(seconds, started=stamp())
        again = self.read()
        if not again or again.get("instance") != self.instance:  # two started at the same moment: one of them lost
            raise SupervisorError("Another supervisor took ownership of this project at the same moment.")
        return previous if previous and previous.get("instance") != self.instance else None

    def write(self, seconds: int, started: Optional[str] = None) -> None:
        current = self.read() or {}
        policy_module.write_private(self.path, json.dumps({
            "instance": self.instance, "runner_id": self.runner_id, "pid": os.getpid(), "host": platform.node(),
            "started_at": started or current.get("started_at") or stamp(), "heartbeat_at": stamp(),
            "expires_at": stamp(now() + timedelta(seconds=seconds)),
            "lifetime": self.lifetime, "session_pid": self.session_pid, "started_by": self.started_by}, indent=2, sort_keys=True) + "\n")

    def owned(self) -> bool:
        data = self.read()
        return bool(data) and data.get("instance") == self.instance and self.live(data)

    def heartbeat(self, seconds: int = LEASE_SECONDS) -> None:
        if not self.owned():
            raise SupervisorError("This supervisor no longer owns the project; another took over. It stops here.")
        self.write(seconds)

    def release(self) -> None:
        data = self.read()
        if data and data.get("instance") == self.instance:
            with contextlib.suppress(OSError):
                self.path.unlink()


class Supervisor:
    def __init__(self, root: Path, config: Dict[str, Any], line: Any, *, next_step: Callable[[str], Dict[str, Any]],
                 audit: Callable[[], Dict[str, Any]], git: Callable[..., subprocess.CompletedProcess], run_script: Path, workflow: str,
                 observe_due: Optional[Callable[[], Dict[str, Any]]] = None, sibling: Optional[Callable[[str], Path]] = None,
                 notifier: Any = None):
        self.root = root
        # notify.Notifier, built by run.py, or None for no messages. Messages are queued while the ledger is locked and
        # sent after it is released, so a slow channel never holds the line; a failure changes nothing here.
        self.notifier = notifier
        self.outbox: List[Tuple[str, str, Optional[str], str]] = []
        self.sibling = sibling  # where the other skills are: monitoring requests read the ticket station's shared rules
        self.observe_due = observe_due
        self.config = config
        self.line = line
        self.next_step = next_step
        self.audit = audit
        self.git = git
        self.run_script = run_script
        self.workflow = workflow
        self.lease = Lease(root, policy_module.read(root).get("runner_id"))
        self.wake_path = policy_module.local_dir(root) / "wake"
        self.stop_path = policy_module.local_dir(root) / "stop"  # written by factory stop: the running supervisor ends
        self.lifetime_path = policy_module.local_dir(root) / "lifetime.json"  # written by factory start: become a background one

    # ---- policy ----

    def policy(self) -> Dict[str, Any]:
        """The policy in force right now, read from disk every time it is needed."""
        return policy_module.effective(policy_module.read(self.root), self.config)

    def cap(self, pol: Dict[str, Any]) -> Dict[str, Any]:
        """Hold the line to the limit on cells at once that is in force on this machine: the smaller of the
        project's setting and this machine's policy. Every plan the factory commands show or act on is made
        after this, so what they report as free is what the supervisor may actually use. Returns both sources."""
        project = self.line.max_parallel
        machine = policy_module.limit(pol, "max_parallel") if pol.get("source") == "local-file" else None
        machine = int(machine) if machine is not None else None
        if machine is not None:
            self.line.max_parallel = min(self.line.max_parallel, machine)
        return {"project": project, "machine_policy": machine, "in_force": self.line.max_parallel}

    def places(self) -> int:
        """Cells at once in force here (after cap): the project's ceiling, or this machine's lower limit if a person set one."""
        return int(self.line.max_parallel)

    def attach(self, pol: Dict[str, Any]) -> None:
        """Mark everything the ledger records from here on as this supervisor's doing."""
        self.line.runner_id = pol.get("runner_id")
        self.line.event_source = SUPERVISOR
        self.cap(pol)

    def authorize(self, plan: Dict[str, Any]) -> Tuple[bool, str]:
        """M3 asks this immediately before it dispatches. The answer comes from the disk, not from memory."""
        pol = self.policy()
        allowed, why = policy_module.may_execute(pol)
        if not allowed:
            return False, why
        if not self.lease.owned():
            return False, "this supervisor does not own the project"
        audit = self.audit()
        state = audit.get("state")
        if state not in ("ok", "off"):
            return False, f"the readiness audit is {state}" + (f" ({audit['reason']})" if state == "stale" and audit.get("reason") else "")
        return True, why

    # ---- one pass ----

    def tick(self) -> Dict[str, Any]:
        try:
            report = self.one_pass()
            self.retry_messages(report)  # earlier passes' failed messages first, so this pass's new ones are tried once
        finally:
            self.send_messages()
        return report

    def one_pass(self) -> Dict[str, Any]:
        pol = self.policy()
        report: Dict[str, Any] = {"at": stamp(), "state": "disabled", "autonomy": pol.get("autonomy"), "recovered": [], "dispatched": [], "started": [],
                                  "held": [], "running": [], "notes": [], "factory_started": False}
        if not policy_module.running(pol):
            report["why"] = (pol.get("problems") or pol.get("restricted_by_project") or ["The Factory is not enabled on this machine."])[0]
            return report
        self.lease.heartbeat()
        self.attach(pol)
        if pol.get("auto_sync"):
            fetched = self.git(self.root, "fetch", "origin")
            if fetched.returncode != 0:  # offline is not an error: work with what is here
                report["notes"].append("Could not reach the shared repository; using what was fetched before.")
        with self.line.lock("supervisor"):
            ledger = self.line.ledger()
            before = (ledger.get("source") or {}).get("commit")
            self.recover(ledger, pol, report)
            self.learning_due(ledger, report)
            if policy_module.may_execute(pol)[0] and self.cannot_start_here(ledger, report):
                self.line.save(ledger)
                return report  # its tickets went back to the engineer; serve() stops on this state
            self.line.save(ledger)
        reconciled = self.line.reconcile()
        report["intake"] = {key: reconciled["intake"].get(key) for key in ("created", "updated", "applied", "needs_person", "not_accepted", "refused")}
        station = self.monitoring(pol)
        if station is not None:  # M8 D7: only when this machine's effective policy grants monitoring requests
            taken = station.take_in()
            report["monitoring"] = {key: taken.get(key) for key in ("taken_in", "duplicates", "not_accepted", "problem")}
        with self.line.lock("supervisor"):
            ledger = self.line.ledger()
            after = (ledger.get("source") or {}).get("commit")
            if after and after != before:
                self.line.emit(ledger, "revision.discovered", from_commit=before, commit=after, refs={"integration_branch": (ledger.get("source") or {}).get("branch")})
            plan = self.line.plan(ledger=ledger, record=True)
            self.observe(ledger, plan)
            self.line.save(ledger)  # dispatch below reads the ledger afresh: what was just recorded must be on disk first
            allowed, why = policy_module.may_execute(pol)
            if allowed:
                self.schedule(ledger, pol, plan, report)
                ledger = self.line.ledger()
                if station is not None:
                    self.schedule_monitoring(station, ledger, pol, report)
                    self.line.save(ledger)
                report["state"] = "supervised"
                report["factory_started"] = bool(report["started"])
            else:
                report["state"] = "paused" if pol.get("paused") else "observe"
                report["held"] = [{"slice_id": key, "why": why} for key in plan["dispatchable"]] + [{"ticket_id": item["ticket_id"], "why": why} for item in plan["runnable"]]
            report["held"] += self.waiting_for_a_place(plan)
            report["limits"] = plan["limits"]
            self.decided(ledger, report)
            supervisor = ledger["supervisor"]
            supervisor["last_tick"] = report["at"]
            report["running"] = sorted(record["ticket_id"] for record in supervisor["executions"].values() if record["state"] in LIVE)
            report["needs_person"] = plan["needs_person"]
            report["parked"] = supervisor["parked"]
            self.line.save(ledger)
        return report

    def cannot_start_here(self, ledger: Dict[str, Any], report: Dict[str, Any]) -> bool:
        """No execution can start on this machine (executor.cannot_start_here: the organization's settings, or an execution or check
        that ended so): the tickets this supervisor took go back to the engineer, as a person's take-over gives them (hand_back), the
        reason is recorded with them, and the supervisor stops. The next /mach pull runs them in the conversation and says so.
        Not while an execution is still running here: it settles first. False when executions can start, or one is running."""
        found = executor.cannot_start_here(self.root)
        if not found or any(record["state"] in LIVE for record in ledger["supervisor"]["executions"].values()):
            return False
        given = hand_back(ledger)
        if given:
            earlier = [str(ticket) for ticket in found.get("given_back") or []]
            found = executor.record_cannot_start(self.root, found["code"], found["why"], found.get("seen_in") or "execution",
                                                 given_back=list(dict.fromkeys(earlier + given)), given_back_at=stamp(), told=False)
        report.update({"state": "cannot-start", "why": found["why"], "given_back": given,
                       "held": [{"ticket_id": ticket, "why": f"no Factory execution can start here, so it went back to the engineer: {found['why']}"}
                                for ticket in given]})
        self.decided(ledger, report)
        return True

    @staticmethod
    def waiting_for_a_place(plan: Dict[str, Any]) -> List[Dict[str, Any]]:
        """Ready slices this pass did not dispatch because every place was taken when it planned. Reported, never acted on."""
        limits = plan["limits"]
        why = f"it is ready and waits for a free place: {limits['active']} of {limits['max_parallel']} in use"
        return [{"slice_id": key, "why": why} for key in plan.get("waiting_for_a_place") or []]

    def observe(self, ledger: Dict[str, Any], plan: Dict[str, Any]) -> None:
        """Record each change of a cell's stage, as the stations themselves recorded it."""
        seen = ledger["supervisor"]["observed"]
        for row in plan["slices"]:
            ticket, stage = row.get("ticket_id"), row.get("stage")
            if ticket and stage and seen.get(ticket) != stage:
                self.line.emit(ledger, "station.observed", slice_id=row["slice_id"], epic_id=(row.get("epic") or {}).get("epic_id"), issue=row.get("issue"),
                               revision=row["revision"], ticket_id=ticket,
                               from_stage=seen.get(ticket), stage=stage, refs={"cell": f".factory/worktrees/{ticket}/cell.json"})
                seen[ticket] = stage

    def decided(self, ledger: Dict[str, Any], report: Dict[str, Any]) -> None:
        """Say what was decided, once per distinct decision."""
        decision = {"state": report["state"], "dispatched": [item["slice_id"] for item in report["dispatched"]], "started": [item["ticket_id"] for item in report["started"]],
                    "held": report["held"]}
        supervisor = ledger["supervisor"]
        if supervisor.get("last_decision") != decision and (decision["dispatched"] or decision["started"] or decision["held"] or supervisor.get("last_decision")):
            supervisor["last_decision"] = decision
            self.line.emit(ledger, "scheduling.decided", **decision)

    # ---- recovery ----

    def recover(self, ledger: Dict[str, Any], pol: Dict[str, Any], report: Dict[str, Any]) -> None:
        """Settle every execution that is not known to have ended.

        Four cases, told apart by what is on disk and what is running: a claim that never started;
        an execution still running; one that ended, perhaps while no supervisor was watching; and
        one that is gone without a result. The ticket's own records decide what it means.
        """
        supervisor = ledger["supervisor"]
        for execution_id, record in sorted(supervisor["executions"].items()):
            if record["state"] not in LIVE:
                continue
            facts = executor.outcome(self.root, execution_id)
            adopted = record.get("instance") != self.lease.instance
            if facts["ended"]:
                if adopted:
                    self.line.emit(ledger, "recovery.started", ticket_id=record["ticket_id"], slice_id=record.get("slice_id"), execution_id=execution_id,
                                   kind="ended-while-unwatched")
                self.finish(ledger, pol, record, facts, known=True)
                report["recovered"].append({"execution_id": execution_id, "ticket_id": record["ticket_id"], "found": "ended"})
            elif executor.alive(record.get("wrapper_pid"), execution_id) or executor.alive(facts.get("wrapper_pid"), execution_id):
                if adopted:
                    record["instance"] = self.lease.instance
                    self.line.emit(ledger, "recovery.started", ticket_id=record["ticket_id"], slice_id=record.get("slice_id"), execution_id=execution_id, kind="still-running")
                    report["recovered"].append({"execution_id": execution_id, "ticket_id": record["ticket_id"], "found": "still running"})
            elif executor.paused_how(self.root, execution_id):
                # Stopped because its session ended or a person stopped the Factory, and its wrapper went before writing a result:
                # the same pause.
                how = executor.paused_how(self.root, execution_id)
                self.line.emit(ledger, "recovery.started", ticket_id=record["ticket_id"], slice_id=record.get("slice_id"), execution_id=execution_id, kind=how)
                self.finish(ledger, pol, record, {**facts, "how": how, "ended_at": facts.get("ended_at") or stamp()}, known=True)
                report["recovered"].append({"execution_id": execution_id, "ticket_id": record["ticket_id"],
                                            "found": "paused when a person stopped the Factory" if how == executor.STOPPED_BY_PERSON else
                                            "stopped when a person took its ticket over" if how == executor.TAKEN_OVER else "paused when its session ended"})
            elif record["state"] == "claimed" and not facts["started"] and not record.get("wrapper_pid"):
                # Reserved, never launched: nothing ran, so nothing is uncertain. Give the place back.
                record.update({"state": "released", "ended_at": stamp()})
                self.line.emit(ledger, "recovery.started", ticket_id=record["ticket_id"], slice_id=record.get("slice_id"), execution_id=execution_id, kind="claim-never-started")
                report["recovered"].append({"execution_id": execution_id, "ticket_id": record["ticket_id"], "found": "claimed, never started"})
            else:
                self.line.emit(ledger, "recovery.started", ticket_id=record["ticket_id"], slice_id=record.get("slice_id"), execution_id=execution_id, kind="outcome-unknown")
                self.finish(ledger, pol, record, facts, known=False)
                report["recovered"].append({"execution_id": execution_id, "ticket_id": record["ticket_id"], "found": "outcome unknown"})

    def finish(self, ledger: Dict[str, Any], pol: Dict[str, Any], record: Dict[str, Any], facts: Dict[str, Any], known: bool) -> None:
        """Close an execution. Where the ticket now stands is read from its cell, never from the run's own account."""
        supervisor = ledger["supervisor"]
        ticket = record["ticket_id"]
        step = self.next_step(ticket)
        moved = (step.get("stage"), step.get("action")) != (record.get("stage_at_start"), record.get("action_at_start"))
        build_at_end = self.build_refusal(ticket, record["execution_id"]) if step.get("stage") == "building" else None
        # A build moves within its stage: build tasks this execution completed (in the cell or in its lanes) are progress too.
        moved = moved or bool((build_at_end or {}).get("tasks_completed"))
        record.update({"state": "finished" if known else "unknown", "ended_at": facts.get("ended_at") or stamp(), "how": facts.get("how") if known else "unknown",
                       "exit_code": facts.get("exit_code"), "session_id": facts.get("session_id") or record.get("session_id"), "cost_usd": facts.get("cost_usd"),
                       "refused_tools": facts.get("refused_tools") or [], "stage_at_end": step.get("stage"), "next_at_end": step.get("action"), "moved": moved,
                       "build_at_end": build_at_end})
        common = {"ticket_id": ticket, "slice_id": record.get("slice_id"), "execution_id": record["execution_id"],
                  "refs": {"cell": f".factory/worktrees/{ticket}/cell.json", "execution": f".factory/local/executions/{record['execution_id']}/"}}
        if facts.get("initialized"):
            executor.clear_cannot_start(self.root)  # Claude Code started for real: nothing is known to stop the next execution here
        elif known and facts.get("cannot_start") and not moved:
            # It could not start, for a reason the next execution would meet too (the organization's settings refuse --plugin-dir,
            # Claude Code lacks a flag): recorded for this machine, no attempt counted and nothing stopped for a person. The next pass
            # gives the supervisor's tickets back to the engineer and stops (cannot_start_here); pull runs them in the conversation.
            found = facts["cannot_start"]
            executor.record_cannot_start(self.root, found["code"], found["why"], "execution", execution_id=record["execution_id"])
            record.update({"state": "finished", "cannot_start": found})
            self.line.emit(ledger, "execution.failed", stage=step.get("stage"), next=step.get("action"), how=record["how"], claude_error=None,
                           exit_code=record["exit_code"], attempt=None, session_id=record["session_id"], cannot_start=found, **common)
            return
        if known and facts.get("how") in executor.PAUSED:
            # The Claude Code session the supervisor belonged to ended, or a person stopped the Factory (/mach stop): the work
            # paused. Nothing is parked and no attempt is counted: the next pull or factory start carries the ticket on from the
            # stage its records show. Merge and cleanup reach beyond the cell, so one of those cut short still goes to a person.
            by_person = facts.get("how") == executor.STOPPED_BY_PERSON
            taken = facts.get("how") == executor.TAKEN_OVER
            because = ("a person took the ticket over" if taken else "a person stopped the Factory" if by_person else "the Claude Code session ended")
            record["state"] = "finished"
            if record.get("action_at_start") in NEVER_RETRIED and not moved and not taken:
                self.line.emit(ledger, "execution.failed", stage=step.get("stage"), next=step.get("action"), how=record["how"], claude_error=None,
                               exit_code=record["exit_code"], attempt=None, session_id=record["session_id"], **common)
                self.park(ledger, ticket, f"The {record.get('action_at_start')} station was running when {because}, and what it did is "
                          "not known. It is never retried automatically.", common, code=None if by_person else "outcome-unknown")
                return
            self.line.emit(ledger, "execution.completed", stage=step.get("stage"), next=step.get("action"), waiting_for=step.get("needs"),
                           how=record["how"], exit_code=record["exit_code"], seen_to_end=False, cost_usd=record["cost_usd"], session_id=record["session_id"],
                           refused_tools=record["refused_tools"], paused_because=because, **common)
            return
        if known and not moved and facts.get("model_refused") and self.model_refused(ledger, record, step, facts, common):
            return  # it runs again on the next model that can be used; no attempt is counted, since the ticket's work was not at fault
        if moved:
            (supervisor["attempts"].get(ticket) or {}).pop("interrupted", None)  # the work moved on: a later ending counts from one again
        not_the_work = facts.get("not_the_work") if known and not moved and not record.get("stop_requested_at") else None
        if not_the_work and self.picked_up_again(ledger, record, step, facts, common, not_the_work):
            return
        stuck = None if (build_at_end or {}).get("tasks_completed") else self.not_progressing(supervisor, record, facts, known)
        if stuck:
            # A deterministic stop: running the same work again would stop in the same place. A person decides.
            count = int((supervisor["attempts"].get(ticket) or {}).get("count") or 0) + 1
            supervisor["attempts"][ticket] = {"count": count, "at": f"{step.get('stage')}@{step.get('action')}"}
            self.line.emit(ledger, "execution.failed", stage=step.get("stage"), next=step.get("action"), how=record["how"],
                           claude_error=facts.get("subtype") if facts.get("is_error") else None, exit_code=record["exit_code"], attempt=count,
                           session_id=record["session_id"], not_progressing=stuck[0], **common)
            self.park(ledger, ticket, stuck[1], common, code="no-progress")
            return
        if moved or (known and step.get("action") == "stop"):
            # Refusals that the workers got past are reported with the result. Nothing was granted.
            if known and record["how"] == "exited" and record["exit_code"] == 0:
                supervisor["attempts"].pop(ticket, None)  # only a clean exit clears the count; a killed run that moved does not
            self.line.emit(ledger, "execution.completed", stage=step.get("stage"), next=step.get("action"), waiting_for=step.get("needs"),
                           how=record["how"], exit_code=record["exit_code"], seen_to_end=known, cost_usd=record["cost_usd"], session_id=record["session_id"],
                           refused_tools=record["refused_tools"], **common)
            if step.get("stop") and step.get("needs") not in QUIET_NEEDS:
                self.outbox.append(("wait", ticket, step.get("stage"), str(step.get("needs"))))  # it ended with the ticket waiting for a person
            return
        if record["refused_tools"]:
            # It got nowhere and was refused something: never granted quietly. A person sees what was asked for and decides.
            self.park(ledger, ticket, "It made no progress and needed tools that are not allowed: " + ", ".join(record["refused_tools"]) + ".", common,
                      code="tool-refused")
        count = int((supervisor["attempts"].get(ticket) or {}).get("count") or 0) + 1
        supervisor["attempts"][ticket] = {"count": count, "at": f"{step.get('stage')}@{step.get('action')}"}
        refused_model = {"model_refused": record["model_refused"]} if record.get("model_refused") else {}
        self.line.emit(ledger, "execution.failed", stage=step.get("stage"), next=step.get("action"), how=record["how"], claude_error=facts.get("subtype") if facts.get("is_error") else None,
                       exit_code=record["exit_code"], attempt=count, session_id=record["session_id"], **refused_model, **common)
        if not known and record.get("action_at_start") in NEVER_RETRIED:
            self.park(ledger, ticket, f"The {record.get('action_at_start')} station was running when its execution was lost, and what it did is not known. It is never retried automatically.", common,
                      code="outcome-unknown")
        elif count >= int(pol["limits"]["max_attempts"]):
            self.park(ledger, ticket, f"{count} execution(s) ended without moving it past '{step.get('stage')}'.", common, code="no-progress")

    def model_refused(self, ledger: Dict[str, Any], record: Dict[str, Any], step: Dict[str, Any], facts: Dict[str, Any], common: Dict[str, Any]) -> bool:
        """The run ended because a model was refused or not available (executor.model_refusal, from the run's own words).

        The refused model is the one the error names, else the model the step started on, and the record says which. It is
        remembered on this machine for a bounded time (models.py), so the next run of this step, and every later step on that
        tier, starts on the next model down that is not known to fail. True when that changes the model this step runs on:
        then the run is retried without counting an attempt. False when it does not (the refused model was another one, or no
        model is left to step down to): the run then counts as any failed run does, with the refusal in its record."""
        models = executor.models_module()
        refusal = facts["model_refused"]
        started_on = record.get("model_at_start")
        asked = refusal.get("model") or models.family(started_on)
        attributed = "named in the error" if refusal.get("model") else "the model the step started on"
        if not asked:
            return False  # neither the error nor the step names a model: nothing honest to remember
        entry = None
        with contextlib.suppress(Exception):
            entry = models.remember(self.root, asked, refusal["code"], refusal["why"], f"execution {record['execution_id']}, ticket {record['ticket_id']}")
        record["model_refused"] = {"asked": asked, "code": refusal["code"], "why": refusal["why"], "attributed": attributed,
                                   "until": (entry or {}).get("until")}
        next_model = None
        if entry and started_on and models.family(started_on) == models.family(asked):
            used, change = models.effective(self.root, started_on)
            next_model = used if change else None
        record["model_refused"]["next"] = next_model
        if next_model is None:
            return False
        self.line.emit(ledger, "execution.failed", stage=step.get("stage"), next=step.get("action"), how=record["how"],
                       claude_error=facts.get("subtype") if facts.get("is_error") else None, exit_code=record["exit_code"], attempt=None,
                       session_id=record["session_id"], model_refused=record["model_refused"], **common)
        return True

    def picked_up_again(self, ledger: Dict[str, Any], record: Dict[str, Any], step: Dict[str, Any], facts: Dict[str, Any],
                        common: Dict[str, Any], code: str) -> bool:
        """The run ended on something that is not about the work (executor.not_the_work: the API or the network could not be
        reached, a rate or overload answer, a server error, or the run was cut off). The same step is started again on a later
        pass, after 1, 5 and then 15 minutes, with no attempt counted (pickup.py). After the last of those the ticket is parked,
        saying when it stopped and why, for a person to carry on. Always True: the ending is settled here."""
        pickup = executor.pickup_module()
        supervisor = ledger["supervisor"]
        ticket = record["ticket_id"]
        entry = supervisor["attempts"].setdefault(ticket, {"count": 0, "at": f"{step.get('stage')}@{step.get('action')}"})
        before = entry.get("interrupted") if isinstance(entry.get("interrupted"), dict) else {}
        tries = int(before.get("tries") or 0) + 1
        ended = parse(record.get("ended_at")) or now()
        what = record.get("action_at_start") or step.get("action") or "current"
        found = {"code": code, "why": pickup.CODES.get(code, pickup.CODES["no-answer"]), "try": tries, "of": pickup.TRIES}
        if tries <= pickup.TRIES:
            found["retry_at"] = stamp(ended + timedelta(seconds=pickup.WAITS[tries - 1]))
            entry["interrupted"] = {"tries": tries, "code": code, "retry_at": found["retry_at"], "step": what, "at": stamp(ended)}
        else:
            entry["interrupted"] = {"tries": tries, "code": code, "retry_at": None, "step": what, "at": stamp(ended), "stopped": True}
        self.line.emit(ledger, "execution.failed", stage=step.get("stage"), next=step.get("action"), how=record["how"],
                       claude_error=facts.get("subtype") if facts.get("is_error") else None, exit_code=record["exit_code"], attempt=None,
                       session_id=record["session_id"], not_the_work=found, **common)
        if tries > pickup.TRIES:
            self.park(ledger, ticket, pickup.said_stopped(ticket, what, code, stamp(ended)), common, code="not-the-work")
        return True

    def waiting_to_start_again(self, supervisor: Dict[str, Any], ticket: str) -> Optional[str]:
        """Why a ticket whose run ended on something not about the work is not started yet: it waits for its time to start again."""
        entry = (supervisor["attempts"].get(ticket) or {}).get("interrupted")
        due = parse(entry.get("retry_at")) if isinstance(entry, dict) else None
        if due is None or due <= now():
            return None
        why = executor.pickup_module().CODES.get(entry.get("code"), "its agent ended on something that is not about the work")
        return (f"its last run ended because {why}; the Factory starts the same step again at {due.strftime('%H:%M UTC')} "
                f"(start {entry.get('tries')} of {executor.pickup_module().TRIES})")

    def learning_due(self, ledger: Dict[str, Any], report: Dict[str, Any]) -> None:
        """An observe pass that is due is separate work, never part of a ticket's execution (run.py hides it from one).
        No setting authorizes the supervisor to run an observe pass or the factory-tuning ticket it may file, so a
        due pass is left for a person: said once for each count since the last pass, and reported on every pass.
        Whether one is due, and how many tickets count, is the cleanup station's own answer, so the two never differ."""
        if self.observe_due is None:
            return
        status = self.observe_due()
        if not isinstance(status, dict) or not status.get("due"):
            return
        since, every = status.get("finished_since_last_pass"), status.get("every")
        report["observe_due"] = True
        supervisor = ledger["supervisor"]
        if supervisor.get("observe_reported") != since:
            supervisor["observe_reported"] = since
            self.line.emit(ledger, "human.required", reason=f"An observe pass is due: {since} tickets have finished since the last one (a pass every {every}). "
                                                            "The supervisor does not run it or any factory-tuning ticket it files: a person runs the observe skill "
                                                            "and decides whether its ticket goes through the line.")

    def build_refusal(self, ticket: str, execution_id: str) -> Optional[Dict[str, Any]]:
        """Where the build stands, from the cell's own records: the next task in build.json, and the last
        build gate that refused during this execution (from lifecycle.jsonl, which names the execution)."""
        cell = self.root / ".factory" / "worktrees" / ticket
        try:
            tasks = json.loads((cell / "build.json").read_text(encoding="utf-8")).get("tasks") or []
        except (OSError, ValueError, AttributeError):
            return None
        pending = next((task.get("id") for task in tasks if isinstance(task, dict) and task.get("status") != "done"), None)
        refusal = None
        completed = 0  # build tasks this execution completed, in the cell or in a lane: a build that moves within one stage
        try:
            with (cell / "lifecycle.jsonl").open("r", encoding="utf-8", errors="replace") as lines:
                for line in lines:
                    try:
                        entry = json.loads(line)
                    except ValueError:
                        continue
                    data = entry.get("data") if isinstance(entry, dict) else None
                    if isinstance(data, dict) and entry.get("type") == "build.task_completed" and entry.get("execution_id") == execution_id:
                        completed += 1
                    if (isinstance(data, dict) and entry.get("type") == "gate.evaluated" and entry.get("station") == "build"
                            and entry.get("execution_id") == execution_id and data.get("outcome") == "refuse"):
                        refusal = {"gate": data.get("gate"), "reason_code": data.get("reason_code"), "task": data.get("task")}
        except OSError:
            pass
        return {"task": pending, "refusal": refusal, "tasks_completed": completed}

    def not_progressing(self, supervisor: Dict[str, Any], record: Dict[str, Any], facts: Dict[str, Any], known: bool) -> Optional[Tuple[str, str]]:
        """Why this execution shows the ticket cannot progress without a person, from recorded facts only; or None.

        Two facts count: the belt workflow's own result says the ticket is stuck; or the build stands on the
        same task, refused by the same gate for the same reason, as at the end of this ticket's previous
        execution, and this execution recorded that refusal itself."""
        if not known:
            return None
        ticket = record["ticket_id"]
        for item in (facts.get("workflow") or {}).get("tickets") or []:
            if item.get("ticket") == ticket and item.get("outcome") == "stuck":
                where = item.get("stage") or record.get("stage_at_end") or "its current stage"
                return "workflow-stuck", f"The belt workflow reported it stuck at '{where}': the same station ran without moving it on. Retrying would repeat it."
        here = record.get("build_at_end")
        if not here or not here.get("refusal"):
            return None
        earlier = [other for other in supervisor["executions"].values() if other.get("ticket_id") == ticket and other is not record
                   and other.get("state") in ("finished", "unknown") and (other.get("ended_at") or "") <= (record.get("ended_at") or "")]
        if not earlier:
            return None
        previous = max(earlier, key=lambda other: other.get("ended_at") or "").get("build_at_end") or {}
        if previous.get("task") == here.get("task") and previous.get("refusal") == here["refusal"]:
            refusal = here["refusal"]
            return "same-refusal", (f"Two executions in a row stopped at build task {here.get('task')}, refused by {refusal.get('gate')} "
                                    f"({refusal.get('reason_code')}). Retrying would repeat it; the plan or the code needs a person.")
        return None

    def park(self, ledger: Dict[str, Any], ticket: str, reason: str, common: Dict[str, Any], code: Optional[str] = "general") -> None:
        """Take a ticket out of automatic execution until a person says to carry on. `code` picks the message's fixed
        sentence (notify.PARK_TEXT), never `reason`; None when the person who parked it is already here."""
        if ticket not in ledger["supervisor"]["parked"]:
            ledger["supervisor"]["parked"][ticket] = {"reason": reason, "at": stamp(), **({"code": code} if code == "not-the-work" else {})}
            self.line.emit(ledger, "human.required", reason=reason, **common)
            if code is not None:
                self.outbox.append(("parked", ticket, self.stage_of(ticket), code))

    # ---- messages to a channel (notify.py) ----

    def stage_of(self, ticket: str) -> Optional[str]:
        try:
            stage = json.loads((self.root / ".factory" / "worktrees" / ticket / "cell.json").read_text(encoding="utf-8")).get("stage")
        except (OSError, ValueError, AttributeError):
            return None
        return stage if isinstance(stage, str) else None

    def send_messages(self) -> None:
        """Send what this pass queued, outside the ledger's lock. Never raises."""
        queued, self.outbox = self.outbox, []
        if self.notifier is None:
            return
        for kind, ticket, stage, value in queued:
            with contextlib.suppress(Exception):
                if kind == "parked":
                    self.notifier.parked(ticket, stage, value)
                else:
                    self.notifier.wait(ticket, stage, value)

    def retry_messages(self, report: Dict[str, Any]) -> None:
        """The next occasion for a message that failed: each pass, for a wait still at the same stage. Never raises."""
        if self.notifier is None or report.get("state") == "disabled":
            return
        parked = report.get("parked") or {}
        # An approved ticket this machine will not merge is neither stopped nor parked; this pass's report says it still waits.
        to_merge = {item.get("ticket_id") for item in report.get("held") or [] if item.get("why") == MERGE_WAIT}

        def still_waiting(ticket: str, stage: Optional[str]) -> bool:
            if ticket in parked or ticket in to_merge:
                return self.stage_of(ticket) == stage
            step = self.next_step(ticket)
            return bool(step.get("stop")) and step.get("needs") not in QUIET_NEEDS and step.get("stage") == stage

        with contextlib.suppress(Exception):
            self.notifier.retry(still_waiting)

    # ---- scheduling ----

    def budget(self, ledger: Dict[str, Any], pol: Dict[str, Any]) -> Optional[str]:
        """Why no more executions may start in this 24 hours, or None."""
        return self.allowance(ledger, pol)[1]

    def allowance(self, ledger: Dict[str, Any], pol: Dict[str, Any]) -> Tuple[Optional[float], Optional[str]]:
        """The spending limit the next execution may be given (None: no limit), or why none may start in this 24 hours.

        Each limit is optional: absent means no limit, unless the project's settings set one (policy.effective).
        The run's limit is the per-run limit, cut down to what the day has left; with a daily limit and no per-run
        one, it is what the day has left. What the day has left is the per-day limit less what executions in the
        last 24 hours have cost, where an execution still running (or one whose cost was never reported) counts at
        the whole limit it was given: Claude Code stops it there, so that is the most it can still cost. Executions
        started in one pass therefore never add up to more than the day. Below MIN_RUN_BUDGET_USD, the lowest
        per-run limit a person can set, nothing is started: a run with less could not do a station's work."""
        runs = policy_module.limit(pol, "max_runs_per_day")
        day = policy_module.limit(pol, "max_budget_usd_per_day")
        per_run = policy_module.limit(pol, "max_budget_usd_per_run")
        since = now() - timedelta(hours=24)
        executions = list(ledger["supervisor"]["executions"].values())
        recent = [record for record in executions if record.get("started_at") and (parse(record.get("started_at")) or since) > since]
        counted = recent + [record for record in executions if record.get("state") in LIVE and not any(record is other for other in recent)]
        if runs is not None and len(recent) >= runs:
            return None, f"the limit of {runs:g} executions in 24 hours is reached"
        if day is None:
            return per_run, None
        day = float(day)
        spent = committed = 0.0
        for record in counted:
            reported = record.get("cost_usd")
            if record.get("state") not in LIVE and isinstance(reported, (int, float)) and not isinstance(reported, bool):
                spent += max(float(reported), 0.0)
                continue
            given = record.get("budget_usd")  # still running, or its cost was never reported: the most it can cost
            if isinstance(given, (int, float)) and not isinstance(given, bool) and given > 0:
                committed += float(given)
            elif per_run is not None:
                committed += float(per_run)
        left = math.floor((day - spent - committed) * 100 + 1e-6) / 100  # whole cents, rounded down
        if left < MIN_RUN_BUDGET_USD:
            held = f"${spent:.2f} spent" + (f", ${committed:.2f} committed to executions still running or of unknown cost" if committed else "")
            return None, f"the limit of ${day:g} in 24 hours is reached ({held}; a run is not started with less than ${MIN_RUN_BUDGET_USD:g})"
        return (per_run if per_run is not None and float(per_run) <= left else left), None

    def schedule(self, ledger: Dict[str, Any], pol: Dict[str, Any], plan: Dict[str, Any], report: Dict[str, Any]) -> None:
        intake = type(self.line)
        excluded = set(pol.get("excluded_slices") or [])
        # 1. Dispatch what M3's plan marks dispatchable. M3 rechecks eligibility and calls authorize() itself.
        for slice_id in plan["dispatchable"]:
            if slice_id in excluded:
                report["held"].append({"slice_id": slice_id, "why": "it was already waiting when the Factory was enabled, and was left to the engineer"})
                continue
            over = self.budget(self.line.ledger(), pol)
            if over:
                report["held"].append({"slice_id": slice_id, "why": over})
                continue
            try:
                done = self.line.dispatch([slice_id], by=SUPERVISOR, authorize=self.authorize)
            except Exception as exc:  # IntakeError: M3 refused, with its reason
                if exc.__class__.__name__ != "IntakeError":
                    raise
                report["held"].append({"slice_id": slice_id, "why": str(exc)})
                continue
            for item in done["dispatched"]:
                report["dispatched"].append({"slice_id": item["slice_id"], "ticket_id": item["ticket_id"]})
            for item in done["refused"]:
                report["held"].append({"slice_id": item["slice_id"], "why": " ".join(item.get("why") or [])})
        # 2. Start an execution for each runnable ticket this supervisor owns.
        ledger.clear()
        ledger.update(self.line.ledger())
        plan = self.line.plan(ledger=ledger, record=True)
        supervisor = ledger["supervisor"]
        by_ticket = {row["ticket_id"]: row for row in plan["slices"] if row.get("ticket_id")}
        for item in plan["runnable"]:
            ticket, slice_id = item["ticket_id"], item["slice_id"]
            entry = ledger["slices"][slice_id]
            live = [record for record in supervisor["executions"].values() if record["state"] in LIVE]
            reason, budget_usd = None, None
            if any(record["ticket_id"] == ticket for record in live):
                continue  # already running
            if entry.get("owner") != SUPERVISOR:
                reason = "an engineer is moving this ticket by hand"
            elif slice_id in excluded:
                reason = "it was left to the engineer when the Factory was enabled"
            elif ticket in supervisor["parked"]:
                reason = "waiting for a person: " + supervisor["parked"][ticket]["reason"]
            elif by_ticket.get(ticket, {}).get("needs_person"):
                reason = "the plan says a person is needed"
            elif self.waiting_to_start_again(supervisor, ticket):
                reason = self.waiting_to_start_again(supervisor, ticket)
            elif len(live) >= self.places():
                reason = f"all {self.places()} place(s) are in use"
            elif self.risk_of(ticket) and RISKS.index(self.risk_of(ticket)) > RISKS.index(pol["max_risk"]):
                reason = f"its risk tier is {self.risk_of(ticket)}, above the {pol['max_risk']} this machine allows unattended"
                self.park(ledger, ticket, f"Its risk tier ({self.risk_of(ticket)}) is above what this machine runs unattended ({pol['max_risk']}).", {"ticket_id": ticket, "slice_id": slice_id},
                          code="risk")
                self.line.save(ledger)  # the park and its event must reach disk: the pass reads the ledger afresh after scheduling
            elif (beside := self.held_beside(ticket, live)):
                reason = beside  # the schedule's High-risk or file-overlap rule; tried again on a later pass
            else:
                budget_usd, reason = self.allowance(ledger, pol)
            until = None if pol.get("allow_merge") else "merge"
            if not reason and until and item.get("next") == until:
                # Approved, and this machine does not merge unattended: say so once, claim nothing.
                reason = MERGE_WAIT
                if supervisor.setdefault("told", {}).get(ticket) != until:
                    supervisor["told"][ticket] = until
                    self.line.emit(ledger, "human.required", ticket_id=ticket, slice_id=slice_id, reason="It is approved. This machine does not merge unattended, so a person merges it.",
                                   refs={"cell": f".factory/worktrees/{ticket}/cell.json"})
                    self.line.save(ledger)
                    self.outbox.append(("parked", ticket, self.stage_of(ticket), "merge"))  # it waits for a person, though it is neither stopped nor parked
            if reason:
                report["held"].append({"ticket_id": ticket, "slice_id": slice_id, "why": reason})
                continue
            started = self.start(ledger, pol, ticket, slice_id, budget_usd)
            (report["started"] if started.get("started") else report["held"]).append(started)

    # ---- monitoring requests (M8 D7) ----

    def monitoring(self, pol: Dict[str, Any]) -> Any:
        """The monitoring station, only when the effective policy grants it: this machine's explicit grant, supervised
        autonomy, not forbidden by the project, and the Factory free to execute now. Otherwise None, and nothing is read."""
        if not pol.get("monitoring_requests") or not policy_module.may_execute(pol)[0] or self.sibling is None:
            return None
        import monitoring
        return monitoring.Monitoring(self.root, self.config, self.line, self.sibling)

    def schedule_monitoring(self, station: Any, ledger: Dict[str, Any], pol: Dict[str, Any], report: Dict[str, Any]) -> None:
        """Start monitoring tickets in two executions: grooming and planning, stopped before build; then, only if the
        groomed risk tier is below High and within this machine's limit, the rest of the line. Every limit of the
        product path applies; a ticket that cannot go on is parked for a person."""
        supervisor = ledger["supervisor"]
        entries = station.entries(ledger)

        def live() -> List[Dict[str, Any]]:
            return [record for record in supervisor["executions"].values() if record["state"] in LIVE]

        def advance(entry: Dict[str, Any]) -> None:
            ticket = entry["ticket_id"]
            common = {"ticket_id": ticket, "slice_id": None}
            if any(record["ticket_id"] == ticket for record in live()):
                return
            if ticket in supervisor["parked"]:
                report["held"].append({"ticket_id": ticket, "why": "waiting for a person: " + supervisor["parked"][ticket]["reason"]})
                return
            if self.parked_by_a_person(ticket):
                report["held"].append({"ticket_id": ticket, "why": self.parked_by_a_person(ticket)})
                return
            step = self.next_step(ticket)
            if entry["state"] == "grooming" and step.get("action") == "build":
                ok, why = station.risk_gate(ticket, pol["max_risk"])
                if not ok:
                    self.park(ledger, ticket, why, common, code="risk" if self.risk_of(ticket) else "general")
                    report["held"].append({"ticket_id": ticket, "why": why})
                    return
                entry.update({"state": "building", "risk": why, "groomed_at": stamp()})
            elif entry["state"] == "building":
                ok, why = station.risk_gate(ticket, pol["max_risk"])  # read again: a plan may have raised it
                if not ok:
                    self.park(ledger, ticket, why, common, code="risk" if self.risk_of(ticket) else "general")
                    report["held"].append({"ticket_id": ticket, "why": why})
                    return
            until = "build" if entry["state"] == "grooming" else None if pol.get("allow_merge") else "merge"
            if step.get("action") in (None, "stop") or step.get("action") == until:
                why = step.get("reason") or "the line has stopped for this ticket"
                if entry["state"] == "grooming" and step.get("action") in (None, "stop"):
                    self.park(ledger, ticket, f"Headless grooming stopped for a person: {why}", common, code="grooming")
                report["held"].append({"ticket_id": ticket, "why": why})
                return
            if len(live()) >= self.places():
                report["held"].append({"ticket_id": ticket, "why": f"all {self.places()} place(s) are in use"})
                return
            beside = self.held_beside(ticket, live())
            if beside:
                report["held"].append({"ticket_id": ticket, "why": beside})
                return
            budget_usd, over = self.allowance(ledger, pol)
            if over:
                report["held"].append({"ticket_id": ticket, "why": over})
                return
            started = self.start(ledger, pol, ticket, None, budget_usd, first_stop=until if entry["state"] == "grooming" else None)
            (report["started"] if started.get("started") else report["held"]).append(started)

        for entry in sorted((item for item in entries.values() if item.get("state") in ("grooming", "building")), key=station.order):
            advance(entry)
        for ticket in station.select(ledger, self.places() - len(live())):
            advance(entries[ticket])

    def parked_by_a_person(self, ticket: str) -> Optional[str]:
        """Why the supervisor leaves this ticket alone because a person parked it (0.37.0), or None. The plan already leaves a parked
        slice out of what it dispatches and runs; this covers the tickets the plan does not list (monitoring requests)."""
        parking = getattr(self.line, "parking", None)
        record = parking.read(self.root / ".factory" / "worktrees" / ticket) if parking is not None else None
        return f"a person parked it: {parking.words(record)}" if record else None

    def held_beside(self, ticket: str, live: List[Dict[str, Any]]) -> Optional[str]:
        """Why this ticket may not start beside the executions running now, by the schedule's own rule (schedule.decide):
        High-risk work in the line beyond the High-risk ceiling, or a file in common with a ticket in the line. None
        when neither holds it. The ceiling on places is checked separately, as before; dependencies are M3's."""
        import schedule
        parse = schedule.plan_parser(self.sibling, self.root)
        running = [schedule.ticket_facts(self.root, record["ticket_id"], parse) for record in live if record["ticket_id"] != ticket]
        mine = schedule.ticket_facts(self.root, ticket, parse)
        high = min(int(getattr(self.line, "max_parallel_high", 1) or 1), int(self.line.max_parallel))
        decided = schedule.decide([mine], running, len(running) + 1, high)
        return next((item["why"] for item in decided["held"] if item["rule"] in ("high-risk", "overlap")), None)

    def risk_of(self, ticket: str) -> Optional[str]:
        try:
            risk = json.loads((self.root / ".factory" / "worktrees" / ticket / "cell.json").read_text(encoding="utf-8")).get("risk")
        except (OSError, ValueError):
            return None
        return risk if risk in RISKS else None

    def start(self, ledger: Dict[str, Any], pol: Dict[str, Any], ticket: str, slice_id: Optional[str], budget_usd: Any = UNSET,
              first_stop: Optional[str] = None) -> Dict[str, Any]:
        """Claim, then check everything once more, then start. The claim is on disk before any process exists.
        `budget_usd` is the spending limit the run is given: the per-run limit, cut to what the day has left (allowance);
        None when no limit is set. `first_stop` stops the belt earlier than usual (a monitoring ticket's first execution stops before build)."""
        if budget_usd is UNSET:
            budget_usd, over = self.allowance(ledger, pol)
            if over:
                return {"ticket_id": ticket, "slice_id": slice_id, "why": over}
        supervisor = ledger["supervisor"]
        step = self.next_step(ticket)
        execution_id = "x" + secrets.token_hex(6)
        until = first_stop or (None if pol.get("allow_merge") else "merge")
        record = {"execution_id": execution_id, "ticket_id": ticket, "slice_id": slice_id, "state": "claimed", "claimed_at": stamp(), "runner_id": pol["runner_id"],
                  "instance": self.lease.instance, "session_id": str(uuid.uuid4()), "stage_at_start": step.get("stage"), "action_at_start": step.get("action"),
                  "until": until, "attempt": int((supervisor["attempts"].get(ticket) or {}).get("count") or 0) + 1, "wrapper_pid": None, "started_at": None,
                  "budget_usd": budget_usd, "model_at_start": step.get("model")}
        if step.get("model_asked"):
            # The step runs on another model than the project's setting, because this machine found that one cannot be used for now.
            record["model_change"] = {"tier": step.get("model_tier"), "asked": step.get("model_asked"), "used": step.get("model"), "why": step.get("model_why")}
        supervisor["executions"][execution_id] = record
        common = {"ticket_id": ticket, "slice_id": slice_id, "execution_id": execution_id}
        self.line.emit(ledger, "work.claimed", stage=step.get("stage"), next=step.get("action"), attempt=record["attempt"], **common)
        self.line.save(ledger)
        allowed, why = self.authorize({})
        if allowed and (step.get("action") in (None, "stop") or (until and step.get("action") == until)):
            allowed, why = False, f"the line has stopped for this ticket ({step.get('reason') or step.get('action')})"
        if not allowed:
            record.update({"state": "released", "ended_at": stamp(), "how": "not-started"})
            self.line.save(ledger)
            return {"ticket_id": ticket, "slice_id": slice_id, "why": why}
        try:  # MACH is loaded as the run's only plugin; restricted mode ignores the project's .claude/ folder
            boundary = executor.plugin(self.root, self.run_script)
        except (executor.PluginError, OSError, UnicodeError) as exc:
            record.update({"state": "released", "ended_at": stamp(), "how": "not-started"})
            self.line.save(ledger)
            return {"ticket_id": ticket, "slice_id": slice_id, "why": f"MACH could not be prepared as the run's plugin: {exc}"}
        context = provenance.capture(self.root, boundary, pol, ticket, slice_id, ledger) if provenance else {"provenance": None, "provenance_reason": "capture-failed"}  # recorded only, never raises, decides nothing
        record.update(context)
        argv = executor.command(pol["claude"], boundary["workflow"], [ticket], until, pol["allowed_tools"], budget_usd, record["session_id"],
                                boundary["plugin_dir"], boundary["add_dirs"], boundary["denied"])
        # A supervisor tied to a session gives its runs the same tie: each ends when the session is gone.
        watch = {"session_pid": self.lease.session_pid} if self.lease.lifetime == "session" else None
        record["tied_to_session"] = watch is not None
        executor.prepare(self.root, execution_id, argv, pol["limits"]["max_execution_minutes"], watch=watch)
        record["wrapper_pid"] = executor.launch(self.root, execution_id, self.run_script)
        record.update({"state": "started", "started_at": stamp()})
        moved_model = {"model_change": record["model_change"]} if record.get("model_change") else {}
        if moved_model:
            change = record["model_change"]
            with contextlib.suppress(Exception):  # the record of a change made; never stops the start
                executor.models_module().record_change(self.root, change.get("tier"), str(change.get("asked")), str(change.get("used")),
                                                       str(change.get("why") or ""), f"execution {execution_id}, ticket {ticket}")
        self.line.emit(ledger, "execution.started", session_id=record["session_id"], until=until, workflow=boundary["workflow"],
                       limits={"minutes": pol["limits"]["max_execution_minutes"], "budget_usd": budget_usd},
                       refs={"execution": f".factory/local/executions/{execution_id}/", "cell": f".factory/worktrees/{ticket}/cell.json"},
                       **moved_model, **context, **common)
        self.line.save(ledger)
        return {"started": True, "ticket_id": ticket, "slice_id": slice_id, "execution_id": execution_id, "session_id": record["session_id"]}

    # ---- stopping ----

    def stop_executions(self, only: Optional[str] = None, reason: Optional[str] = None) -> List[Dict[str, Any]]:
        """A person stopped the Factory: each running execution is stopped, marked "stopped-by-person". It is not parked and no
        attempt is counted: the next pass (a pull, factory start) records it and carries the ticket on from the stage its records
        show, except a run cut short at merge or cleanup, which goes to a person (finish).

        With `reason` "taken-over" (and `only`): a person took that execution's ticket over (run.py next). It is stopped marked
        "taken-over-by-person": not parked, no attempt counted, and the ticket's slice moves to the engineer (owner "engineer"), so the
        supervisor does not start it again; the person carries it on."""
        stopped = []
        with self.line.lock("supervisor"):
            ledger = self.line.ledger()
            for execution_id, record in sorted(ledger["supervisor"]["executions"].items()):
                if record["state"] not in LIVE or (only and execution_id != only):
                    continue
                record["stop_requested_at"] = stamp()
                if only and reason == "taken-over":
                    signalled = executor.end_for_takeover(self.root, record.get("wrapper_pid"), execution_id)
                    record["taken_over_at"] = stamp()
                    hand_back(ledger, [record["ticket_id"]])
                elif only:
                    # One run stopped while the Factory goes on: held for a person, or the supervisor would start it again at once.
                    signalled = executor.stop(record.get("wrapper_pid"), execution_id, self.root)
                    self.park(ledger, record["ticket_id"], "Its execution was stopped by a person. What it had done by then is not known; check the ticket before resuming.",
                              {"ticket_id": record["ticket_id"], "slice_id": record.get("slice_id"), "execution_id": execution_id}, code=None)
                else:
                    signalled = executor.end_by_person(self.root, record.get("wrapper_pid"), execution_id)
                stopped.append({"execution_id": execution_id, "ticket_id": record["ticket_id"], "signalled": signalled})
            self.line.save(ledger)
        return stopped

    # ---- running continuously ----

    def wake_mark(self) -> Tuple[int, str]:
        """What the wake note looks like now; a change means somebody asked the supervisor to look again."""
        try:
            return self.wake_path.stat().st_mtime_ns, self.wake_path.read_text(encoding="utf-8", errors="replace")
        except OSError:
            return 0, ""

    def stop_asked(self, since_ns: int) -> bool:
        """Whether a person stopped the Factory (factory stop, from any session or the browser app) after this supervisor started."""
        try:
            return self.stop_path.stat().st_mtime_ns > since_ns
        except OSError:
            return False

    def session_over(self) -> bool:
        """For a supervisor tied to a session: whether that Claude Code process has ended. Never for a background one.
        A request to become a background one (factory start, lifetime.json) is taken here, and the tie dropped."""
        if self.lease.lifetime != "session":
            return False
        request = executor.read_json(self.lifetime_path) or {}
        if request.get("lifetime") == "background":
            self.lease.lifetime, self.lease.session_pid = "background", None
            self.lease.started_by = request.get("by") or self.lease.started_by
            with contextlib.suppress(SupervisorError):
                self.lease.heartbeat()  # the lease says so at once; runs it started stop watching the session too (executor.background_now)
            return False
        return not process_alive(self.lease.session_pid)

    def pause_for_session_end(self) -> List[Dict[str, Any]]:
        """The session ended: stop every running execution, marked so its end is recorded as "session-ended". Nothing is parked
        and no attempt counts; the next supervisor's recover() records each, and a pull carries it on where it stopped."""
        ended = []
        ledger = self.line.ledger()
        for execution_id, record in sorted(ledger["supervisor"]["executions"].items()):
            if record["state"] in LIVE:
                ended.append({"execution_id": execution_id, "ticket_id": record["ticket_id"],
                              "signalled": executor.end_for_session(self.root, record.get("wrapper_pid"), execution_id)})
        return ended

    def serve(self, interval: Optional[int] = None, max_ticks: Optional[int] = None, lifetime: str = "background",
              session_pid: Optional[int] = None, started_by: Optional[str] = None) -> Dict[str, Any]:
        """Tick until the Factory is disabled here, a person stops it, the process is told to stop, or another supervisor takes
        over; a "session" supervisor also ends when the Claude Code process `session_pid` ends, after pausing its work."""
        pol = self.policy()
        if not policy_module.running(pol):
            return {"served": 0, "stopped": "the Factory is not enabled on this machine"}
        if lifetime == "session" and not (type(session_pid) is int and process_alive(session_pid)):
            return {"served": 0, "stopped": "the Claude Code session this supervisor belongs to is not running"}
        self.lease.runner_id = pol.get("runner_id")
        self.lease.lifetime, self.lease.session_pid, self.lease.started_by = lifetime, session_pid if lifetime == "session" else None, started_by
        with contextlib.suppress(OSError):
            self.lifetime_path.unlink()  # an older request to become a background one belongs to an earlier supervisor
        wait = int(interval or pol["limits"]["poll_seconds"])
        taken_over = self.lease.acquire(max(LEASE_SECONDS, wait * 3))
        began = time.time_ns()
        stopping = {"now": False}

        def stop(number: int, frame: Any) -> None:
            stopping["now"] = True

        previous = {number: signal.signal(number, stop) for number in (signal.SIGTERM, signal.SIGINT)}
        ticks, why, paused = 0, "asked to stop", []
        try:
            if taken_over:
                with self.line.lock("supervisor"):
                    ledger = self.line.ledger()
                    self.attach(pol)
                    self.line.emit(ledger, "recovery.started", kind="took-over-from-dead-supervisor", previous_pid=taken_over.get("pid"), previous_heartbeat=taken_over.get("heartbeat_at"))
                    self.line.save(ledger)
            while not stopping["now"]:
                if self.session_over():
                    why, paused = "the Claude Code session it belonged to ended: its work is paused, and the next /mach pull carries it on", self.pause_for_session_end()
                    break
                if self.stop_asked(began):
                    why = "a person stopped the Factory"
                    break
                report = self.tick()
                ticks += 1
                if report["state"] == "disabled":
                    why = "the Factory was disabled"
                    break
                if report["state"] == "cannot-start":
                    why = f"no execution can start here ({report.get('why')}); its tickets went back to the engineer, and /mach pull runs them in the conversation"
                    break
                if max_ticks and ticks >= max_ticks:
                    why = "the requested number of passes was made"
                    break
                woken = self.wake_mark()
                deadline, beat = time.time() + wait, time.time()
                while time.time() < deadline and not stopping["now"]:
                    time.sleep(min(1.0, max(0.05, deadline - time.time())))
                    if self.wake_mark() != woken or self.session_over() or self.stop_asked(began):
                        break  # a Git hook, a pull or a person said to look now; or the session ended; or a person stopped it
                    if time.time() - beat >= 30:
                        self.lease.heartbeat(max(LEASE_SECONDS, wait * 3))
                        beat = time.time()
        except SupervisorError as exc:
            why = str(exc)
        finally:
            for number, handler in previous.items():
                signal.signal(number, handler)
            self.lease.release()
        return {"served": ticks, "stopped": why, "lifetime": self.lease.lifetime, **({"paused_for_session_end": paused} if paused else {})}

    def once(self) -> Dict[str, Any]:
        """A single pass by a process that owns the project only while it runs."""
        pol = self.policy()
        if not policy_module.running(pol):
            return self.tick()
        self.lease.runner_id = pol.get("runner_id")
        self.lease.acquire()
        try:
            return self.tick()
        finally:
            self.lease.release()


def wake(root: Path, event: str) -> bool:
    """Leave a note that something changed. Called by Git hooks; starts nothing and never fails loudly."""
    with contextlib.suppress(Exception):
        if not policy_module.running(policy_module.read(root)):
            return False
        policy_module.write_private(policy_module.local_dir(root) / "wake", json.dumps({"event": str(event)[:40], "at": stamp()}) + "\n")
        return True
    return False
