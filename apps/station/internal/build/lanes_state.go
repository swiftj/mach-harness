package build

import "mach/station/internal/pyjson"

// build.py's "lanes (M22)": the settings, the locks, the lane record, Lane and Checkout, the lanes at work.

// MaxLanes is max_lanes(config).
func MaxLanes(config *pyjson.Map) int { Raise(notPorted("max_lanes")); return 0 }

// MaxBuilders is max_builders(config).
func MaxBuilders(config *pyjson.Map) int { Raise(notPorted("max_builders")); return 0 }

// ClaimLimit is claim_limit(config).
func ClaimLimit(config *pyjson.Map) int { Raise(notPorted("claim_limit")); return 0 }

// LaneRecord is lane_record(cell): build.json's lane record, or nil for a build without lanes.
func LaneRecord(cell *Cell) *pyjson.Map { Raise(notPorted("lane_record")); return nil }

// LanesLock is `with lanes_lock(cell): body()`: the lanes' lock held (build.json read again on taking it) while body runs.
func LanesLock(cell *Cell, body func() error) error { return notPorted("lanes_lock") }

// SaveShared is save_shared(cell): build.json written whole and atomically (under the lanes' lock).
func SaveShared(cell *Cell) error { return notPorted("save_shared") }

// LanesAtWork is lanes_at_work(cell_root, minutes) (lib lanes-at-work).
func LanesAtWork(cellRoot string, minutes int) []*pyjson.Map {
	Raise(notPorted("lanes_at_work"))
	return nil
}

// OthersUsing is others_using(cell, minutes): the builders' places other tickets use, and those tickets.
func OthersUsing(cell *Cell, minutes int) (int, []*pyjson.Map) {
	Raise(notPorted("others_using"))
	return 0, nil
}
