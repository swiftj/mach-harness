package belt

import (
	"flag"
	"fmt"
	"strings"

	"mach/internal/cli"
	"mach/internal/refusal"
	"mach/internal/station/build"
	"mach/internal/station/build/core"
	"mach/internal/station/build/lanework"
	"mach/internal/work"
)

// A plan whose author divided its tasks into parts is built in lanes (M22): the build station decides which tasks, and
// records it in build.json; each lane keeps its own state in lanes/<L>/lane.json. The belt reads those files to route,
// and asks the build station (lanes-open, join, hand-back) in this process. It starts no agent: the driver (the belt
// workflow, or the run skill in a conversation) starts one builder per lane, all at once.

// laneRefusals is what the line does after each refusal of lanes-open or join, by the build station's own code: who acts
// (needs "" when the line itself carries on, worker-in-cell or free-place to wait) and the driver's next command.
var laneRefusals = map[string][2]string{
	"lane-held":       {"worker-in-cell", "wait"},
	"taken-over":      {"taken-over", "person"},
	"no-free-place":   {"free-place", "wait"},
	"lanes-not-ready": {"", "next"},
	"wrong-stage":     {"", "next"},
	"already-joined":  {"", "next"},
	"lanes-not-open":  {"", "next"},
	"lanes-not-done":  {"", "lanes-start"},
}

var laneThen = map[string]string{
	"lanes-start": "Run lanes-start again: it hands back every lane that is not done, each from where it stopped.",
	"lanes-join":  "Run lanes-join: every lane is built.",
	"next":        "Check the routing sheet (next): the build continues on the ticket's branch.",
	"wait":        "Nothing is lost: everything is on disk. Run this ticket again later and the lanes carry on where they stopped.",
	"person":      "Once a person has put right what the reason names, run this ticket again: the lanes carry on where they stopped.",
}

var handBackRefusals = map[string]string{"already-handed-back": "lanes-start", "lane-done": "lanes-start", "already-joined": "next", "no-lanes": "next",
	"lanes-not-open": "lanes-start", "lane-taken-over": "wait"}

// asideWhy is why the join set a lane aside (landing's reasons), in a few words.
var asideWhy = map[string]string{
	"same-file":          "it changed a file another lane changed",
	"frozen-test":        "it touched a test file another lane holds",
	"case-clash":         "one of its file names differs from another lane's only by letter case",
	"file-folder":        "one of its files is another lane's folder, or the other way round",
	"branch-moved":       "a commit made on the ticket's branch while the lanes were open changed one of its files",
	"did-not-apply":      "one of its commits did not apply on the landed work",
	"unrecorded-commits": "its branch held commits no task recorded",
	"lane-history":       "its recorded commits were not one chain from the fork point",
}

// LanesAnswer is the one answer of lanes-start, lanes-join and lanes-hand-back. Status: OPEN (start every lane listed
// at once, then ask again), SEQUENTIAL, NONE_LEFT, JOINED, INTERACTION, HANDED_BACK, WAIT or REFUSED. Then names the
// driver's next command: lanes-start, lanes-join, next, wait or person.
type LanesAnswer struct {
	Warnings []string `json:"warnings,omitzero"`
	TicketID string   `json:"ticket_id"`
	Status   string   `json:"status"`
	Code     string   `json:"code,omitzero"`
	Needs    *string  `json:"needs"`
	Reason   string   `json:"reason"`
	Then     string   `json:"then"`
	Next     string   `json:"next"`
	Holder   string   `json:"holder,omitzero"`
	Lanes    []Lane   `json:"lanes"`

	// lanes-start: the places granted and why.
	Fork         string                 `json:"fork,omitzero"`
	Grant        *int                   `json:"grant,omitzero"`
	FreePlaces   *int                   `json:"free_places,omitzero"`
	MaxLanes     *int                   `json:"max_lanes,omitzero"`
	MaxBuilders  *int                   `json:"max_builders,omitzero"`
	OtherTickets []lanework.OtherTicket `json:"other_tickets,omitzero"`
	OwnPlaceOnly *bool                  `json:"own_place_only,omitzero"`
	Waiting      string                 `json:"waiting,omitzero"`
	OtherClaim   *OtherClaim            `json:"other_claim,omitzero"`

	// lanes-join.
	Landed        *int                  `json:"landed,omitzero"`
	SetAside      []JoinedAside         `json:"set_aside,omitzero"`
	FilesSetAside []lanework.KeptFiles  `json:"files_set_aside,omitzero"`
	FixTask       *string               `json:"fix_task,omitzero"`
	Failing       []string              `json:"failing,omitzero"`
	Suite         *lanework.JoinedSuite `json:"suite,omitzero"`
	Left          []string              `json:"left,omitzero"`

	// lanes-hand-back.
	Lane        string   `json:"lane,omitzero"`
	Finished    []string `json:"finished,omitzero"`
	HandedBack  []string `json:"handed_back,omitzero"`
	StationNext string   `json:"station_next,omitzero"`
}

