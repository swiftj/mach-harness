"""Tests for the dependencies a plan adds: the plan's '## Dependencies' section (dependencies.py, held by cell.py check-plan) and
build.py install, which installs exactly the declared, pinned packages for the open task.

No real package manager runs: a stand-in `npm` (and `go`) on PATH logs its arguments and writes the manifest and lockfile the way
the real one would, so no test reaches the network.
"""

import io
import json
import os
import shlex
import sys
import unittest
from contextlib import redirect_stderr, redirect_stdout
from pathlib import Path
from unittest import mock

ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT / "skills" / "build" / "scripts"))
sys.path.insert(0, str(ROOT / "skills" / "intent" / "scripts"))
sys.path.insert(0, str(ROOT / "tests"))
import build  # noqa: E402
import cell as cell_script  # noqa: E402
import dependencies  # noqa: E402
import test_build  # noqa: E402
from test_build import IMPL, PLAN, RED_TEST, git  # noqa: E402

TICKET = "LOCAL-001"
DEPENDENCIES = "\n## Dependencies\n\n- T02: `left-pad@1.3.0`\n- T02: `@types/node@20.11.5` (dev)\n"
PLAN_WITH = PLAN.replace("\n## Engineering decisions", DEPENDENCIES + "\n## Engineering decisions")
STANDIN = """#!{python}
import json, os, sys
with open({log!r}, "a") as log:
    log.write(json.dumps([os.path.basename(sys.argv[0])] + sys.argv[1:] + [os.getcwd()]) + "\\n")
if os.environ.get("STANDIN_FAILS"):
    print("npm ERR! 404 Not Found")
    sys.exit(1)
if os.path.isfile("package.json"):
    data = json.load(open("package.json"))
    for spec in [a for a in sys.argv[2:] if not a.startswith("-")]:
        name, _, version = spec.rpartition("@")
        data.setdefault("devDependencies" if "--save-dev" in sys.argv else "dependencies", {{}})[name] = version
    json.dump(data, open("package.json", "w"), indent=2)
    lock = json.load(open("package-lock.json")) if os.path.isfile("package-lock.json") else {{}}
    lock["installed"] = sorted(set(lock.get("installed", [])) | set(a for a in sys.argv[2:] if not a.startswith("-")))
    json.dump(lock, open("package-lock.json", "w"), indent=2)
    os.makedirs("node_modules/left-pad", exist_ok=True)
"""


class DeclarationTest(unittest.TestCase):
    """The section's grammar, as check-plan and the build station read it."""

    def test_pinned_lines_are_read_with_their_options(self):
        text = ("## Tasks\n\n- [ ] T01 [test] x\n- [ ] T02 [impl] y\n\n## Dependencies\n\n<!-- a comment -->\n"
                "- T02: `zod@3.23.8`\n- T02: `@scope/pkg@1.0.0-rc.1` (dev)\n- T01: `httpx==0.27.2` (uv, in services/api)\n"
                "- T02: `golang.org/x/text@v0.14.0` (go)\n")
        entries, problems = dependencies.parse(text)
        self.assertEqual(problems, [])
        self.assertEqual([(e["task"], e["name"], e["version"], e["dev"], e["manager"], e["folder"]) for e in entries],
                         [("T02", "zod", "3.23.8", False, None, "."), ("T02", "@scope/pkg", "1.0.0-rc.1", True, None, "."),
                          ("T01", "httpx", "0.27.2", False, "uv", "services/api"), ("T02", "golang.org/x/text", "v0.14.0", False, "go", ".")])
        self.assertEqual(dependencies.problems(text), [])
        self.assertEqual([e["name"] for e in dependencies.declared(text, "T01")], ["httpx"])

    def test_anything_but_one_exact_version_is_refused(self):
        for spec in ("zod@^3.23.8", "zod@~3.23", "zod@>=3", "zod@3.x", "zod@*", "zod@latest", "zod", "zod@", "zod==3.*", "zod@3.23.8 || 4"):
            with self.subTest(spec=spec):
                problems = dependencies.problems(f"- [ ] T02 [impl] y\n\n## Dependencies\n\n- T02: `{spec}`\n")
                self.assertEqual(len(problems), 1, problems)
                self.assertTrue("exact version" in problems[0] or "names no version" in problems[0] or "not a declaration" in problems[0], problems)

    def test_an_unknown_task_option_or_name_and_a_package_twice_are_refused(self):
        text = ("- [ ] T02 [impl] y\n\n## Dependencies\n\n- T09: `zod@3.23.8`\n- T02: `zod@3.23.8` (fast)\n- T02: `-rf@1.0.0`\n"
                "- T02: `left-pad@1.3.0`\n- T02: `left-pad@1.3.0` (dev)\nT02 zod 3\n")
        problems = " | ".join(dependencies.problems(text))
        for words in ("which is not a task in this plan", "'fast' is not `dev`", "'-rf' is not a package name", "declares left-pad twice",
                      "is not a declaration"):
            self.assertIn(words, problems)

    def test_none_and_a_missing_section_declare_nothing(self):
        self.assertEqual(dependencies.parse("## Dependencies\n\n- None. This slice adds no package.\n"), ([], []))
        self.assertEqual(dependencies.parse(PLAN), ([], []))

    def test_the_manager_is_read_from_the_lockfile_then_the_manifest(self):
        import tempfile
        with tempfile.TemporaryDirectory() as folder:
            top = Path(folder)
            self.assertEqual(dependencies.detect(top), [])
            (top / "package.json").write_text("{}")
            self.assertEqual(dependencies.detect(top), ["npm"])
            (top / "pnpm-lock.yaml").write_text("")
            self.assertEqual(dependencies.detect(top), ["pnpm"])
            (top / "go.mod").write_text("module x\n")
            self.assertEqual(dependencies.detect(top), ["pnpm", "go"])
        self.assertEqual(dependencies.command("pnpm", [{"name": "zod", "version": "3.23.8"}], True), ["pnpm", "add", "--save-exact", "--save-dev", "zod@3.23.8"])
        self.assertEqual(dependencies.command("uv", [{"name": "httpx", "version": "0.27.2"}], False), ["uv", "add", "httpx==0.27.2"])
        self.assertEqual(dependencies.command("cargo", [{"name": "serde", "version": "1.0.0"}], False), ["cargo", "add", "serde@=1.0.0"])


