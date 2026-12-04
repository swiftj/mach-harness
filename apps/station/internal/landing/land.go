package landing

import (
	"fmt"
	"strings"

	"mach/station/internal/pyjson"
	"mach/station/internal/workspace"
)

// ---------------------------------------------------------------- 8.1 step 2: land in its own worktree

// worktreesOf is _worktrees: registered worktrees, path -> the branch it has checked out, in Git's order.
func worktreesOf(project string) map[string]string {
	found := map[string]string{}
	path, have := "", false
	for _, line := range pySplitlines(run([]string{"worktree", "list", "--porcelain"}, project).Stdout) {
		if strings.HasPrefix(line, "worktree ") {
			path, have = line[len("worktree "):], true
			found[path] = ""
		} else if strings.HasPrefix(line, "branch ") && have {
			found[path] = strings.Replace(line[len("branch "):], "refs/heads/", "", 1)
		}
	}
	return found
}

// registeredAs is _registered_as: whether the folder is a registered worktree, and the branch it has ("" when detached).
func registeredAs(project, folder string) (bool, string) {
	listed := worktreesOf(project)
	folder = purePath(folder)
	candidates := []string{folder}
	if exists(folder) {
		candidates = append(candidates, resolve(folder))
	}
	for _, candidate := range candidates {
		if branch, ok := listed[candidate]; ok {
			return true, branch
		}
	}
	return false, ""
}

func branchExists(project, branch string) bool {
	return run([]string{"show-ref", "--verify", "-q", "refs/heads/" + branch}, project).ReturnCode == 0
}

// dropWorktree is _drop_worktree: remove one worktree folder and Git's record of it. Returns what could not be removed, or "".
func dropWorktree(project, folder string) string {
	folder = purePath(folder)
	if registered, _ := registeredAs(project, folder); registered {
		done := run([]string{"worktree", "remove", "--force", "--force", folder}, project)
		if done.ReturnCode != 0 {
			if still, _ := registeredAs(project, folder); still && exists(folder) {
				return fmt.Sprintf("the worktree %s (%s)", folder, said(done))
			}
		}
	}
	if exists(folder) {
		rmtree(folder)
	}
	run([]string{"worktree", "prune"}, project)
	if exists(folder) {
		return "the folder " + folder
	}
	if still, _ := registeredAs(project, folder); still {
		return "Git's record of the worktree " + folder
	}
	return ""
}

// patchSet is a set of patch IDs, "" (None) included when a lane commit changes nothing.
type patchSet map[string]bool

// clearEarlierJoin is _clear_earlier_join.
func clearEarlierJoin(project, joinRepo, branch, fork string, lanePatches patchSet) error {
	run([]string{"worktree", "prune"}, project)
	registered, on := registeredAs(project, joinRepo)
	if registered && on != "" && on != branch {
		return lerr(fmt.Sprintf("%s is a worktree on %s, not on the join branch %s. Nothing was changed; a person must look at it.", purePath(joinRepo), on, branch),
			"join-worktree-foreign")
	}
	if branchExists(project, branch) {
		if run([]string{"merge-base", "--is-ancestor", fork, branch}, project).ReturnCode != 0 {
			return lerr(fmt.Sprintf("The join branch %s exists and does not start at the fork point %s. Nothing was changed; "+
				"a person must look at it.", branch, head(fork, 10)), "join-branch-foreign")
		}
		out, err := ok([]string{"rev-list", fork + ".." + branch}, project, "git-failed", "Git could not read the join branch")
		if err != nil {
			return err
		}
		var extra []string
		for _, sha := range pyFields(out) {
			ps, err := parentsOf(project, sha)
			if err != nil {
				return err
			}
			if len(ps) > 1 {
				extra = append(extra, sha)
				continue
			}
			pid, err := PatchID(project, sha)
			if err != nil {
				return err
			}
			if !lanePatches[pid] {
				extra = append(extra, sha)
			}
		}
		if len(extra) > 0 {
			shown := []string{}
			for _, s := range extra[:min(5, len(extra))] {
				shown = append(shown, head(s, 10))
			}
			return lerr(fmt.Sprintf("The join branch %s holds commits that are not copies of lane commits (%s). "+
				"Nothing was changed; a person must look at them.", branch, strings.Join(shown, ", ")), "join-branch-foreign")
		}
	}
	if registered || exists(joinRepo) {
		if left := dropWorktree(project, joinRepo); left != "" {
			return NewLandingError(fmt.Sprintf("An earlier join's worktree could not be removed: %s. Nothing was landed.", left), "join-worktree-stuck", "", []string{left})
		}
	}
	if branchExists(project, branch) {
		done := run([]string{"branch", "-D", branch}, project)
		if done.ReturnCode != 0 {
			return NewLandingError(fmt.Sprintf("An earlier join's branch %s could not be removed: %s. Nothing was landed.", branch, said(done)),
				"join-branch-stuck", "", []string{"the branch " + branch})
		}
	}
	return nil
}

