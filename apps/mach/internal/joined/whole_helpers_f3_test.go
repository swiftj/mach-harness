package joined_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"mach/internal/factory/decide/notify"
	"mach/internal/factory/doctor"
	"mach/internal/factory/supervise"
	"mach/internal/factory/supervise/executor"
	"mach/internal/factory/supervise/policy"
	"mach/internal/factory/supervise/service"
	"mach/internal/joined"
	"mach/internal/store"
	"mach/internal/testkit"
	"mach/internal/tree"
)

// f3SessionPid is the Claude Code session the stand-in machine runs every command in (named in CLAUDE_PID).
const f3SessionPid = 4242

// f3SupervisorPid is the process a stand-in detached `factory serve` would be.
const f3SupervisorPid = 7000

// f3Machine is a stand-in computer for the Factory: a Claude Code session that is alive, a supervisor start and
// execution launches that only record what they were asked (nothing is started), and process checks that agree with
// what was "launched". An execution killed with kill counts as gone.
type f3Machine struct {
	mu          sync.Mutex
	launched    map[string]int // execution ID -> its wrapper's stand-in pid
	order       []string
	dead        map[int]bool
	supervisors []string // who asked a supervisor to start
	posts       []string
	banners     [][]string
}

func newF3Machine() *f3Machine {
	return &f3Machine{launched: map[string]int{}, dead: map[int]bool{}}
}

// alive is whether the stand-in process pid exists: the session, a supervisor the test stands in for, and every
// launched wrapper not killed.
func (m *f3Machine) alive(pid int) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.dead[pid] {
		return false
	}
	if pid == f3SessionPid || pid == f3SupervisorPid || pid == os.Getpid() {
		return true
	}
	for _, p := range m.launched {
		if p == pid {
			return true
		}
	}
	return false
}

// commandOf is a launched wrapper's command line, as `mach factory exec <id>` shows in the process list.
func (m *f3Machine) commandOf(_ context.Context, pid int) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.dead[pid] {
		return ""
	}
	for id, p := range m.launched {
		if p == pid {
			return "/stand-in/mach --project x factory exec " + id
		}
	}
	return ""
}

// kill makes one launched execution's wrapper gone.
func (m *f3Machine) kill(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.dead[m.launched[id]] = true
}

func (m *f3Machine) system(t *testing.T) *supervise.System {
	sys := supervise.Machine()
	sys.Exec = executor.Machine{Alive: m.alive, CommandOf: m.commandOf,
		Terminate: func(pid int) error { m.mu.Lock(); m.dead[pid] = true; m.mu.Unlock(); return nil }, Now: time.Now}
	sys.Policy = policy.Machine{Host: func() string { return "test-machine" }, UID: os.Getuid}
	sys.Procs = func(getenv func(string) string) service.Processes {
		return service.Processes{Self: 100, Getenv: getenv,
			ParentOf:  func(context.Context, int) (int, string, bool) { return 1, "launchd", true },
			CommandOf: func(context.Context, int) string { return "" },
			Alive:     m.alive}
	}
	sys.Program = func() (string, error) { return "/stand-in/mach", nil }
	home := t.TempDir()
	sys.Home = func() string { return home }
	sys.Launch = func(_, id, _ string, _ []string) (int, error) {
		m.mu.Lock()
		defer m.mu.Unlock()
		pid := 5000 + len(m.order)
		m.launched[id] = pid
		m.order = append(m.order, id)
		return pid, nil // nothing is started: the pid stands for the wrapper
	}
	sys.StartSupervisor = func(_, _, _ string, _ int, startedBy string, _ func(string) string, _ []string) (int, error) {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.supervisors = append(m.supervisors, startedBy)
		return f3SupervisorPid, nil // nothing is started either
	}
	sys.ManagedSettings = nil
	return &sys
}

func (m *f3Machine) notify() *notify.Machine {
	return &notify.Machine{OS: "test", Name: func() (string, error) { return "test-machine", nil }, Now: time.Now,
		Env: func(string) string { return "" },
		Post: func(url string, _ []byte) (bool, string) {
			m.mu.Lock()
			defer m.mu.Unlock()
			m.posts = append(m.posts, url)
			return true, ""
		},
		Show: func(_ context.Context, argv []string) (bool, string) {
			m.mu.Lock()
			defer m.mu.Unlock()
			m.banners = append(m.banners, argv)
			return true, ""
		}}
}

// f3Project is a fixture on the stand-in machine, inside a Claude Code session the machine knows, with the managed
// settings file at managed (which does not exist until a test writes it).
func f3Project(t *testing.T, name string) (p *testkit.Project, m *f3Machine, managed string) {
	t.Helper()
	p = testkit.Fixture(t, name)
	m = newF3Machine()
	p.Root = tree.RootWith(joined.Options{Version: "test", Self: "/stand-in/mach", System: m.system(t), Notify: m.notify()})
	managed = filepath.Join(t.TempDir(), "managed-settings.json")
	for k, v := range map[string]string{"ISSUE_PROVIDER": "", "MACH_EXECUTION_ID": "", "MACH_MODEL_CHECK": "", "MACH_FACTORY_NO_START": "",
		"CLAUDECODE": "1", "CLAUDE_PID": "4242", executor.ManagedSettingsEnv: managed} {
		p.Env[k] = v
	}
	return p, m, managed
}

