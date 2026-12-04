// Package workspace is skills/intent/scripts/workspace.py: a ticket's workspace, the cell's sparse Git worktree (or a sparse
// local clone, by workspace.isolation), made so that it never holds Claude Code's configuration (.claude/, .mcp.json).
// Every Git command is run as the Python runs it: the same argv, cwd and environment, and its output read as text=True
// reads it (universal newlines).
//
// Python's None for an optional string (a branch, a start, a step, Git's words) is "" here.
package workspace

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"mach/station/internal/pyjson"
)

// MinGit is MIN_GIT: (2, 36).
var MinGit = [2]int{2, 36}

const (
	LeftOut       = "the .claude folder and .mcp.json"
	Setting       = "extensions.worktreeConfig"
	TurnOn        = "git config " + Setting + " true"
	Isolation     = "workspace.isolation"
	ProjectRemote = "mach-project"
	CloneHint     = `Or set ` + Isolation + ` to "clone" in .factory/config.json, and MACH keeps each ticket's work in its own clone ` +
		"under .factory/worktrees instead, which needs neither."
	WorktreeHint = `A sandbox that protects Git's settings file refuses every new clone its own .git/config. Set ` + Isolation + ` to "auto" or ` +
		`"worktree" in .factory/config.json: a Git worktree needs no such write.`
	NeitherHint = "Run this once in the project, in a terminal outside Claude Code: " + TurnOn + " (running MACH's installer again does the same). " +
		"A worktree then needs no write the sandbox refuses."
	AlreadyOn = Setting + " is already on in this repository, so turning it on would change nothing. Git itself was refused a write it " +
		"needs, in its own words above: let Git write in this repository's .git/worktrees folder and under .factory/worktrees (a " +
		"sandbox that protects the repository's Git folders refuses those; allow them in Claude Code's sandbox settings)"
)

var (
	Patterns   = []string{"/*", "!.claude/", "!.mcp.json"}
	Choices    = []string{"auto", "worktree", "clone"}
	Remembered = []string{".factory", "local", "workspace.json"}
	// RefusedWords: what Git says when it cannot write its own admin folders or settings.
	RefusedWords = []string{"operation not permitted", "permission denied", "could not create", "could not lock config file", "unable to",
		"read-only file system"}
	// RealWords: what Git says for a real problem a clone would not fix.
	RealWords = []string{"already checked out", "already exists", "already used by worktree", "invalid reference", "not a valid", "is not a commit"}
)

// WorkspaceError is a workspace that could not be made. Step is the step that failed ("version", "exists", "setting", "add",
// "sparse", "reset", "clone", "sync"; "" for None) and Said Git's words ("" for None).
type WorkspaceError struct {
	Message string
	Step    string
	Said    string
}

func (e *WorkspaceError) Error() string { return e.Message }

// Result is subprocess.CompletedProcess for a Git run with capture_output=True, text=True.
type Result struct {
	Args       []string
	ReturnCode int
	Stdout     string
	Stderr     string
	// OSError is set (and ReturnCode is 1) when Python's subprocess.run would have raised OSError: the command or its folder
	// could not be found. It holds str(exc).
	OSError string
}

// run runs a command as subprocess.run(argv, cwd=cwd, capture_output=True, text=True[, timeout]) does. The environment is the
// process's own, passed explicitly so Go adds no PWD of its own. A timeout is reported as an error.
func run(argv []string, cwd string, timeout time.Duration) (Result, error) {
	ctx := context.Background()
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Dir = cwd
	cmd.Env = pyjson.Environ()
	var stdout, stderr strings.Builder
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	result := Result{Args: append([]string(nil), argv...), Stdout: universalNewlines(stdout.String()), Stderr: universalNewlines(stderr.String())}
	if err == nil {
		return result, nil
	}
	if ctx.Err() != nil {
		return result, ctx.Err()
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		result.ReturnCode = exit.ExitCode()
		if status, ok := exit.Sys().(syscall.WaitStatus); ok && status.Signaled() { // Python reports -signal
			result.ReturnCode = -int(status.Signal())
		}
		return result, nil
	}
	// The command could not be started: Python raises FileNotFoundError naming the folder (when it is missing) or the program.
	missing := argv[0]
	if cwd != "" {
		if _, statErr := os.Stat(cwd); statErr != nil {
			missing = cwd
		}
	}
	result.ReturnCode = 1
	result.OSError = fmt.Sprintf("[Errno 2] No such file or directory: '%s'", missing)
	result.Stderr = result.OSError
	return result, nil
}

// Git is git(args, cwd): subprocess.run(["git", *args], cwd=str(cwd), capture_output=True, text=True).
func Git(args []string, cwd string) Result {
	r, _ := run(append([]string{"git"}, args...), cwd, 0)
	return r
}

// Protected is whether a path, relative to the repository, is one a cell never holds: anything in a `.claude` folder, at any
// depth, and any file named `.mcp.json`.
func Protected(name string) bool {
	text := strings.ReplaceAll(strings.Trim(pyStrip(name), "`"), "\\", "/")
	for strings.HasPrefix(text, "./") {
		text = text[2:]
	}
	var parts []string
	for _, part := range strings.Split(text, "/") {
		if part != "" {
			parts = append(parts, part)
		}
	}
	if len(parts) == 0 {
		return false
	}
	for _, part := range parts {
		if part == ".claude" {
			return true
		}
	}
	return parts[len(parts)-1] == ".mcp.json"
}

