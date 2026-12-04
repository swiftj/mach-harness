// Package faults is the intent station's faults.py (skills/intent/scripts/faults.py) for this program: MACH's own internal
// errors, recorded on this machine so a person can report them with /mach report.
//
// A Python script installs faults.py's hook on sys.excepthook; an uncaught exception is recorded in
// .factory/local/faults/<id>.json and then Python prints its traceback and exits with status 1. Here the uncaught exception
// is a panic: main defers the function Install returns, which recovers it, writes the record faults.py would write (same
// file, same fields, same rules for the folder, the count and pruning), prints the panic and the Go stack on stderr and
// exits with status 1.
//
// What differs from a record Python writes, because there is no Python here:
//   - "traceback" holds the Go frames of this program (outermost first), each {"file": "apps/station/<path>", "line",
//     "function": "<package>.<function>"}; "frames_outside_mach" counts the Go standard library's frames between main and
//     the panic. The fingerprint (and so the id) is made from these, so a Go fault never shares a record with a Python one.
//   - "exception" is the Go type of the panic value ("runtime.boundsError", "string"), or the name a value gives through
//     PyName() string.
//   - "message" is always null and "message_left_out" true: the redaction helpers (the ticket station's issue_rules.py and
//     the intent station's scan.py) are Python, so the message is left out, as faults.py does when it cannot load them.
//   - "python" holds the Go version (runtime.Version()).
package faults

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"runtime/debug"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"mach/station/internal/pyjson"
)

const (
	Schema         = 1
	MaxRecords     = 50
	MaxFrames      = 30
	MaxSourceBytes = 2_000_000
	ExecutionEnv   = "MACH_EXECUTION_ID" // set by the Factory's executor on every supervised run
	module         = "mach/station/"
)

var (
	idRE          = regexp.MustCompile(`^[0-9a-f]{12}$`)
	fingerprintRE = regexp.MustCompile(`^[0-9a-f]{64}$`)
	versionRE     = regexp.MustCompile(`^[0-9A-Za-z.+-]{1,40}$`)
	nameRE        = regexp.MustCompile(`^[A-Za-z_<][A-Za-z0-9_.<>]{0,120}$`)
	// COMMAND_RE: Python's \s spelled out.
	commandRE = regexp.MustCompile(`add_parser\([\t\n\x0b\x0c\r\x1c-\x1f \x{85}\x{a0}\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}]*["']([a-z][a-z0-9-]{0,30})["']`)
)

// Now is datetime.now(timezone.utc); tests replace it.
var Now = func() time.Time { return time.Now().UTC() }

// what the handler uses of the process, replaced by the tests
var (
	stderr io.Writer = os.Stderr
	exit             = os.Exit
	args             = func() []string { return os.Args[1:] }
)

func dollar(re *regexp.Regexp, s string) bool {
	return re.MatchString(s) || strings.HasSuffix(s, "\n") && re.MatchString(s[:len(s)-1])
}

// install is where faults.py was found: its skills folder and whether MACH was put in by its installer.
type install struct {
	script         string // realpath of the script
	skills         string
	projectInstall bool
}

// locate is the entry-point line's search: <the script's skills folder>/{intent,mach-intent}/scripts/faults.py.
func locate(script string) *install {
	if script == "" {
		return nil
	}
	abs, err := filepath.Abs(script)
	if err != nil {
		return nil
	}
	parts := strings.Split(abs, "/")
	if len(parts) < 4 {
		return nil
	}
	base := strings.Join(parts[:len(parts)-3], "/") // abspath(__file__).rsplit(os.sep, 3)[0]
	for _, folder := range []string{"intent", "mach-intent"} {
		path := filepath.Join(base, folder, "scripts", "faults.py")
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
			here := filepath.Dir(realpath(path))
			return &install{script: realpath(script), skills: filepath.Dir(filepath.Dir(here)),
				projectInstall: strings.HasPrefix(filepath.Base(filepath.Dir(here)), "mach-")}
		}
	}
	return nil
}

// Install is faults.install(script) for this program: `defer faults.Install(script)()` first thing in main. script is the
// path of the Python script this program stands for (build.py); faults.py is looked for beside its skill folder, as the
// script's own entry point does. On a panic the returned function records the internal error (where faults.py is
// installed and the run belongs to a MACH project), prints the panic and its stack on stderr, and exits with status 1, as
// Python does after an uncaught exception. Without a panic it does nothing.
func Install(script string) func() {
	found := locate(script)
	return func() {
		value := recover()
		if value == nil {
			return
		}
		stack := debug.Stack()
		kept, outside := frames()
		if found != nil {
			cwd, _ := os.Getwd()
			found.handle(value, kept, outside, append([]string{script}, args()...), environ(), cwd)
		}
		fmt.Fprintf(stderr, "panic: %v\n\n%s", value, stack)
		exit(1)
	}
}

