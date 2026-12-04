package shape

import (
	"context"
	"os"
	"strings"
	"testing"

	"mach/internal/issues/rules"
	"mach/internal/store"
	"mach/internal/studio/shape/tracker"
)

// goodBrief passes the brief's checker: one outcome, one capability, no shipped rules.
const goodBrief = `# Brief: Faster sign-in

## Problem

People wait a long time to sign in.

## Who has it

Everyone who signs in on a phone.

## Outcomes

- **O-1:** A person signs in with one step.
  - How we would know: nine in ten people sign in within ten seconds by the end of the month.

## Not doing

Changing how passwords work.

## Assumptions

- **A-1:** Most people have their phone with them. (assumed, not confirmed)

## Open questions

None.

## Risks

People without a phone cannot use it.

## What it touches

- Capabilities: Sign-in
- Shipped rules: None.
`

// secondOutcome is goodBrief with a second outcome.
var secondOutcome = strings.Replace(goodBrief, "## Not doing", "- **O-2:** It works offline.\n  - How we would know: sign-in works with no network for nine in ten people within a month.\n\n## Not doing", 1)

func (p *studioProject) writeBrief(id, text string) {
	p.T.Helper()
	p.Write(".factory/studio/draft/product/briefs/"+id+".md", text)
}

func TestAnIdeaGoesFromNewToDecidedAndIsSavedToTheFolder(t *testing.T) {
	t.Parallel()
	p := newStudio(t, nil)
	added := p.answer("idea", "add", "Faster   sign-in")
	idea := added["idea"].(map[string]any)
	if idea["idea_id"] != "IDEA-001" || idea["title"] != "Faster sign-in" || idea["stage"] != "new" || idea["next"].(map[string]any)["kind"] != "explore" {
		t.Fatalf("added %v", idea)
	}
	if out := p.answer("idea", "stage", "IDEA-001", "exploring"); out["changed"] != true {
		t.Fatalf("stage %v", out)
	}
	p.Mach("studio", "idea", "stage", "IDEA-001", "exploring").OK()

	// Go needs a brief that passes its check; Not now does not.
	p.Mach("studio", "verdict", "record", "IDEA-001", "--decision", "go", "--reason", "We want it").Refused("no-brief")
	p.writeBrief("IDEA-001", goodBrief)
	checked := p.answer("brief", "check", "IDEA-001")
	if checked["passes"] != true || checked["revision"].(float64) != 1 || checked["new_revision"] != true || checked["stage"] != "brief" {
		t.Fatalf("check %v", checked)
	}
	if again := p.answer("brief", "check", "IDEA-001"); again["new_revision"] != false {
		t.Fatalf("again %v", again)
	}
	out := p.answer("verdict", "record", "IDEA-001", "--decision", "go", "--reason", "It is what people ask for")
	verdict := out["verdict"].(map[string]any)
	if verdict["decision"] != "go" || verdict["holds"] != true || out["recorded_without_github"] != true || out["stage"] != "decided" {
		t.Fatalf("verdict %v", out)
	}
	// A changed brief makes the verdict stale: the stage goes back.
	p.writeBrief("IDEA-001", secondOutcome)
	again := p.answer("brief", "check", "IDEA-001")
	if again["stage"] != "brief" || again["revision"].(float64) != 2 || again["verdict"].(map[string]any)["stale"] != true {
		t.Fatalf("after change %v", again)
	}
	p.answer("verdict", "record", "IDEA-001", "--decision", "not-now", "--reason", "Later")
	saved := p.answer("idea", "publish", "IDEA-001")
	if saved["saved_to"] != "folder" {
		t.Fatalf("publish %v", saved)
	}
	var folder IdeaFolder
	if err := store.Read(p.Path(".factory/studio/draft/product/ready/IDEAS/IDEA-001/idea.json"), &folder); err != nil {
		t.Fatal(err)
	}
	if folder.Verdict == nil || folder.Verdict.Decision != "not-now" || folder.StateLabel != "mach:idea-not-now" {
		t.Fatalf("folder %+v", folder)
	}
}

func TestAnIdeaIsPublishedAsOneIssueWithItsVerdict(t *testing.T) {
	t.Parallel()
	gh := tracker.NewFake("acme/app", "pm-one")
	p := newStudio(t, gh)
	p.answer("idea", "add", "Faster sign-in")
	p.writeBrief("IDEA-001", goodBrief)
	p.answer("verdict", "record", "IDEA-001", "--decision", "go", "--reason", "Yes")
	out := p.answer("idea", "publish", "IDEA-001")
	if out["saved_to"] != "github" || out["verdict_posted"] != true || out["state_label"] != "mach:idea-go" {
		t.Fatalf("publish %v", out)
	}
	issue := gh.Issue(int(out["issue"].(float64)))
	marker := rules.ParseShapeBody(issue.Body)
	if marker == nil || marker.IdeaID != "IDEA-001" || !marker.Intact || !issue.HasLabel("mach:idea") || !issue.HasLabel("mach:idea-go") {
		t.Fatalf("issue %+v", issue)
	}
	if v := rules.ShapeVerdictsIn(issue.Comments[0].Body); len(v) != 1 || v[0].By != "pm-one" {
		t.Fatalf("verdict comment %+v", v)
	}
	again := p.answer("idea", "publish", "IDEA-001")
	if again["issue"] != out["issue"] || len(issue.Comments) != 1 {
		t.Fatalf("again %v, %d comments", again, len(issue.Comments))
	}
	board := p.answer("idea", "list")
	row := board["ideas"].([]any)[0].(map[string]any)
	if row["github"].(map[string]any)["up_to_date"] != true {
		t.Fatalf("row %v", row)
	}
}

