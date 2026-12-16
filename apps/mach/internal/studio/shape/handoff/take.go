package handoff

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strconv"

	"mach/internal/issues/rules"
	"mach/internal/refusal"
	"mach/internal/studio/product"
	"mach/internal/studio/shape/tracker"
)

// TakeReading is everything about a slice issue that is needed to open it here, read from GitHub. Its text is data:
// what it holds is decided by the shared rules.
type TakeReading struct {
	Repository string
	Number     int
	Title      string
	Labels     []string
	State      string
	Check      rules.SliceTake
	Epic       *ProductItem // the epic issue it is filed under, as the snapshot lists it; nil when none is
	Comments   []tracker.Comment
	Depends    []Dependency
	Snapshot   *Snapshot
	Body       string
	Assignees  []string // 0.53.0: who the issue is assigned to on GitHub
}

// Dependency is a slice issue another depends on, and the slice ID it holds ("" when it is not a slice Product
// Studio wrote).
type Dependency struct {
	Issue   int
	SliceID string
}

// HasLabel reports whether the issue carries the label.
func (r *TakeReading) HasLabel(name string) bool { return slices.Contains(r.Labels, name) }

// TakeRead reads one slice issue to open it here: by its number, or by its slice ID (the newest issue still waiting,
// else the newest). Writes nothing; refuses when GitHub cannot be read. With pre (the repository and the snapshot
// already read for joining the project), only the issue itself is read.
func (h *Handoff) TakeRead(ctx context.Context, target string, preRepository string, pre *Snapshot) (*TakeReading, error) {
	if pre != nil {
		number, err := strconv.Atoi(target)
		if err != nil {
			for _, item := range pre.Slices {
				if item.Marker.SliceID == target {
					number = max(number, item.Number)
				}
			}
		}
		return h.ReadSliceIssue(ctx, preRepository, pre, number)
	}
	if !h.GitHub.Installed() {
		return nil, refusal.New("no-gh", "The GitHub tool (gh) is not installed on this computer, so a slice cannot be read from GitHub. Nothing was changed.").
			Then("Install the GitHub tool and sign in, then try again.")
	}
	repository, f := h.GitHub.Repository(ctx)
	if repository == "" {
		why := "This project is not connected to a GitHub repository."
		if f != nil {
			why = tracker.Explain(f)
		}
		return nil, refusal.New("github-unreachable", why+" Nothing was changed.").Then("Try again when GitHub can be reached.")
	}
	s, f := h.Read(ctx, repository)
	if f != nil {
		return nil, refusal.New("github-unreachable", "Nothing was changed. "+tracker.Explain(f)).Then("Try again when GitHub can be reached.")
	}
	number, err := strconv.Atoi(target)
	if err != nil {
		waiting, all := 0, 0
		for _, item := range s.Slices {
			if item.Marker.SliceID != target {
				continue
			}
			all = max(all, item.Number)
			if item.State == "open" && !item.HasLabel("mach:shipped") {
				waiting = max(waiting, item.Number)
			}
		}
		if all == 0 {
			return nil, refusal.Newf("not-on-github", "No slice %s was found on GitHub. Nothing was changed.", target).Then("Refresh, then try again.")
		}
		number = all
		if waiting != 0 {
			number = waiting
		}
	}
	return h.ReadSliceIssue(ctx, repository, s, number)
}

// ReadSliceIssue is TakeRead's reading of one slice issue, given the snapshot already read: the issue, its comments
// and the shared rules' take check. Project export reads every slice issue through this, so what it puts in an
// archive passed the same checks as a take.
func (h *Handoff) ReadSliceIssue(ctx context.Context, repository string, s *Snapshot, number int) (*TakeReading, error) {
	current, f := h.GitHub.View(ctx, repository, number)
	if f != nil {
		return nil, refusal.Newf("github-unreachable", "Issue #%d could not be read, so nothing was changed. %s", number, tracker.Explain(f)).
			Then("Try again when GitHub can be reached.")
	}
	found, f := h.GitHub.Comments(ctx, repository, number)
	if f != nil {
		return nil, refusal.Newf("github-unreachable", "Issue #%d's approval could not be read, so nothing was changed. %s", number, tracker.Explain(f)).
			Then("Try again when GitHub can be reached.")
	}
	h.comments[number] = found
	check := rules.SliceTakeCheck(rules.Issue{Number: int64(number), State: current.State, Title: current.Title, Body: current.Body, Labels: current.Labels},
		ruleComments(found))
	r := &TakeReading{Repository: repository, Number: number, Title: rules.IssueTitle(current.Title), Labels: current.Labels, State: current.State,
		Check: check, Comments: found, Snapshot: s, Body: current.Body, Assignees: current.Assignees}
	if check.Marker != nil {
		r.Epic = productItem(s.Epics, check.Marker.Epic)
		numberToSlice := map[int]string{}
		for _, item := range s.Slices {
			numberToSlice[item.Number] = item.Marker.SliceID
		}
		for _, dep := range check.Marker.Depends {
			r.Depends = append(r.Depends, Dependency{Issue: dep, SliceID: numberToSlice[dep]})
		}
	}
	return r, nil
}

// Written are the SHA-256 of the spec and why as written here, and the mocks' digest: what this workspace and GitHub
// now agree on.
type Written struct {
	Spec, Why string
	Mocks     *string
}

