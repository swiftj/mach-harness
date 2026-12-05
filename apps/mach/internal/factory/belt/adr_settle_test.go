package belt_test

import (
	"slices"
	"strings"
	"testing"

	"mach/internal/adr"
	"mach/internal/cli"
	"mach/internal/config"
	"mach/internal/factory/belt"
	"mach/internal/factory/decide"
	"mach/internal/factory/intake/baseline"
	"mach/internal/testkit"
)

// 0.38.1's tests/test_adr_settle.py SettleCommandTest and WaitingTicketsTest: a drafted baseline ADR's open points are settled
// one at a time by `adr settle`; `adr list` and `adr baseline` report what is left; accept waits for the last point.
// `adr baseline` (internal/factory/intake/baseline) sits under the belt's adr group, joined as the program joins them,
// with the tickets waiting for it read from the belt's own next step.

var stPoints = []string{"Which Python versions are supported and tested", "Whether type checking is used"}

// stOn is p with the whole tree, the belt's commands, and `adr baseline` joined to the belt.
func stOn(t *testing.T, p *testkit.Project) *testkit.Project {
	t.Helper()
	n := needs()
	n.Baseline = &belt.BaselineNeeds{
		Draft: func(c *cli.Call, topic string, decision int) (*belt.Drafted, error) {
			cfg, err := config.Load(c.Project)
			if err != nil {
				return nil, err
			}
			d, err := baseline.Draft(c, c.Project, cfg.ADR, topic, decision)
			if err != nil {
				return nil, err
			}
			return &belt.Drafted{Evidence: d.Evidence, OpenPoints: d.OpenPoints, AppliesTo: d.AppliesTo}, nil
		},
		Recorded: func(c *cli.Call, topic string, decision int, id, file string, _ *belt.Drafted) error {
			return baseline.Recorded(c.Project, topic, decision, id, file, c.Now())
		},
	}
	on(t, p, n)
	b := belt.New(n)
	waiting := &baseline.Needs{WaitingForBaseline: func(c *cli.Call) []string {
		var out []string
		for _, id := range decide.OpenTickets(c.Project) {
			if step, err := b.Next(c, id, true); err == nil && step.Needs != nil && *step.Needs == "adr-baseline" {
				out = append(out, id)
			}
		}
		return out
	}}
	for _, c := range p.Root.Sub {
		if c.Name == "adr" {
			c.Sub = append(c.Sub, baseline.Commands(waiting)[0].Sub...)
		}
	}
	return p
}

type stFx struct {
	t    *testing.T
	p    *testkit.Project
	file string
}

// newSettle is a Python repository with no ADR, its baseline gathered, and the language decision drafted with two open
// points.
func newSettle(t *testing.T) *stFx {
	t.Helper()
	t.Parallel()
	p := stOn(t, testkit.New(t))
	for name, text := range map[string]string{
		"pyproject.toml": "[project]\nname = 'shop'\nrequires-python = '>=3.11'\ndependencies = ['fastapi>=0.110']\n", "uv.lock": "version = 1\n",
		".python-version": "3.12\n", "shop/__init__.py": "", "shop/api.py": "x = 1\n", "tests/test_api.py": "def test_a():\n    pass\n",
		".gitignore": ".factory/\n",
	} {
		p.Write(name, text)
	}
	p.Commit("first")
	answer(p.Mach("adr", "baseline"))
	args := []string{"adr", "new", "--baseline", "language", "--title", "Use Python and the standard library", "--context", "Written down for the baseline.",
		"--decision", "The code is Python and uses only the standard library.", "--option", "Python with the standard library only",
		"--consequence", "Good, because nothing needs installing."}
	for _, point := range stPoints {
		args = append(args, "--open-point", point)
	}
	written := answer(p.Mach(args...))
	return &stFx{t: t, p: p, file: s(written, "file")}
}

func (f *stFx) settle(args ...string) map[string]any {
	f.t.Helper()
	return answer(f.p.Mach(append([]string{"adr", "settle", "ADR-0001"}, args...)...))
}

func (f *stFx) refused(code string, args ...string) string {
	f.t.Helper()
	msg, next := f.p.Mach(append([]string{"adr", "settle"}, args...)...).Refused(code)
	return msg + " " + next
}

// Settling a point says what is left; accept is refused while a point is open and done after the last one.
func TestSettleReportsWhatIsLeftAndAcceptFollowsTheLastPoint(t *testing.T) {
	f := newSettle(t)
	got := f.settle("--point", "2", "--answer", "No type checker for now.")
	point, _ := got["point"].(map[string]any)
	if s(got, "status") != "SETTLED" || s(point, "text") != stPoints[1] || s(got, "recorded_as") != "settled" || got["open_left"] != float64(1) || got["committed"] != false {
		t.Fatalf("%v", got)
	}
	if left := got["open_points"].([]any); len(left) != 1 || left[0].(map[string]any)["number"] != float64(1) || s(left[0].(map[string]any), "text") != stPoints[0] {
		t.Errorf("open points %v", left)
	}
	msg, _ := f.p.Mach("adr", "accept", "ADR-0001", "--by", "Ana").Refused("adr-not-accepted")
	adrLHas(t, msg, "still lists 1 open point(s)")
	got = f.settle("--point", "1", "--answer", "3.9 to 3.12.", "--decision", "The code is Python 3.9 to 3.12 with the standard library only.")
	if got["open_left"] != float64(0) || got["decision_revised"] != true {
		t.Fatalf("%v", got)
	}
	answer(f.p.Mach("adr", "accept", "ADR-0001", "--by", "Ana"))
	adrLHas(t, f.p.Read(f.file), "status: accepted")
}

