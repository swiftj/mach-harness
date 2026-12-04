package work

import (
	"bytes"
	"encoding/json/v2"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// The lifecycle log: one append-only file per ticket, lifecycle.jsonl, one record per line, in which every station says
// what it has just decided and recorded. The Factory Floor's observer reads it live. The stations' own files stay the
// authority; this log only says, in order, what they recorded, so a station writes it after its own files, never before.
//
// What readers rely on, held from 0.38.1:
//   - Record never fails the station: a record that cannot be written is said once on standard error and dropped.
//   - One record is one write of one whole line, then a sync.
//   - seq is given under a short lock on the log itself (the same lock 0.38.1's Python took). When the lock is not free
//     within lockWait the record is written with "seq": null rather than wait. Readers order by line, not by seq.
//   - A torn last line is never extended: the next record starts on a new line; readers skip a line that is not whole.
//   - data holds identifiers, counts, outcomes, hashes, short commits and paths relative to the ticket's folder; safe
//     drops anything that looks like an absolute path and anything that is not a plain value.

// LogFile is the log's name in the ticket's folder.
const LogFile = "lifecycle.jsonl"

const (
	logVersion = 1
	lockWait   = 200 * time.Millisecond
	maxText    = 120
	maxItems   = 50
)

// Record types and stations the log knows. A record of another type or station is a mistake in MACH and is not written.
const (
	Entered       = "station.entered"
	Exited        = "station.exited"
	GateEvaluated = "gate.evaluated"
	TicketParked  = "ticket.parked"
	TicketUnpark  = "ticket.unparked"
)

var (
	LogStations = []string{"groom", "plan", "audit", "build", "verify", "review", "human-approval", "merge", "cleanup"}
	LogTypes    = []string{Entered, Exited, GateEvaluated, "build.task_completed", "verify.check_recorded",
		"review.round_started", "review.verdict_submitted", "review.decided", "human.approval_recorded",
		"merge.completed", "cleanup.completed", "review.exception_recorded", "review.scan_recorded", TicketParked, TicketUnpark}
	// judgedStations are those whose work belongs to a judging round.
	judgedStations = []string{"build", "verify", "review", "human-approval"}

	executionIDRE = regexp.MustCompile(`^x[0-9a-f]{12}$`)
	keyRE         = regexp.MustCompile(`^[a-z][a-z0-9_]{0,39}$`)
	absoluteRE    = regexp.MustCompile(`^(?:/|\\|~|[A-Za-z]:[\\/])`)
	commitRE      = regexp.MustCompile(`^[0-9a-f]{7,64}$`)
	ruleIDRE      = regexp.MustCompile(`\b(?:(?:FR|INV|AC)-\d{2,}|R\d{1,3})\b`)
)

// Event is one record of the log, exactly the shape the observer and the Factory Floor read.
type Event struct {
	V           int            `json:"v"`
	Seq         *int           `json:"seq"`
	At          string         `json:"at"` // UTC to the millisecond: "2026-11-12T10:15:03.412Z"
	TicketID    string         `json:"ticket_id"`
	Type        string         `json:"type"`
	Station     string         `json:"station"`
	Visit       string         `json:"visit"` // "<station>#<n>": the station's n-th visit
	Round       *int           `json:"round"`
	ExecutionID *string        `json:"execution_id"`
	Data        map[string]any `json:"data"`
}

// Log is one ticket's lifecycle log.
type Log struct {
	Dir string // the ticket's folder
	Env Env
}

// Round says which judging round a record belongs to.
type Round struct {
	auto  bool
	value int
}

// AutoRound reads the round from build.json for the judged stations (build, verify, review, human-approval) and gives
// none elsewhere. It is what Record uses.
var AutoRound = Round{auto: true}

// NoRound is a record that belongs to no round.
var NoRound = Round{}

// InRound is a record of round n (counted from 1).
func InRound(n int) Round { return Round{value: n} }

// Record appends one record. It never fails: a record that cannot be written is said once on standard error.
func (l *Log) Record(typ, station string, data map[string]any) {
	l.Write(typ, station, data, AutoRound, false)
}

// Enter records station.entered, or nothing when the station's latest visit is still open (a resumed session is the
// same visit).
func (l *Log) Enter(station string, data map[string]any) {
	l.Write(Entered, station, data, AutoRound, true)
}

// Exit records station.exited.
func (l *Log) Exit(station string, data map[string]any) {
	l.Write(Exited, station, data, AutoRound, false)
}

// Gate records gate.evaluated: a gate's outcome ("pass", "refuse", "override") and the refusal's code.
func (l *Log) Gate(station, gate, outcome string, code *string, overridden bool, more map[string]any) {
	data := map[string]any{"gate": gate, "outcome": outcome, "reason_code": nil, "overridden_by_reason": overridden}
	if code != nil {
		data["reason_code"] = *code
	}
	for k, v := range more {
		data[k] = v
	}
	l.Record(GateEvaluated, station, data)
}

// Write appends one record with the round given; once (station.entered only) writes nothing when the station's latest
// visit is still open. Never fails.
func (l *Log) Write(typ, station string, data map[string]any, round Round, once bool) {
	if err := l.write(typ, station, data, round, once); err != nil {
		fmt.Fprintf(os.Stderr, "mach lifecycle: not recorded (%v)\n", err)
	}
}

// Events is the log's whole records, in file order. A damaged log gives what can be read.
func (l *Log) Events() []Event {
	raw, err := os.ReadFile(filepath.Join(l.Dir, LogFile))
	if err != nil {
		return nil
	}
	return parseEvents(raw)
}

func parseEvents(raw []byte) []Event {
	var events []Event
	for _, line := range bytes.Split(raw, []byte("\n")) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 || !utf8.Valid(line) {
			continue
		}
		var e Event
		if json.Unmarshal(line, &e) != nil || e.V != logVersion || e.Type == "" {
			continue
		}
		events = append(events, e)
	}
	return events
}

