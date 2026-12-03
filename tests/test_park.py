"""0.37.0: a person parks a ticket to say "not now", and the Factory moves on.

The request's checks for part 1, as far as the run and intent stations reach: after a ticket is parked, a pull's start does
not start it, does not reset its rounds and does not count it against the limits; its branch and working copy are unchanged
after any number of starts; and naming it (/mach <ticket>) carries it on from where it stopped. Also: the two commands and
their records, Park and Unpark in decide, parked tickets kept out of "Needs you", status and explain, and the word "stopped"
for what the supervisor does after a ticket's attempts run out.

Cells are written directly in a real Git repository with a real worktree, so the branch and the checkout can be compared byte
for byte. No supervisor, `claude` or `gh` is started.
"""

import hashlib
import io
import json
import os
import subprocess
import sys
import tempfile
import unittest
from argparse import Namespace
from contextlib import redirect_stderr, redirect_stdout
from pathlib import Path
from unittest import mock

ROOT = Path(__file__).resolve().parent.parent
for folder in ("run", "intent"):
    sys.path.insert(0, str(ROOT / "skills" / folder / "scripts"))
import cell as cell_station  # noqa: E402
import decide  # noqa: E402
import explain  # noqa: E402
import parking  # noqa: E402
import rounds  # noqa: E402
import run  # noqa: E402
import schedule  # noqa: E402

TICKET = "17"
OTHER = "18"
WHY = "It needs the production identity service, which we only get at release."


def git(cwd, *args):
    done = subprocess.run(["git", *args], cwd=str(cwd), capture_output=True, text=True)
    assert done.returncode == 0, done.stderr
    return done.stdout.strip()


class Parked(unittest.TestCase):
    """A project with Git history and a ticket's worktree on its own branch, stopped at its last round."""

    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.project = Path(self.tmp.name).resolve()
        git(self.project, "init", "-q", "-b", "main")
        git(self.project, "config", "user.name", "Dana Smith")
        git(self.project, "config", "user.email", "dana@example.invalid")
        (self.project / "README.md").write_text("hello\n")
        (self.project / ".gitignore").write_text(".factory/worktrees/\n.factory/local/\n")
        git(self.project, "add", "-A")
        git(self.project, "commit", "-q", "-m", "first")
        (self.project / ".factory").mkdir()
        env = mock.patch.dict(os.environ, {}, clear=False)
        env.start()
        self.addCleanup(env.stop)
        os.environ.pop("MACH_EXECUTION_ID", None)
        self.cellroot = self.ticket(TICKET)

    def ticket(self, ticket, stage="blocked", risk="High", loop=2):
        cellroot = self.project / ".factory" / "worktrees" / ticket
        cellroot.mkdir(parents=True)
        branch = f"feature/{ticket}"
        git(self.project, "worktree", "add", "-q", "-b", branch, str(cellroot / "repo"))
        (cellroot / "repo" / "app.py").write_text("print('work')\n")
        git(cellroot / "repo", "add", "app.py")
        git(cellroot / "repo", "commit", "-q", "-m", "the work")
        (cellroot / "repo" / "notes.txt").write_text("not committed yet\n")
        self.write(cellroot, "cell.json", {"ticket_id": ticket, "stage": stage, "risk": risk, "isolation": "worktree", "branch": branch})
        self.write(cellroot, "build.json", {"loop": loop, "tasks": [{"id": "T01", "status": "done"}]})
        self.write(cellroot, "review/round-3/findings.md", "# Findings\n")
        self.write(cellroot, "review/round-3/votes/general.json", {"reviewer": "general", "vote": "REJECT", "findings": [
            {"severity": "blocker", "title": "R2 not met", "detail": "The queue is never read.", "file": "app.py", "line": 1, "rule": "R2"}]})
        self.write(cellroot, "review/decision.json", {"outcome": "ESCALATE", "round": 3, "findings": str(cellroot / "review/round-3/findings.md")})
        return cellroot

    def write(self, cellroot, name, data):
        path = cellroot / name
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(data if isinstance(data, str) else json.dumps(data), encoding="utf-8")

    def cell(self, cellroot=None):
        return json.loads(((cellroot or self.cellroot) / "cell.json").read_text())

    def station(self, *argv, code=0):
        out, err = io.StringIO(), io.StringIO()
        with redirect_stdout(out), redirect_stderr(err):
            got = cell_station.main(["--project", str(self.project), *argv])
        self.assertEqual(got, code, err.getvalue() + out.getvalue())
        return json.loads(out.getvalue()) if code == 0 else err.getvalue()

    def park(self, ticket=TICKET, why=WHY):
        return self.station("park", ticket, "--by", "Dana Smith", "--why", why)

    def runs(self, *argv, code=0):
        out, err = io.StringIO(), io.StringIO()
        with redirect_stdout(out), redirect_stderr(err):
            got = run.main(["--project", str(self.project), *argv])
        self.assertEqual(got, code, err.getvalue() + out.getvalue())
        return out.getvalue(), err.getvalue()

    def snapshot(self, cellroot=None):
        """The ticket's branch, its checkout byte for byte (tracked and untracked), and every record but cell.json."""
        cellroot = cellroot or self.cellroot
        files = {}
        for path in sorted((cellroot / "repo").rglob("*")):
            if path.is_file() and ".git" not in path.relative_to(cellroot / "repo").parts:
                files[str(path.relative_to(cellroot))] = hashlib.sha256(path.read_bytes()).hexdigest()
        for path in sorted(cellroot.rglob("*")):
            relative = path.relative_to(cellroot)
            if path.is_file() and relative.parts[0] != "repo" and relative.name not in ("cell.json", "lifecycle.jsonl"):
                files[str(relative)] = hashlib.sha256(path.read_bytes()).hexdigest()
        return {"branch": git(self.project, "rev-parse", f"refs/heads/feature/{cellroot.name}"),
                "head": git(cellroot / "repo", "rev-parse", "HEAD"), "status": git(cellroot / "repo", "status", "--porcelain"), "files": files}

    def next(self, ticket=TICKET):
        return run.next_step(run.Project(self.project), ticket, False)


