package build

// Running other programs as build.py's subprocess.run calls do: the same argv, folder, environment (Python's own, with its
// locale coercion: pyjson.Environ), stdin, timeout and decoding of the output.

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"

	"mach/station/internal/commandenv"
	"mach/station/internal/pyjson"
)

// Completed is subprocess.CompletedProcess with capture_output=True and text=True: the output decoded as UTF-8 with
// universal newlines. ReturnCode is the exit status, or -N for a program a signal N ended, as Python reports it.
type Completed struct {
	Args       []string
	ReturnCode int
	Stdout     string
	Stderr     string
}

// RunOpts are the subprocess.run arguments a call may set. Env nil is the process's own environment (pyjson.Environ);
// Timeout 0 is none; Stdin "inherit" (the default, Python's when stdin is not given) passes this program's stdin on,
// "devnull" is subprocess.DEVNULL, and any other value is ignored: use Input for input=. Replace decodes as
// errors="replace"; without it, output that is not UTF-8 is the UnicodeDecodeError Python raises.
type RunOpts struct {
	Env      []string
	Timeout  time.Duration
	Devnull  bool
	Input    *string
	Replace  bool
	Combined bool // stderr=subprocess.STDOUT: Stderr is empty and Stdout holds both, as written
}

// ErrTimeout is subprocess.TimeoutExpired: the program was killed when its time ran out (its output is not kept).
var ErrTimeout = errors.New("timed out")

// Run is subprocess.run(argv, cwd=cwd, capture_output=True, text=True, ...). The error is the OSError Python raises when
// the program or the folder cannot be found or started (FileNotFoundError, PermissionError), ErrTimeout, or a
// UnicodeDecodeError (pyjson.DecodeError) when the output is not UTF-8 and opts.Replace is not set.
func Run(argv []string, cwd string, opts RunOpts) (Completed, error) {
	done := Completed{Args: append([]string(nil), argv...)}
	env := opts.Env
	if env == nil {
		env = pyjson.Environ()
	}
	if cwd != "" {
		if info, err := os.Stat(cwd); err != nil {
			return done, &OSError{Name: "FileNotFoundError", Msg: fmt.Sprintf("[Errno 2] No such file or directory: %s", pyjson.PyRepr(cwd))}
		} else if !info.IsDir() {
			return done, &OSError{Name: "NotADirectoryError", Msg: fmt.Sprintf("[Errno 20] Not a directory: %s", pyjson.PyRepr(cwd))}
		}
	}
	path, err := executable(argv[0], cwd, env)
	if err != nil {
		return done, err
	}
	cmd := &exec.Cmd{Path: path, Args: argv, Dir: cwd, Env: env}
	switch {
	case opts.Input != nil:
		cmd.Stdin = strings.NewReader(*opts.Input)
	case opts.Devnull:
		cmd.Stdin = nil // os/exec gives /dev/null
	default:
		cmd.Stdin = os.Stdin
	}
	outR, outW, err := os.Pipe()
	if err != nil {
		return done, err
	}
	var errR, errW *os.File
	cmd.Stdout = outW
	if opts.Combined {
		cmd.Stderr = outW
	} else {
		if errR, errW, err = os.Pipe(); err != nil {
			outR.Close()
			outW.Close()
			return done, err
		}
		cmd.Stderr = errW
	}
	if err := cmd.Start(); err != nil {
		outR.Close()
		outW.Close()
		if errR != nil {
			errR.Close()
			errW.Close()
		}
		return done, &OSError{Name: "PermissionError", Msg: fmt.Sprintf("[Errno 13] Permission denied: %s", pyjson.PyRepr(argv[0]))}
	}
	outW.Close()
	if errW != nil {
		errW.Close()
	}
	var outBuf, errBuf []byte
	var reading sync.WaitGroup
	reading.Add(1)
	go func() { defer reading.Done(); outBuf, _ = io.ReadAll(outR); outR.Close() }()
	if errR != nil {
		reading.Add(1)
		go func() { defer reading.Done(); errBuf, _ = io.ReadAll(errR); errR.Close() }()
	}
	// communicate(): read both streams to their end, then wait for the program; with a timeout, the whole of it.
	finished := make(chan struct{})
	go func() { reading.Wait(); _ = cmd.Wait(); close(finished) }()
	if opts.Timeout > 0 {
		select {
		case <-finished:
		case <-time.After(opts.Timeout):
			_ = cmd.Process.Kill() // process.kill(); process.wait(); raise TimeoutExpired
			_, _ = cmd.Process.Wait()
			return done, ErrTimeout
		}
	} else {
		<-finished
	}
	done.ReturnCode = exitCode(cmd.ProcessState)
	decode := func(b []byte) (string, error) {
		if opts.Replace {
			return pyjson.UniversalNewlines(pyjson.DecodeReplace(b)), nil
		}
		if !validUTF8(b) {
			return "", &pyjson.DecodeError{Path: "the output of " + argv[0]}
		}
		return pyjson.UniversalNewlines(string(b)), nil
	}
	if done.Stdout, err = decode(outBuf); err != nil {
		return done, err
	}
	if done.Stderr, err = decode(errBuf); err != nil {
		return done, err
	}
	return done, nil
}

func validUTF8(b []byte) bool { return pyjson.DecodeReplace(b) == string(b) }

