package build

// build.py's lanes that wait for a place, the plan built one task at a time instead (go_sequential), and hand-back:
// _names, own_lanes_at_work, waiting_words, waiting_record, still_waiting, refresh_waiting, refresh_waiting_on_disk,
// fewer_words, go_sequential, cmd_hand_back.

import (
	"path/filepath"
	"strconv"
	"strings"

	"mach/station/internal/pyjson"
)

// names is _names(items): "a", "a and b", "a, b and c", or "".
func names(items []string) string {
	switch {
	case len(items) == 1:
		return items[0]
	case len(items) > 0:
		return strings.Join(items[:len(items)-1], ", ") + " and " + items[len(items)-1]
	}
	return ""
}

// OwnLanesAtWork is own_lanes_at_work(cell, record): this ticket's lanes handed out and not finished.
func OwnLanesAtWork(cell *Cell, record *pyjson.Map) []string {
	var out []string
	for _, entry := range mapItems(orList(record.Get("lanes"))) {
		if pyjson.Equal(entry.Get("status"), "open") && LaneStatus(cell, entry) == "open" {
			out = append(out, pyjson.PyStr(key(entry, "lane")))
		}
	}
	return out
}

func plural(n int, many, one string) string {
	if n > 1 {
		return many
	}
	return one
}

// WaitingWords is waiting_words(lanes, own, used, others, cap, setting): the one sentence a person reads for lanes that wait.
func WaitingWords(lanes, own []string, used int, others []string, cap, setting int) string {
	who := plural(len(lanes), "Lanes ", "Lane ") + names(lanes)
	verb := plural(len(lanes), "wait", "waits")
	mine := ""
	if len(own) > 0 {
		mine = plural(len(own), "lanes ", "lane ") + names(own) + " of this ticket"
	}
	theirs := ""
	if len(others) > 0 {
		theirs = plural(len(others), "tickets ", "ticket ") + names(others)
	}
	if len(own) > 0 && len(own) >= setting {
		s := "s"
		if setting == 1 {
			s = ""
		}
		return who + " " + verb + " for one of this ticket's lanes to finish: build.max_lanes lets " + strconv.Itoa(setting) + " lane" + s + " of one " +
			"ticket run at once, and " + names(own) + " " + plural(len(own), "are", "is") + " at work."
	}
	if used+len(own) < cap {
		return who + " " + verb + " to be started: a builder place is free again (" + strconv.Itoa(used+len(own)) + " of " + strconv.Itoa(cap) +
			" in use, factory.max_builders), and the line starts it at its next lanes-start."
	}
	if used >= cap && len(own) > 0 {
		words := who + " " + verb + " for a free builder place: all " + strconv.Itoa(cap) + " are in use"
		if theirs != "" {
			words += " by " + theirs
		}
		return words + ", and this ticket keeps one place of its own for " + strings.ReplaceAll(mine, " of this ticket", "") + " (factory.max_builders)."
	}
	var parts []string
	for _, part := range []string{theirs, mine} {
		if part != "" {
			parts = append(parts, part)
		}
	}
	by := strings.Join(parts, " and by ")
	words := who + " " + verb + " for a free builder place: " + strconv.Itoa(used+len(own)) + " of " + strconv.Itoa(cap) + " are in use"
	if by != "" {
		words += ", by " + by
	}
	return words + " (factory.max_builders)."
}

// placesUsed is others_using's answer, given to waiting_record as `counted`.
type placesUsed struct {
	used   int
	others []*pyjson.Map
}

