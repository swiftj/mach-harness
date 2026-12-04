package workspace

import (
	"os"
	"strings"
	"unicode"
	"unicode/utf8"

	"mach/station/internal/pyjson"
)

// Python's str methods, where they differ from Go's: str.isspace counts \x1c-\x1f as whitespace (Go's unicode.IsSpace does
// not), and str.splitlines breaks at more characters than "\n".

func pyIsSpace(r rune) bool {
	return (r >= 0x1c && r <= 0x1f) || unicode.IsSpace(r)
}

// pyStrip is str.strip().
func pyStrip(s string) string { return strings.TrimFunc(s, pyIsSpace) }

// pySplitlines is str.splitlines(): \n, \r, \r\n, \v, \f, \x1c, \x1d, \x1e, \x85,   and   end a line.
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

// runePrefix is text[:n] on a str (code points, not bytes).
func runePrefix(s string, n int) string {
	count := 0
	for i := range s {
		if count == n {
			return s[:i]
		}
		count++
	}
	return s
}

// universalNewlines is what subprocess's text=True does to a command's output: \r\n and a lone \r become \n.
func universalNewlines(s string) string {
	if !strings.Contains(s, "\r") {
		return s
	}
	return strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
}

// loadJSON is json.loads(path.read_text(encoding="utf-8")), false where Python raises OSError or ValueError.
func loadJSON(path string) (any, bool) {
	data, err := os.ReadFile(path)
	if err != nil || !utf8.Valid(data) {
		return nil, false
	}
	v, err := pyjson.Loads(data)
	if err != nil {
		return nil, false
	}
	return v, true
}
