package belt_test

import (
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"mach/internal/cli"
	"mach/internal/factory/belt"
	"mach/internal/store"
	"mach/internal/testkit"
	"mach/internal/work"
)

// The owner's rule of 2026-11-25, from 0.38.1's tests/test_never_blocked.py: a person who names a ticket gets the work, with the
// warnings said first; work the Factory picks by itself never takes anything over; a worker a take-over displaced is
// refused at its next station call.

const execution = "x0123456789ab"

// putClaim writes claim.json as another driver's claim on step, made ago before the project's clock.
func putClaim(p *testkit.Project, step, holder string, ago time.Duration) {
	cell := cellOf(p.T.(*testing.T), p, ticketID)
	at := store.Stamp(p.Now().Add(-ago))
	p.Record(".factory/worktrees/"+ticketID+"/claim.json", map[string]any{"step": step, "stage": string(cell.Stage), "holder": holder,
		"at": at, "renewed_at": at})
}

// withExecution records a started supervised execution of the ticket in the intake ledger.
func withExecution(p *testkit.Project) {
	p.Record(".factory/intake/ledger.json", map[string]any{"schema_version": 2, "slices": map[string]any{},
		"supervisor": map[string]any{"executions": map[string]any{execution: map[string]any{"ticket_id": ticketID, "state": "started"}}}})
}

func plannedWithAudit(t *testing.T, n belt.Needs) *testkit.Project {
	t.Helper()
	p := on(t, testkit.Fixture(t, "planned"), n)
	audit(p)
	return p
}

var clockRE = `(?:\d{4}-\d\d-\d\d )?\d\d:\d\d UTC`

// OneTicketTest E1: naming a ticket takes another worker's step over, with the warning first, and its holder is never shown.
func TestNamingATicketTakesAnotherWorkersStepOverWithAWarning(t *testing.T) {
	t.Parallel()
	p := plannedWithAudit(t, needs())
	other, mine := work.NewHolder(), work.NewHolder()
	putClaim(p, "build", other, 3*time.Minute)
	r := p.Mach("next", ticketID, "--holder", mine, "--by-person").OK()
	step := answer(r)
	if s(step, "action") != "build" || step["stop"] != false {
		t.Fatalf("%v", step)
	}
	warnings := toStrings(step["warnings"])
	want := regexp.MustCompile(`^Another worker was handed the build step for this ticket at ` + clockRE + ` and may still be at work\. ` +
		`You have taken it over; that worker is stopped at its next step\.$`)
	if len(warnings) == 0 || !want.MatchString(warnings[0]) {
		t.Fatalf("warnings %q", warnings)
	}
	if strings.Contains(r.Stdout, other) {
		t.Error("the other worker's holder is shown")
	}
	if cellOf(t, p, ticketID) == nil || s(step["claim"].(map[string]any), "holder") != mine {
		t.Errorf("the step is not claimed for the person: %v", step["claim"])
	}
}

// OneTicketTest E1: without the person's word a look writes nothing, displaces nobody and says how to take the ticket.
func TestALookWithoutThePersonsWordWritesNothing(t *testing.T) {
	t.Parallel()
	p := plannedWithAudit(t, needs())
	putClaim(p, "build", work.NewHolder(), 3*time.Minute)
	before := p.Read(".factory/worktrees/" + ticketID + "/claim.json")
	want := regexp.MustCompile(`^Another worker was handed the build step at ` + clockRE + `\. Say /mach ` + ticketID + ` and MACH takes it over\.$`)
	for _, extra := range [][]string{nil, {"--holder", work.NewHolder()}} {
		step := answer(p.Mach(append([]string{"next", ticketID}, extra...)...))
		if s(step, "action") != "stop" || s(step, "needs") != "worker-in-cell" || !want.MatchString(s(step, "reason")) {
			t.Fatalf("%v: %v", extra, step)
		}
	}
	if p.Read(".factory/worktrees/"+ticketID+"/claim.json") != before {
		t.Error("a look wrote the claim")
	}
	if p.Exists(".factory/worktrees/" + ticketID + "/displaced.json") {
		t.Error("a look displaced someone")
	}
}

