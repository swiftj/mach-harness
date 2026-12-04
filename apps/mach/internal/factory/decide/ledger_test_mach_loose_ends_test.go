package decide

// tests/test_mach_loose_ends.py (M15), decide's side: the walkthrough for a ticket held for a policy's owner offers
// what the stations accept and recommends none of it; explain names the pack, the statement and the owner from the
// ticket's own files, and carries the intent station's lines on rules that changed after the spec answered them. The
// belt's step (needs policy-owner) is the fx stand-in, set as internal/factory/belt's next gives it
// (TestNextStopsForThePolicyOwnerInBothModes); the lines are a stand-in for work.RulesChanged
// (internal/work TestRulesChangedSaysOneFixedLineForEach).

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"mach/internal/adr"
	"mach/internal/cli"
	"mach/internal/factory/decide/explain"
	"mach/internal/policies"
)

const (
	looseOwner      = "Data protection officer (@acme/privacy)"
	looseStatement1 = "An invitation email MUST name the workspace that sent it."
	looseStatement2 = "Personal data MUST NOT be sent to a service outside the EU region."
)

func loosePackText() string {
	return strings.Join([]string{"---", "id: POL-privacy", "title: Privacy", "owner: " + looseOwner, "status: active", "applies-to:", "  - all", "---", "",
		"# Privacy", "", "- **POL-privacy-01:** " + looseStatement1, "- **POL-privacy-02:** " + looseStatement2, ""}, "\n")
}

// looseHeld is a ticket held at spec-open by one policy concern, as the intent station's finalize leaves it: its own
// copy of the spec with the concern open, policy_concerns_open 1, and the belt's step stopping for the owner.
func (f *fx) looseHeld(fields map[string]any) {
	f.t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "policies", "testdata", "SLICE-001-invite-teammate.md"))
	if err != nil {
		f.t.Fatal(err)
	}
	spec := strings.Replace(string(data), "## Dependencies and permissions", "## Policies\n\n- **POL-privacy** (sha256 "+adr.Digest(loosePackText())[:12]+
		"): Concerns.\n  - **POL-privacy-02**: \""+looseStatement2+"\" **Cannot be met:** The email service sits outside the EU. **Owner:** "+looseOwner+
		". **Resolution:** open.\n\n## Dependencies and permissions", 1)
	cell := map[string]any{"stage": "spec-open", "slice_id": "SLICE-001", "policy_concerns_open": 1}
	for k, v := range fields {
		cell[k] = v
	}
	f.cell(ticket, cell)
	f.write(ticket, "spec.md", spec)
	needs := "policy-owner"
	stage := "spec-open"
	f.steps[ticket] = explain.Step{Stage: &stage, Action: "stop", Stop: true, Needs: &needs, Reason: "The spec has 1 policy concern waiting for the policy's owner."}
}

func TestTheWalkthroughForAPolicyOwnerOffersWhatTheStationsAcceptAndRecommendsNone(t *testing.T) {
	f := newFx(t)
	f.looseHeld(nil)
	l := f.decide(ticket)
	if len(l.Tickets) != 1 {
		t.Fatalf("%+v", l)
	}
	item := l.Tickets[0]
	if item.State != "policy-owner" {
		t.Fatal(item.State)
	}
	var all []string
	for _, o := range item.Options {
		all = append(all, o.Key)
		if o.Recommended {
			t.Errorf("%s is recommended", o.Key)
		}
	}
	// Abandon is listed last, never first and never recommended, as decide lists it on every state today.
	if !slices.Equal(all, []string{"accept", "interview", "park", "abandon"}) || item.Recommendation.Basis != "judgement" {
		t.Fatal(all, item.Recommendation)
	}
	accept, interview := item.Options[0], item.Options[1]
	if explain.Val(accept.Route) != `policy accept `+ticket+` POL-privacy-02 "<their words>"` || !accept.NeedsReason {
		t.Fatalf("%+v", accept)
	}
	if !strings.HasSuffix(explain.Val(interview.Route), " "+ticket) {
		t.Fatal(explain.Val(interview.Route))
	}
	if len(item.Situation.Concerns) != 1 {
		t.Fatalf("%+v", item.Situation)
	}
	if c := item.Situation.Concerns[0]; c.Pack != "POL-privacy" || c.StatementID != "POL-privacy-02" || c.Statement != looseStatement2 || c.Owner != looseOwner {
		t.Fatalf("%+v", c)
	}
	if !slices.ContainsFunc(item.ShowFirst, func(s string) bool {
		return strings.HasSuffix(s, filepath.Join(".factory", "worktrees", ticket, "spec.md"))
	}) {
		t.Fatal(item.ShowFirst)
	}
	for _, field := range []string{"situation.concerns[].statement", "situation.concerns[].why", "situation.concerns[].owner"} {
		if !slices.Contains(l.DataFields, field) {
			t.Error("not marked as data:", field)
		}
	}
}

