package studio

import (
	"context"
	"encoding/json/v2"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"mach/internal/cli"
	"mach/internal/gitx"
	"mach/internal/slice"
	"mach/internal/store"
	"mach/internal/studio/product"
	"mach/internal/studio/shape"
	"mach/internal/studio/shape/tracker"
	"mach/internal/testkit"
	"mach/internal/work"
)

// Shape through the whole `mach studio` tree: ideas, briefs, the verdict, sizing, the map and the change to what has
// shipped, on real briefs that pass the real brief grammar, with specs committed in the project's own folder read as
// the shipped rules, and the security scan's risk rule for the files a shipped slice changed.

// theBrief is 0.38.1's fixture brief (tests/test_mach_shape_brief.py BRIEF): two outcomes in two capabilities.
const theBrief = `# Brief: Let members renew a loan themselves

## Problem

A member who wants more time with a book has to call or come in.

## Who has it

Members with items on loan. Desk staff at Central.

## Outcomes

- **O-1:** Members renew without calling the library.
  - How we would know: renewal calls at Central fall from about 40 a week to under 15 within two months.
- **O-2:** Members are not surprised by a renewal that was refused.
  - How we would know: complaints about unexpected fines after a refused renewal fall to none in a quarter.

## Not doing

Changing how many times a loan can be renewed.

## Assumptions

- **A-1:** Most renewal calls are for items nobody is waiting for. (assumed, not confirmed)
- **A-2:** Members who renew already sign in to the catalogue. (confirmed by the head of lending services on 2026-11-18)

## Open questions

None.

## Risks

A branch loses sight of items it wanted back for a display.

## What it touches

- Capabilities: Lending (EPIC-001), Member account
- Shipped rules: SLICE-004/FR-02, SLICE-007/INV-01
`

const secondOutcomeLines = "- **O-2:** Members are not surprised by a renewal that was refused.\n" +
	"  - How we would know: complaints about unexpected fines after a refused renewal fall to none in a quarter.\n"

// briefWith is the fixture brief with one or two outcomes, the capabilities and the shipped rules given
// (test_mach_shape_route.py brief_with).
func briefWith(outcomes int, capabilities, rules string) string {
	text := theBrief
	if outcomes == 1 {
		text = strings.Replace(text, secondOutcomeLines, "", 1)
	}
	text = strings.Replace(text, "- Capabilities: Lending (EPIC-001), Member account", "- Capabilities: "+capabilities, 1)
	return strings.Replace(text, "- Shipped rules: SLICE-004/FR-02, SLICE-007/INV-01", "- Shipped rules: "+rules, 1)
}

var (
	severalBrief = briefWith(2, "Lending (EPIC-001), Member account", "SLICE-001/FR-01, SLICE-001/INV-02")
	epicBrief    = briefWith(2, "Lending (EPIC-001)", "SLICE-001/FR-01, SLICE-001/INV-02")
	oneBrief     = briefWith(1, "Lending (EPIC-001)", "SLICE-001/FR-01, SLICE-001/INV-02")
	smallBrief   = briefWith(1, "Lending (EPIC-001)", "SLICE-001/INV-02")
	noRuleBrief  = briefWith(1, "Lending (EPIC-001)", "None.")
)

// theCase is 0.38.1's fixture case.
const theCase = `# Case: Let members renew a loan themselves

## As the customer would hear it

You can now renew a loan from your account, at any hour, without calling us. If you cannot renew, the page tells you why.

## Hard questions

- **Q-1:** Who would not want this?
  - Answer: Desk staff at the small branches, who use renewal calls to check on older members.
- **Q-2:** What does it cost if A-1 is wrong?
  - Answer: Calls fall less than we hope, and O-1 is not met.
- **Q-3:** What would make us stop?
  - Not answered: the product manager wants the first month's numbers first.
`

// effectsOnSlice001 keeps SLICE-001/INV-02 and replaces SLICE-001/FR-09 (test_mach_shape_route.py EFFECTS).
const effectsOnSlice001 = "## Effects on shipped behaviour\n\n| Shipped rule | Effect | In this slice | Note |\n|---|---|---|---|\n" +
	"| SLICE-001/INV-02 | kept | AC-01 | Still one per address. |\n| SLICE-001/FR-09 | replaced | FR-09 | |\n"

