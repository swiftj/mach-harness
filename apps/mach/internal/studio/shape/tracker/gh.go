package tracker

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"mach/internal/issues/rules"
	"mach/internal/proc"
)

// GH is the real GitHub: the gh program, run in the project's folder.
type GH struct {
	Project string
	Environ []string // nil for this process's own
	// Outgoing is the folder the texts sent with --body-file are written in (.factory/studio/outgoing).
	Outgoing string
	// Waits are the pauses before each further try of a read that failed for the network; nil for the defaults
	// (MACH_GH_RETRY_WAITS replaces them).
	Waits []time.Duration
	// Sleep waits; nil for time.Sleep. A test gives its own.
	Sleep func(time.Duration)

	// Gap is the least time between two writes (0.53.0): GitHub's secondary rate limits ask for about a second between
	// writes that create content. 0 for the default; MACH_GH_WRITE_GAP (seconds) replaces it.
	Gap time.Duration
	// Now is the clock writes are paced by; nil for time.Now. A test gives its own.
	Now func() time.Time

	gaveUp    bool // further tries stop for the rest of this command once a read has used all of its tries
	lastWrite time.Time
}

// DefaultGap is the least time between two writes; LimitWaits the pauses before a write GitHub's secondary rate limit
// refused is tried again, unless GitHub said how long to wait (at most maxLimitWait).
const (
	DefaultGap   = time.Second
	maxLimitWait = 2 * time.Minute
)

var LimitWaits = []time.Duration{30 * time.Second, 60 * time.Second}

// NewGH is the real GitHub for one command. getenv reads MACH_GH_RETRY_WAITS (comma-separated seconds; empty for no
// further try).
func NewGH(project string, environ []string, getenv func(string) string) *GH {
	g := &GH{Project: project, Environ: environ, Outgoing: filepath.Join(project, ".factory", "studio", "outgoing")}
	g.Waits = RetryWaits(getenv)
	g.Gap = WriteGap(getenv)
	return g
}

// WriteGap is the least time between two writes: DefaultGap, or what MACH_GH_WRITE_GAP says (seconds, at most 10).
func WriteGap(getenv func(string) string) time.Duration {
	if getenv == nil {
		return DefaultGap
	}
	raw := strings.TrimSpace(getenv("MACH_GH_WRITE_GAP"))
	v, err := strconv.ParseFloat(raw, 64)
	if raw == "" || err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return DefaultGap
	}
	return time.Duration(min(max(v, 0), 10) * float64(time.Second))
}

var retryAfterRE = regexp.MustCompile(`(?i)(?:retry[- ]after|try again in)[: ]+([0-9]{1,4})\s*(?:s\b|sec|second)?`)

// RetryAfter is how long GitHub asked to wait before trying again, when its answer says so; 0 when it does not.
func RetryAfter(said string) time.Duration {
	if m := retryAfterRE.FindStringSubmatch(said); m != nil {
		n, _ := strconv.Atoi(m[1])
		return min(time.Duration(n)*time.Second, maxLimitWait)
	}
	return 0
}

func (g *GH) sleep(d time.Duration) {
	if d <= 0 {
		return
	}
	if g.Sleep != nil {
		g.Sleep(d)
		return
	}
	time.Sleep(d)
}

func (g *GH) clock() time.Time {
	if g.Now != nil {
		return g.Now()
	}
	return time.Now()
}

// paced runs one write at least Gap after the last, and tries it again when GitHub's rate limit refused it: after the
// wait GitHub named, else after each of LimitWaits. Any other failure is said at once.
func (g *GH) paced(do func() (*Failure, string)) *Failure {
	waits := append([]time.Duration{}, LimitWaits...)
	for {
		gap := g.Gap
		if gap == 0 {
			gap = DefaultGap
		}
		if !g.lastWrite.IsZero() {
			g.sleep(gap - g.clock().Sub(g.lastWrite))
		}
		f, said := do()
		g.lastWrite = g.clock()
		if f == nil || f.Kind != "rate_limit" || len(waits) == 0 {
			return f
		}
		wait := RetryAfter(said)
		if wait == 0 {
			wait = waits[0]
		}
		waits = waits[1:]
		g.sleep(wait)
	}
}

