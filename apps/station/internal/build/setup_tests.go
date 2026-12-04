package build

// build.py's "the setup command", its second half: running one Python test file, or one test, on its own (TEST_FILE_RE
// to run_this_tasks_tests).

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"

	"mach/station/internal/pyjson"
)

// TestFileRe is TEST_FILE_RE (.search).
var TestFileRe = regexp.MustCompile(`(?:\A|/)(?:test_[^/]*\.py|[^/]*_test\.py)\n?\z`)

var (
	envAssignRe   = regexp.MustCompile(`\A[A-Za-z_][A-Za-z0-9_]*=`)
	pythonNameRe  = regexp.MustCompile(`\Apython[0-9.]*\z`)
	pytestInRe    = regexp.MustCompile(`(?:\A|[` + pyjson.SpaceClass + `/])(?:pytest|py\.test)(?:` + S + `|\n?\z)`)
	pythonExeOnce sync.Once
	pythonExe     string
)

// PythonExecutable is what build.py's sys.executable would be when the station runs as `python3 build.py` here, worked
// out without starting Python (the native program must not use Python where it is in use): "" when there is no python3.
//
// The shell finds python3 on PATH (Which), and CPython records that path, made absolute, symlinks kept; then:
//   - PYTHONEXECUTABLE, when set, is what CPython takes as its executable instead (searched on PATH when it has no "/");
//   - Apple's /usr/bin/python3 is xcode-select's shim, which runs <developer dir>/usr/bin/python3 by that path;
//   - a Homebrew Python's sitecustomize.py sets sys.executable to its opt path when the interpreter's real path is under
//     the Cellar prefix it names and the interpreter is not a virtual environment's: read from that file, as written.
var PythonExecutable = func() string {
	pythonExeOnce.Do(func() { pythonExe = pythonExecutable() })
	return pythonExe
}

func pythonExecutable() string {
	if given := os.Getenv("PYTHONEXECUTABLE"); given != "" {
		if !strings.Contains(given, "/") {
			given = Which(given)
		}
		if given != "" {
			return absPath(given)
		}
	}
	found := Which("python3")
	if found == "" {
		return ""
	}
	found = absPath(found)
	if found == "/usr/bin/python3" && isXcodeShim(found) {
		return developerDir() + "/usr/bin/python3"
	}
	if venv(found) {
		return found
	}
	real, err := filepath.EvalSymlinks(found)
	if err != nil {
		return found
	}
	if value := homebrewExecutable(real); value != "" {
		return value
	}
	return found
}

func absPath(path string) string {
	if filepath.IsAbs(path) {
		return path
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return path
	}
	return abs
}

// venv is whether the interpreter at path is a virtual environment's (a pyvenv.cfg beside its bin folder or in it).
func venv(path string) bool {
	bin := filepath.Dir(path)
	return pyjson.IsFile(filepath.Join(filepath.Dir(bin), "pyvenv.cfg")) || pyjson.IsFile(filepath.Join(bin, "pyvenv.cfg"))
}

// isXcodeShim is whether /usr/bin/python3 is xcode-select's tool shim rather than a Python.
func isXcodeShim(path string) bool {
	data, err := os.ReadFile(path)
	return err == nil && strings.Contains(string(data), "com.apple.dt.xcode_select.tool-shim")
}

// developerDir is the folder xcode-select's shims run tools from: DEVELOPER_DIR, else the selected folder, else the
// Command Line Tools, else Xcode's.
func developerDir() string {
	if dir := os.Getenv("DEVELOPER_DIR"); dir != "" {
		return strings.TrimRight(dir, "/")
	}
	if link, err := os.Readlink("/var/db/xcode_select_link"); err == nil {
		return strings.TrimRight(link, "/")
	}
	if info, err := os.Stat("/Library/Developer/CommandLineTools"); err == nil && info.IsDir() {
		return "/Library/Developer/CommandLineTools"
	}
	return "/Applications/Xcode.app/Contents/Developer"
}

