package workspace

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"mach/internal/gitx"
	"mach/internal/proc"
	"mach/internal/refusal"
	"mach/internal/store"
	"mach/internal/testkit"
)

var ctx = context.Background()

var claudeFiles = map[string]string{
	".claude/agents/mach-builder.md":       "builder v1\n",
	".claude/skills/mach-build/SKILL.md":   "build v1\n",
	".claude/workflows/mach-belt.js":       "belt v1\n",
	".claude/settings.json":                "{}\n",
	".mcp.json":                            "{\"mcpServers\": {}}\n",
	"packages/web/.claude/agents/local.md": "nested\n",
	"packages/web/.mcp.json":               "{}\n",
}

var machUpdate = map[string]string{
	".claude/agents/mach-builder.md":   "builder v2\n",
	".claude/skills/mach-new/SKILL.md": "new skill\n",
	".mcp.json":                        "{\"mcpServers\": {\"x\": {}}}\n",
}

var now = time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)

func put(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, text := range files {
		if err := store.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// run is a Git command whose failure the test expects or allows.
func run(dir string, args ...string) proc.Result {
	res, _ := gitx.At(dir).Run(ctx, args...)
	return res
}

func notRoot(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("as root, a read-only folder refuses nothing")
	}
}

// guard puts an empty, read-only .claude folder in a checkout, so the system refuses any write under it, as the sandbox does.
func guard(t *testing.T, work string) {
	t.Helper()
	notRoot(t)
	folder := filepath.Join(work, ".claude")
	if present(folder) {
		t.Fatal("a ticket's checkout holds no .claude folder")
	}
	if err := os.Mkdir(folder, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(folder, 0o755) })
}

// holdsNone fails unless no .claude folder with anything in it and no .mcp.json is in the checkout.
func holdsNone(t *testing.T, work string) {
	t.Helper()
	var found []string
	_ = filepath.WalkDir(work, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() && d.Name() == ".git" {
			return filepath.SkipDir
		}
		if d.IsDir() && d.Name() == ".claude" {
			if entries, _ := os.ReadDir(path); len(entries) > 0 {
				found = append(found, path)
			}
		}
		if d.Name() == ".mcp.json" {
			found = append(found, path)
		}
		return nil
	})
	if len(found) > 0 {
		t.Fatalf("the checkout holds Claude Code configuration: %v", found)
	}
}

func clean(t *testing.T, work string) {
	t.Helper()
	if s := run(work, "status", "--porcelain", "--untracked-files=all").Stdout; s != "" {
		t.Fatalf("the checkout shows changes:\n%s", s)
	}
}

func withClaudeFiles(t *testing.T) *testkit.Project {
	p := testkit.New(t)
	put(t, p.Dir, claudeFiles)
	p.Commit("claude config")
	return p
}

func repoOf(p *testkit.Project, ticket string) string { return store.In(p.Dir).Ticket(ticket, "repo") }

func asError(t *testing.T, err error) *Error {
	t.Helper()
	var e *Error
	if !errors.As(err, &e) {
		t.Fatalf("wanted a workspace error, got %v", err)
	}
	return e
}

// standIn puts a git first on PATH that runs body (a shell fragment) before the real git, which it then runs.
func standIn(t *testing.T, p *testkit.Project, body string) {
	t.Helper()
	real, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	p.Program("git", body+"\nexec "+real+" \"$@\"")
}

// tests/test_cell_workspace.py::ProtectedPathTest

func TestProtected(t *testing.T) {
	t.Parallel()
	for _, name := range []string{".claude/agents/x.md", ".claude", "./.claude/settings.json", "packages/web/.claude/skills/a/SKILL.md",
		".mcp.json", "tools/.mcp.json", "`.claude/workflows/mach-belt.js`"} {
		if !Protected(name) {
			t.Errorf("%s should be protected", name)
		}
	}
	for _, name := range []string{"src/claude.py", "docs/.claude.md", "CLAUDE.md", "mcp.json", ".mcp.json.example", "claude/agents/x.md", ""} {
		if Protected(name) {
			t.Errorf("%s should not be protected", name)
		}
	}
}

func TestVersionProblem(t *testing.T) {
	t.Parallel()
	if VersionProblem(Version{2, 36, 0}, true) != "" || VersionProblem(Version{3, 0, 0}, true) != "" {
		t.Error("2.36 and later are enough")
	}
	if got := VersionProblem(Version{2, 35, 8}, true); !strings.Contains(got, "needs Git 2.36 or later; this is Git 2.35.8") {
		t.Error(got)
	}
	if got := VersionProblem(Version{}, false); !strings.Contains(got, "could not read Git's version") {
		t.Error(got)
	}
}

// tests/test_cell_workspace.py::OpenTest

func TestCreateLeavesOutClaudeConfigAndTheBranchKeepsIt(t *testing.T) {
	t.Parallel()
	p := withClaudeFiles(t)
	work := repoOf(p, "LOCAL-001")
	if err := Create(ctx, p.Dir, work, "feature/LOCAL-001", ""); err != nil {
		t.Fatal(err)
	}
	if !p.Exists(".factory/worktrees/LOCAL-001/repo/README.md") {
		t.Error("the checkout holds the project's files")
	}
	holdsNone(t, work)
	clean(t, work)
	if !IsSparse(ctx, work) || IsSparse(ctx, p.Dir) {
		t.Error("the checkout is sparse and the project's own folder is not")
	}
	if got := p.GitIn(work, "show", "HEAD:.claude/agents/mach-builder.md"); got != "builder v1" {
		t.Errorf("the branch still carries the files: %q", got)
	}
	var skipped []string
	for _, line := range strings.Split(p.GitIn(work, "ls-files", "-t"), "\n") {
		if name, ok := strings.CutPrefix(line, "S "); ok {
			skipped = append(skipped, name)
		}
	}
	var want []string
	for name := range claudeFiles {
		want = append(want, name)
	}
	sort.Strings(skipped)
	sort.Strings(want)
	if strings.Join(skipped, ",") != strings.Join(want, ",") {
		t.Errorf("skipped %v, want %v", skipped, want)
	}
	for name := range claudeFiles {
		if !p.Exists(name) {
			t.Errorf("the project's own folder lost %s", name)
		}
	}
	if s := p.Git("status", "--porcelain", "--", ".", ":!.factory"); s != "" {
		t.Errorf("the project's own folder changed: %s", s)
	}
}

