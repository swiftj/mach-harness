package adr

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"mach/internal/refusal"
)

func fail(code, message string) *refusal.Refusal { return refusal.New(code, message) }

// cut is s cut to n characters.
func cut(s string, n int) string {
	i := 0
	for at := range s {
		if i == n {
			return s[:at]
		}
		i++
	}
	return s
}

func contains(list []string, s string) bool { return slices.Contains(list, s) }

func sortStrings(s []string) { slices.Sort(s) }

// Bounded is text people wrote, made inert for a model: control characters other than newline and tab removed, and
// cut at limit characters with a line saying so.
func Bounded(text string, limit int) string {
	clean := strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' || (r >= 32 && r != 127 && !(r >= 0x80 && r < 0xA0)) {
			return r
		}
		return -1
	}, text)
	if len([]rune(clean)) <= limit {
		return clean
	}
	return cut(clean, limit) + fmt.Sprintf("\n[cut here: the ADR is longer than %d characters; read the rest in its file]", limit)
}

// Words are a text's lowercase words and hyphen-joined pairs of words, sorted, each once: what a topic is matched
// against.
func Words(text string) []string {
	found := wordRE.FindAllString(strings.ToLower(text), -1)
	var plain []string
	for _, token := range found {
		plain = append(plain, strings.Split(token, "-")...)
	}
	set := map[string]bool{}
	for _, w := range found {
		set[w] = true
	}
	for _, w := range plain {
		set[w] = true
	}
	for i := 0; i+1 < len(plain); i++ {
		set[plain[i]+"-"+plain[i+1]] = true
	}
	out := make([]string, 0, len(set))
	for w := range set {
		out = append(out, w)
	}
	slices.Sort(out)
	return out
}

// GlobProblem is why a path glob cannot be used, or "".
func GlobProblem(pattern string) string {
	switch {
	case pattern == "" || strings.HasPrefix(pattern, "/") || strings.HasPrefix(pattern, "~") || strings.Contains(pattern, `\`):
		return "a path glob is relative to the repository root, such as src/api/**"
	case slices.ContainsFunc(strings.Split(pattern, "/"), func(p string) bool { return p == "." || p == ".." }):
		return "a path glob may not use '.' or '..'"
	case strings.ContainsAny(pattern, "[]{}!"):
		return "a path glob uses only *, ** and ?"
	}
	return ""
}

// globRegexp: `**` crosses folders, `*` and `?` stay within one; a pattern ending in '/' or naming a folder covers what
// is in it.
func globRegexp(pattern string) *regexp.Regexp {
	pattern = strings.TrimSuffix(pattern, "/")
	var b strings.Builder
	for i := 0; i < len(pattern); {
		switch {
		case strings.HasPrefix(pattern[i:], "**/"):
			b.WriteString("(?:.*/)?")
			i += 3
		case strings.HasPrefix(pattern[i:], "**"):
			b.WriteString(".*")
			i += 2
		case pattern[i] == '*':
			b.WriteString("[^/]*")
			i++
		case pattern[i] == '?':
			b.WriteString("[^/]")
			i++
		default:
			r, size := utf8.DecodeRuneInString(pattern[i:])
			b.WriteString(regexp.QuoteMeta(string(r)))
			i += size
		}
	}
	return regexp.MustCompile("^(?s:" + b.String() + ")(?:/.*)?$")
}

// GlobMatch reports whether a repository path matches a path glob of an applies-to item.
func GlobMatch(pattern, path string) bool {
	path = strings.TrimPrefix(path, "./")
	return GlobProblem(pattern) == "" && globRegexp(pattern).MatchString(path)
}

// isWord is Python's \w: a letter, a digit or '_'.
func isWord(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsNumber(r) }

var (
	urlRE      = regexp.MustCompile(`\b[a-z][a-z0-9+.-]*://\S+`)
	fileNameRE = regexp.MustCompile(`^(?:[\p{L}\p{N}_.-]+/)*[\p{L}\p{N}_.-]*\.[A-Za-z][A-Za-z0-9]{0,7}$`)
	pathNameRE = regexp.MustCompile(`^(?:[\p{L}\p{N}_.-]+/)+[\p{L}\p{N}_.-]+$`)
	versionRE  = regexp.MustCompile(`^(?:[\d.]+|v?\d+(?:\.\d+)+[\p{L}\p{N}_]*)$`)
)

// NamedFiles are the file names a text writes out (biome.json, src/db/schema.sql), in the order met, each once, at
// most 400. Web addresses and version numbers are left out. Only what the text names: nothing is guessed.
func NamedFiles(text string) []string {
	plain := []rune(urlRE.ReplaceAllString(text, " "))
	inRun := func(r rune) bool { return isWord(r) || r == '.' || r == '/' || r == '-' }
	found := []string{}
	for i := 0; i < len(plain); {
		if !inRun(plain[i]) {
			i++
			continue
		}
		j := i
		for j < len(plain) && inRun(plain[j]) {
			j++
		}
		// A name starts where a run of name characters starts, and ends where the run ends or at a '.' within it (a
		// sentence's full stop): the longest such prefix that is a file name, else the longest that is a path.
		if name := longestName(string(plain[i:j])); name != "" {
			name = strings.Trim(name, ".")
			name = strings.TrimPrefix(name, "./")
			if name != "" && !versionRE.MatchString(name) && !slices.Contains(found, name) {
				found = append(found, name)
			}
		}
		i = j
	}
	if len(found) > 400 {
		found = found[:400]
	}
	return found
}

func longestName(run string) string {
	for _, re := range []*regexp.Regexp{fileNameRE, pathNameRE} {
		for end := len(run); end > 0; end-- {
			if end < len(run) && run[end] != '.' {
				continue
			}
			if re.MatchString(run[:end]) {
				return run[:end]
			}
		}
	}
	return ""
}

// lines is text split into lines as a reader of Markdown sees them: "\n", "\r\n" or "\r" end a line, and a final line
// ending adds no empty line.
func lines(text string) []string {
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	if text == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(text, "\n"), "\n")
}