var (
	brewPrefixRe = regexp.MustCompile(`if os\.path\.realpath\(sys\.executable\)\.startswith\('([^']*)'\):`)
	brewExecRe   = regexp.MustCompile(`sys\.executable = sys\._base_executable = '([^']*)'`)
)

// homebrewExecutable is the sys.executable a Homebrew Python's sitecustomize.py sets, for the interpreter whose real path
// is real ("" when it sets none).
func homebrewExecutable(real string) string {
	base := filepath.Dir(filepath.Dir(real)) // <prefix>/bin/python3.X
	version := strings.TrimPrefix(filepath.Base(real), "python")
	candidates := []string{filepath.Join(base, "lib", "python"+version, "sitecustomize.py")}
	if more, _ := filepath.Glob(filepath.Join(base, "lib", "python3.*", "sitecustomize.py")); len(more) > 0 {
		candidates = append(candidates, more...)
	}
	for _, path := range candidates {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		prefix, value := brewPrefixRe.FindSubmatch(data), brewExecRe.FindSubmatch(data)
		if prefix != nil && value != nil && strings.HasPrefix(real, string(prefix[1])) {
			return string(value[1])
		}
		return ""
	}
	return ""
}

// TestFileTemplate is test_file_template(cell): how this project runs only some Python test files, a command with a
// {files} place, or "" (None) when it cannot be known.
func TestFileTemplate(cell *Cell) string {
	if given := ConfiguredTemplate(cell); given != "" {
		return given
	}
	command, isStr := cell.State.Get("test_cmd").(string)
	var argv []string
	if isStr {
		var err error
		if argv, err = pyjson.ShlexSplit(command); err != nil {
			return ""
		}
	}
	var lead []string
	for len(argv) > 0 && envAssignRe.MatchString(argv[0]) {
		lead = append(lead, argv[0])
		argv = argv[1:]
	}
	if len(argv) == 0 {
		return ""
	}
	program := pathName(argv[0])
	var quoted []string
	for _, part := range lead {
		quoted = append(quoted, pyjson.ShlexQuote(part))
	}
	if pythonNameRe.MatchString(program) && inList(argv, "-m") {
		at := 0
		for i, part := range argv {
			if part == "-m" {
				at = i
				break
			}
		}
		module := ""
		if at+1 < len(argv) {
			module = argv[at+1]
		}
		if module == "unittest" || module == "pytest" {
			out := append([]string{}, quoted...)
			for _, part := range argv[:at+2] {
				out = append(out, pyjson.ShlexQuote(part))
			}
			return strings.Join(append(out, "{files}"), " ")
		}
	}
	if program == "pytest" || program == "py.test" {
		return strings.Join(append(append([]string{}, quoted...), pyjson.ShlexQuote(argv[0]), "{files}"), " ")
	}
	return ""
}

