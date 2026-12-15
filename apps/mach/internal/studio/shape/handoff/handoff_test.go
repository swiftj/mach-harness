package handoff

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"mach/internal/store"
)

func TestTheTextDigestsAreThe0381Ones(t *testing.T) {
	t.Parallel()
	// Computed with 0.38.1's handoff.project_sha, epic_sha and raw_sha, so a workspace it left carries on.
	if got := ProjectSHA("Café", "A  vision\nhere", []string{"One", "Two  x"}); got != "7ad86b52e5bf0b58a3bf4c707bdfd505958d0d91c58250127263c0bf9506857a" {
		t.Errorf("project %s", got)
	}
	if got := EpicSHA("Sign in", []string{"Works", "Fast"}, "", ""); got != "e0b0541c0e9c2928373d3b975222dc7189a8e333c6e69fb277feb1410e8fdd14" {
		t.Errorf("epic %s", got)
	}
	if got := RawSHA("T", "a\r\nb"); got != "raw:9ec7c2f0ba38ee00d3d1c87719c38c487fc04e583566be90afc06763e672b44e" {
		t.Errorf("raw %s", got)
	}
}

func TestTextPlan(t *testing.T) {
	t.Parallel()
	s := func(v string) *string { return &v }
	cases := []struct {
		seen   *string
		mine   string
		theirs *string
		want   string
	}{
		{nil, "a", s("a"), "same"},
		{nil, "a", s("b"), "take"},       // never saw it: GitHub's is taken
		{s("a"), "a", s("b"), "take"},    // nothing here waits: theirs is taken
		{s("b"), "a", s("b"), "write"},   // only mine changed
		{s("c"), "a", s("b"), "changed"}, // both changed: the person chooses
		{s("raw"), "a", nil, "write"},    // theirs not in MACH's form, unchanged since seen
		{s("x"), "a", nil, "changed"},
	}
	for _, c := range cases {
		if got := textPlan(c.seen, c.mine, c.theirs, "raw"); got != c.want {
			t.Errorf("%+v: %s", c, got)
		}
	}
}

func TestProjectAndEpicTextAreReadOnlyInMACHsForm(t *testing.T) {
	t.Parallel()
	got := ParseProjectText("Demo", "<!-- mach:project id=demo -->\n## Vision\nFast.\n\n## Outcomes\n- One\n- Two\n")
	if got == nil || got.Vision != "Fast." || !slices.Equal(got.Outcomes, []string{"One", "Two"}) {
		t.Fatalf("%+v", got)
	}
	if ParseProjectText("Demo", "hand written") != nil || ParseEpicText("E", "no marker") != nil {
		t.Fatal("text not in MACH's form was read")
	}
}

func TestTheOrderHelpers(t *testing.T) {
	t.Parallel()
	if got := mergeOrder([]string{"SLICE-002", "SLICE-001"}, []string{"SLICE-001", "SLICE-003", "SLICE-002"}); !slices.Equal(got, []string{"SLICE-002", "SLICE-001", "SLICE-003"}) {
		t.Errorf("merge %v", got)
	}
	if got := currentOrder([]int{5, 3, 9}, map[int]string{5: "SLICE-001", 3: "SLICE-002", 9: "SLICE-001"}); !slices.Equal(got, []string{"SLICE-002", "SLICE-001"}) {
		t.Errorf("current %v", got)
	}
	// Only what is out of place moves; on a tie, the slice the person moved is the one placed.
	staying := inPlace([]int64{3, 1, 2}, []int64{1, 2, 3}, 3)
	if !staying[1] || !staying[2] || staying[3] {
		t.Errorf("in place %v", staying)
	}
	if got := Rank([]string{"SLICE-003"}).Sorted([]string{"SLICE-002", "SLICE-003", "SLICE-001"}); !slices.Equal(got, []string{"SLICE-003", "SLICE-001", "SLICE-002"}) {
		t.Errorf("rank %v", got)
	}
}

func TestTheLedgerKeepsWhatItDoesNotKnowAndDropsWhatIsNotInItsForm(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	raw := `{"schema_version": 1, "repository": "acme/app", "form": "sub_issues", "later": {"kept": true},
	  "project": {"number": 3, "text_sha256": "x", "pin_tried": true, "pinned": true, "extra": 1},
	  "epics": {"EPIC-001": {"number": 4}, "EPIC-002": {"number": "four"}},
	  "slices": {"SLICE-001": {"number": 5, "id": 55, "base_revision": 2, "shipped": [], "run": null, "saved": "github", "future": "kept"},
	             "not-a-slice": {"number": 6}},
	  "seen": {"taken": ["SLICE-001"], "refreshed_at": "2026-12-01T10:00:00Z", "something": [1]},
	  "order": {"EPIC-001": {"slices": ["SLICE-001", "SLICE-001", "bad"], "github": null, "move": {"state": "odd"}, "taken_at": null}},
	  "principles": {}}`
	if err := os.WriteFile(Path(home), []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	l := LoadLedger(home)
	if l.Repo() != "acme/app" || len(l.Epics) != 1 || len(l.Slices) != 1 || l.Slices["SLICE-001"].BaseRevision != 2 {
		t.Fatalf("%+v", l)
	}
	if o := l.Order["EPIC-001"]; !slices.Equal(o.Slices, []string{"SLICE-001"}) || o.Move != nil {
		t.Fatalf("order %+v", o)
	}
	if err := l.Save(home); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(Path(home))
	for _, kept := range []string{`"later"`, `"future": "kept"`, `"extra": 1`, `"something"`} {
		if !strings.Contains(string(data), kept) {
			t.Errorf("%s was lost", kept)
		}
	}
	// A record for another repository is set aside: only what went to the ready folder is kept.
	l.ForRepository("acme/other")
	if l.Project != nil || len(l.Slices) != 0 || l.Repo() != "acme/other" {
		t.Fatalf("%+v", l)
	}
}

func TestTheReadyFolderIsWrittenWhole(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	h, err := New(dir, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	l := h.Load()
	in := Ready{SliceID: "SLICE-001", Title: "Sign in", Epic: Epic{EpicID: "EPIC-001", Title: "People"}, Why: "why\n", Spec: "spec\n", Jira: "ABC-1"}
	folder, revision, err := h.WriteFolder(l, in)
	if err != nil || revision != 1 {
		t.Fatal(err, revision)
	}
	var record FolderSlice
	if err := store.Read(filepath.Join(folder, "slice.json"), &record); err != nil || record.Jira != "ABC-1" || record.Dependencies == nil {
		t.Fatalf("%+v %v", record, err)
	}
	if _, again, _ := h.WriteFolder(l, in); again != 1 {
		t.Fatalf("the same text is a new revision: %d", again)
	}
	in.Spec = "changed\n"
	if _, next, _ := h.WriteFolder(l, in); next != 2 {
		t.Fatalf("a changed spec keeps its revision: %d", next)
	}
}

func TestSeveralProjectsIsAWarningThatOffersToClose(t *testing.T) {
	t.Parallel()
	got := SeveralProjects([]int{3, 7}, 0, "", false)
	if !strings.Contains(got, "(#3 and #7)") || !strings.Contains(got, "MACH used #3, the oldest") || !strings.Contains(got, "project close-issue 7") {
		t.Fatalf("%q", got)
	}
	if app := SeveralProjects([]int{3, 7}, 0, "", true); strings.Contains(app, "close-issue") {
		t.Fatalf("the app's words name a command: %q", app)
	}
}
