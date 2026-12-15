package intake

import (
	"context"
	"encoding/json/jsontext"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"mach/internal/cli"
	"mach/internal/store"
	"mach/internal/testkit"
	"mach/internal/work"
)

// `mach pull`, from 0.38.1 tests/test_mach_pull.py (RulesTest, LineTest, HandOverTest's pull side) and
// 0.38.1's tests/test_pull_runs_here.py (the pull side of ManagedSettingsTest and WorkingFactoryTest, ParkedTicketTest,
// ParkedHandOverTest, TheRequestsScenarioTest). The Python fixture's slices are GitHub issues; here they are ready
// folders, which intake takes in the same way with a local ticket each. Intake's neighbours are stand-ins that follow
// their contracts: the intent station's open (a cell at "interview") and finalize (the cell at "spec-ready"), the
// routing sheet's next step (read from the cell), decide's list and the supervisor's hand-over (supervise.HandOver).

// pullHand stands in for supervise.HandOver as pull uses it. why "" lets the batch go to the Factory.
type pullHand struct {
	why       string
	here      bool // this pull's --here, as supervise.HandOver is made with it
	executing []string
	cameBack  []string
	cannot    string
	reowned   []string
	took      int
	carried   int
}

func (h *pullHand) Ready() string {
	if h.here {
		return "You asked for this batch to run here (--here)."
	}
	return h.why
}
func (h *pullHand) Take() error   { h.took++; return nil }
func (h *pullHand) Owner() string { return "supervisor" }
func (h *pullHand) Authorize(*Plan) (bool, string) {
	return true, "a person's pull on this machine, for the supervisor"
}
func (h *pullHand) Reown(s []string) error { h.reowned = append(h.reowned, s...); return nil }
func (h *pullHand) CarryOn() map[string]any {
	h.carried++
	return map[string]any{"supervisor": "started", "pid": 4321, "lifetime": "session"}
}
func (h *pullHand) Running() map[string]any { return nil }
func (h *pullHand) CannotStart() string     { return h.cannot }
func (h *pullHand) CameBack() []string      { out := h.cameBack; h.cameBack = nil; return out }
func (h *pullHand) Executing() []string     { return h.executing }
func (h *pullHand) FirstTime() bool         { return h.took == 1 && h.carried == 1 }
func (h *pullHand) Lifted() string          { return "" }

type pullWorld struct {
	t     *testing.T
	p     *testkit.Project
	n     *Needs
	hand  *pullHand // nil: no background Factory is joined, and every batch runs here
	steps map[string]Step
	needs []jsontext.Value
}

// newPullWorld is a project with maxParallel places and the stand-in neighbours.
func newPullWorld(t *testing.T, maxParallel int) *pullWorld {
	t.Helper()
	w := &pullWorld{t: t, p: testkit.New(t), steps: map[string]Step{}}
	w.settings(map[string]any{"max_parallel": maxParallel})
	n := standIns()
	n.OpenTicket = func(c *cli.Call, ticket, title, branch string) (string, string, error) {
		dir := store.In(c.Project).Ticket(ticket)
		if !isFile(filepath.Join(dir, "cell.json")) {
			if branch == "" {
				branch = "feature/" + ticket
			}
			w.p.Git("branch", branch)
			if err := store.Write(filepath.Join(dir, "cell.json"), map[string]any{"ticket_id": ticket, "title": title, "mode": "interactive",
				"stage": "interview", "isolation": "worktree", "branch": branch, "slice_id": nil, "spec_path": nil, "risk": "Medium", "app_type": nil,
				"contracts": []string{}, "created_at": store.Stamp(c.Now())}); err != nil {
				return "", "", err
			}
		}
		return filepath.Join(dir, "repo"), filepath.Join(dir, "intent.md"), nil
	}
	n.Finalize = func(c *cli.Call, ticket, spec, from string) error {
		return w.setCell(ticket, map[string]any{"stage": "spec-ready", "slice_id": from})
	}
	// The routing sheet's next step, read from the cell (0.38.1 run.py next_step, as far as pull reads it).
	n.NextStep = func(_ context.Context, project, ticket string, _ bool) Step {
		if s, ok := w.steps[ticket]; ok {
			return s
		}
		c := w.cell(ticket)
		stage, _ := c["stage"].(string)
		switch stage {
		case "awaiting-human":
			return Step{Action: "stop", Stop: true, Needs: "human-approval", Reason: "The review panel approved, and a person must approve before merge.", Stage: stage}
		case "integrated", "cleaned":
			return Step{Action: "stop", Stop: true, Needs: "nothing", Reason: "Done.", Stage: stage}
		case "spec-ready":
			return Step{Action: "plan", Stage: stage}
		}
		return Step{Action: "build", Stage: stage}
	}
	n.NeedsYou = func(*cli.Call) []jsontext.Value { return w.needs }
	n.HandOver = func(_ *cli.Call, _ *Line, here bool) HandOver {
		if w.hand == nil {
			return nil
		}
		w.hand.here = here
		return w.hand
	}
	w.n = n
	w.p.Root = tree(n)
	return w
}

