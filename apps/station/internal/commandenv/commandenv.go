// Package commandenv is command_env.py: the environment every project command a MACH station runs receives,
// one rule for the audit, build, verify and merge stations. See that module's docstring for the rule; this
// package does exactly what it does, key for key.
//
//	env, argv := commandenv.Environment(project, work, argv, nil)
//
// Like the Python module, it remembers what it found for the length of one run (one process): the project's
// files, which cache folders can be written, the setting, the caches it pointed elsewhere and checkout numbers.
package commandenv

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"
	"sync"
	"syscall"

	"mach/station/internal/pyjson"
)

const (
	Setting     = "commands.env"
	CacheDir    = ".factory/cache"
	Why         = "as when Claude Code runs in a sandbox"
	SearchDepth = 2 // the project's top folder and two levels below it
)

var (
	// NameRe is NAME_RE. Python's $ also matches before a final newline, so a name may end with one.
	NameRe        = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*\n?$`)
	LeadingRe     = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=`)
	PlaceholderRe = regexp.MustCompile(`\{(project|cache)\}`)
	// SkipDirs are folders never searched for the files that say which tools a project uses.
	SkipDirs = map[string]bool{".git": true, ".factory": true, ".claude": true, "node_modules": true, ".venv": true, "venv": true, "env": true,
		"__pycache__": true, "target": true, "dist": true, "build": true, ".tox": true, "vendor": true, ".gradle": true, ".yarn": true,
		".next": true, ".turbo": true}
	// CacheFolderVariables name a folder a tool keeps its downloads in (CACHE_FOLDER_VARIABLES).
	CacheFolderVariables = []string{"GRADLE_USER_HOME", "npm_config_cache", "NPM_CONFIG_CACHE", "YARN_CACHE_FOLDER", "YARN_GLOBAL_FOLDER", "PNPM_HOME",
		"PIP_CACHE_DIR", "UV_CACHE_DIR", "POETRY_CACHE_DIR", "CARGO_HOME", "GOMODCACHE", "GOCACHE", "BUNDLE_USER_CACHE",
		"BUNDLE_USER_HOME", "COMPOSER_CACHE_DIR", "COMPOSER_HOME", "NUGET_PACKAGES", "NUGET_HTTP_CACHE_PATH",
		"PLAYWRIGHT_BROWSERS_PATH", "CYPRESS_CACHE_FOLDER", "M2_HOME", "MAVEN_USER_HOME"}
)

// One lock for the run's memory (the module's globals in Python).
var mu sync.Mutex

var (
	found    = map[string][]string{}
	writ     = map[string]bool{}
	settings = map[string]settingEntry{}
	moved    = map[string]*movedSet{}
	numbers  = map[string]int{}
)

// Reset forgets what this run has found (for tests).
func Reset() {
	mu.Lock()
	defer mu.Unlock()
	found = map[string][]string{}
	writ = map[string]bool{}
	settings = map[string]settingEntry{}
	moved = map[string]*movedSet{}
	numbers = map[string]int{}
}

// ---------------------------------------------------------------- what the project uses

// projectFiles is project_files: names of files in the folder and two levels below it (relative paths),
// leaving out dependency and build folders. os.walk's rules: a link to a folder is a folder, never walked into.
func projectFiles(folder string) []string {
	key := folder
	if names, ok := found[key]; ok {
		return names
	}
	var out []string
	var walk func(top, rel string, depth int)
	walk = func(top, rel string, depth int) {
		entries, err := os.ReadDir(top)
		if err != nil {
			return
		}
		var dirs []string
		for _, entry := range entries {
			full := top + "/" + entry.Name()
			dir := entry.IsDir()
			if entry.Type()&os.ModeSymlink != 0 {
				dir = isDir(full)
			}
			if dir {
				dirs = append(dirs, entry.Name())
			} else if rel == "" {
				out = append(out, entry.Name())
			} else {
				out = append(out, rel+"/"+entry.Name())
			}
		}
		if depth >= SearchDepth {
			return
		}
		var keep []string
		for _, d := range dirs {
			if !SkipDirs[d] && !strings.HasPrefix(d, ".") {
				keep = append(keep, d)
			}
		}
		sort.Strings(keep)
		for _, d := range keep {
			full := top + "/" + d
			if isSymlink(full) {
				continue
			}
			sub := d
			if rel != "" {
				sub = rel + "/" + d
			}
			walk(full, sub, depth+1)
		}
	}
	walk(folder, "", 0)
	found[key] = out
	return out
}

