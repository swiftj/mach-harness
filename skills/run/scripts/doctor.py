#!/usr/bin/env python3
"""MACH doctor: checks that this workstation and project are ready for the MACH line.

Read-only by default, but for one throwaway ticket workspace it makes and removes to prove one can be made
(check_workspace: a worktree, or a clone where Git refuses one, as workspace.isolation says; under `auto` it records what
it found in .factory/local/workspace.json, as a first ticket would), and one small file (or empty folder) it makes and removes in the usual cache folder of each package
manager the project uses, to see whether it can be written from here (check_caches). For a project that builds web, desktop
or mobile apps it starts a headless browser (or the screen capture) for a moment, with a time limit, through the verify
station's browser.py, to say whether verification will have screenshots (check_screen). It measures and reports; a check that could not be performed is
"not_checked", never "ok". With --fix it creates only the installer's standard data folders that
are missing, and only when .factory/ already exists; and on macOS on Apple silicon it switches MACH's native program
off (writes .factory/bin/mach.off) when that program does not answer as the installed release, or back on (removes
mach.off and every mach.<station>.off) when it does again (check_native, which runs `mach --version` and `mach stations`
with a time limit; an older installer left at that path is never run). It never writes .factory/config.json, never enables
or installs anything, and starts no MACH station or agent. In the machine-local Factory folder (.factory/local/) it
reads executions-cannot-start.json (check_executions_start), asks the run skill's policy.py for the Factory's stored authorization
(check_native_factory: whether its allowed tools let the background runs use the native program), and reads and writes only models.json (check_models: which models this account can use; with --models, or when this machine
has not checked yet, it asks each model one short question through `claude -p`, at once, each with a time limit; with
--no-models or MACH_MODEL_CHECK=skip it asks none). Its other network access is `gh` (`auth status`, `label list`, up to
five `api` reads and one `run list` when origin is on github.com), whose output is never shown: only exit codes and parsed
fields are used. Standard library only.

MACH's own internal errors are recorded under .factory/local/, so this script never lists them itself: run.py's doctor
command reads them and hands main() the check and its one-line offer (extra_checks, notes), which are shown as given.
"""
from __future__ import annotations

import argparse
import hashlib
import json
import os
import platform
import re
import shlex
import shutil
import subprocess
import sys
from pathlib import Path
from typing import Any, Dict, List, Optional, Sequence, Tuple

# Mirrors MIN_PYTHON in bin/mach-installer, the installer (tests/test_doctor.py holds the two equal).
MIN_PYTHON = (3, 8)
# Mirrors DATA_DIRS in bin/mach-installer: the folders the installer scaffolds (tests hold the two equal).
DATA_DIRS = (".factory/tickets", ".factory/inbox", ".factory/worktrees", ".factory/archive", "specs/slices")
MANIFEST = ".factory/.mach-manifest.json"
# MACH's own files in a project, which the installer always brings to the installed version: bin/mach-installer's
# OWN_PREFIXES and OWN_FILES (.factory/bin/ holds only MACH's programs). tests/test_doctor.py holds the two the same.
OWN_PREFIXES = (".claude/skills/mach/", ".claude/skills/mach-", ".claude/agents/mach-", ".claude/workflows/mach-", ".factory/bin/", ".factory/mach.mk")
CONFIG = ".factory/config.json"
AUDIT_REPORT = ".factory/audit-report.json"
RULE_FILES = ("CLAUDE.md", "AGENTS.md", "REVIEW.md")
# Only the Studio host: the Factory Floor's program is deliberately not named by any script
# (tests/test_mach_floor.py), so its presence is left to `mach-installer status`.
HOSTS = ((".factory/bin/mach-studio", "Product Studio's visual app"),)
# MACH's native program (bin/mach-installer's NATIVE, apps/station): one program for every ported station, installed on
# macOS on Apple silicon only. mach.off beside it switches the whole program off (every station runs in Python), and
# mach.<station>.off one station; only check_native writes or removes them. Before 0.50.0 the installer was at this path.
NATIVE_DEST = ".factory/bin/mach"
NATIVE_OFF = NATIVE_DEST + ".off"
NATIVE_TIMEOUT = 10
NATIVE_LOCAL = "this MACH checkout's own build"  # bin/mach-installer's record for a copy built in a MACH checkout ('mach dev')
NATIVE_STATIONS = ("build",)  # the stations this release of MACH expects the native program to list
# Mirrors PROVIDERS and the default programs in skills/ticket/scripts/ticket.py.
PROVIDER_PROGRAMS = {"local": None, "github": "gh", "gitea-cli": "gt", "jira": "jira", "fossil": "fossil"}
STATUSES = ("ok", "warn", "fail", "not_checked")
GIT_TIMEOUT = 10
CLAUDE_TIMEOUT = 10
GH_TIMEOUT = 15
# MACH reads and writes GitHub Issues on github.com only, so only that host's sign-in is asked about. Without the
# host, `gh auth status` fails when any other configured host has a bad token, though this one is fine.
GH_HOST = "github.com"
# Words in `gh auth status` output that mean the network, not the sign-in, failed. The output is
# only searched for these; it is never printed, stored or returned.
NETWORK_WORDS = ("error connecting", "could not resolve", "dial tcp", "timeout", "timed out", "no such host",
                 "network is unreachable", "connection refused")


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


def check(id_: str, title: str, status: str, detail: str, fix: str = "") -> Dict[str, str]:
    return {"id": id_, "title": title, "status": status, "detail": detail, "fix": fix}


def run(argv: List[str], cwd: Path, timeout: int) -> Tuple[Optional[int], str, str]:
    """Runs one program with an explicit argument list. Returns (None, "", reason) when it could not run."""
    try:
        done = subprocess.run(argv, cwd=str(cwd), capture_output=True, text=True, timeout=timeout,
                              stdin=subprocess.DEVNULL, check=False)
    except subprocess.TimeoutExpired:
        return None, "", f"did not answer within {timeout} seconds"
    except OSError as exc:
        return None, "", f"could not be started ({exc.strerror or exc})"
    return done.returncode, done.stdout or "", done.stderr or ""


def read_json(path: Path) -> Tuple[Any, str]:
    try:
        return json.loads(path.read_text(encoding="utf-8")), ""
    except OSError as exc:
        return None, f"cannot be read ({exc.strerror or exc})"
    except ValueError as exc:
        return None, f"is not valid JSON ({exc})"


# --- checks -----------------------------------------------------------------------------------

def check_git(project: Path) -> List[Dict[str, str]]:
    title = "Git"
    program = shutil.which("git")
    if not program:
        return [check("git", title, "fail", "Git is not installed or not on PATH.", "Install Git, then run this check again.")]
    code, out, err = run([program, "--version"], project, GIT_TIMEOUT)
    if code != 0:
        return [check("git", title, "not_checked", f"git --version {err.strip() or 'failed'}.", "Check that Git works in a terminal.")]
    version = out.strip()
    code, _, _ = run([program, "rev-parse", "--is-inside-work-tree"], project, GIT_TIMEOUT)
    if code is None:
        return [check("git", title, "not_checked", f"{version}; could not ask Git about the project.", "Check that Git works in this folder.")]
    if code != 0:
        return [check("git", title, "fail", f"{version}; this project is not a Git repository.",
                      "Run 'git init' and make a first commit; MACH builds each ticket in its own checkout.")]
    code, _, _ = run([program, "worktree", "list"], project, GIT_TIMEOUT)
    if code is None:
        return [check("git", title, "not_checked", f"{version}; 'git worktree list' did not answer.", "Check that Git works in this folder.")]
    if code != 0:
        return [check("git", title, "fail", f"{version}; 'git worktree list' fails in this project.",
                      "Update Git to a version with worktree support (2.5 or later).")]
    code, _, _ = run([program, "rev-parse", "--verify", "--quiet", "HEAD"], project, GIT_TIMEOUT)
    if code is None:
        return [check("git", title, "not_checked", f"{version}; could not find out whether the project has a commit.", "")]
    if code != 0:
        return [check("git", title, "warn", f"{version}; the repository has no commit yet, so tickets are built in the project folder itself.",
                      "Make a first commit so each ticket gets its own checkout.")]
    return [check("git", title, "ok", f"{version}; Git can list worktrees and the repository has commits. Ticket workspaces says which checkout each ticket gets.")]


def check_workspace(project: Path) -> List[Dict[str, str]]:
    """Makes and removes a throwaway ticket workspace under .factory/worktrees/ the way a ticket's is made (workspace.py:
    sparse, never holding .claude/ or .mcp.json; detached, so no branch or ref is made), as workspace.isolation says: a
    worktree, and where Git refuses one, a clone. Its writes: that folder (and, for a worktree, Git's record of it), both
    removed; extensions.worktreeConfig, which every worktree sets anyway; and, under `auto`, what it found in
    .factory/local/workspace.json, exactly as a first ticket would record it, or that record cleared when a worktree works
    again."""
    title = "Ticket workspaces"
    folder = project / ".factory" / "worktrees"
    if git_run(project, "rev-parse", "--verify", "--quiet", "HEAD") != 0 or not folder.is_dir():
        return [check("workspace", title, "not_checked", "It needs a Git repository with a commit and MACH's .factory/worktrees folder.")]
    try:
        import importlib.util
        skills = Path(__file__).resolve().parent.parent.parent
        script = next(f / "scripts" / "workspace.py" for f in (skills / "mach-intent", skills / "intent") if (f / "scripts" / "workspace.py").is_file())
        spec = importlib.util.spec_from_file_location("mach_workspace_for_doctor", script)
        workspace = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(workspace)
    except Exception as exc:  # noqa: BLE001  (a check that cannot run says so)
        return [check("workspace", title, "not_checked", f"It could not be checked ({exc.__class__.__name__}).")]
    version = workspace.git_version(project)
    too_old = workspace.version_problem(version)
    if too_old:
        return [check("workspace", title, "fail", too_old, "Install a newer Git, then run this check again.")]
    setting = workspace.isolation_setting(project)
    left_out = f"without {workspace.LEFT_OUT}"

    def probe_path() -> Path:
        return folder / f".doctor-{os.getpid()}-{os.urandom(3).hex()}"

    def try_worktree() -> Tuple[Optional[str], Optional[Dict[str, str]]]:
        """(Git's words when Git refused the worktree for the sandbox's reason, or None when it was made; a finished check
        for any other outcome)."""
        probe = probe_path()
        try:
            workspace.create(project, probe, None)
        except workspace.WorkspaceError as exc:
            if workspace.refused_by_sandbox(exc):
                return exc.said or str(exc), None
            return None, check("workspace", title, "fail", str(exc), "Fix what Git reports; until then no ticket can be opened.")
        held = [name for name in (".claude", ".mcp.json") if (probe / name).exists()]
        problem = workspace.remove_checkout(project, probe)
        if problem:
            return None, check("workspace", title, "warn", f"A throwaway workspace was made, but {problem}.", f"Run: git worktree remove --force {probe}")
        if held:
            return None, check("workspace", title, "fail", f"A throwaway workspace still held {', '.join(held)}.", "Install a newer Git, then run this check again.")
        return None, None

    def try_clone() -> Tuple[Optional[str], Optional[Dict[str, str]]]:
        probe = probe_path()
        try:
            workspace.create_clone(project, probe, None)
        except workspace.WorkspaceError as exc:
            return exc.said or str(exc), None
        held = [name for name in (".claude", ".mcp.json") if (probe / name).exists()]
        problem = workspace.remove_checkout(project, probe)
        if problem:
            return None, check("workspace", title, "warn", f"A throwaway clone was made, but {problem}.", f"Delete the folder {probe}.")
        if held:
            return None, check("workspace", title, "fail", f"A throwaway clone still held {', '.join(held)}.", "Install a newer Git, then run this check again.")
        return None, None

    def turn_on() -> str:
        """The setting is named only while it is off (read after a worktree was tried, which turns it on where it can): when it is
        on already, turning it on changes nothing, so what Git was refused is what to allow."""
        if workspace.setting_on(project):
            return workspace.setting_hint(project, then="then run this check again; until then no ticket can be opened")
        return (f"Run this once in the project, in a terminal outside Claude Code: {workspace.TURN_ON} (running MACH's installer again does "
                "the same), then run this check again. A worktree then needs no write a sandbox refuses. If it still fails, let Git write under "
                ".factory/worktrees in this project; until then no ticket can be opened.")
    if setting == "clone":
        said, done = try_clone()
        if done:
            return [done]
        if said:
            refused, done = try_worktree()
            if done is None and refused is None:
                return [check("workspace", title, "fail", f"Git could not make a clone for a ticket here ({said}), and workspace.isolation is \"clone\", "
                              "so no ticket can be opened. A Git worktree works here.",
                              'Set workspace.isolation to "auto" or "worktree" in .factory/config.json. A sandbox that protects Git\'s settings file '
                              "refuses every new clone its own .git/config; a worktree needs no such write.")]
            return [check("workspace", title, "fail", f"Git could not make a clone for a ticket here ({said}), and workspace.isolation is \"clone\". "
                          "A worktree could not be made here either" + (f" ({refused})." if refused else "."), turn_on())]
        return [check("workspace", title, "ok", f"Git {workspace.version_text(version)} makes each ticket's work its own clone under "
                      f".factory/worktrees, {left_out}, as workspace.isolation \"clone\" says.")]

    refused, done = try_worktree()
    if done:
        return [done]
    if refused is None:
        cleared = ""
        if setting == "auto" and workspace.remembered(project):
            workspace.forget(project)
            cleared = (" MACH had been keeping each ticket's work in its own clone on this machine, because Git could not make worktrees "
                       "here before; it can now, so new tickets get a worktree again.")
        return [check("workspace", title, "ok", f"Git {workspace.version_text(version)} makes each ticket's workspace as a Git worktree, {left_out}.{cleared}")]
    clone_said, done = try_clone()
    if done:
        return [done]
    if setting == "worktree":
        if clone_said:
            return [check("workspace", title, "fail", f"Git could not make a worktree here ({refused}), and workspace.isolation is \"worktree\", so no ticket "
                          f"can be opened. A clone could not be made here either ({clone_said}).", turn_on())]
        return [check("workspace", title, "fail", f"Git could not make a worktree here ({refused}), and workspace.isolation is \"worktree\", so no ticket "
                      "can be opened. A clone for each ticket works here.",
                      'Set workspace.isolation to "auto" or "clone" in .factory/config.json, and MACH keeps each ticket\'s work in its own clone. '
                      + (f"To keep worktrees instead: {workspace.ALREADY_ON}." if workspace.setting_on(project) else
                         f"To keep worktrees, run this once in the project, in a terminal outside Claude Code: {workspace.TURN_ON}."))]
    if clone_said:
        return [check("workspace", title, "fail", f"Git could neither make a worktree here ({refused}) nor a clone for a ticket ({clone_said}).", turn_on())]
    first = workspace.remembered(project) is None
    if first:
        workspace.remember(project, refused)
    return [check("workspace", title, "ok",
                  (f"Git could not make a worktree here ({refused}), which is what a sandbox protecting the repository's Git folders produces, so "
                   if first else "Git cannot make a worktree here, so ")
                  + f"MACH keeps each ticket's work in its own clone under .factory/worktrees, {left_out}. Nothing needs doing.")]


