// Package apps opens, finds and stops MACH's two browser apps for a project: Product Studio (mach-studio) and the
// Factory Floor (mach-observer). Every step is decided here, with no judgement left to whoever runs it:
//
//  1. Which program: a copy built in a MACH checkout when it says it is this release (or "dev"); otherwise
//     .factory/bin/<program>, which the setup area's `mach programs` first brings to this release (the same download
//     and checks as installing). A program that cannot be fetched never stops the app: the one here is used, and the
//     answer says why and how to bring it up to date.
//  2. Whether one runs: the program holds an exclusive lock on its folder's `lock` file while it runs, and writes
//     host.json (its release, process, port and project) and `link` (the next unused one-time link) beside it. The
//     running release is reused; an older one is stopped and the right one started. Which process it is: the one
//     host.json names (when that process holds the lock, or names this project on its command line), else the one
//     holding the lock, else the one process of this program whose command line names this project. Always one
//     running this program, so nothing else is ever signalled. Asked to end, then killed if it still holds the lock.
//  3. Starting: in its own session, detached, output appended to app.log in its folder, with --project and --mach
//     (this program), and --no-open for Product Studio.
//  4. Opening: only a loopback one-time link, given to this computer's own opener (open, xdg-open) and nothing else.
//     Once opened it is spent, so the answer gives the next one.
//
// Nothing here ever starts a program, signals one or opens a browser while MACH_APP_NO_START is set.
package apps

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"mach/internal/refusal"
	"mach/internal/store"
)

// NoStartEnv, when set to anything, keeps every program from being started or signalled and every browser closed.
const NoStartEnv = "MACH_APP_NO_START"

// ExecutionEnv is set inside a supervised Factory execution, where no app is ever opened or replaced.
const ExecutionEnv = "MACH_EXECUTION_ID"

var (
	linkRE    = regexp.MustCompile(`^http://127\.0\.0\.1:\d{1,5}/\?t=[A-Za-z0-9_-]{16,}$`)
	printedRE = regexp.MustCompile(`(?m)^Open: (\S+)\s*$`)
)

// App is one of the two apps.
type App struct {
	Key     string // "studio" or "floor"
	Title   string // how a person reads it at the start of a sentence
	Program string // the program's file name
	Folder  string // its own folder in the project: lock, host.json, link, app.log
	Build   string // a copy built in a MACH checkout, relative to the checkout
}

// Studio and Floor are the two apps.
var (
	Studio = App{"studio", "Product Studio", "mach-studio", ".factory/local/studio", "apps/studio/bin/mach-studio"}
	Floor  = App{"floor", "The Factory Floor", "mach-observer", ".factory/local/observer", "apps/observer/bin/mach-observer"}
)

func appOf(key string) App {
	if key == "floor" {
		return Floor
	}
	return Studio
}

// short is the app's name inside a sentence: "the Factory Floor", "Product Studio".
func (a App) short() string {
	if a.Key == "floor" {
		return "the Factory Floor"
	}
	return "Product Studio"
}

// plain is its name with no article: "Factory Floor", "Product Studio".
func (a App) plain() string { return strings.TrimPrefix(a.Title, "The ") }

// Result is the answer of opening, giving the link of, or stopping an app. Fields not known are left out.
type Result struct {
	App            string   `json:"app"`
	Action         string   `json:"action,omitzero"`
	Opened         bool     `json:"opened"`
	Running        string   `json:"running,omitzero"` // "started", "replaced" or "already"
	Version        string   `json:"version,omitzero"`
	Link           string   `json:"link,omitzero"`
	Program        string   `json:"program,omitzero"`
	UpdatedProgram bool     `json:"updated_program"`
	Log            string   `json:"log,omitzero"`
	InWords        []string `json:"in_words"`
	Problem        string   `json:"problem,omitzero"`
}

// Words is the answer's sentences, one per line.
func (r Result) Words() string { return strings.Join(r.InWords, "\n") }

// stop is the end of an action that has nothing running and nothing to give: its sentence says why and what to do.
type stop struct{ code, sentence string }

func (s *stop) Error() string { return s.sentence }

func stopf(code, format string, args ...any) *stop { return &stop{code, fmt.Sprintf(format, args...)} }

