package suite

import (
	"context"
	"encoding/json/v2"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	settingsfile "mach/internal/config"
	"mach/internal/refusal"
	"mach/internal/station/build/core"
	"mach/internal/store"
	"mach/internal/testkit"
)

const ticket = "LOCAL-001"

// The sample project's code and tests, as the 0.38.1 tests write them.
const (
	redScenarios = "import unittest\n\nfrom app.invite import invite\n\n# AC-01 AC-02 AC-03 FR-06 FR-08 FR-09 INV-03\n" +
		"class S(unittest.TestCase):\n    def test_fails_politely(self):\n        self.assertEqual(invite('bad'), 'refused')\n"
	sleepCmd = `python3 -c "import time; time.sleep(5)"`
)

// building is the 0.38.1 fixture of a ticket mid-build (T01 and T02 done, T03 to T05 open), opened as a command would.
func building(t *testing.T) (*testkit.Project, *Suite) {
	t.Helper()
	p := testkit.Fixture(t, "building")
	return p, open(t, p)
}

// open reads the ticket's build again, as the next command would.
func open(t *testing.T, p *testkit.Project) *Suite {
	t.Helper()
	b, err := core.OpenIn(context.Background(), p.Dir, ticket, core.Options{Now: p.Now})
	if err != nil {
		t.Fatal(err)
	}
	return New(b, Hooks{TestsIn: testsIn})
}

// work is the ticket's working copy.
func work(p *testkit.Project) string { return p.Path(".factory", "worktrees", ticket, "repo") }

// put writes files into a folder.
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

// config writes .factory/config.json.
func config(t *testing.T, p *testkit.Project, settings string) {
	t.Helper()
	put(t, p.Path(".factory"), map[string]string{"config.json": settings})
}

// configure writes the project's settings and gives them to the suite, as a command started now would read them.
func configure(t *testing.T, p *testkit.Project, s *Suite, settings string) {
	t.Helper()
	config(t, p, settings)
	c, err := settingsfile.Load(p.Dir)
	if err != nil {
		t.Fatal(err)
	}
	s.B.Config = c
}

// disk is build.json as it is on disk now.
func disk(t *testing.T, p *testkit.Project) *core.Record {
	t.Helper()
	rec, err := core.ReadRecord(p.Path(".factory", "worktrees", ticket, "build.json"))
	if err != nil {
		t.Fatal(err)
	}
	return rec
}

// refused fails unless err is a refusal under code, and gives its words.
func refused(t *testing.T, err error, code string) string {
	t.Helper()
	r, ok := refusal.As(err)
	if !ok || r.Code != code {
		t.Fatalf("want a refusal under %s, got %v", code, err)
	}
	return r.Message + " " + r.Next
}

// contains fails unless text holds every part.
func contains(t *testing.T, text string, parts ...string) {
	t.Helper()
	for _, part := range parts {
		if !strings.Contains(text, part) {
			t.Errorf("%q is not in:\n%s", part, text)
		}
	}
}

// gates are the gate.evaluated events of a gate in the ticket's lifecycle log.
func gates(t *testing.T, p *testkit.Project, gate string) []map[string]any {
	t.Helper()
	data, err := os.ReadFile(p.Path(".factory", "worktrees", ticket, "lifecycle.jsonl"))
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

// testsIn stands in for the reader of Python test files (pysource): each def test... in a class, with its body as its
// fingerprint.
func testsIn(source string) (map[string]string, bool) {
	out := map[string]string{}
	class := ""
	var current string
	for _, line := range strings.Split(source, "\n") {
		if m := regexp.MustCompile(`^class (\w+)`).FindStringSubmatch(line); m != nil {
			class, current = m[1], ""
			continue
		}
		if m := regexp.MustCompile(`^(\s*)def (test\w*)`).FindStringSubmatch(line); m != nil {
			current = m[2]
			if m[1] != "" && class != "" {
				current = class + "." + m[2]
			}
			out[current] = ""
			continue
		}
		if current != "" {
			out[current] += line + "\n"
		}
	}
	return out, true
}

// fakeIn is a Suite over a bare folder (not a ticket's working copy) with the fixture's settings and the record given:
// enough for the runner functions, which read only files and the record.
func fakeIn(t *testing.T, dir string, rec *core.Record) *Suite {
	t.Helper()
	p := testkit.Fixture(t, "building")
	s := open(t, p)
	view := s.B.InCheckout(dir)
	if rec != nil {
		view.Record = rec
	}
	return New(view, s.Hooks)
}

func ptr[T any](v T) *T { return &v }

// writeRecord saves a record change straight to build.json, as a 0.38.1 test edits the state file.
func writeRecord(t *testing.T, p *testkit.Project, change func(*core.Record)) {
	t.Helper()
	rec := disk(t, p)
	change(rec)
	if err := store.Write(p.Path(".factory", "worktrees", ticket, "build.json"), rec); err != nil {
		t.Fatal(err)
	}
}