func (w *pullWorld) settings(factory map[string]any) {
	w.p.Record(".factory/config.json", map[string]any{"tickets": map[string]any{"provider": "local"}, "factory": factory})
}

// ready marks slices ready, each a folder committed on main.
func (w *pullWorld) ready(deps map[string][]string, slicesReady ...string) {
	for _, s := range slicesReady {
		readyFolder(w.t, w.p, s, nonNil(deps[s]))
	}
	w.p.Commit("Ready " + strings.Join(slicesReady, ", "))
}

func (w *pullWorld) pull(args ...string) PullReport {
	w.t.Helper()
	var rep PullReport
	w.p.Mach(append([]string{"pull"}, args...)...).OK().Into(&rep)
	return rep
}

func (w *pullWorld) cell(ticket string) map[string]any {
	var c map[string]any
	_ = store.Read(w.p.Path(".factory/worktrees", ticket, "cell.json"), &c)
	return c
}

func (w *pullWorld) setCell(ticket string, fields map[string]any) error {
	path := w.p.Path(".factory/worktrees", ticket, "cell.json")
	var c map[string]any
	if err := store.Read(path, &c); err != nil {
		return err
	}
	for k, v := range fields {
		c[k] = v
	}
	return store.Write(path, c)
}

// inLine puts a ticket in the line: planned, with its risk tier and a plan touching files.
func (w *pullWorld) inLine(ticket, risk string, files ...string) {
	w.t.Helper()
	if err := w.setCell(ticket, map[string]any{"stage": "planned", "risk": risk}); err != nil {
		w.t.Fatal(err)
	}
	w.p.Write(".factory/worktrees/"+ticket+"/plan.md", schedulePlan(files...))
}

func (w *pullWorld) ticketOf(slice string) string {
	led := open(w.t, w.p, standIns()).Read()
	if e := led.Slices[slice]; e != nil {
		return e.Ticket()
	}
	return ""
}

func (w *pullWorld) owners() map[string]string {
	out := map[string]string{}
	for k, e := range open(w.t, w.p, standIns()).Read().Slices {
		out[k] = deref(e.Owner)
	}
	return out
}

func (w *pullWorld) scheduled() int {
	if !w.p.Exists(".factory/intake/events.jsonl") {
		return 0
	}
	return strings.Count(w.p.Read(".factory/intake/events.jsonl"), `"type":"work.scheduled"`)
}

func (w *pullWorld) ticket(id string) *work.Ticket {
	t, err := work.At(w.p.Dir, id, work.Env{Now: w.p.Now, Getenv: func(string) string { return "" }})
	if err != nil {
		w.t.Fatal(err)
	}
	return t
}

func startedHow(r PullReport, how string) []string {
	out := []string{}
	for _, s := range r.StartNow {
		if how == "" || s.How == how {
			out = append(out, deref(s.TicketID))
		}
	}
	return out
}

func waiting(r PullReport) map[string]Wait {
	out := map[string]Wait{}
	for _, w := range r.Waits {
		out[deref(w.SliceID)] = w
	}
	return out
}

// claimsAStart is whether the words say work has started in the background (the owner's rule: only while an execution
// runs).
func claimsAStart(r PullReport) bool {
	text := strings.Join(r.InWords, " ")
	return strings.Contains(text, "has started") || strings.Contains(text, "carries on in the background")
}

func runsHereLines(r PullReport) []string {
	var out []string
	for _, l := range r.InWords {
		if strings.HasPrefix(l, runsHere) {
			out = append(out, l)
		}
	}
	return out
}

// ---- RulesTest ----

func TestAPullHoldsADependencyThatIsNotMerged(t *testing.T) {
	t.Parallel()
	w := newPullWorld(t, 3)
	w.ready(map[string][]string{"SLICE-002": {"SLICE-001"}}, "SLICE-001", "SLICE-002")
	rep := w.pull()
	if got := startedHow(rep, "dispatched"); !slices.Equal(got, []string{w.ticketOf("SLICE-001")}) {
		t.Fatalf("dispatched %v", got)
	}
	second := waiting(rep)["SLICE-002"]
	if second.Rule != "blocked" || !slices.Equal(second.After, []string{"SLICE-001"}) || second.InThisRun || !strings.Contains(second.Why, "SLICE-001") {
		t.Fatalf("%+v", second)
	}
}

