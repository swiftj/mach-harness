package issues

import (
	"errors"
	"os"
	"strings"

	"mach/internal/cli"
	"mach/internal/issues/rules"
	"mach/internal/refusal"
)

// The Factory's writes on product issues: a status on a slice's issue, a claim and its signs of life, and the epic's
// current view. Each answer says done, already_done, pending (GitHub did not answer: the caller retries, and nothing
// may start), skipped or refused (the issue is not what it was), with a kind; gh's own words are never relayed.
// 0.38.1 told these apart by exit code (3 already done, 4 pending); in mach they are the answer's status.

// onOrigin refuses a repository that is not the project's origin repository. It is checked before anything is
// written, against the remote first and GitHub's own name for it after.
func (t *Tracker) onOrigin(repository, what string) error {
	if !rules.IsRepository(repository) {
		return refusal.New("bad-repository", "Name the repository as OWNER/REPO (--repository).").Then("Give the origin remote's repository.")
	}
	if remote := t.OriginRepository(); remote != "" && !strings.EqualFold(remote, repository) {
		return refusal.Newf("not-origin", "%s is not this project's origin repository (%s). %s is written only there.", repository, remote, what).
			Then("Name the origin remote's repository.")
	}
	return nil
}

func notOrigin(repository, named, what string) error {
	return refusal.Newf("not-origin", "%s is not this project's origin repository (%s). %s is written only there.", repository, named, what).
		Then("Name the origin remote's repository.")
}

// SliceStatus is one status write on a slice's own issue.
type SliceStatus struct {
	Issue         int64    `json:"issue"`
	Moment        string   `json:"moment"`
	Key           string   `json:"key"`
	Repository    string   `json:"repository,omitzero"`
	LabelsAdded   []string `json:"labels_added"`
	LabelsRemoved []string `json:"labels_removed"`
	Comment       string   `json:"comment"` // off, not_posted, posted or already_present
	Closed        bool     `json:"closed"`
	Status        string   `json:"status"` // done, already_done or pending
	Kind          string   `json:"kind"`
}

func (s *Station) runSliceStatus(c *cli.Call, t *Tracker, f *flags) (any, error) {
	n, err := issueNumber(c.Arg(0))
	if err != nil {
		return nil, err
	}
	if _, ok := rules.SliceMoments[f.moment]; !ok {
		return nil, cli.Usagef("--moment is building, question, shipped, blocked or changed")
	}
	var question *string
	if f.moment == "question" {
		if f.questionFile == "" {
			return nil, refusal.New("no-question", "The question moment needs --question-file.").Then("Write the question to a file and name it.")
		}
		data, err := os.ReadFile(f.questionFile)
		if err != nil {
			return nil, refusal.New("no-question", "The question file could not be read.").Then("Check the file and run it again.")
		}
		q := rules.Cut(string(data), 20000)
		question = &q
	}
	return t.SliceStatus(n, f.repository, f.moment, f.refs, f.nonce, question)
}

