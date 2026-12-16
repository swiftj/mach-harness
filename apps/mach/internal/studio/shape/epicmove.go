package shape

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"mach/internal/refusal"
	"mach/internal/studio/brief"
	"mach/internal/studio/product"
	"mach/internal/studio/shape/handoff"
	"mach/internal/work"
)

// Moving a slice to another epic, and splitting an epic (0.52.0). Both are the product manager's acts, on their word.
// A slice moves in any state: a draft, a ready slice, one being built, one shipped. Where the builders may already
// have it, the answer says so as a warning, never a refusal; records already written (change records, run records)
// are never edited, and the slice keeps its ID, its revisions and its issue.

// epicsForHandoff is every epic of the workspace as the hand-off writes it.
func (s *Studio) epicsForHandoff() map[string]handoff.Epic {
	out := map[string]handoff.Epic{}
	if all, err := s.epicMap(); err == nil {
		for id, e := range all {
			out[id] = handoffEpic(&e)
		}
	}
	return out
}

// FinishEpicMoves puts the moves still waiting for GitHub in place: before a refresh reads GitHub, so what it reads
// already holds them. nil when nothing waited.
func (s *Studio) FinishEpicMoves(ctx context.Context) *handoff.EpicMovesDone {
	h, err := s.Handoff()
	if err != nil || len(h.Load().EpicMoves) == 0 {
		return nil
	}
	done := h.FinishEpicMoves(ctx, s.epicsForHandoff())
	return &done
}

// movedOne is one slice moved: what the answer says about it.
type movedOne struct {
	warning, jira string
	jiraBefore    *string
	jiraAfter     *string
	onGitHub      bool
	folder        bool
}

// moveOne moves one slice of the workspace to the epic to, placed at at in that epic's order (-1: last). The checks
// are the caller's.
func (s *Studio) moveOne(id string, to *product.Epic, at int) (*movedOne, error) {
	m, err := s.Memory()
	if err != nil {
		return nil, err
	}
	h, err := s.Handoff()
	if err != nil {
		return nil, err
	}
	local, all, err := s.local()
	if err != nil {
		return nil, err
	}
	sl := all[id]
	from := sl.EpicID
	l := h.Load()
	view := l.SliceView(id, ptrTo(local[id]))
	out := &movedOne{warning: brief.MoveWarning(id, from, view.Progress), folder: deref(view.Saved) == "folder"}
	fromEpic, _ := s.epic(from)
	before, _ := brief.EffectiveJira(sl, fromEpic)
	after, _ := brief.EffectiveJira(sl, to)
	if deref(before) != deref(after) {
		out.jiraBefore, out.jiraAfter = before, after
		out.jira = s.jiraMoveNote(id, to.EpicID, before, after, sl.Status == product.Approved && (deref(view.Saved) != "" || view.Issue != nil))
	}
	order := slices.DeleteFunc(l.EffectiveOrder(local, to.EpicID), func(x string) bool { return x == id })
	if at < 0 || at > len(order) {
		at = len(order)
	}
	order = slices.Insert(order, at, id)
	if _, err := brief.MoveSliceRecord(m, id, to.EpicID); err != nil {
		return nil, err
	}
	if out.onGitHub, err = h.MoveToEpic(id, from, handoffEpic(to), order); err != nil {
		return nil, err
	}
	return out, nil
}

func ptrTo[T any](v T) *T { return &v }

// jiraMoveNote says the Jira key a slice without its own carries changes with its epic.
func (s *Studio) jiraMoveNote(id, to string, before, after *string, handedOver bool) string {
	key := func(k *string) string {
		if k == nil {
			return "no Jira key"
		}
		return *k
	}
	if !handedOver {
		return fmt.Sprintf("%s has no Jira key of its own, so it carries its epic's: %s now, instead of %s. It is handed over with it when you mark it ready.",
			id, key(after), key(before))
	}
	return fmt.Sprintf("%s has no Jira key of its own, so it carries its epic's. It was marked ready with %s; under %s it carries %s from the next time it is "+
		"marked ready. ", id, key(before), to, key(after)) +
		s.say(fmt.Sprintf("Reopen it and mark it ready again to carry the new one (slice reopen %s).", id), "Reopen it and mark it ready again to carry the new one.")
}

