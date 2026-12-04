package build

// The whole-command parity check for part D (lanes, lanes-open, hand-back, join), reusable for any command: a ticket is
// prepared with the PYTHON station (build.py's own commands, through tests/test_build_lanes.py's fixtures) at one fixed
// path; the command is then run by build.py on that state, the result moved aside, the same state put back at the same
// path, and the command run by this package's Main. Both runs see one frozen clock (build.py's now(), lifecycle's, claim's,
// time.monotonic) and fixed Git author and committer dates, so commit IDs match. stdout, stderr, the exit code, the refs
// and every file are compared.
//
// What part D calls in parts not ported here (needs_d.go) is bridged to the Python function itself for these tests: the
// Go cell's state goes in, build.py's function runs on it, and its answer and the state it left come back (merged into the
// Go objects in place, so references held by the caller stay true).

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"mach/station/internal/claim"
	"mach/station/internal/lifecycle"
	"mach/station/internal/pyjson"
)

// harnessPython is the one Python program the harness runs: mode "prep" (exec `code` with a LaneBase fixture `p` whose
// project is the given folder), "main" (build.main(argv)) or "bridge" (one build.py function on a cell given with its
// state). Every mode freezes the clocks first.
const harnessPython = `
import sys, os, io, json, time as _time
from pathlib import Path
from datetime import datetime, timezone
from contextlib import redirect_stdout, redirect_stderr
ROOT = Path(os.environ["MACH_HARNESS_ROOT"])
sys.argv = ["build.py"]
for sub in ("tests", "skills/intent/scripts", "skills/build/scripts"):
    sys.path.insert(0, str(ROOT / sub))
import build
FIXED = os.environ["MACH_TEST_NOW"]
FIXED_DT = datetime.fromisoformat(FIXED)
build.now = lambda: FIXED
if build.lifecycle is not None:
    build.lifecycle.now = lambda: FIXED_DT.strftime("%Y-%m-%dT%H:%M:%S.") + "000Z"
class _Time:
    def __getattr__(self, name):
        return getattr(_time, name)
    def monotonic(self):
        return 0.0
build.time = _Time()
class _Fixed(datetime):
    @classmethod
    def now(cls, tz=None):
        return FIXED_DT if tz is not None else FIXED_DT.replace(tzinfo=None)
try:
    import claim as _claim
    _claim.now = lambda: FIXED_DT
except Exception:
    pass
try:
    import command_env as _ce
    _ce.datetime = _Fixed
except Exception:
    pass
try:
    build.sibling("landing").join_lanes.__kwdefaults__["clock"] = lambda: 0.0
except Exception:
    pass
given = json.loads(sys.stdin.read())
mode = given["mode"]
if mode == "main":
    sys.exit(build.main(given["argv"]))
if mode == "prep":
    import test_build_lanes as TL
    from test_build_lanes import *  # noqa
    class P(TL.LaneBase):
        def runTest(self):
            pass
    p = P()
    p.project = Path(given["project"])
    p.tmp = type("T", (), {"name": str(p.project.parent)})()
    p.cellroot = p.project / ".factory/worktrees/LOCAL-001"
    p.work = p.cellroot / "repo"
    exec(given["code"])
    sys.exit(0)
if mode == "bridge" and given["kind"] == "none":
    args = given["args"]
    print(json.dumps({"result": getattr(build, given["func"])(*args), "args": args, "state": None, "refusal": None, "stdout": "", "stderr": ""}))
    sys.exit(0)
if mode == "bridge":
    cell = build.Cell(Path(given["project"]), given["ticket"])
    state = given["state"]
    if given["kind"] == "lane":
        obj = build.Lane(cell, given["lane"])
        obj.state = state
    elif given["kind"] == "checkout":
        cell.state = state
        obj = build.Checkout(cell, Path(given["work"]))
    else:
        cell.state = state
        obj = cell
    build._HELD[str(build.lanes_lock_path(cell.root))] = 1  # the Go side holds the lanes' lock
    out, err = io.StringIO(), io.StringIO()
    refusal = None
    result = None
    with redirect_stdout(out), redirect_stderr(err):
        try:
            result = getattr(build, given["func"])(obj, *given["args"])
        except build.BuildError as exc:
            refusal = {"code": exc.code, "message": str(exc)}
    print(json.dumps({"result": result, "state": obj.state, "refusal": refusal, "stdout": out.getvalue(), "stderr": err.getvalue()}))
`

