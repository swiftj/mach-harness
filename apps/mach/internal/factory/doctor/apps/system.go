package apps

import (
	"context"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"mach/internal/proc"
)

// programVersion is the release a program says it was built for ('<name> <release>' from --version); "" when it
// cannot say.
func programVersion(ctx context.Context, path string) string {
	r, err := proc.Run(ctx, proc.Cmd{Argv: []string{path, "--version"}, Timeout: 10 * time.Second})
	if err != nil || !r.OK() {
		return ""
	}
	words := strings.Fields(r.Stdout)
	if len(words) != 2 {
		return ""
	}
	return words[1]
}

// openInBrowser opens the link with this computer's own opener, the link as its one argument: "" when opened, or why not.
func openInBrowser(ctx context.Context, noStart bool, link string) string {
	if noStart {
		return "opening a browser is switched off in this environment (" + NoStartEnv + " is set)"
	}
	if !linkRE.MatchString(link) {
		return "the link is not one of MACH's own"
	}
	name := browserOpener()
	if name == "" {
		return "this computer has no browser opener MACH knows (open on macOS, xdg-open on Linux)"
	}
	path, err := exec.LookPath(name)
	if err != nil {
		return "this computer has no browser opener MACH knows (open on macOS, xdg-open on Linux)"
	}
	r, err := proc.Run(ctx, proc.Cmd{Argv: []string{path, link}, Timeout: 15 * time.Second})
	if err != nil {
		return filepath.Base(path) + " could not run"
	}
	if !r.OK() {
		return filepath.Base(path) + " did not open it"
	}
	return ""
}