func contains(list []string, s string) bool {
	for _, item := range list {
		if item == s {
			return true
		}
	}
	return false
}

func uses(tool *Tool, folders []string) bool {
	if len(tool.NotFiles) > 0 {
		for _, folder := range folders {
			for _, name := range projectFiles(folder) {
				if contains(tool.NotFiles, pname(name)) {
					return false
				}
			}
		}
	}
	for _, folder := range folders {
		names := projectFiles(folder)
		base := make([]string, len(names))
		for i, name := range names {
			base[i] = pname(name)
		}
		for _, pattern := range tool.Files {
			if strings.HasPrefix(pattern, "*") {
				for _, name := range base {
					if strings.HasSuffix(name, pattern[1:]) {
						return true
					}
				}
			} else if contains(base, pattern) {
				return true
			}
		}
		if len(tool.PackageWords) > 0 {
			for _, name := range names {
				if pname(name) != "package.json" {
					continue
				}
				text, ok := readText(pjoin(folder, name), true)
				if !ok {
					continue
				}
				data, err := pyjson.Loads([]byte(text))
				if err != nil {
					continue
				}
				var listed []string
				if m := pyjson.Dict(data); m != nil {
					for _, section := range []string{"dependencies", "devDependencies", "optionalDependencies"} {
						if deps := pyjson.Dict(m.Get(section)); deps != nil {
							listed = append(listed, deps.Keys()...)
						}
					}
				}
				for _, word := range tool.PackageWords {
					for _, pkg := range listed {
						if strings.Contains(pkg, word) || pkg == word {
							return true
						}
					}
				}
			}
		}
	}
	return false
}

// ---------------------------------------------------------------- can it be written

// writable really writes there: a small file in the folder, or, when it does not exist, the folder itself (and any
// missing parents), each removed again. Tested once per folder per run.
func writable(folder string) bool {
	if ok, done := writ[folder]; done {
		return ok
	}
	ok := false
	if isDir(folder) {
		b := make([]byte, 3)
		_, _ = rand.Read(b)
		probe := pjoin(folder, fmt.Sprintf(".mach-write-check-%d-%s", os.Getpid(), hex.EncodeToString(b)))
		if f, err := os.OpenFile(probe, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o666); err == nil {
			f.Close()
			ok = os.Remove(probe) == nil
		}
	} else if !exists(folder) && !isSymlink(folder) {
		var made []string
		here := folder
		for !exists(here) && here != pparent(here) {
			made = append(made, here)
			here = pparent(here)
		}
		if isDir(here) {
			ok = true
			for i := len(made) - 1; i >= 0; i-- {
				if err := os.Mkdir(made[i], 0o777); err != nil {
					ok = false
					break
				}
			}
			for _, path := range made {
				_ = syscall.Rmdir(path)
			}
		}
	}
	writ[folder] = ok
	return ok
}

// ---------------------------------------------------------------- the setting

// Pair is one name and value of the setting, in the order the setting has them.
type Pair struct{ Name, Value string }

type settingEntry struct {
	given    []Pair
	problems []string
}

// ReadSetting is commands.env from .factory/config.json, as written (placeholders not yet filled), and the entries
// left out, each with why.
func ReadSetting(project string) ([]Pair, []string) {
	mu.Lock()
	defer mu.Unlock()
	return readSetting(ppath(project))
}

func readSetting(project string) ([]Pair, []string) {
	if entry, ok := settings[project]; ok {
		return entry.given, entry.problems
	}
	var given []Pair
	var problems []string
	var config any
	if text, ok := readText(pjoin(project, ".factory", "config.json"), false); ok {
		if v, err := pyjson.Loads([]byte(text)); err == nil {
			config = v
		}
	}
	var section *pyjson.Map
	if m := pyjson.Dict(config); m != nil {
		section = pyjson.Dict(m.Get("commands"))
	}
	var values any
	if section != nil {
		values = section.Get("env")
	}
	if values != nil && pyjson.Dict(values) == nil {
		problems = append(problems, Setting+" is not a map of names to values, so none of it is used.")
		values = nil
	}
	if m := pyjson.Dict(values); m != nil {
		for _, name := range m.Keys() {
			value := m.Get(name)
			if !NameRe.MatchString(name) {
				problems = append(problems, fmt.Sprintf("'%s' is not an environment variable name (letters, digits and _, not starting with a digit), so it is left out.", name))
			} else if s, ok := value.(string); !ok {
				problems = append(problems, fmt.Sprintf("%s's value is not text (write it in quotes), so it is left out.", name))
			} else {
				given = append(given, Pair{name, s})
			}
		}
	}
	settings[project] = settingEntry{given, problems}
	return given, problems
}

