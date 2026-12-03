"""MACH 0.37.0: `/mach pull` does one thing, and never picks a parked ticket.

Part 2 of the request: before handing a batch to a background Factory, pull asks whether a Factory execution can start here at all
(the organization's managed settings, read the doctor's way, and what the last execution or check with Claude Code recorded). When none
can, it dispatches by the person's command and runs the batch in the conversation, saying so in one line; it never claims work has
started unless an execution is running; and a supervisor that took tickets and finds it cannot start them gives them back.
Part 1, the Factory's side: a ticket a person parked is never dispatched, handed over or counted against a limit by the Factory's own
choice, and pull's report lists it with who parked it, when and why.

The fixture is test_mach_pull's: slices are GitHub issues marked ready in the stand-in for gh, the detached supervisor start is only
recorded, and nothing reaches the network. No test starts a supervisor process or Claude Code. Managed settings are read from the file
MACH_MANAGED_SETTINGS names, as the doctor's tests do, never from this computer's own.
"""

import json
import os
import subprocess
import sys
import unittest
from pathlib import Path
from unittest import mock

ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT / "tests"))
sys.path.insert(0, str(ROOT / "skills" / "run" / "scripts"))
import activation  # noqa: E402
import executor  # noqa: E402
import pull  # noqa: E402
import run  # noqa: E402
import supervisor  # noqa: E402
from test_mach_product_issues import git  # noqa: E402
from test_mach_pull import FAKE_CLAUDE, FAKE_PID, PullBase  # noqa: E402

PARKED = {"by": "Dana Smith", "at": "2026-12-01T09:30:00Z", "why": "It needs the production identity service, which we get at release.",
          "via": "terminal", "stage": "planned", "needs": None}


class FactoryHere(PullBase):
    """A project where a background Factory could run, as test_mach_pull's HandOverTest sets it up: a stand-in for Claude Code on the
    PATH (never run by a pull), the audit gate off, three places."""

    def setUp(self):
        super().setUp()
        claude = self.root / "bin" / "claude"
        claude.write_text(FAKE_CLAUDE)
        claude.chmod(0o755)
        self.settings(max_parallel=3)
        data = json.loads((self.eng / ".factory/config.json").read_text())
        data["build"] = {"require_audit": False}
        (self.eng / ".factory/config.json").write_text(json.dumps(data))
        self.managed = self.root / "managed-settings.json"
        patcher = mock.patch.dict(os.environ, {"MACH_MANAGED_SETTINGS": str(self.managed)})
        patcher.start()
        self.addCleanup(patcher.stop)

    def sideload_off(self):
        self.managed.write_text(json.dumps({"disableSideloadFlags": True}))

    def owners(self):
        return {key: entry.get("owner") for key, entry in self.ledger()["slices"].items()}

    def record(self):
        path = self.eng / ".factory/local" / executor.CANNOT_START
        return json.loads(path.read_text()) if path.exists() else None

    def where_lines(self, report):
        return [line for line in report["in_words"] if line.startswith(pull.RUNS_HERE)]

    def claims_a_start(self, report):
        text = " ".join(report["in_words"])
        return "has started" in text or "carries on in the background" in text


