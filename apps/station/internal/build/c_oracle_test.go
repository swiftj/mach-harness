package build

// Part C's tests: stand-ins for what this part needs from the other parts (needs_c.go) while those are not joined. Each
// stand-in asks build.py itself (pyCell): the Go cell's project, ticket, cell.json and build.json are handed to a Python
// Cell, the Python function runs on it, and what it returns and leaves in the cell's state comes back. So the stand-ins
// behave as the Python does, side effects on disk included, and a whole command checked with them is checked against
// Python's own helpers.

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"mach/station/internal/pyjson"
)

const oraclePrelude = `import sys, json, os
os.environ.pop("MACH_STATION_NATIVE", None)
sys.argv = ["build.py"]
sys.path.insert(0, SCRIPTS)
import build
from pathlib import Path
data = json.loads(sys.stdin.read())
cell = build.Cell(Path(data["project"]), data["ticket"])
cell.info = data["info"]
cell.state = data["state"]
if data.get("fresh_main") is not None:
    cell.fresh_main = data["fresh_main"]
args = data.get("args")
out = {}
try:
    out["result"] = eval(data["expr"])
except build.BuildError as exc:
    out["refusal"] = {"message": str(exc), "code": exc.code}
out["state"] = cell.state
out["info"] = cell.info
out["fresh_main"] = getattr(cell, "fresh_main", None)
sys.stdout.write("\n@@ORACLE@@" + json.dumps(out, default=sorted))
`

// pyCell runs one Python expression (cell and args are in scope) on a Python Cell made from cell, and sets the Go cell's
// info, state and fresh_main to what the Python left. The result is the expression's value as JSON, or its refusal.
func pyCell(cell *Cell, expr string, args any) (any, error) {
	root := repoRootDir()
	input := pyjson.M("project", cell.Project, "ticket", cell.TicketID, "info", cell.Info, "state", cell.State, "expr", expr, "args", args)
	if cell.FreshMain != nil {
		input.Set("fresh_main", cell.FreshMain)
	}
	code := strings.Replace(oraclePrelude, "SCRIPTS", pyjson.Dumps(filepath.Join(root, "skills", "build", "scripts")), 1)
	cmd := exec.Command("python3", "-B", "-c", code)
	cmd.Dir = cell.Project
	cmd.Stdin = strings.NewReader(pyjson.Dumps(input))
	cmd.Env = append(os.Environ(), "PYTHONDONTWRITEBYTECODE=1")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	got, err := cmd.Output()
	if err != nil {
		panic("python oracle for " + expr + ": " + err.Error() + "\n" + stderr.String())
	}
	at := bytes.LastIndex(got, []byte("\n@@ORACLE@@"))
	value, err := pyjson.Loads(got[at+len("\n@@ORACLE@@"):])
	if err != nil {
		panic("python oracle answer: " + err.Error())
	}
	out := pyjson.Dict(value)
	// Only what the Python changed is taken: an unchanged dict stays the Go object the caller may hold parts of.
	if info := pyjson.Dict(out.Get("info")); !pyjson.Equal(info, cell.Info) {
		cell.Info = info
	}
	if state := pyjson.Dict(out.Get("state")); !pyjson.Equal(state, cell.State) {
		cell.State = state
	}
	if fresh := pyjson.Dict(out.Get("fresh_main")); !pyjson.Equal(fresh, cell.FreshMain) {
		cell.FreshMain = fresh
	}
	if refusal := pyjson.Dict(out.Get("refusal")); refusal != nil {
		return nil, Refuse(refusal.Get("message").(string), refusal.Get("code").(string))
	}
	return out.Get("result"), nil
}

// repoRootDir is the MACH checkout this package is in (read once: the tests change the working folder).
func repoRootDir() string { return testRepoRoot }

var testRepoRoot = func() string {
	dir, _ := os.Getwd() // apps/station/internal/build, where go test starts
	return filepath.Clean(filepath.Join(dir, "..", "..", "..", ".."))
}()

func cStrs(v any) []string {
	out := []string{}
	for _, item := range pyjson.List(v) {
		out = append(out, item.(string))
	}
	return out
}

func optStr(v any) string {
	s, _ := v.(string)
	return s
}