// OneTicketTest E1: reading commands never displace anyone and never stop a Factory run.
func TestReadingCommandsNeverDisplaceAnyone(t *testing.T) {
	t.Parallel()
	n := needs()
	n.StopExecution = func(*cli.Call, string, string) ([]string, error) {
		t.Error("a look stopped a Factory run")
		return nil, nil
	}
	p := plannedWithAudit(t, n)
	withExecution(p)
	putClaim(p, "build", belt.ExecutionHolder(execution), time.Minute)
	before := p.Read(".factory/worktrees/" + ticketID + "/claim.json")
	for _, argv := range [][]string{{"next", ticketID}, {"next", ticketID, "--headless"}, {"status"}} {
		p.Mach(argv...).OK()
	}
	if p.Read(".factory/worktrees/"+ticketID+"/claim.json") != before || p.Exists(".factory/worktrees/"+ticketID+"/displaced.json") {
		t.Error("a look changed who holds the work")
	}
}

// OneTicketTest E1: the displaced driver stops at its next step with the words a station says, and naming the ticket
// again for it hands the work back.
func TestTheDisplacedDriverStopsAndAPersonCanTakeItBack(t *testing.T) {
	t.Parallel()
	p := plannedWithAudit(t, needs())
	other, mine := work.NewHolder(), work.NewHolder()
	putClaim(p, "build", other, time.Minute)
	answer(p.Mach("next", ticketID, "--holder", mine, "--by-person"))
	stopped := answer(p.Mach("next", ticketID, "--holder", other))
	if s(stopped, "needs") != "taken-over" || !strings.Contains(s(stopped, "reason"), "This ticket was taken over by a person at") ||
		!strings.Contains(s(stopped, "reason"), "nothing it had not committed is used") {
		t.Fatalf("%v", stopped)
	}
	back := answer(p.Mach("next", ticketID, "--holder", other, "--by-person"))
	if s(back, "action") != "build" || s(back["claim"].(map[string]any), "holder") != other {
		t.Fatalf("naming it again does not hand it back: %v", back)
	}
	if got := answer(p.Mach("next", ticketID, "--holder", mine)); s(got, "needs") != "taken-over" {
		t.Fatalf("the person's own worker was not stopped in turn: %v", got)
	}
}

// OneTicketTest E1: a supervised execution waits for another worker's claim, may not say --by-person, and leaves the
// claim alone; a holder that is an execution's is the Factory's even without the variable.
func TestTheFactoryNeverTakesAStepOver(t *testing.T) {
	t.Parallel()
	p := plannedWithAudit(t, needs())
	other := work.NewHolder()
	withExecution(p)
	putClaim(p, "build", other, time.Minute)
	if got := answer(p.Mach("next", ticketID, "--holder", belt.ExecutionHolder(execution))); s(got, "needs") != "worker-in-cell" {
		t.Fatalf("an execution's holder without the variable took the step: %v", got)
	}
	p.Env["MACH_EXECUTION_ID"] = execution
	if got := answer(p.Mach("next", ticketID, "--holder", work.NewHolder())); s(got, "needs") != "worker-in-cell" {
		t.Fatalf("supervised: %v", got)
	}
	msg, _ := p.Mach("next", ticketID, "--holder", work.NewHolder(), "--by-person").Refused("person-only")
	if !strings.Contains(msg, "supervised Factory execution") {
		t.Errorf("%s", msg)
	}
	if !strings.Contains(p.Read(".factory/worktrees/"+ticketID+"/claim.json"), other) {
		t.Error("the claim changed")
	}
}

// OneTicketTest E1: a supervised execution a person takes over is ended by the supervisor's own stop for that
// execution, and only on the person's word.
func TestATakenOverExecutionIsStoppedByTheSupervisor(t *testing.T) {
	t.Parallel()
	type call struct{ id, reason string }
	var calls []call
	n := needs()
	n.StopExecution = func(_ *cli.Call, id, reason string) ([]string, error) {
		calls = append(calls, call{id, reason})
		return []string{id}, nil
	}
	p := plannedWithAudit(t, n)
	withExecution(p)
	putClaim(p, "build", belt.ExecutionHolder(execution), time.Minute)
	mine := work.NewHolder()
	if got := answer(p.Mach("next", ticketID, "--holder", mine)); s(got, "needs") != "worker-in-cell" || len(calls) != 0 {
		t.Fatalf("without the person's word: %v, stops %v", got, calls)
	}
	step := answer(p.Mach("next", ticketID, "--holder", mine, "--by-person"))
	if len(calls) != 1 || calls[0] != (call{execution, "taken-over"}) {
		t.Fatalf("stops %v", calls)
	}
	if !strings.Contains(strings.Join(toStrings(step["warnings"]), "\n"), "MACH stopped it") {
		t.Errorf("warnings %v", step["warnings"])
	}
	// A stop that fails still leaves the station gates to stop it, and says so.
	q := plannedWithAudit(t, belt.Needs{Build: n.Build, Review: n.Review, Version: "test",
		StopExecution: func(*cli.Call, string, string) ([]string, error) { return nil, errors.New("no supervisor") }})
	withExecution(q)
	putClaim(q, "build", belt.ExecutionHolder(execution), time.Minute)
	said := strings.Join(toStrings(answer(q.Mach("next", ticketID, "--holder", mine, "--by-person"))["warnings"]), "\n")
	if !strings.Contains(said, "every station refuses it at its next call") {
		t.Errorf("%s", said)
	}
}

