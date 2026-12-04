package build

// The parts of the build station were written separately, each naming what it needed from the others as a variable
// (needs_*.go). Here each need is pointed at the function that answers it.
func init() {
	needRoute = Route
	needOpenLane = OpenLane
	needLaneStatus = LaneStatus
}
