package doctor

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"mach/internal/cli"
	"mach/internal/config"
	"mach/internal/testkit"
)

const secret = "gho_FAKEtoken1234567890"

// world is a project with its own PATH: Git, bash and whatever stand-ins a test writes, and nothing of this machine's,
// so no real claude or gh is ever found. Tests that use only it may run in parallel.
type world struct {
	t     *testing.T
	p     *testkit.Project
	bin   string
	needs Needs
}

func newWorld(t *testing.T) *world {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the stand-ins are shell scripts")
	}
	p := testkit.New(t)
	w := &world{t: t, p: p, bin: t.TempDir()}
	for _, name := range []string{"git", "bash"} {
		path, err := exec.LookPath(name)
		if err != nil {
			t.Skipf("%s is needed", name)
		}
		if err := os.Symlink(path, filepath.Join(w.bin, name)); err != nil {
			t.Fatal(err)
		}
	}
	home := t.TempDir()
	for name, value := range map[string]string{"PATH": w.bin, "HOME": home, "ISSUE_PROVIDER": "", "CLAUDECODE": "", "CLAUDE_PID": "",
		ExecutionEnv: "", "MACH_MODEL_CHECK": "", "MACH_FACTORY_NO_START": ""} {
		p.Env[name] = value
	}
	w.needs = Needs{
		Version:     "0.50.0",
		Sideload:    func(func(string) string) (string, []string) { return "", nil },
		CannotStart: func(string, func(string) string) *CannotStart { return nil },
		Session:     func(func(string) string) SessionFound { return SessionFound{By: "environment"} },
		Models: func(context.Context, string, *config.Config, string, bool) (ModelsFound, error) {
			return ModelsFound{At: "2026-12-04T09:00:00Z", Answered: []string{"fable", "opus", "sonnet", "haiku"}}, nil
		},
	}
	p.Root = &cli.Command{Name: "mach", Sub: Commands(w.needs)}
	return w
}

// fake writes a stand-in program on the world's PATH.
func (w *world) fake(name, body string) {
	w.t.Helper()
	if err := os.WriteFile(filepath.Join(w.bin, name), []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) config(v any) { w.t.Helper(); w.p.Record(".factory/config.json", v) }

// healthy is a project with everything in place: settings, the install record and MACH's program of one version,
// the standard folders, the rules, a Gold audit, both apps, a remote, and claude.
func (w *world) healthy(cfg map[string]any) {
	w.t.Helper()
	p := w.p
	given := cfg
	cfg = map[string]any{} // the caller's map may be shared by tests running at once
	for k, v := range given {
		cfg[k] = v
	}
	if _, ok := cfg["tickets"]; !ok {
		cfg["tickets"] = map[string]any{"provider": "local"}
	}
	cfg["adr"] = map[string]any{"required_topics": []string{}}
	build := map[string]any{}
	if given, ok := cfg["build"].(map[string]any); ok {
		for k, v := range given {
			build[k] = v
		}
	}
	cfg["build"] = build
	if _, ok := build["commands"]; !ok {
		build["commands"] = map[string]any{"test": "make test"}
	}
	w.config(cfg)
	p.Write(".git/info/exclude", "/.factory/\n") // the installer keeps MACH out of Git here
	p.Record(ManifestPath, map[string]any{"version": "0.50.0", "files": map[string]string{}})
	for _, d := range DataDirs {
		if err := os.MkdirAll(p.Path(d), 0o755); err != nil {
			w.t.Fatal(err)
		}
	}
	for _, name := range RuleFiles {
		p.Write(name, "# rules\n")
	}
	p.Record(".factory/audit-report.json", map[string]any{"readiness_tier": "Gold", "readiness_score": 95})
	w.program(machPath, `echo '{"version": "0.50.0"}'`)
	for _, h := range hosts {
		w.program(h.dest, "exit 0")
	}
	p.Commit("rules")
	p.Git("remote", "add", "origin", "https://example.invalid/repo.git")
	w.fake("claude", `echo "9.9.9 (Claude Code)"`)
	w.fake("make", "exit 0")
	w.p.Env["CLAUDECODE"] = "1"
}

func (w *world) program(dest, body string) {
	w.t.Helper()
	path := w.p.Path(dest)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		w.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		w.t.Fatal(err)
	}
}

