// Package testkit is what MACH's own tests stand on: a scratch project with a real Git repository, a way to run a mach
// command in it and read the answer, and stand-in programs for the ones MACH calls (claude, gh).
package testkit

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"mach/internal/cli"
	"mach/internal/gitx"
	"mach/internal/store"
)

// Project is a scratch project in a temporary folder, removed when the test ends.
type Project struct {
	T      testing.TB
	Dir    string
	Root   *cli.Command     // the command tree Mach runs; set by the test (or by its package's helper)
	Now    func() time.Time // the clock commands see; a fixed, advancing clock by default
	Env    map[string]string
	bin    string
	onPath bool
	tick   time.Time
}

// New makes a project: a Git repository on branch main with one commit, and an empty .factory folder. A test with its
// own project may call t.Parallel, unless it uses Program.
func New(t testing.TB) *Project {
	t.Helper()
	p := bare(t)
	if err := os.MkdirAll(store.In(p.Dir).Factory(), 0o755); err != nil {
		t.Fatal(err)
	}
	p.Git("init", "--quiet", "--initial-branch=main")
	p.Write("README.md", "# A scratch project\n")
	p.Commit("Start")
	return p
}

var gitEnv sync.Once

// bare is an empty project folder with its clock and its folder for stand-in programs, and no repository yet.
func bare(t testing.TB) *Project {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p := &Project{T: t, Dir: filepath.Join(dir, "project"), Env: map[string]string{}, bin: filepath.Join(dir, "bin"),
		tick: time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)}
	p.Now = func() time.Time { p.tick = p.tick.Add(time.Second); return p.tick }
	for _, d := range []string{p.Dir, p.bin} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// Git reads nothing of the machine's own: no user or system settings, a fixed author. The same for every test, so
	// it is set once for the process and tests stay free to run in parallel.
	gitEnv.Do(func() {
		// No test may reach the real claude or gh: a refusing stand-in for each is first on PATH for the whole test
		// process. A test that needs one that answers puts its own in front with Program.
		if guard, err := os.MkdirTemp("", "mach-test-guard-"); err == nil {
			for _, name := range []string{"claude", "gh"} {
				body := "#!/bin/sh\necho \"testkit: a test tried to start the real " + name + "; give it a stand-in with Program\" >&2\nexit 97\n"
				_ = os.WriteFile(filepath.Join(guard, name), []byte(body), 0o755)
			}
			os.Setenv("PATH", guard+string(os.PathListSeparator)+os.Getenv("PATH"))
		}
		// GIT_CONFIG_NOSYSTEM also turns off the settings Apple's Git carries inside itself (init.defaultBranch), and
		// core.excludesFile the ignore file a person keeps under ~/.config/git, so a test sees what a new machine does.
		for k, v := range map[string]string{"GIT_CONFIG_GLOBAL": os.DevNull, "GIT_CONFIG_SYSTEM": os.DevNull, "GIT_CONFIG_NOSYSTEM": "1",
			"GIT_CONFIG_COUNT": "3", "GIT_CONFIG_KEY_0": "core.excludesFile", "GIT_CONFIG_VALUE_0": os.DevNull,
			// Git tidies a repository in the background after a fetch or a commit; that would still be writing when a
			// test's folder is removed.
			"GIT_CONFIG_KEY_1": "gc.auto", "GIT_CONFIG_VALUE_1": "0", "GIT_CONFIG_KEY_2": "maintenance.auto", "GIT_CONFIG_VALUE_2": "false",
			"GIT_AUTHOR_NAME": "Dana Test", "GIT_AUTHOR_EMAIL": "dana@example.test", "GIT_COMMITTER_NAME": "Dana Test",
			"GIT_COMMITTER_EMAIL": "dana@example.test"} {
			os.Setenv(k, v)
		}
	})
	return p
}

// Path is a path inside the project.
func (p *Project) Path(name ...string) string {
	return filepath.Join(append([]string{p.Dir}, name...)...)
}

// Write writes a file in the project, creating its folders.
func (p *Project) Write(name, text string) {
	p.T.Helper()
	if err := store.WriteFile(p.Path(name), []byte(text), 0o644); err != nil {
		p.T.Fatal(err)
	}
}

// Read is a file's text; the test fails if it is not there.
func (p *Project) Read(name string) string {
	p.T.Helper()
	data, err := os.ReadFile(p.Path(name))
	if err != nil {
		p.T.Fatal(err)
	}
	return string(data)
}

// Exists reports whether a file or folder is in the project.
func (p *Project) Exists(name string) bool { _, err := os.Lstat(p.Path(name)); return err == nil }

// Record writes a JSON record in the project.
func (p *Project) Record(name string, v any) {
	p.T.Helper()
	if err := store.Write(p.Path(name), v); err != nil {
		p.T.Fatal(err)
	}
}

// Git runs a Git command in the project's own folder and returns its output; the test fails if Git does.
func (p *Project) Git(args ...string) string { p.T.Helper(); return p.GitIn(p.Dir, args...) }

// GitIn is Git in another folder (a ticket's working copy).
func (p *Project) GitIn(dir string, args ...string) string {
	p.T.Helper()
	out, err := gitx.At(dir).Out(context.Background(), args...)
	if err != nil {
		p.T.Fatal(err)
	}
	return out
}

