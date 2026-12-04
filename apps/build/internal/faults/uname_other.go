//go:build !darwin && !linux

package faults

import "runtime"

// uname: where there is no uname, the system's name as Go knows it.
func uname() (string, string, string) { return runtime.GOOS, "", runtime.GOARCH }
