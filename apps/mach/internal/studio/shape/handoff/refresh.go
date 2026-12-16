package handoff

import (
	"context"
	"slices"
	"sort"

	"mach/internal/issues/rules"
	"mach/internal/studio/product"
	"mach/internal/studio/shape/tracker"
)

// Block is what a refresh says of GitHub: never a refusal, a problem is reported here.
type Block struct {
	Repository       *string           `json:"repository"`
	Refreshed        bool              `json:"refreshed"`
	Problem          *string           `json:"problem"`
	RefreshedAt      *string           `json:"refreshed_at"`
	Form             *string           `json:"form"`
	ProjectIssue     *int              `json:"project_issue"`
	ProjectURL       *string           `json:"project_url"`
	Epics            map[string]int    `json:"epics"`
	EpicURLs         map[string]string `json:"epic_urls"`
	Slices           []SliceRow        `json:"slices"`
	Order            []OrderRow        `json:"order"`
	Principles       PublishedView     `json:"principles"`
	SameIDTwice      []Clash           `json:"same_id_twice"`
	ChangedElsewhere []TextChanged     `json:"changed_elsewhere"`
	TextTaken        []TextNote        `json:"text_taken"`
	Needs            *PublishedView    `json:"needs,omitempty"`
}

// Found is the project as GitHub holds it, read once now (the shape package's from_github read). A refresh given
// one that was read does not list GitHub again.
type Found struct {
	Checked    bool
	Connected  bool
	Problem    string
	Repository string
	Snapshot   *Snapshot
}

// Refresh reads the project, epics and slices from their issues and says for each slice whether it still matches
// its approval and whether someone else saved a newer version. It never refuses for GitHub: a problem is reported in
// the block. It also says whether someone else changed the project's or an epic's text (taking it when nothing here
// waits to be written), and which IDs more than one open issue holds; this workspace's own later slice issue among
// them is closed.
func (h *Handoff) Refresh(ctx context.Context, local Local, project *Project, epics map[string]Epic, found *Found) Block {
	if h.ForcedToFolder() {
		return h.block(ctx, "", ForcedFolder, local, false)
	}
	if found != nil && found.Checked {
		return h.refreshed(ctx, local, project, epics, found.Repository, found.Snapshot)
	}
	if found != nil && found.Connected && found.Problem != "" && h.GitHub.Installed() {
		return h.failed(ctx, found.Repository, found.Problem, local) // read once and failed: not tried twice
	}
	if !h.GitHub.Installed() {
		return h.block(ctx, "", "The GitHub tool (gh) is not installed on this computer.", local, false)
	}
	repository, f := h.GitHub.Repository(ctx)
	if repository == "" {
		if f == nil {
			return h.block(ctx, "", "", local, false)
		}
		return h.failed(ctx, "", tracker.Explain(f), local)
	}
	s, f := h.Read(ctx, repository)
	if f != nil {
		return h.failed(ctx, repository, tracker.Explain(f), local)
	}
	return h.refreshed(ctx, local, project, epics, repository, s)
}

func (h *Handoff) refreshed(ctx context.Context, local Local, project *Project, epics map[string]Epic, repository string, s *Snapshot) Block {
	err := h.Exclusive(func() error {
		l := h.Load()
		l.ForRepository(repository)
		remember(l, s)
		l.Seen.Clashes = h.clashes(ctx, l, repository, s)
		settleEpicLost(l, s)
		_ = h.Save(l)
		if err := h.readText(l, s, project, epics); err != nil {
			return err
		}
		rows := map[string][]SeenSlice{}
		for _, item := range s.Slices {
			found, f := h.readComments(ctx, repository, item.Number)
			rows[item.Marker.SliceID] = append(rows[item.Marker.SliceID], h.describe(item, found, f))
		}
		now := h.utcNow()
		l.Seen.RefreshedAt, l.Seen.Problem, l.Seen.ProblemAt, l.Seen.Slices = now, product.Keep[string](nil), product.Keep[string](nil), rows
		l.Seen.Project = []SeenProject{}
		for _, p := range s.Projects {
			sp := SeenProject{Number: p.Number, ProjectID: p.ID, State: p.State}
			if t := ParseProjectText(p.Title, p.Body); t != nil {
				sp.Name = &t.Name
			}
			l.Seen.Project = append(l.Seen.Project, sp)
		}
		h.rememberEpics(l, s)
		h.readOrder(ctx, l, repository, s, local)
		for _, k := range Sets {
			h.readSet(ctx, k, l, repository, s)
		}
		return h.Save(l)
	})
	if err != nil {
		return h.failed(ctx, repository, err.Error(), local)
	}
	return h.block(ctx, repository, "", local, true)
}

