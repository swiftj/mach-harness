package scan

import (
	"encoding/json"
	"fmt"
	"math"
	"math/rand"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	"mach/station/internal/pyjson"
)

// Pieces the random lines are made of: every rule's shapes and near-misses, the characters Python's re treats
// differently from Go's (Unicode whitespace, İ ı ſ K under IGNORECASE), quotes and separators.
var pieces = []string{
	"AKIA", "ASIA", "ABIA", "ACCA", "aws_secret_access_key", "AWS_SECRET_KEY", "awssecretkey", "aws_secret_accesskey", "AWS_SECRET_İCCESS",
	"\"", "'", "`", "=", ":", ":=", "=>", "==", " ", "  ", "\t", "\u00a0", "\v", "\u0085", "\u2028", "\u3000", "\x1f", "\r",
	"İ", "ı", "ſ", "\u212a", "é", "日本", "ghp_", "gho_", "github_pat_", "xoxb-", "xoxa-", "sk_live_", "rk_live_", "AIza", "eyJ", ".",
	"sk-", "sk-proj-", "sk-ant-api03-", "sk-live-", "https://", "postgres://user:", "redis://:", "@host", "@", "/", "+", "_", "-",
	"password", "PASSWORD", "passwd", "pwd", "token", "api_key", "API-KEY", "apikey", "APİKEY", "secret", "credentİal", "private_key",
	"access.key", "auth-key", "export ", "#", " # note", "changeme", "xxxx", "XXXX", "***", "...", "${VAR}", "{{x}}", "<x>", "%(a)s",
	"process.env", "os.environ", "OS.ENVİRON", "os.getenv(", "ENV[", "System.getenv", "vault:", "secrets.", "$HOME", "%s", "%FOO%",
	"{name}", "none", "NULL", "true", "False", "r", "b", "f", "rb", "u",
	"-----BEGIN RSA PRIVATE KEY-----", "-----BEGIN PRIVATE KEY-----", "-----BEGIN PGP PRIVATE KEY BLOCK-----", "-----BEGIN A1 B2 PRIVATE KEY-----",
	"https://hooks.slack.com/services/T0ABC/B0DEF/xyz123",
}

const (
	upper = "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	mixed = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"
	b64   = mixed + "/+="
	urlsf = mixed + "_-"
)

func randomRun(rng *rand.Rand) string {
	sets := []string{upper, mixed, b64, urlsf, "ab", "aaab"}
	set := sets[rng.Intn(len(sets))]
	lengths := []int{1, 3, 8, 10, 15, 16, 17, 20, 22, 35, 36, 39, 40, 41, 45}
	n := lengths[rng.Intn(len(lengths))]
	var b strings.Builder
	for i := 0; i < n; i++ {
		b.WriteByte(set[rng.Intn(len(set))])
	}
	return b.String()
}

func randomLine(rng *rand.Rand) string {
	var b strings.Builder
	for n := rng.Intn(9); n >= 0; n-- {
		if rng.Intn(3) == 0 {
			b.WriteString(randomRun(rng))
		} else {
			b.WriteString(pieces[rng.Intn(len(pieces))])
		}
	}
	return b.String()
}

var paths = []string{"app.py", ".env", "conf/.env.local", "settings.yaml", "a.toml", "x.properties", "package-lock.json", "web/yarn.lock",
	"tests/test_x.py", "src/x_test.go", "a.spec.ts", "conftest.py", "fixtures/a.json", "", "README.md", "app.ini", "dir.env/file"}

