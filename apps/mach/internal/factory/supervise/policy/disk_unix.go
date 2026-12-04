//go:build unix

package policy

import "syscall"

// freeMB is the free space, in megabytes, on the disk that holds dir.
func freeMB(dir string) (int64, bool) {
	var st syscall.Statfs_t
	if syscall.Statfs(dir, &st) != nil {
		return 0, false
	}
	return int64(st.Bavail) * int64(st.Bsize) / (1024 * 1024), true
}
