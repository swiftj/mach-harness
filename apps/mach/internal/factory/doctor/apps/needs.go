package apps

import (
	"context"
	"os"
	"time"
)

// Needs is what this package needs from the rest of mach. The lead fills it when the package joins the tree.
type Needs struct {
	// Version is this mach's own release: the release whose apps belong in the project. 0.38.1: app.py
	// installed_version (the plugin's or the install record's version). "dev" for a local build.
	Version string
	// Mach is the path of the mach program the apps are started with (--mach), taken when the tree is built
	// (os.Executable), never below a command's Run. "" leaves --mach out.
	Mach string
	// Checkout is a MACH checkout this mach was built in, where apps/studio/bin and apps/observer/bin hold local
	// builds; "" when there is none. 0.38.1: app.py mach_root, for a plugin or checkout.
	Checkout string
	// Plugin reports whether MACH is used here as a Claude Code plugin, so a person types /mach:studio and
	// /mach:run floor rather than /mach-studio and /mach floor. Nil: the project install's forms. 0.38.1: app.py
	// plugin_form.
	Plugin func(project string) bool
	// Programs brings one of MACH's programs in the project to a release, with the same download and checks as
	// installing, and says whether a newer release exists when newer is set. 0.38.1: `mach-installer programs
	// --project P --only <program> --release R --json [--newer]` (app.py choose_program). The setup area's
	// `mach programs` (step 5). Nil: nothing is fetched, and the answer says so.
	Programs func(ctx context.Context, project, program, release string, newer bool) (ProgramsResult, error)
	// System is how this package starts, finds, signals and opens; nil for this computer's own (RealSystem). Tests
	// give their own, so no test can start a program, signal one or open a browser.
	System *System
}

// ProgramsResult is what bringing one program up to date found (0.38.1: one entry of `programs --json`, and its
// "newer").
type ProgramsResult struct {
	Updated bool   // a verified download replaced the program
	Problem string // why it could not be checked or fetched, as a sentence; "" when none
	Newer   string // a newer release of MACH, when one was asked for and exists
}

// Process is one row of the process list.
type Process struct {
	PID     int
	Command string // its whole command line
}

// System is everything this package does to the computer, so a test can give its own.
type System struct {
	Start          func(argv []string, dir, log string) (pid int, err error) // detached, its own session, output appended to log
	Alive          func(pid int) bool
	CommandLine    func(ctx context.Context, pid int) string // "" when it cannot be read
	Processes      func(ctx context.Context) []Process
	ProgramName    func(ctx context.Context, pid int) string // the file name of the program it runs
	LockHolders    func(ctx context.Context, path string) []int
	Signal         func(pid int, kill bool) error                // asked to end (SIGTERM), or killed
	LockHeld       func(path string) bool                        // never creates the file
	Open           func(ctx context.Context, link string) string // "" when opened, else why not
	ProgramVersion func(ctx context.Context, path string) string // what '<path> --version' says after the name; "" when it cannot say
	Sleep          func(time.Duration)
	Self           int // this process

	StartWait, StopWait, KillWait, FreshWait, Poll time.Duration
}

// Waits are the times 0.38.1 gives a program: to show its link, to let go of its lock when asked and when killed, and
// to make a fresh link after a browser spent one.
const (
	StartWait = 30 * time.Second
	StopWait  = 20 * time.Second // Product Studio ends its interviews first
	KillWait  = 5 * time.Second
	FreshWait = 5 * time.Second
	Poll      = 100 * time.Millisecond
)

// RealSystem is this computer's own, honouring MACH_APP_NO_START read through env.
func RealSystem(env func(string) string) System {
	noStart := env != nil && env(NoStartEnv) != ""
	return System{
		Start:          func(argv []string, dir, log string) (int, error) { return startDetached(noStart, argv, dir, log) },
		Alive:          processAlive,
		CommandLine:    commandLine,
		Processes:      allProcesses,
		ProgramName:    programName,
		LockHolders:    lockHolders,
		Signal:         func(pid int, kill bool) error { return signalProcess(noStart, pid, kill) },
		LockHeld:       lockHeld,
		Open:           func(ctx context.Context, link string) string { return openInBrowser(ctx, noStart, link) },
		ProgramVersion: programVersion,
		Sleep:          time.Sleep,
		Self:           os.Getpid(),
		StartWait:      StartWait, StopWait: StopWait, KillWait: KillWait, FreshWait: FreshWait, Poll: Poll,
	}
}

func (n Needs) system(env func(string) string) System {
	if n.System != nil {
		return *n.System
	}
	return RealSystem(env)
}
