package build

import (
	"regexp"
	"strings"
	"testing"

	"mach/station/internal/pyjson"
)

// Part A's functions of text alone, against build.py on the same inputs.

var awkwardNumbers = []any{nil, true, false, int64(0), int64(1), 0.4, 0.5, 1.5, 2.5, int64(59), 89.4, 89.5, 90.0, int64(119), 5399.0, int64(5400),
	5430.0, 7200.0, 7260.4, 86399.9, -3.0, "12", 1e9}

func TestDurationAndMoreTimeArePythons(t *testing.T) {
	var goWords, goMore []any
	for _, n := range awkwardNumbers {
		goWords = append(goWords, DurationWords(n))
	}
	for _, limit := range []any{int64(300), 900.0, int64(1), true, 0.1} {
		for _, last := range awkwardNumbers {
			if s, ok := last.(string); ok && s != "" {
				continue
			}
			value := limit
			goMore = append(goMore, func() any {
				var out any
				if err := Catch(func() error { out = MoreTime(value, last); return nil }); err != nil {
					return "error"
				}
				return out
			}())
		}
	}
	py := pyAnswer(t, `
words = [build.duration_words(n) for n in data["numbers"]]
more = []
for limit in data["limits"]:
    for last in data["numbers"]:
        if isinstance(last, str):
            continue
        try:
            more.append(build.more_time(limit, last))
        except Exception:
            more.append("error")
out([words, more])
`, map[string]any{"numbers": awkwardNumbers, "limits": []any{300, 900.0, 1, true, 0.1}})
	same(t, "duration_words and more_time", []any{goWords, goMore}, py)
}

func TestPyFloatIsPythons(t *testing.T) {
	inputs := []string{"", " 1.5 ", "1_000.5", "1__0", "_1", "1_", ".5", "5.", ".", "1e3", "1E-3", "1e", "e3", "+1.5", "-0", "--1", "inf", "-Infinity",
		"nan", "NaN", "0x1p3", "1.5.2", "١٢٣", "1 2", " 1.25 ", "12abc", "0.000", "3.1415926535897932384626", "1e400", "1_2.3_4e1_0"}
	var got []any
	for _, s := range inputs {
		f, ok := pyFloat(s)
		if !ok {
			got = append(got, "error")
		} else {
			got = append(got, pyjson.PyRepr(f))
		}
	}
	py := pyAnswer(t, `
res = []
for s in data:
    try:
        res.append(repr(float(s)))
    except ValueError:
        res.append("error")
out(res)
`, inputs)
	same(t, "float()", got, py)
}

var faultTexts = []string{
	"", "all fine", "sh: 1: pytest: not found", "/bin/sh: line 3: jest: command not found", "make: *** [test] Error 127",
	"make[2]: *** [all] Error 127\nmore", "zsh:1: no such file", "bash: line 1: x: No such file or directory\n\n", "env: node: No such file or directory  \nnext",
	"Error: Cannot find module 'vitest'", "code: 'ERR_MODULE_NOT_FOUND'", "xERR_MODULE_NOT_FOUND", "éERR_MODULE_NOT_FOUND", "ERR_MODULE_NOT_FOUNDé",
	"Error 1270", "éError 127", "_Error 127", "Error 127é", "x\nError 127\ny", "E   ModuleNotFoundError: No module named 'app'",
	"ModuleNotFoundError: No module named x", "  ModuleNotFoundError: No module named x", "make[1]: foo: not found", "./run.sh: 4: ./x: not found",
	"head\nmake: line 2: a: b: No such file or directory \t\nnext line\nlast", strings.Repeat("word ", 100) + "command not found " + strings.Repeat("x ", 200),
	"Ran 0 tests in 0.0s", "NO TESTS RAN", "collected 0 ıtems", "collected 0 İtems", "xRan 0 tests", "Ran 0 testsé", "no test files", "No test fıles found",
	"runnıng 0 tests", "no tests to run", "No tests found", "ok\nRAN 0 TESTS\n", "collected 0 ITEMS",
}