func TestTheHighRiskCeilingHoldsATicketInTheLineForLaterInThisRun(t *testing.T) {
	t.Parallel()
	w := newPullWorld(t, 3)
	w.settings(map[string]any{"max_parallel": 3, "max_parallel_high": 1}) // the default is 3: this project allows one
	w.ready(nil, "SLICE-001", "SLICE-002")
	w.pull()
	a, b := w.ticketOf("SLICE-001"), w.ticketOf("SLICE-002")
	w.inLine(a, "High", "a.py")
	w.inLine(b, "High", "b.py")
	rep := w.pull()
	if got := startedHow(rep, "carried on"); !slices.Equal(got, []string{a}) {
		t.Fatalf("carried on %v", got)
	}
	held := waiting(rep)["SLICE-002"]
	if held.Rule != "high-risk" || !slices.Equal(held.After, []string{a}) || !held.InThisRun {
		t.Fatalf("%+v", held)
	}
	if !slices.Equal(rep.Run, []string{a, b}) {
		t.Fatalf("run %v", rep.Run)
	}
}

// The owner changed this from 0.38.1, which counted a ticket with no risk tier yet as High: such a ticket takes an
// ordinary place in the schedule, and does not wait for the High-risk place.
func TestATicketWithNoRiskTierYetTakesAnOrdinaryPlaceAsTheOwnerChangedIt(t *testing.T) {
	t.Parallel()
	w := newPullWorld(t, 3)
	w.settings(map[string]any{"max_parallel": 3, "max_parallel_high": 1})
	w.ready(nil, "SLICE-001", "SLICE-002")
	w.pull()
	a, b := w.ticketOf("SLICE-001"), w.ticketOf("SLICE-002")
	w.inLine(a, "High", "a.py")
	w.inLine(b, "High", "b.py")
	if err := w.setCell(b, map[string]any{"risk": nil}); err != nil {
		t.Fatal(err)
	}
	rep := w.pull()
	if got := startedHow(rep, "carried on"); !slices.Equal(got, []string{a, b}) {
		t.Fatalf("a ticket with no tier yet must start beside the High one: %v %+v", got, rep.Waits)
	}
}

func TestFilesInCommonHoldATicketInThePull(t *testing.T) {
	t.Parallel()
	w := newPullWorld(t, 3)
	w.ready(nil, "SLICE-001", "SLICE-002")
	w.pull()
	a, b := w.ticketOf("SLICE-001"), w.ticketOf("SLICE-002")
	w.inLine(a, "Medium", "app/x.py")
	w.inLine(b, "Medium", "app/x.py", "app/y.py")
	rep := w.pull()
	held := waiting(rep)["SLICE-002"]
	if held.Rule != "overlap" || !strings.Contains(held.Why, a) || !strings.Contains(held.Why, "app/x.py") {
		t.Fatalf("%+v", held)
	}
	if !slices.Equal(rep.Run, []string{a, b}) {
		t.Fatalf("run %v", rep.Run)
	}
}

func TestAClaimedTicketIsLeftToItsWorker(t *testing.T) {
	t.Parallel()
	w := newPullWorld(t, 3)
	w.ready(nil, "SLICE-001", "SLICE-002")
	w.pull()
	a, b := w.ticketOf("SLICE-001"), w.ticketOf("SLICE-002")
	if _, err := w.ticket(a).Take("plan", work.NewHolder(), 90, false); err != nil {
		t.Fatal(err)
	}
	rep := w.pull()
	held := waiting(rep)["SLICE-001"]
	if held.Rule != "claimed" || held.InThisRun {
		t.Fatalf("the pull's own choice leaves it alone: %+v", held)
	}
	if !strings.Contains(held.Then, "/mach "+a) {
		t.Fatalf("it says how a person takes it, by naming it: %q", held.Then)
	}
	if !slices.Equal(rep.Run, []string{b}) {
		t.Fatalf("run %v", rep.Run)
	}
}

func TestANotAcceptedSliceIsReportedAndNeverBuilt(t *testing.T) {
	t.Parallel()
	w := newPullWorld(t, 3)
	readyFolder(t, w.p, "SLICE-001", []string{})
	readyFolder(t, w.p, "SLICE-002", []string{})
	w.p.Write("product/ready/SLICE-001/spec.md", w.p.Read("product/ready/SLICE-001/spec.md")+"\nEdited after approval.\n")
	w.p.Commit("Ready two, one edited")
	rep := w.pull()
	if len(rep.NotAccepted) != 1 || deref(rep.NotAccepted[0].SliceID) != "SLICE-001" || rep.NotAccepted[0].Reason == "" {
		t.Fatalf("%+v", rep.NotAccepted)
	}
	if !slices.ContainsFunc(rep.InWords, func(l string) bool { return strings.HasPrefix(l, "Not accepted, never built: ") }) {
		t.Fatalf("%v", rep.InWords)
	}
	good := w.ticketOf("SLICE-002")
	if !slices.Equal(rep.Run, []string{good}) || w.ticketOf("SLICE-001") != "" {
		t.Fatalf("run %v", rep.Run)
	}
}