// Lane is one lane to start: where its builder works, on which agent and model, with which prompt.
type Lane struct {
	lanework.OpenedLane
	Done       int    `json:"done"`
	Of         int    `json:"of"`
	ModelAsked string `json:"model_asked,omitzero"`
	ModelWhy   string `json:"model_why,omitzero"`
}

// JoinedAside is a lane the join set aside.
type JoinedAside struct {
	Lane   string   `json:"lane"`
	Tasks  []string `json:"tasks"`
	KeptAs *string  `json:"kept_as,omitzero"`
}

func (a *LanesAnswer) Words() string {
	lines := append([]string{}, a.Warnings...)
	lines = append(lines, a.Status+": "+a.Reason)
	for _, l := range a.Lanes {
		lines = append(lines, fmt.Sprintf("  %s (%s) in %s", l.Lane, strings.Join(l.Tasks, ", "), l.Workdir))
	}
	return strings.Join(append(lines, a.Next), "\n")
}

func ip(n int) *int   { return &n }
func bp(v bool) *bool { return &v }
func needsOf(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func refusedLanes(id string, err error, then, needs string) *LanesAnswer {
	r, _ := refusal.As(err)
	code, reason := "not-recorded", err.Error()
	if r != nil {
		code, reason = r.Code, r.Error()
	}
	status := "REFUSED"
	if then == "wait" {
		status = "WAIT"
	}
	return &LanesAnswer{TicketID: id, Status: status, Code: code, Needs: needsOf(needs), Reason: reason, Then: then, Next: laneThen[then], Lanes: []Lane{}}
}

func lanesRefusal(id string, err error) *LanesAnswer {
	code := "not-recorded"
	if r, ok := refusal.As(err); ok {
		code = r.Code
	}
	how, ok := laneRefusals[code]
	if !ok {
		how = [2]string{"lanes-blocked", "person"}
	}
	return refusedLanes(id, err, how[1], how[0])
}

// lanesReady refuses lanes for a ticket that is not building: the routing sheet says what comes instead.
func lanesReady(t *work.Ticket) *LanesAnswer {
	cell, err := t.Cell()
	if err == nil && cell.Stage == work.Building {
		return nil
	}
	where := "not started"
	if err == nil {
		where = "stage " + string(cell.Stage)
	}
	return &LanesAnswer{TicketID: t.ID, Status: "REFUSED", Code: "wrong-stage", Then: "next", Next: laneThen["next"], Lanes: []Lane{},
		Reason: fmt.Sprintf("%s is not being built (%s), so it has no lanes to start or join.", t.ID, where)}
}

// lanesClaim claims (or renews) the build-lanes step for the driver; the answer when it may not go on, else nil. A
// person's driver takes over lanes and the step another driver holds, and what it took over is added to warnings; a
// supervised execution waits; a driver a person's take-over displaced stops.
func (b *Belt) lanesClaim(r *run, t *work.Ticket, holder string, takeOver bool, warnings *[]string) (*LanesAnswer, error) {
	person := r.personDriving(holder)
	if takeOver && !person {
		return nil, refusal.New("person-only", "--by-person is a person's word, and this runs inside a supervised Factory execution: it never takes "+
			"lanes over. Nothing was claimed.")
	}
	claimed, err := b.claimStep(r, workStep(t.ID, str("building"), "build-lanes", "The lanes are built."), holder, takeOver, person, takeOver)
	if err != nil {
		return nil, err
	}
	if warnings != nil {
		*warnings = append(*warnings, claimed.Warnings...)
	}
	if !claimed.Stop {
		return nil, nil
	}
	if claimed.NeedsOf() == "taken-over" {
		return &LanesAnswer{TicketID: t.ID, Status: "REFUSED", Code: "taken-over", Needs: str("taken-over"), Reason: claimed.Reason, Then: "person",
			Next: "Start no builder: this driver's part stops here. The person who took " + t.ID + " over carries it on.", Lanes: []Lane{}}, nil
	}
	next := "This supervised execution starts no builder while another worker has the lanes. A person who names the ticket takes them over at once."
	if person {
		next = "Start no builder for now: another worker has this step. Say /mach " + t.ID + " and MACH takes it over."
	}
	return &LanesAnswer{TicketID: t.ID, Status: "WAIT", Code: "worker-in-cell", Needs: str("worker-in-cell"), Reason: claimed.Reason,
		OtherClaim: claimed.OtherClaim, Then: "wait", Next: next, Lanes: []Lane{}}, nil
}

// lanesStart hands the driver the lanes to start now (the build station's lanes-open), with the grant filled in from
// the free places: the ticket's own place counts, so with every other place taken its lanes still get one builder.
func (b *Belt) lanesStart(c *cli.Call, given, holder string, named bool) (any, error) {
	r, t, refused, err := b.lanesTicket(c, given)
	if err != nil || refused != nil {
		return orAnswer(refused, err)
	}
	if b.n.Build == nil {
		return nil, notJoined("the build station's lanes")
	}
	made := ""
	if holder == "new" {
		holder = r.newHolder()
		made = holder
	} else if !work.ValidHolder(holder) {
		return nil, cli.Usagef("--holder takes 'new' or the holder token mach next or where printed (hex). The lanes belong to the driver that starts them.")
	}
	var warnings []string
	answer := lanesReady(t)
	if answer == nil {
		if answer, err = b.lanesClaim(r, t, holder, named, &warnings); err != nil {
			return nil, err
		}
	}
	// A person who named the ticket hands over any lane another driver's builder holds; lanes of a driver a take-over
	// displaced are carried on by whoever holds the step now. A supervised run, and a routine call, never take a live
	// driver's lanes.
	takeLanes := named && r.personDriving(holder)
	if answer == nil {
		room, err := build.Room(c, r.project, t.ID, core.Options{Now: c.Now, Getenv: c.Env, Environ: c.Environ})
		if err != nil {
			return nil, err
		}
		free := room.MaxBuilders - room.Used
		grant := max(1, min(room.MaxLanes, free))
		carry := append(r.endedHolders(t.ID), sortedKeys(t.DisplacedAll())...)
		opened, err := b.n.Build.LanesOpen(c, t.ID, lanework.LanesOpenFlags{Holder: holder, Grant: &grant, TakeOver: takeLanes, CarryOnFrom: carry})
		place := func(a *LanesAnswer) {
			a.Grant, a.FreePlaces, a.MaxLanes, a.MaxBuilders = ip(grant), ip(max(free, 0)), ip(room.MaxLanes), ip(room.MaxBuilders)
			a.OtherTickets, a.OwnPlaceOnly = room.Others, bp(free < 1)
			if a.OtherTickets == nil {
				a.OtherTickets = []lanework.OtherTicket{}
			}
		}
		switch {
		case err != nil:
			if _, isRefusal := refusal.As(err); !isRefusal {
				return nil, err
			}
			answer = lanesRefusal(t.ID, err)
		case opened == nil:
			return nil, fmt.Errorf("the build station gave lanes-open no answer for %s", t.ID)
		default:
			if answer, err = b.lanesOpened(r, t, opened); err != nil {
				return nil, err
			}
		}
		place(answer)
	}
	answer.Holder = made
	answer.Warnings = warnings
	return answer, nil
}

func (b *Belt) lanesOpened(r *run, t *work.Ticket, said *lanework.LanesOpenAnswer) (*LanesAnswer, error) {
	a := &LanesAnswer{TicketID: t.ID, Status: said.Status, Reason: said.Why, Fork: said.Fork, Lanes: []Lane{}}
	switch said.Status {
	case "OPEN":
		for _, l := range said.Lanes {
			view := laneView(t, laneEntry{Lane: l.Lane, Tasks: l.Tasks, Status: "open"})
			lane := Lane{OpenedLane: l, Done: view.Done, Of: len(l.Tasks)}
			if chosen := r.seatModel(l.Model); chosen.Changed() { // the same substitution as every other step's model
				lane.Model, lane.ModelAsked, lane.ModelWhy = chosen.Model, chosen.Asked, chosen.Why
			}
			a.Lanes = append(a.Lanes, lane)
		}
		a.Then = "lanes-start"
		a.Next = "Start every lane listed at once, each a fresh sub-agent of its agent_type on its model with exactly its prompt, and wait for all. " +
			"Then run lanes-start again: more lanes may follow, or a lane that stopped part way is handed back. When it answers NONE_LEFT, run lanes-join."
		if b.n.LanesWaiting != nil {
			a.Waiting = b.n.LanesWaiting(t.Dir) // 0.38.0: the lanes that wait for a builder's place, and why
		}
	case "SEQUENTIAL":
		a.Then, a.Next = "next", "The plan is built one task at a time on the ticket's branch, as without lanes: "+laneThen["next"]
	case "NONE_LEFT":
		a.Then = "next"
		if strings.Contains(said.Next, "join") {
			a.Then = "lanes-join"
		}
		a.Next = laneThen[a.Then]
	default:
		return nil, fmt.Errorf("the build station gave lanes-open an answer this line does not know (%s)", cutRunes(said.Status, 40))
	}
	return a, nil
}

// lanesTicket is the ticket a lanes command names, resolved, and the stop when it is outside a supervised execution's
// own.
func (b *Belt) lanesTicket(c *cli.Call, given string) (*run, *work.Ticket, any, error) {
	r, err := b.open(c)
	if err != nil {
		return nil, nil, nil, err
	}
	id, _, err := r.resolve(given)
	if err != nil {
		return nil, nil, nil, err
	}
	if s, err := r.outOfScope(id); err != nil || s != nil {
		if s != nil {
			return nil, nil, nil, refusal.New("out-of-scope", s.Reason)
		}
		return nil, nil, nil, err
	}
	t, err := r.ticket(id)
	return r, t, nil, err
}

func orAnswer(v any, err error) (any, error) { return v, err }

// lanesJoin joins the lanes (the build station's join) and says what came of it: JOINED, INTERACTION (a fix task J-T01
// was added and the suite is red), REFUSED or WAIT. After JOINED or INTERACTION the build goes on in the ticket's own
// working copy (then: next).
func (b *Belt) lanesJoin(c *cli.Call, given, holder string) (any, error) {
	r, t, refused, err := b.lanesTicket(c, given)
	if err != nil || refused != nil {
		return orAnswer(refused, err)
	}
	if b.n.Build == nil {
		return nil, notJoined("the build station's lanes")
	}
	if holder != "" && !work.ValidHolder(holder) {
		return nil, cli.Usagef("--holder takes the holder token mach next or where printed (hex).")
	}
	// With a holder, the driver's claim is renewed and another worker's refuses. Without one nothing is claimed: the join
	// itself refuses while any lane is not done, under the build station's lock.
	if answer := lanesReady(t); answer != nil {
		return answer, nil
	}
	if holder != "" {
		if answer, err := b.lanesClaim(r, t, holder, false, nil); err != nil || answer != nil {
			return orAnswer(answer, err)
		}
	}
	said, err := b.n.Build.Join(c, t.ID, holder)
	if err != nil {
		if _, isRefusal := refusal.As(err); !isRefusal {
			return nil, err
		}
		return lanesRefusal(t.ID, err), nil
	}
	if said == nil {
		return nil, fmt.Errorf("the build station gave join no answer for %s", t.ID)
	}
	return lanesJoined(t.ID, said)
}

func lanesJoined(id string, said *lanework.JoinAnswer) (*LanesAnswer, error) {
	if said.Status == "REFUSED" {
		code, reason := "landing-failed", "The lanes could not be landed."
		if said.Refused != nil {
			if said.Refused.Code != "" {
				code = said.Refused.Code
			}
			if said.Refused.Reason != "" {
				reason = said.Refused.Reason
			}
		}
		next := said.Next
		if next == "" {
			next = laneThen["person"]
		}
		return &LanesAnswer{TicketID: id, Status: "REFUSED", Code: code, Needs: str("lanes-blocked"), Reason: reason, Then: "person", Next: next,
			Landed: ip(0), SetAside: []JoinedAside{}, Left: nonNil(said.Left), Lanes: []Lane{}}, nil
	}
	if said.Status != "JOINED" && said.Status != "INTERACTION" {
		return nil, fmt.Errorf("the build station gave join an answer this line does not know (%s)", cutRunes(said.Status, 40))
	}
	words := []string{fmt.Sprintf("%d task commit(s) landed on the ticket's branch, in plan order", said.Landed)}
	aside := []JoinedAside{}
	for _, item := range said.SetAside {
		var whys []string
		for _, because := range item.Because {
			w, ok := asideWhy[because.Why]
			if !ok {
				w = "it could not land as it was"
			}
			if !contains(whys, w) {
				whys = append(whys, w)
			}
		}
		why := strings.Join(whys, "; ")
		if why == "" {
			why = "it could not land as it was"
		}
		line := fmt.Sprintf("lane %s was set aside: %s, so its tasks (%s) are built again on the ticket's branch, one at a time", item.Lane, why, strings.Join(item.Tasks, ", "))
		if item.KeptAs != nil {
			line += fmt.Sprintf("; nothing is lost: its commits are kept under %s, and %s brings one back", *item.KeptAs, item.BringBack)
		}
		words = append(words, line)
		aside = append(aside, JoinedAside{Lane: item.Lane, Tasks: nonNil(item.Tasks), KeptAs: item.KeptAs})
	}
	if said.MovedBranch != nil {
		words = append(words, fmt.Sprintf("the ticket's branch had moved while the lanes were open (%d commit(s) made on it, kept as they are): the "+
			"lanes landed on top of them", len(said.MovedBranch.Commits)))
	}
	var fixTask *string
	failing := []string{}
	if said.Interaction != nil {
		task := said.Interaction.Task
		if task == "" {
			task = "J-T01"
		}
		fixTask = &task
		failing = nonNil(said.Interaction.Failing)
		shown := failing
		if len(shown) > 5 {
			shown = shown[:5]
		}
		names := strings.Join(shown, ", ")
		if names == "" {
			names = "the whole suite fails"
		}
		words = append(words, fmt.Sprintf("the lanes do not pass together (%s), so a fix task, %s, was added for the ticket's builder", names, task))
	} else {
		words = append(words, "the whole suite passed on the joined result")
	}
	for _, item := range said.FilesSetAside {
		paths := item.Paths
		if len(paths) > 5 {
			paths = paths[:5]
		}
		words = append(words, fmt.Sprintf("lane %s's uncommitted files (%s) were set aside under %s, not landed; nothing is lost, and %s brings one back",
			item.Lane, strings.Join(paths, ", "), item.Ref, item.BringBack))
	}
	files := said.FilesSetAside
	if files == nil {
		files = []lanework.KeptFiles{}
	}
	return &LanesAnswer{TicketID: id, Status: said.Status, Reason: strings.Join(words, "; ") + ".", Then: "next", Next: laneThen["next"], Lanes: []Lane{},
		FilesSetAside: files, Landed: ip(said.Landed), SetAside: aside, FixTask: fixTask, Failing: failing, Suite: said.Suite, Left: nonNil(said.Left)}, nil
}

// lanesHandBack hands a lane that cannot finish back to the ticket's builder (the build station's hand-back): its
// finished tasks land at the join, and its unfinished ones are built one at a time after it. Never a reason to stop the
// ticket.
func (b *Belt) lanesHandBack(c *cli.Call, given, lane, reason, holder string) (any, error) {
	r, t, refused, err := b.lanesTicket(c, given)
	if err != nil || refused != nil {
		return orAnswer(refused, err)
	}
	if b.n.Build == nil {
		return nil, notJoined("the build station's lanes")
	}
	if holder != "" && !work.ValidHolder(holder) {
		return nil, cli.Usagef("--holder takes the holder token mach next or where printed (hex).")
	}
	if answer := lanesReady(t); answer != nil {
		return answer, nil
	}
	if holder != "" {
		if answer, err := b.lanesClaim(r, t, holder, false, nil); err != nil || answer != nil {
			return orAnswer(answer, err)
		}
	}
	value, err := b.n.Build.Run(c, "hand-back", build.Options{Ticket: t.ID, Lane: lane, Reason: build.Opt{Value: reason, Set: true}, Holder: holder})
	if err != nil {
		if _, isRefusal := refusal.As(err); !isRefusal {
			return nil, err
		}
		code := "not-recorded"
		if rf, ok := refusal.As(err); ok {
			code = rf.Code
		}
		then, ok := handBackRefusals[code]
		if !ok {
			then = "person"
		}
		needs := ""
		switch then {
		case "person":
			needs = "lanes-blocked"
		case "wait":
			needs = "worker-in-cell"
		}
		a := refusedLanes(t.ID, err, then, needs)
		a.Code = code
		return a, nil
	}
	said, _ := value.(*lanework.HandBackAnswer)
	if said == nil {
		return nil, fmt.Errorf("the build station gave hand-back no answer for %s", t.ID)
	}
	words := fmt.Sprintf("Lane %s was handed back to the ticket's builder: its tasks %s are built one at a time after the join", said.Lane, strings.Join(said.HandedBack, ", "))
	if len(said.Finished) > 0 {
		words += fmt.Sprintf(", and its finished tasks %s land at the join.", strings.Join(said.Finished, ", "))
	} else {
		words += "."
	}
	return &LanesAnswer{TicketID: t.ID, Status: "HANDED_BACK", Lane: said.Lane, Finished: nonNil(said.Finished), HandedBack: nonNil(said.HandedBack),
		Then: "lanes-start", Reason: words, Next: laneThen["lanes-start"], StationNext: said.Next, Lanes: []Lane{}}, nil
}

// laneFlags is the lanes commands' flags.
type laneFlags struct {
	holder, lane, reason *string
	byPerson, takeOver   *bool
}

func laneFlagSet(fs *flag.FlagSet, start bool) *laneFlags {
	f := &laneFlags{holder: fs.String("holder", "", "the driver's holder token, or 'new' (lanes-start); the lanes belong to the driver that starts them")}
	if start {
		f.byPerson = fs.Bool("by-person", false, "a person named this ticket just now (as for next); refused in a supervised execution")
		f.takeOver = fs.Bool("take-over", false, "the same as --by-person")
	}
	f.lane = fs.String("lane", "", "lanes-hand-back: the lane, such as L2")
	f.reason = fs.String("reason", "", "lanes-hand-back: why the lane cannot finish; recorded for the reviewers")
	return f
}