// Host is what an app's host.json records while it runs (written by the app itself; read only here).
type Host struct {
	Program string     `json:"program"`
	Version string     `json:"version"`
	PID     int        `json:"pid"`
	Port    int        `json:"port"`
	Project string     `json:"project"`
	Rest    store.Rest `json:"-"`
}

// running is the app found running for the project: its process (0 when it cannot be told) and release ("" unknown).
type running struct {
	pid     int
	version string
}

// worker is one action's world: the project, the needs and the system it acts through.
type worker struct {
	ctx     context.Context
	project string
	n       Needs
	sys     System
}

func (w *worker) folder(a App) string { return filepath.Join(w.project, filepath.FromSlash(a.Folder)) }
func (w *worker) lock(a App) string   { return filepath.Join(w.folder(a), "lock") }

// commandName is how a person types the command that opens a.
func (w *worker) commandName(a App) string {
	plugin := w.n.Plugin != nil && w.n.Plugin(w.project)
	switch {
	case a.Key == "studio" && plugin:
		return "/mach:studio"
	case a.Key == "studio":
		return "/mach-studio"
	case plugin:
		return "/mach:run floor"
	}
	return "/mach floor"
}

// privateFile is a small regular file's text, never followed through a link; "" and false when it is not one.
func privateFile(path string, limit int64) (string, bool) {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > limit {
		return "", false
	}
	data, err := os.ReadFile(path)
	if err != nil || int64(len(data)) > limit {
		return "", false
	}
	return string(data), true
}

// readLink is the app's next unused link, when it is a loopback one-time link.
func readLink(folder string) string {
	text, _ := privateFile(filepath.Join(folder, "link"), 4096)
	text = strings.TrimSpace(text)
	if linkRE.MatchString(text) {
		return text
	}
	return ""
}

func readHost(folder string) Host {
	var h Host
	text, ok := privateFile(filepath.Join(folder, "host.json"), 4096)
	if !ok || store.Unmarshal([]byte(text), &h) != nil {
		return Host{}
	}
	return h
}

// namesProject reports whether a command line passes exactly this project with --project.
func namesProject(words, project string) bool {
	return strings.Contains(" "+words+" ", " --project "+project+" ")
}

// sameFolder reports whether a folder a host file names is this project, both resolved.
func sameFolder(given, project string) bool {
	if given == "" {
		return false
	}
	resolve := func(p string) string {
		if r, err := filepath.EvalSymlinks(p); err == nil {
			return r
		}
		return filepath.Clean(p)
	}
	return resolve(given) == resolve(project)
}

func firstWordBase(words string) string {
	f := strings.Fields(words)
	if len(f) == 0 {
		return ""
	}
	return filepath.Base(f[0])
}

// isProgram reports whether a live process, not this one, runs the program named exactly a.Program.
func (w *worker) isProgram(a App, pid int) bool {
	return pid > 0 && pid != w.sys.Self && w.sys.Alive(pid) && w.sys.ProgramName(w.ctx, pid) == a.Program
}

// isOurs reports whether a process is verifiably this project's a: its program is named exactly that and its command
// line names this project with --project.
func (w *worker) isOurs(a App, pid int) bool {
	if pid <= 0 || pid == w.sys.Self || !w.sys.Alive(pid) {
		return false
	}
	words := w.sys.CommandLine(w.ctx, pid)
	return words != "" && firstWordBase(words) == a.Program && namesProject(words, w.project)
}

// hostPID is the process host.json names, when that file was written for this project by this program.
func (w *worker) hostPID(a App) int {
	h := readHost(w.folder(a))
	if h.Program == a.Program && h.PID > 0 && sameFolder(h.Project, w.project) {
		return h.PID
	}
	return 0
}

