package cleanup

import (
	"context"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"mach/internal/gitx"
)

// defaultBranch is the default branch's name and the refs that stand for it (local, and origin's when there is one).
func defaultBranch(ctx context.Context, project string) (string, []string) {
	git := gitx.At(project)
	var name string
	var candidates []string
	if remote, err := git.Out(ctx, "symbolic-ref", "--short", "refs/remotes/origin/HEAD"); err == nil && remote != "" {
		name = remote
		if _, after, ok := strings.Cut(remote, "/"); ok {
			name = after
		}
		candidates = []string{"refs/heads/" + name, "refs/remotes/origin/" + name}
	} else {
		head, err := git.Out(ctx, "symbolic-ref", "--short", "HEAD")
		if err != nil || head == "" {
			return "", nil
		}
		name, candidates = head, []string{"refs/heads/" + head}
	}
	var refs []string
	for _, ref := range candidates {
		if git.Has(ctx, "rev-parse", "--verify", "-q", ref+"^{commit}") {
			refs = append(refs, ref)
		}
	}
	return name, refs
}

func branchExists(ctx context.Context, project, branch string) bool {
	return gitx.At(project).Has(ctx, "show-ref", "--verify", "-q", "refs/heads/"+branch)
}

// ownBranch reports whether a branch is a ticket's own: feature/<ticket>, or feature/<ticket>-<name>, the branch
// intake gives a slice a person took over from another Factory.
func ownBranch(id, branch string) bool {
	if branch == "feature/"+id {
		return true
	}
	return regexp.MustCompile(`^feature/` + regexp.QuoteMeta(id) + `-[a-z0-9][a-z0-9-]{0,38}$`).MatchString(branch)
}

// mergedInto is the default branch ref (shortened) the branch is merged into, or "".
func mergedInto(ctx context.Context, project, branch string, refs []string) string {
	for _, ref := range refs {
		if gitx.At(project).IsAncestor(ctx, "refs/heads/"+branch, ref) {
			return strings.TrimPrefix(strings.TrimPrefix(ref, "refs/heads/"), "refs/remotes/")
		}
	}
	return ""
}

// landedCommit checks a --merged-as claim: the commit must be on the default branch and newer than where the
// ticket's branch started. It returns the commit, or the problem.
func landedCommit(ctx context.Context, project, branch string, refs []string, value string) (string, string) {
	git := gitx.At(project)
	sha, err := git.Out(ctx, "rev-parse", "--verify", "-q", "--end-of-options", value+"^{commit}")
	if err != nil || sha == "" {
		return "", fmt.Sprintf("--merged-as '%s' is not a commit in this repository. Fetch the default branch if the merge happened on the remote; never guess a commit.", value)
	}
	var on []string
	for _, ref := range refs {
		if git.IsAncestor(ctx, sha, ref) {
			on = append(on, ref)
		}
	}
	if len(on) == 0 {
		return "", fmt.Sprintf("--merged-as %s is not on the default branch, so it cannot be where this ticket's work landed.", sha[:12])
	}
	for _, ref := range on {
		base, _ := git.Out(ctx, "merge-base", "refs/heads/"+branch, ref)
		if base != "" && base != sha && git.IsAncestor(ctx, base, sha) {
			return sha, ""
		}
	}
	return "", fmt.Sprintf("--merged-as %s is not newer than the point where %s started, so it cannot contain this ticket's work. "+
		"Give the commit the squash or rebase merge created.", sha[:12], branch)
}

// count is how many commits refs reach that none of excludes do; on a failure, fallback.
func count(ctx context.Context, project string, refs, excludes []string, fallback int) int {
	if len(refs) == 0 {
		return 0
	}
	args := append([]string{"rev-list", "--count"}, refs...)
	if len(excludes) > 0 {
		args = append(append(args, "--not"), excludes...)
	}
	out, err := gitx.At(project).Out(ctx, args...)
	if n, convErr := strconv.Atoi(out); err == nil && convErr == nil {
		return n
	}
	return fallback
}

