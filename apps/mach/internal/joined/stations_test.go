package joined_test

import (
	"testing"

	"mach/internal/cli"
	"mach/internal/joined"
	"mach/internal/tree"
)

// The ticket station the program runs judges contract files by the audit station's rule.
func TestTicketsUseTheAuditStationsContractRule(t *testing.T) {
	t.Parallel()
	s := joined.Tickets()
	for path, want := range map[string]bool{"api.proto": true, "docs/openapi.yaml": true, "types/index.d.ts": true, "app/main.py": false} {
		if got := s.Needs.IsContract != nil && s.Needs.IsContract(path); got != want {
			t.Errorf("%s: a contract %v, wanted %v", path, got, want)
		}
	}
}

// Every station is in the one tree, each name once at every level.
func TestTheTreeHoldsEveryStationOnce(t *testing.T) {
	t.Parallel()
	root := tree.Root("0.50.0")
	have := map[string]bool{}
	for _, c := range root.Sub {
		have[c.Name] = true
	}
	for _, name := range []string{"version", "intent", "ticket", "slice", "build", "verify", "review", "merge", "cleanup", "audit", "observe", "idea"} {
		if !have[name] {
			t.Errorf("the tree has no %s", name)
		}
	}
	var walk func(c *cli.Command, path string)
	walk = func(c *cli.Command, path string) {
		seen := map[string]bool{}
		for _, s := range c.Sub {
			if seen[s.Name] {
				t.Errorf("%s has two commands named %s", path, s.Name)
			}
			seen[s.Name] = true
			walk(s, path+" "+s.Name)
		}
	}
	walk(root, "mach")
}
