package handoff

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"mach/internal/issues/rules"
	"mach/internal/refusal"
	"mach/internal/studio/shape/tracker"
)

// Sharing a plan before anything is ready (0.53.0). The project's and each epic's issues are made exactly as marking a
// first slice ready makes them (putProject, putEpic); each shared slice gets an issue under its epic labelled mach:slice
// and mach:proposed, never mach:ready, with no approval comment, its marker naming stage=proposed. A slice written
// before Product Studio that has shipped gets its issue labelled mach:shipped, closed, its marker naming
// stage=adopted. Each slice's issue is recorded in the ledger with the digest of what was written (Shared), so sharing
// again writes only what changed, and marking it ready later uses the same issue.

// Proposal is one slice to share: its text as drafted ("" for none), and its epic.
type Proposal struct {
	SliceID      string
	Title        string
	Epic         Epic
	Why, Spec    string
	Dependencies []string
	Adopted      bool // written before Product Studio and shipped: shared as it is, closed and shipped
}

// ShareItem is one slice in a share: what is done to its issue (make, change or unchanged).
type ShareItem struct {
	SliceID string  `json:"slice_id"`
	EpicID  string  `json:"epic_id"`
	Action  string  `json:"action"`
	Issue   *int    `json:"issue"`
	URL     *string `json:"url"`
	Stage   string  `json:"stage"` // proposed or adopted
	Done    bool    `json:"done"`
}

// ShareSkipped is a slice a share leaves as it is, and why.
type ShareSkipped struct {
	SliceID string `json:"slice_id"`
	Reason  string `json:"reason"`
}

// SharePlan is a share decided before the first write: every read made.
type SharePlan struct {
	h           *Handoff
	ledger      *Ledger
	channel     Channel
	snapshot    *Snapshot
	project     Project
	projectIn   int
	epics       []Epic
	epicIn      map[string]int
	proposals   map[string]Proposal
	Items       []ShareItem
	Skipped     []ShareSkipped
	MakeProject bool
	MakeEpics   []string
	Renumber    []Renumber // numbers GitHub holds for something else: the caller gives each the next free number
}

// Renumber is a slice's or an epic's number held on GitHub by someone else's issue, found while planning a share.
type Renumber struct {
	Kind   string `json:"kind"` // slice or epic
	ID     string `json:"id"`
	Holder int    `json:"holder"`
}

// ShareDigest is what a share compares: the SHA-256 of the issue's title and body as written.
func ShareDigest(title, body string) string {
	return rules.SHA256Hex(title + "\n" + strings.ReplaceAll(body, "\r\n", "\n"))
}

func (p Proposal) stage() string {
	if p.Adopted {
		return rules.StageAdopted
	}
	return rules.StageProposed
}

// proposalBody is the issue body a slice is shared with, under the epic's issue epic.
func proposalBody(l *Ledger, p Proposal, epic int) (string, error) {
	if p.Adopted {
		return rules.AdoptedIssueBody(p.SliceID, epic, p.Why, p.Spec)
	}
	var depends []int
	for _, dep := range p.Dependencies {
		if n := l.IssueOf(dep); n != 0 && !slices.Contains(depends, n) {
			depends = append(depends, n) // only what is on GitHub; the rest is written when it is shared or marked ready
		}
	}
	revision := 1
	if e := l.Slices[p.SliceID]; e != nil {
		revision = e.BaseRevision + 1
	}
	return rules.ProposalIssueBody(rules.ProposalBodyFields{SliceID: p.SliceID, Revision: revision, Epic: epic, Depends: depends, Why: p.Why, Spec: p.Spec})
}

