package belt

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"mach/internal/station/build"
	"mach/internal/store"
	"mach/internal/work"
	"mach/internal/workspace"
)

// takenOverSteps are the steps whose worker edits the ticket's working copy: what a displaced one of them left
// uncommitted is set aside when a person takes the step over.
var takenOverSteps = []string{"build", "revise", "resolve-main", "build-lanes"}

// LanesHeld is the lanes of a ticket another worker's builders are at work in (open, and handed out or at a build
// station step less than factory.claim_minutes ago, by the build station's own rule), whose holder is neither holder nor
// one of own; nil when there are none. What anyone may be shown: which lanes, since when, until when; never the holder.
// The one rule the claim check and the schedule share (0.38.1 schedule.lanes_held).
func LanesHeld(t *work.Ticket, holder string, minutes int, now time.Time, own []string) *OtherClaim {
	if !isDir(t.Path("lanes")) {
		return nil
	}
	mine := append(append([]string{}, own...), holder)
	var at, renewed, lapses string
	var lanes []string
	for _, lane := range build.LanesAtWork(t.Dir, minutes, now) {
		h := ""
		if lane.Holder != nil {
			h = *lane.Holder
		}
		if (holder != "" || len(own) > 0) && h != "" && slices.Contains(mine, h) {
			continue
		}
		last := deref(lane.LastStepAt, "")
		handed := deref(lane.HandedAt, last)
		if handed == "" {
			handed = last
		}
		if at == "" || handed < at {
			at = handed
		}
		renewed = max(renewed, last)
		if when, ok := store.Time(last); ok {
			lapses = max(lapses, store.Stamp(when.Add(time.Duration(minutes)*time.Minute)))
		}
		lanes = append(lanes, lane.Lane)
	}
	if len(lanes) == 0 {
		return nil
	}
	return &OtherClaim{Step: "build-lanes", Stage: "building", At: at, RenewedAt: renewed, LapsesAt: lapses, Lanes: lanes}
}

