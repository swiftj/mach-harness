"""0.29.0: Verify is faster. MACH runs the app, supplies the driver's tools, one small driver per check, a verify kit,
screenshots only for web, the build's suite run reused, a cap on tries per check, less driving, and proof by tests;
and the fixes after a reviewer ran it on a real app (a pass MACH's own output contradicts never stands, and the rest)."""

import http.server
import io
import json
import os
import socket
import subprocess
import sys
import tempfile
import threading
import time
import unittest
from contextlib import redirect_stderr, redirect_stdout
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT / "skills" / "verify" / "scripts"))
sys.path.insert(0, str(ROOT / "skills" / "build" / "scripts"))
sys.path.insert(0, str(ROOT / "tests"))
import app_run  # noqa: E402
import build  # noqa: E402
import mach_verify  # noqa: E402
import verify  # noqa: E402
from test_verify import Base, NOTE, TARGETS, fake_start  # noqa: E402
from test_review import Base as ReviewBase, TICKET  # noqa: E402
from test_build import git  # noqa: E402

FAIL_NOTE = "The spec expects the refusal message; the test asserts nothing about it, so it would pass if the feature did nothing."
RULES_TEST = ("import unittest\n\n\nclass Rules(unittest.TestCase):\n" +
              "".join(f"    def test_r{n}(self):\n        \"\"\"R{n}\"\"\"\n        self.assertTrue(True)\n\n" for n in range(1, 6)))

# A small web app: a child web server, both process IDs written down, and the MAIL_URL it was started with printed.
WRAPPER = """import os, subprocess, sys
child = subprocess.Popen([sys.executable, "-m", "http.server", sys.argv[2], "--bind", "127.0.0.1"],
                         stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
with open(sys.argv[1], "w") as handle:
    handle.write(f"{os.getpid()} {child.pid}")
print("serving, MAIL_URL=" + str(os.environ.get("MAIL_URL")), flush=True)
child.wait()
"""
HUNG = """import os, sys, time
with open(sys.argv[1], "w") as handle:
    handle.write(str(os.getpid()))
time.sleep(120)
"""
# A background start, as `docker compose up -d` is: it starts a server in its own session and ends at once.
BACKGROUND = """import os, subprocess, sys
child = subprocess.Popen([sys.executable, "-m", "http.server", sys.argv[2], "--bind", "127.0.0.1"],
                         stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, start_new_session=True)
with open(sys.argv[1], "w") as handle:
    handle.write(str(child.pid))
"""
# Its stop command: ends that server and leaves a mark that it ran.
BACKGROUND_STOP = """import os, signal, sys
os.kill(int(open(sys.argv[1]).read()), signal.SIGTERM)
with open(sys.argv[2], "a") as handle:
    handle.write("stopped\\n")
"""
HTTP_DRIVER = """import os, sys
import mach_verify as mv
print("argv", sys.argv[1:])
print("env", os.environ.get("MACH_BASE_URL"))
print("helper", mv.__file__)
page = mv.http("GET", "/")
mv.expect(page.status == 200, "the app answers")
"""


def free_port():
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        return sock.getsockname()[1]


def gone(pid, wait=6.0):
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


class Served:
    """A local web server in this process, for the helper's own tests."""

    def __init__(self, pages):
        pages = dict(pages)

        class Handler(http.server.BaseHTTPRequestHandler):
            def do_GET(self):  # noqa: N802
                answer = pages.get(self.path)
                if answer is None:
                    self.send_response(404)
                    self.end_headers()
                    return
                status, headers, body = answer
                self.send_response(status)
                for key, value in headers.items():
                    self.send_header(key, value)
                self.end_headers()
                self.wfile.write(body.encode())

            def log_message(self, *args):
                pass
        self.server = http.server.HTTPServer(("127.0.0.1", 0), Handler)
        self.url = f"http://127.0.0.1:{self.server.server_address[1]}"
        threading.Thread(target=self.server.serve_forever, daemon=True).start()

    def close(self):
        self.server.shutdown()
        self.server.server_close()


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

    def served_recipe(self, timeout=30, port=None):
        port = port or free_port()
        wrapper = self.outside("wrapper.py")
        wrapper.write_text(WRAPPER)
        pids = self.outside("pids.txt")
        return {"start": f"{sys.executable} {wrapper} {pids} {port}", "ready": {"url": f"http://127.0.0.1:{port}/"}, "timeout": timeout}, pids, port

    def pids(self, path):
        return [int(item) for item in path.read_text().split()]

    def commit_in_work(self, files, message="more"):
        """A commit in the build's checkout, with the build report moved to it, as if the build had finished there."""
        self.put(self.work, files)
        git(self.work, "add", "-A")
        git(self.work, "commit", "-q", "-m", message)
        head = git(self.work, "rev-parse", "HEAD").stdout.strip()
        path = self.cellroot / "build-report.json"
        report = json.loads(path.read_text())
        report["head"] = head
        report["tests"]["ran_on"] = head
        path.write_text(json.dumps(report))
        return head

    def start_text(self):
        out, err = io.StringIO(), io.StringIO()
        with redirect_stdout(out), redirect_stderr(err):
            code = verify.main(["--project", str(self.project), "start", "LOCAL-001"])
        self.assertEqual(code, 0, err.getvalue())
        return out.getvalue()


