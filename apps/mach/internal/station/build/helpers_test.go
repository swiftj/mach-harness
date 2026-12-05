package build

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mach/internal/cli"
	"mach/internal/station/build/core"
	"mach/internal/store"
	"mach/internal/testkit"
	"mach/internal/work"
)

const ticket = "LOCAL-001"

// fixture is a 0.38.1 fixture project with the build station's commands as its command tree.
type fixture struct {
	*testkit.Project
	work string
}

func newFixture(t *testing.T, name string) *fixture {
	t.Helper()
	p := testkit.Fixture(t, name)
	p.Root = &cli.Command{Name: "mach", Sub: Commands(Needs{})}
	f := &fixture{Project: p, work: p.Path(".factory", "worktrees", ticket, "repo")}
	f.audit()
	return f
}

// audit writes a fresh Gold audit at the project's HEAD, so the start's gate passes.
func (f *fixture) audit() {
	f.T.Helper()
	head := strings.TrimSpace(f.Git("rev-parse", "HEAD"))
	f.Record(".factory/audit-report.json", map[string]any{"timestamp": store.Stamp(f.Now()), "head": head, "readiness_tier": "Gold",
		"blockers": []string{}, "commands": map[string]any{"test": map[string]any{"command": "python3 -m unittest discover -s tests"}}})
}

// build is the ticket's build as it is on disk.
func (f *fixture) build() *core.Build {
	f.T.Helper()
	b, err := core.OpenIn(context.Background(), f.Dir, ticket, core.Options{Now: f.Now})
	if err != nil {
		f.T.Fatal(err)
	}
	return b
}

// cell is the ticket's cell.json.
func (f *fixture) cell() *work.Cell {
	f.T.Helper()
	return f.build().Info
}

// put writes files in the ticket's working copy.
func (f *fixture) put(files map[string]string) {
	f.T.Helper()
	for name, text := range files {
		path := filepath.Join(f.work, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			f.T.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			f.T.Fatal(err)
		}
	}
}

// ReadIn is a file of the ticket's working copy.
func (f *fixture) ReadIn(name string) string {
	f.T.Helper()
	data, err := os.ReadFile(filepath.Join(f.work, name))
	if err != nil {
		f.T.Fatal(err)
	}
	return string(data)
}

// read is a file of the ticket's folder.
func (f *fixture) read(name string) string {
	f.T.Helper()
	return f.Read(filepath.Join(".factory", "worktrees", ticket, name))
}

// events are the ticket's lifecycle events of one type.
func (f *fixture) events(typ string) []work.Event {
	var out []work.Event
	for _, e := range f.build().Log().Events() {
		if e.Type == typ {
			out = append(out, e)
		}
	}
	return out
}

// gate is the last gate.evaluated event for a gate.
func (f *fixture) gate(name string) map[string]any {
	f.T.Helper()
	var found map[string]any
	for _, e := range f.events("gate.evaluated") {
		if e.Data["gate"] == name {
			found = e.Data
		}
	}
	return found
}

// The 0.38.1 sample project's tests and code, as tests/test_build.py writes them.
const (
	redTest      = "import unittest\nfrom app.invite import invite\n\n# Proves FR-01 FR-02 FR-03 FR-04 FR-05 FR-07 INV-01 INV-02 INV-04\nclass T(unittest.TestCase):\n    def test_invite(self):\n        self.assertEqual(invite('a@example.com'), 'sent')\n"
	impl         = "def invite(email):\n    return 'sent'\n"
	scenarioTest = "import unittest\nfrom app.invite import invite, release\n\n# AC-01 AC-02 AC-03 FR-06 FR-08 FR-09 INV-03\nclass S(unittest.TestCase):\n    def test_release(self):\n        self.assertEqual(release(), 'released')\n"
	impl2        = impl + "\n\ndef release():\n    return 'released'\n"
	readme       = "# Sample\n\nAdmins can invite teammates.\n"
	testCmd      = "python3 -m unittest discover -s tests"
)

// steps are the plan's tasks done honestly, in order.
var steps = []struct {
	task, step string
	files      map[string]string
}{
	{"T01", "red", map[string]string{"tests/test_invite.py": redTest}},
	{"T02", "green", map[string]string{"app/invite.py": impl}},
	{"T03", "red", map[string]string{"tests/test_scenarios.py": scenarioTest}},
	{"T04", "green", map[string]string{"app/invite.py": impl2}},
	{"T05", "done", map[string]string{"README.md": readme}},
}

// through does the tasks from first to last (inclusive) honestly.
func (f *fixture) through(first, last string) {
	f.T.Helper()
	on := false
	for _, s := range steps {
		on = on || s.task == first
		if !on {
			continue
		}
		f.put(s.files)
		f.Mach("build", s.step, ticket, s.task).OK()
		if s.task == last {
			return
		}
	}
}

// started is the planned fixture with its build started.
func started(t *testing.T) *fixture {
	t.Helper()
	f := newFixture(t, "planned")
	f.Mach("build", "start", ticket).OK()
	return f
}

// log is the ticket's branch's commit subjects, newest first.
func (f *fixture) log() []string {
	return strings.Split(strings.TrimSpace(f.GitIn(f.work, "log", "--format=%s")), "\n")
}

// edit changes build.json on disk.
func (f *fixture) edit(change func(r *core.Record)) {
	f.T.Helper()
	b := f.build()
	change(b.Record)
	if err := store.Write(b.Path, b.Record); err != nil {
		f.T.Fatal(err)
	}
}

// config writes .factory/config.json.
func (f *fixture) config(v any) { f.Record(".factory/config.json", v) }

// refused runs a command that must be refused under code, and returns the refusal's words.
func (f *fixture) refused(code string, args ...string) string {
	f.T.Helper()
	message, next := f.Mach(args...).Refused(code)
	return message + " " + next
}

// refusedCodes are the build gates' refusals the lifecycle log holds, in order.
func (f *fixture) refusedCodes() [][2]string {
	var out [][2]string
	for _, e := range f.events("gate.evaluated") {
		if e.Data["outcome"] == "refuse" {
			code, _ := e.Data["reason_code"].(string)
			gate, _ := e.Data["gate"].(string)
			out = append(out, [2]string{gate, code})
		}
	}
	return out
}
