package core

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"mach/internal/gitx"
	"mach/internal/proc"
	"mach/internal/refusal"
	"mach/internal/station/build/plan"
)

// Git runs git in dir and returns how it ended, whatever the exit code. Git missing is a Result with code 127, so a
// caller reads the code as Python's subprocess callers did.
func (b *Build) Git(dir string, args ...string) proc.Result {
	res, err := gitx.At(dir).Run(b.Ctx, args...)
	if err != nil {
		return proc.Result{Code: 127, Stderr: err.Error()}
	}
	return res
}

// GitOut is the trimmed standard output of a Git command, "" when it fails.
func (b *Build) GitOut(dir string, args ...string) string {
	res := b.Git(dir, args...)
	if !res.OK() {
		return ""
	}
	return strings.TrimSpace(res.Stdout)
}

// GitOK reports whether a Git command succeeds.
func (b *Build) GitOK(dir string, args ...string) bool { return b.Git(dir, args...).OK() }

// Head is the commit this build's working copy is at; "" when there is none.
func (b *Build) Head() string { return b.GitOut(b.Work(), "rev-parse", "--verify", "-q", "HEAD") }

// IsAncestor reports whether older is newer or an ancestor of it, in this build's working copy ("" newer is HEAD).
func (b *Build) IsAncestor(older, newer string) bool {
	if older == "" {
		return false
	}
	if newer == "" {
		newer = "HEAD"
	}
	return b.GitOK(b.Work(), "merge-base", "--is-ancestor", older, newer)
}

// Files that running a build or test suite leaves behind. They are never part of a change, so the gates ignore them
// even when the project forgot to ignore them.
var byproductRE = regexp.MustCompile(`(^|/)(__pycache__|\.pytest_cache|\.mypy_cache|\.ruff_cache|\.tox|\.nox|htmlcov|\.hypothesis|node_modules|\.gradle|\.next|\.turbo|coverage)(/|$)` +
	`|\.py[co]$|(^|/)\.coverage(\..*)?$|(^|/)\.DS_Store$|\.egg-info(/|$)|\.tsbuildinfo$`)

// IsByproduct reports whether a file is one a test or build run leaves behind.
func IsByproduct(name string) bool { return byproductRE.MatchString(name) }

// ChangedFiles are the files changed or added in this build's working copy, by-products left out, sorted.
func (b *Build) ChangedFiles() []string { return ChangedIn(b, b.Work()) }

// ChangedIn is ChangedFiles for any working copy.
func ChangedIn(b *Build, dir string) []string {
	out := b.Git(dir, "status", "--porcelain", "--untracked-files=all").Stdout
	var files []string
	for _, line := range strings.Split(out, "\n") {
		if len(line) < 4 {
			continue
		}
		name := line[3:]
		if _, after, ok := strings.Cut(name, " -> "); ok {
			name = after
		}
		name = strings.Trim(strings.TrimSpace(name), `"`)
		if name != "" && !IsByproduct(name) {
			files = append(files, name)
		}
	}
	slices.Sort(files)
	return slices.Compact(files)
}

// Commit stages the files and commits them with the message in this build's working copy; the new commit.
func (b *Build) Commit(files []string, message string) (string, error) {
	if !b.GitOK(b.Work(), append([]string{"add", "-A", "--"}, files...)...) {
		return "", refusal.New("git-stage-failed", "git could not stage the task's files.")
	}
	if done := b.Git(b.Work(), "commit", "-q", "-m", message); !done.OK() {
		why := strings.TrimSpace(done.Stderr)
		if why == "" {
			why = strings.TrimSpace(done.Stdout)
		}
		return "", refusal.New("git-commit-failed", "git commit failed: "+why)
	}
	return b.Head(), nil
}

var trailingIDsRE = regexp.MustCompile(`\s*\((?:(?:(?:FR|INV|AC)-\d+|(?i:after)\s+(?:R\d+-)?T\d+)[,\s]*)+\)\s*$`)

// TaskMessage is the commit message this station gives a task's commit.
func (b *Build) TaskMessage(t *Task) string {
	summary := trailingIDsRE.ReplaceAllString(strings.ReplaceAll(t.Text, "`", ""), "")
	summary = strings.Join(strings.Fields(summary), " ")
	if r := []rune(summary); len(r) > 64 {
		summary = string(r[:64])
	}
	summary = strings.TrimRight(summary, " —-,;:")
	scope := b.ID
	if b.Info.SliceID != nil && *b.Info.SliceID != "" {
		scope = *b.Info.SliceID
	}
	return fmt.Sprintf("%s(%s): %s %s [%s]", plan.CommitPrefix[t.Kind], scope, t.ID, summary, b.ID)
}

// SetAsideHint is how a person sets uncommitted files aside without losing them, and brings them back.
func SetAsideHint(work, ticket, what string) string {
	return fmt.Sprintf(`sets them aside with: git -C "%s" stash push --include-untracked -m "%s %s" (nothing is lost: git -C "%s" stash list `+
		`shows them, and git -C "%s" stash apply brings them back)`, work, ticket, what, work, work)
}

// SetCommandsHint is the command that gives a build in progress its test command, or changes it.
func SetCommandsHint(ticket string) string {
	return fmt.Sprintf(`%s set-commands %s --test-cmd "<command>" --reason "<why>"`, Cmd, ticket)
}
