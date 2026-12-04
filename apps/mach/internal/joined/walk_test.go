package joined_test

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"mach/internal/answer"
	"mach/internal/store"
	"mach/internal/testkit"
	"mach/internal/tree"
)

// fixture is a 0.38.1 project with the whole command tree, as the program runs it.
func fixture(t *testing.T, name string) *testkit.Project {
	t.Helper()
	p := testkit.Fixture(t, name)
	p.Root = tree.Root("test")
	// No ticket goes to a tracker other than the settings say, and nothing runs as a supervised execution. The fixtures
	// have no remote, so nothing can reach GitHub.
	p.Env["ISSUE_PROVIDER"] = ""
	p.Env["MACH_EXECUTION_ID"] = ""
	return p
}

// tickets is every ticket with a record in a project.
func tickets(t *testing.T, p *testkit.Project) []string {
	t.Helper()
	entries, _ := os.ReadDir(store.In(p.Dir).Tickets())
	var ids []string
	for _, e := range entries {
		if _, err := os.Stat(filepath.Join(store.In(p.Dir).Tickets(), e.Name(), "cell.json")); err == nil {
			ids = append(ids, e.Name())
		}
	}
	sort.Strings(ids)
	return ids
}

// Every read-only intent command, on every ticket of every 0.38.1 fixture, answers or refuses; none fails as a fault.
func TestNoReadOnlyIntentCommandFaultsOnAnyFixture(t *testing.T) {
	for _, name := range testkit.Fixtures() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p := fixture(t, name)
			ids := tickets(t, p)
			commands := [][]string{{"intent", "status"}, {"intent", "next-id"}, {"intent", "policies"}, {"intent", "policies", "--validator"},
				{"intent", "shipped"}, {"ticket", "list", "--all"}}
			for _, id := range ids {
				commands = append(commands, []string{"intent", "status", id}, []string{"intent", "adrs", id}, []string{"intent", "validate", id})
			}
			if len(ids) == 0 && name != "waiting-on-dependency" {
				t.Fatalf("%s has no ticket", name)
			}
			for _, argv := range commands {
				r := p.Mach(argv...)
				if r.Code == answer.Fault || r.Code == answer.Usage {
					t.Errorf("mach %s ended with %d\nstdout: %s\nstderr: %s", strings.Join(argv, " "), r.Code, r.Stdout, r.Stderr)
				}
			}
		})
	}
}
