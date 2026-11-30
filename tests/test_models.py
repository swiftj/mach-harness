"""Tests for model choice on this machine (skills/run/scripts/models.py) and where it is used: each step's model in run.py,
`run.py model-used`, the executor's reading of a run that died because its model was refused, the supervisor's retry on the
next model, and the doctor's models check. No real Claude Code is ever asked: every probe is a stand-in function or a fake
program on PATH, and no Factory, supervisor or `claude -p` is started."""
import importlib.util
import json
import os
import subprocess
import sys
import tempfile
import types
import unittest
from datetime import timedelta
from pathlib import Path
from unittest import mock

ROOT = Path(__file__).resolve().parents[1]
SCRIPTS = ROOT / "skills" / "run" / "scripts"
sys.path.insert(0, str(SCRIPTS))
import models  # noqa: E402
import doctor  # noqa: E402
import executor  # noqa: E402
import supervisor  # noqa: E402

_spec = importlib.util.spec_from_file_location("mach_run_for_models_test", SCRIPTS / "run.py")
run = importlib.util.module_from_spec(_spec)
_spec.loader.exec_module(run)


class Project(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name).resolve()
        (self.root / ".factory").mkdir()
        (self.root / ".factory" / "config.json").write_text(json.dumps({"models": dict(models.DEFAULTS)}))


class LadderTest(Project):
    def test_the_tiers_and_defaults_come_from_one_place(self):
        self.assertEqual(models.TIERS, ("planning", "contracts", "build", "utility"))
        self.assertEqual(models.DEFAULTS["planning"], "fable")
        self.assertEqual(models.LADDER, ("fable", "opus", "sonnet", "haiku"))
        source = (SCRIPTS / "run.py").read_text(encoding="utf-8")
        self.assertNotIn('"planning": "fable"', source, "run.py reads the defaults from models.py")

    def test_family_and_step_down(self):
        self.assertEqual(models.family("claude-fable-5"), "fable")
        self.assertEqual(models.family("Opus"), "opus")
        self.assertIsNone(models.family("my-own-model"))
        self.assertEqual(models.step_down("fable", []), "opus")
        self.assertEqual(models.step_down("fable", ["opus"]), "sonnet")
        self.assertEqual(models.step_down("haiku", []), "sonnet", "nothing below: the nearest above")
        self.assertIsNone(models.step_down("fable", ["opus", "sonnet", "haiku"]))
        self.assertEqual(models.step_down("fable", [], known_good=["haiku"]), "haiku")

    def test_classify_tells_a_refused_model_from_any_other_error(self):
        self.assertEqual(models.classify('API Error: 429 {"type":"error","error":{"type":"rate_limit_error"}}')[0], "limit")
        self.assertEqual(models.classify("Your credit balance is too low")[0], "limit")
        self.assertEqual(models.classify('{"type":"not_found_error","message":"model: claude-fable-5"}')[0], "not-found")
        self.assertEqual(models.classify("API Error: 529 Overloaded")[0], "overloaded")
        self.assertIsNone(models.classify("Error: tests failed"))
        self.assertEqual(models.named_in("model: claude-fable-5 not found"), "fable")
        self.assertIsNone(models.named_in("429 too many requests"))

    def test_a_remembered_refusal_moves_the_tier_until_it_expires(self):
        self.assertEqual(models.effective(self.root, "fable"), ("fable", None))
        entry = models.remember(self.root, "fable", "limit", models.WHY["limit"], "a test")
        used, change = models.effective(self.root, "fable")
        self.assertEqual(used, "opus")
        self.assertEqual(change["asked"], "fable")
        later = models.parse(entry["until"]) + timedelta(seconds=1)
        self.assertEqual(models.effective(self.root, "fable", moment=later), ("fable", None), "after its time it is asked again")
        self.assertIn("planning runs on opus instead of fable", models.summary(self.root, {"models": models.DEFAULTS}))
        self.assertIsNone(models.summary(self.root, {"models": {**models.DEFAULTS, "planning": "opus"}}))

    def test_when_nothing_better_is_known_the_set_model_is_asked(self):
        data = models.load(self.root)
        for name in models.LADDER:
            models.remember(self.root, name, "limit", "x", "a test", data=data)
        models.save(self.root, data)
        self.assertEqual(models.effective(self.root, "fable"), ("fable", None))

    def test_probe_reads_the_answer_and_never_guesses(self):
        def runner(answer, code=0, err=""):
            return lambda *a, **k: types.SimpleNamespace(returncode=code, stdout=answer, stderr=err)

        ok = json.dumps({"type": "result", "is_error": False, "result": "OK"})
        self.assertEqual(models.probe("claude", "opus", self.root, runner=runner(ok)), {"usable": True})
        refused = json.dumps({"type": "result", "is_error": True, "result": "API Error: 429 credit balance too low"})
        self.assertEqual(models.probe("claude", "fable", self.root, runner=runner(refused, 1))["code"], "limit")
        self.assertIsNone(models.probe("claude", "fable", self.root, runner=runner("", 1, "Invalid API key, please run /login"))["usable"])

        def slow(*a, **k):
            raise subprocess.TimeoutExpired("claude", 60)
        self.assertIsNone(models.probe("claude", "fable", self.root, runner=slow)["usable"])
        self.assertEqual(models.probe_command("claude", "fable")[:5], ["claude", "-p", models.PROBE_PROMPT, "--model", "fable"])