def git_run(project: Path, *args: str) -> Optional[int]:
    code, _, _ = run(["git", *args], project, GIT_TIMEOUT)
    return code


def check_python() -> List[Dict[str, str]]:
    need = ".".join(map(str, MIN_PYTHON))
    have = platform.python_version()
    if sys.version_info[:2] >= MIN_PYTHON:
        return [check("python", "Python", "ok", f"Python {have} (the installer needs {need} or later).")]
    return [check("python", "Python", "fail", f"Python {have}; the installer needs {need} or later.",
                  f"Install Python {need} or later and make it the one 'python3' runs.")]


def check_claude(project: Path) -> List[Dict[str, str]]:
    title = "Claude Code"
    program = shutil.which("claude")
    if not program:
        return [check("claude", title, "warn", "The 'claude' program is not on PATH.",
                      "Install Claude Code's command-line program if you want to run MACH from a terminal; "
                      "the desktop app with the MACH plugin works without it.")]
    code, out, err = run([program, "--version"], project, CLAUDE_TIMEOUT)
    if code is None:
        return [check("claude", title, "not_checked", f"'claude --version' {err}.", "Check that 'claude --version' works in a terminal.")]
    if code != 0:
        return [check("claude", title, "warn", "'claude --version' failed.", "Reinstall or update Claude Code.")]
    first = (out.strip().splitlines() or [""])[0][:80]
    return [check("claude", title, "ok", f"Claude Code {first}".rstrip() + ".")]


def check_session() -> List[Dict[str, str]]:
    """Whether /mach pull can tie a Factory to this Claude Code session, and how the session is found. Only inside Claude Code."""
    title = "This Claude Code session"
    if not os.environ.get("CLAUDECODE"):
        return [check("session", title, "not_checked", "It is checked when the doctor runs inside Claude Code.")]
    try:
        import importlib.util
        spec = importlib.util.spec_from_file_location("mach_service_for_doctor", Path(__file__).resolve().parent / "service.py")
        service = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(service)
        found = service.session_lookup()
    except Exception as exc:  # noqa: BLE001  (a check that cannot run says so)
        return [check("session", title, "not_checked", f"It could not be checked ({exc.__class__.__name__}).")]
    ps = "the process list (ps) could be read" if found.get("ps_read") else "the process list (ps) could not be read here, as under Claude Code's sandbox"
    if found.get("by") == "ps":
        return [check("session", title, "ok", "Found in the process list (ps): /mach pull can start a Factory that lives with this session.")]
    if found.get("by") == "environment":
        return [check("session", title, "ok", f"Found from CLAUDE_PID, which Claude Code sets; {ps}. /mach pull can start a Factory that lives with this session.")]
    return [check("session", title, "warn", f"MACH cannot find this session's process: {ps}, and Claude Code named no process (CLAUDE_PID). "
                  "So /mach pull starts no background Factory tied to this session; this conversation runs the Factory itself, batch after "
                  "batch, and stops when the conversation does.",
                  "Nothing to fix for work in the conversation. For a Factory that carries on without the conversation, run /mach factory start.")]


# An organization's managed settings can switch off Claude Code's --plugin-dir (disableSideloadFlags). Every Factory execution
# loads MACH with --plugin-dir, so under that setting the Factory can start no execution, in the background or tied to the session.
# Work in the conversation is not affected. The doctor reads the settings files it can; a setting sent from the organization's
# account is not in any file, and then `/mach factory start` is what says so.
SIDELOAD_KEY = "disableSideloadFlags"
MANAGED_SETTINGS = (Path("/Library/Application Support/ClaudeCode/managed-settings.json"), Path("/etc/claude-code/managed-settings.json"))
FACTORY_NEEDS_PLUGIN_DIR = ("The Factory starts every execution with Claude Code's --plugin-dir, so it can run none here, in the background or tied "
                            "to this session. /mach pull and /mach <ticket> still do the work in this conversation, step by step.")


def managed_settings_files() -> List[Path]:
    extra = os.environ.get("MACH_MANAGED_SETTINGS")  # tests name their own file
    return [Path(extra)] if extra else list(MANAGED_SETTINGS)


def sideload_switched_off() -> Tuple[Optional[Path], List[Path]]:
    """(The managed settings file that switches off --plugin-dir, or None; every managed settings file that could be read).
    Reads files only. The one reading of these settings: the doctor's check below, and pull's hand-over (activation.HandOver),
    which runs a batch in the conversation when this says no Factory execution can start here."""
    read = []
    for path in managed_settings_files():
        try:
            data = json.loads(path.read_text(encoding="utf-8"))
        except (OSError, UnicodeError, ValueError):
            continue
        read.append(path)
        if isinstance(data, dict) and data.get(SIDELOAD_KEY):
            return path, read
    return None, read


def check_managed_settings() -> List[Dict[str, str]]:
    """Whether the organization's managed settings stop the Factory loading MACH into its executions."""
    title = "Organization settings"
    path, read = sideload_switched_off()
    if path is not None:
        return [check("managed_settings", title, "warn",
                      f"Your organization's managed settings switch off --plugin-dir ({SIDELOAD_KEY} in {path}). " + FACTORY_NEEDS_PLUGIN_DIR,
                      "Nothing to fix for work in the conversation. A Factory that runs without the conversation needs --plugin-dir allowed for "
                      f"this project in the organization's managed settings ({SIDELOAD_KEY}).")]
    if read:
        return [check("managed_settings", title, "ok", "The managed settings on this computer do not switch off --plugin-dir, which the Factory "
                                                       "uses to load MACH into each execution.")]
    return [check("managed_settings", title, "ok",
                  "No managed settings file is on this computer. An organization can also send its settings from its account, which the doctor "
                  "cannot read; /mach factory start says so if --plugin-dir is switched off.")]


# Written by the Factory (executor.record_cannot_start) when an execution here could not start for a reason that would stop the next
# one too; removed when one next starts, or when factory start's check with Claude Code passes. While it is there, pull runs its batch
# in the conversation. Read only here.
CANNOT_START = (".factory", "local", "executions-cannot-start.json")


def check_executions_start(project: Path) -> List[Dict[str, str]]:
    """Said only when the Factory recorded that no execution can start here: why, and what clears it. Nothing otherwise."""
    data, _ = read_json(project.joinpath(*CANNOT_START))
    if not isinstance(data, dict) or not data.get("why"):
        return []
    return [check("factory_executions", "Factory executions", "warn",
                  f"The Factory's last execution here could not start ({str(data.get('at') or '')[:16].replace('T', ' ')}): {data['why']} "
                  "So /mach pull runs its batches in this conversation, step by step.",
                  "Nothing to fix for work in the conversation. Once the reason is gone, /mach factory start checks with Claude Code again "
                  "and clears this when an execution can start.")]


# What the ticket station does when the tracker cannot take a ticket (ticket.py kept_here): said, never a refusal.
KEPT_HERE = "Until {until}, MACH's own tickets are kept on this computer, in .factory/tickets/."


def resolve_provider(config: Any) -> Tuple[str, str, Dict[str, Any]]:
    tickets = config.get("tickets") if isinstance(config, dict) else None
    tickets = tickets if isinstance(tickets, dict) else {}
    if os.environ.get("ISSUE_PROVIDER"):
        return os.environ["ISSUE_PROVIDER"], "the ISSUE_PROVIDER environment variable", tickets
    if tickets.get("provider"):
        return str(tickets["provider"]), "tickets.provider in .factory/config.json", tickets
    return "local", "the default", tickets