func TestGitInACheckoutNeverWritesClaudeConfig(t *testing.T) {
	t.Parallel()
	p := withClaudeFiles(t)
	cutBefore := p.Git("rev-parse", "HEAD")
	work := repoOf(p, "LOCAL-001")
	if err := Create(ctx, p.Dir, work, "feature/LOCAL-001", ""); err != nil {
		t.Fatal(err)
	}
	guard(t, work)
	put(t, work, map[string]string{"src/app.py": "A = 1\n"})
	p.GitIn(work, "add", "-A")
	p.GitIn(work, "commit", "-q", "-m", "cell work")
	put(t, p.Dir, machUpdate) // a MACH update lands on main mid-ticket
	mainHead := p.Commit("update MACH")
	steps := []struct {
		label string
		args  []string
	}{
		{"merge", []string{"merge", "--no-ff", "--no-edit", mainHead}},
		{"stash", []string{"stash", "push", "-u", "-q", "-m", "workspace-test"}},
		{"stash pop", []string{"stash", "pop", "-q"}},
		{"commit", []string{"commit", "-qam", "more"}},
		{"reset", []string{"reset", "-q", "--hard", "HEAD~1"}},
		{"checkout old", []string{"checkout", "-q", "--detach", cutBefore}},
		{"checkout branch", []string{"checkout", "-q", "feature/LOCAL-001"}},
		{"rebase", []string{"rebase", "-q", mainHead}},
	}
	for _, s := range steps {
		if s.label == "stash" {
			put(t, work, map[string]string{"src/app.py": "A = 2\n", "src/new.py": "B = 1\n"})
		}
		if s.label == "commit" {
			put(t, work, map[string]string{"src/app.py": "A = 3\n"})
			p.GitIn(work, "add", "-A")
		}
		if res := run(work, s.args...); !res.OK() {
			t.Fatalf("%s: %s", s.label, res.Stderr)
		}
		holdsNone(t, work)
	}
	clean(t, work)
	if got := p.GitIn(work, "show", "HEAD:.claude/agents/mach-builder.md"); got != "builder v2" {
		t.Error(got)
	}
	if got := p.GitIn(work, "diff", "--name-only", mainHead+"..HEAD"); got != "src/app.py" {
		t.Errorf("the ticket's own change names no Claude Code file: %q", got)
	}
}

func TestAConflictIsAbortedWithoutWritingClaudeConfig(t *testing.T) {
	t.Parallel()
	p := withClaudeFiles(t)
	work := repoOf(p, "LOCAL-001")
	if err := Create(ctx, p.Dir, work, "feature/LOCAL-001", ""); err != nil {
		t.Fatal(err)
	}
	guard(t, work)
	put(t, work, map[string]string{"README.md": "cell\n"})
	p.GitIn(work, "commit", "-qam", "cell")
	put(t, p.Dir, map[string]string{"README.md": "main\n"})
	put(t, p.Dir, machUpdate)
	p.Commit("main")
	if run(work, "merge", "--no-ff", "--no-commit", "main").OK() {
		t.Fatal("the merge should conflict")
	}
	if got := p.GitIn(work, "diff", "--name-only", "--diff-filter=U"); got != "README.md" {
		t.Error(got)
	}
	p.GitIn(work, "merge", "--abort")
	holdsNone(t, work)
	clean(t, work)
}

func TestTheGuardRefusesGitInAFullCheckout(t *testing.T) {
	t.Parallel()
	p := withClaudeFiles(t)
	old := repoOf(p, "OLD-1")
	p.Git("worktree", "add", "-q", "-b", "feature/OLD-1", old)
	notRoot(t)
	var folders []string
	_ = filepath.WalkDir(filepath.Join(old, ".claude"), func(path string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			folders = append(folders, path)
		}
		return nil
	})
	for _, f := range folders {
		_ = os.Chmod(f, 0o555)
	}
	t.Cleanup(func() {
		for _, f := range folders {
			_ = os.Chmod(f, 0o755)
		}
	})
	put(t, p.Dir, machUpdate)
	p.Commit("update MACH")
	if run(old, "merge", "--no-edit", "main").OK() {
		t.Error("the guard refuses Git's write under .claude")
	}
}

func TestMakingTheCheckoutUnderTheGuard(t *testing.T) {
	notRoot(t)
	p := withClaudeFiles(t)
	work := repoOf(p, "LOCAL-001")
	// The guard is in place the moment Git has registered the worktree, before any file is written.
	t.Setenv("GUARD_DIR", work)
	real, _ := exec.LookPath("git")
	p.Program("git", real+` "$@"; code=$?
if [ "$1" = worktree ] && [ "$2" = add ] && [ $code = 0 ]; then mkdir -m 555 "$GUARD_DIR/.claude"; fi
exit $code`)
	t.Cleanup(func() { _ = os.Chmod(filepath.Join(work, ".claude"), 0o755) })
	if err := Create(ctx, p.Dir, work, "feature/LOCAL-001", ""); err != nil {
		t.Fatal(err)
	}
	holdsNone(t, work)
	clean(t, work)
}

