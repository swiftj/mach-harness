package build

// build.py's "suspected flaky tests".
//
// A whole-suite run that must pass and fails only in tests outside the files this ticket has changed is run once more. A
// pass then carries on, and the tests that failed and then passed are recorded as suspected flaky. A failure that names a
// test of the ticket's own, or that cannot be read test by test, is never run again.

import (
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"mach/station/internal/pyjson"
)

const notS = `[^` + pyjson.SpaceClass + `]` // Python's \S

// failingLine is one of FAILING_LINES: how its matches are read ("file", "module" or "package") and the pattern.
type failingLine struct {
	how     string
	pattern *regexp.Regexp
}

// FailingLines is FAILING_LINES. Python's `\b` after a JavaScript file name (a Unicode word boundary, which Go's \b is not)
// is written by hand: the rest of the line, group 2, starts with a character that is not a word character, or is empty
// at the line's end; that is the same match with the same groups.
var FailingLines = []failingLine{
	// pytest's short summary: FAILED tests/test_x.py::T::test_y - ...
	{"file", regexp.MustCompile(`(?m)^(?:FAILED|ERROR) ([^` + pyjson.SpaceClass + `:]+\.py)(::` + notS + `+)?`)},
	// unittest: FAIL: test_y (tests.test_x.T) or (tests.test_x.T.test_y) on 3.11 and later
	{"module", regexp.MustCompile(`(?m)^(?:FAIL|ERROR): (` + W + `+) \(([` + pyjson.WordClass + `.]+)\)`)},
	// Jest and Vitest: FAIL  src/a.test.ts (> suite > test)
	{"file", regexp.MustCompile(`(?m)^` + S + `*FAIL` + S + `+([^` + pyjson.SpaceClass + `>]+\.[cm]?[jt]sx?)((?:[^` + pyjson.WordClass + `\n].*)?)$`)},
	// Playwright: 1) [chromium] › tests/a.spec.ts:10:5 › name
	{"file", regexp.MustCompile(`(?m)^` + S + `*` + D + `+\) \[[^\]]+\] › ([^` + pyjson.SpaceClass + `:]+\.[cm]?[jt]sx?):` + D + `+(?::` + D + `+)? › (.+)$`)},
	// go test: FAIL<TAB>example.com/mod/pkg<TAB>0.01s
	{"package", regexp.MustCompile(`(?m)^FAIL` + S + `+(` + notS + `+)` + S + `+[` + pyjson.DigitClass + `.]+s` + S + `*$`)},
}

// lsFilesAll is git ls-files -z --cached --others --exclude-standard, split on NUL as build.py does.
func lsFilesAll(work string) []string {
	return strings.Split(Git(work, "ls-files", "-z", "--cached", "--others", "--exclude-standard").Stdout, "\x00")
}

// ModuleFile is module_file(cell, dotted): the test file a unittest module path names, or "" for None.
func ModuleFile(cell *Cell, dotted string) string {
	parts := strings.Split(dotted, ".")
	if len(parts) >= 2 && parts[0] == "unittest" && parts[1] == "loader" {
		return ""
	}
	var listed []string
	for _, name := range lsFilesAll(cell.Work()) {
		if strings.HasSuffix(name, ".py") {
			listed = append(listed, name)
		}
	}
	for size := len(parts); size > 0; size-- {
		tail := strings.Join(parts[:size], "/") + ".py"
		var found []string
		for _, name := range listed {
			if name == tail || strings.HasSuffix(name, "/"+tail) {
				found = append(found, name)
			}
		}
		if len(found) == 1 {
			return found[0]
		}
		if len(found) > 0 {
			return ""
		}
	}
	return ""
}

var goModuleRe = regexp.MustCompile(`(?m)^module` + S + `+(` + notS + `+)`)

// GoFolder is go_folder(cell, package): the folder of the checkout a Go package's import path names, from go.mod's
// module line; ok false for None.
func GoFolder(cell *Cell, pkg string) (string, bool) {
	text, err := readTextReplace(pyjson.Join(cell.Work(), "go.mod"))
	if err != nil {
		return "", false
	}
	module := goModuleRe.FindStringSubmatch(text)
	if module == nil || !(pkg == module[1] || strings.HasPrefix(pkg, module[1]+"/")) {
		return "", false
	}
	rest := strings.TrimLeft(pkg[len(module[1]):], "/")
	if rest == "" {
		return ".", true
	}
	return rest, true
}

