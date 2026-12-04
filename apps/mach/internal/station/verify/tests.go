package verify

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"mach/internal/commandenv"
	"mach/internal/gitx"
	"mach/internal/proc"
)

var testNameRE = regexp.MustCompile(`(?:^|/)(?:tests?|__tests__|spec)/|(?:^|/)test_[^/]*\.py$|_test\.(?:py|go|rb|exs?)$|\.(?:test|spec)\.[cm]?[jt]sx?$` +
	`|Tests?\.(?:java|kt|cs|swift)$`)

// testFiles is the checkout's test files: the ones the build wrote first, then every tracked file that looks like a
// test.
func (v *vt) testFiles() []string {
	var listed []string
	listed = append(listed, v.build.TestFiles...)
	lines, _ := gitx.At(v.work).Lines(v.c, "ls-files")
	var tracked []string
	for _, name := range lines {
		if testNameRE.MatchString(name) {
			tracked = append(tracked, name)
		}
	}
	sort.Strings(tracked)
	var seen []string
	for _, name := range append(listed, tracked...) {
		if !contains(seen, name) && isFile(filepath.Join(v.work, name)) {
			seen = append(seen, name)
		}
	}
	return seen
}

// mention is one test file that writes a check's ID, with the lines around each mention.
type mention struct {
	file    string
	lines   []int // 1-based
	excerpt []string
}

func idPattern(id string) *regexp.Regexp {
	return regexp.MustCompile(`(?:^|[^A-Za-z0-9])` + regexp.QuoteMeta(id) + `(?:$|[^A-Za-z0-9])`)
}

// namingTests is, for each ID, the test files that write it exactly as the spec does.
func namingTests(work string, ids, files []string) map[string][]mention {
	found := map[string][]mention{}
	patterns := map[string]*regexp.Regexp{}
	for _, id := range ids {
		found[id] = nil
		patterns[id] = idPattern(id)
	}
	for _, name := range files {
		data, err := os.ReadFile(filepath.Join(work, name))
		if err != nil {
			continue
		}
		lines := splitLines(string(data))
		for _, id := range ids {
			var hits []int
			for i, line := range lines {
				if patterns[id].MatchString(line) {
					hits = append(hits, i)
				}
			}
			if hits == nil {
				continue
			}
			shown := map[int]bool{}
			for _, hit := range hits {
				for i := max(0, hit-2); i < min(len(lines), hit+25); i++ {
					shown[i] = true
				}
			}
			var order []int
			for i := range shown {
				order = append(order, i)
			}
			sort.Ints(order)
			if len(order) > 120 {
				order = order[:120]
			}
			m := mention{file: name}
			for _, i := range order {
				m.excerpt = append(m.excerpt, fmt.Sprintf("%5d  %s", i+1, lines[i]))
			}
			for _, hit := range hits {
				m.lines = append(m.lines, hit+1)
			}
			found[id] = append(found[id], m)
		}
	}
	return found
}

// splitLines is Python's splitlines for text files.
func splitLines(text string) []string {
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	text = strings.TrimSuffix(text, "\n")
	if text == "" {
		return nil
	}
	return strings.Split(text, "\n")
}

var (
	testDefRE = regexp.MustCompile(`^(\s*)(?:async\s+)?def\s+(test\w*)`)
	classRE   = regexp.MustCompile(`^(\s*)class\s+\w+`)
)

// enclosingTests is the test functions a mention belongs to: the one it is in, every test of the class it is in, or,
// for a mention at the top of the file, every test in the file.
func enclosingTests(source []string, hits []int) []string {
	type def struct {
		at   int
		name string
	}
	var all []def
	for i, line := range source {
		if m := testDefRE.FindStringSubmatch(line); m != nil {
			all = append(all, def{i, m[2]})
		}
	}
	var names []string
	add := func(n string) {
		if !contains(names, n) {
			names = append(names, n)
		}
	}
	for _, hit := range hits {
		var found []string
		decided := false
		for i := min(hit, len(source)-1); i >= 0; i-- {
			line := source[i]
			if m := testDefRE.FindStringSubmatch(line); m != nil {
				found, decided = []string{m[2]}, true
				break
			}
			if k := classRE.FindStringSubmatch(line); k != nil {
				end := len(source)
				for j := i + 1; j < len(source); j++ {
					if c := classRE.FindStringSubmatch(source[j]); c != nil && len(c[1]) <= len(k[1]) {
						end = j
						break
					}
				}
				found, decided = []string{}, true
				for _, d := range all {
					if i < d.at && d.at < end {
						found = append(found, d.name)
					}
				}
				break
			}
			trimmed := strings.TrimLeft(line, " \t")
			if line != "" && line[0] != ' ' && line[0] != '\t' && i != hit && !strings.HasPrefix(trimmed, "#") && !strings.HasPrefix(trimmed, "@") &&
				!strings.HasPrefix(trimmed, `"`) && !strings.HasPrefix(trimmed, "'") {
				break // top-level code between: the mention is at module level
			}
		}
		if !decided {
			for _, d := range all {
				found = append(found, d.name)
			}
		}
		for _, n := range found {
			add(n)
		}
	}
	return names
}

