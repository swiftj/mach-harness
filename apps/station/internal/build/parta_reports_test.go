package build

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"mach/station/internal/pyjson"
)

// The runners' own reports, read as build.py reads them: JUnit XML (pytest, Gradle, Maven), jest's and vitest's JSON, and
// go test's lines.

var junitDocs = []string{
	`<testsuites><testsuite name="s"><testcase classname="tests.test_a.T" name="t" time="0.5" file="tests/test_a.py"/>` +
		`<testcase classname="tests.test_b.T" name="u" time="1.25"/><testcase classname="x.Y" time="2"/></testsuite></testsuites>`,
	`<?xml version="1.0" encoding="utf-8"?>` + "\n" + `<testsuite name="com.example.TestBase" time="3.5"><testcase name="a" time="1"/></testsuite>`,
	`<testsuite name="com.example.Gone" time=" 7 "/>`,
	`<testsuite name="com.example.TestBase$Inner" time="1e-3"></testsuite>`,
	`<testsuites><testsuite name="a.B" time="x"/><testsuite name="a.C" time=""/><testsuite name="a.D"/><testsuite time="4"/></testsuites>`,
	`<testsuite name="outer" time="1"><testsuite name="inner" time="2"><testcase classname="tests.test_a.T" time="0.25"/></testsuite></testsuite>`,
	`not xml at all`, ``, `<a></a><b/>`, `<testsuite>`, `<testsuite name="x" time="1"/>junk`, `<!-- c --><testsuite name="q" time="1"/><!-- d -->`,
	"\xef\xbb\xbf<testsuite name=\"bom\" time=\"1\"/>", `<testsuite name="a" name="b" time="1"/>`, `<testsuite name="&amp;x" time="1"/>`,
	`<testsuite name="&nbsp;" time="1"/>`, `<ns:testsuite xmlns:ns="urn:x" name="n" time="1"/>`,
	`<testsuites xmlns="urn:y"><testsuite name="z" time="1"/></testsuites>`,
	`<testsuite name="t" time="1_0"/>`, `<testsuite name="t" time="inf"/>`,
	`<testcase classname="tests.test_a.T" time="0.5" file="/elsewhere/x.py"/>`,
	`<testsuites><testsuite><testcase classname="tests.sub" time="1" file="tests/../tests/test_a.py"/></testsuite></testsuites>`,
	"<?xml version=\"1.0\" encoding=\"ISO-8859-1\"?><testsuite name=\"caf\xe9\" time=\"1\"/>",
}

func reportProject(t *testing.T) string {
	dir := folderWith(t, map[string]string{"tests/test_a.py": "", "tests/test_b.py": "", "src/test/java/com/example/TestBase.java": "",
		"go.mod": "module example.com/sample\n", "store/s.go": "", "sub/go.mod": "module example.com/sample/sub\n", "sub/q/q.go": "",
		"other/go.mod": "nothing here\n"})
	gitInit(t, dir)
	return dir
}

func TestJunitAndJSONReportsArePythons(t *testing.T) {
	dir := reportProject(t)
	cell := fakeCell(dir, nil, nil)
	var paths []string
	for i, doc := range junitDocs {
		path := filepath.Join(dir, ".reports", "r"+string(rune('a'+i))+".xml")
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(doc), 0o644); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, path)
	}
	var got []any
	for _, path := range paths {
		for _, byCase := range []bool{true, false} {
			times, err := JunitTimes(cell, []string{path}, byCase)
			if err != nil {
				t.Fatal(err)
			}
			got = append(got, mapOrNil(times))
		}
	}
	all, _ := JunitTimes(cell, paths, false)
	got = append(got, mapOrNil(all))
	jsDocs := []string{
		`{"testResults": [{"name": "` + dir + `/tests/test_a.py", "startTime": 1000, "endTime": 1500}, {"name": "tests/test_b.py", "startTime": 1.5, "endTime": 2},` +
			`{"name": "/elsewhere/x.js", "startTime": 0, "endTime": 9}, {"name": "tests/test_a.py", "startTime": 5, "endTime": 4, "perfStats": {"runtime": 300}},` +
			`{"name": "tests/test_b.py", "startTime": true, "endTime": 4, "perfStats": {"runtime": true}}, {"name": 5}, "x", {"name": "q", "perfStats": 5}]}`,
		`{"testResults": {"a": 1}}`, `{"testResults": "abc"}`, `{"testResults": 5}`, `[1]`, `{}`, `{"testResults": []}`,
		`{"testResults": [{"name": "", "startTime": 0, "endTime": 10}]}`,
	}
	for _, doc := range jsDocs {
		var times any = "error"
		if value, err := pyjson.Loads([]byte(doc)); err == nil {
			if m, err := JsReportTimes(cell, value); err == nil {
				times = mapOrNil(m)
			}
		}
		got = append(got, times)
	}
	goOutputs := []string{
		"ok  \texample.com/sample/store\t0.31s\nok  \texample.com/sample/sub/q\t1.5s\nFAIL\texample.com/sample\t2.0s\nok  \tother.org/x\t(cached)\n",
		`{"Action":"pass","Package":"example.com/sample/store","Elapsed":0.4}` + "\n" + `{"Action":"pass","Package":"example.com/sample/store","Test":"T","Elapsed":9}` +
			"\nok  \texample.com/sample/store\t0.31s\n" + `{"Action":"fail","Package":"example.com/sample/sub","Elapsed":true}` + "\n{not json\n",
		"ok  \texample.com/sample/store\t0.31sx\nok\texample.com/sample/store\t0.5s\n", "ok x 1..2s\n", "nothing\n", "ok  \texample.com/sample/store\t0.31sé\n",
		`{"Action":"pass","Elapsed":1}`,
	}
	for _, output := range goOutputs {
		var times any = "error"
		if m, err := GoPackageTimes(cell, output); err == nil {
			times = mapOrNil(m)
		}
		got = append(got, times)
	}
	py := pyAnswer(t, `
cell = FakeCell(data["dir"])
res = []
for path in data["paths"]:
    for by_case in (True, False):
        res.append(build.junit_times(cell, [Path(path)], by_case))
res.append(build.junit_times(cell, [Path(p) for p in data["paths"]], False))
for doc in data["js"]:
    try:
        res.append(build.js_report_times(cell, json.loads(doc)))
    except Exception:
        res.append("error")
for output in data["go"]:
    try:
        res.append(build.go_package_times(cell, output))
    except Exception:
        res.append("error")
out(res)
`, map[string]any{"dir": dir, "paths": paths, "js": jsDocs, "go": goOutputs})
	same(t, "junit_times, js_report_times, go_package_times", got, py)
}

