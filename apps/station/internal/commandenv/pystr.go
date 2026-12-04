package commandenv

// Python's own behaviour, where command_env.py leans on it: pathlib's PurePosixPath, os.path.realpath,
// os.path.expanduser, tempfile.gettempdir, str.splitlines, str.split(), reading a file in text mode
// with errors="replace", and re's Unicode \s, \b and IGNORECASE (which Go's regexp does not share).

import (
	"crypto/rand"
	"encoding/hex"
	"os"
	"os/user"
	"regexp"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

// ---------------------------------------------------------------- pathlib

// ppath is str(PurePosixPath(s)): "." for "", repeated slashes and "." parts dropped, ".." kept,
// a trailing slash taken off, exactly two leading slashes kept as they are.
func ppath(s string) string {
	root := ""
	if strings.HasPrefix(s, "/") {
		root = "/"
		if strings.HasPrefix(s, "//") && !strings.HasPrefix(s, "///") {
			root = "//"
		}
	}
	var parts []string
	for _, part := range strings.Split(s, "/") {
		if part != "" && part != "." {
			parts = append(parts, part)
		}
	}
	out := root + strings.Join(parts, "/")
	if out == "" {
		return "."
	}
	return out
}

// pjoin is Path(base) / part / ...: an absolute part starts again from itself.
func pjoin(base string, parts ...string) string {
	out := ppath(base) // Path("") is "."
	for _, part := range parts {
		if strings.HasPrefix(part, "/") {
			out = part
		} else {
			out = out + "/" + part
		}
	}
	return ppath(out)
}

// pparts is Path(p).parts.
func pparts(p string) []string {
	p = ppath(p)
	var parts []string
	rest := p
	if strings.HasPrefix(p, "//") {
		parts, rest = append(parts, "//"), p[2:]
	} else if strings.HasPrefix(p, "/") {
		parts, rest = append(parts, "/"), p[1:]
	}
	if rest == "." && len(parts) == 0 {
		return nil
	}
	for _, part := range strings.Split(rest, "/") {
		if part != "" {
			parts = append(parts, part)
		}
	}
	return parts
}

// pparent is Path(p).parent.
func pparent(p string) string {
	parts := pparts(p)
	if len(parts) == 0 {
		return "."
	}
	if len(parts) == 1 {
		if parts[0] == "/" || parts[0] == "//" {
			return parts[0]
		}
		return "."
	}
	return joinParts(parts[:len(parts)-1])
}

func joinParts(parts []string) string {
	if len(parts) == 0 {
		return "."
	}
	if parts[0] == "/" || parts[0] == "//" {
		return parts[0] + strings.Join(parts[1:], "/")
	}
	return strings.Join(parts, "/")
}

// pname is Path(p).name.
func pname(p string) string {
	parts := pparts(p)
	if len(parts) == 0 {
		return ""
	}
	last := parts[len(parts)-1]
	if last == "/" || last == "//" {
		return ""
	}
	return last
}

// relativeTo is Path(p).relative_to(base).as_posix(), with false where Python raises ValueError.
func relativeTo(p, base string) (string, bool) {
	pp, bp := pparts(p), pparts(base)
	if len(bp) > len(pp) {
		return "", false
	}
	for i := range bp {
		if pp[i] != bp[i] {
			return "", false
		}
	}
	return joinParts(pp[len(bp):]), true
}

func isAbs(p string) bool { return strings.HasPrefix(p, "/") }

// ---------------------------------------------------------------- os.path

// normpath is os.path.normpath (posixpath).
func normpath(p string) string {
	if p == "" {
		return "."
	}
	initial := 0
	if strings.HasPrefix(p, "/") {
		initial = 1
		if strings.HasPrefix(p, "//") && !strings.HasPrefix(p, "///") {
			initial = 2
		}
	}
	var out []string
	for _, comp := range strings.Split(p, "/") {
		if comp == "" || comp == "." {
			continue
		}
		if comp != ".." || (initial == 0 && len(out) == 0) || (len(out) > 0 && out[len(out)-1] == "..") {
			out = append(out, comp)
		} else if len(out) > 0 {
			out = out[:len(out)-1]
		}
	}
	s := strings.Repeat("/", initial) + strings.Join(out, "/")
	if s == "" {
		return "."
	}
	return s
}

// abspath is os.path.abspath.
func abspath(p string) string {
	if !isAbs(p) {
		cwd, err := os.Getwd()
		if err == nil {
			if strings.HasSuffix(cwd, "/") {
				p = cwd + p
			} else {
				p = cwd + "/" + p
			}
		}
	}
	return normpath(p)
}

// realpath is os.path.realpath (strict=False), as Python 3.15 resolves it: link by link, a part that
// cannot be read taken as written, a loop left where it starts.
func realpath(filename string) string {
	const sep = "/"
	trimmed := strings.TrimRight(filename, sep)
	split := strings.Split(trimmed, sep)
	type item struct {
		name   string
		marker bool
	}
	rest := make([]item, 0, len(split))
	for i := len(split) - 1; i >= 0; i-- {
		rest = append(rest, item{name: split[i]})
	}
	partCount := len(split)
	path := sep
	if !strings.HasPrefix(filename, sep) {
		cwd, err := os.Getwd()
		if err != nil {
			cwd = "."
		}
		path = cwd
	}
	seen := map[string]*string{}
	pop := func() item {
		it := rest[len(rest)-1]
		rest = rest[:len(rest)-1]
		return it
	}
	for partCount > 0 {
		it := pop()
		if it.marker {
			link := pop()
			resolved := path
			seen[link.name] = &resolved
			continue
		}
		name := it.name
		partCount--
		if name == "" || name == "." {
			continue
		}
		if name == ".." {
			i := strings.LastIndex(path, sep)
			path = path[:i]
			if path == "" {
				path = sep
			}
			continue
		}
		newpath := path + sep + name
		if path == sep {
			newpath = path + name
		}
		info, err := os.Lstat(newpath)
		if err != nil {
			path = newpath
			continue
		}
		if info.Mode()&os.ModeSymlink == 0 {
			path = newpath
			continue
		}
		if cached, ok := seen[newpath]; ok {
			if cached != nil {
				path = *cached
				continue
			}
			path = newpath
			continue
		}
		target, err := os.Readlink(newpath)
		if err != nil {
			path = newpath
			continue
		}
		if strings.HasPrefix(target, sep) {
			path = sep
		}
		seen[newpath] = nil
		rest = append(rest, item{name: newpath}, item{marker: true})
		tparts := strings.Split(target, sep)
		for i := len(tparts) - 1; i >= 0; i-- {
			rest = append(rest, item{name: tparts[i]})
		}
		partCount += len(tparts)
	}
	return path
}

// expandHome is os.path.expanduser("~"), which reads the process's own HOME (never a given env).
func expandHome() string {
	userhome, ok := os.LookupEnv("HOME")
	if !ok {
		u, err := user.Current()
		if err != nil {
			return "~"
		}
		userhome = u.HomeDir
	}
	userhome = strings.TrimRight(userhome, "/")
	if userhome == "" {
		return "/"
	}
	return userhome
}

var tempdirOnce struct {
	sync.Once
	dir string
}

// gettempdir is tempfile.gettempdir(): the first of $TMPDIR, $TEMP, $TMP, /tmp, /var/tmp, /usr/tmp and
// the working folder where a file can really be made, worked out once per run.
func gettempdir() string {
	tempdirOnce.Do(func() {
		var dirs []string
		for _, name := range []string{"TMPDIR", "TEMP", "TMP"} {
			if v := os.Getenv(name); v != "" {
				dirs = append(dirs, v)
			}
		}
		dirs = append(dirs, "/tmp", "/var/tmp", "/usr/tmp")
		if cwd, err := os.Getwd(); err == nil {
			dirs = append(dirs, cwd)
		} else {
			dirs = append(dirs, ".")
		}
		for _, dir := range dirs {
			if dir != "." {
				dir = abspath(dir)
			}
			for seq := 0; seq < 10000; seq++ {
				b := make([]byte, 6)
				_, _ = rand.Read(b)
				name := dir + "/" + hex.EncodeToString(b)[:8]
				f, err := os.OpenFile(name, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
				if err == nil {
					_, _ = f.Write([]byte("blat"))
					f.Close()
					os.Remove(name)
					tempdirOnce.dir = dir
					return
				}
				if os.IsExist(err) {
					continue
				}
				break
			}
		}
		tempdirOnce.dir = os.TempDir() // Python raises here; nothing on this machine can be written anyway
	})
	return tempdirOnce.dir
}

// ---------------------------------------------------------------- str

// isSpace is str.isspace() for one character (and re's \s in a str pattern).
func isSpace(r rune) bool {
	switch {
	case r >= '\t' && r <= '\r', r >= 0x1c && r <= 0x20, r == 0x85, r == 0xa0, r == 0x1680,
		r >= 0x2000 && r <= 0x200a, r == 0x2028, r == 0x2029, r == 0x202f, r == 0x205f, r == 0x3000:
		return true
	}
	return false
}

// pySpaceClass is the inside of a regexp class matching exactly isSpace.
const pySpaceClass = `\t\n\v\f\r\x1c-\x20\x{85}\x{a0}\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}`

// isWord is re's \w for a str pattern: str.isalnum() or "_".
func isWord(r rune) bool {
	return r == '_' || unicode.IsLetter(r) || unicode.IsNumber(r)
}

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

// fields is str.split() with no argument.
func fields(s string) []string { return strings.FieldsFunc(s, isSpace) }

// lstrip is str.lstrip().
func lstrip(s string) string { return strings.TrimLeftFunc(s, isSpace) }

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

// decodeReplace is bytes.decode("utf-8", errors="replace"): each maximal ill-formed subpart becomes one U+FFFD.
func decodeReplace(b []byte) string {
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

// readText is Path.read_text(encoding="utf-8", errors=...), false where Python raises OSError or (strict
// decoding) UnicodeDecodeError. With replace, ill-formed bytes become U+FFFD. Text mode turns \r\n and \r into \n.
func readText(path string, replace bool) (string, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", false
	}
	var text string
	if replace {
		text = decodeReplace(data)
	} else {
		if !utf8.Valid(data) {
			return "", false
		}
		text = string(data)
	}
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	return text, true
}

// ---------------------------------------------------------------- re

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
