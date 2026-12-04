package joined_test

import (
	"encoding/json/v2"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"mach/internal/factory/supervise"
	"mach/internal/factory/supervise/executor"
	"mach/internal/factory/supervise/policy"
	"mach/internal/testkit"
)

// /mach pull on the factory-enabled fixture (three slices taken in by 0.38.1's pull and handed to its supervisor, whose
// start was only recorded), through the real tree, on a stand-in machine that is inside a live Claude Code session.

// f3RunsHere is the owner's sentence for a batch no background Factory can take.
const f3RunsHere = "This batch runs here, in this conversation."

// f3SaysStarted is a line of a pull's words that says work has started, or carries on, in the background.
func f3SaysStarted(words []string) string {
	for _, w := range words {
		for _, said := range []string{"started on", "has started", "is working on", "carries on in the background"} {
			if strings.Contains(w, said) {
				return w
			}
		}
	}
	return ""
}

// f3Runner38 is runner.json as 0.38.1's policy.build and policy.save wrote it on this machine for this folder: the
// tools it allowed name the Python interpreter, and not MACH's one program.
func f3Runner38(p *testkit.Project) string {
	tools := []string{"Workflow", "Skill", "Agent", "Read", "Write", "Edit", "Glob", "Grep", "Bash(python3 *)", "Bash(git status *)",
		"Bash(git log *)", "Bash(git diff *)", "Bash(git show *)", "Bash(/opt/homebrew/opt/python@3.13/bin/python3.13 *)"}
	listed, _ := json.Marshal(tools)
	return fmt.Sprintf(`{
  "allow_merge": true,
  "allowed_tools": %s,
  "auto_sync": false,
  "autonomy": "supervised",
  "claude": "/usr/local/bin/claude",
  "enabled": true,
  "enabled_at": "2026-11-20T10:00:00Z",
  "enabled_by": "pull",
  "excluded_slices": [],
  "limits": {
    "max_attempts": 2,
    "max_execution_minutes": 120,
    "poll_seconds": 300
  },
  "machine": "test-machine",
  "max_risk": "High",
  "paused": false,
  "persistent": false,
  "project_root": %q,
  "runner_id": "0b7e5a52-3f7c-4a5e-9a51-2d2c6f0e1a77",
  "schema_version": 2,
  "source_branch": "main"
}
`, listed, p.Dir)
}

