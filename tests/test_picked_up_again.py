"""MACH 0.36.0, the run side of fast builds: work is picked up again after an agent ends on something that is not about the
work; a suite stopped by its time limit is not a round; and where a building or built ticket's time went is shown.

The build station's new records (`whole_suite`, `test_time`, `estimate`, a task's `attempts`, the `suite-time-limit` reason code)
are written into build.json and lifecycle.jsonl by hand here, so these tests do not depend on the build station's code."""

import json
import shutil
import subprocess
import sys
import tempfile
import unittest
from datetime import datetime, timedelta, timezone
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT / "skills" / "run" / "scripts"))
sys.path.insert(0, str(ROOT / "tests"))
import act  # noqa: E402
import decide  # noqa: E402
import executor  # noqa: E402
import explain  # noqa: E402
import pickup  # noqa: E402
import run  # noqa: E402
import supervisor  # noqa: E402
import timing  # noqa: E402

TICKET = "LOCAL-001"
NOW = datetime(2026, 12, 2, 12, 0, tzinfo=timezone.utc)


class Base(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.project = Path(self.tmp.name).resolve()
        (self.project / ".factory").mkdir()

    def write(self, name, data, ticket=TICKET):
        path = self.project / ".factory" / "worktrees" / ticket / name
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(data if isinstance(data, str) else json.dumps(data), encoding="utf-8")

    def cell(self, stage="building", **info):
        self.write("cell.json", {"ticket_id": TICKET, "risk": "Medium", "stage": stage, **info})

    def lifecycle(self, *records):
        self.write("lifecycle.jsonl", "\n".join(json.dumps(record) for record in records) + "\n")

    def run_cmd(self, *argv):
        import io
        from contextlib import redirect_stderr, redirect_stdout
        out, err = io.StringIO(), io.StringIO()
        with redirect_stdout(out), redirect_stderr(err):
            code = run.main(["--project", str(self.project), *argv])
        return code, out.getvalue(), err.getvalue()

    def decide_one(self, ticket=TICKET):
        project = run.Project(self.project)
        result = decide.main([ticket], self.project, config=project.config, next_step=lambda name: run.next_step(project, name, False), now=NOW)
        [item] = result["tickets"]
        for option in item["options"]:
            self.assertTrue(option["does"].endswith(".") and ". " not in option["does"], option["does"])
        self.assertLessEqual(sum(1 for option in item["options"] if option["recommended"]), 1)
        return item


class RecognisingTest(unittest.TestCase):
    """What counts as an ending that is not about the work, from the words the API or Claude Code leave."""

    def test_network_rate_overload_and_server_errors_are_recognised(self):
        cases = {
            "API Error: Connection error. getaddrinfo ENOTFOUND api.anthropic.com": "network",
            "Error: fetch failed (ECONNRESET)": "network",
            "API Error: 429 {\"type\":\"error\",\"error\":{\"type\":\"rate_limit_error\"}}": "rate-limit",
            "API Error: 529 overloaded_error": "overloaded",
            "API Error: 503 Service Unavailable": "server-error",
        }
        for text, code in cases.items():
            self.assertEqual(pickup.classify(text), code, text)

    def test_the_account_and_the_work_are_not_recognised(self):
        for text in ("Your credit balance is too low", "429 usage limit reached for this billing period", "AssertionError: 2 != 3",
                     "", None, "The build gate refused task T05"):
            self.assertIsNone(pickup.classify(text), text)

    def test_the_supervisor_reads_it_from_the_run_it_left(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            home = executor.folder(root, "x000000000001")
            home.mkdir(parents=True)
            (home / "started.json").write_text(json.dumps({"wrapper_pid": 1, "started_at": "2026-12-02T10:00:00Z"}))
            (home / "result.json").write_text(json.dumps({"ended": "exited", "exit_code": 1, "ended_at": "2026-12-02T10:05:00Z"}))
            (home / "stream.jsonl").write_text(json.dumps({"type": "result", "is_error": True, "subtype": "error_during_execution",
                                                           "result": "API Error: Connection error. getaddrinfo ENOTFOUND api.anthropic.com"}) + "\n")
            self.assertEqual(executor.outcome(root, "x000000000001")["not_the_work"], "network")
            (home / "stream.jsonl").write_text(json.dumps({"type": "result", "is_error": True, "result": "Your credit balance is too low"}) + "\n")
            self.assertIsNone(executor.outcome(root, "x000000000001")["not_the_work"])
            (home / "result.json").write_text(json.dumps({"ended": "exited", "exit_code": -9, "ended_at": "2026-12-02T10:05:00Z"}))
            self.assertEqual(executor.outcome(root, "x000000000001")["not_the_work"], "cut-off", "killed from outside MACH")
            (home / "result.json").write_text(json.dumps({"ended": "exited", "exit_code": 0, "ended_at": "2026-12-02T10:05:00Z"}))
            (home / "stream.jsonl").write_text(json.dumps({"type": "result", "is_error": False, "result": json.dumps(
                {"tickets": [{"ticket": TICKET, "outcome": "interrupted", "stage": "building"}]})}) + "\n")
            self.assertEqual(executor.outcome(root, "x000000000001")["not_the_work"], "no-answer", "the belt's own word for it")
            (home / "result.json").write_text(json.dumps({"ended": "timed-out", "exit_code": -15, "ended_at": "2026-12-02T10:05:00Z"}))
            (home / "stream.jsonl").write_text("")
            self.assertIsNone(executor.outcome(root, "x000000000001")["not_the_work"], "MACH's own time limit is not a cut-off")


class RecordTest(Base):
    """run.py interrupted: each ending recorded as it happened; three starts again after 1, 5 and 15 minutes; then a stop."""

    def test_three_starts_again_with_growing_waits_then_a_stop_that_next_reports(self):
        self.cell()
        self.write("build.json", {"loop": 0, "tasks": [{"id": "T01", "status": "done"}, {"id": "T02", "status": "pending"}]})
        waits = []
        for number in range(1, 4):
            answer = pickup.record(self.project, TICKET, "build", "network", moment=NOW + timedelta(minutes=number))
            self.assertEqual((answer["retry"], answer["try"], answer["of"]), (True, number, 3))
            waits.append(answer["wait_seconds"])
            self.assertIn("not about the work", answer["said"])
            self.assertIn("no attempt or round is used", answer["said"])
        self.assertEqual(waits, [60, 300, 900])
        self.assertIsNone(pickup.stopped(self.project, TICKET))
        self.assertEqual(run.next_step(run.Project(self.project), TICKET, False)["action"], "build", "it starts again, it does not stop")
        last = pickup.record(self.project, TICKET, "build", "network", moment=NOW + timedelta(minutes=30))
        self.assertEqual((last["retry"], last["stopped"]), (False, True))
        for words in (f"{TICKET} stopped at 12:30 UTC", "could not be reached", "3 times, after 1, 5 and 15 minutes", "waits for a person"):
            self.assertIn(words, last["said"])
        found = run.next_step(run.Project(self.project), TICKET, False)
        self.assertEqual((found["action"], found["needs"]), ("stop", "interrupted"))
        self.assertIn("waits for a person", found["reason"])
        tries = json.loads(pickup.path(self.project, TICKET).read_text())["tries"]
        self.assertEqual([item["at"] for item in tries], ["2026-12-02T12:01:00Z", "2026-12-02T12:02:00Z", "2026-12-02T12:03:00Z", "2026-12-02T12:30:00Z"],
                         "each try is recorded when it happened, and only those")

    def test_work_that_moved_on_starts_the_count_again(self):
        self.cell()
        self.write("build.json", {"loop": 0, "tasks": [{"id": "T01", "status": "pending"}]})
        for _ in range(3):
            pickup.record(self.project, TICKET, "build", "rate-limit", moment=NOW)
        self.write("build.json", {"loop": 0, "tasks": [{"id": "T01", "status": "done"}]})
        self.assertEqual(pickup.record(self.project, TICKET, "build", "rate-limit", moment=NOW)["try"], 1)

    def test_the_command_records_and_waits(self):
        self.cell()
        code, out, err = self.run_cmd("interrupted", TICKET, "--step", "verify", "--why", "overloaded", "--by", "belt")
        self.assertEqual(code, 0, err)
        answer = json.loads(out)
        self.assertEqual((answer["retry"], answer["try"], answer["wait_seconds"]), (True, 1, 60))
        code, out, err = self.run_cmd("interrupted", TICKET, "--step", "verify", "--why", "it broke")
        self.assertEqual(code, 1)
        self.assertIn("--why is one of", err)
        slept = []
        clock = [NOW]
        data = json.loads(pickup.path(self.project, TICKET).read_text())
        data["retry_at"] = pickup.stamp(NOW + timedelta(seconds=300))
        pickup.save(self.project, TICKET, data)

        def sleep(seconds):
            slept.append(seconds)
            clock[0] += timedelta(seconds=seconds)
        first = pickup.wait(self.project, TICKET, sleep=sleep, clock_now=lambda: clock[0])
        self.assertEqual((first["ready"], first["seconds_left"], slept), (False, 190, [110.0]), "one call waits at most 110 seconds")
        for _ in range(2):
            last = pickup.wait(self.project, TICKET, sleep=sleep, clock_now=lambda: clock[0])
        self.assertEqual((last["ready"], sum(slept)), (True, 300.0))

    def test_a_persons_start_lifts_the_stop(self):
        self.cell()
        for _ in range(4):
            pickup.record(self.project, TICKET, "build", "network", moment=NOW)
        self.assertTrue(pickup.stopped(self.project, TICKET))
        run.fresh_rounds(run.Project(self.project), [TICKET])
        self.assertIsNone(pickup.stopped(self.project, TICKET))
        self.assertEqual(run.next_step(run.Project(self.project), TICKET, False)["action"], "build")


class DecideTest(Base):
    def test_a_ticket_stopped_after_the_last_try_offers_carry_on_first_and_recommended(self):
        self.cell()
        self.write("build.json", {"loop": 0, "tasks": [{"id": "T01", "status": "pending"}]})
        for _ in range(4):
            pickup.record(self.project, TICKET, "build", "network", moment=NOW)
        item = self.decide_one()
        self.assertEqual(item["state"], "interrupted")
        self.assertEqual([option["key"] for option in item["options"]], ["resume", "park", "abandon"])
        first = item["options"][0]
        self.assertEqual((first["label"], first["recommended"], first["do"]), ("Carry on", True, True))
        self.assertEqual(item["recommendation"]["basis"], "rule")
        for words in ("stopped at ", "12:00 UTC", "the API or the network could not be reached", "waits for a person"):  # today the time alone, later with its date
            self.assertIn(words, item["situation"]["summary"])

        project = run.Project(self.project)
        result = act.main(TICKET, "resume", self.project, by="Ada", via="terminal", station=lambda name, argv: (0, "{}", ""),
                          line=lambda: (_ for _ in ()).throw(RuntimeError("no ledger")),
                          carry_on=lambda: {"supervisor": "none", "why_not": "No Factory supervisor runs here."},
                          take_over=lambda *a, **k: {"taken": False, "other": "Nobody else had it."},
                          report=lambda name: decide.main([name], self.project, config=project.config,
                                                          next_step=lambda t: run.next_step(project, t, False), now=NOW))
        self.assertTrue(result["done"])
        self.assertIn("no attempt or round is used", result["now"])
        self.assertIsNone(pickup.stopped(self.project, TICKET))
        self.assertEqual(run.next_step(project, TICKET, False)["action"], "build", "the same step starts again")

    def test_a_ticket_the_factory_stopped_for_the_same_reason_says_so_and_carries_on_first(self):
        self.cell(stage="verified")
        ledger = self.project / ".factory" / "intake" / "ledger.json"
        ledger.parent.mkdir(parents=True)
        said = pickup.said_stopped(TICKET, "verify", "network", "2026-12-02T11:58:00Z", moment=NOW)
        ledger.write_text(json.dumps({"supervisor": {"parked": {TICKET: {"reason": said, "at": "2026-12-02T11:58:00Z", "code": "not-the-work"}}}}))
        item = self.decide_one()
        self.assertEqual(item["state"], "stopped")  # 0.37.0: "parked" is only a person's decision
        first = item["options"][0]
        self.assertEqual((first["key"], first["label"], first["recommended"], first["route"]), ("retry", "Carry on", True, f"factory resume --retry {TICKET}"))
        self.assertIn("stopped at 11:58 UTC", item["situation"]["summary"])


class SupervisorTest(Base):
    """The supervisor starts the same step again after 1, 5 and 15 minutes, counts no attempt, then parks it plainly."""

    class Line:
        def __init__(self):
            self.events = []

        def emit(self, ledger, kind, **fields):
            self.events.append((kind, fields))

    def supervisor(self, step):
        found = object.__new__(supervisor.Supervisor)
        found.root, found.outbox, found.line = self.project, [], self.Line()
        found.next_step = lambda ticket: step
        return found

    def finish(self, sup, ledger, number, ended):
        record = {"execution_id": f"x00000000000{number}", "ticket_id": TICKET, "state": "running", "stage_at_start": "building",
                  "action_at_start": "build", "session_id": None}
        ledger["supervisor"]["executions"][record["execution_id"]] = record
        facts = {"ended": True, "how": "exited", "exit_code": 1, "ended_at": ended, "is_error": True, "subtype": "error_during_execution",
                 "model_refused": None, "not_the_work": "network", "refused_tools": []}
        sup.finish(ledger, {"limits": {"max_attempts": 2}}, record, facts, known=True)
        return record

    def test_three_starts_again_then_parked_with_no_attempt_counted(self):
        self.cell()
        self.write("build.json", {"loop": 0, "tasks": [{"id": "T01", "status": "pending"}]})
        sup = self.supervisor({"stage": "building", "action": "build"})
        ledger = {"supervisor": {"executions": {}, "attempts": {}, "parked": {}}}
        for number in (1, 2, 3):
            self.finish(sup, ledger, number, f"2026-12-02T1{number}:00:00Z")
            entry = ledger["supervisor"]["attempts"][TICKET]
            self.assertEqual(entry["count"], 0, "an ending outside the work is not an attempt")
            self.assertEqual(entry["interrupted"]["tries"], number)
            self.assertEqual(ledger["supervisor"]["parked"], {})
        self.assertEqual([fields["not_the_work"]["retry_at"] for kind, fields in sup.line.events],
                         ["2026-12-02T11:01:00Z", "2026-12-02T12:05:00Z", "2026-12-02T13:15:00Z"])
        self.assertTrue(all(fields["attempt"] is None for kind, fields in sup.line.events))
        entry["interrupted"]["retry_at"] = pickup.stamp(datetime.now(timezone.utc) + timedelta(minutes=10))
        self.assertIn("starts the same step again at", sup.waiting_to_start_again(ledger["supervisor"], TICKET))
        self.finish(sup, ledger, 4, "2026-12-02T14:00:00Z")
        parked = ledger["supervisor"]["parked"][TICKET]
        self.assertEqual(parked["code"], "not-the-work")
        for words in ("stopped at", "could not be reached", "3 times, after 1, 5 and 15 minutes", "waits for a person"):
            self.assertIn(words, parked["reason"])
        self.assertEqual(sup.outbox, [("parked", TICKET, "building", "not-the-work")])


class SuiteTimeLimitTest(Base):
    """A join or a finish refused because the whole suite ran into audit.timeouts.test is not a round, and is shown as it is."""

    def refused(self, gate="build.join"):
        self.cell()
        self.write("build.json", {"loop": 0, "tasks": [{"id": "T01", "status": "done"}],
                                  "whole_suite": {"last_at": "2026-12-02T10:00:00Z", "last_seconds": 231.4, "runs": 4, "seconds_total": 902.1,
                                                  "limit_seconds": 300}})
        self.lifecycle({"at": "2026-12-02T10:00:00Z", "station": "build", "type": "gate.evaluated",
                        "data": {"gate": gate, "outcome": "refuse", "reason_code": "suite-time-limit"}})

    def test_it_uses_no_round_and_is_said_as_the_round_the_ticket_is_in(self):
        self.refused()
        report, _ = explain.explain(self.project, TICKET, {"stage": "building"}, {})
        self.assertEqual((report["rounds_used"], report["max_rounds"]), (1, 3), "the round being built, not one used up")
        self.assertEqual(explain.round_text(report), "in round 1 of 3")
        self.assertIn("Rounds: in round 1 of 3.", explain.human(report))
        self.assertNotIn("used", explain.round_text(report))

    def test_decide_says_the_limit_and_the_last_run_and_offers_more_time_first(self):
        self.refused()
        item = self.decide_one()
        self.assertEqual(item["state"], "build-gate")
        for words in ("stopped at the join", "stopped at 300 seconds by its time limit", "not a test failure", "used no round",
                      "The last full run took 3 min 51 s"):
            self.assertIn(words, item["situation"]["summary"])
        self.assertEqual(item["situation"]["round"]["text"], "in round 1 of 3")
        first = item["options"][0]
        self.assertEqual((first["key"], first["label"], first["recommended"], first["do"]), ("suite-time", "Give the suite more time", True, True))
        self.assertEqual(item["situation"]["suite_time"]["proposed_seconds"], 720, "3 x 231.4 s = 694.2 s, rounded up to a minute")

        (self.project / ".factory" / "config.json").write_text(json.dumps({"audit": {"min_tier": "silver"}, "build": {"suite": "checkpoints"}}))
        project = run.Project(self.project)
        result = act.main(TICKET, "suite-time", self.project, by="Ada", via="terminal", station=lambda name, argv: (0, "{}", ""),
                          line=lambda: (_ for _ in ()).throw(RuntimeError("no ledger")), carry_on=lambda: {"supervisor": "none"},
                          take_over=lambda *a, **k: {"taken": False, "other": "Nobody else had it."},
                          report=lambda name: decide.main([name], self.project, config=run.Project(self.project).config,
                                                          next_step=lambda t: run.next_step(project, t, False), now=NOW))
        self.assertTrue(result["done"])
        self.assertIn("720 seconds", result["now"])
        settings = json.loads((self.project / ".factory" / "config.json").read_text())
        self.assertEqual(settings, {"audit": {"min_tier": "silver", "timeouts": {"test": 720}}, "build": {"suite": "checkpoints"}},
                         "only the limit changes")

    def test_without_a_recorded_full_run_it_says_so_and_proposes_three_times_the_limit(self):
        self.refused(gate="build.finish")
        build = json.loads((self.project / ".factory" / "worktrees" / TICKET / "build.json").read_text())
        build["whole_suite"].pop("last_seconds")
        self.write("build.json", build)
        item = self.decide_one()
        self.assertIn("stopped at the finish", item["situation"]["summary"])
        self.assertIn("No full run of the suite is recorded yet.", item["situation"]["summary"])
        self.assertEqual(item["situation"]["suite_time"]["proposed_seconds"], 900)


class TimeShownTest(Base):
    def building(self):
        self.cell()
        self.write("build.json", {
            "loop": 0, "whole_suite": {"last_seconds": 231.4, "runs": 4, "seconds_total": 902.1, "limit_seconds": 700},
            "test_time": {"focused_runs": 31, "focused_seconds": 412.0},
            "estimate": {"says": "About 6 whole-suite runs of 4 min each, 35 min on tests in all, against 2 h 41 min the old way."},
            "tasks": [{"id": "T12", "status": "done", "attempts": {"green_failed": 4, "seconds": 3060.0}},
                      {"id": "T21", "status": "pending", "attempts": {"green_failed": 3, "seconds": 8100.0}},
                      {"id": "T22", "status": "pending", "attempts": {"green_failed": 1, "seconds": 60.0}}]})
        self.lifecycle({"at": "2026-12-01T08:00:00Z", "type": "station.entered"}, {"at": "2026-12-01T08:05:00Z", "type": "build.task_completed"},
                       {"at": "2026-12-01T14:05:00Z", "type": "build.task_completed"},  # 6 h with nothing recorded
                       {"at": "2026-12-01T14:09:00Z", "type": "build.task_completed"}, {"at": "2026-12-01T20:59:00Z", "type": "gate.evaluated"})

    def test_the_facts(self):
        self.building()
        found = timing.facts(self.project / ".factory" / "worktrees" / TICKET)
        self.assertEqual([item["task"] for item in found["struggling"]], ["T12", "T21"])
        self.assertEqual((found["elapsed_seconds"], found["waiting_seconds"]), (12 * 3600 + 59 * 60, 6 * 3600 + 6 * 3600 + 50 * 60))
        lines = found["lines"]
        self.assertEqual(lines[0], "Time on tests so far: 4 whole-suite runs, 15 min; 31 focused runs, 6 min 52 s.")
        self.assertEqual(lines[1], "About 6 whole-suite runs of 4 min each, 35 min on tests in all, against 2 h 41 min the old way.")
        self.assertEqual(lines[2], "Struggling: T12, 4 refused tries over 51 min; T21, 3 refused tries over 2 h 15 min. The plan can be sent back "
                                   "to be planned again (replan), or a person can look at them.")
        self.assertEqual(lines[3], "Elapsed 12 h 59 min, of which 12 h 50 min was waiting: 2 gaps of more than 10 minutes with nothing recorded.")
        self.assertLessEqual(len(lines), 4)

    def test_status_and_decide_show_them(self):
        self.building()
        code, out, err = self.run_cmd("status")
        self.assertEqual(code, 0, err)
        [row] = json.loads(out)["tickets"]
        self.assertEqual(len(row["time"]), 4)
        code, out, err = self.run_cmd("next", TICKET)
        self.assertEqual(code, 0, err)
        digest = json.loads(out)["digest"]
        self.assertIn("12 h 50 min of the time was waiting", digest["time_and_cost"])
        self.assertTrue(digest["time_and_cost"].startswith("12 h 59 min recorded; cost not recorded"))
        self.lifecycle({"at": "2026-12-01T08:00:00Z", "type": "station.entered"},
                       {"at": "2026-12-01T20:59:00Z", "station": "build", "type": "gate.evaluated",
                        "data": {"gate": "build.green", "outcome": "refuse", "reason_code": "suite-red", "task": "T21"}})
        item = self.decide_one()
        self.assertEqual(item["state"], "build-gate")
        self.assertEqual(item["situation"]["time"]["struggling"][1], {"task": "T21", "tries": 3, "seconds": 8100.0})
        self.assertNotIn("replan", [option["key"] for option in item["options"] if option["recommended"]], "facts never recommend")

    def test_a_ticket_not_building_shows_no_test_lines(self):
        self.cell(stage="verified")
        self.assertEqual(run.time_lines(run.Project(self.project), TICKET, "verified"), [])


@unittest.skipUnless(shutil.which("node"), "node is not installed")
class BeltTest(unittest.TestCase):
    SCRIPT = (ROOT / "workflows" / "belt.js").read_text(encoding="utf-8")

    def test_clean_pick_up(self):
        source = self.SCRIPT[self.SCRIPT.index("// BEGIN cleanPickUp"):self.SCRIPT.index("// END cleanPickUp")]
        cases = {"go": [{"retry": True, "stopped": False, "said": " start 1 "}, 1], "stopped": [{"retry": False, "stopped": True, "said": "it stopped"}, 4],
                 "no_relay": [None, 1], "past_most": [{"retry": True, "stopped": False, "said": "x"}, 4], "junk": [{"said": "?"}, 1]}
        program = (f"{source}\nconst cases = {json.dumps(cases)}\n"
                   "const out = {}; for (const [k, [a, t]] of Object.entries(cases)) out[k] = cleanPickUp(a, t, 3)\n"
                   "process.stdout.write(JSON.stringify(out))\n")
        done = subprocess.run(["node", "-e", program], capture_output=True, text=True)
        self.assertEqual(done.returncode, 0, done.stderr)
        got = json.loads(done.stdout)
        self.assertEqual(got["go"], {"go": True, "recorded": True, "reason": "start 1"})
        self.assertEqual(got["stopped"], {"go": False, "recorded": True, "reason": "it stopped"})
        self.assertEqual((got["no_relay"]["go"], got["no_relay"]["recorded"]), (False, False))
        self.assertEqual((got["past_most"]["go"], got["junk"]["go"]), (False, False), "never more than three starts again")

    def run_belt(self, rules):
        sys.path.insert(0, str(ROOT / "tests"))
        from test_run import WorkflowScriptTest
        harness = WorkflowScriptTest.BELT_HARNESS.replace("async function agent(prompt, opts) {\n  opts = opts || {}\n", r"""async function agent(prompt, opts) {
  opts = opts || {}
  const dies = scheduleSays.dies || {}
  const relay = prompt.match(/```bash\n(.*)\n```/)
  if (!relay && dies[prompt] > 0) { dies[prompt]--; asked.push(`DIED ${prompt}`); return null }
  if (relay && relay[1].includes('" interrupted ')) {
    const command = relay[1].replace('python3 "/x/run.py" --project "/p" ', '')
    asked.push(command)
    if (command.endsWith('--wait')) return { ready: true, seconds_left: 0 }
    scheduleSays.recorded = (scheduleSays.recorded || 0) + 1
    return scheduleSays.recorded <= 3 ? { retry: true, stopped: false, said: `start ${scheduleSays.recorded} of 3`, wait_seconds: 60 }
      : { retry: false, stopped: true, said: 'LOCAL stopped; it waits for a person' }
  }
""", 1)
        self.assertIn("const dies", harness)
        body = self.SCRIPT.replace("export const meta", "const meta", 1)
        program = (harness.replace("STAGES", json.dumps({"A": "planned"})).replace("SCHEDULE_RULES", json.dumps(rules))
                   .replace("ARGS", json.dumps(["A"])).replace("BODY", body))
        done = subprocess.run(["node", "-e", program], capture_output=True, text=True)
        self.assertEqual(done.returncode, 0, done.stderr)
        return json.loads(done.stdout)

    def test_a_builder_that_ends_with_no_answer_is_started_again_after_a_wait(self):
        got = self.run_belt({"dies": {"Build A": 2}})
        self.assertEqual(got["asked"].count("DIED Build A"), 2)
        self.assertEqual([c for c in got["asked"] if c.startswith("interrupted")],
                         ["interrupted A --step build --why no-answer --by belt", "interrupted A --wait"] * 2)
        self.assertEqual(got["stages"]["A"], "approved", "the third start built it, and the line went on")
        [only] = got["result"]["tickets"]
        self.assertEqual(only["outcome"], "stopped")

    def test_after_three_starts_again_the_ticket_stops_for_a_person(self):
        got = self.run_belt({"dies": {"Build A": 9}})
        self.assertEqual(got["asked"].count("DIED Build A"), 4, "the first try and three starts again")
        [only] = got["result"]["tickets"]
        self.assertEqual((only["outcome"], only["recorded"]), ("interrupted", True))
        self.assertIn("waits for a person", only["reason"])
        self.assertEqual(got["result"]["interrupted"], [f"A: {only['reason']}"])
        self.assertEqual(got["result"]["problems"], [])


if __name__ == "__main__":
    unittest.main()
