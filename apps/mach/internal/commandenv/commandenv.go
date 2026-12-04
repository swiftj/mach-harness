// Package commandenv is the environment every project command a station runs receives: the project's own test, build,
// lint and install commands, in the audit, build, verify and merge stations alike.
//
// Precedence, highest first:
//
//  1. the command's own leading VAR=value words (`PYTHONDONTWRITEBYTECODE= make test`), as in a shell;
//  2. commands.env in .factory/config.json: names to values, given to every command the stations run. A value may use
//     {project} (the project's own folder) and {cache} (.factory/cache in it). Values are taken as written: no shell
//     runs, so $HOME is not expanded;
//  3. the person's own environment;
//  4. what MACH chooses: PYTHONDONTWRITEBYTECODE=1 (a cached byte-code file can outlive the source it was made from,
//     rewritten at the same size within the same second, and a later run would test the old code), MACH_CELL_INDEX and
//     MACH_PORT_BASE (a number for the checkout and the first of ten ports kept for it), and, only where needed, a
//     package manager's cache pointed into .factory/cache/.
//
// A cache is pointed elsewhere only when the project uses the tool, nobody (the person, the setting, the command) set its
// variable, and the tool's usual cache folder cannot be written from here. That is tested by really writing there, never
// by permission bits, since a sandbox refuses at write time. Nobody's settings file is ever written.
//
// What a run has found (which files the project holds, which folders can be written, the setting, the checkout numbers)
// is remembered by an *Env for as long as it lives: a station makes one per run.
package commandenv

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// SettingName is the setting's name as a person writes it.
	SettingName = "commands.env"
	// IndexVariable and PortVariable carry the checkout's number and its first port.
	IndexVariable = "MACH_CELL_INDEX"
	PortVariable  = "MACH_PORT_BASE"
	// why a cache cannot be written, as said to a person.
	why         = "as when Claude Code runs in a sandbox"
	searchDepth = 2 // the project's top folder and two levels below it: enough for a web/ or services/api/ part
)

