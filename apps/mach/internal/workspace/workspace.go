// Package workspace makes and keeps a ticket's checkout: the folder <ticket>/repo where its work is done, made so that it
// never holds Claude Code's configuration.
//
// Claude Code's sandbox refuses writes to a project's Claude Code configuration (every .claude folder and .mcp.json file)
// in the working folder and the folders above it, and no allow rule lifts that. A full checkout of a ticket's branch would
// write those files, so every Git command that writes them there (making the checkout, checkout, merge, reset, stash) would
// be refused. A ticket's checkout is therefore sparse:
//
//	git worktree add --no-checkout [-b <branch>] <ticket>/repo [<branch>]
//	git -C <ticket>/repo sparse-checkout set --no-cone '/*' '!.claude/' '!.mcp.json'
//	git -C <ticket>/repo reset -q --hard HEAD
//
// The rule is kept in the worktree's own settings (extensions.worktreeConfig), so the project's own folder stays a full
// checkout. The branch still carries those files: commits, merges, the pull request and landing carry them unchanged.
// Needs Git 2.36 or later.
//
// A ticket's checkout may instead be a plain local clone of the project at the same place, for a sandbox that protects the
// repository's Git folders (Git keeps every worktree's admin folder in the project's .git/worktrees, and its settings in
// .git/config). workspace.isolation chooses: "auto" (the default) tries a worktree and, when Git is refused its own folders
// or settings, undoes what it made, makes a clone and remembers that for this machine in .factory/local/workspace.json;
// "worktree" always a worktree; "clone" always a clone. A clone's refs are not the project's, so the stations call SyncOut
// (the project takes the ticket's branch, its lane branches and its refs/mach/ refs) and SyncIn (the clone takes the
// project's branches and refs/mach/); both do nothing for a worktree. Settle and Around do that around one station step.
//
// A ticket's own record is another package's: what this package needs of a ticket comes in a Ticket.
package workspace

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"mach/internal/config"
	"mach/internal/gitx"
	"mach/internal/proc"
	"mach/internal/refusal"
	"mach/internal/store"
)

// How a ticket's checkout was made, and the project's own folder in a listing.
const (
	Worktree = "worktree"
	Clone    = "clone"
	Main     = "main"
	Auto     = "auto"
)

const (
	// Setting is the repository setting a worktree's own sparse rule needs.
	Setting = "extensions.worktreeConfig"
	// TurnOn is the one command a person runs, outside any sandbox, to turn it on.
	TurnOn = "git config " + Setting + " true"
	// Isolation is the project setting that chooses worktree or clone.
	Isolation = "workspace.isolation"
	// ProjectRemote is the name a clone gives the project.
	ProjectRemote = "mach-project"
	// LeftOut names what a ticket's checkout never holds, for a person.
	LeftOut = "the .claude folder and .mcp.json"
	// SyncFailed is the refusal code of a station step stopped because a clone could not be brought in line.
	SyncFailed = "checkout-sync-failed"
)

// MinGit is the oldest Git that can make a ticket's checkout (sparse-checkout --no-cone, per-worktree settings).
var MinGit = Version{2, 36, 0}

// Patterns is the sparse rule: everything but every .claude folder and every .mcp.json, at any depth.
var Patterns = []string{"/*", "!.claude/", "!.mcp.json"}

// Hints, said at the end of a failure.
var (
	CloneHint = `Or set ` + Isolation + ` to "clone" in .factory/config.json, and MACH keeps each ticket's work in its own clone ` +
		"under .factory/worktrees instead, which needs neither."
	// WorktreeHint: Claude Code's sandbox refuses a file named config inside a folder named .git, a new clone's included.
	WorktreeHint = `A sandbox that protects Git's settings file refuses every new clone its own .git/config. Set ` + Isolation +
		` to "auto" or "worktree" in .factory/config.json: a Git worktree needs no such write.`
	neitherHint = "Run this once in the project, in a terminal outside Claude Code: " + TurnOn + " (running MACH's installer again does " +
		"the same). A worktree then needs no write the sandbox refuses."
	alreadyOn = Setting + " is already on in this repository, so turning it on would change nothing. Git itself was refused a write it " +
		"needs, in its own words above: let Git write in this repository's .git/worktrees folder and under .factory/worktrees (a " +
		"sandbox that protects the repository's Git folders refuses those; allow them in Claude Code's sandbox settings)"
)

// What Git says when it cannot write its own admin folders or settings (a sandbox), and what it says for a real problem
// a clone would not fix.
var (
	refusedWords = []string{"operation not permitted", "permission denied", "could not create", "could not lock config file", "unable to",
		"read-only file system"}
	realWords = []string{"already checked out", "already exists", "already used by worktree", "invalid reference", "not a valid", "is not a commit"}
)

// WorktreesFolderFix is what to do when Git's own worktrees folder (.git/worktrees) is missing and could not be made from
// here; "" when the folder is there. Git deletes that folder with the last worktree, and a sandbox that protects a
// worktree's Git folder refuses to let Git make it again. MACH puts it back after every removal, so this is only met in a
// repository where something else removed the last worktree.
func WorktreesFolderFix(ctx context.Context, project string) string {
	repo := gitx.At(project)
	dir := repo.WorktreesDir(ctx)
	if dir == "" || repo.KeepWorktrees(ctx) {
		return ""
	}
	return "Git's own folder for worktrees is missing (" + dir + "), and it could not be made from here: Git deletes it with the last " +
		"worktree, and a sandbox then refuses to let it be made again. Make it once, in a terminal outside Claude Code: mkdir -p " +
		proc.Quote(dir) + ", then run this again."
}

