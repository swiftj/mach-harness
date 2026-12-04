#!/opt/homebrew/bin/python3
"""Writes the 0.38.1 record fixtures: real records, written by the real MACH 0.38.1 scripts, at each point in a ticket's life.

Run from the repository root:

    /opt/homebrew/bin/python3 apps/mach/internal/testkit/fixtures/generate_0381.py

It takes the tag v0.38.1 out of this repository with `git archive` into a scratch folder (never the branch's own Python,
which has changed since) and drives that copy's station scripts through the same helpers the 0.38.1 tests use, with their
stand-ins for `gh`, `claude` and the project's test commands. No real `claude`, no Factory supervisor, no network.

After each point it copies the project's MACH files into fixtures/<name>/ and writes fixtures/<name>/git.json (see
snapshot()). Every fixture folder it writes is replaced whole; other files here (README.md, this script) are left alone.

Temporary, like all of MACH's Python: deleted with it before 0.50.0 is released.
"""

import base64
import json
import os
import platform
import shutil
import socket
import subprocess
import sys
import tempfile
from pathlib import Path

HERE = Path(__file__).resolve().parent
REPO = HERE.parents[4]
TAG = "v0.38.1"

# What the loader (fixtures.go) puts back in place of each.
PROJECT = "@@PROJECT@@"  # the scratch project's own folder
SCRATCH = "@@SCRATCH@@"  # the folder the project sat in: files a test wrote beside it (findings files, stand-ins)
MACH = "@@MACH@@"  # where the 0.38.1 scripts were run from
PYTHON = "@@PYTHON@@"  # the Python that ran the project's test commands
MACHINE = "fixture-machine.local"  # not a placeholder: the name every fixture gives the computer it ran on
PYTHONHOME = "@@PYTHONHOME@@"  # that Python's own files, named in tracebacks quoted in test output; left as it is by the loader

# Tracked files kept in a fixture even when unchanged, because records name them: specs, decision records (docs/adr), change
# records (docs/changes), product files and anything tracked under .factory. The loader's checkout writes the same bytes.
RECORD_PREFIXES = ("specs/", "docs/", "product/", ".factory/")

SKIP_NAMES = {".git", "__pycache__", ".DS_Store"}


def git(cwd, *args, check=True, text=True):
    done = subprocess.run(["git", *args], cwd=str(cwd), capture_output=True, text=text)
    if check and done.returncode != 0:
        raise SystemExit(f"git {' '.join(args)} in {cwd} failed: {done.stderr}")
    return done.stdout


# ---- taking a snapshot ----------------------------------------------------------------------------------------------

def variants(path):
    """A path as the scripts may have written it: as given and with symbolic links resolved (/var and /private/var)."""
    path = str(path)
    found = {path, os.path.realpath(path)}
    if path.startswith("/private/"):
        found.add(path[len("/private"):])
    return found