// RetryWaits is the pauses before each further try of a read: 2 and 6 seconds, or what MACH_GH_RETRY_WAITS says.
func RetryWaits(getenv func(string) string) []time.Duration {
	def := []time.Duration{2 * time.Second, 6 * time.Second}
	if getenv == nil {
		return def
	}
	// An empty value reads as unset here: c.Env cannot tell the two apart. "0" asks for no pause.
	raw := getenv("MACH_GH_RETRY_WAITS")
	if raw == "" {
		return def
	}
	var waits []time.Duration
	for _, part := range strings.Split(raw, ",") {
		if strings.TrimSpace(part) == "" {
			continue
		}
		v, err := strconv.ParseFloat(strings.TrimSpace(part), 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
			return def
		}
		waits = append(waits, time.Duration(min(max(v, 0), 30)*float64(time.Second)))
		if len(waits) == 5 {
			break
		}
	}
	return waits
}

const (
	ghTimeout  = 2 * time.Minute
	slowTry    = 5 * time.Second
	issueField = "number,title,state,labels,body,url,assignees"
)

var apiHeaders = []string{"-H", "Accept: application/vnd.github+json", "-H", "X-GitHub-Api-Version: 2022-11-28"}

// Installed reports whether gh is on PATH.
func (g *GH) Installed() bool {
	_, err := exec.LookPath("gh")
	return err == nil
}

func (g *GH) run(ctx context.Context, args ...string) (proc.Result, error) {
	env := g.Environ
	if env == nil {
		env = os.Environ()
	}
	env = append(append([]string{}, env...), "GH_PROMPT_DISABLED=1", "NO_COLOR=1")
	return proc.Run(ctx, proc.Cmd{Argv: append([]string{"gh"}, args...), Dir: g.Project, Env: env, Timeout: ghTimeout})
}

// read is one read: tried again for a passing network failure, and its answer parsed as JSON into v (one object per
// line when lines).
func (g *GH) read(ctx context.Context, v any, lines bool, args ...string) *Failure {
	if !g.Installed() {
		return NoGH()
	}
	waits := append([]time.Duration{}, g.Waits...)
	if g.gaveUp {
		waits = nil
	}
	tries := 0
	var res proc.Result
	for {
		started := time.Now()
		var err error
		res, err = g.run(ctx, args...)
		tries++
		if err != nil {
			var nf *proc.NotFound
			if errors.As(err, &nf) {
				return NoGH()
			}
			return other(err.Error())
		}
		if res.OK() {
			break
		}
		f := Classify(res.Code, res.Stdout, res.Stderr)
		if res.TimedOut {
			f.Kind = "network"
		}
		passing := contains(retriedKinds, f.Kind)
		if !passing || len(waits) == 0 || time.Since(started) > slowTry {
			if passing {
				g.gaveUp = true
			}
			f.Tries = tries
			return f
		}
		sleep := g.Sleep
		if sleep == nil {
			sleep = time.Sleep
		}
		sleep(waits[0])
		waits = waits[1:]
	}
	if v == nil {
		return nil
	}
	if lines {
		var items []jsontext.Value
		for _, line := range strings.Split(res.Stdout, "\n") {
			if strings.TrimSpace(line) != "" {
				items = append(items, jsontext.Value(line))
			}
		}
		data, _ := json.Marshal(items)
		if json.Unmarshal(data, v) != nil {
			return other("GitHub's answer could not be read.")
		}
		return nil
	}
	out := strings.TrimSpace(res.Stdout)
	if out == "" {
		out = "null"
	}
	if json.Unmarshal([]byte(out), v) != nil {
		return other("GitHub's answer could not be read.")
	}
	return nil
}

func (g *GH) write(ctx context.Context, args ...string) *Failure {
	if !g.Installed() {
		return NoGH()
	}
	return g.paced(func() (*Failure, string) {
		res, err := g.run(ctx, args...)
		if err != nil {
			return NoGH(), ""
		}
		if !res.OK() {
			f := Classify(res.Code, res.Stdout, res.Stderr)
			f.NotFound = strings.Contains(strings.ToLower(res.Stderr+res.Stdout), "not found")
			return f, res.Stderr + "\n" + res.Stdout
		}
		return nil, ""
	})
}

