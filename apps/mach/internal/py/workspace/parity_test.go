package workspace

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"mach/internal/py/pyjson"
)

// The parity tests make one temporary project, copy it aside, run the Go function on it, then put the copy back at the same
// path and run the real workspace.py on it: the answers (values, error messages) and every file written, with what Git holds
// (refs, worktrees, skip-worktree flags, configuration), must be the same.

var fixed = time.Date(2026, 12, 4, 10, 11, 12, 0, time.UTC)

func scriptsDir(t *testing.T) string {
	wd, _ := os.Getwd()
	dir := filepath.Join(wd, "..", "..", "..", "..", "..", "skills", "intent", "scripts")
	if _, err := os.Stat(filepath.Join(dir, "workspace.py")); err != nil {
		t.Skip("workspace.py is not here")
	}
	return dir
}

func needPython(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not here")
	}
}

// gitEnv makes Git's answers the same on every run: no system or user settings but ours, fixed dates.
func gitEnv(t *testing.T) {
	home := t.TempDir()
	global := filepath.Join(home, "gitconfig")
	_ = os.WriteFile(global, []byte("[user]\n\tname = Tess Ter\n\temail = tess@example.com\n[init]\n\tdefaultBranch = main\n"), 0o644)
	t.Setenv("GIT_CONFIG_GLOBAL", global)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_AUTHOR_DATE", "2026-01-02T03:04:05Z")
	t.Setenv("GIT_COMMITTER_DATE", "2026-01-02T03:04:05Z")
	t.Setenv("MACH_EXECUTION_ID", "")
	Clock = func() time.Time { return fixed }
	t.Cleanup(func() { Clock = time.Now; Stderr = os.Stderr })
}

func must(t *testing.T, dir string, argv ...string) string {
	t.Helper()
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v in %s: %v\n%s", argv, dir, err, out)
	}
	return strings.TrimSpace(string(out))
}

func write(t *testing.T, path, text string) {
	t.Helper()
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// newProject is a repository with two commits on main, holding Claude Code's configuration and the exclude file MACH writes.
func newProject(t *testing.T, proj string) {
	t.Helper()
	_ = os.MkdirAll(proj, 0o755)
	must(t, proj, "git", "init", "-q")
	write(t, filepath.Join(proj, "src", "a.txt"), "one\n")
	write(t, filepath.Join(proj, ".claude", "settings.json"), "{}\n")
	write(t, filepath.Join(proj, "sub", ".claude", "x.md"), "x\n")
	write(t, filepath.Join(proj, ".mcp.json"), "{}\n")
	write(t, filepath.Join(proj, "sub", ".mcp.json"), "{}\n")
	must(t, proj, "git", "add", "-A")
	must(t, proj, "git", "commit", "-q", "-m", "first")
	write(t, filepath.Join(proj, "src", "b.txt"), "two\n")
	must(t, proj, "git", "add", "-A")
	must(t, proj, "git", "commit", "-q", "-m", "second")
	write(t, filepath.Join(proj, ".git", "info", "exclude"), "# mach\n.factory/\n")
}

// snapshot is every file under dir (Git's object store, logs and index files left out: their bytes carry times and packing
// choices), plus what each repository found under it says of its refs, worktrees and files.
func snapshot(t *testing.T, dir string) string {
	var lines []string
	var repos []string
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(dir, path)
		parts := strings.Split(rel, string(filepath.Separator))
		inGit := false
		for i, part := range parts {
			if part == ".git" {
				inGit = true
				if i+1 < len(parts) && (parts[i+1] == "objects" || parts[i+1] == "logs") {
					if d.IsDir() {
						return filepath.SkipDir
					}
					return nil
				}
			}
		}
		if d.Name() == ".git" && path != dir {
			repos = append(repos, filepath.Dir(path))
		}
		info, _ := os.Lstat(path)
		switch {
		case info.Mode()&os.ModeSymlink != 0:
			target, _ := os.Readlink(path)
			lines = append(lines, fmt.Sprintf("L %s -> %s", rel, target))
		case d.IsDir():
			lines = append(lines, fmt.Sprintf("D %s %o", rel, info.Mode().Perm()))
		default:
			if inGit && (d.Name() == "index" || strings.HasSuffix(d.Name(), ".lock")) {
				return nil
			}
			data, _ := os.ReadFile(path)
			if len(data) > 400 {
				lines = append(lines, fmt.Sprintf("F %s %x", rel, sha256.Sum256(data)))
			} else {
				lines = append(lines, fmt.Sprintf("F %s %q", rel, data))
			}
		}
		return nil
	})
	sort.Strings(repos)
	for _, repo := range repos {
		rel, _ := filepath.Rel(dir, repo)
		for _, argv := range [][]string{{"for-each-ref", "--format=%(refname) %(objectname)"}, {"worktree", "list", "--porcelain"},
			{"status", "--porcelain", "--ignored"}, {"ls-files", "-v"}, {"rev-parse", "HEAD"}, {"symbolic-ref", "-q", "HEAD"}} {
			cmd := exec.Command("git", argv...)
			cmd.Dir = repo
			out, _ := cmd.CombinedOutput()
			lines = append(lines, fmt.Sprintf("G %s %v:\n%s", rel, argv, out))
		}
	}
	return strings.Join(lines, "\n")
}

