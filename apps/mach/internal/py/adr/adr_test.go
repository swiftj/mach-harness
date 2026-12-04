package adr

// Every test here runs the real adr.py (skills/intent/scripts) on the same inputs and compares its answer, as
// json.dumps writes it, with the Go function's, as pyjson.Dumps writes it.

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"mach/internal/py/pyjson"
)

func scriptsDir(t *testing.T) string {
	t.Helper()
	_, file, _, _ := runtime.Caller(0)
	dir, err := filepath.Abs(filepath.Join(filepath.Dir(file), "..", "..", "..", "..", "..", "skills", "intent", "scripts"))
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

// python runs `body` with adr imported and `data` (the inputs, as JSON) loaded; body sets `out`, which is printed
// as json.dumps(out).
func python(t *testing.T, data any, body string) string {
	t.Helper()
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not here")
	}
	input := filepath.Join(t.TempDir(), "input.json")
	if err := os.WriteFile(input, []byte(pyjson.Dumps(data)), 0o644); err != nil {
		t.Fatal(err)
	}
	code := "import sys, json\nsys.path.insert(0, sys.argv[1])\nimport adr\ndata = json.load(open(sys.argv[2], encoding='utf-8'))\n" +
		body + "\nsys.stdout.write(json.dumps(out))\n"
	cmd := exec.Command("python3", "-I", "-c", code, scriptsDir(t), input)
	cmd.Env = append(os.Environ(), "PYTHONDONTWRITEBYTECODE=1")
	got, err := cmd.Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			t.Fatalf("python failed: %v\n%s", err, exit.Stderr)
		}
		t.Skipf("python3 cannot run: %v", err)
	}
	return string(got)
}

func compare(t *testing.T, what string, want string, got any) {
	t.Helper()
	if g := pyjson.Dumps(got); g != want {
		wl, gl := splitTop(want), splitTop(g)
		for i := range min(len(wl), len(gl)) {
			if wl[i] != gl[i] {
				t.Errorf("%s: first difference at item %d\n got %s\nwant %s", what, i, gl[i], wl[i])
				return
			}
		}
		t.Errorf("%s:\n got %s\nwant %s", what, g, want)
	}
}

// splitTop splits a JSON list into its items (by reloading), so a failure names the case that differs.
func splitTop(s string) []string {
	v, err := pyjson.Loads([]byte(s))
	if err != nil {
		return []string{s}
	}
	l, ok := v.([]any)
	if !ok {
		return []string{s}
	}
	out := make([]string, len(l))
	for i, e := range l {
		out[i] = pyjson.Dumps(e)
	}
	return out
}

func strs(items []string) []any { return anyList(items) }

// ---------------------------------------------------------------- the Unicode rules Python's str and re use

func TestUnicodeRulesArePythons(t *testing.T) {
	want := python(t, nil, `import re, unicodedata
space, resp, digit, low, unprintable = [], [], [], [], []
for c in range(0x110000):
    if 0xD800 <= c < 0xE000:
        continue
    ch = chr(c)
    if ch.isspace(): space.append(c)
    if re.match(r"\s", ch): resp.append(c)
    if re.match(r"\d", ch): digit.append([c, int(ch)])
    l = ch.lower()
    if l != ch and any(x in "abcdefghijklmnopqrstuvwxyz0123456789" for x in l): low.append([c, l])
    if c >= 0x7f and not ch.isprintable(): unprintable.append(c)
out = [space, resp, digit, low, len(unprintable), repr("".join(chr(c) for c in unprintable[:3000:7]))]`)
	space, digits, low, unprintable := []any{}, []any{}, []any{}, []rune{}
	for c := rune(0); c < 0x110000; c++ {
		if c >= 0xd800 && c < 0xe000 {
			continue
		}
		if isSpace(c) {
			space = append(space, int64(c))
		}
		if strings.ContainsRune(digitsOf(c), c) {
			digits = append(digits, []any{int64(c), int64(digitValue(c))})
		}
		if l := lower(string(c)); l != string(c) && strings.ContainsAny(l, "abcdefghijklmnopqrstuvwxyz0123456789") {
			low = append(low, []any{int64(c), l})
		}
		if c >= 0x7f && reprString(string(c)) != "'"+string(c)+"'" {
			unprintable = append(unprintable, c)
		}
	}
	sample := []rune{}
	for i := 0; i < 3000 && i < len(unprintable); i += 7 {
		sample = append(sample, unprintable[i])
	}
	compare(t, "unicode", want, []any{space, space, digits, low, int64(len(unprintable)), reprString(string(sample))})
}