// SliceStatus writes one status on a slice's own issue: labels, a comment from a fixed template with its hidden
// marker, and, when it ships, closing the issue. A comment whose outcome was lost is found again by its marker, never
// posted twice. tickets.github.status_comments false stops the comment, never the labels or the close.
func (t *Tracker) SliceStatus(number int64, repository, moment string, refs []string, nonce string, question *string) (SliceStatus, error) {
	if !rules.IsNonce(nonce) {
		return SliceStatus{}, refusal.New("bad-nonce", "A status write needs the intake ledger's nonce (--nonce, 32 hexadecimal characters); it was missing or malformed.").
			Then("Pass the ledger's nonce.")
	}
	written, err := rules.StatusCommentFor(moment, unique(refs), nonce, question)
	if err != nil {
		return SliceStatus{}, refusal.Newf("bad-refs", "The references do not fit the %s status: %v.", moment, err).Then("Name the slice and its revision, such as SLICE-001@r2.")
	}
	labels := rules.SliceMoments[moment]
	result := SliceStatus{Issue: number, Moment: moment, Key: written.Key, LabelsAdded: []string{}, LabelsRemoved: []string{}, Comment: "off", Status: "pending"}
	answer := func(status, kind string) (SliceStatus, error) {
		result.Status, result.Kind = status, kind
		return result, nil
	}
	if err := t.onOrigin(repository, "Status"); err != nil {
		return SliceStatus{}, err
	}
	named, failure := t.here()
	if named == "" {
		return answer("pending", failure.KindOf())
	}
	if named != repository {
		return SliceStatus{}, notOrigin(repository, named, "Status")
	}
	result.Repository = named
	err = func() error {
		here, labelsNow, err := t.issueHereWithLabels(named, number)
		if err != nil {
			return err
		}
		if !here {
			result.Kind = "moved" // the issue has moved to another repository: nothing is written
			return errMoved
		}
		if rules.IsProposalLabels(labelsNow) {
			result.Kind = "proposed" // taken back to a proposal: the Factory writes no label or comment on it
			return errProposed
		}
		for _, label := range labels.Add {
			edit := []string{"issue", "edit", itoa64(number), "--repo", named, "--add-label", label}
			if _, err := t.gh(edit...); err != nil {
				if kindOf(err) != "not_found" {
					return err
				}
				spec := rules.ProductLabels[label] // created only when missing, only for MACH's own names, never with --force
				if _, err := t.gh("label", "create", label, "--repo", named, "--color", spec.Color, "--description", spec.Description); err != nil {
					return err
				}
				if _, err := t.gh(edit...); err != nil {
					return err
				}
			}
			result.LabelsAdded = append(result.LabelsAdded, label)
		}
		for _, label := range labels.Remove {
			if _, err := t.gh("issue", "edit", itoa64(number), "--repo", named, "--remove-label", label); err != nil {
				if kindOf(err) != "not_found" { // a label that does not exist is already absent
					return err
				}
				continue
			}
			result.LabelsRemoved = append(result.LabelsRemoved, label)
		}
		if t.statusComments() {
			out, err := t.gh("issue", "view", itoa64(number), "--repo", named, "--json", "comments")
			if err != nil {
				return err
			}
			view, _ := rules.ParseRaw([]byte(out))
			if rules.Kind(view["comments"]) != '[' {
				return &ghFailed{"other"}
			}
			var bodies []string
			for _, item := range view.Arr("comments") {
				bodies = append(bodies, rules.Object(item).S("body"))
			}
			if rules.HasMarker(bodies, written.Key) {
				result.Comment = "already_present"
			} else {
				result.Comment = "not_posted"
				if err := t.postComment(named, number, written.Body); err != nil {
					return err
				}
				result.Comment = "posted"
			}
		}
		if labels.Close {
			if _, err := t.gh("issue", "close", itoa64(number), "--repo", named); err != nil {
				return err
			}
			result.Closed = true
		}
		return nil
	}()
	switch {
	case errors.Is(err, errMoved):
		return answer("pending", "moved")
	case errors.Is(err, errProposed):
		return answer("refused", "proposed")
	case err != nil:
		return answer("pending", kindOf(err))
	case result.Comment == "already_present":
		return answer("already_done", "")
	}
	return answer("done", "")
}

var (
	errMoved    = errors.New("moved")
	errProposed = errors.New("proposed")
)

// proposedAgain is why nothing is claimed on a slice's issue that product took back to a proposal (0.53.0).
func proposedAgain(number int64) string {
	return "Issue #" + itoa64(number) + " is a proposal again: product took it back to refine it, so the Factory does not build it. " +
		"It is built once product marks it ready again in Product Studio."
}

// ClaimHolderView names the claim that holds a slice.
type ClaimHolderView struct {
	Login     string `json:"login"`
	At        string `json:"at"`
	ActiveAt  string `json:"active_at"`
	CommentID *int64 `json:"comment_id"`
	Revision  int    `json:"revision"`
}

func holderView(c *rules.Claim) *ClaimHolderView {
	return &ClaimHolderView{Login: c.Login, At: c.At, ActiveAt: c.ActiveAt, CommentID: c.CommentID, Revision: c.Revision}
}

// OwnClaim names this Factory's own claim comment.
type OwnClaim struct {
	Login     string `json:"login"`
	At        string `json:"at"`
	CommentID *int64 `json:"comment_id"`
}

// PullRequest is an open pull request from a slice's branch.
type PullRequest struct {
	Number int64  `json:"number"`
	URL    string `json:"url"`
	Login  string `json:"login"`
	Branch string `json:"branch"`
}

