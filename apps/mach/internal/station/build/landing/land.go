package landing

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"mach/internal/station/build/core"
)

// ---------------------------------------------------------------- 8.1 step 2: land in its own working copy

// worktrees are Git's registered working copies: path -> the branch it has out ("" when detached).
func (l *Lander) worktrees(ctx context.Context, project string) map[string]string {
	found := map[string]string{}
	path := ""
	for _, line := range strings.Split(l.git(ctx, project, "worktree", "list", "--porcelain").Stdout, "\n") {
		switch {
		case strings.HasPrefix(line, "worktree "):
			path = strings.TrimPrefix(line, "worktree ")
			found[path] = ""
		case strings.HasPrefix(line, "branch ") && path != "":
			found[path] = strings.TrimPrefix(strings.TrimPrefix(line, "branch "), "refs/heads/")
		}
	}
	return found
}

func exists(path string) bool { _, err := os.Lstat(path); return err == nil }

// registeredAs reports whether folder is a registered working copy, and the branch it has out.
func (l *Lander) registeredAs(ctx context.Context, project, folder string) (bool, string) {
	listed := l.worktrees(ctx, project)
	candidates := []string{folder}
	if real, err := filepath.EvalSymlinks(folder); err == nil {
		candidates = append(candidates, real)
	}
	for _, c := range candidates {
		if branch, ok := listed[c]; ok {
			return true, branch
		}
	}
	return false, ""
}

func (l *Lander) branchExists(ctx context.Context, project, branch string) bool {
	return l.git(ctx, project, "show-ref", "--verify", "-q", "refs/heads/"+branch).OK()
}

// dropWorktree removes one working copy's folder and Git's record of it; what could not be removed, or "".
func (l *Lander) dropWorktree(ctx context.Context, project, folder string) string {
	if registered, _ := l.registeredAs(ctx, project, folder); registered {
		done := l.git(ctx, project, "worktree", "remove", "--force", "--force", folder)
		if still, _ := l.registeredAs(ctx, project, folder); !done.OK() && still && exists(folder) {
			return fmt.Sprintf("the worktree %s (%s)", folder, said(done))
		}
	}
	if exists(folder) {
		os.RemoveAll(folder)
	}
	l.git(ctx, project, "worktree", "prune")
	if exists(folder) {
		return "the folder " + folder
	}
	if still, _ := l.registeredAs(ctx, project, folder); still {
		return "Git's record of the worktree " + folder
	}
	return ""
}

// clearEarlierJoin discards an earlier join's working copy and branch that it left when it stopped part way, but only
// when they hold nothing but copies of lane commits on the fork point. Anything else is for a person.
func (l *Lander) clearEarlierJoin(ctx context.Context, project, joinRepo, branch, fork string, lanePatches map[string]bool) error {
	l.git(ctx, project, "worktree", "prune")
	registered, on := l.registeredAs(ctx, project, joinRepo)
	if registered && on != "" && on != branch {
		return fail("join-worktree-foreign", "%s is a worktree on %s, not on the join branch %s. Nothing was changed; a person must look at it.", joinRepo, on, branch)
	}
	if l.branchExists(ctx, project, branch) {
		if !l.git(ctx, project, "merge-base", "--is-ancestor", fork, branch).OK() {
			return fail("join-branch-foreign", "The join branch %s exists and does not start at the fork point %s. Nothing was changed; a person must look at it.", branch, short(fork))
		}
		out, err := l.ok(ctx, project, "git-failed", "Git could not read the join branch", "rev-list", fork+".."+branch)
		if err != nil {
			return err
		}
		var extra []string
		for _, sha := range strings.Fields(out) {
			parents, err := l.parents(ctx, project, sha)
			if err != nil {
				return err
			}
			pid, err := l.PatchID(ctx, project, sha)
			if err != nil {
				return err
			}
			if len(parents) > 1 || !lanePatches[pid] {
				extra = append(extra, short(sha))
			}
		}
		if len(extra) > 0 {
			return fail("join-branch-foreign", "The join branch %s holds commits that are not copies of lane commits (%s). Nothing was changed; a person must look at them.",
				branch, strings.Join(extra[:min(5, len(extra))], ", "))
		}
	}
	if registered || exists(joinRepo) {
		if left := l.dropWorktree(ctx, project, joinRepo); left != "" {
			return &Error{Code: "join-worktree-stuck", Message: fmt.Sprintf("An earlier join's worktree could not be removed: %s. Nothing was landed.", left), Left: []string{left}}
		}
	}
	if l.branchExists(ctx, project, branch) {
		if done := l.git(ctx, project, "branch", "-D", branch); !done.OK() {
			return &Error{Code: "join-branch-stuck", Message: fmt.Sprintf("An earlier join's branch %s could not be removed: %s. Nothing was landed.", branch, said(done)),
				Left: []string{"the branch " + branch}}
		}
	}
	return nil
}

