package build

import (
	"fmt"
	"os"
	"path/filepath"

	"mach/internal/cli"
	"mach/internal/config"
	"mach/internal/refusal"
	"mach/internal/station/build/brief"
	"mach/internal/station/build/core"
	"mach/internal/station/build/lanework"
	"mach/internal/station/build/mainline"
	"mach/internal/station/review"
	"mach/internal/store"
	"mach/internal/work"
)

// ReviseAnswer is what revise answers: the revision round started (REVISING), or no rounds are left and the ticket stops
// for a person (ESCALATE).
type ReviseAnswer struct {
	Status          string  `json:"status"`
	LoopsUsed       int     `json:"loops_used,omitzero"` // ESCALATE
	Action          string  `json:"action,omitzero"`     // ESCALATE
	Loop            int     `json:"loop,omitzero"`
	Round           int     `json:"round,omitzero"`
	RoundsLeft      *int    `json:"rounds_left,omitzero"`
	Findings        *string `json:"findings,omitzero"`
	RoundNumber     int     `json:"round_number,omitzero"` // when a person carried it on or started it afresh
	MaxRounds       int     `json:"max_rounds,omitzero"`
	Guidance        *string `json:"guidance,omitzero"`
	CarriedOnBy     string  `json:"carried_on_by,omitzero"`
	Brief           string  `json:"brief,omitzero"`
	SyncedWithMain  *string `json:"synced_with_main,omitzero"`
	MainNote        string  `json:"main_note,omitzero"`
	Suite           string  `json:"suite,omitzero"`
	TestsAfterMerge *string `json:"tests_after_merge,omitzero"`
	// The review's notes pass (0.54.0): Status is "FIXING_NOTES", no round is used, and Notes are how many to answer.
	NotesPass bool   `json:"notes_pass,omitzero"`
	Notes     int    `json:"notes,omitzero"`
	Next      string `json:"next,omitzero"`
}

func (a *ReviseAnswer) Words() string {
	if a.Status == "ESCALATE" {
		return a.Action
	}
	if a.NotesPass {
		return lines(fmt.Sprintf("Fixing the review's notes: %d to answer, no round used.", a.Notes), "Next: "+a.Next)
	}
	out := []string{fmt.Sprintf("Revision round %d started.", a.Round)}
	if a.SyncedWithMain != nil {
		out = append(out, *a.SyncedWithMain)
	}
	if a.TestsAfterMerge != nil {
		out = append(out, *a.TestsAfterMerge)
	}
	return lines(append(out, a.MainNote, "Next: "+a.Next)...)
}

func (s *station) runRevise(c *cli.Call, o *Options) (any, error) {
	b, err := s.open(c, o.Ticket)
	if err != nil {
		return nil, err
	}
	findings := o.Findings
	if findings != "" && !filepath.IsAbs(findings) {
		findings = filepath.Join(c.Dir, findings)
	}
	return s.Revise(b, findings)
}

