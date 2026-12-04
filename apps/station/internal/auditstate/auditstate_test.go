package auditstate

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mach/station/internal/pyjson"
)

func scripts(t *testing.T) string {
	t.Helper()
	dir, err := filepath.Abs("../../../../skills/intent/scripts")
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func quote(s string) string { b, _ := json.Marshal(s); return string(b) }

const freeze = `import audit_state
from datetime import datetime, timezone
FIXED = datetime(2026, 12, 4, 10, 30, 15, 123456, tzinfo=timezone.utc)
class D(datetime):
    @classmethod
    def now(cls, tz=None):
        return FIXED
audit_state.datetime = D
`

func py(t *testing.T, code string, args ...string) string {
	t.Helper()
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not here")
	}
	prelude := "import sys, json\nsys.dont_write_bytecode = True\nsys.path.insert(0, " + quote(scripts(t)) + ")\nsys.stdout.reconfigure(encoding='utf-8')\n" + freeze
	cmd := exec.Command("python3", append([]string{"-I", "-c", prelude + code}, args...)...)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("python: %v\n%s", err, stderr.String())
	}
	return string(out)
}

var fixed = time.Date(2026, 12, 4, 10, 30, 15, 123456000, time.UTC)

func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func TestStateIsPythons(t *testing.T) {
	Now = func() time.Time { return fixed }
	defer func() { Now = func() time.Time { return time.Now().UTC() } }()
	repo := t.TempDir()
	gitIn(t, repo, "init", "-q")
	empty := t.TempDir()
	gitIn(t, empty, "init", "-q")
	os.WriteFile(filepath.Join(repo, "a"), []byte("a"), 0o644)
	gitIn(t, repo, "add", "-A")
	gitIn(t, repo, "commit", "-q", "-m", "a")
	head := gitIn(t, repo, "rev-parse", "HEAD")
	plain := t.TempDir()

	reports := []string{
		``, `not json`, `[]`,
		`{"timestamp": "2026-12-01T00:00:00+00:00", "head": "` + head + `", "readiness_tier": "Gold", "blockers": ["x"]}`,
		`{"timestamp": "2026-12-01T00:00:00Z", "head": "0123456789abcdef", "readiness_tier": "Silver"}`,
		`{"timestamp": "2026-12-01T00:00:00", "head": "0123456789abcdef", "readiness_tier": "Bronze", "blockers": 0}`,
		`{"timestamp": "2026-12-01T00:00:00", "head": "` + head + `", "readiness_tier": "Bronze"}`,
		`{"timestamp": "2026-10-01T00:00:00+02:00", "head": "` + head + `", "readiness_tier": "Gold"}`,
		`{"head": "` + head + `", "readiness_tier": "Gold"}`,
		`{"timestamp": 5, "head": null, "readiness_tier": null}`,
		`{"timestamp": "2026-12-01", "head": 12, "readiness_tier": ["x"]}`,
		`{"timestamp": "2027-01-01T00:00:00+00:00", "head": "` + head + `", "readiness_tier": "Gold"}`,
		`{"timestamp": "2026-12-01T00:00:00+00:00", "head": "` + head + `", "readiness_tier": "Gold", "blockers": {"a": 1}}`,
	}
	dues := []string{``, `{"at": "2026-12-02T00:00:00+00:00", "code": "c", "ticket_id": "T-1", "words": "w"}`, `{"at": "2026-11-02T00:00:00+00:00"}`,
		`{"at": "2026-12-02T00:00:00", "ticket_id": ""}`, `{"at": null}`, `[1]`}
	configs := []string{`{}`, `{"build": {"require_audit": false}}`, `{"build": {"require_audit": 0}, "audit": {"max_age_days": 2.5}}`,
		`{"audit": {"max_age_days": true}}`, `{"audit": {"max_age_days": null}}`, `{"audit": {"max_age_days": 100}}`, `{"audit": {"max_age_days": 1234567.5}}`,
		`{"audit": {"max_age_days": -1}}`, `{"audit": {"max_age_days": 1e-05}}`, `{"audit": []}`}
	type input struct{ root, config string }
	var inputs []input
	for ri, report := range reports {
		for di, due := range dues {
			for ci, config := range configs {
				if ci > 0 && (ri+di)%3 != 0 { // every report and due with the default settings, a third of them with each other
					continue
				}
				root := []string{repo, empty, plain}[(ri+di+ci)%3]
				dir := filepath.Join(t.TempDir(), "p")
				os.MkdirAll(filepath.Join(dir, ".factory"), 0o755)
				os.Symlink(filepath.Join(root, ".git"), filepath.Join(dir, ".git"))
				if root == plain {
					os.Remove(filepath.Join(dir, ".git"))
				}
				if report != "" {
					os.WriteFile(filepath.Join(dir, Report), []byte(report), 0o644)
				}
				if due != "" {
					os.WriteFile(filepath.Join(dir, Due), []byte(due), 0o644)
				}
				inputs = append(inputs, input{dir, config})
			}
		}
	}
	var pyIn []any
	var got strings.Builder
	for _, in := range inputs {
		pyIn = append(pyIn, []any{in.root, in.config})
		config, _ := pyjson.Loads([]byte(in.config))
		got.WriteString(pyjson.Dumps(State(in.root, pyjson.Dict(config), nil)) + "\n")
	}
	want := py(t, `from pathlib import Path
for root, config in json.loads(sys.argv[1]):
    print(json.dumps(audit_state.state(Path(root), json.loads(config))))
`, pyjson.Dumps(pyIn))
	for _, word := range []string{`"baseline-failed"`, `"too-old"`, `"bronze-moved"`, `"state": "ok"`, `"state": "bronze"`, `"note"`, `"off"`, `"missing"`, `days ago`, `"HEAD"`, `2.5) allows`} {
		if !strings.Contains(want, word) {
			t.Errorf("no answer holds %s", word)
		}
	}
	g, w := strings.Split(got.String(), "\n"), strings.Split(want, "\n")
	if len(g) != len(w) {
		t.Fatalf("%d answers, want %d", len(g), len(w))
	}
	for i := range g {
		if g[i] != w[i] {
			t.Errorf("%v:\n got %s\nwant %s", inputs[i], g[i], w[i])
		}
	}
}

func TestMarkDueIsPythons(t *testing.T) {
	Now = func() time.Time { return fixed }
	defer func() { Now = func() time.Time { return time.Now().UTC() } }()
	goRoot, pyRoot := t.TempDir(), t.TempDir()
	MarkDue(goRoot, "baseline-failed", "T-1", "A build's tests failed — é \"x\"")
	py(t, `audit_state.mark_due(__import__("pathlib").Path(sys.argv[1]), "baseline-failed", "T-1", "A build's tests failed — é \"x\"")`, pyRoot)
	g, _ := os.ReadFile(filepath.Join(goRoot, Due))
	w, _ := os.ReadFile(filepath.Join(pyRoot, Due))
	if string(g) != string(w) || len(g) == 0 {
		t.Errorf("\n got %s\nwant %s", g, w)
	}
	// a file where the folder belongs: nothing written, nothing raised
	blocked := t.TempDir()
	os.WriteFile(filepath.Join(blocked, ".factory"), nil, 0o644)
	MarkDue(blocked, "c", "T-1", "w")
}
