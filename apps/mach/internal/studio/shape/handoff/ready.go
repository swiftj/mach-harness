package handoff

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"mach/internal/issues/rules"
	"mach/internal/refusal"
	"mach/internal/store"
	"mach/internal/studio/product"
	"mach/internal/studio/shape/replaced"
	"mach/internal/studio/shape/tracker"
)

// Ready is a slice being marked ready: its approved text and what it carries.
type Ready struct {
	SliceID      string
	Title        string
	Epic         Epic
	Project      Project
	Dependencies []string
	Why, Spec    string
	Jira         string // the slice's Jira key, else its epic's; "" for none
	Mocks        []rules.Mock
	MockFiles    map[string][]byte // the pictures, by file name, for the ready folder
	Small        *rules.Small
	Adopted      []string // 0.53.0: the dependencies that shipped before Product Studio, left out of what it waits for
}

// Plan is a mark-ready run decided before the first write: every read made, the revision chosen, the ledger
// recording it.
type Plan struct {
	h        *Handoff
	ledger   *Ledger
	channel  Channel
	ready    Ready
	snapshot *Snapshot
	epicIn   int // the epic's issue found, 0 for none yet
	project  int // the project's issue found, 0 for none yet
}

// Saved is what a slice marked ready on GitHub is.
type Saved struct {
	Issue        int    `json:"issue"`
	URL          string `json:"url"`
	Revision     int    `json:"revision"`
	Follows      *int   `json:"follows"`
	EpicIssue    int    `json:"epic_issue"`
	ProjectIssue int    `json:"project_issue"`
}

func mocksSHA(mocks []rules.Mock) string {
	if len(mocks) == 0 {
		return ""
	}
	return rules.MocksSHA256(mocks)
}

func sameSmall(a, b *rules.Small) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a.Equal(b)
}

// ownIssue is this slice's own open issue, if it has one, and the numbers of issues holding its ID that are not its
// own.
func ownIssue(l *Ledger, sliceID string, s *Snapshot, specSHA, whySHA string) (*SliceItem, []int) {
	e := l.Entry(sliceID)
	var candidates []SliceItem
	for _, item := range s.Slices {
		if item.Marker.SliceID == sliceID {
			candidates = append(candidates, item)
		}
	}
	var own *SliceItem
	for i := range candidates {
		if e.Number != nil && candidates[i].Number == *e.Number && !slices.Contains(e.Shipped, candidates[i].Number) {
			own = &candidates[i]
			break
		}
	}
	if own == nil && e.Number == nil && e.Run != nil && e.Run.Steps["slice"] == "trying" {
		// Made by the interrupted run: the same revision and the same text.
		for i := range candidates {
			m := candidates[i].Marker
			if candidates[i].State == "open" && m.Revision == e.Run.Revision && m.SpecSHA256 == specSHA && m.WhySHA256 == whySHA {
				own = &candidates[i]
				break
			}
		}
	}
	var others []int
	for i := range candidates {
		n := candidates[i].Number
		withdrawn := candidates[i].Marker.Stage == rules.StageProposed && candidates[i].State == "closed" // holds no number (0.53.0)
		if (own == nil || n != own.Number) && !slices.Contains(e.Shipped, n) && (e.Number == nil || n != *e.Number) && !withdrawn {
			others = append(others, n)
		}
	}
	return own, others
}

