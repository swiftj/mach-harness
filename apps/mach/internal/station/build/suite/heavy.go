package suite

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"mach/internal/station/build/core"
	"mach/internal/store"
)

// The heavy tier. build.heavy_tests in .factory/config.json lists the project's slowest tests: each entry a test file
// glob, or {"tests": [globs], "guards": [globs]} where guards are the files those tests protect (a string entry guards
// only its own test files). A checkpoint's whole run (a green or done step's, JudgeStep) leaves out every entry whose
// tests and guards no task touched since the last passing checkpoint. Everything else runs the test command as before:
// the baseline, red, the join, the finish, set-commands, and every other station. Leaving files out is done on the
// runner's own command line (CheckpointCommand); build.commands.test_checkpoint, when set, is the lighter command
// instead. Where neither can be done, the checkpoint runs the whole suite and build.json says why once
// (whole_suite.heavy.not_left_out). With the setting absent or an empty list nothing here writes anything.

const (
	HeavySetting      = "build.heavy_tests"
	CheckpointSetting = "build.commands.test_checkpoint"
)

var runnerCannotLeaveOut = map[string]string{"gradle": "Gradle", "maven": "Maven", "go": "go test", "cargo": "cargo test"}

// GlobRegex is a test file glob over paths relative to the working copy: * and ? within one folder, ** across folders,
// [...] a set, and a trailing / for everything under a folder. 0.38.1: build.py glob_regex.
func GlobRegex(pattern string) *regexp.Regexp {
	text := strings.TrimPrefix(strings.TrimSpace(pattern), "./")
	if strings.HasSuffix(text, "/") {
		text += "**"
	}
	var out strings.Builder
	for i := 0; i < len(text); {
		switch {
		case strings.HasPrefix(text[i:], "**/"):
			out.WriteString("(?:.*/)?")
			i += 3
			continue
		case strings.HasPrefix(text[i:], "**"):
			out.WriteString(".*")
			i += 2
			continue
		}
		c := text[i]
		closing := -1
		if c == '[' && i+2 <= len(text) {
			if j := strings.IndexByte(text[min(i+2, len(text)):], ']'); j >= 0 {
				closing = i + 2 + j
			}
		}
		switch {
		case c == '*':
			out.WriteString("[^/]*")
		case c == '?':
			out.WriteString("[^/]")
		case closing > 0:
			body := text[i+1 : closing]
			negated := strings.HasPrefix(body, "!")
			if negated {
				body = body[1:]
			}
			out.WriteByte('[')
			if negated {
				out.WriteByte('^')
			}
			out.WriteString(strings.ReplaceAll(regexp.QuoteMeta(body), `\-`, "-"))
			out.WriteByte(']')
			i = closing + 1
			continue
		default:
			out.WriteString(regexp.QuoteMeta(string(c)))
		}
		i++
	}
	re, err := regexp.Compile("^" + out.String() + "$")
	if err != nil {
		return regexp.MustCompile(`^\x00$`) // a glob no path can match
	}
	return re
}

// MatchesAny reports whether a path matches one of the globs.
func MatchesAny(name string, globs []string) bool {
	for _, g := range globs {
		if GlobRegex(g).MatchString(name) {
			return true
		}
	}
	return false
}

// HeavyEntry is one usable entry of build.heavy_tests.
type HeavyEntry struct {
	Name   string   // its tests' globs, joined
	Tests  []string // globs of its test files
	Guards []string // globs of the files they protect
}

// heavySetting is build.heavy_tests as written. Its entries may be objects, which config.Config's []string cannot
// hold, so it is read from the settings file itself.
func (s *Suite) heavySetting() jsontext.Value {
	data, err := os.ReadFile(store.In(s.B.Project).Config())
	if err == nil {
		var file struct {
			Build map[string]jsontext.Value `json:"build"`
		}
		if json.Unmarshal(data, &file) == nil {
			return file.Build["heavy_tests"]
		}
	}
	if s.B.Config.Build.HeavyTests != nil {
		return core.Raw(s.B.Config.Build.HeavyTests)
	}
	return nil
}

