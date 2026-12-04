package build

// build.py's "lanes (M22)", first half: the settings, the moments, the state files and their locks, the lane record, the
// lanes at work and the builders' places other tickets use. Lane and Checkout are in lanes_cell.go.
//
// Where state lives. build.json holds the lane plan and each lane's status under "lanes"; only lanes-open and join write
// it, whole and atomically, under the lock file lanes/.lock. Each lane has its own folder, lanes/<L>/, holding its sparse
// worktree (repo/, on the branch mach-lane/<ticket>/<L>, made from the fork point) and its own state file, lane.json, which
// only the commands run in that lane write.

import (
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"mach/station/internal/claim"
	"mach/station/internal/lanes"
	"mach/station/internal/pyjson"
)

func init() {
	// lanes.py's load_parse_plan loads build.py's parse_plan; in Go the build package gives it.
	lanes.ParsePlan = ParsePlanAny
}

// AgentType is AGENT_TYPE: "mach-builder" where build.py is installed as a skill of its own (.claude/skills/mach-build/...),
// "mach:builder" in the plugin's layout. Found from build.py's path, as Python finds it from its own file.
func AgentType(project string) string {
	script := ScriptPath([]string{"--project", project})
	if script != "" {
		if resolved, err := pyjson.Resolve(script); err == nil {
			script = resolved
		}
		if strings.HasPrefix(filepath.Base(filepath.Dir(filepath.Dir(script))), "mach-") {
			return "mach-builder"
		}
	}
	return "mach:builder"
}

// Sibling is sibling(name) for lanes.py and landing.py: in Go both are packages of this program, so nothing is loaded; what
// is kept is Python's refusal when the script is not installed beside build.py (where build.py's path is known).
func Sibling(project, name string) error {
	script := ScriptPath([]string{"--project", project})
	if script == "" {
		return nil
	}
	if resolved, err := pyjson.Resolve(script); err == nil {
		script = resolved
	}
	if pyjson.IsFile(filepath.Join(filepath.Dir(script), name+".py")) {
		return nil
	}
	what := "planned"
	if name == "landing" {
		what = "joined"
	}
	return Refuse(name+".py is not installed beside build.py, so lanes cannot be "+what+".", name+"-missing")
}

// whole is whole(value): a whole number of at least 1, or 0 (None).
func whole(value any) int64 {
	if n, ok := pyjson.Int(value); ok && n >= 1 {
		return n
	}
	return 0
}

func dictSection(config *pyjson.Map, name string) *pyjson.Map {
	if section := pyjson.Dict(config.Get(name)); section != nil {
		return section
	}
	return pyjson.NewMap()
}

// MaxLanes is max_lanes(config): build.max_lanes, a whole number of at least 1, else DEFAULT_MAX_LANES.
func MaxLanes(config *pyjson.Map) int {
	if n := whole(dictSection(config, "build").Get("max_lanes")); n != 0 {
		return int(n)
	}
	return DefaultMaxLanes
}

// MaxBuilders is max_builders(config): factory.max_builders as written, else factory.max_parallel + build.max_lanes - 1.
func MaxBuilders(config *pyjson.Map) int {
	section := dictSection(config, "factory")
	if given := whole(section.Get("max_builders")); given != 0 {
		return int(given)
	}
	parallel := int(whole(section.Get("max_parallel")))
	if parallel == 0 {
		parallel = DefaultMaxParallel
	}
	return parallel + MaxLanes(config) - 1
}

// ClaimLimit is claim_limit(config): factory.claim_minutes, else DEFAULT_CLAIM_MINUTES.
func ClaimLimit(config *pyjson.Map) int {
	if n := whole(dictSection(config, "factory").Get("claim_minutes")); n != 0 {
		return int(n)
	}
	return DefaultClaimMinutes
}

// Moment is moment(value): the recorded time (a naive one taken as UTC), ok false for None.
func Moment(value any) (time.Time, bool) {
	return claim.FromISOFormat(strings.ReplaceAll(pyjson.PyStr(value), "Z", "+00:00"))
}

