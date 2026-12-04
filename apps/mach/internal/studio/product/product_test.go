package product

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/jsontext"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mach/internal/refusal"
	"mach/internal/store"
	"mach/internal/testkit"
)

func TestProjectIDFrom(t *testing.T) {
	t.Parallel()
	for name, want := range map[string]string{
		"Team Space":            "team-space",
		"  Café  Society! ":     "cafe-society",
		"3D Printing":           "project-3d-printing",
		"X":                     "project-x",
		"!!!":                   "project",
		"Ünïcödé Straße":        "unicode-strae",
		strings.Repeat("a", 90): strings.Repeat("a", 64),
		"ﬁnance":                "finance",
	} {
		if got := ProjectIDFrom(name); got != want || !ProjectRE.MatchString(got) {
			t.Errorf("ProjectIDFrom(%q) = %q, want %q", name, got, want)
		}
	}
}

// memory is a product memory with a project, one epic and one slice, written as 0.38.1 writes them.
func memory(t *testing.T) (*testkit.Project, *Memory) {
	t.Helper()
	p := testkit.New(t)
	m, err := Open(p.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Prepare(t.Context()); err != nil {
		t.Fatal(err)
	}
	err = m.Commit("Defining", func(tx *Tx) error {
		tx.PutProject(&Project{SchemaVersion: 1, ProjectID: "team-space", Name: "Team Space", Revision: 1, Status: "draft", Vision: "v.", Outcomes: []string{"o."}})
		if err := tx.PutEpic(&Epic{SchemaVersion: 1, EpicID: "EPIC-001", ProjectID: "team-space", Revision: 1, Title: "Members", Status: "open", AcceptanceCriteria: []string{}}); err != nil {
			return err
		}
		return tx.PutSlice(&Slice{SchemaVersion: 1, SliceID: "SLICE-001", ProjectID: "team-space", EpicID: "EPIC-001", Revision: 1, Title: "Invite",
			Status: Draft, Dependencies: []string{}, OpenQuestions: []string{}})
	})
	if err != nil {
		t.Fatal(err)
	}
	return p, m
}

// TestValidate: the structural check, from a sound memory to each kind of problem (0.38.1 ProductValidationTests).
func TestValidate(t *testing.T) {
	t.Parallel()
	p, m := memory(t)
	report := Validate(m.Draft)
	if !report.Valid || report.FactoryAuthorized || report.ValidationScope != "structural_only" || *report.ProjectID != "team-space" || report.Counts.Slices != 1 {
		t.Fatalf("a sound memory: %+v", report)
	}
	slicePath := ".factory/studio/draft/product/slices/SLICE-001.json"
	sound := p.Read(slicePath)
	for name, c := range map[string]struct{ from, to, want string }{
		"unexpected field": {`"title": "Invite"`, `"title": "Invite", "colour": "red"`, "product/slices/SLICE-001.json: unexpected field 'colour'"},
		"unknown epic":     {`"EPIC-001"`, `"EPIC-009"`, "product/slices/SLICE-001.json: epic_id is unknown"},
		"self dependency":  {`"dependencies": []`, `"dependencies": ["SLICE-001"]`, "product/slices/SLICE-001.json: self-dependency"},
		"cycle":            {`"dependencies": []`, `"dependencies": ["SLICE-001"]`, "product/slices: dependency cycle: SLICE-001 -> SLICE-001 -> SLICE-001"},
		"revision":         {`"revision": 1`, `"revision": 1.0`, "product/slices/SLICE-001.json: revision must be a positive integer"},
		"approved":         {`"status": "draft"`, `"status": "approved_for_engineering"`, "product/slices/SLICE-001.json: approved slice needs spec_path and spec_sha256"},
		"small":            {`"title": "Invite"`, `"title": "Invite", "kind": "small"`, "product/slices/SLICE-001.json: a small change has kind 'small' and its small record; widened only with them"},
		"not json":         {`{`, `[`, "product/slices/SLICE-001.json: not valid JSON"},
		"fix without rule": {`"title": "Invite"`, `"title": "Invite", "kind": "small", "small": {"change": "fix", "shipped_rule": null}`,
			"product/slices/SLICE-001.json: small must be {change: fix with shipped_rule SLICE-NNN/FR-NN, or adjustment with shipped_rule null}"},
		"widened at": {`"title": "Invite"`, `"title": "Invite", "kind": "small", "small": {"change": "adjustment", "shipped_rule": null}, "widened": {"at": "yesterday", "reason": "R.", "rule": null}`,
			"product/slices/SLICE-001.json: widened must be {at: a date-time, reason: nonempty text, rule: a rule code or null}"},
		"widened alone": {`"title": "Invite"`, `"title": "Invite", "widened": {"at": "2026-11-22T10:00:00Z", "reason": "R.", "rule": null}`,
			"product/slices/SLICE-001.json: a small change has kind 'small' and its small record; widened only with them"},
	} {
		p.Write(slicePath, strings.Replace(sound, c.from, c.to, 1))
		report := Validate(m.Draft)
		if report.Valid || !contains(report.Errors, c.want) {
			t.Errorf("%s: %v", name, report.Errors)
		}
	}
	p.Write(slicePath, sound)
	spec := "specs/slices/SLICE-001-invite.md"
	p.Write(".factory/studio/draft/"+spec, "# SLICE-001: Invite\n")
	sum := sha256.Sum256([]byte("# SLICE-001: Invite\n"))
	approved := strings.Replace(strings.Replace(strings.Replace(sound, `"status": "draft"`, `"status": "approved_for_engineering"`, 1),
		`"spec_path": null`, `"spec_path": "`+spec+`"`, 1), `"spec_sha256": null`, `"spec_sha256": "`+hex.EncodeToString(sum[:])+`"`, 1)
	p.Write(slicePath, approved)
	if report := Validate(m.Draft); !report.Valid {
		t.Fatalf("an approved slice whose spec matches: %v", report.Errors)
	}
	p.Write(".factory/studio/draft/"+spec, "# SLICE-001: Changed\n")
	if report := Validate(m.Draft); !contains(report.Errors, "product/slices/SLICE-001.json: spec_sha256 does not match spec content") {
		t.Fatalf("a spec changed since: %v", report.Errors)
	}
	p.Write(slicePath, sound)
	p.Write(".factory/studio/draft/product/principles.json", `{"schema_version": 1, "project_id": "other", "principles": [{"id": "PP-1"}]}`)
	report = Validate(m.Draft)
	if !contains(report.Errors, "product/principles.json: project_id does not match project.json") ||
		!contains(report.Errors, "product/principles.json: each principle needs exactly: id, title, statement, reason, status, revision") {
		t.Fatalf("principles: %v", report.Errors)
	}
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// TestCommitPutsEverythingBack: a change that would leave the records inconsistent is refused and nothing is changed;
// an unchanged record is not written and keeps its revision; a changed one gets the next.
func TestCommitPutsEverythingBack(t *testing.T) {
	t.Parallel()
	p, m := memory(t)
	before := p.Read(".factory/studio/draft/product/slices/SLICE-001.json")
	err := m.Commit("Moving the slice", func(tx *Tx) error {
		s, err := m.ReadSlice("SLICE-001")
		if err != nil {
			return err
		}
		s.EpicID = "EPIC-404"
		return tx.PutSlice(s)
	})
	if !refusal.Is(err, CodeInconsistent) || !strings.Contains(err.Error(), "epic_id is unknown") {
		t.Fatalf("refused: %v", err)
	}
	if after := p.Read(".factory/studio/draft/product/slices/SLICE-001.json"); after != before {
		t.Fatal("the slice was put back")
	}
	s, _ := m.ReadSlice("SLICE-001")
	if err := m.Commit("Nothing", func(tx *Tx) error { return tx.PutSlice(s) }); err != nil {
		t.Fatal(err)
	}
	if s, _ := m.ReadSlice("SLICE-001"); s.Revision != 1 {
		t.Fatalf("an unchanged record keeps its revision: %d", s.Revision)
	}
	s.Title = "Invite a teammate"
	if err := m.Commit("Renaming", func(tx *Tx) error { return tx.PutSlice(s) }); err != nil {
		t.Fatal(err)
	}
	if s, _ := m.ReadSlice("SLICE-001"); s.Revision != 2 || s.Title != "Invite a teammate" {
		t.Fatalf("a changed record gets the next revision: %+v", s)
	}
}

// TestRecordsRead0381AndLoseNothing: work orders, principles and needs in the byte form 0.38.1 wrote them (from Product
// Studio's own captured answers) read and write back byte for byte, a field this version does not know included.
func TestRecordsRead0381AndLoseNothing(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		file   string
		record func() any
	}{
		{"slice-mocks-jira.json", func() any { return &Slice{} }},
		{"slice-small-widened.json", func() any { return &Slice{} }},
		{"slice-from-prd.json", func() any { return &Slice{} }},
		{"principles.json", func() any { return &Principles{} }},
		{"needs.json", func() any { return &Needs{} }},
	} {
		data, err := os.ReadFile(filepath.Join("testdata", c.file))
		if err != nil {
			t.Fatal(err)
		}
		record := c.record()
		if err := store.Unmarshal(data, record); err != nil {
			t.Fatalf("%s: %v", c.file, err)
		}
		again, err := store.Marshal(record)
		if err != nil {
			t.Fatal(err)
		}
		if string(again) != string(data) {
			t.Errorf("%s changed on a read and a write:\n%s\nwas\n%s", c.file, again, data)
		}
		withMore := strings.Replace(string(data), "{\n", "{\n  \"from_a_later_version\": {\"kept\": true},\n", 1)
		record = c.record()
		if err := store.Unmarshal([]byte(withMore), record); err != nil {
			t.Fatal(err)
		}
		again, _ = store.Marshal(record)
		if !strings.Contains(string(again), `"from_a_later_version"`) {
			t.Errorf("%s lost a field it does not know", c.file)
		}
	}
	var s Slice
	data, _ := os.ReadFile(filepath.Join("testdata", "slice-small-widened.json"))
	if err := store.Unmarshal(data, &s); err != nil || s.Kind != KindSmall || s.Widened == nil || s.Small == nil {
		t.Fatalf("a widened small change reads: %+v %v", s, err)
	}
}

// TestNumbers: the allocators skip what Taken holds and every ID used before.
func TestNumbers(t *testing.T) {
	t.Parallel()
	_, m := memory(t)
	if got := m.NextEpicID(); got != "EPIC-002" {
		t.Fatalf("next epic: %s", got)
	}
	m.Taken = func(prefix string) []int {
		return map[string][]int{"EPIC": {7}, "PP": {3}}[prefix]
	}
	if got := m.NextEpicID(); got != "EPIC-008" {
		t.Fatalf("an epic GitHub holds is skipped: %s", got)
	}
	if got := m.NextNumber("PP", []string{"PP-01", "PP-02"}); got != "PP-04" {
		t.Fatalf("next principle: %s", got)
	}
	if got := m.NextNumber("TN", nil); got != "TN-01" {
		t.Fatalf("first need: %s", got)
	}
	if got := m.NextSliceID(); got != "SLICE-002" {
		t.Fatalf("next slice: %s", got)
	}
}

// TestOpenRefusesALinkedFolder: a linked memory could point outside the repository.
func TestOpenRefusesALinkedFolder(t *testing.T) {
	t.Parallel()
	p := testkit.New(t)
	if err := os.Symlink(t.TempDir(), p.Path(".factory", "studio")); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(p.Dir); !refusal.Is(err, CodeFolderLink) {
		t.Fatalf("refused: %v", err)
	}
}

// TestHold: a second writer waits, then is refused; never hangs.
func TestHold(t *testing.T) {
	t.Parallel()
	file := filepath.Join(t.TempDir(), "cache.json")
	unlock, err := Hold(file, LockWait, "the cache")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Hold(file, 100*time.Millisecond, "the cache"); err != nil {
		// a lock in one process is the process's: the second take succeeds or is refused, never hangs
		if !refusal.Is(err, CodeBusy) {
			t.Fatalf("refused as busy: %v", err)
		}
	}
	unlock()
	again, err := Hold(file, LockWait, "the cache")
	if err != nil {
		t.Fatal(err)
	}
	again()
}

// TestClassify: why a push or a gh call failed (0.38.1 collab.classify).
func TestClassify(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ stderr, kind string }{
		{"error: SAML enforcement: https://github.com/orgs/acme/sso?x=1 to authorize", "sso"},
		{"To get started with GitHub CLI, please run:  gh auth login", "auth"},
		{"HTTP 403: API rate limit exceeded", "rate_limit"},
		{"HTTP 502: Bad Gateway", "unavailable"},
		{"remote: error: GH006: Protected branch update failed", "rule"},
		{"fatal: unable to access 'https://github.com/a/b/': Could not resolve host: github.com", "network"},
		{"GraphQL: Could not resolve to an issue or pull request with the number of 9.", "not_found"},
		{"something else", "other"},
	} {
		f := Classify(1, "", c.stderr)
		if f.Kind != c.kind {
			t.Errorf("%q: %s, want %s", c.stderr, f.Kind, c.kind)
		}
	}
	f := Classify(1, "", "remote: Push rejected for https://user:secret@github.com/x\nTo github.com:a/b\n ! [remote rejected] main -> main (hook declined)")
	if f.Kind != "rule" || strings.Contains(f.Reason, "secret") || !strings.Contains(f.Reason, "[remote rejected]") {
		t.Fatalf("the remote's own words, without credentials: %+v", f)
	}
	if sso := Classify(1, "", "SAML: visit https://github.com/orgs/acme/sso?authorization_request=1."); sso.Link == "" || strings.HasSuffix(sso.Link, ".") {
		t.Fatalf("the single sign-on address: %+v", sso)
	}
	if got := Bounded("a\x00b   c"+strings.Repeat("x", 400), 20); len([]rune(got)) != 20 || !strings.HasSuffix(got, "…") {
		t.Fatalf("bounded: %q", got)
	}
	if waits := RetryWaits("", true); len(waits) != 0 {
		t.Fatalf("an empty setting: no further try: %v", waits)
	}
	if waits := RetryWaits("1,99", true); waits[1] != 30*time.Second {
		t.Fatalf("each wait at most 30 seconds: %v", waits)
	}
	if waits := RetryWaits("x", true); len(waits) != 2 {
		t.Fatalf("a setting that cannot be read is the default: %v", waits)
	}
}

