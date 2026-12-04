"""A station that loads another skill's script finds it under the folder name MACH installs it with.

In this repository the skills are `skills/<name>/`. Installed in a project they are `.claude/skills/mach-<name>/`,
except the run skill, which is `/mach` and lives in `.claude/skills/mach/`. A lookup that names a folder the installer
never writes works here and fails in every installed project, so this reads every lookup in the stations.
"""
import re
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
SKILLS = ROOT / "skills"

# for name in ("mach-intent", "intent"):
TUPLE = re.compile(r'for \w+ in \(\s*"([a-z-]+)"\s*,\s*"([a-z-]+)"\s*\)')
# (skills / "mach-intent", skills / "intent")   and   (SKILL_DIR.parent / "mach", SKILL_DIR.parent / "run")
PATHS = re.compile(r'\(\s*[\w.]+ / "([a-z-]+)"\s*,\s*[\w.]+ / "([a-z-]+)"\s*\)')


def installed_name(skill: str) -> str:
    """The folder the installer writes a skill to (bin/mach-installer, project_name)."""
    return "mach" if skill == "run" else f"mach-{skill}"


class SiblingSkillsTest(unittest.TestCase):
    def lookups(self):
        names = {path.name for path in SKILLS.iterdir() if path.is_dir()}
        for script in sorted(SKILLS.glob("*/scripts/*.py")):
            text = script.read_text(encoding="utf-8")
            for pattern in (TUPLE, PATHS):
                for match in pattern.finditer(text):
                    first, second = match.groups()
                    if first.startswith("mach") or second.startswith("mach"):
                        yield script.relative_to(ROOT), text.count("\n", 0, match.start()) + 1, first, second, names

    def test_every_lookup_names_the_folder_the_installer_writes(self):
        seen = 0
        for script, line, first, second, names in self.lookups():
            seen += 1
            with self.subTest(script=str(script), line=line):
                pair = {first, second}
                source = next((name for name in pair if name in names and installed_name(name) in pair), None)
                self.assertIsNotNone(source, f"{script}:{line} looks in {first!r} and {second!r}: one must be a skill in skills/ "
                                             "and the other the folder the installer writes it to")
        self.assertGreater(seen, 5, "the lookups were not found; the patterns in this test no longer match the stations")

    def test_the_merge_station_finds_the_run_skill_installed(self):
        text = (SKILLS / "merge" / "scripts" / "merge.py").read_text(encoding="utf-8")
        self.assertIn('for name in ("mach", "run"):', text)


if __name__ == "__main__":
    unittest.main()