// ParseHeavy reads build.heavy_tests: its usable entries, and one sentence when some of it could not be read.
// 0.38.1: build.py heavy_entries.
func ParseHeavy(raw jsontext.Value) ([]HeavyEntry, string) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, ""
	}
	var items []jsontext.Value
	if raw.Kind() != '[' || json.Unmarshal(raw, &items) != nil {
		return nil, HeavySetting + ` in .factory/config.json is not a list, so no test is left out of a checkpoint run: write it as a list ` +
			`of test file globs, or of {"tests": [<globs>], "guards": [<globs>]}.`
	}
	if len(items) == 0 {
		return nil, ""
	}
	var entries []HeavyEntry
	bad := 0
	for _, item := range items {
		tests, guards, ok := heavyItem(item)
		if !ok {
			bad++
			continue
		}
		entries = append(entries, HeavyEntry{Name: strings.Join(tests, ", "), Tests: tests, Guards: guards})
	}
	if bad == 0 {
		return entries, ""
	}
	entry, leave := "entries", "they leave"
	if len(items) == 1 {
		entry = "entry"
	}
	if bad == 1 {
		leave = "it leaves"
	}
	return entries, fmt.Sprintf(`%d of the %d %s in %s could not be read, so %s nothing out: each is a test file glob, or `+
		`{"tests": [<globs>], "guards": [<globs>]}; correct it in .factory/config.json.`, bad, len(items), entry, HeavySetting, leave)
}

// heavyItem reads one entry: a glob, or {"tests": [...], "guards": [...]} with at least one test glob.
func heavyItem(item jsontext.Value) (tests, guards []string, ok bool) {
	globs := func(raw jsontext.Value) ([]string, bool) {
		var list []jsontext.Value
		if raw.Kind() != '[' || json.Unmarshal(raw, &list) != nil {
			return nil, false
		}
		out := []string{}
		for _, g := range list {
			var s string
			if g.Kind() != '"' || json.Unmarshal(g, &s) != nil || strings.TrimSpace(s) == "" {
				return nil, false
			}
			out = append(out, strings.TrimSpace(s))
		}
		return out, true
	}
	switch item.Kind() {
	case '"':
		var s string
		if json.Unmarshal(item, &s) != nil || strings.TrimSpace(s) == "" {
			return nil, nil, false
		}
		return []string{strings.TrimSpace(s)}, []string{}, true
	case '{':
		var obj map[string]jsontext.Value
		if json.Unmarshal(item, &obj) != nil {
			return nil, nil, false
		}
		tests, ok := globs(obj["tests"])
		if !ok || len(tests) == 0 {
			return nil, nil, false
		}
		guards = []string{}
		if g, has := obj["guards"]; has {
			if guards, ok = globs(g); !ok {
				return nil, nil, false
			}
		}
		return tests, guards, true
	}
	return nil, nil, false
}

// HeavyEntries is build.heavy_tests read: its usable entries and one sentence when some of it could not be read.
func (s *Suite) HeavyEntries() ([]HeavyEntry, string) { return ParseHeavy(s.heavySetting()) }

// HeavyRecord is whole_suite.heavy: what the heavy tier did in this working copy. Made only when build.heavy_tests is
// set.
type HeavyRecord struct {
	Problem          string       `json:"problem,omitzero"`
	ProblemSaid      bool         `json:"problem_said,omitzero"`
	Settled          []string     `json:"settled,omitzero"`
	NotLeftOut       string       `json:"not_left_out,omitzero"`
	LeftOutRuns      int          `json:"left_out_runs,omitzero"`
	RanAtCheckpoints int          `json:"ran_at_checkpoints,omitzero"`
	Checkpoints      []Checkpoint `json:"checkpoints,omitzero"`
	LightSeconds     *float64     `json:"light_seconds,omitzero"`
	FullSeconds      *float64     `json:"full_seconds,omitzero"`
	LastSeconds      *float64     `json:"last_seconds,omitzero"`
	LastRunSeconds   *float64     `json:"last_run_seconds,omitzero"`
	Rest             store.Rest   `json:"-"`
}

// Checkpoint is one checkpoint's whole run with the heavy tier: whole_suite.heavy.checkpoints[].
type Checkpoint struct {
	Task     string     `json:"task"`
	Step     string     `json:"step"`
	At       string     `json:"at"`
	Seconds  float64    `json:"seconds"`
	LeftOut  []string   `json:"left_out"`
	Included []string   `json:"included"`
	Lane     string     `json:"lane,omitzero"`
	Rest     store.Rest `json:"-"`
}