// SliceClaim is what a claim on a slice's issue came to.
type SliceClaim struct {
	Issue         int64            `json:"issue"`
	SliceID       string           `json:"slice_id"`
	Revision      int              `json:"revision"`
	Status        string           `json:"status"` // won, lost, refused, done, already_done or pending
	Kind          string           `json:"kind"`
	Claim         *OwnClaim        `json:"claim"`
	Holder        *ClaimHolderView `json:"holder"`
	Withdrawn     bool             `json:"withdrawn"`
	Reason        string           `json:"reason"`
	StaleHolder   *ClaimHolderView `json:"stale_holder,omitzero"`
	TakenOverFrom *ClaimHolderView `json:"taken_over_from,omitzero"`
	PullRequests  []PullRequest    `json:"pull_requests,omitzero"`
}

// ClaimRequest is a claim to make, or (Withdraw) to withdraw.
type ClaimRequest struct {
	Repository, SliceID, Token string
	Revision                   int
	Withdraw                   string // "lost" or "stopped": withdraw the claim CommentID
	CommentID                  int64
	StaleBefore                string
	BranchActiveAt             string
	TakeOver                   bool
}

func (s *Station) runSliceClaim(c *cli.Call, t *Tracker, f *flags) (any, error) {
	n, err := issueNumber(c.Arg(0))
	if err != nil {
		return nil, err
	}
	if f.withdraw != "" {
		if _, ok := rules.ClaimWithdrawnWhy[f.withdraw]; !ok {
			return nil, cli.Usagef("--withdraw is lost or stopped")
		}
	}
	return t.SliceClaim(n, ClaimRequest{Repository: f.repository, SliceID: f.sliceID, Token: f.token, Revision: f.revision, Withdraw: f.withdraw,
		CommentID: f.commentID, StaleBefore: f.staleBefore, BranchActiveAt: f.branchActiveAt, TakeOver: f.takeOver})
}