// doctor runs `mach doctor` and returns its report, with every row by its ID.
func (w *world) doctor(args ...string) (*Report, map[string]Row, *testkit.Ran) {
	w.t.Helper()
	ran := w.p.Mach(append([]string{"doctor"}, args...)...).OK()
	var r Report
	ran.Into(&r)
	rows := map[string]Row{}
	for _, c := range r.Checks {
		rows[c.ID] = c
	}
	return &r, rows, ran
}

// words runs `mach doctor` for a person.
func (w *world) words(args ...string) string {
	w.t.Helper()
	var stdout, stderr strings.Builder
	env := func(name string) string {
		if v, ok := w.p.Env[name]; ok {
			return v
		}
		return os.Getenv(name)
	}
	code := cli.Run(context.Background(), w.p.Root, append([]string{"doctor"}, args...),
		cli.IO{Stdout: &stdout, Stderr: &stderr, Stdin: strings.NewReader(""), Env: env, Environ: w.p.Environ(), Now: w.p.Now, Dir: w.p.Dir})
	if code != 0 {
		w.t.Fatalf("doctor ended with %d: %s", code, stderr.String())
	}
	return stdout.String()
}

// session is the doctor's session for calling one check directly.
func (w *world) session(opts Options) *session {
	s := &session{project: w.p.Dir, env: func(n string) string { return w.p.Env[n] }, environ: w.p.Environ(), now: w.p.Now, needs: w.needs, opts: opts}
	s.factory = isDir(s.layout().Factory())
	s.readConfig()
	s.readManifest()
	s.ghProgram = s.which("gh")
	return s
}

func (w *world) tree() []string {
	w.t.Helper()
	var all []string
	filepath.Walk(w.p.Dir, func(path string, info os.FileInfo, err error) error {
		rel, _ := filepath.Rel(w.p.Dir, path)
		if rel == ".git" {
			return filepath.SkipDir
		}
		all = append(all, rel)
		return nil
	})
	return all
}

func TestAHealthyProjectPasses(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.healthy(nil)
	r, rows, _ := w.doctor()
	for _, c := range r.Checks {
		if c.Status != OK {
			t.Errorf("%s is %s: %s (%s)", c.ID, c.Status, c.Detail, c.Fix)
		}
	}
	if len(r.Created) != 0 || r.Summary[OK] != len(r.Checks) {
		t.Errorf("created %v, summary %v", r.Created, r.Summary)
	}
	for _, id := range []string{"git", "workspace", "workspace.count", "mach", "shell", "claude", "session", "managed_settings", "tracker",
		"install.config", "install.manifest", "install.files", "install.git", "install.folders", "adr.baseline", "audit", "commands.test",
		"hosts.mach-studio", "hosts.mach-observer", "remote", "models", "faults"} {
		if _, ok := rows[id]; !ok {
			t.Errorf("no %s row", id)
		}
	}
	for _, gone := range []string{"python", "native", "native.factory", "native.build"} {
		if _, ok := rows[gone]; ok {
			t.Errorf("0.50.0 has no %s row", gone)
		}
	}
	text := w.words()
	if !strings.Contains(text, "/mach factory status") || !strings.Contains(text, "0 failed") {
		t.Errorf("the words lack the supervisor's line or the summary:\n%s", text)
	}
}