class ManagedSettingsTest(FactoryHere):
    def test_three_ready_slices_run_here_with_the_one_line_and_no_hand_over(self):
        """The request's first check: under managed settings that set disableSideloadFlags, /mach pull with three ready slices starts
        those three in the conversation, with no other command."""
        self.sideload_off()
        numbers = [str(number) for number in self.issues(3)]
        report = self.pull()
        factory = report["factory"]
        self.assertEqual([item["ticket_id"] for item in report["start_now"]], numbers)
        self.assertEqual({(item["how"], item["by"]) for item in report["start_now"]}, {("dispatched", "here")})
        self.assertEqual(report["run"], numbers)
        self.assertEqual(report["workflow_args"]["tickets"], numbers)
        self.assertEqual((factory["handed_over"], factory["supervisor"], factory["tickets"]), (False, "none", []))
        self.assertEqual((report["factory_started"], factory["execution_running"], factory["executing"]), (False, False, []))
        self.assertEqual(self.detached, [], "no supervisor was started")
        self.assertFalse((self.eng / ".factory/local/runner.json").exists(), "nothing was turned on for a Factory that cannot run")
        self.assertEqual(set(self.owners().values()), {"engineer"}, "dispatched by the person's command")
        # The one line about where the work runs, and the reason in a second sentence that names no other command.
        [line] = self.where_lines(report)
        self.assertEqual(line, f"{pull.RUNS_HERE} {factory['why_not']}")
        self.assertIn("managed settings switch off --plugin-dir (disableSideloadFlags in", factory["why_not"])
        self.assertNotRegex(line, r"(^|[\s(])/mach", "no other command is suggested")
        self.assertNotIn("--here", " ".join(report["in_words"]))
        self.assertNotIn("factory disable", " ".join(report["in_words"]))
        self.assertFalse(self.claims_a_start(report), report["in_words"])
        self.assertEqual(factory["cannot_start"]["seen_in"], "managed-settings")
        self.assertEqual(self.record()["code"], "plugin-dir-refused")
        # The doctor reads the same settings the same way.
        import doctor
        path, _ = doctor.sideload_switched_off()
        self.assertEqual(path, self.managed)

    def test_once_the_setting_is_lifted_the_next_pull_hands_over_again(self):
        self.sideload_off()
        self.issues(1)
        self.assertFalse(self.pull()["factory"]["handed_over"])
        self.managed.write_text(json.dumps({"permissions": {}}))
        self.ready("SLICE-002", self.epic_number())
        report = self.pull()
        self.assertTrue(report["factory"]["handed_over"], report["factory"])
        self.assertIsNone(self.record(), "a record only the settings made goes with them")

    def test_an_execution_that_could_not_start_is_the_reason_until_one_starts(self):
        """The record an execution or a check with Claude Code left decides the next pull too, without running the slow check."""
        executor.record_cannot_start(self.eng, "flag-missing", "This Claude Code does not offer --restricted, which every Factory execution needs.",
                                     "execution")
        numbers = [str(number) for number in self.issues(2)]
        with mock.patch("policy.probe_claude", side_effect=AssertionError("a pull never runs the slow check")):
            report = self.pull()
        self.assertEqual((report["factory"]["handed_over"], report["run"]), (False, numbers))
        self.assertEqual(self.where_lines(report), [f"{pull.RUNS_HERE} This Claude Code does not offer --restricted, which every Factory execution needs."])
        self.assertEqual(self.record()["seen_in"], "execution", "a pull never clears it")


class WorkingFactoryTest(FactoryHere):
    def test_the_same_three_are_handed_over_as_today(self):
        """The request's second check: with a working background Factory, /mach pull hands the same three to it."""
        numbers = [str(number) for number in self.issues(3)]
        report = self.pull()
        factory = report["factory"]
        self.assertEqual((factory["handed_over"], factory["supervisor"], factory["pid"], factory["tickets"]), (True, "started", FAKE_PID, numbers))
        self.assertEqual(report["run"], [])
        self.assertEqual(set(self.owners().values()), {"supervisor"})
        self.assertEqual(len(self.detached), 1)
        self.assertEqual(self.where_lines(report), [])
        # Nothing is running yet: the Factory has the batch, and /mach status shows when it starts. No claim of progress.
        self.assertFalse(self.claims_a_start(report), report["in_words"])
        self.assertTrue(report["in_words"][0].startswith(f"The Factory has {numbers[0]}, {numbers[1]} and {numbers[2]}. /mach status shows when it starts"))
        self.assertEqual((report["factory_started"], factory["execution_running"]), (False, False))

    def test_work_is_said_to_have_started_only_while_an_execution_runs(self):
        (first,) = [str(number) for number in self.issues(1)]
        self.pull()
        lease = self.eng / ".factory/local/supervisor.json"
        lease.write_text(json.dumps({"instance": "running", "runner_id": "r", "pid": os.getpid(), "host": supervisor.platform.node(),
                                     "started_at": "2026-12-03T08:00:00Z", "heartbeat_at": "x", "expires_at": "2099-01-01T00:00:00Z",
                                     "lifetime": "background", "session_pid": None, "started_by": "factory start"}))
        ledger = self.ledger()
        ledger["supervisor"]["executions"]["x0000000000ab"] = {"execution_id": "x0000000000ab", "ticket_id": first, "slice_id": "SLICE-001",
                                                               "state": "started", "wrapper_pid": 4242, "started_at": "2026-12-03T08:01:00Z"}
        (self.eng / ".factory/intake/ledger.json").write_text(json.dumps(ledger))
        self.ready("SLICE-002", self.epic_number())
        with mock.patch.object(executor, "alive", lambda pid, execution_id: pid == 4242):
            report = self.pull()
        self.assertEqual((report["factory"]["executing"], report["factory"]["execution_running"], report["factory_started"]), ([first], True, True))
        self.assertIn(f"It is working on {first} now.", report["in_words"][0])
        # The same Factory with that execution gone: nothing is said to be running.
        self.ready("SLICE-003", self.epic_number())
        with mock.patch.object(executor, "alive", lambda pid, execution_id: False):
            report = self.pull()
        self.assertEqual((report["factory"]["execution_running"], report["factory_started"]), (False, False))
        self.assertNotIn("working on", report["in_words"][0])