// Prepare makes every read and every decision before the first write, and returns the plan of the run, or refuses.
// A changed Jira key, set of design mocks or small-change record is a change like a changed spec: a new revision.
func (h *Handoff) Prepare(ctx context.Context, l *Ledger, channel Channel, in Ready) (*Plan, error) {
	l.ForRepository(channel.Repository)
	s, err := h.snapshot(ctx, channel.Repository)
	if err != nil {
		return nil, err
	}
	remember(l, s)
	l.Seen.Login = channel.Login
	if err := h.Save(l); err != nil {
		return nil, err
	}
	specSHA, whySHA, mSHA := rules.SHA256Hex(in.Spec), rules.SHA256Hex(in.Why), mocksSHA(in.Mocks)
	jira := nilIfEmpty(in.Jira)
	e := l.Entry(in.SliceID)
	own, others := ownIssue(l, in.SliceID, s, specSHA, whySHA)
	if len(others) > 0 && own == nil {
		// Never blocked: marking ready gives the draft the next free number and carries on.
		return nil, &NumberTaken{Refusal: refusal.Newf("renumber-slice", "%s is already used on GitHub by another slice (#%d).", in.SliceID, others[0]).
			Then("Mark it ready again: MACH gives it the next free number."), Kind: "slice", ID: in.SliceID, Holder: others[0]}
	}
	run := e.Run
	var follows *int
	var revision int
	if own != nil {
		m := own.Marker
		// 0.53.0: a slice shared before it is ready keeps its issue; marking it ready makes that issue the ready slice.
		proposal := m.Stage == rules.StageProposed
		sameText := m.SpecSHA256 == specSHA && m.WhySHA256 == whySHA && deref(m.Jira) == in.Jira && m.MocksSHA256 == mSHA && sameSmall(m.Small, in.Small)
		same := sameText && !proposal
		newer := m.Revision > e.BaseRevision
		if proposal {
			// Someone else's refinement is one changed on GitHub since this workspace last wrote or took it.
			newer = e.Base == nil || GitHubSig(m, own.BodySHA256) != e.Base.GitHub
			if who := othersAssigned(own.Assignees, channel.Login); who != "" {
				h.Warnings = append(h.Warnings, fmt.Sprintf("%s is assigned to %s on GitHub. You asked to mark it ready, so it is marked ready as yours.", in.SliceID, who))
			}
		}
		if newer && !sameText && (run == nil || m.Revision != run.Revision || proposal) {
			// Never blocked: the product manager asked to mark their text ready, so theirs replaces the newer version.
			// That version is kept whole first, and GitHub keeps it in the issue's edit history too.
			if err := h.keepNewerSlice(ctx, l, channel.Repository, in.SliceID, own); err != nil {
				return nil, err
			}
		}
		if own.HasLabel("mach:shipped") || own.State == "closed" {
			if same {
				return nil, refusal.Newf("reopen-slice", "%s has already shipped as #%d, exactly as it is.", in.SliceID, own.Number).
					Then("To change it, reopen it first.")
			}
			if !slices.Contains(e.Shipped, own.Number) {
				e.Shipped = append(e.Shipped, own.Number)
				sort.Ints(e.Shipped)
			}
			follows, own = ptr(own.Number), nil
		}
		switch {
		case own != nil && proposal:
			revision = max(e.BaseRevision+1, m.Revision)
		case own != nil && same:
			revision = m.Revision
		default:
			revision = max(e.BaseRevision, m.Revision) + 1
		}
		if own != nil && !same && own.HasLabel("mach:building") {
			// Never blocked, and said first: a Factory is building an earlier version. The new version goes on the same
			// issue, which is how the builders are told.
			var at *string
			if found, f := h.GitHub.Comments(ctx, channel.Repository, own.Number); f == nil {
				at = h.times(own.Marker, found).Building.Ptr()
			}
			h.Building = &Building{Revision: m.Revision, At: at, ReplacedByRevision: revision}
			h.Warnings = append([]string{fmt.Sprintf("The builders started on version %d%s. Marking this ready tells them it changed; they pick "+
				"up version %d once their work on version %d leaves the line.", m.Revision, when(at), revision, m.Revision)}, h.Warnings...)
		}
		if h.pending != "" {
			h.Warnings = append(h.Warnings, strings.ReplaceAll(h.pending, "{revision}", fmt.Sprint(revision))+".")
			h.Replaced[len(h.Replaced)-1].ReplacedByRevision = revision
			h.pending = ""
		}
	} else {
		if len(e.Shipped) > 0 {
			follows = ptr(slices.Max(e.Shipped))
		}
		revision = e.BaseRevision + 1
		if run != nil && run.SpecSHA256 == specSHA && run.WhySHA256 == whySHA && deref(run.Jira) == in.Jira && run.MocksSHA256 == mSHA &&
			sameSmall(run.Small, in.Small) && run.Revision != 0 {
			revision = run.Revision
		}
	}
	var depends []int
	for _, dep := range in.Dependencies {
		if slices.Contains(in.Adopted, dep) || shippedBeforeStudio(s, dep) {
			continue // 0.53.0: shipped before Product Studio; there is nothing for the builders to wait for
		}
		n := publishedNumber(l, s, dep)
		if n == 0 {
			return nil, refusal.Newf("mark-ready", "%s depends on %s, which is not ready yet.", in.SliceID, dep).Then("Mark " + dep + " ready first.")
		}
		depends = append(depends, n)
	}
	epicIssue, err := h.FindEpic(l, s, in.Epic)
	if err != nil {
		return nil, err
	}
	projectIssue, err := h.FindProject(l, s, in.Project)
	if err != nil {
		return nil, err
	}
	probe := epicIssue
	if probe == 0 {
		probe = 999999999
	}
	body, err := rules.SliceIssueBody(rules.SliceBodyFields{SliceID: in.SliceID, Revision: revision, Epic: probe, Depends: depends, Why: in.Why,
		Spec: in.Spec, Follows: deref(follows), Jira: in.Jira, Mocks: in.Mocks, Small: in.Small})
	if err != nil {
		return nil, refusal.Newf("not-in-form", "%s cannot be written to its issue: %s.", in.SliceID, err).Then("Check its spec and why.")
	}
	if rules.Runes(body) > rules.IssueBodyLimit {
		return nil, refusal.New("too-large", TooLarge(in.SliceID, rules.Runes(body), rules.IssueBodyLimit)).Then("Split it into smaller slices.")
	}
	sameRun := run != nil && run.Revision == revision && run.SpecSHA256 == specSHA && run.WhySHA256 == whySHA && deref(run.Jira) == in.Jira &&
		run.MocksSHA256 == mSHA && sameSmall(run.Small, in.Small)
	steps := map[string]string{}
	started := h.utcNow()
	if sameRun {
		maps.Copy(steps, run.Steps)
		started = run.StartedAt
	}
	e.Run = &Run{Revision: revision, SpecSHA256: specSHA, WhySHA256: whySHA, Jira: jira, Login: channel.Login, Depends: nonNilInts(depends),
		Follows: follows, Title: in.Title, EpicID: in.Epic.EpicID, Steps: steps, StartedAt: started, Small: in.Small}
	if len(in.Mocks) > 0 {
		e.Run.Mocks, e.Run.MocksSHA256 = in.Mocks, mSHA
	}
	if own != nil {
		e.Number = ptr(own.Number)
	} else { // no issue of its own: one is made, and every step after the epic is done again
		e.Number, e.ID = nil, nil
		for _, name := range []string{"slice", "approval", "link", "ready"} {
			if steps[name] == "done" {
				delete(steps, name)
			}
		}
	}
	return &Plan{h: h, ledger: l, channel: channel, ready: in, snapshot: s, epicIn: epicIssue, project: projectIssue}, nil
}

