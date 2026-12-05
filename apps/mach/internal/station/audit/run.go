package audit

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"mach/internal/commandenv"
	"mach/internal/config"
	"mach/internal/num"
	"mach/internal/proc"
)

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

func round1(seconds float64) float64 { return num.Round(seconds, 1) }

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
		run.Failing = failingLines(out)
	}
	return run
}

var failingRE = regexp.MustCompile(`(?i)\bfail(ed|ure|ures|ing|s)?\b|^\s*not ok\b|\berrors?\b|\[warn\]|[✗✖✘×]`)

// failingLines is the lines of a failed command's output that name a failure: the failing tests, the files a linter
// or formatter refused. The end of the output alone often holds only a count. At most 12, each once.
func failingLines(output string) []string {
	var lines []string
	seen := map[string]bool{}
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || seen[line] || !failingRE.MatchString(line) {
			continue
		}
		seen[line] = true
		if r := []rune(line); len(r) > 200 {
			line = string(r[:200])
		}
		if lines = append(lines, line); len(lines) == 12 {
			break
		}
	}
	return lines
}

// RunCommand finds the project's command of one kind ("build", "test" or "lint") as the audit does and runs it in the
// project's own folder, as the audit runs it. Status "missing" when the project has none. A tooling change is checked
// with it before it lands.
func RunCommand(ctx context.Context, project string, cfg *config.Config, kind string, environ []string, now func() time.Time) CommandRun {
	r := inspect(ctx, project, cfg)
	return execute(ctx, r, commandenv.New(project, environ, now), kind, r.detect(nil)[kind], commandLimits(cfg)[kind], false)
}