class StepModelTest(Project):
    def test_a_step_names_the_substitute_and_what_was_asked(self):
        project = run.Project(self.root)
        self.assertEqual(run.step("T-1", None, "groom", "r", model=project.model("planning"))["model"], "fable")
        self.assertNotIn("model_asked", run.step("T-1", None, "groom", "r", model=project.model("planning")))
        models.remember(self.root, "fable", "limit", models.WHY["limit"], "a test")
        shown = run.step("T-1", None, "groom", "r", model=project.model("planning"))
        self.assertEqual((shown["model"], shown["model_asked"], shown["model_tier"]), ("opus", "fable", "planning"))
        self.assertIs(type(shown["model"]), str)
        self.assertEqual(json.loads(json.dumps(shown))["model_why"], models.WHY["limit"])
        self.assertEqual(str(project.seat_model("fable")), "opus")

    def test_model_used_records_the_change_and_status_shows_it(self):
        done = subprocess.run([sys.executable, str(SCRIPTS / "run.py"), "--project", str(self.root), "model-used", "--asked", "fable",
                               "--used", "opus", "--why", "API Error: 429 rate_limit_error", "--tier", "planning", "--ticket", "T-1"],
                              capture_output=True, text=True, env={**os.environ, "MACH_EXECUTION_ID": ""})
        self.assertEqual(done.returncode, 0, done.stderr)
        said = json.loads(done.stdout)
        self.assertIn("opus ran instead of fable, because this account's credits or usage limit for it ran out", said["said"])
        data = models.load(self.root)
        self.assertEqual(data["changes"][-1]["where"], "a conversation, ticket T-1")
        self.assertNotIn("rate_limit_error", json.dumps(data), "only the reason is kept, never the words")
        self.assertEqual(models.effective(self.root, "fable")[0], "opus")
        digest = run.status_digest(run.Project(self.root), [])
        self.assertIn("planning runs on opus instead of fable", digest["models"])

    def test_model_used_refuses_what_is_not_a_change(self):
        done = subprocess.run([sys.executable, str(SCRIPTS / "run.py"), "--project", str(self.root), "model-used", "--asked", "opus",
                               "--used", "opus", "--why", "x"], capture_output=True, text=True)
        self.assertEqual(done.returncode, 1)
        self.assertIn("the same model", done.stderr)
        self.assertFalse((self.root / models.STATE).exists())


class ExecutorRefusalTest(Project):
    def execution(self, events, result=None, stderr=""):
        home = executor.folder(self.root, "x000000000001")
        home.mkdir(parents=True)
        (home / "started.json").write_text(json.dumps({"wrapper_pid": 1, "started_at": "2026-11-30T00:00:00Z"}))
        (home / "result.json").write_text(json.dumps(result or {"ended": "exited", "exit_code": 1, "ended_at": "2026-11-30T00:01:00Z"}))
        (home / "stream.jsonl").write_text("".join(json.dumps(event) + "\n" for event in events))
        (home / "stderr.log").write_text(stderr)
        return executor.outcome(self.root, "x000000000001")

    def test_a_run_that_died_on_a_429_says_so(self):
        found = self.execution([
            {"type": "assistant", "message": {"content": [{"type": "text", "text": "API Error: 429 {\"error\":{\"type\":\"rate_limit_error\"}}"}]}},
            {"type": "result", "is_error": True, "subtype": "success", "result": "API Error: 429"}])
        self.assertEqual(found["model_refused"]["code"], "limit")
        self.assertIsNone(found["model_refused"]["model"])

    def test_the_model_named_in_the_error_is_kept(self):
        found = self.execution([{"type": "result", "is_error": True, "result": "API Error: 404 not_found_error model: claude-fable-5"}])
        self.assertEqual((found["model_refused"]["code"], found["model_refused"]["model"]), ("not-found", "fable"))

    def test_other_failures_and_a_clean_run_are_not_a_refused_model(self):
        self.assertIsNone(self.execution([{"type": "result", "is_error": True, "result": "The tests failed."}])["model_refused"])

    def test_tool_output_is_not_read_for_it(self):
        found = self.execution([{"type": "user", "message": {"content": [{"type": "tool_result", "content": "HTTP 429 from the app under test"}]}},
                                {"type": "result", "is_error": False, "result": "{}"}], result={"ended": "exited", "exit_code": 0})
        self.assertIsNone(found["model_refused"])


