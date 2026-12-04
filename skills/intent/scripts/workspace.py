#!/usr/bin/env python3
"""A ticket's workspace: the cell's Git worktree, made so that it never holds Claude Code's configuration.

Claude Code's sandbox refuses writes to a project's Claude Code configuration (the `.claude/` folder and `.mcp.json`)
in the working directory and the folders above it, and no allow rule lifts that. A full checkout of a ticket's branch
re-creates those files in the cell, so every Git command that writes them there (creating the worktree, checkout,
merge, reset, stash) is refused. A cell is therefore a sparse worktree:

    git worktree add --no-checkout [-b <branch>] <cell>/repo [<branch>]
    git -C <cell>/repo sparse-checkout set --no-cone '/*' '!.claude/' '!.mcp.json'
    git -C <cell>/repo reset -q --hard HEAD

The patterns leave out every `.claude/` folder and every `.mcp.json` file, at any depth. They are kept in that
worktree's own configuration (Git turns on extensions.worktreeConfig and writes core.sparseCheckout to the worktree's
config.worktree), so the project's own folder is never made sparse and stays a full checkout. The branch still carries those
files: commits, merges, the pull request and landing carry them unchanged, and Git never writes them into the cell.
Skip-worktree entries are not reported by `git status` or `git diff`, so the files left out never show as deleted.

Needs Git 2.36 or later (`sparse-checkout set --no-cone`, and Git setting up per-worktree configuration itself).

Per-worktree settings need `extensions.worktreeConfig` in the repository's own Git settings. Claude Code's sandbox
protects those settings too, so inside it Git cannot turn the extension on and the workspace cannot be made. MACH's
installer turns it on when it installs (bin/mach-installer, outside any sandbox); `create` turns it on when it can, and when it
cannot it says so before anything is made, with the one command a person runs in a terminal.

A ticket's checkout may instead be a plain local clone of the project, with its own `.git`, at the same place
(`create_checkout`). Git keeps every worktree's admin folder in the main repository's `.git/worktrees/`, and a strict
sandbox that protects the repository's Git folders refuses that, and refuses `.git/config` too; a clone needs neither.
`workspace.isolation` in .factory/config.json chooses: `auto` (the default) tries the worktree and, when Git refuses to
write its own admin folders or settings, undoes what it made, makes a clone, and remembers that for this machine in
.factory/local/workspace.json, so later tickets go straight to a clone; `worktree` always a worktree; `clone` always a clone.
A clone is made the same sparse way:

    git clone --no-checkout <project> <cell>/repo        (a plain local clone, never --shared)
    git -C <cell>/repo sparse-checkout set --no-cone '/*' '!.claude/' '!.mcp.json'
    git -C <cell>/repo checkout -q -b <branch> <start>

Its remote `origin` has the project's own origin URL (none when the project has none, or when the URL holds a password),
and the project is the remote `mach-project`. MACH never fetches or pushes the real remote from a clone: the project does,
after sync_out, so the project's own transport settings apply. Refs are not shared with the project as a worktree's are, so the stations call sync_out (the project takes
the ticket's branch, its lane branches and its refs/mach/ refs from the clone) and sync_in (the clone takes the project's
branches, origin's branches as the project last fetched them, refs/mach/ and the project's own folder's HEAD). Both do nothing
for a worktree. A lane, and the join, is a worktree of the ticket's own checkout (git_home), so a clone's lanes live in
the clone's own Git. Removing a clone is deleting its folder; nothing of it is in the project's `.git`.

Shared by cell.py (open), build.py (a cell groomed before the repository had history, and each lane of a build), landing.py
(the join's worktree) and the doctor (a throwaway
worktree made the same way). Standard library only.
"""

import json
import os
import re
import shutil
import subprocess
from datetime import datetime, timezone
from pathlib import Path
from typing import Any, Dict, List, Optional, Sequence, Tuple

MIN_GIT = (2, 36)


def _keep_out(project: Path, repo: Path) -> None:
    """0.33.0: MACH's files are kept out of Git by the project clone's own exclude file, which a worktree shares and a new
    clone does not have. A ticket's clone gets a copy, so what Git leaves alone in the project it leaves alone there too.
    Best effort: a clone without it still works."""
    try:
        said = subprocess.run(["git", "-C", str(project), "rev-parse", "--git-path", "info/exclude"], capture_output=True, text=True, timeout=30)
        source = Path(project) / said.stdout.strip() if said.returncode == 0 and said.stdout.strip() else None
        if source is not None and source.is_file():
            target = Path(repo) / ".git" / "info" / "exclude"
            target.parent.mkdir(parents=True, exist_ok=True)
            shutil.copyfile(str(source), str(target))
    except (OSError, subprocess.SubprocessError):
        pass