// identify is which process is this project's a, and how MACH knows: "host", "lock" or "command"; 0 and "" when none.
func (w *worker) identify(a App) (int, string) {
	var holders []int
	for _, pid := range w.sys.LockHolders(w.ctx, w.lock(a)) {
		if w.isProgram(a, pid) && !slices.Contains(holders, pid) {
			holders = append(holders, pid)
		}
	}
	slices.Sort(holders)
	// host.json is only a note: the process it names must hold this project's lock, or, where MACH cannot read who
	// holds it, name this project on its command line. A stale or copied note never points MACH at another project.
	if pid := w.hostPID(a); pid != 0 && w.isProgram(a, pid) &&
		(slices.Contains(holders, pid) || (len(holders) == 0 && namesProject(w.sys.CommandLine(w.ctx, pid), w.project))) {
		return pid, "host"
	}
	if len(holders) == 1 {
		return holders[0], "lock"
	}
	var found []int
	for _, p := range w.sys.Processes(w.ctx) {
		if firstWordBase(p.Command) == a.Program && namesProject(p.Command, w.project) && p.PID != w.sys.Self {
			found = append(found, p.PID)
		}
	}
	if len(found) == 1 {
		return found[0], "command"
	}
	return 0, ""
}

// findRunning is the app running for this project, or nil. The lock says whether one runs; host.json which release
// it is, when it names the same process.
func (w *worker) findRunning(a App) *running {
	if !w.sys.LockHeld(w.lock(a)) {
		return nil
	}
	pid, _ := w.identify(a)
	r := &running{pid: pid}
	if h := readHost(w.folder(a)); pid != 0 && h.PID == pid {
		r.version = h.Version
	}
	return r
}

// stopCommand is one command a person can paste into a terminal to stop it themselves.
func (w *worker) stopCommand(a App, pid int) string {
	if pid != 0 {
		return fmt.Sprintf("kill %d", pid)
	}
	return "kill $(lsof -t -- " + shellQuote(w.lock(a)) + ")"
}

