package work

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mach/internal/cli"
	"mach/internal/slice"
	"mach/internal/store"
	"mach/internal/testkit"
)

// 0.38.1's tests/test_mach_shipped_effects.py::CellTest: the intent station reads the shipped rules of the integration branch,
// requires the spec's "Effects on shipped behaviour" section, checks each row against them, and records what the spec
// was checked against; status flags a ready spec whose named rule was replaced since, and changes nothing. The
// shipped rules are a stand-in following the need's contract (internal/factory/intake/current ForIntent, whose reading
// of Git is tested there: TestTheIntentStationsShippedRulesAreTheFixturesAndNoneWithoutGit); the validator is the
// real one, as internal/joined gives it.

// shippedSpec is 0.38.1's SLICE-001 fixture spec, renamed to slice, with its effects section's body replaced (rows nil:
// "None."; the section left out when without).
func shippedSpec(t *testing.T, slice string, without bool, rows ...string) string {
	t.Helper()
	matches, _ := filepath.Glob("../testkit/fixtures/waiting-on-dependency/.factory/intake/received/SLICE-001/*/spec.md")
	if len(matches) == 0 {
		t.Fatal("the fixture spec is missing")
	}
	data, err := os.ReadFile(matches[0])
	if err != nil {
		t.Fatal(err)
	}
	text := strings.Replace(string(data), "# SLICE-001: Invite a teammate by email", "# "+slice+": Invite a teammate by email", 1)
	const none = "## Effects on shipped behaviour\n\nNone.\n\n"
	if !strings.Contains(text, none) {
		t.Fatal("the fixture spec has no empty effects section")
	}
	switch {
	case without:
		return strings.Replace(text, none, "", 1)
	case len(rows) > 0:
		table := "| Shipped rule | Effect | In this slice | Note |\n|---|---|---|---|\n" + strings.Join(rows, "\n") + "\n\n"
		return strings.Replace(text, none, "## Effects on shipped behaviour\n\n"+table, 1)
	}
	return text
}

func realCheckSpec(_ context.Context, in SpecInput) ([]Finding, jsontext.Value, error) {
	findings, model := slice.Analyze(in.Text, in.Name, slice.Options{Others: in.Others, Ready: in.Ready, Principles: in.Principles,
		Shipped: in.Shipped, Policies: in.Packs})
	data, err := json.Marshal(model, json.Deterministic(true))
	return findings, data, err
}

func inForce(rule string) ShippedRule {
	yes := true
	return ShippedRule{Rule: rule, InForce: &yes, SupersededBy: []slice.Supersedes{}}
}

type shippedRig struct {
	*testkit.Project
	t     *testing.T
	found Shipped
}

func newShippedRig(t *testing.T) *shippedRig {
	r := &shippedRig{Project: testkit.New(t), t: t}
	n := standIns()
	n.CheckSpec = realCheckSpec
	n.ShippedRules = func(context.Context, string) Shipped { return r.found }
	r.Root = &cli.Command{Name: "mach", Sub: Commands(n)}
	commit, branch := strings.Repeat("c", 40), "main"
	r.found = Shipped{Commit: &commit, Branch: &branch, Notes: []string{},
		Rules: []ShippedRule{inForce("SLICE-001/FR-01"), inForce("SLICE-001/FR-02"), inForce("SLICE-001/INV-02")}}
	return r
}

const slice5 = "specs/slices/SLICE-005-invite-again.md"

