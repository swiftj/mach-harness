package lanes

import (
	"mach/internal/station/build/plan"
	"mach/internal/work"
)

// ForIntent is the lane plan as the intent station's check-plan takes it (work.Needs.LanePlan). The touch map is not
// read again: every task's files already include its rows.
//
// work.LanePlan holds joined_because as sentences, where 0.38.1's check-plan answer holds {"tasks", "why"} pairs: each
// entry here is the pair's sentence. Once work.LanePlan takes []lanes.Joined (or a type of the same shape), this
// gives the pairs.
func ForIntent(text string, tasks []work.PlanTask, touch map[string][]string) (*work.LanePlan, error) {
	_ = touch
	read := make([]plan.Task, len(tasks))
	for i, t := range tasks {
		read[i] = plan.Task{ID: t.ID, Kind: t.Kind, IDs: t.IDs, Files: t.Files, Status: "pending"}
	}
	made := Make(text, read)
	out := &work.LanePlan{Before: made.Before, After: made.After, Lanes: []work.LaneTask{}, JoinedBecause: []string{}}
	for _, lane := range made.Lanes {
		out.Lanes = append(out.Lanes, work.LaneTask{Lane: lane.Lane, Tasks: lane.Tasks})
	}
	for _, j := range made.JoinedBecause {
		out.JoinedBecause = append(out.JoinedBecause, j.Why)
	}
	if made.SingleReason != nil {
		out.SingleReason = *made.SingleReason
	}
	return out, nil
}