var ndRE = regexp.MustCompile(`^` + digit + `$`)

// digitsOf is the character itself when Go's `\p{Nd}` (what the patterns use for `\d`) matches it.
func digitsOf(c rune) string {
	if ndRE.MatchString(string(c)) {
		return string(c)
	}
	return ""
}

// ---------------------------------------------------------------- the folder, bounded text, the cell's records

func TestFolderOfAndInFolder(t *testing.T) {
	configs := []any{
		nil, "x", []any{}, pyjson.M(), pyjson.M("adr", "docs"), pyjson.M("adr", pyjson.M()),
		pyjson.M("adr", pyjson.M("dir", nil)), pyjson.M("adr", pyjson.M("dir", "decisions")),
		pyjson.M("adr", pyjson.M("dir", " /docs/decisions/ ")), pyjson.M("adr", pyjson.M("dir", "/abs")),
		pyjson.M("adr", pyjson.M("dir", "~/x")), pyjson.M("adr", pyjson.M("dir", "a\\b")), pyjson.M("adr", pyjson.M("dir", "c:x")),
		pyjson.M("adr", pyjson.M("dir", "a//b")), pyjson.M("adr", pyjson.M("dir", "a/./b")), pyjson.M("adr", pyjson.M("dir", "../x")),
		pyjson.M("adr", pyjson.M("dir", ".factory/adr")), pyjson.M("adr", pyjson.M("dir", "")), pyjson.M("adr", pyjson.M("dir", "  ")),
		pyjson.M("adr", pyjson.M("dir", "///")), pyjson.M("adr", pyjson.M("dir", 5)), pyjson.M("adr", pyjson.M("dir", 1.5)),
		pyjson.M("adr", pyjson.M("dir", true)), pyjson.M("adr", pyjson.M("dir", []any{"a", 1, nil, "it's"})),
		pyjson.M("adr", pyjson.M("dir", pyjson.M("k", "v\"'"))), pyjson.M("adr", pyjson.M("dir", "\u00a0docs/adr\u3000")),
		pyjson.M("adr", pyjson.M("dir", "x\x01y\u200bz\u00e9\U0001F600"+strings.Repeat("long", 30))),
		pyjson.M("adr", pyjson.M("dir", "docs\\adr\n'\"")),
	}
	want := python(t, configs, "out = [list(adr.folder_of(c)) for c in data]")
	got := []any{}
	for _, c := range configs {
		folder, problem := FolderOf(c)
		var p any
		if problem != "" {
			p = problem
		}
		got = append(got, []any{folder, p})
	}
	compare(t, "folder_of", want, got)

	pairs := [][2]string{{"docs/adr", "docs/adr"}, {"docs/adr/0001-x.md", "docs/adr"}, {"docs/adr/sub/x.md", "docs/adr/"},
		{"docs/adrx/y", "docs/adr"}, {"docs", "docs/adr"}, {"x", ""}, {"/x", ""}, {"a/b", "a//"}}
	input := []any{}
	for _, p := range pairs {
		input = append(input, []any{p[0], p[1]})
	}
	want = python(t, input, "out = [adr.in_folder(n, f) for n, f in data]")
	got = []any{}
	for _, p := range pairs {
		got = append(got, InFolder(p[0], p[1]))
	}
	compare(t, "in_folder", want, got)
}

func TestBounded(t *testing.T) {
	values := []any{nil, "", int64(0), false, true, int64(7), 2.5, []any{}, []any{"a", 1}, pyjson.M("k", nil), "plain",
		"tab\tnew\nline\rcr\x00nul\x7fdel\u0085c1\u009f\u00a0nbsp\u2028ls\U0001F600", strings.Repeat("é", 50), strings.Repeat("x", 6001)}
	limits := []int{0, 1, 10, 49, 50, 300, 6000}
	input := []any{values, anyList(limits)}
	want := python(t, input, "out = [[adr.bounded(v, n) for n in data[1]] + [adr.bounded(v)] for v in data[0]]")
	got := []any{}
	for _, v := range values {
		row := []any{}
		for _, n := range limits {
			row = append(row, Bounded(v, n))
		}
		got = append(got, append(row, Bounded(v, TextLimit)))
	}
	compare(t, "bounded", want, got)
}

