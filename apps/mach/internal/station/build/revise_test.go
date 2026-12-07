package build

import (
	"mach/internal/testkit"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mach/internal/store"
	"mach/internal/work"
)

// tests/test_build.py RevisionTest

func TestTwoRevisionsThenTheThirdFailureEscalates(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	f := started(t)
	f.refused("not-revising", "build", "add-task", ticket, "--kind", "impl", "--text", "x")
	if !strings.Contains(f.refused("wrong-stage", "build", "revise", ticket), "starts from a built ticket") {
		t.Fatal("revise before built")
	}
	f.through("T01", "T05")
	f.Mach("build", "finish", ticket).OK()
	findings := filepath.Join(t.TempDir(), "findings.md")
	if err := os.WriteFile(findings, []byte("1. invite() ignores the email.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for loop := 1; loop <= 2; loop++ {
		var r ReviseAnswer
		f.Mach("build", "revise", ticket, "--findings", findings).OK().Into(&r)
		if r.Status != "REVISING" || r.Loop != loop || r.Round != loop+1 || r.RoundsLeft == nil || *r.RoundsLeft != 2-loop {
			t.Fatalf("revise answered %+v", r)
		}
		if !isFile(f.build().File("review-findings-" + string(rune('0'+loop)) + ".md")) {
			t.Fatal("the findings were not copied")
		}
		var added TaskAnswer
		f.Mach("build", "add-task", ticket, "--kind", "docs", "--text", "Explain round (FR-01)", "--file", "README.md").OK().Into(&added)
		if added.Task != "R"+string(rune('0'+loop))+"-T01" {
			t.Fatalf("add-task answered %+v", added)
		}
		f.put(map[string]string{"README.md": "# Sample\n\nRound " + string(rune('0'+loop)) + ".\n"})
		f.Mach("build", "done", ticket, added.Task).OK()
		f.Mach("build", "finish", ticket).OK()
	}
	if !strings.Contains(f.read("plan.md"), "- [x] R2-T01 [docs] Explain round (FR-01) — `README.md`") {
		t.Fatalf("plan.md: %s", f.read("plan.md"))
	}
	var r ReviseAnswer
	f.Mach("build", "revise", ticket).OK().Into(&r)
	if r.Status != "ESCALATE" || f.cell().Stage != work.Blocked {
		t.Fatalf("the third revise answered %+v at %s", r, f.cell().Stage)
	}
	if strings.Contains(strings.ToLower(r.Action), "abandon") {
		t.Fatal("the escalation names abandoning")
	}
	if f.gate("round-limit")["reason_code"] != "round-limit" {
		t.Fatal("the round limit is not logged")
	}
}

// tests/test_carry_on.py (the build station's part): a person carries a stopped ticket on, and the builder revises it.

func TestAStoppedTicketIsCarriedOnThenRevisedWithThePersonsGuidance(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "stopped")
	var carried CarriedAnswer
	f.Mach("build", "carry-on", ticket, "--by", "Dana Smith", "--guidance", "Name the field in the error.").OK().Into(&carried)
	if carried.Status != "CARRIED_ON" || carried.Round != 3 || carried.MaxRounds != 3 || !strings.Contains(carried.Next, "mach build revise LOCAL-001") {
		t.Fatalf("carry-on answered %+v", carried)
	}
	if f.cell().Stage != work.Built {
		t.Fatalf("stage %s after the carry-on", f.cell().Stage)
	}
	exited := f.events("station.exited")
	if last := exited[len(exited)-1].Data; last["outcome"] != "carried-on-by-person" {
		t.Fatalf("station.exited %v", last)
	}
	args := []string{"build", "revise", ticket}
	if carried.Findings != nil {
		path := *carried.Findings
		if !filepath.IsAbs(path) {
			path = f.build().File(path)
		}
		args = append(args, "--findings", path)
	}
	var r ReviseAnswer
	f.Mach(args...).OK().Into(&r)
	if r.Status != "REVISING" || r.Round != 3 || r.MaxRounds != 3 || r.RoundsLeft == nil || *r.RoundsLeft != 0 {
		t.Fatalf("revise answered %+v", r)
	}
	if r.Guidance == nil || !strings.HasSuffix(*r.Guidance, "person-guidance-1.md") || !strings.Contains(r.Next, "Read it first") ||
		!strings.Contains(r.Next, "Keep everything already proven") || r.CarriedOnBy != "Dana Smith" {
		t.Fatalf("revise answered %+v", r)
	}
	if f.cell().Stage != work.Building {
		t.Fatal("the revision did not start")
	}
}

func TestCarryOnIsRefusedWhereNothingStoppedAndInsideAnExecution(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	f := newFixture(t, "stopped")
	f.Env = map[string]string{work.ExecutionEnv: "x0123456789ab"}
	if !strings.Contains(f.refused("unattended", "build", "carry-on", ticket, "--by", "Dana Smith"), "a person's word") {
		t.Fatal("inside an execution")
	}
	f.Env = nil
	g := started(t)
	if !strings.Contains(g.refused("not-stopped", "build", "carry-on", ticket, "--by", "Dana Smith"), "no finished build to carry on yet") {
		t.Fatal("a building ticket")
	}
}

func TestCarryOnWithoutABuildRecordSaysWhatIsMissing(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "stopped")
	if err := os.Remove(f.build().Path); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(f.refused("not-started", "build", "carry-on", ticket, "--by", "Dana Smith"), "build record") {
		t.Fatal("no build record")
	}
}