func TestWrittenReportsArePythons(t *testing.T) {
	dir := reportProject(t)
	files := map[string]string{"build/test-results/test/TEST-a.xml": "", "build/test-results/test/TEST-old.xml": "", "mod/build/test-results/x/TEST-b.xml": "",
		"build/other/TEST-c.xml": "", "target/surefire-reports/TEST-d.xml": "", "m/target/surefire-reports/TEST-e.xml": "", "m/target/surefire-reports/x.xml": "",
		".hidden/build/test-results/TEST-f.xml": "", "node_modules/build/test-results/TEST-g.xml": "", "target/surefire-reports/sub/TEST-h.xml": ""}
	for name, text := range files {
		path := filepath.Join(dir, name)
		_ = os.MkdirAll(filepath.Dir(path), 0o755)
		_ = os.WriteFile(path, []byte(text), 0o644)
	}
	old := time.Now().Add(-48 * time.Hour)
	_ = os.Chtimes(filepath.Join(dir, "build/test-results/test/TEST-old.xml"), old, old)
	started := WallClock() - 60
	cell := fakeCell(dir, nil, nil)
	var got []any
	for _, runner := range []string{"gradle", "maven"} {
		found, err := WrittenReports(cell, runner, started)
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, anyStrings(found))
	}
	py := pyAnswer(t, `
cell = FakeCell(data["dir"])
out([[str(p) for p in build.written_reports(cell, runner, data["started"])] for runner in ("gradle", "maven")])
`, map[string]any{"dir": dir, "started": started})
	same(t, "written_reports", got, py)
}

func TestNoteSuiteRunIsPythons(t *testing.T) {
	fixed := time.Date(2026, 12, 4, 10, 30, 0, 0, time.UTC)
	saved := Now
	Now = func() time.Time { return fixed }
	defer func() { Now = saved }()
	dir := reportProject(t)
	xml := `<testsuites><testsuite><testcase classname="tests.test_a.T" time="0.31" file="tests/test_a.py"/><testcase classname="tests.test_b.T" time="0.04"/>` +
		`</testsuite></testsuites>`
	if err := os.WriteFile(filepath.Join(dir, "suite-report.xml"), []byte(xml), 0o644); err != nil {
		t.Fatal(err)
	}
	configs := []string{`{}`, `{"build": {"heavy_tests": ["tests/test_a.py"]}}`, `{"build": {"heavy_tests": "x"}}`, `{"build": {"heavy_tests": ["nothing/*.py"]}}`}
	type run struct {
		result, report, light string
	}
	runs := []run{
		{`{"command": "pytest", "exit_code": 0, "passed": true, "seconds": 1.5, "output": "a\ngenerated xml file: suite-report.xml\nb", "output_tail": "x suite-report.xml"}`,
			`{"runner": "pytest", "path": "` + dir + `/suite-report.xml"}`, `null`},
		{`{"command": "pytest", "exit_code": 124, "passed": false, "seconds": 9, "output": "suite-report.xml", "output_tail": "t"}`,
			`{"runner": "pytest", "path": "` + dir + `/suite-report.xml"}`, `null`},
		{`{"command": "x", "exit_code": 0, "passed": true, "seconds": 2}`, `null`, `{"command": "light"}`},
		{`{"command": "x", "exit_code": 0, "passed": true, "seconds": 2}`, `{"runner": "unittest"}`, `{"command": null}`},
		{`{"command": "x", "exit_code": 0, "passed": true, "seconds": 2, "output": "ok  \texample.com/sample/store\t0.31s"}`, `{"runner": "go"}`, `null`},
		{`{"command": "x", "exit_code": 1, "passed": false, "seconds": 2}`, `{"runner": "jest", "path": "` + dir + `/missing.json"}`, `null`},
	}
	var got []any
	var cases []any
	for _, config := range configs {
		for _, r := range runs {
			cell := fakeCell(dir, mapOf(t, config), pyjson.NewMap())
			result := mapOf(t, r.result)
			report := pyjson.Dict(mustLoads(t, r.report))
			light := pyjson.Dict(mustLoads(t, r.light))
			NoteSuiteRun(cell, result, report, 0, light)
			got = append(got, []any{result, cell.State})
			cases = append(cases, []any{mustLoads(t, config), mustLoads(t, r.result), mustLoads(t, r.report), mustLoads(t, r.light)})
		}
	}
	py := pyAnswer(t, `
build.now = lambda: "2026-12-04T10:30:00+00:00"
res = []
for config, result, report, light in data["cases"]:
    cell = FakeCell(data["dir"], config, {})
    build.note_suite_run(cell, result, report, 0, light)
    res.append([result, cell.state])
out(res)
`, map[string]any{"dir": dir, "cases": cases})
	same(t, "note_suite_run", got, py)
}
