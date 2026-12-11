package belt

import (
	"cmp"
	"flag"
	"fmt"
	"regexp"
	"strings"

	"mach/internal/cli"
	"mach/internal/factory/models"
	"mach/internal/factory/pickup"
	"mach/internal/refusal"
	"mach/internal/work"
)

// Commands is the belt's commands: `mach next`, `mach status` and the rest (see the package comment).
func Commands(n Needs) []*cli.Command { return New(n).Commands() }

// Commands is the belt's commands.
func (b *Belt) Commands() []*cli.Command {
	return []*cli.Command{
		b.nextCommand(),
		{Name: "status", Summary: "the next step for every open ticket, and who is working on one now",
			Flags: func(fs *flag.FlagSet) any {
				return fs.Bool("headless", false, "no person is available to answer questions")
			},
			Run: func(c *cli.Call) (any, error) { return b.Status(c, *c.Flags.(*bool)) }},
		{Name: "where", Summary: "where the program and the project are, and a holder for a belt run", NoProject: true,
			Run: func(c *cli.Call) (any, error) { return b.where(c) }},
		{Name: "preflight", Summary: "for the belt: is this a MACH project, the audit's state, an observe pass due, tuning tickets ready; reads only",
			NoProject: true, Run: func(c *cli.Call) (any, error) { return b.preflight(c) }},
		{Name: "review-start", Summary: "start the review round and name its seats, one prompt each", Args: "<ticket> [--holder <H>]",
			Flags: stepHolder,
			Run: func(c *cli.Call) (any, error) {
				r, id, err := b.oneTicket(c)
				if err != nil {
					return nil, err
				}
				if s, err := r.outOfScope(id); err != nil || s != nil {
					return nil, scopeRefusal(s, err)
				}
				return b.SeatPanel(c, id, *c.Flags.(*string))
			}},
		{Name: "review-tally", Summary: "count the review votes", Args: "<ticket> [--holder <H>]",
			Flags: stepHolder,
			Run: func(c *cli.Call) (any, error) {
				r, id, err := b.oneTicket(c)
				if err != nil {
					return nil, err
				}
				if s, err := r.outOfScope(id); err != nil || s != nil {
					return nil, scopeRefusal(s, err)
				}
				return b.tally(c, id, *c.Flags.(*string))
			}},
		{Name: "lanes-start", Summary: "the lanes to start now, one builder each, with the grant from the free places", Args: "<ticket> --holder <H|new>",
			Flags: func(fs *flag.FlagSet) any { return laneFlagSet(fs, true) },
			Run: func(c *cli.Call) (any, error) {
				f := c.Flags.(*laneFlags)
				if len(c.Args) != 1 || *f.holder == "" {
					return nil, cli.Usagef("lanes-start takes one ticket and --holder (a token, or new)")
				}
				return b.lanesStart(c, c.Arg(0), *f.holder, *f.byPerson || *f.takeOver)
			}},
		{Name: "lanes-join", Summary: "join the built lanes on the ticket's branch and run the whole suite", Args: "<ticket>",
			Flags: func(fs *flag.FlagSet) any { return laneFlagSet(fs, false) },
			Run: func(c *cli.Call) (any, error) {
				if len(c.Args) != 1 {
					return nil, cli.Usagef("lanes-join takes one ticket")
				}
				return b.lanesJoin(c, c.Arg(0), *c.Flags.(*laneFlags).holder)
			}},
		{Name: "lanes-hand-back", Summary: "hand a lane that cannot finish back to the ticket's builder; nothing is lost", Args: "<ticket> --lane <L> --reason <why>",
			Flags: func(fs *flag.FlagSet) any { return laneFlagSet(fs, false) },
			Run: func(c *cli.Call) (any, error) {
				f := c.Flags.(*laneFlags)
				if len(c.Args) != 1 || *f.lane == "" || *f.reason == "" {
					return nil, cli.Usagef("lanes-hand-back takes one ticket, --lane and --reason")
				}
				return b.lanesHandBack(c, c.Arg(0), *f.lane, *f.reason, *f.holder)
			}},
		b.interruptedCommand(),
		b.modelUsedCommand(),
		{Name: "help", Summary: "what a person can type after /mach, grouped by what it is for; reads nothing", Args: "[<word>]", NoProject: true,
			Run: func(c *cli.Call) (any, error) { return NewHelp(c.Arg(0)), nil }},
		b.adrCommand(),
		b.policyCommand(),
	}
}

