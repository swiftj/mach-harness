package build

import (
	"context"
	"mach/internal/testkit"
	"os"
	"strings"
	"testing"

	"mach/internal/cli"
	"mach/internal/station/build/core"
	"mach/internal/station/build/mainline"
	"mach/internal/station/build/report"
	"mach/internal/work"
)

// tests/test_build.py MessagesTest

func TestAFailingBaselineAfterMainNamesTheReplanNeverAbandoning(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	f := newFixture(t, "planned")
	f.Write("tests/test_main.py", "import unittest\n\nclass M(unittest.TestCase):\n    def test_fails(self):\n        self.fail('main')\n")
	f.Commit("a failing test on main")
	f.audit()
	words := f.refused("baseline-red-after-main", "build", "start", ticket)
	if !strings.Contains(words, "mach intent replan LOCAL-001") || !strings.Contains(words, `start again with --test-cmd "<command>"`) ||
		strings.Contains(strings.SplitN(words, "\n", 2)[0], "bandon") {
		t.Fatalf("the refusal: %s", words)
	}
	if !isFile(f.Path(".factory", "audit-due.json")) {
		t.Fatal("the audit is not marked due")
	}
}

func TestEveryVerbTheSkillNamesIsACommand(t *testing.T) {
	t.Parallel()
	root := Commands(Needs{})[0]
	have := map[string]bool{}
	for _, c := range root.Sub {
		have[c.Name] = true
	}
	for _, name := range []string{"start", "next", "red", "green", "done", "try", "add-task", "edit-task", "revise", "carry-on", "finish", "status",
		"update", "resolve-main", "set-commands", "lint", "format", "remove", "install", "lanes", "lanes-open", "hand-back", "join",
		"lanes-show", "lanes-measure"} {
		if !have[name] {
			t.Errorf("mach build %s is missing", name)
		}
	}
}

// tests/test_build.py PlanParsingTest, through the API the intent station uses.

func TestParsePlanGivesTasksAndTheTouchMap(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "planned")
	tasks, touch, err := ParsePlan(context.Background(), f.Dir, f.read("plan.md")+"\n- [ ] T99 [impl] not a task: outside the Tasks section\n")
	if err != nil {
		t.Fatal(err)
	}
	var shape []string
	for _, task := range tasks {
		shape = append(shape, task.ID+":"+task.Kind)
	}
	if strings.Join(shape, ",") != "T01:test,T02:impl,T03:test,T04:impl,T05:docs" {
		t.Fatalf("tasks %v", shape)
	}
	if strings.Join(tasks[2].Files, ",") != "tests/test_scenarios.py" || strings.Join(tasks[2].IDs, ",") != "AC-01,AC-02,AC-03,FR-06,FR-08,FR-09,INV-03" {
		t.Fatalf("T03 %+v", tasks[2])
	}
	if strings.Join(touch["app/invite.py"], ",") != "T02,T04" {
		t.Fatalf("touch %v", touch)
	}
	plan, err := LanePlan(f.read("plan.md"), tasks, touch)
	if err != nil || plan == nil {
		t.Fatalf("the lane plan: %v %v", plan, err)
	}
}

// tests/test_faster_builder.py WhereTest

func TestTheStartSaysTheBranchAndThatMainIsNotTouched(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "planned")
	said := whereWords(f.build())
	for _, want := range []string{"Building on the branch feature/LOCAL-001", "in the ticket's own folder", "nothing touches the main branch until the merge"} {
		if !strings.Contains(said, want) {
			t.Fatalf("where_words lacks %q: %s", want, said)
		}
	}
	b := f.build()
	b.Info.Branch = nil
	if !strings.Contains(whereWords(b), "no branch of its own") {
		t.Fatal("a ticket without a branch")
	}
	if strings.Contains(said, "main checkout") {
		t.Fatal("main checkout")
	}
}

// tests/test_security_scan.py BuildGateTest

var (
	fakeGitHub = strings.Join([]string{"gh", "p_", "Zq7Lm2Xv9Tc4Rb8Nw1Ks6Jd3Hf5Gy0Pa1Qe2"}, "")
	fakeStripe = strings.Join([]string{"sk", "_live_", "4eC39HqLyjWDarjtT1zdp7dc"}, "")
)

func TestACommitHoldingASecretIsRefusedWithFileLineAndKind(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	f := started(t)
	f.put(map[string]string{"tests/test_invite.py": redTest + "\nFAKE = '" + fakeGitHub + "'\n"})
	words := f.refused("secret-candidate", "build", "red", ticket, "T01")
	if !strings.Contains(words, "tests/test_invite.py:9 (github-token)") || !strings.Contains(words, "Never commit a credential") || strings.Contains(words, fakeGitHub) {
		t.Fatalf("the refusal: %s", words)
	}
	for _, subject := range f.log() {
		if strings.Contains(subject, "T01") {
			t.Fatal("something was committed")
		}
	}
}

