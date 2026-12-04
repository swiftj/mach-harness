"""Every name a MACH program uses in a function's annotations is defined in that file.

Python before 3.14 evaluates annotations when the function is defined, so a name that was never imported (`Any`, say)
stops the whole program at start on those versions, while a newer Python, which reads annotations lazily, runs it and its
tests without a word. MACH supports Python 3.9, and the suite may run on a newer one: this reads the source instead.
"""

import ast
import builtins
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
PROGRAMS = [ROOT / "bin" / "mach-installer", *sorted(ROOT.glob("skills/*/scripts/*.py")), *sorted(ROOT.glob("tests/*.py"))]


def defined(tree):
    names = set(dir(builtins))
    for node in ast.walk(tree):
        if isinstance(node, (ast.Import, ast.ImportFrom)):
            names.update((alias.asname or alias.name).split(".")[0] for alias in node.names)
        elif isinstance(node, (ast.FunctionDef, ast.AsyncFunctionDef, ast.ClassDef)):
            names.add(node.name)
        elif isinstance(node, ast.Name) and isinstance(node.ctx, ast.Store):
            names.add(node.id)
    return names


def annotations(tree):
    for node in ast.walk(tree):
        if isinstance(node, (ast.FunctionDef, ast.AsyncFunctionDef)):
            args = node.args
            every = [*args.posonlyargs, *args.args, *args.kwonlyargs, args.vararg, args.kwarg]
            for found in [a.annotation for a in every if a is not None and a.annotation is not None] + ([node.returns] if node.returns else []):
                yield node, found


class AnnotationsResolveTest(unittest.TestCase):
    def test_every_annotation_name_is_defined_in_its_file(self):
        missing = []
        for path in PROGRAMS:
            tree = ast.parse(path.read_text(encoding="utf-8"))
            if any(isinstance(n, ast.ImportFrom) and n.module == "__future__" and any(a.name == "annotations" for a in n.names) for n in tree.body):
                continue
            known = defined(tree)
            for function, found in annotations(tree):
                for name in ast.walk(found):
                    if isinstance(name, ast.Name) and name.id not in known:
                        missing.append(f"{path.relative_to(ROOT)}:{function.lineno} {function.name}: {name.id}")
        self.assertEqual(missing, [], "these stop the program at start on Python 3.9 to 3.13")


if __name__ == "__main__":
    unittest.main()