class SupervisorRetryTest(Project):
    def setUp(self):
        super().setUp()
        self.events = []
        self.me = types.SimpleNamespace(root=self.root, line=types.SimpleNamespace(emit=lambda ledger, kind, **data: self.events.append((kind, data))))

    def refused(self, started_on, named=None):
        record = {"execution_id": "x000000000001", "ticket_id": "T-1", "model_at_start": started_on, "how": "exited", "exit_code": 1, "session_id": "s"}
        facts = {"model_refused": {"code": "limit", "why": models.WHY["limit"], "model": named}, "is_error": True, "subtype": "success"}
        moved = supervisor.Supervisor.model_refused(self.me, {}, record, {"stage": "grooming", "action": "groom"}, facts, {"ticket_id": "T-1"})
        return moved, record

    def test_the_step_runs_again_on_the_next_model_and_it_is_recorded(self):
        moved, record = self.refused("fable")
        self.assertTrue(moved)
        self.assertEqual(record["model_refused"]["asked"], "fable")
        self.assertEqual(record["model_refused"]["next"], "opus")
        self.assertEqual(record["model_refused"]["attributed"], "the model the step started on")
        kind, data = self.events[-1]
        self.assertEqual((kind, data["attempt"], data["model_refused"]["next"]), ("execution.failed", None, "opus"))
        self.assertEqual(run.Project(self.root).model("planning"), "opus")

    def test_a_refusal_of_another_model_counts_as_a_failed_run(self):
        moved, record = self.refused("sonnet", named="fable")
        self.assertFalse(moved, "the step's own model is unchanged, so retrying would repeat it")
        self.assertEqual(record["model_refused"]["attributed"], "named in the error")
        self.assertIsNone(record["model_refused"]["next"])
        self.assertEqual(self.events, [])

    def test_with_nothing_left_to_step_down_to_it_counts(self):
        data = models.load(self.root)
        for name in ("opus", "sonnet", "haiku"):
            models.remember(self.root, name, "limit", "x", "a test", data=data)
        models.save(self.root, data)
        self.assertFalse(self.refused("fable")[0])

    def test_no_model_named_anywhere_records_nothing(self):
        self.assertFalse(self.refused(None)[0])
        self.assertFalse((self.root / models.STATE).exists())


class DoctorModelsTest(Project):
    def setUp(self):
        super().setUp()
        patcher = mock.patch.dict(os.environ, {"MACH_FACTORY_NO_START": "", doctor.MODEL_SKIP_ENV: ""})
        patcher.start()
        self.addCleanup(patcher.stop)
        self.asked = []

    def asker(self, answers):
        def ask(name):
            self.asked.append(name)
            return answers.get(name, {"usable": True})
        return mock.patch.object(doctor, "MODEL_ASKER", ask)

    def test_a_tier_whose_model_cannot_be_used_is_moved_and_said(self):
        with self.asker({"fable": {"usable": False, "code": "limit", "why": models.WHY["limit"]}}):
            found = doctor.check_models(self.root, {"models": models.DEFAULTS}, "ask")[0]
        self.assertEqual(found["status"], "ok")
        self.assertIn("planning now runs on opus instead of fable, because this account's credits or usage limit", found["detail"])
        self.assertIn(".factory/config.json is unchanged", found["detail"])
        self.assertEqual(json.loads((self.root / ".factory" / "config.json").read_text())["models"]["planning"], "fable")
        self.assertEqual(run.Project(self.root).model("planning"), "opus")
        self.assertEqual(models.load(self.root)["changes"][-1]["where"], "the doctor's check")

    def test_when_every_model_answers_nothing_changes(self):
        with self.asker({}):
            found = doctor.check_models(self.root, {"models": models.DEFAULTS}, "ask")[0]
        self.assertEqual(found["status"], "ok")
        self.assertIn("nothing was changed", found["detail"])
        self.assertEqual(models.load(self.root)["unusable"], {})
        self.assertEqual(models.load(self.root)["changes"], [])

    def test_a_model_that_answers_again_is_used_again(self):
        models.remember(self.root, "fable", "limit", "x", "execution x000000000001")
        with self.asker({}):
            doctor.check_models(self.root, {"models": models.DEFAULTS}, "ask")
        self.assertEqual(run.Project(self.root).model("planning"), "fable")

    def test_answers_that_say_nothing_are_not_recorded(self):
        with self.asker({name: {"usable": None, "why": "not signed in"} for name in models.LADDER}):
            found = doctor.check_models(self.root, {}, "ask")[0]
        self.assertEqual(found["status"], "not_checked")
        self.assertFalse((self.root / models.STATE).exists())

    def test_skipped_and_known_are_not_asked(self):
        with self.asker({}):
            self.assertEqual(doctor.check_models(self.root, {}, "skip")[0]["status"], "not_checked")
            self.assertEqual(self.asked, [])
            doctor.check_models(self.root, {}, None)  # not checked yet: asked
            self.assertEqual(len(self.asked), 4)
            doctor.check_models(self.root, {}, None)  # known and fresh: not asked again
            self.assertEqual(len(self.asked), 4)
            with mock.patch.dict(os.environ, {doctor.MODEL_SKIP_ENV: "skip"}):
                self.assertEqual(doctor.check_models(self.root, {}, "ask")[0]["status"], "not_checked")
            self.assertEqual(len(self.asked), 4)

    def test_without_an_install_or_inside_the_test_runner_nothing_is_asked_unless_requested(self):
        with mock.patch.object(doctor, "MODEL_ASKER", None), mock.patch.object(doctor.shutil, "which", lambda name: None):
            found = doctor.check_models(self.root, {}, None)[0]
        self.assertEqual(found["status"], "not_checked")
        self.assertIn("has not been checked on this machine yet", found["detail"])

    def test_the_check_never_fails_the_doctor(self):
        def broken(name):
            raise RuntimeError("boom")
        with mock.patch.object(doctor, "MODEL_ASKER", broken):
            found = doctor.guarded("models", "Models", lambda: doctor.check_models(self.root, {}, "ask"))[0]
        self.assertEqual(found["status"], "not_checked")


