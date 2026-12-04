package belt

import (
	"fmt"
	"strings"

	"mach/internal/cli"
	"mach/internal/factory/belt/pickup"
	"mach/internal/work"
)

// Fresh is what a person's start did to the tickets' rounds.
type Fresh struct {
	Reset         []string
	CarriedOn     []string
	Unparked      []Unparked
	SkippedParked []string
	Said          []string
}

// Unparked is a parked ticket a person's naming unparked, and its parking.
type Unparked struct {
	TicketID string
	Was      *work.Parking
}

// gitName is the project's git config user.name, or "a person".
func (r *run) gitName() string {
	name, _ := r.git(r.project, "config", "user.name")
	name = strings.Join(strings.Fields(name), " ")
	if len([]rune(name)) < 2 {
		return "a person"
	}
	return name
}

// StartAfresh is a person starting the line for these tickets (pull, factory start or resume with start "factory";
// naming them, "ticket"), for the other parts of the Factory: freshRounds below.
func (b *Belt) StartAfresh(c *cli.Call, tickets []string, via, start string) (Fresh, error) {
	r, err := b.open(c)
	if err != nil {
		return Fresh{}, err
	}
	return b.freshRounds(r, tickets, via, start), nil
}

// freshRounds is a person starting the line (pull, factory start or resume, or naming the ticket, start "ticket"): each
// ticket's rounds count from zero again. A ticket stopped for its rounds is carried on from the build station's revision
// with its last findings, and the supervisor's attempt count and hold for it are cleared, so it is picked up again.
// Nothing built is redone and no record is written over. Never inside a supervised execution, so the Factory on its own
// never gets a fresh set. A ticket a person parked is left exactly as it is when the start is the whole line's; a person
// who named it unparks it (how: named) and it is then carried on like any other ticket they named.
func (b *Belt) freshRounds(r *run, tickets []string, via, start string) Fresh {
	var done Fresh
	if r.supervised() {
		return done
	}
	if via == "" {
		via = "terminal"
	}
	by := r.gitName()
	seen := map[string]bool{}
	for _, id := range tickets {
		if seen[id] {
			continue
		}
		seen[id] = true
		t, err := r.ticket(id)
		if err != nil || !t.Started() {
			continue
		}
		cell, err := t.Cell()
		if err != nil {
			continue
		}
		if cell.IsParked() {
			if start != "ticket" {
				done.SkippedParked = append(done.SkippedParked, id) // a person parked it: a start of the whole line leaves it alone
				continue
			}
			was := *cell.Parked
			if _, err := t.Unpark(by, via, "named"); err != nil {
				done.SkippedParked = append(done.SkippedParked, id) // it stays parked; the next step says so, and how to unpark it
				continue
			}
			done.Unparked = append(done.Unparked, Unparked{TicketID: id, Was: &was})
		}
		// A stop after agents that could not reach the API is lifted by a person's start too.
		_, _ = pickup.CarryOn(r.project, id, by, r.now())
		answer := t.StartAfresh(r.cfg, by, via, start)
		if answer == nil {
			continue
		}
		done.Reset = append(done.Reset, id)
		if answer.Status == "CARRIED_ON" {
			done.CarriedOn = append(done.CarriedOn, id)
		}
	}
	done.Said = freshWords(done, nil)
	if len(done.Reset) > 0 {
		if b.n.ReleaseHolds != nil {
			b.n.ReleaseHolds(r.c, done.Reset)
		}
		if b.n.Wake != nil { // a running supervisor looks again now, so a ticket carried on is picked up at once
			b.n.Wake(r.project, "fresh-rounds")
		}
	}
	return done
}

// freshWords is what a person's start did to each ticket's rounds, as is true: a ticket that had used all its rounds is
// said to be carried on only where work really started on it (carrying: ticket -> "factory" or "here"); otherwise it has
// a fresh set and is carried on by the next start.
func freshWords(done Fresh, carrying map[string]string) []string {
	var said []string
	for _, u := range done.Unparked { // 0.37.0: naming a parked ticket unparks it; said in one line
		was := "It was parked."
		if u.Was != nil {
			c := work.Cell{Parked: u.Was}
			if w := c.ParkedWords(); w != "" {
				was = w
			}
		}
		said = append(said, fmt.Sprintf("Ticket %s was parked (%s). You named it, so MACH unparked it and carries it on from where it stopped.",
			u.TicketID, strings.TrimRight(was, ".")))
	}
	for _, id := range done.CarriedOn {
		switch carrying[id] {
		case "factory":
			said = append(said, fmt.Sprintf("Ticket %s had used all its rounds; MACH gave it a fresh set and the Factory is carrying it on from the last findings.", id))
		case "here":
			said = append(said, fmt.Sprintf("Ticket %s had used all its rounds; MACH gave it a fresh set and carries it on here from the last findings.", id))
		default:
			said = append(said, fmt.Sprintf("Ticket %s had used all its rounds; MACH gave it a fresh set. Its next step is the builder's revision from the "+
				"last findings, which the Factory or %s %s carries on.", id, Skill("run"), id))
		}
	}
	var others []string
	for _, id := range done.Reset {
		if !contains(done.CarriedOn, id) {
			others = append(others, id)
		}
	}
	switch len(others) {
	case 0:
	case 1:
		said = append(said, "Ticket "+others[0]+" starts with a fresh set of rounds.")
	default:
		said = append(said, "Tickets "+strings.Join(others[:len(others)-1], ", ")+" and "+others[len(others)-1]+" start with a fresh set of rounds.")
	}
	return said
}