// Revise starts a revision round on a built ticket that review or verification sent back (0.38.1 cmd_revise): main is
// brought in first and the suite run on it; at the last round the ticket stops for a person instead.
func (s *station) Revise(b *core.Build, findings string) (*ReviseAnswer, error) {
	if err := b.RequireStarted(); err != nil {
		return nil, err
	}
	if b.Info.Stage != work.Built {
		return nil, refusal.New("wrong-stage", "A revision round starts from a built ticket that review or verification sent back.")
	}
	// The review's notes pass (0.54.0) is no new round: it never stops the ticket and never counts toward its rounds.
	if waiting := review.WaitingNotes(b.Ticket, b.Info); waiting != nil {
		return s.reviseNotes(b, waiting)
	}
	allowance := b.Ticket.Allowance()
	limit := allowance.Limit(b.Config)
	loop := b.Record.Loop + 1
	counted := loop - allowance.RoundsBase // the round just failed, as it counts
	if loop >= allowance.Last(b.Config) {
		if err := b.UpdateInfo(func(c *work.Cell) error { c.Stage = work.Blocked; return nil }); err != nil {
			return nil, err
		}
		code := "round-limit"
		b.Log().Gate("build", "round-limit", "refuse", &code, false, map[string]any{"rounds": limit})
		b.Log().Enter("build", map[string]any{"stage": "blocked", "revision": loop})
		b.Log().Exit("build", map[string]any{"outcome": "escalated", "stage": "blocked"})
		return &ReviseAnswer{Status: "ESCALATE", LoopsUsed: counted, Action: fmt.Sprintf("This ticket failed round %d and has no rounds left, so it "+
			"stops here for a person. A person carries it on with a fix: mach decide do %s carry-on, with what the builder should do "+
			"differently, or the same from the Factory Floor. The builder then gets one more round on this branch, with the findings and the "+
			"person's words, and nothing already built is redone. Do not build again until then. Label the ticket 'blocked-requires-sme', set "+
			"its state to blocked, and give the person the findings.", counted, b.ID)}, nil
	}
	if findings != "" && !isFile(findings) {
		return nil, refusal.Newf("findings-missing", "%s: findings file not found.", findings)
	}
	// Main is brought in before any revision work, so the revision is built, verified and reviewed on the code that is
	// really there. A conflict refuses here and changes nothing: no round is used, no findings copied.
	synced, err := mainline.BringUpToDate(b, mainline.AtRevise, loop, findings, "")
	if err != nil {
		return nil, err
	}
	var afterMerge *string
	if synced != nil {
		if b.Record.TestCmd != nil {
			tests := s.suite(b)
			ran, err := tests.RunTests(nil)
			switch r, refused := refusal.As(err); {
			case refused:
				setRest(&synced.Rest, "tests_after", map[string]any{"passed": nil, "not_run": r.Message})
			case err != nil:
				return nil, err
			default:
				setRest(&synced.Rest, "tests_after", mainline.TestsAfter{Passed: ran.Passed, ExitCode: ran.ExitCode, Seconds: ran.Seconds, Command: ran.Command})
				b.Record.Suite = "red"
				if ran.Passed {
					b.Record.Suite = "green"
				}
				if ran.TimedOut() {
					afterMerge = strOrNil(tests.LimitWords(ran, "carry on with the revision; its steps run the tests again", "the whole suite"))
				} else if !ran.Passed {
					afterMerge = strOrNil(fmt.Sprintf("The test suite passed when this ticket was last built and fails now that %s is merged in: the "+
						"newer code on %s and this ticket's work do not fit together yet. This revision must make the whole suite pass again.\n%s",
						synced.Main, synced.Main, ran.OutputTail))
				}
			}
		}
		known := false
		for _, m := range b.Record.MainMerges {
			if m.MergeCommit == synced.MergeCommit {
				known = true
			}
		}
		if !known {
			b.Record.MainMerges = append(b.Record.MainMerges, *synced)
		}
	}
	var copied *string
	if findings != "" {
		target := b.File(fmt.Sprintf("review-findings-%d.md", loop))
		data, err := os.ReadFile(findings)
		if err != nil {
			return nil, err
		}
		if err := store.WriteFile(target, data, 0o644); err != nil {
			return nil, err
		}
		copied = &target
	}
	b.Record.Loop = loop
	if err := b.UpdateInfo(func(c *work.Cell) error { c.Stage = work.Building; return nil }); err != nil {
		return nil, err
	}
	written := brief.Ensure(b, nil) // a revision's builder reads the same brief, written again if the plan, ADRs or commands changed
	if err := b.Save(); err != nil {
		return nil, err
	}
	carried := allowance.Current(loop)
	guidance := ""
	if carried != nil && carried.Guidance != nil {
		guidance = b.File(*carried.Guidance)
	}
	guided := guidance != "" && isFile(guidance)
	entered := map[string]any{"stage": "building", "revision": loop, "findings_copied": copied != nil, "synced_with_main": synced != nil}
	if synced != nil && synced.By == "builder" {
		entered["resolved_by_builder"] = true
	}
	if carried != nil {
		entered["carried_on_by_person"] = true
		entered["guidance"] = guided
	}
	b.Log().Enter("build", entered)
	steps := "Add one task per finding with 'add-task' (a [test] task first for any behavior that was wrong), then work them with red, green and done."
	if carried != nil {
		lead := carried.Who() + "; the findings alone say what to fix. "
		also := ""
		if guided {
			lead = carried.Who() + ", and wrote what to do in " + guidance + ". Read it first, as that person's words about this ticket. " +
				work.GuidanceFence + " "
			also = " and the person's guidance"
		}
		steps = lead + "Make the smallest change that answers the findings" + also + ". Keep everything already proven: do not redo, rewrite or " +
			"rebuild work the findings do not name. " + steps
	}
	used := allowance.Used(loop)
	left := max(limit-used, 0)
	a := &ReviseAnswer{Status: "REVISING", Loop: loop, Round: used, RoundsLeft: &left, Findings: copied,
		SyncedWithMain: strOrNil(mainline.MergeNote(synced)), MainNote: mainline.MainNote(b, synced), Suite: b.Record.Suite,
		TestsAfterMerge: afterMerge, Next: steps}
	if allowance.RoundsBase != 0 || allowance.ExtraRounds != 0 { // a person carried it on or started the line afresh
		a.RoundNumber, a.MaxRounds = loop+1, limit
	}
	if carried != nil {
		if guided {
			a.Guidance = &guidance
		}
		a.CarriedOnBy = carried.By
	}
	if written != nil {
		a.Brief = b.File(brief.File)
	}
	return a, nil
}

// setRest sets a field a record's type does not name.
func setRest(rest *store.Rest, key string, v any) {
	if raw := core.Raw(v); raw != nil {
		if *rest == nil {
			*rest = store.Rest{}
		}
		(*rest)[key] = raw
	}
}

