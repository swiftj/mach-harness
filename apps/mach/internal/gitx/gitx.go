// Package gitx is how MACH talks to Git: always the git program, never a library, so MACH sees exactly what a person
// at the terminal sees. Every call is made in one folder (a Repo), with prompts off and messages in plain English so
// they can be read by code.
package gitx

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"mach/internal/proc"
)

// Repo is a folder Git commands run in: the project's own folder or a ticket's working copy.
type Repo struct{ Dir string }

func At(dir string) Repo { return Repo{Dir: dir} }

// Failed is a Git command that ran and ended with an error.
type Failed struct {
	Args   []string
	Code   int
	Stderr string
}

func (e *Failed) Error() string {
	return fmt.Sprintf("git %s failed (%d): %s", strings.Join(e.Args, " "), e.Code, strings.TrimSpace(e.Stderr))
}

var env = []string{"GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0", "LC_ALL=C", "LANGUAGE"}

// Timeout is the limit on any one Git command that talks only to the local repository.
const Timeout = 2 * time.Minute

// Run runs git with args and returns how it ended, whatever the exit code. The error is only for Git not being there.
//
// Git deletes its own worktrees folder (.git/worktrees) when the last worktree is removed or pruned, and a sandbox that
// protects a worktree's Git folder then refuses to let Git make it again, so no worktree can be added. The folder is
// therefore put back after every remove and prune, and looked for before every add.
func (r Repo) Run(ctx context.Context, args ...string) (proc.Result, error) {
	if len(args) >= 2 && args[0] == "worktree" {
		switch args[1] {
		case "add":
			r.KeepWorktrees(ctx)
		case "remove", "prune":
			defer r.KeepWorktrees(ctx)
		}
	}
	return r.run(ctx, args...)
}

func (r Repo) run(ctx context.Context, args ...string) (proc.Result, error) {
	return proc.Run(ctx, proc.Cmd{Argv: append([]string{"git"}, args...), Dir: r.Dir, Env: proc.Env(env...), Timeout: Timeout})
}

// WorktreesDir is Git's own folder for this repository's worktrees (.git/worktrees); "" where there is no repository.
func (r Repo) WorktreesDir(ctx context.Context) string {
	res, err := r.run(ctx, "rev-parse", "--git-common-dir")
	out := strings.TrimSpace(res.Stdout)
	if err != nil || !res.OK() || out == "" {
		return ""
	}
	if !filepath.IsAbs(out) {
		out = filepath.Join(r.Dir, out)
	}
	return filepath.Join(filepath.Clean(out), "worktrees")
}

// KeepWorktrees makes Git's worktrees folder when it is missing and reports whether it is there. It changes nothing Git
// reads: an empty folder there means no worktrees.
func (r Repo) KeepWorktrees(ctx context.Context) bool {
	dir := r.WorktreesDir(ctx)
	if dir == "" {
		return false
	}
	return os.MkdirAll(dir, 0o755) == nil
}

// Out is the trimmed standard output of a Git command that must succeed; a *Failed error if it does not.
func (r Repo) Out(ctx context.Context, args ...string) (string, error) {
	res, err := r.Run(ctx, args...)
	if err != nil {
		return "", err
	}
	if !res.OK() {
		return "", &Failed{Args: args, Code: res.Code, Stderr: res.Stderr}
	}
	return strings.TrimSpace(res.Stdout), nil
}

// Raw is Out without the trimming: a file's text exactly as Git holds it (`show <commit>:<path>`).
func (r Repo) Raw(ctx context.Context, args ...string) (string, error) {
	res, err := r.Run(ctx, args...)
	if err != nil {
		return "", err
	}
	if !res.OK() {
		return "", &Failed{Args: args, Code: res.Code, Stderr: res.Stderr}
	}
	return res.Stdout, nil
}

// Bytes is a Git command's standard output exactly as written, bytes and all (a picture's blob, an archive); a
// *Failed error if the command does not succeed. Raw and Out give text, in which bytes that are not UTF-8 become U+FFFD.
func (r Repo) Bytes(ctx context.Context, args ...string) ([]byte, error) {
	res, err := proc.Run(ctx, proc.Cmd{Argv: append([]string{"git"}, args...), Dir: r.Dir, Env: proc.Env(env...), Timeout: Timeout, Bytes: true})
	if err != nil {
		return nil, err
	}
	if !res.OK() {
		return nil, &Failed{Args: args, Code: res.Code, Stderr: res.Stderr}
	}
	return []byte(res.Stdout), nil
}

// Do is Out for a command whose output does not matter.
func (r Repo) Do(ctx context.Context, args ...string) error {
	_, err := r.Out(ctx, args...)
	return err
}

// Lines is Out split into its non-empty lines.
func (r Repo) Lines(ctx context.Context, args ...string) ([]string, error) {
	out, err := r.Out(ctx, args...)
	if err != nil || out == "" {
		return nil, err
	}
	return strings.Split(out, "\n"), nil
}

// Has reports whether a Git command succeeds, for questions Git answers by exit code (is this ref there, is this an
// ancestor). Git missing counts as no.
func (r Repo) Has(ctx context.Context, args ...string) bool {
	res, err := r.Run(ctx, args...)
	return err == nil && res.OK()
}

// Head is the commit checked out here, in full; "" in a repository with no commit yet.
func (r Repo) Head(ctx context.Context) string {
	out, _ := r.Out(ctx, "rev-parse", "--verify", "--quiet", "HEAD")
	return out
}

// Branch is the branch checked out here; "" when HEAD is detached.
func (r Repo) Branch(ctx context.Context) string {
	out, _ := r.Out(ctx, "symbolic-ref", "--quiet", "--short", "HEAD")
	return out
}

// Top is the top folder of the working copy r.Dir is in.
func (r Repo) Top(ctx context.Context) (string, error) {
	return r.Out(ctx, "rev-parse", "--show-toplevel")
}

// Common is the repository's shared .git folder, absolute: the same for the project's own folder and every ticket's
// working copy.
func (r Repo) Common(ctx context.Context) (string, error) {
	out, err := r.Out(ctx, "rev-parse", "--git-common-dir")
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(out) {
		out = filepath.Join(r.Dir, out)
	}
	return filepath.Clean(out), nil
}

// Changed lists what differs from the last commit here, one "XY path" entry per file as `git status --porcelain`
// gives it, untracked files included. Empty means clean.
func (r Repo) Changed(ctx context.Context) ([]string, error) {
	res, err := r.Run(ctx, "status", "--porcelain", "--untracked-files=all")
	if err != nil {
		return nil, err
	}
	if !res.OK() {
		return nil, &Failed{Args: []string{"status"}, Code: res.Code, Stderr: res.Stderr}
	}
	var entries []string
	for _, line := range strings.Split(res.Stdout, "\n") {
		if line != "" {
			entries = append(entries, line)
		}
	}
	return entries, nil
}

// IsAncestor reports whether commit a is b or an ancestor of b.
func (r Repo) IsAncestor(ctx context.Context, a, b string) bool {
	return r.Has(ctx, "merge-base", "--is-ancestor", a, b)
}
