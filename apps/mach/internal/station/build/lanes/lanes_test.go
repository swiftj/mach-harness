package lanes

import (
	"encoding/json/v2"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"mach/internal/station/build/plan"
	"mach/internal/work"
)

// Written from tests/test_lanes.py: the rule (4.1 to 4.4), the plan's additions and what check-plan says of them.

func makePlan(tasks []string, touch ...[2]string) string {
	var rows []string
	for _, row := range touch {
		rows = append(rows, fmt.Sprintf("| `%s` | create | %s |", row[0], row[1]))
	}
	return "# Plan: SLICE-001: Sample\n\n- **App type:** library\n- **Risk tier:** Low\n- **Contracts:** None.\n- **ADRs:** None.\n\n" +
		"## Contracts\n\n- None.\n\n## Tasks\n\n" + strings.Join(tasks, "\n") + "\n\n## File touch map\n\n| File | Change | Tasks |\n|------|--------|-------|\n" +
		strings.Join(rows, "\n") + "\n\n## Engineering decisions\n\n- None.\n"
}

func lanesOf(text string) Plan {
	tasks, _ := plan.Parse(text)
	return Make(text, tasks)
}

func problemsOf(text string) []string {
	tasks, _ := plan.Parse(text)
	return Problems(text, tasks)
}

func groups(text string) [][]string {
	var out [][]string
	for _, l := range lanesOf(text).Lanes {
		out = append(out, l.Tasks)
	}
	return out
}

// joinedPairs is a plan's joins as the intent station's check-plan answer holds them: {tasks, why} (0.38.1).
func joinedPairs(p Plan) []work.JoinedTasks {
	out := []work.JoinedTasks{}
	for _, j := range p.JoinedBecause {
		out = append(out, work.JoinedTasks{Tasks: j.Tasks, Why: j.Why})
	}
	return out
}

func whys(p Plan) []string {
	var out []string
	for _, j := range p.JoinedBecause {
		out = append(out, j.Why)
	}
	return out
}

func same(t *testing.T, what string, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s: got %#v, want %#v", what, got, want)
	}
}

func g(lanes ...[]string) [][]string { return lanes }

func ids(s ...string) []string { return s }

var designPlan = makePlan([]string{
	"### Before the lanes",
	"- [ ] T01 [test] Invitation model — `tests/test_invitation_model.py` (INV-01)",
	"- [ ] T02 [impl] Invitation model — `app/models/invitation.py` (INV-01)",
	"",
	"### Lanes",
	"- [ ] T03 [test] Rules for who may invite, 16 cases — `tests/test_invite_rules.py` (FR-01, FR-02, FR-03)",
	"- [ ] T04 [impl] Who may invite — `app/invite/rules.py` (FR-01, FR-02, FR-03)",
	"- [ ] T05 [test] The invitation e-mail — `tests/test_invite_mail.py` (FR-05, AC-02)",
	"- [ ] T06 [impl] The invitation e-mail — `app/invite/mail.py`, `templates/invite.txt` (FR-05, AC-02, after T02)",
	"",
	"### After the lanes",
	"- [ ] T07 [test] Invite route — `tests/test_invite_route.py` (AC-01, AC-03)",
	"- [ ] T08 [impl] Invite route — `app/routes.py` (AC-01, AC-03)",
})

// The PLAN of tests/test_build.py and of tests/test_cell.py, and the intent station's plan template, as 0.38.1 has them.
const buildFixturePlan = "# Plan: SLICE-001: Invite a teammate by email\n\n- **App type:** library\n- **Risk tier:** Medium\n" +
	"- **Contracts:** None. This sample changes no boundary.\n- **ADRs:** None.\n\n## Contracts\n\n- None.\n\n## Tasks\n\n" +
	"- [ ] T01 [test] Table-driven test of rules R1 to R5 — `tests/test_invite.py` (FR-01, FR-02, FR-03, FR-04, FR-05, FR-07, INV-01, INV-02, INV-04)\n" +
	"- [ ] T02 [impl] Invitation service — `app/invite.py` (FR-01, FR-02)\n" +
	"- [ ] T03 [test] Scenarios (AC-01, AC-02, AC-03, FR-06, FR-08, FR-09, INV-03)\n" +
	"- [ ] T04 [impl] Failure handling (FR-06, FR-08)\n" +
	"- [ ] T05 [docs] Describe invitations in the README (FR-01)\n\n" +
	"## File touch map\n\n| File | Change | Tasks |\n|------|--------|-------|\n| `tests/test_invite.py` | create | T01 |\n" +
	"| `app/invite.py` | create | T02, T04 |\n| `tests/test_scenarios.py` | create | T03 |\n| `README.md` | modify | T05 |\n\n" +
	"## Engineering decisions\n\n- None.\n"

