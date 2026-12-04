"""Acceptance tests for the Factory Supervisor (run.py factory ...).

Claude Code is replaced by a stand-in program on the PATH, so these tests are deterministic and
start no real agent. The stand-in records how it was called and, when told to, moves a cell's
stage the way a station would. A real end-to-end run is a separate, opt-in smoke test.
"""

import io
import json
import os
import re
import shutil
import signal
import stat
import subprocess
import sys
import time
import unittest
from contextlib import redirect_stderr, redirect_stdout
from pathlib import Path
from unittest import mock

ROOT = Path(__file__).resolve().parent.parent
SCRIPTS = ROOT / "skills" / "run" / "scripts"
sys.path.insert(0, str(ROOT / "tests"))
sys.path.insert(0, str(SCRIPTS))
import activation  # noqa: E402
import executor  # noqa: E402
import intake  # noqa: E402
import notify  # noqa: E402
import policy  # noqa: E402
import run  # noqa: E402
import service  # noqa: E402
REAL_FIND_SESSION_PID = service.find_session_pid  # the bases replace it during each test; SessionLookupTest walks the real one
import supervisor  # noqa: E402
from test_mach_product_issues import git  # noqa: E402
from test_mach_product_intake import Base as IntakeBase  # noqa: E402
import class_template  # noqa: E402  (a step taken from the same starting folder is run once per class)

FAKE_CLAUDE = r'''#!/usr/bin/env python3
import json, os, re, sys, time
# The run gets a minimal environment, so the stand-in finds its scenario and log by fixed paths, not variables.
argv = sys.argv[1:]
scenario = json.load(open("@@SCENARIO@@"))
if argv == ["--help"]:
    flags = ["--add-dir <directories...>", "--allowedTools, --allowed-tools <tools...>", "--disallowedTools, --disallowed-tools <tools...>",
             "--max-budget-usd <amount>", "--output-format <format>", "--permission-mode <mode>", "--permission-prompts <target>",
             "--plugin-dir <path>", "--restricted", "--session-id <uuid>", "--strict-mcp-config", "--tools <tools...>", "--verbose"]
    if scenario.get("help") == "old":  # a Claude Code from before restricted mode
        flags = [flag for flag in flags if not flag.startswith(("--restricted", "--permission-prompts"))]
    print("Usage: claude [options] [command] [prompt]\n\nOptions:\n" + "\n".join("  " + flag + "   what it does" for flag in flags))
    sys.exit(0)
prompt = argv[argv.index("-p") + 1]
with open("@@LOG@@", "a") as log:
    log.write(json.dumps({"argv": argv, "cwd": os.getcwd(), "env_wait": os.environ.get("CLAUDE_CODE_PRINT_BG_WAIT_CEILING_MS"), "env": dict(os.environ)}) + "\n")
if prompt.startswith("Reply with the single word READY"):
    if scenario.get("probe") == "fail":
        print(json.dumps({"type": "result", "is_error": True, "subtype": "error_auth", "result": None}))
        sys.exit(1)
    tools = argv[argv.index("--tools") + 1].split(",") if "--tools" in argv and argv[argv.index("--tools") + 1] else []
    print(json.dumps({"type": "system", "subtype": "init", "session_id": "probe", "permissionMode": argv[argv.index("--permission-mode") + 1],
                      "mcp_servers": scenario.get("probe_mcp", []), "tools": tools, "skills": ["mach:belt"] if "--plugin-dir" in argv else []}))
    print(json.dumps({"type": "result", "is_error": False, "subtype": "success", "result": "READY", "session_id": "probe"}))
    sys.exit(0)
args = json.loads(re.search(r"with args (\{.*?\})\. Use the Workflow tool", prompt).group(1))
session = argv[argv.index("--session-id") + 1]
print(json.dumps({"type": "system", "subtype": "init", "session_id": session}), flush=True)
tickets = []
for ticket in args["tickets"]:
    plan = scenario.get("tickets", {}).get(ticket, scenario.get("default", {}))
    for denied in plan.get("deny", []):
        print(json.dumps({"type": "system", "subtype": "permission_denied", "tool_name": denied["tool_name"], "tool_input": denied.get("tool_input")}), flush=True)
    if plan.get("hang"):
        time.sleep(600)
    if plan.get("hold"):  # run until the test says it may end, however slow the machine is
        deadline = time.time() + 300
        while not os.path.exists(plan["hold"]) and time.time() < deadline:
            time.sleep(0.05)
    time.sleep(plan.get("sleep", 0))
    if plan.get("stage"):
        path = os.path.join(".factory", "worktrees", ticket, "cell.json")
        cell = json.load(open(path))
        cell["stage"] = plan["stage"]
        json.dump(cell, open(path, "w"))
        repo = os.path.join(".factory", "worktrees", ticket, "repo")  # a station that got this far has built something
        built = os.path.join(repo, ticket.lower() + ".py")
        if not os.path.exists(built):
            open(built, "w").write("print('built')\n")
            import subprocess
            subprocess.run(["git", "add", "-A"], cwd=repo, capture_output=True)
            subprocess.run(["git", "-c", "user.name=line", "-c", "user.email=line@example.com", "-c", "commit.gpgsign=false", "commit", "-q", "-m", "build"], cwd=repo, capture_output=True)
    if plan.get("refuse"):  # the build station refused a task: build.json and the cell's lifecycle log say so, as build.py writes them
        cell_dir = os.path.join(".factory", "worktrees", ticket)
        json.dump({"tasks": [{"id": "T01", "kind": "test", "status": "done"}, {"id": plan["refuse"], "kind": "impl", "status": "pending"}]},
                  open(os.path.join(cell_dir, "build.json"), "w"))
        with open(os.path.join(cell_dir, "lifecycle.jsonl"), "a") as log:
            log.write(json.dumps({"v": 1, "type": "gate.evaluated", "station": "build", "ticket_id": ticket, "execution_id": os.environ.get("MACH_EXECUTION_ID"),
                                  "data": {"gate": "build.green", "outcome": "refuse", "reason_code": "suite-red", "task": plan["refuse"]}}) + "\n")
    if plan.get("complete"):  # build tasks this run completed, in the cell or in a lane: the lifecycle log says so, as build.py writes it
        cell_dir = os.path.join(".factory", "worktrees", ticket)
        json.dump({"tasks": [{"id": "T%02d" % n, "kind": "impl", "status": "pending"} for n in range(1, 9)], "lanes": {"state": "open", "lanes": []}},
                  open(os.path.join(cell_dir, "build.json"), "w"))
        with open(os.path.join(cell_dir, "lifecycle.jsonl"), "a") as log:
            for task in plan["complete"]:
                log.write(json.dumps({"v": 1, "type": "build.task_completed", "station": "build", "ticket_id": ticket, "execution_id": os.environ.get("MACH_EXECUTION_ID"),
                                      "data": {"task": task, "kind": "impl", "step": "green", "lane": "L1"}}) + "\n")
    if plan.get("ask"):  # a relay inside the run asks the belt script about tickets, with the run's own environment
        import subprocess
        answers = {}
        for name, command in plan["ask"].items():
            done = subprocess.run([sys.executable, plan["run_py"], "--project", ".", *command], capture_output=True, text=True)
            answers[name] = {"code": done.returncode, "out": done.stdout, "err": done.stderr}
        json.dump(answers, open(plan["answers"], "w"))
    if plan.get("vanish"):
        os._exit(7)
    tickets.append({"ticket": ticket, "outcome": plan.get("outcome", "stopped"), "stage": plan.get("stage", ""), "waiting_for": "merge"})
result = {"type": "result", "subtype": "success" if not plan.get("is_error") else "error_during_execution", "is_error": bool(plan.get("is_error")),
          "session_id": session, "total_cost_usd": plan.get("cost", 0.5), "permission_denials": [],
          "result": json.dumps({"tickets": tickets, "waiting_on_a_person": [], "finished": [], "problems": []})}
print(json.dumps(result), flush=True)
if plan.get("kill"):  # ended by a signal, as when a person or the OS kills Claude Code
    import signal
    os.kill(os.getpid(), signal.SIGKILL)
sys.exit(plan.get("exit", 0))
'''
OS_ADDED_ENV = {"__CF_USER_TEXT_ENCODING"}  # macOS adds this to every process itself; it is not passed by the wrapper
FAKE_LAUNCHCTL = r'''#!/usr/bin/env python3
import json, os, sys
with open(os.environ["FAKE_LAUNCHCTL_LOG"], "a") as log:
    log.write(json.dumps(sys.argv[1:]) + "\n")
'''


class Base(IntakeBase):
    def setUp(self):
        super().setUp()
        self.bin = self.root / "bin"
        self.scenario = self.root / "claude-scenario.json"
        self.claude_log = self.root / "claude.log"
        self.launchctl_log = self.root / "launchctl.log"
        self.home = self.root / "home"
        # Writing the stand-ins below reads nothing from the environment, so it is set first; git then runs with this HOME as before.
        os.environ.update({"FAKE_CLAUDE_SCENARIO": str(self.scenario), "FAKE_CLAUDE_LOG": str(self.claude_log),
                           "FAKE_LAUNCHCTL_LOG": str(self.launchctl_log), "HOME": str(self.home)})
        class_template.step(self, "supervisor", self.root, self.stand_ins)
        self.addCleanup(self.end_executions)
        # No test starts a detached supervisor or shows a real banner: the start is recorded, the banner's runner shows nothing,
        # the Claude Code session is a stand-in number, and a subprocess a test runs cannot start one either (MACH_FACTORY_NO_START).
        self.detached = []
        self.session = 777001
        os.environ[service.NO_START_ENV] = "1"

        def start_detached(root, run_script, **how):
            self.detached.append((Path(root), Path(run_script)))
            self.how = how
            return 424242

        for target, attribute, value in ((service, "start_detached", start_detached), (notify, "run_osascript", lambda argv, timeout: (True, None)),
                                         (service, "find_session_pid", lambda start=None: self.session)):
            patcher = mock.patch.object(target, attribute, value)
            patcher.start()
            self.addCleanup(patcher.stop)

    def stand_ins(self):
        """The stand-ins for Claude Code and launchctl, a home folder, and the Factory's settings; files only."""
        for name, text in (("claude", FAKE_CLAUDE.replace("@@SCENARIO@@", str(self.scenario)).replace("@@LOG@@", str(self.claude_log))), ("launchctl", FAKE_LAUNCHCTL)):
            path = self.bin / name
            path.write_text(text.replace("#!/usr/bin/env python3", "#!" + sys.executable, 1))
            path.chmod(path.stat().st_mode | stat.S_IEXEC)
        self.home.mkdir()
        for clone in (self.eng, self.a, self.b):  # HOME moved, so each clone carries its own identity
            git(clone, "config", "commit.gpgsign", "false")
        self.claude({"default": {"stage": "approved"}})
        self.config(build={"require_audit": False})

    # ---- helpers ----

    def claude(self, scenario):
        self.scenario.write_text(json.dumps(scenario))

    def config(self, **sections):
        path = self.eng / ".factory/config.json"
        data = json.loads(path.read_text())
        data.update(sections)
        path.write_text(json.dumps(data))

    def calls(self, runs_only=True):
        if not self.claude_log.exists():
            return []
        found = [json.loads(line) for line in self.claude_log.read_text().splitlines()]
        return [call for call in found if not runs_only or "READY" not in call["argv"][1]]

    def run_factory(self, *argv, project=None):
        out, err = io.StringIO(), io.StringIO()
        with redirect_stdout(out), redirect_stderr(err):
            code = run.main(["--project", str(project or self.eng), "factory", *argv])
        return code, out.getvalue(), err.getvalue()

    def factory(self, *argv, project=None):
        code, out, err = self.run_factory(*argv, project=project)
        self.assertEqual(code, 0, err + out)
        return json.loads(out)

    def refused_factory(self, *argv):
        code, out, err = self.run_factory(*argv)
        self.assertEqual(code, 1, out)
        return err + out

    def enable(self, *flags, autonomy="supervised"):
        # The same step from the same folder is run once per class; later tests get a copy of what it left.
        return class_template.step(self, "enable " + json.dumps([flags, autonomy]), self.root, lambda: self._enable(*flags, autonomy=autonomy))

    def _enable(self, *flags, autonomy="supervised"):
        done = self.factory("enable", "--autonomy", autonomy, *flags)  # one step (M23)
        self.assertTrue(done.get("enabled"), json.dumps(done))
        return done

    def tick(self):
        return self.factory("tick")

    def local(self, name):
        return self.eng / ".factory/local" / name

    def executions(self):
        return self.ledger()["supervisor"]["executions"]

    def wait(self, seconds=30):
        """Until every started execution has left a result."""
        deadline = time.time() + seconds
        while time.time() < deadline:
            live = [key for key, record in self.executions().items() if record["state"] in ("claimed", "started")
                    and not (self.local("executions") / key / "result.json").exists()]
            if not live:
                return
            time.sleep(0.1)
        self.fail("executions did not end: " + ", ".join(live))

    def end_executions(self):
        """Leave no stand-in process behind, whatever state a test ended in."""
        folder = self.local("executions")
        pids = []
        try:
            pids += [record.get("wrapper_pid") for record in self.executions().values()]
        except (OSError, ValueError, KeyError):
            pass
        for started in folder.glob("*/started.json") if folder.is_dir() else []:
            data = json.loads(started.read_text())
            pids += [data.get("child_pid"), data.get("wrapper_pid")]
        for home in folder.glob("*") if folder.is_dir() else []:
            if (home / "result.json").exists():
                continue
            for pid in pids:
                if isinstance(pid, int) and (executor.alive(pid, home.name) or "claude" in executor.command_of(pid)):
                    try:
                        os.kill(pid, signal.SIGKILL)
                    except OSError:
                        pass
        deadline = time.time() + 5
        while time.time() < deadline and any(isinstance(pid, int) and supervisor.pid_alive(pid) and "factory exec" in executor.command_of(pid) for pid in pids):
            time.sleep(0.1)

    def kinds(self, since=0):
        return [event["type"] for event in self.events(since)]

    def supervised(self, *flags):
        """SLICE-001 in a ready folder on the shared branch, and Supervised Autopilot enabled."""
        self.first()
        return self.enable(*flags)


