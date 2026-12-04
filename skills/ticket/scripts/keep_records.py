"""MACH's records kept in Git, for a machine that resets (git.keep_records, off by default).

Product Studio's drafts and its record of what was handed over, the local tickets, and the intake ledger live under
.factory/, which the installer's .gitignore block keeps out of Git: on a machine that is reset (a cloud container that is
reclaimed) they are lost. With `"git": {"keep_records": true}` in .factory/config.json, MACH adds exactly those records to Git
(past the ignore rules, with `git add --force`) and commits them on the branch the project's own folder has checked out, at the end
of each command that changed them. A fresh clone then has them, once that branch is pushed. MACH never pushes.

What ends up in Git history, for anyone who can read the repository: every Product Studio draft (specs, whys, ideas, briefs,
mocks, the ready folders), what Product Studio saved where (issues.json: issue numbers, accounts that approved), the local
tickets' text, and the intake ledger with the why and spec of each slice revision it took in. Left out, because they are
caches, belong to one machine, or are large: worktrees, caches, archives, the event log, the Studio session, outgoing issue
bodies, Jira exports, projects being brought in, locks, and .factory/local/ (this Factory's own secret value).

The commit runs the project's own hooks, like any commit: MACH never skips them. A hook that refuses is said in one line and the
next change tries again. It commits only these paths, whatever else is staged.
It never commits in the middle of a merge, rebase or cherry-pick, or on a detached HEAD; then it says why and the next
command that changes a record commits everything since. A failure never fails the command.

Standard library only. Used by the ticket station's commands, the run skill's intake and Product Studio's commands.
"""

import json
import subprocess
from pathlib import Path
from typing import List, Optional, Sequence

KEPT = (
    ".factory/studio/draft",
    ".factory/studio/issues.json",
    ".factory/studio/ideas.json",
    ".factory/studio/requests.json",
    ".factory/studio/requests",
    ".factory/studio/shipped.json",
    ".factory/studio/replaced",
    ".factory/tickets",
    ".factory/intake/ledger.json",
    ".factory/intake/received",
)
# Never kept, wherever they are under the paths above: lock sidecars and files half written (and a file named "lock").
LEFT_OUT = (".lock", ".tmp")
MESSAGE = "MACH records: Product Studio drafts, tickets and the intake ledger (git.keep_records)"
BUSY_STATES = ("MERGE_HEAD", "rebase-merge", "rebase-apply", "CHERRY_PICK_HEAD", "REVERT_HEAD", "BISECT_LOG")


def enabled(project: Path) -> bool:
    """git.keep_records is true in .factory/config.json. Anything else, or settings that cannot be read, is off."""
    try:
        config = json.loads((project / ".factory" / "config.json").read_text(encoding="utf-8"))
    except (OSError, ValueError):
        return False
    section = config.get("git") if isinstance(config, dict) and isinstance(config.get("git"), dict) else {}
    return section.get("keep_records") is True


def _git(project: Path, *args: str) -> subprocess.CompletedProcess:
    return subprocess.run(["git", *args], cwd=str(project), capture_output=True, text=True)


def commit(project: Path) -> Optional[str]:
    """Commit MACH's records if the setting is on and they changed. None when there was nothing to do or it was committed;
    otherwise one sentence saying why they were not committed this time."""
    if not enabled(project):
        return None
    try:
        return _commit(project.resolve())
    except OSError as exc:  # Git not installed, or the folder went away: never a failure of the command
        return f"MACH could not commit its records this time: {exc}."


def _commit(project: Path) -> Optional[str]:
    if _git(project, "rev-parse", "--is-inside-work-tree").stdout.strip() != "true":
        return None
    if Path(_git(project, "rev-parse", "--show-toplevel").stdout.strip() or ".").resolve() != project:
        return None  # the project is a folder inside a larger repository: its records are not this repository's to commit
    if _git(project, "symbolic-ref", "-q", "HEAD").returncode != 0:
        return "MACH did not commit its records: the project's own folder is not on a branch. They are committed by the next change once it is."
    git_dir = Path(_git(project, "rev-parse", "--git-dir").stdout.strip())
    git_dir = git_dir if git_dir.is_absolute() else project / git_dir
    if any((git_dir / name).exists() for name in BUSY_STATES):
        return ("MACH did not commit its records: a merge, rebase or cherry-pick is in progress in the project's own folder. "
                "They are committed by the next change once it is finished.")
    files = record_files(project)
    for start in range(0, len(files), 200):
        added = _git(project, "add", "--force", "--", *files[start:start + 200])
        if added.returncode != 0:
            return f"MACH could not add its records to Git this time: {one_line(added.stderr or added.stdout)}"
    for path in tracked(project, KEPT):  # a record changed or removed since it was last committed
        added = _git(project, "add", "--update", "--", path)
        if added.returncode != 0:
            return f"MACH could not add its records to Git this time: {one_line(added.stderr or added.stdout)}"
    paths = tracked(project, KEPT)
    if not paths or _git(project, "diff", "--cached", "--quiet", "HEAD", "--", *paths).returncode == 0:
        return None
    done = _git(project, "commit", "--quiet", "--only", "-m", MESSAGE, "--", *paths)
    if done.returncode != 0:
        return f"MACH could not commit its records this time: {one_line(done.stderr or done.stdout)} The next change commits them."
    return None


def record_files(project: Path) -> List[str]:
    """Every record file on disk under the kept paths: plain files only (a symbolic link is never followed or kept), without lock
    sidecars and files half written."""
    found: List[str] = []
    for path in KEPT:
        start = project / path
        if start.is_symlink():
            continue
        candidates = [start] if start.is_file() else sorted(item for item in start.rglob("*")) if start.is_dir() else []
        for item in candidates:
            if item.is_symlink() or not item.is_file() or item.name == "lock" or item.name.endswith(LEFT_OUT):
                continue
            if any(parent.is_symlink() for parent in item.relative_to(project).parents if str(parent) != "."):
                continue
            found.append(item.relative_to(project).as_posix())
    return found


def tracked(project: Path, paths: Sequence[str]) -> List[str]:
    """The kept paths with something to commit: in the index now, or in the last commit (a record deleted since)."""
    return [path for path in paths if _git(project, "ls-files", "--", path).stdout.strip()
            or _git(project, "ls-tree", "-r", "--name-only", "HEAD", "--", path).stdout.strip()]


def one_line(text: str) -> str:
    words = " ".join(str(text or "").split())
    return (words[:300] + "…") if len(words) > 300 else (words or "Git gave no reason.")