// shippedSpec is the fixture spec for sliceID, its deferred lines taken out (test_mach_product_issues.py spec_for);
// effects, when given, takes the place of its "None." effects section.
func shippedSpec(t *testing.T, sliceID, effects string) string {
	t.Helper()
	text := spec(t, sliceID, "Invite a teammate by email")
	if effects != "" {
		text = strings.Replace(text, "## Effects on shipped behaviour\n\nNone.\n", effects, 1)
	}
	return text
}

// fixtureSpec is the slice validator's fixture spec as it is, its deferred lines naming SLICE-002 to SLICE-004.
func fixtureSpec(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "slice", "testdata", "SLICE-001-invite-teammate.md"))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// shaping is a project with the whole tree, its specs committed in its own folder read as the shipped rules.
type shaping struct {
	*testkit.Project
	gh *tracker.Fake
}

// shapeProject is a scratch project whose own folder has SLICE-001 shipped (the fixture spec). gh nil: no GitHub.
func shapeProject(t *testing.T, gh *tracker.Fake) *shaping {
	t.Helper()
	var g tracker.GitHub = gh
	if gh == nil {
		g = &tracker.Fake{NoTool: true, Issues: map[int]*tracker.FakeIssue{}, Fail: map[string][]*tracker.Failure{}}
	}
	p := testkit.New(t)
	p.Root = &cli.Command{Name: "mach", Sub: Commands(Needs{GitHub: g, Shipped: shippedAtHead, RiskFor: riskFor})}
	s := &shaping{Project: p, gh: gh}
	s.ship("SLICE-001", fixtureSpec(t))
	if gh != nil {
		p.Git("remote", "add", "origin", "https://github.com/"+gh.Repo+".git")
	}
	return s
}

// ship commits a slice's spec, and the files its merge changed, on the project's own branch: it has shipped.
func (s *shaping) ship(sliceID, text string, files ...string) {
	s.T.Helper()
	s.Write("specs/slices/"+sliceID+"-invite-teammate.md", text)
	for _, f := range files {
		s.Write(f, "# code\n")
	}
	s.Commit(sliceID + " shipped")
}

// riskFor is the security scan's rule for a file (0.38.1: scans.risk_for), on the paths these tests use.
func riskFor(_ context.Context, _, file string) (string, string) {
	switch lowered := strings.ToLower(file); {
	case strings.Contains(lowered, "auth") || strings.Contains(lowered, "login"):
		return "High", "The finding is in code for sign-in or permissions, which is High risk."
	case strings.Contains(lowered, "billing") || strings.Contains(lowered, "invoice"):
		return "High", "The finding is in code for billing or payments, which is High risk."
	}
	return "Medium", "A security finding is never handled below Medium risk."
}

var specHeader = regexp.MustCompile(`^> Epic: (.{1,200}) \((EPIC-[0-9]{3,})(?:, issue #[0-9]{1,9})?\)\. Slice issue: (?:#[0-9]{1,9}|none)\.`)