func environ() map[string]string {
	env := map[string]string{}
	for _, pair := range os.Environ() {
		if key, value, ok := strings.Cut(pair, "="); ok {
			env[key] = value
		}
	}
	return env
}

// handle is the hook's body: record an internal error, never letting the recording change what happens next.
func (in *install) handle(value any, kept []*pyjson.Map, outside int, argv []string, env map[string]string, cwd string) {
	defer func() { _ = recover() }()
	_, _ = in.record(value, kept, outside, argv, env, cwd)
}

// ---- paths and names inside MACH ----

func (in *install) skillName(folder string) string {
	if !in.projectInstall {
		return folder
	}
	if folder == "mach" {
		return "run"
	}
	if rest, ok := strings.CutPrefix(folder, "mach-"); ok {
		return rest
	}
	return ""
}

// machPath is faults.mach_path: a file's path inside MACH (`build/scripts/build.py`, `bin/mach`), or "".
func (in *install) machPath(filename string) string {
	real := realpath(filename)
	if rest, ok := strings.CutPrefix(real, in.skills+"/"); ok {
		parts := strings.Split(rest, "/")
		if len(parts) == 3 && parts[1] == "scripts" {
			if skill := in.skillName(parts[0]); skill != "" {
				return skill + "/scripts/" + parts[2]
			}
		}
		return ""
	}
	if filepath.Base(real) == "mach" && filepath.Base(filepath.Dir(real)) == "bin" {
		return "bin/mach"
	}
	return ""
}

// frames is faults.frames for a Go panic, called while it unwinds: this program's own frames from main to the panic,
// outermost first, and how many frames of other code lie between.
func frames() ([]*pyjson.Map, int) {
	pcs := make([]uintptr, 256)
	n := runtime.Callers(1, pcs)
	iter := runtime.CallersFrames(pcs[:n])
	var all []runtime.Frame
	for {
		frame, more := iter.Next()
		all = append(all, frame)
		if !more {
			break
		}
	}
	start := 0
	for i, frame := range all {
		if frame.Function == "runtime.gopanic" {
			start = i + 1
			break
		}
	}
	for start < len(all) && strings.HasPrefix(all[start].Function, "runtime.") { // the runtime's own raising (panicIndex, sigpanic)
		start++
	}
	var kept []*pyjson.Map
	outside := 0
	for i := start; i < len(all); i++ {
		frame := all[i]
		if strings.HasPrefix(frame.Function, module) || strings.HasPrefix(frame.Function, "main.") {
			kept = append(kept, pyjson.M("file", goFile(frame.File), "line", frame.Line, "function", goFunction(frame.Function)))
		} else {
			outside++
		}
		if frame.Function == "main.main" {
			break
		}
	}
	for i, j := 0, len(kept)-1; i < j; i, j = i+1, j-1 {
		kept[i], kept[j] = kept[j], kept[i]
	}
	if len(kept) > MaxFrames {
		kept = kept[len(kept)-MaxFrames:]
	}
	return kept, outside
}

// goFile is a source file's path inside the repository: apps/station/...
func goFile(file string) string {
	if i := strings.LastIndex(file, "/apps/station/"); i >= 0 {
		return file[i+1:]
	}
	if rest, ok := strings.CutPrefix(file, module); ok { // built with -trimpath
		return "apps/station/" + rest
	}
	return filepath.Base(file)
}

// goFunction is a function's name without its package path, as NAME_RE allows it: "claim.Watch", "build.Cell.Task", or "?".
func goFunction(name string) string {
	name = name[strings.LastIndex(name, "/")+1:]
	name = strings.NewReplacer("(*", "", ")", "", "(", "").Replace(name)
	if nameRE.MatchString(name) {
		return name
	}
	return "?"
}

// exceptionName is faults.exception_name for a panic value.
func exceptionName(value any) string {
	name := strings.TrimLeft(fmt.Sprintf("%T", value), "*")
	if named, ok := value.(interface{ PyName() string }); ok {
		name = named.PyName()
	}
	if nameRE.MatchString(name) {
		return name
	}
	return "Exception"
}

func source(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	raw, _ := io.ReadAll(io.LimitReader(f, MaxSourceBytes))
	return string(raw)
}