// When no background Factory can run here, pull runs the batch in the conversation, says so in the owner's sentence
// with the reason, never says work started in the background, names no ticket as executing, and starts nothing. A
// consent 0.38.1 recorded reads as outdated and is never widened to the new program.
func TestAPullWithNoBackgroundFactoryRunsTheBatchHere(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name     string
		set      func(t *testing.T, p *testkit.Project, managed string)
		because  func(p *testkit.Project) string // the reason pull gives, after the owner's sentence
		cannot   bool                            // the reason is that no execution can start here
		runner   bool                            // a runner.json was there before, and must be there unchanged
		cameBack []string
	}{
		{name: "the organization's managed settings switch --plugin-dir off",
			set: func(t *testing.T, _ *testkit.Project, managed string) {
				if err := os.WriteFile(managed, []byte(`{"disableSideloadFlags": true}`), 0o644); err != nil {
					t.Fatal(err)
				}
			},
			because: func(*testkit.Project) string { return "switch off --plugin-dir (disableSideloadFlags in " }, cannot: true},
		{name: "a recorded cannot-start",
			set: func(t *testing.T, p *testkit.Project, _ string) {
				r := executor.CannotStartReason("error: unknown option '--restricted'")
				executor.RecordCannotStart(p.Dir, r.Code, r.Why, "execution", time.Date(2026, 12, 3, 17, 0, 0, 0, time.UTC),
					func(c *executor.CannotStart) { c.GivenBack, c.GivenBackAt = []string{"3"}, "2026-12-03T17:00:05Z" })
			},
			because: func(*testkit.Project) string { return "This Claude Code does not offer --restricted" }, cannot: true, cameBack: []string{"3"}},
		{name: "a consent recorded by 0.38.1",
			set: func(t *testing.T, p *testkit.Project, _ string) {
				if err := f3WritePrivate(p.Path(".factory/local/runner.json"), f3Runner38(p)); err != nil {
					t.Fatal(err)
				}
			},
			because: func(*testkit.Project) string { return policy.OutdatedConsent }, runner: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			p, m, managed := f3Project(t, "factory-enabled")
			f3InstallMach(p) // everything else an execution needs is there: only the reason under test stops it
			c.set(t, p, managed)
			before := ""
			if c.runner {
				before = p.Read(".factory/local/runner.json")
			}
			var rep f3Pulled
			p.Mach("pull").OK().Into(&rep)

			f := rep.Factory
			if f.HandedOver || f.Supervisor != "none" || f.ExecutionRunning || len(f.Executing) != 0 || rep.FactoryStarted || rep.FirstTime {
				t.Errorf("factory: %+v, started %v", f, rep.FactoryStarted)
			}
			if f.WhyNot == nil || !strings.Contains(*f.WhyNot, c.because(p)) {
				t.Errorf("why not: %v", f.WhyNot)
			}
			if c.cannot != (f.CannotStart != "") {
				t.Errorf("cannot start: %q", f.CannotStart)
			}
			words := rep.words()
			if !strings.Contains(words, f3RunsHere+" "+f3Deref(f.WhyNot)) {
				t.Errorf("the owner's sentence is not said with the reason:\n%s", words)
			}
			if said := f3SaysStarted(rep.InWords); said != "" {
				t.Errorf("says work started in the background: %s", said)
			}
			// The batch is the conversation's: every ticket in the line runs here.
			if !slices.Equal(rep.Run, []string{"2", "3", "4"}) {
				t.Errorf("run here: %v", rep.Run)
			}
			for _, s := range rep.StartNow {
				if s.By != "here" {
					t.Errorf("starts by %s: %+v", s.By, s)
				}
			}
			if len(c.cameBack) > 0 && !strings.Contains(words, "The Factory gave 3 back: it could not start them.") {
				t.Errorf("came back is not said:\n%s", words)
			}
			// Nothing was started, and no consent was written or widened.
			if len(m.launched) != 0 || len(m.supervisors) != 0 {
				t.Errorf("started: executions %v, supervisors %v", m.launched, m.supervisors)
			}
			if c.runner {
				if after := p.Read(".factory/local/runner.json"); after != before {
					t.Errorf("the 0.38.1 consent was changed:\n%s", after)
				}
			} else if p.Exists(".factory/local/runner.json") {
				t.Errorf("a consent was written: %s", p.Read(".factory/local/runner.json"))
			}
			if p.Exists(".factory/local/supervisor.json") {
				t.Error("a supervisor's lease was written")
			}
			// One pass of the supervisor starts no execution either.
			var pass supervise.Pass
			p.Mach("factory", "tick").OK().Into(&pass)
			if len(pass.Started) != 0 || len(m.launched) != 0 {
				t.Errorf("a pass started %+v", pass.Started)
			}
			if c.runner && p.Read(".factory/local/runner.json") != before {
				t.Error("a pass changed the 0.38.1 consent")
			}
		})
	}
}

func f3WritePrivate(path, text string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(text), 0o600)
}

func f3Deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// f3Claude is a stand-in Claude Code that answers what the supervisor asks before it lets work run here: its version,
// --help with every flag the execution boundary depends on, and the probe in the boundary (restricted, no tools, no MCP
// servers, MACH's workflow loaded).
const f3Claude = `case "$*" in
  *--version*) echo "2.1.330 (Claude Code)" ;;
  *--help*) echo "Usage: claude [options]
  --restricted --strict-mcp-config --plugin-dir <dir> --permission-mode <mode> --permission-prompts <p> --tools <t>
  --allowedTools <t> --disallowedTools <t> --add-dir <d> --max-budget-usd <n> --session-id <id> --output-format <f>" ;;
  "-p "*) echo '{"type":"system","subtype":"init","permissionMode":"default","mcp_servers":[],"tools":[],"skills":["mach:belt"]}'
        echo '{"type":"result","subtype":"success","is_error":false,"result":"READY"}' ;;
  *) exit 2 ;;
esac`