class DoctorCiTest(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        base = Path(tmp.name).resolve()
        self.project, self.bin = base / "project", base / "bin"
        self.project.mkdir()
        self.bin.mkdir()
        for tool in ("git", "cat"):
            (self.bin / tool).symlink_to(subprocess.run(["which", tool], capture_output=True, text=True).stdout.strip())
        subprocess.run(["git", "init", "-q"], cwd=self.project, check=True)
        subprocess.run(["git", "remote", "add", "origin", "https://github.com/someone/app.git"], cwd=self.project, check=True)
        patcher = mock.patch.dict(os.environ, {"PATH": str(self.bin)})
        patcher.start()
        self.addCleanup(patcher.stop)

    def fake_gh(self, runs, auth=0):
        (self.bin / "runs.json").write_text(json.dumps(runs))
        gh = self.bin / "gh"
        gh.write_text(f'#!/bin/sh\ncase "$1" in auth) exit {auth} ;; run) cat "{self.bin / "runs.json"}" ;; esac\n')
        gh.chmod(0o755)

    def test_a_failed_latest_run_is_a_warning_with_its_name_and_link(self):
        self.fake_gh([{"workflowName": "CI", "status": "completed", "conclusion": "failure", "url": "https://github.com/someone/app/actions/runs/9",
                       "createdAt": "2026-11-29T10:00:00Z"},
                      {"workflowName": "CI", "status": "completed", "conclusion": "success", "url": "https://github.com/someone/app/actions/runs/8"},
                      {"workflowName": "Lint", "status": "completed", "conclusion": "success", "url": "https://github.com/someone/app/actions/runs/7"}])
        found = doctor.check_ci(self.project, {"merge": {"into": "main"}}, {})[0]
        self.assertEqual(found["status"], "warn")
        self.assertIn("CI (failure, 2026-11-29): https://github.com/someone/app/actions/runs/9", found["detail"])
        self.assertNotIn("Lint", found["detail"])
        self.assertIn("Open the run", found["fix"])

    def test_a_passing_latest_run_is_ok_and_one_still_running_is_not_read(self):
        self.fake_gh([{"workflowName": "CI", "status": "in_progress", "conclusion": ""},
                      {"workflowName": "CI", "status": "completed", "conclusion": "success", "url": "https://github.com/someone/app/actions/runs/8"}])
        self.assertEqual(doctor.check_ci(self.project, {"merge": {"into": "main"}}, {})[0]["status"], "ok")

    def test_without_gh_or_a_sign_in_it_is_not_checked(self):
        self.assertEqual(doctor.check_ci(self.project, {"merge": {"into": "main"}}, {})[0]["status"], "not_checked")
        self.fake_gh([], auth=1)
        self.assertEqual(doctor.check_ci(self.project, {"merge": {"into": "main"}}, {})[0]["status"], "not_checked")

    def test_a_project_not_on_github_has_no_row(self):
        subprocess.run(["git", "remote", "set-url", "origin", "https://example.invalid/app.git"], cwd=self.project, check=True)
        self.assertEqual(doctor.check_ci(self.project, {}, {}), [])


if __name__ == "__main__":
    unittest.main()
