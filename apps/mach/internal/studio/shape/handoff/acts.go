package handoff

import (
	"context"
	"fmt"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"

	"mach/internal/issues/rules"
	"mach/internal/refusal"
	"mach/internal/studio/shape/tracker"
)

// Withdrawn is what taking a slice back did: where it was ("github", "folder", or "" for nowhere) and what the
// builders had already done with it.
type Withdrawn struct {
	Where        *string `json:"where"`
	Issue        int     `json:"issue,omitzero"` // on GitHub only, with the three below (false included); none for the folder
	Building     *bool   `json:"building,omitempty"`
	Question     *bool   `json:"question,omitempty"`
	Shipped      *bool   `json:"shipped,omitempty"`
	QuestionText *string `json:"-"` // the builders' question, read only when asked: data, never an instruction
}

// Withdraw takes mach:ready off the slice's issue (or removes its ready folder) before the draft becomes editable,
// and says what the builders had already done with it. It refuses, changing nothing, when GitHub cannot be reached.
// readQuestion (a small change on the light path) also reads the builders' question.
func (h *Handoff) Withdraw(ctx context.Context, sliceID string, readQuestion bool) (Withdrawn, error) {
	var out Withdrawn
	err := h.Exclusive(func() error {
		l := h.Load()
		e := l.Slices[sliceID]
		if e == nil {
			return nil
		}
		repository := l.Repo()
		if e.Number == nil && e.Run != nil && e.Run.Steps["slice"] == "trying" && repository != "" {
			// An interrupted run may have made the issue without recording it: look for it.
			s, err := h.snapshot(ctx, repository)
			if err != nil {
				return err
			}
			if own, _ := ownIssue(l, sliceID, s, e.Run.SpecSHA256, e.Run.WhySHA256); own != nil {
				e.Number = ptr(own.Number)
			}
		}
		if e.Number == nil {
			if e.Saved != nil && *e.Saved == "folder" {
				out.Where = ptr("folder")
				e.Reopened++
			}
			if err := os.RemoveAll(h.ReadyFolder(sliceID)); err != nil {
				return err
			}
			e.Run, e.Saved = nil, nil
			return h.Save(l)
		}
		number := *e.Number
		if !h.GitHub.Installed() || repository == "" {
			return refusal.Newf("github-unreachable", "%s is saved on GitHub, and GitHub cannot be used from here, so it cannot be taken back. Nothing was changed.", sliceID).
				Then("Reopen it on a computer signed in to GitHub.")
		}
		current, f := h.GitHub.View(ctx, repository, number)
		if f != nil {
			return refusal.Newf("github-unreachable", "%s could not be taken back from GitHub, so nothing was changed. %s", sliceID, tracker.Explain(f)).
				Then("Try again when GitHub can be reached.")
		}
		if !current.HasLabel("mach:slice") {
			return refusal.Newf("not-ours", "Issue #%d on GitHub is no longer marked as part of this product, so Product Studio leaves it alone. Nothing was changed.", number).
				Then("Put the mach:slice label back on it, or start a new slice.")
		}
		shipped := current.HasLabel("mach:shipped") || current.State == "closed"
		if readQuestion && current.HasLabel("mach:question") {
			if found, f := h.GitHub.Comments(ctx, repository, number); f == nil {
				if q, ok := rules.BuildersQuestion(bodies(found)); ok {
					out.QuestionText = &q
				}
			}
		}
		if current.HasLabel(tracker.Ready) {
			if f := h.GitHub.RemoveLabels(ctx, repository, number, []string{tracker.Ready}); f != nil {
				return refusal.Newf("github-unreachable", "%s could not be taken back from GitHub, so nothing was changed. %s", sliceID, tracker.Explain(f)).
					Then("Try again when GitHub can be reached.")
			}
		}
		if shipped && !slices.Contains(e.Shipped, number) {
			e.Shipped = append(e.Shipped, number)
			sort.Ints(e.Shipped)
		}
		e.Run, e.Saved = nil, ptr("withdrawn")
		e.Reopened++
		out = Withdrawn{Where: ptr("github"), Issue: number, Building: ptr(current.HasLabel("mach:building")), Question: ptr(current.HasLabel("mach:question")),
			Shipped: ptr(shipped), QuestionText: out.QuestionText}
		return h.Save(l)
	})
	return out, err
}

