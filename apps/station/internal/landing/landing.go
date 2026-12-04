// Package landing is skills/build/scripts/landing.py: bring a ticket's finished lanes together on its branch (M22 design,
// sections 8, 9 and 14 C2), by cherry-pick in a separate join worktree, the ticket's branch moved in one step only after
// every commit landed as exactly itself and the whole suite passed. Every function build.py reaches is here: join_lanes,
// set_aside_files and remove, and all they call. Every Git command is run as the Python runs it: the same argv, cwd and
// environment, stdin from /dev/null, and its output read as text=True reads it (universal newlines).
//
// Python's `git=` keyword argument (a test's runner) is the package variable Git here; Python's None for an optional
// string (a commit, a ref, a patch ID) is "".
//
// It serves the build station of the one `mach` program (`mach build ...`), in place of the Python script build.py loads.
package landing

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strings"
	"syscall"

	"mach/station/internal/pyjson"
)

const (
	LaneBranchPrefix = "mach-lane/"
	SameFile         = "same-file"
	FrozenTest       = "frozen-test"
	CaseClash        = "case-clash"         // two lanes' file names differ only by letter case
	FileFolder       = "file-folder"        // one lane's file is another lane's folder
	BranchMoved      = "branch-moved"       // a commit made on the ticket's branch while the lanes were open changed the lane's file
	DidNotApply      = "did-not-apply"      // a lane commit did not apply on the landed work, or did not land as exactly itself
	Unrecorded       = "unrecorded-commits" // the lane's branch holds commits no task recorded
	LaneHistory      = "lane-history"       // the lane's recorded commits are not one chain from the fork point
)

// The patterns of landing.py. Python's `$` (no MULTILINE) also matches before one final "\n", so it is `\n?$` here; Python's
// \w and \S are Unicode, spelled out.
var (
	// ByproductRE is BYPRODUCT_RE (build.py's): files that running a build or a test suite leaves behind.
	ByproductRE = regexp.MustCompile(
		`(^|/)(__pycache__|\.pytest_cache|\.mypy_cache|\.ruff_cache|\.tox|\.nox|htmlcov|\.hypothesis|node_modules|\.gradle|\.next|\.turbo|coverage)(/|\n?$)` +
			`|\.py[co]\n?$|(^|/)\.coverage(\..*)?\n?$|(^|/)\.DS_Store\n?$|\.egg-info(/|\n?$)|\.tsbuildinfo\n?$`)
	ShaRE          = regexp.MustCompile(`^[0-9a-f]{7,64}\n?$`)
	UnittestFailRE = regexp.MustCompile(`(?m)^(?:FAIL|ERROR): ([^` + space + `]+) \(([` + word + `.]+)\)`)
	PytestFailRE   = regexp.MustCompile(`(?m)^(?:FAILED|ERROR) ([` + word + `./-]+\.py)(?:::([^` + space + `]+))?`)
)

// LandingError is LandingError: landing stopped. Code names why; Commit is the lane commit that did not apply, when one did
// not ("" for None); Left lists what could not be removed afterwards.
type LandingError struct {
	Message string
	Code    string
	Commit  string
	Left    []string
}

func (e *LandingError) Error() string { return e.Message }

// NewLandingError is LandingError(message, code=..., commit=..., left=...); code "" is the default "landing-failed".
func NewLandingError(message, code, commit string, left []string) *LandingError {
	if code == "" {
		code = "landing-failed"
	}
	return &LandingError{Message: message, Code: code, Commit: commit, Left: append([]string{}, left...)}
}

func lerr(message, code string) *LandingError { return NewLandingError(message, code, "", nil) }

