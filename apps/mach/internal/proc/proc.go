// Package proc runs other programs: Git, a project's own test and build commands, claude, gh. One function, Run, so
// every child gets the same care: its own process group, a time limit, the whole group ended when the limit passes or
// the caller's context ends (asked first when the Cmd gives a grace period), standard input closed unless given, and
// output captured as text.
package proc

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"
	"unicode/utf8"
)

// Cmd is one program to run.
type Cmd struct {
	Argv    []string
	Dir     string
	Env     []string      // the whole environment; nil for this process's own
	Stdin   io.Reader     // nil for none (the child reads end of file)
	Timeout time.Duration // 0 for no limit
	// Stdout also receives standard output as it arrives (for showing progress); nil for capture only. An *os.File (a
	// log) is instead handed to the program itself, as a shell redirection would: its output then goes there alone and
	// is not captured, and a background child the program leaves can go on writing to it after Run returns.
	Stdout io.Writer
	Stderr io.Writer
	// Grace is how long the program's process group has to end once it is asked to (SIGTERM), when the time limit
	// passes or the context ends, before it is killed (SIGKILL). 0 kills it at once. Windows has no asking: the group
	// is killed at once there.
	Grace time.Duration
	// EndGroup ends what is left of the program's process group when the program itself exits (asked first, then
	// killed, as Grace says), so a background child it started does not outlive it. On Windows a child whose parent
	// has exited cannot be found through it, so nothing is done there.
	EndGroup bool
	// Bytes keeps standard output exactly as the program wrote it (Result.Stdout holds its bytes, UTF-8 or not), for
	// output that is not text: a picture from `git cat-file blob`, a `git archive`. Standard error is text either way.
	Bytes bool
}

// Result is how a program ended. Stdout and Stderr are text: bytes that are not UTF-8 become U+FFFD, unless the Cmd
// asked for its output's bytes (Bytes). Run returns an error only when the program could not be started, or when the
// caller's context ended first (Code is then 143); a program that ran and failed is a Result with a Code that is not 0.
type Result struct {
	Code     int
	Stdout   string
	Stderr   string
	TimedOut bool // the limit passed and the program was ended; Code is then 124
	Took     time.Duration
	Pid      int // the program's process ID, which is also its process group's (for StopGroup); 0 if it never started
}

// OK reports whether the program ended with code 0.
func (r Result) OK() bool { return r.Code == 0 }

// Output is what the program printed on both streams, standard output first.
func (r Result) Output() string { return r.Stdout + r.Stderr }

// NotFound is the error Run returns when the program is not installed.
type NotFound struct{ Program string }

func (e *NotFound) Error() string { return e.Program + " was not found on PATH" }

// pipeDelay is how long Run waits, once the program has ended, for anything it left (outside its group, or in a group
// that was not ended) to let go of the output pipes.
const pipeDelay = 5 * time.Second

// Run runs the program and waits for it.
func Run(ctx context.Context, c Cmd) (Result, error) {
	if len(c.Argv) == 0 {
		return Result{}, errors.New("no program was named")
	}
	cmd := exec.Command(c.Argv[0], c.Argv[1:]...)
	cmd.Dir, cmd.Env, cmd.Stdin = c.Dir, c.Env, c.Stdin
	cmd.WaitDelay = pipeDelay // standard input still being copied must not hold us
	ownGroup(cmd)
	var stdout, stderr stream
	var err error
	if cmd.Stdout, err = stdout.open(c.Stdout); err == nil {
		cmd.Stderr, err = stderr.open(c.Stderr)
	}
	if err == nil {
		err = cmd.Start()
	}
	if err != nil {
		stdout.abandon()
		stderr.abandon()
		if errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist) {
			return Result{}, &NotFound{Program: c.Argv[0]}
		}
		return Result{}, fmt.Errorf("%s could not be run: %w", c.Argv[0], err)
	}
	began, pid := time.Now(), cmd.Process.Pid
	stdout.copy()
	stderr.copy()
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	var limit <-chan time.Time
	if c.Timeout > 0 {
		timer := time.NewTimer(c.Timeout)
		defer timer.Stop()
		limit = timer.C
	}
	var waitErr error
	timedOut, cancelled := false, false
	select {
	case waitErr = <-exited:
		if c.EndGroup {
			StopGroup(pid, c.Grace)
		}
	case <-limit:
		timedOut, waitErr = true, stop(cmd, c.Grace, exited)
	case <-ctx.Done():
		// A deadline the caller set is a time limit too.
		timedOut, cancelled = errors.Is(ctx.Err(), context.DeadlineExceeded), true
		waitErr = stop(cmd, c.Grace, exited)
	}
	deadline := time.Now().Add(pipeDelay)
	stdout.finish(deadline)
	stderr.finish(deadline)
	res := Result{Stdout: text(stdout.buf.Bytes()), Stderr: text(stderr.buf.Bytes()), Took: time.Since(began), Pid: pid}
	if c.Bytes {
		res.Stdout = stdout.buf.String()
	}
	switch {
	case timedOut:
		res.Code, res.TimedOut = 124, true
		return res, nil
	case cancelled:
		res.Code = 143
		return res, ctx.Err()
	case waitErr == nil, errors.Is(waitErr, exec.ErrWaitDelay):
		return res, nil
	}
	var exit *exec.ExitError
	if errors.As(waitErr, &exit) {
		if res.Code = exit.ExitCode(); res.Code < 0 {
			res.Code = 128 + signalOf(exit) // killed by a signal, as a shell reports it
		}
		return res, nil
	}
	return res, fmt.Errorf("%s could not be run: %w", c.Argv[0], waitErr)
}

