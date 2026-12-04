package verify

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"time"

	"mach/internal/proc"
)

// Needs is what the verify station calls in other areas of MACH, as function values, so a test can give stand-ins. A
// need nobody supplied is said plainly where it is used: no neighbouring scenarios are chosen without ShippedSpecs (as
// 0.38.1 did without its helper), and verification goes on.
type Needs struct {
	// ShippedSpecs is the Factory's current-behaviour view at the integration branch's local head (0.38.1 shipped.read
	// with current.read_specs): every slice spec there with its header taken off, and the shipped rules no longer in
	// force. Not joined until the Factory's current-behaviour view is written.
	ShippedSpecs func(ctx context.Context, project string) (ShippedView, error)

	// System is what the station asks of the machine itself. Each nil field is the real thing.
	System System
}

// System is the machine as the station sees it: which programs are installed, and starting one for a moment to see
// whether a screen can be captured. Tests replace both so nothing real is started.
type System struct {
	// Which is the path of a program on PATH, or "" when it is not installed (0.38.1 verify.WHICH and
	// verify.BROWSER_WHICH).
	Which func(name string) string
	// Launch runs one program for the screen check and returns its exit code and everything it printed; timedOut when
	// it was stopped at the time limit (0.38.1 browser.launch, verify.BROWSER_LAUNCH).
	Launch func(ctx context.Context, argv []string, dir string, env []string, timeout time.Duration) (code int, timedOut bool, output string)
	// Self is the path of this program, which a check's driver calls as mach (os.Executable).
	Self func() (string, error)
}

// ShippedView is what the current-behaviour view gives for choosing neighbours.
type ShippedView struct {
	Commit string // the integration branch's commit; "" when there is none, and then Notes say why
	Branch string
	Notes  []string
	// Specs is every slice spec on the integration branch, by slice ID.
	Specs map[string]ShippedSpec
	// NotInForce is, by slice ID, the rule IDs of that slice a later shipped slice replaced or retired.
	NotInForce map[string][]string
}

// ShippedSpec is one shipped slice's spec.
type ShippedSpec struct {
	Path   string
	Text   string // without its header line
	EpicID string
}

func (s System) which(name string) string {
	if s.Which != nil {
		return s.Which(name)
	}
	path, err := exec.LookPath(name)
	if err != nil {
		return ""
	}
	return path
}

func (s System) self() (string, error) {
	if s.Self != nil {
		return s.Self()
	}
	return os.Executable()
}

func (s System) launch(ctx context.Context, argv []string, dir string, env []string, timeout time.Duration) (int, bool, string) {
	if s.Launch != nil {
		return s.Launch(ctx, argv, dir, env, timeout)
	}
	res, err := proc.Run(ctx, proc.Cmd{Argv: argv, Dir: dir, Env: env, Timeout: timeout})
	if err != nil {
		if _, ok := err.(*proc.NotFound); ok {
			return 127, false, err.Error() + ": " + argv[0]
		}
		return 126, false, err.Error()
	}
	if res.TimedOut {
		return 0, true, fmt.Sprintf("Still starting after %d seconds; stopped.", int(timeout.Seconds()))
	}
	return res.Code, false, res.Stdout + "\n" + res.Stderr
}
