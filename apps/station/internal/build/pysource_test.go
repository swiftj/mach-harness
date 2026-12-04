package build

// tests_in read in Go (pysource_*.go) against build.py's own tests_in (Python's ast) as the reference: for every source of
// a corpus (this repository's Python, awkward sources written here, and each of them broken in several ways), the same
// None, the same tests in the same order, and fingerprints equal between two versions of a test exactly when ast.dump's are.

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"mach/station/internal/pyjson"
)

// awkwardSources are test files shaped to catch a reader that is not Python's: decorators, nested and conditional
// definitions, async tests, strings and comments that look like code, every literal form, and newer syntax.
var awkwardSources = []string{
	"",
	"# only a comment\n",
	"def test_a():\n    pass\n",
	"def test_a(): pass\ndef test_a(): return 1\n",
	"async def test_async():\n    await x\n    async with a as b:\n        pass\n    async for i in y:\n        pass\n",
	"@decorator\n@other.thing(1, key='v')\ndef test_decorated():\n    pass\n",
	"@pytest.mark.parametrize('a,b', [(1, 2), (3, 4)])\ndef test_param(a, b):\n    assert a < b\n",
	"class TestThing(unittest.TestCase):\n    def setUp(self):\n        self.x = 1\n    def test_one(self):\n        self.assertEqual(self.x, 1)\n    async def test_two(self):\n        pass\n    class Nested:\n        def test_inner(self):\n            pass\n    def helper_test(self):\n        pass\n",
	"if True:\n    def test_conditional():\n        pass\nelse:\n    class TestHidden:\n        def test_x(self):\n            pass\n",
	"try:\n    import pytest\nexcept ImportError:\n    pytest = None\n\ndef test_after_try():\n    x = '''def test_in_string():\n    pass'''\n    return x\n",
	"s = \"def test_fake(): pass\"\n# def test_comment(): pass\ndef test_real():\n    return \"\"\"\ndef test_also_fake():\n\"\"\"\n",
	"def test_literals():\n    a = 0x1F + 0o17 + 0b1010 + 1_000_000 + 1e3 + 1.5j + .5 + 5. + 00\n    b = b'bytes\\x00' + rb'\\d'\n    c = u'unicode' 'joined' r'\\n' R'raw'\n    d = f'{a!r:>{b}} {c=} {{literal}}' F\"{d['k']}\"\n    e = ...\n",
	"def test_fstrings():\n    x = f\"{'nested' + \"quotes\"}\"\n    y = f'{x:{1+1}.{2}f}'\n    z = f'''{\n        x\n    }'''\n",
	"def test_walrus():\n    if (n := len(a)) > 10:\n        pass\n    [y for x in z if (y := f(x))]\n",
	"def test_match(cmd):\n    match cmd:\n        case [\"go\", direction] if direction:\n            pass\n        case {\"x\": 1, **rest}:\n            pass\n        case Point(x=0, y=0) | Point(1, 2) as p:\n            pass\n        case -1 | 1+2j | None | 'a' 'b':\n            pass\n        case _:\n            pass\n    match = 1\n    match.x = 2\n",
	"def test_types[T: int, *Ts, **P](a: T, *args: *Ts) -> list[T]:\n    type Alias[K] = dict[K, T]\n    return []\n",
	"def test_params(a, b=1, /, c=2, *args, d, e=3, **kw):\n    lambda x, *y, z=1, **w: x\n",
	"def test_star():\n    a, *b = c\n    [*x, y] = z\n    print(*a, *b, **c, **d)\n    t = *a, *b\n    s = {*a, *b}\n    d = {**a, 'k': 1, **b}\n    x[1:2, ::3, *idx] = 1\n",
	"def test_comprehensions():\n    return [x async for x in y], {k: v for k, v in d.items() if k if v}, (x for x in y), {x for x in y}\n",
	"def test_try():\n    try:\n        pass\n    except* ValueError as e:\n        pass\n    try:\n        pass\n    except (A, B):\n        pass\n    except C as c:\n        raise X from c\n    else:\n        pass\n    finally:\n        pass\n",
	"def test_with():\n    with (open(a) as f, open(b) as g):\n        pass\n    with (a, b):\n        pass\n    with a as (b, c):\n        pass\n",
	"def test_semicolons(): a = 1; b = 2; return a + b\n",
	"def test_continuation():\n    x = 1 + \\\n        2\n    y = (1 +\n         2)\n",
	"def test_globals():\n    global g\n    nonlocal_n = 1\n    del a[0], b.c\n    assert x, 'msg'\n    from . import sibling\n    from ..pkg.mod import (a as b, c,)\n    import os.path as p, sys\n",
	"def test_annotations():\n    x: int = 1\n    (y): int\n    z.attr: str = 'a'\n",
	"def test_ops():\n    return not a and b or c if d else -e ** -f // g @ h % i << j >> k & l ^ m | n < o <= p != q is not r not in s\n",
	"def test_yield():\n    x = yield\n    y = yield from z\n    await (yield 1)\n",
	"def test_unicode_é():\n    naïve = 'ünïcode'\n    return naïve\n",
	"class TestA:\n    def test_x(self): pass\nclass TestA:\n    def test_x(self): return 2\n    def test_y(self): pass\n",
	"def test_tabs():\n\tif x:\n\t\tpass\n",
	"def test_formfeed():\n    pass\n\f\ndef test_after():\n    pass\n",
	"def test_crlf():\r\n    return 1\r\n",
	"def test_t():\n    return t'{x} and {y!r:>3}'\n",
	"def test_except_no_parens():\n    try:\n        pass\n    except A, B:\n        pass\n",
	"def test_number_keyword():\n    return 1if x else 2\n",
	"def test_bom():\n    return '\ufeff'\n",
	"x = [\n" + strings.Repeat("(", 150) + "1" + strings.Repeat(")", 150) + "]\ndef test_deep(): pass\n",
	// broken on purpose
	"def test_broken(:\n    pass\n",
	"def test_a():\npass\n",
	"def test_a():\n    x = (1,\n",
	"def test_a():\n    x = 'unterminated\n",
	"def test_a():\n    return $x\n",
	"def test_a():\n  if x:\n      pass\n    pass\n",
	"def test_a():\n\tif x:\n        pass\n",
	"def test_a():\n    print 'py2'\n",
	"def test_a():\n    x = = 1\n",
	"def test_a():\n    f() = 1\n",
	"def test_a():\n    x = 012\n",
	"def test_a():\n    x = 1abc\n",
	"def test_a():\n    x = f'{}'\n",
	"def test_a():\n    x = f'{x!z}'\n",
	"def test_a():\n    x = f'{1 +}'\n",
	"def test_a(a=1, b):\n    pass\n",
	"def test_a(*, **kw):\n    pass\n",
	"def test_a():\n    f(a=1, 2)\n",
	"def test_a():\n    x = *a\n",
	"def test_a():\n    x = b'é'\n",
	"def test_a():\n    x = b'a' 'b'\n",
	"def test_a():\n    x = '\\x4'\n",
	"def test_a():\n    try:\n        pass\n",
	"def test_a():\n    try:\n        pass\n    except:\n        pass\n    except ValueError:\n        pass\n",
	"def test_a():\n    x = [" + strings.Repeat("(", 201) + strings.Repeat(")", 201) + "]\n",
	"def test_a():\n    return\x00\n",
	"    def test_indented():\n        pass\n",
	"def test_a():\n    else:\n        pass\n",
	"def test_a():\n    x = 1 +\n",
	"def test_a():\n    lambda: (yield)\n    x = [i for i in range(3) for]\n",
	"def test_a():\n    with (a as b, c as d) as e:\n        pass\n",
}

