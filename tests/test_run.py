"""Tests for run.py (the next-step state machine) and the belt workflow script."""

import io
from native_build import build_main  # the build station: build.py, or the native program when MACH_STATION_NATIVE names it
import json
import os
import re
import shutil
import subprocess
import sys
import unittest
from contextlib import redirect_stderr, redirect_stdout
from pathlib import Path
from unittest import mock

ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT / "skills" / "run" / "scripts"))
sys.path.insert(0, str(ROOT / "tests"))
import run  # noqa: E402
from test_build import build, git  # noqa: E402
from test_verify import Base as VerifyBase, NOTE, TARGETS  # noqa: E402
import class_template  # noqa: E402  (a step taken from the same starting folder is run once per class)


class Base(VerifyBase):
    def next(self, *extra, ticket="LOCAL-001"):
        out, err = io.StringIO(), io.StringIO()
        with redirect_stdout(out), redirect_stderr(err):
            code = run.main(["--project", str(self.project), "next", ticket, *extra])
        self.assertEqual(code, 0, err.getvalue())
        return json.loads(out.getvalue())

    def run_cmd(self, *argv):
        out, err = io.StringIO(), io.StringIO()
        with redirect_stdout(out), redirect_stderr(err):
            code = run.main(["--project", str(self.project), *argv])
        return code, out.getvalue(), err.getvalue()

    def set_cell(self, **changes):
        cell = self.cell_json()
        cell.update(changes)
        (self.cellroot / "cell.json").write_text(json.dumps(cell))

    def verified(self):
        class_template.step(self, "verified", Path(self.tmp.name).resolve(), self._verified)

    def _verified(self):
        self.built()
        self.v_ok("start", "LOCAL-001")
        for target in TARGETS:
            self.record(target)
        self.v_ok("finish", "LOCAL-001")


class GroomingTest(Base):
    def test_no_cell_means_groom(self):
        (self.project / ".factory").mkdir(exist_ok=True)
        step = self.next()
        self.assertEqual((step["action"], step["stop"], step["interactive"], step["model"]), ("groom", False, True, "fable"))
        self.assertEqual(step["prompt"], "Use the MACH intent skill: /mach:intent LOCAL-001")
        headless = self.next("--headless")
        self.assertEqual((headless["interactive"], headless["prompt"]), (False, "Use the MACH intent skill: /mach:intent LOCAL-001 --headless"))

    def test_grooming_stages(self):
        self.cell_cmd("open", "LOCAL-001")
        self.assertEqual(self.next()["action"], "groom")
        self.set_cell(stage="spec-open")
        self.assertEqual((self.next()["action"], self.next()["interactive"]), ("groom", True))
        stopped = self.next("--headless")
        self.assertEqual((stopped["action"], stopped["stop"], stopped["needs"]), ("stop", True, "answers"))
        self.set_cell(stage="spec-ready")
        step = self.next()
        self.assertEqual((step["action"], step["model"]), ("plan", "opus"))

    def test_finished_or_closed_ticket_needs_nothing(self):
        self.put(self.project, {".factory/archive/runs.jsonl": json.dumps({"ticket_id": "LOCAL-001", "outcome": "merged", "archive": ".factory/archive/LOCAL-001.tar.gz"}) + "\nnot json\n",
                                ".factory/tickets/LOCAL-002.md": "---\nid: LOCAL-002\nstate: closed\nlabels: []\n---\n"})
        done = self.next()
        self.assertEqual((done["action"], done["needs"]), ("stop", "nothing"))
        self.assertIn("merged and cleaned up", done["reason"])
        self.assertEqual((self.next(ticket="LOCAL-002")["needs"], self.next(ticket="LOCAL-003")["action"]), ("nothing", "groom"))

    def test_bad_ticket_id(self):
        (self.project / ".factory").mkdir(exist_ok=True)
        code, _, err = self.run_cmd("next", "../x")
        self.assertEqual(code, 1)
        self.assertIn("not a usable ticket ID", err)


class BuildGateTest(Base):
    def test_planned_cell_waits_for_the_audit(self):
        self.groom()
        step = self.next()
        self.assertEqual((step["action"], step["prompt"]), ("audit", "Use the MACH audit skill in the project's own folder: /mach:audit"))
        self.audit_report("Bronze", head="0" * 40)
        self.assertIn("must run again: the repository is at Bronze and the main branch has moved", self.next()["reason"])
        self.audit_report(head="0" * 40)
        self.assertEqual(self.next()["action"], "build", "a Gold audit stays good when the main branch moves")
        self.audit_report("Bronze")
        stopped = self.next()
        self.assertEqual((stopped["action"], stopped["needs"]), ("stop", "repository-hardening"))
        self.put(self.project, {".factory/tickets/LOCAL-001.md": '---\nid: LOCAL-001\nstate: open\nlabels: ["repo-hardening"]\n---\n'})
        self.assertEqual(self.next()["action"], "build")
        self.audit_report("Gold")
        step = self.next()
        self.assertEqual((step["action"], step["agent_type"], step["prompt"], step["model"]), ("build", "mach:builder", "Build MACH ticket LOCAL-001.", "opus"))

    def test_audit_gate_switched_off(self):
        self.groom()
        self.put(self.project, {".factory/config.json": json.dumps({"build": {"require_audit": False}, "models": {"planning": "opus"}})})
        self.assertEqual(self.next()["action"], "build")
        self.assertEqual(self.next(ticket="LOCAL-002")["model"], "opus")


class BeltTest(Base):
    def test_build_verify_review_in_order(self):
        self.ready()
        self.ok("start", "LOCAL-001")
        step = self.next()
        self.assertEqual((step["action"], step["agent_type"]), ("build", "mach:builder"))
        self.assertIn("continue from the next task", step["prompt"])
        self.build_through("T05")
        self.ok("finish", "LOCAL-001")
        step = self.next()
        self.assertEqual((step["action"], step["agent_type"], step["prompt"]), ("verify", "mach:verifier", "Verify MACH ticket LOCAL-001."))
        self.v_ok("start", "LOCAL-001")
        for target in TARGETS:
            self.record(target)
        self.v_ok("finish", "LOCAL-001")
        step = self.next()
        self.assertEqual((step["action"], step["risk"], step["prompt"]), ("review", "Medium", None))

    def test_failed_verification_goes_back_to_the_builder(self):
        self.built()
        self.v_ok("start", "LOCAL-001")
        for target in TARGETS:
            self.record(target, "fail" if target == "R4" else "pass", note="The spec expects a refusal; the invitation was accepted and a seat was taken.")
        self.run_verify("finish", "LOCAL-001")
        step = self.next()
        self.assertEqual((step["action"], step["agent_type"]), ("revise", "mach:builder"))
        self.assertTrue(step["findings"].endswith("evidence/findings.md"))
        self.ok("revise", "LOCAL-001", "--findings", step["findings"])
        resumed = self.next()
        self.assertEqual(resumed["action"], "build")
        self.assertIn("revision 1", resumed["prompt"])
        self.assertIn("review-findings-1.md", resumed["prompt"])

    def test_review_outcomes(self):
        self.verified()
        head = git(self.work, "rev-parse", "HEAD").stdout.strip()
        findings = self.cellroot / "review/round-1/findings.md"
        self.put(self.cellroot, {"review/round-1/findings.md": "x", "review/decision.json": json.dumps({"outcome": "REJECTED", "head": head, "findings": str(findings)})})
        self.set_cell(stage="built", review="REJECTED")
        step = self.next()
        self.assertEqual((step["action"], step["findings"]), ("revise", str(findings)))
        self.set_cell(stage="awaiting-human")
        self.assertEqual((self.next()["action"], self.next()["needs"]), ("stop", "human-approval"))
        self.set_cell(stage="blocked")
        self.assertEqual(self.next()["needs"], "person-to-take-over")
        self.set_cell(stage="mystery")
        self.assertIn("a stage MACH does not know", self.next()["reason"])

    def test_approved_waits_for_the_merge_then_cleans_up(self):
        self.verified()
        self.set_cell(stage="approved")
        waiting = self.next()
        self.assertEqual((waiting["action"], waiting["needs"]), ("stop", "merge"))
        self.assertIn("feature/LOCAL-001", waiting["reason"])
        merged = git(self.project, "merge", "-q", "--no-ff", "feature/LOCAL-001", "-m", "merge")
        self.assertEqual(merged.returncode, 0, merged.stderr)
        step = self.next()
        self.assertEqual((step["action"], step["model"], step["prompt"]), ("cleanup", "haiku", "Use the MACH cleanup skill: /mach:cleanup LOCAL-001"))