func TestEnvironmentFaultAndNoTestsArePythons(t *testing.T) {
	var got []any
	for _, text := range faultTexts {
		for _, code := range []int64{1, 127} {
			got = append(got, EnvironmentFault(pyjson.M("passed", false, "exit_code", code, "output", text)))
		}
		got = append(got, EnvironmentFault(pyjson.M("passed", false, "output", "", "output_tail", text)))
		got = append(got, NoTestsRe.MatchString(text), NothingRanRe.MatchString(text))
	}
	py := pyAnswer(t, `
res = []
for text in data:
    for code in (1, 127):
        res.append(build.environment_fault({"passed": False, "exit_code": code, "output": text}) or "")
    res.append(build.environment_fault({"passed": False, "output": "", "output_tail": text}) or "")
    res.append(bool(build.NO_TESTS_RE.search(text)))
    res.append(bool(build.NOTHING_RAN_RE.search(text)))
out(res)
`, faultTexts)
	same(t, "environment_fault, NO_TESTS_RE, NOTHING_RAN_RE", got, py)
}

var fileNames = []string{"tests/test_a.py", "test_a.py", "a_test.py", "tests/a_test.pyc", "test_a.py\n", "x/test_/y.py", "src/test/java/a/B.java",
	"src/main/java/a/BTest.java", "a/BTests.kt", "a/BIT.java", "a/BSpec.groovy", "a/Helper.java", "web/a.test.ts", "web/a.spec.mjs", "web/__tests__/x/y.jsx",
	"web/a.test.ts\n", "pkg/a_test.go", "crate/tests/it.rs", "tests/it.rs", "spec/a_spec.rb", "a.test.c", "Foo.cs", "FooTest.swift", "dir/", "README.md",
	"app/x.py", "requirements.txt", "requirements-dev.in", "sub/requirements_x.txt", "requirements.txt\n", "node_modules/a/package.json",
	"a/vendor/go.mod", "x/.venv/y/setup.py", "package.json", "pkg/package-lock.json", "venv/pyproject.toml", "myvenv/pyproject.toml", "Cargo.lock"}

func TestFilePatternsArePythons(t *testing.T) {
	type pattern struct {
		name string
		re   *regexp.Regexp
	}
	patterns := []pattern{{"TEST_FILE_RE", TestFileRe}, {"JVM_FILE_RE", JvmFileRe}, {"JVM_NAME_RE", JvmNameRe}, {"JS_TEST_RE", JsTestRe},
		{"GO_TEST_RE", GoTestRe}, {"RUST_TEST_RE", RustTestRe}, {"TEST_NAME_RE", TestNameRe}, {"VENDORED_RE", VendoredRe}}
	var got []any
	var names []any
	for _, p := range patterns {
		names = append(names, p.name)
		for _, name := range fileNames {
			got = append(got, p.re.MatchString(name))
		}
	}
	for _, name := range fileNames {
		got = append(got, IsDependencyFile(name))
	}
	py := pyAnswer(t, `
res = []
for pattern in data["patterns"]:
    for name in data["names"]:
        res.append(bool(getattr(build, pattern).search(name)))
for name in data["names"]:
    res.append(build.is_dependency_file(name))
out(res)
`, map[string]any{"patterns": names, "names": fileNames})
	same(t, "the file patterns", got, py)
}

var jvmTexts = []string{"class A { @Test void a() {} }", "class A { @Testing void a() {} }", "class A { @Testé void a() {} }", "abstract class A { @Test void a() {} }",
	"xabstract class A { @Test }", "class A extends TestCase {}", "class A extendsTestCase {}", "éextends TestCase", "class A : StringSpec({})",
	"class A : FunSpec ( {", "public @ParameterizedTest", "@TestFactory\n", "@RepeatedTest(3)", "nothing", "abstract\nclass X { @Test }", "abstract classy { @Test }"}