// equivalentPairs are two spellings of one test that ast.dump reads alike, or not: the reader must agree with Python on
// each pair.
var equivalentPairs = [][2]string{
	{"def test_a():\n    return 'x'\n", "def test_a():\n    return \"x\"\n"},
	{"def test_a():\n    return 'x'\n", "def test_a():\n    return 'y'\n"},
	{"def test_a():\n    return (1 + 2)\n", "def test_a():\n    return 1 + 2\n"},
	{"def test_a():\n    return (1 + 2) * 3\n", "def test_a():\n    return 1 + 2 * 3\n"},
	{"def test_a():\n    return 0x10\n", "def test_a():\n    return 16\n"},
	{"def test_a():\n    return 1\n", "def test_a():\n    return 1.0\n"},
	{"def test_a():\n    return 1.0\n", "def test_a():\n    return 1.00\n"},
	{"def test_a():\n    return 1e3\n", "def test_a():\n    return 1000.0\n"},
	{"def test_a():\n    return True\n", "def test_a():\n    return 1\n"},
	{"def test_a():\n    return 'ab'\n", "def test_a():\n    return 'a' 'b'\n"},
	{"def test_a():\n    return 'ab'\n", "def test_a():\n    return u'ab'\n"},
	{"def test_a():\n    return b'ab'\n", "def test_a():\n    return 'ab'\n"},
	{"def test_a():\n    return '\\n'\n", "def test_a():\n    return '''\n'''\n"},
	{"def test_a():\n    return r'\\n'\n", "def test_a():\n    return '\\\\n'\n"},
	{"def test_a():\n    # a comment\n    return 1\n", "def test_a():\n    return 1  # another\n"},
	{"def test_a():\n    f(a, b,)\n", "def test_a():\n    f(a, b)\n"},
	{"def test_a():\n    return (a,)\n", "def test_a():\n    return (a)\n"},
	{"def test_a():\n    return a,\n", "def test_a():\n    return (a,)\n"},
	{"def test_a():\n    x = 1; y = 2\n", "def test_a():\n    x = 1\n    y = 2\n"},
	{"def test_a():\n    x = [1, 2,]\n", "def test_a():\n    x = [1, 2]\n"},
	{"def test_a():\n    x: int = 1\n", "def test_a():\n    (x): int = 1\n"},
	{"def test_a():\n    return a or b or c\n", "def test_a():\n    return (a or b) or c\n"},
	{"def test_a():\n    return a < b < c\n", "def test_a():\n    return (a < b) < c\n"},
	{"def test_a():\n    return f'{x}'\n", "def test_a():\n    return f'{x!s}'\n"},
	{"def test_a():\n    return f'{x}' 'y'\n", "def test_a():\n    return f'{x}y'\n"},
	{"def test_a():\n    return f'{x=}'\n", "def test_a():\n    return f'x={x!r}'\n"},
	{"def test_a():\n    return f'{x = }'\n", "def test_a():\n    return f'{x=}'\n"},
	{"def test_a():\n    pass\n", "@d\ndef test_a():\n    pass\n"},
	{"def test_a():\n    pass\n", "async def test_a():\n    pass\n"},
	{"def test_a(x):\n    pass\n", "def test_a(x, /):\n    pass\n"},
	{"def test_a():\n    with a, b:\n        pass\n", "def test_a():\n    with (a, b):\n        pass\n"},
	{"def test_a():\n    if a:\n        pass\n    else:\n        if b:\n            pass\n", "def test_a():\n    if a:\n        pass\n    elif b:\n        pass\n"},
	{"def test_a():\n    return -1\n", "def test_a():\n    return - 1\n"},
	{"def test_a():\n    return 1_000\n", "def test_a():\n    return 1000\n"},
	{"def test_a():\n    return '\\x41'\n", "def test_a():\n    return 'A'\n"},
	{"def test_a():\n    return '\\u00e9'\n", "def test_a():\n    return 'é'\n"},
	{"def test_a():\n    x = 1\n\n\n    return x\n", "def test_a():\n    x = 1\n    return x\n"},
	{"def test_a():\n  return 1\n", "def test_a():\n        return 1\n"},
	{"def test_a():\n    'doc'\n    return 1\n", "def test_a():\n    return 1\n"},
	{"def test_a():\n    return x[1:2]\n", "def test_a():\n    return x[1:2,]\n"},
	{"def test_a():\n    return x[a]\n", "def test_a():\n    return x[(a)]\n"},
	{"def test_a():\n    return x[a, b]\n", "def test_a():\n    return x[(a, b)]\n"},
	{"def test_a():\n    return {}\n", "def test_a():\n    return dict()\n"},
	{"def test_a():\n    return lambda: 0\n", "def test_a():\n    return (lambda: 0)\n"},
	{"def test_a():\n    return (yield)\n", "def test_a():\n    return (yield None)\n"},
	{"def test_a():\n    del a, b\n", "def test_a():\n    del (a, b)\n"},
	{"def test_a():\n    for x, y in z: pass\n", "def test_a():\n    for (x, y) in z: pass\n"},
	{"def test_a():\n    import a.b as c\n", "def test_a():\n    import a.b as d\n"},
	{"def test_a():\n    from . import a\n", "def test_a():\n    from .. import a\n"},
}

