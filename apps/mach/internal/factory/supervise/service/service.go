// Package service is how the Factory's supervisor is started, woken or kept running: a detached start, Git hooks and a
// macOS LaunchAgent.
//
// The detached start runs `mach factory serve` in its own session and process group, its output appended to
// .factory/local/supervisor.log, in one of two lifetimes:
//
//	session     what pull, a recorded decision and resume start. It belongs to the Claude Code session it was started
//	            from (SessionPid) and, when that session ends, stops its executions and exits. The next pull carries each
//	            ticket on from the stage it reached.
//	background  what `factory start` starts, and what the LaunchAgent runs. It runs until stopped.
//
// Neither hooks nor the LaunchAgent is installed by cloning, installing or initialising MACH: each only when a person
// asks for it (factory start --hooks, --persistent), and each is removed again when the Factory is disabled. A hook
// only leaves a note for a supervisor that is already enabled; it starts no agent and cannot fail the Git command it
// runs after. core.hooksPath is never set. The LaunchAgent binds no port and listens to nothing.
package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"mach/internal/factory/supervise/detach"
	"mach/internal/gitx"
	"mach/internal/proc"
	"mach/internal/store"
)

// Hooks are the Git hooks a wake note is added to.
var Hooks = []string{"post-merge", "post-checkout", "post-rewrite"}

const (
	begin   = "# >>> mach factory wake (advisory; safe to remove) >>>"
	end     = "# <<< mach factory wake <<<"
	created = "# Created by MACH for the Factory's wake-up note. No other content."
)

// NoStartEnv set (to anything) means no supervisor is started from this environment: tests set it.
const NoStartEnv = "MACH_FACTORY_NO_START"

// Error is a problem the caller can fix.
type Error struct{ Message string }

func (e *Error) Error() string { return e.Message }

// LogPath is the supervisor's log.
func LogPath(project string) string { return store.In(project).Local("supervisor.log") }

// ServeArgv is the supervisor's command line.
func ServeArgv(program, project, lifetime string, sessionPid int, startedBy string) []string {
	argv := []string{program, "--project", project, "factory", "serve"}
	if lifetime == "session" {
		argv = append(argv, "--lifetime", "session", "--session-pid", strconv.Itoa(sessionPid))
	}
	if startedBy != "" {
		argv = append(argv, "--started-by", startedBy)
	}
	return argv
}

func isLink(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode()&os.ModeSymlink != 0
}

// StartDetached starts `factory serve` for this project in its own session, detached from the caller, and returns its
// process ID. getenv is the caller's environment (NoStartEnv), environ what the supervisor inherits.
func StartDetached(program, project, lifetime string, sessionPid int, startedBy string, getenv func(string) string, environ []string) (int, error) {
	if getenv(NoStartEnv) != "" {
		return 0, &Error{"Starting the supervisor is switched off in this environment (" + NoStartEnv + " is set)."}
	}
	if lifetime == "session" && sessionPid <= 0 {
		return 0, &Error{"A supervisor tied to this session needs the session's process, and none was given."}
	}
	log := LogPath(project)
	for _, path := range []string{store.In(project).Factory(), filepath.Dir(log), log} {
		if isLink(path) {
			return 0, &Error{path + " is a symbolic link; the supervisor's log is not written through one."}
		}
	}
	if err := os.MkdirAll(filepath.Dir(log), 0o700); err != nil {
		return 0, err
	}
	return detach.Start(ServeArgv(program, project, lifetime, sessionPid, startedBy), project, environ, log)
}

// ---- the Claude Code session a supervisor belongs to ----

// Processes is what finding the session asks of this machine; replaced in tests.
type Processes struct {
	Self      int
	ParentOf  func(ctx context.Context, pid int) (parent int, name string, ok bool)
	CommandOf func(ctx context.Context, pid int) string
	Alive     func(pid int) bool
	Getenv    func(string) string
}

// System is this machine, seen from this process.
func System(getenv func(string) string) Processes {
	return Processes{Self: os.Getpid(), ParentOf: detach.ParentOf, CommandOf: detach.CommandOf, Alive: detach.Alive, Getenv: getenv}
}

// IsClaudeCode reports whether this process is Claude Code itself: its program is named exactly `claude` (the native
// build), or it is node or bun running a script whose path ends in `claude` or lies in the claude-code package. The
// desktop app's `Claude`, a terminal or a multiplexer is never one.
func (p Processes) IsClaudeCode(ctx context.Context, pid int, name string) bool {
	program := filepath.Base(strings.TrimSpace(name))
	if program == "claude" {
		return true
	}
	if program != "node" && program != "bun" {
		return false
	}
	words := strings.Fields(p.CommandOf(ctx, pid))
	for _, w := range words[min(1, len(words)):] {
		if strings.HasPrefix(w, "-") {
			continue
		}
		return filepath.Base(w) == "claude" || strings.Contains(w, "claude-code") || strings.Contains(w, "@anthropic-ai/claude-code")
	}
	return false
}

