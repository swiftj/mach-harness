package suite

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"mach/internal/proc"
	"mach/internal/refusal"
	"mach/internal/station/build/core"
	"mach/internal/store"
)

// Running one Python test file, or one test, on its own: how (TestFileTemplate), whether it can be trusted here
// (CalibrateTestFile, once, at the start), and which tests a task added or changed (TestsOfThisTask).

var (
	testFileRE   = regexp.MustCompile(`(?:^|/)(?:test_[^/]*\.py|[^/]*_test\.py)$`)
	envAssignRE  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=`)
	pythonNameRE = regexp.MustCompile(`^python[0-9.]*$`)
	pytestInRE   = regexp.MustCompile(`(?:^|[\s/])(?:pytest|py\.test)(?:\s|$)`)
	noTestsRE    = regexp.MustCompile(`(?i)\bRan 0 tests\b|NO TESTS RAN|no tests ran|collected 0 items`)
)

// The Python that runs a test file on its own when the project's test command does not say how: python3 on the PATH the
// project's commands run with.
const python = "python3"

// FileCheck is build.json's test_file_check: whether running one Python test file on its own can be trusted here.
type FileCheck struct {
	Trusted        bool       `json:"trusted"`
	CheckedWith    string     `json:"checked_with,omitzero"`
	Seconds        *float64   `json:"seconds,omitzero"`
	Command        string     `json:"command,omitzero"`
	OneTestAtATime *bool      `json:"one_test_at_a_time,omitzero"`
	Why            string     `json:"why,omitzero"`
	Rest           store.Rest `json:"-"`
}

// configuredTemplate is build.commands.test_file (or audit.commands.test_file) when it holds {files}.
func (s *Suite) configuredTemplate() string {
	for _, given := range []string{s.B.Config.Build.Commands["test_file"], core.AuditCommand(s.B.Config, "test_file")} {
		if strings.Contains(given, "{files}") {
			return strings.TrimSpace(given)
		}
	}
	return ""
}

// commandWords is a command's words without the leading VAR=value assignments (kept apart), or nil.
func commandWords(command string) (lead, argv []string) {
	words, err := proc.Split(command)
	if err != nil {
		return nil, nil
	}
	for len(words) > 0 && envAssignRE.MatchString(words[0]) {
		lead, words = append(lead, words[0]), words[1:]
	}
	return lead, words
}

func quoteAll(words []string) []string {
	out := make([]string, len(words))
	for i, w := range words {
		out[i] = proc.Quote(w)
	}
	return out
}

// Joined is words as one command line that proc.Split (and a shell) reads back as them.
func Joined(words []string) string { return strings.Join(quoteAll(words), " ") }

// TestFileTemplate is how this project runs only some Python test files: a command with a {files} place, or "" when
// it cannot be known. The project's own setting wins (build.commands.test_file or audit.commands.test_file, holding
// {files}); otherwise it is worked out for Python's unittest and pytest. The other runners are RunnerCommands'.
// 0.38.1: build.py test_file_template.
func (s *Suite) TestFileTemplate() string {
	if given := s.configuredTemplate(); given != "" {
		return given
	}
	lead, argv := commandWords(str(s.B.Record.TestCmd))
	if len(argv) == 0 {
		return ""
	}
	program := path.Base(filepath.ToSlash(argv[0]))
	if pythonNameRE.MatchString(program) {
		if at := slices.Index(argv, "-m"); at >= 0 {
			module := ""
			if at+1 < len(argv) {
				module = argv[at+1]
			}
			if module == "unittest" || module == "pytest" {
				return strings.Join(append(quoteAll(append(lead, argv[:at+2]...)), "{files}"), " ")
			}
		}
	}
	if program == "pytest" || program == "py.test" {
		return strings.Join(append(quoteAll(append(lead, argv[0])), "{files}"), " ")
	}
	return ""
}

// committedFiles are the files Git holds as committed in this working copy that are there (a sparse working copy
// leaves some out), in name order.
func (s *Suite) committedFiles() []string {
	var out []string
	for _, name := range strings.Split(s.B.Git(s.B.Work(), "ls-files").Stdout, "\n") {
		if name != "" && isFile(filepath.Join(s.B.Work(), name)) {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}

func isFile(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.Mode().IsRegular()
}

// CalibrateTestFile decides, once, at the start, whether running one Python test file on its own can be trusted here.
// It is trusted only if a committed test file, which passes in the whole suite, also passes when run on its own;
// otherwise a new test could fail on its own for a reason that is not the test, and be counted as seen failing. When
// trusted it records the command (test_file_cmd) and, when one committed test passes run alone, how one test is run
// (test_one). The caller keeps the check in test_file_check. 0.38.1: build.py calibrate_test_file.
func (s *Suite) CalibrateTestFile() (FileCheck, error) {
	b := s.B
	var known []string
	for _, name := range s.committedFiles() {
		if testFileRE.MatchString(name) {
			known = append(known, name)
		}
	}
	if len(known) == 0 {
		return FileCheck{Why: "no Python test file is committed yet to check a single-file run against"}, nil
	}
	own := s.TestFileTemplate()
	candidates := []string{own}
	if own == "" {
		candidates = []string{python + " -m unittest {files}", python + " -m pytest {files}"}
	}
	timeout := min(120, s.SuiteLimit())
	why := "no single-file command passed the check"
	for _, template := range candidates {
		tried, err := b.RunCommand(strings.ReplaceAll(template, "{files}", proc.Quote(known[0])), seconds(timeout), "")
		if err != nil {
			if r, ok := refusal.As(err); ok {
				why = fmt.Sprintf("the single-file command could not run (%s)", r.Message)
				continue
			}
			return FileCheck{}, err
		}
		if tried.Passed {
			b.Record.TestFileCmd = &template
			took, one := tried.Seconds, false
			check := FileCheck{Trusted: true, CheckedWith: known[0], Seconds: &took, Command: template, OneTestAtATime: &one}
			// Can one test be run on its own? Only for runners whose form is known, and only if a committed test passes that way.
			kind := ""
			if pytestInRE.MatchString(template) {
				kind = "pytest"
			} else if strings.Contains(template, "-m unittest") {
				kind = "unittest"
			}
			first := ""
			if kind != "" && s.Hooks.TestsIn != nil {
				if data, err := os.ReadFile(filepath.Join(b.Work(), known[0])); err == nil {
					existing, _ := s.Hooks.TestsIn(string(data))
					names := make([]string, 0, len(existing))
					for name := range existing {
						names = append(names, name)
					}
					slices.Sort(names)
					for _, name := range names {
						if kind == "pytest" || strings.Contains(name, ".") {
							first = name
							break
						}
					}
				}
			}
			if kind != "" && first != "" {
				b.Record.TestOne = &kind
				proof, err := s.RunOneTest(known[0], first, timeout)
				if err != nil {
					return FileCheck{}, err
				}
				if proof != nil && proof.Passed {
					one = true
				} else {
					b.Record.TestOne = nil
				}
			}
			return check, nil
		}
		why = fmt.Sprintf("%s passes in the whole suite but not when run on its own, so single-file runs are not trusted here", known[0])
	}
	if own == "" {
		why += "; set build.commands.test_file to name a command with {files}"
	}
	return FileCheck{Why: why}, nil
}

// FileTest is one test of a task: its file and its name ("Class.test_name").
type FileTest struct{ File, Test string }

// TestsOfThisTask are the tests this task added or changed, or nil when that cannot be read from the files. Several
// tasks often share one test file, and the suite may already be failing from an earlier task's tests, so whether this
// task's test was seen failing is asked of its own tests. 0.38.1: build.py tests_of_this_task.
func (s *Suite) TestsOfThisTask(files []string) []FileTest {
	if s.Hooks.TestsIn == nil {
		return nil
	}
	var mine []FileTest
	for _, name := range files {
		full := filepath.Join(s.B.Work(), name)
		if !isFile(full) {
			continue
		}
		if !testFileRE.MatchString(name) {
			return nil // the task changed something that is not a Python test file: judged the old way
		}
		data, err := os.ReadFile(full)
		if err != nil {
			return nil
		}
		now, ok := s.Hooks.TestsIn(string(data))
		if !ok {
			return nil
		}
		before := map[string]string{}
		if shown := s.B.Git(s.B.Work(), "show", "HEAD:"+name); shown.OK() {
			if before, ok = s.Hooks.TestsIn(shown.Stdout); !ok {
				return nil
			}
		}
		names := make([]string, 0, len(now))
		for t := range now {
			names = append(names, t)
		}
		slices.Sort(names)
		for _, t := range names {
			if code, had := before[t]; !had || code != now[t] {
				mine = append(mine, FileTest{File: name, Test: t})
			}
		}
	}
	return mine
}

// OneTestCommand is the command that runs exactly one test, for the runners whose form is known; "" otherwise.
// 0.38.1: build.py one_test_command.
func (s *Suite) OneTestCommand(name, test string) string {
	template, kind := s.testFileCmd(), str(s.B.Record.TestOne)
	if template == "" {
		return ""
	}
	switch kind {
	case "pytest":
		return strings.ReplaceAll(template, "{files}", proc.Quote(name+"::"+strings.ReplaceAll(test, ".", "::")))
	case "unittest":
		if !strings.Contains(test, ".") {
			return "" // unittest does not collect a test function outside a class
		}
		return strings.ReplaceAll(template, "{files}", proc.Quote(name)) + " -k " + proc.Quote("*."+test)
	}
	return ""
}

// RunOneTest is one test run on its own: passed or failed, or nil when the runner found no such test (so nothing is
// known). 0.38.1: build.py run_one_test.
func (s *Suite) RunOneTest(name, test string, timeout int) (*Run, error) {
	command := s.OneTestCommand(name, test)
	if command == "" {
		return nil, nil
	}
	done, err := s.B.RunCommand(command, seconds(timeout), "")
	if err != nil {
		return nil, err
	}
	if noTestsRE.MatchString(done.Output) || done.ExitCode == 5 || done.ExitCode == 124 {
		return nil, nil
	}
	return runOf(done), nil
}

// TaskTests is each of a task's tests run on its own: which fail and which already pass.
type TaskTests struct {
	Failed  []string `json:"failed"`
	Passed  []string `json:"passed"`
	Seconds float64  `json:"seconds"`
	Output  string   `json:"-"`
}

// RunThisTasksTests runs each of this task's tests on its own; nil when that cannot be done (no tests read, more than
// 40, or no checked way to run one test). 0.38.1: build.py run_this_tasks_tests.
func (s *Suite) RunThisTasksTests(files []string) (*TaskTests, error) {
	mine := s.TestsOfThisTask(files)
	kind := str(s.B.Record.TestOne)
	if len(mine) == 0 || len(mine) > 40 || kind != "unittest" && kind != "pytest" {
		return nil, nil
	}
	timeout := min(120, s.SuiteLimit())
	out := &TaskTests{Failed: []string{}, Passed: []string{}}
	var outputs []string
	for _, t := range mine {
		done, err := s.RunOneTest(t.File, t.Test, timeout)
		if err != nil || done == nil {
			return nil, err
		}
		out.Seconds += done.Seconds
		if done.Passed {
			out.Passed = append(out.Passed, t.Test)
		} else {
			out.Failed = append(out.Failed, t.Test)
			outputs = append(outputs, done.Output)
		}
	}
	out.Seconds = core.Round1(out.Seconds)
	out.Output = strings.Join(outputs, "\n")
	return out, nil
}
