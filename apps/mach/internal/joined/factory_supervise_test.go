package joined_test

import (
	"context"
	"encoding/json/v2"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"mach/internal/factory/supervise"
	"mach/internal/factory/supervise/policy"
	"mach/internal/factory/supervise/service"
	"mach/internal/joined"
	"mach/internal/testkit"
	"mach/internal/tree"
)

// The supervisor's needs joined to the real parts: the intake line (its ledger's supervisor section, its lock and its
// event log), the belt's next step, the schedule's rule, the pick-up rules and the managed settings. Before, every
// command that needed the line refused or said "Product intake is not part of this program yet."

// machine is a stand-in computer for the supervisor: no Claude Code session, and executions that exist only in the test.
type machine struct {
	mu       sync.Mutex
	launched []string
}

func (m *machine) system() *supervise.System {
	sys := supervise.Machine()
	sys.Policy = policy.Machine{Host: func() string { return "test-machine" }, UID: os.Getuid}
	sys.Procs = func(func(string) string) service.Processes {
		return service.Processes{Self: 100, Getenv: func(string) string { return "" },
			ParentOf:  func(context.Context, int) (int, string, bool) { return 1, "launchd", true },
			CommandOf: func(context.Context, int) string { return "" },
			Alive:     func(int) bool { return false }}
	}
	sys.Launch = func(_, id, _ string, _ []string) (int, error) {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.launched = append(m.launched, id)
		return 0, os.ErrPermission // nothing is started in a test
	}
	sys.StartSupervisor = func(string, string, string, int, string, func(string) string, []string) (int, error) {
		return 0, os.ErrPermission
	}
	sys.ManagedSettings = nil
	return &sys
}

// enabledFactory is the factory-enabled fixture (three slices taken in and handed to the Factory by one pull) with the
// authorization written for this machine and folder, as a person's start writes it.
func enabledFactory(t *testing.T) (*testkit.Project, *machine) {
	t.Helper()
	p := testkit.Fixture(t, "factory-enabled")
	m := &machine{}
	sys := m.system()
	p.Root = tree.RootWith(joined.Options{Version: "test", System: sys})
	for _, name := range []string{"ISSUE_PROVIDER", "MACH_EXECUTION_ID", "CLAUDECODE", "CLAUDE_PID"} {
		p.Env[name] = ""
	}
	merge := true
	r, err := policy.Build(sys.Policy, p.Dir, policy.Request{Autonomy: "supervised", AllowMerge: &merge}, "Dana Test", "claude", "main", "", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := policy.Save(context.Background(), p.Dir, r); err != nil {
		t.Fatal(err)
	}
	return p, m
}

type event struct {
	Type     string         `json:"type"`
	Source   string         `json:"source"`
	TicketID *string        `json:"ticket_id"`
	Data     map[string]any `json:"data"`
}

func events(t *testing.T, p *testkit.Project) []event {
	t.Helper()
	var out []event
	for _, line := range strings.Split(strings.TrimSpace(p.Read(".factory/intake/events.jsonl")), "\n") {
		var e event
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			t.Fatal(err)
		}
		out = append(out, e)
	}
	return out
}

// factory status reads the intake line: the plan, as the supervisor sees it, is there.
func TestFactoryStatusReadsTheIntakeLine(t *testing.T) {
	t.Parallel()
	p, _ := enabledFactory(t)
	var s struct {
		Factory string `json:"factory"`
		Plan    *struct {
			Counts map[string]int `json:"counts"`
		} `json:"plan"`
	}
	p.Mach("factory", "status").OK().Into(&s)
	if s.Factory != "supervised" || s.Plan == nil || s.Plan.Counts["active"] != 3 {
		t.Fatalf("%+v %+v", s, s.Plan)
	}
}

// A person's pause is written to the intake event log by the engineer, through intake's own lock and log, in order
// after the events 0.38.1 wrote.
func TestAPauseIsWrittenToTheIntakeLog(t *testing.T) {
	t.Parallel()
	p, _ := enabledFactory(t)
	before := len(events(t, p))
	p.Mach("factory", "pause").OK()
	all := events(t, p)
	if len(all) != before+1 || all[before].Type != "factory.paused" || all[before].Source != "engineer" {
		t.Fatalf("%+v", all[before:])
	}
}

// One supervisor pass works through the real line: it reconciles, plans, and asks the belt each ticket's next step;
// what it does is recorded in the ledger's supervisor section and the intake event log, by the supervisor.
func TestASupervisorPassWorksThroughTheLine(t *testing.T) {
	t.Parallel()
	p, m := enabledFactory(t)
	before := len(events(t, p))
	var pass struct {
		State string `json:"state"`
		Held  []struct {
			TicketID string `json:"ticket_id"`
			Why      string `json:"why"`
		} `json:"held"`
	}
	p.Mach("factory", "tick").OK().Into(&pass)
	// The scratch project has no MACH install in .claude, so no execution can be prepared: each ticket is held, said so.
	if pass.State != "supervised" || len(pass.Held) != 3 || !strings.Contains(pass.Held[0].Why, "run skill is not installed") || len(m.launched) != 0 {
		t.Fatalf("%+v, launched %v", pass, m.launched)
	}
	kinds := map[string]int{}
	for _, e := range events(t, p)[before:] {
		if e.Source != supervise.Supervisor {
			t.Errorf("%s by %s", e.Type, e.Source)
		}
		kinds[e.Type]++
		if e.Type == "work.claimed" && e.Data["next"] != "plan" { // the belt's next step for a ticket at spec-ready
			t.Errorf("claimed for %v", e.Data["next"])
		}
	}
	if kinds["station.observed"] != 3 || kinds["work.claimed"] != 3 || kinds["scheduling.decided"] != 1 {
		t.Fatalf("%v", kinds)
	}
	var ledger struct {
		Supervisor struct {
			Executions map[string]map[string]any `json:"executions"`
			LastTick   string                    `json:"last_tick"`
		} `json:"supervisor"`
		Slices map[string]any `json:"slices"`
	}
	if err := json.Unmarshal([]byte(p.Read(".factory/intake/ledger.json")), &ledger); err != nil {
		t.Fatal(err)
	}
	if ledger.Supervisor.LastTick == "" || len(ledger.Supervisor.Executions) != 3 || len(ledger.Slices) != 3 {
		t.Fatalf("the supervisor's section: %+v", ledger.Supervisor)
	}
}

// The evals read the configuration under test through the supervisor's provenance: eval status says its digest, where
// before it refused under not-joined.
func TestEvalStatusReadsTheConfigurationsDigest(t *testing.T) {
	t.Parallel()
	p := fixture(t, "merged")
	// MACH's files as the installer lays them out in .claude.
	p.Write(".claude/skills/mach/SKILL.md", "---\nname: mach\ndescription: the run skill\n---\nRun /mach pull.\n")
	p.Write(".claude/agents/mach-builder.md", "---\nname: mach-builder\n---\nThe builder.\n")
	p.Write(".claude/workflows/mach-belt.js", "export const meta = {\n  name: 'mach-belt',\n};\n")
	var s struct {
		Configuration struct {
			Digest string `json:"digest"`
		} `json:"configuration"`
	}
	p.Mach("observe", "eval", "status").OK().Into(&s)
	if len(s.Configuration.Digest) != 64 {
		t.Fatalf("%+v", s)
	}
}