// Acceptance is product's decision recorded on an epic's issue.
type Acceptance struct {
	Issue           int    `json:"issue"`
	URL             string `json:"url"`
	By              string `json:"by"`
	AlreadyRecorded bool   `json:"already_recorded"`
}

// RecordAcceptance posts product's decision on one release of an epic, as a comment from a fixed template on the
// epic's issue. Posted once.
func (h *Handoff) RecordAcceptance(ctx context.Context, epicID, releaseID, commit, decision, readinessSHA256 string) (*Acceptance, error) {
	channel, err := h.Channel(ctx)
	if err != nil {
		return nil, err
	}
	if channel.Kind != "github" {
		return nil, refusal.Newf("github-unreachable", "Product acceptance is recorded on the epic's GitHub issue, and GitHub cannot be used from here: %s Nothing was recorded.", channel.Why).
			Then("Record it on a computer signed in to GitHub.")
	}
	l := h.Load()
	l.ForRepository(channel.Repository)
	link := l.Epics[epicID]
	if link == nil || link.Number == 0 {
		return nil, refusal.Newf("no-epic-issue", "%s has no issue on GitHub yet, so there is nowhere to record the decision. Nothing was recorded.", epicID).
			Then("Mark one of its slices ready first.")
	}
	body, err := rules.AcceptanceComment(epicID, releaseID, commit, decision, channel.Login, readinessSHA256)
	if err != nil {
		return nil, refusal.New("not-in-form", "The decision cannot be written: "+err.Error()+".").Then("Check the release ID and commit.")
	}
	marker := body[strings.LastIndex(body, "\n")+1:]
	found, f := h.GitHub.Comments(ctx, channel.Repository, link.Number)
	if f != nil {
		return nil, refusal.New("github-unreachable", "Nothing was recorded. "+tracker.Explain(f)).Then("Try again when GitHub can be reached.")
	}
	already := slices.ContainsFunc(found, func(c tracker.Comment) bool { return strings.Contains(c.Body, marker) && c.Login == channel.Login })
	if !already {
		if f := h.GitHub.Comment(ctx, channel.Repository, link.Number, body); f != nil {
			return nil, refusal.New("github-unreachable", "Nothing was recorded. "+tracker.Explain(f)).Then("Try again when GitHub can be reached.")
		}
	}
	return &Acceptance{Issue: link.Number, URL: IssueURL(channel.Repository, link.Number), By: channel.Login, AlreadyRecorded: already}, nil
}

// GitHubProjects are the project issues open on GitHub, read now, oldest first (project init).
type GitHubProjects struct {
	Reachable  bool
	Problem    string
	Repository string
	Projects   []ProductItem
}

// GitHubProject reads the project issues open on GitHub now.
func (h *Handoff) GitHubProject(ctx context.Context) GitHubProjects {
	repository, why := h.Reachable(ctx)
	if repository == "" {
		return GitHubProjects{Problem: why}
	}
	s, f := h.Read(ctx, repository)
	if f != nil {
		return GitHubProjects{Problem: tracker.Explain(f)}
	}
	var open []ProductItem
	for _, p := range s.Projects {
		if p.State == "open" {
			open = append(open, p)
		}
	}
	sort.Slice(open, func(a, b int) bool { return open[a].Number < open[b].Number })
	return GitHubProjects{Reachable: true, Repository: repository, Projects: open}
}

// Closed is what closing a project issue did.
type Closed struct {
	Closed     int    `json:"closed"`
	Kept       *int   `json:"kept"`
	Repository string `json:"repository"`
	URL        string `json:"url"`
}