func cacheRoot(project string) string { return pjoin(project, CacheDir) }

// ensureCacheRoot makes .factory/cache/ with its own .gitignore, so nothing under it is ever shown by Git or committed.
func ensureCacheRoot(project string) bool {
	root := cacheRoot(project)
	if err := os.MkdirAll(root, 0o777); err != nil {
		return false
	}
	ignore := pjoin(root, ".gitignore")
	if !isFile(ignore) {
		if err := os.WriteFile(ignore, []byte("# MACH's package caches for the commands it runs: never committed.\n*\n"), 0o666); err != nil {
			return false
		}
	}
	return true
}

func fill(value, project string) string {
	if strings.Contains(value, "{cache}") {
		ensureCacheRoot(project)
	}
	return PlaceholderRe.ReplaceAllStringFunc(value, func(m string) string {
		if m == "{project}" {
			return project
		}
		return cacheRoot(project)
	})
}

// Anchored is anchored(): a cache folder given in commands.env as a relative path is taken from the project's main
// folder, never from the checkout the command runs in. Any other value is used as written.
func Anchored(name, value, project string) string {
	if !contains(CacheFolderVariables, name) || value == "" || strings.HasPrefix(value, "~") || isAbs(value) {
		return value
	}
	return pjoin(project, value)
}

// ---------------------------------------------------------------- the environment

// MovedCache is one cache MACH pointed elsewhere during this run.
type MovedCache struct{ Tool, Variable, To, Usual, Note string }

type movedSet struct {
	keys  []string
	items map[string]MovedCache
}

// shown is a path as a person reads it: relative to the project, or with ~ for the home folder.
func shown(path, project string) string {
	if rel, ok := relativeTo(path, project); ok {
		return rel
	}
	if rel, ok := relativeTo(path, ppath(expandHome())); ok {
		return "~/" + rel
	}
	return path
}

// PlanRow is one row of plan(): a tool the project uses, its usual cache, whether that can be written, and what MACH does.
type PlanRow struct {
	Tool     string
	Key      string
	Variable string // "" for None
	Usual    string // "" for None
	Writable *bool  // nil for None
	Action   string // none, command, setting, yours, moved, cannot
	To       string // "" for None
	Note     string
	Suggest  string
}

// Plan is plan(): for each tool the project uses, its usual cache, whether it can be written, and what MACH does
// about it. work "" is None; base nil is os.environ.
func Plan(project, work string, base Env, leading []string) []PlanRow {
	mu.Lock()
	defer mu.Unlock()
	return plan(ppath(project), work, copyEnv(base), leading)
}

func plan(project, work string, env Env, leading []string) []PlanRow {
	given, _ := readSetting(project)
	folders := []string{project}
	if work != "" && ppath(work) != project {
		folders = append(folders, ppath(work))
	}
	var rows []PlanRow
	for _, tool := range Tools {
		if !uses(tool, folders) {
			continue
		}
		row := PlanRow{Tool: tool.Label, Key: tool.Key, Variable: tool.Variable, Action: "none", Note: tool.Note, Suggest: tool.Suggest}
		named := false
		inSetting := false
		yours := false
		for _, name := range tool.SetBy {
			named = named || contains(leading, name)
			for _, pair := range given {
				inSetting = inSetting || pair.Name == name
			}
			yours = yours || env.get(name) != ""
		}
		switch {
		case named:
			row.Action = "command"
		case inSetting:
			row.Action = "setting"
		case yours || tool.Already(env):
			row.Action = "yours"
		}
		if row.Action != "none" {
			rows = append(rows, row)
			continue
		}
		usual := tool.Usual(env, project)
		row.Usual = usual
		if tool.OnlyIfAbsent && exists(usual) {
			rows = append(rows, row) // what is there is used as it is, written to or not
			continue
		}
		var ok bool
		if len(tool.Writes) > 0 && isDir(usual) {
			ok = true
			for _, part := range tool.Writes {
				if !writable(pjoin(usual, part)) {
					ok = false
					break
				}
			}
		} else {
			ok = writable(usual)
		}
		row.Writable = &ok
		if !ok {
			if tool.Variable == "" {
				row.Action = "cannot"
			} else {
				row.Action = "moved"
				row.To = pjoin(cacheRoot(project), tool.Key)
			}
		}
		rows = append(rows, row)
	}
	return rows
}

