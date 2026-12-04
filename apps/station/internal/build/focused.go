package build

// build.py's "focused runs and checkpoints (0.36.0)", first half: the settings, which runner runs a test file, and the
// commands that run some test files alone (suite_mode to runner_commands). The runs themselves are in focused_runs.go.

import (
	"regexp"
	"sort"
	"strings"

	"mach/station/internal/pyjson"
)

const (
	ScopeNew, ScopeTicket, ScopeWhole = "new tests only", "the ticket's tests", "whole suite"
	CheckpointShare                   = 10
	AlwaysWholeSeconds                = 5.0
	StrugglingTries                   = 3
	AssumedTaskSeconds                = 300 // for the start's estimate only: the builder's own work on one task, between its test runs
	FocusedSetting                    = "build.commands.test_file in .factory/config.json (a command with {files} that runs only the test files named)"
)

var (
	SuiteModes      = []string{"checkpoints", "every-task"}
	RunnerNames     = map[string]string{"python": "Python", "gradle": "Gradle", "maven": "Maven", "javascript": "JavaScript or TypeScript", "go": "Go", "rust": "Rust", "other": "build.test_file_pattern"}
	GradleBuild     = []string{"build.gradle", "build.gradle.kts"}
	GradleSettings  = []string{"settings.gradle", "settings.gradle.kts"}
	JvmFileRe       = regexp.MustCompile(`\.(?:java|kt|groovy)\n?\z`)
	JvmNameRe       = regexp.MustCompile(`(?:Tests?\.(?:java|kt|groovy)|IT\.(?:java|kt)|Spec\.groovy)\n?\z`)
	notWordOrEnd    = `(?:[^` + pyjson.WordClass + `]|\z)` // Python's \b after a word character, when only whether it matches is asked
	startOrNotWord  = `(?:\A|[^` + pyjson.WordClass + `])` // Python's \b before a word character, likewise
	JvmMarkRe       = regexp.MustCompile(`@(?:Test|ParameterizedTest|RepeatedTest|TestFactory|TestTemplate)` + notWordOrEnd + `|` + startOrNotWord + `extends` + S + `+(?:Specification|TestCase)` + notWordOrEnd + `|:` + S + `*(?:StringSpec|FunSpec|DescribeSpec|BehaviorSpec|ShouldSpec|FreeSpec|WordSpec|FeatureSpec|ExpectSpec|AnnotationSpec)` + S + `*\(`)
	JvmAbstractRe   = regexp.MustCompile(startOrNotWord + `abstract` + S + `+class` + notWordOrEnd)
	JsTestRe        = regexp.MustCompile(`(?:\A|/)(?:[^/]+\.(?:test|spec)\.[cm]?[jt]sx?|__tests__/(?:[^/]+/)*[^/]+\.[cm]?[jt]sx?)\n?\z`)
	JsOtherRunnerRe = regexp.MustCompile(`['"](?:@playwright/test|cypress)['"]`)
	GoTestRe        = regexp.MustCompile(`(?:\A|/)[^/]+_test\.go\n?\z`)
	RustTestRe      = regexp.MustCompile(`(?:\A|/)tests/[^/]+\.rs\n?\z`)
	// TestNameRe is TEST_NAME_RE: a file that looks like a test by its name, in a language no runner here can run alone.
	TestNameRe = regexp.MustCompile(`(?:\A|/)(?:test_[^/]*|[^/]*(?:_test|_spec|\.test|\.spec|Test|Tests|Spec|IT))` +
		`\.(?:py|rb|js|jsx|ts|tsx|mjs|cjs|java|kt|kts|groovy|scala|go|rs|swift|cs|php|exs?|dart|cpp|cc|c|m)\n?\z`)
	// NothingRanRe is NOTHING_RAN_RE (IGNORECASE: each i is Python's ciI; each \b the character beside it).
	NothingRanRe = regexp.MustCompile(`(?i)` + noTestsPattern + `|` + startOrNotWord + `no test f` + ciI + `les` + notWordOrEnd +
		`|no tests to run|No tests found|No test f` + ciI + `les found|` + startOrNotWord + `runn` + ciI + `ng 0 tests` + notWordOrEnd)
	jvmPackageRe = regexp.MustCompile(`(?m)^` + S + `*package` + S + `+([` + pyjson.WordClass + `.]+)`)
)

