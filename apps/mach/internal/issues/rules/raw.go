package rules

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"strconv"
	"strings"
)

// Raw is one JSON object as GitHub, a scanner or a telemetry service gave it: untrusted, of no promised shape. Each
// getter answers only when the member is there with the expected JSON type, so a reader never mistakes a number for a
// string or a fraction for a whole number.
type Raw map[string]jsontext.Value

// ParseRaw reads one JSON object; ok is false for anything else.
func ParseRaw(data []byte) (Raw, bool) {
	var r Raw
	if err := json.Unmarshal(bytes.TrimSpace(data), &r); err != nil || r == nil {
		return nil, false
	}
	return r, true
}

// RawLines reads one JSON object per line (what `gh api --jq` prints), skipping lines that are not one.
func RawLines(out string) []Raw {
	var found []Raw
	for _, line := range strings.Split(out, "\n") {
		if r, ok := ParseRaw([]byte(line)); ok {
			found = append(found, r)
		}
	}
	return found
}

// Kind is the JSON kind of a value: '"' string, '0' number, 't'/'f' boolean, 'n' null, '{' object, '[' array; 0 for
// nothing.
func Kind(v jsontext.Value) byte {
	v = bytes.TrimSpace(v)
	if len(v) == 0 {
		return 0
	}
	switch k := v[0]; k {
	case '"', '{', '[', 't', 'f', 'n':
		return k
	default:
		return '0'
	}
}

// Has reports whether the member is there (null included).
func (r Raw) Has(key string) bool { _, ok := r[key]; return ok }

// Str is a string member.
func (r Raw) Str(key string) (string, bool) { return String(r[key]) }

// S is a string member, or "".
func (r Raw) S(key string) string { s, _ := r.Str(key); return s }

// Int is a member that is a whole number as JSON writes one (no fraction, no exponent): what Python's
// `type(x) is int` accepts from json.loads.
func (r Raw) Int(key string) (int64, bool) { return Int(r[key]) }

// Bool is a boolean member.
func (r Raw) Bool(key string) (bool, bool) {
	switch Kind(r[key]) {
	case 't':
		return true, true
	case 'f':
		return false, true
	}
	return false, false
}

// Obj is an object member; nil when it is missing or not an object.
func (r Raw) Obj(key string) Raw { return Object(r[key]) }

// Arr is an array member; nil when it is missing or not an array.
func (r Raw) Arr(key string) []jsontext.Value { return Array(r[key]) }

// String reads a JSON string.
func String(v jsontext.Value) (string, bool) {
	if Kind(v) != '"' {
		return "", false
	}
	var s string
	if json.Unmarshal(v, &s) != nil {
		return "", false
	}
	return s, true
}

// Int reads a JSON whole number.
func Int(v jsontext.Value) (int64, bool) {
	v = bytes.TrimSpace(v)
	if Kind(v) != '0' || bytes.ContainsAny(v, ".eE") {
		return 0, false
	}
	n, err := strconv.ParseInt(string(v), 10, 64)
	return n, err == nil
}

// Number reads any JSON number.
func Number(v jsontext.Value) (float64, bool) {
	if Kind(v) != '0' {
		return 0, false
	}
	f, err := strconv.ParseFloat(string(bytes.TrimSpace(v)), 64)
	return f, err == nil
}

// Object reads a JSON object; nil for anything else.
func Object(v jsontext.Value) Raw {
	if Kind(v) != '{' {
		return nil
	}
	r, _ := ParseRaw(v)
	return r
}

// Array reads a JSON array; nil for anything else.
func Array(v jsontext.Value) []jsontext.Value {
	if Kind(v) != '[' {
		return nil
	}
	var a []jsontext.Value
	if json.Unmarshal(v, &a) != nil {
		return nil
	}
	return a
}
