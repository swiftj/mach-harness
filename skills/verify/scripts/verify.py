#!/usr/bin/env python3
"""MACH verify station: turn "it works" into evidence someone else can inspect.

The verifier (a model, in a fresh context) runs the built slice the way its user would and
captures what happened. This script decides everything a script can decide: whether verification
may start, what must be proven, whether each claim has a real, fresh evidence file behind it,
and the verdict.

    verify.py start <ticket>     check the gates, run (or reuse) the suite and contract checks, print what to prove and how
    verify.py capture <ticket> <ID> [<ID>...] | all [--note TEXT]
                                 start the app (verify.run), run each check's own driver, evidence/checks/<ID>/driver.py,
                                 save its transcript in that check's folder, and always stop the app
    verify.py capture <ticket> <driver.py> --out FILE [--input FILE] [-- ARG...]
                                 run one Python driver from the evidence folder and save its transcript there
    verify.py record <ticket> <ID> --result pass|fail [--evidence FILE] --note "what was observed"
    verify.py record <ticket> --from FILE    record several checks from a JSON list, all or none
    verify.py save-run <ticket> --start CMD --ready URL|PORT|LINE [--stop CMD] [--seed CMD] [--env NAME=VALUE] [--base-url URL]
                                 try a way to run the app and, when it works, keep it as verify.run in .factory/config.json
    verify.py kit <ticket> [--add FILE --as NAME]
                                 list the project's verify kit (.factory/verify-kit), or add a file from the evidence folder to it
    verify.py cannot-drive <ticket> --why "what in this environment stops the app being driven" --tried "..." --tried "..."
                                 the driven checks not yet recorded are unproven, not failed; finish then stops for a person
    verify.py finish <ticket>    verdict: PASS, FAIL_WITH_EVIDENCE or INCOMPLETE_EVIDENCE
    verify.py again <ticket> --by NAME
                                 a person's decision: the last verdict is set aside and the same build is verified again
    verify.py status <ticket>
    verify.py browser-check <ticket>
                                 check again, during a run, whether a browser can start here; record the answer

Every form is one plain command: no shell redirect, pipe, heredoc or change of directory is ever
needed, so the station works inside the Factory's restricted tool list (M4 known issue 9, D22).
`capture` replaces `python3 driver.py > evidence/run.log 2>&1`; `record --from` replaces a series of
`record` calls chained in one shell command. Neither relaxes a check: `capture` runs only the
station's own Python on a script inside the evidence folder, which the tool list already allows,
and every record from a file passes exactly the checks of a single `record`.

How each check is proven (0.29.0). verify.proof is "drive" (the default) or "tests", for the project or per app type.
With "drive", MACH runs the app itself from verify.run and each check has one small driver written with the helper
module mach_verify.py; scenarios are driven, and a matrix rule is proven by the builder's tests unless the spec tags it
[proof: drive] (a scenario tagged [proof: tests] is proven by tests too). With "tests", nothing is started and no
driver is written: start finds the tests that name each check and writes their run as that check's evidence, and the
verifier audits each test against the spec. A check whose capture fails verify.max_tries times (default 3) is not
proven, with its last output, and goes back to the builder like a failed check. An app with no recipe that cannot run
here, or whose start keeps failing, is proven by tests for that ticket, with the choice recorded and said.

What must be proven: every scenario (AC-NN) in spec.json with the scenario's own data, every
decision matrix rule (RN), and any holdout check a person left in .factory/holdouts/<ticket>/.

No screen here (browser.py): for a web, desktop or mobile slice that is driven, start really starts a browser (or the app
type's screen capture) for a moment. When nothing can, and verify.screen_evidence is "prefer" (the default), the slice is
verified from what works without a screen (FALLBACK_EVIDENCE): every other check is unchanged, and nothing goes back to the
builder for it. "require" keeps screenshots required and the ticket waits for a person; "never" tries no browser.
verify.required_evidence still wins over all of it. A web slice needs screenshots only; a recording or a trace only when
verify.required_evidence asks for one.

Neighbours (M15, neighbours.py): at High risk, up to verify.neighbours (default 2) scenarios that shipped with other slices of
the same epic, chosen by rule at start and proven again on the built result as NEIGHBOUR-N. A project that sets
verify.neighbours gets that many at every risk (0 switches it off). One that fails is a failed check of its own.

Standard library only. It runs the project's test command inside the cell.
"""

import argparse
import fnmatch
import hashlib
import json
import os
import re
import shlex
import shutil
import signal
import subprocess
import sys
import time
from datetime import datetime, timezone
from pathlib import Path
from typing import Any, Dict, List, Optional, Sequence, Tuple

TICKET_ID_RE = re.compile(r"^[A-Za-z0-9][A-Za-z0-9_-]*(?:\.[A-Za-z0-9_-]+)*$")
AUTO_FILES = ("test-suite.log", "contract-check.log", "results.json", "summary.json", "findings.md", "tests-run.log", "app-run.log")
RECORDS_FILE = "verify-records.json"  # in the cell folder, never in evidence/: an input to `record --from`, not evidence
CAPTURE_TIMEOUT = 600
IMAGE = ["*.png", "*.jpg", "*.jpeg"]
VIDEO = ["*.webm", "*.mp4", "*.mov", "*.gif", "*trace*.zip"]
# For each app type: the kinds of evidence a reviewer needs, each satisfied by any matching file.
REQUIRED_EVIDENCE: Dict[str, List[Dict[str, Any]]] = {
    "web": [{"kind": "screenshot", "match": IMAGE}],  # a recording or a trace only when verify.required_evidence asks for one
    "cli": [{"kind": "terminal session", "match": ["*.gif", "*.cast", "*.log", "*.txt"]}, {"kind": "exit codes", "match": ["exit-codes.json"]}],
    "api": [{"kind": "request and response dump", "match": ["*.json", "*.log", "*.txt", "*.http"]}],
    "rest": [{"kind": "request and response dump", "match": ["*.json", "*.log", "*.txt", "*.http"]}],
    "grpc": [{"kind": "request and response dump", "match": ["*.json", "*.log", "*.txt"]}],
    "desktop": [{"kind": "screenshot", "match": IMAGE}, {"kind": "recording of the interaction", "match": VIDEO}],
    "mobile": [{"kind": "screenshot", "match": IMAGE}, {"kind": "recording of the interaction", "match": VIDEO}],
    "library": [{"kind": "transcript of calling the library as a consumer", "match": ["*.log", "*.txt", "*.json"]}],
}
# When nothing here can capture a screen (browser.py found that out by really starting one), a web, desktop or mobile
# slice is verified from what works without one: at least one such file, captured in this run, beside every other check.
HEADLESS_WEB = ["*.log", "*.txt", "*.html", "*.htm", "*.json", "*.har", "*.http", "*.xml"]
FALLBACK_EVIDENCE: Dict[str, List[Dict[str, Any]]] = {
    "web": [{"kind": "record of driving the app without a browser (a request and response dump, the page's HTML saved as text, "
                     "a transcript from curl or the framework's own test client, or a DOM or accessibility snapshot)", "match": HEADLESS_WEB}],
    "desktop": [{"kind": "record of driving the app without a screen (a transcript of its own test harness or command line, "
                         "a log of the interaction, or an accessibility snapshot)", "match": ["*.log", "*.txt", "*.json", "*.xml"]}],
    "mobile": [{"kind": "record of driving the app without a screen (a transcript of its own test harness, a log of the interaction, "
                        "or a view hierarchy dump)", "match": ["*.log", "*.txt", "*.json", "*.xml"]}],
}
SCREEN_SETTINGS = ("prefer", "require", "never")  # verify.screen_evidence; anything else reads as "prefer"
CHECKS_DIR = "checks"  # evidence/checks/<ID>/: one check's driver and everything it captured, so each check is hashed on its own
DRIVER = "driver.py"
RUN_LOG = "run.log"
CHECK_RUN = "run.json"  # evidence/checks/<ID>/run.json: that check's own env and seed, for its capture only
TESTS_LOG = "tests.log"  # evidence/checks/<ID>/tests.log: for a check proven by tests, the tests that name it and their run
TESTS_RUN = "tests-run.log"
APP_LOG = "app-run.log"
KIT_DIR = ".factory/verify-kit"  # beside the project's settings: shared seeding, faked services, sign-in helpers. Never secrets.
KIT_SUFFIXES = (".py", ".json", ".sql", ".txt", ".md", ".yaml", ".yml", ".csv", ".toml", ".js", ".ts", ".http")
PROOFS = ("drive", "tests")
OLD_TEMPLATE_NEIGHBOURS = 2  # what templates/config.json shipped as verify.neighbours before 0.29.0
DEFAULT_TRIES = 3
PROOF_TAG_RE = re.compile(r"\[proof:\s*(tests|drive)\]", re.IGNORECASE)
PROOF_LINE_RE = re.compile(r"^\s*(?:[-*+]\s+)?\[proof:\s*(tests|drive)\]\s*:?\s*(.+)$", re.IGNORECASE)
CHECK_ID_RE = re.compile(r"\b(AC-\d{2,}|R\d+|H-[A-Za-z0-9-]+)\b")
NEEDS_RUN = ("web", "api", "rest", "grpc", "desktop", "mobile")  # app types whose drivers need the app running
LOCAL_RUN_TOOLS = {"mobile": ("xcrun", "adb", "emulator")}  # with none of these and no verify.run, it cannot run here
TEST_NAME_RE = re.compile(r"(?:^|/)(?:tests?|__tests__|spec)/|(?:^|/)test_[^/]*\.py$|_test\.(?:py|go|rb|exs?)$|\.(?:test|spec)\.[cm]?[jt]sx?$"
                          r"|Tests?\.(?:java|kt|cs|swift)$")
TOOLS = ("playwright", "cypress", "vhs", "asciinema", "ffmpeg", "curl", "grpcurl", "k6", "protoc", "buf", "xcrun", "adb", "cliclick", "xdotool", "screencapture", "node", "npx")
# M14 C: the product manager's approved pictures, in the cell's mocks/ (written by intake). For these app types each needs a
# side-by-side record against a capture of the built screen from this run. A copy goes to evidence/mocks/, which is never evidence.
MOCK_APP_TYPES = ("web", "desktop", "mobile")
MOCK_RESULTS = {"matches": "matches", "differs": "differs", "cannot-compare": "cannot compare"}
MOCKS_DIR = "mocks"
NEIGHBOUR_KIND = "neighbour"
NEIGHBOUR_FINDINGS = ("A shipped scenario of a neighbouring slice no longer holds on this build. Either this change broke behaviour that "
                      "has shipped, and the builder fixes the code so the scenario holds again (never by changing the shipped scenario, its "
                      "tests or this spec); or this spec should have declared an effect on that slice's rule in '## Effects on shipped "
                      "behaviour', which is the product manager's decision, not the builder's. In that case the builder makes no change for "
                      "it and says so in the revision, and a person sends the ticket back to planning (/mach replan <ticket> \"<why>\"), where "
                      "the contract engineer records the question (cell.py spec-question) and a person answers it or sends it to the product "
                      "manager (product-answer).")


# Files that running a build or test suite leaves behind. They are never part of a change, so the
# gates ignore them even when the project forgot to git-ignore them.
BYPRODUCT_RE = re.compile(
    r"(^|/)(__pycache__|\.pytest_cache|\.mypy_cache|\.ruff_cache|\.tox|\.nox|htmlcov|\.hypothesis|node_modules|\.gradle|\.next|\.turbo|coverage)(/|$)"
    r"|\.py[co]$|(^|/)\.coverage(\..*)?$|(^|/)\.DS_Store$|\.egg-info(/|$)|\.tsbuildinfo$"
)


def is_byproduct(name: str) -> bool:
    return bool(BYPRODUCT_RE.search(name))


class VerifyError(Exception):
    """A gate refused. Printed without a traceback; exit code 1. `code` names the gate's reason for the lifecycle log."""

    def __init__(self, message: str = "", code: str = "refused") -> None:
        super().__init__(message)
        self.code = code

# MACH runs the app (app_run.py, beside this script) and supplies the driver's tools (mach_verify.py, put on the driver's path).
try:
    sys.path.insert(0, str(Path(__file__).resolve().parent))
    import app_run  # noqa: E402
except Exception:  # noqa: BLE001
    app_run = None
HELPER = Path(__file__).resolve().parent / "mach_verify.py"

# M15: the neighbouring shipped scenarios. Beside this script; it reads the shipped specs through the intent and run skills' helpers.
try:
    sys.path.insert(0, str(Path(__file__).resolve().parent))
    import neighbours  # noqa: E402
except Exception:  # noqa: BLE001
    neighbours = None

# Whether a screen can be captured here, found by really starting one (browser.py, beside this script). Without it nothing
# is tried, and a web, desktop or mobile slice needs screenshots as before. The two hooks let tests fake the start.
try:
    import browser  # noqa: E402
except Exception:  # noqa: BLE001
    browser = None
BROWSER_LAUNCH = None
BROWSER_WHICH = None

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

# A ticket's checkout, a worktree or a clone (workspace.py, with the intent station). Without it every checkout is taken for a worktree.
try:
    import workspace  # noqa: E402
except Exception:  # noqa: BLE001
    workspace = None


def split_holder(parser: Any, argv: Optional[Sequence[str]]) -> Tuple[List[str], Optional[str]]:
    items = list(sys.argv[1:] if argv is None else argv)
    return _claim.station_argv(parser, items) if _claim is not None else (items, None)


READS = ('status',)  # commands that change nothing: a holderless call of one is never refused


def taken_over(project: Optional[Path], ticket_id: Any, holder: Optional[str], command: Optional[str] = None) -> Optional[str]:
    """The refusal for a displaced worker, or for a holderless call that changes something while a take-over stands; else None."""
    return _claim.station_stop(project, ticket_id, holder, command, READS) if _claim is not None else None


def guarded(project: Optional[Path], ticket_id: Any, holder: Optional[str], run: Any) -> Any:
    """After a take-over, every station call first says, once, which commits were made outside MACH's stations since (claim.watch;
    nothing is reset, and the reviewers see them), then records the commit it ends on as a station's (claim.record)."""
    if workspace is not None:  # a ticket whose checkout is a clone: the project and the clone take each other's refs before and after
        run = (lambda step: lambda: workspace.around(project, ticket_id, step, VerifyError))(run)
    if _claim is None or project is None or not isinstance(ticket_id, str):
        return run()
    cell_dir = Path(project) / ".factory" / "worktrees" / ticket_id
    said = _claim.watch(cell_dir, ticket_id)
    if said:
        print(f"warning: {said}", file=sys.stderr)
    code = run()
    _claim.record(cell_dir)
    return code

# The environment of the project's commands (the intent station's command_env.py), shared with the audit, build and merge stations.
try:
    import command_env  # noqa: E402
except Exception:  # noqa: BLE001
    command_env = None


def command_env_module() -> Any:
    if command_env is None:
        raise VerifyError("The intent station's command_env.py is not installed beside this skill, so the project's commands cannot be run.",
                          code="command-env-missing")
    return command_env


# The intent station's secret scan (scan.py): nothing that looks like a secret goes into the verify kit or a saved recipe.
try:
    import scan as _scan  # noqa: E402
except Exception:  # noqa: BLE001
    _scan = None
WHICH = shutil.which  # tests replace it to say which tools are installed


def secret_kinds(text: str) -> List[str]:
    return _scan.secrets_in_text(text) if _scan is not None else []


def telemetry(*args: Any, **kwargs: Any) -> None:
    """Report what this station has just recorded to the cell's lifecycle log. Never raises."""
    if lifecycle is not None:
        lifecycle.record(*args, **kwargs)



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


def sentence(text: Any) -> str:
    """A clause from browser.py as a sentence: capital first letter, full stop."""
    text = str(text or "").strip()
    return f"{text[:1].upper()}{text[1:]}." if text else ""


def sha(path: Path) -> str:
    digest = hashlib.sha256()
    with path.open("rb") as handle:
        for block in iter(lambda: handle.read(1 << 20), b""):
            digest.update(block)
    return digest.hexdigest()


