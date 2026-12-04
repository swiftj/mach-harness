package suite

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"encoding/json/jsontext"

	"mach/internal/station/build/core"
	"mach/internal/store"
)

// Suspected flaky tests. A whole-suite run that must pass and fails only in tests outside the files this ticket has
// changed is run once more. A pass then carries on, and the tests that failed and then passed are recorded as suspected
// flaky: in build.json's suspected_flaky (in a lane, in lane.json and on the task, which the join copies) and in the
// build report's, for the reviewers and the merge station. A failure that names a test of the ticket's own, or that
// cannot be read test by test, is never run again. The failing tests are read from the runners' own summary lines; a
// run whose output names none of them is a real failure.

// FailingTest is one test a failed run names: its file, or for Go its package's folder in the working copy.
type FailingTest struct {
	Name   string     `json:"name"`
	File   string     `json:"file,omitzero"`
	Folder string     `json:"folder,omitzero"` // "." for the module's root
	Rest   store.Rest `json:"-"`
}

// FlakyEntry is one suspected flaky run: build.json's (or lane.json's, or a lane task's) suspected_flaky[].
type FlakyEntry struct {
	Step      string        `json:"step"`
	Task      *string       `json:"task"`
	Loop      int           `json:"loop"`
	At        string        `json:"at"`
	Command   string        `json:"command"`
	RanOn     *string       `json:"ran_on"`
	Tests     []FailingTest `json:"tests"`
	FirstRun  FlakyRun      `json:"first_run"`
	SecondRun FlakyRun      `json:"second_run"`
	Lane      string        `json:"lane,omitzero"`
	Rest      store.Rest    `json:"-"`
}

// FlakyRun is one of the two runs of a suspected flaky entry; only the first keeps its output.
type FlakyRun struct {
	Passed     bool       `json:"passed"`
	ExitCode   int        `json:"exit_code"`
	Seconds    float64    `json:"seconds"`
	OutputTail *string    `json:"output_tail,omitzero"`
	Rest       store.Rest `json:"-"`
}

type failingLine struct {
	how     string // "file", "module" or "package"
	pattern *regexp.Regexp
}

var failingLines = []failingLine{
	// pytest's short summary: FAILED tests/test_x.py::T::test_y - ...
	{"file", regexp.MustCompile(`(?m)^(?:FAILED|ERROR) ([^\s:]+\.py)(::\S+)?`)},
	// unittest: FAIL: test_y (tests.test_x.T) or (tests.test_x.T.test_y) on 3.11 and later
	{"module", regexp.MustCompile(`(?m)^(?:FAIL|ERROR): (\w+) \(([\w.]+)\)`)},
	// Jest and Vitest: FAIL  src/a.test.ts (> suite > test). Python's \b after the name: the rest starts with a
	// character that is not a word character, or is empty.
	{"file", regexp.MustCompile(`(?m)^[ \t]*FAIL[ \t]+([^\s>]+\.[cm]?[jt]sx?)((?:[^\w\n].*)?)$`)},
	// Playwright: 1) [chromium] › tests/a.spec.ts:10:5 › name
	{"file", regexp.MustCompile(`(?m)^[ \t]*\d+\) \[[^\]]+\] › ([^\s:]+\.[cm]?[jt]sx?):\d+(?::\d+)? › (.+)$`)},
	// go test: FAIL<TAB>example.com/mod/pkg<TAB>0.01s
	{"package", regexp.MustCompile(`(?m)^FAIL[ \t]+(\S+)[ \t]+[\d.]+s[ \t]*$`)},
}

// listedAll is every file Git does not ignore in a working copy (committed, or new), as git ls-files names them.
func (s *Suite) listedAll() []string {
	var out []string
	for _, name := range strings.Split(s.B.Git(s.B.Work(), "ls-files", "-z", "--cached", "--others", "--exclude-standard").Stdout, "\x00") {
		if name != "" {
			out = append(out, name)
		}
	}
	return out
}

// moduleFile is the test file a unittest module path names (tests.test_x.T, or test_x.T when discovery starts in
// tests/), or "". 0.38.1: build.py module_file.
func (s *Suite) moduleFile(dotted string, listed []string) string {
	parts := strings.Split(dotted, ".")
	if len(parts) >= 2 && parts[0] == "unittest" && parts[1] == "loader" {
		return ""
	}
	for size := len(parts); size > 0; size-- {
		tail := strings.Join(parts[:size], "/") + ".py"
		var found []string
		for _, name := range listed {
			if strings.HasSuffix(name, ".py") && (name == tail || strings.HasSuffix(name, "/"+tail)) {
				found = append(found, name)
			}
		}
		if len(found) == 1 {
			return found[0]
		}
		if len(found) > 1 {
			return ""
		}
	}
	return ""
}

