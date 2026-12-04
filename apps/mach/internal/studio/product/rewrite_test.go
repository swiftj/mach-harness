package product

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"strings"
	"testing"
)

func intp(n int) *int { return &n }

// TestNumbering: incoming IDs by number get the first free numbers, gaps closed; nil keeps them; a missing kind is refused.
func TestNumbering(t *testing.T) {
	t.Parallel()
	got, err := Numbering(map[string][]string{"SLICE": {"SLICE-010", "SLICE-002", "SLICE-0003"}, "PP": {"PP-01"}, "TN": {"TN-04"}},
		map[string]*int{"SLICE": intp(41), "PP": nil, "TN": intp(1)})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"SLICE-002": "SLICE-041", "SLICE-0003": "SLICE-042", "SLICE-010": "SLICE-043", "PP-01": "PP-01", "TN-04": "TN-01"}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s -> %s, want %s", k, got[k], v)
		}
	}
	if _, err := Numbering(map[string][]string{"EPIC": {"EPIC-001"}}, map[string]*int{}); err == nil {
		t.Fatal("a kind without a first free number is refused")
	}
	if _, err := Numbering(map[string][]string{"EPIC": {"SLICE-001"}}, map[string]*int{"EPIC": intp(1)}); err == nil {
		t.Fatal("an ID of another kind is refused")
	}
	big, _ := Numbering(map[string][]string{"PP": {"PP-01"}}, map[string]*int{"PP": intp(100)})
	if big["PP-01"] != "PP-100" {
		t.Fatalf("a number past its width is written in full: %v", big)
	}
}

// TestTokenRule: what is an ID in text, and what is left as written and noted.
func TestTokenRule(t *testing.T) {
	t.Parallel()
	mapping := map[string]string{"SLICE-001": "SLICE-041", "EPIC-001": "EPIC-007", "PP-01": "PP-05"}
	text := "See SLICE-001 and _SLICE-001_ and (EPIC-001).\nNot X-SLICE-001 or SLICE-001a or SLICE-01.\n`SLICE-001` stays.\n```\nSLICE-001\n```\nPP-01, SLICE-099.\r\nend"
	out, notes, err := RewriteText(text, mapping)
	if err != nil {
		t.Fatal(err)
	}
	wantText := "See SLICE-041 and _SLICE-041_ and (EPIC-007).\nNot X-SLICE-001 or SLICE-001a or SLICE-01.\n`SLICE-001` stays.\n```\nSLICE-001\n```\nPP-05, SLICE-099.\r\nend"
	if out != wantText {
		t.Fatalf("rewritten:\n%q\nwant\n%q", out, wantText)
	}
	var whys []string
	for _, n := range notes {
		whys = append(whys, n.ID+":"+n.Why)
	}
	got := strings.Join(whys, ",")
	for _, want := range []string{"SLICE-001:near_miss", "SLICE-001:in_code", "SLICE-099:not_in_archive"} {
		if !strings.Contains(got, want) {
			t.Errorf("note %s missing: %s", want, got)
		}
	}
	ids := IDsInText("a SLICE-001 `EPIC-001`")
	if len(ids) != 2 || ids[0].InCode || !ids[1].InCode {
		t.Fatalf("ids: %+v", ids)
	}
	if _, _, err := RewriteText("x", map[string]string{"SLICE-001": "EPIC-001"}); err == nil {
		t.Fatal("a map across kinds is refused")
	}
	if _, _, err := RewriteText("x", map[string]string{"SLICE-001": "SLICE-002", "SLICE-003": "SLICE-002"}); err == nil {
		t.Fatal("a map that is not one to one is refused")
	}
	same, _, _ := RewriteText("no ids", mapping)
	if same != "no ids" {
		t.Fatal("text without IDs comes back as it was")
	}
}

