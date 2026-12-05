package mainline

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"mach/internal/refusal"
	"mach/internal/station/build/core"
	"mach/internal/work"
	"mach/internal/workspace"
)

// SpecUnchanged reports whether the slice spec in the build's working copy is the one that was finalized (cell.json's
// spec_sha256). 0.38.1: build.py spec_unchanged.
func SpecUnchanged(b *core.Build) bool {
	if b.Info.SpecPath == nil || *b.Info.SpecPath == "" {
		return false
	}
	data, err := os.ReadFile(filepath.Join(b.Work(), filepath.FromSlash(*b.Info.SpecPath)))
	if err != nil {
		return false
	}
	// As Python read it: a byte-order mark dropped and line endings made "\n".
	text := strings.TrimPrefix(string(data), "\xef\xbb\xbf")
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:]) == b.Info.SpecSHA256
}

// Branch is the ticket's branch.
func Branch(b *core.Build) string {
	if s := work.Val(b.Info.Branch); s != "" {
		return s
	}
	return "feature/" + b.ID
}

// BringUpToDate brings the ticket's branch up to date with main: at the start of a build (AtStart), at the start of a
// revision (AtRevise) and between tasks (BetweenTasks). findings is the revision's findings file, kept with a conflict
// so the revision can start once it is resolved; fetchAs, when not "", is the fetch's pace instead of when's (update's).
//
// Already up to date: nil, and nothing happens (unless a person resolved an earlier conflict, which is recorded). A
// clean merge: one merge commit made by this station, returned as the record for build.json, which the caller keeps. A
// conflict, or a merge that would change the slice spec: the merge is aborted, the branch is left exactly as it was,
// and the step is refused (main-conflict, spec-changed); uncommitted-changes, main-merge-failed and checkout-sync-failed
// likewise change nothing. What main was taken to be is left in b.FreshMain. 0.38.1: build.py bring_up_to_date.
func BringUpToDate(b *core.Build, when string, loop int, findings, fetchAs string) (*core.MainMerge, error) {
	if !Enabled(b) || b.Info.Isolation != "worktree" {
		return nil, nil
	}
	pace := fetchAs
	if pace == "" {
		pace = when
	}
	fresh, err := FreshestMain(b, pace)
	b.FreshMain = &fresh
	if err != nil {
		return nil, err
	}
	// A clone takes the project's own folder's HEAD first, so the same commit is merged as in a worktree, and the
	// remote-tracking ref when the remote's commit is the one brought in.
	var refs []string
	if fresh.Source != nil {
		refs = []string{"refs/remotes/" + *fresh.Source}
	}
	if err := workspace.SyncIn(b.Ctx, b.Project, b.Work(), refs); err != nil {
		var werr *workspace.Error
		if errors.As(err, &werr) {
			return nil, refusal.New("checkout-sync-failed", werr.Error()+" The branch was not brought up to date with main, and nothing was changed.")
		}
		return nil, err
	}
	mainHead := fresh.Commit
	headNow := b.Head()
	main := MainName(b)
	source := main
	if fresh.Source != nil {
		source = *fresh.Source
	}
	branch := Branch(b)
	waiting := ConflictOf(b.Info)

	if resolved := resolvedOf(b.Info); resolved != nil {
		// The builder resolved a conflict with main (resolve-main --done): its merge commit is this start's or
		// revision's merge.
		if err := b.UpdateInfo(func(c *work.Cell) error { c.MainResolved = nil; return nil }); err != nil {
			return nil, err
		}
		if b.IsAncestor(resolved.MergeCommit, "") && (mainHead == "" || b.IsAncestor(mainHead, "")) {
			resolved.When, resolved.Loop = when, loop
			return resolved, nil
		}
	}

	if mainHead == "" || b.IsAncestor(mainHead, "") {
		if waiting == nil {
			return nil, nil
		}
		if headNow == waiting.BranchCommit || !b.IsAncestor(waiting.BranchCommit, "") {
			return nil, setConflict(b, nil)
		}
		// A person merged main into the branch and resolved the conflict; the revision or build starts from their
		// commit, once it is checked as the option "I resolved it: carry on" checks it.
		theirs := firstOf(waiting.MergeWith, waiting.MainCommit, mainHead)
		if problem := PersonResolutionProblem(b, waiting, theirs, main); problem != "" {
			return nil, refusal.New("main-conflict", problem+" Nothing was changed.").Then(fmt.Sprintf("Let the builder resolve it: mach decide do %s resolve-main.", b.ID))
		}
		if err := setConflict(b, nil); err != nil {
			return nil, err
		}
		base := b.GitOut(b.Work(), "merge-base", "HEAD", mainHead)
		var mainCommit *string
		if base != "" {
			mainCommit = &base
		}
		return &core.MainMerge{When: when, Loop: loop, By: "person", Main: main, MainCommit: mainCommit, BranchCommit: strp(waiting.BranchCommit),
			MergeCommit: headNow, Behind: waiting.Behind, At: b.Stamp()}, nil
	}

	dirty := b.ChangedFiles()
	if len(dirty) > 0 && waiting != nil && waiting.Resolving != nil {
		return nil, refusal.Newf("main-conflict", "The builder's resolution of the conflict with %s is under way in %s, so the branch is not brought up to "+
			"date again here.", main, b.Work()).Then(fmt.Sprintf("The builder finishes it (%s resolve-main %s --done) or backs it out (%s resolve-main %s --abort).",
			b.Command(), b.ID, b.Command(), b.ID))
	}
	if len(dirty) > 0 {
		then := fmt.Sprintf("run %s update %s again", b.Command(), b.ID)
		switch when {
		case AtStart:
			then = "start the build again"
		case AtRevise:
			then = fmt.Sprintf("start the revision again (%s revise)", core.Cmd)
		}
		return nil, refusal.Newf("uncommitted-changes", "The ticket's checkout has uncommitted changes (%s), so it cannot be brought up to date with %s. "+
			"Nothing was changed.", strings.Join(head(dirty, 5), ", "), source).Then(fmt.Sprintf("A person commits them on %s in %s, or %s; then %s.",
			branch, b.Work(), core.SetAsideHint(b.Work(), b.ID, "before "+when), then))
	}

	behind, _ := strconv.Atoi(b.GitOut(b.Work(), "rev-list", "--count", "HEAD.."+mainHead))
	if merged := b.Git(b.Work(), "merge", "--no-ff", "--no-commit", mainHead); !merged.OK() {
		conflicts := lines(b.Git(b.Work(), "diff", "--name-only", "--diff-filter=U").Stdout)
		b.Git(b.Work(), "merge", "--abort")
		if len(conflicts) == 0 {
			return nil, refusal.Newf("main-merge-failed", "git could not merge %s into %s, so nothing was changed: %s", source, branch, said(merged.Stdout, merged.Stderr))
		}
		// main_commit is the project's own folder's HEAD, as the merge station records it; merge_with is the remote's
		// commit when that is the one brought in, and resolve-main merges it.
		conflict := &Conflict{During: when, Main: main, MainCommit: mainHead, BranchCommit: headNow, Behind: &behind, Files: head(conflicts, 50),
			Folder: b.Work(), Loop: &loop, At: b.Stamp()}
		if findings != "" {
			conflict.Findings = &findings
		}
		if fresh.Source != nil {
			conflict.MainCommit, conflict.MergeWith, conflict.Source = fresh.Local, mainHead, *fresh.Source
		}
		if err := setConflict(b, conflict); err != nil {
			return nil, err
		}
		then := fmt.Sprintf("then the build carries on from %s next %s", b.Command(), b.ID)
		switch when {
		case AtStart:
			then = "then the build starts"
		case AtRevise:
			then = "then the revision starts"
		}
		lead := ""
		if fresh.Source != nil {
			lead = val(fresh.Note) + " "
		}
		more := ""
		if len(conflicts) > 10 {
			more = fmt.Sprintf(" and %d more", len(conflicts)-10)
		}
		return nil, refusal.Newf("main-conflict", "%s%s has moved on since this ticket's branch was last brought up to date, and bringing the branch up to "+
			"date conflicts in %s%s. Nothing was changed.", lead, source, strings.Join(head(conflicts, 10), ", "), more).Then(fmt.Sprintf(
			"The builder resolves it next: %s resolve-main %s merges %s in and leaves the conflict for the builder, who keeps both sides' changes "+
				"and finishes with %s resolve-main %s --done; %s. Resolving it uses no round.", b.Command(), b.ID, source, b.Command(), b.ID, then))
	}
	if !SpecUnchanged(b) {
		b.Git(b.Work(), "merge", "--abort")
		return nil, refusal.Newf("spec-changed", "Bringing the ticket's branch up to date with %s would change its slice spec, so nothing was changed.", source).
			Then("Regroom the ticket with the intent skill before building.")
	}
	purpose := "between tasks"
	switch when {
	case AtStart:
		purpose = "before building"
	case AtRevise:
		purpose = fmt.Sprintf("before revision %d", loop)
	}
	if done := b.Git(b.Work(), "commit", "-q", "--no-edit", "-m", fmt.Sprintf("Merge %s into %s %s [%s]", source, branch, purpose, b.ID)); !done.OK() {
		b.Git(b.Work(), "merge", "--abort")
		return nil, refusal.Newf("main-merge-failed", "git could not commit the merge of %s, so nothing was changed: %s", source, said(done.Stdout, done.Stderr))
	}
	if waiting != nil {
		if err := setConflict(b, nil); err != nil {
			return nil, err
		}
	}
	record := &core.MainMerge{When: when, Loop: loop, By: "build station", Main: main, MainCommit: strp(mainHead), BranchCommit: strp(headNow),
		MergeCommit: b.Head(), Behind: &behind, At: b.Stamp()}
	if fresh.Source != nil {
		record.Source, record.LocalMain, record.LocalBehind = *fresh.Source, fresh.Local, &fresh.LocalBehind
	}
	record.Note = val(fresh.Note)
	return record, nil
}