// stop ends a program that is still running: its group asked to end, then killed when the grace has passed. Once the
// program itself has gone, the rest of its group is killed at once, as 0.38.1's end_group did.
func stop(cmd *exec.Cmd, grace time.Duration, exited <-chan error) error {
	pid := cmd.Process.Pid
	if grace > 0 && askGroup(pid) == nil {
		timer := time.NewTimer(grace)
		defer timer.Stop()
		select {
		case err := <-exited:
			killGroup(pid)
			return err
		case <-timer.C:
		}
	}
	killGroup(pid)
	cmd.Process.Kill() // should the group not have been reached; harmless once the program is gone
	return <-exited
}

// StopGroup ends what is left of the process group pid led, once its leader has exited: asked to end, then killed when
// grace has passed (at once when grace is 0). Quiet when nothing is left. Run uses it for EndGroup; a caller uses it
// for a group it let live on (an app started in the background) when the time comes to end that.
func StopGroup(pid int, grace time.Duration) {
	if pid <= 0 || !groupAlive(pid) {
		return
	}
	if grace > 0 && askGroup(pid) == nil {
		for end := time.Now().Add(grace); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
			if !groupAlive(pid) {
				return
			}
		}
	}
	killGroup(pid)
}

// stream is one of the program's output streams: captured through a pipe, or handed over as a file.
type stream struct {
	buf  bytes.Buffer
	also io.Writer
	r, w *os.File
	done chan struct{}
}

func (s *stream) open(also io.Writer) (io.Writer, error) {
	if f, ok := also.(*os.File); ok {
		return f, nil
	}
	r, w, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	s.also, s.r, s.w = also, r, w
	return w, nil
}

// copy starts reading what the program writes; the program holds its own end of the pipe now.
func (s *stream) copy() {
	if s.w == nil {
		return
	}
	s.w.Close()
	s.done = make(chan struct{})
	go func() { io.Copy(tee(&s.buf, s.also), s.r); close(s.done) }()
}

func (s *stream) abandon() {
	if s.w != nil {
		s.w.Close()
		s.r.Close()
	}
}

// finish waits until everything that holds the pipe has let go of it, or the deadline passes; what was read is kept.
func (s *stream) finish(deadline time.Time) {
	if s.done == nil {
		return
	}
	timer := time.NewTimer(time.Until(deadline))
	defer timer.Stop()
	select {
	case <-s.done:
	case <-timer.C:
		s.r.Close()
		<-s.done
	}
	s.r.Close()
}

func tee(capture *bytes.Buffer, also io.Writer) io.Writer {
	if also == nil {
		return capture
	}
	return io.MultiWriter(capture, also)
}

// text is a program's output as a string: bytes that are not UTF-8 become U+FFFD, so a record or an answer made from
// it is always valid JSON.
func text(b []byte) string {
	if utf8.Valid(b) {
		return string(b)
	}
	return strings.ToValidUTF8(string(b), "�")
}

// Env is this process's environment with the given "NAME=value" settings added or replaced, and each "NAME" with no
// "=" removed.
func Env(changes ...string) []string {
	drop := map[string]bool{}
	for _, c := range changes {
		name, _, _ := strings.Cut(c, "=")
		drop[name] = true
	}
	var env []string
	for _, kv := range os.Environ() {
		if name, _, _ := strings.Cut(kv, "="); !drop[name] {
			env = append(env, kv)
		}
	}
	for _, c := range changes {
		if strings.Contains(c, "=") {
			env = append(env, c)
		}
	}
	return env
}

// Split breaks a command line from a project's settings into words as a POSIX shell would, without running a shell:
// spaces separate words; single quotes keep everything; double quotes keep everything but let a backslash escape
// ", \, $ and `; a backslash outside quotes keeps the next character. No variables, globs or pipes: a command that
// needs a shell names one ("sh -c '...'").
func Split(line string) ([]string, error) {
	var words []string
	var word strings.Builder
	inWord := false
	runes := []rune(line)
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		switch {
		case r == '\'':
			inWord = true
			j := i + 1
			for ; j < len(runes) && runes[j] != '\''; j++ {
				word.WriteRune(runes[j])
			}
			if j == len(runes) {
				return nil, errors.New("a single quote is never closed")
			}
			i = j
		case r == '"':
			inWord = true
			j := i + 1
			for ; j < len(runes) && runes[j] != '"'; j++ {
				if runes[j] == '\\' && j+1 < len(runes) && strings.ContainsRune("\"\\$`", runes[j+1]) {
					j++
				}
				word.WriteRune(runes[j])
			}
			if j == len(runes) {
				return nil, errors.New("a double quote is never closed")
			}
			i = j
		case r == '\\':
			if i+1 == len(runes) {
				return nil, errors.New("the line ends with a backslash")
			}
			inWord = true
			i++
			word.WriteRune(runes[i])
		case r == ' ' || r == '\t' || r == '\n' || r == '\r':
			if inWord {
				words = append(words, word.String())
				word.Reset()
				inWord = false
			}
		default:
			inWord = true
			word.WriteRune(r)
		}
	}
	if inWord {
		words = append(words, word.String())
	}
	return words, nil
}

// Quote writes a word so that Split (and a shell) reads it back as itself.
func Quote(word string) string {
	if word != "" && strings.IndexFunc(word, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("@%+=:,./-_", r))
	}) < 0 {
		return word
	}
	return "'" + strings.ReplaceAll(word, "'", `'"'"'`) + "'"
}
