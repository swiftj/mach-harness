package merge

import (
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"time"

	"mach/internal/gitx"
	"mach/internal/station/merge/record"
	"mach/internal/workspace"
)

func workspace_IsClone(repo string) bool { return workspace.IsClone(repo) }

func gitxBranch(j *job) string { return gitx.At(j.t.Project).Branch(j.c) }

// Plan is what `run` would do and every reason it may not: shared by plan and run, so they cannot disagree.
type Plan struct {
	TicketID        string      `json:"ticket_id"`
	Stage           string      `json:"stage"`
	Branch          string      `json:"branch"`
	Into            string      `json:"into"`
	Risk            string      `json:"risk"`
	Mode            string      `json:"mode"`
	Method          string      `json:"method"`
	ApprovedCommit  *string     `json:"approved_commit"`
	BranchCommit    string      `json:"branch_commit"`
	ApprovalValid   bool        `json:"approval_valid"`
	ComparedWith    string      `json:"compared_with"`
	MainCommit      *string     `json:"main_commit"`
	BehindMain      bool        `json:"behind_main"`
	PullRequest     *string     `json:"pull_request"`
	ExceptionExpiry []string    `json:"exception_expired,omitzero"`
	RecordCommit    bool        `json:"record_commit"`
	MergeRetry      *RetryShown `json:"merge_retry,omitzero"`
	ApprovalVoid    bool        `json:"approval_void,omitzero"`
	Jira            *string     `json:"jira"`
	SharedMainAhead *int        `json:"shared_main_ahead,omitzero"`
	// PullRequestReview is the last reading of people's reviews on the open pull request when they asked for changes
	// (status CHANGES_REQUESTED); LandedBefore, each earlier landing a person sent back (this one lands again).
	PullRequestReview *PullRequestReview `json:"pull_request_review,omitzero"`
	LandedBefore      []Landing          `json:"landed_before,omitzero"`
	Would             []string           `json:"would"`
	Allowed           bool               `json:"allowed"`
	Refusals          []string           `json:"refusals"`

	expired string // the first lapsed exception's expiry, for the words
}

// RetryShown is the part of a stopped merge a plan shows.
type RetryShown struct {
	Tests    []string `json:"tests"`
	At       string   `json:"at"`
	Stops    int      `json:"stops"`
	Findings string   `json:"findings"`
}