const cellFixturePlan = "# Plan: SLICE-001: Invite a teammate by email\n\n- **App type:** web\n- **Risk tier:** High\n" +
	"- **Contracts:** `proto/openapi/members.yaml`\n- **ADRs:** None.\n\n## Contracts\n\n" +
	"- `proto/openapi/members.yaml`: new. Invitation requests and refusals (FR-03, FR-04, FR-05, FR-07)\n\n## Tasks\n\n" +
	"- [ ] T01 [test] Table-driven test of rules R1 to R5, 16 cases — `tests/invite.test.ts` (FR-01, FR-02, FR-03, FR-04, FR-05, FR-07, INV-01, INV-02, INV-04)\n" +
	"- [ ] T02 [impl] Invitation service — `src/invite.ts` (FR-01, FR-02)\n" +
	"- [ ] T03 [test] Scenarios — `tests/invite.scenarios.test.ts` (AC-01, AC-02, AC-03, FR-06, FR-08, FR-09, INV-03)\n" +
	"- [ ] T04 [impl] Expiry and failure handling — `src/invite.ts` (FR-06, FR-08)\n\n" +
	"## File touch map\n\n| File | Change | Tasks |\n|------|--------|-------|\n| `src/invite.ts` | create | T02, T04 |\n\n" +
	"## Engineering decisions\n\n- None.\n"

const templatePlan = "# Plan: <SLICE-NNN: slice title>\n\n- **App type:** <web | cli>\n\n## Contracts\n\n" +
	"<!-- One bullet per contract file. -->\n- `<path>`: <new | changed>. <Boundary it defines> (<FR-NN, INV-NN>)\n\n## Tasks\n\n" +
	"<!-- An ordered checklist. Split the list with the\n     sub-headings \"### Before the lanes\", \"### Lanes\" and \"### After the\n     lanes\" (the wiring that joins them). -->\n" +
	"- [ ] T01 [test] <What the failing test proves> — `<test file>` (<FR-NN, INV-NN, AC-NN>)\n" +
	"- [ ] T02 [impl] <The smallest change that makes T01 pass> — `<file>` (<FR-NN>)\n\n" +
	"## File touch map\n\n<!-- Every file the plan creates or changes. -->\n| File | Change | Tasks |\n|------|--------|-------|\n" +
	"| `<path>` | <create or modify> | <T01, T02> |\n\n## Dependencies\n\n- <T02>: `<name@1.2.3>`\n"

func TestBothReadersFindTheSameTasks(t *testing.T) {
	for _, text := range []string{buildFixturePlan, cellFixturePlan, designPlan, templatePlan} {
		tasks, _ := plan.Parse(text)
		walked, _ := TaskWalk(text)
		var a, b, c []string
		for _, x := range tasks {
			a = append(a, x.ID)
		}
		for _, x := range walked {
			b = append(b, x.ID)
		}
		for _, x := range Annotate(text, tasks) {
			c = append(c, x.ID)
		}
		same(t, "walked", b, a)
		same(t, "annotated", c, a)
	}
}

func TestTheAdditionsChangeNothingParseReads(t *testing.T) {
	plain := strings.ReplaceAll(designPlan, ", after T02", "")
	var kept []string
	for _, line := range strings.Split(plain, "\n") {
		if !strings.HasPrefix(line, "### ") {
			kept = append(kept, line)
		}
	}
	read := func(text string) ([]plan.Task, plan.Touch) {
		tasks, touch := plan.Parse(text)
		for i := range tasks {
			tasks[i].Text = ""
		}
		return tasks, touch
	}
	a, at := read(designPlan)
	b, bt := read(strings.Join(kept, "\n"))
	same(t, "tasks", a, b)
	same(t, "touch", at, bt)
}

