// Package fault records MACH's own internal errors on this machine, so a person can report them with /mach report.
//
// A fault is the program failing, not a gate saying no: a panic, or an error a command returns that is neither a
// refusal nor a usage error (exit code 3, answer.Fault). One file per fingerprint, in .factory/local/faults/<id>.json
// (private to the user, in a folder that carries its own .gitignore), where <id> is the first 12 hex characters of
// the fingerprint: a SHA-256 of the program, the kind of failure and the innermost frame of mach's own code. The same
// fault again adds to its count and last-seen time; at most MaxRecords are kept. Nothing is recorded where there is no
// .factory folder, and a failure to record is silent: recording never changes what happens next.
//
// What a record never holds: argument values (only the command names of mach's own tree), environment values, the
// user's name, home folder or host name, the project's folder, repository or organisation names, ticket IDs or titles,
// file contents or source lines. The message is kept only after it is scrubbed (see Scrubber).
//
// This package never sends anything: the report command is the only reader that does, on a person's yes.
//
// Wiring, in cmd/mach:
//
//	in := fault.System(root, os.Args[1:], version)
//	os.Exit(fault.Guard(in, os.Stderr, func() int { return cli.Run(ctx, root, os.Args[1:], cli.System()) }))
//
// and, where cli.Run answers an error as a fault, `fault.Write(in, fault.FromError(err))` when fault.Counts(err).
package fault

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"syscall"
	"time"

	"mach/internal/answer"
	"mach/internal/cli"
	"mach/internal/refusal"
	"mach/internal/store"
)

const (
	Schema       = 1
	MaxRecords   = 50
	MaxMessage   = 300 // characters of a scrubbed message
	MaxFrames    = 30
	ExecutionEnv = "MACH_EXECUTION_ID" // set by the Factory's executor on every supervised run
	program      = "mach"
)

var (
	idRE          = regexp.MustCompile(`^[0-9a-f]{12}$`)
	fingerprintRE = regexp.MustCompile(`^[0-9a-f]{64}$`)
	versionRE     = regexp.MustCompile(`^[0-9A-Za-z.+-]{1,40}$`)
	nameRE        = regexp.MustCompile(`^[A-Za-z_<][A-Za-z0-9_.<>]{0,120}$`)
)

// Record is one fault, as .factory/local/faults/<id>.json holds it. The field names are 0.38.1's: the report command
// reads them.
type Record struct {
	Schema         int        `json:"schema"`
	ID             string     `json:"id"`
	Fingerprint    string     `json:"fingerprint"`
	FirstSeen      string     `json:"first_seen"`
	LastSeen       string     `json:"last_seen"`
	Count          int        `json:"count"`
	Reported       *Reported  `json:"reported"`
	Mach           Mach       `json:"mach"`
	Script         string     `json:"script"`  // the program: "mach" (0.38.1 wrote a script's path, "run/scripts/run.py")
	Command        []string   `json:"command"` // the command names typed: never a value
	Exception      string     `json:"exception"`
	Message        *string    `json:"message"` // scrubbed; null when it was left out
	MessageLeftOut bool       `json:"message_left_out"`
	Traceback      []Frame    `json:"traceback"` // mach's own frames, outermost first
	FramesOutside  int        `json:"frames_outside_mach"`
	Platform       Platform   `json:"platform"`
	Python         string     `json:"python"` // the language's version: Go's, for a record mach wrote
	Supervised     bool       `json:"supervised"`
	Rest           store.Rest `json:"-"`
}

// Reported is set once a person filed the fault: where, how and at which count.
type Reported struct {
	At    string     `json:"at"`
	URL   string     `json:"url"`
	As    string     `json:"as"`
	Count int        `json:"count"`
	Rest  store.Rest `json:"-"`
}

// Mach is the version of MACH that wrote the record, and how it is installed.
type Mach struct {
	Version *string    `json:"version"`
	Install *string    `json:"install"`
	Rest    store.Rest `json:"-"`
}

// Platform is the operating system and processor: never the host name.
type Platform struct {
	System  string     `json:"system"`
	Release string     `json:"release"`
	Machine string     `json:"machine"`
	Rest    store.Rest `json:"-"`
}

// Frame is one frame of mach's own code: a file inside the repository, a line and a function. Never a source line.
type Frame struct {
	File     string     `json:"file"`
	Line     int        `json:"line"`
	Function string     `json:"function"`
	Rest     store.Rest `json:"-"`
}

// Context is what a fault is recorded with: the run it happened in. System makes it for the real process; a test
// makes its own.
type Context struct {
	Project string           // the project's folder; "" when the run belongs to none, and then nothing is recorded
	Version string           // mach's version
	Command []string         // the command names of mach's tree that were typed ("build", "start")
	Args    []string         // the whole command line, only so its values can be kept out of a record
	Environ []string         // NAME=value, only so its values can be kept out of a record (and to see a supervised run)
	User    string           // the person's login name, host name and home folder: kept out of a record
	Host    string           //
	Home    string           //
	Now     func() time.Time //
}

