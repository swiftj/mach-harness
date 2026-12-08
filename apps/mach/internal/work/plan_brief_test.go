package work

import (
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"mach/internal/cli"
	"mach/internal/station/build/plan"
	"mach/internal/testkit"
)

// planNeeds are the stand-ins with the build station's real plan reader, so a skeleton is read exactly as the build
// reads it, and a test command and layout for the plan brief.
func planNeeds() Needs {
	n := standIns()
	n.ParsePlan = func(_ context.Context, _, text string) ([]PlanTask, map[string][]string, error) {
		tasks, touch := plan.Parse(text)
		var out []PlanTask
		for _, t := range tasks {
			out = append(out, PlanTask{ID: t.ID, Kind: t.Kind, IDs: t.IDs, Files: t.Files})
		}
		return out, touch, nil
	}
	n.Tests = func(_ context.Context, _ *Ticket, _ *Cell, files []string) TestFacts {
		found := map[string]string{}
		for _, f := range files {
			if strings.HasPrefix(path.Base(f), "test_") && strings.HasSuffix(f, ".py") {
				found[f] = "python"
			}
		}
		return TestFacts{Command: "python3 -m unittest", Source: "the readiness audit", Files: found}
	}
	return n
}

// groomedFor is the groomed fixture (LOCAL-001, spec-ready) run with planNeeds; spec, when given, replaces its spec.json
// and cell changes its cell.json.
func groomedFor(t *testing.T, spec map[string]any, cell func(c *Cell)) (*testkit.Project, *Ticket) {
	t.Helper()
	p := testkit.Fixture(t, "groomed")
	p.Root = &cli.Command{Name: "mach", Sub: Commands(planNeeds())}
	tk := ticket(t, p, "LOCAL-001")
	if spec != nil {
		p.Record(".factory/worktrees/LOCAL-001/spec.json", spec)
	}
	if cell != nil {
		if _, err := tk.Update(func(c *Cell) error { cell(c); return nil }); err != nil {
			t.Fatal(err)
		}
	}
	return p, tk
}

// planProblems is check-plan's problems, one each.
func planProblems(t *testing.T, p *testkit.Project) []string {
	t.Helper()
	msg, _ := p.Mach("intent", "check-plan", "LOCAL-001").Refused("plan-invalid")
	var out []string
	for _, line := range strings.Split(msg, "\n") {
		if strings.HasPrefix(line, "plan.md: ") {
			out = append(out, strings.TrimPrefix(line, "plan.md: "))
		}
	}
	return out
}

var taskFillRE = regexp.MustCompile(`^- \[ \] (T\d+) \[(\w+)\]`)