func TestCellRecords(t *testing.T) {
	cells := []any{
		pyjson.M(),
		pyjson.M("adrs", "x"),
		pyjson.M("adrs", pyjson.M("proposed", []any{pyjson.M("id", "ADR-0007"), pyjson.M("id", "ADR-0008"), "junk", pyjson.M()})),
		pyjson.M("adrs", pyjson.M("proposed", []any{pyjson.M("id", "ADR-0007"), pyjson.M("id", "ADR-0008")}),
			"adr_acceptances", []any{pyjson.M("id", "ADR-0008", "by", "Ann"), 3, nil}),
		pyjson.M("adrs", pyjson.M("proposed", []any{pyjson.M("id", 1), pyjson.M("id", 2.0), pyjson.M("id", true), pyjson.M("id", nil)}),
			"adr_acceptances", []any{pyjson.M("id", 1.0), pyjson.M("id", false), pyjson.M()}),
		pyjson.M("adrs", pyjson.M("proposed", "text"), "adr_acceptances", "text", "adr_exceptions", "text"),
		pyjson.M("adrs", pyjson.M("proposed", pyjson.M("id", "x")), "adr_acceptances", pyjson.M("a", 1), "adr_exceptions", pyjson.M("a", 1)),
		pyjson.M("adr_exceptions", []any{pyjson.M("adr", "ADR-0001", "by", "Ann", "reason", "why", "at", "t"), "x", pyjson.M("adr", "ADR-0002")}),
		pyjson.M("adr_exceptions", 0, "adr_acceptances", false, "adrs", pyjson.M("proposed", 0.0)),
		pyjson.M("adr_exceptions", 5),
		pyjson.M("adr_acceptances", true),
		pyjson.M("adrs", pyjson.M("proposed", 2.5)),
		pyjson.M("adrs", pyjson.M("proposed", []any{pyjson.M("id", []any{"x"})})),
		pyjson.M("adr_acceptances", []any{pyjson.M("id", pyjson.M())}),
	}
	want := python(t, cells, `def guard(f, c):
    try:
        return f(c)
    except TypeError as e:
        return {"TypeError": str(e)}
out = [[adr.planned_record(c), guard(adr.pending_acceptance, c), guard(adr.exceptions, c)] for c in data] + [adr.planned_record(None), adr.planned_record([])]`)
	got := []any{}
	guard := func(v any, err error) any {
		if err != nil {
			var te *TypeError
			if !errors.As(err, &te) {
				t.Fatalf("unexpected error %v", err)
			}
			return pyjson.M("TypeError", te.Message)
		}
		return v
	}
	for _, c := range cells {
		m := c.(*pyjson.Map)
		pending, err1 := PendingAcceptance(m)
		excepted, err2 := Exceptions(m)
		got = append(got, []any{PlannedRecord(m), guard(pending, err1), guard(excepted, err2)})
	}
	got = append(got, PlannedRecord(nil), PlannedRecord([]any{}))
	compare(t, "cell records", want, got)
}

// ---------------------------------------------------------------- parsing