func handWritten() [][2]string {
	return [][2]string{
		{"app.py", "AKIAABCDEFGHIJKLMNOP"}, {"app.py", "XAKIAABCDEFGHIJKLMNOP"}, {"app.py", "AKIAABCDEFGHIJKLMNOPQ"},
		{"app.py", "aws_secret_access_key = \"" + strings.Repeat("aB3/", 10) + "\""},
		{"app.py", "aws_secret_key:=" + strings.Repeat("aB3/", 10)}, {"app.py", "aws_secret_key:=" + strings.Repeat("aB3/", 10) + "x"},
		{"app.py", "aws_secret_key==" + strings.Repeat("aB3/", 10)}, {"app.py", "AWS_SECRET_KEY=>" + strings.Repeat("aB3İ", 10)},
		{"app.py", "token = 'ghp_" + strings.Repeat("a1", 18) + "'"}, {"app.py", "xghp_" + strings.Repeat("a1", 18)},
		{"app.py", "url = 'postgres://admin:s3cr3tP4ss@db.example.com/x'"}, {"app.py", "u = 'abc+postgres://admin:pw@db'"},
		{"app.py", "password = \"hunter2hunter2hunter2\""}, {"app.py", "password = f'Zq8#kLm2!vN4pW7x'"}, {"app.py", "password = 'Zq8kLm2vN4pW7xR9'"},
		{".env", "API_KEY=Zq8kLm2vN4pW7xR9tY6"}, {".env", "export SECRET_TOKEN = Zq8kLm2vN4pW7xR9tY6 # comment"}, {".env", "export SECRET_TOKEN=${OTHER}"},
		{"app.py", "secret = os.environ['X'] or 'Zq8kLm2vN4pW7xR9tY6'"}, {"app.py", "api_key: \"\""}, {"app.py", "eyJhbGciOiJIUzI1.eyJzdWIiOiIx.SflKxwRJSMeKKF2QT4"},
		{"app.py", "AIza" + strings.Repeat("x_-1", 8) + "abc"}, {"app.py", "AIza" + strings.Repeat("x_-1", 8) + "abcd"},
		{"app.py", "\u00a0password\u00a0=\u00a0'Zq8kLm2vN4pW7xR9'"}, {".env", "\vPASSWORD=Zq8kLm2vN4pW7xR9tY6\u0085"},
		{"app.py", "credentİal = 'Zq8kLm2vN4pW7xR9tY6'"}, {"app.py", "toſen = 'Zq8kLm2vN4pW7xR9tY6'"}, {"app.py", "\u212aEY"},
		{"app.py", "sk-ant-api03-" + strings.Repeat("Ab", 12)}, {"app.py", strings.Repeat("é", 30)}, {"app.py", ""},
	}
}

func cases() [][2]string {
	rng := rand.New(rand.NewSource(7))
	out := handWritten()
	for i := 0; i < 4000; i++ {
		out = append(out, [2]string{paths[rng.Intn(len(paths))], randomLine(rng)})
	}
	return out
}

func runeOffset(s string, b int) int { return utf8.RuneCountInString(s[:b]) }

type pyLine struct {
	Rules   [][][4]int  `json:"rules"`
	GQ      [][]any     `json:"gq"`
	GB      [][]any     `json:"gb"`
	PH      bool        `json:"ph"`
	Found   [][2]string `json:"found"`
	Skipped [][2]string `json:"skipped"`
	Entropy float64     `json:"entropy"`
	Preview string      `json:"preview"`
	Kinds   []string    `json:"kinds"`
}

const linesCode = `
import scan
out = []
for path, text in json.load(sys.stdin):
    t = text[:scan.MAX_LINE]
    rules = [[[m.start(), m.end(), m.start(g), m.end(g)] for m in p.finditer(t)] for _, p, g in scan.SECRET_RULES]
    gq = [[m.start(m.lastindex), m.group(3)] for m in scan.GENERIC_QUOTED.finditer(t)]
    gb = [[m.start(m.lastindex), m.group(2)] for m in scan.GENERIC_BARE.finditer(t)]
    found, skipped = scan.secrets_in_line(path, text)
    out.append({"rules": rules, "gq": gq, "gb": gb, "ph": bool(scan.PLACEHOLDER.search(t)), "found": found, "skipped": skipped,
                "entropy": scan.entropy(t), "preview": scan.preview(t), "kinds": scan.secrets_in_text(text)})
json.dump(out, sys.stdout, ensure_ascii=False)
`