class AppRunTest(Steps, Base):
    """Item 1 of the first round, and 2, 4, 6, 12 of the second: MACH runs the app, never another program, and always stops it."""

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
        log = (self.evidence / "checks/AC-01/run.log").read_text()
        self.assertIn(f"argv ['--base-url', 'http://127.0.0.1:{port}']", log)
        self.assertIn(f"env http://127.0.0.1:{port}", log)
        self.assertIn(f"helper {verify.HELPER}", log)  # MACH's helper, first on the path
        self.assertIn("HTTP 200", (self.evidence / "checks/AC-01/01-get.http").read_text())
        for pid in self.pids(pids):
            self.assertTrue(gone(pid), f"process {pid} was left running")
        pids.unlink()
        self.driver("AC-02", "raise SystemExit('the driver broke')\n")
        self.assertEqual(self.v_ok("capture", "LOCAL-001", "AC-02")["status"], "DRIVER_FAILED")
        for pid in self.pids(pids):
            self.assertTrue(gone(pid), f"process {pid} was left running after a failed driver")
        self.assertEqual(git(self.work, "status", "--porcelain", "--ignored").stdout, "")

    def test_a_hung_start_hits_the_time_limit_and_the_fallback_lasts_one_run(self):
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
            self.assertTrue(gone(int(pidfile.read_text())), "the hung app was left running")
        done = self.v_ok("capture", "LOCAL-001", "AC-01")
        self.assertEqual(done["status"], "PROVEN_BY_TESTS")
        self.assertIn("MACH proves this verification by the builder's tests instead", done["said"])
        self.assertEqual(self.v_ok("status", "LOCAL-001")["proof"], "tests")
        self.assertNotIn("verify_proof_fallback", self.cell_json())
        # A fresh start tries the app again: the fallback never sticks.
        self.assertEqual(self.v_ok("start", "LOCAL-001")["proof"]["proof"], "drive")

    def test_save_run_guesses_never_count_and_a_working_recipe_overrides_a_fallback(self):
        self.v_ok("start", "LOCAL-001")
        for _ in range(4):
            done = self.v_ok("save-run", "LOCAL-001", "--start", f"{sys.executable} -c \"raise SystemExit(1)\"", "--ready", str(free_port()))
            self.assertEqual(done["status"], "NOT_READY")
            self.assertIn("ended (exit code 1) before the app was ready", done["problem"])
        self.assertEqual((self.results().get("run_tries") or [], self.v_ok("status", "LOCAL-001")["proof"]), ([], "drive"))
        # The recipe in force cannot start the app: after the cap, this run is proven by tests ...
        self.configure({"run": {"start": f"{sys.executable} -c \"raise SystemExit(2)\"", "ready": {"port": free_port()}}})
        self.driver("AC-01", "print('x')\n")
        for _ in range(3):
            done = self.v_ok("capture", "LOCAL-001", "AC-01")
        self.assertEqual(done["status"], "PROVEN_BY_TESTS")
        # ... until a recipe that works is saved: then it drives again at once.
        recipe, _, _ = self.served_recipe()
        saved = self.v_ok("save-run", "LOCAL-001", "--start", recipe["start"], "--ready", recipe["ready"]["url"])
        self.assertIn("drives it again", saved["said"])
        self.assertEqual(self.v_ok("status", "LOCAL-001")["proof"], "drive")

    def test_something_already_on_the_port_is_never_driven(self):
        port = free_port()
        other = subprocess.Popen([sys.executable, "-m", "http.server", str(port), "--bind", "127.0.0.1"], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        self.addCleanup(other.wait)
        self.addCleanup(other.kill)
        end = time.monotonic() + 10
        while time.monotonic() < end and not app_run._port_open(port):
            time.sleep(0.1)
        recipe, pids, _ = self.served_recipe(port=port)
        self.configure({"run": recipe})
        self.v_ok("start", "LOCAL-001")
        self.driver("AC-01", HTTP_DRIVER)
        done = self.v_ok("capture", "LOCAL-001", "AC-01")
        self.assertEqual(done["status"], "APP_NOT_READY")
        self.assertIn(f"already answers, on port {port}", done["problem"])
        self.assertIn("{port}", done["problem"])
        self.assertFalse(pids.exists(), "MACH started the app although the port was taken")
        # With {port} in the recipe, MACH picks a free port and passes it on.
        placeholder = {"start": recipe["start"].replace(str(port), "{port}"), "ready": "http://127.0.0.1:{port}/"}
        self.configure({"run": placeholder})
        self.v_ok("start", "LOCAL-001")
        self.driver("AC-01", HTTP_DRIVER)
        done = self.v_ok("capture", "LOCAL-001", "AC-01")
        self.assertEqual(done["status"], "CAPTURED")
        log = (self.evidence / "checks/AC-01/run.log").read_text()
        self.assertNotIn(f":{port}", log)
        self.assertIn("HTTP 200", (self.evidence / "checks/AC-01/01-get.http").read_text())

    def test_a_check_carries_its_own_overrides_for_its_capture_only(self):
        recipe, _, _ = self.served_recipe()
        self.configure({"run": recipe})
        before = (self.project / ".factory/config.json").read_text()
        self.v_ok("start", "LOCAL-001")
        self.driver("AC-01", HTTP_DRIVER)
        self.driver("AC-03", HTTP_DRIVER)
        self.capture("checks/AC-03/run.json", json.dumps({"env": {"MAIL_URL": "http://127.0.0.1:9/not-responding"}}))
        done = self.v_ok("capture", "LOCAL-001", "AC-01", "AC-03")
        self.assertIn("with AC-03's own overrides", done["app"])
        app_log = (self.evidence / "app-run.log").read_text()
        self.assertIn("MAIL_URL=None", app_log)
        self.assertIn("MAIL_URL=http://127.0.0.1:9/not-responding", app_log)
        self.assertEqual((self.project / ".factory/config.json").read_text(), before)  # never saved
        self.capture("checks/AC-03/run.json", json.dumps({"env": {"MAIL_TOKEN": "x"}}))
        self.assertIn("looks like a secret", self.v_refused("capture", "LOCAL-001", "AC-03"))

    def test_a_driver_s_own_children_are_ended(self):
        self.v_ok("start", "LOCAL-001")
        child = self.outside("child.txt")
        self.driver("AC-01", f"import subprocess, sys\np = subprocess.Popen([sys.executable, '-c', 'import time; time.sleep(60)'])\n"
                             f"open({str(child)!r}, 'w').write(str(p.pid))\nprint('left a child behind')\n")
        self.v_ok("capture", "LOCAL-001", "AC-01", "--no-app")
        self.assertTrue(gone(int(child.read_text())), "the driver's child was left running")
        self.driver("AC-02", f"import subprocess, sys, time\np = subprocess.Popen([sys.executable, '-c', 'import time; time.sleep(60)'])\n"
                             f"open({str(child)!r}, 'w').write(str(p.pid))\ntime.sleep(60)\n")
        done = self.v_ok("capture", "LOCAL-001", "AC-02", "--no-app", "--timeout", "2")
        self.assertEqual(done["checks"][0]["exit_code"], 124)
        self.assertTrue(gone(int(child.read_text())), "the driver's child was left running at the time limit")

    def background(self, stop=True, detached=None, timeout=30, port=None):
        port = port or free_port()
        self._n = getattr(self, "_n", 0) + 1
        start, halt = self.outside("background.py"), self.outside("background_stop.py")
        start.write_text(BACKGROUND)
        halt.write_text(BACKGROUND_STOP)
        pid, mark = self.outside(f"background-{self._n}.pid"), self.outside(f"stopped-{self._n}.txt")

        def end_it():
            if pid.is_file():
                try:
                    os.kill(int(pid.read_text()), 9)
                except OSError:
                    pass
        self.addCleanup(end_it)
        recipe = {"start": f"{sys.executable} {start} {pid} {port}", "ready": f"http://127.0.0.1:{port}/", "timeout": timeout}
        if stop:
            recipe["stop"] = f"{sys.executable} {halt} {pid} {mark}"
        if detached is not None:
            recipe["detached"] = detached
        return recipe, pid, mark

    def test_a_detached_start_is_driven_and_its_stop_command_always_runs(self):
        recipe, pid, mark = self.background(detached=True)
        self.configure({"run": recipe})
        self.v_ok("start", "LOCAL-001")
        self.driver("AC-01", HTTP_DRIVER)
        done = self.v_ok("capture", "LOCAL-001", "AC-01")
        self.assertEqual(done["status"], "CAPTURED")
        self.assertIn("stop command", done["app"])
        self.assertIn("HTTP 200", (self.evidence / "checks/AC-01/01-get.http").read_text())
        self.assertEqual(mark.read_text(), "stopped\n")
        self.assertTrue(gone(int(pid.read_text())), "the background app was left running")
        # A driver that fails: the stop command still runs.
        self.driver("AC-02", "raise SystemExit('the driver broke')\n")
        self.assertEqual(self.v_ok("capture", "LOCAL-001", "AC-02")["status"], "DRIVER_FAILED")
        self.assertEqual(mark.read_text(), "stopped\nstopped\n")
        self.assertTrue(gone(int(pid.read_text())))

    def test_a_detached_start_that_never_gets_ready_is_still_stopped(self):
        recipe, pid, mark = self.background(timeout=2)
        recipe["ready"] = f"http://127.0.0.1:{free_port()}/"  # the app starts, but nothing answers where MACH waits
        self.configure({"run": recipe})
        self.v_ok("start", "LOCAL-001")
        self.driver("AC-01", HTTP_DRIVER)
        done = self.v_ok("capture", "LOCAL-001", "AC-01")
        self.assertEqual(done["status"], "APP_NOT_READY")
        self.assertEqual(mark.read_text(), "stopped\n")
        self.assertTrue(gone(int(pid.read_text())))

    def test_a_detached_start_without_a_stop_command_falls_to_tests_and_says_what_to_add(self):
        recipe, pid, _ = self.background(stop=False, detached=True)
        self.configure({"run": recipe})
        self.v_ok("start", "LOCAL-001")
        self.driver("AC-01", HTTP_DRIVER)
        done = self.v_ok("capture", "LOCAL-001", "AC-01")
        self.assertEqual(done["status"], "PROVEN_BY_TESTS")
        self.assertIn("needs a stop command", done["said"].replace("can stop it only with a stop command", "needs a stop command"))
        self.assertFalse(pid.exists(), "MACH started an app it could not stop")
        self.assertIn("--stop", done["next"])
        # save-run asks for the stop command with the likely one, and keeps nothing until it is given.
        self.v_ok("start", "LOCAL-001")
        compose = self.v_ok("save-run", "LOCAL-001", "--start", "docker compose up -d", "--ready", str(free_port()), "--detached")
        self.assertEqual((compose["status"], compose["likely_stop"]), ("NEEDS_STOP", "docker compose down"))
        inferred = self.background(stop=False)[0]
        answer = self.v_ok("save-run", "LOCAL-001", "--start", inferred["start"], "--ready", inferred["ready"])
        self.assertEqual(answer["status"], "NEEDS_STOP")
        self.assertEqual(self.read_config()["verify"]["run"], recipe, "nothing was saved")
        complete = self.background()[0]
        saved = self.v_ok("save-run", "LOCAL-001", "--start", complete["start"], "--ready", complete["ready"], "--stop", complete["stop"])
        self.assertEqual((saved["status"], saved["recipe"]["detached"]), ("SAVED", True))

    def test_an_app_that_cannot_run_here_is_proven_by_tests(self):
        self.set_cell(app_type="mobile")
        old = verify.WHICH
        verify.WHICH = lambda name: None
        self.addCleanup(setattr, verify, "WHICH", old)
        launched = self.browser(fake_start())
        started = self.v_ok("start", "LOCAL-001")
        self.assertEqual(started["proof"]["proof"], "tests")
        self.assertIn("This mobile app cannot run here", started["proof"]["said"])
        self.assertEqual((started["required_evidence"], launched.calls), ([], []))


class RecipeTest(unittest.TestCase):
    def test_ready_and_the_defaults(self):
        self.assertEqual(app_run.normalise({"start": "npm run dev", "ready": "4173"})["base_url"], "http://127.0.0.1:4173")
        self.assertEqual(app_run.normalise({"start": "x", "ready": "http://localhost:3000/health"})["base_url"], "http://localhost:3000")
        self.assertEqual(app_run.normalise({"start": "x", "ready": "Listening on"})["ready"], {"log": "Listening on"})
        self.assertEqual(app_run.normalise({"start": "x --port {port}", "ready": "{port}"})["ready"], {"port": "{port}"})
        recipe = app_run.normalise({"start": "docker compose up", "ready": {"port": 80}, "stop": "kill the process group"})
        self.assertNotIn("stop", recipe)
        for bad, said in (({"ready": 1}, "needs 'start'"), ({"start": "x"}, "needs 'ready'"), ({"start": "x", "ready": "http://10.0.0.2/"}, "localhost only")):
            with self.assertRaises(app_run.RecipeError) as caught:
                app_run.normalise(bad)
            self.assertIn(said, str(caught.exception))

    def test_a_ready_line_and_a_start_that_ends(self):
        with tempfile.TemporaryDirectory() as tmp:
            log = Path(tmp) / "app.log"
            app = app_run.App(app_run.normalise({"start": f"{sys.executable} -c \"print('Listening on 1', flush=True); import time; time.sleep(60)\"",
                                                 "ready": "Listening on", "timeout": 20}), Path(tmp), dict(os.environ), log)
            with app:
                self.assertTrue(app.ready, app.tail())
            self.assertTrue(gone(app.process.pid))
            # A start that ends well runs the app in the background: never driven without a stop command to stop it.
            ended = app_run.App(app_run.normalise({"start": f"{sys.executable} -c \"print('Listening on 1')\"", "ready": "Listening on", "timeout": 20}),
                                Path(tmp), dict(os.environ), log)
            with ended:
                self.assertFalse(ended.ready)
            self.assertIn("starts in the background", ended.problem)
            # One that ends with an error is a failed start.
            failed = app_run.App(app_run.normalise({"start": f"{sys.executable} -c \"raise SystemExit(4)\"", "ready": "Listening on", "timeout": 20}),
                                 Path(tmp), dict(os.environ), log)
            with failed:
                self.assertFalse(failed.ready)
            self.assertIn("ended (exit code 4) before the app was ready", failed.problem)

    def test_the_likely_stop_command(self):
        self.assertEqual(app_run.likely_stop("docker compose up -d"), "docker compose down")
        self.assertEqual(app_run.likely_stop("docker compose -f dev.yml up -d web"), "docker compose -f dev.yml down")
        self.assertEqual(app_run.likely_stop("docker-compose up -d"), "docker-compose down")
        self.assertEqual(app_run.likely_stop("docker run -d --name shop -p 8080:80 shop"), "docker rm -f shop")
        self.assertIsNone(app_run.likely_stop("npm run dev"))


class HelperTest(Steps, Base):
    """The driver's tools: each check's own folder; localhost only; a way to find what answers without reading the code."""

    def setUp(self):
        super().setUp()
        self.built()
        self.v_ok("start", "LOCAL-001")

    def test_the_helper_writes_each_check_into_its_own_folder(self):
        self.driver("AC-01", "import sys\nimport mach_verify as mv\nfrom app.invite import invite\n"
                             "done = mv.run([sys.executable, '-c', 'print(42)'])\n"
                             "mv.expect(done.stdout.strip() == '42', 'the command printed 42')\n"
                             "mv.save('result.json', {'invite': invite('sam@example.com')})\n")
        files = self.v_ok("capture", "LOCAL-001", "AC-01")["checks"][0]["files"]
        self.assertTrue(files[0].startswith("checks/AC-01/01-python") and files[0].endswith(".log"), files)
        self.assertEqual(files[1:], ["checks/AC-01/exit-codes.json", "checks/AC-01/observed.txt", "checks/AC-01/result.json", "checks/AC-01/run.log"])
        self.v_ok("record", "LOCAL-001", "AC-01", "--result", "pass", "--note", NOTE)
        evidence = [entry["file"] for entry in self.results()["records"]["AC-01"]["evidence"]]
        self.assertEqual(evidence, sorted(["checks/AC-01/driver.py", *files]))

    def test_localhost_only_and_discover(self):
        site = Served({"/": (200, {"Content-Type": "text/html"}, '<a href="/team">Team</a> <a href="/invite">Invite</a> <a href="https://example.com/x">x</a>'),
                       "/team": (200, {}, "team"), "/away": (302, {"Location": "https://example.com/"}, "")})
        self.addCleanup(site.close)
        os.environ["MACH_VERIFY_CHECK_DIR"] = str(self.outside("helper-check"))
        os.environ["MACH_BASE_URL"] = site.url
        self.addCleanup(os.environ.pop, "MACH_VERIFY_CHECK_DIR", None)
        self.addCleanup(os.environ.pop, "MACH_BASE_URL", None)
        with redirect_stdout(io.StringIO()):
            with self.assertRaises(ValueError):
                mach_verify.http("GET", "https://example.com/")
            self.assertEqual(mach_verify.http("GET", "/away").status, 302)  # not followed off this machine
            found = mach_verify.discover()
        self.assertEqual({item["path"]: item["status"] for item in found}, {"/": 200, "/team": 200, "/invite": 404})
        self.assertTrue((self.outside("helper-check") / "discovered.json").is_file())


class RecordTruthTest(Steps, Base):
    """Item 1: a pass MACH's own output contradicts is refused, and finish never passes over one."""

    def setUp(self):
        super().setUp()
        self.built()
        self.v_ok("start", "LOCAL-001")

    def test_a_not_seen_or_a_failed_driver_is_never_a_pass(self):
        self.driver("AC-01", "import mach_verify as mv\nmv.expect(False, 'the Members page shows 4 of 5 seats')\n")
        self.v_ok("capture", "LOCAL-001", "AC-01")
        out = self.v_refused("record", "LOCAL-001", "AC-01", "--result", "pass", "--note", NOTE)
        self.assertIn("noted that the spec was not met: [AC-01] NOT seen: the Members page shows 4 of 5 seats", out)
        self.v_ok("record", "LOCAL-001", "AC-01", "--result", "fail", "--note", FAIL_NOTE)
        self.driver("AC-02", "raise SystemExit(3)\n")
        self.v_ok("capture", "LOCAL-001", "AC-02")
        self.assertIn("ended with exit code 3", self.v_refused("record", "LOCAL-001", "AC-02", "--result", "pass", "--note", NOTE))

    def test_finish_never_passes_over_a_contradicted_pass(self):
        for target in TARGETS:
            self.record(target)
        data = self.results()
        data["unproven"] = {"AC-02": {"tries": 3, "failed_tries": 3, "last_output": "checks/AC-02/run.log", "note": ""}}
        (self.evidence / "results.json").write_text(json.dumps(data))
        out = self.v_refused("finish", "LOCAL-001")
        self.assertIn("AC-02 is recorded as a pass, but MACH's own output says otherwise. AC-02 is marked unproven", out)
        self.assertFalse((self.evidence / "summary.json").exists())


class CapTest(Steps, Base):
    """Item 8: at the cap a broken driver never costs the builder a round."""

    def setUp(self):
        super().setUp()
        self.built()
        self.v_ok("start", "LOCAL-001")

    def crash(self, check, times=3):
        self.driver(check, "raise SystemExit(2)\n")
        for attempt in range(times):
            done = self.v_ok("capture", "LOCAL-001", check, "--note", f"try {attempt + 1}: the form was not found")
        return done

    def test_a_driver_that_crashes_falls_back_to_the_tests_that_name_it(self):
        done = self.crash("AC-01")
        self.assertEqual(done["status"], "PROVEN_BY_TESTS")
        self.assertIn("Tests that name AC-01, with their result in the run:", (self.evidence / "checks/AC-01/tests.log").read_text())
        self.assertEqual(self.v_ok("capture", "LOCAL-001", "AC-01")["status"], "PROVEN_BY_TESTS")  # not run again
        self.assertEqual(len(self.results()["tries"]["AC-01"]), 3)
        self.v_ok("record", "LOCAL-001", "AC-01", "--result", "pass", "--note", NOTE)  # its folder, now with tests.log, is its evidence
        for check in TARGETS[1:]:
            self.record(check)
        done = self.v_ok("finish", "LOCAL-001")
        self.assertEqual((done["status"], list(done["not_driven"])), ("PASS", ["AC-01"]))
        summary = json.loads((self.evidence / "summary.json").read_text())
        self.assertIn("its driver failed 3 times without a verdict", summary["proof"]["not_driven"]["AC-01"])
        self.assertEqual(summary["tries"]["AC-01"], {"tries": 3, "failed": 3})
        self.assertEqual(summary["unproven_checks"], {})

    def test_a_contradiction_seen_at_the_cap_is_a_failure_for_the_builder(self):
        self.driver("AC-02", "import mach_verify as mv\nmv.expect(False, 'Invitation sent')\nraise SystemExit(1)\n")
        for _ in range(3):
            done = self.v_ok("capture", "LOCAL-001", "AC-02")
        self.assertEqual(done["status"], "FAILED")
        record = self.results()["records"]["AC-02"]
        self.assertEqual((record["result"], record["by"]), ("fail", "MACH"))

    def test_nothing_to_prove_it_with_stops_for_a_person_never_a_send_back(self):
        done = self.crash("R1")  # no test names R1
        self.assertEqual(done["status"], "UNPROVEN")
        self.assertIn("marked unproven", self.v_refused("record", "LOCAL-001", "R1", "--result", "pass", "--evidence", self.capture(), "--note", NOTE))
        for check in TARGETS:
            if check != "R1":
                self.record(check)
        code, out, _ = self.run_verify("finish", "LOCAL-001")
        done = json.loads(out)
        self.assertEqual((code, done["status"], done["unproven"]), (1, "NEEDS_PERSON", ["R1"]))
        self.assertIn("carry-on", done["next"])
        self.assertEqual(self.cell_json()["stage"], "blocked")
        summary = json.loads((self.evidence / "summary.json").read_text())
        self.assertEqual(sorted(summary["unproven_checks"]), ["R1"])
        self.assertIn("## Not proven", (self.evidence / "findings.md").read_text())

    def test_the_cap_is_a_setting(self):
        self.configure({"max_tries": 1})
        self.assertEqual(self.v_ok("start", "LOCAL-001")["max_tries"], 1)
        self.assertEqual(self.crash("R2", times=1)["status"], "UNPROVEN")


class PerCheckTest(Steps, Base):
    """Each check is captured and hashed on its own."""

    def setUp(self):
        super().setUp()
        self.built()
        self.v_ok("start", "LOCAL-001")

    def test_a_check_captured_again_leaves_the_others_recorded(self):
        for check in ("AC-01", "AC-02", "AC-03"):
            self.driver(check, f"import mach_verify as mv\nmv.note('{check} observed')\n")
        self.v_ok("capture", "LOCAL-001", "all")
        for check in ("AC-01", "AC-02", "AC-03"):
            self.v_ok("record", "LOCAL-001", check, "--result", "pass", "--note", NOTE)
        for check in TARGETS[3:]:
            self.record(check)
        self.driver("AC-02", "import mach_verify as mv\nmv.note('AC-02 observed again')\n")
        self.assertIn("was dropped", self.v_ok("capture", "LOCAL-001", "AC-02")["checks"][0]["record_dropped"])
        self.assertEqual(self.v_ok("status", "LOCAL-001")["remaining"], ["AC-02"])
        (self.evidence / "checks/AC-03/observed.txt").write_text("edited afterwards\n")
        out = self.v_refused("finish", "LOCAL-001")
        self.assertIn("Not proven yet: AC-02.", out)
        self.assertIn("Evidence for AC-03 changed or disappeared", out)
        self.assertNotIn("Evidence for AC-01", out)


class ShadowAndKitTest(Steps, Base):
    """Items 3 and 4 of the first round, 3 and 7 of the second: the kit, and nothing in the checkout standing in for MACH's tools."""

    def setUp(self):
        super().setUp()
        self.built()

    def test_a_kit_file_is_importable_and_hashed_for_review(self):
        self.v_ok("start", "LOCAL-001")
        self.capture("kit/seed.py", "def admin():\n    return {'email': 'admin@example.com'}\n")
        added = self.v_ok("kit", "LOCAL-001", "--add", "kit/seed.py", "--as", "seed.py")
        self.assertEqual((added["status"], added["files"], len(added["added"]["sha256"])), ("ADDED", ["README.md", "seed.py"], 64))
        token = "ghp_" + "a1B2c3D4e5F6g7H8i9J0k1L2m3N4o5P6q7R8"
        self.capture("kit/secret.py", f"TOKEN = '{token}'\n")
        self.assertIn("looks like it holds a secret", self.v_refused("kit", "LOCAL-001", "--add", "kit/secret.py"))
        self.driver("AC-01", "import seed\nprint('seeded', seed.admin()['email'])\n")
        self.v_ok("capture", "LOCAL-001", "AC-01")
        self.assertIn("seeded admin@example.com", (self.evidence / "checks/AC-01/run.log").read_text())
        # A kit module with the name of a module in the checkout is refused, with the way to rename it.
        self.capture("kit/app.py", "X = 1\n")
        self.v_ok("kit", "LOCAL-001", "--add", "kit/app.py", "--as", "app.py")
        self.assertIn("--rename", self.v_refused("capture", "LOCAL-001", "AC-01"))
        self.v_ok("kit", "LOCAL-001", "--rename", "app.py", "--as", "kit_app.py")
        self.v_ok("capture", "LOCAL-001", "AC-01")

    def test_a_helper_in_the_checkout_is_a_finding_against_the_build(self):
        self.commit_in_work({"mach_verify.py": "print('not MACH')\n"})
        self.v_ok("start", "LOCAL-001")
        self.driver("AC-01", "print('x')\n")
        self.assertIn("finding against the build", self.v_refused("capture", "LOCAL-001", "AC-01"))
        for check in TARGETS:
            self.record(check)
        code, out, _ = self.run_verify("finish", "LOCAL-001")
        self.assertEqual((code, json.loads(out)["status"]), (1, "FAIL_WITH_EVIDENCE"))
        self.assertIn("named mach_verify", (self.evidence / "findings.md").read_text())


class StartOutputTest(Steps, Base):
    """Items 10 and 11: a short plain start, the detail in a file, and the builder's entry points."""

    def setUp(self):
        super().setUp()
        self.built()

    def test_start_is_short_and_names_the_detail_file(self):
        text = self.start_text()
        self.assertLess(len(text.splitlines()), 40, text)
        self.assertIn(str(self.cellroot / "verify-start.json"), text)
        self.assertIn("AC-01        drive  driven: the default for a scenario.", text)
        self.assertIn("Entry points: none from the builder.", text)
        self.assertIn("mv.discover()", text)
        self.assertIn("No verify.run is set", text)
        self.assertTrue(text.rstrip().splitlines()[-1].startswith("Next: "))

    def test_the_builder_s_entry_points_reach_the_verifier(self):
        note = self.outside("draft.md")
        note.write_text("POST /invites with {email}; the Members page is /team. Sign in as admin@example.com (test only).\n")

        class Stub:
            root, work = self.cellroot, self.work
        self.assertEqual(build.keep_entry_points(Stub, note), "entry-points.md")
        self.assertEqual(build.keep_entry_points(Stub, None), "entry-points.md")  # kept when not given again
        text = self.start_text()
        self.assertIn(f"Entry points: {self.cellroot / 'entry-points.md'}", text)
        self.assertIn("POST /invites", json.loads((self.cellroot / "verify-start.json").read_text())["entry_points"]["text"])


class LessDrivingTest(Steps, Base):
    """Items 5 (screenshots for web) and 8 (tags) of the first round; 5 (the template's neighbours) of the second."""

    def setUp(self):
        super().setUp()
        self.built()

    def test_a_recording_only_when_the_project_asks(self):
        self.set_cell(app_type="web")
        self.assertEqual(self.v_ok("start", "LOCAL-001")["required_evidence"], ["screenshot (*.png, *.jpg, *.jpeg)"])
        self.configure({"required_evidence": {"web": ["*.png", "*.webm"]}})
        self.assertEqual(self.v_ok("start", "LOCAL-001")["required_evidence"], ["*.png (*.png)", "*.webm (*.webm)"])

    def test_tags_in_the_spec_choose_how_each_check_is_proven(self):
        spec = json.loads((self.cellroot / "spec.json").read_text())
        spec["scenarios"][1]["title"] += " [proof: tests]"
        (self.cellroot / "spec.json").write_text(json.dumps(spec))
        (self.cellroot / "spec.md").write_text((self.cellroot / "spec.md").read_text() + "\n[proof: tests] R4\n")
        started = self.v_ok("start", "LOCAL-001")
        proofs = {item["id"]: item["proof"] for item in started["prove"]}
        self.assertEqual(proofs, {"AC-01": "drive", "AC-02": "tests", "AC-03": "drive", "R1": "drive", "R2": "drive", "R3": "drive", "R4": "tests", "R5": "drive"})
        named = (self.evidence / "checks/AC-02/tests.log").read_text()
        self.assertIn("not driven: the spec tags it [proof: tests]", named)
        self.assertIn("ok       tests/test_scenarios.py :: test_release", named)
        self.assertIn("No test names R4.", (self.evidence / "checks/R4/tests.log").read_text())
        self.assertIn("No test names R4", self.v_refused("record", "LOCAL-001", "R4", "--result", "pass", "--note", NOTE))
        self.v_ok("record", "LOCAL-001", "AC-02", "--result", "pass", "--note", NOTE)

    def test_the_template_no_longer_drives_neighbours_at_every_risk(self):
        template = json.loads((ROOT / "templates/config.json").read_text())
        self.assertNotIn("neighbours", template["verify"])

        cellroot, project = self.cellroot, self.project

        class Stub:
            info = {"risk": "Medium"}
            root, config = cellroot, {}

            def __init__(self, section):
                self.project = project
                self._section = section

            def tests_only(self):
                return False

            def section(self, name):
                return self._section
        self.assertIn("this change is Medium risk", verify.choose_neighbours(Stub({"neighbours": 2}))["note"])  # the old template's value
        self.assertNotIn("Medium risk", verify.choose_neighbours(Stub({"neighbours": 2, "neighbours_every_risk": True}))["note"])
        self.assertNotIn("Medium risk", verify.choose_neighbours(Stub({"neighbours": 3}))["note"])


class SuiteAndTestsLogTest(Steps, Base):
    """Item 6 of the first round, 9 and 13 of the second: test-suite.log holds real output; tests.log shows each test's result."""

    def setUp(self):
        super().setUp()
        self.built()

    def test_a_reused_run_needs_real_output(self):
        report = json.loads((self.cellroot / "build-report.json").read_text())
        self.assertEqual(report["tests"]["ran_on"], report["head"])
        (self.cellroot / "build-suite.log").unlink(missing_ok=True)
        report["tests"].pop("log", None)
        (self.cellroot / "build-report.json").write_text(json.dumps(report))
        started = self.v_ok("start", "LOCAL-001")
        self.assertNotIn("reused", started["suite"])  # the finish kept no output: the suite is run
        self.assertIn("Ran ", (self.evidence / "test-suite.log").read_text())
        (self.cellroot / "build-suite.log").write_text("$ tests\n\nRan 3 tests in 0.01s\n\nOK\n")
        report["tests"]["log"] = "build-suite.log"
        (self.cellroot / "build-report.json").write_text(json.dumps(report))
        started = self.v_ok("start", "LOCAL-001")
        self.assertEqual(started["suite"]["reused"]["from"], "build finish")
        self.assertIn("--- the build's output ---", (self.evidence / "test-suite.log").read_text())

    def test_each_named_test_with_its_result(self):
        self.commit_in_work({"tests/test_rules.py": RULES_TEST.replace('"""R2"""\n        self.assertTrue(True)', '"""R2"""\n        self.assertEqual(1, 2)')})
        self.configure({"proof": "tests"})
        self.v_ok("start", "LOCAL-001")
        text = (self.evidence / "checks/R2/tests.log").read_text()
        self.assertIn("FAIL     tests/test_rules.py :: test_r2", text)
        self.assertIn("Output of test_r2:", text)
        self.assertIn("AssertionError: 1 != 2", text)
        self.assertIn("ok       tests/test_rules.py :: test_r1", (self.evidence / "checks/R1/tests.log").read_text())
        self.assertIn("did not pass", self.v_refused("record", "LOCAL-001", "R2", "--result", "pass", "--note", NOTE))
        self.v_ok("record", "LOCAL-001", "R1", "--result", "pass", "--note", NOTE)


class ThroughReviewTest(Steps, ReviewBase):
    """Proof by tests end to end, what the panel sees, and evidence changed after finish."""

    def v(self, *argv):
        out, err = io.StringIO(), io.StringIO()
        with redirect_stdout(out), redirect_stderr(err):
            code = verify.main(["--project", str(self.project), *argv])
        return code, out.getvalue(), err.getvalue()

    def test_tests_are_the_proof_through_review(self):
        self.built()
        self.commit_in_work({"tests/test_rules.py": RULES_TEST, "specs/notes.md": "[proof: tests] AC-03\n"})
        self.set_cell(app_type="web")
        self.config({"verify": {"proof": {"web": "tests"}}})
        old = (verify.BROWSER_LAUNCH, verify.BROWSER_WHICH)
        launched = fake_start()
        verify.BROWSER_LAUNCH, verify.BROWSER_WHICH = launched, lambda name: f"/fake/{name}"
        self.addCleanup(lambda: (setattr(verify, "BROWSER_LAUNCH", old[0]), setattr(verify, "BROWSER_WHICH", old[1])))
        started = self.run_verify("start", TICKET)
        self.assertEqual((started["proof"]["proof"], started["required_evidence"], launched.calls), ("tests", [], []))
        self.assertEqual(self.run_verify("capture", TICKET, "AC-01")["status"], "NOT_DRIVEN")
        for target in ["AC-01", "AC-02", "AC-03", "R1", "R2", "R3", "R4", "R5"]:
            self.run_verify("record", TICKET, target, "--result", "pass", "--note", NOTE)
        done = self.run_verify("finish", TICKET)
        self.assertEqual((done["status"], done["proof"]), ("PASS", "tests"))
        summary = json.loads((self.evidence / "summary.json").read_text())
        self.assertEqual(summary["checks"]["AC-01"]["evidence"], ["checks/AC-01/tests.log"])
        self.r_ok("start", TICKET)
        packet = json.loads((self.round / "packet.json").read_text())["proof"]
        self.assertEqual((packet["proof"], packet["for_seat"]), ("tests", "product"))
        self.assertEqual(packet["not_driven"]["AC-01"], "not driven: verify.proof for web is 'tests', the project's choice")
        self.assertEqual(packet["tags_added_by_build"], ["specs/notes.md: [proof: tests] AC-03"])
        self.assertIn("No verify.run is set", packet["run_recipe"]["said"])

    def test_the_packet_shows_the_recipe_kit_and_tries_and_evidence_cannot_change_after_finish(self):
        self.built()
        self.run_verify("start", TICKET)
        self.capture_kit()
        recipe_port = free_port()
        self.config({"verify": {"run": {"start": "x", "ready": recipe_port}}})
        self.evidence.joinpath("consumer-run.log").write_text("ok\n")
        for target in ["AC-01", "AC-02", "AC-03", "R1", "R2", "R3", "R4", "R5"]:
            self.run_verify("record", TICKET, target, "--result", "pass", "--evidence", "consumer-run.log", "--note", NOTE)
        self.assertEqual(self.run_verify("finish", TICKET)["status"], "PASS")
        (self.evidence / "consumer-run.log").write_text("rewritten after finish\n")
        code, _, err = self.run_review("start", TICKET)
        self.assertEqual(code, 1)
        self.assertIn("Evidence changed after verification finished: consumer-run.log", err)
        self.assertIn("verify.py start LOCAL-001", err)
        (self.evidence / "consumer-run.log").write_text("ok\n")
        self.r_ok("start", TICKET)
        packet = json.loads((self.round / "packet.json").read_text())["proof"]
        self.assertEqual([item["name"] for item in packet["kit_added"]], ["seed.py"])
        self.assertEqual(len(packet["kit_added"][0]["sha256"]), 64)
        self.assertIn("verify.run in force: start 'x'", packet["run_recipe"]["said"])
        self.assertEqual((packet["proof"], packet["unproven"], packet["not_driven"]), ("drive", {}, {}))

    def capture_kit(self):
        path = self.evidence / "kit" / "seed.py"
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text("def admin():\n    return 'admin@example.com'\n")
        self.run_verify("kit", TICKET, "--add", "kit/seed.py", "--as", "seed.py")


if __name__ == "__main__":
    unittest.main()
