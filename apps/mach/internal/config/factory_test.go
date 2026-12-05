package config

import (
	"reflect"
	"testing"

	"mach/internal/store"
)

// The settings the Factory reads, with 0.38.1's defaults: by default the project narrows nothing a machine allows.
func TestFactorySettingsDefaults(t *testing.T) {
	d := Default()
	f := d.Factory
	if !f.Supervisor || f.AutonomyCeiling != "supervised" || !f.AllowMerge || f.MaxRisk != "High" || !f.MonitoringRequests || !f.Notifications ||
		f.IntegrationBranch != "" {
		t.Errorf("factory: %+v", f)
	}
	if f.MaxExecutionMinutes != nil || f.MaxRunsPerDay != nil || f.MaxBudgetUSDPerRun != nil || f.MaxBudgetUSDPerDay != nil || f.MaxAttempts != nil {
		t.Errorf("a limit is set by default: %+v", f)
	}
	if got := f.Limits(); !reflect.DeepEqual(got, map[string]float64{"max_parallel": 4}) {
		t.Errorf("limits: %v", got)
	}
	if f.Parallel() != 4 || f.ParallelHigh() != 3 || (Factory{}).Parallel() != 4 || (Factory{MaxParallelHigh: -1}).ParallelHigh() != 3 {
		t.Errorf("parallel: %d %d", f.Parallel(), f.ParallelHigh())
	}
	if d.Telemetry.MaxGroomedPerPass != 3 || d.Telemetry.GroomedPerPass() != 3 {
		t.Errorf("telemetry: %+v", d.Telemetry)
	}
	if d.Models.Verify != "sonnet" || d.Models.Audit != "sonnet" {
		t.Errorf("models: %+v", d.Models)
	}
	if d.Intake.ClaimStaleDays != 3 || d.Intake.StaleDays() != 3 {
		t.Errorf("intake: %+v", d.Intake)
	}
	if d.Release.IntegrationCommand != "" || d.Release.PerformanceCommand != "" {
		t.Errorf("release: %+v", d.Release)
	}
}

// merge.mode is auto when the file leaves it out, as the template says (0.38.1's merge.py and act.py read a missing one
// as manual; there is one default now).
func TestAMissingMergeModeIsAuto(t *testing.T) {
	for _, file := range []string{`{}`, `{"merge": {"method": "pr"}}`, `{"merge": {"mode": null}}`} {
		project := t.TempDir()
		_ = store.WriteFile(store.In(project).Config(), []byte(file), 0o644)
		c, err := Load(project)
		if err != nil || c.Merge.Mode != "auto" {
			t.Errorf("%s: %+v %v", file, c.Merge, err)
		}
	}
}

func TestFactorySettingsAsGiven(t *testing.T) {
	project := t.TempDir()
	_ = store.WriteFile(store.In(project).Config(), []byte(`{
		"factory": {"supervisor": false, "autonomy_ceiling": "observe", "allow_merge": false, "max_risk": "Medium", "monitoring_requests": false,
			"notifications": false, "integration_branch": "develop", "max_parallel": 2, "max_execution_minutes": 30.5, "max_runs_per_day": 10,
			"max_budget_usd_per_run": 0, "max_budget_usd_per_day": null, "max_attempts": 1},
		"telemetry": {"max_groomed_per_pass": 9},
		"models": {"verify": "opus", "audit": "haiku"},
		"intake": {"claim_stale_days": 400},
		"release": {"integration_command": "make it", "performance_command": "make perf", "later": 1}}`), 0o644)
	c, problems, err := Read(project)
	if err != nil || len(problems) != 0 {
		t.Fatal(problems, err)
	}
	f := c.Factory
	if f.Supervisor || f.AutonomyCeiling != "observe" || f.AllowMerge || f.MaxRisk != "Medium" || f.MonitoringRequests || f.Notifications ||
		f.IntegrationBranch != "develop" {
		t.Errorf("factory: %+v", f)
	}
	want := map[string]float64{"max_parallel": 2, "max_execution_minutes": 30.5, "max_runs_per_day": 10, "max_attempts": 1}
	if got := f.Limits(); !reflect.DeepEqual(got, want) {
		t.Errorf("limits (0 and null set none): %v", got)
	}
	if c.Telemetry.GroomedPerPass() != 3 || c.Intake.StaleDays() != 3 {
		t.Errorf("out of range: %d %d", c.Telemetry.GroomedPerPass(), c.Intake.StaleDays())
	}
	if (Telemetry{MaxGroomedPerPass: 0}).GroomedPerPass() != 1 || (Telemetry{MaxGroomedPerPass: 2}).GroomedPerPass() != 2 {
		t.Error("max_groomed_per_pass below 1 reads as 1, from 1 to 3 as given")
	}
	if c.Models.Verify != "opus" || c.Models.Audit != "haiku" || c.Release.IntegrationCommand != "make it" || c.Release.PerformanceCommand != "make perf" {
		t.Errorf("%+v %+v", c.Models, c.Release)
	}
	if err := Save(project, c); err != nil {
		t.Fatal(err)
	}
	var back struct {
		Factory map[string]any `json:"factory"`
		Release map[string]any `json:"release"`
	}
	if err := store.Read(store.In(project).Config(), &back); err != nil {
		t.Fatal(err)
	}
	if back.Release["later"] != 1.0 || back.Factory["max_execution_minutes"] != 30.5 || back.Factory["supervisor"] != false {
		t.Errorf("written back: %v", back)
	}
}

// A setting of the wrong type keeps its default, and Read says which.
func TestFactorySettingsOfTheWrongType(t *testing.T) {
	project := t.TempDir()
	_ = store.WriteFile(store.In(project).Config(), []byte(`{
		"factory": {"supervisor": "no", "allow_merge": 0, "max_risk": 3, "max_execution_minutes": "an hour", "max_attempts": true},
		"telemetry": {"max_groomed_per_pass": "two"},
		"models": {"verify": 4},
		"intake": {"claim_stale_days": "a week"},
		"release": {"integration_command": ["make", "it"]}}`), 0o644)
	c, problems, err := Read(project)
	if err != nil {
		t.Fatal(err)
	}
	var said []string
	for _, p := range problems {
		said = append(said, p.Setting)
	}
	want := []string{"telemetry.max_groomed_per_pass", "models.verify", "factory.supervisor", "factory.allow_merge", "factory.max_risk",
		"factory.max_execution_minutes", "factory.max_attempts", "intake.claim_stale_days", "release.integration_command"} // in Config's order
	if !reflect.DeepEqual(said, want) {
		t.Errorf("reported %v, want %v", said, want)
	}
	f := c.Factory
	if !f.Supervisor || !f.AllowMerge || f.MaxRisk != "High" || f.MaxExecutionMinutes != nil || f.MaxAttempts != nil ||
		c.Telemetry.MaxGroomedPerPass != 3 || c.Models.Verify != "sonnet" || c.Intake.ClaimStaleDays != 3 || c.Release.IntegrationCommand != "" {
		t.Errorf("defaults kept: %+v %+v", f, c)
	}
}