func TestAnnotateDoesNotChangeItsInput(t *testing.T) {
	tasks, _ := plan.Parse(designPlan)
	before, _ := json.Marshal(tasks)
	Annotate(designPlan, tasks)
	after, _ := json.Marshal(tasks)
	same(t, "tasks", string(after), string(before))
}

func TestRule(t *testing.T) {
	t.Run("independent tasks are lanes of their own", func(t *testing.T) {
		text := makePlan([]string{"- [ ] T01 [docs] Readme — `README.md`", "- [ ] T02 [docs] Guide — `docs/guide.md`"})
		same(t, "lanes", groups(text), g(ids("T01"), ids("T02")))
		same(t, "joined", lanesOf(text).JoinedBecause, []Joined{})
	})
	t.Run("rule 1: a file on both task lines", func(t *testing.T) {
		text := makePlan([]string{"- [ ] T01 [impl] One — `app/a.py`", "- [ ] T02 [impl] Two — `app/b.py`, `app/a.py`"})
		same(t, "lanes", groups(text), g(ids("T01", "T02")))
		same(t, "joined", lanesOf(text).JoinedBecause, []Joined{{Tasks: ids("T01", "T02"), Why: "T01 and T02 share app/a.py"}})
	})
	t.Run("rule 1: a file from the touch map", func(t *testing.T) {
		text := makePlan([]string{"- [ ] T01 [impl] One — `app/a.py`", "- [ ] T02 [impl] Two — `app/b.py`"}, [2]string{"app/shared.py", "T01, T02"})
		same(t, "lanes", groups(text), g(ids("T01", "T02")))
		if !strings.Contains(whys(lanesOf(text))[0], "app/shared.py") {
			t.Error(whys(lanesOf(text)))
		}
	})
	t.Run("rule 2: a test and its code share an FR", func(t *testing.T) {
		text := makePlan([]string{"- [ ] T01 [test] Rule — `tests/test_a.py` (FR-01)", "- [ ] T02 [impl] Rule — `app/a.py` (FR-01)"})
		same(t, "lanes", groups(text), g(ids("T01", "T02")))
		same(t, "why", whys(lanesOf(text)), ids("T01 [test] and T02 [impl] both name FR-01"))
	})
	t.Run("rule 2: an AC", func(t *testing.T) {
		text := makePlan([]string{"- [ ] T01 [test] Scenario — `tests/test_a.py` (AC-03)", "- [ ] T02 [impl] Scenario — `app/a.py` (AC-03)"})
		same(t, "lanes", groups(text), g(ids("T01", "T02")))
	})
	t.Run("rule 2: an invariant alone joins nothing", func(t *testing.T) {
		text := makePlan([]string{"- [ ] T01 [test] Keeps — `tests/test_a.py` (INV-01)", "- [ ] T02 [impl] Keeps — `app/a.py` (INV-01)"})
		same(t, "lanes", groups(text), g(ids("T01"), ids("T02")))
	})
	t.Run("rule 2: only a test and an impl", func(t *testing.T) {
		for _, kinds := range [][2]string{{"test", "test"}, {"impl", "impl"}, {"docs", "impl"}, {"test", "contract"}, {"refactor", "test"}} {
			text := makePlan([]string{fmt.Sprintf("- [ ] T01 [%s] One — `a/one.py` (FR-01)", kinds[0]), fmt.Sprintf("- [ ] T02 [%s] Two — `a/two.py` (FR-01)", kinds[1])})
			same(t, fmt.Sprint(kinds), groups(text), g(ids("T01"), ids("T02")))
		}
	})
	t.Run("rule 2: the impl may come first", func(t *testing.T) {
		text := makePlan([]string{"- [ ] T01 [impl] Code — `app/a.py` (FR-02)", "- [ ] T02 [test] Its test — `tests/test_a.py` (FR-02)"})
		same(t, "lanes", groups(text), g(ids("T01", "T02")))
	})
	t.Run("rule 3: after joins two tasks", func(t *testing.T) {
		text := makePlan([]string{"- [ ] T01 [impl] Module — `app/a.py`", "- [ ] T02 [impl] Uses it — `app/b.py` (after T01)"})
		same(t, "lanes", groups(text), g(ids("T01", "T02")))
		same(t, "why", whys(lanesOf(text)), ids("T02 is after T01"))
	})
	t.Run("rule 3: after a task before the lanes changes nothing", func(t *testing.T) {
		result := lanesOf(designPlan)
		same(t, "lanes", groups(designPlan), g(ids("T03", "T04"), ids("T05", "T06")))
		for _, w := range whys(result) {
			if strings.Contains(w, "after") {
				t.Error(w)
			}
		}
	})
	t.Run("rule 4: a task with no file makes one lane", func(t *testing.T) {
		text := makePlan([]string{"- [ ] T01 [docs] Readme — `README.md`", "- [ ] T02 [docs] Explain it somewhere (FR-01)", "- [ ] T03 [docs] Guide — `docs/guide.md`"})
		result := lanesOf(text)
		same(t, "lanes", groups(text), g(ids("T01", "T02", "T03")))
		same(t, "single", *result.SingleReason, "T02 names no file, so it cannot be placed and the lanes part is one lane.")
		for _, j := range result.JoinedBecause {
			same(t, "why", j.Why, "T02 names no file")
		}
		same(t, "pairs", result.JoinedBecause[0].Tasks, ids("T01", "T02"))
	})
	t.Run("rule 4 counts only the lanes part", func(t *testing.T) {
		text := makePlan([]string{"### Before the lanes", "- [ ] T01 [contract] Wiring, no file", "### Lanes", "- [ ] T02 [docs] Readme — `README.md`", "- [ ] T03 [docs] Guide — `docs/guide.md`"})
		same(t, "lanes", groups(text), g(ids("T02"), ids("T03")))
		if lanesOf(text).SingleReason != nil {
			t.Error("a single reason")
		}
	})
	t.Run("lanes are numbered by their first task and keep plan order", func(t *testing.T) {
		text := makePlan([]string{"- [ ] T01 [test] A — `tests/test_a.py` (FR-01)", "- [ ] T02 [test] B — `tests/test_b.py` (FR-02)",
			"- [ ] T03 [impl] A — `app/a.py` (FR-01)", "- [ ] T04 [impl] B — `app/b.py` (FR-02)", "- [ ] T05 [docs] C — `docs/c.md`"})
		result := lanesOf(text)
		var got []string
		for _, l := range result.Lanes {
			got = append(got, l.Lane+":"+strings.Join(l.Tasks, ","))
		}
		same(t, "lanes", got, ids("L1:T01,T03", "L2:T02,T04", "L3:T05"))
		same(t, "files", result.Lanes[0].Files, ids("app/a.py", "tests/test_a.py"))
	})
	t.Run("joins are transitive", func(t *testing.T) {
		text := makePlan([]string{"- [ ] T01 [impl] A — `app/a.py`", "- [ ] T02 [impl] B — `app/b.py`", "- [ ] T03 [impl] AB — `app/a.py`, `app/b.py`"})
		same(t, "lanes", groups(text), g(ids("T01", "T02", "T03")))
		same(t, "joins", len(lanesOf(text).JoinedBecause), 2)
	})
	t.Run("pairs with no headings and no shared file give one lane each", func(t *testing.T) {
		var lines []string
		var want [][]string
		for n := 1; n <= 5; n++ {
			lines = append(lines, fmt.Sprintf("- [ ] T%02d [test] Part %d — `tests/test_p%d.py` (FR-%02d)", 2*n-1, n, n, n),
				fmt.Sprintf("- [ ] T%02d [impl] Part %d — `app/p%d.py` (FR-%02d)", 2*n, n, n, n))
			want = append(want, ids(fmt.Sprintf("T%02d", 2*n-1), fmt.Sprintf("T%02d", 2*n)))
		}
		same(t, "lanes", groups(makePlan(lines)), want)
	})
}

