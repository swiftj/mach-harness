// Package testkit builds real temporary projects, MACH's real program and a stand-in claude for the host's tests. It is
// imported only by tests.
package testkit

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"

	"mach/studio/internal/engine"
)

// IntentText is the slice's why the engine's own tests use.
const IntentText = `# Intent: Invite a teammate

- **Slice:** SLICE-001 at specs/slices/SLICE-001-invite-teammate.md
- **Status:** Ready for approval

## Why

- **Problem:** A workspace admin cannot bring a colleague into the workspace.
- **Who it is for:** A workspace admin.
- **Success looks like:** The colleague receives an invitation.

## Goal ancestry

- **Goal:** Teams can work together
- **Epic:** EPIC-001: Team membership
- **Slice:** SLICE-001: An admin invites one teammate by email.

## Constraints

- None.

## Risk

- **Tier:** High
- **Reason:** It grants access to a workspace.

## Deferred work

- Inviting many teammates at once (SLICE-002)
`

// SpecName is the fixture spec's file name.
const SpecName = "SLICE-001-invite-teammate.md"

// RepoRoot is the repository that holds this module, found by walking up from the test's folder.
func RepoRoot(t testing.TB) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "apps", "mach", "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("could not find the repository root above the test")
		}
		dir = parent
	}
}

// HostRoot is this module's folder, apps/studio.
func HostRoot(t testing.TB) string {
	return filepath.Join(RepoRoot(t), "apps", "studio")
}

var (
	builtMu sync.Mutex
	built   = map[string]string{}
)

// build builds a Go program once per test process, into a folder shared by every test process of
// this computer (each build is renamed into place, so a test running the last one is never
// disturbed), and returns its path. Go's build cache makes every build after the first quick.
func build(t testing.TB, name, module, pkg string) string {
	t.Helper()
	builtMu.Lock()
	defer builtMu.Unlock()
	if path, ok := built[name]; ok {
		return path
	}
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go is not installed")
	}
	dir := filepath.Join(os.TempDir(), "mach-studio-testkit")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		dir = resolved
	}
	fresh, err := os.CreateTemp(dir, name+"-*")
	if err != nil {
		t.Fatal(err)
	}
	fresh.Close()
	cmd := exec.Command("go", "build", "-o", fresh.Name(), pkg)
	cmd.Dir = module
	if out, err := cmd.CombinedOutput(); err != nil {
		os.Remove(fresh.Name())
		t.Fatalf("building %s: %v\n%s", name, err, out)
	}
	path := filepath.Join(dir, name)
	if err := os.Rename(fresh.Name(), path); err != nil {
		t.Fatal(err)
	}
	built[name] = path
	return path
}

// MachPrefix is a regular expression for every spelling of "<mach> studio" the interviewer's rules
// allow, for the paths of MACH's program given (interview.Paths.Machs): each bare, in single quotes
// and in double quotes. MachSpellings is how many there are.
func MachPrefix(machs []string) string {
	var spelled []string
	for _, mach := range machs {
		quoted := regexp.QuoteMeta(mach)
		spelled = append(spelled, quoted, "'"+quoted+"'", `"`+quoted+`"`)
	}
	return "(?:" + strings.Join(spelled, "|") + ") studio"
}

// MachSpellings is the number of spellings MachPrefix matches.
func MachSpellings(machs []string) int { return 3 * len(machs) }

// Mach is MACH's program, built from apps/mach.
func Mach(t testing.TB) string {
	t.Helper()
	return build(t, "mach", filepath.Join(RepoRoot(t), "apps", "mach"), "./cmd/mach")
}

// HoldLock holds an interview lock file from another process, which records pid in it (its own when
// pid is 0), until the test ends.
func HoldLock(t testing.TB, lock string, pid int) *exec.Cmd {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(lock), 0o755); err != nil {
		t.Fatal(err)
	}
	holder := exec.Command(build(t, "holdlock", HostRoot(t), "./internal/testkit/holdlock"), lock, strconv.Itoa(pid))
	out, err := holder.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := holder.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { holder.Process.Kill(); holder.Wait() })
	out.Read(make([]byte, 5)) // "held"
	return holder
}

// Fixture is the ready slice spec the engine's own tests use.
func Fixture(t testing.TB) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(HostRoot(t), "internal", "testkit", "testdata", SpecName))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// Git runs git in dir and fails the test on error.
func Git(t testing.TB, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// NewProject makes a project the way the engine's own tests do: a Git repository with a committed
// README and a configured identity. The path is free of symbolic links.
func NewProject(t testing.TB) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	project := filepath.Join(dir, "project")
	if err := os.Mkdir(project, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, "README.md"), []byte("# Sample\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	InstallSkills(t, project)
	Git(t, project, "init", "-q", "-b", "main")
	Git(t, project, "config", "user.name", "Pat PM")
	Git(t, project, "config", "user.email", "pat@example.com")
	Git(t, project, "config", "commit.gpgsign", "false")
	Git(t, project, "add", "-A")
	Git(t, project, "commit", "-q", "-m", "start")
	return project
}

// InstallSkills puts the two skills Product Studio reads into the project where `mach install`
// puts them, .claude/skills/mach-<name>, without their scripts (an install has none): intent (the
// interview method, the slice template, the spec rules) and studio (the why's template, and the skill
// the interviewer opens with /mach-studio).
func InstallSkills(t testing.TB, project string) {
	t.Helper()
	for _, name := range []string{"intent", "studio"} {
		from := filepath.Join(RepoRoot(t), "skills", name)
		to := filepath.Join(project, ".claude", "skills", "mach-"+name)
		err := filepath.WalkDir(from, func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			rel, _ := filepath.Rel(from, path)
			if d.IsDir() {
				if rel == "scripts" || rel == "__pycache__" {
					return filepath.SkipDir
				}
				return os.MkdirAll(filepath.Join(to, rel), 0o755)
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			return os.WriteFile(filepath.Join(to, rel), data, 0o644)
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

// NewEngine is the real engine for a project.
func NewEngine(t testing.TB, project string, adjust ...func(*engine.Config)) *engine.Engine {
	t.Helper()
	cfg := engine.Config{Mach: Mach(t), Project: project}
	for _, f := range adjust {
		f(&cfg)
	}
	e, err := engine.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

// Draft is a path inside the project's draft workspace.
func Draft(project string, rel ...string) string {
	return filepath.Join(append([]string{project, ".factory", "studio", "draft"}, rel...)...)
}
