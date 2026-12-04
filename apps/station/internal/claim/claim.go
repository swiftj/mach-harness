// Package claim is the intent station's claim.py (skills/intent/scripts/claim.py), the part the build
// station reaches: a person's take-over of a ticket (displaced.json, takeover.json), the refusal of a
// displaced worker (StationArgv, StationStop), and the commits made outside the stations since a
// take-over (Watch, Record). Files are read and written byte for byte as claim.py does.
package claim

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"mach/station/internal/pyjson"
)

const (
	File           = "claim.json"
	DefaultMinutes = 90
	Displaced      = "displaced.json"
	Takeover       = "takeover.json" // the take-over that stands: when, and the branch commit every station call ends on
)

var Steps = []string{"audit", "groom", "plan", "build", "build-lanes", "revise", "resolve-main", "verify", "review", "merge", "cleanup"}

var (
	holderRE = regexp.MustCompile(`^[0-9a-f]{8,64}$`)
	fullSHA  = regexp.MustCompile(`^[0-9a-f]{40}$`)
)

// Skew: a time further ahead than this is not believed.
const Skew = time.Minute

// Now is datetime.now(timezone.utc); tests replace it.
var Now = func() time.Time { return time.Now().UTC() }

func now() time.Time { return Now().UTC().Truncate(time.Microsecond) }

// dollar is Python's re.match on a pattern ending in `$`: `$` also matches before one final newline.
func dollar(re *regexp.Regexp, s string) bool {
	return re.MatchString(s) || strings.HasSuffix(s, "\n") && re.MatchString(s[:len(s)-1])
}

// stamp is moment.astimezone(timezone.utc).isoformat(timespec="seconds").
func stamp(moment time.Time) string {
	return moment.UTC().Format("2006-01-02T15:04:05") + "+00:00"
}

// parse is claim.parse: a string read as an ISO time ("Z" read as "+00:00"), naive taken as UTC.
func parse(value any) (time.Time, bool) {
	s, ok := value.(string)
	if !ok || s == "" {
		return time.Time{}, false
	}
	return FromISOFormat(strings.ReplaceAll(s, "Z", "+00:00"))
}

func validHolder(value any) bool {
	s, ok := value.(string)
	return ok && dollar(holderRE, s)
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// minutes is claim.minutes: factory.claim_minutes, a whole number of at least 1, else the default.
func minutes(config any) int {
	section := pyjson.Dict(pyjson.Dict(config).Get("factory"))
	if v, ok := pyjson.Int(section.Get("claim_minutes")); ok && v >= 1 {
		return int(v)
	}
	return DefaultMinutes
}

// loadJSON is json.loads(path.read_text(encoding="utf-8")), false where Python raises OSError or ValueError.
func loadJSON(path string) (any, bool) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, false
	}
	v, err := pyjson.Loads(raw)
	if err != nil || !validUTF8(raw) {
		return nil, false
	}
	return v, true
}

func validUTF8(b []byte) bool { return utf8.Valid(b) }

func stageOf(cellDir string) (string, bool) {
	cell, ok := loadJSON(filepath.Join(cellDir, "cell.json"))
	if !ok {
		return "", false
	}
	stage, isStr := pyjson.Dict(cell).Get("stage").(string)
	return stage, isStr && stage != ""
}

type claimRecord struct {
	step, stage, holder, at, renewedAt string
}

func read(cellDir string) *claimRecord {
	v, ok := loadJSON(filepath.Join(cellDir, File))
	data := pyjson.Dict(v)
	if !ok || data == nil {
		return nil
	}
	step, isStr := data.Get("step").(string)
	stage, stageOK := data.Get("stage").(string)
	if !isStr || !contains(Steps, step) || !stageOK || !validHolder(data.Get("holder")) {
		return nil
	}
	if _, ok := parse(data.Get("at")); !ok {
		return nil
	}
	c := &claimRecord{step: step, stage: stage, holder: data.Get("holder").(string), at: data.Get("at").(string)}
	c.renewedAt = c.at
	if _, ok := parse(data.Get("renewed_at")); ok {
		c.renewedAt = data.Get("renewed_at").(string)
	}
	return c
}