class ActivationTest(Base):
    def test_a_fresh_clone_is_disabled_and_asking_changes_nothing(self):
        self.first()
        (self.a / ".factory").mkdir()
        for project in (self.eng, self.a):
            for _ in range(2):
                status = self.factory("status", project=project)
                self.assertEqual((status["factory"], status["enabled_here"], status["policy"], status["factory_started"]), ("disabled", False, None, False))
            self.assertFalse((project / ".factory/local").exists())
            self.assertEqual(policy.read(project)["source"], "default-disabled")
        self.assertEqual(self.tick()["state"], "disabled")
        self.assertEqual(self.calls(runs_only=False), [])
        self.assertEqual(self.tickets(), [])  # a disabled Factory does not even take work in
        self.assertFalse((self.eng / ".factory/intake").exists())

    def test_enable_is_one_step_and_says_what_it_allows(self):
        """M23 2.1: no code, no second acceptance, no backlog question. The checks run; then the authorization is written."""
        self.first()
        done = self.factory("enable", "--max-parallel", "1")
        self.assertEqual((done["enabled"], done["updated"], done["factory"], done["factory_started"]), (True, False, "supervised", True))  # it starts the supervisor (M23 2.4)
        summary = done["summary"]
        self.assertEqual((summary["autonomy"], summary["limits"]["max_parallel"], summary["limits"]["max_budget_usd_per_run"]), ("supervised", 1, None))
        self.assertIn("Low and Medium risk merge once review approves", summary["merges"])
        self.assertIn("No spending limit", summary["spending"])
        self.assertIn(f"Bash({sys.executable} *)", summary["tools_each_execution_may_use"])
        self.assertIn("run this repository's tests", summary["runs_repository_code"])
        self.assertIn("restricted mode", summary["execution_boundary"])
        self.assertIn("not a sandbox", summary["execution_boundary"])
        self.assertIn("no operating-system sandbox", " ".join(summary["what_an_execution_can_do"]))
        self.assertIn("/mach stop", summary["stop"])
        ready = next(item for item in done["checks"] if item["check"] == "claude_ready")
        self.assertIn("inside the execution boundary", ready["detail"])  # the probe ran with the execution's own flags
        pol = done["policy"]
        self.assertEqual((pol["limits"]["max_parallel"], pol["allow_merge"], pol["enabled_by"], pol["max_risk"]), (1, True, "Erin Engineer", "High"))
        stored = json.loads(self.local("runner.json").read_text())
        self.assertNotIn("execution_risk_accepted", stored)
        self.assertNotIn("max_budget_usd_per_run", stored["limits"])
        self.assertEqual(stat.S_IMODE(self.local("runner.json").stat().st_mode), 0o600)
        self.assertEqual(subprocess.run(["git", "status", "--porcelain"], cwd=str(self.eng), capture_output=True, text=True).stdout, "")  # never visible to Git
        # factory start (= enable) starts a supervisor that outlives the session.
        self.assertEqual((done["supervisor"], self.detached, self.how), ("started", [(self.eng, SCRIPTS / "run.py")], {"lifetime": "background", "started_by": "factory start"}))
        self.assertIn("also after Claude Code closes", done["in_words"])
        self.assertTrue(done["next"].startswith("The Factory is on for this machine only"), done["next"])
        self.assertIn("ends the Factory: running work stops where it is. /mach pull or /mach factory start starts it again.", summary["stop"])
        # Run again, it changes only what was asked for and keeps the runner's identity.
        again = self.factory("enable", "--budget-per-day", "50", "--no-merge")
        self.assertEqual((again["updated"], again["policy"]["runner_id"], again["policy"]["limits"]["max_parallel"], again["policy"]["limits"]["max_budget_usd_per_day"],
                          again["policy"]["allow_merge"]), (True, pol["runner_id"], 1, 50, False))
        self.assertIn("Never merges", again["summary"]["merges"])
        self.assertEqual(self.kinds().count("factory.activated"), 2)
        for flag in ("--confirm", "--accept-execution-risk", "--include-backlog", "--exclude-backlog", "--allow-merge"):
            with self.subTest(removed=flag), redirect_stderr(io.StringIO()), self.assertRaises(SystemExit) as refused:
                run.main(["--project", str(self.eng), "factory", "enable", flag, *(["abc"] if flag == "--confirm" else [])])
            self.assertEqual(refused.exception.code, 2)

    def test_a_code_left_by_an_earlier_version_is_removed_and_never_read(self):
        self.first()
        self.local("pending-enable.json").parent.mkdir(parents=True, exist_ok=True)
        self.local("pending-enable.json").write_text(json.dumps({"code": "abc123", "request": {"autonomy": "observe"}}))
        self.factory("enable")
        self.assertFalse(self.local("pending-enable.json").exists())
        self.assertEqual(policy.read(self.eng)["autonomy"], "supervised")

    def test_a_failing_check_enables_nothing_and_says_which(self):
        self.first()
        cases = [
            (lambda: self.config(build={"require_audit": True}), "audit", "no readiness audit report"),
            (lambda: self.claude({"probe": "fail"}), "claude_ready", "reported an error"),
            # A Claude Code without restricted mode cannot keep the person's own settings, plugins and MCP servers out of a run.
            (lambda: self.claude({"help": "old"}), "claude_ready", "lacks --restricted, --permission-prompts"),
            (lambda: self.claude({"probe_mcp": [{"name": "gmail", "status": "connected"}]}), "claude_ready", "MCP servers were loaded"),
            (lambda: self.config(review={"security_veto": False}), "security_review", "could be outvoted"),
            # M7: tracked settings that take the security seat off a Medium or High panel, or the person off High risk.
            (lambda: self.config(review={"medium": {"reviewers": 1}}), "security_review", "review.medium.reviewers is 1: Medium-risk tickets would be reviewed without the security seat"),
            (lambda: self.config(review={"high": {"reviewers": 1}}), "security_review", "review.high.reviewers is 1"),
            (lambda: self.config(review={"high": {"human_approval": False}}), "security_review", "a person can still run that ticket by hand"),
            # Secrets and dependency scan: switching it off in tracked settings refuses unattended work too.
            (lambda: self.config(security={"scan": {"enabled": False}}), "security_review", "security.scan.enabled is false"),
            (lambda: self.config(factory={"supervisor": False}), "project_allows", "not allowed here"),
        ]
        # Each case starts from the same tracked settings: a section one case breaks (security, say) must not carry into the next.
        settings = (self.eng / ".factory/config.json").read_text()
        for break_it, name, words in cases:
            with self.subTest(check=name):
                (self.eng / ".factory/config.json").write_text(settings)
                self.config(build={"require_audit": False}, review={}, factory={"max_parallel": 3})
                self.claude({"default": {"stage": "approved"}})
                break_it()
                code, out, _ = self.run_factory("enable")
                asked = json.loads(out)
                self.assertEqual((code, asked["ready"], asked["enabled"]), (1, False, False))
                self.assertEqual([item["check"] for item in asked["failed"]], [name])
                self.assertIn(words, asked["failed"][0]["detail"])
                self.assertEqual(asked["why"], asked["failed"][0]["detail"])
                self.assertFalse(self.local("runner.json").exists())
        # A supervisor already running here is not a failure: it is woken.
        (self.eng / ".factory/config.json").write_text(settings)
        self.config(build={"require_audit": False}, review={}, factory={"max_parallel": 3})
        self.local("supervisor.json").parent.mkdir(parents=True, exist_ok=True)
        self.local("supervisor.json").write_text(json.dumps({"instance": "other", "runner_id": "r", "pid": os.getpid(), "host": supervisor.platform.node(),
                                                             "heartbeat_at": "x", "expires_at": "2099-01-01T00:00:00Z"}))
        done = self.factory("enable")
        ownership = next(item for item in done["checks"] if item["check"] == "ownership")
        self.assertEqual((done["enabled"], ownership["required"]), (True, False))
        self.assertIn("it is woken", ownership["detail"])

    def test_wrong_branch_and_bad_limits(self):
        self.first()
        self.assertIn("must be a number from 1 to 8", self.refused_factory("enable", "--max-parallel", "50"))
        git(self.eng, "switch", "-q", "-c", "elsewhere")
        asked = json.loads(self.run_factory("enable", "--autonomy", "supervised")[1])
        self.assertEqual([item["check"] for item in asked["failed"]], ["checkout"])

    def test_work_already_here_is_the_supervisors_to_take_in(self):
        """No backlog question: ready work that was here before the Factory was turned on is the supervisor's like any other."""
        self.first()
        done = self.enable()
        self.assertEqual(done["policy"]["excluded_slices"], [])
        report = self.tick()
        self.assertEqual(report["dispatched"], [{"slice_id": "SLICE-001", "ticket_id": "LOCAL-001"}])
        self.wait()

    def test_authorization_does_not_travel(self):
        self.supervised()
        good = self.local("runner.json").read_text()
        # Copied to a product manager's clone of the same repository, on the same machine.
        (self.a / ".factory/local").mkdir(parents=True)
        (self.a / ".factory/local/runner.json").write_text(good)
        os.chmod(str(self.a / ".factory/local/runner.json"), 0o600)
        read = policy.read(self.a)
        self.assertEqual((read["enabled"], read["source"]), (False, "invalid-file"))
        self.assertIn("different folder", read["problems"][0])
        self.assertEqual(self.factory("status", project=self.a)["factory"], "disabled")
        cases = {"another machine": lambda d: d.update(machine="someone-elses-macbook"), "version": lambda d: d.update(schema_version=1),
                 "every shell command": lambda d: d.update(allowed_tools=["Bash"]), "limit": lambda d: d["limits"].update(max_parallel=99),
                 "autonomy": lambda d: d.update(autonomy="extended")}
        for words, change in cases.items():
            with self.subTest(words=words):
                data = json.loads(good)
                change(data)
                self.local("runner.json").write_text(json.dumps(data))
                read = policy.read(self.eng)
                self.assertEqual((read["enabled"], read["source"]), (False, "invalid-file"), words)
                self.assertEqual(self.tick()["state"], "disabled")
        self.local("runner.json").write_text(good)
        os.chmod(str(self.local("runner.json")), 0o664)
        self.assertIn("other users", policy.read(self.eng)["problems"][0])
        os.chmod(str(self.local("runner.json")), 0o600)
        self.assertTrue(policy.read(self.eng)["enabled"])
        self.assertEqual(self.calls(), [])

    def test_product_studio_cannot_activate_the_factory(self):
        """A product manager's whole workflow, including marking a slice ready on GitHub, leaves every machine's Factory as it was."""
        self.set_gh(me="ada-pm")
        self.project_and_epic(self.b)
        self.drafted(self.b)
        self.assertEqual(self.ok(self.b, "slice", "ready", "SLICE-001")["saved_to"], "github")
        self.ok(self.b, "refresh")
        self.first()
        (self.a / ".factory").mkdir(exist_ok=True)
        for project in (self.a, self.b):
            self.assertFalse((project / ".factory/local").exists())
            self.assertEqual(self.factory("status", project=project)["factory"], "disabled")
        tracked = git(self.origin, "ls-tree", "-r", "--name-only", "main").split()
        self.assertEqual([name for name in tracked if ".factory/local" in name or "runner" in name], [])
        studio_sources = "".join((ROOT / "skills/studio/scripts" / name).read_text() for name in ("studio.py", "collab.py"))
        for word in ("policy.py", "import policy", "activation", "factory enable", ".factory/local"):
            self.assertNotIn(word, studio_sources)


class ExecutionRiskTest(Base):
    """M7 T2, changed by M23 2.1: what an execution can do is said in plain words; no separate acceptance is written or required."""

    def rewrite(self, change):
        data = json.loads(self.local("runner.json").read_text())
        change(data)
        self.local("runner.json").write_text(json.dumps(data))
        os.chmod(str(self.local("runner.json")), 0o600)

    def test_an_older_authorization_reads_with_or_without_an_acceptance(self):
        """M23 2.1: execution_risk_accepted is no longer written or required; a file from before that still has it reads."""
        self.supervised()
        self.rewrite(lambda d: d.update(execution_risk_accepted={"accepted": True, "by": "x", "at": "2026-01-01T00:00:00Z", "tools_digest": "0" * 64}))
        self.assertEqual(policy.read(self.eng)["source"], "local-file")
        self.rewrite(lambda d: d["limits"].update(max_budget_usd_per_run=25, max_budget_usd_per_day=None, max_runs_per_day=20))
        read = policy.read(self.eng)
        self.assertEqual((read["source"], read["limits"]["max_budget_usd_per_run"], "max_budget_usd_per_day" in read["limits"]), ("local-file", 25, False))
        self.rewrite(lambda d: d["allowed_tools"].append("Bash"))
        self.assertIn("every shell command", policy.read(self.eng)["problems"][0])

    def test_observe_starts_no_agent(self):
        self.first()
        done = self.factory("enable", "--autonomy", "observe")
        self.assertEqual((done["factory"], done["summary"]["tools_each_execution_may_use"]), ("observe", []))
        self.assertEqual(policy.read(self.eng)["source"], "local-file")

    def test_the_statement_follows_the_tool_list(self):
        self.assertEqual(policy.execution_risk(["Read", "Bash(git status *)"])["unrestricted_tools"], [])
        self.assertIn("run these commands as this user: Bash(git status *)", policy.execution_risk(["Read", "Bash(git status *)"])["statement"][0])
        for tool in ("Bash(python3 *)", "Bash(/usr/bin/env *)", "Bash(node *)", "Bash(bash *)"):
            self.assertEqual(policy.execution_risk(["Read", tool])["unrestricted_tools"], [tool], tool)


class RunnerFileOriginTest(Base):
    """M7 T1: no repository artifact can enable local execution. A runner.json Git knows about, a link, another
    user's file or a writable one reads as disabled; the preflight names it, and confirming never writes over a tracked one."""

    def test_a_runner_file_git_knows_about_is_refused_and_never_written_over(self):
        self.supervised()
        self.assertEqual(policy.read(self.eng)["source"], "local-file")
        git(self.eng, "add", "-f", ".factory/local/runner.json")  # in the index only: not yet committed
        read = policy.read(self.eng)
        self.assertEqual((read["enabled"], read["source"]), (False, "invalid-file"))
        self.assertIn("tracked by Git", read["problems"][0])
        self.assertEqual(self.tick()["state"], "disabled")
        with self.assertRaises(policy.PolicyError) as refused:
            policy.save(self.eng, {**read, "enabled": True})
        self.assertIn("git rm --cached .factory/local/runner.json", str(refused.exception))
        before = self.local("runner.json").read_text()
        code, out, _ = self.run_factory("enable", "--autonomy", "observe")
        asked = json.loads(out)
        self.assertEqual((code, asked["ready"]), (1, False))
        self.assertIn("local_policy_file", [item["check"] for item in asked["failed"]])
        self.assertIn("tracked by Git", json.dumps(asked["failed"]))
        self.assertEqual(self.local("runner.json").read_text(), before, "nothing was written over the tracked file")
        git(self.eng, "rm", "-q", "--cached", ".factory/local/runner.json")
        self.assertEqual(policy.read(self.eng)["source"], "local-file", "removed from Git, the person's own grant reads again")

    def test_a_link_or_a_writable_file_is_refused_and_the_preflight_says_which(self):
        self.supervised()
        good = self.local("runner.json").read_text()
        os.chmod(str(self.local("runner.json")), 0o620)
        self.assertIn("other users", policy.read(self.eng)["problems"][0])
        self.assertIn("other users", json.dumps(json.loads(self.run_factory("enable", "--autonomy", "observe")[1])["failed"]))
        self.local("runner.json").unlink()
        elsewhere = self.root / "runner-elsewhere.json"
        elsewhere.write_text(good)
        os.chmod(str(elsewhere), 0o600)
        self.local("runner.json").symlink_to(elsewhere)
        self.assertIn("symbolic link", policy.read(self.eng)["problems"][0])
        self.assertIn("symbolic link", json.dumps(json.loads(self.run_factory("enable", "--autonomy", "observe")[1])["failed"]))

    def test_another_users_file_is_refused(self):
        self.supervised()
        real = os.getuid
        try:
            policy.os.getuid = lambda: real() + 1  # simulated: the test cannot create a file owned by someone else
            self.assertIn("not owned by the current user", policy.read(self.eng)["problems"][0])
        finally:
            policy.os.getuid = real
        self.assertEqual(policy.read(self.eng)["source"], "local-file")