// filled is a skeleton with each fill mark replaced as an engineer might: a test file per [test] task and a module per
// [impl] task, the touch map listing every file once, and None. where nothing applies. Nothing else is changed.
func filled(text string) string {
	var lines, touch []string
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(line, "### ") {
			continue // the parts need the build station's lane planner, which these tests' stand-ins do not carry
		}
		if m := taskFillRE.FindStringSubmatch(line); m != nil {
			name := strings.ToLower(m[1])
			test, module := "tests/test_"+name+".py", "app/"+name+".py"
			line = strings.Replace(line, fillTestFile, "`"+test+"`", 1)
			line = strings.Replace(line, fillChange, "the code it needs", 1)
			line = strings.Replace(line, fillFiles, "`"+module+"`", 1)
			file := test
			if m[2] == "impl" || m[2] == "contract" {
				file = module
			}
			touch = append(touch, fmt.Sprintf("| `%s` | create | %s |", file, m[1]))
		}
		switch {
		case strings.Contains(line, fillTouch):
			lines = append(lines, touch...)
			continue
		case strings.Contains(line, fillContractsLine):
			line = strings.Replace(line, fillContractsLine, "None. This slice changes no boundary.", 1)
		}
		for _, mark := range []string{fillContracts, fillDependencies, fillDecisions} {
			line = strings.Replace(line, mark, "None.", 1)
		}
		line = strings.Replace(line, fillInterfaces, "`app/t.py`\n\n```\ndef invite(email): ...\n```", 1)
		line = strings.Replace(line, fillAppType, "library", 1)
		line = strings.Replace(line, fillRisk, "Medium", 1)
		line = strings.Replace(line, fillTestCommand, "`python3 -m unittest`", 1)
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

// sized is a spec.json of a given size: frs requirements and acs scenarios, a matrix of one rule per requirement
// (cases each), invariants covered by the matrix's first rule, each scenario covering one requirement, and effects.
func sized(frs, invs, acs, cases int, effects []map[string]any) map[string]any {
	id := func(kind string, n int) string { return fmt.Sprintf("%s-%02d", kind, n) }
	var fr, inv, sc, rules, all []map[string]any
	for i := 1; i <= frs; i++ {
		fr = append(fr, map[string]any{"id": id("FR", i), "pattern": "ubiquitous", "text": fmt.Sprintf("The system SHALL do thing %d.", i)})
	}
	for i := 1; i <= invs; i++ {
		inv = append(inv, map[string]any{"id": id("INV", i), "text": fmt.Sprintf("Thing %d MUST hold.", i)})
	}
	for i := 1; i <= frs && cases > 0; i++ {
		covers := []string{id("FR", i)}
		if i == 1 {
			for j := 1; j <= invs; j++ {
				covers = append(covers, id("INV", j))
			}
		}
		rule := fmt.Sprintf("R%d", i)
		rules = append(rules, map[string]any{"id": rule, "covers": covers, "expected_outcome": "Done", "side_effects": "None"})
		for k := 1; k <= cases; k++ {
			all = append(all, map[string]any{"id": fmt.Sprintf("%s-%d", rule, k), "rule": rule, "covers": covers})
		}
	}
	for i := 1; i <= acs; i++ {
		covers := []string{}
		if frs > 0 {
			covers = append(covers, id("FR", (i-1)%frs+1))
		}
		sc = append(sc, map[string]any{"id": id("AC", i), "title": fmt.Sprintf("Journey (%d) — with `odd` <words>", i), "covers": covers})
	}
	spec := map[string]any{"ticket_id": "LOCAL-001", "slice_id": "SLICE-001", "title": "Invite a teammate by email", "invariants": orEmpty(inv),
		"functional_requirements": orEmpty(fr), "scenarios": orEmpty(sc), "effects": orEmpty(effects), "open_questions": []any{}}
	if len(rules) > 0 {
		spec["decision_matrix"] = map[string]any{"rules": rules, "cases": all, "complete": true}
	}
	return spec
}

// The skeleton from each spec: untouched, check-plan names only its fill marks, one problem for each; filled in as an
// engineer would, with no task changed, it passes. So every mechanical check (the header, the sections, test first,
// every ID given to a [test] task and none unknown, no [impl] task stranded, the ADRs, the dependencies, the lanes)
// passes on the skeleton by construction.
func TestTheSkeletonPassesEveryMechanicalCheck(t *testing.T) {
	t.Parallel()
	changed := []map[string]any{{"line": 40, "shipped_rule": "SLICE-000/FR-02", "slice_id": "SLICE-000", "rule_id": "FR-02", "effect": "changed",
		"in_slice": "FR-01", "note": ""}}
	for _, c := range []struct {
		name  string
		spec  map[string]any
		cell  func(*Cell)
		tasks int
	}{
		{"groomed", nil, nil, 9},
		{"one requirement, one scenario", sized(1, 0, 1, 2, nil), nil, 5},
		{"a dozen of each", sized(12, 12, 12, 3, nil), nil, 27},
		{"no matrix", sized(3, 1, 2, 0, nil), nil, 7},
		{"changes a shipped rule", sized(2, 1, 2, 2, changed), nil, 7},
		{"High risk", sized(2, 1, 2, 2, nil), func(c *Cell) { c.Risk = Str("High") }, 7},
		{"no tier yet", sized(2, 1, 1, 1, nil), func(c *Cell) { c.Risk = nil }, 5},
		{"a small change", sized(1, 0, 1, 2, nil), func(c *Cell) { c.Kind, c.Small, c.Risk = KindSmall, &Small{From: "engineer"}, Str("Low") }, 5},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			p, tk := groomedFor(t, c.spec, c.cell)
			var made struct {
				Skeleton struct {
					Written bool `json:"written"`
					Tasks   int  `json:"tasks"`
				} `json:"skeleton"`
				Engineer struct {
					AgentType string `json:"agent_type"`
					Effort    string `json:"effort"`
				} `json:"engineer"`
			}
			p.Mach("intent", "plan-brief", "LOCAL-001").OK().Into(&made)
			if !made.Skeleton.Written || made.Skeleton.Tasks != c.tasks {
				t.Fatalf("%+v", made)
			}
			text := p.Read(".factory/worktrees/LOCAL-001/plan.md")
			if strings.Contains(text, "### Lanes") {
				// The parts need the build station's lane planner, which these tests' stand-ins do not carry: the
				// mechanical checks are made on the same skeleton without its part headings.
				var kept []string
				for _, line := range strings.Split(text, "\n") {
					if !strings.HasPrefix(line, "### ") {
						kept = append(kept, line)
					}
				}
				text = strings.Join(kept, "\n")
				if err := os.WriteFile(tk.Path("plan.md"), []byte(text), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			marks := fillRE.FindAllString(text, -1)
			problems := planProblems(t, p)
			if len(problems) != len(marks) {
				t.Fatalf("%d marks, %d problems:\n%s\n%s", len(marks), len(problems), strings.Join(problems, "\n"), text)
			}
			for _, pr := range problems {
				if !strings.Contains(pr, "fill in what the plan skeleton left for you: <fill: ") {
					t.Errorf("not about a fill mark: %s", pr)
				}
			}
			if err := os.WriteFile(tk.Path("plan.md"), []byte(filled(text)), 0o644); err != nil {
				t.Fatal(err)
			}
			done := answerOf(p.Mach("intent", "check-plan", "LOCAL-001", "--no-commit"))
			if done["status"] != "PLANNED" || done["tasks"] != float64(c.tasks) {
				t.Fatalf("%v\n%s", done, filled(text))
			}
			wantAgent, wantEffort := "mach-contract-engineer-medium", "medium"
			if c.name == "High risk" {
				wantAgent, wantEffort = "mach-contract-engineer", "high"
			}
			if made.Engineer.AgentType != wantAgent || made.Engineer.Effort != wantEffort {
				t.Errorf("%+v", made.Engineer)
			}
		})
	}
}

// The groomed fixture's skeleton, task by task: the matrix's test names every case and the IDs its rules cover; each
// scenario has its own test; each [impl] stub follows the tests it satisfies and names only the FRs and ACs no earlier
// stub named; the header carries what MACH knows.
func TestTheGroomedSkeleton(t *testing.T) {
	t.Parallel()
	p, _ := groomedFor(t, nil, nil)
	p.Mach("intent", "plan-brief", "LOCAL-001").OK()
	text := p.Read(".factory/worktrees/LOCAL-001/plan.md")
	for _, want := range []string{
		"# Plan: SLICE-001: Invite a teammate by email",
		"- **Risk tier:** Medium",
		"- **App type:** " + fillAppType,
		"Test command: `python3 -m unittest`",
		"16 cases: R1-1 to R1-8; R2-1 to R2-4; R3-1, R3-2; R4-1; R5-1",
		"— " + fillTestFile + " (FR-01, FR-02, FR-03, FR-04, FR-05, FR-07, INV-01, INV-02, INV-04)",
		// Tests first (0.50.6): the stubs, every test, then the code.
		"## Interfaces",
		"- [ ] T01 [contract] Create the files and the empty signatures the Interfaces section names",
		"- [ ] T02 [test] The decision matrix:",
		"- [ ] T03 [test] Scenario AC-01, Admin invites a teammate:",
		"(AC-01, FR-01, FR-02, FR-09)",
		"- [ ] T06 [impl] Make the decision matrix's rules pass: " + fillChange + " — " + fillFiles + " (FR-01, FR-02, FR-03, FR-04, FR-05, FR-07)",
		"- [ ] T07 [impl] Make scenario AC-01 pass: " + fillChange + " — " + fillFiles + " (AC-01, FR-09)",
		"- [ ] T08 [impl] Make scenario AC-02 pass: " + fillChange + " — " + fillFiles + " (AC-02)",
		"- [ ] T09 [impl] Make scenario AC-03 pass: " + fillChange + " — " + fillFiles + " (AC-03, FR-06, FR-08)",
		"- **ADRs:** ADR-0000",
		"Lanes: worth a look. The skeleton has 9 tasks",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the skeleton does not say %q:\n%s", want, text)
		}
	}
}

