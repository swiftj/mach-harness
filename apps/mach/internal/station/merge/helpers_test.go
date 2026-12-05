package merge

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mach/internal/cli"
	"mach/internal/proc"
	"mach/internal/testkit"
)

const id = "LOCAL-001"

// stand-ins for the needs of other areas.
type standIn struct {
	landed *Landed
}

func (s *standIn) needs() Needs {
	return Needs{
		SpecSHA256: func(text string) string { sum := sha256.Sum256([]byte(text)); return hex.EncodeToString(sum[:]) },
		AlreadyLanded: func(context.Context, string, string, string, []string) (*Landed, error) {
			return s.landed, nil
		},
		SharedSliceIDs: func(*cli.Call) ([]int, error) { return nil, nil },
	}
}

type fx struct {
	*testkit.Project
	t        *testing.T
	stand    *standIn
	suiteDir string
}

func fixture(t *testing.T, name string) *fx {
	t.Helper()
	p := testkit.Fixture(t, name)
	s := &standIn{}
	p.Root = &cli.Command{Name: "mach", Sub: Commands(s.needs())}
	f := &fx{Project: p, t: t, stand: s}
	f.suite("pass") // the project's tests, as the build recorded them, are a stand-in here
	return f
}

func (f *fx) cellDir(name ...string) string {
	return f.Path(append([]string{".factory", "worktrees", id}, name...)...)
}
func (f *fx) work(name ...string) string { return f.cellDir(append([]string{"repo"}, name...)...) }

func (f *fx) json(path string) map[string]any {
	f.t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		f.t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		f.t.Fatal(err)
	}
	return m
}

func (f *fx) cell() map[string]any     { return f.json(f.cellDir("cell.json")) }
func (f *fx) decision() map[string]any { return f.json(f.cellDir("review", "decision.json")) }

// edit changes a JSON record in place.
func (f *fx) edit(path string, change func(m map[string]any)) {
	f.t.Helper()
	m := f.json(path)
	change(m)
	data, _ := json.MarshalIndent(m, "", "  ")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fx) config(text string) { f.Write(".factory/config.json", text) }

// suite makes the build's test command a stand-in answering each run in turn: "pass", or the output of a failure.
// After the last answer every run passes.
func (f *fx) suite(answers ...string) {
	dir := f.t.TempDir()
	for i, a := range answers {
		script := "exit 0\n"
		if a != "pass" {
			script = "cat <<'EOF'\n" + a + "\nEOF\nexit 1\n"
		}
		os.WriteFile(filepath.Join(dir, fmt.Sprintf("run-%d.sh", i+1)), []byte(script), 0o644)
	}
	runner := filepath.Join(dir, "suite.sh")
	os.WriteFile(runner, []byte(`n=$(cat "$(dirname "$0")/count" 2>/dev/null || echo 0); n=$((n+1)); echo $n > "$(dirname "$0")/count"
f="$(dirname "$0")/run-$n.sh"; if [ -f "$f" ]; then . "$f"; fi; exit 0
`), 0o755)
	f.edit(f.cellDir("build-report.json"), func(m map[string]any) {
		m["tests"].(map[string]any)["command"] = "sh " + proc.Quote(runner)
	})
	f.suiteDir = dir
}

func (f *fx) runs() int {
	data, _ := os.ReadFile(filepath.Join(f.suiteDir, "count"))
	n := 0
	fmt.Sscan(strings.TrimSpace(string(data)), &n)
	return n
}

func (f *fx) head() string { return strings.TrimSpace(f.GitIn(f.work(), "rev-parse", "HEAD")) }
func (f *fx) mainLog() []string {
	return strings.Split(strings.TrimSpace(f.Git("log", "--format=%s", "main")), "\n")
}

// commitMain commits files on the project's main branch.
func (f *fx) commitMain(files map[string]string) string {
	for name, text := range files {
		f.Write(name, text)
		f.Git("add", "--", name)
	}
	f.Git("commit", "-q", "-m", "landed")
	return strings.TrimSpace(f.Git("rev-parse", "HEAD"))
}

func (f *fx) commitWork(name, text string) {
	f.Write(".factory/worktrees/"+id+"/repo/"+name, text)
	f.GitIn(f.work(), "add", "-A")
	f.GitIn(f.work(), "commit", "-q", "-m", "added after review")
}

func (f *fx) result(args ...string) *Result {
	f.t.Helper()
	var r Result
	f.Mach(append([]string{"merge"}, args...)...).OK().Into(&r)
	return &r
}

