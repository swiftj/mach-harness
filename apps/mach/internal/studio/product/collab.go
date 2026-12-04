package product

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"mach/internal/cli"
	"mach/internal/gitx"
	"mach/internal/issues/rules"
	"mach/internal/proc"
)

// Product Studio's calls to GitHub through gh, and why one failed. Every call is a fixed argument list; the product
// manager's own checkout is never touched and nothing here starts Factory work. A failure is a value (Failure), never
// raised: GitHub that cannot be reached is something to say, not a fault. 0.38.1: collab.py.

// Remote is the shared remote Product Studio reads and writes through.
const Remote = "origin"

// Failure is why a push, fetch or gh call failed. Kind is one of network, auth, rule, sso, rate_limit, unavailable,
// blocked, not_found, moved, other. Reason is the remote's own words, bounded, to be shown as quoted data and never
// interpreted; Link the address GitHub printed for single sign-on, if any, also data.
type Failure struct {
	Kind     string `json:"kind"`
	Reason   string `json:"reason"`
	Link     string `json:"link"`
	Tries    string `json:"tries,omitzero"`     // a read tried more than once: how many times
	NotFound bool   `json:"not_found,omitzero"` // a write: GitHub said the thing is not there
}

// TriedWords is " (tried 3 times)" for a failure that was tried more than once, "" otherwise.
func (f *Failure) TriedWords() string {
	if f == nil {
		return ""
	}
	if n, err := strconv.Atoi(f.Tries); err == nil && n >= 2 && n <= 99 {
		return fmt.Sprintf(" (tried %d times)", n)
	}
	return ""
}

// ReasonLimit is the most of a remote's words a failure keeps.
const ReasonLimit = 300

