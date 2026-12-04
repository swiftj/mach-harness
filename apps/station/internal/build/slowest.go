package build

// build.py's "the heavy tier and each test file's time (0.50.0)", second half: the runner's own report added to a whole run
// (report_flags), and each test file's time read from it (note_suite_run to go_package_times). Reading a report never fails
// a run: what cannot be read is skipped.

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"encoding/xml"

	"mach/station/internal/pyjson"
)

// GoPackageLineRe is GO_PACKAGE_LINE_RE, r"^(?:ok|FAIL)\s+(\S+)\s+([0-9.]+)s\b" (MULTILINE): its \b (Unicode) is the
// character after the "s", not a word character, or the text's end. Taking that character into the match changes no later
// match, which starts a line.
var GoPackageLineRe = regexp.MustCompile(`(?m)^(?:ok|FAIL)` + S + `+(` + notS + `+)` + S + `+([0-9.]+)s(?:[^` + pyjson.WordClass + `]|\z)`)

// ReportFlags is report_flags(cell, command): the test command with the runner's own report written to the ticket's own
// folder, when the runner can add it without changing what the run prints or its exit code; and where that report is:
// {"runner": .., "path": ..}.
func ReportFlags(cell *Cell, command string) (string, *pyjson.Map) {
	found := SuiteRunner(cell, command)
	var runner any
	if found.Runner != "" {
		runner = found.Runner
	}
	folder := pyjson.Join(cell.Root, SuiteReport)
	if laneName(cell) != "" {
		folder = pyjson.Join(cell.Root, SuiteReport+"-"+laneName(cell))
	}
	plan := pyjson.M("runner", runner)
	words, err := pyjson.ShlexSplit(command)
	if err != nil {
		return command, plan
	}
	anyWord := func(test func(string) bool) bool {
		for _, word := range words {
			if test(word) {
				return true
			}
		}
		return false
	}
	switch found.Runner {
	case "jest":
		if !anyWord(func(w string) bool { return strings.HasPrefix(w, "--json") || strings.HasPrefix(w, "--outputFile") }) {
			path := pyjson.Path(folder + ".json")
			plan.Set("path", path)
			return Appended(command, found.Via, []string{"--json", "--outputFile=" + path}), plan
		}
	case "vitest":
		if !anyWord(func(w string) bool { return strings.HasPrefix(w, "--reporter") || strings.HasPrefix(w, "--outputFile") }) {
			own := false
			for _, text := range JsConfigTexts(cell, JsConfigs[:3]) {
				if strings.Contains(text, "reporters") || strings.Contains(text, "outputFile") {
					own = true
					break
				}
			}
			if !own {
				path := pyjson.Path(folder + ".json")
				plan.Set("path", path)
				return Appended(command, found.Via, []string{"--reporter=default", "--reporter=json", "--outputFile.json=" + path}), plan
			}
		}
	case "pytest":
		if !anyWord(func(w string) bool { return strings.Contains(w, "junit") }) {
			own := false
			for _, name := range PytestConfigs {
				if !pyjson.IsFile(pyjson.Join(cell.Work(), name)) {
					continue
				}
				text, _ := ReadText(cell, name)
				if strings.Contains(text, "junit") {
					own = true
					break
				}
			}
			if !own {
				path := pyjson.Path(folder + ".xml")
				plan.Set("path", path)
				return Appended(command, "", []string{"--junitxml=" + path}), plan
			}
		}
	}
	return command, plan
}

