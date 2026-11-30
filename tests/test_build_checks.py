"""Tests for the build station's lint and format checks: the failure excerpt every failing step shows, the lint command at every
green step (never holding a project whose lint already failed at the start), `build.py lint`, a recorded format command with
`build.py format`, and the fix task the finish opens itself when only lint or the format check fails.

Every scenario runs real Git in a temporary project, as test_build does. The lint and format commands are small Python
scripts kept outside the project."""

import json
import sys
import unittest
from pathlib import Path

from test_build import IMPL, IMPL2, RED_TEST, ROOT, SCENARIO_TEST, Base, git

sys.path.insert(0, str(ROOT / "tests"))
import test_build_lanes  # noqa: E402  (its lane fixtures)

TICKET = "LOCAL-001"

LINT_SCRIPT = """import pathlib, sys
bad = [str(p) for p in sorted(pathlib.Path('.').rglob('*'))
       if p.is_file() and p.suffix in ('.py', '.md') and '.git' not in p.parts and 'BAD' in p.read_text()]
for name in bad:
    print(name + ':1: error: BAD is not allowed')
sys.exit(1 if bad else 0)
"""

FORMAT_SCRIPT = """import pathlib, sys
names = sys.argv[1:] or [str(p) for p in sorted(pathlib.Path('.').rglob('*'))
                         if p.is_file() and p.suffix in ('.py', '.md') and '.git' not in p.parts]
with open({log!r}, 'a') as log:
    log.write(' '.join(sys.argv[1:]) + '\\n')
for name in names:
    path = pathlib.Path(name)
    text = path.read_text()
    tidy = ''.join(line.rstrip() + '\\n' for line in text.splitlines())
    if tidy != text:
        path.write_text(tidy)
"""


def noisy_output(middle):
    """A long failing run: setup chatter, the real message buried in the middle, and sandbox noise at the end."""
    lines = [f"setting up step {n}" for n in range(150)] + [middle] + [f"checking file {n}" for n in range(150)]
    lines += ["xcrun: error: couldn't create cache file '/var/folders/x/T/xcrun_db-AbCd' (errno=Operation not permitted)"] * 60
    return "\n".join(lines)


class ExcerptTest(unittest.TestCase):
    def test_short_output_is_shown_whole(self):
        import build
        self.assertEqual(build.output_excerpt("  one\ntwo error\n"), "one\ntwo error")

    def test_the_real_message_survives_noise_and_length(self):
        import build
        shown = build.output_excerpt(noisy_output("[warn] Code style issues found in src/app.ts. Run Prettier with --write to fix."))
        self.assertLessEqual(len(shown), build.EXCERPT_LIMIT)
        self.assertIn("Code style issues found in src/app.ts", shown)
        self.assertIn("setting up step 0", shown)  # the head
        self.assertIn("checking file 149", shown)  # the tail
        self.assertIn("checking file 0", shown)  # a line of context after the message
        self.assertIn("line(s) left out", shown)
        self.assertNotIn("xcrun_db", shown)
        self.assertIn("60 line(s) of known environment noise left out", shown)

    def test_an_output_of_only_errors_is_still_bounded(self):
        import build
        shown = build.output_excerpt("\n".join(f"error {n}: " + "x" * 300 for n in range(400)))
        self.assertLessEqual(len(shown), build.EXCERPT_LIMIT)
        self.assertIn("error 0:", shown)
        self.assertIn("error 399:", shown)


class ChecksBase(Base):
    def setUp(self):
        super().setUp()
        tools = Path(self.tmp.name).resolve() / "tools"
        tools.mkdir()
        self.format_log = tools / "format.log"
        (tools / "lint.py").write_text(LINT_SCRIPT)
        (tools / "fmt.py").write_text(FORMAT_SCRIPT.format(log=str(self.format_log)))
        self.lint = f"{sys.executable} {tools / 'lint.py'}"
        self.fmt = f"{sys.executable} {tools / 'fmt.py'}"
        self.tools = tools

    def start(self, *extra):
        self.ready()
        return self.ok("start", TICKET, *extra)

    def head_subject(self):
        return self.log()[0]

    def run_json(self, *argv):
        code, out, err = self.run_build(*argv)
        return code, json.loads(out), err


