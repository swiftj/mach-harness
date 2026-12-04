package belt_test

import (
	"encoding/json/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"mach/internal/cli"
	"mach/internal/factory/belt"
	"mach/internal/joined"
	"mach/internal/station/build"
	"mach/internal/station/review"
	"mach/internal/store"
	"mach/internal/testkit"
	"mach/internal/tree"
	"mach/internal/work"
)

const ticketID = "LOCAL-001"

// needs is the belt's needs in tests: the real build and review stations, and nothing of the other Factory parts.
func needs() belt.Needs {
	return belt.Needs{Build: build.New(joined.Build()), Review: review.New(joined.Review()), Version: "test", Program: "/usr/local/bin/mach"}
}

// on is a project with the whole command tree and the belt's commands on it, nothing run as a supervised execution and
// no tracker but the settings'.
func on(t *testing.T, p *testkit.Project, n belt.Needs) *testkit.Project {
	t.Helper()
	root := tree.Root("test")
	// The tree holds the joined belt's commands; the test's belt, with its own needs, takes their place.
	replace(root, belt.Commands(n))
	p.Root = root
	p.Env["ISSUE_PROVIDER"] = ""
	p.Env["MACH_EXECUTION_ID"] = ""
	return p
}

// replace puts each of mine in group in place of the command of its name; a group of the same name has its verbs
// replaced one by one, so the verbs other parts put in it stay.
func replace(group *cli.Command, mine []*cli.Command) {
	for _, m := range mine {
		i := slices.IndexFunc(group.Sub, func(c *cli.Command) bool { return c.Name == m.Name })
		switch {
		case i < 0:
			group.Sub = append(group.Sub, m)
		case len(m.Sub) > 0 && len(group.Sub[i].Sub) > 0:
			replace(group.Sub[i], m.Sub)
		default:
			group.Sub[i] = m
		}
	}
}

func fixture(t *testing.T, name string) *testkit.Project {
	t.Helper()
	return on(t, testkit.Fixture(t, name), needs())
}

func answer(r *testkit.Ran) map[string]any {
	r.T.Helper()
	m := map[string]any{}
	r.OK().Into(&m)
	return m
}

func s(m map[string]any, key string) string { v, _ := m[key].(string); return v }

func cellOf(t *testing.T, p *testkit.Project, id string) *work.Cell {
	t.Helper()
	tk, err := work.At(p.Dir, id, work.Env{Now: p.Now, Getenv: func(string) string { return "" }})
	if err != nil {
		t.Fatal(err)
	}
	c, err := tk.Cell()
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// audit writes a fresh Gold readiness audit at the project's HEAD naming the test command, as /mach audit leaves it.
func audit(p *testkit.Project) {
	head := strings.TrimSpace(p.Git("rev-parse", "HEAD"))
	p.Record(".factory/audit-report.json", map[string]any{"timestamp": store.Stamp(p.Now()), "head": head, "readiness_tier": "Gold",
		"blockers": []string{}, "commands": map[string]any{"test": map[string]any{"command": testCmd}, "lint": map[string]any{"command": nil}}})
}

// The 0.38.1 sample project's tests and code, as tests/test_build.py writes them; the project's own test command is its
// unittest suite.
const (
	redTest      = "import unittest\nfrom app.invite import invite\n\n# Proves FR-01 FR-02 FR-03 FR-04 FR-05 FR-07 INV-01 INV-02 INV-04\nclass T(unittest.TestCase):\n    def test_invite(self):\n        self.assertEqual(invite('a@example.com'), 'sent')\n"
	impl         = "def invite(email):\n    return 'sent'\n"
	scenarioTest = "import unittest\nfrom app.invite import invite, release\n\n# AC-01 AC-02 AC-03 FR-06 FR-08 FR-09 INV-03\nclass S(unittest.TestCase):\n    def test_release(self):\n        self.assertEqual(release(), 'released')\n"
	impl2        = impl + "\n\ndef release():\n    return 'released'\n"
	readme       = "# Sample\n\nAdmins can invite teammates.\n"
	testCmd      = "python3 -m unittest discover -s tests"
	verifyNote   = "Called invite() as a consumer and observed the expected outcome and unchanged seat count."
	reviewNote   = "Read the whole diff against the spec and the evidence, and checked every rule in the review guide."
)

var checks = []string{"AC-01", "AC-02", "AC-03", "R1", "R2", "R3", "R4", "R5"}

var tasks = []struct {
	task, step string
	files      map[string]string
}{
	{"T01", "red", map[string]string{"tests/test_invite.py": redTest}},
	{"T02", "green", map[string]string{"app/invite.py": impl}},
	{"T03", "red", map[string]string{"tests/test_scenarios.py": scenarioTest}},
	{"T04", "green", map[string]string{"app/invite.py": impl2}},
	{"T05", "done", map[string]string{"README.md": readme}},
}

// put writes files in the ticket's working copy, as a builder does.
func put(t *testing.T, p *testkit.Project, files map[string]string) {
	t.Helper()
	for name, text := range files {
		path := p.Path(".factory", "worktrees", ticketID, "repo", name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// flat is v as JSON with its objects' keys in order, so two runs give the same text: a map's own order is random.
func flat(v any) string { data, _ := json.Marshal(v, json.Deterministic(true)); return string(data) }
