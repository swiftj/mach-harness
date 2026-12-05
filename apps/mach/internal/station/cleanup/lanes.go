package cleanup

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"mach/internal/gitx"
)

// A ticket built in lanes (M22) has, beside its own checkout, one worktree per lane at lanes/<L>/repo and the join's
// at lanes/join/repo, on branches mach-lane/<ticket>/<L>. The build station removes them when it joins the lanes; a
// ticket abandoned with its lanes open, or a join that left something behind, still has them. Cleanup archives each
// lane's state files but never a lane's checkout, keeps every lane commit the default branch does not hold and every
// lane's uncommitted files, then removes the worktrees, Git's records of them and the branches.

const (
	lanesFolder      = "lanes"
	laneBranchPrefix = "mach-lane/"
	lanesBundle      = "lanes.bundle"
	lanesSaved       = "lanes-saved"
)

var laneNameRE = regexp.MustCompile(`^(?:L\d{1,3}|join)$`)

// LaneSurvey is what a ticket's lanes left.
type LaneSurvey struct {
	Folder         string              `json:"folder"`
	Worktrees      map[string]string   `json:"worktrees"` // lane -> its checkout
	StaleRecords   []string            `json:"stale_records"`
	Branches       map[string]string   `json:"branches"` // branch -> commit
	BundleRefs     []string            `json:"bundle_refs"`
	UnkeptCommits  int                 `json:"unkept_commits"`
	BundleExcludes []string            `json:"bundle_excludes"`
	Uncommitted    map[string][]string `json:"uncommitted"`
	Heads          map[string]*string  `json:"heads"`
	Problems       []string            `json:"problems"`
}

func (l *LaneSurvey) lanesWithFiles() []string {
	var out []string
	for lane := range l.Uncommitted {
		out = append(out, lane)
	}
	slices.Sort(out)
	return out
}

func (l *LaneSurvey) checkouts() []string {
	var out []string
	for _, repo := range l.Worktrees {
		out = append(out, repo)
	}
	slices.Sort(out)
	return out
}

func (l *LaneSurvey) branchNames() []string {
	out := []string{}
	for b := range l.Branches {
		out = append(out, b)
	}
	slices.Sort(out)
	return out
}

