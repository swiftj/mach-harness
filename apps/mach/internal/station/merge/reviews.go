package merge

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"flag"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strings"

	"mach/internal/cli"
	"mach/internal/issues/rules"
	"mach/internal/proc"
	"mach/internal/refusal"
	"mach/internal/station/merge/record"
	"mach/internal/work"
)

// ---- people's reviews of a pull request (0.51.0) ----
//
// The merge station reads what people said on a ticket's pull request on GitHub: before it merges (a person's "changes
// requested" stops the merge), and for `mach merge reviews`, which the review station's send-back takes its findings
// from. Reviews by bots, and by the account that posted MACH's own findings review, are not a person's word here.
// Everything a reviewer wrote is outsiders' text: it is bounded, likely secrets are masked and mentions broken.

const (
	// findingsMark begins the review MACH posts with the approving round's findings (reviewBody).
	findingsMark       = "The MACH review panel approved commit"
	changesRequested   = "CHANGES_REQUESTED"
	approvedReview     = "APPROVED"
	reviewBodyLimit    = 2000
	maxReviewsShown    = 100
	maxCommentsShown   = 200
	reviewerNameLimit  = 60
	reviewCommentLimit = 1200
)

var prNumberOnlyRE = regexp.MustCompile(`^[0-9]{1,9}$`)

// Reviews is what people said on a pull request: `mach merge reviews` answers it.
type Reviews struct {
	PullRequest string    `json:"pull_request"`
	Decision    string    `json:"decision"` // CHANGES_REQUESTED, APPROVED or ""
	Reviews     []Review  `json:"reviews"`
	Comments    []Comment `json:"comments"`

	requestedBy []string // whose latest review asks for changes
	approvedBy  []string // whose latest review approves
}

// Review is one person's review of the pull request.
type Review struct {
	By    string `json:"by"`
	State string `json:"state"`
	Body  string `json:"body"`
	At    string `json:"at"`
}

// Comment is one of a person's comments on a line of the pull request.
type Comment struct {
	By   string `json:"by"`
	Path string `json:"path"`
	Line int    `json:"line"`
	Body string `json:"body"`
}

// Words is the reviews for a person.
func (r *Reviews) Words() string {
	var lines []string
	switch r.Decision {
	case changesRequested:
		lines = append(lines, fmt.Sprintf("%s asked for changes on %s.", names(r.requestedBy), r.PullRequest))
	case approvedReview:
		lines = append(lines, fmt.Sprintf("%s approved %s.", names(r.approvedBy), r.PullRequest))
	default:
		lines = append(lines, fmt.Sprintf("No person has approved or asked for changes on %s.", r.PullRequest))
	}
	for _, v := range r.Reviews {
		line := fmt.Sprintf("- %s, %s, %s", v.By, strings.ToLower(strings.ReplaceAll(v.State, "_", " ")), v.At)
		if b := strings.Join(strings.Fields(v.Body), " "); b != "" {
			line += ": " + b
		}
		lines = append(lines, line)
	}
	for _, c := range r.Comments {
		lines = append(lines, fmt.Sprintf("- %s on %s:%d: %s", c.By, c.Path, c.Line, strings.Join(strings.Fields(c.Body), " ")))
	}
	return strings.Join(lines, "\n")
}

// names is "alice", "alice and bob", "alice, bob and carol".
func names(people []string) string {
	switch len(people) {
	case 0:
		return "Nobody"
	case 1:
		return people[0]
	}
	return strings.Join(people[:len(people)-1], ", ") + " and " + people[len(people)-1]
}

// ghIn runs gh in the project's own folder, with a time limit. A hung or missing gh comes back as a failed result.
func ghIn(c *cli.Call, project string, stdin *string, args ...string) proc.Result {
	cmd := proc.Cmd{Argv: append([]string{"gh"}, args...), Dir: project, Env: c.Environ, Timeout: ghLimit}
	if stdin != nil {
		cmd.Stdin = strings.NewReader(*stdin)
	}
	res, err := proc.Run(c, cmd)
	if err != nil {
		return proc.Result{Code: 127, Stderr: "gh could not be started: " + err.Error()}
	}
	if res.TimedOut {
		res.Stderr = fmt.Sprintf("gh did not answer within %d seconds", int(ghLimit.Seconds()))
	}
	return res
}