// SuiteMode is suite_mode(cell): build.suite in .factory/config.json, else what the start recorded, else "checkpoints".
func SuiteMode(cell *Cell) string {
	given := cell.Section("build").Get("suite")
	for _, mode := range SuiteModes {
		if pyjson.Equal(given, mode) {
			return mode
		}
	}
	stored := needRecorded(cell, "suite_mode")
	for _, mode := range SuiteModes {
		if pyjson.Equal(stored, mode) {
			return mode
		}
	}
	return "checkpoints"
}

// ConfiguredTemplate is configured_template(cell): build.commands.test_file (or audit.commands.test_file) when it holds
// {files}; "" for None.
func ConfiguredTemplate(cell *Cell) string {
	for _, section := range []string{"build", "audit"} {
		commands := pyjson.Dict(cell.Section(section).Get("commands"))
		if commands == nil {
			continue
		}
		if given, ok := commands.Get("test_file").(string); ok && strings.Contains(given, "{files}") {
			return pyjson.Strip(given)
		}
	}
	return ""
}

// ConfiguredPattern is configured_pattern(cell): build.test_file_pattern compiled, or nil (None). The pattern is the
// project's own Python regular expression; it is compiled as Go's after \d, \w, \s and their capitals are made Python's,
// so one Go cannot compile (a look-around, a backreference) is read as one that cannot be compiled.
func ConfiguredPattern(cell *Cell) *regexp.Regexp {
	given, ok := cell.Section("build").Get("test_file_pattern").(string)
	if !ok || pyjson.Strip(given) == "" {
		return nil
	}
	compiled, err := regexp.Compile(pythonClasses(given))
	if err != nil {
		return nil
	}
	return compiled
}

// pythonClasses rewrites \d, \w, \s, \D, \W, \S and a final `$` of a Python pattern as Python reads them.
func pythonClasses(pattern string) string {
	var b strings.Builder
	runes := []rune(pattern)
	inClass := false
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		if r == '\\' && i+1 < len(runes) {
			next := runes[i+1]
			i++
			switch next {
			case 'd':
				if inClass {
					b.WriteString(pyjson.DigitClass)
				} else {
					b.WriteString(`[` + pyjson.DigitClass + `]`)
				}
			case 'w':
				if inClass {
					b.WriteString(pyjson.WordClass)
				} else {
					b.WriteString(`[` + pyjson.WordClass + `]`)
				}
			case 's':
				if inClass {
					b.WriteString(pyjson.SpaceClass)
				} else {
					b.WriteString(`[` + pyjson.SpaceClass + `]`)
				}
			case 'D':
				b.WriteString(`[^` + pyjson.DigitClass + `]`)
			case 'W':
				b.WriteString(`[^` + pyjson.WordClass + `]`)
			case 'S':
				b.WriteString(`[^` + pyjson.SpaceClass + `]`)
			default:
				b.WriteRune('\\')
				b.WriteRune(next)
			}
			continue
		}
		if r == '[' && !inClass {
			inClass = true
		} else if r == ']' && inClass {
			inClass = false
		}
		b.WriteRune(r)
	}
	return b.String()
}

// FolderOf is folder_of(cell, folder).
func FolderOf(cell *Cell, folder string) string {
	if folder == "" {
		return cell.Work()
	}
	return pyjson.Join(cell.Work(), folder)
}

// NearestUp is nearest_up(cell, name, markers): the nearest folder at or above name's folder (relative to the checkout, ""
// for its root) that holds one of markers; ok false for None.
func NearestUp(cell *Cell, name string, markers []string) (string, bool) {
	parts := pathPartsOf(name)
	if len(parts) > 0 {
		parts = parts[:len(parts)-1]
	}
	for size := len(parts); size >= 0; size-- {
		folder := strings.Join(parts[:size], "/")
		for _, marker := range markers {
			if pyjson.IsFile(pyjson.Join(FolderOf(cell, folder), marker)) {
				return folder, true
			}
		}
	}
	return "", false
}

