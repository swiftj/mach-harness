package belt

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"mach/internal/cli"
	"mach/internal/factory/supervise/executor"
	"mach/internal/work"
)

// What the other parts of the Factory ask the belt about the worker on a ticket, and the take-over a person's decision
// makes: decide, the supervisor and pull call these.

// Resolve is the ticket a person typed, as the Factory resolves it: a bare number names the one known ticket with that
// number; the ID is checked. 0.38.1: run.py resolve_ticket with known_tickets.
func (b *Belt) Resolve(c *cli.Call, given string) (string, error) {
	r, err := b.open(c)
	if err != nil {
		return "", err
	}
	id, _, err := r.resolve(given)
	return id, err
}

// StoppedHolders is, for a person's pull or decision, the holders of this ticket's Factory executions known to have
// stopped, so a claim one of them left holds nothing. Stopped: recorded as ended in the ledger; or recorded as running
// but its folder says it ended (a result, or the mark left when it was paused), or its wrapper process is gone.
// 0.38.1: run.py stopped_execution_holders.
func (b *Belt) StoppedHolders(c *cli.Call, ticket string) []string {
	r := &run{c: c, project: c.Project, env: work.EnvOf(c)}
	return b.stoppedHolders(r, ticket)
}

func (b *Belt) stoppedHolders(r *run, ticket string) []string {
	var stopped []string
	l := r.intake()
	for _, id := range sortedKeys(l.Executions) {
		x := l.Executions[id]
		if !executionIDRE.MatchString(id) || x.TicketID != ticket {
			continue
		}
		if slices.Contains([]string{"finished", "unknown", "released"}, x.State) {
			stopped = append(stopped, ExecutionHolder(id))
			continue
		}
		home, err := executor.Folder(r.project, id)
		result := err == nil && exists(filepath.Join(home, "result.json"))
		alive := b.n.Alive == nil || b.n.Alive(r.c, x.WrapperPid, id)
		if result || executor.PausedHow(r.project, id) != "" || !alive {
			stopped = append(stopped, ExecutionHolder(id))
		}
	}
	return stopped
}

func exists(path string) bool { _, err := os.Lstat(path); return err == nil }

// HeldByWorker is who holds a fresh claim on this ticket's current step, in a sentence; "" when nobody does, or the
// holder was a Factory execution that has stopped. Reads only. 0.38.1: run.py held_by_worker.
func (b *Belt) HeldByWorker(c *cli.Call, ticket string) string {
	r, err := b.open(c)
	if err != nil {
		return ""
	}
	t, err := r.ticket(ticket)
	if err != nil {
		return ""
	}
	limit := work.ClaimMinutes(r.cfg)
	held := t.CurrentClaim(limit)
	if held == nil || slices.Contains(b.stoppedHolders(r, ticket), held.Holder) {
		return ""
	}
	return strings.TrimRight(held.InWords(limit), ".")
}

// FactoryRun reports whether the fresh claim on this ticket's step is a supervised execution's (a Factory run), for what
// "Take it over" says. 0.38.1: run.py held_by_factory_run.
func (b *Belt) FactoryRun(c *cli.Call, ticket string) bool {
	r, err := b.open(c)
	if err != nil {
		return false
	}
	t, err := r.ticket(ticket)
	if err != nil {
		return false
	}
	held := t.CurrentClaim(work.ClaimMinutes(r.cfg))
	if held == nil {
		return false
	}
	_, factory := r.executionHolders()[held.Holder]
	return factory
}

// TookOver is what a person's take-over did: whether another worker held the step, which step and since when, whether
// that worker was a Factory run, one sentence about what happened to it, and any further sentences (files kept aside,
// a run that could not be stopped).
type TookOver struct {
	Taken      bool
	Step       *string
	Since      *string
	FactoryRun bool
	Other      string
	Said       []string
}

// TakeOver is the take-over a person's decision makes: the same as `next` makes when a person names the ticket. The
// other worker is displaced (every station refuses it at its next call), a live Factory run on the ticket is ended (not
// stopped for a person, no attempt counted), and a build step's uncommitted files are kept aside. The person's own claim
// is then let go at once, so whoever carries the ticket on next takes the step without being held by it. It refuses,
// changing nothing, when the step could not be taken. Whose the ticket is afterwards is the caller's: the supervisor
// gives it back to the Factory when the person said so. 0.38.1: run.py decide_take_over.
func (b *Belt) TakeOver(c *cli.Call, ticket string) (*TookOver, error) {
	r, err := b.open(c)
	if err != nil {
		return nil, err
	}
	t, err := r.ticket(ticket)
	if err != nil {
		return nil, err
	}
	limit := work.ClaimMinutes(r.cfg)
	factoryRun := false
	if before := t.CurrentClaim(limit); before != nil {
		_, factoryRun = r.executionHolders()[before.Holder]
	}
	nobody := &TookOver{Other: "No other worker holds the step now, so there was nothing to take over.", Said: []string{}}
	found, err := b.next(r, ticket, false, false)
	if err != nil {
		return nil, err
	}
	if _, cellErr := t.Cell(); found.Stop || cellErr != nil {
		return nobody, nil
	}
	claimed, err := b.claimStep(r, found, "", true, true, true)
	if err != nil {
		return nil, fmt.Errorf("MACH could not take %s over (%w), so nothing was changed. /mach %s in Claude Code takes it over there", ticket, err, ticket)
	}
	if mine := claimed.Holder; mine != "" {
		if held := t.ReadClaim(); held != nil && held.Holder == mine {
			_ = os.Remove(t.Path("claim.json")) // the step is free for the next driver: nobody is held by the person's claim
			_ = t.OpenTakeover()                // whoever carries it on first sets aside what the displaced worker left
		}
	}
	builders := slices.ContainsFunc(claimed.Warnings, func(w string) bool { return strings.HasPrefix(w, "Another worker's builders") })
	if claimed.TookOver == nil && !builders {
		return &TookOver{Other: "The other worker's claim had already lapsed, so no other worker holds the step now.", Said: []string{}}, nil
	}
	step, since := found.Action, ""
	if claimed.TookOver != nil {
		since = claimed.TookOver.At
		if claimed.TookOver.Step != "" {
			step = claimed.TookOver.Step
		}
	}
	const notStopped = "It was a Factory execution on this machine, and MACH could not"
	said := []string{}
	for _, w := range claimed.Warnings {
		if strings.HasPrefix(w, "The worker that was taken over") || strings.HasPrefix(w, notStopped) {
			said = append(said, w)
		}
	}
	at := work.Clock(since, r.now())
	var other string
	switch {
	case factoryRun && !slices.ContainsFunc(claimed.Warnings, func(w string) bool { return strings.HasPrefix(w, notStopped) }):
		other = fmt.Sprintf("It was a Factory run, handed the %s step at %s: MACH ended that run, and its worker stops at its next step.", step, at)
	case factoryRun:
		other = fmt.Sprintf("It was a Factory run, handed the %s step at %s: its worker stops at its next step.", step, at)
	default:
		other = fmt.Sprintf("Another worker had been handed the %s step at %s: it stops at its next step, and nothing it had not committed is used.", step, at)
	}
	out := &TookOver{Taken: true, Step: &step, FactoryRun: factoryRun, Other: other, Said: said}
	if since != "" {
		out.Since = &since
	}
	return out, nil
}