// Commit commits everything in the project's own folder and returns the commit.
func (p *Project) Commit(message string) string {
	p.T.Helper()
	p.Git("add", "--all")
	p.Git("commit", "--quiet", "--allow-empty", "-m", message)
	return p.Git("rev-parse", "HEAD")
}

// Program puts a stand-in program named name first on PATH: a shell script with the given body. Use it for claude, gh
// and anything else MACH would start. It changes the process's PATH until the test ends, so a test that calls it must
// not call t.Parallel.
func (p *Project) Program(name, body string) {
	p.T.Helper()
	if !p.onPath {
		p.T.Setenv("PATH", p.bin+string(os.PathListSeparator)+os.Getenv("PATH")) // so this test cannot be parallel
		p.onPath = true
	}
	if err := store.WriteFile(filepath.Join(p.bin, name), []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		p.T.Fatal(err)
	}
}

// Ran is how one mach command ended.
type Ran struct {
	T      testing.TB
	Code   int
	Stdout string
	Stderr string
}

// Mach runs one mach command in the project with --json, in this process, and returns how it ended.
func (p *Project) Mach(args ...string) *Ran { p.T.Helper(); return p.MachIn(p.Dir, args...) }

// MachIn is Mach run from another folder.
func (p *Project) MachIn(dir string, args ...string) *Ran {
	p.T.Helper()
	if p.Root == nil {
		p.T.Fatal("testkit: set Project.Root to the command tree before calling Mach")
	}
	var stdout, stderr bytes.Buffer
	env := func(name string) string {
		if v, ok := p.Env[name]; ok {
			return v
		}
		return os.Getenv(name)
	}
	code := cli.Run(context.Background(), p.Root, withJSON(args),
		cli.IO{Stdout: &stdout, Stderr: &stderr, Stdin: strings.NewReader(""), Env: env, Environ: p.Environ(), Now: p.Now, Dir: dir})
	return &Ran{T: p.T, Code: code, Stdout: stdout.String(), Stderr: stderr.String()}
}

// withJSON is the arguments with --json added: before a "--", after which every word is an argument, or at the end.
func withJSON(args []string) []string {
	out := make([]string, 0, len(args)+1)
	if i := slices.Index(args, "--"); i >= 0 {
		out = append(append(append(out, args[:i]...), "--json"), args[i:]...)
		return out
	}
	return append(append(out, args...), "--json")
}

// Environ is the whole environment a command run by Mach passes to the programs it starts: this process's, with
// p.Env's settings replacing or added to it. A setting of "" stays in it as NAME= (set, and empty), as the getenv a
// command reads gives "" for it too; delete the name from p.Env to leave the process's own value.
func (p *Project) Environ() []string {
	env := make([]string, 0, len(p.Env))
	for _, kv := range os.Environ() {
		if name, _, _ := strings.Cut(kv, "="); !hasKey(p.Env, name) {
			env = append(env, kv)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(p.Env)) {
		env = append(env, name+"="+p.Env[name])
	}
	return env
}

func hasKey(m map[string]string, name string) bool { _, ok := m[name]; return ok }

// OK fails the test unless the command was done, and returns r for chaining.
func (r *Ran) OK() *Ran {
	r.T.Helper()
	if r.Code != 0 {
		r.T.Fatalf("the command ended with %d\nstdout: %s\nstderr: %s", r.Code, r.Stdout, r.Stderr)
	}
	return r
}

// Into reads the answer into v.
func (r *Ran) Into(v any) *Ran {
	r.T.Helper()
	if err := json.Unmarshal([]byte(r.Stdout), v); err != nil {
		r.T.Fatalf("the answer is not JSON: %v\n%s", err, r.Stdout)
	}
	return r
}

// Refused fails the test unless the command was refused under code, and returns the refusal's message and next step.
func (r *Ran) Refused(code string) (message, next string) {
	r.T.Helper()
	var got struct {
		Refused struct {
			Code    string `json:"code"`
			Message string `json:"message"`
			Next    string `json:"next"`
		} `json:"refused"`
	}
	if r.Code != 1 || json.Unmarshal([]byte(r.Stdout), &got) != nil || got.Refused.Code != code {
		r.T.Fatalf("wanted a refusal under %q; the command ended with %d\nstdout: %s\nstderr: %s", code, r.Code, r.Stdout, r.Stderr)
	}
	return got.Refused.Message, got.Refused.Next
}

// NeedsPython skips a test that runs the sample project's own tests where python3 is not installed. The sample
// project is the one MACH 0.38.1's records were written for, and it is written in Python, so carrying one of its
// tickets on means running Python. MACH_TEST_NO_PYTHON=1 skips these tests on a machine that has Python.
func NeedsPython(t testing.TB) {
	t.Helper()
	if _, err := exec.LookPath("python3"); err != nil || os.Getenv("MACH_TEST_NO_PYTHON") != "" {
		t.Skip("Skipped: this test runs the sample project's own tests, which are written in Python, and python3 is not on PATH. Install Python 3 to run it.")
	}
}
