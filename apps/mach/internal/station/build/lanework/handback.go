package lanework

import (
	"fmt"
	"strings"

	"mach/internal/refusal"
	"mach/internal/station/build/core"
)

// HandBackFlags are hand-back's flags.
type HandBackFlags struct {
	Lane   string
	Reason string // why the lane cannot finish; it goes to the reviewers
	Holder string // the lane's holder, when the builder names it; "" checks nothing
}

// HandBackAnswer is hand-back's answer.
type HandBackAnswer struct {
	Status     string   `json:"status"` // HANDED_BACK
	Lane       string   `json:"lane"`
	Finished   []string `json:"finished"`
	HandedBack []string `json:"handed_back"`
	Recorded   string   `json:"recorded"`
	Next       string   `json:"next"`
}

// Words is the answer for a person.
func (a *HandBackAnswer) Words() string {
	return fmt.Sprintf("Lane %s handed back %s to the ticket's builder. %s\n%s", a.Lane, strings.Join(a.HandedBack, ", "), a.Recorded, a.Next)
}

// HandBack gives a lane's remaining tasks back to the ticket's builder when the lane cannot finish (it truly needs a file
// another lane owns, or anything else its builder or the driver says). Nothing is lost and nothing is undone: the lane's
// finished tasks still land at the join, and its unfinished ones become pending on the ticket's branch, built one at a
// time after the join under the ticket's gates, where every landed file is in reach. Recorded as a deviation with the
// reason. Only build.json is written, under the lanes' lock; from then on the lane's own commands refuse and say so.
// 0.38.1: build.py cmd_hand_back.
func HandBack(b *core.Build, f HandBackFlags) (*HandBackAnswer, error) {
	if err := b.RequireStarted(); err != nil {
		return nil, err
	}
	reason := strings.Join(strings.Fields(f.Reason), " ")
	if reason == "" {
		return nil, refusal.New("no-reason", "--reason is required: say why this lane cannot finish (for example, the file of another lane it needs). "+
			"It goes to the reviewers.")
	}
	noLanes := refusal.Newf("no-lanes", "%s is not built in lanes; there is no lane to hand back.", b.ID).
		Then(fmt.Sprintf("Its tasks are built on the ticket's branch: %s next %s", b.Command(), b.ID))
	if Record(b) == nil {
		return nil, noLanes
	}
	name := f.Lane
	var a *HandBackAnswer
	err := b.WithLanesLock(true, func() error {
		l := Record(b)
		if l == nil {
			return noLanes
		}
		entry := l.Entry(name)
		if entry == nil {
			return refusal.Newf("unknown-lane", "%s has no lane %s. Its lanes: %s.", b.ID, name, strings.Join(l.Names(), ", "))
		}
		join := fmt.Sprintf("%s join %s", b.Command(), b.ID)
		switch l.State {
		case "joined":
			return refusal.Newf("already-joined", "The lanes of %s are already joined, so every task left is built on the ticket's branch.", b.ID).
				Then(fmt.Sprintf("%s next %s", b.Command(), b.ID))
		case "sequential":
			return refusal.Newf("no-lanes", "The plan of %s is built one task at a time on the ticket's branch already; there is no lane to hand back.", b.ID).
				Then(fmt.Sprintf("%s next %s", b.Command(), b.ID))
		case "open":
		default:
			return refusal.Newf("lanes-not-open", "The lanes of %s are not open yet, so nothing has been built in lane %s.", b.ID, name).
				Then(fmt.Sprintf("To build the whole plan one task at a time on the ticket's branch instead, the line opens the lanes with a grant of "+
					"one: %s lanes-open %s --holder <holder> --grant 1.", b.Command(), b.ID))
		}
		if entry.Status == "handed-back" || entry.Status == "joined" || entry.Status == "set-aside" {
			why := ""
			if hb := handedBackOf(entry); hb != nil {
				why = hb.Reason
			}
			return refusal.Newf("already-handed-back", "Lane %s of %s was already handed back (%s).", name, b.ID, why).
				Then("When every other lane is done: " + join)
		}
		lane, err := b.Lane(name)
		if err != nil {
			return err
		}
		if err := CheckHolder(lane, f.Holder); err != nil {
			return err
		}
		finished, unfinished := []string{}, []string{}
		if len(lane.Record.Tasks) == 0 {
			unfinished = append(unfinished, entry.Tasks...)
		}
		for _, t := range lane.Record.Tasks {
			if t.Done() {
				finished = append(finished, t.ID)
			} else {
				unfinished = append(unfinished, t.ID)
			}
		}
		if len(unfinished) == 0 {
			return refusal.Newf("lane-done", "Lane %s of %s is done: every one of its tasks is built, so nothing is left to hand back.", name, b.ID).
				Then("When every lane is done: " + join)
		}
		entry.Status = "handed-back"
		entry.HandedBack = core.Raw(HandedBack{At: b.Stamp(), Reason: reason, Holder: strOr(f.Holder), FinishedThen: finished, UnfinishedThen: unfinished,
			SuiteThen: strOr(lane.Record.Suite)})
		detail := fmt.Sprintf("Lane %s handed its remaining tasks (%s) back to the ticket's builder, to be built one at a time after the join: %s",
			name, strings.Join(unfinished, ", "), reason)
		if len(finished) > 0 {
			detail += fmt.Sprintf(". Its finished tasks (%s) land at the join.", strings.Join(finished, ", "))
		} else {
			detail += "."
		}
		d := b.Deviation("", "lane-handed-back", detail)
		d.Lane = name
		devSet(d, map[string]any{"tasks": unfinished, "finished": finished, "reason": reason, "holder": strOr(f.Holder)})
		refreshWaiting(b, l) // its place is free now: a lane that waits says so again
		if err := b.Save(); err != nil {
			return err
		}
		ready := true
		for i := range l.Lanes {
			other := &l.Lanes[i]
			if other.Status == "handed-back" {
				continue
			}
			view, err := b.Lane(other.Lane)
			if err != nil || view.Record.Status != "done" {
				ready = false
			}
		}
		a = &HandBackAnswer{Status: "HANDED_BACK", Lane: name, Finished: finished, HandedBack: unfinished,
			Recorded: "A deviation for the reviewers, with the reason."}
		if ready {
			a.Next = fmt.Sprintf("Every lane is done or handed back: %s. The handed-back tasks are then built on the ticket's branch: %s next %s",
				join, b.Command(), b.ID)
		} else {
			a.Next = "A lane builder stops here and reports. The other lanes carry on; when every lane is done or handed back: " + join + "."
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	b.Gate("build.hand-back", "pass", "lane-handed-back", true, map[string]any{"lane": name})
	return a, nil
}
