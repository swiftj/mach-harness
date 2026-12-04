package build

// What the rest of MACH calls of the build station, in-process: the intent station (ParsePlan, LanePlan), the Factory
// (LanesAtWork, Room, FreshestMain, Run, LanesOpen, Join), and the cleanup station (SetAsideFiles).

import (
	"context"
	"time"

	"mach/internal/cli"
	"mach/internal/station/build/core"
	"mach/internal/station/build/landing"
	"mach/internal/station/build/lanes"
	"mach/internal/station/build/lanework"
	"mach/internal/station/build/mainline"
	"mach/internal/station/build/plan"
	"mach/internal/work"
)

// ParsePlan is a plan's tasks and its file touch map, as the build station reads them (0.38.1 build.py parse_plan); it
// is work.Needs.ParsePlan.
func ParsePlan(_ context.Context, _, text string) ([]work.PlanTask, map[string][]string, error) {
	tasks, touch := plan.Parse(text)
	out := make([]work.PlanTask, 0, len(tasks))
	for _, t := range tasks {
		out = append(out, work.PlanTask{ID: t.ID, Kind: t.Kind, IDs: nonNil(t.IDs), Files: nonNil(t.Files)})
	}
	return out, map[string][]string(touch), nil
}

// LanePlan is which tasks run before, in and after the lanes (0.38.1 lanes.plan); it is work.Needs.LanePlan.
func LanePlan(text string, tasks []work.PlanTask, touch map[string][]string) (*work.LanePlan, error) {
	return lanes.ForIntent(text, tasks, touch)
}

// LanesAtWork are a ticket's lanes whose builder is at work (0.38.1 build.py lanes_at_work), for the Factory's routing
// sheet and schedule: ticketFolder is .factory/worktrees/<ticket>, minutes factory.claim_minutes.
func LanesAtWork(ticketFolder string, minutes int, now time.Time) []lanework.AtWork {
	return lanework.LanesAtWork(ticketFolder, minutes, now)
}

// Room is the places on this machine for a ticket's lanes, as lanes-open counts them (0.38.1 native_station.py
// PythonStation.room). Refused under no-cell for a ticket MACH has no work for here.
func Room(ctx context.Context, project, ticket string, o core.Options) (lanework.RoomAnswer, error) {
	b, err := core.OpenIn(ctx, project, ticket, o)
	if err != nil {
		return lanework.RoomAnswer{}, err
	}
	return lanework.Room(b), nil
}

// FreshestMain is what "main" is for a ticket now (0.38.1 build.py freshest_main): the project's own folder's HEAD, or
// its upstream's commit as just fetched when local main is behind it. pace is the fetches' pace a caller keeps itself
// (the Factory, for a ticket that waits and has no build yet), nil for the build's own; the pace to keep is returned.
// when is mainline.AtStart, AtRevise, BetweenTasks or AtUpdate.
func FreshestMain(ctx context.Context, project, ticket, when string, pace *core.MainFetch, o core.Options) (core.Fresh, *core.MainFetch, error) {
	b, err := core.OpenIn(ctx, project, ticket, o)
	if err != nil {
		return core.Fresh{}, nil, err
	}
	if pace == nil {
		fresh, err := mainline.FreshestMain(b, when)
		return fresh, b.Record.MainFetch, err
	}
	return mainline.FreshestMainPaced(b, when, pace)
}

// SetAsideFiles keeps a working copy's uncommitted files among paths as one commit under ref and puts the working copy
// back to its HEAD for them (0.38.1 landing.set_aside_files): the cleanup station keeps a ticket's leftovers with it.
func SetAsideFiles(ctx context.Context, repo string, paths []string, ref, message string) (*landing.Kept, error) {
	return landing.SetAsideFiles(ctx, repo, paths, ref, message)
}

// Station is the build station for in-process calls (the Factory's station_answer): each call goes through what the
// command line does (the take-over stop, the clone kept in line, a refusal recorded), and answers a typed answer or a
// *refusal.Refusal.
type Station struct{ s *station }

// New is the build station with what it needs from elsewhere.
func New(n Needs) *Station { return &Station{s: &station{n: n}} }

// Run runs one build command as its command line would (argv after "build": "next LOCAL-001 --lane L1"), in this
// process, and returns its answer (0.38.1 native_station.py PythonStation.run). c gives the project, clock and
// environment; c.Args and c.Flags are ignored.
func (st *Station) Run(c *cli.Call, verbName string, o Options) (any, error) {
	for _, v := range st.s.verbs() {
		if v.name == verbName {
			opts := o
			return st.s.guarded(c, v, &opts)
		}
	}
	return nil, cli.Usagef("the build station has no command %s", verbName)
}

// LanesOpen makes the lanes' working copies and hands them out, within the places on this machine (0.38.1 cmd_lanes_open),
// for the Factory's lanes-start.
func (st *Station) LanesOpen(c *cli.Call, ticket string, f lanework.LanesOpenFlags) (*lanework.LanesOpenAnswer, error) {
	value, err := st.Run(c, "lanes-open", Options{Ticket: ticket, Holder: f.Holder, Grant: f.Grant, TakeOver: f.TakeOver, CarryOnFrom: f.CarryOnFrom})
	if err != nil {
		return nil, err
	}
	a, _ := value.(*lanework.LanesOpenAnswer)
	return a, nil
}

// Join lands every lane's commits on the ticket's branch and runs the whole suite on the result (0.38.1 cmd_join), for
// the Factory once every lane is done.
func (st *Station) Join(c *cli.Call, ticket, holder string) (*lanework.JoinAnswer, error) {
	value, err := st.Run(c, "join", Options{Ticket: ticket, Holder: holder})
	if err != nil {
		return nil, err
	}
	a, _ := value.(*lanework.JoinAnswer)
	return a, nil
}
