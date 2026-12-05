package suite

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"encoding/xml"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"mach/internal/station/build/core"
	"mach/internal/store"
)

// Each whole run of the test command keeps how long each test file took, read from the runner's own report and never
// from another run (SuiteFileTimes): whole_suite.slowest (the ten slowest files and the run's seconds) and the run's
// Slowest (so the finish's run carries it into build-report.json's tests). Reading a report never fails a run: what
// cannot be read is skipped.

const (
	SlowestKept = 10
	suiteReport = "suite-report" // the runner's report of the last whole run, in the ticket's own folder (.json or .xml)
)

var (
	pytestConfigs = []string{"pytest.ini", "pyproject.toml", "setup.cfg", "tox.ini"}
	goPackageRE   = regexp.MustCompile(`(?m)^(?:ok|FAIL)\s+(\S+)\s+([0-9.]+)s(?:\W|$)`)
)

// ReportPlan is where a whole run's runner writes its own report, when it can: the runner, and the report's path ("" when
// nothing was added to the command).
type ReportPlan struct {
	Runner string
	Path   string
}

// FileTime is one test file's time in a whole run.
type FileTime struct {
	File    string     `json:"file"`
	Seconds float64    `json:"seconds"`
	Rest    store.Rest `json:"-"`
}

// Slowest is a whole run's slowest test files: the run's slowest, and whole_suite.slowest (with At).
type Slowest struct {
	At      string     `json:"at,omitzero"`
	Seconds float64    `json:"seconds"`
	Runner  string     `json:"runner"`
	Files   []FileTime `json:"files"`
	Rest    store.Rest `json:"-"`
}

// SlowestOf is a whole_suite record's slowest, or nil.
func SlowestOf(w *core.WholeSuite) *Slowest {
	if w == nil {
		return nil
	}
	raw, ok := w.Rest["slowest"]
	if !ok {
		return nil
	}
	var sl Slowest
	if raw.Kind() != '{' || store.Unmarshal(raw, &sl) != nil {
		return nil
	}
	return &sl
}

// ReportFlags is the test command with the runner's own report written to the ticket's own folder, when the runner can
// add it without changing what the run prints (beyond the line naming the file, which is taken out again) or its exit
// code; and where that report is.
//
//	jest     --json --outputFile=<file>: the results go to the file, and jest prints what it printed before
//	vitest   --reporter=default --reporter=json --outputFile.json=<file>: only when no vitest or vite config names its own reporters
//	pytest   --junitxml=<file>: only when the project's pytest settings say nothing of junit
//	Gradle, Maven: nothing added; the XML reports they write anyway are read. go test: its own lines. unittest: nothing per file.
//
// 0.38.1: build.py report_flags.
func (s *Suite) ReportFlags(command string) (string, *ReportPlan) {
	found := s.SuiteRunnerOf(command)
	base := filepath.Join(s.B.Root(), suiteReport)
	if s.B.Kind == core.LaneBuild {
		base = filepath.Join(s.B.Root(), suiteReport+"-"+s.B.LaneName)
	}
	plan := &ReportPlan{Runner: found.Runner}
	_, words := commandWords(command)
	if words == nil {
		return command, plan
	}
	anyWord := func(test func(string) bool) bool { return slices.ContainsFunc(words, test) }
	switch found.Runner {
	case "jest":
		if !anyWord(func(w string) bool { return strings.HasPrefix(w, "--json") || strings.HasPrefix(w, "--outputFile") }) {
			plan.Path = base + ".json"
			return appended(command, found.Via, []string{"--json", "--outputFile=" + plan.Path}), plan
		}
	case "vitest":
		own := slices.ContainsFunc(s.jsConfigTexts([]string{"vitest.config", "vite.config", "vitest.workspace"}), func(t string) bool {
			return strings.Contains(t, "reporters") || strings.Contains(t, "outputFile")
		})
		if !own && !anyWord(func(w string) bool { return strings.HasPrefix(w, "--reporter") || strings.HasPrefix(w, "--outputFile") }) {
			plan.Path = base + ".json"
			return appended(command, found.Via, []string{"--reporter=default", "--reporter=json", "--outputFile.json=" + plan.Path}), plan
		}
	case "pytest":
		own := slices.ContainsFunc(pytestConfigs, func(name string) bool {
			text, _ := s.readText(name)
			return strings.Contains(text, "junit")
		})
		if !own && !anyWord(func(w string) bool { return strings.Contains(w, "junit") }) {
			plan.Path = base + ".xml"
			return appended(command, "", []string{"--junitxml=" + plan.Path}), plan
		}
	}
	return command, plan
}

