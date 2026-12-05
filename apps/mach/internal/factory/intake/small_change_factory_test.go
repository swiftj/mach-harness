package intake

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"mach/internal/adr"
	"mach/internal/cli"
	"mach/internal/config"
	"mach/internal/factory/intake/specs"
	"mach/internal/issues"
	"mach/internal/issues/rules"
	"mach/internal/slice"
	"mach/internal/station/build"
	"mach/internal/store"
	"mach/internal/testkit"
	"mach/internal/work"
	"mach/internal/workspace"
)

// From 0.38.1's tests/test_small_change_factory.py::IntakeTest, the Factory's side: a slice handed over with its small-change
// record (here through the ready folder) is taken into the ledger with its kind, which is part of the revision's
// identity; dispatch writes the kind into the ticket before the intent station's finalize, which judges and exports it;
// after the plan stopped it, the product manager's new revision (the slice made a full slice) answers the question, and
// the ticket plans again, judged no more. A slice that is not small is handed over as before. The intent station here is
// the real one, its commands run on the same tree as intake's; Product Studio's own side is Studio's.

const smallFolderWhy = `# Intent: Clearer expired invitation message

- **Slice:** SLICE-001 at specs/slices/SLICE-001-expired-invitation-message.md
- **Status:** Ready for approval

## Why

- **Problem:** An invitee with an expired link does not know who to ask.
- **Who it is for:** An invitee.
- **Success looks like:** The invitee asks the right person for a new invitation.

## Goal ancestry

- **Goal:** Teams can work together
- **Epic:** EPIC-001: Team membership
- **Slice:** SLICE-001: An expired link says who to ask.

## Constraints

- None.

## Risk

- **Tier:** Low
- **Reason:** It changes one message.

## Deferred work

- None.
`

const smallFolderPlan = "# Plan: SLICE-001: Clearer expired invitation message\n\n- **App type:** web\n- **Risk tier:** Medium\n" +
	"- **Contracts:** None. This slice changes no boundary.\n- **ADRs:** None.\n\n## Contracts\n\n- None.\n\n## Tasks\n\n" +
	"- [ ] T01 [test] The expired link says who to ask — `tests/test_expired.py` (FR-01, INV-01, AC-01)\n" +
	"- [ ] T02 [impl] The message — `src/auth/login.py` (FR-01, INV-01)\n\n## File touch map\n\n| File | Change | Tasks |\n|------|--------|-------|\n" +
	"| `src/auth/login.py` | change | T02 |\n\n## Engineering decisions\n\n- None.\n"

const smallFixture = "../../testkit/fixtures/small-change/"