func TestSharedFile(t *testing.T) {
	t.Run("every kind joins its tasks", func(t *testing.T) {
		for _, name := range []string{"tests/helpers.py", "app/routes.py", "app/registry.py", "migrations/index.txt", "package-lock.json"} {
			text := makePlan([]string{"- [ ] T01 [impl] A — `app/a.py`", "- [ ] T02 [impl] B — `app/b.py`", "- [ ] T03 [impl] C — `app/c.py`"}, [2]string{name, "T01, T03"})
			same(t, name, groups(text), g(ids("T01", "T03"), ids("T02")))
			same(t, name+" ties", lanesOf(text).Ties, []Tie{{File: name, Tasks: ids("T01", "T03")}})
		}
	})
	t.Run("the shared file planned before the lanes frees them", func(t *testing.T) {
		shared := makePlan([]string{"- [ ] T01 [impl] Registry — `app/registry.py`", "- [ ] T02 [impl] A — `app/a.py`, `app/registry.py`",
			"- [ ] T03 [impl] B — `app/b.py`, `app/registry.py`"})
		same(t, "shared", groups(shared), g(ids("T01", "T02", "T03")))
		planned := makePlan([]string{"### Before the lanes", "- [ ] T01 [impl] Registry entries for A and B — `app/registry.py`",
			"### Lanes", "- [ ] T02 [impl] A — `app/a.py`", "- [ ] T03 [impl] B — `app/b.py`"})
		same(t, "planned", groups(planned), g(ids("T02"), ids("T03")))
	})
	t.Run("ties are most shared first then by name", func(t *testing.T) {
		text := makePlan([]string{"- [ ] T01 [impl] A — `z.py`, `b.py`", "- [ ] T02 [impl] B — `z.py`, `b.py`, `a.py`", "- [ ] T03 [impl] C — `z.py`, `a.py`"})
		var files []string
		for _, tie := range lanesOf(text).Ties {
			files = append(files, tie.File)
		}
		same(t, "ties", files, ids("z.py", "a.py", "b.py"))
	})
}