PATTERNS = ("/*", "!.claude/", "!.mcp.json")
LEFT_OUT = "the .claude folder and .mcp.json"
SETTING = "extensions.worktreeConfig"
TURN_ON = f"git config {SETTING} true"
ISOLATION = "workspace.isolation"
CHOICES = ("auto", "worktree", "clone")
REMEMBERED = (".factory", "local", "workspace.json")
PROJECT_REMOTE = "mach-project"
CLONE_HINT = (f'Or set {ISOLATION} to "clone" in .factory/config.json, and MACH keeps each ticket\'s work in its own clone '
              "under .factory/worktrees instead, which needs neither.")
# What Git says when it cannot write its own admin folders or settings: a sandbox protecting the repository's Git folders.
REFUSED_WORDS = ("operation not permitted", "permission denied", "could not create", "could not lock config file", "unable to",
                 "read-only file system")
# What Git says for a real problem a clone would not fix.
REAL_WORDS = ("already checked out", "already exists", "already used by worktree", "invalid reference", "not a valid", "is not a commit")


# Claude Code's sandbox refuses one write, wherever it is: a file named config inside a folder named .git. A worktree needs none
# once extensions.worktreeConfig is on (the installer turns it on, outside the sandbox); a clone always needs its own .git/config.
WORKTREE_HINT = (f'A sandbox that protects Git\'s settings file refuses every new clone its own .git/config. Set {ISOLATION} to "auto" or '
                 '"worktree" in .factory/config.json: a Git worktree needs no such write.')
NEITHER_HINT = (f"Run this once in the project, in a terminal outside Claude Code: {TURN_ON} (running MACH's installer again does the same). "
                "A worktree then needs no write the sandbox refuses.")
# Said instead of NEITHER_HINT when the setting is on already: turning it on would change nothing, so the write Git was refused is named.
ALREADY_ON = (f"{SETTING} is already on in this repository, so turning it on would change nothing. Git itself was refused a write it "
              "needs, in its own words above: let Git write in this repository's .git/worktrees folder and under .factory/worktrees (a "
              "sandbox that protects the repository's Git folders refuses those; allow them in Claude Code's sandbox settings)")


def setting_hint(project: Path, then: str = "then run this again") -> str:
    """What to do when Git could make neither a worktree nor a clone. The one setting to turn on is named only while it is off; when it
    is on already it is not the cause, and the hint says what Git was refused and what to allow instead."""
    if setting_on(project):
        return f"{ALREADY_ON}, {then}."
    return NEITHER_HINT


class WorkspaceError(Exception):
    """A workspace that could not be made. The message says what Git said and what to do; nothing was left behind.
    `step` is the step that failed ("version", "exists", "setting", "add", "sparse", "reset", "clone", "sync") and
    `said` Git's words, so create_checkout can tell a sandbox's refusal from a real error."""

    def __init__(self, message: str, step: Optional[str] = None, said: Optional[str] = None) -> None:
        super().__init__(message)
        self.step = step
        self.said = said


def git(args: Sequence[str], cwd: Path) -> subprocess.CompletedProcess:
    return subprocess.run(["git", *args], cwd=str(cwd), capture_output=True, text=True)


def protected(name: str) -> bool:
    """Whether a path, relative to the repository, is one a cell never holds: anything in a `.claude` folder, at any
    depth, and any file named `.mcp.json`."""
    text = str(name).strip().strip("`").replace("\\", "/")
    while text.startswith("./"):
        text = text[2:]
    parts = [part for part in text.split("/") if part]
    return bool(parts) and (".claude" in parts or parts[-1] == ".mcp.json")


def git_version(cwd: Optional[Path] = None) -> Optional[Tuple[int, int, int]]:
    """Git's version as (major, minor, patch), or None when Git cannot be run or does not say."""
    try:
        done = subprocess.run(["git", "--version"], cwd=str(cwd) if cwd else None, capture_output=True, text=True, timeout=10)
    except (OSError, subprocess.SubprocessError):
        return None
    found = re.search(r"(\d+)\.(\d+)(?:\.(\d+))?", done.stdout or "")
    if done.returncode != 0 or not found:
        return None
    return int(found.group(1)), int(found.group(2)), int(found.group(3) or 0)


def version_text(version: Optional[Tuple[int, int, int]]) -> str:
    return ".".join(str(part) for part in version) if version else "unknown"


