package studio

import (
	"encoding/json/v2"
	"strings"
	"testing"

	"mach/internal/testkit"
)

// notReady runs `slice check` with args and returns its findings as one text: the check answers (exit 0) with
// ready false and every finding, as the report is what was asked for. The test fails when the slice is ready.
func notReady(t *testing.T, p *testkit.Project, args ...string) string {
	t.Helper()
	var out obj
	p.Mach(append([]string{"studio", "slice", "check"}, args...)...).OK().Into(&out)
	if out["ready"] != false {
		t.Fatalf("the check found the slice ready: %v", out)
	}
	data, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	return strings.ReplaceAll(string(data), `\"`, `"`)
}