func TestJvmMarksArePythons(t *testing.T) {
	var got []any
	for _, text := range jvmTexts {
		got = append(got, JvmMarkRe.MatchString(text), JvmAbstractRe.MatchString(text))
	}
	py := pyAnswer(t, `
out([v for text in data for v in (bool(build.JVM_MARK_RE.search(text)), bool(build.JVM_ABSTRACT_RE.search(text)))])
`, jvmTexts)
	same(t, "JVM_MARK_RE, JVM_ABSTRACT_RE", got, py)
}

var globCases = []string{"scripts/**/*.test.ts", "scripts/*.test.ts", "scripts/", "Makefile", "**/Makefile", "tests/test_[ab].py", "./tests/*.py",
	"  tests/x.py  ", "tests/test_[!ab].py", "a[]b].py", "a[!]*", "a[", "a[b", "a[]", "[a-c]x", "[c-a]x", "x[-a]", "x[a-]", "x[\\]", "**", "**/", "a/**/b",
	"a**b", "?.py", "a+b.py", "a.b", "a b/c", "é/*.py", "a[é-ü]", "dir/sub/", "a#b~c&d", "[]", "[!]", "x[^a]y", "a[a-c-e]", "t?st/**/*_test.go", "a$b", "a^b"}

var globNames = []string{"scripts/a.test.ts", "scripts/x/y/a.test.ts", "scripts/x/a.test.ts", "scripts/x/a.py", "Makefile", "sub/Makefile", "tests/test_b.py",
	"tests/a.py", "tests/x.py", "tests/test_c.py", "a]b].py", "ab].py", "a]x", "a]", "a[", "a[b", "bx", "-x", "ax", "x-", "x\\", "anything/at/all", "",
	"a/b", "a/x/y/b", "ab", "a/b/c/b", "x.py", "a+b.py", "a.b", "axb", "a b/c", "é/x.py", "aé", "aü", "aĀ", "dir/sub/x", "dir/sub", "a#b~c&d", "x^y", "xay",
	"xby", "ac", "a-", "ae", "test/q/r_test.go", "tost/r_test.go", "a$b", "a^b", "Makefile\n", "tests/x.py\n"}

func TestGlobRegexIsPythons(t *testing.T) {
	var got []any
	for _, glob := range globCases {
		for _, name := range globNames {
			var hit any
			if err := Catch(func() error { hit = MatchesAny(name, []string{glob}); return nil }); err != nil {
				hit = "error"
			}
			got = append(got, hit)
		}
	}
	py := pyAnswer(t, `
import warnings
warnings.simplefilter("ignore")
res = []
for glob in data["globs"]:
    for name in data["names"]:
        try:
            res.append(build.matches_any(name, [glob]))
        except Exception:
            res.append("error")
out(res)
`, map[string]any{"globs": globCases, "names": globNames})
	same(t, "glob_regex", got, py)
}

func TestFnmatchIsPythons(t *testing.T) {
	patterns := []string{"test*.py", "*", "?.py", "*_test.py", "[ab]*.py", "[!a]*.py", "[a-c]*.py", "[c-a]x", "[]]x", "[!]]x", "[", "a[b", "[a-]x", "[-a]x",
		"[a\\]x", "[a&&b]", "[a~~b]", "[a||b]", "[!]", "[]", "**.py", "t*t*.py", "[^a]x", "[[a]x", "[a-c-e]x", "[e-a-c]x", "x\ny", "é*"}
	names := []string{"test_a.py", "a.py", "b.py", "x_test.py", "ax", "bx", "]x", "-x", "\\x", "&", "~", "|", "a", "!", "[", "a[b", "ab", "^x", "[x", "cx",
		"dx", "ex", "x\ny", "éa", "test.py", "tt.py", "tet.py", ""}
	var got []any
	for _, pattern := range patterns {
		for _, name := range names {
			var hit any
			if err := Catch(func() error { hit = fnmatchCase(name, pattern); return nil }); err != nil {
				hit = "error"
			}
			got = append(got, hit)
		}
	}
	py := pyAnswer(t, `
import fnmatch, warnings
warnings.simplefilter("ignore")
res = []
for pattern in data["patterns"]:
    for name in data["names"]:
        try:
            res.append(fnmatch.fnmatchcase(name, pattern))
        except Exception:
            res.append("error")
out(res)
`, map[string]any{"patterns": patterns, "names": names})
	same(t, "fnmatchcase", got, py)
}