func TestMACHsFilesFromDifferentVersionsWarn(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.healthy(nil)
	sum := func(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }
	w.p.Write(".claude/skills/mach-ticket/SKILL.md", "NEW\n")
	w.p.Write(".claude/agents/mach-builder.md", "x")
	w.p.Record(ManifestPath, map[string]any{"version": "0.50.0", "files": map[string]string{
		".claude/skills/mach-ticket/SKILL.md": sum("NEW\n"), ".claude/agents/mach-builder.md": sum("x"), "Makefile": sum("not MACH's own")}})
	_, rows, _ := w.doctor()
	if c := rows["install.files"]; c.Status != OK || !strings.Contains(c.Detail, "All 2 of MACH's installed files match the record for MACH 0.50.0.") {
		t.Errorf("%+v", c)
	}
	w.p.Write(".claude/skills/mach-ticket/SKILL.md", "OLD\n")
	os.Remove(w.p.Path(".claude/agents/mach-builder.md"))
	_, rows, _ = w.doctor()
	c := rows["install.files"]
	if c.Status != Warn || !strings.Contains(c.Detail, "do not all match the record for MACH 0.50.0 (1 changed, 1 missing;") || !strings.Contains(c.Fix, "install") {
		t.Errorf("%+v", c)
	}
}

func TestSaysWhenMACHsFilesAreInGitOrNothingKeepsThemOut(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.healthy(nil)
	if _, rows, _ := w.doctor("--quick"); rows["install.git"].Status != OK {
		t.Errorf("%+v", rows["install.git"])
	}
	w.p.Write(".git/info/exclude", "")
	_, rows, _ := w.doctor("--quick")
	if c := rows["install.git"]; c.Status != Warn || c.Detail != "Nothing keeps MACH's files out of Git in this clone." {
		t.Errorf("%+v", c)
	}
	w.p.Git("add", "-f", ".factory/bin")
	_, rows, _ = w.doctor("--quick")
	if c := rows["install.git"]; c.Status != Warn || !strings.Contains(c.Detail, "of MACH's files are tracked by Git on this branch") ||
		!strings.Contains(c.Fix, "leaves the removal for you to commit") {
		t.Errorf("%+v", c)
	}
}

func TestAMissingFactoryIsAFailureNotACrash(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	dir := t.TempDir() // not a repository and no .factory
	ran := w.p.MachIn(dir, "doctor", "--fix").OK()
	var r Report
	ran.Into(&r)
	rows := map[string]Row{}
	for _, c := range r.Checks {
		rows[c.ID] = c
	}
	if c := rows["install"]; c.Status != Fail || !strings.Contains(c.Detail, "not installed") || c.Fix == "" {
		t.Errorf("%+v", c)
	}
	if rows["git"].Status != Fail || rows["tracker"].Status != NotChecked || !r.Failed() {
		t.Errorf("git %+v tracker %+v", rows["git"], rows["tracker"])
	}
	if _, err := os.Stat(filepath.Join(dir, ".factory")); err == nil {
		t.Error("--fix made .factory")
	}
}

func TestNoCommitIsAWarning(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.healthy(nil)
	os.RemoveAll(w.p.Path(".git"))
	w.p.Git("init", "--quiet")
	_, rows, _ := w.doctor("--quick")
	if rows["git"].Status != Warn || rows["remote"].Status != Warn {
		t.Errorf("git %+v remote %+v", rows["git"], rows["remote"])
	}
}

func TestAMissingFolderIsReportedAndCreatedOnlyWithFix(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.healthy(nil)
	os.Remove(w.p.Path(".factory/inbox"))
	r, rows, _ := w.doctor("--quick")
	if c := rows["install.folders"]; c.Status != Warn || !strings.Contains(c.Detail, ".factory/inbox") || !strings.Contains(c.Fix, "--fix") {
		t.Errorf("%+v", c)
	}
	if w.p.Exists(".factory/inbox") || len(r.Created) != 0 {
		t.Error("made without --fix")
	}
	before := w.tree()
	r, rows, _ = w.doctor("--fix", "--quick")
	if len(r.Created) != 1 || r.Created[0] != ".factory/inbox" || rows["install.folders"].Status != OK {
		t.Errorf("created %v, %+v", r.Created, rows["install.folders"])
	}
	after := w.tree()
	if len(after) != len(before)+1 || !w.p.Exists(".factory/inbox") {
		t.Errorf("more than the folder changed: %d before, %d after", len(before), len(after))
	}
	if w.p.Exists(".factory/local") {
		t.Error(".factory/local was made")
	}
}

