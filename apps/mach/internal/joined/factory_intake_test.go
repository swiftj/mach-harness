package joined_test

import (
	"context"
	"encoding/json/jsontext"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mach/internal/factory/intake/specs"
	"mach/internal/factory/supervise"
	"mach/internal/factory/supervise/service"
	"mach/internal/joined"
	"mach/internal/testkit"
	"mach/internal/tree"
)

// Intake's needs joined to the real parts: the belt's next step and its answers about who drives, the intent station's
// check, open and finalize, the supervisor's hand-over, decide's list. Before, pull dispatched nothing (the intent
// station's open and finalize refused under not-joined) and never asked the supervisor.

// noSession is a machine where no Claude Code session can be found: no background Factory can be tied to one.
func noSession() *supervise.System {
	sys := supervise.Machine()
	sys.Procs = func(getenv func(string) string) service.Processes {
		return service.Processes{Self: 100, Getenv: func(string) string { return "" },
			ParentOf:  func(context.Context, int) (int, string, bool) { return 1, "launchd", true },
			CommandOf: func(context.Context, int) string { return "" },
			Alive:     func(int) bool { return false }}
	}
	sys.Launch = func(string, string, string, []string) (int, error) { panic("no execution is launched in a test") }
	sys.StartSupervisor = func(string, string, string, int, string, func(string) string, []string) (int, error) {
		panic("no supervisor is started in a test")
	}
	sys.ManagedSettings = nil
	return &sys
}

// readySlice commits product/ready/<slice>/ on main, as Product Studio writes it, from the slice 0.38.1 took in.
func readySlice(t *testing.T, p *testkit.Project, slice string) {
	t.Helper()
	read := func(name string) string {
		matches, _ := filepath.Glob("../testkit/fixtures/waiting-on-dependency/.factory/intake/received/SLICE-001/*/" + name)
		if len(matches) == 0 {
			t.Fatalf("no %s in the fixture", name)
		}
		data, err := os.ReadFile(matches[0])
		if err != nil {
			t.Fatal(err)
		}
		return strings.ReplaceAll(string(data), "SLICE-001", slice)
	}
	why, spec := read("why.md"), read("spec.md")
	p.Record("product/ready/"+slice+"/slice.json", map[string]any{"schema_version": 1, "slice_id": slice, "title": "Invite a teammate", "revision": 1,
		"epic": map[string]string{"epic_id": "EPIC-001", "title": "Team membership"}, "dependencies": []string{},
		"spec_sha256": specs.TextSHA(spec), "why_sha256": specs.TextSHA(why)})
	p.Write("product/ready/"+slice+"/spec.md", spec)
	p.Write("product/ready/"+slice+"/why.md", why)
}

func pullProject(t *testing.T) *testkit.Project {
	t.Helper()
	p := testkit.New(t)
	p.Record(".factory/config.json", map[string]any{"tickets": map[string]any{"provider": "local"}, "build": map[string]any{"require_audit": false}})
	readySlice(t, p, "SLICE-001")
	p.Commit("Ready one slice")
	p.Root = tree.RootWith(joined.Options{Version: "test", System: noSession()})
	for _, name := range []string{"ISSUE_PROVIDER", "MACH_EXECUTION_ID", "CLAUDECODE", "CLAUDE_PID"} {
		p.Env[name] = ""
	}
	return p
}

type pulled struct {
	Dispatch struct {
		Dispatched []struct {
			SliceID  string `json:"slice_id"`
			TicketID string `json:"ticket_id"`
			Stage    string `json:"stage"`
		} `json:"dispatched"`
		Problem *string `json:"problem"`
	} `json:"dispatch"`
	ForAPerson []struct {
		TicketID string `json:"ticket_id"`
		Needs    string `json:"needs"`
	} `json:"for_a_person"`
	Factory        map[string]any   `json:"factory"`
	Run            []string         `json:"run"`
	WorkflowArgs   map[string]any   `json:"workflow_args"`
	NeedsYou       []jsontext.Value `json:"needs_you"`
	FactoryStarted bool             `json:"factory_started"`
	InWords        []string         `json:"in_words"`
}

// A person's pull takes a ready slice in, checks its why with the intent station, opens its ticket and passes the
// intent station's gate (open, finalize --from-studio), asks the supervisor whether a background Factory can take the
// batch, and, as none can be tied to a session here, runs it in the conversation and says so. It never says work started
// in the background.
func TestAPullDispatchesThroughTheIntentStationAndRunsHere(t *testing.T) {
	t.Parallel()
	p := pullProject(t)
	var rep pulled
	p.Mach("pull").OK().Into(&rep)
	if rep.Dispatch.Problem != nil || len(rep.Dispatch.Dispatched) != 1 || rep.Dispatch.Dispatched[0].Stage != "spec-ready" {
		t.Fatalf("dispatch: %+v", rep.Dispatch)
	}
	ticket := rep.Dispatch.Dispatched[0].TicketID
	if !p.Exists(".factory/worktrees/" + ticket + "/spec.json") {
		t.Fatalf("the intent station did not finalize %s", ticket)
	}
	why, _ := rep.Factory["why_not"].(string)
	// The supervisor's own check says why: here, MACH's belt workflow is not installed in the scratch project.
	if rep.Factory["handed_over"] != false || !strings.Contains(why, "belt workflow is not installed") || rep.FactoryStarted || rep.Factory["execution_running"] != false {
		t.Fatalf("factory: %+v", rep.Factory)
	}
	if !strings.Contains(strings.Join(rep.InWords, "\n"), "This batch runs here, in this conversation. "+why) {
		t.Fatalf("words: %q", rep.InWords)
	}
	// The belt starts with where it runs and the holder it works under (belt_place).
	if len(rep.Run) != 1 || rep.Run[0] != ticket || rep.WorkflowArgs["holder"] == nil || rep.WorkflowArgs["mach"] == nil {
		t.Fatalf("run %v, workflow args %v", rep.Run, rep.WorkflowArgs)
	}
	if rep.NeedsYou == nil {
		t.Fatal("no needs-you list")
	}
	// The next pull reads the ticket's next step from the belt: the project has no accepted baseline decisions, so it
	// waits for a person, and decide's list (needs_you) names it.
	var again pulled
	p.Mach("pull").OK().Into(&again)
	if len(again.ForAPerson) != 1 || again.ForAPerson[0].TicketID != ticket || again.ForAPerson[0].Needs != "adr-baseline" || len(again.NeedsYou) != 1 {
		t.Fatalf("for a person %+v, needs you %d", again.ForAPerson, len(again.NeedsYou))
	}
	// adr baseline lists the tickets the belt holds at the baseline stop.
	var baseline struct {
		TicketsWaiting []string `json:"tickets_waiting"`
	}
	p.Mach("adr", "baseline").OK().Into(&baseline)
	if len(baseline.TicketsWaiting) != 1 || baseline.TicketsWaiting[0] != ticket {
		t.Fatalf("waiting for the baseline: %v", baseline.TicketsWaiting)
	}
}

// A supervised execution the intake ledger does not record may work on no ticket: schedule refuses it (the belt's
// execution_scope), where before it scheduled as for no ticket in particular.
func TestAnExecutionTheLedgerDoesNotRecordIsRefused(t *testing.T) {
	t.Parallel()
	p := fixture(t, "planned")
	p.Env["MACH_EXECUTION_ID"] = "x0123456789ab"
	p.Mach("schedule", "LOCAL-001").Refused("unknown-execution")
}
