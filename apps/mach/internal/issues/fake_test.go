package issues

import (
	"encoding/json/v2"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"mach/internal/proc"
	"mach/internal/testkit"
)

// The stand-in tracker programs (gh, gt, jira, fossil, tea) are this test binary itself, started by a small shell
// script testkit puts on PATH. It keeps its state in a JSON file, so a test can say what it answers and read back what
// it was asked. Two ways to answer:
//
//   - responses: the first response whose argument prefix matches is printed with its exit code (anything else: no
//     output, exit 0), as 0.38.1's tests' fake did;
//   - github: a small model of one GitHub repository's issues, comments, label events and roles, for the Factory's
//     reads and writes.

func TestMain(m *testing.M) {
	if state := os.Getenv("MACH_FAKE_STATE"); state != "" {
		os.Exit(fakeMain(state, os.Getenv("MACH_FAKE_NAME"), os.Args[1:]))
	}
	os.Exit(m.Run())
}

type fakeResponse struct {
	Prefix []string `json:"prefix"`
	Out    string   `json:"out"`
	Code   int      `json:"code"`
}

type fakeState struct {
	Responses []fakeResponse `json:"responses"`
	Calls     [][]string     `json:"calls"`
	GitHub    *fakeGitHub    `json:"github"`
}

type fakeAccount struct {
	ID   int64  `json:"id"`
	Role string `json:"role"`
	Type string `json:"type"`
}

type fakeEvent struct {
	Event string `json:"event"`
	Label string `json:"label"`
	Login string `json:"login"`
	At    string `json:"at"`
}

