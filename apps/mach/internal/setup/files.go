package setup

import (
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// The files an install writes travel inside the program. They live at the repository's root, outside this module, where
// go:embed cannot reach, so Fill copies them into files/ before a build. The folder holds one committed file,
// files/README.md, and is otherwise ignored by Git; a build made without filling it carries only that file, and
// `mach install` from it refuses (no-files).
//
//go:generate go run ./fill ../../../..
//go:embed all:files
var embedded embed.FS

// placeholder is the one file files/ holds in Git.
const placeholder = "README.md"

// Embedded is the files this build of mach carries, rooted at files/.
func Embedded() fs.FS {
	sub, err := fs.Sub(embedded, "files")
	if err != nil {
		panic(err) // the folder is named by the go:embed line above, so it is always there
	}
	return sub
}

// Carries reports whether fsys holds files to install: a build that was not filled holds only the placeholder.
func Carries(fsys fs.FS) bool {
	info, err := fs.Stat(fsys, "skills")
	return err == nil && info.IsDir()
}

// Fill makes dest hold what an install writes, copied from the MACH repository at root: every skill's SKILL.md and its
// assets/ and references/ (never scripts/), the agent definitions, the templates and the belt workflow. Everything in
// dest except the placeholder is replaced, so a file removed from the repository does not linger in a build. It is
// called from the go:generate line above (fill/main.go), from apps/mach/build.sh before go build, and from tests on a
// temporary folder.
func Fill(root, dest string) error {
	for _, need := range []string{"skills", "agents", "templates", "workflows"} {
		if info, err := os.Stat(filepath.Join(root, need)); err != nil || !info.IsDir() {
			return fmt.Errorf("%s is not a MACH repository: it has no %s folder", root, need)
		}
	}
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return err
	}
	entries, err := os.ReadDir(dest)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if e.Name() != placeholder {
			if err := os.RemoveAll(filepath.Join(dest, e.Name())); err != nil {
				return err
			}
		}
	}
	skills, err := os.ReadDir(filepath.Join(root, "skills"))
	if err != nil {
		return err
	}
	for _, s := range skills {
		if !s.IsDir() {
			continue
		}
		from := filepath.Join(root, "skills", s.Name())
		if err := copyFile(filepath.Join(from, "SKILL.md"), filepath.Join(dest, "skills", s.Name(), "SKILL.md")); err != nil {
			return err
		}
		for _, part := range []string{"assets", "references"} {
			if err := copyTree(filepath.Join(from, part), filepath.Join(dest, "skills", s.Name(), part)); err != nil {
				return err
			}
		}
	}
	for _, part := range []string{"agents", "templates", "workflows"} {
		if err := copyTree(filepath.Join(root, part), filepath.Join(dest, part)); err != nil {
			return err
		}
	}
	return nil
}

// skipped are names never copied: what an editor or Python leaves beside the files.
func skipped(name string) bool {
	return name == ".DS_Store" || name == "__pycache__" || strings.HasSuffix(name, ".pyc")
}

func copyTree(from, to string) error {
	if _, err := os.Stat(from); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return filepath.WalkDir(from, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if skipped(d.Name()) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(from, p)
		if err != nil {
			return err
		}
		return copyFile(p, filepath.Join(to, rel))
	})
}

func copyFile(from, to string) error {
	data, err := os.ReadFile(from)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return err
	}
	return os.WriteFile(to, data, 0o644)
}

// readFS is a file of the carried files, by slash path.
func readFS(fsys fs.FS, name string) ([]byte, error) { return fs.ReadFile(fsys, path.Clean(name)) }