// harness is one run of the parity check: the folder whose "project" is the ticket's project, the frozen moment and the
// environment both stations get.
type harness struct {
	t       *testing.T
	base    string // holds project/ (the fixed path), and the snapshots
	project string
	now     time.Time
	root    string // the MACH checkout
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	if testing.Short() {
		t.Skip("real Git and the Python station: not in -short")
	}
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not here")
	}
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	h := &harness{t: t, base: base, project: filepath.Join(base, "project"), now: time.Now().UTC().Truncate(time.Second), root: repoRoot(t)}
	stamp := h.now.Format("2006-01-02T15:04:05") + "+00:00"
	for k, v := range map[string]string{"MACH_TEST_NOW": stamp, "MACH_HARNESS_ROOT": h.root, "PYTHONDONTWRITEBYTECODE": "1",
		"GIT_AUTHOR_NAME": "t", "GIT_AUTHOR_EMAIL": "t@example.com", "GIT_COMMITTER_NAME": "t", "GIT_COMMITTER_EMAIL": "t@example.com",
		"GIT_AUTHOR_DATE": "1767225600 +0000", "GIT_COMMITTER_DATE": "1767225600 +0000", "MACH_STATION_NATIVE": "", "MACH_BUILD_SCRIPT": "",
		"MACH_EXECUTION_ID": "", "COLUMNS": "80"} {
		t.Setenv(k, v)
	}
	os.Unsetenv("MACH_STATION_NATIVE")
	os.Unsetenv("MACH_BUILD_SCRIPT")
	os.Unsetenv("MACH_EXECUTION_ID")
	wireBridges(h)
	return h
}

// python runs the harness program with input; returns exit code, stdout and stderr.
func (h *harness) python(input any) (int, string, string) {
	h.t.Helper()
	data, _ := json.Marshal(input)
	cmd := exec.Command("python3", "-B", "-c", harnessPython)
	cmd.Stdin = bytes.NewReader(data)
	cmd.Env = os.Environ()
	cmd.Dir = h.base
	var out, errs bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errs
	err := cmd.Run()
	code := 0
	if err != nil {
		exit, ok := err.(*exec.ExitError)
		if !ok {
			h.t.Fatal(err)
		}
		code = exit.ExitCode()
	}
	return code, out.String(), errs.String()
}

// prep runs Python code with the LaneBase fixture `p` on the project folder (see harnessPython).
func (h *harness) prep(code string) {
	h.t.Helper()
	if status, out, errs := h.python(map[string]any{"mode": "prep", "project": h.project, "code": code}); status != 0 {
		h.t.Fatalf("prep failed (%d):\n%s\n%s", status, out, errs)
	}
}

// snapshot copies the project folder aside under name; restore puts a snapshot back at the fixed path.
func (h *harness) snapshot(name string) {
	h.t.Helper()
	h.copyTree(h.project, filepath.Join(h.base, "snap-"+name))
}

func (h *harness) restore(name string) {
	h.t.Helper()
	if err := os.RemoveAll(h.project); err != nil {
		h.t.Fatal(err)
	}
	h.copyTree(filepath.Join(h.base, "snap-"+name), h.project)
}

func (h *harness) copyTree(from, to string) {
	h.t.Helper()
	_ = os.RemoveAll(to)
	if out, err := exec.Command("cp", "-a", from, to).CombinedOutput(); err != nil {
		h.t.Fatalf("cp: %v %s", err, out)
	}
}

