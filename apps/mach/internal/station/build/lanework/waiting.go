package lanework

import (
	"fmt"
	"slices"
	"strings"

	"mach/internal/station/build/core"
	"mach/internal/store"
)

// counted is the places other tickets use, when already counted.
type counted struct {
	used   int
	others []OtherTicket
}

// LaneStatus is a lane's status: build.json's, or, for an open lane, its own lane.json's (a lane marks itself done).
// 0.38.1: build.py lane_status.
func LaneStatus(b *core.Build, e *core.LaneEntry) string {
	if e.Status == "open" {
		var own struct {
			Status string     `json:"status"`
			Rest   store.Rest `json:"-"`
		}
		_, _ = store.ReadOr(ticketOf(b).File("lanes", e.Lane, "lane.json"), &own)
		if own.Status == "open" || own.Status == "done" {
			return own.Status
		}
		return "open"
	}
	return e.Status
}

// ownLanesAtWork are this ticket's lanes handed out and not finished: each holds one builder's place.
func ownLanesAtWork(b *core.Build, l *core.Lanes) []string {
	var out []string
	for i := range l.Lanes {
		if e := &l.Lanes[i]; e.Status == "open" && LaneStatus(b, e) == "open" {
			out = append(out, e.Lane)
		}
	}
	return out
}

// names is a list as a sentence says it: "L1", "L1 and L2", "L1, L2 and L3".
func names(items []string) string {
	switch len(items) {
	case 0:
		return ""
	case 1:
		return items[0]
	}
	return strings.Join(items[:len(items)-1], ", ") + " and " + items[len(items)-1]
}

// waitingWords is the one sentence a person reads for lanes that wait: which lanes, the limit, and who uses the places.
// 0.38.1: build.py waiting_words.
func waitingWords(lanes, own []string, used int, others []string, cap, setting int) string {
	who, verb := "Lane "+names(lanes), "waits"
	if len(lanes) > 1 {
		who, verb = "Lanes "+names(lanes), "wait"
	}
	mine, ours := "", ""
	if len(own) > 0 {
		ours = "lane " + names(own)
		if len(own) > 1 {
			ours = "lanes " + names(own)
		}
		mine = ours + " of this ticket"
	}
	theirs := ""
	if len(others) > 0 {
		theirs = "ticket " + names(others)
		if len(others) > 1 {
			theirs = "tickets " + names(others)
		}
	}
	if len(own) > 0 && len(own) >= setting {
		s, are := "s", "is"
		if setting == 1 {
			s = ""
		}
		if len(own) > 1 {
			are = "are"
		}
		return fmt.Sprintf("%s %s for one of this ticket's lanes to finish: build.max_lanes lets %d lane%s of one ticket run at once, and %s %s at work.",
			who, verb, setting, s, names(own), are)
	}
	if used+len(own) < cap {
		return fmt.Sprintf("%s %s to be started: a builder place is free again (%d of %d in use, factory.max_builders), and the line starts it "+
			"at its next lanes-start.", who, verb, used+len(own), cap)
	}
	if used >= cap && len(own) > 0 {
		by := ""
		if theirs != "" {
			by = " by " + theirs
		}
		return fmt.Sprintf("%s %s for a free builder place: all %d are in use%s, and this ticket keeps one place of its own for %s (factory.max_builders).",
			who, verb, cap, by, ours)
	}
	var parts []string
	for _, p := range []string{theirs, mine} {
		if p != "" {
			parts = append(parts, p)
		}
	}
	by := ""
	if len(parts) > 0 {
		by = ", by " + strings.Join(parts, " and by ")
	}
	return fmt.Sprintf("%s %s for a free builder place: %d of %d are in use%s (factory.max_builders).", who, verb, used+len(own), cap, by)
}

// waitingRecord is lanes.waiting for the lanes that could start but wait, or nil when none waits. 0.38.1: build.py
// waiting_record.
func waitingRecord(b *core.Build, l *core.Lanes, waiting []string, granted int, c *counted) *Waiting {
	if len(waiting) == 0 {
		return nil
	}
	if c == nil {
		used, others := OthersUsing(b, core.ClaimLimit(b.Config))
		c = &counted{used, others}
	}
	tickets := []string{}
	for _, o := range c.others {
		if o.Ticket != "" {
			tickets = append(tickets, o.Ticket)
		}
	}
	cap := core.MaxBuilders(b.Config)
	return &Waiting{At: b.Stamp(), Lanes: append([]string{}, waiting...), Granted: granted, MaxBuilders: cap, UsedByOthers: c.used, OtherTickets: tickets,
		Why: waitingWords(waiting, ownLanesAtWork(b, l), c.used, tickets, cap, core.MaxLanes(b.Config))}
}