var (
	unittestRE = regexp.MustCompile(`^(test\w*) \(([\w.]+)\)`)
	pytestRE   = regexp.MustCompile(`^(?:\S*?/)?([\w.-]+?)(?:\.py)?::(?:\w+::)?(test\w*)(?:\[[^\]]*\])?\s+(PASSED|FAILED|ERROR|SKIPPED|XFAIL|XPASS)`)
	statusMap  = map[string]string{"ok": "ok", "FAIL": "FAIL", "ERROR": "ERROR", "PASSED": "ok", "FAILED": "FAIL", "XPASS": "ok", "XFAIL": "skipped", "SKIPPED": "skipped"}
	failHeadRE = regexp.MustCompile(`^(?:FAIL|ERROR): (test\w*)`)
	pyHeadRE   = regexp.MustCompile(`^_{3,} (?:\w+\.)?(test\w*)(?:\[.*\])? _{3,}$`)
	blockEndRE = regexp.MustCompile(`^(?:={20,}|Ran \d+ tests?|=+ short test summary)`)
	underRE    = regexp.MustCompile(`^_{3,} `)
)

// testResults is each test's result from a verbose unittest or pytest run, keyed by "file stem\x00test" and by
// "\x00test"; and each failing test's own output.
func testResults(lines []string) (map[string]string, map[string][]string) {
	results := map[string]string{}
	var pending *[2]string
	for _, line := range lines {
		if m := pytestRE.FindStringSubmatch(strings.TrimSpace(line)); m != nil {
			s := statusMap[m[3]]
			results[m[1]+"\x00"+m[2]], results["\x00"+m[2]] = s, s
			continue
		}
		if m := unittestRE.FindStringSubmatch(line); m != nil {
			var parts []string
			for _, part := range strings.Split(m[2], ".") {
				if strings.HasPrefix(part, "test") && part != m[1] {
					parts = append(parts, part)
				}
			}
			stem := ""
			if len(parts) > 0 {
				stem = parts[len(parts)-1]
			}
			pending = &[2]string{stem, m[1]}
		}
		trimmed := strings.TrimRight(line, " \t")
		if pending != nil && (strings.Contains(line, " ... ") || trimmed == "ok" || trimmed == "FAIL" || trimmed == "ERROR") {
			word := strings.TrimSpace(line)
			if i := strings.LastIndex(line, " ... "); i >= 0 {
				word = strings.TrimSpace(line[i+5:])
			}
			word, _, _ = strings.Cut(word, " ")
			s, ok := statusMap[word]
			if strings.HasPrefix(word, "skipped") {
				s = "skipped"
			} else if !ok {
				s = word
			}
			results[pending[0]+"\x00"+pending[1]], results["\x00"+pending[1]] = s, s
			pending = nil
		}
	}
	blocks := map[string][]string{}
	current := ""
	for _, line := range lines {
		if m := failHeadRE.FindStringSubmatch(line); m != nil {
			current = m[1]
			blocks[current] = []string{}
			continue
		}
		if m := pyHeadRE.FindStringSubmatch(line); m != nil {
			current = m[1]
			blocks[current] = []string{}
			continue
		}
		if current != "" {
			if blockEndRE.MatchString(line) || underRE.MatchString(line) {
				current = ""
				continue
			}
			blocks[current] = append(blocks[current], line)
		}
	}
	return results, blocks
}

