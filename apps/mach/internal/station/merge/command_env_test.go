package merge

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 0.38.1's tests/test_command_env.py StationWordsTest: the merge says, in its answer, a package cache MACH pointed elsewhere
// for the project's commands because the person's usual one cannot be written from here.
func TestTheMergeSaysAMovedCacheInItsAnswer(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("as root, a read-only folder refuses nothing")
	}
	if os.Getenv("npm_config_cache") != "" || os.Getenv("NPM_CONFIG_CACHE") != "" {
		t.Skip("this machine's own npm cache setting leaves the cache where it is")
	}
	f := fixture(t, "approved")
	npm := filepath.Join(t.TempDir(), "home", ".npm")
	if err := os.MkdirAll(npm, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.Chmod(npm, 0o555)
	t.Cleanup(func() { _ = os.Chmod(npm, 0o755) })
	f.Env["HOME"] = filepath.Dir(npm)
	f.commitMain(map[string]string{"package.json": "{}\n"}) // main moved: the merged result is tested again, as a Node project
	done := f.result("run", id)
	if done.Status != "MERGED" || len(done.Caches) != 1 || !strings.HasPrefix(done.Caches[0], "npm: its usual cache") {
		t.Fatalf("%s caches %v", done.Status, done.Caches)
	}
}
