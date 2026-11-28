"""0.29.0: Verify is faster. MACH runs the app, supplies the driver's tools, one small driver per check, a verify kit,
screenshots only for web, the build's suite run reused, a cap on tries per check, less driving, and proof by tests."""

import json
import os
import socket
import sys
import time
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT / "skills" / "verify" / "scripts"))
sys.path.insert(0, str(ROOT / "tests"))
import app_run  # noqa: E402
import verify  # noqa: E402
from test_verify import Base, NOTE, TARGETS, fake_start  # noqa: E402
from test_review import Base as ReviewBase, TICKET  # noqa: E402
from test_build import git  # noqa: E402

FAIL_NOTE = "The spec expects the refusal message; the test asserts nothing about it, so it would pass if the feature did nothing."

# Starts a small web server as a child, and writes both process IDs, so a test can see the whole group was stopped.
WRAPPER = """import os, subprocess, sys
child = subprocess.Popen([sys.executable, "-m", "http.server", sys.argv[2], "--bind", "127.0.0.1"],
                         stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
with open(sys.argv[1], "w") as handle:
    handle.write(f"{os.getpid()} {child.pid}")
print("serving", flush=True)
child.wait()
"""
HUNG = """import os, sys, time
with open(sys.argv[1], "w") as handle:
    handle.write(str(os.getpid()))
time.sleep(120)
"""
HTTP_DRIVER = """import os, sys
import mach_verify as mv
print("argv", sys.argv[1:])
print("env", os.environ.get("MACH_BASE_URL"))
page = mv.http("GET", "/")
mv.expect(page.status == 200, "the app answers")
"""


def free_port():
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        return sock.getsockname()[1]


def gone(pid, wait=5.0):
    """Whether the process has ended (a zombie of ours counts as ended)."""
    end = time.monotonic() + wait
    while time.monotonic() < end:
        try:
            done, _ = os.waitpid(pid, os.WNOHANG)
            if done == pid:
                return True
        except ChildProcessError:
            pass
        try:
            os.kill(pid, 0)
        except ProcessLookupError:
            return True
        except PermissionError:
            return False
        time.sleep(0.1)
    return False


class Steps:
    def set_cell(self, **changes):
        path = self.cellroot / "cell.json"
        path.write_text(json.dumps(dict(json.loads(path.read_text()), **changes)))

    def configure(self, verify_section):
        self.put(self.project, {".factory/config.json": json.dumps({"verify": verify_section})})

    def read_config(self):
        return json.loads((self.project / ".factory/config.json").read_text())

    def driver(self, check, text):
        return self.capture(f"checks/{check}/driver.py", text)

    def results(self):
        return json.loads((self.evidence / "results.json").read_text())

    def outside(self, name):
        """A path outside the cell's checkout, so nothing the test's app writes makes the cell dirty."""
        folder = Path(self.tmp.name).resolve() / "outside"
        folder.mkdir(exist_ok=True)
        return folder / name

    def served_recipe(self, timeout=30):
        port = free_port()
        wrapper = self.outside("wrapper.py")
        wrapper.write_text(WRAPPER)
        pids = self.outside("pids.txt")
        return {"start": f"{sys.executable} {wrapper} {pids} {port}", "ready": {"url": f"http://127.0.0.1:{port}/"}, "timeout": timeout}, pids, port

    def pids(self, path):
        return [int(item) for item in path.read_text().split()]


