//go:build windows

package store

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// Lock on Windows holds a file created exclusively beside the record and removed on unlock. Unlike the Unix lock it is
// not released if the process dies, so one older than a minute is taken to be left over and is removed.
func Lock(path string) (unlock func(), err error) {
	for {
		unlock, held, err := TryLock(path)
		if err != nil || !held {
			return unlock, err
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TryLock(path string) (unlock func(), held bool, err error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, false, err
	}
	held_ := path + ".held"
	f, err := os.OpenFile(held_, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if errors.Is(err, fs.ErrExist) {
		if info, serr := os.Stat(held_); serr == nil && time.Since(info.ModTime()) > time.Minute {
			_ = os.Remove(held_)
		}
		return nil, true, nil
	}
	if err != nil {
		return nil, false, err
	}
	f.Close()
	return func() { _ = os.Remove(held_) }, false, nil
}
