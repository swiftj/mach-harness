// Package cli is mach's one command line. Every command of every area is a *Command in one tree, parsed the same way:
//
//	mach <area> [<verb> ...] [flags and arguments in any order]
//
// --json and --project are understood by every command. A command's Run returns its answer and an error; it never
// prints and never exits. Run (below) prints the answer, a refusal or a fault and returns the exit code.
package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"mach/internal/answer"
	"mach/internal/config"
	"mach/internal/refusal"
)

// Command is one node of the tree: either a group (Sub) or something that runs (Run).
type Command struct {
	Name    string
	Summary string // one line, for help
	Args    string // the positional arguments, for help: "<ticket> [<task>]"
	Sub     []*Command
	// Flags declares this command's flags on fs and returns a value Run receives as Call.Flags. Nil for no flags.
	Flags func(fs *flag.FlagSet) any
	Run   func(c *Call) (any, error)
	// NoProject marks a command that runs outside a project (install, version).
	NoProject bool
	Hidden    bool
}

// Call is one run of a command.
type Call struct {
	context.Context
	Project string   // the project's folder, absolute; "" for a NoProject command outside one
	Args    []string // the positional arguments
	Flags   any      // what the command's Flags returned
	Out     *answer.Out
	Stdin   io.Reader
	Env     func(string) string // os.Getenv, or a test's
	Environ []string            // the whole environment, "NAME=value", for a program this command starts
	Now     func() time.Time
	Dir     string // the folder the command was run from
}

// Arg is the i-th positional argument, or "" when there is none.
func (c *Call) Arg(i int) string {
	if i < len(c.Args) {
		return c.Args[i]
	}
	return ""
}

// Usage is a command line that was not understood.
type Usage struct{ Message string }

func (u *Usage) Error() string { return u.Message }

// Usagef returns a *Usage for a Run that finds its arguments wrong.
func Usagef(format string, args ...any) error { return &Usage{fmt.Sprintf(format, args...)} }

// IO is what Run needs from the outside world; a test supplies its own.
type IO struct {
	Stdout, Stderr io.Writer
	Stdin          io.Reader
	Env            func(string) string
	Environ        []string // nil for this process's own
	Now            func() time.Time
	Dir            string
	// OnFault is told of an error that is neither a refusal nor a usage error, before it is printed: the place a
	// fault record is written. Nil for none.
	OnFault func(error)
}

// System is the real process's IO.
func System() IO {
	dir, _ := os.Getwd()
	return IO{Stdout: os.Stdout, Stderr: os.Stderr, Stdin: os.Stdin, Env: os.Getenv, Now: time.Now, Dir: dir}
}