class AppRunTest(Steps, Base):
    """Item 1: MACH runs the app, passes its address, and always stops it."""

    def setUp(self):
        super().setUp()
        self.built()
        self.set_cell(app_type="api")

    def test_mach_starts_the_app_passes_its_address_and_always_stops_it(self):
        recipe, pids, port = self.served_recipe()
        self.configure({"run": recipe})
        started = self.v_ok("start", "LOCAL-001")
        self.assertIn("MACH starts the app with", started["app"]["said"])
        self.driver("AC-01", HTTP_DRIVER)
        done = self.v_ok("capture", "LOCAL-001", "AC-01")
        self.assertEqual((done["status"], done["checks"][0]["exit_code"]), ("CAPTURED", 0))
        self.assertIn("stopped it", done["app"])
        log = (self.evidence / "checks/AC-01/run.log").read_text()
        self.assertIn(f"argv ['--base-url', 'http://127.0.0.1:{port}']", log)
        self.assertIn(f"env http://127.0.0.1:{port}", log)
        self.assertIn("seen: the app answers", log)
        dump = (self.evidence / "checks/AC-01/01-get.http").read_text()
        self.assertIn("HTTP 200", dump)
        for pid in self.pids(pids):
            self.assertTrue(gone(pid), f"process {pid} was left running")
        # A driver that crashes still leaves nothing running.
        pids.unlink()
        self.driver("AC-02", "raise SystemExit('the driver broke')\n")
        done = self.v_ok("capture", "LOCAL-001", "AC-02")
        self.assertEqual(done["status"], "DRIVER_FAILED")
        for pid in self.pids(pids):
            self.assertTrue(gone(pid), f"process {pid} was left running after a failed driver")
        self.assertEqual(git(self.work, "status", "--porcelain", "--ignored").stdout, "")

    def test_a_hung_start_hits_the_time_limit_and_is_stopped_then_tests_are_the_proof(self):
        hung = self.outside("hung.py")
        hung.write_text(HUNG)
        pidfile = self.outside("hung.txt")
        self.configure({"run": {"start": f"{sys.executable} {hung} {pidfile}", "ready": {"port": free_port()}, "timeout": 2}})
        self.v_ok("start", "LOCAL-001")
        self.driver("AC-01", "print('never runs')\n")
        for attempt in (1, 2):
            began = time.monotonic()
            done = self.v_ok("capture", "LOCAL-001", "AC-01")
            self.assertLess(time.monotonic() - began, 30)
            self.assertEqual((done["status"], done["tries"]), ("APP_NOT_READY", attempt))
            self.assertIn("not ready after 2 seconds, so MACH stopped it", done["problem"])
            self.assertIn("save-run", done["next"])
            self.assertTrue(gone(int(pidfile.read_text())), "the hung app was left running")
        self.assertFalse((self.evidence / "checks/AC-01/run.log").exists())
        done = self.v_ok("capture", "LOCAL-001", "AC-01")
        self.assertEqual(done["status"], "PROVEN_BY_TESTS")
        self.assertIn("MACH proves this ticket by its tests instead", done["said"])
        self.assertEqual(self.cell_json()["verify_proof_fallback"]["head"], self.results()["head"])
        self.assertEqual(self.v_ok("status", "LOCAL-001")["proof"], "tests")
        self.assertTrue((self.evidence / "checks/AC-01/tests.log").is_file())
        # Starting again on the same build keeps the choice: no endless loop.
        started = self.v_ok("start", "LOCAL-001")
        self.assertEqual((started["proof"]["proof"], started["proof"]["said"]), ("tests", self.cell_json()["verify_proof_fallback"]["said"]))
        self.assertNotIn("app", started)

    def test_a_missing_recipe_never_refuses_and_the_recipe_that_works_is_saved(self):
        started = self.v_ok("start", "LOCAL-001")
        self.assertIsNone(started["app"]["recipe"])
        self.assertIn("verify.py save-run LOCAL-001 --start", started["app"]["said"])
        self.driver("AC-01", "import mach_verify as mv\nmv.note('drove it without MACH starting anything')\n")
        done = self.v_ok("capture", "LOCAL-001", "AC-01")
        self.assertEqual(done["status"], "CAPTURED")
        self.assertIn("no usable verify.run", done["app"])
        # Secrets and other machines are never kept.
        token = "ghp_" + "a1B2c3D4e5F6g7H8i9J0k1L2m3N4o5P6q7R8"
        self.assertIn("looks like a secret", self.v_refused("save-run", "LOCAL-001", "--start", "x", "--ready", "8080", "--env", "API_TOKEN=abc"))
        self.assertIn("looks like a secret", self.v_refused("save-run", "LOCAL-001", "--start", "x", "--ready", "8080", "--env", f"HOOK={token}"))
        self.assertIn("localhost only", self.v_refused("save-run", "LOCAL-001", "--start", "x", "--ready", "http://example.com/"))
        recipe, pids, port = self.served_recipe()
        saved = self.v_ok("save-run", "LOCAL-001", "--start", recipe["start"], "--ready", recipe["ready"]["url"], "--env", "APP_ENV=test")
        self.assertEqual(saved["status"], "SAVED")
        self.assertIn("MACH saved how to run this app as verify.run in .factory/config.json", saved["said"])
        kept = self.read_config()["verify"]["run"]
        self.assertEqual((kept["start"], kept["ready"], kept["env"]), (recipe["start"], {"url": recipe["ready"]["url"]}, {"APP_ENV": "test"}))
        for pid in self.pids(pids):
            self.assertTrue(gone(pid))
        # The next capture starts the app from the saved recipe.
        self.driver("AC-02", HTTP_DRIVER)
        self.assertIn("stopped it", self.v_ok("capture", "LOCAL-001", "AC-02")["app"])
        self.assertIn("HTTP 200", (self.evidence / "checks/AC-02/01-get.http").read_text())

    def test_a_mobile_app_that_cannot_run_here_is_proven_by_tests(self):
        self.set_cell(app_type="mobile")
        old = verify.WHICH
        verify.WHICH = lambda name: None
        self.addCleanup(setattr, verify, "WHICH", old)
        launched = self.browser(fake_start())
        started = self.v_ok("start", "LOCAL-001")
        self.assertEqual(started["proof"]["proof"], "tests")
        self.assertIn("This mobile app cannot run here", started["proof"]["said"])
        self.assertEqual((started["required_evidence"], launched.calls), ([], []))
        self.assertNotIn("evidence_mode", started)