func (f *fx) refused(code string, args ...string) string {
	f.t.Helper()
	msg, _ := f.Mach(append([]string{"merge"}, args...)...).Refused(code)
	return msg
}

func (f *fx) plan(args ...string) *Plan {
	f.t.Helper()
	var p Plan
	f.Mach(append([]string{"merge", "plan", id}, args...)...).OK().Into(&p)
	return &p
}

// events is the lifecycle log's records of the merge station: type, and data.
func (f *fx) events() []map[string]any {
	data, _ := os.ReadFile(f.cellDir("lifecycle.jsonl"))
	var out []map[string]any
	for _, line := range strings.Split(string(data), "\n") {
		var e map[string]any
		if json.Unmarshal([]byte(line), &e) == nil && e["station"] == "merge" {
			out = append(out, e)
		}
	}
	return out
}

func (f *fx) gates(gate string) []map[string]any {
	var out []map[string]any
	for _, e := range f.events() {
		if d, _ := e["data"].(map[string]any); e["type"] == "gate.evaluated" && d["gate"] == gate {
			out = append(out, d)
		}
	}
	return out
}

// origin gives the project a shared bare repository holding main, as origin.
func (f *fx) origin() string {
	bare := filepath.Join(f.t.TempDir(), "origin.git")
	f.Git("init", "-q", "--bare", bare)
	f.Git("remote", "add", "origin", bare)
	f.Git("push", "-q", "-u", "origin", "main")
	return bare
}

// anotherEngineerLands pushes a commit onto origin's main from another clone.
func (f *fx) anotherEngineerLands(bare string, files map[string]string) string {
	other := filepath.Join(filepath.Dir(bare), "other")
	if _, err := os.Stat(other); err != nil {
		f.GitIn(filepath.Dir(bare), "clone", "-q", bare, other)
		f.GitIn(other, "config", "user.name", "Other")
		f.GitIn(other, "config", "user.email", "other@example.com")
	}
	f.GitIn(other, "pull", "-q", "--no-rebase", "origin", "main")
	for name, text := range files {
		os.MkdirAll(filepath.Dir(filepath.Join(other, name)), 0o755)
		os.WriteFile(filepath.Join(other, name), []byte(text), 0o644)
	}
	f.GitIn(other, "add", "-A")
	f.GitIn(other, "commit", "-q", "-m", "another engineer's work")
	f.GitIn(other, "push", "-q", "origin", "HEAD:main")
	return strings.TrimSpace(f.GitIn(other, "rev-parse", "HEAD"))
}

// gh is a stand-in for gh: it logs every call, opens pull request 12, merges unless blocked, and answers views.
func (f *fx) gh() string {
	dir := f.t.TempDir()
	f.Program("gh", `d=`+proc.Quote(dir)+`; printf '%s\n' "$*" >> "$d/calls"
case "$1 $2" in
"pr create") echo "https://github.com/acme/app/pull/12" ;;
"pr merge") if [ -f "$d/block" ]; then echo "Pull request is not mergeable: required status checks are pending" >&2; exit 1; fi; touch "$d/merged" ;;
"pr view") if [ -f "$d/merged" ]; then echo '{"state":"MERGED","mergeCommit":{"oid":"ffffffffffffffffffffffffffffffffffffffff"}}'; else echo '{"state":"OPEN","mergeCommit":null}'; fi ;;
"pr close") ;;
*) n=$(ls "$d" | grep -c stdin); cat > "$d/stdin-$n"; if [ "$1" = api ] && [ -f "$d/apifail" ]; then echo "HTTP 422: Unprocessable Entity" >&2; exit 1; fi
   if [ "$1 $2" = "pr comment" ] && [ -f "$d/commentfail" ]; then echo "HTTP 422" >&2; exit 1; fi; echo '{}' ;;
esac
`)
	return dir
}

func gitRun(dir string, args ...string) (string, error) {
	res, err := proc.Run(context.Background(), proc.Cmd{Argv: append([]string{"git"}, args...), Dir: dir})
	if err == nil && !res.OK() {
		err = fmt.Errorf("git %v: %s", args, res.Stderr)
	}
	return res.Stdout, err
}

func ghCalls(dir string) []string {
	data, _ := os.ReadFile(filepath.Join(dir, "calls"))
	return strings.Split(strings.TrimSpace(string(data)), "\n")
}

func ghPosts(dir string) []string {
	names, _ := filepath.Glob(filepath.Join(dir, "stdin-*"))
	var out []string
	for _, n := range names {
		data, _ := os.ReadFile(n)
		out = append(out, string(data))
	}
	return out
}