func nonNilInts(s []int) []int {
	if s == nil {
		return []int{}
	}
	return s
}

func publishedNumber(l *Ledger, s *Snapshot, sliceID string) int {
	if e := l.Slices[sliceID]; e != nil && e.Saved != nil && *e.Saved == "github" && e.Number != nil {
		return *e.Number
	}
	n := 0
	for _, item := range s.Slices {
		if item.Marker.SliceID == sliceID && item.Number > n && item.Marker.Stage != rules.StageProposed { // a proposal is not ready
			n = item.Number
		}
	}
	return n
}

// keepNewerSlice keeps whole the newer version of this slice someone else saved on its issue, which this product
// manager's text replaces, and prepares the warning that says who saved it, when, and where it is kept.
func (h *Handoff) keepNewerSlice(ctx context.Context, l *Ledger, repository, sliceID string, own *SliceItem) error {
	m := own.Marker
	found, f := h.GitHub.Comments(ctx, repository, own.Number)
	row := h.describe(*own, found, f)
	by, at := row.ApprovedBy, row.Times.MarkedReady
	files := map[string]string{}
	if current, f := h.GitHub.View(ctx, repository, own.Number); f == nil && current.Body != "" {
		files["issue.md"] = current.Body
	}
	if m.Intact && m.Spec != nil {
		files["spec.md"], files["why.md"] = *m.Spec, deref(m.Why)
	}
	if len(files) == 0 {
		files["issue.md"] = ""
	}
	where, err := h.KeepReplaced(fmt.Sprintf("%s-issue-%d-version-%d", sliceID, own.Number, m.Revision), files,
		replaced.Meta{What: "slice", SliceID: sliceID, Issue: own.Number, Revision: m.Revision, By: product.Keep(by), At: product.Keep(at)})
	if err != nil {
		return err
	}
	who := "Someone else"
	if by != nil {
		who = "@" + *by
	}
	h.Replaced = append(h.Replaced, ReplacedRow{What: sliceID, Issue: own.Number, Revision: m.Revision, By: product.Keep(by), At: product.Keep(at), Kept: where})
	h.pending = fmt.Sprintf("%s saved version %d of %s on GitHub%s. Yours is now version {revision} and replaces it. Theirs is kept in the "+
		"edit history of #%d on GitHub and at %s", who, m.Revision, sliceID, when(at), own.Number, where)
	if m.Stage == rules.StageProposed {
		h.pending = fmt.Sprintf("Someone else changed the shared draft of %s on GitHub since you last saw it. Yours is now version {revision} and "+
			"replaces it. Theirs is kept in the edit history of #%d on GitHub and at %s", sliceID, own.Number, where)
	}
	return nil
}

