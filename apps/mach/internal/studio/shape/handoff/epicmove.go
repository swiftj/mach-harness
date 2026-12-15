package handoff

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"

	"mach/internal/issues/rules"
	"mach/internal/store"
	"mach/internal/studio/shape/tracker"
)

// A slice moved to another epic (0.52.0, slice move --to-epic and epic split). The move is the product manager's: it
// stands here at once, in the slice's draft and in each epic's order. Where the slice has issues on GitHub, each is
// put under the new epic's issue the way marking it ready puts a slice under its epic: the epic named in its marker,
// and its sub-issue parent (or, where a repository has no sub-issues, its epic label and the epics' task lists). That
// write waits in EpicMoves until it is done: tried when the move is made, and again before each refresh reads GitHub,
// so a move made while GitHub cannot be reached is never lost. The marker's epic is not part of the approval (which
// names the revision, spec, why, Jira key and mocks), so the slice's approval still holds and the builders' intake
// follows the new epic without taking the slice as new.

// EpicMove is a slice moved to another epic whose issues on GitHub are not yet all under the new epic's issue.
type EpicMove struct {
	From    string     `json:"from"`
	To      string     `json:"to"`
	At      string     `json:"at"`
	Tries   int        `json:"tries"`
	Problem *string    `json:"problem"`
	Rest    store.Rest `json:"-"`
}

// EpicMovesDone is what putting the waiting moves in place on GitHub came to.
type EpicMovesDone struct {
	Done    []string `json:"done"`
	Waiting []string `json:"waiting"`
	Problem *string  `json:"problem"`
}

var sliceMarkerEpicRE = regexp.MustCompile(`\A(<!-- mach:slice id=SLICE-[0-9]{3,} revision=[0-9]{1,6} epic=#)([0-9]{1,9})( )`)

// withEpic is a slice issue's body with its marker naming another epic's issue; ok is false for a body without a
// slice marker. Nothing else in the body changes, so its why and spec still match the marker and the approval.
func withEpic(body string, number int) (string, bool) {
	m := sliceMarkerEpicRE.FindStringSubmatchIndex(body)
	if m == nil {
		return body, false
	}
	return body[:m[4]] + strconv.Itoa(number) + body[m[5]:], true
}

