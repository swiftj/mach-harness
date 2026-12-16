package config

import (
	"encoding/json/v2"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"mach/internal/store"
)

// The template a new project is given and Default say the same thing, so there is one set of defaults.
func TestDefaultIsTheTemplate(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "templates", "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	var template, defaults map[string]any
	if err := json.Unmarshal(data, &template); err != nil {
		t.Fatal(err)
	}
	fromDefault, _ := store.Marshal(Default())
	if err := json.Unmarshal(fromDefault, &defaults); err != nil {
		t.Fatal(err)
	}
	for section, want := range template {
		got := defaults[section]
		if m, ok := got.(map[string]any); ok { // Default may hold settings the template leaves out
			for k := range m {
				if _, in := want.(map[string]any)[k]; !in {
					delete(m, k)
				}
			}
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: the template has %v, Default has %v", section, want, got)
		}
	}
}

func TestLoadKeepsDefaultsAndUnknownSettings(t *testing.T) {
	project := t.TempDir()
	path := store.In(project).Config()
	if err := store.WriteFile(path, []byte(`{"factory": {"max_parallel": 2, "later": true}, "from_the_future": [1]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := Load(project)
	if err != nil {
		t.Fatal(err)
	}
	if c.Factory.MaxParallel != 2 || c.Factory.MaxParallelHigh != 3 || c.Review.High.Approvals != 3 {
		t.Fatalf("given settings and defaults: %+v", c.Factory)
	}
	if err := Save(project, c); err != nil {
		t.Fatal(err)
	}
	var back map[string]any
	if err := store.Read(path, &back); err != nil {
		t.Fatal(err)
	}
	if back["from_the_future"] == nil || back["factory"].(map[string]any)["later"] != true {
		t.Fatalf("a setting this version does not know was lost: %v", back)
	}
}

// The risk section: empty lists by default, a project's own enforcement points read as given, a wrong type kept at
// its default and reported.
func TestRiskSettings(t *testing.T) {
	if d := Default().Risk; d.EnforcementPoints == nil || len(d.EnforcementPoints) != 0 || d.NotEnforcementPoints == nil {
		t.Fatalf("%+v", d)
	}
	project := t.TempDir()
	_ = store.WriteFile(store.In(project).Config(), []byte(`{"risk": {"enforcement_points": ["src/policies/", "*.guard.ts"], "not_enforcement_points": "src/ui/"}}`), 0o644)
	c, problems, err := Read(project)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(c.Risk.EnforcementPoints, []string{"src/policies/", "*.guard.ts"}) || len(c.Risk.NotEnforcementPoints) != 0 {
		t.Errorf("%+v", c.Risk)
	}
	if len(problems) != 1 {
		t.Errorf("a list given as text is reported: %v", problems)
	}
}

func TestNoFileIsTheDefaults(t *testing.T) {
	c, err := Load(t.TempDir())
	if err != nil || c.Build.Suite != "checkpoints" {
		t.Fatal(c, err)
	}
}

func TestABrokenFileIsAnError(t *testing.T) {
	project := t.TempDir()
	_ = store.WriteFile(store.In(project).Config(), []byte(`{"factory": `), 0o644)
	if _, err := Load(project); err == nil {
		t.Fatal("a settings file that is not JSON was read as settings")
	}
}

// merge.pr.wait_for_review is off by default and written as false, as the template has it; given, it is read, and a value
// that is not true or false keeps the default and is reported.
func TestWaitForReviewSetting(t *testing.T) {
	if Default().Merge.PR.WaitForReview {
		t.Fatal("on by default")
	}
	project := t.TempDir()
	_ = store.WriteFile(store.In(project).Config(), []byte(`{"merge": {"pr": {"wait_for_review": true}}}`), 0o644)
	c, problems, err := Read(project)
	if err != nil || len(problems) != 0 || !c.Merge.PR.WaitForReview || !c.Merge.PR.InlineFindings {
		t.Fatalf("%+v %v %v", c.Merge.PR, problems, err)
	}
	_ = store.WriteFile(store.In(project).Config(), []byte(`{"merge": {"pr": {"wait_for_review": "yes"}}}`), 0o644)
	c, problems, _ = Read(project)
	if c.Merge.PR.WaitForReview || len(problems) != 1 || problems[0].Setting != "merge.pr.wait_for_review" {
		t.Fatalf("%+v %v", c.Merge.PR, problems)
	}
	saved, _ := store.Marshal(Default())
	if !strings.Contains(string(saved), `"wait_for_review": false`) {
		t.Fatal("not written as the template has it")
	}
}

// review.large_change_lines is 2,000 lines of product code unless a project sets a whole number above 0.
func TestLargeChangeLinesHasADefault(t *testing.T) {
	t.Parallel()
	for set, want := range map[int]int{0: 2000, -5: 2000, 1: 1, 4500: 4500} {
		if got := (Review{LargeChangeLines: set}).LargeChange(); got != want {
			t.Errorf("large_change_lines %d reads as %d, want %d", set, got, want)
		}
	}
	if Default().Review.LargeChange() != DefaultLargeChangeLines {
		t.Error("the default settings do not hold the default")
	}
}

// The security scan is on unless a project turns it off (0.38.1's tests/test_security_scan.py::DocsTest; kept here
// since 0.53.0, when config began to read the scan package).
func TestTheScanIsOnUnlessTurnedOff(t *testing.T) {
	if !Default().Security.Scan.Enabled {
		t.Error("a project that says nothing has the scan on")
	}
}