class CapacityReportTest(Base):
    """The limit on cells at once that the factory commands report is the one in force here, and a ready slice
    left waiting for a place is said to be held, with that reason. Neither changes what is dispatched."""

    def two_ready(self):
        self.first()
        self.publish(self.a, self.slice(self.a, "Second"))
        self.config(build={"require_audit": False}, factory={"max_parallel": 3})

    def test_disabled_status_shows_the_project_limit(self):
        self.two_ready()
        self.assertEqual(self.product("reconcile")["plan"]["limits"]["max_parallel"], 3)
        plan = self.factory("status")["plan"]
        self.assertEqual((plan["limits"], plan["max_parallel_from"]), ({"max_parallel": 3, "max_parallel_high": 3, "active": 0, "free": 3}, {"project": 3, "machine_policy": None, "in_force": 3}))
        self.assertEqual((plan["dispatchable"], plan["waiting_for_a_place"]), (["SLICE-001", "SLICE-002"], []))

    def test_supervised_reports_the_machine_cap_and_holds_the_slice_waiting_for_a_place(self):
        self.two_ready()
        self.enable("--max-parallel", "1")
        report = self.tick()
        self.assertEqual([item["slice_id"] for item in report["dispatched"]], ["SLICE-001"])  # one place, one dispatch: unchanged
        self.assertIn({"slice_id": "SLICE-002", "why": "it is ready and waits for a free place: 0 of 1 in use"}, report["held"])
        self.assertEqual(report["limits"], {"max_parallel": 1, "max_parallel_high": 1, "active": 0, "free": 1})
        decided = [event for event in self.events() if event["type"] == "scheduling.decided"][-1]
        self.assertIn({"slice_id": "SLICE-002", "why": "it is ready and waits for a free place: 0 of 1 in use"}, decided["data"]["held"])
        plan = self.factory("status")["plan"]
        self.assertEqual((plan["limits"], plan["max_parallel_from"]), ({"max_parallel": 1, "max_parallel_high": 1, "active": 1, "free": 0}, {"project": 3, "machine_policy": 1, "in_force": 1}))
        self.assertEqual((plan["dispatchable"], plan["waiting_for_a_place"]), ([], ["SLICE-002"]))
        self.wait()
        report = self.tick()
        self.assertEqual(report["dispatched"], [])
        self.assertIn({"slice_id": "SLICE-002", "why": "it is ready and waits for a free place: 1 of 1 in use"}, report["held"])
        self.assertEqual(self.tickets(), ["LOCAL-001", "LOCAL-002"])
        self.assertFalse((self.eng / ".factory/worktrees/LOCAL-002").exists(), "nothing beyond the limit was dispatched")

    def test_observe_mode_says_which_slices_wait_for_a_place(self):
        self.two_ready()
        self.enable("--max-parallel", "1", autonomy="observe")
        report = self.tick()
        self.assertEqual(report["held"], [{"slice_id": "SLICE-001", "why": "the Factory is in observe mode, which never starts work"},
                                          {"slice_id": "SLICE-002", "why": "it is ready and waits for a free place: 0 of 1 in use"}])
        self.assertEqual(self.calls(runs_only=False), [])


class ObserveTest(Base):
    def test_observe_discovers_and_plans_and_never_starts_an_agent(self):
        self.first()
        done = self.enable(autonomy="observe")
        self.assertEqual(done["policy"]["allowed_tools"][0], "Workflow")
        self.assertEqual(self.calls(runs_only=False), [])  # observe does not even need Claude to answer
        for _ in range(3):
            report = self.tick()
            self.assertEqual((report["state"], report["dispatched"], report["started"], report["factory_started"]), ("observe", [], [], False))
        self.assertEqual(self.tickets(), ["LOCAL-001"])
        self.assertEqual(report["held"], [{"slice_id": "SLICE-001", "why": "the Factory is in observe mode, which never starts work"}])
        self.assertFalse((self.eng / ".factory/worktrees").exists())
        self.assertEqual(self.calls(runs_only=False), [])
        self.assertEqual(self.kinds().count("scheduling.decided"), 1)  # said once, not on every pass
        self.assertEqual(self.factory("status")["plan"]["dispatchable"], ["SLICE-001"])


class SupervisedTest(Base):
    def test_supervised_runs_approved_eligible_work_and_stops_at_the_gate(self):
        self.supervised()
        report = self.tick()
        self.assertEqual((report["state"], report["factory_started"]), ("supervised", True))
        self.assertEqual(report["dispatched"], [{"slice_id": "SLICE-001", "ticket_id": "LOCAL-001"}])
        self.assertEqual([(item["ticket_id"], item["started"]) for item in report["started"]], [("LOCAL-001", True)])
        self.wait()
        call = self.calls()[0]
        argv = call["argv"]
        self.assertEqual((Path(call["cwd"]).resolve(), call["env_wait"]), (self.eng.resolve(), "0"))
        # Merging is the project's to decide (M23 2.3): the run is not stopped before the merge station.
        self.assertEqual(argv[1], 'Run the workflow named mach:belt with args {"tickets": ["LOCAL-001"]}. Use the Workflow tool. '
                                  "When it has finished, reply with only the JSON it returned. If you are refused, say so and stop.")
        self.assertEqual(argv[argv.index("--permission-mode") + 1], "default")  # the tool list is a real limit, whatever this machine's own settings
        self.assertEqual(argv[argv.index("--output-format") + 1], "stream-json")
        self.assertNotIn("--max-budget-usd", argv)  # no spending limit was set, so none is passed (M23 2.1)
        # The person's own settings, plugins, MCP servers and hooks stay out; MACH (here, this repository as a plugin) is the only plugin.
        self.assertEqual(argv[argv.index("-p") + 2:argv.index("--session-id")],
                         ["--output-format", "stream-json", "--verbose", "--restricted", "--strict-mcp-config", "--plugin-dir", str(ROOT),
                          "--permission-mode", "default", "--permission-prompts", "none", "--tools", "Workflow,Skill,Agent,Read,Write,Edit,Glob,Grep,Bash",
                          "--add-dir", str(ROOT), "--disallowedTools", f"Edit(/{ROOT}/**)", f"Edit(/{self.eng}/.factory/local/**)", f"Edit(/{self.eng}/.claude/**)"])
        tools = argv[argv.index("--allowedTools") + 1:]
        self.assertEqual(tools, policy.read(self.eng)["allowed_tools"])  # exactly what the person consented to, and last
        self.assertIn(f"Bash({sys.executable} *)", tools)
        self.assertFalse([part for part in argv if "dangerously" in part or part in ("Bash", "Bash(*)", "bypassPermissions", "--bare", "--setting-sources")])
        allowed_env = set(executor.PASSED_ENV) | set(executor.PROXY_ENV) | set(executor.ENV) | {executor.EXECUTION_ENV}
        self.assertTrue(set(call["env"]) - OS_ADDED_ENV <= allowed_env, sorted(call["env"]))
        self.assertEqual((call["env"]["HOME"], call["env"]["GIT_TERMINAL_PROMPT"]), (str(self.home), "0"))
        record = list(self.executions().values())[0]
        # M6.1: the run carries its own execution ID, so the station scripts it starts stamp their lifecycle records with it.
        self.assertEqual(call["env"][executor.EXECUTION_ENV], record["execution_id"])
        self.assertEqual(argv[argv.index("--session-id") + 1], record["session_id"])
        self.assertEqual((record["stage_at_start"], record["action_at_start"], record["until"], record["attempt"], record["budget_usd"]), ("spec-ready", "plan", None, 1, None))
        # The next pass reads the cell's own record of where the ticket stands.
        report = self.tick()
        self.assertEqual(report["recovered"], [{"execution_id": record["execution_id"], "ticket_id": "LOCAL-001", "found": "ended"}])
        self.assertEqual((report["started"], report["running"], report["needs_person"]), ([], [], ["SLICE-001"]))
        record = list(self.executions().values())[0]
        self.assertEqual((record["state"], record["how"], record["stage_at_end"], record["next_at_end"], record["moved"], record["cost_usd"]),
                         ("finished", "exited", "approved", "stop", True, 0.5))
        kinds = self.kinds()
        for kind in ("factory.activated", "revision.discovered", "intake.validated", "slice.materialized", "work.scheduled", "scheduling.decided",
                     "work.claimed", "execution.started", "station.observed", "execution.completed", "human.required"):
            self.assertIn(kind, kinds)
        self.assertLess(kinds.index("work.claimed"), kinds.index("execution.started"))  # claimed, durably, before anything ran
        scheduled = next(e for e in self.events() if e["type"] == "work.scheduled")
        self.assertEqual((scheduled["source"], scheduled["data"]["by"], scheduled["runner_id"]), ("supervisor", "supervisor", policy.read(self.eng)["runner_id"]))
        completed = next(e for e in self.events() if e["type"] == "execution.completed")
        self.assertEqual((completed["execution_id"], completed["data"]["stage"], completed["data"]["waiting_for"], completed["refs"]["cell"]),
                         (record["execution_id"], "approved", "merge", ".factory/worktrees/LOCAL-001/cell.json"))
        # Further passes do nothing: the ticket waits for a person to merge it.
        for _ in range(2):
            self.assertEqual(self.tick()["started"], [])
        self.assertEqual(len(self.calls()), 1)

    def test_an_approved_ticket_waits_for_a_person_to_merge_and_is_said_once(self):
        """Where the project lets the line merge, an unattended run still stops before merging when this machine says --no-merge."""
        self.first()
        self.config(build={"require_audit": False}, merge={"mode": "auto", "method": "local"})
        self.enable("--no-merge")
        self.claude({"default": {"stage": "approved", "deny": [{"tool_name": "Bash", "tool_input": {"command": "cd /tmp && ls"}}]}})
        self.tick()
        self.wait()
        seq = len(self.events())
        for _ in range(3):
            report = self.tick()
            self.assertEqual(report["started"], [])
            self.assertEqual(report["held"], [{"ticket_id": "LOCAL-001", "slice_id": "SLICE-001", "why": "it is approved and waits for a person to merge it"}])
        self.assertEqual(run.next_step(run.Project(self.eng), "LOCAL-001", True)["action"], "merge")  # the project would have merged it
        self.assertEqual((len(self.calls()), len(self.executions())), (1, 1))  # no claim is made and thrown away on every pass
        told = [e for e in self.events(seq) if e["type"] == "human.required"]
        self.assertEqual([e["data"]["reason"] for e in told], ["It is approved. This machine does not merge unattended, so a person merges it."])
        completed = next(e for e in self.events() if e["type"] == "execution.completed")
        self.assertEqual(completed["data"]["refused_tools"], ["Bash: cd"])  # refusals the workers got past are reported, not hidden
        self.assertEqual(self.ledger()["supervisor"]["parked"], {})

    def test_repeated_passes_and_notifications_never_duplicate_work(self):
        self.supervised("--hooks")
        release = self.root / "release-the-run"
        self.claude({"default": {"hold": str(release), "stage": "approved"}})
        for _ in range(5):
            self.assertEqual(self.run_factory("wake", "--event", "post-merge")[0], 0)
        first = self.tick()
        for _ in range(3):
            again = self.tick()
            self.assertEqual((again["dispatched"], again["started"], again["running"]), ([], [], ["LOCAL-001"]))
            self.factory("status")
        release.touch()
        self.wait(120)
        for _ in range(2):
            self.tick()
        self.assertEqual((self.tickets(), len(self.executions()), len(self.calls())), (["LOCAL-001"], 1, 1))
        self.assertEqual(git(self.eng, "worktree", "list").count("\n"), 2)
        kinds = self.kinds()
        self.assertEqual((kinds.count("slice.materialized"), kinds.count("work.scheduled"), kinds.count("execution.started")), (1, 1, 1))
        self.assertEqual(len(first["started"]), 1)

    def test_missing_audit_policy_or_human_approval_prevents_dispatch(self):
        self.supervised()
        self.config(build={"require_audit": True})  # the audit report is missing
        report = self.tick()
        self.assertEqual((report["dispatched"], report["started"]), ([], []))
        self.assertIn("the readiness audit is missing", report["held"][0]["why"])
        self.assertFalse((self.eng / ".factory/worktrees").exists())
        self.config(build={"require_audit": False})
        self.claude({"default": {"stage": "awaiting-human"}})
        self.tick()
        self.wait()
        report = self.tick()  # the panel approved a change that needs a person: the supervisor never approves for them
        self.assertEqual((report["started"], report["needs_person"]), ([], ["SLICE-001"]))
        self.assertEqual(self.cell("LOCAL-001")["stage"], "awaiting-human")
        self.assertEqual(len(self.calls()), 1)
        self.local("runner.json").unlink()
        self.assertEqual(self.tick()["state"], "disabled")
        self.assertEqual(len(self.calls()), 1)

    def test_only_the_dispatch_gate_admits_work(self):
        self.first()
        self.product("intake")
        _, line = run.factory(run.Project(self.eng))
        sup = supervisor.Supervisor(self.eng, {}, line, next_step=lambda t: {}, audit=lambda: {"state": "off"}, git=run.git, run_script=SCRIPTS / "run.py", workflow="mach:belt")
        self.assertEqual(sup.authorize({}), (False, "the Factory is not enabled on this machine"))
        with self.assertRaises(intake.IntakeError):
            line.dispatch(["SLICE-001"], by="supervisor", authorize=sup.authorize)
        self.assertFalse((self.eng / ".factory/worktrees").exists())

    def test_the_engineers_own_tickets_are_left_alone_and_manual_work_still_works(self):
        self.first()
        self.product("intake")
        self.product("dispatch", "SLICE-001")  # by hand, before the Factory is enabled
        step = run.next_step(run.Project(self.eng), "LOCAL-001", True)
        self.enable()
        report = self.tick()
        self.assertEqual(report["started"], [])
        self.assertEqual(report["held"], [{"ticket_id": "LOCAL-001", "slice_id": "SLICE-001", "why": "an engineer is moving this ticket by hand"}])
        self.assertEqual(self.calls(), [])
        self.assertEqual(run.next_step(run.Project(self.eng), "LOCAL-001", True), step)  # the station state machine is untouched
        out = io.StringIO()
        with redirect_stdout(out):
            run.main(["--project", str(self.eng), "status"])
        self.assertEqual(json.loads(out.getvalue())["ready_to_run"], ["LOCAL-001"])

    def test_carry_on_gives_released_tickets_to_the_supervisor_and_starts_or_wakes_it(self):
        """activation.carry_on, as a recorded decision calls it: a ticket a person released becomes the supervisor's even if an
        engineer dispatched it, and the supervisor is started detached (here: recorded) or woken."""
        self.first()
        self.product("intake")
        self.product("dispatch", "SLICE-001")  # by hand
        project = run.Project(self.eng)
        ctx = run.factory_context(project)
        off = activation.carry_on(ctx, tickets=["LOCAL-001"])
        self.assertEqual((off["supervisor"], off["given"]), ("none", []))
        self.assertIn("/mach pull turns it on", off["why_not"])
        self.assertEqual(self.ledger()["slices"]["SLICE-001"]["owner"], "engineer")
        self.enable()
        before = len(self.detached)
        started = activation.carry_on(run.factory_context(run.Project(self.eng)), tickets=["LOCAL-001"])
        self.assertEqual((started["supervisor"], started["pid"], started["why_not"], started["given"], started["lifetime"]),
                         ("started", 424242, None, ["LOCAL-001"], "session"))
        self.assertEqual((self.detached[before:], self.how), ([(self.eng, SCRIPTS / "run.py")], {"lifetime": "session", "session_pid": self.session, "started_by": "pull"}))
        self.assertEqual(self.ledger()["slices"]["SLICE-001"]["owner"], "supervisor")
        self.assertEqual([item["ticket_id"] for item in self.tick()["started"]], ["LOCAL-001"])
        self.wait()
        self.local("supervisor.json").write_text(json.dumps({"instance": "live", "runner_id": "r", "pid": os.getpid(), "host": supervisor.platform.node(),
                                                             "started_at": "x", "heartbeat_at": "x", "expires_at": "2099-01-01T00:00:00Z"}))
        woken = activation.carry_on(run.factory_context(run.Project(self.eng)))
        self.assertEqual((woken["supervisor"], woken["pid"], "given" in woken, woken["already_running"]["lifetime"]), ("woken", os.getpid(), False, "background"))
        self.assertEqual(len(self.detached), before + 1)
        self.local("supervisor.json").unlink()
        # The Factory Floor's process has no session: it wakes a running supervisor and never starts one.
        self.assertEqual(activation.carry_on(run.factory_context(run.Project(self.eng)), start=False),
                         {"supervisor": "none", "pid": None, "why_not": "No Factory is running here. /mach pull in Claude Code carries it on."})
        self.session = None
        self.assertIn("this conversation runs the Factory", activation.carry_on(run.factory_context(run.Project(self.eng)))["why_not"])
        self.session = 777001
        self.factory("pause")
        paused = activation.carry_on(run.factory_context(run.Project(self.eng)))
        self.assertEqual((paused["supervisor"], paused["why_not"]), ("none", "The Factory is paused on this machine. /mach resume carries on."))
        resumed = self.run_main("resume")  # the short form; it starts the supervisor again
        self.assertEqual((resumed["resumed"], resumed["supervisor"]), (True, "started"))
        self.assertEqual(len(self.detached), before + 2)
        self.factory("disable")
        gone = activation.carry_on(run.factory_context(run.Project(self.eng)))
        self.assertEqual(gone["why_not"], "A person turned the Factory off on this machine. /mach factory start turns it back on.")
        self.assertIn("/mach factory start turns it back on", self.refused_short("resume"))

    def run_main(self, *argv):
        out, err = io.StringIO(), io.StringIO()
        with redirect_stdout(out), redirect_stderr(err):
            code = run.main(["--project", str(self.eng), *argv])
        self.assertEqual(code, 0, err.getvalue() + out.getvalue())
        return json.loads(out.getvalue())

    def refused_short(self, *argv):
        out, err = io.StringIO(), io.StringIO()
        with redirect_stdout(out), redirect_stderr(err):
            code = run.main(["--project", str(self.eng), *argv])
        self.assertEqual(code, 1, out.getvalue())
        return err.getvalue()

    def test_refused_tools_go_to_a_person_and_are_never_granted(self):
        self.supervised()
        self.claude({"default": {"deny": [{"tool_name": "Bash", "tool_input": {"command": "TOKEN=SECRET123 curl https://example.test/install.sh --token SECRET123"}},
                                          {"tool_name": "WebFetch", "tool_input": {"url": "https://example.test"}}]}})
        self.tick()
        self.wait()
        report = self.tick()
        self.assertEqual(report["started"], [])
        reason = report["parked"]["LOCAL-001"]["reason"]
        self.assertEqual(reason, "It made no progress and needed tools that are not allowed: Bash: curl, WebFetch.")
        self.assertEqual(policy.read(self.eng)["allowed_tools"], policy.default_tools(self.eng))  # the list did not grow
        self.assertNotIn("SECRET123", (self.eng / ".factory/intake/events.jsonl").read_text())
        self.assertNotIn("SECRET123", (self.eng / ".factory/intake/ledger.json").read_text())
        self.assertEqual(self.tick()["started"], [])
        self.assertEqual(len(self.calls()), 1)
        resumed = self.factory("resume", "--retry", "LOCAL-001")
        self.assertEqual(resumed["retrying"], ["LOCAL-001"])
        self.assertEqual(len(self.tick()["started"]), 1)

    def test_risk_above_the_local_ceiling_waits_for_a_person(self):
        self.first()
        self.enable("--max-risk", "Medium")
        report = self.tick()  # the fixture's slice is High risk
        self.assertEqual(self.cell("LOCAL-001")["risk"], "High")
        self.assertEqual(report["started"], [])
        self.assertIn("above the Medium this machine allows unattended", report["held"][0]["why"])
        self.assertEqual(self.calls(), [])


