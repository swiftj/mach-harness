#!/usr/bin/env python3
"""The dependencies a plan adds, read one way by the plan's gate (cell.py check-plan) and the build station (build.py install).

A plan that adds a package says so in an optional `## Dependencies` section, one line per package, each pinned to one exact
version and given to the task that needs it:

    ## Dependencies

    - T02: `zod@3.23.8`
    - T05: `vitest@2.1.4` (dev)
    - T03: `httpx==0.27.2` (uv, in services/api)

The part in brackets is optional: `dev` for a package only the tests or the tooling use, a package manager's name when the
folder holds the manifests of more than one, and `in <folder>` when the manifest is not at the top of the checkout. A plan that
adds nothing writes `- None.` or leaves the section out. check-plan refuses a version that is a range, a wildcard, a tag or
missing, a task the plan does not have, and an unknown manager. The build station installs exactly these, with the manager
the checkout's lockfile shows (MANAGERS), and nothing else.

Standard library only, Python 3.8.
"""

import re
from pathlib import Path
from typing import Any, Dict, List, Optional, Sequence, Tuple

SECTION = "dependencies"
LINE_RE = re.compile(r"^\s*[-*+]\s+((?:R\d+-)?T\d+)\s*:\s*`([^`]+)`\s*(?:\(([^()]*)\))?\s*\.?\s*$")
NONE_RE = re.compile(r"^\s*[-*+]\s+None\b", re.IGNORECASE)
TASK_RE = re.compile(r"^\s*[-*+]\s+\[[ xX]\]\s+((?:R\d+-)?T\d+)\s+\[")
NAME_RE = re.compile(r"^(?:@[A-Za-z0-9][\w.-]*/)?[A-Za-z0-9][\w.~-]*(?:/[A-Za-z0-9][\w.~-]*)*(?:\[[\w,.-]+\])?$")
# One exact version: digits with dots, an optional leading v (Go), and a pre-release or build suffix (1.2.3-rc.1, 2.0.0rc1,
# 1.0.post1, v0.0.0-20240101120000-abcdef123456). Never a range, a wildcard, a tag or a URL.
VERSION_RE = re.compile(r"^v?\d+(?:\.\d+)*(?:[-+.]?[0-9A-Za-z][0-9A-Za-z.+-]*)?$")
WILDCARD_RE = re.compile(r"(?:^|[.-])[xX*](?:[.-]|$)")
FOLDER_RE = re.compile(r"^[\w.+-]+(?:/[\w.+-]+)*$")

# The package managers the build station runs, each with the files that show a folder uses it (a lockfile first, else a
# manifest), the command that adds one exact version to the project's manifest and lockfile, its word for a development
# dependency (None: it has none), and how it writes a pinned package. `records` is False for a manager that changes no file.
MANAGERS: Dict[str, Dict[str, Any]] = {
    "pnpm": {"lockfiles": ("pnpm-lock.yaml",), "manifests": (), "command": ("pnpm", "add", "--save-exact"), "dev": ("--save-dev",), "spec": "{name}@{version}"},
    "yarn": {"lockfiles": ("yarn.lock",), "manifests": (), "command": ("yarn", "add", "--exact"), "dev": ("--dev",), "spec": "{name}@{version}"},
    "bun": {"lockfiles": ("bun.lockb", "bun.lock"), "manifests": (), "command": ("bun", "add", "--exact"), "dev": ("--dev",), "spec": "{name}@{version}"},
    "npm": {"lockfiles": ("package-lock.json", "npm-shrinkwrap.json"), "manifests": ("package.json",),
            "command": ("npm", "install", "--save-exact"), "dev": ("--save-dev",), "spec": "{name}@{version}"},
    "uv": {"lockfiles": ("uv.lock",), "manifests": (), "command": ("uv", "add"), "dev": ("--dev",), "spec": "{name}=={version}"},
    "poetry": {"lockfiles": ("poetry.lock",), "manifests": (), "command": ("poetry", "add"), "dev": ("--group", "dev"), "spec": "{name}=={version}"},
    "go": {"lockfiles": ("go.sum",), "manifests": ("go.mod",), "command": ("go", "get"), "dev": None, "spec": "{name}@{version}"},
    "cargo": {"lockfiles": ("Cargo.lock",), "manifests": ("Cargo.toml",), "command": ("cargo", "add"), "dev": ("--dev",), "spec": "{name}@={version}"},
    "pip": {"lockfiles": (), "manifests": ("requirements.txt", "pyproject.toml", "setup.py", "setup.cfg"),
            "command": ("python3", "-m", "pip", "install"), "dev": (), "spec": "{name}=={version}", "records": False},
}
ECOSYSTEM = {"pnpm": "JavaScript", "yarn": "JavaScript", "bun": "JavaScript", "npm": "JavaScript", "uv": "Python", "poetry": "Python",
             "pip": "Python", "go": "Go", "cargo": "Rust"}
ORDER = ("pnpm", "yarn", "bun", "npm", "uv", "poetry", "pip", "go", "cargo")


