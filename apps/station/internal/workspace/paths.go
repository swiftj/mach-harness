package workspace

import (
	"os"
	"path/filepath"
)

// resolve is str(Path(p).resolve()) (strict=False): symlinks resolved as far as the path exists, the rest kept as written.
func resolve(p string) string {
	if !filepath.IsAbs(p) {
		if cwd, err := os.Getwd(); err == nil {
			p = filepath.Join(cwd, p)
		}
	}
	p = filepath.Clean(p)
	if real, err := filepath.EvalSymlinks(p); err == nil {
		return real
	}
	dir, base := filepath.Split(p)
	dir = filepath.Clean(dir)
	if dir == p || base == "" {
		return p
	}
	return filepath.Join(resolve(dir), base)
}

// exists is Path.exists() (follows symlinks).
func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func isFile(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.Mode().IsRegular()
}

func isDir(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.IsDir()
}

func isSymlink(p string) bool {
	info, err := os.Lstat(p)
	return err == nil && info.Mode()&os.ModeSymlink != 0
}

// rmtree is shutil.rmtree(p, ignore_errors=True): a symlink is refused (and the refusal ignored), so it is left alone.
func rmtree(p string) {
	if isSymlink(p) {
		return
	}
	_ = os.RemoveAll(p)
}

// pyJoin is Path(a) / b: an absolute b replaces a.
func pyJoin(a, b string) string {
	if filepath.IsAbs(b) {
		return filepath.Clean(b)
	}
	return filepath.Join(a, b)
}