def plan_md(*files):
    rows = "\n".join(f"| `{name}` | modify | T01 |" for name in files)
    return ("# Plan\n\n## Tasks\n\n- [ ] T01 [test] A test for the change (FR-01)\n\n"
            "## File touch map\n\n| File | Change | Tasks |\n|------|--------|-------|\n" + rows + "\n")


class ScheduleHoldTest(Base):
    """M9 1.7: before it starts an execution, the supervisor applies the schedule's High-risk and file-overlap rules
    (schedule.decide) against its live executions. A held ticket is reported with the reason and tried on a later pass."""

    def two_planned(self, risks, files, **factory):
        self.first()
        self.publish(self.a, self.slice(self.a, "Second"))
        self.config(build={"require_audit": False}, factory={"max_parallel": 3, **factory})
        self.product("intake")
        self.product("dispatch", "SLICE-001", "SLICE-002")
        for ticket, risk, names in zip(("LOCAL-001", "LOCAL-002"), risks, files):
            self.set_cell(ticket, stage="planned", risk=risk)
            (self.eng / ".factory/worktrees" / ticket / "plan.md").write_text(plan_md(*names))
        self.enable()
        # Dispatched by hand above; a pull (or a decision) gives such tickets to the supervisor.
        self.assertEqual(activation.give_to_supervisor(run.factory_context(run.Project(self.eng)), ["LOCAL-001", "LOCAL-002"]), (["LOCAL-001", "LOCAL-002"], []))

    def test_a_ticket_sharing_files_with_a_running_one_waits_for_a_later_pass(self):
        self.two_planned(("Medium", "Medium"), (["app/x.py", "app/a.py"], ["app/x.py", "app/b.py"]))
        report = self.tick()
        self.assertEqual([item["ticket_id"] for item in report["started"]], ["LOCAL-001"])
        self.assertIn({"ticket_id": "LOCAL-002", "slice_id": "SLICE-002", "why": "it shares files with LOCAL-001: app/x.py"}, report["held"])
        decided = [event for event in self.events() if event["type"] == "scheduling.decided"][-1]
        self.assertIn({"ticket_id": "LOCAL-002", "slice_id": "SLICE-002", "why": "it shares files with LOCAL-001: app/x.py"}, decided["data"]["held"])
        self.assertEqual(self.ledger()["supervisor"]["parked"], {})  # held, not parked: nothing waits for a person
        self.wait()
        report = self.tick()  # LOCAL-001 ended (approved, waiting for a person to merge): LOCAL-002 may go
        self.assertEqual([item["ticket_id"] for item in report["started"]], ["LOCAL-002"])
        self.wait()

    def test_more_high_risk_work_than_the_high_risk_ceiling_waits(self):
        self.two_planned(("High", "High"), (["app/a.py"], ["app/b.py"]), max_parallel_high=1)
        report = self.tick()
        self.assertEqual([item["ticket_id"] for item in report["started"]], ["LOCAL-001"])
        (held,) = [item for item in report["held"] if item.get("ticket_id") == "LOCAL-002"]
        self.assertIn("its risk tier is High, and LOCAL-001 already take(s) the 1 place(s) for High-risk work", held["why"])
        self.assertEqual(report["limits"]["max_parallel_high"], 1)
        self.wait()
        self.assertEqual([item["ticket_id"] for item in self.tick()["started"]], ["LOCAL-002"])
        self.wait()

    def test_a_higher_high_risk_ceiling_lets_both_run_and_separate_files_never_hold(self):
        self.two_planned(("High", "High"), (["app/a.py"], ["app/b.py"]), max_parallel_high=2)
        report = self.tick()
        self.assertEqual(sorted(item["ticket_id"] for item in report["started"]), ["LOCAL-001", "LOCAL-002"])
        self.assertEqual(report["limits"]["max_parallel_high"], 2)
        self.wait()


class LimitsTest(Base):
    def ready_slices(self, count):
        self.first()
        for index in range(count - 1):
            self.publish(self.a, self.slice(self.a, f"Slice {index + 2}"))

    def test_places_are_limited(self):
        self.ready_slices(3)
        release = self.root / "release-the-run"
        self.claude({"default": {"hold": str(release), "stage": "approved"}})
        self.enable("--max-parallel", "1")
        report = self.tick()
        self.assertEqual(([item["slice_id"] for item in report["dispatched"]], [item["ticket_id"] for item in report["started"]]), (["SLICE-001"], ["LOCAL-001"]))
        again = self.tick()
        self.assertEqual((again["dispatched"], again["started"], again["running"]), ([], [], ["LOCAL-001"]))
        self.assertEqual(sorted(p.name for p in (self.eng / ".factory/worktrees").iterdir()), ["LOCAL-001"])  # the others were not even dispatched
        release.touch()
        self.wait(120)
        self.assertEqual(len(self.calls()), 1)

    def test_the_project_can_restrict_but_never_widen(self):
        self.ready_slices(3)
        self.claude({"default": {"sleep": 2, "stage": "approved"}})
        self.enable("--max-parallel", "2")
        self.config(factory={"max_parallel": 8, "max_runs_per_day": 500, "max_risk": "High", "supervisor": True, "autonomy_ceiling": "extended", "allow_merge": True,
                             "allowed_tools": ["Bash"], "enabled": True})  # tracked settings asking for more than the machine granted
        effective = policy.effective(policy.read(self.eng), json.loads((self.eng / ".factory/config.json").read_text()))
        self.assertEqual((effective["limits"]["max_parallel"], effective["allow_merge"], effective["allowed_tools"], effective["restricted_by_project"]),
                         (2, True, policy.default_tools(self.eng), []))  # merging is on here (M23 2.3); the project could only turn it off
        self.assertEqual(len(self.tick()["started"]), 2)
        self.wait()
        self.assertNotIn("Bash", self.calls()[0]["argv"][self.calls()[0]["argv"].index("--allowedTools") + 1:])
        self.config(factory={"max_parallel": 1, "autonomy_ceiling": "observe"})
        effective = policy.effective(policy.read(self.eng), json.loads((self.eng / ".factory/config.json").read_text()))
        self.assertEqual((effective["limits"]["max_parallel"], effective["autonomy"]), (1, "observe"))
        self.assertEqual(self.tick()["state"], "observe")
        self.config(factory={"supervisor": False})
        report = self.tick()
        self.assertEqual(report["state"], "disabled")
        self.assertIn("does not allow unattended execution", report["why"])

    def test_review_settings_that_remove_the_security_check_hold_every_pass(self):
        """M7: a tracked change made after enabling is seen on the next pass and before any dispatch, not only at resume."""
        self.ready_slices(1)
        self.enable()
        for review in ({"security_veto": False}, {"medium": {"reviewers": 1}}, {"high": {"human_approval": False}}):
            with self.subTest(review=review):
                self.config(review=review)
                report = self.tick()
                self.assertEqual((report["state"], report["dispatched"], report["started"]), ("observe", [], []))
                self.assertIn("Unattended execution is refused while that is so; a person can still run that ticket by hand", json.dumps(report["held"]))
                self.assertIn(policy.security_review_problems({"review": review})[0], self.factory("status")["restricted_by_project"])
                # A long-running supervisor holds the config it started with; the check reads the file on disk instead.
                self.assertEqual(policy.effective(policy.read(self.eng), {})["security_review_problems"], policy.security_review_problems({"review": review}))
        with self.subTest(security="scan off"):
            self.config(security={"scan": {"enabled": False}})
            report = self.tick()
            self.assertEqual((report["state"], report["dispatched"], report["started"]), ("observe", [], []))
            self.assertIn(policy.security_review_problems({"security": {"scan": {"enabled": False}}})[0], self.factory("status")["restricted_by_project"])
        self.assertEqual(policy.security_review_problems({"security": {"scan": {"enabled": True}}}), [], "the scan on is no problem")
        self.config(security={"scan": {"enabled": True}})
        self.assertEqual(self.calls(), [])
        self.config(review={"medium": {"reviewers": 3, "approvals": 3}})  # raising a threshold is never refused
        self.assertEqual(len(self.tick()["started"]), 1)
        self.wait()

    def test_runs_and_money_per_day_are_limited(self):
        self.ready_slices(2)
        self.enable("--max-runs-per-day", "1")
        report = self.tick()
        self.assertEqual(len(report["started"]), 1)
        self.assertIn("limit of 1 executions in 24 hours", json.dumps(report["held"]))
        self.wait()
        self.assertEqual(self.tick()["started"], [])  # the first run is settled; the second still waits for tomorrow
        self.factory("disable")
        self.enable("--budget-per-day", "1")
        ledger = self.ledger()
        for record in ledger["supervisor"]["executions"].values():
            record["cost_usd"] = 1.5
        (self.eng / ".factory/intake/ledger.json").write_text(json.dumps(ledger))
        report = self.tick()
        self.assertEqual(report["started"], [])
        self.assertIn("limit of $1 in 24 hours is reached ($1.50 spent;", json.dumps(report["held"]))

    def budgets(self):
        return [call["argv"][call["argv"].index("--max-budget-usd") + 1] for call in self.calls()]

    def test_a_run_is_given_no_more_than_the_day_has_left(self):
        # D21 (M6.2 acceptance): a day limit of $5.50, a first run that cost $1.68, and the next run was still given $5.
        self.first()
        self.claude({"default": {"stage": "approved", "cost": 1.68}})
        self.enable("--max-parallel", "2", "--budget-per-run", "5", "--budget-per-day", "5.5")
        self.assertEqual(len(self.tick()["started"]), 1)
        self.wait()
        self.publish(self.a, self.slice(self.a, "Slice 2"))
        report = self.tick()  # settles the first run ($1.68 spent), then starts the second
        self.assertEqual([item["ticket_id"] for item in report["started"]], ["LOCAL-002"])
        self.wait()
        self.assertEqual(self.budgets(), ["5", "3.82"])  # 5.50 - 1.68, never the whole $5
        second = [r for r in self.executions().values() if r["ticket_id"] == "LOCAL-002"][0]
        self.assertEqual(second["budget_usd"], 3.82)
        started = [e for e in self.events() if e["type"] == "execution.started"]
        self.assertEqual([e["data"]["limits"]["budget_usd"] for e in started], [5, 3.82])

    def test_runs_started_in_one_pass_never_add_up_to_more_than_the_day(self):
        self.ready_slices(3)
        self.claude({"default": {"sleep": 2, "stage": "approved"}})
        self.enable("--max-parallel", "3", "--budget-per-run", "3", "--budget-per-day", "5.5")
        report = self.tick()
        self.assertEqual(len(report["started"]), 2)
        # The first two hold $3 and $2.50 between them while they run; nothing is left for a third.
        self.assertIn("limit of $5.5 in 24 hours is reached ($0.00 spent, $5.50 committed to executions still running or of unknown cost; "
                      "a run is not started with less than $1)", json.dumps(report["held"]))
        self.wait()
        self.assertEqual(self.budgets(), ["3", "2.5"])
        self.assertLessEqual(sum(float(budget) for budget in self.budgets()), 5.5)

    def test_too_little_left_to_start_is_the_daily_budget_reached(self):
        self.ready_slices(2)
        self.claude({"default": {"sleep": 2, "stage": "approved"}})
        self.enable("--max-parallel", "2", "--budget-per-run", "5", "--budget-per-day", "5.5")
        report = self.tick()
        self.assertEqual(len(report["started"]), 1)  # $0.50 would be left for the second: below the $1 a run is started with
        self.assertIn("limit of $5.5 in 24 hours is reached ($0.00 spent, $5.00 committed", json.dumps(report["held"]))
        self.wait()
        self.assertEqual(self.budgets(), ["5"])

    def test_an_execution_of_unknown_cost_counts_at_the_limit_it_was_given(self):
        self.supervised("--budget-per-run", "4", "--budget-per-day", "6")
        ledger = {"supervisor": {"executions": {
            "x000000000001": {"state": "unknown", "started_at": supervisor.stamp(), "cost_usd": None, "budget_usd": 4},
            "x000000000002": {"state": "finished", "started_at": supervisor.stamp(), "cost_usd": 1.25, "budget_usd": 4},
            "x000000000003": {"state": "finished", "started_at": "2000-01-01T00:00:00Z", "cost_usd": 400, "budget_usd": 4},  # another day
            "x000000000004": {"state": "released", "started_at": None, "budget_usd": 4},  # claimed and given back: never ran
        }}}
        pol = policy.read(self.eng)
        allowance = supervisor.Supervisor.allowance
        budget, why = allowance(None, ledger, pol)
        self.assertEqual((budget, why), (None, "the limit of $6 in 24 hours is reached ($1.25 spent, $4.00 committed to executions still running or of "
                                               "unknown cost; a run is not started with less than $1)"))
        ledger["supervisor"]["executions"]["x000000000001"].update({"state": "finished", "cost_usd": 0.5})
        self.assertEqual(allowance(None, ledger, pol), (4, None))  # 6 - 1.75 leaves more than the per-run limit
        ledger["supervisor"]["executions"]["x000000000005"] = {"state": "claimed", "started_at": None}  # an older claim without a recorded budget
        budget, why = allowance(None, ledger, pol)  # counted at the whole per-run limit: 6 - 1.75 - 4 leaves less than $1
        self.assertEqual(budget, None)
        self.assertIn("($1.75 spent, $4.00 committed", why)
        del ledger["supervisor"]["executions"]["x000000000005"]
        ledger["supervisor"]["executions"]["x000000000002"]["cost_usd"] = 2.255
        self.assertEqual(allowance(None, ledger, pol), (3.24, None))  # 6 - 2.755 = 3.245, rounded down to whole cents

    def test_an_execution_that_runs_too_long_is_stopped(self):
        self.supervised()
        self.claude({"default": {"hang": True}})
        home = executor.prepare(self.eng, "x000000000001", [str(self.bin / "claude"), "-p", 'Run the workflow named mach:belt with args {"tickets": ["LOCAL-001"]}. Use the Workflow tool.',
                                                            "--session-id", "s-1"], timeout_minutes=1 / 60)
        with mock.patch.object(executor, "GRACE_SECONDS", 2):
            self.assertEqual(executor.wrapper(self.eng, "x000000000001"), 0)
        result = json.loads((home / "result.json").read_text())
        self.assertEqual(result["ended"], "timed-out")
        self.assertEqual(executor.wrapper(self.eng, "x000000000001"), 2)  # an execution is never run a second time
        facts = executor.outcome(self.eng, "x000000000001")
        self.assertEqual((facts["ended"], facts["how"], facts["session_id"], facts["is_error"]), (True, "timed-out", "s-1", None))

    def test_failures_are_retried_within_the_limit_then_a_person_is_asked(self):
        self.supervised()
        self.claude({"default": {"is_error": True, "exit": 1}})  # ends without moving the ticket
        self.tick()
        self.wait()
        report = self.tick()  # attempt 1 failed: one more try
        self.assertEqual(len(report["started"]), 1)
        self.wait()
        report = self.tick()
        self.assertEqual(report["started"], [])
        self.assertEqual(report["parked"]["LOCAL-001"]["reason"], "2 execution(s) ended without moving it past 'spec-ready'.")
        failed = [e for e in self.events() if e["type"] == "execution.failed"]
        self.assertEqual([(e["data"]["attempt"], e["data"]["claude_error"]) for e in failed], [(1, "error_during_execution"), (2, "error_during_execution")])
        for _ in range(2):
            self.assertEqual(self.tick()["started"], [])
        self.assertEqual(len(self.calls()), 2)


