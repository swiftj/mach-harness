package build

import (
	"encoding/json"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mach/station/internal/pyjson"
)

// awkwardPlans are plans written to find where Go's text handling could part from Python's.
var awkwardPlans = []string{
	"## Tasks\n- [ ] T01 [test] a — `tests/a.py` (FR-01, FR-01, AC-002, INV-1, xFR-03, FR-04x, FR-05_)\n- [x] T02 [impl] b — `a.py`, `b c.py`, `../x.py`, `/abs.py`, `-x.py`, `./y.py` (FR-01)\n",
	"## TASKS\r\n- [X] R1-T01 [docs] r — `d.md`\r\n\x0b## File Touch Map\x1c| `a.py` | edit | R1-T01, T02 |\u2028| a.py | x | T01 |\n",
	"## Tasks  \n  * [ ] T01  [contract]   c — `x.py` — `y.py` (FR-٠١)\n+ [ ] T١ [impl] unicode digits — `z.py`\n- [ ]T03 [impl] no space\n- [ ] T04 [bogus] kind\n- [] T05 [impl] box\n",
	"## Ta\u212Asks\n- [ ] T01 [impl] Kelvin — `k.py`\n## tasks\n- [ ] T02 [impl] lower — `l.py`\n##Tasks\n- [ ] T03 [impl] no space heading\n",
	"## File touch map\n| File | Change | Tasks |\n|---|---|---|\n| `src/a.py` | new | T01, T02, R2-T03 |\n| `src/b.py` |\n| `` | x | T01 |\n|`c.py`|e|T01|\n| `é/ü.py` | e | T02 |\n## Tasks\n- [ ] T01 [test] t\n- [ ] T02 [impl] i — `src/c.py`\n- [ ] R2-T03 [refactor] r\n",
	"## Tasks\n- [ ] T01 [impl] a — `" + strings.Repeat("x", 256) + "` `ok.py`\n- [ ] T02 [impl] em—dash — `a.py`\n- [ ] T03 [impl] `prose.py` —`no.py` — `yes.py`, `[x].py`, `a+b.py`\n",
	"no headings at all\n- [ ] T01 [impl] x — `a.py`\n", "", "##\n## \n## Tasks\n\n- [ ] T01 [docs] only\n",
	"## Tasks\n- [ ] T01 [impl] tab\tseparated — `a.py`\n- [ ] T02 [impl] nbsp\u00a0— `b.py`\n- [ ] T03 [impl] trailing \u3000\n",
}

func randomPlan(rng *rand.Rand) string {
	pieces := []string{"## Tasks", "## tasks ", "## File touch map", "## Contracts", "### Lanes", "- [ ] T01 [test] write — `tests/t.py` (FR-01)",
		"- [x] T02 [impl] code — `a.py`, `b.py` (FR-01, AC-02)", "* [ ] R1-T03 [docs] doc — `README.md`", "+ [X] T04 [refactor] tidy",
		"- [ ] T05 [contract] api — `api.yaml` — `x.py` (INV-03)", "| `a.py` | edit | T01, T02 |", "| `b.py` | new | R1-T03 |",
		"|------|--------|", "| File | Change | Tasks |", "", "text with `code.py` in it", "- [ ] T06 [impl] é — `é.py` (FR-10)",
		"\t- [ ] T07 [impl] indented — `i.py`", "- [ ] T08 [impl] 中文 — `docs/中文.md` (FR-08 FR-09)", "| `../up.py` | x | T01 |"}
	seps := []string{"\n", "\r\n", "\r", "\u2028", "\n\n"}
	var b strings.Builder
	for n := rng.Intn(14) + 1; n > 0; n-- {
		b.WriteString(pieces[rng.Intn(len(pieces))])
		b.WriteString(seps[rng.Intn(len(seps))])
	}
	return b.String()
}

func planCorpus(t *testing.T) []string {
	data, err := os.ReadFile(filepath.Join("testdata", "plans.json"))
	if err != nil {
		t.Fatal(err)
	}
	var plans []string
	if err := json.Unmarshal(data, &plans); err != nil {
		t.Fatal(err)
	}
	plans = append(plans, awkwardPlans...)
	rng := rand.New(rand.NewSource(7))
	for i := 0; i < 400; i++ {
		plans = append(plans, randomPlan(rng))
	}
	return plans
}

