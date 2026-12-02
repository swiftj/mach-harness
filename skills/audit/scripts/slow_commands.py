"""Project commands that defeat their own build tool's caches, read but never run.

    findings(command, project)  -> what in `command` makes every run start from nothing, each with the sentence to show
    project_commands(project, config, report) -> the project's build, test and lint commands, as the build station finds them

A test, build or lint command is looked at as it is written and one level into what it calls: the recipe lines of the
`make <target>` it runs, or the package.json script `npm test` or `npm run <name>` (pnpm, yarn, bun) runs. Nothing is run.
What is flagged: Gradle `--rerun`, `--rerun-tasks`, `--no-build-cache`, `--no-daemon` and a `clean` task before
`test`/`build`/`check`/`verify` in the same invocation; Maven `clean` before `test`/`verify` (or `package`/`install`,
which run the tests, unless the tests are skipped); `go test -count=1`; Jest `--no-cache`; pytest `--cache-clear`; and
`cargo clean`. A finding is advice: the audit shows it as a note and `/mach doctor` as a warning row; nothing is refused.

The audit station's audit.py and the run station's doctor.py both load this file. Standard library only, Python 3.8.
"""

import json
import re
import shlex
from pathlib import Path
from typing import Any, Dict, List, Optional, Sequence, Tuple

KINDS = ("build", "test", "lint")
LABELS = {"build": "build command", "test": "test command", "lint": "lint command"}
OPERATORS = {"&&", "||", ";", "|", "&", ";;"}
# Words in front of a program that do not change which program runs.
PREFIXES = {"env", "exec", "time", "command", "nice", "nohup"}
MAKES = {"make", "gmake", "$(MAKE)", "${MAKE}"}
NODE_RUNNERS = {"npm", "pnpm", "yarn", "bun"}
GRADLE_GOALS = {"test", "build", "check", "verify"}
MAVEN_GOALS = {"test", "verify", "package", "install", "deploy"}
MAVEN_SKIPS_TESTS = re.compile(r"^-D(skipTests|maven\.test\.skip)(=true)?$")
ALWAYS_RUNS_AGAIN = "a test whose code changed always runs again, so MACH needs no such flag"
SAYS = {
    "--rerun": "makes Gradle run every test again even when nothing it depends on changed",
    "--rerun-tasks": "makes Gradle redo every task, compiling included, even when nothing changed",
    "--no-build-cache": "stops Gradle from reusing work it has already done",
    "--no-daemon": "starts a new Gradle process for every run and so adds seconds each time the command runs",
    "gradle clean": "deletes what Gradle built before, so every run compiles and tests everything again",
    "maven clean": "deletes what Maven built before, so every run compiles and tests everything again",
    "-count=1": "turns off Go's test cache, so the tests of every package run again even when nothing changed",
    "--no-cache": "turns off Jest's cache, so every file is transformed again on every run",
    "--cache-clear": "empties pytest's cache before every run, so it forgets which tests failed last",
    "cargo clean": "deletes everything Cargo built, so the next run compiles every crate again",
}


TOOLS = {"gradle clean": "Gradle", "maven clean": "Maven", "-count=1": "Go", "--no-cache": "Jest", "--cache-clear": "pytest", "cargo clean": "Cargo"}


def read(path: Path, limit: int = 1_000_000) -> str:
    try:
        if path.stat().st_size > limit:
            return ""
        return path.read_text(encoding="utf-8", errors="replace")
    except OSError:
        return ""


def tokens(line: str) -> List[str]:
    """Words and shell operators, quotes removed. A line that cannot be parsed is split on spaces."""
    try:
        lexer = shlex.shlex(line, posix=True, punctuation_chars=";&|")
        lexer.whitespace_split = True
        lexer.commenters = ""
        return list(lexer)
    except ValueError:
        return line.split()


def simple_commands(line: str) -> List[List[str]]:
    """The commands of one shell line, split at &&, ||, ;, | and &."""
    found, current = [], []  # type: List[List[str]], List[str]
    for word in tokens(line):
        if word in OPERATORS or (word and set(word) <= set(";&|")):
            if current:
                found.append(current)
            current = []
        else:
            current.append(word)
    if current:
        found.append(current)
    return found


