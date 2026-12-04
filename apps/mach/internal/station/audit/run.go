package audit

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"mach/internal/commandenv"
	"mach/internal/proc"
)

// timeouts are each command's limit, in seconds, unless audit.timeouts says otherwise.
var timeouts = map[string]int{"build": 600, "test": 300, "lint": 300}

func onPath(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}

func tail(text string, n int) string {
	if len(text) <= n {
		return text
	}
	cut := len(text) - n
	for cut < len(text) && (text[cut]&0xC0) == 0x80 { // never start in the middle of a character
		cut++
	}
	return text[cut:]
}

func round1(seconds float64) float64 { return math.Round(seconds*10) / 10 }

// pythonSyntax is the build of a language with no build step: every Python file must at least compile. Python itself
// is asked, as it is the only reader that agrees with it; without it the build cannot be checked here.
func pythonSyntax(ctx context.Context, r *repo) CommandRun {
	command := "builtin:python-syntax"
	run := CommandRun{Command: &command, Status: "pass"}
	var files []string
	for _, name := range r.files {
		if strings.HasSuffix(name, ".py") {
			files = append(files, name)
		}
	}
	zero := 0.0
	run.Seconds = &zero
	if len(files) == 0 {
		code := 0
		run.ExitCode = &code
		return run
	}
	const check = "import sys\nproblems = []\nfor name in sys.stdin.read().split('\\0'):\n    if not name:\n        continue\n" +
		"    try:\n        compile(open(name, 'rb').read(), name, 'exec')\n" +
		"    except (SyntaxError, ValueError) as exc:\n        problems.append('%s:%s: %s' % (name, getattr(exc, 'lineno', '?'), getattr(exc, 'msg', exc)))\n" +
		"    except OSError:\n        pass\nprint('\\n'.join(problems))\nsys.exit(1 if problems else 0)\n"
	res, err := proc.Run(ctx, proc.Cmd{Argv: []string{"python3", "-I", "-B", "-c", check}, Dir: r.project, Timeout: time.Minute,
		Stdin: strings.NewReader(strings.Join(files, "\x00"))})
	if err != nil {
		run.Status, run.Seconds = "unavailable", nil
		run.OutputTail = "Python (python3) is not installed or not on PATH, so the Python files could not be checked."
		return run
	}
	code := res.Code
	run.ExitCode = &code
	if !res.OK() {
		run.Status = "fail"
		run.OutputTail = tail(strings.TrimSpace(res.Stdout+"\n"+res.Stderr), 2000)
	}
	return run
}

// execute runs one of the project's commands, as every station runs them (commandenv), and says how it ended.
func execute(ctx context.Context, r *repo, env *commandenv.Env, kind string, f found, limit int, skip bool) CommandRun {
	run := CommandRun{Status: "missing"}
	if f.command == "" {
		return run
	}
	command, source := f.command, f.source
	run.Command, run.Source = &command, &source
	switch {
	case command == "builtin:no-build-step":
		run.Status, run.OutputTail = "pass", "This project declares no build step."
		return run
	case command == "builtin:python-syntax":
		checked := pythonSyntax(ctx, r)
		checked.Source = run.Source
		return checked
	case skip:
		run.Status = "skipped"
		return run
	}
	argv, err := proc.Split(command)
	if err != nil {
		run.Status, run.OutputTail = "fail", "Cannot parse the command: "+err.Error()
		return run
	}
	environ, argv := env.For("", argv)
	if len(argv) == 0 {
		run.Status, run.OutputTail = "unavailable", fmt.Sprintf("'%s' is not installed or not on PATH.", command)
		return run
	}
	program := argv[0]
	if strings.Contains(program, "/") && !filepath.IsAbs(program) {
		argv[0] = filepath.Join(r.project, program) // a program in the project (./gradlew) is the project's
	}
	res, err := proc.Run(ctx, proc.Cmd{Argv: argv, Dir: r.project, Env: environ, Timeout: time.Duration(limit) * time.Second})
	if err != nil {
		var missing *proc.NotFound
		if errors.As(err, &missing) {
			run.Status, run.OutputTail = "unavailable", fmt.Sprintf("'%s' is not installed or not on PATH.", program)
			return run
		}
		run.Status, run.OutputTail = "unavailable", err.Error()
		return run
	}
	if res.TimedOut {
		seconds := float64(limit)
		run.Status, run.Seconds, run.OutputTail = "timeout", &seconds, fmt.Sprintf("Still running after %d seconds; stopped.", limit)
		return run
	}
	out := res.Stdout
	if res.Stderr != "" {
		out += "\n" + res.Stderr
	}
	code, seconds := res.Code, round1(res.Took.Seconds())
	run.ExitCode, run.Seconds, run.OutputTail = &code, &seconds, tail(strings.TrimSpace(out), 2000)
	run.Status = "pass"
	if !res.OK() {
		run.Status = "fail"
		run.Hint = commandenv.NetworkHint(res.Stdout + "\n" + res.Stderr)
	}
	return run
}