// SliceMoveToEpic is `slice move <SLICE-ID> --to-epic <EPIC-ID>`: the slice leaves its epic and takes its place in
// the other one (last, or before or after one of its slices), here at once and on GitHub where it has issues.
func (s *Studio) SliceMoveToEpic(ctx context.Context, id, to, before, after string) (Answer, error) {
	reference := before + after
	for _, named := range []string{id, reference} {
		if named != "" && !sliceIDRE.MatchString(named) {
			return nil, refusal.Newf("not-a-slice", "'%s' is not a usable slice ID, such as SLICE-004.", work.Cut(named, 40)).Then("Name the slice by its ID.")
		}
	}
	if !epicIDRE.MatchString(to) {
		return nil, refusal.Newf("not-an-epic", "'%s' is not an epic ID, such as EPIC-002.", work.Cut(to, 40)).Then("Name the epic by its ID.")
	}
	m, err := s.Memory()
	if err != nil {
		return nil, err
	}
	if err := m.Prepare(ctx); err != nil {
		return nil, err
	}
	local, all, err := s.local()
	if err != nil {
		return nil, err
	}
	sl, ok := all[id]
	target, err := s.epic(to)
	if err != nil {
		return nil, refusal.Newf("no-epic", "No epic %s is in this workspace. Nothing was changed.", to).
			Then(s.say("Name one of your epics, or add it first (epic add).", "Choose one of your epics, or add it first."))
	}
	if !ok {
		found, adoptable := s.adoptable(ctx, id)
		if !adoptable {
			return nil, refusal.Newf("not-here", "%s is not in your workspace, so it cannot be moved here. Nothing was changed.", id).
				Then(s.say(fmt.Sprintf("Open it here first (slice take %s), then move it.", id), "Open it here first, then move it."))
		}
		// 0.53.0: written before Product Studio; bringing it in under the epic is the move.
		note, err := s.adopt(ctx, id, to, found)
		if err != nil {
			return nil, err
		}
		h, err := s.Handoff()
		if err != nil {
			return nil, err
		}
		local, _, _ = s.local()
		rows := h.Load().OrderRows(local, []string{to})
		position := slices.IndexFunc(rows[0].Slices, func(o handoff.OrderedSlice) bool { return o.SliceID == id }) + 1
		return Answer{"moved": id, "from_epic": nil, "epic_id": to, "position": position, "order": rows[0], "from_order": nil, "github": "not_needed",
			"adopted": map[string]any{"from": found.From, "path": found.Path, "shipped": found.Shipped}, "warned": []string{}, "jira": nil,
			"factory_authorized": false, "note": note}, nil
	}
	from := sl.EpicID
	if from == to {
		return nil, refusal.Newf("same-epic", "%s is already in %s. Nothing was changed.", id, to).
			Then(s.say(fmt.Sprintf("Name another epic, or set its place in %s (slice move %s --before <SLICE-ID>).", to, id),
				fmt.Sprintf("Choose another epic, or set its place within %s.", to)))
	}
	at := -1
	if reference != "" {
		h, err := s.Handoff()
		if err != nil {
			return nil, err
		}
		order := slices.DeleteFunc(h.Load().EffectiveOrder(local, to), func(x string) bool { return x == id })
		i := slices.Index(order, reference)
		if i < 0 {
			return nil, refusal.Newf("other-epic", "%s is not among the slices of %s. Nothing was changed.", reference, to).
				Then(fmt.Sprintf("Name a slice of %s, or leave the place out to put %s last.", to, id))
		}
		at = i
		if after != "" {
			at++
		}
	}
	one, err := s.moveOne(id, target, at)
	if err != nil {
		return nil, err
	}
	github, problem := "not_needed", ""
	if one.onGitHub {
		github = "in_place"
		if done := s.FinishEpicMoves(ctx); done != nil && slices.Contains(done.Waiting, id) {
			github, problem = "waiting", deref(done.Problem)
		}
	}
	h, err := s.Handoff()
	if err != nil {
		return nil, err
	}
	local, _, err = s.local()
	if err != nil {
		return nil, err
	}
	l := h.Load()
	rows := l.OrderRows(local, []string{to, from})
	position := slices.IndexFunc(rows[0].Slices, func(o handoff.OrderedSlice) bool { return o.SliceID == id }) + 1
	var warned []string
	if one.warning != "" {
		warned = append(warned, one.warning)
	}
	done := fmt.Sprintf("%s is now in %s, at place %d of %d. %s keeps its ID, its versions and its issue.", id, to, position, len(rows[0].Slices), id)
	note := append(append([]string{}, warned...), done, s.githubMoveWords(to, github, problem, l.EpicNumber(to), one.folder, "its", false))
	if one.jira != "" {
		note = append(note, one.jira)
	}
	out := Answer{"moved": id, "from_epic": from, "epic_id": to, "position": position, "order": rows[0], "from_order": rows[1], "github": github,
		"warned": nonNil(warned), "jira": nil, "factory_authorized": false, "note": strings.Join(note, " ")}
	if one.jira != "" {
		out["jira"] = map[string]any{"before": one.jiraBefore, "after": one.jiraAfter, "note": one.jira}
	}
	return out, nil
}