// Fresh is fresh(value, minutes): whether a recorded moment is less than `minutes` ago (and not believably in the future).
func Fresh(value any, minutes int) bool { return freshWithin(value, minutesSpan(float64(minutes))) }

// minutesSpan is timedelta(minutes=m): m minutes, to the nearest microsecond.
func minutesSpan(m float64) time.Duration {
	return time.Duration(pyjson.RoundInt(float64(m*60e6))) * time.Microsecond
}

// freshWithin is fresh(value, minutes) with the span already made.
func freshWithin(value any, span time.Duration) bool {
	if !pyjson.Truthy(value) {
		return false
	}
	when, ok := Moment(value)
	if !ok {
		return false
	}
	current := Now().UTC().Truncate(time.Microsecond)
	return !when.After(current.Add(5*time.Minute)) && current.Sub(when) < span
}

// WriteJSON is write_json(path, data): json.dumps(data, indent=2, ensure_ascii=False) and a newline, written to a temporary
// file beside it (mode 0600, as mkstemp makes it) and moved into place, so a reader sees the old file or the new one.
func WriteJSON(path string, data any) error {
	out, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	temp := out.Name()
	_, err = out.WriteString(pyjson.Pretty(data) + "\n")
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(temp, path)
	}
	if err != nil {
		_ = os.Remove(temp)
	}
	return err
}

// held is _HELD: the lock files this process holds now, and how deep.
var (
	held     = map[string]int{}
	heldLock sync.Mutex
)

func heldDepth(key string) int {
	heldLock.Lock()
	defer heldLock.Unlock()
	return held[key]
}

// FileLock is `with file_lock(path): body()`: an exclusive lock on one lock file for the whole of body, re-entered freely
// by this process.
func FileLock(path string, body func() error) error {
	key := path
	heldLock.Lock()
	if held[key] > 0 {
		held[key]++
		heldLock.Unlock()
		defer func() { heldLock.Lock(); held[key]--; heldLock.Unlock() }()
		return body()
	}
	heldLock.Unlock()
	if err := os.MkdirAll(filepath.Dir(path), 0o777); err != nil {
		return err
	}
	handle, err := os.OpenFile(key, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o666)
	if err != nil {
		return err
	}
	defer handle.Close()
	for {
		err = syscall.Flock(int(handle.Fd()), syscall.LOCK_EX)
		if err != syscall.EINTR {
			break
		}
	}
	if err != nil {
		return err
	}
	heldLock.Lock()
	held[key] = 1
	heldLock.Unlock()
	defer func() {
		heldLock.Lock()
		delete(held, key)
		heldLock.Unlock()
		_ = syscall.Flock(int(handle.Fd()), syscall.LOCK_UN)
	}()
	return body()
}

// LanesLockPath is lanes_lock_path(root).
func LanesLockPath(root string) string { return filepath.Join(root, "lanes", ".lock") }

// LanesLock is `with lanes_lock(cell): body()`: the lanes' lock held while body runs; taking it (outermost) reads
// build.json again.
func LanesLock(cell *Cell, body func() error) error {
	path := LanesLockPath(cell.Root)
	outermost := heldDepth(path) == 0
	return FileLock(path, func() error {
		if outermost {
			cell.State = LoadMap(cell.StatePath)
		}
		return body()
	})
}

// BuildersLock is `with builders_lock(project): body()`: one lock for the whole project, across tickets.
func BuildersLock(project string, body func() error) error {
	return FileLock(filepath.Join(project, ".factory", "worktrees", ".builders.lock"), body)
}

// HandoutKeys is HANDOUT_KEYS: what only lanes-open writes in a lane's state file.
var HandoutKeys = []string{"holder", "handed_at", "earlier_holders", "branch", "worktree_seconds", "restarted", "remade", "opened_at", "build", "made_at"}

