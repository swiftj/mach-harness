package cleanup

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"mach/internal/config"
	"mach/internal/gitx"
	"mach/internal/refusal"
	"mach/internal/store"
	"mach/internal/work"
	"mach/internal/workspace"
)

// Kept is one thing cleanup kept in Git: what it holds and the exact commands that show it, bring it back and delete it.
type Kept struct {
	Kind      string `json:"kind"` // "branch" or "ref"
	Name      string `json:"name"`
	Commit    string `json:"commit"`
	Holds     string `json:"holds"`
	Show      string `json:"show"`
	BringBack string `json:"bring_back"`
	Delete    string `json:"delete"`
	FilesBack string `json:"files_back,omitzero"`
}

func keptEntry(project, name, commit, holds string, excludes []string, files bool) Kept {
	where := fmt.Sprintf(`git -C "%s"`, project)
	show := where + " log --stat " + name + " -n 20"
	if len(excludes) > 0 {
		show = where + " log --stat " + name + " --not " + strings.Join(excludes, " ")
	}
	k := Kept{Kind: "ref", Name: name, Commit: commit, Holds: holds, Show: show,
		BringBack: where + " branch recovered/" + strings.TrimPrefix(name, "refs/mach/") + " " + name, Delete: where + " update-ref -d " + name}
	if files {
		k.FilesBack = where + " checkout " + name + " -- <path>"
	}
	return k
}

// keptHolds is what a ref MACH kept for a ticket holds, by where it is.
func keptHolds(ref string) string {
	switch {
	case strings.Contains(ref, "/lanes-set-aside/"):
		return "a lane's commits that are on no other branch"
	case strings.Contains(ref, "/lane-files/"):
		return "a lane's uncommitted files, as one commit on top of the lane's last commit"
	case strings.Contains(ref, "-lanes/"):
		return "a lane's work, set aside by a re-plan"
	case strings.HasPrefix(ref, cellFilesPrefix):
		return "the ticket's uncommitted files, as one commit on top of the branch"
	}
	return "the branch as it was before a re-plan, with any uncommitted files as a commit on top"
}

type made struct {
	ref, commit, holds string
	files              bool
}

func filesHeld(paths []string) string {
	shown := strings.Join(paths[:min(5, len(paths))], ", ")
	if len(paths) > 5 {
		shown += ", ..."
	}
	return shown
}

// keepWorkInGit, with no archive kept, keeps in Git what only the ticket's and the lanes' checkouts hold, before
// anything is removed: uncommitted files as a commit under a ref (as the build station keeps a lane's files), and a
// lane branch's commits nothing else reaches under refs/mach/lanes-set-aside/<ticket>/<lane>/<n>.
func keepWorkInGit(ctx context.Context, c *cell, p *Plan) ([]made, error) {
	var out []made
	keep := func(repo, prefix, message, holds string) error {
		ref := nextRef(ctx, repo, prefix)
		saved, err := work.SetAside(ctx, repo, ref, message)
		if err != nil {
			return refusal.Newf("files-not-kept", "The uncommitted files in %s could not be kept in Git as %s (%v). Nothing was removed.", repo, ref, err)
		}
		if saved != nil {
			out = append(out, made{saved.Ref, saved.Commit, fmt.Sprintf(holds, filesHeld(saved.Paths)), true})
		}
		return nil
	}
	if len(p.Uncommitted) > 0 && c.isolated() && isDir(c.repo) {
		if err := keep(c.repo, cellFilesPrefix+c.id, fmt.Sprintf("Uncommitted files of %s, kept by cleanup [%s]", c.id, c.id),
			"the ticket's uncommitted files (%s), as one commit on top of the branch"); err != nil {
			return out, err
		}
	}
	if p.Lanes == nil {
		return out, nil
	}
	for _, lane := range p.Lanes.lanesWithFiles() {
		if err := keep(p.Lanes.Worktrees[lane], "refs/mach/lane-files/"+c.id+"/"+lane, fmt.Sprintf("Uncommitted files in lane %s, kept by cleanup [%s]", lane, c.id),
			"lane "+lane+"'s uncommitted files (%s), as one commit on top of the lane's last commit"); err != nil {
			return out, err
		}
	}
	excludes := slices.Clone(p.defaultRef)
	if p.KeepBranch && p.Branch != nil {
		excludes = append(excludes, "refs/heads/"+*p.Branch)
	}
	for _, branch := range p.Lanes.branchNames() {
		sha := p.Lanes.Branches[branch]
		lane := branch[strings.LastIndex(branch, "/")+1:]
		if count(ctx, c.project, []string{sha}, excludes, 1) == 0 {
			continue
		}
		ref := nextRef(ctx, c.project, "refs/mach/lanes-set-aside/"+c.id+"/"+lane)
		if gitx.At(c.project).Do(ctx, "update-ref", ref, sha, "") != nil {
			var so []string
			for _, m := range out {
				so = append(so, m.ref)
			}
			return out, refusal.Newf("lane-commits-not-kept", "Lane %s's commits could not be kept in Git as %s. Nothing was removed; what was kept so far stays: %s.",
				lane, ref, or(strings.Join(so, ", "), "nothing yet"))
		}
		out = append(out, made{ref, sha, "the commits of the branch " + branch + " that are on no other branch", false})
	}
	return out, nil
}

