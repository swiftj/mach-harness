package build

// Small pieces of Python that build.py's tests, runs and focused-runs sections rely on: numbers as isinstance(v, (int,
// float)) sees them (a bool is one), int() and float() of a stored value, float floor division, pathlib's name, stem,
// parent and parts, and a dict made into json.dumps(v, sort_keys=True) for a set of dicts.

import (
	"math"
	"os"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"

	"mach/station/internal/pyjson"
)

// WallClock is time.time(): seconds since the epoch, for comparing with a file's modification time. Tests set it.
var WallClock = func() float64 { return float64(time.Now().UnixNano()) / 1e9 }

// numOf is `isinstance(v, (int, float))`, which a bool passes (True is 1): the value as a float, and whether it is one.
func numOf(v any) (float64, bool) {
	switch x := v.(type) {
	case bool:
		if x {
			return 1, true
		}
		return 0, true
	case int64:
		return float64(x), true
	case int:
		return float64(x), true
	case float64:
		return x, true
	}
	return 0, false
}

// isNum is isinstance(v, (int, float)); isNumNotBool adds `and not isinstance(v, bool)`.
func isNum(v any) bool { _, ok := numOf(v); return ok }

func isNumNotBool(v any) bool { _, ok := pyjson.Number(v); return ok }

// pyNum is a Python int or float as build.py computes with it: int64 or float64 (a bool is taken as the int it is).
func pyNum(v any) any {
	switch x := v.(type) {
	case bool:
		if x {
			return int64(1)
		}
		return int64(0)
	case int:
		return int64(x)
	}
	return v
}

func pyAdd(a, b any) any {
	a, b = pyNum(a), pyNum(b)
	x, xi := a.(int64)
	y, yi := b.(int64)
	if xi && yi {
		return x + y
	}
	fa, _ := numOf(a)
	fb, _ := numOf(b)
	return float64(fa + fb)
}

func pyMul(a, b any) any {
	a, b = pyNum(a), pyNum(b)
	x, xi := a.(int64)
	y, yi := b.(int64)
	if xi && yi {
		return x * y
	}
	fa, _ := numOf(a)
	fb, _ := numOf(b)
	return float64(fa * fb)
}

// pyRound1 is round(v, 1): an int stays the int it is, a float is rounded to one decimal.
func pyRound1(v any) any {
	v = pyNum(v)
	if f, ok := v.(float64); ok {
		return pyjson.Round(f, 1)
	}
	return v
}

// pyFloorDiv is Python's a // b for two numbers: int // int is a floored int, anything with a float is float floor division.
func pyFloorDiv(a, b any) any {
	a, b = pyNum(a), pyNum(b)
	x, xi := a.(int64)
	y, yi := b.(int64)
	if xi && yi {
		return int64(floorDiv(int(x), int(y)))
	}
	fa, _ := numOf(a)
	fb, _ := numOf(b)
	return floatFloorDiv(fa, fb)
}

// floatFloorDiv is CPython's float_floor_div (Objects/floatobject.c), which is not always floor(a / b).
func floatFloorDiv(vx, wx float64) float64 {
	mod := math.Mod(vx, wx)
	div := (vx - mod) / wx
	if mod != 0 {
		if (wx < 0) != (mod < 0) {
			div -= 1.0
		}
	}
	var floordiv float64
	if div != 0 {
		floordiv = math.Floor(div)
		if div-floordiv > 0.5 {
			floordiv += 1.0
		}
	} else {
		floordiv = math.Copysign(0, vx/wx)
	}
	return floordiv
}

// pyIntOf is int(v) for a value read from a state file: an int, a float truncated, a bool, a str of digits. Anything else
// is the ValueError or TypeError Python raises (Raise).
func pyIntOf(v any) int64 {
	switch x := v.(type) {
	case nil:
		Raise(&ValueError{Msg: "TypeError: int() argument must be a string, a bytes-like object or a real number, not 'NoneType'"})
	case bool:
		if x {
			return 1
		}
		return 0
	case int64:
		return x
	case int:
		return int64(x)
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			Raise(&ValueError{Msg: "ValueError: cannot convert float " + pyjson.PyRepr(x) + " to integer"})
		}
		return int64(x)
	case string:
		if n, ok := pyjson.ParseInt(x); ok {
			return n
		}
		Raise(&ValueError{Msg: "ValueError: invalid literal for int() with base 10: " + pyjson.PyRepr(x)})
	}
	Raise(&ValueError{Msg: "TypeError: int() argument must be a string, a bytes-like object or a real number, not " + pyjson.PyRepr(v)})
	return 0
}

