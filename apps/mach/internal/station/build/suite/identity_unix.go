//go:build !windows

package suite

import (
	"os"
	"syscall"
)

// fileIdentity is a file's inode number, or nil.
func fileIdentity(path string) *uint64 {
	info, err := os.Stat(path)
	if err != nil {
		return nil
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return nil
	}
	ino := uint64(st.Ino)
	return &ino
}
