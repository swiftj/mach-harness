package joined_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mach/internal/answer"
	"mach/internal/testkit"
)

// Every command of every station that only reads (each station marks them: build's reads and lanes, verify's status
// and kit listing, review's status, merge's and cleanup's plan and status, the listings), on every ticket of every 0.38.1
// fixture, answers or refuses; none fails as a fault or a usage error. Left out: idea check (it asks gh) and the
// commands that run the project's own tests (build try), which change nothing but are not a reading of records.
func TestNoReadOnlyCommandOfAnyStationFaultsOnAnyFixture(t *testing.T) {
	for _, name := range testkit.Fixtures() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p := fixture(t, name)
			ids := tickets(t, p)
			commands := [][]string{
				{"intent", "status"}, {"intent", "next-id"}, {"intent", "policies"}, {"intent", "shipped"},
				{"ticket", "list", "--all"},
				{"build", "lanes-measure"},
				{"cleanup", "status"}, {"cleanup", "orphans"}, {"cleanup", "forget", "--older-than", "0"},
				{"audit", "gate"},
				{"observe", "status"}, {"observe", "due"}, {"observe", "eval", "status"},
			}
			for _, id := range ids {
				commands = append(commands,
					[]string{"intent", "status", id}, []string{"intent", "adrs", id},
					[]string{"build", "status", id}, []string{"build", "next", id}, []string{"build", "lanes", id}, []string{"build", "lint", id},
					[]string{"verify", "status", id}, []string{"verify", "kit", id},
					[]string{"review", "status", id},
					[]string{"merge", "plan", id}, []string{"merge", "plan", id, "--by-person"}, []string{"merge", "status", id},
					[]string{"cleanup", "plan", id}, []string{"cleanup", "forget", id})
				if plan := filepath.Join(".factory", "worktrees", id, "plan.md"); p.Exists(plan) {
					commands = append(commands, []string{"build", "lanes-show", p.Path(plan)})
				}
				lanes, _ := os.ReadDir(p.Path(".factory", "worktrees", id, "lanes"))
				for _, lane := range lanes {
					if lane.IsDir() {
						commands = append(commands, []string{"build", "next", id, "--lane", lane.Name()})
					}
				}
			}
			if len(ids) == 0 && name != "waiting-on-dependency" {
				t.Fatalf("%s has no ticket", name)
			}
			ended := map[int]int{}
			for _, argv := range commands {
				r := p.Mach(argv...)
				ended[r.Code]++
				if r.Code == answer.Fault || r.Code == answer.Usage {
					t.Errorf("mach %s ended with %d\nstdout: %s\nstderr: %s", strings.Join(argv, " "), r.Code, r.Stdout, r.Stderr)
				}
			}
			t.Logf("%d commands: %d answered, %d refused", len(commands), ended[answer.Done], ended[answer.Refused])
		})
	}
}