// hashKey is a JSON value as a Python dict key: equal keys (1, 1.0, True) give the same string.
func hashKey(v any) string {
	switch x := v.(type) {
	case nil:
		return "N"
	case string:
		return "s" + x
	case bool:
		if x {
			return "n1"
		}
		return "n0"
	case int64:
		return "n" + strconv.FormatFloat(float64(x), 'g', -1, 64)
	case float64:
		return "n" + strconv.FormatFloat(x, 'g', -1, 64)
	}
	Raise(&pyException{"TypeError", "unhashable type"})
	return ""
}

// sortKeysDump is json.dumps(item, sort_keys=True).
func sortKeysDump(v any) string {
	return pyjson.DumpsWith(v, pyjson.Options{Indent: -1, EnsureASCII: true, SortKeys: true})
}

// sortedStrings is sorted(items) of strings (a list holding anything else is the TypeError Python raises).
func sortedStrings(items []any) []any {
	seen := map[string]bool{}
	var names []string
	for _, item := range items {
		s, ok := item.(string)
		if !ok {
			Raise(&pyException{"TypeError", "'<' not supported between instances"})
		}
		if !seen[s] {
			seen[s] = true
			names = append(names, s)
		}
	}
	sort.Strings(names)
	out := make([]any, len(names))
	for i, s := range names {
		out[i] = s
	}
	return out
}

// mapItems is `[item for item in value or []]` where each item must be a dict (else Python's AttributeError).
func mapItems(value any) []*pyjson.Map {
	list := pyjson.List(value)
	if list == nil && pyjson.Truthy(value) {
		Raise(&pyException{"TypeError", "not a list"})
	}
	out := make([]*pyjson.Map, 0, len(list))
	for _, item := range list {
		m := pyjson.Dict(item)
		if m == nil {
			Raise(&pyException{"AttributeError", "an item is not a dict"})
		}
		out = append(out, m)
	}
	return out
}

// MergeLaneState is merge_lane_state(mine, disk): what a lane command writes, merged with what is on disk now.
func MergeLaneState(mine, disk *pyjson.Map) *pyjson.Map {
	if !pyjson.Truthy(disk) {
		return mine
	}
	if !pyjson.Equal(disk.Get("made_at"), mine.Get("made_at")) {
		return disk
	}
	merged := mine.Copy()
	for _, key := range HandoutKeys {
		if disk.Has(key) {
			merged.Set(key, disk.Get(key))
		} else {
			merged.Pop(key)
		}
	}
	theirs := map[string]*pyjson.Map{}
	for _, item := range pyjson.List(orList(disk.Get("tasks"))) {
		if task := pyjson.Dict(item); task != nil {
			theirs[hashKey(task.Get("id"))] = task
		}
	}
	tasks := []any{}
	for _, task := range mapItems(mine.Get("tasks")) {
		other := theirs[hashKey(task.Get("id"))]
		if other == nil {
			other = pyjson.NewMap()
		}
		if pyjson.Equal(other.Get("status"), "done") && !pyjson.Equal(task.Get("status"), "done") {
			tasks = append(tasks, other)
		} else {
			tasks = append(tasks, task)
		}
	}
	merged.Set("tasks", tasks)
	seen := map[string]bool{}
	deviations := []any{}
	for _, item := range pyjson.List(orList(mine.Get("deviations"))) {
		seen[sortKeysDump(item)] = true
		deviations = append(deviations, item)
	}
	for _, item := range pyjson.List(orList(disk.Get("deviations"))) {
		if !seen[sortKeysDump(item)] {
			deviations = append(deviations, item)
		}
	}
	merged.Set("deviations", deviations)
	merged.Set("test_files", sortedStrings(append(append([]any{}, pyjson.List(orList(mine.Get("test_files")))...), pyjson.List(orList(disk.Get("test_files")))...)))
	if runs := pyjson.Dict(disk.Get("setup_runs")); runs != nil {
		combined := runs.Copy()
		if own := pyjson.Dict(mine.Get("setup_runs")); own != nil {
			combined.Update(own)
		}
		merged.Set("setup_runs", combined)
	}
	for _, key := range []string{"last_step_at", "started_at"} {
		var values []any
		for _, value := range []any{mine.Get(key), disk.Get(key)} {
			if pyjson.Truthy(value) {
				values = append(values, value)
			}
		}
		if len(values) > 0 {
			pick := values[0]
			if len(values) == 2 {
				a, okA := values[0].(string)
				b, okB := values[1].(string)
				if !okA || !okB {
					Raise(&pyException{"TypeError", "'<' not supported between instances"})
				}
				if (key == "last_step_at" && b > a) || (key == "started_at" && b < a) {
					pick = values[1]
				}
			}
			merged.Set(key, pick)
		}
	}
	return merged
}