class RecipeTest(unittest.TestCase):
    def test_ready_and_the_defaults(self):
        self.assertEqual(app_run.normalise({"start": "npm run dev", "ready": "4173"})["base_url"], "http://127.0.0.1:4173")
        self.assertEqual(app_run.normalise({"start": "x", "ready": "http://localhost:3000/health"})["base_url"], "http://localhost:3000")
        self.assertEqual(app_run.normalise({"start": "x", "ready": "Listening on"})["ready"], {"log": "Listening on"})
        recipe = app_run.normalise({"start": "docker compose up", "ready": {"port": 80}, "stop": "kill the process group"})
        self.assertNotIn("stop", recipe)
        self.assertEqual(recipe["timeout"], app_run.READY_TIMEOUT)
        for bad, said in (({"ready": 1}, "needs 'start'"), ({"start": "x"}, "needs 'ready'"), ({"start": "x", "ready": "http://10.0.0.2/"}, "localhost only")):
            with self.assertRaises(app_run.RecipeError) as caught:
                app_run.normalise(bad)
            self.assertIn(said, str(caught.exception))

    def test_a_ready_line_and_a_start_that_ends_with_an_error(self):
        import tempfile
        with tempfile.TemporaryDirectory() as tmp:
            log = Path(tmp) / "app.log"
            app = app_run.App(app_run.normalise({"start": f"{sys.executable} -c \"print('Listening on 1', flush=True); import time; time.sleep(60)\"",
                                                 "ready": "Listening on", "timeout": 20}), Path(tmp), dict(os.environ), log)
            with app:
                self.assertTrue(app.ready, app.tail())
            self.assertTrue(gone(app.process.pid))
            broken = app_run.App(app_run.normalise({"start": f"{sys.executable} -c \"raise SystemExit(3)\"", "ready": {"port": free_port()}, "timeout": 20}),
                                 Path(tmp), dict(os.environ), log)
            began = time.monotonic()
            with broken:
                self.assertFalse(broken.ready)
            self.assertLess(time.monotonic() - began, 10)
            self.assertIn("stopped (exit code 3) before it was ready", broken.problem)


