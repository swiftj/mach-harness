package belt_test

// 0.38.1's tests/test_mach_loose_ends.py (M15), the belt's side: `next` stops a ticket held at spec-open only by a policy
// concern (needs policy-owner), through the real intent finalize and policy-accept on the whole command tree; and
// `next`'s digest and `status` carry, one fixed line each, what the spec was answered under that has changed since,
// with the route unchanged. The lines are the intent station's (work.RulesChanged), given as the belt's need the way
// the program is to join it.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"mach/internal/adr"
	"mach/internal/cli"
	"mach/internal/factory/belt"
	"mach/internal/gitx"
	"mach/internal/joined"
	"mach/internal/policies"
	"mach/internal/slice"
	"mach/internal/testkit"
	"mach/internal/work"
)

const (
	looseOwner       = "Data protection officer (@acme/privacy)"
	looseStatement1  = "An invitation email MUST name the workspace that sent it."
	looseStatement2  = "Personal data MUST NOT be sent to a service outside the EU region."
	looseFixtureName = "SLICE-001-invite-teammate.md"
	looseSpec5       = "SLICE-005-invite-again.md"
	looseSpec6       = "specs/slices/SLICE-006-invite-with-approval.md"
	looseFolderP     = "product/ready/PRINCIPLES/principles.json"
)

// looseBaseline is tests/adr_baseline_fixture.py: one accepted decision covering the six default topics.
var looseBaseline = strings.Join([]string{"---", "status: accepted", "date: 2026-11-18", "applies-to:", "  - topic:language", "  - topic:framework",
	"  - topic:storage", "  - topic:testing", "  - topic:deployment", "  - topic:coding-standards", "---", "",
	"# Test project: Python standard library, unittest, no storage, not deployed", "",
	"## Context and Problem Statement", "", "A throwaway project made by a test needs its basic technical decisions written down before it is planned.", "",
	"## Decision Outcome", "",
	"Python 3 with the standard library only and no framework; tests use unittest under tests/; the project keeps no data and is never " +
		"deployed; the code follows PEP 8.", ""}, "\n")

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

func looseFixture(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "policies", "testdata", looseFixtureName))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func loosePack(statements ...string) string {
	if statements == nil {
		statements = []string{looseStatement1, looseStatement2}
	}
	lines := []string{"---", "id: POL-privacy", "title: Privacy", "owner: " + looseOwner, "status: active", "applies-to:", "  - all", "---", "", "# Privacy", ""}
	for i, s := range statements {
		lines = append(lines, fmt.Sprintf("- **POL-privacy-%02d:** %s", i+1, s))
	}
	return strings.Join(append(lines, ""), "\n")
}

func looseSection(text, body string) string {
	return strings.Replace(text, "## Dependencies and permissions", "## Policies\n\n"+strings.TrimSpace(body)+"\n\n## Dependencies and permissions", 1)
}

func looseConcern(text, resolution string) string {
	return looseSection(text, fmt.Sprintf("- **POL-privacy** (sha256 %s): Concerns.\n  - **POL-privacy-02**: \"%s\" **Cannot be met:** The email service "+
		"sits outside the EU. **Owner:** %s. **Resolution:** %s", adr.Digest(loosePack())[:12], looseStatement2, looseOwner, resolution))
}

func looseEffects(text string, rows ...string) string {
	return strings.Replace(text, "## Effects on shipped behaviour\n\nNone.\n", "## Effects on shipped behaviour\n\n"+
		"| Shipped rule | Effect | In this slice | Note |\n|---|---|---|---|\n"+strings.Join(rows, "\n")+"\n", 1)
}

func looseRenamed(text, id, title string) string {
	return strings.Replace(text, "# SLICE-001: Invite a teammate by email", "# "+id+": "+title, 1)
}

