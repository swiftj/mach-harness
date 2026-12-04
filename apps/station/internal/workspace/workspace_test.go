package workspace

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"mach/station/internal/pyjson"
)

func cellRepo(proj, ticket string) string {
	return filepath.Join(proj, ".factory", "worktrees", ticket, "repo")
}

func plain(t *testing.T, proj string) { newProject(t, proj) }

func withSetting(t *testing.T, proj string) {
	newProject(t, proj)
	must(t, proj, "git", "config", Setting, "true")
}

func withBranch(t *testing.T, proj string) {
	newProject(t, proj)
	must(t, proj, "git", "branch", "T-1", "HEAD~1")
}

func detached(t *testing.T, proj string) {
	newProject(t, proj)
	write(t, filepath.Join(proj, "src", "c.txt"), "three\n")
	must(t, proj, "git", "add", "-A")
	must(t, proj, "git", "commit", "-q", "-m", "third")
	must(t, proj, "git", "checkout", "-q", "--detach", "HEAD")
	must(t, proj, "git", "reset", "-q", "--hard", "HEAD~1") // stay detached
	must(t, proj, "git", "branch", "-f", "main", "HEAD")
	write(t, filepath.Join(proj, "src", "d.txt"), "four\n")
	must(t, proj, "git", "add", "-A")
	must(t, proj, "git", "commit", "-q", "-m", "detached only") // a commit on no branch
}

func isolation(value string) func(t *testing.T, proj string) {
	return func(t *testing.T, proj string) {
		newProject(t, proj)
		write(t, filepath.Join(proj, ".factory", "config.json"), `{"workspace": {"isolation": "`+value+`"}}`)
	}
}

// refusing makes Git unable to write its worktrees folder, as a sandbox protecting the repository's Git folders does.
func refusing(value string) func(t *testing.T, proj string) {
	return func(t *testing.T, proj string) {
		isolation(value)(t, proj)
		must(t, proj, "git", "config", Setting, "true")
		_ = os.MkdirAll(filepath.Join(proj, ".git", "worktrees"), 0o755)
		must(t, proj, "chmod", "555", filepath.Join(proj, ".git", "worktrees"))
	}
}

// settingRefused: Git cannot write the repository's settings (its .git folder is read-only).
func settingRefused(t *testing.T, proj string) {
	newProject(t, proj)
	must(t, proj, "chmod", "555", filepath.Join(proj, ".git"))
}

func origin(t *testing.T, proj string) {
	isolation("clone")(t, proj)
	must(t, proj, "git", "remote", "add", "origin", "https://example.com/r.git")
	must(t, proj, "git", "config", "remote.origin.pushurl", "https://bob:secret@example.com/r.git")
	must(t, proj, "git", "config", "user.name", "Local Name")
	must(t, proj, "git", "update-ref", "refs/remotes/origin/main", "HEAD~1")
	must(t, proj, "git", "update-ref", "refs/mach/replan/T-1/a", "HEAD")
}

func TestCreateParity(t *testing.T) {
	cases := []struct {
		name  string
		setup func(t *testing.T, proj string)
		args  [3]string // repo ticket, branch, start
		py    string
	}{
		{"NewBranch", plain, [3]string{"T-1", "T-1", ""}, `None`},
		{"NewBranchUnresolved", plain, [3]string{"T-1", "T-1", ""}, `None`},
		{"NewBranchFromStart", withSetting, [3]string{"T-1", "T-1", "HEAD~1"}, `"HEAD~1"`},
		{"ExistingBranch", withBranch, [3]string{"T-1", "T-1", "HEAD"}, `"HEAD"`},
		{"Detached", plain, [3]string{"T-1", "", "HEAD~1"}, `"HEAD~1"`},
		{"CheckedOutBranch", plain, [3]string{"T-1", "main", ""}, `None`},
		{"BadStart", plain, [3]string{"T-1", "T-1", "-x"}, `"-x"`},
		{"NotACommit", plain, [3]string{"T-1", "T-1", "nope"}, `"nope"`},
		{"Refused", refusing("auto"), [3]string{"T-1", "T-1", ""}, `None`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			branchPy := "None"
			if c.args[1] != "" {
				branchPy = `"` + c.args[1] + `"`
			}
			parity(t, c.setup, func(proj string) string {
				return goCall(nil, Create(proj, cellRepo(proj, c.args[0]), c.args[1], c.args[2]))
			}, `call(lambda: workspace.create(P, P / ".factory/worktrees/`+c.args[0]+`/repo", `+branchPy+`, `+c.py+`))`)
		})
	}
}

