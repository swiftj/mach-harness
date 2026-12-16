package scan

import (
	"encoding/json/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 0.38.1's tests/test_security_scan.py::DocsTest: the scan is on unless a project turns it off, and the builder and the
// reviewers are told what it means for them.

func repoFile(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "..", filepath.FromSlash(name)))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestTheTemplateAndTheDefaultTurnTheScanOn(t *testing.T) {
	var template struct {
		Security struct {
			Scan map[string]any `json:"scan"`
		} `json:"security"`
	}
	if err := json.Unmarshal([]byte(repoFile(t, "templates/config.json")), &template); err != nil {
		t.Fatal(err)
	}
	if len(template.Security.Scan) != 1 || template.Security.Scan["enabled"] != true {
		t.Errorf("the template's security.scan: %v", template.Security.Scan)
	}
	// That a project that says nothing has the scan on is config's own test (TestTheScanIsOnUnlessTurnedOff): config
	// reads this package for verify.sign_in, so this package's tests cannot read config.
}

func TestTheBuilderAndTheReviewersAreTold(t *testing.T) {
	builder := repoFile(t, "agents/builder.md") + repoFile(t, "skills/build/SKILL.md")
	for _, phrase := range []string{"Never commit a credential", "--not-a-secret"} {
		if !strings.Contains(builder, phrase) {
			t.Errorf("the builder is not told %q", phrase)
		}
	}
	checklist := repoFile(t, "skills/review/references/security.md")
	for _, phrase := range []string{"typosquat", "standard library", "say so plainly", "scan_answers"} {
		if !strings.Contains(checklist, phrase) {
			t.Errorf("the security checklist does not say %q", phrase)
		}
	}
}