def version_problem(version: Optional[Tuple[int, int, int]]) -> Optional[str]:
    """None when this Git can make a cell; otherwise the sentence that says why not."""
    wanted = ".".join(str(part) for part in MIN_GIT)
    if version is None:
        return f"MACH could not read Git's version, and a ticket's workspace needs Git {wanted} or later."
    if version[:2] < MIN_GIT:
        return f"A ticket's workspace needs Git {wanted} or later; this is Git {version_text(version)}."
    return None


def is_sparse(repo: Path) -> bool:
    """Whether a cell's worktree is made the sparse way (a cell made before it was is a full checkout)."""
    return git(["config", "--get", "core.sparseCheckout"], repo).stdout.strip().lower() == "true"


def _said(done: subprocess.CompletedProcess) -> str:
    lines = [line.strip() for line in (done.stderr or done.stdout or "").splitlines() if line.strip()]
    errors = [line for line in lines if line.lower().startswith(("fatal:", "error:"))]
    text = " ".join(errors or lines)
    return text[:600] or f"exit status {done.returncode}"


def _registered(project: Path, repo: Path) -> bool:
    target = str(repo.resolve()) if repo.exists() else str(repo)
    for line in git(["worktree", "list", "--porcelain"], project).stdout.splitlines():
        if line.startswith("worktree ") and line[len("worktree "):] in (target, str(repo)):
            return True
    return False


def _undo(project: Path, repo: Path, branch: Optional[str], made_branch: bool) -> List[str]:
    """Remove what a failed attempt made: the worktree's registration, its folder, and a branch it created."""
    left: List[str] = []
    if _registered(project, repo):
        done = git(["worktree", "remove", "--force", "--force", str(repo)], project)
        if done.returncode != 0 and _registered(project, repo):
            left.append(f"the worktree {repo} ({_said(done)})")
    if repo.exists():
        shutil.rmtree(str(repo), ignore_errors=True)
        if repo.exists():
            left.append(f"the folder {repo}")
    if made_branch and branch and git(["show-ref", "--verify", "-q", f"refs/heads/{branch}"], project).returncode == 0:
        done = git(["branch", "-D", branch], project)
        if done.returncode != 0:
            left.append(f"the branch {branch} ({_said(done)})")
    return left


def setting_on(project: Path) -> bool:
    """Whether the repository already keeps settings per worktree (extensions.worktreeConfig)."""
    return git(["config", "--type=bool", "--get", SETTING], project).stdout.strip() == "true"


def git_moves_settings(project: Path) -> bool:
    """A bare repository, or one with core.worktree set: Git moves those settings itself when it turns the extension on,
    so MACH leaves turning it on to Git."""
    return (git(["config", "--type=bool", "--get", "core.bare"], project).stdout.strip() == "true"
            or bool(git(["config", "--get", "core.worktree"], project).stdout.strip()))


def turn_on_setting(project: Path) -> Optional[str]:
    """Turn per-worktree settings on in the repository. None when they are on (already, or now), or when it is Git's to do;
    otherwise what Git said, which is what a sandbox protecting the repository's Git settings produces."""
    if setting_on(project) or git_moves_settings(project):
        return None
    try:
        done = git(["config", SETTING, "true"], project)
    except OSError as exc:
        return str(exc)
    return None if done.returncode == 0 and setting_on(project) else (_said(done) or "the setting did not take")


