package audit

import (
	"encoding/json/v2"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"mach/internal/config"
)

// Project commands that defeat their own build tool's caches, read but never run (0.38.1 slow_commands.py). A test,
// build or lint command is read as it is written and one level into what it calls: the recipe lines of the
// `make <target>` it runs, or the package.json script `npm test` or `npm run <name>` (pnpm, yarn, bun) runs. A finding
// is advice: the audit shows it as a note and the doctor as a warning row; nothing is refused.

// Kinds are the project commands the audit runs and reads, in order.
var Kinds = []string{"build", "test", "lint"}

var kindLabels = map[string]string{"build": "build command", "test": "test command", "lint": "lint command"}

const alwaysRunsAgain = "a test whose code changed always runs again, so MACH needs no such flag"

// says is what each flag does, by its key.
var says = map[string]string{
	"--rerun":          "makes Gradle run every test again even when nothing it depends on changed",
	"--rerun-tasks":    "makes Gradle redo every task, compiling included, even when nothing changed",
	"--no-build-cache": "stops Gradle from reusing work it has already done",
	"--no-daemon":      "starts a new Gradle process for every run and so adds seconds each time the command runs",
	"gradle clean":     "deletes what Gradle built before, so every run compiles and tests everything again",
	"maven clean":      "deletes what Maven built before, so every run compiles and tests everything again",
	"-count=1":         "turns off Go's test cache, so the tests of every package run again even when nothing changed",
	"--no-cache":       "turns off Jest's cache, so every file is transformed again on every run",
	"--cache-clear":    "empties pytest's cache before every run, so it forgets which tests failed last",
	"cargo clean":      "deletes everything Cargo built, so the next run compiles every crate again",
}

var tools = map[string]string{"gradle clean": "Gradle", "maven clean": "Maven", "-count=1": "Go", "--no-cache": "Jest", "--cache-clear": "pytest", "cargo clean": "Cargo"}

