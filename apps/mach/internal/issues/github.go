package issues

import (
	"errors"
	"os"
	"regexp"
	"strings"

	"mach/internal/gitx"
	"mach/internal/issues/rules"
	"mach/internal/proc"
)

// GitHub reads and writes for the Factory's intake and the product model: always gh, whatever tickets.provider says,
// and only on the repository the project's origin remote names. Only OWNER/REPO is handed to gh, never the remote's
// address, which may carry a credential. A gh failure is reported by its kind alone; gh's own words are never relayed.

var githubRemoteRE = regexp.MustCompile(`\A(?:https://(?:[^/@\s]+@)?github\.com/|ssh://git@github\.com/|git@github\.com:)` +
	`([A-Za-z0-9][A-Za-z0-9-]{0,38}/[A-Za-z0-9._-]{1,100}?)(?:\.git)?/?\z`)

// ghFailures are the kinds of gh failure, each with the marks that tell it, checked in order against gh's output in
// lower case.
var ghFailures = []struct {
	kind  string
	marks []string
}{
	{"network", []string{"could not resolve host", "no such host", "dial tcp", "timed out", "timeout", "request canceled", "connection refused",
		"connection reset", "network is unreachable", "error connecting to", "tls handshake", "unexpected eof"}},
	{"auth", []string{"gh auth login", "not logged in", "bad credentials", "http 401", "authentication", "token is expired", "token has expired"}},
	{"refused", []string{"http 403", "forbidden", "resource not accessible", "must have", "saml", "single sign-on", "rate limit", "http 422",
		"issues are disabled", "locked"}},
	{"not_found", []string{"not found", "http 404", "could not resolve to"}},
}

func ghFailureKind(output string) string {
	text := strings.ToLower(output)
	for _, f := range ghFailures {
		for _, m := range f.marks {
			if strings.Contains(text, m) {
				return f.kind
			}
		}
	}
	return "other"
}

// ghFailed is a gh call that did not succeed; it carries only the kind.
type ghFailed struct{ kind string }

func (e *ghFailed) Error() string { return "GitHub did not answer (" + e.kind + ")" }

var ghAPIHeaders = []string{"-H", "Accept: application/vnd.github+json", "-H", "X-GitHub-Api-Version: 2022-11-28"}

const (
	issueJQ         = "{id: .user.id, login: .user.login, type: .user.type, created_at: .created_at, state: .state, title: .title, body: .body}"
	eventsJQ        = `.[] | select(.event=="labeled" or .event=="unlabeled") | {event, label: .label.name, login: .actor.login, id: .actor.id, type: .actor.type, app: (.performed_via_github_app != null), at: .created_at}`
	permissionJQ    = "{permission, role_name}"
	productIssueJQ  = "{number: .number, state: .state, title: .title, body: .body, labels: [.labels[].name], updated_at: .updated_at, assignees: [(.assignees // [])[].login]}"
	commentsJQ      = ".[] | {comment_id: .id, login: .user.login, id: .user.id, type: .user.type, app: (.performed_via_github_app != null), created_at: .created_at, updated_at: .updated_at, body: .body}"
	subIssuesJQ     = ".[] | {number: .number, state: .state, labels: [(.labels // [])[] | .name]}"
	epicViewJQ      = ".[] | {comment_id: .id, login: .user.login, body: .body}"
	readyListLimit  = "200"
	sliceIDsLimit   = "1000"
	projectListSize = "20"
)

// gh runs gh with a fixed argument list and returns what it printed, or a *ghFailed with the kind only.
func (t *Tracker) gh(args ...string) (string, error) {
	res, err := proc.Run(t.ctx, proc.Cmd{Argv: append([]string{"gh"}, args...), Dir: t.Project, Timeout: ghTimeout,
		Env: proc.Env("GH_PROMPT_DISABLED=1", "NO_COLOR=1")})
	var nf *proc.NotFound
	switch {
	case errors.As(err, &nf):
		return "", &ghFailed{"no_gh"}
	case err != nil:
		return "", &ghFailed{"no_gh"}
	case res.TimedOut:
		return "", &ghFailed{"network"}
	case !res.OK():
		return "", &ghFailed{ghFailureKind(res.Stderr + "\n" + res.Stdout)}
	}
	return res.Stdout, nil
}