// RecordTaken links the slice opened here to its issue, at the revision it was based on. It is recorded before the
// draft's files are written, so an interrupted take is finished by taking it again. With notApproved (edited,
// no_approval, check, mocks) the record says the truth: no approval is held here for that text, why, and since when.
func (h *Handoff) RecordTaken(l *Ledger, r *TakeReading, sliceID, saved, epicID, notApproved string, approver *string, written *Written) error {
	l.ForRepository(r.Repository)
	m := r.Check.Marker
	remember(l, r.Snapshot)
	e := l.Entry(sliceID)
	approved := notApproved == ""
	w := Written{Spec: m.SpecSHA256, Why: m.WhySHA256, Mocks: nilIfEmpty(m.MocksSHA256)}
	if written != nil {
		w = *written
	}
	listed := rules.ParseSliceBody(r.Body)
	if listed == nil {
		listed = &rules.SliceBody{SliceMarkerInfo: *m, Intact: true}
	}
	takenAt := h.utcNow()
	shipped := slices.Clone(e.Shipped)
	if m.Follows != nil && !slices.Contains(shipped, *m.Follows) {
		shipped = append(shipped, *m.Follows)
	}
	sort.Ints(shipped)
	proposal := m.Stage == rules.StageProposed
	base := m.Revision
	if proposal {
		base = m.Revision - 1 // 0.53.0: a proposal is the version it becomes when marked ready; the last one agreed is the one before
	}
	RecordVersion(e, AgreedBase(base, &w.Spec, &w.Why, w.Mocks, GitHubSig(listed, BodyDigest(&r.Body))), func(e *Entry) {
		e.Number, e.ID, e.BaseRevision, e.Revision = ptr(r.Number), nil, base, ptr(m.Revision)
		e.SpecSHA256, e.WhySHA256, e.ApprovedBy = nil, nil, nil
		if approved {
			e.SpecSHA256, e.WhySHA256, e.ApprovedBy = ptr(m.SpecSHA256), ptr(m.WhySHA256), nilIfEmpty(r.Check.ApprovedBy)
		}
		e.Jira, e.Saved, e.Run, e.TakenAt, e.Shipped = product.Keep(m.Jira), nilIfEmpty(saved), nil, &takenAt, shipped
		e.Shared = nil
		if m.Stage != "" {
			e.Shared = &Shared{Issue: r.Number, At: takenAt, Stage: m.Stage, Revision: m.Revision, Digest: ShareDigest(r.Title, r.Body), Title: r.Title,
				SpecSHA256: w.Spec, WhySHA256: w.Why}
		}
		if proposal {
			e.Revision = nil
		}
	})
	if approved {
		e.NotApproved = nil
	} else {
		e.NotApproved = &NotApproved{Why: notApproved, Since: takenAt, Issue: r.Number, Revision: m.Revision, ApprovedBy: approver, Mocks: len(m.Mocks)}
	}
	if proposal {
		e.NotApproved = nil // a shared draft: nobody approved it, and nobody is said to have
	}
	if r.Epic != nil {
		if link := l.Epics[epicID]; link == nil || link.Number != r.Epic.Number {
			l.Epics[epicID] = &EpicLink{Number: r.Epic.Number}
		}
	}
	intact := true
	if !approved {
		intact = listed.Intact
	}
	marker := &rules.SliceBody{SliceMarkerInfo: *m, Intact: intact}
	item := SliceItem{Number: r.Number, State: r.State, Labels: r.Labels, Title: r.Title, Marker: marker}
	if l.Seen.Slices == nil {
		l.Seen.Slices = map[string][]SeenSlice{}
	}
	rows := slices.DeleteFunc(l.Seen.Slices[sliceID], func(row SeenSlice) bool { return row.Issue == r.Number })
	l.Seen.Slices[sliceID] = append(rows, h.describe(item, r.Comments, nil))
	if record := l.Order[epicID]; record != nil && len(record.Slices) > 0 && !slices.Contains(record.Slices, sliceID) {
		// Its place is where GitHub has it, after the nearest slice before it that the order here already lists.
		var there []string
		if record.GitHub != nil && record.GitHub.Repository == r.Repository {
			there = record.GitHub.Slices
		}
		where := len(record.Slices)
		if at := slices.Index(there, sliceID); at >= 0 {
			before := relative(there[:at], record.Slices)
			where = 0
			if len(before) > 0 {
				where = slices.Index(record.Slices, before[len(before)-1]) + 1
			}
		}
		record.Slices = slices.Insert(record.Slices, where, sliceID)
	}
	return h.Save(l)
}

// SetOnIssue is a published set as the project's issue holds it now, with its check.
type SetOnIssue struct {
	Revision   int      `json:"revision"`
	Intact     bool     `json:"intact"`
	Approved   bool     `json:"approved"`
	ApprovedBy string   `json:"approved_by"`
	Items      []byte   `json:"items"`
	Extra      []string `json:"extra"`
}

// PublishedSets are, for project export, the principles and technical needs as the project's issue holds them now,
// each checked as a refresh checks them, recording nothing; and the logins of the issue's comments.
func (h *Handoff) PublishedSets(ctx context.Context, repository string, s *Snapshot, number int) (map[string]SetOnIssue, []string, error) {
	body := projectBody(s, number)
	found := map[string]SetOnIssue{}
	var comments []tracker.Comment
	read := false
	for _, k := range Sets {
		parsed := k.parse(body)
		if parsed == nil {
			continue
		}
		if !read {
			var f *tracker.Failure
			if comments, f = h.GitHub.Comments(ctx, repository, number); f != nil {
				return nil, nil, fmt.Errorf("%s", tracker.Explain(f))
			}
			read = true
		}
		check := k.takeCheck(body, ruleComments(comments))
		found[k.Name] = SetOnIssue{Revision: parsed.Revision, Intact: parsed.Intact, Approved: check.Problem == "", ApprovedBy: check.ApprovedBy,
			Items: check.Items, Extra: check.Extra}
	}
	logins := map[string]bool{}
	for _, c := range comments {
		if c.Login != "" {
			logins[c.Login] = true
		}
	}
	return found, sortedKeys(logins), nil
}