// HeavyOf is a whole_suite record's heavy record, or nil when it has none.
func HeavyOf(w *core.WholeSuite) *HeavyRecord {
	if w == nil {
		return nil
	}
	raw, ok := w.Rest["heavy"]
	if !ok {
		return nil
	}
	var h HeavyRecord
	if raw.Kind() != '{' || store.Unmarshal(raw, &h) != nil {
		return nil
	}
	return &h
}

// setHeavy writes a heavy record into a whole_suite record.
func setHeavy(w *core.WholeSuite, h *HeavyRecord) {
	if w.Rest == nil {
		w.Rest = store.Rest{}
	}
	w.Rest["heavy"] = core.Raw(h)
}

// heavy is this working copy's heavy record, made when there is none.
func (s *Suite) heavy() *HeavyRecord {
	if h := HeavyOf(s.B.Record.WholeSuite); h != nil {
		return h
	}
	return &HeavyRecord{}
}

func (s *Suite) saveHeavy(h *HeavyRecord) { setHeavy(s.B.Record.Whole(), h) }

// trackedFiles is every file this working copy holds that Git does not ignore, in name order.
func (s *Suite) trackedFiles() []string {
	var out []string
	for _, name := range strings.Split(s.B.Git(s.B.Work(), "ls-files", "--cached", "--others", "--exclude-standard").Stdout, "\n") {
		if name != "" && isFile(filepath.Join(s.B.Work(), filepath.FromSlash(name))) {
			out = append(out, name)
		}
	}
	return sortedSet(out)
}

// heavyFiles are the test files of these entries in this working copy.
func heavyFiles(entries []HeavyEntry, listed []string) []string {
	var out []string
	for _, e := range entries {
		for _, name := range listed {
			if MatchesAny(name, e.Tests) {
				out = append(out, name)
			}
		}
	}
	return sortedSet(out)
}

// touchedSincePassing are the files the work since the last passing checkpoint touched: the plan's files (and changed
// files) of each done task no passing checkpoint has covered yet, the open task's plan files, and the files it changed.
func (s *Suite) touchedSincePassing(h *HeavyRecord, task *core.Task, files []string) []string {
	found := slices.Clone(files)
	found = append(found, task.Files...)
	for _, t := range s.B.Record.Tasks {
		if t.Done() && !slices.Contains(h.Settled, t.ID) {
			found = append(found, t.Files...)
			found = append(found, t.FilesChanged...)
		}
	}
	return sortedSet(found)
}

// Light is a checkpoint's plan for the heavy tier.
type Light struct {
	Command  *string  // the lighter command, or nil to run the whole suite
	LeftOut  []string // the entries left out, by name
	Included []string // the entries a task touched, which run
	Files    []string // the test files left out
	Words    string   // a sentence to say once
}

// CheckpointLight is a checkpoint's plan for the heavy tier, or nil when build.heavy_tests is not set.
// 0.38.1: build.py checkpoint_light.
func (s *Suite) CheckpointLight(task *core.Task, files []string) *Light {
	entries, problem := s.HeavyEntries()
	if len(entries) == 0 && problem == "" {
		return nil
	}
	h := s.heavy()
	defer s.saveHeavy(h)
	plan := &Light{LeftOut: []string{}, Included: []string{}, Files: []string{}}
	if problem != "" {
		h.Problem = problem
		if !h.ProblemSaid {
			h.ProblemSaid = true
			plan.Words = " " + problem
		}
	}
	if len(entries) == 0 {
		return plan
	}
	touched := s.touchedSincePassing(h, task, files)
	var owed, rest []HeavyEntry
	for _, e := range entries {
		hit := false
		for _, name := range touched {
			if MatchesAny(name, append(slices.Clone(e.Tests), e.Guards...)) {
				hit = true
				break
			}
		}
		if hit {
			owed = append(owed, e)
			plan.Included = append(plan.Included, e.Name)
		} else {
			rest = append(rest, e)
		}
	}
	if len(rest) == 0 {
		return plan
	}
	listed := s.trackedFiles()
	keep := heavyFiles(owed, listed)
	var leaveOut []string
	for _, name := range heavyFiles(rest, listed) {
		if !slices.Contains(keep, name) {
			leaveOut = append(leaveOut, name)
		}
	}
	if len(leaveOut) == 0 {
		return plan
	}
	given := s.checkpointSetting()
	if given != "" && len(owed) > 0 {
		return plan // the project's lighter command cannot run only some of the heavy tests: a task touched what one guards
	}
	command, why := given, ""
	if given == "" {
		command, why = s.CheckpointCommand(leaveOut)
	}
	if command == "" {
		if h.NotLeftOut == "" {
			h.NotLeftOut = fmt.Sprintf("the heavy tests were not left out of checkpoint runs, because %s; to leave them out, set %s in "+
				".factory/config.json to a command that runs the suite without them", why, CheckpointSetting)
		}
		plan.Included = nil
		for _, e := range entries {
			plan.Included = append(plan.Included, e.Name)
		}
		return plan
	}
	plan.Command = &command
	for _, e := range rest {
		plan.LeftOut = append(plan.LeftOut, e.Name)
	}
	plan.Files = leaveOut
	return plan
}

