package rounds

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"mach/station/internal/lifecycle"
	"mach/station/internal/pyjson"
)

// Each test makes a cell folder, copies it aside, runs the Go function, then puts the copy back at the same path and runs the
// real rounds.py on it: the answer, the lifecycle record it would write, and every file in the folder must be the same.

var fixed = time.Date(2026, 12, 4, 10, 11, 12, 0, time.UTC)

func scriptsDir(t *testing.T) string {
	wd, _ := os.Getwd()
	dir := filepath.Join(wd, "..", "..", "..", "..", "skills", "intent", "scripts")
	if _, err := os.Stat(filepath.Join(dir, "rounds.py")); err != nil {
		t.Skip("rounds.py is not here")
	}
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not here")
	}
	return dir
}

const prelude = `
import sys, os, json
sys.stdout.reconfigure(encoding="utf-8")
sys.path.insert(0, os.environ['SCRIPTS'])
import rounds
import datetime as _dt
class _FDT(_dt.datetime):
    @classmethod
    def now(cls, tz=None):
        return _dt.datetime(2026, 12, 4, 10, 11, 12, tzinfo=_dt.timezone.utc)
rounds.datetime = _FDT
REC = []
rounds.record = lambda cellroot, data: REC.append(data)
C = os.environ['CELL']
CONFIG = json.loads(os.environ['CONFIG'])
def call(fn):
    try:
        out = {"value": fn()}
    except rounds.RoundsError as e:
        out = {"error": str(e), "code": e.code}
    sys.stdout.write(json.dumps({"out": out, "rec": REC}, ensure_ascii=False))
`

func python(t *testing.T, cell, config, code string) string {
	t.Helper()
	cmd := exec.Command("python3", "-I", "-c", prelude+code)
	cmd.Env = append(os.Environ(), "SCRIPTS="+scriptsDir(t), "CELL="+cell, "CONFIG="+config)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("python: %v\n%s", err, stderr.String())
	}
	return string(out)
}

func snapshot(dir string) string {
	var lines []string
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(dir, path)
		if d.IsDir() {
			lines = append(lines, "D "+rel)
			return nil
		}
		data, _ := os.ReadFile(path)
		lines = append(lines, fmt.Sprintf("F %s %q", rel, data))
		return nil
	})
	sort.Strings(lines)
	return strings.Join(lines, "\n")
}

func run(t *testing.T, dir string, argv ...string) {
	t.Helper()
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %v\n%s", argv, err, out)
	}
}

type files map[string]string