// KeptRefs is where the work MACH kept for a ticket under refs/mach/ is after a cleanup that kept the archive.
type KeptRefs struct {
	Refs      []string `json:"refs"`
	Bundle    *string  `json:"bundle"`
	Where     string   `json:"where"`
	BringBack *string  `json:"bring_back"`
}

func keptRefsResult(id, archive string, p *Plan, bundled bool) *KeptRefs {
	if len(p.KeptRefs) == 0 {
		return nil
	}
	if !bundled {
		return &KeptRefs{Refs: p.KeptRefs, Where: fmt.Sprintf("Every commit the refs MACH kept for %s held is already on %s, so none needed the archive.", id,
			or(deref(p.DefaultBranch), "the default branch"))}
	}
	member := id + "/replans.bundle"
	bring := fmt.Sprintf("tar -xzf %s %s && ", archive, member)
	if p.Would.BundleBranch { // what replans.bundle builds on, bundled too
		first := id + "/branch.bundle"
		bring = fmt.Sprintf("tar -xzf %s %s %s && git fetch %s %s:%s && ", archive, first, member, first, deref(p.Branch), deref(p.Branch))
	}
	bring += "git fetch " + member + " 'refs/mach/*:refs/mach/*'"
	return &KeptRefs{Refs: p.KeptRefs, Bundle: &member, Where: fmt.Sprintf("Every ref MACH kept for %s (%d) is in the archive %s, in %s, under its own name.",
		id, len(p.KeptRefs), archive, member), BringBack: &bring}
}

// Result is what a cleanup did.
type Result struct {
	Status             string       `json:"status"` // "CLEANED"
	TicketID           string       `json:"ticket_id"`
	Outcome            string       `json:"outcome"`
	MergedAs           *string      `json:"merged_as"`
	Archive            *string      `json:"archive"`
	ArchiveMembers     int          `json:"archive_members"`
	DeletedForGood     *Deletes     `json:"deleted_for_good,omitzero"`
	InWords            string       `json:"in_words,omitzero"`
	ArchiveKept        ArchiveKept  `json:"archive_kept"`
	RaisedToPerson     Raised       `json:"raised_to_person"`
	MissingFiles       []string     `json:"missing_files,omitzero"`
	MissingNote        *string      `json:"missing_note,omitzero"`
	Bundle             *string      `json:"bundle"`
	Restore            *string      `json:"restore"`
	Removed            []string     `json:"removed"`
	Branch             *string      `json:"branch"`
	BranchDeleted      bool         `json:"branch_deleted"`
	BranchNote         *string      `json:"branch_note"`
	ReplansBundle      *string      `json:"replans_bundle"`
	ReplanRefsDeleted  []string     `json:"replan_refs_deleted"`
	ReplanNote         *string      `json:"replan_note"`
	KeptRefs           *KeptRefs    `json:"kept_refs"`
	KeptInGit          []Kept       `json:"kept_in_git"`
	WayBack            *WayBack     `json:"way_back,omitzero"`
	Forget             string       `json:"forget,omitzero"`
	ArchivesFromBefore *OldArchives `json:"archives_from_before,omitzero"`
	SettingNote        string       `json:"setting_note,omitzero"`
	Record             *RunRecord   `json:"record"`
	RunLog             string       `json:"run_log"`
	Published          *Published   `json:"published"`
	ObserveDue         bool         `json:"observe_due"`
	FinishedSince      int          `json:"finished_since_last_observe_pass"`
	Next               string       `json:"next"`
	Lanes              *LanesResult `json:"lanes,omitzero"`
}