def check_tracker(project: Path, config: Any, gh_state: Optional[Dict[str, Any]] = None) -> List[Dict[str, str]]:
    title = "Ticket tracker"
    provider, source, tickets = resolve_provider(config)
    if provider not in PROVIDER_PROGRAMS:
        return [check("tracker", title, "fail", f"Unknown ticket provider '{provider}' (from {source}).",
                      f"Use one of: {', '.join(PROVIDER_PROGRAMS)}.")]
    if provider == "local":
        if not (project / ".factory").is_dir():
            return [check("tracker", title, "not_checked", "MACH is not installed here, so there is no local ticket queue yet.", "")]
        return [check("tracker", title, "ok", f"Local Markdown tickets in .factory/tickets/ (from {source}).")]
    program = PROVIDER_PROGRAMS[provider]
    commands = tickets.get("commands")
    if isinstance(commands, dict):
        override = commands.get("view") or commands.get("list")
        if isinstance(override, list) and override and isinstance(override[0], str):
            program = override[0]
    path = shutil.which(program)
    if not path:
        status = "fail" if provider == "github" else "warn"
        return [check("tracker", title, status, f"The {provider} tracker (from {source}) needs '{program}', which is not on PATH. " + KEPT_HERE.format(until="it is"),
                      f"Install '{program}' or change tickets.provider in .factory/config.json.")]
    if provider != "github" or program != "gh":
        return [check("tracker", title, "ok", f"The {provider} tracker (from {source}); '{program}' is on PATH. Sign-in was not checked.")]
    code, out, err = run([path, "auth", "status", "--hostname", GH_HOST], project, GH_TIMEOUT)
    if gh_state is not None:
        gh_state["auth"] = (code, (out + "\n" + err).lower())
    if code is None:
        return [check("tracker", title, "not_checked", f"GitHub tracker (from {source}); 'gh auth status' {err}.",
                      "Run 'gh auth status' yourself when the network is available.")]
    if code == 0:
        return [check("tracker", title, "ok", f"GitHub tracker (from {source}); the GitHub CLI is signed in.")]
    lowered = (out + "\n" + err).lower()
    if any(word in lowered for word in NETWORK_WORDS):
        return [check("tracker", title, "not_checked", f"GitHub tracker (from {source}); GitHub could not be reached to check the sign-in.",
                      "Run 'gh auth status' yourself when the network is available.")]
    return [check("tracker", title, "fail", f"GitHub tracker (from {source}); the GitHub CLI is not signed in. " + KEPT_HERE.format(until="it is"),
                  "Run 'gh auth login', then 'gh auth status' to confirm.")]


def check_own_files(project: Path, manifest: Dict[str, Any]) -> Dict[str, str]:
    """Whether MACH's own files match the install record for the installed version. MACH's scripts import each
    other across skills, so files from two versions can stop MACH from running. Same rule as bin/mach-installer's own_code."""
    files = manifest.get("files") if isinstance(manifest.get("files"), dict) else {}
    own = sorted(dest for dest in files if isinstance(dest, str) and isinstance(files[dest], str) and dest.startswith(OWN_PREFIXES))
    changed, missing = [], []
    for dest in own:
        path = project / dest
        if not path.is_file():
            missing.append(dest)
        else:
            try:
                same = hashlib.sha256(path.read_bytes()).hexdigest() == files[dest]
            except OSError:
                same = False
            if not same:
                changed.append(dest)
    version = manifest.get("version") or "(version not recorded)"
    if not changed and not missing:
        return check("install.files", "MACH's files", "ok", f"All {len(own)} of MACH's installed files match the record for MACH {version}.")
    counts = ", ".join(f"{len(part)} {what}" for part, what in ((changed, "changed"), (missing, "missing")) if part)
    first = (changed + missing)[0]
    return check("install.files", "MACH's files", "warn",
                 f"MACH's files here do not all match the record for MACH {version} ({counts}; first: {first}), so they may come from "
                 "different versions and MACH may not run.",
                 "Run the installer again: it brings every MACH file to one version and saves any changed ones in .factory/mach-backup-<time>/ first.")


def check_kept_out(project: Path) -> Optional[Dict[str, str]]:
    """0.33.0: MACH is installed for one person, and Git is told to leave its files alone in this clone (.git/info/exclude).
    Warns when an earlier MACH's files are still tracked on this branch, or when nothing keeps them out. None outside a repository."""
    try:
        listed = subprocess.run(["git", "-C", str(project), "ls-files", "-z", "--", ".claude", ".factory"], capture_output=True, text=True, timeout=30)
        ignored = subprocess.run(["git", "-C", str(project), "check-ignore", "-q", "--", ".factory/local/x"], capture_output=True, timeout=30)
    except (OSError, subprocess.SubprocessError):
        return None
    if listed.returncode != 0:
        return None
    tracked = [name for name in listed.stdout.split("\0") if name and (name.startswith(OWN_PREFIXES) or name == MANIFEST)]
    again = "Run the installer again: it takes them out of Git's index, keeps them on this computer and leaves the removal for you to commit."
    if tracked:
        return check("install.git", "Kept out of Git", "warn",
                     f"{len(tracked)} of MACH's files are tracked by Git on this branch, so an update to MACH shows as a change to the project.", again)
    if ignored.returncode != 0:
        return check("install.git", "Kept out of Git", "warn", "Nothing keeps MACH's files out of Git in this clone.",
                     "Run the installer again: it adds MACH's lines to this clone's .git/info/exclude.")
    return check("install.git", "Kept out of Git", "ok", "MACH's files are kept out of Git on this computer, so updating MACH changes nothing a teammate sees.")


def check_install(project: Path, fix: bool, created: List[str]) -> Tuple[List[Dict[str, str]], Any]:
    factory = project / ".factory"
    if not factory.is_dir():
        return [check("install", "MACH install", "fail", f"MACH is not installed here: {project} has no .factory/ folder.",
                      "Install MACH in this project (the installer, or /mach:init with the plugin).")], None
    results: List[Dict[str, str]] = []
    config, problem = read_json(project / CONFIG)
    if not (project / CONFIG).is_file():
        config = None
        results.append(check("install.config", "Settings file", "fail", f"{CONFIG} is missing.",
                             "Run the installer again; it recreates the settings file without touching anything else."))
    elif problem:
        config = None
        results.append(check("install.config", "Settings file", "fail", f"{CONFIG} {problem}.", f"Correct {CONFIG} by hand so it is a JSON object."))
    elif not isinstance(config, dict):
        config = None
        results.append(check("install.config", "Settings file", "fail", f"{CONFIG} is valid JSON but not an object.", f"Correct {CONFIG} so it is a JSON object."))
    else:
        results.append(check("install.config", "Settings file", "ok", f"{CONFIG} reads as a JSON object."))
    if (project / MANIFEST).is_file():
        manifest, problem = read_json(project / MANIFEST)
        version = manifest.get("version") if isinstance(manifest, dict) else None
        if problem or not isinstance(manifest, dict):
            results.append(check("install.manifest", "Install record", "warn", f"{MANIFEST} {problem or 'is not a JSON object'}.",
                                 "Run the installer again to rewrite its record."))
        else:
            results.append(check("install.manifest", "Install record", "ok", f"MACH {version or '(version not recorded)'} recorded in {MANIFEST}."))
            results.append(check_own_files(project, manifest))
            kept_out = check_kept_out(project)
            if kept_out:
                results.append(kept_out)
    else:
        results.append(check("install.manifest", "Install record", "warn",
                             f"{MANIFEST} is missing, so 'mach-installer status' and 'mach-installer uninstall' cannot tell what was installed.",
                             "Run the installer (or /mach:init with the plugin) again; it writes the record and changes nothing you made."))
    missing = [folder for folder in DATA_DIRS if not (project / folder).is_dir()]
    if missing and fix:
        for folder in missing:
            target = project / folder
            if target.exists():  # a file in the way: never replaced
                continue
            try:
                target.mkdir(parents=True)
            except OSError:
                continue
            created.append(folder)
        missing = [folder for folder in DATA_DIRS if not (project / folder).is_dir()]
    if missing:
        results.append(check("install.folders", "Standard folders", "warn", "Missing: " + ", ".join(f"{m}/" for m in missing) + ".",
                             "Run this check again with --fix to create the missing folders."))
    else:
        done = f" Created: {', '.join(f'{c}/' for c in created)}." if created else ""
        results.append(check("install.folders", "Standard folders", "ok", "All standard folders exist." + done))
    return results, config


def check_rules(project: Path) -> List[Dict[str, str]]:
    results = []
    for name in RULE_FILES:
        # MACH's own guidance is in CLAUDE.local.md since 0.33.0, kept out of Git; a project's CLAUDE.md is its own.
        found = next((n for n in ((name, "CLAUDE.local.md") if name == "CLAUDE.md" else (name,)) if (project / n).is_file()), None)
        if found:
            results.append(check(f"rules.{name}", name, "ok", f"{found} exists."))
        else:
            results.append(check(f"rules.{name}", name, "warn", f"{name} is missing; agents work without the project's rules.",
                                 "Run the installer again; it seeds REVIEW.md and AGENTS.md and puts MACH's section in CLAUDE.local.md."))
    return results


def check_adr_baseline(project: Path, config: Any) -> List[Dict[str, str]]:
    """Whether every required topic (adr.required_topics) has an accepted ADR on the main branch; reads only."""
    try:
        import importlib.util
        skills = Path(__file__).resolve().parent.parent.parent
        script = next(folder / "scripts" / "adr.py" for folder in (skills / "mach-intent", skills / "intent") if (folder / "scripts" / "adr.py").is_file())
        spec = importlib.util.spec_from_file_location("mach_adr_for_doctor", script)
        adr = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(adr)
        found = adr.coverage(project, config if isinstance(config, dict) else {})
    except Exception as exc:  # noqa: BLE001  (a check that cannot run says so)
        return [check("adr.baseline", "Architecture decision baseline", "not_checked", f"It could not be checked ({exc.__class__.__name__}).")]
    if not found["required"]:
        return [check("adr.baseline", "Architecture decision baseline", "ok", "This project requires no topic (adr.required_topics is empty).")]
    if found["missing"]:
        return [check("adr.baseline", "Architecture decision baseline", "warn",
                      f"No accepted ADR on the main branch covers: {', '.join(found['missing'])}. No ticket is planned until each is covered.",
                      f"Draft them with {adr.baseline_command()}, from the repository and any technical documents you already have, "
                      "then accept and commit them by pull request.")]
    return [check("adr.baseline", "Architecture decision baseline", "ok", f"Every required topic has an accepted ADR ({', '.join(found['required'])}).")]


def check_audit(project: Path) -> List[Dict[str, str]]:
    path = project / AUDIT_REPORT
    if not path.is_file():
        return [check("audit", "Readiness audit", "warn", "No readiness audit has been run, so no station will build yet.",
                      "Run the audit station (/mach-audit) when you are ready.")]
    report, problem = read_json(path)
    if problem or not isinstance(report, dict):
        return [check("audit", "Readiness audit", "warn", f"{AUDIT_REPORT} {problem or 'is not a JSON object'}.", "Run the audit station (/mach-audit) again.")]
    tier, score = report.get("readiness_tier"), report.get("readiness_score")
    if tier in ("Gold", "Silver"):
        return [check("audit", "Readiness audit", "ok", f"Last audit: {tier} ({score} points). Whether it is current is decided by the audit gate.")]
    if tier:
        return [check("audit", "Readiness audit", "warn", f"Last audit: {tier} ({score} points); autonomous building is blocked.",
                      "Work through the repository-hardening ticket, then run the audit station again.")]
    return [check("audit", "Readiness audit", "warn", f"{AUDIT_REPORT} records no tier.", "Run the audit station (/mach-audit) again.")]


