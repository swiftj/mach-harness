package pyjson

import (
	"bytes"
	"encoding/json"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// pyRun runs Python code with `input` as JSON on stdin (read it as `data`) and decodes its JSON answer into out.
func pyRun(t *testing.T, env []string, code string, input any, out any) {
	t.Helper()
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not here")
	}
	in, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("python3", "-I", "-B", "-c", "import sys, json\nsys.stdout.reconfigure(encoding='utf-8')\ndata = json.load(sys.stdin)\n"+code)
	cmd.Stdin = bytes.NewReader(in)
	if env != nil {
		cmd.Env = env
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	got, err := cmd.Output()
	if err != nil {
		t.Fatalf("python: %v\n%s", err, stderr.String())
	}
	if err := json.Unmarshal(got, out); err != nil {
		t.Fatalf("python's answer: %v\n%s", err, got)
	}
}

var awkwardText = []string{"", " ", "a b", "  a\tb \n", "x y z　", "line\r\nnext\rlast\n", "\x1c\x1d\x1e\x1f\x0b\x0c\x85end",
	"é中😀 ", "\n\n", "trail\n", "a​b", " ", "ünï\u0085cödé", "x\x00y"}

func TestStrHelpersArePythons(t *testing.T) {
	var want []struct {
		Lines, Split            []string
		Strip, LStrip, RStrip   string
		Len                     int
		Head3, From2, Mid, Back string
	}
	pyRun(t, nil, `json.dump([{"Lines": s.splitlines(), "Split": s.split(), "Strip": s.strip(), "LStrip": s.lstrip(), "RStrip": s.rstrip(),
	"Len": len(s), "Head3": s[:3], "From2": s[2:], "Mid": s[1:-1], "Back": s[-2:]} for s in data], sys.stdout)`, awkwardText, &want)
	for i, s := range awkwardText {
		w := want[i]
		eq := func(what string, got, wanted any) {
			g, _ := json.Marshal(got)
			x, _ := json.Marshal(wanted)
			if string(g) != string(x) {
				t.Errorf("%q %s: %s, want %s", s, what, g, x)
			}
		}
		eq("splitlines", Splitlines(s), w.Lines)
		eq("split", Split(s), w.Split)
		eq("strip", Strip(s), w.Strip)
		eq("lstrip", LStrip(s), w.LStrip)
		eq("rstrip", RStrip(s), w.RStrip)
		eq("len", Len(s), w.Len)
		eq("[:3]", Slice(s, 0, 3), w.Head3)
		eq("[2:]", Slice(s, 2, End), w.From2)
		eq("[1:-1]", Slice(s, 1, -1), w.Mid)
		eq("[-2:]", Slice(s, -2, End), w.Back)
	}
	for r := rune(0); r < 0x3100; r++ {
		if IsSpace(r) != strings.ContainsRune(" \t\n\v\f\r\x1c\x1d\x1e\x1f\u0085                 　", r) {
			t.Errorf("IsSpace(%U)", r)
		}
	}
}

func TestDecodeReplaceIsPythons(t *testing.T) {
	rng := rand.New(rand.NewSource(3))
	alphabet := []byte{'a', 0x80, 0xbf, 0xc0, 0xc2, 0xdf, 0xe0, 0xa0, 0xed, 0x9f, 0xef, 0xf0, 0x90, 0xf4, 0x8f, 0xf5, 0xff, 0x82, 0xe2}
	var inputs [][]int
	for i := 0; i < 2000; i++ {
		var b []int
		for n := rng.Intn(8); n >= 0; n-- {
			b = append(b, int(alphabet[rng.Intn(len(alphabet))]))
		}
		inputs = append(inputs, b)
	}
	var want []string
	pyRun(t, nil, `json.dump([bytes(b).decode("utf-8", "replace") for b in data], sys.stdout, ensure_ascii=False)`, inputs, &want)
	for i, in := range inputs {
		b := make([]byte, len(in))
		for j, c := range in {
			b[j] = byte(c)
		}
		if got := DecodeReplace(b); got != want[i] {
			t.Errorf("% x: %q, want %q", b, got, want[i])
		}
	}
}

func TestRoundAndIntArePythons(t *testing.T) {
	floats := []float64{0, 0.05, 0.15, 0.25, 0.35, 2.675, 1.45, -0.05, -0.04, 123.456, 1e-9, 99.95, 0.5, 1.5, 2.5, 7.123456789, 300.04999}
	var want struct {
		One, Two []float64
		Whole    []int64
	}
	pyRun(t, nil, `json.dump({"One": [round(x, 1) for x in data], "Two": [round(x, 2) for x in data], "Whole": [round(x) for x in data]}, sys.stdout)`, floats, &want)
	for i, x := range floats {
		if Round(x, 1) != want.One[i] || Round(x, 2) != want.Two[i] || RoundInt(x) != want.Whole[i] {
			t.Errorf("round(%v): %v %v %v, want %v %v %v", x, Round(x, 1), Round(x, 2), RoundInt(x), want.One[i], want.Two[i], want.Whole[i])
		}
	}
	ints := []string{"5", " +1_0 ", "-3", "1__0", "_1", "1_", "", "+", "x", "٣", "𝟗𝟘", "0x10", "1.0", " 　 7\n"}
	var wantInts []*int64
	pyRun(t, nil, `
out = []
for s in data:
    try: out.append(int(s))
    except ValueError: out.append(None)
json.dump(out, sys.stdout)`, ints, &wantInts)
	for i, s := range ints {
		got, ok := ParseInt(s)
		if (wantInts[i] == nil) == ok || (ok && got != *wantInts[i]) {
			t.Errorf("int(%q): %v %v, want %v", s, got, ok, wantInts[i])
		}
	}
}

func TestEqualIsPythons(t *testing.T) {
	values := `[1, 1.0, true, false, 0, null, "1", [1, 2], [1.0, 2], {"a": 1, "b": [true]}, {"b": [1], "a": 1.0}, {"a": 1}, [], {}, ""]`
	parsed, err := Loads([]byte(values))
	if err != nil {
		t.Fatal(err)
	}
	var want [][]bool
	pyRun(t, nil, `json.dump([[a == b for b in data] for a in data], sys.stdout)`, json.RawMessage(values), &want)
	list := parsed.([]any)
	for i := range list {
		for j := range list {
			if Equal(list[i], list[j]) != want[i][j] {
				t.Errorf("%s == %s: %v", PyRepr(list[i]), PyRepr(list[j]), !want[i][j])
			}
		}
	}
	if _, err := Loads([]byte(`{} x`)); err == nil {
		t.Error("extra data was read")
	}
	if v, err := Loads([]byte(" {\"a\": 1}\n\t ")); err != nil || Dumps(v) != `{"a": 1}` {
		t.Error(v, err)
	}
}

func TestPathsArePythons(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	must := func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.MkdirAll(filepath.Join(root, "real", "sub"), 0o755))
	must(os.Symlink(filepath.Join(root, "real"), filepath.Join(root, "link")))
	must(os.Symlink("real/sub", filepath.Join(root, "rel")))
	must(os.Symlink("loop2", filepath.Join(root, "loop1")))
	must(os.Symlink("loop1", filepath.Join(root, "loop2")))
	paths := []string{"", ".", "a//b/", "./a/./b/..", "//x", "///x", "/a/b/", root + "/link/sub/../x", root + "/rel/..", root + "/loop1/a",
		root + "/missing/../real", "relative/part"}
	var want []struct{ Path, Resolved string }
	cmd := `import pathlib
json.dump([{"Path": str(pathlib.Path(p)), "Resolved": str(pathlib.Path(p).resolve())} for p in data], sys.stdout)`
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not here")
	}
	here, _ := os.Getwd()
	must(os.Chdir(root))
	defer os.Chdir(here)
	pyRun(t, nil, cmd, paths, &want)
	for i, p := range paths {
		resolved, err := Resolve(p)
		if Path(p) != want[i].Path || err != nil || resolved != want[i].Resolved {
			t.Errorf("%q: %q %q %v, want %q %q", p, Path(p), resolved, err, want[i].Path, want[i].Resolved)
		}
	}
	if Join("a", "b/", "/c", "d") != "/c/d" || Join("", "x") != "x" {
		t.Error(Join("a", "b/", "/c", "d"), Join("", "x"))
	}
}

