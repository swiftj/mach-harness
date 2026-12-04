package lanes

// Every test here runs the real lanes.py (skills/build/scripts) on the same inputs and compares its answers, as json.dumps
// writes them, with the Go functions', as pyjson.Dumps writes them. The inputs are every plan the Python tests of lanes.py
// (tests/test_lanes.py) give it, recorded while they run, and the awkward plans below, read by the real parse_plan.

import (
	"errors"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"mach/internal/py/pyjson"
)

func root(t *testing.T) string {
	t.Helper()
	_, file, _, _ := runtime.Caller(0)
	dir, err := filepath.Abs(filepath.Join(filepath.Dir(file), "..", "..", "..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func python(t *testing.T, code string, args ...string) []byte {
	t.Helper()
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not here")
	}
	cmd := exec.Command("python3", append([]string{"-I", "-c", "import sys; sys.dont_write_bytecode = True\n" + code}, args...)...)
	cmd.Dir = root(t)
	out, err := cmd.Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			t.Fatalf("python failed: %v\n%s", err, exit.Stderr)
		}
		t.Skipf("python3 cannot run: %v", err)
	}
	return out
}

// pythonParsePlan is a ParsePlan that runs build.py's own parse_plan.
func pythonParsePlan(t *testing.T) func(string) (any, error) {
	return func(text string) (any, error) {
		out := python(t, `import json
sys.path.insert(0, "skills/build/scripts")
import lanes
sys.stdout.write(json.dumps(lanes.load_parse_plan()(sys.argv[1])))`, text)
		return pyjson.Loads(out)
	}
}

const harvest = `import io, json, unittest
sys.path.insert(0, "tests")
sys.path.insert(0, "skills/build/scripts")
import test_lanes as T
L = T.lanes
recorded = {}
def wrap(name):
    real = getattr(L, name)
    def recording(text, *rest, **kw):
        recorded.setdefault(json.dumps([text, *rest[:2]]), None)
        return real(text, *rest, **kw)
    setattr(L, name, recording)
real = {name: getattr(L, name) for name in ("plan", "problems", "uses_additions", "annotate", "task_walk")}
for name in real:
    wrap(name)
unittest.TextTestRunner(stream=io.StringIO()).run(unittest.defaultTestLoader.loadTestsFromModule(T))
for name, function in real.items():
    setattr(L, name, function)
extra = json.loads(sys.argv[1])
out = []
for key in list(recorded) + [json.dumps([text]) for text in extra]:
    item = json.loads(key)
    text = item[0]
    tasks, touch = (item[1], item[2]) if len(item) == 3 else T.parse_plan(text)
    out.append({"text": text, "tasks": tasks, "touch": touch, "uses": L.uses_additions(text),
                "walk": [list(L.task_walk(text)[0]), L.task_walk(text)[1]],
                "annotate": L.annotate(text, json.loads(json.dumps(tasks))),
                "plan": L.plan(text, json.loads(json.dumps(tasks)), touch),
                "problems": L.problems(text, json.loads(json.dumps(tasks)), touch)})
sys.stdout.write(json.dumps(out))`

func plan(lines ...string) string {
	return "# Plan: SLICE-001: Sample\n\n## Contracts\n\n- None.\n\n## Tasks\n\n" + strings.Join(lines, "\n") +
		"\n\n## File touch map\n\n| File | Change | Tasks |\n|------|--------|-------|\n| `shared.py` | edit | T02, T05 |\n\n## Engineering decisions\n\n- None.\n"
}