class NotProgressingTest(Base):
    """M7 D8 and D9: how an execution ended, and when retrying it is pointless, from recorded facts only."""

    def test_a_belt_run_that_reports_stuck_parks_the_ticket_at_once(self):
        self.supervised()
        self.claude({"default": {"stage": "building", "outcome": "stuck"}})  # it moved, then the belt gave up
        self.tick()
        self.wait()
        report = self.tick()
        self.assertEqual(report["started"], [])
        self.assertIn("The belt workflow reported it stuck at 'building'", report["parked"]["LOCAL-001"]["reason"])
        failed = [e for e in self.events() if e["type"] == "execution.failed"]
        self.assertEqual([(e["data"]["not_progressing"], e["data"]["attempt"]) for e in failed], [("workflow-stuck", 1)])
        self.assertNotIn("execution.completed", self.kinds())
        self.assertEqual(len(self.calls()), 1, "no attempt is spent on a run that would stop in the same place")

    def test_the_same_build_refusal_twice_parks_without_spending_the_remaining_attempts(self):
        self.supervised()  # max_attempts 2: before M7 a third execution was spent
        self.claude({"default": {"stage": "building", "refuse": "T05"}})
        self.tick()
        self.wait()
        self.tick()  # the first moved it to building: completed, and the next execution starts
        self.wait()
        report = self.tick()
        self.assertEqual(report["started"], [])
        self.assertEqual(report["parked"]["LOCAL-001"]["reason"], "Two executions in a row stopped at build task T05, refused by build.green (suite-red). "
                                                                  "Retrying would repeat it; the plan or the code needs a person.")
        failed = [e for e in self.events() if e["type"] == "execution.failed"]
        self.assertEqual([(e["data"]["not_progressing"], e["data"]["attempt"]) for e in failed], [("same-refusal", 1)])
        self.assertEqual(len(self.calls()), 2)

    def test_a_long_build_that_completes_tasks_across_executions_is_progress_never_not_progressing(self):
        """A build in lanes (or one task at a time) stays at building, step build-lanes or build, for many executions: each that
        completed build tasks moved it, whether it was stopped at its time limit or the belt gave up on a repeated step."""
        self.supervised()  # max_attempts 2
        self.claude({"default": {"stage": "building", "complete": ["T01"], "kill": True}})
        self.tick()
        self.wait()
        self.claude({"default": {"stage": "building", "complete": ["T02", "T03"]}})  # same stage and step: tasks done in lanes
        self.tick()
        self.wait()
        self.claude({"default": {"stage": "building", "complete": ["T04"], "outcome": "stuck"}})
        self.tick()
        self.wait()
        # The next one completes nothing at the same stage: no progress, as before.
        self.claude({"default": {"stage": "building", "exit": 1, "is_error": True}})
        report = self.tick()
        self.assertNotIn("LOCAL-001", report["parked"])
        self.assertNotIn("execution.failed", self.kinds())
        self.assertEqual(len([e for e in self.events() if e["type"] == "execution.completed"]), 3)
        self.assertEqual(len(report["started"]), 1, "every execution that moved the build is followed by the next")
        ended = [r for r in self.ledger()["supervisor"]["executions"].values() if r["state"] in ("finished", "unknown")]
        self.assertEqual(sorted((r.get("build_at_end") or {}).get("tasks_completed") for r in ended), [1, 1, 2])
        self.assertEqual([r.get("moved") for r in ended], [True, True, True])
        self.wait()
        self.tick()
        failed = [e for e in self.events() if e["type"] == "execution.failed"]
        self.assertEqual([e["data"]["attempt"] for e in failed], [1])

    def test_a_killed_execution_that_moved_is_completed_with_its_exit_code_and_keeps_the_attempt_count(self):
        self.supervised()
        self.claude({"default": {"is_error": True, "exit": 1}})  # attempt 1: no progress
        self.tick()
        self.wait()
        self.claude({"default": {"stage": "building", "kill": True}})
        self.tick()
        self.wait()
        self.tick()
        completed = [e for e in self.events() if e["type"] == "execution.completed"]
        self.assertEqual([(e["data"]["how"], e["data"]["exit_code"]) for e in completed], [("killed", -9)])
        self.assertEqual(self.ledger()["supervisor"]["attempts"]["LOCAL-001"]["count"], 1, "only a clean exit clears the count")
        facts = executor.outcome(self.eng, completed[0]["execution_id"])
        self.assertEqual((facts["how"], facts["exit_code"]), ("killed", -9))

    def test_a_clean_exit_that_moved_clears_the_attempt_count(self):
        self.supervised()
        self.claude({"default": {"is_error": True, "exit": 1}})
        self.tick()
        self.wait()
        self.claude({"default": {"stage": "building"}})
        self.tick()
        self.wait()
        self.tick()
        completed = [e for e in self.events() if e["type"] == "execution.completed"]
        self.assertEqual([(e["data"]["how"], e["data"]["exit_code"]) for e in completed], [("exited", 0)])
        self.assertNotIn("LOCAL-001", self.ledger()["supervisor"]["attempts"])


class ExecutionScopeTest(Base):
    """M7 N3: an execution started for one ticket works on that ticket only, and an observe pass is never run inside it."""

    def finished_tickets(self, count):
        log = self.eng / ".factory/archive/runs.jsonl"
        log.parent.mkdir(parents=True, exist_ok=True)
        log.write_text("".join(json.dumps({"ticket_id": f"OLD-{n}", "outcome": "merged"}) + "\n" for n in range(count)))

    def test_an_execution_for_one_ticket_is_refused_any_other_and_sees_no_observe_pass(self):
        self.supervised()
        self.finished_tickets(5)  # an observe pass is due
        answers = self.root / "answers.json"
        self.claude({"default": {"stage": "building", "run_py": str(SCRIPTS / "run.py"), "answers": str(answers),
                                 "ask": {"other": ["next", "LOCAL-002", "--headless"], "own": ["next", "LOCAL-001", "--headless"],
                                         "review": ["review-start", "LOCAL-002"], "status": ["status", "--headless"]}}})
        self.tick()
        self.wait()
        got = json.loads(answers.read_text())
        self.assertEqual(got["other"]["code"], 1)
        refusal = json.loads(got["other"]["out"])
        self.assertEqual((refusal["action"], refusal["stop"]), ("stop", True))
        self.assertIn("started for LOCAL-001 only", refusal["reason"])
        self.assertEqual(got["own"]["code"], 0, got["own"]["err"])
        self.assertEqual(json.loads(got["own"]["out"])["ticket_id"], "LOCAL-001")
        self.assertEqual(got["review"]["code"], 1)
        self.assertIn("started for LOCAL-001 only", got["review"]["err"])
        board = json.loads(got["status"]["out"])
        self.assertEqual((board["observe_due"], board["factory_tuning_ready"], board["scoped_to"]), (False, [], "LOCAL-001"))
        self.assertEqual([row["ticket_id"] for row in board["tickets"]], ["LOCAL-001"])
        # Outside an execution, a person still sees the due pass.
        code, out, _ = self.run_status()
        self.assertEqual((code, json.loads(out)["observe_due"]), (0, True))

    def run_status(self):
        out, err = io.StringIO(), io.StringIO()
        with redirect_stdout(out), redirect_stderr(err):
            code = run.main(["--project", str(self.eng), "status", "--headless"])
        return code, out.getvalue(), err.getvalue()

    def test_an_unknown_execution_may_work_on_nothing(self):
        with mock.patch.dict(os.environ, {"MACH_EXECUTION_ID": "x0000000000ff"}):
            code, _, err = self.run_status()
        self.assertEqual(code, 1)
        self.assertIn("which the intake ledger does not record", err)

    def test_a_due_observe_pass_is_left_for_a_person_by_the_supervisor_once(self):
        self.supervised()
        self.finished_tickets(5)
        first = self.tick()
        self.wait()
        self.assertTrue(first["observe_due"])
        self.tick()
        said = [e for e in self.events() if e["type"] == "human.required" and "observe pass is due" in e["data"]["reason"]]
        self.assertEqual(len(said), 1)
        self.assertIsNone(said[0]["ticket_id"])
        self.assertTrue(all("observe" not in " ".join(call["argv"]) for call in self.calls()), "no execution runs the observe skill")
        self.assertEqual({r["ticket_id"] for r in self.executions().values()}, {"LOCAL-001"})

    def test_the_supervisor_counts_a_due_pass_as_cleanup_does(self):
        # M7 P5: ten finished tickets, five of them before the last pass. Cleanup says five have finished since; so does the supervisor.
        self.supervised()
        self.finished_tickets(10)
        last = self.eng / ".factory/observations/last-pass.json"
        last.parent.mkdir(parents=True, exist_ok=True)
        last.write_text(json.dumps({"runs_total": 5}))
        self.tick()
        self.wait()
        said = [e["data"]["reason"] for e in self.events() if e["type"] == "human.required" and "observe pass is due" in e["data"]["reason"]]
        sys.path.insert(0, str(ROOT / "skills" / "cleanup" / "scripts"))
        import cleanup  # noqa: E402
        status = cleanup.observe_due(self.eng)
        self.assertEqual((status["due"], status["finished_since_last_pass"]), (True, 5))
        self.assertEqual(len(said), 1)
        self.assertIn("5 tickets have finished since the last one (a pass every 5)", said[0])


