package mainline

import (
	"fmt"
	"slices"
	"strings"

	"mach/internal/refusal"
	"mach/internal/station/build/core"
	"mach/internal/station/build/plan"
	"mach/internal/work"
)

// MainTips are the project's own folder's HEAD and, when its branch has an upstream, that upstream's commit as last
// fetched: one git call when it has one, two when it has none. build.json's main_seen holds them, so a step between
// tasks that finds them unchanged does nothing more. 0.38.1: build.py main_tips.
func MainTips(b *core.Build) []string {
	// 0.38.1 passed --verify with both names, which Git refuses ("needed a single revision"), so it only ever saw HEAD;
	// asked without --verify, Git answers both when there is an upstream and fails when there is none.
	if both := b.Git(b.Project, "rev-parse", "-q", "HEAD", "HEAD@{upstream}"); both.OK() {
		if tips := strings.Fields(both.Stdout); len(tips) == 2 {
			return tips
		}
	}
	return []string{b.GitOut(b.Project, "rev-parse", "--verify", "-q", "HEAD")}
}

// staleConflict reports whether a conflict found between tasks, with no resolution under way, was found with a main the
// project's own folder has since moved on from: it is tried again, as a start's conflict is when main moves on, so a
// newer main may merge cleanly. 0.38.1: build.py stale_conflict.
func staleConflict(b *core.Build, conflict *Conflict) bool {
	if conflict.Resolving != nil {
		return false
	}
	local := b.GitOut(b.Project, "rev-parse", "--verify", "-q", "HEAD")
	return local != "" && local != conflict.MainCommit
}

func lanesOpen(b *core.Build) bool { return b.Record.Lanes != nil && b.Record.Lanes.State == "open" }

// BetweenTasksRefusal is why main cannot be brought into the ticket's branch between tasks now, with what to do; ""
// when it can. 0.38.1: build.py between_tasks_refusal.
func BetweenTasksRefusal(b *core.Build) string {
	if lanesOpen(b) {
		return fmt.Sprintf("The ticket's lanes are open, and each lane was forked from the ticket's branch, so main is not brought in now. The lanes "+
			"are joined first; then %s next %s brings main in before the next task.", b.Command(), b.ID)
	}
	task := b.Record.NextTask()
	if dirty := b.ChangedFiles(); len(dirty) > 0 {
		step := "its step"
		if task != nil {
			step = fmt.Sprintf("its step (%s %s %s %s)", core.Cmd, plan.StepFor[task.Kind], b.ID, task.ID)
		}
		return fmt.Sprintf("A task's changes are not committed yet (%s), so main is not brought in now. Finish the task with %s first, then run %s update %s.",
			strings.Join(head(dirty, 5), ", "), step, b.Command(), b.ID)
	}
	if b.Record.Suite == "red" {
		named := "the next [impl] task"
		if task != nil {
			named = fmt.Sprintf("%s [%s]", task.ID, task.Kind)
		}
		return fmt.Sprintf("The last [test] task's new test is seen failing and %s makes it pass, so main is not brought in now: a merge would split the "+
			"red-to-green pair. Do %s first, then run %s update %s.", named, named, b.Command(), b.ID)
	}
	return ""
}