// orList is `value or []`.
func orList(value any) any {
	if !pyjson.Truthy(value) {
		return []any{}
	}
	if pyjson.List(value) == nil {
		Raise(&pyException{"TypeError", "not a list"})
	}
	return value
}

// SaveShared is save_shared(cell): build.json written whole and atomically (the caller holds the lanes' lock).
func SaveShared(cell *Cell) error {
	cell.State.Set("updated_at", NowISO())
	return WriteJSON(cell.StatePath, cell.State)
}

// LaneRecord is lane_record(cell): build.json's lane record, or nil for a build without lanes.
func LaneRecord(cell *Cell) *pyjson.Map {
	record := pyjson.Dict(cell.State.Get("lanes"))
	if record != nil && pyjson.List(record.Get("lanes")) != nil {
		return record
	}
	return nil
}

// JoinedLanes is joined_lanes(cell): the lane record when the lanes are joined, else nil.
func JoinedLanes(cell *Cell) *pyjson.Map {
	record := LaneRecord(cell)
	if record != nil && pyjson.Equal(record.Get("state"), "joined") {
		return record
	}
	return nil
}

// recordLanes is record["lanes"] as dicts.
func recordLanes(record *pyjson.Map) []*pyjson.Map {
	return mapItems(key(record, "lanes"))
}

// LaneRecordOf is lane_record_of(record, name): the lane's entry, or a new empty dict.
func LaneRecordOf(record *pyjson.Map, name string) *pyjson.Map {
	for _, entry := range mapItems(orList(record.Get("lanes"))) {
		if pyjson.Equal(entry.Get("lane"), name) {
			return entry
		}
	}
	return pyjson.NewMap()
}

// LaneOf is lane_of(cell, task_id): the lane a task is built in, or "" (None).
func LaneOf(cell *Cell, taskID string) string {
	record := LaneRecord(cell)
	if record == nil || pyjson.Equal(record.Get("state"), "sequential") {
		return ""
	}
	for _, entry := range recordLanes(record) {
		for _, id := range pyjson.List(orList(entry.Get("tasks"))) {
			if pyjson.Equal(id, taskID) {
				return pyjson.PyStr(key(entry, "lane"))
			}
		}
	}
	return ""
}

// laneNames is [entry["lane"] for entry in record["lanes"]], as str() prints each.
func laneNames(record *pyjson.Map) []string {
	var names []string
	for _, entry := range recordLanes(record) {
		names = append(names, pyjson.PyStr(key(entry, "lane")))
	}
	return names
}

// LanesOpenRefusal is lanes_open_refusal(cell, record).
func LanesOpenRefusal(cell *Cell, record *pyjson.Map) string {
	names := strings.Join(laneNames(record), ", ")
	t := cell.TicketID
	return "The lanes of " + t + " are open (" + names + "), so nothing is built in the ticket's own checkout until they are joined. " +
		"A lane's builder runs: build.py next " + t + " --lane <L>. A lane that cannot finish is handed back to the ticket's builder: build.py " +
		"hand-back " + t + " --lane <L> --reason \"<why>\". When every lane is done or handed back, the line runs: build.py join " + t + "."
}