var (
	credentialsInURLRE = regexp.MustCompile(`(https?://)[^/@\s]+@`)
	ssoLinkRE          = regexp.MustCompile(`(?i)https://[^\s'"<>]*(?:sso|single-sign-on)[^\s'"<>]*`)
	// GitHubRemoteRE is a remote address on GitHub; group 1 is OWNER/REPO.
	GitHubRemoteRE  = regexp.MustCompile(`^(?:https://(?:[^/@\s]+@)?github\.com/|ssh://git@github\.com/|git@github\.com:)([A-Za-z0-9][A-Za-z0-9-]{0,38}/[A-Za-z0-9._-]{1,100}?)(?:\.git)?/?$`)
	nameWithOwnerRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,38}/[A-Za-z0-9._-]{1,100}$`)
)

// failureKinds are checked in this order; the first that matches decides. Lower-case pieces of Git's or gh's output.
// GitHub's limits and outages, and this computer stopping the tool, are matched before the kinds whose words they also
// contain: none of them is a refusal of this account, and none is "no network". "Could not resolve to" (the thing does
// not exist) is matched after every genuine network phrase.
var failureKinds = []struct {
	kind  string
	marks []string
}{
	{"sso", []string{"saml", "single sign-on", "single-sign-on", "/sso", "sso authorization", "sso enforcement"}},
	{"auth", []string{"authentication failed", "invalid username or password", "bad credentials", "http 401", "401 unauthorized",
		"could not read username", "could not read password", "terminal prompts disabled", "gh auth login",
		"not logged in", "authentication required", "token is expired", "token has expired", "permission denied (publickey)"}},
	{"rate_limit", []string{"rate limit", "http 429", "429 too many requests"}},
	{"unavailable", []string{"http 500", "http 502", "http 503", "http 504", "bad gateway", "service unavailable", "gateway timeout"}},
	{"blocked", []string{"operation not permitted", "proxyconnect", "proxy authentication required", "http 407"}},
	{"rule", []string{"[remote rejected]", "gh006", "gh013", "protected branch", "hook declined", "push declined", "rule violation",
		"permission to ", "http 403", "403 forbidden", "returned error: 403", "resource not accessible", "must have push access",
		"not permitted", "pre-receive"}},
	{"network", []string{"could not resolve host", "could not resolve proxy", "failed to connect", "connection refused", "connection timed out", "timed out", "network is unreachable",
		"no route to host", "connection reset", "deadline exceeded", "dial tcp", "no such host", "error connecting to",
		"proxy connect", "unable to access", "does not appear to be a git repository", "could not read from remote repository",
		"ssl certificate", "ssl connect"}},
	{"not_found", []string{"could not resolve to", "http 404", "not found (http", "404 not found"}},
}

// Bounded is remote or reviewer text made safe to show as data: one line, no control characters, no credentials
// inside a URL, at most limit characters.
func Bounded(text string, limit int) string {
	text = credentialsInURLRE.ReplaceAllString(text, "$1")
	text = strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return ' '
		}
		return r
	}, text)
	text = strings.Join(strings.Fields(text), " ")
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	return strings.TrimRight(string(runes[:limit-1]), " \t") + "…"
}

// Classify is why a push, fetch or gh call failed, from its exit code and output.
func Classify(code int, stdout, stderr string) Failure {
	raw := stderr
	if code != 0 && stderr == "" {
		raw = stdout
	}
	var lines, said, rest []string
	for _, line := range strings.Split(raw, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, line)
		}
	}
	for _, line := range lines {
		lower := strings.ToLower(line)
		if strings.HasPrefix(lower, "remote:") {
			if s := strings.TrimSpace(line[len("remote:"):]); s != "" {
				said = append(said, s)
			}
			continue
		}
		if !strings.HasPrefix(lower, "to ") && !strings.HasPrefix(lower, "hint:") {
			rest = append(rest, line)
		}
	}
	var chosen []string
	if len(said) > 0 {
		chosen = said
		for _, line := range rest {
			if strings.Contains(line, "[remote rejected]") || strings.Contains(line, "[rejected]") {
				chosen = append(chosen, line)
			}
		}
	} else {
		for _, line := range rest {
			if !strings.HasPrefix(strings.ToLower(line), "error: failed to push some refs") {
				chosen = append(chosen, line)
			}
		}
		if chosen == nil {
			chosen = rest
		}
	}
	text := strings.ToLower(raw)
	kind := "other"
	if code != 0 {
	search:
		for _, k := range failureKinds {
			for _, mark := range k.marks {
				if strings.Contains(text, mark) {
					kind = k.kind
					break search
				}
			}
		}
	}
	reason := Bounded(strings.Join(chosen, " "), ReasonLimit)
	if reason == "" {
		reason = "no reason given"
	}
	link := ""
	if kind == "sso" {
		if found := ssoLinkRE.FindString(raw); found != "" {
			link = Bounded(strings.TrimRight(found, ".,)"), 200)
		}
	}
	return Failure{Kind: kind, Reason: reason, Link: link}
}

// NoGH is the failure when the GitHub tool is not installed on this machine.
func NoGH() *Failure {
	return &Failure{Kind: "other", Reason: "The GitHub tool (gh) is not installed on this machine."}
}

func unreadable() *Failure {
	return &Failure{Kind: "other", Reason: "GitHub's answer could not be read."}
}

// Moved is the failure for an issue that has moved to another repository: it is never written to.
func Moved() *Failure {
	return &Failure{Kind: "moved", Reason: "The issue has moved to another repository."}
}

// A read of GitHub that fails for the network is tried again before it is reported: one dropped connection, or a
// computer just woken from sleep, is not "GitHub cannot be reached". Only reads are tried again, never a write.
var (
	DefaultRetryWaits = []time.Duration{2 * time.Second, 6 * time.Second}
	retriedKinds      = []string{"network", "unavailable"}
)

// SlowTry is how long a failed try may take and still be repeated: a network that drops packets fails slowly, every
// time, and a command must stay inside the time the app's host allows it.
const SlowTry = 5 * time.Second

// ghTimeout is the most one gh call may take.
const ghTimeout = 90 * time.Second

// GitHub is Product Studio's caller of gh for one command. Once a read has used all of its tries, further tries stop
// for the rest of the command (GitHub is out of reach: the next read would only wait as long again).
type GitHub struct {
	Project string
	Environ []string                   // the environment gh runs in; nil for this process's own
	Waits   []time.Duration            // waits before each further try of a read (MACH_GH_RETRY_WAITS)
	Sleep   func(time.Duration)        // time.Sleep; a test's own
	Now     func() time.Time           // for timing a try
	run     func(proc.Cmd) proc.Result // nil: proc.Run
	gaveUp  bool
}

// NewGitHub is the caller for a command: MACH_GH_RETRY_WAITS (comma-separated seconds, empty for no further try) replaces
// the waits.
func NewGitHub(c *cli.Call) *GitHub {
	g := &GitHub{Project: c.Project, Environ: c.Environ, Waits: RetryWaits(c.Env("MACH_GH_RETRY_WAITS"), c.Env("MACH_GH_RETRY_WAITS") != "" || hasEnv(c.Environ, "MACH_GH_RETRY_WAITS")),
		Sleep: time.Sleep, Now: c.Now}
	return g
}

func hasEnv(environ []string, name string) bool {
	for _, kv := range environ {
		if strings.HasPrefix(kv, name+"=") {
			return true
		}
	}
	return false
}

// RetryWaits reads MACH_GH_RETRY_WAITS: at most five waits, each from 0 to 30 seconds; a value that is not numbers
// gives the defaults.
func RetryWaits(raw string, set bool) []time.Duration {
	if !set {
		return DefaultRetryWaits
	}
	var waits []time.Duration
	for _, part := range strings.Split(raw, ",") {
		if strings.TrimSpace(part) == "" {
			continue
		}
		f, err := strconv.ParseFloat(strings.TrimSpace(part), 64)
		if err != nil || math.IsInf(f, 0) || math.IsNaN(f) {
			return DefaultRetryWaits
		}
		f = math.Min(math.Max(f, 0), 30)
		waits = append(waits, time.Duration(f*float64(time.Second)))
	}
	if len(waits) > 5 {
		waits = waits[:5]
	}
	return waits
}

func (g *GitHub) gh(ctx context.Context, args ...string) (proc.Result, *Failure) {
	cmd := proc.Cmd{Argv: append([]string{"gh"}, args...), Dir: g.Project, Env: g.Environ, Timeout: ghTimeout}
	if g.run != nil {
		return g.run(cmd), nil
	}
	res, err := proc.Run(ctx, cmd)
	if err != nil {
		var nf *proc.NotFound
		if errors.As(err, &nf) {
			return res, NoGH()
		}
		return res, &Failure{Kind: "other", Reason: Bounded(err.Error(), ReasonLimit)}
	}
	return res, nil
}

// Read runs a gh read and returns its answer as JSON (lines: one JSON value per line, as --jq prints them).
func (g *GitHub) Read(ctx context.Context, lines bool, args ...string) (jsontext.Value, []jsontext.Value, *Failure) {
	var waits []time.Duration
	if !g.gaveUp {
		waits = append(waits, g.Waits...)
	}
	tries := 0
	var res proc.Result
	for {
		started := g.now()
		var f *Failure
		res, f = g.gh(ctx, args...)
		if f != nil {
			return nil, nil, f
		}
		tries++
		if res.Code == 0 {
			break
		}
		failure := Classify(res.Code, res.Stdout, res.Stderr)
		passing := failure.Kind == retriedKinds[0] || failure.Kind == retriedKinds[1]
		if !passing || len(waits) == 0 || g.now().Sub(started) > SlowTry {
			if passing {
				g.gaveUp = true
			}
			failure.Tries = strconv.Itoa(tries)
			return nil, nil, &failure
		}
		g.sleep(waits[0])
		waits = waits[1:]
	}
	if lines {
		var out []jsontext.Value
		for _, line := range strings.Split(res.Stdout, "\n") {
			if strings.TrimSpace(line) == "" {
				continue
			}
			v := jsontext.Value(line)
			if err := v.Compact(); err != nil {
				return nil, nil, unreadable()
			}
			out = append(out, v)
		}
		return nil, out, nil
	}
	text := strings.TrimSpace(res.Stdout)
	if text == "" {
		text = "null"
	}
	v := jsontext.Value(text)
	if err := v.Compact(); err != nil {
		return nil, nil, unreadable()
	}
	return v, nil, nil
}

func (g *GitHub) now() time.Time {
	if g.Now == nil {
		return time.Time{}
	}
	return g.Now()
}

func (g *GitHub) sleep(d time.Duration) {
	if g.Sleep != nil {
		g.Sleep(d)
	}
}

// Write runs a gh write once; a failure says whether GitHub said the thing is not there.
func (g *GitHub) Write(ctx context.Context, args ...string) *Failure {
	res, f := g.gh(ctx, args...)
	if f != nil {
		return f
	}
	if res.Code != 0 {
		failure := Classify(res.Code, res.Stdout, res.Stderr)
		failure.NotFound = strings.Contains(strings.ToLower(res.Stderr+res.Stdout), "not found")
		return &failure
	}
	return nil
}

// Repository is OWNER/REPO of the shared remote, resolved by gh from the remote's own configured address, so an issue
// in any other repository is never read. "" and nil when the project has no shared remote on GitHub: then gh is not
// called at all. Only OWNER/REPO is handed to gh, never the address itself, which may carry a credential.
func (g *GitHub) Repository(ctx context.Context) (string, *Failure) {
	named := RemoteRepository(ctx, g.Project)
	if named == "" {
		return "", nil
	}
	found, _, f := g.Read(ctx, false, "repo", "view", named, "--json", "nameWithOwner")
	if f != nil {
		return "", f
	}
	name, _ := rules.String(rules.Object(found)["nameWithOwner"])
	if !nameWithOwnerRE.MatchString(name) {
		return "", &Failure{Kind: "other", Reason: "GitHub did not name the shared repository."}
	}
	return name, nil
}

// RemoteRepository is OWNER/REPO as the shared remote's address names it on GitHub, read from Git's settings alone
// (nothing is fetched); "" when the remote is not on GitHub.
func RemoteRepository(ctx context.Context, project string) string {
	address, err := gitx.At(project).Out(ctx, "config", "--get", "remote."+Remote+".url")
	if err != nil {
		return ""
	}
	if m := GitHubRemoteRE.FindStringSubmatch(strings.TrimSpace(address)); m != nil {
		return m[1]
	}
	return ""
}

// The fields gh is asked for.
const (
	issueListFields = "number,title,author,labels,updatedAt"
	issueViewFields = "number,title,body,author,labels,state,updatedAt"
	listLimit       = 100
)

var apiHeaders = []string{"-H", "Accept: application/vnd.github+json", "-H", "X-GitHub-Api-Version: 2022-11-28"}

const eventsJQ = `.[] | select(.event=="labeled" or .event=="unlabeled") | {event, label: .label.name, ` +
	`login: .actor.login, id: .actor.id, type: .actor.type, app: (.performed_via_github_app != null), at: .created_at}`

// ListRequests is the open issues carrying label.
func (g *GitHub) ListRequests(ctx context.Context, repository, label string) ([]rules.Raw, *Failure) {
	found, _, f := g.Read(ctx, false, "issue", "list", "--repo", repository, "--label", label, "--state", "open",
		"--limit", strconv.Itoa(listLimit), "--json", issueListFields)
	if f != nil {
		return nil, f
	}
	out := []rules.Raw{}
	for _, item := range rules.Array(found) {
		if o := rules.Object(item); o != nil {
			out = append(out, o)
		}
	}
	return out, nil
}

// ViewIssue is one issue with its text.
func (g *GitHub) ViewIssue(ctx context.Context, repository string, number int) (rules.Raw, *Failure) {
	found, _, f := g.Read(ctx, false, "issue", "view", strconv.Itoa(number), "--repo", repository, "--json", issueViewFields)
	if f != nil {
		return nil, f
	}
	o := rules.Object(found)
	if o == nil {
		return nil, unreadable()
	}
	return o, nil
}

// LabelEvents is every labeled and unlabeled event on the issue, all pages.
func (g *GitHub) LabelEvents(ctx context.Context, repository string, number int) ([]rules.Raw, *Failure) {
	args := append(append([]string{"api", "--paginate"}, apiHeaders...),
		fmt.Sprintf("repos/%s/issues/%d/events?per_page=100", repository, number), "--jq", eventsJQ)
	_, lines, f := g.Read(ctx, true, args...)
	if f != nil {
		return nil, f
	}
	var out []rules.Raw
	for _, line := range lines {
		out = append(out, rules.Object(line))
	}
	return out, nil
}

// Permission is an account's permission on the repository; refused without a call for a name that is not an account.
func (g *GitHub) Permission(ctx context.Context, repository, login string) (rules.Raw, *Failure) {
	if !rules.IsLogin(login) {
		return nil, &Failure{Kind: "other", Reason: "not an account name"}
	}
	args := append(append([]string{"api"}, apiHeaders...), fmt.Sprintf("repos/%s/collaborators/%s/permission", repository, login),
		"--jq", "{permission, role_name}")
	found, _, f := g.Read(ctx, false, args...)
	if f != nil {
		return nil, f
	}
	o := rules.Object(found)
	if o == nil {
		return nil, unreadable()
	}
	return o, nil
}

// IssueComment is one comment: who wrote it and its text.
type IssueComment struct {
	Login string `json:"login"`
	Body  string `json:"body"`
}

// Comments is the issue's comments, oldest first.
func (g *GitHub) Comments(ctx context.Context, repository string, number int) ([]IssueComment, *Failure) {
	found, _, f := g.Read(ctx, false, "issue", "view", strconv.Itoa(number), "--repo", repository, "--json", "comments")
	if f != nil {
		return nil, f
	}
	var out []IssueComment
	for _, raw := range rules.Array(rules.Object(found)["comments"]) {
		c := rules.Object(raw)
		if c == nil {
			continue
		}
		login, _ := rules.String(rules.Object(c["author"])["login"])
		body, _ := rules.String(c["body"])
		out = append(out, IssueComment{Login: login, Body: body})
	}
	return out, nil
}

// IsHere is checked before every write: the issue as GitHub finds it now must still live in repository. An issue moved
// to another repository is still found by its old number, at its new address, and is never written to.
func (g *GitHub) IsHere(ctx context.Context, repository string, number int) *Failure {
	found, _, f := g.Read(ctx, false, "issue", "view", strconv.Itoa(number), "--repo", repository, "--json", "number,url")
	if f != nil {
		return f
	}
	url, _ := rules.String(rules.Object(found)["url"])
	if !strings.HasPrefix(strings.ToLower(url), strings.ToLower("https://github.com/"+repository+"/issues/")) {
		return Moved()
	}
	return nil
}

// Comment adds a comment to an issue that is still in repository.
func (g *GitHub) Comment(ctx context.Context, repository string, number int, body string) *Failure {
	if f := g.IsHere(ctx, repository, number); f != nil {
		return f
	}
	return g.Write(ctx, "issue", "comment", strconv.Itoa(number), "--repo", repository, "--body", body)
}

// Close closes an issue that is still in repository, as completed.
func (g *GitHub) Close(ctx context.Context, repository string, number int) *Failure {
	if f := g.IsHere(ctx, repository, number); f != nil {
		return f
	}
	return g.Write(ctx, "issue", "close", strconv.Itoa(number), "--repo", repository, "--reason", "completed")
}