// ghRead is one read-only gh call. A refusal reads as "forbidden" in what the reads report.
func (t *Tracker) ghRead(args ...string) (string, *rules.Failure) {
	out, err := t.gh(args...)
	if err == nil {
		return out, nil
	}
	kind := err.(*ghFailed).kind
	if kind == "refused" {
		kind = "forbidden"
	}
	return "", &rules.Failure{Kind: kind, Reason: "GitHub did not answer the read (" + kind + ")"}
}

func (t *Tracker) api(path, jq string, paginate bool) []string {
	args := []string{"api"}
	if paginate {
		args = append(args, "--paginate")
	}
	return append(append(args, ghAPIHeaders...), path, "--jq", jq)
}

// OriginRepository is OWNER/REPO as the project's origin remote names it; "" when it is not on github.com.
func (t *Tracker) OriginRepository() string {
	out, err := gitx.At(t.Project).Out(t.ctx, "config", "--get", "remote.origin.url")
	if err != nil {
		return ""
	}
	if m := githubRemoteRE.FindStringSubmatch(out); m != nil {
		return m[1]
	}
	return ""
}

// here is the origin remote's repository as GitHub names it, or why it cannot be named.
func (t *Tracker) here() (string, *rules.Failure) {
	remote := t.OriginRepository()
	if remote == "" {
		return "", &rules.Failure{Kind: "no_github", Reason: "this project's origin remote is not a GitHub repository"}
	}
	out, failure := t.ghRead("repo", "view", remote, "--json", "nameWithOwner")
	if failure != nil {
		return "", failure
	}
	named, _ := rules.ParseRaw([]byte(out))
	if name := named.S("nameWithOwner"); rules.IsRepository(name) {
		return name, nil
	}
	return "", &rules.Failure{Kind: "other", Reason: "GitHub did not name the repository"}
}

func (t *Tracker) readIssue(repository string, number int64) (*rules.Issue, *rules.Failure) {
	out, failure := t.ghRead(t.api("repos/"+repository+"/issues/"+itoa64(number), productIssueJQ, false)...)
	if failure != nil {
		return nil, failure
	}
	r, ok := rules.ParseRaw([]byte(out))
	if n, nok := r.Int("number"); !ok || !nok || n != number {
		return nil, &rules.Failure{Kind: "other", Reason: "GitHub's answer for the issue could not be read"}
	}
	issue := &rules.Issue{Number: number, State: r.S("state"), Title: r.S("title"), Body: r.S("body"), UpdatedAt: r.S("updated_at"), Labels: []string{}}
	for _, l := range r.Arr("labels") {
		if s, ok := rules.String(l); ok {
			issue.Labels = append(issue.Labels, s)
		}
	}
	var assignees []string
	for _, a := range r.Arr("assignees") {
		if s, ok := rules.String(a); ok {
			assignees = append(assignees, s)
		}
	}
	if logins := rules.Logins(assignees); len(logins) > 0 {
		issue.Assignees = logins
	}
	return issue, nil
}

func (t *Tracker) readComments(repository string, number int64) ([]rules.Comment, *rules.Failure) {
	out, failure := t.ghRead(t.api("repos/"+repository+"/issues/"+itoa64(number)+"/comments?per_page=100", commentsJQ, true)...)
	if failure != nil {
		return nil, failure
	}
	return rules.IssueComments(rules.RawLines(out)), nil
}

func (t *Tracker) readEvents(repository string, number int64) ([]rules.LabelEvent, *rules.Failure) {
	out, failure := t.ghRead(t.api("repos/"+repository+"/issues/"+itoa64(number)+"/events?per_page=100", eventsJQ, true)...)
	if failure != nil {
		return nil, failure
	}
	return rules.LabelEvents(rules.RawLines(out)), nil
}

func (t *Tracker) readPermission(repository, login string) (*rules.Permission, *rules.Failure) {
	out, failure := t.ghRead(t.api("repos/"+repository+"/collaborators/"+login+"/permission", permissionJQ, false)...)
	if failure != nil {
		return nil, failure
	}
	r, ok := rules.ParseRaw([]byte(out))
	if !ok {
		return nil, &rules.Failure{Kind: "other", Reason: "GitHub's permission answer could not be read"}
	}
	return &rules.Permission{Permission: r.S("permission"), RoleName: r.S("role_name")}, nil
}

// Epic is an epic issue Product Studio wrote: its ID, its title (bounded), and its slices in the product manager's
// order (its sub-issues, or its task list where it has none). Problem says why it does not count.
type Epic struct {
	Number    int64   `json:"number"`
	EpicID    *string `json:"epic_id"`
	Title     *string `json:"title"`
	Order     []int64 `json:"order"`
	Form      *string `json:"form"` // "sub_issues" or "task_list"
	Problem   string  `json:"problem"`
	Transient bool    `json:"transient,omitzero"`
	body      string
}

