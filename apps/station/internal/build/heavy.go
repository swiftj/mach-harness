package build

// build.py's "the heavy tier and each test file's time (0.50.0)", first half: build.heavy_tests read, a checkpoint's plan
// for the heavy tier, which runner the test command runs and how it leaves files out (heavy_entries to fold_lane_heavy).
// What the runs record of each file's time is in slowest.go.

import (
	"regexp"
	"strconv"
	"strings"

	"mach/station/internal/pyjson"
)

const (
	HeavySetting      = "build.heavy_tests"
	CheckpointSetting = "build.commands.test_checkpoint"
	SlowestKept       = 10
	SuiteReport       = "suite-report" // the runner's report of the last whole run, in the ticket's own folder
)

var (
	JsConfigs            = []string{"vitest.config", "vite.config", "vitest.workspace", "jest.config"}
	JsConfigEndings      = []string{".js", ".mjs", ".cjs", ".ts", ".mts", ".cts", ".json"}
	PytestConfigs        = []string{"pytest.ini", "pyproject.toml", "setup.cfg", "tox.ini"}
	RunnerCannotLeaveOut = map[string]string{"gradle": "Gradle", "maven": "Maven", "go": "go test", "cargo": "cargo test"}
	ShellOperatorRe      = regexp.MustCompile("[;&|<>`$()]")
	jsRegexSpecialChars  = ".^$*+?()[]{}|\\"
)

// HeavyEntry is one usable entry of build.heavy_tests: {"name", "tests", "guards"}.
type HeavyEntry = *pyjson.Map

// HeavyEntries is heavy_entries(cell): build.heavy_tests read: its usable entries and one sentence ("" for None) when
// some of it could not be read.
func HeavyEntries(cell *Cell) ([]*pyjson.Map, string) {
	given := cell.Section("build").Get("heavy_tests")
	if given == nil || pyjson.Equal(given, []any{}) {
		return nil, ""
	}
	list, ok := given.([]any)
	if !ok {
		return nil, HeavySetting + " in .factory/config.json is not a list, so no test is left out of a checkpoint run: write it as a list " +
			`of test file globs, or of {"tests": [<globs>], "guards": [<globs>]}.`
	}
	var entries []*pyjson.Map
	bad := 0
	globsOK := func(v any, nonEmpty bool) ([]string, bool) {
		items, ok := v.([]any)
		if !ok || (nonEmpty && len(items) == 0) {
			return nil, false
		}
		out := []string{}
		for _, item := range items {
			s, ok := item.(string)
			if !ok || pyjson.Strip(s) == "" {
				return nil, false
			}
			out = append(out, pyjson.Strip(s))
		}
		return out, true
	}
	for _, item := range list {
		var tests, guards any
		switch x := item.(type) {
		case string:
			tests, guards = []any{x}, []any{}
		case *pyjson.Map:
			tests, guards = x.Get("tests"), x.GetOr("guards", []any{})
		}
		testGlobs, okTests := globsOK(tests, true)
		guardGlobs, okGuards := globsOK(guards, false)
		if !okTests || !okGuards {
			bad++
			continue
		}
		entries = append(entries, pyjson.M("name", strings.Join(testGlobs, ", "), "tests", anyStrings(testGlobs), "guards", anyStrings(guardGlobs)))
	}
	if bad == 0 {
		return entries, ""
	}
	entry, leaves := "ies", "they leave"
	if len(list) == 1 {
		entry = "y"
	}
	if bad == 1 {
		leaves = "it leaves"
	}
	return entries, strconv.Itoa(bad) + " of the " + strconv.Itoa(len(list)) + " entr" + entry + " in " + HeavySetting + " could not be read, so " +
		leaves + ` nothing out: each is a test file glob, or {"tests": [<globs>], "guards": [<globs>]}; correct it in .factory/config.json.`
}