// keepSettings links the person's own settings files from the tool's usual folder into the one MACH points it at, and
// says which are there. A link MACH made earlier whose file is gone is taken away.
func keepSettings(tool *Tool, usual, folder string) []string {
	var kept []string
	for _, name := range tool.Keep {
		source, link := pjoin(usual, name), pjoin(folder, name)
		if isSymlink(link) && !exists(link) {
			if os.Remove(link) != nil {
				continue
			}
		}
		if !exists(source) || !readable(source) {
			continue
		}
		if !exists(link) && !isSymlink(link) {
			if os.Symlink(source, link) != nil {
				continue
			}
		}
		if isSymlink(link) && realpath(link) == realpath(source) {
			kept = append(kept, name)
		}
	}
	return kept
}

// Environment is environment(): the environment for one project command, and the command with its leading VAR=value
// words taken off. `project` is the project's main folder; `work` is where the command runs ("" for None); base nil
// is os.environ.
func Environment(project, work string, argv []string, base Env) (Env, []string) {
	mu.Lock()
	defer mu.Unlock()
	project = ppath(project)
	argv = append([]string(nil), argv...)
	var leading []Pair
	for len(argv) > 0 && LeadingRe.MatchString(argv[0]) {
		i := strings.Index(argv[0], "=")
		leading = append(leading, Pair{argv[0][:i], argv[0][i+1:]})
		argv = argv[1:]
	}
	person := copyEnv(base)
	env := copyEnv(person)
	names := make([]string, len(leading))
	for i, pair := range leading {
		names[i] = pair.Name
	}
	for _, row := range plan(project, work, person, names) {
		if row.Action != "moved" || !ensureCacheRoot(project) {
			continue
		}
		folder := row.To
		if err := os.Mkdir(folder, 0o777); err != nil && !isDir(folder) {
			continue
		}
		var tool *Tool
		for _, t := range Tools {
			if t.Key == row.Key {
				tool = t
				break
			}
		}
		env[tool.Variable] = tool.Value(folder)
		kept := keepSettings(tool, row.Usual, folder)
		note := tool.Note
		if len(kept) > 0 && tool.KeptNote != "" {
			verb, links := "are", "links"
			if len(kept) == 1 {
				verb, links = "is", "a link"
			}
			note = strings.NewReplacer("{names}", strings.Join(kept, " and "), "{verb}", verb, "{links}", links).Replace(tool.KeptNote)
		}
		set := moved[project]
		if set == nil {
			set = &movedSet{items: map[string]MovedCache{}}
			moved[project] = set
		}
		if _, ok := set.items[tool.Key]; !ok {
			set.keys = append(set.keys, tool.Key)
		}
		set.items[tool.Key] = MovedCache{Tool: tool.Label, Variable: tool.Variable, To: shown(folder, project), Usual: shown(row.Usual, project), Note: note}
	}
	env["PYTHONDONTWRITEBYTECODE"] = "1"
	where := project
	if work != "" {
		where = ppath(work)
	}
	number := checkoutNumber(where, person)
	env[IndexVariable] = fmt.Sprint(number)
	env[PortVariable] = fmt.Sprint(PortBase(number))
	given, _ := readSetting(project)
	for _, pair := range given {
		env[pair.Name] = Anchored(pair.Name, fill(pair.Value, project), project)
	}
	for _, pair := range leading {
		env[pair.Name] = pair.Value
	}
	return env, argv
}

// Moved is moved(): the caches MACH pointed elsewhere during this run, in the order it first did.
func Moved(project string) []MovedCache {
	mu.Lock()
	defer mu.Unlock()
	set := moved[ppath(project)]
	if set == nil {
		return nil
	}
	out := make([]MovedCache, 0, len(set.keys))
	for _, key := range set.keys {
		out = append(out, set.items[key])
	}
	return out
}

// Notices is notices(): one sentence for each cache MACH pointed elsewhere during this run; empty when nothing was changed.
func Notices(project string) []string {
	var out []string
	for _, item := range Moved(project) {
		text := fmt.Sprintf("%s: its usual cache at %s cannot be written from here, %s, so MACH pointed %s at %s for the commands it runs. Nobody's settings were changed.",
			item.Tool, item.Usual, Why, item.Variable, item.To)
		if item.Note != "" {
			text += " " + item.Note
		}
		out = append(out, text)
	}
	return out
}