class CheckPlanTest(test_build.Base):
    def check_plan(self, plan):
        info = json.loads(self.cell_cmd("open", TICKET))
        self.put(Path(info["workdir"]), {f"specs/slices/{test_build.SPEC_NAME}": test_build.SPEC})
        self.put(self.cellroot, {"intent.md": test_build.INTENT})
        self.cell_cmd("finalize", TICKET, "--spec", f"specs/slices/{test_build.SPEC_NAME}")
        self.put(self.cellroot, {"plan.md": plan})
        with redirect_stdout(io.StringIO()) as out, redirect_stderr(io.StringIO()):
            code = cell_script.main(["--project", str(self.project), "check-plan", TICKET])
        return code, out.getvalue()

    def test_an_unpinned_dependency_refuses_the_plan(self):
        code, out = self.check_plan(PLAN_WITH.replace("left-pad@1.3.0", "left-pad@^1.3.0"))
        self.assertEqual(code, 1, out)
        self.assertIn("'^1.3.0' is not one exact version", out)
        self.assertIn("Pin it to the exact version the task needs", out)

    def test_a_pinned_dependency_is_accepted(self):
        code, out = self.check_plan(PLAN_WITH)
        self.assertEqual(code, 0, out)
        self.assertIn("PLANNED", out)


