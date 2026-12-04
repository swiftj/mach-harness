package build

// Where the commands meet the parts of the station written beside them (brief, checks, lanework): each call in one
// place, so a change of shape there is met here.

import (
	"mach/internal/station/build/brief"
	"mach/internal/station/build/checks"
	"mach/internal/station/build/core"
	"mach/internal/station/build/lanework"
	"mach/internal/work"
)

// route is where red, green and done work on a task: its lane while the lanes are open, else the ticket's build.
func (s *station) route(b *core.Build, taskID, holder, step string) (*core.Build, error) {
	return lanework.Route(b, taskID, holder, step, laneHooks())
}

// reachedByRecovery recovers an interrupted earlier step before this one (a lane did so when it was opened for this
// command): the task, when it is the one this step was asked for (0.38.1 reached_by_recovery).
func (s *station) reachedByRecovery(b *core.Build, taskID, step string) (*core.Task, error) {
	var found *core.Task
	if b.Kind == core.LaneBuild {
		found = b.Recovered
	} else if b.Started() && b.Info.Stage == work.Building {
		var err error
		if found, err = lanework.RecoverInterrupted(b, step); err != nil {
			return nil, err
		}
	}
	if found != nil && found.ID == taskID {
		return found, nil
	}
	return nil, nil
}

// ensureBrief writes the brief again when what it says changed; whether there is one.
func (s *station) ensureBrief(b *core.Build, previous *core.Brief) (bool, error) {
	return brief.Ensure(b, previous) != nil, nil
}

// briefFile is the brief's path in the ticket's folder.
func (s *station) briefFile(b *core.Build) string { return b.File(brief.File) }

// adrsInForce is the ADRs the build stands under, for an answer.
func (s *station) adrsInForce(b *core.Build) (any, error) { return brief.ADRsInForce(b), nil }

// planLanesAtStart is the lane plan the start records, or nil.
func (s *station) planLanesAtStart(b *core.Build, text string, o *Options) *core.Lanes {
	return lanework.PlanAtStart(b, text, o.NoBaseline != "")
}

// installedFiles are the files install changed for this task: they need no reason at the scope gate.
func (s *station) installedFiles(task *core.Task) map[string]bool { return checks.InstalledFiles(task) }

// checksAtGreen runs lint (and a fix task's format check) after the suite passed at green, before any commit.
func (s *station) checksAtGreen(b *core.Build, task *core.Task) (string, error) {
	return checks.ChecksAtGreen(b, task)
}

// recordChecksAtStart records the format command and how lint does before any change.
func (s *station) recordChecksAtStart(b *core.Build, o *Options) (checks.AtStart, error) {
	return checks.RecordChecksAtStart(b, o.FormatCmd.Value)
}
