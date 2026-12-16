package issues

import (
	"sort"
	"strconv"

	"mach/internal/cli"
	"mach/internal/issues/rules"
	"mach/internal/refusal"
)

// The read-only GitHub checks the Factory's intake and the intent station make. Issue text is data: printed only
// bounded, or, for an accepted slice or principles, exactly as their SHA-256 says.

func issueNumber(arg string) (int64, error) {
	n, err := strconv.ParseInt(arg, 10, 64)
	if err != nil || !rules.IsIssueNumber(n) || strconv.FormatInt(n, 10) != arg {
		return 0, refusal.Newf("not-an-issue", "'%s' is not an issue number.", arg).Then("Give the issue's number, such as 42.")
	}
	return n, nil
}

// ListedSlice is one slice issue marked ready, or taken by builders.
type ListedSlice struct {
	Number    int64  `json:"number"`
	UpdatedAt string `json:"updated_at"`
	Taken     bool   `json:"taken,omitzero"` // carries mach:building in place of mach:ready
	// Proposed: it carries mach:proposed as well (0.53.0), a slice caught part-way through being marked ready. Its
	// approval decides as for any other; the label is only said.
	Proposed bool `json:"proposed,omitzero"`
}

// SliceList is the open slice issues marked ready or taken.
type SliceList struct {
	Repository   string         `json:"repository"`
	Issues       []ListedSlice  `json:"issues"` // nil when GitHub could not be read
	Failure      *rules.Failure `json:"failure"`
	LimitReached bool           `json:"limit_reached,omitzero"`
}

func (s *Station) runSliceList(c *cli.Call, t *Tracker, f *flags) (any, error) {
	return t.SliceList(), nil
}

// SliceList lists the open issues labelled mach:ready that also carry mach:slice, with when each last changed, and
// those carrying mach:building (marked taken), so another Factory can show who has it.
func (t *Tracker) SliceList() SliceList {
	repository, failure := t.here()
	report := SliceList{Repository: repository, Failure: failure}
	if repository == "" {
		return report
	}
	list := func(label string) ([]rules.Raw, *rules.Failure) {
		out, failure := t.ghRead("issue", "list", "--repo", repository, "--label", label, "--state", "open", "--limit", readyListLimit, "--json", "number,labels,updatedAt")
		if failure != nil {
			return nil, failure
		}
		var items []rules.Raw
		arr := rules.Array([]byte(out))
		if arr == nil && rules.Kind([]byte(out)) != '[' {
			return nil, &rules.Failure{Kind: "other", Reason: "GitHub's list could not be read"}
		}
		for _, v := range arr {
			items = append(items, rules.Object(v))
		}
		return items, nil
	}
	ready, failure := list(rules.ReadyLabel)
	if failure != nil {
		report.Failure = failure
		return report
	}
	building, failure := list(rules.BuildingLabel)
	if failure != nil {
		report.Failure = failure
		return report
	}
	limit, _ := strconv.Atoi(readyListLimit)
	report.LimitReached = len(ready) >= limit || len(building) >= limit
	found := map[int64]ListedSlice{}
	for _, item := range append(ready, building...) {
		n, ok := item.Int("number")
		names := labelNames(item)
		if item == nil || !ok || !rules.IsIssueNumber(n) || !contains(names, rules.SliceLabel) {
			continue
		}
		found[n] = ListedSlice{Number: n, UpdatedAt: item.S("updatedAt"), Taken: !contains(names, rules.ReadyLabel), Proposed: contains(names, rules.ProposedLabel)}
	}
	report.Issues = []ListedSlice{}
	for _, item := range found {
		report.Issues = append(report.Issues, item)
	}
	sort.Slice(report.Issues, func(i, j int) bool { return report.Issues[i].Number < report.Issues[j].Number })
	return report
}

// ProposedSlice is one slice shared before it is ready (0.53.0): its issue, the identifiers its marker names, its title
// (bounded) and who it is assigned to. Nothing of its draft text is given.
type ProposedSlice struct {
	Number    int64    `json:"number"`
	SliceID   string   `json:"slice_id,omitzero"` // "" when its body opens with no slice marker
	Epic      int64    `json:"epic,omitzero"`     // its epic's issue, as its marker names it
	Title     string   `json:"title"`
	Assignees []string `json:"assignees"` // GitHub logins: who is refining it
	UpdatedAt string   `json:"updated_at"`
}