// ---- LineTest ----

func TestARepeatedPullTakesNothingInTwiceAndDispatchesNothingTwice(t *testing.T) {
	t.Parallel()
	w := newPullWorld(t, 3)
	w.ready(nil, "SLICE-001", "SLICE-002")
	first := w.pull()
	a, b := w.ticketOf("SLICE-001"), w.ticketOf("SLICE-002")
	if got := startedHow(first, "dispatched"); !slices.Equal(got, []string{a, b}) {
		t.Fatalf("%v", got)
	}
	again := w.pull()
	if len(again.TakenIn.Created) != 0 || len(startedHow(again, "dispatched")) != 0 || !slices.Equal(startedHow(again, "carried on"), []string{a, b}) {
		t.Fatalf("%+v", again)
	}
	if !slices.Equal(again.Run, []string{a, b}) || w.scheduled() != 2 {
		t.Fatalf("run %v, %d work.scheduled", again.Run, w.scheduled())
	}
}

func TestTicketsInTheLineCountAgainstTheCeilingAndNewWorkWaits(t *testing.T) {
	t.Parallel()
	w := newPullWorld(t, 2)
	w.ready(nil, "SLICE-001", "SLICE-002")
	w.pull()
	w.ready(nil, "SLICE-003")
	rep := w.pull()
	a, b := w.ticketOf("SLICE-001"), w.ticketOf("SLICE-002")
	if !slices.Equal(startedHow(rep, "carried on"), []string{a, b}) || len(startedHow(rep, "dispatched")) != 0 {
		t.Fatalf("%+v", rep.StartNow)
	}
	if waiting(rep)["SLICE-003"].Rule != "ceiling" {
		t.Fatalf("%+v", rep.Waits)
	}
}

func TestTicketsStoppedForAPersonAreListedNotStarted(t *testing.T) {
	t.Parallel()
	w := newPullWorld(t, 3)
	w.ready(nil, "SLICE-001", "SLICE-002")
	w.pull()
	a, b := w.ticketOf("SLICE-001"), w.ticketOf("SLICE-002")
	if err := w.setCell(a, map[string]any{"stage": "awaiting-human"}); err != nil {
		t.Fatal(err)
	}
	w.needs = []jsontext.Value{jsontext.Value(fmt.Sprintf(`{"ticket_id":%q}`, a))}
	rep := w.pull()
	if len(rep.ForAPerson) != 1 {
		t.Fatalf("%+v", rep.ForAPerson)
	}
	f := rep.ForAPerson[0]
	if deref(f.TicketID) != a || deref(f.SliceID) != "SLICE-001" || f.Needs != "human-approval" || f.Why == "" {
		t.Fatalf("%+v", f)
	}
	if !slices.Equal(rep.Run, []string{b}) {
		t.Fatalf("run %v", rep.Run)
	}
	// "Needs you" is decide's own list, and the report leads with its count.
	if len(rep.NeedsYou) != 1 || !strings.HasPrefix(rep.InWords[0], "Needs you: 1.") {
		t.Fatalf("%v %v", rep.NeedsYou, rep.InWords)
	}
}

func TestAnyStopIsAPersonsEvenOneThisVersionDoesNotKnow(t *testing.T) {
	t.Parallel()
	w := newPullWorld(t, 3)
	w.ready(nil, "SLICE-001", "SLICE-002")
	w.pull()
	a, b := w.ticketOf("SLICE-001"), w.ticketOf("SLICE-002")
	w.steps[a] = Step{Action: "stop", Stop: true, Needs: "adr-baseline", Reason: "Planning waits for the architecture decisions this project requires.", Stage: "spec-ready"}
	rep := w.pull()
	if len(rep.ForAPerson) != 1 || deref(rep.ForAPerson[0].TicketID) != a || rep.ForAPerson[0].Needs != "adr-baseline" ||
		rep.ForAPerson[0].Why != "Planning waits for the architecture decisions this project requires." {
		t.Fatalf("%+v", rep.ForAPerson)
	}
	if !slices.Equal(rep.Run, []string{b}) {
		t.Fatalf("run %v", rep.Run)
	}
}