def check_caches(project: Path) -> List[Dict[str, str]]:
    """For each package manager the project uses: whether its usual cache can be written from here, and where MACH points it
    for the commands its stations run when it cannot (command_env.py); then the extra variables of commands.env."""
    title = "Package caches"
    try:
        import importlib.util
        skills = Path(__file__).resolve().parent.parent.parent
        script = next(f / "scripts" / "command_env.py" for f in (skills / "mach-intent", skills / "intent") if (f / "scripts" / "command_env.py").is_file())
        spec = importlib.util.spec_from_file_location("mach_command_env_for_doctor", script)
        command_env = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(command_env)
        rows = command_env.plan(project)
        given, problems = command_env.read_setting(project)
    except Exception as exc:  # noqa: BLE001  (a check that cannot run says so)
        return [check("caches", title, "not_checked", f"It could not be checked ({exc.__class__.__name__}).")]
    results = []
    for row in rows:
        name, variable = row["tool"], row["variable"]
        usual = command_env.shown(row["usual"], project) if row["usual"] is not None else None
        id_ = f"caches.{row['key']}"
        if row["action"] == "yours":
            results.append(check(id_, f"{name} cache", "ok", f"You set {variable or 'its location'} yourself; MACH leaves it as it is."))
        elif row["action"] == "setting":
            results.append(check(id_, f"{name} cache", "ok", f"{command_env.SETTING} in {CONFIG} sets it for MACH's commands."))
        elif row["writable"] is None:
            results.append(check(id_, f"{name} cache", "ok", f"{usual} is there already and is used as it is."))
        elif row["writable"]:
            results.append(check(id_, f"{name} cache", "ok", f"{usual} can be written from here; MACH sets nothing for it."))
        elif row["action"] == "moved":
            results.append(check(id_, f"{name} cache", "ok",
                                 f"{usual} cannot be written from here, {command_env.WHY}. For the commands its stations run, MACH sets "
                                 f"{variable} to {command_env.shown(row['to'], project)}; your own settings are not changed."
                                 + (f" {row['note']}" if row["note"] else "")))
        else:
            results.append(check(id_, f"{name} cache", "warn", f"{usual} cannot be written from here, {command_env.WHY}, and MACH does not move it.",
                                 row["suggest"]))
    if given:
        shown = ", ".join(f"{name}=" + ("(not shown)" if command_env.CREDENTIAL_NAME_RE.search(name) else value) for name, value in sorted(given.items()))
        notes = command_env.setting_notes(given)
        results.append(check("caches.setting", f"Extra variables ({command_env.SETTING})", "ok",
                             f"Given to every command MACH's stations run. A command's own leading VAR=value wins over them, and they win "
                             f"over your own environment and over what MACH would choose: {shown}."
                             + (" " + " ".join(notes) if notes else "")))
    if problems:
        results.append(check("caches.setting.problems", f"Extra variables ({command_env.SETTING})", "warn", " ".join(problems),
                             f"Correct {command_env.SETTING} in {CONFIG}: a map of variable names to text values."))
    return results


# Claude Code's sandbox never lets a command write these in the working folder, and no allow rule lifts it (its documentation
# lists the editor folders, Git's own settings files and the shell's startup files). A ticket's checkout already leaves out
# .claude and .mcp.json for that reason (workspace.py). A project that commits one of the others still builds, but inside the
# sandbox Git cannot put that file in a ticket's checkout, where it then shows as deleted though the branch holds it.
SANDBOX_FOLDERS = (".vscode", ".idea")
SANDBOX_FILES = (".gitmodules", ".gitconfig", ".bashrc", ".bash_profile", ".zshrc", ".zprofile", ".profile", ".ripgreprc")


def check_sandbox_paths(project: Path) -> List[Dict[str, str]]:
    """Which committed paths Claude Code's sandbox will not let Git write into a ticket's checkout. Reads Git only; one row, and
    none when the project commits no such path."""
    code, out, _ = run(["git", "ls-files", "-z"], project, 30)
    if code != 0:
        return []
    found: List[str] = []
    for name in out.split("\0"):
        parts = name.split("/")
        hit = next((part for part in parts[:-1] if part in SANDBOX_FOLDERS), None)
        label = "/".join(parts[:parts.index(hit) + 1]) + "/" if hit else (name if parts[-1] in SANDBOX_FILES else None)
        if label and label not in found:
            found.append(label)
    if not found:
        return []
    shown = ", ".join(found[:6]) + (f" and {len(found) - 6} more" if len(found) > 6 else "")
    return [check("workspace.sandbox_paths", "Paths the sandbox protects", "warn",
                  f"This project commits {shown}. Claude Code's sandbox never lets a command write these, so when a ticket's checkout "
                  "is made or brought up to date inside the sandbox, Git cannot put them there. They then show in that checkout as "
                  "deleted, though the branch still holds them unchanged. Nothing is lost, and cleanup does not stop for them.",
                  "Nothing needs doing for MACH. If a ticket's checkout cannot be made at all, what Git said names the file it could not write.")]


def check_slow_commands(project: Path, config: Any) -> List[Dict[str, str]]:
    """One row for each of the project's build, test and lint commands that defeats its own tool's caches (the audit
    station's slow_commands.py, which reads the command and one level into the make target or package script it runs,
    and runs nothing). Advice only: a warning with the fix. A command with nothing to say gets no row."""
    try:
        import importlib.util
        skills = Path(__file__).resolve().parent.parent.parent
        script = next(f / "scripts" / "slow_commands.py" for f in (skills / "mach-audit", skills / "audit") if (f / "scripts" / "slow_commands.py").is_file())
        spec = importlib.util.spec_from_file_location("mach_slow_commands_for_doctor", script)
        slow = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(slow)
        report = read_json(project / AUDIT_REPORT)[0] if (project / AUDIT_REPORT).is_file() else None
        found = slow.for_project(project, slow.project_commands(project, config, report))
    except Exception as exc:  # noqa: BLE001  (a check that cannot run says so)
        return [check("commands.caches", "Project commands and caches", "not_checked", f"It could not be checked ({exc.__class__.__name__}).")]
    results = []
    for kind in slow.KINDS:
        own = [item for item in found if item["kind"] == kind]
        if not own:
            continue
        command = own[0]["command"]
        lines = sorted({item["instead"] for item in own if item["instead"] and not item["where"]})
        if lines:
            section = next((name for name in ("build", "audit") if isinstance(config, dict) and isinstance(config.get(name), dict)
                            and isinstance(config[name].get("commands"), dict) and config[name]["commands"].get(kind) == command), None)
            fix = f"Write `{lines[0]}` as the {slow.LABELS[kind]}" + (f" ({section}.commands.{kind} in {CONFIG})." if section else ".")
        else:
            places = sorted({(item["where"], item["instead"]) for item in own if item["where"]})
            fix = " ".join(f"In {where}, write `{instead}`." if instead else f"Take the step out of {where}." for where, instead in places) \
                or "Take the flag out of the command."
        results.append(check(f"commands.caches.{kind}", f"{slow.LABELS[kind].capitalize()} and caches", "warn",
                             " ".join(item["says"] for item in own) + " Nothing is refused because of this.",
                             fix + " MACH runs again any test whose code changed; it needs none of these flags."))
    return results


# 0.50.0: how long each test file takes, from the whole runs the build station recorded (build.json's whole_suite.slowest, the
# finish's tests.slowest in build-report.json, and the slow_tests of finished tickets in .factory/archive/runs.jsonl).
SLOW_RECENT_RUNS = 5
SLOW_SHOWN = 5
SLOW_SUGGEST_MOST = 3


def recorded_slow_runs(project: Path) -> List[Dict[str, Any]]:
    """The most recent recorded whole run of each ticket that has one, newest first, at most SLOW_RECENT_RUNS: {ticket, at, seconds, files}."""
    def usable(found: Any) -> bool:
        return isinstance(found, dict) and isinstance(found.get("seconds"), (int, float)) and found["seconds"] > 0 and isinstance(found.get("files"), list)

    runs: Dict[str, Dict[str, Any]] = {}

    def keep(ticket: str, at: Any, found: Any) -> None:
        if usable(found) and (ticket not in runs or str(at or "") > str(runs[ticket]["at"] or "")):
            files = [item for item in found["files"] if isinstance(item, dict) and isinstance(item.get("file"), str)
                     and isinstance(item.get("seconds"), (int, float))]
            runs[ticket] = {"ticket": ticket, "at": at, "seconds": float(found["seconds"]), "files": files}

    try:
        lines = (project / ".factory" / "archive" / "runs.jsonl").read_text(encoding="utf-8", errors="replace").splitlines()
    except OSError:
        lines = []
    for line in lines:
        try:
            record = json.loads(line)
        except ValueError:
            continue
        if isinstance(record, dict) and isinstance(record.get("ticket_id"), str):
            keep(record["ticket_id"], record.get("closed_at"), record.get("slow_tests"))
    for folder in sorted((project / ".factory" / "worktrees").glob("*/")):
        build = read_json(folder / "build.json")[0]
        report = read_json(folder / "build-report.json")[0]
        whole = build.get("whole_suite") if isinstance(build, dict) and isinstance(build.get("whole_suite"), dict) else {}
        found = whole.get("slowest")
        keep(folder.name, found.get("at") if isinstance(found, dict) else None, found)
        tests = report.get("tests") if isinstance(report, dict) and isinstance(report.get("tests"), dict) else {}
        keep(folder.name, report.get("finished_at") if isinstance(report, dict) else None, tests.get("slowest"))
    return sorted(runs.values(), key=lambda run: str(run["at"] or ""), reverse=True)[:SLOW_RECENT_RUNS]


def seconds_words(seconds: float) -> str:
    return (f"{seconds:.1f}".rstrip("0").rstrip(".") if seconds < 10 else str(int(round(seconds)))) + " s"


def check_slow_tests(project: Path, config: Any) -> List[Dict[str, str]]:
    """The slowest test files and their share of a whole run, from the most recent whole runs the build station recorded across the
    project's tickets; no row when none was recorded. When a few files take more than half of a whole run, a warning suggests listing
    them under build.heavy_tests, with the exact setting text. It never changes the setting."""
    runs = recorded_slow_runs(project)
    if not runs:
        return []
    seen: Dict[str, List[Tuple[float, float]]] = {}
    for run in runs:
        for item in run["files"]:
            seen.setdefault(item["file"], []).append((float(item["seconds"]), run["seconds"]))
    average = {name: (sum(s for s, _ in pairs) / len(pairs), sum(t for _, t in pairs) / len(pairs), sum(s / t for s, t in pairs) / len(pairs), len(pairs))
               for name, pairs in seen.items()}
    ranked = sorted(average.items(), key=lambda pair: (-pair[1][2], pair[0]))
    count = len(runs)
    shown = "; ".join(f"`{name}`: {seconds_words(took)} of {seconds_words(total)} ({int(round(100 * share))}%"
                      + (f", in {times} of {count} runs" if count > 1 else "") + ")" for name, (took, total, share, times) in ranked[:SLOW_SHOWN])
    detail = (f"From the last whole run of {count} ticket{'s' if count != 1 else ''}, the slowest test files and their share of a whole run: "
              f"{shown}.")
    build = config.get("build") if isinstance(config, dict) and isinstance(config.get("build"), dict) else {}
    listed = build.get("heavy_tests") if isinstance(build.get("heavy_tests"), list) else []
    globs = [glob for item in listed for glob in ([item] if isinstance(item, str) else (item.get("tests") or []) if isinstance(item, dict) else [])
             if isinstance(glob, str)]
    import fnmatch
    fresh = [(name, values) for name, values in ranked if not any(fnmatch.fnmatchcase(name, glob.strip()) for glob in globs)]
    chosen, share = [], 0.0
    for name, values in fresh[:SLOW_SUGGEST_MOST]:
        chosen.append(name)
        share += values[2]
        if share > 0.5:
            break
    if share <= 0.5 or not chosen:
        return [check("tests.slow", "Slow test files", "ok", detail)]
    setting = json.dumps({"build": {"heavy_tests": [*listed, *chosen]}})
    return [check("tests.slow", "Slow test files", "warn",
                  detail + f" {len(chosen)} file{'s' if len(chosen) != 1 else ''} take{'s' if len(chosen) == 1 else ''} more than half of a whole run.",
                  f"To run {'them' if len(chosen) != 1 else 'it'} less often, list {'them' if len(chosen) != 1 else 'it'} under build.heavy_tests in "
                  f"{CONFIG}: {setting} (merged into the build settings you have). Checkpoint runs then leave {'them' if len(chosen) != 1 else 'it'} "
                  "out unless a task changes what they guard; the finish, verification, the merge and release qualification still run "
                  "everything. MACH never changes this setting itself.")]


# The verify station's browser.py, which really starts a browser for a moment (tests replace these two, so none is started).
BROWSER_LAUNCH = None
BROWSER_WHICH = None
SCREEN_APP_TYPES = ("web", "desktop", "mobile")


