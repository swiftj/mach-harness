//go:build windows

package verify

import (
	"os"
	"os/exec"
)

// ownGroup does nothing on Windows: a driver is ended by its process alone.
func ownGroup(cmd *exec.Cmd) {}

// endGroup ends the driver's process.
func endGroup(pid int, exited <-chan struct{}) {
	if p, err := os.FindProcess(pid); err == nil {
		p.Kill()
	}
}
