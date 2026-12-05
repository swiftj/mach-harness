package work

// 0.38.1's tests/test_mach_loose_ends.py (M15), the intent station's side: the hold for a policy's owner that finalize sets and
// policy-accept lifts, the name an acceptance gives checked against the pack's owner, and what a spec was answered
// under that has changed since (RulesChanged, and status's principles_changed). The Factory's side (next, status, the
// digest, decide and explain) is tested in internal/factory/belt and internal/factory/decide.

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mach/internal/adr"
	"mach/internal/cli"
	"mach/internal/config"
	"mach/internal/gitx"
	"mach/internal/issues"
	"mach/internal/policies"
	"mach/internal/slice"
	"mach/internal/testkit"
)

const (
	looseOwner       = "Data protection officer (@acme/privacy)"
	looseLoginsOwner = "Data protection officer (@Dana, @lee)"
	looseStatement1  = "An invitation email MUST name the workspace that sent it."
	looseStatement2  = "Personal data MUST NOT be sent to a service outside the EU region."
	looseFixtureName = "SLICE-001-invite-teammate.md"
	looseWithQ       = "## Open questions\n\n- What is the seat price? Follow up: Finance team."
	looseEffectsHead = "| Shipped rule | Effect | In this slice | Note |\n|---|---|---|---|\n"
)

// looseIntent is 0.38.1's tests/test_cell.py INTENT.
const looseIntent = `# Intent: Invite a teammate by email

- **Ticket:** LOCAL-001 (local)
- **Slice:** SLICE-001 at specs/slices/SLICE-001-invite-teammate.md
- **Mode:** Interactive
- **Status:** Ready for contracts

## Why

- **Problem:** Admins cannot add teammates without contacting support.
- **Who it is for:** Workspace admin
- **Success looks like:** An admin adds a teammate without help.

## Goal ancestry

- **Goal:** Not stated.
- **Epic:** Team management
- **Ticket:** LOCAL-001: Invite teammates
- **Slice:** SLICE-001: an admin invites one teammate by email

## Constraints

- None.

## Risk

- **Tier:** Medium
- **Reason:** Ordinary product behavior; no money or permissions change.

## Deferred work

- Inviting many teammates at once from a file (SLICE-002)
`

// looseFixture is the 0.38.1 sample spec (tests/fixtures/SLICE-001-invite-teammate.md, as internal/policies keeps it).
func looseFixture(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "policies", "testdata", looseFixtureName))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// loosePack is 0.38.1's tests/test_mach_policy_packs.py pack_text: the privacy pack with this owner and these statements.
func loosePack(owner string, statements ...string) string {
	if owner == "" {
		owner = looseOwner
	}
	if statements == nil {
		statements = []string{looseStatement1, looseStatement2}
	}
	lines := []string{"---", "id: POL-privacy", "title: Privacy", "owner: " + owner, "status: active", "applies-to:", "  - all", "---", "", "# Privacy", ""}
	for i, s := range statements {
		lines = append(lines, fmt.Sprintf("- **POL-privacy-%02d:** %s", i+1, s))
	}
	return strings.Join(append(lines, ""), "\n")
}

func looseSection(text, body string) string {
	return strings.Replace(text, "## Dependencies and permissions", "## Policies\n\n"+strings.TrimSpace(body)+"\n\n## Dependencies and permissions", 1)
}

// looseConcern is test_mach_policy_packs.py concern: the spec with one concern on POL-privacy-02.
func looseConcern(text, resolution, owner, pack string) string {
	if resolution == "" {
		resolution = "open."
	}
	if owner == "" {
		owner = looseOwner
	}
	if pack == "" {
		pack = loosePack("")
	}
	return looseSection(text, fmt.Sprintf("- **POL-privacy** (sha256 %s): Concerns.\n  - **POL-privacy-02**: \"%s\" **Cannot be met:** The email service "+
		"sits outside the EU. **Owner:** %s. **Resolution:** %s", adr.Digest(pack)[:12], looseStatement2, owner, resolution))
}

func looseFollowed(text string) string {
	return looseSection(text, "- **POL-privacy** (sha256 "+adr.Digest(loosePack(""))[:12]+"): Followed.")
}

