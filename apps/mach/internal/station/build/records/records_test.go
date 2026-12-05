package records

import (
	"os"
	"path/filepath"
	"testing"

	"mach/internal/store"
)

func TestNoteCommitsOutsideKeepsTheRestOfEachRecord(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, Build), []byte(`{"loop": 2, "tasks": [{"id": "T01"}], "deviations": []}`), 0o644)
	os.WriteFile(filepath.Join(dir, Report), []byte(`{"review_loop": 1, "head": "abc"}`), 0o644)
	NoteCommitsOutside(dir, "1 commit(s) were made", []string{"abc123"}, "2026-12-04T09:00:00+00:00")
	var b, r map[string]any
	store.Read(filepath.Join(dir, Build), &b)
	store.Read(filepath.Join(dir, Report), &r)
	bd, _ := b["deviations"].([]any)
	rd, _ := r["deviations"].([]any)
	if len(bd) != 1 || len(rd) != 1 || b["tasks"] == nil || r["head"] != "abc" {
		t.Fatalf("build %v report %v", b, r)
	}
	if e := bd[0].(map[string]any); e["type"] != "commits-outside-stations" || e["loop"] != float64(2) || e["task"] != nil || e["by"] != "MACH" {
		t.Errorf("build entry %v", e)
	}
	if e := rd[0].(map[string]any); e["loop"] != float64(1) {
		t.Errorf("report entry %v", e)
	}
	// A record that is not there is not made.
	empty := t.TempDir()
	NoteCommitsOutside(empty, "said", nil, "at")
	if _, err := os.Stat(filepath.Join(empty, Build)); err == nil {
		t.Error("build.json was made")
	}
}

func TestMoveHead(t *testing.T) {
	dir := t.TempDir()
	if moved, err := MoveHeadFrom(dir, "a", "b"); moved || err != nil {
		t.Errorf("no report: %v %v", moved, err)
	}
	os.WriteFile(filepath.Join(dir, Report), []byte(`{"head": "a", "tests": {"passed": 3}}`), 0o644)
	if moved, err := MoveHeadFrom(dir, "x", "b"); moved || err != nil {
		t.Errorf("another head: %v %v", moved, err)
	}
	if moved, err := MoveHeadFrom(dir, "a", "b"); !moved || err != nil {
		t.Errorf("moved: %v %v", moved, err)
	}
	if err := MoveHead(dir, "c"); err != nil {
		t.Fatal(err)
	}
	var r map[string]any
	store.Read(filepath.Join(dir, Report), &r)
	if r["head"] != "c" || r["tests"] == nil {
		t.Errorf("%v", r)
	}
	fresh := t.TempDir()
	if err := MoveHead(fresh, "d"); err != nil || store.Read(filepath.Join(fresh, Report), &r) != nil || r["head"] != "d" {
		t.Errorf("no report before: %v %v", err, r)
	}
}
