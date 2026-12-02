"""Tests for slow_commands.py (the audit station): project commands that defeat their own build tool's caches, and how the
audit report and /mach doctor show them. Nothing is run: the commands are only read, and the audit runs with --no-run."""

import io
import json
import sys
import tempfile
import unittest
from contextlib import redirect_stderr, redirect_stdout
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
for _folder in ("audit", "run"):
    sys.path.insert(0, str(ROOT / "skills" / _folder / "scripts"))
import slow_commands  # noqa: E402
import audit  # noqa: E402
import doctor  # noqa: E402


class Folder(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.project = Path(tmp.name).resolve()

    def write(self, name, text):
        path = self.project / name
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(text)

    def flags(self, command):
        return [(item["flag"], item["tool"]) for item in slow_commands.findings(command, self.project)]


class FlagsTest(Folder):
    def test_each_flag_the_design_lists_is_found_with_what_to_write_instead(self):
        cases = {
            "./gradlew :mock-range-service:test --rerun": ("--rerun", "Gradle", "./gradlew :mock-range-service:test"),
            "gradle test --rerun-tasks": ("--rerun-tasks", "Gradle", "gradle test"),
            "./gradlew build --no-build-cache": ("--no-build-cache", "Gradle", "./gradlew build"),
            "./gradlew check --no-daemon": ("--no-daemon", "Gradle", "./gradlew check"),
            "./gradlew clean test": ("clean", "Gradle", "./gradlew test"),
            "./gradlew :app:clean :app:build": ("clean", "Gradle", "./gradlew :app:build"),
            "mvn -q clean test": ("clean", "Maven", "mvn -q test"),
            "./mvnw clean verify": ("clean", "Maven", "./mvnw verify"),
            "mvn clean install": ("clean", "Maven", "mvn install"),
            "go test -count=1 ./...": ("-count=1", "Go", "go test ./..."),
            "go test -count 1 ./...": ("-count=1", "Go", "go test ./..."),
            "npx jest --no-cache": ("--no-cache", "Jest", "npx jest"),
            "pnpm exec jest --no-cache --ci": ("--no-cache", "Jest", "pnpm exec jest --ci"),
            "python3 -m pytest -q --cache-clear": ("--cache-clear", "pytest", "python3 -m pytest -q"),
            "pytest --cache-clear": ("--cache-clear", "pytest", "pytest"),
            "cargo clean && cargo test": ("cargo clean", "Cargo", "cargo test"),
        }
        for command, (flag, tool, instead) in cases.items():
            with self.subTest(command=command):
                found = slow_commands.findings(command, self.project)
                self.assertEqual([(item["flag"], item["tool"], item["instead"], item["where"]) for item in found], [(flag, tool, instead, "")])

    def test_two_flags_in_one_command_are_two_findings_and_the_fix_drops_both(self):
        found = slow_commands.findings("./gradlew clean test --rerun --no-daemon", self.project)
        self.assertEqual(sorted(item["flag"] for item in found), ["--no-daemon", "--rerun", "clean"])
        self.assertEqual({item["instead"] for item in found}, {"./gradlew test"})

    def test_what_is_not_flagged(self):
        for command in (
            "./gradlew test", "./gradlew test clean", "./gradlew clean", "./gradlew clean assemble", "./gradlew cleanTest test",
            "mvn clean package -DskipTests", "mvn clean", "mvn test",
            "docker build --no-cache .", "npm ci --no-daemon", "go build -count=1", "go test -count=3 ./...",
            "echo --rerun", "make clean test", "cargo test", "eslint --no-cache .", "python3 -m unittest --cache-clear",
            "", None, "builtin:python-syntax", "unbalanced 'quote --rerun",
        ):
            with self.subTest(command=command):
                self.assertEqual(self.flags(command), [])

    def test_the_sentence_names_the_flag_the_command_and_what_to_write_and_never_an_em_dash(self):
        found = slow_commands.findings("go test -count=1 ./...", self.project)[0]
        says = slow_commands.sentence("test", "go test -count=1 ./...", found)
        self.assertIn("The test command `go test -count=1 ./...` uses -count=1", says)
        self.assertIn("Write `go test ./...` instead", says)
        self.assertIn("a test whose code changed always runs again, so MACH needs no such flag", says)
        self.assertNotIn("—", says)


class OneLevelInTest(Folder):
    def test_a_make_target_is_read_one_level_in_with_its_variables(self):
        self.write("Makefile", "GRADLE ?= ./gradlew\n\n.PHONY: test\ntest: deps\n\t@$(GRADLE) :mock-range-service:test --rerun\n\nbuild: ; ./gradlew clean build\n"
                               "inner:\n\t$(MAKE) test\n")
        found = slow_commands.findings("make test", self.project)
        self.assertEqual([(item["flag"], item["where"], item["line"], item["instead"]) for item in found],
                         [("--rerun", "the Makefile's 'test' target", "$(GRADLE) :mock-range-service:test --rerun", "$(GRADLE) :mock-range-service:test")])
        says = slow_commands.sentence("test", "make test", found[0])
        self.assertIn("The test command `make test` runs `$(GRADLE) :mock-range-service:test --rerun` (the Makefile's 'test' target), and --rerun there", says)
        self.assertEqual(self.flags("make build"), [("clean", "Gradle")], "a recipe after ';' on the target's line counts")
        self.assertEqual(self.flags("make inner"), [], "only one level: a make that calls make is not followed")
        self.assertEqual(self.flags("make -s test"), [("--rerun", "Gradle")])

    def test_a_make_with_no_target_reads_the_first_one_and_a_missing_makefile_finds_nothing(self):
        self.assertEqual(self.flags("make test"), [])
        self.write("Makefile", ".PHONY: all\nall:\n\tgo test -count=1 ./...\nother:\n\t./gradlew test --rerun\n")
        self.assertEqual(self.flags("make"), [("-count=1", "Go")])

    def test_a_package_script_is_read_one_level_in(self):
        self.write("package.json", json.dumps({"scripts": {"test": "jest --no-cache", "test:unit": "jest --no-cache --selectProjects unit", "lint": "eslint ."}}))
        for command in ("npm test", "npm run test", "pnpm test", "yarn test", "yarn run test:unit", "pnpm test:unit", "bun run test"):
            with self.subTest(command=command):
                self.assertEqual(self.flags(command), [("--no-cache", "Jest")])
        found = slow_commands.findings("npm test", self.project)[0]
        self.assertEqual((found["where"], found["instead"]), ("the package.json script \"test\"", "jest"))
        self.assertEqual(self.flags("npm run lint"), [])
        self.assertEqual(self.flags("npm install --no-cache"), [])

    def test_the_project_commands_are_found_as_the_build_station_finds_them(self):
        config = {"build": {"commands": {"test": "make test"}}, "audit": {"commands": {"test": "ignored", "lint": "ruff check ."}}}
        report = {"commands": {"build": {"command": "./gradlew assemble"}, "test": {"command": "x"}, "lint": {"command": "y"}}}
        self.assertEqual(slow_commands.project_commands(self.project, config, report),
                         {"build": "./gradlew assemble", "test": "make test", "lint": "ruff check ."})
        self.assertEqual(slow_commands.project_commands(self.project, None, {"commands": {"build": {"command": "builtin:python-syntax"}}}), {})


class AuditTest(Folder):
    FILES = {"README.md": "# Sample\n\n" + "A sample project for the audit. " * 10 + "\n", "app/core.py": "def add(a, b):\n    return a + b\n",
             "tests/test_core.py": "import unittest\n"}

    def run_audit(self, test_cmd):
        for name, text in self.FILES.items():
            self.write(name, text)
        out = io.StringIO()
        with redirect_stdout(out), redirect_stderr(io.StringIO()):
            audit.main(["--project", str(self.project), "run", "--no-run", "--json", "--test-cmd", test_cmd])
        return json.loads(out.getvalue())

    def test_a_finding_is_a_note_and_an_entry_and_moves_neither_the_score_nor_the_tier(self):
        plain = self.run_audit("go test ./...")
        flagged = self.run_audit("go test -count=1 ./...")
        self.assertNotIn("slow_commands", plain)
        self.assertEqual((flagged["readiness_score"], flagged["readiness_tier"], flagged["blockers"], flagged["recommendations"]),
                         (plain["readiness_score"], plain["readiness_tier"], plain["blockers"], plain["recommendations"]))
        self.assertEqual([(item["kind"], item["command"], item["flag"], item["instead"]) for item in flagged["slow_commands"]],
                         [("test", "go test -count=1 ./...", "-count=1", "go test ./...")])
        note = [line for line in flagged["notes"] if "-count=1" in line]
        self.assertEqual(len(note), 1)
        self.assertTrue(note[0].endswith("This note does not change the score."), note[0])

    def test_a_suite_over_a_minute_says_how_long_and_what_a_build_does_with_it(self):
        self.assertEqual(audit.suite_time_note(60), "")
        self.assertEqual(audit.suite_time_note(None), "")
        says = audit.suite_time_note(231.4)
        self.assertIn("One run of the whole suite takes 231.4 seconds", says)
        self.assertIn("MACH runs it at checkpoints", says)
        self.assertIn("only the ticket's own tests in between", says)
        for name, text in self.FILES.items():
            self.write(name, text)
        repo = audit.Repo(self.project)
        base = {"command": "x", "status": "pass", "exit_code": 0, "output_tail": ""}
        for seconds, expected in ((12.0, "12.0 seconds."), (231.4, "231.4 seconds." + says), (400.0, "400.0 seconds." + audit.suite_time_note(400.0))):
            runs = {"build": dict(base, seconds=1), "test": dict(base, seconds=seconds), "lint": dict(base, seconds=1)}
            check = next(c for c in audit.audit(repo, runs, []).checks if c["check"] == "Suite finishes in under 5 minutes")
            self.assertEqual(check["note"], expected)
            self.assertEqual(check["score"], 5 if seconds < 300 else 0, "the sentence changes nothing in the score")


class DoctorTest(Folder):
    def test_a_row_for_each_command_with_a_finding_and_none_when_there_is_nothing_to_say(self):
        self.assertEqual(doctor.check_slow_commands(self.project, {}), [])
        self.assertEqual(doctor.check_slow_commands(self.project, {"build": {"commands": {"test": "./gradlew test"}}}), [])
        self.write("Makefile", "test:\n\t./gradlew test --rerun\n")
        config = {"audit": {"commands": {"test": "make test", "build": "./gradlew clean build --no-daemon", "lint": "ruff check ."}}}
        rows = doctor.check_slow_commands(self.project, config)
        self.assertEqual([(row["id"], row["status"]) for row in rows], [("commands.caches.build", "warn"), ("commands.caches.test", "warn")])
        build, test = rows
        self.assertIn("--no-daemon", build["detail"])
        self.assertIn("clean", build["detail"])
        self.assertIn("Write `./gradlew build` as the build command (audit.commands.build in .factory/config.json).", build["fix"])
        self.assertIn("In the Makefile's 'test' target, write `./gradlew test`.", test["fix"])
        self.assertIn("Nothing is refused because of this.", test["detail"])

    def test_the_audit_reports_command_is_read_when_no_setting_names_one(self):
        self.write(".factory/audit-report.json", json.dumps({"commands": {"test": {"command": "go test -count=1 ./..."}}}))
        rows = doctor.check_slow_commands(self.project, None)
        self.assertEqual([row["id"] for row in rows], ["commands.caches.test"])
        self.assertIn("Write `go test ./...` as the test command.", rows[0]["fix"])


class TemplateTest(unittest.TestCase):
    def test_the_template_names_the_default_suite_setting(self):
        template = json.loads((ROOT / "templates" / "config.json").read_text())
        self.assertEqual(template["build"]["suite"], "checkpoints")


if __name__ == "__main__":
    unittest.main()
