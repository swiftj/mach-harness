package config

import (
	"encoding/json/v2"
	"os"
	"path/filepath"
	"reflect"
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