// pythonTestsIn runs build.py's tests_in on each source: the result as JSON text (null for None).
func pythonTestsIn(t *testing.T, sources []string) []any {
	t.Helper()
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not here")
	}
	code := `import sys, json
sys.argv = ["build.py"]
sys.path.insert(0, ` + pyjson.Dumps(filepath.Join(repoRootDir(), "skills", "build", "scripts")) + `)
import warnings
warnings.simplefilter("ignore")
import build
print(json.dumps([build.tests_in(s) for s in json.loads(sys.stdin.read())]))
`
	cmd := exec.Command("python3", "-B", "-c", code)
	cmd.Stdin = strings.NewReader(pyjson.Dumps(toAnyStrings(sources)))
	cmd.Env = append(os.Environ(), "PYTHONDONTWRITEBYTECODE=1")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("python: %v\n%s", err, stderr.String())
	}
	value, err := pyjson.Loads(out)
	if err != nil {
		t.Fatal(err)
	}
	return pyjson.List(value)
}

func toAnyStrings(items []string) []any {
	out := make([]any, len(items))
	for i, s := range items {
		out[i] = s
	}
	return out
}

// sameTestsIn compares the Go reading of each source with Python's: None alike, the same test names in the same order.
// It returns the Go answers.
func sameTestsIn(t *testing.T, sources []string, python []any, what func(int) string) []*pyjson.Map {
	t.Helper()
	var answers []*pyjson.Map
	for i, source := range sources {
		got := TestsIn(source)
		answers = append(answers, got)
		want := pyjson.Dict(python[i])
		if (got == nil) != (python[i] == nil) {
			t.Errorf("%s: Python says None=%v, Go says None=%v\n%s", what(i), python[i] == nil, got == nil, clipSource(source))
			continue
		}
		if got != nil && strings.Join(got.Keys(), ",") != strings.Join(want.Keys(), ",") {
			t.Errorf("%s: tests %v, Python's %v", what(i), got.Keys(), want.Keys())
		}
	}
	return answers
}

