package suite

import (
	"encoding/json/v2"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"mach/internal/refusal"
	"mach/internal/station/build/core"
	"mach/internal/store"
)

// Focused runs and checkpoints. A task is judged by the tests that can tell whether it works, and the whole suite runs
// at checkpoints. red runs only the task's new or changed test files; green and done run the ticket's tests (every test
// file this ticket has added or changed so far). The whole suite runs at the baseline, the last step of each lane, the
// join, the finish, and at a green or done when it is due: when the time since the last whole run is at least
// CheckpointShare times what that run took, when it last failed, or when it takes under AlwaysWholeSeconds.
// build.suite "every-task" runs it at every green and done. Where no focused run can be trusted for a task's files, the
// whole suite runs.
//
// A runner recognises a test file by its path and gives the command that runs it alone. Each runner is checked once (it
// is trusted only if a committed test file, which passes in the whole suite, also passes when run alone) and only when
// the ticket first needs it; the result is kept in build.json's focused. build.commands.test_file with {files} wins for
// every runner. MACH never adds --rerun, --rerun-tasks, clean or --no-build-cache to a Gradle or Maven command.

const (
	CheckpointShare    = 10
	AlwaysWholeSeconds = 5.0
	StrugglingTries    = 3
	AssumedTaskSeconds = 300 // for the start's estimate only: the builder's own work on one task, between its test runs
	// FocusedSetting is the setting that makes a focused run possible where MACH cannot work one out.
	FocusedSetting = "build.commands.test_file in .factory/config.json (a command with {files} that runs only the test files named)"
)

// SuiteModes are build.suite's values.
var SuiteModes = []string{"checkpoints", "every-task"}

// RunnerNames are the runners as a person reads them.
var RunnerNames = map[string]string{"python": "Python", "gradle": "Gradle", "maven": "Maven", "javascript": "JavaScript or TypeScript",
	"go": "Go", "rust": "Rust", "other": "build.test_file_pattern"}

func runnerName(kind string) string {
	if n, ok := RunnerNames[kind]; ok {
		return n
	}
	return kind
}

var (
	gradleBuild    = []string{"build.gradle", "build.gradle.kts"}
	gradleSettings = []string{"settings.gradle", "settings.gradle.kts"}
	jvmFileRE      = regexp.MustCompile(`\.(?:java|kt|groovy)$`)
	jvmNameRE      = regexp.MustCompile(`(?:Tests?\.(?:java|kt|groovy)|IT\.(?:java|kt)|Spec\.groovy)$`)
	jvmMarkRE      = regexp.MustCompile(`@(?:Test|ParameterizedTest|RepeatedTest|TestFactory|TestTemplate)\b|\bextends\s+(?:Specification|TestCase)\b` +
		`|:\s*(?:StringSpec|FunSpec|DescribeSpec|BehaviorSpec|ShouldSpec|FreeSpec|WordSpec|FeatureSpec|ExpectSpec|AnnotationSpec)\s*\(`)
	jvmAbstractRE   = regexp.MustCompile(`\babstract\s+class\b`)
	jsTestRE        = regexp.MustCompile(`(?:^|/)(?:[^/]+\.(?:test|spec)\.[cm]?[jt]sx?|__tests__/(?:[^/]+/)*[^/]+\.[cm]?[jt]sx?)$`)
	jsOtherRunnerRE = regexp.MustCompile(`['"](?:@playwright/test|cypress)['"]`)
	goTestRE        = regexp.MustCompile(`(?:^|/)[^/]+_test\.go$`)
	rustTestRE      = regexp.MustCompile(`(?:^|/)tests/[^/]+\.rs$`)
	packageLineRE   = regexp.MustCompile(`(?m)^\s*package\s+([\w.]+)`)
	testNameRE      = regexp.MustCompile(`(?:^|/)(?:test_[^/]*|[^/]*(?:_test|_spec|\.test|\.spec|Test|Tests|Spec|IT))` +
		`\.(?:py|rb|js|jsx|ts|tsx|mjs|cjs|java|kt|kts|groovy|scala|go|rs|swift|cs|php|exs?|dart|cpp|cc|c|m)$`)
	nothingRanRE = regexp.MustCompile(`(?i)\bRan 0 tests\b|NO TESTS RAN|no tests ran|collected 0 items|\bno test files\b|no tests to run|No tests found|No test files found|\brunning 0 tests\b`)
)