// runLogged runs one of the project's commands in the checkout and writes its transcript to log.
func (v *vt) runLogged(ctx context.Context, command, log string, timeout time.Duration) Suite {
	words, err := proc.Split(command)
	var code int
	var out string
	began := time.Now()
	if err != nil || len(words) == 0 {
		code, out = 127, fmt.Sprintf("'%s' cannot be read as a command.", command)
	} else {
		env, argv := v.env.For(v.work, words)
		if len(argv) == 0 {
			code, out = 127, fmt.Sprintf("'%s' is not installed or not on PATH.", command)
		} else {
			res, err := proc.Run(ctx, proc.Cmd{Argv: argv, Dir: v.work, Env: env, Timeout: timeout})
			switch {
			case err != nil:
				code, out = 127, fmt.Sprintf("'%s' is not installed or not on PATH.", argv[0])
			case res.TimedOut:
				code, out = 124, fmt.Sprintf("Still running after %d seconds; stopped.", int(timeout.Seconds()))
			default:
				code, out = res.Code, res.Stdout
				if res.Stderr != "" {
					out += "\n" + res.Stderr
				}
			}
		}
	}
	secs := seconds(time.Since(began))
	hint := ""
	if code != 0 && code != 124 && code != 127 {
		hint = commandenv.NetworkHint(out)
	}
	text := fmt.Sprintf("$ %s\n(in %s, at %s)\n\n%s\n\nexit code: %d\nseconds: %v\n", command, v.work, v.now(), strings.TrimRight(out, " \t\n"), code, secs)
	if hint != "" {
		text += "\n" + hint + "\n"
	}
	os.WriteFile(log, []byte(text), 0o644)
	yes := true
	return Suite{Command: command, ExitCode: code, Passed: code == 0, Seconds: secs, Log: filepath.Base(log), Hint: hint, HasOutput: &yes}
}

// reusedSuite is the build's finish run of the whole suite on exactly this commit, when it passed and kept its output.
func (v *vt) reusedSuite(command, head string) *Suite {
	tests := v.build.Tests
	scope := "whole suite"
	if tests.Scope != nil {
		scope = *tests.Scope
	}
	if tests.Passed == nil || !*tests.Passed || tests.RanOn != head || tests.Command != command || scope != "whole suite" {
		return nil
	}
	if tests.Log == "" || strings.Contains(tests.Log, "/") {
		return nil
	}
	data, err := os.ReadFile(v.t.Path(tests.Log))
	output := string(data)
	if err != nil || strings.TrimSpace(output) == "" {
		return nil // the finish itself reused an earlier run and kept no output: the suite is run, so the log holds real output
	}
	at := v.build.FinishedAt
	if at == "" {
		at = "its finish"
	}
	note := fmt.Sprintf("Not run again: the build station's finish ran the whole suite on exactly this commit (%s) at %s, and it passed. "+
		"MACH reuses that run.", cut(head, 12), at)
	secs := "None"
	if tests.Seconds != nil {
		secs = fmt.Sprint(*tests.Seconds)
	}
	text := fmt.Sprintf("$ %s\n(in %s)\n\n%s\n\n--- the build's output ---\n%s\n\nexit code: 0\nseconds: %s (at the build's finish)\n",
		command, v.work, note, strings.TrimRight(output, " \t\n"), secs)
	os.WriteFile(v.ev(suiteLog), []byte(text), 0o644)
	yes := true
	return &Suite{Command: command, ExitCode: 0, Passed: true, Seconds: 0, Log: suiteLog, HasOutput: &yes,
		Reused: &Reused{From: "build finish", RanOn: head, At: at, Seconds: tests.Seconds}, Note: note}
}

var (
	unittestArgRE = regexp.MustCompile(`(-m unittest)(\s)`)
	pytestArgRE   = regexp.MustCompile(`((?:^|\s)\S*pytest)(\s)`)
)

