package slice

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// lines splits text into lines at every line break a spec can hold (\n, \r\n, \r and the rarer Unicode ones), so line
// numbers agree with what an editor shows. A final line break adds no empty line.
func lines(text string) []string {
	var out []string
	start := 0
	for i := 0; i < len(text); {
		r, size := utf8.DecodeRuneInString(text[i:])
		switch r {
		case '\n', '\v', '\f', '\x1c', '\x1d', '\x1e', '\u0085', ' ', ' ':
			out = append(out, text[start:i])
			i += size
			start = i
		case '\r':
			out = append(out, text[start:i])
			i += size
			if i < len(text) && text[i] == '\n' {
				i++
			}
			start = i
		default:
			i += size
		}
	}
	if start < len(text) {
		out = append(out, text[start:])
	}
	return out
}

func trimRight(s string) string { return strings.TrimRightFunc(s, unicode.IsSpace) }

// splitRow is a Markdown table row's cells, trimmed; `\|` is a literal bar inside a cell.
func splitRow(line string) []string {
	text := strings.TrimSpace(line)
	text = strings.TrimPrefix(text, "|")
	if strings.HasSuffix(text, "|") && !strings.HasSuffix(text, `\|`) {
		text = text[:len(text)-1]
	}
	var cells []string
	start := 0
	for i := 0; i < len(text); i++ {
		if text[i] == '|' && (i == 0 || text[i-1] != '\\') {
			cells = append(cells, text[start:i])
			start = i + 1
		}
	}
	cells = append(cells, text[start:])
	for i, cell := range cells {
		cells[i] = strings.ReplaceAll(strings.TrimSpace(cell), `\|`, "|")
	}
	return cells
}

func wordRune(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) }

// terms finds the listed terms in text, case ignored, where neither side touches a letter, a digit, _ or a hyphen
// ("fast" is found in "fast." but not in "faster" or "fast-track"). Each is returned once, lowercased, in the order of
// first appearance.
func terms(text string, list []string) []string {
	lower := strings.ToLower(text)
	if len(lower) != len(text) { // a character whose lowercase is another length: fall back to ASCII lowering
		lower = asciiLower(text)
	}
	var found []string
	seen := map[string]bool{}
	for i := 0; i < len(lower); {
		if i > 0 {
			if before, _ := utf8.DecodeLastRuneInString(lower[:i]); wordRune(before) || before == '-' {
				_, size := utf8.DecodeRuneInString(lower[i:])
				i += size
				continue
			}
		}
		matched := ""
		for _, term := range list {
			if !strings.HasPrefix(lower[i:], term) {
				continue
			}
			if after, _ := utf8.DecodeRuneInString(lower[i+len(term):]); i+len(term) < len(lower) && (wordRune(after) || after == '-') {
				continue
			}
			matched = term
			break
		}
		if matched == "" {
			_, size := utf8.DecodeRuneInString(lower[i:])
			i += size
			continue
		}
		if !seen[matched] {
			seen[matched] = true
			found = append(found, matched)
		}
		i += len(matched)
	}
	return found
}

func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}

// isNone reports whether a bullet says there is nothing ("None", "None.").
func isNone(text string) bool {
	return strings.ToLower(strings.TrimSpace(strings.TrimRight(text, "."))) == "none"
}