type fakeComment struct {
	ID        int64  `json:"id"`
	Login     string `json:"login"`
	Body      string `json:"body"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
}

type fakeIssue struct {
	Number    int64         `json:"number"`
	Repo      string        `json:"repo"` // where it lives now, when it moved
	Author    string        `json:"author"`
	State     string        `json:"state"`
	Title     string        `json:"title"`
	Body      string        `json:"body"`
	Labels    []string      `json:"labels"`
	UpdatedAt string        `json:"updated_at"`
	Events    []fakeEvent   `json:"events"`
	Comments  []fakeComment `json:"comments"`
	SubIssues []int64       `json:"sub_issues"`
	Assignees []string      `json:"assignees"`
}

type fakePR struct {
	Number int64  `json:"number"`
	URL    string `json:"url"`
	Author string `json:"author"`
	Head   string `json:"head"`
}

type fakeGitHub struct {
	Repo     string                 `json:"repo"`
	Me       string                 `json:"me"`
	Accounts map[string]fakeAccount `json:"accounts"`
	Labels   []string               `json:"labels"` // labels the repository has
	Issues   map[string]*fakeIssue  `json:"issues"`
	PRs      []fakePR               `json:"prs"`
	Clock    int                    `json:"clock"`
	NextID   int64                  `json:"next_id"`
	Fail     map[string]string      `json:"fail"` // a call whose joined arguments contain the key fails with the value as gh's words
}

// fake is a stand-in program's state, from the test's side.
type fake struct {
	t    testing.TB
	path string
}

func newFake(t testing.TB, p *testkit.Project, names ...string) *fake {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	f := &fake{t: t, path: filepath.Join(t.TempDir(), "fake.json")}
	f.save(fakeState{})
	for _, name := range names {
		p.Program(name, "MACH_FAKE_STATE="+proc.Quote(f.path)+" MACH_FAKE_NAME="+name+" exec "+proc.Quote(exe)+` "$@"`)
	}
	return f
}

func (f *fake) load() fakeState {
	f.t.Helper()
	var s fakeState
	data, err := os.ReadFile(f.path)
	if err != nil || json.Unmarshal(data, &s) != nil {
		f.t.Fatalf("the fake's state cannot be read: %v", err)
	}
	return s
}

func (f *fake) save(s fakeState) {
	f.t.Helper()
	data, err := json.Marshal(s)
	if err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(f.path, data, 0o644); err != nil {
		f.t.Fatal(err)
	}
}

// respond sets the responses: prefix, output, exit code.
func (f *fake) respond(responses ...fakeResponse) {
	s := f.load()
	s.Responses = responses
	f.save(s)
}

func (f *fake) calls() [][]string { return f.load().Calls }

func (f *fake) clear() { s := f.load(); s.Calls = nil; f.save(s) }

func (f *fake) called(argv ...string) bool {
	for _, c := range f.calls() {
		if slices.Equal(c, argv) {
			return true
		}
	}
	return false
}

func (f *fake) github(change func(g *fakeGitHub)) {
	s := f.load()
	if s.GitHub == nil {
		s.GitHub = &fakeGitHub{Accounts: map[string]fakeAccount{}, Issues: map[string]*fakeIssue{}, NextID: 1000}
	}
	change(s.GitHub)
	f.save(s)
}

func (f *fake) gh() *fakeGitHub { return f.load().GitHub }

func r(out string, code int, prefix ...string) fakeResponse {
	return fakeResponse{Prefix: prefix, Out: out, Code: code}
}

func fakeMain(path, name string, args []string) int {
	data, err := os.ReadFile(path)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 99
	}
	var s fakeState
	if err := json.Unmarshal(data, &s); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 99
	}
	s.Calls = append(s.Calls, append([]string{name}, args...))
	out, errOut, code := "", "", 0
	if s.GitHub != nil && name == "gh" {
		out, errOut, code = s.GitHub.answer(args)
	} else {
		for _, resp := range s.Responses {
			if len(args) >= len(resp.Prefix) && slices.Equal(args[:len(resp.Prefix)], resp.Prefix) {
				out, code = resp.Out, resp.Code
				break
			}
		}
	}
	data, _ = json.Marshal(s)
	_ = os.WriteFile(path, data, 0o644)
	fmt.Fprint(os.Stdout, out)
	fmt.Fprint(os.Stderr, errOut)
	return code
}

func flagValue(args []string, name string) string {
	for i, a := range args {
		if a == name && i+1 < len(args) {
			return args[i+1]
		}
	}
	return ""
}

func (g *fakeGitHub) tick() string {
	g.Clock++
	return fmt.Sprintf("2026-12-04T%02d:%02d:00Z", 10+g.Clock/60, g.Clock%60)
}

func (g *fakeGitHub) account(login string) fakeAccount {
	if a, ok := g.Accounts[login]; ok {
		if a.Type == "" {
			a.Type = "User"
		}
		return a
	}
	return fakeAccount{ID: 1, Role: "read", Type: "User"}
}

func line(v any) string { data, _ := json.Marshal(v); return string(data) + "\n" }

var apiPathRE = regexp.MustCompile(`^repos/([^/]+/[^/]+)/(issues|collaborators)/([^/?]+)(?:/([a-z_]+))?`)

func (g *fakeGitHub) answer(args []string) (string, string, int) {
	joined := strings.Join(args, " ")
	for match, words := range g.Fail {
		if strings.Contains(joined, match) {
			return "", words + "\n", 1
		}
	}
	notFound := func() (string, string, int) { return "", "HTTP 404: Not Found\n", 1 }
	switch {
	case len(args) >= 2 && args[0] == "repo" && args[1] == "view":
		return line(map[string]string{"nameWithOwner": g.Repo}), "", 0
	case len(args) >= 1 && args[0] == "api":
		return g.api(args)
	case len(args) >= 2 && args[0] == "label" && args[1] == "create":
		g.Labels = append(g.Labels, args[2])
		return "", "", 0
	case len(args) >= 2 && args[0] == "pr" && args[1] == "list":
		var list []map[string]any
		for _, pr := range g.PRs {
			list = append(list, map[string]any{"number": pr.Number, "url": pr.URL, "author": map[string]string{"login": pr.Author}, "headRefName": pr.Head})
		}
		return line(list), "", 0
	case len(args) >= 2 && args[0] == "issue" && args[1] == "list":
		label, state := flagValue(args, "--label"), flagValue(args, "--state")
		var list []map[string]any
		keys := make([]int, 0, len(g.Issues))
		for k := range g.Issues {
			n, _ := strconv.Atoi(k)
			keys = append(keys, n)
		}
		slices.Sort(keys)
		for _, k := range keys {
			issue := g.Issues[strconv.Itoa(k)]
			if !slices.Contains(issue.Labels, label) || state == "open" && issue.State != "open" {
				continue
			}
			var labels []map[string]string
			for _, l := range issue.Labels {
				labels = append(labels, map[string]string{"name": l})
			}
			assignees := []map[string]string{}
			for _, a := range issue.Assignees {
				assignees = append(assignees, map[string]string{"login": a})
			}
			list = append(list, map[string]any{"number": issue.Number, "title": issue.Title, "labels": labels, "updatedAt": issue.UpdatedAt,
				"body": issue.Body, "assignees": assignees})
		}
		if list == nil {
			list = []map[string]any{}
		}
		return line(list), "", 0
	case len(args) >= 3 && args[0] == "issue":
		issue := g.Issues[args[2]]
		if issue == nil {
			return notFound()
		}
		switch args[1] {
		case "view":
			if flagValue(args, "--json") == "comments" {
				var comments []map[string]string
				for _, c := range issue.Comments {
					comments = append(comments, map[string]string{"body": c.Body})
				}
				return line(map[string]any{"comments": comments}), "", 0
			}
			repo := issue.Repo
			if repo == "" {
				repo = g.Repo
			}
			view := map[string]any{"number": issue.Number, "url": "https://github.com/" + repo + "/issues/" + args[2]}
			if strings.Contains(flagValue(args, "--json"), "labels") {
				var labels []map[string]string
				for _, l := range issue.Labels {
					labels = append(labels, map[string]string{"name": l})
				}
				view["labels"] = labels
			}
			return line(view), "", 0
		case "edit":
			at := g.tick()
			if label := flagValue(args, "--add-label"); label != "" {
				if !slices.Contains(g.Labels, label) {
					return "", "could not add label: '" + label + "' not found\n", 1
				}
				if !slices.Contains(issue.Labels, label) {
					issue.Labels = append(issue.Labels, label)
				}
				issue.Events = append(issue.Events, fakeEvent{Event: "labeled", Label: label, Login: g.Me, At: at})
			}
			if label := flagValue(args, "--remove-label"); label != "" {
				issue.Labels = slices.DeleteFunc(issue.Labels, func(l string) bool { return l == label })
				issue.Events = append(issue.Events, fakeEvent{Event: "unlabeled", Label: label, Login: g.Me, At: at})
			}
			return "", "", 0
		case "comment":
			body, _ := os.ReadFile(flagValue(args, "--body-file"))
			g.comment(issue, g.Me, string(body))
			return "", "", 0
		case "close":
			issue.State = "closed"
			return "", "", 0
		}
	}
	return "", "unknown command\n", 1
}

func (g *fakeGitHub) comment(issue *fakeIssue, login, body string) *fakeComment {
	g.NextID++
	at := g.tick()
	issue.Comments = append(issue.Comments, fakeComment{ID: g.NextID, Login: login, Body: body, CreatedAt: at, UpdatedAt: at})
	return &issue.Comments[len(issue.Comments)-1]
}

func (g *fakeGitHub) api(args []string) (string, string, int) {
	var path string
	for i := 1; i < len(args); i++ {
		switch args[i] {
		case "-H", "--jq", "--method", "--input":
			i++
		case "--paginate":
		default:
			path = args[i]
		}
	}
	if path == "user" {
		return line(map[string]string{"login": g.Me}), "", 0
	}
	if flagValue(args, "--method") == "PATCH" {
		id, _ := strconv.ParseInt(path[strings.LastIndex(path, "/")+1:], 10, 64)
		data, _ := os.ReadFile(flagValue(args, "--input"))
		var payload struct {
			Body string `json:"body"`
		}
		_ = json.Unmarshal(data, &payload)
		for _, issue := range g.Issues {
			for i := range issue.Comments {
				if issue.Comments[i].ID == id {
					issue.Comments[i].Body, issue.Comments[i].UpdatedAt = payload.Body, g.tick()
					return "", "", 0
				}
			}
		}
		return "", "HTTP 404: Not Found\n", 1
	}
	m := apiPathRE.FindStringSubmatch(path)
	if m == nil {
		return "", "HTTP 404: Not Found\n", 1
	}
	if m[2] == "collaborators" {
		a := g.account(m[3])
		permission := map[string]string{"admin": "admin", "maintain": "write", "write": "write", "triage": "read", "read": "read"}[a.Role]
		return line(map[string]string{"permission": permission, "role_name": a.Role}), "", 0
	}
	issue := g.Issues[m[3]]
	if issue == nil {
		return "", "HTTP 404: Not Found\n", 1
	}
	var out strings.Builder
	switch m[4] {
	case "":
		if flagValue(args, "--jq") == issueJQ {
			a := g.account(issue.Author)
			return line(map[string]any{"id": a.ID, "login": issue.Author, "type": a.Type, "created_at": "2026-12-01T00:00:00Z", "state": issue.State,
				"title": issue.Title, "body": issue.Body}), "", 0
		}
		labels := issue.Labels
		if labels == nil {
			labels = []string{}
		}
		assignees := issue.Assignees
		if assignees == nil {
			assignees = []string{}
		}
		return line(map[string]any{"number": issue.Number, "state": issue.State, "title": issue.Title, "body": issue.Body, "labels": labels,
			"updated_at": issue.UpdatedAt, "assignees": assignees}), "", 0
	case "events":
		for _, e := range issue.Events {
			a := g.account(e.Login)
			out.WriteString(line(map[string]any{"event": e.Event, "label": e.Label, "login": e.Login, "id": a.ID, "type": a.Type, "app": false, "at": e.At}))
		}
	case "comments":
		for _, c := range issue.Comments {
			a := g.account(c.Login)
			out.WriteString(line(map[string]any{"comment_id": c.ID, "login": c.Login, "id": a.ID, "type": a.Type, "app": false,
				"created_at": c.CreatedAt, "updated_at": c.UpdatedAt, "body": c.Body}))
		}
	case "sub_issues":
		for _, n := range issue.SubIssues {
			sub := map[string]any{"number": n}
			if child := g.Issues[strconv.FormatInt(n, 10)]; child != nil {
				sub["state"], sub["labels"] = child.State, child.Labels
			}
			out.WriteString(line(sub))
		}
	}
	return out.String(), "", 0
}