var (
	assignRE      = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=`)
	pythonRE      = regexp.MustCompile(`^python[0-9.]*$`)
	mavenSkipRE   = regexp.MustCompile(`^-D(skipTests|maven\.test\.skip)(=true)?$`)
	includeRE     = regexp.MustCompile(`(?m)^-?include\s+(.+)$`)
	makeVarRE     = regexp.MustCompile(`(?m)^(?:override\s+|export\s+)?([A-Za-z_][A-Za-z0-9_]*)\s*(\?=|::=|:=|=)\s*(.*)$`)
	makeRefRE     = regexp.MustCompile(`\$[({]([A-Za-z_][A-Za-z0-9_]*)[)}]`)
	targetLineRE  = regexp.MustCompile(`^([^\s:#=][^:=]*?)\s*(::?)(.*)$`)
	cargoCleanRE  = regexp.MustCompile(`(^|[;&|])\s*cargo\s+clean\b[^;&|]*(&&|;|\|\|)?\s*`)
	trailingOpRE  = regexp.MustCompile(`\s*(&&|;|\|\|)\s*$`)
	gradleCleanRE = regexp.MustCompile(`^(:[\w.:-]*:)?clean$`)
)

var (
	prefixes    = []string{"env", "exec", "time", "command", "nice", "nohup"}
	makes       = []string{"make", "gmake", "$(MAKE)", "${MAKE}"}
	nodeRunners = []string{"npm", "pnpm", "yarn", "bun"}
	gradleGoals = []string{"test", "build", "check", "verify"}
	mavenGoals  = []string{"test", "verify", "package", "install", "deploy"}
)

// Finding is one thing in a command that makes every run start from nothing.
type Finding struct {
	Flag    string `json:"flag"`    // as written: --rerun, clean, -count=1, cargo clean ...
	Tool    string `json:"tool"`    // Gradle, Maven, Go, Jest, pytest, Cargo
	Line    string `json:"line"`    // the line holding it
	Where   string `json:"where"`   // "" for the command itself, else "the Makefile's 'test' target" or the package.json script
	Why     string `json:"why"`     // what it does
	Instead string `json:"instead"` // the line without it; "" when nothing would be left
}

// Slow is a finding in one of the project's commands, with the sentence a person reads.
type Slow struct {
	Kind    string `json:"kind"`
	Command string `json:"command"`
	Finding
	Says string `json:"says"`
}

func base(word string) string { return word[strings.LastIndex(word, "/")+1:] }

// tokens are a shell line's words and operators, quotes removed. A line that cannot be read (an open quote) is split on
// spaces, as 0.38.1 did.
func tokens(line string) []string {
	var out []string
	var word strings.Builder
	inWord := false
	flush := func() {
		if inWord {
			out = append(out, word.String())
			word.Reset()
			inWord = false
		}
	}
	runes := []rune(line)
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		switch {
		case r == ' ' || r == '\t' || r == '\n' || r == '\r':
			flush()
		case r == ';' || r == '&' || r == '|':
			flush()
			j := i
			for j < len(runes) && strings.ContainsRune(";&|", runes[j]) {
				j++
			}
			out = append(out, string(runes[i:j]))
			i = j - 1
		case r == '\'':
			inWord = true
			j := i + 1
			for j < len(runes) && runes[j] != '\'' {
				j++
			}
			if j >= len(runes) {
				return strings.Fields(line)
			}
			word.WriteString(string(runes[i+1 : j]))
			i = j
		case r == '"':
			inWord = true
			j := i + 1
			for ; j < len(runes) && runes[j] != '"'; j++ {
				if runes[j] == '\\' && j+1 < len(runes) && strings.ContainsRune("\"\\$`", runes[j+1]) {
					j++
				}
				word.WriteRune(runes[j])
			}
			if j >= len(runes) {
				return strings.Fields(line)
			}
			i = j
		case r == '\\':
			inWord = true
			if i+1 >= len(runes) {
				return strings.Fields(line)
			}
			i++
			word.WriteRune(runes[i])
		default:
			inWord = true
			word.WriteRune(r)
		}
	}
	flush()
	return out
}

// simpleCommands are the commands of one shell line, split at &&, ||, ;, | and &.
func simpleCommands(line string) [][]string {
	var found [][]string
	var current []string
	for _, word := range tokens(line) {
		if word != "" && strings.Trim(word, ";&|") == "" {
			if len(current) > 0 {
				found = append(found, current)
			}
			current = nil
			continue
		}
		current = append(current, word)
	}
	if len(current) > 0 {
		found = append(found, current)
	}
	return found
}

// program is the program a simple command runs, by its base name, and the words after it. Leading VAR=value, `env`
// and the like are skipped; `npx jest`, `pnpm exec jest`, `yarn jest` and `python -m pytest` count as the tool itself.
func program(words []string) (string, []string) {
	rest := words
	for len(rest) > 0 && (assignRE.MatchString(rest[0]) || slices.Contains(prefixes, rest[0])) {
		rest = rest[1:]
	}
	if len(rest) == 0 {
		return "", nil
	}
	name, rest := base(rest[0]), rest[1:]
	if name == "npx" || name == "bunx" || ((name == "pnpm" || name == "yarn") && len(rest) > 0 && (rest[0] == "exec" || rest[0] == "dlx")) {
		if name == "pnpm" || name == "yarn" {
			rest = rest[1:]
		}
		for len(rest) > 0 && strings.HasPrefix(rest[0], "-") {
			rest = rest[1:]
		}
		if len(rest) > 0 {
			return base(rest[0]), rest[1:]
		}
		return name, nil
	}
	if (name == "pnpm" || name == "yarn") && len(rest) > 0 && rest[0] == "jest" {
		return "jest", rest[1:]
	}
	if pythonRE.MatchString(name) && len(rest) >= 2 && rest[0] == "-m" {
		return rest[1], rest[2:]
	}
	if strings.HasSuffix(name, ".bat") || strings.HasSuffix(name, ".cmd") {
		name = name[:strings.LastIndex(name, ".")]
	}
	return name, rest
}

func dashed(words []string) (flags, goals []string) {
	for _, w := range words {
		if strings.HasPrefix(w, "-") {
			flags = append(flags, w)
		} else {
			goals = append(goals, w)
		}
	}
	return
}

// cleanBefore reports whether "clean" comes before one of wanted among the goals.
func cleanBefore(goals, wanted []string) bool {
	i := slices.Index(goals, "clean")
	if i < 0 {
		return false
	}
	for _, g := range goals[i+1:] {
		if slices.Contains(wanted, g) {
			return true
		}
	}
	return false
}

// inCommand is the keys of says this one simple command holds.
func inCommand(words []string) []string {
	name, rest := program(words)
	flags, goals := dashed(rest)
	var found []string
	switch {
	case name == "gradle" || name == "gradlew":
		for _, f := range []string{"--rerun", "--rerun-tasks", "--no-build-cache", "--no-daemon"} {
			if slices.Contains(flags, f) {
				found = append(found, f)
			}
		}
		tasks := make([]string, len(goals))
		for i, g := range goals {
			tasks[i] = g[strings.LastIndex(g, ":")+1:]
		}
		if cleanBefore(tasks, gradleGoals) {
			found = append(found, "gradle clean")
		}
	case name == "mvn" || name == "mvnw":
		wanted := mavenGoals
		if slices.ContainsFunc(flags, mavenSkipRE.MatchString) {
			wanted = []string{"test", "verify"}
		}
		if cleanBefore(goals, wanted) {
			found = append(found, "maven clean")
		}
	case name == "go" && len(rest) > 0 && rest[0] == "test":
		hit := slices.Contains(rest, "-count=1") || slices.Contains(rest, "--count=1")
		for i := 0; i+1 < len(rest) && !hit; i++ {
			hit = (rest[i] == "-count" || rest[i] == "--count") && rest[i+1] == "1"
		}
		if hit {
			found = append(found, "-count=1")
		}
	case name == "jest":
		if slices.Contains(flags, "--no-cache") {
			found = append(found, "--no-cache")
		}
	case name == "pytest" || name == "py.test":
		if slices.Contains(flags, "--cache-clear") {
			found = append(found, "--cache-clear")
		}
	case name == "cargo" && len(rest) > 0 && rest[0] == "clean":
		found = append(found, "cargo clean")
	}
	return found
}

// without is the line with what key names taken out, as a person would write it; "" when nothing would be left.
func without(line, key string) string {
	if key == "cargo clean" {
		text := cargoCleanRE.ReplaceAllString(line, "$1 ")
		text = trailingOpRE.ReplaceAllString(text, "")
		return strings.Join(strings.Fields(text), " ")
	}
	words := strings.Fields(line)
	drop := func(i, n int) string { return strings.Join(append(words[:i:i], words[i+n:]...), " ") }
	for i, w := range words {
		switch key {
		case "gradle clean", "maven clean":
			if gradleCleanRE.MatchString(w) {
				return drop(i, 1)
			}
		case "-count=1":
			if w == "-count=1" || w == "--count=1" {
				return drop(i, 1)
			}
			if (w == "-count" || w == "--count") && i+1 < len(words) && words[i+1] == "1" {
				return drop(i, 2)
			}
		default:
			if w == key {
				return drop(i, 1)
			}
		}
	}
	return strings.Join(words, " ")
}

func readSmall(path string) string {
	info, err := os.Stat(path)
	if err != nil || info.Size() > 1_000_000 {
		return ""
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.ToValidUTF8(string(data), "�")
}

// makefileText is the Makefile (or the file given) and what it includes.
func makefileText(folder, file string) string {
	names := []string{"GNUmakefile", "makefile", "Makefile"}
	if file != "" {
		names = []string{file}
	}
	text := ""
	for _, name := range names {
		if info, err := os.Stat(filepath.Join(folder, name)); err == nil && !info.IsDir() {
			text = readSmall(filepath.Join(folder, name))
			break
		}
	}
	for _, m := range includeRE.FindAllStringSubmatch(text, -1) {
		for _, part := range strings.Fields(m[1]) {
			text += "\n" + readSmall(filepath.Join(folder, part))
		}
	}
	return text
}

// makeVariables are simple variable definitions, so a recipe's $(GRADLE) can be read as ./gradlew.
func makeVariables(text string) map[string]string {
	found := map[string]string{}
	for _, m := range makeVarRE.FindAllStringSubmatch(text, -1) {
		if _, ok := found[m[1]]; ok && m[2] == "?=" {
			continue
		}
		found[m[1]] = strings.TrimSpace(m[3])
	}
	return found
}

func expand(line string, vars map[string]string) string {
	for range 3 {
		line = makeRefRE.ReplaceAllStringFunc(line, func(ref string) string {
			name := makeRefRE.FindStringSubmatch(ref)[1]
			if v, ok := vars[name]; ok && name != "MAKE" {
				return v
			}
			return ref
		})
	}
	return line
}

func stripRecipe(line string) string {
	return strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(line), "@-+"))
}