// Lanes are said to be unwanted when build.max_lanes is 1 or the skeleton has fewer tasks than intent.lanes_from_tasks,
// and check-plan accepts the plan without a lanes part, as it always has.
func TestLanesOnlyWhenTheyCanMatter(t *testing.T) {
	t.Parallel()
	if a := LanesAdvice(1, 20, 6); a.Wanted || !strings.Contains(a.Why, "build.max_lanes is 1") {
		t.Error(a)
	}
	if a := LanesAdvice(3, 5, 6); a.Wanted || !strings.Contains(a.Why, "fewer than intent.lanes_from_tasks (6)") {
		t.Error(a)
	}
	if a := LanesAdvice(3, 6, 6); !a.Wanted {
		t.Error(a)
	}
	for _, c := range []struct {
		name   string
		config map[string]any
		spec   map[string]any
		wanted bool
	}{
		{"max_lanes 1", map[string]any{"build": map[string]any{"max_lanes": 1}}, nil, false},
		{"few tasks", nil, sized(1, 0, 1, 1, nil), false},
		{"a higher threshold", map[string]any{"intent": map[string]any{"lanes_from_tasks": 10}}, nil, false},
		{"enough tasks", nil, nil, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			p, tk := groomedFor(t, c.spec, nil)
			if c.config != nil {
				p.Record(".factory/config.json", c.config)
			}
			var made struct {
				Lanes struct {
					Wanted bool   `json:"wanted"`
					Why    string `json:"why"`
				} `json:"lanes"`
			}
			p.Mach("intent", "plan-brief", "LOCAL-001").OK().Into(&made)
			skeleton, brief := p.Read(".factory/worktrees/LOCAL-001/plan.md"), p.Read(".factory/worktrees/LOCAL-001/"+PlanBriefFile)
			if made.Lanes.Wanted != c.wanted || !strings.Contains(skeleton, made.Lanes.Why) || !strings.Contains(brief, made.Lanes.Why) {
				t.Fatalf("%+v", made.Lanes)
			}
			if err := os.WriteFile(tk.Path("plan.md"), []byte(filled(skeleton)), 0o644); err != nil {
				t.Fatal(err)
			}
			if done := answerOf(p.Mach("intent", "check-plan", "LOCAL-001", "--no-commit")); done["status"] != "PLANNED" || done["lanes"] != nil {
				t.Fatalf("%v", done)
			}
		})
	}
}