// reportsBefore is, for Gradle and Maven, each XML report already in the working copy and when it was written, so the
// run's own reports are told from older ones.
func (s *Suite) reportsBefore(report *ReportPlan) map[string]time.Time {
	if report == nil || report.Runner != "gradle" && report.Runner != "maven" {
		return nil
	}
	return s.xmlReports(report.Runner, nil)
}

// xmlReports are the XML reports Gradle (build/test-results/**/TEST-*.xml) or Maven (target/surefire-reports/TEST-*.xml)
// left in the working copy; with before, only those this run wrote.
func (s *Suite) xmlReports(runner string, before map[string]time.Time) map[string]time.Time {
	found := map[string]time.Time{}
	root := s.B.Work()
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if p != root && (strings.HasPrefix(d.Name(), ".") || d.Name() == "node_modules") {
				return filepath.SkipDir
			}
			return nil
		}
		rel, _ := filepath.Rel(root, filepath.Dir(p))
		parts := strings.Split(filepath.ToSlash(rel), "/")
		wanted := slices.Contains(parts, "test-results") && slices.Contains(parts, "build")
		if runner == "maven" {
			wanted = len(parts) >= 2 && parts[len(parts)-2] == "target" && parts[len(parts)-1] == "surefire-reports"
		}
		name := d.Name()
		if !wanted || !strings.HasPrefix(name, "TEST-") || !strings.HasSuffix(name, ".xml") {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		if before != nil {
			if was, had := before[p]; had && !info.ModTime().After(was) {
				return nil
			}
		}
		found[p] = info.ModTime()
		return nil
	})
	return found
}

// noteSuiteRun, after a whole run: the line naming the report file is taken out of what it printed; each test file's
// time is kept (whole_suite.slowest and the run's Slowest) for a run of the test command; and, with build.heavy_tests
// set, the heavy tier's time (whole_suite.heavy). Never fails the run. 0.38.1: build.py note_suite_run.
func (s *Suite) noteSuiteRun(run *Run, report *ReportPlan, before map[string]time.Time, light *Light) {
	if report != nil && report.Path != "" {
		name := filepath.Base(report.Path)
		drop := func(text string) string {
			if !strings.Contains(text, name) {
				return text
			}
			var kept []string
			for _, line := range strings.Split(text, "\n") {
				if !strings.Contains(line, name) {
					kept = append(kept, line)
				}
			}
			return strings.Join(kept, "\n")
		}
		run.Output, run.OutputTail = drop(run.Output), drop(run.OutputTail)
	}
	if run.TimedOut() {
		return
	}
	lighter := light != nil && light.Command != nil
	var times map[string]float64
	if !lighter && report != nil {
		times = s.SuiteFileTimes(report, run.Output, before)
	}
	if len(times) > 0 {
		names := sortedKeys(times)
		slices.SortStableFunc(names, func(a, b string) int {
			switch {
			case times[a] > times[b]:
				return -1
			case times[a] < times[b]:
				return 1
			}
			return strings.Compare(a, b)
		})
		var files []FileTime
		for _, n := range names[:min(SlowestKept, len(names))] {
			files = append(files, FileTime{File: n, Seconds: core.Round1(times[n])})
		}
		run.Slowest = &Slowest{Seconds: run.Seconds, Runner: report.Runner, Files: files}
		kept := *run.Slowest
		kept.At = s.B.Stamp()
		w := s.B.Record.Whole()
		if w.Rest == nil {
			w.Rest = store.Rest{}
		}
		w.Rest["slowest"] = core.Raw(kept)
	}
	entries, _ := s.HeavyEntries()
	if len(entries) == 0 {
		return
	}
	h := s.heavy()
	defer s.saveHeavy(h)
	took := run.Seconds
	if lighter {
		h.LightSeconds = &took
		return
	}
	h.FullSeconds = &took
	if len(times) > 0 {
		heavy := heavyFiles(entries, s.trackedFiles())
		sum := 0.0
		for name, secs := range times {
			if slices.Contains(heavy, name) {
				sum += secs
			}
		}
		sum = core.Round1(sum)
		h.LastSeconds, h.LastRunSeconds = &sum, &took
	}
}

