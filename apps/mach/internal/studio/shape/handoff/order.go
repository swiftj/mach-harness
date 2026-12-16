package handoff

import (
	"context"
	"slices"
	"sort"

	"mach/internal/issues/rules"
	"mach/internal/studio/shape/tracker"
)

// LocalSlice is what the hand-off needs of a slice draft in the workspace.
type LocalSlice struct {
	EpicID  string
	Title   string
	Status  string
	Shipped bool // 0.53.0: written before Product Studio and shipped (adopted)
}

// Local is the workspace's slice drafts by ID.
type Local map[string]LocalSlice

// Rank orders an epic's slices: the order the product manager set, then any others by slice ID.
type Rank []string

// Rank is the epic's rank from the ledger.
func (l *Ledger) Rank(epicID string) Rank {
	if o := l.Order[epicID]; o != nil {
		return Rank(o.Slices)
	}
	return nil
}

func (r Rank) less(a, b string) bool {
	ia, ib := slices.Index(r, a), slices.Index(r, b)
	switch {
	case ia >= 0 && ib >= 0:
		return ia < ib
	case ia >= 0:
		return true
	case ib >= 0:
		return false
	}
	return a < b
}

// Sorted is ids in this rank.
func (r Rank) Sorted(ids []string) []string {
	out := slices.Clone(ids)
	sort.SliceStable(out, func(a, b int) bool { return r.less(out[a], out[b]) })
	return out
}

func relative(order, among []string) []string {
	var out []string
	for _, id := range order {
		if slices.Contains(among, id) {
			out = append(out, id)
		}
	}
	return out
}

// currentOrder is slice IDs in the order of their issues. A slice with several issues (shipped, then changed) is
// placed by its newest.
func currentOrder(numbers []int, numberToSlice map[int]string) []string {
	type place struct{ at, number int }
	newest := map[string]place{}
	for at, n := range numbers {
		id, ok := numberToSlice[n]
		if ok && (newest[id] == place{} || n > newest[id].number) {
			newest[id] = place{at, n}
		}
	}
	ids := sortedKeys(newest)
	sort.SliceStable(ids, func(a, b int) bool { return newest[ids[a]].at < newest[ids[b]].at })
	return ids
}

// inPlace is the largest set of sub-issues already in the wanted order relative to each other; only the others are
// moved. On a tie, the set that leaves out moved (the slice the product manager moved), so that slice is placed.
func inPlace(desired, current []int64, moved int64) map[int64]bool {
	largest := func(children []int64) map[int64]bool {
		positions := make([]int, len(children))
		for i, c := range children {
			positions[i] = slices.Index(current, c)
		}
		best := make([][]int, len(children))
		var top []int
		for at, position := range positions {
			var longest []int
			for earlier := 0; earlier < at; earlier++ {
				if positions[earlier] < position && len(best[earlier]) > len(longest) {
					longest = best[earlier]
				}
			}
			best[at] = append(slices.Clone(longest), at)
			if len(best[at]) > len(top) {
				top = best[at]
			}
		}
		set := map[int64]bool{}
		for _, at := range top {
			set[children[at]] = true
		}
		return set
	}
	staying := largest(desired)
	if moved != 0 && staying[moved] {
		without := largest(slices.DeleteFunc(slices.Clone(desired), func(c int64) bool { return c == moved }))
		if len(without) == len(staying) {
			return without
		}
	}
	return staying
}

// mergeOrder is GitHub's order, with the slices only this workspace has kept just after the slice they followed here.
func mergeOrder(github, mine []string) []string {
	merged := slices.Clone(github)
	for at, id := range mine {
		if slices.Contains(merged, id) {
			continue
		}
		before := relative(mine[:at], merged)
		where := 0
		if len(before) > 0 {
			where = slices.Index(merged, before[len(before)-1]) + 1
		}
		merged = slices.Insert(merged, where, id)
	}
	return merged
}

// EpicNumber is the epic's issue: linked here, else the lowest GitHub listed for its ID; 0 for none.
func (l *Ledger) EpicNumber(epicID string) int {
	if link := l.Epics[epicID]; link != nil && link.Number != 0 {
		return link.Number
	}
	n := 0
	for _, e := range l.Seen.Epics {
		if e.EpicID == epicID && (n == 0 || e.Number < n) {
			n = e.Number
		}
	}
	return n
}

