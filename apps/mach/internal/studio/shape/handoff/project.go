package handoff

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"

	"mach/internal/issues/rules"
	"mach/internal/refusal"
	"mach/internal/studio/shape/tracker"
)

// FindProject is the project's issue on GitHub for this workspace, 0 for none yet. More than one open project issue
// is a warning, never a stop: MACH carries on with the one this workspace follows, else this project's oldest, else
// the oldest. It refuses only for a repository whose project is a different one.
func (h *Handoff) FindProject(l *Ledger, s *Snapshot, project Project) (int, error) {
	var several, mine, same []int
	var others []ProductItem
	for _, p := range s.Projects {
		if p.State != "open" {
			continue
		}
		several = append(several, p.Number)
		if p.ID == project.ProjectID {
			mine = append(mine, p.Number)
			same = append(same, p.Number)
		} else {
			others = append(others, p)
		}
	}
	sort.Ints(several)
	sort.Ints(mine)
	sort.Ints(same)
	linked := 0
	if l.Project != nil {
		linked = l.Project.Number
	}
	if len(several) > 1 {
		chosen, why := 0, ""
		switch {
		case slices.Contains(several, linked):
			chosen, why = linked, "the one this workspace already follows"
		case len(mine) > 0:
			chosen, why = mine[0], "the oldest one that holds this project"
		default:
			chosen, why = several[0], "the oldest"
		}
		words := SeveralProjects(several, chosen, why, h.App)
		if !slices.Contains(h.Warnings, words) {
			h.Warnings = append(h.Warnings, words)
		}
		if chosen != linked {
			if item := productItem(s.Projects, chosen); item != nil && item.ID != project.ProjectID {
				return 0, refusal.New("different-project", DifferentProject(item.ID, item.Number)).Then("Connect this project to its own GitHub repository.")
			}
		}
		return chosen, nil
	}
	if linked != 0 && productItem(s.Projects, linked) != nil {
		return linked, nil
	}
	if len(same) == 0 && len(others) > 0 {
		return 0, refusal.New("different-project", DifferentProject(others[0].ID, others[0].Number)).Then("Connect this project to its own GitHub repository.")
	}
	if len(same) > 0 {
		return same[0], nil
	}
	return 0, nil
}

// NumberTaken is the refusal when the slice's or epic's number is held on GitHub by someone else's issue. Never a
// stop for the product manager: marking ready gives their item the next free number and carries on in the same act.
// Lost is true when GitHub made the other issue first at the same moment, and this one was closed, never ready.
type NumberTaken struct {
	*refusal.Refusal
	Kind   string // "slice" or "epic"
	ID     string
	Holder int
	Closed int
	By     *string
	Lost   bool
}

func (e *NumberTaken) Error() string { return e.Refusal.Error() }
func (e *NumberTaken) Unwrap() error { return e.Refusal }

// FindEpic is the epic's issue, 0 for none yet. An epic issue holding the same ID with another title is someone
// else's: NumberTaken.
func (h *Handoff) FindEpic(l *Ledger, s *Snapshot, epic Epic) (int, error) {
	if link := l.Epics[epic.EpicID]; link != nil && productItem(s.Epics, link.Number) != nil {
		return link.Number, nil
	}
	title := rules.IssueTitle(epic.Title)
	var sameID []ProductItem
	var matching []int
	for _, e := range s.Epics {
		if e.ID == epic.EpicID {
			sameID = append(sameID, e)
			if e.Title == title {
				matching = append(matching, e.Number)
			}
		}
	}
	sort.Ints(matching)
	if len(sameID) > 0 && len(matching) == 0 {
		h.rememberEpics(l, s)
		_ = h.Save(l)
		return 0, &NumberTaken{Refusal: refusal.Newf("renumber-epic", "%s is already used on GitHub by another epic (#%d).", epic.EpicID, sameID[0].Number).
			Then("Mark the slice ready again: MACH gives the epic the next free number."), Kind: "epic", ID: epic.EpicID, Holder: sameID[0].Number}
	}
	if len(matching) > 0 {
		return matching[0], nil
	}
	return 0, nil
}

