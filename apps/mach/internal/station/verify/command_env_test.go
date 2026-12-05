package verify

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 0.38.1's tests/test_command_env.py StationWordsTest: verification's start says a package cache MACH pointed elsewhere for the
// project's commands because the person's usual one cannot be written from here.
func TestVerificationSaysAMovedCacheAtItsStart(t *testing.T) {
	f := built(t)
	if os.Geteuid() == 0 {
		t.Skip("as root, a read-only folder refuses nothing")
	}
	if os.Getenv("npm_config_cache") != "" || os.Getenv("NPM_CONFIG_CACHE") != "" {
		t.Skip("this machine's own npm cache setting leaves the cache where it is")
	}
	npm := filepath.Join(t.TempDir(), "home", ".npm")
	if err := os.MkdirAll(npm, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.Chmod(npm, 0o555)
	t.Cleanup(func() { _ = os.Chmod(npm, 0o755) })
	f.p.Env["HOME"] = filepath.Dir(npm)
	f.p.Write("package.json", "{}\n") // the project's own folder holds a Node project
	caches := strs(f.start()["caches"])
	if len(caches) != 1 || !strings.HasPrefix(caches[0], "npm: its usual cache") {
		t.Fatalf("caches %v", caches)
	}
}