func TestFixCreatesOnlyTheStandardFolders(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.p.Write("keep.txt", "x")
	r, rows, _ := w.doctor("--fix", "--quick")
	if len(r.Created) != len(DataDirs) {
		t.Errorf("created %v", r.Created)
	}
	for _, d := range DataDirs {
		if !w.p.Exists(d) {
			t.Errorf("%s was not made", d)
		}
	}
	if w.p.Exists(".factory/local") || w.p.Exists(".factory/config.json") {
		t.Error("--fix wrote more than the folders")
	}
	if rows["install.config"].Status != Fail || rows["install.manifest"].Status != Warn {
		t.Errorf("config %+v manifest %+v", rows["install.config"], rows["install.manifest"])
	}
}

func TestAMalformedSettingsFileFails(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.healthy(nil)
	for _, text := range []string{"{not json", "[1, 2]"} {
		w.p.Write(".factory/config.json", text)
		r, rows, _ := w.doctor("--quick")
		if rows["install.config"].Status != Fail || !r.Failed() || rows["install.config"].Fix == "" {
			t.Errorf("%s: %+v", text, rows["install.config"])
		}
	}
}

func TestTheGitHubTracker(t *testing.T) {
	github := map[string]any{"tickets": map[string]any{"provider": "github"}}
	t.Run("signed out fails without relaying gh's output", func(t *testing.T) {
		t.Parallel()
		w := newWorld(t)
		w.healthy(github)
		w.fake("gh", `echo "Logged in with token `+secret+`"; echo "token `+secret+` is invalid" >&2; exit 1`)
		r, rows, ran := w.doctor()
		want := "GitHub tracker (from tickets.provider in .factory/config.json); the GitHub CLI is not signed in. " +
			"Until it is, MACH's own tickets are kept on this computer, in .factory/tickets/."
		if rows["tracker"].Status != Fail || rows["tracker"].Detail != want || !r.Failed() {
			t.Errorf("%+v", rows["tracker"])
		}
		if strings.Contains(ran.Stdout, secret) || strings.Contains(w.words(), "gho_") {
			t.Error("gh's output was relayed")
		}
	})
	t.Run("without gh says where MACH's own tickets go", func(t *testing.T) {
		t.Parallel()
		w := newWorld(t)
		w.healthy(github)
		_, rows, _ := w.doctor()
		want := "The github tracker (from tickets.provider in .factory/config.json) needs 'gh', which is not on PATH. " +
			"Until it is, MACH's own tickets are kept on this computer, in .factory/tickets/."
		if rows["tracker"].Status != Fail || rows["tracker"].Detail != want {
			t.Errorf("%+v", rows["tracker"])
		}
	})
	t.Run("signed in is ok", func(t *testing.T) {
		t.Parallel()
		w := newWorld(t)
		w.healthy(github)
		w.fake("gh", `echo "`+secret+`"; exit 0`)
		_, rows, ran := w.doctor()
		if rows["tracker"].Status != OK || strings.Contains(ran.Stdout, secret) {
			t.Errorf("%+v", rows["tracker"])
		}
	})
	t.Run("unreachable is not checked", func(t *testing.T) {
		t.Parallel()
		w := newWorld(t)
		w.healthy(github)
		w.fake("gh", `echo "error connecting to api.github.com" >&2; exit 1`)
		if _, rows, _ := w.doctor(); rows["tracker"].Status != NotChecked {
			t.Errorf("%+v", rows["tracker"])
		}
	})
	t.Run("a quick look asks gh nothing", func(t *testing.T) {
		t.Parallel()
		w := newWorld(t)
		w.healthy(github)
		log := filepath.Join(t.TempDir(), "gh.log")
		w.fake("gh", `echo "$@" >> "`+log+`"; exit 0`)
		if _, rows, _ := w.doctor("--quick"); rows["tracker"].Status != NotChecked {
			t.Errorf("%+v", rows["tracker"])
		}
		if _, err := os.Stat(log); err == nil {
			t.Error("gh was asked in a quick look")
		}
	})
}