def create(project: Path, repo: Path, branch: Optional[str], start: Optional[str] = None) -> None:
    """Make the cell's worktree at `repo` on `branch` (made from `start`, or from HEAD, when it does not exist yet; detached
    at `start` or HEAD when `branch` is None), the sparse way. A branch that exists is used at its own tip, whatever
    `start` says: that is how a lane's worktree is made again on the work it already committed. `project` may be the main
    checkout or any of its worktrees (a lane is made beside its cell's worktree): Git keeps one record of every worktree,
    and the sparse rule is written to the new worktree's own configuration either way. On any failure everything it made
    is removed and WorkspaceError says what Git said and what to do."""
    _check_can_make(project, repo)
    refused = turn_on_setting(project)
    if refused:
        raise WorkspaceError(f"A ticket's workspace needs one Git setting in this repository ({SETTING}), and it could not be turned on from "
                             f"here: Git said: {refused}. This happens when Claude Code runs in a sandbox, which protects the repository's Git "
                             f"settings. Nothing was made. To keep worktrees (workspace.isolation 'worktree'), run this once in the project, in a "
                             f"terminal outside Claude Code: {TURN_ON} (running MACH's installer again does the same), then run this again.", step="setting", said=refused)
    made_branch = False
    if start is not None and (not start or start.startswith("-")):
        raise WorkspaceError(f"'{start}' is not a commit to make the workspace from. Nothing was made.")
    if branch is None:
        add = ["worktree", "add", "--no-checkout", "--detach", str(repo), start or "HEAD"]
    elif git(["show-ref", "--verify", "-q", f"refs/heads/{branch}"], project).returncode == 0:
        add = ["worktree", "add", "--no-checkout", str(repo), branch]
    else:
        add = ["worktree", "add", "--no-checkout", "-b", branch, str(repo)] + ([start] if start else [])
        made_branch = True
    steps = [(add, project, "git worktree add", "add"),
             (["sparse-checkout", "set", "--no-cone", *PATTERNS], repo, "git sparse-checkout set", "sparse"),
             (["reset", "-q", "--hard", "HEAD"], repo, "git reset --hard", "reset")]
    for argv, cwd, label, step in steps:
        try:
            done = git(argv, cwd)
        except OSError as exc:
            done = subprocess.CompletedProcess(argv, 1, "", str(exc))
        if done.returncode != 0:
            left = _undo(project, repo, branch, made_branch)
            tail = (" Nothing was left behind." if not left else
                    " These could not be removed and need a person: " + "; ".join(left) + ".")
            raise WorkspaceError(f"Git could not make the ticket's workspace: {label} said: {_said(done)}.{tail} "
                                 "Fix what Git reports (run /mach doctor: it makes a throwaway workspace the same way), then run this again.",
                                 step=step, said=_said(done))


def _check_can_make(project: Path, repo: Path) -> None:
    problem = version_problem(git_version(project))
    if problem:
        raise WorkspaceError(f"{problem} Nothing was made. Install a newer Git, then run this again; /mach doctor checks it.", step="version")
    if repo.exists():
        raise WorkspaceError(f"{repo} already exists, so Git cannot make the workspace there. Nothing was changed. "
                             "Move that folder aside (or finish its ticket with cleanup), then run this again.", step="exists")


# ---------------------------------------------------------------------------------------------------------------------------
# A ticket's checkout: a worktree or a clone (workspace.isolation)
# ---------------------------------------------------------------------------------------------------------------------------

def isolation_setting(project: Path) -> str:
    """workspace.isolation from .factory/config.json: auto (the default, and for a value MACH does not know), worktree or clone."""
    try:
        config = json.loads((Path(project) / ".factory" / "config.json").read_text(encoding="utf-8"))
    except (OSError, ValueError):
        config = {}
    section = config.get("workspace") if isinstance(config, dict) else None
    value = section.get("isolation") if isinstance(section, dict) else None
    return value if value in CHOICES else "auto"


def _remembered_path(project: Path) -> Path:
    return Path(project).joinpath(*REMEMBERED)


def remembered(project: Path) -> Optional[Dict[str, Any]]:
    """What this machine remembers about making a ticket's checkout here ({"checkout": "clone", "why", "git_said", "at"}), or None."""
    try:
        data = json.loads(_remembered_path(project).read_text(encoding="utf-8"))
    except (OSError, ValueError):
        return None
    return data if isinstance(data, dict) and data.get("checkout") == "clone" else None