// WaitingRecord is waiting_record(cell, record, lanes, granted, counted): build.json's lanes.waiting, or nil (None) when no
// lane waits. counted nil is None (the places are counted here).
func WaitingRecord(cell *Cell, record *pyjson.Map, lanes []string, granted int, counted *placesUsed) any {
	if len(lanes) == 0 {
		return nil
	}
	if counted == nil {
		used, others := OthersUsing(cell, ClaimLimit(cell.Config))
		counted = &placesUsed{used, others}
	}
	tickets := []string{}
	for _, item := range counted.others {
		if item != nil && pyjson.Truthy(item.Get("ticket")) {
			tickets = append(tickets, pyjson.PyStr(item.Get("ticket")))
		}
	}
	own := OwnLanesAtWork(cell, record)
	cap := MaxBuilders(cell.Config)
	return pyjson.M("at", NowISO(), "lanes", append([]string{}, lanes...), "granted", granted, "max_builders", cap, "used_by_others", counted.used,
		"other_tickets", tickets, "why", WaitingWords(lanes, own, counted.used, tickets, cap, MaxLanes(cell.Config)))
}

// StillWaiting is still_waiting(cell, record): the lanes of the recorded wait that still wait.
func StillWaiting(cell *Cell, record *pyjson.Map) []string {
	earlier := pyjson.Dict(record.Get("waiting"))
	if earlier == nil {
		earlier = pyjson.NewMap()
	}
	atWork := map[string]bool{}
	for _, name := range OwnLanesAtWork(cell, record) {
		atWork[name] = true
	}
	left := []string{}
	for _, item := range pyjson.List(orList(earlier.Get("lanes"))) {
		name := pyjson.PyStr(item)
		entry := LaneRecordOf(record, name)
		status := entry.Get("status")
		if pyjson.Truthy(entry) && (pyjson.Equal(status, "planned") || pyjson.Equal(status, "open")) && !atWork[name] && LaneStatus(cell, entry) != "done" {
			left = append(left, name)
		}
	}
	return left
}

// pyInt is int(value) for a JSON value (a float truncated, a string parsed; anything else Python's TypeError).
func pyInt(value any) int {
	switch x := value.(type) {
	case int64:
		return int(x)
	case float64:
		return int(x)
	case bool:
		if x {
			return 1
		}
		return 0
	case string:
		if n, ok := pyjson.ParseInt(x); ok {
			return int(n)
		}
		Raise(&ValueError{Msg: "invalid literal for int() with base 10: " + pyjson.PyRepr(x)})
	}
	Raise(&pyException{"TypeError", "int() argument must be a string or a real number"})
	return 0
}

// RefreshWaiting is refresh_waiting(cell, record): say again why the lanes that wait still wait, or clear the record when
// none does. Changes record in place; true when it changed.
func RefreshWaiting(cell *Cell, record *pyjson.Map) bool {
	earlier := pyjson.Dict(record.Get("waiting"))
	if earlier == nil {
		return false
	}
	if !pyjson.Equal(record.Get("state"), "open") {
		record.Set("waiting", nil)
		return true
	}
	fresh := WaitingRecord(cell, record, StillWaiting(cell, record), pyInt(orZero(earlier.Get("granted"))), nil)
	if m, ok := fresh.(*pyjson.Map); ok && pyjson.Equal(earlier.Get("why"), m.Get("why")) && pyjson.Equal(earlier.Get("lanes"), m.Get("lanes")) {
		return false
	}
	record.Set("waiting", fresh)
	return true
}

// RefreshWaitingOnDisk is refresh_waiting_on_disk(cell): refresh_waiting for a lane's own command (it holds the lanes'
// lock): build.json read again and written only when the wait changed. Never stops the lane's step.
func RefreshWaitingOnDisk(cell *Cell) {
	err := Catch(func() error {
		path := filepath.Join(cell.Root, "build.json")
		value := LoadJSON(path, pyjson.NewMap())
		if !pyjson.Truthy(value) {
			value = pyjson.NewMap()
		}
		state := pyjson.Dict(value)
		if state == nil {
			return &pyException{"AttributeError", "build.json is not a dict"}
		}
		record := pyjson.Dict(state.Get("lanes"))
		if record == nil || pyjson.Dict(record.Get("waiting")) == nil {
			return nil
		}
		if RefreshWaiting(cell, record) {
			state.Set("updated_at", NowISO())
			return WriteJSON(path, state)
		}
		return nil
	})
	if err == nil {
		return
	}
	if _, refused := AsBuildError(err); refused || IsOSError(err) || IsValueError(err) {
		return
	}
	Raise(err)
}