class FailureExcerptTest(ChecksBase):
    def test_a_failing_green_shows_the_message_not_only_the_end(self):
        self.start()
        self.put(self.work, {"tests/test_invite.py": RED_TEST})
        self.ok("red", TICKET, "T01")
        printer = self.tools / "suite.py"
        printer.write_text(f"import sys\nprint({noisy_output('FAILED tests/test_invite.py::test_invite - AssertionError: sent != None')!r})\nsys.exit(1)\n")
        state = self.state()
        state["test_cmd"] = f"{sys.executable} {printer}"
        (self.cellroot / "build.json").write_text(json.dumps(state))
        self.put(self.work, {"app/invite.py": IMPL})
        out = self.refused("green", TICKET, "T02")
        self.assertIn("AssertionError: sent != None", out)
        self.assertIn("line(s) left out", out)
        self.assertNotIn("xcrun_db", out)

    def test_the_network_hint_is_kept_and_the_whole_is_bounded(self):
        import build
        self.start()
        printer = self.tools / "net.py"
        printer.write_text(f"import sys\nprint({noisy_output('npm ERR! getaddrinfo ENOTFOUND registry.npmjs.org')!r})\nsys.exit(1)\n")
        ran = build.run_command(build.Cell(self.project, TICKET), f"{sys.executable} {printer}", 60)
        self.assertIn("getaddrinfo ENOTFOUND", ran["output_tail"])
        self.assertIn("MACH: a package download was refused", ran["output_tail"])
        self.assertLessEqual(len(ran["output_tail"]), build.EXCERPT_LIMIT)


class LintAtGreenTest(ChecksBase):
    def test_lint_that_passed_at_the_start_holds_a_green_until_it_passes(self):
        started = self.start("--lint-cmd", self.lint)
        self.assertEqual(started["lint_at_start"]["status"], "pass")
        self.put(self.work, {"tests/test_invite.py": RED_TEST})
        self.ok("red", TICKET, "T01")
        self.put(self.work, {"app/invite.py": IMPL + "# BAD\n"})
        out = self.refused("green", TICKET, "T02")
        self.assertIn("the lint command", out)
        self.assertIn("nothing was committed", out)
        self.assertIn("app/invite.py:1: error: BAD is not allowed", out)
        self.assertIn("T01", self.head_subject(), "nothing was committed for T02")
        self.put(self.work, {"app/invite.py": IMPL})
        done = self.ok("green", TICKET, "T02")
        self.assertIn("Lint passed.", done["note"])

    def test_lint_already_failing_at_the_start_never_holds_the_ticket(self):
        self.put(self.project, {"app/legacy.py": "# BAD\n"})
        self.commit_main()
        started = self.start("--lint-cmd", self.lint)
        self.assertEqual(started["lint_at_start"]["status"], "fail")
        self.put(self.work, {"tests/test_invite.py": RED_TEST})
        self.ok("red", TICKET, "T01")
        self.put(self.work, {"app/invite.py": IMPL})
        done = self.ok("green", TICKET, "T02")
        self.assertIn("already failing when this build started, so green does not hold the task", done["note"])
        self.build_through_rest()
        finished = self.ok("finish", TICKET)
        self.assertEqual(finished["lint"], "failing-at-start")
        self.assertFalse(any(task["id"].startswith("L-") for task in self.state()["tasks"]))

    def test_a_linter_whose_tools_are_missing_stops_the_start_not_the_finish(self):
        (self.tools / "nolint.py").write_text("import sys\nprint('The lint tools are not installed. Run npm install first.')\nsys.exit(1)\n")
        self.ready()
        code, out, err = self.run_build("start", TICKET, "--lint-cmd", f"{sys.executable} {self.tools / 'nolint.py'}")
        self.assertNotEqual(code, 0)
        said = out + err
        self.assertIn("so the checkout is not set up", said)
        self.assertIn("The lint tools are not installed", said)
        self.assertIn("--setup-cmd", said)

    def build_through_rest(self):
        for task, step, files in (("T03", "red", {"tests/test_scenarios.py": SCENARIO_TEST}), ("T04", "green", {"app/invite.py": IMPL2}),
                                  ("T05", "done", {"README.md": "# Sample\n\nAdmins can invite teammates.\n"})):
            self.put(self.work, files)
            self.ok(step, TICKET, task)


class LintCommandTest(ChecksBase):
    def test_lint_reports_both_checks_and_changes_nothing(self):
        self.start("--lint-cmd", self.lint, "--format-cmd", self.fmt)
        self.put(self.work, {"tests/test_invite.py": RED_TEST})
        self.ok("red", TICKET, "T01")
        messy = IMPL.replace("\n", "   \n") + "# BAD\n"
        self.put(self.work, {"app/invite.py": messy})
        code, answer, _ = self.run_json("lint", TICKET)
        self.assertEqual((code, answer["status"], answer["lint"]["status"], answer["format"]["status"]), (1, "FAIL", "fail", "fail"))
        self.assertEqual(answer["format"]["would_change"], ["app/invite.py"])
        self.assertIn("BAD is not allowed", answer["lint"]["output_tail"])
        self.assertEqual((self.work / "app/invite.py").read_text(), messy, "the check changes nothing")
        self.assertEqual(git(self.work, "status", "--porcelain").stdout.split(), ["??", "app/invite.py"])
        self.put(self.work, {"app/invite.py": IMPL})
        code, answer, _ = self.run_json("lint", TICKET)
        self.assertEqual((code, answer["status"]), (0, "PASS"))

    def test_with_nothing_recorded_it_says_how_to_record_one(self):
        self.start()
        answer = self.ok("lint", TICKET)
        self.assertEqual(answer["status"], "NONE")
        self.assertIn("set-commands", answer["note"])