// outsiders is a reviewer's text as MACH shows it: bounded, likely secrets masked, mentions and references broken.
func outsiders(s string, limit int, oneLine bool) string {
	text, _ := rules.BoundText(s, limit, oneLine)
	return record.Unlink(text)
}

func isBot(login, kind string) bool {
	return kind == "Bot" || strings.HasSuffix(strings.ToLower(login), "[bot]")
}

type ghReview struct {
	Author struct {
		Login string `json:"login"`
	} `json:"author"`
	State       string `json:"state"`
	Body        string `json:"body"`
	SubmittedAt string `json:"submittedAt"`
}

type ghLineComment struct {
	User struct {
		Login string `json:"login"`
		Type  string `json:"type"`
	} `json:"user"`
	Path         string `json:"path"`
	Line         *int   `json:"line"`
	OriginalLine *int   `json:"original_line"`
	Body         string `json:"body"`
}

// readReviews reads a pull request's reviews, and with lines its comments on lines, through gh. An error says why
// they could not be read.
func readReviews(c *cli.Call, project, address string, lines bool) (*Reviews, error) {
	view := ghIn(c, project, nil, "pr", "view", address, "--json", "reviews,url,state")
	if !view.OK() {
		return nil, errors.New(ghSaid(view, "gh pr view failed"))
	}
	var got struct {
		URL     string     `json:"url"`
		Reviews []ghReview `json:"reviews"`
	}
	if err := json.Unmarshal([]byte(view.Stdout), &got); err != nil {
		return nil, errors.New("gh's answer about the pull request could not be read")
	}
	r := &Reviews{PullRequest: address, Reviews: []Review{}, Comments: []Comment{}}
	if prURLRE.MatchString(got.URL) {
		r.PullRequest = got.URL
	}
	mach := map[string]bool{} // the account MACH posted its findings with
	for _, v := range got.Reviews {
		if strings.HasPrefix(strings.TrimSpace(v.Body), findingsMark) {
			mach[v.Author.Login] = true
		}
	}
	sort.SliceStable(got.Reviews, func(a, b int) bool { return got.Reviews[a].SubmittedAt < got.Reviews[b].SubmittedAt })
	latest := map[string]string{}
	var order []string
	for _, v := range got.Reviews {
		login := v.Author.Login
		if login == "" || mach[login] || isBot(login, "") {
			continue
		}
		by := inert(login, reviewerNameLimit)
		state := strings.ToUpper(v.State)
		if len(r.Reviews) < maxReviewsShown {
			r.Reviews = append(r.Reviews, Review{By: by, State: inert(state, 30), Body: outsiders(v.Body, reviewBodyLimit, false), At: inert(v.SubmittedAt, 40)})
		}
		if state == changesRequested || state == approvedReview {
			if _, seen := latest[by]; !seen {
				order = append(order, by)
			}
			latest[by] = state
		}
	}
	for _, by := range order {
		switch latest[by] {
		case changesRequested:
			r.requestedBy = append(r.requestedBy, by)
		case approvedReview:
			r.approvedBy = append(r.approvedBy, by)
		}
	}
	switch {
	case len(r.requestedBy) > 0:
		r.Decision = changesRequested
	case len(r.approvedBy) > 0:
		r.Decision = approvedReview
	}
	if !lines {
		return r, nil
	}
	m := prURLRE.FindStringSubmatch(r.PullRequest)
	if m == nil || !rules.IsRepository(m[1]) {
		return nil, errors.New("the pull request's repository and number could not be established, so its line comments were not read")
	}
	said := ghIn(c, project, nil, "api", "--paginate", fmt.Sprintf("repos/%s/pulls/%s/comments", m[1], m[2]))
	if !said.OK() {
		return nil, errors.New(ghSaid(said, "gh api failed"))
	}
	dec := jsontext.NewDecoder(strings.NewReader(said.Stdout))
	for { // --paginate gives one JSON list per page, one after another
		var page []ghLineComment
		if err := json.UnmarshalDecode(dec, &page); err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return nil, errors.New("gh's answer about the pull request's line comments could not be read")
		}
		for _, cm := range page {
			login := cm.User.Login
			if login == "" || mach[login] || isBot(login, cm.User.Type) || len(r.Comments) >= maxCommentsShown {
				continue
			}
			line := 0
			if cm.Line != nil {
				line = *cm.Line
			} else if cm.OriginalLine != nil {
				line = *cm.OriginalLine
			}
			path := ""
			if plainPath(cm.Path) {
				path = cm.Path
			}
			r.Comments = append(r.Comments, Comment{By: inert(login, reviewerNameLimit), Path: path, Line: max(line, 0),
				Body: outsiders(cm.Body, reviewCommentLimit, false)})
		}
	}
	return r, nil
}

