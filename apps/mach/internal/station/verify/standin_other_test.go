//go:build !unix

package verify

import (
	"fmt"
	"os"
)

// standInApp has no stand-in apps here: the tests that start them run on Unix only.
func standInApp(role string, _ []string) int {
	fmt.Fprintln(os.Stderr, "no such stand-in here:", role)
	return 2
}
