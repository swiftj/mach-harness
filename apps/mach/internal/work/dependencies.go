package work

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// The dependencies a plan adds, read one way by the plan's gate (check-plan) and the build station's install. A plan
// that adds a package says so in an optional `## Dependencies` section, one line per package, each pinned to one exact
// version and given to the task that needs it:
//
//	## Dependencies
//
//	- T02: `zod@3.23.8`
//	- T05: `vitest@2.1.4` (dev)
//	- T03: `httpx==0.27.2` (uv, in services/api)
//
// The bracket is optional: `dev`, a package manager's name, and `in <folder>`. A plan that adds nothing writes
// `- None.` or leaves the section out.

var (
	depLineRE    = regexp.MustCompile("^\\s*[-*+]\\s+((?:R\\d+-)?T\\d+)\\s*:\\s*`([^`]+)`\\s*(?:\\(([^()]*)\\))?\\s*\\.?\\s*$")
	depNoneRE    = regexp.MustCompile(`(?i)^\s*[-*+]\s+None\b`)
	depTaskRE    = regexp.MustCompile(`^\s*[-*+]\s+\[[ xX]\]\s+((?:R\d+-)?T\d+)\s+\[`)
	depNameRE    = regexp.MustCompile(`^(?:@[A-Za-z0-9][\w.-]*/)?[A-Za-z0-9][\w.~-]*(?:/[A-Za-z0-9][\w.~-]*)*(?:\[[\w,.-]+\])?$`)
	depVersionRE = regexp.MustCompile(`^v?\d+(?:\.\d+)*(?:[-+.]?[0-9A-Za-z][0-9A-Za-z.+-]*)?$`)
	wildcardRE   = regexp.MustCompile(`(?:^|[.-])[xX*](?:[.-]|$)`)
	folderRE     = regexp.MustCompile(`^[\w.+-]+(?:/[\w.+-]+)*$`)
	SectionRE    = regexp.MustCompile(`^##\s+(.+?)\s*$`)
)

// Manager is a package manager the build station runs: the files that show a folder uses it (a lockfile first, else a
// manifest), the command that adds one exact version, its word for a development dependency (nil: it has none), and how
// it writes a pinned package. Records is false for a manager that changes no file.
type Manager struct {
	Name      string
	Lockfiles []string
	Manifests []string
	Command   []string
	Dev       []string
	HasDev    bool
	Spec      string // "{name}@{version}"
	Records   bool
	Ecosystem string
}

// Managers are the package managers, in the order they are looked for.
var Managers = []Manager{
	{"pnpm", []string{"pnpm-lock.yaml"}, nil, []string{"pnpm", "add", "--save-exact"}, []string{"--save-dev"}, true, "{name}@{version}", true, "JavaScript"},
	{"yarn", []string{"yarn.lock"}, nil, []string{"yarn", "add", "--exact"}, []string{"--dev"}, true, "{name}@{version}", true, "JavaScript"},
	{"bun", []string{"bun.lockb", "bun.lock"}, nil, []string{"bun", "add", "--exact"}, []string{"--dev"}, true, "{name}@{version}", true, "JavaScript"},
	{"npm", []string{"package-lock.json", "npm-shrinkwrap.json"}, []string{"package.json"}, []string{"npm", "install", "--save-exact"}, []string{"--save-dev"}, true, "{name}@{version}", true, "JavaScript"},
	{"uv", []string{"uv.lock"}, nil, []string{"uv", "add"}, []string{"--dev"}, true, "{name}=={version}", true, "Python"},
	{"poetry", []string{"poetry.lock"}, nil, []string{"poetry", "add"}, []string{"--group", "dev"}, true, "{name}=={version}", true, "Python"},
	{"pip", nil, []string{"requirements.txt", "pyproject.toml", "setup.py", "setup.cfg"}, []string{"python3", "-m", "pip", "install"}, nil, true, "{name}=={version}", false, "Python"},
	{"go", []string{"go.sum"}, []string{"go.mod"}, []string{"go", "get"}, nil, false, "{name}@{version}", true, "Go"},
	{"cargo", []string{"Cargo.lock"}, []string{"Cargo.toml"}, []string{"cargo", "add"}, []string{"--dev"}, true, "{name}@={version}", true, "Rust"},
}

// ManagerNamed is the manager of that name.
func ManagerNamed(name string) (Manager, bool) {
	for _, m := range Managers {
		if m.Name == name {
			return m, true
		}
	}
	return Manager{}, false
}

func managerNames() []string {
	var names []string
	for _, m := range Managers {
		names = append(names, m.Name)
	}
	return names
}

// Dependency is one package a plan declares.
type Dependency struct {
	Task    string `json:"task"`
	Name    string `json:"name"`
	Version string `json:"version"`
	Dev     bool   `json:"dev"`
	Manager string `json:"manager,omitzero"` // "" when the folder's lockfile decides
	Folder  string `json:"folder"`
	Line    int    `json:"line"`
}

type sectionLine struct {
	n    int
	text string
}