// Land is land: make the join worktree at joinRepo on a new branch at fork (the sparse way, through workspace.Create) and
// cherry-pick every commit of commitsInOrder there, one by one. Returns {"landed": [{"lane_commit", "commit", "patch_id"}],
// "tip"}; on any failure a *LandingError (naming the commit that did not apply, when one did not) after removing the worktree
// and branch it made.
func Land(project, joinRepo, branch, fork string, commitsInOrder []string) (*pyjson.Map, error) {
	if !strings.HasPrefix(branch, LaneBranchPrefix) {
		return nil, lerr(fmt.Sprintf("The join branch must be under %s, not %s.", LaneBranchPrefix, branch), "join-branch-name")
	}
	fork, err := commit(project, fork)
	if err != nil {
		return nil, err
	}
	var commits []string
	seen := map[string]bool{}
	for _, rev := range commitsInOrder {
		sha, err := commit(project, rev)
		if err != nil {
			return nil, err
		}
		commits = append(commits, sha)
		seen[sha] = true
	}
	if len(seen) != len(commits) {
		return nil, lerr("A lane commit is listed twice; each task's commit lands once.", "commit-listed-twice")
	}
	type expectation struct{ sha, patch string }
	var expected []expectation
	patches := patchSet{}
	for _, sha := range commits {
		ps, err := parentsOf(project, sha)
		if err != nil {
			return nil, err
		}
		if len(ps) != 1 {
			return nil, NewLandingError(fmt.Sprintf("%s is not a single-parent commit; a lane holds one commit per task, never a merge.", head(sha, 10)),
				"lane-merge-commit", sha, nil)
		}
		pid, err := PatchID(project, sha)
		if err != nil {
			return nil, err
		}
		expected = append(expected, expectation{sha, pid})
		patches[pid] = true
	}
	if err := clearEarlierJoin(project, joinRepo, branch, fork, patches); err != nil {
		return nil, err
	}
	if done := run([]string{"branch", branch, fork}, project); done.ReturnCode != 0 {
		return nil, lerr(fmt.Sprintf("Git could not make the join branch %s: %s", branch, said(done)), "join-branch-failed")
	}
	if err := workspace.Create(project, purePath(joinRepo), branch, ""); err != nil {
		left := undoJoin(project, joinRepo, branch)
		return nil, NewLandingError("The join worktree could not be made. "+err.Error(), "join-worktree-failed", "", left)
	}
	landed := []any{}
	last := fork
	tip, err := func() (string, error) {
		for _, e := range expected {
			picked := run([]string{"cherry-pick", "--allow-empty", "--no-rerere-autoupdate", e.sha}, joinRepo)
			if picked.ReturnCode != 0 {
				run([]string{"cherry-pick", "--abort"}, joinRepo)
				return "", NewLandingError(fmt.Sprintf("The lane commit %s did not apply on the landed work: Git said: %s. The lanes were "+
					"planned to change separate files, so this needs a person. The ticket's branch was not changed.", head(e.sha, 10), said(picked)),
					"cherry-pick-failed", e.sha, nil)
			}
			out, err := ok([]string{"rev-parse", "HEAD"}, joinRepo, "git-failed", "Git could not read the landed commit")
			if err != nil {
				return "", err
			}
			made := pyStrip(out)
			ps, err := parentsOf(joinRepo, made)
			if err != nil {
				return "", err
			}
			if !sameList(ps, []string{last}) {
				return "", NewLandingError(fmt.Sprintf("Landing %s did not make one new commit on the landed work.", head(e.sha, 10)), "landing-history", e.sha, nil)
			}
			got, err := PatchID(joinRepo, made)
			if err != nil {
				return "", err
			}
			same := got == e.patch
			if same {
				mine, err := subjectAndBody(joinRepo, made)
				if err != nil {
					return "", err
				}
				theirs, err := subjectAndBody(joinRepo, e.sha)
				if err != nil {
					return "", err
				}
				same = mine == theirs
			}
			if !same {
				return "", NewLandingError(fmt.Sprintf("The landed copy of %s (%s) does not carry exactly its change and message, so lines no gate "+
					"scanned could enter. Nothing was landed on the ticket's branch.", head(e.sha, 10), head(made, 10)), "patch-id-mismatch", e.sha, nil)
			}
			landed = append(landed, pyjson.M("lane_commit", e.sha, "commit", made, "patch_id", orNone(got)))
			last = made
		}
		out, err := ok([]string{"rev-parse", "HEAD"}, joinRepo, "git-failed", "Git could not read the landed tip")
		return pyStrip(out), err
	}()
	if err != nil {
		if le, isLanding := err.(*LandingError); isLanding {
			le.Left = undoJoin(project, joinRepo, branch)
		}
		return nil, err
	}
	return pyjson.M("landed", landed, "tip", tip), nil
}