// Run takes the steps on GitHub, each recorded before it is tried. It stops at the first failure with everything
// done so far kept; running it again finishes it. A slice whose ID another product manager's issue took at the same
// moment is closed here, never ready: a *NumberTaken with Lost.
func (p *Plan) Run(ctx context.Context) (*Saved, error) {
	h, l, in, s := p.h, p.ledger, p.ready, p.snapshot
	repository := p.channel.Repository
	e := l.Entry(in.SliceID)
	run := e.Run
	steps := run.Steps
	step := func(name string) bool {
		if steps[name] == "done" {
			return false
		}
		steps[name] = "trying"
		_ = h.Save(l)
		return true
	}
	finished := func(name string) {
		steps[name] = "done"
		_ = h.Save(l)
	}
	stop := func(f *tracker.Failure) error {
		_ = h.Save(l)
		return refusal.Newf("finish-ready", "%s is approved, but saving it to GitHub stopped part way. %s", in.SliceID, tracker.Explain(f)).
			Then("Mark it ready again to finish; nothing will be made twice.")
	}

	if step("labels") {
		have, f := h.GitHub.Labels(ctx, repository)
		if f != nil {
			return nil, stop(f)
		}
		for _, name := range StudioLabels {
			if !slices.Contains(have, name) {
				spec := rules.ProductLabels[name]
				if f := h.GitHub.CreateLabel(ctx, repository, name, spec.Color, spec.Description); f != nil {
					return nil, stop(f)
				}
			}
		}
		finished("labels")
	}

	if step("project") {
		f, err := h.putProject(ctx, l, repository, p.project, in.Project, s)
		if err != nil {
			return nil, err
		}
		if f != nil {
			return nil, stop(f)
		}
		finished("project")
	}

	epic := in.Epic
	epicNumber := p.epicIn
	if epicNumber == 0 && l.Epics[epic.EpicID] != nil {
		epicNumber = l.Epics[epic.EpicID].Number
	}
	if step("epic") {
		number := 0
		if e.Number != nil {
			number = *e.Number
		}
		n, f, err := h.putEpic(ctx, l, repository, epic, epicNumber, s, in.SliceID, number)
		var taken *NumberTaken
		if errors.As(err, &taken) && taken.Lost {
			e.Run = nil
			_ = h.Save(l)
		}
		if err != nil {
			return nil, err
		}
		if f != nil {
			return nil, stop(f)
		}
		epicNumber = n
		finished("epic")
	}
	if l.Epics[epic.EpicID] == nil {
		l.Epics[epic.EpicID] = &EpicLink{Number: epicNumber}
	}
	epicNumber = l.Epics[epic.EpicID].Number
	epic = h.epicToWrite(l, epic) // the criteria the task list is written with

	if step("slice") {
		body, err := rules.SliceIssueBody(rules.SliceBodyFields{SliceID: in.SliceID, Revision: run.Revision, Epic: epicNumber, Depends: run.Depends,
			Why: in.Why, Spec: in.Spec, Follows: deref(run.Follows), Jira: deref(run.Jira), Mocks: run.Mocks, Small: run.Small})
		if err != nil {
			return nil, refusal.Newf("not-in-form", "%s cannot be written to its issue: %s.", in.SliceID, err).Then("Check its spec and why.")
		}
		number := 0
		if e.Number != nil {
			number = *e.Number
		}
		n, f := h.ensure(ctx, repository, number, rules.IssueTitle(run.Title), body, []string{"mach:slice"}, "mach:slice")
		if f != nil {
			return nil, stop(f)
		}
		e.Number = ptr(n)
		finished("slice")
	}

	if step("unique") {
		// M20: look again, before the approval and mach:ready. Another product manager may have made an issue holding
		// this slice ID at the same moment; the one GitHub made first keeps the number, and this one is closed.
		earlier, f := h.earlierOpen(ctx, repository, "mach:slice", func(_ ProductItem, item SliceItem) bool {
			return item.Marker != nil && item.Marker.SliceID == in.SliceID && !slices.Contains(e.Shipped, item.Number) && !item.HasLabel("mach:shipped")
		}, *e.Number)
		if f != nil {
			return nil, stop(f)
		}
		if earlier != nil {
			return nil, h.loseSlice(ctx, l, repository, in.SliceID, earlier.Number)
		}
		finished("unique")
	}
	number := *e.Number

	if step("approval") {
		found, f := h.GitHub.Comments(ctx, repository, number)
		if f != nil {
			return nil, stop(f)
		}
		var mine []string
		for _, c := range found {
			if c.Login == run.Login {
				mine = append(mine, c.Body)
			}
		}
		wanted := rules.Approval{SliceID: in.SliceID, Revision: run.Revision, By: run.Login, SpecSHA256: run.SpecSHA256, WhySHA256: run.WhySHA256,
			Jira: deref(run.Jira), MocksSHA256: run.MocksSHA256, Small: run.Small}
		if !slices.ContainsFunc(rules.Approvals(mine...), func(a rules.Approval) bool { return sameApproval(a, wanted) }) {
			text, err := rules.ApprovalComment(rules.ApprovalFields{SliceID: in.SliceID, Revision: run.Revision, Login: run.Login,
				SpecSHA256: run.SpecSHA256, WhySHA256: run.WhySHA256, Jira: deref(run.Jira), MocksSHA256: run.MocksSHA256, Small: run.Small})
			if err != nil {
				return nil, refusal.Newf("not-in-form", "%s's approval cannot be written: %s.", in.SliceID, err).Then("Mark it ready again.")
			}
			if f := h.GitHub.Comment(ctx, repository, number, text); f != nil {
				return nil, stop(f)
			}
		}
		finished("approval")
	}

	if step("link") {
		if f := h.link(ctx, l, repository, epic, epicNumber, in.SliceID, number, s); f != nil {
			return nil, stop(f)
		}
		finished("link")
	}

	if step("ready") {
		current, f := h.GitHub.View(ctx, repository, number)
		if f != nil {
			return nil, stop(f)
		}
		if current.HasLabel(rules.ProposedLabel) {
			// 0.53.0: no longer a proposal. Taken off first, so the issue never carries both.
			if f := h.GitHub.RemoveLabels(ctx, repository, number, []string{rules.ProposedLabel}); f != nil {
				return nil, stop(f)
			}
		}
		if !current.HasLabel(tracker.Ready) {
			if f := h.GitHub.AddLabels(ctx, repository, number, []string{tracker.Ready}); f != nil {
				return nil, stop(f)
			}
		}
		finished("ready")
	}

	readyAt := h.utcNow()
	RecordVersion(e, AgreedBase(run.Revision, ptr(run.SpecSHA256), ptr(run.WhySHA256), nilIfEmpty(run.MocksSHA256), ""), func(e *Entry) {
		e.Saved, e.Revision, e.BaseRevision = ptr("github"), ptr(run.Revision), run.Revision
		e.SpecSHA256, e.WhySHA256, e.Jira, e.ApprovedBy, e.ReadyAt = ptr(run.SpecSHA256), ptr(run.WhySHA256), product.Keep(run.Jira), ptr(run.Login), &readyAt
	})
	e.Run, e.NotApproved, e.Shared = nil, nil, nil // approved now, for exactly this text; no longer a proposal
	if run.MocksSHA256 != "" || e.MocksSHA256 != nil {
		e.MocksSHA256 = nilIfEmpty(run.MocksSHA256) // M14 C: kept only once a slice has had mocks
	}
	if run.Small != nil || e.Small != nil {
		e.Small = run.Small // M18: kept only once a slice has been a small change
	}
	// What was just written is what the issue now says, without waiting for the next refresh.
	if l.Seen.Slices == nil {
		l.Seen.Slices = map[string][]SeenSlice{}
	}
	rows := l.Seen.Slices[in.SliceID]
	at := slices.IndexFunc(rows, func(r SeenSlice) bool { return r.Issue == number })
	if at < 0 {
		rows = append(rows, SeenSlice{Issue: number, State: "open", Title: rules.ListTitle(run.Title), EpicIssue: epicNumber})
		at = len(rows) - 1
	}
	row := &rows[at]
	label := "mach:ready"
	if row.StateLabel != nil && *row.StateLabel == "mach:building" {
		label = "mach:building"
	}
	row.StateLabel, row.Revision, row.MatchesApproval, row.ApprovedBy, row.Question = &label, run.Revision, ptr(true), ptr(run.Login), nil
	row.Times.MarkedReady, row.Times.Question = &readyAt, nil
	l.Seen.Slices[in.SliceID] = rows
	if err := h.Save(l); err != nil {
		return nil, err
	}
	return &Saved{Issue: number, URL: IssueURL(repository, number), Revision: run.Revision, Follows: run.Follows, EpicIssue: epicNumber,
		ProjectIssue: l.Project.Number}, nil
}