// Words is the plan for a person.
func (p *Plan) Words() string {
	var b strings.Builder
	if p.Allowed {
		fmt.Fprintf(&b, "%s can be merged into %s (%s, %s). It would:\n", p.TicketID, p.Into, p.Method, p.Mode)
	} else {
		fmt.Fprintf(&b, "%s cannot be merged now:\n", p.TicketID)
		for _, r := range p.Refusals {
			b.WriteString("- " + r + "\n")
		}
		b.WriteString("Once it can, the merge would:\n")
	}
	for _, w := range p.Would {
		b.WriteString("- " + w + "\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

var tiers = []string{"High", "Medium", "Low"}

func (j *job) mayMerge(risk string) bool {
	switch risk {
	case "Low":
		return j.cfg.Merge.Auto.Low
	case "Medium":
		return j.cfg.Merge.Auto.Medium
	}
	return j.cfg.Merge.Auto.High
}

// expiredExceptions is the security exceptions on the approving round whose expiry has passed (review's rule: one
// holds through its expiry day, UTC). Only the latest for each finding counts.
func (j *job) expiredExceptions() (ids []string, firstExpiry string) {
	latest := map[string]record.V{}
	var order []string
	for _, e := range j.decision.Get("exceptions").Objects() {
		key := e.Get("round").Text() + "/" + e.Get("seat").Text() + "/" + e.Get("index").Text()
		if _, seen := latest[key]; !seen {
			order = append(order, key)
		}
		latest[key] = e
	}
	today := j.c.Now().UTC().Format(time.DateOnly)
	for _, key := range order {
		e := latest[key]
		if !e.Get("expires").Truthy() {
			continue
		}
		expires := e.Get("expires").Text()
		if day, err := time.Parse(time.DateOnly, expires); err != nil || day.Format(time.DateOnly) < today {
			ids = append(ids, key)
			if firstExpiry == "" {
				firstExpiry = expires
			}
		}
	}
	return ids, firstExpiry
}

// recordHolds reports whether the branch's tip is this station's change record commit on top of the approved or
// brought-up-to-date commit.
func (j *job) recordHolds(head string) bool {
	if j.cell.ChangeRecord == nil {
		return false
	}
	revalidated := ""
	if r := j.cell.Revalidated; r != nil {
		revalidated = r.Head
	}
	return record.Holds(j.c, j.work, j.cell.ChangeRecord, head, j.approved(), revalidated)
}

// recordOnBranch reports whether a record commit this station made is already in the branch's history.
func (j *job) recordOnBranch() (*record.Entry, bool) {
	e := j.cell.ChangeRecord
	if e == nil || e.Commit == nil || !commitRE.MatchString(*e.Commit) {
		return nil, false
	}
	return e, has(j.c, j.work, "merge-base", "--is-ancestor", *e.Commit, "HEAD")
}

func (j *job) survey(byPerson, retry bool) *Plan {
	stage := string(j.cell.Stage)
	head := j.head()
	risk := work_Risk(j)
	main := intoBranch(j.c, j.t.Project, j.cfg)
	mainHead, comparedWith := j.mainTip(main)
	approved := j.approved()
	p := &Plan{TicketID: j.t.ID, Stage: stage, Branch: j.branch, Into: main, Risk: risk, Mode: "manual", Method: j.method,
		BranchCommit: head, ApprovalValid: approved != "" && approved == head, ComparedWith: comparedWith,
		BehindMain:  mainHead != "" && !has(j.c, j.work, "merge-base", "--is-ancestor", mainHead, "HEAD"),
		PullRequest: strp(j.info.Get("pull_request").S()), Jira: strp(j.jira), MainCommit: strp(mainHead), Refusals: []string{}}
	if j.auto {
		p.Mode = "auto"
	}
	if s, ok := j.decision.Get("head").Str(); ok {
		p.ApprovedCommit = &s
	}
	refuse := func(s string) { p.Refusals = append(p.Refusals, s) }
	current := stage == "approved" || stage == "pr-open"
	switch {
	case stage == "merged":
		refuse("This ticket is already merged.")
	case !current:
		refuse(fmt.Sprintf("The ticket's stage is '%s'. Only an approved ticket can be merged.", stage))
	}
	approvedOutcome := j.decision.Get("outcome").S() == "APPROVED"
	if !approvedOutcome {
		refuse("There is no approval on record for this ticket (review/decision.json).")
	} else if j.decision.Get("human_approval_required").Truthy() && !j.decision.Get("human_approval").Truthy() {
		refuse("The review requires a person's approval and none is recorded.")
	}
	if lapsed, expiry := j.expiredExceptions(); len(lapsed) > 0 && current && approvedOutcome {
		p.ExceptionExpiry, p.expired = lapsed, expiry
		refuse(fmt.Sprintf("The security exception for %s expired on %s, so the security veto stands again and nothing is merged. A person decides: "+
			"record a new exception (except), or carry it on so the builder fixes the finding (mach decide do %s carry-on).", strings.Join(lapsed, ", "), expiry, j.t.ID))
	}
	var revalidated Revalidated
	if j.cell.Revalidated != nil {
		revalidated = *j.cell.Revalidated
	}
	p.RecordCommit = j.recordHolds(head)
	pending := j.retryPending()
	if pending != nil {
		p.MergeRetry = &RetryShown{Tests: pending.Tests, At: pending.At, Stops: pending.Stops, Findings: pending.Findings}
		if !retry {
			refuse(fmt.Sprintf("The last merge stopped because tests outside this ticket's files failed twice (%s). It waits for a person: "+
				"mach decide do %s retry-merge runs the merge again.", strings.Join(first(pending.Tests, 3), ", "), j.t.ID))
		}
	}
	if current && !p.ApprovalValid && revalidated.Head != head && !p.RecordCommit && pending == nil {
		p.ApprovalVoid = true
		refuse(fmt.Sprintf("The approval was for commit %s, but the branch is now at %s: something was added after review. The approval no longer "+
			"holds; the ticket must be verified and reviewed again.", short(approved, 10), short(head, 10)))
	}
	if j.despite && !byPerson {
		refuse(fmt.Sprintf("--despite-review is a person's decision: run it with --by-person (/mach decide %s does).", j.t.ID))
	}
	if retry && !byPerson {
		refuse("--retry is a person's decision: run it with --by-person (mach decide do retry-merge does).")
	}
	if retry && pending == nil {
		refuse("There is no stopped merge to try again: the last merge did not stop for tests outside this ticket, or the branch changed since.")
	}
	switch {
	case !byPerson && !j.auto:
		refuse("Merging is set to manual in .factory/config.json (merge.mode), so a person merges this ticket. A person may run this with --by-person.")
	case !byPerson && !j.mayMerge(risk):
		refuse(fmt.Sprintf("%s-risk tickets are merged by a person in this project (merge.auto.%s is false). A person may run this with --by-person.",
			risk, strings.ToLower(risk)))
	}
	if gitxBranch(j) != main {
		refuse(fmt.Sprintf("The project's own folder is not on %s. Switch it to %s before merging.", main, main))
	}
	if stray := dirty(j.c, j.t.Project); len(stray) > 0 && j.method == "local" {
		refuse(fmt.Sprintf("The project's own folder has uncommitted changes (%s). Commit or remove them before merging into it.", strings.Join(first(stray, 5), ", ")))
	}
	if len(dirty(j.c, j.work)) > 0 {
		refuse("The ticket's checkout has uncommitted changes. Everything in an approved ticket is committed; look at what changed.")
	}
	if j.records.Problem != "" {
		refuse(j.records.Problem)
	}
	if j.jiraProblem != "" {
		refuse(j.jiraProblem)
	}
	origin := hasOrigin(j.c, j.t.Project)
	if j.method == "local" && origin {
		ahead := j.sharedAhead(main)
		if ahead >= 0 {
			p.SharedMainAhead = &ahead
		}
		if ahead > 0 {
			refuse(fmt.Sprintf("The shared main (origin/%s) has %d commit%s this checkout's %s does not have yet. Pull %s, then merge again. Nothing was merged.",
				main, ahead, plural(ahead, "", "s"), main, main))
		}
	}
	if j.method == "pr" {
		if out(j.c, j.t.Project, "remote", "get-url", "origin") == "" {
			refuse("merge.method is 'pr' but the repository has no 'origin' remote.")
		}
		if !ghInstalled(j) {
			refuse("merge.method is 'pr' but the gh tool is not installed.")
		}
	}
	switch {
	case comparedWith != main:
		p.Would = append(p.Would, fmt.Sprintf("fetch %s from origin and make every check below against origin/%s (this plan reads it as last fetched)", main, main))
	case origin:
		p.Would = append(p.Would, fmt.Sprintf("fetch %s from origin and merge only if this checkout's %s already holds everything on origin/%s", main, main, main))
	}
	if p.BehindMain {
		p.Would = append(p.Would, fmt.Sprintf("bring %s up to date with %s and rerun the test suite", j.branch, main))
		if j.cfg.Merge.RevalidateOverlap {
			p.Would = append(p.Would, fmt.Sprintf("check what landed on %s since approval: a file this ticket also changed, or a shipped rule this "+
				"ticket's spec relies on that a landed slice changed, sends it back to be verified and reviewed again", main))
		}
	}
	if _, on := j.recordOnBranch(); j.records.Enabled && !on {
		p.Would = append(p.Would, fmt.Sprintf("add the change record (in %s/) to %s as a commit of its own", j.records.Dir, j.branch))
	}
	if j.method == "local" {
		p.Would = append(p.Would, fmt.Sprintf("merge %s into %s with a merge commit", j.branch, main))
	} else {
		last := "leave the pull request for a person to merge"
		if j.auto || byPerson {
			last = "read people's reviews on the pull request, and merge it at the approved commit unless a person asked for changes"
			if j.despite {
				last = "merge the pull request at the approved commit, even if a person's review on it asks for changes"
			}
		}
		if j.auto && !byPerson && j.cfg.Merge.PR.WaitForReview {
			last = "merge the pull request at the approved commit once a person approved it on GitHub and nobody asks for changes (merge.pr.wait_for_review)"
		}
		opened := "open a pull request into " + main
		if url := j.info.Get("pull_request").S(); url != "" {
			opened = "use the pull request already open (" + url + ")"
		} else if e := j.earlierLanding(); e != nil {
			opened = "open a new pull request into " + main + " that follows the earlier one this ticket landed through"
		}
		p.Would = append(p.Would, "push "+j.branch, opened, last)
	}
	p.PullRequestReview, p.LandedBefore = j.cell.PullRequestReview, j.cell.LandedBefore
	p.Allowed = len(p.Refusals) == 0
	return p
}

func ghInstalled(j *job) bool {
	_, err := exec.LookPath("gh")
	return err == nil
}

func work_Risk(j *job) string {
	if r := j.info.Get("risk").S(); slices.Contains(tiers, r) {
		return r
	}
	return "High"
}

func strp(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