// tests/test_build_setup.py RevisionTaskIdsTest

func inRevision(t *testing.T) *fixture {
	f := started(t)
	f.through("T01", "T05")
	f.Mach("build", "finish", ticket).OK()
	findings := filepath.Join(t.TempDir(), "findings.md")
	if err := os.WriteFile(findings, []byte("1. invite() ignores the email.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	f.Mach("build", "revise", ticket, "--findings", findings).OK()
	return f
}

func TestAddTaskRefusesAnIDTheSpecDoesNotHave(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	f := inRevision(t)
	words := f.refused("unknown-requirement-id", "build", "add-task", ticket, "--kind", "docs", "--text", "Explain (FR-99, FR-01)", "--file", "README.md")
	if !strings.Contains(words, "names FR-99, which the ticket's spec does not have") || !strings.Contains(words, "The spec's IDs are: AC-01, AC-02, AC-03, FR-01") ||
		!strings.Contains(words, "mach build add-task LOCAL-001") {
		t.Fatalf("the refusal: %s", words)
	}
	if f.build().Record.Task("R1-T01") != nil {
		t.Fatal("the task was added")
	}
	var a TaskAnswer
	f.Mach("build", "add-task", ticket, "--kind", "docs", "--text", "Explain (FR-01)", "--file", "README.md").OK().Into(&a)
	if a.Task != "R1-T01" {
		t.Fatalf("add-task answered %+v", a)
	}
}

func TestEditTaskCorrectsAPendingRevisionTask(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	f := inRevision(t)
	f.Mach("build", "add-task", ticket, "--kind", "docs", "--text", "Explain (FR-01)", "--file", "README.md").OK()
	if !strings.Contains(f.refused("unknown-requirement-id", "build", "edit-task", ticket, "R1-T01", "--text", "Explain who may invite (FR-77)"), "names FR-77") {
		t.Fatal("an unknown ID")
	}
	var a TaskAnswer
	f.Mach("build", "edit-task", ticket, "R1-T01", "--text", "Explain who may invite (FR-02)", "--file", "README.md", "--file", "docs/invite.md").OK().Into(&a)
	if a.Status != "EDITED" || strings.Join(a.IDs, ",") != "FR-02" || strings.Join(a.Files, ",") != "README.md,docs/invite.md" {
		t.Fatalf("edit-task answered %+v", a)
	}
	task := f.build().Record.Task("R1-T01")
	if task.Text != "Explain who may invite (FR-02)" || task.Kind != "docs" {
		t.Fatalf("the task %+v", task)
	}
	plan := f.read("plan.md")
	if !strings.Contains(plan, "- [ ] R1-T01 [docs] Explain who may invite (FR-02) — `README.md`, `docs/invite.md`") || strings.Contains(plan, "Explain (FR-01)") {
		t.Fatalf("plan.md: %s", plan)
	}
	d := f.build().Record.Deviations
	if d[len(d)-1].Type != "task-edited" {
		t.Fatal("the edit is not recorded")
	}
	f.Mach("build", "edit-task", ticket, "R1-T01", "--text", "Explain who may invite (FR-02, FR-03)").OK().Into(&a)
	if strings.Join(a.Files, ",") != "README.md,docs/invite.md" {
		t.Fatalf("with no --file the task did not keep its files: %v", a.Files)
	}
	f.put(map[string]string{"README.md": "# Sample\n\nAdmins invite.\n"})
	f.Mach("build", "done", ticket, "R1-T01").OK()
	words := f.refused("task-started", "build", "edit-task", ticket, "R1-T01", "--text", "Something else (FR-02)")
	if !strings.Contains(words, "has been worked on already") || !strings.Contains(words, "mach build add-task LOCAL-001") {
		t.Fatalf("the refusal: %s", words)
	}
}

func TestEditTaskIsOnlyForRevisionTasks(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	f := inRevision(t)
	if !strings.Contains(f.refused("not-a-revision-task", "build", "edit-task", ticket, "T05", "--text", "x (FR-01)"), "not one added in a revision round") {
		t.Fatal("a plan task")
	}
	f.refused("unknown-task", "build", "edit-task", ticket, "R1-T09", "--text", "x (FR-01)")
}

// The revise of 0.38.1's revising fixture's ticket reads its records: the round is carried on from where it is.
func TestFixtureRevisingCarriesOnItsRevisionTask(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	f := newFixture(t, "revising")
	var next NextAnswer
	f.Mach("build", "next", ticket).OK().Into(&next)
	if next.Task != "R1-T01" {
		t.Fatalf("next answered %+v", next)
	}
	task := f.build().Record.Task("R1-T01")
	files := map[string]string{}
	for _, name := range task.Files {
		files[name] = "# Changed for round 1\n"
	}
	if len(files) == 0 {
		files["README.md"] = "# Changed for round 1\n"
	}
	f.put(files)
	f.Mach("build", "done", ticket, "R1-T01", "--allow-extra", "the fixture's task").OK()
	f.Mach("build", "finish", ticket).OK()
	var r struct {
		ReviewLoop int `json:"review_loop"`
	}
	if err := store.Read(f.build().File("build-report.json"), &r); err != nil || r.ReviewLoop != 1 {
		t.Fatalf("review_loop %d: %v", r.ReviewLoop, err)
	}
}