func lastMoment(c *claimRecord) (time.Time, bool) {
	a, okA := parse(c.at)
	r, okR := parse(c.renewedAt)
	switch {
	case okA && okR:
		if r.After(a) {
			return r, true
		}
		return a, true
	case okA:
		return a, true
	case okR:
		return r, true
	}
	return time.Time{}, false
}

// micros is (a - b) in whole microseconds, for any two datetimes Python can hold.
func micros(a, b time.Time) int64 {
	return (a.Unix()-b.Unix())*1000000 + int64(a.Nanosecond()/1000-b.Nanosecond()/1000)
}

// within is `difference < timedelta(minutes=limit)`, the difference in microseconds. No two datetimes are as far apart as
// 1e11 minutes, so a larger limit always holds (and int64 is not overflowed).
func within(difference int64, limit int) bool {
	return limit >= 100000000000 || difference < int64(limit)*60*1000000
}

func fresh(c *claimRecord, stage string, hasStage bool, limit int, current time.Time) bool {
	if c == nil || !hasStage || c.stage != stage {
		return false
	}
	moment, ok := lastMoment(c)
	if !ok {
		return false
	}
	if micros(moment, current) > int64(Skew/time.Microsecond) {
		return false
	}
	return within(micros(current, moment), limit)
}

func current(cellDir string, limit int) *claimRecord {
	c := read(cellDir)
	stage, ok := stageOf(cellDir)
	if fresh(c, stage, ok, limit, now()) {
		return c
	}
	return nil
}

// clock is claim.clock: "02:47 UTC" today, "2026-11-24 02:47 UTC" another day.
func clock(value any) string {
	moment, ok := parse(value)
	if !ok {
		if !pyjson.Truthy(value) {
			return "an unknown time"
		}
		return pyjson.PyStr(value)
	}
	moment = moment.UTC()
	today := now()
	if moment.Year() == today.Year() && moment.YearDay() == today.YearDay() {
		return moment.Format("15:04 UTC")
	}
	return moment.Format("2006-01-02 15:04 UTC")
}

// ---- a person's request is carried out ----

// displacedAll is claim.displaced_all: {holder: record}, in the file's order.
func displacedAll(cellDir string) *pyjson.Map {
	out := pyjson.NewMap()
	v, ok := loadJSON(filepath.Join(cellDir, Displaced))
	if !ok {
		return out
	}
	holders := pyjson.Dict(pyjson.Dict(v).Get("holders"))
	for _, key := range holders.Keys() {
		if value := pyjson.Dict(holders.Get(key)); validHolder(key) && value != nil {
			out.Set(key, value)
		}
	}
	return out
}

func displaced(cellDir string, holder *string) *pyjson.Map {
	if holder == nil || !validHolder(*holder) {
		return nil
	}
	return pyjson.Dict(displacedAll(cellDir).Get(*holder))
}

func stoppedWords(record *pyjson.Map) string {
	return fmt.Sprintf("This ticket was taken over by a person at %s. This worker's part stops here; nothing it had not "+
		"committed is used. Stop now and report that the ticket was taken over.", clock(record.Get("at")))
}

// git is claim._git: git with these arguments in `work`, output as text. A Git that cannot be started reads as
// a failed command (Python would raise there).
func git(work string, args ...string) (stdout string, code int) {
	cmd := exec.Command("git", args...)
	cmd.Dir = work
	var out strings.Builder
	cmd.Stdout = &out
	cmd.Stderr = &strings.Builder{}
	err := cmd.Run()
	if err != nil {
		if exit, ok := err.(*exec.ExitError); ok {
			return out.String(), exit.ExitCode()
		}
		return out.String(), -1
	}
	return out.String(), 0
}

// strip is str.strip(): Python's whitespace at both ends.
func strip(s string) string { return strings.TrimFunc(s, isSpace) }

// isSpace is str.isspace() for one character.
func isSpace(r rune) bool {
	switch r {
	case '\t', '\n', '\v', '\f', '\r', ' ', 0x1c, 0x1d, 0x1e, 0x1f, 0x85:
		return true
	}
	return r > 0xff && unicode.In(r, unicode.Zs, unicode.Zl, unicode.Zp) || r == 0xa0
}

