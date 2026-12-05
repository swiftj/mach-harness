// Package landing brings a ticket's finished lanes together on its branch (M22 design, sections 8, 9 and 14 C2; 0.38.1:
// skills/build/scripts/landing.py).
//
// Each lane built some of the plan's tasks in its own sparse working copy, on its own branch, from one fork point, with
// one commit per task. Landing copies those commits onto the ticket's branch so that the history looks exactly like a
// sequential build's: one commit per task, in plan order, with the same messages and content, and no merge commit. The
// build station reads any merge commit as main having been merged in, and review and the change record read the history
// task by task; so the lanes are joined by cherry-pick, never by merge, and without -x (a "cherry picked from" line
// would name a commit that is removed afterwards).
//
//	Overlaps       which later lanes must be set aside (reads only)
//	Land           cherry-pick into a separate join working copy; patch IDs checked
//	FastForward    move the ticket's branch, in one step, to the landed tip
//	Remove         remove working copies and lane branches; says what it could not
//	JoinLanes      all of the above in the order of section 8.1, with the suite run
//	SetAsideFiles  keep a working copy's uncommitted files as one commit under a ref, and put the copy back to its HEAD
//
// Nothing is half-landed. The join happens in its own working copy on its own branch; the ticket's branch is
// fast-forwarded only after every commit landed with the patch ID of its lane commit and the whole suite passed on the
// landed tip. If anything fails, the ticket's branch is where it was. A join stopped at any point can be run again: it
// starts over from the fork point in a fresh join working copy (discarding only an earlier attempt's copies of lane
// commits), and if the ticket's branch was already moved it recognises the landed commits and finishes, so no commit is
// ever landed twice.
//
// When the plan's independence was false (two lanes changed one file, a lane changed a test file another lane holds,
// two lanes' file names differ only by letter case, or one lane's file is another's folder), the later lane in plan
// order is set aside, never the earlier; nothing of it lands, and the result says which lane, which file, which earlier
// lane and why, so the station can have its tasks built again on the ticket's branch. A lane is set aside the same way,
// never a reason to stop, when its commits are not one chain from the fork point, when its branch holds commits no task
// recorded, when one of its commits does not apply on the landed work, or when a commit made on the ticket's branch
// while the lanes were open changed its files. A set-aside lane's tip is kept under a ref the station names before its
// branch is removed. A ticket's branch that moved while the lanes were open is never undone: the lanes land on its head.
//
// The package records nothing and decides nothing about tasks beyond what it is given: the build station turns the
// facts it returns into its records, its answer and the build.join gate events.
package landing

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"mach/internal/proc"
	"mach/internal/workspace"
)

// LaneBranchPrefix is where every lane branch and the join branch live; nothing else is ever removed here.
const LaneBranchPrefix = "mach-lane/"

// Why a lane was set aside (a Because's Why).
const (
	SameFile    = "same-file"
	FrozenTest  = "frozen-test"
	CaseClash   = "case-clash"         // two lanes' file names differ only by letter case
	FileFolder  = "file-folder"        // one lane's file is another lane's folder
	BranchMoved = "branch-moved"       // a commit made on the ticket's branch while the lanes were open changed the lane's file
	DidNotApply = "did-not-apply"      // a lane commit did not apply on the landed work, or did not land as exactly itself
	Unrecorded  = "unrecorded-commits" // the lane's branch holds commits no task recorded
	LaneHistory = "lane-history"       // the lane's recorded commits are not one chain from the fork point
)

var shaRE = regexp.MustCompile(`^[0-9a-f]{7,64}$`)

// Error is landing stopped: Code names why (0.38.1's LandingError codes), Commit is the lane commit that did not apply
// when one did not, Left lists what could not be removed afterwards (empty when everything landing made was removed).
type Error struct {
	Code    string
	Message string
	Commit  string
	Left    []string
}

func (e *Error) Error() string { return e.Message }

func fail(code, format string, args ...any) *Error {
	return &Error{Code: code, Message: fmt.Sprintf(format, args...)}
}