// SuiteMode is build.suite in .factory/config.json, else what the start recorded, else "checkpoints".
// 0.38.1: build.py suite_mode.
func (s *Suite) SuiteMode() string {
	if slices.Contains(SuiteModes, s.B.Config.Build.Suite) {
		return s.B.Config.Build.Suite
	}
	stored := s.B.Record.SuiteMode
	if stored == "" {
		if p := s.parentRecord(); p != nil {
			stored = p.SuiteMode
		}
	}
	if slices.Contains(SuiteModes, stored) {
		return stored
	}
	return "checkpoints"
}

// configuredPattern is build.test_file_pattern, a regular expression for test files of a kind no runner here knows;
// used only with build.commands.test_file.
func (s *Suite) configuredPattern() *regexp.Regexp {
	given := s.B.Config.Build.TestFilePattern
	if strings.TrimSpace(given) == "" {
		return nil
	}
	re, err := regexp.Compile(given)
	if err != nil {
		return nil
	}
	return re
}

func (s *Suite) folder(name string) string {
	if name == "" {
		return s.B.Work()
	}
	return filepath.Join(s.B.Work(), filepath.FromSlash(name))
}

// nearestUp is the nearest folder at or above name's folder (relative to the working copy, "" for its root) that holds
// one of markers; ok false when none does.
func (s *Suite) nearestUp(name string, markers []string) (string, bool) {
	parts := strings.Split(name, "/")
	parts = parts[:len(parts)-1]
	for size := len(parts); size >= 0; size-- {
		folder := strings.Join(parts[:size], "/")
		for _, m := range markers {
			if isFile(filepath.Join(s.folder(folder), m)) {
				return folder, true
			}
		}
	}
	return "", false
}

func within(inner, outer string) bool {
	return outer == "" || inner == outer || strings.HasPrefix(inner, outer+"/")
}

func relativeTo(inner, outer string) string {
	if outer == "" {
		return inner
	}
	return strings.TrimLeft(inner[len(outer):], "/")
}

func (s *Suite) readText(name string) (string, bool) {
	data, err := os.ReadFile(filepath.Join(s.B.Work(), filepath.FromSlash(name)))
	if err != nil {
		return "", false
	}
	return string(data), true
}

// LooksLikeTest reports whether a file is a test file by its path alone: the rules TestKind tries, without opening the
// file or reading the project's settings. For counting a change's size (changesize), where a helper class named like a
// test still belongs with the tests.
func LooksLikeTest(name string) bool {
	return testFileRE.MatchString(name) ||
		(jvmFileRE.MatchString(name) && (jvmNameRE.MatchString(name) || strings.Contains("/"+name, "/src/test/"))) ||
		jsTestRE.MatchString(name) || goTestRE.MatchString(name) || rustTestRE.MatchString(name) || testNameRE.MatchString(name)
}

