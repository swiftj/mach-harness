package product

import (
	"archive/tar"
	"context"
	"io"
	"os"
	"path/filepath"
	"strconv"

	"mach/internal/gitx"
	"mach/internal/store"
)

// FileAt is the bytes of the file at path (slash separated, from the repository's top) in the commit ref of the
// project's repository, read with Git without touching the checkout; nil when there is none or it is over limit bytes.
//
// It is read through `git archive --output`, a tar file in a folder of its own, not from Git's standard output: what a
// program prints reaches MACH as text (bytes that are not UTF-8 become U+FFFD), so a picture read from standard output
// would never be the picture committed.
func FileAt(ctx context.Context, project, ref, path string, limit int) []byte {
	repo := gitx.At(project)
	where := ref + ":" + path
	size, err := repo.Out(ctx, "cat-file", "-s", where)
	if n, convErr := strconv.Atoi(size); err != nil || convErr != nil || n > limit {
		return nil
	}
	factory := store.In(project).Factory()
	if err := os.MkdirAll(factory, 0o755); err != nil {
		return nil
	}
	dir, err := os.MkdirTemp(factory, ".file-at-") // inside the project's own .factory: no reading of TMPDIR
	if err != nil {
		return nil
	}
	defer os.RemoveAll(dir)
	out := filepath.Join(dir, "file.tar")
	if err := repo.Do(ctx, "archive", "--format=tar", "--output="+out, ref, "--", path); err != nil {
		return nil
	}
	f, err := os.Open(out)
	if err != nil {
		return nil
	}
	defer f.Close()
	r := tar.NewReader(f)
	for {
		h, err := r.Next()
		if err != nil {
			return nil
		}
		if h.Name != path || h.Typeflag != tar.TypeReg || h.Size > int64(limit) {
			continue
		}
		data, err := io.ReadAll(io.LimitReader(r, int64(limit)+1))
		if err != nil || len(data) > limit {
			return nil
		}
		return data
	}
}