// pyFloatOf is float(v) for a value read from a state file (Raise where Python raises).
func pyFloatOf(v any) float64 {
	if f, ok := numOf(v); ok {
		return f
	}
	if s, ok := v.(string); ok {
		if f, ok := pyFloat(s); ok {
			return f
		}
		Raise(&ValueError{Msg: "ValueError: could not convert string to float: " + pyjson.PyRepr(s)})
	}
	Raise(&ValueError{Msg: "TypeError: float() argument must be a string or a real number, not " + pyjson.PyRepr(v)})
	return 0
}

// pyFloat is float(s) for a str: surrounding whitespace, a sign, decimal digits of any script with single underscores
// between them, a point and an exponent, or inf, infinity and nan in any case. ok is false where Python raises ValueError
// (hexadecimal floats included, which Go would read).
func pyFloat(s string) (float64, bool) {
	s = pyjson.Strip(s)
	var b strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		} else if unicode.Is(unicode.Nd, r) {
			b.WriteRune('0' + digitValue(r))
		} else if r > 0x7f {
			return 0, false
		} else {
			b.WriteRune(r)
		}
	}
	t := b.String()
	body := strings.TrimLeft(t, "+-")
	if len(t)-len(body) > 1 {
		return 0, false
	}
	switch strings.ToLower(body) {
	case "inf", "infinity", "nan":
		f, err := strconv.ParseFloat(t, 64)
		return f, err == nil
	}
	// digitpart: digit (["_"] digit)*; number: digitpart ["." [digitpart]] | "." digitpart; exponent: [eE] [+-] digitpart
	i := 0
	digits := func() bool {
		start := i
		for i < len(body) {
			if body[i] >= '0' && body[i] <= '9' {
				i++
			} else if body[i] == '_' && i > start && i+1 < len(body) && body[i+1] >= '0' && body[i+1] <= '9' && body[i-1] != '_' {
				i++
			} else {
				break
			}
		}
		return i > start
	}
	whole := digits()
	frac := false
	if i < len(body) && body[i] == '.' {
		i++
		frac = digits()
	}
	if !whole && !frac {
		return 0, false
	}
	if i < len(body) && (body[i] == 'e' || body[i] == 'E') {
		i++
		if i < len(body) && (body[i] == '+' || body[i] == '-') {
			i++
		}
		if !digits() {
			return 0, false
		}
	}
	if i != len(body) {
		return 0, false
	}
	f, err := strconv.ParseFloat(strings.ReplaceAll(t, "_", ""), 64)
	if err != nil {
		if ne, ok := err.(*strconv.NumError); ok && ne.Err == strconv.ErrRange {
			return f, true // Python gives inf (or 0.0) for a value out of range
		}
		return 0, false
	}
	return f, true
}

// digitValue is the value of a decimal digit of any script, as an offset from '0'.
func digitValue(r rune) rune {
	for _, table := range unicode.Nd.R16 {
		if r <= 0xffff && uint16(r) >= table.Lo && uint16(r) <= table.Hi {
			return (r - rune(table.Lo)) % 10
		}
	}
	for _, table := range unicode.Nd.R32 {
		if uint32(r) >= table.Lo && uint32(r) <= table.Hi {
			return (r - rune(table.Lo)) % 10
		}
	}
	return 0
}

// pathName is PurePosixPath(s).name: the last part, "" for the root or ".".
func pathName(s string) string {
	p := pyjson.Path(s)
	if p == "." || strings.HasSuffix(p, "/") {
		return ""
	}
	return p[strings.LastIndex(p, "/")+1:]
}

