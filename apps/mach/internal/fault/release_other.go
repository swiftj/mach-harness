//go:build !darwin

package fault

import (
	"os"
	"strings"
)

// release is the kernel's release where the system says it in a file (Linux); "" elsewhere.
func release() string {
	data, err := os.ReadFile("/proc/sys/kernel/osrelease")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}
