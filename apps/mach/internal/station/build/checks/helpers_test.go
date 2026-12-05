package checks

import (
	"context"
	"encoding/json/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mach/internal/refusal"
	"mach/internal/station/build/core"
	"mach/internal/testkit"
)

const ticketID = "LOCAL-001"

// The lint stand-in fails on every .py or .md file holding BAD, as the 0.38.1 tests' lint script does.
const lintBody = `found=$(grep -rlI BAD --include='*.py' --include='*.md' --exclude-dir=.git . | sort)
for f in $found; do echo "${f#./}:1: error: BAD is not allowed"; done
[ -z "$found" ]`

// The format stand-in strips trailing spaces from the files named, or from every .py and .md file, and logs its
// arguments.
const formatBody = `echo "$*" >> "$FORMAT_LOG"
if [ $# -gt 0 ]; then files="$*"; else files=$(find . -path ./.git -prune -o -type f \( -name '*.py' -o -name '*.md' \) -print); fi
for f in $files; do
  sed -E 's/[[:space:]]+$//' "$f" > "$f.fmt"
  if cmp -s "$f" "$f.fmt"; then rm "$f.fmt"; else mv "$f.fmt" "$f"; fi
done`

// building is the 0.38.1 fixture of a ticket mid-build (T01 and T02 done, T03 [test] open), with the lint and format
// stand-ins on PATH.
func building(t *testing.T) *testkit.Project {
	t.Helper()
	p := testkit.Fixture(t, "building")
	p.Program("lint-standin", lintBody)
	p.Program("format-standin", formatBody)
	t.Setenv("FORMAT_LOG", filepath.Join(t.TempDir(), "format.log"))
	return p
}

// open reads the ticket's build as a command would.
func open(t *testing.T, p *testkit.Project) *core.Build {
	t.Helper()
	b, err := core.OpenIn(context.Background(), p.Dir, ticketID, core.Options{Now: p.Now})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// set changes the build's record on disk.
func set(t *testing.T, p *testkit.Project, change func(*core.Record)) {
	t.Helper()
	b := open(t, p)
	change(b.Record)
	if err := b.Save(); err != nil {
		t.Fatal(err)
	}
}

func workOf(p *testkit.Project) string { return p.Path(".factory", "worktrees", ticketID, "repo") }

func put(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, text := range files {
		full := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func refused(t *testing.T, err error, code string) string {
	t.Helper()
	r, ok := refusal.As(err)
	if !ok || r.Code != code {
		t.Fatalf("want a refusal under %s, got %v", code, err)
	}
	return r.Message + " " + r.Next
}

func contains(t *testing.T, text string, parts ...string) {
	t.Helper()
	for _, part := range parts {
		if !strings.Contains(text, part) {
			t.Errorf("%q is not in:\n%s", part, text)
		}
	}
}

func s(v string) *string { return &v }

// gates are the gate.evaluated events of a gate in the ticket's lifecycle log.
func gates(t *testing.T, p *testkit.Project, gate string) []map[string]any {
	t.Helper()
	data, err := os.ReadFile(p.Path(".factory", "worktrees", ticketID, "lifecycle.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		var e struct {
			Type string         `json:"type"`
			Data map[string]any `json:"data"`
		}
		if json.Unmarshal([]byte(line), &e) == nil && e.Type == "gate.evaluated" && e.Data["gate"] == gate {
			out = append(out, e.Data)
		}
	}
	return out
}
