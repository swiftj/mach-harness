package rounds

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"

	"mach/station/internal/pyjson"
)

// pySplit is str.split() with no argument: on any run of whitespace, with no empty parts.
func pySplit(s string) []string { return strings.FieldsFunc(s, pyIsSpace) }

// pyStr is str(v) for a value read from JSON, as an f-string prints it.
func pyStr(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return pyRepr(v)
}

// pyRepr is repr(v) for a value read from JSON.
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
		switch s := pyjson.Float(x); s {
		case "NaN":
			return "nan"
		case "Infinity":
			return "inf"
		case "-Infinity":
			return "-inf"
		default:
			return s
		}
	case string:
		return reprString(x)
	case []any:
		parts := make([]string, len(x))
		for i, e := range x {
			parts[i] = pyRepr(e)
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case *pyjson.Map:
		var parts []string
		for _, k := range x.Keys() {
			parts = append(parts, reprString(k)+": "+pyRepr(x.Get(k)))
		}
		return "{" + strings.Join(parts, ", ") + "}"
	}
	return fmt.Sprint(v)
}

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
			b.WriteRune('\\')
			b.WriteRune(r)
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\r':
			b.WriteString(`\r`)
		case r == '\t':
			b.WriteString(`\t`)
		case r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0):
			fmt.Fprintf(&b, `\x%02x`, r)
		case !unicode.IsPrint(r) && r != ' ':
			if r < 0x10000 {
				fmt.Fprintf(&b, `\u%04x`, r)
			} else {
				fmt.Fprintf(&b, `\U%08x`, r)
			}
		default:
			b.WriteRune(r)
		}
	}
	b.WriteRune(quote)
	return b.String()
}

// pyPath is str(Path(p)): repeated and trailing slashes and "." parts dropped; ".." kept (Path does not resolve it).
func pyPath(p string) string {
	if p == "" {
		return "."
	}
	abs := strings.HasPrefix(p, "/")
	var parts []string
	for _, part := range strings.Split(p, "/") {
		if part != "" && part != "." {
			parts = append(parts, part)
		}
	}
	joined := strings.Join(parts, "/")
	if abs {
		return "/" + joined
	}
	if joined == "" {
		return "."
	}
	return joined
}

// pyJoin is str(Path(a) / b).
func pyJoin(a, b string) string {
	if strings.HasPrefix(b, "/") {
		return pyPath(b)
	}
	return pyPath(a + "/" + b)
}

// relativeTo is Path(p).relative_to(base).as_posix(): purely by the names, false where Python raises ValueError.
func relativeTo(p, base string) (string, bool) {
	p, base = pyPath(p), pyPath(base)
	if p == base {
		return ".", true
	}
	prefix := base + "/"
	if base == "/" {
		prefix = "/"
	}
	if strings.HasPrefix(p, prefix) {
		return p[len(prefix):], true
	}
	return "", false
}

// resolve is str(Path(p).resolve()) (strict=False).
func resolve(p string) string {
	if !filepath.IsAbs(p) {
		if abs, err := filepath.Abs(p); err == nil {
			p = abs
		}
	}
	p = filepath.Clean(p)
	if real, err := filepath.EvalSymlinks(p); err == nil {
		return real
	}
	dir, base := filepath.Split(p)
	dir = filepath.Clean(dir)
	if dir == p || base == "" {
		return p
	}
	return filepath.Join(resolve(dir), base)
}

// pyEqual is Python's == on values read from JSON: numbers by value (True == 1), lists in order, dicts by their pairs.
func pyEqual(x, y any) bool {
	num := func(v any) (float64, bool) {
		switch n := v.(type) {
		case bool:
			if n {
				return 1, true
			}
			return 0, true
		case int64:
			return float64(n), true
		case int:
			return float64(n), true
		case float64:
			return n, true
		}
		return 0, false
	}
	if nx, ok := num(x); ok {
		ny, ok := num(y)
		return ok && nx == ny
	}
	switch vx := x.(type) {
	case nil:
		return y == nil
	case string:
		vy, ok := y.(string)
		return ok && vx == vy
	case []any:
		vy, ok := y.([]any)
		if !ok || len(vx) != len(vy) {
			return false
		}
		for i := range vx {
			if !pyEqual(vx[i], vy[i]) {
				return false
			}
		}
		return true
	case *pyjson.Map:
		vy, ok := y.(*pyjson.Map)
		if !ok || vx.Len() != vy.Len() {
			return false
		}
		for _, k := range vx.Keys() {
			if !vy.Has(k) || !pyEqual(vx.Get(k), vy.Get(k)) {
				return false
			}
		}
		return true
	}
	return false
}