class BeltAnswersTest(Base):
    """0.32.2: what the belt's relays read is short, and one answer carries what two did."""

    def test_preflight_answers_the_project_check_and_the_status_in_one_line(self):
        code, out, _ = self.run_cmd("preflight")
        self.assertEqual((code, json.loads(out)["is_mach_project"]), (0, False))
        self.ready()
        code, out, _ = self.run_cmd("preflight")
        answer = json.loads(out)
        self.assertEqual(len(out.strip().splitlines()), 1)
        status = json.loads(self.run_cmd("status", "--headless")[1])
        self.assertEqual(answer, {"is_mach_project": True, "project": str(self.project.resolve()), "audit_state": status["audit"]["state"],
                                  "observe_due": status["observe_due"], "factory_tuning_ready": status["factory_tuning_ready"]})

    def test_next_for_the_belt_is_one_line_of_the_fields_it_reads(self):
        self.ready()
        code, out, _ = self.run_cmd("next", "LOCAL-001", "--headless", "--belt")
        self.assertEqual((code, len(out.strip().splitlines())), (0, 1))
        short, full = json.loads(out), self.next()
        self.assertEqual(short, {key: full[key] for key in ("action", "stop", "reason", "stage", "agent_type", "model", "prompt")})
        self.assertLess(len(out), len(json.dumps(full, indent=2)) / 2)

    def test_a_builder_starts_on_the_build_model(self):
        self.ready()
        self.assertEqual((self.next()["agent_type"], self.next()["model"]), ("mach:builder", "opus"), "0.38.0: Opus unless the project sets one")
        config = self.project / ".factory/config.json"
        settings = json.loads(config.read_text()) if config.is_file() else {}
        settings["models"] = {**(settings.get("models") or {}), "build": "sonnet"}
        config.write_text(json.dumps(settings))
        self.assertEqual(self.next()["model"], "sonnet")

    def test_next_with_seat_starts_the_round_and_names_the_seats(self):
        self.verified()
        self.assertNotIn("seats", self.next(), "only the belt's own question starts a round")
        code, out, err = self.run_cmd("next", "LOCAL-001", "--headless", "--belt", "--seat")
        self.assertEqual(code, 0, err)
        step = json.loads(out)
        self.assertEqual(step["action"], "review")
        self.assertEqual([(s["role"], s["model"], s["agent_type"]) for s in step["seats"]],
                         [("architecture", "sonnet", "mach:reviewer"), ("security", "sonnet", "mach:reviewer"), ("product", "sonnet", "mach:reviewer")])
        self.assertTrue(all(seat["prompt"] for seat in step["seats"]))

    def test_schedule_gives_the_belt_its_place(self):
        self.ready()
        code, out, err = self.run_cmd("schedule", "LOCAL-001")
        self.assertEqual(code, 0, err)
        given = json.loads(out)["workflow_args"]
        self.assertEqual((Path(given["run_script"]), given["project"], given["python"]), (ROOT / "skills/run/scripts/run.py", str(self.project.resolve()), sys.executable))
        self.assertRegex(given["holder"], r"^[0-9a-f]{8,64}$")
        again = json.loads(self.run_cmd("schedule", "LOCAL-001", "--holder", given["holder"])[1])["workflow_args"]
        self.assertNotIn("run_script", again, "the belt's own question is not told where it already is")


class ReviewRelayTest(Base):
    def test_review_start_gives_a_ready_prompt_per_seat_and_tally_passes_through(self):
        self.verified()
        code, out, err = self.run_cmd("review-start", "LOCAL-001")
        self.assertEqual(code, 0, err)
        started = json.loads(out)
        self.assertEqual([(s["role"], s["model"], s["agent_type"]) for s in started["seats"]],
                         [("architecture", "sonnet", "mach:reviewer"), ("security", "sonnet", "mach:reviewer"), ("product", "sonnet", "mach:reviewer")])
        prompt = started["seats"][2]["prompt"]
        self.assertIn("You are the product reviewer for MACH ticket LOCAL-001.", prompt)
        for line in prompt.splitlines()[1:]:
            path = Path(line.split(": ", 1)[1])
            self.assertTrue(path.is_file(), line)
        self.assertNotRegex(prompt.lower(), r"approve|reject|looks good|expected result")
        code, out, err = self.run_cmd("review-tally", "LOCAL-001")
        self.assertEqual(code, 1)
        self.assertIn("No vote yet from", err)

    def test_review_start_refusal_is_passed_on(self):
        self.built()
        code, _, err = self.run_cmd("review-start", "LOCAL-001")
        self.assertEqual(code, 1)
        self.assertIn("Only a verified ticket can be reviewed", err)

    def test_general_seat_gets_all_three_checklists(self):
        self.verified()
        self.set_cell(risk="Low")
        _, out, _ = self.run_cmd("review-start", "LOCAL-001")
        seat = json.loads(out)["seats"][0]
        self.assertEqual(seat["role"], "general")
        self.assertEqual(len(re.findall(r"references/(?:architecture|security|product)\.md", seat["prompt"])), 3)


class DecideCommandTest(Base):
    def test_decide_is_wired_and_reads_only(self):
        (self.project / ".factory").mkdir(exist_ok=True)
        code, out, err = self.run_cmd("decide", "--json")
        self.assertEqual(code, 0, err)
        self.assertIn("nothing_waiting", json.loads(out))
        code, out, _ = self.run_cmd("decide")
        self.assertEqual(code, 0)
        self.assertTrue(out.strip())


class StatusTest(Base):
    def test_status_lists_cells_and_ungroomed_tickets(self):
        self.ready()
        for title in ("First", "Second", "Third"):  # numbered 002 to 004: LOCAL-001 is already taken by the groomed cell
            self.cell_cmd("ticket-new", "--title", title)
        path = self.project / ".factory/tickets/LOCAL-003.md"
        path.write_text(path.read_text().replace("state: open", "state: closed"))
        self.cell_cmd("open", "LOCAL-009")
        (self.project / ".factory/worktrees/LOCAL-009/cell.json").write_text(json.dumps({"ticket_id": "LOCAL-009", "stage": "blocked"}))
        code, out, _ = self.run_cmd("status", "--headless")
        board = json.loads(out)
        self.assertEqual(code, 0)
        self.assertEqual(board["audit"]["state"], "ok")
        self.assertEqual([(t["ticket_id"], t["action"]) for t in board["tickets"]], [("LOCAL-001", "build"), ("LOCAL-009", "stop"), ("LOCAL-002", "groom"), ("LOCAL-004", "groom")])
        self.assertEqual((board["ready_to_run"], board["waiting_on_a_person"]), (["LOCAL-001", "LOCAL-002", "LOCAL-004"], ["LOCAL-009"]))
        self.assertEqual((board["observe_due"], board["factory_tuning_ready"]), (False, []))

    def test_status_says_when_observe_is_due_and_which_tuning_tickets_are_ready(self):
        runs = "".join(json.dumps({"ticket_id": f"T-{n}", "outcome": "merged"}) + "\n" for n in range(1, 6))
        self.put(self.project, {".factory/archive/runs.jsonl": runs,
                                ".factory/tickets/LOCAL-007.md": '---\nid: LOCAL-007\nstate: open\nlabels: ["factory-tuning"]\n---\n'})
        board = json.loads(self.run_cmd("status")[1])
        self.assertEqual((board["observe_due"], board["factory_tuning_ready"]), (True, ["LOCAL-007"]))
        self.put(self.project, {".factory/observations/last-pass.json": json.dumps({"runs_total": 5})})
        self.assertFalse(json.loads(self.run_cmd("status")[1])["observe_due"])
        self.put(self.project, {".factory/config.json": json.dumps({"observe": {"every": 2}}), ".factory/observations/last-pass.json": json.dumps({"runs_total": 3})})
        self.assertTrue(json.loads(self.run_cmd("status")[1])["observe_due"])


class NamingTest(Base):
    def test_project_install_uses_hyphenated_names(self):
        self.groom()
        self.audit_report()
        with mock.patch.object(run, "PROJECT_INSTALL", True):
            self.assertEqual(self.next()["agent_type"], "mach-builder")
            self.assertEqual(self.next(ticket="LOCAL-005")["prompt"], "Use the MACH intent skill: /mach-intent LOCAL-005")

    def test_where_gives_the_workflow_an_exact_command(self):
        code, out, _ = self.run_cmd("where")
        where = json.loads(out)
        self.assertEqual(code, 0)
        self.assertEqual((Path(where["run_script"]), Path(where["project"])), (ROOT / "skills/run/scripts/run.py", self.project))
        self.assertFalse(where["is_mach_project"])
        for command in (["next", "LOCAL-001"], ["status"], ["review-start", "LOCAL-001"]):
            code, _, err = self.run_cmd(*command)
            self.assertEqual(code, 1)
            self.assertIn("is not a MACH project", err)
        (self.project / ".factory").mkdir()
        self.assertTrue(json.loads(self.run_cmd("where")[1])["is_mach_project"])

    def test_sibling_lookup_finds_either_layout(self):
        self.assertEqual(run.sibling("review"), ROOT / "skills" / "review")
        with self.assertRaises(run.RunError):
            run.sibling("nonexistent")


class DigestTest(Base):
    def test_next_leads_with_the_digest_and_says_not_recorded_without_a_recorded_cost(self):
        self.ready()
        step = self.next()
        self.assertEqual(next(iter(step)), "digest", "the digest is printed first")
        digest = step["digest"]
        self.assertEqual(step["action"], "build", "the step itself is unchanged")
        self.assertEqual(digest["where"], "LOCAL-001: stage planned; next: build. Groomed and cleared to build.")
        self.assertEqual(digest["needs_person"], "Nothing")
        self.assertTrue(digest["time_and_cost"].endswith("; cost not recorded"))
        self.assertIsNone(digest["cost_usd"])

    def test_a_stop_says_what_a_person_decides(self):
        self.verified()
        self.set_cell(stage="awaiting-human")
        self.assertEqual(self.next()["digest"]["needs_person"], run.NEEDS_TEXT["human-approval"])
        self.assertEqual(self.next(ticket="LOCAL-002")["digest"]["needs_person"], "Answer the grooming interview, one question at a time.")

    def test_only_a_recorded_cost_is_shown_and_time_comes_from_the_cell(self):
        (self.project / ".factory").mkdir()
        self.put(self.project, {
            ".factory/intake/ledger.json": json.dumps({"supervisor": {"executions": {
                "x000000000001": {"ticket_id": "LOCAL-001", "cost_usd": 0.5}, "x000000000002": {"ticket_id": "LOCAL-001", "cost_usd": 0.25},
                "x000000000003": {"ticket_id": "LOCAL-001", "cost_usd": None}, "x000000000004": {"ticket_id": "LOCAL-001", "cost_usd": True},
                "x000000000005": {"ticket_id": "LOCAL-002", "cost_usd": 9.0}}}}),
            ".factory/worktrees/LOCAL-001/cell.json": json.dumps({"stage": "verified", "created_at": "2026-11-12T10:00:00+00:00", "updated_at": "2026-11-12T12:05:00+00:00"}),
        })
        digest = self.next()["digest"]
        self.assertEqual(digest["time_and_cost"], "2 h 5 min recorded; cost $0.75 recorded over 2 executions (2 more with no cost recorded)")
        self.assertEqual((digest["cost_usd"], digest["elapsed_seconds"]), (0.75, 7500.0))
        self.assertTrue(self.next(ticket="LOCAL-003")["digest"]["time_and_cost"].endswith("cost not recorded"))
        self.assertEqual(self.next(ticket="LOCAL-003")["digest"]["time_and_cost"], "time not recorded; cost not recorded")

    def test_status_carries_a_digest(self):
        self.ready()
        self.cell_cmd("open", "LOCAL-009")
        (self.project / ".factory/worktrees/LOCAL-009/cell.json").write_text(json.dumps({"ticket_id": "LOCAL-009", "stage": "blocked"}))
        (self.project / ".factory/worktrees/LOCAL-009/build.json").write_text(json.dumps({"loop": 2, "tasks": [{"id": "T01", "status": "done"}]}))
        board = json.loads(self.run_cmd("status")[1])
        self.assertEqual(next(iter(board)), "digest")
        self.assertEqual(board["digest"]["where"], "2 tickets: 1 ready to run, 1 waiting on a person")
        self.assertEqual(board["digest"]["needs_person"], "LOCAL-009: " + run.NEEDS_TEXT["person-to-take-over"])
        self.assertTrue(board["digest"]["time_and_cost"].endswith("cost not recorded"))

    def test_the_digest_reads_no_machine_local_file(self):
        """Cost comes from the intake ledger, which run.py already reads; nothing under .factory/local is opened for it."""
        for name in ("run.py", "explain.py"):
            source = (ROOT / "skills/run/scripts" / name).read_text()
            self.assertNotIn("runner.json", source)
            self.assertNotIn('/ "local"', source)