class Snapshotter:
    def __init__(self, mach_root):
        self.mach_root = mach_root

    def replacements(self, project, scratch):
        pairs = []
        for value, placeholder in ((project, PROJECT), (scratch, SCRATCH), (self.mach_root, MACH)):
            pairs += [(v, placeholder) for v in variants(value)]
        pairs += [(v, PYTHON) for v in variants(sys.executable)]
        pairs += [(v, PYTHONHOME) for v in variants(sys.base_prefix)]
        # This computer's name (runner.json's "machine"): a made-up one in its place.
        for name in {platform.node(), socket.gethostname()} - {""}:
            pairs += [(name, MACHINE), (name.removesuffix(".local"), MACHINE.removesuffix(".local"))]
        return sorted(pairs, key=lambda pair: len(pair[0]), reverse=True)

    def snapshot(self, name, project, scratch, about):
        """fixtures/<name>/: every file under the project that is not a clean tracked file of a checkout (so: .factory, the
        working copies' untracked and changed files, anything ignored), with absolute paths replaced; and git.json, from
        which the loader rebuilds the repository with the very same objects, refs and working copies."""
        project = Path(project)
        dest = HERE / name
        if dest.exists():
            shutil.rmtree(dest)
        dest.mkdir(parents=True)
        swaps = self.replacements(project, scratch)

        checkouts = self.checkouts(project)
        clean = {}
        for checkout in checkouts:
            root = Path(checkout["abs"])
            tracked = set(git(root, "ls-files", "-z").split("\0")) - {""}
            changed = set(git(root, "diff", "--name-only", "-z", "HEAD", check=False).split("\0")) - {""}
            clean[root] = tracked - changed
        roots = sorted(clean, key=lambda r: len(str(r)), reverse=True)

        written, skipped_binary = [], []
        for here, dirs, files in os.walk(project):
            dirs[:] = sorted(d for d in dirs if d not in SKIP_NAMES)
            for file in sorted(files):
                if file in SKIP_NAMES:
                    continue
                path = Path(here) / file
                owner = next(r for r in roots if path == r or str(path).startswith(str(r) + os.sep))
                inside = str(path.relative_to(owner))
                if inside in clean[owner] and not inside.startswith(RECORD_PREFIXES):
                    continue
                relative = path.relative_to(project)
                data = path.read_bytes()
                try:
                    text = data.decode("utf-8")
                except UnicodeDecodeError:
                    skipped_binary.append(str(relative))
                    target = dest / relative
                    target.parent.mkdir(parents=True, exist_ok=True)
                    target.write_bytes(data)
                    continue
                for old, new in swaps:
                    text = text.replace(old, new)
                target = dest / relative
                target.parent.mkdir(parents=True, exist_ok=True)
                target.write_text(text, encoding="utf-8")
                written.append(str(relative))

        record = self.git_record(project, checkouts, swaps)
        holding = sorted(sha for sha, obj in record["objects"].items() if any(old in obj.get("text", "") for old, _ in swaps))
        if holding:  # never rewritten: that would change the object's ID
            record["objects_naming_scratch_paths"] = holding
        record["about"] = about
        if skipped_binary:
            record["binary_files_not_rewritten"] = skipped_binary
        (dest / "git.json").write_text(json.dumps(record, indent=1, sort_keys=True) + "\n", encoding="utf-8")
        leftovers = [f for f in written if any(old in (dest / f).read_text() for old, _ in swaps)]
        assert not leftovers, leftovers
        print(f"{name}: {len(written)} files, {len(record['objects'])} Git objects", flush=True)

    @staticmethod
    def checkouts(project):
        out = git(project, "worktree", "list", "--porcelain")
        found, current = [], None
        for line in out.splitlines() + [""]:
            if line.startswith("worktree "):
                current = {"abs": line[len("worktree "):]}
            elif line.startswith("HEAD ") and current is not None:
                current["head"] = line[5:]
            elif line.startswith("branch ") and current is not None:
                current["branch"] = line[len("branch "):]
            elif line == "detached" and current is not None:
                current["detached"] = True
            elif not line and current is not None:
                found.append(current)
                current = None
        for checkout in found:
            checkout["abs"] = os.path.realpath(checkout["abs"])
        # A ticket's checkout made as a separate clone (workspace.clone) would hold its own .git folder: not met here.
        for here, dirs, _ in os.walk(project):
            if here != str(project) and ".git" in dirs:
                raise SystemExit(f"{here} is a separate Git repository; the fixtures do not carry one")
            dirs[:] = [d for d in dirs if d != ".git"]
        return found

    @staticmethod
    def git_record(project, checkouts, swaps):
        def rel(path):
            r = os.path.relpath(path, os.path.realpath(project))
            return "" if r == "." else r

        objects = {}
        listing = git(project, "cat-file", "--batch-all-objects", "--batch-check=%(objectname) %(objecttype)")
        for line in listing.splitlines():
            sha, kind = line.split()
            data = subprocess.run(["git", "cat-file", kind, sha], cwd=str(project), capture_output=True, check=True).stdout
            entry = {"type": kind}
            try:
                text = data.decode("utf-8")
                if kind == "tree":
                    raise UnicodeDecodeError("utf-8", b"", 0, 1, "trees are binary")
                entry["text"] = text
            except UnicodeDecodeError:
                entry["base64"] = base64.b64encode(data).decode("ascii")
            objects[sha] = entry
        refs = {}
        for line in git(project, "for-each-ref", "--format=%(objectname) %(refname)").splitlines():
            sha, ref = line.split(" ", 1)
            if ref != "refs/stash":
                refs[ref] = sha
        main = next(c for c in checkouts if os.path.realpath(c["abs"]) == os.path.realpath(project))
        worktrees = []
        for checkout in checkouts:
            if checkout is main:
                continue
            path = Path(checkout["abs"])
            sparse = git(path, "config", "--get", "core.sparseCheckout", check=False).strip().lower() == "true"
            worktree = {"path": rel(path), "head": checkout["head"]}
            if checkout.get("branch"):
                worktree["branch"] = checkout["branch"]
            if sparse:
                worktree["sparse"] = [p for p in git(path, "sparse-checkout", "list").splitlines() if p]
            worktrees.append(worktree)
        config = {}
        for key in ("user.name", "user.email"):
            value = git(project, "config", "--local", "--get", key, check=False).strip()
            if value:
                config[key] = value
        remotes = {}
        for line in git(project, "config", "--local", "--get-regexp", r"^remote\..*\.url$", check=False).splitlines():
            key, url = line.split(" ", 1)
            for old, new in swaps:
                url = url.replace(old, new)
            remotes[key.split(".")[1]] = url
        record = {"objects": objects, "refs": refs, "head": main.get("branch") or main["head"], "config": config,
                  "worktrees": worktrees}
        if remotes:
            record["remotes_not_recreated"] = remotes
        return record