class Cell:
    def __init__(self, project: Path, ticket_id: str) -> None:
        if not TICKET_ID_RE.match(ticket_id):
            raise VerifyError(f"'{ticket_id}' is not a usable ticket ID.")
        self.project = project
        self.ticket_id = ticket_id
        self.root = project / ".factory" / "worktrees" / ticket_id
        self.info = load_json(self.root / "cell.json")
        if not isinstance(self.info, dict):
            raise VerifyError(f"MACH has no work on this machine for {ticket_id}.")
        self.evidence = self.root / "evidence"
        self.results_path = self.evidence / "results.json"
        self.results: Dict[str, Any] = load_json(self.results_path, {}) or {}
        self.spec = load_json(self.root / "spec.json", {}) or {}
        self.build = load_json(self.root / "build-report.json", {}) or {}
        config = load_json(project / ".factory" / "config.json", {})
        self.config = config if isinstance(config, dict) else {}

    @property
    def work(self) -> Path:
        return self.root / "repo" if self.info.get("isolation") == "worktree" else self.project

    def section(self, name: str) -> Dict[str, Any]:
        value = self.config.get(name)
        return value if isinstance(value, dict) else {}

    def save_info(self) -> None:
        self.info["updated_at"] = now()
        (self.root / "cell.json").write_text(json.dumps(self.info, indent=2) + "\n", encoding="utf-8")

    def save(self) -> None:
        self.results_path.write_text(json.dumps(self.results, indent=2, ensure_ascii=False) + "\n", encoding="utf-8")

    def require_started(self) -> None:
        if not self.results.get("started_at") or self.results.get("head") != self.head():
            raise VerifyError(f"Verification has not started for this build of {self.ticket_id}. Run: verify.py start {self.ticket_id}", code="not-started")

    def head(self) -> str:
        return git(self.work, "rev-parse", "HEAD").stdout.strip()

    # ---- 0.29.0: how each check is proven, MACH running the app, tries per check ----

    def proof_setting(self) -> Tuple[str, str]:
        """verify.proof for this app type: ('drive' or 'tests', the setting's name), or ('drive', 'default')."""
        value = self.section("verify").get("proof")
        app_type = str(self.info.get("app_type") or "")
        if isinstance(value, dict):
            for key in (app_type, "default", "*"):
                if value.get(key) in PROOFS:
                    return value[key], (f"verify.proof for {app_type}" if key == app_type else "verify.proof")
            return "drive", "default"
        return (value, "verify.proof") if value in PROOFS else ("drive", "default")

    def max_tries(self) -> int:
        """verify.max_tries: failed captures of one check before MACH marks it unproven and carries on (default 3)."""
        value = self.section("verify").get("max_tries")
        return value if isinstance(value, int) and not isinstance(value, bool) and 1 <= value <= 20 else DEFAULT_TRIES

    def run_recipe_raw(self) -> Optional[Dict[str, Any]]:
        """verify.run as the project wrote it: one recipe, or one per app type. None when there is none for this app type."""
        value = self.section("verify").get("run")
        app_type = str(self.info.get("app_type") or "")
        if isinstance(value, dict) and "start" not in value and isinstance(value.get(app_type), dict):
            return value[app_type]
        return value if isinstance(value, dict) and "start" in value else None

    def run_recipe(self) -> Tuple[Optional[Dict[str, Any]], Optional[str]]:
        """(the recipe, checked; or None) and what is wrong with it, in a sentence, when it cannot be used as written."""
        raw = self.run_recipe_raw()
        if raw is None or app_run is None:
            return None, None
        try:
            return app_run.normalise(raw), None
        except app_run.RecipeError as exc:
            return None, str(exc)

    def proof(self) -> Dict[str, Any]:
        """How this ticket's checks are proven: as start decided it, or as it would be decided now."""
        decided = self.results.get("proof")
        if isinstance(decided, dict) and decided.get("proof") in PROOFS:
            return decided
        return decide_proof(self)

    def tests_only(self) -> bool:
        return self.proof()["proof"] == "tests"

    def tags(self) -> Dict[str, str]:
        """[proof: tests] or [proof: drive] in the spec: in a scenario's title, or on a line listing IDs (under the matrix)."""
        if getattr(self, "_tags", None) is None:
            found: Dict[str, str] = {}
            for scenario in self.spec.get("scenarios") or []:
                match = PROOF_TAG_RE.search(str(scenario.get("title") or ""))
                if match and scenario.get("id"):
                    found[str(scenario["id"])] = match.group(1).lower()
            try:
                text = (self.root / "spec.md").read_text(encoding="utf-8-sig")
            except OSError:
                text = ""
            for line in text.splitlines():
                match = PROOF_LINE_RE.match(line)
                if match:
                    for identifier in CHECK_ID_RE.findall(match.group(2)):
                        found[identifier] = match.group(1).lower()
                elif line.lstrip().startswith("#") and PROOF_TAG_RE.search(line):
                    for identifier in CHECK_ID_RE.findall(line.split(":")[0]):
                        found[identifier] = PROOF_TAG_RE.search(line).group(1).lower()
            self._tags = found
        return self._tags

    def named_ids(self) -> set:
        """The check IDs that some test file in the checkout writes exactly as the spec does."""
        if getattr(self, "_named", None) is None:
            ids = [str(s["id"]) for s in self.spec.get("scenarios") or [] if s.get("id")]
            ids += [str(r["id"]) for r in (self.spec.get("decision_matrix") or {}).get("rules") or [] if r.get("id")]
            ids += [h["id"] for h in self.holdouts()]
            found = naming_tests(self, ids, test_files(self)) if (self.work / ".git").exists() or self.work.is_dir() else {}
            self._named = {key for key, value in found.items() if value}
        return self._named

    def check_proof_why(self, target_id: str, kind: str) -> Tuple[str, str]:
        """(drive or tests, and why) for one check. Scenarios and holdouts are driven. A matrix rule is proven by the tests that
        name it, and driven when none does. A tag in the spec, the project's verify.proof, or a driver that could not reach a
        verdict at the cap, decide otherwise; each is said."""
        fallen = (self.results.get("not_driven") or {}).get(target_id)
        if fallen:
            return "tests", f"not driven: {fallen.get('reason')}"
        proof = self.proof()
        if proof["proof"] == "tests":
            source = str(proof.get("source") or "")
            return "tests", ("not driven: " + (f"{source} is 'tests', the project's choice" if source.startswith("verify.proof")
                                                else str(proof.get("why") or source)))
        tag = self.tags().get(target_id) if kind != NEIGHBOUR_KIND else None
        if tag == "tests":
            return "tests", "not driven: the spec tags it [proof: tests]"
        if tag == "drive":
            return "drive", "driven: the spec tags it [proof: drive]"
        if kind == "matrix rule":
            if target_id in self.named_ids():
                return "tests", "not driven: a decision matrix rule is proven by the builder's tests that name it"
            return "drive", "driven: no test names this decision matrix rule"
        return "drive", f"driven: the default for a {kind}"

    def check_proof(self, target_id: str, kind: str) -> str:
        return self.check_proof_why(target_id, kind)[0]

    def driven(self) -> bool:
        """Whether any check is proven by driving the app."""
        return any(target["proof"] == "drive" for target in self.targets())

    def check_dir(self, target_id: str) -> Path:
        return self.evidence / CHECKS_DIR / target_id

    def holdouts(self) -> List[Dict[str, str]]:
        folder = self.project / ".factory" / "holdouts" / self.ticket_id
        found = []
        for path in sorted(folder.glob("*")) if folder.is_dir() else []:
            if path.is_file() and not path.name.startswith("."):
                found.append({"id": "H-" + re.sub(r"[^A-Za-z0-9]+", "-", path.stem).strip("-"), "file": str(path)})
        return found

    def targets(self) -> List[Dict[str, Any]]:
        """Everything this verification must prove."""
        targets: List[Dict[str, Any]] = []
        by_tests = ("Proven by the builder's tests: read evidence/{where} and the tests it names. Record pass only if a test really sets up "
                    "{what} and asserts {then}; record a failed check, saying exactly what is missing or weak, if not.")
        for scenario in self.spec.get("scenarios") or []:
            if scenario.get("id"):
                proof = self.check_proof(scenario["id"], "scenario")
                targets.append({"id": scenario["id"], "kind": "scenario", "title": scenario.get("title"), "steps": scenario.get("steps"), "proof": proof,
                                "prove": "Follow these steps with the scenario's own data." if proof == "drive" else
                                by_tests.format(where=f"{CHECKS_DIR}/{scenario['id']}/{TESTS_LOG}", what="the Given with the scenario's own data",
                                                then="every Then and And line")})
        for rule in (self.spec.get("decision_matrix") or {}).get("rules") or []:
            proof = self.check_proof(rule["id"], "matrix rule")
            targets.append({"id": rule["id"], "kind": "matrix rule", "conditions": rule.get("conditions"), "expected_outcome": rule.get("expected_outcome"),
                            "side_effects": rule.get("side_effects"), "proof": proof,
                            "prove": "Set up one case that matches these conditions, with data you choose yourself, and observe the outcome and side effects."
                            if proof == "drive" else by_tests.format(where=f"{CHECKS_DIR}/{rule['id']}/{TESTS_LOG}", what="a case matching these conditions",
                                                                     then="this outcome, with its exact message, and these side effects")})
        for holdout in self.holdouts():
            proof = self.check_proof(holdout["id"], "holdout")
            targets.append({"id": holdout["id"], "kind": "holdout", "file": holdout["file"], "proof": proof,
                            "prove": "Read the file and carry out the check it describes." if proof == "drive" else
                            by_tests.format(where=f"{CHECKS_DIR}/{holdout['id']}/{TESTS_LOG}", what="the case the file describes", then="what it expects")})
        if not self.tests_only():  # nothing is driven when the tests are the proof, so no shipped scenario is driven again
            for item in (self.results.get("neighbours") or {}).get("chosen") or []:  # M15: chosen at start, by rule
                targets.append({"id": item["id"], "kind": NEIGHBOUR_KIND, "slice_id": item["slice_id"], "scenario": item["scenario"], "title": item.get("title"),
                                "steps": item.get("steps"), "why": item.get("why"), "note": neighbours.NOTE_DATA if neighbours else None, "proof": "drive",
                                "prove": f"This scenario shipped with {item['slice_id']} ({item['scenario']}). Follow its steps on the built result with "
                                         "the scenario's own data and capture what happens: it must still hold."})
        for target in targets:
            target["proof_why"] = ("driven: a shipped scenario of a neighbouring slice" if target["kind"] == NEIGHBOUR_KIND
                                   else self.check_proof_why(target["id"], target["kind"])[1])
            target["evidence_folder"] = f"evidence/{CHECKS_DIR}/{target['id']}/"
            if target["proof"] == "drive":
                target["driver"] = f"evidence/{CHECKS_DIR}/{target['id']}/{DRIVER}"
        return targets

    def override(self) -> Optional[List[str]]:
        """verify.required_evidence for this app type, when the project sets it. It wins over everything else."""
        setting = self.section("verify").get("required_evidence")
        app_type = str(self.info.get("app_type") or "")
        if isinstance(setting, dict) and isinstance(setting.get(app_type), list):
            return [pattern for pattern in setting[app_type] if isinstance(pattern, str)]
        return None

    def merge_with_unproven(self) -> bool:
        """verify.merge_with_unproven (default false): a check that could not be proven (never a failed one) is let through to
        review and merge without a person's decision, recorded as owed after release and shown to the reviewers."""
        return self.section("verify").get("merge_with_unproven") is True

    def screen_setting(self) -> str:
        """verify.screen_evidence: prefer (the default: fall back when no screen can be captured), require or never."""
        value = self.section("verify").get("screen_evidence")
        return value if value in SCREEN_SETTINGS else "prefer"

    def evidence_mode(self) -> Optional[Dict[str, Any]]:
        """For a web, desktop or mobile slice: screen (screenshots and a recording) or headless (what works without a screen), and
        why. None for other app types, whose evidence never needed a screen."""
        app_type = str(self.info.get("app_type") or "")
        if app_type not in FALLBACK_EVIDENCE or not self.driven():
            return None  # nothing is driven, so no screen is wanted
        override = self.override()
        if override is not None:
            pictures = any(fnmatch.fnmatch(f"screen{ext}", pattern.lower()) for pattern in override for ext in (".png", ".jpg", ".jpeg"))
            if pictures:
                return {"mode": "screen", "reason": "setting", "why": f"verify.required_evidence in .factory/config.json names the evidence for {app_type} changes."}
            return {"mode": "headless", "reason": "setting",
                    "why": f"verify.required_evidence in .factory/config.json names the evidence for {app_type} changes, and it asks for no screenshot.",
                    "said": f"The project's settings name the evidence for {app_type} changes and ask for no screenshots; "
                            "this was verified from the files they name."}
        setting = self.screen_setting()
        if setting == "never":
            return {"mode": "headless", "reason": "never",
                    "why": "verify.screen_evidence is 'never' in .factory/config.json, so MACH did not try to capture the screen.",
                    "said": "The project's settings say not to capture the screen, so there are no screenshots; "
                            "this was verified from logs and saved pages." if app_type == "web" else
                            "The project's settings say not to capture the screen, so there are no screenshots; this was verified from logs and transcripts."}
        check = self.results.get("browser_check")
        if isinstance(check, dict) and check.get("can_capture") is False and setting == "prefer":
            return {"mode": "headless", "reason": "no-capture", "why": sentence(check.get("words")),
                    "tool_said": check.get("why"),
                    "said": browser.headless_sentence(app_type) if browser else "Nothing here could capture the screen, so there are no screenshots."}
        if isinstance(check, dict) and check.get("can_capture") is False:
            return {"mode": "screen", "reason": "require", "why": "verify.screen_evidence is 'require' in .factory/config.json, and "
                    f"{check.get('words')}.", "tool_said": check.get("why")}
        return {"mode": "screen", "reason": "capture" if isinstance(check, dict) else "default",
                "why": sentence(check.get("words")) if isinstance(check, dict) else
                "Screenshots are the default." if app_type == "web" else "Screenshots and a recording are the default."}

    def headless(self) -> bool:
        mode = self.evidence_mode()
        return bool(mode and mode["mode"] == "headless")

    def required_evidence(self) -> List[Dict[str, Any]]:
        """The kinds of file the app type needs from driving it. None when nothing is driven: each check then cites its tests."""
        if not self.driven():
            return []
        override = self.override()
        app_type = str(self.info.get("app_type") or "")
        if override is not None:
            return [{"kind": pattern, "match": [pattern]} for pattern in override]
        if self.headless():
            return FALLBACK_EVIDENCE[app_type]
        return REQUIRED_EVIDENCE.get(app_type, [])

    def evidence_files(self) -> List[str]:
        if not self.evidence.is_dir():
            return []
        return sorted(p.relative_to(self.evidence).as_posix() for p in self.evidence.rglob("*")
                      if p.is_file() and not p.relative_to(self.evidence).parts[0].startswith("previous-") and not p.name.startswith("."))


def test_command(cell: Cell) -> Optional[str]:
    command = (cell.build.get("tests") or {}).get("command")
    if isinstance(command, str) and command.strip():
        return command
    for section in ("build", "audit"):
        commands = cell.section(section).get("commands")
        if isinstance(commands, dict) and isinstance(commands.get("test"), str):
            return commands["test"]
    return None


def run_logged(cell: Cell, command: str, log: Path, timeout: int = 600) -> Dict[str, Any]:
    argv = shlex.split(command)
    # One rule for every station's project commands (command_env.py): no Python byte code left in the checkout, a package
    # cache that cannot be written pointed into the project's .factory/cache/, commands.env, and a leading VAR=value.
    env, argv = command_env_module().environment(cell.project, cell.work, argv)
    started = time.monotonic()
    if not argv or (shutil.which(argv[0]) is None and not (cell.work / argv[0]).is_file()):
        code, out = 127, f"'{argv[0] if argv else command}' is not installed or not on PATH."
    else:
        try:
            done = subprocess.run(argv, cwd=str(cell.work), capture_output=True, text=True, errors="replace", timeout=timeout, stdin=subprocess.DEVNULL, env=env)
            code, out = done.returncode, done.stdout + ("\n" + done.stderr if done.stderr else "")
        except subprocess.TimeoutExpired:
            code, out = 124, f"Still running after {timeout} seconds; stopped."
    seconds = round(time.monotonic() - started, 1)
    hint = command_env_module().network_hint(out) if code not in (0, 124, 127) else None
    log.write_text(f"$ {command}\n(in {cell.work}, at {now()})\n\n{out.rstrip()}\n\nexit code: {code}\nseconds: {seconds}\n" + (f"\n{hint}\n" if hint else ""),
                   encoding="utf-8")
    return {"command": command, "exit_code": code, "passed": code == 0, "seconds": seconds, "log": log.name, **({"hint": hint} if hint else {})}


def check_contracts(cell: Cell) -> Dict[str, Any]:
    """Each contract the plan listed must exist and be well formed; compile it where a tool is at hand."""
    lines: List[str] = []
    valid = True
    contracts = cell.info.get("contracts") or []
    for name in contracts:
        path = cell.work / name
        if not path.is_file():
            valid = False
            lines.append(f"FAIL {name}: missing from the ticket's folder.")
            continue
        text = path.read_text(encoding="utf-8", errors="replace")
        if not text.strip():
            valid = False
            lines.append(f"FAIL {name}: empty.")
        elif name.endswith(".json"):
            try:
                json.loads(text)
                lines.append(f"ok   {name}: valid JSON.")
            except ValueError as exc:
                valid = False
                lines.append(f"FAIL {name}: not valid JSON: {exc}")
        elif name.endswith(".proto") and shutil.which("protoc"):
            done = subprocess.run(["protoc", f"--proto_path={cell.work}", "--descriptor_set_out=" + os.devnull, name], cwd=str(cell.work), capture_output=True, text=True)
            valid = valid and done.returncode == 0
            lines.append(f"{'ok  ' if done.returncode == 0 else 'FAIL'} {name}: protoc {'compiled it' if done.returncode == 0 else 'rejected it: ' + done.stderr.strip()[:400]}")
        elif name.endswith(".py"):
            try:
                compile(text, name, "exec")
                lines.append(f"ok   {name}: compiles.")
            except SyntaxError as exc:
                valid = False
                lines.append(f"FAIL {name}: {exc}")
        else:
            lines.append(f"ok   {name}: present (no compiler for this format was available here).")
    if not contracts:
        lines.append("The plan lists no contract files for this slice.")
    (cell.evidence / "contract-check.log").write_text(f"Contract check at {now()}\n\n" + "\n".join(lines) + "\n", encoding="utf-8")
    return {"valid": valid, "files": contracts, "log": "contract-check.log"}


def decide_proof(cell: Cell) -> Dict[str, Any]:
    """How this ticket is proven: by driving the app (the default) or by the builder's tests, and why, in a sentence.
    A missing recipe is never a refusal: an app that cannot run here is proven by its tests, with the choice said."""
    value, source = cell.proof_setting()
    app_type = str(cell.info.get("app_type") or "")
    # A fallback to tests (the app did not start with the recipe in force) lasts for one verification run only: every start
    # tries to run the app again, and a recipe that works overrides it at once (save-run).
    if value == "tests":
        return {"proof": "tests", "source": source,
                "why": f"{source} is 'tests' in .factory/config.json, so the builder's tests and their results are the proof, and no app is started."}
    tools = LOCAL_RUN_TOOLS.get(app_type)
    if tools and cell.run_recipe_raw() is None and not any(WHICH(tool) for tool in tools):
        said = (f"This {app_type} app cannot run here: none of {', '.join(tools)} is installed, and the project's settings have no verify.run. "
                "MACH proves this ticket by its tests instead.")
        return {"proof": "tests", "source": "cannot-run-here", "why": said, "said": said}
    return {"proof": "drive", "source": source,
            "why": "Driving the running app is how MACH proves a change" + (" (verify.proof)." if source != "default" else ", unless the project sets verify.proof.")}


def reused_suite(cell: Cell, command: str, head: str) -> Optional[Dict[str, Any]]:
    """The build station's finish ran the whole suite on exactly this commit and recorded it passing: reuse that run and say so."""
    tests = cell.build.get("tests") or {}
    if not (tests.get("passed") is True and tests.get("ran_on") == head and tests.get("command") == command
            and tests.get("scope", "whole suite") == "whole suite"):
        return None
    saved = cell.root / str(tests.get("log")) if isinstance(tests.get("log"), str) and "/" not in tests["log"] else None
    output = saved.read_text(encoding="utf-8", errors="replace") if saved is not None and saved.is_file() else ""
    if not output.strip():
        return None  # the finish itself reused an earlier run and kept no output: run the suite, so test-suite.log holds real output
    at = cell.build.get("finished_at") or "its finish"
    note = (f"Not run again: the build station's finish ran the whole suite on exactly this commit ({head[:12]}) at {at}, and it passed. "
            "MACH reuses that run.")
    (cell.evidence / "test-suite.log").write_text(
        f"$ {command}\n(in {cell.work})\n\n{note}\n\n" + (f"--- the build's output ---\n{output.rstrip()}\n\n" if output.strip() else "")
        + f"exit code: 0\nseconds: {tests.get('seconds')} (at the build's finish)\n", encoding="utf-8")
    return {"command": command, "exit_code": 0, "passed": True, "seconds": 0.0, "log": "test-suite.log", "has_output": bool(output.strip()),
            "reused": {"from": "build finish", "ran_on": head, "at": at, "seconds": tests.get("seconds")}, "note": note}


def test_files(cell: Cell) -> List[str]:
    """The cell's test files: the ones the build wrote first, then every tracked file that looks like a test."""
    listed = [name for name in cell.build.get("test_files") or [] if isinstance(name, str)]
    tracked = [name for name in git(cell.work, "ls-files").stdout.splitlines() if TEST_NAME_RE.search(name)]
    seen: List[str] = []
    for name in listed + sorted(tracked):
        if name not in seen and (cell.work / name).is_file():
            seen.append(name)
    return seen


def naming_tests(cell: Cell, ids: Sequence[str], files: Sequence[str]) -> Dict[str, List[Dict[str, Any]]]:
    """For each ID, the test files that write it exactly as the spec does, with the lines around each mention."""
    found: Dict[str, List[Dict[str, Any]]] = {identifier: [] for identifier in ids}
    patterns = {identifier: re.compile(rf"(?<![A-Za-z0-9]){re.escape(identifier)}(?![A-Za-z0-9])") for identifier in ids}
    for name in files:
        try:
            lines = (cell.work / name).read_text(encoding="utf-8", errors="replace").splitlines()
        except OSError:
            continue
        for identifier, pattern in patterns.items():
            hits = [index for index, line in enumerate(lines) if pattern.search(line)]
            if not hits:
                continue
            shown: List[int] = []
            for hit in hits:
                shown += [index for index in range(max(0, hit - 2), min(len(lines), hit + 25)) if index not in shown]
            excerpt = [f"{index + 1:5d}  {lines[index]}" for index in sorted(shown)[:120]]
            found[identifier].append({"file": name, "lines": [hit + 1 for hit in hits], "excerpt": excerpt})
    return found