func (t *Tracker) readEpic(repository string, number int64) Epic {
	e := Epic{Number: number, Order: []int64{}}
	issue, failure := t.readIssue(repository, number)
	if issue == nil {
		e.Problem = "its epic issue #" + itoa64(number) + " could not be read (" + failure.KindOf() + ")"
		e.Transient = failure.KindOf() == "network"
		return e
	}
	kind, id, ok := rules.ProductMarker(issue.Body)
	if !issue.HasLabel(rules.EpicLabel) || !ok || kind != "epic" || !rules.EpicIDRE.MatchString(id) {
		e.Problem = "its epic issue #" + itoa64(number) + " is not an epic written by MACH Product Studio"
		return e
	}
	title := rules.IssueTitle(issue.Title)
	e.EpicID, e.Title, e.body = &id, &title, issue.Body
	out, _ := t.ghRead(t.api("repos/"+repository+"/issues/"+itoa64(number)+"/sub_issues?per_page=100", subIssuesJQ, true)...)
	for _, item := range rules.RawLines(out) {
		var labels []string
		for _, l := range item.Arr("labels") {
			if name, ok := rules.String(l); ok {
				labels = append(labels, name)
			}
		}
		if strings.EqualFold(item.S("state"), "closed") && contains(labels, rules.ProposedLabel) {
			continue // a closed proposal is nothing (0.53.0): never one of the epic's slices
		}
		if n, ok := item.Int("number"); ok && rules.IsIssueNumber(n) {
			e.Order = append(e.Order, n)
		}
	}
	form := "sub_issues"
	if len(e.Order) == 0 {
		form = "task_list"
		for _, n := range rules.EpicTasks(issue.Body) {
			e.Order = append(e.Order, int64(n))
		}
	}
	e.Form = &form
	return e
}

// issueIsHere is checked before any write: the issue GitHub finds by this number must still live in repository. An
// issue moved to another repository answers at its new address and is never written to.
func (t *Tracker) issueIsHere(repository string, number int64) (bool, error) {
	out, err := t.gh("issue", "view", itoa64(number), "--repo", repository, "--json", "number,url")
	if err != nil {
		return false, err
	}
	r, _ := rules.ParseRaw([]byte(out))
	url := r.S("url")
	return strings.HasPrefix(strings.ToLower(url), strings.ToLower("https://github.com/"+repository+"/issues/")), nil
}

// issueHereWithLabels is issueIsHere with the issue's labels from the same read, for a write that must not touch a
// proposal (0.53.0). A stand-in or an older gh that gives no labels gives none.
func (t *Tracker) issueHereWithLabels(repository string, number int64) (bool, []string, error) {
	out, err := t.gh("issue", "view", itoa64(number), "--repo", repository, "--json", "number,url,labels")
	if err != nil {
		return false, nil, err
	}
	r, _ := rules.ParseRaw([]byte(out))
	url := r.S("url")
	return strings.HasPrefix(strings.ToLower(url), strings.ToLower("https://github.com/"+repository+"/issues/")), labelNames(r), nil
}

// withFile writes text to a temporary file for gh to read (--body-file, --input), and removes it afterwards.
func (t *Tracker) withFile(text string, use func(path string) error) error {
	dir := t.factory("local", "tmp")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, "gh-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err := f.WriteString(text); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return use(f.Name())
}

func (t *Tracker) postComment(repository string, number int64, body string) error {
	return t.withFile(body, func(path string) error {
		_, err := t.gh("issue", "comment", itoa64(number), "--repo", repository, "--body-file", path)
		return err
	})
}

func (t *Tracker) patchComment(repository string, commentID int64, body string) error {
	payload := `{"body":` + jsonString(body) + `}`
	return t.withFile(payload, func(path string) error {
		_, err := t.gh(append(append([]string{"api", "--method", "PATCH"}, ghAPIHeaders...),
			"repos/"+repository+"/issues/comments/"+itoa64(commentID), "--input", path)...)
		return err
	})
}

// kindOf is the kind of a failed gh call, "other" for an error that is not one.
func kindOf(err error) string {
	var g *ghFailed
	if errors.As(err, &g) {
		return g.kind
	}
	return "other"
}