// TestLocalPolicy: the Factory's local policy reads fail closed (0.38.1 LocalPolicyTests).
func TestLocalPolicy(t *testing.T) {
	t.Parallel()
	p := testkit.New(t)
	if got := ReadLocalPolicy(p.Dir); got.Source != "default-disabled" || got.Enabled {
		t.Fatalf("none: %+v", got)
	}
	p.Write(".factory/local/runner.json", `{"schema_version": 1, "enabled": true, "paused": false, "auto_sync": false, "autonomy": "supervised"}`)
	if got := ReadLocalPolicy(p.Dir); got.Source != "local-file" || !got.Enabled || got.Autonomy != "supervised" {
		t.Fatalf("version 1: %+v", got)
	}
	p.Write(".factory/local/runner.json", `{"schema_version": 1, "enabled": "yes", "paused": false, "auto_sync": false, "autonomy": "supervised"}`)
	if got := ReadLocalPolicy(p.Dir); got.Source != "default-disabled" {
		t.Fatalf("a value that is not a bool: %+v", got)
	}
	p.Write(".factory/local/runner.json", `{"schema_version": 2, "enabled": true, "paused": true, "auto_sync": false, "autonomy": "observe", "runner_id": "r", "machine": "m", "project_root": "/p"}`)
	if got := ReadLocalPolicy(p.Dir); !got.Paused || got.Source != "local-file" {
		t.Fatalf("version 2: %+v", got)
	}
}

// TestSession: the session's defaults, and a change under its lock.
func TestSession(t *testing.T) {
	t.Parallel()
	_, m := memory(t)
	if s := m.ReadSession(); s.CurrentSlice != nil || s.Notes == nil || string(s.Baseline) != "{}" {
		t.Fatalf("defaults: %+v", s)
	}
	id := "SLICE-001"
	if err := m.UpdateSession(func(s *Session) error {
		s.CurrentSlice = &id
		s.Notes[id] = SessionNote{Note: "next", SavedAt: "2026-12-04T09:00:00+00:00"}
		s.Rest = store.Rest{"github_other": jsontext.Value(`[1]`)}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(m.SessionPath()); strings.Contains(string(data), "github_ideas") || !strings.Contains(string(data), `"baseline": {}`) {
		t.Fatalf("what joining keeps is absent until it keeps something; 0.38.1's defaults are written:\n%s", data)
	}
	s := m.ReadSession()
	if *s.CurrentSlice != id || s.Notes[id].Note != "next" || strings.Join(strings.Fields(string(s.Rest["github_other"])), "") != "[1]" {
		t.Fatalf("kept: %+v", s)
	}
}
