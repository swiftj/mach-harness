package main

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Nothing in this host may run or name the engineering line: Product Studio and that authority
// stay separate (contract section 5). This scans every Go source file and the embedded web app.
//
// The only allowed mentions of the tool folder are the draft workspace path, the project marker
// used to find the project root, the host's own machine-local folder (its lock and the next
// one-time link; it writes nothing else there and reads nothing it did not write), and MACH's
// program, which the host runs only as `mach studio`; they are removed before the scan.
func TestTheHostNeverNamesTheEngineeringLine(t *testing.T) {
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	self, _ := filepath.Abs("boundary_test.go")
	allowed := []string{`".factory/studio/draft"`, `".factory/local/studio"`, `".factory"`, `.factory/bin/mach`}
	forbidden := []*regexp.Regexp{
		regexp.MustCompile(`(?i)factory`),
		regexp.MustCompile(`(?i)\brun\.py\b`),
		regexp.MustCompile(`(?i)dispatch`),
		regexp.MustCompile(`(?i)\bbelt\b`),
		regexp.MustCompile(`(?i)\.factory/local`),
		regexp.MustCompile(`(?i)\b(intake|ticket|audit|build|verify|review|merge|cleanup|observe|cell|supervisor)\.py\b`),
		regexp.MustCompile(`(?i)mach[-:](run|build|verify|review|merge|cleanup|observe|ticket|audit|intent)\b`),
		regexp.MustCompile(`(?i)workflows/`),
	}
	scanned := 0
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || path == self {
			return nil
		}
		ext := filepath.Ext(path)
		if ext != ".go" && !strings.Contains(path, string(filepath.Separator)+"dist"+string(filepath.Separator)) {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		text := string(data)
		for _, ok := range allowed {
			text = strings.ReplaceAll(text, ok, `""`)
		}
		for _, pattern := range forbidden {
			if loc := pattern.FindStringIndex(text); loc != nil {
				line := strings.Count(text[:loc[0]], "\n") + 1
				rel, _ := filepath.Rel(root, path)
				t.Errorf("%s:%d names %q", rel, line, text[loc[0]:loc[1]])
			}
		}
		scanned++
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if scanned < 10 {
		t.Fatalf("only %d files scanned; the scan is not looking in the right place", scanned)
	}
}

func TestFlags(t *testing.T) {
	var out, errs strings.Builder
	if err := run(context.Background(), []string{"--port", "x"}, &out, &errs); err == nil {
		t.Fatal("a bad port was accepted")
	}
	if err := run(context.Background(), []string{"stray"}, &out, &errs); err == nil || !strings.Contains(err.Error(), "unexpected argument") {
		t.Fatalf("a stray argument: %v", err)
	}
	if err := run(context.Background(), []string{"--project", t.TempDir(), "--mach", filepath.Join(t.TempDir(), "missing"), "--no-open"}, &out, &errs); err == nil ||
		!strings.Contains(err.Error(), "does not exist") {
		t.Fatalf("a missing mach was accepted: %v", err)
	}
	// Without --mach, the project's own: a project where MACH is not installed has none.
	if err := run(context.Background(), []string{"--project", t.TempDir(), "--no-open"}, &out, &errs); err == nil || !strings.Contains(err.Error(), "--mach") {
		t.Fatalf("no mach: %v", err)
	}
}
