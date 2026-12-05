package checks

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mach/internal/station/build/core"
)

// noisyOutput is a long failing run: setup chatter, the real message buried in the middle, and sandbox noise at the end.
func noisyOutput(middle string) string {
	var lines []string
	for n := 0; n < 150; n++ {
		lines = append(lines, fmt.Sprintf("setting up step %d", n))
	}
	lines = append(lines, middle)
	for n := 0; n < 150; n++ {
		lines = append(lines, fmt.Sprintf("checking file %d", n))
	}
	for n := 0; n < 60; n++ {
		lines = append(lines, "xcrun: error: couldn't create cache file '/var/folders/x/T/xcrun_db-AbCd' (errno=Operation not permitted)")
	}
	return strings.Join(lines, "\n")
}

// From tests/test_build_checks.py ExcerptTest: what every failing step shows of a command's output.
func TestTheFailureExcerpt(t *testing.T) {
	t.Parallel()
	if got := core.Excerpt("  one\ntwo error\n", core.ExcerptLimit); got != "one\ntwo error" {
		t.Errorf("short output is shown whole: %q", got)
	}
	shown := core.Excerpt(noisyOutput("[warn] Code style issues found in src/app.ts. Run Prettier with --write to fix."), core.ExcerptLimit)
	if len([]rune(shown)) > core.ExcerptLimit {
		t.Errorf("%d characters", len([]rune(shown)))
	}
	contains(t, shown, "Code style issues found in src/app.ts", "setting up step 0", "checking file 149", "checking file 0", "line(s) left out",
		"60 line(s) of known environment noise left out")
	if strings.Contains(shown, "xcrun_db") {
		t.Error("the noise is shown")
	}
	var errs []string
	for n := 0; n < 400; n++ {
		errs = append(errs, fmt.Sprintf("error %d: ", n)+strings.Repeat("x", 300))
	}
	shown = core.Excerpt(strings.Join(errs, "\n"), core.ExcerptLimit)
	if len([]rune(shown)) > core.ExcerptLimit {
		t.Errorf("%d characters", len([]rune(shown)))
	}
	contains(t, shown, "error 0:", "error 399:")
}

// From FailureExcerptTest: a failing project command shows its message, not only its end, and keeps the network hint
// while staying bounded.
func TestAFailingCommandShowsItsMessageAndTheNetworkHint(t *testing.T) {
	p := building(t)
	dir := t.TempDir()
	for name, middle := range map[string]string{"suite.txt": "FAILED tests/test_invite.py::test_invite - AssertionError: sent != None",
		"net.txt": "npm ERR! getaddrinfo ENOTFOUND registry.npmjs.org"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(noisyOutput(middle)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	p.Program("noisy", `cat "$1"; exit 1`)
	b := open(t, p)
	ran, err := b.RunCommand("noisy "+filepath.Join(dir, "suite.txt"), time.Minute, "")
	if err != nil || ran.Passed {
		t.Fatalf("%+v %v", ran, err)
	}
	contains(t, ran.OutputTail, "AssertionError: sent != None", "line(s) left out")
	if strings.Contains(ran.OutputTail, "xcrun_db") {
		t.Error("the noise is shown")
	}
	ran, err = b.RunCommand("noisy "+filepath.Join(dir, "net.txt"), time.Minute, "")
	if err != nil {
		t.Fatal(err)
	}
	contains(t, ran.OutputTail, "getaddrinfo ENOTFOUND", "MACH: a package download was refused")
	if len([]rune(ran.OutputTail)) > core.ExcerptLimit {
		t.Errorf("%d characters", len([]rune(ran.OutputTail)))
	}
}
