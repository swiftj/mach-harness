package work_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mach/internal/testkit"
	"mach/internal/tree"
	"mach/internal/work"
)

// From 0.38.1's tests/test_diagrams.py PlanTest: a Mermaid diagram in plan.md, and in a proposed ADR the plan names, is held to
// the diagram rules by check-plan; a stereotype in a class diagram is not taken for a placeholder. 0.38.1's groomed
// ticket, through the whole command tree.

const diagramTicket = "LOCAL-001"

// diagramPlan is the plan 0.38.1's planned fixture was checked with.
const diagramPlan = "# Plan: SLICE-001: Invite a teammate by email\n\n- **App type:** library\n- **Risk tier:** Medium\n" +
	"- **Contracts:** None. This sample changes no boundary.\n- **ADRs:** None.\n\n## Contracts\n\n- None.\n\n## Tasks\n\n" +
	"- [ ] T01 [test] Table-driven test of rules R1 to R5 — `tests/test_invite.py` (FR-01, FR-02, FR-03, FR-04, FR-05, FR-07, INV-01, INV-02, INV-04)\n" +
	"- [ ] T02 [impl] Invitation service — `app/invite.py` (FR-01, FR-02)\n" +
	"- [ ] T03 [test] Scenarios (AC-01, AC-02, AC-03, FR-06, FR-08, FR-09, INV-03)\n" +
	"- [ ] T04 [impl] Failure handling (FR-06, FR-08)\n" +
	"- [ ] T05 [docs] Describe invitations in the README (FR-01)\n\n" +
	"## File touch map\n\n| File | Change | Tasks |\n|------|--------|-------|\n| `tests/test_invite.py` | create | T01 |\n" +
	"| `app/invite.py` | create | T02, T04 |\n| `tests/test_scenarios.py` | create | T03 |\n| `README.md` | modify | T05 |\n\n" +
	"## Engineering decisions\n\n- None.\n"

const diagramFlow = "flowchart LR\n  Web[Web app] --> API[Invitations API]\n  API --> Store[(Invitations store)]"

var diagramBlock = "```mermaid\n" + diagramFlow + "\n```\n"

func diagramProject(t *testing.T) *testkit.Project {
	t.Helper()
	p := testkit.Fixture(t, "groomed")
	p.Root = tree.Root("test")
	p.Env["ISSUE_PROVIDER"] = ""
	p.Env["MACH_EXECUTION_ID"] = ""
	p.Mach("intent", "claim", diagramTicket, "plan").OK()
	return p
}

func checkPlan(p *testkit.Project, plan string) *testkit.Ran {
	p.T.Helper()
	p.Write(".factory/worktrees/"+diagramTicket+"/plan.md", plan)
	return p.Mach("intent", "check-plan", diagramTicket)
}

func stageOf(t *testing.T, p *testkit.Project) work.Stage {
	t.Helper()
	tk, err := work.At(p.Dir, diagramTicket, work.Env{Now: p.Now, Getenv: func(string) string { return "" }})
	if err != nil {
		t.Fatal(err)
	}
	c, err := tk.Cell()
	if err != nil {
		t.Fatal(err)
	}
	return c.Stage
}

func TestAPlanWithADiagramPasses(t *testing.T) {
	t.Parallel()
	p := diagramProject(t)
	checkPlan(p, diagramPlan+"\n## How the parts fit\n\n"+diagramBlock).OK()
	if got := stageOf(t, p); got != work.Planned {
		t.Fatalf("%s", got)
	}
}

func TestAPlanWithADiagramOfAnotherKindIsRefusedAndStaysUnplanned(t *testing.T) {
	t.Parallel()
	p := diagramProject(t)
	msg, _ := checkPlan(p, diagramPlan+"\n## Schedule\n\n```mermaid\ngantt\n  title When\n```\n").Refused("plan-invalid")
	if !strings.Contains(msg, "plan.md: the diagram at line") || !strings.Contains(msg, "opens with 'gantt', which is not a kind MACH allows") {
		t.Fatalf("%s", msg)
	}
	if got := stageOf(t, p); got != work.SpecReady {
		t.Fatalf("%s", got)
	}
}

func TestAClassStereotypeInAPlansDiagramIsNotTakenForAPlaceholder(t *testing.T) {
	t.Parallel()
	p := diagramProject(t)
	checkPlan(p, diagramPlan+"\n## Shape\n\n```mermaid\nclassDiagram\n  class Store {\n    <<interface>>\n  }\n```\n").OK()
}

func TestAProposedADRMayCarryADiagramAndABadOneIsRefused(t *testing.T) {
	t.Parallel()
	p := diagramProject(t)
	var drafted map[string]any
	p.Mach("intent", "adr-draft", diagramTicket, "--title", "Keep invitations in one service", "--applies-to", "path:app/**").OK().Into(&drafted)
	file, _ := drafted["file"].(string)
	path := p.Path(".factory", "worktrees", diagramTicket, "repo", filepath.FromSlash(file))
	good, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// The draft's sections are filled in, as the contract engineer does before the plan names it.
	filled := strings.NewReplacer("<!-- What needs deciding, and why now. Two or three sentences. -->", "Invitations are sent from two places today.",
		"<!-- One line per option, the chosen one included. -->", "- One service\n- Two services",
		"<!-- Chosen option, and why it was chosen over the others. -->", "One service, so there is one place to change.",
		"<!-- Good, because ... / Bad, because ... -->", "- Good, because invitations change in one place.").Replace(string(good))
	named := strings.Replace(diagramPlan, "- **ADRs:** None.", "- **ADRs:** "+drafted["id"].(string), 1)
	p.Write(filepath.Join(".factory", "worktrees", diagramTicket, "repo", file), filled+"\n"+strings.Replace(diagramBlock, "flowchart LR", "pie", 1))
	msg, _ := checkPlan(p, named).Refused("plan-invalid")
	if !strings.Contains(msg, file+": the diagram at line") || !strings.Contains(msg, "opens with 'pie'") {
		t.Fatalf("%s", msg)
	}
	p.Write(filepath.Join(".factory", "worktrees", diagramTicket, "repo", file), filled+"\n"+diagramBlock)
	checkPlan(p, named).OK()
	kept := p.Read(filepath.Join(".factory", "worktrees", diagramTicket, "adrs", drafted["id"].(string)+".md"))
	if !strings.Contains(kept, "```mermaid") {
		t.Fatalf("the copy kept with the ticket has no picture:\n%s", kept)
	}
}
