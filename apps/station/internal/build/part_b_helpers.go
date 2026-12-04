package build

// Small Python idioms PART B's code uses many times, each as the Python expression it stands for.

import (
	"math"
	"strconv"
	"strings"
	"unicode"

	"mach/station/internal/pyjson"
)

// bStrOr is `str(v or "")`: "" for a falsy value, else str(v).
func bStrOr(v any) string {
	if !pyjson.Truthy(v) {
		return ""
	}
	return pyjson.PyStr(v)
}

// bFirstTruthy is `a or b or ...`: the first truthy value, else the last.
func bFirstTruthy(values ...any) any {
	for _, v := range values {
		if pyjson.Truthy(v) {
			return v
		}
	}
	if len(values) == 0 {
		return nil
	}
	return values[len(values)-1]
}

// bNoneIfEmpty is a string that is None when empty, as a JSON value.
func bNoneIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// bStrOrNil is an Optional[str] parameter ("" is None) as a JSON value.
func bStrOrNil(p *string) any {
	if p == nil {
		return nil
	}
	return *p
}

// bInt is int(v) for a value read from JSON: an int as it is, a float truncated, a bool 0 or 1, a string parsed; anything
// else is the TypeError or ValueError Python raises.
func bInt(v any) int64 {
	switch x := v.(type) {
	case int64:
		return x
	case bool:
		if x {
			return 1
		}
		return 0
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			Raise(&ValueError{Msg: "cannot convert float " + pyjson.PyRepr(x) + " to integer"})
		}
		return int64(x)
	case string:
		if n, ok := pyjson.ParseInt(pyjson.Strip(x)); ok {
			return n
		}
		Raise(&ValueError{Msg: "invalid literal for int() with base 10: " + pyjson.PyRepr(x)})
	}
	Raise(&ValueError{Msg: "TypeError: int() argument must be a string, a bytes-like object or a real number"})
	return 0
}

// bFloat is float(v) for a value read from JSON.
func bFloat(v any) float64 {
	switch x := v.(type) {
	case int64:
		return float64(x)
	case float64:
		return x
	case bool:
		if x {
			return 1
		}
		return 0
	case string:
		if f, err := strconv.ParseFloat(pyjson.Strip(x), 64); err == nil {
			return f
		}
		Raise(&ValueError{Msg: "could not convert string to float: " + pyjson.PyRepr(x)})
	}
	Raise(&ValueError{Msg: "TypeError: float() argument must be a string or a real number"})
	return 0
}

// bIsInt is isinstance(v, int) (a bool is an int to Python).
func bIsInt(v any) bool {
	switch v.(type) {
	case int64, bool:
		return true
	}
	return false
}

// bIsNumber is isinstance(v, (int, float)) (a bool counts).
func bIsNumber(v any) bool {
	switch v.(type) {
	case int64, float64, bool:
		return true
	}
	return false
}

// bAdd is a + b for two numbers as Python adds them: int + int is an int, anything with a float is a float.
func bAdd(a, b any) any {
	ai, aInt := bAsInt(a)
	bi, bInt := bAsInt(b)
	if aInt && bInt {
		return ai + bi
	}
	return float64(bFloat(a) + bFloat(b))
}

func bAsInt(v any) (int64, bool) {
	switch x := v.(type) {
	case int64:
		return x, true
	case bool:
		if x {
			return 1, true
		}
		return 0, true
	}
	return 0, false
}

// bSum is sum(values): 0, then each added in turn.
func bSum(values []any) any {
	var total any = int64(0)
	for _, v := range values {
		total = bAdd(total, v)
	}
	return total
}

// bRound1 is round(v, 1): an int stays an int, a float is rounded half to even.
func bRound1(v any) any {
	if i, ok := bAsInt(v); ok {
		return i
	}
	return pyjson.Round(bFloat(v), 1)
}

// bAnyList is a list of strings as a JSON list.
func bAnyList(items []string) []any {
	out := make([]any, len(items))
	for i, s := range items {
		out[i] = s
	}
	return out
}

// bMapList is a list of dicts as a JSON list.
func bMapList(items []*pyjson.Map) []any {
	out := make([]any, len(items))
	for i, m := range items {
		out[i] = m
	}
	return out
}

// bStrList is [str(x) for x in list(v or [])].
func bStrList(v any) []string {
	items := pyList(v)
	out := make([]string, len(items))
	for i, item := range items {
		out[i] = pyjson.PyStr(item)
	}
	return out
}

