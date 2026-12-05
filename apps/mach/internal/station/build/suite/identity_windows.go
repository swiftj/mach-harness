//go:build windows

package suite

// fileIdentity is nil on Windows: a working copy made again at the same path is told apart by its dependency files only.
func fileIdentity(string) *uint64 { return nil }