// SliceClaim claims slice issue number for this Factory: it reads the issue again, posts a claim in the fixed
// template unless this Factory's claim is already there, reads the comments again, and wins only when this Factory's
// claim is the earliest that counts for this revision. A Factory that loses withdraws its own claim and is told who
// holds the slice; when another Factory already holds it, nothing is posted. Claims are posted whatever
// status_comments says: the claim is how Factories keep out of each other's way, not a status note.
func (t *Tracker) SliceClaim(number int64, r ClaimRequest) (SliceClaim, error) {
	mine, err := rules.ClaimComment(r.SliceID, r.Revision, r.Token, false)
	if err != nil {
		return SliceClaim{}, refusal.Newf("bad-claim", "The claim cannot be written: %v.", err).Then("Pass the slice, its revision and this Factory's token.")
	}
	takeoverBody, _ := rules.ClaimComment(r.SliceID, r.Revision, r.Token, true)
	if r.Withdraw != "" && r.CommentID == 0 {
		return SliceClaim{}, refusal.New("bad-claim", "A withdrawal names the claim comment (--comment-id).").Then("Pass the claim's comment ID.")
	}
	if err := t.onOrigin(r.Repository, "A claim"); err != nil {
		return SliceClaim{}, err
	}
	result := SliceClaim{Issue: number, SliceID: r.SliceID, Revision: r.Revision, Status: "pending"}
	answer := func(status, kind, reason string) (SliceClaim, error) {
		result.Status, result.Kind, result.Reason = status, kind, reason
		return result, nil
	}
	named, failure := t.here()
	if named == "" {
		return answer("pending", failure.KindOf(), "")
	}
	if named != r.Repository {
		return SliceClaim{}, notOrigin(r.Repository, named, "A claim")
	}
	readClaims := func() ([]rules.Comment, []rules.Claim, error) {
		out, err := t.gh(t.api("repos/"+named+"/issues/"+itoa64(number)+"/comments?per_page=100", commentsJQ, true)...)
		if err != nil {
			return nil, nil, err
		}
		comments := rules.IssueComments(rules.RawLines(out))
		return comments, rules.Claims(comments), nil
	}
	out, err := func() (SliceClaim, error) {
		here, err := t.issueIsHere(named, number)
		if err != nil {
			return SliceClaim{}, err
		}
		if !here {
			return answer("refused", "moved", "Issue #"+itoa64(number)+" has moved to another repository.")
		}
		if r.Withdraw != "" {
			comments, _, err := readClaims()
			if err != nil {
				return SliceClaim{}, err
			}
			withdrawn, _ := rules.ClaimWithdrawnComment(r.SliceID, r.Revision, r.Token, r.Withdraw)
			var target *rules.Comment
			for i := range comments {
				if comments[i].CommentID != nil && *comments[i].CommentID == r.CommentID {
					target = &comments[i]
					break
				}
			}
			if target == nil {
				return answer("done", "", "The claim is no longer on the issue.")
			}
			if rules.ClaimWithdrawnRE.MatchString(target.Body) && strings.Contains(target.Body, "factory="+r.Token+" ") {
				result.Withdrawn = true
				return answer("already_done", "", "")
			}
			if target.Body != mine && target.Body != takeoverBody {
				return answer("refused", "not_ours", "That comment is not this Factory's claim on this slice revision; nothing was changed.")
			}
			if err := t.patchComment(named, r.CommentID, withdrawn); err != nil {
				return SliceClaim{}, err
			}
			result.Withdrawn = true
			return answer("done", "", "")
		}
		issue, failure := t.readIssue(named, number)
		if issue == nil {
			return answer("pending", failure.KindOf(), "")
		}
		if !issue.Open() || !issue.HasLabel(rules.SliceLabel) {
			return answer("refused", "not_open", "Issue #"+itoa64(number)+" is no longer an open slice issue.")
		}
		if issue.IsProposal() {
			return answer("refused", "proposed", proposedAgain(number))
		}
		if parsed := rules.ParseSliceBody(issue.Body); parsed == nil || parsed.SliceID != r.SliceID || parsed.Revision != r.Revision {
			return answer("refused", "changed", "Issue #"+itoa64(number)+" no longer holds "+r.SliceID+" revision "+itoa(r.Revision)+" as it was taken in.")
		}
		building := issue.HasLabel(rules.BuildingLabel)
		counts := t.roleCounter(named)
		holder := func(found []rules.Claim, stale, active, own string) (*rules.Claim, error) {
			return rules.ClaimHolder(found, r.SliceID, r.Revision, building, counts, stale, active, own)
		}
		lose := func(first *rules.Claim, found []rules.Claim) (SliceClaim, error) {
			result.Holder = holderView(first)
			var own []rules.Claim
			for _, c := range found {
				if c.Token == r.Token && c.Revision == r.Revision && c.CommentID != nil {
					own = append(own, c)
				}
			}
			if len(own) > 0 {
				result.Claim = &OwnClaim{Login: own[0].Login, At: own[0].At, CommentID: own[0].CommentID}
			}
			result.Withdrawn = len(own) == 0
			for _, c := range own {
				body, _ := rules.ClaimWithdrawnComment(r.SliceID, r.Revision, r.Token, "lost")
				result.Withdrawn = t.patchComment(named, *c.CommentID, body) == nil
			}
			return answer("lost", "", "")
		}
		_, found, err := readClaims()
		if err != nil {
			return SliceClaim{}, err
		}
		first, err := holder(found, r.StaleBefore, r.BranchActiveAt, r.Token)
		if err != nil {
			return SliceClaim{}, err
		}
		quiet, err := holder(found, "", "", "") // ignoring staleness
		if err != nil {
			return SliceClaim{}, err
		}
		if first == nil && quiet != nil && quiet.Token != r.Token { // a stale claim: it holds nothing any more
			result.StaleHolder = holderView(quiet)
		}
		takingOver := r.TakeOver && first != nil && first.Token != r.Token
		if first != nil && first.Token != r.Token && !takingOver {
			return lose(first, found) // another Factory holds it already: nothing is posted
		}
		if takingOver {
			result.TakenOverFrom = holderView(first)
		}
		if first == nil || first.Revision != r.Revision || first.Token != r.Token {
			// free; held by this Factory's own claim on an earlier revision; or taken over on a person's word
			body := mine
			if takingOver {
				body = takeoverBody
			}
			if err := t.postComment(named, number, body); err != nil {
				return SliceClaim{}, err
			}
			if _, found, err = readClaims(); err != nil {
				return SliceClaim{}, err
			}
			if first, err = holder(found, r.StaleBefore, r.BranchActiveAt, r.Token); err != nil {
				return SliceClaim{}, err
			}
		}
		var own []rules.Claim
		for _, c := range found {
			if c.Token == r.Token && c.Revision == r.Revision {
				own = append(own, c)
			}
		}
		if len(own) > 0 {
			result.Claim = &OwnClaim{Login: own[0].Login, At: own[0].At, CommentID: own[0].CommentID}
		}
		if first != nil && first.Token == r.Token && first.Revision == r.Revision {
			result.Holder = holderView(first)
			result.PullRequests = t.openPullRequests(named, number)
			return answer("won", "", "")
		}
		if first == nil || first.Token == r.Token {
			if len(own) == 0 { // posted, and not yet listed: nothing may start until the claim can be read back
				return answer("pending", "not_listed", "The claim was posted and could not be read back yet.")
			}
			return answer("refused", "no_role", "The account "+own[0].Login+" does not have the triage, write, maintain or admin role, so its claim does not count.")
		}
		return lose(first, found)
	}()
	if err != nil {
		return answer("pending", kindOf(err), "")
	}
	return out, nil
}