func undoJoin(project, joinRepo, branch string) []string {
	left := []string{}
	if problem := dropWorktree(project, joinRepo); problem != "" {
		left = append(left, problem)
	}
	if branchExists(project, branch) {
		if done := run([]string{"branch", "-D", branch}, project); done.ReturnCode != 0 {
			left = append(left, fmt.Sprintf("the branch %s (%s)", branch, said(done)))
		}
	}
	return left
}

// ---------------------------------------------------------------- 8.1 step 4: move the ticket's branch

// dirty is _dirty: the changed files of a checkout, build and test byproducts left out.
func dirty(repo string, untracked bool) []string {
	which := "no"
	if untracked {
		which = "all"
	}
	out := run([]string{"status", "--porcelain", "-z", "--untracked-files=" + which}, repo).Stdout
	names := map[string]bool{}
	entries := strings.Split(out, "\x00")
	for index := 0; index < len(entries); {
		entry := entries[index]
		index++
		if len([]rune(entry)) < 4 {
			continue
		}
		if entry[0] == 'R' || entry[0] == 'C' {
			index++
		}
		names[string([]rune(entry)[3:])] = true
	}
	found := []string{}
	for _, n := range sortedSet(names) {
		if !ByproductRE.MatchString(n) {
			found = append(found, n)
		}
	}
	return found
}

// FastForward is fast_forward: move the branch checked out in the cell's own checkout to tip, in one step.
func FastForward(cellRepo, tip string) error {
	tip, err := commit(cellRepo, tip)
	if err != nil {
		return err
	}
	headSha, err := commit(cellRepo, "HEAD")
	if err != nil {
		return err
	}
	if headSha == tip {
		return nil
	}
	if d := dirty(cellRepo, false); len(d) > 0 {
		return lerr(fmt.Sprintf("The ticket's checkout has uncommitted changes (%s), so its branch was not moved.", strings.Join(d[:min(5, len(d))], ", ")), "cell-dirty")
	}
	if run([]string{"merge-base", "--is-ancestor", headSha, tip}, cellRepo).ReturnCode != 0 {
		return lerr(fmt.Sprintf("The ticket's branch (%s) is not behind the landed tip %s, so it cannot be fast-forwarded. "+
			"It was not changed.", head(headSha, 10), head(tip, 10)), "not-fast-forward")
	}
	if done := run([]string{"merge", "--ff-only", "-q", tip}, cellRepo); done.ReturnCode != 0 {
		return lerr(fmt.Sprintf("Git could not fast-forward the ticket's branch to %s: %s", head(tip, 10), said(done)), "fast-forward-failed")
	}
	now, err := commit(cellRepo, "HEAD")
	if err != nil {
		return err
	}
	if now != tip {
		return lerr(fmt.Sprintf("After the fast-forward the ticket's branch is not at %s.", head(tip, 10)), "fast-forward-failed")
	}
	return nil
}