var versionPattern = regexp.MustCompile(`(\d+)\.(\d+)(?:\.(\d+))?`)

// GitVersion is Git's version as (major, minor, patch), or nil when Git cannot be run or does not say.
func GitVersion(cwd string) []int {
	done, err := run([]string{"git", "--version"}, cwd, 10*time.Second)
	if err != nil || done.OSError != "" {
		return nil
	}
	found := versionPattern.FindStringSubmatch(done.Stdout)
	if done.ReturnCode != 0 || found == nil {
		return nil
	}
	major, _ := strconv.Atoi(found[1])
	minor, _ := strconv.Atoi(found[2])
	patch := 0
	if found[3] != "" {
		patch, _ = strconv.Atoi(found[3])
	}
	return []int{major, minor, patch}
}

func VersionText(version []int) string {
	if version == nil {
		return "unknown"
	}
	parts := make([]string, len(version))
	for i, part := range version {
		parts[i] = strconv.Itoa(part)
	}
	return strings.Join(parts, ".")
}

// VersionProblem is "" when this Git can make a cell; otherwise the sentence that says why not.
func VersionProblem(version []int) string {
	wanted := fmt.Sprintf("%d.%d", MinGit[0], MinGit[1])
	if version == nil {
		return fmt.Sprintf("MACH could not read Git's version, and a ticket's workspace needs Git %s or later.", wanted)
	}
	if version[0] < MinGit[0] || (version[0] == MinGit[0] && version[1] < MinGit[1]) {
		return fmt.Sprintf("A ticket's workspace needs Git %s or later; this is Git %s.", wanted, VersionText(version))
	}
	return ""
}

// said is _said: Git's error lines (or all its lines), at most 600 characters, or the exit status.
func said(done Result) string {
	source := done.Stderr
	if source == "" {
		source = done.Stdout
	}
	var lines, errs []string
	for _, line := range pySplitlines(source) {
		if line = pyStrip(line); line != "" {
			lines = append(lines, line)
			low := strings.ToLower(line)
			if strings.HasPrefix(low, "fatal:") || strings.HasPrefix(low, "error:") {
				errs = append(errs, line)
			}
		}
	}
	if len(errs) == 0 {
		errs = lines
	}
	text := runePrefix(strings.Join(errs, " "), 600)
	if text == "" {
		return fmt.Sprintf("exit status %d", done.ReturnCode)
	}
	return text
}

func registered(project, repo string) bool {
	target := repo
	if exists(repo) {
		target = resolve(repo)
	}
	for _, line := range pySplitlines(Git([]string{"worktree", "list", "--porcelain"}, project).Stdout) {
		if strings.HasPrefix(line, "worktree ") {
			path := line[len("worktree "):]
			if path == target || path == repo {
				return true
			}
		}
	}
	return false
}

// Undo is _undo (exported: build.py calls it for a lane): remove what a failed attempt made, the worktree's registration, its
// folder, and a branch it created. Returns what could not be removed.
func Undo(project, repo, branch string, madeBranch bool) []string {
	left := []string{}
	if registered(project, repo) {
		done := Git([]string{"worktree", "remove", "--force", "--force", repo}, project)
		if done.ReturnCode != 0 && registered(project, repo) {
			left = append(left, fmt.Sprintf("the worktree %s (%s)", repo, said(done)))
		}
	}
	if exists(repo) {
		rmtree(repo)
		if exists(repo) {
			left = append(left, fmt.Sprintf("the folder %s", repo))
		}
	}
	if madeBranch && branch != "" && Git([]string{"show-ref", "--verify", "-q", "refs/heads/" + branch}, project).ReturnCode == 0 {
		done := Git([]string{"branch", "-D", branch}, project)
		if done.ReturnCode != 0 {
			left = append(left, fmt.Sprintf("the branch %s (%s)", branch, said(done)))
		}
	}
	return left
}

// SettingOn is whether the repository already keeps settings per worktree (extensions.worktreeConfig).
func SettingOn(project string) bool {
	return pyStrip(Git([]string{"config", "--type=bool", "--get", Setting}, project).Stdout) == "true"
}

// GitMovesSettings: a bare repository, or one with core.worktree set, where Git moves those settings itself.
func GitMovesSettings(project string) bool {
	return pyStrip(Git([]string{"config", "--type=bool", "--get", "core.bare"}, project).Stdout) == "true" ||
		pyStrip(Git([]string{"config", "--get", "core.worktree"}, project).Stdout) != ""
}

// TurnOnSetting turns per-worktree settings on. "" when they are on (already, or now), or when it is Git's to do; otherwise
// what Git said.
func TurnOnSetting(project string) string {
	if SettingOn(project) || GitMovesSettings(project) {
		return ""
	}
	done := Git([]string{"config", Setting, "true"}, project)
	if done.OSError != "" {
		return done.OSError
	}
	if done.ReturnCode == 0 && SettingOn(project) {
		return ""
	}
	return said(done) // never empty, so Python's `or "the setting did not take"` is never reached
}

// SettingHint is what to do when Git could make neither a worktree nor a clone (then: "then run this again" by default).
func SettingHint(project, then string) string {
	if then == "" {
		then = "then run this again"
	}
	if SettingOn(project) {
		return fmt.Sprintf("%s, %s.", AlreadyOn, then)
	}
	return NeitherHint
}