func TestAGHThatDoesNotAnswerIsNotChecked(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.healthy(map[string]any{"tickets": map[string]any{"provider": "github"}})
	w.fake("gh", "exec /bin/sleep 5")
	s := w.session(Options{})
	got := s.ask(context.Background(), s.project, 200*time.Millisecond, s.ghProgram, "auth", "status")
	s.ghAuth = &got
	if rows := s.checkTracker(); rows[0].Status != NotChecked || !strings.Contains(rows[0].Detail, "did not answer") {
		t.Errorf("%+v", rows[0])
	}
}

func TestTheProviderFromTheEnvironmentAndOtherTrackers(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.healthy(nil)
	w.p.Env["ISSUE_PROVIDER"] = "jira"
	_, rows, _ := w.doctor("--quick")
	if rows["tracker"].Status != Warn || !strings.Contains(rows["tracker"].Detail, "ISSUE_PROVIDER") {
		t.Errorf("%+v", rows["tracker"])
	}
	w.fake("jira", "exit 0")
	if _, rows, _ = w.doctor("--quick"); rows["tracker"].Status != OK {
		t.Errorf("%+v", rows["tracker"])
	}
	w.p.Env["ISSUE_PROVIDER"] = "nonsense"
	r, rows, _ := w.doctor("--quick")
	if rows["tracker"].Status != Fail || !r.Failed() || !strings.Contains(rows["tracker"].Fix, "local, github") {
		t.Errorf("%+v", rows["tracker"])
	}
}

func TestClaudeAbsentIsAWarning(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.healthy(nil)
	os.Remove(filepath.Join(w.bin, "claude"))
	r, rows, _ := w.doctor("--quick")
	if rows["claude"].Status != Warn || rows["claude"].Fix == "" || r.Failed() {
		t.Errorf("%+v", rows["claude"])
	}
}

func TestMissingRulesAuditHostsAndRecordWarn(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.healthy(nil)
	for _, f := range []string{"AGENTS.md", ".factory/audit-report.json", ".factory/bin/mach-studio", ManifestPath} {
		os.Remove(w.p.Path(f))
	}
	r, rows, _ := w.doctor("--quick")
	for _, id := range []string{"rules.AGENTS.md", "audit", "hosts.mach-studio", "install.manifest"} {
		if rows[id].Status != Warn || rows[id].Fix == "" {
			t.Errorf("%s: %+v", id, rows[id])
		}
	}
	if r.Failed() || w.p.Exists(".factory/audit-report.json") {
		t.Error("a failure, or the audit was run")
	}
}

func TestTheMachineLocalFolderIsNeverShown(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.healthy(nil)
	w.p.Write(".factory/local/runner.json", `{"enabled": true}`)
	_, _, ran := w.doctor("--fix", "--quick")
	for _, out := range []string{ran.Stdout, w.words("--quick")} {
		if strings.Contains(out, "runner") || strings.Contains(out, ".factory/local") {
			t.Errorf("the machine-local folder was shown:\n%s", out)
		}
	}
}

