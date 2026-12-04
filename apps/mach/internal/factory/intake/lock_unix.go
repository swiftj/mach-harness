//go:build !windows

package intake

import "syscall"

// processAlive reports whether a process of this machine is still running.
func processAlive(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || err == syscall.EPERM
}