def run_named_tests(cell: Cell, files: Sequence[str], suite: Dict[str, Any]) -> Dict[str, Any]:
    """One run of the tests that name the checks: only those files where the build found a trusted way, else the whole suite
    (this run's own output, or the build's, when the suite was reused with it). Saved as evidence/tests-run.log."""
    template = cell.build.get("test_file_command")
    configured = any(isinstance((cell.section(section).get("commands") or {}).get("test_file"), str) for section in ("build", "audit")
                     if isinstance(cell.section(section).get("commands"), dict))
    log = cell.evidence / TESTS_RUN
    if isinstance(template, str) and "{files}" in template and files and (configured or all(name.endswith(".py") for name in files)):
        verbose = re.sub(r"(-m unittest)(?=\s)", r"\1 -v", template, count=1) if "-m unittest" in template and " -v" not in template else \
            re.sub(r"((?:^|\s)\S*pytest)(?=\s)", r"\1 -v", template, count=1) if "pytest" in template and " -v" not in template else template
        result = run_logged(cell, verbose.replace("{files}", " ".join(shlex.quote(name) for name in files)), log)
        return {**result, "scope": "the tests that name these checks"}
    if suite.get("has_output", True) and (cell.evidence / suite["log"]).is_file():
        shutil.copyfile(str(cell.evidence / suite["log"]), str(log))
        return {**{key: suite[key] for key in ("command", "exit_code", "passed", "seconds")}, "log": TESTS_RUN, "scope": "whole suite",
                **({"reused": suite["reused"]} if suite.get("reused") else {})}
    command = test_command(cell) or suite["command"]
    return {**run_logged(cell, command, log), "scope": "whole suite"}


def spec_lines(target: Dict[str, Any]) -> List[str]:
    if target["kind"] == "scenario":
        return [f"  {step.get('keyword')} {step.get('text')}" for step in target.get("steps") or [] if isinstance(step, dict)]
    if target["kind"] == "matrix rule":
        conditions = "; ".join(f"{name}: {' or '.join(values) if isinstance(values, list) else values}"
                               for name, values in (target.get("conditions") or {}).items())
        return [f"  When: {conditions}", f"  Expected outcome: {target.get('expected_outcome')}", f"  Side effects: {target.get('side_effects')}"]
    if target["kind"] == "holdout":
        return [f"  The check a person wrote in {target.get('file')}: read it there."]
    return []


def prepare_test_evidence(cell: Cell, targets: Sequence[Dict[str, Any]], suite: Dict[str, Any]) -> Dict[str, Any]:
    """For every check proven by tests: find the tests that name it, run them once, and write evidence/checks/<ID>/tests.log
    with what the spec says, those tests and their run. The verifier audits each one and records it."""
    chosen = [target for target in targets if target["proof"] == "tests" and target["id"] not in (cell.results.get("records") or {})]
    if not chosen:
        return {}
    files = test_files(cell)
    named = naming_tests(cell, [target["id"] for target in chosen], files)
    used = sorted({entry["file"] for entries in named.values() for entry in entries})
    run = run_named_tests(cell, used, suite)
    run_text = (cell.evidence / run["log"]).read_text(encoding="utf-8", errors="replace").splitlines() if (cell.evidence / run["log"]).is_file() else []
    results, blocks = test_results(run_text)
    checks: Dict[str, Any] = dict((cell.results.get("tests_proof") or {}).get("checks") or {})
    for target in chosen:
        folder = cell.check_dir(target["id"])
        folder.mkdir(parents=True, exist_ok=True)
        entries = named[target["id"]]
        why = target.get("proof_why") or cell.check_proof_why(target["id"], target["kind"])[1]
        lines = [f"{target['id']} ({target['kind']})" + (f": {target['title']}" if target.get("title") else ""),
                 f"Proven by the builder's tests ({why}).", "", "What the spec says must hold:", *(spec_lines(target) or ["  (see the spec)"]), ""]
        tests: List[Dict[str, Any]] = []
        for entry in entries:
            source = (cell.work / entry["file"]).read_text(encoding="utf-8", errors="replace").splitlines()
            for name in enclosing_tests(source, [n - 1 for n in entry["lines"]]):
                result = results.get((Path(entry["file"]).stem, name)) or results.get(("", name))
                tests.append({"file": entry["file"], "test": name, "result": result or "no result in the run"})
        failed = [item for item in tests if item["result"] in ("FAIL", "ERROR")]
        known = [item for item in tests if item["result"] in ("ok", "FAIL", "ERROR")]
        passed = None if not entries else False if failed else True if known else (run["exit_code"] == 0)
        if entries:
            lines.append(f"Tests that name {target['id']}, with their result in the run:")
            lines += [f"  {item['result']:<8} {item['file']} :: {item['test']}" for item in tests] or ["  (no test function found around the mentions)"]
            for item in failed:
                block = blocks.get(item["test"])
                if block:
                    lines += ["", f"Output of {item['test']}:", *[f"  {line}" for line in block[:40]]]
            for entry in entries:
                lines += ["", f"{entry['file']} (lines {', '.join(str(n) for n in entry['lines'])}):", *entry["excerpt"]]
        else:
            lines += [f"No test names {target['id']}. A pass cannot be recorded for it: record a failed check saying which test is missing."]
        lines += ["", f"The run: $ {run['command']}", f"  {run['scope']}; exit code {run['exit_code']}; {run['seconds']} seconds; "
                  f"the whole output is in evidence/{run['log']}."]
        if run.get("reused"):
            lines.append(f"  {suite.get('note') or 'The build station ran it on this commit.'}")
        (folder / TESTS_LOG).write_text("\n".join(lines) + "\n", encoding="utf-8")
        checks[target["id"]] = {"files": [entry["file"] for entry in entries], "tests": tests, "passed": passed, "why": why}
    return {"run": {key: run.get(key) for key in ("command", "exit_code", "passed", "seconds", "log", "scope")}, "checks": checks}


TEST_DEF_RE = re.compile(r"^(\s*)(?:async\s+)?def\s+(test\w*)")
CLASS_RE = re.compile(r"^(\s*)class\s+\w+")


def enclosing_tests(source: List[str], hits: Sequence[int]) -> List[str]:
    """The test functions a mention of an ID belongs to: the one it is in, every test of the class it is in, or, for a mention
    at the top of the file, every test in the file."""
    names: List[str] = []
    all_tests = [(index, m.group(2)) for index, line in enumerate(source) for m in [TEST_DEF_RE.match(line)] if m]
    for hit in hits:
        found = None
        for index in range(min(hit, len(source) - 1), -1, -1):
            line = source[index]
            test = TEST_DEF_RE.match(line)
            if test:
                found = [test.group(2)]
                break
            klass = CLASS_RE.match(line)
            if klass:
                end = next((i for i in range(index + 1, len(source)) if CLASS_RE.match(source[i]) and len(CLASS_RE.match(source[i]).group(1)) <= len(klass.group(1))),
                           len(source))
                found = [name for i, name in all_tests if index < i < end]
                break
            if line and not line[0].isspace() and index != hit and not line.lstrip().startswith(("#", "@", '"', "'")):
                break  # top-level code between: the mention is at module level
        for name in found if found is not None else [name for _, name in all_tests]:
            if name not in names:
                names.append(name)
    return names


UNITTEST_RE = re.compile(r"^(test\w*) \(([\w.]+)\)")
PYTEST_RE = re.compile(r"^(?:\S*?/)?([\w.-]+?)(?:\.py)?::(?:\w+::)?(test\w*)(?:\[[^\]]*\])?\s+(PASSED|FAILED|ERROR|SKIPPED|XFAIL|XPASS)")
STATUS_MAP = {"ok": "ok", "FAIL": "FAIL", "ERROR": "ERROR", "PASSED": "ok", "FAILED": "FAIL", "XPASS": "ok", "XFAIL": "skipped", "SKIPPED": "skipped"}


def test_results(lines: Sequence[str]) -> Tuple[Dict[Tuple[str, str], str], Dict[str, List[str]]]:
    """Each test's result from a verbose unittest or pytest run, keyed by (file stem, test name) and by ('', name); and each failing
    test's own output block."""
    results: Dict[Tuple[str, str], str] = {}
    pending: Optional[Tuple[str, str]] = None
    for line in lines:
        match = PYTEST_RE.match(line.strip())
        if match:
            status = STATUS_MAP[match.group(3)]
            results[(match.group(1), match.group(2))] = results[("", match.group(2))] = status
            continue
        match = UNITTEST_RE.match(line)
        if match:
            parts = [part for part in match.group(2).split(".") if part.startswith("test") and part != match.group(1)]
            pending = (parts[-1] if parts else "", match.group(1))
        if (pending and " ... " in line) or (pending and line.rstrip() in ("ok", "FAIL", "ERROR")):
            word = line.rsplit(" ... ", 1)[-1].strip().split(" ")[0] if " ... " in line else line.strip()
            status = "skipped" if word.startswith("skipped") else STATUS_MAP.get(word, word)
            results[pending] = results[("", pending[1])] = status
            pending = None
    blocks: Dict[str, List[str]] = {}
    current: Optional[str] = None
    for line in lines:
        head = re.match(r"^(?:FAIL|ERROR): (test\w*)", line) or re.match(r"^_{3,} (?:\w+\.)?(test\w*)(?:\[.*\])? _{3,}$", line)
        if head:
            current = head.group(1)
            blocks[current] = []
            continue
        if current is not None:
            if re.match(r"^(?:={20,}|Ran \d+ tests?|=+ short test summary)", line) or re.match(r"^_{3,} ", line):
                current = None
                continue
            blocks[current].append(line)
    return results, blocks


def check_exit_codes(cell: Cell, targets: Sequence[Dict[str, Any]]) -> List[str]:
    """A command-line slice's exit-codes.json files (one per check folder, or one for the run) must really list what was run,
    for every check that was driven."""
    paths = [cell.evidence / name for name in cell.evidence_files() if Path(name).name == "exit-codes.json"]
    if not paths:
        return []  # its absence is already reported as a missing kind of evidence
    shape = 'exit-codes.json must be a list of {"command": "<what was run>", "exit_code": <number>, "check": "<ID>"} entries.'
    data: List[Any] = []
    for path in paths:
        part = load_json(path)
        if not isinstance(part, list) or not part:
            return [shape]
        data += part
    targets = [target for target in targets if target.get("proof", "drive") == "drive"]
    covered = set()
    for entry in data:
        if not isinstance(entry, dict) or not isinstance(entry.get("command"), str) or not entry["command"].strip() \
                or not isinstance(entry.get("exit_code"), int) or isinstance(entry.get("exit_code"), bool):
            return [shape]
        check = entry.get("check")
        covered.update(str(item) for item in (check if isinstance(check, list) else [check]) if item)
    missing = [target["id"] for target in targets if target["id"] not in covered]
    return [f"exit-codes.json has no command for: {', '.join(missing)}. Every check needs the command that was run and its exit code."] if missing else []


def changed_files(cell: Cell) -> List[str]:
    names = [line[3:].strip().strip('"') for line in git(cell.work, "status", "--porcelain", "--untracked-files=all").stdout.splitlines() if line.strip()]
    return [name for name in names if not is_byproduct(name)]


def screen_check(cell: Cell) -> Optional[Dict[str, Any]]:
    """Really start a browser (or the app type's screen capture) briefly, in the environment this station captures in, and
    return what happened (browser.py). None when it is not tried: another app type, verify.required_evidence set for this app
    type, verify.screen_evidence 'never', or browser.py not installed."""
    app_type = str(cell.info.get("app_type") or "")
    if browser is None or app_type not in FALLBACK_EVIDENCE or cell.override() is not None or cell.screen_setting() == "never":
        return None
    env = command_env.environment(cell.project, cell.work, ["node"])[0] if command_env is not None else None
    return browser.check(app_type, cell.work, env=env, network_re=getattr(command_env, "NETWORK_RE", None), launch=BROWSER_LAUNCH, which=BROWSER_WHICH)


def browser_route(cell: Cell, check: Optional[Dict[str, Any]]) -> Dict[str, Any]:
    """The one way a driver captures the screen in this project (browser.route): the tool that really started here, and that no
    other is used. Read from the screen check, so it is the same for every verifier of this project on this machine."""
    return browser.route(check, cell.work) if browser is not None else {"tool": None, "use": None, "not": None}


def capture_instead(cell: Cell) -> str:
    """What the verifier captures when the slice is verified without a screen."""
    kinds = "; ".join(f"{item['kind']} ({', '.join(item['match'])})" for item in cell.required_evidence())
    return (f"{cell.evidence_mode()['why']} Do not try to start a browser or capture the screen again. Capture instead, from outside, in this run: "
            f"{kinds}. Drive the running app with each check's driver through 'capture' (mv.http saves each request and response, and "
            "the page's HTML; or the framework's own test client) and save what it shows as text. At least one such file is required. "
            "Every scenario is still proven and recorded, exactly as with screenshots.")


def require_stop(cell: Cell, check: Dict[str, Any]) -> str:
    return (f"No screenshot can be captured here: {check.get('words')} (the tool said: \"{check.get('why')}\"). verify.screen_evidence is "
            "'require' in .factory/config.json, so this change is not verified without screenshots. Nothing in the code can fix this, so the "
            "ticket is not sent back to the builder: it waits for a person. Either run verification where a browser can start, or set "
            "verify.screen_evidence to 'prefer' and MACH verifies it from logs and saved pages.")


def cmd_browser_check(cell: Cell, args: argparse.Namespace) -> int:
    """Check again, during a run, whether a screen can be captured here, and record the answer in the results."""
    cell.require_started()
    check = screen_check(cell)
    if check is None:
        mode = cell.evidence_mode()
        print(json.dumps({"status": "NOT_TRIED", "app_type": cell.info.get("app_type"),
                          "why": mode["why"] if mode else "This app type is verified without a screen; nothing to check.",
                          "required_evidence": [item["kind"] + " (" + ", ".join(item["match"]) + ")" for item in cell.required_evidence()]}, indent=2))
        return 0
    cell.results["browser_check"] = check
    cell.save()
    if not check["can_capture"] and cell.screen_setting() == "require":
        raise VerifyError(require_stop(cell, check), code="no-screen-capture")
    headless = cell.headless()
    print(json.dumps({"status": "CAN_CAPTURE" if check["can_capture"] else "NO_SCREEN", "browser_check": check,
                      "browser_route": browser_route(cell, check), "evidence_mode": "headless" if headless else "screen",
                      "required_evidence": [item["kind"] + " (" + ", ".join(item["match"]) + ")" for item in cell.required_evidence()],
                      **({"capture_instead": capture_instead(cell)} if headless else {}),
                      "next": capture_instead(cell) if headless else "Capture the screenshots and the recording, then record each check."}, indent=2, ensure_ascii=False))
    return 0


def cmd_start(cell: Cell, args: argparse.Namespace) -> int:
    stage = cell.info.get("stage")
    if stage not in ("built", "verified"):
        raise VerifyError(f"The ticket's stage is '{stage}'. Only a built ticket can be verified; the build station must finish first.", code="wrong-stage")
    if not cell.build or cell.build.get("status") != "BUILT":
        raise VerifyError("build-report.json is missing from the ticket's folder, so there is nothing certified as built to verify.", code="not-built")
    head = cell.head()
    if cell.build.get("head") != head:
        raise VerifyError("The ticket's code changed after the build finished. Finish the build again before verifying.", code="code-changed")
    dirty = changed_files(cell)
    if dirty:
        raise VerifyError(f"The ticket's checkout has uncommitted changes ({', '.join(dirty[:5])}). Verification runs exactly what was built.", code="uncommitted-changes")
    app_type = cell.info.get("app_type")
    if app_type not in REQUIRED_EVIDENCE:
        raise VerifyError(f"The ticket has no usable app type ('{app_type}'). The plan sets it; regroom the ticket.")
    command = test_command(cell)
    if not command:
        raise VerifyError("No test command is recorded for this ticket.")
    proof = decide_proof(cell)
    cell.results = {"proof": proof}  # how each check is proven decides what is driven, and whether a screen is wanted
    check = screen_check(cell) if cell.driven() else None  # None unless a screen is wanted and may be tried
    if check is not None and not check["can_capture"] and cell.screen_setting() == "require":
        raise VerifyError(require_stop(cell, check), code="no-screen-capture")

    cell.evidence.mkdir(exist_ok=True)
    stale = [p for p in cell.evidence.iterdir() if not p.name.startswith("previous-")]
    archive = None
    if stale:
        archive = cell.evidence / f"previous-{len(list(cell.evidence.glob('previous-*'))) + 1}"
        archive.mkdir()
        for path in stale:
            path.rename(archive / path.name)
    (cell.root / RECORDS_FILE).unlink(missing_ok=True)  # an input already applied to an earlier run's results
    started = time.time()
    suite = reused_suite(cell, command, head) or {**run_logged(cell, command, cell.evidence / "test-suite.log"), "has_output": True}
    contracts = check_contracts(cell)
    near = choose_neighbours(cell)
    cell.results = {"proof": proof, **({"neighbours": near} if near.get("chosen") else {})}
    targets = cell.targets()
    tools = [name for name in TOOLS if shutil.which(name)]
    if (cell.work / "node_modules" / ".bin" / "playwright").exists() and "playwright" not in tools:
        tools.append("playwright (project-local)")
    recipe, recipe_problem = cell.run_recipe()
    cell.results = {
        "ticket_id": cell.ticket_id, "slice_id": cell.info.get("slice_id"), "app_type": app_type, "head": head, "tools_available": tools,
        "review_loop": cell.build.get("review_loop", 0), "started_at": now(), "started_epoch": started,
        "suite": suite, "contracts": contracts, "records": {}, "proof": proof, "tries": {}, "unproven": {}, "max_tries": cell.max_tries(),
        **({"run_recipe": recipe} if recipe else {}),
        **({"neighbours": near} if near.get("chosen") else {}),
        **({"browser_check": check} if check is not None else {}),
    }
    tests_proof = prepare_test_evidence(cell, targets, suite)
    if tests_proof:
        cell.results["tests_proof"] = tests_proof
    mode = cell.evidence_mode()
    if mode:
        cell.results["evidence_mode"] = mode
    mocks = prepare_mocks(cell, app_type)  # M14 C: {} for a slice without mocks, and then nothing below changes
    if mocks:
        cell.results.update(mocks=mocks, mock_records={})
    cell.save()
    telemetry(cell.root, "gate.evaluated", "verify", lambda: {"gate": "verify.start", "outcome": "pass", "reason_code": None, "overridden_by_reason": False})
    telemetry(cell.root, "station.entered", "verify", lambda: {
        "stage": stage, "head": lifecycle.short(head), "items": len(targets), "suite_passed": bool(suite["passed"]), "contracts_valid": bool(contracts["valid"]),
        "previous_evidence": f"evidence/{archive.name}" if archive else None})
    points_path, points = entry_points(cell)
    in_force = recipe_in_force(cell)
    detail = {
        "status": "STARTED", "ticket_id": cell.ticket_id, "app_type": app_type, "workdir": str(cell.work), "evidence_dir": str(cell.evidence),
        "entry_points": ({"file": str(points_path), "text": points} if points else
                         {"file": None, "said": "The builder left no entry points note. Find what the app answers with mv.discover() (for web: "
                                                "the root page and the same-origin links on it) instead of guessing routes."}),
        "run_recipe": in_force,
        "suite": suite, "contracts": contracts,
        "required_evidence": [item["kind"] + " (" + ", ".join(item["match"]) + ")" for item in cell.required_evidence()],
        **({"evidence_mode": mode["mode"], "evidence_mode_why": mode["why"]} if mode else {}),
        **({"browser_check": check, "browser_route": browser_route(cell, check)} if check is not None else {}),
        **({"capture_instead": capture_instead(cell)} if mode and mode["mode"] == "headless" else {}),
        "tools_available": tools,
        "builder_notes": {"deviations": cell.build.get("deviations", []), "tests_passing_on_first_run": cell.build.get("tests_passing_on_first_run", [])},
        "prove": targets,
        **({"compare_with_mocks": [{"id": key, **value, "file": f"evidence/{value['file']}",
                                    "compare": "Capture the built screen for this mock's scenario in this run, look at the two side by side, then record "
                                               f"'verify.py compare {cell.ticket_id} {key} --result matches|differs|cannot-compare --capture <picture> --note ...', "
                                               "with each difference in plain words (--difference) when it differs."} for key, value in mocks.items()]} if mocks else {}),
        **({"neighbours": {key: near[key] for key in ("commit", "branch", "epic_id", "limit")}} if near.get("chosen") else
           {"neighbours_note": near.get("note")}),
        **({"neighbours_setting": near["setting_note"]} if near.get("setting_note") else {}),
        **({"caches": command_env.notices(cell.project)} if command_env is not None and command_env.notices(cell.project) else {}),
        "records_file": str(cell.root / RECORDS_FILE),
        "proof": {"proof": proof["proof"], "why": proof["why"], **({"said": proof["said"]} if proof.get("said") else {})},
        **({"proven_by_tests": tests_proof} if tests_proof else {}),
        **({"app": app_guidance(cell, recipe, recipe_problem)} if cell.driven() and app_type in NEEDS_RUN else {}),
        **({"driver_tools": driver_tools(cell)} if cell.driven() else {}),
        "max_tries": cell.max_tries(),
        "next": next_step(cell, mode, check),
    }
    (cell.root / START_DETAIL).write_text(json.dumps(detail, indent=2, ensure_ascii=False) + "\n", encoding="utf-8")
    print(start_summary(cell, detail, targets, suite, in_force, points_path if points else None))
    return 0