// surveyLanes is what the ticket's lanes left; nil when the ticket has no lanes at all, so everything else cleanup
// says and does is as for a ticket without lanes. Problems are refusals: a folder cleanup cannot account for.
func surveyLanes(ctx context.Context, c *cell, excludes []string) *LaneSurvey {
	folder := filepath.Join(c.root, lanesFolder)
	branches := refsUnder(ctx, c.project, "refs/heads/"+laneBranchPrefix+c.id+"/")
	var records []worktree
	for _, w := range worktrees(ctx, c.project) {
		if inside(w.path, folder) {
			records = append(records, w)
		}
	}
	if !isDir(folder) && len(branches) == 0 && len(records) == 0 {
		return nil
	}
	s := &LaneSurvey{Folder: folder, Worktrees: map[string]string{}, StaleRecords: []string{}, Branches: map[string]string{}, BundleRefs: []string{},
		BundleExcludes: append([]string{}, excludes...), Uncommitted: map[string][]string{}, Heads: map[string]*string{}, Problems: []string{}}
	if entries, err := os.ReadDir(folder); err == nil && !isLink(folder) {
		for _, lane := range entries {
			repo := filepath.Join(folder, lane.Name(), "repo")
			if !exists(repo) {
				continue
			}
			if !laneNameRE.MatchString(lane.Name()) || isLink(repo) || !isDir(repo) {
				what := "an unexpected name or not a folder"
				if isLink(repo) {
					what = "a symbolic link"
				}
				s.Problems = append(s.Problems, fmt.Sprintf("%s is not a lane's worktree cleanup knows (%s). Nothing was touched. Move it out of %s to keep "+
					"what it holds, then run cleanup again.", repo, what, c.root))
				continue
			}
			top, err := gitx.At(repo).Top(ctx)
			realRepo, _ := filepath.EvalSymlinks(repo)
			if !exists(filepath.Join(repo, ".git")) || err != nil || top != realRepo {
				s.Problems = append(s.Problems, fmt.Sprintf("%s is not a Git worktree, so nothing else holds what is in it. Nothing was touched. "+
					"Move it out of %s to keep it, then run cleanup again.", repo, c.root))
				continue
			}
			s.Worktrees[lane.Name()] = repo
			var files []string
			for _, line := range statusLines(ctx, repo) {
				if !IsByproduct(strings.Trim(line[3:], `"`)) {
					files = append(files, line[3:])
				}
			}
			if len(files) > 0 {
				s.Uncommitted[lane.Name()] = files
			}
			if head := gitx.At(repo).Head(ctx); head != "" {
				s.Heads[lane.Name()] = &head
			} else {
				s.Heads[lane.Name()] = nil
			}
		}
	}
	for _, w := range records {
		known := false
		for _, repo := range s.Worktrees {
			a, _ := realPath(repo)
			b, _ := realPath(w.path)
			known = known || a == b
		}
		if !known {
			s.StaleRecords = append(s.StaleRecords, w.path) // Git still records it; its folder is gone or unknown
		}
	}
	for _, b := range branches {
		branch := strings.TrimPrefix(b.name, "refs/heads/")
		s.Branches[branch] = b.sha
		s.BundleRefs = append(s.BundleRefs, b.name)
	}
	s.UnkeptCommits = count(ctx, c.project, s.BundleRefs, excludes, len(s.BundleRefs))
	return s
}

// removeLaneWorktrees removes every lane worktree once what they hold is kept. A folder Git will not remove goes with
// the ticket's folder, deleted next, and Git's record of it is dropped by finishLanes.
func removeLaneWorktrees(ctx context.Context, c *cell, s *LaneSurvey) []string {
	var removed []string
	for _, repo := range s.checkouts() {
		_, _ = gitx.At(c.project).Run(ctx, "worktree", "remove", "--force", "--force", repo)
		removed = append(removed, rel(c.project, repo))
	}
	return removed
}

type lanesDone struct {
	deleted []string
	left    []string
}

// finishLanes, once the ticket's folder is gone, drops Git's records of the lane worktrees, then deletes each lane
// branch only if it still points where it did when the survey was made and no worktree elsewhere has it checked out.
func finishLanes(ctx context.Context, c *cell, s *LaneSurvey) lanesDone {
	git := gitx.At(c.project)
	_ = git.Do(ctx, "worktree", "prune")
	done := lanesDone{deleted: []string{}, left: []string{}}
	all := worktrees(ctx, c.project)
	checkedOut := map[string]string{}
	for _, w := range all {
		if inside(w.path, s.Folder) {
			done.left = append(done.left, fmt.Sprintf("Git still records the worktree %s; run git worktree prune once its folder is gone", w.path))
		}
		if w.branch != "" {
			checkedOut[w.branch] = w.path
		}
	}
	for _, branch := range s.branchNames() {
		if !strings.HasPrefix(branch, laneBranchPrefix+c.id+"/") {
			continue
		}
		if path, ok := checkedOut[branch]; ok {
			done.left = append(done.left, fmt.Sprintf("the branch %s was kept: %s has it checked out. Its commits are kept by cleanup too; "+
				"delete it with git branch -D %s once that worktree no longer needs it", branch, path, branch))
			continue
		}
		if git.Do(ctx, "update-ref", "-d", "refs/heads/"+branch, s.Branches[branch]) == nil {
			done.deleted = append(done.deleted, branch)
		} else {
			done.left = append(done.left, fmt.Sprintf("the branch %s was kept: it moved after the archive was made, so its newest commits are only on it. "+
				"Look at them with git log %s", branch, branch))
		}
	}
	return done
}