// kept are the published sections a rewrite of the project's issue keeps, each set on its own: the one on GitHub
// when it is intact and not older than what this workspace published, else this workspace's own published set, else
// none. Marking a slice ready, or publishing one set, never changes the other.
func (h *Handoff) kept(l *Ledger, body string) Sections {
	var s Sections
	for _, k := range Sets {
		record := *k.record(l)
		theirs := k.parse(body)
		var revision int
		var items []byte
		var extra []string
		have := false
		if record != nil && savedIn(record, "github") && len(record.Published) > 0 && record.Revision != nil {
			revision, items, extra, have = *record.Revision, record.Published, record.None, true
		}
		if theirs != nil && theirs.Intact && (!have || theirs.Revision >= revision) {
			revision, items, extra, have = theirs.Revision, theirs.Items, theirs.Extra, true
		}
		if have {
			k.section(&s, revision, items, extra)
		}
	}
	return s
}

// projectChoice is what to do with the project's text on its issue, and GitHub's text (nil when not in MACH's form).
// It is written over only when GitHub still holds what this workspace last saw there.
func (h *Handoff) projectChoice(l *Ledger, item *ProductItem, project Project) (string, *Text) {
	mine := ProjectSHA(rules.IssueTitle(project.Name), project.Vision, project.Outcomes)
	theirs := ParseProjectText(item.Title, item.Body)
	var theirSHA, seen *string
	if theirs != nil {
		theirSHA = ptr(ProjectSHA(theirs.Name, theirs.Vision, theirs.Outcomes))
	}
	if l.Project != nil {
		seen = l.Project.TextSHA256
	}
	return textPlan(seen, mine, theirSHA, RawSHA(item.Title, item.Body)), theirs
}

func (h *Handoff) epicChoice(l *Ledger, epic Epic, item *ProductItem) (string, *Text) {
	mine := EpicSHA(rules.IssueTitle(epic.Title), epic.AcceptanceCriteria, epic.For, epic.Demo)
	theirs := ParseEpicText(item.Title, item.Body)
	var theirSHA, seen *string
	if theirs != nil {
		theirSHA = ptr(EpicTextSHA(theirs))
	}
	if link := l.Epics[epic.EpicID]; link != nil {
		seen = link.TextSHA256
	}
	return textPlan(seen, mine, theirSHA, RawSHA(item.Title, item.Body)), theirs
}

// settleText records what was decided for text this workspace does not write: the same as GitHub's, taken from
// GitHub, or changed by someone else and waiting for the product manager's choice (reconcile).
func (h *Handoff) settleText(l *Ledger, kind, epicID string, number int, plan string, theirs *Text, raw string) error {
	key := epicID
	if kind == "project" {
		key = "project"
	}
	if l.Seen.TextChanged == nil {
		l.Seen.TextChanged = map[string]*TextWaiting{}
	}
	if plan == "take" && theirs != nil && h.Adopt == nil {
		plan = "changed" // nothing here can take it in, so nothing is written over either
	}
	if (plan == "same" || plan == "take") && theirs != nil {
		if plan == "take" {
			if err := h.Adopt(kind, epicID, *theirs); err != nil {
				return err
			}
			h.TextNotes = append(h.TextNotes, TextNote{Kind: kind, Target: key, Issue: number, Taken: true})
		}
		var sha string
		if kind == "project" {
			sha = ProjectSHA(theirs.Name, theirs.Vision, theirs.Outcomes)
			if l.Project == nil {
				l.Project = &ProjectLink{Number: number}
			}
			l.Project.TextSHA256 = &sha
		} else {
			sha = EpicTextSHA(theirs)
			if l.Epics[epicID] == nil {
				l.Epics[epicID] = &EpicLink{Number: number}
			}
			l.Epics[epicID].TextSHA256 = &sha
		}
		delete(l.Seen.TextChanged, key)
		return nil
	}
	if kind == "epic" && l.Epics[epicID] == nil {
		l.Epics[epicID] = &EpicLink{Number: number}
	}
	w := &TextWaiting{Issue: number, Readable: theirs != nil, RawSHA256: ptr(raw), ReadAt: h.utcNow()}
	if theirs != nil {
		if kind == "project" {
			w.Name, w.Vision, w.Outcomes = ptr(theirs.Name), ptr(theirs.Vision), theirs.Outcomes
		} else {
			w.Title, w.AcceptanceCriteria = ptr(theirs.Title), nonNil(theirs.AcceptanceCriteria)
			w.For, w.Demo = nilIfEmpty(theirs.For), nilIfEmpty(theirs.Demo)
		}
	}
	l.Seen.TextChanged[key] = w
	h.TextNotes = append(h.TextNotes, TextNote{Kind: kind, Target: key, Issue: number, Changed: true})
	return nil
}