// BringInBetweenTasks brings main into the ticket's branch between tasks: the same merge, record and refusals as at the
// start. next calls it before each task (asked false), and it does nothing (no error, no Git call beyond reading main's
// tips) when main has not moved, a task's changes are uncommitted, the suite is red, the lanes are open, or
// build.update_from_main is false; update (asked true) calls it after its own refusals. A conflict recorded and not
// stale refuses under main-conflict. The merge, when one was made, is added to build.json's main_merges and the whole
// suite is due at the next judged step; build.json is saved. 0.38.1: build.py update_between_tasks.
func BringInBetweenTasks(b *core.Build, asked bool) (*core.MainMerge, error) {
	if !Enabled(b) || b.Info.Isolation != "worktree" {
		return nil, nil
	}
	conflict := ConflictOf(b.Info)
	if conflict != nil && !(conflict.During == BetweenTasks && staleConflict(b, conflict)) {
		main := firstOf(conflict.Source, conflict.Main)
		if main == "" {
			main = MainName(b)
		}
		files := strings.Join(head(conflict.Files, 10), ", ")
		if files == "" {
			files = "some files"
		}
		return nil, refusal.Newf("main-conflict", "A conflict with %s is recorded for this ticket (%s), so no task is given until it is resolved.", main, files).
			Then(fmt.Sprintf("The builder resolves it: %s resolve-main %s (it also takes a merge a person already made), then %s next %s. It uses no round.",
				b.Command(), b.ID, b.Command(), b.ID))
	}
	if !asked {
		if b.Record.Suite == "red" || lanesOpen(b) {
			return nil, nil
		}
		if conflict == nil && !(FetchEnabled(b) && FetchDue(b.Record.MainFetch, b.Now(), BetweenTasks)) {
			if b.Record.MainSeen != nil && slices.Equal(MainTips(b), b.Record.MainSeen) {
				return nil, nil
			}
		}
		if len(b.ChangedFiles()) > 0 {
			return nil, nil
		}
	}
	fetchAs := ""
	if asked {
		fetchAs = AtUpdate
	}
	synced, err := BringUpToDate(b, BetweenTasks, b.Record.Loop, "", fetchAs)
	if err != nil {
		return nil, err
	}
	b.Record.MainSeen = MainTips(b)
	if synced != nil {
		if asked {
			setRest(synced, mergeAsked, true)
		}
		b.Record.MainMerges = append(b.Record.MainMerges, *synced)
		MarkWholeSuiteDue(b, synced)
	}
	return synced, b.Save()
}

// BroughtInWords is one sentence on what a merge between tasks brought in: how many commits, from where.
// 0.38.1: build.py brought_in_words.
func BroughtInWords(m *core.MainMerge) string {
	count := 0
	if m.Behind != nil {
		count = *m.Behind
	}
	from := firstOf(m.Source, m.Main)
	verb := "were"
	if count == 1 {
		verb = "was"
	}
	return fmt.Sprintf("%s from %s (%s) %s brought into the ticket's branch before this task (merge commit %s), so the whole suite runs at the next "+
		"green or done step.", commits(count), from, short(val(m.MainCommit), 10), verb, short(m.MergeCommit, 10))
}

// MainNote is what an answer says about main beyond the merge itself: that the remote could not be reached (said once),
// and that local main and its upstream have diverged. "" when there is nothing to say. 0.38.1: build.py main_words.
func MainNote(b *core.Build, synced *core.MainMerge) string {
	if b.FreshMain == nil {
		return ""
	}
	fresh := b.FreshMain
	var words []string
	if fresh.Said != nil && *fresh.Said != "" {
		words = append(words, *fresh.Said)
	}
	if val(fresh.Note) != "" && fresh.Source == nil && (synced == nil || synced.Note == "") {
		words = append(words, *fresh.Note)
	}
	return strings.Join(words, " ")
}

// NextMain is what next says about main before the task it gives (its "main" field).
type NextMain struct {
	BroughtIn   string `json:"brought_in,omitzero"`
	Note        string `json:"note,omitzero"`
	MergeCommit string `json:"merge_commit,omitzero"`
}

// NextSays is next's "main" field after BringInBetweenTasks: what was brought in, and what to note; nil for nothing.
// 0.38.1: build.py cmd_next.
func NextSays(b *core.Build, synced *core.MainMerge) *NextMain {
	said := &NextMain{}
	if synced != nil {
		said.BroughtIn, said.Note, said.MergeCommit = BroughtInWords(synced), synced.Note, synced.MergeCommit
	}
	if note := MainNote(b, synced); note != "" {
		said.Note = strings.TrimSpace(said.Note + " " + note)
	}
	if *said == (NextMain{}) {
		return nil
	}
	return said
}