func goCall(value any, err error) string {
	if err != nil {
		if exc, ok := err.(*WorkspaceError); ok {
			var step, gitSaid any
			if exc.Step != "" {
				step = exc.Step
			}
			if exc.Said != "" {
				gitSaid = exc.Said
			}
			return pyjson.Dumps(pyjson.M("error", exc.Message, "step", step, "said", gitSaid))
		}
		if exc, ok := err.(*xError); ok {
			return pyjson.Dumps(pyjson.M("error", "XError: "+exc.msg, "code", exc.code))
		}
		return pyjson.Dumps(pyjson.M("error", "Go: "+err.Error()))
	}
	return pyjson.Dumps(pyjson.M("value", value))
}

type xError struct{ msg, code string }

func (e *xError) Error() string { return e.msg }

func makeX(message, code string) error { return &xError{message, code} }

const prelude = `
import sys, os, json, io, contextlib, subprocess
sys.path.insert(0, os.environ['SCRIPTS'])
import workspace
from pathlib import Path
import datetime as _dt
class _FDT(_dt.datetime):
    @classmethod
    def now(cls, tz=None):
        return _dt.datetime(2026, 12, 4, 10, 11, 12, tzinfo=_dt.timezone.utc)
workspace.datetime = _FDT
P = Path(os.environ['PROJ'])
class XError(Exception):
    def __init__(self, message, code=None):
        super().__init__(message)
        self.code = code
def show(v):
    if isinstance(v, Path): return str(v)
    if isinstance(v, dict): return {k: show(x) for k, x in v.items()}
    if isinstance(v, (list, tuple)): return [show(x) for x in v]
    return v
def call(fn):
    try:
        out = {"value": show(fn())}
    except workspace.WorkspaceError as e:
        out = {"error": str(e), "step": e.step, "said": e.said}
    except XError as e:
        out = {"error": "XError: " + str(e), "code": e.code}
    sys.stdout.write(json.dumps(out))
`

func python(t *testing.T, proj, code string) string {
	t.Helper()
	cmd := exec.Command("python3", "-I", "-c", prelude+code)
	cmd.Env = append(os.Environ(), "SCRIPTS="+scriptsDir(t), "PROJ="+proj)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("python: %v\n%s", err, stderr.String())
	}
	return string(out)
}

func reset(t *testing.T, from, to string) {
	t.Helper()
	if _, err := os.Stat(to); err == nil {
		_ = exec.Command("chmod", "-R", "u+w", to).Run()
		if err := os.RemoveAll(to); err != nil {
			t.Fatal(err)
		}
	}
	must(t, filepath.Dir(from), "cp", "-a", from, to)
}

// parity runs setup once, then the Go side and the Python side on the same starting copy at the same path.
func parity(t *testing.T, setup func(t *testing.T, proj string), goSide func(proj string) string, pyCode string) {
	t.Helper()
	needPython(t)
	scriptsDir(t)
	gitEnv(t)
	base, _ := filepath.EvalSymlinks(t.TempDir())
	if strings.Contains(t.Name(), "Unresolved") {
		base = t.TempDir() // on macOS /var/folders/... is a symlink to /private/var/...
	}
	root := filepath.Join(base, "p")
	proj := filepath.Join(root, "proj")
	setup(t, proj)
	snap := filepath.Join(base, "snap")
	must(t, base, "cp", "-a", root, snap)
	gotGo := goSide(proj)
	filesGo := snapshot(t, root)
	reset(t, snap, root)
	gotPy := python(t, proj, pyCode)
	filesPy := snapshot(t, root)
	_ = exec.Command("chmod", "-R", "u+w", base).Run()
	if gotGo != gotPy {
		t.Errorf("answers differ:\n  go: %s\n  py: %s", gotGo, gotPy)
	}
	if filesGo != filesPy {
		a, b := strings.Split(filesGo, "\n"), strings.Split(filesPy, "\n")
		for i := 0; i < len(a) || i < len(b); i++ {
			var x, y string
			if i < len(a) {
				x = a[i]
			}
			if i < len(b) {
				y = b[i]
			}
			if x != y {
				t.Errorf("files differ at line %d:\n  go: %s\n  py: %s", i, x, y)
				break
			}
		}
	}
	if t.Failed() {
		return
	}
	if testing.Verbose() {
		t.Logf("answer: %s", gotGo)
	}
}