// syncProject brings the project's issue and this workspace into step without writing over anyone (slice ready).
func (h *Handoff) syncProject(ctx context.Context, l *Ledger, repository string, number int, project Project, s *Snapshot) (*tracker.Failure, error) {
	item := productItem(s.Projects, number)
	if item == nil { // not read with MACH's label: written as before
		return h.writeProject(ctx, l, repository, number, project, h.kept(l, ""), false)
	}
	if l.Project == nil {
		l.Project = &ProjectLink{}
	}
	l.Project.Number = number
	plan, theirs := h.projectChoice(l, item, project)
	if plan == "write" {
		return h.writeProject(ctx, l, repository, number, project, h.kept(l, item.Body), false)
	}
	if err := h.settleText(l, "project", "", number, plan, theirs, RawSHA(item.Title, item.Body)); err != nil {
		return nil, err
	}
	if !l.Project.PinTried { // made by a run whose answer was lost: pinned once, as when it is made
		l.Project.PinTried, l.Project.Pinned = true, ptr(h.GitHub.Pin(ctx, repository, number) == nil)
	}
	return nil, nil
}

// syncEpic is the epic as it is to be written, and whether this workspace's criteria may replace GitHub's.
func (h *Handoff) syncEpic(l *Ledger, epic Epic, number int, item *ProductItem) (Epic, bool, error) {
	plan, theirs := h.epicChoice(l, epic, item)
	if plan == "write" {
		h.chosen[epic.EpicID] = epic
		return epic, true, nil
	}
	if err := h.settleText(l, "epic", epic.EpicID, number, plan, theirs, RawSHA(item.Title, item.Body)); err != nil {
		return epic, false, err
	}
	chosen := epic
	if theirs != nil {
		chosen.AcceptanceCriteria, chosen.For, chosen.Demo = theirs.AcceptanceCriteria, theirs.For, theirs.Demo
	}
	h.chosen[epic.EpicID] = chosen
	return chosen, false, nil
}

// epicToWrite is the epic's criteria as the task list rewrites them: as decided in this command, else GitHub's while
// someone else's change waits for a choice, else this workspace's.
func (h *Handoff) epicToWrite(l *Ledger, epic Epic) Epic {
	if chosen, ok := h.chosen[epic.EpicID]; ok {
		return chosen
	}
	if w := l.Seen.TextChanged[epic.EpicID]; w != nil && w.AcceptanceCriteria != nil {
		epic.AcceptanceCriteria, epic.For, epic.Demo = w.AcceptanceCriteria, deref(w.For), deref(w.Demo)
	}
	return epic
}

// writeProject creates the project's issue, or brings its title and body up to date, with the published sections
// given. Pinned once. What this workspace last saw of the text becomes that text, unless keepSeen (GitHub's text was
// written back while someone else's change waits for a choice).
func (h *Handoff) writeProject(ctx context.Context, l *Ledger, repository string, number int, project Project, sections Sections, keepSeen bool) (*tracker.Failure, error) {
	body, err := rules.ProjectIssueBody(project.ProjectID, project.Vision, project.Outcomes, sections.Principles, sections.Needs)
	if err != nil {
		return nil, refusal.New("not-in-form", "The project's issue cannot be written: "+err.Error()+".").Then("Check the project's name, vision and outcomes.")
	}
	title := rules.IssueTitle(project.Name)
	made := number == 0
	number, f := h.ensure(ctx, repository, number, title, body, []string{"mach:project"}, "mach:project")
	if f != nil {
		return f, nil
	}
	if l.Project == nil {
		l.Project = &ProjectLink{}
	}
	l.Project.Number = number
	if !keepSeen {
		l.Project.TextSHA256 = ptr(ProjectSHA(title, project.Vision, project.Outcomes))
		delete(l.Seen.TextChanged, "project")
	}
	if made {
		_ = h.Save(l)
		// M20: look again. Someone else may have made the project's issue at the same moment; the one GitHub made
		// first is kept.
		earlier, f := h.earlierOpen(ctx, repository, "mach:project", func(p ProductItem, _ SliceItem) bool { return p.Kind == "project" }, number)
		if f != nil {
			return f, nil
		}
		if earlier != nil {
			if f := h.standDown(ctx, repository, number, "project", project.ProjectID, earlier.Number); f != nil {
				return f, nil
			}
			l.Project = &ProjectLink{Number: earlier.Number, PinTried: true}
			_ = h.Save(l)
			if earlier.ID != project.ProjectID {
				return nil, refusal.New("different-project", DifferentProject(earlier.ID, earlier.Number)).Then("Connect this project to its own GitHub repository.")
			}
			return h.syncProject(ctx, l, repository, earlier.Number, project, &Snapshot{Projects: []ProductItem{*earlier}})
		}
	}
	if !l.Project.PinTried {
		// Pinned once. A repository holds only a few pinned issues, so not pinning stops nothing.
		l.Project.PinTried, l.Project.Pinned = true, ptr(h.GitHub.Pin(ctx, repository, number) == nil)
	}
	return nil, nil
}