class CommandsTest(Parked):
    def test_park_records_the_persons_decision_and_changes_nothing_else(self):
        before = self.snapshot()
        stage = self.cell()["stage"]
        done = self.park()
        self.assertEqual(done["status"], "PARKED")
        record = self.cell()["parked"]
        self.assertEqual((record["by"], record["why"], record["via"], record["stage"]), ("Dana Smith", WHY, "terminal", "blocked"))
        self.assertTrue(record["at"])
        self.assertEqual(self.cell()["stage"], stage)
        self.assertEqual(self.snapshot(), before, "no branch, checkout, record or round changes")
        self.assertEqual(parking.read(self.cellroot), record)
        self.assertIn("a step already running on it finishes", done["now"].lower().replace("A step", "a step"))
        events = [json.loads(line) for line in (self.cellroot / "lifecycle.jsonl").read_text().splitlines()]
        self.assertEqual([(item["type"], item["data"]) for item in events],
                         [("ticket.parked", {"by": "Dana Smith", "why": WHY, "via": "terminal", "stage": "blocked"})])

    def test_parking_twice_says_so_and_changes_nothing(self):
        self.park()
        first = self.cell()["parked"]
        again = self.park(why="Another reason.")
        self.assertEqual(again["status"], "ALREADY_PARKED")
        self.assertEqual(self.cell()["parked"], first)

    def test_unpark_keeps_the_history_with_how_it_came_back(self):
        self.park()
        was = self.cell()["parked"]
        done = self.station("unpark", TICKET, "--by", "Lee Park", "--how", "decide", "--via", "floor")
        self.assertEqual((done["status"], done["was"]), ("UNPARKED", was))
        cell = self.cell()
        self.assertNotIn("parked", cell)
        [entry] = cell["parkings"]
        self.assertEqual({key: entry[key] for key in was}, was)
        self.assertEqual({key: entry["unparked"][key] for key in ("by", "via", "how")}, {"by": "Lee Park", "via": "floor", "how": "decide"})
        self.assertEqual(self.station("unpark", TICKET, "--by", "Lee Park")["status"], "NOT_PARKED")
        types = [json.loads(line)["type"] for line in (self.cellroot / "lifecycle.jsonl").read_text().splitlines()]
        self.assertEqual(types, ["ticket.parked", "ticket.unparked"])

    def test_both_are_a_persons_and_refused_inside_an_execution(self):
        with mock.patch.dict(os.environ, {"MACH_EXECUTION_ID": "x0123456789ab"}):
            said = self.station("park", TICKET, "--by", "Dana Smith", "--why", WHY, code=2)
            self.assertIn("nobody is here to park a ticket", said)
            self.runs("park", TICKET, WHY, code=1)
        self.assertNotIn("parked", self.cell())

    def test_a_finished_ticket_is_not_parked_and_a_reason_is_needed(self):
        self.station("park", TICKET, "--by", "Dana Smith", "--why", " ", code=2)
        self.write(self.cellroot, "cell.json", {**self.cell(), "stage": "merged"})
        said = self.station("park", TICKET, "--by", "Dana Smith", "--why", WHY, code=2)
        self.assertIn("nothing to park", said)

    def test_the_persons_commands_use_their_git_name_and_status_shows_the_record(self):
        out, _ = self.runs("park", TICKET, WHY, "--json")
        self.assertEqual(json.loads(out)["status"], "PARKED")
        record = self.cell()["parked"]
        self.assertEqual((record["by"], record["needs"]), ("Dana Smith", "person-to-take-over"))
        shown = self.station("status", TICKET)
        self.assertEqual(shown["parked"], record)
        self.assertIn(f"Parked by Dana Smith on {record['at'][:10]}: {WHY}", shown["parked_words"])
        out, _ = self.runs("unpark", TICKET, "--json")
        answer = json.loads(out)
        self.assertEqual((answer["status"], self.cell()["parkings"][0]["unparked"]["how"]), ("UNPARKED", "command"))
        self.assertIn("waits for a person again", answer["now"], "parked after its last round: it is offered what it had")


