package merge

import (
	"fmt"
	"strings"

	"mach/internal/work"
)

// ---- a ticket that lands a second time (0.51.0) ----
//
// A person may send a merged ticket back to its builder with a review from outside MACH (the review station writes
// cell.json's landed_before and clears merged, pull_request, pull_request_findings and change_record). The fix is
// verified and reviewed, and lands again under the same ticket: through a new pull request that says it follows the
// earlier one, or a second merge commit, with a change record of its own. Main already holds this ticket's slice then,
// because this same ticket landed it: the checks that stop a second copy of a slice must not take it for another one.

// PullRequestReview is cell.json's "pull_request_review"; Landing is one entry of its "landed_before".
type (
	PullRequestReview = work.PullRequestReview
	Landing           = work.Landing
)

// earlierLanding is the ticket's last landing a person sent back, or nil.
func (j *job) earlierLanding() *work.Landing {
	if n := len(j.cell.LandedBefore); n > 0 {
		return &j.cell.LandedBefore[n-1]
	}
	return nil
}

// landedIn reports whether url is the pull request of one of this ticket's earlier landings.
func (j *job) landedIn(url string) bool {
	for _, l := range j.cell.LandedBefore {
		if l.PullRequest != "" && strings.TrimRight(l.PullRequest, "/") == strings.TrimRight(url, "/") {
			return true
		}
	}
	return false
}

// earlierCommits is, for each earlier landing, the commit main took it as (the merge commit, else the branch's commit).
func (j *job) earlierCommits() []string {
	var out []string
	for _, l := range j.cell.LandedBefore {
		if l.Merged != nil && l.Merged.Commit != nil && commitRE.MatchString(*l.Merged.Commit) {
			out = append(out, *l.Merged.Commit)
		}
		if commitRE.MatchString(l.Head) {
			out = append(out, l.Head)
		}
	}
	return out
}

// ownEarlierLanding reports whether ref holds one of this ticket's own earlier landings: what is on main of this slice
// is then this ticket's work, not another copy's.
func (j *job) ownEarlierLanding(ref string) bool {
	for _, c := range j.earlierCommits() {
		if has(j.c, j.t.Project, "merge-base", "--is-ancestor", c, ref) {
			return true
		}
	}
	return false
}

// afterEarlierLanding is base moved on to the latest earlier landing of this ticket that tip holds and that comes after
// base, so what this ticket itself landed before is not taken for work that landed since; base when there is none.
func (j *job) afterEarlierLanding(dir, base, tip string) string {
	if base == "" {
		return base
	}
	for _, c := range j.earlierCommits() {
		if c != base && has(j.c, dir, "merge-base", "--is-ancestor", c, tip) && has(j.c, dir, "merge-base", "--is-ancestor", base, c) {
			base = c
		}
	}
	return base
}

// againWords is what the pull request's title adds for a second landing; "" for a first.
func (j *job) againWords() string {
	e := j.earlierLanding()
	if e == nil {
		return ""
	}
	by := inert(e.SentBackBy, 80)
	if by == "" {
		by = "a person"
	}
	if n, ok := prNumber(e.PullRequest).(int); ok {
		return fmt.Sprintf(" (follows pull request %d after %s's review)", n, by)
	}
	return fmt.Sprintf(" (a fix after %s's review)", by)
}

// againSection is the pull request's opening section for a second landing; nil for a first.
func (j *job) againSection() []string {
	e := j.earlierLanding()
	if e == nil {
		return nil
	}
	by := inert(e.SentBackBy, 80)
	if by == "" {
		by = "a person"
	}
	earlier := "on an earlier landing"
	if prURLRE.MatchString(e.PullRequest) {
		earlier = "through " + e.PullRequest
	} else if e.Merged != nil && e.Merged.Commit != nil && commitRE.MatchString(*e.Merged.Commit) {
		earlier = "as commit `" + short(*e.Merged.Commit, 12) + "`"
	}
	line := fmt.Sprintf("This ticket landed before, %s. %s sent it back to its builder at %s", earlier, by, inert(e.SentBackAt, 40))
	if prURLRE.MatchString(e.ReviewFrom) {
		line += ", with the review on " + e.ReviewFrom + " as the findings"
	}
	line += ". This pull request follows it with the fix, verified and reviewed again."
	if e.ChangeRecord != nil && e.ChangeRecord.Path != "" {
		line += fmt.Sprintf(" The earlier change record, `%s`, is unchanged; this landing has its own.", inert(e.ChangeRecord.Path, 200))
	}
	return []string{"## Follows an earlier landing", line, ""}
}
