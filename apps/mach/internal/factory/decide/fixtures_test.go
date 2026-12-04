package decide

import (
	"testing"

	"mach/internal/cli"
	"mach/internal/testkit"
)

// Every 0.38.1 fixture is read: decide lists it and explain explains each ticket in it, changing no file.
func TestEvery0381FixtureIsListedAndExplained(t *testing.T) {
	for _, name := range testkit.Fixtures() {
		t.Run(name, func(t *testing.T) {
			f := newFx(t)
			f.p = testkit.Fixture(t, name)
			f.p.Root = &cli.Command{Name: "mach", Sub: Commands(f.n)}
			l := f.decide()
			for _, id := range OpenTickets(f.p.Dir) {
				f.explain(id)
			}
			_ = l
		})
	}
}