func TestACheckoutMadeBeforeKeepsItsFullCheckout(t *testing.T) {
	t.Parallel()
	p := withClaudeFiles(t)
	old := repoOf(p, "OLD-1")
	p.Git("worktree", "add", "-q", "-b", "feature/OLD-1", old)
	if err := Create(ctx, p.Dir, repoOf(p, "LOCAL-001"), "feature/LOCAL-001", ""); err != nil {
		t.Fatal(err) // turns on per-worktree settings for the repository
	}
	if IsSparse(ctx, old) || !present(filepath.Join(old, ".claude/agents/mach-builder.md")) {
		t.Fatal("the old checkout stays full")
	}
	clean(t, old)
	put(t, old, map[string]string{"src/old.py": "X = 1\n"})
	p.GitIn(old, "add", "-A")
	p.GitIn(old, "commit", "-q", "-m", "old work")
	put(t, p.Dir, machUpdate)
	p.Commit("update MACH")
	p.GitIn(old, "merge", "--no-edit", "main")
	if data, _ := os.ReadFile(filepath.Join(old, ".claude/agents/mach-builder.md")); string(data) != "builder v2\n" {
		t.Error(string(data))
	}
	clean(t, old)
}

// tests/test_cell_workspace.py::NoFallbackTest

func leftovers(p *testkit.Project, ticket string) [3]bool {
	return [3]bool{p.Exists(".factory/worktrees/" + ticket + "/repo"), p.Git("branch", "--list", "feature/"+ticket) != "",
		strings.Contains(p.Git("worktree", "list", "--porcelain"), ".factory/worktrees/"+ticket)}
}

func TestGitRefusingStopsAndLeavesNothing(t *testing.T) {
	t.Parallel()
	p := testkit.New(t)
	p.Git("branch", "feature/LOCAL-001")
	p.Git("worktree", "add", "-q", filepath.Join(filepath.Dir(p.Dir), "elsewhere"), "feature/LOCAL-001")
	_, err := CreateCheckout(ctx, p.Dir, repoOf(p, "LOCAL-001"), "feature/LOCAL-001", "", now)
	e := asError(t, err)
	for _, words := range []string{"git worktree add said: fatal: 'feature/LOCAL-001' is already used by worktree", "Nothing was left behind.", "/mach doctor"} {
		if !strings.Contains(e.Message, words) {
			t.Errorf("%q not in %q", words, e.Message)
		}
	}
	if got := leftovers(p, "LOCAL-001"); got != [3]bool{false, true, false} {
		t.Errorf("the branch was there before, so it stays, and nothing else: %v", got)
	}
}

func TestAFailureAfterTheWorktreeIsMadeUndoesAllOfIt(t *testing.T) {
	p := testkit.New(t)
	standIn(t, p, `if [ "$1" = sparse-checkout ]; then echo "fatal: simulated refusal" >&2; exit 128; fi`)
	err := Create(ctx, p.Dir, repoOf(p, "LOCAL-001"), "feature/LOCAL-001", "")
	if e := asError(t, err); !strings.Contains(e.Message, "git sparse-checkout set said: fatal: simulated refusal.") || e.Step != "sparse" {
		t.Error(e.Message)
	}
	if got := leftovers(p, "LOCAL-001"); got != [3]bool{} {
		t.Errorf("leftovers: %v", got)
	}
	if s := p.Git("status", "--porcelain", "--", ".", ":!.factory"); s != "" {
		t.Error(s)
	}
	os.Remove(filepath.Join(filepath.Dir(p.Dir), "bin", "git"))
	if made, err := CreateCheckout(ctx, p.Dir, repoOf(p, "LOCAL-001"), "feature/LOCAL-001", "", now); err != nil || made.Checkout != Worktree {
		t.Errorf("once Git can, the checkout is made: %v %v", made, err)
	}
}

func TestTheSettingIsTurnedOnOrAskedForPlainly(t *testing.T) {
	p := testkit.New(t)
	if SettingOn(ctx, p.Dir) {
		t.Fatal("a new repository has the setting off")
	}
	put(t, p.Dir, map[string]string{".factory/config.json": `{"workspace": {"isolation": "worktree"}}`})
	standIn(t, p, `if [ "$1" = config ] && [ "$2" = `+Setting+` ]; then
echo "error: could not lock config file .git/config: Operation not permitted" >&2; exit 255; fi`)
	_, err := CreateCheckout(ctx, p.Dir, repoOf(p, "LOCAL-001"), "feature/LOCAL-001", "", now)
	e := asError(t, err)
	for _, words := range []string{"could not be turned on from here: Git said: error: could not lock config file .git/config: Operation not permitted.",
		"terminal outside Claude Code: git config extensions.worktreeConfig true", "Nothing was made."} {
		if !strings.Contains(e.Message, words) {
			t.Errorf("%q not in %q", words, e.Message)
		}
	}
	if !strings.HasSuffix(e.Message, CloneHint) {
		t.Error("the setting that makes MACH use a clone is named last")
	}
	if got := leftovers(p, "LOCAL-001"); got != [3]bool{} {
		t.Errorf("leftovers: %v", got)
	}
	// As the installer leaves it: already on, so making a checkout writes nothing to the repository's settings.
	real, _ := exec.LookPath("git")
	_ = os.Remove(real)
	p.Git("config", Setting, "true")
	standIn(t, p, `if [ "$1" = config ] && [ "$2" = `+Setting+` ]; then exit 255; fi`)
	if _, err := CreateCheckout(ctx, p.Dir, repoOf(p, "LOCAL-001"), "feature/LOCAL-001", "", now); err != nil {
		t.Fatal(err)
	}
}

func TestACheckoutTurnsTheSettingOnWhenItCan(t *testing.T) {
	t.Parallel()
	p := testkit.New(t)
	if refused := TurnOnSetting(ctx, p.Dir); refused != "" || !SettingOn(ctx, p.Dir) {
		t.Errorf("refused %q", refused)
	}
}

func TestAnOldGitIsNamed(t *testing.T) {
	p := testkit.New(t)
	standIn(t, p, `if [ "$1" = --version ]; then echo "git version 2.30.1"; exit 0; fi`)
	_, err := CreateCheckout(ctx, p.Dir, repoOf(p, "LOCAL-001"), "feature/LOCAL-001", "", now)
	if e := asError(t, err); !strings.Contains(e.Message, "A ticket's workspace needs Git 2.36 or later; this is Git 2.30.1. Nothing was made.") {
		t.Error(e.Message)
	}
	if got := leftovers(p, "LOCAL-001"); got != [3]bool{} {
		t.Errorf("leftovers: %v", got)
	}
}