func TestGrammar(t *testing.T) {
	t.Run("no sub-headings is all lanes", func(t *testing.T) {
		r := lanesOf(buildFixturePlan)
		same(t, "before/after", [][]string{r.Before, r.After}, [][]string{{}, {}})
	})
	t.Run("the three parts", func(t *testing.T) {
		r := lanesOf(designPlan)
		same(t, "before", r.Before, ids("T01", "T02"))
		same(t, "after", r.After, ids("T07", "T08"))
		tasks, _ := plan.Parse(designPlan)
		by := map[string]Annotated{}
		for _, a := range Annotate(designPlan, tasks) {
			by[a.ID] = a
		}
		same(t, "T06 after", by["T06"].After, ids("T02"))
		same(t, "parts", []string{by["T01"].Part, by["T03"].Part, by["T08"].Part}, ids("before", "lanes", "after"))
		same(t, "problems", problemsOf(designPlan), []string{})
	})
	t.Run("only some parts", func(t *testing.T) {
		text := makePlan([]string{"### Lanes", "- [ ] T01 [docs] A — `a.md`", "- [ ] T02 [docs] B — `b.md`", "### After the lanes", "- [ ] T03 [docs] C — `c.md`"})
		r := lanesOf(text)
		same(t, "before", r.Before, []string{})
		same(t, "lanes", groups(text), g(ids("T01"), ids("T02")))
		same(t, "after", r.After, ids("T03"))
		same(t, "problems", problemsOf(text), []string{})
	})
	t.Run("headings ignore case and spacing", func(t *testing.T) {
		text := makePlan([]string{"###   before THE lanes", "- [ ] T01 [docs] A — `a.md`", "### lanes", "- [ ] T02 [docs] B — `b.md`"})
		same(t, "before", lanesOf(text).Before, ids("T01"))
		same(t, "problems", problemsOf(text), []string{})
	})
	t.Run("after forms", func(t *testing.T) {
		text := makePlan([]string{"- [ ] T01 [impl] A — `a.py`", "- [ ] T02 [impl] B — `b.py`",
			"- [ ] T03 [impl] C — `c.py` (FR-01, After T01, after T02, after T01)", "- [ ] T04 [impl] Runs after T01 in prose only — `d.py` (FR-02)"})
		tasks, _ := plan.Parse(text)
		got := map[string][]string{}
		for _, a := range Annotate(text, tasks) {
			got[a.ID] = a.After
		}
		same(t, "after", got, map[string][]string{"T01": {}, "T02": {}, "T03": {"T01", "T02"}, "T04": {}})
		same(t, "lanes", groups(text), g(ids("T01", "T02", "T03"), ids("T04")))
	})
	t.Run("after errors", func(t *testing.T) {
		cases := map[string]struct {
			lines []string
			words string
		}{
			"unknown":         {[]string{"- [ ] T01 [impl] A — `a.py` (after T09)"}, "the plan has no task T09"},
			"itself":          {[]string{"- [ ] T01 [impl] A — `a.py` (after T01)"}, "names itself"},
			"later":           {[]string{"- [ ] T01 [impl] A — `a.py` (after T02)", "- [ ] T02 [impl] B — `b.py`"}, "comes later in the plan"},
			"after the lanes": {[]string{"### Lanes", "- [ ] T01 [impl] A — `a.py`", "### After the lanes", "- [ ] T02 [impl] B — `b.py`", "- [ ] T03 [impl] C — `c.py` (after T02)"}, "which is after the lanes"},
		}
		for name, c := range cases {
			found := problemsOf(makePlan(c.lines))
			if len(found) != 1 || !strings.Contains(found[0], c.words) {
				t.Errorf("%s: %v", name, found)
			}
		}
	})
	t.Run("after the lanes may name a lanes task", func(t *testing.T) {
		text := makePlan([]string{"### Lanes", "- [ ] T01 [impl] A — `a.py`", "### After the lanes", "- [ ] T02 [impl] B — `b.py` (after T01)"})
		same(t, "problems", problemsOf(text), []string{})
	})
	t.Run("heading errors", func(t *testing.T) {
		cases := map[string]struct {
			lines []string
			words string
		}{
			"unknown":      {[]string{"### Lanes", "### Later", "- [ ] T01 [docs] A — `a.md`"}, "'### Later'"},
			"repeated":     {[]string{"### Lanes", "- [ ] T01 [docs] A — `a.md`", "### Lanes", "- [ ] T02 [docs] B — `b.md`"}, "more than once"},
			"out of order": {[]string{"### Lanes", "- [ ] T01 [docs] A — `a.md`", "### Before the lanes", "- [ ] T02 [docs] B — `b.md`"}, "comes after '### Lanes'"},
			"loose task":   {[]string{"- [ ] T01 [docs] A — `a.md`", "### Lanes", "- [ ] T02 [docs] B — `b.md`"}, "before the first sub-heading"},
		}
		for name, c := range cases {
			found := problemsOf(makePlan(c.lines))
			if !slices.ContainsFunc(found, func(s string) bool { return strings.Contains(s, c.words) }) {
				t.Errorf("%s: %v", name, found)
			}
		}
	})
	t.Run("other sub-headings alone are a plan written the old way", func(t *testing.T) {
		text := makePlan([]string{"### Backend", "- [ ] T01 [docs] A — `a.md`", "### Frontend", "- [ ] T02 [docs] B — `b.md`"})
		if UsesAdditions(text) {
			t.Error("uses additions")
		}
		same(t, "problems", problemsOf(text), []string{})
		same(t, "before/after", [][]string{lanesOf(text).Before, lanesOf(text).After}, [][]string{{}, {}})
	})
	t.Run("a fenced block hides headings but never tasks", func(t *testing.T) {
		text := makePlan([]string{"### Lanes", "- [ ] T01 [docs] A — `a.md`", "```markdown", "### After the lanes", "- [ ] T02 [docs] B — `b.md`", "```", "- [ ] T03 [docs] C — `c.md`"})
		tasks, _ := plan.Parse(text)
		var parts []string
		for _, a := range Annotate(text, tasks) {
			parts = append(parts, a.Part)
		}
		same(t, "tasks", len(tasks), 3)
		same(t, "parts", parts, ids("lanes", "lanes", "lanes"))
		same(t, "after", lanesOf(text).After, []string{})
		same(t, "problems", problemsOf(text), []string{})
		if UsesAdditions(makePlan([]string{"~~~", "### Lanes", "~~~", "- [ ] T01 [docs] A — `a.md`"})) {
			t.Error("a heading in a fence counts")
		}
	})
	t.Run("a task above the first heading counts as before", func(t *testing.T) {
		same(t, "before", lanesOf(makePlan([]string{"- [ ] T01 [docs] A — `a.md`", "### Lanes", "- [ ] T02 [docs] B — `b.md`"})).Before, ids("T01"))
	})
	t.Run("before the lanes must end green", func(t *testing.T) {
		found := problemsOf(makePlan([]string{"### Before the lanes", "- [ ] T01 [test] Model — `tests/test_m.py` (FR-01, AC-01, INV-01)",
			"- [ ] T02 [impl] Model — `app/m.py` (FR-01)", "### Lanes", "- [ ] T03 [impl] Scenario — `app/s.py` (AC-01)"}))
		if len(found) != 1 || !strings.Contains(found[0], "test AC-01 but no [impl] task before the lanes names it") {
			t.Error(found)
		}
	})
	t.Run("each lane must be able to go green", func(t *testing.T) {
		found := problemsOf(makePlan([]string{"- [ ] T01 [test] Rule — `tests/test_a.py` (FR-01)", "- [ ] T02 [impl] Helper — `app/a.py` (FR-02)",
			"- [ ] T03 [impl] Rule — `app/a.py` (FR-01)"}))
		if len(found) != 1 || !strings.HasPrefix(found[0], "In lane L1: T03 [impl] implements FR-01") {
			t.Error(found)
		}
	})
	t.Run("one lane is never a problem", func(t *testing.T) {
		same(t, "cell", problemsOf(cellFixturePlan), []string{})
		same(t, "no file", problemsOf(makePlan([]string{"- [ ] T01 [docs] No file", "- [ ] T02 [docs] B — `b.md`"})), []string{})
	})
	t.Run("a plan without the additions has no problems", func(t *testing.T) {
		same(t, "build", problemsOf(buildFixturePlan), []string{})
	})
}