// shippedAtHead is the shipped rules at the head of the project's own branch, read from the slice specs committed
// there: every rule, in force unless a later slice's declared effects replaced, changed or retired it, with its epic
// from the spec's header line. The tests' stand-in for the Factory's current-behaviour view (0.38.1: shipped.read
// through current.py compile_view), which this program does not have yet.
func shippedAtHead(ctx context.Context, project string) work.Shipped {
	out := work.Shipped{Rules: []slice.ShippedRule{}, InForce: []work.InForceRule{}, Notes: []string{}}
	repo := gitx.At(project)
	commit, err := repo.Out(ctx, "rev-parse", "HEAD")
	if err != nil || commit == "" {
		return out
	}
	branch := "main"
	out.Commit, out.Branch = &commit, &branch
	names, _ := repo.Lines(ctx, "ls-tree", "--name-only", commit, "--", "specs/slices/")
	slices.Sort(names)
	type rule struct {
		key, kind, text string
		epic            *string
		gone            []slice.Supersedes
	}
	var order []string
	rules := map[string]*rule{}
	texts := map[string]string{}
	for _, name := range names {
		m := product.SpecNameRE.FindStringSubmatch(path.Base(name))
		if m == nil {
			continue
		}
		text, err := repo.Raw(ctx, "show", commit+":"+name)
		if err != nil {
			continue
		}
		lines := strings.Split(text, "\n")
		var epic *string
		if len(lines) > 2 && lines[1] == "" {
			if h := specHeader.FindStringSubmatch(lines[2]); h != nil {
				epic = &h[2]
				lines = append(lines[:1], lines[3:]...)
			}
		}
		text = strings.Join(lines, "\n")
		texts[m[1]] = text
		_, model := slice.Analyze(text, path.Base(name), slice.Options{})
		if model == nil {
			continue
		}
		add := func(id, kind, text string) {
			key := m[1] + "/" + id
			if rules[key] == nil {
				rules[key] = &rule{key: key, kind: kind, text: text, epic: epic}
				order = append(order, key)
			}
		}
		for _, inv := range model.Invariants {
			add(inv.ID, "invariant", inv.Text)
		}
		for _, fr := range model.FunctionalRequirement {
			add(fr.ID, "requirement", fr.Text)
		}
		if model.DecisionMatrix != nil {
			for _, r := range model.DecisionMatrix.Rules {
				add(r.ID, "decision rule", r.ExpectedOutcome)
			}
		}
	}
	for _, sliceID := range sortedKeysOf(texts) {
		e := slice.ParseEffects(texts[sliceID])
		if !e.Present || e.None || len(e.Problems) > 0 {
			continue
		}
		for _, row := range e.Rows {
			target := rules[row.ShippedRule]
			if target == nil || row.Effect == "kept" {
				continue
			}
			by := ""
			if row.InSlice != nil {
				by = sliceID + "/" + *row.InSlice
			}
			target.gone = append(target.gone, slice.Supersedes{Effect: row.Effect, By: by, SliceID: sliceID})
		}
	}
	for _, key := range order {
		r := rules[key]
		inForce := len(r.gone) == 0
		out.Rules = append(out.Rules, slice.ShippedRule{Rule: key, InForce: &inForce, SupersededBy: r.gone})
		if inForce {
			out.InForce = append(out.InForce, work.InForceRule{Rule: key, Kind: r.kind, EpicID: r.epic, Status: "in force", Text: r.text})
		}
	}
	return out
}