// recipe is the recipe lines of one target (the first ordinary one when target is ""), with @, - and + taken off.
func recipe(text, target string) []string {
	var found []string
	inside := false
	for _, line := range strings.Split(strings.ReplaceAll(text, "\\\n", " "), "\n") {
		if inside && strings.HasPrefix(line, "\t") {
			found = append(found, stripRecipe(line))
			continue
		}
		if inside && (strings.TrimSpace(line) == "" || strings.HasPrefix(strings.TrimLeft(line, " \t"), "#")) {
			continue
		}
		inside = false
		m := targetLineRE.FindStringSubmatch(line)
		if m == nil || strings.HasPrefix(m[3], "=") {
			continue
		}
		names := strings.Fields(m[1])
		if target == "" {
			names = slices.DeleteFunc(names, func(n string) bool { return strings.HasPrefix(n, ".") || strings.Contains(n, "%") })
			if len(names) == 0 {
				continue
			}
			target = names[0]
		}
		if slices.Contains(names, target) {
			inside = true
			if _, after, ok := strings.Cut(m[3], ";"); ok {
				found = append(found, stripRecipe(after))
			}
		}
	}
	return slices.DeleteFunc(found, func(s string) bool { return s == "" })
}

// makeCalls reads `make [options] [targets]`: the folder from -C, the file from -f, the targets; ok false when the
// command is not make.
func makeCalls(words []string) (folder, file string, targets []string, ok bool) {
	rest := words
	for len(rest) > 0 && assignRE.MatchString(rest[0]) {
		rest = rest[1:]
	}
	if len(rest) == 0 || !slices.Contains(makes, base(rest[0])) {
		return "", "", nil, false
	}
	for i := 1; i < len(rest); i++ {
		word := rest[i]
		switch {
		case slices.Contains([]string{"-C", "--directory", "-f", "--file", "--makefile"}, word) && i+1 < len(rest):
			if word == "-C" || word == "--directory" {
				folder = rest[i+1]
			} else {
				file = rest[i+1]
			}
			i++
		case (strings.HasPrefix(word, "-C") || strings.HasPrefix(word, "--directory=")) && len(word) > 2:
			if strings.HasPrefix(word, "--") {
				folder = word[strings.Index(word, "=")+1:]
			} else {
				folder = word[2:]
			}
		case strings.HasPrefix(word, "--file=") || strings.HasPrefix(word, "--makefile="):
			file = word[strings.Index(word, "=")+1:]
		case !strings.HasPrefix(word, "-") && !strings.Contains(word, "="):
			targets = append(targets, word)
		}
	}
	return folder, file, targets, true
}