func TestCreateWhereTheFolderExists(t *testing.T) {
	parity(t, func(t *testing.T, proj string) {
		newProject(t, proj)
		write(t, filepath.Join(cellRepo(proj, "T-1"), "keep.txt"), "x")
	}, func(proj string) string {
		return goCall(nil, Create(proj, cellRepo(proj, "T-1"), "T-1", ""))
	}, `call(lambda: workspace.create(P, P / ".factory/worktrees/T-1/repo", "T-1"))`)
}

func TestCreateLaneBesideACell(t *testing.T) {
	// A lane's worktree is made from the cell's worktree (any worktree of the repository), on a fork commit.
	parity(t, func(t *testing.T, proj string) {
		newProject(t, proj)
		if err := Create(proj, cellRepo(proj, "T-1"), "T-1", ""); err != nil {
			t.Fatal(err)
		}
	}, func(proj string) string {
		return goCall(nil, Create(cellRepo(proj, "T-1"), filepath.Join(proj, ".factory", "worktrees", "T-1", "lanes", "a"), "mach-lane/T-1/a", "HEAD~1"))
	}, `call(lambda: workspace.create(P / ".factory/worktrees/T-1/repo", P / ".factory/worktrees/T-1/lanes/a", "mach-lane/T-1/a", start="HEAD~1"))`)
}

func TestUndoParity(t *testing.T) {
	parity(t, func(t *testing.T, proj string) {
		newProject(t, proj)
		if err := Create(proj, cellRepo(proj, "T-1"), "T-1", ""); err != nil {
			t.Fatal(err)
		}
		write(t, filepath.Join(cellRepo(proj, "T-1"), "new.txt"), "dirty")
	}, func(proj string) string {
		return goCall(Undo(proj, cellRepo(proj, "T-1"), "T-1", true), nil)
	}, `call(lambda: workspace._undo(P, P / ".factory/worktrees/T-1/repo", "T-1", True))`)
}

func TestCreateCloneParity(t *testing.T) {
	cases := []struct {
		name, branch, start, py string
		setup                   func(t *testing.T, proj string)
	}{
		{"NewBranch", "T-1", "", `"T-1", None`, plain},
		{"ExistingBranch", "T-1", "", `"T-1", None`, withBranch},
		{"DetachedProject", "T-1", "", `"T-1", None`, detached},
		{"DetachedClone", "", "HEAD~1", `None, "HEAD~1"`, plain},
		{"Origin", "T-1", "", `"T-1", None`, origin},
		{"NotACommit", "T-1", "nope", `"T-1", "nope"`, plain},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			parity(t, c.setup, func(proj string) string {
				return goCall(nil, CreateClone(proj, cellRepo(proj, "T-1"), c.branch, c.start))
			}, `call(lambda: workspace.create_clone(P, P / ".factory/worktrees/T-1/repo", `+c.py+`))`)
		})
	}
}

func TestCreateCheckoutParity(t *testing.T) {
	remembered := func(t *testing.T, proj string) {
		newProject(t, proj)
		write(t, filepath.Join(proj, ".factory", "local", "workspace.json"), `{"checkout": "clone", "why": "w", "git_said": "s", "at": "x"}`)
	}
	cases := []struct {
		name  string
		setup func(t *testing.T, proj string)
		start string
	}{
		{"Auto", plain, ""},
		{"Clone", isolation("clone"), ""},
		{"CloneFails", isolation("clone"), "nope"},
		{"Worktree", isolation("worktree"), ""},
		{"Unknown", isolation("sideways"), ""},
		{"Remembered", remembered, ""},
		{"RememberedBothFail", remembered, "nope"},
		{"RefusedAuto", refusing("auto"), ""},
		{"RefusedAutoCloneFails", refusing("auto"), "nope"},
		{"RefusedWorktree", refusing("worktree"), ""},
		{"CloneOfOrigin", origin, ""},
		{"WorktreeConfigSet", withSetting, ""},
		{"SettingRefused", settingRefused, ""},
		{"SettingRefusedCloneFails", settingRefused, "nope"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			startPy := "None"
			if c.start != "" {
				startPy = `"` + c.start + `"`
			}
			parity(t, c.setup, func(proj string) string {
				made, err := CreateCheckout(proj, cellRepo(proj, "T-1"), "T-1", c.start)
				if err != nil {
					return goCall(nil, err)
				}
				return goCall(made, nil)
			}, `call(lambda: workspace.create_checkout(P, P / ".factory/worktrees/T-1/repo", "T-1", `+startPy+`))`)
		})
	}
}