// Lookup is how the session this command runs in was found.
type Lookup struct {
	Pid    int    `json:"pid"`
	By     string `json:"by"` // "ps", "environment" or ""
	PSRead bool   `json:"ps_read"`
}

// walk is the nearest ancestor that is Claude Code, and whether the ancestry could be read.
func (p Processes) walk(ctx context.Context, start int) (int, bool) {
	pid, seen := start, map[int]bool{}
	for pid > 1 && !seen[pid] && len(seen) < 64 {
		seen[pid] = true
		parent, name, ok := p.ParentOf(ctx, pid)
		if !ok {
			return 0, false
		}
		if pid != start && p.IsClaudeCode(ctx, pid, name) {
			return pid, true
		}
		pid = parent
	}
	return 0, true
}

// SessionEnv is where Claude Code gives its own process ID to the commands it runs.
const SessionEnv = "CLAUDE_PID"

// namedSession is the process Claude Code names as itself in the environment of a command it runs, when that process
// is alive; 0 outside Claude Code (CLAUDECODE is not set).
func (p Processes) namedSession() int {
	if p.Getenv("CLAUDECODE") == "" {
		return 0
	}
	pid, err := strconv.Atoi(p.Getenv(SessionEnv))
	if err != nil || pid <= 1 || !p.Alive(pid) {
		return 0
	}
	return pid
}

// SessionLookup finds the Claude Code session this command runs in: the process ancestry read with ps first; where ps
// is refused (Claude Code's sandbox refuses it on macOS), or shows no Claude Code above this command, the process
// Claude Code names in CLAUDE_PID.
func (p Processes) SessionLookup(ctx context.Context) Lookup {
	pid, read := p.walk(ctx, p.Self)
	if pid > 0 {
		return Lookup{Pid: pid, By: "ps", PSRead: true}
	}
	if named := p.namedSession(); named > 0 {
		return Lookup{Pid: named, By: "environment", PSRead: read}
	}
	return Lookup{PSRead: read}
}

// SessionPid is the Claude Code process this command runs in; 0 when there is none or it cannot be found.
func (p Processes) SessionPid(ctx context.Context) int { return p.SessionLookup(ctx).Pid }

// ---- Git hooks ----

func hooksDir(ctx context.Context, project string) string {
	g := gitx.At(project)
	if out, _ := g.Out(ctx, "config", "--get", "core.hooksPath"); out != "" {
		return ""
	}
	found, err := g.Out(ctx, "rev-parse", "--git-path", "hooks")
	if err != nil || found == "" {
		return ""
	}
	if !filepath.IsAbs(found) {
		found = filepath.Join(project, found)
	}
	return filepath.Clean(found)
}

func block(program, project, event string) string {
	words := []string{program, "--project", project, "factory", "wake", "--event", event}
	for i, w := range words {
		words[i] = proc.Quote(w)
	}
	return begin + "\n( " + strings.Join(words, " ") + " >/dev/null 2>&1 & ) >/dev/null 2>&1 || true\n" + end + "\n"
}

func strip(text string) string {
	var out strings.Builder
	skipping := false
	for _, line := range strings.SplitAfter(text, "\n") {
		switch strings.TrimSpace(line) {
		case begin:
			skipping = true
		case end:
			skipping = false
		default:
			if !skipping {
				out.WriteString(line)
			}
		}
	}
	return out.String()
}

// Installed is what installing hooks did.
type Installed struct {
	Installed []string `json:"installed"`
	Skipped   *string  `json:"skipped"`
}

// InstallHooks adds the wake note to each hook, keeping what a hook already holds. program is mach.
func InstallHooks(ctx context.Context, program, project string) (Installed, error) {
	folder := hooksDir(ctx, project)
	if folder == "" {
		said := "This project sets core.hooksPath and manages its own hooks, so none were added. The supervisor still looks on a timer."
		return Installed{Installed: []string{}, Skipped: &said}, nil
	}
	if err := os.MkdirAll(folder, 0o755); err != nil {
		return Installed{}, err
	}
	done := []string{}
	for _, event := range Hooks {
		path := filepath.Join(folder, event)
		if isLink(path) {
			continue // somebody else's arrangement: leave it alone
		}
		existing, _ := os.ReadFile(path)
		body := strip(string(existing))
		if strings.TrimSpace(body) == "" {
			body = "#!/bin/sh\n" + created + "\n"
		} else if !strings.HasSuffix(body, "\n") {
			body += "\n"
		}
		mode := os.FileMode(0o755)
		if info, err := os.Stat(path); err == nil {
			mode = info.Mode().Perm() | 0o755
		}
		if err := os.WriteFile(path, []byte(body+block(program, project, event)), mode); err != nil {
			return Installed{}, err
		}
		_ = os.Chmod(path, mode)
		done = append(done, event)
	}
	return Installed{Installed: done}, nil
}

