package observe

import (
	"fmt"

	"mach/internal/cli"
	"mach/internal/issues"
	"mach/internal/work"
)

// Needs is what the observe station uses from other areas, as function values so a test can give a stand-in.
// internal/joined fills them; a need left nil refuses under not-joined.
type Needs struct {
	// Tracker is the project's issue tracker (issues.Station.OpenCall), in which file-ticket files the tuning ticket.
	// 0.38.1: observe.py ran skills/ticket/scripts/ticket.py create.
	Tracker func(c *cli.Call, provider string) (*issues.Tracker, error)
}

func (n Needs) tracker(c *cli.Call) (*issues.Tracker, error) {
	if n.Tracker == nil {
		return nil, work.NotJoinedIn("the ticket station")
	}
	return n.Tracker(c, "")
}

func usage(format string, args ...any) error {
	return &cli.Usage{Message: fmt.Sprintf(format, args...)}
}