// IssueOf is the slice's current issue: its own, else the newest open one GitHub holds for it, else the newest; 0 for
// none.
func (l *Ledger) IssueOf(sliceID string) int {
	if e := l.Slices[sliceID]; e != nil && e.Number != nil {
		return *e.Number
	}
	waiting, all := 0, 0
	for _, row := range l.Seen.Slices[sliceID] {
		all = max(all, row.Issue)
		if row.State == "open" && deref(row.StateLabel) != "mach:shipped" {
			waiting = max(waiting, row.Issue)
		}
	}
	if waiting != 0 {
		return waiting
	}
	return all
}

// EpicMembers are the epic's slices: the drafts here that belong to it, and the slices GitHub lists under its issue.
func (l *Ledger) EpicMembers(local Local, epicID string) []string {
	number := l.EpicNumber(epicID)
	members := map[string]bool{}
	for id, s := range local {
		if s.EpicID == epicID {
			members[id] = true
		}
	}
	for id, rows := range l.Seen.Slices {
		if _, here := local[id]; here || number == 0 {
			continue
		}
		for _, row := range rows {
			if row.EpicIssue == number {
				members[id] = true
			}
		}
	}
	return sortedKeys(members)
}

// EffectiveOrder is the epic's slices in the product manager's order.
func (l *Ledger) EffectiveOrder(local Local, epicID string) []string {
	return l.Rank(epicID).Sorted(l.EpicMembers(local, epicID))
}

// EmptyOrder is an epic's order record with nothing in it.
func EmptyOrder() *Order { return &Order{Slices: []string{}} }

// OrderOf is the epic's order record, made empty when it has none.
func (l *Ledger) OrderOf(epicID string) *Order {
	if l.Order[epicID] == nil {
		l.Order[epicID] = EmptyOrder()
	}
	return l.Order[epicID]
}

// OrderRow is one epic's slices in the product manager's order, and whether GitHub shows them the same way.
type OrderRow struct {
	EpicID          string         `json:"epic_id"`
	Issue           *int           `json:"issue"`
	Slices          []OrderedSlice `json:"slices"`
	OnGitHub        bool           `json:"on_github"`
	GitHubOrder     *[]string      `json:"github_order"` // null until GitHub's order was read, as 0.38.1 printed
	GitHubReadAt    *string        `json:"github_read_at"`
	MatchesGitHub   *bool          `json:"matches_github"`
	Unfinished      bool           `json:"unfinished"`
	TakenFromGitHub bool           `json:"taken_from_github"`
	CouldNotRead    bool           `json:"could_not_read"`
	Note            *string        `json:"note"`
}

// OrderedSlice is one slice in an epic's order.
type OrderedSlice struct {
	SliceID     string  `json:"slice_id"`
	Title       *string `json:"title"` // null when neither this workspace nor GitHub gives one
	InWorkspace bool    `json:"in_workspace"`
	Issue       *int    `json:"issue"`
	StateLabel  *string `json:"state_label"`
}