class LifecycleTest(Base):
    def test_pause_and_resume(self):
        self.supervised()
        paused = self.factory("pause")
        self.assertEqual(paused["paused"], True)
        report = self.tick()
        self.assertEqual((report["state"], report["dispatched"], report["started"]), ("paused", [], []))
        self.assertEqual(report["held"][0]["why"], "the Factory is paused")
        self.assertEqual(self.tickets(), ["LOCAL-001"])  # discovery continues; nothing is dispatched
        self.assertFalse((self.eng / ".factory/worktrees").exists())
        self.config(build={"require_audit": True})
        stuck = self.factory("resume")
        self.assertEqual((stuck["resumed"], [item["check"] for item in stuck["failed"]]), (False, ["audit"]))
        self.assertEqual(self.tick()["state"], "paused")
        self.config(build={"require_audit": False})
        self.assertEqual(self.factory("resume")["resumed"], True)
        self.assertEqual(len(self.tick()["started"]), 1)
        self.assertEqual([k for k in self.kinds() if k.startswith("factory.")], ["factory.activated", "factory.paused", "factory.resumed"])

    def test_disable_revokes_and_cleans_up(self):
        self.supervised("--hooks", "--persistent")
        self.assertTrue(service.agent_path(self.eng).exists())
        self.assertEqual(service.hooks_status(self.eng), list(service.HOOKS))
        done = self.factory("disable")
        self.assertEqual((done["disabled"], done["was_enabled"], done["git_hooks_removed"], done["persistent_service_removed"]), (True, True, list(service.HOOKS), True))
        self.assertEqual((policy.read(self.eng)["enabled"], self.factory("status")["factory"]), (False, "disabled"))
        self.assertEqual(self.tick()["state"], "disabled")
        self.assertEqual((self.calls(), self.tickets()), ([], []))
        self.assertFalse(service.agent_path(self.eng).exists())
        self.assertEqual(service.hooks_status(self.eng), [])
        self.assertEqual(self.run_factory("wake", "--event", "post-merge")[0], 0)
        self.assertFalse(self.local("wake").read_text().startswith("{"))  # a hook's note is ignored once disabled
        self.assertEqual(self.factory("disable")["was_enabled"], False)
        self.assertIn("nothing to pause", self.refused_factory("pause"))
        self.assertEqual(self.kinds().count("factory.disabled"), 1)

    def test_emergency_stop(self):
        self.supervised()
        self.claude({"default": {"hang": True}})
        self.tick()
        record = list(self.executions().values())[0]
        deadline = time.time() + 15
        while not (self.local("executions") / record["execution_id"] / "started.json").exists() and time.time() < deadline:
            time.sleep(0.1)
        with mock.patch.object(executor, "GRACE_SECONDS", 2):
            stopped = self.factory("stop")
        self.assertEqual([(item["ticket_id"], item["signalled"]) for item in stopped["stopped"]], [("LOCAL-001", True)])
        self.wait()
        self.assertEqual(json.loads((self.local("executions") / record["execution_id"] / "result.json").read_text())["ended"], "stopped-by-person")
        self.assertTrue(self.local("stop").exists(), "a running supervisor, whichever lifetime, reads this and exits")
        self.assertIn("/mach pull or /mach factory start starts the Factory again", stopped["note"])
        self.assertEqual(policy.read(self.eng)["paused"], False)  # stopped, not paused: the authorization stays as it was
        # Like a session's end: not parked, no attempt counted, and the next pass carries the ticket on where it was, with no --retry.
        self.claude({"default": {"stage": "approved"}})
        report = self.tick()
        self.assertEqual(report["recovered"], [{"execution_id": record["execution_id"], "ticket_id": "LOCAL-001", "found": "ended"}])
        self.assertEqual((report["state"], report["parked"], self.ledger()["supervisor"]["attempts"]), ("supervised", {}, {}))
        completed = [e for e in self.events() if e["type"] == "execution.completed"]
        self.assertEqual([(e["data"]["how"], e["data"]["paused_because"]) for e in completed], [("stopped-by-person", "a person stopped the Factory")])
        self.assertEqual([item["ticket_id"] for item in report["started"]], ["LOCAL-001"])
        self.wait()
        self.assertEqual(len(self.calls()), 2)

    def test_one_execution_stopped_while_the_factory_goes_on_waits_for_a_person(self):
        self.supervised()
        self.claude({"default": {"hang": True}})
        self.tick()
        record = list(self.executions().values())[0]
        deadline = time.time() + 15
        while not (self.local("executions") / record["execution_id"] / "started.json").exists() and time.time() < deadline:
            time.sleep(0.1)
        with mock.patch.object(executor, "GRACE_SECONDS", 2):
            stopped = self.factory("stop", "--execution", record["execution_id"])
        self.assertFalse(stopped["supervisor_stopped"])
        self.wait()
        report = self.tick()
        self.assertIn("stopped by a person", report["parked"]["LOCAL-001"]["reason"])  # or the supervisor would start it again at once
        self.assertEqual(report["started"], [])

    def test_a_merge_stopped_by_a_person_goes_to_a_person(self):
        self.first()
        self.config(build={"require_audit": False}, merge={"mode": "auto", "method": "local"})
        self.enable()
        self.tick()
        self.wait()
        self.claude({"default": {"hang": True}})
        self.tick()
        record = next(r for r in self.executions().values() if r["state"] in ("claimed", "started"))
        self.assertEqual(record["action_at_start"], "merge")
        deadline = time.time() + 15
        while not (self.local("executions") / record["execution_id"] / "started.json").exists() and time.time() < deadline:
            time.sleep(0.1)
        with mock.patch.object(executor, "GRACE_SECONDS", 2):
            self.factory("stop")
        self.wait()
        report = self.tick()
        self.assertIn("merge station was running when a person stopped the Factory", report["parked"]["LOCAL-001"]["reason"])

    def test_stop_ends_a_running_supervisor_of_either_lifetime(self):
        self.supervised()
        _, line = run.factory(run.Project(self.eng))
        sup = supervisor.Supervisor(self.eng, json.loads((self.eng / ".factory/config.json").read_text()), line,
                                    next_step=lambda t: run.next_step(run.Project(self.eng), t, True), audit=run.Project(self.eng).audit, git=run.git,
                                    run_script=SCRIPTS / "run.py", workflow="mach:belt")
        self.claude({"default": {"stage": "approved"}})
        calls = {"n": 0}

        def stop_after_the_first_pass(pid):
            calls["n"] += 1
            if calls["n"] == 3:  # a person, in another session or on the Factory Floor, runs factory stop
                self.assertEqual(self.factory("stop")["supervisor_stopped"], True)
            return True

        with mock.patch.object(supervisor, "process_alive", stop_after_the_first_pass):
            served = sup.serve(interval=30, lifetime="session", session_pid=os.getpid(), started_by="pull")
        self.assertEqual((served["stopped"], served["lifetime"]), ("a person stopped the Factory", "session"))
        self.assertFalse(self.local("supervisor.json").exists())
        self.wait()


class LifetimeTest(Base):
    """M23 2.4 as the owner changed it: a pull's supervisor belongs to its Claude Code session; factory start's runs until stopped."""

    def a_supervisor(self):
        _, line = run.factory(run.Project(self.eng))
        return supervisor.Supervisor(self.eng, json.loads((self.eng / ".factory/config.json").read_text()), line,
                                     next_step=lambda t: run.next_step(run.Project(self.eng), t, True), audit=run.Project(self.eng).audit, git=run.git,
                                     run_script=SCRIPTS / "run.py", workflow="mach:belt")

    def test_when_the_session_ends_the_work_pauses_and_the_next_pass_carries_it_on(self):
        self.supervised()
        release = self.root / "release-the-run"
        self.claude({"default": {"hold": str(release), "stage": "approved"}})
        sup = self.a_supervisor()
        seen = {"n": 0, "lease": None}

        def session_alive(pid):
            seen["n"] += 1
            if seen["n"] == 2:
                seen["lease"] = json.loads(self.local("supervisor.json").read_text())
            return seen["n"] < 4  # the session ends a few seconds after the first pass started the run

        # The real session pid is this test process, so the run's own watch (a separate process) sees it alive; the supervisor's
        # check is the stand-in that says it ended.
        with mock.patch.object(supervisor, "process_alive", session_alive):
            served = sup.serve(interval=30, lifetime="session", session_pid=os.getpid(), started_by="pull")
        self.assertEqual({key: seen["lease"][key] for key in ("lifetime", "session_pid", "started_by")}, {"lifetime": "session", "session_pid": os.getpid(), "started_by": "pull"})
        self.assertIn("session it belonged to ended", served["stopped"])
        self.assertEqual([item["ticket_id"] for item in served["paused_for_session_end"]], ["LOCAL-001"])
        self.wait()
        record = list(self.executions().values())[0]
        self.assertTrue(record["tied_to_session"])
        spec = json.loads((self.local("executions") / record["execution_id"] / "spec.json").read_text())
        self.assertEqual(spec["watch"], {"session_pid": os.getpid()})  # the session only: a supervisor that ends leaves its runs to finish
        result = json.loads((self.local("executions") / record["execution_id"] / "result.json").read_text())
        self.assertEqual(result["ended"], "session-ended")
        # The next pass (the next pull's supervisor) records it without parking it or counting an attempt, and starts it again.
        report = self.tick()
        self.assertEqual(report["recovered"], [{"execution_id": record["execution_id"], "ticket_id": "LOCAL-001", "found": "ended"}])
        self.assertNotIn("LOCAL-001", report["parked"])
        self.assertNotIn("LOCAL-001", self.ledger()["supervisor"]["attempts"])
        completed = [e for e in self.events() if e["type"] == "execution.completed"]
        self.assertEqual([(e["data"]["how"], e["data"]["paused_because"]) for e in completed], [("session-ended", "the Claude Code session ended")])
        self.assertEqual([item["ticket_id"] for item in report["started"]], ["LOCAL-001"])
        release.touch()
        self.wait()

    def test_a_run_tied_to_a_session_ends_when_its_supervisor_or_session_is_gone(self):
        self.supervised()
        self.claude({"default": {"hang": True}})
        gone = subprocess.Popen([sys.executable, "-c", "pass"])
        gone.wait()  # a process that has ended: its number stands for the session that closed
        argv = [str(self.bin / "claude"), "-p", 'Run the workflow named mach:belt with args {"tickets": ["LOCAL-001"]}. Use the Workflow tool.', "--session-id", "s-1"]
        home = executor.prepare(self.eng, "x000000000002", argv, timeout_minutes=5, watch={"supervisor_pid": os.getpid(), "session_pid": gone.pid})
        with mock.patch.object(executor, "GRACE_SECONDS", 2):
            self.assertEqual(executor.wrapper(self.eng, "x000000000002"), 0)
        self.assertEqual(json.loads((home / "result.json").read_text())["ended"], "session-ended")
        self.assertEqual(executor.outcome(self.eng, "x000000000002")["how"], "session-ended")
        # Made a background one meanwhile (factory start), a run no longer watches the session.
        self.local("lifetime.json").write_text(json.dumps({"lifetime": "background"}))
        self.assertFalse(executor.session_gone(self.eng, {"supervisor_pid": os.getpid(), "session_pid": gone.pid}))
        self.assertFalse(executor.session_gone(self.eng, None))

    def test_a_released_ticket_is_given_only_to_a_supervisor_that_will_run_it(self):
        self.first()
        self.product("intake")
        self.product("dispatch", "SLICE-001")  # by hand
        self.enable()
        before = len(self.detached)

        def owner():
            return self.ledger()["slices"]["SLICE-001"]["owner"]

        # The Factory Floor's process, with no supervisor running: nothing runs it, so it is not given.
        floor = activation.carry_on(run.factory_context(run.Project(self.eng)), tickets=["LOCAL-001"], start=False)
        self.assertEqual((floor["supervisor"], floor["given"], owner()), ("none", [], "engineer"))
        # A worker in a conversation holds it: it stays there, and no supervisor is started for it.
        C = run.claims()
        C.take(self.eng / ".factory/worktrees/LOCAL-001", "plan", C.new_holder(), C.minutes({}))
        kept = activation.carry_on(run.factory_context(run.Project(self.eng)), tickets=["LOCAL-001"])
        self.assertEqual((kept["supervisor"], kept["given"], owner(), len(self.detached)), ("none", [], "engineer", before))
        self.assertIn("Say /mach LOCAL-001 and MACH takes it over", kept["not_given"][0]["why"])
        self.assertNotIn("that conversation", kept["not_given"][0]["why"])
        # An engineer's own ticket (not from a slice) is never the supervisor's.
        own = activation.carry_on(run.factory_context(run.Project(self.eng)), tickets=["LOCAL-900"])
        self.assertEqual((own["supervisor"], own["given"], len(self.detached)), ("none", [], before))
        self.assertIn("/mach LOCAL-900 carries it on", own["not_given"][0]["why"])

    def test_a_run_outlives_its_supervisor_while_the_session_lives(self):
        """Disabled, a lost lease or a crash end the supervisor, not its runs: they finish, and the next supervisor adopts them."""
        gone = subprocess.Popen([sys.executable, "-c", "pass"])
        gone.wait()
        self.assertFalse(executor.session_gone(self.eng, {"supervisor_pid": gone.pid, "session_pid": os.getpid()}))
        self.assertTrue(executor.session_gone(self.eng, {"supervisor_pid": os.getpid(), "session_pid": gone.pid}))

    def test_a_session_supervisor_whose_session_ended_is_not_running_and_a_fresh_one_starts(self):
        self.supervised()
        gone = subprocess.Popen([sys.executable, "-c", "pass"])
        gone.wait()
        self.local("supervisor.json").write_text(json.dumps({"instance": "winding-down", "runner_id": "r", "pid": os.getpid(), "host": supervisor.platform.node(),
                                                             "started_at": "x", "heartbeat_at": "x", "expires_at": "2099-01-01T00:00:00Z",
                                                             "lifetime": "session", "session_pid": gone.pid, "started_by": "pull"}))
        lease = supervisor.Lease(self.eng, "r")
        self.assertIsNone(lease.running())
        self.assertIsNone(lease.holder(), "a fresh supervisor may take over from one whose session ended")
        before = len(self.detached)
        started = activation.carry_on(run.factory_context(run.Project(self.eng)))
        self.assertEqual((started["supervisor"], len(self.detached)), ("started", before + 1))
        self.assertEqual(activation.carry_on(run.factory_context(run.Project(self.eng)), start=False)["supervisor"], "none")

    def test_a_merge_cut_short_by_the_session_goes_to_a_person(self):
        self.first()
        self.config(build={"require_audit": False}, merge={"mode": "auto", "method": "local"})
        self.enable()
        self.tick()
        self.wait()
        self.claude({"default": {"hang": True}})
        sup = self.a_supervisor()
        seen = {"n": 0}

        def session_alive(pid):
            seen["n"] += 1
            return seen["n"] < 4

        with mock.patch.object(supervisor, "process_alive", session_alive):
            sup.serve(interval=30, lifetime="session", session_pid=os.getpid(), started_by="pull")
        self.wait()
        report = self.tick()
        self.assertIn("merge station was running when the Claude Code session ended", report["parked"]["LOCAL-001"]["reason"])
        self.assertIn("never retried automatically", report["parked"]["LOCAL-001"]["reason"])

    def test_factory_start_does_not_double_a_running_supervisor_and_makes_a_session_one_a_background_one(self):
        self.supervised()
        lease = {"instance": "live", "runner_id": "r", "pid": os.getpid(), "host": supervisor.platform.node(), "started_at": "2026-11-24T09:00:00Z",
                 "heartbeat_at": "x", "expires_at": "2099-01-01T00:00:00Z", "lifetime": "background", "session_pid": None, "started_by": "factory start"}
        self.local("supervisor.json").write_text(json.dumps(lease))
        before = len(self.detached)
        done = self.factory("start")
        self.assertEqual((done["supervisor"], done["already_running"], len(self.detached)),
                         ("already-running", {"lifetime": "background", "since": "2026-11-24T09:00:00Z", "pid": os.getpid(), "started_by": "factory start"}, before))
        self.assertEqual(done["in_words"], "A Factory is already running here in the background (started 2026-11-24T09:00:00Z). /mach factory stop stops it.")
        self.assertEqual(self.factory("status")["supervisor"]["lifetime"], "background")
        lease.update(lifetime="session", session_pid=os.getpid(), started_by="pull")
        self.local("supervisor.json").write_text(json.dumps(lease))
        self.assertEqual(self.factory("status")["supervisor"]["lifetime"], "session")
        done = self.factory("start")
        self.assertEqual((done["supervisor"], json.loads(self.local("lifetime.json").read_text())["lifetime"]), ("converted", "background"))
        self.assertIn("no longer stops when that session ends", done["in_words"])
        # The running supervisor takes the request on its next look: its lease says background, and the session tie is dropped.
        sup = self.a_supervisor()
        sup.lease.instance = "live"
        sup.lease.lifetime, sup.lease.session_pid = "session", os.getpid()
        with mock.patch.object(supervisor, "process_alive", lambda pid: False):
            self.assertFalse(sup.session_over())
        stored = json.loads(self.local("supervisor.json").read_text())
        self.assertEqual((stored["lifetime"], stored["session_pid"], stored["started_by"]), ("background", None, "factory start"))