// FailingTests is failing_tests(cell, output): the tests a failed run names, each with its file (or, for Go, its
// package's folder), or nil (None) when they cannot all be read.
func FailingTests(cell *Cell, output string) []*pyjson.Map {
	var found []*pyjson.Map
	for _, line := range FailingLines {
		for _, m := range line.pattern.FindAllStringSubmatchIndex(output, -1) {
			group := func(n int) (string, bool) {
				if m[2*n] < 0 {
					return "", false
				}
				return output[m[2*n]:m[2*n+1]], true
			}
			first, _ := group(1)
			switch line.how {
			case "file":
				second, _ := group(2)
				rest := pyjson.Strip(second)
				name := first
				switch {
				case strings.HasPrefix(rest, "::"):
					name += rest
				case rest != "":
					name += " > " + pyjson.Strip(strings.TrimLeft(rest, "> "))
				}
				found = append(found, pyjson.M("name", name, "file", first))
			case "module":
				test := first
				dotted, _ := group(2)
				var where any
				own := strings.HasSuffix(dotted, "."+test)
				lookup := dotted
				if own {
					lookup = dotted[:len(dotted)-len(test)-1]
				}
				if file := ModuleFile(cell, lookup); file != "" {
					where = file
				}
				if where == nil && strings.HasPrefix(dotted, "unittest.loader") {
					if file := ModuleFile(cell, test); file != "" { // a module that could not be loaded: its name is the test's
						where = file
					}
				}
				name := dotted
				if !own {
					name = dotted + "." + test
				}
				found = append(found, pyjson.M("name", name, "file", where))
			default:
				var folder any
				if f, ok := GoFolder(cell, first); ok {
					folder = f
				}
				found = append(found, pyjson.M("name", first, "folder", folder))
			}
		}
	}
	var unique []*pyjson.Map
	seen := map[string]bool{}
	for _, item := range found {
		k := sortedJSON(item)
		if !seen[k] {
			seen[k] = true
			unique = append(unique, item)
		}
	}
	if len(unique) == 0 {
		return nil
	}
	for _, item := range unique {
		if item.Get("file") == nil && item.Get("folder") == nil {
			return nil
		}
	}
	return unique
}

// OwnFiles is own_files(cell): every file this ticket has changed so far, committed or not, and every test file it
// committed.
func OwnFiles(cell *Cell) map[string]bool {
	names := map[string]bool{}
	var files []string
	if err := Catch(func() error {
		var err error
		files, err = needTicketFiles(cell)
		return err
	}); err == nil { // before any change (the start's baseline) there is nothing of the ticket's
		for _, name := range files {
			names[name] = true
		}
	}
	for _, name := range ChangedFiles(cell) {
		names[name] = true
	}
	for _, name := range stringsOf(orNil(needRecorded(cell, "test_files"))) {
		names[name] = true
	}
	delete(names, "")
	return names
}

// orNil is `v or []` for a list read from the state: the value when truthy, else nil.
func orNil(v any) any {
	if !pyjson.Truthy(v) {
		return nil
	}
	return v
}

