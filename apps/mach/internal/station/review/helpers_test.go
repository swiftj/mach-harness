package review

import (
	"encoding/json/v2"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mach/internal/cli"
	"mach/internal/testkit"
)

const (
	ticket      = "LOCAL-001"
	summaryText = "Read the whole diff against the spec and the evidence, and checked every rule in the review guide."
	detail      = "The function ignores its argument; validate the address before sending anything."
)

var panel3 = []string{"architecture", "security", "product"}

// rig is a 0.38.1 project at one point of LOCAL-001's life, driven through `mach review`.
type rig struct {
	*testkit.Project
	t     *testing.T
	cell  string // the ticket's folder
	work  string // its working copy
	round string // the round folder the test is looking at
	count int
}

func newRig(t *testing.T, fixture string) *rig {
	t.Helper()
	p := testkit.Fixture(t, fixture)
	p.Root = &cli.Command{Name: "mach", Sub: Commands(Needs{})}
	r := &rig{Project: p, t: t, cell: p.Path(".factory", "worktrees", ticket)}
	r.work = filepath.Join(r.cell, "repo")
	r.round = filepath.Join(r.cell, "review", "round-1")
	r.rehash()
	return r
}

// rehash records the evidence files' digests again: the fixture's placeholders put this machine's paths into a log, so
// its bytes are not the ones 0.38.1 hashed.
func (r *rig) rehash() {
	path := filepath.Join(r.cell, "evidence", "summary.json")
	if _, err := os.Stat(path); err != nil {
		return
	}
	m := r.readJSON(path)
	files, _ := m["evidence_files"].([]any)
	for _, f := range files {
		entry := f.(map[string]any)
		entry["sha256"] = sha256Of(filepath.Join(r.cell, "evidence", entry["file"].(string)))
	}
	r.writeJSON(path, m)
}

// verified is the verified fixture, ready for review.
func verified(t *testing.T) *rig { t.Helper(); return newRig(t, "verified") }

func (r *rig) readJSON(path string) map[string]any {
	r.t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		r.t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		r.t.Fatalf("%s: %v", path, err)
	}
	return m
}

func (r *rig) writeJSON(path string, v any) {
	r.t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		r.t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		r.t.Fatal(err)
	}
}

// edit changes fields of a JSON record in the ticket's folder.
func (r *rig) edit(name string, changes map[string]any) {
	r.t.Helper()
	path := filepath.Join(r.cell, name)
	m := r.readJSON(path)
	for k, v := range changes {
		m[k] = v
	}
	r.writeJSON(path, m)
}

func (r *rig) cellJSON() map[string]any { return r.readJSON(filepath.Join(r.cell, "cell.json")) }

func (r *rig) config(v map[string]any) { r.writeJSON(r.Path(".factory", "config.json"), v) }

func (r *rig) decision() map[string]any {
	return r.readJSON(filepath.Join(r.cell, "review", "decision.json"))
}

func (r *rig) roundDecision() map[string]any {
	return r.readJSON(filepath.Join(r.round, "decision.json"))
}

func (r *rig) packet() map[string]any { return r.readJSON(filepath.Join(r.round, "packet.json")) }

// commitInWork commits files on the ticket's branch and returns the new head.
func (r *rig) commitInWork(files map[string]string) string {
	r.t.Helper()
	for name, text := range files {
		path := filepath.Join(r.work, name)
		os.MkdirAll(filepath.Dir(path), 0o755)
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			r.t.Fatal(err)
		}
	}
	r.GitIn(r.work, "add", "-A")
	r.GitIn(r.work, "commit", "-q", "-m", "late change")
	return r.GitIn(r.work, "rev-parse", "HEAD")
}

// reverify makes the branch's current commit the built and verified one, as the build and verify stations would.
func (r *rig) reverify() {
	head := r.GitIn(r.work, "rev-parse", "HEAD")
	r.edit("build-report.json", map[string]any{"head": head})
	r.edit("evidence/summary.json", map[string]any{"head": head})
	r.edit("cell.json", map[string]any{"stage": "verified"})
}

func (r *rig) mach(args ...string) *testkit.Ran {
	r.t.Helper()
	return r.Mach(append([]string{"review"}, args...)...)
}

