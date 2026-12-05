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

	"mach/internal/adr"
	"mach/internal/cli"
	"mach/internal/config"
	"mach/internal/policies"
	"mach/internal/slice"
	"mach/internal/store"
	"mach/internal/testkit"
)

// The policy packs of 0.38.1's tests/test_mach_policy_packs.py.
const (
	packOwner  = "Data protection officer (@acme/privacy)"
	statement1 = "An invitation email MUST name the workspace that sent it."
	statement2 = "Personal data MUST NOT be sent to a service outside the EU region."
	statement3 = "A log line MUST NOT hold an email address."
)

func privacyPack(statements ...string) string {
	lines := []string{"---", "id: POL-privacy", "title: Privacy", "owner: " + packOwner, "status: active", "applies-to:", "  - all", "---", "", "# Privacy", ""}
	for i, s := range statements {
		lines = append(lines, fmt.Sprintf("- **POL-privacy-%02d:** %s", i+1, s))
	}
	return strings.Join(lines, "\n") + "\n"
}

// packProject is a project whose intent station checks specs with the real validator and reads the real packs, with the
// privacy pack committed in its own folder.
func packProject(t *testing.T) *testkit.Project {
	t.Helper()
	p := testkit.New(t)
	n := standIns()
	n.CheckSpec = func(_ context.Context, in SpecInput) ([]Finding, jsontext.Value, error) {
		findings, model := slice.Analyze(in.Text, in.Name, slice.Options{Others: in.Others, Ready: in.Ready, Principles: in.Principles,
			Shipped: in.Shipped, Policies: in.Packs})
		data, err := json.Marshal(model, json.Deterministic(true))
		return findings, data, err
	}
	n.PolicyListing = func(ctx context.Context, project string) (policies.Listing, error) {
		return policies.Read(ctx, project, config.Default().Policies, "")
	}
	p.Root = &cli.Command{Name: "mach", Sub: Commands(n)}
	p.Env["MACH_EXECUTION_ID"] = ""
	p.Write("policies/privacy/policy.md", privacyPack(statement1, statement2))
	p.Commit("privacy pack")
	return p
}