// laneFolders is sorted((root / "lanes").glob("L*/lane.json")): each lane folder's name, in Path order.
func laneFolders(cellRoot string) []string {
	entries, err := os.ReadDir(filepath.Join(cellRoot, "lanes"))
	if err != nil {
		return nil
	}
	var names []string
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasPrefix(name, "L") {
			continue
		}
		if !pyjson.IsDir(filepath.Join(cellRoot, "lanes", name)) {
			continue
		}
		if _, err := os.Lstat(filepath.Join(cellRoot, "lanes", name, "lane.json")); err != nil {
			continue
		}
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// LanesAtWork is lanes_at_work(cell_root, minutes): the lanes of a cell whose builder is at work, each with its holder and
// times. Reads only.
func LanesAtWork(cellRoot string, minutes int) []*pyjson.Map {
	return lanesAtWorkWithin(cellRoot, minutesSpan(float64(minutes)))
}

// lanesAtWorkWithin is lanes_at_work(cell_root, minutes) for any number of minutes (the lib bridge's limit may be a float).
func lanesAtWorkWithin(cellRoot string, span time.Duration) []*pyjson.Map {
	found := []*pyjson.Map{}
	for _, name := range laneFolders(cellRoot) {
		value := LoadJSON(filepath.Join(cellRoot, "lanes", name, "lane.json"), pyjson.NewMap())
		if !pyjson.Truthy(value) {
			value = pyjson.NewMap()
		}
		data := pyjson.Dict(value)
		if data == nil {
			continue
		}
		last := data.Get("last_step_at")
		if !pyjson.Truthy(last) {
			last = data.Get("handed_at")
		}
		if pyjson.Equal(data.Get("status"), "open") && freshWithin(last, span) {
			found = append(found, pyjson.M("lane", name, "holder", data.Get("holder"), "handed_at", data.Get("handed_at"), "last_step_at", last))
		}
	}
	return found
}

// LiveLanes is live_lanes(cell_root, minutes).
func LiveLanes(cellRoot string, minutes int) []string {
	var names []string
	for _, lane := range LanesAtWork(cellRoot, minutes) {
		names = append(names, lane.Get("lane").(string))
	}
	return names
}

// OthersUsing is others_using(cell, minutes): the builders' places other tickets on this machine use, and those tickets.
func OthersUsing(cell *Cell, minutes int) (int, []*pyjson.Map) {
	total, detail := 0, []*pyjson.Map{}
	base := filepath.Join(cell.Project, ".factory", "worktrees")
	if !pyjson.IsDir(base) {
		return total, detail
	}
	entries, err := os.ReadDir(base)
	if err != nil {
		Raise(err)
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	sort.Strings(names)
	for _, name := range names {
		folder := filepath.Join(base, name)
		if name == cell.TicketID || !pyjson.IsDir(folder) {
			continue
		}
		if info, err := os.Lstat(folder); err == nil && info.Mode()&os.ModeSymlink != 0 {
			continue
		}
		info := pyjson.Dict(LoadJSON(filepath.Join(folder, "cell.json"), pyjson.NewMap()))
		if info == nil || !pyjson.Equal(info.Get("stage"), "building") {
			continue
		}
		held := pyjson.Dict(LoadJSON(filepath.Join(folder, "claim.json"), pyjson.NewMap()))
		claimed := false
		if held != nil && pyjson.Equal(held.Get("stage"), "building") {
			for _, k := range []string{"renewed_at", "at"} {
				if pyjson.Truthy(held.Get(k)) && Fresh(held.Get(k), minutes) {
					claimed = true
					break
				}
			}
		}
		live := LiveLanes(folder, minutes)
		if claimed || len(live) > 0 {
			builders := max(1, len(live))
			total += builders
			detail = append(detail, pyjson.M("ticket", name, "builders", builders))
		}
	}
	return total, detail
}
