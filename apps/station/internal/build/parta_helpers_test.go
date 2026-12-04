package build

// Test helpers for part A: Python's answer as JSON text (to compare with pyjson.Dumps of the Go answer, so order and
// number types count), a fake cell on a folder for both languages, and test-only stand-ins for the functions part A
// needs from other parts (each a copy of the Python function it names), set only where the other part has not set them.

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"mach/station/internal/claim"
	"mach/station/internal/pyjson"
)

func init() {
	if needRecorded == nil {
		needRecorded = func(cell *Cell, k string) any {
			if cell.State.Has(k) {
				return cell.State.Get(k)
			}
			if isLane(cell) && cell.Parent != nil {
				return cell.Parent.State.Get(k)
			}
			return nil
		}
	}
	if needSecondsBetween == nil {
		needSecondsBetween = func(earlier, later any) (float64, bool) {
			a, okA := claim.FromISOFormat(strings.ReplaceAll(pyjson.PyStr(earlier), "Z", "+00:00"))
			b, okB := claim.FromISOFormat(strings.ReplaceAll(pyjson.PyStr(later), "Z", "+00:00"))
			if !okA || !okB {
				return 0, false
			}
			return pyjson.Round(max(b.Sub(a).Seconds(), 0.0), 1), true
		}
	}
	if needTicketFiles == nil {
		needTicketFiles = func(cell *Cell) ([]string, error) { return nil, Refuse("no ticket files in a test", "test") }
	}
	if needInstalledFiles == nil {
		needInstalledFiles = func(task *pyjson.Map) map[string]bool {
			out := map[string]bool{}
			for _, item := range pyList(task.Get("installs")) {
				if m := pyjson.Dict(item); m != nil {
					for _, name := range stringsOf(orNil(m.Get("changed"))) {
						out[name] = true
					}
				}
			}
			return out
		}
	}
	if needLaneRecord == nil {
		needLaneRecord = func(cell *Cell) *pyjson.Map {
			record := pyjson.Dict(cell.State.Get("lanes"))
			if record != nil {
				if _, ok := record.Get("lanes").([]any); ok {
					return record
				}
			}
			return nil
		}
	}
	if needWriteJSON == nil {
		needWriteJSON = func(path string, data any) error { return WriteText(path, pyjson.Pretty(data)+"\n") }
	}
}

// pyPrelude makes build.py importable as `build`, reads `data` from stdin, and defines FakeCell: enough of a Cell for
// the functions here (a folder that is the project, the checkout and the cell's root; the settings; a state).
const pyPrelude = `import sys, json, os
sys.argv = ['build.py']
sys.path.insert(0, %q)
import build
from pathlib import Path
sys.stdout.reconfigure(encoding='utf-8')
data = json.loads(sys.stdin.read())

class FakeCell:
    lane = None
    ticket_id = "T-1"
    def __init__(self, work, config=None, state=None):
        self.work = self.project = self.root = Path(work)
        self.config = config or {}
        self.state = state if state is not None else {}
        self.state_path = self.root / "build.json"
        self.info = {}
    def section(self, name):
        value = self.config.get(name)
        return value if isinstance(value, dict) else {}
    def save(self):
        self.state["updated_at"] = build.now()
        self.state_path.write_text(json.dumps(self.state, indent=2, ensure_ascii=False) + "\n")

def out(value):
    print(json.dumps(value))
`

// pyAnswer runs code after pyPrelude with input as `data`, and returns the last line it printed (json.dumps of its answer).
func pyAnswer(t *testing.T, code string, input any) string {
	t.Helper()
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not here")
	}
	in := []byte(pyjson.Dumps(toPy(input)))
	prelude := strings.Replace(pyPrelude, "%q", quote(filepath.Join(repoRoot(t), "skills", "build", "scripts")), 1)
	cmd := exec.Command("python3", "-B", "-c", prelude+code)
	cmd.Stdin = bytes.NewReader(in)
	cmd.Env = append(os.Environ(), "PYTHONDONTWRITEBYTECODE=1")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	got, err := cmd.Output()
	if err != nil {
		t.Fatalf("python: %v\n%s", err, stderr.String())
	}
	lines := strings.Split(strings.TrimRight(string(got), "\n"), "\n")
	return lines[len(lines)-1]
}

// same fails the test when Go's answer, as json.dumps writes it, is not Python's.
func same(t *testing.T, what string, goValue any, python string) {
	t.Helper()
	if got := pyjson.Dumps(goValue); got != python {
		at := 0
		for at < len(got) && at < len(python) && got[at] == python[at] {
			at++
		}
		from := max(0, at-300)
		t.Errorf("%s: they differ at byte %d:\n go:     ...%s\n python: ...%s", what, at, got[from:min(len(got), at+300)], python[from:min(len(python), at+300)])
	}
}

// toPy is a Go test value as pyjson's: maps (keys sorted) as *pyjson.Map, slices as []any, ints as int64.
func toPy(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := pyjson.NewMap()
		for _, k := range sortedKeys(x) {
			out.Set(k, toPy(x[k]))
		}
		return out
	case map[string]string:
		out := pyjson.NewMap()
		for _, k := range sortedKeys(x) {
			out.Set(k, x[k])
		}
		return out
	case []string:
		return anyStrings(x)
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = toPy(item)
		}
		return out
	case []*pyjson.Map:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = item
		}
		return out
	case [][]any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = toPy(item)
		}
		return out
	case int:
		return int64(x)
	}
	return v
}

// fakeCell is FakeCell in Go: a cell whose project, checkout and root are one folder.
func fakeCell(folder string, config, state *pyjson.Map) *Cell {
	if config == nil {
		config = pyjson.NewMap()
	}
	if state == nil {
		state = pyjson.NewMap()
	}
	return &Cell{Project: folder, TicketID: "T-1", Root: folder, Info: pyjson.NewMap(), Config: config, State: state,
		StatePath: filepath.Join(folder, "build.json")}
}

// folderWith writes files into a new folder (resolved, as Path.resolve() gives it) and returns it.
func folderWith(t *testing.T, files map[string]string) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for name, text := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// gitInit makes the folder a Git repository with everything in it committed.
func gitInit(t *testing.T, dir string) {
	t.Helper()
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"config", "user.name", "t"}, {"config", "user.email", "t@example.com"},
		{"config", "commit.gpgsign", "false"}, {"add", "-A"}, {"commit", "-q", "-m", "work", "--allow-empty"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
}

func mustLoads(t *testing.T, text string) any {
	t.Helper()
	v, err := pyjson.Loads([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func mapOf(t *testing.T, text string) *pyjson.Map {
	t.Helper()
	return pyjson.Dict(mustLoads(t, text))
}

// mapOrNil is a *pyjson.Map as a JSON value: a nil map is None.
func mapOrNil(m *pyjson.Map) any {
	if m == nil {
		return nil
	}
	return m
}
