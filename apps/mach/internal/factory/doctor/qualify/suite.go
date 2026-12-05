package qualify

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"mach/internal/commandenv"
	"mach/internal/num"
	"mach/internal/proc"
	"mach/internal/refusal"
)

// runCommands runs the project's test suite, and the release's integration and performance commands when they are
// declared, at exactly this commit on a clean tree made from Git's objects. A command that cannot run is never a pass.
func (q *run) runCommands(commit, logs string) (map[string]Command, map[string]*float64, error) {
	tmp, err := os.MkdirTemp("", "mach-release-")
	if err != nil {
		return nil, nil, fmt.Errorf("making a folder for the tree at %s: %w", short(commit), err)
	}
	defer os.RemoveAll(tmp)
	tree := filepath.Join(tmp, "tree")
	if err := os.Mkdir(tree, 0o755); err != nil {
		return nil, nil, err
	}
	if !q.git.checkout(commit, tree) {
		return nil, nil, refusal.Newf("tree-unreadable", "Could not read the tree at %s.", short(commit)).
			Then("Check that the commit is in this repository (git show " + short(commit) + "), then run release qualify again.")
	}
	env := commandenv.New(q.project, q.environ, func() time.Time { return q.now })
	commands, seconds := map[string]Command{}, map[string]*float64{}

	command, source := q.cfg.Audit.Commands["test"], "config"
	if strings.TrimSpace(command) == "" {
		command, source = "", ""
		if q.needs.DetectTest != nil {
			command, source = q.needs.DetectTest(q.ctx, tree, q.cfg)
		} else {
			return nil, nil, notJoined("the audit station's detection of the project's test command (or set audit.commands.test)")
		}
	}
	commands["test_suite"], seconds["test_suite"] = q.runOne(env, tree, command, source, filepath.Join(logs, "test-suite.log"))
	for _, k := range [][2]string{{"integration_tests", "integration_command"}, {"performance", "performance_command"}} {
		value := releaseSetting(q.cfg, k[1])
		src := ""
		if value != "" {
			src = "config"
		}
		commands[k[0]], seconds[k[0]] = q.runOne(env, tree, value, src, filepath.Join(logs, strings.ReplaceAll(k[0], "_", "-")+".log"))
	}
	return commands, seconds, nil
}

// runOne runs one command in the tree, as the audit station runs the project's commands, and writes its log.
func (q *run) runOne(env *commandenv.Env, tree, command, source, log string) (Command, *float64) {
	result := Command{Status: "not_configured"}
	if command == "" {
		return result, nil
	}
	result.Command = &command
	if source != "" {
		result.Source = &source
	}
	status, output := "unavailable", ""
	var code *int
	var took *float64
	argv, err := proc.Split(command)
	switch {
	case err != nil:
		output = "Cannot parse the command: " + err.Error()
	case strings.HasPrefix(command, "builtin:"):
		output = "Not a command that runs the tests."
	default:
		environ, argv := env.For("", argv)
		if len(argv) == 0 {
			output = fmt.Sprintf("'%s' is not installed or not on PATH.", command)
			break
		}
		if strings.Contains(argv[0], "/") && !filepath.IsAbs(argv[0]) {
			argv[0] = filepath.Join(tree, argv[0]) // a program in the project (./gradlew) is the project's
		}
		res, err := proc.Run(q.ctx, proc.Cmd{Argv: argv, Dir: tree, Env: environ, Timeout: SuiteLimit})
		if err != nil {
			var missing *proc.NotFound
			if errors.As(err, &missing) {
				output = fmt.Sprintf("'%s' is not installed or not on PATH.", missing.Program)
			} else {
				output = err.Error()
			}
			break
		}
		seconds := num.Round(res.Took.Seconds(), 1)
		took = &seconds
		output = strings.TrimSpace(res.Stdout + "\n" + res.Stderr)
		if len(output) > 2000 {
			output = output[len(output)-2000:]
		}
		switch {
		case res.TimedOut:
			status = "timeout"
			output = fmt.Sprintf("Still running after %d seconds; stopped.", int(SuiteLimit.Seconds()))
		case res.OK():
			status = "pass"
		default:
			status = "fail"
		}
		if !res.TimedOut {
			c := res.Code
			code = &c
		}
	}
	text := fmt.Sprintf("$ %s\nstatus: %s exit code: %s seconds: %s\n\n%s\n", command, status, exitText(code), floatText(took), output)
	if os.MkdirAll(filepath.Dir(log), 0o755) == nil {
		_ = os.WriteFile(log, []byte(text), 0o644)
	}
	switch status {
	case "pass":
		result.Status = "pass"
	case "fail", "timeout":
		result.Status = "fail"
	default:
		result.Status = "not_run"
	}
	result.ExitCode = code
	return result, took
}

func floatText(f *float64) string {
	if f == nil {
		return "None"
	}
	return fmt.Sprint(*f)
}