class InstallTest(test_build.Base):
    def setUp(self):
        super().setUp()
        tools = Path(self.tmp.name).resolve() / "tools"
        tools.mkdir()
        self.npm_log = tools / "npm.log"
        self.npm_log.write_text("")
        for name in ("npm", "go"):
            path = tools / name
            path.write_text(STANDIN.format(python=sys.executable, log=str(self.npm_log)))
            path.chmod(0o755)
        patcher = mock.patch.dict(os.environ, {"PATH": f"{tools}{os.pathsep}{os.environ.get('PATH', '')}"})
        patcher.start()
        self.addCleanup(patcher.stop)

    def node_project(self, extra=None):
        self.put(self.project, {"package.json": json.dumps({"name": "sample", "version": "1.0.0"}), "package-lock.json": "{}\n", **(extra or {})})
        self.commit_main()

    def calls(self):
        return [json.loads(line) for line in self.npm_log.read_text().splitlines() if line]

    def to_t02(self, plan=PLAN_WITH, *start):
        self.ready(plan=plan)
        self.ok("start", TICKET, *start)
        self.put(self.work, {"tests/test_invite.py": RED_TEST})
        self.ok("red", TICKET, "T01")

    def test_the_declared_packages_are_installed_pinned_and_committed_with_the_task(self):
        self.node_project()
        self.to_t02()
        answer = self.ok("install", TICKET, "T02")
        self.assertEqual(answer["status"], "INSTALLED")
        self.assertEqual(answer["installed"], ["left-pad@1.3.0", "@types/node@20.11.5 (dev)"])
        self.assertEqual([call[:-1] for call in self.calls()], [["npm", "install", "--save-exact", "left-pad@1.3.0"],
                                                                ["npm", "install", "--save-exact", "--save-dev", "@types/node@20.11.5"]])
        self.assertEqual(self.calls()[0][-1], str(self.work), "run in the ticket's checkout")
        self.assertEqual(answer["changed"], ["package-lock.json", "package.json"])
        self.assertIn("commits the manifest and lockfile", answer["committed"])
        self.assertEqual(set(build.changed_files(build.Cell(self.project, TICKET))), {"package.json", "package-lock.json"}, "nothing is committed yet")
        self.assertNotIn("—", json.dumps(answer, ensure_ascii=False))
        self.put(self.work, {"app/invite.py": IMPL})
        done = self.ok("green", TICKET, "T02")  # the manifest and lockfile are not T02's files, and need no --allow-extra
        self.assertEqual(done["status"], "DONE")
        committed = git(self.work, "show", "--name-only", "--format=", "HEAD").stdout.split()
        self.assertEqual(sorted(committed), ["app/invite.py", "package-lock.json", "package.json"])
        self.assertEqual(json.loads((self.work / "package.json").read_text())["dependencies"], {"left-pad": "1.3.0"})
        task = next(t for t in self.state()["tasks"] if t["id"] == "T02")
        self.assertEqual([p["name"] for item in task["installs"] for p in item["packages"]], ["left-pad", "@types/node"])
        self.assertFalse(any(d["type"] == "files-outside-plan" for d in self.state()["deviations"]), "no deviation: a visible fact")

    def test_the_build_report_lists_what_was_installed(self):
        self.node_project()
        self.to_t02()
        self.ok("install", TICKET, "T02")
        self.put(self.work, {"app/invite.py": IMPL})
        self.ok("green", TICKET, "T02")
        self.put(self.work, {"tests/test_scenarios.py": test_build.SCENARIO_TEST})
        self.ok("red", TICKET, "T03")
        self.put(self.work, {"app/invite.py": test_build.IMPL2})
        self.ok("green", TICKET, "T04")
        self.put(self.work, {"README.md": "# Sample\n\nAdmins can invite teammates.\n"})
        self.ok("done", TICKET, "T05")
        built = self.ok("finish", TICKET)
        self.assertEqual(built["installed"], ["left-pad@1.3.0", "@types/node@20.11.5"])
        report = json.loads((self.cellroot / "build-report.json").read_text())
        self.assertEqual([(item["task"], item["manager"], [p["version"] for p in item["packages"]]) for item in report["installs"]],
                         [("T02", "npm", ["1.3.0"]), ("T02", "npm", ["20.11.5"])])

    def test_only_what_the_plan_declares_is_installed(self):
        self.node_project()
        self.to_t02()
        refusal = self.refused("install", TICKET, "T02", "lodash")
        self.assertIn("The plan does not declare lodash for T02, so nothing was installed", refusal)
        self.assertIn("left-pad@1.3.0", refusal)
        self.assertIn("report it as a plan defect", refusal)
        self.assertEqual(self.calls(), [])
        answer = self.ok("install", TICKET, "T02", "left-pad")
        self.assertEqual(answer["installed"], ["left-pad@1.3.0"])

    def test_a_task_with_nothing_declared_and_a_task_that_is_not_open_are_refused(self):
        self.node_project()
        self.ready(plan=PLAN_WITH)
        self.ok("start", TICKET)
        refusal = self.refused("install", TICKET, "T01")
        self.assertIn("The plan declares no package for T01, so nothing was installed", refusal)
        refusal = self.refused("install", TICKET, "T02")
        self.assertIn("T02 is not the open task", refusal)
        self.assertIn(f"build.py install {TICKET} T01", refusal)
        self.assertEqual(self.calls(), [])

    def test_a_checkout_with_no_package_manager_and_one_with_two_kinds_say_what_to_do(self):
        self.to_t02()
        refusal = self.refused("install", TICKET, "T02")
        self.assertIn("No package manager MACH can run is in use at the top of the ticket's checkout", refusal)
        self.assertIn("Nothing was installed", refusal)
        self.put(self.work, {"package.json": "{}", "go.mod": "module example.com/x\n"})
        refusal = self.refused("install", TICKET, "T02")
        self.assertIn("holds the manifests of more than one package manager (npm, go)", refusal)
        self.assertIn(f"build.py install {TICKET} <task> --manager npm", refusal)
        self.assertEqual(self.calls(), [])
        self.ok("install", TICKET, "T02", "--manager", "npm")
        self.assertEqual(self.calls()[0][0], "npm")

    def test_a_failed_install_says_so_and_records_nothing(self):
        self.node_project()
        self.to_t02()
        with mock.patch.dict(os.environ, {"STANDIN_FAILS": "1"}):
            refusal = self.refused("install", TICKET, "T02")
        self.assertIn("npm could not install left-pad@1.3.0", refusal)
        self.assertIn("run this again", refusal)
        self.assertIn("npm ERR! 404", refusal)
        self.assertFalse(any(t.get("installs") for t in self.state()["tasks"]))

    def test_the_install_counts_as_the_setup_for_the_files_it_leaves(self):
        import test_build_setup
        self.node_project()
        mixin = test_build_setup.SetupMixin()
        mixin.tmp = self.tmp
        mixin.setup_tools()
        self.to_t02(PLAN_WITH, "--setup-cmd", mixin.setup_cmd())
        self.assertEqual(len(mixin.ran_in()), 1)
        self.ok("install", TICKET, "T02")
        self.assertIsNone(build.ensure_setup(build.Cell(self.project, TICKET)), "the setup command does not install them again")
        self.put(self.work, {"app/invite.py": IMPL})
        self.ok("green", TICKET, "T02")
        self.assertEqual(len(mixin.ran_in()), 1)
        runs = self.state()["setup_runs"][str(self.work)]
        self.assertEqual(runs["by"], "build.py install for T02")


if __name__ == "__main__":
    unittest.main()