func sortedKeysOf[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// ---- the workspace ----

func (s *shaping) ok(args ...string) obj {
	s.T.Helper()
	var out obj
	s.Mach(append([]string{"studio"}, args...)...).OK().Into(&out)
	return out
}

func (s *shaping) refused(code string, args ...string) string {
	s.T.Helper()
	msg, _ := s.Mach(append([]string{"studio"}, args...)...).Refused(code)
	return msg
}

// projectAndEpic is test_mach_product_issues.py project_and_epic: the project and EPIC-001.
func (s *shaping) projectAndEpic() {
	s.T.Helper()
	s.ok("project", "init", "--id", "team-space", "--name", "Team Space", "--vision", "Teams work together.", "--outcome", "Teams can work together")
	s.ok("epic", "add", "--title", "Team membership", "--criterion", "Only invited people can join")
}

func (s *shaping) add(title string) obj {
	s.T.Helper()
	return s.ok("idea", "add", title)["idea"].(obj)
}

func (s *shaping) writeBrief(id, text string) {
	s.T.Helper()
	s.Write(".factory/studio/draft/product/briefs/"+id+".md", text)
}

// goFor records a Go on the brief given (RouteBase.go).
func (s *shaping) goFor(id, text string) obj {
	s.T.Helper()
	if !s.Exists(".factory/studio/draft/product/ideas/" + id + ".json") {
		s.add("Let members renew a loan themselves")
	}
	s.writeBrief(id, text)
	return s.ok("verdict", "record", id, "--decision", "go", "--reason", "Members ask for it at every desk.")
}

func (s *shaping) sized(id, text string) obj {
	s.T.Helper()
	s.goFor(id, text)
	return s.ok("idea", "size", id)
}

func (s *shaping) mapFile(data any) string {
	s.T.Helper()
	raw, err := json.Marshal(data)
	if err != nil {
		s.T.Fatal(err)
	}
	file := filepath.Join(s.T.TempDir(), "map.json")
	if err := os.WriteFile(file, raw, 0o644); err != nil {
		s.T.Fatal(err)
	}
	return file
}

func (s *shaping) recordMap(id string, data any) obj {
	s.T.Helper()
	return s.ok("idea", "map", id, "--from", s.mapFile(data))
}

func (s *shaping) mapRefused(id string, data any) string {
	s.T.Helper()
	return s.refused(shape.CodeMapRefused, "idea", "map", id, "--from", s.mapFile(data))
}

// applied is a project, its epic, the several-epics brief sized, mapped and applied (RouteBase.applied).
func (s *shaping) applied(text string, data obj) obj {
	s.T.Helper()
	s.projectAndEpic()
	s.sized("IDEA-001", text)
	if data == nil {
		data = severalMap()
	}
	s.recordMap("IDEA-001", data)
	return s.ok("idea", "apply", "IDEA-001")
}

func (s *shaping) idea(id string) *shape.Idea {
	s.T.Helper()
	var r shape.Idea
	if err := store.Read(s.Path(".factory/studio/draft/product/ideas/"+id+".json"), &r); err != nil {
		s.T.Fatal(err)
	}
	return &r
}

func (s *shaping) workOrder(id string) *product.Slice {
	s.T.Helper()
	var w product.Slice
	if err := store.Read(s.Path(".factory/studio/draft/product/slices/"+id+".json"), &w); err != nil {
		s.T.Fatal(err)
	}
	return &w
}

func (s *shaping) slicesHere() []string {
	files, _ := filepath.Glob(s.Path(".factory/studio/draft/product/slices/*.json"))
	var out []string
	for _, f := range files {
		out = append(out, strings.TrimSuffix(filepath.Base(f), ".json"))
	}
	return out
}

// next is the board's next step for the idea.
func (s *shaping) next(id string) obj {
	s.T.Helper()
	for _, row := range s.ok("idea", "list")["ideas"].([]any) {
		if row := row.(obj); row["idea_id"] == id {
			return row["next"].(obj)
		}
	}
	s.T.Fatalf("%s is not on the board", id)
	return nil
}

func severalMap() obj {
	return obj{
		"epics": []any{obj{"key": "E1", "title": "Renew loans yourself", "criteria": []any{"A member renews without calling"}},
			obj{"key": "E2", "title": "Member notices", "criteria": []any{"A refusal says why"}}},
		"slices": []any{
			obj{"key": "S1", "title": "Renew a loan from my loans", "scope": "One loan, from the loans page", "epic": "E1", "depends_on": []any{},
				"outcomes": []any{"O-1"}, "cites": []any{"9-10"}},
			obj{"key": "S2", "title": "Say why a renewal is refused", "scope": "The reason, on the loans page", "epic": "E2", "depends_on": []any{"S1"},
				"outcomes": []any{"O-2"}, "cites": []any{"11-12"}}}}
}

func oneMap() obj {
	return obj{"epics": []any{}, "slices": []any{obj{"key": "S1", "title": "Renew a loan from my loans", "scope": "One loan, from the loans page",
		"epic": "EPIC-001", "depends_on": []any{}, "outcomes": []any{"O-1"}, "cites": []any{"9-10"}}}}
}

func mapSlice(m obj, i int) obj { return m["slices"].([]any)[i].(obj) }

func strs(v any) []string {
	out := []string{}
	list, _ := v.([]any)
	for _, x := range list {
		s, _ := x.(string)
		out = append(out, s)
	}
	return out
}

// appWords are what Product Studio's app is never shown: terminal commands, options, or Git words
// (test_mach_shape.py BANNED and test_mach_shape_route.py AppAndInstructionsTest.BANNED).
var appWords = regexp.MustCompile(`studio\.py|--[a-z]|\bbranch\b|\b(idea (add|list|show|stage|lookups|publish|renumber|size|map|settle|map-status|apply|change|chain)|brief (check|show)|case (show|check)|verdict record|lookback record)\b`)

// appRefusal runs a verb with --app, wants it refused, and returns its message, which names no command.
func (s *shaping) appRefusal(args ...string) string {
	s.T.Helper()
	ran := s.Mach(append(append([]string{"studio"}, args...), "--app")...)
	var got struct {
		Refused struct {
			Code    string `json:"code"`
			Message string `json:"message"`
			Next    string `json:"next"`
		} `json:"refused"`
	}
	if ran.Code != 1 || json.Unmarshal([]byte(ran.Stdout), &got) != nil {
		s.T.Fatalf("%v: wanted a refusal; ended %d: %s %s", args, ran.Code, ran.Stdout, ran.Stderr)
	}
	if found := appWords.FindString(got.Refused.Message + " " + got.Refused.Next); found != "" {
		s.T.Errorf("%v: the app is shown %q: %s / %s", args, found, got.Refused.Message, got.Refused.Next)
	}
	return got.Refused.Message
}