// sectionLines is the lines of a `## <name>` section (name in lower case), without its HTML comments.
func sectionLines(text, name string) []sectionLine {
	var found []sectionLine
	inside, comment := false, false
	for i, line := range strings.Split(text, "\n") {
		line = strings.TrimSuffix(line, "\r")
		if m := SectionRE.FindStringSubmatch(line); m != nil {
			inside = strings.ToLower(strings.TrimSpace(m[1])) == name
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
		if strings.HasPrefix(strings.TrimSpace(line), "<!--") {
			comment = !strings.Contains(line, "-->")
			continue
		}
		found = append(found, sectionLine{i + 1, line})
	}
	return found
}

// splitSpec is name and version from `name@version` (a scoped npm name keeps its leading @) or `name==version`.
func splitSpec(spec string) (string, string) {
	spec = strings.TrimSpace(spec)
	if name, version, ok := strings.Cut(spec, "=="); ok {
		return strings.TrimSpace(name), strings.TrimSpace(version)
	}
	at := strings.LastIndex(spec, "@")
	if at <= 0 {
		return spec, ""
	}
	return strings.TrimSpace(spec[:at]), strings.TrimSpace(spec[at+1:])
}

func versionProblem(version string) string {
	if version == "" {
		return "names no version"
	}
	lower := strings.ToLower(version)
	if !depVersionRE.MatchString(version) || wildcardRE.MatchString(version) || lower == "latest" || lower == "next" || lower == "stable" {
		return fmt.Sprintf("'%s' is not one exact version (a range, a wildcard or a tag lets the install choose)", version)
	}
	return ""
}

// ParseDependencies is a plan's declared dependencies, in order, and what is wrong with the section.
func ParseDependencies(text string) ([]Dependency, []string) {
	var entries []Dependency
	var problems []string
	for _, item := range sectionLines(text, "dependencies") {
		number, line := item.n, item.text
		// A skeleton's fill mark is named by check-plan's leftover check, not here as a declaration it cannot read.
		if strings.TrimSpace(line) == "" || depNoneRE.MatchString(line) || isFill(strings.TrimLeft(strings.TrimSpace(line), "-*+ ")) {
			continue
		}
		m := depLineRE.FindStringSubmatch(line)
		if m == nil {
			problems = append(problems, fmt.Sprintf("'## Dependencies' line %d is not a declaration: write `- T02: \\`name@1.2.3\\``, with `(dev)`, a manager's "+
				"name or `in <folder>` in brackets after it when needed, or `- None.`", number))
			continue
		}
		name, version := splitSpec(m[2])
		entry := Dependency{Task: m[1], Name: name, Version: version, Folder: ".", Line: number}
		if !depNameRE.MatchString(name) || contains(strings.Split(name, "/"), "..") || strings.Contains(name, "//") {
			problems = append(problems, fmt.Sprintf("'## Dependencies' line %d: '%s' is not a package name", number, name))
			continue
		}
		if wrong := versionProblem(version); wrong != "" {
			problems = append(problems, fmt.Sprintf("'## Dependencies' line %d: %s %s. Pin it to the exact version the task needs, such as `%s@1.2.3`", number, name, wrong, name))
			continue
		}
		bad := false
		for _, part := range strings.Split(m[3], ",") {
			word := strings.TrimSpace(part)
			if word == "" {
				continue
			}
			lower := strings.ToLower(word)
			folder := strings.Trim(strings.TrimSpace(safeAfter(word, 3)), "`")
			switch {
			case lower == "dev":
				entry.Dev = true
			case managerKnown(lower):
				entry.Manager = lower
			case strings.HasPrefix(lower, "in ") && folderRE.MatchString(folder) && !contains(strings.Split(folder, "/"), ".."):
				entry.Folder = folder
			default:
				problems = append(problems, fmt.Sprintf("'## Dependencies' line %d: '%s' is not `dev`, a package manager (%s) or `in <folder>`", number, word, strings.Join(managerNames(), ", ")))
				bad = true
			}
		}
		if !bad {
			entries = append(entries, entry)
		}
	}
	return entries, problems
}

func safeAfter(s string, n int) string {
	if len(s) < n {
		return ""
	}
	return s[n:]
}

func managerKnown(name string) bool { _, ok := ManagerNamed(name); return ok }

// DependencyProblems is check-plan's part: the section's own problems, a task the plan does not have, and a package
// declared twice.
func DependencyProblems(text string) []string {
	entries, found := ParseDependencies(text)
	tasks := map[string]bool{}
	for _, line := range strings.Split(text, "\n") {
		if m := depTaskRE.FindStringSubmatch(line); m != nil {
			tasks[m[1]] = true
		}
	}
	type key struct{ folder, name string }
	seen := map[key]int{}
	for _, e := range entries {
		if !tasks[e.Task] {
			found = append(found, fmt.Sprintf("'## Dependencies' line %d gives %s to %s, which is not a task in this plan", e.Line, e.Name, e.Task))
		}
		bare, _, _ := strings.Cut(e.Name, "[")
		k := key{e.Folder, strings.ToLower(bare)}
		if first, ok := seen[k]; ok {
			found = append(found, fmt.Sprintf("'## Dependencies' declares %s twice (lines %d and %d): declare it once, on the task that first needs it", e.Name, first, e.Line))
		} else {
			seen[k] = e.Line
		}
	}
	return found
}

// Declared is the packages the plan declares for one task (none when the section has problems: check-plan refused such
// a plan).
func Declared(text, task string) []Dependency {
	entries, problems := ParseDependencies(text)
	if len(problems) > 0 {
		return nil
	}
	var mine []Dependency
	for _, e := range entries {
		if e.Task == task {
			mine = append(mine, e)
		}
	}
	return mine
}

// DetectManagers is the managers a folder shows it uses, one per language, by lockfile first, then by manifest.
func DetectManagers(folder string) []string {
	found := map[string]string{}
	for _, lockfiles := range []bool{true, false} {
		for _, m := range Managers {
			if _, ok := found[m.Ecosystem]; ok {
				continue
			}
			files := m.Manifests
			if lockfiles {
				files = m.Lockfiles
			}
			for _, f := range files {
				if isFile(filepath.Join(folder, f)) {
					found[m.Ecosystem] = m.Name
					break
				}
			}
		}
	}
	var names []string
	for _, m := range Managers {
		for _, chosen := range found {
			if chosen == m.Name {
				names = append(names, m.Name)
			}
		}
	}
	return names
}

// InstallCommand is the manager's command that adds these packages, each pinned to its exact version.
func InstallCommand(manager string, packages []Dependency, dev bool) []string {
	m, _ := ManagerNamed(manager)
	words := append([]string{}, m.Command...)
	if dev {
		words = append(words, m.Dev...)
	}
	for _, p := range packages {
		words = append(words, strings.NewReplacer("{name}", p.Name, "{version}", p.Version).Replace(m.Spec))
	}
	return words
}

// The slices a ticket's slice needs built and merged first.

// AddedDependency is a slice an amendment that stands made this one depend on.
type AddedDependency struct {
	SliceID   string `json:"slice_id"`
	Amendment int    `json:"amendment"`
	By        string `json:"by"`
	DecidedAt string `json:"decided_at"`
	At        string `json:"at"`
}

// Source is where an added dependency came from, as a person reads it.
func (d AddedDependency) Source() string {
	who := Cut(words(d.By), 80)
	if who == "" {
		who = "a person"
	}
	return fmt.Sprintf("added by amendment %d, decided by %s", d.Amendment, who)
}

// AmendmentsInForce is the amendments that hold for the spec as it is: not undone, and made to the product manager's
// revision the ticket has now (a new revision replaces the spec, and the amendments made to the old one with it).
func (c *Cell) AmendmentsInForce() []Amendment {
	revision := compactJSON(c.revision()) // a ticket groomed here has no revision: its amendments hold until undone
	var found []Amendment
	for _, a := range c.Amendments {
		if a.Undone == nil && compactJSON(a.BaseRevision) == revision {
			found = append(found, a)
		}
	}
	return found
}

func compactJSON(v []byte) string {
	s := strings.TrimSpace(string(v))
	if s == "" {
		return "null"
	}
	return s
}

// DependenciesInForce is the slices added by the amendments that stand, each once (0.38.0). The scheduler reads these
// besides the dependencies Product Studio handed over; the spec's prose is never read for them.
func (c *Cell) DependenciesInForce() []AddedDependency {
	var found []AddedDependency
	seen := map[string]bool{}
	for _, a := range c.AmendmentsInForce() {
		for _, id := range a.DependsAdded {
			if sliceIDRE.MatchString(id) && !seen[id] {
				seen[id] = true
				decided := a.DecidedAt
				if decided == "" {
					decided = a.At
				}
				found = append(found, AddedDependency{SliceID: id, Amendment: a.N, By: a.By, DecidedAt: decided, At: a.At})
			}
		}
	}
	return found
}

// Waived is the slices a person said this ticket's build may start without.
func (c *Cell) Waived() []string {
	if c.DependencyWaived == nil {
		return nil
	}
	list := c.DependencyWaived.Slices
	if list == nil {
		list = []string{c.DependencyWaived.Slice}
	}
	var found []string
	for _, id := range list {
		if sliceIDRE.MatchString(id) {
			found = append(found, id)
		}
	}
	return found
}

// DependsOn is every slice the scheduler holds this one back for: Product Studio's hand-over and the amendments that
// stand.
func (c *Cell) DependsOn() []string {
	var found []string
	if c.Product != nil {
		found = append(found, c.Product.DependsOn...)
	}
	for _, d := range c.DependenciesInForce() {
		if !contains(found, d.SliceID) {
			found = append(found, d.SliceID)
		}
	}
	return found
}

// bom is the byte order mark an editor may put at a spec's start; a spec is read as if it were not there.
const bom = "\xef\xbb\xbf"

// readText is a text file without a byte order mark.
func readText(path string) (string, error) {
	data, err := os.ReadFile(path)
	return strings.TrimPrefix(string(data), bom), err
}