// LanesResult is what cleanup did with a ticket's lanes, where their work is kept, and how to get it back.
type LanesResult struct {
	WorktreesRemoved       []string          `json:"worktrees_removed"`
	WorktreeRecordsDropped []string          `json:"worktree_records_dropped"`
	Branches               map[string]string `json:"branches"`
	BranchesDeleted        []string          `json:"branches_deleted"`
	Bundle                 *string           `json:"bundle"`
	UncommittedSaved       map[string]string `json:"uncommitted_saved"`
	Left                   []string          `json:"left"`
	Restore                *[]string         `json:"restore"` // nil (null) when there is nothing to bring back, as 0.38.1 ("restore or None")
	Note                   string            `json:"note"`
}

func lanesResult(c *cell, s *LaneSurvey, done lanesDone, archive, defaultName string, inGit []Kept, deleted bool) *LanesResult {
	var removed []string
	for _, repo := range s.checkouts() {
		removed = append(removed, rel(c.project, repo))
	}
	r := &LanesResult{WorktreesRemoved: removed, WorktreeRecordsDropped: s.StaleRecords, Branches: s.Branches, BranchesDeleted: done.deleted,
		UncommittedSaved: map[string]string{}, Left: done.left}
	var restore []string
	main := or(defaultName, "the default branch")
	switch {
	case deleted:
		r.Note = "The ticket was abandoned, so its lanes' work was deleted from this machine with the rest; nothing is kept."
	case archive == "":
		for _, item := range inGit {
			line := fmt.Sprintf("%s%s is kept as %s. To see it: %s. To bring it back: %s", strings.ToUpper(item.Holds[:1]), item.Holds[1:], item.Name, item.Show, item.BringBack)
			if item.FilesBack != "" {
				line += " (or one file: " + item.FilesBack + ")"
			}
			restore = append(restore, line+".")
			if strings.Contains(item.Name, "/lane-files/") {
				parts := strings.Split(item.Name, "/")
				r.UncommittedSaved[parts[len(parts)-2]] = item.Name
			}
		}
		r.Note = "No archive is kept. Every lane commit that is not on " + main + " and every lane's uncommitted file is kept in Git under refs/mach/; no lane's checked-out tree is."
	default:
		if s.UnkeptCommits > 0 {
			bundle := c.id + "/" + lanesBundle
			r.Bundle = &bundle
			restore = append(restore, fmt.Sprintf("The lane branches' %d commit(s) that are not on %s are saved in the archive. To bring the branches back: "+
				"tar -xzf %s %s && git fetch %s 'refs/heads/%s%s/*:refs/heads/%s%s/*'", s.UnkeptCommits, main, archive, bundle, bundle, laneBranchPrefix, c.id, laneBranchPrefix, c.id))
		}
		for _, lane := range s.lanesWithFiles() {
			folder := c.id + "/" + lanesSaved + "/" + lane
			r.UncommittedSaved[lane] = folder + "/"
			head := "(not recorded)"
			if h := s.Heads[lane]; h != nil {
				head = *h
			}
			first := ""
			if r.Bundle != nil {
				first = " (bring the branches back first)"
			}
			restore = append(restore, fmt.Sprintf("Lane %s's uncommitted files are saved under %s/ in the archive, made against commit %s. To put them back%s: "+
				"tar -xzf %s %s, then git worktree add <a folder> %s, and in that folder git apply <the project>/%s/uncommitted.patch and copy in the files under %s/untracked/.",
				lane, folder, head, first, archive, folder, head, folder, folder))
		}
		r.Note = "Every lane commit that is not on " + main + " and every lane's uncommitted file is in the archive; no lane's checked-out tree is."
	}
	if len(restore) > 0 {
		r.Restore = &restore
	}
	return r
}

func or(s, otherwise string) string {
	if s == "" {
		return otherwise
	}
	return s
}