var parseCases = [][2]string{
	{"docs/adr/0001-use-postgres.md", "---\nstatus: accepted\ndate: 2026-11-17\napplies-to:\n  - path:services/api/**\n  - app:api\n  - topic:database\nserves: TN-01@2, TN-04@1\n---\n\n# Use PostgreSQL for every service's own data\n\n## Decision Outcome\n\nPostgres.\n"},
	{"docs/adr/0002-x.md", "no header here\n# Title"},
	{"docs/adr/0003-x.md", "---\nstatus: accepted\n# Title\n"},
	{"docs/adr/0004-x.md", "---\nstatus:\taccepted\n\tapplies-to: all\n---\n# T"},
	{"docs/adr/0005-x.md", "---\n  - orphan\nstatus: proposed\n---\n# T"},
	{"docs/adr/0006-x.md", "---\nnot a pair\nstatus: proposed\n  - after-bad\n---\n# T"},
	{"docs/adr/0007-x.md", "---\nstatus: proposed\nstatus: accepted\n---\n# T"},
	{"docs/adr/0008-x.md", "---\nstatus: accepted\napplies-to: [path:src/**, 'topic:storage', \"app:web\"]\n---\n# T"},
	{"docs/adr/0009-x.md", "---\nstatus: accepted\napplies-to: [path:src/**\n---\n# T"},
	{"docs/adr/0010-x.md", "---\nstatus: accepted\napplies-to: []\n---\n# T"},
	{"docs/adr/0011-x.md", "---\nstatus: 'accepted'\ndate: \"\"\nk: '\n---\n# T"},
	{"docs/adr/0012-x.md", "---\r\n# a comment\r\n\r\nstatus: accepted\r\napplies-to:\r\n  - topic:testing\r\n---\r\n# Windows title  \r\n"},
	{"docs/adr/0013-x.md", "\ufeff\ufeff---\nstatus: accepted\n---\n# With BOM"},
	{"docs/adr/0014-x.md", "---\nstatus: superseded by [ADR-0009](0009-x.md)\n---\n# T"},
	{"docs/adr/0015-x.md", "---\nstatus: Superseded By adr-0009\n---\n# T"},
	{"docs/adr/0016-x.md", "---\nstatus: SUPERSEDED BY ADR-0009 (x)\n---\n# T"},
	{"docs/adr/0017-x.md", "---\nstatus: \u017fuperseded by ADR-0001\n---\n# T"},
	{"docs/adr/0018-x.md", "---\nstatus: [accepted, 'b']\n---\n# T"},
	{"docs/adr/0019-x.md", "---\nstatus: superseded\n---\n# T"},
	{"docs/adr/0020-x.md", "---\ndate: 2026\n---\n# T"},
	{"docs/adr/0021-x.md", "---\nstatus: accepted\napplies_to: all\nappliesTo: all\nApplies-To: all\napplies to: all\n---\n# T"},
	{"docs/adr/0022-x.md", "---\nstatus: accepted\napplies-to:\n  - path:/abs\n  - path:a/../b\n  - path:a[1]\n  - path:\n  - app:foo\n  - app:web\n  - topic:Bad\n  - topic:good-one\n  - foo\n  - all\n  - '  path:x/*.go  '\n---\n# T"},
	{"docs/adr/0023-x.md", "---\nstatus: accepted\napplies-to: all\n---\n# T"},
	{"docs/adr/0024-x.md", "---\nstatus: accepted\napplies-to:\n---\n# T"},
	{"docs/adr/0025-x.md", "---\nstatus: accepted\napplies-to: ''\n---\n# T"},
	{"docs/adr/0026-x.md", "---\nstatus: accepted\nserves: TN-01@2, TN-01@3, TN-1@1, TN-02@0, , TN-99@12\n---\n# T"},
	{"docs/adr/0027-x.md", "---\nstatus: accepted\nserves:\n---\n# T"},
	{"docs/adr/0028-x.md", "---\nstatus: accepted\nserves:\n  - TN-03@1\n  - TN-\u0664\u0665@\u0661\u0662\n  - ' '\n---\n# T"},
	{"docs/adr/0029-x.md", "---\nstatus: accepted\n---\n```\n# Not the title\n```\n~~~md\n# nor this\n~~~\n#NoSpace\n#    \n  # indented\n#   The real title   \n# second"},
	{"docs/adr/0030-x.md", "---\nstatus: accepted\n---\nno heading at all\n## level two"},
	{"docs/adr/0031-x.md", "---\nstatus: accepted\n---\n# " + strings.Repeat("Ü", 250)},
	{"0032-at-root.md", "---\nstatus: proposed\n---\n# T"},
	{"docs/adr/32-bad-name.md", "---\nstatus: proposed\n---\n# T"},
	{"docs/adr/0033-Upper.md", "---\nstatus: proposed\n---\n# T"},
	{"docs/adr/\u0660\u0660\u0663\u0664-arabic.md", "---\nstatus: accepted\n---\n# T"},
	{"docs/adr/0035-x.md\n", "---\nstatus: accepted\n---\n# T"},
	{"docs/adr/0036-x.md", "---\nstatus: accepted\n---\n# " + strings.Repeat("x", 200001)},
	{"docs/adr/0037-x.md", "---\nstatus:\u00a0accepted\n\u3000- item\napplies-to:\n\u00a0- topic:x\n---\n#\u00a0Unicode spaces\u3000"},
	{"docs/adr/0038-x.md", "---\n\x1ckey: v\nstatus: accepted\n---\n# T"},
	{"docs/adr/0039-x.md", "---\nstatus: accepted\n-  dash-at-start\nlist:\n- top-level item\n---\n# T"},
	{"docs/adr/0040-x.md", "---\nstatus : accepted\n:x: y\nkey:value\nkey2:  \n  key3: v\n---\n# T"},
	{"docs/adr/0041-x.md", "---\nstatus: deprecated\n---\n# T"},
	{"docs/adr/0042-x.md", "---\nstatus: rejected\n---\n# T"},
	{"docs/adr/0043-x.md", "---"},
	{"docs/adr/0044-x.md", ""},
	{"docs/adr/0045-x.md", "---\n---\n# T"},
	{"docs/adr/0046-x.md", "---\nstatus: accepted\n---\r\n# T\r"},
	{"docs/adr/0047-x.md", "---\nstatus: superseded by ADR-\u0661\u0662\u0663\u0664\n---\n# T"},
}

