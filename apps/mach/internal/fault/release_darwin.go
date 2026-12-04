package fault

import "syscall"

// release is the kernel's release, as uname -r says it.
func release() string {
	r, _ := syscall.Sysctl("kern.osrelease")
	return r
}
