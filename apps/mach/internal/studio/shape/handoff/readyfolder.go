package handoff

import (
	"fmt"
	"os"
	"path/filepath"

	"mach/internal/refusal"
)

// The ready folder, product/ready/ in the draft workspace, is what is handed over without GitHub for a person to
// commit: a slice's folder, PRINCIPLES/, NEEDS/, DESIGN/DES-NN/. This package is its one writer.

// ReadyPath is a path under the ready folder of the project's draft workspace.
func ReadyPath(project string, name ...string) string {
	return filepath.Join(append([]string{project, ".factory", "studio", "draft", "product", "ready"}, name...)...)
}

// WriteReady writes one folder under the ready folder whole (name: its path under product/ready/, such as "DESIGN",
// "DES-01"): the files (names may hold "/") into a new folder beside it first, then renamed over the old one, so a
// reader never sees half of it. A ready folder that is a symbolic link is refused; one at the target is replaced, never
// followed.
func WriteReady(project string, files map[string][]byte, name ...string) (string, error) {
	if len(name) == 0 {
		return "", fmt.Errorf("writing the ready folder: no folder named")
	}
	root := ReadyPath(project)
	if fi, err := os.Lstat(root); err == nil && fi.Mode()&os.ModeSymlink != 0 {
		return "", refusal.Newf("symbolic-link", "%s is a symbolic link. Product Studio only works in a real folder inside the project.", root).
			Then("Replace it with a real folder.")
	}
	target := ReadyPath(project, name...)
	if err := replaceFolder(target, files); err != nil {
		return "", fmt.Errorf("writing the ready folder %s: %w", target, err)
	}
	return target, nil
}
