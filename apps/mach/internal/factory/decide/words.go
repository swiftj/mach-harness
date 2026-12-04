package decide

import (
	"fmt"
	"strings"
)

// Words is the listing as a short plain list: per ticket its situation, what to read first and its options. Quoted text
// is data.
func (l *Listing) Words() string {
	var lines []string
	if l.NothingWaiting && len(l.NotWaiting) == 0 {
		lines = append(lines, "Nothing is waiting on a person.")
	}
	for _, item := range l.Tickets {
		s := item.Situation
		head := fmt.Sprintf("%s (%s): %s", item.TicketID, item.State, s.Summary)
		if s.Stage != nil {
			head += " Stage: " + *s.Stage + "."
		}
		lines = append(lines, head)
		if s.Title != nil && *s.Title != "" {
			lines = append(lines, fmt.Sprintf("    title: %q", *s.Title))
		}
		for _, w := range item.Warnings {
			lines = append(lines, "    warning: "+w)
		}
		for _, a := range s.Amendments {
			var moved []string
			for _, m := range a.Moved {
				moved = append(moved, strings.Join(m.IDs, ", ")+" moved to "+m.To)
			}
			line := fmt.Sprintf("    %s, decided by %s (%s): %q Changed: %q", a.Label, a.By, orStr(a.DecidedAt, a.At), a.Words, a.Summary)
			if len(moved) > 0 {
				line += " " + strings.Join(moved, "; ") + "."
			}
			lines = append(lines, line+" "+a.Difference)
		}
		for _, p := range item.ShowFirst {
			lines = append(lines, "    read first: "+p)
		}
		for _, q := range item.Questions {
			lines = append(lines, fmt.Sprintf("    question %d: %q", q.N, q.Text))
		}
		for i, o := range item.Options {
			mark := ""
			if o.Recommended {
				mark = " (recommended)"
			}
			route := ""
			if o.Route != nil {
				route = "  [" + *o.Route + "]"
			}
			lines = append(lines, fmt.Sprintf("    %d. %s%s: %s%s", i+1, o.Label, mark, o.Does, route))
		}
		if item.Recommendation.Basis == "rule" {
			lines = append(lines, "    Why recommended: "+item.Recommendation.Why)
		}
	}
	for _, item := range l.Parked { // listed apart from what waits for a person
		words := "Parked by a person."
		if p := item.Situation.Parking; p != nil && p.Words != nil && *p.Words != "" {
			words = *p.Words
		}
		lines = append(lines, fmt.Sprintf("%s (parked): %s Unpark it: /mach unpark %s, or name it.", item.TicketID, words, item.TicketID))
	}
	for _, item := range l.AtWork { // work going on is said in one line, never as something to decide
		lines = append(lines, item.TicketID+" (at work): a worker has it now. Nothing to decide.")
	}
	for _, item := range l.WaitingFor { // nobody has to act
		why := item.Situation.Summary
		if item.Situation.Reason != nil && *item.Situation.Reason != "" {
			why = *item.Situation.Reason
		}
		lines = append(lines, item.TicketID+" (waits for a dependency): "+why)
	}
	for _, a := range l.NotWaiting {
		lines = append(lines, a.Answer)
	}
	return strings.Join(lines, "\n")
}
