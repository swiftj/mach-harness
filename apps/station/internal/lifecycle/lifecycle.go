// Package lifecycle is the intent station's lifecycle.py (skills/intent/scripts/lifecycle.py), the part the build station
// reaches: Record, which appends one record to a cell's lifecycle.jsonl, and Short. The line written, its key order, the
// advisory lock (flock on the log itself, given up after LockWait), the sequence numbers and the torn-line rule are
// lifecycle.py's, so this program, the Python stations and the Factory Floor's observer can share one log at the same moment.
package lifecycle

import (
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"

	"mach/station/internal/pyjson"
)

const (
	Version  = 1
	File     = "lifecycle.jsonl"
	Env      = "MACH_EXECUTION_ID" // set by the Factory's executor for supervisor-run work; absent when a person drives
	LockWait = 200 * time.Millisecond
	MaxText  = 120
	MaxItems = 50
	// Auto is record()'s default judging_round: read it from build.json for the judged stations.
	Auto = "auto"
)

var (
	Stations = []string{"groom", "plan", "audit", "build", "verify", "review", "human-approval", "merge", "cleanup"}
	Types    = []string{"station.entered", "station.exited", "gate.evaluated", "build.task_completed", "verify.check_recorded",
		"review.round_started", "review.verdict_submitted", "review.decided", "human.approval_recorded",
		"merge.completed", "cleanup.completed", "review.exception_recorded", "review.scan_recorded",
		"ticket.parked", "ticket.unparked"}
	Judged = []string{"build", "verify", "review", "human-approval"}

	ticketIDRE    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]*(?:\.[A-Za-z0-9_-]+)*$`)
	executionIDRE = regexp.MustCompile(`^x[0-9a-f]{12}$`)
	keyRE         = regexp.MustCompile(`^[a-z][a-z0-9_]{0,39}$`)
	absoluteRE    = regexp.MustCompile(`^(?:/|\\|~|[A-Za-z]:[\\/])`)
	commitRE      = regexp.MustCompile(`^[0-9a-f]{7,64}$`)
)

// Now is datetime.now(timezone.utc); tests replace it.
var Now = func() time.Time { return time.Now().UTC() }

// Stderr is where the one warning per process goes.
var Stderr io.Writer = os.Stderr

var (
	warnOnce sync.Mutex
	warned   bool
)

// pyError is an exception lifecycle.py would raise, by its Python class name.
type pyError struct{ name, text string }

func (e *pyError) Error() string { return e.name + ": " + e.text }

// PyNamed is what a panic inside a data function may carry to name its Python exception in the warning ("KeyError").
type PyNamed interface{ PyName() string }

func warn(err error) {
	warnOnce.Lock()
	defer warnOnce.Unlock()
	if warned {
		return
	}
	warned = true
	fmt.Fprintf(Stderr, "mach lifecycle: not recorded (%s)\n", pyName(err))
}

// pyName is type(exc).__name__ of the OSError subclass Python raises for an errno, or of the exception raised.
func pyName(err error) string {
	var pe *pyError
	if errors.As(err, &pe) {
		return pe.name
	}
	var named PyNamed
	if errors.As(err, &named) {
		return named.PyName()
	}
	var errno syscall.Errno
	if errors.As(err, &errno) {
		switch errno {
		case syscall.ENOENT:
			return "FileNotFoundError"
		case syscall.EACCES, syscall.EPERM:
			return "PermissionError"
		case syscall.EISDIR:
			return "IsADirectoryError"
		case syscall.ENOTDIR:
			return "NotADirectoryError"
		case syscall.EEXIST:
			return "FileExistsError"
		case syscall.EINTR:
			return "InterruptedError"
		case syscall.EAGAIN:
			return "BlockingIOError"
		case syscall.EPIPE:
			return "BrokenPipeError"
		}
		return "OSError"
	}
	return "Exception"
}

// dollar is Python's re.match on a pattern ending in `$`: `$` also matches before one final newline.
func dollar(re *regexp.Regexp, s string) bool {
	return re.MatchString(s) || strings.HasSuffix(s, "\n") && re.MatchString(s[:len(s)-1])
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func now() string {
	moment := Now().UTC()
	return moment.Format("2006-01-02T15:04:05.") + fmt.Sprintf("%03dZ", moment.Nanosecond()/1000/1000)
}

// Short is lifecycle.short: a commit as a short, safe identifier (its first 12 characters), or nil.
func Short(commit any) any {
	s, ok := commit.(string)
	if !ok || !dollar(commitRE, s) {
		return nil
	}
	if r := []rune(s); len(r) > 12 {
		return string(r[:12])
	}
	return s
}

// safe is lifecycle.safe: what may be shown in a browser: plain values, short strings, no absolute paths.
func safe(value any, depth int) any {
	switch x := value.(type) {
	case nil, bool, int64:
		return x
	case int:
		return int64(x)
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return nil
		}
		return x
	case string:
		if absoluteRE.MatchString(x) || strings.Contains(x, "\n") {
			return nil
		}
		if r := []rune(x); len(r) > MaxText {
			return string(r[:MaxText])
		}
		return x
	}
	if depth >= 3 {
		return nil
	}
	switch x := value.(type) {
	case []string:
		items := make([]any, len(x))
		for i, s := range x {
			items[i] = s
		}
		return safe(items, depth)
	case []any:
		out := []any{}
		for i, item := range x {
			if i >= MaxItems {
				break
			}
			out = append(out, safe(item, depth+1))
		}
		return out
	case *pyjson.Map:
		out := pyjson.NewMap()
		for i, key := range x.Keys() {
			if i >= MaxItems {
				break
			}
			if dollar(keyRE, key) {
				out.Set(key, safe(x.Get(key), depth+1))
			}
		}
		return out
	}
	return nil
}

// parse is lifecycle.parse: every whole record in file order; a torn or malformed line is skipped.
func parse(raw []byte) []*pyjson.Map {
	var records []*pyjson.Map
	for _, line := range strings.Split(string(raw), "\n") {
		if strings.Trim(line, " \t\n\r\v\f") == "" || !utf8.ValidString(line) {
			continue
		}
		v, err := pyjson.Loads([]byte(line))
		item := pyjson.Dict(v)
		if err != nil || item == nil {
			continue
		}
		version := false
		switch x := item.Get("v").(type) {
		case int64:
			version = x == Version
		case float64:
			version = x == Version
		case bool:
			version = x // True == 1
		}
		if _, isStr := item.Get("type").(string); version && isStr {
			records = append(records, item)
		}
	}
	return records
}

func visits(records []*pyjson.Map) (entered map[string]int, open map[string]bool, lastSeq int64, err error) {
	entered, open = map[string]int{}, map[string]bool{}
	for _, item := range records {
		station := item.Get("station")
		typ := item.Get("type")
		if typ == "station.entered" || typ == "station.exited" {
			switch station.(type) {
			case []any, *pyjson.Map:
				return nil, nil, 0, &pyError{"TypeError", "unhashable type"}
			}
		}
		name, isStr := station.(string)
		if typ == "station.entered" {
			if isStr {
				entered[name]++
				open[name] = true
			}
		} else if typ == "station.exited" && isStr {
			open[name] = false
		}
		if seq, ok := item.Get("seq").(int64); ok && seq > lastSeq {
			lastSeq = seq
		}
	}
	return
}

// roundOf is lifecycle._judging_round: round 1 until the first revision, from build.json's loop; nil off the judged stations.
func roundOf(cellDir, station string) any {
	if !contains(Judged, station) {
		return nil
	}
	var loop any = int64(0)
	if raw, err := os.ReadFile(filepath.Join(cellDir, "build.json")); err == nil && utf8.Valid(raw) {
		if v, err := pyjson.Loads(raw); err == nil {
			if m := pyjson.Dict(v); m != nil {
				loop = m.Get("loop")
			}
		}
	}
	if n, ok := loop.(int64); ok && n >= 0 {
		return n + 1
	}
	return int64(1)
}

// cell is lifecycle._cell: the cell folder if it is a real, existing cell (telemetry never creates one), else "".
func cell(cellDir string) string {
	var parts []string
	for _, part := range strings.Split(cellDir, "/") {
		if part == ".." {
			return ""
		}
		if part != "" && part != "." {
			parts = append(parts, part)
		}
	}
	name, parent := "", ""
	if len(parts) > 0 {
		name = parts[len(parts)-1]
	}
	if len(parts) > 1 {
		parent = parts[len(parts)-2]
	}
	if !dollar(ticketIDRE, name) || parent != "worktrees" {
		return ""
	}
	root := filepath.Clean(cellDir)
	if info, err := os.Lstat(root); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return ""
	}
	if info, err := os.Stat(filepath.Join(root, "cell.json")); err != nil || !info.Mode().IsRegular() {
		return ""
	}
	return root
}

func roundValue(v any) any {
	switch x := v.(type) {
	case int:
		if x > 0 {
			return int64(x)
		}
	case int64:
		if x > 0 {
			return x
		}
	}
	return nil
}

func callData(data any) (payload any, err error) {
	defer func() {
		if r := recover(); r != nil {
			if named, ok := r.(PyNamed); ok {
				err = &pyError{named.PyName(), fmt.Sprint(r)}
			} else {
				err = &pyError{"Exception", fmt.Sprint(r)}
			}
		}
	}()
	switch f := data.(type) {
	case func() any:
		return f(), nil
	case func() *pyjson.Map:
		return f(), nil
	}
	return data, nil
}

func render(records []*pyjson.Map, ticketID, typ, station string, data any, round any, locked, once bool) (*pyjson.Map, error) {
	if !contains(Types, typ) || !contains(Stations, station) {
		return nil, &pyError{"ValueError", fmt.Sprintf("unknown lifecycle record %s for %s", typ, station)}
	}
	entered, open, lastSeq, err := visits(records)
	if err != nil {
		return nil, err
	}
	count, isOpen := entered[station], open[station]
	var number int
	switch {
	case typ == "station.entered":
		if once && isOpen {
			return nil, nil
		}
		number = count + 1
	case typ == "station.exited":
		number = max(count, 1)
	case isOpen:
		number = count
	default:
		number = count + 1 // a refusal at the door belongs to the visit it would have opened
	}
	execution := os.Getenv(Env)
	payload, err := callData(data)
	if err != nil {
		return nil, err
	}
	dict, isDict := payload.(*pyjson.Map)
	if isDict && dict == nil {
		isDict = false
	}
	if typ == "station.entered" && isOpen && isDict {
		dict = dict.Copy().Set("unclosed_visit", fmt.Sprintf("%s#%d", station, count)) // restarted without an exit: say so
	}
	if !isDict {
		dict = pyjson.NewMap()
	}
	var seq, exec any
	if locked {
		seq = lastSeq + 1
	}
	if dollar(executionIDRE, execution) {
		exec = execution
	}
	return pyjson.M("v", Version, "seq", seq, "at", now(), "ticket_id", ticketID, "type", typ, "station", station,
		"visit", fmt.Sprintf("%s#%d", station, number), "round", roundValue(round), "execution_id", exec, "data", safe(dict, 0)), nil
}

func line(item *pyjson.Map, existing []byte) []byte {
	body := pyjson.DumpsWith(item, pyjson.Options{Indent: -1, Compact: true}) + "\n"
	if len(existing) > 0 && existing[len(existing)-1] != '\n' {
		return []byte("\n" + body)
	}
	return []byte(body)
}

func lock(fd int) bool {
	deadline := time.Now().Add(LockWait)
	for {
		if syscall.Flock(fd, syscall.LOCK_EX|syscall.LOCK_NB) == nil {
			return true
		}
		if !time.Now().Before(deadline) {
			return false
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func existing(path string) ([]byte, error) {
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if err == syscall.ENOENT {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer syscall.Close(fd)
	var out []byte
	block := make([]byte, 1<<16)
	for {
		n, err := syscall.Read(fd, block)
		if err == syscall.EINTR {
			continue
		}
		if err != nil {
			return nil, err
		}
		if n == 0 {
			return out, nil
		}
		out = append(out, block[:n]...)
	}
}

// writeAll is one write call for one whole line (os.write, retried only on EINTR as Python does).
var writeAll = func(fd int, data []byte) error {
	for {
		_, err := syscall.Write(fd, data)
		if err != syscall.EINTR {
			return err
		}
	}
}

// Record is lifecycle.record(cell_dir, type_, station, data, judging_round=..., once=...): append one lifecycle record to the
// cell's log. Never fails and never creates a cell; a failure is said once per process on Stderr.
//
// data is nil, a *pyjson.Map, or a function returning one (func() any or func() *pyjson.Map), called inside the guard: a
// panic in it is a failure to record, never the station's. judgingRound is Auto (read from build.json for the judged
// stations) or the record's round (a whole number above 0; anything else is null). once: for station.entered, write nothing
// when that station's latest visit is still open.
func Record(cellDir, typ, station string, data any, judgingRound any, once bool) {
	if err := record(cellDir, typ, station, data, judgingRound, once); err != nil {
		warn(err)
	}
}

func record(cellDir, typ, station string, data any, judgingRound any, once bool) error {
	root := cell(cellDir)
	if root == "" {
		return nil
	}
	path := filepath.Join(root, File)
	fd, err := syscall.Open(path, syscall.O_WRONLY|syscall.O_APPEND|syscall.O_CREAT|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0o644)
	if err != nil {
		return err
	}
	defer syscall.Close(fd) // closing releases the lock
	locked := lock(fd)
	before, err := existing(path)
	if err != nil {
		return err
	}
	round := judgingRound
	if s, ok := judgingRound.(string); ok && s == Auto {
		round = roundOf(root, station)
	}
	item, err := render(parse(before), filepath.Base(root), typ, station, data, round, locked, once)
	if err != nil || item == nil {
		return err
	}
	if err := writeAll(fd, line(item, before)); err != nil {
		return err
	}
	return syscall.Fsync(fd)
}