func (r *Result) Words() string {
	var b strings.Builder
	fmt.Fprintf(&b, "Cleaned up %s (%s).\n", r.TicketID, r.Outcome)
	if r.InWords != "" {
		b.WriteString(r.InWords + "\n")
	}
	b.WriteString(r.ArchiveKept.Reason + "\n")
	if len(r.Removed) > 0 {
		b.WriteString("Removed: " + strings.Join(r.Removed, ", ") + "\n")
	}
	if r.BranchNote != nil {
		b.WriteString(*r.BranchNote + "\n")
	}
	if r.Restore != nil {
		b.WriteString(*r.Restore + "\n")
	}
	for _, k := range r.KeptInGit {
		fmt.Fprintf(&b, "Kept in Git: %s, %s. To see it: %s. To bring it back: %s.\n", k.Name, k.Holds, k.Show, k.BringBack)
	}
	if r.WayBack != nil {
		b.WriteString("Kept a way back: the ticket's folder in " + r.WayBack.Folder)
		if r.WayBack.Ref != nil {
			b.WriteString(" and the branch's last commit as " + *r.WayBack.Ref)
		}
		b.WriteString(", " + r.WayBack.Why + " (" + r.WayBack.Reopen + ").\n")
	}
	if r.ArchivesFromBefore != nil {
		b.WriteString(r.ArchivesFromBefore.Note + "\n")
	}
	b.WriteString(r.Next)
	return b.String()
}