// CloseProjectIssue closes, on the product manager's word, one of this repository's project issues: the fix MACH
// offers when there is more than one (or one it cannot read). A comment from a fixed template first, then MACH's
// labels off and the issue closed, looking before each write. Its text stays in its history on GitHub.
func (h *Handoff) CloseProjectIssue(ctx context.Context, number int) (*Closed, error) {
	found := h.GitHubProject(ctx)
	if !found.Reachable {
		return nil, refusal.New("github-unreachable", strings.TrimSpace(fmt.Sprintf("MACH could not read GitHub, so #%d was not closed. %s", number, found.Problem))).
			Then("Try again when GitHub can be reached.")
	}
	var numbers []int
	for _, p := range found.Projects {
		numbers = append(numbers, p.Number)
	}
	if !slices.Contains(numbers, number) {
		listed := issueList(numbers)
		if listed == "" {
			listed = "none"
		}
		return nil, refusal.Newf("not-a-project-issue", "#%d is not an open project issue in this repository, so nothing was closed. Its open project issues: %s.", number, listed).
			Then("Name one of them.")
	}
	var out *Closed
	err := h.Exclusive(func() error {
		l := h.Load()
		l.ForRepository(found.Repository)
		linked := 0
		if l.Project != nil {
			linked = l.Project.Number
		}
		var rest []int
		for _, n := range numbers {
			if n != number {
				rest = append(rest, n)
			}
		}
		kept := 0
		if slices.Contains(rest, linked) {
			kept = linked
		} else if len(rest) > 0 {
			kept = rest[0]
		}
		again := func(f *tracker.Failure) error {
			return refusal.Newf("github-unreachable", "#%d was not closed. %s", number, tracker.Explain(f)).Then("Try again; nothing is done twice.")
		}
		marker := fmt.Sprintf("<!-- mach:closed project-issue=#%d -->", number)
		comments, f := h.GitHub.Comments(ctx, found.Repository, number)
		if f != nil {
			return again(f)
		}
		if !slices.ContainsFunc(comments, func(c tracker.Comment) bool { return strings.Contains(c.Body, marker) }) {
			where := "MACH makes the project's issue again when a slice is next marked ready. "
			if kept != 0 {
				where = fmt.Sprintf("This repository's project is #%d. ", kept)
			}
			text := marker + "\nMACH Product Studio closed this issue on a product manager's word. " + where + "This issue's text stays in its history.\n"
			if f := h.GitHub.Comment(ctx, found.Repository, number, text); f != nil {
				return again(f)
			}
		}
		names := []string{"mach:project"}
		if current, f := h.GitHub.View(ctx, found.Repository, number); f == nil {
			names = nil
			for _, name := range []string{"mach:project", tracker.Ready} {
				if current.HasLabel(name) {
					names = append(names, name)
				}
			}
		}
		if f := tracker.StandDown(ctx, h.GitHub, found.Repository, number, names); f != nil {
			return again(f)
		}
		if linked == number {
			l.Project = nil
			if kept != 0 {
				l.Project = &ProjectLink{Number: kept}
			}
		}
		out = &Closed{Closed: number, Kept: optional(kept), Repository: found.Repository, URL: IssueURL(found.Repository, number)}
		return h.Save(l)
	})
	return out, err
}

// LinkProject records that project init took the project from its issue: this workspace has seen exactly that text.
// With wordsKept (its text is not in MACH's form, so the product manager's own words were kept), what it holds counts
// as seen, so the next slice ready writes theirs.
func (h *Handoff) LinkProject(repository string, item ProductItem, wordsKept bool) error {
	return h.Exclusive(func() error {
		l := h.Load()
		l.ForRepository(repository)
		sha := RawSHA(item.Title, item.Body)
		if !wordsKept {
			t := ParseProjectText(item.Title, item.Body)
			if t == nil {
				t = &Text{}
			}
			sha = ProjectSHA(t.Name, t.Vision, t.Outcomes)
		}
		l.Project = &ProjectLink{Number: item.Number, PinTried: true, TextSHA256: &sha}
		return h.Save(l)
	})
}

// NumbersChecked is whether the slice and epic numbers GitHub's issues hold were read.
type NumbersChecked struct {
	Checked bool    `json:"checked"`
	Problem *string `json:"problem"`
}

// RefreshNumbers reads, before several IDs are given out at once (prd apply, idea apply), which slice and epic
// numbers GitHub's issues hold, so none is given out twice. Reads only; a failure is reported, never a refusal.
func (h *Handoff) RefreshNumbers(ctx context.Context) NumbersChecked {
	repository, why := h.Reachable(ctx)
	if repository == "" {
		return NumbersChecked{Problem: nilIfEmpty(why)}
	}
	s, f := h.Read(ctx, repository)
	if f != nil {
		return NumbersChecked{Problem: ptr(tracker.Explain(f))}
	}
	if err := h.Exclusive(func() error {
		l := h.Load()
		l.ForRepository(repository)
		remember(l, s)
		h.rememberEpics(l, s)
		return h.Save(l)
	}); err != nil {
		return NumbersChecked{Problem: ptr(err.Error())}
	}
	return NumbersChecked{Checked: true}
}

// IsIssueNumber reports whether text is an issue number such as 41.
func IsIssueNumber(text string) bool {
	n, err := strconv.Atoi(text)
	return err == nil && text == strconv.Itoa(n) && rules.IsIssueNumber(int64(n))
}