// System is the Context of this process running mach with argv under the command tree root.
func System(root *cli.Command, argv []string, version string) Context {
	dir, _ := os.Getwd()
	in := Context{Project: ProjectOf(argv, dir), Version: version, Command: CommandPath(root, argv), Args: argv, Environ: os.Environ(), Now: time.Now}
	in.Host, _ = os.Hostname()
	in.Home, _ = os.UserHomeDir()
	if u, err := user.Current(); err == nil {
		in.User = u.Username
	} else {
		in.User = os.Getenv("USER")
	}
	return in
}

// ProjectOf is the MACH project a run from dir with argv belongs to: --project when it names one, else the project
// cli finds from dir. It must have a .factory folder; "" otherwise.
func ProjectOf(argv []string, dir string) string {
	given := ""
	for i, a := range argv {
		if a == "--" {
			break
		}
		if a == "--project" && i+1 < len(argv) {
			given = argv[i+1]
		} else if v, ok := strings.CutPrefix(a, "--project="); ok {
			given = v
		}
	}
	project := ""
	if given != "" {
		if !filepath.IsAbs(given) {
			given = filepath.Join(dir, given)
		}
		if real, err := filepath.EvalSymlinks(given); err == nil {
			project = real
		}
	} else if found, ok := cli.FindProject(dir); ok {
		project = found
	}
	if project == "" || !isDir(filepath.Join(project, ".factory")) {
		return ""
	}
	return project
}

// CommandPath is the command names argv walks down root's tree, at most three: never an argument value.
func CommandPath(root *cli.Command, argv []string) []string {
	names := []string{}
	cmd := root
	for _, a := range argv {
		var next *cli.Command
		if cmd != nil {
			for _, s := range cmd.Sub {
				if s.Name == a {
					next = s
				}
			}
		}
		if next == nil || len(names) == 3 {
			break
		}
		names, cmd = append(names, next.Name), next
	}
	return names
}

func (in Context) env(name string) string {
	for _, kv := range in.Environ {
		if k, v, ok := strings.Cut(kv, "="); ok && k == name {
			return v
		}
	}
	return ""
}

func (in Context) now() time.Time {
	if in.Now == nil {
		return time.Now()
	}
	return in.Now()
}

// Fault is one failure, before it is recorded.
type Fault struct {
	Exception string  // the kind: a Go type name ("runtime.boundsError", "fs.PathError")
	Message   string  // raw; scrubbed when recorded
	Frames    []Frame // mach's own frames, outermost first
	Outside   int     // frames of other code between them
}

// Counts reports whether an error a command returned is a fault: not a refusal, not a usage error, not the run being
// stopped and not a closed output pipe.
func Counts(err error) bool {
	var usage *cli.Usage
	switch {
	case err == nil, errors.As(err, &usage), errors.Is(err, syscall.EPIPE):
		return false
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return false
	}
	_, refused := refusal.As(err)
	return !refused
}

// FromError is the fault of an error a command returned. Its kind is the type of the error beneath the words
// fmt.Errorf wrapped around it ("fs.PathError"), not the wrapping.
func FromError(err error) Fault {
	inner := err
	for typeName(inner) == "fmt.wrapError" && errors.Unwrap(inner) != nil {
		inner = errors.Unwrap(inner)
	}
	return Fault{Exception: typeName(inner), Message: err.Error()}
}

// FromPanic is the fault of a recovered panic. Call it inside the deferred function that recovered value, while the
// panic's frames are still on the stack.
func FromPanic(value any) Fault {
	f := Fault{Message: fmt.Sprint(value)}
	if err, ok := value.(error); ok {
		f = FromError(err)
		if _, runtimeError := value.(runtime.Error); runtimeError {
			f.Exception = typeName(value)
		}
	} else {
		f.Exception = typeName(value)
	}
	f.Frames, f.Outside = panicFrames()
	return f
}

func typeName(v any) string {
	name := strings.TrimLeft(fmt.Sprintf("%T", v), "*")
	if nameRE.MatchString(name) {
		return name
	}
	return "panic"
}

// Guard runs run and returns its exit code. A panic in run is recorded (where the run belongs to a project), said on
// stderr with its stack, and answered as a fault.
func Guard(in Context, stderr io.Writer, run func() int) (code int) {
	defer func() {
		value := recover()
		if value == nil {
			return
		}
		f := FromPanic(value)
		_, _ = Write(in, f)
		fmt.Fprintf(stderr, "mach failed: %v\n\n%s", value, debug.Stack())
		code = answer.Fault
	}()
	return run()
}

// panicFrames is mach's own frames from main to the panic, outermost first, and how many frames of other code lie
// between. Called while the panic unwinds, the stack still holds runtime.gopanic and, below it, the panicking frames.
func panicFrames() ([]Frame, int) {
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
	for start < len(all) && strings.HasPrefix(all[start].Function, "runtime.") { // the runtime's own raising: panicIndex, sigpanic
		start++
	}
	var kept []Frame
	outside := 0
	for _, frame := range all[start:] {
		if strings.HasPrefix(frame.Function, "mach/") || strings.HasPrefix(frame.Function, "main.") {
			kept = append(kept, Frame{File: sourceFile(frame.File), Line: frame.Line, Function: functionName(frame.Function)})
		} else {
			outside++
		}
		if frame.Function == "main.main" {
			break
		}
	}
	slices.Reverse(kept)
	if len(kept) > MaxFrames {
		kept = kept[len(kept)-MaxFrames:]
	}
	return kept, outside
}