class GiveBackTest(FactoryHere):
    """A supervisor that took tickets and then finds no execution can start gives them back, records why, and stops."""

    def factory_with_batch(self):
        numbers = [str(number) for number in self.issues(2)]
        self.assertTrue(self.pull()["factory"]["handed_over"])
        self.assertEqual(set(self.owners().values()), {"supervisor"})
        return numbers

    def test_an_execution_refused_plugin_dir_gives_the_batch_back_and_the_next_pull_runs_it_here(self):
        numbers = self.factory_with_batch()
        project = run.Project(self.eng)
        ticket = numbers[0]
        step = run.next_step(project, ticket, True)
        execution = "x0000000000cd"
        ledger = self.ledger()
        ledger["supervisor"]["executions"][execution] = {
            "execution_id": execution, "ticket_id": ticket, "slice_id": "SLICE-001", "state": "started", "wrapper_pid": None,
            "started_at": "2026-12-03T08:01:00Z", "runner_id": json.loads((self.eng / ".factory/local/runner.json").read_text())["runner_id"],
            "instance": "gone", "session_id": "s", "stage_at_start": step.get("stage"), "action_at_start": step.get("action"), "attempt": 1}
        (self.eng / ".factory/intake/ledger.json").write_text(json.dumps(ledger))
        home = self.eng / ".factory/local/executions" / execution
        home.mkdir(parents=True)
        (home / "started.json").write_text(json.dumps({"execution_id": execution, "wrapper_pid": 1, "started_at": "2026-12-03T08:01:00Z"}))
        (home / "result.json").write_text(json.dumps({"execution_id": execution, "ended": "exited", "exit_code": 1, "ended_at": "2026-12-03T08:01:02Z"}))
        (home / "stderr.log").write_text("Error: --plugin-dir is disabled by your organization's managed settings (disableSideloadFlags).\n")
        report = run.factory_context(project).sup.once()
        self.assertEqual((report["state"], sorted(report["given_back"])), ("cannot-start", sorted(numbers)))
        self.assertEqual(set(self.owners().values()), {"engineer"}, "given back as a person's take-over gives them")
        found = self.record()
        self.assertEqual((found["code"], found["seen_in"], sorted(found["given_back"]), found["told"]),
                         ("plugin-dir-refused", "execution", sorted(numbers), False))
        held = self.ledger()["supervisor"]
        self.assertEqual((held["attempts"], held["parked"]), ({}, {}), "no attempt counted and nothing stopped for a person")
        self.assertEqual(held["executions"][execution]["cannot_start"]["code"], "plugin-dir-refused")
        # The next pull says those tickets came back and runs them here, once.
        again = self.pull()
        self.assertEqual((again["factory"]["handed_over"], sorted(again["run"])), (False, sorted(numbers)))
        self.assertEqual(sorted(again["factory"]["came_back"]), sorted(numbers))
        self.assertIn(f"The Factory gave {numbers[0]} and {numbers[1]} back: it could not start them.", again["in_words"])
        self.assertEqual(len(self.where_lines(again)), 1)
        self.assertNotIn("came_back", self.pull()["factory"], "said once")

    def test_a_supervisor_under_managed_settings_gives_back_and_stops(self):
        numbers = self.factory_with_batch()
        self.sideload_off()
        report = run.factory_context(run.Project(self.eng)).sup.once()
        self.assertEqual((report["state"], sorted(report["given_back"])), ("cannot-start", sorted(numbers)))
        self.assertEqual(self.record()["seen_in"], "managed-settings")
        with mock.patch.object(supervisor.Supervisor, "tick", lambda sup: report):
            served = run.factory_context(run.Project(self.eng)).sup.serve(interval=1, max_ticks=5)
        self.assertEqual(served["served"], 1, "it stops itself on the first pass")
        self.assertIn("no execution can start here", served["stopped"])

    def test_an_execution_that_really_started_is_told_apart(self):
        executor.record_cannot_start(self.eng, "flag-missing", "This Claude Code does not offer --restricted, which every Factory execution needs.",
                                     "probe")
        home = self.eng / ".factory/local/executions/x0000000000ef"
        home.mkdir(parents=True)
        (home / "result.json").write_text(json.dumps({"ended": "exited", "exit_code": 0}))
        (home / "stream.jsonl").write_text(json.dumps({"type": "system", "subtype": "init", "session_id": "s"}) + "\n")
        facts = executor.outcome(self.eng, "x0000000000ef")
        self.assertEqual((facts["initialized"], facts["cannot_start"]), (True, None))