// OneTicketTest E3: intent claim takes a step over for a person, says how without the word, and a supervised execution
// never takes one over.
func TestIntentClaimTakesOverOnlyOnAPersonsWord(t *testing.T) {
	t.Parallel()
	p := plannedWithAudit(t, needs())
	putClaim(p, "build", work.NewHolder(), time.Minute)
	mine := work.NewHolder()
	_, next := p.Mach("intent", "claim", ticketID, "build", "--holder", mine).Refused("claim-held")
	if !strings.Contains(next, "Say /mach "+ticketID+" and MACH takes it over") {
		t.Errorf("%s", next)
	}
	took := answer(p.Mach("intent", "claim", ticketID, "build", "--holder", mine, "--by-person"))
	if w := toStrings(took["warnings"]); len(w) == 0 || !strings.Contains(w[0], "You have taken it over") {
		t.Fatalf("%v", took)
	}
	putClaim(p, "build", work.NewHolder(), time.Minute)
	p.Env["MACH_EXECUTION_ID"] = execution
	msg, _ := p.Mach("intent", "claim", ticketID, "build", "--holder", mine).Refused("claim-held")
	if !strings.Contains(msg, "a supervised execution never takes a step over") {
		t.Errorf("%s", msg)
	}
	msg, _ = p.Mach("intent", "claim", ticketID, "build", "--holder", mine, "--by-person").Refused("claim-refused")
	if !strings.Contains(msg, "supervised Factory execution") {
		t.Errorf("%s", msg)
	}
}

// OneTicketTest E8: a failure of a ticket a person started before its dependency was merged says so, once.
func TestAFailureSaysOnceItWasStartedBeforeItsDependency(t *testing.T) {
	t.Parallel()
	p := fixture(t, "stopped")
	tk, err := work.At(p.Dir, ticketID, work.Env{Now: p.Now, Getenv: func(string) string { return "" }})
	if err != nil {
		t.Fatal(err)
	}
	plain := s(answer(p.Mach("next", ticketID)), "reason")
	if strings.Contains(plain, "started before") {
		t.Fatalf("%s", plain)
	}
	if _, err := tk.Update(func(c *work.Cell) error { return c.SetExtra("started_before", []string{"#41"}) }); err != nil {
		t.Fatal(err)
	}
	reason := s(answer(p.Mach("next", ticketID)), "reason")
	if strings.Count(reason, "It was started before #41, which it depends on, was merged") != 1 {
		t.Fatalf("%s", reason)
	}
}

// stationReads are a reading command of every station, as a displaced worker might call one.
var stationReads = [][]string{{"build", "status", ticketID}, {"verify", "status", ticketID}, {"review", "status", ticketID},
	{"merge", "status", ticketID}, {"cleanup", "plan", ticketID}, {"intent", "status", ticketID}}

func ticketOf(t *testing.T, p *testkit.Project) *work.Ticket {
	t.Helper()
	tk, err := work.At(p.Dir, ticketID, work.Env{Now: p.Now, Getenv: func(string) string { return "" }})
	if err != nil {
		t.Fatal(err)
	}
	return tk
}

// DisplacedWorkerTest: every station refuses a holder a person's take-over displaced; any other holder, and a call with
// no holder that only reads, passes the gate.
func TestEveryStationRefusesADisplacedHolder(t *testing.T) {
	t.Parallel()
	p := plannedWithAudit(t, needs())
	other, mine := work.NewHolder(), work.NewHolder()
	if err := ticketOf(t, p).Displace([]string{other}, "build", "", "", ""); err != nil {
		t.Fatal(err)
	}
	for _, argv := range stationReads {
		msg, _ := p.Mach(append(argv, "--holder", other)...).Refused("taken-over")
		if !strings.Contains(msg, "This ticket was taken over by a person at") ||
			!strings.Contains(msg, "This worker's part stops here; nothing it had not committed is used.") {
			t.Errorf("%v: %s", argv, msg)
		}
		for _, extra := range [][]string{{"--holder", mine}, nil} {
			if r := p.Mach(append(argv, extra...)...); strings.Contains(r.Stdout+r.Stderr, "taken over by a person") {
				t.Errorf("%v %v was refused: %s", argv, extra, r.Stdout)
			}
		}
	}
}

