package landing

import (
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"mach/station/internal/pyjson"
)

// Python's str, re and pathlib, where they differ from Go's.

// space is Python's \s inside a character class (str.isspace()).
const space = `\t\n\v\f\r \x1c-\x1f\x85\xa0\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}`

// word is Python's \w inside a character class (str.isalnum() or "_").
const word = `\p{L}\p{N}_`

func pyIsSpace(r rune) bool { return (r >= 0x1c && r <= 0x1f) || unicode.IsSpace(r) }

func isWord(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsNumber(r) }

func pyStrip(s string) string { return strings.TrimFunc(s, pyIsSpace) }

func pyFields(s string) []string { return strings.FieldsFunc(s, pyIsSpace) }

// pySplitlines is str.splitlines().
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

// head is s[:n] on a str (code points).
func head(s string, n int) string {
	count := 0
	for i := range s {
		if count == n {
			return s[:i]
		}
		count++
	}
	return s
}

// tail is s[-n:] on a str (code points).
func tail(s string, n int) string {
	count := utf8.RuneCountInString(s)
	if count <= n {
		return s
	}
	skip := count - n
	for i := range s {
		if skip == 0 {
			return s[i:]
		}
		skip--
	}
	return ""
}

// pyLower is str.lower(): Go's simple mapping, with Python's two full mappings that differ from it (U+0130 becomes "i̇", and
// a capital sigma at the end of a word becomes "ς"). Cased and case-ignorable are read from Go's Unicode tables.
func pyLower(s string) string {
	runes := []rune(s)
	var b strings.Builder
	for i, r := range runes {
		switch r {
		case 0x130:
			b.WriteString("i̇")
		case 0x3a3:
			if finalSigma(runes, i) {
				b.WriteRune(0x3c2)
			} else {
				b.WriteRune(0x3c3)
			}
		default:
			b.WriteRune(unicode.ToLower(r))
		}
	}
	return b.String()
}

func cased(r rune) bool {
	return unicode.IsUpper(r) || unicode.IsLower(r) || unicode.IsTitle(r) || unicode.Is(unicode.Other_Lowercase, r) || unicode.Is(unicode.Other_Uppercase, r)
}

func caseIgnorable(r rune) bool {
	switch r {
	case '\'', '.', ':', 0xb7, 0x387, 0x55f, 0x5f4, 0x2018, 0x2019, 0x2024, 0x2027, 0xfe13, 0xfe52, 0xfe55, 0xff07, 0xff0e, 0xff1a:
		return true
	}
	return unicode.In(r, unicode.Mn, unicode.Me, unicode.Cf, unicode.Lm, unicode.Sk)
}

func finalSigma(runes []rune, i int) bool {
	j := i - 1
	for j >= 0 && caseIgnorable(runes[j]) {
		j--
	}
	if j < 0 || !cased(runes[j]) {
		return false
	}
	k := i + 1
	for k < len(runes) && caseIgnorable(runes[k]) {
		k++
	}
	return k == len(runes) || !cased(runes[k])
}

func str(v any) string { return pyjson.PyStr(v) }

// ---- pathlib

// purePath is str(Path(p)): repeated slashes and "." parts dropped, no trailing slash ("..", unlike filepath.Clean, kept).
func purePath(p string) string {
	if p == "" {
		return "."
	}
	lead := ""
	switch {
	case strings.HasPrefix(p, "//") && !strings.HasPrefix(p, "///"):
		lead = "//"
	case strings.HasPrefix(p, "/"):
		lead = "/"
	}
	var parts []string
	for _, part := range strings.Split(p, "/") {
		if part != "" && part != "." {
			parts = append(parts, part)
		}
	}
	out := lead + strings.Join(parts, "/")
	if out == "" {
		return "."
	}
	return out
}

// join is Path(a) / b.
func join(a string, b ...string) string {
	out := a
	for _, part := range b {
		if strings.HasPrefix(part, "/") {
			out = part
		} else {
			out = out + "/" + part
		}
	}
	return purePath(out)
}

func isAbs(p string) bool { return strings.HasPrefix(p, "/") }

// name is Path(p).name.
func name(p string) string {
	p = purePath(p)
	if p == "/" || p == "//" || p == "." {
		return ""
	}
	return p[strings.LastIndex(p, "/")+1:]
}

// parent is Path(p).parent.
func parent(p string) string {
	p = purePath(p)
	i := strings.LastIndex(p, "/")
	switch {
	case p == "/" || p == "//":
		return p
	case i < 0:
		return "."
	case i == 0:
		return "/"
	case i == 1 && strings.HasPrefix(p, "//"):
		return "//"
	}
	return p[:i]
}

// parents is Path(p).parents, nearest first.
func parents(p string) []string {
	var out []string
	for at := purePath(p); ; {
		up := parent(at)
		if up == at {
			return out
		}
		out = append(out, up)
		at = up
	}
}

// resolve is str(Path(p).resolve()) (strict=False): symlinks resolved as far as the path exists, the rest kept as written.
func resolve(p string) string {
	if !isAbs(p) {
		if cwd, err := os.Getwd(); err == nil {
			p = cwd + "/" + p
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

// exists is Path.exists() (follows symlinks).
func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func isFile(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.Mode().IsRegular()
}

func isDir(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.IsDir()
}

func isSymlink(p string) bool {
	info, err := os.Lstat(p)
	return err == nil && info.Mode()&os.ModeSymlink != 0
}

// rmtree is shutil.rmtree(p, ignore_errors=True): a symlink is refused (and the refusal ignored), so it is left alone.
func rmtree(p string) {
	if isSymlink(p) {
		return
	}
	_ = os.RemoveAll(p)
}