// NoteSuiteRun is note_suite_run(cell, result, report, started, light): after a whole run, the line naming the report
// file taken out of what it printed; each test file's time kept for a run of the test command; and, with
// build.heavy_tests set, the heavy tier's time. Never fails the run. report and light may be nil (None).
func NoteSuiteRun(cell *Cell, result, report *pyjson.Map, started float64, light *pyjson.Map) {
	_ = Catch(func() error { // except Exception: a record of time; never in the way of the run
		if report != nil && pyjson.Truthy(report.Get("path")) {
			name := pathName(pyjson.PyStr(report.Get("path")))
			for _, k := range []string{"output", "output_tail"} {
				if text, ok := result.Get(k).(string); ok && strings.Contains(text, name) {
					var kept []string
					for _, line := range strings.Split(text, "\n") {
						if !strings.Contains(line, name) {
							kept = append(kept, line)
						}
					}
					result.Set(k, strings.Join(kept, "\n"))
				}
			}
		}
		if pyjson.Equal(result.Get("exit_code"), int64(124)) {
			return nil
		}
		lighter := false
		if light != nil {
			_, lighter = light.Get("command").(string)
		}
		var times *pyjson.Map
		if !lighter && report != nil {
			output := result.Get("output")
			if !pyjson.Truthy(output) {
				output = ""
			}
			times = SuiteFileTimes(cell, report, pyjson.PyStr(output), started)
		}
		if times.Len() > 0 {
			names := times.Keys()
			sort.SliceStable(names, func(a, b int) bool {
				x, y := times.Get(names[a]).(float64), times.Get(names[b]).(float64)
				if -x != -y {
					return -x < -y
				}
				return names[a] < names[b]
			})
			files := []any{}
			for _, name := range names[:min(SlowestKept, len(names))] {
				files = append(files, pyjson.M("file", name, "seconds", pyjson.Round(times.Get(name).(float64), 1)))
			}
			slowest := pyjson.M("seconds", result.Get("seconds"), "runner", report.Get("runner"), "files", files)
			result.Set("slowest", slowest)
			WholeSuiteRecord(cell).Set("slowest", pyjson.M("at", NowISO()).Update(slowest))
		}
		entries, _ := HeavyEntries(cell)
		if len(entries) == 0 {
			return nil
		}
		record := HeavyRecord(cell)
		if lighter {
			record.Set("light_seconds", result.Get("seconds"))
			return nil
		}
		record.Set("full_seconds", result.Get("seconds"))
		if times.Len() > 0 {
			files := heavyFileSet(HeavyFiles(cell, entries, nil))
			var total any = int64(0) // sum() starts at the int 0
			for _, name := range times.Keys() {
				if files[name] {
					total = pyAdd(total, times.Get(name))
				}
			}
			record.Set("last_seconds", pyRound1(total))
			record.Set("last_run_seconds", result.Get("seconds"))
		}
		return nil
	})
}

// SuiteFileTimes is suite_file_times(cell, report, output, started): how long each test file took in this run, by path in
// the checkout (float seconds, in the order first met), from the runner's own report; nil (None) when it gives none.
func SuiteFileTimes(cell *Cell, report *pyjson.Map, output string, started float64) *pyjson.Map {
	var times *pyjson.Map
	err := Catch(func() error { // an unreadable report is skipped
		runner := report.Get("runner")
		path := ""
		if pyjson.Truthy(report.Get("path")) {
			path = pyjson.PyStr(key(report, "path"))
		}
		var err error
		switch {
		case (pyjson.Equal(runner, "jest") || pyjson.Equal(runner, "vitest")) && path != "":
			text, rerr := pyjson.ReadText(path)
			if rerr != nil {
				return rerr
			}
			data, rerr := pyjson.Loads([]byte(text))
			if rerr != nil {
				return rerr
			}
			times, err = JsReportTimes(cell, data)
		case pyjson.Equal(runner, "pytest") && path != "":
			times, err = JunitTimes(cell, []string{path}, true)
		case pyjson.Equal(runner, "gradle") || pyjson.Equal(runner, "maven"):
			var paths []string
			if paths, err = WrittenReports(cell, pyjson.PyStr(runner), started); err == nil {
				times, err = JunitTimes(cell, paths, false)
			}
		case pyjson.Equal(runner, "go"):
			times, err = GoPackageTimes(cell, output)
		}
		return err
	})
	if err != nil {
		return nil
	}
	return times
}

