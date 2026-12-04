package lanework

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"mach/internal/station/build/core"
	"mach/internal/store"
)

// AtWork is one lane whose builder is at work: what the Factory's routing sheet and schedule read to decide who holds a
// ticket (0.38.1: schedule.lanes_held, run.py).
type AtWork struct {
	Lane       string  `json:"lane"`
	Holder     *string `json:"holder"`
	HandedAt   *string `json:"handed_at"`
	LastStepAt *string `json:"last_step_at"` // its last station step, or when it was handed out
}

// OtherTicket is another ticket on this machine using builders' places, and how many.
type OtherTicket struct {
	Ticket   string `json:"ticket"`
	Builders int    `json:"builders"`
}

// RoomAnswer is the places on this machine as lanes-open counts them, for one ticket (0.38.1: native_station.py
// PythonStation.room). The Factory's lanes-start grants lanes from it.
type RoomAnswer struct {
	ClaimLimit  int           `json:"claim_limit"`
	Used        int           `json:"used"`
	Others      []OtherTicket `json:"others"`
	MaxBuilders int           `json:"max_builders"`
	MaxLanes    int           `json:"max_lanes"`
}

// Room is the places on this machine for the ticket's lanes: factory.claim_minutes, the builders other tickets use,
// factory.max_builders and build.max_lanes.
func Room(b *core.Build) RoomAnswer {
	minutes := core.ClaimLimit(b.Config)
	used, others := OthersUsing(b, minutes)
	return RoomAnswer{ClaimLimit: minutes, Used: used, Others: others, MaxBuilders: core.MaxBuilders(b.Config), MaxLanes: core.MaxLanes(b.Config)}
}

// fresh reports whether a recorded moment is less than minutes before now (and not believably in the future: at most
// five minutes ahead). 0.38.1: build.py fresh.
func fresh(stamp string, minutes int, now time.Time) bool {
	when, ok := store.Time(stamp)
	if !ok {
		return false
	}
	return !when.After(now.Add(5*time.Minute)) && now.Sub(when) < time.Duration(minutes)*time.Minute
}

// laneJSON is what the Factory's readers take from a lane's lane.json.
type laneJSON struct {
	Status     string     `json:"status"`
	Holder     *string    `json:"holder"`
	HandedAt   *string    `json:"handed_at"`
	LastStepAt *string    `json:"last_step_at"`
	Rest       store.Rest `json:"-"`
}

// LanesAtWork are the lanes of a ticket (its folder) whose builder is at work: not done, and handed out or at a station
// step less than minutes before now. Reads only. 0.38.1: build.py lanes_at_work.
func LanesAtWork(ticketFolder string, minutes int, now time.Time) []AtWork {
	paths, _ := filepath.Glob(filepath.Join(ticketFolder, "lanes", "L*", "lane.json"))
	slices.Sort(paths)
	var found []AtWork
	for _, path := range paths {
		var data laneJSON
		if ok, err := store.ReadOr(path, &data); !ok || err != nil {
			continue
		}
		last := data.LastStepAt
		if last == nil || *last == "" {
			last = data.HandedAt
		}
		if data.Status == "open" && last != nil && fresh(*last, minutes, now) {
			found = append(found, AtWork{Lane: filepath.Base(filepath.Dir(path)), Holder: data.Holder, HandedAt: data.HandedAt, LastStepAt: last})
		}
	}
	return found
}

// LiveLanes are the names of LanesAtWork. 0.38.1: build.py live_lanes.
func LiveLanes(ticketFolder string, minutes int, now time.Time) []string {
	var out []string
	for _, l := range LanesAtWork(ticketFolder, minutes, now) {
		out = append(out, l.Lane)
	}
	return out
}

type stageOnly struct {
	Stage string     `json:"stage"`
	Rest  store.Rest `json:"-"`
}

type claimJSON struct {
	Stage     string     `json:"stage"`
	RenewedAt string     `json:"renewed_at"`
	At        string     `json:"at"`
	Rest      store.Rest `json:"-"`
}

// OthersUsing are the builders the other tickets on this machine use (design 7.5): each other ticket that is building
// with a fresh claim or a live lane counts one place, or one per live lane. 0.38.1: build.py others_using.
func OthersUsing(b *core.Build, minutes int) (int, []OtherTicket) {
	base := store.In(b.Project).Ticket("")
	entries, _ := os.ReadDir(base)
	total, detail := 0, []OtherTicket{}
	now := b.Now()
	for _, e := range entries {
		if e.Name() == b.ID || !e.IsDir() || e.Type()&os.ModeSymlink != 0 || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		folder := filepath.Join(base, e.Name())
		var info stageOnly
		if ok, err := store.ReadOr(filepath.Join(folder, "cell.json"), &info); !ok || err != nil || info.Stage != "building" {
			continue
		}
		var claim claimJSON
		claimed := false
		if ok, err := store.ReadOr(filepath.Join(folder, "claim.json"), &claim); ok && err == nil && claim.Stage == "building" {
			claimed = fresh(claim.RenewedAt, minutes, now) || fresh(claim.At, minutes, now)
		}
		live := LiveLanes(folder, minutes, now)
		if claimed || len(live) > 0 {
			n := max(1, len(live))
			total += n
			detail = append(detail, OtherTicket{Ticket: e.Name(), Builders: n})
		}
	}
	return total, detail
}