START_DETAIL = "verify-start.json"  # in the cell folder: everything start found, for the verifier to read as it needs


def start_summary(cell: Cell, detail: Dict[str, Any], targets: Sequence[Dict[str, Any]], suite: Dict[str, Any], in_force: Dict[str, Any],
                  points: Optional[Path]) -> str:
    """What start prints: a short plain summary. Everything else is in verify-start.json, which it names."""
    proof = detail["proof"]
    lines = [f"Verification of {cell.ticket_id} started ({cell.results.get('app_type')}, commit {str(cell.results.get('head'))[:12]}).",
             f"Proof: {proof['proof']}. {proof.get('said') or proof['why']}",
             f"Suite: {'passed' if suite['passed'] else 'FAILED'}" + (" (the build's run on this commit, reused)" if suite.get("reused") else "")
             + f"; contracts {'well formed' if detail['contracts']['valid'] else 'NOT well formed'}.",
             "", "Checks to prove:"]
    for target in targets:
        title = f" {target['title']}" if target.get("title") else ""
        lines.append(f"  {target['id']:<12} {target['proof']:<6} {target['proof_why']}.{title[:70]}")
    lines += ["", in_force["said"]]
    if cell.driven() and "app" in detail and not detail["app"].get("recipe"):
        lines.append(detail["app"]["said"])
    lines.append(f"Entry points: {points}" if points else f"Entry points: none from the builder. {detail['entry_points']['said']}")
    if detail.get("required_evidence"):
        lines.append(f"Required evidence: {'; '.join(detail['required_evidence'])}.")
    if detail.get("capture_instead"):
        lines.append(detail["capture_instead"])
    elif (detail.get("browser_route") or {}).get("tool"):
        lines.append(f"Browser route: {detail['browser_route']['use']} {detail['browser_route']['not']}")
    lines += [f"Records file: {detail['records_file']}", f"Everything else (steps, conditions, tools, kit, notes): {cell.root / START_DETAIL}",
              "", f"Next: {detail['next']}"]
    return "\n".join(lines)


def kit_listing(cell: Cell) -> Dict[str, Any]:
    kit = cell.project / KIT_DIR
    files = sorted(p.relative_to(kit).as_posix() for p in kit.rglob("*") if p.is_file() and not p.name.startswith(".")) if kit.is_dir() else []
    return {"dir": str(kit), "files": files}


def driver_tools(cell: Cell) -> Dict[str, Any]:
    """What a driver starts from: MACH's helper module and the project's verify kit, both already importable."""
    kit = kit_listing(cell)
    return {"helper": str(HELPER), "import": "import mach_verify as mv",
            "functions": ["mv.http(method, path, json_body=..., name=...)", "mv.run([command, ...], input=...)", "mv.screenshot(path, name, selector=...)",
                          "mv.wait_for(condition, what)", "mv.expect(condition, what)", "mv.note(text)", "mv.save(name, content)", "mv.base_url()"],
            "kit": kit, "kit_note": ("Start from these files: they are importable as modules in every driver. Add what works for later tickets with "
                                     f"'verify.py kit {cell.ticket_id} --add <file in evidence> --as <name>'." if kit["files"] else
                                     f"The project's verify kit is empty. When you write shared setup that works (seeding, a faked service, signing in), "
                                     f"add it with 'verify.py kit {cell.ticket_id} --add <file in evidence> --as <name>' so later tickets start from it.")}


def app_guidance(cell: Cell, recipe: Optional[Dict[str, Any]], problem: Optional[str]) -> Dict[str, Any]:
    if recipe:
        return {"recipe": recipe, "said": app_run.describe(recipe) + " Your drivers do not start or stop it: they get its address as "
                "MACH_BASE_URL and --base-url (mv.base_url())."}
    return {"recipe": None, **({"problem": problem} if problem else {}),
            "said": ("The project's settings have no usable verify.run, so MACH does not yet know how to run this app. " + (problem + " " if problem else "")
                     + "Work it out once from the project's own documentation (its README, package.json scripts, compose file or Makefile), then try it "
                     f"with 'verify.py save-run {cell.ticket_id} --start \"<command>\" --ready <address, port or a line it prints>'. MACH starts it, "
                     "waits, stops it, and keeps the recipe that works in .factory/config.json, so no later ticket has to find it again.")}


def next_step(cell: Cell, mode: Optional[Dict[str, Any]], check: Optional[Dict[str, Any]]) -> str:
    if not cell.driven():
        return ("Nothing is driven: every check is proven by the builder's tests. For each check, read evidence/checks/<ID>/tests.log and the tests "
                "it names, then record it (the check's folder is its evidence): pass only if the tests really exercise every Then line; a weak or "
                "missing test is a failed check with a note saying what is missing.")
    words = ("For each check to drive, write a few lines in evidence/checks/<ID>/driver.py with the helper module (start from the entry "
             "points), run "
             f"'verify.py capture {cell.ticket_id} <ID>' (or several IDs, or 'all'), read its folder, and record it. For each check proven by "
             "tests, read evidence/checks/<ID>/tests.log and record it. Record all at once with 'record --from' and the records_file.")
    if mode and mode["mode"] == "headless":
        return words + " This run is verified without a screen: see capture_instead."
    if check is not None:
        return words + f" If the browser stops starting during the run, run 'verify.py browser-check {cell.ticket_id}' once; MACH then says what to capture instead."
    return words


def choose_neighbours(cell: Cell) -> Dict[str, Any]:
    """M15: the shipped scenarios to prove again, chosen by rule (neighbours.py). Never raises; without the helper, none."""
    if neighbours is None:
        return {"chosen": [], "note": "No neighbouring shipped scenarios: the verify station's neighbours.py is not installed."}
    if cell.tests_only():
        return {"chosen": [], "note": "No neighbouring shipped scenarios: this ticket is proven by its tests, so nothing is driven."}
    risk = cell.info.get("risk")
    section = cell.section("verify")
    # Before 0.29.0 every installed project's settings carried "neighbours": 2 from MACH's template, and MACH never rewrites a
    # project's settings. So 2, the template's old value, reads as not set (High risk only); any other number, or
    # "neighbours_every_risk": true beside it, is the project's own choice and applies at every risk.
    chosen = "neighbours" in section and (section.get("neighbours") != OLD_TEMPLATE_NEIGHBOURS or section.get("neighbours_every_risk") is True)
    if not chosen and risk != "High":
        return {"chosen": [], "note": "No neighbouring shipped scenarios: they are driven again only for a High-risk change unless the project sets "
                                      f"verify.neighbours, and this change is {risk + ' risk' if isinstance(risk, str) and risk else 'not marked High risk'}."}
    try:
        spec_text = (cell.root / "spec.md").read_text(encoding="utf-8-sig")
    except OSError:
        spec_text = ""
    return neighbours.find(cell.project, cell.info, spec_text, cell.config)


def neighbour_summary(cell: Cell, records: Dict[str, Any]) -> Dict[str, Any]:
    """M15: which shipped scenarios were proven again, why each was chosen, at which commit, and how each came out."""
    near = cell.results.get("neighbours") or {}
    if not near.get("chosen"):
        return {}
    checks = [{**{key: item.get(key) for key in ("id", "slice_id", "epic_id", "scenario", "title", "why")},
               "result": (records.get(item["id"]) or {}).get("result")} for item in near["chosen"]]
    return {"neighbours": {"commit": near.get("commit"), "branch": near.get("branch"), "epic_id": near.get("epic_id"), "limit": near.get("limit"),
                           "checks": checks, "skipped": near.get("skipped") or []},
            "neighbour_failures": [item["slice_id"] for item in checks if item["result"] == "fail"]}


def evidence_path(cell: Cell, name: str, what: str) -> Path:
    """A path named relative to the evidence folder, refused if it leaves it."""
    if not isinstance(name, str) or not name.strip() or Path(name).is_absolute():
        raise VerifyError(f"{what} must be named relative to the evidence folder ({cell.evidence}), such as 'consumer-run.log'.", code="outside-evidence")
    path = (cell.evidence / name).resolve()
    if cell.evidence.resolve() not in path.parents:
        raise VerifyError(f"'{name}' is outside the evidence folder. Save evidence under {cell.evidence} and name it relative to that folder.", code="outside-evidence")
    return path


def not_seen(cell: Cell, target_id: str) -> List[str]:
    """The lines where the check's driver noted that what the spec says was NOT seen (mv.expect), in its latest capture."""
    path = cell.check_dir(target_id) / "observed.txt"
    try:
        return [line.strip() for line in path.read_text(encoding="utf-8", errors="replace").splitlines() if "NOT seen:" in line]
    except OSError:
        return []


def pass_problem(cell: Cell, target_id: str, proof: str) -> Optional[str]:
    """Why MACH's own output says this check did not hold, so it cannot be recorded as a pass. None when nothing says so."""
    unproven = (cell.results.get("unproven") or {}).get(target_id)
    if unproven:
        return (f"{target_id} is marked unproven after {unproven.get('tries')} tries: MACH never saw it hold, so it cannot be recorded as a pass. "
                "Carry on with the other checks; finish says what happens to it.")
    if proof == "tests":
        info = ((cell.results.get("tests_proof") or {}).get("checks") or {}).get(target_id) or {}
        if not info.get("files"):
            return (f"No test names {target_id}, so the builder's tests do not prove it. Record a failed check saying which test is missing "
                    f"(evidence/{CHECKS_DIR}/{target_id}/{TESTS_LOG}).")
        if info.get("passed") is not True:
            return (f"A test that names {target_id} did not pass in the run, or the run failed (evidence/{CHECKS_DIR}/{target_id}/{TESTS_LOG}). "
                    "Record a failed check with what the run shows.")
        return None
    tries = (cell.results.get("tries") or {}).get(target_id) or []
    if tries and tries[-1].get("exit_code") != 0:
        return (f"The latest capture of {target_id} ended with exit code {tries[-1].get('exit_code')}: its driver did not finish. Fix the driver "
                "and capture it again, or record what you saw as a failure.")
    seen = not_seen(cell, target_id)
    if seen:
        return f"The driver for {target_id} noted that the spec was not met: {seen[0]}. Record it as a failure with that evidence."
    return None


def checked_record(cell: Cell, known: Dict[str, Dict[str, Any]], target: Any, result: Any, evidence: Any, note: Any) -> Dict[str, Any]:
    """One check, with every condition a record must meet. Raises VerifyError; changes nothing."""
    if target not in known:
        raise VerifyError(f"{target} is not something this verification must prove. Expected one of: {', '.join(known)}.", code="unknown-item")
    if result not in ("pass", "fail"):
        raise VerifyError(f"{target}: the result must be 'pass' or 'fail'.")
    if result == "pass" and known[target].get("kind") != "design mock":
        problem = pass_problem(cell, str(target), str(known[target].get("proof") or "drive"))
        if problem:
            raise VerifyError(f"{target} cannot be recorded as a pass: {problem}", code="pass-contradicted")
    note = " ".join(note.split()) if isinstance(note, str) else ""
    if len(note) < 20:
        raise VerifyError("The note must say what you did and what you observed, in a sentence; for a failure, what was expected and what happened instead.")
    names = [evidence] if isinstance(evidence, str) else evidence
    if names is None:
        names = check_folder_files(cell, str(target)) or names  # a check's own folder is its evidence unless other files are named
    if not isinstance(names, list) or not names or not all(isinstance(name, str) for name in names):
        raise VerifyError(f"{target}: name at least one evidence file, relative to the evidence folder (or capture it into "
                          f"evidence/{CHECKS_DIR}/{target}/, which then serves as its evidence).")
    files = []
    for name in names:
        path = evidence_path(cell, name, "Evidence")
        if not path.is_file() or path.stat().st_size == 0:
            raise VerifyError(f"Evidence file '{name}' does not exist or is empty.")
        if path.stat().st_mtime < cell.results["started_epoch"] - 1:
            raise VerifyError(f"Evidence file '{name}' is older than this verification run. Capture it again; old evidence proves nothing about this build.", code="stale-evidence")
        relative = path.relative_to(cell.evidence.resolve()).as_posix()
        if relative == "test-suite.log":
            raise VerifyError("The builder's own test run is not evidence for a check. Exercise the behavior yourself and capture that.", code="builder-evidence")
        if relative in AUTO_FILES:
            raise VerifyError(f"'{relative}' is written by the verify station itself and cannot stand as your evidence.", code="station-file-as-evidence")
        if cell.results.get("mocks") and relative.split("/")[0] == MOCKS_DIR:  # M14 C
            raise VerifyError(f"'{relative}' is the product manager's approved design mock, not evidence of this build. Capture the built screen yourself.",
                              code="mock-as-evidence")
        files.append({"file": relative, "sha256": sha(path), "bytes": path.stat().st_size})
    return {"id": target, "kind": known[target]["kind"], "result": result, "note": note, "evidence": files}


def check_folder_files(cell: Cell, target_id: str) -> List[str]:
    """Every file in evidence/checks/<ID>/, relative to the evidence folder: that check's own evidence."""
    folder = cell.check_dir(target_id)
    if not folder.is_dir():
        return []
    return sorted(p.relative_to(cell.evidence).as_posix() for p in folder.rglob("*") if p.is_file() and not p.name.startswith("."))


def records_from(cell: Cell, source: Path) -> List[Any]:
    """The checks listed in a records file the verifier wrote with its file tools (no heredoc or chained commands)."""
    path = source if source.is_absolute() else Path.cwd() / source
    if not path.is_file() and not source.is_absolute() and (cell.root / source).is_file():
        path = cell.root / source
    resolved = path.resolve()
    if resolved == cell.evidence.resolve() or cell.evidence.resolve() in resolved.parents:
        raise VerifyError(f"The records file must not be in the evidence folder, where it would count as evidence. Write it to {cell.root / RECORDS_FILE}.",
                          code="records-in-evidence")
    data = load_json(path)
    if data is None:
        raise VerifyError(f"{source} is missing or is not valid JSON.", code="records-unreadable")
    if not isinstance(data, list) or not data or not all(isinstance(item, dict) for item in data):
        raise VerifyError('The records file must be a JSON list of {"id": "AC-01", "result": "pass" or "fail", "evidence": ["<file in the evidence folder>"], '
                          '"note": "<what you did and what you observed>"} objects.', code="records-invalid")
    ids = [item.get("id") for item in data]
    repeated = sorted({str(item) for item in ids if ids.count(item) > 1})
    if repeated:
        raise VerifyError(f"The records file lists {', '.join(repeated)} more than once.", code="records-invalid")
    return data


def cmd_record(cell: Cell, args: argparse.Namespace) -> int:
    cell.require_started()
    known = {target["id"]: target for target in cell.targets()}
    if args.records_from is not None:
        if args.target or args.result or args.evidence or args.note:
            raise VerifyError("Give either --from with a records file, or one check (ID, --result, --evidence, --note), not both.")
        items = records_from(cell, args.records_from)
        # Every check is validated before any is recorded: a file with one bad entry records nothing.
        records = [checked_record(cell, known, item.get("id"), item.get("result"), item.get("evidence"), item.get("note")) for item in items]
    else:
        has_folder = bool(args.target in known and check_folder_files(cell, args.target))  # a check's own folder is its evidence
        missing = [flag for flag, value in (("an item ID", args.target), ("--result", args.result), ("--evidence", args.evidence or has_folder),
                                            ("--note", args.note)) if not value]
        if missing:
            raise VerifyError(f"record needs {', '.join(missing)} (or --from with a records file).")
        records = [checked_record(cell, known, args.target, args.result, args.evidence, args.note)]
    for record in records:
        cell.results["records"][record["id"]] = {"kind": record["kind"], "result": record["result"], "note": record["note"], "evidence": record["evidence"], "at": now()}
    cell.save()
    for record in records:
        telemetry(cell.root, "verify.check_recorded", "verify", lambda record=record: {
            "item": record["id"], "kind": record["kind"], "result": record["result"],
            "evidence": [{"path": f"evidence/{entry['file']}", "sha256": entry["sha256"]} for entry in record["evidence"]]})
    remaining = [target for target in known if target not in cell.results["records"]]
    if len(records) == 1:
        print(json.dumps({"status": "RECORDED", "id": records[0]["id"], "result": records[0]["result"], "remaining": remaining or "none; run finish"}, indent=2))
    else:
        print(json.dumps({"status": "RECORDED", "ids": [record["id"] for record in records], "results": {record["id"]: record["result"] for record in records},
                          "remaining": remaining or "none; run finish"}, indent=2))
    return 0


def driver_env(cell: Cell, check_id: Optional[str] = None, base_url: Optional[str] = None) -> Dict[str, str]:
    """The environment a driver runs in: the project's command environment, the cell's checkout, MACH's helper module and
    the project's verify kit on the import path, and, when MACH started the app, its base address."""
    env, _ = command_env_module().environment(cell.project, cell.work, [])  # the same rule as the suite's run (command_env.py)
    kit = cell.project / KIT_DIR
    # MACH's helper and the kit come first, so nothing in the build's checkout can stand in for them (shadowing() refuses a
    # checkout that tries); the checkout follows, so a driver imports the built code as a consumer would.
    paths = [str(HELPER.parent), *([str(kit)] if kit.is_dir() else []), str(cell.work), *([env["PYTHONPATH"]] if env.get("PYTHONPATH") else [])]
    env.update({"MACH_VERIFY_WORKDIR": str(cell.work), "MACH_VERIFY_EVIDENCE": str(cell.evidence), "PYTHONPATH": os.pathsep.join(paths)})
    if kit.is_dir():
        env["MACH_VERIFY_KIT"] = str(kit)
    if check_id:
        env.update({"MACH_VERIFY_CHECK": check_id, "MACH_VERIFY_CHECK_DIR": str(cell.check_dir(check_id))})
    if base_url:
        env["MACH_BASE_URL"] = base_url
    return env


def stopped_by_signal(signum: int, frame: Any) -> None:
    raise SystemExit(143)  # the finally blocks then end the driver's group and stop the app


def end_group(process: subprocess.Popen) -> None:
    """End a driver's whole process group: what it started too. Quiet when it is already gone."""
    for sig in (signal.SIGTERM, signal.SIGKILL):
        try:
            os.killpg(process.pid, sig)
        except OSError:
            return
        try:
            process.wait(timeout=3)
        except subprocess.TimeoutExpired:
            continue
        if sig == signal.SIGTERM:
            try:  # the leader is gone; a child it left in the group may not be
                os.killpg(process.pid, signal.SIGKILL)
            except OSError:
                pass
            return