// The skeleton never writes over a plan someone wrote: plan-skeleton refuses and says how to ask for a fresh one, which
// keeps the old plan in plan-history/; plan-brief keeps it and says so. An untouched skeleton is written again freely;
// a planned ticket's plan is never touched, and the refusal names the re-plan.
func TestTheSkeletonNeverWritesOverAPlan(t *testing.T) {
	t.Parallel()
	p, tk := groomedFor(t, nil, nil)
	p.Mach("intent", "plan-skeleton", "LOCAL-001").OK()
	again := answerOf(p.Mach("intent", "plan-skeleton", "LOCAL-001"))
	if again["written"] != false {
		t.Fatalf("an untouched skeleton is the same text: %v", again)
	}
	own := filled(p.Read(".factory/worktrees/LOCAL-001/plan.md"))
	if err := os.WriteFile(tk.Path("plan.md"), []byte(own), 0o644); err != nil {
		t.Fatal(err)
	}
	_, next := p.Mach("intent", "plan-skeleton", "LOCAL-001").Refused("plan-exists")
	if !strings.Contains(next, "plan-skeleton LOCAL-001 --fresh") {
		t.Errorf("%s", next)
	}
	var brief struct {
		Skeleton struct {
			Written bool   `json:"written"`
			Kept    string `json:"kept"`
		} `json:"skeleton"`
	}
	p.Mach("intent", "plan-brief", "LOCAL-001").OK().Into(&brief)
	if brief.Skeleton.Written || !strings.Contains(brief.Skeleton.Kept, "was kept") || p.Read(".factory/worktrees/LOCAL-001/plan.md") != own {
		t.Fatalf("%+v", brief)
	}
	fresh := answerOf(p.Mach("intent", "plan-skeleton", "LOCAL-001", "--fresh"))
	if fresh["written"] != true || fresh["plan_kept"] == nil || p.Read(".factory/worktrees/LOCAL-001/plan-history/1/plan.md") != own {
		t.Fatalf("%v", fresh)
	}
	if err := os.WriteFile(tk.Path("plan.md"), []byte(filled(p.Read(".factory/worktrees/LOCAL-001/plan.md"))), 0o644); err != nil {
		t.Fatal(err)
	}
	p.Mach("intent", "check-plan", "LOCAL-001", "--no-commit").OK()
	_, next = p.Mach("intent", "plan-skeleton", "LOCAL-001", "--fresh").Refused("wrong-stage")
	if !strings.Contains(next, "mach intent replan LOCAL-001") {
		t.Errorf("%s", next)
	}
}

