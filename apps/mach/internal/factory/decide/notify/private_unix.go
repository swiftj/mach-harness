//go:build !windows

package notify

import (
	"os"
	"syscall"
)

// privateProblem is why the setting file is not this user's own private file, or "".
func privateProblem(path string) string {
	info, err := os.Stat(path)
	if err != nil {
		return "The notification setting cannot be read."
	}
	if st, ok := info.Sys().(*syscall.Stat_t); ok && int(st.Uid) != os.Getuid() {
		return "The notification setting is not owned by the current user."
	}
	if info.Mode().Perm()&0o077 != 0 {
		return "The notification setting can be read or changed by other users of this machine. Set it again here."
	}
	return ""
}
