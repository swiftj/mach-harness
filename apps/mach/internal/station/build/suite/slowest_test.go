package suite

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"mach/internal/station/build/core"
)

// 0.38.1: test_slow_tests.py RunnerReportTest (the report flags each runner takes, and those it is left without).
func TestReportFlags(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	s := fakeIn(t, dir, &core.Record{})
	root := s.B.Root()
	for command, want := range map[string]string{
		"jest":                                  "jest --json --outputFile=" + filepath.Join(root, "suite-report.json"),
		"npx vitest run":                        "npx vitest run --reporter=default --reporter=json --outputFile.json=" + filepath.Join(root, "suite-report.json"),
		"pytest -q":                             "pytest -q --junitxml=" + filepath.Join(root, "suite-report.xml"),
		"jest --json":                           "jest --json",
		"python3 -m unittest discover -s tests": "python3 -m unittest discover -s tests",
		"go test ./...":                         "go test ./...",
	} {
		got, plan := s.ReportFlags(command)
		if got != want {
			t.Errorf("%s: %q, want %q", command, got, want)
		}
		if (plan.Path != "") != (got != command) {
			t.Errorf("%s: plan %+v", command, plan)
		}
	}
	put(t, dir, map[string]string{"vitest.config.ts": "export default { test: { reporters: ['verbose'] } };\n", "pytest.ini": "[pytest]\njunit_family = xunit2\n"})
	for _, command := range []string{"npx vitest run", "pytest -q"} {
		if got, _ := s.ReportFlags(command); got != command {
			t.Errorf("%s with its own reporters is left as it is: %q", command, got)
		}
	}
}

// pytest's report, written by a stand-in pytest: the slowest files kept, the line naming the report taken out.
func TestAWholeRunKeepsItsSlowestFiles(t *testing.T) {
	p, s := building(t)
	p.Program("pytest", `for a in "$@"; do case "$a" in --junitxml=*) out="${a#--junitxml=}";; esac; done
echo "Ran 1 test"
if [ -n "$out" ]; then
  printf '<?xml version="1.0"?><testsuites><testsuite name="pytest"><testcase classname="tests.test_invite.T" name="a" time="0.3"/><testcase classname="tests.test_base.B" name="b" time="1.5"/><testcase file="tests/test_base.py" classname="x" name="c" time="0.5"/></testsuite></testsuites>' > "$out"
  echo "- generated xml file: $out -"
fi`)
	s = open(t, p)
	s.B.Record.TestCmd = ptr("pytest -q")
	configure(t, p, s, `{"build": {"heavy_tests": ["tests/test_base.py"]}}`)
	run, err := s.RunTests(nil)
	if err != nil {
		t.Fatal(err)
	}
	if run.Command != "pytest -q" || strings.Contains(run.Output, "generated xml file") || !strings.Contains(run.Output, "Ran 1 test") {
		t.Fatalf("what the run printed is what it printed without the report: %+v", run)
	}
	want := []FileTime{{File: "tests/test_base.py", Seconds: 2}, {File: "tests/test_invite.py", Seconds: 0.3}}
	if run.Slowest == nil || run.Slowest.Runner != "pytest" || !reflect.DeepEqual(run.Slowest.Files, want) {
		t.Fatalf("slowest: %+v", run.Slowest)
	}
	kept := SlowestOf(s.B.Record.WholeSuite)
	if kept == nil || kept.At == "" || !reflect.DeepEqual(kept.Files, want) {
		t.Fatalf("whole_suite.slowest: %+v", kept)
	}
	h := HeavyOf(s.B.Record.WholeSuite)
	if h == nil || h.LastSeconds == nil || *h.LastSeconds != 2 || h.FullSeconds == nil {
		t.Fatalf("the heavy tier's time where it ran comes from the report: %+v", h)
	}

	// A report that cannot be read is skipped, and the run counts.
	p.Program("pytest", `for a in "$@"; do case "$a" in --junitxml=*) printf '<testsuites' > "${a#--junitxml=}";; esac; done`)
	runs := s.B.Record.WholeSuite.Runs
	run, err = s.RunTests(nil)
	if err != nil || !run.Passed || run.Slowest != nil || s.B.Record.WholeSuite.Runs != runs+1 {
		t.Fatalf("%+v %v", run, err)
	}
}

func TestReportReaders(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	put(t, dir, map[string]string{"src/test/java/com/example/TestTooling.java": "", "store/go.mod": "", "go.mod": "module example.com/sample\n",
		"sub/go.mod": "module example.com/sub\n", "web/a.test.ts": ""})
	s := fakeIn(t, dir, &core.Record{})
	s.B.Git(dir, "init", "-q")

	js := `{"testResults": [{"name": "` + filepath.Join(dir, "web/a.test.ts") + `", "startTime": 1000, "endTime": 3500},
		{"name": "web/b.test.ts", "perfStats": {"runtime": 500}}, {"name": "/elsewhere/c.test.ts", "startTime": 0, "endTime": 9}, 5]}`
	if got := s.jsReportTimes([]byte(js)); !reflect.DeepEqual(got, map[string]float64{"web/a.test.ts": 2.5, "web/b.test.ts": 0.5}) {
		t.Errorf("js: %v", got)
	}
	if s.jsReportTimes([]byte("{not json")) != nil {
		t.Error("a report that cannot be read")
	}

	gradle := filepath.Join(dir, "build/test-results/test")
	put(t, gradle, map[string]string{"TEST-com.example.TestTooling.xml": `<testsuite name="com.example.TestTooling" time="0.4"></testsuite>`,
		"TEST-com.example.TestBase.xml": `<testsuite name="com.example.TestBase" time="0.1"></testsuite>`})
	got := s.junitTimes([]string{filepath.Join(gradle, "TEST-com.example.TestTooling.xml"), filepath.Join(gradle, "TEST-com.example.TestBase.xml")}, false)
	if !reflect.DeepEqual(got, map[string]float64{"src/test/java/com/example/TestTooling.java": 0.4, "com.example.TestBase": 0.1}) {
		t.Errorf("gradle: %v", got)
	}

	// Only the reports this run wrote are read.
	stale := filepath.Join(gradle, "TEST-com.example.TestBase.xml")
	old := time.Now().Add(-24 * time.Hour)
	os.Chtimes(stale, old, old)
	before := s.xmlReports("gradle", nil)
	put(t, gradle, map[string]string{"TEST-com.example.TestTooling.xml": `<testsuite name="com.example.TestTooling" time="0.6"></testsuite>`})
	later := time.Now().Add(time.Hour)
	os.Chtimes(filepath.Join(gradle, "TEST-com.example.TestTooling.xml"), later, later)
	if got := s.SuiteFileTimes(&ReportPlan{Runner: "gradle"}, "", before); !reflect.DeepEqual(got, map[string]float64{"src/test/java/com/example/TestTooling.java": 0.6}) {
		t.Errorf("a report from before this run is not read: %v", got)
	}

	output := "ok  \texample.com/sample/store\t0.31s\nFAIL\texample.com/sample/quick\t0.01s\n" +
		`{"Action":"pass","Package":"example.com/sub/x","Elapsed":0.2}` + "\nok  \tgithub.com/other/thing\t1.0s\n"
	if got := s.goPackageTimes(output); !reflect.DeepEqual(got, map[string]float64{"store": 0.31, "quick": 0.01, "sub/x": 0.2, "github.com/other/thing": 1}) {
		t.Errorf("go: %v", got)
	}
}
