// Package pyjson reads and writes JSON exactly as Python's json module does, so a file or an answer
// written by this program is byte for byte what build.py writes: objects keep the order their keys
// were set in (Python dicts), whole numbers stay whole (int, never 1.0), floats are printed as
// Python's repr prints them, and the separators, indent and escaping are json.dumps's.
//
// Values: nil, bool, int64, float64, string, []any, *Map. Loads gives exactly these.
package pyjson

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Map is a Python dict: string keys, in the order they were first set.
type Map struct {
	keys []string
	vals map[string]any
}

func NewMap() *Map { return &Map{vals: map[string]any{}} }

// M builds a Map from key, value pairs in order: M("a", 1, "b", "x").
func M(pairs ...any) *Map {
	m := NewMap()
	for i := 0; i+1 < len(pairs); i += 2 {
		m.Set(pairs[i].(string), pairs[i+1])
	}
	return m
}

func (m *Map) Set(key string, value any) *Map {
	if _, ok := m.vals[key]; !ok {
		m.keys = append(m.keys, key)
	}
	m.vals[key] = norm(value)
	return m
}

// Get returns the value, or nil when the key is absent (dict.get).
func (m *Map) Get(key string) any {
	if m == nil {
		return nil
	}
	return m.vals[key]
}

func (m *Map) Has(key string) bool {
	if m == nil {
		return false
	}
	_, ok := m.vals[key]
	return ok
}

// Pop removes the key and returns its value (nil when absent). The order of the others is kept.
func (m *Map) Pop(key string) any {
	v, ok := m.vals[key]
	if !ok {
		return nil
	}
	delete(m.vals, key)
	for i, k := range m.keys {
		if k == key {
			m.keys = append(m.keys[:i], m.keys[i+1:]...)
			break
		}
	}
	return v
}

// SetDefault is dict.setdefault: the value already there, or `value` after setting it.
func (m *Map) SetDefault(key string, value any) any {
	if v, ok := m.vals[key]; ok {
		return v
	}
	m.Set(key, value)
	return m.vals[key]
}

// Update is dict.update: other's pairs in its order, new keys appended.
func (m *Map) Update(other *Map) *Map {
	if other != nil {
		for _, k := range other.keys {
			m.Set(k, other.vals[k])
		}
	}
	return m
}

func (m *Map) Keys() []string {
	if m == nil {
		return nil
	}
	return append([]string(nil), m.keys...)
}

func (m *Map) Len() int {
	if m == nil {
		return 0
	}
	return len(m.keys)
}

// Copy is a shallow copy (dict(m)); DeepCopy copies nested maps and lists too (copy.deepcopy).
func (m *Map) Copy() *Map {
	out := NewMap()
	if m != nil {
		for _, k := range m.keys {
			out.Set(k, m.vals[k])
		}
	}
	return out
}

func DeepCopy(v any) any {
	switch x := v.(type) {
	case *Map:
		if x == nil {
			return (*Map)(nil)
		}
		out := NewMap()
		for _, k := range x.keys {
			out.Set(k, DeepCopy(x.vals[k]))
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = DeepCopy(e)
		}
		return out
	}
	return v
}

// norm brings Go's other number and collection types to the ones this package writes.
func norm(v any) any {
	switch x := v.(type) {
	case int:
		return int64(x)
	case int32:
		return int64(x)
	case float32:
		return float64(x)
	case []string:
		out := make([]any, len(x))
		for i, s := range x {
			out[i] = s
		}
		return out
	case []*Map:
		out := make([]any, len(x))
		for i, s := range x {
			out[i] = s
		}
		return out
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		m := NewMap()
		for _, k := range keys {
			m.Set(k, x[k])
		}
		return m
	}
	return v
}

// ---- typed reads, each as the Python code tests a value ----

// Dict is `v if isinstance(v, dict) else None`.
func Dict(v any) *Map {
	m, _ := v.(*Map)
	return m
}

// List is `v if isinstance(v, list) else None`.
func List(v any) []any {
	l, _ := v.([]any)
	return l
}

