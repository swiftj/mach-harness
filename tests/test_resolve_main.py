"""Tests for 0.31.0: the builder resolves a conflict with main (build.py resolve-main).

Each of the four sources of a conflict with main (the build station's start and revision, the merge station's renumbering,
its meeting point and its revalidation) records cell.json's main_conflict; the routing sheet then names the builder's own
step, `resolve-main`, which uses no round. `resolve-main` starts the merge and leaves the conflict; `--done` refuses while a
marker is left, the spec changes, a file neither side changed is touched or the tests fail, then commits it; `--abort` puts
the branch back exactly. Only when the builder says it cannot (`--cannot`) does the ticket stop for a person, and then
"Let the builder try again" is offered first and recommended, with the person's guidance. Real git repositories in temporary folders."""

import io
from native_build import build_main  # the build station: build.py, or the native program when MACH_STATION_NATIVE names it
import json
import re
import sys
import unittest
from contextlib import redirect_stderr, redirect_stdout
from pathlib import Path

from test_build import ROOT, SPEC_NAME, git, build
from test_build_on_main import MainBase, TICKET

sys.path.insert(0, str(ROOT / "skills" / "run" / "scripts"))
import act  # noqa: E402
import decide  # noqa: E402
import run  # noqa: E402

CELL_GREET = "def greet():\n    return 'hi'\n\n\ndef cell_extra():\n    return 1\n"
MAIN_GREET = "def greet():\n    return 'hi'\n\n\ndef main_extra():\n    return 2\n"
BOTH_GREET = "def greet():\n    return 'hi'\n\n\ndef cell_extra():\n    return 1\n\n\ndef main_extra():\n    return 2\n"
CELL_TEST = "import unittest\nfrom app.greet import cell_extra\n\nclass C(unittest.TestCase):\n    def test_cell_extra(self):\n        self.assertEqual(cell_extra(), 1)\n"
MAIN_TEST = "import unittest\nfrom app.greet import main_extra\n\nclass M(unittest.TestCase):\n    def test_main_extra(self):\n        self.assertEqual(main_extra(), 2)\n"
BY_HAND = ("by hand", "A person merges", "a person merges", "A person must merge", "a person must merge")


def lifecycle(cellroot):
    path = cellroot / "lifecycle.jsonl"
    return [json.loads(line) for line in path.read_text().splitlines()] if path.is_file() else []


class ResolveBase(MainBase):
    def conflict_at_start(self):
        """A groomed ticket whose branch and main both add app/greet.py, each with its own function and test."""
        self.groom()
        self.put(self.work, {"app/greet.py": CELL_GREET, "tests/test_cell_extra.py": CELL_TEST})
        git(self.work, "add", "-A")
        git(self.work, "commit", "-qm", "cell work")
        main_head = self.main_commit({"app/greet.py": MAIN_GREET, "tests/test_main_extra.py": MAIN_TEST})
        self.audit_report()
        before = self.head()
        self.refused("start", TICKET)
        return before, main_head

    def resolve(self, *flags):
        return self.ok("resolve-main", TICKET, *flags)

    def merging(self):
        return git(self.work, "rev-parse", "-q", "--verify", "MERGE_HEAD").returncode == 0

    def walk(self):
        return decide.main([TICKET], self.project, config={}, next_step=lambda ticket: self.next_step())


