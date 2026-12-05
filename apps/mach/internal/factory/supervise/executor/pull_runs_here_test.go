package executor

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"mach/internal/store"
	"mach/internal/testkit"
)

// From 0.38.1's tests/test_pull_runs_here.py CannotStartWordsTest and GiveBackTest: which endings say no execution can start
// here, an execution that really started told apart, and the one reading of the organization's managed settings.

func TestWhichEndingsSayNoExecutionCanStart(t *testing.T) {
	for _, c := range []struct{ text, code string }{
		{"error: --plugin-dir is disabled (disableSideloadFlags)", "plugin-dir-refused"},
		{"error: unknown option '--restricted'", "flag-missing"},
		{"error: unknown option '--colour'", ""},
		{"API Error: 529 overloaded_error", ""},
	} {
		got := CannotStartReason(c.text)
		if c.code == "" && got != nil || c.code != "" && (got == nil || got.Code != c.code) {
			t.Errorf("%q: %+v", c.text, got)
		}
	}
}

func TestAnExecutionThatReallyStartedIsToldApart(t *testing.T) {
	t.Parallel()
	p := testkit.New(t)
	RecordCannotStart(p.Dir, "flag-missing", "This Claude Code does not offer --restricted, which every Factory execution needs.", "probe", p.Now(), nil)
	id := "x0000000000ef"
	home, err := Folder(p.Dir, id)
	if err != nil {
		t.Fatal(err)
	}
	code := 0
	_ = store.Write(filepath.Join(home, "result.json"), Result{ExecutionID: id, Ended: "exited", ExitCode: &code})
	p.Write(".factory/local/executions/"+id+"/stream.jsonl", `{"type": "system", "subtype": "init", "session_id": "s"}`+"\n")
	p.Write(".factory/local/executions/"+id+"/stderr.log", "error: --plugin-dir is disabled (disableSideloadFlags)\n")
	if o := ReadOutcome(p.Dir, id, nil); !o.Initialized || o.CannotStart != nil {
		t.Errorf("it started for real: %+v", o)
	}
}

func TestTheManagedSettingsAreReadOneWay(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	write := func(name, text string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	off := write("off.json", `{"disableSideloadFlags": true}`)
	on := write("on.json", `{"permissions": {}, "disableSideloadFlags": false}`)
	broken := write("broken.json", `{not json`)
	missing := filepath.Join(dir, "missing.json")
	none := func(string) string { return "" }
	if path, read := SideloadSwitchedOff(none, []string{missing, broken, on, off}); path != off || !slices.Equal(read, []string{on, off}) {
		t.Errorf("the first file that switches it off, and every file read: %q %v", path, read)
	}
	if path, read := SideloadSwitchedOff(none, []string{missing}); path != "" || len(read) != 0 {
		t.Errorf("no managed settings file: %q %v", path, read)
	}
	// MACH_MANAGED_SETTINGS names the one file read instead of the computer's own.
	named := func(n string) string { return map[string]string{ManagedSettingsEnv: on}[n] }
	if path, read := SideloadSwitchedOff(named, []string{off}); path != "" || !slices.Equal(read, []string{on}) {
		t.Errorf("the named file only: %q %v", path, read)
	}
	if !slices.Contains(ManagedSettingsFiles(), "/etc/claude-code/managed-settings.json") {
		t.Error("the files Claude Code reads")
	}
}
