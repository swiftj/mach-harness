package cleanup

import (
	"context"
	"encoding/json/jsontext"
	"fmt"
	"slices"
	"strings"

	"mach/internal/config"
	"mach/internal/gitx"
)

// minReason is the shortest reason an abandon is given.
const minReason = 10

var doneStages = []string{"approved", "merged"}

// Request is what a person asked of one cleanup.
type Request struct {
	Abandon  *string // the reason, when the ticket is being abandoned on a person's word
	MergedAs string  // the commit a squash or rebase merge of this ticket created
	Archive  string  // "keep" (--keep-archive), "drop" (--no-archive) or "" for the setting
}

// Would is what a cleanup would do.
type Would struct {
	Archive        *string  `json:"archive"`
	ArchiveMembers []string `json:"archive_members"`
	RemoveWorktree *string  `json:"remove_worktree"`
	RemoveFolder   string   `json:"remove_folder"`
	BundleBranch   bool     `json:"bundle_branch"`
	DeleteBranch   *string  `json:"delete_branch"`
	BundleReplans  bool     `json:"bundle_replans"`
	DeleteKept     []string `json:"delete_replan_refs"`
	AppendRecord   string   `json:"append_record"`
	DeleteArchives []string `json:"delete_archives,omitzero"`
	// Present only for a ticket built in lanes.
	RemoveLaneWorktrees     []string `json:"remove_lane_worktrees,omitzero"`
	DropLaneWorktreeRecords []string `json:"drop_lane_worktree_records,omitzero"`
	BundleLanes             *bool    `json:"bundle_lanes,omitzero"`
	DeleteLaneBranches      []string `json:"delete_lane_branches,omitzero"`
	SaveLaneUncommitted     []string `json:"save_lane_uncommitted,omitzero"`
}

// Deletes is what an abandoned ticket's cleanup deletes for good.
type Deletes struct {
	UnmergedCommits  int    `json:"unmerged_commits"`
	UncommittedFiles int    `json:"uncommitted_files"`
	LaneCommits      int    `json:"lane_commits"`
	Refs             int    `json:"refs"`
	Branch           string `json:"branch"`
}

// Plan is what a cleanup would do and whether it may: every gate checked, nothing changed. `mach cleanup plan` says
// it and `mach cleanup run` obeys it.
type Plan struct {
	TicketID             string            `json:"ticket_id"`
	Allowed              bool              `json:"allowed"`
	Refusals             []string          `json:"refusals"`
	Outcome              string            `json:"outcome"` // "merged" or "abandoned"
	AbandonReason        *string           `json:"abandon_reason"`
	Stage                string            `json:"stage"`
	Isolation            string            `json:"isolation"`
	Branch               *string           `json:"branch"`
	DefaultBranch        *string           `json:"default_branch"`
	Merged               *bool             `json:"merged"`
	MergedInto           *string           `json:"merged_into"`
	MergedAs             *string           `json:"merged_as"`
	UnmergedCommits      int               `json:"unmerged_commits"`
	Uncommitted          []string          `json:"uncommitted"`
	MissingFiles         []string          `json:"missing_files"`
	RemovalRefusedBefore jsontext.Value    `json:"removal_refused_before"`
	MissingNote          *string           `json:"missing_note"`
	KeptRefs             []string          `json:"replan_refs"`
	KeptTips             map[string]string `json:"replan_tips"`
	KeptToBundle         int               `json:"replan_commits_to_bundle"`
	KeptExcludes         []string          `json:"replan_bundle_excludes"`
	Would                Would             `json:"would"`
	Never                string            `json:"never"`
	Lanes                *LaneSurvey       `json:"lanes,omitzero"`
	RaisedToPerson       Raised            `json:"raised_to_person"`
	ArchiveDecision      Decision          `json:"archive_decision"`
	KeepBranch           bool              `json:"keep_branch"`
	KeepInGit            []string          `json:"keep_in_git"`
	ArchiveThen          *string           `json:"archive_then"`
	WayBack              *WayBack          `json:"way_back,omitzero"` // a merged ticket: what is kept so it can be opened again
	DeletesForGood       bool              `json:"deletes_for_good,omitzero"`
	Deletes              *Deletes          `json:"deletes,omitzero"`
	InWords              string            `json:"in_words,omitzero"`
	Next                 string            `json:"next,omitzero"`

	branchTip  string
	landedTip  string // where refs/mach/landed/<ticket> points, from an earlier cleanup; "" when it is not there
	defaultRef []string
	request    Request
}

