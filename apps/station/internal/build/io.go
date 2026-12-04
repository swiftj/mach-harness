package build

// Time, output, JSON files and telemetry: the few ways build.py meets the outside world besides running commands
// (proc.go). Tests replace Now, Monotonic, Stdout and Stderr.

import (
	"io"
	"os"
	"time"

	"mach/station/internal/lifecycle"
	"mach/station/internal/pyjson"
)

// Now is the clock: datetime.now(timezone.utc). Tests set it.
var Now = func() time.Time { return time.Now().UTC() }

// Monotonic is time.monotonic(), in seconds, for measuring how long something took. Tests set it.
var Monotonic = func() float64 { return float64(time.Since(processStart)) / float64(time.Second) }

var processStart = time.Now()

// NowISO is build.py's now(): datetime.now(timezone.utc).isoformat(timespec="seconds"), "2026-12-04T10:00:00+00:00".
func NowISO() string { return Now().UTC().Format("2006-01-02T15:04:05") + "+00:00" }

// Stdout and Stderr are sys.stdout and sys.stderr. Every line the station prints goes through them (Print, Answer,
// Warn), so the hidden `lib run` command can capture a whole command's output.
var (
	Stdout io.Writer = os.Stdout
	Stderr io.Writer = os.Stderr
)

// Print is print(text): text and a newline on stdout.
func Print(text string) { _, _ = io.WriteString(Stdout, text+"\n") }

// Warn is print(text, file=sys.stderr).
func Warn(text string) { _, _ = io.WriteString(Stderr, text+"\n") }

// Answer is how a command prints its JSON answer: print(json.dumps(value, indent=2)) when ensureASCII is true, and
// print(json.dumps(value, indent=2, ensure_ascii=False)) when it is false. Copy which of the two the Python line uses.
func Answer(value any, ensureASCII bool) {
	Print(pyjson.DumpsWith(value, pyjson.Options{Indent: 2, EnsureASCII: ensureASCII}))
}

// LoadJSON is load_json(path, default): the file's JSON (read as UTF-8 text), or def when it cannot be read or is not
// JSON (OSError, ValueError).
func LoadJSON(path string, def any) any {
	text, err := pyjson.ReadText(path)
	if err != nil {
		return def
	}
	value, err := pyjson.Loads([]byte(text))
	if err != nil {
		return def
	}
	return value
}

// LoadMap is `load_json(path, {}) or {}` where the caller then treats the value as a dict: the file's object, or a new
// empty one when it is missing, unreadable, not JSON, or falsy. A JSON value that is truthy but not an object (a list, a
// number, a string) makes Python fail with an AttributeError at the first .get() on it, a step or two later and before
// anything is written; here the same AttributeError is raised at once.
func LoadMap(path string) *pyjson.Map {
	value := LoadJSON(path, pyjson.NewMap())
	if !pyjson.Truthy(value) {
		return pyjson.NewMap()
	}
	m := pyjson.Dict(value)
	if m == nil {
		Raise(&pyException{"AttributeError", "'" + pyTypeName(value) + "' object has no attribute 'get'"})
	}
	return m
}

// pyTypeName is type(value).__name__ for a JSON value.
func pyTypeName(value any) string {
	switch value.(type) {
	case nil:
		return "NoneType"
	case bool:
		return "bool"
	case int64:
		return "int"
	case float64:
		return "float"
	case string:
		return "str"
	case []any:
		return "list"
	}
	return "dict"
}

// WriteText is Path.write_text(text, encoding="utf-8"): the file truncated and written in place (not atomically).
func WriteText(path, text string) error {
	return os.WriteFile(path, []byte(text), 0o666)
}

// Telemetry is build.py's telemetry(cell_dir, type, station, data): one record in the cell's lifecycle log, with the
// judging round read from the station's state. Never fails. data is a *pyjson.Map, nil, or a func() any returning one
// (Python's lambda), which is called inside lifecycle's guard.
func Telemetry(cellDir, typ, station string, data any) {
	lifecycle.Record(cellDir, typ, station, data, lifecycle.Auto, false)
}

// TelemetryWith is telemetry(..., judging_round=round, once=once).
func TelemetryWith(cellDir, typ, station string, data any, round any, once bool) {
	lifecycle.Record(cellDir, typ, station, data, round, once)
}