// Run cleans up one ticket as its plan says, once every gate opened: archive (when one is made) and check it, keep in
// Git what only the checkouts hold (when none is kept), then remove the checkouts, the ticket's folder and its local
// branch, and append the run record. It never merges, never pushes, never deletes a remote branch and never touches
// code in the project's own folder.
func Run(ctx context.Context, t *work.Ticket, cfg *config.Config, req Request, now func() time.Time) (*Result, error) {
	project := t.Project
	c, err := openCell(project, t.ID)
	if err != nil {
		return nil, err
	}
	p := survey(ctx, c, cfg, req)
	if len(p.Refusals) > 0 {
		message := p.Refusals[0]
		if len(p.Refusals) > 1 {
			message = "\n- " + strings.Join(p.Refusals, "\n- ")
		}
		return nil, refusal.New("cleanup-refused", message).Then("Resolve each refusal; do not work around it.")
	}
	abandoning := req.Abandon != nil
	d := p.ArchiveDecision
	keep, forGood := d.Kept, p.DeletesForGood
	var target, archive string
	if p.Would.Archive != nil {
		target = nextArchive(project, c.id)
		archive = rel(project, target)
	}
	record := runRecord(c, p, store.Stamp(now()), archive)
	bundled := p.Would.BundleBranch
	excludes := p.defaultRef
	var members []string
	// A merged ticket always keeps a way back (0.51.0): its branch's last commit now, its folder once it is known whether
	// an archive is kept here.
	wayBack := !abandoning
	if wayBack {
		if err := keepTip(ctx, c, p); err != nil {
			return nil, err
		}
	}
	var log []byte
	if target != "" || wayBack {
		// The ticket's folder is about to be deleted, so cleanup's own lifecycle records go only into the archived copy
		// of the log, after closing any visit still open. If archiving fails nothing claims the cleanup happened.
		closing := "closed"
		if abandoning {
			closing = "abandoned"
		}
		log = t.Log().Closing(closing, []work.ClosingEvent{
			{Type: work.GateEvaluated, Station: "cleanup", Data: map[string]any{"gate": "cleanup.run", "outcome": "pass", "reason_code": nil, "overridden_by_reason": false}},
			{Type: work.Entered, Station: "cleanup", Data: map[string]any{"stage": p.Stage}},
			{Type: "cleanup.completed", Station: "cleanup", Data: map[string]any{"outcome": p.Outcome, "archive": archive, "bundle": bundled, "uncommitted_saved": len(p.Uncommitted) > 0}},
			{Type: work.Exited, Station: "cleanup", Data: map[string]any{"outcome": p.Outcome}},
		})
	}
	if target != "" {
		in := archiveInput{target: target, dirty: len(p.Uncommitted) > 0, mergedAs: deref(p.MergedAs), log: log, lanes: p.Lanes}
		if bundled {
			in.branchFrom = nonNil(excludes)
		}
		if p.Would.BundleReplans {
			in.replans, in.replanNot = p.KeptRefs, p.KeptExcludes
		}
		if members, err = writeArchive(ctx, c, in, now()); err != nil {
			return nil, err
		}
	}
	// With no archive kept here, what only the checkouts hold goes into Git before anything is removed.
	var kept []made
	if !keep && !forGood {
		kept, err = keepWorkInGit(ctx, c, p)
		if err == nil && len(kept) > 0 && c.isolated() && workspace.IsClone(c.repo) {
			// A clone's checkouts kept their files under refs in the clone's own Git: the project takes them before the clone goes.
			if syncErr := workspace.SyncOut(ctx, project, c.repo, c.info.Branch); syncErr != nil {
				err = refusal.Newf("checkout-sync-failed", "%v Nothing was removed.", syncErr)
			}
		}
		if err != nil {
			if target != "" {
				_ = os.Remove(target) // nothing was removed, so nothing is lost; the next run writes it again
			}
			return nil, err
		}
	}
	var published *Published
	if target != "" && !forGood {
		// The archive is written and checked: a team that keeps its evidence elsewhere gets it now (records.publish_command).
		// A failure never stops cleanup, and never loses the archive it failed to send.
		published = publish(ctx, project, cfg, c.id, target)
		if !keep {
			if published != nil && published.OK {
				_ = os.Remove(target)
				d.Published, d.Reason, archive = boolPtr(true), d.Reason+" The archive was sent by records.publish_command and is not kept here.", ""
			} else {
				d.Kept, d.Published = true, boolPtr(false)
				d.Reason += " records.publish_command did not send the archive, so it is kept here: nothing it held is lost."
			}
		} else if published != nil {
			d.Published = boolPtr(published.OK)
		}
	} else if _, problem := publishCommand(cfg); problem != "" && !forGood {
		published = &Published{Note: &problem}
	}
	record.RecordsPublish, record.Archive = published, ptr(archive)
	var way *WayBack
	if wayBack {
		way = wayBackPlan(c, p, archive != "")
		if archive != "" {
			way.Folder = archive
			_ = os.Remove(keptCopy(project, c.id)) // the archive kept here holds the folder now; an earlier kept copy is stale
		} else if err := keepFolder(ctx, c, log, deref(p.MergedAs), now()); err != nil {
			return nil, err
		}
	}

	keptWords := "No archive is kept, and what only the checkouts held is kept in Git; the run record is not written yet. Fix the cause and run cleanup again."
	if archive != "" {
		keptWords = "The archive is at " + archive + "; the run record is not written yet. Fix the cause and run cleanup again."
	}
	root, err := lockedRoot(project, c.id) // asked again, immediately before deleting
	if err != nil {
		return nil, err
	}
	removed := []string{}
	if c.isolated() {
		switch {
		case workspace.IsClone(c.repo): // a clone: deleting its folder removes it; nothing of it is in the project's .git
			if err := workspace.Remove(ctx, project, c.repo); err != nil {
				return nil, refusal.Newf("cell-worktree-not-removed", "MACH could not remove the ticket's clone: %v. %s", err, keptWords)
			}
			removed = append(removed, rel(project, c.repo))
		case exists(c.repo) && !recorded(ctx, project, c.repo) && string(p.RemovalRefusedBefore) != "null":
			// An earlier cleanup's removal was refused part of the way after Git had already let go of the checkout: what
			// is left is only what Git could not delete then (its files are in the commit, and nothing uncommitted was
			// there, or the gate would have stopped it). Git cannot remove it any more, so cleanup does.
			if err := os.RemoveAll(c.repo); err != nil {
				return nil, removalRefused(c, t, err.Error(), keptWords, now())
			}
			_ = gitx.At(project).Do(ctx, "worktree", "prune")
			removed = append(removed, rel(project, c.repo))
		case exists(c.repo):
			res, err := gitx.At(project).Run(ctx, "worktree", "remove", "--force", c.repo)
			if err != nil || !res.OK() || exists(c.repo) {
				return nil, removalRefused(c, t, strings.TrimSpace(or(strings.TrimSpace(res.Stderr), res.Stdout)), keptWords, now())
			}
			removed = append(removed, rel(project, c.repo))
		default:
			_ = gitx.At(project).Do(ctx, "worktree", "prune") // the folder is already gone; drop Git's stale record so the branch is free
		}
	}
	if p.Lanes != nil {
		removed = append(removed, removeLaneWorktrees(ctx, c, p.Lanes)...)
	}
	if err := os.RemoveAll(root); err != nil {
		return nil, refusal.Newf("cell-folder-not-removed", "Could not remove %s: %v. %s", root, err, keptWords)
	}
	removed = append(removed, rel(project, root))
	var lanes lanesDone
	if p.Lanes != nil {
		lanes = finishLanes(ctx, c, p.Lanes)
	}
	archives := archiveFolder(project)
	for _, name := range p.Would.DeleteArchives { // an abandoned ticket's earlier archives go with the rest of its work
		path := filepath.Join(project, name)
		if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() && (filepath.Dir(path) == archives || path == keptCopy(project, c.id)) && os.Remove(path) == nil {
			removed = append(removed, name)
		}
	}

	res := &Result{Status: "CLEANED", TicketID: c.id, Outcome: p.Outcome, MergedAs: p.MergedAs, ArchiveMembers: len(members), RaisedToPerson: p.RaisedToPerson,
		Removed: removed, Branch: p.Branch, ReplanRefsDeleted: []string{}, KeptInGit: []Kept{}, RunLog: ".factory/archive/" + RunLog, Published: published, WayBack: way}
	if p.Would.DeleteBranch != nil {
		flag := strings.Fields(*p.Would.DeleteBranch)[2]
		out, err := gitx.At(project).Run(ctx, "branch", flag, c.info.Branch)
		res.BranchDeleted = err == nil && out.OK()
		if !res.BranchDeleted {
			note := fmt.Sprintf("git kept the branch %s: %s Delete it yourself", c.info.Branch, strings.TrimSpace(out.Stderr))
			if abandoning {
				note += "."
			} else {
				note += " once the project's own folder has the merge."
			}
			res.BranchNote = &note
		}
	}
	// The archive is written and checked: only now are the kept refs deleted, each only if it still points where it did
	// when planned.
	res.ReplanRefsDeleted = deleteKept(ctx, project, c.id, p.Would.DeleteKept, p.KeptTips)
	var left []string
	for _, ref := range p.Would.DeleteKept {
		if !slices.Contains(res.ReplanRefsDeleted, ref) {
			left = append(left, ref)
		}
	}
	if len(left) > 0 {
		note := fmt.Sprintf("git kept the re-plan refs %s; their commits are in the archive. Delete them yourself with git update-ref -d.", strings.Join(left, ", "))
		if forGood {
			note = fmt.Sprintf("git kept the refs %s: they moved since the plan was made. Delete them with git update-ref -d.", strings.Join(left, ", "))
		}
		res.ReplanNote = &note
	}

	// What stays in Git for a person to look at or bring back, each with the commands that do it.
	if !keep {
		for _, ref := range p.KeptRefs {
			if sha, err := gitx.At(project).Out(ctx, "rev-parse", "--verify", "-q", ref); err == nil && sha != "" {
				res.KeptInGit = append(res.KeptInGit, keptEntry(project, ref, sha, keptHolds(ref), excludes, strings.Contains(ref, "/lane-files/")))
			}
		}
		for _, m := range kept {
			res.KeptInGit = append(res.KeptInGit, keptEntry(project, m.ref, m.commit, m.holds, excludes, m.files))
		}
	}
	if forGood { // an abandoned ticket: what was deleted, for a reader that tells a removed ticket from an unreadable one
		record.Deleted = &Deleted{Cell: true, Branch: res.BranchDeleted, Refs: len(res.ReplanRefsDeleted), Archives: nonNil(p.Would.DeleteArchives),
			UnmergedCommits: p.Deletes.UnmergedCommits, UncommittedFiles: p.Deletes.UncommittedFiles}
		res.DeletedForGood = p.Deletes
		res.InWords = strings.Replace(strings.Replace(p.InWords, "deletes its work", "deleted its work", 1), " go, ", " went, ", 1)
	}
	record.RaisedToPerson = p.RaisedToPerson.Codes()
	record.ArchiveKept = ArchiveKept{Kept: d.Kept, Setting: d.Setting, ChosenBy: d.ChosenBy, Published: d.Published, Reason: d.Reason}
	if len(res.KeptInGit) > 0 {
		k := &KeptInGit{Refs: []RefCommit{}}
		for _, item := range res.KeptInGit {
			k.Refs = append(k.Refs, RefCommit{Ref: item.Name, Commit: item.Commit})
		}
		record.KeptInGit = k
		res.Forget = fmt.Sprintf("mach cleanup forget %s lists what is kept for this ticket; with --confirm it deletes it.", c.id)
	}
	if err := store.Append(filepath.Join(archives, RunLog), record); err != nil {
		return nil, fmt.Errorf("appending the run record: %w", err)
	}
	res.Record, res.ArchiveKept, res.Archive = record, record.ArchiveKept, ptr(archive)
	if len(p.MissingFiles) > 0 {
		res.MissingFiles, res.MissingNote = p.MissingFiles, p.MissingNote
	}
	if bundled && archive != "" {
		b := c.id + "/branch.bundle"
		res.Bundle = &b
		res.Restore = ptr(fmt.Sprintf("The branch's %d unmerged commit(s) are saved in the archive. To restore: tar -xzf %s %s && git fetch %s %s:%s",
			p.UnmergedCommits, archive, b, b, c.info.Branch, c.info.Branch))
	}
	if p.Would.BundleReplans && archive != "" {
		res.ReplansBundle = ptr(c.id + "/replans.bundle")
	}
	if keep {
		res.KeptRefs = keptRefsResult(c.id, archive, p, p.Would.BundleReplans)
	}
	res.ObserveDue, res.FinishedSince = observeDue(project, cfg)
	madeArchive := ""
	if archive != "" {
		madeArchive = target
	}
	res.ArchivesFromBefore = noteOldArchives(project, p.ArchiveDecision.Setting, madeArchive, now())
	res.SettingNote = p.ArchiveDecision.SettingNote
	state := "closed"
	if abandoning {
		state = "closed, with the label 'abandoned'"
	}
	res.Next = fmt.Sprintf("Set the ticket %s to %s, using the ticket skill.", c.id, state)
	if res.ObserveDue {
		res.Next += fmt.Sprintf(" Then an observe pass is due (%d tickets have finished since the last one): run the observe skill with --auto.", res.FinishedSince)
	}
	if p.Lanes != nil {
		var laneKept []Kept
		for _, k := range res.KeptInGit {
			if strings.Contains(k.Name, "lane") {
				laneKept = append(laneKept, k)
			}
		}
		res.Lanes = lanesResult(c, p.Lanes, lanes, archive, deref(p.DefaultBranch), laneKept, forGood)
	}
	return res, nil
}

// deleteKept deletes the refs MACH kept for this ticket, each only when it still points where it did when planned and
// is under the ticket's own prefixes.
func deleteKept(ctx context.Context, project, id string, refs []string, planned map[string]string) []string {
	deleted := []string{}
	for _, ref := range refs {
		sha := planned[ref]
		own := ref == landedRef(id) || slices.ContainsFunc(KeptPrefixes(id), func(prefix string) bool { return strings.HasPrefix(ref, prefix) })
		if sha != "" && own && gitx.At(project).Do(ctx, "update-ref", "-d", ref, sha) == nil {
			deleted = append(deleted, ref)
		}
	}
	return deleted
}

// recorded reports whether Git still records repo as one of the project's worktrees.
func recorded(ctx context.Context, project, repo string) bool {
	want, _ := realPath(repo)
	for _, w := range worktrees(ctx, project) {
		if got, _ := realPath(w.path); got == want {
			return true
		}
	}
	return false
}