// looseShipped stands in for the Factory's current-behaviour view (0.38.1 shipped.read), which this program does not
// have yet: SLICE-001's FR-01 has shipped, and is replaced once SLICE-006 is committed on main.
func looseShipped(ctx context.Context, project string) work.Shipped {
	repo := gitx.At(project)
	head := repo.Head(ctx)
	rule := work.ShippedRule{Rule: "SLICE-001/FR-01", InForce: new(true)}
	if res, err := repo.Run(ctx, "cat-file", "-e", "HEAD:"+looseSpec6); err == nil && res.OK() {
		rule.InForce = new(false)
		rule.SupersededBy = []slice.Supersedes{{Effect: "replaced", By: "SLICE-006/FR-01", SliceID: "SLICE-006"}}
	}
	branch := "main"
	return work.Shipped{Commit: &head, Branch: &branch, Rules: []work.ShippedRule{rule}, Notes: []string{}}
}

// rulesChanged is the belt's RulesChanged need joined to the intent station's work.RulesChanged with these packs.
func rulesChanged(listing func(context.Context, string) (policies.Listing, error)) func(*cli.Call, *work.Ticket, *work.Cell, map[string]any) []string {
	n := work.Needs{PolicyListing: listing, ShippedRules: looseShipped}
	return func(c *cli.Call, t *work.Ticket, cell *work.Cell, cache map[string]any) []string {
		return work.RulesChanged(c, n, t, cell, cache)
	}
}

// looseProject is a project with the ADR baseline and the privacy pack committed on main, and the whole command tree.
func looseProject(t *testing.T, n belt.Needs) *testkit.Project {
	t.Helper()
	p := on(t, testkit.New(t), n)
	p.Write("docs/adr/0000-test-project-baseline.md", looseBaseline)
	p.Write("policies/privacy/policy.md", loosePack())
	p.Commit("baseline and policy privacy")
	return p
}

func looseGroom(t *testing.T, p *testkit.Project, name, text, intent string) {
	t.Helper()
	if !p.Exists(".factory/worktrees/LOCAL-001/cell.json") {
		answer(p.Mach("intent", "open", ticketID, "--title", "Invite teammates"))
	}
	p.Write(filepath.Join(".factory", "worktrees", ticketID, "repo", "specs", "slices", name), text)
	p.Write(filepath.Join(".factory", "worktrees", ticketID, "intent.md"), intent)
}

func looseFinalize(p *testkit.Project, name string) *testkit.Ran {
	return p.Mach("intent", "finalize", ticketID, "--spec", "specs/slices/"+name)
}

func looseAccept(p *testkit.Project) *testkit.Ran {
	return p.Mach("intent", "policy-accept", ticketID, "--policy", "POL-privacy-02", "--by", "Data protection officer", "--reason", "Accepted for the pilot only.")
}

func looseHeld(t *testing.T, p *testkit.Project) {
	t.Helper()
	looseGroom(t, p, looseFixtureName, looseConcern(looseFixture(t), "open."), looseIntent)
	looseFinalize(p, looseFixtureName).Refused("spec-not-ready")
	if c := cellOf(t, p, ticketID); c.Stage != work.SpecOpen || c.PolicyConcernsOpen == nil || *c.PolicyConcernsOpen != 1 {
		t.Fatalf("stage %s, concerns %v", c.Stage, c.PolicyConcernsOpen)
	}
}

func looseNext(p *testkit.Project, headless bool) map[string]any {
	if headless {
		return answer(p.Mach("next", ticketID, "--headless"))
	}
	return answer(p.Mach("next", ticketID))
}

func digestOf(step map[string]any) map[string]any { d, _ := step["digest"].(map[string]any); return d }

// ---------------------------------------------------------------- PolicyOwnerStopTest

func TestNextStopsForThePolicyOwnerInBothModes(t *testing.T) {
	t.Parallel()
	p := looseProject(t, needs())
	looseHeld(t, p)
	for _, headless := range []bool{false, true} {
		step := looseNext(p, headless)
		if s(step, "action") != "stop" || s(step, "needs") != "policy-owner" || s(step, "stage") != "spec-open" {
			t.Fatalf("headless=%v: %v", headless, step)
		}
		if !strings.Contains(s(step, "reason"), "1 policy concern waiting for the policy's owner") ||
			!strings.Contains(s(step, "prompt"), "policy accept "+ticketID+" <POL-id>") {
			t.Fatalf("headless=%v: %v", headless, step)
		}
		if got := s(digestOf(step), "needs_person"); got != belt.NeedsWords("policy-owner", ticketID, "") {
			t.Fatal(got)
		}
	}
}

