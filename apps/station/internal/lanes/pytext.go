package lanes

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"mach/station/internal/pyjson"
)

// Python's str and re, where they differ from Go's. Python's re works on Unicode: \s is any character str.isspace()
// accepts, \d any decimal digit (category Nd), \w any character str.isalnum() accepts or "_", and \b is a boundary between
// such a word character and anything else. Go's \s, \d, \w and \b are ASCII only, so the patterns below spell those
// classes out, and \b is checked by hand (wordAt).

// space is Python's \s inside a character class (str.isspace()).
const space = `\t\n\v\f\r \x1c-\x1f\x85\xa0\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}`

// S is \s and D is \d, as Python's re reads them in a str pattern.
const (
	S = `[` + space + `]`
	D = `\p{Nd}`
)

func pyIsSpace(r rune) bool {
	return (r >= 0x1c && r <= 0x1f) || unicode.IsSpace(r)
}

// isWord is a character Python's \w matches.
func isWord(r rune) bool {
	return r == '_' || unicode.IsLetter(r) || unicode.IsNumber(r)
}

// pyFields is str.split() with no argument.
func pyFields(s string) []string { return strings.FieldsFunc(s, pyIsSpace) }

// pySplitlines is str.splitlines(): \n, \r, \r\n, \v, \f, \x1c, \x1d, \x1e, \x85, U+2028 and U+2029 end a line.
func pySplitlines(s string) []string {
	var lines []string
	start := 0
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		switch r {
		case '\n', '\v', '\f', 0x1c, 0x1d, 0x1e, 0x85, 0x2028, 0x2029:
			lines = append(lines, s[start:i])
			i += size
			start = i
			continue
		case '\r':
			lines = append(lines, s[start:i])
			i += size
			if i < len(s) && s[i] == '\n' {
				i++
			}
			start = i
			continue
		}
		i += size
	}
	if start < len(s) {
		lines = append(lines, s[start:])
	}
	return lines
}

// group is match.group(n) for a FindStringSubmatch result ("" for a group that did not take part).
func group(m []string, n int) string {
	if n < len(m) {
		return m[n]
	}
	return ""
}

// afterCandidate is AFTER_RE without its two \b: they are checked by hand in afterFindAll.
var afterCandidate = regexp.MustCompile(`(?i)after` + S + `+((?:R` + D + `+-)?T` + D + `+)`)

// afterFindAll is AFTER_RE.findall(text): r"\bafter\s+((?:R\d+-)?T\d+)\b" with re.IGNORECASE. A candidate whose \b does not
// hold is not a match, and the search goes on one character after where it started, as Python's does. (Shorter digits or
// no R prefix can never satisfy the closing \b where the longest did not: a digit or a T would follow.)
func afterFindAll(text string) []string {
	var found []string
	pos := 0
	for pos <= len(text) {
		loc := afterCandidate.FindStringSubmatchIndex(text[pos:])
		if loc == nil {
			break
		}
		start, end := pos+loc[0], pos+loc[1]
		before, _ := utf8.DecodeLastRuneInString(text[:start])
		next, _ := utf8.DecodeRuneInString(text[end:])
		if (start == 0 || !isWord(before)) && (end == len(text) || !isWord(next)) {
			found = append(found, text[pos+loc[2]:pos+loc[3]])
			pos = end
			continue
		}
		_, size := utf8.DecodeRuneInString(text[start:])
		pos = start + size
	}
	return found
}

// str is str(v) in an f-string.
func str(v any) string { return pyjson.PyStr(v) }

// strings of a JSON list (`v or []`), each as str() gives it.
func stringsOf(v any) []string {
	list := pyjson.List(v)
	out := make([]string, 0, len(list))
	for _, item := range list {
		out = append(out, str(item))
	}
	return out
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func toAny(list []string) []any {
	out := make([]any, len(list))
	for i, s := range list {
		out[i] = s
	}
	return out
}