func TestAnExistingTicketFolderIsKept(t *testing.T) {
	p := testkit.New(t)
	put(t, p.Dir, map[string]string{".factory/worktrees/LOCAL-001/from-studio.json": "{}\n"})
	standIn(t, p, `if [ "$1" = --version ]; then exit 1; fi`)
	if _, err := CreateCheckout(ctx, p.Dir, repoOf(p, "LOCAL-001"), "feature/LOCAL-001", "", now); err == nil {
		t.Fatal("an unknown Git version stops it")
	}
	entries, _ := os.ReadDir(p.Path(".factory/worktrees/LOCAL-001"))
	if len(entries) != 1 || entries[0].Name() != "from-studio.json" {
		t.Errorf("the ticket's folder keeps what it had: %v", entries)
	}
	// A checkout folder that is there already is never made over.
	os.Remove(filepath.Join(filepath.Dir(p.Dir), "bin", "git"))
	put(t, p.Dir, map[string]string{".factory/worktrees/LOCAL-001/repo/x": "x"})
	if e := asError(t, Create(ctx, p.Dir, repoOf(p, "LOCAL-001"), "feature/LOCAL-001", "")); e.Step != "exists" {
		t.Error(e.Message)
	}
}

// tests/test_workspace_clone.py: the sandbox that protects the project's .git/worktrees.

func protect(t *testing.T, p *testkit.Project) {
	t.Helper()
	notRoot(t)
	folder := p.Path(".git", "worktrees")
	_ = os.MkdirAll(folder, 0o755)
	_ = os.Chmod(folder, 0o555)
	t.Cleanup(func() { unprotect(p) })
}

func unprotect(p *testkit.Project) { _ = os.Chmod(p.Path(".git", "worktrees"), 0o755) }