// bHead is items[:n].
func bHead[T any](items []T, n int) []T {
	if len(items) > n {
		return items[:n]
	}
	return items
}

// bLast is s[-n:], by code point.
func bLast(s string, n int) string { return pyjson.Slice(s, -n, pyjson.End) }

// bFirst is s[:n], by code point.
func bFirst(s string, n int) string { return pyjson.Slice(s, 0, n) }

// bLines is [name for name in out.splitlines() if name.strip()].
func bLines(out string) []string {
	var names []string
	for _, name := range pyjson.Splitlines(out) {
		if pyjson.Strip(name) != "" {
			names = append(names, name)
		}
	}
	return names
}

// bSaid is `(done.stderr.strip() or done.stdout.strip())`.
func bSaid(done Completed) string {
	if s := pyjson.Strip(done.Stderr); s != "" {
		return s
	}
	return pyjson.Strip(done.Stdout)
}

// bFromKeys is list(dict.fromkeys(items)): the items, each once, in order.
func bFromKeys(items []any) []any {
	var out []any
	for _, item := range items {
		if !containsValue(out, item) {
			out = append(out, item)
		}
	}
	return out
}

// bContains is `s in items`.
func bContains(items []string, s string) bool {
	for _, item := range items {
		if item == s {
			return true
		}
	}
	return false
}

// bAppendTo is `d.setdefault(key, []).append(value)`: a value there that is not a list is the AttributeError Python raises.
func bAppendTo(d *pyjson.Map, key string, value any) {
	current := d.SetDefault(key, []any{})
	list, ok := current.([]any)
	if !ok {
		Raise(&ValueError{Msg: "AttributeError: " + pyjson.PyRepr(current) + " has no attribute 'append'"})
	}
	d.Set(key, append(list, value))
}

// bPathName is Path(p).name.
func bPathName(p string) string {
	p = pyjson.Path(p)
	if p == "." || p == "/" || p == "//" {
		return ""
	}
	return p[strings.LastIndex(p, "/")+1:]
}

// bPathSuffix is Path(p).suffix (Python 3.14 and later: a final dot is a suffix, leading dots are not).
func bPathSuffix(p string) string {
	name := strings.TrimLeft(bPathName(p), ".")
	if i := strings.LastIndex(name, "."); i != -1 {
		return name[i:]
	}
	return ""
}

// bPathStem is Path(p).stem.
func bPathStem(p string) string {
	name := bPathName(p)
	if i := strings.LastIndex(name, "."); i != -1 {
		if stem := name[:i]; strings.TrimLeft(stem, ".") != "" {
			return stem
		}
	}
	return name
}

// bWordSearch is bool(re.search(rf"\b{re.escape(literal)}\b", text)): the literal somewhere with a word boundary (Python's
// Unicode \b) at both of its ends. Go's regexp has no Unicode \b, so the boundaries are checked by hand.
func bWordSearch(text, literal string) bool {
	if literal == "" {
		return false
	}
	runes := []rune(text)
	lit := []rune(literal)
	boundary := func(pos int) bool {
		before := pos > 0 && pyjson.IsWord(runes[pos-1])
		after := pos < len(runes) && pyjson.IsWord(runes[pos])
		return before != after
	}
	for i := 0; i+len(lit) <= len(runes); i++ {
		if string(runes[i:i+len(lit)]) == literal && boundary(i) && boundary(i+len(lit)) {
			return true
		}
	}
	return false
}

// bFoldEqual is whether re.IGNORECASE makes two characters match: Go's simple case folding, and Python's i, I, ı and İ
// alike.
func bFoldEqual(a, b rune) bool {
	if a == b {
		return true
	}
	dotted := func(r rune) bool { return r == 'i' || r == 'I' || r == 'ı' || r == 'İ' }
	if dotted(a) && dotted(b) {
		return true
	}
	for r := unicode.SimpleFold(a); r != a; r = unicode.SimpleFold(r) {
		if r == b {
			return true
		}
	}
	return false
}

// bAlnumCI is [A-Za-z0-9] under re.IGNORECASE: the ASCII letters and digits, and the letters that fold to an
// ASCII letter (the Kelvin sign, the long s, the dotless i and the dotted capital I).
func bAlnumCI(r rune) bool {
	return r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == 'K' || r == 'ſ' || r == 'ı' || r == 'İ'
}