// CalibrateTestFile is calibrate_test_file(cell): decide once, at the start, whether running one test file on its own can
// be trusted in this project.
func CalibrateTestFile(cell *Cell) (*pyjson.Map, error) {
	var known []string
	for _, name := range strings.Split(Git(cell.Work(), "ls-files").Stdout, "\n") {
		if TestFileRe.MatchString(name) && pyjson.IsFile(pyjson.Join(cell.Work(), name)) { // not one a sparse cell leaves out
			known = append(known, name)
		}
	}
	sort.Strings(known)
	if len(known) == 0 {
		return pyjson.M("trusted", false, "why", "no Python test file is committed yet to check a single-file run against"), nil
	}
	own := TestFileTemplate(cell)
	candidates := []string{own}
	if own == "" {
		python := PythonExecutable()
		if python == "" {
			python = "python3"
		}
		candidates = []string{pyjson.ShlexQuote(python) + " -m unittest {files}", pyjson.ShlexQuote(python) + " -m pytest {files}"}
	}
	timeout := min(120, SuiteLimit(cell))
	why := "no single-file command passed the check"
	for _, template := range candidates {
		tried, err := RunCommand(cell, strings.ReplaceAll(template, "{files}", pyjson.ShlexQuote(known[0])), timeout, "")
		if err != nil {
			if b, ok := AsBuildError(err); ok {
				why = "the single-file command could not run (" + b.Message + ")"
				continue
			}
			return nil, err
		}
		if pyjson.Truthy(tried.Get("passed")) {
			cell.State.Set("test_file_cmd", template)
			check := pyjson.M("trusted", true, "checked_with", known[0], "seconds", tried.Get("seconds"), "command", template, "one_test_at_a_time", false)
			// Can one test be run on its own? Only for runners whose form is known, and only if a committed test passes that way.
			kind := ""
			if pytestInRe.MatchString(template) {
				kind = "pytest"
			} else if strings.Contains(template, "-m unittest") {
				kind = "unittest"
			}
			text, err := readTextReplace(pyjson.Join(cell.Work(), known[0]))
			if err != nil {
				return nil, err
			}
			existing := TestsIn(text)
			first := ""
			if existing != nil {
				names := existing.Keys()
				sort.Strings(names)
				for _, test := range names {
					if kind == "pytest" || strings.Contains(test, ".") {
						first = test
						break
					}
				}
			}
			if kind != "" && first != "" {
				cell.State.Set("test_one", kind)
				proof, err := RunOneTest(cell, known[0], first, timeout)
				if err != nil {
					return nil, err
				}
				if proof != nil && pyjson.Truthy(proof.Get("passed")) {
					check.Set("one_test_at_a_time", true)
				} else {
					cell.State.Pop("test_one")
				}
			}
			return check, nil
		}
		why = known[0] + " passes in the whole suite but not when run on its own, so single-file runs are not trusted here"
	}
	if own == "" {
		why += "; set build.commands.test_file to name a command with {files}"
	}
	return pyjson.M("trusted", false, "why", why), nil
}

// testsInScript is tests_in's body, run by the python3 PythonExecutable names: Python's own parser and ast.dump are the only
// exact way to tell whether a test's code changed.
const testsInScript = `import ast, json, sys
source = sys.stdin.buffer.read().decode("utf-8")
try:
    tree = ast.parse(source)
except (SyntaxError, ValueError):
    print("null")
else:
    found = {}
    for node in tree.body:
        if isinstance(node, (ast.FunctionDef, ast.AsyncFunctionDef)) and node.name.startswith("test"):
            found[node.name] = ast.dump(node)
        elif isinstance(node, ast.ClassDef):
            for item in node.body:
                if isinstance(item, (ast.FunctionDef, ast.AsyncFunctionDef)) and item.name.startswith("test"):
                    found[f"{node.name}.{item.name}"] = ast.dump(item)
    print(json.dumps(found))
`

// TestsIn is tests_in(source): each test in a Python test file, as "Class.test_name" (or "test_name" at module level),
// with a fingerprint of its code; nil (None) when the source does not parse, or when no python3 is here to parse it.
func TestsIn(source string) *pyjson.Map {
	python := PythonExecutable()
	if python == "" {
		return nil
	}
	done, err := Run([]string{python, "-I", "-c", testsInScript}, "", RunOpts{Input: &source, Replace: true})
	if err != nil || done.ReturnCode != 0 {
		return nil
	}
	value, err := pyjson.Loads([]byte(done.Stdout))
	if err != nil {
		return nil
	}
	return pyjson.Dict(value)
}

// FileTest is a (file, test) pair of tests_of_this_task.
type FileTest struct{ File, Test string }

// TestsOfThisTask is tests_of_this_task(cell, files): (file, test) for every test this task added or changed, or nil
// (None) when that cannot be read from the files.
func TestsOfThisTask(cell *Cell, files []string) ([]FileTest, error) {
	var mine []FileTest
	for _, name := range files {
		path := pyjson.Join(cell.Work(), name)
		if !pyjson.IsFile(path) {
			continue
		}
		if !TestFileRe.MatchString(name) {
			return nil, nil // the task changed something that is not a Python test file: judged the old way
		}
		text, err := readTextReplace(path)
		if err != nil {
			return nil, err
		}
		nowTests := TestsIn(text)
		shown := Git(cell.Work(), "show", "HEAD:"+name)
		before := pyjson.NewMap()
		if shown.ReturnCode == 0 {
			before = TestsIn(shown.Stdout)
		}
		if nowTests == nil || before == nil {
			return nil, nil
		}
		for _, test := range nowTests.Keys() {
			if !before.Has(test) || !pyjson.Equal(before.Get(test), nowTests.Get(test)) {
				mine = append(mine, FileTest{name, test})
			}
		}
	}
	return mine, nil
}