func headOf(work string) (string, bool) {
	if info, err := os.Stat(work); err != nil || !info.IsDir() {
		return "", false
	}
	out, code := git(work, "rev-parse", "--verify", "-q", "HEAD")
	head := strip(out)
	return head, code == 0 && head != ""
}

func readTakeover(cellDir string) *pyjson.Map {
	v, _ := loadJSON(filepath.Join(cellDir, Takeover))
	return pyjson.Dict(v)
}

// writeTakeover is claim._write_takeover: a temporary file in the cell (mkstemp: mode 0600), renamed over takeover.json.
func writeTakeover(cellDir string, record *pyjson.Map) error {
	out, err := os.CreateTemp(cellDir, ".takeover-*.tmp")
	if err != nil {
		return err
	}
	_, err = out.WriteString(pyjson.DumpsWith(record, pyjson.Options{Indent: 2, EnsureASCII: true}) + "\n")
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(out.Name(), filepath.Join(cellDir, Takeover))
}

// Watch is claim.watch: at the start of a station call after a take-over, the commits on the branch that no station call
// ended on since the take-over, said once each and recorded as a deviation in build.json and build-report.json. Returns the
// sentence, or "" (None).
func Watch(cellDir string, ticketID string) string {
	record := readTakeover(cellDir)
	if record == nil {
		return ""
	}
	work := filepath.Join(cellDir, "repo")
	base := record.Get("known")
	tip, hasTip := headOf(work)
	if !pyjson.Truthy(base) || !hasTip || pyjson.PyStr(base) == tip && isString(base) {
		return ""
	}
	listed, code := git(work, "rev-list", "--reverse", pyjson.PyStr(base)+".."+tip)
	warned := map[string]bool{}
	for _, item := range warnedItems(record.Get("warned")) {
		warned[item] = true
	}
	var found []string
	if code == 0 {
		for _, sha := range strings.FieldsFunc(listed, isSpace) {
			if !warned[sha] {
				found = append(found, sha)
			}
		}
	}
	record.Set("known", tip)
	all := map[string]bool{}
	for item := range warned {
		all[item] = true
	}
	for _, sha := range found {
		all[sha] = true
	}
	sortedAll := make([]string, 0, len(all))
	for item := range all {
		sortedAll = append(sortedAll, item)
	}
	sort.Strings(sortedAll)
	record.Set("warned", sortedAll)
	_ = writeTakeover(cellDir, record)
	if len(found) == 0 {
		return ""
	}
	shown := make([]string, 0, 10)
	for _, sha := range found[:min(len(found), 10)] {
		shown = append(shown, firstRunes(sha, 10))
	}
	more := ""
	if len(found) > 10 {
		more = " and more"
	}
	said := fmt.Sprintf("%d commit(s) were made on this branch outside MACH's stations since the take-over at %s (%s%s). They are part of this change now: reviewers see "+
		"them. If they are not wanted, remove them before the next step.", len(found), clock(record.Get("at")), strings.Join(shown, ", "), more)
	commits := make([]any, 0, 50)
	for _, sha := range found[:min(len(found), 50)] {
		commits = append(commits, sha)
	}
	at := stamp(now())
	for _, name := range []string{"build.json", "build-report.json"} {
		path := filepath.Join(cellDir, name)
		v, ok := loadJSON(path)
		data := pyjson.Dict(v)
		if !ok || data == nil {
			continue
		}
		loop := data.Get("loop")
		if !data.Has("loop") {
			loop = data.Get("review_loop")
			if !data.Has("review_loop") {
				loop = int64(0)
			}
		}
		deviation := pyjson.M("task", nil, "type", "commits-outside-stations", "detail", said, "commits", commits, "by", "MACH", "at", at, "loop", loop)
		list, isList := data.SetDefault("deviations", []any{}).([]any)
		if !isList {
			panic(fmt.Sprintf("AttributeError: '%T' object has no attribute 'append'", data.Get("deviations")))
		}
		data.Set("deviations", append(list, deviation))
		_ = os.WriteFile(path, []byte(pyjson.DumpsWith(data, pyjson.Options{Indent: 2, EnsureASCII: true})+"\n"), 0o666)
	}
	return said
}

func isString(v any) bool { _, ok := v.(string); return ok }

