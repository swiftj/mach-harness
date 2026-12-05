package build

import (
	"mach/internal/testkit"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 0.38.1's tests/test_command_env.py StationWordsTest: the build's start says, in its answer, a package cache MACH pointed
// elsewhere because the person's usual one cannot be written from here.

func TestTheBuildsStartSaysAMovedCacheInItsAnswer(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("as root, a read-only folder refuses nothing")
	}
	if os.Getenv("npm_config_cache") != "" || os.Getenv("NPM_CONFIG_CACHE") != "" {
		t.Skip("this machine's own npm cache setting leaves the cache where it is")
	}
	f := newFixture(t, "planned")
	f.Write("package.json", "{}\n")
	f.Commit("a Node project too")
	f.audit()
	npm := filepath.Join(t.TempDir(), "home", ".npm")
	if err := os.MkdirAll(npm, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.Chmod(npm, 0o555)
	t.Cleanup(func() { _ = os.Chmod(npm, 0o755) })
	f.Env["HOME"] = filepath.Dir(npm)
	var a StartAnswer
	f.Mach("build", "start", ticket).OK().Into(&a)
	if len(a.Caches) != 1 || !strings.HasPrefix(a.Caches[0], "npm: its usual cache") {
		t.Fatalf("caches %v", a.Caches)
	}
}