// Error is a checkout that could not be made or kept in line. Its message says what Git said and what to do; nothing was
// left behind unless it says so. Step is the step that failed ("version", "exists", "setting", "add", "sparse", "reset",
// "clone", "sync") and Said is Git's words, so CreateCheckout can tell a sandbox's refusal from a real error.
type Error struct {
	Message string
	Step    string
	Said    string
}

func (e *Error) Error() string { return e.Message }

// Protected reports whether a path, relative to the repository, is one a ticket's checkout never holds: anything in a
// .claude folder, at any depth, and any file named .mcp.json.
func Protected(name string) bool {
	text := strings.ReplaceAll(strings.Trim(strings.TrimSpace(name), "`"), `\`, "/")
	for strings.HasPrefix(text, "./") {
		text = text[2:]
	}
	var parts []string
	for _, p := range strings.Split(text, "/") {
		if p != "" {
			parts = append(parts, p)
		}
	}
	if len(parts) == 0 {
		return false
	}
	for _, p := range parts {
		if p == ".claude" {
			return true
		}
	}
	return parts[len(parts)-1] == ".mcp.json"
}

// Version is Git's version: major, minor, patch.
type Version [3]int

func (v Version) String() string { return fmt.Sprintf("%d.%d.%d", v[0], v[1], v[2]) }

func (v Version) less(w Version) bool {
	for i := range v {
		if v[i] != w[i] {
			return v[i] < w[i]
		}
	}
	return false
}

var versionRe = regexp.MustCompile(`(\d+)\.(\d+)(?:\.(\d+))?`)

// GitVersion is the version of the Git on PATH, and false when Git cannot be run or does not say.
func GitVersion(ctx context.Context, dir string) (Version, bool) {
	res, err := gitx.At(dir).Run(ctx, "--version")
	if err != nil || !res.OK() {
		return Version{}, false
	}
	m := versionRe.FindStringSubmatch(res.Stdout)
	if m == nil {
		return Version{}, false
	}
	var v Version
	for i := range v {
		v[i], _ = strconv.Atoi(m[i+1])
	}
	return v, true
}

// VersionProblem is "" when this Git can make a ticket's checkout; otherwise the sentence that says why not.
func VersionProblem(v Version, known bool) string {
	wanted := fmt.Sprintf("%d.%d", MinGit[0], MinGit[1])
	if !known {
		return "MACH could not read Git's version, and a ticket's workspace needs Git " + wanted + " or later."
	}
	if v.less(Version{MinGit[0], MinGit[1], 0}) {
		return fmt.Sprintf("A ticket's workspace needs Git %s or later; this is Git %s.", wanted, v)
	}
	return ""
}

// git runs one Git command; a Git that cannot be started counts as a failed command whose words are the error's.
func git(ctx context.Context, dir string, args ...string) proc.Result {
	res, err := gitx.At(dir).Run(ctx, args...)
	if err != nil {
		return proc.Result{Code: 1, Stderr: err.Error()}
	}
	return res
}

func out(ctx context.Context, dir string, args ...string) string {
	return strings.TrimSpace(git(ctx, dir, args...).Stdout)
}

// said is what Git said, short: its fatal: and error: lines when there are any, else all it said.
func said(res proc.Result) string {
	text := res.Stderr
	if strings.TrimSpace(text) == "" {
		text = res.Stdout
	}
	var lines, errs []string
	for _, line := range strings.Split(text, "\n") {
		if line = strings.TrimSpace(line); line == "" {
			continue
		}
		lines = append(lines, line)
		if l := strings.ToLower(line); strings.HasPrefix(l, "fatal:") || strings.HasPrefix(l, "error:") {
			errs = append(errs, line)
		}
	}
	if len(errs) > 0 {
		lines = errs
	}
	joined := []rune(strings.Join(lines, " "))
	if len(joined) > 600 {
		joined = joined[:600]
	}
	if len(joined) == 0 {
		return "exit status " + strconv.Itoa(res.Code)
	}
	return string(joined)
}

func hasBranch(ctx context.Context, dir, branch string) bool {
	return git(ctx, dir, "show-ref", "--verify", "-q", "refs/heads/"+branch).OK()
}

// resolved is path with its links resolved as far as it exists.
func resolved(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		return path
	}
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		return real
	}
	if dir := filepath.Dir(abs); dir != abs {
		return filepath.Join(resolved(dir), filepath.Base(abs))
	}
	return abs
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func isLink(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode()&os.ModeSymlink != 0
}

func present(path string) bool { _, err := os.Lstat(path); return err == nil }

// IsSparse reports whether a checkout is made the sparse way (one made before MACH did so is a full checkout).
func IsSparse(ctx context.Context, repo string) bool {
	return strings.EqualFold(out(ctx, repo, "config", "--get", "core.sparseCheckout"), "true")
}

// SettingOn reports whether the repository keeps settings per worktree.
func SettingOn(ctx context.Context, project string) bool {
	return out(ctx, project, "config", "--type=bool", "--get", Setting) == "true"
}

// gitMovesSettings: a bare repository, or one with core.worktree set; Git moves those settings itself when it turns the
// extension on, so MACH leaves that to Git.
func gitMovesSettings(ctx context.Context, project string) bool {
	return out(ctx, project, "config", "--type=bool", "--get", "core.bare") == "true" || out(ctx, project, "config", "--get", "core.worktree") != ""
}

// TurnOnSetting turns per-worktree settings on. "" when they are on (already, or now) or when it is Git's to do; otherwise
// what Git said, which is what a sandbox protecting the repository's settings produces.
func TurnOnSetting(ctx context.Context, project string) string {
	if SettingOn(ctx, project) || gitMovesSettings(ctx, project) {
		return ""
	}
	res := git(ctx, project, "config", Setting, "true")
	if res.OK() && SettingOn(ctx, project) {
		return ""
	}
	return said(res)
}

// settingHint is what to do when Git could make neither a worktree nor a clone. The setting is named only while it is
// off; when it is on it is not the cause, and the hint says what Git was refused and what to allow instead.
func settingHint(ctx context.Context, project string) string {
	if SettingOn(ctx, project) {
		return alreadyOn + ", then run this again."
	}
	return neitherHint
}

func registered(ctx context.Context, project, repo string) bool {
	target := resolved(repo)
	for _, line := range strings.Split(git(ctx, project, "worktree", "list", "--porcelain").Stdout, "\n") {
		if path, ok := strings.CutPrefix(line, "worktree "); ok && (path == target || path == repo) {
			return true
		}
	}
	return false
}

// undo removes what a failed attempt made: the worktree's registration and its folder, at each place it may be (where
// Git made it, and where it was moved to), and a branch it created. It returns what could not be removed.
func undo(ctx context.Context, project, branch string, madeBranch bool, places ...string) []string {
	var left []string
	for i, repo := range places {
		if slices.Contains(places[:i], repo) {
			continue
		}
		if registered(ctx, project, repo) {
			if res := git(ctx, project, "worktree", "remove", "--force", "--force", repo); !res.OK() && registered(ctx, project, repo) {
				left = append(left, fmt.Sprintf("the worktree %s (%s)", repo, said(res)))
			}
		}
		if present(repo) {
			_ = os.RemoveAll(repo)
			if present(repo) {
				left = append(left, "the folder "+repo)
			}
		}
	}
	if madeBranch && branch != "" && hasBranch(ctx, project, branch) {
		if res := git(ctx, project, "branch", "-D", branch); !res.OK() {
			left = append(left, fmt.Sprintf("the branch %s (%s)", branch, said(res)))
		}
	}
	return left
}

// recordName is the name Git's own record of the worktree at repo is given (.git/worktrees/<name>), or "" to leave the
// naming to Git. Git names the record after the folder's last name, and every ticket's checkout is <ticket>/repo (a lane's
// <ticket>/lanes/<lane>/repo), so the record "repo" went from one ticket to the next. Under a sandbox, a path one ticket
// was worked in stays protected, and a later ticket's cleanup was then refused the record it had been given. So a ticket's
// record is <ticket>-repo and a lane's <ticket>-lane-<lane>. The ticket comes first because Git drops ".lock" from the end
// of a name and a ticket's id may end in it; no two tickets or lanes get the same name. Any other folder (doctor's
// throwaway one) has a name of its own already, and is made beside itself and moved all the same, so that the doctor's
// workspace is made exactly as a ticket's is.
func recordName(repo string) string {
	if base := filepath.Base(repo); base != "repo" {
		if base == "." || base == string(filepath.Separator) {
			return ""
		}
		return base + "-made"
	}
	holder := filepath.Dir(repo)
	if lanes := filepath.Dir(holder); filepath.Base(lanes) == "lanes" && filepath.Base(filepath.Dir(lanes)) != "worktrees" {
		return filepath.Base(filepath.Dir(lanes)) + "-lane-" + filepath.Base(holder)
	}
	return filepath.Base(holder) + "-repo"
}

func checkCanMake(ctx context.Context, project, repo string) error {
	if problem := VersionProblem(GitVersion(ctx, project)); problem != "" {
		return &Error{Message: problem + " Nothing was made. Install a newer Git, then run this again; /mach doctor checks it.", Step: "version"}
	}
	if present(repo) {
		return &Error{Message: repo + " already exists, so Git cannot make the workspace there. Nothing was changed. " +
			"Move that folder aside (or finish its ticket with cleanup), then run this again.", Step: "exists"}
	}
	return nil
}

func badStart(start string) error {
	if strings.HasPrefix(start, "-") {
		return &Error{Message: fmt.Sprintf("'%s' is not a commit to make the workspace from. Nothing was made.", start)}
	}
	return nil
}

// Create makes a worktree at repo on branch, the sparse way. A branch that does not exist yet is made from start (from HEAD
// when start is ""); one that exists is used at its own tip, whatever start says, which is how a lane's worktree is made
// again on the work it already committed. With branch "" the worktree is detached at start or HEAD. project may be the
// project's own folder or any of its worktrees. On any failure everything it made is removed and an *Error says what Git
// said and what to do.
func Create(ctx context.Context, project, repo, branch, start string) error {
	if err := checkCanMake(ctx, project, repo); err != nil {
		return err
	}
	if refused := TurnOnSetting(ctx, project); refused != "" {
		return &Error{Message: fmt.Sprintf("A ticket's workspace needs one Git setting in this repository (%s), and it could not be turned on from "+
			"here: Git said: %s. This happens when Claude Code runs in a sandbox, which protects the repository's Git "+
			"settings. Nothing was made. To keep worktrees (workspace.isolation 'worktree'), run this once in the project, in a "+
			"terminal outside Claude Code: %s (running MACH's installer again does the same), then run this again.", Setting, refused, TurnOn),
			Step: "setting", Said: refused}
	}
	if err := badStart(start); err != nil {
		return err
	}
	// `git worktree add` cannot be told the record's name, so the worktree is made in a folder beside repo that has that
	// name, then moved to repo with Git, which keeps the record's name. It is moved before anything is checked out.
	made := repo
	if name := recordName(repo); name != "" {
		made = filepath.Join(filepath.Dir(repo), name)
		// Only an attempt that was cut short leaves anything there, and it would stop every later one.
		if present(made) || registered(ctx, project, made) {
			undo(ctx, project, "", false, made)
			git(ctx, project, "worktree", "prune")
		}
	}
	madeBranch := false
	var add []string
	switch {
	case branch == "":
		add = []string{"worktree", "add", "--no-checkout", "--detach", made, cmp(start, "HEAD")}
	case hasBranch(ctx, project, branch):
		add = []string{"worktree", "add", "--no-checkout", made, branch}
	default:
		add = []string{"worktree", "add", "--no-checkout", "-b", branch, made}
		if start != "" {
			add = append(add, start)
		}
		madeBranch = true
	}
	type step struct {
		args        []string
		dir         string
		label, step string
	}
	if made != repo {
		// Locked until it is in place: Git renames the folder before it rewrites the record, and a `git worktree prune`
		// run for another ticket in that moment would take an unlocked record for a dead one and delete it.
		add = append([]string{"worktree", "add", "--lock"}, add[2:]...)
	}
	steps := []step{{add, project, "git worktree add", "add"}}
	if made != repo {
		// A step of its own: Git's words for a move are not its words for an add, so only a refusal it names plainly
		// counts as a sandbox's (RefusedBySandbox).
		steps = append(steps,
			step{[]string{"worktree", "move", "--force", "--force", made, repo}, project, "git worktree move", "move"},
			step{[]string{"worktree", "unlock", repo}, project, "git worktree unlock", "move"})
	}
	steps = append(steps,
		step{append([]string{"sparse-checkout", "set", "--no-cone"}, Patterns...), repo, "git sparse-checkout set", "sparse"},
		step{[]string{"reset", "-q", "--hard", "HEAD"}, repo, "git reset --hard", "reset"})
	for _, s := range steps {
		res := git(ctx, s.dir, s.args...)
		if res.OK() {
			continue
		}
		tail := " Nothing was left behind."
		if left := undo(ctx, project, branch, madeBranch, made, repo); len(left) > 0 {
			tail = " These could not be removed and need a person: " + strings.Join(left, "; ") + "."
		}
		if fix := WorktreesFolderFix(ctx, project); fix != "" && s.step == "add" {
			return &Error{Message: fmt.Sprintf("Git could not make the ticket's workspace: %s said: %s.%s %s", s.label, said(res), tail, fix),
				Step: s.step, Said: said(res)}
		}
		return &Error{Message: fmt.Sprintf("Git could not make the ticket's workspace: %s said: %s.%s "+
			"Fix what Git reports (run /mach doctor: it makes a throwaway workspace the same way), then run this again.", s.label, said(res), tail),
			Step: s.step, Said: said(res)}
	}
	return nil
}

func cmp(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// ---------------------------------------------------------------- worktree or clone

// IsolationSetting is workspace.isolation: "auto" (the default, and for a value MACH does not know), "worktree" or "clone".
func IsolationSetting(project string) string {
	c, err := config.Load(project)
	if err != nil {
		return Auto
	}
	switch c.Workspace.Isolation {
	case Worktree, Clone:
		return c.Workspace.Isolation
	}
	return Auto
}

// Memory is what this machine remembers about making a ticket's checkout in a project: .factory/local/workspace.json.
type Memory struct {
	Checkout string     `json:"checkout"` // "clone"
	Why      string     `json:"why"`
	GitSaid  string     `json:"git_said"`
	At       string     `json:"at"`
	Rest     store.Rest `json:"-"`
}

func memoryPath(project string) string { return store.In(project).Local("workspace.json") }

// Remembered is what this machine remembers (that Git cannot make a worktree here), or nil.
func Remembered(project string) *Memory {
	var m Memory
	if store.Read(memoryPath(project), &m) != nil || m.Checkout != Clone {
		return nil
	}
	return &m
}

// Remember records for this machine that Git cannot make a worktree here. .factory/local is never shared; a failure to
// write it only means the next ticket tries a worktree first again.
func Remember(project, gitSaid string, now time.Time) {
	path := memoryPath(project)
	if isLink(filepath.Dir(path)) || isLink(filepath.Dir(filepath.Dir(path))) {
		return
	}
	_ = store.Write(path, Memory{Checkout: Clone, GitSaid: gitSaid, At: store.Stamp(now),
		Why: "Git could not make a worktree in this repository: a sandbox protecting the repository's Git folders."})
}

// Forget clears what this machine remembers, so "auto" tries a worktree first again.
func Forget(project string) { _ = os.Remove(memoryPath(project)) }

// RefusedBySandbox reports whether a failure to make a worktree is Git being refused its own admin folders or settings.
// Only the setting step, the `git worktree add` step and the move into place can be; for the first two Git's words
// decide, and when they say neither way it counts as refused. A move counts only when Git's words say it was refused.
func RefusedBySandbox(err error) bool {
	var e *Error
	if !errors.As(err, &e) || e.Step != "setting" && e.Step != "add" && e.Step != "move" {
		return false
	}
	words := strings.ToLower(e.Said)
	for _, w := range refusedWords {
		if strings.Contains(words, w) {
			return true
		}
	}
	if e.Step == "move" {
		return false
	}
	for _, w := range realWords {
		if strings.Contains(words, w) {
			return false
		}
	}
	return true
}

// Notice is the sentence a person reads, once per machine, when MACH keeps tickets in clones because Git refused a worktree.
func Notice(gitSaid string) string {
	return "Git could not make a worktree here (" + gitSaid + "), which is what a sandbox protecting the repository's Git folders produces, " +
		"so MACH keeps each ticket's work in its own clone under .factory/worktrees instead. Nothing else changes. " +
		"To choose yourself, set " + Isolation + " in .factory/config.json."
}

// Made is how a ticket's checkout was made.
type Made struct {
	Checkout string `json:"checkout"`         // "worktree" or "clone": what the ticket's record keeps
	Notice   string `json:"notice,omitempty"` // for a person, when "auto" fell back to a clone just now
}

// CreateCheckout makes a ticket's checkout at repo the way workspace.isolation says. Branch and start are as Create takes
// them. On failure nothing is left behind, as Create.
func CreateCheckout(ctx context.Context, project, repo, branch, start string, now time.Time) (Made, error) {
	choice := IsolationSetting(project)
	wrap := func(err error, message string) error {
		var e *Error
		if errors.As(err, &e) {
			return &Error{Message: message, Step: e.Step, Said: e.Said}
		}
		return err
	}
	if choice == Clone {
		if err := CreateClone(ctx, project, repo, branch, start); err != nil {
			return Made{}, wrap(err, err.Error()+" "+WorktreeHint)
		}
		return Made{Checkout: Clone}, nil
	}
	if choice == Auto && Remembered(project) != nil {
		cloneErr := CreateClone(ctx, project, repo, branch, start)
		if cloneErr == nil {
			return Made{Checkout: Clone}, nil
		}
		// What this machine remembered no longer holds (a sandbox that refuses a new repository's .git/config refuses every
		// clone): a worktree is tried, and when it works the memory is cleared.
		if err := Create(ctx, project, repo, branch, start); err != nil {
			return Made{}, wrap(err, cloneErr.Error()+" A worktree could not be made either: "+err.Error())
		}
		Forget(project)
		return Made{Checkout: Worktree}, nil
	}
	err := Create(ctx, project, repo, branch, start)
	if err == nil {
		return Made{Checkout: Worktree}, nil
	}
	if !RefusedBySandbox(err) {
		return Made{}, err
	}
	if choice == Worktree {
		return Made{}, wrap(err, err.Error()+" "+CloneHint)
	}
	gitSaid := err.(*Error).Said
	if gitSaid == "" {
		gitSaid = "it gave no reason"
	}
	if cerr := CreateClone(ctx, project, repo, branch, start); cerr != nil {
		return Made{}, wrap(cerr, fmt.Sprintf("Git could not make a worktree here (%s), and a clone could not be made either: %s %s",
			gitSaid, cerr, settingHint(ctx, project)))
	}
	Remember(project, gitSaid, now)
	return Made{Checkout: Clone, Notice: Notice(gitSaid)}, nil
}

var secretInURL = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*://[^/@]*:[^/@]*@`)

// projectOrigin is the project's origin addresses for the clone's own origin, so its names (origin/<main>) read as in the
// project. An address with a password in it is never copied. MACH never fetches or pushes the real remote from a clone:
// the project does, with its own transport settings.
func projectOrigin(ctx context.Context, project string) (url, push string) {
	url = out(ctx, project, "config", "--get", "remote.origin.url")
	push = out(ctx, project, "config", "--get", "remote.origin.pushurl")
	if secretInURL.MatchString(url) {
		url = ""
	}
	if url == "" || secretInURL.MatchString(push) {
		push = ""
	}
	return url, push
}

// keepOut copies the project's own exclude file (where MACH's files are kept out of Git) into a new clone, which does not
// share it as a worktree does. Best effort: a clone without it still works.
func keepOut(ctx context.Context, project, repo string) {
	rel := out(ctx, project, "rev-parse", "--git-path", "info/exclude")
	if rel == "" {
		return
	}
	if !filepath.IsAbs(rel) {
		rel = filepath.Join(project, rel)
	}
	data, err := os.ReadFile(rel)
	if err != nil {
		return
	}
	_ = store.WriteFile(filepath.Join(repo, ".git", "info", "exclude"), data, 0o644)
}

// CreateClone makes the ticket's checkout at repo as a plain local clone of the project (never --shared), the sparse way,
// on branch: at the project's branch when it has one, else made from start or the project's own HEAD; detached when branch
// is "". The project then holds the branch too (SyncOut). On any failure the folder is removed; nothing is ever written to
// the project's .git but the branch itself.
func CreateClone(ctx context.Context, project, repo, branch, start string) error {
	if err := checkCanMake(ctx, project, repo); err != nil {
		return err
	}
	if err := badStart(start); err != nil {
		return err
	}
	var at string
	isNew := true
	if branch != "" && hasBranch(ctx, project, branch) {
		at, isNew = out(ctx, project, "rev-parse", "--verify", "-q", "refs/heads/"+branch+"^{commit}"), false
	} else {
		at = out(ctx, project, "rev-parse", "--verify", "-q", cmp(start, "HEAD")+"^{commit}")
	}
	if at == "" {
		return &Error{Message: fmt.Sprintf("'%s' is not a commit in the project, so the workspace cannot be made from it. Nothing was made.", cmp(start, "HEAD"))}
	}
	url, push := projectOrigin(ctx, project)
	if err := os.MkdirAll(filepath.Dir(repo), 0o755); err != nil {
		return &Error{Message: "MACH could not make the folder for the ticket's clone: " + err.Error() + ".", Step: "clone", Said: err.Error()}
	}
	type step struct {
		args  []string
		dir   string
		label string
	}
	// --template=: nothing is copied from Git's template folder, so the clone has no .git/hooks. A sandbox refuses writes to
	// any .git/hooks, a new clone's included; MACH uses no hook in a ticket's checkout.
	steps := []step{{[]string{"clone", "--quiet", "--no-checkout", "--template=", "--origin", ProjectRemote, "--", resolved(project), repo}, project, "git clone"}}
	if url != "" {
		steps = append(steps, step{[]string{"remote", "add", "origin", url}, repo, "git remote add origin"})
		if push != "" {
			steps = append(steps, step{[]string{"config", "remote.origin.pushurl", push}, repo, "git config remote.origin.pushurl"})
		}
	}
	// How commits are made, when the project says it only in its own settings; nothing else is copied.
	for _, key := range []string{"user.name", "user.email", "commit.gpgsign"} {
		if value := out(ctx, project, "config", "--local", "--get", key); value != "" {
			steps = append(steps, step{[]string{"config", key, value}, repo, "git config " + key})
		}
	}
	steps = append(steps, step{append([]string{"sparse-checkout", "set", "--no-cone"}, Patterns...), repo, "git sparse-checkout set"})
	switch {
	case branch == "":
		steps = append(steps, step{[]string{"checkout", "-q", "--detach", at}, repo, "git checkout"})
	case isNew:
		steps = append(steps, step{[]string{"checkout", "-q", "-b", branch, at}, repo, "git checkout"})
	default:
		steps = append(steps, step{[]string{"checkout", "-q", "-B", branch, at}, repo, "git checkout"})
	}
	for _, s := range steps {
		res := git(ctx, s.dir, s.args...)
		if res.OK() {
			continue
		}
		_ = os.RemoveAll(repo)
		tail := " Nothing was left behind."
		if present(repo) {
			tail = " The folder " + repo + " could not be removed and needs a person."
		}
		fix := "Fix what Git reports, then run this again."
		if strings.Contains(strings.ToLower(said(res)), "could not lock config file") {
			fix = "A sandbox that protects every repository's .git/config refuses a new clone its own settings, so a clone cannot be made " +
				"while that sandbox is on: a worktree is the way here."
		}
		return &Error{Message: fmt.Sprintf("Git could not make the ticket's clone: %s said: %s.%s %s", s.label, said(res), tail, fix),
			Step: "clone", Said: said(res)}
	}
	keepOut(ctx, project, repo)
	err := SyncIn(ctx, project, repo, nil)
	if err == nil && branch != "" {
		err = SyncOut(ctx, project, repo, branch)
	}
	if err != nil {
		_ = os.RemoveAll(repo)
		if isNew && branch != "" && out(ctx, project, "rev-parse", "--verify", "-q", "refs/heads/"+branch) == at {
			git(ctx, project, "branch", "-D", branch)
		}
		var e *Error
		errors.As(err, &e)
		return &Error{Message: err.Error() + " The clone was removed again; nothing was left behind.", Step: "clone", Said: e.Said}
	}
	return nil
}

// IsClone reports whether a ticket's checkout is a clone: its .git is a folder (a worktree's is a file).
func IsClone(repo string) bool { return isDir(filepath.Join(repo, ".git")) }

// CheckoutOf is how a ticket's checkout was made, from the two fields of its record: "worktree" or "clone", and "" when
// it has no checkout of its own (isolation is not "worktree"). A ticket opened before checkout was recorded is a worktree.
func CheckoutOf(isolation, checkout string) string {
	if isolation != Worktree {
		return ""
	}
	if checkout == Clone {
		return Clone
	}
	return Worktree
}

// GitHome is where the Git that holds a ticket's branch, its lane branches and its lanes' worktrees runs: the clone itself
// for a clone, the project for a worktree (whose refs are the project's).
func GitHome(project, repo string) string {
	if IsClone(repo) {
		return repo
	}
	return project
}

// Checkout is one checkout of the project.
type Checkout struct {
	Path     string `json:"path"`
	Branch   string `json:"branch"`   // "" when detached
	Checkout string `json:"checkout"` // "main", "worktree" or "clone"
}

// List is every checkout of the project: Git's worktrees (the project's own folder first) and the clones under
// .factory/worktrees/*/repo.
func List(ctx context.Context, project string) []Checkout {
	var found []Checkout
	var path, branch string
	inEntry := false
	lines := strings.Split(git(ctx, project, "worktree", "list", "--porcelain").Stdout, "\n")
	for _, line := range append(lines, "") {
		switch {
		case strings.HasPrefix(line, "worktree "):
			path, branch, inEntry = strings.TrimPrefix(line, "worktree "), "", true
		case strings.HasPrefix(line, "branch refs/heads/"):
			branch = strings.TrimPrefix(line, "branch refs/heads/")
		case strings.TrimSpace(line) == "" && inEntry:
			kind := Worktree
			if len(found) == 0 {
				kind = Main
			}
			found = append(found, Checkout{Path: path, Branch: branch, Checkout: kind})
			inEntry = false
		}
	}
	repos, _ := filepath.Glob(filepath.Join(store.In(project).Tickets(), "*", "repo"))
	for _, repo := range repos { // Glob's answer is sorted
		if isLink(repo) || !IsClone(repo) {
			continue
		}
		found = append(found, Checkout{Path: resolved(repo), Branch: out(ctx, repo, "symbolic-ref", "-q", "--short", "HEAD"), Checkout: Clone})
	}
	return found
}

// Remove removes a ticket's checkout: a clone's folder is deleted; a worktree is removed with Git, and Git's stale record
// dropped. An error says what stopped it.
func Remove(ctx context.Context, project, repo string) error {
	if IsClone(repo) {
		_ = os.RemoveAll(repo)
		if present(repo) {
			return fmt.Errorf("the folder %s could not be deleted", repo)
		}
		return nil
	}
	if present(repo) {
		if res := git(ctx, project, "worktree", "remove", "--force", "--force", repo); !res.OK() || present(repo) {
			return fmt.Errorf("git could not remove the worktree %s: %s", repo, said(res))
		}
	}
	git(ctx, project, "worktree", "prune")
	return nil
}

// ---------------------------------------------------------------- keeping a clone in line

func ticketOf(repo string) string { return filepath.Base(filepath.Dir(repo)) }

func fetch(ctx context.Context, dir, source string, refspecs []string, what string, prune bool) error {
	args := []string{"fetch", "--quiet", "--no-tags", "--no-write-fetch-head"}
	if prune {
		args = append(args, "--prune")
	}
	args = append(append(args, "--", resolved(source)), refspecs...)
	if res := git(ctx, dir, args...); !res.OK() {
		return &Error{Message: fmt.Sprintf("MACH could not %s: Git said: %s. Nothing else was changed; run the step again, and if Git says the "+
			"same, fix what it reports.", what, said(res)), Step: "sync", Said: said(res)}
	}
	return nil
}

// SyncIn: a clone takes what the stations read from the project, so the same names resolve in it as in a worktree: every
// branch of the project but the ones the clone has checked out and this ticket's lane branches, origin's branches as the
// project last fetched them, every ref under refs/mach/, and the commit of the project's own folder. refs adds other
// remote-tracking refs of the project by full name (refs/remotes/<remote>/<branch>). Nothing for a worktree.
func SyncIn(ctx context.Context, project, repo string, refs []string) error {
	if !IsClone(repo) {
		return nil
	}
	ticket := ticketOf(repo)
	refspecs := []string{"+refs/heads/*:refs/heads/*"}
	seen := map[string]bool{}
	for _, line := range strings.Split(git(ctx, repo, "worktree", "list", "--porcelain").Stdout, "\n") {
		if name, ok := strings.CutPrefix(line, "branch refs/heads/"); ok && !seen[name] {
			seen[name] = true
			refspecs = append(refspecs, "^refs/heads/"+name)
		}
	}
	refspecs = append(refspecs, "^refs/heads/mach-lane/"+ticket+"/*", "+refs/remotes/origin/*:refs/remotes/origin/*", "+refs/mach/*:refs/mach/*")
	for _, ref := range refs {
		if strings.HasPrefix(ref, "refs/remotes/") && !strings.HasPrefix(ref, "refs/remotes/origin/") && !strings.Contains(ref, "..") &&
			!strings.ContainsAny(ref, " ~^:?*[\\") {
			refspecs = append(refspecs, "+"+ref+":"+ref)
		}
	}
	if err := fetch(ctx, repo, project, refspecs, "bring the project's main branch and MACH's refs into the ticket's clone", false); err != nil {
		return err
	}
	head := out(ctx, project, "rev-parse", "--verify", "-q", "HEAD^{commit}")
	if head != "" && !git(ctx, repo, "cat-file", "-e", head+"^{commit}").OK() {
		// A detached project's own folder: its commit is on no branch, so it is fetched by name.
		if res := git(ctx, repo, "fetch", "--quiet", "--no-tags", "--", resolved(project), "HEAD"); !res.OK() {
			return &Error{Message: "MACH could not bring the commit in the project's own folder into the ticket's clone: Git said: " + said(res) + ".",
				Step: "sync", Said: said(res)}
		}
	}
	return nil
}

// SyncOut: the project takes the ticket's branch from its clone (as the clone has it), its lane branches
// (mach-lane/<ticket>/, a lane the clone no longer has dropped too) and its refs under refs/mach/<kind>/<ticket>/. Only
// objects and refs are written in the project's .git. branch "" is the branch the clone has checked out. Nothing for a
// worktree.
func SyncOut(ctx context.Context, project, repo, branch string) error {
	if !IsClone(repo) {
		return nil
	}
	ticket := ticketOf(repo)
	if branch == "" {
		branch = out(ctx, repo, "symbolic-ref", "-q", "--short", "HEAD")
	}
	var refspecs []string
	if branch != "" && hasBranch(ctx, repo, branch) {
		refspecs = append(refspecs, "+refs/heads/"+branch+":refs/heads/"+branch)
	}
	for _, kind := range []string{"replan", "lane-files", "lanes-set-aside", "cell-files"} {
		refspecs = append(refspecs, fmt.Sprintf("+refs/mach/%s/%s/*:refs/mach/%s/%s/*", kind, ticket, kind, ticket))
	}
	what := "bring the ticket's branch from its clone into the project"
	if branch != "" {
		what = "bring the ticket's branch " + branch + " from its clone into the project"
	}
	if err := fetch(ctx, project, repo, refspecs, what, false); err != nil {
		return err
	}
	return fetch(ctx, project, repo, []string{fmt.Sprintf("+refs/heads/mach-lane/%s/*:refs/heads/mach-lane/%s/*", ticket, ticket)},
		"bring the ticket's lane branches from its clone into the project", true)
}

// Ticket is what this package needs to know of a ticket, from its record.
type Ticket struct {
	ID       string
	Branch   string
	Checkout string // CheckoutOf the record: "worktree", "clone", or "" when it has no checkout of its own
	Merged   bool   // a merged ticket needs no checkout (cleanup works without one)
	// Recheckout, when set, is called when Restore made the checkout again as a different kind than Checkout, so the
	// ticket's record can say so.
	Recheckout func(checkout string) error
}

// Restored is a checkout made again by Restore.
type Restored struct {
	Made
	Said string `json:"said"` // for a person
}

// Restore makes a ticket's checkout again when its folder is gone: the ticket has a checkout of its own, its folder is not
// there, and the project still holds its branch. The checkout is made on that branch at its own tip, the way
// workspace.isolation says, so nothing committed is lost or redone; Git's stale record of the old worktree is dropped
// first where Git allows it. nil when there was nothing to do.
func Restore(ctx context.Context, project string, t Ticket, now time.Time) (*Restored, error) {
	if t.ID == "" || t.Checkout == "" || t.Merged {
		return nil, nil
	}
	repo := store.In(project).Ticket(t.ID, "repo")
	if present(repo) || t.Branch == "" || !hasBranch(ctx, project, t.Branch) {
		return nil, nil
	}
	git(ctx, project, "worktree", "prune")
	made, err := CreateCheckout(ctx, project, repo, t.Branch, "", now)
	if err != nil {
		return nil, err
	}
	if made.Checkout != t.Checkout && t.Recheckout != nil {
		if err := t.Recheckout(made.Checkout); err != nil {
			return nil, fmt.Errorf("recording that %s's checkout is now a %s: %w", t.ID, made.Checkout, err)
		}
	}
	r := &Restored{Made: made, Said: "The ticket's checkout folder was missing, so MACH made it again on the branch " + t.Branch + " at its last commit."}
	if made.Checkout == Clone {
		r.Said = strings.TrimSuffix(r.Said, ".") + ", as a clone."
	}
	return r, nil
}

// Settle keeps a ticket's clone in line around one station step: before the step the project takes the ticket's branch
// and the clone takes main and the shared refs (SyncOut, then SyncIn); after it the project takes what the step committed
// (SyncOut). Before a step a checkout folder that is gone is made again first, unless restoring is false (cleanup, which
// removes it). Nothing for a worktree.
func Settle(ctx context.Context, project string, t Ticket, before, restoring bool, now time.Time) error {
	if t.ID == "" {
		return nil
	}
	if before && restoring {
		r, err := Restore(ctx, project, t, now)
		if err != nil {
			return err
		}
		if r != nil {
			t.Checkout = r.Checkout
		}
	}
	repo := store.In(project).Ticket(t.ID, "repo")
	if t.Checkout != Clone || isLink(repo) || !IsClone(repo) {
		return nil
	}
	if err := SyncOut(ctx, project, repo, t.Branch); err != nil {
		return err
	}
	if before {
		return SyncIn(ctx, project, repo, nil)
	}
	return nil
}

// Around runs one station step with Settle before and after it. A failed sync before the step stops it, and one after a
// step that went through fails it, both as a refusal under SyncFailed; one after a step that itself failed is said to
// warn, so the step's own error is what the caller sees.
func Around(ctx context.Context, project string, t Ticket, restoring bool, now time.Time, warn func(string), step func() error) error {
	if err := Settle(ctx, project, t, true, restoring, now); err != nil {
		return syncRefusal(err)
	}
	stepErr := step()
	if err := Settle(ctx, project, t, false, false, now); err != nil {
		if stepErr == nil {
			return syncRefusal(err)
		}
		if warn != nil {
			warn("warning: " + err.Error())
		}
	}
	return stepErr
}

func syncRefusal(err error) error {
	var e *Error
	if !errors.As(err, &e) {
		return err
	}
	return refusal.New(SyncFailed, e.Message)
}