// Each refusal leaves the file as it was: an unknown ADR, a point that is not open, inside a supervised execution, and
// an ADR that is not proposed.
func TestSettleRefusalsChangeNothing(t *testing.T) {
	f := newSettle(t)
	before := f.p.Read(f.file)
	adrLHas(t, f.refused("adr-unknown", "ADR-0009", "--point", "1", "--answer", "x y"), "no such ADR")
	adrLHas(t, f.refused("adr-no-such-point", "ADR-0001", "--point", "5", "--answer", "x y"), "no open point 5")
	f.p.Env["MACH_EXECUTION_ID"] = "x0123456789ab"
	adrLHas(t, f.refused("person-only", "ADR-0001", "--point", "1", "--answer", "x y"), "an engineer's act")
	f.p.Env["MACH_EXECUTION_ID"] = ""
	if f.p.Read(f.file) != before {
		t.Fatal("a refused settle changed the file")
	}
	f.p.Write(f.file, strings.Replace(before, "status: proposed", "status: rejected", 1))
	adrLHas(t, f.refused("adr-not-proposed", "ADR-0001", "--point", "1", "--answer", "x y"), "not proposed")
}

// adr list and adr baseline report the open points; a second baseline drafts nothing again, and once every point is
// settled or left undecided the ADR is ready to accept.
func TestListAndBaselineReportTheOpenPointsAndASecondBaselineResumes(t *testing.T) {
	f := newSettle(t)
	listed := answer(f.p.Mach("adr", "list"))
	if open := listed["adrs"].([]any)[0].(map[string]any)["open_points"]; flat(open) != flat(stPoints) {
		t.Errorf("list %v", open)
	}
	left, _ := listed["open_points_left"].([]any)
	if len(left) != 1 || s(left[0].(map[string]any), "id") != "ADR-0001" || s(left[0].(map[string]any), "file") != f.file ||
		flat(left[0].(map[string]any)["open_points"]) != flat(stPoints) {
		t.Errorf("open points left %v", listed["open_points_left"])
	}
	before := f.p.Read(f.file)
	again := answer(f.p.Mach("adr", "baseline"))
	for _, row := range again["to_draft"].([]any) {
		if s(row.(map[string]any), "topic") == "language" {
			t.Error("language is to draft again")
		}
	}
	rows, _ := again["open_points_left"].([]any)
	if len(rows) != 1 {
		t.Fatalf("open points left %v", again["open_points_left"])
	}
	row := rows[0].(map[string]any)
	var texts []string
	for i, p := range row["open_points"].([]any) {
		if p.(map[string]any)["number"] != float64(i+1) {
			t.Errorf("numbered %v", p)
		}
		texts = append(texts, s(p.(map[string]any), "text"))
	}
	if s(row, "topic") != "language" || s(row, "id") != "ADR-0001" || s(row, "file") != f.file || !slices.Equal(texts, stPoints) {
		t.Errorf("row %v", row)
	}
	if flat(again["ready_to_accept"]) != `[]` || f.p.Read(f.file) != before {
		t.Errorf("ready %v, or the file was redrafted", again["ready_to_accept"])
	}
	f.settle("--point", "1", "--answer", "3.12 only.")
	f.settle("--point", "1", "--answer", "Left for later.", "--not-decided")
	again = answer(f.p.Mach("adr", "baseline"))
	if flat(again["open_points_left"]) != `[]` || flat(again["ready_to_accept"]) != `["ADR-0001"]` || flat(again["tickets_waiting"]) != `[]` {
		t.Errorf("%v %v %v", again["open_points_left"], again["ready_to_accept"], again["tickets_waiting"])
	}
	if open := adr.OpenPoints(f.p.Read(f.file)); len(open) != 0 {
		t.Errorf("still open: %v", open)
	}
}

// adr baseline names the tickets waiting for it.
func TestTheBaselineNamesTheTicketsWaitingForIt(t *testing.T) {
	t.Parallel()
	p := stOn(t, testkit.Fixture(t, "groomed"))
	p.Git("rm", "-q", "docs/adr/0000-test-project-baseline.md")
	p.Commit("No baseline")
	if got := answer(p.Mach("adr", "baseline")); flat(got["tickets_waiting"]) != `["LOCAL-001"]` {
		t.Errorf("tickets waiting %v", got["tickets_waiting"])
	}
}