// ProposedList is the open proposals of a repository.
type ProposedList struct {
	Repository   string          `json:"repository"`
	Issues       []ProposedSlice `json:"issues"` // nil when GitHub could not be read
	Failure      *rules.Failure  `json:"failure"`
	LimitReached bool            `json:"limit_reached,omitzero"`
}

// ProposedIn lists the open issues of repository that are proposals (rules.IsProposalLabels): one list call, which
// gives each issue's assignees with it. An issue that also carries mach:ready or mach:building is not a proposal and
// is left out; SliceList has it. The Factory reads proposals only to say what is coming and what a ready slice waits
// for, never to build one.
func (t *Tracker) ProposedIn(repository string) ProposedList {
	report := ProposedList{Repository: repository}
	if !rules.IsRepository(repository) {
		report.Failure = &rules.Failure{Kind: "other", Reason: "the repository is not named"}
		return report
	}
	out, failure := t.ghRead("issue", "list", "--repo", repository, "--label", rules.ProposedLabel, "--state", "open", "--limit", readyListLimit,
		"--json", "number,title,labels,updatedAt,assignees,body")
	if failure != nil {
		report.Failure = failure
		return report
	}
	arr := rules.Array([]byte(out))
	if arr == nil && rules.Kind([]byte(out)) != '[' {
		report.Failure = &rules.Failure{Kind: "other", Reason: "GitHub's list could not be read"}
		return report
	}
	limit, _ := strconv.Atoi(readyListLimit)
	report.LimitReached = len(arr) >= limit
	report.Issues = []ProposedSlice{}
	seen := map[int64]bool{}
	for _, v := range arr {
		item := rules.Object(v)
		n, ok := item.Int("number")
		if item == nil || !ok || !rules.IsIssueNumber(n) || seen[n] || !rules.IsProposalLabels(labelNames(item)) {
			continue
		}
		seen[n] = true
		p := ProposedSlice{Number: n, Title: rules.IssueTitle(item.S("title")), UpdatedAt: item.S("updatedAt")}
		var logins []string
		for _, a := range item.Arr("assignees") {
			logins = append(logins, rules.Object(a).S("login"))
		}
		p.Assignees = rules.Logins(logins)
		if parsed := rules.ParseSliceBody(item.S("body")); parsed != nil {
			p.SliceID, p.Epic = parsed.SliceID, int64(parsed.Epic)
		}
		report.Issues = append(report.Issues, p)
	}
	sort.Slice(report.Issues, func(i, j int) bool { return report.Issues[i].Number < report.Issues[j].Number })
	return report
}

// SliceIDs is the slice IDs the repository's slice issues hold, open or closed.
type SliceIDs struct {
	Repository   string         `json:"repository"`
	SliceIDs     []string       `json:"slice_ids"`
	Failure      *rules.Failure `json:"failure"`
	LimitReached bool           `json:"limit_reached,omitzero"`
}

func (s *Station) runSliceIDs(c *cli.Call, t *Tracker, f *flags) (any, error) {
	return t.SliceIDs(), nil
}

// SliceIDs reads the slice ID in the marker of every issue labelled mach:slice, so an engineer's Factory numbering its
// own ticket does not take one Product Studio or another engineer already gave out.
func (t *Tracker) SliceIDs() SliceIDs {
	repository, failure := t.here()
	report := SliceIDs{Repository: repository, Failure: failure}
	if repository == "" {
		return report
	}
	out, failure := t.ghRead("issue", "list", "--repo", repository, "--label", rules.SliceLabel, "--state", "all", "--limit", sliceIDsLimit, "--json", "number,body")
	report.Failure = failure
	if failure != nil {
		return report
	}
	arr := rules.Array([]byte(out))
	if arr == nil && rules.Kind([]byte(out)) != '[' {
		report.Failure = &rules.Failure{Kind: "other", Reason: "GitHub's list could not be read"}
		return report
	}
	var ids []string
	for _, v := range arr {
		if parsed := rules.ParseSliceBody(rules.Object(v).S("body")); parsed != nil && rules.SliceIDRE.MatchString(parsed.SliceID) {
			ids = append(ids, parsed.SliceID)
		}
	}
	report.SliceIDs = sortedUnique(ids)
	limit, _ := strconv.Atoi(sliceIDsLimit)
	report.LimitReached = len(arr) >= limit
	return report
}