// Run finds the command argv names under root, runs it, prints what it answered and returns the exit code.
func Run(ctx context.Context, root *Command, argv []string, sys IO) int {
	out := &answer.Out{Stdout: sys.Stdout, Stderr: sys.Stderr}
	for _, a := range argv {
		if a == "--" {
			break
		}
		if a == "--json" || a == "-json" {
			out.JSON = true
		}
	}
	cmd, path, rest := find(root, argv)
	// A word under a group that names none of its commands is a usage error, with or without --help after it.
	unknown := cmd.Run == nil && len(rest) > 0 && !strings.HasPrefix(rest[0], "-") && !(len(rest) == 1 && rest[0] == "help")
	if cmd.Run == nil || wantsHelp(rest) {
		code := answer.Done
		if unknown || (cmd.Run == nil && !wantsHelp(rest)) {
			code = answer.Usage
			if unknown {
				fmt.Fprintf(sys.Stderr, "mach: '%s' is not a command of %s.\n\n", rest[0], strings.Join(path, " "))
			}
		}
		w := sys.Stdout
		if code != answer.Done {
			w = sys.Stderr
		}
		Help(w, cmd, path)
		return code
	}
	fs := flag.NewFlagSet(strings.Join(path, " "), flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var project string
	fs.StringVar(&project, "project", "", "the project's folder (default: found from the current folder)")
	fs.Bool("json", false, "answer as JSON")
	var flags any
	if cmd.Flags != nil {
		flags = cmd.Flags(fs)
	}
	args, err := parse(fs, rest)
	if err != nil {
		fmt.Fprintf(sys.Stderr, "mach: %v\n\n", err)
		Help(sys.Stderr, cmd, path)
		return answer.Usage
	}
	call := &Call{Context: ctx, Args: args, Flags: flags, Out: out, Stdin: sys.Stdin, Env: sys.Env, Environ: sys.Environ, Now: sys.Now, Dir: sys.Dir}
	if call.Environ == nil {
		call.Environ = os.Environ()
	}
	// A folder that does not exist (a ticket's checkout removed under the person, a mistyped path) is said in plain
	// words here, never met later as an operating-system error. 0.38.1: every station's project_folder.
	if project != "" {
		if call.Project, err = filepath.Abs(project); err != nil {
			return out.Refuse(folderGone())
		}
		// The folder as it really is, links followed, as a project found from the current folder is: the same project
		// named two ways (macOS's /var and /private/var) is one path in every answer. 0.38.1: Path.resolve().
		if real, err := filepath.EvalSymlinks(call.Project); err == nil {
			call.Project = real
		}
		if !cmd.NoProject && !isDir(call.Project) {
			return out.Refuse(notAFolder(call.Project, project))
		}
	} else if found, ok := FindProject(sys.Dir); ok && isDir(sys.Dir) {
		call.Project = found
	} else if !cmd.NoProject {
		if !isDir(sys.Dir) {
			return out.Refuse(folderGone())
		}
		return out.Refuse(refusal.New("no-project", "This folder is not inside a project MACH is installed in.").
			Then("Change to the project's folder, or name it with --project."))
	}
	if call.Project != "" {
		// A setting of the wrong type keeps its default and the command runs; each is said once, before the answer. A
		// file that is not JSON is not said here: the command that reads the settings says it.
		if _, problems, err := config.Read(call.Project); err == nil {
			for _, p := range problems {
				out.Note("Note: %s", p.Sentence())
			}
		}
	}
	value, err := cmd.Run(call)
	if err != nil {
		var usage *Usage
		if errors.As(err, &usage) {
			fmt.Fprintf(sys.Stderr, "mach: %s\n\n", usage.Message)
			Help(sys.Stderr, cmd, path)
			return answer.Usage
		}
		if r, ok := refusal.As(err); ok {
			return out.Refuse(r)
		}
		if sys.OnFault != nil {
			sys.OnFault(err)
		}
		return out.Fail(err)
	}
	return out.Say(value)
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return path != "" && err == nil && info.IsDir()
}

// slugRE is a tracker's repository name (owner/repo), given as --project in the folder's place.
var slugRE = regexp.MustCompile(`\A[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+\z`)

func folderGone() *refusal.Refusal {
	return refusal.New("no-folder", "The folder this was run from no longer exists (it may be a ticket's checkout that was removed when the ticket was cleaned up).").
		Then("Change to the project's own folder and run it again.")
}

func notAFolder(abs, given string) *refusal.Refusal {
	if slugRE.MatchString(given) {
		return refusal.Newf("no-folder", "%s is not a folder that exists, so MACH cannot work there. --project takes the project's folder on this computer, "+
			"and '%s' reads like a repository's name.", abs, given).Then("Leave --project out to use the folder you are in.")
	}
	return refusal.Newf("no-folder", "%s is not a folder that exists, so MACH cannot work there (it may be a ticket's checkout that was removed when the "+
		"ticket was cleaned up).", abs).Then("Run this from the project's own folder, or pass --project with that folder.")
}

// find walks argv down the tree as far as the names match.
func find(root *Command, argv []string) (cmd *Command, path, rest []string) {
	cmd, path, rest = root, []string{root.Name}, argv
	for len(rest) > 0 {
		var next *Command
		for _, s := range cmd.Sub {
			if s.Name == rest[0] {
				next = s
				break
			}
		}
		if next == nil {
			break
		}
		cmd, path, rest = next, append(path, next.Name), rest[1:]
	}
	return cmd, path, rest
}

// parse reads flags and positional arguments in any order ("start 14 --json" and "start --json 14" are the same).
// Everything after "--" is positional.
func parse(fs *flag.FlagSet, args []string) ([]string, error) {
	var tail []string
	for i, a := range args {
		if a == "--" {
			args, tail = args[:i], args[i+1:]
			break
		}
	}
	var positional []string
	for len(args) > 0 {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		if args = fs.Args(); len(args) > 0 {
			positional, args = append(positional, args[0]), args[1:]
		}
	}
	return append(positional, tail...), nil
}

func wantsHelp(args []string) bool {
	for _, a := range args {
		if a == "--" {
			return false
		}
		if a == "-h" || a == "--help" || a == "-help" {
			return true
		}
	}
	return len(args) == 1 && args[0] == "help"
}

// Help prints what cmd is and how to call it.
func Help(w io.Writer, cmd *Command, path []string) {
	line := strings.Join(path, " ")
	if len(cmd.Sub) > 0 {
		fmt.Fprintf(w, "%s: %s\n\nCommands:\n", line, cmd.Summary)
		subs := append([]*Command(nil), cmd.Sub...)
		sort.SliceStable(subs, func(i, j int) bool { return subs[i].Name < subs[j].Name })
		for _, s := range subs {
			if !s.Hidden {
				fmt.Fprintf(w, "  %-14s %s\n", s.Name, s.Summary)
			}
		}
		fmt.Fprintf(w, "\n%s <command> --help says more about one of them.\n", line)
		return
	}
	if cmd.Args != "" {
		line += " " + cmd.Args
	}
	fmt.Fprintf(w, "%s\n\n%s\n\nFlags:\n", line, cmd.Summary)
	fs := flag.NewFlagSet("", flag.ContinueOnError)
	fs.String("project", "", "the project's folder (default: found from the current folder)")
	fs.Bool("json", false, "answer as JSON")
	if cmd.Flags != nil {
		cmd.Flags(fs)
	}
	fs.VisitAll(func(f *flag.Flag) {
		name := "--" + f.Name
		if kind, _ := flag.UnquoteUsage(f); kind != "" {
			name += " <" + kind + ">"
		}
		fmt.Fprintf(w, "  %-24s %s\n", name, f.Usage)
	})
}

// FindProject is the project a folder belongs to. A folder inside a ticket's working copy
// (<project>/.factory/worktrees/<ticket>/...) belongs to that project, not to the working copy; otherwise it is the
// nearest folder at or above dir that holds .factory, and failing that the nearest that holds .git.
func FindProject(dir string) (string, bool) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return "", false
	}
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}
	marker := string(filepath.Separator) + filepath.Join(".factory", "worktrees") + string(filepath.Separator)
	if i := strings.Index(dir+string(filepath.Separator), marker); i >= 0 {
		return dir[:i], true
	}
	for _, name := range []string{".factory", ".git"} {
		for folder := dir; ; {
			if _, err := os.Lstat(filepath.Join(folder, name)); err == nil {
				return folder, true
			}
			parent := filepath.Dir(folder)
			if parent == folder {
				break
			}
			folder = parent
		}
	}
	return "", false
}

// List is a flag that may be given more than once: --adr 0003 --adr 0007.
type List []string

func (l *List) String() string     { return strings.Join(*l, ",") }
func (l *List) Set(v string) error { *l = append(*l, v); return nil }