// orNone is "" as None.
func orNone(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// Result is subprocess.CompletedProcess for one Git run.
type Result struct {
	Args       []string
	ReturnCode int
	Stdout     string
	Stderr     string
}

// Runner is run_git's shape: args, cwd, the whole environment (nil for os.environ, pyjson.Environ()) and stdin's text (nil for none).
type Runner func(args []string, cwd string, env []string, input *string) Result

// Git is the runner every function here uses (Python's `git=None`, which is run_git).
var Git Runner = RunGit

func setEnv(env []string, key, value string, only bool) []string {
	for i, item := range env {
		if strings.HasPrefix(item, key+"=") {
			if !only {
				env[i] = key + "=" + value
			}
			return env
		}
	}
	return append(env, key+"="+value)
}

// universalNewlines is what text=True does to a command's output: \r\n and a lone \r become \n.
func universalNewlines(s string) string {
	if !strings.Contains(s, "\r") {
		return s
	}
	return strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
}

// RunGit is run_git: run one Git command and capture what it says. Never prompts. A command that cannot be started is exit
// status 127 with Python's OSError words as its stderr.
func RunGit(args []string, cwd string, env []string, input *string) Result {
	base := env
	if base == nil {
		base = pyjson.Environ()
	}
	environment := append([]string{}, base...)
	environment = setEnv(environment, "GIT_TERMINAL_PROMPT", "0", false)
	environment = setEnv(environment, "GIT_EDITOR", "true", true)
	argv := append([]string{"git"}, args...)
	cmd := exec.Command("git", args...)
	cmd.Dir = cwd
	cmd.Env = environment
	if input != nil {
		cmd.Stdin = strings.NewReader(*input)
	}
	var stdout, stderr strings.Builder
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	result := Result{Args: argv, Stdout: universalNewlines(stdout.String()), Stderr: universalNewlines(stderr.String())}
	if err == nil {
		return result
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		result.ReturnCode = exit.ExitCode()
		if status, ok := exit.Sys().(syscall.WaitStatus); ok && status.Signaled() {
			result.ReturnCode = -int(status.Signal())
		}
		return result
	}
	// The command could not be started: Python's OSError names the folder (missing, or not a folder) or the program.
	words := "[Errno 2] No such file or directory: " + pyjson.PyRepr("git")
	where := cwd
	if where == "" {
		where = "."
	}
	if info, statErr := os.Stat(where); statErr != nil {
		words = "[Errno 2] No such file or directory: " + pyjson.PyRepr(where)
	} else if !info.IsDir() {
		words = "[Errno 20] Not a directory: " + pyjson.PyRepr(where)
	}
	return Result{Args: argv, ReturnCode: 127, Stdout: "", Stderr: words}
}

func run(args []string, cwd string) Result { return Git(args, cwd, nil, nil) }

// said is _said: what Git said, its error lines first, at most 600 characters.
func said(done Result) string {
	text := done.Stderr
	if text == "" {
		text = done.Stdout
	}
	var lines, errs []string
	for _, line := range pySplitlines(text) {
		if line = pyStrip(line); line != "" {
			lines = append(lines, line)
			lower := pyLower(line)
			if strings.HasPrefix(lower, "fatal:") || strings.HasPrefix(lower, "error:") {
				errs = append(errs, line)
			}
		}
	}
	if len(errs) == 0 {
		errs = lines
	}
	out := head(strings.Join(errs, " "), 600)
	if out == "" {
		return fmt.Sprintf("exit status %d", done.ReturnCode)
	}
	return out
}

// ok is _ok: the command's stdout, or a LandingError with `what` and Git's words.
func ok(args []string, cwd, code, what string) (string, error) {
	return okWith(args, cwd, nil, nil, code, what)
}

func okWith(args []string, cwd string, env []string, input *string, code, what string) (string, error) {
	done := Git(args, cwd, env, input)
	if done.ReturnCode != 0 {
		return "", lerr(fmt.Sprintf("%s: Git said: %s", what, said(done)), code)
	}
	return done.Stdout, nil
}

// commit is _commit: the full ID of an existing commit, or LandingError.
func commit(repo, rev string) (string, error) {
	if rev == "" || strings.HasPrefix(rev, "-") {
		return "", NewLandingError(fmt.Sprintf("'%s' is not a commit.", rev), "unknown-commit", rev, nil)
	}
	done := run([]string{"rev-parse", "--verify", "-q", rev + "^{commit}"}, repo)
	sha := pyStrip(done.Stdout)
	if done.ReturnCode != 0 || !ShaRE.MatchString(sha) {
		return "", NewLandingError(fmt.Sprintf("%s is not a commit in this repository.", rev), "unknown-commit", rev, nil)
	}
	return sha, nil
}

// parentsOf is _parents.
func parentsOf(repo, sha string) ([]string, error) {
	out, err := ok([]string{"rev-list", "--parents", "-n", "1", sha}, repo, "git-failed", "Git could not read "+head(sha, 10))
	if err != nil {
		return nil, err
	}
	fields := pyFields(out)
	if len(fields) == 0 {
		return []string{}, nil
	}
	return fields[1:], nil
}

func sameList(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// ChangedBy is changed_by: the files one non-merge commit changed, renames read as a deletion and an addition.
func ChangedBy(repo, sha string) ([]string, error) {
	out, err := ok([]string{"diff-tree", "-r", "-z", "--no-commit-id", "--name-only", "--no-renames", "--root", sha}, repo,
		"git-failed", "Git could not list the files of "+head(sha, 10))
	if err != nil {
		return nil, err
	}
	set := map[string]bool{}
	for _, name := range strings.Split(out, "\x00") {
		if name != "" {
			set[name] = true
		}
	}
	return sortedSet(set), nil
}

func sortedSet(set map[string]bool) []string {
	out := make([]string, 0, len(set))
	for s := range set {
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}

// PatchID is patch_id: Git's stable patch ID of one commit's change ("" for None: a commit that changes nothing).
func PatchID(repo, sha string) (string, error) {
	diff, err := ok([]string{"diff-tree", "-p", "--binary", "--no-color", "--no-ext-diff", "--full-index", "--no-renames", "--root", sha},
		repo, "git-failed", "Git could not read the change of "+head(sha, 10))
	if err != nil {
		return "", err
	}
	if pyStrip(diff) == "" {
		return "", nil
	}
	out, err := okWith([]string{"patch-id", "--stable"}, repo, nil, &diff, "git-failed", "Git could not compute the patch ID of "+head(sha, 10))
	if err != nil {
		return "", err
	}
	if fields := pyFields(out); len(fields) > 0 {
		return fields[0], nil
	}
	return "", nil
}

// SetAsideFiles is set_aside_files: save a worktree's uncommitted files among `paths` as one commit on top of its HEAD, kept
// under `ref`, then return the worktree to its HEAD for those paths. Returns {"commit", "ref", "paths"}; a *LandingError
// with nothing changed when the files could not be saved. (An error of another type is Python's OSError from copying the
// index, which Python lets through.)
func SetAsideFiles(repo string, paths []string, ref, message string) (*pyjson.Map, error) {
	headSha, err := commit(repo, "HEAD")
	if err != nil {
		return nil, err
	}
	out, err := ok([]string{"rev-parse", "--git-path", "index"}, repo, "set-aside-failed", "Git could not find the worktree's index")
	if err != nil {
		return nil, err
	}
	index := purePath(pyStrip(out))
	if !isAbs(index) {
		index = join(repo, index)
	}
	scratch := join(parent(index), name(index)+".mach-lane")
	env := setEnv(pyjson.Environ(), "GIT_INDEX_FILE", scratch, false)
	if run([]string{"var", "GIT_COMMITTER_IDENT"}, repo).ReturnCode != 0 {
		for _, kv := range [][2]string{{"GIT_AUTHOR_NAME", "MACH"}, {"GIT_AUTHOR_EMAIL", "mach@localhost"}, {"GIT_COMMITTER_NAME", "MACH"},
			{"GIT_COMMITTER_EMAIL", "mach@localhost"}} {
			env = setEnv(env, kv[0], kv[1], false)
		}
	}
	saved, err := func() (string, error) {
		defer func() {
			if exists(scratch) {
				_ = os.Remove(scratch)
			}
		}()
		if isFile(index) {
			if err := copyFile(index, scratch); err != nil {
				return "", err
			}
		}
		if _, err := okWith(append([]string{"add", "-A", "--sparse", "--"}, paths...), repo, env, nil, "set-aside-failed",
			"Git could not take the uncommitted files"); err != nil {
			return "", err
		}
		tree, err := okWith([]string{"write-tree"}, repo, env, nil, "set-aside-failed", "Git could not record the uncommitted files")
		if err != nil {
			return "", err
		}
		made, err := okWith([]string{"commit-tree", pyStrip(tree), "-p", headSha, "-m", message}, repo, env, nil, "set-aside-failed",
			"Git could not save the uncommitted files")
		return pyStrip(made), err
	}()
	if err != nil {
		return nil, err
	}
	if _, err := ok([]string{"update-ref", ref, saved}, repo, "set-aside-failed", "Git could not keep the saved files as "+ref); err != nil {
		return nil, err
	}
	run(append([]string{"reset", "-q", "--"}, paths...), repo)
	var tracked []string
	isTracked := map[string]bool{}
	for _, p := range paths {
		if run([]string{"cat-file", "-e", "HEAD:" + p}, repo).ReturnCode == 0 {
			tracked = append(tracked, p)
			isTracked[p] = true
		}
	}
	if len(tracked) > 0 {
		run(append([]string{"checkout", "-q", "HEAD", "--"}, tracked...), repo)
	}
	for _, p := range paths {
		if isTracked[p] {
			continue
		}
		target := join(repo, p)
		if isSymlink(target) || isFile(target) {
			_ = os.Remove(target)
		} else if isDir(target) {
			rmtree(target)
		}
	}
	sortedPaths := append([]string{}, paths...)
	sort.Strings(sortedPaths)
	return pyjson.M("commit", saved, "ref", ref, "paths", sortedPaths), nil
}

// copyFile is shutil.copyfile: the bytes only, the target made with the default mode.
func copyFile(from, to string) error {
	data, err := os.ReadFile(from)
	if err != nil {
		return err
	}
	return os.WriteFile(to, data, 0o666)
}

func subjectAndBody(repo, sha string) (string, error) {
	return ok([]string{"log", "-1", "--format=%B", sha}, repo, "git-failed", "Git could not read "+head(sha, 10)+"'s message")
}

// ---------------------------------------------------------------- 8.1 step 1: check, change nothing

// Clash is one entry of overlaps' answer: {"lane": later, "other": earlier, "file", "why"}.

// Overlaps is overlaps: which lanes broke the plan's independence, read-only. lanes maps each lane (in plan order, the
// order of laneOrder) to its commits.
func Overlaps(repo, fork string, laneOrder []string, lanes map[string][]string, testFiles map[string][]string) ([]*pyjson.Map, error) {
	fork, err := commit(repo, fork)
	if err != nil {
		return nil, err
	}
	changed := map[string]map[string]bool{}
	for _, lane := range laneOrder {
		files := map[string]bool{}
		for _, rev := range lanes[lane] {
			sha, err := commit(repo, rev)
			if err != nil {
				return nil, err
			}
			ps, err := parentsOf(repo, sha)
			if err != nil {
				return nil, err
			}
			if len(ps) > 1 {
				return nil, NewLandingError(fmt.Sprintf("Lane %s's commit %s is a merge commit; a lane holds one commit per task, never a merge.", lane, head(sha, 10)),
					"lane-merge-commit", sha, nil)
			}
			names, err := ChangedBy(repo, sha)
			if err != nil {
				return nil, err
			}
			for _, n := range names {
				files[n] = true
			}
		}
		changed[lane] = files
	}
	held := map[string]map[string]bool{}
	for _, lane := range laneOrder {
		own := map[string]bool{}
		for _, n := range testFiles[lane] {
			if changed[lane][n] || run([]string{"cat-file", "-e", fork + ":" + n}, repo).ReturnCode != 0 {
				own[n] = true
			}
		}
		held[lane] = own
	}
	found := []*pyjson.Map{}
	var kept []string
	for _, lane := range laneOrder {
		ownTests := held[lane]
		var clashes []*pyjson.Map
		for _, other := range kept {
			otherTests := held[other]
			names := map[string]bool{}
			for n := range changed[lane] {
				if changed[other][n] || otherTests[n] {
					names[n] = true
				}
			}
			for n := range changed[other] {
				if ownTests[n] {
					names[n] = true
				}
			}
			for _, n := range sortedSet(names) {
				why := SameFile
				if ownTests[n] || otherTests[n] {
					why = FrozenTest
				}
				clashes = append(clashes, pyjson.M("lane", lane, "other", other, "file", n, "why", why))
			}
			for _, pair := range Unrepresentable(changed[lane], changed[other]) {
				clashes = append(clashes, pyjson.M("lane", lane, "other", other, "file", pair[0], "why", pair[1]))
			}
		}
		if len(clashes) > 0 {
			found = append(found, clashes...)
		} else {
			kept = append(kept, lane)
		}
	}
	return found, nil
}

// Unrepresentable is unrepresentable: clashes Git can hold but a checkout cannot, each as (path, why).
func Unrepresentable(mine, theirs map[string]bool) [][2]string {
	var found [][2]string
	folded := map[string]map[string]bool{}
	for n := range theirs {
		key := pyLower(n)
		if folded[key] == nil {
			folded[key] = map[string]bool{}
		}
		folded[key][n] = true
	}
	for _, n := range sortedSet(mine) {
		for other := range folded[pyLower(n)] {
			if other != n {
				found = append(found, [2]string{n, CaseClash})
				break
			}
		}
	}
	folders := func(names map[string]bool) map[string]bool {
		out := map[string]bool{}
		for n := range names {
			parts := strings.Split(n, "/")
			for index := 1; index <= strings.Count(n, "/"); index++ {
				out[strings.Join(parts[:index], "/")] = true
			}
		}
		return out
	}
	theirFolders, myFolders := folders(theirs), folders(mine)
	both := map[string]bool{}
	for n := range mine {
		if theirFolders[n] {
			both[n] = true
		}
	}
	for n := range theirs {
		if myFolders[n] {
			both[n] = true
		}
	}
	for _, n := range sortedSet(both) {
		found = append(found, [2]string{n, FileFolder})
	}
	return found
}

func setOf(list []string) map[string]bool {
	out := map[string]bool{}
	for _, s := range list {
		out[s] = true
	}
	return out
}