// ---------------------------------------------------------------- cleanup

func isParentOf(area, path string) bool {
	for _, p := range parents(path) {
		if p == area {
			return true
		}
	}
	return false
}

// Remove is remove: remove lane and join worktrees and lane branches; returns what could not be removed, each with why.
// landedOn "" is None: what is named is removed as it is. Only a *LandingError is returned as an error (landedOn not a commit).
func Remove(project string, folders []string, branches []string, landedOn string) ([]string, error) {
	left := []string{}
	area := resolve(join(project, ".factory", "worktrees"))
	resolvedProject := resolve(project)
	for _, folder := range append([]string{resolvedProject}, parents(resolvedProject)...) {
		if name(folder) == "worktrees" && name(parent(folder)) == ".factory" {
			area = folder
			break
		}
	}
	guard := ""
	if landedOn != "" {
		var err error
		if guard, err = commit(project, landedOn); err != nil {
			return nil, err
		}
	}
	for _, folder := range folders {
		folder = purePath(folder)
		resolved := join(resolve(parent(folder)), name(folder))
		if exists(folder) {
			resolved = resolve(folder)
		}
		if !isParentOf(area, resolved) {
			left = append(left, fmt.Sprintf("the folder %s (not inside %s, so it is never removed here)", folder, area))
			continue
		}
		if !exists(folder) {
			if registered, _ := registeredAs(project, folder); !registered {
				continue
			}
		}
		if guard != "" && exists(folder) && exists(join(folder, ".git")) {
			if d := dirty(folder, true); len(d) > 0 {
				left = append(left, fmt.Sprintf("the worktree %s (uncommitted work that has not landed: %s)", folder, strings.Join(d[:min(5, len(d))], ", ")))
				continue
			}
		}
		if problem := dropWorktree(project, folder); problem != "" {
			left = append(left, problem)
		}
	}
	for _, branch := range branches {
		if !strings.HasPrefix(branch, LaneBranchPrefix) {
			left = append(left, fmt.Sprintf("the branch %s (not under %s, so it is never removed here)", branch, LaneBranchPrefix))
			continue
		}
		if !branchExists(project, branch) {
			continue
		}
		if guard != "" {
			cherry := run([]string{"cherry", guard, "refs/heads/" + branch}, project)
			var unlanded []string
			for _, line := range pySplitlines(cherry.Stdout) {
				if fields := pyFields(line); strings.HasPrefix(line, "+ ") && len(fields) > 1 {
					unlanded = append(unlanded, fields[1])
				}
			}
			if cherry.ReturnCode != 0 || len(unlanded) > 0 {
				why := said(cherry)
				if cherry.ReturnCode == 0 {
					shown := []string{}
					for _, s := range unlanded[:min(5, len(unlanded))] {
						shown = append(shown, head(s, 10))
					}
					why = "commits that have not landed: " + strings.Join(shown, ", ")
				}
				left = append(left, fmt.Sprintf("the branch %s (%s)", branch, why))
				continue
			}
		}
		if done := run([]string{"branch", "-D", branch}, project); done.ReturnCode != 0 {
			left = append(left, fmt.Sprintf("the branch %s (%s)", branch, said(done)))
		}
	}
	return left, nil
}