def project_app_types(project: Path, config: Any) -> List[str]:
    """The app types this project builds, where they can be told: the setting, then the open tickets' plans."""
    found = []
    if isinstance(config, dict) and isinstance(config.get("app_type"), str):
        found.append(config["app_type"])
    folder = project / ".factory" / "worktrees"
    for path in sorted(folder.glob("*/cell.json")) if folder.is_dir() else []:
        cell, _ = read_json(path)
        if isinstance(cell, dict) and isinstance(cell.get("app_type"), str):
            found.append(cell["app_type"])
    return sorted(set(found))


def check_screen(project: Path, config: Any) -> List[Dict[str, str]]:
    """For a project that builds web apps: whether a browser can be started here, by the
    verify station's own check. A note, never a failure. Nothing when the app type cannot be told."""
    # Only for web: the check for a desktop or mobile app takes a real picture of this screen or a device, which doctor never does.
    if "web" not in project_app_types(project, config):
        return []
    kind = "web"
    title = "Screenshots in verification"
    verify = config.get("verify") if isinstance(config, dict) and isinstance(config.get("verify"), dict) else {}
    if isinstance(verify.get("required_evidence"), dict) and isinstance(verify["required_evidence"].get(kind), list):
        return [check("screen", title, "ok", f"verify.required_evidence in {CONFIG} names the evidence for {kind} changes; MACH does not try a browser.")]
    if verify.get("screen_evidence") == "never":
        return [check("screen", title, "ok", f"verify.screen_evidence is 'never' in {CONFIG}: {kind} changes are verified without screenshots.")]
    try:
        import importlib.util
        skills = Path(__file__).resolve().parent.parent.parent
        script = next(f / "scripts" / "browser.py" for f in (skills / "mach-verify", skills / "verify") if (f / "scripts" / "browser.py").is_file())
        spec = importlib.util.spec_from_file_location("mach_browser_for_doctor", script)
        browser = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(browser)
        found = browser.check(kind, project, launch=BROWSER_LAUNCH, which=BROWSER_WHICH, timeout=15)
    except Exception as exc:  # noqa: BLE001  (a check that cannot run says so)
        return [check("screen", title, "not_checked", f"It could not be checked ({exc.__class__.__name__}).")]
    if found["can_capture"]:
        return [check("screen", title, "ok", f"A headless browser starts here, so {kind} changes are verified with screenshots."
                      if kind == "web" else f"The screen can be captured here, so {kind} changes are verified with screenshots.")]
    lead = "A browser cannot be started here" if kind == "web" else "The app's screen cannot be captured here"
    required = verify.get("screen_evidence") == "require"
    return [check("screen", title, "ok",
                  f"{lead}; {kind} changes are verified without screenshots. ({found['words'][:1].upper()}{found['words'][1:]}.)"
                  if not required else
                  f"{lead} ({found['words']}), and verify.screen_evidence is 'require' in {CONFIG}, so {kind} changes wait for a person at "
                  "verification. Set it to 'prefer' to verify them from logs and saved pages here.")]


def check_hosts(project: Path) -> List[Dict[str, str]]:
    results = []
    for dest, what in HOSTS:
        name = Path(dest).name
        path = project / dest
        if path.is_file() and os.access(path, os.X_OK):
            results.append(check(f"hosts.{name}", name, "ok", f"{dest} is present and can run ({what})."))
        elif path.is_file():
            results.append(check(f"hosts.{name}", name, "warn", f"{dest} is present but cannot be run.",
                                 "Run the installer again to fetch a fresh copy."))
        else:
            results.append(check(f"hosts.{name}", name, "warn", f"{dest} is not installed, so {what} cannot open in a browser; the terminal still works.",
                                 "Run the installer again on a supported machine (macOS on Apple silicon, Linux) to fetch it."))
    return results


def native_machine() -> bool:
    """Whether MACH publishes its native program for this machine: macOS on Apple silicon (bin/mach-installer's NATIVE.builds)."""
    return platform.system() == "Darwin" and platform.machine().lower() in ("arm64", "aarch64")


def installed_release(project: Path) -> Optional[str]:
    """The MACH release whose programs belong here, as app.py's installed_version reads it: the plugin's (or checkout's)
    version, else the project's install record."""
    try:
        return json.loads((Path(__file__).resolve().parents[3] / ".claude-plugin" / "plugin.json").read_text(encoding="utf-8"))["version"]
    except (OSError, ValueError, KeyError, TypeError, IndexError):
        pass
    manifest, _ = read_json(project / MANIFEST)
    return manifest.get("version") if isinstance(manifest, dict) else None


def is_script(path: Path) -> bool:
    """Whether a file starts with '#!', as the installer from before 0.50.0 does (bin/mach-installer's is_script)."""
    try:
        with open(str(path), "rb") as handle:
            return handle.read(2) == b"#!"
    except OSError:
        return False


def native_ask(path: Path, *argv: str) -> Tuple[Optional[str], str]:
    """Run the native program with `argv` and a time limit: (what went wrong, as the end of a sentence that starts with
    its path, or None; what it printed)."""
    asked = " ".join(argv)
    try:
        done = subprocess.run([str(path), *argv], capture_output=True, text=True, timeout=NATIVE_TIMEOUT, check=False)
    except subprocess.TimeoutExpired:
        return f"did not answer within {NATIVE_TIMEOUT:g} seconds when asked `{asked}`", ""
    except (OSError, subprocess.SubprocessError, ValueError) as exc:
        return f"could not be run ({getattr(exc, 'strerror', None) or exc.__class__.__name__})", ""
    if done.returncode < 0:
        import signal
        try:
            name = signal.Signals(-done.returncode).name
        except ValueError:
            name = f"signal {-done.returncode}"
        return f"was stopped by the system ({name}) when asked `{asked}`", ""
    if done.returncode != 0:
        return f"exited with status {done.returncode} when asked `{asked}`", ""
    return None, done.stdout


def native_answer(project: Path, release: str) -> Tuple[Optional[str], List[str]]:
    """What is wrong with the native program as a whole, as the end of a sentence that starts with its path (None when
    `mach --version` prints 'mach <release>' on its first line, or 'mach dev' for a copy the install record says was built
    in a MACH checkout, and `mach stations` prints a JSON list of station names), and the stations it lists."""
    path = project / NATIVE_DEST
    problem, said = native_ask(path, "--version")
    if problem:
        return problem, []
    words = (said.splitlines() or [""])[0].split()
    if words != ["mach", release]:
        manifest, _ = read_json(project / MANIFEST)
        record = manifest.get("programs", {}).get(NATIVE_DEST, {}) if isinstance(manifest, dict) else {}
        local = words == ["mach", "dev"] and isinstance(record, dict) and record.get("source") == NATIVE_LOCAL
        if not local:
            if len(words) == 2 and words[0] == "mach":
                return f"is the program for MACH {words[1][:40]}, not for MACH {release}", []
            return f"did not answer as mach {release} when asked `--version`", []
    problem, said = native_ask(path, "stations")
    if problem:
        return problem, []
    try:
        stations = json.loads(said)
    except ValueError:
        stations = None
    if not isinstance(stations, list) or not all(isinstance(name, str) for name in stations):
        return "did not answer `stations` with a list of station names", []
    return None, stations


def off_reason(path: Path) -> str:
    """The sentence /mach doctor wrote in a switch file, ending with a full stop."""
    try:
        said = " ".join(path.read_text(encoding="utf-8", errors="replace").split())[:300]
    except OSError:
        said = ""
    return (said if said.endswith(".") else f"{said}.") if said else f".factory/bin/{path.name} gives no reason."


def check_native(project: Path, fix: bool) -> List[Dict[str, str]]:
    """MACH's native program, on macOS on Apple silicon where it is installed: it must answer as the installed release
    and list its stations. With --fix, a problem with the program switches it off (NATIVE_OFF, one plain sentence saying
    what was found and when), so every station runs in Python; a program that answers correctly again is switched back on
    (NATIVE_OFF and every mach.<station>.off are removed). A station MACH expects natively that the program does not list
    is said plainly. The installer from before 0.50.0, left at the same path, is never run."""
    path = project / NATIVE_DEST
    if not native_machine() or not path.is_file():
        return []
    title = "Native program"
    if is_script(path):
        return [check("native", title, "warn", f"{NATIVE_DEST} is MACH's installer from before 0.50.0, not the native program, so every "
                      "station runs in Python here.", "Run MACH's installer again: it is now .factory/bin/mach-installer, and the "
                      "install puts this release's native program in the old one's place.")]
    release = installed_release(project)
    if not release:
        return [check("native", title, "not_checked", f"MACH's installed version could not be read, so {NATIVE_DEST} could not be checked.",
                      "Run MACH's installer again; it records the installed version.")]
    off = project / NATIVE_OFF
    station_offs = sorted(path.parent.glob("mach.*.off"))
    problem, stations = native_answer(project, release)
    refetch = "Run MACH's installer again to fetch the native program for this release"
    back_on = ""
    if problem is None and fix and (off.exists() or station_offs):
        gone = [item for item in [off, *station_offs] if item.exists()]
        for item in gone:
            item.unlink()
        back_on = (f"{NATIVE_DEST} answers as MACH {release} again, so it is switched back on: "
                   f"{', '.join(item.name for item in gone)} {'was' if len(gone) == 1 else 'were'} removed. ")
        station_offs = []
    if off.exists():
        detail = f"Every station runs in Python here because the native program is switched off. {off_reason(off)}"
        if problem is None:
            return [check("native", title, "warn", f"{detail} {NATIVE_DEST} now answers as MACH {release}.",
                          "Run this check again with --fix to switch the native program back on.")]
        return [check("native", title, "warn", f"{detail} {NATIVE_DEST} still {problem}.",
                      f"{refetch}, then run this check again with --fix to switch it back on. Until then every station works in Python.")]
    if problem is not None:
        found = f"{NATIVE_DEST} {problem}"
        if not fix:
            return [check("native", title, "warn", f"{found}, so the stations it runs may fail here.",
                          f"Run this check again with --fix to switch it off, so every station runs in Python here. {refetch}.")]
        from datetime import datetime, timezone
        when = datetime.now(timezone.utc).strftime("%Y-%m-%d at %H:%M UTC")
        try:
            off.write_text(f"On {when}, /mach doctor found that {found}, so it switched the native program off.\n", encoding="utf-8")
        except OSError as exc:
            return [check("native", title, "warn", f"{found}, and it could not be switched off ({exc.strerror or exc.__class__.__name__}).",
                          f"Check that {path.parent} can be written, then run this check again with --fix. {refetch}.")]
        return [check("native", title, "warn", f"{found}. It is switched off now ({NATIVE_OFF}), so every station runs in Python here.",
                      f"{refetch}, then run this check again with --fix to switch it back on.")]
    off_names = {item.name[len("mach."):-len(".off")]: item for item in station_offs}
    native = [name for name in stations if name not in off_names]
    runs = f"it runs the {', '.join(native)} station{'s' if len(native) != 1 else ''}; every other station runs in Python" if native \
        else "it runs no station here; every station runs in Python"
    rows = [check("native", title, "ok", f"{back_on}The native program is in use here ({NATIVE_DEST}, MACH {release}): {runs}.")]
    for name, item in sorted(off_names.items()):
        rows.append(check(f"native.{name}", f"Native program: {name}", "warn",
                          f"The {name} station runs in Python here because it is switched off for the native program. {off_reason(item)}",
                          f"The native program answers correctly now: run this check again with --fix to switch the {name} station back on."))
    for name in NATIVE_STATIONS:
        if name not in stations:
            rows.append(check(f"native.{name}", f"Native program: {name}", "warn",
                              f"{NATIVE_DEST} does not list the {name} station, so the {name} station runs in Python here; there is nothing to switch off.",
                              f"Nothing needs doing: the {name} station works in Python. {refetch} if it should list it."))
    return rows