// SuiteFileTimes is how long each test file took in a run, by path in the working copy, from the runner's own report;
// nil when it gives none. 0.38.1: build.py suite_file_times.
func (s *Suite) SuiteFileTimes(report *ReportPlan, output string, before map[string]time.Time) map[string]float64 {
	switch report.Runner {
	case "jest", "vitest":
		if report.Path == "" {
			return nil
		}
		data, err := os.ReadFile(report.Path)
		if err != nil {
			return nil
		}
		return s.jsReportTimes(data)
	case "pytest":
		if report.Path == "" {
			return nil
		}
		return s.junitTimes([]string{report.Path}, true)
	case "gradle", "maven":
		if before == nil {
			before = map[string]time.Time{}
		}
		return s.junitTimes(sortedKeys(s.xmlReports(report.Runner, before)), false)
	case "go":
		return s.goPackageTimes(output)
	}
	return nil
}

// realPath is a path with its symlinks resolved, as far as it exists.
func realPath(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	if r, err := filepath.EvalSymlinks(filepath.Dir(p)); err == nil {
		return filepath.Join(r, filepath.Base(p))
	}
	return filepath.Clean(p)
}

// checkoutRelative is a path a runner printed (absolute, or relative to the working copy) relative to the working
// copy; "" outside it.
func (s *Suite) checkoutRelative(name string) string {
	root := realPath(s.B.Work())
	full := name
	if !filepath.IsAbs(name) {
		full = filepath.Join(root, name)
	}
	full = realPath(full)
	if full == root {
		return "."
	}
	if !strings.HasPrefix(full, root+string(filepath.Separator)) {
		return ""
	}
	rel, err := filepath.Rel(root, full)
	if err != nil {
		return ""
	}
	return filepath.ToSlash(rel)
}

// jsReportTimes reads jest's and vitest's JSON report: testResults[].name (the file) with its startTime and endTime in
// milliseconds.
func (s *Suite) jsReportTimes(data []byte) map[string]float64 {
	var report struct {
		TestResults []jsontext.Value `json:"testResults"`
	}
	if json.Unmarshal(data, &report) != nil {
		return nil
	}
	times := map[string]float64{}
	for _, raw := range report.TestResults {
		var item struct {
			Name      *string  `json:"name"`
			StartTime *float64 `json:"startTime"`
			EndTime   *float64 `json:"endTime"`
			PerfStats struct {
				Runtime *float64 `json:"runtime"`
			} `json:"perfStats"`
		}
		if raw.Kind() != '{' || json.Unmarshal(raw, &item) != nil || item.Name == nil {
			continue
		}
		var start, end float64
		if item.StartTime != nil && item.EndTime != nil && *item.EndTime >= *item.StartTime {
			start, end = *item.StartTime, *item.EndTime
		} else if item.PerfStats.Runtime != nil {
			start, end = 0, *item.PerfStats.Runtime
		} else {
			continue
		}
		if name := s.checkoutRelative(*item.Name); name != "" {
			times[name] += (end - start) / 1000
		}
	}
	if len(times) == 0 {
		return nil
	}
	return times
}

// xmlNode is any element of a JUnit XML report.
type xmlNode struct {
	XMLName xml.Name
	Attrs   []xml.Attr `xml:",any,attr"`
	Nodes   []xmlNode  `xml:",any"`
}

func (n *xmlNode) attr(name string) (string, bool) {
	for _, a := range n.Attrs {
		if a.Name.Local == name {
			return a.Value, true
		}
	}
	return "", false
}

// iter is every element at or below n with this name, in document order.
func (n *xmlNode) iter(name string, out []*xmlNode) []*xmlNode {
	if n.XMLName.Local == name {
		out = append(out, n)
	}
	for i := range n.Nodes {
		out = n.Nodes[i].iter(name, out)
	}
	return out
}