// sourceFile is a source file's path inside the repository ("apps/mach/internal/work/cell.go"): never the folder it
// was built in.
func sourceFile(file string) string {
	file = filepath.ToSlash(file)
	if i := strings.LastIndex(file, "/apps/mach/"); i >= 0 {
		return file[i+1:]
	}
	if rest, ok := strings.CutPrefix(file, "mach/"); ok { // built with -trimpath
		return "apps/mach/" + rest
	}
	return filepath.Base(file)
}

// functionName is a function's name without its package path: "work.Cell.Task", or "?".
func functionName(name string) string {
	name = name[strings.LastIndex(name, "/")+1:]
	name = strings.NewReplacer("(*", "", ")", "", "(", "").Replace(name)
	if nameRE.MatchString(name) {
		return name
	}
	return "?"
}

// Folder is where a project's fault records are.
func Folder(project string) string { return store.In(project).Local("faults") }

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func isLink(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode()&os.ModeSymlink != 0
}

func stamp(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05Z") }

func fingerprint(exception string, f Fault, command []string) string {
	where := "\n"
	if n := len(f.Frames); n > 0 {
		where = f.Frames[n-1].File + "\n" + f.Frames[n-1].Function
	} else if len(command) > 0 {
		// An error carries no frames: its command tells two faults of the same kind apart.
		where = strings.Join(command, " ") + "\n"
	}
	sum := sha256.Sum256([]byte(program + "\n" + exception + "\n" + where))
	return hex.EncodeToString(sum[:])
}

// Write records one fault and returns the record's path; "" and no error when the run belongs to no project. It never
// panics.
func Write(in Context, f Fault) (path string, err error) {
	defer func() {
		if r := recover(); r != nil {
			path, err = "", fmt.Errorf("recording a fault: %v", r)
		}
	}()
	if in.Project == "" || !isDir(filepath.Join(in.Project, ".factory")) {
		return "", nil
	}
	where := Folder(in.Project)
	if err := privateFolder(where); err != nil {
		return "", err
	}
	unlock, err := store.Lock(filepath.Join(where, ".lock"))
	if err != nil {
		return "", err
	}
	defer unlock()
	sum := fingerprint(f.Exception, f, in.Command)
	path = filepath.Join(where, sum[:12]+".json")
	moment := stamp(in.now())
	message := NewScrubber(in, f).Scrub(f.Message, MaxMessage)
	r, ok := read(path)
	if ok && r.Fingerprint == sum {
		r.Count++
		r.LastSeen = moment
	} else {
		r = Record{Schema: Schema, ID: sum[:12], Fingerprint: sum, FirstSeen: moment, LastSeen: moment, Count: 1}
	}
	install := "project"
	r.Mach = Mach{Install: &install, Rest: r.Mach.Rest}
	if versionRE.MatchString(in.Version) {
		r.Mach.Version = &in.Version
	}
	r.Script, r.Command, r.Exception = program, append([]string{}, in.Command...), f.Exception
	r.Message, r.MessageLeftOut = &message, false
	r.Traceback, r.FramesOutside = append([]Frame{}, f.Frames...), f.Outside
	r.Platform = platform()
	r.Python = cut(runtime.Version(), 20)
	r.Supervised = in.env(ExecutionEnv) != ""
	if err := writePrivate(path, r); err != nil {
		return "", err
	}
	prune(where, path)
	return path, nil
}

// privateFolder makes .factory/local and its faults folder, only this user's, never through a link, the faults folder
// with a .gitignore of its own.
func privateFolder(where string) error {
	for _, part := range []string{filepath.Dir(where), where} {
		if isLink(part) {
			return fmt.Errorf("a link stands where the private folder %s belongs", part)
		}
		if !isDir(part) {
			if err := os.Mkdir(part, 0o700); err != nil {
				return err
			}
		}
	}
	ignore := filepath.Join(where, ".gitignore")
	if _, err := os.Stat(ignore); err != nil {
		return os.WriteFile(ignore, []byte("*\n"), 0o644)
	}
	return nil
}

func writePrivate(path string, r Record) error {
	if isLink(path) {
		return fmt.Errorf("a link stands where the record %s belongs", path)
	}
	data, err := store.Marshal(r)
	if err != nil {
		return err
	}
	return store.WriteFile(path, data, 0o600)
}

func cut(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

func platform() Platform {
	system := map[string]string{"darwin": "Darwin", "linux": "Linux", "windows": "Windows", "freebsd": "FreeBSD"}[runtime.GOOS]
	if system == "" {
		system = runtime.GOOS
	}
	machine := runtime.GOARCH
	switch {
	case machine == "amd64":
		machine = "x86_64"
	case machine == "arm64" && runtime.GOOS == "linux":
		machine = "aarch64"
	}
	return Platform{System: cut(system, 40), Release: cut(release(), 40), Machine: cut(machine, 40)}
}