func clipSource(s string) string {
	if len(s) > 300 {
		return s[:300] + "..."
	}
	return s
}

func TestTestsInReadsAwkwardSources(t *testing.T) {
	python := pythonTestsIn(t, awkwardSources)
	sameTestsIn(t, awkwardSources, python, func(i int) string { return fmt.Sprintf("awkward source %d", i) })
}

func TestTestsInFingerprintsAgreeWithAstDump(t *testing.T) {
	var sources []string
	for _, pair := range equivalentPairs {
		sources = append(sources, pair[0], pair[1])
	}
	python := pythonTestsIn(t, sources)
	answers := sameTestsIn(t, sources, python, func(i int) string { return fmt.Sprintf("pair %d side %d", i/2, i%2) })
	for i := 0; i < len(sources); i += 2 {
		pa, pb := pyjson.Dict(python[i]), pyjson.Dict(python[i+1])
		ga, gb := answers[i], answers[i+1]
		if pa == nil || pb == nil || ga == nil || gb == nil {
			continue
		}
		for _, name := range pa.Keys() {
			if !pb.Has(name) || !ga.Has(name) || !gb.Has(name) {
				continue
			}
			pySame := pyjson.Equal(pa.Get(name), pb.Get(name))
			goSame := pyjson.Equal(ga.Get(name), gb.Get(name))
			if pySame != goSame {
				t.Errorf("pair %d (%s): ast.dump says same=%v, Go says same=%v\n--- a\n%s--- b\n%s", i/2, name, pySame, goSame, sources[i], sources[i+1])
			}
		}
	}
}

// corpus is every Python file of this repository's tests and skills.
func corpus(t *testing.T) []string {
	t.Helper()
	var files []string
	for _, pattern := range []string{"tests/*.py", "skills/*/scripts/*.py", "bin/*.py"} {
		found, _ := filepath.Glob(filepath.Join(repoRootDir(), pattern))
		files = append(files, found...)
	}
	sort.Strings(files)
	return files
}

// breakings are ways of spoiling a source: Python decides whether each still parses, and the Go reader must agree.
var breakings = []func(string) string{
	func(s string) string { return strings.Replace(s, "):\n", ")\n", 1) },
	func(s string) string { return strings.Replace(s, ")", "", 1) },
	func(s string) string { return strings.Replace(s, "\n    ", "\n   ", 1) },
	func(s string) string { return strings.Replace(s, "\n        ", "\n\t", 1) },
	func(s string) string { return strings.Replace(s, " = ", " == = ", 1) },
	func(s string) string { return strings.Replace(s, "\"", "", 1) },
	func(s string) string { return strings.Replace(s, "'", "", 1) },
	func(s string) string { return strings.Replace(s, "def ", "def def ", 1) },
	func(s string) string { return strings.Replace(s, "self", "self self", 1) },
	func(s string) string { return strings.Replace(s, "(", "[", 1) },
	func(s string) string { return strings.Replace(s, ", ", " ", 1) },
	func(s string) string { return strings.Replace(s, ":", "", 1) },
	func(s string) string { return strings.Replace(s, "import ", "import", 1) },
	func(s string) string { return strings.Replace(s, "return ", "return = ", 1) },
	func(s string) string { return strings.Replace(s, "{", "{{", 1) },
	func(s string) string { return strings.Replace(s, "f\"", "f\"{", 1) },
	func(s string) string { return strings.Replace(s, "\n\n", "\n  \n x\n", 1) },
}

