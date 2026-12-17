package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mach/internal/store"
)

func TestFixNotesIsNoneByDefaultAndATierOverridesTheProject(t *testing.T) {
	t.Parallel()
	c := Default()
	for _, tier := range []string{"High", "Medium", "Low"} {
		if got := c.Review.FixNotesFor(tier); got != FixNotesNone {
			t.Errorf("%s: fix_notes in force is %q by default, want none", tier, got)
		}
	}
	c.Review.FixNotes = "important"
	c.Review.High.FixNotes = "all"
	c.Review.Low.FixNotes = "none"
	for tier, want := range map[string]string{"High": "all", "Medium": "important", "Low": "none", "odd": "important"} {
		if got := c.Review.FixNotesFor(tier); got != want {
			t.Errorf("%s: fix_notes in force is %q, want %q", tier, got, want)
		}
	}
}

func TestAnUnknownFixNotesValueReadsAsNoneAndIsSaid(t *testing.T) {
	t.Parallel()
	project := t.TempDir()
	path := store.In(project).Config()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	text := `{"review": {"fix_notes": "sometimes", "medium": {"fix_notes": "all"}, "low": {"fix_notes": "nits"}}}`
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	c, problems, err := Read(project)
	if err != nil || len(problems) != 0 {
		t.Fatalf("read: %v %v", err, problems)
	}
	if got := c.Review.FixNotesFor("High"); got != FixNotesNone {
		t.Errorf("an unknown project value reads as %q, want none", got)
	}
	if got := c.Review.FixNotesFor("Medium"); got != FixNotesAll {
		t.Errorf("medium's own value reads as %q, want all", got)
	}
	said := c.Review.FixNotesSaid()
	if len(said) != 2 || !strings.Contains(said[0], "review.fix_notes") || !strings.Contains(said[1], "review.low.fix_notes") {
		t.Fatalf("the unknown values are said as %q", said)
	}
	s := c.Strategy()
	if s.FixNotes != FixNotesNone || s.FixNotesByTier["medium"] != FixNotesAll || len(s.Problems) != 2 {
		t.Errorf("the strategy is %+v", s)
	}
	if !strings.Contains(s.Sentences(), "Medium-risk tickets use \"all\"") {
		t.Errorf("the strategy does not say the tier that differs: %s", s.Sentences())
	}
}

func TestTheInstallLineSaysEachValue(t *testing.T) {
	t.Parallel()
	for value, want := range map[string]string{
		"none":      `review   review.fix_notes is "none": notes are recorded and never hold a ticket; set it to "important"`,
		"important": `review   review.fix_notes is "important": important notes are fixed before a ticket goes on, once per ticket;`,
		"all":       `review   review.fix_notes is "all": every note, nits included, is fixed before a ticket goes on, once per ticket;`,
	} {
		c := Default()
		c.Review.FixNotes = value
		if got := c.Strategy().InstallLine(); !strings.HasPrefix(got, want) {
			t.Errorf("%s: the install line is %q", value, got)
		}
	}
}