// withBody writes text to a file in Outgoing for gh to read, and removes it afterwards.
func (g *GH) withBody(text string, use func(path string) *Failure) *Failure {
	dir := g.Outgoing
	if dir == "" {
		dir = os.TempDir()
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return other("The text could not be written for GitHub: " + err.Error())
	}
	f, err := os.CreateTemp(dir, "body-*.md")
	if err != nil {
		return other("The text could not be written for GitHub: " + err.Error())
	}
	name := f.Name()
	defer os.Remove(name)
	if _, err := f.WriteString(text); err != nil {
		f.Close()
		return other("The text could not be written for GitHub: " + err.Error())
	}
	f.Close()
	return use(name)
}

var repoNameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,38}/[A-Za-z0-9._-]{1,100}$`)

// Repository is OWNER/REPO as gh resolves the origin remote's own address. Only OWNER/REPO is handed to gh, never
// the address, which may carry a credential.
func (g *GH) Repository(ctx context.Context) (string, *Failure) {
	named := RemoteOnGitHub(ctx, g.Project)
	if named == "" {
		return "", nil
	}
	var found struct {
		NameWithOwner string `json:"nameWithOwner"`
	}
	if f := g.read(ctx, &found, false, "repo", "view", named, "--json", "nameWithOwner"); f != nil {
		return "", f
	}
	if !repoNameRE.MatchString(found.NameWithOwner) {
		return "", other("GitHub did not name the shared repository.")
	}
	return found.NameWithOwner, nil
}

var loginRE = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,38})(?:_[A-Za-z0-9-]{1,39})?$`)

func (g *GH) SignedIn(ctx context.Context) (string, *Failure) {
	var found struct {
		Login string `json:"login"`
	}
	if f := g.read(ctx, &found, false, append(append([]string{"api"}, apiHeaders...), "user", "--jq", "{login}")...); f != nil {
		return "", f
	}
	if !loginRE.MatchString(found.Login) {
		return "", other("GitHub did not say which account is signed in.")
	}
	return found.Login, nil
}

// ghIssue is an issue as gh --json gives it.
type ghIssue struct {
	Number *int   `json:"number"`
	Title  string `json:"title"`
	State  string `json:"state"`
	Body   string `json:"body"`
	URL    string `json:"url"`
	Labels []struct {
		Name string `json:"name"`
	} `json:"labels"`
	Author *struct {
		Login string `json:"login"`
	} `json:"author"`
	UpdatedAt string `json:"updatedAt"`
	Assignees []struct {
		Login string `json:"login"`
	} `json:"assignees"`
}

func (i ghIssue) issue() Issue {
	found := Issue{Title: i.Title, State: strings.ToLower(i.State), Body: i.Body, URL: i.URL, UpdatedAt: i.UpdatedAt, Labels: []string{}}
	if i.Number != nil {
		found.Number = *i.Number
	}
	for _, l := range i.Labels {
		found.Labels = append(found.Labels, l.Name)
	}
	if i.Author != nil {
		found.Author = i.Author.Login
	}
	for _, a := range i.Assignees {
		if loginRE.MatchString(a.Login) {
			found.Assignees = append(found.Assignees, a.Login)
		}
	}
	return found
}

// IsHere reports whether an issue's address is in repository: an issue moved elsewhere is still found by its old
// number, at its new address, and is never read as this repository's nor written to.
func IsHere(url, repository string) bool {
	return strings.HasPrefix(strings.ToLower(url), strings.ToLower("https://github.com/"+repository+"/issues/"))
}

func (g *GH) List(ctx context.Context, repository, label string, limit int) ([]Issue, bool, *Failure) {
	var raw []ghIssue
	if f := g.read(ctx, &raw, false, "issue", "list", "--repo", repository, "--label", label, "--state", "all",
		"--limit", strconv.Itoa(limit), "--json", issueField); f != nil {
		return nil, false, f
	}
	var found []Issue
	for _, item := range raw {
		if item.Number != nil && IsHere(item.URL, repository) {
			found = append(found, item.issue())
		}
	}
	return found, len(raw) >= limit, nil
}

func (g *GH) ListOpen(ctx context.Context, repository, label string, limit int) ([]Issue, *Failure) {
	var raw []ghIssue
	if f := g.read(ctx, &raw, false, "issue", "list", "--repo", repository, "--label", label, "--state", "open",
		"--limit", strconv.Itoa(limit), "--json", "number,title,author,labels,updatedAt"); f != nil {
		return nil, f
	}
	var found []Issue
	for _, item := range raw {
		if item.Number != nil {
			found = append(found, item.issue())
		}
	}
	return found, nil
}