class HelperAndPerCheckTest(Steps, Base):
    """Items 2 and 3: the helper module writes into the check's own folder; each check is captured and hashed on its own."""

    def setUp(self):
        super().setUp()
        self.built()
        self.v_ok("start", "LOCAL-001")

    def test_the_helper_writes_each_check_into_its_own_folder(self):
        self.driver("AC-01", "import sys\nimport mach_verify as mv\nfrom app.invite import invite\n"
                             "done = mv.run([sys.executable, '-c', 'print(42)'])\n"
                             "mv.expect(done.stdout.strip() == '42', 'the command printed 42')\n"
                             "mv.save('result.json', {'invite': invite('sam@example.com')})\n")
        done = self.v_ok("capture", "LOCAL-001", "AC-01")
        files = done["checks"][0]["files"]
        self.assertTrue(files[0].startswith("checks/AC-01/01-python") and files[0].endswith(".log"), files)
        self.assertEqual(files[1:], ["checks/AC-01/exit-codes.json", "checks/AC-01/observed.txt", "checks/AC-01/result.json", "checks/AC-01/run.log"])
        codes = json.loads((self.evidence / "checks/AC-01/exit-codes.json").read_text())
        self.assertEqual((codes[0]["exit_code"], codes[0]["check"]), (0, "AC-01"))
        self.assertEqual(json.loads((self.evidence / "checks/AC-01/result.json").read_text()), {"invite": "sent"})
        recorded = self.v_ok("record", "LOCAL-001", "AC-01", "--result", "pass", "--note", NOTE)  # the check's folder is its evidence
        self.assertEqual(recorded["status"], "RECORDED")
        evidence = [entry["file"] for entry in self.results()["records"]["AC-01"]["evidence"]]
        self.assertEqual(evidence, sorted(["checks/AC-01/driver.py", *files]))
        self.assertEqual(git(self.work, "status", "--porcelain", "--ignored").stdout, "")

    def test_a_check_captured_again_leaves_the_others_recorded(self):
        for check in ("AC-01", "AC-02", "AC-03"):
            self.driver(check, f"import mach_verify as mv\nmv.note('{check} observed')\n")
        done = self.v_ok("capture", "LOCAL-001", "all")
        self.assertEqual([item["id"] for item in done["checks"]], ["AC-01", "AC-02", "AC-03"])
        for check in TARGETS:
            self.v_ok("record", "LOCAL-001", check, "--result", "pass", "--note", NOTE)
        self.driver("AC-02", "import mach_verify as mv\nmv.note('AC-02 observed again, with the fix')\n")
        again = self.v_ok("capture", "LOCAL-001", "AC-02")
        self.assertIn("was dropped", again["record_dropped"] if "record_dropped" in again else again["checks"][0]["record_dropped"])
        self.assertEqual(self.v_ok("status", "LOCAL-001")["remaining"], ["AC-02"])
        (self.evidence / "checks/AC-03/observed.txt").write_text("edited afterwards\n")
        out = self.v_refused("finish", "LOCAL-001")
        self.assertIn("Not proven yet: AC-02.", out)
        self.assertIn("Evidence for AC-03 changed or disappeared", out)
        self.assertNotIn("Evidence for AC-01", out)
        self.v_ok("record", "LOCAL-001", "AC-02", "--result", "pass", "--note", NOTE)
        self.v_ok("capture", "LOCAL-001", "AC-03")
        self.v_ok("record", "LOCAL-001", "AC-03", "--result", "pass", "--note", NOTE)
        self.assertEqual(self.v_ok("finish", "LOCAL-001")["status"], "PASS")

    def test_capture_asks_for_a_driver_it_cannot_find(self):
        self.assertIn("No driver for AC-01", self.v_refused("capture", "LOCAL-001", "AC-01"))
        self.assertIn("is not something this verification must prove", self.v_refused("capture", "LOCAL-001", "AC-99"))
        self.assertIn("No check has a driver yet", self.v_refused("capture", "LOCAL-001", "all"))