// settleEpicLost forgets an epic refused because another epic's issue took its number at the same moment, once its
// number is free again on GitHub, or once this workspace's epic is linked to an issue.
func settleEpicLost(l *Ledger, s *Snapshot) {
	held := map[string]bool{}
	for _, e := range s.Epics {
		if e.State == "open" {
			held[e.ID] = true
		}
	}
	for id := range l.Seen.EpicLost {
		if !held[id] || (l.Epics[id] != nil && l.Epics[id].Number != 0) {
			delete(l.Seen.EpicLost, id)
		}
	}
}

// ForgetEpicLost is epic renumber's: the draft no longer uses the number another epic's issue took.
func (h *Handoff) ForgetEpicLost(epicID string) error {
	return h.Exclusive(func() error {
		l := h.Load()
		if _, ok := l.Seen.EpicLost[epicID]; !ok {
			return nil
		}
		delete(l.Seen.EpicLost, epicID)
		return h.Save(l)
	})
}

// clashes are the IDs held by more than one open issue (made at the same moment and missed then). This workspace's
// own later slice issue is closed here unless the builders already took it; everything else is only reported.
func (h *Handoff) clashes(ctx context.Context, l *Ledger, repository string, s *Snapshot) []Clash {
	found := []Clash{}
	bySlice := map[string][]SliceItem{}
	for _, item := range s.Slices {
		if item.State == "open" && !item.HasLabel("mach:shipped") {
			bySlice[item.Marker.SliceID] = append(bySlice[item.Marker.SliceID], item)
		}
	}
	var closed []int
	for _, id := range sortedKeys(bySlice) {
		items := bySlice[id]
		if len(items) < 2 {
			continue
		}
		sort.Slice(items, func(a, b int) bool { return items[a].Number < items[b].Number })
		holder, later := items[0], items[1:]
		e := l.Slices[id]
		if e == nil {
			e = &Entry{}
		}
		var yours *string
		if e.Number != nil && *e.Number == holder.Number {
			yours = ptr("kept")
		}
		var others []int
		for _, item := range later {
			others = append(others, item.Number)
			if e.Number == nil || *e.Number != item.Number || e.TakenAt != nil {
				continue // only an issue this workspace made itself is closed here; one opened from GitHub is someone else's
			}
			if item.HasLabel("mach:building") || item.HasLabel("mach:question") {
				yours = ptr("taken_by_builders")
				continue
			}
			if f := h.standDown(ctx, repository, item.Number, "slice", id, holder.Number); f != nil {
				yours = ptr("not_closed")
				continue
			}
			e.Number, e.ID, e.Run, e.Saved, e.Shared = nil, nil, nil, nil, nil
			e.Lost = &Lost{Issue: item.Number, Holder: holder.Number, At: h.utcNow(), Closed: true}
			closed = append(closed, item.Number)
			yours = ptr("closed")
		}
		found = append(found, Clash{Kind: "slice", ID: ptr(id), Kept: ptr(holder.Number), Others: others, Yours: yours,
			URLs: IssueURLs(repository, append([]int{holder.Number}, others...))})
	}
	s.Slices = slices.DeleteFunc(s.Slices, func(item SliceItem) bool { return slices.Contains(closed, item.Number) })
	byEpic := map[string][]int{}
	for _, e := range s.Epics {
		if e.State == "open" && rules.EpicIDRE.MatchString(e.ID) {
			byEpic[e.ID] = append(byEpic[e.ID], e.Number)
		}
	}
	for _, id := range sortedKeys(byEpic) {
		numbers := byEpic[id]
		if len(numbers) < 2 {
			continue
		}
		sort.Ints(numbers)
		var yours *string
		if link := l.Epics[id]; link != nil {
			if link.Number == numbers[0] {
				yours = ptr("kept")
			} else if slices.Contains(numbers[1:], link.Number) {
				yours = ptr("other")
			}
		}
		found = append(found, Clash{Kind: "epic", ID: ptr(id), Kept: ptr(numbers[0]), Others: numbers[1:], Yours: yours, URLs: IssueURLs(repository, numbers)})
	}
	var projects []int
	for _, p := range s.Projects {
		if p.State == "open" {
			projects = append(projects, p.Number)
		}
	}
	sort.Ints(projects)
	if len(projects) > 1 {
		used := projects[0]
		if l.Project != nil && slices.Contains(projects, l.Project.Number) {
			used = l.Project.Number
		}
		found = append(found, Clash{Kind: "project", Others: projects, Used: ptr(used), URLs: IssueURLs(repository, projects)})
	}
	for i := range found {
		found[i].Note = clashNote(found[i], h.App)
	}
	return found
}

