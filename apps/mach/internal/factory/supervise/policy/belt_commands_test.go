package policy_test

import (
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"mach/internal/factory/supervise/executor"
	"mach/internal/factory/supervise/policy"
	"mach/internal/proc"
	"mach/internal/work"
)

// The belt workflow's own commands inside an execution. Workflow scripts cannot run a command; belt.js has relay agents
// run each one, with the exact line written into their prompt. Every such line is read from belt.js as written, each
// `${...}` in it filled with every value it can take (beltSamples), and matched against the execution's tool rules as
// Claude Code matches them: a prefix of the command string as written, the program's path quoted as proc.Quote writes it.

// beltProject is a project folder with a space, so the program's path is quoted exactly as the rule quotes it.
const beltProject = "/work/my shop"

var beltHolder = work.ExecutionHolder("x0123456789ab")

// beltSamples is every value each expression in a relay line can take. An expression belt.js gains that is not here
// fails the test: say what values it takes, so every line the belt can write is checked.
var beltSamples = map[string][]string{
	"ticket":    {"LOCAL-001"},
	"action":    {"build"},
	"lane.lane": {"L1"},
	"t":         {"LOCAL-001"},
	"lane":      {"L1"},
	"owner":     {beltHolder},
	"HOLDER ? '' : ' --holder ' + (own || 'new')": {"", " --holder new", " --holder " + beltHolder},
	"holder()":                       {"", " --holder " + beltHolder},
	"seat ? ' --seat' : ''":          {"", " --seat"},
	"sayNamed ? ' --by-person' : ''": {"", " --by-person"},
	"pending.join(' ')":              {"LOCAL-001", "LOCAL-001 LOCAL-002"},
	"running.map(ticket => ' --running ' + ticket).join('')": {"", " --running LOCAL-003", " --running LOCAL-003 --running LOCAL-004"},
	"flags": {"", " --sequential", " --limit 2", " --limit 2 --by-person", " --named", " --sequential --named"},
}

// literalAt is the JavaScript template literal (or plain single-quoted string) that starts at one of the given
// offsets: its raw text without the quotes.
func literalAt(src string, at int) (string, bool) {
	switch src[at] {
	case '\'':
		end := strings.IndexByte(src[at+1:], '\'')
		return src[at+1 : at+1+end], end >= 0
	case '`':
		end, ok := templateEnd(src, at)
		return src[at+1 : end], ok
	}
	return "", false
}

// templateEnd is the offset of the backtick that closes the template literal opened at src[open], skipping `${...}`
// expressions with their own quotes and templates.
func templateEnd(src string, open int) (int, bool) {
	for i := open + 1; i < len(src); i++ {
		switch {
		case src[i] == '\\':
			i++
		case src[i] == '`':
			return i, true
		case strings.HasPrefix(src[i:], "${"):
			depth := 0
			for i += 2; i < len(src); i++ {
				switch c := src[i]; {
				case c == '\'' || c == '"':
					i += strings.IndexByte(src[i+1:], c) + 1
				case c == '`':
					end, ok := templateEnd(src, i)
					if !ok {
						return 0, false
					}
					i = end
				case c == '{':
					depth++
				case c == '}' && depth == 0:
					goto next
				case c == '}':
					depth--
				}
			}
		next:
		}
	}
	return 0, false
}

var exprRE = regexp.MustCompile(`\$\{`)

// fill is every line a template can make, each expression filled by beltSamples (and the extra values given).
func fill(t *testing.T, template string, extra map[string][]string) []string {
	t.Helper()
	m := exprRE.FindStringIndex(template)
	if m == nil {
		return []string{template}
	}
	// the expression runs to its matching brace
	depth, end := 0, -1
	for i := m[1]; i < len(template) && end < 0; i++ {
		switch c := template[i]; {
		case c == '\'' || c == '"':
			i += strings.IndexByte(template[i+1:], c) + 1
		case c == '{':
			depth++
		case c == '}' && depth == 0:
			end = i
		case c == '}':
			depth--
		}
	}
	expr := template[m[1]:end]
	values, ok := extra[expr]
	if !ok {
		values, ok = beltSamples[expr]
	}
	if !ok {
		t.Fatalf("belt.js writes ${%s} into a relay's command line: say in beltSamples what values it takes", expr)
	}
	var out []string
	for _, v := range values {
		for _, rest := range fill(t, template[end+1:], extra) {
			out = append(out, template[:m[0]]+v+rest)
		}
	}
	return out
}