func TestFinishedTicketsAreLeftAlone(t *testing.T) {
	t.Parallel()
	w := newPullWorld(t, 3)
	w.ready(nil, "SLICE-001")
	w.pull()
	a := w.ticketOf("SLICE-001")
	w.steps[a] = Step{Action: "stop", Stop: true, Needs: "nothing", Reason: "Done.", Stage: "cleaned"}
	// What the cleanup station records once the work is merged: the slice integrated.
	l := open(t, w.p, standIns())
	led := l.Read()
	led.Slices["SLICE-001"].Integrated = &Integrated{Commit: ptr(w.p.Git("rev-parse", "HEAD"))}
	if err := store.Write(l.LedgerPath(), led); err != nil {
		t.Fatal(err)
	}
	rep := w.pull()
	if len(rep.Run) != 0 || len(rep.ForAPerson) != 0 || len(rep.Waits) != 0 {
		t.Fatalf("%+v", rep)
	}
}

// ---- HandOverTest, pull's side ----

func TestAHandedOverBatchIsTheFactorysAndNothingIsSaidToRunYet(t *testing.T) {
	t.Parallel()
	w := newPullWorld(t, 3)
	w.hand = &pullHand{}
	w.ready(nil, "SLICE-001", "SLICE-002")
	rep := w.pull()
	a, b := w.ticketOf("SLICE-001"), w.ticketOf("SLICE-002")
	f := rep.Factory
	if f["handed_over"] != true || f["supervisor"] != "started" || fmt.Sprint(f["tickets"]) != fmt.Sprint([]any{a, b}) || f["why_not"] != nil {
		t.Fatalf("%v", f)
	}
	// A supervisor started a moment ago runs no execution yet, so nothing is said to have started (0.37.0).
	if !rep.FirstTime || rep.FactoryStarted || len(rep.Run) != 0 || f["execution_running"] != false || claimsAStart(rep) {
		t.Fatalf("%+v", rep)
	}
	for _, s := range rep.StartNow {
		if s.By != "factory" {
			t.Fatalf("%+v", rep.StartNow)
		}
	}
	if !strings.HasPrefix(rep.InWords[0], "The Factory has "+a+" and "+b+".") || rep.InWords[1] != firstTime {
		t.Fatalf("%v", rep.InWords)
	}
	if got := w.owners(); got["SLICE-001"] != "supervisor" || got["SLICE-002"] != "supervisor" {
		t.Fatalf("dispatched for the supervisor: %v", got)
	}
	// The next pull says nothing of a first time and carries the same tickets on through the supervisor.
	again := w.pull()
	if again.FirstTime || again.Factory["handed_over"] != true || fmt.Sprint(again.Factory["tickets"]) != fmt.Sprint([]any{a, b}) || len(again.Run) != 0 {
		t.Fatalf("%+v", again)
	}
	if !slices.Equal(w.hand.reowned, []string{"SLICE-001", "SLICE-002"}) {
		t.Fatalf("the tickets in the line are given to the supervisor: %v", w.hand.reowned)
	}
}

func TestWorkIsSaidToHaveStartedOnlyWhileAnExecutionRuns(t *testing.T) {
	t.Parallel()
	w := newPullWorld(t, 3)
	w.hand = &pullHand{}
	w.ready(nil, "SLICE-001")
	w.pull()
	a := w.ticketOf("SLICE-001")
	w.hand.executing = []string{a}
	rep := w.pull()
	if fmt.Sprint(rep.Factory["executing"]) != fmt.Sprint([]any{a}) || rep.Factory["execution_running"] != true || !rep.FactoryStarted ||
		!strings.Contains(rep.InWords[0], a) {
		t.Fatalf("%+v", rep)
	}
	w.hand.executing = nil
	rep = w.pull()
	if rep.Factory["execution_running"] != false || rep.FactoryStarted || claimsAStart(rep) {
		t.Fatalf("%+v", rep)
	}
}