// fileOfName is the committed file a dotted name comes from: a JVM class (com.x.FooTest, its inner classes too) or a
// pytest class name (tests.test_a.TestX): the longest leading part of the name that is a file's path, with one of
// these endings.
func fileOfName(listed []string, dotted string, endings []string) string {
	parts := strings.Split(strings.SplitN(dotted, "$", 2)[0], ".")
	for size := len(parts); size > 0; size-- {
		stem := strings.Join(parts[:size], "/")
		for _, name := range listed {
			for _, e := range endings {
				if name == stem+e || strings.HasSuffix(name, "/"+stem+e) {
					return name
				}
			}
		}
	}
	return ""
}

// junitTimes reads JUnit XML reports. pytest's (byCase): each testcase's time, by its file attribute or its class name;
// Gradle's and Maven's: each testsuite's time, by its class.
func (s *Suite) junitTimes(paths []string, byCase bool) map[string]float64 {
	var listed []string
	listedOnce := false
	times := map[string]float64{}
	for _, p := range paths {
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var root xmlNode
		if xml.Unmarshal(data, &root) != nil {
			continue
		}
		suites := []*xmlNode{&root}
		if root.XMLName.Local != "testsuite" {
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
			t, _ := item.attr("time")
			secs, err := strconv.ParseFloat(strings.TrimSpace(t), 64)
			if err != nil {
				continue
			}
			name := ""
			if file, ok := item.attr("file"); byCase && ok && file != "" {
				name = s.checkoutRelative(file)
			}
			if name == "" {
				if !listedOnce {
					listed, listedOnce = s.trackedFiles(), true
				}
				key := "name"
				endings := []string{".java", ".kt", ".groovy", ".scala"}
				if byCase {
					key, endings = "classname", []string{".py"}
				}
				dotted, _ := item.attr(key)
				name = fileOfName(listed, dotted, endings)
				if name == "" && !byCase {
					name = dotted
				}
			}
			if name != "" {
				times[name] += secs
			}
		}
	}
	if len(times) == 0 {
		return nil
	}
	return times
}

// goPackageTimes reads go test's own lines (ok <package> 0.12s, or go test -json's package pass and fail events): each
// package as its folder in the working copy when its module is here, else as its import path.
func (s *Suite) goPackageTimes(output string) map[string]float64 {
	found := map[string]float64{}
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "{") {
			continue
		}
		var event struct {
			Action  string   `json:"Action"`
			Test    string   `json:"Test"`
			Package string   `json:"Package"`
			Elapsed *float64 `json:"Elapsed"`
		}
		if json.Unmarshal([]byte(line), &event) == nil && (event.Action == "pass" || event.Action == "fail") && event.Test == "" && event.Elapsed != nil {
			found[event.Package] = *event.Elapsed
		}
	}
	for _, m := range goPackageRE.FindAllStringSubmatch(output, -1) {
		if _, had := found[m[1]]; !had {
			if secs, err := strconv.ParseFloat(m[2], 64); err == nil {
				found[m[1]] = secs
			}
		}
	}
	if len(found) == 0 {
		return nil
	}
	modules := map[string]string{}
	for _, name := range s.trackedFiles() {
		if path.Base(name) != "go.mod" {
			continue
		}
		text, _ := s.readText(name)
		if m := moduleLineRE.FindStringSubmatch(text); m != nil {
			folder := path.Dir(name)
			if folder == "." {
				folder = ""
			}
			modules[m[1]] = folder
		}
	}
	times := map[string]float64{}
	for pkg, secs := range found {
		module := ""
		for m := range modules {
			if (pkg == m || strings.HasPrefix(pkg, m+"/")) && len(m) > len(module) {
				module = m
			}
		}
		name := pkg
		if module != "" {
			var parts []string
			for _, p := range []string{modules[module], strings.Trim(pkg[len(module):], "/")} {
				if p != "" {
					parts = append(parts, p)
				}
			}
			if name = strings.Join(parts, "/"); name == "" {
				name = "."
			}
		}
		times[name] = secs
	}
	return times
}