// runNamedTests is one run of the tests that name the checks: only those files where the build found a trusted way,
// else the whole suite (this run's own output, or the build's when the suite was reused with it).
func (v *vt) runNamedTests(ctx context.Context, files []string, suite Suite) TestsRun {
	template := v.build.TestFileCommand
	_, configured := v.cfg.Build.Commands["test_file"]
	if _, ok := auditCommands(v.cfg)["test_file"]; ok {
		configured = true
	}
	allPy := true
	for _, f := range files {
		if !strings.HasSuffix(f, ".py") {
			allPy = false
		}
	}
	log := v.ev(testsRunLog)
	if strings.Contains(template, "{files}") && len(files) > 0 && (configured || allPy) {
		verbose := template
		if strings.Contains(template, "-m unittest") && !strings.Contains(template, " -v") {
			verbose = replaceFirst(unittestArgRE, template, "${1} -v${2}")
		} else if strings.Contains(template, "pytest") && !strings.Contains(template, " -v") {
			verbose = replaceFirst(pytestArgRE, template, "${1} -v${2}")
		}
		var quoted []string
		for _, f := range files {
			quoted = append(quoted, proc.Quote(f))
		}
		r := v.runLogged(ctx, strings.ReplaceAll(verbose, "{files}", strings.Join(quoted, " ")), log, 10*time.Minute)
		return TestsRun{Command: r.Command, ExitCode: r.ExitCode, Passed: r.Passed, Seconds: r.Seconds, Log: testsRunLog, Scope: "the tests that name these checks"}
	}
	if suite.hasOutput() && isFile(v.ev(suite.Log)) {
		data, _ := os.ReadFile(v.ev(suite.Log))
		os.WriteFile(log, data, 0o644)
		return TestsRun{Command: suite.Command, ExitCode: suite.ExitCode, Passed: suite.Passed, Seconds: suite.Seconds, Log: testsRunLog, Scope: "whole suite"}
	}
	command := v.testCommand()
	if command == "" {
		command = suite.Command
	}
	r := v.runLogged(ctx, command, log, 10*time.Minute)
	return TestsRun{Command: r.Command, ExitCode: r.ExitCode, Passed: r.Passed, Seconds: r.Seconds, Log: testsRunLog, Scope: "whole suite"}
}

func replaceFirst(re *regexp.Regexp, s, repl string) string {
	loc := re.FindStringSubmatchIndex(s)
	if loc == nil {
		return s
	}
	var out []byte
	out = re.ExpandString(out, repl, s, loc)
	return s[:loc[0]] + string(out) + s[loc[1]:]
}

// specLines is what the spec says must hold for one check, for its tests.log.
func specLines(t Target) []string {
	switch t.Kind {
	case kindScenario:
		var out []string
		for _, s := range t.Steps {
			out = append(out, "  "+s.Keyword+" "+s.Text)
		}
		return out
	case kindRule:
		var conds []string
		for _, kv := range orderedObject(t.Conditions) {
			conds = append(conds, kv.name+": "+orJoined(kv.value))
		}
		return []string{"  When: " + strings.Join(conds, "; "), "  Expected outcome: " + plain(t.ExpectedOutcome), "  Side effects: " + plain(t.SideEffects)}
	case kindHoldout:
		return []string{"  The check a person wrote in " + t.File + ": read it there."}
	}
	return nil
}

type member struct {
	name  string
	value jsontext.Value
}

// orderedObject is a JSON object's members in the order written.
func orderedObject(raw jsontext.Value) []member {
	if len(raw) == 0 {
		return nil
	}
	dec := jsontext.NewDecoder(strings.NewReader(string(raw)))
	if tok, err := dec.ReadToken(); err != nil || tok.Kind() != '{' {
		return nil
	}
	var out []member
	for dec.PeekKind() != '}' {
		tok, err := dec.ReadToken()
		if err != nil {
			return out
		}
		name := tok.String() // a token is only good until the next read
		val, err := dec.ReadValue()
		if err != nil {
			return out
		}
		out = append(out, member{name, append(jsontext.Value(nil), val...)})
	}
	return out
}

func orJoined(raw jsontext.Value) string {
	var list []any
	if json.Unmarshal(raw, &list) == nil {
		var parts []string
		for _, x := range list {
			parts = append(parts, fmt.Sprint(x))
		}
		return strings.Join(parts, " or ")
	}
	return plain(raw)
}

// plain is a JSON value as Python's str() would show it for a string, number or null.
func plain(raw jsontext.Value) string {
	var x any
	if len(raw) == 0 || json.Unmarshal(raw, &x) != nil || x == nil {
		return "None"
	}
	if s, ok := x.(string); ok {
		return s
	}
	return string(raw)
}