# ---- driving 0.38.1 ---------------------------------------------------------------------------------------------------

def take_out_the_tag(scratch):
    folder = Path(scratch) / "mach-0.38.1"
    folder.mkdir()
    archive = subprocess.run(["git", "archive", TAG], cwd=str(REPO), capture_output=True, check=True).stdout
    subprocess.run(["tar", "-x", "-C", str(folder)], input=archive, check=True)
    return folder.resolve()


def guard(scratch):
    """A `claude` and a `gh` that refuse, last resort on the PATH (each test helper puts its own stand-ins before them), and
    a Git that reads none of this machine's settings."""
    bin_dir = Path(scratch) / "guard-bin"
    bin_dir.mkdir()
    for name in ("claude", "gh"):
        path = bin_dir / name
        path.write_text(f"#!/bin/sh\necho 'generate_0381: a real {name} is never started' >&2\nexit 97\n")
        path.chmod(0o755)
    os.environ["PATH"] = str(bin_dir) + os.pathsep + os.environ["PATH"]
    os.environ["GIT_CONFIG_GLOBAL"] = os.devnull
    os.environ["GIT_CONFIG_SYSTEM"] = os.devnull
    os.environ["MACH_FACTORY_NO_START"] = "1"  # service.NO_START_ENV at 0.38.1: no supervisor is started


def drive(cls, steps):
    """Run one stand-in test: setUp, then each step, then the test's own cleanups."""
    test = cls()
    test.setUp()
    try:
        steps(test)
    finally:
        test.doCleanups()
        cls.doClassCleanups()


def main():
    if not (REPO / ".git").exists():
        raise SystemExit("Run this from a checkout of the MACH repository.")
    scratch = tempfile.mkdtemp(prefix="mach-fixtures-")
    try:
        mach_root = take_out_the_tag(scratch)
        guard(scratch)
        sys.path.insert(0, str(mach_root / "tests"))
        os.chdir(scratch)
        run_all(Snapshotter(mach_root), mach_root)
    finally:
        shutil.rmtree(scratch, ignore_errors=True)


