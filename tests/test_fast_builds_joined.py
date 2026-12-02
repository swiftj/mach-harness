"""0.36.0, the three parts joined on the shape of the project that was slow: a Makefile whose `test` runs Gradle with --rerun and
then the Python tests.

The build station, the audit's check of slow commands and the run side's time lines each use their own code. Gradle is a stand-in
script that writes one line each time it is called, so the test can count how often the whole suite really ran.
"""

import json
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT / "tests"))
for station in ("audit", "run"):
    sys.path.insert(0, str(ROOT / "skills" / station / "scripts"))
import slow_commands  # noqa: E402
import timing  # noqa: E402
from test_fast_builds import FastBase  # noqa: E402

GRADLEW = "#!/bin/sh\necho \"$@\" >> \"$(dirname \"$0\")/gradle-calls.log\"\n"
MAKEFILE = f"test:\n\t./gradlew :mock-range-service:test --rerun\n\t{sys.executable} -m unittest discover -s tests\n"


class SlowGradleProjectTest(FastBase):
    def sample_project(self):
        super().sample_project()
        self.put(self.project, {"Makefile": MAKEFILE, "gradlew": GRADLEW, "settings.gradle": "", ".gitignore": ".factory/\n__pycache__/\ngradle-calls.log\n"})
        (self.project / "gradlew").chmod(0o755)
        self.commit_main()

    def whole_runs(self):
        log = self.work / "gradle-calls.log"
        return len(log.read_text().splitlines()) if log.is_file() else 0

    def test_a_slow_suite_runs_at_the_checkpoints_and_the_person_is_told_where_the_time_went(self):
        self.config(build={"commands": {"test": "make test"}})
        # The audit and the doctor say what makes every run slow, and what to write.
        found = slow_commands.findings("make test", self.project)
        self.assertEqual(len(found), 1, found)
        self.assertIn("--rerun", json.dumps(found[0]))
        self.ready()
        started = self.ok("start", "LOCAL-001")
        self.assertEqual(self.state()["suite_mode"], "checkpoints")
        self.assertTrue(self.state()["focused"]["python"]["trusted"])
        self.assertIn("estimate", self.state())
        self.assertIn("tasks", json.dumps(started))
        at_start = self.whole_runs()
        self.assertGreaterEqual(at_start, 1, "the baseline is the whole suite")
        # A suite as slow as theirs (4 minutes), last run a moment ago: the five tasks are judged by the ticket's own tests.
        self.slow_suite(seconds=240.0)
        self.build_through("T05")
        self.assertEqual(self.whole_runs(), at_start, "no task paid for the whole suite")
        self.assertEqual([self.scope(task) for task in ("T01", "T02", "T03", "T04", "T05")],
                         ["new tests only", "the ticket's tests", "new tests only", "the ticket's tests", "the ticket's tests"])
        # The finish is a checkpoint: the whole suite, once.
        self.ok("finish", "LOCAL-001")
        self.assertEqual(self.whole_runs(), at_start + 1)
        # The old way, on the same work, is the whole suite at every step.
        report = json.loads((self.cellroot / "build-report.json").read_text())
        self.assertEqual(report["timing"]["whole_suite_runs"], self.state()["whole_suite"]["runs"])
        self.assertGreaterEqual(report["timing"]["focused_runs"], 5)
        # The run side reads the same files and says where the time went.
        facts = timing.facts(self.cellroot)
        said = json.dumps(facts)
        self.assertIn("whole", said)
        self.assertNotIn("—", said)

    def test_the_old_way_is_still_there_for_a_project_that_asks_for_it(self):
        self.config(build={"commands": {"test": "make test"}, "suite": "every-task"})
        self.ready()
        self.ok("start", "LOCAL-001")
        at_start = self.whole_runs()
        self.slow_suite(seconds=240.0)
        self.build_through("T05")
        self.assertGreaterEqual(self.whole_runs(), at_start + 3, "every green and done ran the whole suite")