// ensure creates the issue, or brings an existing one's title and body up to date. An existing issue is changed only
// while it carries required, one of MACH's own labels.
func (h *Handoff) ensure(ctx context.Context, repository string, number int, title, body string, labels []string, required string) (int, *tracker.Failure) {
	if number == 0 {
		return h.GitHub.Create(ctx, repository, title, body, labels)
	}
	current, f := h.GitHub.View(ctx, repository, number)
	if f != nil {
		return 0, f
	}
	if !current.HasLabel(required) {
		return 0, tracker.NotOurs(fmt.Sprintf("Issue #%d on GitHub is no longer marked as part of this product, so Product Studio leaves it alone.", number))
	}
	if current.Title == title && strings.ReplaceAll(current.Body, "\r\n", "\n") == body {
		return number, nil
	}
	return number, h.GitHub.Rewrite(ctx, repository, number, title, body)
}

// earlierOpen is the first open issue GitHub made before number that holds the same ID, read again now; nil when
// there is none. same is given the item as a product item (project, epic) or as a slice item.
func (h *Handoff) earlierOpen(ctx context.Context, repository, label string, same func(ProductItem, SliceItem) bool, number int) (*ProductItem, *tracker.Failure) {
	listed, f := h.listedNow(ctx, repository, label)
	if f != nil {
		return nil, f
	}
	var best *ProductItem
	consider := func(p ProductItem, s SliceItem, n int, state string) {
		if state == "open" && n < number && same(p, s) && (best == nil || n < best.Number) {
			if p.Number == 0 {
				p = ProductItem{Number: s.Number, ID: s.Marker.SliceID, Kind: "slice", Title: s.Title, Body: s.Body, State: s.State, Labels: s.Labels}
			}
			best = &p
		}
	}
	for _, p := range append(append([]ProductItem{}, listed.Projects...), listed.Epics...) {
		consider(p, SliceItem{}, p.Number, p.State)
	}
	for _, s := range listed.Slices {
		consider(ProductItem{}, s, s.Number, s.State)
	}
	return best, nil
}

// standDown closes an issue this workspace made at the same moment as holder, with a comment from a fixed template,
// and takes MACH's labels off it, so neither Product Studio nor the Factory reads it again. Looks before each write.
func (h *Handoff) standDown(ctx context.Context, repository string, number int, kind, id string, holder int) *tracker.Failure {
	marker := fmt.Sprintf("<!-- mach:closed %s=%s kept=#%d -->", kind, id, holder)
	found, f := h.GitHub.Comments(ctx, repository, number)
	if f != nil {
		return f
	}
	said := false
	for _, c := range found {
		if strings.Contains(c.Body, marker) {
			said = true
		}
	}
	if !said {
		what := id
		if kind == "project" {
			what = "this repository's project"
		}
		text := fmt.Sprintf("%s\nMACH Product Studio closed this issue. It was made at the same moment as #%d, which already holds %s. "+
			"#%d is kept; MACH does not read this issue again.\n", marker, holder, what, holder)
		if f := h.GitHub.Comment(ctx, repository, number, text); f != nil {
			return f
		}
	}
	current, f := h.GitHub.View(ctx, repository, number)
	if f != nil {
		return f
	}
	var names []string
	for _, name := range []string{"mach:" + kind, tracker.Ready} {
		if current.HasLabel(name) {
			names = append(names, name)
		}
	}
	if len(names) > 0 || current.State != "closed" {
		return tracker.StandDown(ctx, h.GitHub, repository, number, names)
	}
	return nil
}