// githubMoveWords is where the move stands on GitHub, in one or two sentences. whose names the slices it is about
// ("its", "their", or one slice's ID with "'s"); many is for more than one.
func (s *Studio) githubMoveWords(to, github, problem string, number int, folder bool, whose string, many bool) string {
	pick := func(one, more string) string {
		if many {
			return more
		}
		return one
	}
	issues := whose + pick(" issue", " issues")
	switch github {
	case "in_place":
		return fmt.Sprintf("On GitHub %s %s now under %s's issue (#%d), where the builders read %s.", issues, pick("is", "are"), to, number, pick("it", "them"))
	case "waiting":
		words := fmt.Sprintf("GitHub could not be reached, so %s %s under %s's issue at the next refresh, by itself.", issues, pick("moves", "move"), to)
		if problem != "" {
			words += " " + strings.TrimSpace(strings.TrimPrefix(problem, "Nothing was saved."))
		}
		return words
	}
	folders := capitalize(whose) + pick(" ready folder", " ready folders")
	if folder {
		return s.say(fmt.Sprintf("%s now %s %s. If you committed it to the repository, commit it again so the builders see the new epic.", folders, pick("names", "name"), to),
			fmt.Sprintf("%s now %s %s. If it was added to the project's repository, add it again so the builders see the new epic.", folders, pick("names", "name"), to))
	}
	return fmt.Sprintf("%s GitHub under %s when %s marked ready.", pick("It reaches", "They reach"), to, pick("it is", "each is"))
}