class LineTest(Parked):
    def test_the_factory_and_a_pull_get_stop_parked(self):
        self.park()
        found = self.next()
        self.assertEqual((found["action"], found["needs"]), ("stop", "parked"))
        self.assertIn(f"Parked by Dana Smith", found["reason"])
        self.assertIn(WHY, found["reason"])
        out, _ = self.runs("next", TICKET, "--headless", "--belt")
        self.assertEqual((json.loads(out)["action"], json.loads(out)["needs"]), ("stop", "parked"))

    def test_a_pulls_start_gives_a_parked_ticket_no_fresh_rounds_and_changes_nothing(self):
        self.park()
        before = self.snapshot()
        for _ in range(3):  # any number of pulls, factory starts and resumes
            done = run.fresh_rounds(run.Project(self.project), run.cell_tickets(run.Project(self.project)), start="factory")
            self.assertEqual((done["reset"], done["carried_on"], done["skipped_parked"]), ([], [], [TICKET]))
            self.next()
            run.project_status(run.Project(self.project), False)
        self.assertEqual(self.snapshot(), before, "its branch and checkout are byte for byte the same")
        self.assertFalse((self.cellroot / "rounds.json").exists(), "its rounds were not reset")
        self.assertEqual(self.cell()["stage"], "blocked")
        self.assertIn("parked", self.cell())

    def test_a_real_pull_command_does_not_start_or_reset_it(self):
        self.park()
        before = self.snapshot()
        seen = {}

        def pulled(args, root, **kw):
            seen["next"] = kw["next_step"](TICKET)
            return {"in_words": []}
        import pull
        with mock.patch.object(run, "factory", return_value=(mock.Mock(IntakeError=RuntimeError), mock.Mock())), \
                mock.patch.object(run, "factory_context", return_value=mock.Mock()), \
                mock.patch.object(run, "outdated_apps", return_value=[]), \
                mock.patch.object(pull, "pull", side_effect=pulled), mock.patch.object(pull, "human", return_value=""):
            self.runs("pull")
        self.assertEqual((seen["next"]["action"], seen["next"]["needs"]), ("stop", "parked"))
        self.assertEqual(self.snapshot(), before)
        self.assertFalse((self.cellroot / "rounds.json").exists())

    def test_naming_it_unparks_it_and_carries_it_on_from_where_it_stopped(self):
        self.park()
        with mock.patch.object(run, "claim_step", side_effect=lambda project, found, *a, **k: found):
            out, _ = self.runs("next", TICKET, "--by-person")
        shown = json.loads(out)
        self.assertEqual(shown["action"], "revise", "a ticket parked after its last round gets the carry-on it would have had")
        self.assertEqual(shown["findings"], str(self.cellroot / "review/round-3/findings.md"))
        said = shown["warnings"]
        self.assertTrue(said[0].startswith(f"Ticket {TICKET} was parked (Parked by Dana Smith on "), said)
        self.assertIn("You named it, so MACH unparked it and carries it on from where it stopped.", said[0])
        self.assertEqual(len([line for line in said if "unparked" in line]), 1, "said in one line")
        cell = self.cell()
        self.assertNotIn("parked", cell)
        self.assertEqual(cell["parkings"][-1]["unparked"]["how"], "named")
        self.assertEqual(rounds.allowance(self.cellroot)["rounds_base"], 3, "fresh rounds, as any ticket a person names")

    def test_several_tickets_named_together_unpark_each(self):
        self.ticket(OTHER, stage="building", loop=0)
        self.park()
        self.park(OTHER, "Later.")
        done = run.fresh_rounds(run.Project(self.project), [TICKET, OTHER])
        self.assertEqual([entry["ticket_id"] for entry in done["unparked"]], [TICKET, OTHER])
        self.assertFalse(parking.is_parked(self.cellroot) or parking.is_parked(self.project / ".factory/worktrees" / OTHER))

    def test_inside_an_execution_naming_never_unparks(self):
        self.park()
        with mock.patch.dict(os.environ, {"MACH_EXECUTION_ID": "x0123456789ab"}):
            done = run.fresh_rounds(run.Project(self.project), [TICKET])
        self.assertEqual(done["unparked"], [])
        self.assertIn("parked", self.cell())