// OrderRows are each epic's slices in the product manager's order; epicIDs nil for every epic known.
func (l *Ledger) OrderRows(local Local, epicIDs []string) []OrderRow {
	if epicIDs == nil {
		known := map[string]bool{}
		for _, s := range local {
			if s.EpicID != "" {
				known[s.EpicID] = true
			}
		}
		for id := range l.Order {
			known[id] = true
		}
		for id := range l.Epics {
			known[id] = true
		}
		epicIDs = sortedKeys(known)
	}
	rows := []OrderRow{}
	for _, epicID := range epicIDs {
		record := l.Order[epicID]
		if record == nil {
			record = EmptyOrder()
		}
		order := Rank(record.Slices).Sorted(l.EpicMembers(local, epicID))
		var there []string
		var readAt *string
		var shown *[]string
		if record.GitHub != nil && record.GitHub.Repository == l.Repo() {
			there, readAt = nonNil(record.GitHub.Slices), ptr(record.GitHub.ReadAt)
			shown = &there
		}
		row := OrderRow{EpicID: epicID, Issue: optional(l.EpicNumber(epicID)), Slices: []OrderedSlice{}, GitHubOrder: shown, GitHubReadAt: readAt,
			Unfinished: record.Move != nil && record.Move.State == "trying", TakenFromGitHub: slices.Contains(l.Seen.OrderTaken, epicID),
			CouldNotRead: slices.Contains(l.Seen.OrderNotRead, epicID)}
		var onGitHub []string
		for _, id := range order {
			n := l.IssueOf(id)
			item := OrderedSlice{SliceID: id, Issue: optional(n)}
			local, here := local[id]
			title := local.Title
			item.InWorkspace = here
			for _, seen := range l.Seen.Slices[id] {
				if seen.Issue == n && n != 0 {
					item.StateLabel = seen.StateLabel
					if title == "" {
						title = seen.Title
					}
				}
			}
			item.Title = nilIfEmpty(title)
			if n != 0 {
				onGitHub = append(onGitHub, id)
			}
			row.Slices = append(row.Slices, item)
		}
		row.OnGitHub = len(onGitHub) > 0
		if there != nil && len(onGitHub) > 0 {
			row.MatchesGitHub = ptr(slices.Equal(relative(there, order), relative(order, there)))
		}
		switch {
		case row.Unfinished:
			row.Note = ptr("Your new order is saved here but is not yet in place on GitHub. Move a slice again to finish; nothing is moved twice.")
		case row.TakenFromGitHub:
			row.Note = ptr("Another product manager changed this order on GitHub; their order was taken at the last refresh.")
		case row.MatchesGitHub != nil && !*row.MatchesGitHub:
			row.Note = ptr("GitHub shows these slices in a different order from yours. Moving a slice puts your order in place.")
		}
		rows = append(rows, row)
	}
	return rows
}

// RenameInOrder keeps a draft given a new number in its place in its epic's order.
func (h *Handoff) RenameInOrder(old, new string) error {
	return h.Exclusive(func() error {
		l := h.Load()
		for _, o := range l.Order {
			for i, id := range o.Slices {
				if id == old {
					o.Slices[i] = new
				}
			}
		}
		return h.Save(l)
	})
}

// githubOrder is the epic's slices in GitHub's order (its sub-issues, or its task list where it has none), with the
// sub-issues when that is the form.
func (h *Handoff) githubOrder(ctx context.Context, repository string, epicNumber int, body string, numberToSlice map[int]string, form *string) ([]string, []tracker.SubIssue, *tracker.Failure) {
	var children []tracker.SubIssue
	var numbers []int
	have := false
	if form == nil || *form != "task_list" {
		found, f := h.GitHub.SubIssues(ctx, repository, epicNumber)
		if f != nil && !(form == nil && tracker.SubIssuesUnavailable(f)) {
			return nil, nil, f
		}
		switch {
		case f == nil && len(found) > 0:
			children, have = found, true
			for _, c := range found {
				numbers = append(numbers, c.Number)
			}
		case f == nil && form != nil && *form == "sub_issues":
			children, have = []tracker.SubIssue{}, true
		}
	}
	if !have {
		children = nil
		numbers = rules.EpicTasks(body)
	}
	return currentOrder(numbers, numberToSlice), children, nil
}

// readOrder reads, for a refresh, each epic's order on GitHub. Where it changed since this workspace last read or
// wrote it, another product manager changed it, and theirs is taken; a move of this workspace's own that has not
// finished is never overwritten. A failure to read one epic keeps what was known.
func (h *Handoff) readOrder(ctx context.Context, l *Ledger, repository string, s *Snapshot, local Local) {
	numberToSlice := map[int]string{}
	for _, item := range s.Slices {
		numberToSlice[item.Number] = item.Marker.SliceID
	}
	var taken, problems []string
	done := map[string]bool{}
	epics := append([]ProductItem{}, s.Epics...)
	sort.Slice(epics, func(a, b int) bool { return epics[a].Number < epics[b].Number })
	for _, item := range epics {
		epicID := item.ID
		link := l.Epics[epicID]
		if !rules.EpicIDRE.MatchString(epicID) || done[epicID] || (link != nil && link.Number != 0 && link.Number != item.Number) {
			continue
		}
		done[epicID] = true
		found, _, f := h.githubOrder(ctx, repository, item.Number, item.Body, numberToSlice, l.Form)
		record := l.OrderOf(epicID)
		if f != nil {
			problems = append(problems, epicID)
			continue
		}
		var last []string
		if record.GitHub != nil && record.GitHub.Repository == repository {
			last = nonNil(record.GitHub.Slices)
		}
		mine := l.EffectiveOrder(local, epicID)
		pending := record.Move != nil && record.Move.State == "trying"
		var changed bool
		if last != nil {
			changed = !slices.Equal(relative(found, last), relative(last, found))
		} else {
			changed = len(record.Slices) == 0 && !slices.Equal(relative(found, mine), relative(mine, found))
		}
		if changed && !pending {
			record.Slices, record.TakenAt = mergeOrder(found, mine), ptr(h.utcNow())
			taken = append(taken, epicID)
		}
		record.GitHub = &OrderGitHub{Repository: repository, Slices: nonNil(found), ReadAt: h.utcNow()}
	}
	l.Seen.OrderTaken, l.Seen.OrderNotRead = nonNil(taken), nonNil(problems)
}

