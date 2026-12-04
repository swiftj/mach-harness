// Package store reads and writes MACH's records: the JSON files and event logs under a project's .factory folder and in
// each ticket's folder. Three rules hold for every record:
//
//  1. A record is written whole or not at all (a temporary file, synced, then renamed over the old one).
//  2. A record struct keeps the fields it does not know, so a program that reads a record written by another version
//     (0.38.1 included) and writes it back loses nothing. Give every record struct a field
//     `Rest jsontext.Value `json:",unknown"“.
//  3. Times are written by Stamp, in the one form every MACH version has written.
package store

import (
	"bufio"
	"bytes"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// Stamp is a time as records hold it: UTC, to the second, "2026-12-04T09:15:02+00:00".
func Stamp(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05") + "+00:00" }

// Time reads a stamp from a record. It also accepts a "Z" ending and fractions of a second. The zero time and false
// for anything else, an empty string included.
func Time(stamp string) (time.Time, bool) {
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05.999999999", "2006-01-02T15:04:05"} {
		if t, err := time.Parse(layout, stamp); err == nil {
			return t.UTC(), true
		}
	}
	return time.Time{}, false
}

// Missing reports whether err means the record is not there.
func Missing(err error) bool { return errors.Is(err, fs.ErrNotExist) }

// Read fills v from the JSON record at path. A missing record is an error for which Missing is true; a record that is
// not valid JSON, or not the shape v needs, is an error that names the file.
func Read(path string, v any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if err := Unmarshal(data, v); err != nil {
		return fmt.Errorf("%s cannot be read as a record: %w", path, err)
	}
	return nil
}

// ReadOr is Read for a record that may not exist yet: v is left as it was given (its defaults) and found is false.
func ReadOr(path string, v any) (found bool, err error) {
	if err = Read(path, v); Missing(err) {
		return false, nil
	}
	return err == nil, err
}

// Marshal is a record's bytes: two-space indent, fields in declaration order, map keys sorted, a final newline.
func Marshal(v any) ([]byte, error) {
	data, err := compact(v)
	if err != nil {
		return nil, err
	}
	value := jsontext.Value(data)
	if err := value.Indent(jsontext.WithIndent("  ")); err != nil {
		return nil, err
	}
	return append(value, '\n'), nil
}

// Write replaces the record at path with v, whole or not at all, creating the folder if needed.
func Write(path string, v any) error {
	data, err := Marshal(v)
	if err != nil {
		return fmt.Errorf("%s cannot be written: %w", path, err)
	}
	return WriteFile(path, data, 0o644)
}

// WriteFile replaces the file at path with data, whole or not at all.
func WriteFile(path string, data []byte, mode fs.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // a no-op once renamed
	if _, err = tmp.Write(data); err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(tmp.Name(), mode)
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// Update reads the record at path into v (left at its defaults if there is none), calls change, and writes it back,
// all under the record's lock so two processes cannot lose each other's change. If change returns an error nothing is
// written.
func Update[T any](path string, v *T, change func(*T) error) error {
	unlock, err := Lock(path + ".lock")
	if err != nil {
		return err
	}
	defer unlock()
	if _, err := ReadOr(path, v); err != nil {
		return err
	}
	if err := change(v); err != nil {
		return err
	}
	return Write(path, v)
}

// Append adds one event to the log at path as one line of JSON. Appends from several processes do not interleave.
func Append(path string, event any) error {
	line, err := compact(event)
	if err != nil {
		return fmt.Errorf("%s cannot be appended to: %w", path, err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	unlock, err := Lock(path + ".lock")
	if err != nil {
		return err
	}
	defer unlock()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, err = f.Write(append(line, '\n'))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

// Events reads the log at path, one T per line, oldest first. A missing log is no events. A line that is not valid JSON
// is skipped and counted in torn: a log's last line can be half written when its writer was killed, and one bad line
// must not hide the rest.
func Events[T any](path string) (events []T, torn int, err error) {
	f, err := os.Open(path)
	if Missing(err) {
		return nil, 0, nil
	}
	if err != nil {
		return nil, 0, err
	}
	defer f.Close()
	scan := bufio.NewScanner(f)
	scan.Buffer(make([]byte, 0, 64*1024), 64*1024*1024)
	for scan.Scan() {
		line := bytes.TrimSpace(scan.Bytes())
		if len(line) == 0 {
			continue
		}
		var event T
		if Unmarshal(line, &event) != nil {
			torn++
			continue
		}
		events = append(events, event)
	}
	return events, torn, scan.Err()
}