func TestLinesAsPython(t *testing.T) {
	all := cases()
	var want []pyLine
	python(t, linesCode, all, &want)
	entropyOff := 0
	for i, c := range all {
		path, text := c[0], c[1]
		w := want[i]
		where := fmt.Sprintf("case %d %q %q", i, path, text)
		for r, rl := range secretRules {
			var got [][4]int
			for _, m := range rl.finditer(text) {
				got = append(got, [4]int{runeOffset(text, m.start), runeOffset(text, m.end), runeOffset(text, m.vstart), runeOffset(text, m.vend)})
			}
			if len(got) == 0 && len(w.Rules[r]) == 0 {
				continue
			}
			if !reflect.DeepEqual(got, w.Rules[r]) {
				t.Errorf("%s: rule %s: got %v, want %v", where, rl.kind, got, w.Rules[r])
			}
		}
		var gq [][]any
		for _, loc := range genericQuoted.FindAllStringSubmatchIndex(text, -1) {
			for g := 2; g <= 4; g++ {
				if loc[2*g] >= 0 {
					gq = append(gq, []any{float64(runeOffset(text, loc[2*g])), text[loc[2*g]:loc[2*g+1]]})
					break
				}
			}
		}
		if !(len(gq) == 0 && len(w.GQ) == 0) && !reflect.DeepEqual(gq, w.GQ) {
			t.Errorf("%s: GENERIC_QUOTED: got %v, want %v", where, gq, w.GQ)
		}
		var gb [][]any
		if loc := genericBare.FindStringSubmatchIndex(text); loc != nil {
			gb = append(gb, []any{float64(runeOffset(text, loc[4])), text[loc[4]:loc[5]]})
		}
		if !(len(gb) == 0 && len(w.GB) == 0) && !reflect.DeepEqual(gb, w.GB) {
			t.Errorf("%s: GENERIC_BARE: got %v, want %v", where, gb, w.GB)
		}
		if got := placeholder.MatchString(text); got != w.PH {
			t.Errorf("%s: PLACEHOLDER: got %v", where, got)
		}
		found, skipped := SecretsInLine(path, text)
		if !sameFound(found, w.Found) || !sameFound(skipped, w.Skipped) {
			t.Errorf("%s: got %v %v, want %v %v", where, found, skipped, w.Found, w.Skipped)
		}
		if e := Entropy(text); e != w.Entropy {
			entropyOff++
			if math.Abs(e-w.Entropy) > 1e-14 {
				t.Errorf("%s: entropy %v, want %v", where, e, w.Entropy)
			}
		}
		if got := Preview(text); got != w.Preview {
			t.Errorf("%s: preview %q, want %q", where, got, w.Preview)
		}
		if got := SecretsInText(text); !reflect.DeepEqual(got, append([]string{}, w.Kinds...)) {
			t.Errorf("%s: kinds %v, want %v", where, got, w.Kinds)
		}
	}
	if entropyOff*500 > len(all) {
		t.Errorf("entropy differs from Python's in the last digit for %d of %d values (see TestLog2AsPython)", entropyOff, len(all))
	}
}

func sameFound(got []Found, want [][2]string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i].Kind != want[i][0] || got[i].Value != want[i][1] {
			return false
		}
	}
	return true
}

// Whole diffs: Secrets is json.dumps(secrets(diff), indent=2, ensure_ascii=False), byte for byte.
func diffs() []string {
	rng := rand.New(rand.NewSource(11))
	out := []string{
		"", "not a diff",
		"diff --git a/app.py b/app.py\nindex 1..2 100644\n--- a/app.py\n+++ b/app.py\n@@ -1,2 +1,3 @@\n context\n-old = 1\n+password = 'Zq8kLm2vN4pW7xR9'\n+AKIAABCDEFGHIJKLMNOP\n\\ No newline at end of file\n",
		"diff --git a/gone.py b/gone.py\ndeleted file mode 100644\n--- a/gone.py\n+++ /dev/null\n@@ -1 +0,0 @@\n-AKIAABCDEFGHIJKLMNOP\n",
		"diff --git a/img.png b/img.png\nBinary files a/img.png and b/img.png differ\n",
		"--- a/x.env\n+++ b/x.env\n@@ -0,0 +1,2 @@\n+TOKEN=Zq8kLm2vN4pW7xR9tY6\n+TOKEN=Zq8kLm2vN4pW7xR9tY6\n--- a/y.py\n+++ b/y.py\n@@ -5 +5 @@\n-a\n+b = 'AIza" + strings.Repeat("x_-1", 8) + "abc'\n",
		"diff --git a/a b/a\n@@ -١,٢ +٣ @@\n+AKIAABCDEFGHIJKLMNOP\n",
		"diff --git a/a b/a\n--- a/a\n+++ b/a\n@@ -1,1 +1,1 @@\n x\n+AKIAABCDEFGHIJKLMNOP\n",
		"diff --git a/ b/\n+++ b/\n@@ -1 +1 @@\n+AKIAABCDEFGHIJKLMNOP\n",
	}
	many := []string{"diff --git a/big.py b/big.py\n--- a/big.py\n+++ b/big.py\n@@ -1,0 +1,60 @@\n"}
	for i := 0; i < 60; i++ {
		many = append(many, fmt.Sprintf("+k%d = AKIA%016d\n", i, i))
	}
	out = append(out, strings.Join(many, ""))
	for i := 0; i < 300; i++ {
		var b strings.Builder
		for f := rng.Intn(3); f >= 0; f-- {
			name := paths[rng.Intn(len(paths))]
			if name == "" {
				name = "x"
			}
			fmt.Fprintf(&b, "diff --git a/%s b/%s\n--- a/%s\n+++ b/%s\n", name, name, name, name)
			oldN, newN := rng.Intn(4), rng.Intn(6)
			fmt.Fprintf(&b, "@@ -%d,%d +%d,%d @@\n", 1+rng.Intn(9), oldN, 1+rng.Intn(9), newN)
			for oldN > 0 || newN > 0 {
				switch k := rng.Intn(3); {
				case k == 0 && oldN > 0:
					b.WriteString("-" + randomLine(rng) + "\n")
					oldN--
				case k == 1 && newN > 0:
					b.WriteString("+" + randomLine(rng) + "\n")
					newN--
				case oldN > 0 && newN > 0:
					b.WriteString(" " + randomLine(rng) + "\n")
					oldN--
					newN--
				default:
					if rng.Intn(5) == 0 {
						b.WriteString("garbage\n")
						oldN, newN = 0, 0
					}
				}
			}
		}
		out = append(out, b.String())
	}
	return out
}