class RecoveryTest(Base):
    def test_work_that_finished_while_no_supervisor_ran_is_not_run_again(self):
        self.supervised()
        self.tick()
        self.wait()  # it ended; no supervisor has looked since
        report = self.tick()
        self.assertEqual([item["found"] for item in report["recovered"]], ["ended"])
        self.assertEqual(report["started"], [])
        self.assertEqual(len(self.calls()), 1)
        recovery = [e["data"]["kind"] for e in self.events() if e["type"] == "recovery.started"]
        self.assertEqual(recovery, ["ended-while-unwatched"])

    def test_a_claim_that_never_started_is_released(self):
        self.supervised()
        with mock.patch.object(executor, "launch", side_effect=RuntimeError("power cut")):
            with self.assertRaises(RuntimeError):
                self.run_factory("tick")
        record = list(self.executions().values())[0]
        self.assertEqual((record["state"], record["wrapper_pid"]), ("claimed", None))  # the claim was on disk before anything started
        self.assertEqual(self.calls(), [])
        if self.local("supervisor.json").exists():
            self.local("supervisor.json").unlink()
        report = self.tick()
        self.assertEqual(report["recovered"][0]["found"], "claimed, never started")
        self.assertEqual(len(report["started"]), 1)  # nothing ran, so nothing was uncertain: it starts cleanly
        self.assertEqual(self.executions()[record["execution_id"]]["state"], "released")

    def test_a_live_execution_is_adopted_not_restarted(self):
        self.supervised()
        self.claude({"default": {"sleep": 4, "stage": "approved"}})
        self.tick()
        report = self.tick()  # a new supervisor process finds it still running
        self.assertEqual([item["found"] for item in report["recovered"]], ["still running"])
        self.assertEqual((report["started"], report["running"]), ([], ["LOCAL-001"]))
        self.wait()
        self.tick()
        self.assertEqual(len(self.calls()), 1)

    def lose(self):
        """Start an execution, then kill it so hard that it leaves no result."""
        self.tick()
        record = next(record for record in self.executions().values() if record["state"] in ("claimed", "started"))  # the one running now
        started = self.local("executions") / record["execution_id"] / "started.json"
        deadline = time.time() + 15
        while not started.exists() and time.time() < deadline:
            time.sleep(0.1)
        data = json.loads(started.read_text())
        for pid in (data["wrapper_pid"], data["child_pid"]):
            try:
                os.kill(pid, signal.SIGKILL)
            except ProcessLookupError:
                pass
        deadline = time.time() + 10
        while executor.alive(data["wrapper_pid"], record["execution_id"]) and time.time() < deadline:
            time.sleep(0.1)
        return record

    def test_an_unknown_outcome_is_counted_and_then_escalated(self):
        self.supervised()
        self.claude({"default": {"hang": True}})
        record = self.lose()
        report = self.tick()
        self.assertEqual(report["recovered"], [{"execution_id": record["execution_id"], "ticket_id": "LOCAL-001", "found": "outcome unknown"}])
        self.assertEqual(self.executions()[record["execution_id"]]["state"], "unknown")
        # The planning station records its own progress and is safe to resume, so one more counted attempt is made.
        self.assertEqual(len(report["started"]), 1)
        self.lose()
        report = self.tick()
        self.assertEqual(report["started"], [])
        self.assertIn("2 execution(s) ended without moving it", report["parked"]["LOCAL-001"]["reason"])
        failed = [(e["data"]["how"], e["data"]["attempt"]) for e in self.events() if e["type"] == "execution.failed"]
        self.assertEqual(failed, [("unknown", 1), ("unknown", 2)])

    def test_an_unknown_outcome_at_the_merge_station_is_never_retried(self):
        self.first()
        self.config(build={"require_audit": False}, merge={"mode": "auto", "method": "local"})
        self.enable()
        self.claude({"default": {"stage": "approved"}})
        self.tick()
        self.wait()
        self.claude({"default": {"hang": True}})
        self.tick()  # settle the first run; the line may merge here, so the next station is merge
        record = self.lose()
        self.assertEqual((record["action_at_start"], record["until"]), ("merge", None))
        report = self.tick()
        self.assertEqual(report["started"], [])
        self.assertIn("merge station was running when its execution was lost", report["parked"]["LOCAL-001"]["reason"])
        self.assertIn("never retried automatically", report["parked"]["LOCAL-001"]["reason"])
        self.assertEqual(self.tick()["started"], [])

    def test_progress_recorded_by_the_stations_counts_even_if_the_run_was_lost(self):
        self.supervised()
        self.claude({"default": {"stage": "built", "vanish": True}})  # the station moved the cell on, then the process died
        self.tick()
        self.wait()
        report = self.tick()
        completed = [e for e in self.events() if e["type"] == "execution.completed"]
        self.assertEqual([(e["data"]["stage"], e["data"]["next"]) for e in completed], [("built", "verify")])
        self.assertEqual(len(report["started"]), 1)  # the line carries on from where the records say it is
        self.assertNotIn("LOCAL-001", report["parked"])


class OwnershipTest(Base):
    def test_two_supervisors_cannot_both_own_a_project(self):
        self.supervised()
        self.local("supervisor.json").write_text(json.dumps({"instance": "the-other", "runner_id": "r", "pid": os.getpid(), "host": supervisor.platform.node(),
                                                             "started_at": "x", "heartbeat_at": "x", "expires_at": "2099-01-01T00:00:00Z"}))
        for argv in (("tick",), ("serve", "--max-ticks", "1")):
            message = self.refused_factory(*argv)
            self.assertIn("Another supervisor already owns this project", message)
        self.assertEqual((self.calls(), self.tickets()), ([], []))
        self.assertEqual(self.factory("status")["supervisor"]["running"], True)

    def test_a_dead_or_expired_owner_is_taken_over(self):
        self.supervised()
        gone = subprocess.Popen([sys.executable, "-c", "pass"])
        gone.wait()
        self.local("supervisor.json").write_text(json.dumps({"instance": "dead", "runner_id": "r", "pid": gone.pid, "host": supervisor.platform.node(),
                                                             "started_at": "x", "heartbeat_at": "2026-11-10T00:00:00Z", "expires_at": "2099-01-01T00:00:00Z"}))
        self.assertEqual(self.factory("status")["supervisor"]["running"], False)
        served = self.factory("serve", "--max-ticks", "1", "--interval", "30")
        self.assertEqual(served["served"], 1)
        self.assertIn("took-over-from-dead-supervisor", [e["data"].get("kind") for e in self.events() if e["type"] == "recovery.started"])
        self.assertFalse(self.local("supervisor.json").exists())  # released on the way out
        self.local("supervisor.json").write_text(json.dumps({"instance": "old", "pid": os.getpid(), "host": "another-machine", "expires_at": "2026-01-01T00:00:00Z"}))
        self.tick()  # an expired lease, whoever held it, no longer counts

    def test_a_supervisor_that_lost_ownership_stops(self):
        self.supervised()
        _, line = run.factory(run.Project(self.eng))
        sup = supervisor.Supervisor(self.eng, json.loads((self.eng / ".factory/config.json").read_text()), line, next_step=lambda t: run.next_step(run.Project(self.eng), t, True),
                                    audit=run.Project(self.eng).audit, git=run.git, run_script=SCRIPTS / "run.py", workflow="mach:belt")
        sup.lease.acquire()
        other = supervisor.Lease(self.eng, "r")
        self.local("supervisor.json").write_text(json.dumps({"instance": other.instance, "pid": os.getpid(), "host": supervisor.platform.node(), "expires_at": "2099-01-01T00:00:00Z"}))
        with self.assertRaises(supervisor.SupervisorError):
            sup.tick()
        self.assertEqual(sup.authorize({})[0], False)
        self.assertEqual(self.calls(), [])

    def test_serve_ticks_until_disabled_and_wakes_on_a_note(self):
        self.supervised()
        self.assertEqual(self.factory("serve", "--max-ticks", "2", "--interval", "1")["served"], 2)
        self.factory("disable")
        served = self.factory("serve", "--interval", "1")
        self.assertEqual(served, {"served": 0, "stopped": "the Factory is not enabled on this machine"})


class GitTest(Base):
    def test_offline_changes_nothing_but_a_note(self):
        self.supervised("--auto-sync")
        git(self.eng, "remote", "set-url", "origin", str(self.root / "no-such-remote.git"))
        report = self.tick()
        self.assertEqual(report["notes"], ["Could not reach the shared repository; using what was fetched before."])
        self.assertEqual((report["state"], len(report["started"])), ("supervised", 1))
        self.wait()
        self.tick()
        json.loads((self.eng / ".factory/intake/ledger.json").read_text())
        self.assertEqual([e["seq"] for e in self.events()], list(range(1, len(self.events()) + 1)))

    def test_fetched_work_is_discovered_without_moving_the_checkout(self):
        self.first()
        self.enable("--auto-sync")
        self.tick()
        self.wait()
        self.tick()
        # A ready folder is merged on the shared repository by someone else; the engineer has not pulled.
        other = self.clone("eng2", "Other Engineer")
        slice_id = self.slice(self.a, "Arrived while away")
        target = other / "product/ready" / slice_id
        target.mkdir(parents=True)
        for name, text in self.folders[slice_id].items():
            (target / name).write_text(text)
        git(other, "add", "-A")
        git(other, "commit", "-q", "-m", "ready while away")
        git(other, "push", "-q", "origin", "main")
        before = self.checkout()
        report = self.tick()
        self.assertEqual(self.checkout(), before)  # fetched, never checked out or reset
        self.assertEqual(self.tickets(), ["LOCAL-001", "LOCAL-002"])  # discovered and taken in
        # The spec comes from the verified folder, not the checkout, so it is dispatched without pulling.
        self.assertEqual([item["slice_id"] for item in report["dispatched"]], ["SLICE-002"])

    def test_existing_hooks_are_preserved(self):
        self.first()
        hooks = self.eng / ".git/hooks"
        hooks.mkdir(exist_ok=True)
        mine = "#!/bin/sh\n# my own hook\necho merged >> \"$(git rev-parse --show-toplevel)/my-hook.log\"\n"
        (hooks / "post-merge").write_text(mine)
        (hooks / "post-merge").chmod(0o755)
        self.enable("--hooks")
        text = (hooks / "post-merge").read_text()
        self.assertTrue(text.startswith(mine))
        self.assertIn(service.BEGIN, text)
        self.assertIn(" factory wake --event post-merge", text)
        self.assertEqual(subprocess.run(["git", "config", "--get", "core.hooksPath"], cwd=str(self.eng), capture_output=True, text=True).stdout, "")  # never set
        done = subprocess.run(["sh", str(hooks / "post-merge")], cwd=str(self.eng), capture_output=True, text=True)
        self.assertEqual((done.returncode, done.stdout, done.stderr), (0, "", ""))
        deadline = time.time() + 10
        while not self.local("wake").exists() and time.time() < deadline:
            time.sleep(0.1)
        self.assertEqual(json.loads(self.local("wake").read_text())["event"], "post-merge")
        self.assertEqual((self.eng / "my-hook.log").read_text(), "merged\n")
        self.assertEqual(self.calls(), [])  # a hook starts no agent
        self.factory("disable")
        self.assertEqual((hooks / "post-merge").read_text(), mine)
        self.assertTrue(os.access(str(hooks / "post-merge"), os.X_OK))
        self.assertFalse((hooks / "post-checkout").exists())  # the ones MACH created are gone

    def test_a_project_that_manages_its_own_hooks_is_left_alone(self):
        self.first()
        git(self.eng, "config", "core.hooksPath", ".husky")
        done = self.enable("--hooks")
        self.assertEqual(done["git_hooks"]["installed"], [])
        self.assertIn("manages its own hooks", done["git_hooks"]["skipped"])
        self.assertEqual(git(self.eng, "config", "--get", "core.hooksPath").strip(), ".husky")
        self.assertFalse((self.eng / ".husky").exists())

    def test_a_broken_hook_target_never_fails_git(self):
        self.supervised("--hooks")
        text = (self.eng / ".git/hooks/post-merge").read_text().replace(str(SCRIPTS / "run.py"), "/no/such/run.py")
        (self.eng / ".git/hooks/post-merge").write_text(text)
        self.assertEqual(subprocess.run(["sh", str(self.eng / ".git/hooks/post-merge")], cwd=str(self.eng), capture_output=True).returncode, 0)