// TestKind is which runner runs this test file alone: "python","gradle", "maven", "javascript", "go", "rust", "other"
// (it matches build.test_file_pattern), "unknown" (it looks like a test no runner here knows), or "" (not a test file:
// a helper, a fixture, or code). read looks inside a file that exists (a JVM test class, a Playwright test).
// 0.38.1: build.py test_kind.
func (s *Suite) TestKind(name string, read bool) string {
	if testFileRE.MatchString(name) {
		return "python"
	}
	if jvmFileRE.MatchString(name) && (jvmNameRE.MatchString(name) || strings.Contains("/"+name, "/src/test/")) {
		if read {
			if text, ok := s.readText(name); ok && (!jvmMarkRE.MatchString(text) || jvmAbstractRE.MatchString(text)) {
				return "" // a helper or an abstract base class: nothing to run on its own
			}
		}
		if _, ok := s.nearestUp(name, gradleBuild); ok {
			return "gradle"
		}
		if _, ok := s.nearestUp(name, []string{"pom.xml"}); ok {
			return "maven"
		}
		return "unknown"
	}
	if jsTestRE.MatchString(name) {
		if read {
			if text, ok := s.readText(name); ok && jsOtherRunnerRE.MatchString(text) {
				return "unknown"
			}
		}
		return "javascript"
	}
	if goTestRE.MatchString(name) {
		return "go"
	}
	if rustTestRE.MatchString(name) {
		if isFile(filepath.Join(s.folder(crateOf(name)), "Cargo.toml")) {
			return "rust"
		}
		return "unknown"
	}
	if s.configuredTemplate() != "" {
		if p := s.configuredPattern(); p != nil && p.MatchString(name) {
			return "other"
		}
	}
	if testNameRE.MatchString(name) {
		return "unknown"
	}
	return ""
}

// crateOf is the crate folder of a Rust integration test (<crate>/tests/<name>.rs), "" for the root.
func crateOf(name string) string {
	crate := path.Dir(path.Dir(name))
	if crate == "." {
		return ""
	}
	return crate
}

// jvmClass is a JVM test file's fully qualified class name: its package line and its file name.
func (s *Suite) jvmClass(name string) string {
	text, ok := s.readText(name)
	if !ok {
		return ""
	}
	stem := strings.TrimSuffix(path.Base(name), path.Ext(name))
	if m := packageLineRE.FindStringSubmatch(text); m != nil {
		return m[1] + "." + stem
	}
	return stem
}

// packageJSON is the package.json of a folder of the working copy, as far as this package reads it.
type packageJSON struct {
	Dependencies    map[string]any `json:"dependencies"`
	DevDependencies map[string]any `json:"devDependencies"`
	Scripts         map[string]any `json:"scripts"`
	Jest            map[string]any `json:"jest"`
}

func (s *Suite) packageJSON(folder string) packageJSON {
	var p packageJSON
	data, err := os.ReadFile(filepath.Join(s.folder(folder), "package.json"))
	if err != nil {
		return p
	}
	var loose map[string]any
	if json.Unmarshal(data, &loose) != nil {
		return p
	}
	p.Dependencies, _ = loose["dependencies"].(map[string]any)
	p.DevDependencies, _ = loose["devDependencies"].(map[string]any)
	p.Scripts, _ = loose["scripts"].(map[string]any)
	p.Jest, _ = loose["jest"].(map[string]any)
	return p
}

func upFolders(folder string) []string {
	var parts []string
	if folder != "" {
		parts = strings.Split(folder, "/")
	}
	out := make([]string, 0, len(parts)+1)
	for size := len(parts); size >= 0; size-- {
		out = append(out, strings.Join(parts[:size], "/"))
	}
	return out
}

// jsTool is vitest or jest, from the package.json of folder or of a folder above it (a workspace's root); "" for none.
func (s *Suite) jsTool(folder string) string {
	for _, f := range upFolders(folder) {
		p := s.packageJSON(f)
		for _, tool := range []string{"vitest", "jest"} {
			_, dep := p.Dependencies[tool]
			_, dev := p.DevDependencies[tool]
			if dep || dev {
				return tool
			}
		}
	}
	return ""
}

// jsExec is how to run a package's own tool: pnpm exec or yarn when a lockfile shows that manager, else npx.
func (s *Suite) jsExec(folder string) []string {
	for _, f := range upFolders(folder) {
		switch base := s.folder(f); {
		case isFile(filepath.Join(base, "pnpm-lock.yaml")):
			return []string{"pnpm", "exec"}
		case isFile(filepath.Join(base, "yarn.lock")):
			return []string{"yarn"}
		case isFile(filepath.Join(base, "package-lock.json")):
			return []string{"npx"}
		}
	}
	return []string{"npx"}
}