func (r *rig) ok(args ...string) map[string]any {
	r.t.Helper()
	var out map[string]any
	r.mach(args...).OK().Into(&out)
	return out
}

func (r *rig) refused(code string, args ...string) string {
	r.t.Helper()
	message, next := r.mach(args...).Refused(code)
	return message + " " + next
}

func (r *rig) start() map[string]any { r.t.Helper(); return r.ok("start", ticket) }

func blocker(changes map[string]any) map[string]any {
	f := map[string]any{"severity": "blocker", "title": "Email is never validated", "detail": detail, "file": "app/invite.py", "line": 2, "rule": "FR-01"}
	for k, v := range changes {
		if v == nil {
			delete(f, k)
		} else {
			f[k] = v
		}
	}
	return f
}

func note(changes map[string]any) map[string]any {
	f := map[string]any{"severity": "note", "title": "README could say more", "detail": "Consider one more sentence on what an admin sees afterwards."}
	for k, v := range changes {
		f[k] = v
	}
	return f
}

func security(impact string, changes map[string]any) map[string]any {
	c := map[string]any{"class": "security", "impact": impact, "rule": "REVIEW.md: no secrets in logs"}
	for k, v := range changes {
		c[k] = v
	}
	return blocker(c)
}

// file writes a findings file outside the project and returns its path.
func (r *rig) file(content any) string {
	r.t.Helper()
	r.count++
	path := filepath.Join(filepath.Dir(r.Dir), fmt.Sprintf("findings-%d.json", r.count))
	if s, ok := content.(string); ok {
		os.WriteFile(path, []byte(s), 0o644)
	} else {
		r.writeJSON(path, content)
	}
	return path
}

func findings(items ...map[string]any) map[string]any {
	list := []any{}
	for _, i := range items {
		list = append(list, i)
	}
	return map[string]any{"summary": summaryText, "findings": list}
}

func (r *rig) submit(role string, items ...map[string]any) *testkit.Ran {
	r.t.Helper()
	return r.mach("submit", ticket, "--reviewer", role, "--findings", r.file(findings(items...)))
}

func (r *rig) vote(role string, items ...map[string]any) map[string]any {
	r.t.Helper()
	var out map[string]any
	r.submit(role, items...).OK().Into(&out)
	return out
}

// bad submits and expects a refusal under code with no vote recorded; it returns the words.
func (r *rig) bad(code, role string, content any) string {
	r.t.Helper()
	ran := r.mach("submit", ticket, "--reviewer", role, "--findings", r.file(content))
	message, next := ran.Refused(code)
	if _, err := os.Stat(filepath.Join(r.round, "votes", role+".json")); err == nil {
		r.t.Fatalf("a refused submission recorded a vote")
	}
	return message + " " + next
}

func (r *rig) cast(rejecting ...string) {
	r.t.Helper()
	for _, role := range panel3 {
		if contains(rejecting, role) {
			r.vote(role, blocker(nil))
		} else {
			r.vote(role)
		}
	}
}

func (r *rig) tally() map[string]any { r.t.Helper(); return r.ok("tally", ticket) }

func (r *rig) log() []map[string]any {
	data, _ := os.ReadFile(filepath.Join(r.cell, "lifecycle.jsonl"))
	var out []map[string]any
	for _, line := range strings.Split(string(data), "\n") {
		var m map[string]any
		if json.Unmarshal([]byte(line), &m) == nil {
			out = append(out, m)
		}
	}
	return out
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func has(t *testing.T, text, want string) {
	t.Helper()
	if !strings.Contains(text, want) {
		t.Fatalf("wanted %q in:\n%s", want, text)
	}
}

func eq[T comparable](t *testing.T, got, want T, what string) {
	t.Helper()
	if got != want {
		t.Fatalf("%s: got %v, want %v", what, got, want)
	}
}

func seatsOf(m map[string]any) string {
	var out []string
	for _, s := range m["panel"].([]any) {
		seat := s.(map[string]any)
		out = append(out, seat["role"].(string)+":"+seat["model"].(string))
	}
	return strings.Join(out, ",")
}

func num(v any) int { f, _ := v.(float64); return int(f) }
