package scan

// Python's own behaviour, where scan.py leans on it: str.splitlines, str slicing by character, and re's
// Unicode \s and IGNORECASE (which Go's regexp does not share). The same helpers as in commandenv.

import (
	"regexp"
	"strings"
	"sync"
	"unicode/utf8"
)

// pySpaceClass is the inside of a regexp class matching exactly str.isspace() (re's \s).
const pySpaceClass = `\t\n\v\f\r\x1c-\x20\x{85}\x{a0}\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}`

// splitlines is str.splitlines().
func splitlines(s string) []string {
	var lines []string
	start := 0
	for i := 0; i < len(s); {
		r, w := utf8.DecodeRuneInString(s[i:])
		switch r {
		case '\n', '\v', '\f', 0x1c, 0x1d, 0x1e, 0x85, 0x2028, 0x2029:
			lines = append(lines, s[start:i])
			i += w
			start = i
		case '\r':
			lines = append(lines, s[start:i])
			i += w
			if i < len(s) && s[i] == '\n' {
				i++
			}
			start = i
		default:
			i += w
		}
	}
	if start < len(s) {
		lines = append(lines, s[start:])
	}
	return lines
}

// firstRunes is s[:n] on a str.
func firstRunes(s string, n int) string {
	count := 0
	for i := range s {
		if count == n {
			return s[:i]
		}
		count++
	}
	return s
}

var classProbe = map[string]bool{}
var classProbeMu sync.Mutex

func classHasI(body string) bool {
	classProbeMu.Lock()
	defer classProbeMu.Unlock()
	if v, ok := classProbe[body]; ok {
		return v
	}
	re := regexp.MustCompile("[" + body + "]")
	v := re.MatchString("i") || re.MatchString("I")
	classProbe[body] = v
	return v
}

// pyRe turns a Python str pattern into a Go one that matches the same strings: \s and \S become
// Python's Unicode whitespace, and under IGNORECASE an i (alone or in a class) also matches U+0130 and
// U+0131, as Python's simple lower-casing makes it (Go folds k and s as Python does; i it does not).
// \b, \w, \d and lookaround are not translated: each pattern that has them is handled by hand.
func pyRe(pattern string, ignoreCase bool) string {
	var out strings.Builder
	if ignoreCase {
		out.WriteString("(?i)")
	}
	rs := []rune(pattern)
	for i := 0; i < len(rs); i++ {
		c := rs[i]
		switch {
		case c == '\\':
			i++
			switch rs[i] {
			case 's':
				out.WriteString("[" + pySpaceClass + "]")
			case 'S':
				out.WriteString("[^" + pySpaceClass + "]")
			case 'b', 'B', 'w', 'W', 'd', 'D':
				panic("pyRe: handle \\" + string(rs[i]) + " by hand")
			default:
				out.WriteRune('\\')
				out.WriteRune(rs[i])
			}
		case c == '[':
			var body strings.Builder
			j := i + 1
			negated := false
			if j < len(rs) && rs[j] == '^' {
				negated = true
				j++
			}
			for ; rs[j] != ']'; j++ {
				if rs[j] == '\\' {
					j++
					if rs[j] == 's' {
						body.WriteString(pySpaceClass)
						continue
					}
					body.WriteRune('\\')
				}
				body.WriteRune(rs[j])
			}
			text := body.String()
			if ignoreCase && classHasI(text) {
				text = `\x{130}\x{131}` + text // first, so that a trailing - stays a literal
			}
			if negated {
				out.WriteString("[^" + text + "]")
			} else {
				out.WriteString("[" + text + "]")
			}
			i = j
		case ignoreCase && (c == 'i' || c == 'I'):
			out.WriteString(`[iI\x{130}\x{131}]`)
		default:
			out.WriteRune(c)
		}
	}
	return out.String()
}