// scriptCalls is the package.json script `npm test`, `npm run x`, `pnpm x`, `yarn x` or `bun run x` runs; "" otherwise.
func scriptCalls(words []string, scripts map[string]any) string {
	rest := words
	for len(rest) > 0 && assignRE.MatchString(rest[0]) {
		rest = rest[1:]
	}
	if len(rest) < 2 || !slices.Contains(nodeRunners, base(rest[0])) {
		return ""
	}
	runner := base(rest[0])
	var args []string
	for _, w := range rest[1:] {
		if !strings.HasPrefix(w, "-") {
			args = append(args, w)
		}
	}
	switch {
	case len(args) == 0:
		return ""
	case slices.Contains([]string{"test", "t", "tst"}, args[0]) && runner != "bun":
		return "test"
	case (args[0] == "run" || args[0] == "run-script") && len(args) > 1:
		return args[1]
	}
	if _, ok := scripts[args[0]]; ok && (runner == "pnpm" || runner == "yarn") {
		return args[0]
	}
	return ""
}

func packageScripts(project string) map[string]any {
	var pkg struct {
		Scripts map[string]any `json:"scripts"`
	}
	if text := readSmall(filepath.Join(project, "package.json")); text != "" {
		if json.Unmarshal([]byte(text), &pkg) != nil {
			return map[string]any{}
		}
	}
	if pkg.Scripts == nil {
		return map[string]any{}
	}
	return pkg.Scripts
}