// laneRecordForTest is lane_record(cell), which is all a build without lanes needs.
func laneRecordForTest(cell *Cell) *pyjson.Map {
	record := pyjson.Dict(cell.State.Get("lanes"))
	if record == nil {
		return nil
	}
	if _, ok := record.Get("lanes").([]any); !ok {
		return nil
	}
	return record
}

// standIns sets every need of part C (and the core seams) to its Python stand-in for the test, and puts them back after.
// Lanes are not stood in for: a stand-in that meets them fails the test.
func standIns(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not here")
	}
	type saved struct {
		changed, own, setupCmd, timeout, hint, depFiles, fingerprint, identity, fault, calibrate, remember, limit, route, openLane,
		laneStatus, bring, mergeNote, mainWords, record, lock, shared, setup, tests any
	}
	before := saved{needChangedFiles, needOwnChanges, needSetupCommand, needSetupTimeout, needSetupHint, needDependencyFiles,
		needDependencyFingerprint, needCheckoutIdentity, needEnvironmentFault, needCalibrateTestFile, needRememberPythonCheck, needLimitWords,
		needRoute, needOpenLane, needLaneStatus, needBringUpToDate, needMergeNote, needMainWords, laneRecord, lanesLock, saveShared, ensureSetup, runTests}
	t.Cleanup(func() {
		needChangedFiles = before.changed.(func(*Cell) []string)
		needOwnChanges = before.own.(func(*Cell) *pyjson.Map)
		needSetupCommand = before.setupCmd.(func(*Cell) string)
		needSetupTimeout = before.timeout.(func(*Cell) int)
		needSetupHint = before.hint.(func(string) string)
		needDependencyFiles = before.depFiles.(func(string) []string)
		needDependencyFingerprint = before.fingerprint.(func(string) string)
		needCheckoutIdentity = before.identity.(func(string) any)
		needEnvironmentFault = before.fault.(func(*pyjson.Map) string)
		needCalibrateTestFile = before.calibrate.(func(*Cell) (*pyjson.Map, error))
		needRememberPythonCheck = before.remember.(func(*Cell, *pyjson.Map))
		needLimitWords = before.limit.(func(*Cell, *pyjson.Map, string, string) string)
		needRoute = before.route.(func(*Cell, string, *string, string) (*Cell, error))
		needOpenLane = before.openLane.(func(*Cell, string, *string, string) (*Cell, error))
		needLaneStatus = before.laneStatus.(func(*Cell, *pyjson.Map) string)
		needBringUpToDate = before.bring.(func(*Cell, string, int64, string, string) (*pyjson.Map, error))
		needMergeNote = before.mergeNote.(func(*pyjson.Map) string)
		needMainWords = before.mainWords.(func(*Cell, *pyjson.Map) *pyjson.Map)
		laneRecord = before.record.(func(*Cell) *pyjson.Map)
		lanesLock = before.lock.(func(*Cell, func() error) error)
		saveShared = before.shared.(func(*Cell) error)
		ensureSetup = before.setup.(func(*Cell, bool, bool, bool) (*pyjson.Map, error))
		runTests = before.tests.(func(*Cell) (*pyjson.Map, error))
	})
	must := func(v any, err error) any {
		if err != nil {
			panic(err)
		}
		return v
	}
	noLanes := func(cell *Cell) {
		if laneRecordForTest(cell) != nil {
			panic("part C's stand-ins do not cover lanes")
		}
	}
	needChangedFiles = func(cell *Cell) []string { return cStrs(must(pyCell(cell, "build.changed_files(cell)", nil))) }
	needOwnChanges = func(cell *Cell) *pyjson.Map { return pyjson.Dict(must(pyCell(cell, "build.own_changes(cell)", nil))) }
	needSetupCommand = func(cell *Cell) string { return optStr(must(pyCell(cell, "build.setup_command(cell)", nil))) }
	needSetupTimeout = func(cell *Cell) int {
		n, _ := pyjson.Int(must(pyCell(cell, "build.setup_timeout(cell)", nil)))
		return int(n)
	}
	needSetupHint = func(ticketID string) string {
		return `build.py set-commands ` + ticketID + ` --setup-cmd "<command>" --reason "<why>"`
	}
	needDependencyFiles = func(work string) []string {
		return cStrs(pyOracle(t, "build.dependency_files(Path(data))", work))
	}
	needDependencyFingerprint = func(work string) string {
		return pyOracle(t, "build.dependency_fingerprint(Path(data))", work).(string)
	}
	needCheckoutIdentity = func(work string) any { return pyOracle(t, "build.checkout_identity(Path(data))", work) }
	needEnvironmentFault = func(result *pyjson.Map) string { return optStr(pyOracle(t, "build.environment_fault(data)", result)) }
	needCalibrateTestFile = func(cell *Cell) (*pyjson.Map, error) {
		v, err := pyCell(cell, "build.calibrate_test_file(cell)", nil)
		return pyjson.Dict(v), err
	}
	needRememberPythonCheck = func(cell *Cell, check *pyjson.Map) {
		must(pyCell(cell, "build.remember_python_check(cell, args)", check))
	}
	needLimitWords = func(cell *Cell, result *pyjson.Map, again, what string) string {
		return must(pyCell(cell, "build.limit_words(cell, args[0], args[1], args[2])", []any{result, again, what})).(string)
	}
	needRoute = func(cell *Cell, taskID string, holder *string, step string) (*Cell, error) {
		noLanes(cell)
		return cell, nil
	}
	needOpenLane = func(cell *Cell, name string, holder *string, step string) (*Cell, error) {
		noLanes(cell)
		return nil, Refuse(cell.TicketID+" is not built in lanes; there is no lane "+name+". Run: build.py next "+cell.TicketID, "no-lanes")
	}
	needLaneStatus = func(cell *Cell, entry *pyjson.Map) string { panic("part C's stand-ins do not cover lanes") }
	needBringUpToDate = func(cell *Cell, when string, loop int64, findings, fetchAs string) (*pyjson.Map, error) {
		v, err := pyCell(cell, "build.bring_up_to_date(cell, args[0], args[1], args[2] or None, args[3] or None)", []any{when, loop, findings, fetchAs})
		return pyjson.Dict(v), err
	}
	needMergeNote = func(record *pyjson.Map) string { return optStr(pyOracle(t, "build.merge_note(data)", record)) }
	needMainWords = func(cell *Cell, synced *pyjson.Map) *pyjson.Map {
		var given any
		if synced != nil {
			given = synced
		}
		return pyjson.Dict(must(pyCell(cell, "build.main_words(cell, args)", given)))
	}
	laneRecord = laneRecordForTest
	lanesLock = func(cell *Cell, body func() error) error { panic("part C's stand-ins do not cover lanes") }
	saveShared = func(cell *Cell) error {
		_, err := pyCell(cell, "build.save_shared(cell)", nil)
		return err
	}
	ensureSetup = func(cell *Cell, save, force, atStart bool) (*pyjson.Map, error) {
		v, err := pyCell(cell, "build.ensure_setup(cell, save=args[0], force=args[1], at_start=args[2])", []any{save, force, atStart})
		return pyjson.Dict(v), err
	}
	runTests = func(cell *Cell) (*pyjson.Map, error) {
		v, err := pyCell(cell, "build.run_tests(cell)", nil)
		return pyjson.Dict(v), err
	}
}

// pyOracle evaluates one expression of build.py with `data` (JSON) in scope.
func pyOracle(t *testing.T, expr string, data any) any {
	code := `import sys, json
sys.argv = ["build.py"]
sys.path.insert(0, ` + pyjson.Dumps(filepath.Join(repoRootDir(), "skills", "build", "scripts")) + `)
import build
from pathlib import Path
data = json.loads(sys.stdin.read())
sys.stdout.write("\n@@ORACLE@@" + json.dumps(` + expr + `, default=sorted))
`
	cmd := exec.Command("python3", "-B", "-c", code)
	cmd.Stdin = strings.NewReader(pyjson.Dumps(data))
	cmd.Env = append(os.Environ(), "PYTHONDONTWRITEBYTECODE=1")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	got, err := cmd.Output()
	if err != nil {
		panic("python: " + err.Error() + "\n" + stderr.String())
	}
	at := bytes.LastIndex(got, []byte("\n@@ORACLE@@"))
	value, err := pyjson.Loads(got[at+len("\n@@ORACLE@@"):])
	if err != nil {
		panic(err)
	}
	return value
}
