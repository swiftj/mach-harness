package main

import (
	"fmt"
	"os"
)

// run is build.py's main(argv): replaced by the port (internal/build).
func run(argv []string) int {
	fmt.Fprintln(os.Stderr, "mach-build: not built yet")
	return 70
}