func looseEffects(text string, rows ...string) string {
	return strings.Replace(text, "## Effects on shipped behaviour\n\nNone.\n", "## Effects on shipped behaviour\n\n"+looseEffectsHead+strings.Join(rows, "\n")+"\n", 1)
}

func looseRenamed(text, id, title string) string {
	return strings.Replace(text, "# SLICE-001: Invite a teammate by email", "# "+id+": "+title, 1)
}

// looseNeeds are the stand-ins with the real spec validator and policy packs, as internal/joined joins them, and the
// shipped rules from shipped (nil: none read).
func looseNeeds(shipped func(ctx context.Context, project string) Shipped) Needs {
	n := standIns()
	n.CheckSpec = func(_ context.Context, in SpecInput) ([]Finding, jsontext.Value, error) {
		findings, model := slice.Analyze(in.Text, in.Name, slice.Options{Others: in.Others, Ready: in.Ready, Principles: in.Principles,
			Shipped: in.Shipped, Policies: in.Packs})
		data, err := json.Marshal(model, json.Deterministic(true))
		return findings, data, err
	}
	n.PolicyListing = func(ctx context.Context, project string) (policies.Listing, error) {
		cfg, err := config.Load(project)
		if err != nil {
			return policies.Listing{}, err
		}
		return policies.Read(ctx, project, cfg.Policies, "")
	}
	if shipped != nil {
		n.ShippedRules = shipped
	}
	// GitHub is never asked for anything here.
	n.Principles = func(*cli.Call) PublishedPrinciples { panic("GitHub was asked for the principles") }
	n.Tracker = func(*cli.Call, string) (*issues.Tracker, error) { return nil, errors.New("GitHub was asked") }
	return n
}

// looseProject is a project with the privacy pack (this owner) committed on main.
func looseProject(t *testing.T, owner string, n Needs) *testkit.Project {
	t.Helper()
	p := testkit.New(t)
	p.Root = &cli.Command{Name: "mach", Sub: Commands(n)}
	p.Env["ISSUE_PROVIDER"] = ""
	p.Env["MACH_EXECUTION_ID"] = ""
	p.Write("policies/privacy/policy.md", loosePack(owner))
	p.Commit("policy privacy")
	return p
}

// looseGroom opens LOCAL-001 (once) and writes its spec and intent.md.
func looseGroom(t *testing.T, p *testkit.Project, name, text, intent string) {
	t.Helper()
	dir := p.Path(".factory", "worktrees", "LOCAL-001", "repo", "specs", "slices")
	if !p.Exists(".factory/worktrees/LOCAL-001/cell.json") {
		info := answerOf(p.Mach("intent", "open", "LOCAL-001", "--title", "Invite teammates"))
		dir = info["specs_dir"].(string)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p.Path(".factory", "worktrees", "LOCAL-001", "intent.md"), []byte(intent), 0o644); err != nil {
		t.Fatal(err)
	}
}

func looseFinalize(p *testkit.Project, name string) *testkit.Ran {
	return p.Mach("intent", "finalize", "LOCAL-001", "--spec", "specs/slices/"+name)
}

func looseAccept(p *testkit.Project, by, reason string) *testkit.Ran {
	return p.Mach("intent", "policy-accept", "LOCAL-001", "--policy", "POL-privacy-02", "--by", by, "--reason", reason)
}

// looseHeld is a ticket whose spec's only open item is one policy concern: finalize saves it and holds it for the owner.
func looseHeld(t *testing.T, p *testkit.Project) {
	t.Helper()
	looseGroom(t, p, looseFixtureName, looseConcern(looseFixture(t), "", "", ""), looseIntent)
	looseFinalize(p, looseFixtureName).Refused("spec-not-ready")
	c := cellOf(t, ticket(t, p, "LOCAL-001"))
	if c.Stage != SpecOpen || c.PolicyConcernsOpen == nil || *c.PolicyConcernsOpen != 1 {
		t.Fatalf("held: stage %s, concerns %v", c.Stage, c.PolicyConcernsOpen)
	}
}