// HeavyRecord is heavy_record(cell): whole_suite.heavy, made when there is none.
func HeavyRecord(cell *Cell) *pyjson.Map {
	whole := WholeSuiteRecord(cell)
	record := pyjson.Dict(whole.Get("heavy"))
	if record == nil {
		record = pyjson.NewMap()
		whole.Set("heavy", record)
	}
	return record
}

// TrackedFiles is tracked_files(cell): every file this checkout holds that Git does not ignore, in name order.
func TrackedFiles(cell *Cell) []string {
	var names []string
	for _, name := range strings.Split(Git(cell.Work(), "ls-files", "--cached", "--others", "--exclude-standard").Stdout, "\n") {
		if name != "" && pyjson.IsFile(pyjson.Join(cell.Work(), name)) {
			names = append(names, name)
		}
	}
	return sortedUnique(names)
}

func entryGlobs(entry *pyjson.Map, keys ...string) []string {
	var out []string
	for _, k := range keys {
		out = append(out, stringsOf(key(entry, k))...)
	}
	return out
}

// HeavyFiles is heavy_files(cell, entries, listed): each entry's test files in this checkout, by entry name (in the
// entries' order). listed nil is None: the checkout's tracked files.
func HeavyFiles(cell *Cell, entries []*pyjson.Map, listed []string) *pyjson.Map {
	if listed == nil {
		listed = TrackedFiles(cell)
	}
	out := pyjson.NewMap()
	for _, entry := range entries {
		var names []any
		globs := entryGlobs(entry, "tests")
		for _, name := range listed {
			if MatchesAny(name, globs) {
				names = append(names, name)
			}
		}
		if names == nil {
			names = []any{}
		}
		out.Set(pyjson.PyStr(key(entry, "name")), names)
	}
	return out
}

// heavyFileSet is {name for names in heavy_files(...).values() for name in names}.
func heavyFileSet(files *pyjson.Map) map[string]bool {
	out := map[string]bool{}
	for _, k := range files.Keys() {
		for _, name := range files.Get(k).([]any) {
			out[name.(string)] = true
		}
	}
	return out
}

// TouchedSincePassing is touched_since_passing(cell, task, files): the files the work since the last passing checkpoint
// touched.
func TouchedSincePassing(cell *Cell, task *pyjson.Map, files []string) []string {
	settled := map[string]bool{}
	for _, id := range stringsOf(orNil(HeavyRecord(cell).Get("settled"))) {
		settled[id] = true
	}
	found := append([]string{}, files...)
	found = append(found, stringsOf(orNil(task.Get("files")))...)
	for _, raw := range pyList(cell.State.Get("tasks")) {
		item := OrEmpty(raw)
		id, isStr := item.Get("id").(string)
		if pyjson.Equal(item.Get("status"), "done") && !(isStr && settled[id]) {
			found = append(found, stringsOf(orNil(item.Get("files")))...)
			found = append(found, stringsOf(orNil(item.Get("files_changed")))...)
		}
	}
	return sortedUnique(found)
}

