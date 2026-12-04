//go:build unix

package policy

import (
	"io/fs"
	"syscall"
)

// ownerOf is the user ID that owns a file; -1 when it cannot be told.
func ownerOf(info fs.FileInfo) int {
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		return int(st.Uid)
	}
	return -1
}