// AsError is err as a landing Error, or nil.
func AsError(err error) *Error {
	var e *Error
	if errors.As(err, &e) {
		return e
	}
	return nil
}

// Runner runs one Git command in dir, with extra environment ("NAME=value") and standard input when input is not nil,
// and returns how it ended whatever the exit code; Git missing is code 127. Tests give one that stops at a chosen call.
type Runner func(ctx context.Context, dir string, env []string, input *string, args ...string) proc.Result

// RunGit is the Runner that runs git itself: prompts off, no editor, messages in plain English.
func RunGit(ctx context.Context, dir string, env []string, input *string, args ...string) proc.Result {
	c := proc.Cmd{Argv: append([]string{"git"}, args...), Dir: dir,
		Env: proc.Env(append([]string{"GIT_TERMINAL_PROMPT=0", "GIT_EDITOR=true", "LC_ALL=C", "LANGUAGE"}, env...)...)}
	if input != nil {
		c.Stdin = strings.NewReader(*input)
	}
	res, err := proc.Run(ctx, c)
	if err != nil {
		return proc.Result{Code: 127, Stderr: err.Error()}
	}
	return res
}

// Lander lands lanes. Its zero value runs git itself, makes the join's working copy as a ticket's (workspace.Create),
// and times nothing.
type Lander struct {
	Git Runner
	// MakeWorktree makes the join's working copy at repo on branch, the sparse way; nil is workspace.Create.
	MakeWorktree func(ctx context.Context, project, repo, branch string) error
	// Clock times the join's steps (Result.Seconds); nil records every step as 0 seconds.
	Clock func() time.Time
}

func (l *Lander) git(ctx context.Context, dir string, args ...string) proc.Result {
	return l.gitWith(ctx, dir, nil, nil, args...)
}

func (l *Lander) gitWith(ctx context.Context, dir string, env []string, input *string, args ...string) proc.Result {
	if l.Git != nil {
		return l.Git(ctx, dir, env, input, args...)
	}
	return RunGit(ctx, dir, env, input, args...)
}

// said is what Git said of a failure, its error lines first, in at most 600 characters.
func said(r proc.Result) string {
	text := r.Stderr
	if text == "" {
		text = r.Stdout
	}
	var lines, errs []string
	for _, line := range strings.Split(text, "\n") {
		if line = strings.TrimSpace(line); line == "" {
			continue
		}
		lines = append(lines, line)
		if low := strings.ToLower(line); strings.HasPrefix(low, "fatal:") || strings.HasPrefix(low, "error:") {
			errs = append(errs, line)
		}
	}
	if len(errs) > 0 {
		lines = errs
	}
	out := strings.Join(lines, " ")
	if r := []rune(out); len(r) > 600 {
		out = string(r[:600])
	}
	if out == "" {
		return fmt.Sprintf("exit status %d", r.Code)
	}
	return out
}

// ok runs a Git command that must succeed; its standard output, or an Error with code and what was being done.
func (l *Lander) ok(ctx context.Context, dir, code, what string, args ...string) (string, error) {
	return l.okWith(ctx, dir, nil, nil, code, what, args...)
}

func (l *Lander) okWith(ctx context.Context, dir string, env []string, input *string, code, what string, args ...string) (string, error) {
	r := l.gitWith(ctx, dir, env, input, args...)
	if !r.OK() {
		return "", fail(code, "%s: Git said: %s", what, said(r))
	}
	return r.Stdout, nil
}

// commit is the full ID of an existing commit, or an unknown-commit Error.
func (l *Lander) commit(ctx context.Context, repo, rev string) (string, error) {
	if rev == "" || strings.HasPrefix(rev, "-") {
		return "", &Error{Code: "unknown-commit", Message: fmt.Sprintf("'%s' is not a commit.", rev), Commit: rev}
	}
	r := l.git(ctx, repo, "rev-parse", "--verify", "-q", rev+"^{commit}")
	sha := strings.TrimSpace(r.Stdout)
	if !r.OK() || !shaRE.MatchString(sha) {
		return "", &Error{Code: "unknown-commit", Message: fmt.Sprintf("%s is not a commit in this repository.", rev), Commit: rev}
	}
	return sha, nil
}