// roleCounter asks GitHub, once per account, whether its role counts; a failed read ends the judgement.
func (t *Tracker) roleCounter(repository string) func(string) (bool, error) {
	roles := map[string]bool{}
	return func(login string) (bool, error) {
		if counts, ok := roles[login]; ok {
			return counts, nil
		}
		answer, failed := t.readPermission(repository, login)
		if failed != nil {
			return false, &ghFailed{failed.Kind}
		}
		roles[login] = rules.RoleCounts(answer)
		return roles[login], nil
	}
}

// openPullRequests are open pull requests from the slice's branches (feature/<issue>, and feature/<issue>-<name> of a
// Factory that took it over): another Factory's copy may be waiting for review. Information only.
func (t *Tracker) openPullRequests(repository string, number int64) []PullRequest {
	found := []PullRequest{}
	out, err := t.gh("pr", "list", "--repo", repository, "--state", "open", "--limit", "200", "--json", "number,url,author,headRefName")
	if err != nil {
		return found
	}
	branch := "feature/" + itoa64(number)
	for _, v := range rules.Array([]byte(out)) {
		item := rules.Object(v)
		n, ok := item.Int("number")
		head, hasHead := item.Str("headRefName")
		if !ok || !rules.IsIssueNumber(n) || hasHead && head != branch && !strings.HasPrefix(head, branch+"-") {
			continue
		}
		found = append(found, PullRequest{Number: n, URL: item.S("url"), Login: item.Obj("author").S("login"), Branch: head})
	}
	return found
}

// SliceAlive is what a sign of life came to.
type SliceAlive struct {
	Issue         int64  `json:"issue"`
	SliceID       string `json:"slice_id"`
	Revision      int    `json:"revision"`
	Status        string `json:"status"` // done, skipped, refused or pending
	Kind          string `json:"kind"`
	Posted        bool   `json:"posted"`
	MovedAt       string `json:"moved_at"`
	ActiveAt      string `json:"active_at"`
	AlivePostedAt string `json:"alive_posted_at"`
}

// AliveRequest is a sign of life to post when it is due.
type AliveRequest struct {
	Repository, SliceID, Token string
	Revision                   int
	MovedAt, DueBefore         string
	StaleBefore                string
	BranchActiveAt             string
}

func (s *Station) runSliceAlive(c *cli.Call, t *Tracker, f *flags) (any, error) {
	n, err := issueNumber(c.Arg(0))
	if err != nil {
		return nil, err
	}
	return t.SliceAlive(n, AliveRequest{Repository: f.repository, SliceID: f.sliceID, Token: f.token, Revision: f.revision, MovedAt: f.movedAt,
		DueBefore: f.dueBefore, StaleBefore: f.staleBefore, BranchActiveAt: f.branchActiveAt})
}