// DisplacedWorkerTest: while a take-over stands, a call with no holder that changes something is refused, since MACH
// cannot tell it from the worker taken over; reading is never refused.
func TestAHolderlessCallThatChangesSomethingIsRefusedWhileATakeOverStands(t *testing.T) {
	t.Parallel()
	p := plannedWithAudit(t, needs())
	putClaim(p, "build", work.NewHolder(), time.Minute)
	answer(p.Mach("next", ticketID, "--holder", work.NewHolder(), "--by-person"))
	for _, argv := range [][]string{{"build", "start", ticketID}, {"verify", "start", ticketID}, {"review", "start", ticketID},
		{"cleanup", "run", ticketID}, {"intent", "finalize", ticketID}} {
		msg, _ := p.Mach(argv...).Refused("taken-over")
		if !strings.Contains(msg, "this call names no holder, so MACH cannot tell it from the worker taken over") ||
			!strings.Contains(msg, "next "+ticketID+" --by-person --holder new") {
			t.Errorf("%v: %s", argv, msg)
		}
	}
	for _, argv := range stationReads {
		if r := p.Mach(argv...); strings.Contains(r.Stdout+r.Stderr, "names no holder") {
			t.Errorf("%v: a read was refused", argv)
		}
	}
	if !p.Exists(".factory/worktrees/" + ticketID + "/cell.json") {
		t.Fatal("the ticket's folder is gone")
	}
}

// takeBuildOver is the building fixture with another worker's build step taken over by a person; the person's holder.
func takeBuildOver(t *testing.T) (*testkit.Project, string) {
	t.Helper()
	p := on(t, testkit.Fixture(t, "building"), needs())
	putClaim(p, "build", work.NewHolder(), time.Minute)
	mine := work.NewHolder()
	answer(p.Mach("next", ticketID, "--holder", mine, "--by-person"))
	return p, mine
}

// DisplacedWorkerTest: nothing is reset after a take-over; a commit made by hand stays, is said once, and is recorded
// for the reviewers in build.json and build-report.json.
func TestAHandCommitAfterATakeOverStaysAndIsWarnedAboutOnce(t *testing.T) {
	t.Parallel()
	p, mine := takeBuildOver(t)
	repo := p.Path(".factory", "worktrees", ticketID, "repo")
	put(t, p, map[string]string{"late.py": "LATE = 1\n"})
	p.GitIn(repo, "add", "late.py")
	p.GitIn(repo, "commit", "-q", "-m", "a commit made by hand after the take-over")
	late := strings.TrimSpace(p.GitIn(repo, "rev-parse", "HEAD"))
	put(t, p, map[string]string{"half.py": "an uncommitted file\n"})
	p.Record(".factory/worktrees/"+ticketID+"/build-report.json", map[string]any{"review_loop": 0, "deviations": []any{}})
	r := p.Mach("build", "status", ticketID, "--holder", mine)
	said := r.Stdout + r.Stderr
	want := regexp.MustCompile(`1 commit\(s\) were made on this branch outside MACH's stations since the take-over at ` + clockRE + ` \(` + late[:10] +
		`\)\. They are part of this change now: reviewers see them\. If they are not wanted, remove them before the next step\.`)
	if !want.MatchString(said) || strings.Contains(said, "worker taken over") {
		t.Fatalf("%s", said)
	}
	if strings.TrimSpace(p.GitIn(repo, "rev-parse", "HEAD")) != late || !p.Exists(".factory/worktrees/"+ticketID+"/repo/half.py") {
		t.Fatal("something was reset or moved")
	}
	for _, name := range []string{"build.json", "build-report.json"} {
		var rec struct {
			Deviations []struct {
				Type    string   `json:"type"`
				Commits []string `json:"commits"`
			} `json:"deviations"`
		}
		if err := store.Read(p.Path(".factory", "worktrees", ticketID, name), &rec); err != nil {
			t.Fatal(err)
		}
		var outside [][]string
		for _, d := range rec.Deviations {
			if d.Type == "commits-outside-stations" {
				outside = append(outside, d.Commits)
			}
		}
		if len(outside) != 1 || len(outside[0]) != 1 || outside[0][0] != late {
			t.Errorf("%s: %+v", name, rec.Deviations)
		}
	}
	again := p.Mach("build", "status", ticketID, "--holder", mine)
	if strings.Contains(again.Stdout+again.Stderr, "outside MACH's stations") {
		t.Error("said twice")
	}
}

