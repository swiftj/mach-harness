package lifecycle

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"mach/station/internal/pyjson"
)

func scripts(t *testing.T) string {
	t.Helper()
	dir, err := filepath.Abs("../../../../skills/intent/scripts")
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func py(t *testing.T, code string, args ...string) (string, string) {
	t.Helper()
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not here")
	}
	prelude := "import sys, json, os\nsys.dont_write_bytecode = True\nsys.path.insert(0, " + quote(scripts(t)) + ")\nsys.stdout.reconfigure(encoding='utf-8')\n" +
		"import lifecycle\nfrom datetime import datetime, timezone\nlifecycle.now = lambda: '2026-12-04T10:30:15.123Z'\n"
	cmd := exec.Command("python3", append([]string{"-I", "-c", prelude + code}, args...)...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("python: %v\n%s", err, stderr.String())
	}
	return string(out), stderr.String()
}

func quote(s string) string { b, _ := json.Marshal(s); return string(b) }

var fixed = time.Date(2026, 12, 4, 10, 30, 15, 123456000, time.UTC)

type op struct {
	Type    string `json:"type"`
	Station string `json:"station"`
	Data    string `json:"data,omitempty"` // JSON; "" is None
	Raise   string `json:"raise,omitempty"`
	Once    bool   `json:"once,omitempty"`
	Round   any    `json:"round"`
	Pre     string `json:"pre,omitempty"`   // appended to the log first
	Build   string `json:"build,omitempty"` // build.json written first
	Env     string `json:"env,omitempty"`
}

type named string

func (n named) PyName() string { return string(n) }

const pySide = `
cell = sys.argv[1]
for op in json.loads(sys.argv[2]):
    if op.get("pre"):
        with open(os.path.join(cell, "lifecycle.jsonl"), "ab") as h: h.write(op["pre"].encode("utf-8").replace(b"<FF>", b"\xff"))
    if op.get("build"):
        with open(os.path.join(cell, "build.json"), "w") as h: h.write(op["build"])
    if op.get("env") is not None: os.environ["MACH_EXECUTION_ID"] = op["env"]
    if op.get("raise"):
        data = (lambda: {}["x"]) if op["raise"] == "KeyError" else (lambda: None.x)
    else:
        data = json.loads(op["data"]) if op.get("data") else None
    lifecycle.record(cell, op["type"], op["station"], data, judging_round=op["round"], once=op.get("once", False))
`

func runGo(t *testing.T, cell string, ops []op) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan string)
	go func() { b := new(bytes.Buffer); b.ReadFrom(r); done <- b.String() }()
	Stderr = w
	defer func() { Stderr = os.Stderr }()
	warned = false
	old := os.Getenv(Env)
	defer os.Setenv(Env, old)
	os.Unsetenv(Env)
	for _, o := range ops {
		if o.Pre != "" {
			f, _ := os.OpenFile(filepath.Join(cell, File), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
			f.WriteString(strings.ReplaceAll(o.Pre, "<FF>", "\xff"))
			f.Close()
		}
		if o.Build != "" {
			os.WriteFile(filepath.Join(cell, "build.json"), []byte(o.Build), 0o644)
		}
		if o.Env != "" {
			os.Setenv(Env, o.Env)
		}
		var data any
		switch {
		case o.Raise != "":
			name := o.Raise
			data = func() any { panic(named(name)) }
		case o.Data != "":
			v, err := pyjson.Loads([]byte(o.Data))
			if err != nil {
				t.Fatal(err)
			}
			data = func() any { return v }
		}
		round := o.Round
		if f, ok := round.(float64); ok {
			round = int64(f)
		}
		Record(cell, o.Type, o.Station, data, round, o.Once)
	}
	w.Close()
	return <-done
}

func newCell(t *testing.T, ticket string) string {
	t.Helper()
	cell := filepath.Join(t.TempDir(), ".factory", "worktrees", ticket)
	if err := os.MkdirAll(cell, 0o755); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(cell, "cell.json"), []byte(`{"stage": "building"}`), 0o644)
	return cell
}