class CapTest(Steps, Base):
    """Item 7: a cap on tries per check; an unproven check goes back like a failed one, and the others carry on."""

    def setUp(self):
        super().setUp()
        self.built()

    def test_a_check_that_keeps_failing_is_marked_unproven_and_the_others_carry_on(self):
        self.v_ok("start", "LOCAL-001")
        self.driver("AC-01", "raise SystemExit(2)\n")
        for attempt in (1, 2):
            done = self.v_ok("capture", "LOCAL-001", "AC-01", "--note", f"try {attempt}: the invite form was not found")
            self.assertEqual((done["status"], done["checks"][0]["failed_tries"]), ("DRIVER_FAILED", attempt))
        done = self.v_ok("capture", "LOCAL-001", "AC-01", "--note", "the page needs a signed-in admin and there is no way in")
        self.assertEqual(done["status"], "UNPROVEN")
        before = (self.evidence / "checks/AC-01/run.log").stat().st_mtime
        done = self.v_ok("capture", "LOCAL-001", "AC-01")
        self.assertEqual(done["status"], "UNPROVEN")  # not run again: never an endless loop
        self.assertEqual((self.evidence / "checks/AC-01/run.log").stat().st_mtime, before)
        self.assertEqual(len(self.results()["tries"]["AC-01"]), 3)
        status = self.v_ok("status", "LOCAL-001")
        self.assertEqual((status["unproven"], status["remaining"][0]), (["AC-01"], "AC-02"))
        for check in TARGETS[1:]:
            self.record(check)
        code, out, _ = self.run_verify("finish", "LOCAL-001")
        done = json.loads(out)
        self.assertEqual((code, done["status"], done["unproven"]), (1, "FAIL_WITH_EVIDENCE", ["AC-01"]))
        findings = (self.evidence / "findings.md").read_text()
        self.assertIn("1. AC-01 (scenario): not proven. The verifier's driver for it failed 3 times", findings)
        self.assertIn("evidence/checks/AC-01/run.log", findings)
        self.assertIn("The verifier's note: the page needs a signed-in admin and there is no way in", findings)
        self.assertIn("## Not proven", findings)
        summary = json.loads((self.evidence / "summary.json").read_text())
        self.assertEqual(summary["unproven_checks"]["AC-01"]["failed_tries"], 3)

    def test_the_cap_is_a_setting(self):
        self.configure({"max_tries": 1})
        self.assertEqual(self.v_ok("start", "LOCAL-001")["max_tries"], 1)
        self.driver("AC-01", "raise SystemExit(1)\n")
        self.assertEqual(self.v_ok("capture", "LOCAL-001", "AC-01")["status"], "UNPROVEN")