// DisplacedWorkerTest: a merge of main made by hand after a take-over stays, and nothing loops on it.
func TestAMergeOfMainByHandStays(t *testing.T) {
	t.Parallel()
	p, mine := takeBuildOver(t)
	repo := p.Path(".factory", "worktrees", ticketID, "repo")
	p.GitIn(repo, "checkout", "-q", "-b", "side")
	put(t, p, map[string]string{"side.py": "SIDE = 1\n"})
	p.GitIn(repo, "add", "side.py")
	p.GitIn(repo, "commit", "-q", "-m", "on main meanwhile")
	p.GitIn(repo, "checkout", "-q", "-")
	p.GitIn(repo, "merge", "-q", "--no-ff", "-m", "a person merges main by hand", "side")
	merged := strings.TrimSpace(p.GitIn(repo, "rev-parse", "HEAD"))
	for range 2 {
		p.Mach("build", "status", ticketID, "--holder", mine)
		if strings.TrimSpace(p.GitIn(repo, "rev-parse", "HEAD")) != merged {
			t.Fatal("the merge was undone")
		}
	}
}

// DisplacedWorkerTest: a person's take-over of a build keeps the old worker's uncommitted files under a ref, and the
// new worker starts from the last commit.
func TestTheTakeOverOfABuildKeepsTheOldWorkersFilesUnderARef(t *testing.T) {
	t.Parallel()
	p := on(t, testkit.Fixture(t, "building"), needs())
	repo := p.Path(".factory", "worktrees", ticketID, "repo")
	put(t, p, map[string]string{"half.py": "half written\n", "README.md": "changed by the old worker\n"})
	putClaim(p, "build", work.NewHolder(), time.Minute)
	step := answer(p.Mach("next", ticketID, "--holder", work.NewHolder(), "--by-person"))
	ref := "refs/mach/cell-files/" + ticketID + "/taken-over-1"
	if !strings.Contains(strings.Join(toStrings(step["warnings"]), "\n"), ref) {
		t.Fatalf("warnings %v", step["warnings"])
	}
	if got := p.GitIn(repo, "status", "--porcelain"); got != "" {
		t.Fatalf("the working copy is not at its last commit: %q", got)
	}
	if got := p.GitIn(repo, "show", ref+":half.py"); strings.TrimSpace(got) != "half written" {
		t.Fatalf("%q", got)
	}
}

// takeLanesOver is the lanes-open fixture with lane L2 handed to one driver's builders, then taken over by a person's
// driver; the two holders.
func takeLanesOver(t *testing.T) (p *testkit.Project, first, second string) {
	t.Helper()
	p = fixture(t, "lanes-open")
	first, second = work.NewHolder(), work.NewHolder()
	if got := answer(p.Mach("next", ticketID, "--holder", first)); s(got, "action") != "build-lanes" {
		t.Fatalf("%v", got)
	}
	if got := answer(p.Mach("lanes-start", ticketID, "--holder", first)); s(got, "status") != "OPEN" {
		t.Fatalf("the first driver's lanes: %v", got)
	}
	if got := answer(p.Mach("next", ticketID, "--holder", second)); s(got, "needs") != "worker-in-cell" {
		t.Fatalf("without the person's word something was taken: %v", got)
	}
	waiting := answer(p.Mach("lanes-start", ticketID, "--holder", second))
	if s(waiting, "status") != "WAIT" || !strings.Contains(s(waiting, "next"), "Say /mach "+ticketID+" and MACH takes it over") ||
		strings.Contains(s(waiting, "next"), "supervised execution") {
		t.Fatalf("the second driver's wait: %v", waiting)
	}
	taken := answer(p.Mach("next", ticketID, "--holder", second, "--by-person"))
	if s(taken, "action") != "build-lanes" || len(toStrings(taken["warnings"])) == 0 {
		t.Fatalf("the person's take-over: %v", taken)
	}
	if got := answer(p.Mach("lanes-start", ticketID, "--holder", second)); s(got, "status") != "OPEN" {
		t.Fatalf("the person's lanes: %v", got)
	}
	return p, first, second
}

// LanesTest E2: a person takes live lanes over, and the old lane builder stops at its next step.
func TestAPersonTakesLiveLanesOverAndTheOldLaneBuilderStops(t *testing.T) {
	t.Parallel()
	p, first, _ := takeLanesOver(t)
	msg, _ := p.Mach("build", "next", ticketID, "--lane", "L2", "--holder", first).Refused("taken-over")
	if !strings.Contains(msg, "taken over by a person") {
		t.Errorf("%s", msg)
	}
}