def run_driver(argv: List[str], cwd: Path, env: Dict[str, str], timeout: int, stdin: Optional[Path] = None) -> Tuple[int, str, str, float]:
    """Run one driver in its own process group, and end the whole group when it finishes, at the time limit, and when this
    station is stopped (SIGTERM or Ctrl-C), so nothing a driver started is left running."""
    started = time.monotonic()
    previous = None
    try:
        previous = signal.signal(signal.SIGTERM, stopped_by_signal)
    except ValueError:  # not the main thread
        previous = None
    process = None
    try:
        with (stdin.open("rb") if stdin else open(os.devnull, "rb")) as feed:
            process = subprocess.Popen(argv, cwd=str(cwd), stdin=feed, stdout=subprocess.PIPE, stderr=subprocess.PIPE, env=env, start_new_session=True)
            try:
                out, err = process.communicate(timeout=timeout)
                code = process.returncode
                output, errors = out.decode("utf-8", "replace"), err.decode("utf-8", "replace")
            except subprocess.TimeoutExpired:
                end_group(process)
                out, _ = process.communicate()
                code, output, errors = 124, (out or b"").decode("utf-8", "replace"), f"Still running after {timeout} seconds; stopped."
    finally:
        if process is not None:
            end_group(process)
        if previous is not None:
            try:
                signal.signal(signal.SIGTERM, previous)
            except ValueError:
                pass
    return code, output, errors, round(time.monotonic() - started, 1)


def shadowing(cell: Cell) -> List[str]:
    """Modules at the top of the build's checkout with the name of MACH's helper or of a kit module. A driver puts the checkout on
    its import path, so such a module would be confused with them, one way or the other."""
    found = []
    names = {"mach_verify": "MACH's driver helper"}
    kit = cell.project / KIT_DIR
    if kit.is_dir():
        for path in kit.iterdir():
            if path.suffix == ".py" or (path.is_dir() and (path / "__init__.py").is_file()):
                names.setdefault(path.stem if path.suffix else path.name, f"the verify kit's {path.name}")
    for name, what in sorted(names.items()):
        for candidate in (cell.work / f"{name}.py", cell.work / name / "__init__.py"):
            if candidate.is_file():
                found.append(f"{candidate.relative_to(cell.work).as_posix()} has the name of {what}")
                break
    return found


def refuse_shadowing(cell: Cell) -> None:
    clashes = shadowing(cell)
    if not clashes:
        return
    helper = [item for item in clashes if "MACH's driver helper" in item]
    if helper:
        finding = ("The build's checkout has a module named mach_verify at its top level, the name of MACH's driver helper, so no check can be "
                   "driven safely. The builder renames it.")
        findings = cell.results.setdefault("build_findings", [])
        if finding not in findings:
            findings.append(finding)
            cell.save()
        raise VerifyError(f"Not captured: {'; '.join(clashes)}. This is recorded as a finding against the build, and finish sends it back with it. "
                          "Carry on with the checks proven by tests, then finish.", code="helper-shadowed")
    raise VerifyError(f"Not captured: {'; '.join(clashes)}. Give the kit file another name: verify.py kit {cell.ticket_id} --rename <its name> "
                      "--as <another name>.py, import it by that name, and capture again.", code="kit-shadowed")


def make_app(cell: Cell, recipe: Dict[str, Any]) -> Any:
    env, _ = command_env_module().environment(cell.project, cell.work, [])
    return app_run.App(recipe, cell.work, env, cell.evidence / APP_LOG,
                       environment=lambda argv: command_env_module().environment(cell.project, cell.work, argv))


def cmd_capture(cell: Cell, args: argparse.Namespace) -> int:
    """`capture <ticket> <ID> [<ID>...]` or `capture <ticket> all`: MACH runs the app and each check's own driver.
    `capture <ticket> <driver.py> --out FILE`: one driver from the evidence folder, as before."""
    cell.require_started()
    if not 1 <= args.timeout <= 3600:
        raise VerifyError("--timeout is in seconds, from 1 to 3600.")
    items = list(args.items)
    if len(items) == 1 and (items[0].endswith(".py") or args.out):
        if not args.out:
            raise VerifyError("A driver named by its file needs --out, the transcript to write. To run a check's own driver "
                              f"(evidence/{CHECKS_DIR}/<ID>/{DRIVER}), name the check instead: verify.py capture {cell.ticket_id} <ID>.")
        args.driver = items[0]
        return capture_driver(cell, args)
    if args.out or args.input or args.args:
        raise VerifyError(f"--out, --input and driver arguments are for a driver named by its file. A check's capture runs "
                          f"evidence/{CHECKS_DIR}/<ID>/{DRIVER} and writes evidence/{CHECKS_DIR}/<ID>/{RUN_LOG}.")
    return capture_checks(cell, args, items)


def capture_checks(cell: Cell, args: argparse.Namespace, items: List[str]) -> int:
    known = {target["id"]: target for target in cell.targets()}
    unproven = cell.results.setdefault("unproven", {})
    if cell.tests_only():
        print(json.dumps({"status": "NOT_DRIVEN", "proof": "tests", "why": cell.proof()["why"],
                          "next": f"Nothing is driven for this ticket. Read evidence/{CHECKS_DIR}/<ID>/{TESTS_LOG} for each check, audit the tests it "
                                  "names against the spec, and record each check."}, indent=2, ensure_ascii=False))
        return 0
    if items == ["all"]:
        ids = [key for key in known if (cell.check_dir(key) / DRIVER).is_file()]
        if not ids:
            raise VerifyError(f"No check has a driver yet. Write evidence/{CHECKS_DIR}/<ID>/{DRIVER} for each check to drive, then capture again.",
                              code="no-driver")
    else:
        unknown = [key for key in items if key not in known]
        if unknown:
            raise VerifyError(f"{', '.join(unknown)} is not something this verification must prove. Expected one of: {', '.join(known)}.", code="unknown-item")
        ids = list(dict.fromkeys(items))
    outcomes: List[Dict[str, Any]] = []
    runnable = []
    for key in ids:
        if key in unproven:
            outcomes.append({"id": key, "status": "UNPROVEN", "said": f"{key} is marked unproven after {unproven[key]['tries']} tries. MACH does not "
                             "run it again; carry on with the other checks. finish says what happens to it."})
        elif key in (cell.results.get("not_driven") or {}):
            outcomes.append({"id": key, "status": "PROVEN_BY_TESTS", "said": f"{key} is no longer driven ({cell.results['not_driven'][key]['reason']}). "
                             f"Read evidence/{CHECKS_DIR}/{key}/{TESTS_LOG} and record it."})
        elif not (cell.check_dir(key) / DRIVER).is_file():
            outcomes.append({"id": key, "status": "NO_DRIVER", "said": f"Write evidence/{CHECKS_DIR}/{key}/{DRIVER} first."})
        else:
            runnable.append(key)
    if not runnable and all(item["status"] == "NO_DRIVER" for item in outcomes):
        raise VerifyError(f"No driver for {', '.join(ids)}. Write evidence/{CHECKS_DIR}/<ID>/{DRIVER} with the helper module first.", code="no-driver")
    if runnable:
        refuse_shadowing(cell)
    recipe, problem = cell.run_recipe()
    # A check may carry its own overrides (evidence/checks/<ID>/run.json: env, seed), applied only when it is captured: the app
    # is started again just for it, and nothing is saved to the project's settings.
    groups: List[Tuple[Optional[Dict[str, Any]], List[str]]] = []
    shared = [key for key in runnable if not (cell.check_dir(key) / CHECK_RUN).is_file()]
    if shared:
        groups.append((None, shared))
    for key in runnable:
        if key not in shared:
            groups.append((check_overrides(cell, key, recipe), [key]))
    said_app: List[str] = []
    for overrides, keys in groups:
        used = recipe if overrides is None else overrides
        app = make_app(cell, used) if used and app_run is not None and not args.no_app else None
        if app is None:
            outcomes += [capture_one(cell, key, None, args) for key in keys]
            if cell.results.get("app_type") in NEEDS_RUN and not recipe and not args.no_app:
                said_app.append(app_guidance(cell, None, problem)["said"])
            continue
        with app:
            if not app.ready:
                return app_not_ready(cell, app, keys)
            outcomes += [capture_one(cell, key, app, args) for key in keys]
        said_app.append(f"MACH started the app" + (f" with {keys[0]}'s own overrides" if overrides is not None else "")
                        + f" ({app.seconds} seconds to ready) and stopped it: {', '.join(app.stopped_how)}.")
    said_app = " ".join(dict.fromkeys(said_app)) or None
    cell.save()
    remaining = [key for key in known if key not in cell.results["records"] and key not in unproven]
    print(json.dumps({"status": "CAPTURED" if len(outcomes) > 1 else outcomes[0]["status"], "checks": outcomes,
                      **({"app": said_app} if said_app else {}), "not_recorded_yet": remaining,
                      "next": "Read each check's folder, then record it; a check's folder is its evidence. A driver that failed: fix it and capture that "
                              f"check again (at most {cell.max_tries()} failed tries per check)."}, indent=2, ensure_ascii=False))
    return 0


def check_overrides(cell: Cell, key: str, recipe: Optional[Dict[str, Any]]) -> Dict[str, Any]:
    """The recipe in force with one check's own env and seed (evidence/checks/<ID>/run.json), for that check's capture only."""
    data = load_json(cell.check_dir(key) / CHECK_RUN)
    if not isinstance(data, dict) or set(data) - {"env", "seed"}:
        raise VerifyError(f"evidence/{CHECKS_DIR}/{key}/{CHECK_RUN} must be a JSON object with 'env' (names to plain values) and or 'seed' (a "
                          "command), such as {\"env\": {\"MAIL_URL\": \"http://127.0.0.1:9/\"}}.", code="overrides-invalid")
    if recipe is None:
        raise VerifyError(f"{key} has its own overrides ({CHECK_RUN}), which change how MACH starts the app, but the project has no verify.run yet. "
                          f"Find how the app runs and keep it with 'verify.py save-run {cell.ticket_id} ...', then capture {key} again.",
                          code="overrides-without-recipe")
    env = data.get("env") or {}
    if not isinstance(env, dict) or not all(isinstance(k, str) and isinstance(v, (str, int, float)) for k, v in env.items()):
        raise VerifyError(f"'env' in evidence/{CHECKS_DIR}/{key}/{CHECK_RUN} must map names to plain values.", code="overrides-invalid")
    secret = app_run.secret_names({k: str(v) for k, v in env.items()}) + [k for k, v in env.items() if secret_kinds(str(v))]
    if secret:
        raise VerifyError(f"{', '.join(secret)} in {key}'s {CHECK_RUN} looks like a secret. Evidence holds synthetic values only.", code="secret-in-overrides")
    merged = dict(recipe, env={**(recipe.get("env") or {}), **{k: str(v) for k, v in env.items()}})
    if isinstance(data.get("seed"), str) and data["seed"].strip():
        merged["seed"] = data["seed"].strip()
    return merged


def capture_one(cell: Cell, key: str, app: Any, args: argparse.Namespace) -> Dict[str, Any]:
    """Run one check's driver, against the running app when MACH started one, into that check's own folder."""
    folder = cell.check_dir(key)
    previous = (cell.results.setdefault("captured_files", {}).get(key) or [])
    for name in previous:  # what the last try produced; the driver and the verifier's own files stay
        path = cell.evidence / name
        if path.is_file() and path.name != DRIVER:
            path.unlink()
    before = {p: p.stat().st_mtime for p in folder.rglob("*") if p.is_file()}
    base = app.recipe.get("base_url") if app is not None else None
    argv = [sys.executable, "-B", str(folder / DRIVER), *(["--base-url", base] if base else [])]
    offset = (cell.evidence / APP_LOG).stat().st_size if app is not None and (cell.evidence / APP_LOG).is_file() else 0
    code, output, errors, seconds = run_driver(argv, cell.work, driver_env(cell, key, base), args.timeout)
    shown = " ".join(["python3", "-B", f"evidence/{CHECKS_DIR}/{key}/{DRIVER}", *(["--base-url", base] if base else [])])
    (folder / RUN_LOG).write_text(f"$ {shown}\n(in {cell.work}, at {now()})\n\n--- standard output ---\n{output.rstrip()}\n\n--- standard error ---\n"
                                  f"{errors.rstrip()}\n\nexit code: {code}\nseconds: {seconds}\n", encoding="utf-8")
    if app is not None and (cell.evidence / APP_LOG).is_file():
        with (cell.evidence / APP_LOG).open("rb") as handle:
            handle.seek(offset)
            during = handle.read().decode("utf-8", "replace")
        if during.strip():
            (folder / "app.log").write_text(during, encoding="utf-8")
    produced = sorted(p.relative_to(cell.evidence).as_posix() for p in folder.rglob("*")
                      if p.is_file() and (p not in before or p.stat().st_mtime != before[p] or p.name in (RUN_LOG, "app.log")) and p.name != DRIVER)
    cell.results["captured_files"][key] = produced
    dropped = cell.results["records"].pop(key, None) is not None
    tries = cell.results.setdefault("tries", {}).setdefault(key, [])
    note = " ".join((args.note or "").split())
    tries.append({"at": now(), "exit_code": code, "seconds": seconds, **({"note": note} if note else {})})
    failed = sum(1 for item in tries if item["exit_code"] != 0)
    outcome: Dict[str, Any] = {"id": key, "status": "CAPTURED" if code == 0 else "DRIVER_FAILED", "exit_code": code, "seconds": seconds,
                               "folder": f"evidence/{CHECKS_DIR}/{key}/", "files": produced, "failed_tries": failed}
    if dropped:
        outcome["record_dropped"] = f"The earlier record of {key} was dropped: its evidence was captured again. Record it again."
    if code != 0 and failed >= cell.max_tries():
        outcome.update(at_the_cap(cell, key, app, tries, failed, code))
    elif code != 0:
        outcome["said"] = (f"The driver did not finish its work (exit code {code}); try {failed} of {cell.max_tries()}. Read {RUN_LOG}, fix the driver "
                           "(not the app), and capture again. Give --note to say what you tried.")
    return outcome


def at_the_cap(cell: Cell, key: str, app: Any, tries: List[Dict[str, Any]], failed: int, code: int) -> Dict[str, Any]:
    """A check's driver failed verify.max_tries times. A broken driver never costs the builder a round:
    - the driver's own expectations saw the app contradict the spec (a NOT seen, with the app answering): a failed check, with that
      evidence, back to the builder as any failure;
    - otherwise (the driver crashed or reached no verdict): that one check is proven by its tests instead, marked not driven with the
      reason; when no test names it either, it is unproven, and finish stops the ticket for a person, who carries it on."""
    last_note = next((item["note"] for item in reversed(tries) if item.get("note")), "")
    seen = not_seen(cell, key)
    target = next((t for t in cell.targets() if t["id"] == key), {"kind": "check"})
    answered = app is None or bool(getattr(app, "ready", False))
    if seen and answered:
        files = [{"file": name, "sha256": sha(cell.evidence / name), "bytes": (cell.evidence / name).stat().st_size} for name in check_folder_files(cell, key)]
        cell.results["records"][key] = {"kind": target["kind"], "result": "fail", "at": now(), "by": "MACH", "evidence": files,
                                        "note": f"The driver's own expectations saw the app not do what the spec says ({'; '.join(seen[:3])}). "
                                                f"MACH recorded this after {failed} failed tries." + (f" The verifier's note: {last_note}" if last_note else "")}
        return {"status": "FAILED", "said": f"{key} is recorded as failed: the driver saw the app contradict the spec ({seen[0]}). It goes back to the "
                                            "builder with that evidence. Carry on with the other checks."}
    reason = (f"its driver failed {failed} times without a verdict (last exit code {code})" + (f"; the verifier's note: {last_note}" if last_note else ""))
    cell.results.setdefault("not_driven", {})[key] = {"reason": reason, "at": now(), "last_output": f"{CHECKS_DIR}/{key}/{RUN_LOG}"}
    target = next(t for t in cell.targets() if t["id"] == key)
    prepared = prepare_test_evidence(cell, [target], cell.results["suite"])
    if prepared:
        cell.results["tests_proof"] = {**prepared, "checks": {**((cell.results.get("tests_proof") or {}).get("checks") or {}), **prepared["checks"]}}
    named = ((cell.results.get("tests_proof") or {}).get("checks") or {}).get(key) or {}
    if named.get("files"):
        return {"status": "PROVEN_BY_TESTS", "said": f"{key} is not driven: {reason}. It is proven by the builder's tests instead: read "
                                                     f"evidence/{CHECKS_DIR}/{key}/{TESTS_LOG}, audit them, and record it. Carry on with the other checks."}
    cell.results.setdefault("unproven", {})[key] = {"tries": len(tries), "failed_tries": failed, "exit_code": code, "at": now(),
                                                    "last_output": f"{CHECKS_DIR}/{key}/{RUN_LOG}", "note": last_note, "reason": reason}
    return {"status": "UNPROVEN", "said": f"{key} is not driven ({reason}), and no test names it, so it is unproven. MACH does not run it again. "
                                          "Carry on with the other checks; finish stops the ticket for a person, who carries it on with guidance."}


def app_not_ready(cell: Cell, app: Any, ids: Sequence[str]) -> int:
    """The app did not start with the recipe in force: one try of running it. At verify.max_tries MACH proves this ticket by its
    tests for this verification run; the next start tries the app again."""
    tries = cell.results.setdefault("run_tries", [])
    tries.append({"at": now(), "start": app.recipe["start"], "problem": app.problem, "seconds": app.seconds})
    out: Dict[str, Any] = {"status": "APP_NOT_READY", "problem": app.problem, "app_log": f"evidence/{APP_LOG}", "log_tail": app.tail(),
                           "tries": len(tries), "checks": list(ids)}
    if getattr(app, "needs_stop", None) is not None:
        # The recipe starts the app in the background and has no stop command: MACH never drives what it cannot stop. Not a
        # refusal: this run is proven by the tests, and the recipe is completed with save-run.
        said = fall_to_tests(cell, f"{app.problem} (verify.run in .factory/config.json)")
        out.update(status="PROVEN_BY_TESTS", said=said, recipe_needs_stop=app.needs_stop or None,
                   next=(f"Complete the recipe: verify.py save-run {cell.ticket_id} --start \"{app.recipe['start']}\" --ready <as before> --stop "
                         f"\"{app.needs_stop or '<the command that stops it>'}\". Meanwhile read evidence/{CHECKS_DIR}/<ID>/{TESTS_LOG} for each check "
                         "and record it."))
        cell.save()
        print(json.dumps(out, indent=2, ensure_ascii=False))
        return 0
    if len(tries) >= cell.max_tries():
        said = fall_to_tests(cell, f"The app did not start after {len(tries)} tries ({app.problem}).")
        out.update(status="PROVEN_BY_TESTS", said=said,
                   next=f"Read evidence/{CHECKS_DIR}/<ID>/{TESTS_LOG} for each check not yet recorded, audit the tests it names, and record each check.")
    else:
        out["next"] = (f"Read the app's log. If MACH starts the app the wrong way, find the right way in the project's own documentation and try it with "
                       f"'verify.py save-run {cell.ticket_id} --start \"<command>\" --ready <address, port or line>'; MACH keeps it once it works. "
                       f"Then capture again. Try {len(tries)} of {cell.max_tries()}.")
    cell.save()
    print(json.dumps(out, indent=2, ensure_ascii=False))
    return 0


