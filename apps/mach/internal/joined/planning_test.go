package joined_test

import (
	"fmt"
	"mach/internal/testkit"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The contract engineer's stand-ins. The first starts from the plan brief and the skeleton, as the brief for the
// engineer now says; the second ignores both and writes its plan from nothing, as an engineer could before: check-plan
// holds both to the same rules, so either passes.

var skeletonTaskRE = regexp.MustCompile(`^- \[ \] (T\d+) \[(\w+)\]`)

// fillSkeleton is the skeleton with each "<fill: ...>" replaced as an engineer would: a test file per [test] task and a
// module per [impl] task, every file once in the touch map, and None. where nothing applies. No task is changed.
func fillSkeleton(text string) string {
	var out, touch []string
	for _, line := range strings.Split(text, "\n") {
		if m := skeletonTaskRE.FindStringSubmatch(line); m != nil {
			name := strings.ToLower(m[1])
			file := "tests/test_" + name + ".py"
			if m[2] != "test" { // the code, and the task that creates its stubs
				file = "app/" + name + ".py"
			}
			line = strings.Replace(line, "<fill: the test file>", "`"+file+"`", 1)
			line = strings.Replace(line, "<fill: what changes>", "the code it needs", 1)
			line = strings.Replace(line, "<fill: the files it changes>", "`"+file+"`", 1)
			touch = append(touch, fmt.Sprintf("| `%s` | create | %s |", file, m[1]))
		}
		switch {
		case strings.HasPrefix(line, "<fill: for each file"): // the Interfaces section
			line = "`app/invite.py`\n\n```\ndef invite(email): ...\n```"
		case strings.HasPrefix(line, "| <fill: "):
			out = append(out, touch...)
			continue
		case strings.HasPrefix(line, "- **App type:** <fill: "):
			line = "- **App type:** library"
		case strings.HasPrefix(line, "- **Contracts:** <fill: "):
			line = "- **Contracts:** None. This slice changes no boundary."
		case strings.HasPrefix(line, "- <fill: "):
			line = "- None."
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

// ownPlan is a plan an engineer wrote without the skeleton (the planned fixture's).
const ownPlan = "# Plan: SLICE-001: Invite a teammate by email\n\n- **App type:** library\n- **Risk tier:** Medium\n" +
	"- **Contracts:** None. This sample changes no boundary.\n- **ADRs:** None.\n\n## Contracts\n\n- None.\n\n## Tasks\n\n" +
	"- [ ] T01 [test] Table-driven test of rules R1 to R5 — `tests/test_invite.py` (FR-01, FR-02, FR-03, FR-04, FR-05, FR-07, INV-01, INV-02, INV-04)\n" +
	"- [ ] T02 [impl] Invitation service — `app/invite.py` (FR-01, FR-02)\n" +
	"- [ ] T03 [test] Scenarios (AC-01, AC-02, AC-03, FR-06, FR-08, FR-09, INV-03)\n" +
	"- [ ] T04 [impl] Failure handling (FR-06, FR-08)\n\n" +
	"## File touch map\n\n| File | Change | Tasks |\n|------|--------|-------|\n| `tests/test_invite.py` | create | T01 |\n" +
	"| `app/invite.py` | create | T02, T04 |\n| `tests/test_scenarios.py` | create | T03 |\n\n## Engineering decisions\n\n- None.\n"

// planningLine is the digest's line on planning for the ticket, from next.
func planningLine(t *testing.T, b *belt) string {
	t.Helper()
	next := b.ok("next", ticketID)
	digest, _ := next["digest"].(map[string]any)
	lines, _ := digest["time"].([]any)
	for _, l := range lines {
		if s, _ := l.(string); strings.HasPrefix(s, "Planning took ") {
			return s
		}
	}
	t.Fatalf("no planning line in the digest: %v", digest)
	return ""
}

// From the groomed ticket through the real program: the plan step's claim, the plan brief and the skeleton, one plan
// check on the skeleton as it was written (refused for its fill marks only), the stand-in engineer's filled skeleton
// accepted, the time on record, and the build station building from it.
func TestPlanningFromTheSkeletonToTheBuild(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	b := onBelt(t, "groomed")
	b.ok("intent", "claim", ticketID, "plan")
	brief := b.ok("intent", "plan-brief", ticketID)
	engineer, _ := brief["engineer"].(map[string]any)
	if engineer["agent_type"] != "mach-contract-engineer-medium" || engineer["effort"] != "medium" {
		t.Fatalf("%v", brief)
	}
	for _, want := range []string{"## Architecture decisions that apply", "ADR-0000", "Test files:", "## What check-plan holds a plan to"} {
		if !strings.Contains(b.Read(".factory/worktrees/LOCAL-001/plan-brief.md"), want) {
			t.Errorf("the brief does not say %q", want)
		}
	}
	skeleton := b.Read(".factory/worktrees/LOCAL-001/plan.md")
	msg, _ := b.Mach("intent", "check-plan", ticketID).Refused("plan-invalid")
	for _, line := range strings.Split(msg, "\n")[1:] {
		if !strings.Contains(line, "fill in what the plan skeleton left for you") {
			t.Errorf("the untouched skeleton is refused for more than its fill marks: %s", line)
		}
	}
	if err := os.WriteFile(filepath.Join(b.cell, "plan.md"), []byte(fillSkeleton(skeleton)), 0o644); err != nil {
		t.Fatal(err)
	}
	if planned := b.ok("intent", "check-plan", ticketID); planned["status"] != "PLANNED" || planned["tasks"] != float64(9) {
		t.Fatalf("%v", planned)
	}
	if line := planningLine(t, b); !strings.HasSuffix(line, "; the plan check refused 1 time before it passed.") {
		t.Errorf("%s", line)
	}
	b.audit()
	b.ok("build", "start", ticketID)
	if next := b.ok("build", "next", ticketID); !strings.Contains(fmt.Sprint(next), "T01") || !strings.Contains(fmt.Sprint(next), "app/t01.py") { // tests first: the stubs' task
		t.Fatalf("the build does not start from the skeleton's first task: %v", next)
	}
}

// An engineer who ignores the brief and the skeleton still plans: its own plan passes the same check, and planning's
// time is on record from its first plan check.
func TestPlanningWithoutTheSkeleton(t *testing.T) {
	t.Parallel()
	b := onBelt(t, "groomed")
	b.ok("intent", "claim", ticketID, "plan")
	if err := os.WriteFile(filepath.Join(b.cell, "plan.md"), []byte(ownPlan), 0o644); err != nil {
		t.Fatal(err)
	}
	if planned := b.ok("intent", "check-plan", ticketID); planned["status"] != "PLANNED" {
		t.Fatalf("%v", planned)
	}
	if line := planningLine(t, b); !strings.HasSuffix(line, "; the plan check passed the first time.") {
		t.Errorf("%s", line)
	}
	if b.Exists(".factory/worktrees/LOCAL-001/plan-brief.md") {
		t.Error("nothing asked for a brief")
	}
}