def section_lines(text: str, name: str) -> List[Tuple[int, str]]:
    """(line number, line) of a `## <name>` section, without its HTML comments."""
    found: List[Tuple[int, str]] = []
    inside = comment = False
    for number, line in enumerate(text.splitlines(), 1):
        heading = re.match(r"^##\s+(.+?)\s*$", line)
        if heading:
            inside = heading.group(1).strip().lower() == name
            continue
        if not inside:
            continue
        if comment:
            if "-->" in line:
                comment = False
            continue
        if line.strip().startswith("<!--"):
            comment = "-->" not in line
            continue
        found.append((number, line))
    return found


def split_spec(spec: str) -> Tuple[str, str]:
    """name and version from `name@version` (a scoped npm name keeps its leading @) or `name==version`."""
    spec = spec.strip()
    if "==" in spec:
        name, _, version = spec.partition("==")
        return name.strip(), version.strip()
    at = spec.rfind("@")
    if at <= 0:
        return spec, ""
    return spec[:at].strip(), spec[at + 1:].strip()


def version_problem(version: str) -> Optional[str]:
    if not version:
        return "names no version"
    if not VERSION_RE.match(version) or WILDCARD_RE.search(version) or version.lower() in ("latest", "next", "stable"):
        return f"'{version}' is not one exact version (a range, a wildcard or a tag lets the install choose)"
    return None


def parse(text: str) -> Tuple[List[Dict[str, Any]], List[str]]:
    """The plan's declared dependencies, in order, and what is wrong with the section, each as a sentence."""
    entries: List[Dict[str, Any]] = []
    problems: List[str] = []
    for number, line in section_lines(text, SECTION):
        if not line.strip() or NONE_RE.match(line):
            continue
        match = LINE_RE.match(line)
        if not match:
            problems.append(f"'## Dependencies' line {number} is not a declaration: write `- T02: \\`name@1.2.3\\``, with `(dev)`, a manager's "
                            "name or `in <folder>` in brackets after it when needed, or `- None.`")
            continue
        task, spec, extra = match.group(1), match.group(2), match.group(3) or ""
        name, version = split_spec(spec)
        entry: Dict[str, Any] = {"task": task, "name": name, "version": version, "dev": False, "manager": None, "folder": ".", "line": number}
        if not NAME_RE.match(name) or ".." in name.split("/") or "//" in name:
            problems.append(f"'## Dependencies' line {number}: '{name}' is not a package name")
            continue
        wrong = version_problem(version)
        if wrong:
            problems.append(f"'## Dependencies' line {number}: {name} {wrong}. Pin it to the exact version the task needs, such as `{name}@1.2.3`")
            continue
        bad = False
        for word in (part.strip() for part in extra.split(",") if part.strip()):
            if word.lower() == "dev":
                entry["dev"] = True
            elif word.lower() in MANAGERS:
                entry["manager"] = word.lower()
            elif word.lower().startswith("in ") and FOLDER_RE.match(word[3:].strip().strip("`")) \
                    and ".." not in word[3:].strip().strip("`").split("/"):
                entry["folder"] = word[3:].strip().strip("`")
            else:
                problems.append(f"'## Dependencies' line {number}: '{word}' is not `dev`, a package manager ({', '.join(ORDER)}) or `in <folder>`")
                bad = True
        if not bad:
            entries.append(entry)
    return entries, problems


def problems(text: str) -> List[str]:
    """check-plan's part: the section's own problems, a task the plan does not have, and a package declared twice."""
    entries, found = parse(text)
    tasks = {match.group(1) for match in (TASK_RE.match(line) for line in text.splitlines()) if match}
    seen: Dict[Tuple[str, str], int] = {}
    for entry in entries:
        if entry["task"] not in tasks:
            found.append(f"'## Dependencies' line {entry['line']} gives {entry['name']} to {entry['task']}, which is not a task in this plan")
        key = (entry["folder"], entry["name"].split("[", 1)[0].lower())
        if key in seen:
            found.append(f"'## Dependencies' declares {entry['name']} twice (lines {seen[key]} and {entry['line']}): declare it once, on the task that first needs it")
        seen.setdefault(key, entry["line"])
    return found


def declared(text: str, task: str) -> List[Dict[str, Any]]:
    """The packages the plan declares for one task (none when the section has problems: check-plan refused such a plan)."""
    entries, found = parse(text)
    return [entry for entry in entries if entry["task"] == task] if not found else []


def detect(folder: Path) -> List[str]:
    """The managers a folder shows it uses, one per language (JavaScript, Python, Go, Rust), by lockfile first, then by
    manifest, in ORDER."""
    found: Dict[str, str] = {}
    for key in ("lockfiles", "manifests"):
        for name in ORDER:
            ecosystem = ECOSYSTEM[name]
            if ecosystem not in found and any((folder / item).is_file() for item in MANAGERS[name][key]):
                found[ecosystem] = name
    return [name for name in ORDER if name in found.values()]


def command(manager: str, packages: Sequence[Dict[str, Any]], dev: bool) -> List[str]:
    """The manager's command that adds these packages, each pinned to its exact version."""
    table = MANAGERS[manager]
    words = list(table["command"]) + (list(table["dev"] or ()) if dev else [])
    return words + [table["spec"].format(name=item["name"], version=item["version"]) for item in packages]