// CheckpointLight is checkpoint_light(cell, task, files): a checkpoint's plan for the heavy tier, or nil (None) when
// build.heavy_tests is not set: {"command", "left_out", "included", "files", "words"}.
func CheckpointLight(cell *Cell, task *pyjson.Map, files []string) *pyjson.Map {
	entries, problem := HeavyEntries(cell)
	if len(entries) == 0 && problem == "" {
		return nil
	}
	record := HeavyRecord(cell)
	words := ""
	if problem != "" {
		record.Set("problem", problem)
		if !pyjson.Truthy(record.Get("problem_said")) {
			record.Set("problem_said", true)
			words = " " + problem
		}
	}
	if len(entries) == 0 {
		return pyjson.M("command", nil, "left_out", []any{}, "included", []any{}, "files", []any{}, "words", words)
	}
	touched := TouchedSincePassing(cell, task, files)
	var owed, rest []*pyjson.Map
	for _, entry := range entries {
		globs := entryGlobs(entry, "tests", "guards")
		hit := false
		for _, name := range touched {
			if MatchesAny(name, globs) {
				hit = true
				break
			}
		}
		if hit {
			owed = append(owed, entry)
		}
	}
	for _, entry := range entries {
		in := false
		for _, other := range owed {
			if pyjson.Equal(entry, other) {
				in = true
				break
			}
		}
		if !in {
			rest = append(rest, entry)
		}
	}
	names := func(list []*pyjson.Map) []any {
		out := []any{}
		for _, entry := range list {
			out = append(out, key(entry, "name"))
		}
		return out
	}
	plan := pyjson.M("command", nil, "left_out", []any{}, "included", names(owed), "files", []any{}, "words", words)
	if len(rest) == 0 {
		return plan
	}
	listed := TrackedFiles(cell)
	keep := heavyFileSet(HeavyFiles(cell, owed, listed))
	var leaveOut []string
	for name := range heavyFileSet(HeavyFiles(cell, rest, listed)) {
		if !keep[name] {
			leaveOut = append(leaveOut, name)
		}
	}
	leaveOut = sortedUnique(leaveOut)
	if len(leaveOut) == 0 {
		return plan
	}
	given := CheckpointSettingOf(cell)
	if given != "" && len(owed) > 0 {
		return plan // the project's lighter command cannot run only some of the heavy tests: a task touched what one guards
	}
	command, why := given, ""
	hasCommand := given != ""
	if !hasCommand {
		command, hasCommand, why = CheckpointCommand(cell, leaveOut)
	}
	if !hasCommand {
		if !pyjson.Truthy(record.Get("not_left_out")) {
			record.Set("not_left_out", "the heavy tests were not left out of checkpoint runs, because "+why+"; to leave them out, set "+
				CheckpointSetting+" in .factory/config.json to a command that runs the suite without them")
		}
		plan.Set("included", names(entries))
		return plan
	}
	plan.Set("command", command)
	plan.Set("left_out", names(rest))
	plan.Set("files", anyStrings(leaveOut))
	return plan
}

// CheckpointSettingOf is checkpoint_setting(cell): build.commands.test_checkpoint, stripped; "" for None.
func CheckpointSettingOf(cell *Cell) string {
	commands := pyjson.Dict(cell.Section("build").Get("commands"))
	if commands == nil {
		return ""
	}
	if given, ok := commands.Get("test_checkpoint").(string); ok && pyjson.Strip(given) != "" {
		return pyjson.Strip(given)
	}
	return ""
}

// SuiteRunnerInfo is what suite_runner returns: {"runner": .., "via": .., "args": ..}. Runner "" is None; HasArgs says
// whether "args" is there (python -m pytest or unittest).
type SuiteRunnerInfo struct {
	Runner  string
	Via     string
	Args    []string
	HasArgs bool
}

func isVitestOrJest(name string) bool { return name == "vitest" || name == "jest" }