// LanesTest E2: the lanes' join after a take-over is a station's commit, stays, and the records agree with the branch.
func TestALanesJoinAfterATakeOverStaysAndTheRecordsAgreeWithTheBranch(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	p, _, second := takeLanesOver(t)
	var next struct {
		Task string `json:"task"`
	}
	p.Mach("build", "next", ticketID, "--lane", "L2", "--holder", second).OK().Into(&next)
	if next.Task != "T04" {
		t.Fatalf("%+v", next)
	}
	p.Write(".factory/worktrees/"+ticketID+"/lanes/L2/repo/app/release.py", "def release():\n    return 'released'\n")
	p.Mach("build", "green", ticketID, "T04", "--holder", second).OK()
	joined := answer(p.Mach("lanes-join", ticketID, "--holder", second))
	if s(joined, "status") != "JOINED" {
		t.Fatalf("%v", joined)
	}
	repo := p.Path(".factory", "worktrees", ticketID, "repo")
	head := strings.TrimSpace(p.GitIn(repo, "rev-parse", "HEAD"))
	r := p.Mach("build", "status", ticketID, "--holder", second)
	if strings.Contains(r.Stdout+r.Stderr, "outside MACH's stations") {
		t.Fatal("the join was taken for a commit made outside the stations")
	}
	if strings.TrimSpace(p.GitIn(repo, "rev-parse", "HEAD")) != head {
		t.Fatal("something was reset")
	}
	var state struct {
		Tasks []struct {
			ID     string  `json:"id"`
			Status string  `json:"status"`
			Commit *string `json:"commit"`
		} `json:"tasks"`
	}
	if err := store.Read(p.Path(".factory", "worktrees", ticketID, "build.json"), &state); err != nil {
		t.Fatal(err)
	}
	for _, task := range state.Tasks {
		if task.Status == "done" && task.Commit != nil && *task.Commit != "" {
			p.GitIn(repo, "merge-base", "--is-ancestor", *task.Commit, "HEAD") // fails the test when it is not on the branch
		}
	}
}

// MeetingPointTest E9: a conflict at the meeting point (a person's merge of a second copy bringing main in) routes to
// the builder's resolve-main step, never back to the merge or to a person.
func TestAConflictAtTheMeetingPointRoutesToTheBuilder(t *testing.T) {
	t.Parallel()
	p := fixture(t, "built")
	tk := ticketOf(t, p)
	main := strings.TrimSpace(p.Git("rev-parse", "HEAD"))
	branch := strings.TrimSpace(p.GitIn(tk.Path("repo"), "rev-parse", "HEAD"))
	if _, err := tk.Update(func(c *work.Cell) error {
		c.MainConflict = &work.MainConflict{During: "meeting", Main: "main", MainCommit: main, MergeWith: main, BranchCommit: branch,
			Files: []string{"app/invite.py"}, Folder: tk.Path("repo"), At: store.Stamp(p.Now())}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"next", ticketID}, {"next", ticketID, "--by-person"}} {
		if step := answer(p.Mach(args...)); s(step, "action") != "resolve-main" {
			t.Fatalf("%v: %v", args, step)
		}
	}
}

// printed is every string a Go file under dirs (from apps/mach/internal) can print or hand an agent: each string literal,
// with a concatenation joined into one and its other operands as {}. Tests and comments are not scanned.
type printedString struct{ where, text string }

