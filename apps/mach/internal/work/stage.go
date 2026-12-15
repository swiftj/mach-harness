package work

import "slices"

// Stage is where a ticket stands on the line, as cell.json's "stage" holds it.
type Stage string

const (
	Interview     Stage = "interview"      // the spec is being written
	SpecOpen      Stage = "spec-open"      // the spec is saved with open questions (or a small change left the light path)
	SpecReady     Stage = "spec-ready"     // the spec is finalized; the plan is next
	Planned       Stage = "planned"        // the plan passed its check; the build is next
	Building      Stage = "building"       // the build station is at work
	Built         Stage = "built"          // built (or sent back to be built again); verification is next
	Verified      Stage = "verified"       // verified; review is next
	AwaitingHuman Stage = "awaiting-human" // the review approved it and a person's approval is needed
	Approved      Stage = "approved"       // approved; the merge is next
	PROpen        Stage = "pr-open"        // the merge station opened a pull request
	Merged        Stage = "merged"
	Blocked       Stage = "blocked" // stopped for a person at its last round
	Closed        Stage = "closed"
	Abandoned     Stage = "abandoned"
)

// Stages are the stages the line knows, in order. A ticket at a stage not listed has stopped for a person.
var Stages = []Stage{Interview, SpecOpen, SpecReady, Planned, Building, Built, Verified, AwaitingHuman, Approved, Merged, PROpen, Blocked}

// Grooming is the stages while the spec is written.
var Grooming = []Stage{Interview, SpecOpen}

// Finished is the stages where the Factory has nothing left to do.
var Finished = []Stage{Merged, Closed, Abandoned}

// Known reports whether the line knows this stage.
func (s Stage) Known() bool { return slices.Contains(Stages, s) }

// In reports whether s is one of these stages.
func (s Stage) In(stages ...Stage) bool { return slices.Contains(stages, s) }

// follows is what may follow each stage, from what the stations of 0.38.1 do. A station that moves a ticket checks
// it with CanMove; a move to the same stage is always allowed (finalizing again, a re-built ticket).
var follows = map[Stage][]Stage{
	Interview:     {SpecOpen, SpecReady},
	SpecOpen:      {SpecReady},
	SpecReady:     {Planned, SpecOpen},
	Planned:       {Building, SpecReady, SpecOpen, Built},
	Building:      {Built, SpecReady, Blocked},
	Built:         {Verified, Blocked, Building},
	Verified:      {AwaitingHuman, Approved, Built, Blocked},
	AwaitingHuman: {Approved, Built, Blocked},
	Approved:      {Merged, PROpen, Built, Blocked},
	PROpen:        {Merged, Built, Approved, Blocked},
	Blocked:       {Built, Closed, Abandoned},
	Merged:        {Closed, Built},
	Closed:        {Merged},
}

// CanMove reports whether a ticket at from may move to to. A ticket may always be closed or abandoned before it is
// merged. A merged ticket goes back to built when a person sends it back with a review from outside MACH (0.51.0), and a
// closed one is opened again as merged for the same reason. A stopped ticket (a stage the line does not know) may be carried on to built.
func CanMove(from, to Stage) bool {
	if from == to {
		return true
	}
	if (to == Closed || to == Abandoned) && from != Merged && !from.In(Closed, Abandoned) {
		return true
	}
	if !from.Known() && from != Closed && from != Abandoned {
		return to == Built
	}
	return slices.Contains(follows[from], to)
}

// parkStation is the lifecycle log's station for a ticket at each stage, for records that belong to no station's visit
// (parking).
var parkStation = map[Stage]string{Interview: "groom", SpecOpen: "groom", SpecReady: "plan", Planned: "build", Building: "build",
	Built: "verify", Verified: "review", AwaitingHuman: "human-approval", Approved: "merge", PROpen: "merge", Blocked: "build"}

// StationOf is the station a ticket at this stage is with, for the lifecycle log; "groom" for a stage no station has.
func StationOf(s Stage) string {
	if station, ok := parkStation[s]; ok {
		return station
	}
	return "groom"
}