class FormatCommandTest(ChecksBase):
    def test_format_formats_the_tasks_files_and_puts_back_others(self):
        self.put(self.project, {"app/messy.py": "X = 1   \n"})
        self.commit_main()
        self.start("--format-cmd", self.fmt)
        self.put(self.work, {"tests/test_invite.py": RED_TEST})
        self.ok("red", TICKET, "T01")
        self.put(self.work, {"app/invite.py": IMPL.replace("\n", "  \n")})
        code, answer, _ = self.run_json("format", TICKET, "T02")
        self.assertEqual((code, answer["status"], answer["formatted"], answer["restored"]), (0, "FORMATTED", ["app/invite.py"], ["app/messy.py"]))
        self.assertIn("app/messy.py", answer["restored_note"])
        self.assertEqual((self.work / "app/invite.py").read_text(), IMPL)
        self.assertEqual((self.work / "app/messy.py").read_text(), "X = 1   \n")
        self.assertIn("Nothing", answer["committed"])
        self.assertIn("T01", self.head_subject(), "format commits nothing")
        self.ok("green", TICKET, "T02")
        self.assertIn("T02", self.head_subject())

    def test_files_in_the_command_are_exactly_the_tasks_files(self):
        self.start("--format-cmd", self.fmt + " {files}")
        self.put(self.work, {"tests/test_invite.py": RED_TEST})
        self.ok("red", TICKET, "T01")
        self.put(self.work, {"app/invite.py": IMPL + "   \n"})
        self.assertEqual(self.ok("format", TICKET, "T02")["formatted"], ["app/invite.py"])
        self.assertEqual(self.format_log.read_text().splitlines()[-1], "app/invite.py")

    def test_the_command_comes_from_settings_or_set_commands(self):
        self.put(self.project, {".factory/config.json": json.dumps({"build": {"commands": {"format": self.fmt}}})})
        started = self.start()
        self.assertEqual((started["format_cmd"], self.state()["format_cmd"]), (self.fmt, self.fmt))
        changed = self.ok("set-commands", TICKET, "--format-cmd", self.fmt + " {files}", "--reason", "run it on the task's files only")
        self.assertEqual((changed["status"], changed["format_cmd"]), ("COMMANDS_SET", self.fmt + " {files}"))
        self.assertEqual(self.state()["deviations"][-1]["type"], "format-command-set")

    def test_refusals_say_what_to_do_next(self):
        self.start()
        self.put(self.work, {"tests/test_invite.py": RED_TEST})
        self.assertIn(f"build.py set-commands {TICKET} --format-cmd", self.refused("format", TICKET, "T01"))
        self.ok("set-commands", TICKET, "--format-cmd", self.fmt, "--reason", "the project formats with this script")
        self.assertIn(f"build.py format {TICKET} T01", self.refused("format", TICKET, "T02"))


class RemoveTest(ChecksBase):
    """Issue 3: a builder removes a file with the station, not with a shell command."""

    def test_a_file_is_removed_in_the_open_task_and_committed_by_its_step(self):
        self.put(self.project, {"app/old.py": "x = 1\n"})
        self.commit_main()
        self.start()
        self.put(self.work, {"tests/test_invite.py": RED_TEST})
        self.ok("red", TICKET, "T01")
        self.put(self.work, {"app/invite.py": IMPL})
        removed = self.ok("remove", TICKET, "T02", "app/old.py")
        self.assertEqual((removed["status"], removed["removed"]), ("REMOVED", ["app/old.py"]))
        self.assertFalse((self.work / "app/old.py").exists())
        self.assertIn("is not in the ticket's checkout", self.refused("remove", TICKET, "T02", "app/old.py"))
        self.assertIn("is not inside the ticket's checkout", self.refused("remove", TICKET, "T02", "../../outside.txt"))
        self.assertIn("is not the open task", self.refused("remove", TICKET, "T01", "app/invite.py"))