func TestSyncInWithRefsParity(t *testing.T) {
	parity(t, func(t *testing.T, proj string) {
		newProject(t, proj)
		if err := CreateClone(proj, cellRepo(proj, "T-1"), "T-1", ""); err != nil {
			t.Fatal(err)
		}
		must(t, proj, "git", "update-ref", "refs/remotes/up/main", "HEAD~1")
		must(t, proj, "git", "update-ref", "refs/remotes/up/other", "HEAD")
		must(t, proj, "git", "branch", "mach-lane/T-1/a", "HEAD~1")
		must(t, proj, "git", "branch", "feature", "HEAD~1")
		must(t, proj, "git", "update-ref", "refs/mach/cell-files/T-1/x", "HEAD")
	}, func(proj string) string {
		return goCall(nil, SyncIn(proj, cellRepo(proj, "T-1"), "main", []string{"refs/remotes/up/main", "refs/remotes/origin/main", "refs/remotes/up/a..b",
			"refs/remotes/up/x y", "refs/heads/main", "refs/remotes/up/other"}))
	}, `call(lambda: workspace.sync_in(P, P / ".factory/worktrees/T-1/repo", "main", refs=["refs/remotes/up/main", "refs/remotes/origin/main", "refs/remotes/up/a..b", "refs/remotes/up/x y", "refs/heads/main", "refs/remotes/up/other", 7]))`)
}

func TestSyncOutParity(t *testing.T) {
	parity(t, func(t *testing.T, proj string) {
		newProject(t, proj)
		if err := CreateClone(proj, cellRepo(proj, "T-1"), "T-1", ""); err != nil {
			t.Fatal(err)
		}
		repo := cellRepo(proj, "T-1")
		write(t, filepath.Join(repo, "src", "e.txt"), "five\n")
		must(t, repo, "git", "add", "-A")
		must(t, repo, "git", "commit", "-q", "-m", "work")
		must(t, repo, "git", "branch", "mach-lane/T-1/b", "HEAD")
		must(t, repo, "git", "update-ref", "refs/mach/lane-files/T-1/b", "HEAD")
		must(t, proj, "git", "branch", "mach-lane/T-1/gone", "HEAD")
	}, func(proj string) string {
		return goCall(nil, SyncOut(proj, cellRepo(proj, "T-1"), ""))
	}, `call(lambda: workspace.sync_out(P, P / ".factory/worktrees/T-1/repo"))`)
}

// ---- restore, settle and around ----