// Findings is what in command, or one level into the make target or package script it runs, makes every run start from
// nothing. It reads files and runs nothing.
func Findings(command, project string) []Finding {
	if strings.TrimSpace(command) == "" || strings.HasPrefix(command, "builtin:") {
		return nil
	}
	scripts := packageScripts(project)
	type place struct{ line, expanded, where string }
	places := []place{{command, command, ""}}
	for _, words := range simpleCommands(command) {
		if folder, file, targets, ok := makeCalls(words); ok {
			dir := project
			if folder != "" {
				dir = filepath.Join(project, folder)
			}
			text := makefileText(dir, file)
			vars := makeVariables(text)
			if len(targets) == 0 {
				targets = []string{""}
			}
			for _, target := range targets {
				name := target
				if name == "" {
					name = "default"
				}
				for _, line := range recipe(text, target) {
					places = append(places, place{line, expand(line, vars), "the Makefile's '" + name + "' target"})
				}
			}
			continue
		}
		if name := scriptCalls(words, scripts); name != "" {
			if script, ok := scripts[name].(string); ok {
				places = append(places, place{script, script, `the package.json script "` + name + `"`})
			}
		}
	}
	var found []Finding
	seen := map[[2]string]bool{}
	for _, p := range places {
		var keys []string
		for _, words := range simpleCommands(p.expanded) {
			keys = append(keys, inCommand(words)...)
		}
		instead := p.line
		for _, key := range keys {
			instead = without(instead, key)
		}
		for _, key := range keys {
			if seen[[2]string{key, p.line}] {
				continue
			}
			seen[[2]string{key, p.line}] = true
			flag, tool := key, tools[key]
			if key == "gradle clean" || key == "maven clean" {
				flag = "clean"
			}
			if tool == "" {
				tool = "Gradle"
			}
			found = append(found, Finding{Flag: flag, Tool: tool, Line: p.line, Where: p.where, Why: says[key], Instead: instead})
		}
	}
	return found
}

// Sentence is one plain sentence a person reads: which flag, in which command, and what to write instead.
func Sentence(kind, command string, f Finding) string {
	label := kindLabels[kind]
	if label == "" {
		label = "command"
	}
	head := "The " + label + " `" + command + "` uses " + f.Flag + ", which " + f.Why + "."
	if f.Where != "" {
		head = "The " + label + " `" + command + "` runs `" + f.Line + "` (" + f.Where + "), and " + f.Flag + " there " + f.Why + "."
	}
	tail := alwaysRunsAgain
	if f.Flag == "--no-daemon" {
		tail = "MACH needs no such flag"
	}
	if f.Instead != "" {
		return head + " Write `" + f.Instead + "` instead: " + tail + "."
	}
	return head + " Take it out: " + tail + "."
}

// ProjectCommands is the project's build, test and lint commands as the build station finds them: build.commands,
// then audit.commands, then the last audit report's (report nil for none). Kinds with none are left out.
func ProjectCommands(cfg *config.Config, report *Report) map[string]string {
	found := map[string]string{}
	audits := auditCommands(cfg)
	for _, kind := range Kinds {
		if cfg != nil {
			if v := cfg.Build.Commands[kind]; strings.TrimSpace(v) != "" {
				found[kind] = v
				continue
			}
		}
		if v := audits[kind]; strings.TrimSpace(v) != "" {
			found[kind] = v
			continue
		}
		if report != nil {
			if run, ok := report.Commands[kind]; ok && run.Command != nil && strings.TrimSpace(*run.Command) != "" && !strings.HasPrefix(*run.Command, "builtin:") {
				found[kind] = *run.Command
			}
		}
	}
	return found
}

// ForProject is every finding of every command, each with its kind, command and sentence.
func ForProject(project string, commands map[string]string) []Slow {
	var found []Slow
	for _, kind := range Kinds {
		command := commands[kind]
		for _, f := range Findings(command, project) {
			found = append(found, Slow{Kind: kind, Command: command, Finding: f, Says: Sentence(kind, command, f)})
		}
	}
	return found
}
