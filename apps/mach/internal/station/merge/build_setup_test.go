package merge

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"mach/internal/answer"
	"mach/internal/cli"
	"mach/internal/proc"
)

// 0.38.1's tests/test_build_setup.py MergeSetupTest and MergeRunSetupTest: after a merge that changed dependency files, the
// merge station runs the recorded setup command in the project's own folder. A setup that fails never fails the merge.

// setupTool is a setup command that writes the folder it ran in to a log, and ends with code (0: it finishes).
type setupTool struct {
	script, log string
}

func newSetupTool(t *testing.T) *setupTool {
	t.Helper()
	dir := t.TempDir()
	s := &setupTool{script: filepath.Join(dir, "setup_step.sh"), log: filepath.Join(dir, "setup.log")}
	body := "pwd -P >> \"$1\"\nif [ -n \"$2\" ] && [ \"$2\" != 0 ]; then echo 'setup could not reach the package index' >&2; exit \"$2\"; fi\n"
	if err := os.WriteFile(s.script, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return s
}

func (s *setupTool) command(code int) string {
	return "sh " + proc.Quote(s.script) + " " + proc.Quote(s.log) + " " + strconv.Itoa(code)
}

func (s *setupTool) ranIn() []string {
	data, _ := os.ReadFile(s.log)
	return strings.Fields(string(data))
}

// job is the merge station's view of the fixture's ticket, for a test that looks at it directly.
func (f *fx) job() *job {
	f.t.Helper()
	var out bytes.Buffer
	c := &cli.Call{Context: context.Background(), Project: f.Dir, Out: &answer.Out{Stdout: &out, Stderr: &out}, Env: os.Getenv,
		Environ: f.Environ(), Now: f.Now, Dir: f.Dir}
	j, err := open(c, f.stand.needs(), id)
	if err != nil {
		f.t.Fatal(err)
	}
	return j
}

// recordSetup writes the setup command into the ticket's build.json, as the build station records it.
func (f *fx) recordSetup(command string) {
	f.edit(f.cellDir("build.json"), func(m map[string]any) { m["setup_cmd"] = command })
}

func TestNoDependencyChangeRunsNoSetup(t *testing.T) {
	t.Parallel()
	f := fixture(t, "approved")
	tool := newSetupTool(t)
	before := strings.TrimSpace(f.Git("rev-parse", "HEAD"))
	f.commitMain(map[string]string{"README.md": "# Changed\n"})
	f.recordSetup(tool.command(0))
	if done := f.job().setupAfterMerge(before); done != nil {
		t.Fatalf("%+v", done)
	}
	if len(tool.ranIn()) != 0 {
		t.Fatal("the setup ran")
	}
}

func TestAChangedLockfileRunsTheRecordedSetupInTheProject(t *testing.T) {
	t.Parallel()
	f := fixture(t, "approved")
	tool := newSetupTool(t)
	before := strings.TrimSpace(f.Git("rev-parse", "HEAD"))
	f.commitMain(map[string]string{"web/package.json": "{}\n", "web/pnpm-lock.yaml": "lockfileVersion: 9\n", "README.md": "# Changed\n"})
	f.recordSetup(tool.command(0))
	done := f.job().setupAfterMerge(before)
	if done == nil || strings.Join(done.Files, ",") != "web/package.json,web/pnpm-lock.yaml" || !done.Ran || done.Passed == nil || !*done.Passed {
		t.Fatalf("%+v", done)
	}
	if ran := tool.ranIn(); len(ran) != 1 || ran[0] != f.Dir {
		t.Fatalf("ran in %v, not %s", ran, f.Dir)
	}
}

func TestAFailingSetupIsOneSentenceAndTheSettingsNameItWhenTheBuildDidNot(t *testing.T) {
	t.Parallel()
	f := fixture(t, "approved")
	tool := newSetupTool(t)
	before := strings.TrimSpace(f.Git("rev-parse", "HEAD"))
	f.commitMain(map[string]string{"requirements.txt": "requests\n"})
	f.config(`{"build": {"commands": {"setup": ` + strconv.Quote(tool.command(2)) + `}}}`)
	done := f.job().setupAfterMerge(before)
	if done == nil || done.Passed == nil || *done.Passed || !done.Ran {
		t.Fatalf("%+v", done)
	}
	if !strings.HasPrefix(done.Note, "Dependencies changed; the setup command did not finish: it ended with exit code 2.") ||
		strings.Contains(done.Note, "—") || !strings.Contains(done.OutputTail, "setup could not reach the package index") {
		t.Fatalf("%+v", done)
	}

	// With no build.json at all, the settings' command is the one.
	if err := os.Remove(f.cellDir("build.json")); err != nil {
		t.Fatal(err)
	}
	if again := f.job().setupAfterMerge(before); again == nil || again.Passed == nil || *again.Passed {
		t.Fatalf("%+v", again)
	}
}

func TestWithoutASetupCommandTheChangeIsSaid(t *testing.T) {
	t.Parallel()
	f := fixture(t, "approved")
	before := strings.TrimSpace(f.Git("rev-parse", "HEAD"))
	f.commitMain(map[string]string{"go.mod": "module x\n"})
	f.edit(f.cellDir("build.json"), func(m map[string]any) { delete(m, "setup_cmd") })
	done := f.job().setupAfterMerge(before)
	if done == nil || strings.Join(done.Files, ",") != "go.mod" || done.Ran || !strings.Contains(done.Note, "no setup command is recorded") {
		t.Fatalf("%+v", done)
	}
}

func TestAMergeThatChangedDependenciesSetsTheMainCheckoutUp(t *testing.T) {
	t.Parallel()
	f := fixture(t, "approved")
	f.config(`{"merge": {"mode": "auto"}}`)
	tool := newSetupTool(t)
	f.recordSetup(tool.command(5))
	// The ticket's own work changed a dependency file, and was approved as it is.
	f.commitWork("package.json", "{}\n")
	head := f.head()
	f.edit(f.cellDir("review", "decision.json"), func(m map[string]any) { m["head"] = head })
	done := f.result("run", id)
	if done.Status != "MERGED" {
		t.Fatalf("a setup that fails never fails the merge: %+v", done)
	}
	if ran := tool.ranIn(); len(ran) != 1 || ran[0] != f.Dir {
		t.Fatalf("ran in %v, not %s", ran, f.Dir)
	}
	if done.Dependencies == nil || !strings.HasPrefix(done.Dependencies.Note, "Dependencies changed; the setup command did not finish") {
		t.Fatalf("%+v", done.Dependencies)
	}
	if f.cell()["stage"] != "merged" {
		t.Fatal(f.cell()["stage"])
	}
}