class KitTest(Steps, Base):
    """Item 4: shared setup kept beside the project's settings, which every driver can import."""

    def setUp(self):
        super().setUp()
        self.built()

    def test_a_file_added_to_the_kit_is_importable_by_later_drivers(self):
        self.v_ok("start", "LOCAL-001")
        self.capture("kit/seed.py", "def admin():\n    return {'email': 'admin@example.com'}\n")
        added = self.v_ok("kit", "LOCAL-001", "--add", "kit/seed.py", "--as", "seed.py")
        self.assertEqual((added["status"], added["files"]), ("ADDED", ["README.md", "seed.py"]))
        self.assertTrue((self.project / ".factory/verify-kit/seed.py").is_file())
        token = "ghp_" + "a1B2c3D4e5F6g7H8i9J0k1L2m3N4o5P6q7R8"
        self.capture("kit/secret.py", f"TOKEN = '{token}'\n")
        self.assertIn("looks like it holds a secret", self.v_refused("kit", "LOCAL-001", "--add", "kit/secret.py"))
        self.assertIn("not a usable name", self.v_refused("kit", "LOCAL-001", "--add", "kit/seed.py", "--as", "../seed.py"))
        # A later ticket's start lists the kit; its drivers import it.
        started = self.v_ok("start", "LOCAL-001")
        self.assertEqual(started["driver_tools"]["kit"]["files"], ["README.md", "seed.py"])
        self.driver("AC-01", "import seed\nprint('seeded', seed.admin()['email'])\n")
        self.v_ok("capture", "LOCAL-001", "AC-01")
        self.assertIn("seeded admin@example.com", (self.evidence / "checks/AC-01/run.log").read_text())


class LessDrivingTest(Steps, Base):
    """Items 5 and 8: screenshots only for web; tags in the spec say which checks are proven by tests."""

    def setUp(self):
        super().setUp()
        self.built()

    def test_a_recording_only_when_the_project_asks(self):
        self.set_cell(app_type="web")
        started = self.v_ok("start", "LOCAL-001")
        self.assertEqual(started["required_evidence"], ["screenshot (*.png, *.jpg, *.jpeg)"])
        self.configure({"required_evidence": {"web": ["*.png", "*.webm"]}})
        self.assertEqual(self.v_ok("start", "LOCAL-001")["required_evidence"], ["*.png (*.png)", "*.webm (*.webm)"])

    def test_tags_in_the_spec_choose_how_each_check_is_proven(self):
        spec = json.loads((self.cellroot / "spec.json").read_text())
        spec["scenarios"][1]["title"] += " [proof: tests]"
        (self.cellroot / "spec.json").write_text(json.dumps(spec))
        text = (self.cellroot / "spec.md").read_text()
        (self.cellroot / "spec.md").write_text(text + "\n[proof: drive] R2, R3\n")
        started = self.v_ok("start", "LOCAL-001")
        proofs = {item["id"]: item["proof"] for item in started["prove"]}
        self.assertEqual(proofs, {"AC-01": "drive", "AC-02": "tests", "AC-03": "drive", "R1": "tests", "R2": "drive", "R3": "drive", "R4": "tests", "R5": "tests"})
        named = (self.evidence / "checks/AC-02/tests.log").read_text()
        self.assertIn("Proven by the builder's tests: the spec tags it [proof: tests].", named)
        self.assertIn("Tests that name AC-02:", named)
        self.assertIn("tests/test_scenarios.py", named)
        self.assertIn("No test names R1.", (self.evidence / "checks/R1/tests.log").read_text())
        self.assertFalse((self.evidence / "checks/R2").exists())
        self.assertEqual(started["proven_by_tests"]["checks"]["AC-02"], ["tests/test_scenarios.py"])


class SuiteReuseTest(Steps, Base):
    """Item 6: start reuses the build finish's suite run on the same commit, and says so."""

    def setUp(self):
        super().setUp()
        self.built()

    def test_the_build_run_is_reused_on_the_same_commit(self):
        report = json.loads((self.cellroot / "build-report.json").read_text())
        self.assertEqual(report["tests"]["ran_on"], report["head"])
        started = self.v_ok("start", "LOCAL-001")
        self.assertEqual((started["suite"]["passed"], started["suite"]["reused"]["from"]), (True, "build finish"))
        log = (self.evidence / "test-suite.log").read_text()
        self.assertIn("Not run again", log)
        if report["tests"].get("log"):
            self.assertIn("--- the build's output ---", log)

    def test_otherwise_it_runs_as_before(self):
        report = json.loads((self.cellroot / "build-report.json").read_text())
        report["tests"]["ran_on"] = "0" * 40
        (self.cellroot / "build-report.json").write_text(json.dumps(report))
        started = self.v_ok("start", "LOCAL-001")
        self.assertNotIn("reused", started["suite"])
        self.assertNotIn("Not run again", (self.evidence / "test-suite.log").read_text())