// pathStem is PurePosixPath(s).stem: the name less its last suffix, when what is left has a character other than a dot.
func pathStem(s string) string {
	name := pathName(s)
	if i := strings.LastIndex(name, "."); i != -1 {
		if stem := name[:i]; strings.TrimLeft(stem, ".") != "" {
			return stem
		}
	}
	return name
}

// pathParent is str(PurePosixPath(s).parent).
func pathParent(s string) string {
	p := pyjson.Path(s)
	if p == "." || strings.HasSuffix(p, "/") {
		return p
	}
	i := strings.LastIndex(p, "/")
	switch {
	case i < 0:
		return "."
	case i == 0:
		return "/"
	case i == 1 && strings.HasPrefix(p, "//"):
		return "//"
	}
	return p[:i]
}

// pathPartsOf is PurePosixPath(s).parts: the root ("/" or "//") when there is one, then each part.
func pathPartsOf(s string) []string {
	p := pyjson.Path(s)
	if p == "." {
		return []string{}
	}
	var out []string
	rest := p
	switch {
	case strings.HasPrefix(p, "//") && !strings.HasPrefix(p, "///"):
		out, rest = append(out, "//"), p[2:]
	case strings.HasPrefix(p, "/"):
		out, rest = append(out, "/"), p[1:]
	}
	for _, part := range strings.Split(rest, "/") {
		if part != "" {
			out = append(out, part)
		}
	}
	return out
}

// sortedJSON is json.dumps(v, sort_keys=True): what build.py uses to tell two dicts apart in a set.
func sortedJSON(v any) string { return pyjson.Dumps(sortKeys(v)) }

func sortKeys(v any) any {
	switch x := v.(type) {
	case *pyjson.Map:
		keys := x.Keys()
		sort.Strings(keys)
		out := pyjson.NewMap()
		for _, k := range keys {
			out.Set(k, sortKeys(x.Get(k)))
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = sortKeys(item)
		}
		return out
	}
	return v
}

// strings of a JSON list, as `set(v or [])` of names: each item as str() would show it.
func stringsOf(v any) []string {
	var out []string
	for _, item := range pyList(v) {
		if s, ok := item.(string); ok {
			out = append(out, s)
		} else {
			out = append(out, pyjson.PyStr(item))
		}
	}
	return out
}

// sortedUnique is sorted(set(items)).
func sortedUnique(items []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, item := range items {
		if !seen[item] {
			seen[item] = true
			out = append(out, item)
		}
	}
	sort.Strings(out)
	return out
}

func anyStrings(items []string) []any {
	out := make([]any, len(items))
	for i, item := range items {
		out[i] = item
	}
	return out
}

// isLane is isinstance(cell, Lane): only a lane has a lane name. isCheckout is isinstance(cell, Checkout): the join's
// worktree, a cell of another kind with no lane.
func isLane(cell *Cell) bool     { return cell.Lane != nil }
func isCheckout(cell *Cell) bool { return cell.Kind != nil && cell.Lane == nil }

// laneName is cell.lane ("" for None).
func laneName(cell *Cell) string {
	if cell.Lane == nil {
		return ""
	}
	return *cell.Lane
}

// withLane is `**({"lane": cell.lane} if cell.lane else {})` added to m.
func withLane(cell *Cell, m *pyjson.Map) *pyjson.Map {
	if laneName(cell) != "" {
		m.Set("lane", laneName(cell))
	}
	return m
}

// readTextReplace is Path.read_text(encoding="utf-8", errors="replace").
func readTextReplace(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return pyjson.UniversalNewlines(pyjson.DecodeReplace(data)), nil
}

// statIno is os.stat(path).st_ino, following links.
func statIno(path string) (int64, bool) {
	info, err := os.Stat(path)
	if err != nil {
		return 0, false
	}
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		return int64(st.Ino), true
	}
	return 0, false
}

// lastChars is s[-n:] by code point.
func lastChars(s string, n int) string { return pyjson.Slice(s, -n, pyjson.End) }

// taskID is task["id"] (KeyError raised).
func taskID(task *pyjson.Map) any { return key(task, "id") }
