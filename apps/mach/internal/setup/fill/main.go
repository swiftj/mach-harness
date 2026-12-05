// fill copies the files `mach install` writes from the MACH repository into internal/setup/files, so the next build
// carries them. Usage, from apps/mach: go run ./internal/setup/fill <repository root> [<destination>]
// The destination defaults to internal/setup/files beside this program's package.
package main

import (
	"fmt"
	"os"
	"path/filepath"

	"mach/internal/setup"
)

func main() {
	if len(os.Args) < 2 || len(os.Args) > 3 {
		fmt.Fprintln(os.Stderr, "usage: fill <MACH repository root> [<destination>]")
		os.Exit(2)
	}
	root, err := filepath.Abs(os.Args[1])
	if err != nil {
		fmt.Fprintln(os.Stderr, "fill:", err)
		os.Exit(1)
	}
	dest := filepath.Join(root, "apps", "mach", "internal", "setup", "files")
	if len(os.Args) == 3 {
		dest = os.Args[2]
	}
	if err := setup.Fill(root, dest); err != nil {
		fmt.Fprintln(os.Stderr, "fill:", err)
		os.Exit(1)
	}
}