func smallFixtureText(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(smallFixture + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// intentStation is the intent station's needs joined to the real packages, as internal/joined joins them, with no
// shipped rules and no tracker but the local one.
func intentStation() work.Needs {
	cfg := config.Default().ADR
	return work.Needs{
		CheckSpec: func(_ context.Context, in work.SpecInput) ([]work.Finding, jsontext.Value, error) {
			findings, model := slice.Analyze(in.Text, in.Name, slice.Options{Others: in.Others, Ready: in.Ready, Principles: in.Principles,
				Shipped: in.Shipped, Policies: in.Packs})
			data, err := json.Marshal(model, json.Deterministic(true))
			return findings, data, err
		},
		CreateCheckout: func(ctx context.Context, project, repo, branch string, now time.Time) (workspace.Made, error) {
			return workspace.CreateCheckout(ctx, project, repo, branch, "", now)
		},
		Settle:    workspace.Settle,
		ParsePlan: build.ParsePlan,
		LanePlan:  build.LanePlan,
		ShippedRules: func(context.Context, string) work.Shipped {
			return work.Shipped{Rules: []work.ShippedRule{}, Notes: []string{}}
		},
		Tracker: issues.New().OpenCall,
		ADR: work.ADRNeeds{
			View: func(ctx context.Context, project string, t adr.Ticket) (adr.View, error) {
				return adr.TicketView(ctx, project, cfg, t, "")
			},
			BaselineStop: func(ctx context.Context, project string, labels []string) (*adr.Stop, error) {
				return adr.BaselineStop(ctx, project, cfg, labels)
			},
			MainListing: func(ctx context.Context, project string) (adr.Listing, error) {
				return adr.MainListing(ctx, project, cfg, "")
			},
			NextNumber: func(ctx context.Context, project string) (int, error) { return adr.NextNumber(ctx, project, cfg) },
		},
	}
}

// withIntentStation is a project whose tree has intake's commands and the intent station's, intake's open and finalize
// being the intent station's commands; main holds the baseline decisions planning needs.
func withIntentStation(t *testing.T) *testkit.Project {
	t.Helper()
	p := testkit.New(t)
	p.Write("docs/adr/0000-test-project-baseline.md", smallFixtureText(t, "docs/adr/0000-test-project-baseline.md"))
	p.Commit("The baseline decisions")
	n := standIns()
	n.OpenTicket = func(c *cli.Call, ticket, title, branch string) (string, string, error) {
		args := []string{"intent", "open", ticket}
		if title != "" {
			args = append(args, "--title", title)
		}
		if branch != "" {
			args = append(args, "--branch", branch)
		}
		r := p.Mach(args...)
		var info struct {
			Workdir    string `json:"workdir"`
			IntentPath string `json:"intent_path"`
		}
		if r.Code != 0 || json.Unmarshal([]byte(r.Stdout), &info) != nil {
			return "", "", errors.New(r.Stdout + r.Stderr)
		}
		return info.Workdir, info.IntentPath, nil
	}
	n.Finalize = func(c *cli.Call, ticket, spec, from string) error {
		if r := p.Mach("intent", "finalize", ticket, "--spec", spec, "--from-studio", from); r.Code != 0 {
			return errors.New(r.Stdout + r.Stderr)
		}
		return nil
	}
	p.Root = &cli.Command{Name: "mach", Sub: append(Commands(n), work.Commands(intentStation())...)}
	return p
}

// smallFolder commits product/ready/SLICE-001/ at revision with the small-change record given (nil: none), as Product
// Studio writes it.
func smallFolder(t *testing.T, p *testkit.Project, revision int, small any) {
	t.Helper()
	spec := smallFixtureText(t, ".factory/worktrees/LOCAL-001/repo/specs/slices/SLICE-001-expired-invitation-message.md")
	record := map[string]any{"schema_version": 1, "slice_id": "SLICE-001", "title": "Clearer expired invitation message", "revision": revision,
		"epic": map[string]string{"epic_id": "EPIC-001", "title": "Team membership"}, "dependencies": []string{},
		"spec_sha256": specs.TextSHA(spec), "why_sha256": specs.TextSHA(smallFolderWhy)}
	if small != nil {
		record["small"] = small
	}
	p.Record("product/ready/SLICE-001/slice.json", record)
	p.Write("product/ready/SLICE-001/spec.md", spec)
	p.Write("product/ready/SLICE-001/why.md", smallFolderWhy)
	p.Commit("Ready SLICE-001")
}

var adjustment = map[string]any{"kind": "small", "change": "adjustment", "shipped_rule": nil, "widened": nil}

func widenedAdjustment(rule any) map[string]any {
	return map[string]any{"kind": "small", "change": "adjustment", "shipped_rule": nil, "widened": map[string]any{"rule": rule, "at": "2026-11-22T10:00:00Z"}}
}

func taken(t *testing.T, p *testkit.Project) (*Report, *Entry) {
	t.Helper()
	var rep Report
	p.Mach("product", "intake").OK().Into(&rep)
	l := open(t, p, standIns())
	return &rep, l.Read().Slices["SLICE-001"]
}

func dispatched(t *testing.T, p *testkit.Project, e *Entry) (string, *work.Cell) {
	t.Helper()
	p.Mach("product", "dispatch", "SLICE-001").OK()
	return *e.TicketID, ticketCell(t, p, *e.TicketID)
}

func ticketCell(t *testing.T, p *testkit.Project, ticket string) *work.Cell {
	t.Helper()
	tk, err := work.At(p.Dir, ticket, work.Env{Now: p.Now, Getenv: func(string) string { return "" }})
	if err != nil {
		t.Fatal(err)
	}
	c, err := tk.Cell()
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func ticketSpecJSON(t *testing.T, p *testkit.Project, ticket string) map[string]any {
	t.Helper()
	var export map[string]any
	if err := store.Read(p.Path(".factory/worktrees", ticket, "spec.json"), &export); err != nil {
		t.Fatal(err)
	}
	return export
}

func checkPlan(t *testing.T, p *testkit.Project, ticket string) map[string]any {
	t.Helper()
	p.Write(".factory/worktrees/"+ticket+"/plan.md", smallFolderPlan)
	got := map[string]any{}
	p.Mach("intent", "check-plan", ticket).OK().Into(&got)
	return got
}

func TestASmallChangeIsTakenInWithItsKindAndComesBackAFullSlice(t *testing.T) {
	t.Parallel()
	p := withIntentStation(t)
	smallFolder(t, p, 1, adjustment)
	rep, entry := taken(t, p)
	if len(rep.Created) != 1 || len(rep.NotAccepted) != 0 {
		t.Fatalf("%+v", rep)
	}
	if !entry.Small.Equal(&rules.Small{Kind: "small", Change: "adjustment"}) {
		t.Fatalf("the ledger's small %+v", entry.Small)
	}
	why, spec := p.Read(entry.Stored+"/why.md"), p.Read(entry.Stored+"/spec.md")
	if entry.Digest != specs.DigestOf(why, spec, "", " kind=small change=adjustment") || entry.Digest == specs.DigestOf(why, spec, "", "") {
		t.Fatal("the kind is not part of the revision's identity")
	}
	ticket, c := dispatched(t, p, entry)
	if c.Stage != work.SpecReady || c.Kind != work.KindSmall || c.Small == nil || c.Small.From != "product-studio" || c.Small.Change != "adjustment" ||
		c.Small.ShippedRule != "" || c.Widened != nil {
		t.Fatalf("%+v", c)
	}
	if ticketSpecJSON(t, p, ticket)["kind"] != work.KindSmall {
		t.Fatal("spec.json has no kind")
	}
	// After the plan: a file in a high-risk area. The slice stops with the product manager's question.
	if got := checkPlan(t, p, ticket); got["status"] != "STOPPED" {
		t.Fatalf("%v", got)
	}
	// The product manager made it a full slice and marked it ready again: a new revision carrying the widening.
	smallFolder(t, p, 2, widenedAdjustment("high-risk-file"))
	rep, entry = taken(t, p)
	if len(rep.Applied) != 1 || *rep.Applied[0].ToRevision != 2 {
		t.Fatalf("%+v", rep)
	}
	c = ticketCell(t, p, ticket)
	if c.Stage != work.SpecReady || c.SpecQuestion != nil || c.Product.RevisionText() != "2" {
		t.Fatalf("%+v", c)
	}
	limits, _ := work.SmallLimits(config.Default())
	if w := c.Widened; w == nil || work.Val(w.Rule) != "high-risk-file" || w.By != "product-studio" || w.Reason != work.SmallSentenceOf("high-risk-file", limits) {
		t.Fatalf("%+v", c.Widened)
	}
	if exported, _ := ticketSpecJSON(t, p, ticket)["widened"].(map[string]any); exported["rule"] != "high-risk-file" || exported["by"] != "product-studio" {
		t.Fatalf("spec.json widened %v", exported)
	}
	if got := checkPlan(t, p, ticket); got["status"] != "PLANNED" {
		t.Fatalf("judged again: %v", got)
	}
}

func TestAWideningReachesTheTicket(t *testing.T) {
	t.Parallel()
	limits, _ := work.SmallLimits(config.Default())
	cases := []struct {
		name        string
		rule        any
		wantRule    string
		reasonWants string
	}{
		{"by a rule", "questions", "questions", work.SmallSentenceOf("questions", limits)},
		{"on the product manager's word", nil, "", "made this small change a full slice"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			p := withIntentStation(t)
			smallFolder(t, p, 1, widenedAdjustment(tc.rule))
			if rep, _ := taken(t, p); len(rep.NotAccepted) != 0 {
				t.Fatalf("%+v", rep.NotAccepted)
			}
			_, entry := taken(t, p)
			_, c := dispatched(t, p, entry)
			w := c.Widened
			if c.Kind != work.KindSmall || w == nil || work.Val(w.Rule) != tc.wantRule || w.By != "product-studio" || !strings.Contains(w.Reason, tc.reasonWants) {
				t.Fatalf("%+v %+v", c, w)
			}
		})
	}
}

func TestAFolderWithASmallChangeRecordOutOfItsFormIsNotAccepted(t *testing.T) {
	t.Parallel()
	for _, small := range []map[string]any{
		{"kind": "small", "change": "fix", "shipped_rule": nil, "widened": nil}, // a fix names its shipped rule
		{"kind": "small", "change": "adjustment", "shipped_rule": nil},          // no "widened"
		{"kind": "small", "change": "adjustment", "shipped_rule": nil, "widened": nil, "note": "x"},
		{"kind": "small", "change": "adjustment", "shipped_rule": nil, "widened": map[string]any{"at": "2026-11-22T10:00:00Z"}},
	} {
		p := withIntentStation(t)
		smallFolder(t, p, 1, small)
		rep, entry := taken(t, p)
		if len(rep.NotAccepted) != 1 || !strings.Contains(rep.NotAccepted[0].Reason, "small-change record") || entry != nil {
			t.Fatalf("%v: %+v", small, rep)
		}
	}
}

func TestASliceThatIsNotSmallIsTakenInAndDispatchedAsBefore(t *testing.T) {
	t.Parallel()
	p := withIntentStation(t)
	smallFolder(t, p, 1, nil)
	_, entry := taken(t, p)
	if entry.Small != nil {
		t.Fatalf("%+v", entry.Small)
	}
	why, spec := p.Read(entry.Stored+"/why.md"), p.Read(entry.Stored+"/spec.md")
	sum := sha256.Sum256([]byte(why + "\x00" + spec))
	if entry.Digest != hex.EncodeToString(sum[:]) {
		t.Fatal("the revision's identity is not what it always was")
	}
	ticket, c := dispatched(t, p, entry)
	if c.Kind != "" || c.Small != nil || c.Widened != nil {
		t.Fatalf("%+v", c)
	}
	export := ticketSpecJSON(t, p, ticket)
	if _, ok := export["kind"]; ok {
		t.Fatalf("%v", export)
	}
	if _, ok := export["widened"]; ok {
		t.Fatalf("%v", export)
	}
}
