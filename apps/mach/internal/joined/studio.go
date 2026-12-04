package joined

import (
	"mach/internal/cli"
	"mach/internal/config"
	"mach/internal/factory/intake/current"
	"mach/internal/factory/intake/specs"
	"mach/internal/issues"
	"mach/internal/studio"
	"mach/internal/studio/brief"
	"mach/internal/work"
)

// Studio is Product Studio's needs from outside itself: the Factory's shipped rules and its view of an epic at the
// integration branch (intake's current), the ticket station's risk rule, and the slice numbers taken where this
// computer's folders cannot see them (the intent station's, through the ticket station). GitHub is left nil: the real
// one, through gh.
func Studio(tickets *issues.Station) studio.Needs {
	return studio.Needs{
		Shipped:     current.ForIntent,
		EpicCurrent: EpicCurrent,
		RiskFor:     tickets.RiskFor,
		SharedSliceIDs: func(c *cli.Call) (map[int]string, []string, bool) {
			ids, notes := work.SharedSliceIDs(c, tickets.OpenCall)
			return ids, notes, work.SharedMainRef(c, c.Project) != ""
		},
	}
}

// EpicCurrent is one epic as `mach current --epic` compiles it, at this computer's copy of the integration branch
// (0.38.1 studio.py cmd_epic_current through current.py integration and report). Settings that cannot be read are the
// defaults, as Product Studio reads them.
func EpicCurrent(c *cli.Call, epic string) (brief.EpicNow, error) {
	cfg, err := config.Load(c.Project)
	if err != nil {
		cfg = config.Default()
	}
	source := specs.ReadIntegration(c, c.Project, specs.NamedBranch(cfg))
	now := brief.EpicNow{Branch: source.Branch, Commit: source.Commit, Problems: source.Problems}
	if source.Commit == "" {
		return now, nil
	}
	report := current.BuildReport(c, c.Project, source.Commit, current.Options{Branch: source.Branch, Epic: epic, OnBranch: true})
	now.Notes = report.Notes
	if epics := report.FullEpics(); len(epics) > 0 {
		now.Epic = epics[0]
		if epics[0].EpicID != nil {
			now.EpicID = *epics[0].EpicID
		}
	}
	return now, nil
}