class PlacesTest(Parked):
    def args(self, tickets, running=()):
        return Namespace(ticket_ids=list(tickets), running=list(running), limit=None, sequential=False, by_person=False, dry_run=True, holder=None)

    def test_a_parked_ticket_takes_no_place(self):
        """The request's case: a parked High-risk ticket took the only High-risk place, and a ready slice waited."""
        self.ticket(OTHER, stage="planned", risk="High", loop=0)
        self.park()
        config = {"factory": {"max_parallel": 1, "max_parallel_high": 1}}
        report = schedule.main(self.args([TICKET, OTHER]), self.project, config=config)
        self.assertEqual([item["ticket_id"] for item in report["start"]], [OTHER])
        [held] = report["held"]
        self.assertEqual((held["ticket_id"], held["rule"]), (TICKET, "parked"))
        self.assertIn("Dana Smith parked it", held["why"])
        self.assertIn("takes no place", held["why"])
        # Still running a step it had started: it counts against no ceiling.
        report = schedule.main(self.args([OTHER], running=[TICKET]), self.project, config=config)
        self.assertEqual([item["ticket_id"] for item in report["start"]], [OTHER])

    def test_the_rule_itself_and_a_dependency_on_a_parked_ticket(self):
        facts = [{"ticket_id": TICKET, "phase": "line", "risk": "High", "files": ["a"], "waits_for": [], "parked": {"by": "Dana", "at": "2026-12-01", "why": "x"}},
                 {"ticket_id": OTHER, "phase": "line", "risk": "High", "files": ["b"], "waits_for": [TICKET], "waits_parked": [TICKET]},
                 {"ticket_id": "19", "phase": "line", "risk": "High", "files": ["c"], "waits_for": []}]
        decided = schedule.decide(facts, [], 1, 1)
        self.assertEqual([item["ticket_id"] for item in decided["start"]], ["19"])
        held = {item["ticket_id"]: item for item in decided["held"]}
        self.assertEqual(held[TICKET]["rule"], "parked")
        self.assertEqual(held[OTHER]["why"], f"it waits for #{TICKET}, parked")

    def test_a_dependency_read_from_the_cells_says_parked(self):
        self.park()
        facts = schedule.ticket_facts(self.project, OTHER, None, [TICKET])
        self.assertEqual(facts["waits_parked"], [TICKET])

    def test_a_persons_schedule_never_holds_a_ticket_as_parked(self):
        self.park()
        args = self.args([TICKET])
        report = schedule.main(args, self.project, config={}, person=True)
        self.assertEqual([item["ticket_id"] for item in report["start"]], [TICKET])
        self.assertIn("naming it in this run unparks it", " ".join(report["warnings"]))