func TestParse(t *testing.T) {
	input := []any{}
	for _, c := range parseCases {
		input = append(input, []any{c[0], c[1]})
	}
	want := python(t, input, "out = [adr.parse(text, name) for name, text in data]")
	got := []any{}
	for _, c := range parseCases {
		got = append(got, Parse(c[1], c[0]))
	}
	compare(t, "parse", want, got)

	want = python(t, input, "out = [list(adr.front_matter(text)) for name, text in data]")
	got = []any{}
	for _, c := range parseCases {
		fields, body, problems := FrontMatter(c[1])
		got = append(got, []any{fields, body, strs(problems)})
	}
	compare(t, "front_matter", want, got)
}

func TestCheckAppliesAndServes(t *testing.T) {
	values := []any{"all", "", "path:", []any{}, []any{"  path:src/**  ", "app:cli", "x"}, "TN-01@1,TN-02@2", []any{"TN-01@1", "TN-01@1"},
		"TN-01@99999999999999999", ",,", []any{" ", ""}}
	want := python(t, values, "out = [[list(adr.check_applies(v)), list(adr.check_serves(v))] for v in data]")
	got := []any{}
	for _, v := range values {
		a, ap := CheckApplies(v)
		s, sp := CheckServes(v)
		got = append(got, []any{[]any{strs(a), strs(ap)}, []any{anyList(s), strs(sp)}})
	}
	// Python's int has no limit: the one known difference (a revision beyond an int64) is left out of the comparison.
	wl, gl := splitTop(want), splitTop(pyjson.Dumps(got))
	for i := range wl {
		if i == 7 {
			continue
		}
		if wl[i] != gl[i] {
			t.Errorf("case %d:\n got %s\nwant %s", i, gl[i], wl[i])
		}
	}
}

// ---------------------------------------------------------------- selecting

func TestGlobMatch(t *testing.T) {
	patterns := []string{"src/**", "src/**/", "src/", "src", "**/*.go", "**", "*", "src/*.go", "src/?.go", "a.b/c+d(e)", "src/**/test_*.py",
		"/abs", "../x", "a/./b", "a[1]", "a{b}", "a!", "", "~x", "a\\b", "src/**x", "é/*"}
	paths := []string{"src", "src/a.go", "src/b/c.go", "./src/a.go", "a.go", "lib/x/y.go", "src/a.go\n", "src\n", "src/x.go/z", "a.b/c+d(e)/f",
		"aXb/c+d(e)", "src/test_a.py", "src/k/test_b.py", "srcx/a.go", "é/z", "", "src/ab.go", "src/a\nb.go"}
	input := []any{strs(patterns), strs(paths)}
	want := python(t, input, "out = [[adr.glob_match(p, f) for f in data[1]] + [adr.glob_problem(p)] for p in data[0]]")
	got := []any{}
	for _, p := range patterns {
		row := []any{}
		for _, f := range paths {
			row = append(row, GlobMatch(p, f))
		}
		var problem any
		if pr := GlobProblem(p); pr != "" {
			problem = pr
		}
		got = append(got, append(row, problem))
	}
	compare(t, "glob_match", want, got)
}

