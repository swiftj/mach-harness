package lanes

import (
	"mach/internal/station/build/plan"
	"mach/internal/work"
)

// ForIntent is the lane plan as the intent station's check-plan takes it (work.Needs.LanePlan). The touch map is not
// read again: every task's files already include its rows.
func ForIntent(text string, tasks []work.PlanTask, touch map[string][]string) (*work.LanePlan, error) {
	_ = touch
	read := make([]plan.Task, len(tasks))
	for i, t := range tasks {
		read[i] = plan.Task{ID: t.ID, Kind: t.Kind, IDs: t.IDs, Files: t.Files, Status: "pending"}
	}
	made := Make(text, read)
	out := &work.LanePlan{Before: made.Before, After: made.After, Lanes: []work.LaneTask{}, JoinedBecause: []work.JoinedTasks{}}
	for _, lane := range made.Lanes {
		out.Lanes = append(out.Lanes, work.LaneTask{Lane: lane.Lane, Tasks: lane.Tasks})
	}
	for _, j := range made.JoinedBecause {
		out.JoinedBecause = append(out.JoinedBecause, work.JoinedTasks{Tasks: j.Tasks, Why: j.Why})
	}
	if made.SingleReason != nil {
		out.SingleReason = *made.SingleReason
	}
	return out, nil
}