func (g *GH) View(ctx context.Context, repository string, number int) (*Issue, *Failure) {
	var raw ghIssue
	if f := g.read(ctx, &raw, false, "issue", "view", strconv.Itoa(number), "--repo", repository, "--json",
		issueField+",author,updatedAt"); f != nil {
		return nil, f
	}
	if raw.Number == nil {
		return nil, other("GitHub's answer could not be read.")
	}
	if !IsHere(raw.URL, repository) {
		return nil, Moved()
	}
	found := raw.issue()
	return &found, nil
}

var commentTimeRE = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(?:\.[0-9]+)?Z$`)

func (g *GH) Comments(ctx context.Context, repository string, number int) ([]Comment, *Failure) {
	var raw struct {
		Comments []struct {
			Author *struct {
				Login string `json:"login"`
			} `json:"author"`
			Body      string `json:"body"`
			CreatedAt string `json:"createdAt"`
		} `json:"comments"`
	}
	if f := g.read(ctx, &raw, false, "issue", "view", strconv.Itoa(number), "--repo", repository, "--json", "comments"); f != nil {
		return nil, f
	}
	found := []Comment{}
	for _, c := range raw.Comments {
		item := Comment{Body: c.Body}
		if c.Author != nil {
			item.Login = c.Author.Login
		}
		if commentTimeRE.MatchString(c.CreatedAt) {
			item.CreatedAt = c.CreatedAt[:19] + "Z"
		}
		found = append(found, item)
	}
	return found, nil
}

const eventsJQ = `.[] | select(.event=="labeled" or .event=="unlabeled") | {event, label: .label.name, login: .actor.login, id: .actor.id, type: .actor.type, app: (.performed_via_github_app != null), at: .created_at}`

func (g *GH) LabelEvents(ctx context.Context, repository string, number int) ([]LabelEvent, *Failure) {
	var found []LabelEvent
	args := append(append([]string{"api", "--paginate"}, apiHeaders...), fmt.Sprintf("repos/%s/issues/%d/events?per_page=100", repository, number), "--jq", eventsJQ)
	if f := g.read(ctx, &found, true, args...); f != nil {
		return nil, f
	}
	return found, nil
}

func (g *GH) Permission(ctx context.Context, repository, login string) (*Permission, *Failure) {
	if !loginRE.MatchString(login) {
		return nil, other("not an account name")
	}
	var found Permission
	args := append(append([]string{"api"}, apiHeaders...), fmt.Sprintf("repos/%s/collaborators/%s/permission", repository, login), "--jq", "{permission, role_name}")
	if f := g.read(ctx, &found, false, args...); f != nil {
		return nil, f
	}
	return &found, nil
}

func (g *GH) DatabaseID(ctx context.Context, repository string, number int) (int64, *Failure) {
	var found struct {
		ID int64 `json:"id"`
	}
	args := append(append([]string{"api"}, apiHeaders...), fmt.Sprintf("repos/%s/issues/%d", repository, number), "--jq", "{id}")
	if f := g.read(ctx, &found, false, args...); f != nil {
		return 0, f
	}
	if found.ID <= 0 {
		return 0, other("GitHub did not give the issue's id.")
	}
	return found.ID, nil
}

func (g *GH) Labels(ctx context.Context, repository string) ([]string, *Failure) {
	var raw []struct {
		Name string `json:"name"`
	}
	if f := g.read(ctx, &raw, false, "label", "list", "--repo", repository, "--limit", strconv.Itoa(ListLimit), "--json", "name"); f != nil {
		return nil, f
	}
	names := []string{}
	for _, l := range raw {
		names = append(names, l.Name)
	}
	return names, nil
}

func (g *GH) CreateLabel(ctx context.Context, repository, name, color, description string) *Failure {
	f := g.write(ctx, "label", "create", name, "--repo", repository, "--color", color, "--description", description)
	if f != nil && strings.Contains(strings.ToLower(f.Reason), "already exists") {
		return nil
	}
	return f
}

var createdRE = regexp.MustCompile(`^https://github\.com/([^/]+/[^/]+)/issues/([0-9]{1,9})$`)