// f3Pulled is what the run skill reads of a pull's answer.
type f3Pulled struct {
	Factory struct {
		HandedOver       bool     `json:"handed_over"`
		Supervisor       any      `json:"supervisor"`
		WhyNot           *string  `json:"why_not"`
		Tickets          []string `json:"tickets"`
		Executing        []string `json:"executing"`
		ExecutionRunning bool     `json:"execution_running"`
		CannotStart      string   `json:"cannot_start"`
	} `json:"factory"`
	StartNow []struct {
		TicketID *string `json:"ticket_id"`
		By       string  `json:"by"`
	} `json:"start_now"`
	Run            []string `json:"run"`
	FactoryStarted bool     `json:"factory_started"`
	FirstTime      bool     `json:"first_time"`
	InWords        []string `json:"in_words"`
}

func (r *f3Pulled) words() string { return strings.Join(r.InWords, "\n") }

// f3InstallMach lays MACH's run skill, an agent and the belt workflow into the project's .claude, as the installer does,
// so an execution can be prepared (the Factory writes them out as the run's plugin).
func f3InstallMach(p *testkit.Project) {
	p.Write(".claude/skills/mach/SKILL.md", "---\nname: mach\ndescription: the run skill\n---\nRun /mach pull.\n")
	p.Write(".claude/agents/mach-builder.md", "---\nname: mach-builder\n---\nThe builder.\n")
	p.Write(".claude/workflows/mach-belt.js", "export const meta = {\n  name: 'mach-belt',\n};\n")
}

// f3Installed is a scratch project with MACH installed as the installer leaves it: the settings, the standard folders,
// the run skill, an agent and the belt workflow in .claude, MACH's program at .factory/bin/mach (a stand-in that answers
// `version` as release version would), the install record naming every file's digest and the program, MACH's lines in
// .git/info/exclude, and Git's per-worktree settings turned on. selfIsInstalled: the tree runs as .factory/bin/mach
// itself; otherwise as a program elsewhere, and the doctor asks .factory/bin/mach its version.
func f3Installed(t *testing.T, version string, selfIsInstalled bool) (*testkit.Project, *f3Machine) {
	t.Helper()
	p := testkit.New(t)
	p.Write("CLAUDE.md", "# The project's rules\n")
	p.Write("AGENTS.md", "# Agents\n")
	p.Write("REVIEW.md", "# Review\n")
	p.Commit("Rules")
	p.Record(".factory/config.json", map[string]any{"tickets": map[string]any{"provider": "local"}})
	for _, d := range doctor.DataDirs {
		if err := os.MkdirAll(p.Path(d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	f3InstallMach(p)
	f3Program(t, p, ".factory/bin/mach", version)
	files := map[string]string{}
	for _, dest := range []string{".claude/skills/mach/SKILL.md", ".claude/agents/mach-builder.md", ".claude/workflows/mach-belt.js", ".factory/bin/mach"} {
		sum := sha256.Sum256([]byte(p.Read(dest)))
		files[dest] = hex.EncodeToString(sum[:])
	}
	p.Record(doctor.ManifestPath, map[string]any{"version": version, "files": files,
		"programs": map[string]any{".factory/bin/mach": map[string]string{"version": version, "asset": "mach-darwin-arm64", "source": "the release",
			"checked": "checksum"}}})
	p.Write(".git/info/exclude", "# MACH\n.claude/skills/mach/\n.claude/agents/mach-*\n.claude/workflows/mach-*\n.factory/\n")
	p.Git("config", "extensions.worktreeConfig", "true")
	m := newF3Machine()
	self := "/stand-in/mach"
	if selfIsInstalled {
		self = p.Path(".factory/bin/mach")
	}
	p.Root = tree.RootWith(joined.Options{Version: version, Self: self, System: m.system(t), Notify: m.notify()})
	for k, v := range map[string]string{"ISSUE_PROVIDER": "", "MACH_EXECUTION_ID": "", "MACH_MODEL_CHECK": "", "MACH_FACTORY_NO_START": "",
		"CLAUDECODE": "1", "CLAUDE_PID": "4242", executor.ManagedSettingsEnv: filepath.Join(t.TempDir(), "managed-settings.json")} {
		p.Env[k] = v
	}
	return p, m
}

// f3Program writes a stand-in mach program at dest that answers `version --json` as MACH version does.
func f3Program(t *testing.T, p *testkit.Project, dest, version string) {
	t.Helper()
	body := "#!/bin/sh\ncase \"$*\" in\n  *version*) echo '{\"version\": \"" + version + "\"}' ;;\n  *) exit 2 ;;\nesac\n"
	if err := store.WriteFile(p.Path(dest), []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
}