// putProject makes the project's issue, or brings it into step without writing over anyone: marking a slice ready
// and sharing (0.53.0) both take this one step. found is the issue the snapshot found, 0 for none.
func (h *Handoff) putProject(ctx context.Context, l *Ledger, repository string, found int, project Project, s *Snapshot) (*tracker.Failure, error) {
	number := found
	if number == 0 && l.Project != nil {
		number = l.Project.Number
	}
	if number == 0 {
		return h.writeProject(ctx, l, repository, 0, project, h.kept(l, ""), false)
	}
	return h.syncProject(ctx, l, repository, number, project, s)
}

// putEpic makes the epic's issue, or brings its text into step without writing over anyone, decides once how epics
// list their slices on this repository, and (where that is a task list) lists sliceID's issue number among them. It
// is the one way an epic reaches GitHub: marking a slice ready and sharing (0.53.0) both take it. epicNumber is the
// issue found for it, 0 for none. An epic issue made at the same moment as someone else's for a different epic with
// the same ID is closed, and the answer is a *NumberTaken with Lost.
func (h *Handoff) putEpic(ctx context.Context, l *Ledger, repository string, epic Epic, epicNumber int, s *Snapshot, sliceID string, sliceNumber int) (int, *tracker.Failure, error) {
	if epicNumber == 0 && l.Epics[epic.EpicID] != nil {
		epicNumber = l.Epics[epic.EpicID].Number
	}
	title := rules.IssueTitle(epic.Title)
	item := productItem(s.Epics, epicNumber)
	epicBody := func(text Epic) string {
		b, _ := rules.EpicIssueBodyWith(epic.EpicID, text.AcceptanceCriteria, text.For, text.Demo, nil, false)
		return b
	}
	if epicNumber == 0 {
		n, f := h.ensure(ctx, repository, 0, title, epicBody(epic), []string{"mach:epic"}, "mach:epic")
		if f != nil {
			return 0, f, nil
		}
		epicNumber = n
		l.Epics[epic.EpicID] = &EpicLink{Number: n, TextSHA256: ptr(EpicSHA(title, epic.AcceptanceCriteria, epic.For, epic.Demo))}
		_ = h.Save(l)
		// M20: look again. Another product manager may have made this epic's issue at the same moment.
		earlier, f := h.earlierOpen(ctx, repository, "mach:epic", func(p ProductItem, _ SliceItem) bool { return p.Kind == "epic" && p.ID == epic.EpicID }, n)
		if f != nil {
			return 0, f, nil
		}
		if earlier != nil {
			if f := h.standDown(ctx, repository, n, "epic", epic.EpicID, earlier.Number); f != nil {
				return 0, f, nil
			}
			if earlier.Title != title {
				delete(l.Epics, epic.EpicID)
				if l.Seen.EpicLost == nil {
					l.Seen.EpicLost = map[string]*Lost{}
				}
				l.Seen.EpicLost[epic.EpicID] = &Lost{Issue: n, Holder: earlier.Number, At: h.utcNow()}
				_ = h.Save(l)
				return 0, nil, &NumberTaken{Refusal: refusal.New("renumber-epic", epicLostWords(epic.EpicID, n, earlier.Number)).
					Then("Mark the slice ready again: MACH gives the epic the next free number."),
					Kind: "epic", ID: epic.EpicID, Holder: earlier.Number, Closed: n, Lost: true}
			}
			epicNumber, item = earlier.Number, earlier // the same epic, made twice at once: the one GitHub made first is kept
			l.Epics[epic.EpicID] = &EpicLink{Number: epicNumber}
			_ = h.Save(l)
		}
	}
	chosen, write := epic, true
	if item != nil {
		var err error
		if chosen, write, err = h.syncEpic(l, epic, epicNumber, item); err != nil {
			return 0, nil, err
		}
	}
	if write {
		if _, f := h.ensure(ctx, repository, epicNumber, title, epicBody(chosen), []string{"mach:epic"}, "mach:epic"); f != nil {
			return 0, f, nil
		}
		if l.Epics[epic.EpicID] == nil {
			l.Epics[epic.EpicID] = &EpicLink{Number: epicNumber}
		}
		l.Epics[epic.EpicID].TextSHA256 = ptr(EpicSHA(title, chosen.AcceptanceCriteria, chosen.For, chosen.Demo))
		delete(l.Seen.TextChanged, epic.EpicID)
	}
	if l.Form == nil {
		_, f := h.GitHub.SubIssues(ctx, repository, epicNumber)
		if f != nil && !tracker.SubIssuesUnavailable(f) {
			return 0, f, nil
		}
		form := "sub_issues"
		if f != nil {
			form = "task_list"
		}
		l.Form, l.FormDecidedAt = &form, h.utcNow()
	}
	if *l.Form == "task_list" {
		if _, f := h.ensure(ctx, repository, epicNumber, title, h.epicBody(l, chosen, epicNumber, s, sliceID, sliceNumber), []string{"mach:epic"}, "mach:epic"); f != nil {
			return 0, f, nil
		}
	}
	if l.Epics[epic.EpicID] == nil {
		l.Epics[epic.EpicID] = &EpicLink{Number: epicNumber}
	}
	return epicNumber, nil, nil
}

