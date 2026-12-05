package work

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"mach/internal/cli"
	"mach/internal/slice"
	"mach/internal/store"
	"mach/internal/testkit"
)

// From 0.38.1's tests/test_small_change_factory.py: the Factory side of a small change. An engineer's own ticket takes the short
// interview on their word or the ticket's label; the intent station judges it at validate, finalize and check-plan and
// widens it with the rule's sentence, never refusing it; after the plan an engineer's ticket goes back to the interview in
// full and a Product Studio slice stops with the product manager's question; the groom station's exit carries the kind.

const smallName = "SLICE-001-expired-invitation-message.md"

// smallSpec is the one-message spec 0.38.1's small-change fixture was groomed with (test_small_change.py SPEC).
func smallSpec(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile("../testkit/fixtures/small-change/.factory/worktrees/LOCAL-001/repo/specs/slices/" + smallName)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// withFRs is the spec with three more requirements, each covered by AC-01 so the spec stays valid (test_small_change.py
// with_frs): four requirements, one more than a small change has.
func withFRs(spec string) string {
	var rows strings.Builder
	for _, n := range []string{"2", "3", "4"} {
		rows.WriteString("- **FR-0" + n + ":** [Ubiquitous] The system SHALL show line " + n + " of the help text on the expired link page.\n")
	}
	spec = strings.Replace(spec, "new one.\"\n\n## Acceptance criteria", "new one.\"\n"+rows.String()+"\n## Acceptance criteria", 1)
	return strings.Replace(spec, "- **Covers:** FR-01, INV-01\n- **Given**", "- **Covers:** FR-01, INV-01, FR-02, FR-03, FR-04\n- **Given**", 1)
}

const smallIntent = `# Intent: Clearer expired invitation message

- **Ticket:** {ticket} (local)
- **Slice:** SLICE-001 at specs/slices/SLICE-001-expired-invitation-message.md
- **Mode:** Interactive
- **Status:** Ready for contracts

## Why

- **Problem:** An invitee with an expired link does not know who to ask.
- **Who it is for:** An invitee.
- **Success looks like:** The invitee asks the right person for a new invitation.

## Goal ancestry

- **Goal:** Not stated.
- **Epic:** Not stated.
- **Ticket:** {ticket}: Clearer expired invitation message
- **Slice:** SLICE-001: An expired link says who to ask.

## Constraints

- None.

## Risk

- **Tier:** {tier}
- **Reason:** It changes one message.

## Deferred work

- None.
`

const smallPlanText = "# Plan: SLICE-001: Clearer expired invitation message\n\n- **App type:** web\n- **Risk tier:** {tier}\n" +
	"- **Contracts:** None. This slice changes no boundary.\n- **ADRs:** None.\n\n## Contracts\n\n- None.\n\n## Tasks\n\n" +
	"- [ ] T01 [test] The expired link says who to ask — `tests/test_expired.py` (FR-01, INV-01, AC-01)\n" +
	"- [ ] T02 [impl] The message — `{file}` (FR-01, INV-01)\n\n## File touch map\n\n| File | Change | Tasks |\n|------|--------|-------|\n" +
	"| `{file}` | change | T02 |\n\n## Engineering decisions\n\n- None.\n"

const (
	quietFile    = "web/expired.py"
	highRiskFile = "src/auth/login.py"
)

func smallPlan(file, tier string) string {
	return strings.NewReplacer("{file}", file, "{tier}", tier).Replace(smallPlanText)
}

// analyzeSpec is the real spec validator, as internal/joined gives it to the station: the small-change rules read the
// spec's model, so the stand-in checker would not do.
func analyzeSpec(_ context.Context, in SpecInput) ([]Finding, jsontext.Value, error) {
	findings, model := slice.Analyze(in.Text, in.Name, slice.Options{Others: in.Others, Ready: in.Ready, Principles: in.Principles,
		Shipped: in.Shipped, Policies: in.Packs})
	data, err := json.Marshal(model, json.Deterministic(true))
	return findings, data, err
}

func smallProject(t *testing.T) *testkit.Project {
	t.Helper()
	p := testkit.New(t)
	n := standIns()
	n.CheckSpec = analyzeSpec
	p.Root = &cli.Command{Name: "mach", Sub: Commands(n)}
	return p
}

// groomSmall opens a ticket with flags and writes its spec and intent.md (with the risk tier given).
func groomSmall(t *testing.T, p *testkit.Project, id, spec, tier string, flags ...string) map[string]any {
	t.Helper()
	if spec == "" {
		spec = smallSpec(t)
	}
	info := answerOf(p.Mach(append([]string{"intent", "open", id}, flags...)...))
	if err := store.WriteFile(filepath.Join(info["specs_dir"].(string), smallName), []byte(spec), 0o644); err != nil {
		t.Fatal(err)
	}
	intent := strings.NewReplacer("{ticket}", id, "{tier}", tier).Replace(smallIntent)
	if err := os.WriteFile(info["intent_path"].(string), []byte(intent), 0o644); err != nil {
		t.Fatal(err)
	}
	return info
}

func finalizeSmall(p *testkit.Project, id string) *testkit.Ran {
	return p.Mach("intent", "finalize", id, "--spec", "specs/slices/"+smallName, "--allow-open")
}

func validateSmall(p *testkit.Project, id string) *testkit.Ran {
	return p.Mach("intent", "validate", id, "--spec", "specs/slices/"+smallName)
}

func cellAt(t *testing.T, p *testkit.Project, id string) *Cell {
	t.Helper()
	return cellOf(t, ticket(t, p, id))
}

func specJSON(t *testing.T, p *testkit.Project, id string) map[string]any {
	t.Helper()
	var export map[string]any
	if err := store.Read(p.Path(".factory/worktrees", id, "spec.json"), &export); err != nil {
		t.Fatal(err)
	}
	return export
}

func setCell(t *testing.T, p *testkit.Project, id string, change func(c *Cell)) {
	t.Helper()
	if _, err := ticket(t, p, id).Update(func(c *Cell) error { change(c); return nil }); err != nil {
		t.Fatal(err)
	}
}

func m(v any) map[string]any { got, _ := v.(map[string]any); return got }

// 0.38.1's tests/test_small_change_factory.py::HandoffRulesTest, the part that is small.py's: Product Studio reads which rule the
// Factory's question names from the sentence it quotes, whatever the limits filled in.
func TestSmallSentenceInAQuestion(t *testing.T) {
	t.Parallel()
	limits := defaultLimits
	limits.Requirements = 2
	for _, rule := range SmallRules {
		sentence := SmallSentenceOf(rule, limits)
		if got, quoted := SentenceIn("Before. " + sentence + " After."); got != rule || quoted != sentence {
			t.Errorf("%s: read as %q, %q", rule, got, quoted)
		}
	}
	if got, _ := SentenceIn("Which wins, FR-02 or INV-01?"); got != "" {
		t.Errorf("a question naming no rule read as %q", got)
	}
}

// 0.38.1's tests/test_small_change_factory.py::EngineerStartTest
func TestSmallChangeEngineerStart(t *testing.T) {
	t.Parallel()
	t.Run("on the engineer's word", func(t *testing.T) {
		t.Parallel()
		p := smallProject(t)
		info := groomSmall(t, p, "LOCAL-001", "", "Low", "--small")
		c := cellAt(t, p, "LOCAL-001")
		if c.Kind != KindSmall || c.Small == nil || c.Small.From != "engineer" || c.Widened != nil {
			t.Fatalf("%+v", c)
		}
		view := m(info["small_change"])
		limits := m(view["limits"])
		if view["light_path"] != true || filepath.Base(view["method"].(string)) != "small-change.md" ||
			limits["requirements"] != 3.0 || limits["scenarios"] != 4.0 || limits["questions"] != 5.0 || limits["changed_shipped_rules"] != 1.0 {
			t.Fatalf("%v", view)
		}
		if m(view["rules"])["questions"] != SmallSentenceOf("questions", defaultLimits) || !strings.Contains(view["note"].(string), "never trim the change") {
			t.Fatalf("%v", view)
		}
	})
	t.Run("on the ticket's label", func(t *testing.T) {
		t.Parallel()
		p := smallProject(t)
		id := answerOf(p.Mach("intent", "ticket-new", "--title", "Clearer expired invitation message", "--label", SmallLabel))["ticket_id"].(string)
		groomSmall(t, p, id, "", "Low")
		if c := cellAt(t, p, id); c.Kind != KindSmall || c.Small == nil || c.Small.From != "label" {
			t.Fatalf("%+v", c)
		}
	})
	t.Run("headless and fault tickets are never small", func(t *testing.T) {
		t.Parallel()
		p := smallProject(t)
		p.Mach("intent", "open", "LOCAL-001", "--headless", "--small").Refused("small-not-allowed")
		if p.Exists(".factory/worktrees/LOCAL-001") {
			t.Fatal("refused after something was made")
		}
		p.Mach("intent", "open", "AUTO-20261120T101500Z", "--small").Refused("small-not-allowed")
		id := answerOf(p.Mach("intent", "ticket-new", "--title", "Labelled", "--label", SmallLabel))["ticket_id"].(string)
		answerOf(p.Mach("intent", "open", id, "--headless"))
		if c := cellAt(t, p, id); c.Kind != "" || c.Small != nil {
			t.Fatalf("a label made headless grooming small: %+v", c)
		}
	})
	t.Run("a ticket past grooming is not taken as small", func(t *testing.T) {
		t.Parallel()
		p := smallProject(t)
		groomSmall(t, p, "LOCAL-001", "", "Low")
		answerOf(finalizeSmall(p, "LOCAL-001"))
		got := answerOf(p.Mach("intent", "open", "LOCAL-001", "--small"))
		if got["small_note"] == nil || got["small_change"] != nil || cellAt(t, p, "LOCAL-001").Kind != "" {
			t.Fatalf("%v", got)
		}
	})
	t.Run("a ticket that is not small is as before", func(t *testing.T) {
		t.Parallel()
		p := smallProject(t)
		info := groomSmall(t, p, "LOCAL-001", "", "Low")
		if _, ok := info["small_change"]; ok {
			t.Fatalf("%v", info)
		}
		if got := answerOf(validateSmall(p, "LOCAL-001")); got["small_change"] != nil {
			t.Fatalf("judged as a small change: %v", got)
		}
		answerOf(finalizeSmall(p, "LOCAL-001"))
		if c := cellAt(t, p, "LOCAL-001"); c.Kind != "" || c.Small != nil || c.Widened != nil {
			t.Fatalf("%+v", c)
		}
		export := specJSON(t, p, "LOCAL-001")
		if _, ok := export["kind"]; ok {
			t.Fatalf("spec.json %v", export)
		}
		if _, ok := export["widened"]; ok {
			t.Fatalf("spec.json %v", export)
		}
		// Not judged for its size, however big: four requirements and High risk.
		groomSmall(t, p, "LOCAL-002", withFRs(smallSpec(t)), "High")
		if got := answerOf(finalizeSmall(p, "LOCAL-002")); got["status"] != "READY" || cellAt(t, p, "LOCAL-002").Stage != SpecReady {
			t.Fatalf("%v", got)
		}
	})
}

// 0.38.1's tests/test_small_change_factory.py::EngineerJudgeTest
func TestSmallChangeEngineerJudge(t *testing.T) {
	t.Parallel()
	t.Run("a small spec stays small and is exported with its kind", func(t *testing.T) {
		t.Parallel()
		p := smallProject(t)
		groomSmall(t, p, "LOCAL-001", "", "Low", "--small")
		verdict := m(answerOf(validateSmall(p, "LOCAL-001"))["small_change"])
		if verdict["small"] != true || verdict["sentence"] != SmallSentence {
			t.Fatalf("%v", verdict)
		}
		if got := answerOf(finalizeSmall(p, "LOCAL-001")); got["status"] != "READY" {
			t.Fatalf("%v", got)
		}
		if c := cellAt(t, p, "LOCAL-001"); c.Stage != SpecReady || c.Widened != nil {
			t.Fatalf("%+v", c)
		}
		export := specJSON(t, p, "LOCAL-001")
		if _, widened := export["widened"]; export["kind"] != KindSmall || widened {
			t.Fatalf("spec.json %v", export)
		}
	})
	t.Run("validate widens and is otherwise unchanged", func(t *testing.T) {
		t.Parallel()
		p := smallProject(t)
		info := groomSmall(t, p, "LOCAL-001", withFRs(smallSpec(t)), "Low", "--small")
		path := filepath.Join(info["specs_dir"].(string), smallName)
		before, _ := os.ReadFile(path)
		verdict := m(answerOf(validateSmall(p, "LOCAL-001"))["small_change"]) // never refused for its size
		if verdict["small"] != false || verdict["rule"] != "requirements" {
			t.Fatalf("%v", verdict)
		}
		w := cellAt(t, p, "LOCAL-001").Widened
		if w == nil || Val(w.Rule) != "requirements" || w.Reason != SmallSentenceOf("requirements", defaultLimits) || w.By != "validate" {
			t.Fatalf("%+v", w)
		}
		if after, _ := os.ReadFile(path); string(after) != string(before) {
			t.Fatal("the spec was trimmed")
		}
		// A full ticket from then on: not judged again, and finalize makes it ready.
		got := answerOf(finalizeSmall(p, "LOCAL-001"))
		c := cellAt(t, p, "LOCAL-001")
		if got["status"] != "READY" || c.Stage != SpecReady || c.Widened.At != w.At || c.Widened.By != "validate" {
			t.Fatalf("%v %+v", got, c.Widened)
		}
		if exported := m(specJSON(t, p, "LOCAL-001")["widened"]); exported["rule"] != "requirements" || exported["by"] != "validate" || exported["at"] != w.At {
			t.Fatalf("spec.json widened %v", exported)
		}
		reopened := m(answerOf(p.Mach("intent", "open", "LOCAL-001"))["small_change"])
		if reopened["light_path"] != false || filepath.Base(reopened["method"].(string)) != "interview-method.md" {
			t.Fatalf("%v", reopened)
		}
	})
	t.Run("finalize that widens does not make it ready in that act", func(t *testing.T) {
		t.Parallel()
		p := smallProject(t)
		groomSmall(t, p, "LOCAL-001", "", "High", "--small")
		got := answerOf(finalizeSmall(p, "LOCAL-001"))
		c := cellAt(t, p, "LOCAL-001")
		if got["status"] != "WIDENED" || c.Stage != SpecOpen || c.Widened == nil || Val(c.Widened.Rule) != "risk" || c.Widened.By != "finalize" {
			t.Fatalf("%v %+v", got, c)
		}
		if p.Exists(".factory/worktrees/LOCAL-001/spec.json") {
			t.Fatal("spec.json written for a spec that is not ready")
		}
		// Without --allow-open it is refused, as with open questions.
		groomSmall(t, p, "LOCAL-002", "", "High", "--small")
		p.Mach("intent", "finalize", "LOCAL-002", "--spec", "specs/slices/"+smallName).Refused("spec-not-ready")
		if c := cellAt(t, p, "LOCAL-002"); c.Widened == nil || Val(c.Widened.Rule) != "risk" {
			t.Fatalf("%+v", c)
		}
		// After the full interview, finalize again: ready, with the kind and the widening in spec.json.
		if got := answerOf(finalizeSmall(p, "LOCAL-001")); got["status"] != "READY" {
			t.Fatalf("%v", got)
		}
		export := specJSON(t, p, "LOCAL-001")
		if export["kind"] != KindSmall || m(export["widened"])["rule"] != "risk" {
			t.Fatalf("spec.json %v", export)
		}
	})
	t.Run("the risk floor the ticket holds counts", func(t *testing.T) {
		t.Parallel()
		p := smallProject(t)
		groomSmall(t, p, "LOCAL-001", "", "Low", "--small")
		setCell(t, p, "LOCAL-001", func(c *Cell) { c.RiskFloor = &RiskFloor{From: "Low", To: "High", Why: "Monitoring raised it."} })
		answerOf(validateSmall(p, "LOCAL-001"))
		if w := cellAt(t, p, "LOCAL-001").Widened; w == nil || Val(w.Rule) != "risk" {
			t.Fatalf("%+v", w)
		}
	})
	t.Run("widen by rule or on the engineer's word", func(t *testing.T) {
		t.Parallel()
		p := smallProject(t)
		groomSmall(t, p, "LOCAL-001", "", "Low", "--small")
		if got := answerOf(p.Mach("intent", "widen", "LOCAL-001", "--by-rule", "questions")); m(got["widened"])["reason"] != SmallSentenceOf("questions", defaultLimits) {
			t.Fatalf("%v", got)
		}
		p.Mach("intent", "widen", "LOCAL-001", "--why", "Again.").Refused("already-widened")
		groomSmall(t, p, "LOCAL-002", "", "Low", "--small")
		p.Mach("intent", "widen", "LOCAL-002", "--by-rule", "too-big").Refused("rule-unknown")
		p.Mach("intent", "widen", "LOCAL-002", "--why", "  ").Refused("reason-missing")
		answerOf(p.Mach("intent", "widen", "LOCAL-002", "--why", "  It also changes  the reminder. "))
		if w := cellAt(t, p, "LOCAL-002").Widened; w == nil || w.Reason != "It also changes the reminder." || w.Rule != nil || w.By != "engineer" {
			t.Fatalf("%+v", w)
		}
		groomSmall(t, p, "LOCAL-003", "", "Low")
		p.Mach("intent", "widen", "LOCAL-003", "--why", "W.").Refused("not-small")
	})
}

// plannedSmall grooms LOCAL-001 as a small change, finalizes it and writes a plan touching file. A Product Studio
// slice is left as intake leaves it: its kind before finalize, its product record after.
func plannedSmall(t *testing.T, p *testkit.Project, file string, product bool) *Ticket {
	t.Helper()
	if product {
		groomSmall(t, p, "LOCAL-001", "", "Low")
		setCell(t, p, "LOCAL-001", func(c *Cell) { c.Kind, c.Small = KindSmall, &Small{From: "product-studio", Change: "adjustment"} })
	} else {
		groomSmall(t, p, "LOCAL-001", "", "Low", "--small")
	}
	if got := answerOf(finalizeSmall(p, "LOCAL-001")); got["status"] != "READY" {
		t.Fatalf("%v", got)
	}
	if product {
		setCell(t, p, "LOCAL-001", func(c *Cell) {
			c.Product = &Product{SliceID: "SLICE-001", Revision: jsontext.Value("1"), EpicID: Str("EPIC-001"), DependsOn: []string{}}
		})
	}
	tk := ticket(t, p, "LOCAL-001")
	if err := os.WriteFile(tk.Path("plan.md"), []byte(smallPlan(file, "Low")), 0o644); err != nil {
		t.Fatal(err)
	}
	return tk
}

// 0.38.1's tests/test_small_change_factory.py::AfterThePlanTest (the routing sheet's part: internal/factory/belt)
func TestSmallChangeAfterThePlan(t *testing.T) {
	t.Parallel()
	t.Run("a plan that keeps it small", func(t *testing.T) {
		t.Parallel()
		p := smallProject(t)
		plannedSmall(t, p, quietFile, false)
		if got := answerOf(p.Mach("intent", "check-plan", "LOCAL-001")); got["status"] != "PLANNED" {
			t.Fatalf("%v", got)
		}
		if c := cellAt(t, p, "LOCAL-001"); c.Stage != Planned || c.Kind != KindSmall || c.Widened != nil {
			t.Fatalf("%+v", c)
		}
		if specJSON(t, p, "LOCAL-001")["kind"] != KindSmall {
			t.Fatal("the plan's rewrite of spec.json dropped the kind")
		}
	})
	t.Run("an engineer's ticket goes back to the interview in full", func(t *testing.T) {
		t.Parallel()
		p := smallProject(t)
		tk := plannedSmall(t, p, highRiskFile, false)
		got := answerOf(p.Mach("intent", "check-plan", "LOCAL-001"))
		high, _ := got["high_risk"].([]any)
		if got["status"] != "WIDENED" || got["stage"] != string(SpecOpen) || m(got["widened"])["rule"] != "high-risk-file" ||
			len(high) == 0 || m(high[0])["file"] != highRiskFile {
			t.Fatalf("%v", got)
		}
		c := cellAt(t, p, "LOCAL-001")
		if c.Stage != SpecOpen || c.Widened.By != "check-plan" || c.Widened.Reason != SmallSentenceOf("high-risk-file", defaultLimits) {
			t.Fatalf("%+v", c)
		}
		if p.Exists(".factory/worktrees/LOCAL-001/plan.md") || !p.Exists(".factory/worktrees/LOCAL-001/plan-history/1/plan.md") {
			t.Fatal("the plan is not kept on record")
		}
		if p.Exists(".factory/worktrees/LOCAL-001/spec.json") {
			t.Fatal("spec.json stayed")
		}
		p.Mach("intent", "check-plan", "LOCAL-001").Refused("spec-not-ready")
		// The full interview, then ready and planned again: judged no more.
		if got := answerOf(finalizeSmall(p, "LOCAL-001")); got["status"] != "READY" {
			t.Fatalf("%v", got)
		}
		if err := os.WriteFile(tk.Path("plan.md"), []byte(smallPlan(highRiskFile, "High")), 0o644); err != nil {
			t.Fatal(err)
		}
		if got := answerOf(p.Mach("intent", "check-plan", "LOCAL-001")); got["status"] != "PLANNED" {
			t.Fatalf("%v", got)
		}
	})
	t.Run("a plan raised to High is not small", func(t *testing.T) {
		t.Parallel()
		p := smallProject(t)
		tk := plannedSmall(t, p, quietFile, false)
		if err := os.WriteFile(tk.Path("plan.md"), []byte(smallPlan(quietFile, "High")), 0o644); err != nil {
			t.Fatal(err)
		}
		if got := answerOf(p.Mach("intent", "check-plan", "LOCAL-001")); m(got["widened"])["rule"] != "risk" {
			t.Fatalf("%v", got)
		}
	})
	t.Run("a Product Studio slice stops with the product manager's question", func(t *testing.T) {
		t.Parallel()
		p := smallProject(t)
		plannedSmall(t, p, highRiskFile, true)
		if got := answerOf(p.Mach("intent", "check-plan", "LOCAL-001")); got["status"] != "STOPPED" {
			t.Fatalf("%v", got)
		}
		c := cellAt(t, p, "LOCAL-001")
		q := c.SpecQuestion
		if c.Stage != SpecReady || q == nil || q.SmallChange != "high-risk-file" || c.Widened != nil {
			t.Fatalf("%+v", c)
		}
		if !strings.HasPrefix(q.Text, SmallSentenceOf("high-risk-file", defaultLimits)+" SLICE-001 was started in Product Studio as a small change") {
			t.Fatalf("%q", q.Text)
		}
		if rule, _ := SentenceIn(q.Text); rule != "high-risk-file" {
			t.Fatalf("the question names %q", rule)
		}
		if !p.Exists(".factory/worktrees/LOCAL-001/plan-history/1/plan.md") {
			t.Fatal("the plan is not kept on record")
		}
	})
}

// groomExits is the data of each station.exited event of the groom station, in order.
func groomExits(t *testing.T, p *testkit.Project, id string) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, e := range events(t, ticket(t, p, id)) {
		if e.Type == "station.exited" && e.Station == "groom" {
			out = append(out, e.Data)
		}
	}
	return out
}