func scopeRefusal(s *Step, err error) error {
	if err != nil {
		return err
	}
	return refusal.New("out-of-scope", s.Reason).Then("A person runs it from Claude Code instead: /mach " + s.TicketID + ".")
}

// oneTicket is the one ticket a command names, a bare number resolved.
func (b *Belt) oneTicket(c *cli.Call) (*run, string, error) {
	if len(c.Args) != 1 {
		return nil, "", cli.Usagef("give one ticket")
	}
	r, err := b.open(c)
	if err != nil {
		return nil, "", err
	}
	id, _, err := r.resolve(c.Arg(0))
	return r, id, err
}

type nextFlags struct {
	headless, byPerson, takeOver, seat, belt *bool
	holder                                   *string
}

// NextAnswer is next's answer: the warnings first (who else had the work, since when), then the digest, then the step.
type NextAnswer struct {
	Digest *Digest `json:"digest"`
	Step
	ResolvedFrom string `json:"resolved_from,omitzero"`
}

func (a *NextAnswer) Words() string {
	lines := append([]string{}, a.Warnings...)
	lines = append(lines, a.Digest.Where, "A person must decide: "+a.Digest.NeedsPerson, "Time and cost: "+a.Digest.TimeAndCost)
	if a.Prompt != nil && !a.Stop {
		lines = append(lines, "", *a.Prompt)
	}
	return strings.Join(lines, "\n")
}

// BeltAnswer is only what the belt workflow reads of a step, for a relay that copies it.
type BeltAnswer struct {
	Action      string   `json:"action"`
	Stop        bool     `json:"stop"`
	Reason      string   `json:"reason"`
	Warnings    []string `json:"warnings,omitzero"`
	Stage       string   `json:"stage,omitzero"`
	Needs       string   `json:"needs,omitzero"`
	AgentType   string   `json:"agent_type,omitzero"`
	Model       string   `json:"model,omitzero"`
	Prompt      string   `json:"prompt,omitzero"`
	Holder      string   `json:"holder,omitzero"`
	Seats       []Seat   `json:"seats,omitzero"`
	SeatRefused string   `json:"seat_refused,omitzero"`
}

func (b *Belt) nextCommand() *cli.Command {
	return &cli.Command{Name: "next", Summary: "the next step for one ticket; with a holder, the step is claimed for it", Args: "<ticket>",
		Flags: func(fs *flag.FlagSet) any {
			return &nextFlags{
				headless: fs.Bool("headless", false, "no person is available to answer questions"),
				holder:   fs.String("holder", "", "claim the step for this holder: 'new' for a new one, then the token it printed"),
				byPerson: fs.Bool("by-person", false, "a person named this ticket just now: MACH takes over whatever holds it; refused in a supervised execution"),
				takeOver: fs.Bool("take-over", false, "the same as --by-person"),
				seat:     fs.Bool("seat", false, "for the belt: when the step is review, start the round and give its seats in this answer"),
				belt:     fs.Bool("belt", false, "for the belt: only the fields it reads"),
			}
		},
		Run: func(c *cli.Call) (any, error) {
			if len(c.Args) != 1 {
				return nil, cli.Usagef("next takes one ticket")
			}
			f := c.Flags.(*nextFlags)
			return b.nextFor(c, c.Arg(0), *f.headless, *f.holder, *f.byPerson || *f.takeOver, *f.seat, *f.belt)
		}}
}