// SliceAlive posts a sign of life for this Factory's claim, so a slow build keeps it. Nothing is posted unless the
// claim holds the slice by the same rule every Factory uses (its own staleness included, so a stale claim is never
// revived), its last activity and its last sign of life are before DueBefore, and MovedAt is later than that activity.
func (t *Tracker) SliceAlive(number int64, r AliveRequest) (SliceAlive, error) {
	body, err := rules.AliveComment(r.SliceID, r.Revision, r.Token, r.MovedAt)
	if err != nil {
		return SliceAlive{}, refusal.Newf("bad-claim", "The sign of life cannot be written: %v.", err).Then("Pass the slice, its revision, this Factory's token and --moved-at.")
	}
	for name, value := range map[string]string{"due-before": r.DueBefore, "stale-before": r.StaleBefore, "branch-active-at": r.BranchActiveAt} {
		if (value != "" || name == "due-before") && !rules.AliveTimeRE.MatchString(value) {
			return SliceAlive{}, refusal.Newf("bad-time", "--%s is a UTC time (YYYY-MM-DDTHH:MM:SSZ).", name).Then("Give it in that form.")
		}
	}
	if err := t.onOrigin(r.Repository, "A sign of life"); err != nil {
		return SliceAlive{}, err
	}
	result := SliceAlive{Issue: number, SliceID: r.SliceID, Revision: r.Revision, Status: "pending", MovedAt: r.MovedAt}
	answer := func(status, kind string) (SliceAlive, error) {
		result.Status, result.Kind = status, kind
		return result, nil
	}
	named, failure := t.here()
	if named == "" {
		return answer("pending", failure.KindOf())
	}
	if named != r.Repository {
		return SliceAlive{}, notOrigin(r.Repository, named, "A sign of life")
	}
	out, err := func() (SliceAlive, error) {
		here, err := t.issueIsHere(named, number)
		if err != nil {
			return SliceAlive{}, err
		}
		if !here {
			return answer("refused", "moved")
		}
		issue, failure := t.readIssue(named, number)
		if issue == nil {
			return answer("pending", failure.KindOf())
		}
		if !issue.Open() || !issue.HasLabel(rules.SliceLabel) {
			return answer("refused", "not_open")
		}
		if issue.IsProposal() {
			return answer("refused", "proposed")
		}
		if parsed := rules.ParseSliceBody(issue.Body); parsed == nil || parsed.SliceID != r.SliceID || parsed.Revision != r.Revision {
			return answer("refused", "changed")
		}
		text, err := t.gh(t.api("repos/"+named+"/issues/"+itoa64(number)+"/comments?per_page=100", commentsJQ, true)...)
		if err != nil {
			return SliceAlive{}, err
		}
		found := rules.Claims(rules.IssueComments(rules.RawLines(text)))
		// The same rule another Factory reads: this Factory's own claim is not exempt from going stale here.
		holder, err := rules.ClaimHolder(found, r.SliceID, r.Revision, issue.HasLabel(rules.BuildingLabel), t.roleCounter(named), r.StaleBefore, r.BranchActiveAt, "")
		if err != nil {
			return SliceAlive{}, err
		}
		if holder == nil || holder.Token != r.Token || holder.Revision != r.Revision {
			return answer("skipped", "not_held") // a stale or lost claim is not revived: nothing is posted
		}
		last := max(holder.ActiveAt, r.BranchActiveAt)
		result.ActiveAt, result.AlivePostedAt = last, holder.AlivePostedAt
		if last >= r.DueBefore || holder.AlivePostedAt >= r.DueBefore {
			return answer("skipped", "not_due")
		}
		if r.MovedAt <= last {
			return answer("skipped", "no_progress")
		}
		if err := t.postComment(named, number, body); err != nil {
			return SliceAlive{}, err
		}
		result.Posted = true
		return answer("done", "")
	}()
	if err != nil {
		return answer("pending", kindOf(err))
	}
	return out, nil
}

// EpicView is what writing an epic's current view came to.
type EpicView struct {
	Issue      int64  `json:"issue"`
	EpicID     string `json:"epic_id"`
	Commit     string `json:"commit"`
	Repository string `json:"repository,omitzero"`
	Comment    string `json:"comment"` // off, posted, replaced or already_present
	CommentID  *int64 `json:"comment_id,omitzero"`
	Status     string `json:"status"`
	Kind       string `json:"kind"`
}

func (s *Station) runEpicView(c *cli.Call, t *Tracker, f *flags) (any, error) {
	n, err := issueNumber(c.Arg(0))
	if err != nil {
		return nil, err
	}
	if !rules.EpicIDRE.MatchString(f.epicID) || !rules.CommitRE.MatchString(f.commit) {
		return nil, refusal.New("bad-epic", "Name the epic as EPIC-NNN (--epic-id) and the commit the view describes in full (--commit).").Then("Pass both.")
	}
	data, err := os.ReadFile(f.viewFile)
	if err != nil {
		return nil, refusal.New("no-view", "The view file could not be read.").Then("Check the file and run it again.")
	}
	return t.EpicView(n, f.repository, f.epicID, f.commit, rules.Cut(string(data), 200000))
}