// ClaimView is a counting claim as slice-check reports it.
type ClaimView struct {
	SliceID   string `json:"slice_id"`
	Revision  int    `json:"revision"`
	Token     string `json:"token"`
	Login     string `json:"login"`
	At        string `json:"at"`
	ActiveAt  string `json:"active_at"`
	Takeover  bool   `json:"takeover"`
	CommentID *int64 `json:"comment_id"`
}

// SliceCheck is whether a slice issue counts.
type SliceCheck struct {
	Repository    string              `json:"repository"`
	Number        int64               `json:"number"`
	Title         *string             `json:"title"`
	UpdatedAt     *string             `json:"updated_at"`
	Decision      rules.SliceDecision `json:"decision"`
	Epic          *Epic               `json:"epic"`
	Failure       *rules.Failure      `json:"failure"`
	Transient     bool                `json:"transient,omitzero"`
	Building      *bool               `json:"building,omitzero"`
	BuildingSince string              `json:"building_since,omitzero"`
	BuildingBy    string              `json:"building_by,omitzero"`
	Claims        []ClaimView         `json:"claims,omitzero"`
	// Moments are the status comments on the issue (moment, account, time), for `mach progress`: where the holder's
	// work stands as far as the issue says.
	Moments []rules.StatusSeen `json:"moments,omitzero"`
}

func (s *Station) runSliceCheck(c *cli.Call, t *Tracker, f *flags) (any, error) {
	n, err := issueNumber(c.Arg(0))
	if err != nil {
		return nil, err
	}
	return t.SliceCheck(n, f.taken), nil
}

// SliceCheck judges whether slice issue number counts, by the rules in rules.SliceAcceptance. The why and the spec
// are given only when it is accepted, verbatim (checked against their SHA-256, not redacted); the title is bounded.
// With taken, mach:building stands in for mach:ready (an engineer reissuing a slice the builders took).
func (t *Tracker) SliceCheck(number int64, taken bool) SliceCheck {
	repository, failure := t.here()
	report := SliceCheck{Repository: repository, Number: number, Failure: failure}
	unconfirmed := func(failure *rules.Failure) SliceCheck {
		report.Failure = failure
		report.Transient = failure.KindOf() == "network"
		d := rules.SliceAcceptance(rules.Issue{}, nil, nil, nil, failure, false)
		d.Reason = "Not accepted: GitHub could not be read for it (" + failure.KindOf() + ")."
		report.Decision = d
		return report
	}
	if repository == "" {
		return unconfirmed(failure)
	}
	issue, failure := t.readIssue(repository, number)
	if issue == nil {
		return unconfirmed(failure)
	}
	title := rules.IssueTitle(issue.Title)
	report.Title, report.UpdatedAt = &title, &issue.UpdatedAt
	events, failure := t.readEvents(repository, number)
	if failure != nil {
		return unconfirmed(failure)
	}
	comments, failure := t.readComments(repository, number)
	if failure != nil {
		return unconfirmed(failure)
	}
	event := rules.SliceReadyEvent(events, taken)
	var perm *rules.Permission
	failure = nil
	if rules.ActorProblem(event) == "" {
		perm, failure = t.readPermission(repository, event.Login)
		report.Transient = failure != nil && failure.KindOf() == "network"
	}
	decision := rules.SliceAcceptance(*issue, events, comments, perm, failure, taken)
	if decision.State == "accepted" && decision.Marker != nil {
		// Who is building it. The Factory compares the claims' tokens with its own, and judges staleness.
		roles := map[string]bool{}
		report.Claims = []ClaimView{}
		for _, claim := range rules.Claims(comments) {
			if claim.SliceID != decision.Marker.SliceID {
				continue
			}
			counts, asked := roles[claim.Login]
			if !asked {
				answer, failed := t.readPermission(repository, claim.Login)
				counts = failed != nil || rules.RoleCounts(answer) // not known: it may count, so it holds
				roles[claim.Login] = counts
			}
			if counts {
				report.Claims = append(report.Claims, ClaimView{SliceID: claim.SliceID, Revision: claim.Revision, Token: claim.Token, Login: claim.Login,
					At: claim.At, ActiveAt: claim.ActiveAt, Takeover: claim.Takeover, CommentID: claim.CommentID})
			}
		}
		report.Moments = rules.StatusMoments(comments)
		building := issue.HasLabel(rules.BuildingLabel)
		report.Building = &building
		if e := rules.DecidingEvent(events, rules.BuildingLabel); building && e != nil {
			report.BuildingSince, report.BuildingBy = e.At, e.Login
		}
		epic := t.readEpic(repository, int64(decision.Marker.Epic))
		report.Epic = &epic
		if epic.Problem != "" {
			report.Transient = epic.Transient
			decision.State, decision.Reason, decision.Why, decision.Spec = "not_accepted", "Not accepted: "+epic.Problem+".", nil, nil
		}
	}
	report.Decision = decision
	return report
}