func TestNewFilesAndEveryStepAreCheckedForSecrets(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	f := started(t)
	f.through("T01", "T01")
	f.put(map[string]string{"app/invite.py": impl + "\nSTRIPE = '" + fakeStripe + "'\n"})
	if !strings.Contains(f.refused("secret-candidate", "build", "green", ticket, "T02"), "app/invite.py:4 (stripe-live-key)") {
		t.Fatal("a new file's secret")
	}
}

func TestTheNotASecretOverrideIsRecordedWithoutTheValue(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	f := started(t)
	f.put(map[string]string{"tests/test_invite.py": redTest + "\nFAKE = '" + fakeGitHub + "'\n"})
	f.refused("secret-in-reason", "build", "red", ticket, "T01", "--not-a-secret", "it is "+fakeGitHub)
	f.Mach("build", "red", ticket, "T01", "--not-a-secret", "A revoked token kept as a parser fixture; it grants nothing.").OK()
	d := f.commandDeviations("not-a-secret")
	if len(d) != 1 || !strings.Contains(d[0]["detail"].(string), "revoked token") {
		t.Fatalf("deviation %v", d)
	}
	places := d[0]["candidates"].([]any)
	if c := places[0].(map[string]any); c["file"] != "tests/test_invite.py" || c["line"] != float64(9) || c["kind"] != "github-token" {
		t.Fatalf("candidates %v", places)
	}
	f.through("T02", "T05")
	f.Mach("build", "finish", ticket).OK()
	text := f.read("build-report.json")
	r, _, _ := report.Read(f.build().Root())
	if !r.SecretScan.Enabled || len(r.SecretScan.NotASecret) != 1 || strings.Contains(text, fakeGitHub) {
		t.Fatalf("secret_scan %+v", r.SecretScan)
	}
	if !strings.Contains(string(r.SecretScan.NotASecret[0].Candidates[0]), "github-token") {
		t.Fatal("the candidates")
	}
	found := false
	for _, e := range f.events("gate.evaluated") {
		found = found || e.Data["gate"] == "secrets" && e.Data["outcome"] == "override"
	}
	if !found {
		t.Fatal("the override is not logged")
	}
}

func TestTheSecretsGateSwitchedOffLetsItThroughAndTheReportSaysSo(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	f := newFixture(t, "planned")
	f.config(map[string]any{"security": map[string]any{"scan": map[string]any{"enabled": false}}})
	f.Mach("build", "start", ticket).OK()
	f.put(map[string]string{"tests/test_invite.py": redTest + "\nFAKE = '" + fakeGitHub + "'\n"})
	f.Mach("build", "red", ticket, "T01").OK()
	f.through("T02", "T05")
	f.Mach("build", "finish", ticket).OK()
	r, _, _ := report.Read(f.build().Root())
	if r.SecretScan.Enabled || len(r.SecretScan.NotASecret) != 0 {
		t.Fatalf("secret_scan %+v", r.SecretScan)
	}
}

// The API the Factory calls in-process.

func TestTheFactorysCallsReadTheBuild(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "lanes-open")
	o := core.Options{Now: f.Now}
	room, err := Room(context.Background(), f.Dir, ticket, o)
	if err != nil || room.MaxLanes < 1 || room.ClaimLimit < 1 {
		t.Fatalf("room %+v %v", room, err)
	}
	if _, err := Room(context.Background(), f.Dir, "LOCAL-404", o); err == nil {
		t.Fatal("a ticket with no work here has room")
	}
	_ = LanesAtWork(f.build().Root(), 90, f.Now())
	fresh, pace, err := FreshestMain(context.Background(), f.Dir, ticket, mainline.AtUpdate, nil, o)
	if err != nil || fresh.Commit == "" || fresh.Main == "" {
		t.Fatalf("freshest main %+v %v", fresh, err)
	}
	_ = pace
}

func TestStationRunGoesThroughTheCommandsWiring(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	f := started(t)
	st := New(Needs{})
	c := &cli.Call{Context: context.Background(), Project: f.Dir, Env: os.Getenv, Now: f.Now, Dir: f.Dir}
	value, err := st.Run(c, "status", Options{Ticket: ticket})
	if err != nil {
		t.Fatal(err)
	}
	if s, ok := value.(*StatusAnswer); !ok || s.Tasks != 5 || work.Val(s.Next) != "T01" {
		t.Fatalf("status %+v", value)
	}
	if _, err := st.Run(c, "no-such-verb", Options{Ticket: ticket}); err == nil {
		t.Fatal("an unknown verb ran")
	}
	if _, err := st.Run(c, "red", Options{Ticket: ticket, Task: "T01"}); err == nil {
		t.Fatal("a red with no change went through")
	}
	if f.gate("build.red")["reason_code"] != "changed-no-files" {
		t.Fatal("the in-process refusal is not logged")
	}
}