// EpicView creates or replaces the Factory's one comment on an epic's issue holding the epic's current view. Its own
// comment is found by the template's marker and the account gh is signed in as, and edited in place; it is created
// only when there is none; no other comment is touched. The epic's issue must be one Product Studio wrote.
// tickets.github.status_comments false writes nothing.
func (t *Tracker) EpicView(number int64, repository, epicID, commit, view string) (EpicView, error) {
	if !rules.IsRepository(repository) {
		return EpicView{}, refusal.New("bad-repository", "Name the epic's repository as OWNER/REPO (--repository).").Then("Give the origin remote's repository.")
	}
	body, err := rules.EpicViewComment(epicID, commit, view, rules.IssueBodyLimit)
	if err != nil {
		return EpicView{}, refusal.Newf("bad-epic", "The view cannot be written: %v.", err).Then("Pass the epic's ID and the commit in full.")
	}
	result := EpicView{Issue: number, EpicID: epicID, Commit: commit, Comment: "off", Status: "pending"}
	answer := func(status, kind string) (EpicView, error) {
		result.Status, result.Kind = status, kind
		return result, nil
	}
	if !t.statusComments() {
		return answer("done", "")
	}
	if err := t.onOrigin(repository, "The view"); err != nil {
		return EpicView{}, err
	}
	named, failure := t.here()
	if named == "" {
		return answer("pending", failure.KindOf())
	}
	if named != repository {
		return EpicView{}, notOrigin(repository, named, "The view")
	}
	result.Repository = named
	out, err := func() (EpicView, error) {
		here, err := t.issueIsHere(named, number)
		if err != nil {
			return EpicView{}, err
		}
		if !here {
			return answer("pending", "moved")
		}
		epic := t.readEpic(named, number)
		if epic.Problem != "" {
			if epic.Transient {
				return answer("pending", "network")
			}
			return answer("pending", "refused")
		}
		if *epic.EpicID != epicID {
			return answer("pending", "refused") // the issue is another epic's: nothing is written
		}
		me, err := t.gh(append(append([]string{"api"}, ghAPIHeaders...), "user", "--jq", "{login}")...)
		if err != nil {
			return EpicView{}, err
		}
		who, _ := rules.ParseRaw([]byte(me))
		login := who.S("login")
		if !rules.IsLogin(login) {
			return answer("pending", "other")
		}
		text, err := t.gh(t.api("repos/"+named+"/issues/"+itoa64(number)+"/comments?per_page=100", epicViewJQ, true)...)
		if err != nil {
			return EpicView{}, err
		}
		var mine []rules.Raw
		for _, item := range rules.RawLines(text) {
			_, ok := item.Int("comment_id")
			if m := rules.EpicViewMarker(item.S("body")); ok && item.S("login") == login && m != nil && m.EpicID == epicID {
				mine = append(mine, item)
			}
		}
		written := rules.EpicViewMarker(body)
		if len(mine) > 0 {
			id, _ := mine[0].Int("comment_id")
			result.CommentID = &id
			if *rules.EpicViewMarker(mine[0].S("body")) == *written {
				result.Comment = "already_present"
				return answer("already_done", "")
			}
			if err := t.patchComment(named, id, body); err != nil {
				return EpicView{}, err
			}
			result.Comment = "replaced"
			return answer("done", "")
		}
		if err := t.postComment(named, number, body); err != nil {
			return EpicView{}, err
		}
		result.Comment = "posted"
		return answer("done", "")
	}()
	if err != nil {
		return answer("pending", kindOf(err))
	}
	return out, nil
}

func toLower(s string) string { return strings.ToLower(s) }

// Assign sets who issue number is assigned to on the origin repository: done, or pending with the failure's kind
// (gh's own words are never relayed).
func (t *Tracker) Assign(number int, repository string, add, remove []string) (string, string, error) {
	args, err := rules.AssignArgs(repository, number, add, remove)
	if err != nil {
		return "", "", refusal.New("bad-assignment", "The assignment cannot be written: "+err.Error()+".").Then("Name the issue and GitHub logins.")
	}
	if err := t.onOrigin(repository, "An assignment"); err != nil {
		return "", "", err
	}
	if _, err := t.gh(args...); err != nil {
		return "pending", kindOf(err), nil
	}
	return "done", "", nil
}