// CheckoutRelative is checkout_relative(cell, name): a path a runner printed (absolute, or relative to the checkout) as a
// path relative to the checkout; "" (None) outside it.
func CheckoutRelative(cell *Cell, name string) string {
	root := pyjson.Realpath(cell.Work())
	joined := name
	if !strings.HasPrefix(name, "/") {
		joined = strings.TrimSuffix(root, "/") + "/" + name
	}
	full := pyjson.Realpath(joined)
	if full == root {
		return "."
	}
	if strings.HasPrefix(full, root+"/") {
		rel, err := filepath.Rel(root, full)
		if err != nil {
			return ""
		}
		return rel
	}
	return ""
}

// timesAdd is times[name] = times.get(name, 0.0) + seconds.
func timesAdd(times *pyjson.Map, name string, seconds float64) {
	before, _ := times.GetOr(name, 0.0).(float64)
	times.Set(name, float64(before+seconds))
}

// JsReportTimes is js_report_times(cell, data): jest's and vitest's JSON report: testResults[].name (the file) with its
// startTime and endTime in milliseconds. The error is the TypeError Python meets on a testResults it cannot iterate.
func JsReportTimes(cell *Cell, data any) (*pyjson.Map, error) {
	times := pyjson.NewMap()
	var items []any
	if m := pyjson.Dict(data); m != nil {
		switch x := m.Get("testResults").(type) {
		case nil, []any, *pyjson.Map, string:
			items = pyList(x)
		default:
			if pyjson.Truthy(x) {
				return nil, &ValueError{Msg: "TypeError: testResults is not iterable"}
			}
		}
	}
	for _, raw := range items {
		item := pyjson.Dict(raw)
		if item == nil {
			continue
		}
		name, ok := item.Get("name").(string)
		if !ok {
			continue
		}
		start, end := item.Get("startTime"), item.Get("endTime")
		s, okStart := pyjson.Number(start)
		e, okEnd := pyjson.Number(end)
		if !okStart || !okEnd || e < s {
			var runtime any
			if stats := pyjson.Dict(item.Get("perfStats")); stats != nil {
				runtime = stats.Get("runtime")
			}
			if !isNum(runtime) {
				continue
			}
			start, end = int64(0), runtime
		}
		var span float64
		a, aInt := pyNum(start).(int64)
		b, bInt := pyNum(end).(int64)
		if aInt && bInt {
			span = float64(b - a)
		} else {
			fa, _ := numOf(start)
			fb, _ := numOf(end)
			span = float64(fb - fa)
		}
		if rel := CheckoutRelative(cell, name); rel != "" {
			timesAdd(times, rel, span/1000.0)
		}
	}
	if times.Len() == 0 {
		return nil, nil
	}
	return times, nil
}

// WrittenReports is written_reports(cell, runner, started): the XML reports Gradle (build/test-results/**/TEST-*.xml) or
// Maven (target/surefire-reports/TEST-*.xml) wrote during this run, in os.walk's order (the folders' own order, not
// sorted). A report that cannot be looked at is the OSError Python meets.
func WrittenReports(cell *Cell, runner string, started float64) ([]string, error) {
	var found []string
	work := cell.Work()
	var walk func(folder string, parts []string) error
	walk = func(folder string, parts []string) error {
		dir, err := os.Open(folder)
		if err != nil {
			return nil // os.walk skips a folder it cannot list
		}
		names, err := dir.Readdirnames(-1)
		dir.Close()
		if err != nil {
			return nil
		}
		var dirs, files []string
		for _, name := range names {
			if info, err := os.Stat(pyjson.Join(folder, name)); err == nil && info.IsDir() {
				dirs = append(dirs, name)
			} else {
				files = append(files, name)
			}
		}
		var kept []string
		for _, name := range dirs {
			if !strings.HasPrefix(name, ".") && name != "node_modules" {
				kept = append(kept, name)
			}
		}
		wanted := false
		if runner == "gradle" {
			wanted = inList(parts, "test-results") && inList(parts, "build")
		} else {
			wanted = len(parts) >= 2 && parts[len(parts)-2] == "target" && parts[len(parts)-1] == "surefire-reports"
		}
		if wanted {
			for _, name := range files {
				path := pyjson.Join(folder, name)
				if !strings.HasPrefix(name, "TEST-") || !strings.HasSuffix(name, ".xml") {
					continue
				}
				info, err := os.Stat(path)
				if err != nil {
					return err
				}
				mtime := float64(info.ModTime().Unix()) + float64(info.ModTime().Nanosecond())*1e-9
				if mtime >= started-1 {
					found = append(found, path)
				}
			}
		}
		for _, name := range kept {
			path := pyjson.Join(folder, name)
			if info, err := os.Lstat(path); err == nil && info.Mode()&os.ModeSymlink != 0 {
				continue // followlinks=False
			}
			if err := walk(path, append(append([]string{}, parts...), name)); err != nil {
				return err
			}
		}
		return nil
	}
	if err := walk(work, nil); err != nil {
		return nil, err
	}
	return found, nil
}