var awkward = []string{
	plan("### Lanes", "- [ ] T01 [test] A — `a.py` (FR-01)", "- [ ] T02 [impl] A — `b.py` (FR-01)"),
	plan("- [ ] T01 [impl] A — `a.py` (after t02)", "- [ ] T02 [impl] B — `b.py` (AFTER  T01, after T01, after R1-T03)",
		"- [ ] R1-T03 [impl] C — `c.py`"),
	plan("- [ ] T01 [impl] A — `a.py` (éafter T02)", "- [ ] T02 [impl] B — `b.py` (after T01é)", "- [ ] T03 [impl] C — `c.py` (after T01_x, xafter T02)",
		"- [ ] T04 [impl] D — `d.py` (after\u00a0T01)", "- [ ] T05 [impl] E — `e.py` (after T٠١ and after T02)"),
	plan("```", "### Lanes", "- [ ] T01 [impl] fenced — `a.py`", "~~~", "### Not closed by tilde", "```", "### Before the lanes",
		"- [ ] T02 [impl] B — `b.py`"),
	plan("- [ ] T01 [impl] loose — `a.py`", "###   after   THE   lanes  ", "- [ ] T02 [impl] B — `b.py`", "### Lanes", "- [ ] T03 [impl] C — `c.py`",
		"### Lanes", "### Backend", "- [ ] T04 [docs] D"),
	plan("### Before the lanes", "- [ ] T01 [test] t — `tests/t.py` (FR-01, AC-02, FR-1, INV-01)", "### Lanes",
		"- [ ] T02 [impl] i — `x.py` (after T09)", "- [ ] T03 [impl] j — `y.py` (after T03)", "- [ ] T04 [impl] k — `z.py` (after T05)",
		"### After the lanes", "- [ ] T05 [impl] l — `w.py`", "- [ ] T06 [impl] m — `v.py` (after T05)"),
	plan("### Lanes", "- [ ] T01 [test] t — `tests/t.py` (FR-01, FR-02)", "- [ ] T02 [impl] i — `a.py` (FR-03)",
		"- [ ] T03 [impl] j — `a.py` (FR-01, FR-02)", "- [ ] T04 [impl] k — `b.py`", "- [ ] T05 [docs] none", "- [ ] T06 [docs] none either",
		"- [ ] T07 [docs] 3", "- [ ] T08 [docs] 4", "- [ ] T09 [docs] 5", "- [ ] T10 [docs] 6"),
	plan("### Lanes", "- [ ] T01 [docs] only no-file task", "- [ ] T02 [impl] B — `b.py`"),
	"## TASKS\r\n- [x] T01 [impl] A — `a.py`\r\n\x0b### Lanes\x1c* [ ] T02 [impl] B — `b.py` (after T01)\u2028+ [X] T03 [docs] C — `c.py`\n## Other\n- [ ] T04 [impl] D — `d.py`\n",
	"## Ta\u212Asks\n### Lanes\n- [ ] T01 [impl] A — `a.py`\n- [ ] T01 [impl] again — `b.py`\n",
	"no tasks at all\n",
	"",
}

func TestEveryPlanAsPythonReadsIt(t *testing.T) {
	ParsePlan = pythonParsePlan(t)
	// The awkward plans read by the Go ParsePlan (the real parse_plan) give the same tasks the harvest reads.
	for _, text := range awkward[:3] {
		parsed, err := ParsePlan(text)
		if err != nil {
			t.Fatal(err)
		}
		if pair := pyjson.List(parsed); len(pair) != 2 || pyjson.Dict(pair[1]) == nil {
			t.Fatalf("ParsePlan gave %s", pyjson.Dumps(parsed))
		}
	}
	out := python(t, harvest, pyjson.Dumps(toAny(awkward)))
	cases, err := pyjson.Loads(out)
	if err != nil {
		t.Fatal(err)
	}
	list := pyjson.List(cases)
	if len(list) < 100 {
		t.Fatalf("only %d plans were recorded", len(list))
	}
	for n, item := range list {
		c := pyjson.Dict(item)
		text := c.Get("text").(string)
		tasks := pyjson.List(c.Get("tasks"))
		touch := pyjson.Dict(c.Get("touch"))
		before := pyjson.Dumps(tasks)
		found, headings := TaskWalk(text)
		walk := []any{}
		for _, w := range found {
			var phase any
			if w.Phase != "" {
				phase = w.Phase
			}
			walk = append(walk, []any{w.ID, w.Kind, w.Body, phase})
		}
		annotated := []any{}
		for _, m := range Annotate(text, tasks) {
			annotated = append(annotated, m)
		}
		for _, check := range []struct {
			what string
			got  any
		}{
			{"uses", UsesAdditions(text)},
			{"walk", []any{walk, toAny(headings)}},
			{"annotate", annotated},
			{"plan", Plan(text, tasks, touch)},
			{"problems", toAny(Problems(text, tasks, touch))},
		} {
			if want, got := pyjson.Dumps(c.Get(check.what)), pyjson.Dumps(check.got); want != got {
				t.Errorf("plan %d, %s:\n%q\n got %s\nwant %s", n, check.what, text, got, want)
			}
		}
		if pyjson.Dumps(tasks) != before {
			t.Errorf("plan %d: the tasks given were changed", n)
		}
	}
}

func TestTheTaskPatternIsTheBuildStations(t *testing.T) {
	out := python(t, `sys.path.insert(0, "skills/build/scripts")
import lanes
sys.stdout.write(lanes.TASK_RE.pattern)`)
	if string(out) != `^\s*[-*+]\s+\[([ xX])\]\s+((?:R\d+-)?T\d+)\s+\[(test|impl|contract|refactor|docs)\]\s+(.*)$` {
		t.Fatalf("lanes.py's TASK_RE changed: %s; port the change to TaskRE", out)
	}
}