func sameApproval(a, b rules.Approval) bool {
	return a.SliceID == b.SliceID && a.Revision == b.Revision && a.By == b.By && a.SpecSHA256 == b.SpecSHA256 && a.WhySHA256 == b.WhySHA256 &&
		a.Jira == b.Jira && a.MocksSHA256 == b.MocksSHA256 && sameSmall(a.Small, b.Small)
}

// loseSlice closes this workspace's issue for sliceID, made after another open one holding the same ID (it never
// became ready), forgets it, and refuses in plain words: marking ready gives the draft the next free number.
func (h *Handoff) loseSlice(ctx context.Context, l *Ledger, repository, sliceID string, holder int) error {
	e := l.Entry(sliceID)
	number := *e.Number
	var by *string
	if found, f := h.GitHub.Comments(ctx, repository, holder); f == nil {
		for _, a := range rules.Approvals(bodies(found)...) {
			if a.SliceID == sliceID {
				by = ptr(a.By)
			}
		}
	}
	e.Lost = &Lost{Issue: number, Holder: holder, By: by, At: h.utcNow()}
	_ = h.Save(l)
	if f := h.standDown(ctx, repository, number, "slice", sliceID, holder); f != nil {
		return refusal.Newf("finish-ready", "%s is already held on GitHub by #%d, made at the same moment as yours (#%d). Yours was not marked ready, "+
			"but closing it stopped part way. %s", sliceID, holder, number, tracker.Explain(f)).
			Then("Mark it ready again: MACH finishes closing it and gives yours the next free number.")
	}
	e.Number, e.ID, e.Run, e.Saved = nil, nil, nil, nil
	e.Lost.Closed = true
	_ = h.Save(l)
	return &NumberTaken{Refusal: refusal.New("renumber-slice", sliceLostWords(sliceID, number, holder, by)).
		Then("Mark it ready again: MACH gives it the next free number."), Kind: "slice", ID: sliceID, Holder: holder, Closed: number, By: by, Lost: true}
}

// link puts the slice under its epic, in the product manager's order.
func (h *Handoff) link(ctx context.Context, l *Ledger, repository string, epic Epic, epicNumber int, sliceID string, number int, s *Snapshot) *tracker.Failure {
	e := l.Entry(sliceID)
	if l.Form != nil && *l.Form == "task_list" {
		label, err := rules.EpicTaskLabel(epicNumber)
		if err != nil {
			return tracker.NotOurs(err.Error())
		}
		have, f := h.GitHub.Labels(ctx, repository)
		if f != nil {
			return f
		}
		if !slices.Contains(have, label) {
			if f := h.GitHub.CreateLabel(ctx, repository, label, rules.ProductLabels["mach:epic"].Color, fmt.Sprintf("MACH: a slice of epic #%d", epicNumber)); f != nil {
				return f
			}
		}
		current, f := h.GitHub.View(ctx, repository, number)
		if f != nil {
			return f
		}
		if !current.HasLabel(label) {
			if f := h.GitHub.AddLabels(ctx, repository, number, []string{label}); f != nil {
				return f
			}
		}
		_, f = h.ensure(ctx, repository, epicNumber, rules.IssueTitle(epic.Title), h.epicBody(l, epic, epicNumber, s, sliceID, number), []string{"mach:epic"}, "mach:epic")
		return f
	}
	if e.ID == nil {
		id, f := h.GitHub.DatabaseID(ctx, repository, number)
		if f != nil {
			return f
		}
		e.ID = &id
		_ = h.Save(l)
	}
	children, f := h.GitHub.SubIssues(ctx, repository, epicNumber)
	if f != nil {
		return f
	}
	ids := make([]int64, 0, len(children))
	for _, c := range children {
		ids = append(ids, c.ID)
	}
	if !slices.Contains(ids, *e.ID) {
		if f := h.GitHub.AddSubIssue(ctx, repository, epicNumber, *e.ID); f != nil {
			return f
		}
		ids = append(ids, *e.ID)
	}
	return h.order(ctx, l, repository, epic.EpicID, epicNumber, sliceID, *e.ID, ids)
}