// Within is within(inner, outer); RelativeToFolder is relative_to(inner, outer) (the core has RelativeTo, another function).
func Within(inner, outer string) bool {
	return outer == "" || inner == outer || strings.HasPrefix(inner, outer+"/")
}

func RelativeToFolder(inner, outer string) string {
	if outer == "" {
		return inner
	}
	return strings.TrimLeft(inner[min(len(outer), len(inner)):], "/")
}

// ReadText is read_text(cell, name): the checkout file's text (errors="replace"); ok false for None.
func ReadText(cell *Cell, name string) (string, bool) {
	text, err := readTextReplace(pyjson.Join(cell.Work(), name))
	if err != nil {
		return "", false
	}
	return text, true
}

// TestKind is test_kind(cell, name, read): which runner runs this test file alone: "python", "gradle", "maven",
// "javascript", "go", "rust", "other", "unknown", or "" (None: not a test file).
func TestKind(cell *Cell, name string, read bool) string {
	if TestFileRe.MatchString(name) {
		return "python"
	}
	if JvmFileRe.MatchString(name) && (JvmNameRe.MatchString(name) || strings.Contains("/"+name, "/src/test/")) {
		if read {
			if text, ok := ReadText(cell, name); ok && (!JvmMarkRe.MatchString(text) || JvmAbstractRe.MatchString(text)) {
				return "" // a helper or an abstract base class: nothing to run on its own
			}
		}
		if _, ok := NearestUp(cell, name, GradleBuild); ok {
			return "gradle"
		}
		if _, ok := NearestUp(cell, name, []string{"pom.xml"}); ok {
			return "maven"
		}
		return "unknown"
	}
	if JsTestRe.MatchString(name) {
		if read {
			if text, ok := ReadText(cell, name); ok && JsOtherRunnerRe.MatchString(text) {
				return "unknown"
			}
		}
		return "javascript"
	}
	if GoTestRe.MatchString(name) {
		return "go"
	}
	if RustTestRe.MatchString(name) {
		crate := pathParent(pathParent(name))
		if crate == "." {
			crate = ""
		}
		if pyjson.IsFile(pyjson.Join(FolderOf(cell, crate), "Cargo.toml")) {
			return "rust"
		}
		return "unknown"
	}
	if ConfiguredTemplate(cell) != "" {
		if pattern := ConfiguredPattern(cell); pattern != nil && pattern.MatchString(name) {
			return "other"
		}
	}
	if TestNameRe.MatchString(name) {
		return "unknown"
	}
	return ""
}

// JvmClass is jvm_class(cell, name): a JVM test file's fully qualified class name; ok false for None.
func JvmClass(cell *Cell, name string) (string, bool) {
	text, ok := ReadText(cell, name)
	if !ok {
		return "", false
	}
	stem := pathStem(name)
	if m := jvmPackageRe.FindStringSubmatch(text); m != nil {
		return m[1] + "." + stem, true
	}
	return stem, true
}

// PackageJSON is package_json(cell, folder): the folder's package.json when it is an object, else an empty one.
func PackageJSON(cell *Cell, folder string) *pyjson.Map {
	if data := pyjson.Dict(LoadJSON(pyjson.Join(FolderOf(cell, folder), "package.json"), pyjson.NewMap())); data != nil {
		return data
	}
	return pyjson.NewMap()
}

