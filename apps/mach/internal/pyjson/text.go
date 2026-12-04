package pyjson

// Python's str, where it differs from Go's strings: Unicode whitespace (str.isspace), str.splitlines, str.split() with
// no argument, strip, slicing and len by code point, bytes.decode("utf-8", errors="replace"), text-mode newlines, round()
// and int(str). Each is tested against Python itself (text_test.go).

import (
	"math"
	"os"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// SpaceClass is the inside of a regexp character class that matches exactly what IsSpace accepts: Python's \s in a str
// pattern. Use it as "[" + SpaceClass + "]" (or "[^" + SpaceClass + "...]") where the Python pattern has \s.
const SpaceClass = `\t\n\v\f\r\x1c-\x20\x{85}\x{a0}\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}`

// WordClass is the inside of a class matching Python's \w in a str pattern (str.isalnum() or "_"), as IsWord.
const WordClass = `\p{L}\p{N}_`

// DigitClass is Python's \d in a str pattern: any decimal digit (category Nd).
const DigitClass = `\p{Nd}`

// IsSpace is str.isspace() for one character, and re's \s.
func IsSpace(r rune) bool {
	switch {
	case r >= '\t' && r <= '\r', r >= 0x1c && r <= 0x20, r == 0x85, r == 0xa0, r == 0x1680,
		r >= 0x2000 && r <= 0x200a, r == 0x2028, r == 0x2029, r == 0x202f, r == 0x205f, r == 0x3000:
		return true
	}
	return false
}

// IsWord is re's \w for one character of a str: str.isalnum() or "_".
func IsWord(r rune) bool {
	return r == '_' || unicode.IsLetter(r) || unicode.IsNumber(r)
}

// Splitlines is str.splitlines(): \n, \r, \r\n, \v, \f, \x1c, \x1d, \x1e, \x85, U+2028 and U+2029 end a line; the ends
// are not kept, and a last line without an end is kept.
func Splitlines(s string) []string {
	lines := []string{}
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

// Split is str.split() with no argument: the words between runs of whitespace (never an empty one).
func Split(s string) []string {
	out := strings.FieldsFunc(s, IsSpace)
	if out == nil {
		out = []string{}
	}
	return out
}

// Strip, LStrip and RStrip are str.strip(), lstrip() and rstrip() with no argument.
func Strip(s string) string  { return strings.TrimFunc(s, IsSpace) }
func LStrip(s string) string { return strings.TrimLeftFunc(s, IsSpace) }
func RStrip(s string) string { return strings.TrimRightFunc(s, IsSpace) }

// StripChars is str.strip(chars): every character in chars taken off both ends.
func StripChars(s, chars string) string {
	return strings.Trim(s, chars)
}

// Len is len(s) for a str: its code points.
func Len(s string) int { return utf8.RuneCountInString(s) }

// Slice is s[start:end] for a str, by code point, with Python's rules for negative and out-of-range bounds. Use
// Slice(s, 0, n) for s[:n] and Slice(s, n, Len(s)) for s[n:]; End stands for an omitted end.
func Slice(s string, start, end int) string {
	n := Len(s)
	fix := func(i int) int {
		if i < 0 {
			i += n
			if i < 0 {
				i = 0
			}
		}
		if i > n {
			i = n
		}
		return i
	}
	start, end = fix(start), fix(end)
	if start >= end {
		return ""
	}
	if n == len(s) { // ASCII: bytes are code points
		return s[start:end]
	}
	from, to, count := len(s), len(s), 0
	for i := range s {
		if count == start {
			from = i
		}
		if count == end {
			to = i
			break
		}
		count++
	}
	return s[from:to]
}

// End is "to the end" for Slice: Slice(s, 3, End) is s[3:].
const End = math.MaxInt

// DecodeReplace is bytes.decode("utf-8", errors="replace"): each maximal ill-formed subpart becomes one U+FFFD.
func DecodeReplace(b []byte) string {
	if utf8.Valid(b) {
		return string(b)
	}
	var out strings.Builder
	for i := 0; i < len(b); {
		r, w := utf8.DecodeRune(b[i:])
		if r != utf8.RuneError || w > 1 {
			out.WriteRune(r)
			i += w
			continue
		}
		out.WriteRune(utf8.RuneError)
		i += illFormedLength(b[i:])
	}
	return out.String()
}

// illFormedLength is how many bytes Python's decoder swallows into one U+FFFD at the start of b.
func illFormedLength(b []byte) int {
	c := b[0]
	var need int
	lo, hi := byte(0x80), byte(0xbf)
	switch {
	case c >= 0xc2 && c <= 0xdf:
		need = 1
	case c == 0xe0:
		need, lo = 2, 0xa0
	case c >= 0xe1 && c <= 0xec, c == 0xee, c == 0xef:
		need = 2
	case c == 0xed:
		need, hi = 2, 0x9f
	case c == 0xf0:
		need, lo = 3, 0x90
	case c >= 0xf1 && c <= 0xf3:
		need = 3
	case c == 0xf4:
		need, hi = 3, 0x8f
	default:
		return 1
	}
	n := 1
	for k := 0; k < need && n < len(b); k++ {
		if b[n] < lo || b[n] > hi {
			break
		}
		n++
		lo, hi = 0x80, 0xbf
	}
	return n
}

// UniversalNewlines is what Python's text mode does to what it reads (open(), read_text(), subprocess with text=True):
// "\r\n" and a lone "\r" become "\n".
func UniversalNewlines(s string) string {
	if !strings.Contains(s, "\r") {
		return s
	}
	return strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
}

// DecodeError is Python's UnicodeDecodeError (a ValueError): a file read as UTF-8 that is not.
type DecodeError struct{ Path string }

func (e *DecodeError) Error() string  { return "'utf-8' codec can't decode the bytes of " + e.Path }
func (e *DecodeError) PyName() string { return "UnicodeDecodeError" }

// ReadText is Path.read_text(encoding="utf-8"): the file's text with universal newlines. The error is the *os.PathError
// Python raises as OSError, or a *DecodeError where the bytes are not UTF-8 (UnicodeDecodeError, a ValueError).
func ReadText(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	if !utf8.Valid(data) {
		return "", &DecodeError{Path: path}
	}
	return UniversalNewlines(string(data)), nil
}

// Round is Python's round(x, ndigits) for a float: the exact binary value rounded to ndigits decimals, an exact tie to
// even (strconv rounds the same way). ndigits may be negative, as in round(1234.5, -2).
func Round(x float64, ndigits int) float64 {
	if math.IsNaN(x) || math.IsInf(x, 0) {
		return x
	}
	if ndigits >= 0 {
		out, err := strconv.ParseFloat(strconv.FormatFloat(x, 'f', ndigits, 64), 64)
		if err != nil {
			return x
		}
		return out
	}
	scale := math.Pow(10, float64(-ndigits))
	y := x / scale
	r := math.RoundToEven(y)
	if math.Abs(y-math.Trunc(y)) != 0.5 {
		r = math.Round(y)
	}
	return float64(r) * scale
}

// RoundInt is Python's round(x) with no ndigits: the nearest whole number, an exact half to even, as an int.
func RoundInt(x float64) int64 { return int64(math.RoundToEven(x)) }

// ParseInt is Python's int(s) for a str (argparse's type=int): surrounding whitespace allowed, an optional sign, decimal
// digits of any script, single underscores between digits. ok is false where Python raises ValueError.
func ParseInt(s string) (int64, bool) {
	s = Strip(s)
	neg := false
	if s != "" && (s[0] == '+' || s[0] == '-') {
		neg = s[0] == '-'
		s = s[1:]
	}
	if s == "" {
		return 0, false
	}
	var digits strings.Builder
	prevUnderscore := true // a leading underscore is refused
	for _, r := range s {
		if r == '_' {
			if prevUnderscore {
				return 0, false
			}
			prevUnderscore = true
			continue
		}
		if !unicode.Is(unicode.Nd, r) {
			return 0, false
		}
		digits.WriteByte(byte('0' + digitValue(r)))
		prevUnderscore = false
	}
	if prevUnderscore {
		return 0, false
	}
	value, err := strconv.ParseInt(digits.String(), 10, 64)
	if err != nil {
		return 0, false
	}
	if neg {
		value = -value
	}
	return value, true
}

// digitValue is unicodedata.decimal(r): Nd digits come in runs of ten, 0 to 9, and runs that touch (the mathematical
// digits) start where the one before ends, so the value is the distance from the start of the whole region, modulo ten.
func digitValue(r rune) int {
	start := r
	for unicode.Is(unicode.Nd, start-1) {
		start--
	}
	return int(r-start) % 10
}
