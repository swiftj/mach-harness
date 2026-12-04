package adr

// Small pieces of Python's own behaviour that adr.py relies on: str.isspace and the Unicode `\s` and `\d` of its re
// patterns, str(), repr(), str.lower(), int() of Unicode digits, iterating `x or []`, and set membership by ==.

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode"

	"mach/station/internal/pyjson"
)

// wsClass is the body of a character class for Python's str.isspace(), which is also what `\s` matches in a str
// pattern (Go's `\s` is ASCII only and leaves out \v and \x1c-\x1f).
const wsClass = `\t\n\v\f\r \x{1c}-\x{1f}\x{85}\x{a0}\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}`

// ws is `\s`, nonWS is `\S`, digit is `\d` (any Unicode decimal digit, category Nd), each as Python's re reads them.
const (
	ws    = `[` + wsClass + `]`
	nonWS = `[^` + wsClass + `]`
	digit = `\p{Nd}`
	// eos is Python's `$` without MULTILINE: the end, or just before a newline that ends the text.
	eos = `\n?$`
)

func isSpace(r rune) bool {
	switch {
	case r >= 0x09 && r <= 0x0d, r >= 0x1c && r <= 0x20, r == 0x85, r == 0xa0, r == 0x1680,
		r >= 0x2000 && r <= 0x200a, r == 0x2028, r == 0x2029, r == 0x202f, r == 0x205f, r == 0x3000:
		return true
	}
	return false
}

// strip is str.strip() with no argument.
func strip(s string) string { return strings.TrimFunc(s, isSpace) }

// lstrip is str.lstrip() with no argument.
func lstrip(s string) string { return strings.TrimLeftFunc(s, isSpace) }

// cut is s[:n], counted in code points.
func cut(s string, n int) string {
	if n <= 0 {
		return ""
	}
	i := 0
	for at := range s {
		if i == n {
			return s[:at]
		}
		i++
	}
	return s
}

// length is len(s) in code points.
func length(s string) int { return len([]rune(s)) }

// digitValue is int() of one Unicode decimal digit: its place in its run of ten (every Nd run starts at its zero).
func digitValue(r rune) int {
	back := 0
	for unicode.Is(unicode.Nd, r-rune(back+1)) {
		back++
	}
	return back % 10
}

// atoi is int() of a string of Unicode decimal digits. ok is false when it does not fit in an int64.
func atoi(s string) (int64, bool) {
	var n int64
	for _, r := range s {
		d := int64(digitValue(r))
		if n > (math.MaxInt64-d)/10 {
			return 0, false
		}
		n = n*10 + d
	}
	return n, true
}

// lower is str.lower(): the simple mappings, plus the one unconditional full mapping (U+0130 to "i̇").
func lower(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r == 0x130 {
			b.WriteString("i̇")
			continue
		}
		b.WriteRune(unicode.ToLower(r))
	}
	return b.String()
}

// pyStr is str(v) of a JSON value.
func pyStr(v any) string {
	switch x := v.(type) {
	case string:
		return x
	}
	return pyRepr(v)
}

// pyRepr is repr(v) of a JSON value.
func pyRepr(v any) string {
	switch x := v.(type) {
	case nil:
		return "None"
	case bool:
		if x {
			return "True"
		}
		return "False"
	case int64:
		return strconv.FormatInt(x, 10)
	case int:
		return strconv.Itoa(x)
	case float64:
		switch {
		case math.IsNaN(x):
			return "nan"
		case math.IsInf(x, 1):
			return "inf"
		case math.IsInf(x, -1):
			return "-inf"
		}
		return pyjson.Float(x)
	case string:
		return reprString(x)
	case []any:
		parts := make([]string, len(x))
		for i, e := range x {
			parts[i] = pyRepr(e)
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case []string:
		parts := make([]string, len(x))
		for i, e := range x {
			parts[i] = reprString(e)
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case *pyjson.Map:
		if x == nil {
			return "None"
		}
		parts := make([]string, 0, x.Len())
		for _, k := range x.Keys() {
			parts = append(parts, reprString(k)+": "+pyRepr(x.Get(k)))
		}
		return "{" + strings.Join(parts, ", ") + "}"
	}
	return fmt.Sprint(v)
}

// reprString is repr() of a str (CPython's unicode_repr).
func reprString(s string) string {
	quote := '\''
	if strings.ContainsRune(s, '\'') && !strings.ContainsRune(s, '"') {
		quote = '"'
	}
	var b strings.Builder
	b.WriteRune(quote)
	for _, r := range s {
		switch {
		case r == quote || r == '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case r == '\t':
			b.WriteString(`\t`)
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\r':
			b.WriteString(`\r`)
		case r < ' ' || r == 0x7f:
			fmt.Fprintf(&b, `\x%02x`, r)
		case r < 0x7f:
			b.WriteRune(r)
		case unicode.IsPrint(r):
			b.WriteRune(r)
		case r <= 0xff:
			fmt.Fprintf(&b, `\x%02x`, r)
		case r <= 0xffff:
			fmt.Fprintf(&b, `\u%04x`, r)
		default:
			fmt.Fprintf(&b, `\U%08x`, r)
		}
	}
	b.WriteRune(quote)
	return b.String()
}

func typeName(v any) string {
	switch v.(type) {
	case nil:
		return "NoneType"
	case bool:
		return "bool"
	case int64, int:
		return "int"
	case float64:
		return "float"
	case string:
		return "str"
	case []any:
		return "list"
	case *pyjson.Map:
		return "dict"
	}
	return fmt.Sprintf("%T", v)
}

// iterate is `for item in (v or [])`: a list's items, a str's characters, a dict's keys. A truthy number or True
// cannot be iterated: Python raises TypeError there.
func iterate(v any) ([]any, error) {
	if !pyjson.Truthy(v) {
		return nil, nil
	}
	switch x := v.(type) {
	case []any:
		return x, nil
	case string:
		out := []any{}
		for _, r := range x {
			out = append(out, string(r))
		}
		return out, nil
	case *pyjson.Map:
		out := []any{}
		for _, k := range x.Keys() {
			out = append(out, k)
		}
		return out, nil
	}
	return nil, &TypeError{Message: fmt.Sprintf("'%s' object is not iterable", typeName(v))}
}

// hashKey is what makes two JSON values one member of a Python set: 1, 1.0 and True are one. A list or a dict
// cannot be a member: Python raises TypeError.
func hashKey(v any) (string, error) {
	switch x := v.(type) {
	case nil:
		return "n", nil
	case bool:
		if x {
			return "i:1", nil
		}
		return "i:0", nil
	case int64:
		return "i:" + strconv.FormatInt(x, 10), nil
	case float64:
		if x == math.Trunc(x) && x >= -9.223372036854775808e18 && x < 9.223372036854775808e18 {
			return "i:" + strconv.FormatInt(int64(x), 10), nil
		}
		return "f:" + strconv.FormatFloat(x, 'g', -1, 64), nil
	case string:
		return "s:" + x, nil
	}
	// Python 3.15's words; earlier versions say only "unhashable type: '...'".
	return "", &TypeError{Message: fmt.Sprintf("cannot use '%s' as a set element (unhashable type: '%s')", typeName(v), typeName(v))}
}
