package doctor

import (
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"mach/internal/cli"
	"mach/internal/testkit"
)

// The doctor reads every 0.38.1 project as 0.38.1 left it, its ticket records included, and changes none of them.
func TestThe0381ProjectsAreReadAndLeftAsTheyWere(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-ins are shell scripts")
	}
	for _, name := range testkit.Fixtures() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p := testkit.Fixture(t, name)
			w := &world{t: t, p: p, bin: t.TempDir()}
			program, err := exec.LookPath("git")
			if err != nil {
				t.Skip("Git is needed")
			}
			os.Symlink(program, filepath.Join(w.bin, "git"))
			p.Env["PATH"], p.Env[ExecutionEnv] = w.bin, ""
			w.needs = Needs{Version: "0.50.0"}
			p.Root = &cli.Command{Name: "mach", Sub: Commands(w.needs)}
			before := snapshot(p.Path(".factory", "worktrees"))
			_, rows, _ := w.doctor("--quick")
			if rows["install"].Status == Fail || rows["git"].Status != OK {
				t.Errorf("install %+v, Git %+v", rows["install"], rows["git"])
			}
			if c := rows["workspace.count"]; c.Status == NotChecked || strings.Contains(c.Detail, "with no ticket") {
				t.Errorf("a 0.38.1 ticket was not read: %+v", c)
			}
			if after := snapshot(p.Path(".factory", "worktrees")); after != before {
				t.Error("a ticket's records changed")
			}
		})
	}
}

// snapshot is every file's name and digest under dir, outside the working copies.
func snapshot(dir string) string {
	var b strings.Builder
	filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		if info.IsDir() && info.Name() == "repo" {
			return filepath.SkipDir
		}
		if info.Mode().IsRegular() {
			data, _ := os.ReadFile(path)
			fmt.Fprintf(&b, "%s %x\n", path, sha256.Sum256(data))
		}
		return nil
	})
	return b.String()
}