func TestRecordWritesPythonsLines(t *testing.T) {
	Now = func() time.Time { return fixed }
	defer func() { Now = func() time.Time { return time.Now().UTC() } }()
	long := strings.Repeat("é", 130)
	many := make([]string, 60)
	for i := range many {
		many[i] = fmt.Sprintf("%d", i)
	}
	scenarios := map[string][]op{
		"visits": {
			{Type: "station.entered", Station: "build", Data: `{"stage": "audited", "tasks": 3}`, Round: "auto"},
			{Type: "gate.evaluated", Station: "build", Data: `{"gate": "build.red", "outcome": "refuse", "reason_code": "x", "overridden_by_reason": false, "task": "T01"}`, Round: "auto"},
			{Type: "station.entered", Station: "build", Data: `{"stage": "building"}`, Round: "auto"},
			{Type: "station.entered", Station: "build", Data: `{"stage": "building"}`, Round: "auto", Once: true},
			{Type: "build.task_completed", Station: "build", Data: `{"task": "T01", "head": "abc1234"}`, Round: "auto", Build: `{"loop": 2}`},
			{Type: "station.exited", Station: "build", Data: `{"outcome": "built"}`, Round: "auto", Env: "x0123456789ab"},
			{Type: "gate.evaluated", Station: "build", Data: `{"gate": "build.status"}`, Round: "auto", Env: "x0123456789ab\n"},
			{Type: "gate.evaluated", Station: "plan", Data: "[1, 2]", Round: "auto", Build: `[]`, Env: "bad"},
			{Type: "gate.evaluated", Station: "verify", Round: int64(3), Build: `{"loop": -1}`},
			{Type: "gate.evaluated", Station: "verify", Round: int64(0)},
			{Type: "gate.evaluated", Station: "review", Round: "auto", Build: `{"loop": true}`},
			{Type: "gate.evaluated", Station: "review", Round: "auto", Build: `not json`},
		},
		"safe": {
			{Type: "gate.evaluated", Station: "build", Round: "auto", Data: `{"abs": "/Users/x", "win": "C:\\x", "home": "~/x", "nl": "a\nb", "long": "` + long + `",
				"Bad": 1, "ok_key": [1, 2.5, 1e16, -0.0, true, null, {"deep": {"deeper": {"deepest": 1}}}], "many": ` + pyjson.Dumps(many) + `,
				"` + strings.Repeat("k", 41) + `": 1, "key\n": "newline key", "": 0, "f": 0.1}`},
		},
		"log": {
			{Type: "station.entered", Station: "build", Round: "auto", Pre: `{"v": 1, "seq": 41, "type": "station.entered", "station": "build"}` + "\n" + `{"v": 1.0, "seq": 7, "type": "x", "station": "build"}` + "\n" + `garbage` + "\n" + `{"v": true, "seq": true, "type": "station.exited", "station": "build"}` + "\n" + `{"v": 2, "seq": 99, "type": "x"}` + "\n" + `{"v": 1, "seq": 50.0, "type": "x"}` + "\n" + "{\"v\": 1, \"seq\": 60, \"type\": \"x\", \"s\": \"<FF>\"}\n   \n" + `{"v": 1, "seq": 45, "type": "station.ent`},
			{Type: "gate.evaluated", Station: "build", Round: "auto"},
		},
		"unhashable": {
			{Type: "gate.evaluated", Station: "build", Round: "auto", Pre: `{"v": 1, "type": "station.entered", "station": ["build"]}` + "\n"},
			{Type: "gate.evaluated", Station: "build", Round: "auto"},
		},
		"failures": {
			{Type: "station.nope", Station: "build", Round: "auto"},
			{Type: "gate.evaluated", Station: "build", Round: "auto", Raise: "KeyError"},
			{Type: "gate.evaluated", Station: "build", Round: "auto", Data: `{"a": 1}`},
		},
		"raise-first": {
			{Type: "gate.evaluated", Station: "build", Round: "auto", Raise: "KeyError"},
		},
	}
	for name, ops := range scenarios {
		goCell, pyCell := newCell(t, "T-1"), newCell(t, "T-1")
		goErr := runGo(t, goCell, ops)
		in, _ := json.Marshal(ops)
		_, pyErr := py(t, pySide, pyCell, string(in))
		g, _ := os.ReadFile(filepath.Join(goCell, File))
		w, _ := os.ReadFile(filepath.Join(pyCell, File))
		if string(g) != string(w) {
			t.Errorf("%s: log differs:\n got %s\nwant %s", name, g, w)
		}
		if goErr != pyErr {
			t.Errorf("%s: stderr %q, want %q", name, goErr, pyErr)
		}
		gi, _ := os.Stat(filepath.Join(goCell, File))
		wi, _ := os.Stat(filepath.Join(pyCell, File))
		if gi != nil && wi != nil && gi.Mode() != wi.Mode() {
			t.Errorf("%s: mode %v, want %v", name, gi.Mode(), wi.Mode())
		}
	}
}