func (p *Plan) Words() string {
	var b strings.Builder
	if p.InWords != "" {
		b.WriteString(p.InWords + "\n")
	}
	if !p.Allowed {
		b.WriteString("Not allowed yet:\n")
		for _, r := range p.Refusals {
			b.WriteString("- " + r + "\n")
		}
	} else {
		if p.Would.Archive != nil {
			fmt.Fprintf(&b, "Archive: %s (%d files)\n", *p.Would.Archive, len(p.Would.ArchiveMembers))
		} else {
			b.WriteString("No archive is kept.\n")
		}
		if p.Would.RemoveWorktree != nil {
			fmt.Fprintf(&b, "Remove the checkout %s\n", *p.Would.RemoveWorktree)
		}
		fmt.Fprintf(&b, "Remove the folder %s\n", p.Would.RemoveFolder)
		if p.Would.DeleteBranch != nil {
			fmt.Fprintf(&b, "Run %s\n", *p.Would.DeleteBranch)
		}
		for _, k := range p.KeepInGit {
			b.WriteString("Keep in Git: " + k + "\n")
		}
		if p.WayBack != nil {
			b.WriteString(p.WayBack.words() + "\n")
		}
	}
	if p.Next != "" {
		b.WriteString(p.Next)
	}
	return strings.TrimRight(b.String(), "\n")
}

func boolPtr(b bool) *bool { return &b }