// cellDir is the ticket's folder when it is a real, started ticket's; the log never makes one.
func (l *Log) cellDir() (string, bool) {
	root := filepath.Clean(l.Dir)
	if !TicketIDRE.MatchString(filepath.Base(root)) || filepath.Base(filepath.Dir(root)) != "worktrees" {
		return "", false
	}
	if info, err := os.Lstat(root); err != nil || info.Mode()&os.ModeSymlink != 0 {
		return "", false
	}
	return root, isFile(filepath.Join(root, "cell.json"))
}

func (l *Log) write(typ, station string, data map[string]any, round Round, once bool) error {
	root, ok := l.cellDir()
	if !ok {
		return nil
	}
	if !slices.Contains(LogTypes, typ) || !slices.Contains(LogStations, station) {
		return fmt.Errorf("unknown lifecycle record %s for %s", typ, station)
	}
	path := filepath.Join(root, LogFile)
	f, err := openLog(path)
	if err != nil {
		return err
	}
	defer f.Close() // closing gives the lock back
	locked := lockLog(f, lockWait)
	before, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if round.auto {
		round = judgingRound(root, station)
	}
	event := l.render(parseEvents(before), filepath.Base(root), typ, station, data, round, locked, once)
	if event == nil {
		return nil
	}
	line, err := json.Marshal(event, json.Deterministic(true))
	if err != nil {
		return err
	}
	line = append(line, '\n')
	if len(before) > 0 && before[len(before)-1] != '\n' {
		line = append([]byte("\n"), line...)
	}
	if _, err := f.Write(line); err != nil {
		return err
	}
	return f.Sync()
}

// judgingRound is round 1 until the first revision, from the build station's own build.json; none off the judged
// stations.
func judgingRound(dir, station string) Round {
	if !slices.Contains(judgedStations, station) {
		return NoRound
	}
	var b struct {
		Loop *int `json:"loop"`
	}
	if raw, err := os.ReadFile(filepath.Join(dir, "build.json")); err == nil && json.Unmarshal(raw, &b) == nil && b.Loop != nil && *b.Loop >= 0 {
		return InRound(*b.Loop + 1)
	}
	return InRound(1)
}

func (l *Log) render(records []Event, ticket, typ, station string, data map[string]any, round Round, locked, once bool) *Event {
	entered, open, lastSeq := visits(records)
	count, isOpen := entered[station], open[station]
	var number int
	switch {
	case typ == Entered:
		if once && isOpen {
			return nil
		}
		number = count + 1
	case typ == Exited:
		number = max(count, 1)
	case isOpen:
		number = count
	default:
		number = count + 1 // a refusal at the door belongs to the visit it would have opened
	}
	payload := map[string]any{}
	for k, v := range data {
		payload[k] = v
	}
	if typ == Entered && isOpen {
		payload["unclosed_visit"] = fmt.Sprintf("%s#%d", station, count) // restarted without an exit: said, no exit invented
	}
	e := &Event{V: logVersion, At: logStamp(l.Env.now()), TicketID: ticket, Type: typ, Station: station,
		Visit: fmt.Sprintf("%s#%d", station, number), Data: safe(payload, 0).(map[string]any)}
	if locked {
		n := lastSeq + 1
		e.Seq = &n
	}
	if round.value > 0 {
		n := round.value
		e.Round = &n
	}
	if id := l.Env.getenv(ExecutionEnv); executionIDRE.MatchString(id) {
		e.ExecutionID = &id
	}
	return e
}

