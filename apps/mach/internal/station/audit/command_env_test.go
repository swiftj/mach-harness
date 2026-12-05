package audit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mach/internal/testkit"
)

// 0.38.1's tests/test_command_env.py StationWordsTest: the audit says a moved package cache once, in its report.

// npmProject is a Node project whose commands run a stand-in npm, with the person's home as given.
func npmProject(t *testing.T, sandboxed bool) *testkit.Project {
	t.Helper()
	p := project(t, map[string]string{"package.json": "{}", "README.md": "x\n"})
	p.Program("npm", "exit 0")
	home := filepath.Join(t.TempDir(), "home")
	if err := os.MkdirAll(filepath.Join(home, ".npm"), 0o755); err != nil {
		t.Fatal(err)
	}
	p.Env["HOME"] = home
	if sandboxed {
		if os.Geteuid() == 0 {
			t.Skip("as root, a read-only folder refuses nothing")
		}
		npm := filepath.Join(home, ".npm")
		_ = os.Chmod(npm, 0o555)
		t.Cleanup(func() { _ = os.Chmod(npm, 0o755) })
	}
	return p
}

func TestTheAuditSaysAMovedCacheOnceThoughThreeCommandsRan(t *testing.T) {
	if os.Getenv("npm_config_cache") != "" || os.Getenv("NPM_CONFIG_CACHE") != "" {
		t.Skip("this machine's own npm cache setting leaves the cache where it is")
	}
	p := npmProject(t, true)
	r := audit(t, p, "--build-cmd", "npm run build", "--test-cmd", "npm test", "--lint-cmd", "npm run lint")
	if len(r.Caches) != 1 || r.Caches[0].Variable != "npm_config_cache" {
		t.Fatalf("caches %+v", r.Caches)
	}
	var said []string
	for _, n := range r.Notes {
		if strings.HasPrefix(n, "npm: its usual cache") {
			said = append(said, n)
		}
	}
	if len(said) != 1 || r.Notes[0] != said[0] {
		t.Fatalf("said once, first in the notes: %v", r.Notes)
	}
}

func TestTheAuditSaysNothingWhenNoCacheWasMoved(t *testing.T) {
	p := npmProject(t, false)
	r := audit(t, p, "--test-cmd", "npm test")
	if r.Caches != nil {
		t.Fatalf("caches %+v", r.Caches)
	}
	for _, n := range r.Notes {
		if strings.Contains(n, "cache") {
			t.Errorf("a note about a cache: %s", n)
		}
	}
}