// FewerWords is fewer_words(started, left, limited_by, own_place): why fewer lanes were started now than are left.
func FewerWords(started, left int, limitedBy string, ownPlace bool) string {
	if ownPlace {
		return "Only " + strconv.Itoa(started) + " started because every builder's place on this machine is in use (" + limitedBy + "): this ticket keeps its own " +
			"place, so one lane runs now and the others follow as places come free. "
	}
	return "Only " + strconv.Itoa(started) + " of the " + strconv.Itoa(left) + " started now, because of the limits in force (" + limitedBy +
		"); the others follow as places come free. "
}

// GoSequential is go_sequential(cell, record, why, granted, extra): the lanes are not opened; the plan is built one task
// at a time in the cell. The caller holds the lanes' lock.
func GoSequential(cell *Cell, record *pyjson.Map, why string, granted int, extra *pyjson.Map) int {
	record.Update(pyjson.M("state", "sequential", "why", why, "decided_at", NowISO()))
	record.Update(extra)
	if record.Has("waiting") {
		record.Set("waiting", nil)
	}
	entries := recordLanes(record)
	for _, entry := range entries {
		entry.Set("status", "sequential")
	}
	cell.Deviation(nil, "lanes-sequential", why)
	lastDeviation(cell).Update(pyjson.M("by", "build station", "lanes", len(entries), "granted", granted, "cause", extra.Get("cause")))
	if err := SaveShared(cell); err != nil {
		Raise(err)
	}
	Telemetry(cell.Root, "gate.evaluated", "build", func() any {
		return pyjson.M("gate", "build.lanes-open", "outcome", "refuse", "reason_code", "sequential", "overridden_by_reason", false,
			"lanes", len(pyjson.List(record.Get("lanes"))), "granted", granted)
	})
	Answer(pyjson.M("status", "SEQUENTIAL", "lanes", []any{}, "why", why, "recorded", "A deviation for the reviewers, with this reason.",
		"next", "build.py next "+cell.TicketID), true)
	return 0
}