func shellQuote(s string) string {
	if s != "" && strings.Trim(s, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789@%+=:,./-_") == "" {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'"'"'`) + "'"
}

// waitReleased waits up to d for the lock to be let go.
func (w *worker) waitReleased(lock string, d time.Duration) bool {
	for i := 0; i < polls(d, w.sys.Poll); i++ {
		if !w.sys.LockHeld(lock) {
			return true
		}
		w.sys.Sleep(w.sys.Poll)
	}
	return !w.sys.LockHeld(lock)
}

func polls(d, poll time.Duration) int {
	if poll <= 0 {
		return 1
	}
	return max(1, int(d/poll))
}

func seconds(d time.Duration) string { return strconv.Itoa(int(d / time.Second)) }

// stopRunning stops the running app, identified again just before it is signalled: asked to end, then killed when it
// still holds the lock after StopWait. "" or why it was not stopped.
func (w *worker) stopRunning(a App) string {
	lock := w.lock(a)
	pid, _ := w.identify(a)
	if pid == 0 {
		return "MACH cannot tell which process it is"
	}
	if err := w.sys.Signal(pid, false); err != nil {
		return err.Error()
	}
	if w.waitReleased(lock, w.sys.StopWait) {
		return ""
	}
	if again, _ := w.identify(a); again == pid {
		if err := w.sys.Signal(pid, true); err != nil {
			return fmt.Sprintf("it did not stop within %s seconds, and then %v", seconds(w.sys.StopWait), err)
		}
		if w.waitReleased(lock, w.sys.KillWait) {
			return ""
		}
	}
	return fmt.Sprintf("it did not stop within %s seconds", seconds(w.sys.StopWait))
}

// versionTuple reads "0.26.0"; nil for anything else ("dev" included).
func versionTuple(v string) []int {
	parts := strings.Split(v, ".")
	if len(parts) != 3 {
		return nil
	}
	out := make([]int, 3)
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || p == "" || strings.TrimLeft(p, "0123456789") != "" {
			return nil
		}
		out[i] = n
	}
	return out
}

// ReplaceOutdated is a person's start (/mach pull, factory start): it stops this project's Factory Floor or Product
// Studio when it runs an older release than this mach, and says so in one line each, with the command that opens the
// new one. Never inside a supervised Factory execution; it never fails the command that asked.
func ReplaceOutdated(ctx context.Context, project string, env func(string) string, n Needs) []string {
	if env != nil && env(ExecutionEnv) != "" {
		return nil
	}
	installed := versionTuple(n.Version)
	if installed == nil {
		return nil
	}
	w := &worker{ctx: ctx, project: project, n: n, sys: n.system(env)}
	var said []string
	for _, a := range []App{Floor, Studio} {
		r := w.findRunning(a)
		if r == nil {
			continue
		}
		was := versionTuple(r.version)
		if was == nil || slices.Compare(was, installed) >= 0 || w.stopRunning(a) != "" {
			continue
		}
		said = append(said, fmt.Sprintf("An older %s (%s) was running for this project, so MACH stopped it; %s opens the new one.",
			a.plain(), r.version, w.commandName(a)))
	}
	return said
}

// prepareFolder is the app's own folder, made private when missing; a link in its place is refused.
func (w *worker) prepareFolder(a App) (string, error) {
	folder := w.folder(a)
	for _, path := range []string{filepath.Join(w.project, ".factory", "local"), folder} {
		info, err := os.Lstat(path)
		if err == nil && info.Mode()&os.ModeSymlink != 0 {
			rel, _ := filepath.Rel(w.project, path)
			return "", stopf("app-not-started", "%s is a symbolic link, so MACH does not start %s there.", filepath.ToSlash(rel), a.short())
		}
		if err != nil {
			if err := os.Mkdir(path, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
				return "", fmt.Errorf("making %s: %w", path, err)
			}
		}
	}
	return folder, nil
}

// chosen is the program to start.
type chosen struct {
	path, version string
	updated       bool
	problem       string
	newer         string
}

func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

// CheckoutOf is the MACH checkout a mach program was built in (build.sh's default place, <checkout>/apps/mach/bin/mach),
// "" when program is not there or the folder holds neither app's source. 0.38.1: app.py mach_root, for a checkout.
func CheckoutOf(program string) string {
	if program == "" {
		return ""
	}
	if resolved, err := filepath.EvalSymlinks(program); err == nil {
		program = resolved
	}
	bin := filepath.Dir(program)
	if filepath.Base(bin) != "bin" || filepath.Base(filepath.Dir(bin)) != "mach" || filepath.Base(filepath.Dir(filepath.Dir(bin))) != "apps" {
		return ""
	}
	root := filepath.Dir(filepath.Dir(filepath.Dir(bin)))
	for _, app := range []string{"studio", "observer"} {
		if info, err := os.Stat(filepath.Join(root, "apps", app)); err == nil && info.IsDir() {
			return root
		}
	}
	return ""
}

// PluginForm is whether the MACH in folder (a checkout or a plugin) is loaded as a Claude Code plugin: it has a
// .claude-plugin folder. "" is a project install. 0.38.1: app.py plugin_form.
func PluginForm(folder string) bool {
	if folder == "" {
		return false
	}
	info, err := os.Stat(filepath.Join(folder, ".claude-plugin"))
	return err == nil && info.IsDir()
}

// sentence is text cut to 300 characters and ending with one full stop.
func sentence(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	text = strings.TrimPrefix(text, "error: ")
	if len(text) > 300 {
		text = text[:300]
	}
	return strings.TrimRight(text, ".") + "."
}

func (w *worker) choose(a App, version string, newer bool) chosen {
	var c chosen
	if w.n.Checkout != "" {
		built := filepath.Join(w.n.Checkout, filepath.FromSlash(a.Build))
		if isFile(built) {
			if v := w.sys.ProgramVersion(w.ctx, built); v == "dev" || (v != "" && v == version) {
				return chosen{path: built, version: v}
			}
		}
	}
	switch {
	case w.n.Programs == nil:
		c.problem = "MACH could not check the program here, because this build of MACH cannot fetch its programs."
	case version != "" && version != "dev":
		res, err := w.n.Programs(w.ctx, w.project, a.Program, version, newer)
		if err != nil {
			if r, ok := refusal.As(err); ok {
				c.problem = sentence(r.Message)
			} else {
				c.problem = sentence(err.Error())
			}
		} else {
			c.updated, c.problem, c.newer = res.Updated, res.Problem, res.Newer
		}
	}
	here := filepath.Join(w.project, ".factory", "bin", a.Program)
	if isFile(here) {
		c.path, c.version = here, w.sys.ProgramVersion(w.ctx, here)
	}
	return c
}

func wordsOf(version string) string {
	switch version {
	case "dev":
		return "a local build"
	case "":
		return "an earlier release"
	}
	return version
}

// named is "Product Studio 0.26.0", "Product Studio (a local build)", or "Product Studio" when its release is not known.
func named(a App, version string) string {
	switch version {
	case "":
		return a.Title
	case "dev":
		return a.Title + " (a local build)"
	}
	return a.Title + " " + version
}

// act opens (action "open"), gives the link of ("link") or stops ("stop") a for the project.
func (w *worker) act(a App, action string, browser, newer bool) (Result, error) {
	command := w.commandName(a)
	res := Result{App: a.Key, Action: action}
	if info, err := os.Stat(filepath.Join(w.project, ".factory")); err != nil || !info.IsDir() {
		return res, stopf("no-factory", "%s has no .factory folder, so MACH cannot keep %s running for it. "+
			"Install MACH in this project (install.sh), then %s again.", w.project, a.short(), command)
	}
	folder := w.folder(a)
	run := w.findRunning(a)

	if action == "stop" {
		if run == nil {
			res.InWords = []string{a.Title + " was not running for this project."}
			return res, nil
		}
		if why := w.stopRunning(a); why != "" {
			res.Problem = fmt.Sprintf("%s is running for this project, but MACH did not stop it: %s.", a.Title, why)
			res.InWords = []string{res.Problem + " To stop it yourself, run this in a terminal: " + w.stopCommand(a, run.pid)}
			return res, nil
		}
		res.InWords = []string{a.Title + " is stopped."}
		return res, nil
	}

	version := w.n.Version
	prog := w.choose(a, version, newer)
	res.Program, res.UpdatedProgram = prog.path, prog.updated
	right := prog.path != "" && (prog.version == "dev" || (version != "" && prog.version == version))
	var notes, said []string
	if prog.path != "" && !right {
		why := ""
		if prog.problem != "" {
			why = " (" + strings.TrimRight(prog.problem, ".") + ")"
		}
		notes = append(notes, fmt.Sprintf("This %s is for MACH %s, not %s%s. Running .factory/bin/mach programs in this project brings it up to date.",
			a.short(), wordsOf(prog.version), version, why))
	}
	if prog.newer != "" {
		notes = append(notes, fmt.Sprintf("MACH %s is available; this project has %s. Running .factory/bin/mach upgrade in this project updates it.", prog.newer, version))
	}

	replaced, replacedFrom := false, ""
	if run != nil {
		// Replaced only by the right release: an older program here never stops a newer one that runs.
		same := run.version != "" && run.version == prog.version
		if prog.path == "" || same || !right {
			res.Running = "already"
		} else if why := w.stopRunning(a); why != "" {
			res.Running = "already"
			notes = append(notes, fmt.Sprintf("%s from MACH %s is running for this project, and MACH left it running because %s. "+
				"To start %s, stop that one, then %s again.", a.Title, wordsOf(run.version), why, wordsOf(prog.version), command))
		} else {
			replaced, replacedFrom, run = true, run.version, nil
		}
	}
	var link string
	if run == nil {
		if prog.path == "" {
			why := prog.problem
			if why == "" {
				why = "MACH could not fetch it"
			}
			return res, stopf("app-not-installed", "%s is not installed on this computer (%s). Running .factory/bin/mach programs in this project "+
				"fetches it; then %s again.", a.Title, strings.TrimRight(why, "."), command)
		}
		l, log, err := w.start(a, prog.path, command)
		if err != nil {
			return res, err
		}
		link, res.Log, res.Version = l, log, prog.version
		res.Running = "started"
		if replaced {
			res.Running = "replaced"
		}
	} else {
		link = readLink(folder)
		res.Version = run.version
		if res.Version == "" {
			res.Version = prog.version
		}
		if log := filepath.Join(folder, "app.log"); isFile(log) {
			res.Log = log
		}
		if link == "" {
			return res, stopf("app-no-link", "%s is running for this project but has no unused link left. %s stop, then %s, starts it again with a new one.",
				a.Title, command, command)
		}
	}

	shown := res.Version
	if res.Running == "replaced" {
		said = append(said, fmt.Sprintf("An older %s (%s) was running for this project; MACH stopped it and started %s.",
			a.plain(), wordsOf(replacedFrom), wordsOf(shown)))
		if a.Key == "studio" {
			said = append(said, "Your drafts were saved as you wrote them; a reply the interviewer was still writing was stopped, and you can ask again.")
		}
	}
	if browser && action == "open" {
		if why := w.sys.Open(w.ctx, link); why == "" {
			res.Opened = true
			lead := []string{named(a, shown) + " is open in your browser."}
			if res.Running == "already" {
				lead = append(lead, "It was already running.")
			}
			said = append(lead, said...)
			fresh := w.waitForFresh(folder, link)
			res.Link = fresh
			if fresh != "" {
				said = append(said, "For another browser on this computer, this link works once: "+fresh)
			} else {
				said = append(said, "For another browser on this computer, "+command+" link gives a fresh link.")
			}
		} else {
			res.Link = link
			res.Problem = "MACH could not open a browser here: " + why + "."
			said = append([]string{fmt.Sprintf("%s is running, but MACH could not open a browser here: %s.", named(a, shown), why)}, said...)
			said = append(said, "Open this link in a browser on this computer; it works once: "+link)
		}
	} else {
		res.Link = link
		was := "is"
		if res.Running == "already" {
			was = "was already"
		}
		said = append([]string{fmt.Sprintf("%s %s running on this computer.", named(a, shown), was)}, said...)
		said = append(said, "Open this link in a browser on this computer; it works once: "+link)
	}
	res.InWords = append(said, notes...)
	if prog.problem != "" && !right && res.Problem == "" {
		res.Problem = prog.problem
	}
	return res, nil
}

// start starts the program detached and waits for its link.
func (w *worker) start(a App, program, command string) (link, log string, err error) {
	folder, err := w.prepareFolder(a)
	if err != nil {
		return "", "", err
	}
	log = filepath.Join(folder, "app.log")
	rel := filepath.ToSlash(filepath.Join(a.Folder, "app.log"))
	if info, err := os.Lstat(log); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return "", "", stopf("app-not-started", "%s is a symbolic link, so MACH does not write %s's output through it.", rel, a.short())
	}
	argv := []string{program, "--project", w.project}
	if w.n.Mach != "" {
		argv = append(argv, "--mach", w.n.Mach)
	}
	if a.Key == "studio" {
		argv = append(argv, "--no-open")
	}
	var offset int64
	if info, err := os.Stat(log); err == nil {
		offset = info.Size()
	}
	pid, err := w.sys.Start(argv, w.project, log)
	if err != nil {
		return "", "", stopf("app-not-started", "MACH could not start %s: %v.", a.short(), err)
	}
	for i := 0; i < polls(w.sys.StartWait, w.sys.Poll); i++ {
		h := readHost(folder)
		if h.PID == pid {
			if l := readLink(folder); l != "" {
				return l, log, nil
			}
		}
		if m := printedRE.FindStringSubmatch(readFrom(log, offset)); m != nil && linkRE.MatchString(m[1]) && h.PID == 0 {
			if l := readLink(folder); l != "" {
				return l, log, nil
			}
			return m[1], log, nil // a program from before host.json: its printed link
		}
		if !w.sys.Alive(pid) {
			return "", "", stopf("app-not-started", "%s stopped as it started: %s Its output is in %s.", a.Title, lastWords(readFrom(log, offset), a), rel)
		}
		w.sys.Sleep(w.sys.Poll)
	}
	return "", "", stopf("app-not-started", "%s did not show its link within %s seconds. It may still be starting: %s link gives its link once it "+
		"is ready. Its output is in %s.", a.Title, seconds(w.sys.StartWait), command, rel)
}

func readFrom(path string, offset int64) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	if _, err := f.Seek(offset, 0); err != nil {
		return ""
	}
	buf := make([]byte, 64*1024)
	n, _ := f.Read(buf)
	return strings.ToValidUTF8(string(buf[:n]), "�")
}

func lastWords(text string, a App) string {
	line := "it said nothing"
	for _, l := range strings.Split(text, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			line = l
		}
	}
	line = strings.TrimPrefix(line, a.Program+": ")
	if len(line) > 300 {
		line = line[:300]
	}
	return strings.TrimRight(line, ".") + "."
}

// waitForFresh is, after a browser opened used, the program's next unused link, once it has made it.
func (w *worker) waitForFresh(folder, used string) string {
	for i := 0; i < polls(w.sys.FreshWait, w.sys.Poll); i++ {
		if l := readLink(folder); l != "" && l != used {
			return l
		}
		w.sys.Sleep(w.sys.Poll)
	}
	return ""
}
