package build

// Test stand-ins for the two small functions of other parts that most of PART B reaches first: changed_files (PART A) and
// write_json (PART D), each a line-for-line copy of the Python, so PART B's own logic past them can be compared with Python
// before the parts are joined. They are used by tests only and restored after each test.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mach/station/internal/pyjson"
)

func standInChangedFiles(cell *Cell) []string {
	out := Git(cell.Work(), "status", "--porcelain", "--untracked-files=all").Stdout
	var files []string
	for _, line := range pyjson.Splitlines(out) {
		name := pyjson.Slice(line, 3, pyjson.End)
		if before, after, ok := strings.Cut(name, " -> "); ok {
			_ = before
			name = after
		}
		files = append(files, strings.Trim(pyjson.Strip(name), `"`))
	}
	var kept []string
	for _, name := range SortedSet(files) {
		if !IsByproduct(name) {
			kept = append(kept, name)
		}
	}
	if kept == nil {
		kept = []string{}
	}
	return kept
}

func standInWriteJSON(path string, data any) error {
	handle, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	if _, err := handle.WriteString(pyjson.Pretty(data) + "\n"); err != nil {
		handle.Close()
		os.Remove(handle.Name())
		return err
	}
	if err := handle.Close(); err != nil {
		os.Remove(handle.Name())
		return err
	}
	if err := os.Chmod(handle.Name(), 0o600); err != nil {
		return err
	}
	return os.Rename(handle.Name(), path)
}

// withStandIns fills needChangedFiles and needWriteJSON for this test.
func withStandIns(t *testing.T) {
	t.Helper()
	changed, write := needChangedFiles, needWriteJSON
	needChangedFiles, needWriteJSON = standInChangedFiles, standInWriteJSON
	t.Cleanup(func() { needChangedFiles, needWriteJSON = changed, write })
}