def fall_to_tests(cell: Cell, why: str) -> str:
    """The app cannot be started here with the recipe in force: prove this verification run by the tests, with the choice said.
    The next start tries the app again, and a recipe that works (save-run) overrides it at once."""
    said = f"{why} MACH proves this verification by the builder's tests instead; the next start tries to run the app again."
    cell.results["proof"] = {"proof": "tests", "source": "fallback", "why": why, "said": said, "at": now()}
    cell.results.pop("evidence_mode", None)
    prepared = prepare_test_evidence(cell, cell.targets(), cell.results["suite"])
    if prepared:
        cell.results["tests_proof"] = prepared
    cell.save()
    return said


def capture_driver(cell: Cell, args: argparse.Namespace) -> int:
    """Run the verifier's own Python driver from the evidence folder and save what it printed as evidence.

    It runs exactly `<this interpreter> -B <driver> <args>`, with the cell's workdir as the current directory
    and on the import path, and writes a transcript (the command, its output, its errors, exit code and time)
    to the named file. It replaces a shell redirect; it runs nothing the tool list did not already allow."""
    driver = evidence_path(cell, args.driver, "The driver")
    if driver.suffix != ".py" or not driver.is_file():
        raise VerifyError(f"'{args.driver}' is not a Python script in the evidence folder. Write the driver there with your file tools first.", code="no-driver")
    out = evidence_path(cell, args.out, "The output file")
    relative = out.relative_to(cell.evidence.resolve()).as_posix()
    if (relative in AUTO_FILES or relative.split("/")[0].startswith("previous-") or out == driver or out.suffix == ".py"
            or (cell.results.get("mocks") and relative.split("/")[0] == MOCKS_DIR)):  # M14 C: the approved mocks are never overwritten
        raise VerifyError(f"'{relative}' cannot be written by capture: it is the driver, a script, an earlier run's evidence, or a file this station writes itself.",
                          code="reserved-file")
    stdin = None
    if args.input:
        stdin = evidence_path(cell, args.input, "The input file")
        if not stdin.is_file():
            raise VerifyError(f"Input file '{args.input}' does not exist in the evidence folder.", code="no-input")
    refuse_shadowing(cell)
    recipe, _ = cell.run_recipe()
    app = make_app(cell, recipe) if recipe and app_run is not None and not args.no_app and not cell.tests_only() else None

    def command(base: Optional[str]) -> Tuple[List[str], str]:
        passed = list(args.args or []) + (["--base-url", base] if base else [])
        return ([sys.executable, "-B", str(driver), *passed],
                " ".join(shlex.quote(part) for part in ["python3", "-B", f"evidence/{driver.relative_to(cell.evidence.resolve()).as_posix()}", *passed]))
    if app is None:
        argv, shown = command(None)
        code, output, errors, seconds = run_driver(argv, cell.work, driver_env(cell, None, None), args.timeout, stdin)
    else:
        with app:
            if not app.ready:
                return app_not_ready(cell, app, [args.driver])
            base = app.recipe.get("base_url")
            argv, shown = command(base)
            code, output, errors, seconds = run_driver(argv, cell.work, driver_env(cell, None, base), args.timeout, stdin)
    out.parent.mkdir(parents=True, exist_ok=True)
    text = (f"$ {shown}" + (f" < evidence/{args.input}" if args.input else "") + f"\n(in {cell.work}, at {now()})\n\n"
            f"--- standard output ---\n{output.rstrip()}\n\n--- standard error ---\n{errors.rstrip()}\n\nexit code: {code}\nseconds: {seconds}\n")
    out.write_text(text, encoding="utf-8")
    print(json.dumps({"status": "CAPTURED", "file": relative, "exit_code": code, "seconds": seconds, "bytes": out.stat().st_size,
                      "next": f"Read evidence/{relative}, then record what it shows."}, indent=2))
    return 0


# ---- M14 part C: design mocks, compared side by side with the built screen ----

def is_picture(path: Path) -> bool:
    """A PNG or a JPEG by its first bytes, whatever its name."""
    with path.open("rb") as handle:
        head = handle.read(8)
    return head == b"\x89PNG\r\n\x1a\n" or head[:3] == b"\xff\xd8\xff"


def prepare_mocks(cell: Cell, app_type: Any) -> Dict[str, Dict[str, Any]]:
    """The mocks to compare, each copied into evidence/mocks/ after its hash is checked against the manifest intake wrote.
    {} when the cell has no mocks, or its app type has no screen to compare (web, desktop and mobile do)."""
    folder = cell.root / MOCKS_DIR
    manifest = load_json(folder / "manifest.json") if folder.is_dir() and not folder.is_symlink() else None
    items = manifest.get("mocks") if isinstance(manifest, dict) else None
    if not isinstance(items, list) or not items or app_type not in MOCK_APP_TYPES:
        return {}
    found: Dict[str, Dict[str, Any]] = {}
    (cell.evidence / MOCKS_DIR).mkdir(exist_ok=True)
    for number, item in enumerate(items, start=1):
        name = item.get("file") if isinstance(item, dict) else None
        source = folder / str(name)
        if (not isinstance(name, str) or not re.fullmatch(r"[0-9a-f]{64}\.(png|jpg)", name) or source.is_symlink() or not source.is_file()
                or sha(source) != item.get("sha256") or name.split(".")[0] != item.get("sha256")):
            raise VerifyError(f"The design mock {str(name)[:80]} in the ticket's folder is missing or is not the approved picture. Nothing was verified; a person needs to look at it.",
                              code="mock-changed")
        shutil.copyfile(str(source), str(cell.evidence / MOCKS_DIR / name))
        found[f"MOCK-{number}"] = {"sha256": item["sha256"], "file": f"{MOCKS_DIR}/{name}", "for": item.get("for"), "binding": item.get("binding") is True,
                                   "note": item.get("note")}
    return found


def cmd_compare(cell: Cell, args: argparse.Namespace) -> int:
    """Record one mock's side-by-side result: matches, differs (each difference in plain words) or cannot compare (with the reason)."""
    cell.require_started()
    mocks = cell.results.get("mocks") or {}
    if args.mock not in mocks:
        raise VerifyError(f"{args.mock} is not a design mock this verification compares. Expected one of: {', '.join(mocks) or 'none'}.", code="unknown-mock")
    result = MOCK_RESULTS[args.result]
    note = " ".join((args.note or "").split())
    differences = [" ".join(text.split()) for text in args.difference or [] if text.strip()]
    if len(note) < 20:
        raise VerifyError("The note must say, in a sentence, what you captured and how it compares; for cannot-compare, why it cannot be compared.")
    if result == "differs" and (not differences or any(len(text) < 10 for text in differences)):
        raise VerifyError("A mock that differs needs each difference in plain words: --difference \"the button is grey, the mock's is blue\" (repeatable).")
    if result != "differs" and differences:
        raise VerifyError("--difference is only for a mock that differs.")
    if result != "cannot compare" and not args.capture:
        raise VerifyError("Name the capture of the built screen from this run (--capture), relative to the evidence folder.")
    captures = checked_record(cell, {args.mock: {"kind": "design mock"}}, args.mock, "pass", args.capture or [], note)["evidence"] if args.capture else []
    if result != "cannot compare" and not any(is_picture(cell.evidence / entry["file"]) for entry in captures):
        raise VerifyError("The capture must include a picture of the built screen (a PNG or JPEG, judged by its content).", code="capture-not-a-picture")
    mock = mocks[args.mock]
    copy = cell.evidence / mock["file"]
    if not copy.is_file() or sha(copy) != mock["sha256"]:
        raise VerifyError(f"The design mock evidence/{mock['file']} changed or disappeared. Start verification again.", code="mock-changed")
    cell.results.setdefault("mock_records", {})[args.mock] = {"result": result, "note": note, "differences": differences,
                                                               "capture": [entry["file"] for entry in captures], "at": now()}
    # Also a check like any other, citing the mock and the capture, so the two are catalogued side by side as this run's evidence.
    # Only a binding mock that differs is a failed check; anything else is for the product seat to judge (summary.json mock_findings).
    cell.results["records"][args.mock] = {
        "kind": "design mock", "result": "fail" if result == "differs" and mock["binding"] else "pass", "at": now(),
        "note": f"{result}: {note}" + (" Differences: " + "; ".join(differences) if differences else ""),
        "evidence": [{"file": mock["file"], "sha256": mock["sha256"], "bytes": copy.stat().st_size}, *captures]}
    cell.save()
    remaining = [key for key in mocks if key not in cell.results["mock_records"]]
    print(json.dumps({"status": "COMPARED", "id": args.mock, "result": result, "binding": mocks[args.mock]["binding"],
                      "remaining_mocks": remaining or "none"}, indent=2))
    return 0


def mock_verdict(cell: Cell) -> Any:
    """(incomplete, summary fields). Each mock's check is in the records (a binding mock that differs is a failed check, and its
    files are hash-checked with the rest); any other difference, or a mock that could not be compared, is a finding for the review
    panel's product seat. Both empty for a slice without mocks."""
    mocks = cell.results.get("mocks") or {}
    if not mocks:
        return [], {}
    records = cell.results.get("mock_records") or {}
    incomplete, findings, shown = [], [], {}
    for key, mock in mocks.items():
        record = records.get(key)
        what = f"{key} (the design mock for {mock['for'] or 'the whole slice'}{', binding' if mock['binding'] else ''})"
        if record is None or key not in cell.results["records"]:
            incomplete.append(f"No side-by-side record for {what}. Compare the built screen with it: verify.py compare {cell.ticket_id} {key} ...")
            continue
        if record["result"] == "differs" and not mock["binding"]:
            findings.append(f"{what} differs: " + "; ".join(record["differences"]))
        elif record["result"] == "cannot compare" and mock["binding"] and (cell.headless() or not cell.driven()):
            # Nothing here can capture the built screen, so no mock can be compared: the product seat sees it, a person can look.
            findings.append(f"{what} could not be compared, because this change was verified without a screen: {record['note']}")
        elif record["result"] == "cannot compare" and mock["binding"]:
            # A binding mock is part of what must be proven: one that could not be compared is unproven, never a pass.
            incomplete.append(f"{what} could not be compared ({record['note']}), and it is binding, so it is not proven.")
        elif record["result"] == "cannot compare":
            findings.append(f"{what} could not be compared: {record['note']}")
        shown[key] = {**mock, "result": record["result"], "differences": record["differences"], "note": record["note"], "capture": record["capture"]}
    return incomplete, {"mocks": shown, "mock_findings": findings}


ENTRY_POINTS = "entry-points.md"  # in the cell folder: the builder's way in for the verifier (build.py finish --entry-points)


def entry_points(cell: Cell) -> Tuple[Path, Optional[str]]:
    """The builder's entry points note (routes, commands, screens, how to sign in, test accounts), or None when there is none."""
    path = cell.root / ENTRY_POINTS
    try:
        text = path.read_text(encoding="utf-8", errors="replace").strip()
    except OSError:
        return path, None
    return path, (text or None)


def recipe_in_force(cell: Cell) -> Dict[str, Any]:
    """The verify.run in force, and whether this verification saved or changed it, in a sentence a reviewer can read."""
    raw = cell.run_recipe_raw()
    saved = cell.results.get("run_recipe_saved")
    said = ("No verify.run is set; MACH did not start the app." if raw is None else
            f"verify.run in force: start '{raw.get('start')}', ready {json.dumps(raw.get('ready'))}"
            + (f", stop '{raw['stop']}'" if raw.get("stop") else "") + (f", seed '{raw['seed']}'" if raw.get("seed") else "")
            + (f", env {', '.join(sorted(raw['env']))}" if isinstance(raw.get("env"), dict) and raw["env"] else "") + ".")
    if saved:
        said += (" This verification changed it (the earlier one is in run_recipe_saved.replaced)." if saved.get("replaced")
                 else " This verification saved it.")
    return {"recipe": raw, "saved_by_this_ticket": bool(saved), "changed_by_this_ticket": bool(saved and saved.get("replaced")), "said": said}


def tag_findings(cell: Cell) -> List[str]:
    """[proof: ...] tags the builder's own commits added: a person's choice made by the builder, for the review panel to see."""
    if getattr(cell, "_tag_findings", None) is None:
        found: List[str] = []
        baseline, head = cell.build.get("baseline"), cell.results.get("head") or cell.build.get("head")
        if baseline and head:
            current = None
            for line in git(cell.work, "diff", "-U0", f"{baseline}..{head}").stdout.splitlines():
                if line.startswith("+++ "):
                    current = line[6:] if line.startswith("+++ b/") else line[4:]
                elif line.startswith("+") and not line.startswith("+++") and PROOF_TAG_RE.search(line):
                    found.append(f"{current}: {line[1:].strip()[:200]}")
        cell._tag_findings = found
    return cell._tag_findings


def cmd_finish(cell: Cell, args: argparse.Namespace) -> int:
    cell.require_started()
    records = cell.results["records"]
    targets = cell.targets()
    suite, contracts = cell.results["suite"], cell.results["contracts"]
    incomplete: List[str] = []
    if changed_files(cell):
        incomplete.append("The ticket's code has uncommitted changes. A verifier never edits the ticket's code; discard them and start again.")
    all_unproven = dict(cell.results.get("unproven") or {})
    unproven = {key: value for key, value in all_unproven.items() if (records.get(key) or {}).get("result") != "fail"}
    missing = [target["id"] for target in targets if target["id"] not in records]
    waiting = [key for key in missing if key not in unproven]  # a check MACH stopped trying is not waited for
    if waiting:
        incomplete.append(f"Not proven yet: {', '.join(waiting)}.")
    by_id = {target["id"]: target for target in targets}
    for key, record in records.items():  # a pass MACH's own output contradicts never stands, whenever it was recorded
        if record["result"] == "pass" and key in by_id and record.get("kind") != "design mock":
            problem = pass_problem(cell, key, by_id[key]["proof"])
            if problem:
                incomplete.append(f"{key} is recorded as a pass, but MACH's own output says otherwise. {problem}")
    files = cell.evidence_files()
    captured = [name for name in files if name not in AUTO_FILES and not (cell.results.get("mocks") and name.split("/")[0] == MOCKS_DIR)
                and not (name.split("/")[0] == CHECKS_DIR and Path(name).name == TESTS_LOG)]  # MACH wrote those: no evidence of driving
    def lacking(items: Sequence[Dict[str, Any]]) -> List[Dict[str, Any]]:
        return [item for item in items if not any(fnmatch.fnmatch(Path(name).name.lower(), pattern.lower()) for name in captured for pattern in item["match"])]

    # A screen was wanted and is missing: check again whether one can be captured here now (the browser may have stopped
    # starting during the run). When it cannot, the slice is verified without one, by the same rule as at start.
    mode = cell.evidence_mode()
    if mode and mode["mode"] == "screen" and lacking(cell.required_evidence()) and (cell.results.get("browser_check") or {}).get("can_capture") is not False:
        check = screen_check(cell)
        if check is not None:
            cell.results["browser_check"] = check
            mode = cell.evidence_mode()
    if mode:
        cell.results["evidence_mode"] = mode
        cell.save()
    mock_incomplete, mock_summary = mock_verdict(cell)  # M14 C: both empty for a slice without mocks
    incomplete += mock_incomplete
    # Nothing could be driven here (cannot-drive): there is no capture to ask for, and the verdict below is never a pass.
    missing_kinds = [] if cell.results.get("cannot_drive") else lacking(cell.required_evidence())
    for item in missing_kinds:
        incomplete.append(f"No {item['kind']} was captured (expected a file like {', '.join(item['match'])}).")
    if missing_kinds and mode and mode["mode"] == "headless":
        incomplete.append(f"{mode['why']} Capture it without a screen, from outside, then run finish again. This is the verifier's own next step; "
                          "nothing goes back to the builder.")
    elif missing_kinds and mode and mode["reason"] == "require":
        incomplete.append(require_stop(cell, cell.results["browser_check"]))
    if cell.results["app_type"] == "cli":
        incomplete += check_exit_codes(cell, targets)
    for target_id, record in records.items():
        for entry in record["evidence"]:
            path = cell.evidence / entry["file"]
            if not path.is_file() or sha(path) != entry["sha256"]:
                incomplete.append(f"Evidence for {target_id} changed or disappeared after it was recorded: {entry['file']}. Record it again.")

    shipped_from = {item["id"]: item for item in (cell.results.get("neighbours") or {}).get("chosen") or []}
    failures = [(f"{target_id}: a shipped scenario of {shipped_from[target_id]['slice_id']} ({shipped_from[target_id]['scenario']}) no longer holds: {record['note']}"
                 if record["kind"] == NEIGHBOUR_KIND and target_id in shipped_from else f"{target_id} ({record['kind']}): {record['note']}")
                for target_id, record in records.items() if record["result"] == "fail"]
    kinds = {target["id"]: target["kind"] for target in targets}
    failures += list(cell.results.get("build_findings") or [])
    # A check that could not be proven may be owed after release: by a person's decision on it (after-release), or by the project's
    # verify.merge_with_unproven. It is then deferred: neither failed nor passed, and listed for the reviewers and the record.
    deferred = deferred_checks(cell, unproven)
    not_proven = [not_proven_line(key, kinds.get(key, "check"), item) for key, item in unproven.items() if key not in deferred]
    if not suite["passed"]:
        failures.append(f"The test suite fails when rerun on the ticket's branch (exit code {suite['exit_code']}); see evidence/{suite['log']}.")
    if not contracts["valid"]:
        failures.append(f"A contract file is missing or malformed; see evidence/{contracts['log']}.")

    # A check nothing could prove (its driver reached no verdict and no test names it) is never sent back by itself, and never a
    # pass: with no failure beside it, the ticket stops for a person, who carries it on with guidance (run.py decide do ... carry-on).
    status = ("FAIL_WITH_EVIDENCE" if failures else "INCOMPLETE_EVIDENCE" if incomplete else "NEEDS_PERSON" if not_proven else "PASS")
    failures += not_proven if status != "INCOMPLETE_EVIDENCE" else []
    if status == "INCOMPLETE_EVIDENCE":
        telemetry(cell.root, "gate.evaluated", "verify", lambda: {"gate": "verify.finish", "outcome": "refuse", "reason_code": "incomplete-evidence",
                                                                  "overridden_by_reason": False, "problems": len(incomplete), "unproven": missing})
        print("INCOMPLETE_EVIDENCE:\n- " + "\n- ".join(incomplete))
        return 1

    holdout_kinds = ("matrix rule", "holdout")
    proofs = {target["id"]: target["proof"] for target in targets}
    summary = {
        "ticket_id": cell.ticket_id, "slice_id": cell.info.get("slice_id"), "app_type": cell.results["app_type"], "status": status,
        "contract_valid": contracts["valid"],
        "holdout_tests_passed": all(r["result"] == "pass" for r in records.values() if r["kind"] in holdout_kinds) and not missing,
        "head": cell.results["head"], "review_loop": cell.results["review_loop"], "suite": suite,
        "checks": {target_id: {"kind": r["kind"], "result": r["result"], "note": r["note"], "evidence": [e["file"] for e in r["evidence"]],
                               **({"proof": proofs[target_id]} if target_id in proofs else {})} for target_id, r in records.items()},
        "unproven": missing,
        "proof": {**cell.proof(), "by_tests": [key for key, value in proofs.items() if value == "tests"],
                  "driven": [key for key, value in proofs.items() if value == "drive"],
                  "not_driven": {target["id"]: target["proof_why"] for target in targets if target["proof"] == "tests"},
                  **({"fallback": {key: cell.results["proof"].get(key) for key in ("why", "said", "at")}}
                     if (cell.results.get("proof") or {}).get("source") == "fallback" else {}),
                  **({"tags_added_by_build": tag_findings(cell)} if tag_findings(cell) else {})},
        "unproven_checks": all_unproven,
        **({"deferred": deferred, "owed_after_release": sorted(deferred)} if deferred else {}),
        "tries": {key: {"tries": len(items), "failed": sum(1 for item in items if item.get("exit_code") != 0)}
                  for key, items in (cell.results.get("tries") or {}).items()},
        **({"app_start_tries": cell.results["run_tries"]} if cell.results.get("run_tries") else {}),
        **({"not_driven_at_the_cap": cell.results["not_driven"]} if cell.results.get("not_driven") else {}),
        **({"build_findings": cell.results["build_findings"]} if cell.results.get("build_findings") else {}),
        **({"tests_proof": cell.results["tests_proof"]} if cell.results.get("tests_proof") else {}),
        **({"suite_reused": suite["reused"]} if suite.get("reused") else {}),
        "run_recipe": recipe_in_force(cell),
        **({"run_recipe_saved": cell.results["run_recipe_saved"]} if cell.results.get("run_recipe_saved") else {}),
        **({"kit_added": cell.results["kit_added"]} if cell.results.get("kit_added") else {}),
        **({"entry_points": entry_points(cell)[1]} if entry_points(cell)[1] else {}),
        "evidence_files": [{"file": name, "sha256": sha(cell.evidence / name)} for name in files if name not in ("summary.json", "results.json")],
        "evidence_kinds": {item["kind"]: [name for name in captured if any(fnmatch.fnmatch(Path(name).name.lower(), p.lower()) for p in item["match"])]
                           for item in cell.required_evidence()},
        "tools_available": cell.results.get("tools_available", []),
        "failures": failures, "timestamp": now(), **mock_summary, **neighbour_summary(cell, records),
        **({"evidence_mode": mode} if mode else {}),
        **({"browser_check": cell.results["browser_check"]} if cell.results.get("browser_check") else {}),
        **({"cannot_drive": cell.results["cannot_drive"]} if cell.results.get("cannot_drive") else {}),
    }
    said = mode.get("said") if mode and mode["mode"] == "headless" else None
    if failures:
        findings = [f"# Verification findings for {cell.ticket_id} (review loop {cell.results['review_loop']})", "",
                    "Each item is a behavior that does not match the spec. Evidence is in the ticket's evidence/ folder.", ""]
        if said:
            findings += [said, ""]
        findings += [f"{index}. {failure}" for index, failure in enumerate(failures, start=1)]
        if any(key not in deferred for key in unproven):
            findings += ["", "## Not proven", "", "MACH stopped driving these checks after the verifier's driver reached no verdict "
                         f"{cell.max_tries()} times, and no test names them. Nothing showed them failing either. A person decides how to carry "
                         "on: for example, a test that names each one, or an entry point the driver can use.", "",
                         *[f"- {key}: " + (f"last output in evidence/{item['last_output']}" if item.get("last_output") else "no output was captured")
                           for key, item in unproven.items() if key not in deferred]]
        if cell.results.get("cannot_drive"):
            findings += ["", "## What stopped the app being driven", "", cannot_drive_words(cell.results["cannot_drive"]), "",
                         "Nothing here says the build is wrong. A person puts right what stopped it, then has the same build verified "
                         f"again: run.py decide do {cell.ticket_id} verify-again. No round is used."]
        if summary.get("neighbour_failures"):
            findings += ["", "## A shipped scenario no longer holds", "", NEIGHBOUR_FINDINGS]
        (cell.evidence / "findings.md").write_text("\n".join(findings) + "\n", encoding="utf-8")
        summary["evidence_files"].append({"file": "findings.md", "sha256": sha(cell.evidence / "findings.md")})
    (cell.evidence / "summary.json").write_text(json.dumps(summary, indent=2, ensure_ascii=False) + "\n", encoding="utf-8")
    cell.info["stage"] = "verified" if status == "PASS" else "blocked" if status == "NEEDS_PERSON" else "built"
    cell.info["verification"] = status
    cell.save_info()
    telemetry(cell.root, "gate.evaluated", "verify", lambda: {"gate": "verify.verdict", "outcome": "pass" if status == "PASS" else "refuse",
                                                              "reason_code": status, "overridden_by_reason": False})
    telemetry(cell.root, "station.exited", "verify", lambda: {
        "outcome": status, "stage": cell.info["stage"], "checks_passed": sum(1 for r in records.values() if r["result"] == "pass"),
        "checks_failed": sum(1 for r in records.values() if r["result"] == "fail"), "suite_passed": bool(suite["passed"]), "contracts_valid": bool(contracts["valid"])})
    passed = sum(1 for r in records.values() if r["result"] == "pass")
    print(json.dumps({
        "status": status, "summary": str(cell.evidence / "summary.json"), "checks_passed": passed, "checks_failed": len(records) - passed,
        "evidence_files": len(summary["evidence_files"]), "failures": failures,
        **({"evidence_mode": "headless", "evidence": said} if said else {}),
        "proof": summary["proof"]["proof"], **({"proof_said": summary["proof"]["said"]} if summary["proof"].get("said") else {}),
        **({"unproven": sorted(unproven)} if unproven else {}),
        **({"owed_after_release": owed_words(deferred)} if deferred else {}),
        **({"not_driven": summary["proof"]["not_driven"]} if summary["proof"]["not_driven"] else {}),
        "run_recipe": summary["run_recipe"]["said"],
        **({"kit_added": [f"{item['name']} ({item.get('sha256', '')[:12]})" for item in cell.results["kit_added"]]} if cell.results.get("kit_added") else {}),
        "next": "Ready for the review station." if status == "PASS"
        else (f"This ticket stops for a person: the verifier could not drive the app here, and nothing showed the build failing. "
              f"{cannot_drive_words(cell.results['cannot_drive'])} A person puts right what stopped it and has the same build verified "
              "again, with no round used: "
              f"run.py decide do {cell.ticket_id} verify-again.")
        if status == "NEEDS_PERSON" and cell.results.get("cannot_drive")
        else (f"This ticket stops for a person: nothing could prove {', '.join(sorted(key for key in unproven if key not in deferred))}, and "
              f"nothing showed it failing. A person carries it on with guidance: run.py decide do {cell.ticket_id} carry-on, saying what the "
              "builder should add (a test that names it, or an entry point the driver can use). For a check only the live platform can show, "
              f"a person may instead mark it proven after release: run.py decide do {cell.ticket_id} after-release --check <ID> --reason \"<why>\".")
        if status == "NEEDS_PERSON"
        else f"Return the ticket to the build station: build revise {cell.ticket_id} --findings {cell.evidence / 'findings.md'}",
    }, indent=2, ensure_ascii=False))
    return 0 if status == "PASS" else 1


