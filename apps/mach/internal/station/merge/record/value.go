package record

import (
	"encoding/json/v2"
	"math"
	"os"
	"sort"
	"strconv"
)

// V is a value read from another station's record (verify's summary.json, review's votes and decisions, the build
// report, spec.json). The change record only quotes these records, and 0.38.1 checked the type of every field it
// quoted, so an odd value read as "(not recorded)" instead of failing a merge. A typed struct would refuse the whole
// file at the first odd field; V lets each field be checked where it is quoted, as before. It is never written.
type V struct{ x any }

// Of wraps a decoded value.
func Of(x any) V { return V{x} }

// Load is the JSON file at path, or a missing value when it cannot be read.
func Load(path string) V {
	data, err := os.ReadFile(path)
	if err != nil {
		return V{}
	}
	return Parse(data)
}

// Parse is JSON text as a value; a missing value when it is not JSON.
func Parse(data []byte) V {
	var x any
	if json.Unmarshal(data, &x) != nil {
		return V{}
	}
	return V{x}
}

// Get is a member of an object; missing for anything else.
func (v V) Get(key string) V {
	if m, ok := v.x.(map[string]any); ok {
		return V{m[key]}
	}
	return V{}
}

// Obj reports whether v is an object.
func (v V) Obj() bool { _, ok := v.x.(map[string]any); return ok }

// Len is the number of members or items.
func (v V) Len() int {
	switch x := v.x.(type) {
	case map[string]any:
		return len(x)
	case []any:
		return len(x)
	}
	return 0
}

// Keys is an object's keys, sorted.
func (v V) Keys() []string {
	m, _ := v.x.(map[string]any)
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// List is a list's items; none for anything else.
func (v V) List() []V {
	items, _ := v.x.([]any)
	out := make([]V, len(items))
	for i, x := range items {
		out[i] = V{x}
	}
	return out
}

// Objects is the items of a list that are objects.
func (v V) Objects() []V {
	var out []V
	for _, item := range v.List() {
		if item.Obj() {
			out = append(out, item)
		}
	}
	return out
}

// Strings is the items of a list that are strings.
func (v V) Strings() []string {
	var out []string
	for _, item := range v.List() {
		if s, ok := item.Str(); ok {
			out = append(out, s)
		}
	}
	return out
}

// Str is v when it is a string.
func (v V) Str() (string, bool) { s, ok := v.x.(string); return s, ok }

// S is v when it is a string, else "".
func (v V) S() string { s, _ := v.x.(string); return s }

// Int is v when it is a whole number (never a boolean).
func (v V) Int() (int, bool) {
	f, ok := v.x.(float64)
	if !ok || f != math.Trunc(f) || math.Abs(f) > 1<<53 {
		return 0, false
	}
	return int(f), true
}

// Bool is v when it is true or false.
func (v V) Bool() (bool, bool) { b, ok := v.x.(bool); return b, ok }

// True reports whether v is exactly true.
func (v V) True() bool { b, ok := v.x.(bool); return ok && b }

// False reports whether v is exactly false.
func (v V) False() bool { b, ok := v.x.(bool); return ok && !b }

// Null reports whether v is missing or null.
func (v V) Null() bool { return v.x == nil }

// Truthy is v as a condition: not missing, null, false, zero, "" or empty.
func (v V) Truthy() bool {
	switch x := v.x.(type) {
	case nil:
		return false
	case bool:
		return x
	case float64:
		return x != 0
	case string:
		return x != ""
	case []any:
		return len(x) > 0
	case map[string]any:
		return len(x) > 0
	}
	return true
}

// Any is the decoded value itself.
func (v V) Any() any { return v.x }

// Text is v as words: a string as it is, a whole number without a fraction, true and false, an object or list as JSON.
func (v V) Text() string {
	switch x := v.x.(type) {
	case nil:
		return ""
	case string:
		return x
	case bool:
		if x {
			return "True"
		}
		return "False"
	case float64:
		if n, ok := v.Int(); ok {
			return strconv.Itoa(n)
		}
		return strconv.FormatFloat(x, 'g', -1, 64)
	}
	data, _ := json.Marshal(v.x, json.Deterministic(true))
	return string(data)
}