// OutsideTicket is outside_ticket(cell, failing): true when no failing test is in a file (or, for Go, a package folder)
// this ticket has changed.
func OutsideTicket(cell *Cell, failing []*pyjson.Map) bool {
	mine := OwnFiles(cell)
	for _, item := range failing {
		if file, ok := item.Get("file").(string); ok && file != "" && mine[file] {
			return false
		}
		if item.Get("folder") != nil {
			f := pyjson.PyStr(item.Get("folder"))
			folder := ""
			if f != "." {
				folder = strings.TrimRight(f, "/") + "/"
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

// MoreTime is more_time(limit, last): 3 times the last full run, rounded up to a whole minute, or 3 times the limit when
// no full run is known.
func MoreTime(limit, last any) int64 {
	base := limit
	if f, ok := pyjson.Number(last); ok && f > 0 {
		base = last
	}
	x := pyFloatOf(base)
	value := float64(-floatFloorDiv(-float64(x*3), 60) * 60)
	if math.IsNaN(value) || math.IsInf(value, 0) {
		Raise(&ValueError{Msg: "ValueError: cannot convert float " + pyjson.PyRepr(value) + " to integer"})
	}
	return int64(value)
}

// RunSuiteToPass is run_suite_to_pass(cell, step, task, light): the whole suite, for a step that needs it to pass. A
// failure only in tests outside the ticket's changes is run once more; a pass then is recorded as suspected flaky and
// returned, with `suspected_flaky` on it. task and light may be nil (None).
func RunSuiteToPass(cell *Cell, step string, task, light *pyjson.Map) (*pyjson.Map, error) {
	first, err := RunTests(cell, light)
	if err != nil {
		return nil, err
	}
	if pyjson.Truthy(first.Get("passed")) || pyjson.Equal(first.Get("exit_code"), int64(124)) || EnvironmentFault(first) != "" {
		return first, nil
	}
	output := first.Get("output")
	if !pyjson.Truthy(output) {
		output = ""
	}
	failing := FailingTests(cell, pyjson.PyStr(output))
	if failing == nil || !OutsideTicket(cell, failing) {
		return first, nil
	}
	second, err := RunTests(cell, light)
	if err != nil {
		return nil, err
	}
	if !pyjson.Truthy(second.Get("passed")) {
		second.Set("ran_twice", "The whole suite failed in tests outside this ticket's changes and was run once more; it failed again, so it "+
			"is a real failure.")
		return second, nil
	}
	var id any
	if pyjson.Truthy(task) {
		id = task.Get("id")
	}
	var ranOn any
	if head := pyjson.Strip(Git(cell.Work(), "rev-parse", "HEAD").Stdout); head != "" {
		ranOn = head
	}
	tests := make([]any, 0, len(failing))
	for _, item := range failing {
		kept := pyjson.NewMap()
		for _, k := range []string{"name", "file", "folder"} {
			if item.Get(k) != nil {
				kept.Set(k, key(item, k))
			}
		}
		tests = append(tests, kept)
	}
	entry := pyjson.M("step", step, "task", id, "loop", cell.State.GetOr("loop", int64(0)), "at", NowISO(),
		"command", key(first, "command"), "ran_on", ranOn, "tests", tests,
		"first_run", pyjson.M("passed", false, "exit_code", key(first, "exit_code"), "seconds", key(first, "seconds"),
			"output_tail", lastChars(pyjson.PyStr(key(first, "output_tail")), 1500)),
		"second_run", pyjson.M("passed", true, "exit_code", key(second, "exit_code"), "seconds", key(second, "seconds")))
	withLane(cell, entry)
	RecordFlaky(cell, entry, task)
	second.Set("suspected_flaky", entry)
	return second, nil
}

// appendTo is d.setdefault(k, []).append(item).
func appendTo(d *pyjson.Map, k string, item any) {
	list, ok := d.SetDefault(k, []any{}).([]any)
	if !ok {
		Raise(&ValueError{Msg: "AttributeError: " + k + " is not a list"})
	}
	d.Set(k, append(list, item))
}

// RecordFlaky is record_flaky(cell, entry, task): keep a suspected flaky run in the build state; in a lane also on the
// task, which the join copies into build.json.
func RecordFlaky(cell *Cell, entry, task *pyjson.Map) {
	appendTo(cell.State, "suspected_flaky", entry)
	if task != nil && laneName(cell) != "" {
		appendTo(task, "suspected_flaky", entry)
	}
	Telemetry(cell.Root, "gate.evaluated", "build", func() any {
		return withLane(cell, pyjson.M("gate", "build."+pyjson.PyStr(key(entry, "step")), "outcome", "pass", "reason_code", "suspected-flaky",
			"overridden_by_reason", false, "task", entry.Get("task"), "tests", int64(len(pyList(key(entry, "tests"))))))
	})
}

// FlakyWords is flaky_words(result): one sentence for a step's answer when its suite passed only on the second run.
func FlakyWords(result *pyjson.Map) string {
	entry := result.Get("suspected_flaky")
	if !pyjson.Truthy(entry) {
		return ""
	}
	var names []string
	for _, item := range pyList(key(OrEmpty(entry), "tests")) {
		names = append(names, pyjson.PyStr(key(OrEmpty(item), "name")))
	}
	shown := strings.Join(names[:min(5, len(names))], ", ")
	if len(names) > 5 {
		shown += " and " + strconv.Itoa(len(names)-5) + " more"
	}
	return " The whole suite first failed in tests outside this ticket's changes (" + shown + ") and passed when run once more: recorded as " +
		"suspected flaky for the reviewers."
}

// FlakyReport is flaky_report(cell): every suspected flaky run of this build: the cell's own, and those a lane recorded
// on its tasks.
func FlakyReport(cell *Cell) []any {
	found := []any{}
	seen := map[string]bool{}
	for _, entry := range pyList(cell.State.Get("suspected_flaky")) {
		if m := pyjson.Dict(entry); m != nil {
			found = append(found, m)
			seen[sortedJSON(m)] = true
		}
	}
	for _, task := range pyList(cell.State.Get("tasks")) {
		for _, entry := range pyList(OrEmpty(task).Get("suspected_flaky")) {
			if m := pyjson.Dict(entry); m != nil && !seen[sortedJSON(m)] {
				found = append(found, m)
				seen[sortedJSON(m)] = true
			}
		}
	}
	return found
}

// sortStrings is sorted() of strings, by code point.
func sortStrings(items []string) []string {
	out := append([]string{}, items...)
	sort.Strings(out)
	return out
}
