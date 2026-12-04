// Package dependencies is the intent station's dependencies.py (skills/intent/scripts/dependencies.py), the part the build
// station's `install` reaches: the packages a plan's '## Dependencies' section gives a task (Declared), the package managers
// a folder shows it uses (Detect), and the command that adds the packages (Command).
//
// Python's re works on Unicode text: \s, \d and \w there match far more than Go's ASCII classes, and `$` also matches
// before a final newline. The patterns below spell Python's classes out (pyS, pyD, pyW) so they match the same strings.
package dependencies

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
)

const Section = "dependencies"

// Python's \s (str.isspace), \d (Unicode decimal digits) and \w (str.isalnum or _), for use inside a character class.
const (
	pyS = `\t\n\x0b\x0c\r\x1c-\x1f \x{85}\x{a0}\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}`
	pyD = `\p{Nd}`
	pyW = `\p{L}\p{N}_`
)

func py(pattern string) *regexp.Regexp {
	pattern = strings.NewReplacer(`\s`, "["+pyS+"]", `\d`, pyD, `[\w`, "["+pyW, `\w`, "["+pyW+"]").Replace(pattern)
	return regexp.MustCompile(pattern)
}

var (
	lineRE = py("^\\s*[-*+]\\s+((?:R\\d+-)?T\\d+)\\s*:\\s*`([^`]+)`\\s*(?:\\(([^()]*)\\))?\\s*\\.?\\s*$")
	// NONE_RE `^\s*[-*+]\s+None\b` (IGNORECASE): the \b is checked by hand against Python's \w.
	nonePrefixRE = py(`^\s*[-*+]\s+(?i:none)`)
	nameRE       = py(`^(?:@[A-Za-z0-9][\w.-]*/)?[A-Za-z0-9][\w.~-]*(?:/[A-Za-z0-9][\w.~-]*)*(?:\[[\w,.-]+\])?$`)
	versionRE    = py(`^v?\d+(?:\.\d+)*(?:[-+.]?[0-9A-Za-z][0-9A-Za-z.+-]*)?$`)
	wildcardRE   = regexp.MustCompile(`(?:^|[.-])[xX*](?:[.-]|$)`)
	folderRE     = py(`^[\w.+-]+(?:/[\w.+-]+)*$`)
	headingRE    = py(`^##\s+(.+?)\s*$`)
)

// Manager is one row of MANAGERS. Dev is nil where the manager has no development dependencies (Python's None); Records is
// false for a manager that changes no file (pip).
type Manager struct {
	Lockfiles, Manifests, Command, Dev []string
	Spec                               string
	Records                            bool
}

var Managers = map[string]Manager{
	"pnpm":   {Lockfiles: []string{"pnpm-lock.yaml"}, Manifests: []string{}, Command: []string{"pnpm", "add", "--save-exact"}, Dev: []string{"--save-dev"}, Spec: "{name}@{version}", Records: true},
	"yarn":   {Lockfiles: []string{"yarn.lock"}, Manifests: []string{}, Command: []string{"yarn", "add", "--exact"}, Dev: []string{"--dev"}, Spec: "{name}@{version}", Records: true},
	"bun":    {Lockfiles: []string{"bun.lockb", "bun.lock"}, Manifests: []string{}, Command: []string{"bun", "add", "--exact"}, Dev: []string{"--dev"}, Spec: "{name}@{version}", Records: true},
	"npm":    {Lockfiles: []string{"package-lock.json", "npm-shrinkwrap.json"}, Manifests: []string{"package.json"}, Command: []string{"npm", "install", "--save-exact"}, Dev: []string{"--save-dev"}, Spec: "{name}@{version}", Records: true},
	"uv":     {Lockfiles: []string{"uv.lock"}, Manifests: []string{}, Command: []string{"uv", "add"}, Dev: []string{"--dev"}, Spec: "{name}=={version}", Records: true},
	"poetry": {Lockfiles: []string{"poetry.lock"}, Manifests: []string{}, Command: []string{"poetry", "add"}, Dev: []string{"--group", "dev"}, Spec: "{name}=={version}", Records: true},
	"go":     {Lockfiles: []string{"go.sum"}, Manifests: []string{"go.mod"}, Command: []string{"go", "get"}, Dev: nil, Spec: "{name}@{version}", Records: true},
	"cargo":  {Lockfiles: []string{"Cargo.lock"}, Manifests: []string{"Cargo.toml"}, Command: []string{"cargo", "add"}, Dev: []string{"--dev"}, Spec: "{name}@={version}", Records: true},
	"pip": {Lockfiles: []string{}, Manifests: []string{"requirements.txt", "pyproject.toml", "setup.py", "setup.cfg"},
		Command: []string{"python3", "-m", "pip", "install"}, Dev: []string{}, Spec: "{name}=={version}", Records: false},
}