// CmdHandBack is cmd_hand_back: a lane that cannot finish hands its remaining tasks back to the cell.
func CmdHandBack(cell *Cell, args *Args) (int, error) {
	if err := cell.RequireStarted(); err != nil {
		return 0, err
	}
	t := cell.TicketID
	reason := strings.Join(pyjson.Split(Str(args.Reason)), " ")
	if reason == "" {
		return 0, Refuse("--reason is required: say why this lane cannot finish (for example, the file of another lane it needs). It goes to the "+
			"reviewers.", "no-reason")
	}
	name := Str(args.Lane)
	noLanes := t + " is not built in lanes; there is no lane to hand back. Its tasks are built on the ticket's branch: build.py next " + t
	if LaneRecord(cell) == nil {
		return 0, Refuse(noLanes, "no-lanes")
	}
	var finished, unfinished []string
	ready := false
	err := LanesLock(cell, func() error {
		record := LaneRecord(cell)
		if record == nil {
			return Refuse(noLanes, "no-lanes")
		}
		entry := LaneRecordOf(record, name)
		if !pyjson.Truthy(entry) {
			return Refuse(t+" has no lane "+name+". Its lanes: "+strings.Join(laneNames(record), ", ")+".", "unknown-lane")
		}
		state := record.Get("state")
		if pyjson.Equal(state, "joined") {
			return Refuse("The lanes of "+t+" are already joined, so every task left is built on the ticket's branch: build.py next "+t, "already-joined")
		}
		if pyjson.Equal(state, "sequential") {
			return Refuse("The plan of "+t+" is built one task at a time on the ticket's branch already; there is no lane to hand back. "+
				"build.py next "+t, "no-lanes")
		}
		if !pyjson.Equal(state, "open") {
			return Refuse("The lanes of "+t+" are not open yet, so nothing has been built in lane "+name+". To build the whole plan one "+
				"task at a time on the ticket's branch instead, the line opens the lanes with a grant of one: build.py lanes-open "+t+" "+
				"--holder <holder> --grant 1.", "lanes-not-open")
		}
		status := entry.Get("status")
		if pyjson.Equal(status, "handed-back") || pyjson.Equal(status, "joined") || pyjson.Equal(status, "set-aside") {
			return Refuse("Lane "+name+" of "+t+" was already handed back ("+pyjson.PyStr(OrEmpty(entry.Get("handed_back")).Get("reason"))+"). When every "+
				"other lane is done: build.py join "+t, "already-handed-back")
		}
		lane := NewLane(cell, name)
		if err := CheckHolder(cell, lane, args.Holder); err != nil {
			return err
		}
		var tasks []*pyjson.Map
		if pyjson.Truthy(lane.State.Get("tasks")) {
			tasks = mapItems(lane.State.Get("tasks"))
		} else {
			for _, id := range pyjson.List(orList(entry.Get("tasks"))) {
				tasks = append(tasks, pyjson.M("id", id, "status", "pending"))
			}
		}
		finished, unfinished = []string{}, []string{}
		for _, task := range tasks {
			if pyjson.Equal(task.Get("status"), "done") {
				finished = append(finished, pyjson.PyStr(key(task, "id")))
			}
		}
		for _, task := range tasks {
			if !pyjson.Equal(task.Get("status"), "done") {
				unfinished = append(unfinished, pyjson.PyStr(key(task, "id")))
			}
		}
		if len(unfinished) == 0 {
			return Refuse("Lane "+name+" of "+t+" is done: every one of its tasks is built, so nothing is left to hand back. When every "+
				"lane is done: build.py join "+t, "lane-done")
		}
		at := NowISO()
		var holder any
		if args.Holder != nil {
			holder = *args.Holder
		}
		entry.Set("status", "handed-back")
		entry.Set("handed_back", pyjson.M("at", at, "reason", reason, "holder", holder, "finished_then", finished, "unfinished_then", unfinished,
			"suite_then", lane.State.Get("suite")))
		said := "Lane " + name + " handed its remaining tasks (" + strings.Join(unfinished, ", ") + ") back to the ticket's builder, to be built one " +
			"at a time after the join: " + reason
		if len(finished) > 0 {
			said += ". Its finished tasks (" + strings.Join(finished, ", ") + ") land at the join."
		} else {
			said += "."
		}
		cell.Deviation(nil, "lane-handed-back", said)
		lastDeviation(cell).Update(pyjson.M("lane", name, "tasks", unfinished, "finished", finished, "reason", reason, "holder", holder))
		RefreshWaiting(cell, record)
		if err := SaveShared(cell); err != nil {
			return err
		}
		ready = true
		for _, other := range recordLanes(record) {
			if pyjson.Equal(other.Get("status"), "handed-back") {
				continue
			}
			if !pyjson.Equal(NewLane(cell, pyjson.PyStr(key(other, "lane"))).State.Get("status"), "done") {
				ready = false
				break
			}
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	Telemetry(cell.Root, "gate.evaluated", "build", func() any {
		return pyjson.M("gate", "build.hand-back", "outcome", "pass", "reason_code", "lane-handed-back", "overridden_by_reason", true, "lane", name)
	})
	next := "A lane builder stops here and reports. The other lanes carry on; when every lane is done or handed back: build.py join " + t + "."
	if ready {
		next = "Every lane is done or handed back: build.py join " + t + ". The handed-back tasks are then built on the ticket's branch: build.py next " + t
	}
	Answer(pyjson.M("status", "HANDED_BACK", "lane", name, "finished", finished, "handed_back", unfinished,
		"recorded", "A deviation for the reviewers, with the reason.", "next", next), true)
	return 0, nil
}