// RemoveHooks takes the wake note out of each hook again; a hook MACH created with nothing else in it goes.
func RemoveHooks(ctx context.Context, project string) []string {
	folder := hooksDir(ctx, project)
	removed := []string{}
	if folder == "" {
		return removed
	}
	for _, event := range Hooks {
		path := filepath.Join(folder, event)
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		data, _ := os.ReadFile(path)
		if !strings.Contains(string(data), begin) {
			continue
		}
		body := strip(string(data))
		if t := strings.TrimSpace(body); t == "#!/bin/sh" || t == "#!/bin/sh\n"+created {
			_ = os.Remove(path)
		} else {
			_ = os.WriteFile(path, []byte(body), info.Mode().Perm())
		}
		removed = append(removed, event)
	}
	return removed
}

// HooksStatus is the hooks that carry the wake note.
func HooksStatus(ctx context.Context, project string) []string {
	folder := hooksDir(ctx, project)
	found := []string{}
	for _, event := range Hooks {
		if folder == "" {
			break
		}
		if data, err := os.ReadFile(filepath.Join(folder, event)); err == nil && strings.Contains(string(data), begin) {
			found = append(found, event)
		}
	}
	return found
}

// ---- a per-user LaunchAgent (macOS), only ever after explicit consent ----

// Label is the service's name for this project.
func Label(project string) string {
	sum := sha256.Sum256([]byte(project))
	return "com.mach.factory." + hex.EncodeToString(sum[:])[:12]
}

// AgentPath is the service definition, under the user's ~/Library/LaunchAgents.
func AgentPath(home, project string) string {
	return filepath.Join(home, "Library", "LaunchAgents", Label(project)+".plist")
}

// AgentState is whether the service is installed.
type AgentState struct {
	Installed  bool   `json:"installed"`
	Label      string `json:"label"`
	Definition string `json:"definition"`
}

// Agent is the service for one project, for one user.
type Agent struct {
	Home    string              // the user's home folder
	Getenv  func(string) string // PATH is kept for the service as it is now
	Program string              // mach
	Project string
}

// Status says whether it is installed.
func (a Agent) Status() AgentState {
	path := AgentPath(a.Home, a.Project)
	_, err := os.Stat(path)
	return AgentState{Installed: err == nil, Label: Label(a.Project), Definition: path}
}

func plistString(s string) string {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")
	return "<string>" + r.Replace(s) + "</string>"
}

func launchctl(ctx context.Context, args ...string) proc.Result {
	res, _ := proc.Run(ctx, proc.Cmd{Argv: append([]string{"launchctl"}, args...), Timeout: 60 * time.Second})
	return res
}

// Install registers a service that runs this project's supervisor in the background for this user. Binds no port.
func (a Agent) Install(ctx context.Context) (map[string]string, error) {
	if runtime.GOOS != "darwin" {
		return nil, &Error{"A persistent supervisor is only supported on macOS in this version."}
	}
	path, log := AgentPath(a.Home, a.Project), LogPath(a.Project)
	var args strings.Builder
	for _, w := range ServeArgv(a.Program, a.Project, "background", 0, "") {
		args.WriteString("\t\t" + plistString(w) + "\n")
	}
	pathEnv := a.Getenv("PATH")
	if pathEnv == "" {
		pathEnv = "/usr/bin:/bin"
	}
	definition := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	` + plistString(Label(a.Project)) + `
	<key>ProgramArguments</key>
	<array>
` + args.String() + `	</array>
	<key>WorkingDirectory</key>
	` + plistString(a.Project) + `
	<key>RunAtLoad</key>
	<true/>
	<key>KeepAlive</key>
	<dict>
		<key>SuccessfulExit</key>
		<false/>
	</dict>
	<key>ProcessType</key>
	<string>Background</string>
	<key>StandardOutPath</key>
	` + plistString(log) + `
	<key>StandardErrorPath</key>
	` + plistString(log) + `
	<key>EnvironmentVariables</key>
	<dict>
		<key>PATH</key>
		` + plistString(pathEnv) + `
		<key>HOME</key>
		` + plistString(a.Home) + `
	</dict>
</dict>
</plist>
`
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	if err := os.WriteFile(path, []byte(definition), 0o600); err != nil {
		return nil, err
	}
	domain := "gui/" + strconv.Itoa(os.Getuid())
	launchctl(ctx, "bootout", domain+"/"+Label(a.Project)) // a stale registration of the same service, if any
	if res := launchctl(ctx, "bootstrap", domain, path); !res.OK() {
		_ = os.Remove(path)
		why := strings.TrimSpace(res.Stderr)
		if why == "" {
			why = strings.TrimSpace(res.Stdout)
		}
		if why == "" {
			why = "launchctl gave no reason"
		}
		return nil, &Error{"The service could not be registered: " + why}
	}
	return map[string]string{"label": Label(a.Project), "definition": path, "log": log}, nil
}

// Remove unregisters the service; true when there was one.
func (a Agent) Remove(ctx context.Context) bool {
	path := AgentPath(a.Home, a.Project)
	if _, err := os.Stat(path); err != nil {
		return false
	}
	if runtime.GOOS == "darwin" {
		launchctl(ctx, "bootout", "gui/"+strconv.Itoa(os.Getuid())+"/"+Label(a.Project))
	}
	return !errors.Is(os.Remove(path), os.ErrNotExist)
}