func adminFolders(p *testkit.Project) []string {
	entries, _ := os.ReadDir(p.Path(".git", "worktrees"))
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func setting(t *testing.T, p *testkit.Project, value string) {
	put(t, p.Dir, map[string]string{".factory/config.json": `{"workspace": {"isolation": "` + value + `"}}`})
}

func open(t *testing.T, p *testkit.Project, ticket string) Made {
	t.Helper()
	made, err := CreateCheckout(ctx, p.Dir, repoOf(p, ticket), "feature/"+ticket, "", now)
	if err != nil {
		t.Fatal(err)
	}
	return made
}

// tests/test_workspace_clone.py::FallbackTest

func TestAutoFallsBackToACloneSaysSoOnceAndRemembers(t *testing.T) {
	t.Parallel()
	p := testkit.New(t)
	protect(t, p)
	first := open(t, p, "LOCAL-001")
	repo := repoOf(p, "LOCAL-001")
	if !IsClone(repo) || first.Checkout != Clone {
		t.Fatalf("%+v", first)
	}
	if !strings.HasPrefix(first.Notice, "Git could not make a worktree here (") || !strings.Contains(first.Notice, "Permission denied") ||
		!strings.HasSuffix(first.Notice, "To choose yourself, set workspace.isolation in .factory/config.json.") || strings.Contains(first.Notice, "—") {
		t.Error(first.Notice)
	}
	m := Remembered(p.Dir)
	if m == nil || !strings.Contains(m.GitSaid, "Permission denied") || !p.Exists(".factory/local/workspace.json") {
		t.Fatalf("remembered %+v", m)
	}
	if p.Exists(".factory/config.json") {
		t.Error("the shared settings are not written")
	}
	if p.Git("rev-parse", "feature/LOCAL-001") != p.GitIn(repo, "rev-parse", "HEAD") {
		t.Error("the project holds the ticket's branch")
	}
	if len(adminFolders(p)) != 0 {
		t.Error(adminFolders(p))
	}
	// The second ticket goes straight to a clone, and nothing is said again, even with Git able to make worktrees again.
	unprotect(p)
	if second := open(t, p, "LOCAL-002"); second.Checkout != Clone || second.Notice != "" {
		t.Errorf("%+v", second)
	}
	if len(adminFolders(p)) != 0 {
		t.Error(adminFolders(p))
	}
}

func TestALockedConfigFallsBackToAClone(t *testing.T) {
	t.Parallel()
	p := testkit.New(t)
	put(t, p.Dir, map[string]string{".git/config.lock": ""})
	made := open(t, p, "LOCAL-001")
	if made.Checkout != Clone || !strings.Contains(made.Notice, "could not lock config file") || SettingOn(ctx, p.Dir) {
		t.Errorf("%+v", made)
	}
}

func TestTheCloneLeavesOutClaudeConfigAndTheBranchKeepsIt(t *testing.T) {
	t.Parallel()
	p := withClaudeFiles(t)
	protect(t, p)
	open(t, p, "LOCAL-001")
	repo := repoOf(p, "LOCAL-001")
	holdsNone(t, repo)
	clean(t, repo)
	if got := p.GitIn(repo, "show", "HEAD:.mcp.json"); got+"\n" != claudeFiles[".mcp.json"] {
		t.Error(got)
	}
	config, _ := os.ReadFile(filepath.Join(repo, ".git", "config"))
	if strings.Contains(string(config), "hooksPath") || strings.Contains(string(config), "credential") {
		t.Error(string(config))
	}
	hooks, _ := filepath.Glob(filepath.Join(repo, ".git", "hooks", "*"))
	for _, h := range hooks {
		if !strings.HasSuffix(h, ".sample") {
			t.Error("a hook in the clone:", h)
		}
	}
}

func TestTheCloneHasOriginAsTheProjectDoes(t *testing.T) {
	t.Parallel()
	p := testkit.New(t)
	p.Git("remote", "add", "origin", "https://example.invalid/team/app.git")
	setting(t, p, "clone")
	open(t, p, "LOCAL-001")
	repo := repoOf(p, "LOCAL-001")
	if got := p.GitIn(repo, "remote", "get-url", "origin"); got != "https://example.invalid/team/app.git" {
		t.Error(got)
	}
	if got := p.GitIn(repo, "remote", "get-url", ProjectRemote); resolved(got) != resolved(p.Dir) {
		t.Error(got)
	}
}

func TestAnOriginWithAPasswordIsNotCopied(t *testing.T) {
	t.Parallel()
	p := testkit.New(t)
	p.Git("remote", "add", "origin", "https://someone:s3cret@example.invalid/team/app.git")
	setting(t, p, "clone")
	open(t, p, "LOCAL-001")
	repo := repoOf(p, "LOCAL-001")
	if config, _ := os.ReadFile(filepath.Join(repo, ".git", "config")); strings.Contains(string(config), "s3cret") {
		t.Error("the password was copied")
	}
	if got := p.GitIn(repo, "remote"); got != ProjectRemote {
		t.Error(got)
	}
}

func TestWorktreeForcedKeepsTheErrorAndNamesTheSetting(t *testing.T) {
	t.Parallel()
	p := testkit.New(t)
	setting(t, p, "worktree")
	protect(t, p)
	_, err := CreateCheckout(ctx, p.Dir, repoOf(p, "LOCAL-001"), "feature/LOCAL-001", "", now)
	e := asError(t, err)
	if !strings.Contains(e.Message, "git worktree add said:") || !strings.HasSuffix(e.Message, CloneHint) {
		t.Error(e.Message)
	}
	if p.Exists(".factory/worktrees/LOCAL-001") || Remembered(p.Dir) != nil {
		t.Error("nothing is made or remembered")
	}
}

func TestCloneForcedMakesACloneWhereAWorktreeWouldWork(t *testing.T) {
	t.Parallel()
	p := testkit.New(t)
	setting(t, p, "clone")
	if made := open(t, p, "LOCAL-001"); made.Checkout != Clone || made.Notice != "" {
		t.Errorf("%+v", made)
	}
	if Remembered(p.Dir) != nil {
		t.Error("chosen, not learned")
	}
	if !IsClone(repoOf(p, "LOCAL-001")) {
		t.Error("not a clone")
	}
}

func TestAnUnknownSettingIsAuto(t *testing.T) {
	t.Parallel()
	p := testkit.New(t)
	setting(t, p, "both")
	if IsolationSetting(p.Dir) != Auto {
		t.Error(IsolationSetting(p.Dir))
	}
	if open(t, p, "LOCAL-001").Checkout != Worktree {
		t.Error("auto makes a worktree where Git can")
	}
}

func TestTheListingFindsBothKindsAndRemovingLeavesNothing(t *testing.T) {
	t.Parallel()
	p := testkit.New(t)
	if open(t, p, "LOCAL-001").Checkout != Worktree {
		t.Fatal("a worktree first")
	}
	protect(t, p)
	if open(t, p, "LOCAL-002").Checkout != Clone {
		t.Fatal("then a clone")
	}
	listed := map[string]string{}
	for _, c := range List(ctx, p.Dir) {
		name := "main"
		if c.Checkout != Main {
			name = filepath.Base(filepath.Dir(c.Path))
		}
		listed[name] = c.Checkout + " " + c.Branch
	}
	want := map[string]string{"main": "main main", "LOCAL-001": "worktree feature/LOCAL-001", "LOCAL-002": "clone feature/LOCAL-002"}
	if len(listed) != 3 || listed["main"] != want["main"] || listed["LOCAL-001"] != want["LOCAL-001"] || listed["LOCAL-002"] != want["LOCAL-002"] {
		t.Errorf("listed %v", listed)
	}
	if err := Remove(ctx, p.Dir, repoOf(p, "LOCAL-002")); err != nil || p.Exists(".factory/worktrees/LOCAL-002/repo") {
		t.Errorf("the clone is removed: %v", err)
	}
	unprotect(p)
	if err := Remove(ctx, p.Dir, repoOf(p, "LOCAL-001")); err != nil || len(adminFolders(p)) != 0 {
		t.Errorf("the worktree is removed: %v %v", err, adminFolders(p))
	}
}

func TestATicketOpenedBeforeHasNoCheckoutFieldAndIsAWorktree(t *testing.T) {
	t.Parallel()
	p := testkit.New(t)
	open(t, p, "LOCAL-001")
	if CheckoutOf("worktree", "") != Worktree || CheckoutOf("none", "") != "" || CheckoutOf("worktree", "clone") != Clone {
		t.Error("CheckoutOf")
	}
	if err := Settle(ctx, p.Dir, Ticket{ID: "LOCAL-001", Branch: "feature/LOCAL-001", Checkout: Worktree}, true, true, now); err != nil {
		t.Error("nothing to do for a worktree:", err)
	}
}

func TestSyncMovesTheBranchOutAndMainIn(t *testing.T) {
	t.Parallel()
	p := testkit.New(t)
	protect(t, p)
	open(t, p, "LOCAL-001")
	repo := repoOf(p, "LOCAL-001")
	put(t, repo, map[string]string{"app.py": "x = 1\n"})
	p.GitIn(repo, "add", "-A")
	p.GitIn(repo, "commit", "-q", "-m", "work")
	p.GitIn(repo, "update-ref", "refs/mach/cell-files/LOCAL-001/1", "HEAD")
	put(t, p.Dir, map[string]string{"main.txt": "moved\n"})
	p.Commit("main moved")
	if err := Settle(ctx, p.Dir, Ticket{ID: "LOCAL-001", Branch: "feature/LOCAL-001", Checkout: Clone}, true, true, now); err != nil {
		t.Fatal(err)
	}
	head := p.GitIn(repo, "rev-parse", "HEAD")
	if p.Git("rev-parse", "feature/LOCAL-001") != head || p.Git("rev-parse", "refs/mach/cell-files/LOCAL-001/1") != head {
		t.Error("the project takes the branch and the ticket's refs")
	}
	if p.GitIn(repo, "rev-parse", "main") != p.Git("rev-parse", "main") {
		t.Error("the clone takes main")
	}
	if p.GitIn(repo, "symbolic-ref", "--short", "HEAD") != "feature/LOCAL-001" {
		t.Error("the clone's own branch is never moved")
	}
}

func TestAFailedSyncIsSaidPlainly(t *testing.T) {
	t.Parallel()
	p := testkit.New(t)
	protect(t, p)
	open(t, p, "LOCAL-001")
	moved := filepath.Join(filepath.Dir(p.Dir), "elsewhere")
	if err := os.Rename(p.Path(".git"), moved); err != nil {
		t.Fatal(err)
	}
	err := SyncIn(ctx, p.Dir, repoOf(p, "LOCAL-001"), nil)
	if err := os.Rename(moved, p.Path(".git")); err != nil {
		t.Fatal(err)
	}
	if e := asError(t, err); !strings.Contains(e.Message, "MACH could not bring the project's main branch and MACH's refs into the ticket's clone: Git said:") {
		t.Error(e.Message)
	}
	// Around a station step the same failure is a refusal under its code.
	if err := os.Rename(p.Path(".git"), moved); err != nil {
		t.Fatal(err)
	}
	defer os.Rename(moved, p.Path(".git"))
	ran := false
	err = Around(ctx, p.Dir, Ticket{ID: "LOCAL-001", Branch: "feature/LOCAL-001", Checkout: Clone}, false, now, nil, func() error { ran = true; return nil })
	if !refusal.Is(err, SyncFailed) || ran {
		t.Errorf("the step is stopped under %s: %v, ran %v", SyncFailed, err, ran)
	}
}

// tests/test_workspace_clone.py::CloneWithoutHooksTest

func TestMACHsCloneHasNoHooksFolder(t *testing.T) {
	notRoot(t)
	p := testkit.New(t)
	template := filepath.Join(filepath.Dir(p.Dir), "template", "hooks")
	put(t, template, map[string]string{"commit-msg.sample": "#!/bin/sh\n"})
	_ = os.Chmod(filepath.Join(template, "commit-msg.sample"), 0)
	t.Setenv("GIT_TEMPLATE_DIR", filepath.Dir(template))
	plain := run(p.Dir, "clone", "-q", p.Dir, filepath.Join(filepath.Dir(p.Dir), "plain"))
	if plain.OK() || !strings.Contains(plain.Stderr, "commit-msg.sample") {
		t.Fatalf("the simulation refuses what the sandbox refuses: %+v", plain)
	}
	repo := repoOf(p, "LOCAL-001")
	if err := CreateClone(ctx, p.Dir, repo, "mach/LOCAL-001", ""); err != nil {
		t.Fatal(err)
	}
	if !IsClone(repo) || present(filepath.Join(repo, ".git", "hooks")) {
		t.Error("a clone with no hooks folder")
	}
	put(t, repo, map[string]string{"a.txt": "a\n"})
	p.GitIn(repo, "add", "-A")
	p.GitIn(repo, "commit", "-q", "-m", "a")
	if err := SyncOut(ctx, p.Dir, repo, "mach/LOCAL-001"); err != nil {
		t.Fatal(err)
	}
	if p.Git("rev-parse", "mach/LOCAL-001") != p.GitIn(repo, "rev-parse", "HEAD") {
		t.Error("the project takes the branch")
	}
}

// tests/test_workspace_clone.py::ConfigRefusedTest: a git that refuses clone in Git's own words, and a config.lock in the
// project's .git.

func configRefused(t *testing.T, settingOn bool) *testkit.Project {
	p := testkit.New(t)
	standIn(t, p, `for a in "$@"; do if [ "$a" = clone ]; then
echo "error: could not lock config file x/.git/config: Operation not permitted" >&2; exit 128; fi; done`)
	value := "false"
	if settingOn {
		value = "true"
	}
	p.Git("config", Setting, value)
	put(t, p.Dir, map[string]string{".git/config.lock": ""})
	return p
}

func TestAutoMakesAWorktreeAndARememberedCloneGivesWayToIt(t *testing.T) {
	p := configRefused(t, true)
	repo := repoOf(p, "LOCAL-001")
	if made, err := CreateCheckout(ctx, p.Dir, repo, "mach/LOCAL-001", "", now); err != nil || made.Checkout != Worktree {
		t.Fatalf("%+v %v", made, err)
	}
	if err := Remove(ctx, p.Dir, repo); err != nil {
		t.Fatal(err)
	}
	Remember(p.Dir, "it was refused before", now)
	if made, err := CreateCheckout(ctx, p.Dir, repo, "mach/LOCAL-001", "", now); err != nil || made.Checkout != Worktree {
		t.Fatalf("%+v %v", made, err)
	}
	if Remembered(p.Dir) != nil {
		t.Error("what the machine remembered no longer holds and is cleared")
	}
}

func TestSetToCloneItSaysToUseAWorktree(t *testing.T) {
	p := configRefused(t, true)
	setting(t, p, "clone")
	_, err := CreateCheckout(ctx, p.Dir, repoOf(p, "LOCAL-001"), "mach/LOCAL-001", "", now)
	if e := asError(t, err); !strings.Contains(e.Message, `Set workspace.isolation to "auto" or "worktree"`) {
		t.Error(e.Message)
	}
	if p.Exists(".factory/worktrees/LOCAL-001/repo") {
		t.Error("nothing is left")
	}
}

func TestWithoutTheSettingNeitherWorksAndTheOneCommandIsNamed(t *testing.T) {
	p := configRefused(t, false)
	before := p.Read(".git/config")
	_, err := CreateCheckout(ctx, p.Dir, repoOf(p, "LOCAL-001"), "mach/LOCAL-001", "", now)
	e := asError(t, err)
	if !strings.Contains(e.Message, "git config extensions.worktreeConfig true") || !strings.Contains(e.Message, "outside Claude Code") {
		t.Error(e.Message)
	}
	if p.Read(".git/config") != before {
		t.Error("the repository's settings were changed")
	}
}

// tests/test_workspace_clone.py::MissingCheckoutTest: the record says the ticket has a checkout and its folder is gone.

func lostCheckout(t *testing.T, p *testkit.Project) (Ticket, string) {
	t.Helper()
	made := open(t, p, "LOCAL-001")
	repo := repoOf(p, "LOCAL-001")
	put(t, repo, map[string]string{"app.py": "x = 1\n"})
	p.GitIn(repo, "add", "-A")
	p.GitIn(repo, "commit", "-q", "-m", "T01")
	head := p.GitIn(repo, "rev-parse", "HEAD")
	if err := os.RemoveAll(repo); err != nil {
		t.Fatal(err)
	}
	return Ticket{ID: "LOCAL-001", Branch: "feature/LOCAL-001", Checkout: made.Checkout}, head
}

func TestAStationStepMakesTheCheckoutAgain(t *testing.T) {
	t.Parallel()
	p := testkit.New(t)
	ticket, head := lostCheckout(t, p)
	r, err := Restore(ctx, p.Dir, ticket, now)
	if err != nil || r == nil || r.Checkout != Worktree || !strings.Contains(r.Said, "checkout folder was missing") {
		t.Fatalf("%+v %v", r, err)
	}
	if p.GitIn(repoOf(p, "LOCAL-001"), "rev-parse", "HEAD") != head {
		t.Error("the checkout is back on the branch's last commit")
	}
	if r, err := Restore(ctx, p.Dir, ticket, now); r != nil || err != nil {
		t.Error("nothing to do when the folder is there")
	}
}

func TestUnderTheSandboxItComesBackAsACloneAndTheRecordIsTold(t *testing.T) {
	t.Parallel()
	p := testkit.New(t)
	ticket, head := lostCheckout(t, p)
	protect(t, p) // Git can neither drop its stale record of the old worktree nor make a new one
	var recorded string
	ticket.Recheckout = func(checkout string) error { recorded = checkout; return nil }
	ran := false
	err := Around(ctx, p.Dir, ticket, true, now, nil, func() error { ran = true; return nil })
	if err != nil || !ran {
		t.Fatal(err)
	}
	repo := repoOf(p, "LOCAL-001")
	if recorded != Clone || !IsClone(repo) || p.GitIn(repo, "rev-parse", "HEAD") != head {
		t.Errorf("recorded %q", recorded)
	}
}

func TestWithoutTheBranchNothingIsMade(t *testing.T) {
	t.Parallel()
	p := testkit.New(t)
	ticket, _ := lostCheckout(t, p)
	p.Git("worktree", "prune")
	p.Git("branch", "-D", ticket.Branch)
	if r, err := Restore(ctx, p.Dir, ticket, now); r != nil || err != nil {
		t.Errorf("%+v %v", r, err)
	}
}

// Git names a worktree's own record (.git/worktrees/<name>) after the folder's last name, and every ticket's checkout is
// <ticket>/repo, so the name "repo" went from one ticket to the next. Each record is named after its ticket instead.

// recordOf is the name of the record Git keeps for the worktree at repo.
func recordOf(t *testing.T, p *testkit.Project, repo string) string {
	t.Helper()
	return filepath.Base(p.GitIn(repo, "rev-parse", "--absolute-git-dir"))
}

func records(t *testing.T, p *testkit.Project) []string {
	t.Helper()
	entries, _ := os.ReadDir(gitx.At(p.Dir).WorktreesDir(ctx))
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func TestEachTicketsWorktreeRecordIsNamedAfterItsTicket(t *testing.T) {
	t.Parallel()
	p := testkit.New(t)
	first, second := repoOf(p, "LOCAL-001"), repoOf(p, "LOCAL-002")
	if err := Create(ctx, p.Dir, first, "feature/LOCAL-001", ""); err != nil {
		t.Fatal(err)
	}
	firstRecord := recordOf(t, p, first)
	if err := Remove(ctx, p.Dir, first); err != nil {
		t.Fatal(err)
	}
	if got := records(t, p); len(got) != 0 {
		t.Errorf("the first ticket's record is gone with its worktree: %v", got)
	}
	if err := Create(ctx, p.Dir, second, "feature/LOCAL-002", ""); err != nil {
		t.Fatal(err)
	}
	secondRecord := recordOf(t, p, second)
	if firstRecord != "LOCAL-001-repo" || secondRecord != "LOCAL-002-repo" || firstRecord == secondRecord {
		t.Errorf("records %q and %q, want each named after its ticket", firstRecord, secondRecord)
	}
	// The checkout is where it always was, the sparse way, and nothing else was left in the ticket's folder.
	if !registered(ctx, p.Dir, second) || !IsSparse(ctx, second) || p.GitIn(second, "symbolic-ref", "--short", "HEAD") != "feature/LOCAL-002" {
		t.Errorf("the checkout is at %s on its branch: %s", second, p.Git("worktree", "list", "--porcelain"))
	}
	if entries, _ := os.ReadDir(filepath.Dir(second)); len(entries) != 1 || entries[0].Name() != "repo" {
		t.Errorf("only repo is in the ticket's folder: %v", entries)
	}
	clean(t, second)
	if err := Remove(ctx, p.Dir, second); err != nil || present(second) || len(records(t, p)) != 0 {
		t.Errorf("removed by its path: %v %v", err, records(t, p))
	}
}

func TestRecordNames(t *testing.T) {
	t.Parallel()
	tickets := filepath.Join("p", ".factory", "worktrees")
	for path, want := range map[string]string{
		filepath.Join(tickets, "LOCAL-001", "repo"):                  "LOCAL-001-repo",
		filepath.Join(tickets, "14", "repo"):                         "14-repo",
		filepath.Join(tickets, "v1.2_a.lock", "repo"):                "v1.2_a.lock-repo",
		filepath.Join(tickets, "LOCAL-001", "lanes", "L1", "repo"):   "LOCAL-001-lane-L1",
		filepath.Join(tickets, "LOCAL-001", "lanes", "join", "repo"): "LOCAL-001-lane-join",
		filepath.Join(tickets, "lanes", "repo"):                      "lanes-repo",
		filepath.Join(tickets, ".doctor-12-abcdef"):                  ".doctor-12-abcdef-made", // made and moved as a ticket's is
		filepath.Join("p", "elsewhere"):                              "elsewhere-made",
	} {
		if got := recordName(path); got != want {
			t.Errorf("%s: %q, want %q", path, got, want)
		}
	}
}

func TestATicketsLanesAndAnOddIDHaveTheirOwnRecords(t *testing.T) {
	t.Parallel()
	p := testkit.New(t)
	for _, ticket := range []string{"LOCAL-001", "v1.2_a.lock", "a"} {
		repo := repoOf(p, ticket)
		lane := store.In(p.Dir).Ticket(ticket, "lanes", "L1", "repo")
		// Git takes no branch whose name ends in ".lock", so the branch is not named after such a ticket here.
		branch := "feature/" + strings.ReplaceAll(ticket, ".", "_")
		laneBranch := "mach-lane/" + strings.ReplaceAll(ticket, ".", "_") + "/L1"
		if err := Create(ctx, p.Dir, repo, branch, ""); err != nil {
			t.Fatal(err)
		}
		if err := Create(ctx, p.Dir, lane, laneBranch, branch); err != nil {
			t.Fatal(err)
		}
		if got := recordOf(t, p, repo); got != ticket+"-repo" {
			t.Errorf("%s: record %q", ticket, got)
		}
		if got := recordOf(t, p, lane); got != ticket+"-lane-L1" {
			t.Errorf("%s lane: record %q", ticket, got)
		}
		if !IsSparse(ctx, lane) || p.GitIn(lane, "symbolic-ref", "--short", "HEAD") != laneBranch {
			t.Errorf("%s: the lane is on its branch, the sparse way", ticket)
		}
	}
}

func TestAWorktreeThatCannotBeMovedIntoPlaceIsUndone(t *testing.T) {
	p := testkit.New(t)
	standIn(t, p, `if [ "$1" = worktree ] && [ "$2" = move ]; then echo "fatal: simulated refusal" >&2; exit 128; fi`)
	err := Create(ctx, p.Dir, repoOf(p, "LOCAL-001"), "feature/LOCAL-001", "")
	if e := asError(t, err); !strings.Contains(e.Message, "git worktree move said: fatal: simulated refusal.") || e.Step != "move" || RefusedBySandbox(err) ||
		!strings.Contains(e.Message, "Nothing was left behind.") {
		t.Error(e.Message)
	}
	if got := leftovers(p, "LOCAL-001"); got != [3]bool{} {
		t.Errorf("leftovers: %v", got)
	}
	if p.Exists(".factory/worktrees/LOCAL-001/LOCAL-001-repo") || len(records(t, p)) != 0 {
		t.Errorf("the folder it was made in and its record are gone: %v", records(t, p))
	}
}

func TestAMoveASandboxRefusesCountsAsRefusedAndAnyOtherDoesNot(t *testing.T) {
	t.Parallel()
	if !RefusedBySandbox(&Error{Step: "move", Said: "fatal: failed to move: Operation not permitted"}) {
		t.Error("a move Git was not permitted is a sandbox's refusal")
	}
	if RefusedBySandbox(&Error{Step: "move", Said: "fatal: 'repo' is a missing but already registered worktree"}) {
		t.Error("a move Git gives its own reason for is not a sandbox's refusal")
	}
}

func TestAWorktreeIsNotLeftLockedOnceItIsInPlace(t *testing.T) {
	p := testkit.New(t)
	if err := Create(ctx, p.Dir, repoOf(p, "LOCAL-001"), "feature/LOCAL-001", ""); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(p.Git("worktree", "list", "--porcelain"), "locked") {
		t.Error("the worktree is still locked")
	}
}

func TestAFolderLeftFromAnAttemptThatWasCutShortDoesNotStopTheNext(t *testing.T) {
	t.Parallel()
	p := testkit.New(t)
	repo := repoOf(p, "LOCAL-001")
	p.Git("worktree", "add", "-q", "--detach", filepath.Join(filepath.Dir(repo), "LOCAL-001-repo"))
	if err := Create(ctx, p.Dir, repo, "feature/LOCAL-001", ""); err != nil {
		t.Fatal(err)
	}
	if got := recordOf(t, p, repo); got != "LOCAL-001-repo" || len(records(t, p)) != 1 {
		t.Errorf("record %q of %v", got, records(t, p))
	}
}

func TestAWorktreeAnEarlierMACHMadeIsListedAndRemovedAsBefore(t *testing.T) {
	t.Parallel()
	p := testkit.New(t)
	repo := repoOf(p, "LOCAL-001")
	p.Git("worktree", "add", "-q", "-b", "feature/LOCAL-001", repo)
	if got := recordOf(t, p, repo); got != "repo" {
		t.Fatalf("an earlier MACH's record is named repo: %q", got)
	}
	if err := Create(ctx, p.Dir, repoOf(p, "LOCAL-002"), "feature/LOCAL-002", ""); err != nil {
		t.Fatal(err)
	}
	if !registered(ctx, p.Dir, repo) || recordOf(t, p, repo) != "repo" {
		t.Error("the earlier worktree is untouched")
	}
	if err := Remove(ctx, p.Dir, repo); err != nil || present(repo) {
		t.Errorf("removed as before: %v", err)
	}
	if got := records(t, p); len(got) != 1 || got[0] != "LOCAL-002-repo" {
		t.Errorf("records %v", got)
	}
}