func TestWhenNoBackgroundFactoryCanRunTheBatchRunsHere(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name string
		hand *pullHand
		why  string
	}{
		{"no Factory joined", nil, "MACH runs this batch here"},
		{"no session", &pullHand{why: "MACH could not find this Claude Code session to tie a background Factory to it."}, "Claude Code session"},
		{"managed settings", &pullHand{why: "This organization's managed settings switch off --plugin-dir (disableSideloadFlags in /x).",
			cannot: "managed-settings"}, "disableSideloadFlags"},
		{"supervisor not allowed", &pullHand{why: "This project does not allow a supervisor: factory.supervisor is false in .factory/config.json."}, "factory.supervisor is false"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			w := newPullWorld(t, 3)
			w.hand = c.hand
			w.ready(nil, "SLICE-001", "SLICE-002", "SLICE-003")
			rep := w.pull()
			tickets := []string{w.ticketOf("SLICE-001"), w.ticketOf("SLICE-002"), w.ticketOf("SLICE-003")}
			if rep.Factory["handed_over"] != false || rep.Factory["supervisor"] != "none" || !slices.Equal(rep.Run, tickets) ||
				fmt.Sprint(rep.WorkflowArgs["tickets"]) != fmt.Sprint(tickets) {
				t.Fatalf("%+v", rep)
			}
			for _, s := range rep.StartNow {
				if s.How != "dispatched" || s.By != "here" {
					t.Fatalf("%+v", rep.StartNow)
				}
			}
			why, _ := rep.Factory["why_not"].(string)
			lines := runsHereLines(rep)
			if !strings.Contains(why, c.why) || len(lines) != 1 || lines[0] != runsHere+" "+why || strings.Contains(why, "/mach") {
				t.Fatalf("the one line about where the work runs, naming no other command: %q %v", why, rep.InWords)
			}
			if rep.FactoryStarted || rep.Factory["execution_running"] != false || claimsAStart(rep) {
				t.Fatalf("%+v", rep)
			}
			for _, owner := range w.owners() {
				if owner != Engineer {
					t.Fatalf("dispatched by the person's command: %v", w.owners())
				}
			}
			if c.hand != nil && (c.hand.took != 0 || c.hand.carried != 0) {
				t.Fatalf("nothing turned on for a Factory that cannot run: %+v", c.hand)
			}
			if c.hand != nil && c.hand.cannot != "" && rep.Factory["cannot_start"] != c.hand.cannot {
				t.Fatalf("%v", rep.Factory)
			}
		})
	}
}

func TestTicketsTheFactoryGaveBackAreSaidOnceAndRunHere(t *testing.T) {
	t.Parallel()
	w := newPullWorld(t, 3)
	w.ready(nil, "SLICE-001", "SLICE-002")
	w.pull("--here")
	a, b := w.ticketOf("SLICE-001"), w.ticketOf("SLICE-002")
	w.hand = &pullHand{why: "This Claude Code does not offer --restricted, which every Factory execution needs.", cannot: "execution", cameBack: []string{a, b}}
	rep := w.pull()
	if rep.Factory["handed_over"] != false || !slices.Equal(rep.Run, []string{a, b}) || fmt.Sprint(rep.Factory["came_back"]) != fmt.Sprint([]any{a, b}) ||
		len(runsHereLines(rep)) != 1 {
		t.Fatalf("%+v", rep)
	}
	if _, said := w.pull().Factory["came_back"]; said {
		t.Fatal("said once")
	}
}

func TestHereAndAClaimedTicketStayWithTheEngineer(t *testing.T) {
	t.Parallel()
	w := newPullWorld(t, 3)
	w.hand = &pullHand{why: "You asked for this batch to run here (--here)."}
	w.ready(nil, "SLICE-001", "SLICE-002")
	here := w.pull("--here")
	a, b := w.ticketOf("SLICE-001"), w.ticketOf("SLICE-002")
	if here.Factory["handed_over"] != false || !slices.Equal(here.Run, []string{a, b}) || !slices.Contains(here.InWords, runsHere+" You asked for this batch to run here (--here).") {
		t.Fatalf("%+v", here)
	}
	if got := w.owners(); got["SLICE-001"] != Engineer || got["SLICE-002"] != Engineer || w.hand.took != 0 {
		t.Fatalf("%v", got)
	}
	// A worker is on the first now: the next pull gives only the second to the supervisor.
	if _, err := w.ticket(a).Take("plan", work.NewHolder(), 90, false); err != nil {
		t.Fatal(err)
	}
	w.hand.why = ""
	rep := w.pull()
	if rep.Factory["handed_over"] != true || fmt.Sprint(rep.Factory["tickets"]) != fmt.Sprint([]any{b}) || !slices.Equal(w.hand.reowned, []string{"SLICE-002"}) {
		t.Fatalf("%+v %v", rep.Factory, w.hand.reowned)
	}
	if !strings.Contains(waiting(rep)["SLICE-001"].Then, "is not taken by this pull; say /mach "+a) {
		t.Fatalf("%+v", waiting(rep)["SLICE-001"])
	}
}

func TestAnEngineersOwnTicketStaysInTheConversation(t *testing.T) {
	t.Parallel()
	w := newPullWorld(t, 3)
	w.hand = &pullHand{}
	w.ready(nil, "SLICE-001")
	w.pull()
	a := w.ticketOf("SLICE-001")
	w.p.Record(".factory/worktrees/LOCAL-900/cell.json", map[string]any{"ticket_id": "LOCAL-900", "stage": "planned", "risk": "Low"})
	w.p.Write(".factory/worktrees/LOCAL-900/plan.md", schedulePlan("own.py"))
	rep := w.pull()
	if fmt.Sprint(rep.Factory["tickets"]) != fmt.Sprint([]any{a}) || !slices.Equal(rep.Run, []string{"LOCAL-900"}) ||
		!slices.Contains(rep.InWords, "To run here: LOCAL-900.") {
		t.Fatalf("%+v", rep)
	}
}

