package joined_test

import (
	"os"
	"runtime"
	"strings"
	"testing"

	"mach/internal/factory/doctor"
	"mach/internal/testkit"
)

// The doctor on a whole install, through the real tree: a scratch project laid out as the installer leaves it, MACH's
// program at .factory/bin/mach a stand-in that answers its version (the doctor asks it, as the tree runs as another
// program), on the stand-in machine (a live Claude Code session, no managed settings).

func f3Doctor(t *testing.T, p *testkit.Project) *doctor.Report {
	t.Helper()
	var report doctor.Report
	p.Mach("doctor", "--no-models").Into(&report)
	if len(report.Checks) == 0 {
		t.Fatal("the doctor said no rows")
	}
	return &report
}

func f3Row(t *testing.T, report *doctor.Report, id string) *doctor.Row {
	t.Helper()
	r := report.Find(id)
	if r == nil {
		t.Fatalf("no %s row in %+v", id, report.Checks)
	}
	return r
}

// A healthy install has no failing row, and the rows about the install itself are ok: the program answers as the
// version the install record names, every file the record names matches its digest, MACH's files are kept out of Git,
// and a ticket's worktree can be made with Git's per-worktree settings on.
func TestTheDoctorFindsAHealthyInstallWhole(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in mach is a shell script")
	}
	p, _ := f3Installed(t, "0.50.0", false)
	report := f3Doctor(t, p)
	for _, r := range report.Checks {
		if r.Status == doctor.Fail {
			t.Errorf("a failing row on a healthy install: %+v", r)
		}
	}
	if report.Summary[doctor.Fail] != 0 {
		t.Errorf("summary: %v", report.Summary)
	}
	for _, id := range []string{"mach", "install.config", "install.manifest", "install.files", "install.git", "install.folders", "workspace", "session", "managed_settings"} {
		if r := f3Row(t, report, id); r.Status != doctor.OK {
			t.Errorf("%s: %+v", id, r)
		}
	}
	if r := f3Row(t, report, "mach"); !strings.Contains(r.Detail, "MACH 0.50.0") {
		t.Errorf("mach: %+v", r)
	}
}

// Each broken install has its own row that says what is wrong and what to do.
func TestTheDoctorNamesWhatIsBrokenInAnInstall(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in mach is a shell script")
	}
	cases := []struct {
		name   string
		break_ func(t *testing.T, p *testkit.Project)
		id     string
		status string
		detail []string
		fix    []string
		notFix []string
	}{
		{name: "no mach in .factory/bin",
			break_: func(t *testing.T, p *testkit.Project) {
				if err := os.Remove(p.Path(".factory/bin/mach")); err != nil {
					t.Fatal(err)
				}
			},
			id: "mach", status: doctor.Fail, detail: []string{".factory/bin/mach is not there"},
			fix: []string{"install.sh", ".factory/bin/mach"}},
		{name: "a program older than the install record",
			break_: func(t *testing.T, p *testkit.Project) { f3Program(t, p, ".factory/bin/mach", "0.49.0") },
			id:     "mach", status: doctor.Warn, detail: []string{"MACH 0.49.0", "MACH 0.50.0"},
			fix: []string{".factory/bin/mach upgrade", "MACH 0.50.0"}},
		{name: "a program newer than the install record",
			break_: func(t *testing.T, p *testkit.Project) { f3Program(t, p, ".factory/bin/mach", "0.51.0") },
			id:     "mach", status: doctor.Warn, detail: []string{"MACH 0.51.0", "MACH 0.50.0"},
			fix: []string{".factory/bin/mach install", "MACH 0.51.0"}},
		{name: "a program that does not answer its version",
			break_: func(t *testing.T, p *testkit.Project) {
				p.Write(".factory/bin/mach", "#!/bin/sh\nexit 3\n")
				if err := os.Chmod(p.Path(".factory/bin/mach"), 0o755); err != nil {
					t.Fatal(err)
				}
			},
			id: "mach", status: doctor.Fail, detail: []string{"exited with status 3"}, fix: []string{"install.sh"}},
		// The installer turns extensions.worktreeConfig on (f3Installed does too). With it on and Git refused the writes a
		// ticket's checkout needs (as a sandbox protecting the repository's Git folders refuses them), the fix names
		// what to allow, never the setting that is already on.
		{name: "extensions.worktreeConfig already on and Git refused",
			break_: func(t *testing.T, p *testkit.Project) {
				if os.Geteuid() == 0 {
					t.Skip("a read-only folder refuses nothing to root")
				}
				for _, dir := range []string{".git/worktrees", ".factory/worktrees"} {
					if err := os.MkdirAll(p.Path(dir), 0o755); err != nil {
						t.Fatal(err)
					}
					if err := os.Chmod(p.Path(dir), 0o555); err != nil {
						t.Fatal(err)
					}
					t.Cleanup(func() { _ = os.Chmod(p.Path(dir), 0o755) })
				}
			},
			id: "workspace", status: doctor.Fail, detail: []string{"Git could neither make a worktree here"},
			fix:    []string{"extensions.worktreeConfig is already on in this repository", ".git/worktrees", ".factory/worktrees"},
			notFix: []string{"git config extensions.worktreeConfig true"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			p, _ := f3Installed(t, "0.50.0", false)
			c.break_(t, p)
			report := f3Doctor(t, p)
			r := f3Row(t, report, c.id)
			if r.Status != c.status {
				t.Errorf("status %s, want %s: %+v", r.Status, c.status, r)
			}
			for _, w := range c.detail {
				if !strings.Contains(r.Detail, w) {
					t.Errorf("the detail does not say %q: %s", w, r.Detail)
				}
			}
			if r.Fix == "" {
				t.Errorf("no fix: %+v", r)
			}
			for _, w := range c.fix {
				if !strings.Contains(r.Fix, w) {
					t.Errorf("the fix does not say %q: %s", w, r.Fix)
				}
			}
			for _, w := range c.notFix {
				if strings.Contains(r.Fix, w) {
					t.Errorf("the fix says %q: %s", w, r.Fix)
				}
			}
			if c.status == doctor.Fail && report.Summary[doctor.Fail] == 0 {
				t.Errorf("summary: %v", report.Summary)
			}
		})
	}
}