// SliceStanding is who has claimed a slice's issue and which status comments it carries, from one read of its comments.
type SliceStanding struct {
	Repository string             `json:"repository"`
	Number     int64              `json:"number"`
	Claims     []ClaimView        `json:"claims"`
	Moments    []rules.StatusSeen `json:"moments"`
	Failure    *rules.Failure     `json:"failure"`
}

// SliceStanding reads the comments of slice issue number in repository, once, and gives the claims on sliceID that can
// count and the status comments. As in SliceCheck, a claim counts only when its author's role does (one more read for
// each account that claimed; a role that could not be read may count): anyone may comment on a public issue, and a
// person is never told a stranger has taken their slice over.
func (t *Tracker) SliceStanding(number int64, repository, sliceID string) SliceStanding {
	report := SliceStanding{Repository: repository, Number: number, Claims: []ClaimView{}, Moments: []rules.StatusSeen{}}
	if !rules.IsRepository(repository) || !rules.IsIssueNumber(number) {
		report.Failure = &rules.Failure{Kind: "other", Reason: "the slice's issue is not named"}
		return report
	}
	comments, failure := t.readComments(repository, number)
	if failure != nil {
		report.Failure = failure
		return report
	}
	roles := map[string]bool{}
	for _, claim := range rules.Claims(comments) {
		if claim.SliceID != sliceID {
			continue
		}
		counts, asked := roles[claim.Login]
		if !asked {
			answer, failed := t.readPermission(repository, claim.Login)
			counts = failed != nil || rules.RoleCounts(answer)
			roles[claim.Login] = counts
		}
		if counts {
			report.Claims = append(report.Claims, ClaimView{SliceID: claim.SliceID, Revision: claim.Revision, Token: claim.Token, Login: claim.Login,
				At: claim.At, ActiveAt: claim.ActiveAt, Takeover: claim.Takeover, CommentID: claim.CommentID})
		}
	}
	report.Moments = rules.StatusMoments(comments)
	return report
}

// EpicCheck is an epic's slices in order and, for one release at one commit, product's decisions on it.
type EpicCheck struct {
	Repository  string                    `json:"repository"`
	Number      int64                     `json:"number"`
	Epic        *Epic                     `json:"epic"`
	Acceptances []rules.ReleaseAcceptance `json:"acceptances"` // nil without --release
	Failure     *rules.Failure            `json:"failure"`
}

func (s *Station) runEpicCheck(c *cli.Call, t *Tracker, f *flags) (any, error) {
	n, err := issueNumber(c.Arg(0))
	if err != nil {
		return nil, err
	}
	if (f.release == "") != (f.commit == "") {
		return nil, refusal.New("release-and-commit", "Give --release and --commit together, or neither.").Then("Name both, or leave both out.")
	}
	return t.EpicCheck(n, f.release, f.commit), nil
}

// EpicCheck reads an epic and, with a release and its commit, the acceptance comments for it, each marked with why it
// does not count (written by the account it names, unedited, with the triage role or above), if it does not.
func (t *Tracker) EpicCheck(number int64, release, commit string) EpicCheck {
	repository, failure := t.here()
	report := EpicCheck{Repository: repository, Number: number, Failure: failure}
	if repository == "" {
		return report
	}
	epic := t.readEpic(repository, number)
	report.Epic = &epic
	if release == "" || epic.Problem != "" {
		return report
	}
	comments, failure := t.readComments(repository, number)
	report.Failure = failure
	if comments == nil && failure != nil {
		return report
	}
	found := rules.Acceptances(comments, *epic.EpicID, release, commit)
	type role struct {
		answer *rules.Permission
		failed *rules.Failure
	}
	roles := map[string]role{}
	for i := range found {
		item := &found[i]
		if item.Problem != "" {
			continue
		}
		r, ok := roles[item.By]
		if !ok {
			answer, failed := t.readPermission(repository, item.By)
			r = role{answer, failed}
			roles[item.By] = r
		}
		if r.answer == nil {
			item.Problem = "the role of the account that wrote it could not be confirmed (" + r.failed.KindOf() + ")"
		} else if !rules.RoleCounts(r.answer) {
			item.Problem = "it was written by an account without the triage, write, maintain or admin role"
		}
	}
	report.Acceptances = found
	return report
}