func (g *GH) Create(ctx context.Context, repository, title, body string, labels []string) (int, *Failure) {
	number := 0
	f := g.withBody(body, func(path string) *Failure {
		if !g.Installed() {
			return NoGH()
		}
		args := []string{"issue", "create", "--repo", repository, "--title", title, "--body-file", path}
		for _, name := range labels {
			args = append(args, "--label", name)
		}
		var res proc.Result
		if f := g.paced(func() (*Failure, string) {
			var err error
			res, err = g.run(ctx, args...)
			if err != nil {
				return NoGH(), ""
			}
			if !res.OK() {
				return Classify(res.Code, res.Stdout, res.Stderr), res.Stderr + "\n" + res.Stdout
			}
			return nil, ""
		}); f != nil {
			return f
		}
		url := ""
		lines := strings.Split(res.Stdout, "\n")
		for i := len(lines) - 1; i >= 0; i-- {
			if line := strings.TrimSpace(lines[i]); strings.HasPrefix(line, "https://") {
				url = line
				break
			}
		}
		m := createdRE.FindStringSubmatch(url)
		if m == nil || !strings.EqualFold(m[1], repository) {
			return &Failure{Kind: "unknown", Reason: "GitHub did not give the new issue's address."}
		}
		number, _ = strconv.Atoi(m[2])
		return nil
	})
	return number, f
}

func (g *GH) Rewrite(ctx context.Context, repository string, number int, title, body string) *Failure {
	return g.withBody(body, func(path string) *Failure {
		return g.write(ctx, "issue", "edit", strconv.Itoa(number), "--repo", repository, "--title", title, "--body-file", path)
	})
}

func (g *GH) AddLabels(ctx context.Context, repository string, number int, names []string) *Failure {
	args := []string{"issue", "edit", strconv.Itoa(number), "--repo", repository}
	for _, name := range names {
		args = append(args, "--add-label", name)
	}
	return g.write(ctx, args...)
}

func (g *GH) RemoveLabels(ctx context.Context, repository string, number int, names []string) *Failure {
	args := []string{"issue", "edit", strconv.Itoa(number), "--repo", repository}
	for _, name := range names {
		args = append(args, "--remove-label", name)
	}
	return g.write(ctx, args...)
}

func (g *GH) Comment(ctx context.Context, repository string, number int, body string) *Failure {
	return g.withBody(body, func(path string) *Failure {
		return g.write(ctx, "issue", "comment", strconv.Itoa(number), "--repo", repository, "--body-file", path)
	})
}

func (g *GH) Close(ctx context.Context, repository string, number int, completed bool) *Failure {
	args := []string{"issue", "close", strconv.Itoa(number), "--repo", repository}
	if completed {
		args = append(args, "--reason", "completed")
	}
	return g.write(ctx, args...)
}

func (g *GH) Pin(ctx context.Context, repository string, number int) *Failure {
	return g.write(ctx, "issue", "pin", strconv.Itoa(number), "--repo", repository)
}

func (g *GH) SubIssues(ctx context.Context, repository string, number int) ([]SubIssue, *Failure) {
	var found []SubIssue
	args := append(append([]string{"api", "--paginate"}, apiHeaders...), fmt.Sprintf("repos/%s/issues/%d/sub_issues", repository, number),
		"--jq", ".[] | {id, number}")
	if f := g.read(ctx, &found, true, args...); f != nil {
		return nil, f
	}
	return found, nil
}

func (g *GH) AddSubIssue(ctx context.Context, repository string, number int, child int64) *Failure {
	return g.write(ctx, append(append([]string{"api", "--method", "POST"}, apiHeaders...), fmt.Sprintf("repos/%s/issues/%d/sub_issues", repository, number),
		"-F", fmt.Sprintf("sub_issue_id=%d", child), "-F", "replace_parent=true")...)
}

func (g *GH) PlaceSubIssue(ctx context.Context, repository string, number int, child, after, before int64) *Failure {
	where := []string{"-F", fmt.Sprintf("before_id=%d", before)}
	if after != 0 {
		where = []string{"-F", fmt.Sprintf("after_id=%d", after)}
	}
	args := append(append([]string{"api", "--method", "PATCH"}, apiHeaders...), fmt.Sprintf("repos/%s/issues/%d/sub_issues/priority", repository, number),
		"-F", fmt.Sprintf("sub_issue_id=%d", child))
	return g.write(ctx, append(args, where...)...)
}

func (g *GH) Assign(ctx context.Context, repository string, number int, add, remove []string) *Failure {
	args, err := rules.AssignArgs(repository, number, add, remove)
	if err != nil {
		return other(err.Error())
	}
	return g.write(ctx, args...)
}