// FileOfName is file_of_name(listed, dotted, endings): the committed file a dotted name comes from; "" for None.
func FileOfName(listed []string, dotted string, endings []string) string {
	parts := strings.Split(strings.Split(dotted, "$")[0], ".")
	for size := len(parts); size > 0; size-- {
		stem := strings.Join(parts[:size], "/")
		for _, name := range listed {
			for _, ending := range endings {
				if name == stem+ending || strings.HasSuffix(name, "/"+stem+ending) {
					return name
				}
			}
		}
	}
	return ""
}

// xmlElement is an ElementTree element: its tag ("{namespace}name" for a namespaced one), its attributes and children.
type xmlElement struct {
	tag      string
	attrs    map[string]string
	children []*xmlElement
}

// iter is Element.iter(tag): this element and every one below it, in document order, with that tag.
func (e *xmlElement) iter(tag string, out []*xmlElement) []*xmlElement {
	if e.tag == tag {
		out = append(out, e)
	}
	for _, child := range e.children {
		out = child.iter(tag, out)
	}
	return out
}

// errXML is ElementTree.ParseError.
var errXML = errors.New("xml.etree.ElementTree.ParseError")

func xmlName(name xml.Name) string {
	if name.Space != "" {
		return "{" + name.Space + "}" + name.Local
	}
	return name.Local
}

// parseXML is ElementTree.parse(path).getroot(): errXML where expat refuses the document (not well formed, no element, or
// anything but space, comments and processing instructions outside the one root).
func parseXML(data []byte) (*xmlElement, error) {
	decoder := xml.NewDecoder(bytes.NewReader(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))))
	decoder.Strict = true
	decoder.CharsetReader = func(label string, input io.Reader) (io.Reader, error) {
		switch strings.ToLower(label) {
		case "utf-8", "utf8", "us-ascii", "ascii":
			return input, nil
		case "iso-8859-1", "latin-1", "latin1":
			raw, err := io.ReadAll(input)
			if err != nil {
				return nil, err
			}
			var b strings.Builder
			for _, c := range raw {
				b.WriteRune(rune(c))
			}
			return strings.NewReader(b.String()), nil
		}
		return nil, errXML
	}
	var root *xmlElement
	var stack []*xmlElement
	closed := false
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, errXML
		}
		switch t := token.(type) {
		case xml.StartElement:
			if closed {
				return nil, errXML // junk after document element
			}
			element := &xmlElement{tag: xmlName(t.Name), attrs: map[string]string{}}
			for _, attr := range t.Attr {
				if attr.Name.Space == "xmlns" || (attr.Name.Space == "" && attr.Name.Local == "xmlns") {
					continue
				}
				name := xmlName(attr.Name)
				if _, dup := element.attrs[name]; dup {
					return nil, errXML
				}
				element.attrs[name] = attr.Value
			}
			if len(stack) == 0 {
				root = element
			} else {
				parent := stack[len(stack)-1]
				parent.children = append(parent.children, element)
			}
			stack = append(stack, element)
		case xml.EndElement:
			stack = stack[:len(stack)-1]
			if len(stack) == 0 {
				closed = true
			}
		case xml.CharData:
			if len(stack) == 0 && len(bytes.TrimLeft(t, " \t\r\n")) > 0 {
				return nil, errXML
			}
		}
	}
	if root == nil || !closed {
		return nil, errXML
	}
	return root, nil
}

