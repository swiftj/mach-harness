package dependencies

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func scripts(t *testing.T) string {
	t.Helper()
	dir, err := filepath.Abs("../../../../../skills/intent/scripts")
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func runPy(t *testing.T, code string, args ...string) string {
	t.Helper()
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not here")
	}
	q, _ := json.Marshal(scripts(t))
	prelude := "import sys, json\nsys.dont_write_bytecode = True\nsys.path.insert(0, " + string(q) + ")\nsys.stdout.reconfigure(encoding='utf-8')\nimport dependencies as D\n"
	cmd := exec.Command("python3", append([]string{"-I", "-c", prelude + code}, args...)...)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("python: %v\n%s", err, stderr.String())
	}
	return string(out)
}

func asPython(entries []Entry) []map[string]any {
	out := []map[string]any{}
	for _, e := range entries {
		var manager any
		if e.Manager != "" {
			manager = e.Manager
		}
		out = append(out, map[string]any{"task": e.Task, "name": e.Name, "version": e.Version, "dev": e.Dev, "manager": manager, "folder": e.Folder, "line": e.Line})
	}
	return out
}

var plans = []string{
	"# Plan\n\n## Dependencies\n\n- T02: `zod@3.23.8`\n- T05: `vitest@2.1.4` (dev)\n- T03: `httpx==0.27.2` (uv, in services/api)\n\n## Tasks\n- [ ] T02 [impl] x\n",
	"## Dependencies\n- None.\n",
	"## dependencies  \n<!-- a comment\n- T01: `bad`\n-->\n* T01: `@scope/pkg@1.0.0-rc.1` (DEV, PNPM, in `web/app`).\n+ R2-T04: `go.example.com/mod@v0.0.0-20240101120000-abcdef123456` (go)\n",
	"## Dependencies\n- T01: `a@^1.2.0`\n- T01: `b@1.x`\n- T01: `c@latest`\n- T01: `d`\n- T01: `e@`\n- T01: `../x@1.0.0`\n- T01: `f@1.0.0` (yes)\n- T01: `g@1.0.0` (in ../up)\n- junk line\n",
	"## Dependencies\n- T01: `ok@1.0.0`\n",
	"## Dependencies\r\n- T01: `x@1.0.0` (dev)\r\n- Nonesuch\r\n- none\r\n- T02:`y[extra]==2.0.0` ( cargo , in a/b ) \u2028- T03: `z@١.٢.٣`\n- T04: `ü@1.0.0`\n## Other\n- T09: `q@1.0.0`\n",
	"## Dependencies\n  <!-- one line -->\n- T01: `a@1.0.0`\u00a0\n- T01: `name with space@1.0.0`\n- T01: `a//b@1.0.0`\n- T01: `x@1.0.0` (in )\n- T01: `x@1.0.0` (in a b)\n- T01: `x@*`\n- T01: `x@1.0.0` ((dev))\n",
	"no section at all\n",
	"## Dependencies\n- T01: `a@1.0.0`\n## Dependencies\n- T02: `b@2.0.0`\n",
}

func TestParseIsPythons(t *testing.T) {
	in, _ := json.Marshal(plans)
	want := runPy(t, `for text in json.loads(sys.argv[1]):
    entries, problems = D.parse(text)
    print(json.dumps([entries, problems, D.declared(text, "T01"), D.declared(text, "T02")], sort_keys=True))
`, string(in))
	var got strings.Builder
	for _, text := range plans {
		entries, problems := Parse(text)
		if problems == nil {
			problems = []string{}
		}
		b, _ := json.Marshal([]any{asPython(entries), problems, asPython(Declared(text, "T01")), asPython(Declared(text, "T02"))})
		got.WriteString(normal(t, string(b)) + "\n")
	}
	w := strings.Split(want, "\n")
	for i, line := range strings.Split(got.String(), "\n") {
		if line != normal(t, w[i]) {
			t.Errorf("plan %d:\n got %s\nwant %s", i, line, w[i])
		}
	}
}

// normal reads JSON and writes it again with Go, so two encoders' spellings (escapes) do not differ.
func normal(t *testing.T, s string) string {
	if s == "" {
		return ""
	}
	var v any
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		t.Fatalf("%v: %s", err, s)
	}
	b, _ := json.Marshal(v)
	return string(b)
}

func TestSplitSpecAndCommandArePythons(t *testing.T) {
	specs := []string{"a@1", "@s/a@2", "@s/a", "a==1.0", " a == 1 ", "a", "a@", "@", "a@b@c", "a==b==c", "x@\u00a01.0\u3000"}
	in, _ := json.Marshal(specs)
	want := runPy(t, `for s in json.loads(sys.argv[1]): print(json.dumps(D.split_spec(s)))
pk = [{"name": "a{version}", "version": "1"}, {"name": "b", "version": "{name}"}]
for m in D.ORDER:
    print(json.dumps([D.command(m, pk, False), D.command(m, pk, True), D.MANAGERS[m]["dev"] is None, D.MANAGERS[m].get("records") is False]))
`, string(in))
	var got strings.Builder
	for _, s := range specs {
		n, v := SplitSpec(s)
		b, _ := json.Marshal([]string{n, v})
		got.WriteString(string(b) + "\n")
	}
	pk := []Entry{{Name: "a{version}", Version: "1"}, {Name: "b", Version: "{name}"}}
	for _, m := range Order {
		b, _ := json.Marshal([]any{Command(m, pk, false), Command(m, pk, true), Managers[m].Dev == nil, !Managers[m].Records})
		got.WriteString(string(b) + "\n")
	}
	g, w := strings.Split(got.String(), "\n"), strings.Split(want, "\n")
	for i := range g {
		if normal(t, g[i]) != normal(t, w[i]) {
			t.Errorf("\n got %s\nwant %s", g[i], w[i])
		}
	}
}

func TestDetectIsPythons(t *testing.T) {
	sets := [][]string{{}, {"package.json"}, {"package.json", "pnpm-lock.yaml"}, {"yarn.lock", "bun.lock", "uv.lock", "requirements.txt"},
		{"go.mod", "Cargo.toml", "setup.cfg"}, {"poetry.lock", "go.sum", "Cargo.lock", "npm-shrinkwrap.json"}, {"dir:package.json", "requirements.txt"}}
	var folders []string
	for _, files := range sets {
		dir := t.TempDir()
		for _, f := range files {
			if name, ok := strings.CutPrefix(f, "dir:"); ok {
				os.Mkdir(filepath.Join(dir, name), 0o755)
			} else {
				os.WriteFile(filepath.Join(dir, f), nil, 0o644)
			}
		}
		folders = append(folders, dir)
	}
	in, _ := json.Marshal(folders)
	want := runPy(t, `from pathlib import Path
for f in json.loads(sys.argv[1]): print(json.dumps(D.detect(Path(f))))
`, string(in))
	var got strings.Builder
	for _, f := range folders {
		b, _ := json.Marshal(Detect(f))
		got.WriteString(string(b) + "\n")
	}
	if strings.ReplaceAll(got.String(), " ", "") != strings.ReplaceAll(want, " ", "") {
		t.Errorf("\n got %s\nwant %s", got.String(), want)
	}
}