// UpdateAnswer is update's answer: the branch already held main (UP_TO_DATE), or main was brought in (MERGED).
type UpdateAnswer struct {
	Status     string          `json:"status"`
	TicketID   string          `json:"ticket_id"`
	Main       string          `json:"main,omitzero"`        // UP_TO_DATE: what main was taken to be
	MainCommit string          `json:"main_commit,omitzero"` // UP_TO_DATE: its commit
	BroughtIn  string          `json:"brought_in,omitzero"`  // MERGED
	Record     *core.MainMerge `json:"record,omitzero"`      // MERGED
	Note       string          `json:"note,omitzero"`
	MainNote   string          `json:"main_note,omitzero"`
	Next       string          `json:"next"`
}

func (a *UpdateAnswer) Words() string {
	parts := []string{}
	if a.Status == "MERGED" {
		parts = append(parts, a.BroughtIn)
	}
	for _, s := range []string{a.Note, a.MainNote, a.Next} {
		if s != "" {
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, " ")
}

// Update brings main into the ticket's branch now, between tasks: for a builder or a person who knows main has what the
// ticket needs. The same merge, record and refusals as next makes on its own; refused, with what to do, when the build
// has not started (not-started), is not at its building stage (wrong-stage), the setting is off (update-off), the ticket
// has no branch of its own (no-worktree), or a task's changes are uncommitted, the suite is red or the lanes are open
// (not-between-tasks). 0.38.1: build.py cmd_update.
func Update(b *core.Build) (*UpdateAnswer, error) {
	if err := b.RequireStarted(); err != nil {
		return nil, err
	}
	if b.Info.Stage != work.Building {
		return nil, refusal.Newf("wrong-stage", "%s is not being built now (its stage is '%s'), so main is not brought in here.", b.ID, b.Info.Stage).
			Then(fmt.Sprintf("A revision brings main in when it starts (%s revise), and the merge station brings it in before landing.", core.Cmd))
	}
	if !Enabled(b) {
		return nil, refusal.New("update-off", "build.update_from_main is false in .factory/config.json, so the station does not bring main into the ticket's branch.").
			Then(fmt.Sprintf("Set it to true (or remove it), then run %s update %s again.", b.Command(), b.ID))
	}
	if b.Info.Isolation != "worktree" {
		return nil, refusal.Newf("no-worktree", "%s has no branch of its own, so there is nothing to bring main into: it is built in the project's own folder.", b.ID)
	}
	if why := BetweenTasksRefusal(b); why != "" {
		return nil, refusal.New("not-between-tasks", why)
	}
	synced, err := BringInBetweenTasks(b, true)
	if err != nil {
		return nil, err
	}
	var answer *UpdateAnswer
	if synced == nil {
		source, commit := MainName(b), ""
		if f := b.FreshMain; f != nil {
			source, commit = firstOf(val(f.Source), f.Main, source), short(f.Commit, 10)
		}
		answer = &UpdateAnswer{Status: "UP_TO_DATE", TicketID: b.ID, Main: source, MainCommit: commit,
			Next: fmt.Sprintf("The ticket's branch already holds %s. If the code a task needs is still not in %s, it is not on %s yet: carry on with "+
				"%s next %s, and run this again once it is.", source, b.Work(), source, b.Command(), b.ID)}
	} else {
		answer = &UpdateAnswer{Status: "MERGED", TicketID: b.ID, BroughtIn: strings.Replace(BroughtInWords(synced), " before this task", "", 1),
			Record: synced, Note: synced.Note, Next: fmt.Sprintf("Carry on with %s next %s.", b.Command(), b.ID)}
	}
	answer.MainNote = MainNote(b, synced)
	return answer, nil
}