def check_native_factory(project: Path) -> List[Dict[str, str]]:
    """Where the Factory is enabled here and its stored list of allowed tools lacks a native station's rule (the list a person
    enabled holds the rules for the stations that were native then), the Factory's background runs use Python for that station.
    Said with what changes it; nothing is changed here (the authorization is read through policy.read only)."""
    if not (project / NATIVE_DEST).is_file():
        return []
    sys.path.insert(0, str(Path(__file__).resolve().parent))
    import policy
    said = policy.native_in_python(project, policy.read(project))
    if not said:
        return []
    return [check("native.factory", "Native program in the Factory's runs", "warn", said["in_words"],
                  "Run /mach factory start to enable the Factory again, so its background runs use the native program. "
                  "Nothing else needs doing: until then they work in Python.")]


def check_remote(project: Path) -> List[Dict[str, str]]:
    program = shutil.which("git")
    if not program:
        return [check("remote", "Git remote", "not_checked", "Git is not available to ask.", "")]
    code, out, err = run([program, "remote", "get-url", "origin"], project, GIT_TIMEOUT)
    if code is None:
        return [check("remote", "Git remote", "not_checked", f"'git remote get-url origin' {err}.", "")]
    if code == 0 and out.strip():
        return [check("remote", "Git remote", "ok", "The project has a remote named origin.")]
    return [check("remote", "Git remote", "warn", "No remote: pull-request merge and Product Studio's send are unavailable.",
                  "Add a remote with 'git remote add origin <url>' if you want pull requests.")]


def github_repo(project: Path) -> Optional[str]:
    """OWNER/REPO when origin is a github.com address, else None. The URL itself is never kept or shown."""
    program = shutil.which("git")
    if not program:
        return None
    code, out, _ = run([program, "config", "--get", "remote.origin.url"], project, GIT_TIMEOUT)
    if code != 0:
        return None
    url = out.strip()
    match = (re.match(r"^(?:https?|ssh|git)://(?:[^/@]*@)?github\.com(?::\d+)?/([^/\s]+)/([^/\s]+?)(?:\.git)?/?$", url, re.I)
             or re.match(r"^(?:[^/@\s]+@)?github\.com:([^/\s]+)/([^/\s]+?)(?:\.git)?/?$", url, re.I))
    if not match or not all(re.match(r"^[A-Za-z0-9._-]+$", part) for part in match.groups()):
        return None
    return f"{match.group(1)}/{match.group(2)}"


def check_requests(project: Path, config: Any, gh_state: Dict[str, Any]) -> List[Dict[str, str]]:
    """GitHub Issues as requests. Runs only for a github.com origin; read-only; creates nothing."""
    repo = github_repo(project)
    if repo is None:
        return []
    title = "Requests"
    tickets = config.get("tickets") if isinstance(config, dict) else None
    github = tickets.get("github") if isinstance(tickets, dict) else None
    github = github if isinstance(github, dict) else {}
    results: List[Dict[str, str]] = []
    path = shutil.which("gh")
    ready = False
    if not path:
        results.append(check("requests.signin", f"{title}: sign-in", "not_checked", f"The GitHub CLI ('gh') is not on PATH, so {repo} cannot be asked.",
                             "Install the GitHub CLI and run 'gh auth login' to use GitHub Issues as requests."))
    else:
        if "auth" not in gh_state:
            code, out, err = run([path, "auth", "status", "--hostname", GH_HOST], project, GH_TIMEOUT)
            gh_state["auth"] = (code, (out + "\n" + err).lower())
        code, lowered = gh_state["auth"]
        if code is None:
            results.append(check("requests.signin", f"{title}: sign-in", "not_checked", "'gh auth status' did not answer.",
                                 "Run 'gh auth status' yourself when the network is available."))
        elif code == 0:
            ready = True
            results.append(check("requests.signin", f"{title}: sign-in", "ok", f"The GitHub CLI is signed in; requests would be read from {repo}."))
        elif any(word in lowered for word in NETWORK_WORDS):
            results.append(check("requests.signin", f"{title}: sign-in", "not_checked", "GitHub could not be reached to check the sign-in.",
                                 "Run 'gh auth status' yourself when the network is available."))
        else:
            results.append(check("requests.signin", f"{title}: sign-in", "warn", f"The GitHub CLI is not signed in, so requests in {repo} cannot be read.",
                                 "Run 'gh auth login', then 'gh auth status' to confirm."))
    skipped = "Needs the GitHub CLI signed in first."
    request_label = github.get("request_label")
    request_label = request_label if isinstance(request_label, str) and request_label.strip() else "mach:request"
    wanted = [request_label, "mach:slice", "mach:ready", "mach:building", "mach:question", "mach:shipped"]
    if not ready:
        results.append(check("requests.labels", f"{title}: labels", "not_checked", skipped, ""))
    else:
        code, out, err = run([path, "label", "list", "--repo", repo, "--limit", "200", "--json", "name"], project, GH_TIMEOUT)
        names = None
        if code == 0:
            try:
                data = json.loads(out)
                if isinstance(data, list):
                    names = {item.get("name") for item in data if isinstance(item, dict)}
            except ValueError:
                names = None
        if names is None:
            why = err if code is None else "could not list the labels"
            results.append(check("requests.labels", f"{title}: labels", "not_checked", f"{repo}: 'gh label list' {why}.",
                                 "Run 'gh label list' yourself when the network is available."))
        else:
            missing = [name for name in wanted if name not in names]
            if missing:
                lines = "\n".join(f"    gh label create {shlex.quote(name)} --repo {repo}" for name in missing)
                results.append(check("requests.labels", f"{title}: labels", "warn", f"{repo} lacks the label(s): {', '.join(missing)}.",
                                     f"To create them now, run these yourself (the doctor creates none; Product Studio and the Factory add a missing label of their own when they first need it, and never the request label):\n{lines}"))
            else:
                results.append(check("requests.labels", f"{title}: labels", "ok", f"The request label and MACH's slice labels exist in {repo}."))
    if not ready:
        results.append(check("requests.permission", f"{title}: permission", "not_checked", skipped, ""))
    else:
        code, out, err = run([path, "api", "user", "--jq", ".login"], project, GH_TIMEOUT)
        login = out.strip()
        if code != 0 or not re.match(r"^[A-Za-z0-9-]+$", login):
            results.append(check("requests.permission", f"{title}: permission", "not_checked", "The signed-in account's name could not be read.",
                                 "Run 'gh api user' yourself when the network is available."))
        else:
            code, out, err = run([path, "api", f"repos/{repo}/collaborators/{login}/permission", "--jq", ".permission"], project, GH_TIMEOUT)
            level = out.strip().lower()
            if code != 0:
                results.append(check("requests.permission", f"{title}: permission", "not_checked",
                                     f"This account's permission on {repo} could not be read.",
                                     "Check that the account can see the repository."))
            elif level in ("admin", "write", "maintain"):
                results.append(check("requests.permission", f"{title}: permission", "ok",
                                     f"This account can write to {repo}, so it can confirm who labelled a request."))
            elif level in ("read", "none", "triage"):
                results.append(check("requests.permission", f"{title}: permission", "warn",
                                     f"This account has {level} access to {repo}: requests can be listed but this account may not be able to confirm who labelled them, or to send.",
                                     "Sign in with an account that has write access ('gh auth login')."))
            else:
                results.append(check("requests.permission", f"{title}: permission", "not_checked", f"This account's permission on {repo} was not recognised.", ""))
    accounts = github.get("monitor_accounts")
    if accounts is not None:
        bad = not isinstance(accounts, list) or any(
            not (isinstance(a, dict) and isinstance(a.get("login"), str) and a.get("login")
                 and isinstance(a.get("id"), int) and not isinstance(a.get("id"), bool)) for a in accounts)
        if bad:
            results.append(check("requests.monitors", f"{title}: monitoring accounts", "fail",
                                 "A monitoring account is matched on its numeric id; add it.",
                                 "Write each entry in tickets.github.monitor_accounts of .factory/config.json as {\"login\": \"name\", \"id\": 12345}."))
        else:
            results.append(check("requests.monitors", f"{title}: monitoring accounts", "ok", f"{len(accounts)} monitoring account(s), each with a login and a numeric id."))
    return results


PROTECTION_FIX = ("On GitHub, protect {branch} (Settings, then Branches or Rules): require a pull request, require status checks to pass, "
                  "and require branches to be up to date before merging. Then GitHub refuses a merge onto a {branch} that moved since the "
                  "checks ran. The doctor changes no setting.")


def integration_branch(project: Path, config: Any) -> str:
    """The branch tickets land on, as the merge station reads it: merge.into, origin's default branch, else main."""
    merge = config.get("merge") if isinstance(config, dict) else None
    named = merge.get("into") if isinstance(merge, dict) else None
    if isinstance(named, str) and re.match(r"^[A-Za-z0-9._/-]{1,200}$", named.strip()):
        return named.strip()
    program = shutil.which("git")
    if program:
        code, out, _ = run([program, "symbolic-ref", "--short", "refs/remotes/origin/HEAD"], project, GIT_TIMEOUT)
        if code == 0 and out.strip().startswith("origin/"):
            return out.strip().split("/", 1)[1]
    return "main"


def protection_from_rules(data: Any) -> Optional[Tuple[bool, bool]]:
    """(up to date required, checks required) from the branch's active rules (rulesets), or None if not a list."""
    if not isinstance(data, list):
        return None
    strict = checks = False
    for rule in data:
        if isinstance(rule, dict) and rule.get("type") == "required_status_checks":
            params = rule.get("parameters") if isinstance(rule.get("parameters"), dict) else {}
            strict = strict or params.get("strict_required_status_checks_policy") is True
            checks = checks or bool(params.get("required_status_checks"))
    return strict, checks


def check_merge_protection(project: Path, config: Any, gh_state: Dict[str, Any]) -> List[Dict[str, str]]:
    """M20 A2: whether GitHub refuses a merge onto an integration branch that moved since the checks ran. Read-only: two
    `gh api` reads (the branch's active rules, then its classic protection). Runs only for a github.com origin."""
    repo = github_repo(project)
    if repo is None:
        return []
    branch = integration_branch(project, config)
    title = f"Merge protection on {branch}"
    fix = PROTECTION_FIX.format(branch=branch)
    path = shutil.which("gh")
    if not path:
        return [check("merge.protection", title, "not_checked", f"The GitHub CLI ('gh') is not on PATH, so {repo}'s settings for {branch} cannot be read.", fix)]
    if "auth" not in gh_state:
        code, out, err = run([path, "auth", "status", "--hostname", GH_HOST], project, GH_TIMEOUT)
        gh_state["auth"] = (code, (out + "\n" + err).lower())
    if gh_state["auth"][0] != 0:
        return [check("merge.protection", title, "not_checked", "Needs the GitHub CLI signed in first.", fix)]
    code, out, _ = run([path, "api", f"repos/{repo}/rules/branches/{branch}"], project, GH_TIMEOUT)
    try:
        ruled = protection_from_rules(json.loads(out)) if code == 0 else None
    except ValueError:
        ruled = None
    if ruled == (True, True):
        return [check("merge.protection", title, "ok", f"{repo} requires {branch} to be up to date and its checks to pass before a merge (a ruleset).")]
    code, out, err = run([path, "api", f"repos/{repo}/branches/{branch}/protection/required_status_checks"], project, GH_TIMEOUT)
    if code is None:
        return [check("merge.protection", title, "not_checked", f"'gh api' {err}.", fix)]
    if code != 0:
        if "branch not protected" in (out + "\n" + err).lower() or "required status checks not enabled" in (out + "\n" + err).lower():
            missing = "is not protected" if "branch not protected" in (out + "\n" + err).lower() else "requires no status checks"
            return [check("merge.protection", title, "warn",
                          f"{branch} in {repo} {missing}, so GitHub can merge a pull request onto a {branch} that moved since its checks ran.", fix)]
        return [check("merge.protection", title, "not_checked",
                      f"{repo}'s protection for {branch} could not be read (reading it needs admin access to the repository).", fix)]
    try:
        data = json.loads(out)
    except ValueError:
        data = None
    if not isinstance(data, dict):
        return [check("merge.protection", title, "not_checked", f"{repo}'s protection for {branch} was not recognised.", fix)]
    strict = data.get("strict") is True or bool(ruled and ruled[0])
    checks = bool(data.get("contexts") or data.get("checks")) or bool(ruled and ruled[1])
    if strict and checks:
        return [check("merge.protection", title, "ok", f"{repo} requires {branch} to be up to date and its checks to pass before a merge.")]
    lacking = " and ".join(([] if strict else ["branches to be up to date"]) + ([] if checks else ["any status check"]))
    return [check("merge.protection", title, "warn",
                  f"{branch} in {repo} does not require {lacking} before merging, so GitHub can merge a pull request onto a {branch} that moved since its checks ran.", fix)]