func ticketCell(isolationValue, checkout string, makeRepo bool) func(t *testing.T, proj string) {
	return func(t *testing.T, proj string) {
		isolation(isolationValue)(t, proj)
		must(t, proj, "git", "branch", "T-1", "HEAD~1")
		write(t, filepath.Join(proj, ".factory", "worktrees", "T-1", "cell.json"),
			`{"ticket_id": "T-1", "stage": "building", "isolation": "worktree", "checkout": "`+checkout+`", "branch": "T-1", "note": "é"}`)
		if makeRepo {
			if checkout == "clone" {
				if err := CreateClone(proj, cellRepo(proj, "T-1"), "T-1", ""); err != nil {
					t.Fatal(err)
				}
			} else if err := Create(proj, cellRepo(proj, "T-1"), "T-1", ""); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestRestoreParity(t *testing.T) {
	cases := []struct {
		name  string
		setup func(t *testing.T, proj string)
	}{
		{"CloneMadeAgainAsWorktree", ticketCell("auto", "clone", false)},
		{"CloneMadeAgainAsClone", ticketCell("clone", "clone", false)},
		{"WorktreeMadeAgain", ticketCell("auto", "worktree", false)},
		{"ThereAlready", ticketCell("auto", "worktree", true)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			parity(t, c.setup, func(proj string) string {
				made, err := Restore(proj, "T-1")
				if err != nil {
					return goCall(nil, err)
				}
				if made == nil {
					return goCall(nil, nil)
				}
				return goCall(made, nil)
			}, `call(lambda: workspace.restore(P, "T-1"))`)
		})
	}
}

func goAround(proj string, ok bool, step func()) string {
	var buf bytes.Buffer
	Stderr = &buf
	got, err := Around(proj, "T-1", func() (int, error) {
		step()
		if !ok {
			return 0, makeX("the step failed", "step-failed")
		}
		return 7, nil
	}, makeX, true)
	if err != nil {
		return goCall(nil, err) + "|" + buf.String()
	}
	return goCall(got, nil) + "|" + buf.String()
}

func pyAround(ok bool, step string) string {
	raise := `return 7`
	if !ok {
		raise = `raise XError("the step failed", code="step-failed")`
	}
	return `
def step():
    ` + step + `
    ` + raise + `
buf = io.StringIO()
with contextlib.redirect_stderr(buf):
    call(lambda: workspace.around(P, "T-1", step, XError))
sys.stdout.write("|" + buf.getvalue())
`
}

func TestAroundParity(t *testing.T) {
	// A clone whose step commits on the ticket's branch: the project takes the commit after the step.
	commit := func(proj string) func() {
		return func() {
			repo := cellRepo(proj, "T-1")
			_ = os.WriteFile(filepath.Join(repo, "src", "f.txt"), []byte("six\n"), 0o644)
			_ = exec.Command("git", "-C", repo, "add", "-A").Run()
			_ = exec.Command("git", "-C", repo, "commit", "-q", "-m", "step").Run()
		}
	}
	// ... and then the project's refs cannot be written, so the sync after the step fails.
	blocked := func(proj string) func() {
		return func() {
			commit(proj)()
			_ = exec.Command("chmod", "555", filepath.Join(proj, ".git", "refs", "heads")).Run()
		}
	}
	const pyCommit = `R = P / ".factory/worktrees/T-1/repo"; (R / "src/f.txt").write_text("six\n"); subprocess.run(["git", "-C", str(R), "add", "-A"]); subprocess.run(["git", "-C", str(R), "commit", "-q", "-m", "step"])`
	const pyBlock = pyCommit + `; subprocess.run(["chmod", "555", str(P / ".git/refs/heads")])`
	cases := []struct {
		name  string
		setup func(t *testing.T, proj string)
		ok    bool
		step  func(proj string) func()
		py    string
	}{
		{"CloneStep", ticketCell("clone", "clone", true), true, commit, pyCommit},
		{"CloneRestored", ticketCell("clone", "clone", false), true, commit, pyCommit},
		{"WorktreeStep", ticketCell("auto", "worktree", true), true, func(string) func() { return func() {} }, `pass`},
		{"StepFails", ticketCell("clone", "clone", true), false, commit, pyCommit},
		{"SyncAfterFails", ticketCell("clone", "clone", true), true, blocked, pyBlock},
		{"SyncAfterFailsAfterAFailedStep", ticketCell("clone", "clone", true), false, blocked, pyBlock},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			parity(t, c.setup, func(proj string) string { return goAround(proj, c.ok, c.step(proj)) }, pyAround(c.ok, c.py))
		})
	}
}

func TestAroundSyncBeforeFails(t *testing.T) {
	parity(t, func(t *testing.T, proj string) {
		ticketCell("clone", "clone", true)(t, proj)
		must(t, proj, "chmod", "555", filepath.Join(proj, ".git", "objects"))
		repo := cellRepo(proj, "T-1")
		write(t, filepath.Join(repo, "src", "g.txt"), "seven\n")
		must(t, repo, "git", "add", "-A")
		must(t, repo, "git", "commit", "-q", "-m", "unsynced")
	}, func(proj string) string { return goAround(proj, true, func() {}) }, pyAround(true, "pass"))
}

func TestNoProjectOrTicket(t *testing.T) {
	got, err := Around("", "T-1", func() (string, error) { return "ran", nil }, makeX, true)
	if got != "ran" || err != nil {
		t.Fatal(got, err)
	}
	if made, err := Restore("/nowhere", ""); made != nil || err != nil {
		t.Fatal(made, err)
	}
}

// ---- pure functions, against Python ----