func TestParsePlanIsPythons(t *testing.T) {
	plans := planCorpus(t)
	var want []json.RawMessage
	python(t, `print(json.dumps([build.parse_plan(text) for text in data]))`, plans, &want)
	for i, text := range plans {
		got, _ := ParsePlanAny(text)
		parsed, err := pyjson.Loads(want[i])
		if err != nil {
			t.Fatal(err)
		}
		if pyjson.Dumps(got) != pyjson.Dumps(parsed) {
			t.Errorf("%q:\n got %s\nwant %s", text, pyjson.Dumps(got), pyjson.Dumps(parsed))
		}
	}
}

func TestTickPlanIsPythons(t *testing.T) {
	plans := []string{"## Tasks\n- [ ] T01 [impl] a\n- [ ] T01 [impl] again\n", "## Tasks\r\n  * [ ]  T02 x\r\n- [ ] T020 [impl]\n- [ ] T02\tz\n",
		"- [ ] T01\n", "- [x] T01 a\n- [ ] T1 b\n", "no task\n", "-\n[ ] T01 a\n", "- [ ] R1-T01 [impl] r\n"}
	var want []string
	python(t, `
import tempfile, pathlib
out = []
for text in data:
    with tempfile.TemporaryDirectory() as root:
        cell = build.Cell.__new__(build.Cell)
        cell.root = pathlib.Path(root)
        (cell.root / "plan.md").write_bytes(text.encode())
        for task in ("T01", "T02", "R1-T01"):
            build.tick_plan(cell, task)
        out.append((cell.root / "plan.md").read_bytes().decode())
print(json.dumps(out))`, plans, &want)
	for i, text := range plans {
		root := t.TempDir()
		cell := &Cell{Root: root}
		if err := os.WriteFile(filepath.Join(root, "plan.md"), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		for _, task := range []string{"T01", "T02", "R1-T01"} {
			if err := TickPlan(cell, task); err != nil {
				t.Fatal(err)
			}
		}
		got, _ := os.ReadFile(filepath.Join(root, "plan.md"))
		if string(got) != want[i] {
			t.Errorf("%q: %q, want %q", text, got, want[i])
		}
	}
	if err := TickPlan(&Cell{Root: t.TempDir()}, "T01"); err != nil {
		t.Error(err)
	}
}

func TestPlanSectionAndExcerptArePythons(t *testing.T) {
	texts := append(planCorpus(t)[:60], "## Contracts\n\n- `a`: one <!-- hidden\n-->\n## Next\n", "## contracts   \n\n\nbody\n##not\n## x",
		"## Contracts and more\nno\n## Contracts\nyes\n", "##\nContracts\nbody", "## Contracts\n## Next", "## Contracts", "## Contracts  \t",
		"x\n## ENGINEERING DECİSIONS\n- é\n### sub\n##\tnext\n", "## Engineering decisions\n<!--a-->b<!--c\n", "## Contracts \u00a0\nx\u2028y\n##\u3000z")
	outputs := []string{"", "short", strings.Repeat("ok line\n", 30), strings.Repeat("x", 5000), "E   assert 1 == 2\n" + strings.Repeat("filler\n", 200) + "FAİLED\n" + strings.Repeat("tail\n", 80),
		"couldn't create cache file '/tmp/xcrun_db-abc' (errno=Operation not permitted)\nok", strings.Repeat("Error: boom é\n", 600),
		strings.Repeat("a", 900) + "\n" + strings.Repeat("Traceback\n", 40) + strings.Repeat("中", 3000)}
	var want struct {
		Contracts, Decisions []string
		Excerpts             []string
		Small                []string
	}
	python(t, `print(json.dumps({"Contracts": [build.plan_section(t, "Contracts") for t in data["texts"]],
	"Decisions": [build.plan_section(t, "Engineering decisions") for t in data["texts"]],
	"Excerpts": [build.output_excerpt(o) for o in data["outputs"]], "Small": [build.output_excerpt(o, 300) for o in data["outputs"]]}))`,
		map[string]any{"texts": texts, "outputs": outputs}, &want)
	for i, text := range texts {
		if got := PlanSection(text, "Contracts"); got != want.Contracts[i] {
			t.Errorf("Contracts of %q: %q, want %q", text, got, want.Contracts[i])
		}
		if got := PlanSection(text, "Engineering decisions"); got != want.Decisions[i] {
			t.Errorf("decisions of %q: %q, want %q", text, got, want.Decisions[i])
		}
	}
	for i, output := range outputs {
		if got := OutputExcerpt(output, ExcerptLimit); got != want.Excerpts[i] {
			t.Errorf("excerpt %d:\n got %q\nwant %q", i, got, want.Excerpts[i])
		}
		if got := OutputExcerpt(output, 300); got != want.Small[i] {
			t.Errorf("small excerpt %d:\n got %q\nwant %q", i, got, want.Small[i])
		}
	}
}