class StartConflictTest(ResolveBase):
    def test_the_builder_resolves_a_conflict_at_start_end_to_end(self):
        before, main_head = self.conflict_at_start()
        step = self.next_step()
        self.assertEqual((step["action"], step["stop"], step["agent_type"].endswith("builder")), ("resolve-main", False, True))
        # Start: the merge is under way and the conflict is left for the builder, with each side's history.
        started = self.resolve()
        self.assertEqual((started["status"], started["resumed"], started["uses_a_round"]), ("RESOLVING", False, False))
        [entry] = [item for item in started["files"] if item["file"] == "app/greet.py"]
        self.assertTrue(entry["main_changed"] and entry["ticket_changed"])
        self.assertIn("main work", " ".join(entry["main_changed"]))
        self.assertIn("cell work", " ".join(entry["ticket_changed"]))
        self.assertEqual(started["finish"], f"build.py resolve-main {TICKET} --done")
        self.assertTrue(self.merging())
        self.assertIn("<<<<<<<", (self.work / "app/greet.py").read_text())
        resolving = self.cell()["main_conflict"]["resolving"]
        self.assertEqual((resolving["by"], resolving["main_commit"], resolving["branch_commit"], resolving["files"]),
                         ("builder", main_head, before, ["app/greet.py"]))
        # Safe to run again: it resumes the same merge, and the line names the same step.
        self.assertTrue(self.resolve()["resumed"])
        self.assertEqual(self.next_step()["action"], "resolve-main")
        # Finish refuses with markers left.
        self.assertIn("Conflict markers are still in app/greet.py", self.refused("resolve-main", TICKET, "--done"))
        # ... with the slice spec changed.
        spec = self.work / "specs" / "slices" / SPEC_NAME
        original = spec.read_text()
        self.put(self.work, {"app/greet.py": BOTH_GREET})
        spec.write_text(original + "\nOne more line.\n")
        self.assertIn("changes the slice spec", self.refused("resolve-main", TICKET, "--done"))
        spec.write_text(original)
        # ... with the tests failing, naming the test: main's work deleted to make the conflict go away.
        self.put(self.work, {"app/greet.py": CELL_GREET})
        failing = self.refused("resolve-main", TICKET, "--done")
        self.assertIn("The tests fail on the resolved merge", failing)
        self.assertIn("test_main_extra", failing)
        self.assertTrue(self.merging(), "nothing is committed while it is refused")
        # Both sides kept, and a third file neither side changed (fitting them together may need one): committed with the station's
        # usual message, the third file named, and the record cleared.
        self.put(self.work, {"app/greet.py": BOTH_GREET, "README.md": "# Sample\n\ngreet() has both extras.\n"})
        done = self.resolve("--done")
        self.assertEqual((done["status"], done["files"], done["tests"]["passed"], done["uses_a_round"]), ("RESOLVED", ["app/greet.py"], True, False))
        self.assertEqual(done["extra_files"], ["README.md"])
        self.assertIn("the resolution changed README.md, which neither main nor this ticket had changed", done["extra_files_note"])
        self.assertFalse(self.merging())
        self.assertEqual(self.log()[0], f"Merge main into feature/{TICKET} before building [{TICKET}]")
        self.assertEqual(git(self.work, "log", "-1", "--format=%P").stdout.split(), [before, main_head])
        cell = self.cell()
        self.assertNotIn("main_conflict", cell)
        self.assertEqual((cell["main_resolution"]["merge_commit"], cell["main_resolution"]["files"]), (self.head(), ["app/greet.py"]))
        [merge] = self.state()["main_merges"]
        self.assertEqual((merge["by"], merge["when"], merge["main_commit"], merge["branch_commit"], merge["merge_commit"], merge["tests_after"]["passed"]),
                         ("builder", "start", main_head, before, self.head(), True))
        self.assertEqual((merge["extra_files"], cell["main_resolution"]["extra_files"]), (["README.md"], ["README.md"]))
        gates = [r["data"] for r in lifecycle(self.cellroot) if r.get("type") == "gate.evaluated" and r["data"].get("gate") == "build.resolve-main"]
        self.assertEqual(gates[-1]["outcome"], "pass")
        self.assertTrue(gates[-1]["resolved_by_builder"])
        # The build goes on from the merge, as after a person's resolution: no round used, the merge recorded once.
        self.assertEqual(self.next_step()["action"], "build")
        started = self.ok("start", TICKET)
        self.assertIn("The builder brought the branch up to date with main and resolved the conflict in app/greet.py", started["synced_with_main"])
        state = self.state()
        self.assertEqual((state["loop"], len(state["main_merges"]), state["main_merges"][0]["by"]), (0, 1, "builder"))
        self.assertEqual(state["baseline"], self.head())
        entered = [r["data"] for r in lifecycle(self.cellroot) if r.get("type") == "station.entered" and r.get("station") == "build"]
        self.assertTrue(entered[-1]["synced_with_main"] and entered[-1]["resolved_by_builder"])
        self.assertNotIn("main_resolved", self.cell())

    def test_abort_restores_the_branch_exactly(self):
        before, _ = self.conflict_at_start()
        self.resolve()
        self.put(self.work, {"app/greet.py": BOTH_GREET, "app/stray.py": "X = 1\n"})
        backed = self.resolve("--abort")
        self.assertEqual((backed["status"], backed["restored"], backed["head"]), ("BACKED_OUT", True, before[:12]))
        self.assertFalse(self.merging())
        self.assertEqual(self.head(), before)
        self.assertEqual((self.work / "app/greet.py").read_text(), CELL_GREET)
        self.assertNotIn("resolving", self.cell()["main_conflict"], "the conflict stays recorded; the resolution does not")
        self.assertEqual(self.next_step()["action"], "resolve-main")

    def test_it_refuses_uncommitted_changes_and_a_ticket_with_no_conflict(self):
        self.conflict_at_start()
        self.put(self.work, {"app/loose.py": "Y = 2\n"})
        self.assertIn("uncommitted changes (app/loose.py)", self.refused("resolve-main", TICKET))
        self.assertFalse(self.merging())
        (self.work / "app/loose.py").unlink()
        self.resolve()
        self.put(self.work, {"app/greet.py": BOTH_GREET})
        self.resolve("--done")
        self.assertIn("No conflict with the main branch is recorded", self.refused("resolve-main", TICKET))

    def test_when_the_builder_cannot_a_person_decides_and_the_builder_is_offered_first(self):
        before, _ = self.conflict_at_start()
        self.resolve()
        stopped = self.resolve("--cannot", "FR-01 says invitations expire after 7 days; main now keeps them forever.")
        self.assertEqual(stopped["status"], "STOPPED")
        self.assertEqual((self.head(), self.merging()), (before, False))
        step = self.next_step()
        self.assertEqual((step["action"], step["needs"]), ("stop", "main-conflict"))
        self.assertIn("main now keeps them forever", step["reason"])
        [item] = self.walk()["tickets"]
        self.assertEqual(item["state"], "main-conflict")
        keys = [option["key"] for option in item["options"]]
        self.assertEqual(keys, ["resolve-main", "run", "replan", "park", "abandon"])
        first, mine = item["options"][0], item["options"][1]
        self.assertEqual((first["label"], first["recommended"], first["do"], first["takes"]), ("Let the builder try again", True, True, ["guidance"]))
        self.assertEqual(first["does"], "The builder tries again with its earlier reason and what the person says to do: it merges the main branch "
                                        "into the ticket's branch, resolves the conflict keeping both changes, and runs the tests. The ticket is then "
                                        "verified and reviewed again.")
        self.assertNotIn("main now keeps them forever", item["situation"]["summary"], "the builder's reason is said once, as its words")
        self.assertEqual((mine["label"], mine["recommended"]), ("I resolved it: carry on", False))
        self.assertIn("main now keeps them forever", item["situation"]["conflict"]["builder_said"])
        words = " ".join([item["situation"]["summary"], step["reason"]] + [o["label"] + " " + o["does"] for o in item["options"]])
        for phrase in BY_HAND:
            self.assertNotIn(phrase, words)
        # The person lets the builder try again, through decide do, as the terminal and the Factory Floor both do.
        calls = []

        def station(name, argv):
            calls.append((name, list(argv)))
            out, err = io.StringIO(), io.StringIO()
            with redirect_stdout(out), redirect_stderr(err):
                code = build_main(build, ["--project", str(self.project), *argv])
            return code, out.getvalue(), err.getvalue()

        words = "Keep main's forever rule; the 7-day expiry moves to a flag."
        result = act.main(TICKET, "resolve-main", self.project, report=lambda ticket: self.walk(), by="Sam Rivera", via="floor", station=station,
                          line=lambda: None, carry_on=lambda: {"supervisor": "none", "why_not": "No Factory supervisor runs here."}, guidance=words)
        self.assertTrue(result["done"])
        self.assertEqual(calls, [("build", ["resolve-main", TICKET, "--again", "--by=Sam Rivera", "--via=floor", f"--guidance={words}"])])
        self.assertIn("let the builder resolve", result["now"])
        conflict = self.cell()["main_conflict"]
        self.assertNotIn("builder_stopped", conflict)
        self.assertEqual((conflict["asked_again"]["by"], conflict["asked_again"]["guidance"]), ("Sam Rivera", "resolve-main-guidance.md"))
        self.assertIn(words, (self.cellroot / "resolve-main-guidance.md").read_text())
        step = self.next_step()
        self.assertEqual(step["action"], "resolve-main")
        self.assertIn("Earlier you said it could not be resolved without changing what the spec asks: FR-01 says", step["prompt"])
        self.assertIn(str(self.cellroot / "resolve-main-guidance.md"), step["prompt"])
        self.assertIn("The person's words say what to change in the work.", step["prompt"])
        self.assertEqual(self.walk()["tickets"], [])