// MergeNote is the sentence an answer says about a merge of main; "" for none. 0.38.1: build.py merge_note.
func MergeNote(m *core.MainMerge) string {
	if m == nil {
		return ""
	}
	switch m.By {
	case "person", "a person":
		return fmt.Sprintf("A person brought the branch up to date with %s and resolved the conflict; work continues from %s.", m.Main, short(m.MergeCommit, 10))
	case "builder":
		files := strings.Join(head(restStrings(m, mergeFiles), 10), ", ")
		if files == "" {
			files = "its files"
		}
		return fmt.Sprintf("The builder brought the branch up to date with %s and resolved the conflict in %s; the tests passed on the result, and work "+
			"continues from %s.", m.Main, files, short(m.MergeCommit, 10))
	}
	lead := ""
	if m.Note != "" {
		lead = m.Note + " "
	}
	from := m.Source
	if from == "" {
		from = m.Main
	}
	behind := "some"
	if m.Behind != nil {
		behind = strconv.Itoa(*m.Behind)
	}
	return fmt.Sprintf("%sThe branch was %s commit(s) behind %s and has been brought up to date (%s, merge commit %s).", lead, behind, from,
		short(val(m.MainCommit), 10), short(m.MergeCommit, 10))
}

// said is what Git said when it failed, its last 600 characters.
func said(stdout, stderr string) string {
	text := strings.TrimSpace(stderr)
	if text == "" {
		text = strings.TrimSpace(stdout)
	}
	return lastRunes(text, 600)
}

func firstOf(items ...string) string {
	for _, s := range items {
		if s != "" {
			return s
		}
	}
	return ""
}
