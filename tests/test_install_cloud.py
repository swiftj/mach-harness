"""The installer in a sandboxed or cloud session: a GitHub CLI that is installed but could not reach GitHub's attestation
service, or was refused by it, counts as no GitHub CLI (bin/mach-installer and install.sh, same rule and words); a verification that
ran and failed is still refused. And the install's last lines say how to run the stations before Claude Code restarts.
No network and never a real gh: a fake gh on PATH, and the release served from a folder (tests/test_installer.py's harness)."""
import json
import re
import subprocess
import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import test_installer as ti  # noqa: E402

mach = ti.mach
REFUSED_SAYINGS = ("HTTP 403: Resource not accessible by integration (https://api.github.com/repos/o/r/attestations/sha256:abc)",
                   'Get "https://api.github.com/": dial tcp: lookup api.github.com: no such host',
                   "error connecting to api.github.com",
                   "HTTP 502: Bad Gateway")
FAILED_SAYINGS = ("✗ No attestations found for subject", "HTTP 404: Not Found", "verifying with issuer \"sigstore.dev\": failed to verify signature")


def fake_gh(folder: Path, exit_code: int, said: str) -> None:
    assert "'" not in said
    gh = folder / "gh"
    gh.write_text(f"#!/bin/sh\nprintf '%s\\n' '{said}' >&2\nexit {exit_code}\n", encoding="utf-8")
    gh.chmod(0o755)


class SameRuleTest(unittest.TestCase):
    def test_install_sh_has_the_same_words_and_pattern(self):
        script = (ti.ROOT / "install.sh").read_text(encoding="utf-8")
        self.assertIn(f'GH_REFUSED="{mach.GH_REFUSED}"', script)
        self.assertIn(f"GH_REFUSED_WORDS='{mach.GH_REFUSED_WORDS}'", script)

    def test_the_pattern_tells_the_two_apart(self):
        for said in REFUSED_SAYINGS:
            self.assertTrue(re.search(mach.GH_REFUSED_WORDS, said, re.I), said)
        for said in FAILED_SAYINGS:
            self.assertFalse(re.search(mach.GH_REFUSED_WORDS, said, re.I), said)


class ProgramProvenanceTest(ti.ProvenanceTest):
    """bin/mach-installer's prebuilt programs, through ProvenanceTest's setup (its own tests run in tests/test_installer.py)."""

    def test_a_gh_refused_by_github_is_the_same_as_no_gh(self):
        fake_gh(self.bin, 1, REFUSED_SAYINGS[0])
        code, out = self.mach("install")
        self.assertEqual(code, 0, out)
        self.assertTrue((self.project / mach.STUDIO_DEST).is_file())
        self.assertIn(f"checked against the release's checksum; its build provenance was not verified ({mach.GH_REFUSED})", self.note(out))

    def test_a_refused_gh_is_still_refused_when_provenance_is_required(self):
        fake_gh(self.bin, 1, REFUSED_SAYINGS[1])
        self.setenv(mach.REQUIRE_PROVENANCE_ENV, "1")
        code, out = self.mach("install")
        self.assertFalse((self.project / mach.STUDIO_DEST).exists())
        self.assertIn(f"could not be verified ({mach.GH_REFUSED}) and MACH_REQUIRE_PROVENANCE=1 requires it, so it was refused", self.note(out))

    def test_a_verification_that_ran_and_failed_is_still_refused(self):
        fake_gh(self.bin, 1, FAILED_SAYINGS[0])
        code, out = self.mach("install")
        self.assertFalse((self.project / mach.STUDIO_DEST).exists())
        self.assertIn("but its build provenance did not verify", self.note(out))


for _name in [name for name in dir(ti.ProvenanceTest) if name.startswith("test")]:
    setattr(ProgramProvenanceTest, _name, None)  # run once, in tests/test_installer.py


class SourceProvenanceTest(ti.SourceArchiveTest):
    """install.sh's source archive, through SourceArchiveTest's setup (its own tests run in tests/test_installer.py)."""

    def test_a_gh_refused_by_github_is_the_same_as_no_gh(self):
        fake_gh(self.bin, 1, REFUSED_SAYINGS[0])
        done = self.sh()
        self.assertEqual(done.returncode, 0, done.stderr)
        self.assertIn(f"its build provenance was not verified ({mach.GH_REFUSED}).", self.note(done))
        self.assertEqual(self.source_record()["checked"], f"checked against the release's checksum; its build provenance was not verified ({mach.GH_REFUSED})")

    def test_a_refused_gh_is_still_refused_when_provenance_is_required(self):
        fake_gh(self.bin, 1, REFUSED_SAYINGS[2])
        done = self.sh(MACH_REQUIRE_PROVENANCE="1")
        self.assert_refused(done, f"its build provenance could not be verified ({mach.GH_REFUSED}) and MACH_REQUIRE_PROVENANCE=1 requires it, so it was refused")

    def test_a_verification_that_ran_and_failed_is_still_refused(self):
        fake_gh(self.bin, 1, FAILED_SAYINGS[1])
        done = self.sh()
        self.assert_refused(done, "but its build provenance did not verify")


for _name in [name for name in dir(ti.SourceArchiveTest) if name.startswith("test")]:
    setattr(SourceProvenanceTest, _name, None)


class NextStepsTest(ti.Base):
    def test_the_install_names_the_run_script_for_a_session_that_cannot_restart(self):
        subprocess.run(["git", "init", "-q", "-b", "main"], cwd=str(self.project), check=True)
        code, out = self.mach("install")
        self.assertEqual(code, 0, out)
        script = self.project.resolve() / ".claude" / "skills" / "mach" / "scripts" / "run.py"
        self.assertTrue(script.is_file())
        line = next(line for line in out.splitlines() if line.startswith("Until Claude Code is restarted"))
        self.assertEqual(line, f"Until Claude Code is restarted, the stations can be run directly as scripts, for example:  python3 {script} doctor")
        self.assertNotIn("—", line)
        manifest = json.loads((self.project / mach.MANIFEST).read_text())
        self.assertIn(".claude/skills/mach/scripts/models.py", manifest["files"], "the new script is installed with the others")


if __name__ == "__main__":
    unittest.main()