func TestAConcernBesideAnOpenQuestionTakesTheOrdinaryRoute(t *testing.T) {
	t.Parallel()
	p := looseProject(t, needs())
	spec := strings.Replace(looseConcern(looseFixture(t), "open."), "## Open questions\n\n- None.", "## Open questions\n\n- What is the seat price? Follow up: Finance team.", 1)
	looseGroom(t, p, looseFixtureName, spec, looseIntent)
	looseFinalize(p, looseFixtureName).Refused("spec-not-ready")
	if c := cellOf(t, p, ticketID); c.PolicyConcernsOpen != nil {
		t.Fatal(*c.PolicyConcernsOpen)
	}
	if step := looseNext(p, false); s(step, "action") != "groom" || step["interactive"] != true {
		t.Fatal(step)
	}
	if step := looseNext(p, true); s(step, "action") != "stop" || s(step, "needs") != "answers" {
		t.Fatal(step)
	}
}

func TestTheHoldLiftsWhenTheOwnerAcceptsOrTheSpecChanges(t *testing.T) {
	t.Parallel()
	t.Run("accepted", func(t *testing.T) {
		t.Parallel()
		p := looseProject(t, needs())
		looseHeld(t, p)
		answer(looseAccept(p))
		if s(looseNext(p, false), "action") != "groom" {
			t.Fatal("the spec is finalized again before anything else moves")
		}
		looseFinalize(p, looseFixtureName).OK()
		if step := looseNext(p, false); s(step, "action") != "plan" {
			t.Fatal(step)
		}
	})
	t.Run("spec changed", func(t *testing.T) {
		t.Parallel()
		p := looseProject(t, needs())
		looseHeld(t, p)
		looseGroom(t, p, looseFixtureName, looseConcern(looseFixture(t), "spec changed."), looseIntent)
		looseFinalize(p, looseFixtureName).OK()
		if step := looseNext(p, false); s(step, "action") != "plan" {
			t.Fatal(step)
		}
	})
	t.Run("one of two accepted still waits", func(t *testing.T) {
		t.Parallel()
		p := looseProject(t, needs())
		two := strings.Replace(looseConcern(looseFixture(t), "open."), "**Resolution:** open.",
			"**Resolution:** open.\n  - **POL-privacy-01**: \""+looseStatement1+"\" **Cannot be met:** The sender is hidden. **Owner:** "+looseOwner+
				". **Resolution:** open.", 1)
		looseGroom(t, p, looseFixtureName, two, looseIntent)
		looseFinalize(p, looseFixtureName).Refused("spec-not-ready")
		answer(looseAccept(p))
		if step := looseNext(p, false); s(step, "needs") != "policy-owner" {
			t.Fatal(step)
		}
	})
}

// ---------------------------------------------------------------- OlderRulesTest