var Ecosystem = map[string]string{"pnpm": "JavaScript", "yarn": "JavaScript", "bun": "JavaScript", "npm": "JavaScript", "uv": "Python", "poetry": "Python",
	"pip": "Python", "go": "Go", "cargo": "Rust"}

var Order = []string{"pnpm", "yarn", "bun", "npm", "uv", "poetry", "pip", "go", "cargo"}

// Entry is one declared package: dependencies.py's entry dict. Manager "" is None.
type Entry struct {
	Task, Name, Version string
	Dev                 bool
	Manager             string
	Folder              string
	Line                int
}

// ---- Python's text rules ----

func isSpace(r rune) bool {
	return r == 0x1c || r == 0x1d || r == 0x1e || r == 0x1f || unicode.IsSpace(r)
}

func strip(s string) string { return strings.TrimFunc(s, isSpace) }

func isWord(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsNumber(r) }

// splitLines is str.splitlines().
func splitLines(text string) []string {
	var out []string
	r := []rune(text)
	start := 0
	for i := 0; i < len(r); i++ {
		switch r[i] {
		case '\n', '\x0b', '\x0c', '\x1c', '\x1d', '\x1e', 0x85, 0x2028, 0x2029:
			out = append(out, string(r[start:i]))
			start = i + 1
		case '\r':
			out = append(out, string(r[start:i]))
			if i+1 < len(r) && r[i+1] == '\n' {
				i++
			}
			start = i + 1
		}
	}
	if start < len(r) {
		out = append(out, string(r[start:]))
	}
	return out
}

// match is re.match for a pattern ending in `$`, which in Python also matches before one final newline.
func match(re *regexp.Regexp, s string) []string {
	if m := re.FindStringSubmatch(s); m != nil {
		return m
	}
	if strings.HasSuffix(s, "\n") {
		return re.FindStringSubmatch(s[:len(s)-1])
	}
	return nil
}

type numbered struct {
	number int
	line   string
}

// sectionLines is dependencies.section_lines: (line number, line) of a `## <name>` section, without its HTML comments.
func sectionLines(text, name string) []numbered {
	var found []numbered
	inside, comment := false, false
	for i, line := range splitLines(text) {
		if heading := headingRE.FindStringSubmatch(line); heading != nil {
			inside = strings.ToLower(strip(heading[1])) == name
			continue
		}
		if !inside {
			continue
		}
		if comment {
			if strings.Contains(line, "-->") {
				comment = false
			}
			continue
		}
		if strings.HasPrefix(strip(line), "<!--") {
			comment = !strings.Contains(line, "-->")
			continue
		}
		found = append(found, numbered{i + 1, line})
	}
	return found
}

// SplitSpec is dependencies.split_spec: name and version from `name@version` (a scoped npm name keeps its leading @) or
// `name==version`.
func SplitSpec(spec string) (string, string) {
	spec = strip(spec)
	if name, version, ok := strings.Cut(spec, "=="); ok {
		return strip(name), strip(version)
	}
	at := strings.LastIndex(spec, "@")
	if at <= 0 {
		return spec, ""
	}
	return strip(spec[:at]), strip(spec[at+1:])
}

func versionProblem(version string) string {
	if version == "" {
		return "names no version"
	}
	lower := strings.ToLower(version)
	if match(versionRE, version) == nil || wildcardRE.MatchString(version) || lower == "latest" || lower == "next" || lower == "stable" {
		return "'" + version + "' is not one exact version (a range, a wildcard or a tag lets the install choose)"
	}
	return ""
}