// goMain runs this package's Main in this process with the frozen clock, capturing what it prints.
func (h *harness) goMain(argv []string) (code int, stdout, stderr string) {
	h.t.Helper()
	savedNow, savedMono, savedLife, savedClaim := Now, Monotonic, lifecycle.Now, claim.Now
	Now = func() time.Time { return h.now }
	Monotonic = func() float64 { return 0 }
	lifecycle.Now = func() time.Time { return h.now }
	claim.Now = func() time.Time { return h.now }
	defer func() { Now, Monotonic, lifecycle.Now, claim.Now = savedNow, savedMono, savedLife, savedClaim }()
	var panicked any
	stdout, stderr = capture(func() {
		defer func() { panicked = recover() }()
		code = Main(argv)
	})
	if panicked != nil {
		h.t.Fatalf("Main panicked: %v\nstdout: %s\nstderr: %s", panicked, stdout, stderr)
	}
	return code, stdout, stderr
}

// parity is the check: from snapshot `from`, run argv (after --project) with Python and with Go at the same path and
// compare everything. masked names JSON keys whose values may differ (a duration landing measures with its own clock).
// It leaves the Go run's result at the project path.
// ran is what one parity run's Go side gave: its exit code and stdout.
type ran struct {
	code   int
	stdout string
}

func (h *harness) parity(from string, argv []string, masked ...string) ran {
	h.t.Helper()
	full := append([]string{"--project", h.project}, argv...)
	h.restore(from)
	pyCode, pyOut, pyErr := h.python(map[string]any{"mode": "main", "argv": full})
	pyTree := filepath.Join(h.base, "python-result")
	_ = os.RemoveAll(pyTree)
	if err := os.Rename(h.project, pyTree); err != nil {
		h.t.Fatal(err)
	}
	h.restore(from)
	goCode, goOut, goErr := h.goMain(full)
	if goCode != pyCode {
		h.t.Errorf("%v: exit code %d, Python %d\nGo stderr: %s\nPython stderr: %s", argv, goCode, pyCode, goErr, pyErr)
	}
	if maskText(goOut, masked) != maskText(pyOut, masked) {
		h.t.Errorf("%v: stdout differs\nGo:\n%s\nPython:\n%s", argv, goOut, pyOut)
	}
	if goErr != pyErr {
		h.t.Errorf("%v: stderr differs\nGo:\n%s\nPython:\n%s", argv, goErr, pyErr)
	}
	h.compareTrees(pyTree, h.project, masked)
	h.compareRefs(pyTree, masked)
	return ran{goCode, goOut}
}

// compareRefs compares what Git says of the two repositories: every ref and the worktrees. The Python tree is moved back
// to the fixed path for Git to read it (its worktree links name that path), then the Go tree is put back.
func (h *harness) compareRefs(pyTree string, masked []string) {
	h.t.Helper()
	read := func() string {
		var b strings.Builder
		for _, args := range [][]string{{"for-each-ref", "--format=%(refname) %(objectname)"}, {"worktree", "list", "--porcelain"}, {"status", "--porcelain"}} {
			out, _ := exec.Command("git", append([]string{"-C", h.project}, args...)...).CombinedOutput()
			b.Write(out)
		}
		return b.String()
	}
	goRefs := read()
	goTree := filepath.Join(h.base, "go-result")
	_ = os.RemoveAll(goTree)
	if err := os.Rename(h.project, goTree); err != nil {
		h.t.Fatal(err)
	}
	if err := os.Rename(pyTree, h.project); err != nil {
		h.t.Fatal(err)
	}
	pyRefs := read()
	if err := os.Rename(h.project, pyTree); err != nil {
		h.t.Fatal(err)
	}
	if err := os.Rename(goTree, h.project); err != nil {
		h.t.Fatal(err)
	}
	if goRefs != pyRefs {
		h.t.Errorf("refs differ\nGo:\n%s\nPython:\n%s", goRefs, pyRefs)
	}
}