// andList is names joined as a sentence lists them.
func andList(names []string) string {
	if len(names) < 2 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

// EpicSplit is `epic split`: a new epic, with the product manager's words, and the named slices of the epic moved to
// it in one act, in the order they had.
func (s *Studio) EpicSplit(ctx context.Context, epicID string, words brief.EpicWords, sliceIDs []string) (Answer, error) {
	if !epicIDRE.MatchString(epicID) {
		return nil, refusal.Newf("not-an-epic", "'%s' is not an epic ID, such as EPIC-001.", work.Cut(epicID, 40)).Then("Name the epic by its ID.")
	}
	m, err := s.Memory()
	if err != nil {
		return nil, err
	}
	if err := m.Prepare(ctx); err != nil {
		return nil, err
	}
	old, err := s.epic(epicID)
	if err != nil {
		return nil, err
	}
	local, all, err := s.local()
	if err != nil {
		return nil, err
	}
	var named []string
	toAdopt := map[string]*repoSpec{}
	var adoptOrder []string
	for _, id := range sliceIDs {
		id = strings.TrimSpace(id)
		if !sliceIDRE.MatchString(id) {
			return nil, refusal.Newf("not-a-slice", "'%s' is not a usable slice ID, such as SLICE-004. Nothing was changed.", work.Cut(id, 40)).
				Then("Name each slice by its ID.")
		}
		sl, ok := all[id]
		if !ok {
			if found, adoptable := s.adoptable(ctx, id); adoptable {
				if toAdopt[id] == nil {
					adoptOrder = append(adoptOrder, id)
				}
				toAdopt[id] = found // 0.53.0: written before Product Studio; brought in under the new epic
				continue
			}
		}
		if !ok || sl.EpicID != epicID {
			return nil, refusal.Newf("not-in-epic", "%s is not a slice of %s in your workspace. Nothing was changed.", id, epicID).
				Then(s.say(fmt.Sprintf("Name slices of %s (status lists them).", epicID), fmt.Sprintf("Choose slices of %s.", epicID)))
		}
		if !slices.Contains(named, id) {
			named = append(named, id)
		}
	}
	h, err := s.Handoff()
	if err != nil {
		return nil, err
	}
	rank := h.Load().EffectiveOrder(local, epicID)
	slices.SortStableFunc(named, func(a, b string) int { return slices.Index(rank, a) - slices.Index(rank, b) })
	made, err := brief.AddEpicWith(s.call, m, words, nil)
	if err != nil {
		return nil, err
	}
	var warned, jira, onGitHubIDs, folderIDs, adoptedNotes []string
	for _, id := range adoptOrder {
		note, err := s.adopt(ctx, id, made.EpicID, toAdopt[id])
		if err != nil {
			return nil, carried(err, []string{fmt.Sprintf("%s was added.", made.EpicID)})
		}
		adoptedNotes = append(adoptedNotes, note)
	}
	for _, id := range named {
		one, err := s.moveOne(id, made, -1)
		if err != nil {
			return nil, carried(err, []string{fmt.Sprintf("%s was added, and the slices before %s were moved to it.", made.EpicID, id)})
		}
		if one.warning != "" {
			warned = append(warned, one.warning)
		}
		if one.jira != "" {
			jira = append(jira, one.jira)
		}
		if one.onGitHub {
			onGitHubIDs = append(onGitHubIDs, id)
		}
		if one.folder {
			folderIDs = append(folderIDs, id)
		}
	}
	onGitHub, folder := len(onGitHubIDs) > 0, len(folderIDs) > 0
	whose, many := "its", false
	if len(named) > 1 {
		whose, many = "their", true
	}
	if shown := append(onGitHubIDs, folderIDs...); many && len(shown) == 1 { // one of several is saved anywhere: named
		whose, many = shown[0]+"'s", false
	}
	github, problem := "not_needed", ""
	if onGitHub {
		github = "in_place"
		if done := s.FinishEpicMoves(ctx); done != nil && len(done.Waiting) > 0 {
			github, problem = "waiting", deref(done.Problem)
		}
	}
	local, _, err = s.local()
	if err != nil {
		return nil, err
	}
	l := h.Load()
	before, _ := s.epic(epicID)
	if before == nil {
		before = old
	}
	note := append([]string{}, warned...)
	if len(named) > 0 {
		note = append(note, fmt.Sprintf("%s is added, and %s %s moved to it from %s, in the order %s had there.", made.EpicID, andList(named), verbFor(len(named)),
			epicID, pick(len(named) > 1, "they", "it")),
			s.githubMoveWords(made.EpicID, github, problem, l.EpicNumber(made.EpicID), folder, whose, many))
	} else {
		note = append(note, fmt.Sprintf("%s is added.", made.EpicID))
	}
	note = append(note, adoptedNotes...)
	note = append(note, jira...)
	return Answer{"epic": made, "from_epic": before, "moved": nonNil(named), "adopted": nonNil(adoptOrder), "orders": l.OrderRows(local, []string{epicID, made.EpicID}), "github": github,
		"warned": nonNil(append(warned, jira...)), "scope_notes": brief.EpicScopeNotes(made, s.App), "factory_authorized": false,
		"note": strings.Join(note, " ")}, nil
}

func pick(many bool, more, one string) string {
	if many {
		return more
	}
	return one
}

func verbFor(n int) string {
	if n == 1 {
		return "is"
	}
	return "are"
}