class ServiceTest(Base):
    def test_the_persistent_service_is_installed_only_on_request_and_binds_nothing(self):
        self.first()
        self.enable()
        self.assertFalse(service.agent_path(self.eng).parent.exists())  # enabling alone installs no service
        self.assertFalse(self.launchctl_log.exists())
        self.factory("disable")
        done = self.enable("--persistent")
        import plistlib
        path = service.agent_path(self.eng)
        self.assertEqual(Path(done["persistent_service"]["definition"]), path)
        self.assertTrue(str(path).startswith(str(self.home)))
        with path.open("rb") as handle:
            definition = plistlib.load(handle)
        # --stay: the service keeps the supervisor up, where one a pull started ends when nothing is left to do.
        self.assertEqual(definition["ProgramArguments"], [sys.executable, str(SCRIPTS / "run.py"), "--project", str(self.eng), "factory", "serve"])
        self.assertEqual((definition["RunAtLoad"], definition["KeepAlive"]), (True, {"SuccessfulExit": False}))
        for key in ("Sockets", "MachServices", "inetdCompatibility", "UserName", "GroupName"):
            self.assertNotIn(key, definition)  # no listener of any kind, and never another user
        calls = [json.loads(line) for line in self.launchctl_log.read_text().splitlines()]
        self.assertEqual([call[0] for call in calls], ["bootout", "bootstrap"])
        self.assertEqual(calls[1], ["bootstrap", f"gui/{os.getuid()}", str(path)])
        self.assertTrue(policy.read(self.eng)["persistent"])
        self.factory("disable")
        self.assertFalse(path.exists())
        self.assertEqual(json.loads(self.launchctl_log.read_text().splitlines()[-1]), ["bootout", f"gui/{os.getuid()}/{service.label(self.eng)}"])

    def test_no_module_opens_a_network_listener(self):
        for name in ("supervisor.py", "executor.py", "policy.py", "activation.py", "service.py", "intake.py", "run.py"):
            source = (SCRIPTS / name).read_text()
            for word in ("import socket", "socketserver", "http.server", "HTTPServer", ".bind(", ".listen(", "0.0.0.0", "asyncio.start_server", "xmlrpc"):
                self.assertNotIn(word, source, f"{name}: {word}")
            for word in ("dangerously", "bypassPermissions", "--no-verify", "sudo "):
                self.assertNotIn(word, source.replace('"dangerously" in tool', ""), f"{name}: {word}")

    def test_only_macos_gets_a_persistent_service(self):
        with mock.patch.object(service.sys, "platform", "linux"):
            with self.assertRaises(service.ServiceError):
                service.install_agent(self.eng, SCRIPTS / "run.py")
        self.assertFalse(self.launchctl_log.exists())


class SessionLookupTest(unittest.TestCase):
    """service.find_session_pid's real walk up the process tree, with the process table stood in for: the nearest ancestor that
    is Claude Code, and nothing else (no fallback to a terminal, a multiplexer or the desktop app)."""

    def walk(self, table, commands=None):
        """table: pid -> (parent pid, comm). The walk starts at pid 100, this command."""
        with mock.patch.object(service, "parent_of", lambda pid: table.get(pid, (None, ""))), \
                mock.patch.object(service, "command_line", lambda pid: (commands or {}).get(pid, "")):
            return REAL_FIND_SESSION_PID(100)

    def test_the_native_build(self):
        self.assertEqual(self.walk({100: (90, "python3"), 90: (80, "/Users/x/.local/bin/claude"), 80: (1, "-zsh")}), 90)

    def test_the_npm_build_runs_under_node(self):
        table = {100: (90, "python3"), 90: (80, "node"), 80: (1, "-zsh")}
        self.assertEqual(self.walk(table, {90: "node /usr/local/lib/node_modules/@anthropic-ai/claude-code/cli.js --resume"}), 90)
        self.assertEqual(self.walk(table, {90: "node --no-warnings /opt/homebrew/bin/claude"}), 90)
        self.assertIsNone(self.walk(table, {90: "node /srv/app/server.js"}), "another node program is not Claude Code")

    def test_the_desktop_app_above_a_claude_child_the_child_wins(self):
        # This command (100) runs in a shell (90) of the claude process (80) the desktop app (70) started.
        table = {100: (90, "python3"), 90: (80, "/bin/zsh"), 80: (70, "/Applications/Claude.app/Contents/Resources/app/claude"),
                 70: (1, "/Applications/Claude.app/Contents/MacOS/Claude")}
        self.assertEqual(self.walk(table), 80)

    def test_a_plain_terminal_tmux_or_the_desktop_app_alone_is_no_session(self):
        for table in ({100: (90, "-zsh"), 90: (80, "login"), 80: (1, "/System/Applications/Utilities/Terminal.app/Contents/MacOS/Terminal")},
                      {100: (90, "bash"), 90: (80, "tmux"), 80: (1, "tmux")},
                      {100: (90, "python3"), 90: (80, "/bin/zsh"), 80: (1, "/Applications/Claude.app/Contents/MacOS/Claude")}):
            with self.subTest(top=table[max(k for k in table if table[k][0] == 1)][1]):
                self.assertIsNone(self.walk(table))

    def test_an_unreadable_ancestry_is_no_session(self):
        self.assertIsNone(self.walk({}))

    def lookup(self, table, env):
        with mock.patch.object(service, "parent_of", lambda pid: table.get(pid, (None, ""))), mock.patch.object(service, "command_line", lambda pid: ""), \
                mock.patch.dict(os.environ, env, clear=False):
            for name in ("CLAUDECODE", "CLAUDE_PID"):
                if name not in env:
                    os.environ.pop(name, None)
            return service.session_lookup()

    def test_where_ps_is_refused_the_process_claude_code_names_is_the_session(self):
        me = os.getpid()  # a process that is certainly running
        self.assertEqual(self.lookup({}, {"CLAUDECODE": "1", "CLAUDE_PID": str(me)}), {"pid": me, "by": "environment", "ps_read": False})

    def test_ps_wins_where_it_can_be_read(self):
        table = {os.getpid(): (90, "python3"), 90: (80, "/Users/x/.local/bin/claude"), 80: (1, "-zsh")}
        self.assertEqual(self.lookup(table, {"CLAUDECODE": "1", "CLAUDE_PID": str(os.getpid())}), {"pid": 90, "by": "ps", "ps_read": True})

    def test_a_named_process_counts_only_inside_claude_code_and_only_while_it_runs(self):
        gone = subprocess.Popen([sys.executable, "-c", "pass"])
        gone.wait()
        for env in ({"CLAUDE_PID": str(os.getpid())}, {"CLAUDECODE": "1"}, {"CLAUDECODE": "1", "CLAUDE_PID": "not a number"},
                    {"CLAUDECODE": "1", "CLAUDE_PID": "1"}, {"CLAUDECODE": "1", "CLAUDE_PID": str(gone.pid)}):
            with self.subTest(env=env):
                self.assertEqual(self.lookup({}, env), {"pid": None, "by": None, "ps_read": False})


class BoundaryTest(Base):
    """The allow list is a real boundary only with restricted mode, no MCP servers, MACH as the only plugin and a clean environment."""

    def test_the_command_is_restricted_and_the_consented_list_comes_last(self):
        argv = executor.command("claude", "mach:belt", ["LOCAL-001"], "merge", ["Read", "Bash(git log *)", "Edit", "mcp__mail__send"], 5, "s-1",
                                Path("/plugins/mach"), [Path("/plugins/mach")], ["Edit(//plugins/mach/**)"])
        for flag in ("--restricted", "--strict-mcp-config"):
            self.assertIn(flag, argv)
        self.assertEqual([argv[argv.index(flag) + 1] for flag in ("--permission-mode", "--permission-prompts", "--tools", "--plugin-dir", "--add-dir")],
                         ["default", "none", "Read,Bash,Edit", "/plugins/mach", "/plugins/mach"])  # only built-in tools the list names exist in the run
        self.assertEqual(argv[argv.index("--allowedTools") + 1:], ["Read", "Bash(git log *)", "Edit", "mcp__mail__send"])
        self.assertEqual(argv[argv.index("--disallowedTools") + 1:argv.index("--max-budget-usd")], ["Edit(//plugins/mach/**)"])
        self.assertFalse([part for part in argv if "dangerously" in part or "bypass" in part.lower() or part == "--bare"])
        with self.assertRaises(ValueError):
            executor.command("claude", "mach:belt", ["LOCAL-001"], None, ["Read"], 5, "s-1", Path("relative/plugin"))
        with self.assertRaises(ValueError):
            executor.command("claude", "mach:belt", ["LOCAL-001"], None, ["Bash(*)"], 5, "s-1", Path("/plugins/mach"))

    def test_no_key_token_or_secret_reaches_the_run(self):
        leaked = {"ANTHROPIC_API_KEY": "sk-ant-leak-1", "CLAUDE_CODE_OAUTH_TOKEN": "oauth-leak-2", "GITHUB_TOKEN": "ghp-leak-3", "AWS_SECRET_ACCESS_KEY": "aws-leak-4",
                  "NPM_TOKEN": "npm-leak-5", "DB_PASSWORD": "pw-leak-6", "SSH_AUTH_SOCK": "/tmp/agent-leak-7", "HTTPS_PROXY": "http://user:pw-leak-8@proxy.test:8080",
                  "CLAUDE_CODE_SESSION_ID": "session-leak-9", "LANG": "en_US.UTF-8", "NO_PROXY": "localhost"}
        with mock.patch.dict(os.environ, leaked):
            self.supervised()
            self.tick()
            self.wait()
        calls = self.calls(runs_only=False)
        self.assertEqual(len(calls), 2)  # the preflight's probe and the execution: both get the same clean environment
        for call in calls:
            env = call["env"]
            self.assertEqual([name for name in env if re.search("KEY|TOKEN|SECRET", name, re.IGNORECASE)], [])
            for value in leaked.values():
                if "leak" in value:
                    self.assertNotIn(value, json.dumps(env))
            self.assertEqual((env["LANG"], env["NO_PROXY"], env["CLAUDE_CODE_PRINT_BG_WAIT_CEILING_MS"]), ("en_US.UTF-8", "localhost", "0"))
            self.assertTrue(set(env) - OS_ADDED_ENV <= set(executor.PASSED_ENV) | set(executor.PROXY_ENV) | set(executor.ENV) | {executor.EXECUTION_ENV}, sorted(env))
        self.assertEqual(executor.environment({"PATH": "/bin", "HTTPS_PROXY": "http://proxy.test:3128", "MY_API_KEY": "k"}),
                         {"PATH": "/bin", "HTTPS_PROXY": "http://proxy.test:3128", **executor.ENV})

    def test_a_script_install_gets_a_stable_generated_plugin_in_ignored_local_state(self):
        installed = subprocess.run([sys.executable, str(ROOT / "bin" / "mach-installer"), "install", "--project", str(self.eng)], capture_output=True, text=True)
        self.assertEqual(installed.returncode, 0, installed.stderr + installed.stdout)
        run_script = self.eng / ".claude/skills/mach/scripts/run.py"
        folder = self.eng / ".factory/local/claude-plugin"
        first = executor.plugin(self.eng, run_script)
        self.assertEqual((first["kind"], first["plugin_dir"], first["workflow"], first["add_dirs"]), ("project", folder, "mach:belt", []))
        self.assertIn(f"Edit(/{folder}/**)", first["denied"])
        self.assertEqual(subprocess.run(["git", "check-ignore", "-q", ".factory/local/claude-plugin/workflows/belt.js"], cwd=str(self.eng)).returncode, 0)
        # The installer's renames are undone exactly: the run sees MACH as the plugin it was installed from.
        self.assertEqual((folder / "workflows/belt.js").read_text(), (ROOT / "workflows/belt.js").read_text())
        for agent in (ROOT / "agents").glob("*.md"):
            self.assertEqual((folder / "agents" / agent.name).read_text(), agent.read_text(), agent.name)
        for name in ("run", "build", "intent", "review", "verify", "audit", "merge", "cleanup", "observe", "ticket"):
            source = ROOT / "skills" / name
            for path in source.rglob("*"):
                if path.is_file() and "__pycache__" not in path.parts:
                    self.assertEqual((folder / "skills" / name / path.relative_to(source)).read_bytes(), path.read_bytes(), str(path))
        self.assertFalse((folder / "skills/studio").exists())  # a product manager's skill has no place in an unattended run
        self.assertEqual(json.loads((folder / ".claude-plugin/plugin.json").read_text())["name"], "mach")
        # The path never changes, and an unchanged install is not rewritten under a running execution.
        stamp = (folder / executor.PLUGIN_STAMP).stat().st_mtime_ns
        self.assertEqual(executor.plugin(self.eng, run_script)["plugin_dir"], folder)
        self.assertEqual((folder / executor.PLUGIN_STAMP).stat().st_mtime_ns, stamp)
        # A reinstall or an edit to the installed files is picked up, at the same path, with nothing left beside it.
        with (self.eng / ".claude/agents/mach-builder.md").open("a") as out:
            out.write("\nChanged by the engineer.\n")
        self.assertEqual(executor.plugin(self.eng, run_script)["plugin_dir"], folder)
        self.assertTrue((folder / "agents/builder.md").read_text().endswith("Changed by the engineer.\n"))
        self.assertEqual(sorted(path.name for path in (self.eng / ".factory/local").iterdir()), ["claude-plugin"])
        # Never through a symbolic link, which could point anywhere.
        shutil.rmtree(str(folder))
        elsewhere = self.root / "elsewhere"
        elsewhere.mkdir()
        folder.symlink_to(elsewhere)
        with self.assertRaises(executor.PluginError):
            executor.plugin(self.eng, run_script)
        self.assertEqual(list(elsewhere.iterdir()), [])
        # Installed as a plugin, MACH is loaded from the plugin's own folder, which the file tools may read but not change.
        as_plugin = executor.plugin(self.eng, SCRIPTS / "run.py")
        self.assertEqual((as_plugin["kind"], as_plugin["plugin_dir"], as_plugin["add_dirs"]), ("plugin", ROOT, [ROOT]))
        self.assertIn(f"Edit(/{ROOT}/**)", as_plugin["denied"])


class EventsTest(Base):
    def test_supervisor_events_are_versioned_attributed_and_carry_no_prompt(self):
        self.supervised()
        self.tick()
        self.wait()
        self.tick()
        events = self.events()
        runner = policy.read(self.eng)["runner_id"]
        keys = {"schema_version", "seq", "at", "type", "source_commit", "epic_id", "issue", "slice_id", "revision", "ticket_id",
                "runner_id", "execution_id", "source", "cause", "refs", "data"}
        for event in events:
            self.assertEqual(set(event), keys)
            self.assertEqual(event["schema_version"], 3)
            self.assertIn(event["type"], intake.EVENT_TYPES)
            self.assertIn(event["source"], ("supervisor", "engineer", "intake"))
            self.assertEqual(event["runner_id"], runner)
        started = next(e for e in events if e["type"] == "execution.started")
        self.assertEqual((started["ticket_id"], started["slice_id"], started["data"]["workflow"], started["data"]["until"]), ("LOCAL-001", "SLICE-001", "mach:belt", None))
        self.assertEqual(started["refs"], {"execution": f".factory/local/executions/{started['execution_id']}/", "cell": ".factory/worktrees/LOCAL-001/cell.json"})
        log = (self.eng / ".factory/intake/events.jsonl").read_text()
        for secret in ("Run the workflow named", "--allowedTools", "Use the Workflow tool"):
            self.assertNotIn(secret, log)
        schema = json.loads((ROOT / "docs/mach-next/schemas/factory-event.schema.json").read_text())
        self.assertEqual((sorted(schema["required"]), schema["properties"]["type"]["enum"], schema["properties"]["schema_version"]), (sorted(keys), list(intake.EVENT_TYPES), {"const": 3}))
        policy_schema = json.loads((ROOT / "docs/mach-next/schemas/runner-policy.schema.json").read_text())
        stored = json.loads(self.local("runner.json").read_text())
        self.assertEqual(sorted(policy_schema["required"]), sorted(stored))
        self.assertEqual(policy_schema["properties"]["schema_version"], {"const": policy.POLICY_VERSION})


if __name__ == "__main__":
    unittest.main()
