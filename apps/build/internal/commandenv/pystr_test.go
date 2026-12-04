package commandenv

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"
)

// Characters Python's str.isspace and re's \w say yes to, as ranges, against isSpace and isWord over every code point.
func TestCharacterClassesAsPython(t *testing.T) {
	var want struct {
		Space, Word, Ws [][2]int
	}
	python(t, `
import re
def ranges(test):
    out, start = [], None
    for c in range(0x110000):
        yes = not (0xd800 <= c < 0xe000) and test(chr(c))
        if yes and start is None: start = c
        if not yes and start is not None: out.append([start, c - 1]); start = None
    return out
json.dump({"Space": ranges(str.isspace), "Word": ranges(lambda ch: re.match(r"\w", ch) is not None),
           "Ws": ranges(lambda ch: re.match(r"\s", ch) is not None)}, sys.stdout)`, nil, &want)
	set := func(rs [][2]int) map[rune]bool {
		m := map[rune]bool{}
		for _, r := range rs {
			for c := r[0]; c <= r[1]; c++ {
				m[rune(c)] = true
			}
		}
		return m
	}
	space, word, ws := set(want.Space), set(want.Word), set(want.Ws)
	goSpace := regexp.MustCompile(`^[` + pySpaceClass + `]$`)
	wordOff := 0
	for c := rune(0); c < 0x110000; c++ {
		if c >= 0xd800 && c < 0xe000 {
			continue
		}
		if isSpace(c) != space[c] || goSpace.MatchString(string(c)) != ws[c] {
			t.Errorf("space %U: isSpace %v, Python %v", c, isSpace(c), space[c])
		}
		if isWord(c) != word[c] {
			wordOff++
		}
	}
	// Python 3.15 knows Unicode 17; Go's tables are older, so characters assigned since are words to Python only.
	if wordOff > 0 {
		t.Logf("\\w: %d code points differ (characters newer than Go's Unicode tables)", wordOff)
	}
	if wordOff > 6000 {
		t.Errorf("\\w: %d code points differ", wordOff)
	}
}

func TestStringHelpersAsPython(t *testing.T) {
	texts := []string{"", "a", "a\n", "a\r\nb\rc\vd\fe\x1cf\x1dg\x1eh\x1fi\u0085j\u2028k\u2029l\n\n", "\n\r\n\r", " a\u00a0b\u3000 c\t", "x\r"}
	var want struct {
		Lines  [][]string
		Fields [][]string
		Lstrip []string
	}
	python(t, `x = json.load(sys.stdin)
json.dump({"Lines": [s.splitlines() for s in x], "Fields": [s.split() for s in x], "Lstrip": [s.lstrip() for s in x]}, sys.stdout)`, texts, &want)
	for i, s := range texts {
		lines := splitlines(s)
		if lines == nil {
			lines = []string{}
		}
		f := fields(s)
		if f == nil {
			f = []string{}
		}
		if !reflect.DeepEqual(lines, want.Lines[i]) || !reflect.DeepEqual(f, want.Fields[i]) || lstrip(s) != want.Lstrip[i] {
			t.Errorf("%q: %q %q %q, want %q %q %q", s, lines, f, lstrip(s), want.Lines[i], want.Fields[i], want.Lstrip[i])
		}
	}
}

func TestDecodeReplaceAsPython(t *testing.T) {
	rng := rand.New(rand.NewSource(3))
	alphabet := []byte{'a', 0x80, 0xbf, 0xc0, 0xc2, 0xdf, 0xe0, 0xa0, 0xed, 0x9f, 0xef, 0xf0, 0x90, 0xf4, 0x8f, 0xf5, 0xff, 0x82, 0xe2}
	var inputs [][]int
	for i := 0; i < 3000; i++ {
		var b []int
		for n := rng.Intn(8); n >= 0; n-- {
			b = append(b, int(alphabet[rng.Intn(len(alphabet))]))
		}
		inputs = append(inputs, b)
	}
	var want []string
	python(t, `json.dump([bytes(b).decode("utf-8", "replace") for b in json.load(sys.stdin)], sys.stdout, ensure_ascii=False)`, inputs, &want)
	for i, in := range inputs {
		b := make([]byte, len(in))
		for j, c := range in {
			b[j] = byte(c)
		}
		if got := decodeReplace(b); got != want[i] {
			t.Errorf("% x: %q, want %q", b, got, want[i])
		}
	}
}

