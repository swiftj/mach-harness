//go:build windows

package work

import (
	"os"
	"time"
)

func openLog(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o644)
}

// lockLog has no lock to take here: records are written with "seq": null, as 0.38.1 wrote them where there was no flock.
func lockLog(*os.File, time.Duration) bool { return false }
