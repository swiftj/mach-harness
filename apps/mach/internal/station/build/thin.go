package build

// The commands whose work is another part's: try (suite), resolve-main (mainline), lint, format, remove and install
// (checks), and the lanes (lanework).

import (
	"mach/internal/cli"
	"mach/internal/station/build/checks"
	"mach/internal/station/build/lanework"
	"mach/internal/station/build/mainline"
	"mach/internal/station/build/suite"
)

func (s *station) runTry(c *cli.Call, o *Options) (any, error) {
	b, err := s.open(c, o.Ticket)
	if err != nil {
		return nil, err
	}
	if err := b.RequireStarted(); err != nil {
		return nil, err
	}
	where, err := suite.TryWhere(b, o.Lane, o.Task)
	if err != nil {
		return nil, err
	}
	if where.Kind != b.Kind {
		if err := lanework.CheckHolder(where, o.Holder); err != nil {
			return nil, err
		}
	}
	return s.suite(where).Try(o.Task)
}

func (s *station) runResolveMain(c *cli.Call, o *Options) (any, error) {
	b, err := s.open(c, o.Ticket)
	if err != nil {
		return nil, err
	}
	chosen := 0
	for _, on := range []bool{o.Done, o.Abort, o.Cannot != "", o.Again, o.PersonResolved} {
		if on {
			chosen++
		}
	}
	if chosen > 1 {
		return nil, cli.Usagef("--done, --abort, --cannot, --again and --person-resolved go one at a time")
	}
	return mainline.ResolveMain(b, mainline.ResolveOptions{Done: o.Done, Abort: o.Abort, Cannot: o.Cannot, Again: o.Again,
		PersonResolved: o.PersonResolved, By: o.By.Value, Via: o.Via, Guidance: o.Guidance}, s.mainHooks())
}

func (s *station) runLint(c *cli.Call, o *Options) (any, error) {
	b, err := s.open(c, o.Ticket)
	if err != nil {
		return nil, err
	}
	if err := b.RequireStarted(); err != nil {
		return nil, err
	}
	if o.Lane != "" {
		if b, err = lanework.OpenLane(b, o.Lane, o.Holder, "lint", laneHooks()); err != nil {
			return nil, err
		}
	}
	return checks.Lint(b)
}

func (s *station) runFormat(c *cli.Call, o *Options) (any, error) {
	b, err := s.open(c, o.Ticket)
	if err != nil {
		return nil, err
	}
	if b, err = s.route(b, o.Task, o.Holder, "format"); err != nil {
		return nil, err
	}
	return checks.Format(b, o.Task)
}

func (s *station) runRemove(c *cli.Call, o *Options) (any, error) {
	b, err := s.open(c, o.Ticket)
	if err != nil {
		return nil, err
	}
	if b, err = s.route(b, o.Task, o.Holder, "remove"); err != nil {
		return nil, err
	}
	return checks.Remove(b, o.Task, o.Rest)
}

func (s *station) runInstall(c *cli.Call, o *Options) (any, error) {
	b, err := s.open(c, o.Ticket)
	if err != nil {
		return nil, err
	}
	if b, err = s.route(b, o.Task, o.Holder, "install"); err != nil {
		return nil, err
	}
	return checks.Install(b, o.Task, o.Rest, o.Manager)
}

func (s *station) runLanes(c *cli.Call, o *Options) (any, error) {
	b, err := s.open(c, o.Ticket)
	if err != nil {
		return nil, err
	}
	return lanework.Lanes(b)
}

func (s *station) runLanesOpen(c *cli.Call, o *Options) (any, error) {
	if o.Holder == "" {
		return nil, cli.Usagef("--holder is required: the driver's holder token (the ticket's claim)")
	}
	b, err := s.open(c, o.Ticket)
	if err != nil {
		return nil, err
	}
	return lanework.LanesOpen(b, lanework.LanesOpenFlags{Holder: o.Holder, Grant: o.Grant, TakeOver: o.TakeOver, CarryOnFrom: o.CarryOnFrom},
		laneHooks())
}

func (s *station) runHandBack(c *cli.Call, o *Options) (any, error) {
	if o.Lane == "" || !o.Reason.Set {
		return nil, cli.Usagef("--lane and --reason are required")
	}
	b, err := s.open(c, o.Ticket)
	if err != nil {
		return nil, err
	}
	return lanework.HandBack(b, lanework.HandBackFlags{Lane: o.Lane, Reason: o.Reason.Value, Holder: o.Holder})
}

func (s *station) runJoin(c *cli.Call, o *Options) (any, error) {
	b, err := s.open(c, o.Ticket)
	if err != nil {
		return nil, err
	}
	return lanework.Join(b, laneHooks())
}