// The brief is written only when what it says changes, with its digest recorded; it says what the engineer would
// otherwise look up, and the plan station's visit opens with it.
func TestThePlanBriefIsWrittenOnlyWhenItChanges(t *testing.T) {
	t.Parallel()
	p, tk := groomedFor(t, nil, nil)
	first := answerOf(p.Mach("intent", "plan-brief", "LOCAL-001"))
	record := cellOf(t, tk).PlanBrief
	if first["written"] != true || record == nil || record.Path != PlanBriefFile || record.SHA256 != first["sha256"] {
		t.Fatalf("%v %+v", first, record)
	}
	second := answerOf(p.Mach("intent", "plan-brief", "LOCAL-001"))
	if second["written"] != false || cellOf(t, tk).PlanBrief.At != record.At {
		t.Fatalf("unchanged inputs wrote the brief again: %v", second)
	}
	entered := 0
	for _, e := range events(t, tk) {
		if e.Type == Entered && e.Station == "plan" {
			entered++
		}
	}
	if entered != 1 {
		t.Errorf("the plan station was entered %d times", entered)
	}
	brief := p.Read(".factory/worktrees/LOCAL-001/" + PlanBriefFile)
	for _, want := range []string{"# Plan brief: LOCAL-001 (SLICE-001: Invite a teammate by email)", "- Risk tier: Medium",
		"9 functional requirements, 4 invariants, 3 scenarios, and a decision matrix of 5 rules and 16 cases.",
		"- build.max_lanes: 3.", "- intent.lanes_from_tasks: 6.", "- adr.required_topics: language, framework, storage, testing, deployment, coding-standards.",
		"- Command: `python3 -m unittest` (from the readiness audit).", "Test files: 1 (tests/ 1; by runner: python 1). For example `tests/test_base.py`.",
		"ADR-0000", "Python 3 with the standard library only", "- `docs/members-page.md`: not in the repository yet.",
		"## Not known: look these up in the repository", "The app type", "Contract style", "## What check-plan holds a plan to"} {
		if !strings.Contains(brief, want) {
			t.Errorf("the brief does not say %q:\n%s", want, brief)
		}
	}
	// A setting that bears on the plan changes what it says: written again.
	p.Record(".factory/config.json", map[string]any{"build": map[string]any{"max_lanes": 1}})
	if third := answerOf(p.Mach("intent", "plan-brief", "LOCAL-001")); third["written"] != true || cellOf(t, tk).PlanBrief.SHA256 == record.SHA256 {
		t.Fatalf("%v", third)
	}
}