LOCAL_METHOD_FIX = ("For a team, set merge.method to \"pr\" in .factory/config.json: MACH then tests each ticket against origin's "
                    "{branch} and merges it through a pull request. A person working alone can keep \"local\".")


def check_merge_method(project: Path, config: Any, gh_state: Dict[str, Any]) -> List[Dict[str, str]]:
    """M20 A2: merge.method local (the default) merges on this machine and never pushes, which suits one person, not a
    team. Whether others push cannot be seen from Git, so the signal is GitHub's: more than one collaborator with write
    access. Read-only (`gh api .../collaborators`); runs only for a github.com origin and the local method."""
    merge = config.get("merge") if isinstance(config, dict) else None
    method = merge.get("method") if isinstance(merge, dict) else None
    if method == "pr":
        return []
    repo = github_repo(project)
    if repo is None:
        return []
    branch = integration_branch(project, config)
    title = "Merge method for a team"
    fix = LOCAL_METHOD_FIX.format(branch=branch)
    path = shutil.which("gh")
    if not path:
        return [check("merge.method", title, "not_checked", f"merge.method is local; the GitHub CLI ('gh') is not on PATH, so who can push to {repo} cannot be read.", fix)]
    if "auth" not in gh_state:
        code, out, err = run([path, "auth", "status", "--hostname", GH_HOST], project, GH_TIMEOUT)
        gh_state["auth"] = (code, (out + "\n" + err).lower())
    if gh_state["auth"][0] != 0:
        return [check("merge.method", title, "not_checked", "merge.method is local; needs the GitHub CLI signed in first to see who can push.", fix)]
    code, out, _ = run([path, "api", f"repos/{repo}/collaborators?per_page=100", "--jq", "[.[] | select(.permissions.push)] | length"], project, GH_TIMEOUT)
    writers = out.strip()
    if code != 0 or not writers.isdigit():
        return [check("merge.method", title, "not_checked", f"merge.method is local; who can push to {repo} could not be read.", fix)]
    if int(writers) > 1:
        return [check("merge.method", title, "warn",
                      f"merge.method is local, and {writers} people can push to {repo}. A local merge lands on this machine only and is never pushed by MACH.", fix)]
    return [check("merge.method", title, "ok", f"merge.method is local, and only one person can push to {repo}.")]


FAILED_CONCLUSIONS = ("failure", "timed_out", "startup_failure")


def check_ci(project: Path, config: Any, gh_state: Dict[str, Any]) -> List[Dict[str, str]]:
    """The latest finished run of each GitHub Actions workflow on the branch tickets merge into, and a warning naming each one
    whose latest run failed, with its link. Read-only: one `gh run list`. Runs only for a github.com origin; anything that
    stops the reading is "not checked", never a failure of the doctor."""
    repo = github_repo(project)
    if repo is None:
        return []
    branch = integration_branch(project, config)
    title = f"Latest CI on {branch}"
    path = shutil.which("gh")
    if not path:
        return [check("ci", title, "not_checked", f"The GitHub CLI ('gh') is not on PATH, so {repo}'s workflow runs on {branch} cannot be read.",
                      "Install the GitHub CLI and run 'gh auth login' to have the doctor read them.")]
    if "auth" not in gh_state:
        code, out, err = run([path, "auth", "status", "--hostname", GH_HOST], project, GH_TIMEOUT)
        gh_state["auth"] = (code, (out + "\n" + err).lower())
    if gh_state["auth"][0] != 0:
        return [check("ci", title, "not_checked", "Needs the GitHub CLI signed in first.", "Run 'gh auth login', then run this check again.")]
    code, out, err = run([path, "run", "list", "--repo", repo, "--branch", branch, "--limit", "30",
                          "--json", "workflowName,status,conclusion,url,createdAt,displayTitle"], project, GH_TIMEOUT)
    try:
        runs = json.loads(out) if code == 0 else None
    except ValueError:
        runs = None
    if not isinstance(runs, list):
        why = err.strip() if code is None else "could not be read"
        return [check("ci", title, "not_checked", f"{repo}'s workflow runs on {branch} {why}.", "Run 'gh run list' yourself when the network is available.")]
    latest: Dict[str, Dict[str, Any]] = {}
    for item in runs:  # newest first: the first finished run of each workflow is its latest result
        if not isinstance(item, dict) or item.get("status") != "completed":
            continue
        name = str(item.get("workflowName") or "a workflow")[:80]
        latest.setdefault(name, item)
    if not latest:
        return [check("ci", title, "ok", f"{repo} has no finished workflow run on {branch} among its latest 30.")]
    failed = {name: item for name, item in latest.items() if item.get("conclusion") in FAILED_CONCLUSIONS}
    if not failed:
        names = ", ".join(sorted(latest))
        return [check("ci", title, "ok", f"The latest finished run of each workflow on {branch} in {repo} passed or was not a failure ({names}).")]
    parts = []
    for name, item in sorted(failed.items()):
        url = str(item.get("url") or "")
        link = url if re.match(r"^https://github\.com/[A-Za-z0-9._/-]+$", url) else "(no link recorded)"
        parts.append(f"{name} ({item.get('conclusion')}, {str(item.get('createdAt') or '')[:10] or 'date not recorded'}): {link}")
    return [check("ci", title, "warn",
                  f"The latest run of {len(failed)} workflow{'s' if len(failed) != 1 else ''} on {branch} in {repo} failed: " + "; ".join(parts) + ". "
                  f"Tickets merged onto {branch} until it passes again are not tested the way GitHub tests them.",
                  "Open the run to see which step failed. If the project's test command or setup changed, change the workflow to match, "
                  "push, and run this check again.")]


# The models check: tests replace MODEL_ASKER (a function of a model name returning models.probe's answer), so no real
# Claude Code is ever asked in a test.
MODEL_ASKER = None
MODEL_SKIP_ENV = "MACH_MODEL_CHECK"  # "skip" (or off, no, 0): the doctor never asks a model


def models_module() -> Any:
    import importlib.util
    spec = importlib.util.spec_from_file_location("mach_models_for_doctor", Path(__file__).resolve().parent / "models.py")
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


def check_models(project: Path, config: Any, mode: Optional[str]) -> List[Dict[str, str]]:
    """Which models this account can use, and MACH's model settings on this machine set to match.

    `mode`: "ask" asks every model on the ladder now; "skip" asks none; None asks only when this machine has no check yet,
    or one older than models.CHECK_DAYS, and only in an installed project (a manifest) outside the test runner. Each model
    gets one short question (models.probe), all at once, each with its own time limit. Where a tier's model cannot be used,
    this machine's record (.factory/local/models.json) marks it, so MACH starts that tier on the best model that can; the row
    says exactly what changed. .factory/config.json is never written. A model whose answer says nothing either way leaves
    everything as it was. Never a failure."""
    title = "Models this account can use"
    try:
        M = models_module()
    except Exception as exc:  # noqa: BLE001  (a check that cannot run says so)
        return [check("models", title, "not_checked", f"It could not be checked ({exc.__class__.__name__}).")]
    if not (project / ".factory").is_dir():
        return [check("models", title, "not_checked", "MACH is not installed here, so there are no model settings to check.")]
    asked = {tier: M.configured(config, tier) for tier in M.TIERS}
    data = M.load(project)
    checked = data.get("checked") if isinstance(data.get("checked"), dict) else None
    when = M.parse((checked or {}).get("at"))
    fresh = when is not None and M.now() - when < M.timedelta(days=M.CHECK_DAYS)
    again = "Run /mach doctor --models to ask each model one short question now."
    skip_env = os.environ.get(MODEL_SKIP_ENV, "").strip().lower() in ("skip", "off", "no", "0")
    automatic = (project / MANIFEST).is_file() and not os.environ.get("MACH_FACTORY_NO_START")
    if mode == "skip" or skip_env or (mode is None and not fresh and not automatic and MODEL_ASKER is None):
        why = "it was skipped" if mode == "skip" or skip_env else "it has not been checked on this machine yet"
        return [check("models", title, "not_checked", f"Not checked: {why}. MACH asks each tier's model as set and steps down to the next "
                      "one that works when a model is refused.", again)]
    if mode == "ask" or not fresh:
        claude = shutil.which("claude")
        if MODEL_ASKER is None and not claude:
            return [check("models", title, "not_checked", "Not checked: the 'claude' program is not on PATH, so no model could be asked.", again)]
        executor = None
        if MODEL_ASKER is None:
            import importlib.util
            spec = importlib.util.spec_from_file_location("mach_executor_for_doctor", Path(__file__).resolve().parent / "executor.py")
            executor = importlib.util.module_from_spec(spec)
            spec.loader.exec_module(executor)
        env = executor.environment(os.environ) if executor else None
        names = list(dict.fromkeys(list(M.LADDER) + [model for model in asked.values() if M.family(model) is None]))
        answers = M.probe_all(claude or "claude", names, project, env, asker=MODEL_ASKER)
        if all((answer or {}).get("usable") is None for answer in answers.values()):
            # Nothing was learnt (not signed in, no network, an older Claude Code): nothing is recorded, so it is asked again next time.
            first = next(iter(answers.values()), {}) or {}
            return [check("models", title, "not_checked", f"Not checked: no model's answer said whether it can be used ({first.get('why')}). "
                          "Nothing was changed.", again)]
        data["checked"] = {"at": M.stamp(), "models": answers}
        for name, answer in answers.items():
            if answer.get("usable") is True:
                M.forget(project, name, data=data)
            elif answer.get("usable") is False:
                M.remember(project, name, answer["code"], answer["why"], "the doctor's check", data=data, hours=24 * M.CHECK_DAYS
                           if answer["code"] == "not-found" else None)
        checked = data["checked"]
    answers = checked.get("models") if isinstance(checked.get("models"), dict) else {}
    usable = [name for name in M.LADDER if (answers.get(name) or {}).get("usable") is True]
    unknown = [name for name, answer in answers.items() if (answer or {}).get("usable") is None]
    gone = M.unusable(project, data=data)
    changes, stays, moved = [], [], []
    for tier in M.TIERS:
        model = asked[tier]
        name = M.family(model) or model
        if name not in gone:
            continue
        moved.append(name)
        instead = M.step_down(model, list(gone), known_good=usable)
        if instead is None:
            stays.append(f"{tier} stays on {model}, because no other model was found that this account can use")
            continue
        changes.append(f"{tier} now runs on {instead} instead of {model}, because {gone[name].get('why')}")
        if mode == "ask" or not fresh:
            M.record_change(project, tier, model, instead, str(gone[name].get("why") or ""), "the doctor's check", data=data)
    if mode == "ask" or not fresh:
        M.save(project, data)
    on = str(checked.get("at") or "")[:10]
    lead = f"Checked {on}: " + (f"{', '.join(usable)} answered" if usable else "no model answered")
    lead += f"; {', '.join(unknown)} could not be told ({(answers.get(unknown[0]) or {}).get('why')})" if unknown else ""
    if changes or stays:
        detail = (lead + ". On this machine " + "; ".join(changes + stays) + ". .factory/config.json is unchanged, so another machine or "
                  f"account keeps its own. MACH tries the set model again after {min(str(gone[n].get('until')) for n in moved)}.")
        return [check("models", title, "ok" if changes and not stays else "warn", detail,
                      "" if not stays else "Check this account's plan or credits in Claude Code, then run /mach doctor --models again.")]
    untold = [tier for tier in M.TIERS if (M.family(asked[tier]) or asked[tier]) in unknown]
    if untold:
        return [check("models", title, "ok" if usable else "not_checked",
                      lead + f". Whether {', '.join(untold)} can use {'its' if len(untold) == 1 else 'their'} model is not known, so nothing was changed.",
                      again)]
    return [check("models", title, "ok", lead + ". Every tier's model can be used, so nothing was changed.")]