// PlanShare reads GitHub once and decides what sharing would write: the project's issue, each epic's, and each
// slice's (made, changed, or left unchanged). It writes nothing to GitHub. A slice ID held on GitHub by another open
// issue is a *NumberTaken (the caller gives the draft the next free number), as an epic ID held by a different epic is.
func (h *Handoff) PlanShare(ctx context.Context, l *Ledger, channel Channel, project Project, epics []Epic, proposals []Proposal) (*SharePlan, error) {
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
	p := &SharePlan{h: h, ledger: l, channel: channel, snapshot: s, project: project, epics: epics, epicIn: map[string]int{}, proposals: map[string]Proposal{},
		Items: []ShareItem{}, Skipped: []ShareSkipped{}, MakeEpics: []string{}}
	if p.projectIn, err = h.FindProject(l, s, project); err != nil {
		return nil, err
	}
	p.MakeProject = p.projectIn == 0 && (l.Project == nil || productItem(s.Projects, l.Project.Number) == nil)
	taken := map[string]bool{}
	for _, epic := range epics {
		n, err := h.FindEpic(l, s, epic)
		var held *NumberTaken
		if errors.As(err, &held) {
			// Never blocked: the epic gets the next free number (the caller's), and its slices are shared under it.
			p.Renumber = append(p.Renumber, Renumber{Kind: "epic", ID: epic.EpicID, Holder: held.Holder})
			p.MakeEpics = append(p.MakeEpics, epic.EpicID)
			taken[epic.EpicID] = true
			continue
		}
		if err != nil {
			return nil, err
		}
		p.epicIn[epic.EpicID] = n
		if n == 0 {
			p.MakeEpics = append(p.MakeEpics, epic.EpicID)
		}
	}
	p.epics = slices.DeleteFunc(slices.Clone(epics), func(e Epic) bool { return taken[e.EpicID] })
	for _, prop := range proposals {
		e := l.Slices[prop.SliceID]
		if e != nil && e.Number != nil && e.Shared == nil {
			p.Skipped = append(p.Skipped, ShareSkipped{SliceID: prop.SliceID, Reason: fmt.Sprintf("%s is already on GitHub as #%d, from when it was marked ready. "+
				"Marking it ready again updates it there.", prop.SliceID, *e.Number)})
			continue
		}
		number := 0
		if e != nil && e.Shared != nil && e.Number != nil {
			if item := sliceItem(s, *e.Number); item != nil && item.State == "open" {
				number = *e.Number
			}
		}
		if number == 0 {
			var others []int
			for _, item := range s.Slices {
				if item.Marker.SliceID != prop.SliceID || item.State != "open" || item.HasLabel("mach:shipped") {
					continue
				}
				m := item.Marker
				if m.Stage == prop.stage() && m.SpecSHA256 == rules.SHA256Hex(prop.Spec) && m.WhySHA256 == rules.SHA256Hex(prop.Why) &&
					rules.IssueTitle(prop.Title) == item.Title && number == 0 {
					number = item.Number // made by a share that stopped before it was recorded: the same text, so it is this one
					continue
				}
				others = append(others, item.Number)
			}
			if number == 0 && len(others) > 0 {
				// Never blocked: the first open issue keeps the number, and this draft gets the next free one (the caller's).
				p.Renumber = append(p.Renumber, Renumber{Kind: "slice", ID: prop.SliceID, Holder: others[0]})
				p.Items = append(p.Items, ShareItem{SliceID: prop.SliceID, EpicID: prop.Epic.EpicID, Action: "renumber", Stage: prop.stage()})
				continue
			}
			if number != 0 && (e == nil || e.Number == nil) {
				entry := l.Entry(prop.SliceID)
				entry.Number = ptr(number)
			}
		}
		if taken[prop.Epic.EpicID] {
			p.Items = append(p.Items, ShareItem{SliceID: prop.SliceID, EpicID: prop.Epic.EpicID, Action: "after_epic", Stage: prop.stage()})
			continue // shared once its epic has its new number
		}
		epicNumber := p.epicIn[prop.Epic.EpicID]
		if epicNumber == 0 {
			epicNumber = 999999999 // a stand-in until the epic's issue is made; the size check is the same
		}
		body, err := proposalBody(l, prop, epicNumber)
		if err != nil {
			p.Skipped = append(p.Skipped, ShareSkipped{SliceID: prop.SliceID, Reason: fmt.Sprintf("%s cannot be written to an issue: %s.", prop.SliceID, err)})
			continue
		}
		if rules.Runes(body) > rules.IssueBodyLimit {
			p.Skipped = append(p.Skipped, ShareSkipped{SliceID: prop.SliceID, Reason: TooLarge(prop.SliceID, rules.Runes(body), rules.IssueBodyLimit) +
				" It stays only on this computer; split it into smaller slices to share it."})
			continue
		}
		item := ShareItem{SliceID: prop.SliceID, EpicID: prop.Epic.EpicID, Action: "make", Stage: prop.stage()}
		if number != 0 {
			item.Issue, item.URL = ptr(number), nilIfEmpty(IssueURL(channel.Repository, number))
			item.Action = "change"
			current := sliceItem(s, number)
			if e := l.Slices[prop.SliceID]; e != nil && e.Shared != nil && current != nil && e.Shared.Digest == ShareDigest(current.Title, current.Body) &&
				e.Shared.Digest == ShareDigest(rules.IssueTitle(prop.Title), body) {
				item.Action = "unchanged"
			}
			if current != nil && item.Action == "change" {
				if who := othersAssigned(current.Assignees, channel.Login); who != "" {
					h.Warnings = append(h.Warnings, fmt.Sprintf("%s (#%d) is assigned to %s on GitHub. Your version replaces what is there; theirs stays in "+
						"the issue's history on GitHub.", prop.SliceID, number, who))
				}
			}
		}
		p.proposals[prop.SliceID] = prop
		p.Items = append(p.Items, item)
	}
	return p, nil
}