// nextFor is `mach next`: the next step, claimed for the holder, with what a person's naming took over said first.
func (b *Belt) nextFor(c *cli.Call, given string, headless bool, holder string, named, seat, beltOnly bool) (any, error) {
	r, err := b.open(c)
	if err != nil {
		return nil, err
	}
	id, typed, err := r.resolve(given)
	if err != nil {
		return nil, err
	}
	if s, err := r.outOfScope(id); err != nil || s != nil {
		return nil, scopeRefusal(s, err)
	}
	made := false
	switch {
	case holder == "new" || holder == "" && named:
		holder, made = work.NewHolder(), true
	case holder != "" && !work.ValidHolder(holder):
		return nil, cli.Usagef("--holder takes 'new' or the holder token an earlier answer printed (hex)")
	}
	person := r.personDriving(holder)
	if named && !person {
		return nil, refusal.New("person-only", "--by-person is a person's word, and this runs inside a supervised Factory execution: it never "+
			"takes a step over. Nothing was claimed.").Then("A person names the ticket in Claude Code instead: /mach " + id + ".")
	}
	var fresh Fresh
	if named { // a person named it: its rounds count from zero again
		fresh = b.freshRounds(r, []string{id}, "terminal", "ticket")
	}
	var elsewhere *Elsewhere
	if named && person && b.n.TakenElsewhere != nil {
		// Asked before anything below writes: the status sync records this copy as seen now, and "has the other copy moved
		// since this one last did" must be judged against when this copy really last moved.
		elsewhere = b.n.TakenElsewhere(c, id)
	}
	if person {
		if b.n.TellAmendments != nil {
			b.n.TellAmendments(c, id)
		}
		if b.n.SyncStatus != nil && !r.supervised() {
			b.n.SyncStatus(c)
		}
	}
	found, err := b.next(r, id, headless, false)
	if err != nil {
		return nil, err
	}
	if len(fresh.Said) > 0 {
		carrying := map[string]string{}
		if !found.Stop {
			carrying[id] = "here"
		}
		found.Warnings = append(found.Warnings, freshWords(fresh, carrying)...)
	}
	if person && found.NeedsOf() == "landed-elsewhere" {
		// The meeting point: a person carries a second copy of a slice on to the merge station, which brings main in and
		// lands what this copy still changes, or closes it out when nothing differs.
		landed, _, _ := strings.Cut(found.Reason, " A person who names")
		warnings := found.Warnings
		if found, err = b.next(r, id, headless, true); err != nil {
			return nil, err
		}
		found.Warnings = append(warnings, landed+" MACH carries this copy on as you asked; at the merge it brings main in and lands only what this "+
			"copy still changes, or closes it out if everything in it is already on main.")
		if found.Action == "merge" && found.Prompt != nil {
			p := *found.Prompt + " --by-person\nA person named this ticket, and another copy of its slice landed first: the merge is a person's (--by-person)."
			found.Prompt = &p
		}
	}
	if scope, _ := r.scope(); found.Action == "cleanup" && scope != "" && found.Prompt != nil {
		p := *found.Prompt + "\nThis is a supervised Factory execution for this ticket only: do not run the observe skill, even if cleanup says " +
			"an observe pass is due. The supervisor reports a due pass to a person."
		found.Prompt = &p
	}
	if found, err = b.claimStep(r, found, holder, named, person, named); err != nil {
		return nil, err
	}
	if made && found.Holder == "" {
		found.Holder = holder
	}
	{
		// The person may have been away: another engineer's Factory may have taken this ticket's slice over meanwhile, which
		// only the slice's issue says. Said first; the step is handed out all the same, as the person asked.
		// A look-up that could not be made is one line after the others: it is no news about the ticket.
		if other := elsewhere; other != nil && other.Words != "" {
			found.TakenElsewhere = other
			if other.Unknown != "" {
				found.Warnings = append(found.Warnings, other.Words)
			} else {
				found.Warnings = append([]string{other.Words}, found.Warnings...)
			}
		}
	}
	if found.AgentType != nil && found.Model == nil && !found.Stop {
		// A builder starts on the project's build model, a verifier on its own (models.verify), with the same substitution as
		// every other step.
		if strings.HasSuffix(*found.AgentType, "verifier") {
			found.setModel(r.roleModel("verify"))
		} else {
			found.setModel(r.model("build"))
		}
	}
	if seat && found.Action == "review" && !found.Stop {
		// The belt's one question: the round is started here and its seats come back with the step.
		if panel, err := b.SeatPanel(c, id, cmp.Or(found.Holder, holder)); err != nil {
			if _, ok := refusal.As(err); !ok && !strings.Contains(err.Error(), work.NotJoined) {
				return nil, err
			}
			found.Seats, found.SeatRefused = []Seat{}, err.Error()
		} else {
			found.Seats = panel.Seats
		}
	}
	b.notifyWait(r, headless, found)
	if beltOnly {
		a := &BeltAnswer{Action: found.Action, Stop: found.Stop, Reason: found.Reason, Warnings: found.Warnings, Stage: found.StageOf(),
			Needs: found.NeedsOf(), Holder: found.Holder, Seats: found.Seats, SeatRefused: found.SeatRefused}
		a.AgentType, a.Model, a.Prompt = deref(found.AgentType, ""), deref(found.Model, ""), deref(found.Prompt, "")
		return a, nil
	}
	if !headless {
		found.Read = pagesFor(found)
	}
	answer := &NextAnswer{Digest: b.digest(r, found), Step: *found, ResolvedFrom: typed}
	answer.Digest.Faults = b.faultOffer(r)
	return answer, nil
}

