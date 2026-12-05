package tree

import (
	"slices"
	"strings"
	"testing"

	"mach/internal/cli"
	"mach/internal/testkit"
	"mach/internal/work"
)

// runnable is every command of the tree that runs, by its words after "mach".
func runnable(root *cli.Command) []string {
	var out []string
	var walk func(c *cli.Command, path []string)
	walk = func(c *cli.Command, path []string) {
		if c.Run != nil && len(path) > 0 {
			out = append(out, strings.Join(path, " "))
		}
		for _, s := range c.Sub {
			walk(s, append(append([]string{}, path...), s.Name))
		}
	}
	walk(root, nil)
	return out
}

// Every command is either one an execution may run or a person's: a new command fails here until it is put on one
// list (execution.go), and nothing is on both or names a command the tree does not have.
func TestEveryCommandIsClassifiedForASupervisedExecution(t *testing.T) {
	all := runnable(Root("test"))
	if len(all) < 250 {
		t.Fatalf("the tree is walked: %d", len(all))
	}
	for _, path := range all {
		_, person := personOnlyFor(path)
		may := slices.Contains(executionMay, path)
		switch {
		case may && person:
			t.Errorf("%s is on both lists", path)
		case !may && !person:
			t.Errorf("%s is on neither list: put it in executionMay or personOnly (internal/tree/execution.go)", path)
		}
	}
	for _, path := range executionMay {
		if !slices.Contains(all, path) {
			t.Errorf("executionMay names %q, which the tree does not have", path)
		}
	}
	for key := range personOnly {
		if group, ok := strings.CutSuffix(key, " *"); ok {
			if !slices.ContainsFunc(all, func(p string) bool { return strings.HasPrefix(p, group+" ") }) {
				t.Errorf("personOnly names the group %q, which the tree does not have", group)
			}
		} else if !slices.Contains(all, key) {
			t.Errorf("personOnly names %q, which the tree does not have", key)
		}
	}
}

// An execution's file tools may not write .factory/config.json (the executor's Protected); the stations change the
// commands it names through mach, with their own checks, and those commands stay an execution's to run.
func TestTheStationsChangeTheProjectsCommandsThroughMACHInsideAnExecution(t *testing.T) {
	for _, path := range []string{"build set-commands", "verify save-run"} {
		if !slices.Contains(executionMay, path) {
			t.Errorf("%s is not an execution's to run", path)
		}
	}
}

// inExecution is a project whose commands run as inside a supervised execution of it.
func inExecution(t *testing.T) *testkit.Project {
	p := testkit.New(t)
	p.Root = Root("test")
	p.Env[work.ExecutionEnv] = "x0123456789ab"
	p.Env[work.ExecutionProjectEnv] = p.Dir
	return p
}

// Every person's command the tree refuses itself is refused inside an execution, under person-only, before it runs.
func TestAPersonsCommandIsRefusedInsideAnExecution(t *testing.T) {
	t.Parallel()
	p := inExecution(t)
	checked := 0
	for _, path := range runnable(p.Root) {
		r, ok := personOnlyFor(path)
		if !ok || r.refusedBy != "" {
			continue
		}
		message, next := p.Mach(strings.Fields(path)...).Refused("person-only")
		if !strings.Contains(message, "supervised Factory execution") || next == "" {
			t.Errorf("%s: %s / %s", path, message, next)
		}
		checked++
	}
	if checked < 60 {
		t.Errorf("checked %d", checked)
	}
	// Outside an execution the same commands are not refused for it.
	p.Env[work.ExecutionEnv] = ""
	if r := p.Mach("review", "approve-human", "LOCAL-001", "--by", "Ana"); strings.Contains(r.Stdout, "supervised Factory execution") {
		t.Errorf("a person's approval is refused outside an execution: %s", r.Stdout)
	}
}

// Some of what the stations do is a person's word given as an option: refused inside an execution by the station.
func TestAbandoningATicketIsRefusedInsideAnExecution(t *testing.T) {
	t.Parallel()
	p := inExecution(t)
	if message, _ := p.Mach("cleanup", "run", "LOCAL-001", "--abandon", "not wanted").Refused("person-only"); !strings.Contains(message, "nothing was removed") {
		t.Error(message)
	}
}

// Inside an execution every command is for its own project only: named with --project, or found from the folder it is
// run in.
func TestAnExecutionWorksInItsOwnProjectOnly(t *testing.T) {
	t.Parallel()
	p := inExecution(t)
	other := testkit.New(t)
	for _, r := range []*testkit.Ran{p.Mach("status", "--project", other.Dir), p.MachIn(other.Dir, "status"), p.Mach("where", "--project", other.Dir)} {
		if message, _ := r.Refused("person-only"); !strings.Contains(message, other.Dir) {
			t.Errorf("the other project is named: %s", message)
		}
	}
	if r := p.Mach("where"); r.Code != 0 {
		t.Errorf("its own project: %d %s %s", r.Code, r.Stdout, r.Stderr)
	}
	if r := p.Mach("where", "--project", p.Dir+"/"); r.Code != 0 {
		t.Errorf("its own project, written another way: %d %s", r.Code, r.Stdout)
	}
	// A person, outside any execution, works in any project.
	p.Env[work.ExecutionEnv] = ""
	if r := p.Mach("where", "--project", other.Dir); r.Code != 0 {
		t.Errorf("a person: %d %s", r.Code, r.Stdout)
	}
}