// The shipped rules a slice changes are listed with the test files that name them, and the policy packs it answered
// with their text.
func TestThePlanBriefNamesTheShippedRulesTestsAndThePacks(t *testing.T) {
	t.Parallel()
	changed := []map[string]any{{"line": 40, "shipped_rule": "SLICE-000/FR-02", "slice_id": "SLICE-000", "rule_id": "FR-02", "effect": "replaced",
		"in_slice": "FR-01", "note": ""}}
	p, tk := groomedFor(t, sized(2, 0, 1, 1, changed), func(c *Cell) {
		c.Policies = []byte(`{"commit": null, "dir": "policies", "checked_against_packs": true, "checked_at": "2026-12-04T09:00:00Z",
			"packs": [{"id": "POL-001", "sha256": "abc", "answer": "Complies", "copy": "policies/POL-001.md", "matches_main": true, "title": "Data retention"}]}`)
	})
	p.Write(".factory/worktrees/LOCAL-001/policies/POL-001.md", "# Data retention\n\nKeep invitations no longer than 30 days.\n")
	work := filepath.Join(".factory", "worktrees", "LOCAL-001", "repo")
	p.Write(filepath.Join(work, "tests/test_invites_old.py"), "# FR-02: the old rule\n")
	p.Write(filepath.Join(work, "app/notes.py"), "# FR-02 in code is not a test\n")
	p.GitIn(p.Path(work), "add", "--sparse", "tests/test_invites_old.py", "app/notes.py")
	p.GitIn(p.Path(work), "commit", "-q", "-m", "earlier slice")
	p.Mach("intent", "plan-brief", "LOCAL-001").OK()
	brief := p.Read(".factory/worktrees/LOCAL-001/" + PlanBriefFile)
	for _, want := range []string{"## Shipped rules this slice changes", "- SLICE-000/FR-02, replaced (in this slice FR-01): `tests/test_invites_old.py`.",
		"### POL-001: Data retention", "The spec answered: Complies.", "Keep invitations no longer than 30 days."} {
		if !strings.Contains(brief, want) {
			t.Errorf("the brief does not say %q:\n%s", want, brief)
		}
	}
	if strings.Contains(brief, "app/notes.py") {
		t.Error("a file that is not a test is listed as the rule's test")
	}
	_ = tk
}

// Each fill mark is one leftover, said as a place to fill; other placeholders are said as before.
func TestLeftoverNamesEachFillMark(t *testing.T) {
	t.Parallel()
	got := Leftover("a\n| " + fillTestFile + " and " + fillFiles + " |\n<other>\n")
	want := []string{"line 2: fill in what the plan skeleton left for you: " + fillTestFile, "line 2: fill in what the plan skeleton left for you: " + fillFiles,
		"line 3: replace the placeholder <other>"}
	if !slices.Equal(got, want) {
		t.Errorf("%q", got)
	}
}
