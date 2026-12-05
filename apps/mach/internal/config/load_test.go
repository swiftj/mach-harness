package config

import (
	"reflect"
	"strings"
	"testing"

	"mach/internal/store"
)

func readFile(t *testing.T, text string) (*Config, []Problem, error) {
	t.Helper()
	project := t.TempDir()
	if err := store.WriteFile(store.In(project).Config(), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	return Read(project)
}

func problemAt(problems []Problem, setting string) *Problem {
	for i := range problems {
		if problems[i].Setting == setting {
			return &problems[i]
		}
	}
	return nil
}

// Each kind of wrong type keeps the setting's default, is reported with its dotted path, and leaves the settings
// around it read as given.
func TestAWrongTypeKeepsItsDefault(t *testing.T) {
	t.Parallel()
	c, problems, err := readFile(t, `{
		"factory": {"max_parallel": "four", "max_parallel_high": 2},
		"build": {"update_from_main": "yes", "suite": 7, "max_lanes": 2.5, "heavy_tests": {"a": 1}},
		"review": {"high": {"approvals": [3], "reviewers": 4}, "security_exception_by": "Dana"},
		"merge": {"auto": {"low": null, "medium": "off"}},
		"audit": {"max_age_days": "a month", "commands": {"test": "make test", "lint": 5}},
		"observe": {"bands": {"rules": [1, 2], "tiers": {"1": ["record"]}}},
		"security": "on"
	}`)
	if err != nil {
		t.Fatal(err)
	}
	d := Default()
	for _, want := range []struct {
		setting, found, want, def string
	}{
		{"factory.max_parallel", `"four"`, "a whole number", "4"},
		{"build.update_from_main", `"yes"`, "true or false", "true"},
		{"build.suite", "7", "text", `"checkpoints"`},
		{"build.max_lanes", "2.5", "a whole number", "3"},
		{"build.heavy_tests", `{"a":1}`, "a list of objects", "[]"},
		{"review.high.approvals", "[3]", "a whole number", "3"},
		{"review.security_exception_by", `"Dana"`, "a list of text values", "[]"},
		{"merge.auto.medium", `"off"`, "true or false", "true"},
		{"audit.max_age_days", `"a month"`, "a number", "30"},
		{"audit.commands.lint", "5", "text", ""},
		{"observe.bands.rules", "[1,2]", "an object", ""},
		{"security", `"on"`, "an object", ""},
	} {
		p := problemAt(problems, want.setting)
		if p == nil {
			t.Errorf("%s: no problem in %+v", want.setting, problems)
			continue
		}
		if p.Found != want.found || p.Want != want.want || (want.def != "" && p.Default != want.def) {
			t.Errorf("%s: %+v", want.setting, *p)
		}
		if !strings.Contains(p.Sentence(), want.setting+" in .factory/config.json is "+want.found) {
			t.Errorf("%s: %s", want.setting, p.Sentence())
		}
	}
	if len(problems) != 12 {
		t.Errorf("%d problems: %+v", len(problems), problems)
	}
	if c.Factory.MaxParallel != 4 || c.Factory.MaxParallelHigh != 2 || !c.Build.UpdateFromMain || c.Build.Suite != "checkpoints" ||
		c.Review.High.Approvals != 3 || c.Review.High.Reviewers != 4 || !c.Merge.Auto.Low || !c.Merge.Auto.Medium ||
		c.Audit.MaxAgeDays != 30 || !c.Security.Scan.Enabled {
		t.Errorf("the settings: %+v", c)
	}
	// A map's good entries are kept and its bad one left out; a map given replaces the default whole.
	if !reflect.DeepEqual(c.Audit.Commands, map[string]string{"test": "make test"}) {
		t.Errorf("audit.commands: %v", c.Audit.Commands)
	}
	if !reflect.DeepEqual(c.Observe.Bands.Tiers, map[string][]string{"1": {"record"}}) || !reflect.DeepEqual(c.Observe.Bands.Rules, d.Observe.Bands.Rules) {
		t.Errorf("bands: %v %v", c.Observe.Bands.Tiers, c.Observe.Bands.Rules)
	}
	if p := problemAt(problems, "audit.commands.lint"); !strings.Contains(p.Sentence(), "MACH leaves it out") {
		t.Error(p.Sentence())
	}
}

// A settings file that is not JSON, or not an object, is an error that names the file and says what to do.
func TestAFileThatIsNotJSONIsAnError(t *testing.T) {
	t.Parallel()
	for _, text := range []string{`{"factory": `, `[1, 2]`, `"settings"`} {
		_, _, err := readFile(t, text)
		if err == nil || !strings.Contains(err.Error(), "config.json") || !strings.Contains(err.Error(), "Fix the file") {
			t.Errorf("%s: %v", text, err)
		}
	}
}

// The settings the stations read are typed, with 0.38.1's defaults; given ones are read, and build.heavy_tests takes
// globs and objects alike and is written back as given.
func TestTheStationsSettings(t *testing.T) {
	t.Parallel()
	d := Default()
	if !d.Review.SecurityVeto || d.Models.Review != "sonnet" || d.Verify.MaxTries != 3 || !d.Build.FetchMain || d.Cleanup.Archive != "none" ||
		d.Factory.MaxBuilders != 0 || d.Records.PublishCommand != nil || d.Tickets.Jira.BrowseURL != nil {
		t.Errorf("defaults: %+v", d)
	}
	if CommandLimit("build") != 600 || CommandLimit("test") != 300 || CommandLimit("setup") != 1800 {
		t.Error("the commands' limits")
	}
	project := t.TempDir()
	text := `{"build": {"heavy_tests": ["tests/e2e/*", {"tests": ["tests/slow/*"], "guards": ["app/db/*"]}, 5], "fetch_main": false,
		"timeouts": {"setup": 60}}, "audit": {"timeouts": {"test": 12, "lint": -1}}, "review": {"security_veto": false},
		"verify": {"proof": {"web": "tests"}, "neighbours": 2.0, "max_tries": 5}, "cleanup": {"archive": "all"},
		"tickets": {"jira": {"browse_url": "https://x.atlassian.net/browse/"}}, "records": {"publish_command": ["up", "{archive}"]}}`
	if err := store.WriteFile(store.In(project).Config(), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	c, problems, err := Read(project)
	if err != nil || len(problems) != 0 {
		t.Fatal(err, problems)
	}
	h := c.Build.HeavyTests
	if len(h) != 3 || h[0].Glob != "tests/e2e/*" || !reflect.DeepEqual(h[1].Guards, []string{"app/db/*"}) || h[2].Glob != "" {
		t.Errorf("heavy_tests: %+v", h)
	}
	if c.Build.FetchMain || c.Build.Timeouts.Set("setup") != 60 || c.Audit.Timeouts.Set("test") != 12 || c.Audit.Timeouts.Set("lint") != 0 ||
		c.Review.SecurityVeto || string(c.Verify.Proof) != `{"web": "tests"}` || string(c.Verify.Neighbours) != "2.0" || c.Verify.MaxTries != 5 ||
		c.Cleanup.Archive != "all" || *c.Tickets.Jira.BrowseURL != "https://x.atlassian.net/browse/" || len(c.Records.PublishCommand) != 2 {
		t.Errorf("settings: %+v", c)
	}
	if err := Save(project, c); err != nil {
		t.Fatal(err)
	}
	var back struct {
		Build struct {
			HeavyTests []any `json:"heavy_tests"`
		} `json:"build"`
	}
	if err := store.Read(store.In(project).Config(), &back); err != nil || len(back.Build.HeavyTests) != 3 || back.Build.HeavyTests[2] != 5.0 {
		t.Errorf("heavy_tests written back: %v %v", back, err)
	}
}