func short(sha string) string {
	if len(sha) > 10 {
		return sha[:10]
	}
	return sha
}

func (l *Lander) parents(ctx context.Context, repo, sha string) ([]string, error) {
	out, err := l.ok(ctx, repo, "git-failed", "Git could not read "+short(sha), "rev-list", "--parents", "-n", "1", sha)
	if err != nil {
		return nil, err
	}
	fields := strings.Fields(out)
	if len(fields) == 0 {
		return nil, nil
	}
	return fields[1:], nil
}

// ChangedBy are the files one non-merge commit changed, renames read as a deletion and an addition (both paths count).
func (l *Lander) ChangedBy(ctx context.Context, repo, sha string) ([]string, error) {
	out, err := l.ok(ctx, repo, "git-failed", "Git could not list the files of "+short(sha),
		"diff-tree", "-r", "-z", "--no-commit-id", "--name-only", "--no-renames", "--root", sha)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, name := range strings.Split(out, "\x00") {
		if name != "" {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return slices.Compact(names), nil
}

// PatchID is Git's stable patch ID of one commit's change; "" for a commit that changes nothing.
func (l *Lander) PatchID(ctx context.Context, repo, sha string) (string, error) {
	diff, err := l.ok(ctx, repo, "git-failed", "Git could not read the change of "+short(sha),
		"diff-tree", "-p", "--binary", "--no-color", "--no-ext-diff", "--full-index", "--no-renames", "--root", sha)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(diff) == "" {
		return "", nil
	}
	out, err := l.okWith(ctx, repo, nil, &diff, "git-failed", "Git could not compute the patch ID of "+short(sha), "patch-id", "--stable")
	if err != nil {
		return "", err
	}
	if fields := strings.Fields(out); len(fields) > 0 {
		return fields[0], nil
	}
	return "", nil
}

func (l *Lander) message(ctx context.Context, repo, sha string) (string, error) {
	return l.ok(ctx, repo, "git-failed", "Git could not read "+short(sha)+"'s message", "log", "-1", "--format=%B", sha)
}

// ---------------------------------------------------------------- setting uncommitted files aside

// Kept is what SetAsideFiles kept: the commit holding the files, the ref that keeps it, and the paths.
type Kept struct {
	Commit string   `json:"commit"`
	Ref    string   `json:"ref"`
	Paths  []string `json:"paths"`
}

// SetAsideFiles keeps a working copy's uncommitted files among paths (tracked changes and untracked files) as one
// commit on top of its HEAD under ref, then puts the working copy back to its HEAD for those paths. Done through a
// separate index, so the working copy's own index is not touched while saving. Nothing is lost: the ref keeps every
// file, and `git checkout <ref> -- <path>` in any working copy of the repository brings one back. When the files could
// not be kept, nothing is changed and the Error's code is set-aside-failed. The cleanup station calls it too.
func SetAsideFiles(ctx context.Context, repo string, paths []string, ref, message string) (*Kept, error) {
	return (&Lander{}).SetAsideFiles(ctx, repo, paths, ref, message)
}

// SetAsideFiles is the package's SetAsideFiles with this Lander's Git.
func (l *Lander) SetAsideFiles(ctx context.Context, repo string, paths []string, ref, message string) (*Kept, error) {
	head, err := l.commit(ctx, repo, "HEAD")
	if err != nil {
		return nil, err
	}
	out, err := l.ok(ctx, repo, "set-aside-failed", "Git could not find the working copy's index", "rev-parse", "--git-path", "index")
	if err != nil {
		return nil, err
	}
	index := strings.TrimSpace(out)
	if !filepath.IsAbs(index) {
		index = filepath.Join(repo, index)
	}
	scratch := index + ".mach-lane"
	env := []string{"GIT_INDEX_FILE=" + scratch}
	if !l.git(ctx, repo, "var", "GIT_COMMITTER_IDENT").OK() {
		env = append(env, "GIT_AUTHOR_NAME=MACH", "GIT_AUTHOR_EMAIL=mach@localhost", "GIT_COMMITTER_NAME=MACH", "GIT_COMMITTER_EMAIL=mach@localhost")
	}
	saved, err := func() (string, error) {
		defer os.Remove(scratch)
		if info, err := os.Stat(index); err == nil && info.Mode().IsRegular() {
			if err := copyFile(index, scratch); err != nil {
				return "", fail("set-aside-failed", "The working copy's index could not be copied: %v", err)
			}
		}
		if _, err := l.okWith(ctx, repo, env, nil, "set-aside-failed", "Git could not take the uncommitted files", append([]string{"add", "-A", "--sparse", "--"}, paths...)...); err != nil {
			return "", err
		}
		tree, err := l.okWith(ctx, repo, env, nil, "set-aside-failed", "Git could not record the uncommitted files", "write-tree")
		if err != nil {
			return "", err
		}
		made, err := l.okWith(ctx, repo, env, nil, "set-aside-failed", "Git could not save the uncommitted files", "commit-tree", strings.TrimSpace(tree), "-p", head, "-m", message)
		return strings.TrimSpace(made), err
	}()
	if err != nil {
		return nil, err
	}
	if _, err := l.ok(ctx, repo, "set-aside-failed", "Git could not keep the saved files as "+ref, "update-ref", ref, saved); err != nil {
		return nil, err
	}
	// Saved: now the working copy is put back to its HEAD for those paths, so it holds only what was committed.
	l.git(ctx, repo, append([]string{"reset", "-q", "--"}, paths...)...) // anything staged goes back to HEAD's entry, or out of the index
	var tracked []string
	for _, name := range paths {
		if l.git(ctx, repo, "cat-file", "-e", "HEAD:"+name).OK() {
			tracked = append(tracked, name)
		}
	}
	if len(tracked) > 0 {
		l.git(ctx, repo, append([]string{"checkout", "-q", "HEAD", "--"}, tracked...)...)
	}
	for _, name := range paths {
		if !slices.Contains(tracked, name) {
			os.RemoveAll(filepath.Join(repo, name))
		}
	}
	sorted := slices.Clone(paths)
	slices.Sort(sorted)
	return &Kept{Commit: saved, Ref: ref, Paths: sorted}, nil
}

func copyFile(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(to)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// ---------------------------------------------------------------- 8.1 step 1: check, change nothing

// LaneWork is one lane's recorded commits, in its tasks' order.
type LaneWork struct {
	Lane    string
	Commits []string
}

// Clash is a later lane that broke the plan's independence with an earlier one, over one file.
type Clash struct {
	Lane  string `json:"lane"`
	Other string `json:"other"`
	File  string `json:"file"`
	Why   string `json:"why"`
}

// Overlaps are the lanes that broke the plan's independence; it reads only. lanes are in plan order (L1, L2, ... by
// the plan position of each lane's first task). testFiles are each lane's frozen test files: those the lane plan gives
// its [test] tasks and those it committed. Each lane is compared with every earlier lane that is kept: a file both
// changed is same-file; a file one changed that is the other's test file is frozen-test; then the names a checkout
// cannot hold (Unrepresentable). The later lane is the one set aside, never the earlier, and a lane already set aside
// is not compared again (its work does not land). One Clash per lane set aside and file.
func (l *Lander) Overlaps(ctx context.Context, repo, fork string, lanes []LaneWork, testFiles map[string][]string) ([]Clash, error) {
	fork, err := l.commit(ctx, repo, fork)
	if err != nil {
		return nil, err
	}
	changed := map[string]map[string]bool{}
	for _, lane := range lanes {
		files := map[string]bool{}
		for _, rev := range lane.Commits {
			sha, err := l.commit(ctx, repo, rev)
			if err != nil {
				return nil, err
			}
			parents, err := l.parents(ctx, repo, sha)
			if err != nil {
				return nil, err
			}
			if len(parents) > 1 {
				return nil, &Error{Code: "lane-merge-commit", Commit: sha,
					Message: fmt.Sprintf("Lane %s's commit %s is a merge commit; a lane holds one commit per task, never a merge.", lane.Lane, short(sha))}
			}
			names, err := l.ChangedBy(ctx, repo, sha)
			if err != nil {
				return nil, err
			}
			for _, n := range names {
				files[n] = true
			}
		}
		changed[lane.Lane] = files
	}
	// A lane's own test files: those it changed, and those the plan gives it that were not at the fork point. A test
	// file every lane inherited from the fork point and this lane left alone is nobody's in particular.
	held := map[string]map[string]bool{}
	for _, lane := range lanes {
		own := map[string]bool{}
		for _, name := range testFiles[lane.Lane] {
			if changed[lane.Lane][name] || !l.git(ctx, repo, "cat-file", "-e", fork+":"+name).OK() {
				own[name] = true
			}
		}
		held[lane.Lane] = own
	}
	var found []Clash
	var kept []string
	for _, lane := range lanes {
		mine, ownTests := changed[lane.Lane], held[lane.Lane]
		var clashes []Clash
		for _, other := range kept {
			theirs, otherTests := changed[other], held[other]
			hit := map[string]bool{}
			for name := range mine {
				if theirs[name] || otherTests[name] {
					hit[name] = true
				}
			}
			for name := range theirs {
				if ownTests[name] {
					hit[name] = true
				}
			}
			for _, name := range sortedKeys(hit) {
				why := SameFile
				if ownTests[name] || otherTests[name] {
					why = FrozenTest
				}
				clashes = append(clashes, Clash{Lane: lane.Lane, Other: other, File: name, Why: why})
			}
			for _, u := range Unrepresentable(sortedKeys(mine), sortedKeys(theirs)) {
				clashes = append(clashes, Clash{Lane: lane.Lane, Other: other, File: u.File, Why: u.Why})
			}
		}
		if len(clashes) > 0 {
			found = append(found, clashes...)
		} else {
			kept = append(kept, lane.Lane)
		}
	}
	return found, nil
}

// Unheld is a file name a checkout cannot hold beside another set of names, and why.
type Unheld struct{ File, Why string }

// Unrepresentable are the clashes Git can hold but a checkout cannot, between two sets of changed files: two names that
// differ only by letter case (one file on a case-insensitive disk), and a file of one set that is a folder of the other.
func Unrepresentable(mine, theirs []string) []Unheld {
	var found []Unheld
	folded := map[string][]string{}
	for _, name := range theirs {
		folded[strings.ToLower(name)] = append(folded[strings.ToLower(name)], name)
	}
	sortedMine := slices.Clone(mine)
	slices.Sort(sortedMine)
	sortedMine = slices.Compact(sortedMine)
	for _, name := range sortedMine {
		if slices.ContainsFunc(folded[strings.ToLower(name)], func(other string) bool { return other != name }) {
			found = append(found, Unheld{name, CaseClash})
		}
	}
	folders := func(names []string) map[string]bool {
		out := map[string]bool{}
		for _, name := range names {
			parts := strings.Split(name, "/")
			for i := 1; i < len(parts); i++ {
				out[strings.Join(parts[:i], "/")] = true
			}
		}
		return out
	}
	both := map[string]bool{}
	mineFolders, theirFolders := folders(mine), folders(theirs)
	for _, name := range mine {
		if theirFolders[name] {
			both[name] = true
		}
	}
	for _, name := range theirs {
		if mineFolders[name] {
			both[name] = true
		}
	}
	for _, name := range sortedKeys(both) {
		found = append(found, Unheld{name, FileFolder})
	}
	return found
}

func sortedKeys(set map[string]bool) []string {
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

func (l *Lander) makeWorktree(ctx context.Context, project, repo, branch string) error {
	if l.MakeWorktree != nil {
		return l.MakeWorktree(ctx, project, repo, branch)
	}
	return workspace.Create(ctx, project, repo, branch, "")
}