def check_builder_model(project: Path, config: Any) -> List[Dict[str, str]]:
    """0.38.0: the builder's default model is Opus. A project whose .factory/config.json still sets models.build to Sonnet (the
    earlier template's value) is told once, as advice: what the new default is, what it costs, and the one line to change. The
    file is never rewritten, and this is never a failure. Nothing is said for any other setting."""
    if not (project / ".factory").is_dir():
        return []
    try:
        M = models_module()
    except Exception:  # noqa: BLE001 - advice only
        return []
    models = config.get("models") if isinstance(config, dict) and isinstance(config.get("models"), dict) else {}
    value = models.get("build")
    if not isinstance(value, str) or M.family(value) != M.EARLIER_BUILD_DEFAULT:
        return []
    return [check("models.build", "The builder's model", "warn",
                  f"models.build is \"{value}\" in .factory/config.json. MACH's default for the builder is now Opus, at effort "
                  "high: it costs about twice what Sonnet does per token at Anthropic's published rates, and it fails fewer attempts. Your setting is kept as it is; the verifier and the reviewers do not change either way.",
                  f"To build on Opus, set \"build\": \"{M.DEFAULTS['build']}\" under \"models\" in .factory/config.json.")]


WORKTREES_WARN = 25  # leftover worktrees are reported to grow Claude Code's sandbox profile until a session fails, at 50 or more


def check_worktree_count(project: Path) -> List[Dict[str, str]]:
    """How many worktrees Git lists for this project, and whose they are. Claude Code's sandbox is reported to add entries to
    its profile for every worktree Git lists, and a session to fail once there are too many, so leftovers are named long
    before that. A record whose folder is gone is dropped here (git worktree prune: it touches no file). Nothing else is
    removed: a merged ticket's is removed by its cleanup, and one MACH did not make is the person's to remove."""
    title = "Worktrees Git lists"
    listed = run(["git", "worktree", "list", "--porcelain"], project, GIT_TIMEOUT)
    if listed[0] != 0:
        return [check("workspace.count", title, "not_checked", "Git could not list this project's worktrees.")]

    def read(text: str) -> List[Tuple[Path, bool]]:
        found: List[Tuple[Path, bool]] = []
        for line in text.splitlines():
            if line.startswith("worktree "):
                found.append((Path(line[len("worktree "):]), False))
            elif line.startswith("prunable") and found:
                found[-1] = (found[-1][0], True)
        return found[1:]  # the first is the project itself

    entries = read(listed[1])
    pruned = 0
    if any(stale for _, stale in entries):
        before = len(entries)
        if run(["git", "worktree", "prune"], project, GIT_TIMEOUT)[0] == 0:
            again = run(["git", "worktree", "list", "--porcelain"], project, GIT_TIMEOUT)
            if again[0] == 0:
                entries = read(again[1])
                pruned = before - len(entries)
    base = (project / ".factory" / "worktrees").resolve()
    open_tickets: List[str] = []
    finished: List[str] = []
    unknown: List[str] = []
    others: List[str] = []
    stale = [str(path) for path, gone in entries if gone]
    for path, gone in entries:
        if gone:
            continue
        try:
            inside = path.resolve().relative_to(base).parts
        except ValueError:
            others.append(str(path))
            continue
        ticket = inside[0] if inside else ""
        try:
            cell = json.loads((base / ticket / "cell.json").read_text(encoding="utf-8"))
        except (OSError, ValueError):
            cell = None
        if not isinstance(cell, dict):
            unknown.append(str(path))
        elif cell.get("stage") == "merged":
            finished.append(ticket)
        else:
            open_tickets.append(ticket)
    finished = sorted(set(finished))
    total = len(entries)
    parts = [f"{len(set(open_tickets))} open ticket{'s' if len(set(open_tickets)) != 1 else ''} ({len(open_tickets)} worktree{'s' if len(open_tickets) != 1 else ''}, lanes included)"] if open_tickets else []
    if finished:
        parts.append(f"{len(finished)} merged ticket{'s' if len(finished) != 1 else ''} waiting for cleanup ({', '.join(finished[:6])}{' and more' if len(finished) > 6 else ''})")
    if unknown:
        parts.append(f"{len(unknown)} under .factory/worktrees with no ticket ({', '.join(unknown[:3])}{' and more' if len(unknown) > 3 else ''})")
    if others:
        parts.append(f"{len(others)} that MACH did not make ({', '.join(others[:3])}{' and more' if len(others) > 3 else ''})")
    if stale:
        parts.append(f"{len(stale)} whose folder is gone and whose record Git could not drop")
    dropped = f" MACH dropped {pruned} record{'s' if pruned != 1 else ''} whose folder was gone." if pruned else ""
    detail = (f"Git lists {total} worktree{'s' if total != 1 else ''} besides the project: " + "; ".join(parts) + "." if total
              else "Git lists no worktree besides the project.") + dropped
    fixes: List[str] = []
    if finished:
        fixes.append(f"Let MACH clean up the merged ticket{'s' if len(finished) != 1 else ''}: /mach {finished[0]} carries on to cleanup"
                     + (", and the same for the others." if len(finished) > 1 else "."))
    if unknown:
        fixes.append(f"Remove a leftover with: git worktree remove --force {unknown[0]}")
    if stale:
        fixes.append("Run in a terminal outside Claude Code: git worktree prune")
    crowded = total >= WORKTREES_WARN
    if crowded and others:
        fixes.append(f"Remove the ones you no longer need with: git worktree remove <folder> (for example {others[0]})")
    if crowded:
        detail += (f" That is many: Claude Code's sandbox is reported to stop working when a project has too many worktrees (at 50 or more), "
                   "until they are removed and the session is started again.")
    return [check("workspace.count", title, "warn" if (crowded or unknown or stale or finished) else "ok", detail, " ".join(fixes))]


# --- running and reporting --------------------------------------------------------------------

def guarded(name: str, title: str, run_check: Any) -> List[Dict[str, str]]:
    """A check that must never stop the doctor: anything unexpected in it reads as not checked."""
    try:
        return run_check()
    except Exception as exc:  # noqa: BLE001
        return [check(name, title, "not_checked", f"It could not be checked ({exc.__class__.__name__}).")]


def diagnose(project: Path, fix: bool = False, models: Optional[str] = None) -> Dict[str, Any]:
    """`models`: "ask" asks each model now, "skip" asks none, None asks only when this machine has not checked yet (check_models)."""
    created: List[str] = []
    checks: List[Dict[str, str]] = []
    checks += check_git(project)
    checks += check_workspace(project)
    checks += check_sandbox_paths(project)
    checks += check_worktree_count(project)
    checks += check_python()
    checks += check_claude(project)
    checks += check_session()
    checks += check_managed_settings()
    checks += check_executions_start(project)
    install, config = check_install(project, fix, created)
    gh_state: Dict[str, Any] = {}
    checks += check_tracker(project, config, gh_state)
    checks += install
    checks += check_rules(project)
    checks += check_adr_baseline(project, config)
    checks += check_audit(project)
    checks += check_caches(project)
    checks += check_slow_commands(project, config)
    checks += guarded("tests.slow", "Slow test files", lambda: check_slow_tests(project, config))
    checks += check_screen(project, config)
    checks += check_hosts(project)
    checks += guarded("native", "Native program", lambda: check_native(project, fix))
    checks += guarded("native.factory", "Native program in the Factory's runs", lambda: check_native_factory(project))
    checks += check_remote(project)
    checks += check_requests(project, config, gh_state)
    checks += check_merge_protection(project, config, gh_state)
    checks += check_merge_method(project, config, gh_state)
    checks += guarded("ci", "Latest CI", lambda: check_ci(project, config, gh_state))
    checks += guarded("models", "Models this account can use", lambda: check_models(project, config, models))
    checks += guarded("models.build", "The builder's model", lambda: check_builder_model(project, config))
    summary ={status: sum(1 for c in checks if c["status"] == status) for status in STATUSES}
    return {"project": str(project), "checks": checks, "summary": summary, "created": created}


def render(result: Dict[str, Any]) -> str:
    words = {"ok": "ok", "warn": "warning", "fail": "FAILED", "not_checked": "not checked"}
    lines = [f"MACH check of {result['project']}", ""]
    for c in result["checks"]:
        lines.append(f"  {words[c['status']]:<12} {c['title']}: {c['detail']}")
    todo = [c for c in result["checks"] if c["status"] in ("fail", "warn") and c["fix"]]
    if result["created"]:
        lines += ["", "Created:"] + [f"  {folder}/" for folder in result["created"]]
    if todo:
        lines += ["", "What to do:"] + [f"  - {c['title']}: {c['fix']}" for c in todo]
    lines += result.get("notes") or []
    lines += ["", "The Factory supervisor is not checked here; for it, run /mach factory status."]
    s = result["summary"]
    lines.append(f"{s['ok']} ok, {s['warn']} warnings, {s['fail']} failed, {s['not_checked']} not checked.")
    return "\n".join(lines)


def main(argv: Optional[Sequence[str]] = None, project: Optional[Path] = None, extra_checks: Sequence[Dict[str, str]] = (),
         notes: Sequence[str] = ()) -> int:
    parser = argparse.ArgumentParser(prog="doctor", description="Check that this workstation and project are ready for MACH. Read-only unless --fix.")
    parser.add_argument("--fix", action="store_true", help="create the installer's standard folders that are missing, and switch MACH's native program "
                        "off or back on (macOS on Apple silicon); nothing else")
    parser.add_argument("--json", action="store_true", help="print the result as JSON")
    parser.add_argument("--models", action="store_true", help="ask each model one short question now, to see which this account can use")
    parser.add_argument("--no-models", action="store_true", help="ask no model, even when it has not been checked on this machine yet")
    args = parser.parse_args(argv)
    root = Path(project).resolve() if project is not None else find_project(Path.cwd())
    result = diagnose(root, fix=args.fix, models="skip" if args.no_models else "ask" if args.models else None)
    if extra_checks or notes:  # handed in by run.py (the internal-error check); this script reads nothing for them
        result["checks"] += list(extra_checks)
        result["summary"] = {status: sum(1 for c in result["checks"] if c["status"] == status) for status in STATUSES}
        result["notes"] = ["", *notes] if notes else []
    if args.json:
        shown = {"checks": result["checks"], "summary": result["summary"], "created": result["created"]}
        if notes:
            shown["notes"] = list(notes)
        print(json.dumps(shown, indent=2))
    else:
        print(render(result))
    return 1 if result["summary"]["fail"] else 0


if __name__ == "__main__":
    import contextlib as _c, os as _o, runpy as _r  # MACH records an internal error for /mach report (skills/intent/scripts/faults.py)
    with _c.suppress(Exception): _r.run_path(next(p for p in (_o.path.join(_o.path.abspath(__file__).rsplit(_o.sep, 3)[0], d, "scripts", "faults.py") for d in ("intent", "mach-intent")) if _o.path.isfile(p)))["install"](__file__)
    sys.exit(main())