// checkpointSetting is build.commands.test_checkpoint: the project's own lighter command for checkpoint runs.
func (s *Suite) checkpointSetting() string {
	return strings.TrimSpace(s.B.Config.Build.Commands["test_checkpoint"])
}

// SuiteRunner is which runner a whole-suite command runs, read from the command alone (and, for npm test and the like,
// the package.json script it names).
type SuiteRunner struct {
	Runner string   // vitest, jest, pytest, unittest, gradle, maven, go, cargo, or "" for a wrapper such as make
	Via    string   // npm, pnpm or yarn when the command runs the runner through a package script
	Args   []string // the unittest arguments
}

var shellOperatorRE = regexp.MustCompile("[;&|<>`$()]")

// SuiteRunnerOf reads a command's runner. 0.38.1: build.py suite_runner.
func (s *Suite) SuiteRunnerOf(command string) SuiteRunner {
	_, argv := commandWords(command)
	if len(argv) == 0 {
		return SuiteRunner{}
	}
	program, rest := path.Base(filepath.ToSlash(argv[0])), argv[1:]
	switch {
	case pythonNameRE.MatchString(program) && len(rest) > 1 && rest[0] == "-m" && (rest[1] == "pytest" || rest[1] == "unittest"):
		return SuiteRunner{Runner: rest[1], Args: rest[2:]}
	case program == "pytest" || program == "py.test":
		return SuiteRunner{Runner: "pytest"}
	case program == "vitest" || program == "jest":
		return SuiteRunner{Runner: program}
	}
	if slices.Contains([]string{"npx", "bunx", "pnpm", "yarn"}, program) {
		for i, part := range rest[:min(3, len(rest))] {
			name := path.Base(part)
			if name != "vitest" && name != "jest" {
				continue
			}
			before := true
			for _, w := range rest[:i] {
				if !strings.HasPrefix(w, "-") && w != "exec" {
					before = false
				}
			}
			if before {
				return SuiteRunner{Runner: name}
			}
		}
	}
	if slices.Contains([]string{"npm", "pnpm", "yarn"}, program) && len(rest) > 0 &&
		(rest[0] == "test" || rest[0] == "t" || len(rest) > 1 && rest[0] == "run" && rest[1] == "test") {
		script, _ := s.packageJSON("").Scripts["test"].(string)
		var words []string
		if script != "" && !shellOperatorRE.MatchString(script) {
			_, words = commandWords(script)
		}
		if len(words) > 0 {
			if name := path.Base(words[0]); name == "vitest" || name == "jest" {
				return SuiteRunner{Runner: name, Via: program}
			}
		}
		return SuiteRunner{}
	}
	switch {
	case program == "gradle" || program == "gradlew":
		return SuiteRunner{Runner: "gradle"}
	case program == "mvn" || program == "mvnw":
		return SuiteRunner{Runner: "maven"}
	case program == "go" && len(rest) > 0 && rest[0] == "test":
		return SuiteRunner{Runner: "go"}
	case program == "cargo" && len(rest) > 0 && rest[0] == "test":
		return SuiteRunner{Runner: "cargo"}
	}
	return SuiteRunner{}
}

// appended is the command with more arguments for its runner. npm passes a script's arguments on only after --.
func appended(command, via string, extra []string) string {
	if len(extra) == 0 {
		return command
	}
	_, words := commandWords(command)
	if via == "npm" && !slices.Contains(words, "--") {
		command += " --"
	}
	return command + " " + Joined(extra)
}

var jsRegexMeta = regexp.MustCompile(`([.^$*+?()\[\]{}|\\])`)

