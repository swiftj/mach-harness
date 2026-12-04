package pysource

// TestsIn against Python's own reading, kept in testdata/python.json: for every source here, the same "cannot read", the
// same tests in the same order, and fingerprints equal between two versions of a test exactly when ast.dump's are. The
// file holds the answers of MACH 0.38.1's build.py tests_in, which read each source with Python's ast module (build.py
// at tag v0.38.1); a source added here needs its answer added there too.

import (
	"encoding/json/v2"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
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

// pythonAnswer is Python's tests_in of one source: nil for None, else each test and its ast.dump.
type pythonAnswer struct {
	Names []string          `json:"names"`
	Dumps map[string]string `json:"dumps"`
}

// golden is testdata/python.json: Python's answer for every awkward source, then for each side of every pair.
type golden struct {
	Awkward []*pythonAnswer `json:"awkward"`
	Pairs   []*pythonAnswer `json:"pairs"`
}

func pairSources() []string {
	var sources []string
	for _, pair := range equivalentPairs {
		sources = append(sources, pair[0], pair[1])
	}
	return sources
}

func readGolden(t *testing.T) golden {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "python.json"))
	if err != nil {
		t.Fatal(err)
	}
	var g golden
	if err := json.Unmarshal(data, &g); err != nil {
		t.Fatal(err)
	}
	if len(g.Awkward) != len(awkwardSources) || len(g.Pairs) != 2*len(equivalentPairs) {
		t.Fatal("testdata/python.json does not match the sources here")
	}
	return g
}

// sameTestsIn compares the Go reading of each source with Python's: "cannot read" alike, the same test names in the
// same order. It returns the Go answers.
func sameTestsIn(t *testing.T, sources []string, python []*pythonAnswer, what func(int) string) []*Tests {
	t.Helper()
	var answers []*Tests
	for i, source := range sources {
		got := TestsIn(source)
		answers = append(answers, got)
		if (got == nil) != (python[i] == nil) {
			t.Errorf("%s: Python says None=%v, Go says None=%v\n%s", what(i), python[i] == nil, got == nil, clip(source))
			continue
		}
		if got != nil && !slices.Equal(got.Names, python[i].Names) {
			t.Errorf("%s: tests %v, Python's %v", what(i), got.Names, python[i].Names)
		}
	}
	return answers
}

func clip(s string) string {
	if len(s) > 300 {
		return s[:300] + "..."
	}
	return s
}

func TestTestsInReadsAwkwardSources(t *testing.T) {
	t.Parallel()
	g := readGolden(t)
	sameTestsIn(t, awkwardSources, g.Awkward, func(i int) string { return fmt.Sprintf("awkward source %d", i) })
}

func TestTestsInFingerprintsAgreeWithAstDump(t *testing.T) {
	t.Parallel()
	g := readGolden(t)
	sources := pairSources()
	answers := sameTestsIn(t, sources, g.Pairs, func(i int) string { return fmt.Sprintf("pair %d side %d", i/2, i%2) })
	for i := 0; i < len(sources); i += 2 {
		pa, pb, ga, gb := g.Pairs[i], g.Pairs[i+1], answers[i], answers[i+1]
		if pa == nil || pb == nil || ga == nil || gb == nil {
			continue
		}
		for _, name := range pa.Names {
			_, inB := pb.Dumps[name]
			_, inGA := ga.Fingerprint[name]
			_, inGB := gb.Fingerprint[name]
			if !inB || !inGA || !inGB {
				continue
			}
			pySame := pa.Dumps[name] == pb.Dumps[name]
			goSame := ga.Fingerprint[name] == gb.Fingerprint[name]
			if pySame != goSame {
				t.Errorf("pair %d (%s): ast.dump says same=%v, Go says same=%v\n--- a\n%s--- b\n%s", i/2, name, pySame, goSame, sources[i], sources[i+1])
			}
		}
	}
}

func TestChangedNamesNewAndAlteredTests(t *testing.T) {
	t.Parallel()
	before := TestsIn("class T:\n    def test_a(self):\n        pass\n    def test_b(self):\n        return 1\n")
	now := TestsIn("class T:\n    def test_a(self):\n        pass  # a comment changes nothing\n    def test_b(self):\n        return 2\n    def test_c(self):\n        pass\n")
	if got := Changed(now, before); !slices.Equal(got, []string{"T.test_b", "T.test_c"}) {
		t.Errorf("changed %v", got)
	}
	if got := Changed(now, nil); !slices.Equal(got, []string{"T.test_a", "T.test_b", "T.test_c"}) {
		t.Errorf("a new file: %v", got)
	}
	if TestsIn("def test_a(:\n") != nil {
		t.Error("a source that does not parse is read")
	}
}
