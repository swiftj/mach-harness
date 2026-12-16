package engine_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"mach/studio/internal/engine"
)

// 0.53.0: sharing the plan before anything is ready, taking a shared draft off GitHub, who is refining a slice,
// placeholder slices for reserved IDs, a slice written before Product Studio, and status with mine.
// TestEveryOperationsArgumentVector runs these with the others.
var shareArgvCases = []struct {
	op, body string
	want     []string
}{
	{"status", `{"mine":true}`, []string{"status", "--mine"}},
	{"share.preview", `{}`, []string{"share", "--dry-run"}},
	{"share.preview", `{"epic_id":"EPIC-002"}`, []string{"share", "--epic=EPIC-002", "--dry-run"}},
	{"share.preview", `{"slice_id":"SLICE-004"}`, []string{"share", "SLICE-004", "--dry-run"}},
	{"share", `{}`, []string{"share"}},
	{"share", `{"confirm":true}`, []string{"share", "--confirm"}},
	{"share", `{"epic_id":"EPIC-001","confirm":true}`, []string{"share", "--epic=EPIC-001", "--confirm"}},
	{"share", `{"slice_id":"SLICE-002"}`, []string{"share", "SLICE-002"}},
	{"unshare", `{"slice_id":"SLICE-004"}`, []string{"unshare", "SLICE-004"}},
	{"slice.assign", `{"slice_id":"SLICE-003","to":"ben-pm"}`, []string{"slice", "assign", "SLICE-003", "--to=ben-pm"}},
	{"slice.assign", `{"slice_id":"SLICE-003","to":"me"}`, []string{"slice", "assign", "SLICE-003", "--to=me"}},
	{"slice.assign", `{"slice_id":"SLICE-003","to":"A1"}`, []string{"slice", "assign", "SLICE-003", "--to=A1"}},
	{"slice.unassign", `{"slice_id":"SLICE-003"}`, []string{"slice", "unassign", "SLICE-003"}},
	{"slice.placeholder", `{}`, []string{"slice", "placeholder", "--from-reserved"}},
	{"slice.placeholder", `{"confirm":true}`, []string{"slice", "placeholder", "--from-reserved", "--confirm"}},
	{"slice.adopt", `{"slice_id":"SLICE-012","epic":"EPIC-003"}`, []string{"slice", "adopt", "SLICE-012", "--epic=EPIC-003"}},
}

func TestShareOpsTheHostRejects(t *testing.T) {
	cases := []struct{ op, body, says string }{
		{"share", `{"slice_id":"SLICE-001","epic_id":"EPIC-001"}`, "not both"},
		{"share", `{"slice_id":"../SLICE-001"}`, "SLICE-001"},
		{"share", `{"epic_id":"EPIC-1"}`, "EPIC-001"},
		{"share", `{"epic_id":"EPIC-001 --confirm"}`, "EPIC-001"},
		{"share", `{"dry_run":true}`, "Unknown field"},
		{"share", `{"confirm":"yes"}`, "wrong type"},
		{"share.preview", `{"confirm":true}`, "writes nothing"},
		{"share.preview", `{"dry_run":false}`, "Unknown field"},
		{"unshare", `{}`, "slice_id is required"},
		{"unshare", `{"slice_id":"EPIC-001"}`, "SLICE-001"},
		{"slice.assign", `{"slice_id":"SLICE-001"}`, "to is required"},
		{"slice.assign", `{"slice_id":"SLICE-001","to":"not a login"}`, "GitHub login"},
		{"slice.assign", `{"slice_id":"SLICE-001","to":"--confirm"}`, "GitHub login"},
		{"slice.assign", `{"slice_id":"SLICE-001","to":"-ben"}`, "GitHub login"},
		{"slice.assign", `{"slice_id":"SLICE-001","to":"ben-"}`, "GitHub login"},
		{"slice.assign", `{"slice_id":"SLICE-001","to":"@ben"}`, "GitHub login"},
		{"slice.assign", `{"slice_id":"SLICE-001","to":"` + strings.Repeat("a", 40) + `"}`, "GitHub login"},
		{"slice.assign", `{"slice_id":"SLICE-001","to":"ben\u0000"}`, "GitHub login"},
		{"slice.assign", `{"slice_id":"SLICE-001","to":"ben","issue":4}`, "Unknown field"},
		{"slice.unassign", `{"slice_id":"SLICE-001","to":"ben"}`, "Unknown field"},
		{"slice.unassign", `{"slice_id":"SLICE-001","without_mocks":true}`, "only for slice.ready"},
		{"slice.placeholder", `{"from_reserved":true}`, "Unknown field"},
		{"slice.adopt", `{"slice_id":"SLICE-001"}`, "epic is required"},
		{"slice.adopt", `{"slice_id":"SLICE-001","epic":"../EPIC-001"}`, "EPIC-001"},
		{"slice.adopt", `{"epic":"EPIC-001"}`, "slice_id is required"},
		{"status", `{"mine":"yes"}`, "wrong type"},
		{"status", `{"login":"ben"}`, "Unknown field"},
	}
	for _, c := range cases {
		_, err := argv(t, c.op, c.body)
		var bad *engine.InvalidError
		if !errors.As(err, &bad) || !strings.Contains(bad.Message, c.says) {
			t.Errorf("%s %s: got %v, want a rejection mentioning %q", c.op, c.body, err, c.says)
		}
	}
}

// Sharing, taking a draft off GitHub and assigning reach GitHub and change the workspace; the preview reaches GitHub
// and writes nothing; placeholder slices and a slice brought in stay on this computer.
func TestShareOpsReachGithubWhereTheyDo(t *testing.T) {
	for _, name := range []string{"share", "unshare", "slice.assign", "slice.unassign"} {
		if op, _ := engine.Lookup(name); !op.Network || op.ReadOnly {
			t.Errorf("%s reaches GitHub and changes the workspace", name)
		}
	}
	if op, _ := engine.Lookup("share.preview"); !op.Network || !op.ReadOnly {
		t.Errorf("share.preview reads GitHub and writes nothing")
	}
	for _, name := range []string{"slice.placeholder", "slice.adopt"} {
		if op, _ := engine.Lookup(name); op.Network || op.ReadOnly {
			t.Errorf("%s changes the workspace and never reaches GitHub", name)
		}
	}
}

// Sharing that stopped part way carries a hint with no target: sharing again finishes it, whatever was asked.
func TestShareStoppedCarriesItsHint(t *testing.T) {
	script := `echo '{"refused": {"code": "share-stopped", "message": "Sharing stopped part way; what reached GitHub stays there. Still only on this computer: SLICE-002."}}'; exit 1`
	env := fakeEngine(t, script).Do(context.Background(), "share", []byte(`{"epic_id":"EPIC-001"}`))
	if env.OK || env.Error.Kind != engine.KindRefused || !strings.Contains(env.Error.Message, "Still only on this computer") {
		t.Fatalf("got %+v", env.Error)
	}
	if string(env.Error.Hint) != `{"kind":"share_stopped","target":null}` {
		t.Fatalf("hint %s", env.Error.Hint)
	}
	env = fakeEngine(t, `echo '{"refused": {"code": "share-needs-github", "message": "GitHub cannot be used here."}}'; exit 1`).
		Do(context.Background(), "share", []byte(`{}`))
	if env.OK || len(env.Error.Hint) != 0 {
		t.Fatalf("a refusal the app does not route on carries a hint: %+v", env.Error)
	}
}