// claimStep decides who works on a ticket's step. A work step is claimed for holder, or its own claim renewed. A stop is
// never claimed, and a ticket MACH has not started has nothing to claim.
//
// A person who named the ticket (named, and person: no supervised execution) is never refused because another worker
// has the step: another holder's fresh claim, and lanes another driver's builders are at work in, are taken over in this
// call, the step is handed to holder, and the answer carries warnings, said first. Without that word nothing is taken
// over and a look writes nothing: the answer is the stop saying who has the step and that naming the ticket takes it
// over. The holders taken over are displaced: every station refuses them at their next call, and their own driver's next
// `next` stops with taken-over, unless the person names the ticket again for that holder.
//
// A supervised execution keeps the one-worker rule: another holder's fresh claim turns the answer into a stop
// (worker-in-cell); it carries on at once from the same supervisor's earlier executions of the ticket once those ended.
func (b *Belt) claimStep(r *run, found *Step, holder string, takeOver, person, named bool) (*Step, error) {
	if found.Stop {
		return found, nil
	}
	id := found.TicketID
	t, err := r.ticket(id)
	if err != nil || !t.Started() {
		return found, nil
	}
	limit := work.ClaimMinutes(r.cfg)
	var gone *work.Displacement
	if holder != "" {
		gone = t.Displaced(holder)
	}
	if gone != nil && !named {
		said := strings.Replace(t.StoppedWords(gone), " Stop now and report that the ticket was taken over.", "", 1)
		s := stop(id, found.Stage, "taken-over", said+" Nothing more is done here. To take the ticket back, the person says /mach "+id+".")
		s.TakenOver = &TakenOver{At: gone.At, Step: gone.Step}
		return s, nil
	}
	takeOver = (takeOver || named) && person
	now := r.now()
	refused := func(other *work.Claim) *Step {
		public := other.Public(limit)
		view := &OtherClaim{Step: public.Step, Stage: public.Stage, At: public.At, RenewedAt: public.RenewedAt, LapsesAt: public.LapsesAt}
		var s *Step
		if person { // a look, or a routine call of a run nobody named this ticket for: it names the way to take it, and writes nothing
			s = stop(id, found.Stage, "worker-in-cell", fmt.Sprintf("Another worker was handed the %s step at %s. Say /mach %s and MACH takes it over.",
				other.Step, work.Clock(other.At, now), id))
		} else {
			s = stop(id, found.Stage, "worker-in-cell", other.InWords(limit)+" This supervised execution waits for it: it never takes a step over. "+
				"A person who names this ticket takes it over at once.")
		}
		s.OtherClaim = view
		return s
	}

	// A lane whose builder is at work belongs to the driver that started it, whatever claim.json says: another supervised
	// driver never seats builders in it. A supervised execution carries on at once from the same supervisor's earlier
	// execution of this ticket once the ledger records that one as ended; lanes whose builders a person's take-over
	// displaced hold nothing.
	var succeeded []string
	if holder != "" {
		succeeded = r.endedHolders(id)
	}
	own := append([]string{}, succeeded...)
	own = append(own, sortedKeys(t.DisplacedAll())...)
	shown := LanesHeld(t, holder, limit, now, own)
	if shown != nil && !takeOver {
		lanes, s := plural(len(shown.Lanes)), (*Step)(nil)
		if person {
			s = stop(id, found.Stage, "worker-in-cell", fmt.Sprintf("Another worker's builders are building lane%s %s of this ticket, last at %s. "+
				"Say /mach %s and MACH takes them over.", lanes, strings.Join(shown.Lanes, ", "), work.Clock(shown.RenewedAt, now), id))
		} else {
			s = stop(id, found.Stage, "worker-in-cell", fmt.Sprintf("Another worker is building lane%s %s of this ticket, since %s; its builders "+
				"last worked at %s. They count as at work until %s, or until their lanes are done; after that the next driver takes them over and "+
				"they carry on where they stopped. This supervised execution waits for them: it never takes a step over. A person who names this "+
				"ticket takes them over at once.", lanes, strings.Join(shown.Lanes, ", "), shown.At, shown.RenewedAt, shown.LapsesAt))
		}
		s.OtherClaim = shown
		return s, nil
	}

	other := t.CurrentClaim(limit)
	if holder == "" {
		if other == nil && shown == nil {
			return found, nil
		}
		if !takeOver {
			if other != nil {
				return refused(other), nil
			}
			return found, nil
		}
		holder = work.NewHolder() // a person asked with no holder: MACH takes the step over for a new one, printed with the answer
		found.Holder = holder
	}
	carriedOn := other != nil && slices.Contains(succeeded, other.Holder) && !named && !person
	if other != nil && other.Holder != holder && !takeOver && !carriedOn {
		return refused(other), nil // nothing is written: only a person who named the ticket takes a step over
	}
	if gone != nil {
		if err := t.Reinstate(holder); err != nil {
			return nil, fmt.Errorf("the claim on this step could not be recorded (%w), so the step was not handed out", err)
		}
	}
	result, err := t.Take(found.Action, holder, limit, takeOver || carriedOn)
	if err != nil {
		return nil, fmt.Errorf("the claim on this step could not be recorded (%w), so the step was not handed out", err)
	}
	if result.Refused != nil {
		return refused(result.Refused), nil
	}
	view := result.Claim.Shown(limit)
	found.Claim = &view
	warnings := append([]string{}, found.Warnings...)
	var displaced []string
	if result.Replaced != nil {
		before := result.Replaced.Public(limit)
		found.TookOver = &before
		if carriedOn {
			found.Reason += fmt.Sprintf(" Carried on from this ticket's earlier Factory execution, which has ended: it had been handed the %s step at "+
				"%s; its claim is this execution's now.", before.Step, before.At)
		} else {
			found.Reason += fmt.Sprintf(" Taken over, as a person asked: another worker had been handed the %s step at %s; its claim is replaced.",
				before.Step, before.At)
			warnings = append(warnings, t.TakenOverWarning(result.Replaced))
			displaced = append(displaced, result.Replaced.Holder)
			// A person's take-over is kept with the ticket: cleanup keeps the archive of a ticket a person decided on.
			_ = store.Append(t.Path("takeovers.jsonl"), map[string]any{"step": before.Step, "from_claim_at": before.At, "at": store.Stamp(now), "by": "person"})
		}
	}
	if shown != nil && takeOver {
		them, stops := "it", "it stops"
		if len(shown.Lanes) > 1 {
			them, stops = "them", "they stop"
		}
		warnings = append(warnings, fmt.Sprintf("Another worker's builders were building lane%s %s of this ticket, last at %s. You have taken %s over; "+
			"%s at the next step, and each lane carries on where it stopped.", plural(len(shown.Lanes)), strings.Join(shown.Lanes, ", "),
			work.Clock(shown.RenewedAt, now), them, stops))
		mine := append([]string{holder}, succeeded...)
		for _, lane := range build.LanesAtWork(t.Dir, limit, now) {
			if lane.Holder != nil && *lane.Holder != "" && !slices.Contains(mine, *lane.Holder) {
				displaced = append(displaced, *lane.Holder)
			}
		}
	}
	if len(displaced) > 0 {
		if err := t.Displace(displaced, found.Action, "person", work.HeadOf(r.c, t.Path("repo")), holder); err != nil {
			return nil, fmt.Errorf("the take-over could not be recorded for the ticket (%w), so the step was not handed out", err)
		}
		warnings = append(warnings, b.stopDisplacedExecutions(r, id, displaced)...)
		if aside := r.setAsideForTakeover(t, found.Action); aside != "" {
			warnings = append(warnings, aside)
		}
	}
	if len(warnings) > 0 {
		found.Warnings = slices.Compact(dedupe(warnings))
	}
	if found.Prompt != nil {
		p := *found.Prompt + fmt.Sprintf("\nThis step is claimed for holder %s: pass --holder %s to every MACH station command you run for this ticket "+
			"(mach build, mach verify, mach review, mach merge, mach cleanup and mach intent). If a station answers that the ticket was taken over, "+
			"stop at once and report that; do nothing more on it.", holder, holder)
		if found.Action == "plan" {
			p += " When the skill claims the plan step, pass --holder " + holder + "."
		}
		found.Prompt = &p
	}
	return found, nil
}

