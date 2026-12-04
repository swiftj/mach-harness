//go:build windows

package policy

// freeMB: not read on Windows; the check then counts the disk as roomy enough.
func freeMB(string) (int64, bool) { return 0, false }