func TestAnIdeaWhoseNumberIsTakenOnGitHubIsRenumberedAndPublished(t *testing.T) {
	t.Parallel()
	gh := tracker.NewFake("acme/app", "pm-one")
	body, err := rules.ShapeIssueBody("IDEA-001", 0, nil, &rules.ShapeSource{Kind: "typed"})
	if err != nil {
		t.Fatal(err)
	}
	gh.Add("IDEA-001: someone else's", body, "open", "mach:idea")
	p := newStudio(t, gh)
	p.answer("idea", "add", "Mine")
	p.writeBrief("IDEA-001", goodBrief)
	out := p.answer("idea", "publish", "IDEA-001")
	if out["idea_id"] != "IDEA-002" || !strings.Contains(out["note"].(string), "IDEA-001 is now IDEA-002") {
		t.Fatalf("publish %v", out)
	}
	if _, err := os.Stat(p.Path(".factory/studio/draft/product/briefs/IDEA-002.md")); err != nil {
		t.Fatal("the brief did not move")
	}
}

func TestSizingNamesTheRouteByTheFixedRule(t *testing.T) {
	t.Parallel()
	zero, one := 0, 1
	cases := []struct {
		outcomes, rules, caps int
		risk                  *int
		small                 int
		want                  string
	}{
		{1, 0, 1, &zero, 1, "small-change"},
		{1, 1, 1, nil, 1, "one-slice"}, // a high-risk count not determined is never read as none
		{1, 1, 1, &one, 1, "one-slice"},
		{1, 4, 1, &zero, 1, "epic"},
		{3, 0, 1, &zero, 1, "epic"},
		{2, 0, 2, &zero, 1, "several-epics"},
	}
	for _, c := range cases {
		if got, why := RouteFor(c.outcomes, c.rules, c.caps, c.risk, c.small); got != c.want || why == "" {
			t.Errorf("%+v: %s", c, got)
		}
	}
	p := newStudio(t, nil)
	p.answer("idea", "add", "Faster sign-in")
	p.Mach("studio", "idea", "size", "IDEA-001").Refused("needs-go")
	p.writeBrief("IDEA-001", goodBrief)
	p.answer("verdict", "record", "IDEA-001", "--decision", "go", "--reason", "Yes")
	out := p.answer("idea", "size", "IDEA-001")
	if out["route"] != "small-change" {
		t.Fatalf("size %v", out)
	}
	ideas, _ := p.studio().Ideas()
	r, _ := ideas.Load("IDEA-001")
	if r.Route == nil || r.Route.Route != "small-change" || r.Route.BriefSHA256 == nil {
		t.Fatalf("route %+v", r.Route)
	}
	if next := p.studio().nextStep(context.Background(), ideas, r, IdeaGitHub{}); next.Kind != "map" {
		t.Fatalf("next %+v", next)
	}
}

func TestAnIdeaRecordNotInItsFormIsRefused(t *testing.T) {
	t.Parallel()
	p := newStudio(t, nil)
	p.answer("idea", "add", "Faster sign-in")
	path := ".factory/studio/draft/product/ideas/IDEA-001.json"
	p.Write(path, strings.Replace(p.Read(path), `"stage": "new"`, `"stage": "maybe"`, 1))
	msg, _ := p.Mach("studio", "idea", "show", "IDEA-001").Refused("not-in-form")
	if !strings.Contains(msg, "stage is one of") {
		t.Fatalf("message %q", msg)
	}
	p.Mach("studio", "idea", "add", "x <!-- y").Refused("not-in-form")
	p.Mach("studio", "idea", "show", "IDEA-1").Refused("not-an-idea")
}

func TestLookbackWaitsForShippedWork(t *testing.T) {
	t.Parallel()
	p := newStudio(t, nil)
	p.answer("idea", "add", "Faster sign-in")
	p.Mach("studio", "lookback", "record", "IDEA-001", "--outcome", "O-1", "--result", "met", "--note", "It is").Refused("not-shaped")
	p.Mach("studio", "lookback", "record", "IDEA-001", "--outcome", "O-1", "--result", "confirmed", "--note", "x").Refused("not-a-result")
}

func TestReplaceIDOnlyReplacesWholeIDs(t *testing.T) {
	t.Parallel()
	got := ReplaceID("IDEA-001 and IDEA-0010 and XIDEA-001 and (IDEA-001)", "IDEA-001", "IDEA-007")
	if got != "IDEA-007 and IDEA-0010 and XIDEA-001 and (IDEA-007)" {
		t.Fatalf("%q", got)
	}
}