def run_all(snap, mach_root):
    import test_build
    import test_lifecycle
    import test_build_lanes
    import test_small_change_factory
    import test_mach_pull
    from test_review import TICKET

    import service  # noqa: E402  (the run station's, from the tag: no supervisor is ever started)
    os.environ[service.NO_START_ENV] = "1"

    def where(test):
        return test.project, Path(test.tmp.name).resolve()

    # -- one Medium-risk ticket from grooming to merged ------------------------------------------------------------------
    class Life(test_lifecycle.Base):
        def runTest(self):
            pass

    def life(t):
        project, scratch = where(t)
        info = json.loads(t.cell_cmd("open", TICKET))
        t.put(Path(info["workdir"]), {f"specs/slices/{test_build.SPEC_NAME}": test_build.SPEC})
        t.put(t.cellroot, {"intent.md": test_build.INTENT})
        t.cell_cmd("finalize", TICKET, "--spec", f"specs/slices/{test_build.SPEC_NAME}")
        snap.snapshot("groomed", project, scratch, "Spec finalized and approved (stage spec-ready); no plan yet.")
        t.put(t.cellroot, {"plan.md": test_build.PLAN})
        t.cell_cmd("check-plan", TICKET)
        snap.snapshot("planned", project, scratch, "Plan accepted by check-plan (stage planned); no build yet.")
        t.audit_report("Gold")
        t.ok("start", TICKET)
        t.build_through("T02")
        snap.snapshot("building", project, scratch, "Building: T01 (red) and T02 (green) done, T03 to T05 open.")
        finish_tasks(t)
        t.ok("finish", TICKET)
        snap.snapshot("built", project, scratch, "Built: all five tasks done and the build finished (stage built).")
        code, verdict = t.verify_all()
        assert (code, verdict["status"]) == (0, "PASS"), verdict
        snap.snapshot("verified", project, scratch, "Verified: every target passed (stage verified).")
        t.r_ok("start", TICKET)
        t.cast(rejecting=("architecture", "product"))
        snap.snapshot("review-round-1", project, scratch,
                      "In review, round 1: all three votes are in, architecture and product with a blocker finding each; not yet tallied.")
        code, decision = t.tally()
        assert decision["outcome"] == "REJECTED", decision
        t.ok("revise", TICKET, "--findings", str(t.cellroot / "review" / "round-1" / "findings.md"))
        t.ok("add-task", TICKET, "--kind", "docs", "--text", "Explain round 1 (FR-01)", "--file", "README.md")
        snap.snapshot("revising", project, scratch,
                      "Sent back for a fix: round 1 rejected, build revise started round 1 of revision with one task added (R1-T01), not done.")
        t.put(t.work, {"README.md": "# Sample\n\nRound 1.\n"})
        t.ok("done", TICKET, "R1-T01")
        t.ok("finish", TICKET)
        code, verdict = t.verify_all()
        assert verdict["status"] == "PASS", verdict
        t.r_ok("start", TICKET)
        t.cast()
        code, decision = t.tally()
        assert decision["outcome"] == "APPROVED", decision
        snap.snapshot("approved", project, scratch, "Approved in review round 2 (Medium risk, no person needed); waiting to merge.")
        code, out, err = t.run_main(test_lifecycle.merge, "run", TICKET, "--by-person")
        assert code == 0, err + out
        snap.snapshot("merged", project, scratch, "Merged into main by a person's merge (merge run --by-person); not cleaned up.")

    def finish_tasks(t):
        """T03 to T05, after build_through("T02")."""
        steps = [("T03", "red", {"tests/test_scenarios.py": test_build.SCENARIO_TEST}), ("T04", "green", {"app/invite.py": test_build.IMPL2}),
                 ("T05", "done", {"README.md": "# Sample\n\nAdmins can invite teammates.\n"})]
        for task, step, files in steps:
            t.put(t.work, files)
            t.ok(step, TICKET, task)

    drive(Life, life)

    # -- High risk: the panel approved, a person must approve ----------------------------------------------------------
    class HighRisk(test_lifecycle.Base):
        def runTest(self):
            pass

    def high(t):
        project, scratch = where(t)
        t.groom()
        t.audit_report("Gold")
        t.edit_json("cell.json", risk="High")
        t.ok("start", TICKET)
        t.build_through("T05")
        t.ok("finish", TICKET)
        assert t.verify_all()[1]["status"] == "PASS"
        t.r_ok("start", TICKET)
        t.cast()
        code, decision = t.tally()
        assert decision["outcome"] == "AWAITING_HUMAN", decision
        snap.snapshot("awaiting-human", project, scratch,
                      "High risk: the panel approved round 1 and the ticket waits for a person's approval (stage awaiting-human).")

    drive(HighRisk, high)

    # -- stopped after its last review round ---------------------------------------------------------------------------
    class Stopped(test_lifecycle.Base):
        def runTest(self):
            pass

    def stopped(t):
        project, scratch = where(t)
        t.config({"review": {"max_loops": 2}})
        t.groom()
        t.audit_report("Gold")
        t.ok("start", TICKET)
        t.build_through("T05")
        t.ok("finish", TICKET)
        for loop in (1, 2):
            assert t.verify_all()[1]["status"] == "PASS"
            t.r_ok("start", TICKET)
            t.cast(rejecting=("architecture", "product"))
            code, decision = t.tally()
            if loop == 1:
                assert decision["outcome"] == "REJECTED", decision
                t.revise(t.cellroot / "review" / "round-1" / "findings.md", 1)
        assert decision["outcome"] == "ESCALATE", decision
        snap.snapshot("stopped", project, scratch,
                      "Stopped: review.max_loops is 2 and round 2 was rejected too, so review escalated (stage blocked).")

    drive(Stopped, stopped)

    # -- parked by a person while building ------------------------------------------------------------------------------
    class Parked(test_lifecycle.Base):
        def runTest(self):
            pass

    def parked(t):
        project, scratch = where(t)
        t.groom()
        t.audit_report("Gold")
        t.ok("start", TICKET)
        t.build_through("T02")
        t.cell_cmd("park", TICKET, "--by", "Dana Smith", "--why", "It needs the production identity service, which we only get at release.")
        snap.snapshot("parked", project, scratch,
                      "Parked by Dana Smith while building (T01 and T02 done), with her reason; the stage is still building.")

    drive(Parked, parked)

    # -- building with lanes open --------------------------------------------------------------------------------------
    class Lanes(test_build_lanes.LaneBase):
        def runTest(self):
            pass

    def lanes(t):
        project, scratch = where(t)
        t.ready_lanes()
        t.ok("start", TICKET)
        t.open_lanes()
        t.build_lane("L1", test_build_lanes.L1)
        t.build_lane("L2", test_build_lanes.L2[:1])
        snap.snapshot("lanes-open", project, scratch,
                      "Building in two lanes: both open, lane L1 done (T01, T02), lane L2 part way (T03 done, T04 open); T05 waits for the join.")

    drive(Lanes, lanes)

    # -- a small change, planned ---------------------------------------------------------------------------------------
    class Small(test_small_change_factory.CellBase):
        def runTest(self):
            pass

    def small(t):
        info = t.groom("LOCAL-001", None, "Low", "--small")
        code, out, err = t.finalize("LOCAL-001")
        assert code == 0, err + out
        Path(info["plan_path"]).write_text(test_small_change_factory.plan(test_small_change_factory.QUIET), encoding="utf-8")
        code, out, err = t.cmd("check-plan", "LOCAL-001")
        assert code == 0, err + out
        assert t.cell()["kind"] == "small"
        snap.snapshot("small-change", t.project, Path(t.tmp.name).resolve(),
                      "A small change on an engineer's word (cell.py open --small), Low risk, planned and still small.")

    drive(Small, small)

    # -- the Factory enabled by a pull, with several slices taken in ----------------------------------------------------
    class Factory(test_mach_pull.HandOverTest):
        def runTest(self):
            pass

    def factory(t):
        numbers = t.issues(3)
        report = t.pull()
        assert report["factory"]["handed_over"], report["factory"]
        snap.snapshot("factory-enabled", t.eng, t.root,
                      f"The Factory enabled by /mach pull: three ready slices (issues {', '.join(map(str, numbers))}) taken in and "
                      "handed to the supervisor (its start was only recorded). The intake log holds every step.")

    drive(Factory, factory)

    # -- a ticket waiting on another -----------------------------------------------------------------------------------
    class Waiting(test_mach_pull.PullBase):
        def runTest(self):
            pass

    def waiting(t):
        t.settings(max_parallel=3)
        epic = t.epic()
        first = t.ready("SLICE-001", epic)
        second = t.ready("SLICE-002", epic, depends=[first])
        report = t.pull()
        waits = t.waiting(report)
        assert "SLICE-002" in waits, report
        snap.snapshot("waiting-on-dependency", t.eng, t.root,
                      f"Two slices taken in by /mach pull (issues {first} and {second}); SLICE-002 depends on SLICE-001 and waits "
                      "for it to be built and merged, while SLICE-001 runs here.")

    drive(Waiting, waiting)


if __name__ == "__main__":
    main()
