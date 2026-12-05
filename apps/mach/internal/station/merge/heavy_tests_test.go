package merge

import (
	"testing"
)

// 0.38.1's tests/test_heavy_tests.py WhereItCountsTest: the merge station's re-test runs the test command the build recorded,
// the whole suite: heavy tests and a lighter checkpoint command are the build station's alone.
func TestTheMergeReTestRunsTheWholeSuiteWhateverTheHeavySetting(t *testing.T) {
	t.Parallel()
	f := fixture(t, "approved")
	f.config(`{"build": {"heavy_tests": ["tests/test_tooling.py"], "commands": {"test_checkpoint": "true"}}}`)
	recorded := f.json(f.cellDir("build-report.json"))["tests"].(map[string]any)["command"].(string)
	f.commitMain(map[string]string{"app/later.py": "VALUE = 1\n"})
	done := f.result("run", id)
	if done.Status != "MERGED" || done.Revalidated == nil || done.Revalidated.Tests != recorded || f.runs() != 1 {
		t.Fatalf("the build's test command ran %d times: %+v", f.runs(), done.Revalidated)
	}
}