// Arrange puts the epic's slices on GitHub in the product manager's order. It reads GitHub first and moves only what
// is out of place, so a repeated or interrupted run never moves anything twice. Where either of two slices could be
// moved, the one the product manager moved is.
func (h *Handoff) Arrange(ctx context.Context, l *Ledger, repository string, epic Epic, wanted []string, moved string) *tracker.Failure {
	s, f := h.Read(ctx, repository)
	if f != nil {
		return f
	}
	remember(l, s)
	epicNumber, err := h.FindEpic(l, s, epic)
	if err != nil {
		return tracker.NotOurs(err.Error())
	}
	if epicNumber == 0 {
		return nil
	}
	if link := l.Epics[epic.EpicID]; link == nil || link.Number != epicNumber {
		l.Epics[epic.EpicID] = &EpicLink{Number: epicNumber}
	}
	item := productItem(s.Epics, epicNumber)
	numberToSlice := map[int]string{}
	for _, it := range s.Slices {
		numberToSlice[it.Number] = it.Marker.SliceID
	}
	_, children, f := h.githubOrder(ctx, repository, epicNumber, item.Body, numberToSlice, l.Form)
	if f != nil {
		return f
	}
	record := l.OrderOf(epic.EpicID)
	if children == nil || (len(children) == 0 && (l.Form == nil || *l.Form != "sub_issues")) {
		if (l.Form == nil || *l.Form != "task_list") && len(rules.EpicTasks(item.Body)) == 0 {
			return nil // no slice of this epic is listed on GitHub yet
		}
		chosen := h.epicToWrite(l, epic)
		body := h.epicBody(l, chosen, epicNumber, s, "", 0)
		if _, f := h.ensure(ctx, repository, epicNumber, rules.IssueTitle(epic.Title), body, []string{"mach:epic"}, "mach:epic"); f != nil {
			return f
		}
		record.GitHub = &OrderGitHub{Repository: repository, Slices: nonNil(currentOrder(rules.EpicTasks(body), numberToSlice)), ReadAt: h.utcNow()}
		return nil
	}
	type pick struct {
		id     int64
		number int
	}
	newest := map[string]pick{}
	for _, c := range children {
		if id, ok := numberToSlice[c.Number]; ok && (newest[id] == pick{} || c.Number > newest[id].number) {
			newest[id] = pick{c.ID, c.Number}
		}
	}
	var desired []int64
	for _, id := range wanted {
		if p, ok := newest[id]; ok {
			desired = append(desired, p.id)
		}
	}
	current := make([]int64, 0, len(children))
	numbers := map[int64]int{}
	for _, c := range children {
		current = append(current, c.ID)
		numbers[c.ID] = c.Number
	}
	staying := inPlace(desired, current, newest[moved].id)
	for at, child := range desired {
		if staying[child] {
			continue
		}
		var after, before int64
		if at > 0 {
			after = desired[at-1]
		} else {
			for _, other := range desired {
				if staying[other] {
					before = other
					break
				}
			}
		}
		if f := h.GitHub.PlaceSubIssue(ctx, repository, epicNumber, child, after, before); f != nil {
			return f
		}
		current = slices.DeleteFunc(current, func(c int64) bool { return c == child })
		where := slices.Index(current, before)
		if after != 0 {
			where = slices.Index(current, after) + 1
		}
		current = slices.Insert(current, max(where, 0), child)
	}
	order := make([]int, 0, len(current))
	for _, c := range current {
		order = append(order, numbers[c])
	}
	record.GitHub = &OrderGitHub{Repository: repository, Slices: nonNil(currentOrder(order, numberToSlice)), ReadAt: h.utcNow()}
	return nil
}
