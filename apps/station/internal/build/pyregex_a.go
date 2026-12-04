package build

// Python regular expressions that build.py builds at run time (glob_regex's, and fnmatch's for unittest discovery), made
// into Go's: the Python pattern is built exactly as Python builds it, then read the way Python's re parser reads it (its
// character sets above all: a "]" first is a literal, "a-z" a range, "\x" the character x) and written as Go's.

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"

	"mach/station/internal/pyjson"
)

// reEscape is Python's re.escape: the regex special characters and whitespace get a backslash.
func reEscape(s string) string {
	var b strings.Builder
	for _, r := range s {
		if strings.ContainsRune("()[]{}?*+-|^$\\.&~# \t\n\r\v\f", r) {
			b.WriteRune('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// goLiteral is one character as a Go pattern.
func goLiteral(r rune) string { return fmt.Sprintf(`\x{%x}`, r) }

// pyClassToGo reads the Python character set that starts at runes[i] ("[") as sre_parse does, and returns it as a Go class
// and the index after its "]". Python's errors (an unterminated set, a bad range) are errors.
func pyClassToGo(runes []rune, i int) (string, int, error) {
	i++ // past "["
	next := func() (string, bool) {
		if i >= len(runes) {
			return "", false
		}
		if runes[i] == '\\' && i+1 < len(runes) {
			i += 2
			return string(runes[i-2 : i]), true
		}
		i++
		return string(runes[i-1]), true
	}
	literal := func(token string) (rune, error) {
		r := []rune(token)
		if r[0] != '\\' {
			return r[0], nil
		}
		if len(r) < 2 {
			return 0, errors.New("re.error: bad escape (end of pattern)")
		}
		c := r[1]
		if c < 0x80 && (c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9') {
			// The escapes re.escape never writes; read as Python's simple ones where they are literals.
			switch c {
			case 'a':
				return 7, nil
			case 'b':
				return 8, nil
			case 'f':
				return 12, nil
			case 'n':
				return 10, nil
			case 'r':
				return 13, nil
			case 't':
				return 9, nil
			case 'v':
				return 11, nil
			}
			return 0, errors.New("re.error: bad escape \\" + string(c))
		}
		return c, nil
	}
	negate := false
	if i < len(runes) && runes[i] == '^' {
		negate = true
		i++
	}
	var items []string
	for {
		this, ok := next()
		if !ok {
			return "", i, errors.New("re.error: unterminated character set")
		}
		if this == "]" && len(items) > 0 {
			break
		}
		lo, err := literal(this)
		if err != nil {
			return "", i, err
		}
		if i < len(runes) && runes[i] == '-' {
			i++
			that, ok := next()
			if !ok {
				return "", i, errors.New("re.error: unterminated character set")
			}
			if that == "]" {
				items = append(items, goLiteral(lo), goLiteral('-'))
				break
			}
			hi, err := literal(that)
			if err != nil {
				return "", i, err
			}
			if hi < lo {
				return "", i, errors.New("re.error: bad character range " + this + "-" + that)
			}
			items = append(items, goLiteral(lo)+"-"+goLiteral(hi))
			continue
		}
		items = append(items, goLiteral(lo))
	}
	out := "["
	if negate {
		out += "^"
	}
	return out + strings.Join(items, "") + "]", i, nil
}

// globPyPattern is glob_regex's pattern as Python builds it.
func globPyPattern(pattern string) string {
	text := []rune(pyjson.Strip(pattern))
	if len(text) >= 2 && text[0] == '.' && text[1] == '/' {
		text = text[2:]
	}
	if len(text) > 0 && text[len(text)-1] == '/' {
		text = append(text, '*', '*')
	}
	var out strings.Builder
	at := func(index int, prefix string) bool { return strings.HasPrefix(string(text[index:]), prefix) }
	for index := 0; index < len(text); {
		if at(index, "**/") {
			out.WriteString("(?:.*/)?")
			index += 3
			continue
		}
		if at(index, "**") {
			out.WriteString(".*")
			index += 2
			continue
		}
		char := text[index]
		closeAt := -1
		if char == '[' {
			for k := index + 2; k < len(text); k++ {
				if text[k] == ']' {
					closeAt = k
					break
				}
			}
		}
		switch {
		case char == '*':
			out.WriteString("[^/]*")
		case char == '?':
			out.WriteString("[^/]")
		case closeAt > 0:
			body := string(text[index+1 : closeAt])
			negated := strings.HasPrefix(body, "!")
			if negated {
				body = body[1:]
			}
			out.WriteString("[")
			if negated {
				out.WriteString("^")
			}
			out.WriteString(strings.ReplaceAll(reEscape(body), `\-`, "-") + "]")
			index = closeAt + 1
			continue
		default:
			out.WriteString(reEscape(string(char)))
		}
		index++
	}
	return "^" + out.String() + "$"
}

// pyToGo writes a Python pattern of the forms glob_regex builds as Go's: ^ and $ (not MULTILINE), groups, ., * and ?, a
// backslash escape, and character sets.
func pyToGo(py string) (string, error) {
	runes := []rune(py)
	var out strings.Builder
	for i := 0; i < len(runes); {
		r := runes[i]
		switch r {
		case '\\':
			if i+1 >= len(runes) {
				return "", errors.New("re.error: bad escape (end of pattern)")
			}
			out.WriteString(goLiteral(runes[i+1]))
			i += 2
			continue
		case '[':
			class, next, err := pyClassToGo(runes, i)
			if err != nil {
				return "", err
			}
			out.WriteString(class)
			i = next
			continue
		case '^':
			out.WriteString(`\A`)
		case '$':
			out.WriteString(`(?:\n?\z)`)
		default:
			out.WriteRune(r)
		}
		i++
	}
	return out.String(), nil
}

var globCache sync.Map

// GlobRegex is glob_regex(pattern): a test file glob over paths relative to the checkout, as a Go regexp that matches
// (from the start) what Python's matches. A pattern Python's re refuses is that error.
func GlobRegex(pattern string) (*regexp.Regexp, error) {
	if cached, ok := globCache.Load(pattern); ok {
		return cached.(*regexp.Regexp), nil
	}
	goPattern, err := pyToGo(globPyPattern(pattern))
	if err != nil {
		return nil, err
	}
	compiled, err := regexp.Compile(goPattern)
	if err != nil {
		return nil, err
	}
	globCache.Store(pattern, compiled)
	return compiled, nil
}

// MatchesAny is matches_any(name, globs). A glob Python's re refuses raises, as there.
func MatchesAny(name string, globs []string) bool {
	for _, glob := range globs {
		compiled, err := GlobRegex(glob)
		if err != nil {
			Raise(err)
		}
		if loc := compiled.FindStringIndex(name); loc != nil && loc[0] == 0 {
			return true
		}
	}
	return false
}

var fnmatchCache sync.Map

// fnmatchCase is fnmatch.fnmatchcase(name, pattern), through fnmatch's own translation of the pattern.
func fnmatchCase(name, pattern string) bool {
	compiled, ok := fnmatchCache.Load(pattern)
	if !ok {
		goPattern, err := fnmatchTranslate(pattern)
		var re *regexp.Regexp
		if err == nil {
			re, err = regexp.Compile(goPattern)
		}
		if err != nil {
			Raise(err)
		}
		fnmatchCache.Store(pattern, re)
		compiled = re
	}
	return compiled.(*regexp.Regexp).MatchString(name)
}

// fnmatchTranslate is fnmatch.translate(pat) (3.15) as a Go pattern anchored at both ends.
func fnmatchTranslate(pattern string) (string, error) {
	pat := []rune(pattern)
	n := len(pat)
	var res []string
	for i := 0; i < n; {
		c := pat[i]
		i++
		switch c {
		case '*':
			res = append(res, ".*")
			for i < n && pat[i] == '*' {
				i++
			}
		case '?':
			res = append(res, ".")
		case '[':
			j := i
			if j < n && pat[j] == '!' {
				j++
			}
			if j < n && pat[j] == ']' {
				j++
			}
			for j < n && pat[j] != ']' {
				j++
			}
			if j >= n {
				res = append(res, goLiteral('['))
				continue
			}
			var stuff string
			if !strings.ContainsRune(string(pat[i:j]), '-') {
				stuff = strings.ReplaceAll(string(pat[i:j]), `\`, `\\`)
			} else {
				var chunks []string
				k := i + 1
				if pat[i] == '!' {
					k = i + 2
				}
				for {
					found := -1
					for m := k; m < j; m++ {
						if pat[m] == '-' {
							found = m
							break
						}
					}
					if found < 0 {
						break
					}
					chunks = append(chunks, string(pat[i:found]))
					i = found + 1
					k = found + 3
				}
				if chunk := string(pat[i:j]); chunk != "" {
					chunks = append(chunks, chunk)
				} else {
					chunks[len(chunks)-1] += "-"
				}
				for k := len(chunks) - 1; k > 0; k-- {
					prev, cur := []rune(chunks[k-1]), []rune(chunks[k])
					if prev[len(prev)-1] > cur[0] {
						chunks[k-1] = string(prev[:len(prev)-1]) + string(cur[1:])
						chunks = append(chunks[:k], chunks[k+1:]...)
					}
				}
				for m, s := range chunks {
					chunks[m] = strings.ReplaceAll(strings.ReplaceAll(s, `\`, `\\`), "-", `\-`)
				}
				stuff = strings.Join(chunks, "-")
			}
			i = j + 1
			switch {
			case stuff == "":
				res = append(res, `[^\x00-\x{10FFFF}]`) // (?!): never matches
			case stuff == "!":
				res = append(res, `(?s:.)`)
			default:
				var b strings.Builder
				for _, r := range stuff {
					if r == '&' || r == '~' || r == '|' {
						b.WriteRune('\\')
					}
					b.WriteRune(r)
				}
				stuff = b.String()
				if stuff[0] == '!' {
					stuff = "^" + stuff[1:]
				} else if stuff[0] == '^' || stuff[0] == '[' {
					stuff = `\` + stuff
				}
				class, _, err := pyClassToGo([]rune("["+stuff+"]"), 0)
				if err != nil {
					return "", err
				}
				res = append(res, class)
			}
		default:
			res = append(res, goLiteral(c))
		}
	}
	return `\A(?s:` + strings.Join(res, "") + `)\z`, nil
}