func TestWords(t *testing.T) {
	values := []any{nil, "", int64(0), int64(12), 1.5, true, []any{"a"}, "Hello World", "data-base, two-word-thing; PostgreSQL 16!",
		"İstanbul KELVIN \u212a ﬃ x--y -a- a-1-b", "café naïve ÆØÅ", "snake_case and CamelCase"}
	want := python(t, values, "out = [adr.words(v) for v in data]")
	got := []any{}
	for _, v := range values {
		got = append(got, strs(Words(v)))
	}
	compare(t, "words", want, got)
}

func TestCellTopics(t *testing.T) {
	type files map[string]string
	cases := []files{
		{},
		{"spec.json": `{"title": "Store orders in Postgres", "functional_requirements": [{"text": "FR one: cache-layer"}, "x", {"text": 5}],
			"invariants": [{"text": null}], "scenarios": [{"title": "Happy path"}, {"text": "not read"}]}`,
			"plan.md": "# Plan\n\n## Engineering decisions\n\nUse Redis for the cache.\n\n## Tasks\n\nnot this\n"},
		{"spec.json": `{"title": 42, "scenarios": "text"}`, "plan.md": "## Engineering decisions\n## Next"},
		{"spec.json": `[1, 2]`, "plan.md": "##\nEngineering decisions  \n\n  words here\n##\tnot here"},
		{"spec.json": "\ufeff{\"title\": \"bom\"}", "plan.md": "## Engineering decisions\r\nCRLF words\r\n## Other\r\n"},
		{"spec.json": `{not json`, "plan.md": "## engineering decisions\nlowercase heading is not it"},
		{"spec.json": `{"title": {"k": "Dict-Title"}, "invariants": {"k": 1}}`, "plan.md": "intro\n## Engineering decisions\n\nlast section, to the end ## not a heading\n##no-space"},
		{"plan.md": "## Engineering decisions\n\n## Engineering decisions\nsecond"},
		{"plan.md": "## Engineering decisions   x\nnot a match\n## Engineering decisions\u00a0\nnbsp heading words"},
		{"spec.json": `{"title": "t", "functional_requirements": 3}`},
		{"spec.json": `{"title": "t", "scenarios": true}`},
		{"plan.md": "## Engineering decisions\nbad \xff bytes"},
		{"spec.json": "{\"title\": \"bad \xff\"}", "plan.md": "## Engineering decisions\nok"},
	}
	roots := []any{}
	for _, c := range cases {
		root := filepath.Join(t.TempDir(), "cell")
		if err := os.MkdirAll(root, 0o755); err != nil {
			t.Fatal(err)
		}
		for name, text := range c {
			if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		roots = append(roots, root)
	}
	want := python(t, roots, `out = []
for root in data:
    try:
        out.append(adr.cell_topics(root))
    except Exception as e:
        out.append({"error": type(e).__name__})`)
	got := []any{}
	for _, root := range roots {
		topics, err := CellTopics(root.(string))
		switch {
		case err == nil:
			got = append(got, strs(topics))
		case errors.As(err, new(*TypeError)):
			got = append(got, pyjson.M("error", "TypeError"))
		default:
			got = append(got, pyjson.M("error", "UnicodeDecodeError"))
		}
	}
	compare(t, "cell_topics", want, got)
}

func TestSelect(t *testing.T) {
	records := []*pyjson.Map{
		pyjson.M("id", "ADR-0001", "title", "All", "file", "docs/adr/0001-a.md", "copy", "adrs/x.md", "applies_to", []any{"all"}, "binding", true, "decision", "d"),
		pyjson.M("id", "ADR-0002", "title", "Paths", "applies_to", []any{"path:src/**", "path:lib/*.go"}, "binding", true),
		pyjson.M("id", "ADR-0003", "applies_to", []any{"app:api", "topic:database"}, "binding", false, "text", "dropped by public", "origin", "main"),
		pyjson.M("id", "ADR-0004", "applies_to", []any{"topic:cache-layer", "path:/abs/**", "app:"}, "binding", true, "serves", []any{}),
		pyjson.M("id", nil, "applies_to", []any{}, "binding", true, "committed", false),
		pyjson.M("id", "ADR-0006", "binding", true),
		Parse(parseCases[0][1], parseCases[0][0]),
	}
	cases := []SelectOpts{
		{BindingOnly: true},
		{BindingOnly: false},
		{Files: []string{"src/a.go"}, BindingOnly: false},
		{Files: []string{"./src/a.go", "src/b/c.go", "lib/x.go", "lib/y/z.go", "services/api/main.go"}, AppType: "api", Topics: []string{"database", "cache-layer"}, BindingOnly: false},
		{Files: []string{"lib/x.go"}, AppType: "web", Named: []string{"ADR-0003", "ADR-0006"}, BindingOnly: true},
		{Named: []string{"ADR-0003"}, BindingOnly: false},
	}
	input := []any{}
	for _, r := range records {
		input = append(input, r)
	}
	optsIn := []any{}
	for _, c := range cases {
		var app any
		if c.AppType != "" {
			app = c.AppType
		}
		optsIn = append(optsIn, pyjson.M("files", strs(c.Files), "app_type", app, "topics", strs(c.Topics), "named", strs(c.Named), "binding_only", c.BindingOnly))
	}
	want := python(t, []any{input, optsIn}, "out = [adr.select(data[0], **o) for o in data[1]]")
	got := []any{}
	for _, c := range cases {
		got = append(got, anyList(Select(records, c)))
	}
	compare(t, "select", want, got)
}

// ---------------------------------------------------------------- a decision's parts

func TestDecisionParts(t *testing.T) {
	texts := []string{
		"# T\n\n## Decision Outcome\n\nUse Postgres.\nBecause.\n\n### Consequences\n\n- Good\n",
		"# T\n\n## Decision Outcome\n\nUse Postgres.\n\nSettled with the engineer:\n\n- Version: 16\n- Host: RDS\n\nNot decided here (the engineer chose to leave these open; a plan that needs one proposes its own decision):\n- Backups: later\n\n## More Information\n",
		"# T\n\n  ## Decision Outcome  \n\nNot decided here (the engineer chose to leave these open; a plan that needs one proposes its own decision):\n\n\n- after two blanks\nSettled with the engineer:\n-not an item\n",
		"# T\n\n## Context\n\nNo outcome here.\n",
		"",
		"## Decision Outcome",
		"## Decision Outcome\r\nCRLF decision\r\n### Consequences\r\n",
		"## Decision Outcome\n\u00a0\nDecision\n#\u00a0next top heading\nafter",
		"## Decision Outcome\nA\n### Sub\nSettled with the engineer:\n- hidden after the sub heading\n",
		"## Decision Outcome\nSettled with the engineer:\n- one\n## Decision Outcome\nsecond",
	}
	want := python(t, texts, `out = []
for text in data:
    try:
        out.append(adr.decision_parts(text))
    except adr.ADRError as e:
        out.append({"ADRError": str(e)})`)
	got := []any{}
	for _, text := range texts {
		parts, err := DecisionParts(text)
		if err != nil {
			got = append(got, pyjson.M("ADRError", err.Error()))
			continue
		}
		got = append(got, pyjson.M("decision", parts.Decision, "settled", strs(parts.Settled), "not_decided", strs(parts.NotDecided),
			"start", parts.Start, "end", parts.End))
	}
	compare(t, "decision_parts", want, got)

	consts := python(t, nil, "out = [adr.DATA_NOTE, adr.SETTLED_MARK, adr.NOT_DECIDED_MARK, adr.DEFAULT_DIR, adr.MAX_BYTES, adr.TEXT_LIMIT, list(adr.STATUSES), list(adr.APP_TYPES)]")
	compare(t, "constants", consts, []any{DataNote, SettledMark, NotDecidedMark, DefaultDir, MaxBytes, TextLimit, strs(Statuses), strs(AppTypes)})
}