// The one program: present, runs, and the version of the skill files the install record names.
func TestTheOneProgram(t *testing.T) {
	cases := []struct {
		name, program, record string
		missing               bool
		status                string
		detail, fix           string
	}{
		{name: "the same version", program: `echo '{"version":"0.50.0"}'`, record: "0.50.0", status: OK, detail: "the version of the skill files installed here"},
		{name: "not there", missing: true, record: "0.50.0", status: Fail, detail: "is not there", fix: "install.sh"},
		{name: "does not run", program: "exit 3", record: "0.50.0", status: Fail, detail: "exited with status 3", fix: "install.sh"},
		{name: "older skill files", program: `echo '{"version":"0.51.0"}'`, record: "0.50.0", status: Warn, detail: "MACH 0.51.0, but the skill files installed here are MACH 0.50.0", fix: ".factory/bin/mach install"},
		{name: "older program", program: `echo '{"version":"0.49.2"}'`, record: "0.50.0", status: Warn, detail: "MACH 0.49.2", fix: ".factory/bin/mach upgrade"},
		{name: "a local build", program: `echo '{"version":"dev"}'`, record: "0.50.0", status: OK, detail: "a local build of MACH"},
		{name: "words, not JSON", program: `echo "mach 0.50.0"`, record: "0.50.0", status: OK},
		{name: "no version recorded", program: `echo '{"version":"0.50.0"}'`, record: "", status: Warn, fix: ".factory/bin/mach install"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			w.healthy(nil)
			if c.missing {
				os.Remove(w.p.Path(machPath))
			} else {
				w.program(machPath, c.program)
			}
			w.p.Record(ManifestPath, map[string]any{"version": c.record, "files": map[string]string{}})
			_, rows, _ := w.doctor("--quick")
			got := rows["mach"]
			if got.Status != c.status || !strings.Contains(got.Detail, c.detail) || !strings.Contains(got.Fix, c.fix) {
				t.Errorf("%+v", got)
			}
			if got.Status != OK && got.Fix == "" {
				t.Error("no next step")
			}
		})
	}
}

func TestTheRunningProgramIsNotStartedAgain(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.healthy(nil)
	w.program(machPath, "exit 9") // would fail if it were run
	w.needs.Self = w.p.Path(machPath)
	s := w.session(Options{Quick: true})
	if rows := s.checkMach(); rows[0].Status != OK {
		t.Errorf("%+v", rows[0])
	}
}

func TestShellAndTestCommand(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.healthy(nil)
	os.Remove(filepath.Join(w.bin, "bash"))
	os.Remove(filepath.Join(w.bin, "make"))
	_, rows, _ := w.doctor("--quick")
	if rows["shell"].Status != Fail || !strings.Contains(rows["shell"].Fix, "Install bash") {
		t.Errorf("%+v", rows["shell"])
	}
	if c := rows["commands.test"]; c.Status != Warn || !strings.Contains(c.Detail, "make, which is not on PATH") || !strings.Contains(c.Fix, "Install make") {
		t.Errorf("%+v", c)
	}
	w.config(map[string]any{"adr": map[string]any{"required_topics": []string{}}})
	_, rows, _ = w.doctor("--quick")
	if c := rows["commands.test"]; c.Status != Warn || !strings.Contains(c.Fix, "build.commands.test") {
		t.Errorf("%+v", c)
	}
	w.config(map[string]any{"build": map[string]any{"commands": map[string]any{"test": "CI=1 ./run-tests -q"}}})
	w.program("run-tests", "exit 0")
	if _, rows, _ = w.doctor("--quick"); rows["commands.test"].Status != OK {
		t.Errorf("%+v", rows["commands.test"])
	}
}

func TestMergeThroughPullRequestsNeedsGH(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.healthy(map[string]any{"merge": map[string]any{"method": "pr"}})
	r, rows, _ := w.doctor("--quick")
	if rows["gh"].Status != Fail || !strings.Contains(rows["gh"].Fix, "gh auth login") || !r.Failed() {
		t.Errorf("%+v", rows["gh"])
	}
	w.fake("gh", "exit 0")
	if _, rows, _ = w.doctor("--quick"); rows["gh"].Status != OK {
		t.Errorf("%+v", rows["gh"])
	}
}