// command is faults.command: the sub-command names typed, and only names MACH's own argparse code declares.
func command(script string, argv []string) []string {
	names := map[string]bool{}
	folder := filepath.Dir(script)
	paths := []string{script}
	if entries, err := os.ReadDir(folder); err == nil {
		var files []string
		for _, entry := range entries {
			if strings.HasSuffix(entry.Name(), ".py") {
				files = append(files, entry.Name())
			}
		}
		sort.Strings(files)
		for i, name := range files {
			if i >= 60 {
				break
			}
			paths = append(paths, filepath.Join(folder, name))
		}
	}
	for _, path := range paths {
		for _, m := range commandRE.FindAllStringSubmatch(source(path), -1) {
			names[m[1]] = true
		}
	}
	found := []string{}
	for _, token := range argv[min(1, len(argv)):] {
		if strings.HasPrefix(token, "-") {
			continue
		}
		if names[token] {
			found = append(found, token)
			if len(found) == 3 {
				break
			}
		} else if len(found) > 0 {
			break
		}
	}
	return found
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

// projectRoot is faults.project_root: --project when it names one, else the folder above that has .factory; "" for none.
func projectRoot(argv []string, cwd string) string {
	given := ""
	for index, token := range argv {
		if token == "--project" && index+1 < len(argv) {
			given = argv[index+1]
		} else if value, ok := strings.CutPrefix(token, "--project="); ok {
			given = value
		}
	}
	if given != "" {
		path := given
		if !strings.HasPrefix(given, "/") {
			path = strings.TrimSuffix(cwd, "/") + "/" + given
			if cwd == "" {
				path = given
			}
		}
		path = realpath(path)
		if isDir(filepath.Join(path, ".factory")) {
			return path
		}
	}
	start := realpath(cwd)
	parts := strings.Split(start, "/")
	for index := len(parts) - 2; index > 0; index-- {
		if parts[index] == "worktrees" && parts[index-1] == ".factory" {
			if root := strings.Join(parts[:index-1], "/"); root != "" {
				return root
			}
			return "/"
		}
	}
	folder := start
	for {
		if isDir(filepath.Join(folder, ".factory")) {
			return folder
		}
		parent := filepath.Dir(folder)
		if parent == folder {
			return ""
		}
		folder = parent
	}
}

// machVersion is faults.mach_version: MACH's version and how it is installed.
func (in *install) machVersion(root string) *pyjson.Map {
	type candidate struct{ path, kind string }
	var candidates []candidate
	if !in.projectInstall {
		candidates = append(candidates, candidate{filepath.Join(filepath.Dir(in.skills), ".claude-plugin", "plugin.json"), "plugin"})
	}
	if root != "" {
		candidates = append(candidates, candidate{filepath.Join(root, ".factory", ".mach-manifest.json"), "project"})
	}
	for _, c := range candidates {
		data := pyjson.Dict(readJSON(c.path, 65536))
		if version, ok := data.Get("version").(string); ok && dollar(versionRE, version) {
			return pyjson.M("version", version, "install", c.kind)
		}
	}
	var install any
	if in.projectInstall {
		install = "project"
	}
	return pyjson.M("version", nil, "install", install)
}

// readJSON is open(path, encoding="utf-8") then json.loads(handle.read(limit)): limit characters, nil on any failure.
func readJSON(path string, limit int) any {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return nil
	}
	raw, err := os.ReadFile(path)
	if err != nil || !utf8.Valid(raw) {
		return nil
	}
	if utf8.RuneCount(raw) > limit {
		raw = []byte(string([]rune(string(raw))[:limit]))
	}
	v, err := pyjson.Loads(raw)
	if err != nil {
		return nil
	}
	return v
}

func now() string { return Now().UTC().Format("2006-01-02T15:04:05") + "Z" }

// ---- the record ----

func folder(root string) string { return filepath.Join(root, ".factory", "local", "faults") }

func isLink(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode()&os.ModeSymlink != 0
}