// sliceIssues are every issue GitHub holds for a slice, as this workspace knows them: its own, its shipped ones and
// those a refresh saw.
func (l *Ledger) sliceIssues(sliceID string) []int {
	var out []int
	add := func(n int) {
		if n != 0 && !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	if e := l.Slices[sliceID]; e != nil {
		if e.Number != nil {
			add(*e.Number)
		}
		for _, n := range e.Shipped {
			add(n)
		}
	}
	for _, row := range l.Seen.Slices[sliceID] {
		add(row.Issue)
	}
	sort.Ints(out)
	return out
}

// WaitingMove is the move of this slice that waits for GitHub; nil for none.
func (l *Ledger) WaitingMove(sliceID string) *EpicMove { return l.EpicMoves[sliceID] }

// MoveToEpic records a slice's move from one epic to another: it leaves the old epic's order and takes its place in
// toOrder; its ready folder, if it has one, names the new epic; and where it has issues on GitHub, their move waits
// to be put in place (FinishEpicMoves). onGitHub says whether it has any.
func (h *Handoff) MoveToEpic(sliceID, from string, to Epic, toOrder []string) (onGitHub bool, err error) {
	err = h.Exclusive(func() error {
		l := h.Load()
		old := l.OrderOf(from)
		old.Slices = slices.DeleteFunc(old.Slices, func(x string) bool { return x == sliceID })
		l.OrderOf(to.EpicID).Slices = slices.Clone(toOrder)
		if len(l.sliceIssues(sliceID)) > 0 {
			onGitHub = true
			move := &EpicMove{From: from, To: to.EpicID, At: h.utcNow()}
			if was := l.EpicMoves[sliceID]; was != nil {
				move.From = was.From // moved twice before GitHub could be reached: one write, to where it is now
			}
			if l.EpicMoves == nil {
				l.EpicMoves = map[string]*EpicMove{}
			}
			l.EpicMoves[sliceID] = move
		}
		if err := h.moveFolder(sliceID, to); err != nil {
			return err
		}
		return h.Save(l)
	})
	return onGitHub, err
}

// moveFolder makes the slice's ready folder, when it has one, name its new epic. Its revision stays: the epic is not
// part of what was approved.
func (h *Handoff) moveFolder(sliceID string, to Epic) error {
	path := filepath.Join(h.ReadyFolder(sliceID), "slice.json")
	if _, err := os.Stat(path); err != nil {
		return nil
	}
	var record FolderSlice
	if err := store.Read(path, &record); err != nil {
		return nil // a folder not in its form is left as it is; marking the slice ready again writes it whole
	}
	record.Epic.EpicID, record.Epic.Title = to.EpicID, to.Title
	return store.Write(path, &record)
}

// FinishEpicMoves puts every waiting move in place on GitHub. epics are this workspace's epics by ID (the new
// epic's text, for its issue when it has none yet, and the old one's, for its task list). It never refuses: what
// could not be done waits, with why, for the next try.
func (h *Handoff) FinishEpicMoves(ctx context.Context, epics map[string]Epic) EpicMovesDone {
	out := EpicMovesDone{Done: []string{}, Waiting: []string{}}
	_ = h.Exclusive(func() error {
		l := h.Load()
		if len(l.EpicMoves) == 0 {
			return nil
		}
		problem := func(why string) error {
			for _, id := range sortedKeys(l.EpicMoves) {
				l.EpicMoves[id].Problem = ptr(why)
				l.EpicMoves[id].Tries++
				out.Waiting = append(out.Waiting, id)
			}
			out.Problem = ptr(why)
			return h.Save(l)
		}
		channel, err := h.Channel(ctx)
		if err != nil {
			return problem(err.Error())
		}
		if channel.Kind != "github" {
			return problem(channel.Why)
		}
		l.ForRepository(channel.Repository)
		if len(l.EpicMoves) == 0 {
			return h.Save(l)
		}
		for _, id := range sortedKeys(l.EpicMoves) {
			move := l.EpicMoves[id]
			to, ok := epics[move.To]
			if !ok {
				delete(l.EpicMoves, id) // the epic is no longer here: the slice is moved again, or marked ready, from where it is
				continue
			}
			var from *Epic
			if e, ok := epics[move.From]; ok {
				from = &e
			}
			if f := h.putMove(ctx, l, channel.Repository, id, from, to); f != nil {
				move.Problem, move.Tries = ptr(tracker.Explain(f)), move.Tries+1
				out.Waiting = append(out.Waiting, id)
				out.Problem = move.Problem
				_ = h.Save(l)
				continue
			}
			delete(l.EpicMoves, id)
			out.Done = append(out.Done, id)
			_ = h.Save(l)
		}
		return h.Save(l)
	})
	return out
}

// putMove puts one slice's issues under the new epic's issue, making that issue when the epic has none yet. Each
// step reads before it writes, so a repeated or interrupted run never writes anything twice.
func (h *Handoff) putMove(ctx context.Context, l *Ledger, repository, sliceID string, from *Epic, to Epic) *tracker.Failure {
	s, f := h.Read(ctx, repository)
	if f != nil {
		return f
	}
	remember(l, s)
	var items []SliceItem
	for _, item := range s.Slices {
		if item.Marker.SliceID == sliceID {
			items = append(items, item)
		}
	}
	if len(items) == 0 {
		return nil // nothing of it is on GitHub after all: it reaches GitHub under its new epic when it is marked ready
	}
	number, err := h.FindEpic(l, s, to)
	if err != nil {
		return tracker.NotOurs(err.Error())
	}
	title := rules.IssueTitle(to.Title)
	if number == 0 {
		chosen := h.epicToWrite(l, to)
		body, err := rules.EpicIssueBodyWith(to.EpicID, chosen.AcceptanceCriteria, chosen.For, chosen.Demo, nil, false)
		if err != nil {
			return tracker.NotOurs(err.Error())
		}
		n, f := h.ensure(ctx, repository, 0, title, body, []string{"mach:epic"}, "mach:epic")
		if f != nil {
			return f
		}
		number = n
		l.Epics[to.EpicID] = &EpicLink{Number: n, TextSHA256: ptr(EpicSHA(title, chosen.AcceptanceCriteria, chosen.For, chosen.Demo))}
		_ = h.Save(l)
	} else if link := l.Epics[to.EpicID]; link == nil || link.Number != number {
		l.Epics[to.EpicID] = &EpicLink{Number: number}
	}
	oldNumbers := map[int]bool{}
	for _, item := range items {
		if item.Marker.Epic != number {
			oldNumbers[item.Marker.Epic] = true
			body, ok := withEpic(item.Body, number)
			if ok {
				if f := h.GitHub.Rewrite(ctx, repository, item.Number, item.Title, body); f != nil {
					return f
				}
			}
		}
	}
	if l.Form == nil {
		_, f := h.GitHub.SubIssues(ctx, repository, number)
		if f != nil && !tracker.SubIssuesUnavailable(f) {
			return f
		}
		form := "sub_issues"
		if f != nil {
			form = "task_list"
		}
		l.Form, l.FormDecidedAt = &form, h.utcNow()
	}
	if *l.Form == "task_list" {
		if f := h.moveTasks(ctx, l, repository, items, number, from, to); f != nil {
			return f
		}
	} else {
		children, f := h.GitHub.SubIssues(ctx, repository, number)
		if f != nil {
			return f
		}
		under := map[int]bool{}
		for _, c := range children {
			under[c.Number] = true
		}
		for _, item := range items {
			if under[item.Number] {
				continue
			}
			id, f := h.GitHub.DatabaseID(ctx, repository, item.Number)
			if f != nil {
				return f
			}
			if e := l.Slices[sliceID]; e != nil && e.Number != nil && *e.Number == item.Number {
				e.ID = &id
			}
			if f := h.GitHub.AddSubIssue(ctx, repository, number, id); f != nil { // takes it from its old parent
				return f
			}
		}
		if f := h.Arrange(ctx, l, repository, to, l.OrderOf(to.EpicID).Slices, sliceID); f != nil {
			return f
		}
	}
	for i := range l.Seen.Slices[sliceID] {
		l.Seen.Slices[sliceID][i].EpicIssue = number
	}
	return nil
}

// moveTasks is the move where the repository has no sub-issues: each issue's epic label, then both epics' task
// lists written again from the issues as they are now.
func (h *Handoff) moveTasks(ctx context.Context, l *Ledger, repository string, items []SliceItem, number int, from *Epic, to Epic) *tracker.Failure {
	label, err := rules.EpicTaskLabel(number)
	if err != nil {
		return tracker.NotOurs(err.Error())
	}
	have, f := h.GitHub.Labels(ctx, repository)
	if f != nil {
		return f
	}
	if !slices.Contains(have, label) {
		if f := h.GitHub.CreateLabel(ctx, repository, label, rules.ProductLabels["mach:epic"].Color, "MACH: a slice of epic #"+strconv.Itoa(number)); f != nil {
			return f
		}
	}
	for _, item := range items {
		var stale []string
		for _, name := range item.Labels {
			if rules.EpicTaskLabelRE.MatchString(name) && name != label {
				stale = append(stale, name)
			}
		}
		if len(stale) > 0 {
			if f := h.GitHub.RemoveLabels(ctx, repository, item.Number, stale); f != nil {
				return f
			}
		}
		if !slices.Contains(item.Labels, label) {
			if f := h.GitHub.AddLabels(ctx, repository, item.Number, []string{label}); f != nil {
				return f
			}
		}
	}
	s, f := h.Read(ctx, repository) // the markers as they are now, so each task list holds its own slices
	if f != nil {
		return f
	}
	lists := []struct {
		epic   Epic
		number int
	}{{to, number}}
	if from != nil {
		if n := l.EpicNumber(from.EpicID); n != 0 {
			lists = append(lists, struct {
				epic   Epic
				number int
			}{*from, n})
		}
	}
	for _, it := range lists {
		chosen := h.epicToWrite(l, it.epic)
		body := h.epicBody(l, chosen, it.number, s, "", 0)
		if _, f := h.ensure(ctx, repository, it.number, rules.IssueTitle(it.epic.Title), body, []string{"mach:epic"}, "mach:epic"); f != nil {
			return f
		}
	}
	return nil
}

// RenameEpicInMoves keeps the moves waiting for GitHub pointed at an epic draft given a new number, and its order.
func (h *Handoff) RenameEpicInMoves(old, new string) error {
	return h.Exclusive(func() error {
		l := h.Load()
		changed := false
		for _, m := range l.EpicMoves {
			if m.To == old {
				m.To, changed = new, true
			}
			if m.From == old {
				m.From, changed = new, true
			}
		}
		if o, ok := l.Order[old]; ok && l.Order[new] == nil {
			l.Order[new], changed = o, true
			delete(l.Order, old)
		}
		if !changed {
			return nil
		}
		return h.Save(l)
	})
}