func TestUnreportedFaultsAreOffered(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.healthy(nil)
	w.p.Record(".factory/local/faults/abcdef123456.json", map[string]any{"schema": 1, "id": "abcdef123456", "fingerprint": strings.Repeat("ab", 32), "count": 2, "exception": "panic",
		"script": "mach", "command": []string{"build"}, "last_seen": "2026-12-03T09:00:00+00:00", "reported": nil,
		"mach": map[string]any{"version": "0.50.0"}})
	r, rows, _ := w.doctor("--quick")
	if rows["faults"].Status != Warn || len(r.Notes) != 1 || !strings.Contains(r.Notes[0], "MACH hit") {
		t.Errorf("%+v notes %v", rows["faults"], r.Notes)
	}
	w.p.Env[ExecutionEnv] = "x"
	if _, rows, _ = w.doctor("--quick"); rows["faults"].ID != "" {
		t.Errorf("offered inside an execution: %+v", rows["faults"])
	}
}

func TestTheHelpListWorksOutsideAProjectAndNarrowsByWord(t *testing.T) {
	t.Parallel()
	all := NewHelp("").Words()
	for _, g := range HelpGroups {
		if !strings.Contains(all, g.Title) {
			t.Errorf("%s is not listed", g.Title)
		}
	}
	if !strings.Contains(all, "Other MACH commands") || !strings.HasSuffix(all, HelpClosing) {
		t.Error("the whole list lacks the other commands or the closing line")
	}
	narrow := NewHelp("adr").Words()
	if !strings.Contains(narrow, "/mach adr baseline") || strings.Contains(narrow, "/mach pull") || strings.Contains(narrow, "Other MACH commands") {
		t.Errorf("a word narrows the list:\n%s", narrow)
	}
	if NewHelp("nothing-like-this").Words() != all {
		t.Error("an unknown word shows all of it")
	}
	for _, g := range HelpGroups {
		for _, c := range g.Commands {
			if strings.Contains(c.Command+c.Does, "abandon") || strings.Contains(c.Does, "—") {
				t.Errorf("%q breaks the wording rules", c.Command)
			}
		}
	}
	w := newWorld(t)
	var data struct {
		Groups []HelpGroup `json:"groups"`
	}
	w.p.MachIn(t.TempDir(), "help").OK().Into(&data)
	if len(data.Groups) != len(HelpGroups) {
		t.Errorf("the list as data has %d groups", len(data.Groups))
	}
}

func TestADoctorNeverWritesTheSettings(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.healthy(map[string]any{"models": map[string]any{"build": "sonnet"}})
	before := w.p.Read(".factory/config.json")
	_, rows, _ := w.doctor("--fix", "--quick")
	if c := rows["models.build"]; c.Status != Warn || !strings.Contains(c.Fix, `"build": "opus"`) {
		t.Errorf("%+v", c)
	}
	if w.p.Read(".factory/config.json") != before {
		t.Error("the settings were written")
	}
}

func TestTheJSONAnswerCarriesTheRowsAndASummary(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.healthy(nil)
	_, _, ran := w.doctor("--quick")
	var raw map[string]json.RawMessage
	if err := json.Unmarshal([]byte(ran.Stdout), &raw); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"checks", "summary", "created"} {
		if _, ok := raw[key]; !ok {
			t.Errorf("no %s", key)
		}
	}
	var rows []map[string]any
	json.Unmarshal(raw["checks"], &rows)
	for _, r := range rows {
		for _, field := range []string{"id", "title", "status", "detail", "fix"} {
			if _, ok := r[field]; !ok {
				t.Errorf("a row lacks %s: %v", field, r)
			}
		}
	}
}