// stillWaiting are the lanes of the recorded wait that still wait: not handed out since, not finished and not handed
// back. 0.38.1: build.py still_waiting.
func stillWaiting(b *core.Build, l *core.Lanes) []string {
	earlier := waitingOf(l)
	if earlier == nil {
		return nil
	}
	atWork := ownLanesAtWork(b, l)
	var left []string
	for _, name := range earlier.Lanes {
		e := l.Entry(name)
		if e != nil && (e.Status == "planned" || e.Status == "open") && !slices.Contains(atWork, name) && LaneStatus(b, e) != "done" {
			left = append(left, name)
		}
	}
	return left
}

// refreshWaiting says again why the lanes that wait still wait (a lane finished or was handed back, so the places in
// use changed), or clears the record when none does. Changes l; true when it changed. The caller holds the lanes' lock
// and writes build.json. 0.38.1: build.py refresh_waiting.
func refreshWaiting(b *core.Build, l *core.Lanes) bool {
	earlier := waitingOf(l)
	if earlier == nil {
		return false
	}
	if l.State != "open" {
		setWaiting(l, nil)
		return true
	}
	now := waitingRecord(b, l, stillWaiting(b, l), earlier.Granted, nil)
	if now != nil && earlier.Why == now.Why && slices.Equal(earlier.Lanes, now.Lanes) {
		return false
	}
	setWaiting(l, now)
	return true
}

// RefreshWaitingOnDisk is refreshWaiting for a lane's own command, which holds the lanes' lock and never build.json in
// memory: build.json is read again and written only when the wait changed. It never stops the lane's step. Core calls
// it when a lane's last task is done (Wire). 0.38.1: build.py refresh_waiting_on_disk.
func RefreshWaitingOnDisk(lane *core.Build) {
	ticket := ticketOf(lane)
	rec, err := core.ReadRecord(ticket.Path)
	if err != nil || rec.Lanes == nil || waitingOf(rec.Lanes) == nil {
		return
	}
	view := *ticket
	view.Record = rec
	// Only the disk is written: the ticket's build in memory may hold changes of its own (lanes-open recovering a lane's
	// last task), which its own save writes over this, as 0.38.1's did.
	if refreshWaiting(&view, rec.Lanes) {
		rec.UpdatedAt = lane.Stamp()
		_ = store.Write(ticket.Path, rec)
	}
}

// fewerWords is why fewer lanes were started now than are left to build. 0.38.1: build.py fewer_words.
func fewerWords(started, left int, limitedBy string, ownPlace bool) string {
	if ownPlace {
		return fmt.Sprintf("Only %d started because every builder's place on this machine is in use (%s): this ticket keeps its own place, so one "+
			"lane runs now and the others follow as places come free. ", started, limitedBy)
	}
	return fmt.Sprintf("Only %d of the %d started now, because of the limits in force (%s); the others follow as places come free. ", started, left, limitedBy)
}

// goSequential: the lanes are not opened, and the plan is built one task at a time in the ticket's working copy, as
// without lanes (design 7.1). Recorded on the lane record and as a deviation for the reviewers; build.json is written
// under the lanes' lock (the caller holds it). 0.38.1: build.py go_sequential.
func goSequential(b *core.Build, l *core.Lanes, why string, granted int, d Decided) (*LanesOpenAnswer, error) {
	d.Why, d.DecidedAt = why, b.Stamp()
	l.State = "sequential"
	restMerge(&l.Rest, d)
	clearWaiting(l) // no lane waits: the plan is built one task at a time
	for i := range l.Lanes {
		l.Lanes[i].Status = "sequential"
	}
	dev := b.Deviation("", "lanes-sequential", why)
	dev.By = "build station"
	devSet(dev, map[string]any{"lanes": len(l.Lanes), "granted": granted, "cause": d.Cause})
	if err := b.Save(); err != nil {
		return nil, err
	}
	b.Gate("build.lanes-open", "refuse", "sequential", false, map[string]any{"lanes": len(l.Lanes), "granted": granted})
	return &LanesOpenAnswer{Status: "SEQUENTIAL", Lanes: []OpenedLane{}, Why: why, Recorded: "A deviation for the reviewers, with this reason.",
		Next: fmt.Sprintf("%s next %s", b.Command(), b.ID)}, nil
}