func isNone(line string) bool {
	m := nonePrefixRE.FindStringIndex(line)
	if m == nil {
		return false
	}
	rest := []rune(line[m[1]:])
	return len(rest) == 0 || !isWord(rest[0])
}

func runes(s string, from int) string {
	r := []rune(s)
	if from >= len(r) {
		return ""
	}
	return string(r[from:])
}

// Parse is dependencies.parse: the plan's declared dependencies, in order, and what is wrong with the section.
func Parse(text string) ([]Entry, []string) {
	var entries []Entry
	var problems []string
	for _, item := range sectionLines(text, Section) {
		number, line := item.number, item.line
		if strip(line) == "" || isNone(line) {
			continue
		}
		m := match(lineRE, line)
		if m == nil {
			problems = append(problems, "'## Dependencies' line "+itoa(number)+" is not a declaration: write `- T02: \\`name@1.2.3\\``, with `(dev)`, a manager's "+
				"name or `in <folder>` in brackets after it when needed, or `- None.`")
			continue
		}
		task, spec, extra := m[1], m[2], m[3]
		name, version := SplitSpec(spec)
		entry := Entry{Task: task, Name: name, Version: version, Folder: ".", Line: number}
		if match(nameRE, name) == nil || contains(strings.Split(name, "/"), "..") || strings.Contains(name, "//") {
			problems = append(problems, "'## Dependencies' line "+itoa(number)+": '"+name+"' is not a package name")
			continue
		}
		if wrong := versionProblem(version); wrong != "" {
			problems = append(problems, "'## Dependencies' line "+itoa(number)+": "+name+" "+wrong+". Pin it to the exact version the task needs, such as `"+name+"@1.2.3`")
			continue
		}
		bad := false
		for _, part := range strings.Split(extra, ",") {
			word := strip(part)
			if word == "" {
				continue
			}
			lower := strings.ToLower(word)
			folder := strings.Trim(strip(runes(word, 3)), "`")
			_, isManager := Managers[lower]
			switch {
			case lower == "dev":
				entry.Dev = true
			case isManager:
				entry.Manager = lower
			case strings.HasPrefix(lower, "in ") && match(folderRE, folder) != nil && !contains(strings.Split(folder, "/"), ".."):
				entry.Folder = folder
			default:
				problems = append(problems, "'## Dependencies' line "+itoa(number)+": '"+word+"' is not `dev`, a package manager ("+strings.Join(Order, ", ")+") or `in <folder>`")
				bad = true
			}
		}
		if !bad {
			entries = append(entries, entry)
		}
	}
	return entries, problems
}

// Declared is dependencies.declared: the packages the plan declares for one task (none when the section has problems).
func Declared(text, task string) []Entry {
	entries, found := Parse(text)
	out := []Entry{}
	if len(found) > 0 {
		return out
	}
	for _, entry := range entries {
		if entry.Task == task {
			out = append(out, entry)
		}
	}
	return out
}

func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

// Detect is dependencies.detect: the managers a folder shows it uses, one per language, by lockfile first, then by manifest,
// in Order.
func Detect(folder string) []string {
	found := map[string]string{}
	for _, key := range []string{"lockfiles", "manifests"} {
		for _, name := range Order {
			ecosystem := Ecosystem[name]
			if _, done := found[ecosystem]; done {
				continue
			}
			files := Managers[name].Lockfiles
			if key == "manifests" {
				files = Managers[name].Manifests
			}
			for _, item := range files {
				if isFile(filepath.Join(folder, item)) {
					found[ecosystem] = name
					break
				}
			}
		}
	}
	out := []string{}
	for _, name := range Order {
		for _, chosen := range found {
			if chosen == name {
				out = append(out, name)
				break
			}
		}
	}
	return out
}

// Command is dependencies.command: the manager's command that adds these packages, each pinned to its exact version.
func Command(manager string, packages []Entry, dev bool) []string {
	table := Managers[manager]
	words := append([]string{}, table.Command...)
	if dev {
		words = append(words, table.Dev...)
	}
	for _, item := range packages {
		words = append(words, strings.NewReplacer("{name}", item.Name, "{version}", item.Version).Replace(table.Spec))
	}
	return words
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for ; n > 0; n /= 10 {
		b = append([]byte{byte('0' + n%10)}, b...)
	}
	return string(b)
}