func TestProtectedParity(t *testing.T) {
	needPython(t)
	names := []string{"", ".claude", ".claude/settings.json", "a/.claude/b", "./.mcp.json", "x/.mcp.json", ".mcp.json/x", "`.claude`",
		" .claude/x ", "\x1c.claude\x1f", "a\\.claude\\b", "./././a", ".claudex/y", "a/b.mcp.json", "///", "./", ".mcp.json ", "`./.mcp.json`"}
	list := pyjson.NewMap()
	var got []any
	for i, name := range names {
		list.Set(string(rune('a'+i)), name)
		got = append(got, Protected(name))
	}
	want := python(t, "", `print(json.dumps([workspace.protected(n) for n in json.loads(`+"'''"+strings.ReplaceAll(pyjson.Dumps(list), `\`, `\\`)+"'''"+`).values()]))`)
	if pyjson.Dumps(got)+"\n" != want {
		t.Fatalf("go %s\npy %s", pyjson.Dumps(got), want)
	}
}

func TestVersionAndHelpersParity(t *testing.T) {
	needPython(t)
	gitEnv(t)
	got := pyjson.Dumps([]any{VersionText(nil), VersionText([]int{2, 36, 0}), VersionProblem(nil), VersionProblem([]int{2, 35, 9}),
		VersionProblem([]int{1, 99, 0}), VersionProblem([]int{2, 36, 0}), VersionProblem([]int{3, 0, 0}), intsAny(GitVersion("")),
		RefusedBySandbox(&WorkspaceError{Step: "add", Said: "fatal: could not create directory"}),
		RefusedBySandbox(&WorkspaceError{Step: "add", Said: "fatal: 'x' is already checked out at 'y'"}),
		RefusedBySandbox(&WorkspaceError{Step: "setting"}), RefusedBySandbox(&WorkspaceError{Step: "sparse", Said: "permission denied"}),
		Notice("why"), SettingHint(t.TempDir(), ""), said(Result{ReturnCode: 3}), said(Result{Stdout: "a\r\nb\x1cfatal: c\n", ReturnCode: 1}),
		said(Result{Stderr: strings.Repeat("é", 700)})})
	want := python(t, "", `
def none(v): return v if v is not None else ""
import tempfile
print(json.dumps([workspace.version_text(None), workspace.version_text((2, 36, 0)), none(workspace.version_problem(None)),
  none(workspace.version_problem((2, 35, 9))), none(workspace.version_problem((1, 99, 0))), none(workspace.version_problem((2, 36, 0))),
  none(workspace.version_problem((3, 0, 0))), list(workspace.git_version()),
  workspace.refused_by_sandbox(workspace.WorkspaceError("", step="add", said="fatal: could not create directory")),
  workspace.refused_by_sandbox(workspace.WorkspaceError("", step="add", said="fatal: 'x' is already checked out at 'y'")),
  workspace.refused_by_sandbox(workspace.WorkspaceError("", step="setting")), workspace.refused_by_sandbox(workspace.WorkspaceError("", step="sparse", said="permission denied")),
  workspace.notice("why"), workspace.setting_hint(Path(tempfile.mkdtemp())),
  workspace._said(subprocess.CompletedProcess([], 3, "", "")), workspace._said(subprocess.CompletedProcess([], 1, "a\nb\x1cfatal: c\n", "")),
  workspace._said(subprocess.CompletedProcess([], 1, "", "é" * 700))]))`)
	if got+"\n" != want {
		t.Fatalf("go %s\npy %s", got, want)
	}
}

func intsAny(v []int) []any {
	out := []any{}
	for _, x := range v {
		out = append(out, int64(x))
	}
	return out
}

func TestGitHomeAndCheckoutOf(t *testing.T) {
	needPython(t)
	gitEnv(t)
	base, _ := filepath.EvalSymlinks(t.TempDir())
	proj := filepath.Join(base, "proj")
	newProject(t, proj)
	if err := CreateClone(proj, cellRepo(proj, "C"), "C", ""); err != nil {
		t.Fatal(err)
	}
	if err := Create(proj, cellRepo(proj, "W"), "W", ""); err != nil {
		t.Fatal(err)
	}
	cells := []string{`{}`, `{"isolation": "worktree"}`, `{"isolation": "worktree", "checkout": "clone"}`, `{"isolation": "main", "checkout": "clone"}`}
	var got []any
	for _, text := range cells {
		v, _ := pyjson.Loads([]byte(text))
		if c := CheckoutOf(v.(*pyjson.Map)); c != "" {
			got = append(got, c)
		} else {
			got = append(got, nil)
		}
	}
	got = append(got, GitHome(proj, cellRepo(proj, "C")), GitHome(proj, cellRepo(proj, "W")), GitHome(proj, cellRepo(proj, "none")),
		IsClone(cellRepo(proj, "C")), IsClone(cellRepo(proj, "W")))
	want := python(t, proj, `print(json.dumps([workspace.checkout_of(json.loads(c)) for c in `+pyjson.Dumps(cells)+`] + [
  str(workspace.git_home(P, P / ".factory/worktrees/C/repo")), str(workspace.git_home(P, P / ".factory/worktrees/W/repo")),
  str(workspace.git_home(P, P / ".factory/worktrees/none/repo")), workspace.is_clone(P / ".factory/worktrees/C/repo"),
  workspace.is_clone(P / ".factory/worktrees/W/repo")]))`)
	if pyjson.Dumps(got)+"\n" != want {
		t.Fatalf("go %s\npy %s", pyjson.Dumps(got), want)
	}
}