// readText compares, for a refresh, the project's and each epic's text on GitHub with what this workspace last saw.
// GitHub's is taken when nothing here waits to be written (or this workspace never saw it); when both changed, it
// waits for the product manager's choice.
func (h *Handoff) readText(l *Ledger, s *Snapshot, project *Project, epics map[string]Epic) error {
	if l.Seen.TextChanged == nil {
		l.Seen.TextChanged = map[string]*TextWaiting{}
	}
	if project != nil {
		var open []ProductItem
		for _, p := range s.Projects {
			if p.State == "open" {
				open = append(open, p)
			}
		}
		var item *ProductItem
		if l.Project != nil {
			item = productItem(s.Projects, l.Project.Number)
		}
		if item == nil && len(open) == 1 && open[0].ID == project.ProjectID {
			item = &open[0]
		}
		if item != nil {
			if l.Project == nil {
				l.Project = &ProjectLink{}
			}
			l.Project.Number = item.Number
			plan, theirs := h.projectChoice(l, item, *project)
			if plan == "write" {
				delete(l.Seen.TextChanged, "project")
			} else if err := h.settleText(l, "project", "", item.Number, plan, theirs, RawSHA(item.Title, item.Body)); err != nil {
				return err
			}
		}
	}
	for _, id := range sortedKeys(epics) {
		epic := epics[id]
		epic.EpicID = id
		linked := 0
		if link := l.Epics[id]; link != nil {
			linked = link.Number
		}
		item := productItem(s.Epics, linked)
		if item == nil && linked == 0 {
			title := rules.IssueTitle(epic.Title)
			sorted := append([]ProductItem{}, s.Epics...)
			sort.Slice(sorted, func(a, b int) bool { return sorted[a].Number < sorted[b].Number })
			for i := range sorted {
				if sorted[i].ID == id && sorted[i].State == "open" && sorted[i].Title == title {
					item = &sorted[i]
					break
				}
			}
		}
		if item == nil {
			continue
		}
		if linked != item.Number {
			l.Epics[id] = &EpicLink{Number: item.Number}
		}
		plan, theirs := h.epicChoice(l, epic, item)
		if plan == "write" {
			delete(l.Seen.TextChanged, id)
		} else if err := h.settleText(l, "epic", id, item.Number, plan, theirs, RawSHA(item.Title, item.Body)); err != nil {
			return err
		}
	}
	return nil
}

// TextTaken records reconcile --take theirs: this workspace now holds GitHub's text, and has seen it.
func (h *Handoff) TextTaken(kind, epicID string, fields Text) error {
	return h.Exclusive(func() error {
		l := h.Load()
		key := epicID
		if kind == "project" {
			key = "project"
			if l.Project != nil {
				l.Project.TextSHA256 = ptr(ProjectSHA(fields.Name, fields.Vision, fields.Outcomes))
			}
		} else if link := l.Epics[epicID]; link != nil {
			link.TextSHA256 = ptr(EpicTextSHA(&fields))
		}
		delete(l.Seen.TextChanged, key)
		return h.Save(l)
	})
}

// TextKept records reconcile --take mine: GitHub's version counts as seen, so the next slice marked ready writes this
// workspace's over it.
func (h *Handoff) TextKept(key string) error {
	return h.Exclusive(func() error {
		l := h.Load()
		w := l.Seen.TextChanged[key]
		delete(l.Seen.TextChanged, key)
		if w != nil {
			sha := w.RawSHA256
			switch {
			case w.Readable && key == "project":
				sha = ptr(ProjectSHA(deref(w.Name), deref(w.Vision), w.Outcomes))
			case w.Readable:
				sha = ptr(EpicSHA(deref(w.Title), w.AcceptanceCriteria, deref(w.For), deref(w.Demo)))
			}
			if key == "project" && l.Project != nil {
				l.Project.TextSHA256 = sha
			} else if link := l.Epics[key]; link != nil {
				link.TextSHA256 = sha
			}
		}
		return h.Save(l)
	})
}

// failed keeps a read of GitHub that did not finish, so status can say what may be out of date.
func (h *Handoff) failed(ctx context.Context, repository, problem string, local Local) Block {
	_ = h.Exclusive(func() error { // another command holding the record: the block still says what went wrong
		l := h.Load()
		l.Seen.Problem, l.Seen.ProblemAt = product.KeepValue(problem), product.KeepValue(h.utcNow())
		return h.Save(l)
	})
	return h.block(ctx, repository, problem, local, false)
}