// OneTestCommand is one_test_command(cell, name, test): the command that runs exactly one test, for the runners whose
// form is known; "" (None) otherwise.
func OneTestCommand(cell *Cell, name, test string) string {
	template, ok := cell.State.Get("test_file_cmd").(string)
	kind := cell.State.Get("test_one")
	if !ok || !(pyjson.Equal(kind, "unittest") || pyjson.Equal(kind, "pytest")) {
		return ""
	}
	if pyjson.Equal(kind, "pytest") {
		return strings.ReplaceAll(template, "{files}", pyjson.ShlexQuote(name+"::"+strings.ReplaceAll(test, ".", "::")))
	}
	if !strings.Contains(test, ".") {
		return "" // unittest does not collect a test function outside a class
	}
	return strings.ReplaceAll(template, "{files}", pyjson.ShlexQuote(name)) + " -k " + pyjson.ShlexQuote("*."+test)
}

// noTestsPattern is NO_TESTS_RE's pattern: IGNORECASE, so each i is Python's (ciI), and its \b (Unicode) is the
// character on each side; it is only searched for, never read.
const noTestsPattern = `(?:\A|[^` + pyjson.WordClass + `])Ran 0 tests(?:[^` + pyjson.WordClass + `]|\z)|NO TESTS RAN|no tests ran|collected 0 ` + ciI + `tems`

// NoTestsRe is NO_TESTS_RE (.search).
var NoTestsRe = regexp.MustCompile(`(?i)` + noTestsPattern)

// RunOneTest is run_one_test(cell, name, test, timeout): one test run on its own, or nil (None) when the runner found no
// such test.
func RunOneTest(cell *Cell, name, test string, timeout int) (*pyjson.Map, error) {
	command := OneTestCommand(cell, name, test)
	if command == "" {
		return nil, nil
	}
	done, err := RunCommand(cell, command, timeout, "")
	if err != nil {
		return nil, err
	}
	if NoTestsRe.MatchString(pyjson.PyStr(done.Get("output"))) || pyjson.Equal(done.Get("exit_code"), int64(5)) || pyjson.Equal(done.Get("exit_code"), int64(124)) {
		return nil, nil
	}
	return done, nil
}

// RunThisTasksTests is run_this_tasks_tests(cell, files): each of this task's tests run on its own, which fail and which
// already pass; nil (None) when that cannot be done.
func RunThisTasksTests(cell *Cell, files []string) (*pyjson.Map, error) {
	mine, err := TestsOfThisTask(cell, files)
	if err != nil {
		return nil, err
	}
	one := cell.State.Get("test_one")
	if len(mine) == 0 || len(mine) > 40 || !(pyjson.Equal(one, "unittest") || pyjson.Equal(one, "pytest")) {
		return nil, nil
	}
	timeout := min(120, SuiteLimit(cell))
	failed, passed, seconds, output := []any{}, []any{}, 0.0, []string{}
	for _, item := range mine {
		done, err := RunOneTest(cell, item.File, item.Test, timeout)
		if err != nil {
			return nil, err
		}
		if done == nil {
			return nil, nil
		}
		seconds += pyFloatOf(key(done, "seconds"))
		if pyjson.Truthy(key(done, "passed")) {
			passed = append(passed, item.Test)
		} else {
			failed = append(failed, item.Test)
			output = append(output, pyjson.PyStr(key(done, "output")))
		}
	}
	return pyjson.M("failed", failed, "passed", passed, "seconds", pyjson.Round(seconds, 1), "output", strings.Join(output, "\n")), nil
}