func visits(records []Event) (entered map[string]int, open map[string]bool, lastSeq int) {
	entered, open = map[string]int{}, map[string]bool{}
	for _, e := range records {
		switch e.Type {
		case Entered:
			entered[e.Station]++
			open[e.Station] = true
		case Exited:
			open[e.Station] = false
		}
		if e.Seq != nil && *e.Seq > lastSeq {
			lastSeq = *e.Seq
		}
	}
	return
}

func logStamp(t time.Time) string {
	t = t.UTC()
	return t.Format("2006-01-02T15:04:05.") + fmt.Sprintf("%03dZ", t.Nanosecond()/int(time.Millisecond))
}

// safe is what may be shown in a browser: plain values, short strings, no absolute paths, nothing deeper than three.
func safe(value any, depth int) any {
	switch x := value.(type) {
	case nil, bool, int, int64:
		return x
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return nil
		}
		return x
	case string:
		if absoluteRE.MatchString(x) || strings.Contains(x, "\n") {
			return nil
		}
		return Cut(x, maxText)
	case *string:
		if x == nil {
			return nil
		}
		return safe(*x, depth)
	case *int:
		if x == nil {
			return nil
		}
		return *x
	case Stage:
		return safe(string(x), depth)
	}
	if depth >= 3 {
		return nil
	}
	switch x := value.(type) {
	case []string:
		out := []any{}
		for i, s := range x {
			if i >= maxItems {
				break
			}
			out = append(out, safe(s, depth+1))
		}
		return out
	case []any:
		out := []any{}
		for i, item := range x {
			if i >= maxItems {
				break
			}
			out = append(out, safe(item, depth+1))
		}
		return out
	case map[string]any:
		out := map[string]any{}
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for i, k := range keys {
			if i >= maxItems {
				break
			}
			if keyRE.MatchString(k) {
				out[k] = safe(x[k], depth+1)
			}
		}
		return out
	}
	return nil
}

// Short is a commit as a short, safe identifier for a record's data, or nil.
func Short(commit string) any {
	if !commitRE.MatchString(commit) {
		return nil
	}
	return Cut(commit, 12)
}

// RuleIDs are the spec and matrix IDs named in a text (a reviewer's rule field): the IDs only, never the prose.
func RuleIDs(text string) []string {
	found := ruleIDRE.FindAllString(text, -1)
	slices.Sort(found)
	return slices.Compact(found)
}

// Closing is the log as an archive keeps it when cleanup removes the ticket's folder: what is on disk, every visit still
// open exited with outcome, then the given events. Nothing is written. nil when the folder is not a ticket's.
func (l *Log) Closing(outcome string, events []ClosingEvent) []byte {
	root, ok := l.cellDir()
	if !ok {
		return nil
	}
	out, _ := os.ReadFile(filepath.Join(root, LogFile))
	records := parseEvents(out)
	_, open, _ := visits(records)
	var pending []ClosingEvent
	for _, station := range LogStations {
		if open[station] {
			pending = append(pending, ClosingEvent{Exited, station, map[string]any{"outcome": outcome, "closed_by": "cleanup"}})
		}
	}
	for _, e := range append(pending, events...) {
		if !slices.Contains(LogTypes, e.Type) || !slices.Contains(LogStations, e.Station) {
			return nil
		}
		event := l.render(records, filepath.Base(root), e.Type, e.Station, e.Data, judgingRound(root, e.Station), true, false)
		line, err := json.Marshal(event, json.Deterministic(true))
		if err != nil {
			return nil
		}
		if len(out) > 0 && out[len(out)-1] != '\n' {
			out = append(out, '\n')
		}
		out = append(append(out, line...), '\n')
		records = append(records, *event)
	}
	return out
}

// ClosingEvent is one record Closing adds.
type ClosingEvent struct {
	Type, Station string
	Data          map[string]any
}
