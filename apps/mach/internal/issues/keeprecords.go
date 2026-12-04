package issues

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"mach/internal/config"
	"mach/internal/gitx"
	"mach/internal/issues/rules"
)

// MACH's records kept in Git, for a machine that resets (git.keep_records, off by default). Product Studio's drafts
// and its record of what was handed over, the local tickets, and the intake ledger live under .factory/, which the
// installer keeps out of Git: on a machine that is reset they are lost. With git.keep_records true, MACH adds exactly
// those records to Git (past the ignore rules) and commits them on the branch the project's own folder has checked
// out, at the end of each command that changed them. MACH never pushes. The commit runs the project's own hooks; it
// commits only these paths, whatever else is staged; and it never commits in the middle of a merge, rebase or
// cherry-pick, or on a detached HEAD. A failure never fails the command.

// KeptRecords are the paths kept in Git.
var KeptRecords = []string{
	".factory/studio/draft",
	".factory/studio/issues.json",
	".factory/studio/ideas.json",
	".factory/studio/requests.json",
	".factory/studio/requests",
	".factory/studio/shipped.json",
	".factory/studio/replaced",
	".factory/tickets",
	".factory/intake/ledger.json",
	".factory/intake/received",
}

// KeepRecordsMessage is the commit's message.
const KeepRecordsMessage = "MACH records: Product Studio drafts, tickets and the intake ledger (git.keep_records)"

var busyStates = []string{"MERGE_HEAD", "rebase-merge", "rebase-apply", "CHERRY_PICK_HEAD", "REVERT_HEAD", "BISECT_LOG"}

// keepRecordsOn is git.keep_records; anything but true, or settings that cannot be read, is off.
func keepRecordsOn(project string) bool {
	cfg, err := config.Load(project)
	if err != nil {
		return false
	}
	on, set := rules.Raw(cfg.Git.Rest).Bool("keep_records")
	return set && on
}

// KeepRecords commits MACH's records if the setting is on and they changed. It answers "" when there was nothing to
// do or it was committed; otherwise one sentence saying why they were not committed this time.
func KeepRecords(ctx context.Context, project string) string {
	if !keepRecordsOn(project) {
		return ""
	}
	repo := gitx.At(project)
	if inside, _ := repo.Out(ctx, "rev-parse", "--is-inside-work-tree"); inside != "true" {
		return ""
	}
	top, _ := repo.Top(ctx)
	if a, b := realPath(top), realPath(project); a != b {
		return "" // the project is a folder inside a larger repository: its records are not this repository's to commit
	}
	if repo.Branch(ctx) == "" {
		return "MACH did not commit its records: the project's own folder is not on a branch. They are committed by the next change once it is."
	}
	gitDir, _ := repo.Out(ctx, "rev-parse", "--git-dir")
	if !filepath.IsAbs(gitDir) {
		gitDir = filepath.Join(project, gitDir)
	}
	for _, name := range busyStates {
		if exists(filepath.Join(gitDir, name)) {
			return "MACH did not commit its records: a merge, rebase or cherry-pick is in progress in the project's own folder. " +
				"They are committed by the next change once it is finished."
		}
	}
	files := recordFiles(project)
	for start := 0; start < len(files); start += 200 {
		res, err := repo.Run(ctx, append([]string{"add", "--force", "--"}, files[start:min(start+200, len(files))]...)...)
		if err != nil || !res.OK() {
			return "MACH could not add its records to Git this time: " + oneLine(res.Output()) + " The next change adds them."
		}
	}
	for _, path := range tracked(ctx, repo) { // a record changed or removed since it was last committed
		if res, err := repo.Run(ctx, "add", "--update", "--", path); err != nil || !res.OK() {
			return "MACH could not add its records to Git this time: " + oneLine(res.Output()) + " The next change adds them."
		}
	}
	paths := tracked(ctx, repo)
	if len(paths) == 0 || repo.Has(ctx, append([]string{"diff", "--cached", "--quiet", "HEAD", "--"}, paths...)...) {
		return ""
	}
	res, err := repo.Run(ctx, append([]string{"commit", "--quiet", "--only", "-m", KeepRecordsMessage, "--"}, paths...)...)
	if err != nil || !res.OK() {
		return "MACH could not commit its records this time: " + oneLine(res.Output()) + " The next change commits them."
	}
	return ""
}

func realPath(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return p
}

// recordFiles are every record file on disk under the kept paths: plain files only (a symbolic link is never followed
// or kept), without lock files and files half written.
func recordFiles(project string) []string {
	var found []string
	for _, path := range KeptRecords {
		start := filepath.Join(project, filepath.FromSlash(path))
		info, err := os.Lstat(start)
		if err != nil || info.Mode()&fs.ModeSymlink != 0 {
			continue
		}
		var candidates []string
		if info.Mode().IsRegular() {
			candidates = []string{start}
		} else if info.IsDir() {
			_ = filepath.WalkDir(start, func(p string, d fs.DirEntry, err error) error {
				if err != nil {
					return nil
				}
				if d.Type()&fs.ModeSymlink != 0 {
					if d.IsDir() {
						return filepath.SkipDir
					}
					return nil
				}
				if d.Type().IsRegular() {
					candidates = append(candidates, p)
				}
				return nil
			})
		}
		for _, p := range candidates {
			name := filepath.Base(p)
			if name == "lock" || strings.HasSuffix(name, ".lock") || strings.HasSuffix(name, ".tmp") {
				continue
			}
			rel, err := filepath.Rel(project, p)
			if err == nil {
				found = append(found, filepath.ToSlash(rel))
			}
		}
	}
	sort.Strings(found)
	return found
}

// tracked are the kept paths with something to commit: in the index now, or in the last commit (a record deleted
// since).
func tracked(ctx context.Context, repo gitx.Repo) []string {
	var out []string
	for _, path := range KeptRecords {
		listed, _ := repo.Out(ctx, "ls-files", "--", path)
		inHead, _ := repo.Out(ctx, "ls-tree", "-r", "--name-only", "HEAD", "--", path)
		if listed != "" || inHead != "" {
			out = append(out, path)
		}
	}
	return out
}

func oneLine(text string) string {
	words := rules.OneLine(text)
	if words == "" {
		return "Git gave no reason."
	}
	if rules.Runes(words) > 300 {
		return rules.Cut(words, 300) + "…"
	}
	return words
}
