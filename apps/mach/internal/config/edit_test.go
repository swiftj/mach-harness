package config

import (
	"encoding/json/jsontext"
	"errors"
	"os"
	"strings"
	"testing"

	"mach/internal/store"
)

func editProject(t *testing.T, file string) string {
	t.Helper()
	project := t.TempDir()
	if file != "" {
		if err := store.WriteFile(store.In(project).Config(), []byte(file), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return project
}

func readConfig(t *testing.T, project string) string {
	t.Helper()
	data, err := os.ReadFile(store.In(project).Config())
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// One setting changes; every other setting, unknown ones and their order included, stays; no default is added.
func TestSetChangesOneSettingOnly(t *testing.T) {
	t.Parallel()
	project := editProject(t, `{"zeta": {"keep": [1, 2.50, "x"]}, "verify": {"neighbours": 3, "run": {"start": "old"}}, "alpha": null}`)
	replaced, err := Set(project, "verify.run", map[string]any{"start": "npm run dev", "ready": "4173"})
	if err != nil {
		t.Fatal(err)
	}
	if string(replaced) != `{"start": "old"}` {
		t.Fatalf("replaced %s", replaced)
	}
	want := `{
  "zeta": {
    "keep": [
      1,
      2.50,
      "x"
    ]
  },
  "verify": {
    "neighbours": 3,
    "run": {
      "ready": "4173",
      "start": "npm run dev"
    }
  },
  "alpha": null
}
`
	if got := readConfig(t, project); got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
}

// A missing file is made, holding only the setting; the objects on the way are made, and one that is not an object
// becomes one.
func TestSetMakesTheFileAndTheWay(t *testing.T) {
	t.Parallel()
	project := editProject(t, "")
	replaced, err := Set(project, "verify.run.api", map[string]any{"start": "x"})
	if err != nil || replaced != nil {
		t.Fatal(replaced, err)
	}
	if got := readConfig(t, project); got != "{\n  \"verify\": {\n    \"run\": {\n      \"api\": {\n        \"start\": \"x\"\n      }\n    }\n  }\n}\n" {
		t.Fatal(got)
	}
	project = editProject(t, `{"verify": 5, "version": 1}`)
	if _, err := Set(project, "verify.screen_evidence", "never"); err != nil {
		t.Fatal(err)
	}
	if got := readConfig(t, project); got != "{\n  \"verify\": {\n    \"screen_evidence\": \"never\"\n  },\n  \"version\": 1\n}\n" {
		t.Fatal(got)
	}
	c, err := Load(project) // still read as settings, every other one at its default
	if err != nil || c.Version != 1 {
		t.Fatal(c, err)
	}
}

// Edit reads and sets under one lock; a change that fails writes nothing; a file that is not an object is refused.
func TestEditReadsAndRefuses(t *testing.T) {
	t.Parallel()
	project := editProject(t, `{"verify": {"run": {"web": {"start": "a"}}}}`)
	err := Edit(project, func(r *Raw) error {
		if got := r.Get("verify.run.web.start"); string(got) != `"a"` {
			t.Fatalf("%s", got)
		}
		if r.Get("verify.nothing.here") != nil || r.Get("verify.run.web.start.deeper") != nil {
			t.Fatal("a setting that is not there was found")
		}
		_, err := r.Set("verify.run.api", jsontext.Value(`{"start":"b"}`))
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := readConfig(t, project); got != "{\n  \"verify\": {\n    \"run\": {\n      \"web\": {\n        \"start\": \"a\"\n      },\n      \"api\": {\n        \"start\": \"b\"\n      }\n    }\n  }\n}\n" {
		t.Fatal(got)
	}
	before := readConfig(t, project)
	failed := errors.New("no")
	if err := Edit(project, func(r *Raw) error { r.Set("version", 2); return failed }); err != failed || readConfig(t, project) != before {
		t.Fatal(err)
	}
	if _, err := Set(project, "verify..run", 1); err == nil {
		t.Fatal("an empty name was set")
	}
	err = Edit(project, func(r *Raw) error { _, err := r.SetIn([]string{"verify", "run", "a.b"}, 1); return err })
	if err != nil || !strings.Contains(readConfig(t, project), `"a.b": 1`) {
		t.Fatal(err, readConfig(t, project))
	}
	for _, bad := range []string{`[1]`, `{"a": `} {
		project := editProject(t, bad)
		if _, err := Set(project, "a", 1); !errors.Is(err, ErrNotAnObject) {
			t.Fatalf("%s: %v", bad, err)
		}
		if got := readConfig(t, project); got != bad {
			t.Fatal(got)
		}
	}
}
