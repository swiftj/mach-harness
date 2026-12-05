package record

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// From 0.38.1's tests/test_amendment_shown.py RecordShowsAmendments: the change record names the spec as
// "<SLICE-ID> r<revision> + amendment <n>", lists each amendment that stands with its moved groups, and keeps reading
// the effects on shipped behaviour from spec.json, which is the amended spec.

const amendmentWords = "Leave the reminder emails out of this slice; SLICE-008 will carry them."

func amendmentRow(n int, undone bool, words string) map[string]any {
	if words == "" {
		words = amendmentWords
		if n != 1 {
			words = fmt.Sprintf("Decision number %d.", n)
		}
	}
	row := map[string]any{"n": float64(n), "by": "Dana Smith", "at": fmt.Sprintf("2026-11-2%dT10:00:00+00:00", n),
		"decided_at": fmt.Sprintf("2026-11-2%dT09:00:00+00:00", n), "words": words, "summary": fmt.Sprintf("Summary of amendment %d.", n),
		"drafted_by": "the contract engineer", "base_revision": float64(1), "ids_removed": []any{}, "ids_added": []any{}, "moved": []any{},
		"effects_added": []any{}, "told": nil, "undone": nil}
	if n == 1 {
		row["ids_removed"] = []any{"FR-31", "FR-32"}
		row["moved"] = []any{map[string]any{"ids": []any{"FR-31", "FR-32"}, "to": "SLICE-008", "told": nil}}
	}
	if undone {
		row["undone"] = map[string]any{"by": "Lee Park", "at": "2026-11-29T10:00:00+00:00", "words": "Put it back."}
	}
	return row
}

func renderAmended(t *testing.T, rows ...map[string]any) string {
	t.Helper()
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, "intent.md"), []byte("Invite people.\n"), 0o644)
	os.WriteFile(filepath.Join(root, "spec.json"), []byte(`{"effects": [{"shipped_rule": "SLICE-003/FR-02", "slice_id": "SLICE-003", "rule_id": "FR-02", `+
		`"effect": "changed", "in_slice": "FR-01", "note": ""}]}`), 0o644)
	info := map[string]any{"title": "Invite", "spec_path": "specs/slices/SLICE-009-invite.md", "risk": "High", "app_type": "web",
		"product": map[string]any{"slice_id": "SLICE-009", "revision": float64(1)}}
	if rows != nil {
		list := []any{}
		for _, r := range rows {
			list = append(list, r)
		}
		info["amendments"] = list
	}
	commit := strings.Repeat("d", 40)
	return Render(Input{Root: root, Ticket: "LOCAL-001", Cell: Of(info), Commits: Commits{Approved: commit, Base: commit}})
}

func TestTheRecordNamesTheAmendedSpecAndListsEachAmendment(t *testing.T) {
	t.Parallel()
	text := renderAmended(t, amendmentRow(1, false, ""), amendmentRow(2, true, ""), amendmentRow(3, false, ""))
	for _, want := range []string{"- Spec: specs/slices/SLICE-009-invite.md, as SLICE-009 r1 + amendment 3", "## Amendments", "### Amendment 1",
		"### Amendment 3", "- Decided by: Dana Smith, at 2026-11-21T09:00:00+00:00", "- What changed: Summary of amendment 1.",
		"- Moved to SLICE-008: FR-31, FR-32", "> " + amendmentWords, "## Effects on shipped behaviour", "- SLICE-003/FR-02: changed, by FR-01 in this slice."} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q", want)
		}
	}
	if strings.Contains(text, "### Amendment 2") {
		t.Error("an undone amendment is listed")
	}
	if strings.Index(text, "## Amendments") > strings.Index(text, "## Effects on shipped behaviour") {
		t.Error("the amendments come after the effects")
	}
	if again := renderAmended(t, amendmentRow(1, false, ""), amendmentRow(2, true, ""), amendmentRow(3, false, "")); again != text {
		t.Error("the same inputs give another text")
	}
}

func TestAPersonsWordsInAnAmendmentAreMadeInert(t *testing.T) {
	t.Parallel()
	text := renderAmended(t, amendmentRow(1, false, "Fixes #3 @octocat <script>x</script>"))
	for _, live := range []string{"@octocat", "<script>", "Fixes #3"} {
		if strings.Contains(text, live) {
			t.Errorf("%q is left live", live)
		}
	}
}

func TestARecordWithoutAmendmentsIsAsBefore(t *testing.T) {
	t.Parallel()
	for _, rows := range [][]map[string]any{nil, {amendmentRow(1, true, "")}} {
		text := renderAmended(t, rows...)
		if strings.Contains(text, "Amendment") || !strings.Contains(text, "- Spec: specs/slices/SLICE-009-invite.md\n") {
			t.Errorf("with %d amendments:\n%s", len(rows), text)
		}
	}
}