func keysOf(data map[string]any) []string {
	var keys []string
	for k := range data {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// 0.38.1's tests/test_small_change_factory.py::GroomExitTest
func TestSmallChangeGroomExit(t *testing.T) {
	t.Parallel()
	beforeReady := []string{"functional_requirements", "invariants", "matrix_cases", "matrix_rules", "open_questions", "outcome", "risk", "scenarios",
		"slice_id", "stage"}
	t.Run("a ticket that is not small exits as before", func(t *testing.T) {
		t.Parallel()
		p := smallProject(t)
		groomSmall(t, p, "LOCAL-001", "", "Low")
		answerOf(finalizeSmall(p, "LOCAL-001"))
		exits := groomExits(t, p, "LOCAL-001")
		if len(exits) != 1 || !slices.Equal(keysOf(exits[0]), beforeReady) || exits[0]["outcome"] != "spec-ready" || exits[0]["risk"] != "Low" {
			t.Fatalf("%v", exits)
		}
	})
	t.Run("a small change on the light path", func(t *testing.T) {
		t.Parallel()
		p := smallProject(t)
		groomSmall(t, p, "LOCAL-001", "", "Low", "--small")
		answerOf(finalizeSmall(p, "LOCAL-001"))
		exits := groomExits(t, p, "LOCAL-001")
		want := slices.Sorted(slices.Values(append([]string{"kind", "widened"}, beforeReady...)))
		if len(exits) != 1 || !slices.Equal(keysOf(exits[0]), want) || exits[0]["kind"] != KindSmall || exits[0]["widened"] != false {
			t.Fatalf("%v", exits)
		}
	})
	t.Run("widened by a rule carries its code", func(t *testing.T) {
		t.Parallel()
		p := smallProject(t)
		groomSmall(t, p, "LOCAL-001", "", "High", "--small")
		answerOf(finalizeSmall(p, "LOCAL-001")) // widens: saved at spec-open
		answerOf(finalizeSmall(p, "LOCAL-001")) // after the full interview: ready
		exits := groomExits(t, p, "LOCAL-001")
		if len(exits) != 2 {
			t.Fatalf("%v", exits)
		}
		first, second := exits[0], exits[1]
		if !slices.Equal(keysOf(first), []string{"kind", "outcome", "slice_id", "stage", "widened", "widened_rule"}) ||
			first["outcome"] != "spec-open" || first["kind"] != KindSmall || first["widened"] != true || first["widened_rule"] != "risk" {
			t.Fatalf("%v", first)
		}
		if second["outcome"] != "spec-ready" || second["widened"] != true || second["widened_rule"] != "risk" {
			t.Fatalf("%v", second)
		}
	})
	t.Run("widened on the engineer's word carries no words", func(t *testing.T) {
		t.Parallel()
		p := smallProject(t)
		groomSmall(t, p, "LOCAL-001", "", "Low", "--small")
		answerOf(p.Mach("intent", "widen", "LOCAL-001", "--why", "It also changes the reminder email."))
		answerOf(finalizeSmall(p, "LOCAL-001"))
		exits := groomExits(t, p, "LOCAL-001")
		rule, present := exits[0]["widened_rule"]
		if len(exits) != 1 || exits[0]["kind"] != KindSmall || exits[0]["widened"] != true || !present || rule != nil {
			t.Fatalf("%v", exits)
		}
		if strings.Contains(p.Read(".factory/worktrees/LOCAL-001/lifecycle.jsonl"), "reminder") {
			t.Fatal("a person's words reached the lifecycle log")
		}
	})
}