// notifyWait tells the channels on for this machine, once per wait, when unattended work stopped for a person. Inside a
// supervised execution the supervisor tells them. Nothing about it changes the answer.
func (b *Belt) notifyWait(r *run, headless bool, s *Step) {
	if !headless || !s.Stop || b.n.NotifyWait == nil || contains([]string{"", "nothing", "worker-in-cell", "taken-over", "parked"}, s.NeedsOf()) {
		return
	}
	if scope, err := r.scope(); err != nil || scope != "" {
		return
	}
	b.n.NotifyWait(r.c, s.TicketID, s.StageOf(), s.NeedsOf())
}

// stepHolder is --holder on review-start and review-tally: the holder the review step was claimed for, passed on to the
// review station, which needs it once a person has taken the ticket over.
func stepHolder(fs *flag.FlagSet) any {
	return fs.String("holder", "", "the holder this step was claimed for (from next)")
}

// held is a station command's words with the holder passed on, when there is one.
func held(holder string, args ...string) []string {
	if holder == "" {
		return args
	}
	return append([]string{"--holder", holder}, args...)
}

type interruptedFlags struct {
	step, why, by, holder *string
	wait                  *bool
}

// interruptedCommand is `mach interrupted`: a worker agent ended on something not about the work (API, network, cut
// off). Record it and say whether to start the same step again after a wait or stop for a person; --wait waits for that
// time, at most 110 seconds a call.
func (b *Belt) interruptedCommand() *cli.Command {
	return &cli.Command{Name: "interrupted", Summary: "a worker agent ended on something not about the work: record it, and say whether to start the same step again",
		Args: "<ticket> --step <step> --why <code> | --wait",
		Flags: func(fs *flag.FlagSet) any {
			return &interruptedFlags{
				step:   fs.String("step", "", "the step whose agent ended: build, verify, review, revise, plan, groom, resolve-main, build-lanes"),
				why:    fs.String("why", "", "network, rate-limit, overloaded, server-error, cut-off or no-answer"),
				by:     fs.String("by", "conversation", "who saw it end: conversation or belt"),
				wait:   fs.Bool("wait", false, "wait until the time to start again, at most 110 seconds per call"),
				holder: fs.String("holder", "", "accepted and not needed: nothing is claimed"),
			}
		},
		Run: func(c *cli.Call) (any, error) {
			f := c.Flags.(*interruptedFlags)
			r, id, err := b.oneTicket(c)
			if err != nil {
				return nil, err
			}
			if s, err := r.outOfScope(id); err != nil || s != nil {
				return nil, scopeRefusal(s, err)
			}
			if *f.wait {
				return pickup.Wait(c, r.project, id, pickup.WaitAtMost, c.Now, nil), nil
			}
			if *f.step == "" || *f.why == "" {
				return nil, cli.Usagef("give --step (the step whose agent ended, such as build) and --why (one of %s), or --wait", strings.Join(pickup.Codes, ", "))
			}
			by := *f.by
			if r.supervised() {
				by = "factory"
			}
			return pickup.RecordEnding(r.project, id, *f.step, *f.why, by, Skill("run"), r.now())
		}}
}

var modelNameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:\[\]-]{0,79}$`)

type modelUsedFlags struct{ asked, used, why, tier, ticket *string }

// ModelUsed is what model-used recorded.
type ModelUsed struct {
	Recorded        models.Change `json:"recorded"`
	RememberedUntil *string       `json:"remembered_until"`
	Said            string        `json:"said"`
}

func (m *ModelUsed) Words() string { return m.Said }

// modelUsedCommand is `mach model-used`: a sub-agent could not start on the model its step named and ran on another.
// The refused one is remembered for a while, so later steps start on the one that works, and the change is recorded
// where status shows it. Only what happened is recorded.
func (b *Belt) modelUsedCommand() *cli.Command {
	return &cli.Command{Name: "model-used", Summary: "record that a sub-agent ran on another model than the one named, because that one could not be used",
		Args: "--asked <model> --used <model> --why <words>",
		Flags: func(fs *flag.FlagSet) any {
			return &modelUsedFlags{
				asked:  fs.String("asked", "", "the model the step named"),
				used:   fs.String("used", "", "the model the sub-agent ran on"),
				why:    fs.String("why", "", "what the refusal said (only its reason is kept, never the words)"),
				tier:   fs.String("tier", "", "the tier, when the step was for one: planning, contracts, build or utility"),
				ticket: fs.String("ticket", "", "the ticket the sub-agent worked on"),
			}
		},
		Run: func(c *cli.Call) (any, error) {
			f := c.Flags.(*modelUsedFlags)
			if *f.asked == "" || *f.used == "" || *f.why == "" {
				return nil, cli.Usagef("model-used takes --asked, --used and --why")
			}
			if *f.tier != "" && !contains(models.Tiers, *f.tier) {
				return nil, cli.Usagef("--tier is one of %s", strings.Join(models.Tiers, ", "))
			}
			for _, v := range []string{*f.asked, *f.used} {
				if !modelNameRE.MatchString(v) {
					return nil, refusal.Newf("model-name", "'%s' is not a model name.", cutRunes(v, 40)).
						Then("Give the names exactly as the step and the sub-agent used them.")
				}
			}
			if *f.asked == *f.used {
				return nil, refusal.New("model-unchanged", "--asked and --used are the same model, so there is no change to record.")
			}
			if *f.ticket != "" {
				if err := work.CheckID(*f.ticket); err != nil {
					return nil, err
				}
			}
			code, why, ok := models.Classify(*f.why)
			if !ok {
				code, why = "refused", "a sub-agent could not start on it"
			}
			where := "a conversation"
			if x := c.Env(work.ExecutionEnv); executionIDRE.MatchString(x) {
				where = "execution " + x
			}
			if *f.ticket != "" {
				where += ", ticket " + *f.ticket
			}
			now := c.Now().UTC()
			var entry *models.Unusable
			var change models.Change
			if err := models.Update(c.Project, func(s *models.State) error {
				entry = s.Remember(*f.asked, code, why, where, now, 0)
				change = s.RecordChange(*f.tier, *f.asked, *f.used, why, where, now)
				return nil
			}); err != nil {
				return nil, fmt.Errorf("recording the model used: %w", err)
			}
			said := fmt.Sprintf("%s ran instead of %s, because %s.", *f.used, *f.asked, why)
			answer := &ModelUsed{Recorded: change}
			if entry != nil {
				said += fmt.Sprintf(" Until %s MACH starts that work on the next model that can be used here, without asking %s first.", entry.Until, *f.asked)
				answer.RememberedUntil = &entry.Until
			} else {
				said += fmt.Sprintf(" %s is not one of MACH's tiers' models, so later steps still ask for it first.", *f.asked)
			}
			answer.Said = said
			return answer, nil
		}}
}