// TestRewriteRecord: a slice's ID fields by exact value, its people's words by the token rule, the project ID when
// joining; the input is not changed.
func TestRewriteRecord(t *testing.T) {
	t.Parallel()
	record := jsontext.Value(`{"schema_version": 1, "slice_id": "SLICE-001", "project_id": "old", "epic_id": "EPIC-001", "revision": 3,
		"title": "Follows SLICE-002", "status": "draft", "dependencies": ["SLICE-002", "SLICE-777"], "open_questions": ["After EPIC-001?"],
		"spec_path": "specs/slices/SLICE-001-invite.md", "spec_sha256": null, "kind": "small",
		"small": {"change": "fix", "shipped_rule": "SLICE-002/FR-01"}, "source": {"kind": "prd", "prd_id": "PRD-01", "sha256": "x", "lines": [[1, 2]], "map_slice": "M1"}}`)
	mapping := map[string]string{"SLICE-001": "SLICE-041", "SLICE-002": "SLICE-042", "EPIC-001": "EPIC-007", "PRD-01": "PRD-03"}
	out, notes, err := RewriteRecord("slice", record, mapping, "team-space")
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	checks := map[string]any{"slice_id": "SLICE-041", "epic_id": "EPIC-007", "project_id": "team-space", "title": "Follows SLICE-042",
		"spec_path": "specs/slices/SLICE-041-invite.md", "revision": 3.0}
	for k, v := range checks {
		if got[k] != v {
			t.Errorf("%s = %v, want %v", k, got[k], v)
		}
	}
	if deps := got["dependencies"].([]any); deps[0] != "SLICE-042" || deps[1] != "SLICE-777" {
		t.Errorf("dependencies: %v", deps)
	}
	if got["small"].(map[string]any)["shipped_rule"] != "SLICE-042/FR-01" || got["source"].(map[string]any)["prd_id"] != "PRD-03" {
		t.Errorf("nested IDs: %v %v", got["small"], got["source"])
	}
	if len(notes) != 1 || notes[0].Field != "dependencies[1]" || notes[0].Why != "not_in_archive" || notes[0].Line != nil {
		t.Errorf("notes: %+v", notes)
	}
	if !strings.Contains(string(record), `"slice_id": "SLICE-001"`) {
		t.Error("the input was changed")
	}
	if _, _, err := RewriteRecord("nonsense", record, mapping, ""); err == nil {
		t.Error("an unknown kind is refused")
	}
	design := jsontext.Value(`{"design_id": "DES-01", "conflicts": [{"against": "PP-01", "note": "See SLICE-001."}], "topics": {"hosting": {"summary": "EPIC-001"}}}`)
	out, _, err = RewriteRecord("design_map", design, map[string]string{"DES-01": "DES-02", "PP-01": "PP-04", "SLICE-001": "SLICE-009", "EPIC-001": "EPIC-002"}, "")
	if err != nil || !strings.Contains(string(out), `"DES-02"`) || !strings.Contains(string(out), `"PP-04"`) || !strings.Contains(string(out), "See SLICE-009.") ||
		!strings.Contains(string(out), `"summary":"EPIC-002"`) {
		t.Fatalf("a design's map: %s %v", out, err)
	}
	prdMap := jsontext.Value(`{"prd_id": "PRD-01", "slices": [{"key": "M1", "epic": "EPIC-001", "depends_on": ["SLICE-001"], "title": "t", "scope": "s"}],
		"applied": {"epics": {}, "slices": {"M1": "SLICE-001"}}, "settled": {"2": {"as": "later", "reason": "After SLICE-001."}}}`)
	out, _, err = RewriteRecord("prd_map", prdMap, map[string]string{"PRD-01": "PRD-02", "EPIC-001": "EPIC-002", "SLICE-001": "SLICE-003"}, "")
	if err != nil || !strings.Contains(string(out), `"M1":"SLICE-003"`) || !strings.Contains(string(out), `"key":"M1"`) || !strings.Contains(string(out), "After SLICE-003.") {
		t.Fatalf("a PRD's map: %s %v", out, err)
	}
}

// TestRename: a draft-relative path with its ID part replaced; anything else refused.
func TestRename(t *testing.T) {
	t.Parallel()
	mapping := map[string]string{"SLICE-001": "SLICE-041", "PRD-01": "PRD-02", "IDEA-001": "IDEA-004"}
	for from, want := range map[string]string{
		"specs/slices/SLICE-001-invite.md":    "specs/slices/SLICE-041-invite.md",
		"product/slices/SLICE-001.json":       "product/slices/SLICE-041.json",
		"product/prds/PRD-01/answers/M1.json": "product/prds/PRD-02/answers/M1.json",
		"product/briefs/IDEA-001.case.md":     "product/briefs/IDEA-004.case.md",
		"product/project.json":                "product/project.json",
		"product/mocks/SLICE-001/":            "product/mocks/SLICE-041/",
	} {
		if got, err := Rename(from, mapping); err != nil || got != want {
			t.Errorf("Rename(%s) = %s, %v; want %s", from, got, err, want)
		}
	}
	for _, bad := range []string{"product/slices/SLICE-002.json", "README.md", "product/slices/../x.json"} {
		if _, err := Rename(bad, mapping); err == nil {
			t.Errorf("%s is refused", bad)
		}
	}
}
