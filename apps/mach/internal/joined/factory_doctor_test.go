package joined_test

import (
	"context"
	"encoding/json/v2"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"mach/internal/factory/doctor"
	"mach/internal/factory/models"
	"mach/internal/factory/supervise"
	"mach/internal/factory/supervise/executor"
	"mach/internal/factory/supervise/service"
	"mach/internal/joined"
	"mach/internal/testkit"
	"mach/internal/tree"
)

// The doctor's needs joined to the real parts: before, each of these rows said "not joined to this program" and
// release status refused under not-joined.

// doctorProject is a scratch project with the whole tree on a stand-in machine whose Claude Code session is process
// 4242 (named in CLAUDE_PID; the process list shows none), and the managed settings file the test names.
func doctorProject(t *testing.T) (*testkit.Project, string) {
	t.Helper()
	p := testkit.New(t)
	sys := supervise.System{Procs: func(getenv func(string) string) service.Processes {
		return service.Processes{Self: 100, Getenv: getenv,
			ParentOf:  func(context.Context, int) (int, string, bool) { return 1, "launchd", true },
			CommandOf: func(context.Context, int) string { return "" },
			Alive:     func(pid int) bool { return pid == 4242 }}
	}}
	p.Root = tree.RootWith(joined.Options{Version: "test", System: &sys})
	managed := filepath.Join(t.TempDir(), "managed-settings.json")
	for name, value := range map[string]string{"ISSUE_PROVIDER": "", "MACH_EXECUTION_ID": "", "MACH_MODEL_CHECK": "", "MACH_FACTORY_NO_START": "",
		"CLAUDECODE": "1", "CLAUDE_PID": "4242", executor.ManagedSettingsEnv: managed} {
		p.Env[name] = value
	}
	return p, managed
}

func diagnose(t *testing.T, p *testkit.Project, args ...string) *doctor.Report {
	t.Helper()
	var report doctor.Report
	p.Mach(append([]string{"doctor"}, args...)...).Into(&report)
	if len(report.Checks) == 0 {
		t.Fatalf("the doctor said no rows")
	}
	for _, r := range report.Checks {
		if strings.Contains(r.Detail, "not joined") {
			t.Errorf("row %s is not joined: %s", r.ID, r.Detail)
		}
	}
	return &report
}

// Every row runs: the session is found from CLAUDE_PID, the managed settings are read from the file named, and the
// executor's record follows them (recorded while they switch --plugin-dir off, cleared once they no longer do).
func TestTheDoctorRunsEveryJoinedRow(t *testing.T) {
	t.Parallel()
	p, managed := doctorProject(t)
	if err := os.WriteFile(managed, []byte(`{"disableSideloadFlags": true}`), 0o644); err != nil {
		t.Fatal(err)
	}
	report := diagnose(t, p, "--no-models")
	if r := report.Find("session"); r == nil || r.Status != doctor.OK || !strings.Contains(r.Detail, "CLAUDE_PID") {
		t.Errorf("session: %+v", r)
	}
	if r := report.Find("managed_settings"); r == nil || r.Status != doctor.Warn || !strings.Contains(r.Detail, managed) {
		t.Errorf("managed settings: %+v", r)
	}
	if r := report.Find("factory_executions"); r == nil || r.Status != doctor.Warn || !strings.Contains(r.Detail, "--plugin-dir") {
		t.Errorf("factory executions: %+v", r)
	}
	if r := report.Find("models"); r == nil || r.Status != doctor.NotChecked || !strings.Contains(r.Detail, "skipped") {
		t.Errorf("models, asked to skip: %+v", r)
	}
	record := executor.ReadCannotStart(p.Dir)
	if record == nil || record.SeenIn != "managed-settings" || record.Code != "plugin-dir-refused" {
		t.Fatalf("the executor's record: %+v", record)
	}

	if err := os.WriteFile(managed, []byte(`{}`), 0o644); err != nil {
		t.Fatal(err)
	}
	report = diagnose(t, p, "--no-models")
	if r := report.Find("managed_settings"); r == nil || r.Status != doctor.OK {
		t.Errorf("managed settings: %+v", r)
	}
	if r := report.Find("factory_executions"); r != nil {
		t.Errorf("a record only the settings made is still said: %+v", r)
	}
	if executor.ReadCannotStart(p.Dir) != nil {
		t.Error("the record the managed settings made was not cleared")
	}
}

// doctor --models asks each model through the claude on PATH, and this machine's record moves a tier off a model the
// account cannot use (models.Check).
func TestTheDoctorAsksTheModels(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in claude is a shell script")
	}
	p, _ := doctorProject(t)
	bin := t.TempDir()
	claude := `#!/bin/sh
case "$*" in
  *--version*) echo "2.1.0 (Claude Code)" ;;
  *"--model fable"*) echo '{"type":"result","is_error":true,"result":"model: fable not found"}'; exit 1 ;;
  *) echo '{"type":"result","is_error":false,"result":"OK"}' ;;
esac
`
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte(claude), 0o755); err != nil {
		t.Fatal(err)
	}
	p.Env["PATH"] = bin + string(os.PathListSeparator) + os.Getenv("PATH")
	report := diagnose(t, p, "--models")
	r := report.Find("models")
	if r == nil || r.Status != doctor.OK || !strings.Contains(r.Detail, "opus, sonnet, haiku answered") ||
		!strings.Contains(r.Detail, "planning now runs on opus instead of fable") {
		t.Fatalf("models: %+v", r)
	}
	state := models.Load(p.Dir)
	if gone, ok := state.Unusable["fable"]; !ok || gone.Code != "not-found" || gone.FoundBy != "the doctor's check" {
		t.Errorf("models.json: %+v", state.Unusable)
	}
	if len(state.Changes) != 1 || state.Changes[0].Used != "opus" {
		t.Errorf("models.json's changes: %+v", state.Changes)
	}
	var checked struct {
		At     string                   `json:"at"`
		Models map[string]models.Answer `json:"models"`
	}
	if err := json.Unmarshal(state.Checked, &checked); err != nil || len(checked.Models) != 4 {
		t.Errorf("models.json's check: %s", state.Checked)
	}
	// Within the week the record answers, and nothing is asked again.
	if err := os.Remove(filepath.Join(bin, "claude")); err != nil {
		t.Fatal(err)
	}
	if r := diagnose(t, p).Find("models"); r == nil || r.Status != doctor.OK || !strings.Contains(r.Detail, "planning now runs on opus") {
		t.Errorf("models from the record: %+v", r)
	}
}

// release status reads intake's integration branch and ledger.
func TestReleaseStatusReadsIntake(t *testing.T) {
	t.Parallel()
	p := fixture(t, "merged")
	status := answerOf(p.Mach("release", "status"))
	integration, _ := status["integration"].(map[string]any)
	if integration["branch"] != "main" || integration["commit"] != p.Git("rev-parse", "main") {
		t.Fatalf("%v", status)
	}
	if _, ok := status["epics"].([]any); !ok {
		t.Fatalf("no epics: %v", status)
	}
}
