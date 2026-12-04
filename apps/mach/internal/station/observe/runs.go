package observe

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"mach/internal/store"
)

// Where the station's inputs and records are, inside .factory.
func runsPath(project string) string {
	return filepath.Join(store.In(project).Factory(), "archive", "runs.jsonl")
}
func folder(project string) string       { return filepath.Join(store.In(project).Factory(), "observations") }
func metricsPath(project string) string  { return filepath.Join(folder(project), "metrics.json") }
func lastPassPath(project string) string { return filepath.Join(folder(project), "last-pass.json") }
func auditPath(project string) string {
	return filepath.Join(store.In(project).Factory(), "audit-report.json")
}

// Run is one finished ticket's line of runs.jsonl. The cleanup station writes it, and the line is kept as it was
// written: a field of an odd shape (a hand-edited line, an older version's) is read as missing, never as an error, so
// one bad line cannot hide the rest. Line is the exact text, which the metrics' digest is taken over.
type Run struct {
	Line     string
	TicketID string
	fields   map[string]jsontext.Value
}

// readRuns is every finished ticket on record, in file order, and how many non-empty lines were skipped as not a
// finished ticket (not JSON, not an object, no ticket_id).
func readRuns(project string) (runs []Run, skipped int) {
	data, err := os.ReadFile(runsPath(project))
	if err != nil {
		return nil, 0
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var fields map[string]jsontext.Value
		if json.Unmarshal([]byte(line), &fields) != nil {
			skipped++
			continue
		}
		id := strings.TrimSpace(str(fields["ticket_id"]))
		if id == "" {
			skipped++
			continue
		}
		runs = append(runs, Run{Line: line, TicketID: id, fields: fields})
	}
	return runs, skipped
}

// recent is the most recent depth runs by closed_at, oldest first; ties keep file order and a run with no readable
// closing time sorts as the oldest.
func recent(runs []Run, depth int) []Run {
	if depth <= 0 {
		return nil
	}
	ordered := append([]Run(nil), runs...)
	sort.SliceStable(ordered, func(i, j int) bool { return ordered[i].closed().Before(ordered[j].closed()) })
	if len(ordered) > depth {
		ordered = ordered[len(ordered)-depth:]
	}
	return ordered
}

// digest identifies exactly the lines that were analysed, so a report cannot be filed against other data.
func digest(runs []Run) string {
	lines := make([]string, len(runs))
	for i, r := range runs {
		lines[i] = r.Line
	}
	sum := sha256.Sum256([]byte(strings.Join(lines, "\n")))
	return hex.EncodeToString(sum[:])
}

func (r Run) closed() time.Time {
	t, ok := store.Time(strings.TrimSpace(str(r.fields["closed_at"])))
	if !ok {
		return time.Time{}
	}
	return t
}

func (r Run) text(name string) string     { return words(str(r.fields[name])) }
func (r Run) is(name string) bool         { return isTrue(r.fields[name]) }
func (r Run) outcome() string             { return str(r.fields["outcome"]) }
func (r Run) merged() bool                { return r.outcome() == "merged" }
func (r Run) number(name string) *float64 { return num(r.fields[name]) }
func (r Run) items(name string) []jsontext.Value {
	return list(r.fields[name])
}

// count is a number field, 0 when it is missing or not a number.
func (r Run) count(name string) float64 {
	if n := r.number(name); n != nil {
		return *n
	}
	return 0
}

// The lenient reads of one JSON value: a value of another shape is "not there".

func str(v jsontext.Value) string {
	var s string
	if v.Kind() != '"' || json.Unmarshal(v, &s) != nil {
		return ""
	}
	return s
}

func num(v jsontext.Value) *float64 {
	var f float64
	if v.Kind() != '0' || json.Unmarshal(v, &f) != nil {
		return nil
	}
	return &f
}

func isTrue(v jsontext.Value) bool { return v.Kind() == 't' }

func list(v jsontext.Value) []jsontext.Value {
	var items []jsontext.Value
	if v.Kind() != '[' || json.Unmarshal(v, &items) != nil {
		return nil
	}
	return items
}

func object(v jsontext.Value) map[string]jsontext.Value {
	var m map[string]jsontext.Value
	if v.Kind() != '{' || json.Unmarshal(v, &m) != nil {
		return nil
	}
	return m
}

// words is a string with its runs of white space made one space.
func words(s string) string { return strings.Join(strings.Fields(s), " ") }

// short cuts text to limit characters, ending with "..." when cut.
func short(s string, limit int) string {
	r := []rune(s)
	if len(r) <= limit {
		return s
	}
	return strings.TrimRight(string(r[:limit-3]), " \t\n") + "..."
}

// nonEmptyLines counts the lines of runs.jsonl that hold anything: the count last-pass.json's runs_total is taken from.
func nonEmptyLines(project string) int {
	data, err := os.ReadFile(runsPath(project))
	if err != nil {
		return 0
	}
	n := 0
	for _, line := range bytes.Split(data, []byte("\n")) {
		if len(bytes.TrimSpace(line)) > 0 {
			n++
		}
	}
	return n
}