class CannotStartWordsTest(unittest.TestCase):
    def test_which_endings_say_no_execution_can_start(self):
        self.assertEqual(executor.cannot_start_reason("error: --plugin-dir is disabled (disableSideloadFlags)")["code"], "plugin-dir-refused")
        self.assertEqual(executor.cannot_start_reason("error: unknown option '--restricted'")["code"], "flag-missing")
        self.assertIsNone(executor.cannot_start_reason("error: unknown option '--colour'"))
        self.assertIsNone(executor.cannot_start_reason("API Error: 529 overloaded_error"))


class ParkedTicketTest(PullBase):
    """Part 1, the Factory's side: a parked ticket is never dispatched, handed over or counted by a pull."""

    def park(self, ticket):
        self.set_cell(ticket, parked=dict(PARKED))

    def cell_and_branch(self, ticket):
        cell = (self.eng / ".factory/worktrees" / ticket / "cell.json").read_text()
        branch = json.loads(cell).get("branch")
        head = subprocess.run(["git", "rev-parse", "--verify", "--quiet", f"refs/heads/{branch}"], cwd=str(self.eng), capture_output=True,
                              text=True).stdout.strip() if branch else None
        return cell, head

    def test_a_parked_ticket_takes_no_place_and_is_never_started(self):
        self.settings(max_parallel=1)
        first, second = [str(number) for number in self.issues(2)]
        report = self.pull()
        self.assertEqual(report["run"], [first])
        self.assertEqual(self.waiting(report)["SLICE-002"]["rule"], "ceiling")
        self.park(first)
        kept = self.cell_and_branch(first)
        for _ in range(2):  # any number of pulls
            report = self.pull()
            self.assertNotIn(first, report["run"])
            self.assertNotIn(first, [item["ticket_id"] for item in report["start_now"]])
            self.assertNotIn(first, [item["ticket_id"] for item in report["for_a_person"]])
            self.assertEqual(report["parked"], [{"ticket_id": first, "slice_id": "SLICE-001", "by": "Dana Smith", "at": "2026-12-01T09:30:00Z",
                                                 "why": PARKED["why"], "then": f"naming it ({run.skill('run')} {first}) carries it on from where it stopped"}])
            self.assertEqual(self.cell_and_branch(first), kept, "its work is kept as it is")
        # It took no place: the one place went to the next slice.
        self.assertIn(second, [item["ticket_id"] for item in self.pull("--dry-run")["start_now"]] + report["run"])
        line = next(line for line in report["in_words"] if line.startswith("Parked, not started: "))
        self.assertIn("Parked by Dana Smith on 2026-12-01: It needs the production identity service", line)
        plan = self.product("plan")
        self.assertEqual(plan["limits"]["active"], 1)
        self.assertEqual([item["ticket_id"] for item in plan["parked"]], [first])
        self.assertNotIn(first, [item["ticket_id"] for item in plan["runnable"]])
        self.assertNotIn("SLICE-001", plan["needs_person"])

    def test_a_slice_that_depends_on_a_parked_ticket_says_so(self):
        epic = self.epic()
        first = str(self.ready("SLICE-001", epic))
        self.pull()
        self.park(first)
        self.ready("SLICE-002", epic, depends=[int(first)])
        report = self.pull()
        wait = self.waiting(report)["SLICE-002"]
        self.assertEqual(wait["rule"], "blocked")
        self.assertIn(f"It waits for #{first}, parked.", wait["why"])
        self.assertNotIn("now active", wait["why"])
        rows = {row["slice_id"]: row for row in self.product("plan")["slices"]}
        self.assertEqual(rows["SLICE-002"]["depends_on"][0]["state"], "parked")

    def test_dispatch_ready_leaves_a_parked_ticket_alone(self):
        self.settings(max_parallel=1)
        first, second = [str(number) for number in self.issues(2)]
        self.pull()
        self.park(first)
        done = self.product("dispatch", "--ready")
        self.assertEqual(done["tickets"], [second], "the parked ticket takes no place and is not dispatched again")


class ParkedHandOverTest(FactoryHere):
    def test_a_parked_ticket_is_never_handed_to_the_factory(self):
        first, second = [str(number) for number in self.issues(2)]
        self.pull("--here")
        self.park(first)
        report = self.pull()
        self.assertEqual(report["factory"]["tickets"], [second])
        self.assertEqual(self.owners()["SLICE-001"], "engineer", "its owner is left as it was")
        self.assertEqual([item["ticket_id"] for item in report["parked"]], [first])

    def park(self, ticket):
        self.set_cell(ticket, parked=dict(PARKED))


