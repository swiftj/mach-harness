package product

import (
	"os"
	"path/filepath"
	"time"

	"mach/internal/refusal"
	"mach/internal/store"
)

// CodeBusy is the refusal of a command that found another holding a file it changes.
const CodeBusy = "studio-busy"

// LockWait is how long a command waits for another to finish with a file before it is refused.
const LockWait = 5 * time.Second

// Hold takes the one-writer lock of a cache file (a sidecar "<file>.lock" beside it), held from reading the file to
// writing it. A second command waits up to wait and is then refused (studio-busy); it never hangs. The lock is
// released when the holder exits, however it exits, so a crash leaves nothing to clean up. what names the file for a
// person ("this PRD"). 0.38.1: one_writer.py held.
func Hold(path string, wait time.Duration, what string) (func(), error) {
	sidecar := path + ".lock"
	if IsLink(sidecar) {
		return nil, refusal.Newf(CodeBusy, "%s is a symbolic link.", sidecar).Then("Remove the link, then try again.")
	}
	if err := os.MkdirAll(filepath.Dir(sidecar), 0o755); err != nil {
		return nil, err
	}
	const step = 50 * time.Millisecond
	for tries := int(wait / step); ; tries-- {
		unlock, held, err := store.TryLock(sidecar)
		if err != nil {
			return nil, err
		}
		if !held {
			return unlock, nil
		}
		if tries <= 0 {
			return nil, refusal.Newf(CodeBusy, "Another Product Studio command is changing %s.", what).Then("Try again in a moment.")
		}
		time.Sleep(step)
	}
}