// CarriedAnswer is carry-on's answer: the ticket carried on, and what the builder does next.
type CarriedAnswer struct {
	*work.Carried
	Next string `json:"next"`
}

func (a *CarriedAnswer) Words() string {
	return lines(fmt.Sprintf("%s is carried on: round %d of %d.", a.TicketID, a.Round, a.MaxRounds), "Next: "+a.Next)
}

func (s *station) runCarryOn(c *cli.Call, o *Options) (any, error) {
	t, err := work.At(c.Project, o.Ticket, work.EnvOf(c))
	if err != nil {
		return nil, err
	}
	cfg, err := t.Config()
	if err != nil {
		return nil, err
	}
	return CarryOn(t, cfg, o.By.Value, o.Via, o.Guidance)
}

// CarryOn is a person carrying a stopped ticket on (0.38.1 cmd_carry_on, through the one writer of rounds): one more
// round on the same branch, with the findings and their guidance.
func CarryOn(t *work.Ticket, cfg *config.Config, by, via, guidance string) (*CarriedAnswer, error) {
	done, err := t.CarryOn(cfg, work.CarryOnArgs{By: by, Via: via, Guidance: guidance})
	if err != nil {
		return nil, err
	}
	also := ""
	if done.Findings != nil {
		also = " --findings " + *done.Findings
	}
	return &CarriedAnswer{Carried: done, Next: fmt.Sprintf("The builder revises it in round %d: %s revise %s%s. Take the label "+
		"'blocked-requires-sme' off the ticket and set its state to in_progress, with the ticket skill.", done.Round, core.Cmd, t.ID, also)}, nil
}

// StatusAnswer is the build's progress.
type StatusAnswer struct {
	TicketID   string       `json:"ticket_id"`
	Stage      work.Stage   `json:"stage"`
	Loop       int          `json:"loop"`
	Suite      *string      `json:"suite"`
	Done       int          `json:"done"`
	Tasks      int          `json:"tasks"`
	Deviations int          `json:"deviations"`
	Next       *string      `json:"next"`
	Workdir    string       `json:"workdir"`
	ADRs       any          `json:"adrs"`
	Brief      *string      `json:"brief"`
	Lanes      *StatusLanes `json:"lanes,omitzero"`
}

// StatusLanes is where the lanes stand.
type StatusLanes struct {
	State   string       `json:"state"`
	Lanes   []LaneStatus `json:"lanes"`
	Waiting string       `json:"waiting,omitzero"`
}

// LaneStatus is one lane and where it stands.
type LaneStatus struct {
	Lane   string `json:"lane"`
	Status string `json:"status"`
}

func (a *StatusAnswer) Words() string {
	next := "none"
	if a.Next != nil {
		next = *a.Next
	}
	suite := "unknown"
	if a.Suite != nil {
		suite = *a.Suite
	}
	out := []string{fmt.Sprintf("%s is %s: %d of %d tasks done, the suite is %s, next %s.", a.TicketID, a.Stage, a.Done, a.Tasks, suite, next)}
	if a.Lanes != nil {
		out = append(out, "Lanes: "+a.Lanes.State+".")
		for _, l := range a.Lanes.Lanes {
			out = append(out, "  "+l.Lane+": "+l.Status)
		}
	}
	return lines(out...)
}

func (s *station) runStatus(c *cli.Call, o *Options) (any, error) {
	b, err := s.open(c, o.Ticket)
	if err != nil {
		return nil, err
	}
	return s.Status(b), nil
}

// Status is the build's progress, its ADRs and brief, and its lanes (0.38.1 cmd_status).
func (s *station) Status(b *core.Build) *StatusAnswer {
	a := &StatusAnswer{TicketID: b.ID, Stage: b.Info.Stage, Loop: b.Record.Loop, Suite: strOrNil(b.Record.Suite), Done: b.Record.DoneCount(),
		Tasks: len(b.Record.Tasks), Deviations: len(b.Record.Deviations), Workdir: b.Work(), ADRs: brief.ADRsInForce(b), Brief: strOrNil(brief.Path(b))}
	if t := b.Record.NextTask(); t != nil {
		a.Next = &t.ID
	}
	if record := lanework.Record(b); record != nil {
		l := &StatusLanes{State: record.State, Lanes: []LaneStatus{}}
		for i := range record.Lanes {
			l.Lanes = append(l.Lanes, LaneStatus{Lane: record.Lanes[i].Lane, Status: lanework.LaneStatus(b, &record.Lanes[i])})
		}
		var waiting struct {
			Why  string     `json:"why"`
			Rest store.Rest `json:"-"`
		}
		if core.Decode(record.Waiting, &waiting) {
			l.Waiting = waiting.Why
		}
		a.Lanes = l
	}
	return a
}
