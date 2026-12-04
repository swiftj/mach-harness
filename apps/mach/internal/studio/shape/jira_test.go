package shape

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCellsAreNeutralisedAgainstFormulas(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{"=1+1": "'=1+1", "- Fix it": "- Fix it", "-1+SUM(A1)": "'-1+SUM(A1)", "  @x": "'  @x", "plain": "plain",
		"＝1": "'＝1", "+42": "+42"} {
		if got := Neutral(in); got != want {
			t.Errorf("Neutral(%q) = %q, want %q", in, got, want)
		}
		if Unneutral(Neutral(in)) != strings.TrimSpace(in) {
			t.Errorf("Unneutral(Neutral(%q))", in)
		}
	}
}

func TestMarkdownBecomesJiraWikiMarkupAs0381WroteIt(t *testing.T) {
	t.Parallel()
	in := "# Title\n\nSome **bold** and `code` [x](http://a)\n- one\n  - two\n1. first\n| a | b |\n|---|---|\n| c | d |\n{macro} h1. not"
	// 0.38.1's jira_export.to_wiki of the same text.
	want := "h1. Title\n\nSome *bold* and {{code}} x (http://a)\n* one\n** two\n# first\n||a||b||\n|c|d|\n\\{macro\\} h1. not"
	if got := ToWiki(in, 0); got != want {
		t.Fatalf("got\n%q\nwant\n%q", got, want)
	}
}

func TestJiraExportWritesTheCSVAndTheKeysComeBack(t *testing.T) {
	t.Parallel()
	p := newStudio(t, nil)
	p.mem.project()
	p.mem.epic("EPIC-001", "Sign in")
	p.mem.slice("SLICE-001", "EPIC-001", "=Sign in with a code", true)
	p.mem.slice("SLICE-002", "EPIC-001", "Remember the device", true, "SLICE-001")
	p.Mach("studio", "slice", "ready", "SLICE-001").OK()
	out := p.answer("jira", "export")
	counts := out["counts"].(map[string]any)
	if counts["epics"].(float64) != 1 || counts["stories"].(float64) != 1 {
		t.Fatalf("export %v", out)
	}
	left := out["left_out"].([]any)
	if len(left) != 1 || left[0].(map[string]any)["id"] != "SLICE-002" {
		t.Fatalf("left out %v", left)
	}
	data, err := os.ReadFile(out["file"].(string))
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	if !strings.HasPrefix(text, `"Work item ID","Work type","Summary","Parent","Description","Labels","Labels","Labels","MACH ID","GitHub issue"`+"\r\n") {
		t.Fatalf("header %q", strings.SplitN(text, "\r\n", 2)[0])
	}
	if !strings.Contains(text, `"2000001","Story","'=Sign in with a code","1000001"`) || !strings.Contains(text, `"mach-ready_to_build"`) {
		t.Fatalf("rows %q", text)
	}
	if !strings.HasPrefix(out["folder"].(string), p.Path(".factory", "studio", "jira")) {
		t.Fatalf("folder %v", out["folder"])
	}
	p.Mach("studio", "jira", "export", "--out", p.Path("docs")).Refused("inside-repository")

	keys := filepath.Join(t.TempDir(), "jira.csv")
	os.WriteFile(keys, []byte("Issue key,Labels,Labels\r\nABC-1,mach,SLICE-001\r\nABC-2,mach,EPIC-001\r\nbad key,mach,SLICE-002\r\n"), 0o644)
	dry := p.answer("jira", "keys", keys, "--dry-run")
	if len(dry["needs_reopening"].([]any)) != 1 || len(dry["linked"].([]any)) != 1 || len(dry["refused"].([]any)) != 1 {
		t.Fatalf("dry run %v", dry)
	}
	p.answer("jira", "keys", keys)
	epics, _ := p.studio().epicMap()
	if jiraOf(epics["EPIC-001"].Tracking) != "ABC-2" {
		t.Fatalf("epic %+v", epics["EPIC-001"])
	}
}