class BareNumberTest(Base):
    KNOWN = ["LOCAL-001", "LOCAL-004", "LOCAL-104", "GH-7", "LOCAL-007", "104"]

    def test_the_pure_resolver(self):
        resolve = run.resolve_ticket
        self.assertEqual(resolve("4", self.KNOWN), ("LOCAL-004", "4"))
        self.assertEqual(resolve("004", self.KNOWN), ("LOCAL-004", "004"))
        self.assertEqual(resolve("1", self.KNOWN), ("LOCAL-001", "1"))
        self.assertEqual(resolve("LOCAL-004", self.KNOWN), ("LOCAL-004", None), "a full ID is never reinterpreted")
        self.assertEqual(resolve("LOCAL-999", self.KNOWN), ("LOCAL-999", None))
        self.assertEqual(resolve("104", self.KNOWN), ("104", None), "a number that is itself a known ID stays as it is")
        with self.assertRaises(run.RunError) as ambiguous:
            resolve("7", self.KNOWN)
        self.assertIn("GH-7, LOCAL-007", str(ambiguous.exception))
        with self.assertRaises(run.RunError) as missing:
            resolve("55", self.KNOWN)
        self.assertIn("No known ticket has the number 55", str(missing.exception))
        self.assertEqual(resolve("55", self.KNOWN, native_numbers=True), ("55", None), "a GitHub-style tracker numbers its own tickets")
        with self.assertRaises(run.RunError):
            resolve("4", self.KNOWN, native_numbers=True)  # the tracker's own 4 and LOCAL-004

    def test_next_and_explain_accept_a_bare_number(self):
        self.ready()
        step = self.next(ticket="1")
        self.assertEqual((step["ticket_id"], step["resolved_from"], step["action"]), ("LOCAL-001", "1", "build"))
        self.assertNotIn("resolved_from", self.next(ticket="LOCAL-001"))
        code, out, err = self.run_cmd("explain", "001", "--json")
        self.assertEqual(code, 0, err)
        self.assertEqual((json.loads(out)["ticket_id"], json.loads(out)["resolved_from"]), ("LOCAL-001", "001"))

    def test_no_match_and_more_than_one_are_refused(self):
        (self.project / ".factory").mkdir()
        self.put(self.project, {".factory/tickets/LOCAL-004.md": "---\nid: LOCAL-004\nstate: open\nlabels: []\n---\n",
                                ".factory/inbox/JIRA-4.json": json.dumps({"ticket_id": "JIRA-4"})})
        code, _, err = self.run_cmd("next", "9")
        self.assertEqual(code, 1)
        self.assertIn("No known ticket has the number 9", err)
        code, out, err = self.run_cmd("next", "4")
        self.assertEqual((code, out), (1, ""))
        self.assertIn("JIRA-4, LOCAL-004", err)
        self.assertIn("nothing was done", err)


class GitHubHardeningTest(Base):
    """A project on GitHub: the hardening ticket MACH files is a GitHub issue (here the stand-in for gh), its ID is the
    bare issue number, and the line builds it like a local one: its repo-hardening label read from the issue."""

    def setUp(self):
        super().setUp()
        from test_mach_product_issues import FAKE_GH  # the stand-in for gh: issues and labels kept in a JSON file
        bin_dir = Path(self.tmp.name).resolve() / "gh-bin"
        bin_dir.mkdir(exist_ok=True)
        gh = bin_dir / "gh"
        gh.write_text(FAKE_GH.replace("#!/usr/bin/env python3", "#!" + sys.executable, 1))
        gh.chmod(0o755)
        self.gh_state = Path(self.tmp.name).resolve() / "gh.json"
        self.gh_state.write_text(json.dumps({"repo": "acme/app", "me": "erin-eng", "issues": {}, "labels": [], "fail": {}, "calls": []}))
        patcher = mock.patch.dict("os.environ", {"PATH": f"{bin_dir}{os.pathsep}{os.environ['PATH']}", "FAKE_GH_STATE": str(self.gh_state)})
        patcher.start()
        self.addCleanup(patcher.stop)
        os.environ.pop("ISSUE_PROVIDER", None)
        git(self.project, "remote", "add", "origin", "git@github.com:acme/app.git")
        self.put(self.project, {".factory/config.json": json.dumps({"tickets": {"provider": "github"}})})

    def ticket(self, *argv):
        done = subprocess.run([sys.executable, str(ROOT / "skills/ticket/scripts/ticket.py"), "--project", str(self.project), *argv],
                              capture_output=True, text=True)
        self.assertEqual(done.returncode, 0, done.stderr)
        return json.loads(done.stdout)

    def issue(self, number):
        return json.loads(self.gh_state.read_text())["issues"][str(number)]

    def test_the_hardening_ticket_is_a_github_issue_and_is_built_by_its_number(self):
        from test_build import IMPL, IMPL2, INTENT, PLAN, RED_TEST, SCENARIO_TEST, SPEC, SPEC_NAME
        made = self.ticket("create", "--title", "Harden repository for autonomous work", "--label", "repo-hardening",
                           "--body", "## Acceptance criteria\n\n- [ ] The baseline tests pass.")
        self.assertEqual((made["ticket_id"], made["provider"], made["url"]), ("1", "github", "https://github.com/acme/app/issues/1"))
        self.assertNotIn("kept_here", made)
        self.assertEqual([label["name"] for label in self.issue(1)["labels"]], ["repo-hardening"])
        self.assertFalse((self.project / ".factory/tickets").is_dir() and list((self.project / ".factory/tickets").iterdir()), "nothing kept here")

        step = self.next(ticket="1")
        self.assertEqual((step["ticket_id"], step["action"]), ("1", "groom"))
        info = json.loads(self.cell_cmd("open", "1"))
        cellroot = self.project / ".factory/worktrees/1"
        work = Path(info["workdir"])
        self.assertEqual(work, cellroot / "repo")
        self.assertEqual(git(work, "rev-parse", "--abbrev-ref", "HEAD").stdout.strip(), "feature/1")
        self.put(work, {f"specs/slices/{SPEC_NAME}": SPEC})
        self.put(cellroot, {"intent.md": INTENT.replace("LOCAL-001 (local)", "1 (github)").replace("LOCAL-001", "1")})
        self.cell_cmd("finalize", "1", "--spec", f"specs/slices/{SPEC_NAME}")
        self.put(cellroot, {"plan.md": PLAN})
        self.cell_cmd("check-plan", "1")

        self.audit_report("Bronze")
        self.assertEqual(self.next(ticket="1")["action"], "build", "Bronze builds a ticket whose issue carries repo-hardening")
        (self.project / ".factory/inbox/1.json").unlink()
        stopped = self.next(ticket="1")
        self.assertEqual((stopped["action"], stopped["needs"]), ("stop", "repository-hardening"), "without its labels it is like any other ticket")
        self.assertEqual(self.ticket("view", "1")["labels"], ["repo-hardening"], "the labels are read from the issue itself")
        self.assertEqual(self.next(ticket="1")["action"], "build")

        started = self.b_ok("start", "1")
        self.assertTrue(started["audit"]["human_review_required"], "a person reviews every hardening ticket")
        for task, kind, files in (("T01", "red", {"tests/test_invite.py": RED_TEST}), ("T02", "green", {"app/invite.py": IMPL}),
                                  ("T03", "red", {"tests/test_scenarios.py": SCENARIO_TEST}), ("T04", "green", {"app/invite.py": IMPL2}),
                                  ("T05", "done", {"README.md": "# Sample\n\nAdmins can invite teammates.\n"})):
            self.put(work, files)
            self.b_ok(kind, "1", task)
        self.b_ok("finish", "1")
        step = self.next(ticket="1")
        self.assertEqual((step["action"], step["prompt"]), ("verify", "Verify MACH ticket 1."))

        self.ticket("update", "1", "--state", "in_progress", "--comment", "Building.")
        self.assertIn("mach:in_progress", [label["name"] for label in self.issue(1)["labels"]])
        self.ticket("update", "1", "--state", "closed")
        self.assertEqual(self.issue(1)["state"], "CLOSED")

    def b_ok(self, *argv):
        out, err = io.StringIO(), io.StringIO()
        with redirect_stdout(out), redirect_stderr(err):
            code = build_main(build, ["--project", str(self.project), *argv])
        self.assertEqual(code, 0, err.getvalue() + out.getvalue())
        return json.loads(out.getvalue())