// ---- ParkedTicketTest, ParkedHandOverTest, TheRequestsScenarioTest ----

func (w *pullWorld) park(ticket string) {
	w.t.Helper()
	if _, err := w.ticket(ticket).Park("Dana Smith", "It needs the production identity service, which we get at release.", "terminal", ""); err != nil {
		w.t.Fatal(err)
	}
}

func (w *pullWorld) cellAndBranch(ticket string) (string, string) {
	cell := w.p.Read(".factory/worktrees/" + ticket + "/cell.json")
	branch, _ := w.cell(ticket)["branch"].(string)
	return cell, w.p.Git("rev-parse", "--verify", "--quiet", "refs/heads/"+branch)
}

func TestAParkedTicketTakesNoPlaceAndIsNeverStarted(t *testing.T) {
	t.Parallel()
	w := newPullWorld(t, 1)
	w.ready(nil, "SLICE-001", "SLICE-002")
	rep := w.pull()
	first := w.ticketOf("SLICE-001")
	if !slices.Equal(rep.Run, []string{first}) || waiting(rep)["SLICE-002"].Rule != "ceiling" {
		t.Fatalf("%+v", rep)
	}
	w.park(first)
	keptCell, keptHead := w.cellAndBranch(first)
	for range 2 { // any number of pulls
		rep = w.pull()
		if slices.Contains(rep.Run, first) || slices.Contains(startedHow(rep, ""), first) ||
			slices.ContainsFunc(rep.ForAPerson, func(f ForAPerson) bool { return deref(f.TicketID) == first }) {
			t.Fatalf("a parked ticket is never started: %+v", rep)
		}
		if len(rep.Parked) != 1 {
			t.Fatalf("%+v", rep.Parked)
		}
		p := rep.Parked[0]
		if p.TicketID != first || deref(p.SliceID) != "SLICE-001" || p.By != "Dana Smith" || p.At == "" ||
			p.Why != "It needs the production identity service, which we get at release." || !strings.Contains(p.Then, "/mach "+first) {
			t.Fatalf("%+v", p)
		}
		if c, h := w.cellAndBranch(first); c != keptCell || h != keptHead {
			t.Fatal("its work is kept as it is")
		}
	}
	// It took no place: the one place went to the next slice.
	second := w.ticketOf("SLICE-002")
	if !slices.Contains(startedHow(rep, ""), second) {
		t.Fatalf("%+v", rep.StartNow)
	}
	if !slices.ContainsFunc(rep.InWords, func(l string) bool { return strings.HasPrefix(l, "Parked, not started: ") }) {
		t.Fatalf("%v", rep.InWords)
	}
	plan := planOf(t, w.p)
	if plan.Limits["active"] != 1 || len(plan.Parked) != 1 || deref(plan.Parked[0].TicketID) != first || slices.Contains(plan.NeedsPerson, "SLICE-001") ||
		slices.ContainsFunc(plan.Runnable, func(r Runnable) bool { return deref(r.TicketID) == first }) {
		t.Fatalf("%+v", plan)
	}
}

func TestASliceThatDependsOnAParkedTicketSaysSo(t *testing.T) {
	t.Parallel()
	w := newPullWorld(t, 3)
	w.ready(nil, "SLICE-001")
	w.pull()
	first := w.ticketOf("SLICE-001")
	w.park(first)
	w.ready(map[string][]string{"SLICE-002": {"SLICE-001"}}, "SLICE-002")
	rep := w.pull()
	wait := waiting(rep)["SLICE-002"]
	if wait.Rule != "blocked" || !strings.Contains(wait.Why, "parked") || strings.Contains(wait.Why, "now active") {
		t.Fatalf("%+v", wait)
	}
	if row := planOf(t, w.p).Row("SLICE-002"); row.DependsOn[0].State != "parked" {
		t.Fatalf("%+v", row.DependsOn)
	}
}

func TestDispatchReadyLeavesAParkedTicketAlone(t *testing.T) {
	t.Parallel()
	w := newPullWorld(t, 1)
	w.ready(nil, "SLICE-001", "SLICE-002")
	w.pull()
	w.park(w.ticketOf("SLICE-001"))
	var done DispatchResult
	w.p.Mach("product", "dispatch", "--ready").OK().Into(&done)
	second := w.ticketOf("SLICE-002")
	if len(done.Dispatched) != 1 || done.Dispatched[0].TicketID != second {
		t.Fatalf("the parked ticket takes no place and is not dispatched again: %+v", done)
	}
}