// PrinciplesCheck is the product principles on the project's issue and whether they count.
type PrinciplesCheck struct {
	Repository string                   `json:"repository"`
	Number     *int64                   `json:"number"`
	Decision   rules.PrinciplesDecision `json:"decision"`
	Failure    *rules.Failure           `json:"failure"`
	Transient  bool                     `json:"transient,omitzero"`
}

func (s *Station) runPrinciplesCheck(c *cli.Call, t *Tracker, f *flags) (any, error) {
	var n int64
	if c.Arg(0) != "" {
		var err error
		if n, err = issueNumber(c.Arg(0)); err != nil {
			return nil, err
		}
	}
	return t.PrinciplesCheck(n), nil
}

// PrinciplesCheck reads the product principles published on the project's issue (number, or 0 for the one open issue
// carrying mach:project and a project marker). They count only when the section is exactly as Product Studio wrote it
// for that SHA-256, and an unedited approval for exactly that revision and SHA-256 was written by the account it
// names, a person whose role is triage or above. The principles are given only when they count.
func (t *Tracker) PrinciplesCheck(number int64) PrinciplesCheck {
	repository, failure := t.here()
	report := PrinciplesCheck{Repository: repository, Failure: failure}
	if number != 0 {
		report.Number = &number
	}
	notAccepted := func(reason string) PrinciplesCheck {
		report.Decision = rules.PrinciplesDecision{State: "not_accepted", Reason: reason}
		return report
	}
	unconfirmed := func(failure *rules.Failure) PrinciplesCheck {
		report.Failure = failure
		report.Transient = failure.KindOf() == "network"
		return notAccepted("Not accepted: GitHub could not be read for it (" + failure.KindOf() + ").")
	}
	if repository == "" {
		return unconfirmed(failure)
	}
	if number == 0 {
		out, failure := t.ghRead("issue", "list", "--repo", repository, "--label", rules.ProjectLabel, "--state", "open", "--limit", projectListSize, "--json", "number,body")
		if failure != nil {
			return unconfirmed(failure)
		}
		var projects []int
		for _, v := range rules.Array([]byte(out)) {
			item := rules.Object(v)
			n, ok := item.Int("number")
			kind, _, _ := rules.ProductMarker(item.S("body"))
			if ok && rules.IsIssueNumber(n) && kind == "project" {
				projects = append(projects, int(n))
			}
		}
		if len(projects) != 1 {
			if len(projects) == 0 {
				report.Decision = rules.PrinciplesDecision{State: "none", Reason: rules.PrinciplesNotAccepted["no_project"]}
				return report
			}
			sort.Ints(projects)
			report.Decision = rules.PrinciplesDecision{State: "not_accepted", Reason: rules.PrinciplesNotAccepted["several"], ProjectIssues: projects}
			return report
		}
		number = int64(projects[0])
		report.Number = &number
	}
	issue, failure := t.readIssue(repository, number)
	if issue == nil {
		return unconfirmed(failure)
	}
	if kind, _, _ := rules.ProductMarker(issue.Body); !issue.HasLabel(rules.ProjectLabel) || kind != "project" {
		return notAccepted("Not accepted: issue #" + itoa64(number) + " is not a project issue written by MACH Product Studio.")
	}
	var comments []rules.Comment
	roles := map[string]*rules.Permission{}
	if rules.ParsePrinciplesSection(issue.Body) != nil {
		comments, failure = t.readComments(repository, number)
		if failure != nil {
			return unconfirmed(failure)
		}
		approvers := rules.PrinciplesApprovers(issue.Body, comments)
		if len(approvers) > 3 {
			approvers = approvers[:3]
		}
		for _, login := range approvers {
			answer, failed := t.readPermission(repository, login)
			roles[login] = answer
			if answer == nil {
				report.Transient = failed.KindOf() == "network"
			}
		}
	}
	report.Decision = rules.PrinciplesAcceptance(issue.Body, comments, roles)
	return report
}