// JsTool is js_tool(cell, folder): vitest or jest, from the package.json of folder or of a folder above it; "" for None.
func JsTool(cell *Cell, folder string) string {
	var parts []string
	if folder != "" {
		parts = strings.Split(folder, "/")
	}
	for size := len(parts); size >= 0; size-- {
		data := PackageJSON(cell, strings.Join(parts[:size], "/"))
		deps := map[string]bool{}
		for _, k := range []string{"dependencies", "devDependencies"} {
			if m := pyjson.Dict(data.Get(k)); m != nil {
				for _, name := range m.Keys() {
					deps[name] = true
				}
			}
		}
		for _, tool := range []string{"vitest", "jest"} {
			if deps[tool] {
				return tool
			}
		}
	}
	return ""
}

// JsExec is js_exec(cell, folder): how to run a package's own tool.
func JsExec(cell *Cell, folder string) []string {
	var parts []string
	if folder != "" {
		parts = strings.Split(folder, "/")
	}
	for size := len(parts); size >= 0; size-- {
		base := FolderOf(cell, strings.Join(parts[:size], "/"))
		switch {
		case pyjson.IsFile(pyjson.Join(base, "pnpm-lock.yaml")):
			return []string{"pnpm", "exec"}
		case pyjson.IsFile(pyjson.Join(base, "yarn.lock")):
			return []string{"yarn"}
		case pyjson.IsFile(pyjson.Join(base, "package-lock.json")):
			return []string{"npx"}
		}
	}
	return []string{"npx"}
}

// Joined is joined(parts): each part shell-quoted, joined by spaces.
func Joined(parts []string) string {
	quoted := make([]string, len(parts))
	for i, part := range parts {
		quoted[i] = pyjson.ShlexQuote(part)
	}
	return strings.Join(quoted, " ")
}

func runnerCommand(kind, command, folder string) *pyjson.Map {
	return pyjson.M("kind", kind, "command", command, "folder", folder)
}