// relayLines is every command line belt.js can hand a relay, for an execution in project.
func relayLines(t *testing.T, src, project string) []string {
	t.Helper()
	// The relays' command line, as clerk writes it.
	at := strings.Index(src, "`${MACH} ${command}")
	if at < 0 {
		t.Fatal("belt.js no longer writes the relay's line as `${MACH} ${command}...`: read it again here")
	}
	line, ok := literalAt(src, at)
	if !ok {
		t.Fatal("the relay's line cannot be read")
	}
	var commands []string
	for _, m := range regexp.MustCompile(`clerk\(\s*`).FindAllStringIndex(src, -1) {
		if strings.HasPrefix(src[m[1]:], "command,") {
			continue // clerk's own definition
		}
		if strings.HasPrefix(src[m[1]:], "scheduleCommand(") {
			at := strings.Index(src, "return `schedule ")
			text, _ := literalAt(src, at+len("return "))
			commands = append(commands, fill(t, text, nil)...)
			continue
		}
		text, ok := literalAt(src, m[1])
		if !ok {
			t.Fatalf("a relay's command at offset %d is not a string written out: %.60s", m[1], src[m[1]:])
		}
		commands = append(commands, fill(t, text, nil)...)
	}
	if len(commands) < 12 {
		t.Fatalf("the relays' commands are read from belt.js: %d", len(commands))
	}
	holderVerbs := regexp.MustCompile(`^(next|schedule|lanes-start|lanes-join|lanes-hand-back) `)
	quotedMach, quotedProject := proc.Quote(executor.MachProgram(project)), proc.Quote(project)
	var lines []string
	for _, command := range commands {
		held := ""
		if holderVerbs.MatchString(command) {
			held = " --holder " + beltHolder
		}
		extra := map[string][]string{"MACH": {quotedMach}, "PROJECT": {quotedProject}, "command": {command},
			"HOLDER && /^(next|schedule|review-start|review-tally|lanes-start|lanes-join|lanes-hand-back) /.test(command) ? ' --holder ' + HOLDER : ''": {held}}
		lines = append(lines, fill(t, line, extra)...)
	}
	// The build station's lane prompt, as cleanLanes holds it to: the command a lane's builder is told to run.
	lane := regexp.MustCompile("\\$\\{shellWord\\(`\\$\\{home\\}/\\.factory/bin/mach`\\)\\} ([^,]+?),").FindStringSubmatch(src)
	if lane == nil {
		t.Fatal("belt.js no longer holds the lane prompt's command: read it again here")
	}
	for _, rest := range fill(t, lane[1], nil) {
		lines = append(lines, quotedMach+" "+rest)
	}
	return lines
}

func TestEveryCommandTheBeltHasARelayRunIsAllowedInAnExecution(t *testing.T) {
	t.Parallel()
	data, err := os.ReadFile(repo("workflows/belt.js"))
	if err != nil {
		t.Fatal(err)
	}
	src := string(data)
	rules := policy.DefaultTools(beltProject)
	lines := relayLines(t, src, beltProject)
	for _, line := range lines {
		if !allowedBy(line, rules) {
			t.Errorf("refused in an execution: %q (%s)", line, shellProblem(line))
		}
	}
	for _, verb := range []string{"next", "schedule", "preflight", "review-start", "review-tally", "lanes-start", "lanes-join", "lanes-hand-back",
		"interrupted", "build next"} {
		if !slices.ContainsFunc(lines, func(l string) bool { return strings.Contains(l, "/mach' "+verb+" ") }) {
			t.Errorf("no relay line for %s was read: %v", verb, lines)
		}
	}
}

// The belt's fallback, when its arguments do not say where MACH is: an agent runs `pwd` and then the program by a
// relative path. No rule of an execution allows the relative command, so an execution must never take this path: the
// executor always gives the place (executor.PlaceFor, held by the executor's tests and by the belt's own test that runs
// belt.js with exactly the arguments an execution is given).
func TestTheBeltsFallbackIsNeverAllowedInAnExecutionSoItIsNeverTaken(t *testing.T) {
	t.Parallel()
	data, err := os.ReadFile(repo("workflows/belt.js"))
	if err != nil {
		t.Fatal(err)
	}
	src := string(data)
	at := strings.Index(src, "label: 'locate mach'")
	start := strings.LastIndex(src[:at], "await agent(")
	if at < 0 || start < 0 {
		t.Fatal("belt.js no longer has its 'locate mach' fallback: read it again here")
	}
	var commands []string
	for _, m := range regexp.MustCompile("`([^`]+)`").FindAllStringSubmatch(src[start:at], -1) {
		commands = append(commands, m[1])
	}
	if !slices.Equal(commands, []string{"pwd", ".factory/bin/mach where --json"}) {
		t.Fatalf("the fallback's commands changed: %v", commands)
	}
	if allowedBy(".factory/bin/mach where --json", policy.DefaultTools(beltProject)) {
		t.Error("the fallback is allowed; this test and the executor's comment say it is not")
	}
	args, err := executor.Prompt(executor.Workflow, []string{"LOCAL-001"}, "", executor.PlaceFor(beltProject, "x0123456789ab"))
	if err != nil || !strings.Contains(args, `"mach":"`+executor.MachProgram(beltProject)+`"`) || !strings.Contains(args, `"project":"`+beltProject+`"`) {
		t.Errorf("an execution is given the place, so the belt never looks for it: %v %s", err, args)
	}
}