func sliceItem(s *Snapshot, number int) *SliceItem {
	for i := range s.Slices {
		if s.Slices[i].Number == number {
			return &s.Slices[i]
		}
	}
	return nil
}

// Counts are how many issues a share makes and changes, and how many of each kind it makes.
func (p *SharePlan) Counts() (made, changed, epics, slices int) {
	if p.MakeProject {
		made++
	}
	epics = len(p.MakeEpics)
	made += epics
	for _, item := range p.Items {
		switch item.Action {
		case "make", "renumber", "after_epic":
			slices++
			made++
		case "change":
			changed++
		}
	}
	return made, changed, epics, slices
}

// ShareStopped is a share that stopped part way: what reached GitHub stays, and what waits is said.
type ShareStopped struct {
	*refusal.Refusal
	Done    []string
	Waiting []string
}

func (e *ShareStopped) Error() string { return e.Refusal.Error() }
func (e *ShareStopped) Unwrap() error { return e.Refusal }

// Run writes the plan to GitHub, each slice recorded as soon as its issue exists. It stops at the first failure, with
// everything written so far kept and the slices still waiting named; sharing again finishes it and never makes an issue
// twice.
func (p *SharePlan) Run(ctx context.Context) ([]ShareItem, error) {
	h, l, s := p.h, p.ledger, p.snapshot
	repository := p.channel.Repository
	var done []string
	waiting := func(from int) []string {
		var out []string
		for _, item := range p.Items[from:] {
			if item.Action != "unchanged" && !item.Done {
				out = append(out, item.SliceID)
			}
		}
		return out
	}
	stop := func(f *tracker.Failure, from int) error {
		_ = h.Save(l)
		w := waiting(from)
		message := "Sharing stopped part way. " + tracker.Explain(f)
		if len(done) > 0 {
			message += fmt.Sprintf(" Shared so far: %s.", strings.Join(done, ", "))
		}
		if len(w) > 0 {
			message += fmt.Sprintf(" Still only on this computer: %s.", strings.Join(w, ", "))
		}
		return &ShareStopped{Refusal: refusal.New("share-stopped", message).Then("Share again to finish; nothing is made twice."), Done: done, Waiting: w}
	}
	nothing := !p.MakeProject && len(p.MakeEpics) == 0 && !slices.ContainsFunc(p.Items, func(i ShareItem) bool { return i.Action != "unchanged" })
	if nothing {
		return p.Items, nil
	}
	have, f := h.GitHub.Labels(ctx, repository)
	if f != nil {
		return nil, stop(f, 0)
	}
	wanted := []string{"mach:project", "mach:epic", "mach:slice", rules.ProposedLabel}
	if slices.ContainsFunc(p.Items, func(i ShareItem) bool { return i.Stage == rules.StageAdopted }) {
		wanted = append(wanted, "mach:shipped")
	}
	for _, name := range wanted {
		if !slices.Contains(have, name) {
			spec := rules.ProductLabels[name]
			if f := h.GitHub.CreateLabel(ctx, repository, name, spec.Color, spec.Description); f != nil {
				return nil, stop(f, 0)
			}
		}
	}
	if f, err := h.putProject(ctx, l, repository, p.projectIn, p.project, s); err != nil {
		return nil, err
	} else if f != nil {
		return nil, stop(f, 0)
	}
	_ = h.Save(l)
	epicNumbers := map[string]int{}
	byID := map[string]Epic{}
	for _, epic := range p.epics {
		n, f, err := h.putEpic(ctx, l, repository, epic, p.epicIn[epic.EpicID], s, "", 0)
		if err != nil {
			return nil, err
		}
		if f != nil {
			return nil, stop(f, 0)
		}
		epicNumbers[epic.EpicID], byID[epic.EpicID] = n, h.epicToWrite(l, epic)
		_ = h.Save(l)
	}
	for at := range p.Items {
		item := &p.Items[at]
		if item.Action == "unchanged" {
			item.Done = true
			continue
		}
		if item.Action == "renumber" || item.Action == "after_epic" {
			continue // the caller gives the number first, then shares it
		}
		prop := p.proposals[item.SliceID]
		epicNumber := epicNumbers[prop.Epic.EpicID]
		body, err := proposalBody(l, prop, epicNumber)
		if err != nil {
			return nil, refusal.Newf("not-in-form", "%s cannot be written to its issue: %s.", prop.SliceID, err).Then("Check its title and text.")
		}
		title := rules.IssueTitle(prop.Title)
		e := l.Entry(prop.SliceID)
		number := 0
		if item.Issue != nil {
			number = *item.Issue
		}
		labels := []string{"mach:slice", rules.ProposedLabel}
		if prop.Adopted {
			labels = []string{"mach:slice", "mach:shipped"}
		}
		n, f := h.ensure(ctx, repository, number, title, body, labels, "mach:slice")
		if f != nil {
			return nil, stop(f, at)
		}
		parsed := rules.ParseSliceBody(body)
		e.Number = ptr(n)
		e.Shared = &Shared{Issue: n, At: h.utcNow(), By: nilIfEmpty(p.channel.Login), Stage: prop.stage(), Revision: parsed.Revision,
			Digest: ShareDigest(title, body), Title: title, SpecSHA256: rules.SHA256Hex(prop.Spec), WhySHA256: rules.SHA256Hex(prop.Why)}
		RecordVersion(e, AgreedBase(e.BaseRevision, ptr(rules.SHA256Hex(prop.Spec)), ptr(rules.SHA256Hex(prop.Why)), nil, GitHubSig(parsed, BodyDigest(&body))), nil)
		e.Lost = nil
		_ = h.Save(l)
		item.Issue, item.URL = ptr(n), nilIfEmpty(IssueURL(repository, n))
		if existing := sliceItem(s, n); existing != nil {
			existing.Title, existing.Body, existing.Marker = title, body, parsed
		} else {
			s.Slices = append(s.Slices, SliceItem{Number: n, State: "open", Labels: labels, Title: title, Marker: parsed, Body: body, BodySHA256: BodyDigest(&body)})
		}
		if f := h.link(ctx, l, repository, byID[prop.Epic.EpicID], epicNumber, prop.SliceID, n, s); f != nil {
			return nil, stop(f, at)
		}
		if prop.Adopted {
			if current, f := h.GitHub.View(ctx, repository, n); f != nil {
				return nil, stop(f, at)
			} else if current.State != "closed" {
				if f := h.GitHub.Close(ctx, repository, n, true); f != nil {
					return nil, stop(f, at)
				}
			}
			if !slices.Contains(e.Shipped, n) {
				e.Shipped = append(e.Shipped, n) // a change to it, marked ready later, is a new issue that follows this one
			}
		}
		h.applyAssignment(ctx, l, repository, prop.SliceID)
		_ = h.Save(l)
		item.Done = true
		done = append(done, prop.SliceID)
	}
	return p.Items, nil
}

