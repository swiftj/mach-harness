package studio

import (
	"encoding/json/v2"
	"os"
	"strings"
	"testing"

	"mach/internal/policies"
	"mach/internal/studio/brief"
	"mach/internal/studio/product"
	"mach/internal/testkit"
)

// Policy packs in Product Studio: the packs committed in the project's own folder are what a slice's spec answers;
// an open concern stops slice ready until a person accepts it, checked against the project's list where it has one;
// status flags a slice answered under an older pack; the app's words name its own page, not a command.
// (tests/test_mach_policy_packs.py StudioTest, tests/test_mach_loose_ends.py StudioTest,
// tests/test_mach_studio_m15_engine.py AppWordingOfPoliciesTest)

const (
	packOwner   = "Data protection officer (@acme/privacy)"
	statement1  = "An invitation email MUST name the workspace that sent it."
	statement2  = "Personal data MUST NOT be sent to a service outside the EU region."
	packFile    = "policies/privacy/policy.md"
	sliceSpecAt = ".factory/studio/draft/specs/slices/SLICE-001-invite-a-teammate.md"
)

func packText(statements ...string) string {
	if len(statements) == 0 {
		statements = []string{statement1, statement2}
	}
	lines := []string{"---", "id: POL-privacy", "title: Privacy", "owner: " + packOwner, "status: active", "applies-to:", "  - all", "---", "", "# Privacy", ""}
	for i, s := range statements {
		lines = append(lines, "- **POL-privacy-0"+string(rune('1'+i))+":** "+s)
	}
	return strings.Join(lines, "\n") + "\n"
}

func packShort(text string) string {
	return policies.Parse(text, packFile, "privacy").Short
}

func withPolicies(spec, body string) string {
	return strings.Replace(spec, "## Dependencies and permissions", "## Policies\n\n"+strings.TrimSpace(body)+"\n\n## Dependencies and permissions", 1)
}

func packFollowed(spec, pack string) string {
	return withPolicies(spec, "- **POL-privacy** (sha256 "+packShort(pack)+"): Followed.")
}

func packConcern(spec string) string {
	return withPolicies(spec, "- **POL-privacy** (sha256 "+packShort(packText())+"): Concerns.\n"+
		"  - **POL-privacy-02**: \""+statement2+"\" **Cannot be met:** The email service sits outside the EU. **Owner:** "+packOwner+". **Resolution:** open.")
}

// withPack is a project with the privacy pack committed in its own folder, defined, with SLICE-001 written.
func withPack(t *testing.T) *testkit.Project {
	t.Helper()
	p := studioWith(t, nil)
	p.Write(packFile, packText())
	p.Commit("The privacy pack")
	started(t, p)
	return p
}

// anyRefusal is the message and next step of a command that must have been refused, under whatever code.
func anyRefusal(t *testing.T, r *testkit.Ran) (message, next string) {
	t.Helper()
	var got struct {
		Refused struct {
			Code    string `json:"code"`
			Message string `json:"message"`
			Next    string `json:"next"`
		} `json:"refused"`
	}
	if r.Code != 1 || json.Unmarshal([]byte(r.Stdout), &got) != nil || got.Refused.Code == "" {
		t.Fatalf("wanted a refusal; the command ended with %d\nstdout: %s\nstderr: %s", r.Code, r.Stdout, r.Stderr)
	}
	return got.Refused.Message, got.Refused.Next
}

func sliceRow(t *testing.T, p *testkit.Project, id string) obj {
	t.Helper()
	for _, r := range ok(t, p, "status")["slices"].([]any) {
		if row := r.(obj); row["slice_id"] == id {
			return row
		}
	}
	t.Fatalf("no row for %s", id)
	return nil
}

// TestPolicyPacksResumeCheckAcceptAndReady: resume gives the interviewer the packs, fenced; the ready check wants the
// pack answered; an open concern stops slice ready; only an open concern is accepted, in a person's words, and then
// the slice is marked ready. (test_mach_policy_packs StudioTest test_resume_check_accept_and_ready)
func TestPolicyPacksResumeCheckAcceptAndReady(t *testing.T) {
	t.Parallel()
	p := withPack(t)
	resumed := ok(t, p, "slice", "resume", "SLICE-001")
	if packs, _ := at(resumed, "policies", "packs").([]any); len(packs) != 1 || at(packs[0], "id") != "POL-privacy" ||
		!strings.Contains(at(resumed, "policies", "text").(string), "<<<POLICY-PACKS-DATA") {
		t.Fatalf("resume: %v", resumed["policies"])
	}
	if msg, _ := p.Mach("studio", "slice", "check", "SLICE-001", "--ready").Refused(brief.CodeSliceNotReady); !strings.Contains(msg, "policy-unanswered") {
		t.Fatalf("the pack is not answered: %s", msg)
	}
	p.Write(sliceSpecAt, packConcern(p.Read(sliceSpecAt)))
	if msg, next := p.Mach("studio", "slice", "ready", "SLICE-001").Refused("not-ready"); !strings.Contains(msg+next, "policy-concern-open") {
		t.Fatalf("an open concern stops ready: %s %s", msg, next)
	}
	msg, next := anyRefusal(t, p.Mach("studio", "policy", "accept", "SLICE-001", "POL-privacy-01", "--by", "x y", "--reason", "Wrong statement."))
	if !strings.Contains(msg+next, "POL-privacy-01 has no open concern in this spec. Open concerns: POL-privacy-02.") {
		t.Fatalf("only an open concern: %s %s", msg, next)
	}
	accepted := ok(t, p, "policy", "accept", "SLICE-001", "POL-privacy-02", "--by", "Data protection officer", "--reason", "Accepted for the pilot only.")
	if left, _ := accepted["open_left"].([]any); len(left) != 0 || accepted["factory_authorized"] != false || accepted["owner_check"] != "not checked against the owner" {
		t.Fatalf("accepted: %v", accepted)
	}
	if !strings.Contains(p.Read(sliceSpecAt), "accepted by Data protection officer (not checked against the owner) on") {
		t.Fatal("the acceptance is written into the spec")
	}
	listed := ok(t, p, "policy", "list")
	if packs, _ := listed["packs"].([]any); len(packs) != 1 || at(packs[0], "id") != "POL-privacy" || len(listed["slices_answered_under_older"].(obj)) != 0 {
		t.Fatalf("policy list: %v", listed)
	}
	ok(t, p, "slice", "ready", "SLICE-001")
	if w := workOrder(t, p, "SLICE-001"); w.Status != product.Approved {
		t.Fatalf("marked ready: %s", w.Status)
	}
}