def remember(project: Path, said: str) -> None:
    """Remember for this machine that Git cannot make a worktree here. Machine-local (.factory/local/ is never shared by Git);
    a failure to write it only means the next ticket tries a worktree first again."""
    path = _remembered_path(project)
    record = {"checkout": "clone", "why": "Git could not make a worktree in this repository: a sandbox protecting the repository's Git folders.",
              "git_said": said, "at": datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")}
    try:
        if any(folder.is_symlink() for folder in (path.parent.parent, path.parent)):
            return
        path.parent.mkdir(parents=True, exist_ok=True)
        temporary = path.with_name(path.name + ".tmp")
        temporary.write_text(json.dumps(record, indent=2) + "\n", encoding="utf-8")
        os.replace(str(temporary), str(path))
    except OSError:
        pass


def forget(project: Path) -> None:
    """Clear what this machine remembers (a worktree works here again), so `auto` tries a worktree first again."""
    try:
        _remembered_path(project).unlink()
    except FileNotFoundError:
        pass
    except OSError:
        pass


def refused_by_sandbox(exc: "WorkspaceError") -> bool:
    """Whether a failure to make a worktree is Git being refused its own admin folders or settings. Only the setting step and
    the `git worktree add` step can be; for those, Git's words decide, and when they say neither way it counts as refused."""
    if exc.step not in ("setting", "add"):
        return False
    words = (exc.said or "").lower()
    if any(word in words for word in REFUSED_WORDS):
        return True
    return not any(word in words for word in REAL_WORDS)


def notice(said: str) -> str:
    """The sentence a person reads, once per machine, when MACH keeps tickets in clones because Git refused a worktree."""
    return (f"Git could not make a worktree here ({said}), which is what a sandbox protecting the repository's Git folders produces, "
            "so MACH keeps each ticket's work in its own clone under .factory/worktrees instead. Nothing else changes. "
            f"To choose yourself, set {ISOLATION} in .factory/config.json.")


def create_checkout(project: Path, repo: Path, branch: Optional[str], start: Optional[str] = None) -> Dict[str, Any]:
    """Make a ticket's checkout at `repo`, the way workspace.isolation says. Returns {"checkout": "worktree" | "clone",
    "notice": the sentence for a person when `auto` fell back to a clone just now, else None}. Raises WorkspaceError with
    nothing left behind, as create does."""
    choice = isolation_setting(project)
    if choice == "clone":
        try:
            create_clone(project, repo, branch, start)
        except WorkspaceError as exc:
            raise WorkspaceError(f"{exc} {WORKTREE_HINT}", step=exc.step, said=exc.said) from None
        return {"checkout": "clone", "notice": None}
    if choice == "auto" and remembered(project):
        try:
            create_clone(project, repo, branch, start)
            return {"checkout": "clone", "notice": None}
        except WorkspaceError as clone_failed:
            # What this machine remembered no longer holds (a sandbox that refuses a new repository's .git/config refuses every
            # clone): a worktree is tried, and when it works the memory is cleared.
            try:
                create(project, repo, branch, start)
            except WorkspaceError as exc:
                raise WorkspaceError(f"{clone_failed} A worktree could not be made either: {exc}", step=exc.step, said=exc.said) from None
            forget(project)
            return {"checkout": "worktree", "notice": None}
    try:
        create(project, repo, branch, start)
        return {"checkout": "worktree", "notice": None}
    except WorkspaceError as exc:
        if not refused_by_sandbox(exc):
            raise
        if choice == "worktree":
            raise WorkspaceError(f"{exc} {CLONE_HINT}", step=exc.step, said=exc.said) from None
        said = exc.said or "it gave no reason"
    try:
        create_clone(project, repo, branch, start)
    except WorkspaceError as exc:
        raise WorkspaceError(f"Git could not make a worktree here ({said}), and a clone could not be made either: {exc} {setting_hint(project)}",
                             step=exc.step, said=exc.said) from None
    remember(project, said)
    return {"checkout": "clone", "notice": notice(said)}


SECRET_IN_URL = re.compile(r"^[A-Za-z][A-Za-z0-9+.-]*://[^/@]*:[^/@]*@")


def _project_origin(project: Path) -> Tuple[Optional[str], Optional[str]]:
    """The project's origin addresses, for the clone's own `origin`, so its names (origin/<main>) read as in the project. An
    address with a password in it is never copied. MACH itself never fetches or pushes the real remote from a clone: the
    project does (merge.push_branch, the stations' fetches), with its own settings."""
    url = git(["config", "--get", "remote.origin.url"], project).stdout.strip() or None
    push = git(["config", "--get", "remote.origin.pushurl"], project).stdout.strip() or None
    url = None if url and SECRET_IN_URL.match(url) else url
    push = None if not url or (push and SECRET_IN_URL.match(push)) else push
    return url, push


def create_clone(project: Path, repo: Path, branch: Optional[str], start: Optional[str] = None) -> None:
    """Make the ticket's checkout at `repo` as a plain local clone of the project, the sparse way, on `branch` (at the project's
    branch when it has one, else made from `start` or the project's own folder's HEAD; detached when `branch` is None). The project then
    holds the branch too (sync_out), as it does for a worktree. On any failure the folder is removed and WorkspaceError says
    what Git said; nothing is ever written to the project's .git but the branch itself."""
    _check_can_make(project, repo)
    if start is not None and (not start or start.startswith("-")):
        raise WorkspaceError(f"'{start}' is not a commit to make the workspace from. Nothing was made.")
    if branch and git(["show-ref", "--verify", "-q", f"refs/heads/{branch}"], project).returncode == 0:
        at, new = git(["rev-parse", "--verify", "-q", f"refs/heads/{branch}^{{commit}}"], project).stdout.strip(), False
    else:
        at, new = git(["rev-parse", "--verify", "-q", f"{start or 'HEAD'}^{{commit}}"], project).stdout.strip(), True
    if not at:
        raise WorkspaceError(f"'{start or 'HEAD'}' is not a commit in the project, so the workspace cannot be made from it. Nothing was made.")
    url, push = _project_origin(project)
    repo.parent.mkdir(parents=True, exist_ok=True)
    steps: List[Tuple[List[str], Path, str]] = [
        # --template=: nothing is copied from Git's template folder, so the clone has no .git/hooks. A sandbox refuses writes to any
        # .git/hooks, a new clone's included; MACH uses no hook in a ticket's checkout, and a project's hooks are never cloned anyway.
        (["clone", "--quiet", "--no-checkout", "--template=", "--origin", PROJECT_REMOTE, "--", str(Path(project).resolve()), str(repo)], Path(project), "git clone"),
    ]
    if url:
        steps.append((["remote", "add", "origin", url], repo, "git remote add origin"))
        if push:
            steps.append((["config", "remote.origin.pushurl", push], repo, "git config remote.origin.pushurl"))
    for key in ("user.name", "user.email", "commit.gpgsign"):  # how commits are made, when the project says it only in its own settings; nothing else is copied
        value = git(["config", "--local", "--get", key], project).stdout.strip()
        if value:
            steps.append((["config", key, value], repo, f"git config {key}"))
    steps.append((["sparse-checkout", "set", "--no-cone", *PATTERNS], repo, "git sparse-checkout set"))
    if branch is None:
        steps.append((["checkout", "-q", "--detach", at], repo, "git checkout"))
    else:
        steps.append((["checkout", "-q", "-B" if not new else "-b", branch, at], repo, "git checkout"))
    for argv, cwd, label in steps:
        try:
            done = git(argv, cwd)
        except OSError as exc:
            done = subprocess.CompletedProcess(argv, 1, "", str(exc))
        if done.returncode != 0:
            shutil.rmtree(str(repo), ignore_errors=True)
            tail = " Nothing was left behind." if not repo.exists() else f" The folder {repo} could not be removed and needs a person."
            raise WorkspaceError(f"Git could not make the ticket's clone: {label} said: {_said(done)}.{tail} "
                                 "Fix what Git reports, then run this again.", step="clone", said=_said(done))
    _keep_out(project, repo)
    try:
        sync_in(project, repo)
        if branch:
            sync_out(project, repo, branch)
    except WorkspaceError as exc:
        shutil.rmtree(str(repo), ignore_errors=True)
        if new and branch and git(["rev-parse", "--verify", "-q", f"refs/heads/{branch}"], project).stdout.strip() == at:
            git(["branch", "-D", branch], project)
        raise WorkspaceError(f"{exc} The clone was removed again; nothing was left behind.", step="clone", said=exc.said) from None


def is_clone(repo: Path) -> bool:
    """Whether a ticket's checkout is a clone: its .git is a folder (a worktree's .git is a file)."""
    return (Path(repo) / ".git").is_dir()


def checkout_of(cell: Dict[str, Any]) -> Optional[str]:
    """How a ticket's checkout was made, from its cell.json: "worktree" or "clone"; None when it has no checkout of its own.
    A ticket opened before this was recorded has no `checkout` and is a worktree."""
    if cell.get("isolation") != "worktree":
        return None
    return "clone" if cell.get("checkout") == "clone" else "worktree"


def git_home(project: Path, repo: Path) -> Path:
    """Where the Git that holds a ticket's branch, its lane branches and its lanes' worktrees runs: the clone itself for a
    clone, the project for a worktree (whose refs are the project's)."""
    return Path(repo) if is_clone(repo) else Path(project)


def list_checkouts(project: Path) -> List[Dict[str, Any]]:
    """Every checkout of the project: Git's worktrees (`git worktree list`, the project's own folder first) and the clones under
    .factory/worktrees/*/repo. Each {"path", "branch" (None when detached), "checkout": "main" | "worktree" | "clone"}."""
    found: List[Dict[str, Any]] = []
    path: Optional[str] = None
    branch: Optional[str] = None
    for line in git(["worktree", "list", "--porcelain"], project).stdout.splitlines() + [""]:
        if line.startswith("worktree "):
            path, branch = line[len("worktree "):], None
        elif line.startswith("branch refs/heads/"):
            branch = line[len("branch refs/heads/"):]
        elif not line.strip() and path is not None:
            found.append({"path": path, "branch": branch, "checkout": "main" if not found else "worktree"})
            path = None
    base = Path(project) / ".factory" / "worktrees"
    for repo in sorted(base.glob("*/repo")) if base.is_dir() else []:
        if repo.is_symlink() or not is_clone(repo):
            continue
        name = git(["symbolic-ref", "-q", "--short", "HEAD"], repo).stdout.strip() or None
        found.append({"path": str(repo.resolve()), "branch": name, "checkout": "clone"})
    return found


def remove_checkout(project: Path, repo: Path) -> Optional[str]:
    """Remove a ticket's checkout: a clone's folder is deleted; a worktree is removed with Git, and Git's stale record dropped.
    None when it is gone; otherwise what stopped it."""
    repo = Path(repo)
    if is_clone(repo):
        shutil.rmtree(str(repo), ignore_errors=True)
        return f"the folder {repo} could not be deleted" if repo.exists() else None
    if repo.exists():
        done = git(["worktree", "remove", "--force", "--force", str(repo)], project)
        if done.returncode != 0 or repo.exists():
            return f"git could not remove the worktree {repo}: {_said(done)}"
    git(["worktree", "prune"], project)
    return None


def _ticket_of(repo: Path) -> str:
    return Path(repo).parent.name


def _checked_out(repo: Path) -> List[str]:
    return [line[len("branch refs/heads/"):] for line in git(["worktree", "list", "--porcelain"], repo).stdout.splitlines()
            if line.startswith("branch refs/heads/")]


def _fetch(cwd: Path, source: Path, refspecs: Sequence[str], what: str, prune: bool = False) -> None:
    argv = ["fetch", "--quiet", "--no-tags", "--no-write-fetch-head"] + (["--prune"] if prune else []) + ["--", str(Path(source).resolve()), *refspecs]
    try:
        done = git(argv, cwd)
    except OSError as exc:
        done = subprocess.CompletedProcess(argv, 1, "", str(exc))
    if done.returncode != 0:
        raise WorkspaceError(f"MACH could not {what}: Git said: {_said(done)}. Nothing else was changed; run the step again, and if Git says the "
                             "same, fix what it reports.", step="sync", said=_said(done))


def sync_in(project: Path, repo: Path, main: Optional[str] = None, refs: Sequence[str] = ()) -> None:
    """A clone takes what the stations read from the project, so the same names resolve in it as in a worktree: every branch
    of the project but the ones the clone has checked out and this ticket's lane branches (main among them, whatever it is
    called), origin's branches as the project last fetched them, every ref under refs/mach/, and the objects of the main
    checkout's HEAD. `refs` adds other remote-tracking refs of the project, by full name (refs/remotes/<remote>/<branch>):
    the build station passes main's upstream when it brings the remote's commit into the ticket. Nothing for a worktree.
    Raises WorkspaceError, plainly, when Git refuses. `main` is accepted for the callers' sake: main is one of the project's
    branches."""
    if not is_clone(repo):
        return
    ticket = _ticket_of(repo)
    keep = sorted(set(_checked_out(repo)))
    extra = [f"+{ref}:{ref}" for ref in refs if isinstance(ref, str) and ref.startswith("refs/remotes/") and not ref.startswith("refs/remotes/origin/")
             and ".." not in ref and not any(ch in ref for ch in " ~^:?*[\\")]
    refspecs = ["+refs/heads/*:refs/heads/*", *[f"^refs/heads/{name}" for name in keep], f"^refs/heads/mach-lane/{ticket}/*",
                "+refs/remotes/origin/*:refs/remotes/origin/*", "+refs/mach/*:refs/mach/*", *extra]
    _fetch(repo, project, refspecs, "bring the project's main branch and MACH's refs into the ticket's clone")
    head = git(["rev-parse", "--verify", "-q", "HEAD^{commit}"], project).stdout.strip()
    if head and git(["cat-file", "-e", f"{head}^{{commit}}"], repo).returncode != 0:
        # A detached project's own folder: its commit is on no branch, so it is fetched by name.
        done = git(["fetch", "--quiet", "--no-tags", "--", str(Path(project).resolve()), "HEAD"], repo)
        if done.returncode != 0:
            raise WorkspaceError(f"MACH could not bring the commit in the project's own folder into the ticket's clone: Git said: {_said(done)}.", step="sync", said=_said(done))


def sync_out(project: Path, repo: Path, branch: Optional[str] = None) -> None:
    """The project takes the ticket's branch from its clone (as the clone has it: the clone is where the branch is checked out,
    as a worktree's is), its lane branches (mach-lane/<ticket>/, a lane the clone no longer has dropped too) and its refs under
    refs/mach/<kind>/<ticket>/. Only objects and refs are written in the project's .git. Nothing for a worktree. Raises
    WorkspaceError, plainly, when Git refuses."""
    if not is_clone(repo):
        return
    ticket = _ticket_of(repo)
    branch = branch or git(["symbolic-ref", "-q", "--short", "HEAD"], repo).stdout.strip() or None
    refspecs = [f"+refs/mach/{kind}/{ticket}/*:refs/mach/{kind}/{ticket}/*" for kind in ("replan", "lane-files", "lanes-set-aside", "cell-files")]
    if branch and git(["show-ref", "--verify", "-q", f"refs/heads/{branch}"], repo).returncode == 0:
        refspecs.insert(0, f"+refs/heads/{branch}:refs/heads/{branch}")
    _fetch(project, repo, refspecs, f"bring the ticket's branch{' ' + branch if branch else ''} from its clone into the project")
    _fetch(project, repo, [f"+refs/heads/mach-lane/{ticket}/*:refs/heads/mach-lane/{ticket}/*"],
           f"bring the ticket's lane branches from its clone into the project", prune=True)


def restore(project: Optional[Path], ticket_id: Any) -> Optional[Dict[str, Any]]:
    """Make a ticket's checkout again when its folder is gone: cell.json says the ticket has a checkout of its own (it says so
    only once one was made), .factory/worktrees/<ticket>/repo is not there, and the project still holds the ticket's branch.
    The checkout is made on that branch at its own tip, the way workspace.isolation says, so nothing committed is lost or
    redone; Git's stale record of the old worktree is dropped first where Git allows it. A merged ticket is left alone
    (cleanup needs no checkout). Returns {"checkout", "notice", "said"} when it made one, else None. Raises WorkspaceError."""
    if project is None or not isinstance(ticket_id, str) or not ticket_id:
        return None
    root = Path(project) / ".factory" / "worktrees" / ticket_id
    try:
        cell = json.loads((root / "cell.json").read_text(encoding="utf-8"))
    except (OSError, ValueError):
        return None
    repo = root / "repo"
    if not isinstance(cell, dict) or checkout_of(cell) is None or cell.get("stage") == "merged" or repo.exists() or repo.is_symlink():
        return None
    branch = cell.get("branch") if isinstance(cell.get("branch"), str) else None
    if not branch or git(["show-ref", "--verify", "-q", f"refs/heads/{branch}"], Path(project)).returncode != 0:
        return None
    git(["worktree", "prune"], Path(project))
    made = create_checkout(Path(project), repo, branch)
    if made["checkout"] != checkout_of(cell):
        cell["checkout"] = made["checkout"]
        temporary = root / "cell.json.tmp"
        temporary.write_text(json.dumps(cell, indent=2) + "\n", encoding="utf-8")
        os.replace(str(temporary), str(root / "cell.json"))
    made["said"] = (f"The ticket's checkout folder was missing, so MACH made it again on the branch {branch} at its last commit"
                    + (", as a clone." if made["checkout"] == "clone" else "."))
    return made


def settle(project: Optional[Path], ticket_id: Any, before: bool, restoring: bool = True) -> None:
    """For a station step on a ticket whose checkout is a clone: before the step, the project takes the ticket's branch and the
    clone takes main and the shared refs (sync_out, then sync_in); after it, the project takes what the step committed
    (sync_out). Nothing for a worktree, or when there is no such ticket. Raises WorkspaceError when Git refuses."""
    if project is None or not isinstance(ticket_id, str) or not ticket_id:
        return
    if before and restoring:  # a checkout folder that is gone is made again first (never for cleanup, which removes it)
        restore(project, ticket_id)
    root = Path(project) / ".factory" / "worktrees" / ticket_id
    try:
        cell = json.loads((root / "cell.json").read_text(encoding="utf-8"))
    except (OSError, ValueError):
        return
    repo = root / "repo"
    if not isinstance(cell, dict) or checkout_of(cell) != "clone" or repo.is_symlink() or not is_clone(repo):
        return
    branch = cell.get("branch") if isinstance(cell.get("branch"), str) else None
    sync_out(project, repo, branch)
    if before:
        sync_in(project, repo)


def around(project: Optional[Path], ticket_id: Any, run: Any, error: Any, restoring: bool = True) -> Any:
    """Run one station step with settle before and after it. A failed sync before the step stops it (raised as `error`, with
    code checkout-sync-failed); one after a step that went through is raised the same way, and one after a step that itself
    failed is said as a warning, so the step's own error is what the caller sees."""
    try:
        settle(project, ticket_id, True, restoring)
    except WorkspaceError as exc:
        raise error(str(exc), code="checkout-sync-failed") from None
    finished = False
    try:
        result = run()
        finished = True
    finally:
        try:
            settle(project, ticket_id, False)
        except WorkspaceError as exc:
            if finished:
                raise error(str(exc), code="checkout-sync-failed") from None
            import sys
            print(f"warning: {exc}", file=sys.stderr)
    return result
