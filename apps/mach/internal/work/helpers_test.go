package work

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"mach/internal/adr"
	"mach/internal/cli"
	"mach/internal/config"
	"mach/internal/gitx"
	"mach/internal/issues"
	"mach/internal/store"
	"mach/internal/testkit"
	"mach/internal/workspace"
)

// standIns are small stand-ins for what the intent station needs from elsewhere: enough of each to drive its own rules
// in a test. The decision records are the real adr package's, with the default settings; the baseline never stops a plan.
func standIns() Needs {
	return Needs{
		CreateCheckout: func(ctx context.Context, project, repo, branch string, _ time.Time) (workspace.Made, error) {
			if err := gitx.At(project).Do(ctx, "worktree", "add", "-q", "-b", branch, repo); err != nil {
				return workspace.Made{}, err
			}
			return workspace.Made{Checkout: "worktree"}, nil
		},
		CheckSpec: standInCheck,
		ParsePlan: func(_ context.Context, _, text string) ([]PlanTask, map[string][]string, error) {
			var tasks []PlanTask
			touch := map[string][]string{}
			for _, line := range strings.Split(text, "\n") {
				m := planTaskRE.FindStringSubmatch(line)
				if m == nil {
					continue
				}
				var files []string
				for _, f := range regexp.MustCompile("`([^`]+)`").FindAllStringSubmatch(m[3], -1) {
					files = append(files, f[1])
					touch[f[1]] = append(touch[f[1]], m[1])
				}
				tasks = append(tasks, PlanTask{ID: m[1], Kind: m[2], IDs: unique(reqRE.FindAllString(m[3], -1)), Files: files})
			}
			return tasks, touch, nil
		},
		ShippedRules: func(context.Context, string) Shipped { return Shipped{Rules: []ShippedRule{}, Notes: []string{}} },
		RiskFor:      func(context.Context, string, string) (string, string) { return "Low", "" },
		Tracker:      issues.New().OpenCall,
		ADR: ADRNeeds{
			View: func(ctx context.Context, project string, t adr.Ticket) (adr.View, error) {
				return adr.TicketView(ctx, project, config.Default().ADR, t, "")
			},
			BaselineStop: func(context.Context, string, []string) (*adr.Stop, error) { return nil, nil },
			MainListing: func(ctx context.Context, project string) (adr.Listing, error) {
				return adr.MainListing(ctx, project, config.Default().ADR, "")
			},
			NextNumber: func(ctx context.Context, project string) (int, error) {
				return adr.NextNumber(ctx, project, config.Default().ADR)
			},
		},
	}
}

var (
	defRE     = regexp.MustCompile(`\*\*((?:FR|INV|AC)-\d{2,})\*\*`)
	titleRE   = regexp.MustCompile(`(?m)^# (SLICE-\d{3,}): (.+)$`)
	openQRE   = regexp.MustCompile(`Follow up:`)
	actorLine = regexp.MustCompile(`(?m)^- \*\*Actor:\*\* (.+)$`)
)

// standInCheck reads a spec the way the stand-in specs below are written: "# SLICE-NNN: title", IDs defined as **FR-01**,
// an open question as a "Follow up:" line, the actor as "- **Actor:** ...".
func standInCheck(_ context.Context, in SpecInput) ([]Finding, jsontext.Value, error) {
	model := map[string]any{"slice_id": nil, "title": ""}
	var findings []Finding
	if m := titleRE.FindStringSubmatch(in.Text); m != nil {
		model["slice_id"], model["title"] = m[1], m[2]
		for name, text := range in.Others {
			if strings.Contains(text, "# "+m[1]+":") {
				findings = append(findings, Finding{Severity: "error", Line: 1, Rule: "duplicate-slice-id", Message: fmt.Sprintf("%s is already used by %s.", m[1], name)})
			}
		}
	}
	lists := map[string][]map[string]any{"FR": {}, "INV": {}, "AC": {}}
	for _, m := range defRE.FindAllStringSubmatch(in.Text, -1) {
		kind := strings.SplitN(m[1], "-", 2)[0]
		lists[kind] = append(lists[kind], map[string]any{"id": m[1]})
	}
	model["functional_requirements"], model["invariants"], model["scenarios"] = lists["FR"], lists["INV"], lists["AC"]
	if m := actorLine.FindStringSubmatch(in.Text); m != nil {
		model["summary"] = map[string]any{"actor": m[1]}
	}
	questions := []any{}
	if openQRE.MatchString(in.Text) {
		questions = append(questions, "open")
		if in.Ready {
			findings = append(findings, Finding{Severity: "error", Line: 0, Rule: "open-questions", Message: "The spec has open questions."})
		}
	}
	model["open_questions"] = questions
	if strings.Contains(in.Text, "shall ") {
		findings = append(findings, Finding{Severity: "error", Line: 3, Rule: "rfc2119-case", Message: "Write SHALL in capitals."})
	}
	data, err := json.Marshal(model)
	return findings, data, err
}