// TestPolicyPacksAProjectWithoutPacksIsAsBefore: no packs, no policies in resume, and the ready check passes as it
// did. (test_mach_policy_packs StudioTest test_a_project_without_packs_resumes_exactly_as_before)
func TestPolicyPacksAProjectWithoutPacksIsAsBefore(t *testing.T) {
	t.Parallel()
	p := withPack(t)
	if err := os.RemoveAll(p.Path("policies")); err != nil {
		t.Fatal(err)
	}
	p.Commit("No packs")
	if resumed := ok(t, p, "slice", "resume", "SLICE-001"); resumed["policies"] != nil {
		t.Fatalf("resume names packs: %v", resumed["policies"])
	}
	ok(t, p, "slice", "check", "SLICE-001", "--ready")
}

// TestPolicyAcceptTakesTheProjectsListAndStatusFlagsAnOlderPack: with policies.accept_by set, only a name on the list
// may accept a concern, and the record says it was checked against it; a slice that answered the pack is flagged in
// status once the committed pack changes. (test_mach_loose_ends StudioTest)
func TestPolicyAcceptTakesTheProjectsListAndStatusFlagsAnOlderPack(t *testing.T) {
	t.Parallel()
	p := withPack(t)
	original := p.Read(sliceSpecAt)
	p.Write(sliceSpecAt, packConcern(original))
	p.Write(".factory/config.json", `{"policies": {"dir": "policies", "accept_by": ["privacy-lead"]}}`)
	if msg, next := anyRefusal(t, p.Mach("studio", "policy", "accept", "SLICE-001", "POL-privacy-02", "--by", "Somebody", "--reason", "Accepted for the pilot only.")); !strings.Contains(msg+next, "is not one of the people") {
		t.Fatalf("a name not on the list: %s %s", msg, next)
	}
	accepted := ok(t, p, "policy", "accept", "SLICE-001", "POL-privacy-02", "--by", "Privacy-Lead", "--reason", "Accepted for the pilot only.")
	if accepted["owner_check"] != "checked against the project's list" {
		t.Fatalf("accepted: %v", accepted)
	}
	if !strings.Contains(p.Read(sliceSpecAt), "accepted by Privacy-Lead (checked against the project's list) on") {
		t.Fatal("the check is written with the name")
	}

	p.Write(sliceSpecAt, packFollowed(original, packText()))
	if row := sliceRow(t, p, "SLICE-001"); row["policies_changed"] != nil {
		t.Fatalf("answered under the pack as it is: %v", row["policies_changed"])
	}
	p.Write(packFile, packText(statement1, statement2, "A log line MUST NOT hold an email address."))
	p.Commit("The privacy pack changed")
	if changed, _ := sliceRow(t, p, "SLICE-001")["policies_changed"].(string); !strings.Contains(changed, "POL-privacy changed") {
		t.Fatalf("flagged: %q", changed)
	}
}

// TestPolicyConcernInTheAppsWords: an open concern's finding and a refused acceptance name the app's page in the app,
// and the command at the terminal. (AppWordingOfPoliciesTest)
func TestPolicyConcernInTheAppsWords(t *testing.T) {
	t.Parallel()
	p := withPack(t)
	p.Write(sliceSpecAt, packConcern(p.Read(sliceSpecAt)))
	concernFinding := func(shown obj) string {
		findings, _ := at(shown, "spec", "findings").([]any)
		for _, f := range findings {
			if at(f, "rule") == "policy-concern-open" {
				return at(f, "message").(string)
			}
		}
		t.Fatalf("no policy-concern-open finding: %v", shown["spec"])
		return ""
	}
	inApp := concernFinding(ok(t, p, "slice", "show", "SLICE-001", "--app"))
	if !strings.Contains(inApp, "on the slice's Principles and policies page") || strings.Contains(inApp, "(policy accept)") {
		t.Fatalf("the app's words: %s", inApp)
	}
	if atTerminal := concernFinding(ok(t, p, "slice", "show", "SLICE-001")); !strings.Contains(atTerminal, "(policy accept)") {
		t.Fatalf("the terminal keeps its command: %s", atTerminal)
	}
	msg, next := anyRefusal(t, p.Mach("studio", "policy", "accept", "SLICE-001", "POL-privacy-02", "--by", "x", "--reason", "Accepted for the pilot.", "--app"))
	if !strings.HasPrefix(msg, "Name who accepted it as") || next != "" {
		t.Fatalf("the app's refusal: %q %q", msg, next)
	}
	msg, next = anyRefusal(t, p.Mach("studio", "policy", "accept", "SLICE-001", "POL-privacy-02", "--by", "x", "--reason", "Accepted for the pilot."))
	if !strings.Contains(msg+next, "--by names") {
		t.Fatalf("the terminal's refusal: %q %q", msg, next)
	}
}