// Str is `v if isinstance(v, str) else ""`, with whether it was a string.
func Str(v any) (string, bool) {
	s, ok := v.(string)
	return s, ok
}

// Int is `v if type(v) is int else 0` (a bool is not an int here), with whether it was one.
func Int(v any) (int64, bool) {
	i, ok := v.(int64)
	return i, ok
}

// Number is `v if isinstance(v, (int, float)) and not isinstance(v, bool)`, as a float.
func Number(v any) (float64, bool) {
	switch x := v.(type) {
	case int64:
		return float64(x), true
	case float64:
		return x, true
	}
	return 0, false
}

// Truthy is Python's bool(v).
func Truthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case int64:
		return x != 0
	case float64:
		return x != 0
	case string:
		return x != ""
	case []any:
		return len(x) > 0
	case *Map:
		return x.Len() > 0
	}
	return true
}

// ---- reading ----

// Loads is json.loads. A number written without a fraction or exponent is an int64; any other is a float64.
func Loads(data []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	v, err := readValue(dec)
	if err != nil {
		return nil, &JSONDecodeError{Msg: err.Error()}
	}
	if strings.Trim(string(data[dec.InputOffset():]), " \t\n\r") != "" {
		return nil, &JSONDecodeError{Msg: "Extra data"}
	}
	return v, nil
}

func readValue(dec *json.Decoder) (any, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch t := tok.(type) {
	case json.Delim:
		if t == '{' {
			m := NewMap()
			for dec.More() {
				kt, err := dec.Token()
				if err != nil {
					return nil, err
				}
				val, err := readValue(dec)
				if err != nil {
					return nil, err
				}
				m.Set(kt.(string), val)
			}
			_, err := dec.Token()
			return m, err
		}
		list := []any{}
		for dec.More() {
			val, err := readValue(dec)
			if err != nil {
				return nil, err
			}
			list = append(list, val)
		}
		_, err := dec.Token()
		return list, err
	case json.Number:
		s := t.String()
		if !strings.ContainsAny(s, ".eE") {
			if i, err := strconv.ParseInt(s, 10, 64); err == nil {
				return i, nil
			}
		}
		f, err := strconv.ParseFloat(s, 64)
		if err != nil && math.IsInf(f, 0) {
			return f, nil // Python reads a number too large for a float (1e400) as inf
		}
		return f, err
	}
	return tok, nil // string, bool, nil
}

// ---- writing ----

// Options are json.dumps's: Indent < 0 writes one line with ", " and ": "; Indent >= 0 writes
// one item per line with "," and ": ". EnsureASCII escapes everything above 0x7f as \uXXXX.
type Options struct {
	Indent      int
	EnsureASCII bool
	SortKeys    bool
	// Compact is separators=(",", ":") on one line (Indent < 0): no space after either.
	Compact bool
}

// Dumps is json.dumps(v) with the defaults (one line, ASCII only).
func Dumps(v any) string { return DumpsWith(v, Options{Indent: -1, EnsureASCII: true}) }

// Pretty is json.dumps(v, indent=2, ensure_ascii=False), what the stations print and write.
func Pretty(v any) string { return DumpsWith(v, Options{Indent: 2}) }

func DumpsWith(v any, o Options) string {
	var b strings.Builder
	write(&b, norm(v), o, 0)
	return b.String()
}

