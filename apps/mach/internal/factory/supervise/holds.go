package supervise

import (
	"os"
	"path/filepath"
	"strings"

	"mach/internal/store"
)

// What the belt and decide change in the supervisor's part of the intake ledger after a person's word: the holds and
// attempt counts it keeps for a ticket, and whose a released ticket is. Only this package writes that part.

func (f *Factory) ledgerExists() bool {
	_, err := os.Stat(filepath.Join(store.In(f.Project).Factory(), "intake", "ledger.json"))
	return err == nil
}

// ReleaseHolds clears, after a person's start, the supervisor's attempt count and hold for these tickets under the
// intake lock. A hold kept for a reason a fresh start does not change (its risk tier; a merge or cleanup whose outcome
// is not known) stays. With no intake ledger there is nothing to clear. 0.38.1: run.py release_holds.
func (f *Factory) ReleaseHolds(tickets []string) error {
	if len(tickets) == 0 || !f.ledgerExists() {
		return nil
	}
	line, err := f.requireLine()
	if err != nil {
		return err
	}
	return line.Locked(f.ctx(), "fresh-rounds", func(l Ledger) error {
		s := l.Supervisor()
		s.Fill()
		for _, ticket := range tickets {
			delete(s.Attempts, ticket)
			if held := s.Parked[ticket]; held != nil && !strings.HasPrefix(held.Reason, "Its risk tier") &&
				!strings.Contains(held.Reason, "never retried automatically") {
				delete(s.Parked, ticket)
			}
		}
		return nil
	})
}

// ReleaseHold removes the supervisor's hold on one ticket and its attempt count under the intake lock, on a person's
// decision; with announce, a hold that was there is closed with the factory.resumed event `factory resume --retry`
// writes, so a reader closes the parked row the same way. removed is whether a hold was there. 0.38.1: act.unpark.
func (f *Factory) ReleaseHold(ticket string, announce bool) (bool, error) {
	if !f.ledgerExists() {
		return false, nil
	}
	line, err := f.requireLine()
	if err != nil {
		return false, err
	}
	if l, err := line.Read(f.ctx()); err == nil { // nothing held: the ledger is not written
		s := l.Supervisor()
		if s == nil || s.Parked[ticket] == nil && s.Attempts[ticket] == nil {
			return false, nil
		}
	}
	removed := false
	err = line.Locked(f.ctx(), "decide", func(l Ledger) error {
		s := l.Supervisor()
		s.Fill()
		removed = s.Parked[ticket] != nil
		delete(s.Parked, ticket)
		delete(s.Attempts, ticket)
		if removed && announce {
			line.Attribute(f.readPolicy().RunnerID, "engineer")
			emit(l, Event{}, "factory.resumed", map[string]any{"by": "engineer", "retrying": []string{ticket}})
		}
		return nil
	})
	return removed, err
}

// GiveToSupervisor gives these released tickets' slices in the line to the supervisor, under the intake lock; a ticket
// a worker in a conversation holds, or an engineer's own ticket, is kept where it is, with why. For a person's
// take-over whose ticket the Factory carries on (0.38.1 activation.give_to_supervisor, from run.py decide_take_over).
func (f *Factory) GiveToSupervisor(tickets []string) ([]string, []NotGiven) {
	return f.giveToSupervisor(tickets)
}
