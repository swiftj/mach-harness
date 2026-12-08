// Package lanework is a ticket's build in lanes (M22 design, sections 6 to 8 and 13; 0.38.1: build.py, the Lanes
// paragraph of its docstring and lane_of to report_lanes): a plan whose author divided its tasks into parts is built
// with its independent parts at the same time, each lane in its own working copy on its own branch with its own
// lane.json, under the same gates, and joined at the end.
//
//	PlanAtStart          the lane plan start records in build.json (or none: built one task at a time)
//	Route, OpenLane      where red, green and done work on a task: its lane's view, or the ticket's build
//	LaneNext             next --lane: a lane's next task
//	LanesOpen            make the lanes' working copies and hand them out, within the places on this machine
//	HandBack             a lane that cannot finish gives its remaining tasks back to the ticket's builder
//	Join                 land every lane's commits on the ticket's branch (landing) and run the whole suite there
//	Lanes                where the lanes stand
//	RecoverInterrupted   a step killed after its commit and before its record: the task recorded at that commit
//	LanesAtWork, Room    what the Factory reads: lanes at work, and the places on this machine
//	LanesTiming, ReportLanes, JoinedSuiteRun   what the finish reports and may reuse
//
// Each command's run is a function taking the ticket's *core.Build and its flags and returning a typed answer; the
// build package makes the commands. Every function that may write build.json while lanes exist does so under the
// lanes' lock, reading it again first. Nothing here prints, exits or reads the clock or environment of this process.
//
// Wire the waiting lanes once per command: Wire(b) makes a lane that finishes say again why the lanes that wait still
// wait (build.json's lanes.waiting).
package lanework

import (
	"mach/internal/station/build/core"
	"mach/internal/station/build/landing"
	"mach/internal/station/build/suite"
)

// Hooks are what this package takes from parts of the station written elsewhere.
type Hooks struct {
	// Suite is what suite.New takes: a lane's setup at its first step, and the joined suite.
	Suite suite.Hooks
	// Lander lands the lanes at the join; nil is landing's own (git itself, workspace.Create), timed by the build's
	// clock.
	Lander *landing.Lander
	// The ticket's one brief, for a lane's next task (a lane writes none of its own). 0.38.1: build.py spec_excerpt,
	// brief_path, adrs_for_task (the brief package). Nil leaves the field empty.
	SpecExcerpt func(b *core.Build, ids []string) any
	BriefPath   func(b *core.Build) string
	ADRsForTask func(b *core.Build, t *core.Task) any
	// ExpectedRed reports whether a joined suite that did not pass fails only in tests whose code comes after the lanes
	// (tests first): the join then holds, and that code is written next. Nil: a joined suite must pass.
	ExpectedRed func(b *core.Build, run *suite.Run) bool
}

// Constants 0.38.1 named.
const (
	JoinTask  = "J-T01" // the task the join adds when the lanes fail together (JOIN_TASK)
	LimitCode = "suite-time-limit"
	// LanesNext is what the ticket's builder does when the next task is a lane's and the lanes are not open.
	LanesNext = "Stop here and report. The line starts one builder per lane."
)

// Wire makes this command's lanes tell build.json when one finishes: the lanes that wait for a place say again why
// (0.38.1: Lane.save's refresh_waiting_on_disk).
func Wire(b *core.Build) { b.OnLaneFinished(RefreshWaitingOnDisk) }
