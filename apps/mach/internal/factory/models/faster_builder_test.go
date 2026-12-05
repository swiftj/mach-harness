package models

import (
	"encoding/json/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mach/internal/config"
)

// 0.38.1's tests/test_faster_builder.py ModelTest: the builder runs on Opus with high effort by default; the verifier, the
// readiness audit and the review seats stay on their own models and never read models.build.
func TestTheBuilderOnOpusAndTheOtherAgentsOnTheirOwn(t *testing.T) {
	front := func(name string) string {
		data, err := os.ReadFile("../../../../../agents/" + name)
		if err != nil {
			t.Fatal(err)
		}
		parts := strings.SplitN(string(data), "---", 3)
		if len(parts) < 3 {
			t.Fatalf("%s has no front matter", name)
		}
		return parts[1]
	}
	if f := front("builder.md"); !strings.Contains(f, "\nmodel: opus\n") || !strings.Contains(f, "\neffort: high\n") {
		t.Errorf("builder.md: %s", f)
	}
	for _, name := range []string{"verifier.md", "reviewer.md"} {
		if !strings.Contains(front(name), "\nmodel: sonnet\n") {
			t.Errorf("%s is not on sonnet", name)
		}
	}
	data, err := os.ReadFile("../../../../../templates/config.json")
	if err != nil {
		t.Fatal(err)
	}
	var template struct {
		Models struct {
			Build string `json:"build"`
		} `json:"models"`
	}
	if err := json.Unmarshal(data, &template); err != nil || template.Models.Build != "opus" {
		t.Errorf("the settings template's models.build: %q %v", template.Models.Build, err)
	}
	if Configured(&config.Config{}, "build") != "opus" || config.Default().Models.Build != "opus" {
		t.Error("the builder's default is opus")
	}

	for _, build := range []string{"", "opus", "haiku"} {
		cfg := config.Default()
		cfg.Models.Build = build
		for _, role := range []string{"verify", "audit", "review"} {
			if got := ForRole(cfg, role); got != "sonnet" {
				t.Errorf("models.build %q moved the %s model to %s", build, role, got)
			}
		}
	}
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".factory"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".factory", "config.json"), []byte(`{"models": {"verify": "opus", "review": "haiku"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if ForRole(cfg, "verify") != "opus" || ForRole(cfg, "review") != "haiku" || ForRole(cfg, "audit") != "sonnet" {
		t.Errorf("a role's own setting: %s %s %s", ForRole(cfg, "verify"), ForRole(cfg, "review"), ForRole(cfg, "audit"))
	}
}