// SuiteRunner is suite_runner(cell, command): which runner the whole-suite command runs, read from the command alone (and,
// for `npm test` and the like, the package.json script it names). command is the state's test_cmd (any JSON value).
func SuiteRunner(cell *Cell, command any) SuiteRunnerInfo {
	var argv []string
	if s, ok := command.(string); ok {
		var err error
		if argv, err = pyjson.ShlexSplit(s); err != nil {
			return SuiteRunnerInfo{}
		}
	}
	for len(argv) > 0 && envAssignRe.MatchString(argv[0]) {
		argv = argv[1:]
	}
	if len(argv) == 0 {
		return SuiteRunnerInfo{}
	}
	program, rest := pathName(argv[0]), argv[1:]
	if pythonNameRe.MatchString(program) && len(rest) > 1 && rest[0] == "-m" && (rest[1] == "pytest" || rest[1] == "unittest") {
		return SuiteRunnerInfo{Runner: rest[1], Args: append([]string{}, rest[2:]...), HasArgs: true}
	}
	if program == "pytest" || program == "py.test" {
		return SuiteRunnerInfo{Runner: "pytest"}
	}
	if isVitestOrJest(program) {
		return SuiteRunnerInfo{Runner: program}
	}
	if program == "npx" || program == "bunx" || program == "pnpm" || program == "yarn" {
		for index, part := range rest[:min(3, len(rest))] {
			if !isVitestOrJest(pathName(part)) {
				continue
			}
			all := true
			for _, word := range rest[:index] {
				if !strings.HasPrefix(word, "-") && word != "exec" {
					all = false
					break
				}
			}
			if all {
				return SuiteRunnerInfo{Runner: pathName(part)}
			}
		}
	}
	if (program == "npm" || program == "pnpm" || program == "yarn") &&
		((len(rest) >= 1 && (rest[0] == "test" || rest[0] == "t")) || (len(rest) >= 2 && rest[0] == "run" && rest[1] == "test")) {
		var script any
		if scripts := pyjson.Dict(PackageJSON(cell, "").Get("scripts")); scripts != nil {
			script = scripts.Get("test")
		}
		var words []string
		if s, ok := script.(string); ok && !ShellOperatorRe.MatchString(s) {
			if split, err := pyjson.ShlexSplit(s); err == nil {
				words = split
			}
		}
		if len(words) > 0 && isVitestOrJest(pathName(words[0])) {
			return SuiteRunnerInfo{Runner: pathName(words[0]), Via: program}
		}
		return SuiteRunnerInfo{}
	}
	switch {
	case program == "gradle" || program == "gradlew":
		return SuiteRunnerInfo{Runner: "gradle"}
	case program == "mvn" || program == "mvnw":
		return SuiteRunnerInfo{Runner: "maven"}
	case program == "go" && len(rest) > 0 && rest[0] == "test":
		return SuiteRunnerInfo{Runner: "go"}
	case program == "cargo" && len(rest) > 0 && rest[0] == "test":
		return SuiteRunnerInfo{Runner: "cargo"}
	}
	return SuiteRunnerInfo{}
}

// Appended is appended(command, via, extra): the command with more arguments for its runner. npm passes a script's
// arguments on only after `--`.
func Appended(command, via string, extra []string) string {
	if len(extra) == 0 {
		return command
	}
	hasMarker := false
	if words, err := pyjson.ShlexSplit(command); err == nil {
		hasMarker = inList(words, "--")
	}
	marker := ""
	if via == "npm" && !hasMarker {
		marker = " --"
	}
	return command + marker + " " + Joined(extra)
}