# ---- checks owed after release (log #23) ----
#
# A check only the live platform can show cannot be proven here. A person may mark it, check by check, as proven after release
# (`after-release`, with their name and their reason, recorded in cell.json `proven_after_release`), or the project's
# verify.merge_with_unproven lets every such check through. Either way it is deferred: not failed and not passed. A failed
# check is never deferred, by either route.

AFTER_RELEASE = "proven_after_release"  # in cell.json: {check ID: {by, reason, via, at, head}}
REASON_LIMIT = 4000


def not_proven_line(key: str, kind: str, item: Dict[str, Any]) -> str:
    return (f"{key} ({kind}): not proven. It was not driven ({item.get('reason') or 'its driver reached no verdict'}), and no "
            f"test names it." + (f" Its last output is evidence/{item['last_output']}." if item.get("last_output") else ""))


def deferred_checks(cell: Cell, unproven: Dict[str, Any]) -> Dict[str, Dict[str, Any]]:
    """The unproven checks (none failed) that are owed after release, each with who let it through and why: a person's decision
    first, then the project's setting."""
    decided = cell.info.get(AFTER_RELEASE) if isinstance(cell.info.get(AFTER_RELEASE), dict) else {}
    found: Dict[str, Dict[str, Any]] = {}
    for key in sorted(unproven):
        entry = decided.get(key)
        if isinstance(entry, dict) and entry.get("by") and entry.get("reason"):
            found[key] = {"route": "person", "by": entry["by"], "reason": entry["reason"], "at": entry.get("at"), "via": entry.get("via")}
        elif cell.merge_with_unproven() and not unproven[key].get("environment"):  # never for an app that could not be driven at all
            found[key] = {"route": "setting", "setting": "verify.merge_with_unproven",
                          "reason": "The project's setting verify.merge_with_unproven lets a check that could not be proven merge, owed after release."}
    return found


def owed_words(deferred: Dict[str, Dict[str, Any]]) -> List[str]:
    """Each deferred check in one plain sentence, as every reader sees it."""
    lines = []
    for key, entry in sorted(deferred.items()):
        if entry.get("route") == "person":
            lines.append(f"{key} is owed after release: {entry.get('by')} marked it proven after release, because: {entry.get('reason')}")
        else:
            lines.append(f"{key} is owed after release: the project's setting verify.merge_with_unproven let it through unproven.")
    return lines


def cmd_after_release(cell: Cell, args: argparse.Namespace) -> int:
    """A person's decision: the named checks, which could not be proven here, are proven after release. Refused inside a
    supervised execution, for a check that failed, and for one that is not unproven in this verification."""
    if os.environ.get("MACH_EXECUTION_ID"):
        raise VerifyError("Marking a check proven after release is a person's decision, and this runs inside a supervised Factory execution. "
                          "Nothing was recorded; a person decides it with run.py decide.", code="not-a-person")
    summary = load_json(cell.evidence / "summary.json", {}) or {}
    if summary.get("status") != "NEEDS_PERSON":
        raise VerifyError(f"{cell.ticket_id} is not stopped for checks that could not be proven, so nothing was recorded. run.py decide "
                          f"{cell.ticket_id} shows what it waits for.", code="not-unproven")
    if summary.get("head") != cell.head():
        raise VerifyError("The ticket's code changed after it was verified, so nothing was recorded. Verify it again; a check that still "
                          "cannot be proven stops it for a person again.", code="code-changed")
    name = " ".join((args.by or "").split())
    reason = (args.reason or "").strip()
    if len(name) < 2:
        raise VerifyError("--by must name the person who decides. Nothing was recorded.", code="by-missing")
    if not reason or "\x00" in reason or len(reason) > REASON_LIMIT:
        raise VerifyError(f"--reason must give the person's reason, in their own words, as plain text of at most {REASON_LIMIT} characters. "
                          "Nothing was recorded.", code="no-reason")
    checks = summary.get("checks") if isinstance(summary.get("checks"), dict) else {}
    unproven = {key: value for key, value in (summary.get("unproven_checks") or {}).items()
                if isinstance(value, dict) and (checks.get(key) or {}).get("result") != "fail"}
    named = list(dict.fromkeys(args.check or []))
    failed = [key for key in named if (checks.get(key) or {}).get("result") == "fail"]
    if failed:
        raise VerifyError(f"{', '.join(failed)} failed, and a failed check is never let through. Nothing was recorded; carry the ticket on "
                          "with a fix instead.", code="check-failed")
    stray = [key for key in named if key not in unproven]
    if not named or stray:
        raise VerifyError((f"{', '.join(stray)} {'is' if len(stray) == 1 else 'are'} not among the checks that could not be proven. " if stray else "")
                          + f"Name one or more of {', '.join(sorted(unproven)) or 'none'} with --check. Nothing was recorded.", code="unknown-item")
    at = now()
    decided = cell.info.get(AFTER_RELEASE) if isinstance(cell.info.get(AFTER_RELEASE), dict) else {}
    for key in named:
        decided[key] = {"by": name, "reason": reason, "via": args.via or "terminal", "at": at, "head": cell.head()}
    cell.info[AFTER_RELEASE] = decided
    deferred = deferred_checks(cell, unproven)
    left = sorted(key for key in unproven if key not in deferred)
    mine = lambda line, keys: any(str(line).startswith(f"{key} (") for key in keys)  # noqa: E731 - a failure line names its check first
    others = [line for line in summary.get("failures") or [] if not mine(line, unproven)]
    summary.update({"deferred": deferred, "owed_after_release": sorted(deferred),
                    "failures": others + [line for line in summary.get("failures") or [] if mine(line, left)]})
    if not left and not others:
        summary["status"] = "PASS"
        cell.info.update({"stage": "verified", "verification": "PASS"})
    (cell.evidence / "summary.json").write_text(json.dumps(summary, indent=2, ensure_ascii=False) + "\n", encoding="utf-8")
    cell.save_info()
    telemetry(cell.root, "gate.evaluated", "verify", lambda: {"gate": "verify.after_release", "outcome": "pass", "reason_code": "proven-after-release",
                                                              "overridden_by_reason": False, "checks": len(named), "left": len(left)})
    print(json.dumps({"ticket_id": cell.ticket_id, "status": summary["status"], "deferred": sorted(deferred), "left": left,
                      "owed_after_release": owed_words(deferred),
                      "next": "Ready for the review station: each check owed after release is shown to every seat." if summary["status"] == "PASS"
                      else f"{', '.join(left)} still could not be proven, so the ticket waits for a person: run.py decide {cell.ticket_id}."},
                     indent=2, ensure_ascii=False))
    return 0


# ---- the app cannot be driven here, and verifying the same build again ----
#
# A check that fails because of where it runs (no sign-in is set up, a service the app needs does not answer) says nothing
# about the build. The verifier records that with `cannot-drive`: the driven checks not yet recorded become unproven, never
# failed, so finish stops the ticket for a person and no round goes to a builder with nothing to fix. A person puts the
# environment right and decides `again`: the verdict is set aside and the same build is verified from the start.

WHY_LIMIT = 2000
TRIED_LEAST = 2  # one failed capture is not enough to call an app undrivable
TRIED_LIMIT = 600
SETTING_NAME_RE = re.compile(r"\b[A-Z][A-Z0-9]*(?:_[A-Z0-9]+)+\b")


def settings_seen(cell: Cell, *texts: Optional[str]) -> Dict[str, List[str]]:
    """Which of the setting names these texts mention are set where MACH starts the app, and which are not. Names only, never a
    value. The app is started with the environment of the session MACH runs in, then MACH's own additions, then the recipe's
    `env`; a name refused in a recipe or a check's run.json is still passed on when the session has it."""
    names = sorted({name for text in texts if text for name in SETTING_NAME_RE.findall(text)})
    raw = cell.run_recipe_raw() or {}
    try:
        env, _ = command_env_module().environment(cell.project, cell.work, [])
    except Exception:  # noqa: BLE001 - a fact MACH could not gather is left out, never guessed
        env = dict(os.environ)
    env = dict(env, **{str(k): str(v) for k, v in (raw.get("env") if isinstance(raw.get("env"), dict) else {}).items()})
    return {"set": [name for name in names if env.get(name)], "not_set": [name for name in names if not env.get(name)]}


def seen_words(seen: Dict[str, Any]) -> str:
    """What MACH itself saw when the verifier said the app could not be driven, in sentences."""
    words = []
    if seen.get("set"):
        words.append(f"Set where MACH starts the app: {', '.join(seen['set'])}.")
    if seen.get("not_set"):
        words.append(f"Not set there: {', '.join(seen['not_set'])}.")
    if not seen.get("set") and not seen.get("not_set"):
        words.append("The verifier's words name no setting MACH could look for.")
    words.append(f"The app's own output is in evidence/{seen['app_log']}." if seen.get("app_log") else "MACH has no output from the app.")
    return " ".join(words)


def cannot_drive_words(record: Dict[str, Any]) -> str:
    """The verifier's explanation, marked as the verifier's, with what it tried and what MACH saw."""
    tried = [str(item) for item in record.get("tried") or []]
    return (f"The verifier's explanation, which MACH did not check: {record.get('why')}"
            + (" It tried: " + " ".join(f"({n}) {item}" for n, item in enumerate(tried, 1)) if tried else "")
            + (" What MACH saw: " + seen_words(record["seen"]) if isinstance(record.get("seen"), dict) else ""))


def cmd_cannot_drive(cell: Cell, args: argparse.Namespace) -> int:
    cell.require_started()
    why = " ".join((args.why or "").split())
    if len(why) < 10 or len(why) > WHY_LIMIT:
        raise VerifyError(f"--why must say, in a sentence of at most {WHY_LIMIT} characters, what in this environment stops the app being "
                          "driven (for example: no sign-in is set up, so every address answers 503). Nothing was recorded.", code="no-reason")
    tried = [" ".join(item.split())[:TRIED_LIMIT] for item in (args.tried or []) if len(" ".join(item.split())) >= 10]
    if len(tried) < TRIED_LEAST:
        raise VerifyError(f"One failed capture does not show that the app cannot be driven. Give --tried at least {TRIED_LEAST} times, each "
                          "saying one thing you did and what it answered: for example what the app's own log "
                          f"(evidence/{APP_LOG}) says, and what the sign-in's first address answered when asked directly. Settings reach the "
                          "app from the session MACH runs in, including names a recipe may not hold, so do not say a setting is kept from "
                          "the app unless you looked. Nothing was recorded.", code="not-tried")
    records = cell.results["records"]
    driven = [target["id"] for target in cell.targets() if target["proof"] == "drive"]
    if not driven:
        raise VerifyError("No check of this verification is driven, so there is nothing to mark. Nothing was recorded.", code="nothing-driven")
    open_checks = [key for key in driven if key not in records]
    if not open_checks:
        raise VerifyError(f"Every driven check already has a result ({', '.join(driven)}), so nothing was recorded. A check that was "
                          "recorded as failed stays failed; run finish.", code="nothing-open")
    at = now()
    unproven = cell.results.setdefault("unproven", {})
    for key in open_checks:
        tries = (cell.results.get("tries") or {}).get(key) or []
        log = cell.check_dir(key) / RUN_LOG
        unproven[key] = {"tries": len(tries), "failed_tries": sum(1 for item in tries if item.get("exit_code") != 0), "exit_code": None, "at": at,
                         "last_output": f"{CHECKS_DIR}/{key}/{RUN_LOG}" if log.is_file() else None, "note": None,
                         "reason": f"the app could not be driven here: {why}", "environment": True}
    seen: Dict[str, Any] = settings_seen(cell, why, *tried, entry_points(cell)[1])
    seen["app_log"] = APP_LOG if (cell.evidence / APP_LOG).is_file() else None
    cell.results["cannot_drive"] = {"why": why, "at": at, "checks": open_checks, "tried": tried, "seen": seen}
    cell.save()
    telemetry(cell.root, "gate.evaluated", "verify", lambda: {"gate": "verify.cannot_drive", "outcome": "refuse", "reason_code": "cannot-drive",
                                                              "overridden_by_reason": False, "checks": len(open_checks)})
    failed = sorted(key for key, record in records.items() if record.get("result") == "fail")
    named_and_set = [name for name in seen["set"] if name in why]
    print(json.dumps({"status": "RECORDED", "ticket_id": cell.ticket_id, "unproven": open_checks, "why": why, "tried": tried,
                      "mach_saw": seen_words(seen),
                      **({"check_your_words": f"{', '.join(named_and_set)} is set where MACH starts the app. If your sentence says the app "
                                              "does not get it, that is wrong: find what really stopped the app and run cannot-drive "
                                              "again with it. The later sentence replaces this one."} if named_and_set else {}),
                      **({"still_failed": failed} if failed else {}),
                      "next": "Run finish. " + ("The checks recorded as failed still send the ticket back to the builder."
                                                if failed else "The ticket stops for a person, who puts the environment right and has the same "
                                                               "build verified again; no round is used.")}, indent=2, ensure_ascii=False))
    return 0