func TestEnvironIsWhatPythonsChildrenGet(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not here")
	}
	saved := os.Environ()
	defer func() {
		os.Clearenv()
		for _, item := range saved {
			k, v, _ := strings.Cut(item, "=")
			os.Setenv(k, v)
		}
	}()
	for _, setting := range [][]string{{"LANG=C"}, {"LANG=en_US.UTF-8"}, {"LC_ALL=C", "LANG=C"}, {}, {"LC_CTYPE=POSIX"}, {"LANG=xx_YY.nope"}} { // (PYTHONCOERCECLOCALE is ignored by python3 -I, so not tried here)
		base := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + os.Getenv("HOME")}
		env := append(append([]string{}, base...), setting...)
		var want map[string]string
		pyRun(t, env, `import subprocess
out = subprocess.run(["env"], capture_output=True, text=True).stdout
json.dump(dict(line.split("=", 1) for line in out.splitlines() if "=" in line), sys.stdout)`, nil, &want)
		os.Clearenv()
		for _, item := range env {
			k, v, _ := strings.Cut(item, "=")
			os.Setenv(k, v)
		}
		got := map[string]string{}
		for _, item := range Environ() {
			k, v, _ := strings.Cut(item, "=")
			got[k] = v
		}
		for _, name := range []string{"LANG", "LC_CTYPE", "LC_ALL"} {
			if got[name] != want[name] {
				t.Errorf("%v: %s=%q, want %q", setting, name, got[name], want[name])
			}
		}
	}
}

func TestShlexIsPythons(t *testing.T) {
	inputs := []string{"", "  ", "a b  c", `pytest -q "tests/x y.py"`, `a'b c'd`, `"a\"b" 'c\'`, `x\ y`, `"\$x\\ \q"`, `''`, `"" a`, `a ""`,
		`"unclosed`, `trail\`, `FOO=1 make test`, "a\tb\nc", `é 'ü x'`, `a\'b`, `"a'b"`}
	var want []struct {
		Words []string
		Err   string
		Quote string
	}
	pyRun(t, nil, `import shlex
out = []
for s in data:
    try: out.append({"Words": shlex.split(s), "Err": "", "Quote": shlex.quote(s)})
    except ValueError as e: out.append({"Words": None, "Err": str(e), "Quote": shlex.quote(s)})
json.dump(out, sys.stdout)`, inputs, &want)
	for i, s := range inputs {
		words, err := ShlexSplit(s)
		got := ""
		if err != nil {
			got = err.Error()
		}
		if got != want[i].Err || (err == nil && strings.Join(words, "\x00") != strings.Join(want[i].Words, "\x00")) || ShlexQuote(s) != want[i].Quote {
			t.Errorf("%q: %q %q %q, want %q %q %q", s, words, got, ShlexQuote(s), want[i].Words, want[i].Err, want[i].Quote)
		}
	}
}
