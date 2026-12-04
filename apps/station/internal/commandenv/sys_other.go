//go:build !unix

package commandenv

import "os"

// readable is os.access(path, os.R_OK).
func readable(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	f.Close()
	return true
}

// lockFile: where there is no fcntl, the numbers are kept without a lock, as in Python.
func lockFile(f *os.File) (func(), error) { return func() {}, nil }

func getuid() int { return 0 }