class DoctorTest(Base):
    def test_doctor_is_reachable_without_a_factory_folder(self):
        self.assertFalse((self.project / ".factory").exists())
        calls = []
        fake = type(sys)("doctor")
        fake.main = lambda argv=None, project=None: calls.append((list(argv or []), project)) or 0
        with mock.patch.dict(sys.modules, {"doctor": fake}):
            code, _, err = self.run_cmd("doctor", "--fix", "--json")
            self.assertEqual(code, 0, err)
            self.assertEqual(self.run_cmd("doctor")[0], 0)
        self.assertEqual(calls, [(["--fix", "--json"], self.project), ([], self.project)])
        self.assertFalse((self.project / ".factory").exists(), "run.py itself creates nothing for the doctor")


class WorkflowScriptTest(unittest.TestCase):
    SCRIPT = (ROOT / "workflows" / "belt.js").read_text(encoding="utf-8")

    def test_meta_is_a_pure_literal_at_the_top_with_matching_phases(self):
        self.assertTrue(self.SCRIPT.startswith("export const meta = {"))
        meta = self.SCRIPT[:self.SCRIPT.index("\n}\n") + 3]
        self.assertNotRegex(meta, r"\$\{|\.\.\.|\(\)")
        declared = set(re.findall(r"\{ title: '([^']+)'", meta))
        used = set(re.findall(r"phase\('([^']+)'\)", self.SCRIPT)) | set(re.findall(r": '(Preflight|Groom|Build|Verify|Review|Wrap up)'", self.SCRIPT))
        self.assertTrue(used and used <= declared, used - declared)

    def test_script_avoids_what_workflows_forbid(self):
        body = re.sub(r"//.*", "", self.SCRIPT)
        for banned in ("Date.now", "Math.random", "new Date(", "require(", "import ", "process.", ": string", "interface "):
            self.assertNotIn(banned, body)

    def test_the_script_never_decides_the_order_itself(self):
        self.assertIn("clerk(`next ${ticket} --headless", self.SCRIPT)
        self.assertIn("/mach:run where", self.SCRIPT)
        self.assertIn("is_mach_project !== true", self.SCRIPT)
        self.assertNotIn("name: 'run'", self.SCRIPT, "the workflow must not share a name with the run skill")
        self.assertNotRegex(self.SCRIPT, r"/mach:(build|verify|review|intent|cleanup)\b", "stations are named by run.py, not hard-coded")

    @unittest.skipUnless(shutil.which("node"), "node is not installed")
    def test_body_is_valid_javascript(self):
        body = self.SCRIPT.replace("export const meta", "const meta", 1)
        wrapped = "async function workflow(args, agent, parallel, pipeline, phase, log, budget) {\n" + body + "\n}\n"
        done = subprocess.run(["node", "--check", "-"], input=wrapped, capture_output=True, text=True)
        self.assertEqual(done.returncode, 0, done.stderr)

    @unittest.skipUnless(shutil.which("node"), "node is not installed")
    def test_a_relayed_step_is_cleaned_before_any_agent_starts(self):
        # M7 P3: a relay returned '""' or blank lines as the agent type; the belt passed it on and the step failed.
        source = self.SCRIPT[self.SCRIPT.index("// BEGIN cleanStep"):self.SCRIPT.index("// END cleanStep")]
        types = re.search(r"const AGENT_TYPES = (.*)\n", self.SCRIPT).group(1)
        cases = {
            "quotes": {"action": "plan", "stop": False, "reason": "r", "agent_type": '""', "model": "opus", "prompt": "Plan it."},
            "blank_lines": {"action": "plan", "stop": False, "reason": "r", "agent_type": "\n\n", "model": "", "prompt": "Plan it."},
            "known": {"action": "build", "stop": False, "reason": "r", "agent_type": " mach-builder ", "prompt": "Build it."},
            "unknown": {"action": "build", "stop": False, "reason": "r", "agent_type": "general-purpose", "prompt": "Build it."},
            "error": {"action": "ERROR", "stop": False, "reason": "refused: no such ticket"},
            "nothing": None,
            "no_prompt": {"action": "verify", "stop": False, "reason": "r", "agent_type": "mach:verifier", "prompt": "  "},
            "made_up": {"action": "deploy", "stop": False, "reason": "r", "prompt": "x"},
            "stop": {"action": "stop", "stop": True, "reason": "waiting", "needs": "human-approval", "agent_type": "''"},
            "worker_in_cell": {"action": "stop", "stop": True, "reason": "Another worker was handed the plan step.", "needs": " worker-in-cell ", "agent_type": ""},
            "lanes": {"action": "build-lanes", "stop": False, "reason": "r", "stage": "building", "agent_type": "", "prompt": ""},
        }
        program = (f"const AGENT_TYPES = {types}\n{source}\nconst cases = {json.dumps(cases)}\n"
                   "const out = {}; for (const [k, v] of Object.entries(cases)) out[k] = cleanStep(v, AGENT_TYPES)\n"
                   "process.stdout.write(JSON.stringify(out))\n")
        done = subprocess.run(["node", "-e", program], capture_output=True, text=True)
        self.assertEqual(done.returncode, 0, done.stderr)
        got = json.loads(done.stdout)
        self.assertEqual((got["quotes"]["step"]["agent_type"], got["quotes"]["step"]["model"], got["quotes"]["note"]), ("", "opus", ""))
        self.assertEqual(got["blank_lines"]["step"]["agent_type"], "")
        self.assertEqual(got["known"]["step"]["agent_type"], "mach-builder")
        self.assertEqual(got["unknown"]["step"]["agent_type"], "")
        self.assertIn("unknown agent type 'general-purpose' ignored", got["unknown"]["note"])
        self.assertEqual(got["error"], {"error": "refused: no such ticket"})
        self.assertEqual(got["nothing"], {"error": "run.py next returned nothing usable"})
        self.assertIn("no prompt", got["no_prompt"]["error"])
        self.assertIn("unknown step 'deploy'", got["made_up"]["error"])
        self.assertEqual((got["stop"]["step"]["stop"], got["stop"]["step"]["agent_type"]), (True, ""))
        self.assertEqual((got["worker_in_cell"]["step"]["stop"], got["worker_in_cell"]["step"]["needs"], got["worker_in_cell"]["note"]), (True, "worker-in-cell", ""))
        self.assertEqual((got["lanes"]["step"]["action"], got["lanes"]["step"]["stop"], got["lanes"]["step"]["prompt"]), ("build-lanes", False, ""),
                         "build-lanes has no prompt: its builders' prompts come from lanes-start")

    @unittest.skipUnless(shutil.which("node"), "node is not installed")
    def test_a_relayed_schedule_is_cleaned_before_any_ticket_starts(self):
        """M9 1.6: a relay's copy of run.py schedule is not trusted. Only pending tickets start, each once, never past the ceiling read or 8."""
        source = self.SCRIPT[self.SCRIPT.index("// BEGIN cleanSchedule"):self.SCRIPT.index("// END cleanSchedule")]
        start = lambda *names: [{"ticket_id": name, "until": ""} for name in names]
        cases = {
            "pending_only": [{"in_force": 3, "start": start("A", "Z", "A", "B"), "held": [], "refused": ""}, ["A", "B", "C"], []],
            "ceiling_counts_running": [{"in_force": 2, "start": start("B", "C"), "held": [], "refused": ""}, ["B", "C"], ["A"]],
            "never_past_eight": [{"in_force": 50, "start": start(*[f"T{n}" for n in range(12)]), "held": [], "refused": ""}, [f"T{n}" for n in range(12)], []],
            "unreadable_ceiling_is_one": [{"in_force": "lots", "start": start("A", "B"), "held": [], "refused": ""}, ["A", "B"], []],
            "missing_ceiling_is_one": [{"start": start("A", "B"), "held": []}, ["A", "B"], []],
            "ceiling_as_text": [{"in_force": " 2 ", "start": start("A", "B", "C"), "held": [], "refused": ""}, ["A", "B", "C"], []],
            "already_running": [{"in_force": 3, "start": start("A", "B"), "held": [], "refused": ""}, ["A", "B"], ["A"]],
            "until": [{"in_force": 8, "start": [{"ticket_id": "A", "until": "build"}, {"ticket_id": "B", "until": '""'}, {"ticket_id": "C", "until": "null"},
                                                {"ticket_id": "D", "until": "deploy"}, {"ticket_id": "E"}], "held": [], "refused": ""}, ["A", "B", "C", "D", "E"], []],
            "given": [{"in_force": 3, "start": [{"ticket_id": "LOCAL-004", "given": "4", "until": ""}], "held": [], "refused": ""}, ["4"], []],
            "held": [{"in_force": 1, "start": start("A"), "held": [{"ticket_id": "A", "why": "x"}, {"ticket_id": "B", "why": " it waits ", "after": ["A", "", 7]},
                                                              {"ticket_id": "B", "why": "again"}, {"ticket_id": "Q", "why": "not pending"}, {"ticket_id": "C", "why": "x" * 900}], "refused": ""},
                     ["A", "B", "C"], []],
            "refused": [{"in_force": 3, "start": start("A"), "held": [], "refused": "refused: no such ticket"}, ["A"], []],
            "nothing": [None, ["A"], []],
            "junk": [{"in_force": 3, "start": "A B", "held": {"A": 1}, "refused": ""}, ["A"], []],
        }
        program = (f"{source}\nconst cases = {json.dumps(cases)}\n"
                   "const out = {}; for (const [k, [plan, pending, running]] of Object.entries(cases)) out[k] = cleanSchedule(plan, pending, running, 8)\n"
                   "process.stdout.write(JSON.stringify(out))\n")
        done = subprocess.run(["node", "-e", program], capture_output=True, text=True)
        self.assertEqual(done.returncode, 0, done.stderr)
        got = json.loads(done.stdout)
        names = lambda key: [item["ticket"] for item in got[key]["start"]]
        self.assertEqual(names("pending_only"), ["A", "B"])
        self.assertEqual(names("ceiling_counts_running"), ["B"])
        self.assertEqual((len(names("never_past_eight")), got["never_past_eight"]["ceiling"]), (8, 8))
        self.assertEqual((names("unreadable_ceiling_is_one"), names("missing_ceiling_is_one"), names("ceiling_as_text")), (["A"], ["A"], ["A", "B"]))
        self.assertEqual(names("already_running"), ["B"])
        self.assertEqual([item["until"] for item in got["until"]["start"]], ["build", "", "", "build", ""])
        self.assertEqual(got["given"]["start"], [{"ticket": "4", "until": ""}])
        self.assertEqual([(item["ticket"], item["after"]) for item in got["held"]["held"]], [("B", ["A"]), ("C", [])])
        self.assertEqual(got["held"]["held"][0]["why"], "it waits")
        self.assertEqual(len(got["held"]["held"][1]["why"]), 400)
        self.assertEqual(got["refused"], {"error": "refused: no such ticket", "start": [], "held": []})
        self.assertEqual(got["nothing"]["error"], "run.py schedule returned nothing usable")
        self.assertEqual((got["junk"]["start"], got["junk"]["held"]), ([], []))

    BELT_HARNESS = r"""
const stages = STAGES
const asked = []
const logs = []
const workers = []
const scheduleSays = SCHEDULE_RULES
async function agent(prompt, opts) {
  opts = opts || {}
  if (opts.label === 'locate the belt script') {
    const found = { project: '/p', run_script: '/x/run.py', python: 'python3' }
    if ('holder' in scheduleSays) found.holder = scheduleSays.holder
    return found
  }
  const block = prompt.match(/```bash\n(.*)\n```/)
  const lane = prompt.match(/^Build lane (L[0-9]+) of MACH ticket ([A-Z]+)/)
  if (!block && lane) {  // a lane builder: the scripted lanes-start answers say what came of it
    asked.push(`Lane ${lane[1]} ${lane[2]} ${opts.agentType || ''} ${opts.model || ''}`.trim())
    return `built ${lane[1]}`
  }
  if (!block) {  // a worker: move the ticket the way its station would
    const [verb, ticket] = prompt.split(' ')
    if (verb === 'Seat') { asked.push(`${prompt} ${opts.agentType || ''} ${opts.model || ''}`.trim()); return 'reviewed' }
    workers.push({ step: `${verb} ${ticket}`, agentType: opts.agentType || '', model: opts.model || '' })
    if (verb === 'Plan') stages[ticket] = scheduleSays.stuck_plan && scheduleSays.stuck_plan.includes(ticket) ? stages[ticket] : 'planned'
    if (verb === 'Build') stages[ticket] = 'approved'
    asked.push(`${verb} ${ticket}`)
    return 'done'
  }
  asked.push(block[1].replace('python3 "/x/run.py" --project "/p" ', ''))
  const command = asked[asked.length - 1].replace(/ --holder [0-9a-f]+$/, '')
  if (command === 'preflight') return { is_mach_project: true, project: '/p', audit_state: 'ok', observe_due: false, factory_tuning_ready: [] }
  if (command.startsWith('review-start ')) return { refused: '', seats: [{ role: 'product', model: 'sonnet', agent_type: 'mach:reviewer', prompt: `Seat product ${command.split(' ')[1]} asked` }] }
  if (command.startsWith('review-tally ')) { stages[command.split(' ')[1]] = scheduleSays.review_sticks ? 'verified' : 'approved'; return { outcome: 'APPROVED' } }
  if (command.startsWith('next ')) {
    const ticket = command.split(' ')[1]
    const stage = stages[ticket]
    if ((scheduleSays.claimed || []).includes(ticket)) {
      return { action: 'stop', stop: true, reason: 'Another worker was handed the plan step at 09:00.', stage, needs: 'worker-in-cell', agent_type: '' }
    }
    if (stage === 'spec-ready') return { action: 'plan', stop: false, reason: 'r', stage, agent_type: '', model: 'opus', prompt: `Plan ${ticket}` }
    if (stage === 'lanes') return { action: 'build-lanes', stop: false, reason: 'r', stage: 'building', agent_type: '', prompt: '' }
    if (stage === 'planned') return { action: 'build', stop: false, reason: 'r', stage, agent_type: 'mach:builder', model: 'opus', prompt: `Build ${ticket}` }
    if (stage === 'verified') {
      const step = { action: 'review', stop: false, reason: 'r', stage, agent_type: '', prompt: '' }
      if (command.includes(' --seat') && scheduleSays.seat_refused) step.seat_refused = scheduleSays.seat_refused
      else if (command.includes(' --seat')) step.seats = [{ role: 'product', model: 'sonnet', agent_type: 'mach:reviewer', prompt: `Seat product ${ticket} with-step` }]
      return step
    }
    return { action: 'stop', stop: true, reason: 'approved', stage, needs: 'merge', agent_type: '' }
  }
  if (command.startsWith('lanes-start ')) {
    const answer = (scheduleSays.lanes_start || []).shift() || { status: 'ERROR', reason: 'no answer scripted', then: '', lanes: [] }
    if (answer.then === 'next') stages[command.split(' ')[1]] = 'planned'
    return answer
  }
  if (command.startsWith('lanes-hand-back ')) {
    return (scheduleSays.hand_back || []).shift() || { status: 'ERROR', reason: 'no hand-back scripted', then: '' }
  }
  if (command.startsWith('lanes-join ')) {
    const answer = scheduleSays.join || { status: 'ERROR', reason: 'no join scripted', then: '' }
    if (answer.then === 'next') stages[command.split(' ')[1]] = 'approved'
    return answer
  }
  if (command.startsWith('schedule ')) {
    const words = command.split(' ').slice(1)
    const at = words.indexOf('--running')
    const pending = words.slice(0, at < 0 ? words.length : at).filter(word => !word.startsWith('--'))
    const running = at < 0 ? [] : words.slice(at + 1).filter(word => !word.startsWith('--'))
    const start = []
    const held = []
    for (const ticket of pending) {
      const rule = (scheduleSays.hold || {})[ticket]
      if (rule && (rule === '*' || running.includes(rule) || start.some(item => item.ticket_id === rule))) {
        held.push({ ticket_id: ticket, why: `held behind ${rule}`, after: [rule] })
        continue
      }
      const prepare = stages[ticket] === 'spec-ready' || (scheduleSays.always_prepare || []).includes(ticket)
      start.push({ ticket_id: ticket, until: prepare ? 'build' : '' })
    }
    return { refused: '', in_force: 3, start, held }
  }
  return {}
}
async function parallel(fns) { return Promise.all(fns.map(fn => fn())) }
function phase() {}
function log(message) { logs.push(message) }
async function workflow(args, agent, parallel, pipeline, phase, log, budget) {
BODY
}
workflow(ARGS, agent, parallel, null, phase, log, null).then(result => process.stdout.write(JSON.stringify({ result, asked, stages, logs, workers })))
"""

    def run_belt(self, args, stages, rules):
        body = self.SCRIPT.replace("export const meta", "const meta", 1)
        program = (self.BELT_HARNESS.replace("STAGES", json.dumps(stages)).replace("SCHEDULE_RULES", json.dumps(rules))
                   .replace("ARGS", json.dumps(args)).replace("BODY", body))
        done = subprocess.run(["node", "-e", program], capture_output=True, text=True)
        self.assertEqual(done.returncode, 0, done.stderr)
        return json.loads(done.stdout)

    @unittest.skipUnless(shutil.which("node"), "node is not installed")
    def test_the_pool_prepares_requeues_and_holds_as_the_schedule_says(self):
        got = self.run_belt({"tickets": ["A", "B", "D"], "limit": 2}, {"A": "spec-ready", "B": "planned", "D": "planned"}, {"hold": {"B": "A", "D": "*"}})
        outcomes = {item["ticket"]: item["outcome"] for item in got["result"]["tickets"]}
        self.assertEqual(outcomes, {"A": "stopped", "B": "stopped", "D": "held"})
        schedules = [command for command in got["asked"] if command.startswith("schedule")]
        self.assertEqual(schedules[0], "schedule A B D --limit 2")
        self.assertIn("schedule A B D --limit 2", schedules[1:])  # A came back from preparing, in the order given
        self.assertLess(got["asked"].index("Plan A"), got["asked"].index("Build B"), "B started only after A stopped preparing")
        self.assertEqual(got["result"]["held"], ["D: held behind *"])
        self.assertEqual((got["stages"]["A"], got["stages"]["B"]), ("approved", "approved"))

    @unittest.skipUnless(shutil.which("node"), "node is not installed")
    def test_the_pool_keeps_until_array_args_and_reports_a_ticket_prepared_twice_as_stuck(self):
        got = self.run_belt(["A", "C"], {"A": "planned", "C": "spec-ready"}, {"always_prepare": ["C"]})
        outcomes = {item["ticket"]: (item["outcome"], item.get("reason", "")) for item in got["result"]["tickets"]}
        self.assertEqual(outcomes["A"][0], "stopped")
        self.assertEqual(outcomes["C"], ("stuck", "it was prepared twice without reaching the line: its plan is still not recorded"))
        self.assertEqual(got["asked"].count("Plan C"), 1)
        got = self.run_belt({"tickets": ["A"], "until": "build"}, {"A": "spec-ready"}, {})
        (only,) = got["result"]["tickets"]
        self.assertEqual((only["outcome"], only["waiting_for"]), ("stopped", "a person: stopped before build, as asked"))
        self.assertNotIn("Build A", got["asked"])

    @unittest.skipUnless(shutil.which("node"), "node is not installed")
    def test_the_belt_passes_one_holder_on_every_next_and_schedule(self):
        """M9 5.2: the belt gets one holder from its first relay (run.py where) and passes it on every next and schedule."""
        holder = "0123456789abcdef0123456789abcdef"
        got = self.run_belt({"tickets": ["A", "B"]}, {"A": "spec-ready", "B": "planned"}, {"holder": f' "{holder}" '})
        relayed = [command for command in got["asked"] if command.split(" ")[0] in ("next", "schedule", "where", "preflight", "status", "review-start", "review-tally")]
        claimed = [command for command in relayed if command.startswith(("next ", "schedule "))]
        self.assertIn("lanes-join", self.SCRIPT[self.SCRIPT.index("const RUN = "):self.SCRIPT.index("async function review(")],
                      "the clerk passes the holder on lanes-start and lanes-join too")
        self.assertTrue(claimed and all(command.endswith(f" --holder {holder}") for command in claimed), claimed)
        self.assertTrue(all(command.count("--holder") == 1 for command in claimed))
        self.assertFalse([command for command in relayed if "--holder" in command and not command.startswith(("next ", "schedule "))])
        self.assertIn(f"schedule A B --holder {holder}", got["asked"])
        self.assertEqual({item["ticket"]: item["outcome"] for item in got["result"]["tickets"]}, {"A": "stopped", "B": "stopped"})
        self.assertFalse(any("holder" in message for message in got["logs"]))

    @unittest.skipUnless(shutil.which("node"), "node is not installed")
    def test_without_a_usable_holder_the_belt_runs_unclaimed_and_says_so(self):
        for bad in ("", "not-hex; rm -rf /", "ABCDEF0123456789", "a" * 65, None):
            rules = {} if bad is None else {"holder": bad}
            got = self.run_belt(["A"], {"A": "planned"}, rules)
            self.assertFalse([command for command in got["asked"] if "--holder" in command], bad)
            self.assertIn("next A --headless --belt --seat", got["asked"])
            self.assertTrue(any("no usable holder" in message for message in got["logs"]), bad)
            self.assertEqual(got["stages"]["A"], "approved")

    @unittest.skipUnless(shutil.which("node"), "node is not installed")
    def test_a_worker_in_the_cell_stops_the_ticket_like_any_stop(self):
        got = self.run_belt({"tickets": ["A", "B"]}, {"A": "spec-ready", "B": "planned"}, {"holder": "ab" * 16, "claimed": ["A"]})
        (a,) = [item for item in got["result"]["tickets"] if item["ticket"] == "A"]
        self.assertEqual((a["outcome"], a["waiting_for"]), ("stopped", "worker-in-cell"))
        self.assertNotIn("Plan A", got["asked"], "no second worker is started in a claimed cell")
        self.assertIn("A: worker-in-cell", got["result"]["waiting_on_a_person"])
        self.assertEqual(got["stages"]["B"], "approved")

    @unittest.skipUnless(shutil.which("node"), "node is not installed")
    def test_a_relayed_holder_is_cleaned(self):
        source = self.SCRIPT[self.SCRIPT.index("// BEGIN cleanHolder"):self.SCRIPT.index("// END cleanHolder")]
        cases = {"plain": "0123456789abcdef", "quoted": ' "0123456789abcdef"\n', "upper": "0123456789ABCDEF", "short": "abc1234",
                 "long": "a" * 65, "longest": "a" * 64, "shell": "abcdef12 --take-over", "number": 12345678, "none": None}
        program = (f"{source}\nconst cases = {json.dumps(cases)}\n"
                   "const out = {}; for (const [k, v] of Object.entries(cases)) out[k] = cleanHolder(v)\n"
                   "process.stdout.write(JSON.stringify(out))\n")
        done = subprocess.run(["node", "-e", program], capture_output=True, text=True)
        self.assertEqual(done.returncode, 0, done.stderr)
        got = json.loads(done.stdout)
        self.assertEqual((got["plain"], got["quoted"], got["longest"]), ("0123456789abcdef", "0123456789abcdef", "a" * 64))
        for key in ("upper", "short", "long", "shell", "number", "none"):
            self.assertEqual(got[key], "", key)


    # ---- 0.32.2: fewer relays, and every step's model

    PLACE = {"run_script": "/x/run.py", "project": "/p", "python": "python3"}

    @unittest.skipUnless(shutil.which("node"), "node is not installed")
    def test_a_place_in_the_arguments_is_used_only_when_it_is_plain(self):
        source = self.SCRIPT[self.SCRIPT.index("// BEGIN cleanPlace"):self.SCRIPT.index("// END cleanPlace")]
        good = {"run_script": "/Users/a b/.claude/skills/mach/scripts/run.py", "project": "/Users/a b/proj/", "python": "/opt/homebrew/bin/python3.12", "holder": "ab" * 8}
        cases = {"good": good, "no_python": {k: v for k, v in good.items() if k != "python"}, "relative": {**good, "run_script": "skills/run.py"},
                 "not_run": {**good, "run_script": "/x/other.py"}, "quote": {**good, "project": '/p"; rm -rf /'}, "dollar": {**good, "project": "/p/$(id)"},
                 "dots": {**good, "run_script": "/x/../run.py"}, "python_words": {**good, "python": "python3; id"}, "tickets_only": {"tickets": ["A"]},
                 "newline": {**good, "project": "/p\nid"}, "none": None}
        program = (f"{source}\nconst cases = {json.dumps(cases)}\nconst out = {{}}; for (const [k, v] of Object.entries(cases)) out[k] = cleanPlace(v)\n"
                   "process.stdout.write(JSON.stringify(out))\n")
        done = subprocess.run(["node", "-e", program], capture_output=True, text=True)
        self.assertEqual(done.returncode, 0, done.stderr)
        got = json.loads(done.stdout)
        self.assertEqual(got["good"], {**good, "project": "/Users/a b/proj"})
        self.assertEqual(got["no_python"]["python"], "python3")
        for key in ("relative", "not_run", "quote", "dollar", "dots", "python_words", "tickets_only", "newline", "none"):
            self.assertIsNone(got[key], key)

    @unittest.skipUnless(shutil.which("node"), "node is not installed")
    def test_with_its_place_in_the_arguments_the_belt_asks_one_question_before_the_schedule(self):
        holder = "0123456789abcdef0123456789abcdef"
        got = self.run_belt({"tickets": ["A"], **self.PLACE, "holder": holder}, {"A": "planned"}, {"holder": "f" * 32})
        self.assertEqual(got["asked"][:2], ["preflight", f"schedule A --holder {holder}"], "no agent looked for the script, and its holder is the arguments' own")
        self.assertEqual(got["asked"].count("preflight"), 2, "once before the first ticket and once at the end")
        self.assertFalse([command for command in got["asked"] if command.startswith(("where", "status"))])
        # Without the place, or with one that is not plain, an agent looks for it as before.
        for args in (["A"], {"tickets": ["A"], **self.PLACE, "project": '/p"; id'}):
            got = self.run_belt(args, {"A": "planned"}, {"holder": holder})
            self.assertEqual(got["asked"][:2], ["preflight", f"schedule A --holder {holder}"])
            self.assertEqual(got["stages"]["A"], "approved")

    @unittest.skipUnless(shutil.which("node"), "node is not installed")
    def test_a_review_step_comes_with_its_seats_and_no_second_question(self):
        got = self.run_belt(["A"], {"A": "verified"}, {})
        self.assertIn("Seat product A with-step mach:reviewer sonnet", got["asked"])
        self.assertFalse([command for command in got["asked"] if command.startswith("review-start")])
        self.assertIn("review-tally A", got["asked"])
        self.assertEqual(got["stages"]["A"], "approved")
        # A refusal that came with the step is the ticket's error, and nothing is asked again.
        got = self.run_belt(["A"], {"A": "verified"}, {"seat_refused": "The review station refused to start."})
        (only,) = got["result"]["tickets"]
        self.assertEqual((only["outcome"], only["reason"]), ("error", "The review station refused to start."))
        self.assertFalse([command for command in got["asked"] if command.startswith(("review-start", "Seat"))])

    @unittest.skipUnless(shutil.which("node"), "node is not installed")
    def test_review_is_not_started_with_the_step_before_a_stop_or_after_it_just_ran(self):
        got = self.run_belt({"tickets": ["A"], "until": "review"}, {"A": "verified"}, {})
        self.assertIn("next A --headless --belt", got["asked"], "a run that stops before review starts no round")
        self.assertFalse([command for command in got["asked"] if command.startswith("Seat")])
        got = self.run_belt(["A"], {"A": "verified"}, {"review_sticks": True})
        nexts = [command for command in got["asked"] if command.startswith("next ")]
        self.assertEqual(nexts, ["next A --headless --belt --seat", "next A --headless --belt", "next A --headless --belt"])
        self.assertEqual(len([command for command in got["asked"] if command.startswith("Seat")]), 2, "the third time it is stuck before any round starts")
        self.assertEqual(got["result"]["tickets"][0]["outcome"], "stuck")

    @unittest.skipUnless(shutil.which("node"), "node is not installed")
    def test_a_step_with_an_agent_type_still_gets_its_model(self):
        got = self.run_belt(["A"], {"A": "spec-ready"}, {"always_prepare": []})
        self.assertIn({"step": "Build A", "agentType": "mach:builder", "model": "opus"}, got["workers"])
        self.assertIn({"step": "Plan A", "agentType": "", "model": "opus"}, got["workers"])

    # ---- lanes (M22): the build-lanes step

    LANE_HOLDER = "0123456789abcdef"

    @staticmethod
    def lane(name, done=0, ticket="A", root="/p", holder=None, **changes):
        workdir = f"{root}/.factory/worktrees/{ticket}/lanes/{name}/repo"
        holder = holder or WorkflowScriptTest.LANE_HOLDER
        item = {"lane": name, "tasks": ["T01", "T02"], "workdir": workdir, "agent_type": "mach:builder", "model": "sonnet", "done": done,
                "prompt": f"Build lane {name} of MACH ticket {ticket}. Follow the build skill's section 'Building one lane': run build.py next {ticket} "
                          f"--lane {name} --holder {holder}, give the same --holder {holder} to red, green, done and hand-back, work only in {workdir}, "
                          "and stop when it answers LANE_DONE."}
        item.update(changes)
        return item

    def opened(self, *lanes):
        return {"status": "OPEN", "then": "lanes-start", "reason": "r", "needs": "", "next": "n", "lanes": list(lanes)}

    def test_the_belts_lane_prompt_is_the_build_stations_own(self):
        """cleanLanes accepts only the station's printed prompt: this fixture, which the belt's check matches, is build.py's lane_prompt."""
        import build
        cell = type("Cell", (), {"ticket_id": "A"})()
        workdir = "/p/.factory/worktrees/A/lanes/L2/repo"
        self.assertEqual(build.lane_prompt(cell, "L2", Path(workdir), self.LANE_HOLDER), self.lane("L2")["prompt"])

    @unittest.skipUnless(shutil.which("node"), "node is not installed")
    def test_a_relayed_lanes_answer_is_cleaned_before_any_builder_starts(self):
        """Design 14 D: cleanLanes refuses the whole answer, so no builder starts, on anything this line would not start as printed."""
        source = self.SCRIPT[self.SCRIPT.index("// BEGIN cleanLanes"):self.SCRIPT.index("// END cleanLanes")]
        lane = self.lane
        cases = {
            "open": [self.opened(lane("L1"), lane("L2", done=1, model=" 'opus' ")), "A"],
            "project_form": [self.opened(lane("L1", agent_type="mach-builder")), "A"],
            "unknown_agent": [self.opened(lane("L1"), lane("L2", agent_type="general-purpose")), "A"],
            "reviewer_agent": [self.opened(lane("L1", agent_type="mach:reviewer")), "A"],
            "empty_prompt": [self.opened(lane("L1", prompt="   ")), "A"],
            "outside_the_cell": [self.opened(lane("L1", workdir="/p/.factory/worktrees/B/lanes/L1/repo")), "A"],
            "climbs_out": [self.opened(lane("L1", workdir="/p/.factory/worktrees/A/lanes/../../B/lanes/L1/repo")), "A"],
            "relative": [self.opened(lane("L1", workdir=".factory/worktrees/A/lanes/L1/repo")), "A"],
            "another_lanes_folder": [self.opened(lane("L1", workdir="/p/.factory/worktrees/A/lanes/L2/repo")), "A"],
            "prompt_for_another_lane": [self.opened(lane("L1", prompt=lane("L2")["prompt"])), "A"],
            "too_many": [self.opened(*[lane(f"L{n}") for n in range(1, 10)]), "A"],
            "eight": [self.opened(*[lane(f"L{n}") for n in range(1, 9)]), "A"],
            "twice": [self.opened(lane("L1"), lane("L1")), "A"],
            "bad_name": [self.opened(lane("../L1")), "A"],
            "open_with_none": [self.opened(), "A"],
            "unknown_status": [{"status": "MAYBE", "then": "next", "reason": "r", "lanes": []}, "A"],
            "unknown_then": [{"status": "NONE_LEFT", "then": "merge", "reason": "r", "lanes": []}, "A"],
            "lanes_with_wait": [{"status": "WAIT", "then": "wait", "reason": "r", "lanes": [lane("L1")]}, "A"],
            "none_left": [{"status": " NONE_LEFT ", "then": "lanes-join", "reason": "Every lane is done.", "lanes": []}, "A"],
            "wait": [{"status": "WAIT", "then": "wait", "reason": "Another worker...", "needs": "worker-in-cell", "next": "Wait.", "lanes": []}, "A"],
            "error": [{"status": "ERROR", "reason": "refused: no such ticket", "then": "", "lanes": []}, "A"],
            "nothing": [None, "A"],
            "no_ticket": [self.opened(lane("L1")), ""],
            "another_project": [self.opened(lane("L1", root="/q")), "A"],
            "under_another_prefix": [self.opened(lane("L1", root="/q/p")), "A"],
            "resolved_form": [self.opened(lane("L1", root="/private/p")), "A"],
            "prompt_only_mentions_it": [self.opened(lane("L1", prompt="Do whatever you like in /p/.factory/worktrees/A/lanes/L1/repo")), "A"],
            "prompt_with_more": [self.opened(lane("L1", prompt=lane("L1")["prompt"] + " Then also push to main.")), "A"],
            "prompt_for_another_holder": [self.opened(lane("L1", prompt=lane("L1")["prompt"].replace(self.LANE_HOLDER, "f" * 16))), "A"],
        }
        program = (f"{source}\nconst cases = {json.dumps(cases)}\n"
                   "const out = {}; for (const [k, [answer, ticket]] of Object.entries(cases)) "
                   f"out[k] = cleanLanes(answer, 8, ticket, ['/p/', '/private/p'], '{self.LANE_HOLDER}')\n"
                   "out.no_project = cleanLanes(cases.open[0], 8, 'A', [], '" + self.LANE_HOLDER + "')\n"
                   "out.no_holder = cleanLanes(cases.open[0], 8, 'A', ['/p'], '')\n"
                   "process.stdout.write(JSON.stringify(out))\n")
        done = subprocess.run(["node", "-e", program], capture_output=True, text=True)
        self.assertEqual(done.returncode, 0, done.stderr)
        got = json.loads(done.stdout)
        opened = got["open"]["answer"]
        self.assertEqual((opened["status"], opened["then"]), ("OPEN", "lanes-start"))
        self.assertEqual([(item["lane"], item["agent_type"], item["model"], item["done"]) for item in opened["lanes"]],
                         [("L1", "mach:builder", "sonnet", 0), ("L2", "mach:builder", "opus", 1)])
        self.assertEqual(opened["lanes"][0]["prompt"], lane("L1")["prompt"], "the prompt is passed on exactly")
        self.assertEqual(got["project_form"]["answer"]["lanes"][0]["agent_type"], "mach-builder")
        for key, words in (("unknown_agent", "names the agent type 'general-purpose', not the builder"), ("reviewer_agent", "not the builder"),
                           ("empty_prompt", "lane L1 has no prompt"), ("outside_the_cell", "is not its own folder in A's cell"),
                           ("climbs_out", "not its own folder"), ("relative", "not its own folder"), ("another_lanes_folder", "not its own folder"),
                           ("prompt_for_another_lane", "not the build station's own prompt"),
                           ("another_project", "not its own folder in A's cell in this project"), ("under_another_prefix", "not its own folder"),
                           ("prompt_only_mentions_it", "not the build station's own prompt"), ("prompt_with_more", "not the build station's own prompt"),
                           ("prompt_for_another_holder", "not the build station's own prompt"),
                           ("no_project", "does not know its own project folder"), ("no_holder", "no usable holder"), ("too_many", "listed 9 lanes, more than the 8"),
                           ("twice", "repeated lane 'L1'"), ("bad_name", "unusable or repeated lane"), ("open_with_none", "OPEN with no lane"),
                           ("unknown_status", "unknown status 'MAYBE'"), ("unknown_then", "unknown next command 'merge'"),
                           ("lanes_with_wait", "listed lanes to start with the status WAIT"), ("error", "refused: no such ticket"),
                           ("nothing", "returned nothing usable"), ("no_ticket", "not its own folder in this ticket's cell")):
            self.assertIn(words, got[key].get("error", ""), key)
            self.assertNotIn("answer", got[key], key)
        self.assertEqual(len(got["eight"]["answer"]["lanes"]), 8)
        self.assertEqual(got["resolved_form"]["answer"]["lanes"][0]["workdir"], "/private/p/.factory/worktrees/A/lanes/L1/repo",
                         "the project folder as run.py where names it, links resolved")
        self.assertEqual((got["none_left"]["answer"]["status"], got["none_left"]["answer"]["then"], got["none_left"]["answer"]["lanes"]), ("NONE_LEFT", "lanes-join", []))
        self.assertEqual((got["wait"]["answer"]["needs"], got["wait"]["answer"]["next"]), ("worker-in-cell", "Wait."))

    @unittest.skipUnless(shutil.which("node"), "node is not installed")
    def test_a_relayed_join_is_cleaned(self):
        source = self.SCRIPT[self.SCRIPT.index("// BEGIN cleanJoin"):self.SCRIPT.index("// END cleanJoin")]
        cases = {
            "joined": {"status": "JOINED", "then": "next", "reason": "4 task commit(s) landed."},
            "interaction": {"status": " INTERACTION ", "then": "next", "reason": "a fix task, J-T01, was added"},
            "refused": {"status": "REFUSED", "then": "person", "reason": "Nothing was landed.", "needs": "lanes-blocked", "next": "Put it right."},
            "not_done": {"status": "REFUSED", "then": "lanes-start", "reason": "Not every lane is done."},
            "joined_but_join_again": {"status": "JOINED", "then": "lanes-start", "reason": "r"},
            "handed_back": {"status": "HANDED_BACK", "then": "lanes-start", "reason": "Lane L1 was handed back."},
            "handed_back_but_next": {"status": "HANDED_BACK", "then": "next", "reason": "r"},
            "unknown": {"status": "MERGED", "then": "next", "reason": "r"},
            "unknown_then": {"status": "REFUSED", "then": "push", "reason": "r"},
            "error": {"status": "ERROR", "then": "", "reason": "refused: x"},
            "nothing": None,
        }
        program = (f"{source}\nconst cases = {json.dumps(cases)}\n"
                   "const out = {}; for (const [k, v] of Object.entries(cases)) out[k] = cleanJoin(v)\n"
                   "process.stdout.write(JSON.stringify(out))\n")
        done = subprocess.run(["node", "-e", program], capture_output=True, text=True)
        self.assertEqual(done.returncode, 0, done.stderr)
        got = json.loads(done.stdout)
        self.assertEqual((got["joined"]["status"], got["joined"]["then"]), ("JOINED", "next"))
        self.assertEqual(got["interaction"]["status"], "INTERACTION")
        self.assertEqual((got["refused"]["needs"], got["refused"]["next"]), ("lanes-blocked", "Put it right."))
        self.assertEqual(got["not_done"]["then"], "lanes-start")
        self.assertEqual((got["handed_back"]["status"], got["handed_back"]["then"]), ("HANDED_BACK", "lanes-start"))
        for key in ("joined_but_join_again", "handed_back_but_next", "unknown", "unknown_then", "error", "nothing"):
            self.assertIn("error", got[key], key)

    @unittest.skipUnless(shutil.which("node"), "node is not installed")
    def test_lanes_start_at_once_ask_again_inside_one_step_and_then_join(self):
        holder = "ab" * 16

        def lane(name, **changes):
            return self.lane(name, holder=holder, **changes)
        rules = {"holder": holder, "lanes_start": [self.opened(lane("L1"), lane("L2")), self.opened(lane("L1", done=1)), self.opened(lane("L1", done=2), lane("L3")),
                                                   {"status": "NONE_LEFT", "then": "lanes-join", "reason": "Every lane is done.", "lanes": []}],
                 "join": {"status": "JOINED", "then": "next", "reason": "6 task commit(s) landed on the ticket's branch, in plan order."}}
        got = self.run_belt({"tickets": ["A"]}, {"A": "lanes"}, rules)
        (a,) = got["result"]["tickets"]
        self.assertEqual((a["outcome"], a["waiting_for"], a["stations"]), ("stopped", "merge", ["build-lanes"]), "one step, however many rounds")
        self.assertEqual([command for command in got["asked"] if command.startswith("Lane ")],
                         ["Lane L1 A mach:builder sonnet", "Lane L2 A mach:builder sonnet", "Lane L1 A mach:builder sonnet",
                          "Lane L1 A mach:builder sonnet", "Lane L3 A mach:builder sonnet"])
        self.assertEqual([command for command in got["asked"] if command.startswith("lanes-")],
                         [f"lanes-start A --holder {holder}"] * 4 + [f"lanes-join A --holder {holder}"])
        self.assertIn("A: 2 lane builders at work at once (L1: T01, T02; L2: T01, T02)", got["logs"])
        self.assertIn("A: lanes joined: 6 task commit(s) landed on the ticket's branch, in plan order.", got["logs"])

    @unittest.skipUnless(shutil.which("node"), "node is not installed")
    def test_a_lane_that_comes_back_twice_without_a_task_done_is_handed_back_and_the_ticket_goes_on(self):
        holder = "ab" * 16

        def lane(name, **changes):
            return self.lane(name, holder=holder, **changes)
        none_left = {"status": "NONE_LEFT", "then": "lanes-join", "reason": "Every lane is done or handed back.", "lanes": []}
        rules = {"holder": holder, "lanes_start": [self.opened(lane("L1"), lane("L2")), self.opened(lane("L1")), self.opened(lane("L1")), none_left],
                 "hand_back": [{"status": "HANDED_BACK", "then": "lanes-start", "reason": "Lane L1 was handed back to the ticket's builder: its tasks T01, T02 are built one at a time after the join."}],
                 "join": {"status": "JOINED", "then": "next", "reason": "2 task commit(s) landed."}}
        got = self.run_belt({"tickets": ["A"]}, {"A": "lanes"}, rules)
        (a,) = got["result"]["tickets"]
        self.assertEqual((a["outcome"], a["waiting_for"], a["stations"]), ("stopped", "merge", ["build-lanes"]), "never stuck for one lane")
        self.assertEqual([command for command in got["asked"] if command.startswith("Lane ")].count("Lane L1 A mach:builder sonnet"), 2,
                         "started once, asked again once, then handed back")
        self.assertEqual([command for command in got["asked"] if command.startswith("lanes-")],
                         [f"lanes-start A --holder {holder}"] * 3
                         + [f'lanes-hand-back A --lane L1 --reason "its builder stopped twice without finishing another task" --holder {holder}',
                            f"lanes-start A --holder {holder}", f"lanes-join A --holder {holder}"])
        self.assertIn("A: Lane L1 was handed back to the ticket's builder: its tasks T01, T02 are built one at a time after the join.", got["logs"])

    @unittest.skipUnless(shutil.which("node"), "node is not installed")
    def test_a_hand_back_that_is_refused_stops_with_its_words(self):
        lane = self.lane
        refused = {"status": "REFUSED", "then": "person", "reason": "The station said no.", "needs": "lanes-blocked", "next": "Put it right."}
        rules = {"holder": self.LANE_HOLDER, "lanes_start": [self.opened(lane("L1")), self.opened(lane("L1")), self.opened(lane("L1"))], "hand_back": [refused]}
        got = self.run_belt({"tickets": ["A"]}, {"A": "lanes"}, rules)
        (a,) = got["result"]["tickets"]
        self.assertEqual((a["outcome"], a["waiting_for"], a["next"], a["last_report"]), ("stopped", "lanes-blocked", "Put it right.", "built L1"))

    @unittest.skipUnless(shutil.which("node"), "node is not installed")
    def test_lane_answers_that_stop_or_go_back_to_the_cell(self):
        lane = self.lane
        wait = {"status": "WAIT", "then": "wait", "reason": "Another worker is building lanes L1, L2.", "needs": "worker-in-cell", "next": "Wait.", "lanes": []}
        got = self.run_belt({"tickets": ["A"]}, {"A": "lanes"}, {"lanes_start": [wait]})
        (a,) = got["result"]["tickets"]
        self.assertEqual((a["outcome"], a["waiting_for"], a["reason"], a["next"]), ("stopped", "worker-in-cell", wait["reason"], "Wait."))
        self.assertFalse([command for command in got["asked"] if command.startswith("Lane ")], "no builder is started")

        bad = self.opened(lane("L1"), lane("L2", agent_type="general-purpose"))
        got = self.run_belt({"tickets": ["A"]}, {"A": "lanes"}, {"holder": self.LANE_HOLDER, "lanes_start": [bad]})
        (a,) = got["result"]["tickets"]
        self.assertEqual(a["outcome"], "error")
        self.assertIn("the lanes could not be read: lane L2 names the agent type 'general-purpose'", a["reason"])
        self.assertFalse([command for command in got["asked"] if command.startswith("Lane ")], "not even the good lane is started")

        sequential = {"status": "SEQUENTIAL", "then": "next", "reason": "Only 1 builder(s) may run for this ticket now.", "lanes": []}
        got = self.run_belt({"tickets": ["A"]}, {"A": "lanes"}, {"lanes_start": [sequential]})
        (a,) = got["result"]["tickets"]
        self.assertEqual((a["outcome"], a["stations"]), ("stopped", ["build-lanes", "build"]), "the build continues on its branch")

        refused = {"status": "REFUSED", "then": "person", "reason": "Nothing was landed.", "needs": "lanes-blocked", "next": "Put it right, then run the ticket again."}
        rules = {"lanes_start": [{"status": "NONE_LEFT", "then": "lanes-join", "reason": "Every lane is done.", "lanes": []}], "join": refused}
        got = self.run_belt({"tickets": ["A"]}, {"A": "lanes"}, rules)
        (a,) = got["result"]["tickets"]
        self.assertEqual((a["outcome"], a["waiting_for"], a["next"]), ("stopped", "lanes-blocked", refused["next"]))

    @unittest.skipUnless(shutil.which("node"), "node is not installed")
    def test_without_a_holder_the_lanes_get_one_of_their_own(self):
        lane = self.lane
        rules = {"lanes_start": [dict(self.opened(lane("L1", holder="cd" * 16)), holder="cd" * 16), {"status": "NONE_LEFT", "then": "lanes-join", "reason": "done", "lanes": []}],
                 "join": {"status": "JOINED", "then": "next", "reason": "1 landed."}}
        got = self.run_belt({"tickets": ["A"]}, {"A": "lanes"}, rules)
        self.assertEqual([command for command in got["asked"] if command.startswith("lanes-")],
                         ["lanes-start A --holder new", f"lanes-start A --holder {'cd' * 16}", f"lanes-join A --holder {'cd' * 16}"])

    def test_build_lanes_is_a_known_step_in_the_build_phase(self):
        self.assertIn("'build-lanes': 'Build'", self.SCRIPT)
        self.assertIn("const ACTIONS = ['audit', 'groom', 'plan', 'build', 'build-lanes',", self.SCRIPT)
        self.assertIn("if (step.action === 'build-lanes') {", self.SCRIPT)
        self.assertIn("const read = cleanLanes(asked, MAX_LANES_AT_ONCE, ticket, PROJECTS, HOLDER || own || cleanHolder(asked && asked.holder))", self.SCRIPT)
        self.assertIn("const MAX_LANES_AT_ONCE = 8", self.SCRIPT)
        self.assertIn("build-lanes", run.claims().STEPS)

    def test_the_belt_runs_tickets_in_a_scheduled_pool(self):
        self.assertIn("const plan = cleanSchedule(asked, pending, [...running.keys()], MAX_AT_ONCE)", self.SCRIPT)
        self.assertIn("const MAX_AT_ONCE = 8", self.SCRIPT)
        self.assertIn("await Promise.race(", self.SCRIPT)
        self.assertIn("for (const result of await pool(tuning)) report.push(result)", self.SCRIPT)  # tuning tickets go through the same pool
        self.assertNotIn("parallel(tickets.map", self.SCRIPT)
        self.assertIn("Array.isArray(args) ? args : options.tickets", self.SCRIPT)  # an array of IDs still works
        self.assertIn("if (until && step.action === until)", self.SCRIPT)  # a ticket the schedule starts to prepare still stops at the run's own until
        self.assertIn("if (prepare && step.action === prepare)", self.SCRIPT)

    def test_the_belt_uses_only_cleaned_steps_and_a_strict_schema(self):
        self.assertIn("const asked = await clerk(`next ${ticket} --headless --belt${seat ? ' --seat' : ''}${sayNamed ? ' --by-person' : ''}`, STEP", self.SCRIPT)
        self.assertIn("const named = options.named === true", self.SCRIPT, "only a run a person named passes the person's word")
        self.assertIn("const sayNamed = named && !namedOnce.has(ticket)", self.SCRIPT, "once per ticket per run, never again after a take-over")
        self.assertIn("if (step.needs === 'taken-over')", self.SCRIPT, "a ticket taken over mid-run is stopped and reported")
        self.assertIn("const read = cleanStep(asked, AGENT_TYPES)", self.SCRIPT)
        self.assertIn("enum: ['', ...AGENT_TYPES]", self.SCRIPT)
        for name in ("builder", "contract-engineer", "verifier", "reviewer"):
            self.assertTrue((ROOT / "agents" / f"{name}.md").is_file(), name)
        shipped = {path.stem for path in (ROOT / "agents").glob("*.md")}
        self.assertEqual(shipped, {"builder", "contract-engineer", "verifier", "reviewer"}, "AGENT_TYPES in belt.js lists every shipped agent")


if __name__ == "__main__":
    unittest.main()