const testSpec = `# SLICE-001: Invite a teammate by email

## Summary

- **Actor:** Workspace admin

## Functional requirements

- **FR-01** The system SHALL send one invitation.
- **FR-02** The system SHALL refuse a second.
- **INV-01** An invitation belongs to one workspace.
- **AC-01** An admin invites a teammate.

## Open questions

- None.
`

const testIntent = `# Intent: Invite a teammate by email

- **Ticket:** LOCAL-001 (local)
- **Slice:** SLICE-001 at specs/slices/SLICE-001-invite-teammate.md
- **Mode:** Interactive
- **Status:** Ready for contracts

## Why

- **Problem:** Admins cannot add teammates.

## Goal ancestry

- **Goal:** Not stated.

## Constraints

- None.

## Risk

- **Tier:** Medium
- **Reason:** Ordinary product behaviour.

## Deferred work

- None.
`

const testPlan = "# Plan: SLICE-001\n\n- **App type:** web\n- **Risk tier:** Medium\n- **Contracts:** None. This slice changes no boundary.\n- **ADRs:** None.\n\n" +
	"## Contracts\n\n- None.\n\n## Tasks\n\n" +
	"- [ ] T01 [test] Invitation tests `tests/invite_test.py` (FR-01, FR-02, INV-01, AC-01)\n" +
	"- [ ] T02 [impl] Invitation service `app/invite.py` (FR-01, FR-02)\n\n" +
	"## File touch map\n\n| File | Change | Tasks |\n|---|---|---|\n| `app/invite.py` | create | T02 |\n\n## Engineering decisions\n\n- None.\n"

// project is a scratch project whose mach runs the intent station with the stand-ins.
func project(t *testing.T) *testkit.Project {
	t.Helper()
	p := testkit.New(t)
	p.Root = &cli.Command{Name: "mach", Sub: Commands(standIns())}
	return p
}

func fixture(t *testing.T, name string) *testkit.Project {
	t.Helper()
	p := testkit.Fixture(t, name)
	p.Root = &cli.Command{Name: "mach", Sub: Commands(standIns())}
	return p
}

func env(p *testkit.Project) Env {
	return Env{Now: p.Now, Getenv: func(name string) string {
		if v, ok := p.Env[name]; ok {
			return v
		}
		return ""
	}}
}

func ticket(t *testing.T, p *testkit.Project, id string) *Ticket {
	t.Helper()
	tk, err := At(p.Dir, id, env(p))
	if err != nil {
		t.Fatal(err)
	}
	return tk
}

func cellOf(t *testing.T, tk *Ticket) *Cell {
	t.Helper()
	c, err := tk.Cell()
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// answerOf is a command's answer as a map.
func answerOf(r *testkit.Ran) map[string]any {
	r.T.Helper()
	r.OK()
	m := map[string]any{}
	r.Into(&m)
	return m
}

// groom opens LOCAL-001 and writes its spec and intent.md.
func groom(t *testing.T, p *testkit.Project) map[string]any {
	t.Helper()
	info := answerOf(p.Mach("intent", "open", "LOCAL-001", "--title", "Invite teammates"))
	if err := store.WriteFile(filepath.Join(info["specs_dir"].(string), "SLICE-001-invite-teammate.md"), []byte(testSpec), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(info["intent_path"].(string), []byte(testIntent), 0o644); err != nil {
		t.Fatal(err)
	}
	return info
}

func events(t *testing.T, tk *Ticket) []Event { t.Helper(); return tk.Log().Events() }

func types(events []Event) []string {
	var out []string
	for _, e := range events {
		out = append(out, e.Type+" "+e.Station)
	}
	return out
}

var fixedNow = time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)
var ctx0 = context.Background()
