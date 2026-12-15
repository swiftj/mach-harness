package belt

import (
	"flag"
	"fmt"
	"mach/internal/work"
	"path/filepath"
	"strings"

	"mach/internal/cli"
	"mach/internal/refusal"
	"mach/internal/station/review"
)

// invoke runs one station command as its command line would (its own guard: the take-over stop, the clone kept in line,
// a refusal recorded as a gate), in this process: path names it under cmds ("review", "start"), args are its arguments
// and flags.
func invoke(c *cli.Call, cmds []*cli.Command, path []string, args ...string) (any, error) {
	var cmd *cli.Command
	level := cmds
	for _, name := range path {
		cmd = nil
		for _, k := range level {
			if k.Name == name {
				cmd = k
				break
			}
		}
		if cmd == nil {
			return nil, fmt.Errorf("the station has no command %s", strings.Join(path, " "))
		}
		level = cmd.Sub
	}
	if cmd.Run == nil {
		return nil, fmt.Errorf("%s is not a command that runs", strings.Join(path, " "))
	}
	fs := flag.NewFlagSet(strings.Join(path, " "), flag.ContinueOnError)
	var flags any
	if cmd.Flags != nil {
		flags = cmd.Flags(fs)
	}
	var positional []string
	for len(args) > 0 {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		if args = fs.Args(); len(args) > 0 {
			positional, args = append(positional, args[0]), args[1:]
		}
	}
	call := *c
	call.Args, call.Flags = positional, flags
	return cmd.Run(&call)
}

// Panel is a review round started and its seats named: start every seat at once, each a fresh sub-agent on its model
// with exactly its prompt, then review-tally.
type Panel struct {
	Round                 int    `json:"round"`
	MaxRounds             int    `json:"max_rounds"`
	Risk                  string `json:"risk"`
	ApprovalsNeeded       int    `json:"approvals_needed"`
	HumanApprovalRequired bool   `json:"human_approval_required"`
	DiffStat              string `json:"diff_stat"`
	Seats                 []Seat `json:"seats"`
	// ExtraSeatsSaid is one sentence for each of the project's own seats that is not seated, with what to do (0.52.0).
	ExtraSeatsSaid []string `json:"extra_seats_said,omitzero"`
	Next           string   `json:"next"`
}

func (p *Panel) Words() string {
	var seats []string
	for _, s := range p.Seats {
		seats = append(seats, s.Role+" on "+s.Model)
	}
	return fmt.Sprintf("Review round %d of %d, %s risk: seats %s.\n%s", p.Round, p.MaxRounds, p.Risk, strings.Join(seats, ", "), p.Next)
}

// SeatPanel starts the review round and names its seats (the review station's start): review-start says it, and next
// --seat carries the seats in its own answer so the belt asks once.
func (b *Belt) SeatPanel(c *cli.Call, id, holder string) (*Panel, error) {
	if b.n.Review == nil {
		return nil, notJoined("the review station")
	}
	r, err := b.open(c)
	if err != nil {
		return nil, err
	}
	value, err := invoke(c, b.n.Review.Commands(), []string{"review", "start"}, held(holder, id)...)
	if err != nil {
		return nil, err
	}
	started, ok := value.(*review.Started)
	if !ok || started == nil {
		return nil, refusal.New("review-refused", "The review station refused to start.").Then("Run mach next " + id + " to see why.")
	}
	home := skillDir(r.project, "review")
	p := &Panel{Round: started.Round, MaxRounds: started.MaxRounds, Risk: started.Risk, ApprovalsNeeded: started.ApprovalsNeeded,
		HumanApprovalRequired: started.HumanApprovalRequired, DiffStat: started.DiffStat, Seats: []Seat{}, ExtraSeatsSaid: started.ExtraSeatsSaid,
		Next: "Start every seat at once, each a fresh sub-agent of its agent_type on its model, with exactly its prompt. Then run review-tally."}
	for _, seat := range started.Panel {
		prompt := started.Prompts[seat.Role]
		if prompt == "" { // the review station's own words; built here only for a station that gives none
			roles := []string{seat.Role}
			if seat.Role == "general" {
				roles = []string{"architecture", "security", "product"}
			}
			var lists []string
			for _, role := range roles {
				lists = append(lists, filepath.Join(home, "references", role+".md"))
			}
			prompt = strings.Join([]string{
				fmt.Sprintf("You are the %s reviewer for MACH ticket %s.", seat.Role, id),
				"Brief (read first, follow exactly): " + filepath.Join(home, "references", "reviewer-brief.md"),
				"Your checklist: " + strings.Join(lists, ", "),
				"Review packet: " + started.Packet,
				"Review command: " + work.MachCommand(r.project) + " review",
			}, "\n")
		}
		chosen := r.seatModel(seat.Model)
		s := Seat{Role: seat.Role, Model: chosen.Model, AgentType: r.names.Agent("reviewer"), Prompt: prompt}
		if chosen.Changed() {
			s.ModelAsked, s.ModelWhy = chosen.Asked, chosen.Why
		}
		p.Seats = append(p.Seats, s)
	}
	return p, nil
}

// tally counts the votes (the review station's tally) and answers what it said.
func (b *Belt) tally(c *cli.Call, id, holder string) (any, error) {
	if b.n.Review == nil {
		return nil, notJoined("the review station")
	}
	return invoke(c, b.n.Review.Commands(), []string{"review", "tally"}, held(holder, id)...)
}