// parity: files are written in the cell (a value "<abs>" in them is the cell's own path), then Go and Python run on copies.
func parity(t *testing.T, ticket string, setup files, config string, goSide func(cell string, cfg any) (*pyjson.Map, error), pyCode string) {
	t.Helper()
	scriptsDir(t)
	Clock = func() time.Time { return fixed }
	var recorded []any
	real := Lifecycle
	Lifecycle = func(cellroot, typ, station string, data *pyjson.Map) {
		if typ != "station.exited" || station != "build" {
			panic("wrong record")
		}
		recorded = append(recorded, data)
	}
	t.Cleanup(func() { Clock = time.Now; Lifecycle = real })
	base, _ := filepath.EvalSymlinks(t.TempDir())
	cell := filepath.Join(base, "worktrees", ticket) // where the lifecycle log takes a cell to be
	_ = os.MkdirAll(cell, 0o755)
	for name, text := range setup {
		path := filepath.Join(cell, name)
		_ = os.MkdirAll(filepath.Dir(path), 0o755)
		if err := os.WriteFile(path, []byte(strings.ReplaceAll(text, "<abs>", cell)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	run(t, base, "cp", "-a", "worktrees", "snap")
	cfg, err := pyjson.Loads([]byte(config))
	if err != nil {
		t.Fatal(err)
	}
	value, err := goSide(cell, cfg)
	var out *pyjson.Map
	switch {
	case err == nil:
		out = pyjson.M("value", value)
	default:
		exc, ok := err.(*RoundsError)
		if !ok {
			t.Fatalf("not a RoundsError: %v", err)
		}
		out = pyjson.M("error", exc.Message, "code", exc.Code)
	}
	if recorded == nil {
		recorded = []any{}
	}
	gotGo := pyjson.DumpsWith(pyjson.M("out", out, "rec", recorded), pyjson.Options{Indent: -1})
	filesGo := snapshot(cell)
	_ = os.RemoveAll(filepath.Join(base, "worktrees"))
	run(t, base, "cp", "-a", "snap", "worktrees")
	gotPy := python(t, cell, config, pyCode)
	filesPy := snapshot(cell)
	if gotGo != gotPy {
		t.Errorf("answers differ:\n  go: %s\n  py: %s", gotGo, gotPy)
	}
	if filesGo != filesPy {
		t.Errorf("files differ:\n--- go\n%s\n--- py\n%s", filesGo, filesPy)
	}
	if testing.Verbose() && !t.Failed() {
		t.Logf("answer: %s", gotGo)
	}
}

const built = `{"loop": 2, "tasks": [{"id": "t1"}]}`

func TestCarryOnParity(t *testing.T) {
	type tc struct {
		name   string
		setup  files
		config string
		opts   CarryOnOpts
		py     string // carry_on's keyword arguments
	}
	guidance := "Use the cache.\r\n\r\n  Not the database. é 😀\n\nThen test it. "
	cases := []tc{
		{"VerifyFailed", files{"cell.json": `{"ticket_id": "T-7", "stage": "blocked", "note": "é"}`, "build.json": built,
			"evidence/summary.json": `{"status": "FAIL_WITH_EVIDENCE", "review_loop": 2}`, "evidence/findings.md": "f"},
			`{"review": {"max_loops": 3}}`, CarryOnOpts{By: "  Ada \t Lovelace ", Guidance: guidance},
			`by="  Ada \t Lovelace ", guidance=` + pyjson.DumpsWith(guidance, pyjson.Options{Indent: -1})},
		{"NoGuidanceFloor", files{"cell.json": `{"stage": "blocked"}`, "build.json": built}, `{}`,
			CarryOnOpts{By: "Ada", Via: "floor", Guidance: "   "}, `by="Ada", via="floor", guidance="   "`},
		{"NotStopped", files{"cell.json": `{"stage": "building"}`, "build.json": built}, `{}`, CarryOnOpts{By: "Ada"}, `by="Ada"`},
		{"NoCell", files{"build.json": built}, `{}`, CarryOnOpts{By: "Ada"}, `by="Ada"`},
		{"CellNotADict", files{"cell.json": `[1]`, "build.json": built}, `{}`, CarryOnOpts{By: "Ada"}, `by="Ada"`},
		{"NoBuild", files{"cell.json": `{"stage": "blocked"}`}, `{}`, CarryOnOpts{By: "Ada"}, `by="Ada"`},
		{"BuildUnreadable", files{"cell.json": `{"stage": "blocked"}`, "build.json": `{nope`}, `{}`, CarryOnOpts{By: "Ada"}, `by="Ada"`},
		{"NoTasks", files{"cell.json": `{"stage": "blocked"}`, "build.json": `{"loop": 1, "tasks": []}`}, `{}`, CarryOnOpts{By: "Ada"}, `by="Ada"`},
		{"ByTooShort", files{"cell.json": `{"stage": "blocked"}`, "build.json": built}, `{}`, CarryOnOpts{By: " A "}, `by=" A "`},
		{"ByOneLetterAccent", files{"cell.json": `{"stage": "blocked"}`, "build.json": built}, `{}`, CarryOnOpts{By: "é"}, `by="é"`},
		{"BadVia", files{"cell.json": `{"stage": "blocked"}`, "build.json": built}, `{}`, CarryOnOpts{By: "Ada", Via: "phone"}, `by="Ada", via="phone"`},
		{"GuidanceTooLong", files{"cell.json": `{"stage": "blocked"}`, "build.json": built}, `{}`,
			CarryOnOpts{By: "Ada", Guidance: strings.Repeat("é", 4001)}, `by="Ada", guidance="é" * 4001`},
		{"GuidanceAtLimit", files{"cell.json": `{"stage": "blocked"}`, "build.json": built}, `{}`,
			CarryOnOpts{By: "Ada", Guidance: strings.Repeat("é", 4000)}, `by="Ada", guidance="é" * 4000`},
		{"GuidanceNul", files{"cell.json": `{"stage": "blocked"}`, "build.json": built}, `{}`,
			CarryOnOpts{By: "Ada", Guidance: "a\x00b"}, `by="Ada", guidance="a\x00b"`},
		{"UnknownStage", files{"cell.json": `{"stage": "weird"}`, "build.json": `{"loop": 0, "tasks": [1]}`}, `{"review": {"max_loops": 1}}`,
			CarryOnOpts{By: "Ada"}, `by="Ada"`},
		{"StageMissing", files{"cell.json": `{}`, "build.json": built}, `{}`, CarryOnOpts{By: "Ada"}, `by="Ada"`},
		{"ApprovedLapsed", files{"cell.json": `{"stage": "approved"}`, "build.json": built,
			"review/decision.json": `{"outcome": "APPROVED", "round": 3, "findings": "<abs>/review/f.md", "exceptions": [
				{"round": 1, "seat": "sec", "index": 0, "expires": "2026-12-03"}, {"round": 1, "seat": "sec", "index": 0, "expires": "2027-01-01"},
				{"round": "2", "seat": null, "index": 1, "expires": "2026-12-04"}, "x", {"round": 2, "seat": null, "index": 1, "expires": "2026-12-01"}]}`,
			"review/f.md": "findings"},
			`{"review": {"max_loops": 2}}`, CarryOnOpts{By: "Ada", Guidance: "one line"}, `by="Ada", guidance="one line"`},
		{"ApprovedNotLapsed", files{"cell.json": `{"stage": "approved"}`, "build.json": built,
			"review/decision.json": `{"outcome": "APPROVED", "exceptions": [{"round": 1, "seat": "s", "index": 0, "expires": "2026-12-04"}]}`},
			`{}`, CarryOnOpts{By: "Ada"}, `by="Ada"`},
		{"RejectedByPerson", files{"cell.json": `{"stage": "blocked"}`, "build.json": `{"loop": 4, "tasks": [1]}`,
			"review/decision.json": `{"outcome": "REJECTED", "round": 5, "rejected_by": "a person", "findings": "<abs>/review/../review/./f.md"}`,
			"review/f.md":          "f", "evidence/summary.json": `{"status": "FAIL_WITH_EVIDENCE", "review_loop": 4}`, "evidence/findings.md": "e"},
			`{"review": {"max_loops": true}}`, CarryOnOpts{By: "Ada"}, `by="Ada"`},
		{"MergeSentBackOutside", files{"cell.json": `{"stage": "blocked"}`, "build.json": built,
			"review/decision.json": `{"outcome": "ESCALATE", "round": 2, "rejected_by": "merge", "findings": "/etc/hosts"}`},
			`{}`, CarryOnOpts{By: "Ada"}, `by="Ada"`},
		{"RelativeFindings", files{"cell.json": `{"stage": "blocked"}`, "build.json": built,
			"review/decision.json": `{"outcome": "REJECTED", "round": 2, "rejected_by": "", "findings": "review/f.md"}`, "review/f.md": "f"},
			`{}`, CarryOnOpts{By: "Ada"}, `by="Ada"`},
		{"Unproven", files{"cell.json": `{"stage": "blocked"}`, "build.json": `{"loop": 0, "tasks": [1]}`,
			"evidence/summary.json": `{"status": "NEEDS_PERSON", "review_loop": 0}`, "evidence/findings.md": "e"},
			`{"review": {"max_loops": 5}}`, CarryOnOpts{By: "Ada"}, `by="Ada"`},
		{"AgainWithHistory", files{"cell.json": `{"stage": "blocked", "rounds_base": 9}`, "build.json": `{"loop": 5, "tasks": [1]}`,
			"rounds.json":          `{"carried_on": [{"n": 1, "round_number": 4}, "junk"], "extra_rounds": 1, "other": "kept?", "rounds_base": 1}`,
			"person-guidance-2.md": "old"},
			`{"review": {"max_loops": 3}}`, CarryOnOpts{By: "Ada", Guidance: "again"}, `by="Ada", guidance="again"`},
		{"FromCellJson", files{"cell.json": `{"stage": "blocked", "extra_rounds": 2, "carried_on": [{"n": 1}], "rounds_base": 1.0}`,
			"build.json": `{"loop": 6, "tasks": [1]}`}, `{}`, CarryOnOpts{By: "Ada"}, `by="Ada"`},
		{"FreshStart", files{"cell.json": `{"stage": "blocked"}`, "build.json": `{"loop": 7, "tasks": [1]}`,
			"rounds.json": `{"rounds_base": 2, "extra_rounds": 3}`},
			`{"review": {"max_loops": 3}}`, CarryOnOpts{By: "Ada", Why: "person-start", Fresh: true, Start: "factory"},
			`by="Ada", why="person-start", fresh=True, start="factory"`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			parity(t, "T-7", c.setup, c.config, func(cell string, cfg any) (*pyjson.Map, error) {
				return CarryOn(cell, cfg, c.opts)
			}, `call(lambda: rounds.carry_on(C, CONFIG, `+c.py+`))`)
		})
	}
}

func TestCarryOnInsideAnExecution(t *testing.T) {
	t.Setenv(ExecutionEnv, "exec-1")
	parity(t, "T-7", files{"cell.json": `{"stage": "blocked"}`, "build.json": built}, `{}`, func(cell string, cfg any) (*pyjson.Map, error) {
		return CarryOn(cell, cfg, CarryOnOpts{By: "Ada"})
	}, `call(lambda: rounds.carry_on(C, CONFIG, by="Ada"))`)
}

// The rules build.py reads: limit, base, last, used, extra, current and who, on the same allowances, against Python.
func TestReadersParity(t *testing.T) {
	scriptsDir(t)
	allowances := []string{
		`{}`,
		`{"rounds_base": 2, "extra_rounds": 1, "carried_on": [{"by": "Ada", "round_number": 5}]}`,
		`{"rounds_base": -1, "extra_rounds": true, "carried_on": [{"by": "", "why": "person-start", "start": "factory", "round_number": 4.0}]}`,
		`{"rounds_base": "2", "extra_rounds": 2.0, "carried_on": {"x": 1}}`,
		`{"carried_on": [{"by": null, "why": "person-start", "round_number": 3}, {"by": 7, "sent_back": 1, "round_number": 3}]}`,
		`[1, 2]`,
	}
	configs := []string{`{}`, `{"review": {"max_loops": 5}}`, `{"review": {"max_loops": 0}}`, `{"review": 3}`, `[]`, `{"review": {"max_loops": 2.0}}`}
	loops := []any{nil, int64(0), int64(2), int64(3), true, 2.0, "3"}
	var got []any
	var cases []any
	base := t.TempDir()
	for i, text := range allowances {
		cell := filepath.Join(base, fmt.Sprintf("c%d", i))
		_ = os.MkdirAll(cell, 0o755)
		_ = os.WriteFile(filepath.Join(cell, File), []byte(text), 0o644)
		cases = append(cases, cell)
		for _, cfgText := range configs {
			cfg, _ := pyjson.Loads([]byte(cfgText))
			got = append(got, Limit(cfg, cell), Last(cfg, cell), Configured(cfg))
		}
		parsed, _ := pyjson.Loads([]byte(text))
		got = append(got, Base(cell), Extra(cell), Base(parsed), Extra(parsed))
		for _, loop := range loops {
			got = append(got, Used(cell, loop))
			if current := Current(cell, loop); current != nil {
				got = append(got, current, Who(current))
			} else {
				got = append(got, nil)
			}
		}
		for _, entry := range CarriedOn(cell) {
			got = append(got, Who(entry))
		}
	}
	// A cell from before rounds.json: the keys from cell.json.
	old := filepath.Join(base, "old")
	_ = os.MkdirAll(old, 0o755)
	_ = os.WriteFile(filepath.Join(old, "cell.json"), []byte(`{"stage": "built", "rounds_base": 1, "extra_rounds": 2}`), 0o644)
	cases = append(cases, old)
	got = append(got, Base(old), Extra(old), Allowance(old), Allowance(filepath.Join(base, "missing")), GuidanceFence)
	code := `
cells = json.loads(os.environ["CELLS"])
configs = ` + pyjson.Dumps(configs) + `
loops = [None, 0, 2, 3, True, 2.0, "3"]
got = []
for cell, text in zip(cells, ` + pyjson.Dumps(allowances) + `):
    for c in configs:
        c = json.loads(c)
        got += [rounds.limit(c, cell), rounds.last(c, cell), rounds.configured(c)]
    parsed = json.loads(text)
    got += [rounds.base(cell), rounds.extra(cell), rounds.base(parsed), rounds.extra(parsed)]
    for loop in loops:
        got.append(rounds.used(cell, loop))
        current = rounds.current(cell, loop)
        got += [current, rounds.who(current)] if current is not None else [None]
    got += [rounds.who(e) for e in rounds.carried_on(cell)]
old = cells[-1]
got += [rounds.base(old), rounds.extra(old), rounds.allowance(old), rounds.allowance(old + "/../missing"), rounds.GUIDANCE_FENCE]
sys.stdout.write(json.dumps(got, ensure_ascii=False))
`
	cmd := exec.Command("python3", "-I", "-c", prelude+code)
	cmd.Env = append(os.Environ(), "SCRIPTS="+scriptsDir(t), "CELL=", "CONFIG={}", "CELLS="+pyjson.Dumps(cases))
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	if want := pyjson.DumpsWith(got, pyjson.Options{Indent: -1}); want != string(out) {
		t.Fatalf("go %s\npy %s", want, out)
	}
}

func TestPyHelpers(t *testing.T) {
	scriptsDir(t)
	values := []string{`null`, `true`, `1`, `2.5`, `1e+16`, `"it's"`, `"a\"b'c"`, `"x\n\u0001é "`, `[1, "a", {"k": [null]}]`, `{}`}
	var got []any
	for _, text := range values {
		v, _ := pyjson.Loads([]byte(text))
		got = append(got, pyStr(v))
	}
	for _, s := range []string{" a\x1cb  c ", "", "\x1f"} {
		got = append(got, strings.Join(pySplit(s), "|"), pyStrip(s), strings.Join(pySplitlines(s+"x\r\ny\rz\x0bw\u0085v\n"), "|"))
	}
	for _, p := range []string{"/a//b/./c/", "a/../b", ".", "/"} {
		got = append(got, pyPath(p), pyJoin("/r", p))
	}
	code := `
vals = [json.loads(v) for v in ` + pyjson.Dumps(values) + `]
got = [str(v) for v in vals]
for s in [" a\x1cb  c ", "", "\x1f"]:
    got += ["|".join(s.split()), s.strip(), "|".join((s + "x\r\ny\rz\x0bw\x85v\n").splitlines())]
from pathlib import Path
for p in ["/a//b/./c/", "a/../b", ".", "/"]:
    got += [str(Path(p)), str(Path("/r") / p)]
sys.stdout.write(json.dumps(got, ensure_ascii=False))
`
	cmd := exec.Command("python3", "-I", "-c", prelude+code)
	cmd.Env = append(os.Environ(), "SCRIPTS="+scriptsDir(t), "CELL=", "CONFIG={}")
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	if want := pyjson.DumpsWith(got, pyjson.Options{Indent: -1}); want != string(out) {
		t.Fatalf("go %s\npy %s", want, out)
	}
}

// With the real lifecycle log: the record carry_on writes to lifecycle.jsonl is the Python's, byte for byte.
func TestCarryOnWritesTheLifecycleLog(t *testing.T) {
	scriptsDir(t)
	lifecycle.Now = func() time.Time { return fixed }
	t.Cleanup(func() { lifecycle.Now = time.Now })
	real := Lifecycle
	setup := files{"cell.json": `{"ticket_id": "T-7", "stage": "blocked"}`, "build.json": built,
		"evidence/summary.json": `{"status": "FAIL_WITH_EVIDENCE", "review_loop": 2}`, "evidence/findings.md": "f"}
	parity(t, "T-7", setup, `{}`, func(cell string, cfg any) (*pyjson.Map, error) {
		Lifecycle = real
		done, err := CarryOn(cell, cfg, CarryOnOpts{By: "Ada", Guidance: "do it"})
		if _, statErr := os.Stat(filepath.Join(cell, "lifecycle.jsonl")); statErr != nil {
			t.Errorf("no lifecycle log written: %v", statErr)
		}
		return done, err
	}, `
import importlib, lifecycle
lifecycle.datetime = _FDT
importlib.reload(rounds)  # the real record again
rounds.datetime = _FDT
call(lambda: rounds.carry_on(C, CONFIG, by="Ada", guidance="do it"))`)
}