// order places the slice in the product manager's order (slice move), else by slice ID: just after the nearest
// earlier slice this workspace knows, or just before the first later one; others keep their place.
func (h *Handoff) order(ctx context.Context, l *Ledger, repository, epicID string, epicNumber int, sliceID string, child int64, children []int64) *tracker.Failure {
	rank := l.Rank(epicID)
	known := map[int64]string{}
	for id, e := range l.Slices {
		if e.ID != nil && id != sliceID {
			known[*e.ID] = id
		}
	}
	at := slices.Index(children, child)
	var previous, following int64
	for _, c := range children {
		other, ok := known[c]
		if !ok {
			continue
		}
		if rank.less(other, sliceID) && (previous == 0 || rank.less(known[previous], other)) {
			previous = c
		}
		if rank.less(sliceID, other) && (following == 0 || rank.less(other, known[following])) {
			following = c
		}
	}
	if previous != 0 {
		if slices.Index(children, previous) != at-1 {
			return h.GitHub.PlaceSubIssue(ctx, repository, epicNumber, child, previous, 0)
		}
	} else if following != 0 && slices.Index(children, following) < at {
		return h.GitHub.PlaceSubIssue(ctx, repository, epicNumber, child, 0, following)
	}
	return nil
}

// epicBody is the epic's body where sub-issues are not available: its slices as a task list, in the product
// manager's order. A slice's earlier, shipped issue is listed only while no newer issue holds its place.
func (h *Handoff) epicBody(l *Ledger, epic Epic, epicNumber int, s *Snapshot, sliceID string, number int) string {
	tasks := map[string]rules.EpicTask{}
	items := append([]SliceItem{}, s.Slices...)
	sort.Slice(items, func(a, b int) bool { return items[a].Number < items[b].Number })
	for _, item := range items {
		if item.Marker.Epic == epicNumber && item.Marker.SliceID != sliceID {
			tasks[item.Marker.SliceID] = rules.EpicTask{Number: item.Number, SliceID: item.Marker.SliceID, Shipped: item.State == "closed" || item.HasLabel("mach:shipped")}
		}
	}
	if number != 0 {
		tasks[sliceID] = rules.EpicTask{Number: number, SliceID: sliceID}
	}
	rank := l.Rank(epic.EpicID)
	ids := sortedKeys(tasks)
	sort.SliceStable(ids, func(a, b int) bool { return rank.less(ids[a], ids[b]) })
	list := make([]rules.EpicTask, 0, len(ids))
	for _, id := range ids {
		list = append(list, tasks[id])
	}
	body, _ := rules.EpicIssueBodyWith(epic.EpicID, epic.AcceptanceCriteria, epic.For, epic.Demo, list, true)
	return body
}

// ---- the folder, without GitHub ----

// ReadyFolder is product/ready/SLICE-NNN/ in the draft workspace: what the Factory's intake reads when Product Studio
// did not use GitHub.
func (h *Handoff) ReadyFolder(sliceID string) string {
	return filepath.Join(h.Draft, "product", "ready", sliceID)
}

// FolderSlice is the ready folder's slice.json.
type FolderSlice struct {
	SchemaVersion int          `json:"schema_version"`
	SliceID       string       `json:"slice_id"`
	Title         string       `json:"title"`
	Revision      int          `json:"revision"`
	Epic          FolderEpic   `json:"epic"`
	Dependencies  []string     `json:"dependencies"`
	SpecSHA256    string       `json:"spec_sha256"`
	WhySHA256     string       `json:"why_sha256"`
	Jira          string       `json:"jira,omitempty"`  // M13: only when set
	Mocks         []rules.Mock `json:"mocks,omitempty"` // M14 C: only with mocks; their files are in mocks/
	Small         *rules.Small `json:"small,omitempty"` // M18: only for a small change
	Rest          store.Rest   `json:"-"`
}

// FolderEpic is the epic a ready folder's slice belongs to.
type FolderEpic struct {
	EpicID string     `json:"epic_id"`
	Title  string     `json:"title"`
	Rest   store.Rest `json:"-"`
}