// With a working Claude Code and a fresh consent made by `factory start`, pull hands the batch over and says the
// Factory has it, not that work started; one pass of the supervisor starts one execution per ticket within the limits;
// then pull names as executing only the tickets whose execution is alive.
func TestAPullHandsTheBatchOverAndNamesOnlyLiveExecutions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in claude is a shell script")
	}
	p, m, _ := f3Project(t, "factory-enabled") // not parallel: Program puts claude on the process's PATH
	f3InstallMach(p)
	p.Program("claude", f3Claude)
	// Three tickets, two places. (All three are High risk, but the High-risk ceiling, max_parallel_high, holds only
	// tickets in the line, from their plan on, as 0.38.1's schedule.decide does; these are still to be planned.)
	p.Record(".factory/config.json", map[string]any{"tickets": map[string]any{"provider": "local"},
		"factory": map[string]any{"max_parallel": 2, "max_parallel_high": 1}, "build": map[string]any{"require_audit": false}})

	var started struct {
		Enabled bool   `json:"enabled"`
		Why     string `json:"why"`
	}
	p.Mach("factory", "start").OK().Into(&started)
	if !started.Enabled {
		t.Fatalf("factory start: %+v", started)
	}
	consent := policy.Read(t.Context(), policy.Machine{Host: func() string { return "test-machine" }, UID: os.Getuid}, p.Dir)
	if consent.Source != policy.LocalFile || !consent.Enabled || !executor.AllowsMach(p.Dir, consent.AllowedTools) {
		t.Fatalf("the consent factory start wrote: %+v", consent)
	}

	var first f3Pulled
	p.Mach("pull").OK().Into(&first)
	f := first.Factory
	if !f.HandedOver || f.Supervisor != "started" || !slices.Equal(f.Tickets, []string{"2", "3", "4"}) || len(first.Run) != 0 {
		t.Fatalf("handed over: %+v, run here %v", f, first.Run)
	}
	// Nothing runs yet: never said to have started.
	if f.ExecutionRunning || len(f.Executing) != 0 || first.FactoryStarted || f3SaysStarted(first.InWords) != "" {
		t.Errorf("said to run before anything does: %+v\n%s", f, first.words())
	}
	if strings.Contains(first.words(), f3RunsHere) {
		t.Errorf("handed over, yet said to run here:\n%s", first.words())
	}
	if !slices.Contains(m.supervisors, "pull") || len(m.launched) != 0 {
		t.Errorf("supervisors %v, executions %v", m.supervisors, m.launched)
	}

	// One pass of the supervisor, in this process: an execution for each ticket the limits allow.
	var pass supervise.Pass
	p.Mach("factory", "tick").OK().Into(&pass)
	if len(pass.Started) != 2 || len(m.launched) != 2 {
		t.Fatalf("started %+v, launched %v", pass.Started, m.launched)
	}
	byTicket := map[string]string{}
	for _, s := range pass.Started {
		if _, ok := m.launched[s.ExecutionID]; !ok {
			t.Errorf("started %s, never launched", s.ExecutionID)
		}
		byTicket[s.TicketID] = s.ExecutionID
	}
	waiting := ""
	for _, ticket := range []string{"2", "3", "4"} {
		if _, ok := byTicket[ticket]; !ok {
			waiting = ticket
		}
	}
	if waiting == "" || len(pass.Held) != 1 || pass.Held[0].TicketID != waiting || pass.Held[0].Why != "all 2 place(s) are in use" {
		t.Errorf("held %+v; started %v", pass.Held, byTicket)
	}

	// The supervisor pull started keeps the project between its passes: its lease is held by its process.
	f3HoldLease(t, p)
	// One execution's wrapper is gone; the other is alive.
	var dead, alive string
	for ticket, id := range byTicket {
		if dead == "" {
			dead = ticket
			m.kill(id)
		} else {
			alive = ticket
		}
	}
	var again f3Pulled
	p.Mach("pull").OK().Into(&again)
	if !slices.Equal(again.Factory.Executing, []string{alive}) || !again.Factory.ExecutionRunning {
		t.Fatalf("executing %v (alive %s, gone %s)", again.Factory.Executing, alive, dead)
	}
	// The running supervisor is woken, not a second one started.
	if again.Factory.Supervisor != "woken" || !again.FactoryStarted || slices.Index(m.supervisors, "pull") != len(m.supervisors)-1 {
		t.Errorf("supervisor %v, started %v, supervisors asked to start %v", again.Factory.Supervisor, again.FactoryStarted, m.supervisors)
	}
	for _, w := range again.InWords {
		if (strings.Contains(w, "working on") || strings.Contains(w, "started on")) && strings.Contains(w, "on "+dead) {
			t.Errorf("the gone execution's ticket is said to be worked on: %s", w)
		}
	}
	if !strings.Contains(again.words(), "working on "+alive) && !strings.Contains(again.words(), "started on "+alive) {
		t.Errorf("the live execution is not said:\n%s", again.words())
	}
	if len(m.launched) != 2 {
		t.Errorf("a pull launched an execution: %v", m.launched)
	}
}

// f3HoldLease writes the lease the stand-in supervisor (f3SupervisorPid, tied to the session) holds between passes, as
// `factory serve` writes it when it starts: the test stands in for that detached process.
func f3HoldLease(t *testing.T, p *testkit.Project) {
	t.Helper()
	now := p.Now()
	life, by, session := "session", "pull", f3SessionPid
	p.Record(".factory/local/supervisor.json", supervise.LeaseRecord{Instance: "stand-in-serve", Pid: f3SupervisorPid, Host: "test-machine",
		StartedAt: now.Format("2006-01-02T15:04:05Z"), HeartbeatAt: now.Format("2006-01-02T15:04:05Z"),
		ExpiresAt: now.Add(supervise.LeaseSeconds * time.Second).Format("2006-01-02T15:04:05Z"), Lifetime: &life, SessionPid: &session, StartedBy: &by})
}