var (
	nameRe        = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	leadingRe     = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=`)
	placeholderRe = regexp.MustCompile(`\{(project|cache)\}`)
	// Names a value in the setting is better kept out of: the setting is committed with the project's settings.
	credentialRe = regexp.MustCompile(`(?i)KEY|TOKEN|SECRET|PASSWORD|PASSWD|CREDENTIAL|AUTH|COOKIE`)
	// Folders never searched for the files that say which tools a project uses.
	skipDirs = map[string]bool{".git": true, ".factory": true, ".claude": true, "node_modules": true, ".venv": true, "venv": true,
		"env": true, "__pycache__": true, "target": true, "dist": true, "build": true, ".tox": true, "vendor": true, ".gradle": true,
		".yarn": true, ".next": true, ".turbo": true}
)

// Env makes the environment of a project's commands for one station run.
type Env struct {
	Project string // the project's own folder, where .factory is
	// NumberPlaces are the folders the checkout-numbers file may be kept in, first choice first. New fills them; a test may
	// change them.
	NumberPlaces []string
	now          func() time.Time
	person       map[string]string
	personList   []string

	mu       sync.Mutex
	files    map[string][]string
	writable map[string]bool
	setting  *Setting
	moved    []Moved
	numbers  map[string]int
}

// New is the environment maker for one run in project. person is the person's own environment as "NAME=value" (nil for
// this process's); now is the clock for the records it keeps.
func New(project string, person []string, now func() time.Time) *Env {
	if person == nil {
		person = os.Environ()
	}
	if now == nil {
		now = time.Now
	}
	e := &Env{Project: project, now: now, person: map[string]string{}, files: map[string][]string{}, writable: map[string]bool{},
		numbers: map[string]int{}}
	for _, kv := range person {
		name, value, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		if _, seen := e.person[name]; !seen {
			e.person[name] = value
			e.personList = append(e.personList, kv)
		}
	}
	e.NumberPlaces = e.numberPlaces()
	return e
}

func (e *Env) get(name string) string { return e.person[name] }

// CacheRoot is .factory/cache, the one cache folder of the project, its tickets and their lanes.
func (e *Env) CacheRoot() string { return filepath.Join(e.Project, ".factory", "cache") }

// ensureCacheRoot makes .factory/cache/ with its own .gitignore, so nothing under it is ever shown by Git or committed,
// whatever the project's own ignore rules say.
func (e *Env) ensureCacheRoot() bool {
	root := e.CacheRoot()
	if err := os.MkdirAll(root, 0o755); err != nil {
		return false
	}
	ignore := filepath.Join(root, ".gitignore")
	if info, err := os.Stat(ignore); err == nil && info.Mode().IsRegular() {
		return true
	}
	return os.WriteFile(ignore, []byte("# MACH's package caches for the commands it runs: never committed.\n*\n"), 0o644) == nil
}

// ---------------------------------------------------------------- what the project uses

// projectFiles are the files in folder and two levels below it (relative, slash-separated), leaving out dependency and
// build folders and hidden ones. A link to a folder is never walked into.
func (e *Env) projectFiles(folder string) []string {
	if names, ok := e.files[folder]; ok {
		return names
	}
	var out []string
	var walk func(dir, rel string, depth int)
	walk = func(dir, rel string, depth int) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		var dirs []string
		for _, entry := range entries {
			full := filepath.Join(dir, entry.Name())
			if entry.IsDir() || entry.Type()&os.ModeSymlink != 0 && isDir(full) {
				if entry.IsDir() && depth < searchDepth && !skipDirs[entry.Name()] && !strings.HasPrefix(entry.Name(), ".") {
					dirs = append(dirs, entry.Name())
				}
				continue
			}
			out = append(out, pathJoin(rel, entry.Name()))
		}
		sort.Strings(dirs)
		for _, d := range dirs {
			walk(filepath.Join(dir, d), pathJoin(rel, d), depth+1)
		}
	}
	walk(folder, "", 0)
	e.files[folder] = out
	return out
}

func pathJoin(rel, name string) string {
	if rel == "" {
		return name
	}
	return rel + "/" + name
}

func base(name string) string { return name[strings.LastIndex(name, "/")+1:] }

func (e *Env) uses(t *tool, folders []string) bool {
	for _, folder := range folders {
		for _, name := range e.projectFiles(folder) {
			if slices.Contains(t.notFiles, base(name)) {
				return false
			}
		}
	}
	for _, folder := range folders {
		names := e.projectFiles(folder)
		for _, name := range names {
			b := base(name)
			for _, pattern := range t.files {
				if suffix, ok := strings.CutPrefix(pattern, "*"); ok && strings.HasSuffix(b, suffix) || pattern == b {
					return true
				}
			}
		}
		if len(t.packageWords) == 0 {
			continue
		}
		for _, name := range names {
			if base(name) != "package.json" {
				continue
			}
			data, err := os.ReadFile(filepath.Join(folder, filepath.FromSlash(name)))
			if err != nil {
				continue
			}
			var pkg map[string]jsontext.Value
			if json.Unmarshal(data, &pkg) != nil {
				continue
			}
			for _, section := range []string{"dependencies", "devDependencies", "optionalDependencies"} {
				var deps map[string]jsontext.Value
				if json.Unmarshal(pkg[section], &deps) != nil {
					continue
				}
				for dep := range deps {
					for _, word := range t.packageWords {
						if strings.Contains(dep, word) {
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

// canWrite really writes there: a small file in the folder, or, when it does not exist, the folder itself (and any
// missing parents), each removed again. Tested once per folder per run.
func (e *Env) canWrite(folder string) bool {
	if ok, done := e.writable[folder]; done {
		return ok
	}
	ok := false
	switch {
	case isDir(folder):
		b := make([]byte, 3)
		_, _ = rand.Read(b)
		probe := filepath.Join(folder, fmt.Sprintf(".mach-write-check-%d-%s", os.Getpid(), hex.EncodeToString(b)))
		if f, err := os.OpenFile(probe, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644); err == nil {
			f.Close()
			ok = os.Remove(probe) == nil
		}
	case !exists(folder) && !isLink(folder):
		var made []string
		here := folder
		for !exists(here) && filepath.Dir(here) != here {
			made = append(made, here)
			here = filepath.Dir(here)
		}
		if isDir(here) {
			ok = true
			for i := len(made) - 1; i >= 0; i-- {
				if os.Mkdir(made[i], 0o755) != nil {
					ok = false
					break
				}
			}
			for _, path := range made {
				_ = os.Remove(path)
			}
		}
	}
	e.writable[folder] = ok
	return ok
}

// ---------------------------------------------------------------- the setting

// Pair is one entry of the setting.
type Pair struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// Setting is commands.env as written (placeholders not yet filled), in the file's order, and the entries left out, each
// with why.
type Setting struct {
	Given    []Pair   `json:"given"`
	Problems []string `json:"problems"`
}

// Value is the setting's value for name, and whether it gives one.
func (s Setting) Value(name string) (string, bool) {
	for _, p := range s.Given {
		if p.Name == name {
			return p.Value, true
		}
	}
	return "", false
}

// Setting reads commands.env from .factory/config.json, once per run. A settings file that cannot be read gives an empty
// setting: the project's commands still run.
func (e *Env) Setting() Setting {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.readSetting()
}

func (e *Env) readSetting() Setting {
	if e.setting != nil {
		return *e.setting
	}
	s := ReadSetting(e.Project)
	e.setting = &s
	return s
}

// ReadSetting is commands.env of the project, read now.
func ReadSetting(project string) Setting {
	s := Setting{}
	var config struct {
		Commands struct {
			Env jsontext.Value `json:"env"` // any shape: a person may write anything, and it is said, not refused
		} `json:"commands"`
	}
	data, err := os.ReadFile(filepath.Join(project, ".factory", "config.json"))
	if err != nil || json.Unmarshal(data, &config) != nil {
		return s
	}
	raw := config.Commands.Env
	if len(raw) == 0 || raw.Kind() == 'n' {
		return s
	}
	if raw.Kind() != '{' {
		s.Problems = append(s.Problems, SettingName+" is not a map of names to values, so none of it is used.")
		return s
	}
	dec := jsontext.NewDecoder(bytes.NewReader(raw))
	if _, err := dec.ReadToken(); err != nil {
		return s
	}
	for dec.PeekKind() != '}' {
		tok, err := dec.ReadToken()
		if err != nil {
			return s
		}
		name := tok.String()
		value, err := dec.ReadValue()
		if err != nil {
			return s
		}
		var text string
		switch {
		case !nameRe.MatchString(name):
			s.Problems = append(s.Problems, fmt.Sprintf("'%s' is not an environment variable name (letters, digits and _, not starting with a digit), so it is left out.", name))
		case value.Kind() != '"' || json.Unmarshal(value, &text) != nil:
			s.Problems = append(s.Problems, fmt.Sprintf("%s's value is not text (write it in quotes), so it is left out.", name))
		default:
			s.Given = append(s.Given, Pair{name, text})
		}
	}
	return s
}

func (e *Env) fill(value string) string {
	if strings.Contains(value, "{cache}") {
		e.ensureCacheRoot()
	}
	return placeholderRe.ReplaceAllStringFunc(value, func(m string) string {
		if m == "{project}" {
			return e.Project
		}
		return e.CacheRoot()
	})
}

// Anchored is a setting's value as the command receives it: a cache folder given as a relative path is taken from the
// project's own folder, never from the checkout the command runs in, so the project has one cache and not one for each
// ticket. Any other value is used as written.
func Anchored(name, value, project string) string {
	if !cacheFolderVariables[name] || value == "" || strings.HasPrefix(value, "~") || filepath.IsAbs(value) {
		return value
	}
	return filepath.Join(project, value)
}

// SettingNotes are plain words about names in the setting that change more than a cache. Nothing is refused for them.
func SettingNotes(given []Pair) []string {
	var notes []string
	for _, p := range given {
		name, value := p.Name, p.Value
		switch {
		case name == "PATH":
			notes = append(notes, "PATH replaces the whole search path for the project's commands (it is not added to); MACH still checks that a "+
				"command's program exists with your own PATH.")
		case name == "HOME":
			notes = append(notes, "HOME makes the project's commands find their settings, sign-ins and caches under that folder instead of yours.")
		case strings.HasPrefix(name, "GIT_"):
			notes = append(notes, name+" applies to the project's own commands only, never to the Git commands MACH runs itself.")
		case name == "PYTHONDONTWRITEBYTECODE":
			notes = append(notes, "PYTHONDONTWRITEBYTECODE replaces MACH's own value (1), so the project's commands may leave Python byte code in a checkout.")
		}
		if cacheFolderVariables[name] && value != "" && !filepath.IsAbs(value) && !strings.HasPrefix(value, "~") && !strings.HasPrefix(value, "{") {
			notes = append(notes, fmt.Sprintf("%s is a relative path, so MACH takes it from the project's main folder (%s=%s there), not from each "+
				"ticket's checkout: one cache for the project. Write {cache}/<name> or a full path to say so yourself.", name, name, value))
		}
		if credentialRe.MatchString(name) {
			notes = append(notes, name+" looks like a credential. .factory/config.json is committed with the project: never put a secret in it.")
		}
	}
	return notes
}

// ---------------------------------------------------------------- the plan

// Actions a Row may say.
const (
	ActionNone    = "none"    // the usual cache can be written (or is used as it is): nothing is set
	ActionCommand = "command" // the command sets the variable itself
	ActionSetting = "setting" // commands.env sets it
	ActionYours   = "yours"   // the person set it
	ActionMoved   = "moved"   // MACH points it into .factory/cache
	ActionCannot  = "cannot"  // it cannot be written and MACH has no variable to move it with
)

// Row is what MACH does about one tool the project uses.
type Row struct {
	Tool     string `json:"tool"`
	Key      string `json:"key"`
	Variable string `json:"variable,omitempty"` // "" for a tool MACH never moves
	Usual    string `json:"usual,omitempty"`    // "" when the person, the setting or the command chose
	Writable *bool  `json:"writable"`           // nil when not tested
	Action   string `json:"action"`
	To       string `json:"to,omitempty"`
	Note     string `json:"note,omitempty"`
	Suggest  string `json:"suggest,omitempty"`
}

// Plan says, for each tool the project (or the checkout work, "" for none) uses, its usual cache, whether it can be
// written, and what MACH does about it. leading are the variable names the command sets itself. It writes nothing but
// the throwaway probe; the doctor shows it.
func (e *Env) Plan(work string, leading []string) []Row {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.plan(work, leading)
}

func (e *Env) plan(work string, leading []string) []Row {
	setting := e.readSetting()
	folders := []string{e.Project}
	if work != "" && filepath.Clean(work) != filepath.Clean(e.Project) {
		folders = append(folders, work)
	}
	var rows []Row
	for _, t := range tools {
		if !e.uses(t, folders) {
			continue
		}
		row := Row{Tool: t.label, Key: t.key, Variable: t.variable, Action: ActionNone, Note: t.note, Suggest: t.suggest}
		names := t.names()
		switch {
		case slices.ContainsFunc(names, func(n string) bool { return slices.Contains(leading, n) }):
			row.Action = ActionCommand
		case slices.ContainsFunc(names, func(n string) bool { _, ok := setting.Value(n); return ok }):
			row.Action = ActionSetting
		case slices.ContainsFunc(names, func(n string) bool { return e.get(n) != "" }) || t.already != nil && t.already(e):
			row.Action = ActionYours
		}
		if row.Action != ActionNone {
			rows = append(rows, row)
			continue
		}
		row.Usual = t.usual(e)
		if t.onlyIfAbsent && exists(row.Usual) {
			rows = append(rows, row) // what is there is used as it is, written to or not
			continue
		}
		ok := true
		if len(t.writes) > 0 && isDir(row.Usual) {
			for _, part := range t.writes {
				ok = e.canWrite(filepath.Join(row.Usual, filepath.FromSlash(part))) && ok
			}
		} else {
			ok = e.canWrite(row.Usual)
		}
		row.Writable = &ok
		if !ok {
			if t.variable == "" {
				row.Action = ActionCannot
			} else {
				row.Action, row.To = ActionMoved, filepath.Join(e.CacheRoot(), t.key)
			}
		}
		rows = append(rows, row)
	}
	return rows
}

// keepSettings links the person's own settings files from the tool's usual folder into the one MACH points it at, and says
// which are there. A link MACH made earlier whose file is gone is taken away. Anything else already in the new folder is
// left as it is, and where a link cannot be made the tool simply runs without that file.
func keepSettings(t *tool, usual, folder string) []string {
	var kept []string
	for _, name := range t.keep {
		source, link := filepath.Join(usual, name), filepath.Join(folder, name)
		if isLink(link) && !exists(link) {
			_ = os.Remove(link)
		}
		f, err := os.Open(source)
		if err != nil {
			continue // not there, or not readable from here
		}
		f.Close()
		if !exists(link) && !isLink(link) {
			if os.Symlink(source, link) != nil {
				continue
			}
		}
		a, errA := filepath.EvalSymlinks(link)
		b, errB := filepath.EvalSymlinks(source)
		if isLink(link) && errA == nil && errB == nil && a == b {
			kept = append(kept, name)
		}
	}
	return kept
}

// ---------------------------------------------------------------- the environment

// Moved is one cache MACH pointed elsewhere during this run.
type Moved struct {
	Tool     string `json:"tool"`
	Variable string `json:"variable"`
	To       string `json:"to"`    // as a person reads it: relative to the project, or with ~
	Usual    string `json:"usual"` // likewise
	Note     string `json:"note,omitempty"`
	key      string
}

// For is the environment for one project command run in work (a ticket's checkout, a lane's, or the project's own folder;
// "" for the project's own folder), as "NAME=value" for proc.Cmd.Env, and the command with its leading VAR=value words
// taken off.
func (e *Env) For(work string, argv []string) (environ, command []string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	command = append([]string(nil), argv...)
	type kv struct{ name, value string }
	var leading []kv
	for len(command) > 0 && leadingRe.MatchString(command[0]) {
		name, value, _ := strings.Cut(command[0], "=")
		leading = append(leading, kv{name, value})
		command = command[1:]
	}
	names := make([]string, len(leading))
	for i, l := range leading {
		names[i] = l.name
	}
	set := map[string]string{}
	for _, row := range e.plan(work, names) {
		if row.Action != ActionMoved || !e.ensureCacheRoot() {
			continue
		}
		if err := os.Mkdir(row.To, 0o755); err != nil && !os.IsExist(err) {
			continue
		}
		t := toolByKey(row.Key)
		set[t.variable] = t.valueFor(row.To)
		note := t.note
		if kept := keepSettings(t, row.Usual, row.To); len(kept) > 0 && t.keptNote != "" {
			verb, links := "are", "links"
			if len(kept) == 1 {
				verb, links = "is", "a link"
			}
			note = strings.NewReplacer("{names}", strings.Join(kept, " and "), "{verb}", verb, "{links}", links).Replace(t.keptNote)
		}
		e.addMoved(t.key, Moved{Tool: t.label, Variable: t.variable, To: e.shown(row.To), Usual: e.shown(row.Usual), Note: note})
	}
	set["PYTHONDONTWRITEBYTECODE"] = "1"
	if work == "" {
		work = e.Project
	}
	number := e.checkoutNumber(work)
	set[IndexVariable] = strconv.Itoa(number)
	set[PortVariable] = strconv.Itoa(PortBase(number))
	for _, p := range e.readSetting().Given {
		set[p.Name] = Anchored(p.Name, e.fill(p.Value), e.Project)
	}
	for _, l := range leading {
		set[l.name] = l.value
	}
	for _, kv := range e.personList {
		name, _, _ := strings.Cut(kv, "=")
		if _, over := set[name]; !over {
			environ = append(environ, kv)
		}
	}
	added := make([]string, 0, len(set))
	for name := range set {
		added = append(added, name)
	}
	sort.Strings(added)
	for _, name := range added {
		environ = append(environ, name+"="+set[name])
	}
	return environ, command
}

func (e *Env) addMoved(key string, m Moved) {
	m.key = key
	for i := range e.moved {
		if e.moved[i].key == key {
			e.moved[i] = m
			return
		}
	}
	e.moved = append(e.moved, m)
}

// Moved are the caches MACH pointed elsewhere during this run, for the station's own answer.
func (e *Env) Moved() []Moved {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]Moved(nil), e.moved...)
}

// Notices are one sentence for each cache MACH pointed elsewhere during this run; none when nothing was changed.
func (e *Env) Notices() []string {
	var out []string
	for _, m := range e.Moved() {
		s := fmt.Sprintf("%s: its usual cache at %s cannot be written from here, %s, so MACH pointed %s at %s for the commands it runs. "+
			"Nobody's settings were changed.", m.Tool, m.Usual, why, m.Variable, m.To)
		if m.Note != "" {
			s += " " + m.Note
		}
		out = append(out, s)
	}
	return out
}

// shown is a path as a person reads it: relative to the project, or with ~ for the home folder.
func (e *Env) shown(path string) string {
	if rel, err := filepath.Rel(e.Project, path); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return filepath.ToSlash(rel)
	}
	if home := e.home(); home != "" {
		if rel, err := filepath.Rel(home, path); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return "~/" + filepath.ToSlash(rel)
		}
	}
	return path
}
