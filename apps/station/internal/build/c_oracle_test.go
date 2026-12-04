package build

// Part C's tests' Python side: pyCell asks build.py itself, handing the Go cell's project, ticket, cell.json and build.json
// to a Python Cell, and pyOracle evaluates one expression of build.py; the Go side is always the real Go function.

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

// standIns was part C's set of Python stand-ins for the other parts' functions; the parts are joined, so every Go
// function is the real one now and only Python itself (the reference side) is needed.
func standIns(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not here")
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
