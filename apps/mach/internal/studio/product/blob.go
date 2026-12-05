package product

import (
	"context"
	"strconv"

	"mach/internal/gitx"
)

// GitBlob is a file's bytes exactly as Git holds it at where ("<ref>:<path>"), read without touching the checkout; nil
// when Git has no such file or it is larger than limit bytes. It is for pictures, so it reads bytes (gitx Bytes).
// 0.38.1: project_export._picture's git cat-file blob, read as bytes.
func GitBlob(ctx context.Context, project, where string, limit int) []byte {
	size, err := gitx.At(project).Out(ctx, "cat-file", "-s", where)
	if err != nil {
		return nil
	}
	n, err := strconv.Atoi(size)
	if err != nil || n > limit {
		return nil
	}
	out, err := gitx.At(project).Bytes(ctx, "cat-file", "blob", where)
	if err != nil || len(out) != n {
		return nil
	}
	return out
}