func TestRecordNeverMakesACell(t *testing.T) {
	root := t.TempDir()
	for _, dir := range []string{
		filepath.Join(root, ".factory", "worktrees", "T-1"),              // no cell.json
		filepath.Join(root, ".factory", "other", "T-1"),                  // not under worktrees
		filepath.Join(root, ".factory", "worktrees", "T-1", "..", "T-1"), // ..
		filepath.Join(root, ".factory", "worktrees", "-bad"),             // not a ticket ID
		filepath.Join(root, ".factory", "worktrees", "link"),             // a link
	} {
		os.MkdirAll(dir, 0o755)
	}
	os.WriteFile(filepath.Join(root, ".factory", "other", "T-1", "cell.json"), []byte("{}"), 0o644)
	os.WriteFile(filepath.Join(root, ".factory", "worktrees", "-bad", "cell.json"), []byte("{}"), 0o644)
	real := newCell(t, "T-2")
	os.Remove(filepath.Join(root, ".factory", "worktrees", "link"))
	os.Symlink(real, filepath.Join(root, ".factory", "worktrees", "link"))
	for _, dir := range []string{
		filepath.Join(root, ".factory", "worktrees", "T-1"), filepath.Join(root, ".factory", "other", "T-1"),
		root + "/.factory/worktrees/T-1/../T-1", filepath.Join(root, ".factory", "worktrees", "-bad"), filepath.Join(root, ".factory", "worktrees", "link"),
	} {
		Record(dir, "gate.evaluated", "build", nil, Auto, false)
		if _, err := os.Stat(filepath.Join(dir, File)); err == nil {
			t.Errorf("%s: a log was written", dir)
		}
	}
	Record(real+"/./", "gate.evaluated", "build", nil, Auto, false)
	if _, err := os.Stat(filepath.Join(real, File)); err != nil {
		t.Errorf("a real cell named with ./ and a trailing slash got no log")
	}
}

func TestShortIsPythons(t *testing.T) {
	values := []any{"0123456789abcdef0123", "abc1234", "abc123", "ABC1234", "abc1234\n", "0123456789abcd\n", nil, int64(5), strings.Repeat("a", 65)}
	out, _ := py(t, "for v in json.loads(sys.argv[1]): print(json.dumps(lifecycle.short(v)))", pyjson.Dumps(values))
	var got strings.Builder
	for _, v := range values {
		got.WriteString(pyjson.Dumps(Short(v)) + "\n")
	}
	if got.String() != out {
		t.Errorf("\n got %s\nwant %s", got.String(), out)
	}
}

// Python and this package append to one log at the same moment: every record is whole, and seq runs 1..n without a repeat.
func TestRecordAlongsidePython(t *testing.T) {
	cell := newCell(t, "T-1")
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not here")
	}
	const n = 60
	cmd := exec.Command("python3", "-I", "-c", "import sys; sys.dont_write_bytecode = True; sys.path.insert(0, sys.argv[1]); import lifecycle\n"+
		"for i in range(int(sys.argv[3])): lifecycle.record(sys.argv[2], 'gate.evaluated', 'build', {'i': i, 'by': 'py'})", scripts(t), cell, fmt.Sprint(n))
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < n; i++ {
		Record(cell, "gate.evaluated", "build", pyjson.M("i", i, "by", "go"), Auto, false)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(filepath.Join(cell, File))
	records := parse(raw)
	if len(records) != 2*n || strings.Count(string(raw), "\n") != 2*n {
		t.Fatalf("%d records in %d lines", len(records), strings.Count(string(raw), "\n"))
	}
	seen := map[int64]bool{}
	for _, item := range records {
		seq, ok := item.Get("seq").(int64)
		if !ok {
			continue // the lock was busy for LockWait: written with null, as lifecycle.py does
		}
		if seen[seq] {
			t.Errorf("seq %d twice", seq)
		}
		seen[seq] = true
	}
}

// TestAFullDiskAndAnInterruption: test_lifecycle.FailureTest patches lifecycle._write_all in Python's own process; here
// the same two failures of the one write call. A full disk records nothing, changes nothing and says so once, as Python
// does (its OSError named); an interruption between the station's write and the log write ends the step there, and the
// visit's lost exit is never invented afterwards.
func TestAFullDiskAndAnInterruption(t *testing.T) {
	cell := newCell(t, "T-1")
	path := filepath.Join(cell, File)
	Record(cell, "station.entered", "build", pyjson.M("stage", "building"), Auto, false)
	before, _ := os.ReadFile(path)
	saved, savedErr, savedWarned := writeAll, Stderr, warned
	defer func() { writeAll, Stderr, warned = saved, savedErr, savedWarned }()
	var said strings.Builder
	Stderr, warned = &said, false
	writeAll = func(fd int, data []byte) error { return syscall.ENOSPC }
	Record(cell, "gate.evaluated", "build", pyjson.M("gate", "build.red"), Auto, false)
	Record(cell, "station.exited", "build", pyjson.M("outcome", "built"), Auto, false)
	if after, _ := os.ReadFile(path); string(after) != string(before) || said.String() != "mach lifecycle: not recorded (OSError)\n" {
		t.Fatalf("full disk: %q, said %q", after, said.String())
	}
	writeAll = func(fd int, data []byte) error { panic("interrupted") }
	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("the interruption did not end the step")
			}
		}()
		Record(cell, "station.exited", "build", pyjson.M("outcome", "built"), Auto, false)
	}()
	writeAll = saved
	Record(cell, "station.entered", "verify", pyjson.M("stage", "built"), Auto, false)
	after, _ := os.ReadFile(path)
	if strings.Contains(string(after), `"station.exited"`) || !strings.HasSuffix(strings.TrimRight(string(after), "\n"), `"stage":"built"}}`) {
		t.Fatalf("after the interruption: %s", after)
	}
}
