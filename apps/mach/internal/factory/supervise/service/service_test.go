package service

import (
	"context"
	"os"
	"strings"
	"testing"

	"mach/internal/testkit"
)

// tree is a process tree for SessionLookup: pid -> (parent, name, command line).
type node struct {
	parent  int
	name    string
	command string
}

func procs(tree map[int]node, env map[string]string, readable bool) Processes {
	return Processes{Self: 100,
		ParentOf: func(_ context.Context, pid int) (int, string, bool) {
			n, ok := tree[pid]
			return n.parent, n.name, ok && readable
		},
		CommandOf: func(_ context.Context, pid int) string { return tree[pid].command },
		Alive:     func(pid int) bool { _, ok := tree[pid]; return ok || pid == 4000 },
		Getenv:    func(k string) string { return env[k] }}
}

func TestSessionLookup(t *testing.T) {
	native := map[int]node{100: {90, "mach", ""}, 90: {80, "zsh", ""}, 80: {70, "claude", ""}, 70: {1, "Claude", ""}}
	if got := procs(native, nil, true).SessionLookup(context.Background()); got.Pid != 80 || got.By != "ps" {
		t.Errorf("the native build: %+v", got)
	}
	npm := map[int]node{100: {90, "sh", ""}, 90: {1, "node", "node /usr/lib/node_modules/@anthropic-ai/claude-code/cli.js"}}
	if got := procs(npm, nil, true).SessionPid(context.Background()); got != 90 {
		t.Errorf("the npm build runs under node: %d", got)
	}
	plain := map[int]node{100: {90, "zsh", ""}, 90: {80, "tmux", ""}, 80: {1, "Claude", ""}}
	if got := procs(plain, nil, true).SessionPid(context.Background()); got != 0 {
		t.Errorf("a terminal, tmux or the desktop app alone is no session: %d", got)
	}
	if got := procs(native, nil, false).SessionLookup(context.Background()); got.Pid != 0 || got.PSRead {
		t.Errorf("an unreadable ancestry is no session: %+v", got)
	}
	named := procs(native, map[string]string{"CLAUDECODE": "1", "CLAUDE_PID": "4000"}, false).SessionLookup(context.Background())
	if named.Pid != 4000 || named.By != "environment" {
		t.Errorf("where ps is refused, the process Claude Code names: %+v", named)
	}
	if got := procs(native, map[string]string{"CLAUDE_PID": "4000"}, false).SessionPid(context.Background()); got != 0 {
		t.Error("a named process counts only inside Claude Code")
	}
}

func TestHooksKeepAProjectsOwnAndGoAgainCleanly(t *testing.T) {
	p := testkit.New(t)
	p.Write(".git/hooks/post-merge", "#!/bin/sh\necho mine\n")
	got, err := InstallHooks(context.Background(), "/bin/mach", p.Dir)
	if err != nil || len(got.Installed) != 3 {
		t.Fatalf("%+v %v", got, err)
	}
	text := p.Read(".git/hooks/post-merge")
	if !strings.Contains(text, "echo mine") || !strings.Contains(text, "factory wake --event post-merge") || !strings.Contains(text, "|| true") {
		t.Errorf("added beside the project's own: %s", text)
	}
	if len(HooksStatus(context.Background(), p.Dir)) != 3 {
		t.Error("said")
	}
	removed := RemoveHooks(context.Background(), p.Dir)
	if len(removed) != 3 || p.Read(".git/hooks/post-merge") != "#!/bin/sh\necho mine\n" || p.Exists(".git/hooks/post-checkout") {
		t.Errorf("only the marked lines go, and a hook MACH made goes whole: %v", removed)
	}
	p.Git("config", "core.hooksPath", ".githooks")
	if got, _ := InstallHooks(context.Background(), "/bin/mach", p.Dir); got.Skipped == nil || len(got.Installed) != 0 {
		t.Error("a project that manages its own hooks is left alone")
	}
}

func TestNoSupervisorIsStartedWhereItIsSwitchedOff(t *testing.T) {
	p := testkit.New(t)
	_, err := StartDetached("/bin/mach", p.Dir, "background", 0, "", func(k string) string {
		if k == NoStartEnv {
			return "1"
		}
		return ""
	}, os.Environ())
	if err == nil {
		t.Fatal("switched off")
	}
	if _, err := StartDetached("/bin/mach", p.Dir, "session", 0, "", func(string) string { return "" }, nil); err == nil {
		t.Error("a session supervisor needs its session")
	}
	if argv := ServeArgv("/bin/mach", p.Dir, "session", 42, "pull"); strings.Join(argv[4:], " ") != "serve --lifetime session --session-pid 42 --started-by pull" {
		t.Error(argv)
	}
}