// warnedItems is set(record.get("warned") or []) for the values MACH writes there: a list of strings. A string counts as its
// characters and a dict as its keys, as set() takes them.
func warnedItems(v any) []string {
	var out []string
	switch x := v.(type) {
	case string:
		for _, r := range x {
			out = append(out, string(r))
		}
	case []any:
		for _, item := range x {
			if s, ok := item.(string); ok {
				out = append(out, s)
			} else {
				panic(fmt.Sprintf("TypeError: '<' not supported between a %T in takeover.json's warned and a str", item))
			}
		}
	case *pyjson.Map:
		out = x.Keys()
	}
	return out
}

func firstRunes(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n])
	}
	return s
}

// Record is claim.record(cell_dir): at the end of any station call after a take-over, the branch commit it ended on is a
// station's. claim.py's holder and limit arguments are accepted there for callers and never used, so they are left out here.
func Record(cellDir string) {
	record := readTakeover(cellDir)
	if record == nil {
		return
	}
	tip, ok := headOf(filepath.Join(cellDir, "repo"))
	if known, isStr := record.Get("known").(string); ok && !(isStr && known == tip) {
		record.Set("known", tip)
		_ = writeTakeover(cellDir, record)
	}
}

// StationArgv is claim.station_argv(parser, argv): the arguments to parse, and the --holder given (nil when none). `commands`
// stands for the parser: each sub-command's name (as the subparsers' choices list them) and whether its own parser takes
// --holder, which then keeps it.
func StationArgv(commands map[string]bool, argv []string) ([]string, *string) {
	items := append([]string(nil), argv...)
	var holder *string
	keeps := false
	for _, item := range items {
		if takes, ok := commands[item]; ok {
			keeps = takes
			break
		}
	}
	out := []string{}
	for index := 0; index < len(items); {
		item := items[index]
		if item == "--holder" && index+1 < len(items) {
			value := items[index+1]
			holder = &value
			if keeps {
				out = append(out, items[index:index+2]...)
			}
			index += 2
			continue
		}
		if strings.HasPrefix(item, "--holder=") {
			value := strings.SplitN(item, "=", 2)[1]
			holder = &value
			if keeps {
				out = append(out, item)
			}
			index++
			continue
		}
		out = append(out, item)
		index++
	}
	return out, holder
}

func configMinutes(project string) int {
	config, ok := loadJSON(filepath.Join(project, ".factory", "config.json"))
	if !ok {
		config = pyjson.NewMap()
	}
	return minutes(config)
}

func inClaimWindow(cellDir string, limit int) bool {
	record := readTakeover(cellDir)
	if record == nil {
		return false
	}
	moment, ok := parse(record.Get("at"))
	return ok && within(micros(now(), moment), limit)
}

// StationStop is claim.station_stop: the refusal for a worker whose holder a person's take-over displaced, or "" (None).
// project "" is None; ticketID counts only when it is a string (isinstance(ticket_id, str)); holder nil is None; command ""
// is None.
func StationStop(project string, ticketID any, holder *string, command string, reads []string) string {
	ticket, isStr := ticketID.(string)
	if project == "" || !isStr {
		return ""
	}
	cellDir := filepath.Join(project, ".factory", "worktrees", ticket)
	if holder != nil && validHolder(*holder) {
		if record := displaced(cellDir, holder); record != nil {
			return stoppedWords(record)
		}
		return ""
	}
	if holder != nil || command == "" || contains(reads, command) {
		return ""
	}
	gone := displacedAll(cellDir)
	limit := configMinutes(project)
	if gone.Len() == 0 || current(cellDir, limit) == nil || !inClaimWindow(cellDir, limit) {
		return ""
	}
	var latest *pyjson.Map
	best := ""
	for i, key := range gone.Keys() {
		item := pyjson.Dict(gone.Get(key))
		at := pyjson.PyStr(item.Get("at"))
		if i == 0 || at > best {
			latest, best = item, at
		}
	}
	return fmt.Sprintf("This ticket was taken over by a person at %s, and this call names no holder, so MACH cannot tell it from "+
		"the worker taken over. Pass --holder <the holder your step's prompt names>. A person running a station by hand takes the ticket "+
		"first with run.py next %s --by-person --holder new and passes the holder it prints.", clock(latest.Get("at")), ticket)
}
