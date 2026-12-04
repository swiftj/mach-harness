//go:build pybridge

package build

// A development build only (go build -tags pybridge): part D's needs (needs_d.go) answered by build.py's own functions, so
// that the program's lanes, lanes-open, hand-back and join can run inside the Python test suite before the other parts are
// joined. MACH_PYBRIDGE_ROOT names the MACH checkout whose skills/build/scripts/build.py answers. Never in a release.

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"mach/station/internal/pyjson"
)

const pyBridgeProgram = `
import sys, os, io, json
from pathlib import Path
from contextlib import redirect_stdout, redirect_stderr
ROOT = Path(os.environ["MACH_PYBRIDGE_ROOT"])
sys.argv = ["build.py"]
for sub in ("skills/intent/scripts", "skills/build/scripts"):
    sys.path.insert(0, str(ROOT / sub))
import build
given = json.loads(sys.stdin.read())
if given["kind"] == "none":
    args = given["args"]
    print(json.dumps({"result": getattr(build, given["func"])(*args), "args": args, "state": None, "refusal": None, "stdout": "", "stderr": ""}))
    sys.exit(0)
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
build._HELD[str(build.lanes_lock_path(cell.root))] = 1
out, err = io.StringIO(), io.StringIO()
refusal, result = None, None
with redirect_stdout(out), redirect_stderr(err):
    try:
        result = getattr(build, given["func"])(obj, *given["args"])
    except build.BuildError as exc:
        refusal = {"code": exc.code, "message": str(exc)}
print(json.dumps({"result": result, "state": obj.state, "refusal": refusal, "stdout": out.getvalue(), "stderr": err.getvalue()}))
`

func init() {
	needRecoverInterrupted = func(cell *Cell, step string) (*pyjson.Map, error) {
		result, err := pyBridge(cell, "recover_interrupted", step)
		return pyjson.Dict(result), err
	}
	needChangedFiles = func(cell *Cell) []string {
		result, _ := pyBridge(cell, "changed_files")
		return strs(pyjson.List(result))
	}
	needSpecExcerpt = func(cell *Cell, ids []string) *pyjson.Map {
		result, _ := pyBridge(cell, "spec_excerpt", toAnyList(ids))
		return pyjson.Dict(result)
	}
	needWholeSuiteRecord = func(cell *Cell) *pyjson.Map {
		_, _ = pyBridge(cell, "whole_suite_record")
		return pyjson.Dict(cell.State.Get("whole_suite"))
	}
	needRunSuiteToPass = func(cell *Cell, step string, task *pyjson.Map) (*pyjson.Map, error) {
		result, err := pyBridge(cell, "run_suite_to_pass", step, task)
		return pyjson.Dict(result), err
	}
	needLimitWords = func(cell *Cell, result *pyjson.Map, again, what string) string {
		said, _ := pyBridge(cell, "limit_words", result, again, what)
		return pyjson.PyStr(said)
	}
	needFoldLaneHeavy = func(whole, own *pyjson.Map) {
		answer := pyBridgeArgs("fold_lane_heavy", whole, own)
		mergeStateInPlace(whole, pyjson.List(answer)[0])
	}
	needSecondsBetween = func(earlier, later any) any {
		value, _ := pyBridge(nil, "seconds_between", earlier, later)
		return value
	}
}

func pyBridge(cell *Cell, function string, args ...any) (any, error) {
	input := pyjson.M("func", function, "args", args, "kind", "none")
	if cell != nil {
		input.Update(pyjson.M("kind", "cell", "project", cell.Project, "ticket", cell.TicketID, "state", cell.State))
		if IsLane(cell) {
			input.Update(pyjson.M("kind", "lane", "lane", laneName(cell)))
		} else if _, ok := cell.Kind.(*CheckoutKind); ok {
			input.Update(pyjson.M("kind", "checkout", "work", cell.Work()))
		}
	}
	cmd := exec.Command("python3", "-B", "-c", pyBridgeProgram)
	cmd.Stdin = bytes.NewReader([]byte(pyjson.Dumps(input)))
	cmd.Env = pyjson.Environ()
	cmd.Dir = filepath.Dir(os.Getenv("MACH_PYBRIDGE_ROOT") + "/")
	var out, errs bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errs
	if err := cmd.Run(); err != nil {
		Raise(fmt.Errorf("pybridge %s: %v\n%s", function, err, errs.String()))
	}
	answer, err := pyjson.Loads(out.Bytes())
	if err != nil {
		Raise(err)
	}
	got := pyjson.Dict(answer)
	pyBridgeLastArgs = got.Get("args")
	if said := pyjson.PyStr(got.Get("stdout")); said != "" {
		_, _ = Stdout.Write([]byte(said))
	}
	if said := pyjson.PyStr(got.Get("stderr")); said != "" {
		_, _ = Stderr.Write([]byte(said))
	}
	if cell != nil {
		if state := pyjson.Dict(got.Get("state")); state != nil {
			cell.State = mergeStateInPlace(cell.State, state).(*pyjson.Map)
		}
	}
	if refusal := pyjson.Dict(got.Get("refusal")); refusal != nil {
		return nil, Refuse(pyjson.PyStr(refusal.Get("message")), pyjson.PyStr(refusal.Get("code")))
	}
	return got.Get("result"), nil
}

// mergeStateInPlace makes old hold what new holds, keeping old's maps as the same objects where both have one.
func mergeStateInPlace(old, new any) any {
	om, okO := old.(*pyjson.Map)
	nm, okN := new.(*pyjson.Map)
	if okO && okN && om != nil {
		values := map[string]any{}
		for _, k := range nm.Keys() {
			values[k] = mergeStateInPlace(om.Get(k), nm.Get(k))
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
			ol[i] = mergeStateInPlace(ol[i], nl[i])
		}
		return ol
	}
	return new
}

// pyBridgeLastArgs is the arguments of the last call of a function of no cell, as build.py's function left them.
var pyBridgeLastArgs any

// pyBridgeArgs runs build.py's function of no cell and gives back its arguments as it left them (it changes them in place).
func pyBridgeArgs(function string, args ...any) any {
	_, _ = pyBridge(nil, function, args...)
	return pyBridgeLastArgs
}