def program(words: Sequence[str]) -> Tuple[str, List[str]]:
    """The program a simple command runs, by its base name, and the words after it. Leading VAR=value, `env` and the
    like are skipped; `npx jest`, `pnpm exec jest`, `yarn jest` and `python -m pytest` count as the tool itself."""
    rest = list(words)
    while rest and (re.match(r"^[A-Za-z_][A-Za-z0-9_]*=", rest[0]) or rest[0] in PREFIXES):
        rest = rest[1:]
    if not rest:
        return "", []
    name, rest = rest[0].rsplit("/", 1)[-1], rest[1:]
    if name in ("npx", "bunx") or (name in ("pnpm", "yarn") and rest and rest[0] in ("exec", "dlx")):
        if name in ("pnpm", "yarn"):
            rest = rest[1:]
        while rest and rest[0].startswith("-"):
            rest = rest[1:]
        if rest:
            return rest[0].rsplit("/", 1)[-1], rest[1:]
        return name, []
    if name in ("pnpm", "yarn") and rest and rest[0] == "jest":
        return "jest", rest[1:]
    if re.match(r"^python[0-9.]*$", name) and len(rest) >= 2 and rest[0] == "-m":
        return rest[1], rest[2:]
    if name.endswith(".bat") or name.endswith(".cmd"):
        name = name.rsplit(".", 1)[0]
    return name, rest


def task(word: str) -> str:
    """A Gradle task's own name (`:app:test` is `test`)."""
    return word.rsplit(":", 1)[-1]


def in_command(words: Sequence[str]) -> List[str]:
    """The keys of SAYS this one simple command holds."""
    name, rest = program(words)
    flags = [word for word in rest if word.startswith("-")]
    found = []
    if name in ("gradle", "gradlew"):
        found += [flag for flag in ("--rerun", "--rerun-tasks", "--no-build-cache", "--no-daemon") if flag in flags]
        goals = [task(word) for word in rest if not word.startswith("-")]
        if "clean" in goals and any(goal in GRADLE_GOALS for goal in goals[goals.index("clean") + 1:]):
            found.append("gradle clean")
    elif name in ("mvn", "mvnw"):
        goals = [word for word in rest if not word.startswith("-")]
        skipped = any(MAVEN_SKIPS_TESTS.match(word) for word in flags)
        wanted = {"test", "verify"} if skipped else MAVEN_GOALS
        if "clean" in goals and any(goal in wanted for goal in goals[goals.index("clean") + 1:]):
            found.append("maven clean")
    elif name == "go" and rest[:1] == ["test"]:
        if "-count=1" in rest or "--count=1" in rest or any(rest[i] in ("-count", "--count") and rest[i + 1] == "1" for i in range(len(rest) - 1)):
            found.append("-count=1")
    elif name == "jest":
        if "--no-cache" in flags:
            found.append("--no-cache")
    elif name in ("pytest", "py.test"):
        if "--cache-clear" in flags:
            found.append("--cache-clear")
    elif name == "cargo" and rest[:1] == ["clean"]:
        found.append("cargo clean")
    return found


def without(line: str, key: str) -> str:
    """The line with what `key` names taken out, as a person would write it; empty when nothing would be left."""
    if key == "cargo clean":
        text = re.sub(r"(^|(?<=[;&|]))\s*cargo\s+clean\b[^;&|]*(&&|;|\|\|)?\s*", " ", line)
        text = re.sub(r"\s*(&&|;|\|\|)\s*$", "", text)
    elif key in ("gradle clean", "maven clean"):
        text = re.sub(r"(?<!\S)(:[\w.:-]*:)?clean(?!\S)", "", line, count=1)
    elif key == "-count=1":
        text = re.sub(r"(?<!\S)--?count(=|\s+)1(?!\S)", "", line, count=1)
    else:
        text = re.sub(r"(?<!\S)" + re.escape(key) + r"(?!\S)", "", line, count=1)
    return re.sub(r"[ \t]+", " ", text).strip()


def makefile_text(project: Path, file: Optional[str] = None) -> str:
    text = ""
    for name in ([file] if file else ["GNUmakefile", "makefile", "Makefile"]):
        if (project / name).is_file():
            text = read(project / name)
            break
    for included in re.findall(r"^-?include\s+(.+)$", text, re.MULTILINE):
        for part in included.split():
            text += "\n" + read(project / part)
    return text


