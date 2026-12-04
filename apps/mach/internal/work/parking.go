package work

import (
	"errors"
	"fmt"

	"mach/internal/refusal"
)

// A person parks a ticket to say "not now" (0.37.0). A parked ticket is never picked by the Factory's own choice, gets
// no fresh rounds from a person's start of the line, takes no place under factory.max_parallel, and keeps its branch,
// working copy, records and rounds exactly as they are. Only a person unparks it: by naming it, by choosing Unpark in
// decide, or with `mach intent unpark`. Parking changes nothing but cell.json's "parked" and "parkings".

const whyLimit = 2000

// UnparkHow is how a parked ticket can come back.
var UnparkHow = []string{"named", "decide", "command"}

// IsParked reports whether the ticket is parked now.
func (c *Cell) IsParked() bool { return c.Parked != nil && c.Parked.At != "" }

// ParkedWords is one sentence a person reads: who parked it, when and why. "" when it is not parked.
func (c *Cell) ParkedWords() string {
	if !c.IsParked() {
		return ""
	}
	p := c.Parked
	by := Cut(words(p.By), 80)
	if by == "" {
		by = "A person"
	}
	said := "Parked by " + by
	if when := Cut(p.At, 10); when != "" {
		said += " on " + when
	}
	if why := Cut(words(p.Why), 300); why != "" {
		return said + ": " + why
	}
	return said + "."
}

// Parked is the answer of park.
type ParkResult struct {
	Status   string   `json:"status"` // "PARKED" or "ALREADY_PARKED"
	TicketID string   `json:"ticket_id"`
	Parked   *Parking `json:"parked"`
	Sentence string   `json:"words"`
	Now      string   `json:"now,omitzero"`
	Next     string   `json:"next"`
}

func (r *ParkResult) Words() string { return words(r.Now + " " + r.Next) }

// Park records a person's "not now". by is the person; needs is what the ticket waited for (from the Factory's next
// step), or "". Parking a parked ticket changes nothing and says so.
func (t *Ticket) Park(by, why, where, needs string) (*ParkResult, error) {
	name, err := person(t.Env, by, "Inside a supervised Factory execution nobody is here to park a ticket: a person parks it with /mach park <ticket> or in the Factory Floor.")
	if err != nil {
		return nil, err
	}
	where, err = via(where)
	if err != nil {
		return nil, err
	}
	name = Cut(name, 80)
	why = words(why)
	var result *ParkResult
	_, err = t.Update(func(c *Cell) error {
		if c.Stage.In(Finished...) {
			return refusal.Newf("finished", "%s is %s, so there is nothing to park: the Factory has nothing left to do on it.", t.ID, c.Stage)
		}
		if len([]rune(why)) < 3 {
			return refusal.New("why-missing", "--why must say, in the person's own words, why the ticket is parked.")
		}
		if len([]rune(why)) > whyLimit {
			return refusal.Newf("why-too-long", "--why holds at most %d characters; say it more briefly. Nothing was parked.", whyLimit)
		}
		if c.IsParked() {
			result = &ParkResult{Status: "ALREADY_PARKED", TicketID: t.ID, Parked: c.Parked, Sentence: c.ParkedWords(),
				Next: fmt.Sprintf("Nothing changed: %s was already parked. /mach unpark %s, or naming it (/mach %s), unparks it.", t.ID, t.ID, t.ID)}
			return errUnchanged
		}
		c.Parked = &Parking{By: name, At: t.Env.stamp(), Why: why, Via: where, Stage: Str(string(c.Stage)), Needs: Str(Cut(words(needs), 40))}
		result = &ParkResult{Status: "PARKED", TicketID: t.ID, Parked: c.Parked, Sentence: c.ParkedWords(),
			Now: fmt.Sprintf("%s is parked. Its branch, working copy, records and rounds stay exactly as they are, it takes no place, and the "+
				"Factory starts nothing on it. A step already running on it finishes, and nothing is started after it.", t.ID),
			Next: fmt.Sprintf("/mach unpark %s, or naming it (/mach %s), puts it back where it was.", t.ID, t.ID)}
		return nil
	})
	if err == errUnchanged {
		return result, nil
	}
	if err != nil {
		return nil, err
	}
	t.Log().Write(TicketParked, StationOf(Stage(Val(result.Parked.Stage))),
		map[string]any{"by": name, "why": Cut(why, 120), "via": where, "stage": result.Parked.Stage}, NoRound, false)
	return result, nil
}

// UnparkResult is the answer of unpark.
type UnparkResult struct {
	Status   string   `json:"status"` // "UNPARKED" or "NOT_PARKED"
	TicketID string   `json:"ticket_id"`
	Was      *Parking `json:"was,omitzero"`
	By       string   `json:"by,omitzero"`
	How      string   `json:"how,omitzero"`
	Now      string   `json:"now,omitzero"`
	Next     string   `json:"next,omitzero"`
}

func (r *UnparkResult) Words() string { return words(r.Now + " " + r.Next) }

// Unpark puts a parked ticket back where it was: the record moves to the end of "parkings" with how it came back.
func (t *Ticket) Unpark(by, where, how string) (*UnparkResult, error) {
	name, err := person(t.Env, by, "Inside a supervised Factory execution nobody is here to unpark a ticket: a person unparks it by naming it (/mach <ticket>), with /mach unpark <ticket>, or in the Factory Floor.")
	if err != nil {
		return nil, err
	}
	where, err = via(where)
	if err != nil {
		return nil, err
	}
	name = Cut(name, 80)
	if how == "" {
		how = "command"
	}
	if !contains(UnparkHow, how) {
		return nil, refusal.Newf("how-unknown", "--how is named, decide or command, not '%s'.", how)
	}
	var result *UnparkResult
	cell, err := t.Update(func(c *Cell) error {
		if !c.IsParked() {
			result = &UnparkResult{Status: "NOT_PARKED", TicketID: t.ID, Next: fmt.Sprintf("Nothing changed: %s is not parked.", t.ID)}
			return errUnchanged
		}
		was := *c.Parked
		entry := was
		entry.Unparked = &Unparked{By: name, At: t.Env.stamp(), Via: where, How: how}
		c.Parkings = append(c.Parkings, entry)
		c.Parked = nil
		now := fmt.Sprintf("%s is unparked by %s and is back where it was", t.ID, name)
		if c.Stage != "" {
			now += fmt.Sprintf(", at %s.", c.Stage)
		} else {
			now += "."
		}
		result = &UnparkResult{Status: "UNPARKED", TicketID: t.ID, Was: &was, By: name, How: how, Now: now}
		return nil
	})
	if err == errUnchanged {
		return result, nil
	}
	if err != nil {
		return nil, err
	}
	t.Log().Write(TicketUnpark, StationOf(cell.Stage), map[string]any{"by": name, "via": where, "how": how}, NoRound, false)
	return result, nil
}

// errUnchanged ends an Update without writing: the answer is already known.
var errUnchanged = errors.New("unchanged")

func contains[T comparable](list []T, v T) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}