func dedupe(list []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range list {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// stopDisplacedExecutions ends a displaced holder that is a live supervised execution on this machine, through the
// supervisor's own stop for one execution, recorded as taken over by a person (not stopped for a person, no attempt
// counted). Returns what to tell the person.
func (b *Belt) stopDisplacedExecutions(r *run, id string, holders []string) []string {
	known := r.executionHolders()
	var wanted []string
	for _, h := range holders {
		if x, ok := known[h]; ok {
			wanted = append(wanted, x)
		}
	}
	if len(wanted) == 0 {
		return nil
	}
	if b.n.StopExecution == nil {
		return []string{"It was a Factory execution on this machine, and MACH could not stop it now (the supervisor is not part of this program " +
			"yet); every station refuses it at its next call."}
	}
	var said []string
	for _, x := range wanted {
		ended, err := b.n.StopExecution(r.c, x, "taken-over")
		if err != nil {
			said = append(said, fmt.Sprintf("It was a Factory execution on this machine, and MACH could not stop it now (%s); every station refuses it "+
				"at its next call.", cutRunes(err.Error(), 160)))
			continue
		}
		for _, e := range ended {
			said = append(said, fmt.Sprintf("It was the Factory's execution %s on this machine: MACH stopped it, and the Factory leaves %s to you "+
				"from now on.", e, id))
		}
	}
	return said
}

// setAsideForTakeover keeps, when a person takes a build step over, the ticket's uncommitted files (the displaced
// worker's) in Git under refs/mach/cell-files/<ticket>/taken-over-<n>, and puts the working copy back to its last
// commit, so the new worker starts from committed work only. Other steps leave the files where they are. The sentence to
// say, or "".
func (r *run) setAsideForTakeover(t *work.Ticket, action string) string {
	if !contains(takenOverSteps, action) {
		return ""
	}
	cell, err := t.Cell()
	if err != nil || cell.Isolation != "worktree" {
		return ""
	}
	dir := t.Path("repo")
	prefix := "refs/mach/cell-files/" + t.ID + "/taken-over-"
	listed, _ := r.git(dir, "for-each-ref", "--format=%(refname)", "refs/mach/cell-files/"+t.ID+"/")
	n := 1
	for _, name := range strings.Fields(listed) {
		if strings.HasPrefix(name, prefix) {
			n++
		}
	}
	ref := fmt.Sprintf("%s%d", prefix, n)
	kept, err := work.SetAside(r.c, dir, ref, fmt.Sprintf("Uncommitted files of the worker a person took %s over from [%s]", t.ID, t.ID))
	if err != nil {
		return fmt.Sprintf("The worker that was taken over left uncommitted files on the ticket's working copy, and MACH could not keep them aside "+
			"(%s): they are still in the ticket's working copy. The build station says what to do with them at its next step.", cutRunes(err.Error(), 160))
	}
	if kept == nil {
		return ""
	}
	if isDir(filepath.Join(dir, ".git")) { // a clone: the project takes the ref now, as it holds a worktree's
		if err := workspace.SyncOut(r.c, r.project, dir, work.Val(cell.Branch)); err != nil {
			return fmt.Sprintf("The worker that was taken over left %d uncommitted file(s); they are kept under %s in the ticket's clone, but the "+
				"project could not take that ref yet (%s). The next station step tries again.", len(kept.Paths), ref, cutRunes(err.Error(), 200))
		}
	}
	return fmt.Sprintf("The worker that was taken over left %d uncommitted file(s); they are kept under %s (git checkout %s -- <file> brings one "+
		"back), and the new worker starts from the last commit.", len(kept.Paths), ref, ref)
}