func TestAProductStudioSliceIsNotOfferedTheAcceptanceHere(t *testing.T) {
	f := newFx(t)
	f.looseHeld(map[string]any{"product": map[string]any{"slice_id": "SLICE-001"}})
	item := f.one(ticket)
	var all []string
	for _, o := range item.Options {
		all = append(all, o.Key)
	}
	if !slices.Equal(all, []string{"wait", "park", "abandon"}) || !strings.Contains(item.Situation.Note, "Product Studio") {
		t.Fatal(all, item.Situation.Note)
	}
}

func TestExplainNamesThePackTheStatementAndTheOwner(t *testing.T) {
	f := newFx(t)
	f.looseHeld(nil)
	r := f.explain(ticket)
	if r.HeadlineCode != "waiting_for_person" || r.Policies == nil || len(r.Policies.OpenConcerns) != 1 {
		t.Fatalf("%s %+v", r.HeadlineCode, r.Policies)
	}
	if c := r.Policies.OpenConcerns[0]; c.Pack != "POL-privacy" || c.StatementID != "POL-privacy-02" || c.Owner != looseOwner || c.SourceFile != "spec.md" {
		t.Fatalf("%+v", c)
	}
	if words := r.Words(); !strings.Contains(words, `- [policy] POL-privacy-02 of POL-privacy waits for its owner, `+looseOwner+`: "`+looseStatement2+`"`) {
		t.Fatal(words)
	}

	// The owner's acceptance, as the intent station's policy-accept records it in cell.json.
	f.looseHeld(map[string]any{"policy_acceptances": []any{map[string]any{"statement": "POL-privacy-02", "by": "Data protection officer",
		"owner_check": policies.NotChecked, "reason": "Accepted for the pilot only.", "at": "2026-11-20T10:00:00Z",
		"recorded_by": "an agent, on the person's instruction in conversation"}}})
	r = f.explain(ticket)
	if r.Policies == nil || len(r.Policies.Acceptances) != 1 {
		t.Fatalf("%+v", r.Policies)
	}
	if a := r.Policies.Acceptances[0]; explain.Val(a.StatementID) != "POL-privacy-02" || explain.Val(a.By) != "Data protection officer" ||
		explain.Val(a.OwnerCheck) != policies.NotChecked {
		t.Fatalf("%+v", a)
	}
}

func TestExplainCarriesTheLinesOnRulesThatChangedAfterTheSpecAnswered(t *testing.T) {
	f := newFx(t)
	f.cell(ticket, map[string]any{"stage": "spec-ready", "slice_id": "SLICE-005"})
	lines := []string{
		"The product principles changed after this spec answered them (revision 1 answered; revision 2 is committed in the project's own folder now). " +
			"They bind slices marked ready from now on; this work goes on as it was answered, and is not restarted.",
		"Policy packs changed after this spec answered them (POL-privacy changed). This work goes on as it was answered; it is flagged, not restarted.",
	}
	asked := []string{}
	f.n.RulesChanged = func(c *cli.Call, id string) []string { asked = append(asked, id); return lines }
	f.rebuild()
	r := f.explain(ticket)
	if r.Digest == nil || !slices.Equal(r.Digest.RulesChanged, lines) || !slices.Equal(asked, []string{ticket}) {
		t.Fatalf("%+v %v", r.Digest, asked)
	}
	words := r.Words()
	for _, line := range lines {
		if !strings.Contains(words, "- [older rules] "+line) {
			t.Error(words)
		}
	}
	// Nothing changed, nothing said.
	f.n.RulesChanged = func(*cli.Call, string) []string { return nil }
	f.rebuild()
	if r := f.explain(ticket); r.Digest == nil || r.Digest.RulesChanged != nil {
		t.Fatalf("%+v", r.Digest)
	}
}
