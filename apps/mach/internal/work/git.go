package work

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"mach/internal/gitx"
	"mach/internal/proc"
	"mach/internal/store"
)

// restInt is a whole-number setting the config package does not name (yet), read from a section's Rest.
func restInt(rest store.Rest, key string) (int, bool) {
	raw, ok := rest[key]
	if !ok {
		return 0, false
	}
	var f float64
	if json.Unmarshal(raw, &f) != nil || f != float64(int(f)) {
		return 0, false
	}
	// true and false are not numbers here, as in 0.38.1
	return int(f), true
}

func restFloat(rest store.Rest, key string) (float64, bool) {
	raw, ok := rest[key]
	if !ok {
		return 0, false
	}
	var f float64
	return f, json.Unmarshal(raw, &f) == nil
}

func restBool(rest store.Rest, key string) (value, found bool) {
	raw, ok := rest[key]
	if !ok {
		return false, false
	}
	var b bool
	if json.Unmarshal(raw, &b) != nil {
		return false, false
	}
	return b, true
}

func restString(rest store.Rest, key string) string {
	var s string
	if raw, ok := rest[key]; ok && json.Unmarshal(raw, &s) == nil {
		return s
	}
	return ""
}

// gitWith runs git in dir with extra environment settings (a separate index for a save).
func gitWith(ctx context.Context, dir string, env []string, args ...string) (proc.Result, error) {
	base := []string{"GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0", "LC_ALL=C"}
	return proc.Run(ctx, proc.Cmd{Argv: append([]string{"git"}, args...), Dir: dir, Env: proc.Env(append(base, env...)...), Timeout: gitx.Timeout})
}

// Saved is a checkout's uncommitted files kept as one commit.
type Saved struct {
	Commit    string   `json:"commit"`
	Paths     []string `json:"paths"`
	Ref       string   `json:"ref,omitzero"`
	SavedAs   string   `json:"saved_as,omitzero"`
	BringBack string   `json:"bring_back,omitzero"`
}

// changedPaths is every file a checkout holds that differs from its last commit, tracked and untracked, not ignored.
func changedPaths(ctx context.Context, work string) ([]string, error) {
	res, err := gitx.At(work).Run(ctx, "status", "--porcelain", "-z", "--untracked-files=all")
	if err != nil {
		return nil, err
	}
	var paths []string
	skip := false
	for _, entry := range strings.Split(res.Stdout, "\x00") {
		if skip {
			skip = false
			continue
		}
		if len(entry) > 3 {
			paths = append(paths, entry[3:])
			skip = entry[0] == 'R' || entry[0] == 'C'
		}
	}
	return paths, nil
}

// saveUncommitted keeps every uncommitted change in a checkout as one commit on top of tip, made through a separate
// index so neither the checkout nor its own index is touched. nil when it is clean.
func saveUncommitted(ctx context.Context, work, tip, message string) (*Saved, error) {
	paths, err := changedPaths(ctx, work)
	if err != nil || len(paths) == 0 {
		return nil, err
	}
	repo := gitx.At(work)
	index, err := repo.Out(ctx, "rev-parse", "--git-path", "index")
	if err != nil {
		return nil, err
	}
	if !filepath.IsAbs(index) {
		index = filepath.Join(work, index)
	}
	scratch := index + ".mach-save"
	defer os.Remove(scratch)
	if data, err := os.ReadFile(index); err == nil {
		if err := os.WriteFile(scratch, data, 0o644); err != nil {
			return nil, err
		}
	}
	env := []string{"GIT_INDEX_FILE=" + scratch}
	if !repo.Has(ctx, "var", "GIT_COMMITTER_IDENT") {
		env = append(env, "GIT_AUTHOR_NAME=MACH", "GIT_AUTHOR_EMAIL=mach@localhost", "GIT_COMMITTER_NAME=MACH", "GIT_COMMITTER_EMAIL=mach@localhost")
	}
	step := func(args ...string) (string, error) {
		res, err := gitWith(ctx, work, env, args...)
		if err != nil {
			return "", err
		}
		if !res.OK() {
			return "", errors.New(cut(strings.TrimSpace(res.Stderr+res.Stdout), 300))
		}
		return strings.TrimSpace(res.Stdout), nil
	}
	if _, err := step("add", "-A", "--sparse"); err != nil {
		return nil, err
	}
	tree, err := step("write-tree")
	if err != nil {
		return nil, err
	}
	made, err := step("commit-tree", tree, "-p", tip, "-m", message)
	if err != nil {
		return nil, err
	}
	sort.Strings(paths)
	return &Saved{Commit: made, Paths: paths}, nil
}

// SetAside keeps a checkout's uncommitted files (tracked and untracked, not ignored) as one commit on top of its HEAD
// under ref, then puts those files back to HEAD. nil when the checkout is clean or is not a Git checkout. An error, with
// nothing changed, when Git cannot save them. `git checkout <ref> -- <path>` brings a file back.
func SetAside(ctx context.Context, work, ref, message string) (*Saved, error) {
	head := HeadOf(ctx, work)
	if head == "" {
		return nil, nil
	}
	saved, err := saveUncommitted(ctx, work, head, message)
	if err != nil || saved == nil {
		return nil, err
	}
	repo := gitx.At(work)
	if err := repo.Do(ctx, "update-ref", ref, saved.Commit); err != nil {
		return nil, err
	}
	_, _ = repo.Run(ctx, append([]string{"reset", "-q", "--"}, saved.Paths...)...)
	var tracked []string
	for _, name := range saved.Paths {
		if repo.Has(ctx, "cat-file", "-e", "HEAD:"+name) {
			tracked = append(tracked, name)
		}
	}
	if len(tracked) > 0 {
		_, _ = repo.Run(ctx, append([]string{"checkout", "-q", "HEAD", "--"}, tracked...)...)
	}
	for _, name := range saved.Paths {
		if !contains(tracked, name) {
			_ = os.RemoveAll(filepath.Join(work, name))
		}
	}
	saved.Ref = ref
	return saved, nil
}

// commitPaths commits the given paths on the ticket's own branch with message. It never commits in the project's own
// folder. "" when nothing was to commit (or git.auto_commit is off); otherwise what happened, in a sentence.
func (t *Ticket) commitPaths(ctx context.Context, c *Cell, paths []string, message string, skip bool) string {
	if skip || c.Isolation != "worktree" || len(paths) == 0 {
		return ""
	}
	if cfg, err := t.Config(); err == nil && !cfg.Git.AutoCommit {
		return ""
	}
	repo := gitx.At(t.Work(c))
	if res, err := repo.Run(ctx, append([]string{"add", "--"}, paths...)...); err != nil || !res.OK() {
		return "warning: could not stage the files; commit them on the ticket's branch yourself."
	}
	if repo.Has(ctx, append([]string{"diff", "--cached", "--quiet", "--"}, paths...)...) {
		return ""
	}
	res, err := repo.Run(ctx, append([]string{"commit", "-q", "-m", message, "--"}, paths...)...)
	if err != nil || !res.OK() {
		return "warning: git commit failed, so the files are staged but not committed: " + strings.TrimSpace(res.Stderr+res.Stdout)
	}
	return fmt.Sprintf("Committed on %s: %s", Val(c.Branch), message)
}
