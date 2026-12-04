package idea

import (
	"errors"
	"io"
	"path/filepath"
)

func isAbs(p string) bool       { return filepath.IsAbs(p) }
func join(dir, p string) string { return filepath.Join(dir, p) }

// readFull reads until buf is full or the reader ends.
func readFull(r io.Reader, buf []byte) (int, error) {
	n, err := io.ReadFull(r, buf)
	if errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) {
		return n, nil
	}
	return n, err
}