def make_variables(text: str) -> Dict[str, str]:
    """Simple variable definitions (NAME = value, :=, ::=, ?=), so a recipe's $(GRADLE) can be read as ./gradlew."""
    found: Dict[str, str] = {}
    for name, operator, value in re.findall(r"^(?:override\s+|export\s+)?([A-Za-z_][A-Za-z0-9_]*)\s*(\?=|::=|:=|=)\s*(.*)$", text, re.MULTILINE):
        if operator == "?=" and name in found:
            continue
        found[name] = value.strip()
    return found


def expand(line: str, variables: Dict[str, str]) -> str:
    for _ in range(3):
        line = re.sub(r"\$[({]([A-Za-z_][A-Za-z0-9_]*)[)}]", lambda m: variables.get(m.group(1), m.group(0)) if m.group(1) != "MAKE" else m.group(0), line)
    return line


def recipe(text: str, target: Optional[str]) -> List[str]:
    """The recipe lines of one target (the first ordinary one when `target` is None), with @, - and + taken off."""
    lines = text.replace("\\\n", " ").splitlines()
    found: List[str] = []
    inside = False
    for line in lines:
        if inside and line.startswith("\t"):
            found.append(line.strip().lstrip("@-+").strip())
            continue
        if inside and (not line.strip() or line.lstrip().startswith("#")):
            continue
        inside = False
        match = re.match(r"^([^\s:#=][^:=]*?)\s*::?(?!=)(.*)$", line)
        if not match:
            continue
        names = match.group(1).split()
        if target is None:
            names = [name for name in names if not name.startswith(".") and "%" not in name]
            if not names:
                continue
            target = names[0]
        if target in names:
            inside = True
            after = match.group(2)
            if ";" in after:
                found.append(after.split(";", 1)[1].strip().lstrip("@-+").strip())
    return [line for line in found if line]


def make_calls(words: Sequence[str]) -> Optional[Tuple[Optional[str], Optional[str], List[str]]]:
    """For `make [options] [targets]`: (the folder from -C, the file from -f, the targets); None when it is not make."""
    rest = list(words)
    while rest and re.match(r"^[A-Za-z_][A-Za-z0-9_]*=", rest[0]):
        rest = rest[1:]
    if not rest or rest[0].rsplit("/", 1)[-1] not in MAKES:
        return None
    folder, file, targets = None, None, []  # type: Optional[str], Optional[str], List[str]
    index = 1
    while index < len(rest):
        word = rest[index]
        if word in ("-C", "--directory", "-f", "--file", "--makefile") and index + 1 < len(rest):
            if word == "-C" or word == "--directory":
                folder = rest[index + 1]
            else:
                file = rest[index + 1]
            index += 2
            continue
        if word.startswith(("-C", "--directory=")) and len(word) > 2:
            folder = word.split("=", 1)[-1] if word.startswith("--") else word[2:]
        elif word.startswith(("--file=", "--makefile=")):
            file = word.split("=", 1)[1]
        elif not word.startswith("-") and "=" not in word:
            targets.append(word)
        index += 1
    return folder, file, targets


def script_calls(words: Sequence[str], scripts: Dict[str, Any]) -> Optional[str]:
    """The package.json script name `npm test`, `npm run x`, `pnpm x`, `yarn x` or `bun run x` runs; None otherwise."""
    rest = list(words)
    while rest and re.match(r"^[A-Za-z_][A-Za-z0-9_]*=", rest[0]):
        rest = rest[1:]
    if len(rest) < 2 or rest[0].rsplit("/", 1)[-1] not in NODE_RUNNERS:
        return None
    runner, args = rest[0].rsplit("/", 1)[-1], [word for word in rest[1:] if not word.startswith("-")]
    if not args:
        return None
    if args[0] in ("test", "t", "tst") and runner != "bun":
        return "test"
    if args[0] in ("run", "run-script") and len(args) > 1:
        return args[1]
    if runner in ("pnpm", "yarn") and args[0] in scripts:
        return args[0]
    return None


