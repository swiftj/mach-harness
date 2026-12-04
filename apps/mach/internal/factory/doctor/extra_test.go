package doctor

import (
	"strings"
	"testing"
)

func TestTheADRBaselineWarnsWhileATopicIsMissing(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.healthy(nil)
	w.config(map[string]any{"adr": map[string]any{"required_topics": []string{"storage"}}, "build": map[string]any{"commands": map[string]any{"test": "make test"}}})
	_, rows, _ := w.doctor("--quick")
	got := rows["adr.baseline"]
	if got.Status != Warn || !strings.Contains(got.Detail, "storage") || !strings.Contains(got.Fix, "/mach adr baseline") {
		t.Errorf("%+v", got)
	}
}

func TestPackageCachesAndTheExtraVariables(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.healthy(nil)
	_, rows, _ := w.doctor("--quick")
	for id := range rows {
		if strings.HasPrefix(id, "caches.") {
			t.Errorf("a project with no package manager has a %s row", id)
		}
	}
	w.p.Write("package-lock.json", "{}\n")
	w.p.Write("package.json", `{"name": "x"}`+"\n")
	w.config(map[string]any{"adr": map[string]any{"required_topics": []string{}}, "build": map[string]any{"commands": map[string]any{"test": "make test"}},
		"commands": map[string]any{"env": map[string]any{"NPM_TOKEN": "abc123", "CI": "1"}}})
	_, rows, ran := w.doctor("--quick")
	found := false
	for id, r := range rows {
		if strings.HasPrefix(id, "caches.") && id != "caches.setting" && id != "caches.setting.problems" {
			found = true
			if r.Status == Warn && r.Fix == "" {
				t.Errorf("%s warns with no next step", id)
			}
		}
	}
	if !found {
		t.Error("no row for npm's cache")
	}
	got := rows["caches.setting"]
	if got.Status != OK || !strings.Contains(got.Detail, "CI=1") || !strings.Contains(got.Detail, "NPM_TOKEN=(not shown)") || strings.Contains(ran.Stdout, "abc123") {
		t.Errorf("%+v", got)
	}
	w.config(map[string]any{"adr": map[string]any{"required_topics": []string{}}, "commands": map[string]any{"env": []string{"no"}}})
	_, rows, _ = w.doctor("--quick")
	if got := rows["caches.setting.problems"]; got.Status != Warn || !strings.Contains(got.Fix, "a map of variable names to text values") {
		t.Errorf("%+v", got)
	}
}