func TestTestsInReadsTheRepositorysPython(t *testing.T) {
	files := corpus(t)
	var sources []string
	var names []string
	for _, path := range files {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		text := string(data)
		sources = append(sources, text)
		names = append(names, filepath.Base(path))
		if testing.Short() {
			continue
		}
		for j, spoil := range breakings {
			if spoiled := spoil(text); spoiled != text {
				sources = append(sources, spoiled)
				names = append(names, fmt.Sprintf("%s broken %d", filepath.Base(path), j))
			}
		}
	}
	python := pythonTestsIn(t, sources)
	answers := sameTestsIn(t, sources, python, func(i int) string { return names[i] })
	// Two versions of a file: a test's fingerprint changes exactly when ast.dump's does.
	for i := range sources {
		for j := i + 1; j < len(sources) && j < i+len(breakings)+1; j++ {
			if !strings.HasPrefix(names[j], strings.SplitN(names[i], " ", 2)[0]+" ") || answers[i] == nil || answers[j] == nil {
				continue
			}
			pa, pb := pyjson.Dict(python[i]), pyjson.Dict(python[j])
			for _, name := range pa.Keys() {
				if pb.Has(name) && pyjson.Equal(pa.Get(name), pb.Get(name)) != pyjson.Equal(answers[i].Get(name), answers[j].Get(name)) {
					t.Errorf("%s / %s: %s changed differently", names[i], names[j], name)
				}
			}
		}
	}
}

// TestTestsInAgreesOnRandomDamage deletes, doubles or swaps single characters of test files at random places (a fixed
// seed): Python decides each time whether the file still parses and which tests it holds, and the Go reader must agree.
func TestTestsInAgreesOnRandomDamage(t *testing.T) {
	if testing.Short() {
		t.Skip("thousands of sources")
	}
	files := corpus(t)
	var sources, names []string
	seed := uint64(20261204)
	random := func(n int) int {
		seed ^= seed << 13
		seed ^= seed >> 7
		seed ^= seed << 17
		return int(seed % uint64(n))
	}
	for _, path := range files {
		if !strings.Contains(filepath.Base(path), "test_") {
			continue
		}
		data, _ := os.ReadFile(path)
		text := []rune(string(data))
		if len(text) < 10 {
			continue
		}
		for k := 0; k < 40; k++ {
			at := random(len(text) - 1)
			var damaged []rune
			switch k % 3 {
			case 0:
				damaged = append(append([]rune{}, text[:at]...), text[at+1:]...)
			case 1:
				damaged = append(append(append([]rune{}, text[:at+1]...), text[at]), text[at+1:]...)
			default:
				damaged = append([]rune{}, text...)
				damaged[at], damaged[at+1] = damaged[at+1], damaged[at]
			}
			sources = append(sources, string(damaged))
			names = append(names, fmt.Sprintf("%s damaged at %d (%d)", filepath.Base(path), at, k%3))
		}
	}
	python := pythonTestsIn(t, sources)
	sameTestsIn(t, sources, python, func(i int) string { return names[i] })
}

// TestPythonExecutableIsWhatPythonRecords: the sys.executable build.py would record when run as `python3 build.py` here
// (the shell finding python3 on PATH), worked out without starting Python, against Python's own answer.
func TestPythonExecutableIsWhatPythonRecords(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not here")
	}
	paths := []string{os.Getenv("PATH")}
	if _, err := os.Stat("/usr/bin/python3"); err == nil {
		paths = append(paths, "/usr/bin:/bin")
	}
	if !testing.Short() { // a virtual environment's python3 first on PATH
		venv := filepath.Join(t.TempDir(), "venv")
		if out, err := exec.Command("python3", "-m", "venv", "--without-pip", venv).CombinedOutput(); err != nil {
			t.Fatalf("venv: %v %s", err, out)
		}
		paths = append(paths, filepath.Join(venv, "bin")+":"+os.Getenv("PATH"))
		link := filepath.Join(filepath.Dir(venv), "link") // a folder reached through a symlink
		if err := os.Symlink(venv, link); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, filepath.Join(link, "bin")+":"+os.Getenv("PATH"))
	}
	for _, path := range paths {
		t.Setenv("PATH", path)
		out, err := exec.Command("/bin/sh", "-c", "python3 -c 'import sys; print(sys.executable)'").Output()
		if err != nil {
			t.Fatalf("PATH=%s: %v", path, err)
		}
		if got, want := pythonExecutable(), strings.TrimRight(string(out), "\n"); got != want {
			t.Errorf("PATH=%s: Go %q, Python %q", path, got, want)
		}
	}
}