// ---- taking a shared slice off GitHub ----

// Unshare closes a shared proposal's issue with a one-line comment from a fixed template, and records that it was
// withdrawn here: the slice stays in the workspace, only on this computer. byWhat says why, in the comment's words
// ("the product manager withdrew it", "its epic was set aside").
func (h *Handoff) Unshare(ctx context.Context, sliceID, byWhat string) (int, error) {
	var closed int
	err := h.Exclusive(func() error {
		l := h.Load()
		e := l.Slices[sliceID]
		if e != nil && e.Shared == nil && (deref(e.Saved) == "github" || deref(e.Saved) == "folder") {
			// Marked ready: on the builders' list, not shared as a draft. Taking it back is slice reopen.
			return refusal.Newf("ready-not-shared", "%s is marked ready for the builders, not shared as a draft, so unshare does not apply. Nothing was changed.", sliceID).
				Then(h.say(fmt.Sprintf("To take it off the builders' list, reopen it (slice reopen %s).", sliceID), "To take it off the builders' list, reopen it."))
		}
		if e != nil && e.Shared == nil && e.Number != nil {
			return refusal.Newf("not-a-proposal", "%s's issue on GitHub (#%d) is from when it was marked ready, not a shared draft, so unshare does not apply. "+
				"Nothing was changed.", sliceID, *e.Number).Then("Nothing needs doing.")
		}
		if e == nil || e.Shared == nil || e.Number == nil {
			return refusal.Newf("not-shared", "%s is only on this computer, so there is nothing to take off GitHub.", sliceID).
				Then("Nothing needs doing.")
		}
		repository := l.Repo()
		if !h.GitHub.Installed() || repository == "" {
			return refusal.Newf("github-unreachable", "%s is shared on GitHub, and GitHub cannot be used from here. Nothing was changed.", sliceID).
				Then("Try again on a computer signed in to GitHub.")
		}
		number := *e.Number
		again := func(f *tracker.Failure) error {
			return refusal.Newf("github-unreachable", "%s was not taken off GitHub. %s", sliceID, tracker.Explain(f)).Then("Try again; nothing is done twice.")
		}
		current, f := h.GitHub.View(ctx, repository, number)
		if f != nil {
			return again(f)
		}
		if !current.HasLabel("mach:slice") || !current.HasLabel(rules.ProposedLabel) {
			return refusal.Newf("not-a-proposal", "Issue #%d on GitHub is no longer a shared draft of %s, so Product Studio leaves it alone. Nothing was changed.", number, sliceID).
				Then("Refresh to see where it stands.")
		}
		marker := fmt.Sprintf("<!-- mach:unshared slice=%s -->", sliceID)
		comments, f := h.GitHub.Comments(ctx, repository, number)
		if f != nil {
			return again(f)
		}
		if !slices.ContainsFunc(comments, func(c tracker.Comment) bool { return strings.Contains(c.Body, marker) }) {
			text := fmt.Sprintf("%s\nMACH Product Studio took this shared draft of %s off GitHub: %s. It is kept on the computer it was shared from.\n", marker, sliceID, byWhat)
			if f := h.GitHub.Comment(ctx, repository, number, text); f != nil {
				return again(f)
			}
		}
		if current.State != "closed" {
			if f := h.GitHub.Close(ctx, repository, number, false); f != nil {
				return again(f)
			}
		}
		e.Shared.Withdrawn = &Withdrawal{At: h.utcNow(), Issue: number, ByYou: true}
		e.Number, e.ID = nil, nil
		closed = number
		return h.Save(l)
	})
	return closed, err
}

