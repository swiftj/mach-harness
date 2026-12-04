package landing

// The pure helpers against the real landing.py: failing_tests, _named_in, unrepresentable, _said, BYPRODUCT_RE and str.lower.

import (
	"os/exec"
	"path/filepath"
	"sort"
	"testing"

	"mach/station/internal/pyjson"
)

const helpersPython = `import sys, json, subprocess
sys.dont_write_bytecode = True
sys.path.insert(0, sys.argv[1])
import landing
A = json.loads(sys.argv[2])
out = {
    "failing": [landing.failing_tests(o) for o in A["outputs"]],
    "named": [[landing._named_in(n, h) for n in A["names"]] for h in A["haystacks"]],
    "unrepresentable": [[list(p) for p in landing.unrepresentable(set(a), set(b))] for a, b in A["pairs"]],
    "said": [landing._said(subprocess.CompletedProcess([], c, o, e)) for c, o, e in A["said"]],
    "byproduct": [bool(landing.BYPRODUCT_RE.search(n)) for n in A["files"]],
    "lower": [s.lower() for s in A["lower"]],
}
sys.stdout.write(json.dumps(out))
`

func TestHelpersAsPythonHasThem(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not here")
	}
	outputs := []string{
		"FAIL: test_a (tests.test_x.T)\n----\nERROR: test_b (tests.test_y.U)\nFAILED tests/test_z.py::T::test_c - AssertionError\nERROR tests/test_w.py\n",
		"FAIL: test_a (tests.test_x.T.test_a)\nFAIL: test_a (tests.test_x.T.test_a)\n",
		"FAIL: tést_é (modülé.Clàss)\nFAILED a/b.c/d-e.py::x\u00a0y\nFAILED a.py.py\nERROR x.pyc\n  FAIL: indented (a.b)\n",
		"", "nothing here",
		"FAIL: test_release (test_release.S.test_release)\nERROR: test_x (unit.test_deep.T)\n",
	}
	haystacks := append(append([]string{}, outputs...), "tests.test_alpha.T.test_only_alpha\ntests/test_beta.py::T::x",
		"app.release is broken", "xapp/release.py", "deep.test_deep::a", "test_deep.x", "_test_deep.x", "é.test_deep x", "test_deep\u00a0x",
		"README failed", "README.md", "test_deep")
	names := []string{"tests/test_release.py", "tests/unit/test_deep.py", "app/release.py", "tests/test_rel.py", "README", "README.md",
		"tests/test_x.py", "tests/test_alpha.py", "tests/test_beta.py", ".py", "a/b_test.py", "deep_test.py", "test_deep"}
	pairs := []any{
		[]any{[]any{"a/B.py", "c"}, []any{"a/b.py", "c/d.py", "e"}},
		[]any{[]any{"a/b.py"}, []any{"a/b.py", "a/c.py"}},
		[]any{[]any{"ΟΔΟΣ.md", "İ.txt", "x/y/z"}, []any{"οδος.md", "i̇.txt", "x/y", "X/Y/Z"}},
		[]any{[]any{"ΣΑΣ", "aΣ"}, []any{"σας", "aς"}},
		[]any{[]any{}, []any{"a"}},
	}
	said := []any{
		[]any{1, "", "fatal: bad\nhint: x\nerror: worse\n"},
		[]any{2, "out only\n\n  spaced  \n", ""},
		[]any{3, "", ""},
		[]any{128, "", "Fatal: Upper\nERROR: shout\n"},
		[]any{1, "", string(make([]byte, 0)) + "é" + repeat("x", 700)},
	}
	files := []string{"a/__pycache__/x", "node_modules", "node_modules\n", "x.pyc", "x.pyc\n", "a/.coverage.1", ".coverage", "a.egg-info/x",
		"x.egg-info", "y.tsbuildinfo", "z/.DS_Store", "coverage/x", "notcoverage/x", "app.py", "a/.coverage\n", "a/.cov"}
	lower := []string{"ΣΑΣ", "ΟΔΟΣ ΟΔΟΣ.", "İstanbul", "ABC", "Σ", "aΣ'", "AΣ'b"}
	A := pyjson.M("outputs", toAny(outputs), "haystacks", toAny(haystacks), "names", toAny(names), "pairs", pairs, "said", said,
		"files", toAny(files), "lower", toAny(lower))
	cmd := exec.Command("python3", "-I", "-c", helpersPython, filepath.Join(repoRoot(t), "skills", "build", "scripts"), pyjson.Dumps(A))
	got, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	want, _ := pyjson.Loads(got)
	w := pyjson.Dict(want)

	var failing, named, unrep, saidOut, byproduct, lowered []any
	for _, o := range outputs {
		failing = append(failing, toAny(FailingTests(o)))
	}
	for _, h := range haystacks {
		var row []any
		for _, n := range names {
			row = append(row, namedIn(n, h))
		}
		named = append(named, row)
	}
	for _, p := range pairs {
		pair := p.([]any)
		found := []any{}
		for _, item := range Unrepresentable(setOf(stringsOf(pair[0])), setOf(stringsOf(pair[1]))) {
			found = append(found, []any{item[0], item[1]})
		}
		unrep = append(unrep, found)
	}
	for _, s := range said {
		item := s.([]any)
		saidOut = append(saidOut, said_(Result{ReturnCode: item[0].(int), Stdout: item[1].(string), Stderr: item[2].(string)}))
	}
	for _, f := range files {
		byproduct = append(byproduct, ByproductRE.MatchString(f))
	}
	for _, s := range lower {
		lowered = append(lowered, pyLower(s))
	}
	for key, value := range map[string]any{"failing": failing, "named": named, "unrepresentable": unrep, "said": saidOut, "byproduct": byproduct,
		"lower": lowered} {
		if a, b := pyjson.Dumps(w.Get(key)), pyjson.Dumps(value); a != b {
			t.Errorf("%s:\n got %s\nwant %s", key, b, a)
		}
	}
	_ = sort.Strings
}

func said_(r Result) string { return said(r) }

func repeat(s string, n int) string {
	out := ""
	for i := 0; i < n; i++ {
		out += s
	}
	return out
}