func TestTaskMessageIsPythons(t *testing.T) {
	texts := []string{"Table-driven test of rules R1 to R5 (FR-01, FR-02, INV-01)", "Invitation service — `app/invite.py` (FR-01, FR-02)",
		"Failure handling (FR-06, FR-08)\n", "Scenarios (AC-01, after T03)", "Docs (After R2-T04, FR-1)", "No ids here", "Trailing (FR-01) more",
		"A very long description of the work that goes well beyond sixty four characters in all — (FR-01)", "Ends in dash —-,;: (FR-01)",
		"  spaced   out   words  ", "Two lists (FR-01) (FR-02)", "Arabic digits (FR-١٢)", "x (AFTER T1)", "x (aftır T1)", "(FR-01)"}
	var got []any
	cell := fakeCell("/tmp/x", nil, nil)
	cell.Info.Set("slice_id", "SLICE-001")
	for i, text := range texts {
		kind := Kinds[i%len(Kinds)]
		got = append(got, TaskMessage(cell, pyjson.M("id", "T01", "kind", kind, "text", text)))
	}
	cell.Info.Pop("slice_id")
	got = append(got, TaskMessage(cell, pyjson.M("id", "T02", "kind", "impl", "text", "x (FR-01)")))
	py := pyAnswer(t, `
cell = FakeCell("/tmp/x")
cell.info = {"slice_id": "SLICE-001"}
res = [build.task_message(cell, {"id": "T01", "kind": build.KINDS[i % len(build.KINDS)], "text": text}) for i, text in enumerate(data)]
cell.info = {}
res.append(build.task_message(cell, {"id": "T02", "kind": "impl", "text": "x (FR-01)"}))
out(res)
`, texts)
	same(t, "task_message", got, py)
}

func TestFailingTestsArePythons(t *testing.T) {
	dir := folderWith(t, map[string]string{"tests/test_x.py": "", "tests/test_y.py": "", "other/test_y.py": "", "app/mod.py": "",
		"go.mod": "module example.com/mod\n\ngo 1.21\n", "web/a.test.ts": ""})
	gitInit(t, dir)
	outputs := []string{
		"FAILED tests/test_x.py::T::test_y - assert 1\nERROR tests/test_x.py\n",
		"FAIL: test_y (tests.test_x.T)\nERROR: test_z (tests.test_x.T.test_z)\n",
		"FAIL: test_y (test_y.T)\n", "ERROR: test_x (unittest.loader._FailedTest.test_x)\n", "ERROR: tests.test_x (unittest.loader._FailedTest.tests.test_x)\n",
		" FAIL  web/a.test.ts > suite > test\n", "FAIL web/a.test.ts\n", "FAIL web/a.test.tsé\n", "FAIL web/a.test.ts (2 tests)\n",
		"  1) [chromium] › tests/a.spec.ts:10:5 › does a thing\n", "FAIL\texample.com/mod/pkg\t0.01s\n", "FAIL\texample.com/mod\t0.5s\nFAIL\tother.com/x\t1s\n",
		"FAIL: test_q (nowhere.T)\n", "nothing failed\n", "FAILED tests/test_x.py::T::test_y - x\nFAILED tests/test_x.py::T::test_y - x\n",
		"FAIL\texample.com/mod/pkg\t0.01s  \n\nFAIL x 1.0s\n",
	}
	cell := fakeCell(dir, nil, nil)
	var got []any
	for _, text := range outputs {
		found := FailingTests(cell, text)
		if found == nil {
			got = append(got, nil)
		} else {
			var list []any
			for _, item := range found {
				list = append(list, item)
			}
			got = append(got, list)
		}
	}
	py := pyAnswer(t, `
cell = FakeCell(data["dir"])
out([build.failing_tests(cell, text) for text in data["outputs"]])
`, map[string]any{"dir": dir, "outputs": outputs})
	same(t, "failing_tests", got, py)
}