func TestFixturePlans(t *testing.T) {
	r := lanesOf(buildFixturePlan)
	same(t, "build lanes", groups(buildFixturePlan), g(ids("T01", "T02", "T03", "T04"), ids("T05")))
	same(t, "build why", whys(r), ids("T01 [test] and T02 [impl] both name FR-01", "T02 and T04 share app/invite.py", "T03 [test] and T04 [impl] both name FR-06"))
	r = lanesOf(cellFixturePlan)
	same(t, "cell lanes", groups(cellFixturePlan), g(ids("T01", "T02", "T03", "T04")))
	if r.SingleReason != nil {
		t.Error("cell: a single reason")
	}
	same(t, "cell ties", r.Ties, []Tie{{File: "src/invite.ts", Tasks: ids("T02", "T04")}})
	r = lanesOf(templatePlan)
	same(t, "template lanes", groups(templatePlan), g(ids("T01", "T02")))
	if r.SingleReason == nil || !strings.Contains(*r.SingleReason, "T01, T02 name no file") {
		t.Error(r.SingleReason)
	}
}

func TestDeterminism(t *testing.T) {
	for _, text := range []string{designPlan, buildFixturePlan, cellFixturePlan} {
		first, _ := json.Marshal(lanesOf(text))
		for range 5 {
			again, _ := json.Marshal(lanesOf(text))
			same(t, "again", string(again), string(first))
		}
	}
	lines := []string{"- [ ] T01 [impl] A — `a.py`", "- [ ] T02 [impl] B — `b.py`", "- [ ] T03 [impl] C — `c.py`", "- [ ] T04 [impl] D — `d.py`"}
	rows := [][2]string{{"x.py", "T01, T03"}, {"y.py", "T02, T04"}, {"w.py", "T03, T04"}}
	one := lanesOf(makePlan(lines, rows...))
	two := lanesOf(makePlan(lines, rows[2], rows[1], rows[0]))
	same(t, "row order", one.Lanes, two.Lanes)
	same(t, "lanes", one.Lanes[0].Tasks, ids("T01", "T02", "T03", "T04"))
}

func TestForIntentGivesWorkItsLanePlan(t *testing.T) {
	tasks, touch := plan.Parse(designPlan)
	var given []work.PlanTask
	for _, x := range tasks {
		given = append(given, work.PlanTask{ID: x.ID, Kind: x.Kind, IDs: x.IDs, Files: x.Files})
	}
	got, err := ForIntent(designPlan, given, touch)
	if err != nil {
		t.Fatal(err)
	}
	same(t, "plan", *got, work.LanePlan{Before: ids("T01", "T02"), After: ids("T07", "T08"),
		Lanes:         []work.LaneTask{{Lane: "L1", Tasks: ids("T03", "T04")}, {Lane: "L2", Tasks: ids("T05", "T06")}},
		JoinedBecause: joinedPairs(lanesOf(designPlan))})
	var _ func(string, []work.PlanTask, map[string][]string) (*work.LanePlan, error) = ForIntent
}
