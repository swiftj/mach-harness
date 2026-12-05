package doctor

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mach/internal/factory/supervise/executor"
)

// From 0.38.1's tests/test_pull_runs_here.py ManagedSettingsTest: the doctor reads the organization's managed settings the same
// way pull and the supervisor do (executor.SideloadSwitchedOff, as the program joins it), from the file
// MACH_MANAGED_SETTINGS names in a test.
func TestTheDoctorReadsTheManagedSettingsAsPullDoes(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.healthy(nil)
	managed := filepath.Join(t.TempDir(), "managed-settings.json")
	if err := os.WriteFile(managed, []byte(`{"disableSideloadFlags": true}`), 0o644); err != nil {
		t.Fatal(err)
	}
	w.p.Env[executor.ManagedSettingsEnv] = managed
	n := w.needs
	n.Sideload = func(env func(string) string) (string, []string) {
		return executor.SideloadSwitchedOff(env, executor.ManagedSettingsFiles())
	}
	s := w.session(Options{})
	s.needs = n
	if got := s.checkManagedSettings()[0]; got.Status != Warn || !strings.Contains(got.Detail, "disableSideloadFlags in "+managed) {
		t.Errorf("the row names the file: %+v", got)
	}
	in := Input{Project: w.p.Dir, Env: func(name string) string { return w.p.Env[name] }, Environ: w.p.Environ(), Now: w.p.Now}
	got, err := Background(context.Background(), in, n)
	if err != nil || got.CanRun || got.Code != PluginDirRefused || got.SeenIn != "managed-settings" || got.Why != executor.ManagedRefusal(managed, executor.SideloadKey) {
		t.Errorf("readiness says what pull says: %+v %v", got, err)
	}
}
