package faults

import "syscall"

// uname is os.uname()'s sysname, release and machine, as platform.system(), release() and machine() give them.
func uname() (string, string, string) {
	system, _ := syscall.Sysctl("kern.ostype")
	release, _ := syscall.Sysctl("kern.osrelease")
	machine, _ := syscall.Sysctl("hw.machine")
	return system, release, machine
}