// looseAnswered is OlderRulesTest's setUp on the whole tree: SLICE-001 shipped, principles revision 1 committed,
// LOCAL-001 groomed as SLICE-005 and finalized, its principles answered from the folder.
func looseAnswered(t *testing.T, n belt.Needs) *testkit.Project {
	t.Helper()
	p := looseProject(t, n)
	fixture := looseFixture(t)
	p.Write("specs/slices/"+looseFixtureName, fixture)
	p.Commit("SLICE-001 shipped")
	p.Write(looseFolderP, `{"revision": 1, "sha256": "`+strings.Repeat("a", 64)+`"}`)
	p.Commit("principles r1")
	spec := looseSection(looseEffects(looseRenamed(fixture, "SLICE-005", "Invite a teammate by email"), "| SLICE-001/FR-01 | kept | AC-01 | A second invite still reserves a seat. |"),
		"- **POL-privacy** (sha256 "+adr.Digest(loosePack())[:12]+"): Followed.")
	intent := strings.Replace(looseIntent, "SLICE-001 at specs/slices/SLICE-001-invite-teammate.md", "SLICE-005 at specs/slices/SLICE-005-invite-again.md", 1)
	looseGroom(t, p, looseSpec5, spec, intent)
	looseFinalize(p, looseSpec5).OK()
	tk, err := work.At(p.Dir, ticketID, work.Env{Now: p.Now, Getenv: func(string) string { return "" }})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tk.Update(func(c *work.Cell) error {
		c.Principles = []byte(`{"source": "folder", "issue": null, "revision": 1, "sha256": "` + strings.Repeat("a", 64) + `", "read_at": "2026-11-01T00:00:00+00:00"}`)
		// The shipped rules this program does not read yet: the spec is recorded as checked against them at the finalize.
		head := strings.TrimSpace(p.Git("rev-parse", "HEAD"))
		c.Shipped = &work.ShippedCheck{Commit: &head}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return p
}

func strs(v any) []string {
	var out []string
	list, _ := v.([]any)
	for _, item := range list {
		out = append(out, fmt.Sprint(item))
	}
	return out
}

func route(step map[string]any) string {
	return fmt.Sprint(step["action"], step["stop"], step["needs"], step["stage"])
}

func TestEachRuleChangedIsOneFixedLineAndTheRouteIsUnchanged(t *testing.T) {
	// Not parallel: a gh that leaves a mark if anything asks GitHub is put on PATH.
	n := needs()
	n.RulesChanged = rulesChanged(joined.PolicyListing)
	p := looseAnswered(t, n)
	p.Program("gh", `touch "`+p.Path(".gh-was-asked")+`"; exit 1`)

	before := looseNext(p, false)
	if _, ok := digestOf(before)["rules_changed"]; ok {
		t.Fatal("nothing changed, nothing said:", before)
	}
	status := answer(p.Mach("status"))
	row := status["tickets"].([]any)[0].(map[string]any)
	if _, ok := row["rules_changed"]; ok {
		t.Fatal(row)
	}
	if _, ok := status["digest"].(map[string]any)["rules_changed"]; ok {
		t.Fatal(status["digest"])
	}

	p.Write(looseFolderP, `{"revision": 2, "sha256": "`+strings.Repeat("b", 64)+`"}`)
	p.Commit("principles r2")
	p.Write("policies/privacy/policy.md", loosePack(looseStatement1, looseStatement2, "A log line MUST NOT hold an email address."))
	p.Commit("pack")
	p.Write(looseSpec6, looseRenamed(looseEffects(looseFixture(t), "| SLICE-001/FR-01 | replaced | FR-01 | |"), "SLICE-006", "Invite with approval"))
	p.Commit("SLICE-006 shipped")

	after := looseNext(p, false)
	if route(after) != route(before) {
		t.Fatalf("the route changed: %s, then %s", route(before), route(after))
	}
	lines := strs(digestOf(after)["rules_changed"])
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
	status = answer(p.Mach("status"))
	row = status["tickets"].([]any)[0].(map[string]any)
	if !slices.Equal(strs(row["rules_changed"]), lines) || row["action"] != before["action"] {
		t.Fatal(row)
	}
	if got := s(status["digest"].(map[string]any), "rules_changed"); !strings.Contains(got, "changed after "+ticketID+" was answered") {
		t.Fatal(got)
	}
	if c := cellOf(t, p, ticketID); c.Stage != work.SpecReady {
		t.Fatal("flagged only:", c.Stage)
	}
	if p.Exists(".gh-was-asked") {
		t.Fatal("GitHub was asked")
	}
}

func TestAFailureToCheckTheRulesIsSaidAndRoutesNothing(t *testing.T) {
	t.Parallel()
	n := needs()
	listing := joined.PolicyListing
	n.RulesChanged = rulesChanged(func(ctx context.Context, project string) (policies.Listing, error) { return listing(ctx, project) })
	p := looseAnswered(t, n)
	before := looseNext(p, false)

	n.RulesChanged = rulesChanged(func(context.Context, string) (policies.Listing, error) {
		return policies.Listing{}, errors.New("the packs cannot be read")
	})
	p = on(t, p, n)
	after := looseNext(p, false)
	if route(after) != route(before) {
		t.Fatalf("the route changed: %s, then %s", route(before), route(after))
	}
	lines := strs(digestOf(after)["rules_changed"])
	if len(lines) != 1 || !strings.HasPrefix(lines[0], "Whether the policy packs changed since this spec answered them could not be checked (") {
		t.Fatalf("%q", lines)
	}
}