// jsRegex is a path as a JavaScript regular expression that matches exactly it.
func jsRegex(name string) string { return jsRegexMeta.ReplaceAllString(name, `\$1`) }

// jsConfigTexts are the texts of the project's JavaScript test runner configs with one of these names, at the working
// copy's root.
func (s *Suite) jsConfigTexts(stems []string) []string {
	var out []string
	for _, stem := range stems {
		for _, ending := range []string{".js", ".mjs", ".cjs", ".ts", ".mts", ".cts", ".json"} {
			if text, ok := s.readText(stem + ending); ok {
				out = append(out, text)
			}
		}
	}
	return out
}

// unittestFiles are the test files python -m unittest with these arguments discovers here; false when the arguments
// are not a discovery that can be read (named modules, a -k filter).
func (s *Suite) unittestFiles(args []string) ([]string, bool) {
	if len(args) > 0 && args[0] == "discover" {
		args = args[1:]
	} else {
		for _, a := range args {
			if !strings.HasPrefix(a, "-") {
				return nil, false
			}
		}
	}
	start, pattern := ".", "test*.py"
	var positional []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if slices.Contains([]string{"-s", "--start-directory", "-p", "--pattern", "-t", "--top-level-directory"}, a) && i+1 < len(args) {
			switch a {
			case "-s", "--start-directory":
				start = args[i+1]
			case "-p", "--pattern":
				pattern = args[i+1]
			}
			i++
			continue
		}
		if strings.HasPrefix(a, "-k") {
			return nil, false
		}
		if !strings.HasPrefix(a, "-") {
			positional = append(positional, a)
		}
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
		start = strings.TrimPrefix(strings.Trim(start, "/"), "./")
	}
	found := []string{}
	for _, name := range s.trackedFiles() {
		if !within(name, start) || !strings.HasSuffix(name, ".py") {
			continue
		}
		if ok, _ := path.Match(pattern, path.Base(name)); !ok {
			continue
		}
		folders := strings.Split(relativeTo(name, start), "/")
		folders = folders[:len(folders)-1]
		packages := true
		for size := range folders {
			parts := append([]string{}, folders[:size+1]...)
			if start != "" {
				parts = append([]string{start}, parts...)
			}
			if !isFile(filepath.Join(s.folder(strings.Join(parts, "/")), "__init__.py")) {
				packages = false
				break
			}
		}
		if packages {
			found = append(found, name)
		}
	}
	return found, true
}

// CheckpointCommand is the test command with these test files left out, on the runner's own command line; or "" and
// why that cannot be done here:
//
//	vitest   --exclude <file>, once for each file (added to the project's own exclude)
//	jest     --testPathIgnorePatterns, the project's own patterns (package.json's jest, else /node_modules/) and one for
//	         each file; not when a jest.config file sets its own, which the command line would replace
//	pytest   --ignore=<file>, once for each file
//	unittest the checked command that runs some test files (test_file_cmd) with every file the discovery finds, less these
//	Gradle, Maven, go test, cargo test, or a command MACH cannot read: not here (build.commands.test_checkpoint instead)
//
// 0.38.1: build.py checkpoint_command.
func (s *Suite) CheckpointCommand(leaveOut []string) (string, string) {
	command := str(s.B.Record.TestCmd)
	found := s.SuiteRunnerOf(command)
	switch found.Runner {
	case "vitest":
		var extra []string
		for _, name := range leaveOut {
			extra = append(extra, "--exclude", name)
		}
		return appended(command, found.Via, extra), ""
	case "jest":
		for _, text := range s.jsConfigTexts([]string{"jest.config"}) {
			if strings.Contains(text, "testPathIgnorePatterns") {
				return "", "the project's jest.config sets testPathIgnorePatterns, which jest's command line would replace"
			}
		}
		patterns := []string{"/node_modules/"}
		if own, ok := s.packageJSON("").Jest["testPathIgnorePatterns"].([]any); ok {
			patterns = []string{}
			for _, p := range own {
				if p, ok := p.(string); ok {
					patterns = append(patterns, p)
				}
			}
		}
		for _, name := range leaveOut {
			patterns = append(patterns, "/"+jsRegex(name)+"$")
		}
		var extra []string
		for _, p := range patterns {
			extra = append(extra, "--testPathIgnorePatterns="+p)
		}
		return appended(command, found.Via, extra), ""
	case "pytest":
		var extra []string
		for _, name := range leaveOut {
			extra = append(extra, "--ignore="+name)
		}
		return appended(command, "", extra), ""
	case "unittest":
		template := s.testFileCmd()
		discovered, readable := s.unittestFiles(found.Args)
		if template == "" || !strings.Contains(template, "-m unittest") {
			return "", "no checked command runs some of the Python test files on their own here"
		}
		if !readable {
			return "", fmt.Sprintf("MACH cannot tell which test files the test command (%s) runs", command)
		}
		var kept []string
		for _, name := range discovered {
			if !slices.Contains(leaveOut, name) {
				kept = append(kept, name)
			}
		}
		if len(kept) == 0 {
			return "", "every test file the suite runs is a heavy test"
		}
		return strings.ReplaceAll(template, "{files}", Joined(kept)), ""
	}
	if name, ok := runnerCannotLeaveOut[found.Runner]; ok {
		return "", name + " cannot leave test files out by name on its command line"
	}
	return "", fmt.Sprintf("MACH cannot tell which test runner the test command (%s) runs", command)
}