// WithdrawnElsewhere records, at a refresh, that the proposal this workspace holds from issue was taken off GitHub by
// the person who shared it: the slice stays here, only on this computer, with any change of this workspace's own.
func (h *Handoff) WithdrawnElsewhere(sliceID string, issue int, changedHere bool) error {
	return h.Exclusive(func() error {
		l := h.Load()
		e := l.Slices[sliceID]
		if e == nil || e.Number == nil || *e.Number != issue {
			return nil
		}
		if e.Shared == nil {
			e.Shared = &Shared{Issue: issue, Stage: rules.StageProposed}
		}
		e.Shared.Withdrawn = &Withdrawal{At: h.utcNow(), Issue: issue, ChangedHere: changedHere}
		e.Number, e.ID = nil, nil
		return h.Save(l)
	})
}

// ---- assigning ----

// Assignment is what assigning a slice came to.
type Assignment struct {
	Issue    int      `json:"issue"`
	To       *string  `json:"to"`
	OnGitHub bool     `json:"on_github"`
	Problem  *string  `json:"problem"`
	Was      []string `json:"was"` // who its issue was assigned to before
}

// Assign records who the product manager assigned the slice to (login, or "" to unassign) and sets it on the slice's
// issue. A login GitHub will not take is kept here as intended, with why; a GitHub that cannot be reached is tried
// again at the next refresh or share.
func (h *Handoff) Assign(ctx context.Context, sliceID, login string) (Assignment, error) {
	var out Assignment
	err := h.Exclusive(func() error {
		l := h.Load()
		e := l.Entry(sliceID)
		if e.Number == nil {
			return refusal.Newf("not-shared", "%s has no issue on GitHub yet.", sliceID).Then("Share it first.")
		}
		repository := l.Repo()
		number := *e.Number
		out.Issue = number
		if current, f := h.GitHub.View(ctx, repository, number); f == nil {
			out.Was = append([]string{}, current.Assignees...)
		}
		if login == "" {
			e.Assigned = nil
		} else {
			e.Assigned = &Assigned{To: login, At: h.utcNow()}
		}
		h.setAssignees(ctx, l, repository, sliceID, out.Was)
		if e.Assigned != nil {
			out.To, out.OnGitHub, out.Problem = ptr(e.Assigned.To), e.Assigned.OnGitHub, e.Assigned.Problem
		} else {
			out.OnGitHub = true
		}
		return h.Save(l)
	})
	return out, err
}

