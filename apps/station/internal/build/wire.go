package build

// The parts of the build station were written separately; where two of them chose different Go shapes for one Python
// function, the owner's function is the one that exists and its callers adapt (secondsOrNone, in finish.go, is
// seconds_between as Python returns it: a float, or nil for None).