class ProofByTestsTest(Steps, ReviewBase):
    """Item 9: verify.proof tests, end to end through review."""

    def v(self, *argv):
        import io
        from contextlib import redirect_stderr, redirect_stdout
        out, err = io.StringIO(), io.StringIO()
        with redirect_stdout(out), redirect_stderr(err):
            code = verify.main(["--project", str(self.project), *argv])
        return code, out.getvalue(), err.getvalue()

    def test_tests_are_the_proof_through_review(self):
        self.built()
        self.set_cell(app_type="web")
        self.config({"verify": {"proof": {"web": "tests"}}})
        old = (verify.BROWSER_LAUNCH, verify.BROWSER_WHICH)
        launched = fake_start()
        verify.BROWSER_LAUNCH, verify.BROWSER_WHICH = launched, lambda name: f"/fake/{name}"
        self.addCleanup(lambda: (setattr(verify, "BROWSER_LAUNCH", old[0]), setattr(verify, "BROWSER_WHICH", old[1])))
        started = self.run_verify("start", TICKET)
        self.assertEqual((started["proof"]["proof"], started["required_evidence"], launched.calls), ("tests", [], []))
        self.assertIn("verify.proof for web is 'tests'", started["proof"]["why"])
        self.assertNotIn("app", started)
        self.assertNotIn("driver_tools", started)
        self.assertTrue(all(item["proof"] == "tests" for item in started["prove"]))
        self.assertIn("Nothing is driven", started["next"])
        self.assertIn("Tests that name AC-01:", (self.evidence / "checks/AC-01/tests.log").read_text())
        self.assertEqual(self.run_verify("capture", TICKET, "AC-01")["status"], "NOT_DRIVEN")
        for target in TARGETS:
            self.run_verify("record", TICKET, target, "--result", "pass", "--note", NOTE)
        done = self.run_verify("finish", TICKET)
        self.assertEqual((done["status"], done["proof"]), ("PASS", "tests"))
        summary = json.loads((self.evidence / "summary.json").read_text())
        self.assertEqual((summary["proof"]["proof"], summary["proof"]["by_tests"], summary["proof"]["driven"]), ("tests", TARGETS, []))
        self.assertEqual(summary["checks"]["AC-01"]["evidence"], ["checks/AC-01/tests.log"])
        self.assertNotIn("evidence_mode", summary)
        self.r_ok("start", TICKET)
        packet = json.loads((self.round / "packet.json").read_text())
        self.assertEqual((packet["proof"]["proof"], packet["proof"]["for_seat"]), ("tests", "product"))
        self.assertIn("Do not reject it for lacking screenshots", packet["proof"]["note"])

    def test_a_weak_test_is_a_failed_check(self):
        self.built()
        self.config({"verify": {"proof": "tests"}})
        self.run_verify("start", TICKET)
        for target in TARGETS:
            failing = target == "R4"
            self.run_verify("record", TICKET, target, "--result", "fail" if failing else "pass", "--note", FAIL_NOTE if failing else NOTE)
        code, out, _ = self.v("finish", TICKET)
        self.assertEqual((code, json.loads(out)["status"]), (1, "FAIL_WITH_EVIDENCE"))
        self.assertIn("R4 (matrix rule): The spec expects the refusal message", (self.evidence / "findings.md").read_text())

    def test_a_driven_packet_says_so(self):
        self.verified()
        self.r_ok("start", TICKET)
        packet = json.loads((self.round / "packet.json").read_text())
        self.assertEqual((packet["proof"]["proof"], packet["proof"]["by_tests"]), ("both", ["R1", "R2", "R3", "R4", "R5"]))


if __name__ == "__main__":
    unittest.main()