// ---------------------------------------------------------------- PolicyOwnerStopTest, the intent station's side

func TestAPolicyConcernAloneHoldsTheSpecForItsOwner(t *testing.T) {
	t.Parallel()
	t.Run("held", func(t *testing.T) {
		t.Parallel()
		looseHeld(t, looseProject(t, "", looseNeeds(nil)))
	})
	t.Run("beside an open question it is the ordinary open spec", func(t *testing.T) {
		t.Parallel()
		p := looseProject(t, "", looseNeeds(nil))
		spec := strings.Replace(looseConcern(looseFixture(t), "", "", ""), "## Open questions\n\n- None.", looseWithQ, 1)
		looseGroom(t, p, looseFixtureName, spec, looseIntent)
		looseFinalize(p, looseFixtureName).Refused("spec-not-ready")
		if c := cellOf(t, ticket(t, p, "LOCAL-001")); c.Stage != SpecOpen || c.PolicyConcernsOpen != nil {
			t.Fatalf("stage %s, concerns %v", c.Stage, c.PolicyConcernsOpen)
		}
	})
	t.Run("the owner's acceptance lifts it, and the spec is finalized again", func(t *testing.T) {
		t.Parallel()
		p := looseProject(t, "", looseNeeds(nil))
		looseHeld(t, p)
		got := answerOf(looseAccept(p, "Data protection officer", "Accepted for the pilot only."))
		if got["status"] != "ACCEPTED" || got["owner_check"] != policies.NotChecked || len(got["open_left"].([]any)) != 0 {
			t.Fatal(got)
		}
		c := cellOf(t, ticket(t, p, "LOCAL-001"))
		if c.PolicyConcernsOpen != nil || c.Stage != SpecOpen {
			t.Fatalf("the last open concern is settled; the stage waits for finalize: %s %v", c.Stage, c.PolicyConcernsOpen)
		}
		looseFinalize(p, looseFixtureName).OK()
		if c := cellOf(t, ticket(t, p, "LOCAL-001")); c.Stage != SpecReady {
			t.Fatal(c.Stage)
		}
	})
	t.Run("a changed spec lifts it", func(t *testing.T) {
		t.Parallel()
		p := looseProject(t, "", looseNeeds(nil))
		looseHeld(t, p)
		looseGroom(t, p, looseFixtureName, looseConcern(looseFixture(t), "spec changed.", "", ""), looseIntent)
		looseFinalize(p, looseFixtureName).OK()
		if c := cellOf(t, ticket(t, p, "LOCAL-001")); c.Stage != SpecReady || c.PolicyConcernsOpen != nil {
			t.Fatalf("stage %s, concerns %v", c.Stage, c.PolicyConcernsOpen)
		}
	})
	t.Run("one of two concerns accepted still waits", func(t *testing.T) {
		t.Parallel()
		p := looseProject(t, "", looseNeeds(nil))
		two := strings.Replace(looseConcern(looseFixture(t), "", "", ""), "**Resolution:** open.",
			"**Resolution:** open.\n  - **POL-privacy-01**: \""+looseStatement1+"\" **Cannot be met:** The sender is hidden. **Owner:** "+looseOwner+
				". **Resolution:** open.", 1)
		looseGroom(t, p, looseFixtureName, two, looseIntent)
		looseFinalize(p, looseFixtureName).Refused("spec-not-ready")
		if c := cellOf(t, ticket(t, p, "LOCAL-001")); c.PolicyConcernsOpen == nil || *c.PolicyConcernsOpen != 2 {
			t.Fatal(c.PolicyConcernsOpen)
		}
		looseAccept(p, "Data protection officer", "Accepted for the pilot only.").OK()
		if c := cellOf(t, ticket(t, p, "LOCAL-001")); c.PolicyConcernsOpen == nil || *c.PolicyConcernsOpen != 1 {
			t.Fatal(c.PolicyConcernsOpen)
		}
	})
	t.Run("a Product Studio slice's acceptance is recorded there", func(t *testing.T) {
		t.Parallel()
		p := looseProject(t, "", looseNeeds(nil))
		looseHeld(t, p)
		if _, err := ticket(t, p, "LOCAL-001").Update(func(c *Cell) error {
			c.Product = &Product{SliceID: "SLICE-001"}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		looseAccept(p, "Data protection officer", "Accepted for the pilot only.").Refused("from-studio")
	})
}

// ---------------------------------------------------------------- OwnerCheckTest, through the command

func TestPolicyAcceptIsCheckedRecordedAndExported(t *testing.T) {
	t.Parallel()
	p := looseProject(t, looseLoginsOwner, looseNeeds(nil))
	pack := loosePack(looseLoginsOwner)
	looseGroom(t, p, looseFixtureName, looseConcern(looseFixture(t), "", looseLoginsOwner, pack), looseIntent)
	looseFinalize(p, looseFixtureName).Refused("spec-not-ready")
	message, _ := looseAccept(p, "Data protection officer", "Accepted for the pilot.").Refused("policy-acceptance-invalid")
	if !strings.Contains(message, "is not one of the people who may accept this concern") {
		t.Fatal(message)
	}
	got := answerOf(looseAccept(p, "@DANA", "Accepted for the pilot."))
	if got["owner_check"] != policies.CheckedOwner || !strings.Contains(got["owner_check_note"].(string), "accident, not forgery") {
		t.Fatal(got)
	}
	var accepted []map[string]any
	if err := json.Unmarshal(cellOf(t, ticket(t, p, "LOCAL-001")).PolicyAcceptances, &accepted); err != nil || len(accepted) != 1 ||
		accepted[0]["owner_check"] != policies.CheckedOwner || accepted[0]["by"] != "@DANA" {
		t.Fatal(accepted, err)
	}
	looseFinalize(p, looseFixtureName).OK()
	var exported struct {
		Policies []struct {
			Concerns []struct {
				By         string `json:"by"`
				OwnerCheck string `json:"owner_check"`
			} `json:"concerns"`
		} `json:"policies"`
	}
	if err := json.Unmarshal([]byte(p.Read(".factory/worktrees/LOCAL-001/spec.json")), &exported); err != nil || len(exported.Policies) != 1 {
		t.Fatal(err, exported)
	}
	// Reviewers read the check with the name, wherever the name is shown.
	if c := exported.Policies[0].Concerns[0]; c.By != "@DANA (checked against the pack's owner)" || c.OwnerCheck != policies.CheckedOwner {
		t.Fatalf("%+v", c)
	}
}

func TestTheProjectsAcceptByListIsReadFromTheSettings(t *testing.T) {
	t.Parallel()
	p := looseProject(t, looseLoginsOwner, looseNeeds(nil))
	p.Write(".factory/config.json", `{"policies": {"dir": "policies", "accept_by": ["privacy-lead"]}}`)
	spec := looseConcern(looseFixture(t), "", looseLoginsOwner, loosePack(looseLoginsOwner))
	looseGroom(t, p, looseFixtureName, spec, looseIntent)
	looseFinalize(p, looseFixtureName).Refused("spec-not-ready")
	if got := answerOf(looseAccept(p, "Privacy-Lead", "Accepted for the pilot.")); got["owner_check"] != policies.CheckedList {
		t.Fatal(got)
	}
	// A setting that is not a list. 0.38.1 refused the acceptance ("must be a list"); the settings are typed now, and
	// config.Read notes a wrong-typed setting and uses its default, the empty list. That never widens who may accept:
	// the name on the list is refused, the owner's own login is still checked against the owner.
	p.Write(".factory/config.json", `{"policies": {"accept_by": "privacy-lead"}}`)
	looseGroom(t, p, looseFixtureName, spec, looseIntent)
	looseAccept(p, "privacy-lead", "Accepted for the pilot.").Refused("policy-acceptance-invalid")
	if got := answerOf(looseAccept(p, "dana", "Accepted for the pilot.")); got["owner_check"] != policies.CheckedOwner {
		t.Fatal(got)
	}
	looseGroom(t, p, looseFixtureName, spec, looseIntent)
	p.Write(".factory/config.json", `{"policies": {"accept_by": [""]}}`)
	looseAccept(p, "dana", "Accepted for the pilot.").Refused("policy-setting") // a blank name on the list
}

// ---------------------------------------------------------------- OlderRulesTest, the intent station's side

const (
	looseSpec5   = "SLICE-005-invite-again.md"
	looseSpec6   = "specs/slices/SLICE-006-invite-with-approval.md"
	looseFolderP = "product/ready/PRINCIPLES/principles.json"
)

// looseShipped stands in for the Factory's current-behaviour view (0.38.1 shipped.read) on this project: SLICE-001's
// FR-01 has shipped, and is replaced once SLICE-006 is committed on main.
func looseShipped(ctx context.Context, project string) Shipped {
	repo := gitx.At(project)
	head := repo.Head(ctx)
	rule := ShippedRule{Rule: "SLICE-001/FR-01", InForce: new(true)}
	if res, err := repo.Run(ctx, "cat-file", "-e", "HEAD:"+looseSpec6); err == nil && res.OK() {
		rule.InForce = new(false)
		rule.SupersededBy = []slice.Supersedes{{Effect: "replaced", By: "SLICE-006/FR-01", SliceID: "SLICE-006"}}
	}
	branch := "main"
	return Shipped{Commit: &head, Branch: &branch, Rules: []ShippedRule{rule}, Notes: []string{}}
}

// looseAnswered is OlderRulesTest's setUp: SLICE-001 shipped, principles revision 1 committed, LOCAL-001 groomed as
// SLICE-005 (following the pack, keeping a shipped rule) and finalized, its principles answered from the folder.
func looseAnswered(t *testing.T, n Needs) (*testkit.Project, *Ticket) {
	t.Helper()
	p := looseProject(t, "", n)
	fixture := looseFixture(t)
	p.Write("specs/slices/"+looseFixtureName, fixture)
	p.Commit("SLICE-001 shipped")
	p.Write(looseFolderP, `{"revision": 1, "sha256": "`+strings.Repeat("a", 64)+`"}`)
	p.Commit("principles r1")
	spec := looseFollowed(looseEffects(looseRenamed(fixture, "SLICE-005", "Invite a teammate by email"), "| SLICE-001/FR-01 | kept | AC-01 | A second invite still reserves a seat. |"))
	intent := strings.Replace(looseIntent, "SLICE-001 at specs/slices/SLICE-001-invite-teammate.md", "SLICE-005 at specs/slices/SLICE-005-invite-again.md", 1)
	looseGroom(t, p, looseSpec5, spec, intent)
	looseFinalize(p, looseSpec5).OK()
	tk := ticket(t, p, "LOCAL-001")
	if _, err := tk.Update(func(c *Cell) error {
		c.Principles = jsontext.Value(`{"source": "folder", "issue": null, "revision": 1, "sha256": "` + strings.Repeat("a", 64) + `", "read_at": "2026-11-01T00:00:00+00:00"}`)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return p, tk
}

func looseLines(t *testing.T, n Needs, tk *Ticket) []string {
	t.Helper()
	return RulesChanged(context.Background(), n, tk, cellOf(t, tk), map[string]any{})
}

func TestRulesChangedSaysOneFixedLineForEach(t *testing.T) {
	t.Parallel()
	n := looseNeeds(looseShipped)
	p, tk := looseAnswered(t, n)

	if lines := looseLines(t, n, tk); lines != nil {
		t.Fatal("nothing changed, nothing said:", lines)
	}
	if got := answerOf(p.Mach("intent", "status", "LOCAL-001")); got["principles_changed"] != nil || got["policies_changed"] != nil || got["shipped_moved"] != nil {
		t.Fatal(got)
	}

	p.Write(looseFolderP, `{"revision": 2, "sha256": "`+strings.Repeat("b", 64)+`"}`)
	p.Commit("principles r2")
	p.Write("policies/privacy/policy.md", loosePack("", looseStatement1, looseStatement2, "A log line MUST NOT hold an email address."))
	p.Commit("pack")
	p.Write(looseSpec6, looseRenamed(looseEffects(looseFixture(t), "| SLICE-001/FR-01 | replaced | FR-01 | |"), "SLICE-006", "Invite with approval"))
	p.Commit("SLICE-006 shipped")

	lines := looseLines(t, n, tk)
	if len(lines) != 3 {
		t.Fatalf("%q", lines)
	}
	for i, prefix := range []string{
		"The product principles changed after this spec answered them (revision 1 answered; revision 2 is committed",
		"Policy packs changed after this spec answered them (POL-privacy changed)",
		"A shipped rule this spec names is no longer in force on the main branch (1 row;",
	} {
		if !strings.HasPrefix(lines[i], prefix) || !strings.Contains(lines[i], "not restarted") {
			t.Errorf("line %d: %s", i, lines[i])
		}
	}
	if c := cellOf(t, tk); c.Stage != SpecReady {
		t.Fatal("flagged only:", c.Stage)
	}
	if got := answerOf(p.Mach("intent", "status", "LOCAL-001")); got["principles_changed"] != lines[0] {
		t.Fatal(got)
	}

	// One cache for a command over many tickets reads each thing once and says the same.
	cache := map[string]any{}
	if a, b := RulesChanged(context.Background(), n, tk, cellOf(t, tk), cache), RulesChanged(context.Background(), n, tk, cellOf(t, tk), cache); strings.Join(a, "|") != strings.Join(lines, "|") || strings.Join(b, "|") != strings.Join(lines, "|") {
		t.Fatal(a, b)
	}
}

func TestPrinciplesFromGitHubAreComparedWithTheNewestCopyHere(t *testing.T) {
	t.Parallel()
	n := looseNeeds(looseShipped) // its Principles and Tracker fail the test if GitHub is asked
	p, tk := looseAnswered(t, n)
	setPrinciples := func(tk *Ticket, value string) {
		if _, err := tk.Update(func(c *Cell) error { c.Principles = jsontext.Value(value); return nil }); err != nil {
			t.Fatal(err)
		}
	}
	setPrinciples(tk, `{"source": "github", "issue": 1, "revision": 1, "sha256": "`+strings.Repeat("a", 64)+`", "read_at": "2026-11-01T00:00:00+00:00"}`)
	p.Record(".factory/worktrees/LOCAL-002/cell.json", map[string]any{"ticket_id": "LOCAL-002", "stage": "interview", "principles": map[string]any{
		"source": "github", "issue": 1, "revision": 3, "sha256": strings.Repeat("c", 64), "read_at": "2026-11-15T09:00:00+00:00"}})
	want := "The product principles changed after this spec answered them (revision 1 answered; revision 3 was read from GitHub on 2026-11-15 for " +
		"LOCAL-002, the newest copy on this machine). They bind slices marked ready from now on; this work goes on as it was answered, and is not restarted."
	if lines := looseLines(t, n, tk); len(lines) != 1 || lines[0] != want {
		t.Fatalf("%q", lines)
	}
	answerOf(p.Mach("intent", "status", "LOCAL-001"))
	// An older copy elsewhere says nothing.
	p.Record(".factory/worktrees/LOCAL-002/cell.json", map[string]any{"ticket_id": "LOCAL-002", "stage": "interview", "principles": map[string]any{
		"source": "github", "issue": 1, "revision": 0, "sha256": strings.Repeat("c", 64), "read_at": "2026-10-01T09:00:00+00:00"}})
	if lines := looseLines(t, n, tk); lines != nil {
		t.Fatal(lines)
	}
}

func TestAFailureToCheckIsSaidAndChangesNothing(t *testing.T) {
	t.Parallel()
	n := looseNeeds(looseShipped)
	_, tk := looseAnswered(t, n)
	broken := n
	broken.PolicyListing = func(context.Context, string) (policies.Listing, error) {
		return policies.Listing{}, errors.New("the packs cannot be read")
	}
	lines := looseLines(t, broken, tk)
	if len(lines) != 1 || !strings.HasPrefix(lines[0], "Whether the policy packs changed since this spec answered them could not be checked (") {
		t.Fatalf("%q", lines)
	}
	if c := cellOf(t, tk); c.Stage != SpecReady {
		t.Fatal(c.Stage)
	}
}