// JsRegex is js_regex(name): a path as a JavaScript regular expression that matches exactly it.
func JsRegex(name string) string {
	var b strings.Builder
	for _, r := range name {
		if strings.ContainsRune(jsRegexSpecialChars, r) {
			b.WriteRune('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// JsConfigTexts is js_config_texts(cell, stems): the text of each JavaScript test runner config with one of these names,
// at the checkout's root.
func JsConfigTexts(cell *Cell, stems []string) []string {
	var found []string
	for _, stem := range stems {
		for _, ending := range JsConfigEndings {
			if !pyjson.IsFile(pyjson.Join(cell.Work(), stem+ending)) {
				continue
			}
			if text, ok := ReadText(cell, stem+ending); ok {
				found = append(found, text)
			}
		}
	}
	return found
}

// UnittestFiles is unittest_files(cell, args): the test files `python -m unittest` with these arguments discovers here;
// ok false (None) when the arguments are not a discovery that can be read.
func UnittestFiles(cell *Cell, args []string) ([]string, bool) {
	args = append([]string{}, args...)
	if len(args) > 0 && args[0] == "discover" {
		args = args[1:]
	} else if len(args) > 0 {
		for _, part := range args {
			if !strings.HasPrefix(part, "-") {
				return nil, false
			}
		}
	}
	start, pattern := ".", "test*.py"
	var positional []string
	for index := 0; index < len(args); {
		part := args[index]
		if inList([]string{"-s", "--start-directory", "-p", "--pattern", "-t", "--top-level-directory"}, part) && index+1 < len(args) {
			if part == "-s" || part == "--start-directory" {
				start = args[index+1]
			} else if part == "-p" || part == "--pattern" {
				pattern = args[index+1]
			}
			index += 2
			continue
		}
		if strings.HasPrefix(part, "-k") {
			return nil, false
		}
		if !strings.HasPrefix(part, "-") {
			positional = append(positional, part)
		}
		index++
	}
	if len(positional) > 0 {
		start = positional[0]
		if len(positional) > 1 {
			pattern = positional[1]
		}
	}
	if start == "." || start == "./" {
		start = ""
	} else {
		start = strings.Trim(start, "/")
	}
	start = strings.TrimPrefix(start, "./")
	found := []string{}
	for _, name := range TrackedFiles(cell) {
		if !Within(name, start) || !fnmatchCase(pathName(name), pattern) || !strings.HasSuffix(name, ".py") {
			continue
		}
		folders := pathPartsOf(RelativeToFolder(name, start))
		if len(folders) > 0 {
			folders = folders[:len(folders)-1]
		}
		all := true
		for size := 0; size < len(folders); size++ {
			var parts []string
			for _, part := range append([]string{start}, folders[:size+1]...) {
				if part != "" {
					parts = append(parts, part)
				}
			}
			if !pyjson.IsFile(pyjson.Join(FolderOf(cell, strings.Join(parts, "/")), "__init__.py")) {
				all = false
				break
			}
		}
		if all {
			found = append(found, name)
		}
	}
	return found, true
}

// CheckpointCommand is checkpoint_command(cell, leave_out): the test command with these test files left out, on the
// runner's own command line; or ok false (None) and why that cannot be done here.
func CheckpointCommand(cell *Cell, leaveOut []string) (string, bool, string) {
	raw := cell.State.Get("test_cmd")
	command := pyjson.PyStr(raw)
	found := SuiteRunner(cell, raw)
	switch found.Runner {
	case "vitest":
		var extra []string
		for _, name := range leaveOut {
			extra = append(extra, "--exclude", name)
		}
		return Appended(command, found.Via, extra), true, ""
	case "jest":
		for _, text := range JsConfigTexts(cell, []string{"jest.config"}) {
			if strings.Contains(text, "testPathIgnorePatterns") {
				return "", false, "the project's jest.config sets testPathIgnorePatterns, which jest's command line would replace"
			}
		}
		patterns := []string{"/node_modules/"}
		if own := pyjson.Dict(PackageJSON(cell, "").Get("jest")); own != nil {
			if list, ok := own.Get("testPathIgnorePatterns").([]any); ok {
				patterns = []string{}
				for _, item := range list {
					if s, ok := item.(string); ok {
						patterns = append(patterns, s)
					}
				}
			}
		}
		for _, name := range leaveOut {
			patterns = append(patterns, "/"+JsRegex(name)+"$")
		}
		var extra []string
		for _, item := range patterns {
			extra = append(extra, "--testPathIgnorePatterns="+item)
		}
		return Appended(command, found.Via, extra), true, ""
	case "pytest":
		var extra []string
		for _, name := range leaveOut {
			extra = append(extra, "--ignore="+name)
		}
		return Appended(command, "", extra), true, ""
	case "unittest":
		template, isStr := needRecorded(cell, "test_file_cmd").(string)
		discovered, readable := UnittestFiles(cell, found.Args)
		if !isStr || !strings.Contains(template, "-m unittest") {
			return "", false, "no checked command runs some of the Python test files on their own here"
		}
		if !readable {
			return "", false, "MACH cannot tell which test files the test command (" + command + ") runs"
		}
		var kept []string
		for _, name := range discovered {
			if !inList(leaveOut, name) {
				kept = append(kept, name)
			}
		}
		if len(kept) == 0 {
			return "", false, "every test file the suite runs is a heavy test"
		}
		return strings.ReplaceAll(template, "{files}", Joined(kept)), true, ""
	}
	if name, ok := RunnerCannotLeaveOut[found.Runner]; ok {
		return "", false, name + " cannot leave test files out by name on its command line"
	}
	return "", false, "MACH cannot tell which test runner the test command (" + command + ") runs"
}

// NoteCheckpoint is note_checkpoint(cell, result, light, step, task): what a checkpoint's whole run did with the heavy
// tier, on the result and counted in whole_suite.heavy.
func NoteCheckpoint(cell *Cell, result, light *pyjson.Map, step string, task *pyjson.Map) {
	if light == nil {
		return
	}
	if pyjson.Truthy(light.Get("words")) {
		result.Set("heavy_words", light.Get("words"))
	}
	if pyjson.Truthy(result.Get("passed")) {
		cover := pyjson.Truthy(light.Get("left_out")) || pyjson.Truthy(light.Get("included"))
		if !cover {
			entries, _ := HeavyEntries(cell)
			cover = len(entries) > 0
		}
		if cover {
			// Every task done so far, and this one, is covered: a later checkpoint asks only about the tasks after it.
			var ids []string
			for _, raw := range pyList(cell.State.Get("tasks")) {
				t := OrEmpty(raw)
				if pyjson.Equal(t.Get("status"), "done") {
					ids = append(ids, pyjson.PyStr(t.Get("id")))
				}
			}
			ids = append(ids, pyjson.PyStr(task.Get("id")))
			HeavyRecord(cell).Set("settled", anyStrings(sortedUnique(ids)))
		}
	}
	if !pyjson.Truthy(light.Get("left_out")) && !pyjson.Truthy(light.Get("included")) {
		return
	}
	heavy := pyjson.M("left_out", append([]any{}, pyList(light.Get("left_out"))...), "included", append([]any{}, pyList(light.Get("included"))...))
	result.Set("heavy", heavy)
	if pyjson.Equal(result.Get("exit_code"), int64(124)) {
		return
	}
	record := HeavyRecord(cell)
	if pyjson.Truthy(light.Get("left_out")) {
		record.Set("left_out_runs", orZeroInt(record.Get("left_out_runs"))+1)
	}
	if pyjson.Truthy(light.Get("included")) && !pyjson.Truthy(record.Get("not_left_out")) {
		record.Set("ran_at_checkpoints", orZeroInt(record.Get("ran_at_checkpoints"))+1)
	}
	appendTo(record, "checkpoints", withLane(cell, pyjson.M("task", task.Get("id"), "step", step, "at", NowISO(), "seconds", result.Get("seconds"),
		"left_out", heavy.Get("left_out"), "included", heavy.Get("included"))))
}

// FoldLaneHeavy is fold_lane_heavy(whole, own): at the join, a lane's heavy tier (its whole_suite.heavy) added to
// build.json's.
func FoldLaneHeavy(whole, own *pyjson.Map) {
	lane := pyjson.Dict(own.Get("heavy"))
	if !pyjson.Truthy(lane) {
		return
	}
	record := pyjson.Dict(whole.Get("heavy"))
	if record == nil {
		record = pyjson.NewMap()
	}
	for _, k := range []string{"left_out_runs", "ran_at_checkpoints"} {
		if pyjson.Truthy(lane.Get(k)) {
			record.Set(k, orZeroInt(record.Get(k))+orZeroInt(lane.Get(k)))
		}
	}
	if pyjson.Truthy(lane.Get("checkpoints")) {
		list, ok := record.SetDefault("checkpoints", []any{}).([]any)
		if !ok {
			Raise(&ValueError{Msg: "AttributeError: checkpoints is not a list"})
		}
		record.Set("checkpoints", append(list, pyList(lane.Get("checkpoints"))...))
	}
	for _, k := range []string{"not_left_out", "light_seconds"} {
		if pyjson.Truthy(lane.Get(k)) && !pyjson.Truthy(record.Get(k)) {
			record.Set(k, lane.Get(k))
		}
	}
	whole.Set("heavy", record)
}

// HeavyWords is heavy_words(result): the sentence a step says once about build.heavy_tests; empty otherwise.
func HeavyWords(result *pyjson.Map) string {
	return pyjson.PyStr(orEmptyString(result.Get("heavy_words")))
}