// prepareTestEvidence finds, for every check proven by tests and not yet recorded, the tests that name it, runs them
// once and writes evidence/checks/<ID>/tests.log. nil when there is nothing to prepare.
func (v *vt) prepareTestEvidence(ctx context.Context, targets []Target, suite Suite) *TestsProof {
	var chosen []Target
	for _, t := range targets {
		if _, done := v.res.Records[t.ID]; t.Proof == "tests" && !done {
			chosen = append(chosen, t)
		}
	}
	if len(chosen) == 0 {
		return nil
	}
	files := v.testFiles()
	var ids []string
	for _, t := range chosen {
		ids = append(ids, t.ID)
	}
	named := namingTests(v.work, ids, files)
	usedSet := map[string]bool{}
	for _, entries := range named {
		for _, e := range entries {
			usedSet[e.file] = true
		}
	}
	var used []string
	for f := range usedSet {
		used = append(used, f)
	}
	sort.Strings(used)
	run := v.runNamedTests(ctx, used, suite)
	data, _ := os.ReadFile(v.ev(run.Log))
	results, blocks := testResults(splitLines(string(data)))
	checks := map[string]TestsCheck{}
	if v.res.TestsProof != nil {
		for k, c := range v.res.TestsProof.Checks {
			checks[k] = c
		}
	}
	for _, t := range chosen {
		os.MkdirAll(v.checkDir(t.ID), 0o755)
		entries := named[t.ID]
		why := t.ProofWhy
		if why == "" {
			_, why = v.checkProofWhy(t.ID, t.Kind)
		}
		head := t.ID + " (" + t.Kind + ")"
		if t.Title != nil && *t.Title != "" {
			head += ": " + *t.Title
		}
		lines := []string{head, "Proven by the builder's tests (" + why + ").", "", "What the spec says must hold:"}
		if sl := specLines(t); len(sl) > 0 {
			lines = append(lines, sl...)
		} else {
			lines = append(lines, "  (see the spec)")
		}
		lines = append(lines, "")
		tests := []NamedTest{}
		for _, e := range entries {
			data, _ := os.ReadFile(filepath.Join(v.work, e.file))
			var hits []int
			for _, n := range e.lines {
				hits = append(hits, n-1)
			}
			stem := strings.TrimSuffix(filepath.Base(e.file), filepath.Ext(e.file))
			for _, name := range enclosingTests(splitLines(string(data)), hits) {
				result, ok := results[stem+"\x00"+name]
				if !ok {
					result, ok = results["\x00"+name]
				}
				if !ok || result == "" {
					result = "no result in the run"
				}
				tests = append(tests, NamedTest{File: e.file, Test: name, Result: result})
			}
		}
		var failed []NamedTest
		known := 0
		for _, nt := range tests {
			if nt.Result == "FAIL" || nt.Result == "ERROR" {
				failed = append(failed, nt)
			}
			if nt.Result == "ok" || nt.Result == "FAIL" || nt.Result == "ERROR" {
				known++
			}
		}
		var passed *bool
		if len(entries) > 0 {
			p := len(failed) == 0 && (known > 0 || run.ExitCode == 0)
			passed = &p
		}
		files := []string{}
		if len(entries) > 0 {
			lines = append(lines, "Tests that name "+t.ID+", with their result in the run:")
			if len(tests) == 0 {
				lines = append(lines, "  (no test function found around the mentions)")
			}
			for _, nt := range tests {
				lines = append(lines, fmt.Sprintf("  %-8s %s :: %s", nt.Result, nt.File, nt.Test))
			}
			for _, nt := range failed {
				if block := blocks[nt.Test]; len(block) > 0 {
					lines = append(lines, "", "Output of "+nt.Test+":")
					for i, l := range block {
						if i == 40 {
							break
						}
						lines = append(lines, "  "+l)
					}
				}
			}
			for _, e := range entries {
				var nums []string
				for _, n := range e.lines {
					nums = append(nums, fmt.Sprint(n))
				}
				lines = append(lines, "", e.file+" (lines "+strings.Join(nums, ", ")+"):")
				lines = append(lines, e.excerpt...)
				files = append(files, e.file)
			}
		} else {
			lines = append(lines, "No test names "+t.ID+". A pass cannot be recorded for it: record a failed check saying which test is missing.")
		}
		lines = append(lines, "", "The run: $ "+run.Command, fmt.Sprintf("  %s; exit code %d; %v seconds; the whole output is in evidence/%s.",
			run.Scope, run.ExitCode, run.Seconds, run.Log))
		if suite.Reused != nil && run.Scope == "whole suite" {
			note := suite.Note
			if note == "" {
				note = "The build station ran it on this commit."
			}
			lines = append(lines, "  "+note)
		}
		os.WriteFile(filepath.Join(v.checkDir(t.ID), testsLog), []byte(strings.Join(lines, "\n")+"\n"), 0o644)
		checks[t.ID] = TestsCheck{Files: files, Tests: tests, Passed: passed, Why: why}
	}
	return &TestsProof{Run: run, Checks: checks}
}