// describe is one slice issue as a refresh records it: whether it still matches its approval, who approved it, the
// builders' question, and when each moment happened.
func (h *Handoff) describe(item SliceItem, found []tracker.Comment, f *tracker.Failure) SeenSlice {
	m := item.Marker
	var approved *rules.Approval
	for _, a := range rules.Approvals(bodies(found)...) {
		if a.SliceID == m.SliceID && a.Revision == m.Revision {
			a := a
			approved = &a
		}
	}
	matches := m.Intact && approved != nil && approved.SpecSHA256 == m.SpecSHA256 && approved.WhySHA256 == m.WhySHA256 &&
		approved.Jira == deref(m.Jira) && approved.MocksSHA256 == m.MocksSHA256 && sameSmall(approved.Small, m.Small)
	var label *string
	for _, name := range []string{"mach:question", "mach:shipped", "mach:building", "mach:ready"} {
		if item.HasLabel(name) {
			label = ptr(name)
			break
		}
	}
	row := SeenSlice{Issue: item.Number, State: item.State, StateLabel: label, Revision: m.Revision, Title: rules.ListTitle(item.Title),
		EpicIssue: m.Epic, CommentsRead: product.KeepValue(f == nil), Times: h.times(m, found), Stage: m.Stage, Assignees: item.Assignees}
	if m.Stage != "" {
		row.Sig = GitHubSig(m, item.BodySHA256)
	}
	if f == nil {
		if m.Stage == "" { // 0.53.0: a shared draft or an adopted slice has no approval to match
			row.MatchesApproval = ptr(matches)
		}
	}
	if approved != nil {
		row.ApprovedBy = ptr(approved.By)
	}
	if deref(label) == "mach:question" {
		if q, ok := rules.BuildersQuestion(bodies(found)); ok {
			row.Question = &q
		}
	}
	return row
}

// times are when this version was marked ready (its approval comment), and when the builders took it, asked their
// question and shipped it (MACH's status comments), as GitHub dated the comments.
func (h *Handoff) times(m *rules.SliceBody, found []tracker.Comment) Times {
	latest := func(match func(string) bool) *string {
		var best string
		for _, c := range found {
			if c.CreatedAt != "" && match(c.Body) && c.CreatedAt > best {
				best = c.CreatedAt
			}
		}
		return nilIfEmpty(best)
	}
	approval := func(body string) bool {
		for _, a := range rules.Approvals(body) {
			if a.SliceID == m.SliceID && a.Revision == m.Revision && a.SpecSHA256 == m.SpecSHA256 && a.WhySHA256 == m.WhySHA256 {
				return true
			}
		}
		return false
	}
	moment := func(name string) func(string) bool {
		return func(body string) bool {
			for _, found := range rules.StatusMarkerRE.FindAllStringSubmatch(body, -1) {
				if found[1] == name {
					return true
				}
			}
			return false
		}
	}
	return Times{MarkedReady: latest(approval), Building: product.Keep(latest(moment("building"))), Question: latest(moment("question")),
		Shipped: product.Keep(latest(moment("shipped")))}
}

func (h *Handoff) block(ctx context.Context, repository, problem string, local Local, refreshed bool) Block {
	l := h.Load()
	repo := repository
	if repo == "" {
		repo = l.Repo()
	}
	b := Block{Repository: nilIfEmpty(repository), Refreshed: refreshed, Problem: nilIfEmpty(problem), RefreshedAt: nilIfEmpty(l.Seen.RefreshedAt),
		Form: l.Form, Epics: map[string]int{}, EpicURLs: map[string]string{}, Slices: l.SliceRows(local), Order: l.OrderRows(local, nil),
		Principles: Principles.View(l), SameIDTwice: nonNilClashes(l.Seen.Clashes), ChangedElsewhere: l.TextChangedView(), TextTaken: []TextNote{}}
	if l.Project != nil {
		b.ProjectIssue = ptr(l.Project.Number)
		if url := IssueURL(repo, l.Project.Number); url != "" {
			b.ProjectURL = &url
		}
	}
	for id, link := range l.Epics {
		b.Epics[id] = link.Number
		if url := IssueURL(repo, link.Number); url != "" {
			b.EpicURLs[id] = url
		}
	}
	for _, note := range h.TextNotes {
		if note.Taken {
			b.TextTaken = append(b.TextTaken, note)
		}
	}
	if l.Needs != nil || l.Seen.Needs != nil {
		v := Needs.View(l)
		b.Needs = &v
	}
	return b
}

func nonNilClashes(c []Clash) []Clash {
	if c == nil {
		return []Clash{}
	}
	return c
}