func TestAParkedTicketIsNeverHandedToTheFactory(t *testing.T) {
	t.Parallel()
	w := newPullWorld(t, 3)
	w.hand = &pullHand{}
	w.ready(nil, "SLICE-001", "SLICE-002")
	w.pull("--here")
	first, second := w.ticketOf("SLICE-001"), w.ticketOf("SLICE-002")
	w.park(first)
	rep := w.pull()
	if fmt.Sprint(rep.Factory["tickets"]) != fmt.Sprint([]any{second}) || slices.Contains(w.hand.reowned, "SLICE-001") {
		t.Fatalf("%+v %v", rep.Factory, w.hand.reowned)
	}
	if w.owners()["SLICE-001"] != Engineer || len(rep.Parked) != 1 || rep.Parked[0].TicketID != first {
		t.Fatalf("its owner is left as it was: %v %+v", w.owners(), rep.Parked)
	}
}

// The scenario with no record written by hand: a person parks a ticket with the ticket's own park, real pulls leave it
// exactly as it is and give its place to the next slice, and naming it (the schedule a person's start asks) carries it
// on. The unpark itself is the routing sheet's fresh start (work.Ticket.Unpark, how "named").
func TestParkPullPullThenNameIt(t *testing.T) {
	t.Parallel()
	w := newPullWorld(t, 1)
	w.ready(nil, "SLICE-001", "SLICE-002")
	rep := w.pull()
	first := w.ticketOf("SLICE-001")
	if !slices.Equal(rep.Run, []string{first}) {
		t.Fatalf("%+v", rep)
	}
	w.park(first)
	keptCell, keptHead := w.cellAndBranch(first)
	for range 2 {
		rep = w.pull()
		if slices.Contains(rep.Run, first) || len(rep.Parked) != 1 || rep.Parked[0].TicketID != first {
			t.Fatalf("%+v", rep)
		}
		if c, h := w.cellAndBranch(first); c != keptCell || h != keptHead {
			t.Fatal("its work is kept as it is")
		}
	}
	if second := w.ticketOf("SLICE-002"); !slices.Contains(rep.Run, second) {
		t.Fatalf("the parked ticket's place went to the next slice: %v", rep.Run)
	}
	// Naming it: the schedule starts it with the warning that naming unparks it, and the fresh start unparks it.
	var named struct {
		Start []struct {
			TicketID string `json:"ticket_id"`
		} `json:"start"`
		Warnings []string `json:"warnings"`
	}
	w.p.Mach("schedule", first, "--named").OK().Into(&named)
	if len(named.Start) != 1 || named.Start[0].TicketID != first || !slices.ContainsFunc(named.Warnings, func(s string) bool { return strings.Contains(s, "unparks") }) {
		t.Fatalf("%+v", named)
	}
	if _, err := w.ticket(first).Unpark("Dana Smith", "terminal", "named"); err != nil {
		t.Fatal(err)
	}
	if _, parked := w.cell(first)["parked"]; parked {
		t.Fatalf("%v", w.cell(first))
	}
	if rep := w.pull(); len(rep.Parked) != 0 {
		t.Fatalf("%+v", rep.Parked)
	}
}

// landHere merges a ticket's branch onto main as the merge station does with merge.method "local".
func landHere(p *testkit.Project, ticket string) {
	p.Git("checkout", "--quiet", "-B", "landed-"+ticket)
	p.Write("landed-"+ticket+".txt", ticket+"\n")
	p.Commit("Work on " + ticket)
	p.Git("checkout", "--quiet", "main")
	p.Git("merge", "--quiet", "--no-ff", "-m", "Merge "+ticket+": A change", "landed-"+ticket)
}

func TestAPullSaysOnceWhichMergedTicketsAreOnlyOnThisComputer(t *testing.T) {
	t.Parallel()
	w := newPullWorld(t, 2)
	w.p.Git("remote", "add", "origin", "git@github.com:acme/widgets.git")
	w.p.Git("update-ref", "refs/remotes/origin/main", "HEAD")
	rep := w.pull()
	if rep.Unpushed != nil {
		t.Fatalf("%+v", rep.Unpushed)
	}
	landHere(w.p, "13")
	landHere(w.p, "16")
	rep = w.pull()
	if rep.Unpushed == nil || !slices.Equal(rep.Unpushed.Tickets, []string{"13", "16"}) {
		t.Fatalf("%+v", rep.Unpushed)
	}
	said := 0
	for _, line := range rep.InWords {
		if strings.HasPrefix(line, "2 merged tickets (13, 16) are on main on this computer and not on GitHub.") {
			said++
		}
	}
	if said != 1 {
		t.Fatalf("%q", rep.InWords)
	}
}