class RevisionConflictTest(ResolveBase):
    def test_a_conflict_at_revise_is_resolved_and_the_revision_starts_from_it(self):
        self.built()
        built_head = self.head()
        main_head = self.main_commit({"README.md": "# Sample\n\nmain side\n"})
        findings = self.findings()
        self.refused("revise", TICKET, "--findings", findings)
        (self.cellroot / "review").mkdir(exist_ok=True)
        (self.cellroot / "review" / "decision.json").write_text(json.dumps({"outcome": "REJECTED", "head": built_head, "findings": findings}))
        self.assertEqual(self.next_step()["action"], "resolve-main")
        self.resolve()
        self.put(self.work, {"README.md": "# Sample\n\nAdmins can invite teammates.\n\nmain side\n"})
        done = self.resolve("--done")
        self.assertEqual(done["status"], "RESOLVED")
        self.assertEqual(self.log()[0], f"Merge main into feature/{TICKET} before revision 1 [{TICKET}]")
        self.assertEqual(self.state()["loop"], 0, "resolving uses no round")
        step = self.next_step()
        self.assertEqual((step["action"], step["findings"]), ("revise", str(Path(findings).resolve())))
        revising = self.ok("revise", TICKET, "--findings", findings)
        self.assertEqual(revising["loop"], 1)
        self.assertIn("The builder brought the branch up to date", revising["synced_with_main"])
        builder = [merge for merge in self.state()["main_merges"] if merge.get("by") == "builder"]
        self.assertEqual([(m["main_commit"], m["branch_commit"]) for m in builder], [(main_head, built_head)], "recorded once")


class WordsTest(unittest.TestCase):
    def test_no_sentence_for_this_state_tells_a_person_to_merge_by_hand(self):
        texts = [decide.SUMMARY["main-conflict"], act.WAITING_FOR["main-conflict"], run.NEEDS_TEXT["main-conflict"]]
        for name in ("skills/build/scripts/build.py", "skills/merge/scripts/merge.py", "skills/run/scripts/decide.py", "skills/run/scripts/run.py",
                     "skills/run/scripts/explain.py", "skills/run/SKILL.md", "skills/build/SKILL.md", "agents/builder.md"):
            for line in (ROOT / name).read_text(encoding="utf-8").splitlines():
                for sentence in re.split(r"(?<=[.;!?])\s+", line):
                    lowered = sentence.lower()
                    if "conflict" in lowered and "main" in lowered and "adr" not in lowered:
                        texts.append(sentence)
        for text in texts:
            for phrase in BY_HAND:
                self.assertNotIn(phrase, text, text[:200])


if __name__ == "__main__":
    unittest.main()
