// Package proc runs other programs: Git, a project's own test and build commands, claude, gh. One function, Run, so
// every child gets the same care: a time limit, its whole process group killed when the limit passes or the caller's
// context ends, standard input closed unless given, and output captured as text.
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
	Stdout  io.Writer     // also receives standard output as it arrives (for showing progress); nil for capture only
	Stderr  io.Writer
}

// Result is how a program ended. Run returns an error only when the program could not be started; a program that ran
// and failed is a Result with a Code that is not 0.
type Result struct {
	Code     int
	Stdout   string
	Stderr   string
	TimedOut bool // the limit passed and the program was killed; Code is then 124
	Took     time.Duration
}

// OK reports whether the program ended with code 0.
func (r Result) OK() bool { return r.Code == 0 }

// Output is what the program printed on both streams, standard output first.
func (r Result) Output() string { return r.Stdout + r.Stderr }

// NotFound is the error Run returns when the program is not installed.
type NotFound struct{ Program string }

func (e *NotFound) Error() string { return e.Program + " was not found on PATH" }

// Run runs the program and waits for it.
func Run(ctx context.Context, c Cmd) (Result, error) {
	if len(c.Argv) == 0 {
		return Result{}, errors.New("no program was named")
	}
	if c.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, c.Timeout)
		defer cancel()
	}
	cmd := exec.CommandContext(ctx, c.Argv[0], c.Argv[1:]...)
	cmd.Dir, cmd.Env, cmd.Stdin = c.Dir, c.Env, c.Stdin
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = tee(&stdout, c.Stdout), tee(&stderr, c.Stderr)
	ownGroup(cmd)
	cmd.WaitDelay = 5 * time.Second // a grandchild holding the pipes open must not hold us
	began := time.Now()
	err := cmd.Run()
	res := Result{Stdout: text(stdout.Bytes()), Stderr: text(stderr.Bytes()), Took: time.Since(began)}
	if err == nil {
		return res, nil
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		res.Code, res.TimedOut = 124, true
		return res, nil
	}
	if ctx.Err() != nil {
		return res, ctx.Err()
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		if res.Code = exit.ExitCode(); res.Code < 0 {
			res.Code = 128 + signalOf(exit) // killed by a signal, as a shell reports it
		}
		return res, nil
	}
	if errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist) {
		return res, &NotFound{Program: c.Argv[0]}
	}
	if errors.Is(err, exec.ErrWaitDelay) {
		return res, nil
	}
	return res, fmt.Errorf("%s could not be run: %w", c.Argv[0], err)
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