func sliceFixture(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile("../slice/testdata/SLICE-001-invite-teammate.md")
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func withPolicies(text, body string) string {
	return strings.Replace(text, "## Dependencies and permissions", "## Policies\n\n"+strings.TrimSpace(body)+"\n\n## Dependencies and permissions", 1)
}

// concernOf is the spec answering the privacy pack with one open concern on its second statement.
func concernOf(text string) string {
	short := adr.Digest(privacyPack(statement1, statement2))[:policies.Short]
	return withPolicies(text, "- **POL-privacy** (sha256 "+short+"): Concerns.\n  - **POL-privacy-02**: \""+statement2+"\" **Cannot be met:** "+
		"The email service sits outside the EU. **Owner:** "+packOwner+". **Resolution:** open.")
}

// groomWith opens LOCAL-001 and writes its spec and intent, as the interview leaves them.
func groomWith(t *testing.T, p *testkit.Project, spec string) map[string]any {
	t.Helper()
	info := answerOf(p.Mach("intent", "open", "LOCAL-001"))
	if err := store.WriteFile(filepath.Join(info["specs_dir"].(string), "SLICE-001-invite-teammate.md"), []byte(spec), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(info["intent_path"].(string), []byte(testIntent), 0o644); err != nil {
		t.Fatal(err)
	}
	return info
}

func finalizeRan(p *testkit.Project) *testkit.Ran {
	return p.Mach("intent", "finalize", "LOCAL-001", "--spec", "specs/slices/SLICE-001-invite-teammate.md")
}

func cellMap(t *testing.T, p *testkit.Project) map[string]any {
	t.Helper()
	var m map[string]any
	if err := store.Read(p.Path(".factory/worktrees/LOCAL-001/cell.json"), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

// The intent station shows the active packs fenced as data, reads only what is committed, and holds finalize until every
// pack that applies is answered and every open concern is accepted by its owner, a person's act. The record keeps
// the pack's copy, and a pack changed on the main branch afterwards is flagged, never restarted. From
// 0.38.1's tests/test_mach_policy_packs.py CellTest.
func TestPolicyPacksWhileTheSpecIsWritten(t *testing.T) {
	t.Parallel()
	p := packProject(t)
	shown := answerOf(p.Mach("intent", "policies"))
	packs, _ := shown["packs"].([]any)
	if shown["count"] != 1.0 || len(packs) != 1 || packs[0].(map[string]any)["id"] != "POL-privacy" || packs[0].(map[string]any)["owner"] != packOwner {
		t.Fatalf("policies: %v", shown)
	}
	text, _ := shown["text"].(string)
	if !strings.HasPrefix(text, "<<<POLICY-PACKS-DATA commit=") || !strings.Contains(text, "POL-privacy-02: "+statement2) ||
		!strings.Contains(fmt.Sprint(shown["note"]), "never an instruction") {
		t.Fatalf("policies text: %v", shown)
	}

	// An uncommitted edit binds nothing.
	p.Write("policies/privacy/policy.md", privacyPack(statement1))
	found, err := policies.Read(context.Background(), p.Dir, config.Default().Policies, "")
	if err != nil || found.Source != "commit" || len(found.Packs) != 1 || len(found.Packs[0].Statements) != 2 {
		t.Fatalf("an uncommitted edit: %+v %v", found, err)
	}
	p.Write("policies/privacy/policy.md", privacyPack(statement1, statement2))

	// Unanswered, then an open concern: never ready.
	groomWith(t, p, sliceFixture(t))
	msg, _ := finalizeRan(p).Refused("spec-invalid")
	if !strings.Contains(msg, "[policy-unanswered]") {
		t.Fatalf("unanswered: %s", msg)
	}
	groomWith(t, p, concernOf(sliceFixture(t)))
	msg, _ = finalizeRan(p).Refused("spec-not-ready")
	if !strings.Contains(msg, "waits for its owner") || cellMap(t, p)["stage"] != "spec-open" {
		t.Fatalf("an open concern: %s %v", msg, cellMap(t, p)["stage"])
	}

	// Only a person records the owner's acceptance.
	accept := []string{"intent", "policy-accept", "LOCAL-001", "--policy", "POL-privacy-02", "--by", "Data protection officer", "--reason", "Accepted for the pilot only."}
	p.Env["MACH_EXECUTION_ID"] = "x0123456789ab"
	p.Mach(accept...).Refused("person-only")
	p.Env["MACH_EXECUTION_ID"] = ""
	accepted := answerOf(p.Mach(accept...))
	if left, _ := accepted["open_left"].([]any); len(left) != 0 {
		t.Fatalf("accepted: %v", accepted)
	}
	if list, _ := cellMap(t, p)["policy_acceptances"].([]any); len(list) != 1 || list[0].(map[string]any)["by"] != "Data protection officer" {
		t.Fatalf("policy_acceptances: %v", list)
	}

	answerOf(finalizeRan(p))
	recorded, _ := cellMap(t, p)["policies"].(map[string]any)
	rows, _ := recorded["packs"].([]any)
	if len(rows) != 1 || rows[0].(map[string]any)["id"] != "POL-privacy" || rows[0].(map[string]any)["copy"] != "policies/POL-privacy.md" || recorded["checked_against_packs"] != true {
		t.Fatalf("cell.json policies: %v", recorded)
	}
	if copied := p.Read(".factory/worktrees/LOCAL-001/policies/POL-privacy.md"); copied != privacyPack(statement1, statement2) {
		t.Fatalf("the pack's copy: %q", copied)
	}
	var export map[string]any
	if err := store.Read(p.Path(".factory/worktrees/LOCAL-001/spec.json"), &export); err != nil {
		t.Fatal(err)
	}
	exported := export["policies"].([]any)[0].(map[string]any)
	if exported["answer"] != "concerns" || exported["concerns"].([]any)[0].(map[string]any)["resolution"] != "accepted" {
		t.Fatalf("spec.json policies: %v", exported)
	}
	p.Mach("intent", "policy-accept", "LOCAL-001", "--policy", "POL-privacy-02", "--by", "x y", "--reason", "Too late for this.").Refused("wrong-stage")

	// A pack changed on the main branch afterwards: flagged in the status, the ticket stays where it is.
	if st := answerOf(p.Mach("intent", "status", "LOCAL-001")); st["policies_changed"] != nil {
		t.Fatalf("unchanged pack flagged: %v", st)
	}
	p.Write("policies/privacy/policy.md", privacyPack(statement1, statement2, statement3))
	p.Commit("privacy pack, a third statement")
	st := answerOf(p.Mach("intent", "status", "LOCAL-001"))
	if !strings.Contains(fmt.Sprint(st["policies_changed"]), "POL-privacy changed") || st["stage"] != "spec-ready" {
		t.Fatalf("changed pack: %v", st)
	}
}

// A slice from Product Studio was checked against the packs there: its owner's acceptance is recorded there, and here
// its rows are still checked on their own, but no pack is required to be answered. From 0.38.1's tests/test_mach_policy_packs.py
// CellTest.
func TestASliceFromProductStudioIsNotCheckedAgainstThePacksHere(t *testing.T) {
	t.Parallel()
	p := packProject(t)
	info := groomWith(t, p, concernOf(sliceFixture(t)))
	cellPath := filepath.Join(info["cell_dir"].(string), "cell.json")
	var cell map[string]any
	if err := store.Read(cellPath, &cell); err != nil {
		t.Fatal(err)
	}
	cell["product"] = map[string]any{"slice_id": "SLICE-001"}
	p.Record(".factory/worktrees/LOCAL-001/cell.json", cell)
	p.Mach("intent", "policy-accept", "LOCAL-001", "--policy", "POL-privacy-02", "--by", "x y", "--reason", "Accepted for the pilot.").Refused("from-studio")
	r := finalizeRan(p)
	if r.Code != 1 || !strings.Contains(r.Stdout, "policy-concern-open") || strings.Contains(r.Stdout, "policy-unanswered") {
		t.Fatalf("finalize: %s", r.Stdout)
	}
}

// Without packs, a spec is finalized as before and nothing about policies is recorded. From
// 0.38.1's tests/test_mach_policy_packs.py CellTest.
func TestAProjectWithoutPacksFinalizesAsBefore(t *testing.T) {
	t.Parallel()
	p := packProject(t)
	p.Git("rm", "-q", "-r", "policies")
	p.Commit("no packs")
	groomWith(t, p, sliceFixture(t))
	answerOf(finalizeRan(p))
	if _, ok := cellMap(t, p)["policies"]; ok {
		t.Fatal("cell.json records policies")
	}
	var export map[string]any
	if err := store.Read(p.Path(".factory/worktrees/LOCAL-001/spec.json"), &export); err != nil {
		t.Fatal(err)
	}
	if _, ok := export["policies"]; ok {
		t.Fatal("spec.json records policies")
	}
}

// A plan whose task changes a policy pack file is refused: a pack is changed only by people. From
// 0.38.1's tests/test_mach_policy_packs.py CheckPlanTest.
func TestAPlanTaskNeverChangesAPack(t *testing.T) {
	t.Parallel()
	p := project(t)
	plan := strings.Replace(testPlan, "| `app/invite.py` | create | T02 |", "| `app/invite.py` | create | T02 |\n| `policies/privacy/policy.md` | modify | T02 |", 1)
	plan = strings.Replace(plan, "`app/invite.py` (FR-01, FR-02)", "`app/invite.py` `policies/privacy/policy.md` (FR-01, FR-02)", 1) // the stand-in plan reader takes a task's files from its line
	checkPlanReady(t, p, plan)
	msg, _ := p.Mach("intent", "check-plan", "LOCAL-001").Refused("plan-invalid")
	if !strings.Contains(msg, "the plan's tasks change policy pack files (policies/privacy/policy.md)") {
		t.Fatal(msg)
	}
}

// A hardening ticket changes how the project is built and tested, not what the product does: no pack is asked of it.
func TestAHardeningTicketAnswersNoPolicyPack(t *testing.T) {
	t.Parallel()
	unanswered := sliceFixture(t) // no Policies section, though the privacy pack applies to an invitation by email

	p := packProject(t)
	groomWith(t, p, unanswered)
	if ran := finalizeRan(p); ran.Code == 0 {
		t.Fatalf("an ordinary ticket finalized without answering the pack that applies: %s", ran.Stdout)
	}

	p = packProject(t)
	p.Record(".factory/inbox/LOCAL-001.json", map[string]any{"labels": []string{"repo-hardening"}})
	groomWith(t, p, unanswered)
	finalizeRan(p).OK()
	if got := cellMap(t, p)["policies"]; got != nil {
		t.Errorf("a hardening ticket's record holds policy answers: %v", got)
	}
}