// FocusedCommand is one command of a focused run: the runner, the command, and the folder of the working copy it runs
// in ("" for its root).
type FocusedCommand struct {
	Kind    string `json:"kind"`
	Command string `json:"command"`
	Folder  string `json:"folder"`
}

// RunnerCommands are the commands that run exactly these test files of one runner, each with the folder it runs in;
// or nil and why not. 0.38.1: build.py runner_commands.
func (s *Suite) RunnerCommands(kind string, files []string) ([]FocusedCommand, string) {
	names := sortedSet(files)
	if template := s.configuredTemplate(); template != "" {
		return []FocusedCommand{{kind, strings.ReplaceAll(template, "{files}", Joined(names)), ""}}, ""
	}
	switch kind {
	case "python":
		template := s.testFileCmd()
		if template == "" {
			return nil, "no checked command runs one Python test file on its own"
		}
		return []FocusedCommand{{kind, strings.ReplaceAll(template, "{files}", Joined(names)), ""}}, ""
	case "gradle":
		roots := map[string]map[string][]string{}
		for _, name := range names {
			build, ok := s.nearestUp(name, gradleBuild)
			if !ok {
				return nil, fmt.Sprintf("no build.gradle is above %s", name)
			}
			root := build
			if settings, ok := s.nearestUp(name, gradleSettings); ok && within(build, settings) {
				root = settings
			}
			class := s.jvmClass(name)
			if class == "" {
				return nil, fmt.Sprintf("the class in %s cannot be read", name)
			}
			project := ""
			if rel := relativeTo(build, root); rel != "" {
				project = ":" + strings.ReplaceAll(rel, "/", ":")
			}
			if roots[root] == nil {
				roots[root] = map[string][]string{}
			}
			roots[root][project] = append(roots[root][project], class)
		}
		var out []FocusedCommand
		for _, root := range sortedKeys(roots) {
			parts := []string{"gradle"}
			if isFile(filepath.Join(s.folder(root), "gradlew")) {
				parts[0] = "./gradlew"
			}
			for _, project := range sortedKeys(roots[root]) {
				parts = append(parts, project+":test")
				for _, class := range sortedSet(roots[root][project]) {
					parts = append(parts, "--tests", class)
				}
			}
			out = append(out, FocusedCommand{kind, Joined(parts), root})
		}
		return out, ""
	case "maven":
		roots := map[string]map[string][]string{}
		for _, name := range names {
			module, ok := s.nearestUp(name, []string{"pom.xml"})
			if !ok {
				return nil, fmt.Sprintf("no pom.xml is above %s", name)
			}
			root := module
			ups := upFolders(module)
			for i := len(ups) - 1; i >= 0; i-- { // the topmost folder with a pom.xml
				if isFile(filepath.Join(s.folder(ups[i]), "pom.xml")) {
					root = ups[i]
					break
				}
			}
			rel := relativeTo(module, root)
			if roots[root] == nil {
				roots[root] = map[string][]string{}
			}
			stem := strings.TrimSuffix(path.Base(name), path.Ext(name))
			roots[root][rel] = append(roots[root][rel], stem)
		}
		var out []FocusedCommand
		for _, root := range sortedKeys(roots) {
			parts := []string{"mvn", "-q"}
			if isFile(filepath.Join(s.folder(root), "mvnw")) {
				parts[0] = "./mvnw"
			}
			modules := roots[root]
			if _, whole := modules[""]; !whole {
				parts = append(parts, "-pl", strings.Join(sortedKeys(modules), ","))
			}
			var classes []string
			for _, list := range modules {
				classes = append(classes, list...)
			}
			parts = append(parts, "-Dtest="+strings.Join(sortedSet(classes), ","), "-DfailIfNoTests=false", "-Dsurefire.failIfNoSpecifiedTests=false", "test")
			out = append(out, FocusedCommand{kind, Joined(parts), root})
		}
		return out, ""
	case "javascript":
		packages := map[string][]string{}
		for _, name := range names {
			pkg, ok := s.nearestUp(name, []string{"package.json"})
			if !ok {
				return nil, fmt.Sprintf("no package.json is above %s", name)
			}
			packages[pkg] = append(packages[pkg], relativeTo(name, pkg))
		}
		var out []FocusedCommand
		for _, pkg := range sortedKeys(packages) {
			tool := s.jsTool(pkg)
			if tool == "" {
				where := ""
				if pkg != "" {
					where = pkg + "/"
				}
				return nil, fmt.Sprintf("neither vitest nor jest is a dependency in %spackage.json", where)
			}
			parts := append(s.jsExec(pkg), tool)
			if tool == "vitest" {
				parts = append(parts, "run")
			}
			parts = append(parts, sortedSet(packages[pkg])...)
			out = append(out, FocusedCommand{kind, Joined(parts), pkg})
		}
		return out, ""
	case "go":
		modules := map[string][]string{}
		for _, name := range names {
			module, ok := s.nearestUp(name, []string{"go.mod"})
			if !ok {
				return nil, fmt.Sprintf("no go.mod is above %s", name)
			}
			parent := path.Dir(name)
			if parent == "." {
				parent = ""
			}
			dir := "."
			if folder := relativeTo(parent, module); folder != "" {
				dir = "./" + folder
			}
			modules[module] = append(modules[module], dir)
		}
		var out []FocusedCommand
		for _, module := range sortedKeys(modules) {
			out = append(out, FocusedCommand{kind, Joined(append([]string{"go", "test"}, sortedSet(modules[module])...)), module})
		}
		return out, ""
	case "rust":
		crates := map[string][]string{}
		for _, name := range names {
			crate := crateOf(name)
			crates[crate] = append(crates[crate], strings.TrimSuffix(path.Base(name), path.Ext(name)))
		}
		var out []FocusedCommand
		for _, crate := range sortedKeys(crates) {
			parts := []string{"cargo", "test"}
			for _, stem := range sortedSet(crates[crate]) {
				parts = append(parts, "--test", stem)
			}
			out = append(out, FocusedCommand{kind, Joined(parts), crate})
		}
		return out, ""
	}
	return nil, fmt.Sprintf("no runner here can run %s on its own", strings.Join(names[:min(3, len(names))], ", "))
}

