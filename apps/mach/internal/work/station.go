package work

import (
	"context"
	"errors"
	"slices"
	"time"

	"mach/internal/cli"
	"mach/internal/refusal"
	"mach/internal/workspace"
)

// What every station does around one command on a ticket, written once here: the intent station is in this package,
// and every other station imports it. 0.38.1: each station's main and guarded, with claim.py station_stop, watch and
// record, and workspace.py around.

// SettleFunc is workspace.Settle, or a test's stand-in.
type SettleFunc func(ctx context.Context, project string, t workspace.Ticket, before, restoring bool, now time.Time) error

// StationCall is how one station command runs on a ticket; each station's differences are its fields.
type StationCall struct {
	// Holder is the --holder given: the holder this step was claimed for, or "".
	Holder string
	// Changes says the command changes something: a holderless call of it is refused while a take-over stands (0.38.1:
	// a command not in the station's READS).
	Changes bool

	// Station and Gate are the lifecycle station and gate a refusal is recorded under, as gate.evaluated; Gate "" records
	// none (a command whose refusal is not a gate). GateData is added to the record (the task, the seat, ...).
	Station, Gate string
	GateData      map[string]any
	// OwnGates are refusal codes the command records itself, with more to say; a Recorded refusal is never recorded
	// again either.
	OwnGates []string

	// Settle keeps a ticket whose working copy is a clone in line with the project before and after the command; nil
	// leaves it alone. NoRestore: a working copy that is gone is not made again first (cleanup, which removes it).
	Settle    SettleFunc
	NoRestore bool

	// Quiet commands read and write cell.json alone: no take-over watch, no sync, nothing recorded as a station's
	// commit (intent park, unpark, dependency-waive). The take-over stop still applies.
	Quiet bool

	// WatchInAnswer puts the warning about commits made outside the stations into an *Answer's warnings, where an
	// agent reads it with the result; otherwise (and for any other answer) it is a note on the way.
	WatchInAnswer bool
}

// Recorded is a refusal the command already put on the lifecycle log; RunStation does not record it again.
type Recorded struct{ *refusal.Refusal }

func (r Recorded) Unwrap() error { return r.Refusal }

// RunStation runs one station command on this ticket, in 0.38.1's order:
//
//  1. a holder a person's take-over displaced is refused (taken-over), and so is a holderless call that changes
//     something while the take-over stands;
//  2. the commits made on the branch outside the stations since a take-over are said, once, and noted for the reviewers;
//  3. a clone is brought in line with the project, the command runs, and the project takes what it committed (the
//     ticket's record is read again after the command, so a ticket the command opened is settled too);
//  4. a command that went through ends on a station's commit, never warned about later;
//  5. a refusal, the take-over's included, is recorded as gate.evaluated under o.Gate.
//
// A ticket MACH has not started has no take-over, no clone and no log, so each step does nothing for it.
func (t *Ticket) RunStation(c *cli.Call, o StationCall, run func() (any, error)) (any, error) {
	value, err := t.runStation(c, o, run)
	t.recordRefusal(o, err)
	return value, err
}

func (t *Ticket) runStation(c *cli.Call, o StationCall, run func() (any, error)) (any, error) {
	if cfg, err := t.Config(); err == nil {
		if stop := t.StationStop(o.Holder, o.Changes, ClaimMinutes(cfg)); stop != "" {
			return nil, refusal.New("taken-over", stop)
		}
	}
	if o.Quiet {
		return run()
	}
	watched := t.Watch(c)
	if watched != "" && !o.WatchInAnswer {
		c.Out.Note("warning: %s", watched)
	}
	value, err := t.settled(c, o, run)
	if err == nil {
		t.AfterStation(c)
	}
	if watched != "" && o.WatchInAnswer {
		if a, ok := value.(*Answer); ok && a != nil {
			if a.Fields == nil {
				a.Fields = map[string]any{}
			}
			a.Fields["warnings"] = withWarning(a.Fields["warnings"], watched)
		} else {
			c.Out.Note("warning: %s", watched)
		}
	}
	return value, err
}

// settled runs the command with the ticket's clone kept in line (0.38.1 workspace.around). A failed sync before stops
// the command, one after a command that went through fails it, both under workspace.SyncFailed; one after a command
// that itself failed is said as a warning, so the command's own error is what the caller sees.
func (t *Ticket) settled(c *cli.Call, o StationCall, run func() (any, error)) (any, error) {
	if o.Settle == nil {
		return run()
	}
	if err := o.Settle(c, t.Project, t.workspaceTicket(), true, !o.NoRestore, c.Now()); err != nil {
		return nil, syncRefusal(err)
	}
	value, err := run()
	if after := o.Settle(c, t.Project, t.workspaceTicket(), false, false, c.Now()); after != nil {
		if err == nil {
			return value, syncRefusal(after)
		}
		c.Out.Note("warning: %s", after.Error())
	}
	return value, err
}

// recordRefusal records a refusal as gate.evaluated (0.38.1: each station's main, on its error).
func (t *Ticket) recordRefusal(o StationCall, err error) {
	r, ok := refusal.As(err)
	if !ok || o.Gate == "" || slices.Contains(o.OwnGates, r.Code) {
		return
	}
	var already Recorded
	if errors.As(err, &already) {
		return
	}
	code := r.Code
	t.Log().Gate(o.Station, o.Gate, "refuse", &code, false, o.GateData)
}

// withWarning is an answer's warnings with one more.
func withWarning(warnings any, said string) any {
	switch w := warnings.(type) {
	case []string:
		return append(w, said)
	case []any:
		return append(w, said)
	}
	return []any{said}
}