// survey checks every gate and says what a cleanup would do. It changes nothing.
func survey(ctx context.Context, c *cell, cfg *config.Config, req Request) *Plan {
	p := gates(ctx, c, req)
	raised := raisedToPerson(c, p.Outcome)
	d := decide(cfg, raised, req.Archive)
	template, problem := publishCommand(cfg)
	keep := d.Kept
	makeOne := keep || (template != nil && problem == "") // a publish command is given the archive even when it is not kept here
	name := or(deref(p.DefaultBranch), "the default branch")
	if !makeOne {
		p.Would.Archive, p.Would.ArchiveMembers, p.Would.BundleBranch, p.Would.BundleReplans = nil, []string{}, false, false
		if p.Lanes != nil {
			p.Would.BundleLanes = boolPtr(false)
		}
	}
	abandoning := req.Abandon != nil
	if abandoning && req.Archive != "keep" {
		// Abandoned: the work is deleted from this machine for good, with nothing archived or kept in Git (the owner,
		// 2026-11-27). Only a person's --keep-archive keeps it.
		return deleting(c, p, d)
	}
	p.KeepInGit = []string{}
	if !keep {
		p.Would.DeleteKept = []string{}
		for _, ref := range p.KeptRefs {
			p.KeepInGit = append(p.KeepInGit, "the ref "+ref+", kept as it is")
		}
		if len(p.Uncommitted) > 0 {
			p.KeepInGit = append(p.KeepInGit, fmt.Sprintf("the ticket's uncommitted files (%d), kept as a commit under %s%s/<n>", len(p.Uncommitted), cellFilesPrefix, c.id))
		}
		if p.Lanes != nil {
			for _, lane := range p.Lanes.lanesWithFiles() {
				p.KeepInGit = append(p.KeepInGit, fmt.Sprintf("lane %s's uncommitted files, kept as a commit under refs/mach/lane-files/%s/%s/<n>", lane, c.id, lane))
			}
			if p.Lanes.UnkeptCommits > 0 {
				p.KeepInGit = append(p.KeepInGit, fmt.Sprintf("the lane branches' commits that are not on %s, kept under refs/mach/lanes-set-aside/%s/<lane>/<n>", name, c.id))
			}
		}
	}
	p.RaisedToPerson, p.ArchiveDecision = raised, d
	if !abandoning {
		p.WayBack = wayBackPlan(c, p, keep)
	}
	if makeOne {
		then := "kept in .factory/archive/"
		if !keep {
			then = "given to records.publish_command, then removed from this machine; kept if the command fails"
		}
		p.ArchiveThen = &then
	}
	return p
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// deleting is the plan for an abandoned ticket whose work is deleted: no archive, no publish, the branch deleted
// however far it is from the default branch, every ref MACH kept for the ticket deleted, nothing kept in Git. It says
// first, plainly, what goes.
func deleting(c *cell, p *Plan, d Decision) *Plan {
	w := &p.Would
	w.Archive, w.ArchiveMembers, w.BundleBranch, w.BundleReplans = nil, []string{}, false, false
	if w.DeleteBranch != nil {
		w.DeleteBranch = ptr("git branch -D " + deref(p.Branch))
	}
	w.DeleteKept = slices.Clone(p.KeptRefs)
	if p.landedTip != "" { // the way back an earlier cleanup kept goes with the rest of the work
		w.DeleteKept = append(w.DeleteKept, landedRef(c.id))
		p.KeptTips[landedRef(c.id)] = p.landedTip
	}
	files, laneCommits := len(p.Uncommitted), 0
	if p.Lanes != nil {
		w.BundleLanes = boolPtr(false)
		for _, names := range p.Lanes.Uncommitted {
			files += len(names)
		}
		laneCommits = p.Lanes.UnkeptCommits
	}
	gone := []string{plural(p.UnmergedCommits, "unmerged commit"), plural(files, "uncommitted file")}
	if laneCommits > 0 {
		gone = append(gone, plural(laneCommits, "commit")+" only its lanes hold")
	}
	refs := len(w.DeleteKept)
	earlier := earlierArchives(c.project, c.id)
	if regular(keptCopy(c.project, c.id)) {
		earlier = append(earlier, rel(c.project, keptCopy(c.project, c.id)))
	}
	w.DeleteArchives = earlier
	d.Kept, d.ChosenBy = false, "abandon"
	d.Reason = "The ticket was abandoned: its work was deleted from this machine, with nothing archived or kept in Git. Only a person's --keep-archive keeps an abandoned ticket's work."
	p.RaisedToPerson, p.ArchiveDecision, p.KeepBranch, p.KeepInGit, p.ArchiveThen, p.DeletesForGood = raisedToPerson(c, "abandoned"), d, false, []string{}, nil, true
	p.Deletes = &Deletes{UnmergedCommits: p.UnmergedCommits, UncommittedFiles: files, LaneCommits: laneCommits, Refs: refs, Branch: deref(p.Branch)}
	words := fmt.Sprintf("Abandoning %s deletes its work from this machine for good: %s and %s go, with its folder, its worktrees", c.id,
		strings.Join(gone[:len(gone)-1], ", "), gone[len(gone)-1])
	if w.DeleteBranch != nil {
		words += ", its local branch " + deref(p.Branch)
	}
	if refs > 0 {
		words += fmt.Sprintf(" and the %s MACH kept for it", plural(refs, "ref"))
	}
	if len(earlier) > 0 {
		words += fmt.Sprintf(", and its earlier %s (%s)", map[bool]string{true: "archive", false: "archives"}[len(earlier) == 1], strings.Join(earlier, ", "))
	}
	p.InWords = words + ". Nothing is archived or kept. Remote branches and GitHub are not touched. To keep an archive instead, a person asks for it with --keep-archive."
	return p
}

// gates are the gates and what a cleanup that keeps the archive would do.
func gates(ctx context.Context, c *cell, req Request) *Plan {
	project, id, stage := c.project, c.id, c.info.Stage
	abandoning := req.Abandon != nil
	mergedAs := req.MergedAs
	if !abandoning && mergedAs == "" && c.info.Merged != nil && c.info.Merged.AlreadyOnMain != "" {
		// The merge station found everything in this copy already on main (another copy of the slice landed first): it
		// closes out as merged, as that commit, exactly as a person's --merged-as would say.
		mergedAs = c.info.Merged.AlreadyOnMain
	}
	p := &Plan{TicketID: id, Refusals: []string{}, Outcome: "merged", Stage: stage, Isolation: c.info.Isolation, Branch: ptr(c.info.Branch), request: req,
		Never: "No merge, no push, no remote branch deleted, nothing changed in the project's own folder."}
	if abandoning {
		p.Outcome = "abandoned"
		reason := strings.Join(strings.Fields(*req.Abandon), " ")
		p.AbandonReason = &reason
		if len([]rune(reason)) < minReason {
			p.Refusals = append(p.Refusals, fmt.Sprintf("--abandon needs the reason the ticket is being abandoned, in at least %d characters. It is kept in the run record.", minReason))
		}
		if mergedAs != "" {
			p.Refusals = append(p.Refusals, "--abandon and --merged-as contradict each other: a ticket's work either landed or is being given up.")
		}
	}
	name, refs := defaultBranch(ctx, project)
	p.DefaultBranch, p.defaultRef = ptr(name), refs
	branch := c.info.Branch
	hasBranch := false
	var landed string
	switch {
	case c.isolated():
		if !ownBranch(id, branch) {
			p.Refusals = append(p.Refusals, fmt.Sprintf("cell.json names the branch '%s', not 'feature/%s'. Cleanup only deletes a ticket's own feature branch; "+
				"correct cell.json or remove the ticket's folder by hand.", branch, id))
			break
		}
		hasBranch = branchExists(ctx, project, branch)
		switch {
		case !hasBranch:
			if !abandoning {
				p.Refusals = append(p.Refusals, fmt.Sprintf("The branch %s no longer exists, so whether its work was merged cannot be checked.", branch))
			}
		case len(refs) == 0:
			if !abandoning {
				p.Refusals = append(p.Refusals, "The default branch cannot be determined (no origin/HEAD, and the project's own folder is not on a branch), so the merge cannot be checked.")
			}
		default:
			target := mergedInto(ctx, project, branch, refs)
			p.Merged, p.MergedInto = boolPtr(target != ""), ptr(target)
			if mergedAs != "" && !abandoning {
				var problem string
				if landed, problem = landedCommit(ctx, project, branch, refs, mergedAs); problem != "" {
					p.Refusals = append(p.Refusals, problem)
				}
			}
		}
		if hasBranch {
			p.UnmergedCommits = count(ctx, project, []string{"refs/heads/" + branch}, refs, 0)
			p.branchTip, _ = gitx.At(project).Out(ctx, "rev-parse", "--verify", "-q", "refs/heads/"+branch)
		}
		shownName := or(name, "the default branch")
		merged := p.Merged != nil && *p.Merged
		switch {
		case !abandoning && p.Merged != nil && !merged && mergedAs == "":
			hint := ""
			if slices.Contains(doneStages, stage) {
				hint = "If it was merged as a squash or a rebase, rerun with --merged-as <the commit it landed as>. "
			}
			p.Refusals = append(p.Refusals, fmt.Sprintf("The branch %s is not merged into %s. This station does not merge: merge the approved branch first, "+
				"then run cleanup again. %sOnly if the ticket is being given up, a person may ask for --abandon.", branch, shownName, hint))
		case !abandoning && (merged || landed != "") && !slices.Contains(doneStages, stage):
			p.Refusals = append(p.Refusals, fmt.Sprintf("The work of %s is already in %s, but review has not approved this ticket (the ticket's stage is '%s'): "+
				"it was merged early. Finish the review so the record is true, then run cleanup again. --abandon is not the fix.", branch, shownName, stage))
		}
	case mergedAs != "":
		p.Refusals = append(p.Refusals, "--merged-as applies only to a ticket with its own branch; this ticket has none.")
	case !abandoning && !slices.Contains(doneStages, stage):
		p.Refusals = append(p.Refusals, fmt.Sprintf("Review has not approved this ticket (the ticket's stage is '%s'). Finish the review, then run cleanup again.", stage))
	}
	p.MergedAs = ptr(landed)
	p.landedTip, _ = gitx.At(project).Out(ctx, "rev-parse", "--verify", "-q", landedRef(id))

	dirty := c.dirty(ctx)
	if len(dirty) > 0 && !abandoning {
		shown := strings.Join(dirty[:min(5, len(dirty))], ", ")
		if len(dirty) > 5 {
			shown += fmt.Sprintf(" and %d more", len(dirty)-5)
		}
		p.Refusals = append(p.Refusals, fmt.Sprintf("The ticket's checkout has uncommitted changes (%s). Removing it would lose them: commit or discard them "+
			"in the ticket's checkout first.", shown))
	}
	p.Uncommitted, p.MissingFiles = dirty, c.missing(ctx)
	if present(c.info.CleanupRemoval) && strings.HasPrefix(string(c.info.CleanupRemoval), "{") {
		p.RemovalRefusedBefore = c.info.CleanupRemoval
	} else {
		p.RemovalRefusedBefore = nullValue
	}
	if n := len(p.MissingFiles); n > 0 {
		shown := strings.Join(p.MissingFiles[:min(5, n)], ", ")
		if n > 5 {
			shown += fmt.Sprintf(" and %d more", n-5)
		}
		why := "No task of the ticket removed them: something outside a task took them away or could not write them there."
		if string(p.RemovalRefusedBefore) != "null" {
			why = "An earlier cleanup began removing this checkout and Git was refused part of the way, which is how they came to be missing."
		}
		p.MissingNote = ptr(fmt.Sprintf("%d committed file(s) are not in the ticket's checkout (%s). Nothing was staged, and the branch's last commit holds "+
			"each of them unchanged, so removing the checkout loses nothing and cleanup goes on. %s", n, shown, why))
	}

	force := abandoning || (landed != "" && !(p.Merged != nil && *p.Merged))
	bundleBranch := abandoning && hasBranch && p.UnmergedCommits > 0
	tips := keptRefs(ctx, project, id)
	p.KeptRefs, p.KeptTips = names(tips), map[string]string{}
	for _, t := range tips {
		p.KeptTips[t.name] = t.sha
	}
	// A re-plan's old tips are held already when the default branch reaches them, or the branch bundle archived beside them does.
	p.KeptExcludes = slices.Clone(refs)
	if bundleBranch {
		p.KeptExcludes = append(p.KeptExcludes, "refs/heads/"+branch)
	}
	if p.KeptExcludes == nil {
		p.KeptExcludes = []string{}
	}
	p.KeptToBundle = count(ctx, project, p.KeptRefs, p.KeptExcludes, len(p.KeptRefs))
	members := []string{}
	for _, m := range c.members() {
		members = append(members, id+"/"+m)
	}
	onWhat := or(name, "any other branch")
	if bundleBranch {
		members = append(members, fmt.Sprintf("%s/branch.bundle (the %d commit(s) of %s that are not on %s)", id, p.UnmergedCommits, branch, onWhat))
	}
	if p.KeptToBundle > 0 {
		members = append(members, fmt.Sprintf("%s/replans.bundle (the %d commit(s) of the refs MACH kept for this ticket: re-plans, set-aside lanes and lane files, under %s)",
			id, p.KeptToBundle, strings.Join(p.KeptRefs, ", ")))
	}
	if len(dirty) > 0 {
		members = append(members, fmt.Sprintf("%s/uncommitted.patch and %s/untracked/ (the uncommitted work)", id, id))
	}
	p.Lanes = surveyLanes(ctx, c, refs)
	if p.Lanes != nil {
		p.Refusals = append(p.Refusals, p.Lanes.Problems...)
		if p.Lanes.UnkeptCommits > 0 {
			members = append(members, fmt.Sprintf("%s/%s (the %d commit(s) of the lane branches that are not on %s)", id, lanesBundle, p.Lanes.UnkeptCommits, onWhat))
		}
		for _, lane := range p.Lanes.lanesWithFiles() {
			members = append(members, fmt.Sprintf("%s/%s/%s/uncommitted.patch and %s/%s/%s/untracked/ (lane %s's uncommitted work)", id, lanesSaved, lane, id, lanesSaved, lane, lane))
		}
	}
	archive := rel(project, nextArchive(project, id))
	p.Would = Would{Archive: &archive, ArchiveMembers: members, RemoveFolder: rel(project, c.root), BundleBranch: bundleBranch, BundleReplans: p.KeptToBundle > 0,
		DeleteKept: slices.Clone(p.KeptRefs), AppendRecord: ".factory/archive/" + RunLog}
	if c.isolated() && exists(c.repo) {
		p.Would.RemoveWorktree = ptr(rel(project, c.repo))
	}
	if c.isolated() && hasBranch {
		flag := "-d"
		if force {
			flag = "-D"
		}
		p.Would.DeleteBranch = ptr("git branch " + flag + " " + branch)
	}
	if p.Lanes != nil {
		var removes []string
		for _, repo := range p.Lanes.checkouts() {
			removes = append(removes, rel(project, repo))
		}
		p.Would.RemoveLaneWorktrees, p.Would.DropLaneWorktreeRecords = nonNil(removes), nonNil(p.Lanes.StaleRecords)
		p.Would.BundleLanes, p.Would.DeleteLaneBranches = boolPtr(p.Lanes.UnkeptCommits > 0), nonNil(p.Lanes.branchNames())
		p.Would.SaveLaneUncommitted = nonNil(p.Lanes.lanesWithFiles())
	}
	p.Allowed = len(p.Refusals) == 0
	return p
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}