class FinishFixTaskTest(ChecksBase):
    def build_all(self, readme):
        for task, step, files in (("T01", "red", {"tests/test_invite.py": RED_TEST}), ("T02", "green", {"app/invite.py": IMPL}),
                                  ("T03", "red", {"tests/test_scenarios.py": SCENARIO_TEST}), ("T04", "green", {"app/invite.py": IMPL2}),
                                  ("T05", "done", {"README.md": readme})):
            self.put(self.work, files)
            self.ok(step, TICKET, task)

    def test_lint_failing_at_the_finish_opens_a_fix_task_completed_by_green(self):
        self.start("--lint-cmd", self.lint)
        self.build_all("# Sample\n\nBAD words.\n")  # a [docs] step does not run the lint command
        out = self.refused("finish", TICKET)
        self.assertIn("The linter reports problems", out)
        self.assertIn("README.md:1: error: BAD is not allowed", out)
        self.assertIn(f"opened L-T01 [impl]", out)
        self.assertIn(f"build.py green {TICKET} L-T01", out)
        state = self.state()
        self.assertEqual((state["tasks"][-1]["id"], state["tasks"][-1]["added_by"], state["loop"]), ("L-T01", "finish-lint", 0))
        self.assertEqual((state["deviations"][-1]["type"], state["deviations"][-1]["opened_task"]), ("lint-fix-task", "L-T01"))
        self.assertIn("- [ ] L-T01 [impl]", (self.cellroot / "plan.md").read_text())
        self.assertEqual(self.ok("next", TICKET)["task"], "L-T01")
        self.put(self.work, {"README.md": "# Sample\n\nBAD words, still.\n"})
        self.assertIn("the lint command", self.refused("green", TICKET, "L-T01"))
        self.put(self.work, {"README.md": "# Sample\n\nAdmins can invite teammates.\n"})
        self.ok("green", TICKET, "L-T01")
        done = self.ok("finish", TICKET)
        self.assertEqual((done["status"], done["lint"]), ("BUILT", "pass"))
        report = json.loads((self.cellroot / "build-report.json").read_text())
        self.assertIn("L-T01", [task["id"] for task in report["tasks"]])
        self.assertIn("lint-fix-task", [item["type"] for item in report["deviations"]])

    def test_it_is_opened_again_while_lint_still_fails(self):
        self.start("--lint-cmd", self.lint)
        self.build_all("# Sample\n\nBAD words.\n")
        self.refused("finish", TICKET)
        self.put(self.work, {"README.md": "# Sample\n\nAdmins can invite teammates.\n"})
        self.ok("green", TICKET, "L-T01")
        state = self.state()
        state["lint_cmd"] = f"{sys.executable} -c 'raise SystemExit(1)'"
        (self.cellroot / "build.json").write_text(json.dumps(state))
        self.assertIn("opened L-T02", self.refused("finish", TICKET))

    def test_the_format_check_failing_at_the_finish_opens_a_fix_task(self):
        self.start("--format-cmd", self.fmt)
        self.build_all("# Sample   \n\nAdmins can invite teammates.\n")
        out = self.refused("finish", TICKET)
        self.assertIn("The format check would change files this ticket changed: README.md.", out)
        self.assertIn("opened L-T01", out)
        self.assertEqual((self.work / "README.md").read_text(), "# Sample   \n\nAdmins can invite teammates.\n", "the check changes nothing")
        self.put(self.work, {"README.md": "# Sample    \n\nAdmins can invite teammates.\n"})
        self.assertIn("the format check does not", self.refused("green", TICKET, "L-T01"))
        self.assertEqual(self.ok("format", TICKET, "L-T01")["formatted"], ["README.md"])
        self.ok("green", TICKET, "L-T01")
        self.assertEqual(self.ok("finish", TICKET)["format"], "pass")

    def test_other_problems_open_no_fix_task(self):
        self.start("--lint-cmd", self.lint)
        self.put(self.work, {"tests/test_invite.py": RED_TEST})
        self.ok("red", TICKET, "T01")
        self.put(self.work, {"README.md": "BAD\n"})
        out = self.refused("finish", TICKET)
        self.assertIn("Tasks not done", out)
        self.assertNotIn("L-T01", out)


class LaneLintTest(ChecksBase, test_build_lanes.LaneBase):
    def test_a_lanes_green_is_held_by_lint_too(self):
        self.ready_lanes()
        self.ok("start", TICKET, "--lint-cmd", self.lint)
        self.ok("lanes-open", TICKET, "--holder", test_build_lanes.HOLDER)
        work = self.lane_work("L1")
        self.put(work, {"tests/test_invite.py": RED_TEST})
        self.ok("red", TICKET, "T01")
        self.put(work, {"app/invite.py": IMPL + "# BAD\n"})
        self.assertIn("the lint command", self.refused("green", TICKET, "T02"))
        code, answer, _ = self.run_json("lint", TICKET, "--lane", "L1")
        self.assertEqual((code, answer["lint"]["status"], answer["workdir"]), (1, "fail", str(work)))
        self.put(work, {"app/invite.py": IMPL})
        self.assertIn("Lint passed.", self.ok("green", TICKET, "T02")["note"])


if __name__ == "__main__":
    unittest.main()
