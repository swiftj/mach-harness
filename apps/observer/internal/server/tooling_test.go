package server

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mach/observer/internal/feedtest"
)

// MACH 0.50.2: the tooling changes `mach tooling land` landed without a ticket, read from .factory/tooling.jsonl,
// newest first. The name is served as MACH recorded it; the words are free text, scrubbed; codes, paths, the commit
// and the pull request only when they are what they say they are. A missing file is no changes; a torn line is skipped.

func toolingLine(t *testing.T, v map[string]any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b) + "\n"
}

func TestToolingChangesAreServedNewestFirst(t *testing.T) {
	h := start(t, config{events: feedtest.Scenario()})
	if d := h.get(t, "/api/v1/tooling"); len(d["items"].([]any)) != 0 || d["more"] != false || d["unreadable"].(float64) != 0 {
		t.Fatalf("no file: %v", d)
	}
	first := toolingLine(t, map[string]any{"at": "2026-12-05T09:00:00+00:00", "files": []any{".gitignore"}, "why": "Ignore the coverage folder.",
		"by": "Dana  Smith", "commit": "0123456789abcdef0123456789abcdef01234567", "branch": "main", "lint": "pass", "test": "pass"})
	second := toolingLine(t, map[string]any{"at": "2026-12-06T10:30:00+00:00", "files": []any{".github/workflows/ci.yml", "../../etc/passwd", "eslint.config.js"},
		"why": "Run the linter in CI; token ghp_abcdefghijklmnopqrstuvwxyz0123456789", "by": "Ana Silva", "commit": "fedcba9876543210fedcba9876543210fedcba98",
		"branch": "tooling/ci-lint", "lint": "fail", "test": "timeout", "anyway": "The lint failures are old ones Dana Smith is fixing.",
		"pull_request": "https://github.com/acme/shop/pull/42", "next": "Merge the pull request when its checks pass.", "extra": "kept on disk, not served"})
	odd := toolingLine(t, map[string]any{"at": "yesterday", "files": "not a list", "why": 7, "commit": "not a commit", "branch": "../x", "lint": "green",
		"test": "PASS", "pull_request": "javascript:alert(1)"})
	torn := `{"at":"2026-12-07T08:00:00+00:00","files":[".editorconfig"],"why":"cut sh`
	writeFile(t, filepath.Join(h.root, ".factory/tooling.jsonl"), []byte(first+"not json\n"+second+odd+"[1,2]\n"+torn))

	resp, env, body := h.do(t, "GET", "/api/v1/tooling", nil)
	if resp.StatusCode != 200 || !env.OK {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	var reply struct {
		Data struct {
			Items      []map[string]any `json:"items"`
			Unreadable int              `json:"unreadable"`
			More       bool             `json:"more"`
		} `json:"data"`
	}
	json.Unmarshal(body, &reply)
	items := reply.Data.Items
	if len(items) != 3 || reply.Data.Unreadable != 3 || reply.Data.More {
		t.Fatalf("items %d, unreadable %d, more %v: %s", len(items), reply.Data.Unreadable, reply.Data.More, body)
	}
	// Newest first: the odd line was appended last.
	o, s, f := items[0], items[1], items[2]
	for _, k := range []string{"at", "why", "by", "commit", "branch", "lint", "test", "anyway", "pull_request", "next"} {
		if o[k] != nil {
			t.Errorf("odd line: %s served from a value it cannot vouch for: %v", k, o[k])
		}
	}
	if len(o["files"].([]any)) != 0 {
		t.Errorf("odd line files: %v", o["files"])
	}
	if s["at"] != "2026-12-06T10:30:00+00:00" || s["by"] != "Ana Silva" || s["commit"] != "fedcba9876543210fedcba9876543210fedcba98" || s["branch"] != "tooling/ci-lint" ||
		s["lint"] != "fail" || s["test"] != "timeout" || s["pull_request"] != "https://github.com/acme/shop/pull/42" || s["next"] != "Merge the pull request when its checks pass." {
		t.Errorf("second: %v", s)
	}
	if files := fmt.Sprint(s["files"]); files != "[.github/workflows/ci.yml eslint.config.js]" || s["files_hidden"].(float64) != 1 {
		t.Errorf("second files: %v, hidden %v", s["files"], s["files_hidden"])
	}
	if why, _ := s["why"].(string); !strings.HasPrefix(why, "Run the linter in CI") || strings.Contains(why, "ghp_") {
		t.Errorf("why is kept and scrubbed: %q", why)
	}
	// Another person named in the reason says "a person" there; the reason is otherwise as written.
	if anyway, _ := s["anyway"].(string); strings.Contains(anyway, "Dana") || !strings.Contains(anyway, "old ones") {
		t.Errorf("anyway: %q", anyway)
	}
	if _, has := s["extra"]; has {
		t.Errorf("a field MACH does not define is served: %v", s)
	}
	if f["by"] != "Dana Smith" || f["why"] != "Ignore the coverage folder." || f["lint"] != "pass" || f["anyway"] != nil || f["pull_request"] != nil {
		t.Errorf("first: %v", f)
	}
	// The session declares where the name and the words are served.
	raw, _ := json.Marshal(h.get(t, "/api/v1/session")["display_policy"])
	for _, path := range []string{`"path":"items[].by"`, `"path":"items[].why"`, `"path":"items[].anyway"`, `"path":"items[].next"`} {
		if !strings.Contains(string(raw), path) {
			t.Errorf("display policy lacks %s: %s", path, raw)
		}
	}
}

func TestToolingChangesAreBounded(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, ".factory"), 0o755)
	var b strings.Builder
	for i := range maxToolingItems + 7 {
		b.WriteString(toolingLine(t, map[string]any{"at": fmt.Sprintf("2026-12-01T10:%02d:00+00:00", i), "files": []any{".gitignore"}, "why": fmt.Sprintf("change %d", i),
			"commit": "0123456", "branch": "main", "lint": "pass", "test": "pass"}))
	}
	os.WriteFile(filepath.Join(root, ".factory/tooling.jsonl"), []byte(b.String()), 0o644)
	got := readTooling(root)
	if len(got.Items) != maxToolingItems || !got.More || *got.Items[0].Why != fmt.Sprintf("change %d", maxToolingItems+6) {
		t.Fatalf("bounded: %d items, more %v, newest %v", len(got.Items), got.More, *got.Items[0].Why)
	}
	// A file longer than what is read: only its last part, starting at a whole line.
	big := strings.Repeat(toolingLine(t, map[string]any{"why": strings.Repeat("x", 4000), "lint": "pass", "test": "pass"}), maxToolingBytes/4000+10)
	os.WriteFile(filepath.Join(root, ".factory/tooling.jsonl"), []byte(big), 0o644)
	got = readTooling(root)
	if got.Unreadable != 0 || !got.More || len(got.Items) == 0 {
		t.Fatalf("tail: %d items, %d unreadable, more %v", len(got.Items), got.Unreadable, got.More)
	}
	// Not a plain file: nothing.
	os.Remove(filepath.Join(root, ".factory/tooling.jsonl"))
	os.Symlink(filepath.Join(root, "elsewhere.jsonl"), filepath.Join(root, ".factory/tooling.jsonl"))
	if got := readTooling(root); len(got.Items) != 0 {
		t.Fatalf("a link is not read: %+v", got)
	}
}