// KeptPrefixes are where MACH keeps work it set aside for a ticket: a re-plan's old tips and lanes, a lane's uncommitted
// files, a set-aside lane's tip, and the ticket's own uncommitted files kept by cleanup.
func KeptPrefixes(id string) []string {
	return []string{"refs/mach/replan/" + id + "/", "refs/mach/lane-files/" + id + "/", "refs/mach/lanes-set-aside/" + id + "/", cellFilesPrefix + id + "/"}
}

const cellFilesPrefix = "refs/mach/cell-files/"

type refAt struct{ name, sha string }

// refsUnder is every ref under exactly these prefixes with the commit it points at; another ticket's are never listed.
func refsUnder(ctx context.Context, project string, prefixes ...string) []refAt {
	var found []refAt
	for _, prefix := range prefixes {
		lines, _ := gitx.At(project).Lines(ctx, "for-each-ref", "--format=%(refname) %(objectname)", prefix)
		for _, line := range lines {
			name, sha, _ := strings.Cut(line, " ")
			if strings.HasPrefix(name, prefix) && len(name) > len(prefix) && strings.TrimSpace(sha) != "" {
				found = append(found, refAt{name, strings.TrimSpace(sha)})
			}
		}
	}
	return found
}

// keptRefs is every ref MACH kept for this ticket (KeptPrefixes).
func keptRefs(ctx context.Context, project, id string) []refAt {
	return refsUnder(ctx, project, KeptPrefixes(id)...)
}

func names(refs []refAt) []string {
	out := []string{}
	for _, r := range refs {
		out = append(out, r.name)
	}
	return out
}

// nextRef is the next free numbered ref under prefix: <prefix>/1, <prefix>/2, ..., as the build station numbers them.
func nextRef(ctx context.Context, dir, prefix string) string {
	taken, _ := gitx.At(dir).Lines(ctx, "for-each-ref", "--format=%(refname)", prefix+"/")
	n := len(taken) + 1
	for slices.Contains(taken, fmt.Sprintf("%s/%d", prefix, n)) {
		n++
	}
	return fmt.Sprintf("%s/%d", prefix, n)
}

type worktree struct {
	path, branch string // branch "" when detached
	prunable     string // why Git calls it prunable, "" when it is not
	isPrunable   bool
}

// worktrees are Git's records of the project's worktrees.
func worktrees(ctx context.Context, project string) []worktree {
	lines, _ := gitx.At(project).Lines(ctx, "worktree", "list", "--porcelain")
	var found []worktree
	for _, line := range lines {
		switch {
		case strings.HasPrefix(line, "worktree "):
			found = append(found, worktree{path: strings.TrimPrefix(line, "worktree ")})
		case len(found) == 0:
		case strings.HasPrefix(line, "branch refs/heads/"):
			found[len(found)-1].branch = strings.TrimPrefix(line, "branch refs/heads/")
		case strings.HasPrefix(line, "prunable"):
			found[len(found)-1].isPrunable = true
			found[len(found)-1].prunable = strings.TrimSpace(strings.TrimPrefix(line, "prunable"))
		}
	}
	return found
}

// inside reports whether path is inside folder, both taken as they really are.
func inside(path, folder string) bool {
	p, err := realPath(path)
	if err != nil {
		return false
	}
	f, err := realPath(folder)
	if err != nil {
		return false
	}
	return p != f && strings.HasPrefix(p, f+string(filepath.Separator))
}

// realPath resolves what exists of a path, keeping the rest as written (a worktree Git records may be gone).
func realPath(path string) (string, error) {
	path = filepath.Clean(path)
	if r, err := filepath.EvalSymlinks(path); err == nil {
		return r, nil
	}
	parent := filepath.Dir(path)
	if parent == path {
		return path, nil
	}
	r, err := realPath(parent)
	if err != nil {
		return "", err
	}
	return filepath.Join(r, filepath.Base(path)), nil
}