// setAssignees puts the slice's assignment on its issue: the login intended here, in place of those it had.
func (h *Handoff) setAssignees(ctx context.Context, l *Ledger, repository, sliceID string, had []string) {
	e := l.Slices[sliceID]
	if e == nil || e.Number == nil {
		return
	}
	var add, remove []string
	if e.Assigned != nil {
		add = []string{e.Assigned.To}
	}
	for _, who := range had {
		if e.Assigned == nil || who != e.Assigned.To {
			remove = append(remove, who)
		}
	}
	if e.Assigned != nil && slices.Contains(had, e.Assigned.To) {
		add = nil
	}
	if len(add) == 0 && len(remove) == 0 {
		if e.Assigned != nil {
			e.Assigned.OnGitHub, e.Assigned.Problem, e.Assigned.Waiting = true, nil, false
		}
		return
	}
	f := h.GitHub.Assign(ctx, repository, *e.Number, add, remove)
	if e.Assigned == nil {
		return // unassigned here; a failure is said by the caller's answer reading the issue again
	}
	if f == nil {
		e.Assigned.OnGitHub, e.Assigned.Problem, e.Assigned.Waiting = true, nil, false
		return
	}
	e.Assigned.OnGitHub = false
	if f.Passing() {
		e.Assigned.Waiting = true
		e.Assigned.Problem = ptr(tracker.Explain(f) + " MACH sets it on GitHub at the next refresh, by itself.")
		return
	}
	e.Assigned.Waiting = false
	e.Assigned.Problem = ptr(fmt.Sprintf("GitHub would not assign #%d to %s. %s It is kept here as you intended. Check that %s is the right GitHub login "+
		"and can be assigned issues in this repository (someone with access to it on GitHub), then assign it again.", *e.Number, e.Assigned.To,
		tracker.Explain(f), e.Assigned.To))
}

// applyAssignment sets an assignment that waits for the slice's issue (or for GitHub) on it.
func (h *Handoff) applyAssignment(ctx context.Context, l *Ledger, repository, sliceID string) {
	e := l.Slices[sliceID]
	if e == nil || e.Assigned == nil || e.Assigned.OnGitHub || e.Number == nil {
		return
	}
	if e.Assigned.Problem != nil && !e.Assigned.Waiting {
		return // GitHub would not take that login: assigning it again is the product manager's
	}
	var had []string
	if current, f := h.GitHub.View(ctx, repository, *e.Number); f == nil {
		had = current.Assignees
	}
	h.setAssignees(ctx, l, repository, sliceID, had)
}

// FinishAssignments sets the assignments that wait for GitHub; for a refresh. Never refuses.
func (h *Handoff) FinishAssignments(ctx context.Context) {
	_ = h.Exclusive(func() error {
		l := h.Load()
		repository := l.Repo()
		if repository == "" {
			return nil
		}
		changed := false
		for _, id := range sortedKeys(l.Slices) {
			if e := l.Slices[id]; e.Assigned != nil && !e.Assigned.OnGitHub && e.Assigned.Waiting && e.Number != nil {
				h.applyAssignment(ctx, l, repository, id)
				changed = true
			}
		}
		if !changed {
			return nil
		}
		return h.Save(l)
	})
}

// othersAssigned names the people an issue is assigned to other than login, "" for none: a warning, never a stop.
func othersAssigned(assignees []string, login string) string {
	var others []string
	for _, a := range assignees {
		if a != login {
			others = append(others, a)
		}
	}
	return strings.Join(others, " and ")
}