// sortedKeys is sorted(d) for a Go map of names.
func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// RunnerCommands is runner_commands(cell, kind, files): the commands that run exactly these test files of one runner,
// each with the folder it runs in; or nil (None) and why.
func RunnerCommands(cell *Cell, kind string, files []string) ([]*pyjson.Map, string) {
	names := sortedUnique(files)
	if template := ConfiguredTemplate(cell); template != "" {
		return []*pyjson.Map{runnerCommand(kind, strings.ReplaceAll(template, "{files}", Joined(names)), "")}, ""
	}
	switch kind {
	case "python":
		python, ok := needRecorded(cell, "test_file_cmd").(string)
		if !ok {
			return nil, "no checked command runs one Python test file on its own"
		}
		return []*pyjson.Map{runnerCommand(kind, strings.ReplaceAll(python, "{files}", Joined(names)), "")}, ""
	case "gradle":
		roots := map[string]map[string][]string{}
		for _, name := range names {
			buildDir, ok := NearestUp(cell, name, GradleBuild)
			settings, hasSettings := NearestUp(cell, name, GradleSettings)
			if !ok {
				return nil, "no build.gradle is above " + name
			}
			root := buildDir
			if hasSettings && Within(buildDir, settings) {
				root = settings
			}
			found, ok := JvmClass(cell, name)
			if !ok || found == "" {
				return nil, "the class in " + name + " cannot be read"
			}
			project := RelativeToFolder(buildDir, root)
			projectKey := ""
			if project != "" {
				projectKey = ":" + strings.ReplaceAll(project, "/", ":")
			}
			if roots[root] == nil {
				roots[root] = map[string][]string{}
			}
			roots[root][projectKey] = append(roots[root][projectKey], found)
		}
		commands := []*pyjson.Map{}
		for _, root := range sortedKeys(roots) {
			parts := []string{"gradle"}
			if pyjson.IsFile(pyjson.Join(FolderOf(cell, root), "gradlew")) {
				parts = []string{"./gradlew"}
			}
			projects := roots[root]
			for _, project := range sortedKeys(projects) {
				parts = append(parts, project+":test")
				for _, found := range sortedUnique(projects[project]) {
					parts = append(parts, "--tests", found)
				}
			}
			commands = append(commands, runnerCommand(kind, Joined(parts), root))
		}
		return commands, ""
	case "maven":
		roots := map[string]map[string][]string{}
		for _, name := range names {
			module, ok := NearestUp(cell, name, []string{"pom.xml"})
			if !ok {
				return nil, "no pom.xml is above " + name
			}
			var partsUp []string
			if module != "" {
				partsUp = strings.Split(module, "/")
			}
			root := module
			for size := 0; size <= len(partsUp); size++ {
				if pyjson.IsFile(pyjson.Join(FolderOf(cell, strings.Join(partsUp[:size], "/")), "pom.xml")) {
					root = strings.Join(partsUp[:size], "/")
					break
				}
			}
			if roots[root] == nil {
				roots[root] = map[string][]string{}
			}
			rel := RelativeToFolder(module, root)
			roots[root][rel] = append(roots[root][rel], pathStem(name))
		}
		commands := []*pyjson.Map{}
		for _, root := range sortedKeys(roots) {
			modules := roots[root]
			parts := []string{"mvn", "-q"}
			if pyjson.IsFile(pyjson.Join(FolderOf(cell, root), "mvnw")) {
				parts = []string{"./mvnw", "-q"}
			}
			if _, ok := modules[""]; !ok {
				parts = append(parts, "-pl", strings.Join(sortedKeys(modules), ","))
			}
			var classes []string
			for _, list := range modules {
				classes = append(classes, list...)
			}
			parts = append(parts, "-Dtest="+strings.Join(sortedUnique(classes), ","), "-DfailIfNoTests=false", "-Dsurefire.failIfNoSpecifiedTests=false", "test")
			commands = append(commands, runnerCommand(kind, Joined(parts), root))
		}
		return commands, ""
	case "javascript":
		packages := map[string][]string{}
		for _, name := range names {
			pkg, ok := NearestUp(cell, name, []string{"package.json"})
			if !ok {
				return nil, "no package.json is above " + name
			}
			packages[pkg] = append(packages[pkg], RelativeToFolder(name, pkg))
		}
		commands := []*pyjson.Map{}
		for _, pkg := range sortedKeys(packages) {
			tool := JsTool(cell, pkg)
			if tool == "" {
				where := ""
				if pkg != "" {
					where = pkg + "/"
				}
				return nil, "neither vitest nor jest is a dependency in " + where + "package.json"
			}
			parts := append(JsExec(cell, pkg), tool)
			if tool == "vitest" {
				parts = append(parts, "run")
			}
			parts = append(parts, sortStrings(packages[pkg])...)
			commands = append(commands, runnerCommand(kind, Joined(parts), pkg))
		}
		return commands, ""
	case "go":
		modules := map[string]map[string]bool{}
		for _, name := range names {
			module, ok := NearestUp(cell, name, []string{"go.mod"})
			if !ok {
				return nil, "no go.mod is above " + name
			}
			parent := pathParent(name)
			if parent == "." {
				parent = ""
			}
			folder := RelativeToFolder(parent, module)
			if modules[module] == nil {
				modules[module] = map[string]bool{}
			}
			if folder != "" {
				modules[module]["./"+folder] = true
			} else {
				modules[module]["."] = true
			}
		}
		commands := []*pyjson.Map{}
		for _, module := range sortedKeys(modules) {
			commands = append(commands, runnerCommand(kind, Joined(append([]string{"go", "test"}, sortedKeys(modules[module])...)), module))
		}
		return commands, ""
	case "rust":
		crates := map[string][]string{}
		for _, name := range names {
			crate := pathParent(pathParent(name))
			if crate == "." {
				crate = ""
			}
			crates[crate] = append(crates[crate], pathStem(name))
		}
		commands := []*pyjson.Map{}
		for _, crate := range sortedKeys(crates) {
			parts := []string{"cargo", "test"}
			for _, stem := range sortedUnique(crates[crate]) {
				parts = append(parts, "--test", stem)
			}
			commands = append(commands, runnerCommand(kind, Joined(parts), crate))
		}
		return commands, ""
	}
	return nil, "no runner here can run " + strings.Join(names[:min(3, len(names))], ", ") + " on its own"
}
