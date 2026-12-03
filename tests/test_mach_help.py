"""`/mach help`: the commands a person can type after /mach, since Claude Code's menu shows nothing of what follows it."""

import io
import json
import re
import sys
import tempfile
import unittest
from contextlib import redirect_stderr, redirect_stdout
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT / "skills" / "run" / "scripts"))
import commands  # noqa: E402
import run  # noqa: E402

SKILL = (ROOT / "skills" / "run" / "SKILL.md").read_text(encoding="utf-8")


def said(*argv):
    out, err = io.StringIO(), io.StringIO()
    with redirect_stdout(out), redirect_stderr(err):
        code = run.main(list(argv))
    return code, out.getvalue(), err.getvalue()


class HelpTest(unittest.TestCase):
    def test_it_lists_every_group_in_plain_words_and_works_outside_a_mach_project(self):
        with tempfile.TemporaryDirectory() as folder:
            code, out, err = said("--project", folder, "help")
        self.assertEqual(code, 0, err)
        for group in commands.GROUPS:
            self.assertIn(group["title"], out)
            for command, what in group["commands"]:
                self.assertIn(command, out)
                self.assertIn(what, out)
        self.assertIn("/mach-intent", out)
        self.assertTrue(out.rstrip().endswith(commands.CLOSING))

    def test_a_word_narrows_the_list_and_an_unknown_word_shows_all_of_it(self):
        code, out, _ = said("help", "adr")
        self.assertEqual(code, 0)
        self.assertIn("/mach adr baseline", out)
        self.assertNotIn("/mach factory", out)
        self.assertNotIn("Other MACH commands", out)
        code, out, _ = said("help", "no-such-word")
        self.assertIn("/mach factory", out)

    def test_the_same_list_as_data(self):
        code, out, _ = said("help", "--json")
        data = json.loads(out)
        self.assertEqual([group["title"] for group in data["groups"]], [group["title"] for group in commands.GROUPS])
        self.assertEqual(data["groups"][0]["commands"][0], {"command": "/mach", "does": commands.GROUPS[0]["commands"][0][1]})

    def test_every_command_listed_is_one_the_run_skill_knows(self):
        hint = re.search(r'^argument-hint: "(.*)"$', SKILL, re.MULTILINE).group(1)
        for group in commands.GROUPS:
            for command, _ in group["commands"]:
                words = command.split()[1:]
                for word in (w for w in words if re.fullmatch(r"[a-z][a-z-]*", w)):
                    self.assertTrue(word in hint or f"`{word}" in SKILL or f" {word}" in SKILL, f"{command}: the run skill does not name '{word}'")
        self.assertIn("help [<word>]", hint)
        self.assertIn("`RUN help`", SKILL)

    def test_the_wording_rules_hold_and_abandon_is_never_offered(self):
        text = commands.as_text()
        self.assertNotIn("—", text)
        for word in ("abandon", "engine", "light path", " cell"):
            self.assertNotIn(word, text.lower())
        for group in commands.GROUPS:
            for _, what in group["commands"]:
                self.assertTrue(what.endswith("."), what)
                self.assertLessEqual(len(what), 100, what)


if __name__ == "__main__":
    unittest.main()