def cmd_again(cell: Cell, args: argparse.Namespace) -> int:
    """A person's decision: set the last verdict aside and verify the same build again. For a verification that could not prove a
    check, or that failed for a reason outside the build. Refused inside a supervised execution. No round is used."""
    if os.environ.get("MACH_EXECUTION_ID"):
        raise VerifyError("Verifying a build again is a person's decision, and this runs inside a supervised Factory execution. "
                          "Nothing was recorded; a person decides it with run.py decide.", code="not-a-person")
    name = " ".join((args.by or "").split())
    if len(name) < 2:
        raise VerifyError("--by must name the person who decides. Nothing was recorded.", code="by-missing")
    summary = load_json(cell.evidence / "summary.json", {}) or {}
    stage, status = cell.info.get("stage"), summary.get("status")
    waiting = (stage == "blocked" and status == "NEEDS_PERSON") or (stage == "built" and status == "FAIL_WITH_EVIDENCE")
    if not waiting or isinstance(summary.get("set_aside"), dict):
        raise VerifyError(f"{cell.ticket_id} has no verdict to set aside: its last verification neither failed nor stopped for a check that "
                          f"could not be proven. Nothing was recorded; run.py decide {cell.ticket_id} shows what it waits for.", code="no-verdict")
    if summary.get("head") != cell.head():
        raise VerifyError("The ticket's code changed after it was verified, so the build is verified again as its next step anyway. "
                          "Nothing was recorded.", code="code-changed")
    summary["set_aside"] = {"by": name, "at": now(), "via": args.via or "terminal", "was": status}
    (cell.evidence / "summary.json").write_text(json.dumps(summary, indent=2, ensure_ascii=False) + "\n", encoding="utf-8")
    cell.info["stage"] = "built"
    cell.info["verification"] = "SET_ASIDE"
    cell.save_info()
    telemetry(cell.root, "gate.evaluated", "verify", lambda: {"gate": "verify.again", "outcome": "pass", "reason_code": "verify-again",
                                                              "overridden_by_reason": False, "was": status})
    print(json.dumps({"status": "SET_ASIDE", "ticket_id": cell.ticket_id, "by": name, "was": status,
                      "next": f"{cell.ticket_id} is built and its next step is verification, from the start, on the same build. "
                              "The earlier evidence is kept beside the new. No round was used."}, indent=2, ensure_ascii=False))
    return 0


def cmd_status(cell: Cell, args: argparse.Namespace) -> int:
    targets = cell.targets()
    records = cell.results.get("records") or {}
    mode = cell.evidence_mode() if cell.results.get("started_at") else None
    print(json.dumps({
        "ticket_id": cell.ticket_id, "stage": cell.info.get("stage"), "verification": cell.info.get("verification"),
        "started": bool(cell.results.get("started_at")) and cell.results.get("head") == cell.head(),
        "proven": [t["id"] for t in targets if records.get(t["id"], {}).get("result") == "pass"],
        "failed": [t["id"] for t in targets if records.get(t["id"], {}).get("result") == "fail"],
        "remaining": [t["id"] for t in targets if t["id"] not in records and t["id"] not in (cell.results.get("unproven") or {})],
        "proof": cell.proof()["proof"] if cell.results.get("started_at") else None,
        **({"unproven": sorted(cell.results["unproven"])} if cell.results.get("unproven") else {}),
        **({"failed_tries": {key: sum(1 for item in tries if item["exit_code"] != 0) for key, tries in cell.results["tries"].items()}}
           if cell.results.get("tries") else {}),
        **({"mocks_remaining": [key for key in cell.results["mocks"] if key not in (cell.results.get("mock_records") or {})]} if cell.results.get("mocks") else {}),
        **({"evidence_mode": mode["mode"], "evidence_mode_why": mode["why"],
            "required_evidence": [item["kind"] + " (" + ", ".join(item["match"]) + ")" for item in cell.required_evidence()]} if mode else {}),
        **({"capture_instead": capture_instead(cell)} if mode and mode["mode"] == "headless" else {}),
    }, indent=2))
    return 0


def cmd_save_run(cell: Cell, args: argparse.Namespace) -> int:
    """Try a way to run the app: start it, wait until ready, seed it, stop it. When it works, keep it as verify.run in the
    project's settings, where a person sees it and can change it, so no later ticket has to work it out again."""
    cell.require_started()
    if app_run is None:
        raise VerifyError("The verify station's app_run.py is not installed beside this skill, so MACH cannot run the app.", code="app-run-missing")
    env: Dict[str, str] = {}
    for item in args.env or []:
        name, sep, value = item.partition("=")
        if not sep or not re.fullmatch(r"[A-Za-z_][A-Za-z0-9_]*", name):
            raise VerifyError(f"--env takes NAME=VALUE; '{item}' is not that.", code="recipe-invalid")
        env[name] = value
    secret = app_run.secret_names(env) + [f"{name} (its value)" for name, value in env.items() if secret_kinds(value)]
    secret += ["the commands" for text in (args.start, args.stop or "", args.seed or "") if secret_kinds(text)][:1]
    if secret:
        raise VerifyError(f"Not kept: {', '.join(secret)} looks like a secret, and verify.run is kept in the project's settings. Give the app "
                          "synthetic values only (a test-only key or a fake service), then try again.", code="secret-in-recipe")
    raw: Dict[str, Any] = {"start": args.start, "ready": args.ready}
    if args.detached:
        raw["detached"] = True
    for key, value in (("stop", args.stop), ("seed", args.seed), ("base_url", args.base_url), ("timeout", args.timeout)):
        if value:
            raw[key] = value
    if env:
        raw["env"] = env
    try:
        recipe = app_run.normalise(raw)
    except app_run.RecipeError as exc:
        raise VerifyError(str(exc), code="recipe-invalid")
    app = make_app(cell, recipe)
    with app:
        ready = app.ready
    if not ready and app.needs_stop is not None:  # a background start: it needs its stop command before MACH keeps it
        print(json.dumps({"status": "NEEDS_STOP", "problem": app.problem, "likely_stop": app.needs_stop or None, "stopped": app.stopped_how,
                          "next": f"Nothing was saved. Try again with --stop \"{app.needs_stop or '<the command that stops it>'}\": MACH runs it after "
                                  "every capture, also when one fails or the run is stopped."}, indent=2, ensure_ascii=False))
        return 0
    if not ready:  # a guess that did not work: never counted toward any cap, and nothing is saved
        print(json.dumps({"status": "NOT_READY", "problem": app.problem, "app_log": f"evidence/{APP_LOG}", "log_tail": app.tail(),
                          "next": "Nothing was saved. Read the app's log, find another way in the project's own documentation, and try save-run again."},
                         indent=2, ensure_ascii=False))
        return 0
    kept = {"start": recipe["start"], "ready": recipe["ready"], **({"detached": True} if app.detached else {}),
            **{key: recipe[key] for key in ("stop", "seed", "env", "base_url") if recipe.get(key)},
            **({"timeout": recipe["timeout"]} if recipe["timeout"] != app_run.READY_TIMEOUT else {})}
    path = cell.project / ".factory" / "config.json"
    config = load_json(path, {}) if path.is_file() else {}
    if not isinstance(config, dict):
        raise VerifyError(".factory/config.json is not a JSON object, so MACH cannot add verify.run to it. A person fixes the file, then try again.",
                          code="config-unreadable")
    section = config.get("verify") if isinstance(config.get("verify"), dict) else {}
    config["verify"] = section
    app_type = str(cell.info.get("app_type") or "")
    current = section.get("run")
    if isinstance(current, dict) and "start" not in current and current:
        replaced = current.get(app_type)
        current[app_type] = kept
    else:
        replaced = current
        section["run"] = kept
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(json.dumps(config, indent=2, ensure_ascii=False) + "\n", encoding="utf-8")
    cell.config = config
    said = ("MACH saved how to run this app as verify.run in .factory/config.json, so later tickets start it the same way. A person can change it there. "
            + app_run.describe(recipe))
    cell.results["run_recipe"] = recipe
    cell.results["run_recipe_saved"] = {"recipe": kept, "at": now(), "said": said, **({"replaced": replaced} if replaced else {})}
    if (cell.results.get("proof") or {}).get("source") == "fallback":  # a recipe that works overrides the fallback at once
        cell.results["proof"] = decide_proof(cell)
        cell.results["run_tries"] = []
        said += " The app runs again, so this verification drives it again."
    cell.save()
    print(json.dumps({"status": "SAVED", "where": str(path), "setting": "verify.run", "recipe": kept, "seconds_to_ready": app.seconds,
                      "stopped": app.stopped_how, "said": said, **({"replaced": replaced} if replaced else {}),
                      "next": f"Capture your checks: verify.py capture {cell.ticket_id} <ID> (MACH starts and stops the app each time)."}, indent=2, ensure_ascii=False))
    return 0


KIT_README = """# Verify kit

MACH keeps this folder beside the project's settings. Every verification driver can import the Python files here, so a
ticket starts from what earlier tickets found works: seeding test data, faked outside services, signing in.

The verifier adds a file with `verify.py kit <ticket> --add <file in the evidence folder> --as <name>`. A person may edit or
remove anything here. It never holds secrets: use synthetic data and test-only values.
"""


def cmd_kit(cell: Cell, args: argparse.Namespace) -> int:
    """List the project's verify kit, or add one file the verifier wrote in the evidence folder to it."""
    kit = cell.project / KIT_DIR
    added = None
    if args.add:
        cell.require_started()
        source = evidence_path(cell, args.add, "The file to add")
        if not source.is_file():
            raise VerifyError(f"'{args.add}' does not exist in the evidence folder. Write it there first.", code="kit-missing")
        name = args.as_name or source.name
        if not re.fullmatch(r"[A-Za-z0-9_-]+(?:/[A-Za-z0-9_-]+)*\.[A-Za-z0-9]+", name) or Path(name).suffix.lower() not in KIT_SUFFIXES \
                or name.lower() == "readme.md":
            raise VerifyError(f"'{name}' is not a usable name in the kit: plain letters, numbers, '-' and '_', folders with '/', ending in one of "
                              f"{', '.join(KIT_SUFFIXES)}.", code="kit-name")
        text = source.read_text(encoding="utf-8", errors="replace")
        kinds = secret_kinds(text)
        if kinds:
            raise VerifyError(f"Not added: '{args.add}' looks like it holds a secret ({', '.join(kinds)}). The kit is kept with the project's settings, "
                              "so it holds synthetic data and test-only values only. Take the secret out, then add it again.", code="secret-in-kit")
        target = kit / name
        kit.mkdir(parents=True, exist_ok=True)
        if not (kit / "README.md").exists():
            (kit / "README.md").write_text(KIT_README, encoding="utf-8")
        target.parent.mkdir(parents=True, exist_ok=True)
        replaced = target.is_file()
        target.write_text(text, encoding="utf-8")
        added = {"name": name, "from": f"evidence/{source.relative_to(cell.evidence.resolve()).as_posix()}", "replaced": replaced, "at": now(),
                 "sha256": sha(target)}
        cell.results.setdefault("kit_added", []).append(added)
        cell.save()
    elif args.rename:
        cell.require_started()
        old = kit / args.rename
        name = args.as_name or ""
        if not old.is_file() or kit.resolve() not in old.resolve().parents:
            raise VerifyError(f"'{args.rename}' is not a file in the verify kit ({kit}).", code="kit-missing")
        if not re.fullmatch(r"[A-Za-z0-9_-]+(?:/[A-Za-z0-9_-]+)*\.[A-Za-z0-9]+", name) or Path(name).suffix.lower() not in KIT_SUFFIXES \
                or (kit / name).exists():
            raise VerifyError(f"Give a new, unused name with --as, such as kit_{Path(args.rename).name}.", code="kit-name")
        (kit / name).parent.mkdir(parents=True, exist_ok=True)
        old.rename(kit / name)
        added = {"name": name, "renamed_from": args.rename, "at": now(), "sha256": sha(kit / name)}
        cell.results.setdefault("kit_added", []).append(added)
        cell.save()
    print(json.dumps({"status": "ADDED" if added else "KIT", **kit_listing(cell), **({"added": added} if added else {}),
                      "note": "Every driver can import these files. A person can change or remove them."}, indent=2))
    return 0


def build_parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(description="MACH verify station gates.")
    parser.add_argument("--project", type=Path, help="project root (default: nearest folder with .factory/ or .git)")
    sub = parser.add_subparsers(dest="command", required=True)
    for name, func, text in (("start", cmd_start, "check the gates and print what must be proven"), ("finish", cmd_finish, "give the verdict and write summary.json"),
                             ("status", cmd_status, "show what is proven, failed and remaining"),
                             ("browser-check", cmd_browser_check, "check again whether a browser (or the screen) can be captured here, and record it")):
        p = sub.add_parser(name, help=text)
        p.add_argument("ticket_id")
        p.set_defaults(func=func)
    p = sub.add_parser("record", help="record one proven or failed check with its evidence, or several from a file")
    p.add_argument("ticket_id")
    p.add_argument("target", nargs="?", help="the scenario, rule or holdout ID, such as AC-03 or R2")
    p.add_argument("--result", choices=("pass", "fail"))
    p.add_argument("--evidence", action="append", help="evidence file, relative to the evidence folder (repeatable)")
    p.add_argument("--note", help="what you did and what you observed")
    p.add_argument("--from", dest="records_from", type=Path, metavar="FILE",
                   help=f"a JSON list of checks, each {{id, result, evidence, note}}, written outside the evidence folder (start prints the path: {RECORDS_FILE} in the ticket's folder)")
    p.set_defaults(func=cmd_record)
    p = sub.add_parser("capture", help="run checks' own drivers against the app MACH starts, or one driver named by its file")
    p.add_argument("ticket_id")
    p.add_argument("items", nargs="+", help="check IDs (AC-01 R2 ...) or 'all'; or one driver script relative to the evidence folder, with --out")
    p.add_argument("--out", help="for a driver named by its file: the transcript to write, relative to the evidence folder")
    p.add_argument("--input", help="for a driver named by its file: a file in the evidence folder to feed it as its standard input")
    p.add_argument("--note", help="what you tried in this capture; kept with the try, and with the check if it ends unproven")
    p.add_argument("--no-app", action="store_true", help="do not start the app from verify.run for this capture")
    p.add_argument("--timeout", type=int, default=CAPTURE_TIMEOUT, help="seconds before a driver is stopped")
    p.set_defaults(func=cmd_capture, args=[])
    p.usage = "%(prog)s [-h] [--note NOTE] [--no-app] [--timeout TIMEOUT] ticket_id (ID [ID ...] | all | driver.py --out OUT [--input INPUT] [-- driver arguments ...])"
    p.epilog = "Everything after -- is passed to a driver named by its file as its arguments."
    p = sub.add_parser("save-run", help="try a way to run the app and keep it as verify.run in .factory/config.json when it works")
    p.add_argument("ticket_id")
    p.add_argument("--start", required=True, help="the command that starts the app, such as 'npm run dev -- --port 4173' or 'docker compose up'")
    p.add_argument("--ready", required=True, help="how MACH knows it is ready: an address that answers, a port that opens, or a line it prints")
    p.add_argument("--stop", help="a command that stops it, such as 'docker compose down' (MACH also ends the process group)")
    p.add_argument("--seed", help="a command run once the app is ready, such as 'python3 .factory/verify-kit/seed.py'")
    p.add_argument("--env", action="append", help="NAME=VALUE for the app, synthetic values only (repeatable)")
    p.add_argument("--base-url", help="the app's base address, when it is not the ready address's")
    p.add_argument("--detached", action="store_true", help="the start command starts the app in the background and ends (docker compose up -d); needs --stop")
    p.add_argument("--timeout", type=int, help=f"seconds to wait for ready (default {app_run.READY_TIMEOUT if app_run else 120})")
    p.set_defaults(func=cmd_save_run)
    p = sub.add_parser("kit", help="list the project's verify kit (.factory/verify-kit), or add a file from the evidence folder to it")
    p.add_argument("ticket_id")
    p.add_argument("--add", help="a file in the evidence folder to add to the kit")
    p.add_argument("--rename", help="a file already in the kit to give another name (with --as)")
    p.add_argument("--as", dest="as_name", help="its name in the kit, such as seed.py or fakes/mail.py")
    p.set_defaults(func=cmd_kit)
    p = sub.add_parser("after-release", help="a person's decision: checks that could not be proven here are proven after release")
    p.add_argument("ticket_id")
    p.add_argument("--check", action="append", help="a check that could not be proven, such as AC-03 (repeatable)")
    p.add_argument("--by", help="the person who decides")
    p.add_argument("--reason", help="their reason, in their own words")
    p.add_argument("--via", choices=("terminal", "floor"), help="where the person decided (default: terminal)")
    p.set_defaults(func=cmd_after_release)
    p = sub.add_parser("cannot-drive", help="the app cannot be driven here for a reason outside the build: open driven checks are unproven, not failed")
    p.add_argument("ticket_id")
    p.add_argument("--why", help="what in this environment stops the app being driven")
    p.add_argument("--tried", action="append", help="one thing you did to find out, and what it answered; give it at least twice")
    p.set_defaults(func=cmd_cannot_drive)
    p = sub.add_parser("again", help="a person's decision: set the last verdict aside and verify the same build again")
    p.add_argument("ticket_id")
    p.add_argument("--by", help="the person who decides")
    p.add_argument("--via", choices=("terminal", "floor"), help="where the person decided (default: terminal)")
    p.set_defaults(func=cmd_again)
    p = sub.add_parser("compare", help="M14 C: record a design mock side by side with a capture of the built screen from this run")
    p.add_argument("ticket_id")
    p.add_argument("mock", help="the mock's ID from start, such as MOCK-1")
    p.add_argument("--result", required=True, choices=tuple(MOCK_RESULTS))
    p.add_argument("--capture", action="append", help="the capture of the built screen, relative to the evidence folder (repeatable)")
    p.add_argument("--difference", action="append", help="for differs: one difference, in plain words (repeatable)")
    p.add_argument("--note", help="what you captured and how it compares; for cannot-compare, why not")
    p.set_defaults(func=cmd_compare)
    return parser


def parse(argv: Optional[Sequence[str]] = None) -> argparse.Namespace:
    """The command line, read. Everything after "--" belongs to capture's driver; it is taken off before the options are
    read, so a command parses the same on every Python (before 3.11 the standard parser refuses options followed by "--"
    and more arguments)."""
    argv = list(sys.argv[1:] if argv is None else argv)
    cut = argv.index("--") if "--" in argv else len(argv)
    parser = build_parser()
    own, holder = split_holder(parser, argv[:cut])
    args = parser.parse_args(own)
    args.holder_given = holder
    if cut < len(argv):
        if args.command != "capture":
            parser.error(f"'--' and what follows it are only for capture, which passes them to its driver; {args.command} takes none")
        args.args = argv[cut + 1:]
    return args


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
    args = parse(argv)
    project = None
    try:
        project = project_folder(args.project)
        stop = taken_over(project, args.ticket_id, getattr(args, "holder_given", None), args.command)
        if stop:
            raise VerifyError(stop, code="taken-over")
        return guarded(project, args.ticket_id, getattr(args, "holder_given", None), lambda: args.func(Cell(project, args.ticket_id), args))
    except VerifyError as exc:
        print(f"refused: {exc}", file=sys.stderr)
        if project is not None and args.command != "status":
            telemetry(project / ".factory" / "worktrees" / args.ticket_id, "gate.evaluated", "verify", lambda: {
                "gate": f"verify.{args.command}", "outcome": "refuse", "reason_code": exc.code, "overridden_by_reason": False, "item": getattr(args, "target", None)})
        return 1


if __name__ == "__main__":
    import contextlib as _c, os as _o, runpy as _r  # MACH records an internal error for /mach report (skills/intent/scripts/faults.py)
    with _c.suppress(Exception): _r.run_path(next(p for p in (_o.path.join(_o.path.abspath(__file__).rsplit(_o.sep, 3)[0], d, "scripts", "faults.py") for d in ("intent", "mach-intent")) if _o.path.isfile(p)))["install"](__file__)
    sys.exit(main())
