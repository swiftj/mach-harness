package product

import (
	"bytes"
	"context"
	"strconv"

	"mach/internal/gitx"
	"mach/internal/proc"
)

// GitBlob is a file's bytes exactly as Git holds it at where ("<ref>:<path>"), read without touching the checkout; nil
// when Git has no such file or it is larger than limit bytes. It is for pictures: gitx gives a command's output as
// text, in which bytes that are not UTF-8 become U+FFFD, so a picture read through it is never the approved one.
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
	var out bytes.Buffer
	res, err := proc.Run(ctx, proc.Cmd{Argv: []string{"git", "cat-file", "blob", where}, Dir: project,
		Env: proc.Env("GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0", "LC_ALL=C", "LANGUAGE"), Timeout: gitx.Timeout, Stdout: &out})
	if err != nil || !res.OK() || out.Len() != n {
		return nil
	}
	return out.Bytes()
}
