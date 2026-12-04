package work

import (
	"path/filepath"
	"testing"
)

// Inside a supervised execution MACH's skills, agents and workflow have the generated plugin's names; anywhere else the
// project install's. The program a worker is told to run is the project's own, by its path, quoted for a shell.
func TestNamesByWhereTheCommandRuns(t *testing.T) {
	t.Parallel()
	person := NamesFor(func(string) string { return "" })
	execution := NamesFor(func(name string) string {
		if name == ExecutionEnv {
			return "x0123456789ab"
		}
		return ""
	})
	for _, c := range []struct{ got, want string }{
		{person.Skill("run"), "/mach"}, {person.Skill("merge"), "/mach-merge"}, {person.Agent("builder"), "mach-builder"},
		{person.Workflow(), "mach-belt"},
		{execution.Skill("run"), "/mach:run"}, {execution.Skill("merge"), "/mach:merge"}, {execution.Agent("builder"), "mach:builder"},
		{execution.Workflow(), "mach:belt"},
		{MachCommand("/a/My Project"), "'" + filepath.Join("/a/My Project", ".factory", "bin", "mach") + "'"},
	} {
		if c.got != c.want {
			t.Errorf("%q, want %q", c.got, c.want)
		}
	}
}
