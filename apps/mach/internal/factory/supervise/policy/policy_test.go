package policy

import (
	"context"
	"encoding/json/jsontext"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"mach/internal/config"
	"mach/internal/factory/supervise/executor"
	"mach/internal/store"
	"mach/internal/testkit"
)

var here = Machine{Host: func() string { return "test-machine" }, UID: os.Getuid}

func project(t *testing.T) *testkit.Project {
	p := testkit.New(t)
	p.Write(".gitignore", ".factory/\n")
	p.Commit("Ignore the Factory's folder")
	return p
}

func grant(t *testing.T, p *testkit.Project, change func(map[string]any)) {
	t.Helper()
	r, err := Build(here, p.Dir, Request{Autonomy: "supervised"}, "Dana", "claude", "main", "", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := Save(context.Background(), p.Dir, r); err != nil {
		t.Fatal(err)
	}
	if change != nil {
		var raw map[string]any
		_ = store.Read(Path(p.Dir), &raw)
		change(raw)
		if err := WritePrivate(Path(p.Dir), raw); err != nil {
			t.Fatal(err)
		}
	}
}

func TestAValidLocalGrantIsTheBaseline(t *testing.T) {
	t.Parallel()
	p := project(t)
	grant(t, p, nil)
	pol := Read(context.Background(), here, p.Dir)
	if pol.Source != LocalFile || !pol.Running() || pol.Outdated {
		t.Fatalf("%+v", pol)
	}
	if ok, why := Effective(pol, config.Default()).MayExecute(); !ok {
		t.Fatalf("may execute: %s", why)
	}
	if !executor.AllowsMach(p.Dir, pol.AllowedTools) || slices.Contains(pol.AllowedTools, "Bash(python3 *)") {
		t.Errorf("0.50.0 allows its one program and no Python: %v", pol.AllowedTools)
	}
}

func TestARunnerFileThatCannotBeAGrantIsRefused(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		change func(map[string]any)
		said   string
	}{
		{"written on another machine", func(r map[string]any) { r["machine"] = "elsewhere" }, "another machine"},
		{"copied from another folder", func(r map[string]any) { r["project_root"] = "/somewhere/else" }, "different folder"},
		{"widened limits", func(r map[string]any) { r["limits"].(map[string]any)["max_execution_minutes"] = 100000 }, "max_execution_minutes"},
		{"an unknown limit", func(r map[string]any) { r["limits"].(map[string]any)["max_coffee"] = 1 }, "unknown limit"},
		{"every shell command", func(r map[string]any) { r["allowed_tools"] = []any{"Bash(*)"} }, "every shell command"},
		{"a wrong version", func(r map[string]any) { r["schema_version"] = 1 }, "not version 2"},
		{"a field of the wrong type", func(r map[string]any) { r["enabled"] = "yes" }, "'enabled' must be true or false"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := project(t)
			grant(t, p, c.change)
			pol := Read(context.Background(), here, p.Dir)
			if pol.Source != InvalidFile || pol.Running() || !strings.Contains(pol.Problems[0], c.said) {
				t.Fatalf("refused, saying %q: %+v", c.said, pol.Problems)
			}
		})
	}
}

func TestAbsentOrNullOptionalLimitsAreNoLimit(t *testing.T) {
	t.Parallel()
	p := project(t)
	grant(t, p, func(r map[string]any) {
		r["limits"].(map[string]any)["max_budget_usd_per_run"] = nil
		delete(r["limits"].(map[string]any), "max_parallel")
	})
	pol := Read(context.Background(), here, p.Dir)
	if pol.Source != LocalFile {
		t.Fatal(pol.Problems)
	}
	if _, set := pol.Limit("max_budget_usd_per_run"); set {
		t.Error("null is no limit")
	}
}

func TestAWritableLinkedOrTrackedFileIsRefused(t *testing.T) {
	t.Parallel()
	p := project(t)
	grant(t, p, nil)
	_ = os.Chmod(Path(p.Dir), 0o666)
	if pol := Read(context.Background(), here, p.Dir); !strings.Contains(pol.Problems[0], "other users") {
		t.Errorf("group or world writable: %v", pol.Problems)
	}
	_ = os.Chmod(Path(p.Dir), 0o600)
	p.Git("add", "-f", ".factory/local/runner.json")
	if pol := Read(context.Background(), here, p.Dir); !strings.Contains(pol.Problems[0], "tracked by Git") {
		t.Errorf("a grant that arrived through Git: %v", pol.Problems)
	}
	r, _ := Build(here, p.Dir, Request{}, "Dana", "claude", "main", "", time.Now())
	if err := Save(context.Background(), p.Dir, r); err == nil {
		t.Error("never written over a tracked file")
	}
	p.Git("rm", "--cached", "-q", ".factory/local/runner.json")
	_ = os.Rename(Path(p.Dir), p.Path("elsewhere.json"))
	_ = os.Symlink(p.Path("elsewhere.json"), Path(p.Dir))
	if pol := Read(context.Background(), here, p.Dir); !strings.Contains(pol.Problems[0], "symbolic link") {
		t.Errorf("a symlinked file: %v", pol.Problems)
	}
}