// HeavyUse is what a checkpoint's whole run did with the heavy tier: the entries left out and those that ran.
type HeavyUse struct {
	LeftOut  []string `json:"left_out"`
	Included []string `json:"included"`
}

// NoteCheckpoint records what a checkpoint's whole run did with the heavy tier: on the run (Heavy, and HeavyWords to say
// once) and counted in whole_suite.heavy (left_out_runs, ran_at_checkpoints, checkpoints). 0.38.1: build.py
// note_checkpoint.
func (s *Suite) NoteCheckpoint(run *Run, light *Light, step string, task *core.Task) {
	if light == nil {
		return
	}
	if light.Words != "" {
		run.HeavyWords = light.Words
	}
	h := s.heavy()
	changed := false
	if entries, _ := s.HeavyEntries(); run.Passed && (len(light.LeftOut) > 0 || len(light.Included) > 0 || len(entries) > 0) {
		// Every task done so far, and this one, is covered: a later checkpoint asks only about the tasks after it.
		settled := []string{task.ID}
		for _, t := range s.B.Record.Tasks {
			if t.Done() {
				settled = append(settled, t.ID)
			}
		}
		h.Settled, changed = sortedSet(settled), true
	}
	defer func() {
		if changed {
			s.saveHeavy(h)
		}
	}()
	if len(light.LeftOut) == 0 && len(light.Included) == 0 {
		return
	}
	run.Heavy = &HeavyUse{LeftOut: orEmpty(light.LeftOut), Included: orEmpty(light.Included)}
	if run.TimedOut() {
		return
	}
	changed = true
	if len(light.LeftOut) > 0 {
		h.LeftOutRuns++
	}
	if len(light.Included) > 0 && h.NotLeftOut == "" {
		h.RanAtCheckpoints++
	}
	c := Checkpoint{Task: task.ID, Step: step, At: s.B.Stamp(), Seconds: run.Seconds, LeftOut: run.Heavy.LeftOut, Included: run.Heavy.Included}
	if s.B.Kind == core.LaneBuild {
		c.Lane = s.B.LaneName
	}
	h.Checkpoints = append(h.Checkpoints, c)
}

func orEmpty(items []string) []string {
	if items == nil {
		return []string{}
	}
	return slices.Clone(items)
}

// FoldLaneHeavy adds, at the join, a lane's heavy tier (its whole_suite.heavy) to the ticket's: its counts, its
// checkpoints and why it could not leave the heavy tests out. 0.38.1: build.py fold_lane_heavy.
func FoldLaneHeavy(whole, own *core.WholeSuite) {
	lane := HeavyOf(own)
	if lane == nil {
		return
	}
	h := HeavyOf(whole)
	if h == nil {
		h = &HeavyRecord{}
	}
	h.LeftOutRuns += lane.LeftOutRuns
	h.RanAtCheckpoints += lane.RanAtCheckpoints
	h.Checkpoints = append(h.Checkpoints, lane.Checkpoints...)
	if h.NotLeftOut == "" {
		h.NotLeftOut = lane.NotLeftOut
	}
	if h.LightSeconds == nil && lane.LightSeconds != nil && *lane.LightSeconds != 0 {
		h.LightSeconds = lane.LightSeconds
	}
	setHeavy(whole, h)
}