// WriteFolder writes the slice to its ready folder: spec.md, why.md, slice.json and the design mocks, in a new folder
// renamed over the old one. The same text again keeps its revision; anything changed is the next.
func (h *Handoff) WriteFolder(l *Ledger, in Ready) (folder string, revision int, err error) {
	e := l.Entry(in.SliceID)
	specSHA, whySHA, mSHA := rules.SHA256Hex(in.Spec), rules.SHA256Hex(in.Why), mocksSHA(in.Mocks)
	if in.Small != nil {
		if _, err := rules.SmallSuffix(in.Small); err != nil { // refuses a record not in its form, before anything is written
			return "", 0, refusal.Newf("not-in-form", "%s's small-change record is not in its form: %s.", in.SliceID, err).Then("Check the slice.")
		}
	}
	same := deref(e.SpecSHA256) == specSHA && deref(e.WhySHA256) == whySHA && e.Jira.Value() == in.Jira && deref(e.MocksSHA256) == mSHA &&
		sameSmall(e.Small, in.Small) && e.Saved != nil && *e.Saved == "folder" && e.Revision != nil
	revision = e.BaseRevision + 1
	if same {
		revision = *e.Revision
	}
	record := FolderSlice{SchemaVersion: 1, SliceID: in.SliceID, Title: in.Title, Revision: revision, Epic: FolderEpic{EpicID: in.Epic.EpicID, Title: in.Epic.Title},
		Dependencies: append([]string{}, in.Dependencies...), SpecSHA256: specSHA, WhySHA256: whySHA, Jira: in.Jira, Mocks: in.Mocks, Small: in.Small}
	data, err := store.Marshal(&record)
	if err != nil {
		return "", 0, err
	}
	files := map[string][]byte{"spec.md": []byte(in.Spec), "why.md": []byte(in.Why), "slice.json": data}
	if len(in.Mocks) > 0 {
		for name, picture := range in.MockFiles {
			files["mocks/"+name] = picture
		}
	}
	folder = h.ReadyFolder(in.SliceID)
	if err := replaceFolder(folder, files); err != nil {
		return "", 0, fmt.Errorf("writing the ready folder of %s: %w", in.SliceID, err)
	}
	readyAt := h.utcNow()
	RecordVersion(e, AgreedBase(revision, &specSHA, &whySHA, nilIfEmpty(mSHA), ""), func(e *Entry) {
		e.Saved, e.Revision, e.BaseRevision, e.SpecSHA256, e.WhySHA256 = ptr("folder"), ptr(revision), revision, &specSHA, &whySHA
		e.Jira, e.ReadyAt, e.Run = product.Keep(nilIfEmpty(in.Jira)), &readyAt, nil
	})
	if mSHA != "" || e.MocksSHA256 != nil {
		e.MocksSHA256 = nilIfEmpty(mSHA)
	}
	if in.Small != nil || e.Small != nil {
		e.Small = in.Small
	}
	return folder, revision, h.Save(l)
}

// FolderPublished reports whether the slice is in its ready folder.
func (h *Handoff) FolderPublished(l *Ledger, sliceID string) bool {
	e := l.Slices[sliceID]
	if e == nil || e.Saved == nil || *e.Saved != "folder" {
		return false
	}
	var record FolderSlice
	return store.Read(filepath.Join(h.ReadyFolder(sliceID), "slice.json"), &record) == nil
}

// DeliverMocks writes a slice's design mock pictures, for a slice saved as an issue, to product/ready/SLICE-NNN/mocks/
// in the draft (draft is .factory/studio/draft), for the product manager to commit to the main branch. Pictures there
// that are not among files are removed; with no files, the emptied folders go too and folder is "". This package is
// the one writer of the ready folder. 0.38.1: mocks.py deliver's writing.
func DeliverMocks(draft, sliceID string, files map[string][]byte) (folder string, err error) {
	target := filepath.Join(draft, "product", "ready", sliceID, "mocks")
	for _, p := range []string{target, filepath.Dir(target)} {
		if info, err := os.Lstat(p); err == nil && info.Mode()&os.ModeSymlink != 0 {
			return "", refusal.Newf("studio-folder-link", "%s is a symbolic link. Product Studio only writes into real folders.", p).
				Then("Replace the link with a real folder.")
		}
	}
	if entries, err := os.ReadDir(target); err == nil {
		for _, e := range entries {
			if _, keep := files[e.Name()]; !keep && e.Type().IsRegular() {
				if err := os.Remove(filepath.Join(target, e.Name())); err != nil {
					return "", err
				}
			}
		}
	}
	if len(files) == 0 {
		_ = os.Remove(target)               // only when empty
		_ = os.Remove(filepath.Dir(target)) // likewise
		return "", nil
	}
	for name, data := range files {
		if err := store.WriteFile(filepath.Join(target, name), data, 0o644); err != nil {
			return "", fmt.Errorf("writing the design mocks of %s: %w", sliceID, err)
		}
	}
	return target, nil
}

// shippedBeforeStudio reports a slice GitHub holds only as shipped before Product Studio (stage=adopted): the
// builders' intake has no record of its issue, so a slice that named it would wait for it forever.
func shippedBeforeStudio(s *Snapshot, sliceID string) bool {
	adopted := false
	for _, item := range s.Slices {
		if item.Marker.SliceID != sliceID {
			continue
		}
		if item.Marker.Stage != rules.StageAdopted {
			return false
		}
		adopted = true
	}
	return adopted
}