// JunitTimes is junit_times(cell, paths, by_case): JUnit XML reports. pytest's (by_case): each testcase's time, by its
// file attribute or its class name; Gradle's and Maven's: each testsuite's time, by its class.
func JunitTimes(cell *Cell, paths []string, byCase bool) (*pyjson.Map, error) {
	var listed []string
	listedRead := false
	times := pyjson.NewMap()
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		root, err := parseXML(data)
		if err != nil {
			continue
		}
		suites := []*xmlElement{root}
		if root.tag != "testsuite" {
			suites = root.iter("testsuite", nil)
		}
		items := suites
		if byCase {
			items = nil
			for _, suite := range suites {
				items = suite.iter("testcase", items)
			}
		}
		for _, item := range items {
			seconds, ok := pyFloat(item.attrs["time"])
			if !ok {
				continue
			}
			name := ""
			if byCase && item.attrs["file"] != "" {
				name = CheckoutRelative(cell, item.attrs["file"])
			}
			if name == "" {
				if !listedRead {
					listed, listedRead = TrackedFiles(cell), true
				}
				dotted := item.attrs["name"]
				endings := []string{".java", ".kt", ".groovy", ".scala"}
				if byCase {
					dotted, endings = item.attrs["classname"], []string{".py"}
				}
				name = FileOfName(listed, dotted, endings)
				if name == "" && !byCase {
					name = dotted
				}
			}
			if name != "" {
				timesAdd(times, name, seconds)
			}
		}
	}
	if times.Len() == 0 {
		return nil, nil
	}
	return times, nil
}

// GoPackageTimes is go_package_times(cell, output): go test's own lines (`ok <package> 0.12s`, or `go test -json`'s
// package pass and fail events), each package as its folder in the checkout when its module is here. The error is the
// ValueError float() raises on a time it cannot read.
func GoPackageTimes(cell *Cell, output string) (*pyjson.Map, error) {
	found := pyjson.NewMap()
	for _, line := range pyjson.Splitlines(output) {
		line = pyjson.Strip(line)
		if !strings.HasPrefix(line, "{") {
			continue
		}
		value, err := pyjson.Loads([]byte(line))
		if err != nil {
			continue
		}
		event := pyjson.Dict(value)
		if event == nil {
			continue
		}
		action := event.Get("Action")
		if (pyjson.Equal(action, "pass") || pyjson.Equal(action, "fail")) && !pyjson.Truthy(event.Get("Test")) && isNum(event.Get("Elapsed")) {
			elapsed, _ := numOf(event.Get("Elapsed"))
			found.Set(pyjson.PyStr(event.Get("Package")), elapsed)
		}
	}
	for _, m := range GoPackageLineRe.FindAllStringSubmatch(output, -1) {
		seconds, ok := pyFloat(m[2])
		if !ok {
			return nil, &ValueError{Msg: "ValueError: could not convert string to float: " + pyjson.PyRepr(m[2])}
		}
		if !found.Has(m[1]) {
			found.Set(m[1], seconds)
		}
	}
	if found.Len() == 0 {
		return nil, nil
	}
	modules := pyjson.NewMap()
	for _, name := range TrackedFiles(cell) {
		if pathName(name) != "go.mod" {
			continue
		}
		text, _ := ReadText(cell, name)
		if declared := goModuleRe.FindStringSubmatch(text); declared != nil {
			folder := pathParent(name)
			if folder == "." {
				folder = ""
			}
			modules.Set(declared[1], folder)
		}
	}
	times := pyjson.NewMap()
	for _, pkg := range found.Keys() {
		module, best := "", -1
		for _, m := range modules.Keys() {
			if (pkg == m || strings.HasPrefix(pkg, m+"/")) && len([]rune(m)) > best {
				module, best = m, len([]rune(m))
			}
		}
		name := pkg
		if best >= 0 {
			var parts []string
			for _, part := range []string{modules.Get(module).(string), strings.Trim(pkg[len(module):], "/")} {
				if part != "" {
					parts = append(parts, part)
				}
			}
			name = strings.Join(parts, "/")
			if name == "" {
				name = "."
			}
		}
		times.Set(name, found.Get(pkg))
	}
	return times, nil
}