func exitCode(state *os.ProcessState) int {
	if state == nil {
		return -1
	}
	if status, ok := state.Sys().(syscall.WaitStatus); ok && status.Signaled() {
		return -int(status.Signal())
	}
	return state.ExitCode()
}

// executable is how Python's subprocess finds the program on POSIX: a name with a slash as it is (relative to the
// folder it runs in), any other name in each folder of the PATH of the environment the program is given (os.defpath when
// it has none), the first that can be executed.
func executable(name, cwd string, env []string) (string, error) {
	missing := &OSError{Name: "FileNotFoundError", Msg: fmt.Sprintf("[Errno 2] No such file or directory: %s", pyjson.PyRepr(name))}
	if strings.Contains(name, "/") {
		return name, nil
	}
	search := "/bin:/usr/bin"
	for _, item := range env {
		if value, ok := strings.CutPrefix(item, "PATH="); ok {
			search = value
		}
	}
	for _, dir := range strings.Split(search, ":") {
		candidate := pyjson.Join(dir, name)
		if dir == "" {
			candidate = name
		}
		where := candidate
		if !strings.HasPrefix(where, "/") && cwd != "" {
			where = cwd + "/" + where
		}
		if info, err := os.Stat(where); err == nil && info.Mode().IsRegular() && syscall.Access(where, 1) == nil {
			if strings.HasPrefix(candidate, "/") {
				return candidate, nil
			}
			return where, nil
		}
	}
	return "", missing
}

// Which is shutil.which(name): the program's path on this process's PATH (os.confstr("CS_PATH") when there is none),
// or "" (None). A name with a slash is checked as it is, from this process's working folder.
func Which(name string) string {
	ok := func(path string) bool {
		info, err := os.Stat(path)
		return err == nil && !info.IsDir() && syscall.Access(path, 1) == nil
	}
	if strings.Contains(name, "/") {
		if ok(name) {
			return name
		}
		return ""
	}
	search, has := os.LookupEnv("PATH")
	if !has {
		search = "/usr/bin:/bin:/usr/sbin:/sbin"
	}
	if search == "" {
		return ""
	}
	seen := map[string]bool{}
	for _, dir := range strings.Split(search, ":") {
		if seen[dir] {
			continue
		}
		seen[dir] = true
		path := name
		if dir != "" {
			path = strings.TrimSuffix(dir, "/") + "/" + name
			if strings.HasSuffix(dir, "/") {
				path = dir + name
			}
		}
		if ok(path) {
			return path
		}
	}
	return ""
}

// Git is build.py's git(cwd, *args): subprocess.run(["git", *args], cwd=str(cwd), capture_output=True, text=True), with
// this program's stdin. Python raises when git or the folder cannot be found, or git's output is not UTF-8, and build.py
// catches none of those: so does Git, by Raise (a panic that ends the program as Python's traceback does). Use
// Catch around it where the Python catches.
func Git(cwd string, args ...string) Completed {
	done, err := Run(append([]string{"git"}, args...), cwd, RunOpts{})
	if err != nil {
		Raise(err)
	}
	return done
}

// ProjectRun is what run_command gives back: {"command", "exit_code", "passed", "seconds", "output_tail", "output"}, in
// that order, as a *pyjson.Map (callers add to it and write it to build.json).
//
// RunCommand is run_command(cell, command, timeout, folder): one of the project's commands, split as shlex.split does, run
// in the checkout (or in folder, "" for None) with the stations' one environment (commandenv.Environment), stdin from
// /dev/null, output decoded with errors="replace", and stopped after timeout seconds (exit code 124).
func RunCommand(cell *Cell, command string, timeout int, folder string) (*pyjson.Map, error) {
	where := folder
	if where == "" {
		where = cell.Work()
	}
	argv, err := pyjson.ShlexSplit(command)
	if err != nil {
		return nil, Refuse(fmt.Sprintf("Cannot parse the command '%s': %s", command, err.Error()), "command-unparsable")
	}
	env, argv := commandenv.Environment(cell.Project, cell.Work(), argv, nil)
	if len(argv) == 0 || (Which(argv[0]) == "" && !pyjson.IsFile(pyjson.Join(where, argv[0]))) {
		name := command
		if len(argv) > 0 {
			name = argv[0]
		}
		return nil, Refuse(fmt.Sprintf("'%s' is not installed or not on PATH, so '%s' cannot run in the ticket's checkout.", name, command), "command-missing")
	}
	started := Monotonic()
	var code int64
	var out string
	done, err := Run(argv, where, RunOpts{Env: env.List(), Timeout: time.Duration(timeout) * time.Second, Devnull: true, Replace: true})
	switch {
	case errors.Is(err, ErrTimeout):
		code, out = 124, fmt.Sprintf("Still running after %d seconds; stopped.", timeout)
	case err != nil:
		Raise(err)
	default:
		code, out = int64(done.ReturnCode), done.Stdout
		if done.Stderr != "" {
			out += "\n" + done.Stderr
		}
	}
	hint := ""
	if code != 0 && code != 124 {
		hint = commandenv.NetworkHint(out)
	}
	limit := ExcerptLimit
	if hint != "" {
		limit -= pyjson.Len(hint) + 2
	}
	tail := OutputExcerpt(out, limit)
	if hint != "" {
		tail = tail + "\n\n" + hint
	}
	return pyjson.M("command", command, "exit_code", code, "passed", code == 0, "seconds", pyjson.Round(Monotonic()-started, 1),
		"output_tail", tail, "output", out), nil
}