func write(b *strings.Builder, v any, o Options, depth int) {
	switch x := v.(type) {
	case nil:
		b.WriteString("null")
	case bool:
		if x {
			b.WriteString("true")
		} else {
			b.WriteString("false")
		}
	case int64:
		b.WriteString(strconv.FormatInt(x, 10))
	case float64:
		b.WriteString(Float(x))
	case string:
		writeString(b, x, o.EnsureASCII)
	case []any:
		if len(x) == 0 {
			b.WriteString("[]")
			return
		}
		b.WriteByte('[')
		for i, e := range x {
			sep(b, o, depth+1, i)
			write(b, norm(e), o, depth+1)
		}
		end(b, o, depth)
		b.WriteByte(']')
	case *Map:
		if x.Len() == 0 {
			b.WriteString("{}")
			return
		}
		keys := x.Keys()
		if o.SortKeys {
			sort.Strings(keys)
		}
		b.WriteByte('{')
		for i, k := range keys {
			sep(b, o, depth+1, i)
			writeString(b, k, o.EnsureASCII)
			if o.Compact {
				b.WriteByte(':')
			} else {
				b.WriteString(": ")
			}
			write(b, norm(x.vals[k]), o, depth+1)
		}
		end(b, o, depth)
		b.WriteByte('}')
	default:
		n := norm(x)
		if _, same := n.(interface{}); same && fmt.Sprintf("%T", n) == fmt.Sprintf("%T", x) {
			panic(fmt.Sprintf("pyjson: cannot write a %T", x))
		}
		write(b, n, o, depth)
	}
}

func sep(b *strings.Builder, o Options, depth, i int) {
	if o.Indent < 0 {
		if i > 0 && o.Compact {
			b.WriteByte(',')
		} else if i > 0 {
			b.WriteString(", ")
		}
		return
	}
	if i > 0 {
		b.WriteByte(',')
	}
	b.WriteByte('\n')
	b.WriteString(strings.Repeat(" ", o.Indent*depth))
}

func end(b *strings.Builder, o Options, depth int) {
	if o.Indent >= 0 {
		b.WriteByte('\n')
		b.WriteString(strings.Repeat(" ", o.Indent*depth))
	}
}

// Float is Python's repr of a float: the shortest digits that read back the same, always with a
// fraction or an exponent ("1.0", "0.1", "1e+16", "1.5e-07"), and NaN / Infinity as json.dumps writes them.
func Float(f float64) string {
	switch {
	case math.IsNaN(f):
		return "NaN"
	case math.IsInf(f, 1):
		return "Infinity"
	case math.IsInf(f, -1):
		return "-Infinity"
	}
	a := math.Abs(f)
	if a != 0 && (a < 1e-4 || a >= 1e16) {
		s := strconv.FormatFloat(f, 'e', -1, 64) // 1e+16, 1.5e-07: Python pads the exponent to two digits, as Go does
		return s
	}
	s := strconv.FormatFloat(f, 'f', -1, 64)
	if !strings.Contains(s, ".") {
		s += ".0"
	}
	return s
}

const hex = "0123456789abcdef"

func writeString(b *strings.Builder, s string, ascii bool) {
	b.WriteByte('"')
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == '"':
			b.WriteString(`\"`)
		case r == '\\':
			b.WriteString(`\\`)
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\r':
			b.WriteString(`\r`)
		case r == '\t':
			b.WriteString(`\t`)
		case r == '\b':
			b.WriteString(`\b`)
		case r == '\f':
			b.WriteString(`\f`)
		case r < 0x20:
			b.WriteString(`\u00`)
			b.WriteByte(hex[r>>4])
			b.WriteByte(hex[r&0xf])
		case r == utf8.RuneError && size == 1:
			// A byte that is not UTF-8 (Python holds it as a lone surrogate \udcXX after errors="surrogateescape";
			// with errors="replace", which the stations use, it is U+FFFD).
			writeRune(b, 0xFFFD, ascii)
		case r > 0x7e && ascii || r == 0x7f && ascii:
			writeRune(b, r, true)
		default:
			b.WriteString(s[i : i+size])
		}
		i += size
	}
	b.WriteByte('"')
}

func writeRune(b *strings.Builder, r rune, ascii bool) {
	if !ascii {
		b.WriteRune(r)
		return
	}
	if r >= 0x10000 {
		r -= 0x10000
		u(b, 0xD800+(r>>10))
		u(b, 0xDC00+(r&0x3ff))
		return
	}
	u(b, r)
}

func u(b *strings.Builder, r rune) {
	b.WriteString(`\u`)
	b.WriteByte(hex[(r>>12)&0xf])
	b.WriteByte(hex[(r>>8)&0xf])
	b.WriteByte(hex[(r>>4)&0xf])
	b.WriteByte(hex[r&0xf])
}