// writePrivate is faults.write_private: a file only this user can read, written atomically, in a folder never followed
// through a link.
func writePrivate(path, text string) error {
	local := filepath.Dir(filepath.Dir(path))
	for _, part := range []string{local, filepath.Dir(path)} {
		if isLink(part) {
			return fmt.Errorf("a link stands where the private folder belongs")
		}
		if !isDir(part) {
			if err := os.Mkdir(part, 0o700); err != nil {
				return err
			}
		}
	}
	ignore := filepath.Join(filepath.Dir(path), ".gitignore")
	if _, err := os.Stat(ignore); err != nil { // os.path.exists: a dangling link counts as missing, and is written through
		if err := os.WriteFile(ignore, []byte("*\n"), 0o666); err != nil {
			return err
		}
	}
	if isLink(path) {
		return fmt.Errorf("a link stands where the record belongs")
	}
	temporary := path + ".tmp"
	out, err := os.OpenFile(temporary, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, err = out.WriteString(text)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(temporary, path)
}

func fingerprint(script, exception string, innermost *pyjson.Map) string {
	where := "\n"
	if innermost != nil {
		where = pyjson.PyStr(innermost.Get("file")) + "\n" + pyjson.PyStr(innermost.Get("function"))
	}
	sum := sha256.Sum256([]byte(script + "\n" + exception + "\n" + where))
	return hex.EncodeToString(sum[:])
}

// readRecord is faults.read: a record, or nil when it is a link, unreadable, or not one.
func readRecord(path string) *pyjson.Map {
	if isLink(path) {
		return nil
	}
	data := pyjson.Dict(readJSON(path, 1_000_000))
	if data == nil || !dollar(idRE, pyjson.PyStr(data.Get("id"))) || !dollar(fingerprintRE, pyjson.PyStr(data.Get("fingerprint"))) {
		return nil
	}
	return data
}

// pyInt is int(value or 0) for a value read from JSON; false where Python raises.
func pyInt(value any) (int64, bool) {
	switch x := value.(type) {
	case nil:
		return 0, true
	case bool:
		if x {
			return 1, true
		}
		return 0, true
	case int64:
		return x, true
	case float64:
		if x != x || x > 9.2e18 || x < -9.2e18 {
			return 0, false
		}
		return int64(x), true
	case string:
		if x == "" {
			return 0, true
		}
		n, err := strconv.ParseInt(strings.ReplaceAll(strings.TrimSpace(x), "_", ""), 10, 64)
		return n, err == nil && !strings.HasPrefix(strings.TrimSpace(x), "_") && !strings.Contains(x, "__")
	case []any:
		if len(x) == 0 {
			return 0, true
		}
	case *pyjson.Map:
		if x.Len() == 0 {
			return 0, true
		}
	}
	return 0, false
}

// record is faults.record: write one internal error. Returns the record's path, or "" when there is no project to record it in.
func (in *install) record(value any, kept []*pyjson.Map, outside int, argv []string, env map[string]string, cwd string) (string, error) {
	root := projectRoot(argv, cwd)
	if root == "" {
		return "", nil
	}
	name := in.machPath(in.script)
	if name == "" {
		name = filepath.Base(in.script)
		if r := []rune(name); len(r) > 60 {
			name = string(r[:60])
		}
	}
	exception := exceptionName(value)
	var innermost *pyjson.Map
	if len(kept) > 0 {
		innermost = kept[len(kept)-1]
	}
	fp := fingerprint(name, exception, innermost)
	names := command(in.script, argv)
	path := filepath.Join(folder(root), fp[:12]+".json")
	moment := now()
	data := readRecord(path)
	if data != nil && data.Get("fingerprint") == fp {
		count, ok := pyInt(data.Get("count"))
		if !ok {
			return "", fmt.Errorf("int() of the record's count")
		}
		data.Set("count", count+1)
		data.Set("last_seen", moment)
	} else {
		data = pyjson.M("schema", Schema, "id", fp[:12], "fingerprint", fp, "first_seen", moment, "last_seen", moment, "count", 1, "reported", nil)
	}
	traceback := make([]any, len(kept))
	for i, frame := range kept {
		traceback[i] = frame
	}
	data.Update(pyjson.M("mach", in.machVersion(root), "script", name, "command", names, "exception", exception, "message", nil,
		"message_left_out", true, "traceback", traceback, "frames_outside_mach", outside,
		"platform", platformFacts(), "python", cut(runtime.Version(), 20), "supervised", env[ExecutionEnv] != ""))
	if err := writePrivate(path, pyjson.DumpsWith(data, pyjson.Options{Indent: 2, SortKeys: true})+"\n"); err != nil {
		return "", err
	}
	prune(folder(root), path)
	return path, nil
}

func cut(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

func platformFacts() *pyjson.Map {
	system, release, machine := uname()
	return pyjson.M("system", cut(system, 40), "release", cut(release, 40), "machine", cut(machine, 40))
}

// prune is faults.prune: at most MaxRecords; the reported ones go first, then the least recently seen.
func prune(where, keep string) {
	entries, err := os.ReadDir(where)
	if err != nil {
		return
	}
	var paths []string
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasSuffix(name, ".json") && dollar(idRE, name[:len(name)-5]) {
			paths = append(paths, filepath.Join(where, name))
		}
	}
	if len(paths) <= MaxRecords {
		return
	}
	type dated struct {
		unreported bool
		lastSeen   string
		path       string
	}
	var all []dated
	for _, path := range paths {
		data := readRecord(path)
		lastSeen := ""
		if v := data.Get("last_seen"); pyjson.Truthy(v) {
			lastSeen = pyjson.PyStr(v)
		}
		all = append(all, dated{data.Get("reported") == nil, lastSeen, path})
	}
	sort.Slice(all, func(i, j int) bool {
		a, b := all[i], all[j]
		if a.unreported != b.unreported {
			return !a.unreported
		}
		if a.lastSeen != b.lastSeen {
			return a.lastSeen < b.lastSeen
		}
		return a.path < b.path
	})
	for _, item := range all[:len(paths)-MaxRecords] {
		if item.path != keep {
			_ = os.Remove(item.path)
		}
	}
}