// ReadReviews is people's reviews and line comments on a ticket's pull request: address, else the pull request on the
// ticket, else the one its last landing had before a person sent it back. It changes nothing, at any stage.
func ReadReviews(c *cli.Call, ticket, address string) (*Reviews, error) {
	t, err := work.Find(c, ticket)
	if err != nil {
		return nil, err
	}
	cell, err := t.Cell()
	if err != nil {
		return nil, err
	}
	if address == "" {
		address = cell.PullRequest
	}
	if address == "" && len(cell.LandedBefore) > 0 {
		address = cell.LandedBefore[len(cell.LandedBefore)-1].PullRequest
	}
	if address == "" {
		return nil, refusal.Newf("no-pull-request", "%s has no pull request on record, so there are no reviews to read.", t.ID).
			Then("Name one with --pr <address>, such as --pr https://github.com/owner/name/pull/12.")
	}
	if !prURLRE.MatchString(address) && !prNumberOnlyRE.MatchString(address) {
		return nil, cli.Usagef("--pr takes a pull request's address (https://github.com/owner/name/pull/12) or its number")
	}
	r, err := readReviews(c, t.Project, address, true)
	if err != nil {
		return nil, refusal.Newf("reviews-unread", "MACH could not read the reviews on %s: %v. Nothing was changed.", address, err).
			Then("Check that gh is installed and signed in (gh auth status), then run this again.")
	}
	return r, nil
}

func reviewsCommand() *cli.Command {
	return &cli.Command{Name: "reviews", Summary: "read people's reviews and line comments on the ticket's pull request; changes nothing", Args: "<ticket>",
		Flags: func(fs *flag.FlagSet) any {
			return fs.String("pr", "", "the pull request to read, by address or number; by default the ticket's own")
		},
		Run: func(c *cli.Call) (any, error) {
			if len(c.Args) != 1 {
				return nil, cli.Usagef("name one ticket: mach merge reviews <ticket> [--pr <address>]")
			}
			return ReadReviews(c, c.Args[0], *c.Flags.(*string))
		}}
}

// heedReviews is what people's reviews say about merging the open pull request now. True: nothing is merged in this
// run, and l says why. A failure to read them never stops a merge, except one that waits for a person's approval.
func (j *job) heedReviews(url, head string, byPerson bool, l *prLanding) (bool, error) {
	waits := j.cfg.Merge.PR.WaitForReview && !byPerson
	r, err := readReviews(j.c, j.t.Project, url, false)
	if err != nil {
		if waits {
			l.note = fmt.Sprintf("The pull request is open and waits for a person's approving review on it (merge.pr.wait_for_review), but MACH could "+
				"not read its reviews (%v), so nothing was merged. Run this again once gh can reach GitHub.", err)
			return true, nil
		}
		l.reviewNote = fmt.Sprintf("MACH could not read the reviews on the pull request (%v), so it merged without them.", err)
		return false, nil
	}
	if r.Decision == changesRequested {
		if j.despite {
			l.despite = r.requestedBy
			return false, j.update(func(c *work.Cell) error { c.PullRequestReview = nil; return nil })
		}
		review := work.PullRequestReview{PullRequest: url, Decision: changesRequested, By: r.requestedBy, Head: head, At: j.now()}
		l.changesRequested = r.requestedBy
		return true, j.update(func(c *work.Cell) error {
			c.PullRequestReview = &review
			if work.CanMove(c.Stage, work.PROpen) {
				c.Stage = work.PROpen
			}
			return nil
		})
	}
	if j.cell.PullRequestReview != nil {
		if err := j.update(func(c *work.Cell) error { c.PullRequestReview = nil; return nil }); err != nil {
			return false, err
		}
	}
	if waits && r.Decision != approvedReview {
		l.waiting = true
		l.note = fmt.Sprintf("The pull request is open and waits for a person's approving review on it before the Factory merges it " +
			"(merge.pr.wait_for_review). A person may merge it now by running this merge with --by-person.")
		return true, nil
	}
	return false, nil
}