// Landed is one lane commit landed: the lane's commit, its copy on the landed work, and the change's patch ID ("" for
// a commit that changes nothing, written as null).
type Landed struct {
	Task       string  `json:"task,omitzero"`
	Lane       string  `json:"lane,omitzero"`
	LaneCommit string  `json:"lane_commit"`
	Commit     string  `json:"commit"`
	PatchID    *string `json:"patch_id"`
}

func orNull(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// Land makes the join's working copy at joinRepo on a new branch at fork (the sparse way) and cherry-picks every commit
// of commits there, one by one, in that order. Each landed commit must carry the patch ID and message of its lane commit.
// An earlier attempt's join working copy and branch are discarded first, so landing again never lands a commit twice.
// It returns the landed commits and the tip; the working copy and branch stay for the suite run. On any failure the
// Error names the commit that did not apply, when one did not, after the working copy and branch it made are removed.
// Nothing outside the join working copy and branch is touched.
func (l *Lander) Land(ctx context.Context, project, joinRepo, branch, fork string, commits []string) ([]Landed, string, error) {
	if !strings.HasPrefix(branch, LaneBranchPrefix) {
		return nil, "", fail("join-branch-name", "The join branch must be under %s, not %s.", LaneBranchPrefix, branch)
	}
	fork, err := l.commit(ctx, project, fork)
	if err != nil {
		return nil, "", err
	}
	var shas []string
	for _, rev := range commits {
		sha, err := l.commit(ctx, project, rev)
		if err != nil {
			return nil, "", err
		}
		if slices.Contains(shas, sha) {
			return nil, "", fail("commit-listed-twice", "A lane commit is listed twice; each task's commit lands once.")
		}
		shas = append(shas, sha)
	}
	expected := make([]string, len(shas))
	patches := map[string]bool{}
	for i, sha := range shas {
		parents, err := l.parents(ctx, project, sha)
		if err != nil {
			return nil, "", err
		}
		if len(parents) != 1 {
			return nil, "", &Error{Code: "lane-merge-commit", Commit: sha, Message: fmt.Sprintf("%s is not a single-parent commit; a lane holds one commit per task, never a merge.", short(sha))}
		}
		if expected[i], err = l.PatchID(ctx, project, sha); err != nil {
			return nil, "", err
		}
		patches[expected[i]] = true
	}
	if err := l.clearEarlierJoin(ctx, project, joinRepo, branch, fork, patches); err != nil {
		return nil, "", err
	}
	if done := l.git(ctx, project, "branch", branch, fork); !done.OK() {
		return nil, "", fail("join-branch-failed", "Git could not make the join branch %s: %s", branch, said(done))
	}
	if err := l.makeWorktree(ctx, project, joinRepo, branch); err != nil {
		return nil, "", &Error{Code: "join-worktree-failed", Message: "The join worktree could not be made. " + err.Error(), Left: l.undoJoin(ctx, project, joinRepo, branch)}
	}
	landed, tip, err := l.pick(ctx, joinRepo, fork, shas, expected)
	if err != nil {
		if e := AsError(err); e != nil {
			e.Left = l.undoJoin(ctx, project, joinRepo, branch)
		}
		return nil, "", err
	}
	return landed, tip, nil
}

func (l *Lander) pick(ctx context.Context, joinRepo, fork string, shas, expected []string) ([]Landed, string, error) {
	landed := []Landed{}
	previous := fork
	for i, sha := range shas {
		picked := l.git(ctx, joinRepo, "cherry-pick", "--allow-empty", "--no-rerere-autoupdate", sha)
		if !picked.OK() {
			l.git(ctx, joinRepo, "cherry-pick", "--abort")
			return nil, "", &Error{Code: "cherry-pick-failed", Commit: sha, Message: fmt.Sprintf("The lane commit %s did not apply on the landed work: Git said: %s. "+
				"The lanes were planned to change separate files, so this needs a person. The ticket's branch was not changed.", short(sha), said(picked))}
		}
		out, err := l.ok(ctx, joinRepo, "git-failed", "Git could not read the landed commit", "rev-parse", "HEAD")
		if err != nil {
			return nil, "", err
		}
		made := strings.TrimSpace(out)
		parents, err := l.parents(ctx, joinRepo, made)
		if err != nil {
			return nil, "", err
		}
		if !slices.Equal(parents, []string{previous}) {
			return nil, "", &Error{Code: "landing-history", Commit: sha, Message: fmt.Sprintf("Landing %s did not make one new commit on the landed work.", short(sha))}
		}
		got, err := l.PatchID(ctx, joinRepo, made)
		if err != nil {
			return nil, "", err
		}
		same, err := l.sameMessage(ctx, joinRepo, made, sha)
		if err != nil {
			return nil, "", err
		}
		if got != expected[i] || !same {
			return nil, "", &Error{Code: "patch-id-mismatch", Commit: sha, Message: fmt.Sprintf("The landed copy of %s (%s) does not carry exactly its change and message, "+
				"so lines no gate scanned could enter. Nothing was landed on the ticket's branch.", short(sha), short(made))}
		}
		landed = append(landed, Landed{LaneCommit: sha, Commit: made, PatchID: orNull(got)})
		previous = made
	}
	out, err := l.ok(ctx, joinRepo, "git-failed", "Git could not read the landed tip", "rev-parse", "HEAD")
	if err != nil {
		return nil, "", err
	}
	return landed, strings.TrimSpace(out), nil
}

func (l *Lander) sameMessage(ctx context.Context, repo, a, b string) (bool, error) {
	ma, err := l.message(ctx, repo, a)
	if err != nil {
		return false, err
	}
	mb, err := l.message(ctx, repo, b)
	return ma == mb, err
}

func (l *Lander) undoJoin(ctx context.Context, project, joinRepo, branch string) []string {
	left := []string{}
	if problem := l.dropWorktree(ctx, project, joinRepo); problem != "" {
		left = append(left, problem)
	}
	if l.branchExists(ctx, project, branch) {
		if done := l.git(ctx, project, "branch", "-D", branch); !done.OK() {
			left = append(left, fmt.Sprintf("the branch %s (%s)", branch, said(done)))
		}
	}
	return left
}

// ---------------------------------------------------------------- 8.1 step 4: move the ticket's branch

// dirty are the files with uncommitted changes in a working copy (untracked ones too when asked), by-products left out.
func (l *Lander) dirty(ctx context.Context, repo string, untracked bool) []string {
	mode := "no"
	if untracked {
		mode = "all"
	}
	entries := strings.Split(l.git(ctx, repo, "status", "--porcelain", "-z", "--untracked-files="+mode).Stdout, "\x00")
	var names []string
	for i := 0; i < len(entries); i++ {
		entry := entries[i]
		if len(entry) < 4 {
			continue
		}
		if entry[0] == 'R' || entry[0] == 'C' { // a rename's source follows as its own entry
			i++
		}
		if name := entry[3:]; !core.IsByproduct(name) {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return slices.Compact(names)
}

// FastForward moves the branch checked out in the ticket's own working copy to tip, in one step (git merge --ff-only).
// Nothing happens when it is already there. Refused, changing nothing, under cell-dirty when the working copy has
// uncommitted changes to tracked files, and not-fast-forward when the branch is not an ancestor of tip.
func (l *Lander) FastForward(ctx context.Context, checkout, tip string) error {
	tip, err := l.commit(ctx, checkout, tip)
	if err != nil {
		return err
	}
	head, err := l.commit(ctx, checkout, "HEAD")
	if err != nil {
		return err
	}
	if head == tip {
		return nil
	}
	if dirty := l.dirty(ctx, checkout, false); len(dirty) > 0 {
		return fail("cell-dirty", "The ticket's checkout has uncommitted changes (%s), so its branch was not moved.", strings.Join(dirty[:min(5, len(dirty))], ", "))
	}
	if !l.git(ctx, checkout, "merge-base", "--is-ancestor", head, tip).OK() {
		return fail("not-fast-forward", "The ticket's branch (%s) is not behind the landed tip %s, so it cannot be fast-forwarded. It was not changed.", short(head), short(tip))
	}
	if done := l.git(ctx, checkout, "merge", "--ff-only", "-q", tip); !done.OK() {
		return fail("fast-forward-failed", "Git could not fast-forward the ticket's branch to %s: %s", short(tip), said(done))
	}
	if now, err := l.commit(ctx, checkout, "HEAD"); err != nil || now != tip {
		return fail("fast-forward-failed", "After the fast-forward the ticket's branch is not at %s.", short(tip))
	}
	return nil
}

// ---------------------------------------------------------------- cleanup

// Remove removes lane and join working copies (each folder and Git's record of it) and lane branches, with the
// project's Git. It returns what could not be removed, each with why; none means everything named is gone. Only folders
// under <project>/.factory/worktrees/ and branches under mach-lane/ are ever removed. With landedOn (a commit, normally
// the ticket's new tip) nothing that holds work that has not landed is removed: a working copy with uncommitted changes
// (build and test by-products aside), or a branch with a commit whose change has no equivalent on landedOn (by patch
// ID). With landedOn "", what is named is removed as it is (a set-aside lane). The cleanup station calls it too.
func Remove(ctx context.Context, project string, folders, branches []string, landedOn string) ([]string, error) {
	return (&Lander{}).Remove(ctx, project, folders, branches, landedOn)
}

// Remove is the package's Remove with this Lander's Git.
func (l *Lander) Remove(ctx context.Context, project string, folders, branches []string, landedOn string) ([]string, error) {
	left := []string{}
	real := resolve(project)
	area := filepath.Join(real, ".factory", "worktrees")
	// project may be a ticket's clone, inside that same folder
	for folder := real; ; folder = filepath.Dir(folder) {
		if filepath.Base(folder) == "worktrees" && filepath.Base(filepath.Dir(folder)) == ".factory" {
			area = folder
			break
		}
		if filepath.Dir(folder) == folder {
			break
		}
	}
	guard := ""
	if landedOn != "" {
		var err error
		if guard, err = l.commit(ctx, project, landedOn); err != nil {
			return left, err
		}
	}
	for _, folder := range folders {
		resolved := filepath.Join(resolve(filepath.Dir(folder)), filepath.Base(folder))
		if exists(folder) {
			resolved = resolve(folder)
		}
		if !strings.HasPrefix(resolved, area+string(filepath.Separator)) {
			left = append(left, fmt.Sprintf("the folder %s (not inside %s, so it is never removed here)", folder, area))
			continue
		}
		if registered, _ := l.registeredAs(ctx, project, folder); !exists(folder) && !registered {
			continue
		}
		if guard != "" && exists(filepath.Join(folder, ".git")) {
			if dirty := l.dirty(ctx, folder, true); len(dirty) > 0 {
				left = append(left, fmt.Sprintf("the worktree %s (uncommitted work that has not landed: %s)", folder, strings.Join(dirty[:min(5, len(dirty))], ", ")))
				continue
			}
		}
		if problem := l.dropWorktree(ctx, project, folder); problem != "" {
			left = append(left, problem)
		}
	}
	for _, branch := range branches {
		if !strings.HasPrefix(branch, LaneBranchPrefix) {
			left = append(left, fmt.Sprintf("the branch %s (not under %s, so it is never removed here)", branch, LaneBranchPrefix))
			continue
		}
		if !l.branchExists(ctx, project, branch) {
			continue
		}
		if guard != "" {
			cherry := l.git(ctx, project, "cherry", guard, "refs/heads/"+branch)
			var unlanded []string
			for _, line := range strings.Split(cherry.Stdout, "\n") {
				if fields := strings.Fields(line); strings.HasPrefix(line, "+ ") && len(fields) > 1 {
					unlanded = append(unlanded, short(fields[1]))
				}
			}
			if !cherry.OK() || len(unlanded) > 0 {
				why := said(cherry)
				if cherry.OK() {
					why = "commits that have not landed: " + strings.Join(unlanded[:min(5, len(unlanded))], ", ")
				}
				left = append(left, fmt.Sprintf("the branch %s (%s)", branch, why))
				continue
			}
		}
		if done := l.git(ctx, project, "branch", "-D", branch); !done.OK() {
			left = append(left, fmt.Sprintf("the branch %s (%s)", branch, said(done)))
		}
	}
	return left, nil
}

// resolve is a path with its links followed and made absolute, as far as it exists.
func resolve(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		return path
	}
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		return real
	}
	return abs
}