var moduleLineRE = regexp.MustCompile(`(?m)^module\s+(\S+)`)

// goFolder is the folder of the working copy a Go package's import path names, from go.mod's module line; "" when it
// is not this module's.
func (s *Suite) goFolder(pkg string) string {
	data, err := os.ReadFile(filepath.Join(s.B.Work(), "go.mod"))
	if err != nil {
		return ""
	}
	m := moduleLineRE.FindStringSubmatch(string(data))
	if m == nil || !(pkg == m[1] || strings.HasPrefix(pkg, m[1]+"/")) {
		return ""
	}
	if rest := strings.TrimLeft(pkg[len(m[1]):], "/"); rest != "" {
		return rest
	}
	return "."
}

// FailingTests are the tests a failed run's output names, each with its file (or Go package folder); nil when they
// cannot all be read. 0.38.1: build.py failing_tests.
func (s *Suite) FailingTests(output string) []FailingTest {
	var found []FailingTest
	var listed []string
	listedOnce := false
	for _, line := range failingLines {
		for _, m := range line.pattern.FindAllStringSubmatch(output, -1) {
			switch line.how {
			case "file":
				rest := ""
				if len(m) > 2 {
					rest = strings.TrimSpace(m[2])
				}
				name := m[1]
				if strings.HasPrefix(rest, "::") {
					name += rest
				} else if rest != "" {
					name += " > " + strings.TrimSpace(strings.TrimLeft(rest, "> "))
				}
				found = append(found, FailingTest{Name: name, File: m[1]})
			case "module":
				if !listedOnce {
					listed, listedOnce = s.listedAll(), true
				}
				test, dotted := m[1], m[2]
				own := strings.HasSuffix(dotted, "."+test)
				lookup, name := dotted, dotted
				if own {
					lookup = dotted[:len(dotted)-len(test)-1]
				} else {
					name = dotted + "." + test
				}
				where := s.moduleFile(lookup, listed)
				if where == "" && strings.HasPrefix(dotted, "unittest.loader") {
					where = s.moduleFile(test, listed) // a module that could not be loaded: its name is the test's
				}
				found = append(found, FailingTest{Name: name, File: where})
			default:
				found = append(found, FailingTest{Name: m[1], Folder: s.goFolder(m[1])})
			}
		}
	}
	var unique []FailingTest
	seen := map[[3]string]bool{}
	for _, f := range found {
		k := [3]string{f.Name, f.File, f.Folder}
		if !seen[k] {
			seen[k] = true
			unique = append(unique, f)
		}
	}
	if len(unique) == 0 {
		return nil
	}
	for _, f := range unique {
		if f.File == "" && f.Folder == "" {
			return nil
		}
	}
	return unique
}

// ownFiles is every file this ticket has changed so far, committed or not, and every test file it committed.
func (s *Suite) ownFiles() map[string]bool {
	names := map[string]bool{}
	if s.Hooks.TicketFiles != nil {
		if files, err := s.Hooks.TicketFiles(s.B); err == nil { // before any change (the baseline) nothing is the ticket's
			for _, n := range files {
				names[n] = true
			}
		}
	}
	for _, n := range s.B.ChangedFiles() {
		names[n] = true
	}
	for _, n := range s.testFiles() {
		names[n] = true
	}
	delete(names, "")
	return names
}

// OutsideTicket reports whether no failing test is in a file (or, for Go, a package folder) this ticket has changed.
// 0.38.1: build.py outside_ticket.
func (s *Suite) OutsideTicket(failing []FailingTest) bool {
	mine := s.ownFiles()
	for _, f := range failing {
		if f.File != "" && mine[f.File] {
			return false
		}
		if f.Folder != "" {
			folder := ""
			if f.Folder != "." {
				folder = strings.TrimRight(f.Folder, "/") + "/"
			}
			for name := range mine {
				if strings.HasPrefix(name, folder) && !strings.Contains(name[len(folder):], "/") {
					return false
				}
			}
		}
	}
	return true
}