const diffsCode = `
import scan
out = []
for diff in json.load(sys.stdin):
    files = [{"path": f["path"], "file": f["file"], "old_file": f["old_file"], "binary": f["binary"], "deleted": f["deleted"],
              "lines": [list(line) for line in f["lines"]]} for f in scan.parse_diff(diff)]
    out.append({"secrets": json.dumps(scan.secrets(diff), indent=2, ensure_ascii=False), "files": files})
json.dump(out, sys.stdout, ensure_ascii=False)
`

func TestDiffsAsPython(t *testing.T) {
	all := diffs()
	var want []struct {
		Secrets string `json:"secrets"`
		Files   any    `json:"files"`
	}
	python(t, diffsCode, all, &want)
	for i, diff := range all {
		if got := pyjson.Pretty(Secrets(diff)); got != want[i].Secrets {
			t.Errorf("diff %d %q:\n got %s\nwant %s", i, diff, got, want[i].Secrets)
		}
		var files []any
		for _, f := range ParseDiff(diff) {
			var lines []any
			for _, l := range f.Lines {
				var old, new any
				if l.HasOld {
					old = float64(l.Old)
				}
				if l.HasNew {
					new = float64(l.New)
				}
				lines = append(lines, []any{l.Sign, old, new, l.Text})
			}
			if lines == nil {
				lines = []any{}
			}
			var file, oldFile any
			if f.HasFile {
				file = f.File
			}
			if f.HasOldFile {
				oldFile = f.OldFile
			}
			files = append(files, map[string]any{"path": f.Path, "file": file, "old_file": oldFile, "binary": f.Binary, "deleted": f.Deleted, "lines": lines})
		}
		if files == nil {
			files = []any{}
		}
		g, _ := json.Marshal(files)
		w, _ := json.Marshal(want[i].Files)
		if string(g) != string(w) {
			t.Errorf("diff %d parse:\n got %s\nwant %s", i, g, w)
		}
	}
}

func TestSecretsInTextAsPython(t *testing.T) {
	texts := []string{"", "\n", "a\nAKIAABCDEFGHIJKLMNOP\rpassword = 'Zq8kLm2vN4pW7xR9'", "x\x1cghp_" + strings.Repeat("a1", 18), "because it is a test fixture"}
	var want [][]string
	python(t, "import scan\njson.dump([scan.secrets_in_text(x) for x in json.load(sys.stdin)], sys.stdout)", texts, &want)
	for i, text := range texts {
		if got := SecretsInText(text); !reflect.DeepEqual(got, append([]string{}, want[i]...)) {
			t.Errorf("%q: got %v, want %v", text, got, want[i])
		}
	}
}