class WorktreeHintTest(unittest.TestCase):
    """Part 3: the setting is suggested only while it is off; when it is on, what Git was refused is said instead."""

    def test_the_hint_reads_the_setting_first(self):
        sys.path.insert(0, str(ROOT / "skills" / "intent" / "scripts"))
        import tempfile
        import workspace
        with tempfile.TemporaryDirectory() as folder:
            project = Path(folder)
            git(project, "init", "-q")
            self.assertEqual(workspace.setting_hint(project), workspace.NEITHER_HINT)
            self.assertIn("git config extensions.worktreeConfig true", workspace.setting_hint(project))
            git(project, "config", "extensions.worktreeConfig", "true")
            said = workspace.setting_hint(project)
            self.assertNotIn("git config extensions.worktreeConfig true", said)
            self.assertIn("extensions.worktreeConfig is already on in this repository", said)
            self.assertIn(".git/worktrees", said)


if __name__ == "__main__":
    unittest.main()


class StatusSaysItRunsHereTest(unittest.TestCase):
    """0.37.0, joined: the status says once that the work runs here when no Factory execution can start, naming what came back."""

    def test_the_status_names_the_tickets_the_factory_gave_back(self):
        import tempfile
        with tempfile.TemporaryDirectory() as folder:
            root = Path(folder)
            (root / ".factory" / "local").mkdir(parents=True)
            project = run.Project(root)
            self.assertEqual(run.runs_here(project, [{"ticket_id": "13"}], None), {})
            executor.record_cannot_start(root, "plugin-dir-off", "The organization's settings switch off --plugin-dir.", "execution", given_back=["13", "99"])
            said = run.runs_here(project, [{"ticket_id": "13"}, {"ticket_id": "14"}], None)["runs_here"]
            self.assertEqual(said["given_back"], ["13"], "a ticket that is no longer open is not named")
            self.assertIn("the work runs here, in this conversation", said["in_words"])
            self.assertIn("It gave back 13, which is carried on here.", said["in_words"])
            self.assertNotIn("/mach", said["in_words"], "no other command is suggested")
            self.assertEqual(run.runs_here(project, [{"ticket_id": "13"}], "13"), {}, "a supervised execution is told nothing of it")


class TheRequestsScenarioTest(PullBase):
    """0.37.0, the parts joined, with no record written by hand: a person parks a ticket with their own command, real pulls leave
    it exactly as it is and give its place to the next slice, and naming it carries it on."""

    def run_main(self, *argv):
        import io
        from contextlib import redirect_stderr, redirect_stdout
        out, err = io.StringIO(), io.StringIO()
        with redirect_stdout(out), redirect_stderr(err):
            code = run.main(["--project", str(self.eng), *argv])
        return code, out.getvalue(), err.getvalue()

    def test_park_pull_pull_then_name_it(self):
        self.settings(max_parallel=1)
        first, second = [str(number) for number in self.issues(2)]
        self.assertEqual(self.pull()["run"], [first])
        code, out, err = self.run_main("park", first, "It needs the production identity service, which we get at release.")
        self.assertEqual(code, 0, err + out)
        record = self.cell(first)["parked"]
        self.assertEqual((record["why"], record["via"]), ("It needs the production identity service, which we get at release.", "terminal"))
        kept = ParkedTicketTest.cell_and_branch(self, first)
        for _ in range(2):
            report = self.pull()
            self.assertNotIn(first, report["run"])
            self.assertEqual([item["ticket_id"] for item in report["parked"]], [first])
            self.assertEqual(ParkedTicketTest.cell_and_branch(self, first), kept)
        self.assertIn(second, report["run"], "the parked ticket's place went to the next slice")
        step = run.next_step(run.Project(self.eng), first, True)
        self.assertEqual((step["action"], step["needs"]), ("stop", "parked"))
        # Naming it is the one step that brings it back.
        started = run.fresh_rounds(run.Project(self.eng), [first], start="ticket")
        self.assertNotIn("parked", self.cell(first))
        self.assertEqual(self.cell(first)["parkings"][-1]["unparked"]["how"], "named")
        self.assertTrue(any("unparked" in line.lower() or "parked" in line.lower() for line in started.get("said") or []), started)
        self.assertNotEqual(run.next_step(run.Project(self.eng), first, True).get("needs"), "parked")
