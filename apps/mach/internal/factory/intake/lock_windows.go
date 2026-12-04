//go:build windows

package intake

// processAlive on Windows cannot be asked cheaply; a lock is taken over only once it is stale by its age.
func processAlive(pid int) bool { return true }