func printed(t *testing.T, dirs ...string) []printedString {
	t.Helper()
	var found []printedString
	for _, dir := range dirs {
		root := filepath.Join("..", "..", dir)
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			set := token.NewFileSet()
			file, err := parser.ParseFile(set, path, nil, parser.SkipObjectResolution)
			if err != nil {
				return err
			}
			used := map[*ast.BasicLit]bool{}
			add := func(pos token.Pos, text string) {
				found = append(found, printedString{set.Position(pos).String(), strings.Join(strings.Fields(text), " ")})
			}
			ast.Inspect(file, func(n ast.Node) bool {
				switch x := n.(type) {
				case *ast.ImportSpec, *ast.Field:
					return false // import paths and struct tags are not words
				case *ast.BinaryExpr:
					if x.Op != token.ADD {
						return true
					}
					var parts []string
					literal := false
					var flatten func(e ast.Expr)
					flatten = func(e ast.Expr) {
						switch y := e.(type) {
						case *ast.BinaryExpr:
							if y.Op == token.ADD {
								flatten(y.X)
								flatten(y.Y)
								return
							}
						case *ast.ParenExpr:
							flatten(y.X)
							return
						case *ast.BasicLit:
							if s, err := strconv.Unquote(y.Value); err == nil && y.Kind == token.STRING {
								if !used[y] {
									literal = true
								}
								used[y] = true
								parts = append(parts, s)
								return
							}
						}
						parts = append(parts, "{}")
					}
					flatten(x)
					if literal {
						add(x.Pos(), strings.Join(parts, ""))
					}
				case *ast.BasicLit:
					if x.Kind == token.STRING && !used[x] {
						if s, err := strconv.Unquote(x.Value); err == nil {
							add(x.Pos(), s)
						}
					}
				}
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return found
}

var sentenceEnd = regexp.MustCompile(`([.!?])\s+`)

// skillFiles is a skill's SKILL.md and, for the run skill, the files of its references folder, where each input's
// steps are: the run skill's words are all of them.
func skillFiles(t *testing.T, name string) []string {
	t.Helper()
	dir := filepath.Join("..", "..", "..", "..", "..", "skills", name)
	files := []string{filepath.Join(dir, "SKILL.md")}
	if name == "run" {
		references, _ := filepath.Glob(filepath.Join(dir, "references", "*.md"))
		if len(references) == 0 {
			t.Fatal("the run skill's references were not found")
		}
		files = append(files, references...)
	}
	return files
}

// skillSentences is every sentence of a skill's SKILL.md (and of the run skill's references), with where it is.
func skillSentences(t *testing.T, name string) []printedString {
	t.Helper()
	var out []printedString
	for _, path := range skillFiles(t, name) {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(data), "\n") {
			for _, sentence := range strings.Split(sentenceEnd.ReplaceAllString(line, "$1\x00"), "\x00") {
				out = append(out, printedString{name + "/" + filepath.Base(path) + ":" + strconv.Itoa(i+1), sentence})
			}
		}
	}
	return out
}

// The parts whose words the run, intent, build, merge, cleanup and ticket stations of 0.38.1 printed; decide is
// scanned by StoppedTicketWords alone, as 0.38.1 left decide.py and act.py to their own tests.
var ownWords = []string{"factory/belt", "factory/intake", "factory/supervise", "factory/pickup", "factory/models", "factory/doctor", "work",
	"station/build", "station/merge", "station/cleanup", "issues"}

// WordsTest: no sentence MACH prints or tells its agents to say sends a person to another person, to another
// conversation or computer, makes them wait for someone, or tells them a worker may not be started because someone else
// has the work. The words are 0.38.1's list; each allowed sentence says why it stays.
var (
	sendsElsewhere = regexp.MustCompile(`(?i)\bask the|\bwait for|is left to|that conversation|on their computer|do not start|` +
		`\bask (?:them|him|her|whoever|another|someone|the other)\b|another (?:person|product manager|engineer|pm)\b|` +
		`\bits owner\b|\bleft alone\b|check with|have someone`)
	allowedElsewhere = []string{
		// Words for the very person MACH is talking to, or a rule that names the refusal itself.
		"never ask the person", "ask the person", "never ask the engineer to write mermaid", "ask the engineer, one question at a time",
		"ask the engineer, **one question at a time", "never say you will \"ask the line\"", "ask the script what is next",
		"if a fix needs a business decision, ask the pm", "do not ask the pm to tell you to re-plan", "wait for the person's answer",
		"never refuse because someone else has the work", "the rules that are not about another person",
		"never ask the person to wait, to check with another person, or to have someone release it",
		"never ask the person to wait or to check with someone else", "another person having the work is never a refusal",
		// A worker's own order of work, not another person's hold.
		"a task can only wait for an earlier one", "wait for all of them", "and wait for all.", "you do not start the lanes",
		"do not start stage 2", "do not start anything", "do not try to fix it, and do not start stage 2",
		"then do not start the contract engineer and do not plan it yourself, in either mode",
		// A named owner's decision by design (policy packs), and settings that route a kind of work to a person: not a take-over.
		"waits for its owner", "those wait for an engineer", "changes wait for a person at verification", "tickets above this risk tier wait for a person",
		// A file, a worktree or a lane that is left alone (things, not people).
		"the file is left alone", "that worktree is left alone", "nothing is left to",
		// How a person takes work the Factory's own choice did not take.
		"when the person then names a ticket the pull left alone",
	}
)

func sendsAPersonElsewhere(text string) bool {
	low := strings.ToLower(text)
	allowed := slices.Clone(allowedElsewhere)
	slices.SortFunc(allowed, func(a, b string) int { return len(b) - len(a) }) // the longest first
	for _, phrase := range allowed {
		low = strings.ReplaceAll(low, strings.ToLower(phrase), "")
	}
	return sendsElsewhere.MatchString(low)
}

func TestNoSentenceSendsAPersonElsewhere(t *testing.T) {
	t.Parallel()
	for _, s := range printed(t, ownWords...) {
		if len(s.text) > 25 && sendsAPersonElsewhere(s.text) {
			t.Errorf("%s: %.160s", s.where, s.text)
		}
	}
	for _, name := range []string{"run", "intent", "build"} {
		for _, s := range skillSentences(t, name) {
			if sendsAPersonElsewhere(s.text) {
				t.Errorf("%s: %.160s", s.where, strings.TrimSpace(s.text))
			}
		}
	}
}

// WordsTest: the skills state the rule and keep no refusal for another person's hold.
func TestTheSkillsStateTheRuleAndKeepNoRefusalForAnotherPersonsHold(t *testing.T) {
	t.Parallel()
	// read is the skill's own file, which is always loaded; whole adds the run skill's references.
	read := func(name string) string {
		data, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "..", "skills", name, "SKILL.md"))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	whole := func(name string) string {
		var text strings.Builder
		for _, path := range skillFiles(t, name) {
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			text.Write(data)
		}
		return text.String()
	}
	for _, name := range []string{"run", "intent"} {
		if !strings.Contains(read(name), "A person's request is carried out") {
			t.Errorf("%s does not state the rule", name)
		}
		text := whole(name)
		for _, phrase := range []string{"Do not start a worker", "Never work around a hold", "ask for a yes, and only on that yes dispatch with `--take-over`",
			"You can wait, or tell me to take over"} {
			if strings.Contains(text, phrase) {
				t.Errorf("%s still says %q", name, phrase)
			}
		}
	}
	run := whole("run")
	for _, want := range []string{"never on a look", "`RUN schedule <a> <b> <c> --named`", "A stopped ticket is carried on, never given up.",
		"`carry-on <ticket> [\"<guidance>\"]`"} {
		if !strings.Contains(run, want) {
			t.Errorf("the run skill does not say %q", want)
		}
	}
}

// StoppedTicketWordsTest, the owner's rule of 2026-11-27: no sentence MACH prints, or tells its agents to say, offers
// abandoning a stopped ticket, building its slice again from the start, or the person fixing the branch by hand as the
// way forward. A sentence that forbids it ("Never suggest ...") says the rule.
var (
	givesUp = regexp.MustCompile(`(?i)\bor abandon\b|\bor (?:it is |the ticket is )?abandon(?:s|ed)?\b|\babandon(?:s|ing)? (?:the ticket|it) (?:and|or)\b|\bthe ticket is abandoned\b|` +
		`\bfrom scratch\b|\brebuild(?:s|ing)? the slice\b|\b(?:start|build)(?:s|ing)? (?:it |the slice |the ticket )?(?:over|again from the start)\b|` +
		`\bfix(?:es|ing)? (?:it|the branch|the code) by hand\b|\bonly be abandoned\b|\bthe line will not run it again\b|` +
		`\bescalated, not built again\b|\bwill not be built again\b|\bcannot be raised\b`)
	// A slice that changed while its work was in the line is not a stopped ticket: the engineer chooses between the two
	// revisions. A lane join that put nothing on the branch starts again from its own fork point: nothing done is undone.
	allowedGivingUp = []string{"an engineer decides whether to finish the work in progress or abandon it and start again",
		"finish the work in progress (the new revision is taken once it ships), or abandon it with the cleanup station",
		"the engineer either lets it finish", "the join starts over from the fork point"}
)

func offersGivingUp(text string) bool {
	low := strings.ToLower(strings.Join(strings.Fields(text), " "))
	if regexp.MustCompile(`\bnever\b`).MatchString(low) {
		return false
	}
	for _, phrase := range allowedGivingUp {
		if strings.Contains(low, phrase) {
			return false
		}
	}
	return givesUp.MatchString(low)
}

func TestNoSentenceOffersGivingAStoppedTicketUp(t *testing.T) {
	t.Parallel()
	for _, s := range printed(t, append(slices.Clone(ownWords), "factory/decide", "station/review", "station/verify")...) {
		if offersGivingUp(s.text) {
			t.Errorf("%s: %.160s", s.where, s.text)
		}
	}
	for _, name := range []string{"run", "build", "review", "verify", "cleanup"} {
		for _, s := range skillSentences(t, name) {
			if offersGivingUp(s.text) {
				t.Errorf("%s: %.160s", s.where, strings.TrimSpace(s.text))
			}
		}
	}
}