func settings(t *testing.T, p *testkit.Project, text string) *config.Config {
	p.Write(".factory/config.json", text)
	cfg, err := config.Load(p.Dir)
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func TestTrackedSettingsCanOnlyNarrow(t *testing.T) {
	t.Parallel()
	p := project(t)
	grant(t, p, func(r map[string]any) {
		r["limits"].(map[string]any)["max_runs_per_day"] = 10
		r["max_risk"] = "Medium"
	})
	cfg := settings(t, p, `{"factory": {"max_runs_per_day": 50, "max_budget_usd_per_day": 7, "max_attempts": 1, "max_risk": "High", "autonomy_ceiling": "observe", "allow_merge": false}}`)
	pol := Effective(Read(context.Background(), here, p.Dir), cfg)
	if pol.Limits["max_runs_per_day"] != 10 {
		t.Error("a higher project limit never widens this machine's")
	}
	if pol.Limits["max_budget_usd_per_day"] != 7 || pol.Limits["max_attempts"] != 1 {
		t.Errorf("the project sets a limit this machine left open, and lowers one: %v", pol.Limits)
	}
	if pol.MaxRisk != "Medium" || pol.Autonomy != "observe" || pol.AllowMerge {
		t.Errorf("narrowed: %+v", pol)
	}
	if ok, why := pol.MayExecute(); ok || !strings.Contains(why, "observe") {
		t.Errorf("observe never starts work: %s", why)
	}
	cfg = settings(t, p, `{"factory": {"supervisor": false}}`)
	if pol := Effective(Read(context.Background(), here, p.Dir), cfg); pol.Enabled {
		t.Error("factory.supervisor false turns it off")
	}
}

func TestTrackedSettingsAloneNeverEnable(t *testing.T) {
	t.Parallel()
	p := project(t)
	cfg := settings(t, p, `{"factory": {"supervisor": true, "autonomy_ceiling": "supervised"}}`)
	if pol := Effective(Read(context.Background(), here, p.Dir), cfg); pol.Running() {
		t.Error("no grant on this machine, no Factory")
	}
}

func TestReviewSettingsThatRemoveTheSecurityCheckHoldUnattendedWork(t *testing.T) {
	t.Parallel()
	p := project(t)
	grant(t, p, nil)
	cfg := settings(t, p, `{"review": {"security_veto": false, "medium": {"reviewers": 1}, "high": {"human_approval": false}}, "security": {"scan": {"enabled": false}}}`)
	problems := SecurityReviewProblems(cfg)
	if len(problems) != 4 {
		t.Fatalf("each one: %v", problems)
	}
	if ok, why := Effective(Read(context.Background(), here, p.Dir), cfg).MayExecute(); ok || !strings.Contains(why, "security_veto") {
		t.Errorf("refused: %s", why)
	}
}

func TestTheStatementFollowsTheToolList(t *testing.T) {
	t.Parallel()
	plain := ExecutionRisk(DefaultTools("/p"))
	if len(plain.UnrestrictedTools) != 0 || !strings.Contains(plain.Statement[0], "Bash(/p/.factory/bin/mach *)") {
		t.Errorf("%+v", plain)
	}
	wide := ExecutionRisk(append(DefaultTools("/p"), "Bash(python3 *)"))
	if !slices.Equal(wide.UnrestrictedTools, []string{"Bash(python3 *)"}) || !strings.Contains(wide.Statement[0], "any program") {
		t.Errorf("%+v", wide)
	}
	if plain.ToolsDigest == wide.ToolsDigest || len(plain.ToolsDigest) != 64 {
		t.Error("the digest follows the list")
	}
	// The digest is 0.38.1's: SHA-256 of json.dumps(list, ensure_ascii=False).
	if got := ToolsDigest([]string{"Read", "Bash(é *)"}); got != "959febcb81bc47611d778af8b1dfa02c242611a7d058e6c0fd7deecb1a8a2392" {
		t.Error(got)
	}
}

func TestBuildRefusesABadLimitBeforeAnythingIsWritten(t *testing.T) {
	t.Parallel()
	v := 0.5
	if _, err := Build(here, "/p", Request{Limits: map[string]*float64{"max_budget_usd_per_run": &v}}, "x", "claude", "main", "", time.Now()); err == nil {
		t.Error("below the range")
	}
	if _, err := Build(here, "/p", Request{Limits: map[string]*float64{"nope": &v}}, "x", "claude", "main", "", time.Now()); err == nil {
		t.Error("not a limit")
	}
	if _, err := Build(here, "/p", Request{Autonomy: "observe", MonitoringRequests: true}, "x", "claude", "main", "", time.Now()); err == nil {
		t.Error("monitoring requests need supervised")
	}
}

func TestMissingFlagsAreReadFromHelp(t *testing.T) {
	p := project(t)
	p.Program("claude", `echo "Usage: claude [options]
  --restricted  --strict-mcp-config --plugin-dir <d> --permission-mode <m> --tools <t>
  --allowedTools, --disallowedTools --add-dir --max-budget-usd --session-id --output-format"`)
	missing, problem := MissingFlags(context.Background(), "claude", p.Dir, os.Environ())
	if problem != "" || !slices.Equal(missing, []string{"--permission-prompts"}) {
		t.Fatalf("%v %q", missing, problem)
	}
}

func TestTheOutdatedConsentReadsAsNotUsable(t *testing.T) {
	t.Parallel()
	p := project(t)
	grant(t, p, func(r map[string]any) {
		r["allowed_tools"] = []any{"Read", "Bash(python3 *)", "Bash(" + p.Dir + "/.factory/bin/mach build *)"}
	})
	pol := Read(context.Background(), here, p.Dir)
	if pol.Source != InvalidFile || !pol.Outdated || pol.Problems[0] != OutdatedConsent || pol.RunnerID == "" {
		t.Fatalf("%+v", pol)
	}
	// A person's disable written by 0.38.1 stays a person's disable.
	grant(t, p, func(r map[string]any) { r["enabled"] = false; r["allowed_tools"] = []any{"Read", "Bash(python3 *)"} })
	if pol := Read(context.Background(), here, p.Dir); pol.Source != LocalFile || pol.Enabled {
		t.Errorf("off stays off: %+v", pol)
	}
}

func TestRecordsWrittenBack(t *testing.T) {
	t.Parallel()
	p := project(t)
	grant(t, p, func(r map[string]any) { r["execution_risk_accepted"] = map[string]any{"by": "Dana"} })
	pol := Read(context.Background(), here, p.Dir)
	if pol.Source != LocalFile {
		t.Fatal(pol.Problems)
	}
	if err := Save(context.Background(), p.Dir, pol.Record); err != nil {
		t.Fatal(err)
	}
	var raw map[string]jsontext.Value
	_ = store.Read(Path(p.Dir), &raw)
	if _, ok := raw["execution_risk_accepted"]; !ok {
		t.Error("an older file's field is kept as written")
	}
}

// A person's install carries an earlier MACH's grant over: the Python scripts go, MACH's one program takes their place,
// and whatever else was allowed stays. A grant that is in order, or a person's disable, is left as it is.
func TestInstallCarriesAnOutdatedConsentOver(t *testing.T) {
	t.Parallel()
	p := project(t)
	grant(t, p, func(r map[string]any) {
		r["allowed_tools"] = []any{"Read", "Bash(python3 *)", "Bash(" + p.Dir + "/scripts/belt.py *)", "Bash(make lint)"}
	})
	before := Read(context.Background(), here, p.Dir)
	renewed, err := Renew(context.Background(), here, p.Dir)
	if err != nil || !renewed {
		t.Fatalf("%v %v", renewed, err)
	}
	pol := Read(context.Background(), here, p.Dir)
	if pol.Source != LocalFile || !pol.Running() || pol.Outdated || pol.RunnerID != before.RunnerID {
		t.Fatalf("%+v", pol)
	}
	if !slices.Contains(pol.AllowedTools, "Bash(make lint)") || slices.ContainsFunc(pol.AllowedTools, func(s string) bool { return strings.Contains(s, "py") }) {
		t.Fatalf("%v", pol.AllowedTools)
	}
	if again, err := Renew(context.Background(), here, p.Dir); err != nil || again {
		t.Fatalf("a grant in order was renewed: %v %v", again, err)
	}
	grant(t, p, func(r map[string]any) { r["enabled"] = false; r["allowed_tools"] = []any{"Read", "Bash(python3 *)"} })
	if off, _ := Renew(context.Background(), here, p.Dir); off || Read(context.Background(), here, p.Dir).Enabled {
		t.Fatal("a person's disable was turned back on")
	}
}