// RequestCheck is who filed an issue, who applied the request label and with what access, and which fault it reports.
type RequestCheck struct {
	Number     int64                    `json:"number"`
	Repository string                   `json:"repository"`
	Label      string                   `json:"label"`
	Author     *rules.Author            `json:"author"`
	CreatedAt  string                   `json:"created_at"`
	IssueState string                   `json:"issue_state"`
	Title      string                   `json:"title"`
	Fault      string                   `json:"fault"`
	Event      *rules.LabelEvent        `json:"event"`
	Permission *rules.Permission        `json:"permission"`
	Failure    *rules.Failure           `json:"failure"`
	Decision   rules.MonitoringDecision `json:"decision"`
}

func (s *Station) runRequestCheck(c *cli.Call, t *Tracker, f *flags) (any, error) {
	if t.Provider != "github" {
		return nil, refusal.Newf("not-github", "request-check reads GitHub issues; this project's ticket provider is %s.", t.Provider).
			Then("Set tickets.provider to github to read requests from GitHub.")
	}
	n, err := issueNumber(c.Arg(0))
	if err != nil {
		return nil, err
	}
	return t.RequestCheck(n), nil
}

// RequestCheck reads who filed issue number, who applied the request label and with what access, and which fault it
// reports. It writes nothing to GitHub or to the project; the issue's text is not given, only its redacted, bounded
// title and the fault key computed from it.
func (t *Tracker) RequestCheck(number int64) RequestCheck {
	gh := t.cfg.Tickets.GitHub
	label := gh.RequestLabel
	if rules.OneLine(label) == "" {
		label = rules.DefaultRequestLabel
	}
	var entries []rules.Raw
	for _, v := range gh.MonitorAccounts {
		if o := rules.Object(v); o != nil {
			entries = append(entries, o)
		}
	}
	accounts := rules.MonitorAccounts(entries)
	report := RequestCheck{Number: number, Label: label}
	notAccepted := func(failure *rules.Failure) RequestCheck {
		report.Failure = failure
		report.Decision = rules.MonitoringDecision{State: "not_accepted", Reason: rules.NotAccepted["unconfirmed"]}
		return report
	}
	out, failure := t.ghRead("repo", "view", "--json", "nameWithOwner")
	if failure != nil {
		return notAccepted(failure)
	}
	named, _ := rules.ParseRaw([]byte(out))
	repository := named.S("nameWithOwner")
	if !rules.IsRepository(repository) {
		return notAccepted(&rules.Failure{Kind: "other", Reason: "GitHub did not name the repository"})
	}
	report.Repository = repository
	out, failure = t.ghRead(t.api("repos/"+repository+"/issues/"+itoa64(number), issueJQ, false)...)
	if failure != nil {
		return notAccepted(failure)
	}
	issue, _ := rules.ParseRaw([]byte(out))
	id, ok := issue.Int("id")
	if !ok {
		return notAccepted(&rules.Failure{Kind: "other", Reason: "GitHub's answer for the issue could not be read"})
	}
	author := rules.Author{ID: &id, Login: issue.S("login"), Type: issue.S("type")}
	report.Author = &author
	report.CreatedAt = issue.S("created_at")
	report.IssueState = toLower(issue.S("state"))
	report.Title = rules.Bounded(issue.S("title"), rules.TitleLimit, true)
	report.Fault = rules.FaultKey(issue.S("title"), issue.S("body"))
	monitored := false
	for _, a := range accounts {
		monitored = monitored || a.ID == id
	}
	if !monitored {
		report.Decision = rules.MonitoringAcceptance(author, nil, nil, accounts, nil) // a person's request: nothing more is asked of GitHub
		return report
	}
	events, failure := t.readEvents(repository, number)
	if failure != nil {
		report.Failure = failure
		report.Decision = rules.MonitoringAcceptance(author, nil, nil, accounts, failure)
		return report
	}
	event := rules.DecidingEvent(events, label)
	report.Event = event
	var perm *rules.Permission
	failure = nil
	if event != nil && (event.ID == nil || *event.ID != id) && rules.ActorProblem(event) == "" {
		perm, failure = t.readPermission(repository, event.Login)
		report.Permission, report.Failure = perm, failure
	}
	var passed *rules.Failure
	if perm == nil {
		passed = failure
	}
	report.Decision = rules.MonitoringAcceptance(author, event, perm, accounts, passed)
	return report
}