// groomed opens LOCAL-001 (once) and writes the spec and its intent.
func (r *shippedRig) groomed(spec string) {
	r.t.Helper()
	info := answerOf(r.Mach("intent", "open", "LOCAL-001", "--title", "Invite again"))
	if err := store.WriteFile(filepath.Join(info["specs_dir"].(string), "SLICE-005-invite-again.md"), []byte(spec), 0o644); err != nil {
		r.t.Fatal(err)
	}
	intent := strings.Replace(testIntent, "SLICE-001 at specs/slices/SLICE-001-invite-teammate.md", "SLICE-005 at "+slice5, 1)
	if err := os.WriteFile(info["intent_path"].(string), []byte(intent), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

func (r *shippedRig) status() map[string]any {
	r.t.Helper()
	return answerOf(r.Mach("intent", "status", "LOCAL-001"))
}

func TestFinalizeRequiresTheEffectsSectionChecksItAndRecordsWhatItWasCheckedAgainst(t *testing.T) {
	t.Parallel()
	r := newShippedRig(t)
	checked := *r.found.Commit
	r.groomed(shippedSpec(t, "SLICE-005", true))
	msg, _ := r.Mach("intent", "finalize", "LOCAL-001", "--spec", slice5).Refused("spec-invalid")
	for _, want := range []string{"[effects-missing]", fmt.Sprintf("shipped rules: 3 at %s on 'main'.", checked[:12])} {
		if !strings.Contains(msg, want) {
			t.Errorf("missing %q in %s", want, msg)
		}
	}
	r.groomed(shippedSpec(t, "SLICE-005", false, "| SLICE-001/FR-99 | kept | AC-01 | x |"))
	if msg, _ := r.Mach("intent", "finalize", "LOCAL-001", "--spec", slice5).Refused("spec-invalid"); !strings.Contains(msg, "[effects-not-shipped]") {
		t.Errorf("%s", msg)
	}
	r.groomed(shippedSpec(t, "SLICE-005", false, "| SLICE-001/FR-01 | kept | AC-01 | A second invite still reserves a seat. |"))
	answerOf(r.Mach("intent", "finalize", "LOCAL-001", "--spec", slice5))
	cell := cellOf(t, ticket(t, r.Project, "LOCAL-001"))
	if cell.Shipped == nil || Val(cell.Shipped.Commit) != checked || Val(cell.Shipped.Branch) != "main" || cell.Shipped.Rules != 3 {
		t.Fatalf("shipped %+v", cell.Shipped)
	}
	var exported struct {
		Effects []struct {
			ShippedRule string `json:"shipped_rule"`
		} `json:"effects"`
	}
	if err := json.Unmarshal([]byte(r.Read(".factory/worktrees/LOCAL-001/spec.json")), &exported); err != nil || len(exported.Effects) != 1 ||
		exported.Effects[0].ShippedRule != "SLICE-001/FR-01" {
		t.Fatalf("spec.json effects %+v %v", exported, err)
	}
	if _, flagged := r.status()["shipped_moved"]; flagged {
		t.Fatal("nothing moved")
	}
	// Another slice ships and replaces the rule this spec keeps: status says so, and changes nothing.
	moved := strings.Repeat("d", 40)
	no := false
	r.found.Commit = &moved
	r.found.Rules[0] = ShippedRule{Rule: "SLICE-001/FR-01", InForce: &no,
		SupersededBy: []slice.Supersedes{{Effect: "replaced", By: "SLICE-006/FR-01", SliceID: "SLICE-006"}}}
	status := r.status()
	flag, _ := status["shipped_moved"].(map[string]any)
	problems, _ := flag["problems"].([]any)
	if flag["checked_at"] != checked || len(problems) != 1 {
		t.Fatalf("shipped_moved %v", status["shipped_moved"])
	}
	first := problems[0].(map[string]any)
	if first["code"] != "effects-not-in-force" || !strings.Contains(fmt.Sprint(first["message"]), "replaced by SLICE-006/FR-01") {
		t.Fatalf("problem %v", first)
	}
	if status["stage"] != "spec-ready" {
		t.Fatalf("stage %v", status["stage"])
	}
	if msg := r.validateFails(); !strings.Contains(msg, "[effects-not-in-force]") {
		t.Errorf("%s", msg)
	}
}

// validateFails is validate's words when the spec fails, whether said as a refusal or a FAILED answer.
func (r *shippedRig) validateFails(args ...string) string {
	r.t.Helper()
	ran := r.Mach(append([]string{"intent", "validate", "LOCAL-001"}, args...)...)
	if ran.Code == 0 {
		var got map[string]any
		ran.Into(&got)
		if got["status"] != "FAILED" {
			r.t.Fatalf("validate passed: %v", got)
		}
		data, _ := json.Marshal(got)
		return string(data)
	}
	return ran.Stdout + ran.Stderr
}

func TestValidateSuppliesTheShippedRulesToo(t *testing.T) {
	t.Parallel()
	r := newShippedRig(t)
	r.groomed(shippedSpec(t, "SLICE-005", true))
	if msg := r.validateFails("--spec", slice5); !strings.Contains(msg, "[effects-missing]") {
		t.Errorf("%s", msg)
	}
}

func TestWithNoShippedRulesReadNoneIsTheAnswer(t *testing.T) {
	t.Parallel()
	r := newShippedRig(t)
	r.found = Shipped{Rules: []ShippedRule{}, Notes: []string{"Not a Git repository: no rule has shipped here."}}
	r.groomed(shippedSpec(t, "SLICE-005", false))
	if got := answerOf(r.Mach("intent", "finalize", "LOCAL-001", "--spec", slice5)); got["status"] != "READY" {
		t.Fatalf("%v", got)
	}
	if shipped := cellOf(t, ticket(t, r.Project, "LOCAL-001")).Shipped; shipped == nil || shipped.Commit != nil || shipped.Rules != 0 {
		t.Fatalf("checked against none: %+v", shipped)
	}
	r.groomed(shippedSpec(t, "SLICE-005", true))
	if msg, _ := r.Mach("intent", "finalize", "LOCAL-001", "--spec", slice5).Refused("spec-invalid"); !strings.Contains(msg, "[effects-missing]") {
		t.Errorf("an empty list still requires the section: %s", msg)
	}
}