func TestPathsAsPython(t *testing.T) {
	root := t.TempDir()
	must(t, os.MkdirAll(filepath.Join(root, "real", "sub"), 0o755))
	must(t, os.Symlink(filepath.Join(root, "real"), filepath.Join(root, "link")))
	must(t, os.Symlink("real/sub", filepath.Join(root, "rel")))
	must(t, os.Symlink("loop2", filepath.Join(root, "loop1")))
	must(t, os.Symlink("loop1", filepath.Join(root, "loop2")))
	must(t, os.Symlink("../real/../link/sub/..", filepath.Join(root, "real", "up")))
	paths := []string{"", ".", "/", "//", "///", "//a/b", "a//b/./c/", "./a", "../a/..", "/a/../b", "~", "~/x", "a/b/c"}
	for _, p := range []string{"link", "link/sub", "rel/../x", "loop1", "loop1/x", "real/up", "real/up/missing/..", "missing/../link", "link/", "real/sub/../../link"} {
		paths = append(paths, root+"/"+p)
	}
	var want []struct {
		Path, Parent, Name, Norm, Real string
		Parts                          []string
	}
	python(t, `import os
from pathlib import PurePosixPath as P
out = []
for p in json.load(sys.stdin):
    out.append({"Path": str(P(p)), "Parent": str(P(p).parent), "Name": P(p).name, "Parts": list(P(p).parts),
                "Norm": os.path.normpath(p) if p else "", "Real": os.path.realpath(p) if p.startswith("/") else ""})
json.dump(out, sys.stdout, ensure_ascii=False)`, paths, &want)
	for i, p := range paths {
		w := want[i]
		parts := pparts(p)
		if parts == nil {
			parts = []string{}
		}
		norm, real := "", ""
		if p != "" {
			norm = normpath(p)
		}
		if strings.HasPrefix(p, "/") {
			real = realpath(p)
		}
		if ppath(p) != w.Path || pparent(p) != w.Parent || pname(p) != w.Name || !reflect.DeepEqual(parts, w.Parts) || norm != w.Norm || real != w.Real {
			t.Errorf("%q: %q %q %q %q %q %q, want %+v", p, ppath(p), pparent(p), pname(p), parts, norm, real, w)
		}
	}
	for _, c := range [][2]string{{"/a/b", "/a"}, {"/a", "/a"}, {"/a/b", "/"}, {"/ab", "/a"}, {"a/b", "a"}, {"/a", "a"}} {
		var w struct {
			Rel string
			OK  bool
		}
		python(t, `from pathlib import PurePosixPath as P
p, b = json.load(sys.stdin)
try: json.dump({"Rel": P(p).relative_to(P(b)).as_posix(), "OK": True}, sys.stdout)
except ValueError: json.dump({"Rel": "", "OK": False}, sys.stdout)`, c, &w)
		if rel, ok := relativeTo(c[0], c[1]); rel != w.Rel || ok != w.OK {
			t.Errorf("%q relative to %q: %q %v, want %+v", c[0], c[1], rel, ok, w)
		}
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// NETWORK_RE and network_hint on lines made of its patterns, near-misses and the characters re treats differently.
func TestNetworkHintAsPython(t *testing.T) {
	rng := rand.New(rand.NewSource(5))
	pieces := []string{"getaddrinfo ENOTFOUND", "getaddrinfo eai_again", "ENOTFOUND", "EAI_AGAIN", "eaİ_again", "EAı_AGAIN", "NU1301", "nu1301",
		"x", "_", "é", "1", " ", "\t", "\u00a0", "\u3000", "connect EPERM", "network request to https://r.example failed", "network request to  failed",
		"Failed to download chromium", "failed to download the FİREFOX build", "Cypress App could not be downloaded", "dİal tcp", "dial tcp",
		"no such host", "NO SUCH HOST", "Could not GET 'https://x'", "curl error 6", "ſpurious network error", "spurious network error",
		"Max retrİes exceeded with url", "\u212aEY", "nodename nor servname provided", "Network is unreachable", "fine", "all good"}
	var outputs []string
	for i := 0; i < 3000; i++ {
		var lines []string
		for n := rng.Intn(3); n >= 0; n-- {
			var b strings.Builder
			for k := rng.Intn(4); k >= 0; k-- {
				b.WriteString(pieces[rng.Intn(len(pieces))])
			}
			lines = append(lines, b.String())
		}
		seps := []string{"\n", "\r\n", "\u2028", "\v"}
		outputs = append(outputs, strings.Join(lines, seps[rng.Intn(len(seps))]))
	}
	outputs = append(outputs, "", strings.Repeat("dial tcp ", 40), "xENOTFOUND", "ENOTFOUNDx", "éENOTFOUND", "ENOTFOUND!", "NU13011", "-NU1301-")
	var want []*string
	python(t, `import command_env as ce
json.dump([ce.network_hint(x) for x in json.load(sys.stdin)], sys.stdout, ensure_ascii=False)`, outputs, &want)
	for i, out := range outputs {
		got := NetworkHint(out)
		w := ""
		if want[i] != nil {
			w = *want[i]
		}
		if got != w {
			t.Errorf("%q:\n got %q\nwant %q", out, got, w)
		}
	}
	if !utf8.ValidString(NetworkHint("dial tcp " + strings.Repeat("é", 200))) {
		t.Error("cut inside a character")
	}
	_ = fmt.Sprint
}

// Python's locale coercion at start-up, which the commands it runs inherit: a real python3 started (without -I, so that
// PYTHONCOERCECLOCALE counts) with each environment, against coerceLocale.
func TestLocaleCoercionAsPython(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not here")
	}
	cases := [][]string{{}, {"LANG=en_US.UTF-8"}, {"LC_ALL=C"}, {"LC_CTYPE=POSIX"}, {"PYTHONCOERCECLOCALE=0"}, {"LANG=C"},
		{"LC_CTYPE=en_US.UTF-8", "LANG=C"}, {"LANG=xx_YY.bogus"}, {"LC_CTYPE=C", "LANG=en_US.UTF-8"}, {"PYTHONCOERCECLOCALE=warn"},
		{"LC_ALL=en_US.UTF-8", "LANG=C"}, {"LC_CTYPE=UTF-8"}, {"LANG=en_US"}, {"LC_CTYPE=bogus", "LANG=en_US.UTF-8"}, {"LC_ALL=", "LANG=en_US.UTF-8"},
		{"LC_ALL=", "LANG=C"}, {"LC_CTYPE=../x"}}
	python3, _ := exec.LookPath("python3")
	for _, c := range cases {
		cmd := exec.Command(python3, "-B", "-c", `import os, json; print(json.dumps(os.environ.get("LC_CTYPE")))`)
		cmd.Env = append([]string{"PATH=/usr/bin:/bin"}, c...)
		out, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		var want *string
		must(t, json.Unmarshal(out, &want))
		env := Env{"PATH": "/usr/bin:/bin"}
		for _, item := range c {
			k, v, _ := strings.Cut(item, "=")
			env[k] = v
		}
		coerceLocale(env)
		got, ok := env["LC_CTYPE"]
		if (want == nil) != !ok || (want != nil && *want != got) {
			t.Errorf("%v: LC_CTYPE %q (%v), Python %v", c, got, ok, out)
		}
	}
}