class DecideTest(Parked):
    def listing(self, *tickets):
        project = run.Project(self.project)
        return decide.main(list(tickets), self.project, config=project.config, next_step=lambda ticket: run.next_step(project, ticket, False))

    def test_park_is_offered_never_recommended_before_abandon(self):
        [item] = self.listing(TICKET)["tickets"]
        keys = [option["key"] for option in item["options"]]
        self.assertEqual(keys[-2:], ["park", "abandon"])
        park = item["options"][-2]
        self.assertEqual((park["recommended"], park["needs_reason"], park["do"]), (False, True, True))
        self.assertEqual(keys[0], "carry-on")
        self.assertTrue(item["options"][0]["recommended"])

    def test_the_cap_is_four_and_park_is_never_the_one_dropped(self):
        many = [decide.option(f"k{n}", "x", "y.", None) for n in range(5)] + [decide.abandon(TICKET)]
        with mock.patch.object(decide, "build_gate_options", return_value=many), \
                mock.patch.object(decide.explain, "refused_gate", return_value={"gate": "build.green", "reason_code": "suite-red"}):
            self.write(self.cellroot, "cell.json", {**self.cell(), "stage": "building"})
            item = decide.record(self.project, TICKET, "build-gate", {"stage": "building"}, {}, {}, {}, "/mach-intent", decide.datetime.now(decide.timezone.utc))
        self.assertEqual([option["key"] for option in item["options"]], ["k0", "k1", "k2", "park", "abandon"])

    def test_a_parked_ticket_is_listed_apart_with_unpark_first_and_abandon_last(self):
        self.park()
        listing = self.listing()
        self.assertEqual((listing["tickets"], listing["nothing_waiting"]), ([], True), "Needs you is not padded with it")
        [item] = listing["parked"]
        self.assertEqual(item["state"], "parked")
        self.assertEqual([option["key"] for option in item["options"]], ["unpark", "abandon"])
        self.assertFalse(any(option["recommended"] for option in item["options"]))
        self.assertEqual(item["recommendation"], {"basis": "judgement"})
        self.assertIn(WHY, item["situation"]["parking"]["words"])
        self.assertEqual(item["situation"]["parking"]["by"], "Dana Smith")
        [named] = self.listing(TICKET)["tickets"]
        self.assertEqual(named["state"], "parked", "a parked ticket a person names can be walked and unparked")
        self.assertIn("(parked)", decide.human(listing))

    def test_decide_do_parks_and_unparks(self):
        out, _ = self.runs("decide", "do", TICKET, "park", "--reason", WHY, "--json")
        done = json.loads(out)
        self.assertTrue(done["done"])
        self.assertIn("parked", done["now"])
        record = self.cell()["parked"]
        self.assertEqual((record["why"], record["needs"]), (WHY, "person-to-take-over"))
        out, _ = self.runs("decide", "do", TICKET, "unpark", "--json")
        done = json.loads(out)
        self.assertIn("waits for one again", done["now"])
        self.assertEqual(self.cell()["parkings"][-1]["unparked"]["how"], "decide")
        [item] = self.listing(TICKET)["tickets"]
        self.assertEqual(item["options"][0]["key"], "carry-on", "it gets the carry-on it would have had")

    def test_what_the_supervisor_does_after_its_attempts_is_stopped_not_parked(self):
        ledger = self.project / ".factory" / "intake" / "ledger.json"
        ledger.parent.mkdir(parents=True)
        ledger.write_text(json.dumps({"supervisor": {"parked": {TICKET: {"reason": "It failed twice.", "at": "2026-12-01T10:00:00Z"}}}}))
        self.write(self.cellroot, "cell.json", {**self.cell(), "stage": "building"})
        [item] = self.listing(TICKET)["tickets"]
        self.assertEqual(item["state"], "stopped")
        self.assertNotIn("parked", item["situation"]["summary"].lower())
        self.assertIn("stopped", item["situation"]["summary"])


class SeeingItTest(Parked):
    def test_status_lists_it_apart_with_who_when_and_why(self):
        self.ticket(OTHER, stage="building", loop=0)
        self.park()
        with mock.patch.object(run, "claims", return_value=mock.Mock(current=lambda *a: None, minutes=lambda *a: 90)), \
                mock.patch.object(run, "lanes_held", return_value=None):
            status = run.project_status(run.Project(self.project), False)
        self.assertEqual(status["parked"], [TICKET])
        self.assertNotIn(TICKET, status["waiting_on_a_person"])
        row = next(row for row in status["tickets"] if row["ticket_id"] == TICKET)
        self.assertEqual((row["parked"]["by"], row["parked"]["why"]), ("Dana Smith", WHY))
        self.assertNotIn(TICKET, status["digest"]["needs_person"])
        self.assertIn("1 parked", status["digest"]["where"])
        self.assertIn(WHY, status["digest"]["parked"][0])

    def test_explain_and_the_digest_say_who_when_and_why(self):
        self.park()
        found = self.next()
        report, code = explain.explain(self.project, TICKET, found, {})
        self.assertEqual((code, report["headline_code"]), (0, "parked"))
        self.assertEqual((report["parked"]["by"], report["parked"]["why"]), ("Dana Smith", WHY))
        self.assertIn("[parked] Parked by Dana Smith", explain.human(report))
        shown = run.digest(run.Project(self.project), found)
        self.assertTrue(shown["needs_person"].startswith("Nothing: a person parked it."))

    def test_help_lists_park_and_unpark(self):
        import commands
        text = commands.as_text()
        self.assertIn("/mach park <ticket>", text)
        self.assertIn("/mach unpark <ticket>", text)


if __name__ == "__main__":
    unittest.main()