// RunSuiteToPass is the whole suite, for a step that needs it to pass (step: "green", "done", "finish", "start",
// "join"). A failure only in tests outside the ticket's changes is run once more; a pass then is recorded as suspected
// flaky and returned with SuspectedFlaky set. task may be nil; light as RunTests. 0.38.1: build.py run_suite_to_pass.
func (s *Suite) RunSuiteToPass(step string, task *core.Task, light *Light) (*Run, error) {
	first, err := s.RunTests(light)
	if err != nil {
		return nil, err
	}
	if first.Passed || first.TimedOut() || EnvironmentFault(first) != "" {
		return first, nil
	}
	failing := s.FailingTests(first.Output)
	if failing == nil || !s.OutsideTicket(failing) {
		return first, nil
	}
	second, err := s.RunTests(light)
	if err != nil {
		return nil, err
	}
	if !second.Passed {
		second.RanTwice = "The whole suite failed in tests outside this ticket's changes and was run once more; it failed again, so it is a real failure."
		return second, nil
	}
	tail := lastRunes(first.OutputTail, 1500)
	entry := FlakyEntry{Step: step, Loop: s.B.Record.Loop, At: s.B.Stamp(), Command: first.Command, Tests: failing,
		FirstRun:  FlakyRun{Passed: false, ExitCode: first.ExitCode, Seconds: first.Seconds, OutputTail: &tail},
		SecondRun: FlakyRun{Passed: true, ExitCode: second.ExitCode, Seconds: second.Seconds}}
	if task != nil {
		id := task.ID
		entry.Task = &id
	}
	if head := s.B.Head(); head != "" {
		entry.RanOn = &head
	}
	if s.B.Kind == core.LaneBuild {
		entry.Lane = s.B.LaneName
	}
	s.recordFlaky(entry, task)
	second.SuspectedFlaky = &entry
	return second, nil
}

// recordFlaky keeps a suspected flaky run in the build's record; in a lane also on the task, which the join copies
// into build.json. 0.38.1: build.py record_flaky.
func (s *Suite) recordFlaky(entry FlakyEntry, task *core.Task) {
	var all []jsontext.Value
	_, _ = s.B.Record.Extra("suspected_flaky", &all)
	_ = s.B.Record.SetExtra("suspected_flaky", append(all, core.Raw(entry)))
	if task != nil && s.B.Kind == core.LaneBuild {
		var mine []jsontext.Value
		core.Decode(task.SuspectFlaky, &mine)
		task.SuspectFlaky = core.Raw(append(mine, core.Raw(entry)))
	}
	more := map[string]any{"task": anyID(entry.Task), "tests": len(entry.Tests)}
	if s.B.Kind == core.LaneBuild {
		more["lane"] = s.B.LaneName
	}
	s.B.Gate("build."+entry.Step, "pass", "suspected-flaky", false, more)
}

func anyID(id *string) any {
	if id == nil {
		return nil
	}
	return *id
}

// FlakyWords is one sentence for a step's answer when its suite passed only on the second run; "" otherwise.
// 0.38.1: build.py flaky_words.
func FlakyWords(run *Run) string {
	if run == nil || run.SuspectedFlaky == nil {
		return ""
	}
	var names []string
	for _, t := range run.SuspectedFlaky.Tests {
		names = append(names, t.Name)
	}
	shown := strings.Join(names[:min(5, len(names))], ", ")
	if len(names) > 5 {
		shown += fmt.Sprintf(" and %d more", len(names)-5)
	}
	return fmt.Sprintf(" The whole suite first failed in tests outside this ticket's changes (%s) and passed when run once more: recorded as "+
		"suspected flaky for the reviewers.", shown)
}

// FlakyReport is every suspected flaky run of a build: its own record's, and those a lane recorded on its tasks.
// 0.38.1: build.py flaky_report.
func FlakyReport(rec *core.Record) []FlakyEntry {
	var raw []jsontext.Value
	_, _ = rec.Extra("suspected_flaky", &raw)
	for _, t := range rec.Tasks {
		var more []jsontext.Value
		if core.Decode(t.SuspectFlaky, &more) {
			raw = append(raw, more...)
		}
	}
	found := []FlakyEntry{}
	seen := map[string]bool{}
	for _, item := range raw {
		var e FlakyEntry
		if item.Kind() != '{' || store.Unmarshal(item, &e) != nil {
			continue
		}
		key := string(core.Raw(e))
		if !seen[key] {
			seen[key] = true
			found = append(found, e)
		}
	}
	return found
}

func lastRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[len(r)-n:])
}