def findings(command: Optional[str], project: Path) -> List[Dict[str, str]]:
    """What in `command`, or one level into the make target or package script it runs, makes every run start from nothing.

    Each finding: `flag` (as written: --rerun, clean, -count=1, cargo clean ...), `tool`, `line` (the line holding it),
    `where` ("" for the command itself, else "the Makefile's 'test' target" or "the package.json script \"test\""),
    `why` (what it does) and `instead` (the line without it, "" when nothing would be left). Reads files; runs nothing."""
    if not isinstance(command, str) or not command.strip() or command.startswith("builtin:"):
        return []
    project = Path(project)
    package: Dict[str, Any] = {}
    try:
        loaded = json.loads(read(project / "package.json") or "{}")
        package = loaded if isinstance(loaded, dict) else {}
    except ValueError:
        pass
    scripts = package.get("scripts") if isinstance(package.get("scripts"), dict) else {}
    places: List[Tuple[str, str, str]] = [(command, command, "")]
    for words in simple_commands(command):
        called = make_calls(words)
        if called is not None:
            folder, file, targets = called
            base = project / folder if folder else project
            text = makefile_text(base, file)
            variables = make_variables(text)
            for target in (targets or [None]):
                lines = recipe(text, target)
                name = target or "default"
                places += [(line, expand(line, variables), f"the Makefile's '{name}' target") for line in lines]
            continue
        name = script_calls(words, scripts)
        if name and isinstance(scripts.get(name), str):
            places.append((scripts[name], scripts[name], f"the package.json script \"{name}\""))
    found: List[Dict[str, str]] = []
    seen = set()
    for line, expanded, where in places:
        keys = [key for words in simple_commands(expanded) for key in in_command(words)]
        instead = line
        for key in keys:
            instead = without(instead, key)
        for key in keys:
            if (key, line) in seen:
                continue
            seen.add((key, line))
            found.append({"flag": "clean" if key in ("gradle clean", "maven clean") else key, "tool": TOOLS.get(key, "Gradle"),
                          "line": line, "where": where, "why": SAYS[key], "instead": instead})
    return found


def sentence(kind: str, command: str, finding: Dict[str, str]) -> str:
    """One plain sentence a person reads: which flag, in which command, and what to write instead."""
    label = LABELS.get(kind, "command")
    if finding["where"]:
        head = f"The {label} `{command}` runs `{finding['line']}` ({finding['where']}), and {finding['flag']} there {finding['why']}."
    else:
        head = f"The {label} `{command}` uses {finding['flag']}, which {finding['why']}."
    tail = "MACH needs no such flag" if finding["flag"] == "--no-daemon" else ALWAYS_RUNS_AGAIN
    if finding["instead"]:
        return f"{head} Write `{finding['instead']}` instead: {tail}."
    return f"{head} Take it out: {tail}."


def project_commands(project: Path, config: Any, report: Any = None) -> Dict[str, str]:
    """The project's build, test and lint commands as the build station finds them: build.commands, then audit.commands,
    then the last audit report's. Kinds with none are left out."""
    config = config if isinstance(config, dict) else {}
    found: Dict[str, str] = {}
    for kind in KINDS:
        for section in ("build", "audit"):
            part = config.get(section) if isinstance(config.get(section), dict) else {}
            commands = part.get("commands") if isinstance(part.get("commands"), dict) else {}
            if isinstance(commands.get(kind), str) and commands[kind].strip():
                found[kind] = commands[kind]
                break
        if kind not in found and isinstance(report, dict):
            entry = (report.get("commands") or {}).get(kind) if isinstance(report.get("commands"), dict) else None
            command = entry.get("command") if isinstance(entry, dict) else None
            if isinstance(command, str) and command.strip() and not command.startswith("builtin:"):
                found[kind] = command
    return found


def for_project(project: Path, commands: Dict[str, Optional[str]]) -> List[Dict[str, str]]:
    """Every finding of every command, each with `kind`, `command` and `says` (the sentence) added."""
    found = []
    for kind in KINDS:
        command = commands.get(kind)
        for finding in findings(command, project):
            found.append({"kind": kind, "command": str(command), **finding, "says": sentence(kind, str(command), finding)})
    return found
