package belt

import (
	"mach/internal/cli"
	"mach/internal/work"
)

// What intake (pull, schedule, dispatch) asks the belt about who is driving: the ticket a supervised execution runs
// for, whether a person drives, and where a belt run starts.

// Scope is the one ticket the supervised execution this runs inside was started for; "" when a person drives. An
// execution the intake ledger does not record may work on no ticket: refused. 0.38.1: run.py execution_scope.
func (b *Belt) Scope(c *cli.Call) (string, error) {
	if c.Env(work.ExecutionEnv) == "" {
		return "", nil
	}
	r, err := b.open(c)
	if err != nil {
		return "", err
	}
	return r.scope()
}

// PersonDriving reports whether a person's conversation (or a belt workflow a person started) is asking: no supervised
// execution, and holder is no execution's. 0.38.1: run.py person_driving.
func (b *Belt) PersonDriving(c *cli.Call, holder string) bool {
	r, err := b.open(c)
	if err != nil {
		return c.Env(work.ExecutionEnv) == ""
	}
	return r.personDriving(holder)
}

// Place is what a belt run starts with, so it looks for nothing: the project, the mach program and the holder it works
// under (the same as `where`), in the one shape an execution's belt run is given it too (work.Place). 0.38.1: run.py
// belt_place.
func (b *Belt) Place(c *cli.Call) map[string]any {
	w, _ := b.where(c)
	return work.Place{Project: w.Project, Mach: w.Mach, Holder: w.Holder}.Args()
}

// FreshWords is what a person's start did to each ticket's rounds, said once the caller knows where each ticket that had
// used all its rounds really carries on (carrying: ticket -> "factory" or "here"). 0.38.1: run.py fresh_words.
func FreshWords(done Fresh, carrying map[string]string) []string { return freshWords(done, carrying) }