// compareTrees compares every path, its type and permission bits, a link's target and a file's bytes; a Git index (whose
// stat fields hold the moment each file was written) is left out, as is a lock file's being there.
func (h *harness) compareTrees(want, got string, masked []string) {
	h.t.Helper()
	list := func(root string) map[string]string {
		out := map[string]string{}
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			rel, _ := filepath.Rel(root, path)
			if rel == "." {
				return nil
			}
			info, err := os.Lstat(path)
			if err != nil {
				return err
			}
			name := filepath.Base(path)
			if name == "index" && strings.Contains(rel, ".git") {
				return nil
			}
			switch {
			case info.Mode()&os.ModeSymlink != 0:
				target, _ := os.Readlink(path)
				out[rel] = "link " + target
			case info.IsDir():
				out[rel] = fmt.Sprintf("dir %o", info.Mode().Perm())
			default:
				data, err := os.ReadFile(path)
				if err != nil {
					return err
				}
				text := string(data)
				if strings.HasSuffix(name, ".json") || strings.HasSuffix(name, ".jsonl") {
					text = maskText(text, masked)
				}
				out[rel] = fmt.Sprintf("file %o\n%s", info.Mode().Perm(), text)
			}
			return nil
		})
		if err != nil {
			h.t.Fatal(err)
		}
		return out
	}
	a, b := list(want), list(got)
	var names []string
	for name := range a {
		names = append(names, name)
	}
	for name := range b {
		if _, ok := a[name]; !ok {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	for _, name := range names {
		pa, okA := a[name]
		pb, okB := b[name]
		switch {
		case !okA:
			h.t.Errorf("only the Go run has %s", name)
		case !okB:
			h.t.Errorf("only the Python run has %s", name)
		case pa != pb:
			h.t.Errorf("%s differs\nGo:\n%s\nPython:\n%s", name, pb, pa)
		}
	}
}

// maskText replaces the value of each masked key in JSON text ("key": value up to the next comma, newline or brace).
func maskText(text string, masked []string) string {
	for _, k := range masked {
		var b strings.Builder
		rest := text
		needle := `"` + k + `": `
		for {
			i := strings.Index(rest, needle)
			if i < 0 {
				b.WriteString(rest)
				break
			}
			b.WriteString(rest[:i+len(needle)])
			rest = rest[i+len(needle):]
			if strings.HasPrefix(rest, "{") {
				depth := 0
				for j, r := range rest {
					if r == '{' {
						depth++
					} else if r == '}' {
						depth--
						if depth == 0 {
							rest = rest[j+1:]
							break
						}
					}
				}
			} else {
				j := strings.IndexAny(rest, ",\n}")
				if j < 0 {
					j = len(rest)
				}
				rest = rest[j:]
			}
			b.WriteString(`"<masked>"`)
		}
		text = b.String()
	}
	return text
}

// ---- the bridges: needs_d.go's functions, run by build.py itself on the Go cell's state ----

var bridgeHarness *harness

func wireBridges(h *harness) {
	bridgeHarness = h
	needRecoverInterrupted = func(cell *Cell, step string) (*pyjson.Map, error) {
		result, err := bridge(cell, "recover_interrupted", step)
		return pyjson.Dict(result), err
	}
	needChangedFiles = func(cell *Cell) []string {
		result, _ := bridge(cell, "changed_files")
		return strs(pyjson.List(result))
	}
	needSpecExcerpt = func(cell *Cell, ids []string) *pyjson.Map {
		result, _ := bridge(cell, "spec_excerpt", toAnyList(ids))
		return pyjson.Dict(result)
	}
	needWholeSuiteRecord = func(cell *Cell) *pyjson.Map {
		_, _ = bridge(cell, "whole_suite_record")
		return pyjson.Dict(cell.State.Get("whole_suite"))
	}
	needRunSuiteToPass = func(cell *Cell, step string, task *pyjson.Map) (*pyjson.Map, error) {
		result, err := bridge(cell, "run_suite_to_pass", step, task)
		return pyjson.Dict(result), err
	}
	needLimitWords = func(cell *Cell, result *pyjson.Map, again, what string) string {
		said, _ := bridge(cell, "limit_words", result, again, what)
		return pyjson.PyStr(said)
	}
	needFoldLaneHeavy = func(whole, own *pyjson.Map) {
		answer := bridgeArgs("fold_lane_heavy", whole, own)
		mergeInPlace(whole, pyjson.List(answer)[0])
	}
	needSecondsBetween = func(earlier, later any) any {
		value, _ := bridge(nil, "seconds_between", earlier, later)
		return value
	}
}

// bridge runs build.py's function on the cell (a Lane, a Checkout or the cell, with its state as the Go side holds it)
// and merges the state it leaves into the Go cell's in place.
func bridge(cell *Cell, function string, args ...any) (any, error) {
	h := bridgeHarness
	input := pyjson.M("mode", "bridge", "func", function, "args", args, "project", h.project, "ticket", "LOCAL-001", "kind", "cell",
		"lane", nil, "work", nil, "state", pyjson.NewMap())
	if cell != nil {
		input.Set("state", cell.State)
		input.Set("project", cell.Project)
		input.Set("ticket", cell.TicketID)
		if IsLane(cell) {
			input.Set("kind", "lane")
			input.Set("lane", laneName(cell))
		} else if _, ok := cell.Kind.(*CheckoutKind); ok {
			input.Set("kind", "checkout")
			input.Set("work", cell.Work())
		}
	} else {
		input.Set("kind", "none") // a function of no cell
	}
	data := pyjson.Dumps(input)
	status, out, errs := h.pythonText(data)
	if status != 0 {
		panic(fmt.Sprintf("bridge %s: %d\n%s\n%s", function, status, out, errs))
	}
	answer, err := pyjson.Loads([]byte(out))
	if err != nil {
		panic(fmt.Sprintf("bridge %s: %v\n%s", function, err, out))
	}
	got := pyjson.Dict(answer)
	bridgeLastArgs = got.Get("args")
	_, _ = Stdout.Write([]byte(pyjson.PyStr(got.Get("stdout"))))
	_, _ = Stderr.Write([]byte(pyjson.PyStr(got.Get("stderr"))))
	if cell != nil {
		if state := pyjson.Dict(got.Get("state")); state != nil {
			if IsLane(cell) {
				cell.State = mergeInPlace(cell.State, state).(*pyjson.Map)
			} else {
				mergeInPlace(cell.State, state)
			}
		}
	}
	if refusal := pyjson.Dict(got.Get("refusal")); refusal != nil {
		return nil, Refuse(pyjson.PyStr(refusal.Get("message")), pyjson.PyStr(refusal.Get("code")))
	}
	return got.Get("result"), nil
}

func (h *harness) pythonText(data string) (int, string, string) {
	cmd := exec.Command("python3", "-B", "-c", harnessPython)
	cmd.Stdin = strings.NewReader(data)
	cmd.Env = os.Environ()
	cmd.Dir = h.base
	var out, errs bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errs
	err := cmd.Run()
	if err != nil {
		if exit, ok := err.(*exec.ExitError); ok {
			return exit.ExitCode(), out.String(), errs.String()
		}
		panic(err)
	}
	return 0, out.String(), errs.String()
}

// mergeInPlace makes old hold what new holds, keeping old's maps (and the maps in its lists) as the same objects where
// both sides have one, so a reference the Go caller holds sees the change as a Python caller would.
func mergeInPlace(old, new any) any {
	om, okO := old.(*pyjson.Map)
	nm, okN := new.(*pyjson.Map)
	if okO && okN && om != nil {
		for _, k := range om.Keys() {
			if !nm.Has(k) {
				om.Pop(k)
			}
		}
		// keep the new order: re-set every key in new's order
		values := map[string]any{}
		for _, k := range nm.Keys() {
			values[k] = mergeInPlace(om.Get(k), nm.Get(k))
		}
		for _, k := range om.Keys() {
			om.Pop(k)
		}
		for _, k := range nm.Keys() {
			om.Set(k, values[k])
		}
		return om
	}
	ol, okO := old.([]any)
	nl, okN := new.([]any)
	if okO && okN && len(ol) == len(nl) {
		for i := range nl {
			ol[i] = mergeInPlace(ol[i], nl[i])
		}
		return ol
	}
	return new
}

// bridgeLastArgs is the arguments of the last call of a function of no cell, as build.py's function left them.
var bridgeLastArgs any

// bridgeArgs runs build.py's function of no cell and gives back its arguments as it left them (it changes them in place).
func bridgeArgs(function string, args ...any) any {
	_, _ = bridge(nil, function, args...)
	return bridgeLastArgs
}