func sortedSet(items []string) []string {
	out := slices.Clone(items)
	slices.Sort(out)
	return slices.Compact(out)
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// focusedAllowed reports whether a focused run may judge a step: only after a passing baseline (a focused run is judged
// against a committed test file that passes in the whole suite), and never for a hardening ticket, whose suite may be
// failing or missing.
func (s *Suite) focusedAllowed() bool { return !s.hardening() && s.baselinePassed() }

// RunnerCheck is one runner's check in build.json's focused: whether running one of its test files alone is trusted.
type RunnerCheck struct {
	Trusted     bool       `json:"trusted"`
	Command     string     `json:"command,omitzero"`
	CheckedWith string     `json:"checked_with,omitzero"`
	Seconds     *float64   `json:"seconds,omitzero"`
	Why         string     `json:"why,omitzero"`
	Rest        store.Rest `json:"-"`
}

// Focused is build.json's focused: each runner's check, by kind.
func Focused(rec *core.Record) map[string]RunnerCheck {
	out := map[string]RunnerCheck{}
	core.Decode(rec.Focused, &out)
	if out == nil {
		out = map[string]RunnerCheck{}
	}
	return out
}

func (s *Suite) setFocused(kind string, check RunnerCheck) {
	all := Focused(s.B.Record)
	all[kind] = check
	s.B.Record.Focused = core.Raw(all)
}

// TestFileCheck is build.json's test_file_check, or false when there is none.
func TestFileCheck(rec *core.Record) (FileCheck, bool) {
	var c FileCheck
	return c, core.Decode(rec.TestFileCheck, &c)
}

// RememberPythonCheck keeps the Python runner's check (test_file_check, made at the start) in build.json's focused,
// beside the other runners.
func (s *Suite) RememberPythonCheck(check FileCheck) RunnerCheck {
	entry := RunnerCheck{Trusted: check.Trusted}
	if entry.Trusted {
		entry.Command, entry.CheckedWith, entry.Seconds = check.Command, check.CheckedWith, check.Seconds
	} else {
		entry.Why = check.Why
		if entry.Why == "" {
			entry.Why = "it was not checked"
		}
	}
	s.setFocused("python", entry)
	return entry
}

// committedTestsOf are the committed test files of one runner this working copy holds, in name order.
func (s *Suite) committedTestsOf(kind string) []string {
	var out []string
	for _, name := range s.committedFiles() {
		if s.TestKind(name, true) == kind {
			out = append(out, name)
		}
	}
	return out
}

// calibrateKind checks once whether one runner's single-file run can be trusted here: a committed test file of that
// runner, which passes in the whole suite, must pass and run tests when run alone. Kept in build.json's focused.
func (s *Suite) calibrateKind(kind string) (RunnerCheck, error) {
	if kind == "python" {
		check, err := s.CalibrateTestFile()
		if err != nil {
			return RunnerCheck{}, err
		}
		s.B.Record.TestFileCheck = core.Raw(check)
		return s.RememberPythonCheck(check), nil
	}
	name := runnerName(kind)
	var entry RunnerCheck
	if kind == "unknown" {
		entry.Why = "no runner here can run such a test file on its own"
	} else {
		entry.Why = fmt.Sprintf("no %s test file is committed yet to check a run of one file against", name)
		if known := s.committedTestsOf(kind); len(known) > 0 {
			commands, why := s.RunnerCommands(kind, known[:1])
			if commands == nil {
				entry.Why = why
			} else {
				tried, err := s.RunFocused(commands, false)
				switch r, refused := refusal.As(err); {
				case refused:
					entry.Why = fmt.Sprintf("the command that runs one %s test file could not run (%s)", name, r.Message)
				case err != nil:
					return RunnerCheck{}, err
				case tried.Passed && !nothingRanRE.MatchString(tried.Output):
					took := tried.Seconds
					entry = RunnerCheck{Trusted: true, Command: tried.Command, CheckedWith: known[0], Seconds: &took}
				default:
					entry.Why = fmt.Sprintf("%s passes in the whole suite but not when run on its own (%s)", known[0], tried.Command)
				}
			}
		}
	}
	if !entry.Trusted {
		entry.Why += "; set " + FocusedSetting
	}
	s.setFocused(kind, entry)
	return entry, nil
}

// RunnerCheck is this build's check of one runner, made now if the ticket has not needed that runner before.
// 0.38.1: build.py runner_check.
func (s *Suite) RunnerCheck(kind string) (RunnerCheck, error) {
	if known, ok := Focused(s.B.Record)[kind]; ok {
		return known, nil
	}
	if kind == "python" {
		if check, ok := TestFileCheck(s.B.Record); ok {
			return s.RememberPythonCheck(check), nil
		}
	}
	return s.calibrateKind(kind)
}

// FocusedPlan is the commands that run only these test files, one per runner (and per folder a runner runs from), or nil
// and why not. strict (red): every file must be a test file. Any file of a runner that cannot be trusted means no
// focused run. 0.38.1: build.py focused_plan.
func (s *Suite) FocusedPlan(files []string, strict bool) ([]FocusedCommand, string, error) {
	if !s.focusedAllowed() {
		return nil, "no passing baseline to check a run of one test file against", nil
	}
	groups := map[string][]string{}
	for _, name := range sortedSet(files) {
		if !isFile(filepath.Join(s.B.Work(), filepath.FromSlash(name))) {
			continue
		}
		switch kind := s.TestKind(name, true); kind {
		case "":
			if strict {
				return nil, name + " is not a test file", nil
			}
		case "unknown":
			return nil, name + " looks like a test file that no runner here can run on its own; set " + FocusedSetting, nil
		default:
			groups[kind] = append(groups[kind], name)
		}
	}
	if len(groups) == 0 {
		return nil, "no test file to run", nil
	}
	var plan []FocusedCommand
	for _, kind := range sortedKeys(groups) {
		check, err := s.RunnerCheck(kind)
		if err != nil {
			return nil, "", err
		}
		if !check.Trusted {
			return nil, fmt.Sprintf("a run of one %s test file cannot be trusted here: %s", runnerName(kind), check.Why), nil
		}
		commands, why := s.RunnerCommands(kind, groups[kind])
		if commands == nil {
			return nil, why, nil
		}
		plan = append(plan, commands...)
	}
	return plan, "", nil
}

// RunFocused runs a focused plan's commands one after another, each in its folder, as one run. account counts it in
// test_time. 0.38.1: build.py run_focused.
func (s *Suite) RunFocused(plan []FocusedCommand, account bool) (*Run, error) {
	limit := s.SuiteLimit()
	var outputs, ran []string
	code, took := 0, 0.0
	for _, item := range plan {
		folder := ""
		if item.Folder != "" {
			folder = s.folder(item.Folder)
		}
		done, err := s.B.RunCommand(item.Command, seconds(limit), folder)
		if err != nil {
			return nil, err
		}
		shown := item.Command
		if item.Folder != "" {
			shown = "(in " + item.Folder + ") " + shown
		}
		ran, outputs = append(ran, shown), append(outputs, done.Output)
		took += done.Seconds
		if done.ExitCode != 0 && code == 0 {
			code = done.ExitCode
		}
		if done.TimedOut() {
			break
		}
	}
	output := strings.Join(outputs, "\n")
	run := &Run{Command: strings.Join(ran, " && "), ExitCode: code, Passed: code == 0, Seconds: core.Round1(took), Output: output,
		OutputTail: core.Excerpt(output, core.ExcerptLimit), LimitSeconds: limit}
	if account {
		s.CountFocused(run.Seconds)
	}
	return run, nil
}

// CountFocused counts one focused run (a test file, or a test, run on its own) in this working copy's test_time.
func (s *Suite) CountFocused(secs float64) {
	if s.B.Record.TestTime == nil {
		s.B.Record.TestTime = &core.TestTime{}
	}
	t := s.B.Record.TestTime
	t.FocusedRuns++
	t.FocusedSeconds = core.Round1(t.FocusedSeconds + secs)
}

// TicketTestFiles are the ticket's tests: every file its test tasks committed so far, and the open task's changed test
// files. 0.38.1: build.py ticket_test_files.
func (s *Suite) TicketTestFiles(files []string) []string {
	all := slices.Clone(s.testFiles())
	for _, name := range files {
		if s.TestKind(name, true) != "" {
			all = append(all, name)
		}
	}
	if all == nil {
		return []string{}
	}
	return sortedSet(all)
}

// isLaneLastStep reports whether task is the last task of a lane not done yet.
func (s *Suite) isLaneLastStep(task *core.Task) bool {
	if s.B.Kind != core.LaneBuild {
		return false
	}
	var pending []string
	for _, t := range s.B.Record.Tasks {
		if !t.Done() {
			pending = append(pending, t.ID)
		}
	}
	return len(pending) == 1 && pending[0] == task.ID
}

// WholeSuiteDue is why a green or done step runs the whole suite now, or "" when the ticket's tests judge it.
// 0.38.1: build.py whole_suite_due.
func (s *Suite) WholeSuiteDue(task *core.Task) string {
	if s.SuiteMode() == "every-task" {
		return "build.suite is every-task"
	}
	if s.isLaneLastStep(task) {
		return "the last step of the lane"
	}
	w := s.B.Record.WholeSuite
	if w == nil || w.LastSeconds == nil {
		return "no whole run has finished in this build yet"
	}
	last := *w.LastSeconds
	if w.LastPassed != nil && !*w.LastPassed {
		return "the last whole run failed"
	}
	if afterMain(w) {
		return "main was brought into the branch since the last whole run"
	}
	if last < AlwaysWholeSeconds {
		return fmt.Sprintf("one whole run takes under %d seconds", int(AlwaysWholeSeconds))
	}
	from := w.LastAt
	if from == "" {
		from = s.startedAt()
	}
	since, ok := SecondsBetween(from, s.B.Stamp())
	if !ok {
		return "a checkpoint"
	}
	if since >= CheckpointShare*last {
		return fmt.Sprintf("a checkpoint: %s since the last whole run, which took %s", DurationWords(since), DurationWords(last))
	}
	return ""
}

// afterMain reports whether whole_suite.after_main is set (a merge commit, or true).
func afterMain(w *core.WholeSuite) bool {
	raw := w.AfterMain
	return len(raw) > 0 && string(raw) != "null" && string(raw) != "false" && string(raw) != `""`
}

// focusedOnlySince are the tasks that ran only the ticket's tests since the last whole run of this working copy.
func (s *Suite) focusedOnlySince() []string {
	since := ""
	if w := s.B.Record.WholeSuite; w != nil {
		since = w.LastAt
	}
	var out []string
	for _, t := range s.B.Record.Tasks {
		if t.Done() && t.TestRun != nil && t.TestRun.Scope == ScopeTicket && t.At >= since {
			out = append(out, t.ID)
		}
	}
	return out
}

// JudgeStep is the run a green or done step is judged by: the ticket's tests, or the whole suite when it is due or
// nothing else can be trusted. A run the time limit stopped refuses under suite-time-limit, never as a failing test.
// The run's Scope says which. 0.38.1: build.py judge_step.
func (s *Suite) JudgeStep(step string, task *core.Task, files []string) (*Run, error) {
	why := s.WholeSuiteDue(task)
	var plan []FocusedCommand
	if why == "" {
		var notFocused string
		var err error
		if plan, notFocused, err = s.FocusedPlan(s.TicketTestFiles(files), false); err != nil {
			return nil, err
		}
		if plan == nil {
			why = "no focused run can be trusted: " + notFocused
		}
	}
	if plan != nil {
		run, err := s.RunFocused(plan, true)
		if err != nil {
			return nil, err
		}
		run.Scope = ScopeTicket
		if run.TimedOut() {
			return nil, refusal.New(LimitCode, task.ID+": "+s.LimitWords(run, "run this step again", "the run of the ticket's tests"))
		}
		return run, nil
	}
	earlier := s.focusedOnlySince()
	light := s.CheckpointLight(task, files)
	run, err := s.RunSuiteToPass(step, task, light)
	if err != nil {
		return nil, err
	}
	run.Scope, run.WhyWhole = ScopeWhole, why
	s.NoteCheckpoint(run, light, step, task)
	if run.TimedOut() {
		return nil, refusal.New(LimitCode, task.ID+": "+s.LimitWords(run, "run this step again", ""))
	}
	if !run.Passed && len(earlier) > 0 {
		run.SinceWords = fmt.Sprintf(" Since the last whole run, %s ran only the ticket's tests, so a change there may be what broke a test "+
			"outside them: look there first.", strings.Join(earlier, ", "))
	}
	if !run.Passed && run.HeavyWords != "" {
		run.SinceWords += run.HeavyWords
	}
	return run, nil
}

// JudgedWords is whole when the step's run was the whole suite, ticket otherwise. 0.38.1: build.py judged_words.
func JudgedWords(run *Run, whole, ticket string) string {
	if run != nil && run.Scope == ScopeWhole {
		return whole
	}
	return ticket
}
